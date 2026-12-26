package bridge

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	_ "modernc.org/sqlite"
)

// rb5AIFF is uncompressed big-endian PCM. One case has an ID3v2 prefix; the
// other has an ID3 chunk inside FORM, matching older desktop-library exports.
func rb5AIFF(prefix bool) []byte {
	const frames, channels, bits = 64, 2, 16
	pcm := make([]byte, frames*channels*(bits/8))
	for i := 0; i < frames; i++ {
		v := int16((i*997)%30000 - 15000)
		for c := 0; c < channels; c++ {
			binary.BigEndian.PutUint16(pcm[(i*channels+c)*2:], uint16(v))
		}
	}
	comm := make([]byte, 18)
	binary.BigEndian.PutUint16(comm[0:], channels)
	binary.BigEndian.PutUint32(comm[2:], frames)
	binary.BigEndian.PutUint16(comm[6:], bits)
	copy(comm[8:], []byte{0x40, 0x0e, 0xac, 0x44, 0, 0, 0, 0, 0, 0}) // 44.1 kHz extended80
	id3 := []byte("ID3\x04\x00\x00\x00\x00\x00\x00")
	chunks := make([]byte, 0, 64+len(pcm))
	chunks = append(chunks, []byte("COMM")...)
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(comm)))
	chunks = append(chunks, n[:]...)
	chunks = append(chunks, comm...)
	chunks = append(chunks, []byte("ID3 ")...)
	binary.BigEndian.PutUint32(n[:], uint32(len(id3)))
	chunks = append(chunks, n[:]...)
	chunks = append(chunks, id3...)
	if len(id3)&1 != 0 {
		chunks = append(chunks, 0)
	}
	chunks = append(chunks, []byte("SSND")...)
	binary.BigEndian.PutUint32(n[:], uint32(8+len(pcm)))
	chunks = append(chunks, n[:]...)
	chunks = append(chunks, make([]byte, 8)...)
	chunks = append(chunks, pcm...)
	form := make([]byte, 12, 12+len(chunks))
	copy(form, "FORM")
	binary.BigEndian.PutUint32(form[4:], uint32(4+len(chunks)))
	copy(form[8:], "AIFF")
	form = append(form, chunks...)
	if prefix {
		return append(append([]byte(nil), id3...), form...)
	}
	return form
}

func rb5DeviceSQLString(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 4+2*len(u))
	b[0] = 0x90
	binary.LittleEndian.PutUint16(b[1:], uint16(len(b)))
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[4+2*i:], v)
	}
	return b
}

func patchRB5PDBPath(t *testing.T, raw []byte, old, next string) {
	t.Helper()
	oldBytes := rb5DeviceSQLString(old)
	nextBytes := rb5DeviceSQLString(next)
	at := bytes.Index(raw, oldBytes)
	if at < 0 {
		t.Fatalf("old DeviceSQL path %q not found; rawContains=%t ascii=%t", old, bytes.Contains(raw, oldBytes), bytes.Contains(raw, []byte(filepath.Base(old))))
	}
	if len(nextBytes) > len(oldBytes) {
		t.Fatalf("replacement path %q is larger than %q", next, old)
	}
	copy(raw[at:], nextBytes)
	clear(raw[at+len(nextBytes) : at+len(oldBytes)])
}

