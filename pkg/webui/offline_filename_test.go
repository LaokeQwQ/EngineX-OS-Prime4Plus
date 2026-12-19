package webui

import (
	"os"
	"strings"
	"testing"
)

func TestOfflinePrepareLongAnalysisSidecar(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	const suffix = ".flac.analysis"
	name := stemsFileName("", strings.Repeat("音", 100), suffix) + suffix
	if len(name) < 252 || len(name) > 255 {
		t.Fatalf("bad test setup: %d bytes", len(name))
	}
	for _, v := range []string{"original", "replacement"} {
		if err := writeAtomicInRoot(dir, name, []byte(v)); err != nil {
			t.Fatalf("%d-byte sidecar: %v", len(name), err)
		}
		got, err := dir.ReadFile(name)
		if err != nil || string(got) != v {
			t.Fatalf("sidecar %q: %v", got, err)
		}
	}
}
