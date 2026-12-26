package webui

import (
	"testing"
	"time"
)

// While Engine reloads the same file the deck reports no track for a moment
// but keeps naming the hint: Go keeps the by-deck hint, so a later partial
// PATCH updates it instead of starting a new, empty one.
func TestRemoteDeckHintKeptOverTheReloadGap(t *testing.T) {
	now := time.Unix(1000, 0)
	path := "net://4f1c/Denon DJ/Music/a.flac"
	loaded := remoteDeck{Deck: 1, Local: true, Loaded: true, Title: "A", Artist: "B", Path: path}
	l := remoteTestLoader(&now, loaded)
	id, _, _ := l.patchDeckHint(1, "", "", path, hintPatchJSON(t, `{"transition":{"short":"Kurz"}}`), true)
	l.pollHints(map[string]int{id: 1}) // the deck holds it
	held := loaded
	held.Hint = id
	l.report([]remoteDeck{held}, nil, true)
	l.report([]remoteDeck{{Deck: 1, Local: true, Hint: id}}, nil, true) // reload gap
	l.report([]remoteDeck{held}, nil, true)
	again, code, err := l.patchDeckHint(1, "", "", path, hintPatchJSON(t, `{"wish":true}`), true)
	if code != 200 || err != nil || again != id {
		t.Fatalf("after the reload gap: %q %d %v, want %q", again, code, err, id)
	}
	if h := l.deckHints[1]; h.Hint.Short != "Kurz" || !h.Hint.Wish {
		t.Fatalf("partial PATCH lost the text: %+v", h.Hint)
	}
}

// A path from a stick written on macOS names umlauts decomposed (NFD); the
// deck reports them composed (NFC). Both name the same file.
func TestRemoteDeckHintPathIgnoresUnicodeForm(t *testing.T) {
	now := time.Unix(1000, 0)
	nfc := "net://4f1c/Denon DJ/Music/Grün.flac"
	nfd := "net://4f1c/Denon%20DJ/Music/Grün.flac"
	l := remoteTestLoader(&now, remoteDeck{Deck: 1, Local: true, Loaded: true, Title: "Grün", Artist: "X", Path: nfc})
	if _, code, err := l.patchDeckHint(1, "", "", nfd, hintPatchJSON(t, `{"transition":{"short":"s"}}`), true); code != 200 {
		t.Fatalf("NFD path: %d %v", code, err)
	}
}
