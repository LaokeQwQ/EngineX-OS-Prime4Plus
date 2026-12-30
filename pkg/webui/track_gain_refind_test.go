package webui

import (
	"bytes"
	"database/sql"
	"fmt"
	"hash/crc32"
	"log"
	"math"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

const (
	rfUUID  = "7a6b5c4d-5540-4a1b-8c2d-0123456789cc"
	rfUUID2 = "7a6b5c4d-5540-4a1b-8c2d-0123456789dd"
)

// rfSong is a song's file: size bytes that are nobody else's.
func rfSong(name string, size int) []byte {
	return bytes.Repeat([]byte(name+"|"), size/len(name)+1)[:size]
}

// rfLUFS is what "measuring" a file gives: the same content, the same sound.
func rfLUFS(b []byte) float64 { return -6 - float64(crc32.ChecksumIEEE(b)%1200)/100 }

// rfCard is a card as Engine DJ leaves it after an export: the library uuid with the songs, numbered from first on in the order of names, and their
// files, all of the time at.
func rfCard(t *testing.T, vol, uuid string, first int64, at time.Time, names []string, songs map[string][]byte) {
	t.Helper()
	lib := filepath.Join(vol, "Engine Library")
	os.RemoveAll(filepath.Join(lib, "Database2"))
	os.RemoveAll(filepath.Join(lib, "Music"))
	for _, d := range []string{"Database2", "Music"} {
		if err := os.MkdirAll(filepath.Join(lib, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(lib, "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := func(q string, a ...any) {
		t.Helper()
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatal(q, err)
		}
	}
	run(`CREATE TABLE Information(id INTEGER PRIMARY KEY, uuid TEXT)`)
	run(`CREATE TABLE Track(id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT, filename TEXT)`)
	run(`INSERT INTO Information(uuid) VALUES(?)`, uuid)
	for i, n := range names {
		p := filepath.Join(lib, "Music", n+".mp3")
		if err := os.WriteFile(p, songs[n], 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at.Add(time.Duration(i)*7*time.Second)); err != nil {
			t.Fatal(err)
		}
		run(`INSERT INTO Track VALUES(?, ?, ?)`, first+int64(i), "Music/"+n+".mp3", n+".mp3")
	}
}

// rfDeck is a deck whose measurements are counted and take no time.
type rfDeck struct {
	*tdDeck
	q     *trackGainQueue
	mu    sync.Mutex
	heard []string // the songs it measured
}

func newRfDeck(t *testing.T, media string) *rfDeck {
	t.Helper()
	noOtherTestsDecks(t)
	oldDir := analyzer.LoudnessDir
	t.Cleanup(func() { analyzer.LoudnessDir = oldDir })
	d := &rfDeck{tdDeck: (&tdFix{media: media}).deck(t, "unit")}
	d.q = d.s.trackGainQueue()
	d.q.guard = func() *resourceguard.Guard { return resourceguard.New(resourceguard.Config{Disabled: true}) }
	d.q.busy = func(bool) (bool, string) { return false, "" }
	d.q.holdPoll = time.Millisecond
	d.q.measure = func(p string, _ analyzer.Ticker) (analyzer.FileLoudness, error) {
		b, err := os.ReadFile(p)
		d.mu.Lock()
		d.heard = append(d.heard, filepath.Base(p))
		d.mu.Unlock()
		return analyzer.FileLoudness{LUFS: rfLUFS(b), PeakDB: -1}, err
	}
	return d
}

// rest waits until the queue and the passes beside it are through.
func (d *rfDeck) rest(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		d.q.mu.Lock()
		on := d.q.worker || d.q.bf.state == "scanning" || d.q.bf.state == "running"
		d.q.mu.Unlock()
		d.s.refind.mu.Lock()
		on = on || len(d.s.refind.running) > 0
		d.s.refind.mu.Unlock()
		if !on {
			return
		}
	}
	t.Fatal("the queue does not come to rest")
}

// load asks for the reading of song name (row id) as a load does, and waits for it.
func (d *rfDeck) load(t *testing.T, vol, uuid string, id int64, name string) {
	t.Helper()
	d.q.enqueue(&trackGainJob{key: trackGainKey{uuid, id}, file: filepath.Join(vol, "Engine Library", "Music", name+".mp3")})
	d.rest(t)
}

func (d *rfDeck) measured() int { d.mu.Lock(); defer d.mu.Unlock(); return len(d.heard) }

// has says whether song name (row id) has the reading of its own sound, valid for its file as it is now.
func (d *rfDeck) has(t *testing.T, vol, uuid string, id int64, name string) bool {
	t.Helper()
	p := filepath.Join(vol, "Engine Library", "Music", name+".mp3")
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	e, ok := analyzer.LookupLoudnessEntry(uuid, id)
	if ok && e.ValidFor(fi, false) && !analyzer.SameSound(e.TrackLoudness, analyzer.TrackLoudness{LUFS: rfLUFS(b), PeakDB: -1}) {
		t.Fatalf("%s has the reading of another sound: %.2f, its own is %.2f", name, e.LUFS, rfLUFS(b))
	}
	return ok && e.ValidFor(fi, false)
}

func rfSongs(n int) ([]string, map[string][]byte) {
	var names []string
	songs := map[string][]byte{}
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("song%02d", i)
		names = append(names, name)
		songs[name] = rfSong(name, 4000+37*i)
	}
	return names, songs
}

// Discussion 554: a card of 30 songs, all measured, is exported again with one song less and two new ones. The old songs have new numbers and new file
// times. Three loads measure their songs; then every other old song has its reading back, unmeasured, and only the new ones are still to be measured.
// Before, each of the 31 was measured again.
func TestTrackGainReadingsComeBackAfterANewExport(t *testing.T) {
	then := time.Date(2026, 11, 2, 14, 3, 20, 0, time.UTC)
	for _, c := range []struct {
		name  string
		uuid  string // of the new library
		first int64  // its first number
		at    time.Time
		loads int // songs that are measured before the others come back
	}{
		{"new numbers and new times", rfUUID, 1001, then.Add(54 * 24 * time.Hour), 3},
		{"the old numbers and new times", rfUUID, 1, then.Add(54*24*time.Hour + 5*time.Minute), 3},
		{"another library, new times", rfUUID2, 1, then.Add(54*24*time.Hour + 7*time.Minute), 3},
		{"new numbers, the times are kept", rfUUID, 1001, then, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			media := t.TempDir()
			vol := filepath.Join(media, "CARD")
			names, songs := rfSongs(30)
			rfCard(t, vol, rfUUID, 1, then, names, songs)
			d := newRfDeck(t, media)
			if !d.s.startBackfill(d.q) {
				t.Fatal("no backfill")
			}
			d.rest(t)
			if n := d.measured(); n != 30 {
				t.Fatalf("%d of 30 songs measured at first", n)
			}
			d.s.loudnessDrivePassOver(t.Context(), nil, d.s.loudnessDriveLibraries()) // the card has a copy

			// The export: song04 is gone, two songs are new. The first and the last songs keep their place in the order of the times.
			now := append(append([]string{}, names[:4]...), names[5:]...)
			now = append(now, "new-a", "new-b")
			songs["new-a"], songs["new-b"] = rfSong("new-a", 9001), rfSong("new-b", 9100)
			if c.at.Equal(then) { // the times are kept: each file has the one it had
				rfCard(t, vol, c.uuid, c.first, c.at, now, songs)
				for i, n := range names {
					if i != 4 {
						if err := os.Chtimes(filepath.Join(vol, "Engine Library", "Music", n+".mp3"), then, then.Add(time.Duration(i)*7*time.Second)); err != nil {
							t.Fatal(err)
						}
					}
				}
			} else {
				rfCard(t, vol, c.uuid, c.first, c.at, now, songs)
			}
			d.forget()

			left := func() (n int) {
				for i, name := range now {
					if !d.has(t, vol, c.uuid, c.first+int64(i), name) {
						n++
					}
				}
				return n
			}
			for i := 0; i < c.loads; i++ {
				if n := left(); n < 28 {
					t.Fatalf("after %d loads only %d songs are without a reading: too early to know", i, n)
				}
				at := 10 + i
				d.load(t, vol, c.uuid, c.first+int64(at), now[at])
			}
			if n := left(); n != 2 {
				t.Fatalf("%d songs without a reading after %d loads, want the 2 new ones", n, c.loads)
			}
			if d.s.startBackfill(d.q); true {
				d.rest(t)
			}
			if n, want := d.measured()-30, c.loads+2; n != want || left() != 0 {
				t.Fatalf("%d songs measured after the export (want %d: the loads and the new songs), %d without a reading", n, want, left())
			}
			// Another unit gets every measured current reading, but no unverified guess.
			d.s.loudnessDrivePassOver(t.Context(), nil, d.s.loudnessDriveLibraries())
			m, st, err := analyzer.ReadDriveLoudness(analyzer.DriveLoudnessPath(vol, c.uuid), c.uuid)
			if err != nil || st != analyzer.DriveOK {
				t.Fatalf("the card's copy: %v %v", st, err)
			}
			for i := range now {
				id := c.first + int64(i)
				local, ok := analyzer.LookupLoudnessEntry(c.uuid, id)
				if !ok {
					t.Fatalf("lost local reading for song %d", id)
				}
				portable, present := m[id]
				if portable.Guess || local.Guess && present && portable.Stamp == local.Stamp ||
					!local.Guess && (!present || !analyzer.SameLoudness(portable, local)) {
					t.Fatalf("song %d: local %+v, card %+v", id, local, portable)
				}
			}
		})
	}
}

