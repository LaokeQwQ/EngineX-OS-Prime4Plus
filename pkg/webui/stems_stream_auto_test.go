//go:build unix

package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

const streamStemsTestURI = "streaming://TIDAL/Track/71"

// The renderer fixture synthesizes silence, never downloading or decoding
// audio. The gateway row and the Jobs cache are the real lookup path.
func streamStemsFixture(t *testing.T) (*Server, *liveControlFixture, string) {
	t.Helper()
	f := newLiveControlFixture(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	root := t.TempDir()
	path := filepath.Join(root, "nas-song.wav")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		cfg:         Config{MediaRoot: root},
		jobs:        &Jobs{files: map[string]fetched{}},
		liveStems:   &liveStemsService{ctx: ctx, stop: cancel, ctrl: f.controller, sched: f.scheduler},
		streamStems: streamStemsQueue{notify: make(chan struct{}, 1), enabled: true},
	}
	t.Cleanup(func() {
		s.closeStreamStems()
		cancel()
		s.liveStems.wg.Wait()
	})
	s.tidal = &tidalGateway{s: s, tracks: map[int64]trackRef{
		71: {track: providers.Track{Provider: "webdav", ID: "mine"}},
		72: {track: providers.Track{Provider: "spotify", ID: "restricted"}},
	}}
	original := f.controller.opts.ResolveTrack
	f.controller.opts.ResolveTrack = func(ctx context.Context, deck int, p string) (string, error) {
		if p != path && p != "/deck/authorized.wav" {
			t.Errorf("untrusted path sent to renderer: %q", p)
			return "", errors.New("unexpected path")
		}
		return original(ctx, deck, "/deck/authorized.wav")
	}
	if err := f.controller.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	return s, f, path
}

func awaitStreamStems(t *testing.T, s *Server, ready func(liveDeckFeed) bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		s.liveStems.mu.Lock()
		done := ready(s.liveStems.feeds[0])
		s.liveStems.mu.Unlock()
		if done {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("stream Stems worker did not reach expected state")
}

func cacheStreamStemsFixture(s *Server, path string) {
	track := s.tidal.tracks[71].track
	s.jobs.mu.Lock()
	s.jobs.files[trackKey(track)] = fetched{matched: track, dl: &deemixclient.Download{Path: path}}
	s.jobs.mu.Unlock()
}

func TestStreamStemsRetriesOnCompletionAndCancelsOnDisable(t *testing.T) {
	s, f, path := streamStemsFixture(t)
	d := deckState{Deck: 1, rawNet: streamStemsTestURI, Path: "/display/guess.wav", SampleRate: 8000, Frame: 81000, Playing: true}
	s.feedLiveStemsDecks([]deckState{d})
	awaitStreamStems(t, s, func(p liveDeckFeed) bool {
		return p.stream != nil && p.stream.waiting && !p.stream.retryAt.IsZero()
	})
	if f.resolves.Load() != 0 {
		t.Fatal("attempted to open incomplete stream")
	}

	cacheStreamStemsFixture(s, path)
	// No further deck event: completion alone must recover this first play.
	s.notifyStreamStems(71)
	req := waitLiveControlRequest(t, f)
	awaitStreamStems(t, s, func(p liveDeckFeed) bool { return p.path == path && p.lastFrame == d.Frame })
	for i := 0; i < 30; i++ {
		s.feedLiveStemsDecks([]deckState{d})
		s.notifyStreamStems(71)
	}
	s.liveStems.mu.Lock()
	s.setStreamStemsLocked(false)
	s.liveStems.mu.Unlock()
	select {
	case <-req.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("disable did not cancel auto render")
	}
	s.feedLiveStemsDecks([]deckState{d})
	if f.resolves.Load() != 1 || f.scheduler.ActiveDeckMask()&1 != 0 || !f.controller.Active() {
		t.Fatal("expected one automatic load, no active ring, Instant Stems still enabled")
	}
}

func TestStreamStemsSupersededWhileResolving(t *testing.T) {
	s, f, path := streamStemsFixture(t)
	cacheStreamStemsFixture(s, path)
	started := make(chan struct{})
	stopped := make(chan struct{})
	f.controller.opts.ResolveTrack = func(ctx context.Context, _ int, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return "", ctx.Err()
	}
	d := deckState{Deck: 1, Net: streamStemsTestURI, SampleRate: 8000}
	s.feedLiveStemsDecks([]deckState{d})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("cache did not start resolving")
	}
	for i := 0; i < 100; i++ {
		d.Frame++
		s.feedLiveStemsDecks([]deckState{d})
	}
	d.Net = "streaming://TIDAL/Track/72"
	d.Path = path
	s.feedLiveStemsDecks([]deckState{d})
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("superseded load not canceled")
	}
	awaitStreamStems(t, s, func(p liveDeckFeed) bool {
		return p.path == "" && p.stream != nil && p.stream.id == 72 && p.stream.stopped
	})
	if f.scheduler.ActiveDeckMask()&1 != 0 {
		t.Fatal("stale or restricted file accepted")
	}
}

