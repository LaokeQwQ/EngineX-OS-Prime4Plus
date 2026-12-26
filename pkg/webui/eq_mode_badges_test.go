package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// #463: the status bar's channel EQ/Stems mode badges ("1 EQ 2 ST") show only with
// eq_mode_badges=1. The key is absent unless the switch is on, and the deck and the
// Web Console change it with the same /v1/enginex/ui call.
func TestEqModeBadgesKeyAbsentIsOff(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	if s.loadUI().EqModeBadges {
		t.Fatal("no settings.conf: eqModeBadges on, want off")
	}
	// Another setting saved: the badge key is still not written.
	srv := httptest.NewServer(s)
	defer srv.Close()
	if code, _ := uiPost(t, srv.URL, "stemsEqMode=1"); code != http.StatusOK {
		t.Fatalf("stemsEqMode: HTTP %d", code)
	}
	conf, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(conf), "eq_mode_badges") {
		t.Fatalf("settings.conf writes eq_mode_badges while it is off:\n%s", conf)
	}
	// Go reads on only for "1" or "true" in any case, as the deck's settings.conf reader does.
	for val, want := range map[string]bool{"1": true, "true": true, "TRUE": true, "0": false, "false": false, "yes": false, "": false} {
		if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("eq_mode_badges="+val+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := s.loadUI().EqModeBadges; got != want {
			t.Errorf("eq_mode_badges=%q: on=%v, want %v", val, got, want)
		}
	}
}

func TestEqModeBadgesWebConsoleRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	state := func() (bool, string) {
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
		conf, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
		on, _ := got["eqModeBadges"].(bool)
		if _, ok := got["eqModeBadges"]; !ok {
			t.Fatal("GET /v1/enginex/ui has no eqModeBadges")
		}
		return on, string(conf)
	}
	if on, _ := state(); on {
		t.Fatal("default: on, want off")
	}
	if code, v := uiPost(t, srv.URL, "eqModeBadges=1"); code != http.StatusOK || !v.EqModeBadges {
		t.Fatalf("on: HTTP %d eqModeBadges=%v", code, v.EqModeBadges)
	}
	if on, conf := state(); !on || !strings.Contains(conf, "eq_mode_badges=1\n") {
		t.Fatalf("on: GET=%v settings.conf=%q", on, conf)
	}
	if code, v := uiPost(t, srv.URL, "eqModeBadges=0"); code != http.StatusOK || v.EqModeBadges {
		t.Fatalf("off: HTTP %d eqModeBadges=%v", code, v.EqModeBadges)
	}
	if on, conf := state(); on || strings.Contains(conf, "eq_mode_badges") {
		t.Fatalf("off: GET=%v settings.conf=%q", on, conf)
	}
	// The settings.conf name is accepted too, like the other two-state rows.
	if code, v := uiPost(t, srv.URL, "eq_mode_badges=true"); code != http.StatusOK || !v.EqModeBadges {
		t.Fatalf("legacy name: HTTP %d eqModeBadges=%v", code, v.EqModeBadges)
	}
	if code, _ := uiPost(t, srv.URL, "eqModeBadges=maybe"); code != http.StatusBadRequest {
		t.Fatalf("invalid: HTTP %d, want 400", code)
	}
	if on, _ := state(); !on {
		t.Fatal("a refused value changed the setting")
	}
}

func TestEqModeBadgesCopyAndWebConsoleRow(t *testing.T) {
	payload := copyUIExport(uiSettings{EqModeBadges: true})
	if string(payload["eqModeBadges"]) != "true" {
		t.Fatalf("settings copy omits eqModeBadges: %s", payload["eqModeBadges"])
	}
	only := map[string]json.RawMessage{"eqModeBadges": payload["eqModeBadges"]}
	for board, copied := range map[string]bool{"SCLIVE4": true, "PRIME4": true, "PRIME4G2": true, "SC5000": false} {
		got, skipped, err := copyUIMerge(uiSettings{}, only, board)
		if err != nil {
			t.Fatalf("%s: %v", board, err)
		}
		if got.EqModeBadges != copied || slices.Contains(skipped, "eqModeBadges") == copied {
			t.Errorf("%s: eqModeBadges=%v skipped=%v, want copied=%v (players have no channel strips)", board, got.EqModeBadges, skipped, copied)
		}
	}
	html, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`data-toggle="eqModeBadges"`,
		"Show EQ/Stems Mode Badges", "显示 EQ/分轨模式标识", "顯示 EQ/分軌模式標識", "Mostrar indicadores de modo EQ/Stems",
		// Shown where the deck shows its row: a board with Stems EQ and the stems-eq feature on.
		"tg('eqModeBadges').closest('.setting').hidden=caps.stemsEq===false||off.includes('stems-eq');",
	} {
		if !strings.Contains(string(html), want) {
			t.Errorf("index.html missing %q", want)
		}
	}
	// Next to FX Off on Track Load, the deck's neighbouring row (the Console has no Stems EQ Mode row).
	if i, j := strings.Index(string(html), `data-toggle="fxOffOnLoad"`), strings.Index(string(html), `data-toggle="eqModeBadges"`); i < 0 || j < i || strings.Count(string(html[i:j]), `class="setting"`) != 1 {
		t.Errorf("eqModeBadges row is not right after fxOffOnLoad")
	}
}
