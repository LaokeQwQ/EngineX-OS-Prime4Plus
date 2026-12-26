package webui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// A legacy helper offers no stream until it returns a finished-file URL.
// While transferring that file, the first request owns a Jobs-scoped download;
// a canceled deck waiter must not publish its prefix or abort another owner.
func TestAppleMusicStreamLegacyHelperPublication(t *testing.T) {
	var buf bytes.Buffer
	if err := testaudio.FLAC(&buf, testaudio.Song(2)); err != nil {
		t.Fatal(err)
	}
	for _, broken := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "short-transfer"}[broken], func(t *testing.T) {
			ctx, timeout := context.WithTimeout(context.Background(), 10*time.Second)
			defer timeout()
			preparing, prepared := make(chan struct{}), make(chan struct{})
			header := make(chan struct{})
			unblock := make(chan struct{})
			defer func() {
				select {
				case <-unblock:
				default:
					close(unblock)
				}
			}()
			var prepares, gets atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/download":
					if prepares.Add(1) == 1 {
						close(preparing)
					}
					select {
					case <-r.Context().Done():
						return
					case <-ctx.Done():
						return
					case <-prepared:
					}
					fmt.Fprint(w, `{"file":"/file","quality":{"lossless":true}}`)
				case "/file":
					first := gets.Add(1) == 1
					w.Header().Set("Content-Length", fmt.Sprint(buf.Len()))
					n := buf.Len() / 2
					w.Write(buf.Bytes()[:n])
					w.(http.Flusher).Flush()
					if first {
						close(header)
					}
					select {
					case <-r.Context().Done():
						return
					case <-ctx.Done():
						return
					case <-unblock:
					}
					if !broken {
						w.Write(buf.Bytes()[n:])
					}
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			dir := t.TempDir()
			j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dir}})
			defer j.Close()
			am := &providers.AppleMusic{HelperURL: srv.URL}
			j.applemusic = func() *providers.AppleMusic { return am }
			track := providers.Track{ID: "9001", Provider: "applemusic"}
			type result struct {
				p   string
				err error
			}
			done := make(chan result, 1)
			go func() { p, e := j.FetchNoImport(ctx, track); done <- result{p, e} }()
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-preparing:
			}
			if gets.Load() != 0 || j.File(track) != "" {
				t.Fatal("legacy helper exposed bytes without a file URL")
			}
			close(prepared)
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-header:
			}
			if p := j.File(track); p != "" {
				t.Fatalf("partial file advertised as complete: %q", p)
			}
			select {
			case <-done:
				t.Fatal("published before full transfer")
			default:
			}
			other, skip := context.WithCancel(ctx)
			skip()
			if p, e := j.FetchNoImport(other, track); p != "" || !errors.Is(e, context.Canceled) {
				t.Fatalf("canceled waiter: %q, %v", p, e)
			}
			close(unblock)
			var res result
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case res = <-done:
			}
			if broken {
				if res.err == nil || res.p != "" || j.File(track) != "" {
					t.Fatal("premature EOF published as complete")
				}
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range entries {
					if strings.HasPrefix(e.Name(), ".part-") || strings.HasSuffix(e.Name(), ".flac") {
						t.Fatalf("interrupted transfer left %s", e.Name())
					}
				}
			} else {
				if res.err != nil || res.p == "" {
					t.Fatalf("complete transfer: %q %v", res.p, res.err)
				}
				if p, e := j.FetchNoImport(ctx, track); e != nil || p != res.p {
					t.Fatalf("cache hit got %q, %v", p, e)
				}
			}
			if prepares.Load() != 1 || gets.Load() != 1 {
				t.Fatalf("helper called %d/%d times", prepares.Load(), gets.Load())
			}
		})
	}
}