func TestStreamStemsPreservesManualLoad(t *testing.T) {
	s, f, path := streamStemsFixture(t)
	cacheStreamStemsFixture(s, path)
	if err := f.controller.FeedLoad(context.Background(), 1, "/deck/authorized.wav", 0); err != nil {
		t.Fatal(err)
	}
	req := waitLiveControlRequest(t, f)
	s.feedLiveStemsDecks([]deckState{{Deck: 1, streamURI: streamStemsTestURI}})
	awaitStreamStems(t, s, func(p liveDeckFeed) bool { return p.stream != nil && p.stream.stopped })
	s.closeStreamStems()
	if f.resolves.Load() != 1 || f.scheduler.ActiveDeckMask()&1 == 0 {
		t.Fatal("manual load was replaced")
	}
	select {
	case <-req.canceled:
		t.Fatal("automatic cleanup canceled manual load")
	default:
	}
	f.controller.FeedUnload(1)
}

func TestStreamStemsPriorityAndBackoff(t *testing.T) {
	ctrl := &LiveStemsController{}
	svc := &liveStemsService{ctrl: ctrl}
	svc.feeds[0].stream = &streamStemsLoad{id: 1, queued: true}
	svc.feeds[1].stream = &streamStemsLoad{id: 2, queued: true, playing: true}
	if i := svc.nextStreamLocked(); i != 1 {
		t.Fatalf("selected %d before playing deck", i)
	}
	svc.feeds[0].stream.queued = false // renderer failed, not a cache miss
	svc.feeds[1].stream.queued = false
	svc.feeds[1].stream.waiting = true
	svc.feeds[0].stream.ready.Store(true)
	if i := svc.nextStreamLocked(); i != -1 {
		t.Fatal("unrelated hint bypassed backoff")
	}
	svc.feeds[1].stream.ready.Store(true)
	if i := svc.nextStreamLocked(); i != 1 {
		t.Fatal("cache completion did not retry the waiting deck")
	}
}

func TestStreamStemsDisabledRejectsDisplayGuessesAndStaleNAS(t *testing.T) {
	s, f, path := streamStemsFixture(t)
	cacheStreamStemsFixture(s, path)
	s.liveStems.mu.Lock()
	s.setStreamStemsLocked(false)
	s.liveStems.mu.Unlock()
	for _, d := range []deckState{
		{Deck: 1, Net: streamStemsTestURI, Path: path},
		{Deck: 1, rawNet: streamStemsTestURI, Path: path},
		{Deck: 1, streamURI: streamStemsTestURI, Path: path},
		{Deck: 1, Net: "STREAMING://other/Track/71", Path: path},
	} {
		if got := s.resolveDeckAudioPath(d); got != "" {
			t.Fatalf("resolved a streaming display path: %q", got)
		}
		s.feedLiveStemsDecks([]deckState{d})
		s.notifyStreamStems(71)
	}
	if s.streamStems.running || s.streamStems.watching[0].Load() != nil || f.resolves.Load() != 0 {
		t.Fatal("disabled mode started background work")
	}
	s.jobs.nasGen.Add(1)
	if p, _ := s.streamStemsFile(&streamStemsLoad{ctx: context.Background(), uri: streamStemsTestURI}); p != "" {
		t.Fatal("accepted a file from a previous NAS generation")
	}
}

