package webui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestShadowPostsRecoverAfterClockRollback(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	s.shadow.beacon = false
	t.Cleanup(s.Close)
	s.shadow.ownPostAt = time.Now().Add(time.Minute).UnixMilli()
	for position := 1; position <= 2; position++ {
		s.decksPost(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/enginex/decks",
			strings.NewReader(fmt.Sprintf(`[{"deck":1,"positionMs":%d,"at":%d}]`, position, time.Now().UnixMilli()))))
		s.shadow.mu.Lock()
		own := append([]deckState(nil), s.shadow.own...)
		s.shadow.mu.Unlock()
		if len(own) != 1 || own[0].PositionMS != float64(position) {
			t.Fatalf("post %d after rollback was discarded: %+v", position, own)
		}
	}
}

func TestShadowFetchCleansExpiredCopiesBeforeENOSPC(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	t.Cleanup(s.Close)
	dir := s.shadowDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"old", "used", "busy"} {
		path := filepath.Join(dir, key+".mp3")
		for _, name := range []string{path, path + ".perf", path + ".perf.rgb"} {
			if err := os.WriteFile(name, []byte("copy"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		s.shadow.files[key], s.shadow.used[key] = path, time.Now().Add(-3*time.Minute)
	}
	s.shadow.used["used"], s.shadow.busy["busy"] = time.Now(), true
	done := make(chan bool, 1)
	s.shadow.mu.Lock()
	s.shadowFetch("new", func(context.Context, *shadowCopy) (string, error) {
		_, err := os.Stat(filepath.Join(dir, "old.mp3"))
		_, perfErr := os.Stat(filepath.Join(dir, "old.mp3.perf"))
		_, rgbErr := os.Stat(filepath.Join(dir, "old.mp3.perf.rgb"))
		done <- os.IsNotExist(err) && os.IsNotExist(perfErr) && os.IsNotExist(rgbErr)
		return "", syscall.ENOSPC
	})
	s.shadow.mu.Unlock()
	if !<-done {
		t.Error("expired copies still occupy space when the next download starts")
	}
	for _, key := range []string{"used", "busy"} {
		if _, err := os.Stat(filepath.Join(dir, key+".mp3")); err != nil {
			t.Errorf("protected copy %s: %v", key, err)
		}
	}
}

// Model a download that has been canceled but has not finished removing its
// staging file. Close must join it and reject another compose racing shutdown.
func TestShadowCloseJoinsCopyWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Server{closed: make(chan struct{}), shadow: newShadowState()}
		started := make(chan context.Context, 1)
		drain := make(chan struct{})
		s.shadow.mu.Lock()
		s.shadowFetch("active", func(ctx context.Context, _ *shadowCopy) (string, error) {
			started <- ctx
			<-drain
			return "", context.Canceled
		})
		s.shadow.mu.Unlock()
		ctx := <-started
		closed := make(chan struct{})
		go func() { s.Close(); close(closed) }()
		synctest.Wait()
		if ctx.Err() != context.Canceled {
			t.Errorf("Close did not cancel the active copy: %v", ctx.Err())
		}
		select {
		case <-closed:
			t.Error("Close returned while the worker still owned its staging file")
		default:
		}

		late := make(chan struct{})
		s.shadow.mu.Lock()
		s.shadowFetch("late", func(context.Context, *shadowCopy) (string, error) {
			close(late)
			return "", context.Canceled
		})
		s.shadow.mu.Unlock()
		synctest.Wait()
		select {
		case <-late:
			t.Error("shutdown admitted a new copy")
		default:
		}

		close(drain)
		<-closed
		s.shadow.mu.Lock()
		defer s.shadow.mu.Unlock()
		if len(s.shadow.busy) != 0 {
			t.Errorf("workers still own keys after Close: %v", s.shadow.busy)
		}
	})
}

func TestShadowCopyAudioLimit(t *testing.T) {
	for _, tc := range []struct {
		name      string
		body      string
		length    int64
		wantError bool
	}{
		{"known at limit", "12345678", 8, false},
		{"unknown at limit", "12345678", -1, false},
		{"known over limit", "123456789", 9, true},
		{"unknown over limit", "123456789", -1, true},
		{"unknown far over limit", strings.Repeat("x", 100), -1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dst bytes.Buffer
			resp := &http.Response{ContentLength: tc.length, Body: io.NopCloser(strings.NewReader(tc.body))}
			err := copyShadowAudio(&dst, resp, 8)
			if (err != nil) != tc.wantError {
				t.Fatalf("copy error: %v", err)
			}
			if dst.Len() > 9 || (!tc.wantError && dst.String() != tc.body) || (tc.length > 8 && dst.Len() != 0) {
				t.Fatalf("unexpected copy: %q", dst.String())
			}
		})
	}
}

