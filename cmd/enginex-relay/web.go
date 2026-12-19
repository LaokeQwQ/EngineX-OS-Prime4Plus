package main

import (
	"context"
	"encoding/json"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

func wantsJSON(r *http.Request) bool {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return ct == "application/json" || strings.Contains(r.Header.Get("Accept"), "application/json")
}

func validHelperURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

// formValues reads an urlencoded/multipart form or a JSON object body.
func formValues(w http.ResponseWriter, r *http.Request) url.Values {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct == "application/json" {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		v := url.Values{}
		for k, x := range m {
			switch t := x.(type) {
			case string:
				v.Set(k, t)
			case float64:
				v.Set(k, strconv.FormatFloat(t, 'f', -1, 64))
			}
		}
		return v
	}
	if ct == "multipart/form-data" {
		_ = r.ParseMultipartForm(256 << 10)
	} else {
		_ = r.ParseForm()
	}
	return r.PostForm
}

func firstOf(v url.Values, keys ...string) string {
	for _, k := range keys {
		if s := strings.TrimSpace(v.Get(k)); s != "" {
			return s
		}
	}
	return ""
}

// ---- phone pages (token-protected, no password, no Origin checks) ----

func (s *server) handleMobileGet(w http.ResponseWriter, r *http.Request) {
	lang := requestLang(r)
	provider := r.PathValue("provider")
	token := r.URL.Query().Get("t")
	cfg := s.cfg.get()
	if !s.allowNewSession(r, token) {
		renderPage(w, r, 429, "errorPage", pageData{Lang: lang, Title: tr(lang, "err.rateTitle"), Message: tr(lang, "err.rateMsg")})
		return
	}
	sess, ok := s.sessions.open(token, provider, cfg.SpotifyClientID)
	if !ok {
		renderPage(w, r, 400, "errorPage", pageData{Lang: lang, Title: tr(lang, "err.invalidQRTitle"), Message: tr(lang, "err.invalidQRMsg")})
		return
	}
	if provider == "spotify" {
		if id := r.URL.Query().Get("client_id"); validClientID(id) && id != sess.SpotifyClientID && sess.Status != "done" {
			s.sessions.update(token, func(x *session) { x.SpotifyClientID = id })
			sess.SpotifyClientID = id
		}
		if !validClientID(sess.SpotifyClientID) { // no built-in app: the deck sends its owner's
			renderPage(w, r, 400, "errorPage", pageData{Lang: lang, Title: "Spotify Client ID", Message: tr(lang, "err.spotifyCIDMsg")})
			return
		}
		// Go straight to the service's own login when its redirect is known to work.
		// Without that, this page explains the pasting fallback. So does ?manual=1.
		if straightToLogin(r, sess) && s.spotify.useHTTPS(r.Context(), sess.SpotifyClientID) {
			http.Redirect(w, r, s.spotify.authorizeURL(sess.SpotifyClientID, s.spotifyHTTPSRedirect(), token, sess.Verifier), http.StatusFound)
			return
		}
		s.renderSpotify(w, r, sess, "")
		return
	}
	if provider == "soundcloud" {
		d := s.soundCloudPageData(lang, sess, token, "")
		if straightToLogin(r, sess) && d.AuthLoopback != "" {
			http.Redirect(w, r, d.AuthLoopback, http.StatusFound)
			return
		}
		renderPage(w, r, 200, "soundcloudPage", d)
		return
	}
	if provider == "beatport" {
		renderPage(w, r, 200, "beatportPage", pageData{Lang: lang, Title: tr(lang, "bp.title"), Token: token, Done: sess.Status == "done"})
		return
	}
	if sess.Status == "done" {
		s.browser.closeToken(token)
		renderPage(w, r, 200, "donePage", pageData{Lang: lang, Title: tr(lang, "done.title"), Provider: "deezer"})
		return
	}
	renderPage(w, r, 200, "deezerPage", pageData{Lang: lang, Title: tr(lang, "dz.title"), Token: token, Done: sess.Status == "done", UserID: cfg.DeezerUserID})
}

func straightToLogin(r *http.Request, sess session) bool {
	return r.URL.Query().Get("manual") != "1" && sess.Status != "done"
}

func (s *server) handleMobilePost(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	token := r.URL.Query().Get("t")
	v := formValues(w, r)
	if token == "" {
		token = v.Get("t")
	}
	if !s.allowNewSession(r, token) {
		s.mobileResult(w, r, provider, token, 429, newErr("err.tooFast"))
		return
	}
	sess, ok := s.sessions.open(token, provider, s.cfg.get().SpotifyClientID)
	if !ok {
		s.mobileResult(w, r, provider, token, 400, newErr("err.qrExpired"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if provider == "soundcloud" && firstOf(v, "callback") != "" {
		code, redirect, err := soundCloudCode(firstOf(v, "callback"), token)
		if err == nil {
			err = s.finishSoundCloud(ctx, sess, token, code, redirect)
		}
		s.mobileResult(w, r, provider, token, 200, err)
		return
	}
	if provider == "soundcloud" {
		info := &soundCloudInfo{User: strings.TrimSpace(firstOf(v, "user", "url")), ClientID: strings.TrimSpace(firstOf(v, "clientId")), Secret: strings.TrimSpace(firstOf(v, "clientSecret")), Token: strings.TrimSpace(firstOf(v, "token"))}
		var err error
		// The deck pulls the app's credentials from this service by itself, so only
		// what the phone entered travels with the session.
		c := s.cfg.get()
		hasApp := c.SoundCloudClientID != "" && c.SoundCloudSecret != ""
		partialApp := (info.ClientID != "") != (info.Secret != "")
		hasSubmittedApp := info.ClientID != "" && info.Secret != ""
		if partialApp {
			err = newErr("err.scPair")
		} else if info.User == "" && info.Token == "" && !hasSubmittedApp && !(sess.Trusted && hasApp) {
			err = newErr("err.scMissing")
		}
		if err == nil {
			err = s.sessions.replace(token, "soundcloud", func(trusted bool) error {
				if !trusted {
					return nil
				}
				return s.cfg.update(func(c *config) {
					if info.ClientID != "" {
						c.SoundCloudClientID = info.ClientID
					}
					if info.Secret != "" {
						c.SoundCloudSecret = info.Secret
					}
					if info.Token != "" {
						c.SoundCloudToken = info.Token
					}
				})
			}, func(x *session) { x.SoundCloud = info })
		}
		s.mobileResult(w, r, provider, token, 200, err)
		return
	}
	if provider == "beatport" {
		tok, err := s.connectBeatport(ctx, strings.TrimSpace(firstOf(v, "user")), firstOf(v, "password"), strings.TrimSpace(firstOf(v, "token")))
		if err == nil {
			err = s.sessions.replace(token, "beatport", nil, func(x *session) { x.Beatport = &tok })
		}
		s.mobileResult(w, r, provider, token, 200, err)
		return
	}
	if provider == "deezer" {
		info, arlName, err := s.connectDeezer(ctx, firstOf(v, "user", "link", "url", "userId", "id"), firstOf(v, "arl"))
		if err == nil {
			// The 30 s lookup ran without the lock; the session is re-checked here.
			err = s.sessions.replace(token, "deezer", func(trusted bool) error {
				if !trusted {
					return nil
				}
				return s.cfg.update(func(c *config) {
					c.DeezerUserID = info.UserID
					if info.ARL != "" {
						c.DeezerARL, c.DeezerARLUserName, c.DeezerARLChecked = info.ARL, arlName, time.Now().UTC()
					}
				})
			}, func(x *session) { x.Deezer = info })
		}
		if err == nil {
			s.browser.closeToken(token)
		}
		s.mobileResult(w, r, provider, token, 200, err)
		return
	}
	code, redirect, err := parsePastedCode(firstOf(v, "code", "url", "callback"))
	if err == nil {
		err = s.finishSpotify(ctx, sess, code, redirect)
	}
	if err != nil && !wantsJSON(r) {
		s.renderSpotify(w, r, sess, errText(requestLang(r), err))
		return
	}
	s.mobileResult(w, r, provider, token, 200, err)
}

// connectBeatport logs in (or takes a pasted token) and checks the login reads the
// account. Only the token travels on to the deck.
func (s *server) connectBeatport(ctx context.Context, user, password, token string) (providers.BeatportToken, error) {
	b := &providers.Beatport{BaseURL: s.beatportURL}
	var err error
	if token != "" {
		var t providers.BeatportToken
		if t, err = providers.ParseBeatportToken(token); err == nil {
			err = b.SetToken(t)
		}
	} else if user == "" || password == "" {
		return providers.BeatportToken{}, newErr("err.bpMissing")
	} else {
		err = b.Login(ctx, user, password)
	}
	if err == nil {
		_, err = b.Playlists(ctx)
	}
	if err != nil {
		log.Printf("beatport: login failed: %v", err)
		return providers.BeatportToken{}, newErr("err.bpFailed")
	}
	return b.Token(), nil
}

// connectDeezer resolves the pasted link/ID and/or validates the ARL. The caller
// mirrors the result into the server config only for sessions the deck opened
// with the password; anyone can mint a token, so untrusted sessions only carry
// the result back to their deck.
func (s *server) connectDeezer(ctx context.Context, user, arl string) (*deezerInfo, string, error) {
	if user == "" && arl == "" {
		return nil, "", newErr("err.dzMissing")
	}
	info := &deezerInfo{}
	var arlUser, arlName string
	if arl != "" {
		ses, err := s.deezer.login(ctx, arl)
		if err != nil {
			return nil, "", newErr("err.dzARLWrap", err)
		}
		info.ARL, arlUser, arlName = arl, ses.UserID, ses.UserName
	}
	if user != "" {
		id, err := s.deezer.resolveUser(ctx, user)
		if err != nil {
			return nil, "", err
		}
		info.UserID = id
	} else {
		info.UserID = arlUser
	}
	// When an ARL cookie is validated via deezer.getUserData, private accounts
	// need no public playlists and must not hit api.deezer.com quota limits.
	if info.ARL == "" {
		if err := s.deezer.userPlaylistsOK(ctx, info.UserID); err != nil {
			return nil, "", newErr("err.dzPlaylists", info.UserID, err)
		}
	}
	log.Printf("deezer: connected user %s (arl: %v)", info.UserID, info.ARL != "")
	return info, arlName, nil
}

func (s *server) mobileResult(w http.ResponseWriter, r *http.Request, provider, token string, code int, err error) {
	lang := requestLang(r)
	if err != nil && code == 200 {
		code = 400
	}
	if wantsJSON(r) {
		if err != nil {
			writeJSON(w, code, map[string]any{"ok": false, "error": errText(lang, err)})
			return
		}
		sess, _ := s.sessions.get(token)
		writeJSON(w, 200, map[string]any{"ok": true, "status": sess.Status, "deezer": sess.Deezer, "spotify": sess.SpotifyToken != nil})
		return
	}
	if err != nil && provider == "beatport" {
		renderPage(w, r, code, "beatportPage", pageData{Lang: lang, Title: tr(lang, "bp.title"), Token: token, Error: errText(lang, err)})
		return
	}
	if err != nil && provider == "soundcloud" {
		sess, _ := s.sessions.get(token)
		renderPage(w, r, code, "soundcloudPage", s.soundCloudPageData(lang, sess, token, errText(lang, err)))
		return
	}
	if err != nil {
		renderPage(w, r, code, "deezerPage", pageData{Lang: lang, Title: tr(lang, "dz.title"), Token: token, Error: errText(lang, err), UserID: s.cfg.get().DeezerUserID})
		return
	}
	renderPage(w, r, 200, "donePage", pageData{Lang: lang, Title: tr(lang, "done.title"), Provider: provider})
}

func (s *server) renderSpotify(w http.ResponseWriter, r *http.Request, sess session, errMsg string) {
	lang := requestLang(r)
	auto := s.spotify.useHTTPS(r.Context(), sess.SpotifyClientID)
	httpsRedir := s.spotifyHTTPSRedirect()
	d := pageData{
		Lang:          lang,
		Title:         tr(lang, "sp.title"),
		Token:         sess.Token,
		Done:          sess.Status == "done",
		Error:         errMsg,
		ClientID:      sess.SpotifyClientID,
		Auto:          auto,
		HTTPSRedirect: httpsRedir,
		AuthHTTPS:     s.spotify.authorizeURL(sess.SpotifyClientID, httpsRedir, sess.Token, sess.Verifier),
		AuthLoopback:  s.spotify.authorizeURL(sess.SpotifyClientID, spotifyLoopbackURI, sess.Token, sess.Verifier),
	}
	code := 200
	if errMsg != "" {
		code = 400
	}
	renderPage(w, r, code, "spotifyPage", d)
}

func (s *server) finishSpotify(ctx context.Context, sess session, code, redirect string) error {
	if sess.Verifier == "" {
		return newErr("err.spNoPKCE")
	}
	if s.sessions.isDone(sess.Token) {
		return nil
	}
	tok, err := s.spotify.exchange(ctx, sess.SpotifyClientID, code, sess.Verifier, redirect)
	if err != nil {
		// A parallel callback spent the one-time code and finished the login.
		if s.sessions.isDone(sess.Token) {
			return nil
		}
		log.Printf("spotify: exchange failed: %v", err)
		return newErr("err.spToken", err)
	}
	if redirect == s.spotifyHTTPSRedirect() {
		s.spotify.learnHTTPS(sess.SpotifyClientID)
	}
	return doneOK(s.sessions.complete(sess.Token, "spotify", nil, func(x *session) { x.SpotifyToken = tok }))
}

func (s *server) handleSpotifyCallback(w http.ResponseWriter, r *http.Request) {
	lang := requestLang(r)
	q := r.URL.Query()
	token := q.Get("state")
	sess, ok := s.sessions.get(token)
	if !ok {
		renderPage(w, r, 400, "errorPage", pageData{Lang: lang, Title: tr(lang, "err.expiredTitle"), Message: tr(lang, "err.invalidQRMsg")})
		return
	}
	if e := q.Get("error"); e != "" {
		s.renderSpotify(w, r, sess, tr(lang, "err.spDenied", e))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.finishSpotify(ctx, sess, q.Get("code"), s.spotifyHTTPSRedirect()); err != nil {
		s.renderSpotify(w, r, sess, errText(lang, err))
		return
	}
	renderPage(w, r, 200, "donePage", pageData{Lang: lang, Title: tr(lang, "done.title"), Provider: "spotify"})
}

// ---- password-protected API ----

func (s *server) configView() map[string]any {
	return s.configViewWithContext(context.Background())
}

func isAutoHelperIPv4(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	// Advertise plain-HTTP helper URLs only on RFC 1918 private LANs or
	// RFC 6598 CGNAT / Tailscale (100.64.0.0/10), never on a public route.
	return ip4.IsPrivate() || (ip4[0] == 100 && ip4[1]&0xc0 == 64)
}

func localLANIPv4() string {
	// Prefer a UDP socket dial so RestrictAddressFamilies=AF_INET (without AF_NETLINK) works.
	for _, target := range []string{"192.168.1.1:80", "10.0.0.1:80", "172.16.0.1:80", "100.100.100.100:80", "1.1.1.1:80"} {
		if c, err := net.Dial("udp4", target); err == nil {
			ip := c.LocalAddr().(*net.UDPAddr).IP.To4()
			_ = c.Close()
			if isAutoHelperIPv4(ip) {
				return ip.String()
			}
		}
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		if isAutoHelperIPv4(ipnet.IP) {
			return ipnet.IP.To4().String()
		}
	}
	return ""
}

func readLocalHelperToken() string {
	if t := strings.TrimSpace(os.Getenv("ENGINEX_AMD_TOKEN")); t != "" {
		return t
	}
	b, err := os.ReadFile("/etc/enginex-amd.env")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ENGINEX_AMD_TOKEN=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "ENGINEX_AMD_TOKEN="))
		}
	}
	return ""
}

var testAppleMusicHelperProbeURL = "http://127.0.0.1:12341/healthz"

func localAppleMusicHelper(ctx context.Context) (helperURL, loginURL, token string) {
	if testAppleMusicHelperProbeURL == "" {
		return "", "", ""
	}
	pctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, testAppleMusicHelperProbeURL, nil)
	if err != nil {
		return "", "", ""
	}
	hc := &http.Client{
		Timeout:   250 * time.Millisecond,
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", ""
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", ""
	}
	host := localLANIPv4()
	if host == "" {
		return "", "", ""
	}
	return "http://" + host + ":12341", "http://" + host + ":12342", readLocalHelperToken()
}

