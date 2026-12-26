package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

type ssRig struct {
	s     *Server
	calls atomic.Int32
	// done is signalled after every finished scan.
	done chan struct{}

	mu    sync.Mutex
	files []stems.StemFileInfo
	err   error
	sig   string
	now   time.Time
	gate  chan struct{} // when non-nil the scan waits for it to close
}

func newSSRig(t *testing.T) *ssRig {
	t.Helper()
	g := &ssRig{done: make(chan struct{}, 16), sig: "a", now: time.Unix(1_000_000, 0)}
	g.files = []stems.StemFileInfo{{LibraryUUID: "AAAA-1", TrackID: 7, Engine: stems.EngineHTDemucs}}
	s := New(Config{AccessToken: smToken, MediaRoot: t.TempDir(), StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	t.Cleanup(func() { s.Close() })
	g.s = s
	s.stemsSrc.scan = func(ctx context.Context) ([]stems.StemFileInfo, error) {
		g.calls.Add(1)
		g.mu.Lock()
		gate, files, err := g.gate, g.files, g.err
		g.mu.Unlock()
		if gate != nil {
			<-gate
		}
		defer func() { g.done <- struct{}{} }()
		return files, err
	}
	s.stemsSrc.sig = func() string { g.mu.Lock(); defer g.mu.Unlock(); return g.sig }
	s.stemsSrc.now = func() time.Time { g.mu.Lock(); defer g.mu.Unlock(); return g.now }
	return g
}

func (g *ssRig) set(f func()) { g.mu.Lock(); f(); g.mu.Unlock() }

func (g *ssRig) waitScan(t *testing.T) {
	t.Helper()
	select {
	case <-g.done:
	case <-time.After(5 * time.Second):
		t.Fatal("scan did not finish")
	}
	// finish() runs right after the signal; wait until the scan flag clears.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		g.s.stemsSrc.mu.Lock()
		busy := g.s.stemsSrc.scanning
		g.s.stemsSrc.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("scan flag never cleared")
}

type ssResp struct {
	Version   int                          `json:"version"`
	Ready     bool                         `json:"ready"`
	Libraries map[string]map[string]string `json:"libraries"`
}

func (g *ssRig) get(t *testing.T, since string) (int, ssResp) {
	t.Helper()
	path := "/v1/enginex/stems/sources"
	if since != "" {
		path += "?since=" + since
	}
	w := httptest.NewRecorder()
	g.s.ServeHTTP(w, smReq("GET", path, "", ""))
	var r ssResp
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
			t.Fatalf("bad json %q: %v", w.Body.String(), err)
		}
	} else if w.Code == 204 && w.Body.Len() != 0 {
		t.Fatalf("204 with body %q", w.Body.String())
	}
	return w.Code, r
}

func TestStemsSourcesFirstRequestNotReadyOneScan(t *testing.T) {
	g := newSSRig(t)
	gate := make(chan struct{})
	g.set(func() { g.gate = gate })
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, r := g.get(t, "")
			if code != 200 || r.Ready || r.Version != 0 || len(r.Libraries) != 0 {
				t.Errorf("first response = %d %+v", code, r)
			}
		}()
	}
	wg.Wait()
	close(gate)
	g.waitScan(t)
	if n := g.calls.Load(); n != 1 {
		t.Fatalf("scans = %d, want 1", n)
	}
	code, r := g.get(t, "")
	if code != 200 || !r.Ready || r.Version != 1 || r.Libraries["aaaa-1"]["7"] != "htdemucs" {
		t.Fatalf("after scan = %d %+v", code, r)
	}
	if code, _ := g.get(t, "1"); code != 204 {
		t.Fatalf("since=1 = %d, want 204", code)
	}
	if code, _ := g.get(t, "0"); code != 200 {
		t.Fatalf("since=0 = %d, want 200", code)
	}
	if n := g.calls.Load(); n != 1 {
		t.Fatalf("same signature rescanned: %d", n)
	}
}

func TestStemsSourcesRescanPolicy(t *testing.T) {
	g := newSSRig(t)
	g.get(t, "")
	g.waitScan(t)
	// Changed signature inside the 15 s gap: no scan yet.
	g.set(func() { g.sig = "b"; g.now = g.now.Add(14 * time.Second) })
	g.get(t, "")
	if n := g.calls.Load(); n != 1 {
		t.Fatalf("rescanned inside the gap: %d", n)
	}
	// After the gap: rescan; identical result keeps version 1.
	g.set(func() { g.now = g.now.Add(2 * time.Second) })
	g.get(t, "")
	g.waitScan(t)
	if n := g.calls.Load(); n != 2 {
		t.Fatalf("scans = %d, want 2", n)
	}
	if code, r := g.get(t, "1"); code != 204 {
		t.Fatalf("identical result: %d %+v, want 204", code, r)
	}
	// Different result bumps the version.
	g.set(func() {
		g.sig = "c"
		g.now = g.now.Add(time.Minute)
		g.files = []stems.StemFileInfo{{LibraryUUID: "aaaa-1", TrackID: 7, Engine: stems.EngineOfficial}}
	})
	g.get(t, "1")
	g.waitScan(t)
	code, r := g.get(t, "1")
	if code != 200 || r.Version != 2 || r.Libraries["aaaa-1"]["7"] != "engine" {
		t.Fatalf("changed result = %d %+v", code, r)
	}
	if code, _ := g.get(t, "2"); code != 204 {
		t.Fatalf("since=2 = %d, want 204", code)
	}
}

