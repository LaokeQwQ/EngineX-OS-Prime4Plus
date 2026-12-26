//go:build !officialhelper

package dmxstudio

import (
	"os"
	"path/filepath"
	"testing"
)

func writeState(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func readState(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMaestroIDTakesOverLegacySettingsOnce(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, LegacyID)
	state := filepath.Join(base, MaestroID)
	writeState(t, legacy, map[string]string{
		"maestro.json":                      `{"address":"192.0.2.10"}`,
		"show.json":                         `{"bpm":124}`,
		dimFile:                             `{"groups":{"Wash":70}}`,
		"stage-backups/stage-20260101.json": `{"id":"stage"}`,
		"helper.pid":                        "1234",
		"plans/demo.json":                   `{"track":"Demo"}`,
	})
	// start.sh creates the state directory and its pid file before the helper runs.
	writeState(t, state, map[string]string{"helper.pid": "99"})

	if err := adoptLegacyState(state); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"maestro.json", "show.json", dimFile, "stage-backups/stage-20260101.json", "plans/demo.json"} {
		if got, want := readState(t, filepath.Join(state, name)), readState(t, filepath.Join(legacy, name)); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if got := readState(t, filepath.Join(state, "helper.pid")); got != "99" {
		t.Fatalf("own pid file overwritten: %q", got)
	}
	if _, err := os.Stat(filepath.Join(state, adoptedMarker)); err != nil {
		t.Fatalf("marker missing: %v", err)
	}
	if got := readState(t, filepath.Join(legacy, "maestro.json")); got != `{"address":"192.0.2.10"}` {
		t.Fatalf("legacy settings changed: %q", got)
	}

	// Later changes under the new id are never overwritten by the old settings.
	writeState(t, state, map[string]string{"maestro.json": `{"address":"192.0.2.20"}`})
	writeState(t, legacy, map[string]string{"maestro.json": `{"address":"192.0.2.30"}`})
	if err := adoptLegacyState(state); err != nil {
		t.Fatal(err)
	}
	if got := readState(t, filepath.Join(state, "maestro.json")); got != `{"address":"192.0.2.20"}` {
		t.Fatalf("own settings overwritten: %q", got)
	}
}

func TestMaestroIDStartsCleanWithoutLegacySettings(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, MaestroID)
	if err := adoptLegacyState(state); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, adoptedMarker)); !os.IsNotExist(err) {
		t.Fatalf("marker written without legacy settings: %v", err)
	}
}

func TestOfficialDMXStudioNeverAdoptsSettings(t *testing.T) {
	base := t.TempDir()
	writeState(t, filepath.Join(base, "other-mod"), map[string]string{"maestro.json": "{}"})
	state := filepath.Join(base, LegacyID)
	if err := adoptLegacyState(state); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, "maestro.json")); !os.IsNotExist(err) {
		t.Fatalf("the official id must keep its own state: %v", err)
	}
}

func TestMaestroIDLoadsAdoptedSettings(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, LegacyID)
	state := filepath.Join(base, MaestroID)
	old, err := newMaestro(legacy)
	if err != nil {
		t.Fatal(err)
	}
	c := old.cfg
	c.Host, c.Port, c.LeadMS = "192.0.2.10", 7672, 300
	if err := old.action("maestroConfigure", map[string]any{"config": c}, legacy); err != nil {
		t.Fatal(err)
	}
	if err := adoptLegacyState(state); err != nil {
		t.Fatal(err)
	}
	got, err := newMaestro(state)
	if err != nil {
		t.Fatal(err)
	}
	if got.cfg.Host != "192.0.2.10" || got.cfg.Port != 7672 || got.cfg.LeadMS != 300 {
		t.Fatalf("adopted Maestro settings = %+v", got.cfg)
	}
}
