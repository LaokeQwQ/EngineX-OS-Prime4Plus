package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCleanHintText(t *testing.T) {
	for _, c := range []struct {
		name, in string
		max      int
		want     string
	}{
		{"whitespace collapses", "  Für  Friesen\n\tgefühle  ", 300, "Für Friesen gefühle"},
		{"controls dropped", "a\x00b\x07c", 300, "abc"},
		{"cut at the last space", strings.Repeat("ä", 290) + " " + strings.Repeat("b", 20), 300, strings.Repeat("ä", 290) + "…"},
		{"hard cut without space", strings.Repeat("x", 301), 300, strings.Repeat("x", 300) + "…"},
		{"cut never splits a code point", strings.Repeat("😀", 301), 300, strings.Repeat("😀", 300) + "…"},
		{"exactly at the cap", strings.Repeat("ä", 300), 300, strings.Repeat("ä", 300)},
		{"empty", "", 300, ""},
	} {
		got := cleanHintText(c.in, c.max)
		if got != c.want {
			t.Errorf("%s: got %q (%d runes), want %q", c.name, got, utf8.RuneCountInString(got), c.want)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: invalid UTF-8", c.name)
		}
	}
}

func hintPatchJSON(t *testing.T, s string) hintPatch {
	t.Helper()
	var p hintPatch
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return p
}

func patchHintStatus(l *remoteLoader, id string, p hintPatch, enabled bool) (int, error) {
	code, _, _, err := l.patchHint(id, p, enabled)
	return code, err
}

func TestRemoteHintApplyPartial(t *testing.T) {
	h := remoteHint{Short: "a", Long: "b"}
	h.apply(hintPatchJSON(t, `{"transition":{"short":"x"}}`))
	if h.Short != "x" || h.Long != "b" || h.ShowRev != 1 || h.Rev != 1 {
		t.Fatalf("short only: %+v", h)
	}
	h.apply(hintPatchJSON(t, `{"wish":true}`))
	if !h.Wish || h.Rev != 2 || h.ShowRev != 1 {
		t.Fatalf("wish only: %+v", h)
	}
	h.apply(hintPatchJSON(t, `{"transition":{}}`))
	if h.Rev != 2 || h.ShowRev != 1 || h.Short != "x" {
		t.Fatalf("empty transition changed something: %+v", h)
	}
	h.apply(hintPatchJSON(t, `{"transition":{"short":"","long":""}}`))
	if h.Short != "" || h.Long != "" || h.ShowRev != 2 {
		t.Fatalf("clear: %+v", h)
	}
	h.apply(hintPatchJSON(t, `{"lang":"`+strings.Repeat("x", 36)+`"}`))
	if h.Lang != "" {
		t.Fatalf("lang over the cap kept: %q", h.Lang)
	}
	h.apply(hintPatchJSON(t, `{"lang":"de-DE","transition":{"long":"`+strings.Repeat("a", 601)+`"}}`))
	if h.Lang != "de-DE" || utf8.RuneCountInString(h.Long) != 601 || !strings.HasSuffix(h.Long, "…") {
		t.Fatalf("lang/long cap: %q %d", h.Lang, utf8.RuneCountInString(h.Long))
	}
}

// remoteHintLoaded submits a request on deck d and reports it loaded.
func remoteHintLoaded(t *testing.T, l *remoteLoader, decks []remoteDeck, d int) string {
	t.Helper()
	l.report(decks, nil, true)
	r, code, err := l.submit(d, "a.mp3", "STICK", "a.mp3", "/x/a.mp3", true)
	if err != nil {
		t.Fatalf("submit deck %d: %d %v", d, code, err)
	}
	l.report(decks, nil, true)
	l.report(decks, []remoteLoadUpdate{{ID: r.ID, Status: "loaded"}}, true)
	return r.ID
}

