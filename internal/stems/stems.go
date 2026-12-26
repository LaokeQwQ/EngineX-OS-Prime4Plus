// Package stems tunnels the native Engine 5.0.4 Stems child-process byte stream
// unchanged between the deck (stems-processor) and the renderer (legacy-stemsd).
package stems

import (
	"bufio"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Protocol is the Engine child-process dialect carried in X-Stems-Protocol.
const Protocol = "engine-5.0.4"

// FramingHeader asks the renderer to wrap its reply in frames: 'D' + uint32
// big-endian length + Engine bytes, and a closing 'E' + length + "ok" or
// "failed" once the worker has exited. Unlike the X-Stems-Status trailer,
// the closing frame is ordinary body data, so edge proxies pass it on.
// Value 2 also asks for packed replies (pack.go); a renderer that packs
// answers 2, one that only frames answers 1. The relay forwards the value.
const FramingHeader = "X-Stems-Framing"

// PackedStemsHeader asks a packed (X-Stems-Framing: 2) renderer to send all 4
// stems as int16 instead of 3 stems plus deck-side residual subtraction. Used
// by the official Engine backend whose 4th stem is an independent neural output
// with non-zero residual. Older relays/renderers ignore it and keep 3-stem mode.
const PackedStemsHeader = "X-Stems-Packed-Stems"

// HostVersionHeader and ProtocolVersionHeader forward Engine's -hv and -pv
// flags to an official Engine backend worker (strictly validated as [0-9.]+).
const (
	HostVersionHeader     = "X-Stems-Host-Version"
	ProtocolVersionHeader = "X-Stems-Protocol-Version"
)

type versionsKey struct{}

type childVersions struct {
	hv, pv string
}

// cleanVersion accepts bounded numeric dot-versions like "1.0.0" or "1.6.0".
func cleanVersion(s string) string {
	s = strings.TrimSpace(s)
	if len(s) == 0 || len(s) > 32 {
		return ""
	}
	hasDigit, prevDot := false, true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			hasDigit, prevDot = true, false
		} else if c == '.' && !prevDot && i+1 < len(s) {
			prevDot = true
		} else {
			return ""
		}
	}
	if !hasDigit {
		return ""
	}
	return s
}

// WithVersions attaches validated Engine -hv / -pv flags to ctx for Proxy.
func WithVersions(ctx context.Context, hv, pv string) context.Context {
	hv, pv = cleanVersion(hv), cleanVersion(pv)
	if hv == "" && pv == "" {
		return ctx
	}
	return context.WithValue(ctx, versionsKey{}, childVersions{hv: hv, pv: pv})
}

const maxFrame = 1 << 20

var startupTimeout = 30 * time.Second

// ErrUnreachable: Proxy could not connect and read nothing from Engine, so
// the caller may still serve the session another way.
var ErrUnreachable = errors.New("stems backend unreachable")

// ErrUnavailable: the backend answered 502/503/504 before any reply reached
// Engine. Whether Engine's stdin was touched is for the caller to tell.
var ErrUnavailable = errors.New("stems backend unavailable")

// Secret reads the renderer's internal bearer token (at least 24 characters).
func Secret(path string) (string, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return "", e
	}
	s := strings.TrimSpace(string(b))
	if len(s) < 24 {
		return "", errors.New("credential file must contain at least 24 characters")
	}
	return s, nil
}

// dialStems connects to the renderer; a variable so a test can stand its own connection in.
var dialStems = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext

// Proxy streams in to the backend's /v1/engine and the reply to out. It needs a
// streaming HTTP/1.1 connection: the child speaks first. endpoint is a base URL
// (a path prefix such as https://relay.example/legacy is kept).
func Proxy(ctx context.Context, endpoint, secret string, in io.Reader, out io.Writer) error {
	return proxyWithEncode(ctx, endpoint, secret, EncodeAAC, in, out)
}

// ProxyAAC2 is Proxy with aac2 negotiation enabled (post-window zero-PCM ticks once the
// deck hook verifies renderer AAC packets, cutting Wi-Fi downlink by ~85%).
func ProxyAAC2(ctx context.Context, endpoint, secret string, in io.Reader, out io.Writer) error {
	return proxyWithEncode(ctx, endpoint, secret, EncodeAAC2, in, out)
}

