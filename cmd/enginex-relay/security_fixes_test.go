package main

import (
	"testing"
	"time"
)

func TestDeckStoreRejectsXSSConsoleURLAndShortAccessCode(t *testing.T) {
	ds := newDeckStore("")

	// Short (<8 normalized chars) access codes must not be accepted for login.
	ds.upsert(deckInfo{ID: "short", LANIP: "192.168.1.50", AccessCode: "1234"})
	if ds.checkAccessCode("1234") {
		t.Fatal("checkAccessCode accepted a 4-char code")
	}

	// Valid 8-char code is accepted.
	ds.upsert(deckInfo{ID: "good", LANIP: "192.168.1.51", AccessCode: "ABCD-1234"})
	if !ds.checkAccessCode("ABCD-1234") {
		t.Fatal("checkAccessCode rejected valid 8-char code")
	}

	// javascript: consoleUrl must be rejected / never stored.
	saved := ds.upsert(deckInfo{ID: "xss", LANIP: "192.168.1.52", ConsoleURL: "javascript:alert(1)"})
	if saved.ConsoleURL != "http://192.168.1.52:8080" {
		t.Fatalf("unexpected consoleURL for javascript: input: %q", saved.ConsoleURL)
	}
	saved2 := ds.upsert(deckInfo{ID: "xss2", LANIP: "bad host/evil", ConsoleURL: "javascript:alert(2)"})
	if saved2.ConsoleURL != "" || saved2.LANIP != "" {
		t.Fatalf("expected invalid LANIP and javascript: URL to be dropped, got %+v", saved2)
	}

	// Bounded maxDecks cap.
	for i := 0; i < maxDecks+20; i++ {
		ds.upsert(deckInfo{ID: "deck-" + time.Duration(i).String(), LANIP: "192.168.1.60"})
	}
	if len(ds.m) > maxDecks {
		t.Fatalf("deckStore grew beyond maxDecks=%d: got %d", maxDecks, len(ds.m))
	}
}
