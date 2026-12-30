package webui

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBoardCapabilitiesDVS(t *testing.T) {
	for _, b := range []string{"PRIME4", "PRIME4PLUS", "SCLIVE4", "PRIME4G2", "SYSTEMONE"} {
		if !boardCapabilities(b).DVS {
			t.Errorf("board %s should advertise DVS capability", b)
		}
	}
	for _, b := range []string{"SC5000", "SC5000M", "SC6000", "SC6000M"} {
		if boardCapabilities(b).DVS {
			t.Errorf("standalone player %s must not advertise DVS capability", b)
		}
	}
	// Offered until 5.4.0.5. The first three capture their own finished mix, and DVS muted it in their recordings; the
	// others have no input for a turntable.
	for _, b := range []string{"PRIMEGO", "PRIMEGOPLUS", "PRIME2", "SCLIVE2", "MIXSTREAMPRO", "MIXSTREAMPROPLUS", "MIXSTREAMPROGO"} {
		if boardCapabilities(b).DVS {
			t.Errorf("board %s has no turntable input the software hears by itself", b)
		}
	}
}

// The decks that have an input for a turntable, and no other row.
func TestDVSDecksOfEveryModel(t *testing.T) {
	for board, want := range map[string]int{"PRIME4": 4, "PRIME4PLUS": 4, "PRIME4G2": 4, "SCLIVE4": 2, "SYSTEMONE": 2, "PRIMEGO": 0, "SC5000": 0} {
		if got := boardCapabilities(board).DVSDecks; got != want {
			t.Errorf("%s offers DVS on %d decks, want %d", board, got, want)
		}
	}
}

// SYSTEM ONE and SC LIVE 4 take a second turntable, Deck 2's, on MIC 1 (left) and MIC 2 (right), which are silent meanwhile. Versions up to 5.4.0.4 offered DVS for
// four decks everywhere, and a dvs_deck2 of theirs may still stand in the file: nobody's microphones go silent for that one.
func TestDVSDeck2OnTheMicrophones(t *testing.T) {
	for board := range dvsBoards {
		if c := boardCapabilities(board); c.DVSMics != (board == "SYSTEMONE" || board == "SCLIVE4") {
			t.Errorf("%s: %v", board, c.DVSMics)
		}
	}
	for _, unit := range []string{"inmusic,rmz2\x00inmusic,az04\x00", "inmusic,jp21\x00inmusic,az05\x00"} {
		t.Run(unit[8:12], func(t *testing.T) { testDVSDeck2OnTheMicrophones(t, unit) })
	}
}