// The telemetry cache may still report local A while the user has already
// claimed the renderer for B, including a manual reload of A itself.
func TestStreamStemsLocalToManualThenStream(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		pending, loading, samePath bool
	}{
		{"active_then_stream", false, false, false},
		{"active_same_path_then_loading", false, true, true},
		{"pending_then_loading", true, true, false},
		{"pending_same_path_then_stream", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, path := streamStemsFixture(t)
			cacheStreamStemsFixture(s, path)
			local := deckState{Deck: 1, Path: path, SampleRate: 8000}
			s.feedLiveStemsDecks([]deckState{local})
			s.liveStems.wg.Wait() // no stream worker yet
			if f.resolves.Load() != 1 || f.scheduler.ActiveDeckMask()&1 == 0 {
				t.Fatal("local telemetry did not own the deck")
			}
			manual := "/deck/authorized.wav"
			if tc.samePath {
				manual = path
			}
			type requestKey struct{}
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), requestKey{}, true))
			defer cancel()
			entered, release := make(chan struct{}), make(chan struct{})
			resolve := f.controller.opts.ResolveTrack
			f.controller.opts.ResolveTrack = func(ctx context.Context, deck int, p string) (string, error) {
				if ctx.Value(requestKey{}) != nil {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return "", ctx.Err()
					}
				}
				return resolve(ctx, deck, p)
			}
			done := make(chan int, 1)
			go func() {
				w := httptest.NewRecorder()
				r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/event", nil)
				f.controller.load(w, r, liveStemsEvent{Deck: 1, TrackPath: manual, SampleRate: 8000, TotalFrames: 3000000})
				done <- w.Code
			}()
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("manual load never started")
			}
			finish := func() {
				t.Helper()
				close(release)
				select {
				case code := <-done:
					if code != http.StatusOK {
						t.Fatalf("manual load returned %d", code)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("manual load blocked")
				}
			}
			if !tc.pending {
				finish()
			}
			local.Frame = 120000
			s.feedLiveStemsDecks([]deckState{local})
			if tc.loading {
				s.feedLiveStemsDecks([]deckState{{Deck: 1, SongLoading: true}})
			}
			s.feedLiveStemsDecks([]deckState{{Deck: 1, Net: streamStemsTestURI}})
			awaitStreamStems(t, s, func(p liveDeckFeed) bool { return p.stream != nil && p.stream.stopped })
			if tc.pending {
				finish()
			}
			s.closeStreamStems()
			f.controller.mu.Lock()
			active, owner := f.controller.active[0], f.controller.automatic[0]
			f.controller.mu.Unlock()
			if active != manual || owner != nil || f.resolves.Load() != 2 || f.scheduler.ActiveDeckMask()&1 == 0 {
				t.Fatalf("manual deck displaced: path=%q automatic=%t resolves=%d", active, owner != nil, f.resolves.Load())
			}
			f.controller.FeedUnload(1)
		})
	}
}