// "Analyze loudness" on such a card gets there by itself: the first songs are measured, the others have their readings back.
func TestTrackGainBackfillOfANewExportMeasuresAFewSongs(t *testing.T) {
	media := t.TempDir()
	vol := filepath.Join(media, "CARD")
	names, songs := rfSongs(120)
	then := time.Date(2026, 11, 2, 14, 3, 20, 0, time.UTC)
	rfCard(t, vol, rfUUID, 1, then, names, songs)
	d := newRfDeck(t, media)
	d.s.startBackfill(d.q)
	d.rest(t)
	rfCard(t, vol, rfUUID, 5001, then.Add(100*time.Hour+3*time.Minute), names, songs)
	d.forget()
	quick := d.q.measure
	d.q.measure = func(p string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		time.Sleep(25 * time.Millisecond) // on a unit a song takes seconds
		return quick(p, tk)
	}
	d.s.startBackfill(d.q)
	d.rest(t)
	if n := d.measured() - 120; n < 3 || n > 40 {
		t.Fatalf("%d of 120 songs measured again, want a few", n)
	}
	for i, n := range names {
		if !d.has(t, vol, rfUUID, 5001+int64(i), n) {
			t.Fatalf("%s has no reading", n)
		}
	}
}

// A size alone proves nothing: songs whose sound is another one (loops of one length, a master bounced again) are measured, and no reading goes to a
// song when a second one has a file of the same size.
func TestTrackGainReadingsGoToTheirOwnSongsOnly(t *testing.T) {
	then := time.Date(2026, 11, 2, 14, 3, 20, 0, time.UTC)
	t.Run("other sounds of the same sizes", func(t *testing.T) {
		media := t.TempDir()
		vol := filepath.Join(media, "CARD")
		names, songs := rfSongs(12)
		rfCard(t, vol, rfUUID, 1, then, names, songs)
		d := newRfDeck(t, media)
		d.s.startBackfill(d.q)
		d.rest(t)
		for i, n := range names { // every song bounced again: the size stays, the sound does not
			songs[n] = rfSong("bounce"+n, 4000+37*i)
		}
		rfCard(t, vol, rfUUID, 1, then.Add(30*24*time.Hour+time.Minute), names, songs)
		d.forget()
		for i, n := range names {
			d.load(t, vol, rfUUID, int64(i+1), n)
			if got := d.measured() - 12; got != i+1 {
				t.Fatalf("%d measurements after %d loads", got, i+1)
			}
			if !d.has(t, vol, rfUUID, int64(i+1), n) {
				t.Fatalf("%s has no reading of its own", n)
			}
		}
	})
	t.Run("two songs of one size", func(t *testing.T) {
		media := t.TempDir()
		vol := filepath.Join(media, "CARD")
		names, songs := rfSongs(12)
		rfCard(t, vol, rfUUID, 1, then, names, songs)
		d := newRfDeck(t, media)
		d.s.startBackfill(d.q)
		d.rest(t)
		songs["twin"] = rfSong("twin", len(songs["song07"])) // new, and as long as song07
		now := append(append([]string{}, names...), "twin")
		rfCard(t, vol, rfUUID, 101, then.Add(30*24*time.Hour+time.Minute), now, songs)
		d.forget()
		for i := 0; i < 3; i++ {
			d.load(t, vol, rfUUID, 101+int64(i), now[i])
		}
		for i, n := range now {
			want := n != "twin" && n != "song07"
			if got := d.has(t, vol, rfUUID, 101+int64(i), n); got != want {
				t.Errorf("%s: reading %v, want %v", n, got, want)
			}
		}
	})
}