func TestStemsSourcesChangeDuringScanTriggersAnother(t *testing.T) {
	g := newSSRig(t)
	gate := make(chan struct{})
	g.set(func() { g.gate = gate })
	g.get(t, "")
	g.set(func() { g.sig = "b"; g.now = g.now.Add(time.Minute) })
	g.get(t, "") // scan running: no second scan
	close(gate)
	g.waitScan(t)
	g.get(t, "") // built from sig "a", current is "b"
	g.waitScan(t)
	if n := g.calls.Load(); n != 2 {
		t.Fatalf("scans = %d, want 2", n)
	}
}

func TestStemsSourcesFiltersRows(t *testing.T) {
	g := newSSRig(t)
	g.set(func() {
		g.files = []stems.StemFileInfo{
			{LibraryUUID: "ABCD-EF", TrackID: 1, Engine: stems.EngineHTDemucs, Model: "ft"},
			{LibraryUUID: "twin", TrackID: 2, Engine: stems.EngineHPSS, BlockedReason: stems.BlockedTwinLibrary},
			{LibraryUUID: "linked", TrackID: 3, Engine: stems.EngineHPSS, BlockedReason: stems.BlockedLinkedDatabase},
			{LibraryUUID: "abcd-ef", TrackID: 4, Engine: "mystery"},
			{LibraryUUID: "abcd-ef", TrackID: 0, Engine: stems.EngineStock},
			{LibraryUUID: "", TrackID: 5, Engine: stems.EngineStock},
			{LibraryUUID: "abcd-ef", TrackID: 6, Engine: stems.EngineDesktop},
		}
	})
	g.get(t, "")
	g.waitScan(t)
	_, r := g.get(t, "")
	want := map[string]map[string]string{"abcd-ef": {"1": "htdemucs:ft", "6": "desktop"}}
	if len(r.Libraries) != 1 || len(r.Libraries["abcd-ef"]) != 2 || r.Libraries["abcd-ef"]["1"] != "htdemucs:ft" || r.Libraries["abcd-ef"]["6"] != "desktop" {
		t.Fatalf("libraries = %v, want %v", r.Libraries, want)
	}
}

func TestStemsSourcesFailedOrEmptyScanKeepsCache(t *testing.T) {
	g := newSSRig(t)
	g.get(t, "")
	g.waitScan(t)
	g.set(func() { g.sig = "b"; g.now = g.now.Add(time.Minute); g.err = errors.New("db busy") })
	g.get(t, "")
	g.waitScan(t)
	_, r := g.get(t, "")
	if !r.Ready || r.Version != 1 || r.Libraries["aaaa-1"]["7"] != "htdemucs" {
		t.Fatalf("after error = %+v", r)
	}
	g.set(func() { g.now = g.now.Add(time.Minute); g.err = nil; g.files = nil })
	g.get(t, "")
	g.waitScan(t)
	_, r = g.get(t, "")
	if r.Version != 1 || r.Libraries["aaaa-1"]["7"] != "htdemucs" {
		t.Fatalf("after empty scan = %+v", r)
	}
	// The empty answer is not retried every 15 s while nothing changes on the drives: a deck without any Stems must not
	// rescan all its libraries at every poll.
	calls := g.calls.Load()
	for i := 0; i < 4; i++ {
		g.set(func() { g.now = g.now.Add(time.Minute) })
		g.get(t, "")
	}
	time.Sleep(20 * time.Millisecond)
	if got := g.calls.Load(); got != calls {
		t.Fatalf("empty scan rescanned %d more times with an unchanged signature", got-calls)
	}
	// A real change of the Stems folders (a render finished) scans again and replaces the labels.
	g.set(func() {
		g.sig = "c"
		g.files = []stems.StemFileInfo{{LibraryUUID: "AAAA-1", TrackID: 7, Engine: stems.EngineHPSS}}
	})
	g.get(t, "")
	g.waitScan(t)
	_, r = g.get(t, "")
	if r.Version != 2 || r.Libraries["aaaa-1"]["7"] != "hpss" {
		t.Fatalf("after the change = %+v", r)
	}
}

func TestStemsSourcesFirstEmptyScanIsReady(t *testing.T) {
	g := newSSRig(t)
	g.set(func() { g.files = nil })
	g.get(t, "")
	g.waitScan(t)
	code, r := g.get(t, "")
	if code != 200 || !r.Ready || r.Version != 1 || len(r.Libraries) != 0 {
		t.Fatalf("empty first scan = %d %+v", code, r)
	}
	if code, _ := g.get(t, "1"); code != 204 {
		t.Fatalf("since=1 = %d, want 204", code)
	}
}

func TestStemsSourcesRefusesCrossOriginAndNonLoopback(t *testing.T) {
	g := newSSRig(t)
	w := httptest.NewRecorder()
	g.s.ServeHTTP(w, smReq("GET", "/v1/enginex/stems/sources", "", "https://other.example"))
	if w.Code != 403 {
		t.Fatalf("cross-origin = %d, want 403", w.Code)
	}
	req := smReq("GET", "/v1/enginex/stems/sources", "", "")
	req.RemoteAddr = "192.168.1.50:5555"
	w = httptest.NewRecorder()
	g.s.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("non-loopback = %d, want 403", w.Code)
	}
	req = smReq("GET", "/v1/enginex/stems/sources", "", "")
	req.Header.Set("Cf-Connecting-Ip", "203.0.113.9")
	w = httptest.NewRecorder()
	g.s.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("relayed = %d, want 403", w.Code)
	}
	if n := g.calls.Load(); n != 0 {
		t.Fatalf("refused requests started %d scans", n)
	}
}
