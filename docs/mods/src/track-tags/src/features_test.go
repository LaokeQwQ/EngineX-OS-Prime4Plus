package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func localDo(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, "http://127.0.0.1:21861"+path, strings.NewReader(body))
	r.Host = "127.0.0.1:21861"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestConfigWaiting(t *testing.T) {
	// Two queued edits for track 1 and one for a track the library doesn't know: 2 tracks wait.
	q := `{"trackMetadata":[{"trackId":1,"comment":"a, blue"},{"trackId":1,"comment":"b, blue"},{"trackId":99,"comment":"x"}]}`
	_, h, _ := deckColourSetup(t, q)
	root := os.Getenv("TRACK_TAGS_MEDIA_ROOT")
	one, two := root+"/USB/Music/One.mp3", root+"/USB/Music/Two.mp3"
	_, out := localDo(t, h, "GET", "/config", "")
	if out["waiting"] != float64(2) {
		t.Fatalf("waiting %v", out["waiting"])
	}
	ov := out["overrides"].(map[string]any)
	w := ov["waiting"].(map[string]any)
	if w[strings.ToLower(one)] != true || len(w) != 1 { // 0.19.18: lower-case paths only
		t.Errorf("waiting map %v", w)
	}
	if ov["byFile"].(map[string]any)[strings.ToLower(one)] != "b, blue" {
		t.Errorf("byFile %v", ov["byFile"])
	}
	rev := out["rev"]
	// A chip save on Two that EngineX queued: 3 waiting at once (before the queue file would show it,
	// which the fake EngineX here doesn't write).
	if code, o := deckColourPost(t, h, `{"path":"`+two+`","word":"aqua"}`); code != 200 || o["pending"] != true {
		t.Fatalf("%d %v", code, o)
	}
	_, out = localDo(t, h, "GET", "/config", "")
	if out["waiting"] != float64(3) || out["rev"] == rev {
		t.Errorf("after save: waiting %v rev %v (was %v)", out["waiting"], out["rev"], rev)
	}
	if out["overrides"].(map[string]any)["waiting"].(map[string]any)[strings.ToLower(two)] != true {
		t.Errorf("Two not marked")
	}
}

func TestConfigWaitingNotForDirectSaves(t *testing.T) {
	s, h, _ := deckColourSetup(t, "")
	p := os.Getenv("TRACK_TAGS_MEDIA_ROOT") + "/USB/Music/One.mp3"
	s.mu.Lock()
	s.noteSavedLocked(DeckRow{Path: p}, p, "x, red", "") // EngineX wrote it at once
	s.mu.Unlock()
	_, out := localDo(t, h, "GET", "/config", "")
	if out["waiting"] != float64(0) || len(out["overrides"].(map[string]any)["waiting"].(map[string]any)) != 0 {
		t.Errorf("%v", out)
	}
	if out["overrides"].(map[string]any)["byFile"].(map[string]any)[strings.ToLower(p)] != "x, red" {
		t.Errorf("byFile %v", out["overrides"])
	}
}

func TestCleanNewSettings(t *testing.T) {
	var c Config
	json.Unmarshal([]byte(`{"rules":[]}`), &c)
	cc, _ := clean(c)
	if !onOr(cc.PendingMarks) || !onOr(cc.DeckStripe) {
		t.Errorf("old settings: %+v", cc)
	}
	json.Unmarshal([]byte(`{"rules":[],"pendingMarks":false,"deckStripe":false}`), &c)
	cc, _ = clean(c)
	if onOr(cc.PendingMarks) || onOr(cc.DeckStripe) {
		t.Errorf("%+v", cc)
	}
}
