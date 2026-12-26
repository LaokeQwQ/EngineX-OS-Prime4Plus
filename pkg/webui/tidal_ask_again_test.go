package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func shortAskPauses(t *testing.T) {
	old := tidalAskAgain
	tidalAskAgain = []time.Duration{150 * time.Millisecond, 400 * time.Millisecond}
	t.Cleanup(func() { tidalAskAgain = old })
}

func askGateway(t *testing.T, answer func(n int) (int, string), ok ...string) (string, *spentTidal, *httptest.Server, *httptest.Server) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tidal-auth.json"), []byte(ruleOld), 0600); err != nil {
		t.Fatal(err)
	}
	issuer, up := newSpentTidal(t, func(_, _ string, n int) (int, string) { return answer(n) }, ok...)
	_, app := ruleGateway(t, dir, up)
	return dir, issuer, app, up
}

// TIDAL's login server is busy for one renewal. The login must live on: Engine alone, as
// in the official software, asks again later too. Before, the grant was never sent again,
// after a restart neither, and TIDAL stayed "temporarily unavailable" until the DJ signed
// out and in again, which nothing told him.
func TestTidalLoginSurvivesABusyRenewal(t *testing.T) {
	shortAskPauses(t)
	for _, route := range []string{"api", "grant"} {
		for name, busy := range map[string]int{"429": 429, "503": 503, "504": 504} {
			t.Run(route+"/"+name, func(t *testing.T) {
				_, issuer, app, _ := askGateway(t, func(n int) (int, string) {
					if n <= 2 {
						return busy, `{"error":"temporarily_unavailable"}`
					}
					return http.StatusOK, `{"access_token":"next-access"}` // the same grant stays good, as TIDAL does it
				}, "next-access")
				ask := func() int { return s10Request(t, app, route, "fixture-access", "fixture-refresh") }
				for i := range 5 { // Engine asks at once and often: TIDAL is asked once
					if got := ask(); got != http.StatusServiceUnavailable {
						t.Fatalf("request %d while TIDAL is busy: HTTP %d", i, got)
					}
				}
				if n := issuer.sent("fixture-refresh"); n != 1 {
					t.Fatalf("TIDAL was asked %d times within the pause", n)
				}
				time.Sleep(200 * time.Millisecond)
				second := time.Now()
				if got := ask(); got != http.StatusServiceUnavailable || issuer.sent("fixture-refresh") != 2 {
					t.Fatalf("after the pause: HTTP %d, asked %d times", got, issuer.sent("fixture-refresh"))
				}
				time.Sleep(200 * time.Millisecond)                                                       // the next pause is longer
				if ask(); issuer.sent("fixture-refresh") != 2 && time.Since(second) < tidalAskAgain[1] { // a busy host can lose the whole pause
					t.Fatal("the second pause is no longer than the first")
				}
				time.Sleep(250 * time.Millisecond)
				if got := ask(); got != http.StatusOK || issuer.sent("fixture-refresh") != 3 {
					t.Fatalf("with TIDAL well again: HTTP %d, asked %d times", got, issuer.sent("fixture-refresh"))
				}
				if got := s10Request(t, app, "api", "fixture-access", ""); got != http.StatusOK {
					t.Errorf("a list after that: HTTP %d", got)
				}
			})
		}
	}
}

// TIDAL did replace the grant and only the answer was lost. Then the second try is refused,
// and all stays as it was before there was one: no sign-out, which would unload TIDAL's
// songs from the decks in the middle of a set; and no third try, now or after a restart.
func TestTidalRefusalAfterADoubtIsNoSignOut(t *testing.T) {
	shortAskPauses(t)
	for _, route := range []string{"api", "grant"} {
		for _, refusal := range []int{400, 401} {
			dir, issuer, app, up := askGateway(t, func(n int) (int, string) {
				if n == 1 {
					return http.StatusBadGateway, ""
				}
				return refusal, `{"error":"invalid_grant"}`
			})
			for range 4 {
				if got := s10Request(t, app, route, "fixture-access", "fixture-refresh"); got != http.StatusServiceUnavailable {
					t.Fatalf("%s, %d: HTTP %d", route, refusal, got)
				}
				time.Sleep(200 * time.Millisecond)
			}
			_, again := ruleGateway(t, dir, up)
			if got := s10Request(t, again, route, "fixture-access", "fixture-refresh"); got != http.StatusServiceUnavailable || issuer.sent("fixture-refresh") != 2 {
				t.Errorf("%s, %d: after a restart HTTP %d, asked %d times in all, want 503 and 2", route, refusal, got, issuer.sent("fixture-refresh"))
			}
			requireS10OldLogin(t, dir)
			requireS10Spent(t, dir, "fixture-refresh")
		}
	}
}