func TestAppleMusicProgressiveFirstByteAndAtomicCache(t *testing.T) {
	var source bytes.Buffer
	if err := testaudio.FLAC(&source, testaudio.Song(2)); err != nil {
		t.Fatal(err)
	}
	for _, broken := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "truncated"}[broken], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			delivered := make(chan struct{})
			var deliveredOnce sync.Once
			release := make(chan struct{})
			var gets atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/download":
					fmt.Fprint(w, `{"file":"/file","quality":{"lossless":true}}`)
				case "/file":
					gets.Add(1)
					w.Header().Set("Content-Length", fmt.Sprint(source.Len()))
					n := source.Len() / 2
					_, _ = w.Write(source.Bytes()[:n])
					w.(http.Flusher).Flush()
					if !broken {
						<-release
						_, _ = w.Write(source.Bytes()[n:])
					}
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			dir := t.TempDir()
			j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dir}})
			defer j.Close()
			j.applemusic = func() *providers.AppleMusic { return &providers.AppleMusic{HelperURL: srv.URL} }
			track := providers.Track{ID: "progressive-1", Provider: "applemusic"}
			var gotMu sync.Mutex
			var got []byte
			done := make(chan struct {
				path string
				err  error
			}, 1)
			go func() {
				p, err := j.StreamAppleMusic(ctx, "", track, false, j.NASGen(), func(b []byte) error {
					gotMu.Lock()
					got = append(got, b...)
					deliveredOnce.Do(func() { close(delivered) })
					gotMu.Unlock()
					return nil
				}, nil)
				done <- struct {
					path string
					err  error
				}{p, err}
			}()
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-delivered:
			}
			gotMu.Lock()
			gotLen := len(got)
			gotMu.Unlock()
			if gotLen == 0 {
				t.Fatal("progressive stream did not deliver its first bytes")
			}
			if p := j.File(track); p != "" {
				t.Fatalf("partial progressive file advertised as complete: %q", p)
			}
			if !broken {
				select {
				case <-done:
					t.Fatal("progressive stream completed before the source")
				default:
				}
			}
			duplicate := make(chan struct {
				path string
				err  error
			}, 1)
			if !broken {
				go func() {
					p, err := j.StreamAppleMusic(ctx, "", track, false, j.NASGen(), nil, nil)
					duplicate <- struct {
						path string
						err  error
					}{p, err}
				}()
			}
			if !broken {
				close(release)
			}
			var result struct {
				path string
				err  error
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case result = <-done:
			}
			if broken {
				if result.err == nil || result.path != "" || j.File(track) != "" {
					t.Fatalf("truncated stream was cached: path=%q err=%v", result.path, result.err)
				}
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), ".part-") || strings.HasSuffix(entry.Name(), ".flac") {
						t.Fatalf("truncated stream left cache file %s", entry.Name())
					}
				}
			} else {
				if result.err != nil || result.path == "" {
					t.Fatalf("complete progressive stream: path=%q err=%v", result.path, result.err)
				}
				gotMu.Lock()
				payload := append([]byte(nil), got...)
				gotMu.Unlock()
				if !bytes.Equal(payload, source.Bytes()) {
					t.Fatalf("progressive payload mismatch: got %d want %d bytes", len(payload), source.Len())
				}
			}
			if gets.Load() != 1 {
				t.Fatalf("helper file requested %d times", gets.Load())
			}
			if !broken {
				select {
				case duplicateResult := <-duplicate:
					if duplicateResult.err != nil || duplicateResult.path != result.path {
						t.Fatalf("duplicate stream result: path=%q err=%v", duplicateResult.path, duplicateResult.err)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
		})
	}
}

func TestAppleMusicProgressiveSharesFetchFlightAndPublishesCoverSafely(t *testing.T) {
	var source bytes.Buffer
	if err := testaudio.FLAC(&source, testaudio.Song(3)); err != nil {
		t.Fatal(err)
	}
	cover := bytes.Buffer{}
	coverImage := image.NewRGBA(image.Rect(0, 0, 2, 2))
	coverImage.Set(0, 0, color.RGBA{R: 200, G: 20, B: 40, A: 255})
	if err := jpeg.Encode(&cover, coverImage, nil); err != nil {
		t.Fatal(err)
	}
	var coverHits atomic.Int32
	coverServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coverHits.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(cover.Bytes())
	}))
	defer coverServer.Close()
	first := make(chan struct{})
	release := make(chan struct{})
	var gets atomic.Int32
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/download":
			fmt.Fprint(w, `{"file":"/file","quality":{"lossless":true}}`)
		case "/file":
			gets.Add(1)
			w.Header().Set("Content-Length", fmt.Sprint(source.Len()))
			n := source.Len() / 2
			_, _ = w.Write(source.Bytes()[:n])
			w.(http.Flusher).Flush()
			close(first)
			<-release
			_, _ = w.Write(source.Bytes()[n:])
		case "/cover.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(cover.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer helper.Close()
	dir := t.TempDir()
	deemix := &deemixclient.Client{DownloadDir: dir, Media: coverServer.Client()}
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: deemix})
	defer j.Close()
	var callbackMode os.FileMode
	j.onFetched = func(_ providers.Track, path string) {
		if st, err := os.Stat(path); err == nil {
			callbackMode = st.Mode().Perm()
		}
	}
	j.applemusic = func() *providers.AppleMusic { return &providers.AppleMusic{HelperURL: helper.URL} }
	track := providers.Track{ID: "shared-1", Provider: "applemusic", Title: "Shared", Artist: "Artist", CoverURL: coverServer.URL + "/cover.jpg"}
	firstDone := make(chan struct {
		path string
		err  error
	}, 1)
	go func() {
		p, err := j.StreamAppleMusic(context.Background(), "stream-session", track, false, j.NASGen(), func([]byte) error { return nil }, nil)
		firstDone <- struct {
			path string
			err  error
		}{p, err}
	}()
	select {
	case <-first:
	case <-time.After(5 * time.Second):
		t.Fatal("progressive helper did not start")
	}
	fetchDone := make(chan struct {
		path string
		err  error
	}, 1)
	go func() {
		p, err := j.FetchAt(context.Background(), "range-session", track, false, j.NASGen())
		fetchDone <- struct {
			path string
			err  error
		}{p, err}
	}()
	select {
	case <-fetchDone:
		t.Fatal("FetchAt completed before the progressive source")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	firstResult := <-firstDone
	fetchResult := <-fetchDone
	if firstResult.err != nil || fetchResult.err != nil || firstResult.path == "" || firstResult.path != fetchResult.path {
		t.Fatalf("shared results: first=%q/%v fetch=%q/%v", firstResult.path, firstResult.err, fetchResult.path, fetchResult.err)
	}
	if gets.Load() != 1 {
		t.Fatalf("helper file requested %d times", gets.Load())
	}
	if coverHits.Load() != 1 {
		t.Fatalf("cover requested %d times", coverHits.Load())
	}
	st, err := os.Stat(firstResult.path)
	if err != nil {
		t.Fatalf("published permissions: stat=%v", err)
	}
	if st.Mode().Perm() != 0o644 {
		t.Fatalf("published permissions: mode=%o", st.Mode().Perm())
	}
	if callbackMode != 0o644 {
		t.Fatalf("onFetched observed mode=%o", callbackMode)
	}
	if q, err := deemixclient.Inspect(firstResult.path); err != nil || q.Format != "flac" {
		t.Fatalf("published quality: %+v %v", q, err)
	}
	if filepath.Ext(firstResult.path) != ".flac" {
		t.Fatalf("published path %q", firstResult.path)
	}
}

