//go:build unix

package webui

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

type liveControlPCM struct{}

func (liveControlPCM) ReadSlice(ctx context.Context, _ int64, frames int64) ([]int16, int, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	return make([]int16, frames), 8000, 1, nil
}

type liveControlRequest struct {
	generation uint64
	start      int64
	frames     int64
	canceled   <-chan struct{}
}

type liveControlFixture struct {
	mux        *http.ServeMux
	controller *LiveStemsController
	scheduler  *stems.LiveScheduler
	requests   chan liveControlRequest
	renderer   LiveStemsRenderer
	mu         sync.Mutex
	resolves   atomic.Int32
	stores     atomic.Int32
	refuse     atomic.Bool
}

func newLiveControlFixture(t *testing.T, hold bool) *liveControlFixture {
	t.Helper()
	f := &liveControlFixture{requests: make(chan liveControlRequest, 128)}
	first := &atomic.Bool{}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/stems/segment" || r.Header.Get("Authorization") != "Bearer fixture-renderer" {
			t.Errorf("wrong relay request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if err != nil || len(body) < 56 || string(body[:4]) != "EXLS" {
			http.Error(w, "bad EXLS", http.StatusBadRequest)
			return
		}
		gen := binary.LittleEndian.Uint64(body[8:])
		start := binary.LittleEndian.Uint64(body[16:])
		frames := binary.LittleEndian.Uint32(body[48:])
		rate := binary.LittleEndian.Uint32(body[32:])
		channels := binary.LittleEndian.Uint16(body[36:])
		select {
		case f.requests <- liveControlRequest{gen, int64(start), int64(frames), r.Context().Done()}:
		case <-r.Context().Done():
			return
		}
		if hold && first.CompareAndSwap(false, true) {
			<-r.Context().Done()
			return
		}
		if f.refuse.Load() {
			http.Error(w, "external renderer unavailable", http.StatusServiceUnavailable)
			return
		}
		if frames == 0 || channels != 1 || rate != 8000 {
			http.Error(w, "bad test geometry", http.StatusBadRequest)
			return
		}
		pcmBytes := frames * 3 * uint32(channels) * 2
		response := make([]byte, 40+pcmBytes)
		copy(response, "EXLR")
		binary.LittleEndian.PutUint16(response[4:], 1)
		binary.LittleEndian.PutUint64(response[8:], gen)
		binary.LittleEndian.PutUint64(response[16:], start)
		binary.LittleEndian.PutUint32(response[24:], frames)
		binary.LittleEndian.PutUint32(response[28:], rate)
		binary.LittleEndian.PutUint16(response[32:], channels)
		response[34] = 3
		binary.LittleEndian.PutUint32(response[36:], pcmBytes)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(response)
	}))
	t.Cleanup(remote.Close)
	f.renderer = LiveStemsRenderer{Target: "lan", Online: true,
		Client: stems.Client{Endpoint: remote.URL, Secret: "fixture-renderer"},
		Offer:  stems.Offer{Backend: stems.Neural, Realtime: true, RealtimeProtocol: 1}}
	f.scheduler = stems.NewLiveScheduler(stems.LiveSchedulerOptions{
		SHMDir: t.TempDir(), SegmentSeconds: 1, PadSeconds: 1, NumSlots: 4,
		DebounceWindow: 80 * time.Millisecond, HTTPClient: remote.Client(),
		OpenSliceReader: func(_ context.Context, path string) (stems.AudioSliceReader, int64, int, int, error) {
			if path != "/fixture/authorized.wav" {
				return nil, 0, 0, 0, errors.New("unapproved track source")
			}
			return liveControlPCM{}, 3000000, 8000, 1, nil
		},
	})
	t.Cleanup(func() { _ = f.scheduler.Close() })
	f.controller = NewLiveStemsController(LiveStemsControllerOptions{
		Scheduler: f.scheduler,
		Authorize: func(_ http.ResponseWriter, r *http.Request) (bool, bool) {
			return r.Header.Get("Authorization") == "Bearer fixture-console", false
		},
		Renderer: func() LiveStemsRenderer {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.renderer
		},
		ResolveTrack: func(_ context.Context, deck int, path string) (string, error) {
			f.resolves.Add(1)
			if deck != 1 || path != "/deck/authorized.wav" {
				return "", errors.New("unapproved track")
			}
			return "/fixture/authorized.wav", nil
		},
		StoreInstantStems: func(context.Context, bool) error { f.stores.Add(1); return nil },
	})
	f.mux = http.NewServeMux()
	f.controller.RegisterLiveStemsRoutes(f.mux)
	return f
}

