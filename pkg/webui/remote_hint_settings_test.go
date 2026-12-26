package webui

import "testing"

func TestUISettingsTransitionHints(t *testing.T) {
	s, do := remoteRouteServer(t)
	if v := s.loadUI(); !v.TransitionHints || v.HintSeconds != 15 {
		t.Fatalf("defaults: hints %v seconds %d", v.TransitionHints, v.HintSeconds)
	}
	// The web console may change both (unlike remoteLoad).
	if w := do("POST", "/api/ui?transitionHints=0&hintSeconds=30", "192.0.2.1:1", ""); w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	if v := s.loadUI(); v.TransitionHints || v.HintSeconds != 30 {
		t.Fatalf("after update: hints %v seconds %d", v.TransitionHints, v.HintSeconds)
	}
	if w := do("POST", "/api/ui?hintSeconds=0", "192.0.2.1:1", ""); w.Code != 200 || s.loadUI().HintSeconds != 0 {
		t.Fatalf("until dismissed: %d %d", w.Code, s.loadUI().HintSeconds)
	}
	for _, bad := range []string{"hintSeconds=7", "hintSeconds=x", "transitionHints=maybe"} {
		if w := do("POST", "/api/ui?"+bad, "192.0.2.1:1", ""); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := do("POST", "/api/ui?transitionHints=1&hintSeconds=15", "192.0.2.1:1", ""); w.Code != 200 {
		t.Fatalf("back to defaults: %d", w.Code)
	}
	if v := s.loadUI(); !v.TransitionHints || v.HintSeconds != 15 {
		t.Fatalf("defaults again: hints %v seconds %d", v.TransitionHints, v.HintSeconds)
	}
}