func TestAppleMusicProgressiveOwnerCancellationDoesNotAbortSubscriber(t *testing.T) {
	var source bytes.Buffer
	if err := testaudio.FLAC(&source, testaudio.Song(3)); err != nil {
		t.Fatal(err)
	}
	first := make(chan struct{})
	release := make(chan struct{})
	var gets atomic.Int32
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/download":
			fmt.Fprint(w, `{"file":"/file","quality":{"lossless":true}}`)
		case "/file":
			gets.Add(1)
			w.Header().Set("Content-Length", fmt.Sprint(source.Len()))
			n := source.Len() / 2
			_, _ = w.Write(source.Bytes()[:n])
			w.(http.Flusher).Flush()
			close(first)
			<-release
			_, _ = w.Write(source.Bytes()[n:])
		default:
			http.NotFound(w, r)
		}
	}))
	defer helper.Close()
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}})
	defer j.Close()
	j.applemusic = func() *providers.AppleMusic { return &providers.AppleMusic{HelperURL: helper.URL} }
	track := providers.Track{ID: "cancel-1", Provider: "applemusic"}
	ownerCtx, cancelOwner := context.WithCancel(context.Background())
	ownerDone := make(chan error, 1)
	go func() {
		_, err := j.StreamAppleMusic(ownerCtx, "owner", track, false, j.NASGen(), func([]byte) error { return nil }, nil)
		ownerDone <- err
	}()
	select {
	case <-first:
	case <-time.After(5 * time.Second):
		t.Fatal("progressive helper did not start")
	}
	subscriberDone := make(chan error, 1)
	go func() {
		_, err := j.FetchAt(context.Background(), "subscriber", track, false, j.NASGen())
		subscriberDone <- err
	}()
	cancelOwner()
	close(release)
	select {
	case err := <-ownerDone:
		if err != nil {
			t.Fatalf("owner cancellation aborted shared stream: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("owner did not finish")
	}
	select {
	case err := <-subscriberDone:
		if err != nil {
			t.Fatalf("subscriber did not receive completed cache: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("subscriber did not finish")
	}
	if gets.Load() != 1 {
		t.Fatalf("helper file requested %d times", gets.Load())
	}
}

func TestAppleMusicHTTPProgressiveAndRangeShareOneDownload(t *testing.T) {
	var source bytes.Buffer
	if err := testaudio.FLAC(&source, testaudio.Song(3)); err != nil {
		t.Fatal(err)
	}
	first := make(chan struct{})
	release := make(chan struct{})
	var gets atomic.Int32
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/download":
			fmt.Fprint(w, `{"file":"/file","quality":{"lossless":true}}`)
		case "/file":
			gets.Add(1)
			w.Header().Set("Content-Length", fmt.Sprint(source.Len()))
			n := source.Len() / 2
			_, _ = w.Write(source.Bytes()[:n])
			w.(http.Flusher).Flush()
			close(first)
			<-release
			_, _ = w.Write(source.Bytes()[n:])
		default:
			http.NotFound(w, r)
		}
	}))
	defer helper.Close()
	dir := t.TempDir()
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dir}})
	defer j.Close()
	ui := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), AppleMusicHelperURL: helper.URL}, j)
	defer ui.Close()
	id := ui.tidal.addTrack(trackRef{track: providers.Track{ID: "http-1", Provider: "applemusic", Title: "HTTP", Artist: "Artist"}})
	srv := httptest.NewServer(ui)
	defer srv.Close()
	client := srv.Client()
	streamReq, _ := http.NewRequest(http.MethodGet, srv.URL+fmt.Sprintf("/v1/stream/%d.flac", id), nil)
	streamResp, err := client.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}
	defer streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusOK {
		t.Fatalf("progressive HTTP status %d", streamResp.StatusCode)
	}
	firstBytes := make([]byte, 4)
	if _, err := io.ReadFull(streamResp.Body, firstBytes); err != nil {
		t.Fatalf("first bytes: %v", err)
	}
	if string(firstBytes) != "fLaC" {
		t.Fatalf("first bytes %q", firstBytes)
	}
	rangeReq, _ := http.NewRequest(http.MethodGet, srv.URL+fmt.Sprintf("/v1/stream/%d.flac", id), nil)
	rangeReq.Header.Set("Range", "bytes=0-3")
	rangeDone := make(chan struct {
		resp *http.Response
		err  error
	}, 1)
	go func() {
		resp, err := client.Do(rangeReq)
		rangeDone <- struct {
			resp *http.Response
			err  error
		}{resp, err}
	}()
	select {
	case <-rangeDone:
		t.Fatal("Range request completed before the shared source")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	body, err := io.ReadAll(streamResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(append(firstBytes, body...), source.Bytes()) {
		t.Fatalf("progressive HTTP body mismatch: got %d want %d bytes", len(firstBytes)+len(body), source.Len())
	}
	var rangeResult struct {
		resp *http.Response
		err  error
	}
	select {
	case rangeResult = <-rangeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Range request did not finish")
	}
	if rangeResult.err != nil {
		t.Fatal(rangeResult.err)
	}
	defer rangeResult.resp.Body.Close()
	rangeBody, err := io.ReadAll(rangeResult.resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if rangeResult.resp.StatusCode != http.StatusPartialContent || !bytes.Equal(rangeBody, source.Bytes()[:4]) {
		t.Fatalf("Range response: status=%d body=%q", rangeResult.resp.StatusCode, rangeBody)
	}
	if gets.Load() != 1 {
		t.Fatalf("helper file requested %d times", gets.Load())
	}
}

func TestAppleMusicProgressiveRejectsNonFLACBeforeDelivery(t *testing.T) {
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/download":
			fmt.Fprint(w, `{"file":"/file","quality":{"lossless":true}}`)
		case "/file":
			body := []byte("ID3-not-flac")
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer helper.Close()
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}})
	defer j.Close()
	j.applemusic = func() *providers.AppleMusic { return &providers.AppleMusic{HelperURL: helper.URL} }
	var delivered atomic.Int32
	path, err := j.StreamAppleMusic(context.Background(), "", providers.Track{ID: "bad-header", Provider: "applemusic"}, false, j.NASGen(), func([]byte) error {
		delivered.Add(1)
		return nil
	}, nil)
	if err == nil || path != "" || delivered.Load() != 0 {
		t.Fatalf("non-FLAC stream: path=%q err=%v delivered=%d", path, err, delivered.Load())
	}
}

func TestAppleMusicStreamCacheHitQueuesGuestImport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "applemusic-cache-hit.flac")
	var audio bytes.Buffer
	if err := testaudio.FLAC(&audio, testaudio.Song(3)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, audio.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := chmodStreamPerm(path, 0o644); err != nil {
		t.Fatal(err)
	}
	track := providers.Track{ID: "cache-hit", Provider: "applemusic", Title: "Cached"}
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dir}, Library: smbTestImporter{}})
	defer j.Close()
	got, err := j.StreamAppleMusic(context.Background(), "guest-session", track, true, j.NASGen(), nil, nil)
	if err != nil || got != path {
		t.Fatalf("cache hit: path=%q err=%v", got, err)
	}
	queued := false
	for _, job := range j.List() {
		if job.Track.ID == track.ID && job.Playlist == providers.GuestPlaylist {
			queued = true
			break
		}
	}
	if !queued {
		t.Fatalf("cache hit did not queue guest import: %+v", j.List())
	}
}
