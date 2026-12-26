package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The models of the Go side and the board rows of the hook (tools/ui-mod/trackgain.h, sc_tg_boards) are two lists of the same
// thing: a model the hook enables must show the option, and the other way round. imagePrefixes ties the product codes to the models.
func TestTrackGainBoardsMatchTheHook(t *testing.T) {
	b, err := os.ReadFile("../../tools/ui-mod/trackgain.h")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	tableCodes := func(marker string) []string {
		i := strings.Index(text, marker)
		if i < 0 {
			t.Fatalf("no %s in trackgain.h", marker)
		}
		var codes []string
		for _, m := range regexp.MustCompile(`(?m)^\s*\{"([A-Z0-9]+)",`).FindAllStringSubmatch(text[i:i+strings.Index(text[i:], "};")], -1) {
			codes = append(codes, m[1])
		}
		return codes
	}
	prefixOf := func(code string) string {
		prefix := imagePrefixes["inmusic,"+strings.ToLower(code)]
		if prefix == "" {
			t.Fatalf("hook board %s is not a model the console knows", code)
		}
		return prefix
	}
	codes, gen1, az04, players := tableCodes("sc_tg_boards[] = {"), tableCodes("sc_tg_boards_gen1[] = {"), tableCodes("sc_tg_boards_az04[] = {"), tableCodes("sc_tg_boards_players[] = {")
	if len(codes) != 6 || len(gen1) != 4 || len(az04) != 2 || len(players) != 4 {
		t.Fatalf("board rows %v, Gen-1 %v, AZ04 %v, players %v", codes, gen1, az04, players)
	}
	checkGroup := func(tableCodes []string, goMap map[string]bool, name string) {
		var fromHook []string
		for _, code := range tableCodes {
			prefix := prefixOf(code)
			if !goMap[prefix] || !trackGainBoardOn(prefix) || !boardCapabilities(prefix).TrackGain {
				t.Errorf("%s: hook enables %s (%s), Go table/capability disagrees", name, code, prefix)
			}
			fromHook = append(fromHook, prefix)
		}
		for prefix, on := range goMap {
			if on && !slices.Contains(fromHook, prefix) {
				t.Errorf("%s: Go enables %s, hook table lacks it", name, prefix)
			}
		}
	}
	if !strings.Contains(text, "#define SC_TG_GEN1_ENABLED 1") || !trackGainGen1Enabled {
		t.Errorf("Gen-1 switch mismatch: hook enabled=%v, console=%v", strings.Contains(text, "#define SC_TG_GEN1_ENABLED 1"), trackGainGen1Enabled)
	}
	checkGroup(codes, trackGainBoards, "gen2-armhf")
	checkGroup(gen1, trackGainBoardsGen1, "gen1-mixer")
	checkGroup(az04, trackGainBoardsAZ04, "az04")
	checkGroup(players, trackGainBoardsPlayers, "players")
}

func tgGet(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, b.String()
}

func tgDo(t *testing.T, method, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, b.String()
}

