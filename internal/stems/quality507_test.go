package stems

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// #507: the Stems quality protocol, renderer and deck sides, old and new on each end.

// envWorker records the session's STEMS_DEMUCS_MODEL, then answers Engine like worker.py: one block, then the end.
func envWorker(t *testing.T) ([]string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "model")
	return []string{"/bin/sh", "-c", `printf '%s' "${STEMS_DEMUCS_MODEL-unset}" > "$0"
printf 'session=FFFFFFFFFFFFFFFF\n\n'
while IFS= read -r l && [ -n "$l" ]; do :; done
printf 'preparing=ready\n\npreparing=ready\nnumReturnChannels=4\n\n'
while IFS= read -r l && [ -n "$l" ]; do :; done
dd bs=16 count=1 >/dev/null 2>&1
printf 'returnFrames=4\n\n'
dd if=/dev/zero bs=64 count=1 2>/dev/null
while IFS= read -r l && [ -n "$l" ]; do :; done
printf 'returnFrames=0\n\n'
`, path}, path
}

const engine507 = "numChannels=1\nsampleRate=44100\nmaxBlockSize=4\n\naction=block\nnumSamples=4\n\n"

func engineSession507() []byte {
	return append(append([]byte(engine507), make([]byte, 16)...), "action=done\n\n"...)
}

// render507 runs one deck session through Proxy against h and returns the deck's quality choice afterwards.
func render507(t *testing.T, h http.Handler, want string) *QualityChoice {
	t.Helper()
	s := httptest.NewServer(h)
	defer s.Close()
	choice := &QualityChoice{Want: want}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err := Proxy(WithQuality(ctx, choice), s.URL, secret, bytes.NewReader(engineSession507()), &out); err != nil {
		t.Fatalf("render: %v", err)
	}
	var seen Session
	seen.FeedIn(engineSession507())
	seen.FeedOut(out.Bytes())
	if err := seen.Complete(); err != nil || seen.FramesOut != 4 {
		t.Fatalf("Engine's session: %v, %d frames", err, seen.FramesOut)
	}
	return choice
}

