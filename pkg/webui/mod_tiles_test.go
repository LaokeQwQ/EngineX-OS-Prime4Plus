package webui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/mods"
)

// The deck reads its settings anyway; the Control Center tiles of the enabled Mods come with them (#534).
func TestSettingsNameTheModTiles(t *testing.T) {
	uiDir := t.TempDir()
	s := New(Config{UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	put := func(name, text string) {
		t.Helper()
		path := filepath.Join(uiDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := func(when, list string) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/enginex/ui", nil)
		req.RemoteAddr = "127.0.0.1:4010"
		s.ServeHTTP(rec, req)
		var v map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if got := string(v["modTiles"]); got != list {
			t.Fatalf("%s: modTiles %s, want %s", when, got, list)
		}
	}
	want("no Mod", "")
	manifest, err := json.Marshal(mods.OverlayManifest{Generated: "T1", Tiles: []mods.Tile{{Mod: "a", File: "T.qml", Sum: "12"}, {Mod: "b", File: "U.qml", Sum: "34", Wide: true}}})
	if err != nil {
		t.Fatal(err)
	}
	put("mods-overlay/manifest.json", string(manifest))
	put("mods-state.json", `{"mods":{"a":{"enabled":true},"b":{"enabled":true}}}`)
	a, b := `{"mod":"a","file":"T.qml","sum":"12-T1"}`, `{"mod":"b","file":"U.qml","sum":"34-T1","wide":true}`
	want("two Mods", "["+a+","+b+"]")
	put("mods-state.json", `{"mods":{"a":{"enabled":true,"quarantined":true},"b":{"enabled":true}}}`)
	want("one set aside", "["+b+"]")
	put("settings.conf", "performance_mode=club\n")
	want("Club mode", "")
	put("settings.conf", "")
	put("mods-quarantined", "")
	want("all set aside", "")
}
