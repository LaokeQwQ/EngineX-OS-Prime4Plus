package webui

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// remotePoll posts a QML poll and returns the decoded reply.
func remotePoll(t *testing.T, do func(method, target, addr, body string, hdr ...string) *httptest.ResponseRecorder, body string) (req map[string]any, hints []map[string]any) {
	t.Helper()
	w := do("POST", "/v1/enginex/remote-load", "127.0.0.1:1", body)
	var poll struct {
		Request map[string]any
		Hints   []map[string]any
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &poll) != nil || poll.Hints == nil {
		t.Fatalf("poll: %d %s", w.Code, w.Body.String())
	}
	return poll.Request, poll.Hints
}

func TestRemoteHintInPollRequest(t *testing.T) {
	_, do := remoteRouteServer(t)
	do("POST", "/v1/enginex/ui?remoteLoad=1", "127.0.0.1:1", "")
	remotePoll(t, do, `{"decks":[{"deck":1,"local":true}]}`)
	do("POST", "/api/remote-load", "192.0.2.1:1", `{"deck":1,"path":"Music/a.mp3","transition":{"short":"Hallo  ihr"},"wish":true}`)
	req, _ := remotePoll(t, do, `{"decks":[{"deck":1,"local":true}]}`)
	h, _ := req["hint"].(map[string]any)
	if h == nil || h["short"] != "Hallo ihr" || h["long"] != "" || h["wish"] != true || h["showRev"] != float64(1) {
		t.Fatalf("request hint: %v", req)
	}
}

func TestRemoteHintResentUntilAcked(t *testing.T) {
	_, do := remoteRouteServer(t)
	do("POST", "/v1/enginex/ui?remoteLoad=1", "127.0.0.1:1", "")
	remotePoll(t, do, `{"decks":[{"deck":1,"local":true}]}`)
	w := do("POST", "/api/remote-load", "192.0.2.1:1", `{"deck":1,"path":"Music/a.mp3"}`)
	var acc struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &acc)
	req, _ := remotePoll(t, do, `{"decks":[{"deck":1,"local":true}]}`)
	if rev := req["hint"].(map[string]any)["rev"]; rev != float64(0) {
		t.Fatalf("rev without hint: %v", rev)
	}
	owned := `{"decks":[{"deck":1,"local":true,"loaded":true,"hint":"` + acc.ID + `"}],"updates":[{"id":"` + acc.ID + `","status":"loaded"}],"hints":{"` + acc.ID + `":0}}`
	if _, hints := remotePoll(t, do, owned); len(hints) != 0 {
		t.Fatalf("nothing changed yet: %v", hints)
	}
	if w := do("PATCH", "/api/remote-load/"+acc.ID, "192.0.2.1:1", `{"transition":{"short":"Neu"}}`); w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	for i := 0; i < 2; i++ { // the first reply is lost: sent again
		_, hints := remotePoll(t, do, owned)
		if len(hints) != 1 || hints[0]["id"] != acc.ID || hints[0]["short"] != "Neu" || hints[0]["deck"] != float64(1) || hints[0]["rev"] != float64(1) {
			t.Fatalf("poll %d hints: %v", i, hints)
		}
	}
	acked := strings.Replace(owned, `":0}}`, `":1}}`, 1)
	if _, hints := remotePoll(t, do, acked); len(hints) != 0 {
		t.Fatalf("after ack: %v", hints)
	}
}

func TestRemoteHintNotSentForOtherDeckOwner(t *testing.T) {
	_, do := remoteRouteServer(t)
	do("POST", "/v1/enginex/ui?remoteLoad=1", "127.0.0.1:1", "")
	remotePoll(t, do, `{"decks":[{"deck":1,"local":true}]}`)
	w := do("POST", "/api/remote-load", "192.0.2.1:1", `{"deck":1,"path":"Music/a.mp3","transition":{"short":"x"}}`)
	var acc struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &acc)
	remotePoll(t, do, `{"decks":[{"deck":1,"local":true}]}`)
	other := `{"decks":[{"deck":1,"local":true,"loaded":true,"hint":"other"}],"updates":[{"id":"` + acc.ID + `","status":"loaded"}]}`
	if _, hints := remotePoll(t, do, other); len(hints) != 0 {
		t.Fatalf("hint sent for a deck another request owns: %v", hints)
	}
}

