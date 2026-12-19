package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// stallingWriter is the analyzer handler's side of a connection whose reader has stopped reading. It accepts
// `accept` bytes, then every further write blocks, as a socket write does once the peer's buffer is full, until the
// connection's write deadline passes (then it fails like a socket write does) or the test ends.
type stallingWriter struct {
	mu       sync.Mutex
	hdr      http.Header
	codes    []int
	accepted bytes.Buffer
	attempts [][]byte // every Write after the reader stopped reading
	accept   int
	deadline time.Time
	ended    chan struct{}
}

func newStallingWriter(accept int) *stallingWriter {
	return &stallingWriter{hdr: http.Header{}, accept: accept, ended: make(chan struct{})}
}

func (w *stallingWriter) Header() http.Header { return w.hdr }

func (w *stallingWriter) WriteHeader(code int) {
	w.mu.Lock()
	w.codes = append(w.codes, code)
	w.mu.Unlock()
}

func (w *stallingWriter) SetWriteDeadline(t time.Time) error {
	w.mu.Lock()
	w.deadline = t
	w.mu.Unlock()
	return nil
}

func (w *stallingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if room := w.accept - w.accepted.Len(); room >= len(p) {
		w.accepted.Write(p)
		w.mu.Unlock()
		return len(p), nil
	}
	w.attempts = append(w.attempts, append([]byte(nil), p...))
	w.mu.Unlock()
	for {
		w.mu.Lock()
		dl := w.deadline
		w.mu.Unlock()
		if !dl.IsZero() && !time.Now().Before(dl) {
			return 0, os.ErrDeadlineExceeded
		}
		select {
		case <-w.ended:
			return 0, syscall.EPIPE
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (w *stallingWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.attempts) > 0 {
		return syscall.EPIPE
	}
	return nil
}

func (w *stallingWriter) Flush() { _ = w.FlushError() }

// serveDirect runs the analyzer handler on w the way net/http does, and reports what it panicked with (net/http
// turns http.ErrAbortHandler into a closed connection).
func serveDirect(h *analyzerSocketHarness, w http.ResponseWriter, req map[string]any, stream bool) (done chan any) {
	b, _ := json.Marshal(req)
	r := httptest.NewRequest(http.MethodPost, AnalyzerTrackRoute, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	if stream {
		r.Header.Set(analyzerStreamHeader, analyzerStreamValue)
	}
	done = make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		h.ui.serveAnalyzerTrack(w, r)
	}()
	return done
}

func (h *analyzerSocketHarness) slotHeld() int {
	h.ui.analyzerMu.Lock()
	svc := h.ui.analyzer
	h.ui.analyzerMu.Unlock()
	if svc == nil {
		h.t.Fatal("analyzer service not running")
	}
	return len(svc.sem)
}

// A client that stops reading must not keep the one analysis slot: the reply is written under a write deadline,
// so the handler gives the slot back shortly after the analysis deadline even if nothing is ever read. The
// handler used to block in the write for as long as the reader stayed silent, with the slot held.
func TestAnalyzerStalledReaderFreesTheSlotAfterTheDeadline(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "stall.wav")
	writeBarredWAV(t, file, 6)
	lib := filepath.Join(h.root, "Engine Library")
	const timeout = 3 * time.Second
	req := map[string]any{"library": lib, "path": file, "source": "engine-load", "format": "wav", "timeout_ms": timeout.Milliseconds()}
	for _, tc := range []struct {
		name   string
		stream bool
		accept int
	}{
		{"v1 reader reads nothing", false, 0},
		{"v1.1 reader stops after the first bytes", true, 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newStallingWriter(tc.accept)
			start := time.Now()
			done := serveDirect(h, w, req, tc.stream)
			// The deadline, the one-second write grace, and room for a slow build host.
			limit := timeout + time.Second + 2*time.Second
			select {
			case p := <-done:
				if p != nil && p != http.ErrAbortHandler {
					t.Fatalf("handler panicked: %v", p)
				}
			case <-time.After(limit):
				close(w.ended) // let the stuck handler finish before the test ends
				<-done
				t.Fatalf("a reader that stopped reading held the analysis slot %v after the request began (deadline %v)", time.Since(start).Round(time.Millisecond), timeout)
			}
			if held := h.slotHeld(); held != 0 {
				t.Fatalf("the slot is still held after the handler returned")
			}
			w.mu.Lock()
			stalled := len(w.attempts)
			w.mu.Unlock()
			if stalled == 0 {
				t.Fatal("test input: the handler never wrote past what the reader accepted, so nothing stalled")
			}
			t.Logf("handler returned after %v, statuses %v", time.Since(start).Round(time.Millisecond), w.codes)
		})
	}
}

