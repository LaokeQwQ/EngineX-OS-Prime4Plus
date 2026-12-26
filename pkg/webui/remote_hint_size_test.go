package webui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Hint Text Size: 0 Small, 1 Medium (default), 2 Large, 3 Extra Large.
func TestUISettingsHintSize(t *testing.T) {
	s, do := remoteRouteServer(t)
	if v := s.loadUI(); v.HintSize != 1 {
		t.Fatalf("default size %d, want 1", v.HintSize)
	}
	if w := do("POST", "/api/ui?hintSize=3", "192.0.2.1:1", ""); w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	if v := s.loadUI(); v.HintSize != 3 {
		t.Fatalf("after update: %d", v.HintSize)
	}
	if w := do("POST", "/api/ui?hintSize=0", "192.0.2.1:1", ""); w.Code != 200 || s.loadUI().HintSize != 0 {
		t.Fatalf("small: %d %d", w.Code, s.loadUI().HintSize)
	}
	for _, bad := range []string{"hintSize=4", "hintSize=-1", "hintSize=x"} {
		if w := do("POST", "/api/ui?"+bad, "192.0.2.1:1", ""); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
}

func TestUISettingsHintSizeConf(t *testing.T) {
	s, do := remoteRouteServer(t)
	if w := do("POST", "/api/ui?hintSize=2", "192.0.2.1:1", ""); w.Code != 200 {
		t.Fatalf("update: %d", w.Code)
	}
	conf, err := os.ReadFile(filepath.Join(s.uiDir(), "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(conf), "hint_size=2\n") {
		t.Fatalf("conf lacks hint_size=2:\n%s", conf)
	}
	if v := s.loadUI(); v.HintSize != 2 {
		t.Fatalf("reloaded: %d", v.HintSize)
	}
	if w := do("POST", "/api/ui?hintSize=1", "192.0.2.1:1", ""); w.Code != 200 {
		t.Fatalf("back to default: %d", w.Code)
	}
	conf, _ = os.ReadFile(filepath.Join(s.uiDir(), "settings.conf"))
	if strings.Contains(string(conf), "hint_size") {
		t.Fatalf("default size written:\n%s", conf)
	}
}
