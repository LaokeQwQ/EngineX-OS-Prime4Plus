package webui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

func makeTestSoundCloudJWT(exp time.Time) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body, _ := json.Marshal(map[string]any{"sub": "42", "exp": exp.Unix()})
	pay := base64.RawURLEncoding.EncodeToString(body)
	return hdr + "." + pay + ".testsig484secret"
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.b.Reset()
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// #484: End-to-end gateway manifest tests with recorded SoundCloud api-v2 responses:
//   - Free track plays (HTTP 200 TIDAL manifest).
//   - Go+ DRM-encrypted HLS track fails cleanly with HTTP 403 + TIDAL userMessage (never 502 "Unknown Error")
//     and logs policy, encrypted_hls, and transcoding kinds with tokens/URLs masked.
//   - SNIP preview track fails cleanly with HTTP 403 + TIDAL userMessage and logs policy=SNIP + transcodings.
//   - Expired JWT oauth_token fails cleanly with HTTP 403 + TIDAL userMessage explaining expiry and logs
//     http_status=401 / jwt_expired=true with the JWT and URLs masked.
func TestSoundCloud484GatewayManifestAndDeckMessage(t *testing.T) {
	const (
		webClientID   = "abcdef0123456789abcdef0123456789"
		secretTA      = "secret-track-auth-token-484"
		secretCDNPath = "/cdn/signed-secret-484/audio"
	)
	validJWT := makeTestSoundCloudJWT(time.Now().Add(2 * time.Hour))
	expiredJWT := makeTestSoundCloudJWT(time.Now().Add(-2 * time.Hour))
	freeMP3 := testMP3(200)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<script src="`+srv.URL+`/assets/app.js"></script>`)
			return
		case "/assets/app.js":
			io.WriteString(w, `client_id:"`+webClientID+`"`)
			return
		case secretCDNPath + ".mp3":
			http.ServeContent(w, r, "free.mp3", time.Time{}, bytes.NewReader(freeMP3))
			return
		case secretCDNPath + "-enc.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-KEY:METHOD=AES-128,URI=\""+srv.URL+"/cdn/secret-key?k=topsecret\"\n#EXTINF:10,\nseg0.ts\n#EXT-X-ENDLIST\n")
			return
		}
		if r.URL.Query().Get("client_id") != webClientID {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":"invalid_client"}`)
			return
		}
		auth := r.Header.Get("Authorization")
		isExpired := auth == "OAuth "+expiredJWT
		isValid := auth == "OAuth "+validJWT

		switch r.URL.Path {
		case "/me":
			if isExpired {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"error":"invalid_token","error_description":"token expired"}`)
				return
			}
			if isValid {
				io.WriteString(w, `{"id":42,"username":"djtester","subscriptions":[{"product":{"id":"consumer-high-tier","name":"SoundCloud Go+"}}]}`)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "/me/playlists", "/users/42/playlists":
			io.WriteString(w, `{"collection":[{"id":55,"title":"Test Set","track_count":4}]}`)
		case "/me/playlist_likes", "/users/42/playlist_likes":
			io.WriteString(w, `{"collection":[]}`)
		case "/playlists/55":
			io.WriteString(w, `{"tracks":[
				{"id":1001,"title":"Free Mix","duration":180000,"policy":"ALLOW","access":"playable","user":{"username":"dj"}},
				{"id":1002,"title":"Go+ Encrypted Track","duration":210000,"policy":"ALLOW","access":"playable","user":{"username":"label"}},
				{"id":1003,"title":"Go+ SNIP Preview","duration":200000,"policy":"SNIP","access":"preview","user":{"username":"label"}},
				{"id":1004,"title":"Go+ Expired Track","duration":195000,"policy":"ALLOW","access":"playable","user":{"username":"label"}}
			]}`)
		case "/tracks/1001":
			io.WriteString(w, `{"id":1001,"policy":"ALLOW","access":"playable","track_authorization":"`+secretTA+`","media":{"transcodings":[
				{"url":"`+srv.URL+`/media/free-mp3","snipped":false,"quality":"sq","preset":"mp3_1_0","format":{"protocol":"progressive","mime_type":"audio/mpeg"}}
			]}}`)
		case "/media/free-mp3":
			io.WriteString(w, `{"url":"`+srv.URL+secretCDNPath+`.mp3?Policy=secretpolicy&Signature=secretsig"}`)
		case "/tracks/1002":
			io.WriteString(w, `{"id":1002,"policy":"ALLOW","access":"playable","track_authorization":"`+secretTA+`","media":{"transcodings":[
				{"url":"`+srv.URL+`/media/goplus-ctr","snipped":false,"quality":"hq","preset":"aac_256k","format":{"protocol":"ctr-encrypted-hls","mime_type":"audio/mp4; codecs=\"mp4a.40.2\""}},
				{"url":"`+srv.URL+`/media/goplus-hls","snipped":false,"quality":"sq","preset":"mp3_1_0","format":{"protocol":"hls","mime_type":"audio/mpeg"}},
				{"url":"`+srv.URL+`/media/goplus-snip","snipped":true,"quality":"sq","preset":"mp3_1_0","format":{"protocol":"progressive","mime_type":"audio/mpeg"}}
			]}}`)
		case "/media/goplus-hls":
			io.WriteString(w, `{"url":"`+srv.URL+secretCDNPath+`-enc.m3u8?Signature=secretsig"}`)
		case "/tracks/1003":
			io.WriteString(w, `{"id":1003,"policy":"SNIP","access":"preview","track_authorization":"`+secretTA+`","media":{"transcodings":[
				{"url":"`+srv.URL+`/media/snip","snipped":true,"quality":"sq","preset":"mp3_1_0","format":{"protocol":"progressive","mime_type":"audio/mpeg"}}
			]}}`)
		case "/tracks/1004":
			if isExpired {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"error":"invalid_token","error_description":"token expired"}`)
				return
			}
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":"forbidden"}`)
		default:
			t.Errorf("unexpected soundcloud request: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	stateDir := t.TempDir()
	jobs := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir(), AllowLossy: true, PreferMP3: func() bool { return true }}})
	defer jobs.Close()
	ui := New(Config{
		AccessToken:   "code",
		UIDir:         t.TempDir(),
		StateDir:      stateDir,
		SoundCloudURL: srv.URL,
		HTTP:          srv.Client(),
	}, jobs)
	defer ui.Close()
	gw := httptest.NewServer(ui)
	defer gw.Close()

	setToken := func(tok string) {
		t.Helper()
		if err := providers.SaveJSON(ui.soundCloudOwnerPath(), soundCloudOwner{UserID: 42, Username: "djtester", Token: tok}); err != nil {
			t.Fatal(err)
		}
	}
	setToken(validJWT)

	resp, err := http.Post(gw.URL+"/v1/enginex/ui?scope=soundcloud", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	var lists tidalList
	tidalGet(t, gw.URL, "/v1/users/1/playlists", 200, &lists)
	var targetUUID string
	for _, raw := range lists.Items {
		var pl tidalPlaylist
		_ = json.Unmarshal(raw, &pl)
		if pl.Title == "Test Set" {
			targetUUID = pl.UUID
		}
	}
	if targetUUID == "" {
		t.Fatalf("Test Set playlist not found in %+v", lists.Items)
	}
	var items struct {
		Items []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"items"`
	}
	tidalGet(t, gw.URL, "/v1/playlists/"+targetUUID+"/items", 200, &items)
	idsByTitle := map[string]int64{}
	for _, it := range items.Items {
		idsByTitle[it.Title] = it.ID
	}
	for _, title := range []string{"Free Mix", "Go+ Encrypted Track", "Go+ SNIP Preview", "Go+ Expired Track"} {
		if idsByTitle[title] == 0 {
			t.Fatalf("missing track %q in playlist items: %+v", title, items.Items)
		}
	}

	var logBuf syncBuffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	fetchManifest := func(title string) (int, []byte, string) {
		t.Helper()
		logBuf.Reset()
		r, err := http.Get(gw.URL + "/v1/tracks/" + strconv.FormatInt(idsByTitle[title], 10) + "/playbackinfopostpaywall")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		return r.StatusCode, b, logBuf.String()
	}

	assertNoLeaks := func(label, logs string) {
		t.Helper()
		for _, secret := range []string{validJWT, expiredJWT, "testsig484secret", webClientID, secretTA, secretCDNPath, "secretsig", "secretpolicy", "topsecret", srv.URL} {
			if strings.Contains(logs, secret) {
				t.Errorf("%s: manifest log leaked secret %q in:\n%s", label, secret, logs)
			}
		}
	}

	// 1. Free track succeeds with HTTP 200 manifest.
	code, body, logs := fetchManifest("Free Mix")
	if code != http.StatusOK {
		t.Fatalf("free track status = %d, want 200; body=%s\nlogs=%s", code, body, logs)
	}
	assertNoLeaks("free", logs)

	// 2. Go+ DRM-encrypted HLS track returns HTTP 403 + clear userMessage and logs diagnostics safely.
	code, body, logs = fetchManifest("Go+ Encrypted Track")
	if code != http.StatusForbidden {
		t.Fatalf("Go+ encrypted track status = %d, want 403; body=%s\nlogs=%s", code, body, logs)
	}
	var errResp map[string]any
	if err := json.Unmarshal(body, &errResp); err != nil {
		t.Fatalf("Go+ encrypted invalid JSON %q: %v", body, err)
	}
	userMsg, _ := errResp["userMessage"].(string)
	if errResp["subStatus"] != float64(5002) || userMsg == "" || strings.Contains(strings.ToLower(userMsg), "unknown error") {
		t.Fatalf("Go+ encrypted missing clear userMessage: %s", body)
	}
	if !strings.Contains(strings.ToLower(userMsg), "soundcloud") {
		t.Fatalf("Go+ encrypted userMessage should guide user to built-in SoundCloud: %q", userMsg)
	}
	for _, want := range []string{"step=manifest", "result=error", "policy=ALLOW", "encrypted_hls=true", "ctr-encrypted-hls/audio/mp4"} {
		if !strings.Contains(logs, want) {
			t.Errorf("Go+ encrypted log missing %q:\n%s", want, logs)
		}
	}
	assertNoLeaks("goplus-encrypted", logs)

	// 3. SNIP preview track returns HTTP 403 + clear userMessage and logs policy=SNIP + transcodings.
	code, body, logs = fetchManifest("Go+ SNIP Preview")
	if code != http.StatusForbidden {
		t.Fatalf("SNIP track status = %d, want 403; body=%s\nlogs=%s", code, body, logs)
	}
	errResp = nil
	_ = json.Unmarshal(body, &errResp)
	userMsg, _ = errResp["userMessage"].(string)
	if errResp["subStatus"] != float64(5002) || userMsg == "" || !strings.Contains(strings.ToLower(userMsg), "go+") {
		t.Fatalf("SNIP missing clear Go+ userMessage: %s", body)
	}
	for _, want := range []string{"step=manifest", "result=error", "policy=SNIP", "progressive/audio/mpeg"} {
		if !strings.Contains(logs, want) {
			t.Errorf("SNIP log missing %q:\n%s", want, logs)
		}
	}
	assertNoLeaks("snip", logs)

	// 4. Expired JWT oauth_token returns HTTP 403 + clear expired-token userMessage and logs http_status=401 + jwt_expired=true.
	setToken(expiredJWT)
	code, body, logs = fetchManifest("Go+ Expired Track")
	if code != http.StatusForbidden {
		t.Fatalf("expired token track status = %d, want 403; body=%s\nlogs=%s", code, body, logs)
	}
	errResp = nil
	_ = json.Unmarshal(body, &errResp)
	userMsg, _ = errResp["userMessage"].(string)
	if errResp["subStatus"] != float64(5002) || userMsg == "" || !strings.Contains(strings.ToLower(userMsg), "expired") {
		t.Fatalf("expired token missing clear expiry userMessage: %s", body)
	}
	for _, want := range []string{"step=manifest", "result=error", "http_status=401", "jwt_expired=true"} {
		if !strings.Contains(logs, want) {
			t.Errorf("expired token log missing %q:\n%s", want, logs)
		}
	}
	assertNoLeaks("expired-jwt", logs)
}

// #484: SoundCloud phone sign-in must validate a pasted JWT oauth_token even when a username
// is also entered (previously user != "" skipped /me completely), reject expired or unauthorized
// tokens, and accept a valid unexpired JWT.
func TestSoundCloud484SignInValidatesJWTWithUsername(t *testing.T) {
	const webClientID = "fedcba9876543210fedcba9876543210"
	validJWT := makeTestSoundCloudJWT(time.Now().Add(2 * time.Hour))
	expiredJWT := makeTestSoundCloudJWT(time.Now().Add(-2 * time.Hour))
	revokedJWT := makeTestSoundCloudJWT(time.Now().Add(2*time.Hour)) + "revoked"

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<script src="`+srv.URL+`/app.js"></script>`)
			return
		case "/app.js":
			io.WriteString(w, `client_id:"`+webClientID+`"`)
			return
		}
		if r.URL.Query().Get("client_id") != webClientID {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/resolve":
			// Public /resolve succeeds with client_id even when Authorization is stale/unverified,
			// which is how an invalid token slipped through when username was also submitted.
			io.WriteString(w, `{"kind":"user","id":42,"username":"djtester"}`)
		case "/me":
			if r.Header.Get("Authorization") != "OAuth "+validJWT {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"error":"invalid_token"}`)
				return
			}
			io.WriteString(w, `{"id":42,"username":"djtester"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. Expired JWT + username must be refused and not saved.
	ui, gw, target := standalone(t, Config{SoundCloudURL: srv.URL, HTTP: srv.Client()}, "soundcloud")
	pageURL := gw.URL + target.Path + "?" + target.RawQuery
	htmlPage := getPage(t, pageURL)
	if !strings.Contains(htmlPage, "eyJ") {
		t.Errorf("SoundCloud phone page should document JWT (eyJ...) oauth_token format:\n%s", htmlPage)
	}
	body := postPage(t, pageURL, url.Values{"user": {"djtester"}, "token": {expiredJWT}})
	if strings.Contains(body, "Connected") {
		t.Fatalf("expired JWT + username was wrongly accepted: %s", body)
	}
	if p := ui.ownerSoundCloud(); p.Token != "" {
		t.Fatalf("expired JWT was saved to owner state")
	}

	// 2. Unexpired-looking but server-rejected (401 on /me) JWT + username must also be refused.
	body = postPage(t, pageURL, url.Values{"user": {"djtester"}, "token": {revokedJWT}})
	if strings.Contains(body, "Connected") {
		t.Fatalf("revoked JWT + username was wrongly accepted (skipped /me): %s", body)
	}
	if p := ui.ownerSoundCloud(); p.Token != "" {
		t.Fatalf("revoked JWT was saved to owner state")
	}

	// 3. Valid unexpired JWT (even with accidental "OAuth " prefix) + username succeeds and saves normalized token.
	body = postPage(t, pageURL, url.Values{"user": {"djtester"}, "token": {"OAuth " + validJWT}})
	if !strings.Contains(body, "Connected") {
		t.Fatalf("valid JWT + username was refused: %s", body)
	}
	if p := ui.ownerSoundCloud(); p.UserID != 42 || p.Token != validJWT {
		t.Fatalf("saved owner mismatch: uid=%d tokenMatched=%v", p.UserID, p.Token == validJWT)
	}
}