func proxyWithEncode(ctx context.Context, endpoint, secret, wantEncode string, in io.Reader, out io.Writer) error {
	u, e := url.Parse(endpoint)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return errors.New("invalid backend URL")
	}
	callerCtx := ctx
	whole, stopAll := context.WithCancel(ctx) // every request of this session: Engine may take nothing any more
	defer stopAll()
	ctx, cancel := context.WithCancel(whole)
	defer cancel()
	sess := &Session{}
	pipe := newPipeline(out)
	pipe.drainApart(stopAll)
	defer pipe.settle()
	defer pipe.close()
	start := time.Now()
	link := dialHook() // #197: only with a hook to hand packets to is the renderer asked for Engine's encode
	defer func() {
		if link != nil {
			link.giveUp() // the helper is done with it; the hook has what it needs or encodes itself
		}
	}()
	up := newUploader(tap{in, sess.FeedIn}, pipe, uploadBuffer)
	defer up.stop()
	encode := ""
	if link != nil {
		encode = wantEncode
	}
	address, dial := wayTo(ctx, endpoint, secret)
	req, e := newEngineRequest(ctx, address, secret, up, 1, encode)
	if e != nil {
		return e
	}
	var conn atomic.Pointer[idleConn] // one request per Proxy (req.Close): its connection, for the journal's why
	tr := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		ic := &idleConn{Conn: c}
		conn.Store(ic)
		return ic, nil
	}, Proxy: nil, ForceAttemptHTTP2: false, ResponseHeaderTimeout: startupTimeout, DisableCompression: true}
	defer tr.CloseIdleConnections()
	var startupFired atomic.Bool
	startup := time.AfterFunc(startupTimeout, func() {
		startupFired.Store(true)
		cancel()
	})
	reqStart := time.Now()
	resp, e := tr.RoundTrip(req)
	startup.Stop()
	if e != nil {
		// A failed dial never started the upload, so Engine's stdin is untouched.
		if op := (*net.OpError)(nil); errors.As(e, &op) && op.Op == "dial" {
			return fmt.Errorf("%w: %v", ErrUnreachable, e)
		}
		var ne net.Error
		if callerCtx.Err() == nil && (startupFired.Load() || (errors.As(e, &ne) && ne.Timeout())) {
			return fmt.Errorf("%w: %v", ErrUnavailable, e)
		}
		return fmt.Errorf("backend connection: %w", e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout || (resp.StatusCode >= 520 && resp.StatusCode <= 530) {
			// Busy renderer, relay without one, or offline Cloudflare tunnel: nothing reached Engine yet (#41, BH-GF2-7).
			return fmt.Errorf("%w: backend status %d", ErrUnavailable, resp.StatusCode)
		}
		return fmt.Errorf("backend status %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Stems-Protocol") != Protocol {
		return errors.New("backend protocol mismatch")
	}
	sess.Packed = resp.Header.Get(FramingHeader) == "2"
	if sess.Packed && resp.Header.Get(PackedStemsHeader) == "4" {
		sess.PackedStems = 4
		pipe.setPackedStems(4)
	}
	pipe.decide(sess.Packed)
	var unhooked atomic.Bool
	gotEncode := resp.Header.Get(EncodeHeader)
	if link != nil && sess.Packed && (gotEncode == EncodeAAC || (wantEncode == EncodeAAC2 && gotEncode == EncodeAAC2)) {
		if gotEncode == EncodeAAC2 {
			sess.AllowNoPCM = true
			pipe.setAAC2()
		}
		pipe.holdFor(link)
		defer link.close()
		go func() { // #576: Engine encodes from here on, so the renderer has to send the sound again
			select {
			case <-link.left:
				if pipe.hookLeft() {
					unhooked.Store(true)
					cancel()
				}
			case <-ctx.Done():
			}
		}()
	} else if link != nil {
		link.giveUp() // an older renderer or relay: Engine encodes
		link = nil
	}
	// 107 P2: HTTP 200 is not the worker's greeting (the backend flushes the status before it reads the worker's
	// stdout), and the stall watchdog only runs while frames are owed. The startup bound therefore runs on until
	// the worker's first bytes of the Stems stream, counted from the request.
	// #507: the renderer names its model. A High render (htdemucs_ft, four models) takes about four times as long per
	// window, so both bounds grow with it; they still run only while the renderer owes stems, and a dead renderer
	// (closed connection, nothing for the paced bound) is still given up. An older renderer sends no model: standard.
	model := cleanModel(resp.Header.Get(ModelHeader))
	if q := qualityFrom(ctx); q != nil {
		q.Model = model
	}
	greeting := paced(startupTimeout, model)
	go watchGreeting(ctx, pipe, greeting-time.Since(reqStart), &startupFired, cancel)
	// #197 round 4: a renderer that fails or stalls mid-way no longer loses the render (with Fallback set, as on a
	// deck): the deck's own separator takes the session over from the first frame the renderer had not returned.
	var stalled atomic.Bool
	stall := paced(stallTimeout, model)
	if Fallback != nil {
		go watchStall(ctx, pipe, stall, &stalled, cancel)
	}
	grace := endGrace
	fallback := func(e error) error {
		why := uploadCause(e, conn.Load(), up)
		if stalled.Load() {
			why = fmt.Errorf("no stems from the renderer for %v", stall)
		} else if startupFired.Load() && !pipe.workerHeard() {
			why = fmt.Errorf("%w: no greeting from the renderer's worker within %v", ErrUnavailable, greeting)
		}
		if Fallback == nil || callerCtx.Err() != nil {
			return why
		}
		if link != nil {
			link.finish() // the hook lets Engine encode from where the renderer's packets stop
		}
		if comeBack(whole, endpoint, secret, pipe, up, &conn, &stalled, stall, grace, why) {
			fmt.Fprintf(os.Stderr, "remote stems: ok %s, %.1fs%s; the renderer was away and came back\n", sess, time.Since(start).Seconds(), link.result())
			return nil
		}
		at, ok := pipe.goLocal()
		if !ok {
			return why
		}
		up.toLocal()
		Fallback()
		fmt.Fprintf(os.Stderr, "remote stems: the renderer stopped at frame %d (%v); the deck separates the rest itself\n", at, why)
		pipe.waitEnd(callerCtx, up.over)
		if err := pipe.EngineComplete(); err != nil {
			return fmt.Errorf("the renderer stopped at frame %d (%v) and the deck could not finish the render: %w", at, why, err)
		}
		fmt.Fprintf(os.Stderr, "remote stems: ok %s, %.1fs%s; the deck separated frames %d on itself\n",
			sess, time.Since(start).Seconds(), link.result(), at)
		return nil
	}
	if f := resp.Header.Get(FramingHeader); f != "1" && f != "2" {
		// Older renderer or relay: only the trailer says whether it finished.
		_, e = io.Copy(pipe, resp.Body)
		if e == nil && resp.Trailer.Get("X-Stems-Status") != "ok" {
			e = errors.New("remote renderer did not finish successfully")
		}
		if e == nil {
			pipe.waitEnd(ctx, nil)
		}
		if e = cmp.Or(e, pipe.Complete()); e != nil {
			return fallback(e)
		}
		return nil
	}
	var aac func([]byte)
	if link != nil {
		aac = func(m []byte) { link.message(m); pipe.aacArrived() }
	}
	// #197 round 3: once Engine has every frame, the renderer's end (its last packets, final reply and closing
	// frame) gets endGrace and no more. A renderer that ends badly within it still fails the session, as before.
	late := make(chan struct{})
	go func() {
		select {
		case <-pipe.endedCh:
		case <-ctx.Done():
			return
		}
		t := time.NewTimer(grace)
		defer t.Stop()
		select {
		case <-t.C:
			close(late)
			cancel()
		case <-ctx.Done():
		}
	}()
	e = readFramesWith(resp.Body, pipe, sess, aac)
	if e == nil {
		pipe.waitEnd(ctx, nil) // the renderer is through; Engine takes the rest at its own pace
		e = pipe.Complete()
	}
	// Engine's journal keeps child stderr: frames, blocks and wall time show where a slow render spends it;
	// encode= says whether Engine wrote the renderer's packets (#197) or encoded the stems itself.
	if e != nil {
		select {
		case <-late:
			if endGraceCancelled(e) && callerCtx.Err() == nil && pipe.EngineComplete() == nil {
				fmt.Fprintf(os.Stderr, "remote stems: ok %s, %.1fs%s; Engine had every frame, the renderer's end did not come within %v\n",
					sess, time.Since(start).Seconds(), link.result(), grace)
				return nil
			}
		default:
		}
		// When aac2 hook verification fails (e.g. "F..." verdict or verification timeout)
		// on a healthy LAN renderer, resume on the same LAN renderer with plain packed PCM
		// (no aac2) instead of degrading to on-deck local separation. If the LAN retry itself
		// fails, fall through to local fallback (#197 round 4).
		if wantEncode == EncodeAAC2 && (errors.Is(e, errAACNotVerified) || unhooked.Load()) && callerCtx.Err() == nil {
			cancel()
			resp.Body.Close()
			aacResult := ""
			if link != nil {
				link.giveUp()
				aacResult = link.result()
			}
			resumeErr := resumeLANWithoutAAC2(whole, endpoint, secret, pipe, up, &conn, &stalled, stall, grace)
			if resumeErr == nil {
				fmt.Fprintf(os.Stderr, "remote stems: ok %s, %.1fs%s; resumed on LAN without aac2\n", sess, time.Since(start).Seconds(), aacResult)
				return nil
			}
			e = resumeErr
		}
		return fallback(e)
	}
	fmt.Fprintf(os.Stderr, "remote stems: ok %s, %.1fs%s\n", sess, time.Since(start).Seconds(), link.result())
	return nil
}

var (
	lanResumeBusyWait = 3 * time.Second
	lanResumeBusyPoll = 100 * time.Millisecond
	// lanResumeHeaderTimeout bounds the wait for the resumed response: the renderer was healthy moments ago, so
	// a silent accept must not cost the full startupTimeout before the local fallback.
	lanResumeHeaderTimeout = 8 * time.Second
)

// newEngineRequest builds the POST /v1/engine request for both the first attempt and a LAN resume, so a resumed
// session negotiates exactly what the pipeline already expects (4-stem packing, host/protocol versions).
// encode is the X-Stems-Encode value, empty for plain packed PCM.
// The body is always the uploader's generation-gen reader that ends with ctx: net/http waits for the body's Read
// to return before RoundTrip reports a timeout or cancellation, and a Read parked on the uploader's condition
// variable would otherwise hold a silent or cancelled attempt until Engine sends more.
func newEngineRequest(ctx context.Context, endpoint, secret string, up *uploader, gen uint64, encode string) (*http.Request, error) {
	req, e := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(endpoint, "/")+"/v1/engine", io.NopCloser(up.readerForCtx(ctx, gen)))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Stems-Protocol", Protocol)
	req.Header.Set(FramingHeader, "2")
	req.Header.Set(PackedStemsHeader, "4")
	if v, ok := ctx.Value(versionsKey{}).(childVersions); ok {
		if v.hv != "" {
			req.Header.Set(HostVersionHeader, v.hv)
		}
		if v.pv != "" {
			req.Header.Set(ProtocolVersionHeader, v.pv)
		}
	}
	if encode != "" {
		req.Header.Set(EncodeHeader, encode)
	}
	if q := qualityFrom(ctx); q != nil && NormalizeQuality(q.Want) == QualityHigh {
		req.Header.Set(QualityHeader, QualityHigh) // #507: only sent to a renderer that listed high
	}
	req.Close = true
	return req, nil
}

