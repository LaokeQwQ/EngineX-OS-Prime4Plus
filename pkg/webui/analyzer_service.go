package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// The single-track analyzer service for the Engine hook (first-load takeover). The contract is
// docs/design/analyzer-choice/INTERFACE.md, which the hook lane (lane/analyzer-choice) carries: a
// mode-0600 Unix HTTP socket, one JSON request, one EXPF reply (or a short JSON error), one request
// per connection, never an Engine database write. Clients that opt into v1.1 with
// X-EngineX-Analyzer: 1.1 receive chunked records containing progressive native overview blocks
// followed by the same EXPF v1 body.
const (
	// AnalyzerTrackRoute is the only route on the analyzer socket.
	AnalyzerTrackRoute = "/v1/enginex/analyzer/track"
	// DefaultAnalyzerSock is the hook's local socket.
	DefaultAnalyzerSock = "/run/enginex/analyzer.sock"

	analyzerSockEnv      = "ENGINEX_ANALYZER_SOCK"
	analyzerMaxRequest   = 8 << 10
	analyzerMaxErrorBody = 1 << 10
	analyzerStreamHeader = "X-EngineX-Analyzer"
	analyzerStreamValue  = "1.1"
)

// Variables only so tests can shrink them to force a 408; production never changes them.
var (
	analyzerMinTimeout = 20 * time.Second // floor of the derived deadline
	analyzerMaxTimeout time.Duration      // optional test cap; production leaves the duration uncapped
	// analyzerLoadSlotWait is how long a deck load waits for a busy analysis slot before it answers 503, so that the
	// deck analyzes the track itself at once. It never waits out its whole deadline.
	analyzerLoadSlotWait = time.Second
	// analyzeTrackProgress is the v1.1 analysis; a variable only so a test can make it fail after the first record.
	analyzeTrackProgress = (*Jobs).AnalyzeTrackNativeProgress
)

// analyzerWriteGrace is how long past the analysis deadline the reply may still take to write. A client that
// stops reading cannot hold the one analysis slot longer than that: every write on its connection fails then.
const analyzerWriteGrace = time.Second

// analyzerDeadline is the analysis deadline. A nonzero timeout_ms is the caller's value. Zero derives
// it from the track length as max(20 s, duration*0.10 + 20 s). The watchdog around the decoder helper
// handles stalled native decoders, so long tracks are allowed to finish instead of falling back after
// an artificial global ceiling. analyzerMaxTimeout remains a test-only override.
func analyzerDeadline(durationSec float64, timeoutMS int) time.Duration {
	if timeoutMS > 0 {
		d := time.Duration(timeoutMS) * time.Millisecond
		if analyzerMaxTimeout > 0 {
			d = min(d, analyzerMaxTimeout)
		}
		return d
	}
	if math.IsNaN(durationSec) || durationSec < 0 {
		durationSec = 0
	}
	d := time.Duration(durationSec*0.10*float64(time.Second)) + analyzerMinTimeout
	if analyzerMaxTimeout > 0 {
		d = min(d, analyzerMaxTimeout)
	}
	return max(analyzerMinTimeout, d)
}

// estimateAnalyzerDuration is a cheap, header-only length estimate (seconds) used only to size the
// deadline: exact for PCM WAV, otherwise from the file size at a low typical bitrate, so it errs
// toward a longer deadline. The bitrates are the low end of what DJs play: 128 kbit/s lossy (192
// kbit/s made a 128 kbit/s mix look a third shorter, and cut its deadline by that much) and 320
// kbit/s FLAC/ALAC. Uncompressed PCM is never below about 640 kbit/s.
func estimateAnalyzerDuration(path string, size int64) float64 {
	if strings.EqualFold(filepath.Ext(path), ".wav") {
		if d := wavDuration(path); d > 0 {
			return d
		}
	}
	rate := 16000.0 // lossy: 128 kbit/s
	switch strings.ToLower(filepath.Ext(path)) {
	case ".flac", ".alac":
		rate = 40000 // lossless compressed: 320 kbit/s
	case ".wav", ".aif", ".aiff", ".aifc":
		rate = 80000 // uncompressed: about 640 kbit/s
	}
	return float64(size) / rate
}

func wavDuration(path string) float64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil || string(hdr[:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return 0
	}
	var byteRate float64
	for i := 0; i < 64; i++ {
		var ck [8]byte
		if _, err := io.ReadFull(f, ck[:]); err != nil {
			return 0
		}
		n := int64(binary.LittleEndian.Uint32(ck[4:]))
		switch string(ck[:4]) {
		case "fmt ":
			var b [16]byte
			if n < 16 {
				return 0
			}
			if _, err := io.ReadFull(f, b[:]); err != nil {
				return 0
			}
			byteRate = float64(binary.LittleEndian.Uint32(b[8:12]))
			n -= 16
		case "data":
			if byteRate <= 0 {
				return 0
			}
			if st, err := f.Stat(); err == nil && n > st.Size() {
				n = st.Size() // streamed or damaged header
			}
			return float64(n) / byteRate
		}
		if _, err := f.Seek(n+n&1, io.SeekCurrent); err != nil {
			return 0
		}
	}
	return 0
}

type analyzerTrackRequest struct {
	Library    string `json:"library"`
	TrackID    int64  `json:"track_id"`
	Path       string `json:"path"`
	SampleRate int    `json:"sample_rate"`
	Format     string `json:"format"`
	Source     string `json:"source"`
	TimeoutMS  int    `json:"timeout_ms"`
}

const analyzerWarmCacheMax = 8

type analyzerCacheKey struct {
	path    string
	size    int64
	modNano int64
	useBGX  bool
}

type analyzerCacheEntry struct {
	key analyzerCacheKey
	out *NativeTrackAnalysis
}

// peerAnalyzerClient relays linked-player analyzer requests with a short dial
// timeout so an unreachable peer falls back quickly instead of waiting 30 s.
var peerAnalyzerClient = &http.Client{
	CheckRedirect: noRedirect,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 0,
	},
}

