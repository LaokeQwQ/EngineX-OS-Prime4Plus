package webui

import (
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// A second-generation deck: the stock Engine started first and used up the gateway's grant, so Engine's own grant is the
// login now (#513). busy makes TIDAL answer every renewal with that status, 0 lets it answer as it does.
func busyTakeoverDeck(t *testing.T) (*loginDeck, *atomic.Int64) {
	d := newLoginDeck(t, "")
	d.tidal.grants["grant-1"] = "access-1 grant-2"
	if code, _ := d.refresh("grant-1"); code != http.StatusOK {
		t.Fatalf("HTTP %d", code)
	}
	d.restart()
	d.tidal.set("stock-access")
	d.tidal.grants = map[string]string{"stock-grant": "access-3 grant-4"}
	d.tidal.take()
	busy := &atomic.Int64{}
	d.up.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status := busy.Load(); status != 0 && r.Method == http.MethodPost {
			r.ParseForm()
			d.tidal.mu.Lock()
			d.tidal.calls = append(d.tidal.calls, "POST "+r.PostForm.Get("refresh_token"))
			d.tidal.mu.Unlock()
			w.WriteHeader(int(status))
			w.Write([]byte(`{"error":"temporarily_unavailable"}`))
			return
		}
		d.tidal.ServeHTTP(w, r)
	})
	return d, busy
}

// TIDAL is busy when Engine's grant first goes out. It stays the newer login: it is sent again after growing pauses, never
// in between, and the used-up grant the gateway held is never sent. Before, the busy answer put Engine's grant in doubt,
// a grant in doubt no longer counted as newer, and the next request sent the used-up one.
func TestTidalTakeoverIsTriedAgainAfterABusyAnswer(t *testing.T) {
	for name, status := range map[string]int{"429": 429, "503": 503} {
		t.Run(name, func(t *testing.T) {
			shortAskPauses(t)
			d, busy := busyTakeoverDeck(t)
			busy.Store(int64(status))
			ask := func(what string, wantCode int, calls int) {
				t.Helper()
				code, _ := d.refresh("stock-grant")
				got := d.tidal.take()
				if code != wantCode || len(got) != calls || calls == 1 && got[0] != "POST stock-grant" {
					t.Fatalf("%s: HTTP %d, TIDAL was asked %q, want HTTP %d and %d time(s) with Engine's grant", what, code, got, wantCode, calls)
				}
			}
			ask("first", http.StatusServiceUnavailable, 1)
			for range 5 {
				ask("within the pause", http.StatusServiceUnavailable, 0)
			}
			time.Sleep(200 * time.Millisecond)
			ask("after the first pause", http.StatusServiceUnavailable, 1)
			time.Sleep(200 * time.Millisecond)
			ask("the second pause is longer", http.StatusServiceUnavailable, 0)
			busy.Store(0)
			time.Sleep(250 * time.Millisecond)
			ask("TIDAL well again", http.StatusOK, 1)
			if a := d.stored(); a.AccessToken != "access-3" || a.RefreshToken != "grant-4" {
				t.Errorf("stored %+v", a)
			}
		})
	}
	t.Run("after a restart too", func(t *testing.T) {
		d, busy := busyTakeoverDeck(t)
		busy.Store(503)
		d.refresh("stock-grant")
		d.tidal.take()
		d.restart()
		busy.Store(0)
		code, _ := d.refresh("stock-grant")
		d.want("first request after the restart", code, "POST stock-grant")
	})
}

// Another login stored meanwhile (the DJ paired again, or it was replaced): the grant in doubt is the older one now and
// is not sent.
func TestTidalBusyTakeoverEndsWithAnotherLogin(t *testing.T) {
	shortAskPauses(t)
	d, busy := busyTakeoverDeck(t)
	busy.Store(503)
	d.refresh("stock-grant")
	d.tidal.take()
	d.srv.Close()
	d.s.Close()
	if err := os.WriteFile(filepath.Join(d.dir, "tidal-auth.json"), []byte(`{"accessToken":"paired","refreshToken":"paired-grant"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d.start()
	busy.Store(0)
	d.tidal.grants["paired-grant"] = "access-9 paired-grant"
	d.refresh("stock-grant")
	for _, call := range d.tidal.take() {
		if call == "POST stock-grant" {
			t.Error("the older grant in doubt was sent over the new login")
		}
	}
}

// A real "no" is not tried again: neither at once, nor after the pause, nor after a restart.
func TestTidalRefusedTakeoverIsNotTriedAgain(t *testing.T) {
	for name, first := range map[string]int{"refused at once": 0, "refused after a busy answer": 503} {
		t.Run(name, func(t *testing.T) {
			shortAskPauses(t)
			d, busy := busyTakeoverDeck(t)
			d.tidal.grants = map[string]string{"grant-2": "access-2 grant-3"} // TIDAL says no to Engine's grant
			if first != 0 {
				busy.Store(int64(first))
				d.refresh("stock-grant")
				busy.Store(0)
				time.Sleep(200 * time.Millisecond)
			}
			d.refresh("stock-grant")
			d.tidal.take()
			time.Sleep(450 * time.Millisecond)
			for _, restart := range []bool{false, true} {
				if restart {
					d.restart()
				}
				d.refresh("stock-grant")
				for _, call := range d.tidal.take() {
					if call == "POST stock-grant" {
						t.Errorf("a refused grant was sent again (restart %v)", restart)
					}
				}
			}
		})
	}
}