// Unknown / unsupported board models refuse Track Gain on Load cleanly: the setting stays off,
// the capability is false, and every /trackgain endpoint answers 501.
func TestTrackGainRefusedOnUnknownBoard(t *testing.T) {
	for _, dt := range []string{"unknown99"} {
		t.Run(dt, func(t *testing.T) {
			bjBoard(t, dt)
			srv, ui, _ := tgServer(t)
			// A settings.conf copied from another deck says track_gain=0: the status still says off, with no capability.
			if err := os.WriteFile(filepath.Join(ui, "settings.conf"), []byte("track_gain=0\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			code, v := uiPost(t, srv.URL, "")
			if code != 200 || v.TrackGain != "off" || v.Capabilities.TrackGain || v.TrackGainWatch {
				t.Fatalf("status: code=%d trackGain=%q capabilities.trackGain=%v watch=%v", code, v.TrackGain, v.Capabilities.TrackGain, v.TrackGainWatch)
			}
			// Asking for it is accepted (a client that does not know the model) but changes nothing, and writes no line.
			code, v = uiPost(t, srv.URL, "trackGain=-3")
			if code != 200 || v.TrackGain != "off" {
				t.Fatalf("trackGain=-3: code=%d got %q", code, v.TrackGain)
			}
			if b, _ := os.ReadFile(filepath.Join(ui, "settings.conf")); strings.Contains(string(b), "track_gain") {
				t.Fatalf("settings.conf keeps the setting:\n%s", b)
			}
			if code, _ := uiPost(t, srv.URL, "trackGain=7"); code != 400 {
				t.Fatalf("a bad value is still refused: %d", code)
			}
			for _, c := range []struct{ method, path string }{
				{"POST", "/v1/enginex/trackgain?deck=1&clear=1"},
				{"GET", "/v1/enginex/trackgain/status"},
				{"POST", "/v1/enginex/trackgain/backfill"},
				{"GET", "/v1/enginex/trackgain/backfill"},
				{"DELETE", "/v1/enginex/trackgain/backfill"},
			} {
				code, body := tgDo(t, c.method, srv.URL+c.path)
				if code != http.StatusNotImplemented || !strings.Contains(body, "not available on this model") {
					t.Errorf("%s %s: %d %s", c.method, c.path, code, body)
				}
			}
			// The console's /api/trackgain/backfill routes (behind the login) use the same handlers.
			for _, h := range []func(http.ResponseWriter, *http.Request){(&Server{}).trackGainBackfillPost, (&Server{}).trackGainBackfillGet, (&Server{}).trackGainBackfillDelete} {
				w := httptest.NewRecorder()
				h(w, httptest.NewRequest(http.MethodGet, "/api/trackgain/backfill", nil))
				if w.Code != http.StatusNotImplemented {
					t.Errorf("console backfill handler: %d", w.Code)
				}
			}
			// Nothing was measured, queued or written for the hook.
			if _, err := os.Stat(trackGainFeedPath); !os.IsNotExist(err) {
				t.Errorf("the feed was written: %v", err)
			}
			if copyUISupported("trackGain", imagePrefix(deviceCompatible())) {
				t.Errorf("settings copy offers trackGain")
			}
		})
	}
}

// All 16 EngineX models keep the option, the capability, and the /trackgain endpoints.
func TestTrackGainAvailableOnAll16Models(t *testing.T) {
	all16 := []string{
		"jp21", "jp20", "jc11s", "jp11s", "nh08s", "nh10",
		"jc11", "jc16", "jp11", "nh08",
		"jp24", "rmz2",
		"jp07", "jp08", "jp13", "jp14",
	}
	for _, dt := range all16 {
		t.Run(dt, func(t *testing.T) {
			bjBoard(t, dt)
			srv, _, _ := tgServer(t)
			code, v := uiPost(t, srv.URL, "trackGain=-3")
			if code != 200 || v.TrackGain != "-3" || !v.Capabilities.TrackGain {
				t.Fatalf("code=%d trackGain=%q capabilities.trackGain=%v", code, v.TrackGain, v.Capabilities.TrackGain)
			}
			if code, body := tgDo(t, "POST", srv.URL+"/v1/enginex/trackgain?deck=1&clear=1"); code != 200 {
				t.Fatalf("trackgain post: %d %s", code, body)
			}
			if code, body := tgGet(t, srv.URL+"/v1/enginex/trackgain/status"); code != 200 {
				t.Fatalf("status: %d %s", code, body)
			}
			if code, body := tgGet(t, srv.URL+"/v1/enginex/trackgain/backfill"); code != 200 {
				t.Fatalf("backfill state: %d %s", code, body)
			}
			if !copyUISupported("trackGain", imagePrefix(deviceCompatible())) {
				t.Errorf("settings copy skips trackGain")
			}
		})
	}
}

// trackGainLive in the status: the hook patches Track Gain on Load in only when the setting is on as Engine starts (live=track-gain
// in the hook's state file). Without it a setting turned on needs an Engine restart; with no Engine state there is nothing to restart.
func TestTrackGainLiveFollowsTheHookState(t *testing.T) {
	_, state := hookFeatureFiles(t, true)
	srv, _, _ := tgServer(t)
	live := func() bool {
		t.Helper()
		code, v := uiPost(t, srv.URL, "")
		if code != 200 {
			t.Fatalf("status %d", code)
		}
		return v.TrackGainLive
	}
	if !live() {
		t.Fatal("no hook state: nothing to restart, live expected")
	}
	for _, c := range []struct {
		state string
		want  bool
	}{
		{"pid=4242\nbuild=\noff=\n", false},                          // Engine started with the setting Off: not patched
		{"pid=4242\nbuild=\noff=\nlive=track-gain\n", true},          // patched in
		{"pid=4242\nbuild=\noff=\non=shadow-paused-follow\n", false}, // another feature's line does not count
		{"pid=4242\nbuild=\noff=\non=shadow-paused-follow\nlive=track-gain\n", true},
		{"pid=99\nbuild=\noff=\n", true}, // an Engine that no longer runs: nothing to restart
	} {
		if err := os.WriteFile(state, []byte(c.state), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := live(); got != c.want {
			t.Errorf("%q: live %v, want %v", c.state, got, c.want)
		}
	}
	// The applied-gain file of an earlier Engine is not an answer of this one: while the hook is not live the badge has none.
	tgAppliedFile(t)
	if code, _ := tgPost(t, srv.URL, "deck=1&databaseUuid="+tgUUID+"&trackId=1"); code != 200 {
		t.Fatal("post")
	}
	_, serial, _, _ := tgFeed(t, 0)
	tgApplied(t, 0, trackGainAppliedActive, serial, 5.0, -14, 6)
	hookState := func(text string) {
		if err := os.WriteFile(state, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hookState("pid=4242\nbuild=\noff=\nlive=track-gain\n")
	if code, body := tgGet(t, srv.URL+"/v1/enginex/trackgain/status?deck=1"); code != 200 || !strings.Contains(body, `"appliedDb":5`) {
		t.Fatalf("a live hook's answer is lost: %d %s", code, body)
	}
	hookState("pid=4242\nbuild=\noff=\n")
	if code, body := tgGet(t, srv.URL+"/v1/enginex/trackgain/status?deck=1"); code != 200 || strings.Contains(body, `"appliedDb":5`) {
		t.Fatalf("a stale applied file reached the badge: %d %s", code, body)
	}
}
