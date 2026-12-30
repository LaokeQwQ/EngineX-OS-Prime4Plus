//go:build unix

package webui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

const instantStemsFileName = "instant-stems.json"

type instantStemsState struct {
	Enabled bool `json:"enabled"`
}

type liveDeckFeed struct {
	path       string
	lastFrame  int64
	loop       stems.FrameRange
	rate       int
	epoch      uint64
	loadCancel context.CancelFunc
}

type liveStemsService struct {
	mu     sync.Mutex
	closed bool
	ctrl   *LiveStemsController
	sched  *stems.LiveScheduler
	mux    *http.ServeMux
	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
	feeds  [4]liveDeckFeed
}

func (s *Server) registerLiveStems() {
	s.liveStems = &liveStemsService{}
	for _, mux := range []*http.ServeMux{s.mux, func() *http.ServeMux {
		if s.tidal != nil {
			return s.tidal.mux
		}
		return nil
	}()} {
		if mux == nil {
			continue
		}
		mux.HandleFunc("GET "+liveStemsRoutePrefix+"/status", s.handleLiveStems)
		mux.HandleFunc("POST "+liveStemsRoutePrefix+"/event", s.handleLiveStems)
		mux.HandleFunc("POST "+liveStemsRoutePrefix+"/config", s.handleLiveStems)
	}
	s.mux.HandleFunc("GET /api/stems/live/status", s.handleLiveStems)
	s.mux.HandleFunc("POST /api/stems/live/config", s.handleLiveStems)
	if s.loadInstantStemsSetting() {
		s.ensureLiveStems()
	}
}

func (s *Server) handleLiveStems(w http.ResponseWriter, r *http.Request) {
	mux := s.ensureLiveStems()
	if mux == nil {
		liveStemsReply(w, http.StatusServiceUnavailable, liveStemsResult{Error: "live_stems_closed"})
		return
	}
	mux.ServeHTTP(w, r)
}

// liveStemsDecks is how many decks of this board may hold a track at once: the live
// scheduler sizes each deck's ring so that all of them fit its shared memory budget.
// Any unknown board (empty or absent from imagePrefixes) counts as four, which fits everywhere.
func liveStemsDecks(board string) int {
	if board == "" || fourDeckBoards[board] {
		return 4
	}
	for _, known := range imagePrefixes {
		if known == board {
			return 2
		}
	}
	return 4
}

