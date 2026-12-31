//go:build unix

package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

const liveStemsRoutePrefix = "/v1/enginex/stems/live"
const liveStemsJSONLimit = 8 << 10

// LiveStemsRenderer is the configured, trusted endpoint's latest health
// snapshot. Browser requests cannot change the target or renderer address.
type LiveStemsRenderer struct {
	Target string
	Client stems.Client
	Offer  stems.Offer
	Online bool
	// HealthEpoch advances on a fresh externally verified health result, not
	// when a cached snapshot is read. A busy renderer is not an offline one.
	HealthEpoch uint64
}

func (s LiveStemsRenderer) ready() bool {
	u, err := url.Parse(s.Client.Endpoint)
	return (s.Target == "lan" || s.Target == "server") && s.Online && s.Offer.Realtime &&
		s.Offer.RealtimeProtocol == 1 && stems.IsNeural(s.Offer.Backend) && err == nil &&
		u.User == nil && liveStemsPublicEndpoint(s.Client.Endpoint) != ""
}

func liveStemsPublicBackend(backend string) string {
	if backend == "" || backend == "hpss" || stems.IsNeural(backend) {
		return backend
	}
	return "unknown"
}

// A status reply should not echo credentials, relay tokens, or private path
// segments embedded in an endpoint. Only its origin is useful to the console.
func liveStemsPublicEndpoint(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}

type LiveStemsControllerOptions struct {
	Scheduler *stems.LiveScheduler
	// Authorize must be the console authenticator. These /v1 routes do not
	// automatically inherit Server's /api authentication check.
	Authorize func(http.ResponseWriter, *http.Request) (ok, locked bool)
	// Renderer reads the same trusted health and backend configuration used
	// by the scheduler. It should read a bounded-lifetime snapshot.
	Renderer func() LiveStemsRenderer
	// ResolveTrack maps the current, authorized deck media path to a trusted
	// local reader input. Never install an unrestricted identity resolver.
	ResolveTrack func(context.Context, int, string) (string, error)
	// StoreInstantStems persists only the instant_stems opt-in. InitialEnabled
	// must come from that setting; its zero value is always disabled.
	StoreInstantStems func(context.Context, bool) error
	InitialEnabled    bool
}

// LiveStemsController is the opt-in control plane, never called by an audio
// callback. Its lock orders config, event and teardown operations.
type LiveStemsController struct {
	opts           LiveStemsControllerOptions
	mu             sync.Mutex
	enabled        bool
	activeFlag     atomic.Bool
	clearEpoch     atomic.Uint64
	applied        LiveStemsRenderer
	appliedEnabled bool
	appliedValid   bool
	active         [4]string // request spelling: optional witness against a stale event
	pending        [4]*liveStemsPending
	automatic      [4]*liveFeedOwner // unique per telemetry load; nil for manual loads
}

type liveStemsPending struct{ cancel context.CancelFunc }

func NewLiveStemsController(opts LiveStemsControllerOptions) *LiveStemsController {
	return &LiveStemsController{opts: opts, enabled: opts.InitialEnabled}
}

// Active reports whether external-compute real-time stems is enabled and online.
func (c *LiveStemsController) Active() bool {
	return c != nil && c.activeFlag.Load()
}

// ActiveDeckMask returns a bitmask (bit d-1 for 1-based deck d) of decks with
// active external-compute live stems rings.
func (c *LiveStemsController) ActiveDeckMask() uint32 {
	if !c.Active() || c.opts.Scheduler == nil {
		return 0
	}
	return c.opts.Scheduler.ActiveDeckMask()
}

// ClearEpoch increments whenever active deck state is cleared, letting telemetry
// feeders detect off/on flaps even with no intervening poll tick.
func (c *LiveStemsController) ClearEpoch() uint64 {
	if c == nil {
		return 0
	}
	return c.clearEpoch.Load()
}

// RegisterLiveStemsRoutes registers the modular controller. The lead wires it
// into the server with authenticated media resolution and renderer discovery.
func (c *LiveStemsController) RegisterLiveStemsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+liveStemsRoutePrefix+"/status", c.authorized(c.status))
	mux.HandleFunc("POST "+liveStemsRoutePrefix+"/event", c.authorized(c.event))
	mux.HandleFunc("POST "+liveStemsRoutePrefix+"/config", c.authorized(c.config))
}

// RegisterAPIRoutes registers Web Console /api endpoints for live stems status and opt-in config.
func (c *LiveStemsController) RegisterAPIRoutes(mux *http.ServeMux, prefix string) {
	prefix = strings.TrimRight(prefix, "/")
	mux.HandleFunc("GET "+prefix+"/status", c.authorized(c.status))
	mux.HandleFunc("POST "+prefix+"/config", c.authorized(c.config))
}

