package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// rotatingLogin is a token endpoint as SoundCloud's and Beatport's: each refresh
// token works once. The first renewal is done at once and its answer comes late.
type rotatingLogin struct {
	mu      sync.Mutex
	refresh string
	n       int
	spent   chan struct{} // closed once the first grant is spent
	answer  chan struct{} // the first answer waits for this
}

func (l *rotatingLogin) serve(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	l.mu.Lock()
	if r.Form.Get("refresh_token") != l.refresh {
		l.mu.Unlock()
		w.WriteHeader(400)
		w.Write([]byte(`{"error":"invalid_grant"}`))
		return
	}
	l.n++
	first := l.n == 1
	l.refresh = "refresh-" + string(rune('0'+l.n))
	out := map[string]any{"access_token": "access-" + string(rune('0'+l.n)), "refresh_token": l.refresh, "expires_in": 3600}
	l.mu.Unlock()
	if first {
		close(l.spent)
		<-l.answer
	}
	json.NewEncoder(w).Encode(out)
}

func newRotatingLogin(t *testing.T) (*rotatingLogin, *httptest.Server) {
	l := &rotatingLogin{refresh: "refresh-0", spent: make(chan struct{}), answer: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(l.serve))
	t.Cleanup(srv.Close)
	return l, srv
}

// The DJ opens a list as the hour is up and goes back before the renewal is
// answered (a slow line). The service has spent the old refresh token by then: the
// answer must still be kept, or the login is lost for good.
func TestLoginRenewalOutlivesTheRequestThatAskedForIt(t *testing.T) {
	expired := time.Now().Add(-time.Second)
	for _, c := range []struct {
		name string
		make func(url, path string) func(context.Context) (string, error)
	}{
		{"soundcloud", func(url, path string) func(context.Context) (string, error) {
			a := &SoundCloudAuth{TokenURL: url, Path: path}
			if err := a.SetUser("access-0", "refresh-0", expired); err != nil {
				t.Fatal(err)
			}
			return func(ctx context.Context) (string, error) { return a.UserToken(ctx, "id", "secret") }
		}},
		{"beatport", func(url, path string) func(context.Context) (string, error) {
			b := &Beatport{BaseURL: url, Path: path}
			if err := b.SetToken(BeatportToken{Access: "access-0", Refresh: "refresh-0", Expiry: expired}); err != nil {
				t.Fatal(err)
			}
			return func(ctx context.Context) (string, error) { return b.access(ctx, "") }
		}},
		{"spotify", func(url, path string) func(context.Context) (string, error) {
			s := &Spotify{AccountsURL: url, TokenPath: path, ClientID: "id", Token: Token{AccessToken: "access-0", RefreshToken: "refresh-0", Expiry: expired}}
			return func(ctx context.Context) (string, error) {
				h, err := s.authorization(ctx)
				return strings.TrimPrefix(h.Get("Authorization"), "Bearer "), err
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, srv := newRotatingLogin(t)
			token := c.make(srv.URL, filepath.Join(t.TempDir(), "login.json"))
			ctx, cancel := context.WithCancel(t.Context())
			first := make(chan error, 1)
			go func() { _, err := token(ctx); first <- err }()
			<-l.spent
			cancel()
			time.Sleep(50 * time.Millisecond) // the request is given up before the answer comes
			close(l.answer)
			<-first
			got, err := token(t.Context())
			if err != nil || got != "access-1" {
				t.Fatalf("after a cancelled renewal the login gives %q, %v; want access-1", got, err)
			}
			if l.n != 1 {
				t.Fatalf("%d renewals, want 1", l.n)
			}
		})
	}
}

// While SoundCloud's login is renewed over a slow line, what only asks whether
// there is one (the status every screen reads) must not wait for it.
func TestSoundCloudStatusDoesNotWaitForARenewal(t *testing.T) {
	l, srv := newRotatingLogin(t)
	a := &SoundCloudAuth{TokenURL: srv.URL, Path: filepath.Join(t.TempDir(), "login.json")}
	if err := a.SetUser("access-0", "refresh-0", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		a.UserToken(t.Context(), "id", "secret")
	}()
	<-l.spent
	asked := make(chan bool, 1)
	go func() { asked <- a.HasUser() }()
	defer func() { // the new login is written into the test's folder: not after it is gone
		close(l.answer)
		<-renewed
	}()
	select {
	case ok := <-asked:
		if !ok {
			t.Error("the login is gone while it is renewed")
		}
	case <-time.After(3 * time.Second):
		t.Error("HasUser waits for the service's answer")
	}
}