func TestRemoteHintPatchStates(t *testing.T) {
	now := time.Unix(1000, 0)
	idle := []remoteDeck{{Deck: 1, Local: true}, {Deck: 2, Local: true}}
	l := remoteTestLoader(&now, idle...)
	text := hintPatchJSON(t, `{"transition":{"short":"s"}}`)
	if code, _ := patchHintStatus(l, "nope", text, true); code != 404 {
		t.Errorf("unknown id: %d", code)
	}
	if code, _ := patchHintStatus(remoteTestLoader(&now, idle...), "nope", text, false); code != 403 {
		t.Errorf("switched off: %d", code)
	}
	pending, _, _ := l.submit(1, "a.mp3", "STICK", "a.mp3", "/x/a.mp3", true)
	if code, err := patchHintStatus(l, pending.ID, text, true); code != 200 || err != nil {
		t.Errorf("pending: %d %v", code, err)
	}
	if r, _ := l.get(pending.ID, true); r.Hint.Short != "s" {
		t.Errorf("pending hint not stored: %+v", r.Hint)
	}
	l.report(idle, nil, true) // hands it out: loading
	if code, _ := patchHintStatus(l, pending.ID, text, true); code != 200 {
		t.Errorf("loading: %d", code)
	}
	l.report(idle, []remoteLoadUpdate{{ID: pending.ID, Status: "loaded"}}, true)
	now = now.Add(5 * time.Second)
	owned := []remoteDeck{{Deck: 1, Local: true, Loaded: true, Hint: pending.ID}, {Deck: 2, Local: true}}
	l.report(owned, nil, true)
	if code, _ := patchHintStatus(l, pending.ID, text, true); code != 200 {
		t.Errorf("loaded and owned: %d", code)
	}
	l.report([]remoteDeck{{Deck: 1, Local: true, Loaded: true, Hint: "other"}, {Deck: 2, Local: true}}, nil, true)
	if code, err := patchHintStatus(l, pending.ID, text, true); code != 409 || err == nil || err.Error() != "track no longer on deck" {
		t.Errorf("owned by another request: %d %v", code, err)
	}
	failed, _, _ := l.submit(2, "b.mp3", "STICK", "b.mp3", "/x/b.mp3", true)
	l.report(idle, nil, true)
	l.report(idle, []remoteLoadUpdate{{ID: failed.ID, Status: "failed"}}, true)
	if code, _ := patchHintStatus(l, failed.ID, text, true); code != 409 {
		t.Errorf("failed: %d", code)
	}
	expired, _, _ := l.submit(2, "c.mp3", "STICK", "c.mp3", "/x/c.mp3", true)
	now = now.Add(11 * time.Second)
	if code, _ := patchHintStatus(l, expired.ID, text, true); code != 409 {
		t.Errorf("expired: %d", code)
	}
}

func TestRemoteHintPatchReturnsRequestIdentityAndStatus(t *testing.T) {
	now := time.Unix(1000, 0)
	idle := []remoteDeck{{Deck: 1, Local: true}}
	l := remoteTestLoader(&now, idle...)
	r, _, err := l.submit(1, "a.mp3", "STICK", "a.mp3", "/x/a.mp3", true)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	status, id, reqStatus, err := l.patchHint(r.ID, hintPatchJSON(t, `{"transition":{"short":"s"}}`), true)
	if err != nil || status != http.StatusOK || id != r.ID || reqStatus != "pending" {
		t.Fatalf("patch result: status=%d id=%q requestStatus=%q err=%v", status, id, reqStatus, err)
	}
}

func TestRemoteHintPatchRightAfterLoaded(t *testing.T) {
	now := time.Unix(1000, 0)
	idle := []remoteDeck{{Deck: 1, Local: true}}
	l := remoteTestLoader(&now, idle...)
	id := remoteHintLoaded(t, l, idle, 1) // no deck report names it yet
	if code, err := patchHintStatus(l, id, hintPatchJSON(t, `{"transition":{"short":"s"}}`), true); code != 200 {
		t.Fatalf("right after loaded: %d %v", code, err)
	}
	now = now.Add(3 * time.Second)
	l.report(idle, nil, true) // fresh report without an owner
	if code, _ := patchHintStatus(l, id, hintPatchJSON(t, `{"transition":{"short":"t"}}`), true); code != 409 {
		t.Fatalf("no owner later: %d", code)
	}
}

