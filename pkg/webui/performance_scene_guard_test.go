package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sceneGuardFixture(t *testing.T, heartbeat string, decks ...deckState) *Server {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "audio-activity")
	if heartbeat != "" {
		if err := os.WriteFile(path, []byte(heartbeat+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{
		cfg:     Config{UIDir: dir},
		shadow:  &shadowState{own: decks, ownAt: time.Now()},
		reclaim: &memReclaimer{audioActivityPath: path},
	}
	s.embeddedProlinkManaged.Store(true) // never read the host's live Pro Link snapshot
	return s
}

func checkSceneGuard(t *testing.T, s *Server, method, path, board, body string, want int) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	ok := s.guardPerformanceSceneForBoard(w, r, board)
	// Success must leave the response untouched for uiUpdate. Failure must reply.
	allow := want == http.StatusOK
	if ok != allow || w.Code != want || (w.Body.Len() == 0) != allow {
		t.Errorf("%s %s (%s, body %q): allow=%v, HTTP %d, want %d: %s", method, path, board, body, ok, w.Code, want, w.Body.String())
	}
}

func TestPerformanceSceneIdleGate(t *testing.T) {
	for _, tc := range []struct {
		name, heartbeat string
		decks           []deckState
		allow           bool
	}{
		{"unknown", "", nil, false},
		{"malformed", "busy=0\nbusy=1", nil, false},
		{"heartbeat only", "busy=0", nil, true},
		{"QML only", "", []deckState{{Deck: 1}}, true},
		{"audible", "busy=1", []deckState{{Deck: 1}}, false},
		{"playing", "busy=0", []deckState{{Deck: 1}, {Deck: 4, Playing: true}}, false},
		{"cue", "busy=0", []deckState{{Deck: 2, Cue: true}}, false},
		{"scratch", "busy=0", []deckState{{Deck: 3, Scratch: true}}, false},
		{"loading", "busy=0", []deckState{{Deck: 1, Loading: true}}, false},
		{"song loading", "busy=0", []deckState{{Deck: 1, SongLoading: true}}, false},
		{"stale", "busy=0", []deckState{{Deck: 1}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sceneGuardFixture(t, tc.heartbeat, tc.decks...)
			if tc.name == "stale" {
				old := time.Now().Add(-time.Hour)
				s.shadow.ownAt = old
				if err := os.Chtimes(s.reclaim.audioActivityPath, old, old); err != nil {
					t.Fatal(err)
				}
			}
			want := http.StatusConflict
			if tc.allow {
				want = http.StatusOK
			}
			checkSceneGuard(t, s, "POST", "/api/ui?applyScene=1&keyPlayHold=0", "PRIME4PLUS", "", want)
		})
	}
}

// Inject a PLAY at uiUpdate's first cancellation checkpoint under uiMu.
// No sleeps, scheduler races or hook in the production settings path.
type scenePlayDuringWrite struct {
	context.Context
	s       *Server
	started bool
}

func (c *scenePlayDuringWrite) Err() error {
	if !c.started {
		c.s.shadow.mu.Lock()
		c.s.shadow.own[0].Playing = true
		c.s.shadow.ownAt = time.Now()
		c.s.shadow.mu.Unlock()
		c.started = true
	}
	return c.Context.Err()
}

func TestPerformanceSceneRechecksBeforeSave(t *testing.T) {
	bjBoard(t, "jc11s")
	s := sceneGuardFixture(t, "busy=0", deckState{Deck: 1})
	r := httptest.NewRequest(http.MethodPost, "/api/ui?applyScene=1&keyPlayHold=1", nil)
	ctx := &scenePlayDuringWrite{Context: r.Context(), s: s}
	w := httptest.NewRecorder()
	s.uiUpdate(w, r.WithContext(ctx))
	if !ctx.started || w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), errPerformanceBusy.Error()) || s.loadUI().KeyPlayHold {
		t.Fatalf("started=%t HTTP %d: %s", ctx.started, w.Code, w.Body.String())
	}
}

func TestPerformanceSceneRequestScope(t *testing.T) {
	s := sceneGuardFixture(t, "busy=0")
	const route = "/api/ui?applyScene=1"
	const valid = route + "&keyPlayHold=0"
	pads := strings.Repeat("CUE1,", 15) + "CUE8"
	full := valid + "&keyPlayScale=minor&keyPlayGlide=short&keyPlayVocal=0&buildCurve=early&buildSpace=1" +
		"&wordPitch=-5&wordDecay=1&relayLatch=0&dropGuide=0&vocalRadar=1&guideA=1&guideB=4&guideCueA=1&guideCueB=8" +
		"&radarBars=16&keyShiftPads=1&keyShiftCue=8&customPadsSplit=1&padModeSlots=Default,CUES,ROLL,CUSTOM&customPads=" + pads
	checkSceneGuard(t, s, "POST", full, "PRIME4PLUS", "", http.StatusOK)
	checkSceneGuard(t, s, "GET", valid, "PRIME4PLUS", "", http.StatusBadRequest)
	checkSceneGuard(t, s, "POST", valid, "PRIME4", "", http.StatusForbidden)
	checkSceneGuard(t, s, "POST", "/other?applyScene=1&keyPlayHold=0", "PRIME4PLUS", "", http.StatusBadRequest)
	checkSceneGuard(t, s, "POST", valid, "PRIME4PLUS", "{\"restart\":1}", http.StatusBadRequest)
	for _, path := range []string{
		route, "/api/ui?applyScene=0&keyPlayHold=1", valid + "&applyScene=1", valid + "&keyPlayHold=0",
		valid + strings.Repeat("&", 4096), valid + "&bad=%zz", valid + "&restart=1", valid + "&unknown=0", valid + "&performanceMode=high",
		route + "&keyPlayHold=true", valid + "&keyPlayScale=other", valid + "&wordPitch=1", valid + "&radarBars=12",
		valid + "&guideA=1", valid + "&guideB=1", valid + "&guideA=3&guideB=3", valid + "&guideA=0&guideB=4",
		valid + "&guideCueA=9", valid + "&keyShiftCue=9", valid + "&customPads=CUE1",
		valid + "&customPads=" + strings.Replace(pads, "CUE8", "OTHER", 1), valid + "&padModeSlots=ROLL",
	} {
		checkSceneGuard(t, s, "POST", path, "PRIME4PLUS", "", http.StatusBadRequest)
	}
}

func TestPerformanceScenesConsole(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js not installed")
	}
	if out, err := exec.Command(node, "performance_scenes_test.js").CombinedOutput(); err != nil {
		t.Fatalf("performance_scenes_test.js: %v\n%s", err, out)
	}
}
