package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// All traffic in these fixtures is served by an in-memory transport.
func lifecycleReply(r *http.Request, code int, body string) *http.Response {
	return &http.Response{Request: r, StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func await392[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case x := <-c:
		return x
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fixture")
		var zero T
		return zero
	}
}

// Both background lanes are blocked in work, not just idle receive loops. Closing
// twice and contending enqueues must return with NO work left to race teardown.
func TestBPMCloseJoinsWorkersAndRejectsConcurrentEnqueues(t *testing.T) {
	preview := make(chan struct{}, 1)
	lookup := make(chan struct{}, 1)
	var active, calls atomic.Int32
	hc := &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Path == "/track/preview" {
			return lifecycleReply(r, 200, `{"id":1,"preview":"https://x.dzcdn.net/sample"}`), nil
		}
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		active.Add(1)
		defer active.Add(-1)
		select {
		case lookup <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	b := &BPMStore{HTTP: hc, ReccoURL: "http://fixture", DeezerURL: "http://fixture", PreviewBPM: func(ctx context.Context, _ string) BPMInfo {
		active.Add(1)
		defer active.Add(-1)
		preview <- struct{}{}
		<-ctx.Done()
		return BPMInfo{BPM: 99}
	}}
	closer, ok := any(b).(interface{ Close() })
	if !ok {
		t.Fatal("BPMStore has no Close lifecycle")
	}
	b.enqueuePreview(Track{Provider: "deezer", ID: "preview"})
	b.enqueue(Track{Provider: "netease", ID: "catalog"})
	await392(t, preview)
	await392(t, lookup)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := range 256 {
				tr := Track{Provider: "netease", ID: fmt.Sprintf("%d-%d", i, j)}
				b.enqueue(tr)
				b.enqueuePreview(tr)
			}
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; closer.Close() }()
	}
	close(start)
	done := make(chan bool, 1)
	go func() { wg.Wait(); done <- true }()
	await392(t, done)
	if active.Load() != 0 {
		t.Fatal("Close returned during active work")
	}
	before := calls.Load()
	b.enqueue(Track{Provider: "deezer", ID: "next"})
	b.enqueuePreview(Track{})
	closer.Close()
	if calls.Load() != before {
		t.Fatal("closed store ran more work")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.previews != nil || b.queue != nil {
		t.Fatal("worker queues were not retired")
	}
}

type devReply392 struct {
	token string
	err   error
}
type countedDone392 struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

func (c *countedDone392) Done() <-chan struct{} {
	c.once.Do(func() { close(c.checked) })
	return c.Context.Done()
}

func TestAppleDevFlightBroadcastAndIndependentCancellation(t *testing.T) {
	jwt := fakeJWT(time.Now().Add(30 * 24 * time.Hour))
	entered := make(chan struct{}, 16)
	release := make(chan struct{})
	stop := sync.OnceFunc(func() { close(release) })
	defer stop()
	var hits atomic.Int32
	a := &AppleMusic{WebURL: "http://fixture", HTTP: &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		entered <- struct{}{}
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-release:
		}
		return lifecycleReply(r, 200, fmt.Sprintf(`const x=%q`, jwt)), nil
	})}}
	call := func(ctx context.Context) <-chan devReply392 {
		ch := make(chan devReply392, 1)
		go func() { v, e := a.DeveloperToken(ctx); ch <- devReply392{v, e} }()
		return ch
	}
	first, cancel := context.WithCancel(t.Context())
	defer cancel()
	firstResult := call(first)
	await392(t, entered)
	var others []<-chan devReply392
	for range 8 {
		ctx := &countedDone392{Context: t.Context(), checked: make(chan struct{})}
		others = append(others, call(ctx))
		// Prove this waiter joined the operation before releasing/canceling anyone.
		await392(t, ctx.checked)
	}
	cancel()
	if r := await392(t, firstResult); !errors.Is(r.err, context.Canceled) {
		t.Fatal("canceled waiter was not canceled", r.err)
	}
	stop()
	for _, c := range others {
		if r := await392(t, c); r.err != nil || r.token != jwt {
			t.Fatal("waiter did not receive flight result", r.err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("upstream fetches=%d want 1", hits.Load())
	}
}

func TestAppleDevFlightSupersededBySetOwner(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	stop := sync.OnceFunc(func() { close(release) })
	defer stop()
	jwt := fakeJWT(time.Now().Add(30 * 24 * time.Hour))
	a := &AppleMusic{OwnerPath: filepath.Join(t.TempDir(), "owner.json"), WebURL: "http://web", BaseURL: "http://api",
		HTTP: &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "web" {
				close(entered)
				<-release
				return lifecycleReply(r, 200, fmt.Sprintf(`var x=%q`, jwt)), nil
			}
			return lifecycleReply(r, 200, `{"data":[]}`), nil
		})}}
	done := make(chan devReply392, 1)
	go func() { tok, e := a.DeveloperToken(t.Context()); done <- devReply392{tok, e} }()
	await392(t, entered)
	if err := a.SetOwner(t.Context(), AppleMusicOwner{UserToken: "fixture-user", DevToken: "fixture-override"}); err != nil {
		t.Fatal(err)
	}
	stop()
	if r := await392(t, done); r.token == jwt || r.err == nil {
		t.Fatal("stale flight returned an old credential")
	}
	if a.web != "" {
		t.Fatal("cached a superseded credential")
	}
	if got, e := a.DeveloperToken(t.Context()); got != "fixture-override" || e != nil {
		t.Fatal("new owner token unavailable", e)
	}
}

