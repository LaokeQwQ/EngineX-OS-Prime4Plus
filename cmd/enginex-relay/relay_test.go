package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// defaultPassword is the console password the test servers are set up with.
const defaultPassword = "test-relay-password"

// testSpotifyClientID stands in for an operator's explicitly configured app.
const testSpotifyClientID = "0123456789abcdef0123456789abcdef"

func newTestServer(t *testing.T) *server {
	t.Helper()
	dir := t.TempDir()
	cfg, err := loadConfig(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.setPassword(defaultPassword); err != nil {
		t.Fatal(err)
	}
	if err := cfg.update(func(c *config) { c.SpotifyClientID = testSpotifyClientID }); err != nil {
		t.Fatal(err)
	}
	target, _ := parseStemsTarget("127.0.0.1:1")
	s := &server{
		public:      "https://relay.example.com",
		cfg:         cfg,
		fails:       newLimiter(failWindow, failMax),
		newSessions: newLimiter(time.Minute, 30),
		sessions:    newSessionStore(filepath.Join(dir, "sessions.json")),
		decks:       newDeckStore(filepath.Join(dir, "decks.json")),
		deezer:      newDeezerClient(),
		stems:       newStemsProxy(target, ""),
	}
	s.spotify = newSpotifyAuth(filepath.Join(dir, "learned.json"), s.public+"/oauth/spotify/callback")
	s.spotify.probes[testSpotifyClientID] = probeResult{at: time.Now()} // no network probe
	return s
}

func do(h http.Handler, method, target string, body string, hdr map[string]string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestCredentialOnlyEndpoints(t *testing.T) {
	h := newTestServer(t).routes()
	for _, prefix := range []string{"", "/enginex"} {
		for _, p := range []string{"/api/audio", "/api/download", "/api/download-stream", "/api/queue", "/api/download/job"} {
			for _, method := range []string{"GET", "POST", "PUT"} {
				w := do(h, method, prefix+p, "", nil)
				if w.Code != 410 || !strings.Contains(w.Body.String(), audioGoneMessage) {
					t.Errorf("%s %s: %d %s", method, prefix+p, w.Code, w.Body)
				}
			}
		}
	}
}

func TestConfigSecrets(t *testing.T) {
	s := newTestServer(t)
	arl := strings.Repeat("a", 192)
	if err := s.cfg.update(func(c *config) { c.DeezerARL = arl }); err != nil {
		t.Fatal(err)
	}
	h := s.routes()
	for _, hdr := range []map[string]string{nil, {"X-Deemix-Password": "wrong"}} {
		w := do(h, "GET", "/api/config?secrets=1", "", hdr)
		if w.Code != 401 || strings.Contains(w.Body.String(), arl) {
			t.Fatal("unprotected secrets")
		}
	}
	for _, hdr := range []map[string]string{{"X-Deemix-Password": defaultPassword}, {"Authorization": "Bearer " + defaultPassword}} {
		for _, query := range []string{"", "?secrets=0", "?secrets=1"} {
			w := do(h, "GET", "/api/config"+query, "", hdr)
			var v struct{ Config map[string]any }
			if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
			got, exists := v.Config["deezerArl"]
			if w.Code != 200 || exists != (query == "?secrets=1") || (exists && got != arl) {
				t.Fatal("wrong secret opt-in response")
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("secrets must not be cached")
			}
		}
	}
}

func TestLoginCookieAndPasswordChange(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	if w := do(h, "GET", "/", "", nil); !strings.Contains(w.Body.String(), `name="password"`) {
		t.Fatal("login page expected")
	}
	w := do(h, "POST", "/login", "password="+defaultPassword, map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if w.Code != 303 {
		t.Fatalf("login: %d", w.Code)
	}
	cookie := w.Result().Cookies()[0]
	hdr := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	if w := do(h, "GET", "/api/config", "", hdr); w.Code != 200 || !strings.Contains(w.Body.String(), `"passwordIsDefault":false`) {
		t.Fatalf("cookie auth: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/enginex/", "", hdr); !strings.Contains(w.Body.String(), "EngineX OS Console") {
		t.Fatal("panel expected under /enginex/")
	}
	hdr["Content-Type"] = "application/json"
	if w := do(h, "POST", "/api/config", `{"currentPassword":"nope","newPassword":"another-pass-1"}`, hdr); w.Code != 403 {
		t.Fatalf("wrong current password: %d", w.Code)
	}
	if w := do(h, "POST", "/api/config", `{"currentPassword":"`+defaultPassword+`","newPassword":"another-pass-1"}`, hdr); w.Code != 200 {
		t.Fatalf("change password: %d %s", w.Code, w.Body)
	}
	delete(hdr, "Content-Type")
	if w := do(h, "GET", "/api/config", "", hdr); w.Code != 401 {
		t.Fatalf("old cookie must be invalid after password change: %d", w.Code)
	}
	if w := do(h, "GET", "/api/config", "", map[string]string{"X-Deemix-Password": defaultPassword}); w.Code != 401 {
		t.Fatal("old password still accepted")
	}
	if w := do(h, "GET", "/api/config", "", map[string]string{"X-Deemix-Password": "another-pass-1"}); w.Code != 200 {
		t.Fatal("new password rejected")
	}
}

func TestFailLimiter(t *testing.T) {
	h := newTestServer(t).routes()
	for i := 0; i < failMax; i++ {
		do(h, "GET", "/api/config", "", map[string]string{"X-Deemix-Password": "bad"})
	}
	if w := do(h, "GET", "/api/config", "", map[string]string{"X-Deemix-Password": defaultPassword}); w.Code != 429 {
		t.Fatalf("expected 429, got %d", w.Code)
	}
}

func TestSessionFlowBothPrefixes(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	tok := "abcdefghijklmnop1234"
	w := do(h, "POST", "/enginex/api/relay/session", `{"token":"`+tok+`","provider":"spotify","spotifyClientId":""}`, nil)
	var cr struct {
		OK  bool
		URL string
	}
	_ = json.Unmarshal(w.Body.Bytes(), &cr)
	if !cr.OK || cr.URL != "https://relay.example.com/m/spotify?t="+tok {
		t.Fatalf("create: %s", w.Body)
	}
	poll := func(p string) pollResponse {
		var pr pollResponse
		_ = json.Unmarshal(do(h, "GET", p+"/api/relay/session?t="+tok, "", nil).Body.Bytes(), &pr)
		return pr
	}
	if pr := poll(""); pr.Status != "waiting" || pr.Provider != "spotify" {
		t.Fatalf("poll: %+v", pr)
	}
	w = do(h, "GET", "/m/spotify?manual=1&t="+tok, "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "client_id="+testSpotifyClientID) ||
		!strings.Contains(w.Body.String(), "127.0.0.1%3a8080") && !strings.Contains(w.Body.String(), "127.0.0.1%3A8080") {
		t.Fatalf("spotify page: %d", w.Code)
	}
	if pr := poll("/enginex"); pr.Status != "scanned" {
		t.Fatalf("after scan: %+v", pr)
	}
	// Stateless fallback: unregistered token opened by phone.
	if w := do(h, "GET", "/enginex/m/spotify?manual=1&t=testtoken1234567890", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), testSpotifyClientID) {
		t.Fatalf("fallback page: %d", w.Code)
	}
	if w := do(h, "GET", "/m/deezer?t=short", "", nil); w.Code != 400 {
		t.Fatalf("short token: %d", w.Code)
	}
	// Done sessions survive repeated polls.
	s.sessions.update(tok, func(x *session) { x.Status = "done"; x.SpotifyToken = &spotifyToken{AccessToken: "a"} })
	for i := 0; i < 2; i++ {
		if pr := poll(""); pr.Status != "done" || pr.SpotifyToken == nil {
			t.Fatalf("poll %d: %+v", i, pr)
		}
	}
	s.sessions.update(tok, func(x *session) { x.Expires = time.Now().Add(-time.Second) })
	if pr := poll(""); pr.Status != "expired" || pr.SpotifyToken != nil {
		t.Fatalf("expired: %+v", pr)
	}
}

func TestParsePastedCode(t *testing.T) {
	cases := []struct{ in, code, redirect string }{
		{"http://127.0.0.1:8080/oauth/spotify/callback?code=AQB123&state=x", "AQB123", spotifyLoopbackURI},
		{"  AQBxyz  ", "AQBxyz", spotifyLoopbackURI},
		{"打开了 http://127.0.0.1:8080/oauth/spotify/callback?code=AQC9&state=t 页面", "AQC9", spotifyLoopbackURI},
		{"https://relay.example.com/oauth/spotify/callback?code=Z&state=t", "Z", "https://relay.example.com/oauth/spotify/callback"},
	}
	for _, c := range cases {
		code, red, err := parsePastedCode(c.in)
		if err != nil || code != c.code || red != c.redirect {
			t.Errorf("%q: %q %q %v", c.in, code, red, err)
		}
	}
	if _, _, err := parsePastedCode("http://127.0.0.1:8080/oauth/spotify/callback?error=access_denied"); err == nil {
		t.Error("error param must fail")
	}
}

func TestProfileExtraction(t *testing.T) {
	hop := "https://link.deezer.com/?awf=https%3A%2F%2Fwww.deezer.com%2Fprofile%2F6850245583%3Fhost%3D6850245583&dest=x"
	found := ""
	for _, v := range decodedForms(hop) {
		if m := profileRe[0].FindStringSubmatch(v); m != nil {
			found = m[1]
		}
	}
	if found != "6850245583" {
		t.Fatalf("got %q", found)
	}
	if !isDeezerHost("link.deezer.com") || isDeezerHost("deezer.com.evil.org") || isDeezerHost("evildeezer.com") {
		t.Fatal("host check")
	}
}

func TestDeezerPostNeedsInput(t *testing.T) {
	h := newTestServer(t).routes()
	w := do(h, "POST", "/m/deezer?t=abcdefghijklmnop1234", url.Values{"user": {""}}.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": "null"})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Enter a Deezer link") {
		t.Fatalf("%d", w.Code)
	}
}

func TestReviewFixes(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	// Only password-bearing deck calls make a session trusted (global sync).
	do(h, "POST", "/api/relay/session", `{"token":"trustedtoken00000001","provider":"deezer"}`, map[string]string{"X-Deemix-Password": defaultPassword})
	if x, _ := s.sessions.open("trustedtoken00000001", "deezer", ""); !x.Trusted {
		t.Fatal("registered with password must be trusted")
	}
	do(h, "POST", "/api/relay/session", `{"token":"anontoken00000000001","provider":"deezer"}`, nil)
	if x, _ := s.sessions.open("anontoken00000000001", "deezer", ""); x.Trusted {
		t.Fatal("anonymous session must not be trusted")
	}
	if x, _ := s.sessions.open("phoneonly00000000001", "deezer", ""); x.Trusted {
		t.Fatal("phone-created session must not be trusted")
	}
	// Expired QR codes stay dead.
	s.sessions.update("anontoken00000000001", func(x *session) { x.Expires = time.Now().Add(-time.Second) })
	if w := do(h, "GET", "/m/deezer?t=anontoken00000000001", "", nil); w.Code != 400 {
		t.Fatalf("expired token revived: %d", w.Code)
	}
	// The console ignores ?key= (no limiter bypass).
	if w := do(h, "GET", "/?key="+defaultPassword, "", nil); strings.Contains(w.Body.String(), "EngineX OS Console") {
		t.Fatal("panel must require the cookie")
	}
	// Anonymous session creation is rate limited per client.
	code := 0
	for i := 0; i < 40; i++ {
		token := "floodtoken" + strings.Repeat("0", 6) + string(rune('a'+i%26)) + string(rune('a'+i/26))
		code = do(h, "POST", "/api/relay/session", `{"token":"`+token+`","provider":"deezer"}`, nil).Code
	}
	if code != 429 {
		t.Fatalf("expected 429 after flood, got %d", code)
	}
}

func TestBPMKeysOnlyLeaveWithSecrets(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	hdr := map[string]string{"X-Deemix-Password": defaultPassword, "Content-Type": "application/json"}
	if w := do(h, "POST", "/api/config", `{"soundcloudClientId":"cid-value","getSongBpmKey":"gsb-value"}`, hdr); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	plain := do(h, "GET", "/api/config", "", hdr).Body.String()
	if strings.Contains(plain, "cid-value") || strings.Contains(plain, "gsb-value") || !strings.Contains(plain, `"getSongBpmKeySet":true`) {
		t.Fatalf("plain view: %s", plain)
	}
	secret := do(h, "GET", "/api/config?secrets=1", "", hdr).Body.String()
	if !strings.Contains(secret, "cid-value") || !strings.Contains(secret, "gsb-value") {
		t.Fatalf("secrets view: %s", secret)
	}
	if w := do(h, "GET", "/api/config?secrets=1", "", map[string]string{"X-Deemix-Password": "wrong"}); w.Code == 200 {
		t.Fatal("secrets served without the password")
	}
}

func TestSoundCloudPageNeedsACredentialAndPassesItOn(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	tok := "soundcloudtoken00001"
	if w := do(h, "GET", "/m/soundcloud?t="+tok, "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Connect SoundCloud") {
		t.Fatalf("without an app there is nothing to redirect to: %d %s", w.Code, w.Body)
	}
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	if w := do(h, "POST", "/m/soundcloud?t="+tok, "", form); w.Code == 200 {
		t.Fatalf("accepted empty submission without profile or credential: %s", w.Body)
	}
	if w := do(h, "POST", "/m/soundcloud?t="+tok, "clientId=cid", form); w.Code == 200 {
		t.Fatalf("accepted partial app credential without secret: %s", w.Body)
	}
	if w := do(h, "POST", "/m/soundcloud?t="+tok, "user=cave&clientId=cid&clientSecret=shh", form); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	poll := do(h, "GET", "/api/relay/session?t="+tok, "", nil).Body.String()
	if !strings.Contains(poll, `"status":"done"`) || !strings.Contains(poll, `"clientId":"cid"`) || !strings.Contains(poll, `"user":"cave"`) {
		t.Fatal(poll)
	}
}

func TestSoundCloudAccountLoginByPastedAddress(t *testing.T) {
	var verifier, redirect string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			r.ParseForm()
			id, secret, ok := r.BasicAuth()
			if !ok || id != "cid" || secret != "shh" || r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "abc" {
				t.Errorf("token request %v", r.Form)
			}
			verifier, redirect = r.Form.Get("code_verifier"), r.Form.Get("redirect_uri")
			w.Write([]byte(`{"access_token":"u1","refresh_token":"r1","expires_in":3600}`))
		case "/me":
			if r.Header.Get("Authorization") != "OAuth u1" {
				t.Error("no token on /me")
			}
			w.Write([]byte(`{"id":8,"username":"me"}`))
		}
	}))
	defer api.Close()
	soundCloudTokenURL, soundCloudAPIURL = api.URL+"/token", api.URL
	s := newTestServer(t)
	s.cfg.update(func(c *config) { c.SoundCloudClientID, c.SoundCloudSecret = "cid", "shh" })
	h := s.routes()
	tok := "soundcloudlogin00001"
	direct := do(h, "GET", "/m/soundcloud?t="+tok, "", nil)
	if direct.Code != http.StatusFound || !strings.HasPrefix(direct.Header().Get("Location"), soundCloudAuthorizeURL+"?") || !strings.Contains(direct.Header().Get("Location"), "oauth%2Fsoundcloud%2Fcallback") {
		t.Fatalf("%d %s", direct.Code, direct.Header().Get("Location"))
	}
	page := do(h, "GET", "/m/soundcloud?manual=1&t="+tok, "", nil).Body.String()
	if !strings.Contains(page, "code_challenge_method=S256") || !strings.Contains(page, "client_id=cid") || strings.Contains(page, "shh") || !strings.Contains(page, "oauth%2Fsoundcloud%2Fcallback") {
		t.Fatal(page)
	}
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	foreign := url.QueryEscape("http://127.0.0.1:8765/callback?code=abc&state=someoneelse00000001")
	if w := do(h, "POST", "/m/soundcloud?t="+tok, "callback="+foreign, form); w.Code == 200 {
		t.Fatal("address from another login accepted")
	}
	pasted := url.QueryEscape("http://127.0.0.1:8765/callback?code=abc&state=" + tok)
	if w := do(h, "POST", "/m/soundcloud?t="+tok, "callback="+pasted, form); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if verifier == "" || redirect != soundCloudLoopback {
		t.Fatalf("verifier %q redirect %q", verifier, redirect)
	}
	if w := do(h, "GET", "/m/soundcloud?t="+tok, "", nil); w.Code != 200 {
		t.Fatalf("a finished QR code should say so, not log in again: %d", w.Code)
	}
	poll := do(h, "GET", "/api/relay/session?t="+tok, "", nil).Body.String()
	if !strings.Contains(poll, `"userToken":"u1"`) || !strings.Contains(poll, `"refreshToken":"r1"`) || !strings.Contains(poll, `"userId":8`) {
		t.Fatal(poll)
	}
}

