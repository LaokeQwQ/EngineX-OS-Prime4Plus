package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/bridge"
)

var errBatchPlaying = errors.New("playing on a deck")

// errBatchEject ends the read of a song whose drive the DJ ejects.
var errBatchEject = errors.New("the drive is being ejected")

// Analyze must work when Remote Load and linked decks are both off. Only
// accept the local Engine view's small activity sample, never a LAN client.
type batchActivity struct {
	sync.Mutex
	decks           []deckState
	at, bridgeAt    time.Time
	uiBusyUntil     time.Time
	active, loading bool
	known           bool // the screen has told it a moment ago
}

func (s *Server) observeBatchDecks(r *http.Request) {
	raw := r.Header.Get("X-EngineX-Batch")
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if raw == "" || len(raw) > 32<<10 || !net.ParseIP(host).IsLoopback() {
		return
	}
	data, err := url.PathUnescape(raw)
	var decks []deckState
	if err != nil || json.Unmarshal([]byte(data), &decks) != nil || len(decks) > 4 {
		return
	}
	a := &s.libraryAnalysis.activity
	a.Lock()
	a.at, a.decks = time.Now(), decks
	a.Unlock()
}

// decksKnown reports whether the unit's screen has told lately what its decks do. It does only while something wants to know (deckClockWanted). Call
// deckBusy first.
func (s *Server) decksKnown() bool {
	a := &s.libraryAnalysis.activity
	a.Lock()
	defer a.Unlock()
	return a.known || time.Since(a.at) < 3*time.Second
}

func (s *Server) deckBusy(path string) (playing, loading bool) {
	a := &s.libraryAnalysis.activity
	a.Lock()
	if time.Since(a.bridgeAt) > 250*time.Millisecond {
		a.active, a.loading, a.known = bridge.DeckActivityState()
		a.bridgeAt = time.Now()
	}
	playing, loading = path == "" && a.active, a.loading || s.analyzerDeckLoads.Load() > 0
	decks, at := a.decks, a.at
	a.Unlock()
	match := func(uri string) bool {
		if uri == "" {
			return false
		}
		if strings.HasPrefix(uri, "net://") {
			uri = netPathFile(uri, shadowDataRoot, s.mediaRoot())
		} else if u, err := url.Parse(uri); err == nil && u.Scheme != "" {
			uri = u.Path
		}
		return sameTrackPath(path, uri)
	}
	scan := func(ds []deckState) {
		for _, d := range ds {
			loading = loading || d.SongLoading
			if d.Playing || d.Cue || d.Scratch {
				playing = playing || path == "" || match(d.Path) || match(d.libraryPath) || match(d.Net) || match(d.rawNet)
			}
		}
	}
	if time.Since(at) < 3*time.Second {
		scan(decks)
	}
	if sh := s.shadow; sh != nil {
		sh.mu.Lock()
		if time.Since(sh.ownAt) < 3*time.Second {
			scan(sh.own)
		}
		sh.mu.Unlock()
	}
	return
}

func (s *Server) batchLoading() bool            { _, loading := s.deckBusy(""); return loading }
func (s *Server) batchPlaying(path string) bool { playing, _ := s.deckBusy(path); return playing }

func (s *Server) yieldBatch(ctx context.Context) error {
	for {
		active, loading := s.deckBusy("")
		if !loading && !s.uiBusy() {
			if active {
				return waitLibraryAnalysis(ctx, 2*time.Millisecond)
			}
			return ctx.Err()
		}
		if err := waitLibraryAnalysis(ctx, deckLoadPoll); err != nil {
			return err
		}
	}
}
