package webui

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

type accountLists struct {
	ownLists
	account string
}

func (p accountLists) CacheNamespace() string { return p.account }

// The deck is switched on where the service does not answer: the DJ's lists are there from
// the copy on disk. Another account that is signed in then never sees them.
func TestSavedListsAreFoundAfterARestart(t *testing.T) {
	uiDir, state := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("scope=beatport\nlang=en\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(session string, p providers.Provider) string { // one start of the deck; a session's ID is new each time
		s := New(Config{UIDir: uiDir, StateDir: state, Factory: func(string, bool, string) (providers.Provider, error) { return nil, errors.New("unconfigured") }}, nil)
		defer s.Close()
		s.sessions[session] = &Session{ID: session, Provider: "beatport", Ready: true, p: p}
		return joinTitles(shownLists(t, s, "/v1/users/1/playlists?limit=50"))
	}
	mine := []providers.Playlist{{ID: "1", Title: "Warm up"}, {ID: "2", Title: "Peak"}}
	down := ownLists{err: providers.StatusError(503)}
	if got := run("one", accountLists{ownLists{lists: mine}, "id:1"}); got != "Warm up|Peak" {
		t.Fatalf("the first start shows %q", got)
	}
	if got := run("two", accountLists{down, "id:1"}); got != "Warm up|Peak" {
		t.Errorf("after a restart, with the service busy: %q", got)
	}
	if got := run("three", accountLists{down, "id:2"}); got != sourceFailedTitle("", "beatport", providers.StatusError(503)) {
		t.Errorf("another account sees %q", got)
	}
	if got := run("four", accountLists{down, ""}); got != sourceFailedTitle("", "beatport", providers.StatusError(503)) {
		t.Errorf("a login without a known account sees %q", got)
	}
}