func TestNoFixedDefaultPassword(t *testing.T) {
	dir := t.TempDir()
	cfg, err := loadConfig(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "initial-password"))
	if info, _ := os.Stat(filepath.Join(dir, "initial-password")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(err)
	}
	if cfg.checkPassword(legacyDefaultPassword) || !cfg.checkPassword(strings.TrimSpace(string(b))) || cfg.get().PasswordIsDefault {
		t.Fatal("first start must use the random initial password")
	}
	// A legacy config still on the old default may log in but not read secrets or use Stems.
	s := newTestServer(t)
	if err := s.cfg.setPassword(legacyDefaultPassword); err != nil {
		t.Fatal(err)
	}
	h := s.routes()
	hdr := map[string]string{"X-Deemix-Password": legacyDefaultPassword}
	if w := do(h, "GET", "/api/config", "", hdr); w.Code != 200 {
		t.Fatalf("legacy login: %d", w.Code)
	}
	if w := do(h, "GET", "/api/config?secrets=1", "", hdr); w.Code != 403 {
		t.Fatalf("legacy secrets: %d", w.Code)
	}
	if w := do(h, "GET", "/api/config", "", nil); w.Code != 401 {
		t.Fatal("no password")
	}
	if w := do(h, "GET", "/api/config?key="+legacyDefaultPassword, "", nil); w.Code != 401 {
		t.Fatalf("password from the query string accepted: %d", w.Code)
	}
}

