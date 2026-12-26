package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/gorilla/websocket"
)

const (
	testStemsToken = "internal-token-abcdefghijklmnopqrstuvwxyz"
	testGreeting   = "session=FFFFFFFFFFFFFFFF\n\n"
)

// TestStemsWorker is re-executed as the renderer worker subprocess.
func TestStemsWorker(t *testing.T) {
	if os.Args[len(os.Args)-1] != "relay-stems-worker" {
		return
	}
	os.Stdout.Write([]byte(testGreeting))
	p := make([]byte, 4)
	if _, err := io.ReadFull(os.Stdin, p); err != nil {
		os.Exit(2)
	}
	os.Stdout.Write(bytes.ToUpper(p))
	os.Exit(0)
}

// stemsFixture is deck client -> relay -> enginex-stemsd -> worker.
type stemsFixture struct {
	relay   *httptest.Server
	backend *stems.Backend
	srv     *server
}

func newStemsFixture(t *testing.T, worker []string) *stemsFixture {
	t.Helper()
	b := &stems.Backend{Secret: testStemsToken, Worker: worker, Slot: make(chan struct{}, 1)}
	backend := httptest.NewServer(b)
	t.Cleanup(backend.Close)
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(testStemsToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t)
	target, err := parseStemsTarget(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.stems = newStemsProxy(target, tokenFile)
	relay := httptest.NewServer(s.routes())
	t.Cleanup(relay.Close)
	return &stemsFixture{relay: relay, backend: b, srv: s}
}

func echoWorker() []string {
	return []string{os.Args[0], "-test.run=^TestStemsWorker$", "--", "relay-stems-worker"}
}

func waitSlotFree(t *testing.T, b *stems.Backend) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for len(b.Slot) != 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(b.Slot) != 0 {
		t.Fatal("renderer slot still held")
	}
}

// shellProtocolWorker speaks worker.py's dialect for a session with no audio.
var shellProtocolWorker = []string{"/bin/sh", "-c", `printf 'session=FFFFFFFFFFFFFFFF\n\n'
while read l && [ -n "$l" ]; do :; done
printf 'preparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n'
while read l && [ -n "$l" ]; do :; done
printf 'returnFrames=0\n\n'`}

// The deck's real client must get the greeting while its upload is still open,
// then the closing frame, through both URL prefixes, without the upload ending.
func TestStemsRelayFullDuplex(t *testing.T) {
	f := newStemsFixture(t, shellProtocolWorker)
	for i, base := range []string{f.relay.URL, f.relay.URL + "/enginex/"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		in, send := io.Pipe()
		out, receive := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := stems.Proxy(ctx, base, defaultPassword, in, receive)
			receive.CloseWithError(err)
			done <- err
		}()
		greeting := make([]byte, len(testGreeting))
		if _, err := io.ReadFull(out, greeting); err != nil {
			cancel()
			t.Fatalf("%d: greeting: %v", i, err)
		}
		if string(greeting) != testGreeting {
			t.Fatalf("%d: greeting %q", i, greeting)
		}
		// Upload stays open after done: the closing frame must still end the session.
		send.Write([]byte("numChannels=2\nsampleRate=44100\nmaxBlockSize=1024\n\naction=done\n\n"))
		tail, err := io.ReadAll(out)
		if want := "preparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\nreturnFrames=0\n\n"; err != nil || string(tail) != want {
			t.Fatalf("%d: tail %q %v", i, tail, err)
		}
		if err := <-done; err != nil {
			t.Fatalf("%d: proxy: %v", i, err)
		}
		send.Close()
		cancel()
		waitSlotFree(t, f.backend)
	}
}

