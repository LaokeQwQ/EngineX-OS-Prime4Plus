package providers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/internal/testsmb"
	"github.com/Cd1s/EngineX-OS/pkg/traktor"
)

// A Traktor-tagged MP3 with a 900 KB cover before the TRAKTOR4 frame and 4 MB of audio after it.
func headFixture() []byte {
	tree := tf.TraktorSample()
	cover := tf.ID3Frame{ID: "APIC", Content: bytes.Repeat([]byte{0xff, 0xd8, 0x00}, 300000)}
	tag := tf.ID3Tag(3, cover, tf.PrivFrame("TRAKTOR4", tree.Bytes(false)))
	return append(tag, tf.MP3Stream44k(10000, 576)...)
}

// #505 round 2: the start of an MP3 on a read-only SMB share is read without reading the cover or
// the audio, and the file on the share is unchanged.
func TestOpenHeadSMBReadsOnlyTheTagRegion(t *testing.T) {
	srv := testsmb.Start(t) // "read only = yes" share
	file := headFixture()
	p := filepath.Join(srv.Root, "Sets", "a.mp3")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, file, 0o400); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(p)
	prov := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: srv.URL, Username: srv.User, Password: srv.Password, Enabled: true}, http.DefaultClient)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h, err := prov.OpenHead(ctx, "Sets/a.mp3", 2<<20)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := traktor.ReadMP3(h, h.Size())
	h.Close()
	if err != nil || len(m.Cues) != 3 || h.Size() != int64(len(file)) {
		t.Fatalf("tag over SMB: %+v size %d err %v", m, h.Size(), err)
	}
	if got := h.Fetched(); got > 256<<10 {
		t.Fatalf("read %d bytes of a %d-byte file: the cover or audio was read", got, len(file))
	}
	after, _ := os.Stat(p)
	b, _ := os.ReadFile(p)
	if !bytes.Equal(b, file) || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("the file on the share changed")
	}
	if _, err := prov.OpenHead(ctx, "../etc/passwd", 2<<20); err == nil {
		t.Fatal("a path outside the share was opened")
	}
}

func TestHeadReaderBudget(t *testing.T) {
	data := bytes.Repeat([]byte{1}, 1<<20)
	var fetched atomic.Int64
	h := &HeadReader{size: int64(len(data)), budget: 2 * headBlock, ctx: context.Background(), blocks: map[int64][]byte{},
		fetch: func(_ context.Context, off int64, n int) ([]byte, error) {
			fetched.Add(int64(n))
			return append([]byte(nil), data[off:off+int64(n)]...), nil
		}}
	buf := make([]byte, 10)
	if _, err := h.ReadAt(buf, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ReadAt(buf, 5); err != nil || fetched.Load() != headBlock {
		t.Fatalf("a second read in the same block fetched again: %d", fetched.Load())
	}
	if _, err := h.ReadAt(buf, 500<<10); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ReadAt(buf, 900<<10); !errors.Is(err, ErrHeadBudget) {
		t.Fatalf("third block: %v", err)
	}
	if _, err := h.ReadAt(buf, int64(len(data))); err != io.EOF {
		t.Fatalf("at the end: %v", err)
	}
	if _, err := (&SelfHostedProvider{cfg: NASConfig{Protocol: "subsonic"}}).OpenHead(context.Background(), "1", 2<<20); !errors.Is(err, ErrHeadUnsupported) {
		t.Fatalf("subsonic: %v", err)
	}
}

// A NAS that accepts the connection and then says nothing never holds the caller past its deadline.
func TestOpenHeadSMBSilentServerFollowsTheDeadline(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(io.Discard, c); c.Close() }()
		}
	}()
	prov := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: "smb://" + l.Addr().String() + "/music", Username: "u", Password: "p", Enabled: true}, http.DefaultClient)
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := prov.OpenHead(ctx, "a.mp3", 2<<20); err == nil {
		t.Fatal("a silent server gave a file")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("a silent server held the read for %v", d)
	}
}

func TestOpenHeadWebDAVUsesRangedReads(t *testing.T) {
	file := headFixture()
	var served atomic.Int64
	var full atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/dav/Sets/a.mp3", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "" {
			full.Store(true)
		}
		cw := &countingWriter{ResponseWriter: w, n: &served}
		http.ServeContent(cw, r, "a.mp3", time.Time{}, bytes.NewReader(file))
	})
	mux.HandleFunc("/dav/Sets/norange.mp3", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write(file)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	prov := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL + "/dav/", Enabled: true}, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h, err := prov.OpenHead(ctx, "/dav/Sets/a.mp3", 2<<20)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := traktor.ReadMP3(h, h.Size())
	if err != nil || len(m.Cues) != 3 || full.Load() || served.Load() > 256<<10 {
		t.Fatalf("webdav: cues %v err %v full GET %v served %d", m, err, full.Load(), served.Load())
	}
	if _, err := prov.OpenHead(ctx, "/dav/Sets/norange.mp3", 2<<20); err == nil || !strings.Contains(err.Error(), "ranged read") {
		t.Fatalf("a server that ignores Range: %v", err)
	}
}

type countingWriter struct {
	http.ResponseWriter
	n *atomic.Int64
}

func (c *countingWriter) Write(b []byte) (int, error) {
	c.n.Add(int64(len(b)))
	return c.ResponseWriter.Write(b)
}
