package webui

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// tgWAV is a 16 bit stereo WAV of l and r at 44.1 kHz.
func tgWAV(l, r []float32) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+4*len(l)))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(2), uint32(44100), uint32(44100 * 4), uint16(4), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(4*len(l)))
	for i := range l {
		binary.Write(&b, binary.LittleEndian, [2]int16{int16(math.Round(float64(l[i]) * 32767)), int16(math.Round(float64(r[i]) * 32767))})
	}
	return b.Bytes()
}

// tgTone is seconds of a 1 kHz cosine at dbfs; anti makes the right channel its opposite.
func tgTone(dbfs, seconds float64, anti bool) []byte {
	n := int(seconds * 44100)
	l, r := make([]float32, n), make([]float32, n)
	amp := math.Pow(10, dbfs/20)
	for i := range l {
		l[i] = float32(amp * math.Cos(2*math.Pi*1000*float64(i)/44100))
		r[i] = l[i]
		if anti {
			r[i] = -l[i]
		}
	}
	return tgWAV(l, r)
}

const tgLibUUID = "76f8d2b9-2253-48ec-9cc7-77b1b5a53b4a"

// tgFix is a server with one library on a drive. Tracks (Track.path relative to "Engine Library"):
//
//	1 Music/anti.wav       opposite-phase pair at -20 dBFS: BS.1770 stereo -20.0 LUFS, the mono mix is silent; has an overview
//	2 Music/pair.wav       the same tone in both channels at -26 dBFS: -26.0 LUFS; has an overview
//	3 Music/broken.wav     not audio
//	4 Music/missing.wav    no such file
//	5 streaming://tidal/9  a streaming row
//	6 ../../outside.wav    a path out of the drive (the file exists)
//	7 Music/link.wav       a symlink to a file out of the drive
type tgFix struct {
	srv    *httptest.Server
	s      *Server
	media  string
	vol    string
	drive  string // the file of track 1
	outLoc string
	calls  atomic.Int32
	// gate holds every job in waitIdle while it is set (busy reports it).
	gate    atomic.Bool
	playing atomic.Bool
	loading atomic.Bool
	doneCh  chan trackGainKey
	failCh  chan trackGainKey
	clock   *tgClock
}

type tgClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *tgClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *tgClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func tgResetState() {
	trackGainState.Lock()
	trackGainState.f = nil
	trackGainState.loud = [4]*analyzer.TrackLoudness{}
	trackGainState.key = [4]trackGainKey{}
	trackGainState.line = [4]bool{}
	trackGainState.play = [4]int{}
	trackGainState.playAt = [4]time.Time{}
	trackGainState.stopAt = [4]time.Time{}
	trackGainState.measure = [4]trackGainMeasure{}
	trackGainState.held = [4]*analyzer.TrackLoudness{}
	trackGainState.feedAt = [4]time.Time{}
	trackGainState.Unlock()
}

