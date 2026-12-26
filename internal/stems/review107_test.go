package stems

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Review 107 (lane C+E, GPT-6.2) findings, as regression tests.

// TestProxyShortRenderWithFinalReplyFallsBackToTheDeck (P1): a renderer that answered one block of 40, then padded
// the rest with empty replies and its final zero reply and exited 0, must not leave Engine with a short render
// marked complete. The final reply while frames are owed is a failure, so the deck's separator takes the rest and
// Engine gets every frame. On 76834a23 Engine got the 1024 frames and its final reply and the session was
// reported complete without the fallback.
func TestProxyShortRenderWithFinalReplyFallsBackToTheDeck(t *testing.T) {
	tail := "sleep 1\ni=0\nwhile [ $i -le 41 ]; do printf 'returnFrames=0\\n\\n'; i=$((i+1)); done\nexit 0\n"
	fallbackRun(t, fallbackWorker(true, tail), 40, fallbackBlock)
}

// TestProxyWorkerThatNeverSpeaksFallsBackAtStartupTimeout (P2): the backend flushes HTTP 200 before it reads the
// worker's stdout, so a worker that never greets must be bounded by the startup timeout, not only the stall
// watchdog (30 s, and only while frames are owed). The deck's separator then finishes the session.
func TestProxyWorkerThatNeverSpeaksFallsBackAtStartupTimeout(t *testing.T) {
	prev := startupTimeout
	startupTimeout = 400 * time.Millisecond
	t.Cleanup(func() { startupTimeout = prev })
	fallbackRun(t, []string{"/bin/sh", "-c", "exec cat >/dev/null"}, 8, 0)
}

// TestProxyWorkerThatNeverSpeaksErrsUnavailableWithoutFallback (P2): with no deck fallback the same worker ends
// the attempt with ErrUnavailable at the startup timeout instead of running until the caller cancels.
func TestProxyWorkerThatNeverSpeaksErrsUnavailableWithoutFallback(t *testing.T) {
	prev := startupTimeout
	startupTimeout = 300 * time.Millisecond
	t.Cleanup(func() { startupTimeout = prev })
	s := httptest.NewServer(&Backend{Secret: secret, Worker: []string{"/bin/sh", "-c", "exec cat >/dev/null"}, Slot: make(chan struct{}, 1)})
	defer s.Close()
	engine, _ := fallbackEngine(2)
	in, send := io.Pipe()
	defer send.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Proxy(ctx, s.URL, secret, in, io.Discard) }()
	go send.Write(engine)
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("Proxy err=%v, want ErrUnavailable", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a worker that never greets held the attempt past the startup timeout")
	}
}

// r2Lookahead is a healthy renderer's stream for two input blocks of four frames at two channels (eight return
// planes): the replies are 0,4,0,4,0, the sequence the project's own mock native child emits with lookahead. Every
// native sample is a nonzero marker, so a frame the deck separated on itself (zeros for a zero input) shows.
func r2Lookahead() (source, wire []byte, marker func(plane, frame int) float32) {
	marker = func(plane, frame int) float32 { return 0.03515625 * float32(1+plane) / 8 * float32(1+frame/4) }
	source = []byte("numChannels=2\nsampleRate=44100\nmaxBlockSize=4\n\n")
	for i := 0; i < 2; i++ {
		source = append(source, "action=block\nnumSamples=4\n\n"...)
		source = append(source, make([]byte, 32)...)
	}
	source = append(source, "action=done\n\n"...)
	wire = []byte("preparing=initialising\nsession=CAFEBABE12345678\n\npreparing=started\n\npreparing=done\nnumReturnChannels=8\n\nreturnFrames=0\n\n")
	for b := 0; b < 2; b++ {
		wire = append(wire, "returnFrames=4\n\n"...)
		for pl := 0; pl < 8; pl++ {
			for k := 0; k < 4; k++ {
				wire = append(wire, f32s([]float32{marker(pl, 4*b+k)})...)
			}
		}
		wire = append(wire, "returnFrames=0\n\n"...)
	}
	return
}