type analyzerService struct {
	mu            sync.Mutex
	srv           *http.Server
	ln            net.Listener
	sock          string
	wg            sync.WaitGroup
	sem           chan struct{} // one foreground analysis at a time
	interactiveG  *resourceguard.Guard
	deckStateMu   sync.Mutex
	deckStates    [4]deckLoadEntry
	deckStateFile string
	cacheMu       sync.Mutex
	cache         []analyzerCacheEntry
}

func (svc *analyzerService) lookupCache(key analyzerCacheKey) *NativeTrackAnalysis {
	if svc == nil || key.path == "" {
		return nil
	}
	svc.cacheMu.Lock()
	defer svc.cacheMu.Unlock()
	for i := len(svc.cache) - 1; i >= 0; i-- {
		if svc.cache[i].key == key {
			entry := svc.cache[i]
			if i != len(svc.cache)-1 {
				copy(svc.cache[i:], svc.cache[i+1:])
				svc.cache[len(svc.cache)-1] = entry
			}
			return entry.out
		}
	}
	return nil
}

func (svc *analyzerService) storeCache(key analyzerCacheKey, out *NativeTrackAnalysis) {
	if svc == nil || key.path == "" || out == nil {
		return
	}
	svc.cacheMu.Lock()
	defer svc.cacheMu.Unlock()
	for i := range svc.cache {
		if svc.cache[i].key == key {
			svc.cache[i].out = out
			return
		}
	}
	if len(svc.cache) >= analyzerWarmCacheMax {
		copy(svc.cache, svc.cache[1:])
		svc.cache = svc.cache[:analyzerWarmCacheMax-1]
	}
	svc.cache = append(svc.cache, analyzerCacheEntry{key: key, out: out})
}

func newAnalyzerService(srv *http.Server, ln net.Listener, sock string, backgroundGuard *resourceguard.Guard) *analyzerService {
	// Both sources admitted by serveAnalyzerTrack are interactive.
	// Imports and library jobs keep the separate pipeline guard.
	interactiveCfg := resourceguard.InteractiveAnalysisConfig()
	if backgroundGuard != nil && backgroundGuard.Config().Disabled {
		interactiveCfg.Disabled = true
	}
	return &analyzerService{
		srv: srv, ln: ln, sock: sock, sem: make(chan struct{}, 1),
		interactiveG: resourceguard.New(interactiveCfg),
	}
}

func (s *Server) resolveAnalyzerSockPath() string {
	if p := strings.TrimSpace(s.cfg.AnalyzerSock); p != "" {
		if p == "-" || strings.EqualFold(p, "off") {
			return ""
		}
		return p
	}
	if p := strings.TrimSpace(os.Getenv(analyzerSockEnv)); p != "" {
		if p == "-" || strings.EqualFold(p, "off") {
			return ""
		}
		return p
	}
	if testing.Testing() {
		return ""
	}
	return DefaultAnalyzerSock
}

func (s *Server) startAnalyzerService() {
	sock := s.resolveAnalyzerSockPath()
	if sock == "" || s.jobs == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		log.Printf("stream-sync: analyzer mkdir %s: %v", filepath.Dir(sock), err)
		return
	}
	if st, err := os.Lstat(sock); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			log.Printf("stream-sync: analyzer refusing non-socket path %s", sock)
			return
		}
		_ = os.Remove(sock)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		log.Printf("stream-sync: analyzer listen %s: %v", sock, err)
		return
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		log.Printf("stream-sync: analyzer chmod %s: %v; refusing insecure socket", sock, err)
		_ = ln.Close()
		_ = os.Remove(sock)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+AnalyzerTrackRoute, s.serveAnalyzerTrack)
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: time.Second,
		ReadTimeout:       time.Second,
		WriteTimeout:      0, // the request context carries the duration-scaled deadline
		IdleTimeout:       time.Second,
	}
	srv.SetKeepAlivesEnabled(false) // one response per connection
	svc := newAnalyzerService(srv, ln, sock, s.jobs.p.Guard)
	svc.removeDeckStateFile()
	s.analyzerMu.Lock()
	s.analyzer = svc
	s.analyzerMu.Unlock()
	if !testing.Testing() {
		go func() { _, _ = beatgrid.DefaultModel() }()
	}
	svc.wg.Add(1)
	go func() {
		defer svc.wg.Done()
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			log.Printf("stream-sync: analyzer serve %s: %v", sock, err)
		}
	}()
}

func (s *Server) stopAnalyzerService() {
	s.analyzerMu.Lock()
	svc := s.analyzer
	s.analyzer = nil
	s.analyzerMu.Unlock()
	if svc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	_ = svc.srv.Shutdown(ctx)
	cancel()
	_ = svc.srv.Close()
	svc.wg.Wait()
	if st, err := os.Lstat(svc.sock); err == nil && st.Mode()&os.ModeSocket != 0 {
		_ = os.Remove(svc.sock)
	}
	svc.removeDeckStateFile()
}

func analyzerFail(w http.ResponseWriter, code int, msg string) {
	if len(msg) > analyzerMaxErrorBody-64 {
		msg = msg[:analyzerMaxErrorBody-64]
	}
	b, _ := json.Marshal(map[string]string{"error": msg})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Connection", "close")
	w.WriteHeader(code)
	_, _ = w.Write(b)
}

// analyzerRoots are the volumes the service may read audio from: the media root (USB and SD
// drives) and /data (downloaded and cached streaming files).
func (s *Server) analyzerRoots() []string {
	var out []string
	for _, r := range append([]string{s.mediaRoot(), "/data"}, s.cfg.AnalyzerRoots...) {
		if r = strings.TrimSpace(r); r == "" {
			continue
		}
		if abs, err := filepath.EvalSymlinks(r); err == nil {
			r = abs
		}
		out = append(out, filepath.Clean(r))
	}
	return out
}

func within(roots []string, p string) bool {
	for _, r := range roots {
		if pathWithin(r, p) {
			return true
		}
	}
	return false
}