func TestShadowPeerRejectsOversizedAudio(t *testing.T) {
	valid := validTestEXPF(128)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/peer/decks/2/perf" {
			_, _ = w.Write(valid)
			return
		}
		w.Header().Set("Content-Length", "1073741825")
		fmt.Fprint(w, "tiny")
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	t.Cleanup(s.Close)
	s.shadow.peerPort, err = strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	s.shadow.mu.Lock()
	s.shadowFetchPeer("oversize", peerDeck{deckState: deckState{Deck: 2, Key: "oversize", Ext: ".mp3"}, ip: u.Hostname()})
	s.shadow.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.shadow.mu.Lock()
		busy, published := s.shadow.busy["oversize"], s.shadow.files["oversize"] != ""
		s.shadow.mu.Unlock()
		if !busy {
			if published {
				t.Fatal("oversized audio was published as a successful copy")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("oversized audio was not rejected promptly")
		}
		time.Sleep(time.Millisecond)
	}
	if err := filepath.WalkDir(s.shadowDir(), func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			t.Errorf("failed copy left a file: %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Shutdown must be admission-atomic (#106): while Close has not yet shut the shadow
// gate (it waits for sh.mu), nobody may see s.closed closed, because work admitted
// after that signal is observable. Once Close has returned, nothing is admitted.
func TestShadowCloseShutsAdmissionBeforeSignal(t *testing.T) {
	local := filepath.Join(t.TempDir(), "cache-item")
	s := &Server{closed: make(chan struct{}), shadow: newShadowState()}
	done := make(chan struct{})
	s.shadow.mu.Lock()
	go func() { s.Close(); close(done) }()
	select {
	case <-s.closed:
		// Old order: the signal is visible while admission is still open.
		s.shadowFetch("late", func(context.Context, *shadowCopy) (string, error) { return "", context.Canceled })
		s.shadowNotifyPendingRegrid("lateGrid", local)
		t.Errorf("s.closed was signalled before the shadow gate closed: copy admitted=%t, regrid admitted=%t",
			s.shadow.busy["late"], s.shadow.copyTrackIDBusy[local])
	case <-time.After(300 * time.Millisecond):
	}
	s.shadow.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not finish")
	}
	s.shadow.mu.Lock()
	s.shadowFetch("after", func(context.Context, *shadowCopy) (string, error) { return "", context.Canceled })
	s.shadowNotifyPendingRegrid("afterGrid", local)
	admitted := s.shadow.busy["after"] || s.shadow.copyTrackIDBusy[local]
	s.shadow.mu.Unlock()
	if admitted {
		t.Error("work admitted after Close returned")
	}
}

// The cable of a linked player is out for three seconds and back (two real decks do this when a drive is plugged in):
// its deck stays in its slot, on the line it was on, so Engine here does not unload the copy. It is gone after six
// seconds, and at once when the player says goodbye, ejects, or its Engine stops.
func TestShadowDeckOutlivesAShortDropout(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	now := time.Now()
	take := func(at time.Time, decks ...deckState) {
		s.shadow.mu.Lock()
		s.shadow.peers["192.0.2.7"] = at
		s.shadow.takePeer("192.0.2.7", decks, at)
		s.shadow.mu.Unlock()
	}
	shown := func(at time.Time) *deckState {
		s.shadow.mu.Lock()
		s.shadow.prunePeers(at)
		s.shadow.mu.Unlock()
		for _, d := range s.shadowComposeLegacy("24", at) {
			if d.Deck == 1 {
				return &d
			}
		}
		return nil
	}
	playing := deckState{Deck: 1, Key: "k", Link: "L", Ext: ".mp3", Playing: true, PositionMS: 1000, Pitch: 4, Seq: 1}
	take(now, playing)
	for _, silent := range []time.Duration{time.Second, 3 * time.Second, 5500 * time.Millisecond} {
		d := shown(now.Add(silent))
		if d == nil || !d.Playing || d.ID == "" {
			t.Fatalf("silent for %v: %+v", silent, d)
		}
		if want := 1000 + float64(silent.Milliseconds())*1.04; math.Abs(d.PositionMS-want) > 2 {
			t.Errorf("silent for %v: at %.0f ms, want %.0f", silent, d.PositionMS, want)
		}
	}
	// Back after five seconds: the same deck, and nobody noticed.
	playing.Seq, playing.PositionMS = 2, 1000+5000*1.04
	take(now.Add(5*time.Second), playing)
	if d := shown(now.Add(10 * time.Second)); d == nil {
		t.Fatal("back after 5 s, then dropped")
	}
	if d := shown(now.Add(11100 * time.Millisecond)); d != nil {
		t.Fatalf("still shown six seconds after its last word: %+v", d)
	}
	later := now.Add(20 * time.Second)
	take(later, playing)
	playing.Seq, playing.Stale = 3, true // its Engine stopped, stream-sync there lives on
	take(later.Add(time.Second), playing)
	if d := shown(later.Add(time.Second)); d != nil {
		t.Fatalf("its Engine stopped: %+v", d)
	}
	playing.Seq, playing.Stale = 4, false
	take(later.Add(2*time.Second), playing)
	take(later.Add(3 * time.Second)) // goodbye
	if d := shown(later.Add(3 * time.Second)); d != nil {
		t.Fatalf("after a goodbye: %+v", d)
	}
}

// A player that lost the other, or has just started, looks for it twice a second; one that is used alone does not.
func TestShadowSearchesForALostPlayer(t *testing.T) {
	sh := newShadowState()
	now := time.Now()
	sh.aloneAt = now
	if !sh.searching(now.Add(time.Minute)) || sh.searching(now.Add(11*time.Minute)) {
		t.Fatal("after its start")
	}
	sh.peers["192.0.2.7"] = now.Add(time.Hour)
	if sh.searching(now.Add(time.Hour)) {
		t.Fatal("searching for a player it has")
	}
	sh.mu.Lock()
	sh.prunePeers(now.Add(time.Hour + 7*time.Second))
	sh.mu.Unlock()
	if !sh.searching(now.Add(time.Hour+8*time.Second)) || sh.searching(now.Add(time.Hour+11*time.Minute)) {
		t.Fatal("after it lost the other player")
	}
}
