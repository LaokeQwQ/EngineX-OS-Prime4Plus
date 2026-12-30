package bridge

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The picture a linked deck is given is the one this deck's own list draws: both this code and the hook's
// (tools/ui-mod/test_rekordbox_list_link.c) are held to the files in tools/ui-mod/testdata/listwave.
func TestListWavePictureIsTheHooksPicture(t *testing.T) {
	dir := filepath.Join("..", "..", "tools", "ui-mod", "testdata", "listwave")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, c := range []struct {
		name, dur string
		sr        uint32
	}{
		{"bands", "200.123", 44100}, {"colour", "361.700", 48000}, {"fine", "95.001", 44100},
		{"detail", "412.345", 96000}, {"mono", "0.000", 44100}, {"short", "12.5", 22050},
	} {
		want, err := os.ReadFile(filepath.Join(dir, c.name+".overview"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := listWaveOfTrack(context.Background(), root, dir, listWaveTrack{ap: "/" + c.name + ".DAT", dur: listWaveSeconds(c.dur), sr: c.sr})
		if err != nil || len(want) != ListWaveLen || !bytes.Equal(got, want) {
			t.Errorf("%s: %d bytes, %v; not the hook's picture", c.name, len(got), err)
		}
	}
}

// A damaged or hostile ANLZ file ends in no picture, never in a large read or a crash.
func TestListWaveOfADamagedFileIsNoPicture(t *testing.T) {
	good, err := os.ReadFile(filepath.Join("..", "..", "tools", "ui-mod", "testdata", "listwave", "mono.DAT"))
	if err != nil {
		t.Fatal(err)
	}
	huge := bytes.Clone(good)
	copy(huge[len(huge)-400-12:], []byte{0xff, 0xff, 0xff, 0xff}) // the waveform's count
	for name, body := range map[string][]byte{"cut": good[:len(good)/2], "empty": nil, "other": []byte("PMAIxxxxxxxxxxxxxxxx"), "count": huge} {
		if kind, data, _, _ := scanListWave(bytes.NewReader(body), 2); data != nil {
			t.Errorf("%s: a waveform of kind %d, %d bytes", name, kind, len(data))
		}
	}
}

func TestListWaveTableReadsTheRowsTheHookReads(t *testing.T) {
	table, ok := parseListWaveTable("RBB1 7f3c2a10-0000-4000-8000-000000000001 v1:1:2:on-demand:x\r\nR\t1\n" +
		"T\t10\t200.123\t48000\t/PIONEER/USBANLZ/P001/ANLZ0000.DAT\r\n" +
		"T\t11\t5\t12\t/PIONEER/a.DAT\n" + // a sample rate that is none: 44100
		"T\t12\t5\t44100\t/PIONEER/../a.DAT\n" + "T\t0\t5\t44100\t/PIONEER/a.DAT\n" + "T\t13\t5\t44100\n" +
		"A\tSTEM\t/PIONEER/Artwork/00001/a1.jpg\n")
	if !ok || table.uuid != "7f3c2a10-0000-4000-8000-000000000001" || len(table.tracks) != 2 {
		t.Fatalf("ok %v, %+v", ok, table)
	}
	if got := table.tracks[10]; got.sr != 48000 || got.dur != listWaveSeconds("200.123") || got.ap != "/PIONEER/USBANLZ/P001/ANLZ0000.DAT" {
		t.Errorf("row 10: %+v", got)
	}
	if got := table.tracks[11]; got.sr != 44100 || got.dur != 5 {
		t.Errorf("row 11: %+v", got)
	}
}

func TestListWaveColdTableWaitsForALoad(t *testing.T) {
	const uuid = "7f3c2a10-0000-4000-8000-000000000001"
	mount := t.TempDir()
	path := filepath.Join(mount, listWaveIndex)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "RBB1 " + uuid + " v1:1:2:on-demand:x\nR\t1\nT\t10\t5\t44100\t/PIONEER/a.DAT\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	b := NewOnDemandBuilder()
	out, err := b.ListWaves(t.Context(), mount, uuid, []int64{10, 11}, func() bool { return true })
	if len(b.listTables) != 0 {
		t.Errorf("read and cached a cold list table while a deck loaded")
	}
	if err != nil || len(out) != 2 || out[0].State != ListWaveLater || out[1].State != ListWaveLater {
		t.Errorf("while loading: %+v %v; every row should be deferred", out, err)
	}
	if out, err := b.ListWaves(t.Context(), mount, uuid, []int64{10, 11}, nil); err != nil || len(out) != 2 || len(b.listTables) != 1 {
		t.Fatalf("after loading: %+v %v; tables: %d", out, err, len(b.listTables))
	}
}

// A row whose picture this deck already has gets it at once, also while a track is being loaded: nothing is read for it.
func TestListWaveKnownPictureComesDuringALoad(t *testing.T) {
	const uuid = "7f3c2a10-0000-4000-8000-000000000001"
	mount, data := t.TempDir(), filepath.Join("..", "..", "tools", "ui-mod", "testdata", "listwave")
	path := filepath.Join(mount, listWaveIndex)
	for _, dir := range []string{filepath.Dir(path), filepath.Join(mount, "PIONEER")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob(filepath.Join(data, "bands.*"))
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mount, "PIONEER", filepath.Base(f)), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	body := "RBB1 " + uuid + " v1:1:2:on-demand:x\nR\t1\nT\t10\t200.123\t44100\t/PIONEER/bands.DAT\nT\t11\t200.123\t44100\t/PIONEER/bands.DAT\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	b := NewOnDemandBuilder()
	if out, err := b.ListWaves(t.Context(), mount, uuid, []int64{10}, nil); err != nil || out[0].State != ListWavePicture {
		t.Fatalf("no picture: %+v %v", out, err)
	}
	out, err := b.ListWaves(t.Context(), mount, uuid, []int64{10, 11}, func() bool { return true })
	if err != nil || out[0].State != ListWavePicture || len(out[0].Raw) != ListWaveLen || out[1].State != ListWaveLater {
		t.Errorf("during a load: %v and %v, %v; want the known picture and later", out[0].State, out[1].State, err)
	}
}

// A LOAD ends just as a regenerated index is atomically published. The index
// opened before waiting must not determine the returned picture after the wait.
func TestListWaveTableReplacedWhileItWaits(t *testing.T) {
	const uuid = "7f3c2a10-0000-4000-8000-000000000001"
	mount, data := t.TempDir(), filepath.Join("..", "..", "tools", "ui-mod", "testdata", "listwave")
	path := filepath.Join(mount, listWaveIndex)
	for _, dir := range []string{filepath.Dir(path), filepath.Join(mount, "PIONEER")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"bands", "colour"} {
		files, err := filepath.Glob(filepath.Join(data, name+".*"))
		if err != nil || len(files) == 0 {
			t.Fatal(err, files)
		}
		for _, p := range files {
			body, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(mount, "PIONEER", filepath.Base(p)), body, 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	oldIndex := "RBB1 " + uuid + " v1:1:2:on-demand:x\nR\t1\nT\t10\t200.123\t44100\t/PIONEER/bands.DAT\n"
	newIndex := "RBB1 " + uuid + " v1:1:2:on-demand:y\nR\t1\nT\t10\t361.700\t48000\t/PIONEER/colour.DAT\n"
	if err := os.WriteFile(path, []byte(oldIndex), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".swap", []byte(newIndex), 0644); err != nil {
		t.Fatal(err)
	}
	b := NewOnDemandBuilder()
	busyChecks := 0
	result, err := b.ListWaves(t.Context(), mount, uuid, []int64{10}, func() bool {
		busyChecks++
		if busyChecks == 1 {
			if err := os.Rename(path+".swap", path); err != nil {
				t.Fatal(err)
			}
			return true
		}
		return false
	})
	if err != nil || len(result) != 1 || result[0].State != ListWavePicture {
		t.Fatalf("wave after load: %+v %v", result, err)
	}
	want, err := os.ReadFile(filepath.Join(data, "colour.overview"))
	if err != nil {
		t.Fatal(err)
	}
	stale, err := os.ReadFile(filepath.Join(data, "bands.overview"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first result after replacement: new=%v old=%v; busy checks=%d", bytes.Equal(result[0].Raw, want), bytes.Equal(result[0].Raw, stale), busyChecks)
	// Control: a fresh request after the wait must see the new index.
	fresh, err := b.ListWaves(t.Context(), mount, uuid, []int64{10}, nil)
	if err != nil || !bytes.Equal(fresh[0].Raw, want) {
		t.Fatalf("fresh control did not see new index: %v", err)
	}
	if !bytes.Equal(result[0].Raw, want) {
		t.Error("obsolete .rb-bridge-browse file was opened before the LOAD turn and used afterwards")
	}
}
