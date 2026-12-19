package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

type cloudWebTransport func(*http.Request) (*http.Response, error)

func (f cloudWebTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func cloudTestReply(code int, b string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(b)), ContentLength: int64(len(b))}
}
func cloudWebReq(h http.Handler, method, url, body string, auth bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	if auth {
		r.Header.Set("Authorization", "Bearer testing")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func cloudTestConfig(t *testing.T) {
	t.Helper()
	t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "fixture")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_ID", "fixture")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET", "fixture-secret")
	t.Setenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI", "https://deck/oauth/google/callback")
}
func TestCloudSourcesRoutesAndIsolation(t *testing.T) {
	cloudTestConfig(t)
	dirs := t.TempDir()
	cfg := Config{StateDir: dirs, UIDir: t.TempDir(), AccessToken: "testing", HTTP: &http.Client{Transport: cloudWebTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/devicecode") {
			return cloudTestReply(200, `{"device_code":"fixture","user_code":"1234","verification_uri":"https://www.microsoft.com/devicelogin","expires_in":900,"interval":1}`), nil
		}
		return cloudTestReply(200, `{"access_token":"fixture","refresh_token":"renew","token_type":"Bearer","expires_in":3600}`), nil
	})}}
	s := New(cfg, nil)
	defer s.Close()
	for _, kind := range []string{providers.GoogleDrive, providers.OneDrive} {
		t.Run(kind, func(t *testing.T) {
			create := func(guest bool) Session {
				w := cloudWebReq(s, "POST", "https://deck/api/sessions", fmt.Sprintf(`{"provider":%q,"guest":%t}`, kind, guest), true)
				var v Session
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.ID == "" {
					t.Fatal(w.Code, w.Body.String())
				}
				return v
			}
			owner := create(false)
			guest := create(true)
			if owner.Ready || guest.Ready {
				t.Fatal("pre-authorized")
			}
			base := "https://deck/api/sessions/" + owner.ID
			if r := cloudWebReq(s, "POST", base+"/login", "", false); r.Code != 401 {
				t.Fatal(r.Code)
			}
			w := cloudWebReq(s, "POST", base+"/login", "", true)
			var d providers.CloudLogin
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &d) != nil || d.URL == "" {
				t.Fatal(w.Code, w.Body.String())
			}
			if r := cloudWebReq(s, "POST", base+"/poll", "", true); r.Code != 200 || !strings.Contains(r.Body.String(), "801") {
				t.Fatal(r.Code, r.Body.String())
			}
			if kind == providers.GoogleDrive {
				u, _ := url.Parse(d.URL)
				if r := cloudWebReq(s, "GET", "https://deck/oauth/google/callback?code=fixture&state=wrong", "", false); r.Code != 400 {
					t.Fatal(r.Code)
				}
				cb := "https://deck/oauth/google/callback?code=fixture&state=" + url.QueryEscape(u.Query().Get("state"))
				if r := cloudWebReq(s, "GET", cb, "", false); r.Code != 200 {
					t.Fatal(r.Code, r.Body.String())
				}
				if r := cloudWebReq(s, "GET", cb, "", false); r.Code != 400 {
					t.Fatal("replay", r.Code)
				}
			} else {
				if d.UserCode != "1234" {
					t.Fatal("code not shown")
				}
				time.Sleep(1050 * time.Millisecond)
			}
			if r := cloudWebReq(s, "POST", base+"/poll", "", true); r.Code != 200 || !strings.Contains(r.Body.String(), "803") {
				t.Fatal(r.Code, r.Body.String())
			}
			if r := cloudWebReq(s, "POST", "https://deck/api/sessions/"+guest.ID+"/poll", "", true); r.Code != 200 || !strings.Contains(r.Body.String(), "800") {
				t.Fatal(r.Code, r.Body.String())
			}
			if p := s.cloudFor(owner.ID, kind, false); p == nil || !p.Ready() || s.cloudFor(guest.ID, kind, true).Ready() || s.cloudFor(owner.ID, kind, true) != nil {
				t.Fatal("cross-account")
			}
			if st, e := os.Stat(filepath.Join(dirs, kind+"-owner.json")); e != nil || st.Mode().Perm() != 0600 {
				t.Fatal(e, st)
			}
			s.uiMu.Lock()
			off := s.loadUI()
			s.uiMu.Unlock()
			if slices.Contains(off.Sources, kind) {
				t.Fatal("enabled by default")
			}
			for _, value := range []string{"1", "0"} {
				r := cloudWebReq(s, "POST", "https://deck/api/ui?source_"+kind+"="+value, "", true)
				if r.Code != 200 {
					t.Fatal(r.Code, r.Body.String())
				}
				clone := Server{cfg: cfg}
				if slices.Contains(clone.loadUI().Sources, kind) != (value == "1") {
					t.Fatalf("persist %s=%s", kind, value)
				}
			}
			if providerOrder[kind] <= 0 || !strings.Contains(serviceIcons[kind], "<svg") || serviceIcons[kind] == serviceIcons["webdav"] {
				t.Fatal("missing provider identity")
			}
			s.mu.Lock()
			s.cloudOwnerClosing = map[string]bool{kind: true}
			s.mu.Unlock()
			if _, e := s.ownerSession(kind); e == nil {
				t.Fatal("owner reopened during logout")
			}
			if r := cloudWebReq(s, "POST", "https://deck/api/sessions", fmt.Sprintf(`{"provider":%q}`, kind), true); r.Code != 503 {
				t.Fatal(r.Code)
			}
			s.mu.Lock()
			delete(s.cloudOwnerClosing, kind)
			s.mu.Unlock()
			if r := cloudWebReq(s, "DELETE", base, "", true); r.Code != 200 {
				t.Fatal(r.Code)
			}
			if _, e := os.Stat(filepath.Join(dirs, kind+"-owner.json")); !os.IsNotExist(e) {
				t.Fatal(e)
			}
		})
	}
}
func TestCloudSearchRetainsOtherSourceWhileSettingsLocked(t *testing.T) {
	cloudTestConfig(t)
	cfg := Config{AccessToken: "testing", UIDir: t.TempDir(), StateDir: t.TempDir(), HTTP: &http.Client{Transport: cloudWebTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "graph.microsoft.com" {
			if strings.Contains(r.URL.Path, "/search(") {
				return cloudTestReply(200, `{"value":[{"id":"item","name":"track.wav","file":{"mimeType":"audio/wav"}}]}`), nil
			}
			return cloudTestReply(200, `{"id":"fixture","driveType":"personal"}`), nil
		}
		if strings.HasSuffix(r.URL.Path, "/about") {
			return cloudTestReply(200, `{"user":{"me":true}}`), nil
		}
		return cloudTestReply(403, ""), nil
	})}}
	for _, k := range []string{providers.GoogleDrive, providers.OneDrive} {
		if e := os.WriteFile(filepath.Join(cfg.StateDir, k+"-owner.json"), []byte(`{"ClientID":"fixture","Namespace":"abcdefghijklmnopqrst","OAuth":{"access_token":"fixture","token_type":"Bearer","expiry":"2037-01-01T00:00:00Z"}}`), 0600); e != nil {
			t.Fatal(e)
		}
	}
	s := New(cfg, nil)
	defer s.Close()
	for _, name := range []string{providers.GoogleDrive, providers.OneDrive} {
		v, e := s.ownerSession(name)
		if e != nil {
			t.Fatal(e)
		}
		_ = v
		s.mu.Lock()
		v.Ready = true
		s.mu.Unlock()
	}
	if w := cloudWebReq(s, "POST", "https://deck/api/ui?sources=googledrive,onedrive", "", true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var mu sync.Mutex
	var got []trackRef
	done := make(chan struct{})
	start := make(chan struct{})
	s.uiMu.Lock()
	go func() {
		close(start)
		s.tidal.cloudSearch(context.Background(), "track", func(_, _ int, refs []trackRef, live func() bool) {
			if live() {
				mu.Lock()
				got = append(got, refs...)
				mu.Unlock()
			}
		})
		close(done)
	}()
	<-start
	select {
	case <-done:
		s.uiMu.Unlock()
	case <-time.After(3 * time.Second):
		s.uiMu.Unlock()
		<-done
		t.Fatal("cloud search waited for settings lock")
	}
	if len(got) != 1 || got[0].track.Provider != providers.OneDrive {
		t.Fatal(got)
	}
}

