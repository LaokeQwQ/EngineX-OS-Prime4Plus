package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"log"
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
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
	"golang.org/x/sys/unix"
)

const tdUUID = "8a7b6c5d-5040-4a1b-8c2d-0123456789aa"

// tdFix is a card (<media>/CARD) holding a library with tracks 1..n, each a short WAV under Engine Library/Music,
// and the decks that share it. Each deck has its own internal sidecar folder (analyzer.LoudnessDir is switched to the
// deck in use) and its own server.
type tdFix struct {
	media, vol string
	files      map[int64]string
	clock      *tgClock
	ejecting   string
}

type tdDeck struct {
	name string
	dir  string // its /data/enginex/loudness
	s    *Server
}

func newTdFix(t *testing.T, n int) *tdFix {
	t.Helper()
	noOtherTestsDecks(t)
	f := &tdFix{media: t.TempDir(), files: map[int64]string{}, clock: &tgClock{t: time.Unix(1_800_000_000, 0)}}
	f.vol = filepath.Join(f.media, "CARD")
	tdLibrary(t, f.vol, tdUUID, n, f.files)
	oldDir, oldNow, oldFeed, oldEj := analyzer.LoudnessDir, trackGainNow, trackGainFeedPath, prolink.EjectingDir
	trackGainNow = f.clock.now
	trackGainFeedPath = filepath.Join(t.TempDir(), "track-gain")
	f.ejecting = t.TempDir()
	prolink.EjectingDir = f.ejecting
	tgResetState()
	t.Cleanup(func() {
		analyzer.LoudnessDir, trackGainNow, trackGainFeedPath, prolink.EjectingDir = oldDir, oldNow, oldFeed, oldEj
		tgResetState()
	})
	return f
}

