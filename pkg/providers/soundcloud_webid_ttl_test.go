package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TTL is an optimization, not proof that the API stopped accepting the ID.
// An outage on the website/CDN must not prevent browsing the separate API.
func TestSoundCloudWebClientIDStaleOnSiteFailure(t *testing.T) {
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var siteCalls, apiCalls atomic.Int32
	var refuse atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			siteCalls.Add(1)
			w.WriteHeader(503)
		case "/tracks":
			apiCalls.Add(1)
			if r.URL.Query().Get("client_id") != id || refuse.Load() {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, `{"id":42}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	sc := &SoundCloud{SiteURL: srv.URL, WebURL: srv.URL}
	scWebMu.Lock()
	scWebIDs[srv.URL] = scWebIDEntry{id: id, fetchedAt: time.Now().Add(-2 * scWebIDTTL)}
	scWebMu.Unlock()
	t.Cleanup(func() { scWebMu.Lock(); delete(scWebIDs, srv.URL); scWebMu.Unlock() })
	var track struct{ ID int }
	for i := 0; i < 2; i++ {
		if err := sc.webGet(context.Background(), srv.URL+"/tracks", &track); err != nil || track.ID != 42 {
			t.Fatalf("cached ID accepted by API, but track lookup failed: id=%d err=%v", track.ID, err)
		}
	}
	if siteCalls.Load() != 1 || apiCalls.Load() != 2 {
		t.Fatalf("opportunistic refresh not backed off: site=%d api=%d", siteCalls.Load(), apiCalls.Load())
	}
	refuse.Store(true)
	if err := sc.webGet(context.Background(), srv.URL+"/tracks", &track); !errors.Is(err, StatusError(503)) || siteCalls.Load() != 2 || apiCalls.Load() != 3 {
		t.Fatalf("must not reuse a refused ID after renewal fails: err=%v site=%d api=%d", err, siteCalls.Load(), apiCalls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := sc.webClientID(ctx, false); got != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lookup returned %q, %v", got, err)
	}
}
