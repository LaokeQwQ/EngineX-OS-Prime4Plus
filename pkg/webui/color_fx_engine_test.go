package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Older files, API clients and USB exports may specify an engine. Only styles are user choices now.
func TestColorFXEngineSetting(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir(), FXSelectorReadyFile: filepath.Join(dir, "fx-selector.ready"), ColorFXReadyFile: filepath.Join(dir, "colorfx.ready")}, nil)
	path := filepath.Join(dir, "settings.conf")
	legacy := "lang=en\npioneer_fx=dub_echo\ncolor_fx_slot=echo\n"
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	v := s.loadUI()
	if v.ColorFxEngine != "new" {
		t.Fatalf("default engine %q", v.ColorFxEngine)
	}
	if err := s.saveUI(v); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "pioneer_fx=dub_echo\n") || strings.Contains(string(b), "color_fx_engine=classic") {
		t.Fatalf("classic written:\n%s", b)
	}

	post := func(query string) (int, uiSettings) {
		w := httptest.NewRecorder()
		s.uiUpdate(w, httptest.NewRequest("POST", "/api/ui?"+query, nil))
		var got uiSettings
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got
	}
	code, got := post("colorFxEngine=new&pioneerFx=reverb")
	if code != http.StatusOK || got.ColorFxEngine != "new" || got.PioneerFx != "reverb" {
		t.Fatalf("new engine: %d %+v", code, got)
	}
	b, _ := os.ReadFile(path)
	lines := strings.Split(string(b), "\n")
	for _, want := range []string{"color_fx_engine=new", "pioneer_fx=reverb"} {
		if !slices.Contains(lines, want) {
			t.Errorf("settings.conf misses %q:\n%s", want, b)
		}
	}
	if r := s.loadUI(); r.ColorFxEngine != "new" || r.PioneerFx != "reverb" {
		t.Fatalf("reload %+v", r)
	}
	// every style of the new engine, global and per button, in and out
	for _, style := range []string{"jet", "crush", "echo", "noise", "pitch", "reverb", "sweep", "gate_comp", "auto_tune", "low_cut_echo", "mobius_saw"} {
		code, got = post("pioneerFx=" + style + "&colorFxSlot=per_sweep&pioneerFxFilter=" + style + "&pioneerFxReverb=" + style)
		if code != http.StatusOK || got.PioneerFx != style || got.PioneerFxFilter != style || got.PioneerFxReverb != style {
			t.Errorf("style %s: %d %+v", style, code, got)
		}
		lines = strings.Split(string(mustRead(t, path)), "\n")
		for _, want := range []string{"pioneer_fx=" + style, "pioneer_fx_filter=" + style, "pioneer_fx_reverb=" + style} {
			if !slices.Contains(lines, want) {
				t.Errorf("settings.conf misses %q", want)
			}
		}
	}
	// the old values read and write unchanged
	for _, style := range []string{"off", "spiral", "pitch_echo", "slip_roll", "dub_echo", "space", "filter"} {
		if code, got = post("pioneerFx=" + style); code != http.StatusOK || got.PioneerFx != style {
			t.Errorf("classic style %s: %d %+v", style, code, got)
		}
	}
	// a refused update changes nothing
	before := mustRead(t, path)
	for _, bad := range []string{"colorFxEngine=New", "colorFxEngine=", "colorFxEngine=old", "colorFxEngine=1", "pioneerFx=jet_flanger", "pioneerFx=autotune", "pioneerFxEcho=Reverb"} {
		if code, _ := post(bad); code != http.StatusBadRequest {
			t.Errorf("%s accepted: %d", bad, code)
		}
	}
	if string(mustRead(t, path)) != string(before) {
		t.Fatal("a refused update changed settings.conf")
	}
	// A legacy request cannot change the engine or lose the style.
	if code, got = post("colorFxEngine=classic"); code != http.StatusOK || got.ColorFxEngine != "new" || got.PioneerFx != "filter" || s.loadUI().ColorFxEngine != "new" {
		t.Fatalf("classic: %d %+v\n%s", code, got, mustRead(t, path))
	}
	// A hand-edited unknown value cannot select another engine.
	if err := os.WriteFile(path, []byte("color_fx_engine=turbo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := s.loadUI(); v.ColorFxEngine != "new" {
		t.Fatalf("unknown engine read as %q", v.ColorFxEngine)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The settings copy carries the engine like the other Color FX keys: validated, mixer boards only, absent from an old export.
func TestColorFXEngineSettingsCopy(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	source := s.loadUI()
	source.ColorFxEngine = "new"
	source.PioneerFxFilter = "reverb"
	exported := copyUIExport(source)
	if string(exported["colorFxEngine"]) != `"new"` {
		t.Fatalf("export %s", exported["colorFxEngine"])
	}
	got, skipped, err := copyUIMerge(s.loadUI(), exported, "SCLIVE4")
	if err != nil || got.ColorFxEngine != "new" || got.PioneerFxFilter != "reverb" {
		t.Fatalf("merge: %v %+v skipped=%v", err, got, skipped)
	}
	player, skipped, err := copyUIMerge(s.loadUI(), exported, "SC6000")
	if err != nil || player.ColorFxEngine != "new" || !slices.Contains(skipped, "colorFxEngine") {
		t.Fatalf("player: %v %+v skipped=%v", err, player, skipped)
	}
	exported["colorFxEngine"] = json.RawMessage(`"classic"`)
	if migrated, _, err := copyUIMerge(s.loadUI(), exported, "SCLIVE4"); err != nil || migrated.ColorFxEngine != "new" || migrated.PioneerFxFilter != "reverb" {
		t.Fatalf("legacy engine changed settings: %v %+v", err, migrated)
	}
	for _, bad := range []string{`"fast"`, `"New"`, `1`} {
		if _, _, err := copyUIMerge(s.loadUI(), map[string]json.RawMessage{"colorFxEngine": json.RawMessage(bad)}, "SCLIVE4"); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	oldValue := s.loadUI()
	oldValue.PioneerFx = "space"
	oldValue.ColorFxSlot = "all"
	old := copyUIExport(oldValue)
	delete(old, "colorFxEngine")
	if got, _, err := copyUIMerge(s.loadUI(), old, "SCLIVE4"); err != nil || got.ColorFxEngine != "new" {
		t.Fatalf("old export: %v %+v", err, got)
	}
}

func TestConsoleColorFXSingleList(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	if strings.Contains(page, "colorFxEngine") || strings.Contains(page, "cfxEngClassic") {
		t.Fatal("retired engine switch is still present")
	}
	for _, id := range uiPioneerFxModes {
		if id != "off" && !strings.Contains(page, "['"+id+"','") {
			t.Errorf("missing style %s", id)
		}
	}
}

// consoleTableRow returns the four texts of one key of the console's translation table T.
func consoleTableRow(t *testing.T, page, key string) []string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + key + `:\[((?:'(?:\\.|[^'\\])*',?){4})\]`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("%s is not in the translation table in four languages", key)
	}
	var out []string
	for _, s := range regexp.MustCompile(`'((?:\\.|[^'\\])*)'`).FindAllStringSubmatch(m[1], -1) {
		out = append(out, strings.ReplaceAll(s[1], `\'`, "'"))
	}
	return out
}