// TestPipelineLookaheadZeroTicksAreNotTheFinalReply (107 round 2, P1): replies 0,4,0,4,0 for two blocks of four
// are eight genuine frames. The third reply is an ordinary lookahead tick with four frames still owed; deciding
// "final" from the reply count alone sent the last four frames to the deck's separator. Fragmented, and the whole
// stream in one write. The last zero, with every frame back, is the final reply.
func TestPipelineLookaheadZeroTicksAreNotTheFinalReply(t *testing.T) {
	source, wire, marker := r2Lookahead()
	for _, coalesced := range []bool{false, true} {
		t.Run(fmt.Sprintf("coalesced=%v", coalesced), func(t *testing.T) {
			var out bytes.Buffer
			p := newPipeline(&out)
			p.unpacked()
			if _, err := p.fromEngine(source); err != nil {
				t.Fatal(err)
			}
			chunks := [][]byte{wire}
			if !coalesced {
				chunks = nil
				for i := 0; i < len(wire); i += 7 { // splits headers and payloads anywhere
					chunks = append(chunks, wire[i:min(i+7, len(wire))])
				}
			}
			for _, c := range chunks {
				if _, err := p.Write(c); err != nil {
					t.Fatalf("a healthy lookahead render was refused: %v", err)
				}
			}
			if err := p.Complete(); err != nil {
				t.Fatalf("complete: %v", err)
			}
			if p.local != nil {
				t.Fatal("the deck's separator took over a healthy render")
			}
			head := bytes.Index(out.Bytes(), []byte("numReturnChannels=8\n\n")) + len("numReturnChannels=8\n\n")
			streams, _, last := engineReplies(t, out.Bytes()[head:], 8, 4)
			if last != 0 || len(streams[0]) != 8 {
				t.Fatalf("Engine got %d of 8 frames (last reply %d)", len(streams[0]), last)
			}
			for pl := 0; pl < 8; pl++ {
				for k := 0; k < 8; k++ {
					if d := math.Abs(float64(streams[pl][k] - marker(pl, k))); d > 1e-3 {
						t.Fatalf("plane %d frame %d: %v, the renderer sent %v", pl, k, streams[pl][k], marker(pl, k))
					}
				}
			}
		})
	}
}

// TestProxyLookaheadRenderStaysRemote (107 round 2, P1): the same healthy stream through Proxy, as separate D
// frames and as one coalesced D frame. No local fallback, all eight frames native, one final reply.
func TestProxyLookaheadRenderStaysRemote(t *testing.T) {
	source, wire, marker := r2Lookahead()
	for _, coalesced := range []bool{false, true} {
		t.Run(fmt.Sprintf("coalesced=%v", coalesced), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.NewResponseController(w).EnableFullDuplex()
				w.Header().Set("X-Stems-Protocol", Protocol)
				w.Header().Set(FramingHeader, "2")
				w.Header().Set(PackedStemsHeader, "4")
				w.WriteHeader(200)
				http.NewResponseController(w).Flush()
				io.Copy(io.Discard, r.Body)
				fw := frameWriter{&flushWriter{w: w}}
				var joined bytes.Buffer
				var dest io.Writer = fw
				if coalesced {
					dest = &joined
				}
				pw := newPackWriter(dest)
				pw.allStems = true
				if _, e := pw.Write(wire); e != nil {
					t.Error(e)
					return
				}
				if coalesced {
					fw.Write(joined.Bytes())
				}
				fw.frame('E', []byte("ok"))
			}))
			defer srv.Close()
			var fallbacks atomic.Int32
			old := Fallback
			Fallback = func() { fallbacks.Add(1) }
			defer func() { Fallback = old }()
			var out bytes.Buffer
			err := Proxy(context.Background(), srv.URL, "", bytes.NewReader(source), &out)
			var s Session
			s.FeedIn(source)
			s.FeedOut(out.Bytes())
			if err != nil || s.Complete() != nil || fallbacks.Load() != 0 {
				t.Fatalf("Proxy=%v Session.Complete=%v fallbacks=%d: a healthy renderer must stay the selected renderer", err, s.Complete(), fallbacks.Load())
			}
			head := bytes.Index(out.Bytes(), []byte("numReturnChannels=8\n\n")) + len("numReturnChannels=8\n\n")
			streams, _, last := engineReplies(t, out.Bytes()[head:], 8, 4)
			if last != 0 || len(streams[0]) != 8 {
				t.Fatalf("Engine got %d of 8 frames (last reply %d)", len(streams[0]), last)
			}
			for pl := 0; pl < 8; pl++ {
				for k := 0; k < 8; k++ {
					if d := math.Abs(float64(streams[pl][k] - marker(pl, k))); d > 1e-3 {
						t.Fatalf("plane %d frame %d: %v, the renderer sent %v", pl, k, streams[pl][k], marker(pl, k))
					}
				}
			}
		})
	}
}