func TestStemsRelayAuthentication(t *testing.T) {
	f := newStemsFixture(t, echoWorker())
	post := func(path string, hdr map[string]string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("POST", f.relay.URL+path, strings.NewReader(""))
		req.Header.Set("X-Stems-Protocol", stemsProtocol)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp
	}
	for _, c := range []struct {
		name, path string
		hdr        map[string]string
	}{
		{"none", "/v1/engine", nil},
		{"wrong bearer", "/v1/engine", map[string]string{"Authorization": "Bearer nope"}},
		// The deck's password is not the daemon token and vice versa.
		{"internal token", "/v1/engine", map[string]string{"Authorization": "Bearer " + testStemsToken}},
		// Passwords in URLs end up in proxy logs; only headers count here.
		{"query key", "/v1/engine?key=" + url.QueryEscape(defaultPassword), nil},
	} {
		if resp := post(c.path, c.hdr); resp.StatusCode != 401 {
			t.Errorf("%s: %d, want 401", c.name, resp.StatusCode)
		}
	}
	// A busy renderer is reported as such, which also proves both header
	// forms passed authentication and reached the backend.
	f.backend.Slot <- struct{}{}
	for _, hdr := range []map[string]string{
		{"Authorization": "Bearer " + defaultPassword},
		{"X-Deemix-Password": defaultPassword},
	} {
		if resp := post("/v1/engine", hdr); resp.StatusCode != 503 {
			t.Errorf("%v: %d, want 503 busy", hdr, resp.StatusCode)
		}
	}
	<-f.backend.Slot
	// Missing protocol header never takes a renderer slot.
	req, _ := http.NewRequest("POST", f.relay.URL+"/v1/engine", nil)
	req.Header.Set("X-Deemix-Password", defaultPassword)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("no protocol: %d, want 400", resp.StatusCode)
	}
	// Repeated failures lock the client out, even with the right password.
	for i := 0; i < failMax; i++ {
		post("/v1/engine", map[string]string{"Authorization": "Bearer wrong"})
	}
	if resp := post("/v1/engine", map[string]string{"Authorization": "Bearer " + defaultPassword}); resp.StatusCode != 429 {
		t.Errorf("after failures: %d, want 429", resp.StatusCode)
	}
}

