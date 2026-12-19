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
	"sync/atomic"
	"testing"
	"time"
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
