package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #594: the source label beside the Stems icon in the unit's track lists (Web Console -> Show Stems Source). On by default, a
// settings.conf without the key reads as on, and only the off state is written (show_stems_source=0), which the unit's screen
// reads (scShowStemsSource in tools/ui-mod/build_packs.py).
func TestShowStemsSourceSwitch594(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	conf := func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
		return string(b)
	}
	get := func() any {
		t.Helper()
		resp, err := http.Get(srv.URL + "/v1/enginex/ui")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		return got["showStemsSource"]
	}
	if got := get(); got != true {
		t.Fatalf("a unit without the key shows the label: showStemsSource=%v", got)
	}
	if code, _ := uiPost(t, srv.URL, "showStemsSource=0"); code != http.StatusOK || get() != false || !strings.Contains(conf(), "show_stems_source=0\n") {
		t.Fatalf("turn off: HTTP %d, showStemsSource=%v, settings.conf=%q", code, get(), conf())
	}
	if uiPost(t, srv.URL, "stemsEqMode=1"); !strings.Contains(conf(), "show_stems_source=0\n") {
		t.Fatal("another setting dropped show_stems_source=0")
	}
	if code, _ := uiPost(t, srv.URL, "showStemsSource=banana"); code != http.StatusBadRequest || get() != false {
		t.Fatalf("a refused value: HTTP %d, showStemsSource=%v", code, get())
	}
	if code, _ := uiPost(t, srv.URL, "showStemsSource=1"); code != http.StatusOK || get() != true || strings.Contains(conf(), "show_stems_source") {
		t.Fatalf("turn on: HTTP %d, showStemsSource=%v; the default must not be written: %q", code, get(), conf())
	}
	// What the file may say: only 0 and false hide it, a value nobody knows does not.
	for val, want := range map[string]bool{"0": false, "false": false, "FALSE": false, "1": true, "true": true, "banana": true, "": true} {
		if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("show_stems_source="+val+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := s.loadUI().ShowStemsSource; got != want {
			t.Errorf("show_stems_source=%q: shown=%v, want %v", val, got, want)
		}
	}
}

// Settings Copy carries it. An older version refuses a whole copy over a key it does not know, so the key travels only while
// the label is hidden, and a copy without it means shown.
func TestShowStemsSourceCopy594(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	usual := s.loadUI() // a unit's settings as they come
	off := usual
	off.ShowStemsSource = false
	hidden := copyUIForBoard(off, "PRIME4")
	if string(hidden["showStemsSource"]) != "false" {
		t.Fatalf("a hidden label does not travel: %s", hidden["showStemsSource"])
	}
	shown := copyUIForBoard(usual, "PRIME4")
	if _, ok := shown["showStemsSource"]; ok {
		t.Fatal("the usual value travels, and an older unit would refuse the copy")
	}
	// The deck's own undo keeps both values.
	if got := copyUIExport(usual); string(got["showStemsSource"]) != "true" {
		t.Fatalf("undo loses the usual value: %s", got["showStemsSource"])
	}
	for _, board := range []string{"PRIME4", "SC5000", "PRIME4G2", "SCLIVE4"} {
		got, _, err := copyUIMerge(usual, hidden, board)
		if err != nil || got.ShowStemsSource {
			t.Errorf("%s: hidden label not taken over: shown=%v err=%v", board, got.ShowStemsSource, err)
		}
		got, _, err = copyUIMerge(off, shown, board)
		if err != nil || !got.ShowStemsSource {
			t.Errorf("%s: a copy from a unit that shows it keeps it hidden: err=%v", board, err)
		}
	}
	// A copy that carries other settings only (not a unit's whole set) leaves it alone.
	only := map[string]json.RawMessage{"stemsEqMode": json.RawMessage("true")}
	if got, _, err := copyUIMerge(off, only, "PRIME4"); err != nil || got.ShowStemsSource {
		t.Errorf("a partial copy changed it: shown=%v err=%v", got.ShowStemsSource, err)
	}
}

func TestShowStemsSourceConsoleRow594(t *testing.T) {
	b, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	for _, want := range []string{
		`<input type="checkbox" data-toggle="showStemsSource">`,
		"tShowStemsSource:['Show Stems Source','显示分轨来源','顯示分軌來源','Mostrar el origen de los Stems']",
		"sShowStemsSource:[",
		"tg('showStemsSource').closest('.setting').hidden=off.includes('stems');",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html missing %q", want)
		}
	}
	// With the other Stems settings of the unit, right after "A list of the Stems Manager".
	if i, j := strings.Index(page, `id="stemsComputers"`), strings.Index(page, `data-toggle="showStemsSource"`); i < 0 || j < i || strings.Count(page[i:j], `class="setting"`) != 1 {
		t.Error("the row is not right after the Stems Manager's list")
	}
}
