package stems

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Deliberately uses only the pre-live API so this check also runs on the parent.
func TestLiveBackendRouteAndHealth(t *testing.T) {
	for _, name := range []string{"", "hpss", Neural, OfficialEngine} {
		t.Run("backend_"+name, func(t *testing.T) {
			b := &Backend{Name: name, Slot: make(chan struct{}, 1)}
			r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			r.RemoteAddr = "127.0.0.1:7000"
			w := httptest.NewRecorder()
			b.ServeHTTP(w, r)
			var h struct {
				Realtime         *bool `json:"realtime"`
				RealtimeProtocol int   `json:"realtime_protocol"`
				Protocol         string
				AAC2             bool
			}
			capable := name != "" && name != "hpss"
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &h) != nil || h.Realtime == nil || *h.Realtime != capable || h.RealtimeProtocol != 1 || h.Protocol != Protocol || !h.AAC2 {
				t.Errorf("unexpected health (%d): %s", w.Code, w.Body)
			}
			r = httptest.NewRequest(http.MethodPost, "/v1/stems/segment", bytes.NewReader([]byte("short")))
			r.RemoteAddr = "192.168.1.2:7000"
			w = httptest.NewRecorder()
			b.ServeHTTP(w, r)
			want := http.StatusBadRequest
			if !capable {
				want = http.StatusNotImplemented
			}
			if w.Code != want {
				t.Errorf("short request: got %d, want %d", w.Code, want)
			}
		})
	}
}

func TestLiveBackendDiscovery(t *testing.T) {
	ctx := context.Background()
	b := &Backend{Name: Neural, Slot: make(chan struct{}, 1)}
	srv := httptest.NewServer(b)
	defer srv.Close()
	c := Client{Endpoint: srv.URL}
	offer, err := c.Probe(ctx)
	if err != nil || !offer.AAC2 || !offer.Realtime || offer.RealtimeProtocol != 1 || offer.Backend != Neural {
		t.Fatalf("direct offer: %+v %v", offer, err)
	}
	st, ok := ProbeLAN(ctx, &LANState{Endpoint: srv.URL}, time.Second)
	if !ok || !st.Online || !st.Realtime || st.RealtimeProtocol != 1 || !st.AAC2 {
		t.Fatalf("LAN health: %+v", st)
	}

	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz/stems" {
			t.Errorf("unexpected probe %q", r.URL.Path)
		}
		io.WriteString(w, `{"ok":true,"backend":"htdemucs"}`)
	}))
	defer old.Close()
	offer, err = (Client{Endpoint: old.URL}).Probe(ctx)
	if err != nil || offer.Realtime || offer.RealtimeProtocol != 0 || offer.Backend != Neural {
		t.Fatalf("old relay: %+v %v", offer, err)
	}

	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	lifetime, stop := context.WithCancel(ctx)
	defer stop()
	go Announce(lifetime, pc, Beacon{Port: 17890, Backend: Neural})
	conn, err := net.Dial("udp4", pc.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err = io.WriteString(conn, discoverProbe); err != nil {
		t.Fatal(err)
	}
	var msg [1500]byte
	n, err := conn.Read(msg[:])
	var got Beacon
	if err != nil || json.Unmarshal(msg[:n], &got) != nil || !got.Realtime || got.RealtimeProtocol != 1 || got.Service != beaconService || got.Version != 2 {
		t.Fatalf("discovery: %+v %v", got, err)
	}
}

func liveFixture(generation uint64) LiveSegmentRequest {
	return LiveSegmentRequest{Generation: generation, StartFrame: 1, TotalFrames: 4, SampleRate: 44100, Channels: 2,
		PadLeft: 1, PadRight: 1, CoreFrames: 2, PCM: []int16{-7, 7, -32768, 1234, 32767, -1234, -9, 9}}
}

func liveFrame(t *testing.T, gen uint64) []byte {
	t.Helper()
	buf, err := EncodeLiveSegmentRequest(liveFixture(gen))
	if err != nil {
		t.Fatal(err)
	}
	return buf
}

func livePost(ctx context.Context, b *Backend, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(ctx, "POST", "/v1/stems/segment", bytes.NewReader(body))
	r.RemoteAddr = "127.0.0.1:7000"
	w := httptest.NewRecorder()
	b.ServeHTTP(w, r)
	return w
}