func (f *liveControlFixture) call(t *testing.T, method, path, body, token string, code int, expect string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, liveStemsRoutePrefix+path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != code || (expect != "" && !strings.Contains(w.Body.String(), expect)) {
		t.Fatalf("%s %s: got %d %s; want %d %s", method, path, w.Code, w.Body.String(), code, expect)
	}
	return w
}

func (f *liveControlFixture) setRenderer(change func(*LiveStemsRenderer)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(&f.renderer)
}

const liveControlLoad = `{"deck":1,"type":"load","trackPath":"/deck/authorized.wav","frame":0,"totalFrames":3000000,"sampleRate":8000}`

func TestLiveStemsAuthOptInAndExternalGate(t *testing.T) {
	f := newLiveControlFixture(t, false)
	f.call(t, "GET", "/status", "", "", 401, "console_auth_required")
	f.call(t, "POST", "/event", liveControlLoad, "fixture-console", 409, "instant_stems_disabled")
	f.call(t, "POST", "/config", `{}`, "fixture-console", 400, "enabled_required")
	f.call(t, "POST", "/config", `{"enabled":true,"endpoint":"http://untrusted"}`, "fixture-console", 400, "invalid_request")
	online := f.renderer
	for _, tc := range []struct {
		name string
		edit func(*LiveStemsRenderer)
	}{
		{"local", func(s *LiveStemsRenderer) { s.Target = "local" }},
		{"offline", func(s *LiveStemsRenderer) { s.Online = false }},
		{"hpss", func(s *LiveStemsRenderer) { s.Offer.Backend = "hpss" }},
		{"incapable", func(s *LiveStemsRenderer) { s.Offer.Realtime = false }},
		{"unknown_protocol", func(s *LiveStemsRenderer) { s.Offer.RealtimeProtocol = 9 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.setRenderer(func(s *LiveStemsRenderer) { *s = online; tc.edit(s) })
			f.call(t, "POST", "/config", `{"enabled":true}`, "fixture-console", 409, "external_compute_required")
		})
	}
	f.setRenderer(func(s *LiveStemsRenderer) { *s = online })
	f.call(t, "POST", "/config", `{"enabled":true}`, "fixture-console", 200, `"ok":true`)
	f.setRenderer(func(s *LiveStemsRenderer) { s.Offer.Backend = "hpss" })
	f.call(t, "POST", "/event", liveControlLoad, "fixture-console", 409, "external_compute_required")
	w := f.call(t, "GET", "/status", "", "fixture-console", 200, `"externalComputeOnline":false`)
	var status struct {
		Enabled bool
		Decks   map[int]json.RawMessage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || !status.Enabled || len(status.Decks) != 4 || strings.Contains(w.Body.String(), "fixture-renderer") {
		t.Fatalf("unexpected status response: %s (%v)", w.Body, err)
	}
	if f.stores.Load() != 1 || f.resolves.Load() != 0 {
		t.Fatal("refused requests saved settings or resolved media")
	}
	select {
	case req := <-f.requests:
		t.Fatalf("refused request dispatched segment: %+v", req)
	default:
	}
}

func waitLiveControlRequest(t *testing.T, f *liveControlFixture) liveControlRequest {
	t.Helper()
	select {
	case rq := <-f.requests:
		return rq
	case <-time.After(4 * time.Second):
		t.Fatal("no segment reached the external renderer")
		return liveControlRequest{}
	}
}

func TestLiveStemsSlideKeepsOnlyFinalPositionAndUnload(t *testing.T) {
	f := newLiveControlFixture(t, true)
	f.call(t, "POST", "/config", `{"enabled":true}`, "fixture-console", 200, "")
	f.call(t, "POST", "/event", liveControlLoad, "fixture-console", 200, "")
	first := waitLiveControlRequest(t, f)
	f.call(t, "POST", "/event", `{"deck":1,"type":"slide","trackPath":"/old.wav","frame":100}`, "fixture-console", 409, "stale_track")
	for _, body := range []string{
		`{"deck":1,"type":"slide","frame":100000}`,
		`{"deck":1,"type":"slide","frame":500000}`,
		`{"deck":1,"type":"slide","frame":1000000}`,
		`{"deck":1,"type":"slide","frame":2000000}`,
	} {
		f.call(t, "POST", "/event", body, "fixture-console", 200, "")
	}
	next := waitLiveControlRequest(t, f)
	if next.generation <= first.generation || next.start > 2000000 || next.start+next.frames <= 2000000 {
		t.Fatalf("next segment does not cover the final slide: previous %+v, next %+v", first, next)
	}
	select {
	case <-first.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("stale request was not canceled")
	}
	f.call(t, "POST", "/event", `{"deck":1,"type":"unload"}`, "fixture-console", 200, "")
	if cov := f.scheduler.Coverage(1); cov.Active || len(cov.ReadyRanges) != 0 {
		t.Fatalf("unload left stale coverage: %+v", cov)
	}
}

func TestLiveStemsWatchDisarmsIdleDeck(t *testing.T) {
	f := newLiveControlFixture(t, true)
	f.call(t, "POST", "/config", `{"enabled":true}`, "fixture-console", 200, "")
	f.call(t, "POST", "/event", liveControlLoad, "fixture-console", 200, "")
	first := waitLiveControlRequest(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.controller.RunRendererWatch(ctx, 5*time.Millisecond) }()
	t.Cleanup(func() { cancel(); <-done })
	f.setRenderer(func(s *LiveStemsRenderer) { s.Online = false })
	select {
	case <-first.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("lost renderer did not cancel active request without an HTTP event")
	}
	if cov := f.scheduler.Coverage(1); cov.Active || len(cov.ReadyRanges) != 0 {
		t.Fatalf("lost renderer left stale coverage: %+v", cov)
	}
}

func TestLiveStemsDisableCancelsBlockedTrackResolution(t *testing.T) {
	f := newLiveControlFixture(t, false)
	started := make(chan struct{})
	f.controller.opts.ResolveTrack = func(ctx context.Context, _ int, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}
	f.call(t, "POST", "/config", `{"enabled":true}`, "fixture-console", 200, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	load := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest("POST", liveStemsRoutePrefix+"/event", strings.NewReader(liveControlLoad)).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer fixture-console")
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, req)
		load <- w
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("load did not reach the resolver")
	}
	off := make(chan int, 1)
	go func() {
		req := httptest.NewRequest("POST", liveStemsRoutePrefix+"/config", strings.NewReader(`{"enabled":false}`))
		req.Header.Set("Authorization", "Bearer fixture-console")
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, req)
		off <- w.Code
	}()
	select {
	case code := <-off:
		if code != 200 {
			t.Errorf("disable status = %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Error("disable waited for media I/O")
		cancel()
	}
	select {
	case w := <-load:
		if w.Code != 409 || !strings.Contains(w.Body.String(), "load_canceled") {
			t.Errorf("stale load = %d %s", w.Code, w.Body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("disable did not cancel opening track")
	}
	select {
	case rq := <-f.requests:
		t.Fatalf("disabled load reached the renderer: %+v", rq)
	default:
	}
}

func TestLiveStemsFailedTransportRequiresFreshHealth(t *testing.T) {
	f := newLiveControlFixture(t, false)
	f.refuse.Store(true)
	f.call(t, "POST", "/config", `{"enabled":true}`, "fixture-console", 200, "")
	f.call(t, "POST", "/event", liveControlLoad, "fixture-console", 200, "")
	waitLiveControlRequest(t, f)
	deadline := time.Now().Add(2 * time.Second)
	for f.scheduler.Coverage(0).ExternalComputeOnline && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if f.scheduler.Coverage(0).ExternalComputeOnline {
		t.Fatal("failed remote transport did not disarm the scheduler")
	}
	f.call(t, "GET", "/status", "", "fixture-console", 200, `"externalComputeOnline":false`)
	f.call(t, "POST", "/event", liveControlLoad, "fixture-console", 409, "external_compute_required")
	select {
	case rq := <-f.requests:
		t.Fatalf("stale health sent another request: %+v", rq)
	default:
	}

	f.refuse.Store(false)
	f.setRenderer(func(s *LiveStemsRenderer) { s.HealthEpoch++ })
	f.call(t, "GET", "/status", "", "fixture-console", 200, `"externalComputeOnline":true`)
	f.call(t, "POST", "/event", liveControlLoad, "fixture-console", 200, "")
	waitLiveControlRequest(t, f)
}