// serveAnalyzerTrack analyzes one track with the selected analyzer and replies with an EXPF body.
// A reply other than 200 always means "let stock Engine analyze it": the hook fails open.
func (s *Server) serveAnalyzerTrack(w http.ResponseWriter, r *http.Request) {
	s.analyzerMu.Lock()
	svc := s.analyzer
	s.analyzerMu.Unlock()
	if svc == nil || s.jobs == nil {
		analyzerFail(w, http.StatusServiceUnavailable, "analyzer unavailable")
		return
	}
	var req analyzerTrackRequest
	body, err := io.ReadAll(io.LimitReader(r.Body, analyzerMaxRequest+1))
	if err != nil || len(body) > analyzerMaxRequest || json.Unmarshal(body, &req) != nil {
		analyzerFail(w, http.StatusUnprocessableEntity, "bad request")
		return
	}
	if req.Source != "engine-load" && req.Source != "explicit-analyze" {
		analyzerFail(w, http.StatusUnprocessableEntity, "unknown source")
		return
	}
	started := time.Now()
	// The analyzer is chosen once, here, from one read of the setting, and the whole request follows it: a load
	// admitted as BeatGridX is answered by BeatGridX even if the setting changes meanwhile. A v1.1 client gets the
	// progressive stream only from BeatGridX (the blocks are its overview model); with Engine selected an explicit
	// Analyze is answered the v1 way, with Engine's own analysis, as a v1 client would be.
	useBGX := s.jobs.beatGridXSelected()
	// With Engine selected EngineX does not analyze loads: stock Engine does, unchanged.
	if req.Source == "engine-load" && !useBGX {
		analyzerFail(w, http.StatusConflict, "the analysis engine is Engine")
		return
	}
	streamV11 := useBGX && strings.TrimSpace(r.Header.Get(analyzerStreamHeader)) == analyzerStreamValue
	if req.Source == "engine-load" && strings.HasPrefix(strings.TrimSpace(req.Path), "net://") {
		s.relayPeerAnalyzerTrack(w, r, req, streamV11, started)
		return
	}
	roots := s.analyzerRoots()
	file, code, msg := checkAnalyzerFile(req.Path, roots)
	if code != 0 {
		analyzerFail(w, code, msg)
		return
	}
	if s.along.playing(file) != nil { // the song still comes in: its analysis begins when it is whole
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		if err := s.along.hold(r.Context(), file); err != nil {
			analyzerFail(w, http.StatusConflict, "the song did not come in whole")
			return
		}
		started = time.Now()
	}
	s.serveAnalyzerResolvedTrack(w, r, svc, req, file, roots, useBGX, streamV11, started)
}

func (s *Server) serveAnalyzerResolvedTrack(w http.ResponseWriter, r *http.Request, svc *analyzerService, req analyzerTrackRequest, file string, roots []string, useBGX, streamV11 bool, started time.Time) {
	var size int64
	var modNano int64
	if st, err := os.Stat(file); err == nil {
		size = st.Size()
		modNano = st.ModTime().UnixNano()
	}
	cacheKey := analyzerCacheKey{path: file, size: size, modNano: modNano, useBGX: useBGX}
	timeout := analyzerDeadline(estimateAnalyzerDuration(file, size), req.TimeoutMS)
	ctx, cancel := context.WithDeadline(r.Context(), started.Add(timeout))
	defer cancel()
	// The analysis deadline bounds the analysis; the connection's write deadline bounds the reply, which is written
	// while the slot is held (the v1.1 records even while the analysis runs). Without it a reader that stops reading
	// blocks a write, and with it the slot, past the deadline for as long as it likes.
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(started.Add(timeout + analyzerWriteGrace)); err != nil {
		log.Printf("stream-sync: analyzer write deadline: %v", err)
		analyzerFail(w, http.StatusInternalServerError, "write deadline unavailable")
		return
	}
	var code int
	var msg string
	if code, msg = s.checkAnalyzerRow(ctx, req, file, roots); code != 0 {
		analyzerFail(w, code, msg)
		return
	}
	// A deck load waits for a busy slot (another deck's load, an explicit Analyze) only briefly: the deck's own
	// analysis then starts at once, instead of after the whole deadline spent waiting. An explicit Analyze waits.
	var slotWait time.Duration
	if req.Source == "engine-load" {
		slotWait = analyzerLoadSlotWait
	}
	release, code, msg := takeAnalyzerSlot(ctx, svc.sem, slotWait)
	if code != 0 {
		analyzerFail(w, code, msg)
		return
	}
	defer release()
	if req.Source == "engine-load" {
		// Folder and playlist Analyze give way while a deck load holds the slot: both run on CPU 3.
		s.analyzerDeckLoads.Add(1)
		defer s.analyzerDeckLoads.Add(-1)
	}
	var out *NativeTrackAnalysis
	var fromCache bool
	var writeStream func(byte, []byte) error
	// Once the v1.1 stream has started, its status and its first records are on the wire: a failure can no longer
	// be answered with a JSON error, which would land after the binary records. The connection is closed instead,
	// so the client sees a stream without its final record and without the closing chunk, and falls back to stock.
	streamStarted := false
	fail := func(code int, msg string) {
		if streamStarted {
			log.Printf("stream-sync: analyzer %s: closing the stream: %s", filepath.Base(file), msg)
			panic(http.ErrAbortHandler)
		}
		analyzerFail(w, code, msg)
	}
	if streamV11 {
		if _, ok := w.(http.Flusher); !ok {
			analyzerFail(w, http.StatusInternalServerError, "streaming response unavailable")
			return
		}
		writeStream = func(kind byte, payload []byte) error {
			if len(payload) == 0 || len(payload) > expfMaxBytes {
				return errors.New("invalid streaming analyzer record")
			}
			if !streamStarted {
				w.Header().Set("Content-Type", "application/x-enginex-expf-stream")
				w.Header().Set("Connection", "close")
				w.WriteHeader(http.StatusOK)
				streamStarted = true
			}
			var frame [5]byte
			binary.LittleEndian.PutUint32(frame[:4], uint32(len(payload)+1))
			frame[4] = kind
			if _, err := w.Write(frame[:]); err != nil {
				return err
			}
			if _, err := w.Write(payload); err != nil {
				return err
			}
			return rc.Flush()
		}
	}
	runErr := svc.interactiveG.Run(ctx, func(t *resourceguard.Throttle) error {
		if req.Source == "engine-load" {
			if out = s.pendingBatchAnalysis(ctx, file, useBGX); out != nil {
				fromCache = true
				return nil
			}
			if out = svc.lookupCache(cacheKey); out != nil {
				fromCache = true
				return nil
			}
		}
		var e error
		if streamV11 {
			out, e = analyzeTrackProgress(s.jobs, file, t, func(block []byte) error {
				return writeStream(1, block)
			})
		} else {
			out, e = s.jobs.analyzeTrackNative(file, t, useBGX)
		}
		return e
	})
	switch {
	case runErr == nil:
	case errors.Is(runErr, context.DeadlineExceeded) || ctx.Err() == context.DeadlineExceeded:
		fail(http.StatusRequestTimeout, "analysis deadline exceeded")
		return
	case errors.Is(runErr, context.Canceled):
		fail(http.StatusServiceUnavailable, "analysis canceled")
		return
	case errors.Is(runErr, analyzer.ErrUnsupportedAudio) || strings.Contains(runErr.Error(), "unsupported audio format") || strings.Contains(runErr.Error(), "no native stream decoder"):
		fail(http.StatusUnprocessableEntity, "unsupported audio")
		return
	case errors.Is(runErr, errNoGrid):
		// Nothing invented reaches the deck: with no grid found, the deck analyzes the track itself.
		fail(http.StatusUnprocessableEntity, "no beat grid found")
		return
	case strings.Contains(runErr.Error(), "ffmpeg failed") || strings.Contains(runErr.Error(), "enginex-avdec failed"):
		// A decoder that cannot open a supported-container file, such as HE-AAC on
		// the stock libav build, is an immediate stock-Engine fallback.
		fail(http.StatusUnprocessableEntity, "unsupported audio")
		return
	default:
		log.Printf("stream-sync: analyzer %s: %v", filepath.Base(file), runErr)
		fail(http.StatusInternalServerError, "analysis failed")
		return
	}
	// Re-check the row guard before publishing the final EXPF so a track whose grid was
	// locked or analyzed while analysis was in flight is never overwritten (#460).
	if code, msg = s.checkAnalyzerRow(ctx, req, file, roots); code != 0 {
		fail(code, msg)
		return
	}
	if !fromCache && size > 0 {
		if st, err := os.Stat(file); err == nil && st.Size() == size && st.ModTime().UnixNano() == modNano {
			svc.storeCache(cacheKey, out)
		}
	}
	reply, err := out.EncodeEXPF()
	if err != nil {
		log.Printf("stream-sync: analyzer %s: %v", filepath.Base(file), err)
		fail(http.StatusInternalServerError, "invalid native result")
		return
	}
	if streamV11 {
		if fromCache && len(out.Overview) == analyzer.OverviewRawSize {
			if err := writeStream(1, out.Overview); err != nil {
				fail(http.StatusInternalServerError, "writing the cached overview record: "+err.Error())
				return
			}
		}
		if err := writeStream(2, reply); err != nil {
			fail(http.StatusInternalServerError, "writing the final record: "+err.Error())
		}
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(reply))) // the hook does not de-chunk: no Transfer-Encoding
	w.Header().Set("Connection", "close")
	if _, err := w.Write(reply); err != nil {
		// A short body under a Content-Length: close the connection rather than leave the client waiting for the rest.
		log.Printf("stream-sync: analyzer %s: writing the reply: %v", filepath.Base(file), err)
		panic(http.ErrAbortHandler)
	}
	if !streamV11 {
		if err := rc.Flush(); err != nil {
			log.Printf("stream-sync: analyzer %s: writing the reply: %v", filepath.Base(file), err)
			panic(http.ErrAbortHandler)
		}
	}
}

