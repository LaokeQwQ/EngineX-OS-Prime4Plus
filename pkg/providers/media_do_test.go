package providers

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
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

func TestASongThatIsPlayedLeavesAnUntaggedConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4096")
		_, _ = io.WriteString(w, "fLaC")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	p := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL}, &http.Client{Timeout: 100 * time.Millisecond})
	_, err := p.DownloadTrack(WithLinePatienceWhile(ctx, func() bool { return true }), "/one.flac", t.TempDir())
	if err == nil || ctx.Err() != nil {
		t.Fatal("a server that cannot resume held the whole wait", err)
	}
}

// The connection of a song that a deck plays already brings nothing any more, without being cut: the unit has changed its access point. The
// song goes on over a new one, from the byte it was at. A load that nobody plays yet ends as before.
func TestASongThatIsPlayedLeavesASilentConnection(t *testing.T) {
	quiet := lineQuiet
	lineQuiet = 100 * time.Millisecond
	defer func() { lineQuiet = quiet }()
	song := bytes.Repeat([]byte("abcdefgh"), 100_000)
	for _, played := range []bool{true, false} {
		var asked []string
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked = append(asked, r.Header.Get("Range"))
			w.Header().Set("ETag", `"one"`)
			from := 0
			if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from); err == nil {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(song)-1, len(song)))
				w.Header().Set("Content-Length", fmt.Sprint(len(song)-from))
				w.WriteHeader(http.StatusPartialContent)
			} else {
				w.Header().Set("Content-Length", fmt.Sprint(len(song)))
			}
			to := min(len(song), from+300_000)
			_, _ = w.Write(song[from:to])
			w.(http.Flusher).Flush()
			if to < len(song) {
				select {
				case <-release:
				case <-r.Context().Done():
				}
			}
		}))
		p := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL}, &http.Client{Timeout: 400 * time.Millisecond})
		start := time.Now()
		path, err := p.DownloadTrack(WithLinePatienceWhile(t.Context(), func() bool { return played }), "/one.flac", t.TempDir())
		took := time.Since(start)
		close(release)
		srv.Close()
		if !played {
			if err == nil || len(asked) != 1 {
				t.Fatalf("nobody plays it: %v, asked %v", err, asked)
			}
			continue
		}
		if err != nil || len(asked) != 3 || asked[1] != "bytes=300000-" || asked[2] != "bytes=600000-" || took > 5*time.Second {
			t.Fatalf("after %v: %v, asked %v", took, err, asked)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, song) {
			t.Fatalf("%d of %d bytes, %v", len(got), len(song), err)
		}
	}
}

// timedOut is what a dial says after its time on a network that is there and brings nothing.
type timedOut struct{}

func (timedOut) Error() string   { return "dial tcp: i/o timeout" }
func (timedOut) Timeout() bool   { return true }
func (timedOut) Temporary() bool { return true }

// The Wi-Fi is there and brings nothing for a while, so that every new connection runs into its timeout. A song that a deck plays goes on from the
// byte it was at, and does not begin anew; nobody waits so long for one that no deck plays.
func TestASongThatIsPlayedGoesOnAfterTimeouts(t *testing.T) {
	defer func(d time.Duration) { lineQuiet = d }(lineQuiet)
	lineQuiet = 100 * time.Millisecond
	song := bytes.Repeat([]byte("0123456789abcdef"), 40_000)
	for _, played := range []bool{true, false} {
		var mu sync.Mutex
		var asked []string
		var dead time.Time // until then
		dials := 0
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			asked = append(asked, r.Header.Get("Range"))
			first := len(asked) == 1
			mu.Unlock()
			w.Header().Set("ETag", `"one"`)
			from := 0
			if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from); err == nil {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(song)-1, len(song)))
				w.Header().Set("Content-Length", fmt.Sprint(len(song)-from))
				w.WriteHeader(http.StatusPartialContent)
			} else {
				w.Header().Set("Content-Length", fmt.Sprint(len(song)))
			}
			if !first {
				_, _ = w.Write(song[from:])
				return
			}
			_, _ = w.Write(song[:300_000])
			w.(http.Flusher).Flush()
			mu.Lock()
			dead = time.Now().Add(1500 * time.Millisecond)
			mu.Unlock()
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			mu.Lock()
			gone := time.Now().Before(dead)
			dials++
			mu.Unlock()
			if gone {
				time.Sleep(50 * time.Millisecond)
				return nil, timedOut{}
			}
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}}
		p := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL}, &http.Client{Timeout: 400 * time.Millisecond, Transport: tr})
		start := time.Now()
		path, err := p.DownloadTrack(WithLinePatienceWhile(t.Context(), func() bool { return played }), "/one.flac", t.TempDir())
		took := time.Since(start)
		close(release)
		srv.Close()
		if !played {
			if err == nil || took > time.Second {
				t.Fatalf("nobody plays it, after %v: %v", took, err)
			}
			continue
		}
		if err != nil || len(asked) != 2 || asked[1] != "bytes=300000-" || dials < 4 || took < 1500*time.Millisecond || took > 8*time.Second {
			t.Fatalf("after %v: %v, asked %q, %d dials", took, err, asked, dials)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, song) {
			t.Fatalf("%d of %d bytes, %v", len(got), len(song), err)
		}
	}
}
