package analyzer

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func bfReading(size, mtime int64, lufs float64, when int64) LoudnessEntry {
	return LoudnessEntry{TrackLoudness: TrackLoudness{LUFS: lufs, PeakDB: -1, PeakKnown: true, Source: LoudnessBS1770}, Stamp: FileStamp{Size: size, MTime: mtime}, When: when}
}

func bfDir(t *testing.T) string {
	t.Helper()
	old := LoudnessDir
	LoudnessDir = t.TempDir()
	t.Cleanup(func() { LoudnessDir = old })
	return LoudnessDir
}

func TestSameFileTime(t *testing.T) {
	const at = 1_762_092_201
	for _, c := range []struct {
		d    int64
		want bool
	}{{0, true}, {1, true}, {-2, true}, {3, false}, {60, false}, {-600, false}, {3600, true}, {-3600, true}, {3599, true}, {3603, false}, {20700, true}, {-39600, true},
		{26 * 3600, true}, {27 * 3600, false}, {48 * 3600, false}, {-365 * 86400, false}} {
		if got := sameFileTime(at+c.d, at); got != c.want {
			t.Errorf("%d s apart: %v, want %v", c.d, got, c.want)
		}
	}
}

// A reading is found by the size of its file, for sure when the time fits too, and not at all when the readings of that size
// are of different sounds.
func TestLoudnessFilesFind(t *testing.T) {
	const at = 1_762_092_200
	f := &LoudnessFiles{bySize: map[int64][]LoudnessEntry{}}
	for _, e := range []LoudnessEntry{
		bfReading(1000, at, -9.5, 10), bfReading(1000, at+500_000, -9.52, 20), // one song on two cards
		bfReading(2000, at, -7, 10), bfReading(2000, at+100, -8, 10), // two loops of one length
		bfReading(3000, at, -7, 10), bfReading(3000, at, -8, 10), // and out of one ZIP
		bfReading(0, 0, -5, 10), // a library analysis: says nothing about a file
	} {
		f.Add(e)
	}
	own := bfReading(4000, at, -6, 10)
	own.Own = true
	f.Add(own)
	for _, c := range []struct {
		name     string
		st       FileStamp
		sure, ok bool
		when     int64
	}{
		{"the file as it was", FileStamp{1000, at}, true, true, 10},
		{"an hour off", FileStamp{1000, at + 3600}, true, true, 10},
		{"the other card's", FileStamp{1000, at + 500_000}, true, true, 20},
		{"new time: the newest", FileStamp{1000, at + 777_777}, false, true, 20},
		{"a loop, its time fits", FileStamp{2000, at + 100}, true, true, 10},
		{"a loop with a new time", FileStamp{2000, at + 777_777}, false, false, 0},
		{"loops with one time", FileStamp{3000, at}, false, false, 0},
		{"a song nobody measured", FileStamp{1001, at}, false, false, 0},
		{"a streamed song's download", FileStamp{4000, at}, false, false, 0},
		{"a reading without a stamp", FileStamp{}, false, false, 0},
	} {
		e, sure, ok := f.Find(c.st, true)
		if sure != c.sure || ok != c.ok || e.When != c.when {
			t.Errorf("%s: %+v sure=%v ok=%v", c.name, e, sure, ok)
		}
	}
}

