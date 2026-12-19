package webui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// Table tests describe the validator's accepted language without spinning up
// a listener, issuing an HTTP request, or touching deck or authentication state.
func TestLocalControlOriginContract(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		origins      []string
		want         bool
	}{
		{"native", "http://deck.local", nil, true},
		{"http default", "http://deck.local", []string{"http://DECK.local:80"}, true},
		{"https default", "https://deck.local:443", []string{"https://DECK.local"}, true},
		{"explicit port", "https://deck.local:8443", []string{"https://deck.local:8443"}, true},
		{"IPv6", "http://[::1]:80", []string{"http://[0:0:0:0:0:0:0:1]"}, true},
		{"opaque", "http://deck.local", []string{"null"}, false},
		{"empty", "http://deck.local", []string{""}, false},
		{"duplicates", "http://deck.local", []string{"http://deck.local", "http://deck.local"}, false},
		{"list", "http://deck.local", []string{"http://deck.local http://deck.local"}, false},
		{"combined fields", "http://deck.local", []string{"http://deck.local,http://deck.local"}, false},
		{"other scheme", "http://deck.local", []string{"https://deck.local"}, false},
		{"other port", "https://deck.local", []string{"https://deck.local:444"}, false},
		{"other host", "https://deck.local", []string{"https://other.local"}, false},
		{"relative", "http://deck.local", []string{"//deck.local"}, false},
		{"no host", "http://deck.local", []string{"http://"}, false},
		{"unsupported", "http://deck.local", []string{"file://deck.local"}, false},
		{"userinfo", "http://deck.local", []string{"http://name@deck.local"}, false},
		{"path", "http://deck.local", []string{"http://deck.local/"}, false},
		{"query", "http://deck.local", []string{"http://deck.local?"}, false},
		{"fragment", "http://deck.local", []string{"http://deck.local#"}, false},
		{"empty port", "http://deck.local", []string{"http://deck.local:"}, false},
		{"out of range port", "http://deck.local", []string{"http://deck.local:65536"}, false},
		{"malformed IPv6", "http://[::1]", []string{"http://[:::1]"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, tc.target, nil)
			for _, origin := range tc.origins {
				r.Header.Add("Origin", origin)
			}
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set("X-Forwarded-Host", "other.local")
			r.Header.Set("X-Forwarded-Port", "444")
			if got := localControlOriginOK(r); got != tc.want {
				t.Errorf("accepted = %t; want %t", got, tc.want)
			}
		})
	}
}

// Both handlers accept an ordinary same-origin console and a headerless native
// client. No listener, peers or real deck state are needed for either action.
func TestLocalControlOriginHandlerCompatibility(t *testing.T) {
	s := &Server{cfg: Config{UIDir: filepath.Join(t.TempDir(), "ui")}}
	for _, tc := range []struct {
		name, body string
		handler    http.HandlerFunc
		want       int
	}{
		{"deck-share", `{"action":"undo"}`, s.deckShareControl, http.StatusConflict}, // empty journal
		{"settings-copy", `{"action":"cancel"}`, s.settingsCopyControl, http.StatusOK},
	} {
		for _, origin := range []string{"http://DECK.local:80", ""} {
			r := httptest.NewRequest(http.MethodPost, "http://deck.local", strings.NewReader(tc.body))
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			w := httptest.NewRecorder()
			tc.handler(w, r)
			if w.Code != tc.want || tc.name == "deck-share" && !strings.Contains(w.Body.String(), "no copied logins to undo") {
				t.Errorf("%s, origin %q: got %d %s", tc.name, origin, w.Code, w.Body.String())
			}
		}
	}
}

