package webui

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A TIDAL login that comes from the Engine DJ profile (#513). Engine 5.4.0's refreshAccessToken has two ways: a login of the deck's
// own posts its refresh grant to oauth2/token, a login from the profile takes a new access token from the profile and never sends a
// grant. So such a login reaches the gateway only as a bearer it has not seen before, and that bearer must win over an older one.

// issuer is TIDAL: access tokens that are good now, refresh grants and the pair each gives, and what was asked of it.
type issuer struct {
	mu     sync.Mutex
	good   map[string]bool   // access tokens TIDAL accepts
	grants map[string]string // refresh grant -> "access refresh" it gives; it is used up unless the pair names it again
	calls  []string          // "GET <bearer>" or "POST <grant>"
	hold   func(bearer string)
}

func (i *issuer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if hold := i.hold; hold != nil {
		hold(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/v1/oauth2/token" {
		r.ParseForm()
		grant := r.PostForm.Get("refresh_token")
		i.calls = append(i.calls, "POST "+grant)
		pair, ok := i.grants[grant]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
		access, refresh, _ := strings.Cut(pair, " ")
		if refresh != grant {
			delete(i.grants, grant)
		}
		i.good[access] = true
		json.NewEncoder(w).Encode(map[string]any{"access_token": access, "refresh_token": refresh, "user": map[string]any{"userId": 42, "countryCode": "DE"}})
		return
	}
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	i.calls = append(i.calls, "GET "+bearer)
	if !i.good[bearer] {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"status":401,"subStatus":11003,"userMessage":"The token has expired."}`)
		return
	}
	fmt.Fprint(w, `{"userId":42,"countryCode":"DE"}`)
}

func (i *issuer) set(good ...string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.good = map[string]bool{}
	for _, tok := range good {
		i.good[tok] = true
	}
}

func (i *issuer) take() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	c := i.calls
	i.calls = nil
	return c
}

type loginDeck struct {
	*testing.T
	tidal *issuer
	up    *httptest.Server
	dir   string
	s     *Server
	srv   *httptest.Server
}

func newLoginDeck(t *testing.T, stored string) *loginDeck {
	d := &loginDeck{T: t, tidal: &issuer{good: map[string]bool{}, grants: map[string]string{}}, dir: t.TempDir()}
	d.up = httptest.NewServer(d.tidal)
	t.Cleanup(d.up.Close)
	if stored != "" {
		if err := os.WriteFile(filepath.Join(d.dir, "tidal-auth.json"), []byte(stored), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d.start()
	t.Cleanup(func() { d.srv.Close(); d.s.Close() })
	return d
}

func (d *loginDeck) start() {
	d.s = New(Config{AccessToken: "code", UIDir: d.TempDir(), StateDir: d.dir, TidalAPIURL: d.up.URL, TidalAuthURL: d.up.URL}, nil)
	d.srv = httptest.NewServer(d.s)
	uiPost(d.T, d.srv.URL, "scope=tidal")
}

// restart is a reboot: only what is on the disk stays.
func (d *loginDeck) restart() { d.srv.Close(); d.s.Close(); d.start() }

// get is one request of Engine with the access token it holds.
func (d *loginDeck) get(bearer string) int {
	d.Helper()
	r, _ := http.NewRequest(http.MethodGet, d.srv.URL+"/v1/sessions", nil)
	r.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		d.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// refresh is Engine's own renewal with the grant it holds; it returns the access token of the answer.
func (d *loginDeck) refresh(grant string) (int, string) {
	d.Helper()
	resp, err := http.PostForm(d.srv.URL+"/au//oauth2/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {grant}})
	if err != nil {
		d.Fatal(err)
	}
	defer resp.Body.Close()
	var v struct {
		Access string `json:"access_token"`
	}
	json.NewDecoder(resp.Body).Decode(&v)
	return resp.StatusCode, v.Access
}

func (d *loginDeck) want(what string, code int, calls ...string) {
	d.Helper()
	if code != http.StatusOK {
		d.Errorf("%s: Engine got HTTP %d", what, code)
	}
	if got := d.tidal.take(); !slices.Equal(got, calls) {
		d.Errorf("%s: TIDAL was asked %q, want %q", what, got, calls)
	}
}

func (d *loginDeck) stored() tidalAuth { return d.s.tidal.realAuth() }

func TestTidalProfileLoginWinsOverAnOlderOne_513(t *testing.T) {
	t.Run("sign-in during a session, the old token still good", func(t *testing.T) {
		d := newLoginDeck(t, "")
		d.tidal.set("first", "second")
		d.want("first login", d.get("first"), "GET first")
		// The DJ signs in to another account in the profile: the older token would show the other account's playlists.
		d.want("second login", d.get("second"), "GET second")
		if a := d.stored(); a.AccessToken != "second" {
			t.Errorf("stored %+v", a)
		}
		// A late request that still carries the first token uses the login in use now.
		d.want("late request", d.get("first"), "GET second")
	})
	t.Run("the next day, the old token expired", func(t *testing.T) {
		d := newLoginDeck(t, "")
		d.tidal.set("monday")
		d.want("monday", d.get("monday"), "GET monday")
		d.restart()
		d.tidal.set("tuesday")
		d.want("tuesday", d.get("tuesday"), "GET tuesday")
		d.want("tuesday again", d.get("tuesday"), "GET tuesday")
	})
	t.Run("an older login whose renewal was never answered", func(t *testing.T) {
		d := newLoginDeck(t, `{"accessToken":"own-access","refreshToken":"own-grant"}`)
		if err := d.s.tidal.markRefreshUncertain("own-grant"); err != nil {
			t.Fatal(err)
		}
		d.tidal.set("profile")
		d.want("profile login", d.get("profile"), "GET profile")
		if a := d.stored(); a.AccessToken != "profile" || a.RefreshToken != "" {
			t.Errorf("stored %+v", a)
		}
	})
	t.Run("an older login of another account that can still renew itself", func(t *testing.T) {
		d := newLoginDeck(t, "")
		d.tidal.set("own-access")
		d.tidal.grants["own-grant"] = "own-access own-grant"
		if code, _ := d.refresh("own-grant"); code != http.StatusOK {
			t.Fatalf("HTTP %d", code)
		}
		d.tidal.take()
		d.tidal.set("own-access", "profile")
		d.want("profile login", d.get("profile"), "GET profile")
		// Its token expires. The other account's grant must not answer for it: Engine sees the 401 and renews from the profile.
		d.tidal.set("own-access", "profile-2")
		if code := d.get("profile"); code != http.StatusUnauthorized {
			t.Errorf("HTTP %d for the expired profile token", code)
		}
		d.tidal.take()
		d.want("renewed by Engine", d.get("profile-2"), "GET profile-2")
	})
	t.Run("the same account keeps the grant that renews it", func(t *testing.T) {
		token := func(uid int, n string) string {
			return "e30." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"uid":%d,"n":%q}`, uid, n))) + ".sig"
		}
		own, profile, renewed := token(42, "own"), token(42, "profile"), token(42, "renewed")
		d := newLoginDeck(t, "")
		d.tidal.grants["own-grant"] = own + " own-grant"
		if code, _ := d.refresh("own-grant"); code != http.StatusOK {
			t.Fatalf("HTTP %d", code)
		}
		d.tidal.take()
		d.tidal.set(own, profile)
		d.want("profile login", d.get(profile), "GET "+profile)
		// The token expires while a track plays: renewed here, nothing reaches Engine (#336 S10).
		d.tidal.set()
		d.tidal.grants["own-grant"] = renewed + " own-grant"
		d.want("expired", d.get(profile), "GET "+profile, "POST own-grant", "GET "+renewed)
	})
}

