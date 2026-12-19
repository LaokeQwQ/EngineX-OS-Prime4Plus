package webui

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type pairingTransport371 func(*http.Request) (*http.Response, error)

func (f pairingTransport371) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTidalPairing371(t *testing.T) {
	const camel = `{"deviceCode":"fixture-handle","userCode":"ABCDE","verificationUri":"link.tidal.com","verificationUriComplete":"https://link.tidal.com/fixture","expiresIn":120,"interval":3,"extra":true}`
	const snake = `{"device_code":"fixture-handle","user_code":"ABCDE","verification_uri":"link.tidal.com","verification_uri_complete":"https://link.tidal.com/fixture","expires_in":120,"interval":3,"extra":true}`
	const manual = `{"device_code":"fixture-handle","user_code":"SYN-THETIC","verification_uri":"https://link.tidal.com"}`
	cases := []struct {
		name, path, body string
		upstream, want   int
		local, gz        bool
	}{
		{"canonical single", "/au/oauth2/device_authorization", camel, 200, 200, false, false},
		{"RFC double", "/au//oauth2/device_authorization", snake, 200, 200, false, false},
		{"compressed", "/au/oauth2/device_authorization", snake, 200, 200, false, true},
		{"manual no complete URI", "/au//oauth2/device_authorization", manual, 200, 200, false, false},
		{"carrier single", "/au/oauth2/device_authorization", "", 0, 200, true, false},
		{"carrier double", "/au//oauth2/device_authorization", "", 0, 200, true, false},
		{"issuer refusal", "/au/oauth2/device_authorization", `{"error":"invalid_client"}`, 401, 401, false, false},
		{"throttle", "/au//oauth2/device_authorization", `{"error":"slow_down"}`, 429, 429, false, false},
		{"empty success", "/au/oauth2/device_authorization", "", 200, 502, false, false},
		{"missing code", "/au//oauth2/device_authorization", `{"deviceCode":"fixture-handle"}`, 200, 502, false, false},
		{"malformed JSON", "/au/oauth2/device_authorization", "{", 200, 502, false, false},
		{"oversize gzip", "/au/oauth2/device_authorization", strings.Repeat(" ", 65537) + snake, 200, 502, false, true},
		{"offline", "/au/oauth2/device_authorization", "", 0, 502, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			tr := pairingTransport371(func(r *http.Request) (*http.Response, error) {
				calls++
				if c.local {
					t.Fatal("carrier attempted upstream call")
				}
				if r.URL.Scheme != "https" || r.URL.Host != "auth.tidal.com" || r.URL.Path != "/v1/oauth2/device_authorization" || r.Method != "POST" {
					t.Errorf("unexpected upstream target %s %s", r.Method, r.URL)
				}
				if d, ok := r.Context().Deadline(); !ok || time.Until(d) > 20*time.Second {
					t.Error("unbounded pairing request")
				}
				if r.Header.Get("Accept-Encoding") != "identity" || r.Header.Get("Authorization") != "" {
					t.Error("invalid pairing request headers")
				}
				b, _ := io.ReadAll(r.Body)
				r.Body.Close()
				if string(b) != "client_id=fixture" {
					t.Error("lost device grant request")
				}
				if c.upstream == 0 {
					return nil, errors.New("fixture offline")
				}
				h := make(http.Header)
				h.Set("ETag", "fixture-prior-representation")
				h.Set("Content-Type", "application/json")
				if c.upstream == 429 {
					h.Set("Retry-After", "42")
				}
				data := []byte(c.body)
				if c.gz {
					var encoded bytes.Buffer
					z := gzip.NewWriter(&encoded)
					_, _ = z.Write(data)
					_ = z.Close()
					data = encoded.Bytes()
					h.Set("Content-Encoding", "gzip")
				}
				return &http.Response{StatusCode: c.upstream, Header: h, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Request: r}, nil
			})
			s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), HTTP: &http.Client{Transport: tr}}, nil)
			defer s.Close()
			if !c.local {
				cfg := httptest.NewRequest("POST", "/v1/enginex/ui?scope=tidal", nil)
				cfg.RemoteAddr = "127.0.0.1:9876"
				w := httptest.NewRecorder()
				s.ServeHTTP(w, cfg)
				if w.Code != 200 {
					t.Fatalf("set TIDAL scope: %d", w.Code)
				}
			}
			req := httptest.NewRequest("POST", c.path, strings.NewReader("client_id=fixture"))
			req.RemoteAddr = "127.0.0.1:9876"
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set("Authorization", "Bearer enginex")
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("status %d want %d", rec.Code, c.want)
			}
			var fields map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
				t.Fatal(err)
			}
			if c.local {
				if calls != 0 || fields["userCode"] != "ENGINEX" || fields["deviceCode"] != "enginex-local" {
					t.Fatal("wrong local pairing route")
				}
				return
			}
			if calls != 1 {
				t.Errorf("upstream calls %d want 1", calls)
			}
			if c.upstream == 429 && rec.Header().Get("Retry-After") != "42" {
				t.Error("lost upstream retry guidance")
			}
			if c.want != 200 {
				if fields["error"] == nil || (c.want == 502 && !strings.Contains(rec.Body.String(), "reopen")) {
					t.Error("missing pairing error")
				}
				return
			}
			if fields["deviceCode"] != "fixture-handle" || fields["userCode"] == "" || fields["verificationUri"] == "" {
				t.Fatal("missing direct pairing fields")
			}
			if c.body == manual {
				if fields["userCode"] != "SYN-THETIC" || fields["verificationUriComplete"] != nil {
					t.Fatal("invented or truncated codes")
				}
			} else if fields["userCode"] != "ABCDE" || fields["verificationUriComplete"] != "https://link.tidal.com/fixture" || fields["expiresIn"] != float64(120) || fields["extra"] != true {
				t.Fatal("did not preserve issuer response")
			}
			if rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("ETag") != "" || rec.Header().Get("Cache-Control") != "no-store" {
				t.Error("stale representation headers")
			}
			res := rec.Result()
			defer res.Body.Close()
			if res.ContentLength != int64(rec.Body.Len()) {
				t.Errorf("length %d want %d", res.ContentLength, rec.Body.Len())
			}
		})
	}
}
