package webui

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// waitingProvider is a service on Wi-Fi without internet: every question waits for a name lookup nobody answers.
type waitingProvider struct{ wait time.Duration }

func (p waitingProvider) Playlists(ctx context.Context) ([]providers.Playlist, error) {
	select {
	case <-ctx.Done():
	case <-time.After(p.wait):
	}
	return nil, errors.New("lookup: i/o timeout")
}
func (p waitingProvider) Tracks(context.Context, string) ([]providers.Track, error) { return nil, nil }

// #570: the drives' lists in OmniSource stood behind the open service, and that one before the other services, each waiting for a dead network.
func TestOmniSourceWaitsOnceForADeadNetwork(t *testing.T) {
	const wait = 700 * time.Millisecond
	_, root, _ := omniDrive(t)
	s, base := omniServerScope(t, root, true, "spotify")
	s.mu.Lock()
	for _, name := range []string{"spotify", "soundcloud", "netease"} {
		s.sessions[name] = &Session{ID: name, Provider: name, Ready: true, p: waitingProvider{wait}, expires: time.Now().Add(time.Hour)}
	}
	s.mu.Unlock()
	start := time.Now()
	page := string(tidalGet(t, base, "/v1/users/1/playlists", http.StatusOK, nil))
	took := time.Since(start)
	if !strings.Contains(page, "[USB:") {
		t.Fatalf("the drive's lists are missing: %s", page)
	}
	if took >= 2*wait {
		t.Fatalf("the drive's lists came after %s: two waits of %s in a row", took.Round(time.Millisecond), wait)
	}
}

// A service that never answers at all takes the page's limit once: the charts of Deezer and the other services do not get one more each.
func TestOmniSourceHasOneLimitForAllServices(t *testing.T) {
	before := eachWait
	eachWait = 600 * time.Millisecond
	t.Cleanup(func() { eachWait = before })
	_, root, _ := omniDrive(t)
	s, base := omniServerScope(t, root, true, "spotify")
	s.mu.Lock()
	for _, name := range []string{"spotify", "soundcloud"} {
		s.sessions[name] = &Session{ID: name, Provider: name, Ready: true, p: waitingProvider{5 * time.Second}, expires: time.Now().Add(time.Hour)}
	}
	s.mu.Unlock()
	start := time.Now()
	page := string(tidalGet(t, base, "/v1/users/1/playlists", http.StatusOK, nil))
	if took := time.Since(start); !strings.Contains(page, "[USB:") || took >= 2*eachWait {
		t.Fatalf("after %s: %s", took.Round(time.Millisecond), page)
	}
}
