package deemixclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type rangeReply func(*http.Request) *http.Response

func (f rangeReply) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

func TestSaveSplitChecksEveryRangeBeforePublishing(t *testing.T) {
	// Each half, or even two copies of the first half, passes MP3 inspection.
	first := mp3Frames(14, 4)
	second := bytes.Clone(first)
	second[12] = 42
	n := len(first)
	for _, tc := range []string{"repeated", "missing", "different-total", "different-etag", "retry"} {
		t.Run(tc, func(t *testing.T) {
			var follows atomic.Int32
			var ifRange atomic.Bool
			c := &Client{DownloadDir: t.TempDir(), AllowLossy: true}
			c.Media = &http.Client{Transport: rangeReply(func(r *http.Request) *http.Response {
				h := http.Header{}
				h.Set("ETag", `"one"`)
				start, size, body := 0, 2*n, first
				if !strings.HasPrefix(r.Header.Get("Range"), "bytes=0-") {
					attempt := follows.Add(1)
					ifRange.Store(r.Header.Get("If-Range") == `"one"`)
					start, body = n, second
					switch tc {
					case "repeated", "retry":
						if tc == "repeated" || attempt == 1 {
							start, body = 0, first
						}
					case "different-total":
						size++
					case "different-etag":
						h.Set("ETag", `"two"`)
					}
				}
				if start == 0 || tc != "missing" {
					h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+n-1, size))
				}
				return &http.Response{StatusCode: 206, Header: h, ContentLength: int64(n), Body: io.NopCloser(bytes.NewReader(body))}
			})}
			path := filepath.Join(c.DownloadDir, "soundcloud-42.mp3")
			previous := mp3Frames(14, 3)
			if err := os.WriteFile(path, previous, 0600); err != nil {
				t.Fatal(err)
			}
			dl, err := c.SaveSplit(context.Background(), "soundcloud-42", "https://audio.invalid/track")
			got, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc == "retry" {
				if err != nil || dl == nil || follows.Load() != 2 || !bytes.Equal(got, append(bytes.Clone(first), second...)) {
					t.Fatalf("failed to recover byte-exact original: followups=%d err=%v", follows.Load(), err)
				}
			} else if err == nil || dl != nil || !bytes.Equal(got, previous) {
				t.Fatalf("bad range replaced prior track: err=%v bytes=%d want=%d", err, len(got), len(previous))
			}
			if !ifRange.Load() {
				t.Fatal("follow-up lost strong If-Range validator")
			}
			if parts, err := filepath.Glob(filepath.Join(c.DownloadDir, ".part-*")); err != nil || len(parts) != 0 {
				t.Fatalf("temporary files %v: %v", parts, err)
			}
		})
	}
}

func TestSavePartsMustNotDropEmptyMiddleSegment(t *testing.T) {
	first := mp3Frames(14, 4)
	middle := mp3Frames(14, 4)
	middle[12] = 42
	for _, tc := range []string{"empty", "recover"} {
		t.Run(tc, func(t *testing.T) {
			var attempts atomic.Int32
			c := &Client{DownloadDir: t.TempDir(), AllowLossy: true}
			c.Media = &http.Client{Transport: rangeReply(func(r *http.Request) *http.Response {
				body := first
				if r.URL.Path == "/2" {
					n := attempts.Add(1)
					body = nil
					if tc == "recover" && n > 1 {
						body = middle
					}
				}
				return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(bytes.NewReader(body))}
			})}
			urls := []string{"https://audio.invalid/1", "https://audio.invalid/2", "https://audio.invalid/3"}
			dl, err := c.SaveParts(context.Background(), "soundcloud-42", "mp3", urls)
			if tc == "empty" {
				if err == nil || dl != nil || c.Cached("soundcloud-42") != nil {
					t.Fatal("missing middle segment cached as a complete set")
				}
				return
			}
			if err != nil || dl == nil {
				t.Fatalf("retry: %v", err)
			}
			got, err := os.ReadFile(dl.Path)
			if err != nil || !bytes.Equal(got, bytes.Join([][]byte{first, middle, first}, nil)) {
				t.Fatalf("bad recovered stream: bytes=%d attempts=%d err=%v", len(got), attempts.Load(), err)
			}
		})
	}
}
