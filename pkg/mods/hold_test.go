package mods

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// #606 No. 47: Performance Mode Club stops the Mods, but a Mod that was switched on, updated or freed from quarantine meanwhile started all the same.
func TestNoModStartsWhileModsAreOnHold(t *testing.T) {
	mgr := NewManager("", filepath.Join(t.TempDir(), "ui"))
	var actions []string
	mgr.runScript = func(mod Mod, action string) error { actions = append(actions, mod.ID+":"+action); return nil }
	hold := true
	mgr.HoldWhile(func() bool { return hold })
	did := func(what, want string) {
		t.Helper()
		if got := strings.Join(actions, ","); got != want {
			t.Fatalf("%s: scripts run %q, want %q", what, got, want)
		}
		actions = nil
	}
	archive := func(version string) *bytes.Reader {
		return bytes.NewReader(testArchive(t, map[string]string{"mod.json": `{"id":"held","version":"` + version + `","script":"run.sh"}`, "run.sh": "exit 0"}, ""))
	}
	if _, err := mgr.InstallArchive(archive("1.0.0")); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetModEnabled("held", true); err != nil {
		t.Fatal(err)
	}
	did("switched on while on hold", "")
	if !mgr.IsModEnabled("held") {
		t.Fatal("the switch did not stay on: the Mod would not come back with Standard")
	}
	if _, err := mgr.InstallArchive(archive("1.0.1")); err != nil {
		t.Fatal(err)
	}
	did("updated while on hold", "held:stop")
	if !mgr.IsModEnabled("held") {
		t.Fatal("the update switched the Mod off")
	}
	if err := mgr.ResetQuarantine(); err != nil {
		t.Fatal(err)
	}
	did("quarantine lifted while on hold", "")
	mgr.StartEnabled()
	did("started again while on hold", "")

	hold = false
	mgr.StartEnabled() // back to Standard
	did("the hold is over", "held:start")

	hold = true
	mgr.StopEnabled()
	did("the hold begins", "held:stop")
	if err := mgr.SetModEnabled("held", false); err != nil {
		t.Fatal(err)
	}
	did("switched off while on hold", "held:stop")
	if mgr.IsModEnabled("held") {
		t.Fatal("the Mod is still on")
	}
	hold = false
	mgr.StartEnabled()
	did("a Mod that was switched off meanwhile", "")
}