// A replacement at the same path and size on a filesystem with absolute timestamps is still a new file.
func TestTrackGainMeasuresSameSizeReplacement(t *testing.T) {
	for _, action := range []string{"load", "backfill"} {
		t.Run(action, func(t *testing.T) {
			media := t.TempDir()
			vol := filepath.Join(media, "CARD")
			at := time.Unix(1_800_000_000, 0)
			names := []string{"mix"}
			songs := map[string][]byte{"mix": rfSong("old mix", 4000)}
			rfCard(t, vol, rfUUID, 1, at, names, songs)
			d := newRfDeck(t, media)
			d.load(t, vol, rfUUID, 1, "mix")
			if d.measured() != 1 || !d.has(t, vol, rfUUID, 1, "mix") {
				t.Fatal("the old mix was not measured")
			}
			songs["mix"] = rfSong("new mix", len(songs["mix"]))
			p := filepath.Join(vol, "Engine Library", "Music", "mix.mp3")
			if err := os.WriteFile(p, songs["mix"], 0600); err != nil {
				t.Fatal(err)
			}
			d.at(t, vol, "mix", at.Add(time.Hour))
			if action == "load" {
				if r := d.put(t, d.serve(t), vol, "mix"); r.Known {
					t.Errorf("load treated the old %.2f LUFS as known", r.LUFS)
				}
			} else {
				d.s.startBackfill(d.q)
				d.rest(t)
			}
			if n := d.measured() - 1; n != 1 {
				t.Fatalf("%d measurements of the replacement, want 1", n)
			}
			if !d.has(t, vol, rfUUID, 1, "mix") {
				t.Fatal("the replacement has no measurement of its own")
			}
		})
	}
}