func (s *Server) servePeerAnalyzerTrack(w http.ResponseWriter, r *http.Request) {
	s.analyzerMu.Lock()
	svc := s.analyzer
	s.analyzerMu.Unlock()
	if svc == nil || s.jobs == nil {
		analyzerFail(w, http.StatusServiceUnavailable, "analyzer unavailable")
		return
	}
	ip := copyRemoteIP(r)
	parsedIP := net.ParseIP(ip)
	if relayedFromOutside(r) || ip == "" || (!s.isLocalSubnetIP(ip) && (parsedIP == nil || !parsedIP.IsLoopback())) {
		analyzerFail(w, http.StatusForbidden, "LAN peers only")
		return
	}
	var req analyzerTrackRequest
	body, err := io.ReadAll(io.LimitReader(r.Body, analyzerMaxRequest+1))
	if err != nil || len(body) > analyzerMaxRequest || json.Unmarshal(body, &req) != nil {
		analyzerFail(w, http.StatusUnprocessableEntity, "bad request")
		return
	}
	req.Path = strings.TrimSpace(req.Path)
	if req.Source != "engine-load" || !strings.HasPrefix(req.Path, "net://") {
		analyzerFail(w, http.StatusUnprocessableEntity, "invalid net analyzer request")
		return
	}
	if !s.jobs.beatGridXSelected() {
		analyzerFail(w, http.StatusConflict, "the analysis engine is Engine")
		return
	}
	started := time.Now()
	streamV11 := strings.TrimSpace(r.Header.Get(analyzerStreamHeader)) == analyzerStreamValue
	roots := s.analyzerRoots()
	file, code, msg := s.resolvePeerNetAudioFile(req.Path, roots)
	if code != 0 {
		analyzerFail(w, code, msg)
		return
	}
	// Always validate against the stick-owning player's local Engine Library row guard.
	req.Library = ""
	req.TrackID = 0
	s.serveAnalyzerResolvedTrack(w, r, svc, req, file, roots, true, streamV11, started)
}

