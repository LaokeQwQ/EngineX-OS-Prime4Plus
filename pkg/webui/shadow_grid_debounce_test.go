package webui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the same accepted-packet -> Engine-mode compose -> real peer /perf
// path used by a linked receiver. The observation clock is injected by takePeer
// and compose; wall time is only a timeout for an actual HTTP/sidecar job.
type gridBurstFixture struct {
	t     *testing.T
	s     *Server
	local string
	now   time.Time
	hits  atomic.Int32
}

func gridBurst(t *testing.T) *gridBurstFixture {
	t.Helper()
	p := gridTestPerf(t, 128, 250, 0)
	body, err := perfFromBlobs(128, p.TrackData, p.Beats, p.Overview)
	if err != nil {
		t.Fatal(err)
	}
	// The native sidecar path remains covered by the existing #346 tests.
	f := &gridBurstFixture{t: t, now: time.Now(), local: filepath.Join(t.TempDir(), "copy.wav")}
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/peer/decks/1/perf" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("format") == "" {
			f.hits.Add(1)
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(src.Close)
	f.s = New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	t.Cleanup(f.s.Close)
	u, _ := url.Parse(src.URL)
	f.s.shadow.peerPort, _ = strconv.Atoi(u.Port())
	f.s.shadow.files["peer:track"] = f.local
	f.s.shadow.copyGridGens["peer:track"] = "disk"
	f.s.shadow.copyTrackIDs[f.local] = 1
	f.s.shadow.regridSockPath = "" // don't send a datagram to a host/deck service
	if err := os.WriteFile(f.local, []byte("copy"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_PROLINK_STATE", filepath.Join(t.TempDir(), "unused"))
	return f
}

func (f *gridBurstFixture) sample(key, gen string) {
	sh := f.s.shadow
	sh.mu.Lock()
	var rows []deckState
	if key != "" {
		rows = []deckState{{Deck: 1, Key: key, GridGen: gen, Link: "src"}}
	}
	sh.takePeer("127.0.0.1", rows, f.now)
	sh.mu.Unlock()
}
func (f *gridBurstFixture) advance(d time.Duration) { f.now = f.now.Add(d) }
func (f *gridBurstFixture) poll()                   { f.s.shadowComposeLegacy("24", f.now) }
func (f *gridBurstFixture) untouched() {
	f.t.Helper()
	sh := f.s.shadow
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if f.hits.Load() != 0 || sh.copyGridBusy["peer:track"] || sh.copyGridGens["peer:track"] != "disk" {
		f.t.Fatal("peer grid work dispatched before the current load/generation settled")
	}
}
func (f *gridBurstFixture) wantGen(gen string, hits int32) {
	f.t.Helper()
	sh := f.s.shadow
	deadline := time.After(4 * time.Second)
	for {
		sh.mu.Lock()
		got := sh.copyGridGens["peer:track"]
		ch := sh.notify
		sh.mu.Unlock()
		if got == gen {
			break
		}
		select {
		case <-ch:
		case <-deadline:
			f.t.Fatalf("wanted staged %q, got %q", gen, got)
		}
	}
	if b, err := os.ReadFile(f.local + ".perf.regrid"); err != nil || string(b) != gen {
		f.t.Fatalf("marker %q, %v; want %s", b, err, gen)
	}
	if n := f.hits.Load(); n != hits {
		f.t.Fatalf("got %d peer fetches, want %d", n, hits)
	}
}

func TestShadowGridDebounceBurstAndSingleEdit(t *testing.T) {
	f := gridBurst(t)
	const track = "track-00000001"
	for i := 0; i < 10; i++ {
		if i != 0 {
			f.advance(30 * time.Millisecond)
		}
		f.sample(track, fmt.Sprint(i))
		f.poll()
		f.untouched()
	}
	f.advance(349 * time.Millisecond)
	f.sample(track, "9") // same generation heartbeat must not postpone the edit
	f.poll()
	f.untouched()
	f.advance(time.Millisecond)
	f.poll() // no new packet needed at the deadline
	f.wantGen("9", 1)
	f.poll()
	f.advance(time.Second)
	f.sample(track, "single")
	f.poll()
	f.advance(350 * time.Millisecond)
	f.poll()
	f.wantGen("single", 2)
	f.poll()
}

func TestShadowGridDebounceCancel(t *testing.T) {
	for _, how := range []string{"reload", "unload", "stale", "revert", "close"} {
		t.Run(how, func(t *testing.T) {
			f := gridBurst(t)
			const track = "track-00000001"
			f.sample(track, "edit")
			f.poll()
			f.advance(100 * time.Millisecond)
			switch how {
			case "reload":
				f.sample("track-00000002", "edit") // same copy path & hash, new load
			case "unload":
				f.sample("", "")
			case "stale":
				f.advance(2 * time.Second)
				f.poll()
				f.sample(track, "edit")
			case "revert":
				f.sample(track, "disk")
			case "close":
				f.s.Close()
			}
			f.advance(250 * time.Millisecond)
			f.poll()
			f.untouched()
			if how == "reload" || how == "stale" {
				f.advance(100 * time.Millisecond)
				f.poll()
				f.wantGen("edit", 1)
			}
		})
	}
}
