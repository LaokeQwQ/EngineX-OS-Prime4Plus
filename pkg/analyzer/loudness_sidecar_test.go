package analyzer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoudnessSidecar(t *testing.T) {
	old := LoudnessDir
	LoudnessDir = t.TempDir()
	defer func() { LoudnessDir = old }()
	const uuid = "0a1b2c3d-1111-2222-3333-444455556666"
	if _, ok := LookupLoudness(uuid, 7); ok {
		t.Fatal("found a track in an empty sidecar")
	}
	RecordLoudness(uuid, 7, &Result{LoudnessOK: true, LUFS: -12.345, SamplePeak: 0.5})
	RecordLoudness(uuid, 8, &Result{LoudnessOK: true, LUFS: -10, SamplePeak: 1})
	RecordLoudness(uuid, 9, &Result{LoudnessOK: false, LUFS: -10}) // no reading: nothing written
	RecordLoudness("../evil", 7, &Result{LoudnessOK: true, LUFS: -1, SamplePeak: 1})
	l, ok := LookupLoudness(uuid, 7)
	if !ok || !l.PeakKnown || l.Source != LoudnessBS1770 || l.LUFS != -12.35 || l.PeakDB != -6.02 {
		t.Fatalf("track 7 = %+v ok=%v", l, ok)
	}
	if _, ok := LookupLoudness(uuid, 9); ok {
		t.Error("a result without reading was stored")
	}
	// The last line wins; a torn line is skipped.
	RecordLoudness(uuid, 7, &Result{LoudnessOK: true, LUFS: -8, SamplePeak: 0.25})
	f, _ := os.OpenFile(filepath.Join(LoudnessDir, uuid+".jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("{\"t\":7,\"l\":\n")
	f.Close()
	if l, _ := LookupLoudness(uuid, 7); l == nil || l.LUFS != -8 {
		t.Errorf("last line did not win: %+v", l)
	}
	entries, _ := os.ReadDir(LoudnessDir)
	for _, e := range entries {
		if strings.Contains(e.Name(), "evil") || e.Name() != uuid+".jsonl" {
			t.Errorf("unexpected file %s", e.Name())
		}
	}
	// Compaction keeps one line per track.
	path := filepath.Join(LoudnessDir, uuid+".jsonl")
	sidecarMu.Lock()
	compactSidecar(path)
	sidecarMu.Unlock()
	b, _ := os.ReadFile(path)
	if n := strings.Count(string(b), "\n"); n != 2 {
		t.Errorf("compacted file has %d lines, want 2:\n%s", n, b)
	}
	if l, _ := LookupLoudness(uuid, 8); l == nil || l.LUFS != -10 {
		t.Errorf("track 8 lost by compaction: %+v", l)
	}
}
