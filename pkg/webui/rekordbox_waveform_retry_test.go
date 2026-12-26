package webui

// "Sometimes it loads the waveforms and sometimes it doesn't" (#434, last report). A stand-in
// rekordbox computer that answers as 7.3 does, and can also drop a waveform request, not have
// analysed the track yet, be down for a while or be slow.

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

type slowRbxState struct {
	mu       sync.Mutex
	waveDrop bool          // every waveform request fails: a timeout or a dropped session
	drops    int           // only the next drops waveform requests fail
	down     bool          // grid and every analysis request fail
	hold     chan struct{} // closed to let a slow grid answer go
	held     chan struct{} // closed when a grid request started waiting
	once     sync.Once
}

func (p *slowRbxState) set(f func()) { p.mu.Lock(); defer p.mu.Unlock(); f() }

type slowRbxLink struct {
	analysedRbxLink
	p *slowRbxState
}

var errSlowRbx = errors.New("i/o timeout")

func (l slowRbxLink) wave(b []byte) ([]byte, error) {
	l.p.mu.Lock()
	defer l.p.mu.Unlock()
	if l.p.down || l.p.waveDrop {
		return nil, errSlowRbx
	}
	if l.p.drops > 0 {
		l.p.drops--
		return nil, errSlowRbx
	}
	return b, nil
}

func (l slowRbxLink) Analysis(id uint32, tag, file string) ([]byte, error) {
	switch tag {
	case "PWV7", "PWV5", "PWV4", "PWV3", "PWAV":
		return l.wave(nil) // status 50: 7.3 gives its waveforms only as a CDJ asks
	}
	l.p.mu.Lock()
	down := l.p.down
	l.p.mu.Unlock()
	if down {
		return nil, errSlowRbx
	}
	return l.analysedRbxLink.Analysis(id, tag, file)
}

func (l slowRbxLink) WaveformDetail(uint32) ([]byte, error) {
	return l.wave(rbxDetailReply(rbxWaveBytes(450)))
}
func (l slowRbxLink) WaveformPreview(uint32) ([]byte, error) { return l.wave(nil) }

func (l slowRbxLink) BeatGrid(id uint32) ([]byte, error) {
	l.p.mu.Lock()
	down, hold, held := l.p.down, l.p.hold, l.p.held
	l.p.mu.Unlock()
	if down {
		return nil, errSlowRbx
	}
	if hold != nil {
		l.p.once.Do(func() { close(held) })
		<-hold
	}
	return l.analysedRbxLink.BeatGrid(id)
}

// newSlowRbxEnv is a deck whose computer library is the stand-in: one FLAC on the mounted share.
func newSlowRbxEnv(t *testing.T) (*rbxEnv, *slowRbxState) {
	paths := map[uint32]string{1: "/Users/dj/Music/x.flac", 2: "/Users/dj/Music/y.flac"}
	e := newRbxEnv(t, paths)
	if err := os.WriteFile(filepath.Join(e.share, "x.flac"), flac48k(4096), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &slowRbxState{}
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) {
		return slowRbxLink{analysedRbxLink{fakeRbxLink{paths}}, p}, nil
	}
	old := rbxAnalysisDir
	rbxAnalysisDir = t.TempDir()
	t.Cleanup(func() { rbxAnalysisDir = old })
	t.Cleanup(rbxAnalysisJobs.Wait)
	return e, p
}

func rbxSlowLoad(t *testing.T, e *rbxEnv, id int64) {
	t.Helper()
	tidalGet(t, e.base, "/v1/tracks/"+strconv.FormatInt(id, 10)+"/playbackinfopostpaywall", 200, nil)
}

// rbxWantWaveform is what Engine's row is filled from when the load is answered.
func rbxWantWaveform(t *testing.T, id int64, when string) {
	t.Helper()
	b, err := os.ReadFile(rbxAnalysisPath(id))
	if err != nil {
		t.Fatalf("%s: no analysis for the deck: %v", when, err)
	}
	if p := rbxCachedPerformance(b); !p.Complete || len(p.Overview) == 0 {
		t.Fatalf("%s: analysis without a waveform (overview %d bytes, complete %t)", when, len(p.Overview), p.Complete)
	}
}

// The list's read lost its waveform answer: that must not become the track's analysis, which the
// deck's row would be filled from before the load and never again.
func TestRekordboxListReadThatLostTheWaveformIsNotKept(t *testing.T) {
	e, p := newSlowRbxEnv(t)
	p.set(func() { p.waveDrop = true })
	ids, _ := e.trackIDs(t, "Tracks")
	rbxAnalysisJobs.Wait()
	if b, err := os.ReadFile(rbxAnalysisPath(ids["First"])); err == nil && !rbxCachedPerformance(b).Complete {
		t.Fatal("the list read kept an analysis whose waveform request failed")
	}
	p.set(func() { p.waveDrop = false })
	rbxSlowLoad(t, e, ids["First"])
	rbxWantWaveform(t, ids["First"], "load after the computer answers again")
}