// The first answer was lost, and at the second try there is no network at all. The doubt
// stays: a refusal after that is still no sign-out. And that try costs no pause.
func TestTidalDoubtOutlivesATryWithoutNetwork(t *testing.T) {
	shortAskPauses(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tidal-auth.json"), []byte(ruleOld), 0600); err != nil {
		t.Fatal(err)
	}
	writeRuleMarker(t, dir, "fixture-refresh")
	issuer, up := newSpentTidal(t, func(_, _ string, _ int) (int, string) { return http.StatusBadRequest, `{"error":"invalid_grant"}` })
	gone := httptest.NewServer(http.NotFoundHandler())
	address := gone.URL
	gone.Close()
	s, app := ruleGateway(t, dir, up)
	s.cfg.TidalAuthURL = address
	if got := s10Request(t, app, "api", "fixture-access", ""); got != http.StatusServiceUnavailable {
		t.Fatalf("without a network: HTTP %d", got)
	}
	checkRuleMarker(t, dir, "fixture-refresh")
	s.cfg.TidalAuthURL = up.URL
	if got := s10Request(t, app, "api", "fixture-access", ""); got != http.StatusServiceUnavailable || issuer.sent("fixture-refresh") != 1 {
		t.Errorf("refused after that: HTTP %d, asked %d times, want 503 and 1", got, issuer.sent("fixture-refresh"))
	}
	requireS10OldLogin(t, dir)
}

// Engine asks often while there is no network. Those tries never reach TIDAL, so they must
// not lengthen the pause after the first busy answer that does come.
func TestTidalTriesWithoutNetworkDoNotLengthenThePause(t *testing.T) {
	old := tidalAskAgain
	tidalAskAgain = []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, time.Hour}
	t.Cleanup(func() { tidalAskAgain = old })
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tidal-auth.json"), []byte(ruleOld), 0600); err != nil {
		t.Fatal(err)
	}
	writeRuleMarker(t, dir, "fixture-refresh")
	issuer, up := newSpentTidal(t, func(_, _ string, n int) (int, string) {
		if n == 1 {
			return http.StatusServiceUnavailable, ""
		}
		return http.StatusOK, `{"access_token":"next-access"}`
	}, "next-access")
	gone := httptest.NewServer(http.NotFoundHandler())
	address := gone.URL
	gone.Close()
	s, app := ruleGateway(t, dir, up)
	s.cfg.TidalAuthURL = address
	for range 4 {
		if got := s10Request(t, app, "api", "fixture-access", ""); got != http.StatusServiceUnavailable {
			t.Fatalf("without a network: HTTP %d", got)
		}
	}
	s.cfg.TidalAuthURL = up.URL
	if got := s10Request(t, app, "api", "fixture-access", ""); got != http.StatusServiceUnavailable || issuer.sent("fixture-refresh") != 1 {
		t.Fatalf("TIDAL busy: HTTP %d, asked %d times", got, issuer.sent("fixture-refresh"))
	}
	time.Sleep(200 * time.Millisecond)
	if got := s10Request(t, app, "api", "fixture-access", ""); got != http.StatusOK || issuer.sent("fixture-refresh") != 2 {
		t.Errorf("after the pause: HTTP %d, asked %d times, want 200 and 2", got, issuer.sent("fixture-refresh"))
	}
}