func (s *Server) ensureLiveStems() *http.ServeMux {
	svc := s.liveStems
	if svc == nil {
		return nil
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if svc.closed {
		return nil
	}
	if svc.mux != nil {
		return svc.mux
	}
	sched := stems.NewLiveScheduler(stems.LiveSchedulerOptions{
		OpenSliceReader: stems.NewMultiFormatSliceOpener(analyzer.FindAVDecBinary()),
		NumSlots:        stems.LiveSlotsForDecks(liveStemsDecks(imagePrefix(deviceCompatible()))),
		IndexPath:       s.cfg.LiveStemsIndexPath,
	})
	ctrl := NewLiveStemsController(LiveStemsControllerOptions{
		Scheduler:         sched,
		Authorize:         s.authorized,
		Renderer:          s.liveStemsRendererSnapshot,
		ResolveTrack:      s.resolveLiveStemsTrack,
		StoreInstantStems: s.storeInstantStemsSetting,
		InitialEnabled:    s.loadInstantStemsSetting(),
	})
	mux := http.NewServeMux()
	ctrl.RegisterLiveStemsRoutes(mux)
	ctrl.RegisterAPIRoutes(mux, "/api/stems/live")

	watchCtx, cancel := context.WithCancel(context.Background())
	svc.sched = sched
	svc.ctrl = ctrl
	svc.mux = mux
	svc.ctx = watchCtx
	svc.stop = cancel
	svc.wg.Add(1)
	go func() {
		defer svc.wg.Done()
		ctrl.RunRendererWatch(watchCtx, time.Second)
	}()
	return mux
}

func (s *Server) closeLiveStems() {
	svc := s.liveStems
	if svc == nil {
		return
	}
	svc.mu.Lock()
	svc.closed = true
	for i := range svc.feeds {
		if svc.feeds[i].loadCancel != nil {
			svc.feeds[i].loadCancel()
		}
		svc.feeds[i] = liveDeckFeed{}
	}
	cancel := svc.stop
	sched := svc.sched
	svc.ctx = nil
	svc.stop = nil
	svc.sched = nil
	svc.ctrl = nil
	svc.mux = nil
	svc.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	svc.wg.Wait()
	if sched != nil {
		_ = sched.Close()
	}
}

func (s *Server) liveStemsReadyAndEnabled() bool {
	if s == nil {
		return false
	}
	svc := s.liveStems
	if svc == nil {
		return false
	}
	svc.mu.Lock()
	closed := svc.closed
	ctrl := svc.ctrl
	svc.mu.Unlock()
	return !closed && ctrl != nil && ctrl.Active()
}

func (s *Server) liveStemsActiveMask() uint32 {
	if s == nil {
		return 0
	}
	svc := s.liveStems
	if svc == nil {
		return 0
	}
	svc.mu.Lock()
	closed := svc.closed
	ctrl := svc.ctrl
	svc.mu.Unlock()
	if closed || ctrl == nil {
		return 0
	}
	return ctrl.ActiveDeckMask()
}

func (s *Server) resolveDeckAudioPath(d deckState) string {
	// /decks can populate Path with a shadow-display guess: a file on
	// another volume, a stripped display suffix or a cache basename.
	// For mixing, resolve only the reported volume and file. When that
	// source is absent, unload live audio and keep the original mix.
	if np := cmp.Or(d.rawNet, d.Net); strings.HasPrefix(np, "net://") {
		data, media := strings.TrimSpace(s.cfg.DataRoot), s.cfg.MediaRoot
		if s.shadow != nil {
			data, media = cmp.Or(data, s.shadow.dataRoot), cmp.Or(media, s.shadow.mediaRoot)
		}
		p := netPathFile(np, cmp.Or(data, shadowDataRoot), cmp.Or(media, s.mediaRoot()))
		if regularAudioFile(p) {
			return p
		}
		return ""
	}
	if p := strings.TrimSpace(d.Path); p != "" {
		return p
	}
	if d.Net != "" {
		if s.tidal != nil {
			if p := s.tidal.streamedFile(d.Net); p != "" {
				return p
			}
		}
		if s.shadow != nil && strings.HasPrefix(d.Net, "streaming://") {
			if st := s.shadow.streamingDownload(context.Background(), d.Net); st.path != "" {
				return st.path
			}
		}
	}
	return ""
}

func (s *Server) resetLiveFeedsLocked(svc *liveStemsService) {
	for i := range svc.feeds {
		if svc.feeds[i].loadCancel != nil {
			svc.feeds[i].loadCancel()
		}
		svc.feeds[i] = liveDeckFeed{}
	}
}

func (s *Server) feedLiveStemsDecks(decks []deckState) {
	if len(decks) == 0 || !s.liveStemsReadyAndEnabled() {
		if s != nil && s.liveStems != nil {
			svc := s.liveStems
			svc.mu.Lock()
			s.resetLiveFeedsLocked(svc)
			svc.mu.Unlock()
		}
		return
	}
	var resolved [4]struct {
		have bool
		d    deckState
		path string
	}
	for _, d := range decks {
		if d.Deck < 1 || d.Deck > 4 {
			continue
		}
		idx := d.Deck - 1
		if resolved[idx].have {
			continue
		}
		resolved[idx].have = true
		resolved[idx].d = d
		if !d.SongLoading && !d.Loading {
			resolved[idx].path = s.resolveDeckAudioPath(d)
		}
	}

	svc := s.liveStems
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if svc.closed || svc.ctrl == nil || svc.sched == nil || svc.ctx == nil || !svc.ctrl.Active() {
		s.resetLiveFeedsLocked(svc)
		return
	}
	clearEpoch := svc.ctrl.ClearEpoch()
	for idx := range resolved {
		if !resolved[idx].have {
			continue
		}
		d := resolved[idx].d
		deck := d.Deck
		path := resolved[idx].path
		prev := &svc.feeds[idx]
		if prev.path != "" && prev.epoch != clearEpoch {
			if prev.loadCancel != nil {
				prev.loadCancel()
			}
			*prev = liveDeckFeed{}
		}
		if path == "" || d.SongLoading || d.Loading {
			if prev.loadCancel != nil {
				prev.loadCancel()
				prev.loadCancel = nil
			}
			if prev.path != "" {
				*prev = liveDeckFeed{}
				svc.ctrl.FeedUnload(deck)
			}
			continue
		}
		rate := d.SampleRate
		if rate <= 0 && prev.rate > 0 {
			rate = prev.rate
		}
		if rate <= 0 {
			rate = svc.sched.Coverage(deck).SampleRate
		}
		if rate <= 0 {
			rate = 44100
		}
		var frame int64
		if d.Frame > 0 || (d.TotalFrames > 0 && d.Frame == 0) {
			frame = d.Frame
		} else if d.PositionMS > 0 {
			frame = int64(math.Round(d.PositionMS / 1000.0 * float64(rate)))
		}
		if frame < 0 {
			frame = 0
		}
		if path != prev.path {
			if prev.loadCancel != nil {
				prev.loadCancel()
			}
			loadCtx, loadCancel := context.WithCancel(svc.ctx)
			*prev = liveDeckFeed{path: path, lastFrame: frame, rate: rate, epoch: clearEpoch, loadCancel: loadCancel}
			ctrl := svc.ctrl
			svc.wg.Add(1)
			go func(ctx context.Context, cancel context.CancelFunc, c *LiveStemsController, deck int, p string, fr int64) {
				defer svc.wg.Done()
				defer cancel()
				_ = c.FeedLoad(ctx, deck, p, fr)
			}(loadCtx, loadCancel, ctrl, deck, path, frame)
			continue
		}
		prev.rate = rate
		loop := liveStemsLoop(d, rate)
		// An IN at the first frame has the same coordinates as no loop.
		if !d.Loop && d.LoopStatus != nil && *d.LoopStatus == 1 && d.LoopIn == 0 {
			loop.EndFrame = -1
		}
		if loop != prev.loop && svc.ctrl.FeedLoop(deck, path, loop) {
			prev.loop = loop
		}
		if d.Scratch || frame < prev.lastFrame || frame-prev.lastFrame > int64(rate)*2 {
			if err := svc.ctrl.FeedSlide(deck, path, frame); err == nil {
				prev.lastFrame = frame
			}
		} else if frame != prev.lastFrame {
			if svc.ctrl.FeedPlayhead(deck, path, frame) {
				prev.lastFrame = frame
			}
		}
	}
}

// liveStemsLoop is the loop a deck is in, in frames. While its IN is pressed and its OUT still to come it has no end.
func liveStemsLoop(d deckState, rate int) stems.FrameRange {
	at := func(ms float64) int64 { return int64(math.Round(ms / 1000 * float64(rate))) }
	switch {
	case d.Loop && d.LoopIn >= 0 && d.LoopOut > d.LoopIn:
		return stems.FrameRange{StartFrame: at(d.LoopIn), EndFrame: at(d.LoopOut)}
	case !d.Loop && d.LoopIn > 0 && d.LoopStatus != nil && *d.LoopStatus == 1:
		return stems.FrameRange{StartFrame: at(d.LoopIn)}
	}
	return stems.FrameRange{}
}

func (s *Server) loadInstantStemsSetting() bool {
	if s.cfg.StateDir == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(s.cfg.StateDir, instantStemsFileName))
	if err != nil {
		return false
	}
	var st instantStemsState
	if json.Unmarshal(b, &st) != nil {
		return false
	}
	s.instantStemsOn.Store(st.Enabled)
	return st.Enabled
}

