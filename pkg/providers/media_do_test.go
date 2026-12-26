package providers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// A NAS client's Timeout covered the whole download: a large file on a slow link could
// never be loaded. It bounds silence now, not the length of a transfer that moves.
func TestNASDownloadOutlastsClientTimeoutWhileMoving(t *testing.T) {
	chunk := strings.Repeat("a", 1024)
	const chunks = 12
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/flac")
		for range chunks {
			_, _ = io.WriteString(w, chunk)
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	for protocol, id := range map[string]string{"webdav": "/set.flac", "subsonic": "42", "plex": "/library/parts/1/file.flac"} {
		t.Run(protocol, func(t *testing.T) {
			p := NewSelfHostedProvider(NASConfig{Protocol: protocol, URL: srv.URL}, &http.Client{Timeout: 500 * time.Millisecond})
			path, err := p.DownloadTrack(context.Background(), id, t.TempDir())
			if err != nil {
				t.Fatalf("a moving download was cut off: %v", err)
			}
			if st, err := os.Stat(path); err != nil || st.Size() != int64(chunks*len(chunk)) {
				t.Fatalf("downloaded file: %v, %v", st, err)
			}
		})
	}
}

func TestNASDownloadStillEndsWhenTheServerGoesSilent(t *testing.T) {
	for _, when := range []string{"before the answer", "mid-body"} {
		t.Run(when, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if when == "mid-body" {
					w.Header().Set("Content-Length", "4096")
					_, _ = io.WriteString(w, "fLaC")
					w.(http.Flusher).Flush()
				}
				select {
				case <-release:
				case <-r.Context().Done():
				}
			}))
			defer srv.Close()
			defer close(release)
			p := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL}, &http.Client{Timeout: 300 * time.Millisecond})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			dir := t.TempDir()
			path, err := p.DownloadTrack(ctx, "/set.flac", dir)
			if err == nil || path != "" || ctx.Err() != nil {
				t.Fatalf("silent server: path=%q err=%v ctx=%v", path, err, ctx.Err())
			}
			if left, _ := os.ReadDir(dir); len(left) != 0 {
				t.Fatalf("partial files left: %v", left)
			}
		})
	}
}