// RunRendererWatch must run once under the deck service's lifecycle context.
// It disarms live playback after target/health changes even without HTTP
// events, and on service shutdown. Request handlers also check synchronously.
func (c *LiveStemsController) RunRendererWatch(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.syncRenderer(LiveStemsRenderer{})
	}()
	for ctx.Err() == nil {
		c.mu.Lock()
		if c.enabled || c.appliedEnabled {
			c.syncRenderer(c.renderer())
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (c *LiveStemsController) authorized(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if c.opts.Authorize == nil {
			liveStemsReply(w, http.StatusUnauthorized, liveStemsResult{Error: "console_auth_required"})
			return
		}
		ok, locked := c.opts.Authorize(w, r)
		if locked {
			liveStemsReply(w, http.StatusTooManyRequests, liveStemsResult{Error: "console_auth_locked"})
		} else if !ok {
			liveStemsReply(w, http.StatusUnauthorized, liveStemsResult{Error: "console_auth_required"})
		} else {
			next(w, r)
		}
	}
}

type liveStemsResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func liveStemsReply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func liveStemsRead(w http.ResponseWriter, r *http.Request, dest any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, liveStemsJSONLimit))
	d.DisallowUnknownFields()
	if d.Decode(dest) != nil || d.Decode(new(any)) != io.EOF {
		liveStemsReply(w, http.StatusBadRequest, liveStemsResult{Error: "invalid_request"})
		return false
	}
	return true
}

func (c *LiveStemsController) renderer() LiveStemsRenderer {
	if c.opts.Renderer == nil {
		return LiveStemsRenderer{}
	}
	renderer := c.opts.Renderer()
	renderer.Target = strings.ToLower(strings.TrimSpace(renderer.Target))
	return renderer
}

func (c *LiveStemsController) unload(deck int) {
	c.automatic[deck-1] = nil
	if p := c.pending[deck-1]; p != nil {
		p.cancel()
		c.pending[deck-1] = nil
	}
	if c.opts.Scheduler != nil {
		c.opts.Scheduler.OnTrackUnload(deck)
	}
	c.active[deck-1] = ""
}

func (c *LiveStemsController) clear() {
	c.clearEpoch.Add(1)
	c.automatic = [4]*liveFeedOwner{}
	for idx, path := range c.active {
		if path != "" || c.pending[idx] != nil {
			c.unload(idx + 1)
		}
	}
}

// syncRenderer applies the authoritative state before any scheduler operation.
// A change of renderer invalidates prior render coverage and media witnesses.
func (c *LiveStemsController) syncRenderer(s LiveStemsRenderer) bool {
	if c.opts.Scheduler == nil {
		c.activeFlag.Store(false)
		return false
	}
	ready := s.ready()
	enabled := ready && c.enabled
	old := c.applied
	old.HealthEpoch = s.HealthEpoch
	if old != s || !enabled {
		c.clear()
	}
	if !c.appliedValid || c.applied != s || c.appliedEnabled != enabled {
		c.applied, c.appliedEnabled, c.appliedValid = s, enabled, true
		offer := s.Offer
		if !ready {
			offer.Realtime = false
		}
		if err := c.opts.Scheduler.SetRenderer(enabled, s.Target, s.Client, offer); err != nil {
			c.clear()
			c.activeFlag.Store(false)
			return false
		}
	}
	if !ready {
		c.activeFlag.Store(false)
		return false
	}
	// A segment transport error disarms the scheduler. Don't erase that
	// evidence or re-arm it with the same possibly stale health snapshot.
	if !c.opts.Scheduler.Coverage(0).ExternalComputeOnline {
		c.clearEpoch.Add(1)
		for i, p := range c.pending {
			if p != nil {
				p.cancel()
				c.pending[i] = nil
			}
			c.active[i] = ""
			c.automatic[i] = nil
		}
		c.activeFlag.Store(false)
		return false
	}
	c.activeFlag.Store(enabled)
	return true
}