// A FAT32 card keeps local times without a zone: the same files are an hour older or newer once the deck has learned its time zone. They stay what
// they are, and nothing is measured again.
func TestTrackGainReadingsStayWhenTheTimeZoneMovesTheFiles(t *testing.T) {
	media := t.TempDir()
	vol := filepath.Join(media, "CARD")
	check := trackGainFATTime
	trackGainFATTime = func(file string) bool { return strings.HasPrefix(file, vol+string(filepath.Separator)) }
	t.Cleanup(func() { trackGainFATTime = check })
	names, songs := rfSongs(8)
	then := time.Date(2026, 11, 2, 14, 3, 20, 0, time.UTC)
	rfCard(t, vol, rfUUID, 1, then, names, songs)
	d := newRfDeck(t, media)
	d.s.startBackfill(d.q)
	d.rest(t)
	for _, off := range []time.Duration{-time.Hour, 5*time.Hour + 45*time.Minute, -11 * time.Hour, time.Second} {
		for i, n := range names {
			p := filepath.Join(vol, "Engine Library", "Music", n+".mp3")
			if err := os.Chtimes(p, then, then.Add(time.Duration(i)*7*time.Second+off)); err != nil {
				t.Fatal(err)
			}
		}
		d.s.startBackfill(d.q)
		d.rest(t)
		if n := d.measured(); n != 8 {
			t.Fatalf("files moved by %s: %d songs measured again", off, n-8)
		}
	}
}