func effectiveAppleMusicHelper(ctx context.Context, c config) (amURL, amLoginURL, amToken string, autoURL, autoLogin bool) {
	amURL, amLoginURL, amToken = c.AppleMusicHelperURL, c.AppleMusicHelperLoginURL, c.AppleMusicHelperToken
	if amURL == "" || amToken == "" {
		detURL, detLoginURL, detTok := localAppleMusicHelper(ctx)
		if amURL == "" {
			amURL = detURL
			autoURL = detURL != ""
			if amLoginURL == "" {
				amLoginURL = detLoginURL
				autoLogin = detLoginURL != ""
			}
			if amToken == "" {
				amToken = detTok
			}
		} else if detURL != "" && strings.TrimRight(amURL, "/") == strings.TrimRight(detURL, "/") {
			if amLoginURL == "" {
				amLoginURL = detLoginURL
				autoLogin = detLoginURL != ""
			}
			if amToken == "" {
				amToken = detTok
			}
		}
	}
	return amURL, amLoginURL, amToken, autoURL, autoLogin
}

func (s *server) configViewWithContext(ctx context.Context) map[string]any {
	c := s.cfg.get()
	decks := s.decks.listView(time.Now())
	stems := s.stemsStatus(ctx)
	amURL, amLoginURL, amToken, amAuto, amLoginAuto := effectiveAppleMusicHelper(ctx, c)
	v := map[string]any{
		"backendUrl":        s.publicURL(),
		"tunnelUrl":         s.quickTunnelURL(),
		"deezerUserId":      c.DeezerUserID,
		"deezerArlSet":      c.DeezerARL != "",
		"spotifyClientId":   c.SpotifyClientID,
		"passwordIsDefault": c.PasswordIsDefault,
		"spotifyRedirect":   s.spotifyHTTPSRedirect(),

		"soundcloudClientIdSet":     c.SoundCloudClientID != "",
		"soundcloudSecretSet":       c.SoundCloudSecret != "",
		"soundcloudTokenSet":        c.SoundCloudToken != "",
		"getSongBpmKeySet":          c.GetSongBPMKey != "",
		"appleMusicHelperUrl":       amURL,
		"appleMusicHelperLoginUrl":  amLoginURL,
		"appleMusicHelperTokenSet":  amToken != "",
		"appleMusicHelperAuto":      amAuto,
		"appleMusicHelperLoginAuto": amLoginAuto,
		"decks":                     decks,
		"stems":                     stems,
	}
	if c.DeezerARL != "" {
		v["deezerArlMasked"] = maskSecret(c.DeezerARL)
		v["deezerArlUser"] = c.DeezerARLUserName
		v["deezerArlChecked"] = c.DeezerARLChecked
	}
	if !c.PasswordChangedAt.IsZero() {
		v["passwordChangedAt"] = c.PasswordChangedAt
	}
	return v
}

