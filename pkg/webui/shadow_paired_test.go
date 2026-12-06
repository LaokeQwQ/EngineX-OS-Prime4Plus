package webui

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// #201: the other player's active layer reaches QML on every shadow path
// (Engine, auto, CDJ display), an empty active deck included, and a layer
// switch alone wakes the long poll (a new version).
func TestShadowPeerActiveLayer(t *testing.T) {
	roleBefore := fourDeckRolePath
	fourDeckRolePath = filepath.Join(t.TempDir(), "role")
	defer func() { fourDeckRolePath = roleBefore }()
	os.WriteFile(fourDeckRolePath, []byte("13\n"), 0o644)
	for _, mode := range []string{"engine", "auto", "cdj"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
			s.shadow.dataRoot, s.shadow.mediaRoot = t.TempDir(), t.TempDir()
			srv := httptest.NewServer(s)
			defer srv.Close()
			uiPost(t, srv.URL, "shadowMode="+mode)
			now := time.Now()
			// The peer (role 24) on Layer B: deck 4 active and empty, deck 2 idle.
			s.shadow.mu.Lock()
			s.shadow.takePeer("peer-b", []deckState{{Deck: 2}, {Deck: 4, Active: true}}, now)
			ver := s.shadow.ver
			s.shadow.mu.Unlock()
			active := func() []int {
				role, decks := shadowGetJSON(t, srv.URL+"/v1/enginex/shadow")
				if role != "13" {
					t.Fatalf("role %q", role)
				}
				var on []int
				for _, d := range decks {
					if d.Active {
						on = append(on, d.Deck)
					}
				}
				return on
			}
			if got := active(); !slices.Equal(got, []int{4}) {
				t.Fatalf("peer on Layer B: active %v, want [4]", got)
			}
			// The peer presses Layer: only the flag moves.
			s.shadow.mu.Lock()
			s.shadow.takePeer("peer-b", []deckState{{Deck: 2, Active: true}, {Deck: 4}}, now.Add(40*time.Millisecond))
			bumped := s.shadow.ver > ver
			s.shadow.mu.Unlock()
			if !bumped {
				t.Fatal("a layer switch alone did not wake the long poll")
			}
			if got := active(); !slices.Equal(got, []int{2}) {
				t.Fatalf("peer on Layer A: active %v, want [2]", got)
			}
		})
	}
}