func TestAppleOwnerSaveForgetDiskAndMemoryStayInOrder(t *testing.T) {
	d := t.TempDir()
	a := &AppleMusic{OwnerPath: filepath.Join(d, "owner.json"), HTTP: &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) { return lifecycleReply(r, 200, `{"data":[]}`), nil })}}
	for i := range 40 {
		start := make(chan struct{})
		res := make(chan error, 2)
		go func() {
			<-start
			res <- a.SetOwner(t.Context(), AppleMusicOwner{UserToken: fmt.Sprint("user-", i), DevToken: "fixture"})
		}()
		go func() { <-start; res <- a.Forget() }()
		close(start)
		for range 2 {
			if err := await392(t, res); err != nil {
				t.Fatal(err)
			}
		}
		fresh := &AppleMusic{OwnerPath: a.OwnerPath}
		e := fresh.Load()
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
		if a.Owner().UserToken != fresh.Owner().UserToken || fresh.ownerForgot != a.ownerForgot {
			t.Fatal("durable and published owners diverged")
		}
	}
}

func TestSpotifyPKCEFailedExchangePreservesPreviousCredentials(t *testing.T) {
	s := spotifyStoredTest(t)
	s.TokenPath = filepath.Join(t.TempDir(), "oauth.json")
	old := Token{AccessToken: "good", RefreshToken: "keep", ClientID: "fixture"}
	if err := s.SetToken(old); err != nil {
		t.Fatal(err)
	}
	prevOAuth, err := os.ReadFile(s.TokenPath)
	if err != nil {
		t.Fatal(err)
	}
	prevAP, err := os.ReadFile(s.CredsPath)
	if err != nil {
		t.Fatal(err)
	}
	native := &fakeSpotifyNative{done: make(chan struct{})}
	s.native = native
	// A valid OAuth response followed by failure at the REAL native-exchange boundary.
	s.DeviceID = "invalid-fixture-id"
	s.HTTP = &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/token" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		return lifecycleReply(r, 200, `{"access_token":"unconfirmed","scope":"streaming"}`), nil
	})}
	if err := s.CompletePKCE(t.Context(), "code", "v", "cb"); err == nil {
		t.Fatal("native exchange unexpectedly succeeded")
	}
	oauth, _ := os.ReadFile(s.TokenPath)
	ap, _ := os.ReadFile(s.CredsPath)
	if s.Token != old || s.native != native || string(oauth) != string(prevOAuth) || string(ap) != string(prevAP) {
		t.Fatal("failed exchange displaced previous login")
	}
}

func TestSpotifyPKCELastStartedWinsAndCloseCannotResurrect(t *testing.T) {
	for _, closing := range []bool{false, true} {
		t.Run(fmt.Sprint("close=", closing), func(t *testing.T) {
			entered := make(chan struct{})
			release := make(chan struct{})
			stop := sync.OnceFunc(func() { close(release) })
			defer stop()
			s := &Spotify{AccountsURL: "https://fixture", TokenPath: filepath.Join(t.TempDir(), "token"), ClientID: "fixture"}
			old := Token{ClientID: "fixture", AccessToken: "original", Username: "other-account", RefreshToken: "other-refresh"}
			if e := s.SetToken(old); e != nil {
				t.Fatal(e)
			}
			s.HTTP = &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				raw, _ := io.ReadAll(r.Body)
				v, _ := url.ParseQuery(string(raw))
				code := v.Get("code")
				if code == "first" {
					close(entered)
					<-release
				}
				return lifecycleReply(r, 200, `{"access_token":"`+code+`","scope":"read"}`), nil
			})}
			first := make(chan error, 1)
			go func() { first <- s.CompletePKCE(t.Context(), "first", "v", "cb") }()
			await392(t, entered)
			if closing {
				s.Close()
			} else if err := s.CompletePKCE(t.Context(), "second", "v", "cb"); err != nil {
				t.Fatal(err)
			}
			stop()
			if e := await392(t, first); e == nil {
				t.Fatal("stale candidate accepted")
			}
			disk := Token{}
			b, e := os.ReadFile(s.TokenPath)
			if e != nil || json.Unmarshal(b, &disk) != nil {
				t.Fatal("token file unreadable")
			}
			want := "second"
			if closing {
				want = "original"
			}
			if disk.AccessToken != want || s.Token.AccessToken != want {
				t.Fatal("published credentials changed unexpectedly")
			}
			if !closing && (disk.RefreshToken != "" || disk.Username != "") {
				t.Fatal("candidate inherited prior account credentials")
			}
			if closing && s.native != nil {
				t.Fatal("session resurrected")
			}
		})
	}
}

