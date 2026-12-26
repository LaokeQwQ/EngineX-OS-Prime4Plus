package deemixclient

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// Whoever reads along while a song comes in is told the file and the length the whole will have before the first bytes are asked for, and
// what is in the file is the song from its start.
func TestASongCanBeReadWhileItComesIn(t *testing.T) {
	song := append([]byte("fLaC"), bytes.Repeat([]byte{0xff, 0xf8, 0x69, 0x08}, 40000)...)
	go1 := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/split" {
			http.ServeContent(w, r, "a.flac", time.Time{}, bytes.NewReader(song))
			return
		}
		w.Header().Set("Content-Length", "160004")
		_, _ = w.Write(song[:50000])
		w.(http.Flusher).Flush()
		<-go1
		_, _ = w.Write(song[50000:])
	}))
	defer srv.Close()
	goOn := sync.OnceFunc(func() { close(go1) })
	defer goOn() // also when the test fails before: the server waits for it
	c := &Client{DownloadDir: t.TempDir(), Media: srv.Client()}
	type said struct {
		path string
		size int64
	}
	heard := make(chan said, 8)
	ctx := providers.WithIncoming(context.Background(), func(path string, size int64) { heard <- said{path, size} })
	hears := func() (h said) {
		t.Helper()
		select {
		case h = <-heard:
		case <-time.After(20 * time.Second):
			t.Fatal("nothing is said about the song that comes in")
		}
		return h
	}
	go func() { _, _ = c.Save(ctx, "a", srv.URL+"/whole") }()
	h := hears()
	if h.size != int64(len(song)) {
		t.Fatalf("%+v", h)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if b, err := os.ReadFile(h.path); err == nil && len(b) >= 50000 {
			if !bytes.Equal(b, song[:len(b)]) {
				t.Fatal("the file is not the song from its start")
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("what came in is not in the file")
		}
	}
	goOn()
	if _, err := c.SaveSplit(ctx, "b", srv.URL+"/split"); err != nil && len(heard) == 0 { // the made up FLAC may be refused in the end
		t.Fatal(err)
	}
	if h = hears(); h.size != int64(len(song)) {
		t.Fatalf("in pieces: %+v", h)
	}
}
