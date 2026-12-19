package deezer

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Return a few bytes at a time, well below one full stripe. If stall is
// true the body then waits for the request to be cancelled, like net/http.
type pacedBody struct {
	ctx   context.Context
	gaps  []time.Duration
	stall bool
}

func (b *pacedBody) Read(p []byte) (int, error) {
	if len(b.gaps) == 0 {
		if !b.stall {
			return 0, io.EOF
		}
		<-b.ctx.Done()
		return 0, b.ctx.Err()
	}
	select {
	case <-time.After(b.gaps[0]):
		b.gaps = b.gaps[1:]
		return copy(p, "data"), nil
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
}

func TestDirectMediaProgress(t *testing.T) {
	for _, tc := range []struct {
		name    string
		gaps    []time.Duration
		stall   bool
		parent  time.Duration
		elapsed time.Duration
		ok      bool
	}{
		{"no body", nil, true, 0, 30 * time.Second, false},
		{"stalled after progress", []time.Duration{0, 20 * time.Second, 20 * time.Second}, true, 0, 70 * time.Second, false},
		{"slow but moving", []time.Duration{20 * time.Second, 20 * time.Second, 20 * time.Second}, false, 0, time.Minute, true},
		{"parent wins", []time.Duration{0}, true, 7 * time.Second, 7 * time.Second, false},
		{"overall cap", repeatGaps(20, 19*time.Second), false, 0, 5 * time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				s := &Session{hc: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					body := &pacedBody{ctx: r.Context(), gaps: tc.gaps, stall: tc.stall}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(body), ContentLength: -1}, nil
				})}}
				ctx := context.Background()
				if tc.parent > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.parent)
					defer cancel()
				}
				dst := filepath.Join(dir, "track.flac")
				start := time.Now()
				err := s.fetchDecrypt(ctx, "https://media.invalid/track", "123", dst)
				if got := time.Since(start); got != tc.elapsed {
					t.Errorf("elapsed %v, want %v", got, tc.elapsed)
				}
				if (err == nil) != tc.ok {
					t.Fatalf("success=%v, want %v", err == nil, tc.ok)
				}
				if tc.ok {
					if b, err := os.ReadFile(dst); err != nil || string(b) != strings.Repeat("data", len(tc.gaps)) {
						t.Fatal("partial or missing output")
					}
				} else if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
					t.Fatal("failed transfer left audio or a temporary file")
				}
			})
		})
	}
}

func repeatGaps(n int, d time.Duration) []time.Duration {
	gaps := make([]time.Duration, n)
	for i := range gaps {
		gaps[i] = d
	}
	return gaps
}

func TestDirectMediaStallAllowsFallback(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "track.flac")
	synctest.Test(t, func(t *testing.T) {
		mediaCalls := 0
		s := &Session{Lossless: true, hc: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body io.Reader
			switch r.URL.Host {
			case "www.deezer.com":
				body = strings.NewReader(`{"results":{"SNG_ID":"123","TRACK_TOKEN":"a","FALLBACK":{"SNG_ID":"456","TRACK_TOKEN":"b"}}}`)
			case "media.deezer.com":
				mediaCalls++
				body = strings.NewReader(`{"data":[{"media":[{"format":"FLAC","sources":[{"url":"https://media.invalid/track"}]}]}]}`)
			case "media.invalid":
				if mediaCalls == 1 {
					body = &pacedBody{ctx: r.Context(), gaps: []time.Duration{0}, stall: true}
				} else {
					body = strings.NewReader("fallback")
				}
			default:
				t.Fatal("unexpected request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(body), ContentLength: -1}, nil
		})}}
		start := time.Now()
		format, err := s.DownloadTrack(context.Background(), "123", dst, DownloadOptions{Bitrate: 9})
		if got := time.Since(start); got != 30*time.Second {
			t.Errorf("fallback completed at %v, want 30s", got)
		}
		if err != nil || mediaCalls != 2 || format != "flac" {
			t.Fatal("fallback did not complete after stalled primary")
		}
		if b, err := os.ReadFile(dst); err != nil || string(b) != "fallback" {
			t.Fatal("fallback output was not published intact")
		}
	})
}
