package providers

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"crypto/sha256"
	"encoding/base64"
)

const (
	GoogleDrive = "googledrive"
	OneDrive    = "onedrive"
	graphAPI    = "https://graph.microsoft.com/v1.0/me/drive"
	googleAPI   = "https://www.googleapis.com/drive/v3/files"
)

var ErrCloudSignIn = errors.New("cloud: sign in required")
var ErrCloudGrant = errors.New("cloud: authorization expired or denied")

// The namespace is random per login, stable through refresh and owner restart.
type cloudToken struct {
	OAuth     cloudOAuthToken
	ClientID  string // public registration, never its secret
	Namespace string
	DriveID   string
	DriveType string
}
type cloudOAuthToken struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	TokenType    string    `json:"token_type"`
	Expiry       time.Time `json:"expiry"`
}
type cloudConfig struct{ ClientID, ClientSecret, RedirectURL, TokenURL string }
type CloudLogin struct {
	URL      string    `json:"url"`
	UserCode string    `json:"userCode,omitempty"`
	Expires  time.Time `json:"expires"`
}
type cloudFlow struct {
	CloudLogin
	state, verifier, device string
	next                    time.Time
	interval                time.Duration
}

const msBase = "https://login.microsoftonline.com/common/oauth2/v2.0/"

type Cloud struct {
	kind, path string
	http       *http.Client
	auth       *cloudConfig
	serial     sync.Mutex // credential mutation only, never taken under Server.mu
	mu         sync.RWMutex
	token      cloudToken
	handoff    cloudFlow
	done       bool
	retired    bool
	now        func() time.Time
}

var cloudTransport = &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 15 * time.Second, IdleConnTimeout: 60 * time.Second, MaxIdleConns: 16, MaxIdleConnsPerHost: 4, ForceAttemptHTTP2: true}