// resumeLANWithoutAAC2 reconnects to the same LAN renderer in plain packed-PCM mode
// (Framing=2, no X-Stems-Encode) starting at pipe.returned, briefly retrying 503 while
// a single-slot enginex-stemsd finishes tearing down the cancelled aac2 worker.
func resumeLANWithoutAAC2(callerCtx context.Context, endpoint, secret string, pipe *pipeline, up *uploader, conn *atomic.Pointer[idleConn], stalled *atomic.Bool, stall, grace time.Duration) error {
	return resumeRenderer(callerCtx, endpoint, secret, pipe, up, conn, stalled, stall, grace, nil)
}

// resumeRenderer is resumeLANWithoutAAC2 that tells back, if any, when the renderer has taken the rest of the song.
func resumeRenderer(callerCtx context.Context, endpoint, secret string, pipe *pipeline, up *uploader, conn *atomic.Pointer[idleConn], stalled *atomic.Bool, stall, grace time.Duration, back func()) error {
	deadline := time.Now().Add(lanResumeBusyWait)
	// 107 P3: lanResumeHeaderTimeout is an absolute budget for the whole resume phase, busy (503) retries
	// included, not a per-request allowance.
	budget := time.Now().Add(lanResumeHeaderTimeout)
	for {
		if time.Until(budget) <= 0 {
			return fmt.Errorf("%w: LAN resume got no answer within %v", ErrUnavailable, lanResumeHeaderTimeout)
		}
		replay, gen, ok := pipe.prepareLANResume()
		if !ok {
			return errAACNotVerified
		}
		up.resume(gen, replay)

		rctx, rcancel := context.WithCancel(callerCtx)
		address, dial := wayTo(rctx, endpoint, secret)
		req, e := newEngineRequest(rctx, address, secret, up, gen, "")
		if e != nil {
			rcancel()
			return e
		}
		// What is left is read now, after the replay was prepared and queued: preparing takes the pipeline lock,
		// which an ordinary Engine block acknowledgement can hold for a while (107 round 2).
		left := time.Until(budget)
		if left <= 0 {
			rcancel()
			return fmt.Errorf("%w: LAN resume got no answer within %v", ErrUnavailable, lanResumeHeaderTimeout)
		}
		var answered atomic.Bool
		tr := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			// A renderer that hangs up before it answers: net/http reports that only once the upload's Read returns, and
			// that one waits for Engine to send more.
			ic := &idleConn{Conn: c, closed: func() {
				if !answered.Load() {
					rcancel()
				}
			}}
			conn.Store(ic)
			return ic, nil
		}, Proxy: nil, ForceAttemptHTTP2: false, ResponseHeaderTimeout: left, DisableCompression: true}
		var startupFired atomic.Bool
		startup := time.AfterFunc(left, func() {
			startupFired.Store(true)
			rcancel()
		})
		resp, e := tr.RoundTrip(req)
		answered.Store(e == nil)
		startup.Stop()
		if e != nil {
			rcancel()
			tr.CloseIdleConnections()
			if callerCtx.Err() == nil && startupFired.Load() {
				return fmt.Errorf("%w: %v", ErrUnavailable, e)
			}
			return fmt.Errorf("LAN resume connection: %w", e)
		}
		if resp.StatusCode == http.StatusServiceUnavailable && time.Now().Before(deadline) && callerCtx.Err() == nil {
			resp.Body.Close()
			rcancel()
			tr.CloseIdleConnections()
			select {
			case <-time.After(min(lanResumeBusyPoll, max(time.Until(budget), 0))):
				continue
			case <-callerCtx.Done():
				return callerCtx.Err()
			}
		}
		if resp.StatusCode != http.StatusOK {
			code := resp.StatusCode
			resp.Body.Close()
			rcancel()
			tr.CloseIdleConnections()
			return fmt.Errorf("LAN resume status %d", code)
		}
		if resp.Header.Get("X-Stems-Protocol") != Protocol || resp.Header.Get(FramingHeader) != "2" ||
			pipe.wantsPackedStems() != (resp.Header.Get(PackedStemsHeader) == "4") {
			resp.Body.Close()
			rcancel()
			tr.CloseIdleConnections()
			return errors.New("LAN resume protocol/framing mismatch")
		}
		if back != nil {
			back()
		}

		stalled.Store(false)
		if Fallback != nil {
			go watchStall(rctx, pipe, stall, stalled, rcancel)
		}
		late := make(chan struct{})
		go func() {
			select {
			case <-pipe.endedCh:
			case <-rctx.Done():
				return
			}
			t := time.NewTimer(grace)
			defer t.Stop()
			select {
			case <-t.C:
				close(late)
				rcancel()
			case <-rctx.Done():
			}
		}()

		e = readFramesWith(resp.Body, pipe, nil, nil)
		if e == nil {
			pipe.waitEnd(rctx, nil)
		}
		resp.Body.Close()
		rcancel()
		tr.CloseIdleConnections()
		if e == nil {
			e = pipe.Complete()
		}
		if e != nil {
			select {
			case <-late:
				if endGraceCancelled(e) && callerCtx.Err() == nil && pipe.EngineComplete() == nil {
					return nil
				}
			default:
			}
			return e
		}
		return nil
	}
}