// r2SlowOutput blocks Engine's output once, as an ordinary block acknowledgement does while the pipeline lock is
// held; the resume replay waits for it.
type r2SlowOutput struct {
	slow     atomic.Bool
	entered  chan struct{}
	released chan struct{}
}

func (o *r2SlowOutput) Write(b []byte) (int, error) {
	if o.slow.CompareAndSwap(true, false) {
		close(o.entered)
		<-o.released
	}
	return len(b), nil
}

// TestLANResumeHeaderBudgetCountsReplayPreparation (107 round 2, P3): lanResumeHeaderTimeout is absolute. The first
// resume attempt gets 503 and, while the retry prepares its replay, an ordinary Engine block acknowledgement holds
// the pipeline lock for 300 ms (released before the 450 ms deadline). The second request must get only what is
// left, not the full allowance measured before the preparation: 674-683 ms in review, 450 ms is the bound.
func TestLANResumeHeaderBudgetCountsReplayPreparation(t *testing.T) {
	h, b, pol := lanResumeHeaderTimeout, lanResumeBusyWait, lanResumeBusyPoll
	lanResumeHeaderTimeout, lanResumeBusyWait, lanResumeBusyPoll = 450*time.Millisecond, time.Second, 70*time.Millisecond
	defer func() { lanResumeHeaderTimeout, lanResumeBusyWait, lanResumeBusyPoll = h, b, pol }()
	out := &r2SlowOutput{entered: make(chan struct{}), released: make(chan struct{})}
	block := append([]byte("action=block\nnumSamples=4\n\n"), make([]byte, 16)...)
	p := newPipeline(out)
	if _, e := p.fromEngine([]byte("numChannels=1\nsampleRate=44100\nmaxBlockSize=4\n\n")); e != nil {
		t.Fatal(e)
	}
	if _, e := p.Write([]byte("preparing=ready\nnumReturnChannels=4\n\n")); e != nil {
		t.Fatal(e)
	}
	if _, e := p.fromEngine(block); e != nil {
		t.Fatal(e)
	}
	var reqs atomic.Int32
	release := make(chan struct{})
	var firstAt atomic.Int64
	clock := time.Now()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).EnableFullDuplex()
		if reqs.Add(1) == 1 {
			firstAt.Store(time.Since(clock).Nanoseconds())
			out.slow.Store(true)
			go func() { _, _ = p.fromEngine(block) }()
			<-out.entered
			time.AfterFunc(300*time.Millisecond, func() { close(out.released) })
			w.WriteHeader(503)
			_ = http.NewResponseController(w).Flush()
			return
		}
		<-release
	}))
	defer s.Close()
	defer close(release)
	r, w := io.Pipe()
	defer w.Close()
	u := newUploader(r, p, uploadBuffer)
	defer u.stop()
	var conn atomic.Pointer[idleConn]
	var stalled atomic.Bool
	ctx, can := context.WithTimeout(context.Background(), 2*time.Second)
	defer can()
	e := resumeLANWithoutAAC2(ctx, s.URL, "", p, u, &conn, &stalled, time.Second, 3*time.Second)
	elapsed := time.Since(clock) - time.Duration(firstAt.Load())
	t.Logf("resume ended after %s from the first request, err=%v", elapsed, e)
	if !errors.Is(e, ErrUnavailable) || reqs.Load() != 2 {
		t.Fatalf("fixture did not exercise both attempts: err=%v requests=%d", e, reqs.Load())
	}
	if elapsed > 540*time.Millisecond {
		t.Fatalf("the resume outlived its absolute 450 ms budget by %s", elapsed-lanResumeHeaderTimeout)
	}
}