// setInstantStems is the deck's own Settings row (POST ui, instantStems=0|1). The live
// stems routes ask for the console code, also from the deck; the settings route is where
// its QML may write. Never call it with uiMu held: the controller reads the Stems target.
func (s *Server) setInstantStems(ctx context.Context, enable bool) error {
	if s.liveStems == nil || s.ensureLiveStems() == nil {
		return errors.New("live_stems_closed")
	}
	s.liveStems.mu.Lock()
	ctrl := s.liveStems.ctrl
	s.liveStems.mu.Unlock()
	if ctrl == nil {
		return errors.New("live_stems_closed")
	}
	return ctrl.SetEnabled(ctx, enable)
}

func (s *Server) storeInstantStemsSetting(_ context.Context, enabled bool) error {
	if s.cfg.StateDir == "" {
		return errors.New("state directory unavailable")
	}
	b, err := json.Marshal(instantStemsState{Enabled: enabled})
	if err != nil {
		return err
	}
	if err := writeAtomicTemp(s.cfg.StateDir, "."+instantStemsFileName+"-*", filepath.Join(s.cfg.StateDir, instantStemsFileName), b, 0o600); err != nil {
		return err
	}
	s.instantStemsOn.Store(enabled)
	return nil
}

func (s *Server) resolveLiveStemsTrack(_ context.Context, _ int, rawPath string) (string, error) {
	roots := s.analyzerRoots()
	if dr := strings.TrimSpace(s.cfg.DataRoot); dr != "" {
		if abs, err := filepath.EvalSymlinks(dr); err == nil {
			dr = abs
		}
		roots = append(roots, filepath.Clean(dr))
	}
	resolved, _, msg := checkAnalyzerFile(rawPath, roots)
	if msg != "" {
		return "", errors.New(msg)
	}
	return resolved, nil
}

