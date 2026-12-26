//go:build !officialhelper

package dmxstudio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

func waitMaestroState(t *testing.T, m *maestro) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		pending := m.storage.pending
		m.mu.Unlock()
		if pending == "" {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("Maestro state did not settle")
}

func TestDelayedTakeoverStorageDoesNotBlockControlAndDrainsOnClose(t *testing.T) {
	state := t.TempDir()
	m, err := newMaestro(state)
	if err != nil {
		t.Fatal(err)
	}
	id := "f43c087b-41a2-5f9a-bd8b-8e160835447e"
	entered, release := make(chan struct{}), make(chan struct{}, 1)
	defer func() {
		select {
		case release <- struct{}{}:
		default:
		}
		m.close()
	}()
	m.storage.write = func(path string, value any) error {
		close(entered)
		<-release
		return modkit.SaveJSON(path, value)
	}
	now := time.Now()
	m.pendingShow, m.takeoverAt, m.takeoverCueAt, m.catalogAt = id, now, now, now
	m.catalog = maestroCatalog{Reachable: true, Selected: id, Playing: &catalogPlaying{ShowID: id, Index: 1, Status: "playing"}}
	checked := make(chan map[string]any, 1)
	go func() { m.tick(now); checked <- m.status() }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("worker never started")
	}
	select {
	case got := <-checked:
		if got["manualShow"] != "" || got["showPending"] != true {
			t.Fatalf("confirmed before save: %v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("control loop blocked by storage")
	}
	closed := make(chan struct{})
	go func() { m.close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("shutdown did not drain pending save")
	case <-time.After(20 * time.Millisecond):
	}
	release <- struct{}{}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not complete")
	}
	restarted, err := newMaestro(state)
	if err != nil || restarted.takeoverID != id {
		t.Fatal("saved takeover missing after restart", err)
	}
}

func TestStorageFailureSurfacesAndKeepsLastConfig(t *testing.T) {
	state := t.TempDir()
	m, err := newMaestro(state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.close)
	m.storage.write = func(string, any) error { return errors.New("test disk unavailable") }
	cfg := m.cfg
	cfg.Host = "127.0.0.1"
	if err := m.action("maestroConfigure", map[string]any{"config": cfg}, state); err == nil {
		t.Fatal("failed save returned success")
	}
	if m.cfg.Host != "" || !strings.Contains(m.status()["error"].(string), "test disk unavailable") {
		t.Fatal("persistent configuration was published or the error was hidden")
	}
}

func TestOversizedMaestroStateIsRejected(t *testing.T) {
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "favorite-shows.json"), make([]byte, maestroStateLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := newMaestro(state)
	if err != nil || m.favorites != nil || !strings.Contains(m.fault, "exceeds") {
		t.Fatalf("expected bounded failure, got %v / %v", m, err)
	}
}
