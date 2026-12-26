package webui

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// #570: on Wi-Fi that leads nowhere the renewal of a stored TIDAL login waited 20 s and more for a name lookup nobody answers, each time Engine
// asked, and everything else in TIDAL's place (a CDJ on the cable, a NAS) waited behind it. The answer has to come soon, the login has to stay,
// and once there is a way out the renewal goes through.
func TestTidalRenewalDoesNotWaitForADeadNetwork(t *testing.T) {
	wait, rest := tidalConnectTimeout, tidalDeadRest
	tidalConnectTimeout, tidalDeadRest = 200*time.Millisecond, 1500*time.Millisecond
	t.Cleanup(func() { tidalConnectTimeout, tidalDeadRest = wait, rest })

	var grants, dials atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/oauth2/token" {
			grants.Add(1)
			io.WriteString(w, `{"access_token":"fresh-access","refresh_token":"fresh-refresh","token_type":"Bearer","expires_in":86400,"user":{"userId":7,"countryCode":"US"}}`)
			return
		}
		io.WriteString(w, `{"sessionId":"s","userId":7,"countryCode":"US"}`)
	}))
	defer up.Close()
	var online atomic.Bool
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		if online.Load() {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
		<-ctx.Done() // the router takes the packet and nothing ever comes back
		return nil, ctx.Err()
	}}
	dir := t.TempDir()
	authFile := filepath.Join(dir, "tidal-auth.json")
	if err := os.WriteFile(authFile, []byte(`{"accessToken":"old-access","refreshToken":"old-refresh"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(Config{StateDir: dir, UIDir: t.TempDir(), TidalAPIURL: up.URL, TidalAuthURL: up.URL, HTTP: &http.Client{Transport: transport}}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	uiPost(t, srv.URL, "scope=tidal")

	renew := func() (int, time.Duration) {
		t.Helper()
		client := &http.Client{Timeout: 5 * time.Second}
		start := time.Now()
		resp, err := client.PostForm(srv.URL+"/au/oauth2/token", map[string][]string{"grant_type": {"refresh_token"}, "refresh_token": {"old-refresh"}})
		if err != nil {
			t.Fatalf("Engine still waits after %s: %v", time.Since(start).Round(time.Millisecond), err)
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, time.Since(start)
	}
	if code, took := renew(); code != http.StatusServiceUnavailable || took > 2*time.Second {
		t.Fatalf("the first renewal: HTTP %d after %s, want 503 after two short waits", code, took)
	}
	asked := dials.Load()
	if asked < 2 {
		t.Fatalf("a renewal gave up after %d connection(s): one lost packet is no dead network", asked)
	}
	if code, took := renew(); code != http.StatusServiceUnavailable || dials.Load() != asked {
		t.Fatalf("the next renewal: HTTP %d after %s and %d more connection(s), want 503 at once", code, took, dials.Load()-asked)
	}
	if b, err := os.ReadFile(authFile); err != nil || string(b) != `{"accessToken":"old-access","refreshToken":"old-refresh"}` || grants.Load() != 0 {
		t.Fatalf("the login changed without a network: %q %v, %d grants sent", b, err, grants.Load())
	}

	online.Store(true)
	time.Sleep(tidalDeadRest + 50*time.Millisecond)
	if code, took := renew(); code != http.StatusOK || grants.Load() != 1 {
		t.Fatalf("with a network again: HTTP %d after %s, %d grants sent, want 200 and one", code, took, grants.Load())
	}
}

// A dialer that connects, is refused or is cancelled by its caller has not run into a dead network.
func TestTidalDialerOnlyRestsAfterWaits(t *testing.T) {
	var result error
	d := &tidalDialer{dial: func(ctx context.Context, _, _ string) (net.Conn, error) { return nil, result }}
	result = &net.OpError{Op: "dial", Err: os.ErrPermission}
	for range 5 {
		if _, err := d.DialContext(t.Context(), "tcp", "x:1"); err != result {
			t.Fatalf("a refused connection: %v", err)
		}
	}
	d.dial = func(ctx context.Context, _, _ string) (net.Conn, error) { return nil, ctx.Err() }
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	for range 5 {
		d.DialContext(gone, "tcp", "x:1")
	}
	if d.waits != 0 || !d.rest.IsZero() {
		t.Fatalf("rests after %d waits until %s", d.waits, d.rest)
	}
}