// All values are synthetic. Exercise both exporters through their journal
// decoders, not the host's journal, network or environment.
func TestTask24RedactDiagnosticExports(t *testing.T) {
	const ts = "1970-01-01T00:00:01Z"
	const code = "TE5T-C0DE"
	entry := func(unit, msg string) []byte {
		t.Helper()
		b, err := json.Marshal(map[string]string{
			"_SYSTEMD_UNIT": unit, "MESSAGE": msg, "__REALTIME_TIMESTAMP": "1000000",
		})
		if err != nil {
			t.Fatal(err)
		}
		return append(b, '\n')
	}
	basic := base64.StdEncoding.EncodeToString([]byte("fixture:NOT_REAL"))
	for _, tt := range []struct{ name, msg, forbidden string }{
		{"oauth access", `{"access_token":"FAKE_ACCESS"}`, "FAKE_ACCESS"},
		{"oauth refresh", `refreshToken: FAKE_REFRESH`, "FAKE_REFRESH"},
		{"oauth device", `{"device_code":"FAKE_DEVICE"}`, "FAKE_DEVICE"},
		{"oauth user", `user_code=FAKE_USER`, "FAKE_USER"},
		{"pkce verifier", `code_verifier=FAKE_VERIFIER`, "FAKE_VERIFIER"},
		{"relay deck code", "X-EngineX-Deck-Code: FAKE_DECK", "FAKE_DECK"},
		{"unknown PIN", "pin=FAKE_OTHER_PIN", "FAKE_OTHER_PIN"},
		{"bearer", "Bearer FAKE_BEARER", "FAKE_BEARER"},
		{"basic header", "Authorization: Basic " + basic, basic},
		{"bare basic", "HTTP request using Basic " + basic, basic},
		{"slack user", "not accepted: xoxp-fake-user", "xoxp-fake-user"},
		{"slack bot", "not accepted: xoxb-fake-bot", "xoxb-fake-bot"},
		{"github personal", "not accepted: ghp_fakePersonal", "ghp_fakePersonal"},
		{"github fine-grained", "not accepted: github_pat_fakeFine", "github_pat_fakeFine"},
		{"cookie", "Set-Cookie: id=FAKE_COOKIE; HttpOnly", "FAKE_COOKIE"},
		{"URL userinfo", "fetch https://fakeUser:FAKE_PASS@deck.invalid/a", "FAKE_PASS"},
		{"network path userinfo", "fetch //fixture:FAKE_PASS@deck/a", "FAKE_PASS"},
		{"URL query", "fetch https://deck.invalid/a?sig=FAKE_QUERY", "FAKE_QUERY"},
		{"URL fragment", "fetch https://deck.invalid/a#FAKE_FRAGMENT", "FAKE_FRAGMENT"},
		{"opaque relative query", "HTTP GET /callback?FAKE_OPAQUE", "FAKE_OPAQUE"},
		{"mixed relative query", "HTTP GET /callback?a=b&FAKE_OPAQUE", "FAKE_OPAQUE"},
		{"relative fragment", "HTTP GET /callback#FAKE_FRAGMENT", "FAKE_FRAGMENT"},
		{"displayed console code", "pair te5t\n c0de", "te5t"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := entry("engine.service", tt.msg)
			web, limited, err := journalUnitsText(bytes.NewReader(raw), code, logEngineUnits, 4096)
			if err != nil || limited {
				t.Fatalf("read journal: limited=%v err=%v", limited, err)
			}
			boot := bootJournal(raw, []string{code})
			for _, out := range []string{string(web), boot} {
				if !strings.Contains(out, "REDACTED") || strings.Contains(out, tt.forbidden) {
					t.Fatal("synthetic credential was not masked")
				}
			}
			if !strings.HasPrefix(string(web), ts+" engine.service: ") {
				t.Fatal("missing pre-NTP timestamp or unit")
			}
		})
	}

	for _, tt := range []struct{ unit, msg string }{
		{"engine.service", "Basic analysis finished: code=0; cpu 45%"},
		{"engine.service", "Engine: session expired, retrying token refresh"},
		{"rb-bridge.service", "rb-bridge: updated 17 tracks; code=EAGAIN"},
		{"enginex-prepare.service", "internal storage is full (12288 KiB free); not written: SSH keys, UI packs, time zone"},
	} {
		raw := entry(tt.unit, tt.msg)
		web, limited, err := journalUnitsText(bytes.NewReader(raw), code, []string{tt.unit}, 4096)
		if err != nil || limited || string(web) != ts+" "+tt.unit+": "+tt.msg+"\n" {
			t.Errorf("lost non-secret diagnostic for %s: %q (limited=%v, err=%v)", tt.unit, web, limited, err)
		}
		if want, got := tt.unit+": "+tt.msg+"\n", bootJournal(raw, []string{code}); want != got {
			t.Errorf("lost non-secret boot diagnostic: got %q, want %q", got, want)
		}
	}
}
