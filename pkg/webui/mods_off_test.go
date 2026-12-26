package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// #514: the deck says once that it started without the DJ's Mods, so the status it polls anyway has to say so: only while
// engine-ui-guard keeps them off, only when the DJ had one on, and only after this start's main view is there.
func TestUIStatusSaysTheModsAreOff(t *testing.T) {
	s, dir, _ := bootTestServer(t)
	srv := httptest.NewServer(s)
	defer srv.Close()
	const on, off = `{"mods":{"theme":{"enabled":true}}}`, `{"mods":{"theme":{"enabled":false}}}`
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{"normal start with a Mod", map[string]string{"mods-state.json": on, "boot-ready": "attempt-one\n"}, false},
		{"Mods switched off by the guard", map[string]string{"mods-state.json": on, "boot-ready": "attempt-one\n", "mods-quarantined": ""}, true},
		{"no Mod was on", map[string]string{"mods-state.json": off, "boot-ready": "attempt-one\n", "mods-quarantined": ""}, false},
		{"no Mod was ever installed", map[string]string{"boot-ready": "attempt-one\n", "mods-quarantined": ""}, false},
		{"main view not there yet", map[string]string{"mods-state.json": on, "mods-quarantined": ""}, false},
		{"main view of the start before", map[string]string{"mods-state.json": on, "boot-ready": "attempt-zero\n", "mods-quarantined": ""}, false},
		{"stock interface in safe mode", map[string]string{"mods-state.json": on, "boot-ready": "attempt-one\n", "mods-quarantined": "", "safe-mode": "ui-ready-timeout"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range []string{"mods-state.json", "boot-ready", "mods-quarantined", "safe-mode"} {
				if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			putBootTestFile(t, dir, "boot-token", "attempt-one\n")
			for name, body := range tc.files {
				putBootTestFile(t, dir, name, body)
			}
			resp, err := http.Get(srv.URL + "/v1/enginex/ui")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var v struct{ ModsOff bool }
			if err := json.NewDecoder(resp.Body).Decode(&v); err != nil || resp.StatusCode != http.StatusOK || v.ModsOff != tc.want {
				t.Fatalf("modsOff = %v, want %v (%d %v)", v.ModsOff, tc.want, resp.StatusCode, err)
			}
		})
	}
}
