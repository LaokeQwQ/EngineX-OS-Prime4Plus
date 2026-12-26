package webui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// "5.4.0.4" is the version of five releases, and a Mod's screens stand in for EngineX's own: a log has to say which release,
// model, Performance Mode and Mods it comes from, in the download and in both copies a deck keeps for later.
func TestLogHeaderSaysReleaseModelModeAndMods(t *testing.T) {
	bjBoard(t, "jc11s")
	setBootID(t, "boot-about")
	top, ui, state := t.TempDir(), t.TempDir(), t.TempDir()
	put := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(top, "version.txt"), "5.4.0.4\n")
	put(filepath.Join(top, "bundle", "release-tag"), "v5.4.0.4-r5\n")
	put(filepath.Join(ui, "settings.conf"), "performance_mode=club\n")
	put(filepath.Join(ui, "mods-state.json"), `{"mods":{"xdj-az-ui-theme":{"enabled":true},"dmx-studio":{"enabled":true,"quarantined":true},`+
		`"switched-off":{"enabled":false},"no name boot=x":{"enabled":true}}}`)
	j := newLiveJournal(t)
	units, kernel := crashLines(60, "about")
	j.set(joinLines(units, engineLines(5, 58, "about")), kernel)
	s := New(Config{AccessToken: "console-code", UIDir: ui, StateDir: state, VersionFile: filepath.Join(top, "version.txt")}, nil)
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), logCrashBudget)
	defer cancel()

	header := func(mods string) string {
		return "# enginex-logs: version=5.4.0.4 release=v5.4.0.4-r5 model=PRIME4PLUS mode=club mods=" + mods + " boot=boot-about read="
	}
	want := header("dmx-studio(quarantined),xdj-az-ui-theme")
	if body := downloadLogText(t, s); !strings.Contains(body, "\n"+want) {
		t.Errorf("the download does not say %q:\n%.600s", want, body)
	}
	stop := engineStop{PID: 1120, Started: time.Unix(crashBootT0+5, 0), At: time.Unix(crashBootT0+60, 0)}
	if saved, _, err := s.saveCrashCopy(ctx, stop, true); !saved || err != nil {
		t.Fatalf("crash copy: saved=%v err=%v", saved, err)
	}
	if err := s.saveLogSnapshot(ctx); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{logCrashFile, logSnapshotFile} {
		text, err := readLogSnapshot(filepath.Join(state, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), "\n"+want) {
			t.Errorf("%s does not say %q:\n%.600s", name, want, text)
		}
		if name == logSnapshotFile {
			if st, ok := parseSnapshot(text); !ok || st.read == 0 || st.boot != "boot-about" {
				t.Errorf("the next copy of this boot cannot build on this one: ok=%v %+v", ok, st)
			}
		}
	}

	// No Mod, and far too many.
	if err := os.Remove(filepath.Join(ui, "mods-state.json")); err != nil {
		t.Fatal(err)
	}
	if body := downloadLogText(t, s); !strings.Contains(body, header("-")) {
		t.Errorf("without a Mod the header should end in mods=-:\n%.600s", body)
	}
	var all []string
	for i := range logAboutMods + 3 {
		all = append(all, fmt.Sprintf(`"mod-%02d":{"enabled":true}`, i))
	}
	put(filepath.Join(ui, "mods-state.json"), `{"mods":{`+strings.Join(all, ",")+`}}`)
	if about := s.logAbout(); !strings.HasSuffix(about, fmt.Sprintf(",mod-%02d,and-3-more", logAboutMods-1)) {
		t.Errorf("a long list of Mods: %s", about)
	}
}
