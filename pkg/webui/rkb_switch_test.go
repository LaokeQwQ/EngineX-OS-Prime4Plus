package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newRKBSwitchTestServer(t *testing.T, modEnabled *bool, helperURL string, runner func(context.Context, string) ([]byte, error)) *Server {
	t.Helper()
	s := New(Config{
		AccessToken: "secret-code",
		StateDir:    t.TempDir(),
		UIDir:       t.TempDir(),
	}, nil)
	t.Cleanup(func() { s.Close() })
	s.rkbActiveFile = filepath.Join(t.TempDir(), "rkb-active")
	s.rkbHelperURL = helperURL
	s.rkbSwitchRunner = runner
	s.rkbModEnabledFn = func() bool { return *modEnabled }
	return s
}

func TestRKBSwitchAuthAndModGate(t *testing.T) {
	enabled := false
	helperHits := 0
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		helperHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer helper.Close()

	s := newRKBSwitchTestServer(t, &enabled, helper.URL, nil)

	// 1. Unauthenticated GET/POST to /api/rkb-switch -> 401
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req := httptest.NewRequest(method, "/api/rkb-switch", strings.NewReader(`{"action":"start"}`))
		req.RemoteAddr = "192.0.2.10:12345"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s /api/rkb-switch unauth: got %d, want 401", method, w.Code)
		}
	}

	// 2. Cross-origin POST to /api/rkb-switch -> 403
	req := httptest.NewRequest(http.MethodPost, "http://192.0.2.1:8080/api/rkb-switch", strings.NewReader(`{"action":"start"}`))
	req.RemoteAddr = "192.0.2.10:12345"
	req.Header.Set("Authorization", "Bearer secret-code")
	req.Header.Set("Origin", "https://evil.invalid")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin /api/rkb-switch: got %d, want 403", w.Code)
	}

	// 3. Mod disabled + inactive: GET returns inert false status without contacting helper; POST start -> 409
	req = httptest.NewRequest(http.MethodGet, "/api/rkb-switch", nil)
	req.Header.Set("Authorization", "Bearer secret-code")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET disabled: got %d (%s)", w.Code, w.Body.String())
	}
	var st rkbSwitchStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if st.ModEnabled || st.Installed || st.Active {
		t.Fatalf("disabled mod must stay completely inert, got %+v", st)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/rkb-switch", strings.NewReader(`{"action":"start"}`))
	req.Header.Set("Authorization", "Bearer secret-code")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("POST start with disabled mod: got %d, want 409", w.Code)
	}
	if helperHits != 0 {
		t.Fatalf("helper must not be contacted when mod is disabled and inactive (hits=%d)", helperHits)
	}
}

func TestRKBSwitchHelperProxyAndBootMode(t *testing.T) {
	enabled := true
	var mu sync.Mutex
	active := false
	bootMode := "enginex"
	var actions []string

	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(rkbSwitchStatus{
				ModEnabled: true, Installed: true, Active: active,
				Target: "primebox", Name: "PrimeBox", BootMode: bootMode,
			})
		case "/action":
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Action   string `json:"action"`
				BootMode string `json:"bootMode"`
			}
			_ = json.Unmarshal(body, &req)
			actions = append(actions, req.Action)
			switch req.Action {
			case "start":
				active = true
			case "stop":
				active = false
			case "set_boot_mode":
				bootMode = req.BootMode
			}
			_ = json.NewEncoder(w).Encode(rkbSwitchStatus{
				ModEnabled: true, Installed: true, Active: active,
				Target: "primebox", Name: "PrimeBox", BootMode: bootMode,
			})
		}
	}))
	defer helper.Close()

	s := newRKBSwitchTestServer(t, &enabled, helper.URL, nil)

	// Invalid payloads rejected with 400
	for _, bad := range []string{`{}`, `{"action":"reboot"}`, `{"action":"start","extra":1}`, `{"action":"set_boot_mode","bootMode":"nope"}`, `{"action":"start"}{"action":"stop"}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/rkb-switch", strings.NewReader(bad))
		req.Header.Set("Authorization", "Bearer secret-code")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("payload %s: got %d, want 400", bad, w.Code)
		}
	}

	// Set boot mode -> ask
	req := httptest.NewRequest(http.MethodPost, "/api/rkb-switch", strings.NewReader(`{"action":"set_boot_mode","bootMode":"ask"}`))
	req.Header.Set("Authorization", "Bearer secret-code")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("set_boot_mode: got %d (%s)", w.Code, w.Body.String())
	}
	var st rkbSwitchStatus
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if st.BootMode != "ask" || !st.ModEnabled || !st.Installed {
		t.Fatalf("unexpected boot mode status: %+v", st)
	}

	// Start and stop round-trip
	req = httptest.NewRequest(http.MethodPost, "/api/rkb-switch", strings.NewReader(`{"action":"start"}`))
	req.Header.Set("Authorization", "Bearer secret-code")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("start: got %d (%s)", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if !st.Active {
		t.Fatalf("expected active=true after start, got %+v", st)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/rkb-switch", strings.NewReader(`{"action":"stop"}`))
	req.Header.Set("Authorization", "Bearer secret-code")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("stop: got %d (%s)", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if st.Active {
		t.Fatalf("expected active=false after stop, got %+v", st)
	}
}

func TestRKBSwitchEmergencyStopAndRestartEngineGuard(t *testing.T) {
	enabled := false
	stopped := false
	var s *Server
	s = newRKBSwitchTestServer(t, &enabled, "http://127.0.0.1:1", func(ctx context.Context, arg string) ([]byte, error) {
		switch arg {
		case "status":
			return []byte(`{"installed":true,"active":true,"target":"primebox","name":"PrimeBox"}`), nil
		case "stop":
			stopped = true
			_ = os.Remove(s.rkbActiveFile)
			return nil, nil
		default:
			return nil, errors.New("unexpected")
		}
	})
	restarts := 0
	s.cfg.RestartEngine = func() error {
		restarts++
		return nil
	}

	// Active marker blocks restartEngine()
	if err := os.WriteFile(s.rkbActiveFile, []byte("target=primebox\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := s.restartEngine(); err != nil {
		t.Fatalf("restartEngine returned error: %v", err)
	}
	if restarts != 0 {
		t.Fatalf("restartEngine must be skipped while rkb-active exists (got %d restarts)", restarts)
	}

	// Emergency GET + POST stop work even if Mod is disabled and helper is unreachable
	req := httptest.NewRequest(http.MethodGet, "/api/rkb-switch", nil)
	req.Header.Set("Authorization", "Bearer secret-code")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	var st rkbSwitchStatus
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if !st.Active || st.Name != "PrimeBox" {
		t.Fatalf("emergency GET failed: %+v", st)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/rkb-switch", strings.NewReader(`{"action":"stop"}`))
	req.Header.Set("Authorization", "Bearer secret-code")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !stopped {
		t.Fatalf("emergency stop failed: code=%d stopped=%v body=%s", w.Code, stopped, w.Body.String())
	}

	// Once rkb-active is cleared, restartEngine works again
	if err := s.restartEngine(); err != nil {
		t.Fatalf("restartEngine after stop: %v", err)
	}
	if restarts != 1 {
		t.Fatalf("expected 1 restart after rkb-active cleared, got %d", restarts)
	}
}