// A token that expires while a track plays, with nothing on the deck to renew it: Engine gets TIDAL's 401 once, takes a new token
// from the profile and goes on with it.
func TestTidalProfileTokenExpiresAndEngineBringsTheNext_513(t *testing.T) {
	d := newLoginDeck(t, "")
	d.tidal.set("first")
	d.want("first", d.get("first"), "GET first")
	d.tidal.set("second")
	if code := d.get("first"); code != http.StatusUnauthorized {
		t.Fatalf("HTTP %d: Engine has to hear that the token expired", code)
	}
	d.tidal.take()
	d.want("second", d.get("second"), "GET second")
}

// Engine asks for several things at once while it changes to the new token: the new one always works, whatever the old one meets.
func TestTidalProfileLoginChangesUnderLoad_513(t *testing.T) {
	d := newLoginDeck(t, "")
	d.tidal.set("first")
	d.want("first", d.get("first"), "GET first")
	d.tidal.set("second")
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				d.get("first")
			} else if code := d.get("second"); code != http.StatusOK {
				t.Errorf("HTTP %d for the new token", code)
			}
		}()
	}
	wg.Wait()
	d.tidal.take()
	d.want("after", d.get("first"), "GET second")
	if a := d.stored(); a.AccessToken != "second" {
		t.Errorf("stored %+v", a)
	}
}