func TestSpotifyPKCETokenDiskFailureKeepsNativeCredentialBytes(t *testing.T) {
	dir := t.TempDir()
	s := &Spotify{AccountsURL: "https://fixture", CredsPath: filepath.Join(dir, "ap"), TokenPath: filepath.Join(dir, "unwritable-target"), Token: Token{AccessToken: "old"}}
	prior := []byte("{ \"username\": \"fixture\" }\n")
	if err := os.WriteFile(s.CredsPath, prior, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.TokenPath, 0700); err != nil {
		t.Fatal(err)
	}
	live := &fakeSpotifyNative{done: make(chan struct{})}
	s.native = live
	s.HTTP = &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		return lifecycleReply(r, 200, `{"access_token":"new","scope":"read"}`), nil
	})}
	if err := s.CompletePKCE(t.Context(), "code", "v", "cb"); err == nil {
		t.Fatal("directory target unexpectedly accepted")
	}
	raw, e := os.ReadFile(s.CredsPath)
	if e != nil || string(raw) != string(prior) || s.Token.AccessToken != "old" || s.native != live {
		t.Fatal("failed durable publication lost previous login")
	}
}

func TestSpotifyPKCEAndEarlierRefreshCannotMixAccounts(t *testing.T) {
	dir := t.TempDir()
	s := &Spotify{AccountsURL: "https://fixture", TokenPath: filepath.Join(dir, "token"), ClientID: "fixture"}
	old := Token{ClientID: "fixture", AccessToken: "old", RefreshToken: "refresh-old", Expiry: time.Now().Add(-time.Minute)}
	if err := s.SetToken(old); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	stop := sync.OnceFunc(func() { close(release) })
	defer stop()
	s.HTTP = &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		v, _ := url.ParseQuery(string(raw))
		if v.Get("grant_type") == "refresh_token" {
			close(entered)
			<-release
			return lifecycleReply(r, 200, `{"access_token":"old-refreshed"}`), nil
		}
		return lifecycleReply(r, 200, `{"access_token":"new","refresh_token":"new-r","scope":"read"}`), nil
	})}
	answer := make(chan error, 1)
	go func() { _, e := s.authorization(t.Context()); answer <- e }()
	await392(t, entered)
	if e := s.CompletePKCE(t.Context(), "code", "v", "cb"); e != nil {
		t.Fatal(e)
	}
	stop()
	if e := await392(t, answer); e != nil {
		t.Fatal(e)
	}
	var d Token
	raw, e := os.ReadFile(s.TokenPath)
	if e != nil || json.Unmarshal(raw, &d) != nil || d.AccessToken != "new" || s.Token.AccessToken != "new" {
		t.Fatal("older refresh overwrote new login")
	}
}

func TestAppleDevLastWaiterCancelsTransport(t *testing.T) {
	entered, stopped := make(chan struct{}), make(chan struct{})
	a := &AppleMusic{WebURL: "http://fixture", HTTP: &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-r.Context().Done()
		close(stopped)
		return nil, r.Context().Err()
	})}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, e := a.DeveloperToken(ctx); done <- e }()
	await392(t, entered)
	cancel()
	if e := await392(t, done); !errors.Is(e, context.Canceled) {
		t.Fatal("waiter did not receive cancellation")
	}
	await392(t, stopped)
}

func TestAppleOwnerQueuedForgetDoesNotRemoveNewSave(t *testing.T) {
	a := &AppleMusic{OwnerPath: filepath.Join(t.TempDir(), "owner"), HTTP: &http.Client{Transport: spotifyRoundTripFunc(func(r *http.Request) (*http.Response, error) { return lifecycleReply(r, 200, `{"data":[]}`), nil })}}
	// Force the exact interleaving between Forget reading its generation and
	// acquiring the credential publication gate, without relying on timing.
	old := a.CredGen()
	if e := a.SetOwner(t.Context(), AppleMusicOwner{UserToken: "new", DevToken: "fixture"}); e != nil {
		t.Fatal(e)
	}
	guarded, ok := any(a).(interface{ forgetGeneration(uint64) error })
	if !ok {
		t.Fatal("queued Forget has no generation guard")
	}
	if e := guarded.forgetGeneration(old); e != nil {
		t.Fatal(e)
	}
	copy := &AppleMusic{OwnerPath: a.OwnerPath}
	if e := copy.Load(); e != nil || copy.Owner().UserToken != "new" || a.Owner().UserToken != "new" {
		t.Fatal("stale Forget erased a durable, newer login")
	}
}