// failingStreamWriter accepts the first `okWrites` writes of a v1.1 stream, then fails every write as a socket
// whose peer has gone does, and records what the handler still tried to send.
type failingStreamWriter struct {
	mu       sync.Mutex
	hdr      http.Header
	codes    []int
	okWrites int
	writes   int
	body     bytes.Buffer
	failedAt []byte   // the write that failed first
	after    [][]byte // writes attempted after that
}

func (w *failingStreamWriter) Header() http.Header { return w.hdr }
func (w *failingStreamWriter) WriteHeader(code int) {
	w.mu.Lock()
	w.codes = append(w.codes, code)
	w.mu.Unlock()
}
func (w *failingStreamWriter) SetWriteDeadline(time.Time) error { return nil }
func (w *failingStreamWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writes++
	if w.writes <= w.okWrites {
		w.body.Write(p)
		return len(p), nil
	}
	if w.failedAt == nil {
		w.failedAt = append([]byte(nil), p...)
	} else {
		w.after = append(w.after, append([]byte(nil), p...))
	}
	return 0, syscall.EPIPE
}
func (w *failingStreamWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failedAt != nil {
		return syscall.EPIPE
	}
	return nil
}
func (w *failingStreamWriter) Flush() { _ = w.FlushError() }

// A v1.1 stream that fails after its first binary record is closed, never finished with a JSON error: the JSON
// would arrive after the records, inside a 200 stream the client is parsing as records.
func TestAnalyzerStreamFailureClosesTheStreamWithoutJSON(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "broken-stream.wav")
	writeBarredWAV(t, file, 24)
	lib := filepath.Join(h.root, "Engine Library")
	req := map[string]any{"library": lib, "path": file, "source": "engine-load", "format": "wav", "timeout_ms": 19000}
	// One record is two writes (the 5-byte frame head, then the payload): the first record goes out, the next fails.
	w := &failingStreamWriter{hdr: http.Header{}, okWrites: 2}
	var p any
	select {
	case p = <-serveDirect(h, w, req, true):
	case <-time.After(30 * time.Second):
		t.Fatal("the handler did not return")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.body.Len() < 5 || w.body.Bytes()[4] != 1 {
		t.Fatalf("test input: the stream did not start with an overview record (%d bytes)", w.body.Len())
	}
	if len(w.failedAt) != 5 || w.failedAt[4] != 1 {
		t.Fatalf("test input: the failing write is not the frame head of a second overview record: %x", w.failedAt)
	}
	for _, b := range w.after {
		if bytes.Contains(b, []byte(`"error"`)) {
			t.Fatalf("a JSON error was written after the binary records: %q", b)
		}
	}
	if len(w.codes) != 1 || w.codes[0] != http.StatusOK {
		t.Fatalf("status writes %v, want the one 200 of the stream", w.codes)
	}
	if p != http.ErrAbortHandler {
		t.Fatalf("the broken stream was not closed (handler ended with %v): its client would wait for a final record", p)
	}
	if held := h.slotHeld(); held != 0 {
		t.Fatal("the slot is still held after the stream was closed")
	}
}