// A card pulled while "Analyze loudness" runs ends the run with one line in the log, not with one for each song (1,243 of them in the log of
// discussion 554) and not with thousands of errors on the screen. Back in the unit, the next run goes on where this one was.
func TestTrackGainBackfillEndsWhenTheCardIsPulled(t *testing.T) {
	media := t.TempDir()
	vol, away := filepath.Join(media, "CARD"), filepath.Join(t.TempDir(), "CARD")
	names, songs := rfSongs(40)
	rfCard(t, vol, rfUUID, 1, time.Date(2026, 11, 2, 14, 3, 20, 0, time.UTC), names, songs)
	d := newRfDeck(t, media)
	quick, pulled := d.q.measure, false
	d.q.measure = func(p string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		fl, err := quick(p, tk)
		if d.measured() == 5 && !pulled {
			pulled = true
			if err := os.Rename(vol, away); err != nil {
				t.Error(err)
			}
		}
		return fl, err
	}
	l := &tdLog{}
	was := log.Writer()
	log.SetOutput(l)
	defer log.SetOutput(was)
	d.s.startBackfill(d.q)
	d.rest(t)
	st := d.q.backfillStatus()
	if st.State != "canceled" || st.Failed > 1 || st.Queued != 0 || d.measured() != 5 {
		t.Errorf("after the pull: %+v, %d measured", st, d.measured())
	}
	if n := strings.Count(l.String(), "no such file"); n > 2 {
		t.Errorf("%d lines about missing files", n)
	}
	if !strings.Contains(l.String(), "CARD was taken out: ") {
		t.Errorf("the log says nothing about the card:\n%s", l.String())
	}
	if err := os.Rename(away, vol); err != nil {
		t.Fatal(err)
	}
	d.s.startBackfill(d.q)
	d.rest(t)
	if st := d.q.backfillStatus(); st.State != "done" || st.Failed != 0 || d.measured() > 41 {
		t.Errorf("with the card back: %+v, %d measured in all", st, d.measured())
	}
	for i, n := range names {
		if !d.has(t, vol, rfUUID, int64(i+1), n) {
			t.Errorf("%s has no reading", n)
		}
	}
}

// put is a LOAD on deck 1 as the screen reports it: what the deck is told at once. After it the queue has come to rest.
func (d *rfDeck) put(t *testing.T, base, vol, name string) trackGainReply {
	t.Helper()
	p := filepath.Join(vol, "Engine Library", "Music", name+".mp3")
	code, r := tgPost(t, base, "deck=1&play=0&uri="+url.QueryEscape("file://"+p))
	if code != 200 {
		t.Fatalf("load of %s: %d", name, code)
	}
	d.rest(t)
	return r
}

func rfNear(a, b float64) bool { return math.Abs(a-b) < 0.005 }

// serve gives the deck's service a door for put, and puts the feed into a folder of the test's own. A measurement takes three seconds there: a deck
// that was stopped so long takes a new gain.
func (d *rfDeck) serve(t *testing.T) string {
	t.Helper()
	feed, now, quick, clock := trackGainFeedPath, trackGainNow, d.q.measure, &tgClock{t: time.Unix(1_800_000_000, 0)}
	trackGainFeedPath, trackGainNow = filepath.Join(t.TempDir(), "track-gain"), clock.now
	d.q.measure = func(p string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		clock.add(3 * time.Second)
		fl, err := quick(p, tk)
		fl.LUFS += 0.0031 // a real measurement has more digits than are stored
		return fl, err
	}
	tgResetState()
	srv := httptest.NewServer(d.s)
	t.Cleanup(func() { srv.Close(); trackGainFeedPath, trackGainNow = feed, now; tgResetState() })
	return srv.URL
}

// at sets the time of a song's file.
func (d *rfDeck) at(t *testing.T, vol, name string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(filepath.Join(vol, "Engine Library", "Music", name+".mp3"), at, at); err != nil {
		t.Fatal(err)
	}
}

// Two loops of one length, written one second apart, and only one was ever heard: after a new export the other one does not get its reading.
func TestTrackGainReadingIsNotGivenToATwin(t *testing.T) {
	then := time.Date(2026, 11, 2, 14, 3, 20, 0, time.UTC)
	for _, apart := range []time.Duration{0, time.Second, 45 * time.Minute, 30 * 24 * time.Hour} {
		t.Run(apart.String(), func(t *testing.T) {
			media := t.TempDir()
			vol := filepath.Join(media, "CARD")
			names := []string{"loop-a", "loop-b", "other"}
			songs := map[string][]byte{"loop-a": rfSong("loop-a", 7000), "loop-b": rfSong("loop-b", 7000), "other": rfSong("other", 7100)}
			card := func(uuid string) {
				rfCard(t, vol, uuid, 1, then, names, songs)
			}
			card(rfUUID)
			d := newRfDeck(t, media)
			d.at(t, vol, "loop-a", then)
			d.at(t, vol, "loop-b", then.Add(apart))
			d.load(t, vol, rfUUID, 1, "loop-a")
			card(rfUUID2)
			d.at(t, vol, "loop-a", then)
			d.at(t, vol, "loop-b", then.Add(apart))
			d.load(t, vol, rfUUID2, 1, "loop-a")
			if e, ok := analyzer.LookupLoudnessEntry(rfUUID2, 2); ok {
				t.Errorf("loop-b was never heard and has a reading: %.2f, its own sound is %.2f", e.LUFS, rfLUFS(songs["loop-b"]))
			}
		})
	}
}

