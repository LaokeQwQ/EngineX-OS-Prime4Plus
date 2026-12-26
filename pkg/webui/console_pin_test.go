package webui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// signIn is a console with a browser in front of it.
type signIn struct {
	t     *testing.T
	s     *Server
	state string
}

func newSignIn(t *testing.T, state string) *signIn {
	t.Helper()
	s := New(Config{AccessToken: "ABCD-EFGH", UIDir: t.TempDir(), StateDir: state}, nil)
	t.Cleanup(func() { s.Close() })
	return &signIn{t, s, state}
}

func (c *signIn) do(method, target, body, cookie, ip string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr = ip + ":5555"
	if strings.HasPrefix(body, "{") {
		r.Header.Set("Content-Type", "application/json")
	} else if body != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: "stream_sync", Value: cookie})
	}
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, r)
	return w
}

func consoleCookie(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if strings.HasPrefix(c.Name, "stream_sync") {
			return c
		}
	}
	return nil
}

// login types something on the sign-in page and returns the status and the browser's cookie.
func (c *signIn) login(typed, ip string) (int, string) {
	w := c.do("POST", "/login", url.Values{"token": {typed}}.Encode(), "", ip)
	if k := consoleCookie(w); k != nil && k.MaxAge > 0 {
		return w.Code, k.Value
	}
	return w.Code, ""
}

func (c *signIn) signin(body, cookie string) (v struct {
	PIN, Rests bool
	Browsers   int
}) {
	c.t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	w := c.do(method, "/api/signin", body, cookie, "192.0.2.10")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		c.t.Fatalf("%s: %d %s", body, w.Code, w.Body)
	}
	return v
}

// #470: the unit kept a sign-in for thirty days, but the cookie ended with the browser, so the code had to be typed every time.
func TestTheBrowserStaysSignedIn(t *testing.T) {
	c := newSignIn(t, t.TempDir())
	w := c.do("POST", "/login", url.Values{"token": {"ABCD-EFGH"}}.Encode(), "", "192.0.2.10")
	k := consoleCookie(w)
	month := int(consoleSessionTTL / time.Second)
	if w.Code != http.StatusSeeOther || k == nil || k.MaxAge != month || !k.HttpOnly || k.SameSite != http.SameSiteStrictMode {
		t.Fatalf("the cookie of a sign-in: %+v", k)
	}
	if again := consoleCookie(c.do("GET", "/", "", k.Value, "192.0.2.10")); again == nil || again.Value != k.Value || again.MaxAge != month {
		t.Fatalf("opening the console does not keep the browser signed in: %+v", again)
	}
	if extra := consoleCookie(c.do("GET", "/api/ui", "", k.Value, "192.0.2.10")); extra != nil {
		t.Fatalf("every answer carries a cookie: %+v", extra)
	}
	// Used again after 29 days: another thirty, on the unit and in the browser.
	h := consoleTokenHash(k.Value)
	c.s.consoles.mu.Lock()
	c.s.consoles.m[h] = time.Now().Add(24 * time.Hour)
	c.s.consoles.mu.Unlock()
	if renewed := consoleCookie(c.do("GET", "/api/ui", "", k.Value, "192.0.2.10")); renewed == nil || renewed.Value != k.Value || renewed.MaxAge != month {
		t.Fatalf("a sign-in in use was not made longer: %+v", renewed)
	}
	c.s.consoles.mu.Lock()
	left := time.Until(c.s.consoles.m[h])
	c.s.consoles.mu.Unlock()
	if left < consoleSessionTTL-time.Minute {
		t.Fatalf("the unit keeps it for %v only", left)
	}
	// Not used for a month: over.
	c.s.consoles.mu.Lock()
	c.s.consoles.m[h] = time.Now().Add(-time.Second)
	c.s.consoles.mu.Unlock()
	if w := c.do("GET", "/api/ui", "", k.Value, "192.0.2.10"); w.Code != http.StatusUnauthorized {
		t.Fatalf("a sign-in of a month ago: %d", w.Code)
	}
}