func TestCloudGoogleCallbackNotRelayed(t *testing.T) {
	s := New(Config{AccessToken: "testing", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	u := "https://deck/oauth/google/callback?state=" + strings.Repeat("x", 43) + "&code=fixture"
	if w := cloudWebReq(s.ForwardHandler(), "GET", u, "", false); w.Code != 404 {
		t.Fatal(w.Code)
	}
	r := httptest.NewRequest("GET", u, nil)
	r.Header.Set("Cf-Connecting-Ip", "192.0.2.1")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header())
	}
	if w := cloudWebReq(s, "GET", u+"&state=duplicate", "", false); w.Code != 400 {
		t.Fatal(w.Code)
	}
}

func clearCloudTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_ID", "")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET", "")
	t.Setenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI", "")
}

func TestCloudConfigEndpointsValidationAndLiveUI(t *testing.T) {
	clearCloudTestEnv(t)
	stateDir := t.TempDir()
	uiDir := t.TempDir()
	s := New(Config{StateDir: stateDir, UIDir: uiDir, AccessToken: "testing"}, nil)
	defer s.Close()

	getDeckUI := func() (map[string]any, string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/v1/enginex/ui", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /v1/enginex/ui: %d %s", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out, w.Body.String()
	}

	// 1. Initially unconfigured: cloudAvailable is an empty JSON array ([]), not null.
	ui0, raw0 := getDeckUI()
	if !strings.Contains(raw0, `"cloudAvailable":[]`) {
		t.Fatalf("expected empty cloudAvailable array, got %s", raw0)
	}
	rev0, _ := ui0["rev"].(float64)

	w := cloudWebReq(s, http.MethodGet, "https://deck/api/cloud/config", "", true)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/cloud/config: %d %s", w.Code, w.Body.String())
	}
	var st cloudConfigStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.OneDriveConfigured || st.GoogleDriveConfigured || st.GoogleDriveSecretSet {
		t.Fatalf("expected all unconfigured initially: %+v", st)
	}

	// 2. Save OneDrive Client ID -> persisted with 0600, live cloudAvailable updates, session creation works.
	w = cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config", `{"onedriveClientId":"  entra-client-123  "}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("POST OneDrive config: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.OneDriveConfigured || st.OneDriveClientID != "entra-client-123" || st.GoogleDriveConfigured {
		t.Fatalf("unexpected status after OneDrive save: %+v", st)
	}
	cfgPath := filepath.Join(stateDir, "cloud-config.json")
	info, err := os.Stat(cfgPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("cloud-config.json stat=%v err=%v, want 0600", info, err)
	}
	ui1, raw1 := getDeckUI()
	if !strings.Contains(raw1, `"cloudAvailable":["onedrive"]`) {
		t.Fatalf("expected live cloudAvailable=[onedrive], got %s", raw1)
	}
	if rev1, _ := ui1["rev"].(float64); rev1 <= rev0 {
		t.Fatalf("expected UI rev bump after cloud config save: before=%v after=%v", rev0, rev1)
	}
	if sess := cloudWebReq(s, http.MethodPost, "https://deck/api/sessions", `{"provider":"onedrive"}`, true); sess.Code != http.StatusOK {
		t.Fatalf("create OneDrive session from persisted config: %d %s", sess.Code, sess.Body.String())
	}

	// 3. Reject invalid redirect URIs and unknown JSON fields without mutating saved config.
	for _, bad := range []string{
		`{"googleDriveRedirectUri":"http://deck.example/oauth/google/callback"}`,
		`{"googleDriveRedirectUri":"HTTPS://deck.example/oauth/google/callback"}`,
		`{"googleDriveRedirectUri":"https://deck:/oauth/google/callback"}`,
		`{"googleDriveRedirectUri":"https://deck.example/wrong/callback"}`,
		`{"googleDriveRedirectUri":"https://deck.example/oauth/google/callback?a=1"}`,
		`{"googleDriveRedirectUri":"https://deck.example/oauth/google/callback#frag"}`,
		`{"googleDriveRedirectUri":"https://u:p@deck.example/oauth/google/callback"}`,
		`{"unknownField":"x"}`,
	} {
		r := cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config", bad, true)
		if r.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d %s", bad, r.Code, r.Body.String())
		}
	}

	// 4. Save Google Drive config -> never leaks client secret in POST or GET; live cloudAvailable includes both.
	const secret = "GOCSPX-never-leak-this-secret"
	w = cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config",
		`{"googleDriveClientId":"g-client-1","googleDriveClientSecret":"`+secret+`","googleDriveRedirectUri":"https://deck.example/oauth/google/callback"}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("POST Google Drive config: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), secret) {
		t.Fatalf("POST /api/cloud/config leaked secret: %s", w.Body.String())
	}
	wGet := cloudWebReq(s, http.MethodGet, "https://deck/api/cloud/config", "", true)
	if wGet.Code != http.StatusOK || strings.Contains(wGet.Body.String(), secret) {
		t.Fatalf("GET /api/cloud/config leaked secret or failed: %d %s", wGet.Code, wGet.Body.String())
	}
	if err := json.Unmarshal(wGet.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.OneDriveConfigured || !st.GoogleDriveConfigured || !st.GoogleDriveSecretSet || st.GoogleDriveClientID != "g-client-1" || st.GoogleDriveRedirectURI != "https://deck.example/oauth/google/callback" {
		t.Fatalf("unexpected Google Drive status: %+v", st)
	}
	_, raw2 := getDeckUI()
	if !strings.Contains(raw2, `"cloudAvailable":["googledrive","onedrive"]`) {
		t.Fatalf("expected both cloud providers live in UI, got %s", raw2)
	}

	// 5. Updating redirect URI for the same Google client ID preserves the saved secret.
	w = cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config",
		`{"googleDriveClientId":"g-client-1","googleDriveRedirectUri":"https://deck2.example:8443/oauth/google/callback"}`, true)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), secret) {
		t.Fatalf("update redirect URI: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.GoogleDriveConfigured || !st.GoogleDriveSecretSet || st.GoogleDriveRedirectURI != "https://deck2.example:8443/oauth/google/callback" {
		t.Fatalf("expected secret preserved on same client ID redirect update: %+v", st)
	}

	// 6. Changing Google client ID without supplying a new secret clears the old secret.
	w = cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config",
		`{"googleDriveClientId":"g-client-2","googleDriveRedirectUri":"https://deck2.example:8443/oauth/google/callback"}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("change client ID: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.GoogleDriveConfigured || st.GoogleDriveSecretSet {
		t.Fatalf("changing Google client ID without secret must clear stale secret: %+v", st)
	}

	// 7. Clear Google Drive and OneDrive -> cloudAvailable returns [] and cloud-config.json is removed.
	w = cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config", `{"clearGoogleDrive":true}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("clear Google Drive: %d %s", w.Code, w.Body.String())
	}
	_, raw3 := getDeckUI()
	if !strings.Contains(raw3, `"cloudAvailable":["onedrive"]`) {
		t.Fatalf("expected only onedrive after clearing Google Drive, got %s", raw3)
	}

	w = cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config", `{"clearOneDrive":true}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("clear OneDrive: %d %s", w.Code, w.Body.String())
	}
	_, raw4 := getDeckUI()
	if !strings.Contains(raw4, `"cloudAvailable":[]`) {
		t.Fatalf("expected empty cloudAvailable array after clearing all cloud configs, got %s", raw4)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("expected cloud-config.json removed when cleared, err=%v", err)
	}

	// 8. Runtime env var overrides persisted file and reports FromEnv.
	t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "env-od-override")
	wEnv := cloudWebReq(s, http.MethodGet, "https://deck/api/cloud/config", "", true)
	if wEnv.Code != http.StatusOK {
		t.Fatalf("GET with env: %d %s", wEnv.Code, wEnv.Body.String())
	}
	if err := json.Unmarshal(wEnv.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.OneDriveConfigured || st.OneDriveClientID != "env-od-override" || !st.OneDriveFromEnv {
		t.Fatalf("expected env override status, got %+v", st)
	}
	_, rawEnv := getDeckUI()
	if !strings.Contains(rawEnv, `"cloudAvailable":["onedrive"]`) {
		t.Fatalf("expected env override in cloudAvailable, got %s", rawEnv)
	}

	// 9. /v1/enginex/cloud/config is not exposed on the unauthenticated loopback gateway
	// (no QML caller; prevents cross-origin text/plain POST CSRF without auth/Origin checks).
	t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "")
	reqGatewayPost := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/v1/enginex/cloud/config", strings.NewReader(`{"onedriveClientId":"csrf-injected"}`))
	reqGatewayPost.RemoteAddr = "127.0.0.1:4321"
	reqGatewayPost.Header.Set("Content-Type", "text/plain")
	reqGatewayPost.Header.Set("Origin", "https://evil.invalid")
	wGatewayPost := httptest.NewRecorder()
	s.ServeHTTP(wGatewayPost, reqGatewayPost)
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("POST /v1/enginex/cloud/config must not persist cloud-config.json: err=%v", err)
	}
	if _, rawAfter := getDeckUI(); !strings.Contains(rawAfter, `"cloudAvailable":[]`) {
		t.Fatalf("POST /v1/enginex/cloud/config mutated cloudAvailable: %s", rawAfter)
	}
	reqGatewayGet := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/v1/enginex/cloud/config", nil)
	reqGatewayGet.RemoteAddr = "127.0.0.1:4321"
	wGatewayGet := httptest.NewRecorder()
	s.ServeHTTP(wGatewayGet, reqGatewayGet)
	if strings.Contains(wGatewayGet.Body.String(), "onedriveConfigured") || strings.Contains(wGatewayGet.Body.String(), "googleDriveSecretSet") {
		t.Fatalf("GET /v1/enginex/cloud/config unexpectedly exposed cloud config: %s", wGatewayGet.Body.String())
	}
	reqLAN := httptest.NewRequest(http.MethodGet, "http://deck/v1/enginex/cloud/config", nil)
	reqLAN.RemoteAddr = "192.0.2.9:4321"
	wLAN := httptest.NewRecorder()
	s.ServeHTTP(wLAN, reqLAN)
	if wLAN.Code != http.StatusForbidden {
		t.Fatalf("LAN GET /v1/enginex/cloud/config: got %d, want 403", wLAN.Code)
	}
	reqFwd := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/v1/enginex/cloud/config", nil)
	reqFwd.RemoteAddr = "127.0.0.1:4321"
	wFwd := httptest.NewRecorder()
	s.ForwardHandler().ServeHTTP(wFwd, reqFwd)
	if wFwd.Code != http.StatusNotFound {
		t.Fatalf("ForwardHandler /v1/enginex/cloud/config: got %d, want 404", wFwd.Code)
	}
}