func TestRemoteHintSecondLoadTakesOver(t *testing.T) {
	now := time.Unix(1000, 0)
	idle := []remoteDeck{{Deck: 1, Local: true}}
	l := remoteTestLoader(&now, idle...)
	id1 := remoteHintLoaded(t, l, idle, 1)
	now = now.Add(3 * time.Second)
	id2 := remoteHintLoaded(t, l, []remoteDeck{{Deck: 1, Local: true, Loaded: true, Hint: id1}}, 1)
	now = now.Add(3 * time.Second)
	l.report([]remoteDeck{{Deck: 1, Local: true, Loaded: true, Hint: id2}}, nil, true)
	text := hintPatchJSON(t, `{"transition":{"short":"s"}}`)
	if code, _ := patchHintStatus(l, id1, text, true); code != 409 {
		t.Errorf("older request: %d", code)
	}
	if code, _ := patchHintStatus(l, id2, text, true); code != 200 {
		t.Errorf("newer request: %d", code)
	}
}

func TestRemoteLoadPatchRoute(t *testing.T) {
	s, do := remoteRouteServer(t)
	r := httptest.NewRequest("PATCH", "/api/remote-load/x", strings.NewReader(`{}`))
	r.RemoteAddr = "192.0.2.1:1"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("PATCH without code: %d", w.Code)
	}
	do("POST", "/v1/enginex/ui?remoteLoad=1", "127.0.0.1:1", "")
	remotePollRequest(t, do, `{"decks":[{"deck":1,"local":true}]}`)
	w = do("POST", "/api/remote-load", "192.0.2.1:1", `{"deck":1,"path":"Music/a.mp3"}`)
	var acc struct{ ID string }
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &acc) != nil {
		t.Fatalf("submit: %d %s", w.Code, w.Body.String())
	}
	if w := do("PATCH", "/api/remote-load/"+acc.ID, "192.0.2.1:1", `{"transition":{}}`, "Cf-Ray", "x"); w.Code != 403 {
		t.Fatalf("through tunnel: %d", w.Code)
	}
	if w := do("PATCH", "/api/remote-load/"+acc.ID, "192.0.2.1:1", `{"wish":"yes"}`); w.Code != 400 {
		t.Fatalf("wrong type: %d", w.Code)
	}
	if w := do("PATCH", "/api/remote-load/nope", "192.0.2.1:1", `{"wish":true}`); w.Code != 404 {
		t.Fatalf("unknown id: %d", w.Code)
	}
	w = do("PATCH", "/api/remote-load/"+acc.ID, "192.0.2.1:1", `{"transition":{"short":"`+strings.Repeat("a", 400)+`"}}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"pending"`) {
		t.Fatalf("patch pending: %d %s", w.Code, w.Body.String())
	}
	if req, _ := s.remote.get(acc.ID, true); utf8.RuneCountInString(req.Hint.Short) != 301 {
		t.Fatalf("stored short: %d runes", utf8.RuneCountInString(req.Hint.Short))
	}
}

func TestRemoteLoadSubmitHint(t *testing.T) {
	s, do := remoteRouteServer(t)
	do("POST", "/v1/enginex/ui?remoteLoad=1", "127.0.0.1:1", "")
	remotePollRequest(t, do, `{"decks":[{"deck":1,"local":true},{"deck":2,"local":true}]}`)
	w := do("POST", "/api/remote-load", "192.0.2.1:1", `{"deck":1,"path":"Music/a.mp3"}`)
	var plain map[string]any
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &plain) != nil || len(plain) != 2 || plain["id"] == nil || plain["status"] != "pending" {
		t.Fatalf("submit without hint: %d %s", w.Code, w.Body.String())
	}
	w = do("POST", "/api/remote-load", "192.0.2.1:1", `{"deck":2,"path":"Music/a.mp3","transition":{"short":" Hallo\nihr ","long":"Lang"},"wish":true,"lang":"de-DE"}`)
	var acc struct{ ID string }
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &acc) != nil {
		t.Fatalf("submit with hint: %d %s", w.Code, w.Body.String())
	}
	req, _ := s.remote.get(acc.ID, true)
	if req.Hint.Short != "Hallo ihr" || req.Hint.Long != "Lang" || !req.Hint.Wish || req.Hint.Lang != "de-DE" {
		t.Fatalf("stored hint: %+v", req.Hint)
	}
	if w := do("POST", "/api/remote-load", "192.0.2.1:1", `{"deck":1,"path":"Music/a.mp3","wish":"yes"}`); w.Code != 400 {
		t.Fatalf("wrong type: %d", w.Code)
	}
}