// Return says what a deck does when its renderer is gone in the middle of a song: a computer that naps, Wi-Fi that drops out (#576).
type Return struct {
	// Wait is asked before every try, with how long the renderer has been gone; false: the deck separates the rest itself.
	Wait func(gone time.Duration) bool
	// Find looks for the renderer, which may have another address by now. Nil: it is where it was.
	Find func(ctx context.Context) (endpoint string, ok bool)
	// Every is the pause between two tries.
	Every time.Duration
	// Back is told when the song goes on. May be nil.
	Back func()
}

type returnKey struct{}

// WithReturn has a song wait for its renderer and go on there, from the first frame that had not come back. Without it the deck
// separates the rest itself at once: a song that begins well and ends in basic quality, and a computer's work for nothing.
func WithReturn(ctx context.Context, r *Return) context.Context {
	return context.WithValue(ctx, returnKey{}, r)
}

// comeBack waits for the renderer as long as Return allows and goes on there. It reports whether Engine has its whole song.
func comeBack(ctx context.Context, endpoint, secret string, pipe *pipeline, up *uploader, conn *atomic.Pointer[idleConn], stalled *atomic.Bool, stall, grace time.Duration, why error) bool {
	r, _ := ctx.Value(returnKey{}).(*Return)
	if r == nil || r.Wait == nil || !pipe.resumable() {
		return false
	}
	gone, done, said := time.Now(), int64(-1), false
	for {
		if at, _ := pipe.progress(); at > done { // it was back and worked: the waiting begins anew
			gone, done, said = time.Now(), at, false
		}
		if ctx.Err() != nil || pipe.failed() || up.cut(pipe) || !r.Wait(time.Since(gone)) {
			return false
		}
		if !said {
			said = true
			fmt.Fprintf(os.Stderr, "remote stems: the renderer is gone at frame %d (%v); waiting for it\n", done, why)
		}
		if r.Find != nil {
			if e, ok := r.Find(ctx); ok {
				endpoint = e
			}
		}
		stalled.Store(false)
		err := resumeRenderer(ctx, endpoint, secret, pipe, up, conn, stalled, stall, grace, r.Back)
		if err == nil {
			return true
		}
		why = err
		t := time.NewTimer(r.Every)
		select {
		case <-t.C:
		case <-ctx.Done():
		}
		t.Stop()
	}
}