func (c *LiveStemsController) status(w http.ResponseWriter, _ *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.renderer()
	ready := c.syncRenderer(s)
	decks := make(map[int]stems.DeckLiveCoverage, 4)
	for d := 1; d <= 4; d++ {
		if c.opts.Scheduler == nil {
			decks[d] = stems.DeckLiveCoverage{ReadyRanges: []stems.FrameRange{}}
		} else {
			cov := c.opts.Scheduler.Coverage(d)
			cov.Endpoint = liveStemsPublicEndpoint(cov.Endpoint)
			cov.BackendName = liveStemsPublicBackend(cov.BackendName)
			if cov.ReadyRanges == nil {
				cov.ReadyRanges = []stems.FrameRange{}
			}
			if cov.LastError != "" {
				cov.LastError = "segment_unavailable"
			}
			decks[d] = cov
		}
	}
	liveStemsReply(w, http.StatusOK, struct {
		Enabled               bool                           `json:"enabled"`
		Target                string                         `json:"target"`
		ExternalComputeOnline bool                           `json:"externalComputeOnline"`
		Backend               string                         `json:"backend"`
		Endpoint              string                         `json:"endpoint"`
		Decks                 map[int]stems.DeckLiveCoverage `json:"decks"`
	}{c.enabled, s.Target, ready, liveStemsPublicBackend(s.Offer.Backend), liveStemsPublicEndpoint(s.Client.Endpoint), decks})
}

func liveStemsExternalRequired(w http.ResponseWriter) {
	liveStemsReply(w, http.StatusConflict, liveStemsResult{Error: "external_compute_required"})
}

func (c *LiveStemsController) config(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if !liveStemsRead(w, r, &req) {
		return
	}
	if req.Enabled == nil {
		liveStemsReply(w, http.StatusBadRequest, liveStemsResult{Error: "enabled_required"})
		return
	}
	switch err := c.SetEnabled(r.Context(), *req.Enabled); {
	case err == nil:
		liveStemsReply(w, http.StatusOK, liveStemsResult{OK: true})
	case errors.Is(err, errLiveStemsExternalRequired):
		liveStemsExternalRequired(w)
	default:
		liveStemsReply(w, http.StatusServiceUnavailable, liveStemsResult{Error: err.Error()})
	}
}

var (
	errLiveStemsExternalRequired = errors.New("external_compute_required")
	errLiveStemsNoResolver       = errors.New("media_resolver_unavailable")
	errLiveStemsNoSettings       = errors.New("settings_unavailable")
)

// SetEnabled switches Instant Stems for the console's route and for the deck's own
// Settings row. The error text is the route's error code.
func (c *LiveStemsController) SetEnabled(ctx context.Context, enable bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.renderer()
	ready := c.syncRenderer(s)
	if enable && !ready {
		return errLiveStemsExternalRequired
	}
	if enable && c.opts.ResolveTrack == nil {
		return errLiveStemsNoResolver
	}
	// Stop playback processing immediately when turning it off, even if
	// persisting the setting fails. Turning on requires a successful save.
	if !enable {
		c.enabled = false
		c.syncRenderer(s)
	}
	if c.opts.StoreInstantStems == nil || c.opts.StoreInstantStems(ctx, enable) != nil {
		return errLiveStemsNoSettings
	}
	c.enabled = enable
	if enable && !c.syncRenderer(s) {
		c.enabled = false
		c.syncRenderer(s)
		_ = c.opts.StoreInstantStems(ctx, false)
		return errLiveStemsExternalRequired
	}
	return nil
}

type liveStemsEvent struct {
	Deck        int    `json:"deck"`
	Type        string `json:"type"`
	TrackPath   string `json:"trackPath"`
	Frame       int64  `json:"frame"`
	TotalFrames int64  `json:"totalFrames"`
	SampleRate  int    `json:"sampleRate"`
}