func TestLimiterKeysIPv6ByPrefixAndNeverWipes(t *testing.T) {
	l := newLimiter(time.Minute, 2)
	l.fail("2001:db8:1:2::1")
	l.fail("2001:db8:1:2::ffff")
	if !l.blocked("2001:db8:1:2:abcd::9") {
		t.Fatal("same /64 must share one key")
	}
	for i := 0; i < maxLimiterKeys+5; i++ {
		l.fail("10." + strconv.Itoa(i/65536) + "." + strconv.Itoa(i/256%256) + "." + strconv.Itoa(i%256))
	}
	if len(l.m) > maxLimiterKeys {
		t.Fatalf("%d keys", len(l.m))
	}
	l.fail("2001:db8:1:2::1")
	if !l.blocked("2001:db8:1:2::1") {
		t.Fatal("a flood released a blocked client")
	}
}

func TestAnonymousPollDoesNotCreateSessions(t *testing.T) {
	s := newTestServer(t)
	if pr := s.sessions.poll("unknowntoken00000001", "", false); pr.Status != "expired" || s.sessions.exists("unknowntoken00000001") {
		t.Fatalf("%+v", pr)
	}
	if pr := s.sessions.poll("unknowntoken00000002", "", true); pr.Status != "waiting" {
		t.Fatalf("deck poll after restart: %+v", pr)
	}
}