// Fallback, when set, lets Proxy finish a render with the deck's own separator after the renderer failed or stalled
// mid-way (#197 round 4: a Stems job must never vanish); it runs once just before, and stemsproc puts the helper on
// the deck's background core there. Nil (renderers, tests): Proxy reports the failure as before.
var Fallback func()

// stallTimeout: a renderer that returns no stems for this long while it owes frames has stalled (#197 round 4). It
// matches the upload's write deadline, which ends the same wait when the renderer also stops taking the upload.
var stallTimeout = 30 * time.Second

// watchGreeting cancels the request when the worker has sent nothing of the Stems stream once d has passed. It sets
// fired so the caller can tell this from a caller cancel. It ends as soon as the worker is heard or ctx is done.
func watchGreeting(ctx context.Context, pipe *pipeline, d time.Duration, fired *atomic.Bool, cancel func()) {
	if pipe.workerHeard() {
		return
	}
	t := time.NewTimer(max(d, 0))
	defer t.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			if pipe.workerHeard() {
				return
			}
		case <-t.C:
			if pipe.workerHeard() {
				return
			}
			fired.Store(true)
			cancel()
			return
		}
	}
}

// watchStall cancels the request once the renderer has returned nothing for stallTimeout while it owes frames.
func watchStall(ctx context.Context, pipe *pipeline, stall time.Duration, stalled *atomic.Bool, cancel func()) {
	t := time.NewTicker(min(time.Second, stall/4))
	defer t.Stop()
	seen, since := int64(-1), time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if n, owes := pipe.progress(); n != seen || !owes {
				seen, since = n, now
			} else if now.Sub(since) >= stall {
				stalled.Store(true)
				cancel()
				return
			}
		}
	}
}

// endGrace is how long the renderer's end may come after Engine has every frame: as long as the hook waits for
// the last packets (se_wait_end_ms in tools/ui-mod/stems_encode.h), so neither cuts the other short.
var endGrace = 3 * time.Second

// uploadCause names what stopped the upload when it stopped first: the transport then closes the connection, and the
// reply's read only says "use of closed network connection", as in the first deck run with an 8 GB Mac (#197).
func uploadCause(e error, c *idleConn, up *uploader) error {
	if c != nil {
		if we := c.writeErr(); we != nil {
			return fmt.Errorf("%w (the upload stopped first: %v)", e, we)
		}
	}
	if ue := up.failure(); ue != nil {
		return fmt.Errorf("%w (the upload stopped first: %v)", e, ue)
	}
	return e
}

// endGraceCancelled reports whether e is what the helper's own cancel() after the end grace makes the response read
// return. The transport closes the connection, and the read in flight sees either the context's error or the
// closed connection, depending on which side of its read loop gets there first; both mean "we stopped waiting".
func endGraceCancelled(e error) bool {
	return errors.Is(e, context.Canceled) || errors.Is(e, net.ErrClosed)
}

// readFrames unwraps a framed reply into out. It returns as soon as the
// renderer's closing frame confirms a session that is complete on the wire,
// without waiting for the HTTP response to end.
func readFrames(body io.Reader, out io.Writer, sess *Session) error {
	return readFramesWith(body, out, sess, nil)
}

