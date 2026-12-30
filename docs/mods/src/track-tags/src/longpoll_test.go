package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 0.19.3: GET /config?wait=N holds a "same" answer up to N s; drives= looks at a new drive at once.
func TestConfigWaitAndDrives(t *testing.T) {
	e := newStickEnv(t, "USB")
	_, rev := e.deckCfg()
	t0 := time.Now()
	_, out := localDo(t, e.lh, "GET", fmt.Sprintf("/config?rev=%.0f&wait=1", rev), "")
	if out["same"] != true || time.Since(t0) < 900*time.Millisecond {
		t.Fatalf("wait=1: want same after ~1 s, got %v after %v", out, time.Since(t0))
	}
	// A new stick with its own colours file; the helper looked at the sticks just now, so only the hint finds it at once.
	os.MkdirAll(filepath.Join(e.root, "USB2", "Engine Library"), 0o755)
	os.MkdirAll(filepath.Join(e.root, "USB2", stickDir), 0o755)
	os.WriteFile(filepath.Join(e.root, "USB2", stickDir, stickName), []byte(`{"trackTags": 1, "rules": [{"words": ["warm"], "color": "#ff0000"}]}`), 0o644)
	e.s.mu.Lock()
	e.s.sticksAt = time.Now()
	e.s.mu.Unlock()
	t0 = time.Now()
	_, out = localDo(t, e.lh, "GET", fmt.Sprintf("/config?rev=%.0f&wait=10&drives=USB2", rev), "")
	looks, _ := out["looks"].(map[string]any)
	if out["same"] == true || looks == nil || looks["USB2"] == nil || time.Since(t0) > 500*time.Millisecond {
		t.Fatalf("drives=USB2: want USB2's look at once, got %v after %v", out, time.Since(t0))
	}
	if out["mediaRoot"] == nil {
		t.Fatalf("mediaRoot missing: %v", out)
	}
	// Without the hint, a waiting request still answers once the 2 s look sees a change.
	os.MkdirAll(filepath.Join(e.root, "USB3", stickDir), 0o755)
	os.WriteFile(filepath.Join(e.root, "USB3", stickDir, stickName), []byte(`{"trackTags": 1, "rules": [{"words": ["cool"], "color": "#0000ff"}]}`), 0o644)
	r2 := out["rev"].(float64)
	t0 = time.Now()
	_, out = localDo(t, e.lh, "GET", fmt.Sprintf("/config?rev=%.0f&wait=10", r2), "")
	looks, _ = out["looks"].(map[string]any)
	if out["same"] == true || looks["USB3"] == nil || time.Since(t0) > 4*time.Second {
		t.Fatalf("waiting: want USB3 within ~3 s, got %v after %v", out, time.Since(t0))
	}
}