func TestStemsRelayHealth(t *testing.T) {
	f := newStemsFixture(t, echoWorker())
	get := func(hdr map[string]string) (int, string) {
		req, _ := http.NewRequest("GET", f.relay.URL+"/healthz/stems", nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := get(nil); code != 401 {
		t.Errorf("unauthenticated health: %d", code)
	}
	code, body := get(map[string]string{"X-Deemix-Password": defaultPassword})
	if code != 200 || !strings.Contains(body, `"protocol":"engine-5.0.4"`) {
		t.Errorf("health: %d %s", code, body)
	}
	// Wrong internal token: the daemon refuses and the relay says so.
	os.WriteFile(f.srv.stems.tokenFile, []byte("some-other-token-0123456789abcdef"), 0o600)
	code, body = get(map[string]string{"X-Deemix-Password": defaultPassword})
	if code != 502 || !strings.Contains(body, "401") {
		t.Errorf("rejected token health: %d %s", code, body)
	}
	if strings.Contains(body, testStemsToken) {
		t.Error("health response leaked the internal token")
	}
}

func TestStemsRelayBackendRejectsToken(t *testing.T) {
	f := newStemsFixture(t, echoWorker())
	os.WriteFile(f.srv.stems.tokenFile, []byte("some-other-token-0123456789abcdef"), 0o600)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := stems.Proxy(ctx, f.relay.URL, defaultPassword, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("want backend status 502, got %v", err)
	}
}

func TestStemsRelayWorkerFailurePropagates(t *testing.T) {
	f := newStemsFixture(t, []string{"/bin/sh", "-c", "printf broken; exit 1"})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err := stems.Proxy(ctx, f.relay.URL, defaultPassword, strings.NewReader(""), &out); err == nil {
		t.Fatal("worker failure was reported as success through the relay")
	}
	waitSlotFree(t, f.backend)
}

// A deck that disappears mid-session must free the renderer, even when the
// worker would otherwise run on regardless of its input.
func TestStemsRelayDisconnectKillsWorker(t *testing.T) {
	f := newStemsFixture(t, []string{"/bin/sh", "-c", "printf 'session=1\\n\\n'; exec sleep 60"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in, send := io.Pipe()
	defer send.Close()
	out, receive := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := stems.Proxy(ctx, f.relay.URL, defaultPassword, in, receive)
		receive.CloseWithError(err)
		done <- err
	}()
	greeting := make([]byte, 11)
	if _, err := io.ReadFull(out, greeting); err != nil || string(greeting) != "session=1\n\n" {
		t.Fatalf("greeting %q %v", greeting, err)
	}
	cancel()
	out.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("client did not cancel")
	}
	waitSlotFree(t, f.backend)
}

func TestStemsRelayBackendDown(t *testing.T) {
	s := newTestServer(t)
	target, _ := parseStemsTarget("127.0.0.1:1")
	s.stems = newStemsProxy(target, "")
	h := s.routes()
	w := do(h, "GET", "/healthz/stems", "", map[string]string{"X-Deemix-Password": defaultPassword})
	if w.Code != 502 {
		t.Errorf("health with backend down: %d %s", w.Code, w.Body)
	}
	// Full duplex needs a real connection, not a ResponseRecorder.
	relay := httptest.NewServer(h)
	defer relay.Close()
	req, _ := http.NewRequest("POST", relay.URL+"/v1/engine", strings.NewReader(""))
	req.Header.Set("X-Deemix-Password", defaultPassword)
	req.Header.Set("X-Stems-Protocol", stemsProtocol)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Errorf("engine with backend down: %d", resp.StatusCode)
	}
	// Without a backend configured at all the route still answers cleanly.
	s.stems = nil
	if w := do(h, "GET", "/healthz/stems", "", map[string]string{"X-Deemix-Password": defaultPassword}); w.Code != 503 {
		t.Errorf("unconfigured: %d", w.Code)
	}
}

// The deck's credentials stay at the relay; the daemon sees only its token,
// or none when the token file is absent.
func TestStemsRelayForwardsOnlyInternalToken(t *testing.T) {
	seen := make(chan http.Header, 2)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer backend.Close()
	s := newTestServer(t)
	target, _ := parseStemsTarget(backend.URL)
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	os.WriteFile(tokenFile, []byte("  "+testStemsToken+"\n"), 0o600)
	s.stems = newStemsProxy(target, tokenFile)
	h := s.routes()
	if w := do(h, "GET", "/healthz/stems", "", map[string]string{"X-Deemix-Password": defaultPassword}); w.Code != 200 {
		t.Fatalf("health: %d %s", w.Code, w.Body)
	}
	hdr := <-seen
	if got := hdr.Get("Authorization"); got != "Bearer "+testStemsToken {
		t.Errorf("forwarded Authorization %q", got)
	}
	if hdr.Get("X-Deemix-Password") != "" {
		t.Error("console password forwarded to the daemon")
	}
	s.stems.tokenFile = filepath.Join(dir, "missing")
	if w := do(h, "GET", "/healthz/stems", "", map[string]string{"Authorization": "Bearer " + defaultPassword}); w.Code != 200 {
		t.Fatalf("health without token: %d %s", w.Code, w.Body)
	}
	if hdr := <-seen; hdr.Get("Authorization") != "" {
		t.Errorf("missing token file still sent %q", hdr.Get("Authorization"))
	}
}

func TestParseStemsTarget(t *testing.T) {
	for in, want := range map[string]string{
		"127.0.0.1:6596":                  "http://127.0.0.1:6596",
		"127.0.0.1:6596/v1/engine":        "http://127.0.0.1:6596",
		"http://192.168.6.104:6596/":      "http://192.168.6.104:6596",
		"https://stems.example/base/":     "https://stems.example/base",
		"http://[::1]:6596/v1/engine?x=1": "http://[::1]:6596",
	} {
		u, err := parseStemsTarget(in)
		if err != nil || u.String() != want {
			t.Errorf("%q: %v %v, want %s", in, u, err, want)
		}
	}
	for _, bad := range []string{"", "ftp://h:1", "http://user:pw@h:1", "http://"} {
		if _, err := parseStemsTarget(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestDefaultStemsTokenFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	if got := defaultStemsTokenFile(); got != stemsTokenFile {
		t.Errorf("no credential: %s", got)
	}
	os.WriteFile(filepath.Join(dir, stemsCredential), []byte("x"), 0o600)
	if got := defaultStemsTokenFile(); got != filepath.Join(dir, stemsCredential) {
		t.Errorf("with credential: %s", got)
	}
}

func TestStemsRelaySlowRenderAfterDoneDoesNotTimeoutUpload(t *testing.T) {
	prev := stemsIdleRead
	stemsIdleRead = 80 * time.Millisecond
	t.Cleanup(func() { stemsIdleRead = prev })

	slowWorker := []string{"/bin/sh", "-c", `
printf 'session=FFFFFFFFFFFFFFFF\n\n'
while IFS= read -r l && [ -n "$l" ]; do :; done
printf 'preparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n'
while IFS= read -r l && [ -n "$l" ]; do :; done
dd bs=32 count=1 >/dev/null 2>&1
while IFS= read -r l; do
  [ "$l" = "action=done" ] && break
done
while IFS= read -r l && [ -n "$l" ]; do :; done
sleep 0.25
printf 'returnFrames=4\n\n'
dd if=/dev/zero bs=128 count=1 2>/dev/null
printf 'returnFrames=0\n\n'
`}
	f := newStemsFixture(t, slowWorker)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	in, send := io.Pipe()
	defer send.Close()
	go func() { <-ctx.Done(); send.CloseWithError(ctx.Err()) }()
	out, receive := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := stems.Proxy(ctx, f.relay.URL, defaultPassword, in, receive)
		receive.CloseWithError(err)
		done <- err
	}()
	greeting := make([]byte, len(testGreeting))
	if _, err := io.ReadFull(out, greeting); err != nil {
		t.Fatalf("greeting: %v", err)
	}
	blk := append([]byte("numChannels=2\nsampleRate=44100\nmaxBlockSize=1024\n\naction=block\nnumSamples=4\n\n"), make([]byte, 4*2*4)...)
	send.Write(append(blk, []byte("action=done\n\n")...))
	// Upload stays open without EOF while the worker renders past stemsIdleRead.
	_, _ = io.ReadAll(out)
	if err := <-done; err != nil {
		t.Fatalf("relay timed out open upload after action=done: %v", err)
	}
	waitSlotFree(t, f.backend)
}

func TestRelayForwardsOfficialStemsHeaders(t *testing.T) {
	var gotPacked, gotHV, gotPV string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPacked = r.Header.Get(stems.PackedStemsHeader)
		gotHV = r.Header.Get(stems.HostVersionHeader)
		gotPV = r.Header.Get(stems.ProtocolVersionHeader)
		w.Header().Set("X-Stems-Protocol", stemsProtocol)
		w.Header().Set(stems.PackedStemsHeader, "4")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(testStemsToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t)
	target, err := parseStemsTarget(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.stems = newStemsProxy(target, tokenFile)
	relay := httptest.NewServer(s.routes())
	defer relay.Close()

	req, err := http.NewRequest(http.MethodPost, relay.URL+"/v1/engine", strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+defaultPassword)
	req.Header.Set("X-Stems-Protocol", stemsProtocol)
	req.Header.Set("X-Stems-Framing", "2")
	req.Header.Set(stems.PackedStemsHeader, "4")
	req.Header.Set(stems.HostVersionHeader, "1.0.0")
	req.Header.Set(stems.ProtocolVersionHeader, "1.6.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if gotPacked != "4" || gotHV != "1.0.0" || gotPV != "1.6.0" {
		t.Fatalf("upstream headers = (packed=%q hv=%q pv=%q), want (4, 1.0.0, 1.6.0)", gotPacked, gotHV, gotPV)
	}
	if resp.Header.Get(stems.PackedStemsHeader) != "4" {
		t.Fatalf("downstream %s = %q, want 4", stems.PackedStemsHeader, resp.Header.Get(stems.PackedStemsHeader))
	}
}

// #507: a server renderer behind the relay gets the deck's Stems quality, and the deck hears the model it rendered
// with; /healthz/stems already passes the renderer's own answer (with its quality list) through.
func TestRelayForwardsStemsQualityAndModel(t *testing.T) {
	var gotQuality string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Write([]byte(`{"ok":true,"backend":"htdemucs","quality":["standard","high"],"quality_protocol":1}`))
			return
		}
		gotQuality = r.Header.Get(stems.QualityHeader)
		w.Header().Set("X-Stems-Protocol", stemsProtocol)
		w.Header().Set(stems.ModelHeader, stems.ModelHigh)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(testStemsToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t)
	target, err := parseStemsTarget(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.stems = newStemsProxy(target, tokenFile)
	relay := httptest.NewServer(s.routes())
	defer relay.Close()
	offer, err := stems.Client{Endpoint: relay.URL, Secret: defaultPassword}.Probe(context.Background())
	if err != nil || !offer.HighQuality {
		t.Fatalf("probe through the relay: %+v %v", offer, err)
	}
	req, _ := http.NewRequest(http.MethodPost, relay.URL+"/v1/engine", strings.NewReader(""))
	req.Header.Set("Authorization", "Bearer "+defaultPassword)
	req.Header.Set("X-Stems-Protocol", stemsProtocol)
	req.Header.Set(stems.QualityHeader, stems.QualityHigh)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || gotQuality != stems.QualityHigh || resp.Header.Get(stems.ModelHeader) != stems.ModelHigh {
		t.Fatalf("status %d, upstream quality %q, downstream model %q", resp.StatusCode, gotQuality, resp.Header.Get(stems.ModelHeader))
	}
}

// Stub only the renderer: exercise the relay's real routes and HTTP transport.
func segmentRelay(t *testing.T, render http.HandlerFunc) *server {
	t.Helper()
	upstream := httptest.NewServer(render)
	t.Cleanup(upstream.Close)
	target, err := parseStemsTarget(upstream.URL + "/render/v1/engine")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(testStemsToken+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t)
	s.stems = newStemsProxy(target, file)
	return s
}

func TestStemsRelaySegmentAuthAndErrors(t *testing.T) {
	var calls atomic.Int32
	s := segmentRelay(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.RequestURI() != "/render/v1/stems/segment" || r.ContentLength != 4 {
			t.Errorf("unexpected upstream request: %s length %d", r.URL.RequestURI(), r.ContentLength)
		}
		if r.Header.Get("Authorization") != "Bearer "+testStemsToken {
			http.Error(w, testStemsToken, 401)
			return
		}
		http.Error(w, "busy", 503)
	})
	h := s.routes()
	check := func(headers map[string]string, want int) {
		t.Helper()
		w := do(h, "POST", "/v1/stems/segment?key="+url.QueryEscape(defaultPassword), "EXLS", headers)
		if w.Code != want || strings.Contains(w.Body.String(), testStemsToken) {
			t.Fatalf("segment status %d, want %d without backend credentials", w.Code, want)
		}
	}
	check(nil, 401)
	check(map[string]string{"Authorization": "Bearer " + testStemsToken}, 401)
	auth := map[string]string{"Authorization": "Bearer " + defaultPassword}
	check(auth, 503)
	if err := os.WriteFile(s.stems.tokenFile, []byte("rotated"), 0600); err != nil {
		t.Fatal(err)
	}
	check(auth, 502) // internal token rejected, not a bad console password
	s.stems.tokenFile = t.TempDir()
	check(auth, 502) // unreadable token: no unauthenticated retry
	s.stems = nil
	check(auth, 503)
	if calls.Load() != 2 {
		t.Fatalf("backend calls = %d, want 2", calls.Load())
	}
}

func TestStemsRelaySegmentStreaming(t *testing.T) {
	// Neither sender finishes until the far end receives its first bytes.
	headerSeen, replySeen := make(chan struct{}), make(chan struct{})
	const pcm, planes = "\x00\x80\x01\xff", "\x7f\x00\xff\x02"
	s := segmentRelay(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.RequestURI() != "/render/v1/stems/segment" ||
			r.Header.Get("Content-Type") != "application/octet-stream" ||
			r.Header.Get("Authorization") != "Bearer "+testStemsToken ||
			r.Header.Get("X-Deemix-Password") != "" || r.Header.Get("Cookie") != "" {
			t.Error("wrong segment destination, content type or credentials")
		}
		var magic [4]byte
		if _, err := io.ReadFull(r.Body, magic[:]); err != nil || string(magic[:]) != "EXLS" {
			t.Errorf("request prefix: %x, %v", magic, err)
			return
		}
		close(headerSeen)
		if b, err := io.ReadAll(r.Body); err != nil || string(b) != pcm {
			t.Errorf("request tail: %x, %v", b, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Set-Cookie", "private")
		io.WriteString(w, "EXLR")
		w.(http.Flusher).Flush()
		select {
		case <-replySeen:
			io.WriteString(w, planes)
		case <-r.Context().Done():
		}
	})
	relay := httptest.NewServer(s.routes())
	defer relay.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	in, send := io.Pipe()
	defer in.Close()
	go func() {
		defer send.Close()
		io.WriteString(send, "EXLS")
		select {
		case <-headerSeen:
			io.WriteString(send, pcm)
		case <-ctx.Done():
		}
	}()
	req, _ := http.NewRequestWithContext(ctx, "POST", relay.URL+"/enginex/v1/stems/segment?target=ignored", in)
	req.Header.Set("X-Deemix-Password", defaultPassword)
	req.Header.Set("Cookie", "client=private")
	resp, err := relay.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/octet-stream" || resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("unexpected segment response (status %d)", resp.StatusCode)
	}
	var magic [4]byte
	if _, err := io.ReadFull(resp.Body, magic[:]); err != nil || string(magic[:]) != "EXLR" {
		t.Fatalf("response prefix: %x, %v", magic, err)
	}
	close(replySeen)
	if b, err := io.ReadAll(resp.Body); err != nil || string(b) != planes {
		t.Fatalf("response tail: %x, %v", b, err)
	}
}

func TestStemsRelaySegmentCancellation(t *testing.T) {
	// A scrub cancels a queued render before the worker sends any headers.
	started, canceled := make(chan struct{}), make(chan struct{})
	s := segmentRelay(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-time.After(10 * time.Second):
			t.Error("backend still waiting after deck canceled")
		}
	})
	relay := httptest.NewServer(s.routes())
	defer relay.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", relay.URL+"/v1/stems/segment", strings.NewReader("EXLS"))
	req.Header.Set("Authorization", "Bearer "+defaultPassword)
	go func() {
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
	}()
	if resp, err := relay.Client().Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("unexpected response %d", resp.StatusCode)
	} else if ctx.Err() != context.Canceled {
		t.Fatalf("expected deck cancellation: %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("deck cancellation did not reach backend")
	}
}