func (s *Server) resolvePeerNetAudioFile(raw string, roots []string) (string, int, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsRune(raw, 0) || !strings.HasPrefix(raw, "net://") {
		return "", http.StatusUnprocessableEntity, "path must be net://"
	}
	dataRoot, mediaRoot := shadowDataRoot, s.mediaRoot()
	if s.shadow != nil {
		if s.shadow.dataRoot != "" {
			dataRoot = s.shadow.dataRoot
		}
		if s.cfg.MediaRoot == "" && s.shadow.mediaRoot != "" {
			mediaRoot = s.shadow.mediaRoot
		}
	}
	tryCandidate := func(np string) (string, int, string, bool) {
		rest := strings.TrimPrefix(np, "net://")
		host, relRaw, ok := strings.Cut(rest, "/")
		if !ok || host == "" || relRaw == "" {
			return "", 0, "", false
		}
		hostUUID := normalizeLinkUUID(host)
		if rel, ok := prolink.SafeRel(relRaw); ok && rel != "" && hostUUID != "" {
			if entries, err := os.ReadDir(mediaRoot); err == nil {
				for _, entry := range entries {
					if !entry.IsDir() {
						continue
					}
					mdb := filepath.Join(mediaRoot, entry.Name(), "Engine Library", "Database2", "m.db")
					if st, err := os.Stat(mdb); err != nil || !st.Mode().IsRegular() {
						continue
					}
					if dbUUID := readLibraryInformationUUID(mdb); dbUUID != "" && normalizeLinkUUID(dbUUID) == hostUUID {
						cand := filepath.Join(mediaRoot, entry.Name(), rel)
						if file, code, msg := checkAnalyzerFile(cand, roots); code == 0 {
							return file, 0, "", true
						} else if code != http.StatusNotFound {
							return "", code, msg, true
						}
					}
				}
			}
		}
		if f := resolveNetPathFile(np, dataRoot, mediaRoot, false); f != "" {
			if file, code, _ := checkAnalyzerFile(f, roots); code == 0 {
				return file, 0, "", true
			}
		}
		if rel, ok := prolink.SafeRel(relRaw); ok && rel != "" && hostUUID != "" && hostUUID == s.ownLinkUUID() {
			if entries, err := os.ReadDir(mediaRoot); err == nil {
				var matches []string
				for _, entry := range entries {
					if !entry.IsDir() {
						continue
					}
					cand := filepath.Join(mediaRoot, entry.Name(), rel)
					if file, code, _ := checkAnalyzerFile(cand, roots); code == 0 {
						matches = append(matches, file)
					}
				}
				if len(matches) == 1 {
					return matches[0], 0, "", true
				}
			}
		}
		return "", 0, "", false
	}
	if file, code, msg, ok := tryCandidate(raw); ok {
		return file, code, msg
	}
	if unesc, err := url.PathUnescape(raw); err == nil && unesc != raw && !strings.ContainsRune(unesc, 0) && strings.HasPrefix(unesc, "net://") {
		if file, code, msg, ok := tryCandidate(unesc); ok {
			return file, code, msg
		}
	}
	return "", http.StatusNotFound, "track not found"
}

func readLibraryInformationUUID(mdb string) string {
	dsn := (&url.URL{Scheme: "file", Path: mdb}).String() + "?mode=ro&_pragma=busy_timeout(200)&_pragma=query_only(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return ""
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var u sql.NullString
	if err := db.QueryRow(`SELECT uuid FROM Information LIMIT 1`).Scan(&u); err != nil {
		return ""
	}
	return strings.TrimSpace(u.String)
}

func (s *Server) relayPeerAnalyzerCandidates(np string, now time.Time) []string {
	var peers []string
	seen := map[string]bool{}
	add := func(ip string) {
		ip = strings.TrimSpace(ip)
		if ip == "" || seen[ip] || len(peers) >= 4 {
			return
		}
		seen[ip] = true
		peers = append(peers, ip)
	}
	if s.shadow == nil {
		return nil
	}
	host := netTrackHost(np)
	if ip := s.shadow.peerIPForLink(host, now); ip != "" {
		add(ip)
	}
	s.shadow.mu.Lock()
	var matched, others []string
	for _, p := range s.shadow.peerDecks {
		if p.ip != "" && now.Sub(p.at) < shadowPeerSeenTimeout && host != "" && normalizeLinkUUID(p.Link) == host {
			matched = append(matched, p.ip)
		}
	}
	for ip, at := range s.shadow.peers {
		if ip != "" && now.Sub(at) < shadowPeerSeenTimeout {
			others = append(others, ip)
		}
	}
	s.shadow.mu.Unlock()
	sortPeerIPs := func(ips []string) {
		slices.SortFunc(ips, func(a, b string) int {
			ap := strings.HasPrefix(a, "169.254.")
			bp := strings.HasPrefix(b, "169.254.")
			if ap != bp {
				if ap {
					return -1
				}
				return 1
			}
			return strings.Compare(a, b)
		})
	}
	sortPeerIPs(matched)
	sortPeerIPs(others)
	for _, ip := range matched {
		add(ip)
	}
	for _, ip := range others {
		add(ip)
	}
	return peers
}