// A master that was bounced again is as long as the old one. Where the other files of the card kept their times it is a new song. On a card that was
// copied anew nobody can tell: it gets the old reading, and its first LOAD measures it. So do the songs whose reading was right; after that all is quiet.
func TestTrackGainReadingFoundByTheFileIsMeasuredAtTheFirstLoad(t *testing.T) {
	then := time.Date(2026, 11, 2, 14, 3, 20, 0, time.UTC)
	for _, copied := range []bool{false, true} {
		t.Run(fmt.Sprintf("copied anew %v", copied), func(t *testing.T) {
			media := t.TempDir()
			vol := filepath.Join(media, "CARD")
			names, songs := rfSongs(12)
			rfCard(t, vol, rfUUID, 1, then, names, songs)
			d := newRfDeck(t, media)
			d.s.startBackfill(d.q)
			d.rest(t)
			base := d.serve(t)
			before := rfLUFS(songs["song07"])
			songs["song07"] = rfSong("louder", len(songs["song07"]))
			now := rfLUFS(songs["song07"])
			at := then
			if copied {
				at = then.Add(30*24*time.Hour + 5*time.Minute)
			}
			rfCard(t, vol, rfUUID2, 101, at, names, songs)
			for i, n := range names { // rfCard dates the files seven seconds apart
				d.at(t, vol, n, at.Add(time.Duration(i)*7*time.Second))
			}
			d.at(t, vol, "song07", then.Add(40*24*time.Hour+400*time.Second))
			d.forget()
			for i := 0; i < 3; i++ {
				d.put(t, base, vol, names[i])
			}
			e, ok := analyzer.LookupLoudnessEntry(rfUUID2, 108)
			if ok != copied || ok && (!e.Guess || !rfNear(e.LUFS, before)) {
				t.Fatalf("the new bounce after the pass: reading %v, %+v", ok, e)
			}
			if e, ok := analyzer.LookupLoudnessEntry(rfUUID2, 106); !ok || !e.Guess || !rfNear(e.LUFS, rfLUFS(songs["song05"])) {
				t.Fatalf("song05 after the pass: %v %+v", ok, e)
			}
			for id := int64(101); id <= 112; id++ {
				if e, ok := analyzer.LookupLoudnessEntry(rfUUID2, id); ok && e.LUFS != math.Round(e.LUFS*100)/100 {
					t.Errorf("%d is stored with all its digits: %v", id, e.LUFS)
				}
			}
			n := d.measured()
			if r := d.put(t, base, vol, "song05"); !r.Known || !rfNear(r.LUFS, rfLUFS(songs["song05"])) {
				t.Fatalf("the deck was told %+v for song05", r)
			}
			if r := d.put(t, base, vol, "song07"); r.Known != copied || copied && !rfNear(r.LUFS, before) {
				t.Fatalf("the deck was told %+v for the new bounce", r)
			}
			if got := d.measured() - n; got != 2 {
				t.Fatalf("%d songs measured at their first load, want 2", got)
			}
			if _, _, lufs, _ := tgFeed(t, 0); !rfNear(float64(lufs), now) {
				t.Errorf("the deck has %.2f after the measurement, the new bounce is %.2f", lufs, now)
			}
			for id, want := range map[int64]float64{106: rfLUFS(songs["song05"]), 108: now} {
				if e, ok := analyzer.LookupLoudnessEntry(rfUUID2, id); !ok || e.Guess || !rfNear(e.LUFS, want) {
					t.Errorf("%d after its first load: %v %+v, want %.2f", id, ok, e, want)
				}
			}
			for _, name := range []string{"song05", "song07"} {
				if r := d.put(t, base, vol, name); !r.Known || !rfNear(r.LUFS, rfLUFS(songs[name])) {
					t.Errorf("the second load of %s: %+v", name, r)
				}
			}
			if got := d.measured() - n; got != 2 {
				t.Errorf("%d songs measured after their second loads, want 2", got)
			}
		})
	}
}