func newTgFix(t *testing.T, measure func(string, analyzer.Ticker) (analyzer.FileLoudness, error)) *tgFix {
	t.Helper()
	noOtherTestsDecks(t)
	f := &tgFix{media: t.TempDir(), doneCh: make(chan trackGainKey, 64), failCh: make(chan trackGainKey, 64), clock: &tgClock{t: time.Unix(1_800_000_000, 0)}}
	f.vol = filepath.Join(f.media, "SC LIVE 4")
	dbDir := filepath.Join(f.vol, "Engine Library", "Database2")
	out := t.TempDir()
	f.outLoc = filepath.Join(out, "outside.wav")
	for p, data := range map[string][]byte{
		filepath.Join(f.vol, "Engine Library", "Music", "anti.wav"):   tgTone(-20, 4, true),
		filepath.Join(f.vol, "Engine Library", "Music", "pair.wav"):   tgTone(-26, 4, false),
		filepath.Join(f.vol, "Engine Library", "Music", "broken.wav"): []byte("this is not audio"),
		f.outLoc: tgTone(-20, 2, false),
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.drive = filepath.Join(f.vol, "Engine Library", "Music", "anti.wav")
	if err := os.Symlink(f.outLoc, filepath.Join(f.vol, "Engine Library", "Music", "link.wav")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	// Engine writes the paths of the drive's files relative to "Engine Library": "../Music/x" for <vol>/Music/x. Here
	// the files sit under Engine Library/Music, so the rows say "Music/x".
	toOut, _ := filepath.Rel(filepath.Join(f.vol, "Engine Library"), f.outLoc)
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE Information(id INTEGER PRIMARY KEY, uuid TEXT)`,
		`CREATE TABLE Track(id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, filename TEXT)`, // as Engine's
		`CREATE TABLE PerformanceData(trackId INTEGER PRIMARY KEY, overviewWaveFormData BLOB)`,
		`INSERT INTO Information(uuid) VALUES('` + tgLibUUID + `')`,
		`INSERT INTO Track VALUES(1,'Music/anti.wav','anti.wav')`,
		`INSERT INTO Track VALUES(2,'Music/pair.wav','pair.wav')`,
		`INSERT INTO Track VALUES(3,'Music/broken.wav','broken.wav')`,
		`INSERT INTO Track VALUES(4,'Music/missing.wav','missing.wav')`,
		`INSERT INTO Track VALUES(5,'streaming://tidal/9','9')`,
		`INSERT INTO Track VALUES(6,'` + filepath.ToSlash(toOut) + `','outside.wav')`,
		`INSERT INTO Track VALUES(7,'Music/link.wav','link.wav')`,
		`INSERT INTO Track VALUES(8,'','')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	for _, id := range []int{1, 2, 3} {
		db.Exec(`INSERT INTO PerformanceData VALUES(?,?)`, id, tgOverviewBlob(t, 120, 120, 40))
	}
	// Engine's mark: tracks up to 1000 were in this library once (deleted since, but for 1-8).
	if _, err := db.Exec(`UPDATE sqlite_sequence SET seq = 1000 WHERE name = 'Track'`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	oldFeed, oldDir, oldNow := trackGainFeedPath, analyzer.LoudnessDir, trackGainNow
	trackGainFeedPath = filepath.Join(t.TempDir(), "track-gain")
	analyzer.LoudnessDir = t.TempDir()
	trackGainNow = f.clock.now
	tgResetState()
	t.Cleanup(func() {
		trackGainFeedPath, analyzer.LoudnessDir, trackGainNow = oldFeed, oldDir, oldNow
		tgResetState()
	})

	f.s = New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	f.s.shadow.mediaRoot = f.media
	f.s.shadow.dataRoot = t.TempDir()
	if measure == nil {
		measure = func(p string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
			f.calls.Add(1)
			return analyzer.MeasureFileLoudness(p, tk)
		}
	}
	f.s.trackGainQ = newTrackGainQueue(trackGainQueueSeams{
		guard:   func() *resourceguard.Guard { return resourceguard.New(resourceguard.Config{Disabled: true}) },
		measure: measure,
		busy: func(bulk bool) (bool, string) {
			switch {
			case f.gate.Load():
				return true, "test gate"
			case f.loading.Load():
				return true, "deck loading"
			case f.playing.Load() && bulk:
				return true, "deck playing"
			}
			return false, ""
		},
		done: func(job *trackGainJob, l *analyzer.TrackLoudness) {
			f.s.trackGainJobDone(job, l)
			f.doneCh <- job.key
		},
		jobFailed: func(job *trackGainJob, err error) { f.s.trackGainJobFailed(job, err); f.failCh <- job.key },
		holdPoll:  5 * time.Millisecond,
	})
	f.srv = httptest.NewServer(f.s)
	t.Cleanup(func() { f.srv.Close(); f.s.trackGainQ.close() })
	return f
}

func (f *tgFix) post(t *testing.T, query string) trackGainReply {
	t.Helper()
	code, r := tgPost(t, f.srv.URL, query)
	if code != 200 {
		t.Fatalf("%s: code %d", query, code)
	}
	return r
}

func (f *tgFix) waitDone(t *testing.T, id int64) {
	t.Helper()
	select {
	case k := <-f.doneCh:
		if k.id != id {
			t.Fatalf("job for track %d finished, want %d", k.id, id)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("track %d: no measurement", id)
	}
}

func tgByID(id int64) string { return fmt.Sprintf("databaseUuid=%s&trackId=%d", tgLibUUID, id) }

// The load of a track the sidecar does not know gives the estimate at once and queues the measurement; when it
// is done and the deck is stopped, the feed carries the BS.1770 reading with its peak.
func TestTrackGainMeasuresATrackWithoutSidecar(t *testing.T) {
	f := newTgFix(t, nil)
	f.gate.Store(true) // hold the job until the test has moved the clock

	r := f.post(t, "deck=1&play=0&line=0&"+tgByID(1))
	if !r.Known || r.Source != analyzer.LoudnessOverview || r.PeakDB != 0 {
		t.Fatalf("load: %+v, want the overview estimate", r)
	}
	if flags, _, _, _ := tgFeed(t, 0); flags != trackGainValid {
		t.Fatalf("feed flags %d before the measurement", flags)
	}
	f.clock.add(3 * time.Second) // stopped for longer than trackGainSettle
	f.post(t, "deck=1&play=0")
	f.clock.add(2 * time.Second)
	_, serial, _, _ := tgFeed(t, 0)
	f.gate.Store(false)
	f.waitDone(t, 1)

	flags, serial2, lufs, peak := tgFeed(t, 0)
	// The pair in opposite phase: the mono mix of the analyzer is silent (no reading at all), the stereo meter reads -20.0.
	if flags != trackGainValid|trackGainPeakKnown || math.Abs(float64(lufs)-(-20)) > 0.1 || math.Abs(float64(peak)-(-20)) > 0.05 || serial2 == serial {
		t.Fatalf("feed after the measurement: flags=%d lufs=%v peak=%v serial %d -> %d", flags, lufs, peak, serial, serial2)
	}
	l, ok := analyzer.LookupLoudnessEntry(tgLibUUID, 1)
	fi, _ := os.Stat(f.drive)
	if !ok || !l.ValidFor(fi, false) || l.Stamp != analyzer.StampOf(fi) || l.Source != analyzer.LoudnessBS1770 {
		t.Fatalf("sidecar: %+v ok=%v", l, ok)
	}
	// The next load finds it in the sidecar and measures nothing.
	f.post(t, "deck=2&play=0&"+tgByID(1))
	if r := f.post(t, "deck=2&play=0"); r.Source != analyzer.LoudnessBS1770 {
		t.Errorf("second load: %+v", r)
	}
	time.Sleep(50 * time.Millisecond)
	if n := f.calls.Load(); n != 1 {
		t.Errorf("measured %d times, want 1", n)
	}
	// Nothing was written to Engine's database.
	for _, name := range []string{"m.db-journal", "m.db-wal"} {
		if _, err := os.Stat(filepath.Join(f.vol, "Engine Library", "Database2", name)); err == nil {
			t.Errorf("%s appeared next to m.db", name)
		}
	}
}

// A deck that plays keeps its gain whatever the measurement finds; so does one whose state is old or unknown, one
// that stopped a moment ago, and a deck that no longer holds the track.
func TestTrackGainDoesNotMoveTheGainUnderAPlayingDeck(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *tgFix, t *testing.T)
		moves bool
	}{
		{"playing", func(f *tgFix, t *testing.T) { f.post(t, "deck=1&play=1") }, false},
		{"previewed or scratched (play=1 from the position)", func(f *tgFix, t *testing.T) {
			f.post(t, "deck=1&play=1")
			f.clock.add(time.Second)
			f.post(t, "deck=1&play=1")
		}, false},
		{"stopped a moment ago", func(f *tgFix, t *testing.T) {
			f.clock.add(10 * time.Second)
			f.post(t, "deck=1&play=1")
			f.clock.add(time.Second)
			f.post(t, "deck=1&play=0")
		}, false},
		{"loading", func(f *tgFix, t *testing.T) { f.post(t, "deck=1&play=2") }, false},
		{"state older than the tick repeats it", func(f *tgFix, t *testing.T) { f.clock.add(time.Minute) }, false},
		{"stopped for a while", func(f *tgFix, t *testing.T) {
			f.clock.add(2 * time.Second)
			f.post(t, "deck=1&play=0")
			f.clock.add(2 * time.Second)
		}, true},
		{"ejected and another track loaded", func(f *tgFix, t *testing.T) {
			f.post(t, "deck=1&clear=1&play=0")
			f.post(t, "deck=1&play=0&"+tgByID(2))
			f.clock.add(5 * time.Second)
			f.post(t, "deck=1&play=0")
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newTgFix(t, nil)
			f.gate.Store(true)
			f.post(t, "deck=1&line=0&play=0&"+tgByID(1))
			c.setup(f, t)
			_, serial, lufsBefore, _ := tgFeed(t, 0)
			f.gate.Store(false)
			f.waitDone(t, 1) // the reading is made and stored in every case
			if _, ok := analyzer.LookupLoudness(tgLibUUID, 1); !ok {
				t.Fatal("the reading is not in the sidecar")
			}
			flags, serial2, lufs, _ := tgFeed(t, 0)
			if c.moves {
				if flags&trackGainPeakKnown == 0 || serial2 == serial {
					t.Errorf("the stopped deck was not updated: flags=%d serial %d -> %d", flags, serial, serial2)
				}
			} else if serial2 != serial || lufs != lufsBefore {
				t.Errorf("the feed changed under a deck that must keep its gain: flags=%d lufs %v -> %v serial %d -> %d", flags, lufsBefore, lufs, serial, serial2)
			}
		})
	}
}

// A deck with no play state at all (an old UI pack that sends no play=) is treated as not stopped.
func TestTrackGainUnknownDeckStateKeepsTheGain(t *testing.T) {
	f := newTgFix(t, nil)
	f.gate.Store(true)
	f.post(t, "deck=1&line=0&"+tgByID(1))
	f.clock.add(time.Minute)
	_, serial, _, _ := tgFeed(t, 0)
	f.gate.Store(false)
	f.waitDone(t, 1)
	if _, serial2, _, _ := tgFeed(t, 0); serial2 != serial {
		t.Error("the feed moved for a deck whose state was never reported")
	}
}

// One job per row: two decks, the same track, repeated posts; both stopped decks get the reading.
func TestTrackGainQueueDeduplicatesAndUpdatesEveryDeckHoldingTheTrack(t *testing.T) {
	f := newTgFix(t, nil)
	f.gate.Store(true)
	for _, d := range []string{"1", "2"} {
		f.post(t, "deck="+d+"&line=0&play=0&"+tgByID(1))
		f.post(t, "deck="+d+"&line=0&play=0&"+tgByID(1)) // loaded again
	}
	f.clock.add(5 * time.Second)
	f.post(t, "deck=1&play=0")
	f.post(t, "deck=2&play=0")
	f.clock.add(2 * time.Second)
	f.post(t, "deck=1&play=0")
	f.post(t, "deck=2&play=0")
	f.clock.add(2 * time.Second)
	f.gate.Store(false)
	f.waitDone(t, 1)
	select {
	case k := <-f.doneCh:
		t.Fatalf("a second job ran for %v", k)
	case <-time.After(100 * time.Millisecond):
	}
	if n := f.calls.Load(); n != 1 {
		t.Errorf("measured %d times, want 1", n)
	}
	for ch := 0; ch < 2; ch++ {
		if flags, _, _, _ := tgFeed(t, ch); flags&trackGainPeakKnown == 0 {
			t.Errorf("deck %d did not get the reading: flags %d", ch+1, flags)
		}
	}
}

// The Line/Phono flag survives the update, and a play-only post does not touch the feed.
func TestTrackGainPlayPostsDoNotWriteTheFeed(t *testing.T) {
	f := newTgFix(t, nil)
	f.gate.Store(true)
	f.post(t, "deck=1&line=1&play=0&"+tgByID(1))
	_, serial, _, _ := tgFeed(t, 0)
	for i := 0; i < 5; i++ {
		f.clock.add(2 * time.Second)
		f.post(t, "deck=1&play=0")
	}
	if _, serial2, _, _ := tgFeed(t, 0); serial2 != serial {
		t.Errorf("play posts moved the feed serial %d -> %d", serial, serial2)
	}
	f.gate.Store(false)
	f.waitDone(t, 1)
	if flags, _, _, _ := tgFeed(t, 0); flags != trackGainValid|trackGainPeakKnown|trackGainLine {
		t.Errorf("flags %d after the update, want valid+peak+line", flags)
	}
	for _, bad := range []string{"deck=1&play=3", "deck=1&play=x", "deck=1&play=-1"} {
		if code, _ := tgPost(t, f.srv.URL, bad); code != http.StatusBadRequest {
			t.Errorf("%s: code %d", bad, code)
		}
	}
}

// A track that is on the drive but out of reach is not measured: a path out of the drive, a symlink out of it, a
// streaming name, no file.
func TestTrackGainOnlyMeasuresFilesInsideTheRoots(t *testing.T) {
	f := newTgFix(t, nil)
	for _, id := range []int64{3, 4, 5, 6, 7} {
		f.post(t, "deck=1&play=0&"+tgByID(id))
	}
	waitFor(t, "the broken file to be tried", func() bool { return f.calls.Load() > 0 })
	time.Sleep(200 * time.Millisecond) // and nothing else is
	// Only the broken file (inside the drive, so tried) reaches the measurement.
	if n := f.calls.Load(); n != 1 {
		t.Errorf("measure ran %d times, want 1 (track 3 only)", n)
	}
	for _, id := range []int64{3, 4, 5, 6, 7} {
		if _, ok := analyzer.LookupLoudness(tgLibUUID, id); ok {
			t.Errorf("track %d got a reading", id)
		}
	}
}

// ---- the queue itself -----------------------------------------------------------------------------------------

type qFix struct {
	q     *trackGainQueue
	mu    sync.Mutex
	order []int64
	done  []int64
	busy  atomic.Bool
	calls atomic.Int32
	dir   string
}

func newQFix(t *testing.T, measure func(f *qFix, path string, tk analyzer.Ticker) (analyzer.FileLoudness, error)) *qFix {
	t.Helper()
	old := analyzer.LoudnessDir
	analyzer.LoudnessDir = t.TempDir()
	t.Cleanup(func() { analyzer.LoudnessDir = old })
	f := &qFix{dir: t.TempDir()}
	f.q = newTrackGainQueue(trackGainQueueSeams{
		guard: func() *resourceguard.Guard { return resourceguard.New(resourceguard.Config{Disabled: true}) },
		measure: func(path string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
			f.calls.Add(1)
			f.mu.Lock()
			var id int64
			fmt.Sscanf(filepath.Base(path), "t%d.wav", &id)
			f.order = append(f.order, id)
			f.mu.Unlock()
			if measure != nil {
				return measure(f, path, tk)
			}
			return analyzer.FileLoudness{LUFS: -10 - float64(id), PeakDB: -1, Stereo: true}, nil
		},
		busy: func(bulk bool) (bool, string) { return f.busy.Load() && bulk, "deck playing" },
		done: func(job *trackGainJob, l *analyzer.TrackLoudness) {
			f.mu.Lock()
			f.done = append(f.done, job.key.id)
			f.mu.Unlock()
		},
		holdPoll: 2 * time.Millisecond,
	})
	t.Cleanup(f.q.close)
	return f
}

func (f *qFix) file(t *testing.T, id int64, size int) string {
	t.Helper()
	p := filepath.Join(f.dir, fmt.Sprintf("t%d.wav", id))
	if err := os.WriteFile(p, bytes.Repeat([]byte{1}, size), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *qFix) job(t *testing.T, id int64, bulk bool) *trackGainJob {
	return &trackGainJob{key: trackGainKey{tgLibUUID, id}, file: f.file(t, id, 100), bulk: bulk, backfill: bulk}
}

func (f *qFix) wait(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		f.mu.Lock()
		ok := cond()
		f.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timeout")
}

func TestTrackGainQueueOrderDedupAndPromotion(t *testing.T) {
	f := newQFix(t, nil)
	f.busy.Store(true) // bulk jobs wait; urgent ones do not
	if !f.q.enqueue(f.job(t, 1, true)) || !f.q.enqueue(f.job(t, 2, true)) || !f.q.enqueue(f.job(t, 3, true)) {
		t.Fatal("bulk jobs refused")
	}
	if f.q.enqueue(f.job(t, 2, true)) {
		t.Error("a row that waits was queued twice")
	}
	// A load of track 3 moves it from the bulk list to the urgent one; a load of a fresh row goes there too.
	if f.q.enqueue(f.job(t, 3, false)) {
		t.Error("a promotion counted as a new job")
	}
	if !f.q.enqueue(f.job(t, 4, false)) {
		t.Fatal("urgent job refused")
	}
	f.wait(t, func() bool { return len(f.done) == 2 })
	f.mu.Lock()
	got := fmt.Sprint(f.order[:2])
	f.mu.Unlock()
	if got != "[3 4]" && got != "[4 3]" {
		t.Errorf("urgent jobs ran as %s, want 3 and 4 first", got)
	}
	f.mu.Lock()
	if len(f.order) > 2 {
		t.Errorf("a bulk job ran while the decks played: %v", f.order)
	}
	f.mu.Unlock()
	// A row that runs or has run is not queued again until it is done; afterwards it is (but the sidecar has it).
	f.busy.Store(false)
	f.wait(t, func() bool { return len(f.done) == 4 })
	for _, bad := range []*trackGainJob{nil, {key: trackGainKey{"", 1}, file: "x"}, {key: trackGainKey{tgLibUUID, 0}, file: "x"}, {key: trackGainKey{tgLibUUID, 9}}} {
		if f.q.enqueue(bad) {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestTrackGainQueueDoesNotMeasureAValidReadingAgain(t *testing.T) {
	f := newQFix(t, nil)
	job := f.job(t, 1, false)
	f.q.enqueue(job)
	f.wait(t, func() bool { return len(f.done) == 1 })
	if n := f.calls.Load(); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	// Same file: the reading stands. The job still tells the decks (done), without a measurement.
	f.q.enqueue(&trackGainJob{key: job.key, file: job.file})
	f.wait(t, func() bool { return len(f.done) == 2 })
	if n := f.calls.Load(); n != 1 {
		t.Errorf("an unchanged file was measured again (%d calls)", n)
	}
	// The file changes (size, then modification time only): measured again.
	if err := os.WriteFile(job.file, bytes.Repeat([]byte{2}, 150), 0o644); err != nil {
		t.Fatal(err)
	}
	f.q.enqueue(&trackGainJob{key: job.key, file: job.file})
	f.wait(t, func() bool { return len(f.done) == 3 })
	if n := f.calls.Load(); n != 2 {
		t.Errorf("a file of another size was not measured again (%d calls)", n)
	}
	if err := os.Chtimes(job.file, time.Now(), time.Now().Add(-72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	f.q.enqueue(&trackGainJob{key: job.key, file: job.file})
	f.wait(t, func() bool { return len(f.done) == 4 })
	if n := f.calls.Load(); n != 3 {
		t.Errorf("a file with another modification time was not measured again (%d calls)", n)
	}
	// A line a library analysis wrote (no stamp) is trusted: nothing is measured for that row.
	analyzer.RecordLoudness(tgLibUUID, 7, &analyzer.Result{LoudnessOK: true, LUFS: -9, SamplePeak: 0.5})
	f.q.enqueue(f.job(t, 7, true))
	f.wait(t, func() bool { return len(f.done) == 5 })
	if n := f.calls.Load(); n != 3 {
		t.Errorf("a row with a library-analysis line was measured (%d calls)", n)
	}
}

func TestTrackGainQueueFailuresAreNotRetriedForTheSameFile(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	f := newQFix(t, func(f *qFix, path string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		if fail.Load() {
			return analyzer.FileLoudness{}, analyzer.ErrNoLoudness
		}
		return analyzer.FileLoudness{LUFS: -12, PeakDB: -2, Stereo: true}, nil
	})
	var logs syncBuffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	job := f.job(t, 1, true)
	for i := 0; i < 3; i++ {
		f.q.enqueue(&trackGainJob{key: job.key, file: job.file, bulk: true, backfill: true})
		f.wait(t, func() bool { f.q.mu.Lock(); defer f.q.mu.Unlock(); return len(f.q.queued) == 0 && !f.q.worker })
	}
	if n := f.calls.Load(); n != 1 {
		t.Errorf("a file without a reading was tried %d times", n)
	}
	if len(f.done) != 0 {
		t.Error("done was called for a failure")
	}
	// Another version of the file is tried.
	fail.Store(false)
	os.WriteFile(job.file, bytes.Repeat([]byte{1}, 333), 0o644)
	f.q.enqueue(&trackGainJob{key: job.key, file: job.file, bulk: true, backfill: true})
	f.wait(t, func() bool { return len(f.done) == 1 })
}

// A bulk job that is reading when a deck starts to play stops, closes its file and starts again when the decks are
// quiet. The result is the same as without the interruption, and the row is not counted twice.
func TestTrackGainQueueYieldsToADeckMidRead(t *testing.T) {
	var reading atomic.Int32
	f := newQFix(t, func(f *qFix, path string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		reading.Add(1)
		for i := 0; i < 40; i++ { // a decoder: a Tick for every chunk it reads
			time.Sleep(time.Millisecond)
			if i == 5 && f.calls.Load() == 1 {
				f.busy.Store(true) // the DJ presses play
			}
			if err := tk.Tick(); err != nil {
				return analyzer.FileLoudness{}, fmt.Errorf("read: %w", err)
			}
		}
		return analyzer.FileLoudness{LUFS: -11, PeakDB: -1, Stereo: true}, nil
	})
	f.q.enqueue(f.job(t, 1, true))
	f.wait(t, func() bool { return f.calls.Load() == 1 && f.busy.Load() })
	time.Sleep(60 * time.Millisecond)
	if len(f.done) != 0 {
		t.Fatal("finished while a deck plays")
	}
	st := f.q.backfillStatus()
	if st.Current == "" || st.Paused == "" {
		t.Errorf("status while waiting: %+v, want the track and the reason", st)
	}
	f.busy.Store(false)
	f.wait(t, func() bool { return len(f.done) == 1 })
	if n := f.calls.Load(); n != 2 {
		t.Errorf("measure called %d times, want 2 (restart after the yield)", n)
	}
	if e, ok := analyzer.LookupLoudnessEntry(tgLibUUID, 1); !ok || e.LUFS != -11 {
		t.Errorf("sidecar %+v ok=%v", e, ok)
	}
}

// The queue runs one job at a time and a closing queue stops waiting jobs.
func TestTrackGainQueueRunsOneAtATimeAndCloses(t *testing.T) {
	var active, maxActive atomic.Int32
	f := newQFix(t, func(f *qFix, path string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		n := active.Add(1)
		for {
			m := maxActive.Load()
			if n <= m || maxActive.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		active.Add(-1)
		return analyzer.FileLoudness{LUFS: -10, PeakDB: -1}, nil
	})
	for id := int64(1); id <= 20; id++ {
		f.q.enqueue(f.job(t, id, id%2 == 0))
	}
	f.wait(t, func() bool { return len(f.done) == 20 })
	if maxActive.Load() != 1 {
		t.Errorf("%d jobs ran at once", maxActive.Load())
	}
	f.busy.Store(true)
	f.q.enqueue(f.job(t, 99, true))
	f.q.close() // returns although the job waits for the decks
	if f.q.enqueue(f.job(t, 100, false)) {
		t.Error("a closed queue took a job")
	}
}

// ---- one worker ---------------------------------------------------------------------------------------------

// The queue has one worker, on the guard's CPU (the default guard is CPU 3, the background slice's): a backfill of many
// jobs, with a load's jobs in between, never reads two files at once, and the status has no trace of a second worker.
func TestTrackGainQueueOneWorkerOnTheDefaultGuardCPU(t *testing.T) {
	if cpu := resourceguard.DefaultConfig().CPU; cpu != 3 {
		t.Fatalf("the background guard is on CPU %d, want 3", cpu)
	}
	var active, maxActive atomic.Int32
	peak := func(cur, max *atomic.Int32) {
		n := cur.Add(1)
		for {
			m := max.Load()
			if n <= m || max.CompareAndSwap(m, n) {
				return
			}
		}
	}
	f := newQFix(t, func(f *qFix, path string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		peak(&active, &maxActive)
		time.Sleep(2 * time.Millisecond)
		active.Add(-1)
		return analyzer.FileLoudness{LUFS: -10, PeakDB: -1}, nil
	})
	g := resourceguard.New(resourceguard.Config{Disabled: true, CPU: 3})
	f.q.guard = func() *resourceguard.Guard { return g }
	for id := int64(1); id <= 30; id++ {
		f.q.enqueue(f.job(t, id, id%3 != 0))
	}
	f.wait(t, func() bool { return len(f.done) == 30 })
	if maxActive.Load() != 1 {
		t.Errorf("%d jobs read at once", maxActive.Load())
	}
	st := f.q.backfillStatus()
	raw, _ := json.Marshal(st)
	for _, key := range []string{"workers", "currents"} {
		if strings.Contains(string(raw), `"`+key+`"`) {
			t.Errorf("status still has %q: %s", key, raw)
		}
	}
}

// ---- backfill ------------------------------------------------------------------------------------------------

func tgBackfill(t *testing.T, base, method string) (int, trackGainBackfillStatus) {
	t.Helper()
	req, _ := http.NewRequest(method, base+"/v1/enginex/trackgain/backfill", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st trackGainBackfillStatus
	json.NewDecoder(resp.Body).Decode(&st)
	return resp.StatusCode, st
}

func tgWaitBackfill(t *testing.T, base string, want ...string) trackGainBackfillStatus {
	t.Helper()
	var st trackGainBackfillStatus
	for i := 0; i < 1000; i++ {
		_, st = tgBackfill(t, base, "GET")
		for _, w := range want {
			if st.State == w {
				return st
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("backfill never reached %v: %+v", want, st)
	return st
}

// tgBlocked is a measure function that waits for release before it reads, so that a run can be looked at while its
// first job is on the way.
func tgBlocked(f **tgFix) (func(string, analyzer.Ticker) (analyzer.FileLoudness, error), func()) {
	release := make(chan struct{})
	var once sync.Once
	return func(p string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		<-release
		(*f).calls.Add(1)
		return analyzer.MeasureFileLoudness(p, tk)
	}, func() { once.Do(func() { close(release) }) }
}

func TestTrackGainBackfill(t *testing.T) {
	var logs syncBuffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	var f *tgFix
	measure, release := tgBlocked(&f)
	t.Cleanup(release)
	f = newTgFix(t, measure)

	if _, st := tgBackfill(t, f.srv.URL, "GET"); st.State != "idle" || st.Total != 0 {
		t.Fatalf("before any run: %+v", st)
	}
	// Track 2 already has a reading for its file: the scan leaves it.
	fi, _ := os.Stat(filepath.Join(f.vol, "Engine Library", "Music", "pair.wav"))
	if err := analyzer.RecordFileLoudness(tgLibUUID, 2, analyzer.FileLoudness{LUFS: -26, PeakDB: -26}, analyzer.StampOf(fi)); err != nil {
		t.Fatal(err)
	}
	code, st := tgBackfill(t, f.srv.URL, "POST")
	if code != http.StatusAccepted || (st.State != "scanning" && st.State != "running") {
		t.Fatalf("start: %d %+v", code, st)
	}
	st = tgWaitBackfill(t, f.srv.URL, "running")
	// Rows: 8 in the library, 7 with a path. Local audio inside the roots: tracks 1, 2, 3 (4 has no file, 5 is
	// streaming, 6 and 7 lead out of the drive). Track 2 has its reading. 1 and 3 are queued.
	if st.Libraries != 1 || st.Tracks != 7 || st.Local != 3 || st.Have != 1 || st.Total != 2 || st.Done != 0 {
		t.Fatalf("scan: %+v", st)
	}
	if st.Queued != 1 || st.Current != "anti.wav" {
		t.Errorf("queued %d current %q, want 1 and anti.wav (the first is being read)", st.Queued, st.Current)
	}
	// Another POST while it runs begins nothing new.
	if code, again := tgBackfill(t, f.srv.URL, "POST"); code != http.StatusOK || again.Total != 2 {
		t.Errorf("second POST: %d %+v", code, again)
	}
	// While it runs the UI pack is asked for the decks' play state, even with Track Gain Off.
	if _, v := uiPost(t, f.srv.URL, ""); v.TrackGain != "off" || !v.TrackGainWatch {
		t.Errorf("ui status during the run: trackGain=%q trackGainWatch=%v", v.TrackGain, v.TrackGainWatch)
	}
	release()
	st = tgWaitBackfill(t, f.srv.URL, "done")
	if _, v := uiPost(t, f.srv.URL, ""); v.TrackGainWatch {
		t.Error("trackGainWatch stays on after the run")
	}
	// 1 is measured (-20.0 stereo); 3 is not audio: one error with its name, the run goes on.
	if st.Done != 1 || st.Failed != 1 || st.Skipped != 0 || st.Progress != 1 || st.Queued != 0 || st.Current != "" || len(st.Errors) != 1 || !strings.Contains(st.Errors[0].Track, "broken.wav") {
		t.Fatalf("end: %+v", st)
	}
	if e, ok := analyzer.LookupLoudnessEntry(tgLibUUID, 1); !ok || math.Abs(e.LUFS-(-20)) > 0.1 {
		t.Errorf("track 1: %+v ok=%v", e, ok)
	}
	for _, id := range []int64{3, 4, 5, 6, 7, 8} {
		if _, ok := analyzer.LookupLoudness(tgLibUUID, id); ok {
			t.Errorf("track %d got a reading", id)
		}
	}
	// A second run finds nothing new for 1 and 2, and does not try 3 again (same file).
	calls := f.calls.Load()
	if code, _ := tgBackfill(t, f.srv.URL, "POST"); code != http.StatusAccepted {
		t.Errorf("new run: %d", code)
	}
	st = tgWaitBackfill(t, f.srv.URL, "done")
	if st.Have != 2 || st.Done != 0 || f.calls.Load() != calls || st.Failed != 1 {
		t.Errorf("second run: %+v calls %d -> %d", st, calls, f.calls.Load())
	}
	if strings.Contains(logs.String(), "outside.wav") {
		t.Errorf("a file out of the drive was looked at:\n%s", logs.String())
	}
}

func TestTrackGainBackfillWaitsForTheDecksAndCanBeStopped(t *testing.T) {
	var f *tgFix
	measure, release := tgBlocked(&f)
	t.Cleanup(release)
	f = newTgFix(t, measure)
	f.playing.Store(true)
	if code, _ := tgBackfill(t, f.srv.URL, "POST"); code != http.StatusAccepted {
		t.Fatal(code)
	}
	time.Sleep(200 * time.Millisecond)
	_, st := tgBackfill(t, f.srv.URL, "GET")
	// The scan itself waits while a deck plays: no stat() on the drive, nothing queued.
	if st.State != "scanning" || st.Total != 0 || st.Tracks != 0 {
		t.Fatalf("while a deck plays: %+v", st)
	}
	f.playing.Store(false)
	st = tgWaitBackfill(t, f.srv.URL, "running") // the first job is in measure, blocked
	if st.Total != 3 {
		t.Fatalf("scan: %+v", st)
	}
	f.playing.Store(true) // the DJ presses play; the read starts after that
	release()
	waitFor(t, "the job to give way to the playing deck", func() bool {
		_, now := tgBackfill(t, f.srv.URL, "GET")
		return now.Paused == "deck playing" || now.Done > 0 || now.Failed > 0
	})
	time.Sleep(200 * time.Millisecond) // and it stays held
	st = tgWaitBackfill(t, f.srv.URL, "running")
	if st.Done != 0 || st.Failed != 0 || st.Paused != "deck playing" || st.Current != "anti.wav" {
		t.Fatalf("a bulk job went on under a playing deck: %+v", st)
	}
	if _, ok := analyzer.LookupLoudness(tgLibUUID, 1); ok {
		t.Fatal("a reading was written under a playing deck")
	}
	// A load's own job is not held by a playing deck, and does not wait behind the backfill's waiting one.
	f.post(t, "deck=1&play=0&line=0&"+tgByID(2))
	f.waitDone(t, 2)
	if _, ok := analyzer.LookupLoudness(tgLibUUID, 2); !ok {
		t.Error("the load's job did not write its reading")
	}
	// Stop: what is queued is dropped (track 3 is never tried), the track that was being read finishes. The worker
	// takes the backfill's waiting track (1) back from its list right after the load's job; a stop sent before that
	// moment finds it queued and drops it, which is the stop's rule, not what this step checks: wait for it first.
	for i := 0; i < 500; i++ {
		if _, st = tgBackfill(t, f.srv.URL, "GET"); st.Current == "anti.wav" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.Current != "anti.wav" {
		t.Fatalf("the backfill's track did not come back after the load's job: %+v", st)
	}
	_, st = tgBackfill(t, f.srv.URL, "DELETE")
	if st.State != "canceled" {
		t.Errorf("after DELETE: %+v", st)
	}
	f.playing.Store(false)
	f.waitDone(t, 1)
	time.Sleep(100 * time.Millisecond)
	_, st = tgBackfill(t, f.srv.URL, "GET")
	if st.State != "canceled" || st.Queued != 0 || st.Failed != 0 {
		t.Errorf("after the stop: %+v", st)
	}
	// A new run is possible after a stop.
	if code, _ := tgBackfill(t, f.srv.URL, "POST"); code != http.StatusAccepted {
		t.Errorf("run after stop: %d", code)
	}
	tgWaitBackfill(t, f.srv.URL, "done")
}

// A deck that is loading holds even the load's own job; /api needs the console login, /v1 does not (as the
// library analysis).
func TestTrackGainBackfillRoutesAndLogin(t *testing.T) {
	s := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	s.shadow.mediaRoot, s.shadow.dataRoot = t.TempDir(), t.TempDir()
	s.trackGainQ = newTrackGainQueue(trackGainQueueSeams{guard: func() *resourceguard.Guard { return resourceguard.New(resourceguard.Config{Disabled: true}) }})
	t.Cleanup(s.trackGainQ.close)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	do := func(method, path, auth string) int {
		req, _ := http.NewRequest(method, srv.URL+path, nil)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, m := range []string{"GET", "POST", "DELETE"} {
		if code := do(m, "/api/trackgain/backfill", ""); code != http.StatusUnauthorized {
			t.Errorf("%s /api without a login: %d", m, code)
		}
		if code := do(m, "/api/trackgain/backfill", "c"); code != http.StatusOK && code != http.StatusAccepted {
			t.Errorf("%s /api with the login: %d", m, code)
		}
		if code := do(m, "/v1/enginex/trackgain/backfill", ""); code != http.StatusOK && code != http.StatusAccepted {
			t.Errorf("%s /v1: %d", m, code)
		}
	}
}

func TestTrackGainBusyReadsTheTickAndTheDeckActivity(t *testing.T) {
	defer bridge.SetPriorityDirForTest(t.TempDir())() // rb-deck-activity.json of another test must not leak in
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	clock := &tgClock{t: time.Unix(1_800_000_000, 0)}
	old := trackGainNow
	trackGainNow = clock.now
	tgResetState()
	t.Cleanup(func() { trackGainNow = old; tgResetState() })
	set := func(ch, play int) {
		trackGainState.Lock()
		trackGainSetPlayLocked(ch, play)
		trackGainState.Unlock()
	}
	check := func(label string, wantBulk, wantUrgent bool) {
		t.Helper()
		if got, _ := s.trackGainBusy(true); got != wantBulk {
			t.Errorf("%s: bulk busy=%v want %v", label, got, wantBulk)
		}
		if got, _ := s.trackGainBusy(false); got != wantUrgent {
			t.Errorf("%s: urgent busy=%v want %v", label, got, wantUrgent)
		}
	}
	check("nothing reported", false, false)
	set(2, trackGainPlaying)
	check("deck 3 plays", true, false)
	set(2, trackGainLoading)
	check("deck 3 loads", true, true)
	set(2, trackGainStopped)
	check("stopped", false, false)
	set(0, trackGainPlaying)
	clock.add(trackGainStateTTL + time.Second) // the tick has gone quiet: not known, so not blocking
	check("old state", false, false)
}

func TestTrackGainJobDoneUpdatesWhenPeakChanges(t *testing.T) {
	tgResetState()
	oldNow := trackGainNow
	oldFeed := trackGainFeedPath
	now := time.Now()
	trackGainNow = func() time.Time { return now }
	trackGainFeedPath = filepath.Join(t.TempDir(), "track-gain")
	t.Cleanup(func() { trackGainNow = oldNow; trackGainFeedPath = oldFeed; tgResetState() })
	job := &trackGainJob{key: trackGainKey{uuid: tgLibUUID, id: 1}}
	trackGainState.Lock()
	trackGainState.key[0] = job.key
	trackGainState.play[0] = trackGainStopped
	trackGainState.playAt[0] = now
	trackGainState.stopAt[0] = now.Add(-2 * trackGainSettle)
	trackGainState.loud[0] = &analyzer.TrackLoudness{Source: analyzer.LoudnessBS1770, LUFS: -12, PeakDB: -6, PeakKnown: true}
	trackGainState.Unlock()
	(&Server{}).trackGainJobDone(job, &analyzer.TrackLoudness{Source: analyzer.LoudnessBS1770, LUFS: -12, PeakDB: -0.5, PeakKnown: true})
	trackGainState.Lock()
	got := trackGainState.loud[0].PeakDB
	trackGainState.Unlock()
	if got != -0.5 {
		t.Fatalf("peak stayed %.2f", got)
	}
}

func TestTrackGainQueuePromotesRunningBulkJobWaitingForPlayingDeck(t *testing.T) {
	var measures atomic.Int32
	file := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(file, tgTone(-20, 0.2, false), 0o644); err != nil {
		t.Fatal(err)
	}
	oldDir := analyzer.LoudnessDir
	analyzer.LoudnessDir = t.TempDir()
	t.Cleanup(func() { analyzer.LoudnessDir = oldDir })
	q := newTrackGainQueue(trackGainQueueSeams{holdPoll: 10 * time.Millisecond, busy: func(bulk bool) (bool, string) {
		if bulk {
			return true, "deck playing"
		}
		return false, ""
	}, measure: func(string, analyzer.Ticker) (analyzer.FileLoudness, error) {
		measures.Add(1)
		return analyzer.FileLoudness{LUFS: -14, PeakDB: -1, Stereo: true}, nil
	}})
	defer q.close()
	key := trackGainKey{tgLibUUID, 101}
	q.enqueue(&trackGainJob{key: key, file: file, bulk: true, backfill: true})
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		q.mu.Lock()
		paused := q.slot.paused
		q.mu.Unlock()
		if paused == "deck playing" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(40 * time.Millisecond)
	if measures.Load() != 0 {
		t.Fatalf("bulk job measured while deck plays: %d", measures.Load())
	}
	q.enqueue(&trackGainJob{key: key, file: file})
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && q.has(key) {
		time.Sleep(10 * time.Millisecond)
	}
	if measures.Load() != 1 {
		t.Fatalf("promoted job measured %d times", measures.Load())
	}
}

func TestTrackGainBackfillStoppedScanDoesNotCancelNextRun(t *testing.T) {
	f := newTgFix(t, nil)
	entered1, release1 := make(chan struct{}), make(chan struct{})
	entered2, release2 := make(chan struct{}), make(chan struct{})
	var once1, once2 sync.Once
	unblock1 := func() { once1.Do(func() { close(release1) }) }
	unblock2 := func() { once2.Do(func() { close(release2) }) }
	t.Cleanup(func() { unblock1(); unblock2() })

	var calls atomic.Int32
	f.s.trackGainQ.busy = func(bool) (bool, string) {
		switch calls.Add(1) {
		case 1:
			close(entered1)
			<-release1
		case 2:
			close(entered2)
			<-release2
		}
		return false, ""
	}

	if !f.s.startBackfill(f.s.trackGainQ) {
		t.Fatal("first startBackfill returned false")
	}
	<-entered1
	f.s.trackGainQ.stopBackfill()
	if !f.s.startBackfill(f.s.trackGainQ) {
		t.Fatal("second startBackfill returned false")
	}
	<-entered2
	unblock1()
	time.Sleep(100 * time.Millisecond)
	if st := f.s.trackGainQ.backfillStatus(); st.State != "scanning" {
		t.Fatalf("stopped scan changed next run state to %q: %+v", st.State, st)
	}
	unblock2()
	st := tgWaitBackfill(t, f.srv.URL, "done")
	if st.Total != 3 || st.Done != 2 || st.Failed != 1 {
		t.Fatalf("second run finished unexpectedly: %+v", st)
	}
}
