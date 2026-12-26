package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// deckLoadLibraryAnalyzer is a library whose first track sees a deck load arrive while it is being analyzed.
type deckLoadLibraryAnalyzer struct {
	retryLibraryAnalyzer
	s        *Server
	prepares atomic.Int32
	blocked  atomic.Int64 // how long the throttle tick waited, in nanoseconds
}

func (l *deckLoadLibraryAnalyzer) PrepareExisting(ctx context.Context, path string, opts analyzer.Options) (*analyzer.PreparedAnalysis, error) {
	if l.prepares.Add(1) == 1 {
		// A deck load takes the analysis slot mid-track and holds it for 300 ms.
		l.s.analyzerDeckLoads.Add(1)
		time.AfterFunc(300*time.Millisecond, func() { l.s.analyzerDeckLoads.Add(-1) })
		start := time.Now()
		if err := opts.Ticker.Tick(); err != nil {
			return nil, err
		}
		l.blocked.Store(int64(time.Since(start)))
	}
	return l.retryLibraryAnalyzer.PrepareExisting(ctx, path, opts)
}

// Folder and playlist Analyze give way to a deck load: the job does not start a track while a load holds the
// analysis slot, and a track in progress pauses in its throttle tick. Both used to run beside the load on the same
// guarded core.
func TestLibraryAnalysisPausesWhileADeckLoadHoldsTheSlot(t *testing.T) {
	noOtherTestsDecks(t)
	root := t.TempDir()
	for _, name := range []string{"a.wav", "b.wav"} {
		p := filepath.Join(root, "Music", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fake := &deckLoadLibraryAnalyzer{retryLibraryAnalyzer: retryLibraryAnalyzer{root: root}}
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: fake})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	defer s.Close()
	fake.s = s

	// A deck load holds the slot when the job starts: no track is started until it is done.
	s.analyzerDeckLoads.Add(1)
	w := httptest.NewRecorder()
	s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString(`{"path":"`+filepath.Join(root, "Music")+`","force":true}`)))
	if w.Code != http.StatusAccepted {
		t.Fatalf("queue status=%d %s", w.Code, w.Body)
	}
	var queued libraryAnalyzeStatus
	if err := json.Unmarshal(w.Body.Bytes(), &queued); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if n := fake.prepares.Load(); n != 0 {
		t.Fatalf("the job analyzed %d track(s) while a deck load held the slot", n)
	}
	s.analyzerDeckLoads.Add(-1)

	deadline := time.Now().Add(10 * time.Second)
	for {
		st, ok := s.libraryAnalysis.get(queued.ID)
		if !ok {
			t.Fatal("job disappeared")
		}
		if st.State == "done" || st.State == "done-with-errors" || st.State == "error" || st.State == "canceled" {
			if st.State != "done" || st.Analyzed != 2 {
				t.Fatalf("status %+v", st)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job timeout: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The load that arrived mid-track paused the track in its throttle tick until the load was done.
	if b := time.Duration(fake.blocked.Load()); b < 250*time.Millisecond {
		t.Fatalf("the track in progress went on beside the deck load (its tick waited %v)", b)
	}
}
