package webui

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAuthBoundedStrikeAccounting(t *testing.T) {
	s := &Server{authFails: map[string]*authStrike{}}
	now := time.Now()
	for i := 0; i < authEntryBudget; i++ {
		s.authFails[fmt.Sprint(i)] = &authStrike{first: now}
	}
	existing := httptest.NewRequest("GET", "/", nil)
	existing.RemoteAddr = "0"
	s.authFails["0"].until = now.Add(time.Minute)
	req := httptest.NewRequest("GET", "/", nil)
	match := func() bool { return false }
	var wg sync.WaitGroup
	for i := 0; i < authMaxFails; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); s.tryAuthCheck(req, match) }()
	}
	wg.Wait()
	if len(s.authFails) != authEntryBudget || !s.isAuthLocked(existing) || !s.isAuthLocked(req) {
		t.Fatal("bounded map or independent/shared penalty lost")
	}
	if ok, locked := s.tryAuthCheck(req, func() bool { return true }); ok || !locked {
		t.Fatal("overflow penalty was bypassed")
	}
	s.authOverflow = authStrike{}
	s.authFails["1"].first = now.Add(-2 * authWindow)
	// At capacity the next sweep should not run before its deadline.
	s.tryAuthCheck(req, match)
	if s.authFails["1"] == nil || len(s.authFails) != authEntryBudget {
		t.Fatal("sweep ran early")
	}
	s.authSweepAfter = time.Time{}
	s.tryAuthCheck(req, match)
	if s.authFails["1"] != nil || s.authFails[authKey(req)] == nil || !s.isAuthLocked(existing) {
		t.Fatal("sweep did not reclaim only expired state")
	}
}

func TestSecurityAuditBrowserOriginTuples(t *testing.T) {
	s := &Server{cfg: Config{PublicURL: "https://configured.example"}}
	m := &TunnelManager{enabled: true, status: "running", publicURL: "https://quick.trycloudflare.com"}
	tunnelManagers.Store(s, m)
	defer tunnelManagers.Delete(s)
	for _, tc := range []struct {
		host, origin             string
		tls, loop, forward, want bool
	}{
		{"Deck.Test", "http://deck.test:80", false, false, false, true},
		{"deck.test", "https://deck.test", false, false, false, false},
		{"deck.test", "https://deck.test:443", true, false, false, true},
		{"deck.test:8443", "https://deck.test", true, false, false, false},
		{"[::1]:8080", "http://[::1]:8080", false, true, false, true},
		{"configured.example", "https://configured.example", false, true, true, true},
		{"configured.example", "https://configured.example", false, false, false, false},
		{"quick.trycloudflare.com", "https://quick.trycloudflare.com", false, true, true, true},
		{"quick.trycloudflare.com", "https://quick.trycloudflare.com", false, true, false, false},
		{"deck.tail:8080", "http://deck.tail:8080", false, true, true, true},
	} {
		r := httptest.NewRequest("POST", "/", nil)
		r.Host = tc.host
		if tc.tls {
			r.TLS = &tls.ConnectionState{}
		}
		if tc.loop {
			r.RemoteAddr = "127.0.0.1:32100"
		}
		if tc.forward {
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.TCPAddrFromAddrPort(netip.MustParseAddrPort(ForwardAddr))))
		}
		r.Header.Set("X-Forwarded-Proto", "https")
		if got := s.matchesBrowserOrigin(r, tc.origin); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
	}
	m.token = "configured"
	m.publicURL = ""
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "127.0.0.1:32100"
	r.Host = "unregistered.example"
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.TCPAddrFromAddrPort(netip.MustParseAddrPort(ForwardAddr))))
	if s.matchesBrowserOrigin(r, "http://unregistered.example") || s.matchesBrowserOrigin(r, "https://unregistered.example") {
		t.Fatal("ambiguous named tunnel needs an explicit public URL")
	}
}

func TestConsoleSessionStoreSizeBoundary(t *testing.T) {
	dir := t.TempDir()
	key := strings.Repeat("a", 64)
	doc := fmt.Sprintf("{%q:\"2099-01-01T00:00:00Z\"}", key)
	for _, n := range []int{64 << 10, (64 << 10) + 1} {
		if err := os.WriteFile(filepath.Join(dir, consoleSessionsFile), []byte(doc+strings.Repeat(" ", n-len(doc))), 0600); err != nil {
			t.Fatal(err)
		}
		c := consoleSessions{}
		c.loadLocked(dir)
		if _, ok := c.m[key]; ok != (n == 64<<10) {
			t.Errorf("length %d, present %v", n, ok)
		}
	}
}

func TestOfflineLibraryStrictJSONCommands(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct {
		handler http.HandlerFunc
		budget  int
	}{{s.handleOfflineRemove, 16 << 10}, {s.handleOfflinePrepare, 16 << 10}, {s.handleOfflineDownload, 512 << 10}} {
		for _, body := range []string{`{"unused":true}`, "{} {}", "{}" + strings.Repeat(" ", tc.budget-1)} {
			r := httptest.NewRequest("POST", "/", strings.NewReader(body))
			r.RemoteAddr = "127.0.0.1:10100"
			w := httptest.NewRecorder()
			tc.handler(w, r)
			if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid JSON request") {
				t.Fatalf("budget %d / %d bytes: %d %q", tc.budget, len(body), w.Code, w.Body.String())
			}
		}
		// A documented, single command remains valid JSON right at this route's cap.
		req := httptest.NewRequest("POST", "/", strings.NewReader("{}"+strings.Repeat(" ", tc.budget-2)))
		var v struct{}
		if !inputBounded(httptest.NewRecorder(), req, &v, int64(tc.budget)) {
			t.Fatal("exact cap was rejected")
		}
	}
}

func TestSecurityAuditOriginNativeAndPhoneExceptions(t *testing.T) {
	s := &Server{mux: http.NewServeMux()}
	s.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	for _, tc := range []struct {
		path    string
		origins []string
		status  int
	}{
		{"/", nil, 204}, {"/", []string{"null"}, 204},
		{"/m/confirm", []string{"https://phone.example"}, 204},
		{"/spotify-connect", []string{"https://phone.example"}, 204},
		{"/", []string{"null", "http://example.com"}, 403},
	} {
		req := httptest.NewRequest("POST", tc.path, nil)
		for _, v := range tc.origins {
			req.Header.Add("Origin", v)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%s %v: got %d", tc.path, tc.origins, w.Code)
		}
	}
}
