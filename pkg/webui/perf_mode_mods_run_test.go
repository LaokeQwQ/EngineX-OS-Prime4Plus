package webui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// #610 No.111: /data can be full while stream-sync is observing an effective
// settings.conf in the guard's /run directory. Mod lifecycle must agree with
// PerformanceMode() without taking the UI lock under the Mods' lock.
func TestModsUseEffectivePerformanceMode(t *testing.T) {
	for _, tc := range []struct {
		name, stored, running, want string
		newer                       bool
	}{
		{"newer Club holds", "standard", "club", "club", true},
		{"newer Standard starts", "club", "standard", "standard", true},
		{"stale fallback ignored", "standard", "club", "standard", false},
		{"missing primary holds", "", "club", "club", true},
		{"primary only starts", "standard", "", "standard", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			uiDir, runDir, modDir, said := filepath.Join(base, "ui"), filepath.Join(base, "guard-run"), filepath.Join(base, "mods", "waits"), filepath.Join(base, "said")
			t.Setenv("ENGINEX_GUARD_RUN_DIR", runDir)
			for _, d := range []string{uiDir, runDir, modDir} {
				if err := os.MkdirAll(d, 0755); err != nil {
					t.Fatal(err)
				}
			}
			primary, fallback := filepath.Join(uiDir, "settings.conf"), filepath.Join(runDir, "settings.conf")
			now := time.Now()
			old := now.Add(-time.Hour)
			write := func(path, mode string, stamp time.Time) {
				t.Helper()
				if mode == "" {
					return
				}
				if err := os.WriteFile(path, []byte("performance_mode="+mode+"\n"), 0444); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			write(primary, tc.stored, old)
			runStamp := old.Add(-time.Hour)
			if tc.newer {
				runStamp = now
			}
			write(fallback, tc.running, runStamp)
			for name, body := range map[string]string{"mod.json": `{"id":"waits","version":"1.0.0","script":"run.sh"}`, "run.sh": fmt.Sprintf("echo $ENGINEX_MOD_ACTION >> %q\n", said)} {
				if err := os.WriteFile(filepath.Join(modDir, name), []byte(body), 0755); err != nil {
					t.Fatal(err)
				}
			}
			s := &Server{cfg: Config{UIDir: uiDir, MediaRoot: filepath.Join(base, "media"), StateDir: filepath.Join(base, "state")}}
			if got := s.PerformanceMode(); got != tc.want {
				t.Fatalf("effective mode: %s, want %s", got, tc.want)
			}
			if err := s.modsManager().SetModEnabled("waits", true); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(said)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			want := "start"
			if tc.want == "club" {
				want = ""
			}
			if got := strings.TrimSpace(string(b)); got != want {
				t.Errorf("mod script ran %q in effective %s; want %q", got, tc.want, want)
			}
			if !s.modsManager().IsModEnabled("waits") {
				t.Fatal("the enabled switch did not stay on")
			}
			for path, mode := range map[string]string{primary: tc.stored, fallback: tc.running} {
				b, err := os.ReadFile(path)
				if mode == "" {
					if !os.IsNotExist(err) {
						t.Errorf("initially absent settings appeared: %s", path)
					}
					continue
				}
				if err != nil || string(b) != "performance_mode="+mode+"\n" {
					t.Errorf("settings rewritten: %s: %q %v", path, b, err)
				}
			}
		})
	}
}
