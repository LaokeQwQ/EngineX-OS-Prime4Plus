package webui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// No workers: drive the clock and consume the buffered wake synchronously.
func schedulerPlaybackFixture(t testing.TB) *Server {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ENGINEX_PROLINK_STATE", filepath.Join(dir, "live.json"))
	t.Setenv("ENGINEX_GUARD_RUN_DIR", t.TempDir())
	s := &Server{
		cfg:     Config{StateDir: dir, UIDir: t.TempDir(), MediaRoot: t.TempDir()},
		shadow:  &shadowState{},
		remote:  &remoteLoader{},
		reclaim: &memReclaimer{audioActivityPath: filepath.Join(dir, "audio")},
	}
	s.sched = newAutoScheduler(s)
	s.sched.runDir, s.sched.procStatPath, s.sched.uiActivityPath = dir, filepath.Join(dir, "stat"), ""
	return s
}

func writeSchedFixture(t testing.TB, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSchedulerPlaybackSourcePriority(t *testing.T) {
	s := schedulerPlaybackFixture(t)
	now := time.Now()
	check := func(count int, idle bool) {
		t.Helper()
		for _, watch := range []*autoScheduler{nil, s.sched} {
			if got, ok := s.samplePlayback(now, watch); got != count || ok != idle {
				t.Fatalf("scheduler=%t got playing=%d idle=%v, want %d/%v", watch != nil, got, ok, count, idle)
			}
		}
	}
	check(0, false) // neither source
	s.shadow.ownAt, s.shadow.clockAt, s.remote.stateAt = now, now, now
	s.shadow.own = []deckState{{Deck: 1, Playing: true}, {Deck: 2, Cue: true}}
	s.shadow.clockDecks = []deckState{{Deck: 2, Playing: true}, {Deck: 3, Playing: true}}
	s.remote.decks = []remoteDeck{{Deck: 1, Playing: true}, {Deck: 4, Playing: true}}
	s.shadow.peerDecks = map[int]peerDeck{1: {at: now, deckState: deckState{Cue: true}}}
	writeSchedFixture(t, s.audioActivityPath(), "busy=1\n")
	check(4, false) // deduplicate across the three local feeds, not "first match wins"
	s.remote.stateAt = now.Add(-playingDeckFreshness - time.Second)
	check(3, false)
	s.shadow.own, s.shadow.clockDecks = nil, nil
	writeSchedFixture(t, s.audioActivityPath(), "busy=0\n")
	check(1, false) // peer cue overrides a clean local heartbeat
	s.shadow.peerDecks = nil
	check(0, true)
	for _, d := range []deckState{{Deck: 1, Scratch: true}, {Deck: 1, SongLoading: true}, {Deck: 1, Loading: true}} {
		s.shadow.clockDecks = []deckState{d}
		check(0, false) // conservative quota, without inventing a playing deck
	}
	s.shadow.clockDecks = []deckState{{Deck: 1}}
	writeSchedFixture(t, s.audioActivityPath(), "busy=1\n")
	check(1, false)
	writeSchedFixture(t, s.audioActivityPath(), "busy=0\n")
	link := prolink.Device{Name: "CDJ-3000", Number: 2, LastSeen: now, PlayState1: cdjCuePlay}
	data, err := json.Marshal(prolink.Snapshot{Devices: []prolink.Device{link}})
	if err != nil {
		t.Fatal(err)
	}
	writeSchedFixture(t, liveProlinkStatePath(), string(data))
	check(1, false) // a local idle report never bypasses the external players
	now = now.Add(3 * time.Second)
	check(0, true)
	now = now.Add(audioActivityFreshness + time.Second)
	check(0, false) // no cached idle verdict
}

func TestAutoSchedulerForegroundWake(t *testing.T) {
	s := schedulerPlaybackFixture(t)
	t.Cleanup(bridge.SetPriorityDirForTest(t.TempDir()))
	m := newMockThermalSys(t, true)
	m.setTemps(t, 52000, 48000)
	s.fan = newFanController(m.root, nil)
	sc := s.sched
	now := time.Now()
	sc.now = func() time.Time { return now }
	report := func(d deckState) {
		s.shadow.own, s.shadow.ownAt = []deckState{d}, time.Now()
		s.noteDeckPriority(s.shadow.own, s.shadow.ownAt)
	}
	step := func(tier string, quota int) {
		t.Helper()
		sc.step()
		if got, pct, _ := sc.snapshot("balanced", true, false); got != tier || pct != quota {
			t.Fatalf("tier/quota=%s/%d want %s/%d", got, pct, tier, quota)
		}
	}
	writeSchedFixture(t, sc.procStatPath, "cpu 100 0 0 900\n")
	report(deckState{Deck: 1})
	step("idle", 75)
	// A single busy tick between two wakes used to grant a five-second boost.
	now = now.Add(time.Millisecond)
	writeSchedFixture(t, sc.procStatPath, "cpu 101 0 0 900\n")
	for _, d := range []deckState{{Deck: 1, Playing: true}, {Deck: 1, Cue: true}, {Deck: 1, Scratch: true}, {Deck: 1, SongLoading: true}} {
		for range 8 {
			report(d)
		}
		if len(sc.wake) != 1 {
			t.Fatal("missing foreground wake")
		}
		<-sc.wake
		step("active", 30)
		report(d)
		if len(sc.wake) != 0 {
			t.Fatal("steady foreground requested another scheduler pass")
		}
		m.setTemps(t, 86000, 48000)
		step("thermal", 30) // never debounce thermal protection with the CPU sample
		m.setTemps(t, 52000, 48000)
		report(deckState{Deck: 1})
		step("idle", 75)
	}
	now = now.Add(schedCPUMinWindow)
	writeSchedFixture(t, sc.procStatPath, "cpu 165 0 0 935\n")
	step("boost", 60) // exactly 65% across the original full window
	until := sc.boostUntil
	now = now.Add(time.Millisecond)
	step("boost", 60)
	if sc.boostUntil != until {
		t.Fatal("duplicate wake extended high-CPU boost")
	}
}

func TestSchedulerCPURejectsDiscontinuities(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stat")
	var prev schedCPUSample
	now := time.Now()
	check := func(line string, want int, measured bool) {
		t.Helper()
		writeSchedFixture(t, path, "cpu "+line+"\n")
		next, ok := prev.sample(path, now)
		if ok != measured || next.pct != want {
			t.Fatalf("%s: %d/%v want %d/%v", line, next.pct, ok, want, measured)
		}
		prev = next
		now = now.Add(schedCPUMinWindow)
	}
	check("100 0 0 900", 0, false) // baseline
	check("101 0 0 900", 0, false) // one tick is not a meaningful sample
	check("180 0 0 890", 0, false) // idle counter regressed
	check("190 0 0 980", 10, true) // rebased immediately
	check("1 0 0 9", 0, false)
	check("14 0 0 16", 65, true)
	check("bad", 0, false)
	check("999 0 0 16", 0, false) // no delta across a read failure
}

// Same four playing decks, a fresh heartbeat and both Pro Link files. The
// eager baseline completes the two probes the old path performed even when
// numbered local reports had already established the exact result.
func BenchmarkSchedulerPlayback(b *testing.B) {
	s := schedulerPlaybackFixture(b)
	now := time.Now()
	s.shadow.ownAt = now
	var devices []prolink.Device
	for i := 1; i <= 4; i++ {
		s.shadow.own = append(s.shadow.own, deckState{Deck: i, Playing: true})
		devices = append(devices, prolink.Device{Name: "CDJ-3000", Number: byte(i), LastSeen: now, Playing: true})
	}
	raw, err := json.Marshal(prolink.Snapshot{Devices: devices})
	if err != nil {
		b.Fatal(err)
	}
	writeSchedFixture(b, liveProlinkStatePath(), string(raw))
	writeSchedFixture(b, filepath.Join(s.cfg.StateDir, "prolink.json"), string(raw))
	writeSchedFixture(b, s.audioActivityPath(), "busy=1\n")
	for _, name := range []string{"allSources", "localFirst"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				count, idle := s.samplePlayback(now, s.sched)
				if name == "allSources" {
					s.prolinkPlaybackBusy(now)
					readAudioActivity(s.audioActivityPath(), now)
				}
				if count != 4 || idle {
					b.Fatal("wrong playback state")
				}
			}
		})
	}
}

func BenchmarkSchedulerCPUWake(b *testing.B) {
	path := filepath.Join(b.TempDir(), "stat")
	writeSchedFixture(b, path, "cpu 100 0 0 900\ncpu0 25 0 0 225\n")
	b.Run("everyWake", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			readProcStatCPUCounters(path)
		}
	})
	b.Run("windowed", func(b *testing.B) {
		var prev schedCPUSample
		now := time.Now()
		b.ReportAllocs()
		for b.Loop() {
			prev, _ = prev.sample(path, now)
			now = now.Add(10 * time.Millisecond)
		}
	})
}