// The readings of tracks that left their library are put aside, each once, and found again with those of every library and drive.
func TestLoudnessOfGoneTracksIsKept(t *testing.T) {
	dir := bfDir(t)
	const uuid, other = "0a1b2c3d-1111-2222-3333-444455556666", "0a1b2c3d-7777-2222-3333-444455556666"
	for id := int64(1); id <= 6; id++ {
		if err := RecordFileLoudness(uuid, id, FileLoudness{LUFS: -float64(id), PeakDB: -1}, FileStamp{Size: 100 * id, MTime: 5000}); err != nil {
			t.Fatal(err)
		}
	}
	RecordLoudness(uuid, 7, &Result{LoudnessOK: true, LUFS: -7, SamplePeak: 0.5}) // no stamp: nobody could find it by its file
	if err := RecordFileLoudness(other, 1, FileLoudness{LUFS: -20, PeakDB: -1}, FileStamp{Size: 2000, MTime: 5000}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		before := LoudnessImports()
		n, err := PruneLoudness(uuid, func(id int64) bool { return id <= 2 })
		if want := 5 * (1 - i); err != nil || n != want {
			t.Fatalf("prune %d: %d readings dropped, %v; want %d", i, n, err, want)
		}
		if changed := LoudnessImports() != before; changed != (i == 0) {
			t.Errorf("prune %d: LoudnessImports changed: %v", i, changed)
		}
	}
	// The drive's copy loses the same tracks, and one that only it had.
	if err := KeepGoneLoudness(map[int64]LoudnessEntry{3: bfReading(300, 5000, -3, 1), 9: bfReading(900, 5000, -9, 1)}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, loudnessGone))
	if err != nil || bytes.Count(b, []byte("\n")) != 5 {
		t.Fatalf("put aside (%v):\n%s", err, b)
	}
	drive := t.TempDir()
	p := DriveLoudnessPath(drive, other)
	enc, err := EncodeDriveLoudness(other, map[int64]LoudnessEntry{4: bfReading(7000, 5000, -11, 1)})
	if err != nil || os.MkdirAll(filepath.Dir(p), 0o755) != nil || os.WriteFile(p, enc, 0o644) != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(p), "cut-in-the-middle.jsonl"), enc[:len(enc)/2], 0o644); err != nil {
		t.Fatal(err)
	}
	f := LoadLoudnessFiles(drive)
	for size, want := range map[int64]float64{100: -1, 200: -2, 300: -3, 600: -6, 900: -9, 2000: -20, 7000: -11} {
		if e, sure, ok := f.Find(FileStamp{Size: size, MTime: 5000}, false); !ok || !sure || e.LUFS != want {
			t.Errorf("a file of %d bytes: %+v sure=%v ok=%v, want %v", size, e, sure, ok, want)
		}
	}
	if idx, err := LoadLoudnessIndex(uuid); err != nil || len(idx) != 2 {
		t.Errorf("the library keeps %d readings (%v), want 2", len(idx), err)
	}
}

// What is put aside does not grow for ever: past its bound the older half goes, and whole lines stay.
func TestLoudnessOfGoneTracksIsBounded(t *testing.T) {
	dir := bfDir(t)
	line := func(i int) string {
		return fmt.Sprintf(`{"t":%d,"l":-9.5,"p":-1,"s":%d,"m":5000,"w":%d}`+"\n", i, 1_000_000+i, 1_000_000+i)
	}
	var sb strings.Builder
	n := 0
	for ; sb.Len() < loudnessGoneMax-200; n++ {
		sb.WriteString(line(n))
	}
	path := filepath.Join(dir, loudnessGone)
	if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	es := map[int64]LoudnessEntry{}
	for i := int64(1); i <= 10; i++ {
		es[i] = bfReading(50_000_000+i, 5000, -8, 3_000_000+i)
	}
	if err := KeepGoneLoudness(es); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Size() > loudnessGoneMax/2 || fi.Size() < loudnessGoneMax/2-200 {
		t.Fatalf("%d bytes (%v), want about %d", fi.Size(), err, loudnessGoneMax/2)
	}
	f := LoadLoudnessFiles()
	for _, c := range []struct {
		size int64
		want bool
	}{{1_000_000, false}, {int64(1_000_000 + n - 1), true}, {50_000_001, true}, {50_000_010, true}} {
		if _, _, ok := f.Find(FileStamp{Size: c.size, MTime: 5000}, false); ok != c.want {
			t.Errorf("a file of %d bytes: found %v, want %v", c.size, ok, c.want)
		}
	}
	lines := 0
	if err := scanSidecar(path, func(sidecarLine) { lines++ }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); bytes.Count(b, []byte("\n")) != lines {
		t.Errorf("%d lines, %d of them readable", bytes.Count(b, []byte("\n")), lines)
	}
}