func TestLiveBackendAuthAndMemory(t *testing.T) {
	frame := liveFrame(t, 1)
	old := availableMemory
	defer func() { availableMemory = old }()
	availableMemory = func() (uint64, bool) { return 1, true }
	for _, tc := range []struct {
		ip, credential, auth string
		want                 int
	}{
		{"203.0.113.1", "", "", 403},
		{"127.0.0.1", "fixture", "", 401},
		{"127.0.0.1", "fixture", "Bearer wrong", 401},
		{"203.0.113.1", "fixture", "Bearer fixture", 503},
		{"192.168.1.2", "", "", 503},
	} {
		b := &Backend{Secret: tc.credential, Name: Neural, Slot: make(chan struct{}, 1), MinFree: 2}
		r := httptest.NewRequest("POST", "/v1/stems/segment", bytes.NewReader(frame))
		r.RemoteAddr = tc.ip + ":5100"
		r.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		if w.Code != tc.want || (tc.want == 503 && !strings.Contains(w.Body.String(), "low memory")) || len(b.Slot) != 0 {
			t.Fatalf("IP %s: status %d want %d: %s", tc.ip, w.Code, tc.want, w.Body)
		}
	}
	b := &Backend{Name: Neural, Slot: make(chan struct{}, 1)}
	b.Slot <- struct{}{}
	if w := livePost(context.Background(), b, frame); w.Code != 503 || len(b.Slot) != 1 {
		t.Fatalf("whole-track slot: %d", w.Code)
	}
}

