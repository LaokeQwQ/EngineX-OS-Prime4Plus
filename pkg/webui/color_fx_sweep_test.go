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

// Color FX Button = Per Sweep FX (color_fx_slot=per_sweep, pioneer_fx_<type>=, engine_ui_hook.c color_fx_route.h):
// off is the default per-button style and is never written, so a settings.conf from before the feature reads and saves
// exactly as before; per_sweep and the styles are saved, checked against the same lists as the hook, and the global
// style survives a trip through per_sweep.
func TestColorFXPerSweepSettings(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir(), FXSelectorReadyFile: filepath.Join(dir, "fx-selector.ready"), ColorFXReadyFile: filepath.Join(dir, "colorfx.ready")}, nil)
	path := filepath.Join(dir, "settings.conf")
	legacy := "lang=en\npioneer_fx=spiral\ncolor_fx_slot=echo\n"
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	v := s.loadUI()
	if v.ColorFxSlot != "echo" || v.PioneerFx != "spiral" {
		t.Fatalf("legacy read %q/%q", v.ColorFxSlot, v.PioneerFx)
	}
	for _, typ := range uiPioneerFxTypes {
		if got := *v.pioneerFxOverride(typ); got != "off" {
			t.Fatalf("%s defaults to %q, want off", typ, got)
		}
	}
	// Migration: saving a file that has no per-button style writes none (only styles are saved).
	if err := s.saveUI(v); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "pioneer_fx_") || !strings.Contains(string(b), "pioneer_fx=spiral\n") || !strings.Contains(string(b), "color_fx_slot=echo\n") {
		t.Fatalf("legacy settings changed by a save:\n%s", b)
	}

	post := func(query string) (int, uiSettings) {
		w := httptest.NewRecorder()
		s.uiUpdate(w, httptest.NewRequest("POST", "/api/ui?"+query, nil))
		var got uiSettings
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got
	}
	code, got := post("colorFxSlot=per_sweep&pioneerFxFilter=filter&pioneerFxEcho=dub_echo&pioneerFxWash=space&pioneerFxNoise=off")
	if code != http.StatusOK {
		t.Fatalf("update: %d", code)
	}
	if got.ColorFxSlot != "per_sweep" || got.PioneerFx != "spiral" || got.PioneerFxFilter != "filter" || got.PioneerFxEcho != "dub_echo" ||
		got.PioneerFxWash != "space" || got.PioneerFxNoise != "off" || got.PioneerFxReverb != "off" {
		t.Fatalf("update answered %+v", got)
	}
	b, _ := os.ReadFile(path)
	lines := strings.Split(string(b), "\n")
	// the global style stays saved in per_sweep (the deck shows Off and does not play it)
	for _, want := range []string{"pioneer_fx=spiral", "color_fx_slot=per_sweep", "pioneer_fx_filter=filter", "pioneer_fx_echo=dub_echo", "pioneer_fx_wash=space"} {
		if !slices.Contains(lines, want) {
			t.Errorf("settings.conf misses %q:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "pioneer_fx_noise=") || strings.Contains(string(b), "pioneer_fx_reverb=") {
		t.Errorf("off written:\n%s", b)
	}
	reloaded := s.loadUI()
	if reloaded.ColorFxSlot != "per_sweep" || reloaded.PioneerFxFilter != "filter" || reloaded.PioneerFxEcho != "dub_echo" || reloaded.PioneerFxWash != "space" ||
		reloaded.PioneerFxNoise != "off" || reloaded.PioneerFxReverb != "off" {
		t.Fatalf("reload %+v", reloaded)
	}

	// The hook's value lists only: Global is gone, Jet Flanger is selector-only, an unknown text is refused.
	for _, bad := range []string{"pioneerFxWash=global", "pioneerFxWash=bogus", "pioneerFxReverb=jet_flanger", "pioneerFxFilter=", "pioneerFxNoise=Off", "colorFxSlot=per-sweep", "colorFxSlot=global"} {
		if code, _ := post(bad); code != http.StatusBadRequest {
			t.Errorf("%s accepted: %d", bad, code)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(b) {
		t.Fatalf("a refused update changed settings.conf:\n%s", after)
	}
	// Off removes the line.
	if code, _ := post("pioneerFxWash=off"); code != http.StatusOK {
		t.Fatalf("off: %d", code)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "pioneer_fx_wash=") || !strings.Contains(string(b), "pioneer_fx_filter=filter\n") {
		t.Fatalf("off not cleared:\n%s", b)
	}
	// Back to All: the global style is the one from before per_sweep, the per-button styles stay saved (not played).
	code, got = post("colorFxSlot=all")
	if b, _ := os.ReadFile(path); code != http.StatusOK || got.PioneerFx != "spiral" || got.PioneerFxFilter != "filter" ||
		!strings.Contains(string(b), "pioneer_fx=spiral\n") || strings.Contains(string(b), "color_fx_slot=") {
		t.Fatalf("back to all: %d %+v\n%s", code, got, b)
	}
	// A hand-edited unknown value, or the global of earlier test builds, reads as off (as the hook reads it).
	if err := os.WriteFile(path, []byte("pioneer_fx_noise=bogus\npioneer_fx_wash=global\npioneer_fx_echo=dub_echo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := s.loadUI(); v.PioneerFxNoise != "off" || v.PioneerFxWash != "off" || v.PioneerFxEcho != "dub_echo" {
		t.Fatalf("hand-edited file read as %+v", v)
	}

	// A PX board without the channel-knob hook has no Color FX: per_sweep refused, the status shows every button off.
	if err := os.WriteFile(filepath.Join(dir, "fx-selector.ready"), []byte("armhf-px-v2 JC11\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := post("colorFxSlot=per_sweep"); code != http.StatusBadRequest {
		t.Fatalf("per_sweep accepted on a PX board without Color FX: %d", code)
	}
	w := httptest.NewRecorder()
	s.uiStatus(w, httptest.NewRequest("GET", "/api/ui", nil))
	if body := w.Body.String(); !strings.Contains(body, `"fxSelectorAvailable":true`) || !strings.Contains(body, `"pioneerFxEcho":"off"`) {
		t.Fatalf("PX board without Color FX: %s", body)
	}
	// With the hook's Color FX marker the same board offers it again.
	if err := os.WriteFile(filepath.Join(dir, "colorfx.ready"), []byte("armhf-cfx-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := post("colorFxSlot=per_sweep"); code != http.StatusOK {
		t.Fatalf("per_sweep refused with Color FX: %d", code)
	}
}

// Players have no channel knob: per_sweep is refused there.
func TestColorFXPerSweepRefusedOnPlayers(t *testing.T) {
	dir := t.TempDir()
	// New reads the board once and starts goroutines that read it: each model gets its own server.
	perSweep := func(dt string) *httptest.ResponseRecorder {
		bjBoard(t, dt)
		s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
		defer s.Close()
		w := httptest.NewRecorder()
		s.uiUpdate(w, httptest.NewRequest("POST", "/api/ui?colorFxSlot=per_sweep", nil))
		return w
	}
	if w := perSweep("jp13"); w.Code != http.StatusBadRequest {
		t.Fatalf("player accepted per_sweep: %d", w.Code)
	}
	if w := perSweep("jp21"); w.Code != http.StatusOK {
		t.Fatalf("all-in-one refused per_sweep: %d %s", w.Code, w.Body)
	}
}

// Settings copy carries Color FX Button and the per-button styles between all-in-ones and skips them on players
// (#52: no channel knob).
func TestSettingsCopyColorFXPerSweep(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	source := s.loadUI()
	source.ColorFxSlot = "per_sweep"
	source.PioneerFxFilter, source.PioneerFxEcho = "filter", "dub_echo"
	payload := copyUIExport(source)
	for _, key := range []string{"colorFxSlot", "pioneerFxFilter", "pioneerFxNoise", "pioneerFxEcho", "pioneerFxWash", "pioneerFxReverb"} {
		if _, ok := payload[key]; !ok {
			t.Fatalf("%s not exported: %v", key, payload)
		}
	}
	got, skipped, err := copyUIMerge(s.loadUI(), payload, "SCLIVE4")
	if err != nil {
		t.Fatal(err)
	}
	if got.ColorFxSlot != "per_sweep" || got.PioneerFxFilter != "filter" || got.PioneerFxEcho != "dub_echo" || got.PioneerFxNoise != "off" ||
		got.PioneerFxWash != "off" || slices.Contains(skipped, "pioneerFxFilter") {
		t.Fatalf("all-in-one copy: %+v skipped=%v", got, skipped)
	}
	player, skipped, err := copyUIMerge(s.loadUI(), payload, "SC6000")
	if err != nil {
		t.Fatal(err)
	}
	if player.PioneerFxFilter != "off" || player.ColorFxSlot != "all" || !slices.Contains(skipped, "pioneerFxFilter") ||
		!slices.Contains(skipped, "pioneerFxReverb") || !slices.Contains(skipped, "colorFxSlot") {
		t.Fatalf("player copy: %+v skipped=%v", player, skipped)
	}
	for _, bad := range []string{`"echo_delay"`, `"global"`} {
		if _, _, err := copyUIMerge(s.loadUI(), map[string]json.RawMessage{"pioneerFxEcho": json.RawMessage(bad)}, "SCLIVE4"); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	// A copy from a deck without the feature has no such keys: the destination keeps its own.
	old := copyUIExport(uiSettings{PioneerFx: "space", ColorFxSlot: "all"})
	if _, ok := old["pioneerFxFilter"]; ok {
		t.Fatalf("empty override exported: %v", old)
	}
}

// The console offers the same rows as the deck, in the deck's order: Color FX Button (All, Per Sweep FX, the buttons),
// the global style (disabled showing Off with Per Sweep FX), one style per Sweep FX button (enabled only with Per
// Sweep FX), all behind the hook's Color FX marker, only the Sweep FX buttons each model has.
func TestConsoleColorFXRows(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	at := []int{}
	for _, id := range []string{"colorFxSlot", "pioneerFx", "pioneerFxFilter", "pioneerFxNoise", "pioneerFxEcho", "pioneerFxWash", "pioneerFxReverb"} {
		i := strings.Index(page, `<select id="`+id+`"`)
		if i < 0 {
			t.Fatalf("no %s select", id)
		}
		at = append(at, i)
	}
	if !slices.IsSorted(at) {
		t.Errorf("Color FX rows out of order: %v", at)
	}
	for _, want := range []string{
		"const CFX_TYPES=['Filter','Noise','Echo','Wash','Reverb'],CFX_IDS=['colorFxSlot','pioneerFx',",
		"cfxOpt($('colorFxSlot'),'all','','cfxAll');cfxOpt($('colorFxSlot'),'per_sweep','','cfxPerSweep');",
		"cfxTypes=CFX_BOARD_TYPES[v.board]||CFX_DEFAULT_TYPES,perSweep=v.colorFxSlot==='per_sweep'",
		"(id.startsWith('pioneerFx')&&id.length>9&&!cfxTypes.includes(id.slice(9)))",
		"o.hidden=o.disabled=!has",
		"$('pioneerFx').disabled=perSweep;setVal('pioneerFx',perSweep?'off':(v.pioneerFx||'off'))",
		"$('pioneerFx'+n).disabled=!perSweep;setVal('pioneerFx'+n,v['pioneerFx'+n]||'off')",
		"post('ui?'+id+'='+encodeURIComponent($(id).value))",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html misses %q", want)
		}
	}
	if strings.Contains(page, "'global'") || strings.Contains(page, "cfxGlobal") {
		t.Error("index.html still offers Global")
	}
	// the values offered are the ones /api/ui accepts
	for _, v := range uiPioneerFxOverrides[1:] {
		if !strings.Contains(page, "['"+v+"',") {
			t.Errorf("style %s not offered", v)
		}
	}
	for _, v := range uiColorFxSlots {
		if !strings.Contains(page, "'"+v+"'") && !strings.Contains(page, "'"+strings.ToUpper(v[:1])+v[1:]+"'") {
			t.Errorf("Color FX Button %s not offered", v)
		}
	}
}

// Sweep FX buttons per model, from the official manuals (Echo is the stock Dub Echo): SC LIVE 4/2 and PRIME 4/4+ Filter,
// Noise, Echo, Wash; PRIME 4 G2 Filter, Noise, Wash, Reverb (no Echo); SYSTEM ONE the five; PRIME GO / GO+ Filter and
// Wash; PRIME 2 the Filter knob. Same table as EmbeddedMain's scCfxTypesByBoard (checked in test_ui_mod.py).
func TestConsoleColorFXButtonsPerBoard(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	four := "'Filter','Noise','Echo','Wash'"
	if !strings.Contains(page, "CFX_DEFAULT_TYPES=["+four+"]") {
		t.Error("default Sweep FX buttons changed")
	}
	table := regexp.MustCompile(`CFX_BOARD_TYPES=\{([^}]*)\}`).FindStringSubmatch(page)
	if table == nil {
		t.Fatal("no CFX_BOARD_TYPES table")
	}
	for board, want := range map[string]string{
		"SCLIVE4": "CFX_DEFAULT_TYPES", "SCLIVE2": "CFX_DEFAULT_TYPES", "PRIME4": "CFX_DEFAULT_TYPES", "PRIME4PLUS": "CFX_DEFAULT_TYPES",
		"PRIME4G2": "['Filter','Noise','Wash','Reverb']", "SYSTEMONE": "['Filter','Noise','Echo','Wash','Reverb']",
		"PRIMEGO": "['Filter','Wash']", "PRIMEGOPLUS": "['Filter','Wash']", "PRIME2": "['Filter']",
	} {
		if !strings.Contains(table[1], board+":"+want) {
			t.Errorf("%s: want %s in %q", board, want, table[1])
		}
	}
	// A saved value of a button the board lacks is still accepted (an existing config is never refused).
	for board, dt := range map[string]string{"PRIME4G2": "jp24", "SYSTEMONE": "rmz2", "PRIMEGO": "jp11", "PRIME2": "jc16", "SCLIVE4": "jp21"} {
		bjBoard(t, dt)
		s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
		if s.board != board {
			t.Fatalf("%s is %q, want %s", dt, s.board, board)
		}
		w := httptest.NewRecorder()
		s.uiUpdate(w, httptest.NewRequest("POST", "/api/ui?colorFxSlot=echo&pioneerFxEcho=space&pioneerFxReverb=filter", nil))
		if w.Code != http.StatusOK {
			t.Errorf("%s: a saved Echo/Reverb value was refused: %d", board, w.Code)
		}
		s.Close()
	}
}
