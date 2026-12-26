package providers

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

// goneFor is a line that is lost once after bytes went over it, for a while.
type goneFor struct {
	after int
	gone  time.Duration

	mu    sync.Mutex
	sent  int
	until time.Time
}

func (l *goneFor) down() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Now().Before(l.until)
}

func (l *goneFor) send(w http.ResponseWriter, data []byte) {
	for at := 0; at < len(data); at += 64 << 10 {
		if l.down() {
			panic(http.ErrAbortHandler)
		}
		n, err := w.Write(data[at:min(at+64<<10, len(data))])
		if err != nil {
			return
		}
		l.mu.Lock()
		if l.sent += n; l.sent >= l.after && l.until.IsZero() {
			l.until = time.Now().Add(l.gone)
		}
		l.mu.Unlock()
	}
}

// davSong is a WebDAV server's file. ranges: it can send the rest of it.
func davSong(line *goneFor, song []byte, ranges bool, etag func() string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if line.down() {
			panic(http.ErrAbortHandler)
		}
		from := 0
		w.Header().Set("Content-Type", "audio/flac")
		w.Header().Set("ETag", etag())
		if v := r.Header.Get("Range"); v != "" && ranges && r.Header.Get("If-Range") == etag() {
			fmt.Sscanf(v, "bytes=%d-", &from)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(song)-1, len(song)))
			w.Header().Set("Content-Length", strconv.Itoa(len(song)-from))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(song)))
		}
		line.send(w, song[from:])
	}
}

func davLoad(t *testing.T, h http.Handler) ([]byte, time.Duration, error) {
	srv := httptest.NewServer(h)
	defer srv.Close()
	p := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL + "/dav/", Enabled: true}, srv.Client())
	start := time.Now()
	path, err := p.DownloadTrack(WithLinePatience(t.Context()), "/dav/song.flac", t.TempDir())
	took := time.Since(start)
	if err != nil {
		return nil, took, err
	}
	got, err := os.ReadFile(path)
	return got, took, err
}

// A song from the DJ's own server on a line that is gone for two seconds in the middle
// of it, or just as it is asked for: the load goes on where it was.
func TestWebDAVSongOutlivesAShortLossOfTheNetwork(t *testing.T) {
	song := append([]byte("fLaC"), bytes.Repeat([]byte("abcdefgh"), 1<<20)...)
	same := func() string { return `"one"` }
	for _, after := range []int{5 << 20, 1} {
		got, _, err := davLoad(t, davSong(&goneFor{after: after, gone: 2 * time.Second}, song, true, same))
		if err != nil || !bytes.Equal(got, song) {
			t.Fatalf("cut after %d bytes: %d of %d bytes, %v", after, len(got), len(song), err)
		}
	}
	line := &goneFor{gone: 2 * time.Second, until: time.Now().Add(2 * time.Second)}
	if got, _, err := davLoad(t, davSong(line, song, true, same)); err != nil || !bytes.Equal(got, song) {
		t.Fatalf("no network at the start: %d of %d bytes, %v", len(got), len(song), err)
	}
}

// Never half of one file and half of another, and an end soon where nothing helps.
func TestWebDAVSongIsNotPatchedTogether(t *testing.T) {
	song := append([]byte("fLaC"), bytes.Repeat([]byte("abcdefgh"), 1<<20)...)
	n := 0
	changed := func() string { n++; return fmt.Sprintf(`"v%d"`, n) } // saved anew on the server meanwhile
	if got, _, err := davLoad(t, davSong(&goneFor{after: 5 << 20, gone: time.Second}, song, true, changed)); err == nil {
		t.Fatalf("a file that changed was joined to its older half (%d bytes)", len(got))
	}
	if _, _, err := davLoad(t, davSong(&goneFor{after: 5 << 20, gone: time.Second}, song, false, func() string { return `"one"` })); err == nil {
		t.Fatal("a server without ranges sent the whole file again and it was taken for the rest")
	}
	if _, took, err := davLoad(t, davSong(&goneFor{after: 5 << 20, gone: time.Hour}, song, true, func() string { return `"one"` })); err == nil || took > 15*time.Second {
		t.Fatalf("offline for good: %v after %s", err, took)
	}
}

// The DJ's own server is busy for a moment: his load waits as long as it asks for.
func TestWebDAVSongOutlivesABusyServer(t *testing.T) {
	song := append([]byte("fLaC"), bytes.Repeat([]byte("abcdefgh"), 1<<10)...)
	for _, c := range []struct {
		status, times int
		after         string
		ok            bool
	}{{503, 1, "", true}, {429, 2, "1", true}, {503, 3, "", false}, {429, 1, "60", false}, {404, 1, "", false}} {
		asked := 0
		got, took, err := davLoad(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if asked++; asked <= c.times {
				w.Header().Set("Retry-After", c.after)
				w.WriteHeader(c.status)
				return
			}
			w.Header().Set("Content-Type", "audio/flac")
			w.Write(song)
		}))
		if (err == nil && bytes.Equal(got, song)) != c.ok || took > 4*time.Second || !c.ok && c.times == 1 && asked != 1 {
			t.Errorf("%d for %d answers (Retry-After %q): %v after %s and %d requests", c.status, c.times, c.after, err, took, asked)
		}
	}
}

// Beatport's stream comes in segments of ten seconds: a lost moment costs none of them.
func TestBeatportStreamOutlivesAShortLossOfTheNetwork(t *testing.T) {
	line := &goneFor{after: 300 << 10, gone: 2 * time.Second}
	segment := bytes.Repeat([]byte{7}, 100<<10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if line.down() {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(segment)))
		line.send(w, segment)
	}))
	defer srv.Close()
	var list []hlsSegment
	for i := range 40 {
		list = append(list, hlsSegment{url: srv.URL + "/" + strconv.Itoa(i)})
	}
	got := 0
	if err := fetchSegments(WithLinePatience(t.Context()), nil, list, func(b []byte) error { got += len(b); return nil }); err != nil || got != 40*len(segment) {
		t.Fatalf("%d of %d bytes, %v", got, 40*len(segment), err)
	}
}

// Offline, a load says so soon however many services it asks, and a list at once.
func TestOfflineLoadGivesUpSoon(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	address := srv.URL
	srv.Close()
	var out any
	start := time.Now()
	if err := JSON(t.Context(), nil, "GET", address, nil, nil, &out); err == nil || time.Since(start) > 200*time.Millisecond {
		t.Fatalf("a list: %v after %s", err, time.Since(start))
	}
	ctx := WithLinePatience(t.Context())
	start = time.Now()
	for range 6 {
		if err := JSON(ctx, nil, "GET", address, nil, nil, &out); err == nil || !strings.Contains(err.Error(), "transport failed") {
			t.Fatalf("got %v", err)
		}
	}
	if took := time.Since(start); took > lineGoneLimit+4*time.Second {
		t.Fatalf("six services took %s to say the deck is offline", took)
	}
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	start = time.Now()
	if JSON(ctx, nil, "POST", address, nil, nil, &out); time.Since(start) > 200*time.Millisecond {
		t.Fatal("a POST must never be sent again")
	}
}
