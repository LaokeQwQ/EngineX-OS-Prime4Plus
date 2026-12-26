package webui

import (
	"context"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

type listsOnly struct{ providers.Provider }

func (listsOnly) Playlists(context.Context) ([]providers.Playlist, error)   { return nil, nil }
func (listsOnly) Tracks(context.Context, string) ([]providers.Track, error) { return nil, nil }

// #475: the first LOAD of a Deezer song began with the sign-in. A DJ who looks at a list of Deezer is about to load from it.
func TestAListOfDeezerSignsIn(t *testing.T) {
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	asked := make(chan struct{}, 9)
	s.SetDeezerSignIn(func() { asked <- struct{}{} })
	look := func(provider string) int {
		t.Helper()
		if _, err := s.tidal.browseLists(t.Context(), &Session{ID: "x", Provider: provider, p: listsOnly{}}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.tidal.browseTracks(t.Context(), provider, "x", listsOnly{}, "1"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		n := len(asked)
		for range n {
			<-asked
		}
		return n
	}
	if n := look("spotify"); n != 0 {
		t.Fatalf("a list of Spotify asked %d time(s)", n)
	}
	if n := look("deezer"); n != 1 {
		t.Fatalf("a list and its songs asked %d time(s), want once", n)
	}
	if n := look("deezer"); n != 0 {
		t.Fatalf("the next look asked %d time(s): the sign-in is kept", n)
	}
	s.callbacksMu.Lock()
	s.deezerSignedIn = time.Now().Add(-deezerSignInEvery)
	s.callbacksMu.Unlock()
	if n := look("deezer"); n != 1 {
		t.Fatalf("a later look asked %d time(s), want once", n)
	}
}

// Engine 5.4.0 plays what it can name: see carrierCodec.
func TestEveryFileGoesUnderANameEngineKnows(t *testing.T) {
	for ext, want := range map[string][2]string{
		"flac": {"flac", "flac"}, "mp3": {"mp3", "mp3"}, "m4a": {"mp4a.40.2", "mp4"}, "aac": {"mp4a.40.2", "mp4"},
		"wav": {"mp3", "mp3"}, "aif": {"mp3", "mp3"}, "aiff": {"mp3", "mp3"}, "aifc": {"mp3", "mp3"},
	} {
		codec, name := carrierCodec(localCodecs["."+ext], map[bool]string{true: "mp4", false: ext}[want[1] == "mp4"])
		if codec != want[0] || name != want[1] {
			t.Errorf(".%s goes as %s in .%s, want %s in .%s", ext, codec, name, want[0], want[1])
		}
	}
	if codec, name := carrierCodec("alac", "mp4"); codec != "mp4a.40.2" || name != "mp4" {
		t.Errorf("ALAC goes as %s in .%s", codec, name)
	}
	if codec, name := carrierCodec("vorbis", "ogg"); codec != "mp3" || name != "mp3" {
		t.Errorf("Vorbis goes as %s in .%s", codec, name)
	}
}
