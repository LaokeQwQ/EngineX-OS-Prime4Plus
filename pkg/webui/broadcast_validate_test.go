package webui

import (
	"os"
	"testing"
)

func TestBroadcastToggleRefusesInvalidSavedConfig(t *testing.T) {
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	const invalid = `{"enabled":false,"protocol":"unknown"}`
	if err := os.WriteFile(s.broadcastConfigPath(), []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBroadcastEnabled(true); err == nil {
		t.Error("invalid stored protocol was enabled")
	}
	if s.BroadcastEnabled() {
		t.Error("runtime incorrectly enabled")
	}
	if got, err := os.ReadFile(s.broadcastConfigPath()); err != nil || string(got) != invalid {
		t.Errorf("invalid toggle modified the saved config: %v", err)
	}
}