// CloudConfigured validates trusted deployment configuration (runtime env vars
// or persisted 0600 cloud-config.json), never untrusted callback request headers.
func CloudConfigured(kind string) bool { _, e := cloudRegistration(kind); return e == nil }
func cloudRegistration(kind string) (*cloudConfig, error) {
	return cloudRegistrationWith(kind, loadDefaultCloudAppConfig())
}
func NewCloud(kind, path string, rt http.RoundTripper) (*Cloud, error) {
	return NewCloudWithConfig(kind, path, loadDefaultCloudAppConfig(), rt)
}
func NewCloudWithConfig(kind, path string, persisted CloudAppConfig, rt http.RoundTripper) (*Cloud, error) {
	cfg, e := cloudRegistrationWith(kind, persisted)
	if e != nil {
		return nil, e
	}

	if rt == nil {
		rt = cloudTransport
	}
	c := &Cloud{kind: kind, path: path, auth: cfg, now: time.Now, http: &http.Client{Transport: rt, Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if path != "" {
		f, e := os.Open(path)
		if e == nil {
			defer f.Close()
			b, e := readCloud(f, 64<<10)
			if e != nil {
				return nil, e
			}
			var t cloudToken
			if json.Unmarshal(b, &t) == nil && t.ClientID == cfg.ClientID && validToken(t.OAuth, c.now()) && validNamespace(t.Namespace) && driveOK(kind, t.DriveID, t.DriveType) {
				c.token = t
			}
		} else if !os.IsNotExist(e) {
			return nil, e
		}
	}
	return c, nil
}
func validNamespace(s string) bool {
	if len(s) < 16 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
func validToken(t cloudOAuthToken, now time.Time) bool {
	return t.AccessToken != "" && len(t.AccessToken) <= 32<<10 && len(t.RefreshToken) <= 32<<10 && !strings.ContainsAny(t.AccessToken+t.RefreshToken, "\r\n\x00") && strings.EqualFold(t.TokenType, "Bearer") && (!t.Expiry.IsZero() && t.Expiry.After(now) || t.RefreshToken != "")
}
func driveOK(kind, id, typ string) bool {
	if id == "" {
		return typ == ""
	}
	if kind != OneDrive || len(id) > 256 || !(typ == "personal" || typ == "business" || typ == "documentLibrary") {
		return false
	}
	for _, v := range id {
		if !(v >= 'A' && v <= 'Z' || v >= 'a' && v <= 'z' || v >= '0' && v <= '9' || strings.ContainsRune("!_-", v)) {
			return false
		}
	}
	return true
}
func (c *Cloud) CacheNamespace() string { return c.current().Namespace }
func (c *Cloud) current() cloudToken    { c.mu.RLock(); defer c.mu.RUnlock(); return c.token }
func (c *Cloud) Ready() bool {
	t := c.current()
	return validNamespace(t.Namespace) && validToken(t.OAuth, c.now())
}
func (c *Cloud) Owns(id string) bool {
	t := c.current()
	return validToken(t.OAuth, c.now()) && t.Namespace != "" && strings.HasPrefix(id, t.Namespace+":")
}
func (c *Cloud) Logout() error {
	c.serial.Lock()
	defer c.serial.Unlock()
	c.retired = true
	c.handoff = cloudFlow{}
	c.mu.Lock()
	c.token = cloudToken{}
	c.mu.Unlock()
	if c.path != "" {
		if e := os.Remove(c.path); e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	return nil
}
func readCloud(r io.Reader, limit int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("cloud: response too large")
	}
	return b, e
}
func exactCloudURL(raw string, hosts ...string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e == nil && u.Scheme == "https" && u.User == nil && u.Fragment == "" {
		for _, h := range hosts {
			if strings.EqualFold(u.Host, h) {
				return u, nil
			}
		}
	}
	return nil, errors.New("cloud: unexpected origin")
}
func (c *Cloud) request(ctx context.Context, method, raw string, form url.Values, bearer string) (*http.Response, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, e := http.NewRequestWithContext(ctx, method, raw, body)
	if e != nil {
		return nil, errors.New("cloud: invalid request")
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, e := c.http.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("cloud: transport failed")
	}
	return resp, nil
}

type cloudGrantReply struct {
	Access       string `json:"access_token"`
	Refresh      string `json:"refresh_token"`
	Type         string `json:"token_type"`
	Scope        string `json:"scope"`
	Seconds      int    `json:"expires_in"`
	Interval     int    `json:"interval"`
	Device       string `json:"device_code"`
	User         string `json:"user_code"`
	Verification string `json:"verification_uri"`
	Error        string `json:"error"`
}

func (c *Cloud) grant(ctx context.Context, endpoint string, form url.Values) (cloudGrantReply, int, time.Duration, error) {
	var reply cloudGrantReply
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	form.Set("client_id", c.auth.ClientID)
	if c.kind == GoogleDrive {
		form.Set("client_secret", c.auth.ClientSecret)
	}
	r, e := c.request(ctx, "POST", endpoint, form, "")
	if e != nil {
		return reply, 0, 0, e
	}
	defer r.Body.Close()
	d := retryAfter(r.Header.Get("Retry-After"), c.now())
	b, e := readCloud(r.Body, 64<<10)
	if e != nil {
		return reply, 0, 0, e
	}
	if json.Unmarshal(b, &reply) != nil && r.StatusCode < 400 {
		return reply, 0, 0, errors.New("cloud: invalid OAuth response")
	}
	return reply, r.StatusCode, d, nil
}
func (c *Cloud) BeginDeviceAuth(ctx context.Context) (CloudLogin, error) {
	c.serial.Lock()
	defer c.serial.Unlock()
	if c.retired {
		return CloudLogin{}, ErrCloudSignIn
	}
	c.done = false
	c.handoff = cloudFlow{}
	if c.kind == GoogleDrive {
		state, verifier := RandomID(), RandomID()
		challenge := sha256.Sum256([]byte(verifier))
		q := url.Values{"response_type": {"code"}, "client_id": {c.auth.ClientID}, "redirect_uri": {c.auth.RedirectURL}, "scope": {"https://www.googleapis.com/auth/drive.readonly"}, "access_type": {"offline"}, "prompt": {"consent"}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"}}
		c.handoff = cloudFlow{CloudLogin: CloudLogin{URL: "https://accounts.google.com/o/oauth2/v2/auth?" + q.Encode(), Expires: c.now().Add(10 * time.Minute)}, state: state, verifier: verifier}
		return c.handoff.CloudLogin, nil
	}
	g, status, delay, e := c.grant(ctx, msBase+"devicecode", url.Values{"scope": {"Files.Read offline_access"}})
	if e != nil {
		return CloudLogin{}, e
	}
	if status == 429 {
		return CloudLogin{}, &RateLimited{RetryAfter: delay}
	}
	if status != 200 {
		return CloudLogin{}, StatusError(status)
	}
	if u, e := exactCloudURL(g.Verification, "www.microsoft.com", "microsoft.com"); e != nil || u.Path != "/devicelogin" || u.RawQuery != "" {
		return CloudLogin{}, errors.New("cloud: untrusted verification page")
	}
	if g.Device == "" || g.User == "" || g.Seconds <= 0 || g.Seconds > 86400 || g.Interval < 0 || g.Interval > 3600 {
		return CloudLogin{}, errors.New("cloud: invalid device grant")
	}
	if g.Interval == 0 {
		g.Interval = 5
	}
	d := time.Duration(g.Interval) * time.Second
	c.handoff = cloudFlow{CloudLogin: CloudLogin{URL: g.Verification, UserCode: g.User, Expires: c.now().Add(time.Duration(g.Seconds) * time.Second)}, device: g.Device, interval: d, next: c.now().Add(d)}
	return c.handoff.CloudLogin, nil
}
func (c *Cloud) makeToken(g cloudGrantReply, t cloudToken) (cloudToken, error) {
	if g.Scope != "" {
		ok := false
		for _, scope := range strings.Fields(g.Scope) {
			if c.kind == GoogleDrive && scope == "https://www.googleapis.com/auth/drive.readonly" || c.kind == OneDrive && (strings.EqualFold(scope, "Files.Read") || strings.EqualFold(scope, "https://graph.microsoft.com/Files.Read")) {
				ok = true
			}
		}
		if !ok {
			return t, ErrCloudSignIn
		}
	}

	if g.Seconds <= 0 || g.Seconds > 31*86400 {
		return t, errors.New("cloud: invalid OAuth token lifetime")
	}
	if g.Refresh != "" {
		t.OAuth.RefreshToken = g.Refresh
	}
	t.OAuth.AccessToken, t.OAuth.TokenType, t.OAuth.Expiry = g.Access, g.Type, c.now().Add(time.Duration(g.Seconds)*time.Second)
	if !validToken(t.OAuth, c.now()) {
		return t, ErrCloudSignIn
	}
	if t.Namespace == "" {
		t.Namespace = RandomID()
	}
	return t, nil
}
func (c *Cloud) acceptGrant(g cloudGrantReply) error {
	t, e := c.makeToken(g, cloudToken{})
	if e != nil {
		return e
	}
	if e = c.publish(t); e != nil {
		return e
	}
	c.done = true
	return nil
}
func (c *Cloud) PollDeviceAuth(ctx context.Context) (bool, error) {
	c.serial.Lock()
	defer c.serial.Unlock()
	f := &c.handoff
	now := c.now()
	if c.retired {
		return false, ErrCloudGrant
	}
	if c.done {
		return true, nil
	}
	if !now.Before(f.Expires) {
		return false, ErrCloudGrant
	}
	if c.kind == GoogleDrive {
		if f.state == "" {
			return false, ErrCloudGrant
		}
		return false, nil
	}
	if f.device == "" {
		return false, ErrCloudGrant
	}
	if now.Before(f.next) {
		return false, nil
	}
	f.next = now.Add(f.interval)
	g, status, delay, e := c.grant(ctx, c.auth.TokenURL, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {f.device}})
	if e != nil {
		return false, e
	}
	switch g.Error {
	case "expired_token", "access_denied", "authorization_declined", "bad_verification_code", "invalid_grant":
		f.device = ""
		return false, ErrCloudGrant
	case "slow_down":
		f.interval += 5 * time.Second
		f.next = c.now().Add(max(delay, f.interval))
		return false, nil
	case "authorization_pending":
		f.next = c.now().Add(max(delay, f.interval))
		return false, nil
	}
	if status == 428 || status == 429 {
		f.next = c.now().Add(max(delay, f.interval))
		return false, nil
	}
	if status != 200 {
		f.device = ""
		return false, StatusError(status)
	}
	f.device = ""
	e = c.acceptGrant(g)
	return e == nil, e
}

// The handler finds this session by the high-entropy state it registered. No
// callback Host/Forwarded header ever selects a redirect URI or token endpoint.
func (c *Cloud) CompleteGoogle(ctx context.Context, state, code string) error {
	c.serial.Lock()
	defer c.serial.Unlock()
	f := &c.handoff
	if c.retired || c.kind != GoogleDrive || state == "" || f.state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(f.state)) != 1 || !c.now().Before(f.Expires) {
		return ErrCloudGrant
	}
	verifier := f.verifier
	f.state, f.verifier = "", ""
	if code == "" || len(code) > 4096 {
		return ErrCloudGrant
	}
	g, status, _, e := c.grant(ctx, c.auth.TokenURL, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {c.auth.RedirectURL}})
	if e != nil {
		return e
	}
	if status != 200 {
		return StatusError(status)
	}
	return c.acceptGrant(g)
}
func (c *Cloud) graph(t cloudToken) string {
	if t.DriveID != "" {
		return "https://graph.microsoft.com/v1.0/drives/" + url.PathEscape(t.DriveID)
	}
	return graphAPI
}
func (c *Cloud) refresh(ctx context.Context, t cloudToken, force bool) (cloudToken, error) {
	if !force && t.OAuth.Expiry.After(c.now().Add(10*time.Second)) {
		return t, nil
	}
	if t.OAuth.RefreshToken == "" {
		return t, ErrCloudSignIn
	}
	g, status, d, e := c.grant(ctx, c.auth.TokenURL, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.OAuth.RefreshToken}})
	if e != nil {
		return t, e
	}
	if status == 429 {
		return t, &RateLimited{RetryAfter: d}
	}
	if g.Error == "invalid_grant" {
		if e := c.publish(cloudToken{}); e != nil {
			return t, e
		}
		return t, ErrCloudSignIn
	}
	if status != 200 {
		return t, StatusError(status)
	}
	return c.makeToken(g, t)
}
func (c *Cloud) publish(t cloudToken) error {
	t.ClientID = c.auth.ClientID
	if e := SaveJSON(c.path, t); e != nil {
		return e
	}
	c.mu.Lock()
	c.token = t
	c.mu.Unlock()
	return nil
}