// /clock forwards the decoded deck without populating the shadow-only
// streamURI field. The gateway source supersedes even a usable local path.
func TestStreamStemsClockJSONPrefersStreamURI(t *testing.T) {
	s, f, path := streamStemsFixture(t)
	cacheStreamStemsFixture(s, path)
	var decks []deckState
	if err := json.Unmarshal([]byte(`[{"deck":1,"net":"net://unit/USB1/Music/local.wav","streamUri":"streaming://TIDAL/Track/71"}]`), &decks); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(s.cfg.MediaRoot, "USB1", "Music", "local.wav")
	writeSilentWAV(t, local, 1)
	if got := s.resolveDeckAudioPath(deckState{Net: decks[0].Net}); got != local {
		t.Fatalf("fixture local source = %q, want %q", got, local)
	}
	if liveDeckStreamURI(decks[0]) != streamStemsTestURI || s.resolveDeckAudioPath(decks[0]) != "" {
		t.Fatal("local path masked JSON streamUri")
	}
	s.liveStems.mu.Lock()
	s.setStreamStemsLocked(false)
	s.liveStems.mu.Unlock()
	s.feedLiveStemsDecks(decks)
	if s.liveStems.feeds[0].owner != nil || s.streamStems.running || f.resolves.Load() != 0 {
		t.Fatal("disabled streaming fell back to local telemetry")
	}
	s.liveStems.mu.Lock()
	s.setStreamStemsLocked(true)
	s.liveStems.mu.Unlock()
	s.feedLiveStemsDecks(decks)
	awaitStreamStems(t, s, func(p liveDeckFeed) bool {
		return p.stream != nil && p.stream.id == 71 && p.path == path
	})
	if f.resolves.Load() != 1 {
		t.Fatal("expected one gateway load")
	}
}

// Reproduce the state left by a local ReadSlice failure: just the scheduler
// drops the ring; the same renderer is online and the controller still owns it.
func TestStreamStemsRecoverDetachedRingUnlessManuallyUnloaded(t *testing.T) {
	s, f, path := streamStemsFixture(t)
	cacheStreamStemsFixture(s, path)
	decks := []deckState{{Deck: 1, Net: streamStemsTestURI, Frame: 80000, SampleRate: 8000}}
	report := func() { s.feedLiveStemsDecks(decks) }
	loaded := func() {
		t.Helper()
		awaitStreamStems(t, s, func(p liveDeckFeed) bool { return p.path == path && p.stream != nil })
	}
	// Advance only the deadlines; no sleeps or timer-driven work.
	expire := func(check bool) {
		s.liveStems.mu.Lock()
		defer s.liveStems.mu.Unlock()
		a := s.liveStems.feeds[0].stream
		if check {
			a.checkAt = time.Time{}
		} else {
			a.retryAt = time.Time{}
		}
	}
	detach := func(want time.Duration) {
		t.Helper()
		f.scheduler.OnTrackUnload(1)
		expire(true)
		report()
		s.liveStems.mu.Lock()
		defer s.liveStems.mu.Unlock()
		p := s.liveStems.feeds[0]
		if p.path != "" || p.stream.waiting || p.stream.delay != want || p.stream.retryAt.IsZero() {
			t.Fatalf("detached ring path=%q delay=%s, want backoff %s", p.path, p.stream.delay, want)
		}
		p.stream.retryAt = time.Now().Add(time.Hour)
	}
	report()
	loaded()
	waitLiveControlRequest(t, f) // first segment is still warming
	expire(true)
	report()
	loaded()
	if f.resolves.Load() != 1 {
		t.Fatal("warmup triggered a reload")
	}
	detach(time.Second)
	s.notifyStreamStems(71)
	report()
	if f.resolves.Load() != 1 || f.scheduler.ActiveDeckMask()&1 != 0 {
		t.Fatal("completion hint bypassed ring failure backoff")
	}
	expire(false)
	report()
	loaded()
	if f.resolves.Load() != 2 || f.scheduler.ActiveDeckMask()&1 == 0 {
		t.Fatal("same-track telemetry did not recover the dropped ring")
	}
	detach(2 * time.Second)
	f.controller.FeedUnload(1)
	expire(false)
	report()
	awaitStreamStems(t, s, func(p liveDeckFeed) bool { return p.stream != nil && p.stream.stopped })
	if f.resolves.Load() != 2 || f.scheduler.ActiveDeckMask()&1 != 0 {
		t.Fatal("retry reopened a manually unloaded track")
	}
}