func (s *server) handleConfigGet(w http.ResponseWriter, r *http.Request) {
	if s.decks != nil {
		s.decks.observeRequest(r)
	}
	view := s.configViewWithContext(r.Context())
	if r.URL.Query().Get("secrets") == "1" {
		c := s.cfg.get()
		if c.PasswordIsDefault {
			writeJSON(w, 403, map[string]any{"ok": false, "error": "change the default console password before reading secrets", "config": view, "decks": view["decks"], "stems": view["stems"]})
			return
		}
		view["deezerArl"] = c.DeezerARL
		view["soundcloudClientId"] = c.SoundCloudClientID
		view["soundcloudClientSecret"] = c.SoundCloudSecret
		view["soundcloudToken"] = c.SoundCloudToken
		view["getSongBpmKey"] = c.GetSongBPMKey
		_, _, amTok, _, _ := effectiveAppleMusicHelper(r.Context(), c)
		view["appleMusicHelperToken"] = amTok
	}
	writeJSON(w, 200, map[string]any{"ok": true, "config": view, "decks": view["decks"], "stems": view["stems"]})
}

func (s *server) handleConfigPost(w http.ResponseWriter, r *http.Request) {
	v := formValues(w, r)
	lang := requestLang(r)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var msgs []string
	fail := func(code int, msg string) {
		writeJSON(w, code, map[string]any{"ok": false, "error": msg, "config": s.configView()})
	}
	if v.Get("clearArl") == "1" || v.Get("clearArl") == "true" {
		if err := s.cfg.update(func(c *config) { c.DeezerARL, c.DeezerARLUserName = "", "" }); err != nil {
			fail(500, errText(lang, err))
			return
		}
		msgs = append(msgs, tr(lang, "api.arlCleared"))
	}
	if arl := strings.TrimSpace(v.Get("deezerArl")); arl != "" {
		ses, err := s.deezer.login(ctx, arl)
		if err != nil {
			fail(400, errText(lang, err))
			return
		}
		if err := s.cfg.update(func(c *config) {
			c.DeezerARL, c.DeezerARLUserName, c.DeezerARLChecked, c.DeezerUserID = arl, ses.UserName, time.Now().UTC(), ses.UserID
		}); err != nil {
			fail(500, errText(lang, err))
			return
		}
		msgs = append(msgs, tr(lang, "api.arlValid", ses.UserID))
	}
	if u := strings.TrimSpace(v.Get("deezerUserId")); u != "" && u != s.cfg.get().DeezerUserID {
		id, err := s.deezer.resolveUser(ctx, u)
		if err != nil {
			fail(400, errText(lang, err))
			return
		}
		if err := s.cfg.update(func(c *config) { c.DeezerUserID = id }); err != nil {
			fail(500, errText(lang, err))
			return
		}
		msgs = append(msgs, tr(lang, "api.uidSet", id))
	}
	if id := strings.TrimSpace(v.Get("spotifyClientId")); id != "" {
		if !validClientID(id) {
			fail(400, tr(lang, "api.cidBad"))
			return
		}
		if err := s.cfg.update(func(c *config) { c.SpotifyClientID = strings.ToLower(id) }); err != nil {
			fail(500, errText(lang, err))
			return
		}
		msgs = append(msgs, tr(lang, "api.cidSaved"))
	}
	if v.Get("clearBpm") == "1" {
		if err := s.cfg.update(func(c *config) {
			c.SoundCloudClientID, c.SoundCloudSecret, c.SoundCloudToken, c.GetSongBPMKey = "", "", "", ""
		}); err != nil {
			fail(500, errText(lang, err))
			return
		}
		msgs = append(msgs, tr(lang, "api.bpmCleared"))
	}
	cid, secret, token, key := strings.TrimSpace(v.Get("soundcloudClientId")), strings.TrimSpace(v.Get("soundcloudClientSecret")), strings.TrimSpace(v.Get("soundcloudToken")), strings.TrimSpace(v.Get("getSongBpmKey"))
	if cid+secret+token+key != "" {
		if err := s.cfg.update(func(c *config) {
			if cid != "" {
				c.SoundCloudClientID = cid
			}
			if secret != "" {
				c.SoundCloudSecret = secret
			}
			if token != "" {
				c.SoundCloudToken = token
			}
			if key != "" {
				c.GetSongBPMKey = key
			}
		}); err != nil {
			fail(500, errText(lang, err))
			return
		}
		msgs = append(msgs, tr(lang, "api.bpmSaved"))
	}
	if v.Get("clearAppleMusicHelper") == "1" || v.Get("clearAppleMusicHelper") == "true" {
		if err := s.cfg.update(func(c *config) {
			c.AppleMusicHelperURL, c.AppleMusicHelperLoginURL, c.AppleMusicHelperToken = "", "", ""
		}); err != nil {
			fail(500, errText(lang, err))
			return
		}
		msgs = append(msgs, tr(lang, "api.amCleared"))
	}
	if v.Has("appleMusicHelperUrl") || v.Has("appleMusicHelperLoginUrl") || strings.TrimSpace(v.Get("appleMusicHelperToken")) != "" {
		amURL := strings.TrimSpace(v.Get("appleMusicHelperUrl"))
		amLoginURL := strings.TrimSpace(v.Get("appleMusicHelperLoginUrl"))
		amTok := strings.TrimSpace(v.Get("appleMusicHelperToken"))
		if (v.Has("appleMusicHelperUrl") && !validHelperURL(amURL)) || (v.Has("appleMusicHelperLoginUrl") && !validHelperURL(amLoginURL)) {
			fail(400, tr(lang, "api.amBadURL"))
			return
		}
		if err := s.cfg.update(func(c *config) {
			urlChanged := v.Has("appleMusicHelperUrl") && strings.TrimRight(amURL, "/") != strings.TrimRight(c.AppleMusicHelperURL, "/")
			if v.Has("appleMusicHelperUrl") {
				c.AppleMusicHelperURL = amURL
			}
			if v.Has("appleMusicHelperLoginUrl") {
				c.AppleMusicHelperLoginURL = amLoginURL
			} else if urlChanged {
				c.AppleMusicHelperLoginURL = ""
			}
			if amTok != "" {
				c.AppleMusicHelperToken = amTok
			} else if urlChanged {
				c.AppleMusicHelperToken = ""
			}
		}); err != nil {
			fail(500, errText(lang, err))
			return
		}
		msgs = append(msgs, tr(lang, "api.amSaved"))
	}
	if np := v.Get("newPassword"); np != "" {
		cur := v.Get("currentPassword")
		if !s.cfg.checkPassword(cur) {
			fail(403, tr(lang, "api.pwWrong"))
			return
		}
		if err := s.cfg.setPassword(np); err != nil {
			fail(400, errText(lang, err))
			return
		}
		s.cfg.issueCookie(w, r) // old cookies are now invalid; keep this browser in
		msgs = append(msgs, tr(lang, "api.pwChanged"))
		log.Printf("config: password changed from %s", clientIP(r))
	}
	view := s.configViewWithContext(r.Context())
	writeJSON(w, 200, map[string]any{"ok": true, "messages": msgs, "config": view, "decks": view["decks"], "stems": view["stems"]})
}