// readFramesWith also takes the renderer's 'A' frames (#197) when the session asked for them; without aac such a
// frame is as unknown as before.
func readFramesWith(body io.Reader, out io.Writer, sess *Session, aac func([]byte)) error {
	br := bufio.NewReaderSize(body, 64<<10)
	var head [5]byte
	var buf []byte
	for {
		if _, e := io.ReadFull(br, head[:]); e != nil {
			return fmt.Errorf("renderer stream ended early: %w", e)
		}
		n := binary.BigEndian.Uint32(head[1:])
		if n > maxFrame {
			return errors.New("renderer frame too large")
		}
		if cap(buf) < int(n) {
			buf = make([]byte, n)
		}
		buf = buf[:n]
		if _, e := io.ReadFull(br, buf); e != nil {
			return fmt.Errorf("renderer stream ended early: %w", e)
		}
		switch head[0] {
		case 'D':
			if sess != nil {
				sess.FeedOut(buf)
				if e := sess.Err(); e != nil {
					return e
				}
			}
			if w, e := out.Write(buf); e != nil || w != len(buf) {
				return cmp.Or(e, io.ErrShortWrite)
			}
		case 'A': // #197: a message for the hook; never in Engine's stream
			if aac == nil {
				return errors.New("renderer sent an unknown frame")
			}
			aac(buf)
		case 'E':
			if string(buf) != "ok" {
				return fmt.Errorf("remote renderer %s", buf)
			}
			if sess != nil {
				return sess.Complete()
			}
			return nil
		default:
			return errors.New("renderer sent an unknown frame")
		}
	}
}

type tap struct {
	r io.Reader
	f func([]byte)
}

func (t tap) Read(p []byte) (int, error) {
	n, e := t.r.Read(p)
	if n > 0 {
		t.f(p[:n])
	}
	return n, e
}

type frameWriter struct {
	w   io.Writer
	buf []byte
}

func (f *frameWriter) frame(kind byte, p []byte) error {
	if len(p) > maxFrame {
		return errors.New("stems: frame payload too large")
	}
	need := 5 + len(p)
	if cap(f.buf) < need {
		f.buf = make([]byte, need)
	}
	b := f.buf[:need]
	b[0] = kind
	binary.BigEndian.PutUint32(b[1:], uint32(len(p)))
	copy(b[5:], p)
	_, e := f.w.Write(b)
	return e
}

func (f *frameWriter) Write(p []byte) (int, error) {
	for done := 0; done < len(p); {
		n := min(len(p)-done, maxFrame)
		if e := f.frame('D', p[done:done+n]); e != nil {
			return done, e
		}
		done += n
	}
	return len(p), nil
}

// Enforce inactivity bounds even while an HTTP upload body remains open. The deadlines are
// minutes long, so they are refreshed once a second, not on every call.
type idleConn struct {
	net.Conn
	rd, wr time.Time // when each deadline was last set; Read and Write each run on one goroutine
	werr   atomic.Pointer[error]
	closed func() // told when the other side is gone; nil: nobody asks
}

// writeErr is the first write that failed, as a stalled renderer's 30 s write deadline.
func (c *idleConn) writeErr() error {
	if p := c.werr.Load(); p != nil {
		return *p
	}
	return nil
}

func (c *idleConn) Read(p []byte) (int, error) {
	if now := time.Now(); now.Sub(c.rd) >= time.Second {
		c.rd = now
		c.SetReadDeadline(now.Add(10 * time.Minute))
	}
	n, err := c.Conn.Read(p)
	if err != nil && c.closed != nil {
		c.closed()
	}
	return n, err
}
func (c *idleConn) Write(p []byte) (int, error) {
	if now := time.Now(); now.Sub(c.wr) >= time.Second {
		c.wr = now
		c.SetWriteDeadline(now.Add(uploadWriteIdle))
	}
	n, err := c.Conn.Write(p)
	if err != nil {
		c.werr.CompareAndSwap(nil, &err)
	}
	return n, err
}

// uploadWriteIdle bounds one write of the upload: a renderer that takes nothing for this long is given up.
var uploadWriteIdle = 30 * time.Second

// uploadBuffer bounds what the deck keeps for the network when the renderer is slow: about 20 s of packed audio.
const uploadBuffer = 4 << 20

var (
	// Engine's init header has uploadHeaderRead (provisional until timed on real
	// decks, #243). After it, every uploadProgressRead must bring in at least
	// uploadProgressFloor of its length in audio. The upload as a whole has no
	// bound of its own: the worker takes the next blocks only when it has
	// separated the last, so the upload lasts as long as the rendering, and a
	// 30-minute bound cut slow renderers on long tracks. The job has 6 hours.
	uploadHeaderRead   = 30 * time.Second
	uploadProgressRead = 5 * time.Minute
	uploadIdleRead     = 120 * time.Second
	uploadDrainRead    = 10 * time.Minute
)

const uploadProgressFloor = 0.1 // of real time

type idleBody struct {
	r          io.Reader
	c          *http.ResponseController
	tracker    UploadTracker
	timer      *time.Timer
	mu         sync.Mutex
	uploadDone bool
	stopped    bool
	inited     bool    // the init header has arrived
	pace       int     // #507: the session model's pace (4 for htdemucs_ft): its progress floor is divided by it
	audio      float64 // seconds of audio received
	mark       float64 // audio at the last progress check
}

func (b *idleBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	if b.stopped {
		b.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	if b.uploadDone {
		b.c.SetReadDeadline(time.Now().Add(uploadDrainRead))
	} else {
		b.c.SetReadDeadline(time.Now().Add(uploadIdleRead))
	}
	b.mu.Unlock()
	n, err := b.r.Read(p)
	if n > 0 {
		initialized := b.tracker.init
		complete := b.tracker.Feed(p[:n])
		b.mu.Lock()
		b.audio = b.tracker.Audio()
		if !b.stopped {
			if complete {
				b.uploadDone = true
				b.timer.Stop()
				b.c.SetReadDeadline(time.Now().Add(uploadDrainRead))
			} else if !initialized && b.tracker.init {
				b.inited = true
				b.timer.Reset(uploadProgressRead)
			}
		}
		b.mu.Unlock()
	}
	return n, err
}

func (b *idleBody) touchDrain() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.uploadDone && !b.stopped {
		b.c.SetReadDeadline(time.Now().Add(uploadDrainRead))
	}
}

