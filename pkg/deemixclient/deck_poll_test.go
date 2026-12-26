package deemixclient

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// #475: the downloader was asked once a second whether the song is there, also while a deck waited for it.
func TestADeckIsNotKeptWaitingBetweenLooks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "7.flac"), testfixture.FLAC(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, raisedLater := range []bool{false, true} {
		ready := time.Now().Add(300 * time.Millisecond)
		mux := http.NewServeMux()
		mux.HandleFunc("POST /api/queue", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"id":"j","state":"downloading"}`)) })
		mux.HandleFunc("POST /api/queue/j/first", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"id":"j","state":"downloading"}`)) })
		mux.HandleFunc("GET /api/queue/j", func(w http.ResponseWriter, _ *http.Request) {
			if time.Now().Before(ready) {
				w.Write([]byte(`{"id":"j","state":"downloading"}`))
				return
			}
			w.Write([]byte(`{"id":"j","state":"completed","path":"` + filepath.Join(dir, "7.flac") + `"}`))
		})
		srv := httptest.NewServer(mux)
		first := make(chan struct{})
		if raisedLater {
			time.AfterFunc(50*time.Millisecond, func() { close(first) })
		} else {
			close(first)
		}
		c := &Client{BaseURL: srv.URL, DownloadDir: filepath.Join(dir, "x", "..")}
		start := time.Now()
		_, err := c.Download(WithFirst(t.Context(), first), providers.Track{Provider: "deezer", ID: "8"}, nil)
		took := time.Since(start)
		srv.Close()
		if err != nil || took > 800*time.Millisecond {
			t.Fatalf("raised later=%v: %v after %s, the song was there after 300ms", raisedLater, err, took)
		}
	}
}