// Discussion 554: a phone was asked for the code again some hours later, and nothing said why. The log does, once a minute at the most, without
// an address and without the sign-in itself.
func TestTheLogSaysWhyABrowserIsAskedForTheCode(t *testing.T) {
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	c := newSignIn(t, t.TempDir())
	ask := func(cookie string) string {
		c.s.authMu.Lock()
		c.s.signInSaid = time.Time{}
		c.s.authMu.Unlock()
		said.Reset()
		c.do("GET", "/", "", cookie, "192.0.2.10")
		c.do("GET", "/", "", cookie, "192.0.2.10")
		return said.String()
	}
	if s := ask(""); strings.Count(s, "console: a browser is asked for the code (HTTP): it sent no sign-in; 0 signed in") != 1 {
		t.Errorf("no cookie: %q", s)
	}
	_, mine := c.login("ABCD-EFGH", "192.0.2.10")
	other := "s." + strings.Repeat("ab", 32)
	if s := ask(other); strings.Count(s, "this unit does not know its sign-in, or it has ended; 1 signed in") != 1 || strings.Contains(s, other) || strings.Contains(s, "192.0.2") {
		t.Errorf("a cookie of another unit: %q", s)
	}
	if s := ask(mine); strings.Contains(s, "is asked for the code") {
		t.Errorf("a browser that is signed in: %q", s)
	}
}

// Through a public link the browser speaks HTTPS and the tunnel plain HTTP with the unit. A cookie that lasts for a month must not
// go out over plain HTTP to that address; on the DJ's own network there is nothing but plain HTTP.
func TestACookieThatCameByHTTPSStaysThere(t *testing.T) {
	c := newSignIn(t, t.TempDir())
	for proto, want := range map[string]bool{"": false, "http": false, "https": true, "https, http": true} {
		r := httptest.NewRequest("POST", "/login", strings.NewReader("token=ABCD-EFGH"))
		r.RemoteAddr = "192.0.2.10:5555"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if proto != "" {
			r.Header.Set("X-Forwarded-Proto", proto)
		}
		w := httptest.NewRecorder()
		c.s.ServeHTTP(w, r)
		if k := consoleCookie(w); k == nil || k.Secure != want {
			t.Errorf("%q: %+v, want Secure %v", proto, k, want)
		}
	}
}

func TestAPINOpensTheConsole(t *testing.T) {
	c := newSignIn(t, t.TempDir())
	if page := c.do("GET", "/", "", "", "192.0.2.10").Body.String(); strings.Contains(page, "data-pin") {
		t.Fatal("the sign-in page asks for a PIN nobody has set")
	}
	if code, _ := c.login("2468", "192.0.2.11"); code != 401 {
		t.Fatalf("a PIN without one being set: %d", code)
	}
	_, me := c.login("abcd efgh", "192.0.2.10")
	for _, bad := range []string{"123", "1234567890123", "12a4", " ", "12 34"} {
		if w := c.do("POST", "/api/signin", fmt.Sprintf(`{"pin":%q}`, bad), me, "192.0.2.10"); w.Code != 400 || !strings.Contains(w.Body.String(), "4 to 12 digits") {
			t.Fatalf("PIN %q: %d %s", bad, w.Code, w.Body)
		}
	}
	if v := c.signin(`{"pin":"2468"}`, me); !v.PIN || v.Rests || v.Browsers != 1 {
		t.Fatalf("%+v", v)
	}
	if w := c.do("POST", "/api/signin", `{"pin":"1111"}`, "", "192.0.2.12"); w.Code != 401 {
		t.Fatalf("a stranger set a PIN: %d", w.Code)
	}
	if page := c.do("GET", "/", "", "", "192.0.2.10").Body.String(); !strings.Contains(page, `data-pin="set"`) {
		t.Fatal("the sign-in page does not ask for the PIN")
	}
	code, phone := c.login(" 2468 ", "192.0.2.13")
	if code != http.StatusSeeOther || phone == "" || phone == me {
		t.Fatalf("the PIN: %d, cookie %q", code, phone)
	}
	if v := c.signin("", phone); v.Browsers != 2 {
		t.Fatalf("%+v", v)
	}
	if code, _ := c.login("2469", "192.0.2.14"); code != 401 {
		t.Fatalf("a wrong PIN: %d", code)
	}
	if code, _ := c.login("ABCD-EFGH", "192.0.2.14"); code != http.StatusSeeOther {
		t.Fatalf("the access code beside a PIN: %d", code)
	}
	// Only the page: not as a header, and not as the cookie of old.
	r := httptest.NewRequest("GET", "/api/ui", nil)
	r.RemoteAddr = "192.0.2.15:1"
	r.Header.Set("Authorization", "Bearer 2468")
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("the PIN as a header: %d", w.Code)
	}
	if w := c.do("GET", "/api/ui", "", "2468", "192.0.2.16"); w.Code != 401 {
		t.Fatalf("the PIN as a cookie: %d", w.Code)
	}
	// A restart keeps it, nobody can read it, and it can be taken away.
	path := filepath.Join(c.state, consolePINFile)
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "2468") {
		t.Fatalf("the PIN stands in its file: %s", b)
	}
	c = newSignIn(t, c.state)
	if code, _ := c.login("2468", "192.0.2.13"); code != http.StatusSeeOther {
		t.Fatalf("after a restart: %d", code)
	}
	if v := c.signin(`{"pin":""}`, me); v.PIN {
		t.Fatalf("%+v", v)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the file of a removed PIN stayed")
	}
	if code, _ := c.login("2468", "192.0.2.13"); code != 401 {
		t.Fatalf("a removed PIN: %d", code)
	}
}