// expire runs when the timer fires. Before the init header that is the end.
// After it the job goes on while audio keeps arriving: trickled bytes, empty
// or tiny blocks and a worker that stopped reading bring none.
func (b *idleBody) expire(cancel func()) {
	b.mu.Lock()
	keep := b.uploadDone || b.stopped // it fired as the upload ended
	if !keep && b.inited && b.audio-b.mark >= uploadProgressFloor/float64(max(1, b.pace))*uploadProgressRead.Seconds() {
		b.mark, keep = b.audio, true
		b.timer.Reset(uploadProgressRead)
	}
	b.mu.Unlock()
	if keep {
		return
	}
	cancel() // Also interrupts a blocked write to worker stdin.
	b.stop()
}

func (b *idleBody) stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		return
	}
	b.stopped = true
	b.c.SetReadDeadline(time.Now())
}

// Backend serves /v1/engine and /v1/stems/segment. An empty Secret serves LAN callers without a
// credential (a home renderer found by discovery); others are refused. A
// nonempty Secret is required from every caller.
type Backend struct {
	Secret string
	Worker []string
	Slot   chan struct{}
	Log    io.Writer
	Name   string // separator reported by /healthz: hpss (default) or htdemucs
	// Qualities: the Stems qualities an htdemucs renderer can render now (#507): nil or [standard], or
	// [standard high] when the htdemucs_ft weights are installed. Listed on /healthz; High is rendered only then.
	Qualities []string
	// MinFree: a session starts only with this much memory available (#197 round 3: an 8 GB Mac mini swapped and
	// stalled a render). Short of it the deck hears "busy" before any stems and renders elsewhere, complete. 0: off.
	MinFree uint64
	// Working is told that a song, or a piece of one that a deck is playing, begins; it returns what to call at its end (#576: a
	// computer that goes to sleep in the middle loses it). Nil: nobody wants to know.
	Working func() (done func())
	liveMu  sync.Mutex
	live    *liveSegmentManager
	songs   *songWork // whole songs (#548); nil: not offered
}
type flushWriter struct {
	w    http.ResponseWriter
	body *idleBody
}

// responseWriteIdle bounds one write of the stems to the deck: a deck that takes none for this long is given up.
var responseWriteIdle = 30 * time.Second

func (f *flushWriter) Write(p []byte) (int, error) {
	http.NewResponseController(f.w).SetWriteDeadline(time.Now().Add(responseWriteIdle))
	f.body.touchDrain()
	n, e := f.w.Write(p)
	if e == nil {
		e = http.NewResponseController(f.w).Flush()
	}
	return n, e
}
func (b *Backend) qualities() []string {
	if len(b.Qualities) == 0 {
		return []string{QualityStandard}
	}
	return b.Qualities
}