func (s *Server) relayPeerAnalyzerTrack(w http.ResponseWriter, r *http.Request, req analyzerTrackRequest, streamV11 bool, started time.Time) {
	candidates := s.relayPeerAnalyzerCandidates(req.Path, started)
	if len(candidates) == 0 {
		analyzerFail(w, http.StatusNotFound, "peer unavailable")
		return
	}
	port := 8080
	if s.shadow != nil && s.shadow.peerPort > 0 {
		port = s.shadow.peerPort
	}
	payload, err := json.Marshal(req)
	if err != nil {
		analyzerFail(w, http.StatusUnprocessableEntity, "bad request")
		return
	}
	timeout := analyzerDeadline(0, req.TimeoutMS)
	if req.TimeoutMS <= 0 && timeout < 120*time.Second {
		timeout = 120 * time.Second
	}
	ctx, cancel := context.WithDeadline(r.Context(), started.Add(timeout))
	defer cancel()
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(started.Add(timeout + analyzerWriteGrace)); err != nil {
		log.Printf("stream-sync: peer analyzer write deadline: %v", err)
		analyzerFail(w, http.StatusInternalServerError, "write deadline unavailable")
		return
	}
	var lastErr error
	for _, ip := range candidates {
		u := fmt.Sprintf("http://%s/peer/analyzer/track", net.JoinHostPort(ip, strconv.Itoa(port)))
		peerReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
		if err != nil {
			lastErr = err
			continue
		}
		peerReq.Header.Set("Content-Type", "application/json")
		if streamV11 {
			peerReq.Header.Set(analyzerStreamHeader, analyzerStreamValue)
		}
		resp, err := peerAnalyzerClient.Do(peerReq)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if resp.StatusCode == http.StatusNotFound {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			analyzerFail(w, resp.StatusCode, "peer analyzer rejected")
			return
		}
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		} else if streamV11 {
			w.Header().Set("Content-Type", "application/x-enginex-expf-stream")
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		w.Header().Set("Connection", "close")
		if !streamV11 && resp.ContentLength > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
		}
		w.WriteHeader(http.StatusOK)
		buf := make([]byte, 8192)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					resp.Body.Close()
					log.Printf("stream-sync: peer analyzer relay write %s: %v", filepath.Base(req.Path), werr)
					panic(http.ErrAbortHandler)
				}
				if streamV11 {
					if ferr := rc.Flush(); ferr != nil {
						resp.Body.Close()
						log.Printf("stream-sync: peer analyzer relay flush %s: %v", filepath.Base(req.Path), ferr)
						panic(http.ErrAbortHandler)
					}
				}
			}
			if errors.Is(rerr, io.EOF) {
				break
			}
			if rerr != nil {
				resp.Body.Close()
				log.Printf("stream-sync: peer analyzer relay read %s: %v", filepath.Base(req.Path), rerr)
				panic(http.ErrAbortHandler)
			}
		}
		resp.Body.Close()
		if !streamV11 {
			if ferr := rc.Flush(); ferr != nil {
				log.Printf("stream-sync: peer analyzer relay flush %s: %v", filepath.Base(req.Path), ferr)
				panic(http.ErrAbortHandler)
			}
		}
		return
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		analyzerFail(w, http.StatusRequestTimeout, "analysis deadline exceeded")
		return
	}
	if lastErr != nil {
		analyzerFail(w, http.StatusServiceUnavailable, "peer analyzer unavailable")
		return
	}
	analyzerFail(w, http.StatusNotFound, "track not found on peer")
}

// takeAnalyzerSlot takes the single foreground analysis slot and says why it could not.
//
// A free slot is taken without waiting, and a deadline that has already passed then answers 408
// every time. A select over the slot and ctx.Done() picks at random when both are ready, so the same
// expired request used to answer 503 or 408 by chance. Only a request that finds the slot busy waits
// for it: it answers 503 ("analyzer busy") if its own deadline ends first, or after maxWait when that is
// positive. release frees the slot.
func takeAnalyzerSlot(ctx context.Context, sem chan struct{}, maxWait time.Duration) (release func(), code int, msg string) {
	select {
	case sem <- struct{}{}:
	default:
		var limit <-chan time.Time
		if maxWait > 0 {
			timer := time.NewTimer(maxWait)
			defer timer.Stop()
			limit = timer.C
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return nil, http.StatusServiceUnavailable, "analyzer busy"
		case <-limit:
			return nil, http.StatusServiceUnavailable, "analyzer busy"
		}
	}
	release = func() { <-sem }
	if err := ctx.Err(); err != nil {
		release()
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, http.StatusRequestTimeout, "analysis deadline exceeded"
		}
		return nil, http.StatusServiceUnavailable, "analysis canceled"
	}
	return release, 0, ""
}

// checkAnalyzerFile resolves path and refuses anything that is not a regular audio file under an
// approved root, symlinks that leave the roots included.
func checkAnalyzerFile(path string, roots []string) (string, int, string) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return "", http.StatusUnprocessableEntity, "path must be absolute"
	}
	resolved, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", http.StatusNotFound, "track not found"
	}
	if err != nil {
		return "", http.StatusUnprocessableEntity, "unsafe path"
	}
	if !within(roots, resolved) {
		return "", http.StatusUnprocessableEntity, "path is outside the media and data roots"
	}
	st, err := os.Stat(resolved)
	if err != nil {
		return "", http.StatusNotFound, "track not found"
	}
	if !st.Mode().IsRegular() {
		return "", http.StatusUnprocessableEntity, "not a regular file"
	}
	if !analyzer.IsAudioExt(resolved) {
		return "", http.StatusUnprocessableEntity, "unsupported format"
	}
	return resolved, 0, ""
}