// ---- web console ----

func (s *server) handlePanel(w http.ResponseWriter, r *http.Request) {
	lang := requestLang(r)
	// Cookie only: password guessing goes through /login and its limiter.
	c, err := r.Cookie(authCookie)
	if err != nil || !s.cfg.validCookie(c.Value) {
		renderPage(w, r, 200, "loginPage", pageData{Lang: lang, Title: tr(lang, "login.title")})
		return
	}
	renderPage(w, r, 200, "panelPage", pageData{
		Lang:      lang,
		Title:     tr(lang, "panel.title"),
		Backend:   s.publicURL(),
		TunnelURL: s.quickTunnelURL(),
		Decks:     s.decks.listView(time.Now()),
		Stems:     s.stemsStatus(r.Context()),
	})
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	lang := requestLang(r)
	ip := clientIP(r)
	if s.fails.blocked(ip) {
		renderPage(w, r, 429, "loginPage", pageData{Lang: lang, Title: tr(lang, "login.title"), Error: tr(lang, "err.loginRate")})
		return
	}
	v := formValues(w, r)
	pw := v.Get("password")
	if !s.cfg.checkPassword(pw) && !s.decks.checkAccessCode(pw) {
		s.fails.fail(ip)
		renderPage(w, r, 401, "loginPage", pageData{Lang: lang, Title: tr(lang, "login.title"), Error: tr(lang, "err.loginBadPW")})
		return
	}
	s.cfg.issueCookie(w, r)
	http.Redirect(w, r, "./", http.StatusSeeOther)
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	clearCookie(w, r)
	http.Redirect(w, r, "./", http.StatusSeeOther)
}
