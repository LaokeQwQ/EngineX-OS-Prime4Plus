//go:build linux

package webui

import (
	"encoding/json"
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A linked player plays on while its screen is held up by a long job (a load on its other deck). Its service has no word
// from the screen for over two seconds then and calls its decks stale, and the other player took that as "gone": the copy
// of a deck that played was unloaded and loaded again. Its Engine is a stand-in program here.
func TestShadowDeckStaysWhileItsScreenIsBusy(t *testing.T) {
	bin := copySleep(t, t.TempDir())
	programs := enginePrograms
	enginePrograms = []string{bin}
	t.Cleanup(func() { enginePrograms = programs })
	engine := startProgram(t, bin)
	time.Sleep(2500 * time.Millisecond) // it was there when the screen last spoke

	source := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer source.Close()
	other := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer other.Close()

	seq := int64(0)
	// screen: the source's screen last posted its deck 1, playing at positionMS, that long ago.
	screen := func(silent time.Duration, positionMS float64) {
		seq++
		source.shadow.mu.Lock()
		defer source.shadow.mu.Unlock()
		source.shadow.ownAt = time.Now().Add(-silent)
		source.shadow.own = []deckState{{Deck: 1, Key: "k", Link: "L", Ext: ".mp3", Playing: true, PositionMS: positionMS, At: source.shadow.ownAt.UnixMilli(), Seq: seq}}
	}
	// pull: the other player asks the source for its decks and takes the answer at that time of its own clock.
	pull := func(at time.Time) {
		t.Helper()
		rec := httptest.NewRecorder()
		source.peerDecksGet(rec, httptest.NewRequest("GET", "/peer/decks", nil))
		var body struct{ Decks []deckState }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Decks) != 1 {
			t.Fatalf("the source answered %q (%v)", rec.Body, err)
		}
		body.Decks[0].Sent = 0 // two clocks that are one here
		other.shadow.mu.Lock()
		other.shadow.peers["192.0.2.7"] = at
		other.shadow.takePeer("192.0.2.7", body.Decks, at)
		other.shadow.mu.Unlock()
	}
	lane := func(at time.Time) *deckState {
		other.shadow.mu.Lock()
		other.shadow.peers["192.0.2.7"] = at
		other.shadow.prunePeers(at)
		other.shadow.mu.Unlock()
		for _, d := range other.shadowComposeLegacy("24", at) {
			if d.Deck == 1 {
				return &d
			}
		}
		return nil
	}
	onLine := func(at time.Time, what string, wantMS float64) {
		t.Helper()
		d := lane(at)
		if d == nil || d.ID == "" || !d.Playing {
			t.Fatalf("%s: the lane of the deck that plays is gone: %+v", what, d)
		}
		if math.Abs(d.PositionMS-wantMS) > 100 {
			t.Errorf("%s: at %.0f ms, want %.0f", what, d.PositionMS, wantMS)
		}
	}

	start := time.Now()
	screen(0, 1000)
	pull(start)
	onLine(start, "at first", 1000)

	screen(2100*time.Millisecond, 1000)
	pull(start.Add(2300 * time.Millisecond))
	onLine(start.Add(2400*time.Millisecond), "screen silent for 2.1 s", 3400)
	onLine(start.Add(5900*time.Millisecond), "screen silent for 5.9 s", 6900)
	if d := lane(start.Add(6100 * time.Millisecond)); d != nil {
		t.Fatalf("no newer sample for six seconds, still shown: %+v", d)
	}

	// The screen is back: its own word counts again.
	back := start.Add(10 * time.Second)
	screen(0, 9000)
	pull(back)
	onLine(back, "screen back", 9000)

	// An Engine started after the last word is not the one that sent it: the lane goes at once.
	engine.Process.Kill()
	engine.Wait()
	screen(2100*time.Millisecond, 9000)
	startProgram(t, bin)
	pull(back.Add(2300 * time.Millisecond))
	if d := lane(back.Add(2300 * time.Millisecond)); d != nil {
		t.Fatalf("its Engine was started again: %+v", d)
	}
}

// A stopped Engine (Update mode, controller mode, Turn Off) sends nothing more: its lanes go at once, as before.
func TestShadowDeckGoesAtOnceWithItsEngine(t *testing.T) {
	programs := enginePrograms
	enginePrograms = []string{t.TempDir() + "/no-engine-here"}
	t.Cleanup(func() { enginePrograms = programs })
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	now := time.Now()
	s.shadow.mu.Lock()
	s.shadow.ownAt = now.Add(-3 * time.Second)
	s.shadow.own = []deckState{{Deck: 1, Key: "k", Link: "L", Playing: true, At: s.shadow.ownAt.UnixMilli()}}
	out := s.shadow.ownForPeer(now)
	s.shadow.mu.Unlock()
	wire, _ := json.Marshal(out)
	if len(out) != 1 || !out[0].Stale || strings.Contains(string(wire), `"busy"`) {
		t.Fatalf("no Engine runs: %s", wire)
	}
}