func TestRemoteDeckHintPatch(t *testing.T) {
	now := time.Unix(1000, 0)
	decks := []remoteDeck{{Deck: 1, Local: true, Loaded: true, Title: "A", Artist: "B"}, {Deck: 2, Local: true}}
	l := remoteTestLoader(&now, decks...)
	text := hintPatchJSON(t, `{"transition":{"short":"s"}}`)
	if _, code, _ := l.patchDeckHint(1, "A", "B", "", text, false); code != 403 {
		t.Errorf("off: %d", code)
	}
	if _, code, _ := l.patchDeckHint(5, "A", "B", "", text, true); code != 400 {
		t.Errorf("deck 5: %d", code)
	}
	if _, code, _ := l.patchDeckHint(1, " ", "B", "", text, true); code != 400 {
		t.Errorf("no title: %d", code)
	}
	id, code, err := l.patchDeckHint(1, "a", " b ", "", text, true)
	if code != 200 || err != nil || !strings.HasPrefix(id, "d") {
		t.Fatalf("match: %q %d %v", id, code, err)
	}
	again, code, _ := l.patchDeckHint(1, "A", "B", "", hintPatchJSON(t, `{"wish":true}`), true)
	if code != 200 || again != id || l.deckHints[1].Hint.Rev != 2 || !l.deckHints[1].Hint.Wish {
		t.Fatalf("same track: %q %d %+v", again, code, l.deckHints[1])
	}
	if _, code, err := l.patchDeckHint(1, "C", "B", "", text, true); code != 409 || err == nil || err.Error() != "track no longer on deck" {
		t.Errorf("other title: %d %v", code, err)
	}
	if _, code, _ := l.patchDeckHint(2, "A", "B", "", text, true); code != 409 {
		t.Errorf("empty deck: %d", code)
	}
	now = now.Add(remoteStateTTL + time.Second)
	if _, code, _ := l.patchDeckHint(1, "A", "B", "", text, true); code != 503 {
		t.Errorf("stale state: %d", code)
	}
}

func TestRemoteDeckHintInPoll(t *testing.T) {
	_, do := remoteRouteServer(t)
	do("POST", "/v1/enginex/ui?remoteLoad=1", "127.0.0.1:1", "")
	deck := `{"deck":1,"local":true,"loaded":true,"title":"A","artist":"B"`
	remotePoll(t, do, `{"decks":[`+deck+`}]}`)
	w := do("PATCH", "/api/remote-load/deck/1", "192.0.2.1:1", `{"track":{"title":"A","artist":"B"},"transition":{"short":"Spruch"}}`)
	var acc struct {
		ID   string
		Deck int
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &acc) != nil || acc.ID == "" || acc.Deck != 1 {
		t.Fatalf("by-deck patch: %d %s", w.Code, w.Body.String())
	}
	if w := do("PATCH", "/api/remote-load/deck/1", "192.0.2.1:1", `{"transition":{"short":"x"}}`); w.Code != 400 {
		t.Fatalf("without track: %d", w.Code)
	}
	if w := do("PATCH", "/api/remote-load/deck/x", "192.0.2.1:1", `{"track":{"title":"A","artist":"B"}}`); w.Code != 400 {
		t.Fatalf("deck x: %d", w.Code)
	}
	_, hints := remotePoll(t, do, `{"decks":[`+deck+`}]}`)
	if len(hints) != 1 || hints[0]["id"] != acc.ID || hints[0]["deck"] != float64(1) || hints[0]["title"] != "A" || hints[0]["artist"] != "B" || hints[0]["short"] != "Spruch" {
		t.Fatalf("hints: %v", hints)
	}
	if _, hints := remotePoll(t, do, `{"decks":[`+deck+`,"hint":"`+acc.ID+`"}],"hints":{"`+acc.ID+`":1}}`); len(hints) != 0 {
		t.Fatalf("after ack: %v", hints)
	}
	remotePoll(t, do, `{"decks":[`+deck+`,"hint":"other"}]}`)
	if w := do("PATCH", "/api/remote-load/deck/1", "192.0.2.1:1", `{"track":{"title":"A","artist":"B"},"wish":true}`); w.Code != 200 || strings.Contains(w.Body.String(), acc.ID) {
		t.Fatalf("after another owner the old deck hint is gone: %d %s", w.Code, w.Body.String())
	}
}
