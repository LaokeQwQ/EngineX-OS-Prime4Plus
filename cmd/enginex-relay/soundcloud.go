package main

// SoundCloud account login for the phone page. The app must have this service's
// callback registered as its redirect; SoundCloud shows a blank page otherwise. Pasting
// the address still works for an app registered with another redirect. The tokens only
// pass through here on their way to the deck.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const soundCloudLoopback = "http://127.0.0.1:8765/callback"

// Overridden in tests.
var (
	soundCloudAuthorizeURL = "https://secure.soundcloud.com/authorize"
	soundCloudTokenURL     = "https://secure.soundcloud.com/oauth/token"
	soundCloudAPIURL       = "https://api.soundcloud.com"
)

func soundCloudAuthorize(clientID, redirect, state, verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {clientID}, "redirect_uri": {redirect}, "response_type": {"code"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "state": {state},
	}
	return soundCloudAuthorizeURL + "?" + q.Encode()
}

// soundCloudLogin exchanges the code and finds out whose account it is.
func soundCloudLogin(ctx context.Context, clientID, secret, code, verifier, redirect string) (*soundCloudInfo, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "redirect_uri": {redirect}, "code_verifier": {verifier}, "code": {code}}
	var tok struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int64  `json:"expires_in"`
	}
	// The token endpoint takes the app's credentials as Basic auth; the form is the
	// documented alternative for this grant.
	status, err := soundCloudPost(ctx, form, clientID, secret, &tok)
	if err == nil && (status == http.StatusUnauthorized || status == http.StatusBadRequest) && tok.Access == "" {
		form.Set("client_id", clientID)
		form.Set("client_secret", secret)
		status, err = soundCloudPost(ctx, form, "", "", &tok)
	}
	if err != nil {
		return nil, newErr("err.scNet")
	}
	if status != http.StatusOK || tok.Access == "" {
		return nil, newErr("err.scReject", status)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", soundCloudAPIURL+"/me", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "OAuth "+tok.Access)
	req.Header.Set("Accept", "application/json; charset=utf-8")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, newErr("err.scProfile")
	}
	defer resp.Body.Close()
	var me struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&me); err != nil || resp.StatusCode != http.StatusOK || me.ID == 0 {
		return nil, newErr("err.scProfile")
	}
	if tok.Expires <= 0 {
		tok.Expires = 3600
	}
	return &soundCloudInfo{UserID: me.ID, Username: me.Username, UserToken: tok.Access, RefreshToken: tok.Refresh, Expiry: time.Now().Add(time.Duration(tok.Expires) * time.Second)}, nil
}

func soundCloudPost(ctx context.Context, form url.Values, id, secret string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", soundCloudTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if id != "" {
		req.SetBasicAuth(id, secret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

// soundCloudCode reads a pasted callback address. A state that is not this QR code's
// means the address belongs to another login, so it is refused.
func soundCloudCode(pasted, token string) (string, string, error) {
	code, redirect, err := parsePastedCode(pasted)
	if err != nil {
		return "", "", err
	}
	if u, perr := url.Parse(strings.TrimSpace(pasted)); perr == nil {
		if state := u.Query().Get("state"); state != "" && state != token {
			return "", "", newErr("err.scWrongSess")
		}
	}
	return code, redirect, nil
}

func (s *server) finishSoundCloud(ctx context.Context, sess session, token, code, redirect string) error {
	c := s.cfg.get()
	if c.SoundCloudClientID == "" || c.SoundCloudSecret == "" {
		return newErr("err.scNoApp")
	}
	if s.sessions.isDone(token) {
		return nil
	}
	info, err := soundCloudLogin(ctx, c.SoundCloudClientID, c.SoundCloudSecret, code, sess.Verifier, redirect)
	if err != nil {
		// A parallel callback spent the one-time code and finished the login (#12).
		if s.sessions.isDone(token) {
			return nil
		}
		return err
	}
	return doneOK(s.sessions.complete(token, "soundcloud", nil, func(x *session) { x.SoundCloud = info }))
}

func (s *server) soundCloudRedirect() string {
	if pub := s.publicURL(); pub != "" {
		return pub + "/oauth/soundcloud/callback"
	}
	return soundCloudLoopback
}

func (s *server) soundCloudPageData(lang string, sess session, token, message string) pageData {
	d := pageData{Lang: lang, Title: tr(lang, "sc.title"), Token: token, Done: sess.Status == "done", Error: message}
	if id := s.cfg.get().SoundCloudClientID; id != "" {
		d.AuthLoopback = soundCloudAuthorize(id, s.soundCloudRedirect(), token, sess.Verifier)
	}
	return d
}

// handleSoundCloudCallback serves an app whose redirect points at this service.
func (s *server) handleSoundCloudCallback(w http.ResponseWriter, r *http.Request) {
	lang := requestLang(r)
	q := r.URL.Query()
	token := q.Get("state")
	sess, ok := s.sessions.get(token)
	if !ok || sess.Provider != "soundcloud" {
		renderPage(w, r, 400, "errorPage", pageData{Lang: lang, Title: tr(lang, "err.expiredTitle"), Message: tr(lang, "err.expiredMsg")})
		return
	}
	if e := q.Get("error"); e != "" {
		renderPage(w, r, 400, "soundcloudPage", s.soundCloudPageData(lang, sess, token, tr(lang, "err.scDenied", e)))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.finishSoundCloud(ctx, sess, token, q.Get("code"), s.soundCloudRedirect()); err != nil {
		renderPage(w, r, 400, "soundcloudPage", s.soundCloudPageData(lang, sess, token, errText(lang, err)))
		return
	}
	renderPage(w, r, 200, "donePage", pageData{Lang: lang, Title: tr(lang, "done.title"), Provider: "soundcloud"})
}