func (c *Cloud) access(ctx context.Context, rejected string) (cloudToken, error) {
	t := c.current()
	valid := func(t cloudToken) bool {
		return t.OAuth.AccessToken != "" && t.OAuth.AccessToken != rejected && t.OAuth.Expiry.After(c.now().Add(10*time.Second))
	}
	if valid(t) {
		return t, nil
	}
	c.serial.Lock()
	defer c.serial.Unlock()
	t = c.current()
	if valid(t) {
		return t, nil
	}
	if c.retired {
		return t, ErrCloudSignIn
	}
	next, e := c.refresh(ctx, t, rejected != "")
	if e != nil {
		return t, e
	}
	if e = c.publish(next); e != nil {
		return t, e
	}
	return next, nil
}
func (c *Cloud) api(ctx context.Context, raw, ns string) (*http.Response, cloudToken, error) {
	host := "graph.microsoft.com"
	prefix := "/v1.0/"
	if c.kind == GoogleDrive {
		host = "www.googleapis.com"
		prefix = "/drive/v3/files"
	}
	u, e := exactCloudURL(raw, host)
	if e != nil || !strings.HasPrefix(u.Path, prefix) || strings.Contains(u.Path, "..") {
		return nil, cloudToken{}, errors.New("cloud: untrusted API URL")
	}
	rejected := ""
	for i := 0; i < 2; i++ {
		t, e := c.access(ctx, rejected)
		if e != nil {
			return nil, t, e
		}
		if ns != "" && ns != t.Namespace {
			return nil, t, ErrCloudSignIn
		}
		resp, e := c.request(ctx, "GET", raw, nil, t.OAuth.AccessToken)
		if e != nil {
			return nil, t, e
		}
		if resp.StatusCode == 401 && i == 0 {
			resp.Body.Close()
			rejected = t.OAuth.AccessToken
			continue
		}
		if resp.StatusCode == 429 {
			resp.Body.Close()
			return nil, t, &RateLimited{RetryAfter: retryAfter(resp.Header.Get("Retry-After"), c.now())}
		}
		return resp, t, nil
	}
	return nil, cloudToken{}, ErrCloudSignIn
}
