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

// Path equality is not ownership: a manual load may reopen the same file.
// Give each telemetry load its own token, even within one renderer epoch.
type liveFeedOwner struct {
	epoch   uint64
	claimed bool // controller.mu: subsequent attempts must still own the deck
}

type liveDeckFeed struct {
	path       string
	net        string // original local deck witness; never an audio path supplied by the radar API
	lastFrame  int64
	loop       stems.FrameRange
	rate       int
	owner      *liveFeedOwner
	loadCancel context.CancelFunc
	stream     *streamStemsLoad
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
	s.streamStems.notify = make(chan struct{}, 1)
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
		VocalRadar:      imagePrefix(deviceCompatible()) == "PRIME4PLUS",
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

func liveDeckStreamURI(d deckState) string {
	const prefix = "streaming://"
	// /clock may supply an explicit streamUri alongside a local net
	// path. A non-streaming candidate must not mask the original source.
	for _, candidate := range []string{d.StreamURI, d.streamURI, d.rawNet, d.Net} {
		uri := strings.TrimSpace(candidate)
		if len(uri) >= len(prefix) && strings.EqualFold(uri[:len(prefix)], prefix) {
			return uri
		}
	}
	return ""
}

func (s *Server) resolveDeckAudioPath(d deckState) string {
	if liveDeckStreamURI(d) != "" {
		return "" // only the async gateway worker may resolve this
	}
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
	return strings.TrimSpace(d.Path)
}

func (s *Server) resetLiveFeedsLocked(svc *liveStemsService) {
	for i := range svc.feeds {
		s.dropLiveFeedLocked(i)
	}
}

// The caller holds svc.mu. Cancel the old telemetry job, but only unload
// its ring if a newer manual load has not already taken possession.
func (s *Server) dropLiveFeedLocked(i int) {
	svc := s.liveStems
	f := &svc.feeds[i]
	if f.stream != nil {
		s.streamStems.watching[i].Store(nil)
	}
	if f.loadCancel != nil {
		f.loadCancel()
	}
	owner := f.owner
	*f = liveDeckFeed{}
	if c := svc.ctrl; c != nil && owner != nil {
		c.mu.Lock()
		if c.automatic[i] == owner {
			c.unload(i + 1)
		}
		c.mu.Unlock()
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
		uri  string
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
			// Path on a streaming deck may be a partial download or a
			// display-only guess. Only the gateway can name its final file.
			resolved[idx].uri = liveDeckStreamURI(d)
			if resolved[idx].uri == "" {
				resolved[idx].path = s.resolveDeckAudioPath(d)
			}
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
		uri := resolved[idx].uri
		id, streaming := gatewayTrackID(uri)
		streaming = streaming && s.streamStems.enabled
		if prev.owner != nil {
			same := !streaming && path != "" && prev.stream == nil && prev.path == path
			if streaming {
				same = prev.stream != nil && prev.stream.uri == uri
			}
			if !same || prev.owner.epoch != clearEpoch {
				s.dropLiveFeedLocked(idx)
			}
		}
		if !streaming && path == "" {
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
		if streaming {
			s.feedStreamLocked(idx, d, uri, id, clearEpoch, rate, frame)
			continue
		}
		if prev.owner == nil {
			loadCtx, loadCancel := context.WithCancel(svc.ctx)
			owner := &liveFeedOwner{epoch: clearEpoch}
			*prev = liveDeckFeed{path: path, net: cmp.Or(d.rawNet, d.Net), lastFrame: frame, rate: rate, owner: owner, loadCancel: loadCancel}
			ctrl := svc.ctrl
			svc.wg.Add(1)
			go func() {
				defer svc.wg.Done()
				defer loadCancel()
				_ = ctrl.feedLoad(loadCtx, deck, path, frame, owner)
			}()
			continue
		}
		prev.rate = rate
		prev.net = cmp.Or(d.rawNet, d.Net)
		svc.ctrl.advanceLiveFeed(idx, prev, d, frame)
	}
}

// Check a streamed ring at most once per second of incoming telemetry,
// including on a stationary cue. A local slice error detaches just the ring;
// an attached ring that is still warming is not a failure.
func (c *LiveStemsController) checkStreamRing(i int, f *liveDeckFeed, now time.Time) bool {
	if !c.mu.TryLock() {
		return false
	}
	defer c.mu.Unlock()
	a := f.stream
	if c.automatic[i] != f.owner || c.active[i] != f.path || !c.Active() || c.ClearEpoch() != a.epoch {
		a.stopped = true
		return false
	}
	if c.ActiveDeckMask()&(1<<i) != 0 {
		a.checkAt = now.Add(time.Second)
		a.delay = 0
		return true
	}
	// Retain the ownership token, not the stale path. An explicit unload
	// during backoff revokes that token and must win over the retry.
	c.active[i] = ""
	f.path, f.lastFrame, f.loop = "", 0, stems.FrameRange{}
	a.backoff(now, false)
	return false
}

// Apply positions only to the matching feed, never to a manual load of
// the same file. Stream telemetry yields to busy control operations; the
// renderer watcher invalidates its owner when the configuration changes.
func (c *LiveStemsController) advanceLiveFeed(i int, f *liveDeckFeed, d deckState, frame int64) {
	loop := liveFeedLoop(d, f.rate)
	if !d.Scratch && frame == f.lastFrame && loop == f.loop {
		return
	}
	if f.stream == nil {
		c.mu.Lock()
	} else if !c.mu.TryLock() {
		return
	}
	defer c.mu.Unlock()
	if c.automatic[i] != f.owner || c.active[i] != f.path || !c.Active() {
		return
	}
	if f.stream == nil && (!c.syncRenderer(c.renderer()) || c.automatic[i] != f.owner) {
		return
	}
	sched := c.opts.Scheduler
	if loop != f.loop && sched.OnLoop(i+1, loop) {
		f.loop = loop
	}
	if d.Scratch || frame < f.lastFrame || frame-f.lastFrame > int64(f.rate)*2 {
		if sched.OnSeekOrSlide(i+1, frame) != nil {
			return
		}
	} else if frame != f.lastFrame {
		sched.OnPlayheadAdvance(i+1, frame)
	}
	f.lastFrame = frame
}

// An IN at the first frame has the same coordinates as no loop.
func liveFeedLoop(d deckState, rate int) stems.FrameRange {
	if !d.Loop && d.LoopStatus != nil && *d.LoopStatus == 1 && d.LoopIn == 0 {
		return stems.FrameRange{EndFrame: -1}
	}
	return liveStemsLoop(d, rate)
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