// The same crossing, forced: TIDAL has refused the old token, and before the gateway drops that login Engine's new token is accepted and
// stored. The new login stays. It was dropped in the old one's place: neither has a refresh grant.
func TestTidalNewProfileLoginSurvivesTheRefusalOfTheOldOne_513(t *testing.T) {
	d := newLoginDeck(t, "")
	d.tidal.set("first")
	d.want("first", d.get("first"), "GET first")
	d.tidal.set("second")
	hook, reached, resume := pauseOnce("drop-login")
	t.Cleanup(resume)
	d.s.tidal.pause = hook
	old := make(chan int, 1)
	go func() { old <- d.get("first") }()
	nasWaitFor(t, reached, "the refused login is about to go")
	if code := d.get("second"); code != http.StatusOK {
		t.Fatalf("the new token: HTTP %d", code)
	}
	resume()
	if code := <-old; code != http.StatusServiceUnavailable { // a 401 would sign Engine out of the new login
		t.Errorf("the request with the old token: HTTP %d", code)
	}
	if a := d.stored(); a.AccessToken != "second" {
		t.Fatalf("stored %+v, want the new login", a)
	}
	// A login that nothing replaces still goes when TIDAL refuses it, and Engine hears that it must sign in.
	d.tidal.set()
	if code := d.get("second"); code != http.StatusUnauthorized || d.s.tidal.hasRealAuth() {
		t.Errorf("a refused login with nothing after it: HTTP %d, stored %+v", code, d.stored())
	}
}

// The other order: the refused login is dropped while Engine's new token is on its way, so for a moment none is stored. The new one is
// taken in when TIDAL accepts it, and a late request with the old token does not bring that back.
func TestTidalNewProfileLoginFillsThePlaceOfTheRefusedOne_513(t *testing.T) {
	d := newLoginDeck(t, "")
	d.tidal.set("first")
	d.want("first", d.get("first"), "GET first")
	d.tidal.set("second")
	arrived, answer := make(chan struct{}, 1), make(chan struct{})
	var once atomic.Bool
	d.tidal.hold = func(bearer string) {
		if bearer == "second" && once.CompareAndSwap(false, true) {
			arrived <- struct{}{}
			<-answer
		}
	}
	next := make(chan int, 1)
	go func() { next <- d.get("second") }()
	nasWaitFor(t, arrived, "TIDAL has the new token")
	if code := d.get("first"); code != http.StatusUnauthorized || d.s.tidal.hasRealAuth() {
		t.Fatalf("the old token: HTTP %d, stored %+v", code, d.stored())
	}
	close(answer)
	if code := <-next; code != http.StatusOK || d.stored().AccessToken != "second" {
		t.Fatalf("the new token: HTTP %d, stored %+v", code, d.stored())
	}
	d.tidal.take()
	d.want("a late request with the old token", d.get("first"), "GET second")

	// Late requests only: the dead token is not stored again. After a sign-out by hand no request in flight brings a login back.
	d.tidal.set()
	d.get("second")
	d.get("second")
	if d.s.tidal.hasRealAuth() {
		t.Errorf("a refused login is stored again: %+v", d.stored())
	}
	d.tidal.set("second") // refused by mistake
	if code := d.get("second"); code != http.StatusOK || d.stored().AccessToken != "second" {
		t.Errorf("a login TIDAL accepts again: HTTP %d, stored %+v", code, d.stored())
	}
	if err := d.s.tidal.clearRealAuth(); err != nil {
		t.Fatal(err)
	}
	d.s.tidal.takeEngineLogin("third")
	if d.s.tidal.hasRealAuth() {
		t.Errorf("signed out by hand, stored %+v", d.stored())
	}
}