func (b *Backend) renderMemoryOK(w http.ResponseWriter, model string) bool {
	if !b.memoryOK(model) {
		http.Error(w, "renderer busy: low memory", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (b *Backend) memoryOK(model string) bool {
	need := b.MinFree
	if model == ModelHigh {
		need += need / 2 // #507: htdemucs_ft peaked near 3 GB where htdemucs takes 1.9 GB
	}
	if need > 0 {
		if free, known := availableMemory(); known && free < need {
			if b.Log != nil {
				fmt.Fprintf(b.Log, "renderer busy: %.2f GB of memory free, a render needs %.2f GB\n", float64(free)/(1<<30),
					float64(need)/(1<<30))
			}
			return false
		}
	}
	return true
}

func (b *Backend) working() func() {
	if b.Working == nil {
		return func() {}
	}
	return b.Working()
}

func (b *Backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if b.Secret == "" {
		if !lanIP(ip) {
			http.Error(w, "LAN only", http.StatusForbidden)
			return
		}
	} else if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+b.Secret)) != 1 {
		// A configured credential applies to every caller, LAN or not.
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method == "GET" && r.URL.Path == StreamPath {
		StreamHandler(b).ServeHTTP(w, r)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/healthz" {
		w.Header().Set(StreamHeader, "1")
		name, separator := cmp.Or(b.Name, "hpss"), "spectral-hpss-approximation"
		if name != "hpss" {
			separator = name
		}
		device, _ := os.Hostname()
		w.Header().Set("Content-Type", "application/json")
		h := map[string]any{"ok": true, "protocol": Protocol, "separator": separator,
			"backend": name, "device": device, "sessions": cap(b.Slot), "busy": b.slotsBusy(),
			"aac2": true, "encode": []string{EncodeAAC2, EncodeAAC},
			"realtime": b.Name != "" && b.Name != "hpss", "realtime_protocol": liveProtocol}
		if b.Name == Neural {
			h["quality"], h["quality_protocol"] = b.qualities(), QualityProtocol
		}
		if a := b.SongAbility(); a != nil {
			h["songs"] = a
		}
		json.NewEncoder(w).Encode(h)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/v1/stems/segment" {
		b.serveLiveSegment(w, r)
		return
	}
	if r.Method == "POST" && r.URL.Path == SongPath {
		b.serveSong(w, r)
		return
	}
	if r.Method != "POST" || r.URL.Path != "/v1/engine" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("X-Stems-Protocol") != Protocol {
		http.Error(w, "protocol required", 400)
		return
	}
	release, ok := b.takeSlot(r.Context())
	if !ok {
		http.Error(w, "renderer busy", http.StatusServiceUnavailable)
		return
	}
	defer release()
	model := ""
	if b.Name == Neural {
		model = sessionModel(r.Header.Get(QualityHeader), b.qualities())
	}
	if !b.renderMemoryOK(w, model) {
		return
	}
	defer b.working()()
	if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
		http.Error(w, "full duplex required", 500)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.Worker[0], b.Worker[1:]...)
	configureWorkerCmd(cmd)
	stdin, e := cmd.StdinPipe()
	if e != nil {
		http.Error(w, "worker pipe", 500)
		return
	}
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		stdin.Close()
		http.Error(w, "worker pipe", 500)
		return
	}
	cmd.Stderr = b.Log
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Stems-Protocol", Protocol)
	w.Header().Set("Connection", "close")
	w.Header().Set("Trailer", "X-Stems-Status")
	framing := r.Header.Get(FramingHeader)
	framed := framing == "1" || framing == "2"
	if framed {
		w.Header().Set(FramingHeader, framing)
	}
	// #197: the deck asked for Engine's encode too; the worker sends it when it can (engine_aac.py).
	var extraEnv []string
	pace := 1
	enc := r.Header.Get(EncodeHeader)
	aac := framing == "2" && (enc == EncodeAAC || enc == EncodeAAC2)
	if aac {
		w.Header().Set(EncodeHeader, enc)
		mode := "1"
		if enc == EncodeAAC2 {
			mode = "2"
		}
		extraEnv = append(extraEnv, "ENGINEX_STEMS_AAC="+mode)
	}
	allStems := framing == "2" && b.Name == OfficialEngine && r.Header.Get(PackedStemsHeader) == "4"
	if allStems {
		w.Header().Set(PackedStemsHeader, "4")
		extraEnv = append(extraEnv, "ENGINEX_STEMS_PACKED_STEMS=4")
	}
	if hv := cleanVersion(r.Header.Get(HostVersionHeader)); hv != "" {
		extraEnv = append(extraEnv, "ENGINEX_STEMS_HV="+hv)
	}
	if pv := cleanVersion(r.Header.Get(ProtocolVersionHeader)); pv != "" {
		extraEnv = append(extraEnv, "ENGINEX_STEMS_PV="+pv)
	}
	if b.Name == Neural {
		// #507: every htdemucs session names its model, so a worker-wide STEMS_DEMUCS_MODEL never overrides what the
		// deck asked for (exec keeps the last value of a repeated variable).
		extraEnv = append(extraEnv, "STEMS_DEMUCS_MODEL="+model)
		w.Header().Set(ModelHeader, model)
		pace = modelPace(model)
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	if e = cmd.Start(); e != nil {
		stdin.Close()
		http.Error(w, "worker unavailable", 500)
		return
	}
	w.WriteHeader(200)
	http.NewResponseController(w).Flush()
	// A body error must terminate the worker; a normal EOF is how Engine ends a session.
	done := make(chan error, 1)
	body := &idleBody{r: r.Body, c: http.NewResponseController(w), tracker: UploadTracker{Packed: framing == "2"}, pace: pace}
	body.timer = time.AfterFunc(uploadHeaderRead, func() { body.expire(cancel) })
	defer body.timer.Stop()
	go func() {
		var dst io.Writer = stdin
		if framing == "2" {
			dst = newUnpackWriter(stdin)
		}
		_, err := io.Copy(dst, body)
		stdin.Close()
		if err != nil {
			cancel()
		}
		done <- err
	}()
	var dst io.Writer = &flushWriter{w: w, body: body}
	var fw *frameWriter
	if framed {
		fw = &frameWriter{w: dst}
		dst = fw
	}
	if framing == "2" {
		pw := newPackWriter(dst)
		pw.allStems = allStems
		if aac {
			pw.aac = func(m []byte) error { return fw.frame('A', m) }
			pw.allowNoPCM = enc == EncodeAAC2
		}
		dst = pw
	}
	_, copyErr := io.Copy(dst, stdout)
	if copyErr != nil {
		cancel()
	}
	e = cmd.Wait()
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(responseWriteIdle))
	status := "failed"
	if e == nil && copyErr == nil {
		status = "ok"
	}
	if framed {
		(&frameWriter{w: &flushWriter{w: w}}).frame('E', []byte(status))
	}
	w.Header().Set("X-Stems-Status", status)
	cancel()
	body.stop()
	<-done
	r.Body.Close()
	if e != nil && b.Log != nil {
		var ne net.Error
		if copyErr != nil && (errors.Is(copyErr, os.ErrDeadlineExceeded) || errors.As(copyErr, &ne) && ne.Timeout()) {
			// #197 round 4: this server's own write deadline: the deck took none of the stems for that long.
			fmt.Fprintf(b.Log, "renderer session ended: the deck took no stems for %v, so the worker was stopped\n", responseWriteIdle)
		} else if copyErr != nil || r.Context().Err() != nil {
			// The deck went first (it may have finished the render with Engine's own encode) and this server stopped
			// the worker: nothing else killed it (#197 round 3: "signal: killed" was read as an out-of-memory kill).
			fmt.Fprintln(b.Log, "renderer session ended: the deck closed the connection, so the worker was stopped")
		} else {
			fmt.Fprintln(b.Log, "renderer session failed:", e)
		}
	}
}