func testDVSDeck2OnTheMicrophones(t *testing.T, unit string) {
	oldCompat := deviceCompatiblePath
	defer func() { deviceCompatiblePath = oldCompat }()
	dir := t.TempDir()
	deviceCompatiblePath = filepath.Join(dir, "compatible")
	file := filepath.Join(dir, "settings.conf")
	put := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(deviceCompatiblePath, unit)
	put(file, "dvs_deck1=serato\ndvs_deck2=auto\ndvs_deck3=auto\n")
	s := New(Config{AccessToken: "t", UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	if v := s.loadUI(); v.DVSDeck1 != "serato" || v.DVSDeck2 != "off" || v.DVSDeck3 != "off" {
		t.Errorf("left from an older version: %q %q %q", v.DVSDeck1, v.DVSDeck2, v.DVSDeck3)
	}
	set := func(query string, want int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?"+query, nil)
		req.RemoteAddr = "127.0.0.1:9999"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("%s gives %d, want %d: %s", query, w.Code, want, w.Body.String())
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return "\n" + string(raw)
	}
	if raw := set("dvsDeck1=traktor", http.StatusOK); strings.Contains(raw, "\ndvs_deck2=") || strings.Contains(raw, "\ndvs_mics=") {
		t.Errorf("the next change of something else keeps the old line, or makes one of its own:%s", raw)
	}
	if raw := set("dvsDeck2=pioneer&dvsStart2=5", http.StatusOK); !strings.Contains(raw, "\ndvs_mics=pioneer\n") || !strings.Contains(raw, "\ndvs_start2=5\n") || strings.Contains(raw, "\ndvs_deck2=") {
		t.Errorf("Deck 2 on:%s", raw)
	}
	if v := s.loadUI(); v.DVSDeck1 != "traktor" || v.DVSDeck2 != "pioneer" || v.DVSStart2 != 5 {
		t.Errorf("read again: %q %q %d", v.DVSDeck1, v.DVSDeck2, v.DVSStart2)
	}
	if raw := set("dvsDeck2=off", http.StatusOK); strings.Contains(raw, "dvs_mics") || s.loadUI().DVSDeck2 != "off" {
		t.Errorf("Deck 2 off:%s", raw)
	}
	set("dvsDeck3=auto", http.StatusBadRequest)
	set("dvsDeck4=pioneer", http.StatusBadRequest)
	put(file, "dvs_mics=scratch\n")
	if v := s.loadUI(); v.DVSDeck2 != "off" {
		t.Errorf("no such record: %q", v.DVSDeck2)
	}
	put(deviceCompatiblePath, "inmusic,jp24\x00") // the name means nothing elsewhere
	put(file, "dvs_deck2=serato\ndvs_mics=pioneer\n")
	if v := s.loadUI(); v.DVSDeck2 != "serato" {
		t.Errorf("PRIME 4 G2: %q", v.DVSDeck2)
	}
}

// "Track start" (#333, #506): whole seconds, 0 to 30, a deck each, 10 when nobody chose or the value is wrong; kept over a restart.
func TestDVSTrackStart(t *testing.T) {
	oldCompat := deviceCompatiblePath
	defer func() { deviceCompatiblePath = oldCompat }()
	unit := func(code, conf string) (*Server, string) {
		dir := t.TempDir()
		deviceCompatiblePath = filepath.Join(dir, "compatible")
		file := filepath.Join(dir, "settings.conf")
		for name, text := range map[string]string{deviceCompatiblePath: "inmusic," + code + "\x00", file: conf} {
			if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s := New(Config{AccessToken: "t", UIDir: dir, StateDir: t.TempDir()}, nil)
		t.Cleanup(func() { s.Close() })
		return s, file
	}
	starts := func(s *Server) (out [4]int) {
		v := s.loadUI()
		for i, n := range v.dvsStarts() {
			out[i] = *n
		}
		return out
	}
	set := func(s *Server, query string) (int, string) {
		req := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?"+query, nil)
		req.RemoteAddr = "127.0.0.1:9999"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	for conf, want := range map[string][4]int{
		"":                              {10, 10, 10, 10},
		"dvs_start1=0\ndvs_start4=30\n": {0, 10, 10, 30},
		"dvs_start1=31\ndvs_start2=-1\ndvs_start3=5.5\ndvs_start4=ten\n": {10, 10, 10, 10},
		"dvs_start2=\ndvs_start3= 7\n":                                   {10, 10, 7, 10},
	} {
		if s, _ := unit("jc11", conf); starts(s) != want {
			t.Errorf("%q reads as %v, want %v", conf, starts(s), want)
		}
	}

	s, file := unit("jc11", "dvs_deck1=auto\n")
	if code, body := set(s, "dvsStart1=0&dvsStart2=17&dvs_start3=30"); code != http.StatusOK || !strings.Contains(body, `"dvsStart1":0`) || !strings.Contains(body, `"dvsStart2":17`) || !strings.Contains(body, `"dvsStart4":10`) {
		t.Fatalf("setting them: %d %s", code, body)
	}
	raw, _ := os.ReadFile(file)
	for _, line := range []string{"dvs_deck1=auto\n", "dvs_start1=0\n", "dvs_start2=17\n", "dvs_start3=30\n"} {
		if !strings.Contains(string(raw), line) {
			t.Errorf("settings.conf has no %q:\n%s", line, raw)
		}
	}
	if strings.Contains(string(raw), "dvs_start4") {
		t.Errorf("the usual 10 s is not written:\n%s", raw)
	}
	again := New(Config{AccessToken: "t", UIDir: filepath.Dir(file), StateDir: t.TempDir()}, nil)
	defer again.Close()
	if got := starts(again); got != [4]int{0, 17, 30, 10} {
		t.Errorf("after a restart: %v", got)
	}
	if code, _ := set(s, "dvsDeck1=off"); code != http.StatusOK || starts(s) != [4]int{0, 17, 30, 10} {
		t.Errorf("DVS off for the deck: %d, %v: the choice stays for the next time", code, starts(s))
	}
	if code, _ := set(s, "dvsStart1=10&dvsStart2=10&dvsStart3=10"); code != http.StatusOK {
		t.Errorf("back to the usual: %d", code)
	}
	if raw, _ := os.ReadFile(file); strings.Contains(string(raw), "dvs_start") {
		t.Errorf("back to the usual, nothing is left:\n%s", raw)
	}
	for _, bad := range []string{"31", "-1", "5.5", "ten", ""} {
		if code, _ := set(s, "dvsStart1="+bad); code != http.StatusBadRequest {
			t.Errorf("dvsStart1=%s gives %d", bad, code)
		}
	}

	aux, _ := unit("jp21", "dvs_start1=5\ndvs_start2=20\ndvs_start3=20\n") // two inputs for a turntable, Deck 1's and Deck 2's
	if got := starts(aux); got != [4]int{5, 20, 10, 10} {
		t.Errorf("SC LIVE 4: %v", got)
	}
	if code, _ := set(aux, "dvsStart3=5"); code != http.StatusBadRequest {
		t.Errorf("SC LIVE 4, Deck 3: %d", code)
	}
	player, _ := unit("jp07", "dvs_start1=5\n")
	if got := starts(player); got != [4]int{10, 10, 10, 10} {
		t.Errorf("a player: %v", got)
	}

	// Settings Copy leaves the decks' DVS modes behind, so their track start as well.
	v := s.loadUI()
	for key := range copyUIExport(v) {
		if strings.HasPrefix(key, "dvs") {
			t.Errorf("Settings Copy takes %s", key)
		}
	}
}

// A DVS setting left from an earlier version on a unit without such an input: shown as off, no decoder, and refused anew.
func TestDVSSettingOnAUnitWithoutATurntableInput(t *testing.T) {
	oldCompat := deviceCompatiblePath
	compatFile := filepath.Join(t.TempDir(), "compatible")
	if err := os.WriteFile(compatFile, []byte("inmusic,jp11\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	deviceCompatiblePath = compatFile
	defer func() { deviceCompatiblePath = oldCompat }()
	uiDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("dvs_deck1=auto\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: "t", UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	if v := s.loadUI(); v.DVSDeck1 != "off" || v.Capabilities.DVS || dvsAnyActive(v) {
		t.Fatalf("PRIME GO still has DVS: %q %v", v.DVSDeck1, v.Capabilities.DVS)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?dvsDeck1=serato", nil)
	req.RemoteAddr = "127.0.0.1:9999"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on PRIME GO, got %d %s", w.Code, w.Body.String())
	}
	// Any change the DJ makes takes the old line out of the file.
	req = httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?dvsDeck2=off", nil)
	req.RemoteAddr = "127.0.0.1:9999"
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	conf, err := os.ReadFile(filepath.Join(uiDir, "settings.conf"))
	if w.Code != http.StatusOK || err != nil || strings.Contains(string(conf), "dvs_deck") {
		t.Fatalf("after a change: %d %v\n%s", w.Code, err, conf)
	}
}

func TestUISettingsDVSRoundTripAndValidation(t *testing.T) {
	oldCompat := deviceCompatiblePath
	compatFile := filepath.Join(t.TempDir(), "compatible")
	if err := os.WriteFile(compatFile, []byte("inmusic,jc11\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	deviceCompatiblePath = compatFile
	defer func() { deviceCompatiblePath = oldCompat }()

	uiDir := t.TempDir()
	s := New(Config{AccessToken: "t", UIDir: uiDir, StateDir: t.TempDir()}, nil)

	// Default is off and omitted from settings.conf.
	v := s.loadUI()
	if v.DVSDeck1 != "off" || v.DVSDeck2 != "off" || v.DVSDeck3 != "off" || v.DVSDeck4 != "off" {
		t.Fatalf("unexpected DVS defaults: %+v", v)
	}

	// Valid settings persist and round-trip.
	req := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?dvsDeck1=pioneer&dvsDeck2=auto&dvsDeck3=serato&dvsDeck4=traktor", nil)
	req.RemoteAddr = "127.0.0.1:9999"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST valid DVS modes: %d %s", w.Code, w.Body.String())
	}

	raw, err := os.ReadFile(filepath.Join(uiDir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	conf := string(raw)
	for _, want := range []string{"dvs_deck1=pioneer", "dvs_deck2=auto", "dvs_deck3=serato", "dvs_deck4=traktor"} {
		if !strings.Contains(conf, want) {
			t.Errorf("settings.conf missing %q:\n%s", want, conf)
		}
	}

	reloaded := s.loadUI()
	if reloaded.DVSDeck1 != "pioneer" || reloaded.DVSDeck2 != "auto" ||
		reloaded.DVSDeck3 != "serato" || reloaded.DVSDeck4 != "traktor" {
		t.Fatalf("round-trip mismatch: %+v", reloaded)
	}

	// Turning back to off omits keys from settings.conf.
	reqOff := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?dvsDeck1=off&dvsDeck2=off&dvsDeck3=off&dvsDeck4=off", nil)
	reqOff.RemoteAddr = "127.0.0.1:9999"
	wOff := httptest.NewRecorder()
	s.ServeHTTP(wOff, reqOff)
	if wOff.Code != http.StatusOK {
		t.Fatalf("POST off: %d %s", wOff.Code, wOff.Body.String())
	}
	rawOff, _ := os.ReadFile(filepath.Join(uiDir, "settings.conf"))
	if strings.Contains(string(rawOff), "dvs_deck") {
		t.Errorf("default off should not write dvs_deck*:\n%s", string(rawOff))
	}

	// Invalid mode rejected with 400.
	reqBad := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?dvsDeck1=vinyl99", nil)
	reqBad.RemoteAddr = "127.0.0.1:9999"
	wBad := httptest.NewRecorder()
	s.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid mode, got %d", wBad.Code)
	}

	// Standalone player rejects non-off DVS mode with 400.
	if err := os.WriteFile(compatFile, []byte("inmusic,jp07\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	reqPlayer := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?dvsDeck1=serato", nil)
	reqPlayer.RemoteAddr = "127.0.0.1:9999"
	wPlayer := httptest.NewRecorder()
	s.ServeHTTP(wPlayer, reqPlayer)
	if wPlayer.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on standalone player JP07, got %d %s", wPlayer.Code, wPlayer.Body.String())
	}
}

func TestDVSStatusEndpointAndHookFeature(t *testing.T) {
	if !slices.ContainsFunc(hookFeatures, func(f hookFeature) bool { return f.Name == "dvs" }) {
		t.Fatalf("hookFeatures missing dvs entry")
	}

	origPath := dvsStatusPath
	defer func() { dvsStatusPath = origPath }()
	tmp := filepath.Join(t.TempDir(), "enginex-dvs.json")
	dvsStatusPath = tmp

	s := New(Config{AccessToken: "t", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)

	// Missing file returns empty inactive JSON.
	req := httptest.NewRequest(http.MethodGet, "/v1/enginex/dvs/status", nil)
	req.RemoteAddr = "127.0.0.1:9999"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET missing status: %d", w.Code)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("invalid fallback JSON: %v", err)
	}
	if got["captureBound"] != false {
		t.Fatalf("expected captureBound=false, got %v", got["captureBound"])
	}

	// Written snapshot is returned verbatim.
	snap := `{"tsMs":1000,"rate":44100,"captureBound":false,"captureRefused":"channels=4 pair=4","decks":[{"deck":1,"mode":"pioneer","active":true,"locked":true,"pitch":1.0}]}`
	if err := os.WriteFile(tmp, []byte(snap), 0o644); err != nil {
		t.Fatal(err)
	}
	w2 := httptest.NewRecorder()
	s.ServeHTTP(w2, req)
	if w2.Code != http.StatusOK || strings.TrimSpace(w2.Body.String()) != snap {
		t.Fatalf("status mismatch: code=%d body=%s", w2.Code, w2.Body.String())
	}
}

// #506: the deck's page asked for the status up to sixty times a second and threw every answer away; Engine clears that memory with every waveform
// standing still. It is answered when something has changed that it goes by.
func TestDVSStatusWaitsForAChange(t *testing.T) {
	old := dvsStatusPath
	dvsStatusPath = filepath.Join(t.TempDir(), "dvs.json")
	t.Cleanup(func() { dvsStatusPath = old })
	s := New(Config{AccessToken: "t", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	var mu sync.Mutex
	deck := map[string]any{"deck": 3, "active": true, "drive": true, "heard": true, "locked": true, "carrierHz": 1000, "speed": 1.04, "needleSeq": 1, "needleMs": 40000.0, "positionMs": 41000.0}
	write := func(change map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		for k, v := range change {
			deck[k] = v
		}
		b, _ := json.Marshal(map[string]any{"decks": []any{map[string]any{"deck": 1, "active": false}, deck}})
		if err := os.WriteFile(dvsStatusPath+".new", b, 0o600); err != nil {
			t.Error(err)
		}
		if err := os.Rename(dvsStatusPath+".new", dvsStatusPath); err != nil {
			t.Error(err)
		}
	}
	ask := func(last string) (string, string, time.Duration) {
		t.Helper()
		target := "/v1/enginex/dvs/status"
		if last != "" {
			target += "?last=" + last
		}
		from, rec := time.Now(), httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.RemoteAddr = "127.0.0.1:9999"
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		return rec.Body.String(), rec.Header().Get("X-DVS-Last"), time.Since(from)
	}
	write(nil)
	_, last, took := ask("")
	if last == "" || took > 200*time.Millisecond {
		t.Fatalf("the first question is answered at once: %v, %q", took, last)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { // the record goes on
		defer close(done)
		for pos := 41000.0; ; pos += 16 {
			select {
			case <-stop:
				return
			case <-time.After(16 * time.Millisecond):
				write(map[string]any{"positionMs": pos, "pitch": 1.04 + math.Mod(pos, 3)/1000})
			}
		}
	}()
	if _, again, took := ask(last); again != last || took < 2*time.Second { // 0.4 s was still half of all the interface threw away
		t.Errorf("nothing but the position has changed: answered after %v, %q", took, again)
	}
	for name, change := range map[string]map[string]any{"a needle drop": {"needleSeq": 2, "needleMs": 70000.0}, "the record stops": {"heard": false}, "its speed": {"speed": 1.02}, "one side of the record is gone": {"why": "left"}} {
		_, last, _ = ask("")
		go func() { time.Sleep(60 * time.Millisecond); write(change) }()
		body, now, took := ask(last)
		if now == last || took > dvsStatusHold*3/4 {
			t.Errorf("%s: answered after %v, %q", name, took, now)
		}
		if name == "a needle drop" && !strings.Contains(body, `"needleSeq":2`) {
			t.Errorf("%s: %s", name, body)
		}
	}
	write(map[string]any{"drive": false})
	if _, last, _ = ask(""); last != "" {
		t.Errorf("the page moves the deck itself and needs every answer: %q", last)
	}
	close(stop)
	<-done
	if err := os.Remove(dvsStatusPath); err != nil {
		t.Fatal(err)
	}
	if body, last, _ := ask(""); last != "none" || !strings.Contains(body, `"decks":[]`) {
		t.Errorf("no decoder: %q %s", last, body)
	}
}

func TestDVSStatusEndpointRejectsStaleDaemonSnapshot(t *testing.T) {
	origPath := dvsStatusPath
	defer func() { dvsStatusPath = origPath }()
	tmp := filepath.Join(t.TempDir(), "enginex-dvs.json")
	dvsStatusPath = tmp
	snap := []byte(`{"tsMs":1000,"rate":44100,"captureBound":true,"decks":[{"deck":1,"mode":"pioneer","active":true,"locked":true,"signal":true,"pitch":1.0}]}`)
	if err := os.WriteFile(tmp, snap, 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: "t", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()

	// Fresh snapshot (< 500 ms; enginex-dvsd writes every 12-20 ms) is returned verbatim.
	freshReq := httptest.NewRequest(http.MethodGet, "/v1/enginex/dvs/status", nil)
	freshReq.RemoteAddr = "127.0.0.1:9999"
	freshW := httptest.NewRecorder()
	s.ServeHTTP(freshW, freshReq)
	if freshW.Code != http.StatusOK || !strings.Contains(freshW.Body.String(), `"active":true`) {
		t.Fatalf("fresh DVS snapshot was rejected: code=%d body=%s", freshW.Code, freshW.Body.String())
	}

	// Stale snapshot (> 500 ms) must return inactive JSON so a dead daemon cannot keep moving a deck.
	old := time.Now().Add(-2 * time.Second)
	if err := os.Chtimes(tmp, old, old); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/enginex/dvs/status", nil)
	req.RemoteAddr = "127.0.0.1:9999"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("stale DVS snapshot was exposed: code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDVSSupervisorLifecycle(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	stopped := filepath.Join(dir, "stopped")
	fake := filepath.Join(dir, "fake-dvsd.sh")
	script := "#!/bin/sh\n" +
		"trap 'touch " + stopped + "; exit 0' TERM INT\n" +
		"touch " + started + "\n" +
		"while true; do sleep 1; done\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_DVSD_BIN", fake)

	origPath := dvsStatusPath
	defer func() { dvsStatusPath = origPath }()
	dvsStatusPath = filepath.Join(dir, "dvs.json")

	// 1. All off by default -> enginex-dvsd must not start.
	s := New(Config{AccessToken: "t", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	time.Sleep(80 * time.Millisecond)
	if _, err := os.Stat(started); err == nil {
		t.Fatalf("enginex-dvsd started while all DVS decks are off")
	}

	// 2. Enable DVS Deck 1 -> enginex-dvsd launches lazily.
	v := s.loadUI()
	v.DVSDeck1 = "pioneer"
	if err := s.saveUI(v); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(started); err != nil {
		t.Fatalf("enginex-dvsd did not start when dvsDeck1=pioneer")
	}

	// 3. Turn Deck 1 back off -> enginex-dvsd receives SIGTERM and stops cleanly.
	v.DVSDeck1 = "off"
	if err := s.saveUI(v); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(stopped); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(stopped); err != nil {
		t.Fatalf("enginex-dvsd did not stop cleanly on SIGTERM when DVS turned off")
	}
}
