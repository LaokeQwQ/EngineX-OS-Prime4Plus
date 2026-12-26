package webui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRemoteDeckHintByPath(t *testing.T) {
	now := time.Unix(1000, 0)
	path := "net://4f1c/Denon%20DJ/Music/Nena%20-%2099%20Luftballons.flac"
	decks := []remoteDeck{{Deck: 1, Local: true, Loaded: true, Title: "99 Luftballons", Artist: "Nena", Path: path}}
	l := remoteTestLoader(&now, decks...)
	text := hintPatchJSON(t, `{"transition":{"short":"s"}}`)
	// The path decides, title and artist are not needed.
	id, code, err := l.patchDeckHint(1, "", "", "net://4f1c/Denon DJ/Music/Nena - 99 Luftballons.flac", text, true)
	if code != 200 || err != nil {
		t.Fatalf("decoded path: %d %v", code, err)
	}
	if again, code, _ := l.patchDeckHint(1, "", "", path, text, true); code != 200 || again != id {
		t.Fatalf("same path again: %q %d", again, code)
	}
	// Another file with the same title and artist: the path wins.
	if _, code, _ := l.patchDeckHint(1, "99 Luftballons", "Nena", "net://4f1c/Denon DJ/Music/Remix.flac", text, true); code != 409 {
		t.Fatalf("other path, same title: %d", code)
	}
	if _, code, _ := l.patchDeckHint(1, "", "", "", text, true); code != 400 {
		t.Fatalf("neither path nor title: %d", code)
	}
	// The deck now holds another file under the same title: the hint is dropped.
	l.report([]remoteDeck{{Deck: 1, Local: true, Loaded: true, Title: "99 Luftballons", Artist: "Nena", Path: "net://4f1c/Denon DJ/Music/Remix.flac"}}, nil, true)
	if l.deckHints[1] != nil {
		t.Fatalf("hint kept for another file: %+v", l.deckHints[1])
	}
}

func TestRemoteDeckHintPathRouteAndPoll(t *testing.T) {
	_, do := remoteRouteServer(t)
	do("POST", "/v1/enginex/ui?remoteLoad=1", "127.0.0.1:1", "")
	deck := `{"deck":1,"local":true,"loaded":true,"title":"A","artist":"B","path":"file:///media/STICK/Music/a.mp3"}`
	remotePoll(t, do, `{"decks":[`+deck+`]}`)
	if w := do("GET", "/api/remote-load", "192.0.2.1:1", ""); !strings.Contains(w.Body.String(), `"path":"file:///media/STICK/Music/a.mp3"`) {
		t.Fatalf("GET does not show the deck path: %s", w.Body.String())
	}
	w := do("PATCH", "/api/remote-load/deck/1", "192.0.2.1:1", `{"track":{"path":"file:///media/STICK/Music/a.mp3"},"transition":{"short":"P"}}`)
	var acc struct{ ID string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &acc) != nil {
		t.Fatalf("by path: %d %s", w.Code, w.Body.String())
	}
	_, hints := remotePoll(t, do, `{"decks":[`+deck+`]}`)
	if len(hints) != 1 || hints[0]["id"] != acc.ID || hints[0]["path"] != "file:///media/STICK/Music/a.mp3" {
		t.Fatalf("hints: %v", hints)
	}
}