// ownerLibrary returns the Engine Library folder that holds file: the nearest ancestor volume
// folder, inside the approved roots, with Engine Library/Database2/m.db. "" when there is none.
func ownerLibrary(file string, roots []string) string {
	for dir := filepath.Dir(file); within(roots, dir); {
		lib := filepath.Join(dir, "Engine Library")
		if st, err := os.Stat(filepath.Join(lib, "Database2", "m.db")); err == nil && st.Mode().IsRegular() {
			return lib
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// analyzerRowCols are the columns the row guard reads: analyzed, a rekordbox row, a locked grid, an edited grid (a
// third-party source on its PerformanceData, read by its primary key) and the stored path. Engine 5.4.0 writes
// pdbImportKey=0 (not NULL) on every row it adds itself, so only a positive key marks a rekordbox-converted row; "IS NOT
// NULL" refused every row a real deck had created (409).
const analyzerRowCols = `COALESCE(t.isAnalyzed,0), COALESCE(t.pdbImportKey,0) > 0, COALESCE(t.isBeatGridLocked,0),
 COALESCE((SELECT p.thirdPartySourceId IS NOT NULL FROM PerformanceData p WHERE p.trackId=t.id),0), COALESCE(t.path,'')`

// checkAnalyzerRow reads the track's row, read-only, and refuses (409) any track that already has
// an analysis from Engine or a rekordbox export, or whose grid is locked or edited. It never writes.
func (s *Server) checkAnalyzerRow(ctx context.Context, req analyzerTrackRequest, file string, roots []string) (int, string) {
	lib := strings.TrimSpace(req.Library)
	if lib == "" {
		// `library` is optional in the request, but the row guard is not: without it the owning
		// Engine Library is found from the file's own path. A file no library holds is refused
		// (404), which leaves it to stock Engine, rather than analyzed unchecked.
		if lib = ownerLibrary(file, roots); lib == "" {
			return http.StatusNotFound, "library not found"
		}
	}
	lib = filepath.Clean(lib)
	if resolved, err := filepath.EvalSymlinks(lib); err == nil {
		lib = resolved
	}
	if !strings.EqualFold(filepath.Base(lib), "Engine Library") || !within(roots, lib) {
		return http.StatusUnprocessableEntity, "bad library"
	}
	dbPath := filepath.Join(lib, "Database2", "m.db")
	if st, err := os.Stat(dbPath); err != nil || !st.Mode().IsRegular() {
		return http.StatusNotFound, "library not found"
	}
	dsn := (&url.URL{Scheme: "file", Path: dbPath}).String() + "?mode=ro&_pragma=busy_timeout(1500)&_pragma=query_only(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return http.StatusInternalServerError, "library unreadable"
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var analyzed, rekordbox, locked, thirdParty bool
	var stored string
	if req.TrackID <= 0 {
		// A deck's first load (the hook always sends track_id 0): find the track's row by its file. The row may spell
		// the path in any form the library holds, so every spelling of this one file is looked up at once.
		return firstLoadRow(ctx, db, lib, req.Path, file)
	}
	err = db.QueryRowContext(ctx, `SELECT `+analyzerRowCols+` FROM Track t WHERE t.id=?`, req.TrackID).Scan(&analyzed, &rekordbox, &locked, &thirdParty, &stored)
	if ctx.Err() != nil {
		return http.StatusRequestTimeout, "analysis deadline exceeded"
	}
	if errors.Is(err, sql.ErrNoRows) {
		return http.StatusNotFound, "track not found"
	}
	if err != nil {
		return http.StatusInternalServerError, "library unreadable"
	}
	if !storedPathIsFile(lib, shadowDataRoot, stored, file) {
		return http.StatusUnprocessableEntity, "path does not belong to the track"
	}
	if analyzed || rekordbox || locked || thirdParty {
		return http.StatusConflict, "the track already has an analysis, or a locked or edited grid"
	}
	return 0, ""
}

// firstLoadRow is the row guard for a request without a track id. Every Track.path spelling the library can hold for
// file (trackPathSpellings) is looked up in one query on Track.path's own index (the column is UNIQUE), so the cost is a
// few dozen index probes, never a scan of the table or a listing of a folder. No row: a new track, accepted. Two or
// more rows naming the file: refused, as nothing says which one Engine loaded. One row: refused when it has an
// analysis or a locked or edited grid, and when its path does not name exactly this file (storedPathIsFile, the
// same check a request with a track id gets).
func firstLoadRow(ctx context.Context, db *sql.DB, lib, asked, file string) (int, string) {
	spellings := trackPathSpellings(lib, shadowDataRoot, asked, file)
	args := make([]any, len(spellings))
	for i, p := range spellings {
		args[i] = p
	}
	rows, err := db.QueryContext(ctx, firstLoadQuery(len(spellings)), args...)
	if err != nil {
		if ctx.Err() != nil {
			return http.StatusRequestTimeout, "analysis deadline exceeded"
		}
		return http.StatusInternalServerError, "library unreadable"
	}
	defer rows.Close()
	n := 0
	var analyzed, rekordbox, locked, thirdParty bool
	var stored string
	for rows.Next() {
		if n++; n > 1 {
			break
		}
		if err := rows.Scan(&analyzed, &rekordbox, &locked, &thirdParty, &stored); err != nil {
			if ctx.Err() != nil { // the deadline closed the rows under this read
				return http.StatusRequestTimeout, "analysis deadline exceeded"
			}
			return http.StatusInternalServerError, "library unreadable"
		}
	}
	if ctx.Err() != nil {
		return http.StatusRequestTimeout, "analysis deadline exceeded"
	}
	if err := rows.Err(); err != nil {
		return http.StatusInternalServerError, "library unreadable"
	}
	switch {
	case n == 0:
		return 0, "" // not in the library yet: a new track
	case n > 1:
		return http.StatusConflict, "more than one library row names the file"
	case analyzed || rekordbox || locked || thirdParty:
		return http.StatusConflict, "the track already has an analysis, or a locked or edited grid"
	case !storedPathIsFile(lib, shadowDataRoot, stored, file):
		return http.StatusUnprocessableEntity, "path does not belong to the track"
	}
	return 0, ""
}

// firstLoadQuery selects the row guard's columns for at most two Track rows whose path is one of n spellings.
// Track.path is UNIQUE in Engine's schema, so SQLite answers it with one probe of that index per spelling.
func firstLoadQuery(n int) string {
	return `SELECT ` + analyzerRowCols + ` FROM Track t WHERE t.path IN (?` + strings.Repeat(",?", n-1) + `) LIMIT 2`
}

// downloadMaxUp bounds the "../" run of a download's "../.../data/downloads/..." spelling that trackPathSpellings tries.
// The run climbs from the Engine Library folder to the file system root: 3 "../" from a drive's /media/<volume>/Engine
// Library, 5 from the deck's internal library, and any extra "../" past the root changes nothing, so 12 covers every
// library depth on a deck with room to spare.
const downloadMaxUp = 12

// trackPathSpellings lists every Track.path a library at lib can hold for file, the resolved audio file, and for asked,
// the path as the request named it (Engine's own path, before symlinks are followed):
//   - the absolute path;
//   - relative to the Engine Library folder ("../Music/a.wav"; "Music/a.wav" for a file inside that folder);
//   - relative to the volume root, the Engine Library folder's parent ("Music/a.wav");
//   - for one of the deck's streaming downloads (<dataRoot>/downloads/<service>/<name>), "data/downloads/<service>/<name>"
//     after 2 to downloadMaxUp "../": Engine's spelling from a library at any depth;
//   - a download named by its 40-hex SHA-1 also without its extension, as Engine can store it;
//   - each relative form also with "\" separators, which storedPathIsFile reads as "/".
//
// The list depends on the file alone, never on the rows, and is at most a few dozen entries.
func trackPathSpellings(lib, dataRoot, asked, file string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && p != "." && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	vol := filepath.Dir(lib)
	downloads := downloadsRoot(dataRoot)
	paths := []string{file}
	if asked = filepath.Clean(strings.TrimSpace(asked)); filepath.IsAbs(asked) && asked != file {
		paths = append(paths, asked)
	}
	for _, p := range paths {
		forms := []string{filepath.ToSlash(p)}
		if rel, err := filepath.Rel(lib, p); err == nil {
			forms = append(forms, filepath.ToSlash(rel))
		}
		if rel, err := filepath.Rel(vol, p); err == nil && filepath.IsLocal(rel) {
			forms = append(forms, filepath.ToSlash(rel))
		}
		download := false
		if downloads != "" {
			if sub, err := filepath.Rel(downloads, p); err == nil && filepath.IsLocal(sub) && strings.Count(filepath.ToSlash(sub), "/") == 1 {
				download = true
				for up := 2; up <= downloadMaxUp; up++ {
					forms = append(forms, strings.Repeat("../", up)+"data/downloads/"+filepath.ToSlash(sub))
				}
			}
		}
		ext := filepath.Ext(p)
		bare := download && ext != "" && isHex40Lower(strings.TrimSuffix(filepath.Base(p), ext))
		for _, f := range forms {
			variants := []string{f}
			if bare {
				variants = append(variants, strings.TrimSuffix(f, ext))
			}
			for _, v := range variants {
				add(v)
				if !strings.HasPrefix(v, "/") {
					add(strings.ReplaceAll(v, "/", "\\"))
				}
			}
		}
	}
	return out
}

// storedPathIsFile reports whether a Track row's stored path names file (already resolved, symlinks included) and no
// other file. Each form a row can hold is read from fixed bases, never from the requested file's own path, so a row
// for one drive's file never accepts the same name on another drive:
//   - absolute: the path itself, its only base.
//   - "../..." relative to the Engine Library folder (lib), its only base. A path that climbs out of the volume and
//     continues with "data/downloads/" is Engine's streaming download, spelled from whatever depth the drive had
//     when the row was written: it is read from the deck's data root (dataRoot/downloads/...) as well as from lib.
//   - any other relative path: from the volume root (the Engine Library folder's parent) and from the Engine
//     Library folder, where Engine DJ puts the audio of a computer export.
//
// Across those bases, and the extensions storedFile may complete a download name with, exactly one existing file must
// match, and it must be file: a row whose readings name two different files is ambiguous and refused. A row with no
// file path (empty, or a streaming:// URI) names no file, so a request that pairs it with a file is refused: the deck
// then analyzes the track itself.
func storedPathIsFile(lib, dataRoot, stored, file string) bool {
	stored = strings.ReplaceAll(strings.TrimSpace(stored), "\\", "/")
	if stored == "" || strings.Contains(stored, "://") || strings.ContainsRune(stored, 0) {
		return false
	}
	var bases []string
	switch native := filepath.FromSlash(stored); {
	case filepath.IsAbs(native):
		bases = []string{filepath.Clean(native)}
	case strings.HasPrefix(stored, "../"):
		bases = []string{filepath.Join(lib, native)}
		up, rest := 0, stored
		for strings.HasPrefix(rest, "../") {
			up, rest = up+1, strings.TrimLeft(rest[3:], "/")
		}
		// Two "../" leave the volume (lib's parent's parent).
		if dl, ok := strings.CutPrefix(rest, "data/downloads/"); ok && up >= 2 && dataRoot != "" {
			sub := filepath.Clean(filepath.FromSlash(dl))
			if !filepath.IsLocal(sub) {
				return false
			}
			bases = append(bases, filepath.Join(dataRoot, "downloads", sub))
		}
	default:
		bases = []string{filepath.Join(filepath.Dir(lib), native), filepath.Join(lib, native)}
	}
	named := ""
	for _, b := range bases {
		f, ok := storedFile(b, dataRoot)
		switch {
		case !ok:
			return false // one reading alone names two recordings
		case f == "" || f == named:
		case named != "":
			return false // two readings name two different files
		default:
			named = f
		}
	}
	return named != "" && named == file
}

// downloadAudioExts are the extensions a download name stored without one may stand for: the analyzer's own fixed
// list, in lower case as Engine names its downloads. Completing a name costs one stat per entry in one folder, never a
// listing of that folder.
var downloadAudioExts = analyzer.AudioExtensions()

// storedFile resolves one candidate path from a Track row to the existing regular file it names, symlinks followed. It
// reads the candidate alone, never the file a request names. Engine can store one of its streaming downloads, named by
// its 40-hex SHA-1, without the extension the file has, so inside the deck's download folders (<dataRoot>/downloads/
// <service>/, and only there) such a name also stands for the name plus one of downloadAudioExts. All of those
// candidates, the bare name included, must then match at most one existing file: with two, such as a .wav and a .flac
// beside one hash, the row names no single recording and ok is false. No match is "", true.
func storedFile(c, dataRoot string) (file string, ok bool) {
	file = existingFile(c)
	name := filepath.Base(c)
	if !isHex40Lower(name) {
		return file, true
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(c))
	if err != nil || !isDownloadFolder(dir, dataRoot) {
		return file, true
	}
	for _, ext := range downloadAudioExts {
		p := filepath.Join(dir, name+ext)
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		switch f := existingFile(p); {
		case f == "" || f == file:
		case file != "":
			return "", false // two recordings for one stored name
		default:
			file = f
		}
	}
	return file, true
}

// existingFile is p with symlinks followed when that is an existing regular file, else "".
func existingFile(p string) string {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	if st, err := os.Stat(resolved); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	return resolved
}

// downloadsRoot is the deck's streaming download root, <dataRoot>/downloads with symlinks followed, or "" when there
// is none.
func downloadsRoot(dataRoot string) string {
	if dataRoot == "" {
		return ""
	}
	root, err := filepath.EvalSymlinks(filepath.Join(dataRoot, "downloads"))
	if err != nil {
		return ""
	}
	return root
}

// isDownloadFolder reports whether dir (symlinks already followed) is one of the deck's streaming download folders: a
// service's folder directly inside <dataRoot>/downloads.
func isDownloadFolder(dir, dataRoot string) bool {
	root := downloadsRoot(dataRoot)
	return root != "" && filepath.Dir(dir) == root && dir != root
}
