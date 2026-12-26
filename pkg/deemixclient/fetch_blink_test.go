package deemixclient

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// blinkingLine serves data, ranges and all, until after bytes of it are out; then the
// line is gone for a while: what is on its way is cut and nothing new gets through.
type blinkingLine struct {
	data   []byte
	ranges bool
	after  int
	gone   time.Duration

	mu    sync.Mutex
	sent  int
	until time.Time
}

func (l *blinkingLine) down() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Now().Before(l.until)
}

func (l *blinkingLine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if l.down() {
		panic(http.ErrAbortHandler) // the connection breaks, as with no network
	}
	from, to := 0, len(l.data)-1
	if l.ranges && r.Header.Get("Range") != "" {
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &from, &to)
		to = min(to, len(l.data)-1)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, len(l.data)))
	}
	w.Header().Set("Content-Length", strconv.Itoa(to-from+1))
	if l.ranges && r.Header.Get("Range") != "" {
		w.WriteHeader(http.StatusPartialContent)
	}
	for at := from; at <= to; at += 64 << 10 {
		if l.down() {
			panic(http.ErrAbortHandler)
		}
		n, err := w.Write(l.data[at:min(at+64<<10, to+1)])
		if err != nil {
			return
		}
		l.mu.Lock()
		l.sent += n
		if l.sent >= l.after && l.until.IsZero() {
			l.until = time.Now().Add(l.gone)
		}
		l.mu.Unlock()
	}
}

// The deck moves to another access point in the middle of a load: the network is gone
// for two seconds. The load must go on when it is back, not fail at once.
func TestDownloadsOutliveAShortLossOfTheNetwork(t *testing.T) {
	flac := flacFile(strings.Repeat("U", 7<<20), flacMeta{0, append([]byte{16, 0, 16, 0, 0, 0, 0, 0, 0, 0, 0x0a, 0xc4, 0x42, 0xf0}, make([]byte, 20)...)})
	mp4 := append([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x00\x00isommp41"), bytes.Repeat([]byte{0x42}, 3<<20)...)
	for _, c := range []struct {
		name   string
		data   []byte
		ranges bool
		after  int
		get    func(c *Client, url string) (*Download, error)
	}{
		{"ranges, cut in the middle", flac, true, 5 << 20, func(c *Client, url string) (*Download, error) { return c.SaveSplit(t.Context(), "7", url) }},
		{"ranges, cut in the first", flac, true, 1 << 20, func(c *Client, url string) (*Download, error) { return c.SaveSplit(t.Context(), "7", url) }},
		{"a host without ranges", flac, false, 3 << 20, func(c *Client, url string) (*Download, error) { return c.SaveSplit(t.Context(), "7", url) }},
		{"one request", flac, false, 3 << 20, func(c *Client, url string) (*Download, error) { return c.Save(t.Context(), "7", url) }},
		{"segments", mp4, false, 1 << 20, func(c *Client, url string) (*Download, error) {
			return c.SaveParts(t.Context(), "7", "mp4", []string{url})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			line := &blinkingLine{data: c.data, ranges: c.ranges, after: c.after, gone: 2 * time.Second}
			srv := httptest.NewServer(line)
			defer srv.Close()
			dl, err := c.get(&Client{DownloadDir: t.TempDir(), AllowLossy: true}, srv.URL)
			if err != nil {
				t.Fatalf("a blink of 2 s ended the load: %v", err)
			}
			if got, err := os.ReadFile(dl.Path); err != nil || !bytes.Equal(got, c.data) {
				t.Fatalf("the file is not the song: %d bytes of %d, %v", len(got), len(c.data), err)
			}
		})
	}
}

// What the service refuses is not asked for again and again, and a load the DJ gave
// up ends at once.
func TestARefusedOrCancelledDownloadStillEndsSoon(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked++; w.WriteHeader(403) }))
	defer srv.Close()
	c := &Client{DownloadDir: t.TempDir(), AllowLossy: true}
	start := time.Now()
	if _, err := c.SaveParts(t.Context(), "7", "mp4", []string{srv.URL}); err == nil || asked > 3 || time.Since(start) > 2*time.Second {
		t.Fatalf("a refusal: %v after %d tries and %s", err, asked, time.Since(start))
	}
	line := &blinkingLine{data: bytes.Repeat([]byte{1}, 1<<20), after: 1, gone: time.Minute}
	gone := httptest.NewServer(line)
	defer gone.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start = time.Now()
	if _, err := c.Save(ctx, "7", gone.URL); err == nil || time.Since(start) > time.Second {
		t.Fatalf("a cancelled load ended with %v after %s", err, time.Since(start))
	}
}