func writeRB5Export(t *testing.T, mount string) map[uint32]string {
	t.Helper()
	paths := map[uint32]string{
		1: "Contents/RB5/Mix.MP3",
		2: "Contents/RB5/Club.aif",
		3: "Contents/RB5/Club.AIFF",
		4: "Contents/RB5/Room.WAV",
		5: "Contents/RB5/Archive.FLAC",
		6: "Contents/RB5/Bonus.M4A",
	}
	raw := testfixture.LargePDBLists(6, 1)
	for id, rel := range paths {
		old := fmt.Sprintf("/Contents/Artist%03d/Album%03d/Track%05d.mp3", (id-1)/10, (id-1)/5, id)
		patchRB5PDBPath(t, raw, old, "/"+rel)
	}
	testfixture.Write(t, mount, "PIONEER/rekordbox/export.pdb", raw)
	testfixture.Write(t, mount, "PIONEER/USBANLZ/P001/ANLZ0000.DAT", testfixture.DAT())
	testfixture.Write(t, mount, "PIONEER/USBANLZ/P001/ANLZ0000.EXT", testfixture.EXT())
	testfixture.Write(t, mount, paths[1], testfixture.MP3WithLAMETag())
	testfixture.Write(t, mount, paths[2], rb5AIFF(true))
	testfixture.Write(t, mount, paths[3], rb5AIFF(false))
	testfixture.Write(t, mount, paths[4], testfixture.WAV(false))
	testfixture.Write(t, mount, paths[5], testfixture.FLAC())
	testfixture.Write(t, mount, paths[6], []byte("\x00\x00\x00\x18ftypM4A \x00\x00\x00\x00M4A isom"))
	return paths
}

func rb5TrackRows(t *testing.T, mount string) map[string]int64 {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dbDir(mount), "m.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT id,filename,fileType,isAvailable FROM Track ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]int64{}
	for rows.Next() {
		var id, available int64
		var filename, fileType string
		if err := rows.Scan(&id, &filename, &fileType, &available); err != nil {
			t.Fatal(err)
		}
		if available != 1 {
			t.Fatalf("row %q is unavailable", filename)
		}
		got[strings.ToLower(filename)] = id
		want := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
		if fileType != want {
			t.Fatalf("row %q fileType=%q, want %q", filename, fileType, want)
		}
	}
	return got
}

// rb5AssertHotCues decodes the fixed eight-slot quickCues blob directly. The
// fixture audio is intentionally tiny, so ParseDeckCuesAndLoops would reject
// its valid cue positions as beyond the sample count.
func rb5AssertHotCues(t *testing.T, p rbstate.Perf, wantName string, wantSet int, mp3 bool) {
	t.Helper()
	track, err := enginedb.QUncompress(p.TrackData, 4096)
	if err != nil || len(track) < 16 {
		t.Fatalf("trackData: %v", err)
	}
	rate := math.Float64frombits(binary.BigEndian.Uint64(track))
	raw, err := enginedb.QUncompress(p.QuickCues, 64<<10)
	if err != nil || len(raw) < 8 {
		t.Fatalf("quickCues: %v", err)
	}
	count := int(binary.BigEndian.Uint64(raw))
	if count != 8 {
		t.Fatalf("quickCues slot count=%d, want 8", count)
	}
	off, set := 8, 0
	slot2, slot2Name := -1.0, ""
	for slot := 0; slot < count; slot++ {
		if off >= len(raw) {
			t.Fatalf("quickCues slot %d label is truncated", slot+1)
		}
		n := int(raw[off])
		off++
		if n > len(raw)-off-12 {
			t.Fatalf("quickCues slot %d label length=%d is truncated", slot+1, n)
		}
		name := string(raw[off : off+n])
		off += n
		pos := math.Float64frombits(binary.BigEndian.Uint64(raw[off:]))
		off += 12 // position plus RGBA color
		if pos >= 0 {
			set++
		}
		if slot == 1 {
			slot2, slot2Name = pos, name
		}
	}
	ms := slot2 * 1000 / rate
	wantMS := 500.0
	if mp3 {
		wantMS = 448.8 // the bridge removes the fixture's encoder delay
	}
	if set != wantSet || math.Abs(ms-wantMS) > 2 || slot2Name != wantName {
		t.Fatalf("hot cues set=%d slot2=(%.1f ms, %q), want %d at %.1f ms %q", set, ms, slot2Name, wantSet, wantMS, wantName)
	}
}