// What #336 S10 protects stays: Engine's older token never displaces the login the gateway renewed, not even after a restart or while
// TIDAL would still accept it, and a token TIDAL refuses displaces nothing.
func TestTidalOlderOrDeadTokenOfEngineDisplacesNothing_513(t *testing.T) {
	d := newLoginDeck(t, "")
	d.tidal.grants["grant-1"] = "access-1 grant-2"
	if code, tok := d.refresh("grant-1"); code != http.StatusOK || tok != "access-1" {
		t.Fatalf("HTTP %d %q", code, tok)
	}
	d.tidal.set()
	d.tidal.grants["grant-2"] = "access-2 grant-3"
	d.tidal.take()
	d.want("renewed by the gateway", d.get("access-1"), "GET access-1", "POST grant-2", "GET access-2")
	d.tidal.set("access-1", "access-2")
	d.want("Engine's older token", d.get("access-1"), "GET access-2")
	d.restart()
	d.want("Engine's older token after a restart", d.get("access-1"), "GET access-2")
	// A token never seen before is asked for once; refused, it changes nothing and is not asked for again.
	d.want("a dead token", d.get("dead"), "GET dead", "GET access-2")
	d.want("a dead token again", d.get("dead"), "GET access-2")
	if a := d.stored(); a.AccessToken != "access-2" || a.RefreshToken != "grant-3" {
		t.Fatalf("stored %+v", a)
	}
	// Refused together with an expired stored token: the stored login still renews itself in the same request.
	d.tidal.set()
	d.tidal.grants["grant-3"] = "access-3 grant-4"
	d.want("both expired", d.get("dead-2"), "GET dead-2", "GET access-2", "POST grant-3", "GET access-3")
}

