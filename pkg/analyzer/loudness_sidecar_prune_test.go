package analyzer

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func withLoudnessDir(t testing.TB) string {
	t.Helper()
	old := LoudnessDir
	LoudnessDir = t.TempDir()
	t.Cleanup(func() { LoudnessDir = old })
	return LoudnessDir
}

// writeSidecarLines writes n distinct tracks' lines (ids 1..n) the way recordLoudness writes them.
func writeSidecarLines(t testing.TB, path string, n int) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(f)
	for id := 1; id <= n; id++ {
		fmt.Fprintf(w, "{\"t\":%d,\"l\":-9.87,\"p\":-0.12,\"s\":12345678,\"m\":1700000000}\n", id)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// #504: a library with more distinct tracks than fit in sidecarCompactBytes stayed above it after every compaction,
// so each new reading rewrote the whole file. Compaction is amortized: at most one rewrite until the file doubles.
func TestLoudnessSidecarCompactionAmortized(t *testing.T) {
	dir := withLoudnessDir(t)
	const uuid = "0a1b2c3d-5040-5040-5040-444455556666"
	path := filepath.Join(dir, uuid+".jsonl")
	writeSidecarLines(t, path, 50_000) // about 2.9 MiB, every line a different track
	if st, _ := os.Stat(path); st.Size() <= sidecarCompactBytes {
		t.Fatalf("fixture %d bytes is not above the compaction size", st.Size())
	}
	replaced := 0
	prev, _ := os.Stat(path)
	for i := 0; i < 40; i++ {
		RecordLoudness(uuid, int64(60_000+i), &Result{LoudnessOK: true, LUFS: -11, SamplePeak: 0.5})
		cur, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(prev, cur) {
			replaced++ // compaction renames a new file over the old one
		}
		prev = cur
	}
	if replaced > 1 {
		t.Fatalf("40 new readings rewrote the 50,000-track file %d times, want at most once", replaced)
	}
	for _, id := range []int64{1, 25_000, 50_000, 60_000, 60_039} {
		if _, ok := LookupLoudness(uuid, id); !ok {
			t.Errorf("track %d lost", id)
		}
	}
}

// Lookups decode only the wanted track's lines; the result is the same as decoding every line.
func TestLoudnessLookupOnlyDecodesItsTrack(t *testing.T) {
	dir := withLoudnessDir(t)
	const uuid = "0a1b2c3d-5040-5040-5040-777788889999"
	path := filepath.Join(dir, uuid+".jsonl")
	lines := []string{
		`{"t":7,"l":-7,"p":-1}`,
		`{"t":70,"l":-70,"p":-1}`,
		`{"t":17,"l":-17,"p":-1}`,
		`{ "t": 7, "l": -6.5, "p": -1 }`, // another writer's spacing: decoded, and newer
		`{"t":700,"l":-700,"p":-1}`,
		`{"t":7,"l":`, // torn last line: skipped
		`not json`,
		`{"l":-1,"t":71,"p":-1}`, // fields in another order: decoded
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]float64{7: -6.5, 70: -70, 17: -17, 700: -700, 71: -1} {
		l, ok := LookupLoudness(uuid, id)
		if !ok || l.LUFS != want {
			t.Errorf("track %d = %+v ok=%v, want %v", id, l, ok, want)
		}
		e, ok := LookupLoudnessEntry(uuid, id)
		if !ok || e.LUFS != want {
			t.Errorf("entry %d = %+v ok=%v, want %v", id, e, ok, want)
		}
	}
	for _, id := range []int64{1, 8, 77} {
		if _, ok := LookupLoudness(uuid, id); ok {
			t.Errorf("track %d found", id)
		}
	}
}

// #504: the readings of tracks that left a library are dropped when the caller has every row of the library; other
// libraries' files (drives that are not plugged in) are never touched, and nothing is rewritten without a change.
func TestPruneLoudness(t *testing.T) {
	dir := withLoudnessDir(t)
	const lib, other = "0a1b2c3d-5040-5040-5040-aaaabbbbcccc", "0a1b2c3d-5040-5040-5040-ddddeeeeffff"
	for _, id := range []int64{1, 2, 3, 99} {
		RecordLoudness(lib, id, &Result{LoudnessOK: true, LUFS: -10 - float64(id), SamplePeak: 0.5})
		RecordLoudness(other, id, &Result{LoudnessOK: true, LUFS: -10, SamplePeak: 0.5})
	}
	RecordLoudness(lib, 2, &Result{LoudnessOK: true, LUFS: -5, SamplePeak: 0.5}) // a newer reading of 2
	otherBefore, _ := os.ReadFile(filepath.Join(dir, other+".jsonl"))

	live := map[int64]bool{1: true, 2: true, 3: true}
	n, err := PruneLoudness(lib, func(id int64) bool { return live[id] })
	if err != nil || n != 1 {
		t.Fatalf("prune = %d, %v; want 1 dropped", n, err)
	}
	if _, ok := LookupLoudness(lib, 99); ok {
		t.Error("the reading of track 99, gone from the library, is still there")
	}
	for id, want := range map[int64]float64{1: -11, 2: -5, 3: -13} {
		if l, ok := LookupLoudness(lib, id); !ok || l.LUFS != want {
			t.Errorf("track %d = %+v ok=%v, want %v", id, l, ok, want)
		}
	}
	if otherAfter, _ := os.ReadFile(filepath.Join(dir, other+".jsonl")); string(otherAfter) != string(otherBefore) {
		t.Error("another library's sidecar changed")
	}
	// Nothing left to drop: the file is not rewritten.
	before, _ := os.Stat(filepath.Join(dir, lib+".jsonl"))
	if n, err := PruneLoudness(lib, func(id int64) bool { return live[id] }); err != nil || n != 0 {
		t.Fatalf("second prune = %d, %v", n, err)
	}
	if after, _ := os.Stat(filepath.Join(dir, lib+".jsonl")); !os.SameFile(before, after) {
		t.Error("a prune without anything to drop rewrote the file")
	}
	// A library without a sidecar, and a bad name.
	if n, err := PruneLoudness("0a1b2c3d-5040-0000-0000-000000000000", func(int64) bool { return false }); n != 0 || err != nil {
		t.Errorf("missing sidecar: %d, %v", n, err)
	}
	if _, err := PruneLoudness("../evil", func(int64) bool { return false }); err == nil {
		t.Error("a bad uuid was accepted")
	}
}

// Lookup cost on a big library's sidecar (#504); run with -bench LookupLoudness.
func BenchmarkLookupLoudness40k(b *testing.B) {
	dir := withLoudnessDir(b)
	const uuid = "0a1b2c3d-5040-5040-5040-bbbbbbbbbbbb"
	writeSidecarLines(b, filepath.Join(dir, uuid+".jsonl"), 40_000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := LookupLoudnessEntry(uuid, int64(1+i%40_000)); !ok {
			b.Fatal("not found")
		}
	}
}
