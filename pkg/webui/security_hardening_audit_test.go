package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// A sentinel at each mux makes the trust boundary observable without starting
// the real server, contacting a device, or running a state-changing handler.
func TestSecurityAuditListenerContracts(t *testing.T) {
	const deck, console = "/v1/enginex/audit-sentinel", "/api/audit-sentinel"
	s := &Server{cfg: Config{AccessToken: "TEST-CODE"}, mux: http.NewServeMux(), authFails: make(map[string]*authStrike)}
	s.tidal = &tidalGateway{s: s, mux: http.NewServeMux()}
	h := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	s.mux.HandleFunc(console, h)
	s.tidal.mux.HandleFunc(deck, h)
	for _, tc := range []struct {
		name, path, peer, relay, origin string
		forward, login                  bool
		want                            int
	}{
		{"deck-local", deck, "127.0.0.1:1234", "", "", false, false, 204},
		{"deck-ipv6", deck, "[::1]:1234", "", "", false, false, 204},
		{"deck-not-on-lan-listener", deck, "192.0.2.10:1234", "", "", false, false, 403},
		{"deck-no-tunnel", deck, "127.0.0.1:1234", "Cf-Ray", "", false, false, 403},
		{"deck-not-on-forward", deck, "127.0.0.1:1234", "", "", true, true, 404},
		{"console-needs-login", console, "192.0.2.10:1234", "", "", false, false, 401},
		{"forward-console-needs-login", console, "127.0.0.1:1234", "", "", true, false, 401},
		{"console-same-origin", console, "192.0.2.10:1234", "", "https://console.invalid", false, true, 204},
		{"console-different-origin", console, "192.0.2.10:1234", "", "https://other.invalid", false, true, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "https://console.invalid"+tc.path, nil)
			r.RemoteAddr = tc.peer
			if tc.login {
				r.Header.Set("Authorization", "Bearer "+s.cfg.AccessToken)
			}
			if tc.relay != "" {
				r.Header.Set(tc.relay, "fixture")
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			var handler http.Handler = s
			if tc.forward {
				handler = s.ForwardHandler()
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d cache-control=%q", w.Code, w.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestSecurityAuditConsoleCookiePersistence(t *testing.T) {
	state := t.TempDir()
	s := &Server{cfg: Config{StateDir: state}}
	r := httptest.NewRequest(http.MethodGet, "https://console.invalid/", nil)
	w := httptest.NewRecorder()
	if !s.setConsoleCookie(w, r) {
		t.Fatal("could not issue session")
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies", len(cookies))
	}
	c := cookies[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatal("unexpected HTTPS cookie flags")
	}
	file := filepath.Join(state, consoleSessionsFile)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("session store mode=%v", info.Mode().Perm())
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var persisted map[string]json.RawMessage
	if err := json.Unmarshal(b, &persisted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), c.Value) || len(persisted) != 1 || persisted[consoleTokenHash(c.Value)] == nil {
		t.Fatal("expected digest-only store")
	}
	var fresh consoleSessions
	if !fresh.valid(state, c.Value) {
		t.Fatal("new reader could not restore session")
	}
}

func TestSecurityAuditGuestProviderHasNoOwnerCookieStore(t *testing.T) {
	dir := t.TempDir()
	s := &Server{cfg: Config{StateDir: dir}}
	if err := providers.SaveJSON(filepath.Join(dir, "netease-owner.json"), map[string]any{"UserID": 19, "Cookie": "owner-fixture"}); err != nil {
		t.Fatal(err)
	}
	create := func(guest bool) *providers.Netease {
		t.Helper()
		p, err := s.makeProvider("netease", guest, "")
		if err != nil {
			t.Fatal(err)
		}
		return p.(*providers.Netease)
	}
	owner, a, b := create(false), create(true), create(true)
	if !owner.LoggedIn() || owner.CookiePath == "" || a == b || a.LoggedIn() || b.LoggedIn() || a.CookiePath != "" || b.CookiePath != "" {
		t.Fatal("unexpected owner/guest isolation")
	}
}

func TestSecurityAuditJSONContract(t *testing.T) {
	const doc = `{"value":true}`
	atLimit := doc + strings.Repeat(" ", (16<<10)-len(doc))
	for _, tc := range []struct {
		name, body string
		wantOK     bool
	}{
		{"single", doc, true},
		{"inclusive-limit", atLimit, true},
		{"over-limit", atLimit + " ", false},
		{"unknown-field", `{"extra":true}`, false},
		{"second-document", doc + " " + doc, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v struct {
				Value bool `json:"value"`
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/api/audit-sentinel", strings.NewReader(tc.body))
			if got := input(w, r, &v); got != tc.wantOK {
				t.Fatalf("accepted=%v; want %v", got, tc.wantOK)
			}
			if tc.wantOK {
				if !v.Value {
					t.Fatal("allowed field not decoded")
				}
				return
			}
			var e struct {
				Error string `json:"error"`
			}
			if w.Code != http.StatusBadRequest || w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &e) != nil || e.Error != "invalid JSON request" {
				t.Fatal("expected a generic JSON schema error")
			}
		})
	}
}
