package webui

import (
	"os"
	"testing"
	"time"
)

func TestGatewayCloseDoesNotOverwriteNextRun(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	g := s.tidal
	g.mu.Lock()
	g.scheduleSave()
	g.mu.Unlock()
	s.Close()
	path := g.tracksPath()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("close didn't flush gateway IDs: %v", err)
	}
	const newer = `{"next":4321}`
	if err := os.WriteFile(path, []byte(newer), 0600); err != nil {
		t.Fatal(err)
	}
	// One timer interval later the previous instance cannot publish again.
	time.Sleep(trackSaveDelay + 250*time.Millisecond)
	if got, err := os.ReadFile(path); err != nil || string(got) != newer {
		t.Fatalf("previous instance rewrote gateway IDs after Close: %v", err)
	}
}