// A reading that was only found by its file is marked in the local sidecar and excluded from the drive copy. It is no source for the next search and is not put aside, and
// one that was measured beats it, whichever is newer.
func TestLoudnessFoundByTheFileIsMarked(t *testing.T) {
	dir := bfDir(t)
	const uuid = "7a6b5c4d-5540-4a1b-8c2d-0123456789ee"
	guess, measured := bfReading(1000, 1_762_092_200, -9.5, 200), bfReading(1000, 1_762_092_200, -7, 100)
	guess.Guess = true
	if n, err := ImportLoudness(uuid, map[int64]LoudnessEntry{7: guess}, func(int64, LoudnessEntry, bool, LoudnessEntry) bool { return true }); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if e, ok := LookupLoudnessEntry(uuid, 7); !ok || !e.Guess {
		t.Fatalf("the sidecar: %v %+v", ok, e)
	}
	b, err := EncodeDriveLoudness(uuid, map[int64]LoudnessEntry{7: guess, 8: measured})
	if err != nil {
		t.Fatal(err)
	}
	if m, st := ParseDriveLoudness(b, uuid); st != DriveOK || len(m) != 1 || m[8].Guess || m[8].LUFS != measured.LUFS {
		t.Fatalf("the drive copy: %v %+v", st, m)
	}
	if _, _, ok := LoadLoudnessFiles().Find(guess.Stamp, false); ok {
		t.Error("a reading that was found by its file is found again")
	}
	if err := KeepGoneLoudness(map[int64]LoudnessEntry{7: guess}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, loudnessGone)); err == nil {
		t.Error("it was put aside")
	}
	if !PreferLoudness(measured, guess, nil, false) || PreferLoudness(guess, measured, nil, false) {
		t.Error("a measured reading does not beat one that was found by its file")
	}
	if err := RecordFileLoudness(uuid, 7, FileLoudness{LUFS: -7, PeakDB: -1}, guess.Stamp); err != nil {
		t.Fatal(err)
	}
	if e, ok := LookupLoudnessEntry(uuid, 7); !ok || e.Guess || e.LUFS != -7 {
		t.Fatalf("after the measurement: %v %+v", ok, e)
	}
}

func TestKeepGoneLoudnessCreatesDirAndCountsOnlySavedWrites(t *testing.T) {
	dir := bfDir(t)
	valid := bfReading(1000, 5000, -12, 10)
	invalid := bfReading(1000, 5000, math.NaN(), 20)
	t.Run("fresh unit", func(t *testing.T) {
		LoudnessDir = filepath.Join(dir, "fresh-unit", "loudness")
		before := LoudnessImports()
		err := KeepGoneLoudness(map[int64]LoudnessEntry{7: valid, 8: invalid})
		if err != nil {
			t.Fatalf("fresh loudness folder: %v, import counter changed by %d", err, LoudnessImports()-before)
		}
		if delta := LoudnessImports() - before; delta != 1 {
			t.Errorf("successful save changed import counter by %d, want 1", delta)
		}
		path := filepath.Join(LoudnessDir, loudnessGone)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var lines []sidecarLine
		if err := scanSidecar(path, func(l sidecarLine) { lines = append(lines, l) }); err != nil {
			t.Fatal(err)
		}
		if bytes.Count(b, []byte("\n")) != 1 || len(lines) != 1 || lines[0].Track != 7 || lines[0].LUFS != valid.LUFS {
			t.Errorf("want just the valid saved reading: %q", b)
		}
	})
	t.Run("blocked parent", func(t *testing.T) {
		blocker := filepath.Join(dir, "not-a-directory")
		if err := os.WriteFile(blocker, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		LoudnessDir = filepath.Join(blocker, "loudness")
		before := LoudnessImports()
		if err := KeepGoneLoudness(map[int64]LoudnessEntry{7: valid}); err == nil {
			t.Error("save through a file succeeded")
		}
		if delta := LoudnessImports() - before; delta != 0 {
			t.Errorf("failed save changed import counter by %d", delta)
		}
	})
	t.Run("failed append", func(t *testing.T) {
		LoudnessDir = dir
		path := filepath.Join(dir, loudnessGone)
		// A dangling path looks absent to both reads, but the append cannot create its target.
		if err := os.Symlink(filepath.Join(dir, "absent-parent", "missing"), path); err != nil {
			t.Fatal(err)
		}
		before := LoudnessImports()
		if err := KeepGoneLoudness(map[int64]LoudnessEntry{7: valid}); err == nil {
			t.Error("append through missing target succeeded")
		}
		if delta := LoudnessImports() - before; delta != 0 {
			t.Errorf("failed append changed import counter by %d", delta)
		}
	})
}
