package cli

import (
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestLazyEmbeddedDeemixdStartsOnFirstUseAndRespectsPerfMode(t *testing.T) {
	oldOff := deemixdOff
	oldFlag := deemixdPausedFlag
	t.Cleanup(func() {
		deemixdOff = oldOff
		deemixdPausedFlag = oldFlag
	})
	deemixdOff = func() bool { return false }
	deemixdPausedFlag = filepath.Join(t.TempDir(), "absent-paused.json")

	var blocked atomic.Bool
	addr := freeAddr(t)
	mgr := newLazyEmbeddedDeemixd(true, addr, t.TempDir(), t.TempDir(), blocked.Load)
	t.Cleanup(mgr.Stop)

	// At boot, Reconcile must keep embedded deemixd stopped (zero listener).
	mgr.Reconcile()
	if mgr.Running() || listening(addr) {
		t.Fatal("lazy embedded deemixd started eagerly at boot")
	}

	// First download activates it on demand.
	if err := mgr.EnsureStarted(); err != nil {
		t.Fatalf("EnsureStarted on first use: %v", err)
	}
	if !mgr.Running() || !listening(addr) {
		t.Fatal("lazy embedded deemixd not running after EnsureStarted")
	}
	resp, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz status = %d", resp.StatusCode)
	}

	// Entering Club/Minimal/Ultra mode stops it and refuses activation.
	blocked.Store(true)
	mgr.Reconcile()
	if mgr.Running() || listening(addr) {
		t.Fatal("lazy embedded deemixd stayed running in Club/Minimal/Ultra mode")
	}
	if err := mgr.EnsureStarted(); err == nil {
		t.Fatal("EnsureStarted succeeded while blocked by Performance mode")
	}

	// Returning to Standard allows first-use start again.
	blocked.Store(false)
	if err := mgr.EnsureStarted(); err != nil {
		t.Fatalf("EnsureStarted after returning to Standard: %v", err)
	}
	if !mgr.Running() {
		t.Fatal("lazy embedded deemixd did not restart after returning to Standard")
	}
}