func TestSecondCompletionIsIdempotent(t *testing.T) {
	s := newTestServer(t)
	s.sessions.register("completetoken0000001", "soundcloud", "", true)
	synced := 0
	sync := func(bool) error { synced++; return nil }
	if err := s.sessions.complete("completetoken0000001", "soundcloud", sync, func(x *session) { x.SoundCloud = &soundCloudInfo{User: "a"} }); err != nil {
		t.Fatal(err)
	}
	err := s.sessions.complete("completetoken0000001", "soundcloud", sync, func(x *session) { x.SoundCloud = &soundCloudInfo{User: "b"} })
	if doneOK(err) != nil || synced != 1 {
		t.Fatalf("%v synced=%d", err, synced)
	}
	if x, _ := s.sessions.get("completetoken0000001"); x.SoundCloud.User != "a" {
		t.Fatal("a done login was replaced")
	}
	if err := s.sessions.complete("completetoken0000001", "deezer", sync, func(*session) {}); err != errSessionGone {
		t.Fatalf("wrong provider: %v", err)
	}
}

func TestStaleDefaultPasswordFlagIsCleared(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, c := range []struct {
		pw   string
		want bool
	}{{"someone-changed-it", false}, {legacyDefaultPassword, true}} {
		h, _ := bcrypt.GenerateFromPassword([]byte(c.pw), bcrypt.MinCost)
		b, _ := json.Marshal(map[string]any{"passwordHash": string(h), "passwordIsDefault": true})
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.get().PasswordIsDefault; got != c.want {
			t.Fatalf("password %q: PasswordIsDefault = %v, want %v", c.pw, got, c.want)
		}
	}
}

// The relay swaps the password for a token, and only the token reaches the deck.
func TestBeatportPageLogsInAndPassesOnlyTheToken(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/o/token/":
			r.ParseForm()
			if r.Form.Get("grant_type") != "password" || r.Form.Get("username") != "dj" || r.Form.Get("password") != "secret-pw" {
				w.WriteHeader(400)
				return
			}
			io.WriteString(w, `{"access_token":"bp-access","refresh_token":"bp-refresh","expires_in":36000}`)
		case "/my/playlists/", "/catalog/charts/":
			if r.Header.Get("Authorization") != "Bearer bp-access" {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, `{"results":[]}`)
		default:
			w.WriteHeader(404) // no website session: the password grant is the fallback
		}
	}))
	defer api.Close()
	s := newTestServer(t)
	s.beatportURL = api.URL
	h := s.routes()
	tok := "beatporttoken000001"
	if w := do(h, "GET", "/m/beatport?t="+tok, "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Connect Beatport") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	if w := do(h, "POST", "/m/beatport?t="+tok, "user=dj&password=wrong", form); w.Code == 200 || !strings.Contains(w.Body.String(), "Beatport sign-in failed") {
		t.Fatalf("wrong password accepted: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/m/beatport?t="+tok, "user=dj&password=secret-pw", form); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	poll := do(h, "GET", "/api/relay/session?t="+tok, "", nil).Body.String()
	if !strings.Contains(poll, `"status":"done"`) || !strings.Contains(poll, `"access_token":"bp-access"`) || strings.Contains(poll, "secret-pw") {
		t.Fatal(poll)
	}
}

func TestMultiDeckHubRegistrationAndAccessCodeLogin(t *testing.T) {
	stemsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"ok":true,"protocol":"engine-5.0.4","separator":"spectral-hpss-approximation","backend":"hpss","device":"Claw-ai","sessions":1,"busy":false}`)
			return
		}
		w.WriteHeader(404)
	}))
	defer stemsSrv.Close()

	s := newTestServer(t)
	target, err := parseStemsTarget(stemsSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.stems = newStemsProxy(target, "")
	h := s.routes()

	// Deck 1 registers via GET /api/config headers.
	w := do(h, "GET", "/api/config?secrets=1", "", map[string]string{
		"X-Deemix-Password":       defaultPassword,
		"X-EngineX-Deck-IP":       "192.168.1.224",
		"X-EngineX-Deck-Role":     "13",
		"X-EngineX-Deck-Version":  "5.3.0.4",
		"X-EngineX-Deck-Code":     "ABCD-1234",
		"X-EngineX-Deck-LoggedIn": "deezer,soundcloud",
	})
	if w.Code != 200 {
		t.Fatalf("deck 1 config: %d %s", w.Code, w.Body)
	}

	// Deck 2 registers via POST /api/relay/deck.
	w = do(h, "POST", "/api/relay/deck", `{"lanIp":"192.168.1.238","role":"24","version":"5.3.0.4","accessCode":"K7M9-P4X2","loggedIn":["deezer","spotify"]}`, map[string]string{
		"X-Deemix-Password": defaultPassword,
		"Content-Type":      "application/json",
	})
	if w.Code != 200 {
		t.Fatalf("deck 2 post: %d %s", w.Code, w.Body)
	}

	// Verify GET /api/config returns both decks and stems status without leaking accessCode.
	w = do(h, "GET", "/api/config", "", map[string]string{"X-Deemix-Password": defaultPassword})
	if w.Code != 200 {
		t.Fatalf("config get: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if strings.Contains(body, "ABCD-1234") || strings.Contains(body, "K7M9-P4X2") {
		t.Fatalf("accessCode leaked in /api/config: %s", body)
	}
	var resp struct {
		Decks []deckView  `json:"decks"`
		Stems stemsStatus `json:"stems"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Decks) != 2 || !resp.Decks[0].Online || resp.Decks[0].LANIP != "192.168.1.224" || resp.Decks[0].Role != "13" || resp.Decks[1].LANIP != "192.168.1.238" || resp.Decks[1].Role != "24" {
		t.Fatalf("unexpected decks: %+v", resp.Decks)
	}
	if !resp.Stems.Online || resp.Stems.Device != "Claw-ai" || resp.Stems.Backend != "hpss" || resp.Stems.Busy {
		t.Fatalf("unexpected stems status: %+v", resp.Stems)
	}

	// Reload deckStore from disk to verify persistence in decks.json.
	reloaded := newDeckStore(s.decks.path)
	if !reloaded.checkAccessCode("ABCD-1234") || !reloaded.checkAccessCode("abcd1234") || !reloaded.checkAccessCode("k7m9-p4x2") {
		t.Fatal("reloaded deckStore did not match saved access codes")
	}

	// Login at /login using Deck 1's AccessCode (exact and case/hyphen-insensitive).
	for _, code := range []string{"ABCD-1234", "abcd1234", "k7m9-p4x2"} {
		lw := do(h, "POST", "/login", "password="+url.QueryEscape(code), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
		if lw.Code != 303 || len(lw.Result().Cookies()) == 0 {
			t.Fatalf("login with deck access code %q failed: %d", code, lw.Code)
		}
		cookie := lw.Result().Cookies()[0]
		pw := do(h, "GET", "/", "", map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
		panel := pw.Body.String()
		if pw.Code != 200 || !strings.Contains(panel, "Connected Deck Cluster (Multi-Deck Hub)") || !strings.Contains(panel, "http://192.168.1.224:8080") || !strings.Contains(panel, "Claw-ai") {
			t.Fatalf("panel missing multi-deck hub or stems info: %d %s", pw.Code, panel)
		}
	}
}

func TestRelayQuickTunnelAndDynamicPublicURL(t *testing.T) {
	stateDir := t.TempDir()
	fakeScript := `#!/bin/sh
echo "2026-11-08T00:00:00Z INF Requesting new quick Tunnel on trycloudflare.com..."
echo "2026-11-08T00:00:00Z INF |  https://enginex-relay-4321.trycloudflare.com  |"
exec sleep 30
`
	dlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cloudflared-linux-arm64" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(fakeScript))
			return
		}
		http.NotFound(w, r)
	}))
	defer dlSrv.Close()

	oldBase := relayCloudflaredDownloadBaseURL
	oldArch := relayCloudflaredGOARCH
	oldPaths := relayCloudflaredSearchPaths
	oldLook := relayCloudflaredLookPath

	relayCloudflaredDownloadBaseURL = dlSrv.URL
	relayCloudflaredGOARCH = "arm64"
	relayCloudflaredSearchPaths = nil
	relayCloudflaredLookPath = func(string) (string, error) { return "", os.ErrNotExist }

	defer func() {
		relayCloudflaredDownloadBaseURL = oldBase
		relayCloudflaredGOARCH = oldArch
		relayCloudflaredSearchPaths = oldPaths
		relayCloudflaredLookPath = oldLook
	}()

	s := newTestServer(t)
	s.setPublicURL("")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	gotURL, err := startQuickTunnel(ctx, "0.0.0.0:6595", stateDir, s.setPublicURL)
	if err != nil {
		t.Fatalf("startQuickTunnel error: %v", err)
	}
	wantURL := "https://enginex-relay-4321.trycloudflare.com"
	if gotURL != wantURL {
		t.Fatalf("gotURL = %q, want %q", gotURL, wantURL)
	}
	if s.publicURL() != wantURL {
		t.Fatalf("s.publicURL() = %q, want %q", s.publicURL(), wantURL)
	}
	if s.spotifyHTTPSRedirect() != wantURL+"/oauth/spotify/callback" {
		t.Fatalf("spotifyHTTPSRedirect() = %q", s.spotifyHTTPSRedirect())
	}

	h := s.routes()
	w := do(h, "GET", "/api/config", "", map[string]string{"X-Deemix-Password": defaultPassword})
	if w.Code != 200 || !strings.Contains(w.Body.String(), wantURL) {
		t.Fatalf("GET /api/config missing tunnel URL: %d %s", w.Code, w.Body)
	}
}