// A second-generation deck runs the stock Engine for some seconds first, which renews the deck's own login straight at TIDAL. The
// gateway's grant is used up by then; Engine shows its new one with the first request.
func TestTidalGrantRenewedByTheStockEngineWins_513(t *testing.T) {
	setup := func(t *testing.T) *loginDeck {
		d := newLoginDeck(t, "")
		d.tidal.grants["grant-1"] = "access-1 grant-2"
		if code, _ := d.refresh("grant-1"); code != http.StatusOK {
			t.Fatalf("HTTP %d", code)
		}
		d.restart()
		d.tidal.set("stock-access")
		d.tidal.grants = map[string]string{"stock-grant": "access-3 grant-4"} // grant-2 was used by the stock Engine
		d.tidal.take()
		return d
	}
	t.Run("used up", func(t *testing.T) {
		d := setup(t)
		code, tok := d.refresh("stock-grant")
		d.want("Engine's first request", code, "POST stock-grant")
		if a := d.stored(); tok != "access-3" || a.AccessToken != "access-3" || a.RefreshToken != "grant-4" || a.CountryCode != "DE" {
			t.Errorf("answer %q, stored %+v", tok, a)
		}
		d.want("then", d.get("access-3"), "GET access-3")
	})
	t.Run("the first start after an update, nothing is known yet", func(t *testing.T) {
		d := setup(t)
		d.srv.Close()
		d.s.Close()
		if err := os.Remove(filepath.Join(d.dir, "tidal-login-seen")); err != nil {
			t.Fatal(err)
		}
		d.start()
		code, _ := d.refresh("stock-grant")
		d.want("Engine's first request", code, "POST stock-grant")
	})
	t.Run("TIDAL keeps the grant", func(t *testing.T) {
		d := setup(t)
		d.tidal.grants["stock-grant"] = "access-3 stock-grant"
		code, _ := d.refresh("stock-grant")
		d.want("Engine's first request", code, "POST stock-grant")
		if a := d.stored(); a.AccessToken != "access-3" || a.RefreshToken != "stock-grant" {
			t.Errorf("stored %+v", a)
		}
	})
	t.Run("refused: the stored login stays and is used next", func(t *testing.T) {
		d := setup(t)
		d.tidal.grants = map[string]string{"grant-2": "access-2 grant-3"}
		if code, _ := d.refresh("never-good"); code != http.StatusServiceUnavailable {
			t.Errorf("HTTP %d, want 503: a working login is stored", code)
		}
		d.tidal.take()
		code, _ := d.refresh("never-good")
		d.want("next", code, "POST grant-2")
	})
	t.Run("no answer: the stored login stays", func(t *testing.T) {
		d := setup(t)
		d.up.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) })
		if code, _ := d.refresh("stock-grant"); code != http.StatusServiceUnavailable {
			t.Errorf("HTTP %d", code)
		}
		if a := d.stored(); a.RefreshToken != "grant-2" {
			t.Errorf("stored %+v", a)
		}
	})
	t.Run("a pairing installed meanwhile stays", func(t *testing.T) {
		d := setup(t)
		fresh := `{"accessToken":"fresh","refreshToken":"fresh-grant"}`
		d.up.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tmp := filepath.Join(d.dir, "fresh.json")
			os.WriteFile(tmp, []byte(fresh), 0o600)
			os.Rename(tmp, filepath.Join(d.dir, "tidal-auth.json"))
			d.tidal.ServeHTTP(w, r)
		})
		if code, _ := d.refresh("stock-grant"); code != http.StatusServiceUnavailable {
			t.Errorf("HTTP %d", code)
		}
		if b, _ := os.ReadFile(filepath.Join(d.dir, "tidal-auth.json")); string(b) != fresh {
			t.Errorf("stored %s", b)
		}
	})
}

