package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// The computer can hand back a valid cover just as the requester moves on.
// Do not commit decoded data for a superseded load into the shared cache.
type cancelAfterReadLink struct {
	fakeRbxLink
	cancel context.CancelFunc
}

func (l cancelAfterReadLink) Artwork(uint32) ([]byte, error) {
	l.cancel()
	return testPNG, nil
}
func TestCoverCanceledAfterDBServerReplyNotCached(t *testing.T) {
	e := newRbxEnv(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) {
		return cancelAfterReadLink{cancel: cancel}, nil
	}
	const addr = "rekordbox-art://127.0.0.1/1"
	if b := e.s.tidal.artBytes(ctx, addr); len(b) != 0 {
		t.Fatal("superseded cover decoded and published")
	}
	e.s.tidal.artMu.Lock()
	defer e.s.tidal.artMu.Unlock()
	if b := e.s.tidal.artCache[addr]; !bytes.Equal(b, nil) {
		t.Fatal("superseded cover cached")
	}
}

func TestCoverWorkerAdmissionAndCancel(t *testing.T) {
	g := make(coverTurn, 1)
	if !g.take(t.Context()) {
		t.Fatal("first cover not admitted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	called := make(chan bool)
	go func() { called <- g.take(ctx) }()
	select {
	case <-called:
		t.Fatal("second cover admitted while first is active")
	default:
	}
	cancel()
	select {
	case ok := <-called:
		if ok {
			t.Fatal("canceled waiter admitted")
		}
	case <-time.After(time.Second):
		t.Fatal("canceled waiter blocked")
	}
	g.release()
	if !g.take(t.Context()) {
		t.Fatal("next cover never admitted")
	}
	g.release()
}
func TestCoverCodecBoundaries(t *testing.T) {
	for _, v := range []struct {
		w, h int
		ok   bool
	}{{0, 1, false}, {1, 0, false}, {1600, 1600, true}, {1601, 1600, false}, {65536, 65536, false}, {4097, 1, false}, {1, 4097, false}} {
		if got := coverPixelBudget(v.w, v.h); got != v.ok {
			t.Fatalf("%dx%d: %t", v.w, v.h, got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := decodeLinkCover(ctx, testPNG); got != nil {
		t.Fatal("canceled decode produced output")
	}
	if got := decodeLinkCover(t.Context(), make([]byte, maxArtBytes+1)); got != nil {
		t.Fatal("oversize input accepted")
	}
	w := coverWriter{ctx: t.Context()}
	if _, err := w.Write(make([]byte, maxArtBytes)); err != nil {
		t.Fatal(err)
	}
	if n, err := w.Write([]byte{0}); err == nil || n != 0 || w.b.Len() != maxArtBytes {
		t.Fatal("oversize output accepted")
	}
}

func TestCoverHeavyDecodeKeepsJPEGAndConvertsPNG(t *testing.T) {
	for _, enc := range []func(io.Writer, image.Image) error{
		func(w io.Writer, i image.Image) error { return jpeg.Encode(w, i, nil) }, png.Encode,
	} {
		b := testImage(256, 256, enc)
		got := decodeLinkCover(t.Context(), b)
		img, format, err := image.Decode(bytes.NewReader(got))
		if err != nil || format != "jpeg" || img.Bounds().Dx() != 256 || img.Bounds().Dy() != 256 {
			t.Fatalf("image not preserved: %s %v", format, err)
		}
		if b[0] == 0xff && !bytes.Equal(b, got) {
			t.Fatal("recompressed valid JPEG")
		}
	}
}

func TestNetworkCoverBoundedAndCancelable(t *testing.T) {
	// All active transfers are reserved; a canceled fifth never touches the source.
	for i := 0; i < cap(networkCovers); i++ {
		if !networkCovers.take(t.Context()) {
			t.Fatal("failed to occupy transfer slot")
		}
	}
	held := true
	defer func() {
		if held {
			for i := 0; i < cap(networkCovers); i++ {
				networkCovers.release()
			}
		}
	}()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/big":
			b := bytes.Clone(testPNG)
			binary.BigEndian.PutUint32(b[16:20], 1<<30)
			w.Write(b)
		case "/valid":
			w.Write(testPNG)
		default:
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan []byte, 1)
	go func() { ended <- fetchArt(ctx, srv.URL+"/valid") }()
	cancel()
	select {
	case b := <-ended:
		if len(b) != 0 || calls.Load() != 0 {
			t.Fatal("canceled transfer reached source")
		}
	case <-time.After(time.Second):
		t.Fatal("queued transfer did not cancel")
	}
	for i := 0; i < cap(networkCovers); i++ {
		networkCovers.release()
	}
	held = false
	if b := fetchArt(t.Context(), srv.URL+"/big"); b != nil {
		t.Fatal("oversized raster forwarded to native reader")
	}
	if b := fetchArt(t.Context(), srv.URL+"/valid"); !bytes.Equal(testPNG, b) {
		t.Fatal("valid art changed during passthrough")
	}
}

// The screen loads eight pictures at a time. A page of covers from a slow server held all eight places, six seconds each, and the covers
// and waveforms of the shadow decks waited behind them. A row is answered within artLate now; its cover is fetched on, once, and the count
// that rows without a cover look at says when it has come.
func TestASlowCoverDoesNotHoldItsRow(t *testing.T) {
	var asked atomic.Int32
	free := make(chan struct{})
	come := sync.OnceFunc(func() { close(free) })
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1); r.URL.Path == "/slow.png" {
			<-free
		}
		w.Write(testPNG)
	}))
	defer srv.Close()
	defer come()
	client, late := artClient, artLate
	artClient, artLate = srv.Client(), 100*time.Millisecond
	defer func() { artClient, artLate = client, late }()
	ui := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	g := ui.tidal
	ui.tidal.addTrack(trackRef{track: providers.Track{ID: "1", Title: "Slow", Artist: "A", Provider: "deezer", CoverURL: srv.URL + "/slow.png"}})
	ui.tidal.addTrack(trackRef{track: providers.Track{ID: "2", Title: "Quick", Artist: "A", Provider: "deezer", CoverURL: srv.URL + "/quick.png"}})
	deck := httptest.NewServer(ui)
	defer deck.Close()
	get := func(song string) (int, []byte) {
		t.Helper()
		resp, err := http.Get(deck.URL + "/v1/enginex/art?song=" + song + "&artist=A")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	before := g.artGen.Load()
	began := time.Now()
	for range 3 { // three rows of the same track
		if code, _ := get("Slow"); code != http.StatusNotFound {
			t.Fatalf("a cover that is not here yet: %d", code)
		}
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Fatalf("three rows waited %v for a slow cover", took)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("the slow cover was asked for %d times", n)
	}
	if code, b := get("Quick"); code != http.StatusOK || !bytes.Equal(b, testPNG) {
		t.Fatalf("a cover that comes at once: %d, %d bytes", code, len(b))
	}
	if g.artGen.Load() != before {
		t.Fatal("the count moved with no cover come")
	}
	come()
	for deadline := time.Now().Add(10 * time.Second); g.artGen.Load() == before; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the count did not move when the cover had come")
		}
	}
	if code, b := get("Slow"); code != http.StatusOK || !bytes.Equal(b, testPNG) || asked.Load() != 2 {
		t.Fatalf("the cover that has come: %d, %d bytes, asked %d times", code, len(b), asked.Load())
	}
}

