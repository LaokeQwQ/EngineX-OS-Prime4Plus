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

// #542: a PRIME GO owner wanted the room back that the previous / next arrows (#146) take from the track's name. The switch is on by
// default, a settings.conf without the key reads as on, and only the off state is written (track_arrows=0), which the unit's
// screen reads (scTrackArrows in tools/ui-mod/build_packs.py).
func TestTrackArrowsSwitch542(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "settings.conf")
	cfg := Config{AccessToken: "secret-code", UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer func() { srv.Close() }()

	call := func(method, query string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/api/ui"+query, nil)
		req.Header.Set("Authorization", "Bearer secret-code")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		v := map[string]any{}
		_ = json.NewDecoder(resp.Body).Decode(&v)
		return resp.StatusCode, v
	}
	has := func(line string) bool {
		t.Helper()
		b, err := os.ReadFile(conf)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return slices.Contains(strings.Split(string(b), "\n"), line)
	}

	if _, v := call("GET", ""); v["trackArrows"] != true {
		t.Fatalf("a deck without the key shows the arrows: trackArrows=%v", v["trackArrows"])
	}
	if code, v := call("POST", "?trackArrows=0"); code != 200 || v["trackArrows"] != false || !has("track_arrows=0") {
		t.Fatalf("turn off: status %d, trackArrows=%v, written %v", code, v["trackArrows"], has("track_arrows=0"))
	}
	// A restart of the web service keeps it, and so does a save of another setting.
	srv.Close()
	srv = httptest.NewServer(New(cfg, nil))
	if _, v := call("GET", ""); v["trackArrows"] != false {
		t.Fatalf("after a restart: trackArrows=%v", v["trackArrows"])
	}
	if call("POST", "?cueCountdown=0"); !has("track_arrows=0") {
		t.Fatal("another setting dropped track_arrows=0")
	}
	if code, _ := call("POST", "?trackArrows=banana"); code != 400 {
		t.Fatalf("invalid value: status %d", code)
	}
	if code, v := call("POST", "?trackArrows=1"); code != 200 || v["trackArrows"] != true || has("track_arrows=0") || has("track_arrows=1") {
		t.Fatalf("turn on: status %d, trackArrows=%v; the default must not be written", code, v["trackArrows"])
	}
}

// The switch is in the Web Console, named in all four languages, and only on units without previous / next buttons of their own.
func TestTrackArrowsConsoleRow542(t *testing.T) {
	b, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	if strings.Count(page, `<b data-i18n="tTrackArrows"></b><span class="sub" data-i18n="sTrackArrows"></span></div><label class="sw"><input type="checkbox" data-toggle="trackArrows">`) != 1 {
		t.Fatal("no switch for the arrows in the console")
	}
	if !regexp.MustCompile(`const toggleKeys=\[[^\]]*'trackArrows'`).MatchString(page) {
		t.Fatal("the switch is not filled from the settings")
	}
	if !strings.Contains(page, `tg('trackArrows').closest('.setting').hidden=caps.trackSkipKeys!==false`) {
		t.Fatal("the switch shows on units that have the buttons")
	}
	for _, key := range []string{"tTrackArrows", "sTrackArrows"} {
		if !regexp.MustCompile(`(?m)^` + key + `:\['((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)'\],$`).MatchString(page) {
			t.Fatalf("%s is not translated into four languages", key)
		}
	}
	for board, keys := range map[string]bool{"PRIMEGO": false, "PRIMEGOPLUS": false, "MIXSTREAMPRO": false, "MIXSTREAMPROPLUS": false, "MIXSTREAMPROGO": false, "PRIME4": true, "SC5000": true, "SYSTEMONE": true} {
		if boardCapabilities(board).TrackSkipKeys != keys {
			t.Errorf("%s: TrackSkipKeys = %v", board, !keys)
		}
	}
}
