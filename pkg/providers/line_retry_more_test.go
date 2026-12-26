package providers

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// cutOnce sends the first half of song and hangs up; a request with Range gets rest.
func cutOnce(song []byte, validator func(http.Header), rest func(w http.ResponseWriter, r *http.Request, from int)) http.HandlerFunc {
	var asked atomic.Int32
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/flac")
		from := 0
		if v := r.Header.Get("Range"); v != "" {
			fmt.Sscanf(v, "bytes=%d-", &from)
			rest(w, r, from)
			return
		}
		validator(w.Header())
		w.Header().Set("Content-Length", strconv.Itoa(len(song)))
		if asked.Add(1) == 1 {
			w.Write(song[:len(song)/2])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		w.Write(song)
	}
}

func partial(w http.ResponseWriter, data []byte, from, to, size int) {
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, size))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusPartialContent)
	w.Write(data)
}

// The rest of a file is taken only from a server that says it is the rest of that file.
func TestOnlyTheRestOfTheSameFileIsJoined(t *testing.T) {
	old := append([]byte("fLaC"), bytes.Repeat([]byte("old-old-"), 1<<15)...)
	saved := append([]byte("fLaC"), bytes.Repeat([]byte("new-new-"), 1<<15)...)
	etag := func(h http.Header) { h.Set("ETag", `"v1"`) }
	for name, h := range map[string]http.HandlerFunc{
		// As a real server does: a Range with no If-Range, or a matching one, is served.
		"saved anew meanwhile": cutOnce(old, etag, func(w http.ResponseWriter, r *http.Request, from int) {
			if v := r.Header.Get("If-Range"); v != "" && v != `"v2"` {
				w.Write(saved)
				return
			}
			partial(w, saved[from:], from, len(saved)-1, len(saved))
		}),
		"another range": cutOnce(old, etag, func(w http.ResponseWriter, _ *http.Request, from int) {
			partial(w, old[:len(old)-from], 0, len(old)-from-1, len(old))
		}),
		"no ETag and no date": cutOnce(old, func(http.Header) {}, func(w http.ResponseWriter, _ *http.Request, from int) {
			partial(w, saved[from:], from, len(saved)-1, len(saved))
		}),
	} {
		if got, _, err := davLoad(t, h); err == nil {
			t.Errorf("%s: joined (%d bytes, the old file: %v)", name, len(got), bytes.Equal(got, old))
		}
	}
}

// Only a GET is sent again: a POST that got no answer may have been carried out.
func TestAPostThatGotNoAnswerIsSentOnce(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		asked.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	ctx := WithLinePatience(t.Context())
	var out any
	start := time.Now()
	if err := JSON(ctx, srv.Client(), "POST", srv.URL, nil, nil, &out); err == nil || asked.Load() != 1 || time.Since(start) > 200*time.Millisecond {
		t.Fatalf("POST: %v after %s and %d requests", err, time.Since(start), asked.Load())
	}
	asked.Store(0)
	if err := JSON(ctx, srv.Client(), "GET", srv.URL, nil, nil, &out); err == nil || asked.Load() < 2 {
		t.Fatalf("GET: %v and %d requests", err, asked.Load())
	}
}

// Cancel ends a wait at once, for a lost line and for a busy server.
func TestCancelEndsAWaitAtOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	for name, wait := range map[string]func(context.Context){
		"line": func(ctx context.Context) { LinePause(ctx, 4) },
		"busy": func(ctx context.Context) {
			var out any
			JSON(ctx, srv.Client(), "GET", srv.URL, nil, nil, &out)
		},
	} {
		ctx, cancel := context.WithCancel(WithLinePatience(t.Context()))
		time.AfterFunc(100*time.Millisecond, cancel)
		start := time.Now()
		wait(ctx)
		if took := time.Since(start); took > time.Second {
			t.Errorf("%s: cancelled after 100ms, returned after %s", name, took)
		}
	}
}