func (c *LiveStemsController) event(w http.ResponseWriter, r *http.Request) {
	var e liveStemsEvent
	if !liveStemsRead(w, r, &e) {
		return
	}
	if e.Deck < 1 || e.Deck > 4 || e.Frame < 0 ||
		(e.Type != "load" && e.Type != "seek" && e.Type != "slide" && e.Type != "playhead" && e.Type != "unload") {
		liveStemsReply(w, http.StatusBadRequest, liveStemsResult{Error: "invalid_event"})
		return
	}
	if e.Type == "load" {
		c.load(w, r, e)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	path := strings.TrimSpace(e.TrackPath)
	ready := c.syncRenderer(c.renderer())
	old := c.active[e.Deck-1]
	if path != "" && old != "" && path != old {
		liveStemsReply(w, http.StatusConflict, liveStemsResult{Error: "stale_track"})
		return
	}
	if e.Type == "unload" {
		c.unload(e.Deck)
		liveStemsReply(w, http.StatusOK, liveStemsResult{OK: true})
		return
	}
	if !c.checkEventGate(w, ready) {
		return
	}
	if old == "" {
		liveStemsReply(w, http.StatusConflict, liveStemsResult{Error: "deck_not_loaded"})
		return
	}
	var err error
	switch e.Type {
	case "seek":
		err = c.opts.Scheduler.OnSeek(e.Deck, e.Frame)
	case "slide":
		err = c.opts.Scheduler.OnSeekOrSlide(e.Deck, e.Frame)
	case "playhead":
		c.opts.Scheduler.OnPlayheadAdvance(e.Deck, e.Frame)
	}
	c.replyEventResult(w, err)
}

func (c *LiveStemsController) load(w http.ResponseWriter, r *http.Request, e liveStemsEvent) {
	path, idx := strings.TrimSpace(e.TrackPath), e.Deck-1
	c.mu.Lock()
	if !c.checkEventGate(w, c.syncRenderer(c.renderer())) {
		c.mu.Unlock()
		return
	}
	// An old render must not survive a newer load, even when the new track
	// cannot be resolved. A generation check also guards against stale opens.
	c.unload(e.Deck)
	if c.opts.ResolveTrack == nil || path == "" || e.TotalFrames <= e.Frame || e.SampleRate < 8000 || e.SampleRate > 192000 {
		c.mu.Unlock()
		liveStemsReply(w, http.StatusUnprocessableEntity, liveStemsResult{Error: "invalid_track"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	p := &liveStemsPending{cancel: cancel}
	c.pending[idx] = p
	c.mu.Unlock()
	defer cancel()

	trusted, err := c.opts.ResolveTrack(ctx, e.Deck, path)
	c.mu.Lock()
	if c.pending[idx] != p || ctx.Err() != nil {
		if c.pending[idx] == p {
			c.pending[idx] = nil
		}
		c.mu.Unlock()
		liveStemsReply(w, http.StatusConflict, liveStemsResult{Error: "load_canceled"})
		return
	}
	if err != nil || trusted == "" {
		c.pending[idx] = nil
		c.mu.Unlock()
		liveStemsReply(w, http.StatusUnprocessableEntity, liveStemsResult{Error: "invalid_track"})
		return
	}
	if !c.checkEventGate(w, c.syncRenderer(c.renderer())) {
		if c.pending[idx] == p {
			c.pending[idx] = nil
		}
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	err = c.opts.Scheduler.OnTrackLoadContext(ctx, e.Deck, stems.TrackLoadSpec{
		TrackPath: trusted, StartFrame: e.Frame, TotalFrames: e.TotalFrames, SampleRate: e.SampleRate,
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[idx] != p {
		liveStemsReply(w, http.StatusConflict, liveStemsResult{Error: "load_canceled"})
		return
	}
	c.pending[idx] = nil
	if err == nil {
		c.active[idx] = path
	}
	c.replyEventResult(w, err)
}

func (c *LiveStemsController) checkEventGate(w http.ResponseWriter, ready bool) bool {
	if !ready {
		liveStemsExternalRequired(w)
		return false
	}
	if !c.enabled {
		liveStemsReply(w, http.StatusConflict, liveStemsResult{Error: "instant_stems_disabled"})
		return false
	}
	return true
}

func (c *LiveStemsController) replyEventResult(w http.ResponseWriter, err error) {
	if errors.Is(err, stems.ErrExternalComputeRequired) {
		c.clear()
		liveStemsExternalRequired(w)
	} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		liveStemsReply(w, http.StatusConflict, liveStemsResult{Error: "load_canceled"})
	} else if err != nil {
		liveStemsReply(w, http.StatusUnprocessableEntity, liveStemsResult{Error: "live_stems_request_failed"})
	} else {
		liveStemsReply(w, http.StatusOK, liveStemsResult{OK: true})
	}
}

// FeedLoad feeds an internal deck load telemetry transition through the same
// external-compute-only and path-resolution gates. Passing TotalFrames=0 and
// SampleRate=0 lets OpenSliceReader establish authoritative track geometry.
func (c *LiveStemsController) FeedLoad(ctx context.Context, deck int, rawPath string, frame int64) error {
	return c.feedLoad(ctx, deck, rawPath, frame, nil)
}

func (c *LiveStemsController) feedLoad(ctx context.Context, deck int, rawPath string, frame int64, auto *liveFeedOwner) error {
	if deck < 1 || deck > 4 {
		return errors.New("invalid live deck")
	}
	if frame < 0 {
		frame = 0
	}
	path := strings.TrimSpace(rawPath)
	idx := deck - 1
	c.mu.Lock()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return err
	}
	if !c.syncRenderer(c.renderer()) {
		c.mu.Unlock()
		return stems.ErrExternalComputeRequired
	}
	if !c.enabled {
		c.mu.Unlock()
		return errors.New("instant_stems_disabled")
	}
	// A manual load can claim the deck after telemetry queues a local
	// or streamed file. Never replace that pending or active user load.
	if auto != nil && (auto.epoch != c.ClearEpoch() || c.pending[idx] != nil || c.active[idx] != "" ||
		auto.claimed && c.automatic[idx] != auto) {
		c.mu.Unlock()
		return context.Canceled
	}
	c.unload(deck)
	c.automatic[idx] = auto
	if auto != nil {
		auto.claimed = true
	}
	if c.opts.ResolveTrack == nil || path == "" {
		c.mu.Unlock()
		return errors.New("invalid_track")
	}
	loadCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	p := &liveStemsPending{cancel: cancel}
	c.pending[idx] = p
	c.mu.Unlock()
	defer cancel()

	trusted, err := c.opts.ResolveTrack(loadCtx, deck, path)
	c.mu.Lock()
	if c.pending[idx] != p || loadCtx.Err() != nil {
		if c.pending[idx] == p {
			c.pending[idx] = nil
		}
		c.mu.Unlock()
		return context.Canceled
	}
	if err != nil || trusted == "" {
		c.pending[idx] = nil
		c.mu.Unlock()
		return errors.New("invalid_track")
	}
	if !c.syncRenderer(c.renderer()) {
		if c.pending[idx] == p {
			c.pending[idx] = nil
		}
		c.mu.Unlock()
		return stems.ErrExternalComputeRequired
	}
	if !c.enabled {
		if c.pending[idx] == p {
			c.pending[idx] = nil
		}
		c.mu.Unlock()
		return errors.New("instant_stems_disabled")
	}
	c.mu.Unlock()

	err = c.opts.Scheduler.OnTrackLoadContext(loadCtx, deck, stems.TrackLoadSpec{
		TrackPath: trusted, StartFrame: frame, TotalFrames: 0, SampleRate: 0,
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[idx] != p {
		return context.Canceled
	}
	c.pending[idx] = nil
	if errors.Is(err, stems.ErrExternalComputeRequired) {
		c.clear()
		c.activeFlag.Store(false)
		return err
	}
	if err == nil {
		c.active[idx] = path
	}
	return err
}

// FeedSlide dispatches a seek or platter scrub telemetry event when active.
func (c *LiveStemsController) FeedSlide(deck int, rawPath string, frame int64) error {
	if deck < 1 || deck > 4 || frame < 0 {
		return errors.New("invalid_event")
	}
	path := strings.TrimSpace(rawPath)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.syncRenderer(c.renderer()) {
		return stems.ErrExternalComputeRequired
	}
	if !c.enabled {
		return errors.New("instant_stems_disabled")
	}
	old := c.active[deck-1]
	if old == "" {
		return errors.New("deck_not_loaded")
	}
	if path != "" && path != old {
		return errors.New("stale_track")
	}
	err := c.opts.Scheduler.OnSeekOrSlide(deck, frame)
	if errors.Is(err, stems.ErrExternalComputeRequired) {
		c.clear()
		c.activeFlag.Store(false)
	}
	return err
}

// FeedPlayhead advances lookahead scheduling for a playing deck when active.
func (c *LiveStemsController) FeedPlayhead(deck int, rawPath string, frame int64) bool {
	if deck < 1 || deck > 4 || frame < 0 {
		return false
	}
	path := strings.TrimSpace(rawPath)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.syncRenderer(c.renderer()) || !c.enabled {
		return false
	}
	old := c.active[deck-1]
	if old == "" || (path != "" && path != old) {
		return false
	}
	c.opts.Scheduler.OnPlayheadAdvance(deck, frame)
	return true
}

// FeedLoop tells of the loop that is set on a deck, or that there is none any more (LiveScheduler.OnLoop).
func (c *LiveStemsController) FeedLoop(deck int, rawPath string, loop stems.FrameRange) bool {
	if deck < 1 || deck > 4 {
		return false
	}
	path := strings.TrimSpace(rawPath)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.syncRenderer(c.renderer()) || !c.enabled {
		return false
	}
	old := c.active[deck-1]
	if old == "" || (path != "" && path != old) {
		return false
	}
	return c.opts.Scheduler.OnLoop(deck, loop)
}

// FeedUnload clears live segment state when a deck unloads or is loading.
func (c *LiveStemsController) FeedUnload(deck int) {
	if deck < 1 || deck > 4 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unload(deck)
}