// tdLibrary makes a library at vol with tracks 1..n (files noted in files when not nil).
func tdLibrary(t *testing.T, vol, uuid string, n int, files map[int64]string) {
	t.Helper()
	dbDir := filepath.Join(vol, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE Information(id INTEGER PRIMARY KEY, uuid TEXT)`,
		`CREATE TABLE Track(id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, filename TEXT)`,
		`INSERT INTO Information(uuid) VALUES('` + uuid + `')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for id := int64(1); id <= int64(n); id++ {
		rel := fmt.Sprintf("Music/t%d.wav", id)
		p := filepath.Join(vol, "Engine Library", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, tgTone(-10-float64(id), 0.2+0.01*float64(id), false), 0o644); err != nil {
			t.Fatal(err)
		}
		if files != nil {
			files[id] = p
		}
		if _, err := db.Exec(`INSERT INTO Track VALUES(?, ?, ?)`, id, rel, filepath.Base(rel)); err != nil {
			t.Fatal(err)
		}
	}
	// Engine's mark: tracks up to 1000 were in this library once.
	if _, err := db.Exec(`UPDATE sqlite_sequence SET seq = 1000 WHERE name = 'Track'`); err != nil {
		t.Fatal(err)
	}
}

// deck makes a deck with an empty /data and switches to it.
func (f *tdFix) deck(t *testing.T, name string) *tdDeck {
	t.Helper()
	d := &tdDeck{name: name, dir: t.TempDir()}
	d.s = New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	d.s.shadow.mediaRoot = f.media
	d.s.shadow.dataRoot = t.TempDir()
	t.Cleanup(d.s.Close)
	d.use()
	return d
}

func (d *tdDeck) use() { analyzer.LoudnessDir = d.dir }

func (d *tdDeck) forget() {
	d.s.loudDrive.mu.Lock()
	d.s.loudDrive.libs, d.s.loudDrive.refuse = nil, nil
	d.s.loudDrive.mu.Unlock()
}

func (d *tdDeck) sync(t *testing.T, f *tdFix) loudnessDriveStats {
	t.Helper()
	d.use()
	return d.s.loudnessDriveSync(context.Background(), filepath.Join(f.vol, "Engine Library", "Database2", "m.db"), loudnessDriveFull)
}

// measure records a reading of track id's file as it is now, as the deck's loudness-only measurement would.
func (f *tdFix) measure(t *testing.T, d *tdDeck, id int64, lufs float64) {
	t.Helper()
	d.use()
	fi, err := os.Stat(f.files[id])
	if err != nil {
		t.Fatal(err)
	}
	if err := analyzer.RecordFileLoudness(tdUUID, id, analyzer.FileLoudness{LUFS: lufs, PeakDB: -1}, analyzer.StampOf(fi)); err != nil {
		t.Fatal(err)
	}
}

func (f *tdFix) drivePath() string { return analyzer.DriveLoudnessPath(f.vol, tdUUID) }

func (f *tdFix) driveCopy(t *testing.T) map[int64]analyzer.LoudnessEntry {
	t.Helper()
	m, st, err := analyzer.ReadDriveLoudness(f.drivePath(), tdUUID)
	if err != nil || st != analyzer.DriveOK {
		t.Fatalf("drive copy: %v %v", st, err)
	}
	return m
}

func (f *tdFix) putDrive(t *testing.T, es map[int64]analyzer.LoudnessEntry) {
	t.Helper()
	b, err := analyzer.EncodeDriveLoudness(tdUUID, es)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(f.drivePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.drivePath(), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func tdLUFS(t *testing.T, d *tdDeck, id int64) (float64, bool) {
	t.Helper()
	d.use()
	e, ok := analyzer.LookupLoudnessEntry(tdUUID, id)
	return e.LUFS, ok
}

func tdStamp(t *testing.T, path string) analyzer.FileStamp {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return analyzer.StampOf(fi)
}

// #504: two decks share one card. Deck A measures; its readings go to the card. Deck B, with an empty /data, loads a
// track: the measurement it queues finds the reading in the card's copy and is never run, and its backfill finds every
// track already measured. What deck B measures goes back to the card for deck A.
func TestLoudnessDriveTwoDecksShareACard(t *testing.T) {
	f := newTdFix(t, 3)
	a := f.deck(t, "A")
	before := time.Now().Unix()
	for id := int64(1); id <= 3; id++ {
		f.measure(t, a, id, -8-float64(id))
	}
	after := time.Now().Unix()
	if res := a.sync(t, f); !res.wrote || res.exported != 3 {
		t.Fatalf("deck A's export: %+v", res)
	}
	got := f.driveCopy(t)
	for id := int64(1); id <= 3; id++ {
		if e := got[id]; e.LUFS != -8-float64(id) || e.Stamp != tdStamp(t, f.files[id]) || e.When < before || e.When > after {
			t.Fatalf("card, track %d: %+v", id, e)
		}
	}

	b := f.deck(t, "B")
	var measured atomic.Int32
	done := make(chan trackGainKey, 8)
	b.s.trackGainQ = newTrackGainQueue(trackGainQueueSeams{
		guard: func() *resourceguard.Guard { return resourceguard.New(resourceguard.Config{Disabled: true}) },
		measure: func(p string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
			measured.Add(1)
			return analyzer.MeasureFileLoudness(p, tk)
		},
		busy:        func(bool) (bool, string) { return false, "" },
		done:        func(job *trackGainJob, l *analyzer.TrackLoudness) { b.s.trackGainJobDone(job, l); done <- job.key },
		driveImport: b.s.loudnessDriveImportUUID,
		holdPoll:    5 * time.Millisecond,
	})
	srv := httptest.NewServer(b.s)
	t.Cleanup(func() { srv.Close(); b.s.trackGainQ.close() })
	code, r := tgPost(t, srv.URL, fmt.Sprintf("deck=1&play=0&line=0&databaseUuid=%s&trackId=1", tdUUID))
	if code != 200 || r.Known {
		t.Fatalf("deck B's first load: %d %+v (nothing on /data yet, no overview)", code, r)
	}
	select {
	case k := <-done:
		if k.id != 1 {
			t.Fatalf("job for track %d", k.id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("deck B: the job did not finish")
	}
	if n := measured.Load(); n != 0 {
		t.Fatalf("deck B measured %d tracks; the card had them", n)
	}
	for id := int64(1); id <= 3; id++ {
		if l, ok := tdLUFS(t, b, id); !ok || l != -8-float64(id) {
			t.Fatalf("deck B, track %d: %v %v", id, l, ok)
		}
	}
	// The next load is answered from deck B's own copy.
	if _, r := tgPost(t, srv.URL, fmt.Sprintf("deck=2&play=0&line=0&databaseUuid=%s&trackId=2", tdUUID)); !r.Known || r.Source != analyzer.LoudnessBS1770 || r.LUFS != -10 {
		t.Fatalf("deck B's second load: %+v", r)
	}
	st := tgRunBackfillAt(t, srv.URL)
	if st.Have != 3 || st.Total != 0 || measured.Load() != 0 {
		t.Fatalf("deck B's backfill: %+v, measured %d", st, measured.Load())
	}

	// Deck B measures track 3 again after the file changed; the card and then deck A follow.
	if err := os.WriteFile(f.files[3], tgTone(-30, 0.5, false), 0o644); err != nil {
		t.Fatal(err)
	}
	f.clock.add(time.Hour)
	f.measure(t, b, 3, -30)
	if res := b.sync(t, f); !res.wrote || res.exported != 1 {
		t.Fatalf("deck B's export: %+v", res)
	}
	if res := a.sync(t, f); res.imported != 1 || res.wrote {
		t.Fatalf("deck A's import: %+v", res)
	}
	if l, _ := tdLUFS(t, a, 3); l != -30 {
		t.Fatalf("deck A, track 3: %v", l)
	}
	// Nothing left to trade: neither deck writes again.
	for _, d := range []*tdDeck{a, b, a} {
		if res := d.sync(t, f); res.wrote || res.imported != 0 {
			t.Fatalf("deck %s after both synced: %+v", d.name, res)
		}
	}
}

// A fresh deck knows nothing until its first load imports a guess from a card written by an older version.
func TestTrackGainFirstLoadMeasuresGuessFromCard(t *testing.T) {
	f := newTdFix(t, 1)
	b := f.deck(t, "B")
	guess := analyzer.LoudnessEntry{TrackLoudness: analyzer.TrackLoudness{LUFS: -7, PeakDB: -1, PeakKnown: true, Source: analyzer.LoudnessBS1770},
		Stamp: tdStamp(t, f.files[1]), When: time.Now().Unix() - 60, Guess: true}
	// Recreate the legacy v1 record with the g flag, independently of the current writer.
	guess.Guess = false
	raw, err := analyzer.EncodeDriveLoudness(tdUUID, map[int64]analyzer.LoudnessEntry{1: guess})
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(raw, []byte("\n"))
	if len(lines) != 4 {
		t.Fatalf("unexpected legacy fixture layout: %d lines", len(lines))
	}
	payload := fmt.Sprintf("%s\n%s,\"g\":true}\n", lines[0], bytes.TrimSuffix(lines[1], []byte("}")))
	raw = []byte(fmt.Sprintf("%s{\"end\":1,\"crc32\":\"%08x\"}\n", payload, crc32.ChecksumIEEE([]byte(payload))))
	if err := os.MkdirAll(filepath.Dir(f.drivePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.drivePath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if m := f.driveCopy(t); !m[1].Guess {
		t.Fatalf("legacy guess was lost: %+v", m)
	}
	var measured atomic.Int32
	done := make(chan struct{}, 1)
	b.s.trackGainQ = newTrackGainQueue(trackGainQueueSeams{
		guard: func() *resourceguard.Guard { return resourceguard.New(resourceguard.Config{Disabled: true}) },
		measure: func(string, analyzer.Ticker) (analyzer.FileLoudness, error) {
			measured.Add(1)
			return analyzer.FileLoudness{LUFS: -23, PeakDB: -2}, nil
		},
		busy:        func(bool) (bool, string) { return false, "" },
		done:        func(_ *trackGainJob, _ *analyzer.TrackLoudness) { done <- struct{}{} },
		driveImport: b.s.loudnessDriveImportUUID,
	})
	srv := httptest.NewServer(b.s)
	t.Cleanup(func() { srv.Close(); b.s.trackGainQ.close() })
	code, r := tgPost(t, srv.URL, fmt.Sprintf("deck=1&play=0&line=0&databaseUuid=%s&trackId=1", tdUUID))
	if code != 200 || r.Known {
		t.Fatalf("first load: %d %+v (no local reading yet)", code, r)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("first job did not finish")
	}
	if e, ok := analyzer.LookupLoudnessEntry(tdUUID, 1); !ok || e.Guess || e.LUFS != -23 || measured.Load() != 1 {
		t.Fatalf("measurements=%d, reading=%+.2f LUFS, guess=%v, present=%v; want one measurement at -23 LUFS", measured.Load(), e.LUFS, e.Guess, ok)
	}
}

// After a new export deck A keeps file-only guesses locally. The song is heard on deck A and
// is as loud as it was: the card says so from then on, and deck B takes a reading that needs no second measurement.
func TestLoudnessDriveAHeardGuessIsMeasuredForTheOthersToo(t *testing.T) {
	f := newTdFix(t, 3)
	a := f.deck(t, "A")
	guess := analyzer.LoudnessEntry{TrackLoudness: analyzer.TrackLoudness{LUFS: -11, PeakDB: -1, PeakKnown: true, Source: analyzer.LoudnessBS1770},
		Stamp: tdStamp(t, f.files[1]), When: time.Now().Unix() - 60, Guess: true}
	other := guess
	other.Stamp = tdStamp(t, f.files[2])
	a.use()
	if n, err := analyzer.ImportLoudness(tdUUID, map[int64]analyzer.LoudnessEntry{1: guess, 2: other},
		func(int64, analyzer.LoudnessEntry, bool, analyzer.LoudnessEntry) bool { return true }); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	f.measure(t, a, 3, -13)
	if res := a.sync(t, f); !res.wrote || res.exported != 1 {
		t.Fatalf("a provisional reading left the deck: exported %d readings, want only the measured one", res.exported)
	}
	if m := f.driveCopy(t); len(m) != 1 || m[3].LUFS != -13 || m[3].Guess {
		t.Fatalf("first card copy: %+v", m)
	}
	b := f.deck(t, "B")
	if res := b.sync(t, f); res.imported != 1 {
		t.Fatalf("deck B's import: %+v", res)
	}
	f.measure(t, a, 1, -11)
	if res := a.sync(t, f); !res.wrote {
		t.Fatalf("deck A has heard track 1: %+v", res)
	}
	if m := f.driveCopy(t); len(m) != 2 || m[1].Guess || m[1].LUFS != -11 {
		t.Fatalf("the card: %+v", m)
	}
	a.use()
	if e, ok := analyzer.LookupLoudnessEntry(tdUUID, 2); !ok || !e.Guess {
		t.Fatalf("an unheard guess must still be present locally: %+v", e)
	}
	if res := b.sync(t, f); res.imported != 1 {
		t.Fatalf("deck B did not import the newly measured row: %+v", res)
	}
	b.use()
	if e, ok := analyzer.LookupLoudnessEntry(tdUUID, 1); !ok || e.Guess || e.LUFS != -11 {
		t.Fatalf("deck B, track 1: %v %+v", ok, e)
	}
	for _, d := range []*tdDeck{a, b, a} {
		if res := d.sync(t, f); res.wrote || res.imported != 0 {
			t.Fatalf("deck %s after both synced: %+v", d.name, res)
		}
	}
}

// tdLog collects log lines from every goroutine.
type tdLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *tdLog) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *tdLog) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func tgRunBackfillAt(t *testing.T, url string) trackGainBackfillStatus {
	t.Helper()
	if code, _ := tgBackfill(t, url, "POST"); code != http.StatusAccepted {
		t.Fatalf("backfill start: %d", code)
	}
	return tgWaitBackfill(t, url, "done")
}

// Existing readings migrate to the card on the first pass: lines of older EngineX versions (no time) included. A
// streamed row's reading stays on the deck, a reading of a track the card's library deleted is not handed to it, and
// one of a track newer than the library's mark is.
func TestLoudnessDriveMigratesExistingReadings(t *testing.T) {
	f := newTdFix(t, 2)
	a := f.deck(t, "A")
	st2 := tdStamp(t, f.files[2])
	old := fmt.Sprintf(`{"t":1,"l":-11,"p":-1}`+"\n"+`{"t":2,"l":-12,"p":-2,"s":%d,"m":%d}`+"\n"+`{"t":999,"l":-9,"p":-1}`+"\n"+`{"t":2000,"l":-7,"p":-1}`+"\n", st2.Size, st2.MTime)
	if err := os.WriteFile(filepath.Join(a.dir, tdUUID+".jsonl"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := analyzer.RecordOwnFileLoudness(tdUUID, 1500, analyzer.FileLoudness{LUFS: -6, PeakDB: -1}, analyzer.FileStamp{Size: 5, MTime: 6}); err != nil {
		t.Fatal(err)
	}
	res := a.sync(t, f)
	if !res.wrote || res.exported != 3 {
		t.Fatalf("migration: %+v", res)
	}
	got := f.driveCopy(t)
	if len(got) != 3 || got[1].LUFS != -11 || got[1].When != 0 || got[2].Stamp != st2 || got[2000].LUFS != -7 {
		t.Fatalf("card after the migration: %+v", got)
	}
	if _, ok := got[999]; ok {
		t.Fatal("a reading of a deleted track was handed to the card")
	}
	if _, ok := got[1500]; ok {
		t.Fatal("a streamed row's reading left the deck")
	}
	// The deck's own copy is untouched.
	for _, id := range []int64{1, 2, 999, 2000, 1500} {
		if _, ok := tdLUFS(t, a, id); !ok {
			t.Fatalf("deck lost track %d", id)
		}
	}
}

// A card pulled while its copy is being replaced leaves the old copy or the new one, whole, at every step; what the
// cut left behind is cleaned at the next write. A copy that was damaged anyway is never read and is replaced whole.
func TestLoudnessDrivePullMidWrite(t *testing.T) {
	f := newTdFix(t, 3)
	a := f.deck(t, "A")
	f.measure(t, a, 1, -9)
	f.measure(t, a, 2, -10)
	if res := a.sync(t, f); !res.wrote {
		t.Fatalf("first copy: %+v", res)
	}
	f.measure(t, a, 3, -11)
	dir := filepath.Dir(f.drivePath())
	for step := 1; ; step++ {
		a.forget()
		n := 0
		var seen []int
		pulled := func(string) {
			m, st, err := analyzer.ReadDriveLoudness(f.drivePath(), tdUUID)
			if err != nil || st != analyzer.DriveOK || (len(m) != 2 && len(m) != 3) {
				t.Fatalf("at a cut: %v %v (%d readings)", st, err, len(m))
			}
			seen = append(seen, len(m))
			n++
			if n == step {
				panic("pulled")
			}
		}
		restore := rbstate.SetCutHooks(pulled, pulled)
		completed := func() (ok bool) {
			defer func() {
				if r := recover(); r != nil {
					ok = false
				}
			}()
			a.sync(t, f)
			return true
		}()
		restore()
		m := f.driveCopy(t)
		if len(m) != 2 && len(m) != 3 {
			t.Fatalf("after a pull at step %d: %d readings", step, len(m))
		}
		if completed {
			if len(m) != 3 || step < 3 {
				t.Fatalf("the replace finished at step %d with %d readings (cuts seen %v)", step, len(m), seen)
			}
			break
		}
		if step > 20 {
			t.Fatal("no end to the cut steps")
		}
	}
	a.forget()
	a.sync(t, f)
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || len(f.driveCopy(t)) != 3 {
		t.Fatalf("left in the readings folder: %v", entries)
	}

	// A copy cut in half (damaged anyway): nothing read from it, the deck's copy untouched, replaced whole.
	b, _ := os.ReadFile(f.drivePath())
	if err := os.WriteFile(f.drivePath(), b[:len(b)/2], 0o644); err != nil {
		t.Fatal(err)
	}
	c := f.deck(t, "C")
	f.measure(t, c, 1, -20)
	res := c.sync(t, f)
	if res.state != analyzer.DriveDamaged || res.imported != 0 || !res.wrote {
		t.Fatalf("over a damaged copy: %+v", res)
	}
	if got := f.driveCopy(t); len(got) != 1 || got[1].LUFS != -20 {
		t.Fatalf("replaced copy: %+v", got)
	}
}

// A read-only or full card, one being ejected, one rb-bridge holds, or one whose readings folder is a link: the
// deck keeps its own copy and says why once, not on every pass. A read-only card still hands its readings over.
func TestLoudnessDriveReadOnlyFullOrUnwritable(t *testing.T) {
	logs := &tdLog{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f := newTdFix(t, 3)
	a := f.deck(t, "A")
	var ro bool
	var avail uint64 = 1 << 30
	oldStatfs := loudnessDriveStatfs
	loudnessDriveStatfs = func(p string, st *unix.Statfs_t) error {
		if err := unix.Statfs(p, st); err != nil {
			return err
		}
		if ro {
			st.Flags |= unix.ST_RDONLY
		}
		st.Bavail, st.Bsize = avail, 1
		return nil
	}
	t.Cleanup(func() { loudnessDriveStatfs = oldStatfs })

	ro = true
	for id := int64(1); id <= 3; id++ {
		f.measure(t, a, id, -9)
		a.forget()
		if res := a.sync(t, f); res.wrote || res.skip != "read-only" {
			t.Fatalf("read-only card: %+v", res)
		}
	}
	if _, err := os.Stat(f.drivePath()); !os.IsNotExist(err) {
		t.Fatalf("written to a read-only card: %v", err)
	}
	if n := strings.Count(logs.String(), "not written: read-only"); n != 1 {
		t.Fatalf("read-only said %d times:\n%s", n, logs.String())
	}
	// A read-only card with another deck's copy still hands it over.
	f.putDrive(t, map[int64]analyzer.LoudnessEntry{1: {TrackLoudness: analyzer.TrackLoudness{LUFS: -4, PeakDB: -1}, Stamp: tdStamp(t, f.files[1]), When: f.clock.now().Unix() + 60}})
	b := f.deck(t, "B")
	if n := b.s.loudnessDriveImportUUID(context.Background(), tdUUID); n != 1 {
		t.Fatalf("import from a read-only card: %d", n)
	}
	if l, _ := tdLUFS(t, b, 1); l != -4 {
		t.Fatalf("deck B, track 1: %v", l)
	}
	if err := os.Remove(f.drivePath()); err != nil {
		t.Fatal(err)
	}

	ro, avail = false, 1000
	a.forget()
	if res := a.sync(t, f); res.wrote || res.skip != "full" {
		t.Fatalf("full card: %+v", res)
	}
	avail = 1 << 30

	ej := prolink.EjectingMark(f.vol)
	if err := os.WriteFile(ej, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	a.forget()
	if res := a.sync(t, f); res.wrote || res.skip != "ejecting" {
		t.Fatalf("card being ejected: %+v", res)
	}
	os.Remove(ej)

	unlock, err := rbstate.LockVolume(f.vol, 0)
	if err != nil {
		t.Fatal(err)
	}
	a.forget()
	if res := a.sync(t, f); res.wrote {
		t.Fatalf("written while rb-bridge holds the card: %+v", res)
	}
	unlock()
	if res := a.sync(t, f); !res.wrote { // not refused for later: the next pass writes
		t.Fatalf("after rb-bridge let go: %+v", res)
	}

	// A link where the readings folder should be: nothing lands where it points, nothing is read from it.
	elsewhere := t.TempDir()
	os.RemoveAll(filepath.Join(f.vol, "Engine Library", ".enginex"))
	if err := os.Symlink(elsewhere, filepath.Join(f.vol, "Engine Library", ".enginex")); err != nil {
		t.Skip("no symlinks:", err)
	}
	a.forget()
	if res := a.sync(t, f); res.wrote || res.imported != 0 {
		t.Fatalf("through a link: %+v", res)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Fatalf("written through a link: %v", entries)
	}
}

// The merge per track: the reading that stands for the file as it is now beats one that does not, then the newer one
// wins; two decks with different readings of the same time settle on one, and the card is written once.
func TestLoudnessDriveMergeUsesValidFor(t *testing.T) {
	f := newTdFix(t, 4)
	a := f.deck(t, "A")
	now := f.clock.now().Unix()
	cur := func(id int64) analyzer.FileStamp { return tdStamp(t, f.files[id]) }
	stale := analyzer.FileStamp{Size: 1, MTime: 1}
	entry := func(lufs float64, st analyzer.FileStamp, when int64) analyzer.LoudnessEntry {
		return analyzer.LoudnessEntry{TrackLoudness: analyzer.TrackLoudness{LUFS: lufs, PeakDB: -1}, Stamp: st, When: when}
	}
	// The deck's copy.
	deckLines := map[int64]analyzer.LoudnessEntry{
		1: entry(-21, stale, now+900),  // newer, of the old file
		2: entry(-22, cur(2), now+100), // of the file as it is
		3: entry(-23, cur(3), now+50),
	}
	a.use()
	if n, err := analyzer.ImportLoudness(tdUUID, deckLines, func(int64, analyzer.LoudnessEntry, bool, analyzer.LoudnessEntry) bool { return true }); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	f.putDrive(t, map[int64]analyzer.LoudnessEntry{
		1: entry(-11, cur(1), now+100), // of the file as it is, older
		2: entry(-12, stale, now+900),  // newer, of the old file
		3: entry(-13, cur(3), now+60),  // both stand: the newer
	})
	res := a.sync(t, f)
	if res.imported != 2 || res.exported != 1 || !res.wrote {
		t.Fatalf("merge: %+v", res)
	}
	for id, want := range map[int64]float64{1: -11, 2: -22, 3: -13} {
		if l, _ := tdLUFS(t, a, id); l != want {
			t.Errorf("deck, track %d: %v, want %v", id, l, want)
		}
		if got := f.driveCopy(t)[id]; got.LUFS != want {
			t.Errorf("card, track %d: %v, want %v", id, got.LUFS, want)
		}
	}

	// Two decks, two library-analysis readings of track 4 without a time: the copies settle on one.
	a.use()
	analyzer.ImportLoudness(tdUUID, map[int64]analyzer.LoudnessEntry{4: entry(-10, analyzer.FileStamp{}, 0)}, func(int64, analyzer.LoudnessEntry, bool, analyzer.LoudnessEntry) bool { return true })
	a.forget()
	if res := a.sync(t, f); !res.wrote {
		t.Fatalf("deck A, track 4: %+v", res)
	}
	b := f.deck(t, "B")
	analyzer.ImportLoudness(tdUUID, map[int64]analyzer.LoudnessEntry{4: entry(-11, analyzer.FileStamp{}, 0)}, func(int64, analyzer.LoudnessEntry, bool, analyzer.LoudnessEntry) bool { return true })
	before, _ := os.ReadFile(f.drivePath())
	resB := b.sync(t, f)
	after, _ := os.ReadFile(f.drivePath())
	if resB.wrote || !bytes.Equal(before, after) {
		t.Fatalf("deck B rewrote the card over a tie: %+v", resB)
	}
	la, _ := tdLUFS(t, a, 4)
	lb, _ := tdLUFS(t, b, 4)
	if la != lb {
		t.Fatalf("track 4: deck A %v, deck B %v", la, lb)
	}
	a.forget()
	if res := a.sync(t, f); res.wrote {
		t.Fatalf("deck A wrote again: %+v", res)
	}
}

// The #504 prune drops a deleted track's reading from the card's copy too, under the same rules; a track newer than the
// library's mark keeps it. A card that cannot be written keeps the reading, and it is never handed back to the deck.
func TestLoudnessDrivePruneBothCopies(t *testing.T) {
	f := newTdFix(t, 2)
	a := f.deck(t, "A")
	es := map[int64]analyzer.LoudnessEntry{}
	for _, id := range []int64{1, 2, 99, 2000} {
		es[id] = analyzer.LoudnessEntry{TrackLoudness: analyzer.TrackLoudness{LUFS: -float64(id%50) - 1, PeakDB: -1}, When: 5}
	}
	f.putDrive(t, es)
	a.use()
	analyzer.ImportLoudness(tdUUID, es, func(int64, analyzer.LoudnessEntry, bool, analyzer.LoudnessEntry) bool { return true })
	a.s.trackGainPruneLibrary(context.Background(), tdUUID)
	got := f.driveCopy(t)
	if _, ok := got[99]; ok || len(got) != 3 {
		t.Fatalf("card after the prune: %v", got)
	}
	if _, ok := tdLUFS(t, a, 99); ok {
		t.Fatal("deck kept the deleted track's reading")
	}
	if _, ok := tdLUFS(t, a, 2000); !ok {
		t.Fatal("deck dropped a track newer than the mark")
	}

	// Read-only: the card keeps the reading, and the deck does not take it back.
	f.putDrive(t, es)
	oldStatfs := loudnessDriveStatfs
	loudnessDriveStatfs = func(p string, st *unix.Statfs_t) error {
		err := unix.Statfs(p, st)
		st.Flags |= unix.ST_RDONLY
		return err
	}
	t.Cleanup(func() { loudnessDriveStatfs = oldStatfs })
	a.s.trackGainPruneLibrary(context.Background(), tdUUID)
	if _, ok := f.driveCopy(t)[99]; !ok {
		t.Fatal("a read-only card was pruned")
	}
	a.forget()
	a.sync(t, f)
	if _, ok := tdLUFS(t, a, 99); ok {
		t.Fatal("the deleted track's reading came back from a read-only card")
	}
}

// The setting: on by default, off from the Web Console (loudness_on_drive=0): then the card is neither read nor written.
func TestLoudnessDriveSetting(t *testing.T) {
	f := newTdFix(t, 1)
	a := f.deck(t, "A")
	if !a.s.loadUI().LoudnessOnDrive {
		t.Fatal("off by default")
	}
	rec := httptest.NewRecorder()
	a.s.uiUpdate(rec, httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?loudnessOnDrive=0", nil))
	var v struct {
		On *bool `json:"loudnessOnDrive"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.On == nil || *v.On {
		t.Fatalf("turn off: %d %s", rec.Code, rec.Body.String())
	}
	conf, _ := os.ReadFile(filepath.Join(a.s.cfg.UIDir, "settings.conf"))
	if !strings.Contains(string(conf), "loudness_on_drive=0\n") {
		t.Fatalf("settings.conf:\n%s", conf)
	}
	f.measure(t, a, 1, -9)
	if res := a.sync(t, f); res.wrote || res.uuid != "" {
		t.Fatalf("off, synced anyway: %+v", res)
	}
	f.putDrive(t, map[int64]analyzer.LoudnessEntry{1: {TrackLoudness: analyzer.TrackLoudness{LUFS: -3, PeakDB: -1}, When: 1 << 40}})
	if n := a.s.loudnessDriveImportUUID(context.Background(), tdUUID); n != 0 {
		t.Fatalf("off, imported %d", n)
	}
	rec = httptest.NewRecorder()
	a.s.uiUpdate(rec, httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?loudnessOnDrive=maybe", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad value: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	a.s.uiUpdate(rec, httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?loudnessOnDrive=1", nil))
	if conf, _ := os.ReadFile(filepath.Join(a.s.cfg.UIDir, "settings.conf")); strings.Contains(string(conf), "loudness_on_drive") {
		t.Fatalf("on is the default and not written:\n%s", conf)
	}
	html, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-toggle="loudnessOnDrive"`, `tLoudnessOnDrive:['Loudness on the music drive',`, `sLoudnessOnDrive:['`} {
		if !bytes.Contains(html, []byte(want)) {
			t.Errorf("index.html lacks %s", want)
		}
	}
}

// Nothing is written to a card while a deck plays, loads or is browsed; the next pass writes once the decks rest.
func TestLoudnessDriveWaitsForTheDecks(t *testing.T) {
	f := newTdFix(t, 1)
	a := f.deck(t, "A")
	f.measure(t, a, 1, -9)
	trackGainState.Lock()
	trackGainSetPlayLocked(0, trackGainPlaying)
	trackGainState.Unlock()
	if res := a.sync(t, f); res.wrote || res.skip != "deck playing" {
		t.Fatalf("while a deck plays: %+v", res)
	}
	a.s.loudnessDrivePass(context.Background(), nil)
	if _, err := os.Stat(f.drivePath()); !os.IsNotExist(err) {
		t.Fatalf("written while a deck plays: %v", err)
	}
	trackGainState.Lock()
	trackGainSetPlayLocked(0, trackGainStopped)
	trackGainState.Unlock()
	a.s.loudnessDrivePass(context.Background(), nil)
	if got := f.driveCopy(t); got[1].LUFS != -9 {
		t.Fatalf("after the decks stopped: %+v", got)
	}
}

// The deck activity file outlives the test that wrote it (10 s): the passes of these tests must not see it. This was the
// "drive copy: absent" of TestLoudnessDriveWaitsForTheDecks and ...CopyOfTheLibraryOnAnotherDrive in full runs.
func TestLoudnessDriveFixtureIgnoresAnotherTestsDecks(t *testing.T) {
	t.Cleanup(bridge.SetPriorityDirForTest(t.TempDir()))
	bridge.NewPriorityQueue().UpdateDeckState(true, true, time.Now())
	if _, loading, fresh := bridge.DeckActivityState(); !loading || !fresh {
		t.Fatal("the other test's deck is not loading")
	}
	f := newTdFix(t, 1)
	a := f.deck(t, "A")
	f.measure(t, a, 1, -9)
	a.s.loudnessDrivePass(context.Background(), nil)
	if got := f.driveCopy(t); got[1].LUFS != -9 {
		t.Fatalf("card: %+v", got)
	}
}

// A copy of the library on another drive (same uuid) gets the readings too, and a deck with only that drive finds them.
func TestLoudnessDriveCopyOfTheLibraryOnAnotherDrive(t *testing.T) {
	f := newTdFix(t, 2)
	a := f.deck(t, "A")
	f.measure(t, a, 1, -9)
	f.measure(t, a, 2, -10)
	vol2 := filepath.Join(f.media, "BACKUP")
	tdLibrary(t, vol2, tdUUID, 2, nil)
	a.s.loudnessDrivePass(context.Background(), nil)
	for _, vol := range []string{f.vol, vol2} {
		m, st, err := analyzer.ReadDriveLoudness(analyzer.DriveLoudnessPath(vol, tdUUID), tdUUID)
		if st != analyzer.DriveOK || err != nil || len(m) != 2 {
			t.Fatalf("%s: %v %v %d", vol, st, err, len(m))
		}
	}
	os.RemoveAll(f.vol)
	b := f.deck(t, "B")
	if n := b.s.loudnessDriveImportUUID(context.Background(), tdUUID); n != 2 {
		t.Fatalf("deck B from the backup drive: %d", n)
	}
	// The deck's own libraries never get a drive copy.
	if b.s.onMountedDrive(filepath.Join(b.s.shadow.dataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library/Database2/m.db")) {
		t.Fatal("the internal library counted as a drive")
	}
}

// The periodic pass starts its guarded thread only for work: a synced library is not due until the deck's copy or the
// card's changes (a few stat calls a tick otherwise).
func TestLoudnessDriveDueOnlyAfterAChange(t *testing.T) {
	f := newTdFix(t, 3)
	a := f.deck(t, "A")
	mdb := filepath.Join(f.vol, "Engine Library", "Database2", "m.db")
	if !a.s.loudnessDriveDue(mdb) {
		t.Fatal("a library never seen is not due")
	}
	f.measure(t, a, 1, -9)
	a.sync(t, f)
	if a.s.loudnessDriveDue(mdb) {
		t.Fatal("due right after a sync")
	}
	f.measure(t, a, 2, -10)
	if !a.s.loudnessDriveDue(mdb) {
		t.Fatal("not due after a new reading")
	}
	a.sync(t, f)
	if a.s.loudnessDriveDue(mdb) {
		t.Fatal("due after the second sync")
	}
	b := f.deck(t, "B")
	f.measure(t, b, 3, -30) // a track the card lacks
	if res := b.sync(t, f); !res.wrote {
		t.Fatalf("deck B did not write the card: %+v", res)
	}
	a.use()
	if !a.s.loudnessDriveDue(mdb) {
		t.Fatal("not due after another deck wrote the card")
	}
}

// While a deck plays (or the DJ browses), the pass still takes the card's readings (a small read, as a load's own
// measurement may read a whole file then), but writes nothing; while a deck loads, it does not touch the card.
func TestLoudnessDriveImportsWhileADeckPlays(t *testing.T) {
	f := newTdFix(t, 2)
	f.putDrive(t, map[int64]analyzer.LoudnessEntry{1: {TrackLoudness: analyzer.TrackLoudness{LUFS: -5, PeakDB: -1}, Stamp: tdStamp(t, f.files[1]), When: 7}})
	before, _ := os.ReadFile(f.drivePath())
	a := f.deck(t, "A")
	f.measure(t, a, 2, -10)
	trackGainState.Lock()
	trackGainSetPlayLocked(0, trackGainLoading)
	trackGainState.Unlock()
	a.s.loudnessDrivePass(context.Background(), nil)
	if _, ok := tdLUFS(t, a, 1); ok {
		t.Fatal("the card was read while a deck loads")
	}
	trackGainState.Lock()
	trackGainSetPlayLocked(0, trackGainPlaying)
	trackGainState.Unlock()
	a.s.loudnessDrivePass(context.Background(), nil)
	if l, ok := tdLUFS(t, a, 1); !ok || l != -5 {
		t.Fatalf("while a deck plays, track 1: %v %v", l, ok)
	}
	if after, _ := os.ReadFile(f.drivePath()); !bytes.Equal(before, after) {
		t.Fatal("the card was written while a deck plays")
	}
	trackGainState.Lock()
	trackGainSetPlayLocked(0, trackGainStopped)
	trackGainState.Unlock()
	a.s.loudnessDrivePass(context.Background(), nil)
	if got := f.driveCopy(t); len(got) != 2 || got[2].LUFS != -10 {
		t.Fatalf("after the decks stopped: %+v", got)
	}
}

func TestLoudnessDriveDueDuringConcurrentImport(t *testing.T) {
	f := newTdFix(t, 1)
	a := f.deck(t, "A")
	mdb := filepath.Join(f.vol, "Engine Library", "Database2", "m.db")
	mdbSig := fileSigOf(mdb)
	state := &a.s.loudDrive
	a.s.loudnessDriveRemember(mdb, mdbSig, tdUUID, fileSig{}, fileSig{}, true, false)
	begin := make(chan struct{})
	var done sync.WaitGroup
	done.Add(2)
	go func() {
		defer done.Done()
		<-begin
		for range 2500 {
			a.s.loudnessDriveDue(mdb)
		}
	}()
	go func() {
		defer done.Done()
		<-begin
		for range 2500 {
			a.s.loudnessDriveRemember(mdb, mdbSig, tdUUID, fileSig{}, fileSig{}, true, false)
		}
	}()
	close(begin)
	done.Wait()
	state.mu.Lock()
	have := state.libs[mdb]
	state.mu.Unlock()
	if have == nil || have.uuid != tdUUID {
		t.Fatal("the last snapshot disappeared")
	}
}
