package webui

import (
	"encoding/json"
	"testing"
	"time"
)

// A by-deck hint replaces the hint of an earlier Remote Load on that deck: the
// deck still names the old request as owner until QML took the new hint.
func TestRemoteDeckHintReplacesARemoteLoadHint(t *testing.T) {
	_, do := remoteRouteServer(t)
	do("POST", "/v1/enginex/ui?remoteLoad=1", "127.0.0.1:1", "")
	owned := `{"decks":[{"deck":1,"local":true,"loaded":true,"title":"A","artist":"B","hint":"9f3a1c52b07d4e11"}]}`
	remotePoll(t, do, owned)
	w := do("PATCH", "/api/remote-load/deck/1", "192.0.2.1:1", `{"track":{"title":"A","artist":"B"},"transition":{"short":"Neu"}}`)
	var acc struct{ ID string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &acc) != nil {
		t.Fatalf("by-deck patch: %d %s", w.Code, w.Body.String())
	}
	for i := 0; i < 2; i++ {
		if _, hints := remotePoll(t, do, owned); len(hints) != 1 || hints[0]["id"] != acc.ID {
			t.Fatalf("poll %d: the deck hint must reach the deck, got %v", i, hints)
		}
	}
	// Once the deck held it, another owner on that deck ends it.
	remotePoll(t, do, `{"decks":[{"deck":1,"local":true,"loaded":true,"title":"A","artist":"B","hint":"`+acc.ID+`"}],"hints":{"`+acc.ID+`":1}}`)
	if _, hints := remotePoll(t, do, owned); len(hints) != 0 {
		t.Fatalf("after another owner took the deck: %v", hints)
	}
}

// Switching Remote Load off drops by-deck hints; switching it on again does not
// bring them back.
func TestRemoteDeckHintDroppedWhenSwitchedOff(t *testing.T) {
	now := time.Unix(1000, 0)
	decks := []remoteDeck{{Deck: 1, Local: true, Loaded: true, Title: "A", Artist: "B"}}
	l := remoteTestLoader(&now, decks...)
	if _, code, err := l.patchDeckHint(1, "A", "B", "", hintPatchJSON(t, `{"transition":{"short":"s"}}`), true); code != 200 {
		t.Fatalf("patch: %d %v", code, err)
	}
	l.report(decks, nil, false)
	l.report(decks, nil, true)
	if hints := l.pollHints(map[string]int{}); len(hints) != 0 {
		t.Fatalf("hint came back after off/on: %v", hints)
	}
}

// A deck UI that lost a by-deck hint it once held (UI restart) does not get it
// again: it may have expired or been tapped away there.
func TestRemoteDeckHintNotResentAfterTheDeckDroppedIt(t *testing.T) {
	now := time.Unix(1000, 0)
	decks := []remoteDeck{{Deck: 1, Local: true, Loaded: true, Title: "A", Artist: "B"}}
	l := remoteTestLoader(&now, decks...)
	id, _, _ := l.patchDeckHint(1, "A", "B", "", hintPatchJSON(t, `{"transition":{"short":"s"}}`), true)
	if hints := l.pollHints(map[string]int{}); len(hints) != 1 {
		t.Fatalf("first delivery: %v", hints)
	}
	if hints := l.pollHints(map[string]int{id: 1}); len(hints) != 0 {
		t.Fatalf("held: %v", hints)
	}
	if hints := l.pollHints(map[string]int{}); len(hints) != 0 {
		t.Fatalf("resent after the deck dropped it: %v", hints)
	}
}