func TestRB5ExportFormatsPlaylistAndCues(t *testing.T) {
	for _, tc := range []struct {
		name     string
		onDemand bool
		datOnly  bool
		wantSet  int
		wantName string
	}{
		{name: "background", wantSet: 2, wantName: "B 原有"},
		{name: "background-dat-only", datOnly: true, wantSet: 1},
		{name: "on-demand", onDemand: true, wantSet: 2, wantName: "B 原有"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			paths := writeRB5Export(t, root)
			if tc.datOnly {
				if err := os.Remove(filepath.Join(root, "PIONEER/USBANLZ/P001/ANLZ0000.EXT")); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv(rbstate.StageEnv, filepath.Join(root, "stage"))
			res, err := ConvertAtMount(context.Background(), root, MountOptions{OnDemand: tc.onDemand, StartBackground: func() error { return nil }})
			if err != nil {
				t.Fatal(err)
			}
			if res.Added != 6 || !res.PlaylistsChanged {
				t.Fatalf("import result=%+v, want six rows and a playlist", res)
			}
			rows := rb5TrackRows(t, root)
			for _, rel := range paths {
				if _, ok := rows[strings.ToLower(filepath.Base(rel))]; !ok {
					t.Fatalf("missing imported row for %s: %v", rel, rows)
				}
			}
			if got := query(t, root, `SELECT count(*) FROM PlaylistEntity`)[0][0]; got != "6" {
				t.Fatalf("playlist memberships=%s, want 6", got)
			}
			if tc.onDemand {
				if got := query(t, root, `SELECT count(*) FROM PerformanceData WHERE quickCues IS NOT NULL AND length(quickCues)>0`)[0][0]; got != "0" {
					t.Fatalf("on-demand import wrote %s non-empty cue rows before load", got)
				}
				snap, err := rbstate.Load(dbDir(root))
				if err != nil {
					t.Fatal(err)
				}
				for _, rel := range paths {
					var tr *rbstate.Track
					for _, candidate := range snap.Tracks {
						if strings.EqualFold(candidate.Rel, rel) {
							tr = candidate
							break
						}
					}
					if tr == nil {
						t.Fatalf("snapshot missing %s", rel)
					}
					od, err := NewOnDemandBuilder().Build(context.Background(), OnDemandRequest{
						Mount: root, UUID: snap.LibraryUUID, EnginePath: "../" + tr.Rel,
						EngineID: tr.EngineID, EngineBPM: 128, EngineLen: 8,
					})
					if err != nil {
						t.Fatalf("on-demand %s: %v", rel, err)
					}
					perf, err := rbstate.DecodePerf(od.RBXA1)
					if err != nil {
						t.Fatalf("on-demand %s performance: %v", rel, err)
					}
					rb5AssertHotCues(t, perf, tc.wantName, tc.wantSet, strings.EqualFold(filepath.Ext(rel), ".mp3"))
				}
				return
			}
			fill, err := FillInBackground(context.Background(), root, FillOptions{})
			if err != nil || fill.Staged != 6 || !fill.Publish {
				t.Fatalf("background fill=%+v err=%v", fill, err)
			}
			if _, err := ConvertAtMount(context.Background(), root, MountOptions{Publish: true, StartBackground: func() error { return nil }}); err != nil {
				t.Fatal(err)
			}
			for _, rel := range paths {
				id := rows[strings.ToLower(filepath.Base(rel))]
				var p rbstate.Perf
				if err := func() error {
					db, err := sql.Open("sqlite", "file:"+filepath.Join(dbDir(root), "m.db")+"?mode=ro")
					if err != nil {
						return err
					}
					defer db.Close()
					return db.QueryRow(`SELECT trackData, quickCues, loops FROM PerformanceData WHERE trackId=?`, id).Scan(&p.TrackData, &p.QuickCues, &p.Loops)
				}(); err != nil {
					t.Fatalf("background %s performance: %v", rel, err)
				}
				rb5AssertHotCues(t, p, tc.wantName, tc.wantSet, strings.EqualFold(filepath.Ext(rel), ".mp3"))
			}
		})
	}
}