// The load's own read lost its waveform requests (the five tags and the two a CDJ makes): it is
// read once more, on a new session, before the deck is answered.
func TestRekordboxLoadTriesADroppedWaveformOnceMore(t *testing.T) {
	e, p := newSlowRbxEnv(t)
	ids, _ := e.trackIDs(t, "Tracks")
	rbxAnalysisJobs.Wait()
	id := ids["First"]
	os.Remove(rbxAnalysisPath(id)) // not read ahead
	os.Remove(rbxAnalysisPath(id) + ".perf")
	p.set(func() { p.drops = 7 })
	rbxSlowLoad(t, e, id)
	rbxWantWaveform(t, id, "load with one dropped read")
}

// The computer did not answer when the track was first loaded. The audio is on the deck by then,
// which must not stop the next load from reading the analysis.
func TestRekordboxLoadReadsTheAnalysisItNeverGot(t *testing.T) {
	e, p := newSlowRbxEnv(t)
	p.set(func() { p.down = true })
	ids, _ := e.trackIDs(t, "Tracks")
	rbxAnalysisJobs.Wait()
	rbxSlowLoad(t, e, ids["First"])
	rbxAnalysisJobs.Wait()
	p.set(func() { p.down = false })
	rbxSlowLoad(t, e, ids["First"])
	rbxWantWaveform(t, ids["First"], "second load")
}

// A slow computer: the first load's wait runs out, and the next load must not answer while that
// read is still on its way.
func TestRekordboxSecondLoadWaitsForTheReadStillRunning(t *testing.T) {
	e, p := newSlowRbxEnv(t)
	oldWait := rbxAnalysisWait
	t.Cleanup(func() { rbxAnalysisWait = oldWait })
	ids, _ := e.trackIDs(t, "Tracks")
	rbxAnalysisJobs.Wait()
	id := ids["First"]
	os.Remove(rbxAnalysisPath(id)) // the list's entry is gone (evicted, or the list was not read ahead)
	os.Remove(rbxAnalysisPath(id) + ".perf")
	p.set(func() { p.hold, p.held = make(chan struct{}), make(chan struct{}) })
	var release sync.Once
	let := func() { release.Do(func() { close(p.hold) }) }
	t.Cleanup(let)
	rbxAnalysisWait = 50 * time.Millisecond
	rbxSlowLoad(t, e, id)
	<-p.held
	rbxAnalysisWait = 10 * time.Second
	time.AfterFunc(300*time.Millisecond, let)
	rbxSlowLoad(t, e, id)
	rbxWantWaveform(t, id, "second load of a slow track")
}

// Two jobs for one track: the second must not report done while the first is still reading.
func TestRekordboxSecondAnalysisJobWaitsForTheFirst(t *testing.T) {
	e, _ := newSlowRbxEnv(t)
	g := e.s.tidal
	const id = 4242
	file := filepath.Join(e.share, "x.flac")
	rbxSession.Lock() // another read holds the computer's one session
	var unlock sync.Once
	free := func() { unlock.Do(rbxSession.Unlock) }
	t.Cleanup(free)
	job := func() <-chan struct{} {
		done := make(chan struct{})
		rbxAnalysisJobs.Add(1)
		go func() {
			defer close(done)
			g.rbxWriteAnalysis(id, "127.0.0.1", 1, "/Users/dj/Music/x.flac", file, false)
		}()
		return done
	}
	first := job()
	for i := 0; ; i++ {
		if _, running := rbxAnalysing.Load(int64(id)); running {
			break
		}
		if i == 500 {
			t.Fatal("the first job never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	second := job()
	select {
	case <-second:
		t.Fatal("the second job returned with nothing published: its load is answered without a waveform")
	case <-time.After(200 * time.Millisecond):
	}
	free()
	<-first
	<-second
	rbxWantWaveform(t, id, "after both jobs")
}

// A track of a player's USB loaded again later: the deck's row may still be empty, so the hook
// has to be let in again (its window closes two minutes after the last mark).
func TestRekordboxRepeatLoadFromAPlayerMarksTheDeckAsLoading(t *testing.T) {
	e, _ := newSlowRbxEnv(t)
	const id = 4343
	full := rbxEncodeAnalysis(enginedb.Performance{TrackData: []byte{1}, Overview: []byte{2}, Beats: []byte{3}, Complete: true})
	if err := os.WriteFile(rbxAnalysisPath(id), full, 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(e.share, "x.flac")
	ref := trackRef{track: providers.Track{ID: "rbx\x00127.0.0.1/3\x001", Provider: rekordboxScope}, file: file}
	got, err := e.s.tidal.rbxPrepare(context.Background(), id, ref)
	if err != nil || got.file != file {
		t.Fatalf("repeat load: %q %v", got.file, err)
	}
	if _, err := os.Stat(filepath.Join(rbxAnalysisDir, ".loading")); err != nil {
		t.Fatal("the hook is not told a Pro DJ Link track is loading")
	}
}