// A deck shows one track for minutes and nothing makes it ask again, as a list's rows do. So its second request waits until the cover is there,
// however slow the server is, and does not fetch it a second time.
func TestADeckWaitsForItsSlowCover(t *testing.T) {
	var asked atomic.Int32
	free := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		<-free
		w.Write(testPNG)
	}))
	defer srv.Close()
	client, late := artClient, artLate
	artClient, artLate = srv.Client(), 50*time.Millisecond
	defer func() { artClient, artLate = client, late }()
	ui := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	ui.tidal.addTrack(trackRef{track: providers.Track{ID: "1", Title: "Slow", Artist: "A", Provider: "deezer", CoverURL: srv.URL + "/slow.png"}})
	deck := httptest.NewServer(ui)
	defer deck.Close()
	get := func(more string) (int, []byte) {
		resp, err := http.Get(deck.URL + "/v1/enginex/art?song=Slow&artist=A" + more)
		if err != nil {
			t.Error(err)
			return 0, nil
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	if code, _ := get(""); code != http.StatusNotFound {
		t.Errorf("a cover that is not here yet: %d", code)
	}
	time.AfterFunc(400*time.Millisecond, func() { close(free) })
	if code, b := get("&wait=1"); code != http.StatusOK || !bytes.Equal(b, testPNG) {
		t.Errorf("the deck's second request: %d, %d bytes", code, len(b))
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the cover was fetched %d times", n)
	}
	waitForCovers(t, ui.tidal)
}

// waitForCovers ends when no cover is being fetched any more: a fetch outlives the row that asked, and must not run into the next test.
func waitForCovers(t *testing.T, g *tidalGateway) {
	t.Helper()
	for deadline := time.Now().Add(2 * artFetchMost); ; time.Sleep(5 * time.Millisecond) {
		g.artMu.Lock()
		n := len(g.artUnderWay)
		g.artMu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d covers are still being fetched", n)
		}
	}
}