func healthEpochFromTime(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	ns := t.UnixNano()
	if ns <= 0 {
		return 1
	}
	return uint64(ns)
}

// liveStemsRendererSnapshot enforces external-compute-only gating for real-time stems.
// Targets "local", "official", or HPSS-only/non-realtime renderers never qualify.
func (s *Server) liveStemsRendererSnapshot() LiveStemsRenderer {
	s.uiMu.Lock()
	uiTarget := strings.ToLower(strings.TrimSpace(s.loadUI().StemsTarget))
	s.uiMu.Unlock()
	if uiTarget == "" || uiTarget == "official" || uiTarget == "local" {
		if uiTarget == "" {
			uiTarget = "local"
		}
		return LiveStemsRenderer{Target: uiTarget}
	}

	st := routedStems(s.savedLANStems(), s.relaySeen.Load())
	relay, password := s.relaySettings()

	makeExternal := func(target string, lan *stems.LANState, endpoint, secret, source string) LiveStemsRenderer {
		if lan == nil {
			return LiveStemsRenderer{Target: target}
		}
		return LiveStemsRenderer{
			Target: target,
			Client: stems.Client{Endpoint: endpoint, Secret: secret, Source: source},
			Offer: stems.Offer{
				Backend:          lan.Backend,
				AAC2:             lan.AAC2,
				Realtime:         lan.Realtime,
				RealtimeProtocol: lan.RealtimeProtocol,
			},
			Online:      lan.Online,
			HealthEpoch: healthEpochFromTime(lan.Checked),
		}
	}

	switch uiTarget {
	case "lan":
		if st != nil && !st.Relay {
			return makeExternal("lan", st, st.Endpoint, "", "stems-lan")
		}
		return LiveStemsRenderer{Target: "lan"}
	case "server":
		if relay != "" && st != nil && st.Relay &&
			strings.TrimRight(strings.TrimSpace(st.Endpoint), "/") == strings.TrimRight(strings.TrimSpace(relay), "/") {
			return makeExternal("server", st, relay, password, "deemix-config")
		}
		return LiveStemsRenderer{Target: "server"}
	case "auto":
		if st != nil && st.Online && st.Realtime && st.RealtimeProtocol == 1 && stems.IsNeural(st.Backend) {
			if st.Relay && relay != "" &&
				strings.TrimRight(strings.TrimSpace(st.Endpoint), "/") == strings.TrimRight(strings.TrimSpace(relay), "/") {
				return makeExternal("server", st, relay, password, "deemix-config")
			}
			if !st.Relay {
				return makeExternal("lan", st, st.Endpoint, "", "stems-lan")
			}
		}
		// Never fall back to local on-deck computation for real-time stems.
		return LiveStemsRenderer{Target: "local"}
	default:
		return LiveStemsRenderer{Target: uiTarget}
	}
}