func TestLiveBackendFraming(t *testing.T) {
	le := binary.LittleEndian
	q := liveFixture(math.MaxUint64)
	frame := liveFrame(t, q.Generation)
	if len(frame) != 72 || string(frame[:4]) != "EXLS" || le.Uint64(frame[8:]) != q.Generation ||
		le.Uint32(frame[32:]) != 44100 || le.Uint32(frame[48:]) != 2 ||
		!bytes.Equal(frame[60:68], []byte{0, 128, 210, 4, 255, 127, 46, 251}) {
		t.Fatalf("EXLS bytes: %x", frame)
	}
	b := &Backend{Name: Neural, Slot: make(chan struct{}, 1)}
	for _, pos := range []int{0, 4, 6, 23, 31, 35, 36, 38, 40, 44, 48, 52} {
		bad := bytes.Clone(frame)
		bad[pos] ^= 128
		if got := livePost(context.Background(), b, bad).Code; got != 400 {
			t.Errorf("byte %d: %d", pos, got)
		}
	}
	for _, bad := range [][]byte{frame[:len(frame)-1], append(bytes.Clone(frame), 1)} {
		for _, chunked := range []bool{false, true} {
			r := httptest.NewRequest("POST", "/v1/stems/segment", bytes.NewReader(bad))
			if chunked {
				r.ContentLength = -1
			}
			r.RemoteAddr = "127.0.0.1:2100"
			w := httptest.NewRecorder()
			b.ServeHTTP(w, r)
			if w.Code != 400 {
				t.Errorf("length %d, chunked=%t: %d", len(bad), chunked, w.Code)
			}
		}
	}
	r := httptest.NewRequest("POST", "/v1/stems/segment", bytes.NewReader(frame))
	r.ContentLength = (32 << 20) + 57
	if _, _, err := readLiveBody(r, Neural); !errors.Is(err, errLiveTooLarge) {
		t.Errorf("oversized body: %v", err)
	}
	for _, mutate := range []func(*LiveSegmentRequest){
		func(q *LiveSegmentRequest) { q.PCM = q.PCM[:7] },
		func(q *LiveSegmentRequest) { q.StartFrame = math.MaxInt64 - 1; q.TotalFrames = math.MaxInt64 },
		func(q *LiveSegmentRequest) { q.Channels = 0 },
		func(q *LiveSegmentRequest) { q.CoreFrames = 0 },
		func(q *LiveSegmentRequest) { q.CoreFrames = math.MaxUint32; q.TotalFrames = math.MaxInt64 },
		func(q *LiveSegmentRequest) { q.SampleRate = 8000; q.PadRight = 480000; q.TotalFrames = 500000 },
		func(q *LiveSegmentRequest) {
			q.SampleRate = 192000
			q.CoreFrames = 3_000_000
			q.TotalFrames = 4_000_000
		},
	} {
		bad := q
		mutate(&bad)
		if _, err := EncodeLiveSegmentRequest(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if b.liveManager().worker != nil {
		t.Fatal("invalid frames launched worker")
	}
}

// A child of the test binary implements a deliberately independent wire
// peer. The generation selects replies, including a hanging model and EOF.
func TestLiveBackendChild(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 || len(os.Args) < i+2 || os.Args[i+1] != "live-fixture" {
		return
	}
	args := os.Args[i+2:]
	if len(args) != 10 || args[1] != "-hv" || args[2] != "1.2" || args[3] != "-pv" || args[4] != "1.6" ||
		args[5] != "--backend" || args[7] != "--engine-stems-bin" || args[8] != "test path" || args[9] != "--segment-server" {
		os.Exit(7)
	}
	logEvent := func(event string) {
		f, err := os.OpenFile(args[0], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			os.Exit(8)
		}
		fmt.Fprintln(f, event)
		f.Close()
	}
	logEvent("start")
	le := binary.LittleEndian
	planes := 3
	if args[6] == "engine" {
		planes = 4
	}
	for {
		var raw [72]byte
		if _, err := io.ReadFull(os.Stdin, raw[:]); err != nil {
			if err == io.EOF {
				logEvent("eof")
				os.Exit(0)
			}
			os.Exit(9)
		}
		if string(raw[:4]) != "EXLS" || le.Uint16(raw[4:]) != 1 || le.Uint64(raw[16:]) != 1 || le.Uint64(raw[24:]) != 4 ||
			le.Uint16(raw[36:]) != 2 || le.Uint32(raw[40:]) != 1 || le.Uint32(raw[44:]) != 1 {
			os.Exit(10)
		}
		gen := le.Uint64(raw[8:])
		logEvent(fmt.Sprintf("gen:%d", gen))
		out := make([]byte, 40+8*planes)
		copy(out, "EXLR")
		out[4] = 1
		copy(out[8:24], raw[8:24])
		copy(out[24:28], raw[48:52])
		copy(out[28:34], raw[32:38])
		out[34] = byte(planes)
		le.PutUint32(out[36:], uint32(8*planes))
		for i := range planes {
			copy(out[40+i*8:], raw[60:68])
		}
		switch gen {
		case 20:
			time.Sleep(30 * time.Second)
		case 21:
			os.Exit(11)
		case 22:
			out[8]++
		case 23:
			out = out[:40]
			out[6] = 1
			le.PutUint32(out[36:], 0)
		case 24:
			le.PutUint32(out[36:], math.MaxUint32)
		case 25:
			os.Stdout.Write(out[:41])
			os.Exit(12)
		}
		if _, err := os.Stdout.Write(out); err != nil {
			os.Exit(13)
		}
	}
}

func liveTestBackend(t *testing.T, name string) (*Backend, func() string) {
	t.Helper()
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	log := filepath.Join(t.TempDir(), "events")
	b := &Backend{Name: name, Slot: make(chan struct{}, 2), Worker: []string{os.Args[0], "-test.run=^TestLiveBackendChild$", "--", "live-fixture", log,
		"-hv", "1.2", "-pv", "1.6", "--backend", name, "--engine-stems-bin", "test path"}}
	t.Cleanup(func() { b.Close() })
	return b, func() string { data, _ := os.ReadFile(log); return string(data) }
}

func waitLiveEvent(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("event timeout")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestLiveBackendWarmHTTP(t *testing.T) {
	for _, name := range []string{Neural, OfficialEngine} {
		t.Run(name, func(t *testing.T) {
			b, events := liveTestBackend(t, name)
			b.Secret = "fixture"
			srv := httptest.NewServer(b)
			defer srv.Close()
			planes := 3
			if name == OfficialEngine {
				planes = 4
			}
			for _, gen := range []uint64{1, 23, math.MaxUint64} {
				req, err := http.NewRequest("POST", srv.URL+"/v1/stems/segment", bytes.NewReader(liveFrame(t, gen)))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer fixture")
				resp, err := srv.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/octet-stream" {
					t.Fatalf("segment %d: %d (%s) %v", gen, resp.StatusCode, raw, err)
				}
				q := liveFixture(gen)
				got, err := DecodeLiveSegmentResponse(raw, q)
				if gen == 23 {
					if len(raw) != 40 || !errors.Is(err, errLiveStatus) {
						t.Fatalf("EXLR error: %x %v", raw, err)
					}
					continue
				}
				if err != nil || got.Generation != gen || int(got.PackedStems) != planes || len(raw) != 40+planes*8 ||
					!slices.Equal(got.PCM, slices.Repeat(q.PCM[2:6], planes)) {
					t.Fatalf("EXLR result: %+v %v", got, err)
				}
				for _, pos := range []int{0, 4, 6, 8, 16, 24, 28, 32, 34, 35, 36} {
					bad := bytes.Clone(raw)
					bad[pos] ^= 128
					if _, err := DecodeLiveSegmentResponse(bad, q); err == nil {
						t.Errorf("accepted bad EXLR byte %d", pos)
					}
				}
				for _, bad := range [][]byte{raw[:39], raw[:len(raw)-1], append(bytes.Clone(raw), 1)} {
					if _, err := DecodeLiveSegmentResponse(bad, q); err == nil {
						t.Errorf("accepted EXLR length %d", len(bad))
					}
				}
			}
			b.Close()
			if strings.Count(events(), "start") != 1 || strings.Count(events(), "gen:") != 3 || !strings.HasSuffix(events(), "eof\n") {
				t.Fatalf("worker reuse: %q", events())
			}
		})
	}
}

func TestLiveBackendFailureRetiresPipe(t *testing.T) {
	b, events := liveTestBackend(t, Neural)
	for _, generation := range []uint64{21, 22, 24, 25} {
		if w := livePost(t.Context(), b, liveFrame(t, generation)); w.Code != 502 {
			t.Fatalf("bad worker reply gen %d: %d", generation, w.Code)
		}
		w := livePost(t.Context(), b, liveFrame(t, 2))
		if _, err := DecodeLiveSegmentResponse(w.Body.Bytes(), liveFixture(2)); err != nil || w.Code != 200 {
			t.Fatalf("recovery: %d %v", w.Code, err)
		}
	}
	if starts := strings.Count(events(), "start"); starts != 5 {
		t.Fatalf("starts=%d: %q", starts, events())
	}
}

func TestLiveBackendCancelAndResume(t *testing.T) {
	b, events := liveTestBackend(t, Neural)
	m := b.liveManager()
	send := func(gen uint64) (context.CancelFunc, <-chan int) {
		frame := liveFrame(t, gen)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan int, 1)
		go func() { done <- livePost(ctx, b, frame).Code }()
		return cancel, done
	}
	expect := func(done <-chan int, want int) {
		t.Helper()
		select {
		case status := <-done:
			if status != want {
				t.Fatalf("got %d want %d; %q", status, want, events())
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("cancellation hung; %q", events())
		}
	}
	first, active := send(20)
	defer first()
	waitLiveEvent(t, func() bool { return strings.Contains(events(), "gen:20") })
	second, waiting := send(3)
	defer second()
	waitLiveEvent(t, func() bool { return len(m.admitted) == 2 })
	second()
	expect(waiting, 408)
	if strings.Contains(events(), "gen:3") || len(b.Slot) != 1 {
		t.Fatalf("queued job reached model: %q", events())
	}
	first()
	expect(active, 408)
	if w := livePost(t.Context(), b, liveFrame(t, 4)); w.Code != 200 {
		t.Fatalf("resume: %d", w.Code)
	}
	if strings.Count(events(), "start") != 2 || strings.Contains(events(), "gen:3") || !strings.Contains(events(), "gen:4") {
		t.Fatalf("unexpected dispatch after cancellation: %q", events())
	}
	cancel, active := send(20)
	defer cancel()
	waitLiveEvent(t, func() bool { return strings.Count(events(), "gen:20") == 2 })
	b.Close()
	expect(active, 408)
	if w := livePost(t.Context(), b, liveFrame(t, 5)); w.Code != 503 || len(b.Slot) != 0 {
		t.Fatalf("after Close: %d", w.Code)
	}
}

func TestLiveBackendIdleReap(t *testing.T) {
	b, events := liveTestBackend(t, Neural)
	m := b.liveManager()
	m.idleTimeout = 20 * time.Millisecond
	if w := livePost(t.Context(), b, liveFrame(t, 1)); w.Code != 200 {
		t.Fatalf("first: %d", w.Code)
	}
	waitLiveEvent(t, func() bool { return strings.Contains(events(), "eof") })
	if w := livePost(t.Context(), b, liveFrame(t, 2)); w.Code != 200 {
		t.Fatalf("second: %d", w.Code)
	}
	if strings.Count(events(), "start") != 2 {
		t.Fatalf("idle worker was not replaced: %q", events())
	}
}