func TestStemsRelaySegmentShortReply(t *testing.T) {
	s := segmentRelay(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "EXLR")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // dropped connection, no final chunk
	})
	relay := httptest.NewServer(s.routes())
	defer relay.Close()
	req, _ := http.NewRequest("POST", relay.URL+"/v1/stems/segment", strings.NewReader("EXLS"))
	req.Header.Set("Authorization", "Bearer "+defaultPassword)
	resp, err := relay.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(b) != "EXLR" || err == nil {
		t.Fatalf("upstream truncation lost: %d, %q, %v", resp.StatusCode, b, err)
	}
}

func TestStemsRelaySegmentRejectsOversizedBody(t *testing.T) {
	var calls atomic.Int32
	s := segmentRelay(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "should not be reached", 500)
	})
	h := s.routes()
	req := httptest.NewRequest("POST", "/v1/stems/segment", strings.NewReader("EXLS"))
	req.ContentLength = stemsSegmentMaxBody + 1
	req.Header.Set("Authorization", "Bearer "+defaultPassword)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge || calls.Load() != 0 {
		t.Fatalf("oversized segment status=%d calls=%d, want 413/0", w.Code, calls.Load())
	}
}

// Cloudflare holds an ordinary request back until it is complete, also in front of this relay (its own Quick Tunnel): a session passes inside a WebSocket,
// with the same password at the door and on the request inside, and both sides talk while the upload is open.
func TestStemsRelaySessionInsideAWebSocket(t *testing.T) {
	f := newStemsFixture(t, shellProtocolWorker)
	at := "ws" + strings.TrimPrefix(f.relay.URL, "http") + "/enginex" + stems.StreamPath
	if _, resp, err := websocket.DefaultDialer.Dial(at, http.Header{"Authorization": {"Bearer wrong"}}); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without the password: %+v %v", resp, err)
	}
	open := func() (say func(string), hear func(until string) string) {
		ws, _, err := websocket.DefaultDialer.Dial(at, http.Header{"Authorization": {"Bearer " + defaultPassword}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		var got string
		return func(s string) {
				if err := ws.WriteMessage(websocket.BinaryMessage, []byte(s)); err != nil {
					t.Fatal(err)
				}
			}, func(until string) string {
				for !strings.Contains(got, until) {
					_, b, err := ws.ReadMessage()
					if err != nil {
						t.Fatalf("waiting for %q after %q: %v", until, got, err)
					}
					got += string(b)
				}
				return got
			}
	}
	say, hear := open()
	say("GET /healthz/stems HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
	if got := hear("}"); !strings.HasPrefix(got, "HTTP/1.1 401 ") {
		t.Fatalf("inside, without the password: %s", got)
	}
	say, hear = open()
	say("GET /healthz/stems HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer " + defaultPassword + "\r\nConnection: close\r\n\r\n")
	if got := hear("}"); !strings.HasPrefix(got, "HTTP/1.1 200 ") || !strings.Contains(got, stems.StreamHeader+": 1") {
		t.Fatalf("the relay does not say that it has the way: %s", got)
	}
	say, hear = open()
	chunk := func(s string) { say(fmt.Sprintf("%x\r\n%s\r\n", len(s), s)) }
	say("POST /v1/engine HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer " + defaultPassword + "\r\nX-Stems-Protocol: " + stems.Protocol +
		"\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n")
	hear(strings.TrimSpace(testGreeting)) // while the upload is open
	chunk("numChannels=2\nsampleRate=44100\nmaxBlockSize=1024\n\n")
	hear("numReturnChannels=8")
	chunk("action=done\n\n")
	hear("returnFrames=0")
	say("0\r\n\r\n")
	waitSlotFree(t, f.backend)
}