func TestAPINRestsAfterTenWrongTries(t *testing.T) {
	c := newSignIn(t, t.TempDir())
	_, me := c.login("ABCD-EFGH", "192.0.2.10")
	c.signin(`{"pin":"2468"}`, me)
	// The owner's own mistakes are forgiven with the right PIN.
	for range 5 {
		for range 3 {
			c.login("2460", "192.0.2.20")
		}
		if code, _ := c.login("2468", "192.0.2.20"); code != http.StatusSeeOther {
			t.Fatalf("the owner after three mistakes: %d", code)
		}
	}
	// Somebody tries from ten places, and the owner signs in meanwhile: that forgives the owner's tries only.
	for i := range 9 {
		if code, _ := c.login(fmt.Sprintf("%04d", i), fmt.Sprintf("198.51.100.%d", i+1)); code != 401 {
			t.Fatalf("try %d: %d", i, code)
		}
		if code, _ := c.login("2468", "192.0.2.20"); code != http.StatusSeeOther {
			t.Fatalf("the owner after %d strange tries: %d", i+1, code)
		}
	}
	if code, _ := c.login("0009", "198.51.100.10"); code != http.StatusLocked {
		t.Fatalf("the tenth wrong PIN: %d, want 423", code)
	}
	for _, c := range []*signIn{c, newSignIn(t, c.state)} { // also after a restart
		if code, _ := c.login("2468", "192.0.2.21"); code != http.StatusLocked {
			t.Fatalf("the right PIN while it rests: %d, want 423", code)
		}
		if page := c.do("GET", "/", "", "", "192.0.2.21").Body.String(); !strings.Contains(page, `data-pin="rests"`) {
			t.Fatal("the sign-in page does not say that the PIN rests")
		}
		if v := c.signin("", me); !v.PIN || !v.Rests {
			t.Fatalf("%+v", v)
		}
	}
	if code, _ := c.login("ABCD-EFGH", "192.0.2.22"); code != http.StatusSeeOther {
		t.Fatalf("the access code while the PIN rests: %d", code)
	}
	if code, _ := c.login("2468", "192.0.2.21"); code != http.StatusSeeOther {
		t.Fatalf("the PIN after the access code was typed once: %d", code)
	}
}

func TestSignOutAllOthers(t *testing.T) {
	c := newSignIn(t, t.TempDir())
	_, me := c.login("ABCD-EFGH", "192.0.2.10")
	_, other := c.login("ABCD-EFGH", "192.0.2.11")
	if v := c.signin(`{"signOutOthers":true}`, me); v.Browsers != 1 {
		t.Fatalf("%+v", v)
	}
	if w := c.do("GET", "/api/ui", "", other, "192.0.2.11"); w.Code != 401 {
		t.Fatalf("the other browser: %d", w.Code)
	}
	if w := c.do("GET", "/api/ui", "", me, "192.0.2.10"); w.Code != 200 {
		t.Fatalf("this browser: %d", w.Code)
	}
}