func readModel(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A new deck and a new renderer: High is rendered only when the deck asks for it and the renderer has it installed.
func TestQualityNewDeckNewRenderer(t *testing.T) {
	t.Setenv("STEMS_DEMUCS_MODEL", "htdemucs_ft") // a worker-wide setting never overrides what the deck asked for
	for _, c := range []struct {
		name      string
		qualities []string
		want      string
		model     string
	}{
		{"high asked and installed", []string{QualityStandard, QualityHigh}, QualityHigh, ModelHigh},
		{"standard asked", []string{QualityStandard, QualityHigh}, "", ModelStandard},
		{"high asked, not installed", []string{QualityStandard}, QualityHigh, ModelStandard},
		{"high asked, nothing probed", nil, QualityHigh, ModelStandard},
	} {
		t.Run(c.name, func(t *testing.T) {
			worker, path := envWorker(t)
			b := &Backend{Secret: secret, Worker: worker, Slot: make(chan struct{}, 1), Name: Neural, Qualities: c.qualities}
			got := render507(t, b, c.want)
			if got.Model != c.model || readModel(t, path) != c.model {
				t.Fatalf("deck heard %q, worker ran %q; want %q", got.Model, readModel(t, path), c.model)
			}
		})
	}
}

// An older deck sends no quality header: a new renderer renders Standard.
func TestQualityOldDeckNewRenderer(t *testing.T) {
	worker, path := envWorker(t)
	b := &Backend{Secret: secret, Worker: worker, Slot: make(chan struct{}, 1), Name: Neural, Qualities: []string{QualityStandard, QualityHigh}}
	s := httptest.NewServer(b)
	defer s.Close()
	// Proxy without WithQuality is what every older deck sends.
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := Proxy(ctx, s.URL, secret, bytes.NewReader(engineSession507()), &out); err != nil {
		t.Fatal(err)
	}
	if got := readModel(t, path); got != ModelStandard {
		t.Fatalf("worker ran %q for an older deck", got)
	}
}

// oldRenderer plays a renderer from before #507: it ignores the quality header and names no model.
type oldRenderer struct {
	b     *Backend
	asked atomic.Value
}

type dropModelHeader struct{ http.ResponseWriter }

func (d dropModelHeader) WriteHeader(code int) {
	d.ResponseWriter.Header().Del(ModelHeader)
	d.ResponseWriter.WriteHeader(code)
}
func (d dropModelHeader) Unwrap() http.ResponseWriter { return d.ResponseWriter }

func (o *oldRenderer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.asked.Store(r.Header.Get(QualityHeader))
	r.Header.Del(QualityHeader)
	o.b.ServeHTTP(dropModelHeader{w}, r)
}

// A new deck asking an older renderer for High (it could not have listed it, but even so): the session runs as
// before, Standard, and the deck keeps its standard limits (no model named).
func TestQualityNewDeckOldRenderer(t *testing.T) {
	worker, _ := envWorker(t)
	old := &oldRenderer{b: &Backend{Secret: secret, Worker: worker, Slot: make(chan struct{}, 1)}}
	got := render507(t, old, QualityHigh)
	if got.Model != "" {
		t.Fatalf("an older renderer named model %q", got.Model)
	}
	if old.asked.Load() != QualityHigh {
		t.Fatalf("the deck sent X-Stems-Quality %q", old.asked.Load())
	}
}

func TestQualityRequestHeaderOnlyForHigh(t *testing.T) {
	p := newPipeline(io.Discard)
	defer p.close()
	up := newUploader(strings.NewReader(""), p, 1<<10)
	defer up.stop()
	for _, c := range []struct {
		ctx  context.Context
		want string
	}{
		{context.Background(), ""},
		{WithQuality(context.Background(), &QualityChoice{}), ""},
		{WithQuality(context.Background(), &QualityChoice{Want: "standard"}), ""},
		{WithQuality(context.Background(), &QualityChoice{Want: "HIGH"}), QualityHigh},
	} {
		req, err := newEngineRequest(c.ctx, "http://192.168.1.2:17890", secret, up, 1, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := req.Header.Get(QualityHeader); got != c.want {
			t.Fatalf("X-Stems-Quality = %q, want %q", got, c.want)
		}
	}
}

func TestQualityHealthzVersioned(t *testing.T) {
	get := func(b *Backend) map[string]any {
		s := httptest.NewServer(b)
		defer s.Close()
		req, _ := http.NewRequest("GET", s.URL+"/healthz", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var h map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := get(&Backend{Secret: secret, Slot: make(chan struct{}, 1), Name: Neural, Qualities: []string{QualityStandard, QualityHigh}})
	if q, _ := h["quality"].([]any); len(q) != 2 || q[1] != QualityHigh || h["quality_protocol"] != float64(QualityProtocol) {
		t.Fatalf("htdemucs healthz: %v", h)
	}
	h = get(&Backend{Secret: secret, Slot: make(chan struct{}, 1), Name: Neural})
	if q, _ := h["quality"].([]any); len(q) != 1 || q[0] != QualityStandard {
		t.Fatalf("htdemucs healthz without a probe: %v", h)
	}
	for _, name := range []string{"", "hpss", OfficialEngine} {
		if h := get(&Backend{Secret: secret, Slot: make(chan struct{}, 1), Name: name}); h["quality"] != nil || h["quality_protocol"] != nil {
			t.Fatalf("%q healthz lists qualities: %v", name, h)
		}
	}
}

func TestQualityOfferParsing(t *testing.T) {
	for _, c := range []struct {
		list     []string
		protocol int
		want     []string
	}{
		{nil, 0, nil},
		{[]string{"standard", "high"}, 0, nil}, // a list without the version is not trusted
		{[]string{"standard", "high"}, 1, []string{"standard", "high"}},
		{[]string{"high", "ultra", "high"}, 2, []string{"high"}},
	} {
		if got := offeredQualities(c.list, c.protocol); !slices.Equal(got, c.want) {
			t.Fatalf("offeredQualities(%v, %d) = %v, want %v", c.list, c.protocol, got, c.want)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":true,"protocol":"` + Protocol + `","backend":"htdemucs","quality":["standard","high"],"quality_protocol":1}`))
	}))
	defer srv.Close()
	o, err := Client{Endpoint: srv.URL, Secret: secret}.Probe(context.Background())
	if err != nil || !o.HighQuality || o.QualityProtocol != 1 {
		t.Fatalf("Probe = %+v, %v", o, err)
	}
	if NormalizeQuality(" High ") != QualityHigh || NormalizeQuality("ultra") != QualityStandard || NormalizeQuality("") != QualityStandard {
		t.Fatal("NormalizeQuality")
	}
	if cleanModel("htdemucs_ft") != "htdemucs_ft" || cleanModel("ht\ndemucs") != "" || cleanModel(strings.Repeat("a", 40)) != strings.Repeat("a", 32) {
		t.Fatal("cleanModel")
	}
}

// The deck's stall bound follows the model the renderer named: a High render that takes longer than the standard
// bound per window but keeps delivering is not handed to the deck's own separator; a Standard one that slow is.
func TestQualityStallBoundFollowsTheModel(t *testing.T) {
	old := stallTimeout
	stallTimeout = 300 * time.Millisecond
	t.Cleanup(func() { stallTimeout = old })
	t.Setenv("STEMS_TEST_BLOCK_TIME", "550ms") // each window takes this long before its stems come back
	t.Setenv("STEMS_TEST_MODE", "")
	run := func(want string) (int32, error) {
		var guarded atomic.Int32
		oldFallback := Fallback
		Fallback = func() { guarded.Add(1) }
		defer func() { Fallback = oldFallback }()
		b := &Backend{Secret: secret, Worker: []string{os.Args[0], "-test.run=^TestProtocolWorker$", "--", "protocol-worker"},
			Slot: make(chan struct{}, 1), Name: Neural, Qualities: []string{QualityStandard, QualityHigh}}
		s := httptest.NewServer(b)
		defer s.Close()
		engine, _ := fallbackEngine(3)
		in, send := io.Pipe()
		defer send.Close()
		go send.Write(engine)
		var out syncBuffer
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := Proxy(WithQuality(ctx, &QualityChoice{Want: want}), s.URL, secret, in, &out)
		var seen Session
		seen.FeedIn(engine)
		seen.FeedOut(out.Bytes())
		if err == nil {
			err = seen.Complete()
		}
		return guarded.Load(), err
	}
	if n, err := run(QualityHigh); err != nil || n != 0 {
		t.Fatalf("High render, still delivering: fallback ran %d times, err %v", n, err)
	}
	if n, err := run(""); err != nil || n != 1 {
		t.Fatalf("Standard render that slow: fallback ran %d times, err %v (the bound is the model's, not fixed)", n, err)
	}
}

func TestQualityPace(t *testing.T) {
	if paced(30*time.Second, ModelHigh) != 2*time.Minute || paced(30*time.Second, ModelStandard) != 30*time.Second || paced(30*time.Second, "") != 30*time.Second {
		t.Fatal("paced")
	}
	if sessionModel("high", []string{"standard", "high"}) != ModelHigh || sessionModel("high", []string{"standard"}) != ModelStandard ||
		sessionModel("", []string{"standard", "high"}) != ModelStandard {
		t.Fatal("sessionModel")
	}
}
