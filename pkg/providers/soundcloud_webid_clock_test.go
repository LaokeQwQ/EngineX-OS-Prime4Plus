package providers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type webID392Transport func(*http.Request) (*http.Response, error)

func (f webID392Transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Use a virtual clock and an in-memory transport, not an implementation-specific
// cache timestamp or a live website. A public client ID can rotate while the
// process and site stay up. Later, a short site outage must not disable an ID
// that the API still accepts.
func TestWebID392RotationAndOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const site = "https://webid392.invalid"
		const a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		const b = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		id := a
		requests := 0
		unavailable := false
		h := &http.Client{Transport: webID392Transport(func(r *http.Request) (*http.Response, error) {
			var body string
			code := http.StatusOK
			switch r.URL.Path {
			case "/":
				requests++
				if unavailable {
					code = http.StatusServiceUnavailable
				} else {
					body = `<script src="` + site + `/site.js"></script>`
				}
			case "/site.js":
				body = fmt.Sprintf(`client_id:"%s"`, id)
			default:
				t.Fatalf("unexpected request: %s", r.URL)
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})}
		defer func() { scWebMu.Lock(); delete(scWebIDs, site); scWebMu.Unlock() }()
		sc := &SoundCloud{SiteURL: site, HTTP: h}
		check := func(want string, n int) {
			t.Helper()
			got, err := sc.webClientID(context.Background(), false)
			if err != nil || got != want || requests != n {
				t.Fatalf("ID=%q, site requests=%d, error=%v; want %q, %d requests", got, requests, err, want, n)
			}
		}
		check(a, 1)
		id = b
		time.Sleep(23 * time.Hour)
		check(a, 1)
		time.Sleep(time.Hour)
		check(b, 2)
		unavailable = true
		time.Sleep(24 * time.Hour)
		check(b, 3)
		check(b, 3)
		if _, err := sc.webClientID(context.Background(), true); err == nil {
			t.Fatal("explicit rejection must not fall back to cached ID")
		}
	})
}

// An older scrape that finishes last must not replace the ID a newer scrape
// already published (#106).
func TestSoundCloudWebClientIDOlderScrapeDoesNotOverwriteNewer(t *testing.T) {
	const site = "https://in-memory-refresh.invalid"
	const old = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const fresh = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	scWebMu.Lock()
	scWebIDs[site] = scWebIDEntry{id: "stale", fetchedAt: time.Now().Add(-48 * time.Hour)}
	scWebMu.Unlock()
	defer func() {
		scWebMu.Lock()
		delete(scWebIDs, site)
		scWebMu.Unlock()
	}()
	reached := make(chan struct{})
	release := make(chan struct{})
	var sites atomic.Int32
	h := &http.Client{Transport: webID392Transport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/":
			body = fmt.Sprintf("<script src=\"%s/%d.js\"></script>", site, sites.Add(1))
		case "/1.js":
			close(reached)
			<-release
			body = fmt.Sprintf("client_id:\"%s\"", old)
		case "/2.js":
			body = fmt.Sprintf("client_id:\"%s\"", fresh)
		default:
			return nil, fmt.Errorf("unexpected path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	sc := &SoundCloud{SiteURL: site, HTTP: h}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = sc.webClientID(context.Background(), false)
	}()
	<-reached
	got, err := sc.webClientID(context.Background(), false)
	close(release)
	<-done
	if got != fresh || err != nil {
		t.Fatalf("rotation not observed: %q %v", got, err)
	}
	if id, err := sc.webClientID(context.Background(), false); id != fresh || err != nil {
		t.Fatalf("older overlapping success replaced the newer public ID: %q %v (site fetches=%d)", id, err, sites.Load())
	}
}