// Stems on a TIDAL row while the login has only an access token (#513).
func TestStemsWithAProfileLogin_513(t *testing.T) {
	old := tidalNewLoginWait
	tidalNewLoginWait = 2 * time.Second
	defer func() { tidalNewLoginWait = old }()
	login := func(t *testing.T) (*fakeTidal, *Server) {
		f, s, _ := tidalStems(t, false)
		if err := s.tidal.saveRealAuth(tidalAuth{AccessToken: "good", CountryCode: "DE"}); err != nil {
			t.Fatal(err)
		}
		return f, s
	}
	t.Run("good token", func(t *testing.T) {
		f, s := login(t)
		if _, err := f.stems(s, "tidal-5"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("expired, Engine brings the next one", func(t *testing.T) {
		f, s := login(t)
		srv := httptest.NewServer(s)
		defer srv.Close()
		uiPost(t, srv.URL, "scope=tidal")
		f.token = "next"
		go func() {
			time.Sleep(300 * time.Millisecond)
			r := httptest.NewRequest(http.MethodGet, "/v1/search?query=x", nil)
			r.Header.Set("Authorization", "Bearer next")
			r.RemoteAddr = "127.0.0.1:1"
			s.ServeHTTP(httptest.NewRecorder(), r)
		}()
		if _, err := f.stems(s, "tidal-5"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("expired, nobody brings one", func(t *testing.T) {
		tidalNewLoginWait = 50 * time.Millisecond
		f, s := login(t)
		f.token = "gone"
		_, err := f.stems(s, "tidal-5")
		// The deck's notice names the real reason by these words (build_packs.py).
		if !errors.Is(err, errTidalSignIn) || !strings.Contains(err.Error(), "TIDAL needs a new sign-in") {
			t.Fatalf("%v", err)
		}
		if a := s.tidal.realAuth(); a.AccessToken != "good" {
			t.Fatalf("a Stems tap removed the login: %+v", a)
		}
	})
}

// Every answer of the gateway's own that signs Engine out or keeps it in says why, and the log download shows it.
func TestTidalAnswersSayWhy_513(t *testing.T) {
	var out lockedLogBuffer
	prev := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(prev)
	said := func(what, reason string, secrets ...string) {
		t.Helper()
		text := out.String()
		if n := strings.Count(text, "(reason: "+reason+")"); n != 1 || strings.Count(text, "(reason: ") != 1 {
			t.Errorf("%s: want one line with %q in %q", what, reason, text)
		}
		for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
			for _, s := range secrets {
				if strings.Contains(line, s) {
					t.Errorf("%s: %q names %q", what, line, s)
				}
			}
			if i := strings.Index(line, "stream-sync:"); i >= 0 && redactLog(line[i:], "ABCD-EFGH") != line[i:] {
				t.Errorf("%s: the log download hides %q", what, line)
			}
		}
		out.mu.Lock()
		out.buf.Reset()
		out.mu.Unlock()
	}
	reset := func() { out.mu.Lock(); out.buf.Reset(); out.mu.Unlock() }

	d := newLoginDeck(t, "")
	reset()
	if code, _ := d.refresh("enginex"); code != http.StatusUnauthorized {
		t.Errorf("HTTP %d", code)
	}
	said("no login at all", "no-grant")

	d.tidal.set("profile-tok")
	d.get("profile-tok")
	d.tidal.set()
	reset()
	if code := d.get("profile-tok"); code != http.StatusUnauthorized {
		t.Errorf("HTTP %d", code)
	}
	said("expired without a grant", "no-grant", "profile-tok")

	if code, _ := d.refresh("dead-grant"); code != http.StatusUnauthorized {
		t.Errorf("HTTP %d", code)
	}
	said("refused grant", "revoked", "dead-grant")
	if code, _ := d.refresh("dead-grant"); code != http.StatusUnauthorized {
		t.Errorf("HTTP %d", code)
	}
	said("the refused grant again", "never-send", "dead-grant")

	if err := d.s.tidal.saveRealAuth(tidalAuth{AccessToken: "own-tok", RefreshToken: "own-grant"}); err != nil {
		t.Fatal(err)
	}
	if err := d.s.tidal.markRefreshUncertain("own-grant"); err != nil {
		t.Fatal(err)
	}
	reset()
	if code := d.get("own-tok"); code != http.StatusServiceUnavailable {
		t.Errorf("HTTP %d", code)
	}
	said("a grant in flight", "never-send", "own-tok", "own-grant")

	d.s.tidal.clearUncertainIfGrant("own-grant")
	d.up.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	if code, _ := d.refresh("own-grant"); code != http.StatusServiceUnavailable {
		t.Errorf("HTTP %d", code)
	}
	said("TIDAL is down", "temporary", "own-grant")
}

// The lines a Stems tap on a TIDAL row leaves stay readable in the log download.
func TestStemsTidalLinesSurviveTheLogDownload_513(t *testing.T) {
	var out lockedLogBuffer
	prev := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(prev)
	old := tidalNewLoginWait
	tidalNewLoginWait = 0
	defer func() { tidalNewLoginWait = old }()
	f, s, _ := tidalStems(t, true)
	f.stems(s, "tidal-5")
	f.encrypt = "CENC_CENC"
	f.stems(s, "tidal-6")
	f.encrypt, f.url = "NONE", "http://127.0.0.1:1/a%20b?sig=x&sessionid=y#"
	f.stems(s, "tidal-7")
	if err := s.tidal.saveRealAuth(tidalAuth{AccessToken: "expired"}); err != nil {
		t.Fatal(err)
	}
	f.stems(s, "tidal-8")
	n := 0
	for _, line := range strings.Split(out.String(), "\n") {
		if i := strings.Index(line, "stream-sync: stems source=tidal"); i >= 0 {
			n++
			if got := redactLog(line[i:], "ABCD-EFGH"); !strings.HasPrefix(got, "stream-sync: stems source=tidal track=") {
				t.Errorf("the log download hides %q: %q", line, got)
			}
		}
	}
	if n != 4 {
		t.Errorf("%d lines in %q", n, out.String())
	}
}