// cookieJar is a browser as far as cookies go: one jar for a host, whatever the port; a cookie of HTTPS neither goes out over plain HTTP nor lets plain HTTP put
// another one of its name in its place.
type cookieJar map[string]*http.Cookie

func (j cookieJar) visit(s *Server, method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.10:5555"
	if strings.HasPrefix(body, "{") {
		r.Header.Set("Content-Type", "application/json")
	} else if body != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range j {
		if r.TLS != nil || !c.Secure {
			r.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if old := j[c.Name]; old != nil && old.Secure && r.TLS == nil {
			continue
		}
		if c.MaxAge < 0 {
			delete(j, c.Name)
		} else {
			j[c.Name] = c
		}
	}
	return w
}

// Whoever had signed in at the HTTPS address once was asked for the code at the usual one on every visit, for a month: the browser kept the cookie of HTTPS, did
// not send it there, and did not take another one of the same name.
func TestASignInWithHTTPSLeavesPlainHTTPAlone(t *testing.T) {
	const lan, tls, form = "http://192.0.2.1:8080", "https://192.0.2.1:8443", `action="/login"`
	c := newSignIn(t, t.TempDir())
	in := func(j cookieJar, at string) bool { return j.visit(c.s, "GET", at+"/api/ui", "").Code == 200 }
	j := cookieJar{}
	j.visit(c.s, "POST", tls+"/login", "token=ABCD-EFGH")
	if !in(j, tls) || in(j, lan) {
		t.Fatalf("signed in with HTTPS: %v there, %v without it", in(j, tls), in(j, lan))
	}
	j.visit(c.s, "POST", lan+"/login", "token=ABCD-EFGH")
	if !in(j, lan) || !in(j, tls) {
		t.Fatalf("signed in at both: HTTP %v, HTTPS %v", in(j, lan), in(j, tls))
	}
	// a cookie of HTTPS from an earlier version is in the way no longer
	j = cookieJar{"stream_sync": {Name: "stream_sync", Value: "s." + strings.Repeat("ab", 32), Secure: true}}
	j.visit(c.s, "POST", lan+"/login", "token=ABCD-EFGH")
	if !in(j, lan) {
		t.Error("an old cookie of HTTPS keeps this browser out")
	}
	// a sign-in from an earlier version goes on, under the new name from the first page on, and is this browser's when all others are signed out
	_, mine := c.login("ABCD-EFGH", "192.0.2.10")
	j = cookieJar{"stream_sync": {Name: "stream_sync", Value: mine}}
	if w := j.visit(c.s, "GET", lan+"/", ""); strings.Contains(w.Body.String(), form) {
		t.Fatal("a sign-in from an earlier version is asked for the code")
	}
	delete(j, "stream_sync")
	if w := j.visit(c.s, "POST", lan+"/api/signin", `{"signOutOthers":true}`); w.Code != 200 || !in(j, lan) {
		t.Errorf("all others out: %d, this one in: %v", w.Code, in(j, lan))
	}
	// what the unit does not know is taken out of the browser, under both names
	j = cookieJar{}
	for _, name := range consoleCookieNames(httptest.NewRequest("GET", lan+"/", nil)) {
		j[name] = &http.Cookie{Name: name, Value: "s." + strings.Repeat("cd", 32)}
	}
	if w := j.visit(c.s, "GET", lan+"/", ""); !strings.Contains(w.Body.String(), form) || len(j) != 0 {
		t.Errorf("an unknown sign-in: %d cookies are left", len(j))
	}
}

// Discussion 554: a phone that opens the unit's QR code keeps its sign-in back for that page (the cookie is SameSite=Strict, and the page was opened by the
// camera), so the DJ typed the code at every scan, 17 times on one unit. The sign-in page asks once by itself, which the browser does send the cookie with, and
// goes on. A browser that is not signed in stays at the form, and one that keeps the cookie back all the same does not go round in circles.
func TestTheSignInPageGoesOnForABrowserThatIsSignedIn(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	start, end := strings.Index(consoleLoginPage, "<script>"), strings.LastIndex(consoleLoginPage, "</script>")
	dir := t.TempDir()
	script, driver := filepath.Join(dir, "page.js"), filepath.Join(dir, "driver.js")
	if err := os.WriteFile(script, []byte(consoleLoginPage[start+len("<script>"):end]), 0o644); err != nil {
		t.Fatal(err)
	}
	const js = `
const vm = require('node:vm');
const script = require('node:fs').readFileSync(process.argv[2], 'utf8');
const assert = require('node:assert');
async function open(answer, storage) {
  const els = {}, el = id => els[id] || (els[id] = {id, textContent: '', hidden: true, value: '', addEventListener() {}, focus() {}}), asked = [], went = [];
  const ctx = {navigator: {language: 'en-US'}, document: {getElementById: el, documentElement: {lang: 'en', dataset: {}}}, location: {replace(u) { went.push(u); }}, URLSearchParams, setInterval() {}, console,
    fetch: async (u, o) => { if (u === '/boot-status') return {ok: false, status: 404}; asked.push(u + ' ' + (o.method || 'GET')); if (answer === 0) throw new TypeError('Failed to fetch'); return {ok: answer === 200, status: answer}; }};
  if (storage) ctx.sessionStorage = {getItem: k => k in storage ? storage[k] : null, setItem(k, v) { storage[k] = String(v); }, removeItem(k) { delete storage[k]; }};
  vm.runInContext(script, vm.createContext(ctx));
  await new Promise(r => setTimeout(r, 5));
  assert.deepEqual(asked, ['/api/signin?page GET']);
  return went;
}
(async () => {
  const tab = {}, arrive = () => vm.runInNewContext(process.argv[3], {sessionStorage: {removeItem(k) { delete tab[k]; }}}); // the console's own line
  assert.deepEqual(await open(200, tab), ['/']);
  arrive();
  assert.deepEqual(await open(200, tab), ['/'], 'the next scan in the same tab, at once');
  assert.deepEqual(await open(200, tab), [], 'the cookie was kept back for the second page too: the form, no circle');
  assert.deepEqual(await open(200, tab), ['/'], 'and the next time it tries again');
  assert.deepEqual(await open(200, null), [], 'without the storage nobody knows whether it goes round in circles');
  for (const answer of [401, 429, 500, 0]) assert.deepEqual(await open(answer, {}), [], 'answer ' + answer);
})().catch(e => { console.error(String(e && e.stack || e)); process.exit(1); });
`
	if err := os.WriteFile(driver, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	page, _ := assets.ReadFile("index.html")
	arrive := regexp.MustCompile(`(?m)^try\{sessionStorage\.removeItem\('signedIn'\)\}catch\(e\)\{\}`).FindString(string(page))
	if out, err := exec.Command(node, driver, script, arrive).CombinedOutput(); err != nil || arrive == "" {
		t.Fatalf("%v (the console takes the note away: %q)\n%s", err, arrive, out)
	}

	// and the unit's side: it answers a browser that is signed in, and the log says once a minute that this was one
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	c := newSignIn(t, t.TempDir())
	if w := c.do("GET", "/api/signin?page", "", "", "192.0.2.10"); w.Code != 401 || strings.Contains(said.String(), "was signed in") {
		t.Errorf("nobody signed in: %d, %q", w.Code, said.String())
	}
	_, mine := c.login("ABCD-EFGH", "192.0.2.10")
	for range 2 {
		if w := c.do("GET", "/api/signin?page", "", mine, "192.0.2.10"); w.Code != 200 {
			t.Errorf("signed in: %d", w.Code)
		}
	}
	if n := strings.Count(said.String(), "console: that browser was signed in"); n != 1 {
		t.Errorf("the log says it %d times: %q", n, said.String())
	}
}

// The page's own script with a PIN: it asks for that first, with the digits of a phone, and the access code is one tap away.
func TestTheSignInPageAsksForThePIN(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	start, end := strings.Index(consoleLoginPage, "<script>"), strings.LastIndex(consoleLoginPage, "</script>")
	dir := t.TempDir()
	script, driver := filepath.Join(dir, "page.js"), filepath.Join(dir, "driver.js")
	if err := os.WriteFile(script, []byte(consoleLoginPage[start+len("<script>"):end]), 0o644); err != nil {
		t.Fatal(err)
	}
	const js = `
const vm = require('node:vm');
const script = require('node:fs').readFileSync(process.argv[2], 'utf8');
const assert = require('node:assert');
function open(pin, lang) {
  const els = {}, el = id => els[id] || (els[id] = {id, textContent: id === 'label' ? 'Console Access Code' : '', hidden: id === 'other' || id === 'loginError', disabled: false,
    value: '', type: 'text', inputMode: '', placeholder: 'XXXX-XXXX', listeners: {}, addEventListener(t, f) { this.listeners[t] = f; }, focus() { this.focused = true; }});
  let status = 401, sent = [], went = null;
  const ctx = vm.createContext({navigator: {language: lang}, document: {getElementById: el, documentElement: {lang: 'en', dataset: pin ? {pin} : {}}},
    location: {replace(u) { went = u; }}, URLSearchParams, setInterval() {}, console,
    fetch: async (u, o) => u === '/boot-status' || u === '/api/signin?page' ? {ok: false, status: 401} : (sent.push(String(o.body)), {ok: false, status, type: status ? 'basic' : 'opaqueredirect', json: async () => ({})})});
  vm.runInContext(script, ctx);
  return {el, sent, went: () => went, async type(text, answer) { status = answer; el('token').value = text; el('loginError').hidden = true; await el('login').listeners.submit({preventDefault() {}}); }};
}
(async () => {
  for (const [lang, pin, code, use] of [['en-US', 'Your PIN', 'Console Access Code', 'Use the access code'], ['zh-CN', '您的 PIN', '控制台访问码', '使用访问码'],
      ['zh-TW', '您的 PIN', '控制台存取碼', '使用存取碼'], ['es-ES', 'Tu PIN', 'Código de acceso a la consola', 'Usar el código de acceso']]) {
    let p = open('set', lang);
    assert.equal(p.el('label').textContent, pin); assert.equal(p.el('token').inputMode, 'numeric'); assert.equal(p.el('token').type, 'password');
    assert.equal(p.el('token').placeholder, ''); assert.equal(p.el('other').hidden, false); assert.equal(p.el('other').textContent, use); assert.equal(p.el('hint').hidden, true);
    await p.type('1111', 401);
    assert.match(p.el('loginError').textContent, /PIN/); assert.equal(p.el('loginError').hidden, false); assert.equal(p.went(), null);
    p.el('other').listeners.click();
    assert.equal(p.el('label').textContent, code); assert.equal(p.el('token').type, 'text'); assert.equal(p.el('token').inputMode, 'text'); assert.equal(p.el('token').value, '');
    assert.equal(p.el('hint').hidden, false); assert.equal(p.el('loginError').hidden, true); assert.ok(p.el('token').focused);
    await p.type('WRONG', 401);
    assert.doesNotMatch(p.el('loginError').textContent, /PIN/);
    p.el('other').listeners.click();
    await p.type('1112', 423); // the tenth wrong one: it rests, and the page asks for the code
    assert.match(p.el('loginError').textContent, /PIN/); assert.equal(p.el('label').textContent, code); assert.equal(p.el('hint').hidden, false);
    await p.type('ABCD-EFGH', 0);
    assert.equal(p.went(), '/'); assert.deepEqual(p.sent, ['token=1111', 'token=WRONG', 'token=1112', 'token=ABCD-EFGH']);
    p = open('rests', lang);
    assert.match(p.el('loginError').textContent, /PIN/); assert.equal(p.el('loginError').hidden, false); assert.equal(p.el('other').hidden, true); assert.equal(p.el('token').type, 'text');
    p = open('', lang);
    assert.equal(p.el('other').hidden, true); assert.equal(p.el('loginError').hidden, true); assert.equal(p.el('token').type, 'text');
  }
})().catch(e => { console.error(String(e && e.stack || e)); process.exit(1); });
`
	if err := os.WriteFile(driver, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, driver, script).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