func TestSpotifyBuiltinRelayFallbackRequestsStreaming(t *testing.T) {
	cfg, err := loadConfig(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	clientID := cfg.get().SpotifyClientID
	if clientID != "65b708073fc0480ea92a077233ca87bd" {
		t.Fatal("relay has no desktop fallback")
	}
	a := newSpotifyAuth(filepath.Join(t.TempDir(), "learned.json"), "https://relay.example.invalid/oauth/spotify/callback")
	u, err := url.Parse(a.authorizeURL(clientID, spotifyLoopbackURI, "state", "verifier"))
	if err != nil {
		t.Fatal(err)
	}
	scope := " " + u.Query().Get("scope") + " "
	if !strings.Contains(scope, " streaming ") || !strings.Contains(scope, " user-read-private ") || u.Query().Get("redirect_uri") != spotifyDesktopURI || a.useHTTPS(context.Background(), clientID) {
		t.Fatal("desktop fallback used wrong scopes or redirect")
	}
	if spotifyClientRedirect(testSpotifyClientID, spotifyLoopbackURI) != spotifyLoopbackURI {
		t.Fatal("custom app redirect changed")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQuickTunnelConcurrentPublicURLAndSpotifyRedirectNoRace(t *testing.T) {
	s := newTestServer(t)
	if err := s.cfg.update(func(c *config) { c.SoundCloudClientID = "sc-app-id" }); err != nil {
		t.Fatal(err)
	}
	s.setPublicURL("")

	s.spotify.hc = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			redir := r.URL.Query().Get("redirect_uri")
			body := "login"
			if redir != "https://tun1.trycloudflare.com/oauth/spotify/callback" {
				body = "INVALID_CLIENT: Invalid redirect URI"
			}
			return &http.Response{
				StatusCode: 200,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}
	// Pre-tunnel probe before Quick Tunnel assigns an https URL.
	if s.spotify.useHTTPS(context.Background(), testSpotifyClientID) {
		t.Fatal("useHTTPS returned true before Quick Tunnel started")
	}
	pre := s.soundCloudPageData(langEN, session{Verifier: "v0123456789012345678901234567890123456789012"}, "tok1", "")

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			s.setPublicURL("https://tun1.trycloudflare.com")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			_ = s.soundCloudPageData(langEN, session{Verifier: "v0123456789012345678901234567890123456789012"}, "tok1", "")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_ = s.spotify.useHTTPS(context.Background(), testSpotifyClientID)
		}
	}()
	wg.Wait()

	preU, err := url.Parse(pre.AuthLoopback)
	if err != nil || preU.Query().Get("redirect_uri") != soundCloudLoopback {
		t.Fatalf("pre-tunnel SoundCloud redirect_uri = %q, want %q", preU.Query().Get("redirect_uri"), soundCloudLoopback)
	}
	if !s.spotify.useHTTPS(context.Background(), testSpotifyClientID) {
		t.Fatal("stale pre-tunnel negative probe poisoned useHTTPS after Quick Tunnel started")
	}
}

func TestPasswordChangeRequiresRelayPassword(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()

	if err := s.cfg.setPassword("relay-owner-pass-1234"); err != nil {
		t.Fatal(err)
	}
	s.decks.upsert(deckInfo{ID: "192.168.1.224", LANIP: "192.168.1.224", AccessCode: "ABCD-1234"})

	lw := do(h, "POST", "/login", "password=ABCD-1234", map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if lw.Code != 303 || len(lw.Result().Cookies()) == 0 {
		t.Fatalf("deck code login status = %d", lw.Code)
	}
	cookie := lw.Result().Cookies()[0]

	w := do(h, "POST", "/api/config",
		"currentPassword=ABCD-1234&newPassword=changed-pass-5678",
		map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Cookie":       cookie.Name + "=" + cookie.Value,
		})
	if w.Code != 403 {
		t.Fatalf("expected 403 when currentPassword is deck code, got %d: %s", w.Code, w.Body.String())
	}
	if !s.cfg.checkPassword("relay-owner-pass-1234") {
		t.Fatal("relay password changed without current relay password")
	}

	wOK := do(h, "POST", "/api/config",
		"currentPassword=relay-owner-pass-1234&newPassword=changed-pass-5678",
		map[string]string{
			"Content-Type":      "application/x-www-form-urlencoded",
			"X-Deemix-Password": "relay-owner-pass-1234",
		})
	if wOK.Code != 200 || !s.cfg.checkPassword("changed-pass-5678") {
		t.Fatalf("valid relay password change failed: %d %s", wOK.Code, wOK.Body.String())
	}
}

func TestAppleMusicHelperConfig(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	if err := s.cfg.setPassword("relay-owner-pass-1234"); err != nil {
		t.Fatal(err)
	}
	hdrs := map[string]string{
		"Content-Type":      "application/json",
		"X-Deemix-Password": "relay-owner-pass-1234",
	}

	wBad := do(h, "POST", "/api/config", `{"appleMusicHelperUrl":"http://127.0.0.1:12341?bad=1"}`, hdrs)
	if wBad.Code != 400 {
		t.Fatalf("expected 400 for invalid helper url, got %d: %s", wBad.Code, wBad.Body.String())
	}

	wSave := do(h, "POST", "/api/config", `{"appleMusicHelperUrl":"http://192.168.6.104:12341","appleMusicHelperLoginUrl":"http://192.168.6.104:12342","appleMusicHelperToken":"am-secret-123"}`, hdrs)
	if wSave.Code != 200 {
		t.Fatalf("save helper failed: %d %s", wSave.Code, wSave.Body.String())
	}

	wGet := do(h, "GET", "/api/config?secrets=1", "", hdrs)
	if wGet.Code != 200 {
		t.Fatalf("get config secrets failed: %d %s", wGet.Code, wGet.Body.String())
	}
	var got struct {
		OK     bool `json:"ok"`
		Config struct {
			AppleMusicHelperURL      string `json:"appleMusicHelperUrl"`
			AppleMusicHelperLoginURL string `json:"appleMusicHelperLoginUrl"`
			AppleMusicHelperTokenSet bool   `json:"appleMusicHelperTokenSet"`
			AppleMusicHelperToken    string `json:"appleMusicHelperToken"`
		} `json:"config"`
	}
	if err := json.Unmarshal(wGet.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.Config.AppleMusicHelperURL != "http://192.168.6.104:12341" || got.Config.AppleMusicHelperLoginURL != "http://192.168.6.104:12342" || !got.Config.AppleMusicHelperTokenSet || got.Config.AppleMusicHelperToken != "am-secret-123" {
		t.Fatalf("unexpected helper config: %+v", got)
	}

	wClear := do(h, "POST", "/api/config", `{"clearAppleMusicHelper":"1"}`, hdrs)
	if wClear.Code != 200 {
		t.Fatalf("clear helper failed: %d %s", wClear.Code, wClear.Body.String())
	}
	c := s.cfg.get()
	if c.AppleMusicHelperURL != "" || c.AppleMusicHelperLoginURL != "" || c.AppleMusicHelperToken != "" {
		t.Fatalf("expected cleared helper config, got %+v", c)
	}
}

func TestAppleMusicRelayURLChangeWithoutTokenClearsSavedToken(t *testing.T) {
	oldProbe := testAppleMusicHelperProbeURL
	testAppleMusicHelperProbeURL = ""
	defer func() { testAppleMusicHelperProbeURL = oldProbe }()

	s := newTestServer(t)
	h := s.routes()
	if err := s.cfg.setPassword("relay-owner-pass-1234"); err != nil {
		t.Fatal(err)
	}
	hdrs := map[string]string{
		"Content-Type":      "application/json",
		"X-Deemix-Password": "relay-owner-pass-1234",
	}

	if w := do(h, "POST", "/api/config", `{"appleMusicHelperUrl":"http://192.168.6.104:12341","appleMusicHelperLoginUrl":"http://192.168.6.104:12342","appleMusicHelperToken":"tok-host-A"}`, hdrs); w.Code != 200 {
		t.Fatalf("save A: %d %s", w.Code, w.Body.String())
	}

	// Same URL with empty token preserves existing token while updating login URL.
	if w := do(h, "POST", "/api/config", `{"appleMusicHelperUrl":"http://192.168.6.104:12341","appleMusicHelperLoginUrl":"http://192.168.6.104:22342","appleMusicHelperToken":""}`, hdrs); w.Code != 200 {
		t.Fatalf("update login url on same host: %d %s", w.Code, w.Body.String())
	}
	if c := s.cfg.get(); c.AppleMusicHelperToken != "tok-host-A" || c.AppleMusicHelperLoginURL != "http://192.168.6.104:22342" {
		t.Fatalf("same-URL save lost token or login URL: %+v", c)
	}

	// Changing URL without providing a new token must clear the old token (and stale login URL when omitted).
	if w := do(h, "POST", "/api/config", `{"appleMusicHelperUrl":"http://192.168.6.200:12341","appleMusicHelperToken":""}`, hdrs); w.Code != 200 {
		t.Fatalf("change to host B: %d %s", w.Code, w.Body.String())
	}
	wGet := do(h, "GET", "/api/config?secrets=1", "", hdrs)
	var got struct {
		Config struct {
			URL   string `json:"appleMusicHelperUrl"`
			Login string `json:"appleMusicHelperLoginUrl"`
			Set   bool   `json:"appleMusicHelperTokenSet"`
			Token string `json:"appleMusicHelperToken"`
		} `json:"config"`
	}
	if err := json.Unmarshal(wGet.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Config.URL != "http://192.168.6.200:12341" || got.Config.Login != "" || got.Config.Set || got.Config.Token != "" {
		t.Fatalf("expected cleared token and loginURL after URL change, got %+v", got.Config)
	}
}

func TestAppleMusicAutodetectPreservesTokenOnConsoleSave(t *testing.T) {
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer probe.Close()
	old := testAppleMusicHelperProbeURL
	testAppleMusicHelperProbeURL = probe.URL + "/healthz"
	defer func() { testAppleMusicHelperProbeURL = old }()
	t.Setenv("ENGINEX_AMD_TOKEN", "tok-auto")

	if localLANIPv4() == "" {
		t.Skip("host has no private/tailnet IPv4 address for auto-detect")
	}

	s := newTestServer(t)
	h := s.routes()
	if err := s.cfg.setPassword("relay-owner-pass-1234"); err != nil {
		t.Fatal(err)
	}
	hdrs := map[string]string{
		"Content-Type":      "application/json",
		"X-Deemix-Password": "relay-owner-pass-1234",
	}

	readSecrets := func() (url, login, tok string, set bool) {
		w := do(h, "GET", "/api/config?secrets=1", "", hdrs)
		if w.Code != 200 {
			t.Fatalf("get secrets: %d %s", w.Code, w.Body.String())
		}
		var out struct {
			Config struct {
				URL   string `json:"appleMusicHelperUrl"`
				Login string `json:"appleMusicHelperLoginUrl"`
				Set   bool   `json:"appleMusicHelperTokenSet"`
				Token string `json:"appleMusicHelperToken"`
			} `json:"config"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Config.URL, out.Config.Login, out.Config.Token, out.Config.Set
	}

	detURL, detLogin, detTok, detSet := readSecrets()
	if detURL == "" || !detSet || detTok != "tok-auto" {
		t.Fatalf("expected initial auto-detected helper + token, got url=%q set=%v tok=%q", detURL, detSet, detTok)
	}

	// Saving the auto-detected URLs with an empty token box must NOT drop tok-auto.
	saveBody, _ := json.Marshal(map[string]string{
		"appleMusicHelperUrl":      detURL,
		"appleMusicHelperLoginUrl": detLogin,
		"appleMusicHelperToken":    "",
	})
	if ws := do(h, "POST", "/api/config", string(saveBody), hdrs); ws.Code != 200 {
		t.Fatalf("save detected URLs: %d %s", ws.Code, ws.Body.String())
	}
	afterURL, _, afterTok, afterSet := readSecrets()
	if afterURL != detURL || !afterSet || afterTok != "tok-auto" {
		t.Fatalf("Save on auto-detected helper dropped token: url=%q set=%v tok=%q", afterURL, afterSet, afterTok)
	}

	// Console HTML should keep auto-detected URLs as placeholders rather than pre-filling .value unconditionally.
	lw := do(h, "POST", "/login", "password=relay-owner-pass-1234", map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if lw.Code != 303 || len(lw.Result().Cookies()) == 0 {
		t.Fatalf("console login: %d", lw.Code)
	}
	cookie := lw.Result().Cookies()[0]
	wPage := do(h, "GET", "/", "", map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if wPage.Code != 200 || !strings.Contains(wPage.Body.String(), "appleMusicHelperAuto") {
		t.Fatalf("expected console page to render auto-detected helper via appleMusicHelperAuto placeholder: code=%d", wPage.Code)
	}

	// Saving a different helper URL with an empty token must NOT expose the local helper's tok-auto.
	if wd := do(h, "POST", "/api/config", `{"appleMusicHelperUrl":"http://192.168.250.99:12341","appleMusicHelperToken":""}`, hdrs); wd.Code != 200 {
		t.Fatalf("save custom URL: %d %s", wd.Code, wd.Body.String())
	}
	customURL, _, customTok, customSet := readSecrets()
	if customURL != "http://192.168.250.99:12341" || customSet || customTok != "" {
		t.Fatalf("custom helper URL leaked local auto token: url=%q set=%v tok=%q", customURL, customSet, customTok)
	}
}

func TestAppleMusicAutodetectPrivateAndTailnetOnly(t *testing.T) {
	if mode := os.Getenv("TEST_RELAY_NETNS_CASE"); mode != "" {
		runCmd := func(args ...string) {
			t.Helper()
			if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
				t.Fatalf("%v failed: %v (%s)", args, err, out)
			}
		}
		runCmd("ip", "link", "set", "lo", "up")
		switch mode {
		case "public_only":
			runCmd("ip", "link", "add", "veth0", "type", "veth", "peer", "name", "veth1")
			runCmd("ip", "link", "set", "veth0", "up")
			runCmd("ip", "link", "set", "veth1", "up")
			runCmd("ip", "addr", "add", "198.51.100.10/24", "dev", "veth0")
			runCmd("ip", "route", "add", "default", "via", "198.51.100.1", "dev", "veth0")
		case "non_cgnat_100":
			runCmd("ip", "link", "add", "veth0", "type", "veth", "peer", "name", "veth1")
			runCmd("ip", "link", "set", "veth0", "up")
			runCmd("ip", "link", "set", "veth1", "up")
			runCmd("ip", "addr", "add", "100.128.1.2/24", "dev", "veth0")
			runCmd("ip", "route", "add", "default", "via", "100.128.1.1", "dev", "veth0")
		case "public_default_with_tailnet":
			runCmd("ip", "link", "add", "veth0", "type", "veth", "peer", "name", "veth1")
			runCmd("ip", "link", "set", "veth0", "up")
			runCmd("ip", "link", "set", "veth1", "up")
			runCmd("ip", "addr", "add", "198.51.100.10/24", "dev", "veth0")
			runCmd("ip", "route", "add", "default", "via", "198.51.100.1", "dev", "veth0")
			runCmd("ip", "link", "add", "ts0", "type", "veth", "peer", "name", "ts1")
			runCmd("ip", "link", "set", "ts0", "up")
			runCmd("ip", "link", "set", "ts1", "up")
			runCmd("ip", "addr", "add", "100.90.1.2/10", "dev", "ts0")
		default:
			t.Fatalf("unknown mode %q", mode)
		}

		probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer probe.Close()
		old := testAppleMusicHelperProbeURL
		testAppleMusicHelperProbeURL = probe.URL + "/healthz"
		defer func() { testAppleMusicHelperProbeURL = old }()
		t.Setenv("ENGINEX_AMD_TOKEN", "tok-auto")

		s := newTestServer(t)
		h := s.routes()
		if err := s.cfg.setPassword("relay-owner-pass-1234"); err != nil {
			t.Fatal(err)
		}
		w := do(h, "GET", "/api/config?secrets=1", "", map[string]string{"X-Deemix-Password": "relay-owner-pass-1234"})
		var got struct {
			Config struct {
				URL   string `json:"appleMusicHelperUrl"`
				Token string `json:"appleMusicHelperToken"`
			} `json:"config"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if mode == "public_default_with_tailnet" {
			if got.Config.URL != "http://100.90.1.2:12341" || got.Config.Token != "tok-auto" {
				t.Fatalf("expected tailnet helper URL + token, got %+v", got.Config)
			}
		} else {
			if got.Config.URL != "" || got.Config.Token != "" {
				t.Fatalf("public IP leaked over plain HTTP in mode %s: %+v", mode, got.Config)
			}
		}
		return
	}

	if runtime.GOOS != "linux" {
		t.Skip("network namespace auto-detect test runs on Linux")
	}
	if err := exec.Command("unshare", "-n", "ip", "link", "show", "lo").Run(); err != nil {
		t.Skipf("unshare -n unavailable: %v", err)
	}
	for _, mode := range []string{"public_only", "non_cgnat_100", "public_default_with_tailnet"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command("unshare", "-n", os.Args[0], "-test.run=^TestAppleMusicAutodetectPrivateAndTailnetOnly$", "-test.v")
			cmd.Env = append(os.Environ(), "TEST_RELAY_NETNS_CASE="+mode)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("mode %s failed: %v\n%s", mode, err, out)
			}
		})
	}
}

// Typed without its last slash, the address showed the page, and its sign-in went to /login beside /enginex.
func TestRelayPageWithoutItsLastSlash(t *testing.T) {
	h := newTestServer(t).routes()
	for ask, want := range map[string]string{"/enginex": "/enginex/", "/enginex?lang=en": "/enginex/?lang=en"} {
		w := do(h, "GET", ask, "", nil)
		if w.Code != http.StatusFound || w.Header().Get("Location") != want {
			t.Errorf("%s: status %d to %q, want %q", ask, w.Code, w.Header().Get("Location"), want)
		}
	}
	for _, p := range []string{"/", "/enginex/"} {
		if w := do(h, "GET", p, "", nil); w.Code != 200 {
			t.Errorf("%s: status %d", p, w.Code)
		}
	}
}

func TestRelayPagesKeepSubpathPrefix(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	tok := "subpathtoken12345678"

	bp := do(h, "GET", "/enginex/m/beatport?t="+tok, "", nil)
	if bp.Code != 200 {
		t.Fatalf("beatport GET: %d", bp.Code)
	}
	bpBody := bp.Body.String()
	if strings.Contains(bpBody, `action="/`) || !strings.Contains(bpBody, `action="beatport?t=`+tok) {
		t.Errorf("beatport form action drops /enginex prefix:\n%s", bpBody)
	}
	if strings.Contains(bpBody, `href="/`) {
		t.Errorf("beatport page contains root-relative href dropping /enginex:\n%s", bpBody)
	}

	dz := do(h, "GET", "/enginex/m/deezer?t="+tok, "", nil)
	if dz.Code != 200 {
		t.Fatalf("deezer GET: %d", dz.Code)
	}
	dzBody := dz.Body.String()
	if strings.Contains(dzBody, `base='/m/deezer'`) || !strings.Contains(dzBody, `base='deezer'`) {
		t.Errorf("deezer browser base drops /enginex prefix:\n%s", dzBody)
	}
	if strings.Contains(dzBody, `href="/`) {
		t.Errorf("deezer page contains root-relative href dropping /enginex:\n%s", dzBody)
	}

	for _, p := range []string{"/enginex/", "/enginex/m/spotify?manual=1&t=" + tok, "/enginex/m/soundcloud?manual=1&t=" + tok} {
		w := do(h, "GET", p, "", nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), `href="/`) || strings.Contains(w.Body.String(), `action="/`) {
			t.Errorf("%s: status=%d or root-relative link/action in body", p, w.Code)
		}
	}
	badLogin := do(h, "POST", "/enginex/login?lang=en", "password=wrong", map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if badLogin.Code != 401 || strings.Contains(badLogin.Body.String(), `href="/`) || !strings.Contains(badLogin.Body.String(), `href="./?lang=zh-CN"`) {
		t.Errorf("failed /enginex/login dropped prefix or pointed at POST-only /login: %d\n%s", badLogin.Code, badLogin.Body.String())
	}
}

func TestUnknownSessionPollsDoNotConsumeNewSessionQuota(t *testing.T) {
	s := newTestServer(t)
	h := s.routes()
	for i := 0; i < 45; i++ {
		w := do(h, "GET", "/api/relay/session?t=goneqrsession0000"+strconv.Itoa(100+i), "", nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"expired"`) {
			t.Fatalf("poll %d: got %d %s, want 200 expired", i, w.Code, w.Body.String())
		}
	}
	if w := do(h, "POST", "/api/relay/session", `{"token":"freshdecksession0001","provider":"deezer"}`, nil); w.Code != 200 {
		t.Fatalf("stale polls exhausted new-session quota for deck create: %d %s", w.Code, w.Body.String())
	}
	if w := do(h, "GET", "/m/deezer?t=freshphonesession001", "", nil); w.Code != 200 {
		t.Fatalf("stale polls exhausted new-session quota for phone QR open: %d %s", w.Code, w.Body.String())
	}
}

func TestDeckConsoleURLKeepsOnlyHTTPAndHTTPSWithHost(t *testing.T) {
	ds := newDeckStore("")
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"http", "http://192.168.1.50:8080", "http://192.168.1.50:8080"},
		{"https", "https://deck.local/console", "https://deck.local/console"},
		{"javascript", "javascript:alert(1)", ""},
		{"data", "data:text/html,hi", ""},
		{"ftp", "ftp://192.168.1.50", ""},
		{"no-host-http", "http://", ""},
		{"no-host-https", "https:///path", ""},
		{"relative", "/relative", ""},
		{"port-only", "http://:8080", ""},
		{"scheme-relative", "//deck.local", ""},
		{"explicit-invalid-does-not-fallback-to-lanip", "javascript:alert(1)", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := deckInfo{ID: tc.name, Model: "SC5000", ConsoleURL: tc.raw}
			if tc.name == "explicit-invalid-does-not-fallback-to-lanip" {
				in.LANIP = "192.168.50.52"
			}
			got := ds.upsert(in)
			if got.ConsoleURL != tc.want || got.view(time.Now()).ConsoleURL != tc.want {
				t.Fatalf("raw=%q got=%q view=%q want=%q", tc.raw, got.ConsoleURL, got.view(time.Now()).ConsoleURL, tc.want)
			}
		})
	}
	got := ds.upsert(deckInfo{ID: "derived", LANIP: "192.168.50.51"})
	if got.ConsoleURL != "http://192.168.50.51:8080" {
		t.Fatalf("derived console URL=%q", got.ConsoleURL)
	}

	s := newTestServer(t)
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"valid-http", "https://deck.local:8443", "https://deck.local:8443"},
		{"invalid-scheme", "javascript:void(0)", ""},
	} {
		body, _ := json.Marshal(map[string]string{"id": tc.name, "consoleUrl": tc.raw})
		r := httptest.NewRequest("POST", "/api/relay/deck", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handleDeckPost(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("POST deck handler %s: %d %s", tc.name, w.Code, w.Body.String())
		}
		var got struct {
			Deck deckView `json:"deck"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Deck.ConsoleURL != tc.want {
			t.Fatalf("POST deck handler %s got %q want %q", tc.name, got.Deck.ConsoleURL, tc.want)
		}
	}

	path := filepath.Join(t.TempDir(), "decks.json")
	b, _ := json.Marshal([]deckInfo{{ID: "persisted", ConsoleURL: "javascript:alert(1)"}})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := newDeckStore(path).listView(time.Now())
	if len(loaded) != 1 || loaded[0].ConsoleURL != "" {
		t.Fatalf("persisted invalid console URL was exposed: %+v", loaded)
	}
}
