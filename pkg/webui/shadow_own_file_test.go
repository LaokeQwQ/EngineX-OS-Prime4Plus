package webui

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A linked player's track is looked for on this player's own drives at every poll of the shadow decks. The look was made under the lock that
// every shadow request takes: a stick that did not answer stopped the shadow decks, their positions and this player's own posts.
func TestAStickThatDoesNotAnswerDoesNotStopTheShadowDecks(t *testing.T) {
	stuck, answer := make(chan struct{}), make(chan struct{})
	look := findOwnFile
	var hang atomic.Bool
	findOwnFile = func(np, dataRoot, mediaRoot string, engineCache bool) string {
		if !hang.Load() {
			return "/media/USB/Contents/track.flac"
		}
		select {
		case stuck <- struct{}{}:
		default:
		}
		<-answer
		return ""
	}
	s := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	defer s.Close()
	defer func() { // every look ends before the real one is put back
		close(answer)
		for busy := true; busy; time.Sleep(time.Millisecond) {
			s.shadow.ownFileMu.Lock()
			busy = false
			for _, f := range s.shadow.ownFiles {
				busy = busy || f.look != nil
			}
			s.shadow.ownFileMu.Unlock()
		}
		findOwnFile = look
	}()
	s.shadow.dataRoot, s.shadow.mediaRoot = t.TempDir(), t.TempDir()
	post := func(net string) {
		s.shadow.mu.Lock()
		s.shadow.peerDecks[1] = peerDeck{deckState: deckState{Deck: 1, Net: net}, ip: "192.0.2.7", at: time.Now()}
		s.shadow.mu.Unlock()
	}
	compose := func() chan []deckState {
		c := make(chan []deckState, 1)
		go func() { c <- s.shadowComposeLegacy("24", time.Now()) }()
		return c
	}
	quick := func(what string) {
		t.Helper()
		done := make(chan int, 1)
		go func() {
			r := httptest.NewRequest("POST", "/v1/enginex/decks/alive", strings.NewReader("[]"))
			r.RemoteAddr = "127.0.0.1:40000"
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			done <- w.Code
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: another shadow request waits for the stick", what)
		}
	}
	post("net://uuid/USB/Contents/track.flac")
	if out := <-compose(); len(out) != 1 || out[0].Path != "/media/USB/Contents/track.flac" {
		t.Fatalf("this player's own file: %+v", out)
	}
	hang.Store(true)
	for range 3 { // three polls: the last answer stands
		c := compose()
		quick("a known track")
		select {
		case out := <-c:
			if len(out) != 1 || out[0].Path != "/media/USB/Contents/track.flac" || out[0].Loading {
				t.Fatalf("a stick that does not answer took the track away: %+v", out)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the poll waits for the stick")
		}
	}
	s.shadow.ownFileMu.Lock()
	n := len(s.shadow.ownFiles)
	s.shadow.ownFileMu.Unlock()
	if n != 1 {
		t.Fatalf("%d tracks kept in mind, want 1", n)
	}
	// A new track: its first answer is waited for, but by its own poll only.
	post("net://uuid/USB/Contents/next.flac")
	c := compose()
	select {
	case <-stuck:
	case <-time.After(5 * time.Second):
		t.Fatal("the new track is not looked for")
	}
	quick("a new track")
	select {
	case out := <-c:
		t.Fatalf("answered without having looked: %+v", out)
	case <-time.After(100 * time.Millisecond):
	}
}

// Two polls at a time, and the linked player loads another track between them. The first poll waited for a drive, looked its next track up
// in the table again, and found the entry gone: a nil pointer.
func TestATrackThatGoesDuringAPollIsStillAnswered(t *testing.T) {
	look := findOwnFile
	defer func() { findOwnFile = look }()
	var answer atomic.Pointer[chan struct{}]
	findOwnFile = func(net, _, _ string, _ bool) string {
		if strings.HasSuffix(net, "slow") {
			<-*answer.Load()
		}
		return "/media/" + filepath.Base(net)
	}
	s := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	defer s.Close()
	decks := func(names ...string) {
		s.shadow.mu.Lock()
		defer s.shadow.mu.Unlock()
		clear(s.shadow.peerDecks)
		for i, name := range names {
			s.shadow.peerDecks[i+1] = peerDeck{deckState: deckState{Deck: i + 1, Net: "net://uuid/USB/" + name}, ip: "192.0.2.7", at: time.Now()}
		}
	}
	until := func(what string, ok func(files map[string]*ownFile) bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			s.shadow.ownFileMu.Lock()
			done := ok(s.shadow.ownFiles)
			s.shadow.ownFileMu.Unlock()
			if done {
				return
			}
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	poll := func() chan map[string]string {
		c := make(chan map[string]string, 1)
		go func() { c <- s.shadow.ownFilesOfPeers() }()
		return c
	}
	for range 6 { // the tracks come in any order: with the slow one last nothing shows
		slow := make(chan struct{})
		answer.Store(&slow)
		decks("slow", "a", "b", "c")
		first := poll()
		until("the three quick looks", func(files map[string]*ownFile) bool {
			n := 0
			for net, f := range files {
				if !strings.HasSuffix(net, "slow") && f.known && f.look == nil {
					n++
				}
			}
			return n == 3
		})
		decks("slow")
		second := poll()
		until("the entries of the tracks that went", func(files map[string]*ownFile) bool { return len(files) == 1 })
		close(slow)
		if got := <-first; len(got) != 4 || got["net://uuid/USB/a"] != "/media/a" || got["net://uuid/USB/slow"] != "/media/slow" {
			t.Fatalf("the first poll: %v", got)
		}
		if got := <-second; len(got) != 1 || got["net://uuid/USB/slow"] != "/media/slow" {
			t.Fatalf("the second poll: %v", got)
		}
		decks()
		<-poll()
	}
}

// #606: the screens are told when a shadow deck holds this player's own file. A cue list of the other player's was written into the DJ's own library
// as if the file were a copy, and a cue that was set while the cable was out went from the drive.
func TestAShadowDeckSaysWhenItHoldsThisPlayersOwnFile(t *testing.T) {
	look := findOwnFile
	defer func() { findOwnFile = look }()
	findOwnFile = func(net, _, _ string, _ bool) string {
		if strings.HasPrefix(net, "net://us/") {
			return "/media/USB/ours.wav"
		}
		return ""
	}
	s := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.shadow.dataRoot, s.shadow.mediaRoot = t.TempDir(), t.TempDir()
	deck := func(d deckState) deckState {
		t.Helper()
		s.shadow.mu.Lock()
		s.shadow.peerDecks[1] = peerDeck{deckState: d, ip: "192.0.2.7", at: time.Now()}
		s.shadow.mu.Unlock()
		out := s.shadowComposeLegacy("24", time.Now())
		if len(out) != 1 {
			t.Fatalf("%d decks", len(out))
		}
		return out[0]
	}
	if d := deck(deckState{Deck: 1, Net: "net://us/USB/ours.wav"}); d.Path != "/media/USB/ours.wav" || !d.OwnFile {
		t.Fatalf("this player's own file: %+v", d)
	}
	s.shadow.mu.Lock()
	s.shadow.files["peer:"+stableTrackKey("k1-1")] = "/data/enginex/shadow-v3/peer-k1/theirs.wav"
	s.shadow.mu.Unlock()
	if d := deck(deckState{Deck: 1, Key: "k1-1", Ext: ".wav"}); d.OwnFile || !strings.Contains(d.Path, "shadow-v3") {
		t.Fatalf("a copy: %+v", d)
	}
}