// The pass looks readings up while the queue adds what it measures (the race detector watches).
func TestTrackGainRefindPassBesideTheQueue(t *testing.T) {
	media := t.TempDir()
	vol := filepath.Join(media, "CARD")
	names, songs := rfSongs(200)
	rfCard(t, vol, rfUUID, 1, time.Date(2026, 11, 2, 14, 3, 20, 0, time.UTC), names, songs)
	d := newRfDeck(t, media)
	d.s.trackGainRefind(&trackGainJob{key: trackGainKey{rfUUID, 5000}}, analyzer.FileStamp{Size: 123456, MTime: 1})
	over := make(chan struct{})
	go func() {
		defer close(over)
		d.s.trackGainRefindPass(t.Context(), func() bool { return true }, rfUUID)
	}()
	for i := 0; ; i++ {
		select {
		case <-over:
			return
		default:
			st := analyzer.FileStamp{Size: int64(4000 + 37*(i%200)), MTime: int64(i)}
			d.s.trackGainRefind(&trackGainJob{key: trackGainKey{rfUUID, 6000}}, st)(analyzer.FileLoudness{LUFS: -9, PeakDB: -1})
		}
	}
}

func TestTrackGainRefindDropsOldNegativeCache(t *testing.T) {
	f := newTdFix(t, 1)
	d := f.deck(t, "refind")
	f.measure(t, d, 1, -11)
	// This match seeds the normal refind bookkeeping. Checking an already heard guess cannot start a pass.
	job := &trackGainJob{key: trackGainKey{uuid: tdUUID, id: 1}, file: f.files[1]}
	stamp := tdStamp(t, f.files[1])
	record := d.s.trackGainRefind(job, stamp)
	record(analyzer.FileLoudness{LUFS: -44, PeakDB: -1}) // different sound: initializes state, but does not start background work
	r := &d.s.refind
	d.s.trackGainRefindPass(t.Context(), func() bool { return true }, tdUUID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.nothing) != 1 {
		t.Fatalf("zero-work pass did not record its result: %d", len(r.nothing))
	}
	r.at = time.Now().Add(-2 * trackGainRefindFresh)
	d.s.loudnessFilesLocked()
	if len(r.nothing) != 0 {
		t.Fatalf("refreshed readings still retain %d negative results from the old index", len(r.nothing))
	}
}

func TestTrackGainRefindDoesNotGuessBetweenEqualSizeSongs(t *testing.T) {
	for _, n := range []int{1000, 5000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			media := t.TempDir()
			vol := filepath.Join(media, "CARD")
			wav := tgTone(-11, 0.025, false)
			names, songs := make([]string, n), make(map[string][]byte, n)
			for i := range names {
				name := fmt.Sprintf("take-%05d", i)
				names[i], songs[name] = name, wav
			}
			at := time.Unix(1_800_000_000, 0)
			rfCard(t, vol, rfUUID2, 1, at, names, songs)
			d := newRfDeck(t, media)
			d.s.refind.nothing = map[string]bool{}
			if err := analyzer.RecordFileLoudness(rfUUID, 1, analyzer.FileLoudness{LUFS: -11, PeakDB: -1}, analyzer.FileStamp{Size: int64(len(wav)), MTime: at.AddDate(0, -1, 0).Unix()}); err != nil {
				t.Fatal(err)
			}
			d.s.trackGainRefindPass(t.Context(), func() bool { return true }, rfUUID2)
			if idx, err := analyzer.LoadLoudnessIndex(rfUUID2); err != nil || len(idx) != 0 {
				t.Fatalf("%d equal-size takes: %d guesses, error %v", n, len(idx), err)
			}
		})
	}
}

func TestTrackGainBackfillCanceledWhenLastTrackIsPulled(t *testing.T) {
	media := t.TempDir()
	vol, away := filepath.Join(media, "CARD"), filepath.Join(t.TempDir(), "CARD")
	names, songs := rfSongs(1)
	rfCard(t, vol, rfUUID, 1, time.Unix(1_800_000_000, 0), names, songs)
	d := newRfDeck(t, media)
	quick := d.q.measure
	d.q.measure = func(p string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		fl, err := quick(p, tk)
		if err := os.Rename(vol, away); err != nil {
			t.Error(err)
		}
		return fl, err
	}
	d.s.startBackfill(d.q)
	d.rest(t)
	if st := d.q.backfillStatus(); st.State != "canceled" || st.Failed != 0 || st.Queued != 0 || d.measured() != 1 {
		t.Errorf("after the last track was pulled: state=%s failed=%d queued=%d measured=%d", st.State, st.Failed, st.Queued, d.measured())
	}
}