func TestCloudSourcesForRestoreDoesNotResurrectAfterConfigEvict(t *testing.T) {
	clearCloudTestEnv(t)
	for _, tc := range []struct {
		name string
		body string
	}{
		{"clear-onedrive", `{"clearOneDrive":true}`},
		{"replace-client-id", `{"onedriveClientId":"od-new"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stateDir := t.TempDir()
			s := New(Config{StateDir: stateDir, UIDir: t.TempDir(), AccessToken: "testing"}, nil)
			defer s.Close()

			w := cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config", `{"onedriveClientId":"od-old"}`, true)
			if w.Code != http.StatusOK {
				t.Fatalf("seed cloud config: %d %s", w.Code, w.Body.String())
			}
			const owner = `{"ClientID":"od-old","Namespace":"abcdefghijklmnopqrst","OAuth":{"access_token":"fixture","token_type":"Bearer","expiry":"2099-01-01T00:00:00Z"}}`
			if err := os.WriteFile(filepath.Join(stateDir, "onedrive-owner.json"), []byte(owner), 0o600); err != nil {
				t.Fatal(err)
			}

			// Simulate POST /api/cloud/config committing + evicting after sourcesFor
			// restored the old *providers.Cloud outside s.mu, before it inserts.
			ranHook := false
			testSourcesForBeforeInsertHook = func() {
				if ranHook {
					return
				}
				ranHook = true
				resp := cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config", tc.body, true)
				if resp.Code != http.StatusOK {
					t.Errorf("concurrent cloud config update: %d %s", resp.Code, resp.Body.String())
				}
			}
			t.Cleanup(func() { testSourcesForBeforeInsertHook = nil })

			got := s.tidal.sourcesFor(providers.OneDrive)
			if !ranHook {
				t.Fatal("expected restore hook to run")
			}
			if len(got) != 0 {
				t.Fatalf("stale OneDrive session resurrected during %s: %+v", tc.name, got)
			}
			s.mu.Lock()
			for _, v := range s.sessions {
				if v.Provider == providers.OneDrive {
					s.mu.Unlock()
					t.Fatalf("stale OneDrive session found in s.sessions after %s", tc.name)
				}
			}
			s.mu.Unlock()
		})
	}
}

func TestCloudConfigSecurityBoundaries(t *testing.T) {
	clearCloudTestEnv(t)
	stateDir := t.TempDir()
	s := New(Config{StateDir: stateDir, UIDir: t.TempDir(), AccessToken: "testing"}, nil)
	defer s.Close()

	// 1. Unauthorized requests to /api/cloud/config fail with 401 (matching /api/bpm).
	if w := cloudWebReq(s, http.MethodGet, "https://deck/api/cloud/config", "", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GET /api/cloud/config: got %d, want 401", w.Code)
	}
	if w := cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config", `{"onedriveClientId":"x"}`, false); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth POST /api/cloud/config: got %d, want 401", w.Code)
	}

	// 2. Cross-origin POST with valid token is refused with 403.
	reqCSRF := httptest.NewRequest(http.MethodPost, "https://deck/api/cloud/config", strings.NewReader(`{"onedriveClientId":"x"}`))
	reqCSRF.Header.Set("Authorization", "Bearer testing")
	reqCSRF.Header.Set("Origin", "https://evil.invalid")
	wCSRF := httptest.NewRecorder()
	s.ServeHTTP(wCSRF, reqCSRF)
	if wCSRF.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST /api/cloud/config: got %d, want 403", wCSRF.Code)
	}

	// 3. Deck-share export never includes cloud-config.json or googleDriveClientSecret.
	const secret = "GOCSPX-deck-share-never-export"
	w := cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config",
		`{"onedriveClientId":"od-keep","googleDriveClientId":"gd-keep","googleDriveClientSecret":"`+secret+`","googleDriveRedirectUri":"https://deck.example/oauth/google/callback"}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("save cloud config: %d %s", w.Code, w.Body.String())
	}
	bundle, summary, err := s.exportDeckShareBundle()
	if err != nil {
		t.Fatal(err)
	}
	bundleJSON, _ := json.Marshal(bundle)
	summaryJSON, _ := json.Marshal(summary)
	if strings.Contains(string(bundleJSON), secret) || strings.Contains(string(summaryJSON), secret) || strings.Contains(string(bundleJSON), "gd-keep") {
		t.Fatalf("deck-share exported cloud OAuth config: bundle=%s summary=%s", bundleJSON, summaryJSON)
	}

	// 4. forgetOwner removes owner token files while keeping cloud-config.json intact.
	for _, kind := range []string{providers.OneDrive, providers.GoogleDrive} {
		ownerPath := filepath.Join(stateDir, kind+"-owner.json")
		if err := os.WriteFile(ownerPath, []byte(`{"ClientID":"x"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.forgetOwner(kind); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(ownerPath); !os.IsNotExist(err) {
			t.Fatalf("%s owner file not removed: %v", kind, err)
		}
	}
	if _, err := os.Stat(filepath.Join(stateDir, "cloud-config.json")); err != nil {
		t.Fatalf("forgetOwner deleted cloud-config.json: %v", err)
	}

	// 5. Log redaction scrubs googleDriveClientSecret and ENGINEX_GOOGLEDRIVE_CLIENT_SECRET.
	for _, line := range []string{
		`{"googleDriveClientSecret":"` + secret + `"}`,
		`ENGINEX_GOOGLEDRIVE_CLIENT_SECRET=` + secret,
	} {
		if got := redactLog(line, "testing"); strings.Contains(got, secret) {
			t.Fatalf("redactLog did not scrub cloud secret: %q -> %q", line, got)
		}
	}

	// 6. Concurrent POST /api/cloud/config + GET /v1/enginex/ui + POST /api/sessions stays race-free.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(3)
		go func(n int) {
			defer wg.Done()
			body := fmt.Sprintf(`{"onedriveClientId":"od-%d"}`, n)
			resp := cloudWebReq(s, http.MethodPost, "https://deck/api/cloud/config", body, true)
			if resp.Code != http.StatusOK {
				t.Errorf("concurrent POST: %d %s", resp.Code, resp.Body.String())
			}
		}(i)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/v1/enginex/ui", nil)
			r.RemoteAddr = "127.0.0.1:1234"
			rw := httptest.NewRecorder()
			s.ServeHTTP(rw, r)
			if rw.Code != http.StatusOK {
				t.Errorf("concurrent GET ui: %d", rw.Code)
			}
		}()
		go func() {
			defer wg.Done()
			_ = cloudWebReq(s, http.MethodPost, "https://deck/api/sessions", `{"provider":"onedrive"}`, true)
		}()
	}
	wg.Wait()
}

func TestCloudConfigConsoleMarkup(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	for _, want := range []string{
		`id="cloudConfigCard"`,
		`id="cloudOneId"`,
		`id="cloudGId"`,
		`id="cloudGSecret"`,
		`id="cloudGRedirect"`,
		`api('cloud/config')`,
		`post('cloud/config'`,
		`saveCloudOne`,
		`clearCloudOne`,
		`saveCloudGoogle`,
		`clearCloudGoogle`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html missing %q", want)
		}
	}
}
