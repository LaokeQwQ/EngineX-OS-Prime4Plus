package dbhealer

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// checkedLibrary is a drive with songs analyzed songs whose values are all in order, each with a cover file of its own.
func checkedLibrary(t *testing.T, songs int) (mount, path string) {
	t.Helper()
	path, mount, db := testlibrary.Create(t)
	artDir := filepath.Join(mount, "Engine Library", "Artwork")
	if err := os.MkdirAll(artDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cover := s11JPEG(t, 64, 64, 80, false)
	perf := [][]byte{placeholder(1e7), rawBeats([]marker{{0, 0}, {2205000, 100}}), quickCuesBlobs(44100, false), rawLoop(0, 88200)}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	do := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for id := 1; id <= songs; id++ {
		sum := sha1.Sum(fmt.Appendf(nil, "cover %d", id))
		do(`INSERT INTO AlbumArt(id,hash) VALUES(?,?)`, id+1, sum[:])
		do(`INSERT INTO Track(id,path,filename,fileBytes,isAnalyzed,albumArtId) VALUES(?,?,?,10,1,?)`, id, fmt.Sprintf("../Music/%d.mp3", id), fmt.Sprintf("%d.mp3", id), id+1)
		do(`UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=?,quickCues=?,loops=? WHERE trackId=?`, rawTrack(1e7+int64(id)), perf[0], perf[1], perf[2], perf[3], id)
		if err := os.WriteFile(s11ArtFile(mount, sum[:]), cover, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return mount, path
}

func insert(t *testing.T, mount string) Report {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, err := HealMountDataOnlyContext(ctx, mount, 0)
	if err != nil || !r.Healthy {
		t.Fatalf("healthy=%v err=%v %+v", r.Healthy, err, r.Steps)
	}
	return r
}

// Song by song and cover by cover the same was found in order again at every insertion, and a normal library took all the time there is.
// What was in order and is the same since is not looked at again; what has changed is.
func TestWhatWasInOrderIsNotLookedAtAgain(t *testing.T) {
	const songs = 300
	mount, path := checkedLibrary(t, songs)
	if r := insert(t, mount); r.SongsKnown != 0 || r.CoversKnown != 0 || r.Waveforms != 0 || r.Loops != 0 || r.ReanalysisPending != 0 {
		t.Fatalf("the first insertion: %+v", r)
	}
	was, err := os.Stat(checkedPath(mount))
	if err != nil {
		t.Fatal(err)
	}
	r := insert(t, mount)
	if r.SongsKnown != songs {
		t.Errorf("%d of %d songs were known", r.SongsKnown, songs)
	}
	if now, err := os.Stat(checkedPath(mount)); err != nil || !os.SameFile(was, now) || !was.ModTime().Equal(now.ModTime()) {
		t.Errorf("nothing had changed, and the drive was written to (%v)", err)
	}
	// One in 64 covers is looked at all the same, others each time: a file can be damaged without a new time.
	if r.CoversKnown < songs*9/10 {
		t.Errorf("%d of %d covers were known", r.CoversKnown, songs)
	}

	// A damaged waveform, a pad without its colour and a loop beside its beat, in songs that were in order before.
	pad := quickCuesBlobs(44100, false)
	raw, err := DecodeQCompress(pad)
	if err != nil {
		t.Fatal(err)
	}
	copy(raw[8+1+8:], []byte{0, 200, 10, 10})
	editBlob(t, path, 7, "overviewWaveFormData", []byte{0, 0, 0, 9, 1})
	editBlob(t, path, 8, "quickCues", EncodeQCompress(raw))
	editBlob(t, path, 9, "loops", rawLoop(20, 88220))
	// A cover that is too large, in the place of one that was in order.
	big := s11JPEG(t, 1600, 1600, 60, false)
	sum := sha1.Sum([]byte("cover 10"))
	if err := os.WriteFile(s11ArtFile(mount, sum[:]), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if r = insert(t, mount); r.Waveforms != 1 || r.Loops != 1 || r.Artwork != 1 || r.SongsKnown != songs-3 {
		t.Fatalf("changed songs and a changed cover: waveforms=%d loops=%d covers=%d known=%d", r.Waveforms, r.Loops, r.Artwork, r.SongsKnown)
	}
	if b, err := os.ReadFile(s11ArtFile(mount, sum[:])); err != nil || len(b) >= len(big) {
		t.Fatalf("the large cover is still there: %d bytes, %v", len(b), err)
	}
	db, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var cues []byte
	if err := db.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=8`).Scan(&cues); err != nil {
		t.Fatal(err)
	}
	if raw, err = DecodeQCompress(cues); err != nil || raw[8+1+8] != 255 {
		t.Fatalf("the pad has no colour yet: %v", err)
	}
}

func editBlob(t *testing.T, path string, id int, column string, blob []byte) {
	t.Helper()
	db, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mustExec(t, db, "UPDATE PerformanceData SET "+column+"=? WHERE trackId=?", blob, id)
}

// A cover whose file is damaged and has kept its size and time is found in one of the next 64 insertions.
func TestAKnownCoverIsLookedAtInTurn(t *testing.T) {
	const songs = 300
	mount, _ := checkedLibrary(t, songs)
	insert(t, mount)
	sum := sha1.Sum([]byte("cover 42"))
	file := s11ArtFile(mount, sum[:])
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, bytes.Repeat([]byte{0xA5}, int(st.Size())), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	key := coverKey(filepath.Base(file), info)
	defer func(f func() uint64) { checkedTurn = f }(checkedTurn)
	looked := 0
	for i := range uint64(coverRound) {
		checkedTurn = func() uint64 { return i }
		if mem := readChecked(mount, "test-library-uuid"); mem.due(key, coverRound) || !mem.knows(key) {
			looked++
		}
	}
	if looked != 1 {
		t.Fatalf("looked at %d times in %d insertions", looked, coverRound)
	}
	// And the insertion whose turn it is finds it damaged: the cover is looked for in its song.
	checkedTurn = func() uint64 { return key }
	opened := 0
	check(t, os.MkdirAll(filepath.Join(mount, "Music"), 0o755))
	check(t, os.WriteFile(filepath.Join(mount, "Music", "42.mp3"), []byte("0123456789"), 0o644))
	if _, err := HealMountWithOptions(context.Background(), mount, MountOptions{DataOnly: true, ExtractEmbeddedArtworkContext: func(_ context.Context, song string) ([]byte, error) {
		opened++
		return s11JPEG(t, 64, 64, 80, false), nil
	}}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(file); err != nil || opened != 1 || bytes.Equal(b, bytes.Repeat([]byte{0xA5}, len(b))) {
		t.Fatalf("the damaged cover was not made anew: %d songs opened, %v", opened, err)
	}
}

// The songs of a library that takes more than its share of the time come in turns, each insertion from where the one before ended, also
// when their data is known; and an insertion that ended before the covers had their turn makes the next one leave the songs out.
func TestAVeryLargeLibraryComesInTurns(t *testing.T) {
	const songs = 700
	mount, path := checkedLibrary(t, songs)
	insert(t, mount)
	defer func(a time.Duration) { songsShare = a }(songsShare)
	songsShare = 1 // a page of 250 at each insertion
	var known []int
	for range 6 {
		known = append(known, insert(t, mount).SongsKnown)
	}
	if fmt.Sprint(known) != "[250 250 200 250 250 200]" {
		t.Fatalf("songs looked at: %v", known)
	}
	// A song of the second page is damaged: it is found when that page has its turn again, two insertions later.
	editBlob(t, path, 300, "overviewWaveFormData", []byte{0, 0, 0, 9, 1})
	if a, b := insert(t, mount), insert(t, mount); a.Waveforms != 0 || b.Waveforms != 1 {
		t.Fatalf("waveforms %d, then %d", a.Waveforms, b.Waveforms)
	}
	songsShare = time.Minute
	mem := readChecked(mount, "test-library-uuid")
	mem.save(false, false) // an insertion whose time ended before the covers
	if r := insert(t, mount); r.SongsKnown != 0 || !r.SongsLeft || r.CoversKnown == 0 {
		t.Fatalf("behind such a one: songs known=%d left=%v, covers known=%d", r.SongsKnown, r.SongsLeft, r.CoversKnown)
	}
	if r := insert(t, mount); r.SongsKnown == 0 {
		t.Fatal("and the songs did not have their turn after that")
	}
}

func TestCoverlessSlowLibraryAdvancesScanCursor(t *testing.T) {
	coverless := func(t *testing.T, songs int) string {
		t.Helper()
		mount, path := checkedLibrary(t, songs)
		db, err := OpenContext(context.Background(), path, false)
		check(t, err)
		mustExec(t, db, `UPDATE Track SET albumArtId=NULL`)
		mustExec(t, db, `DELETE FROM AlbumArt WHERE id>1`)
		check(t, db.Close())
		return mount
	}
	defer func(a time.Duration) { songsShare = a }(songsShare)
	songsShare = 1 // reproduce a page consuming the song budget, without relying on disk speed
	t.Run("resume", func(t *testing.T) {
		mount := coverless(t, 600)
		for i, want := range []int64{250, 500, 0} {
			r := insert(t, mount)
			mem := readChecked(mount, "test-library-uuid")
			t.Logf("insertion %d: songs left=%v, cursor=%d, known entries=%d", i+1, r.SongsLeft, mem.from, len(mem.known))
			if mem.from != want || i < 2 && !r.SongsLeft {
				t.Errorf("insertion %d: cursor=%d, songs left=%v; want cursor=%d", i+1, mem.from, r.SongsLeft, want)
			}
			if i == 2 && len(mem.known) != 600 {
				t.Errorf("completed round knows %d songs, want 600", len(mem.known))
			}
		}
	})
	t.Run("small", func(t *testing.T) {
		mount := coverless(t, 20)
		insert(t, mount)
		absent := func() {
			t.Helper()
			if _, err := os.Stat(checkedPath(mount)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a complete small scan should not keep a cache: %v", err)
			}
		}
		absent()
		readChecked(mount, "test-library-uuid").save(false, false)
		if mem := readChecked(mount, "test-library-uuid"); !mem.behind {
			t.Error("the deferred step was not recorded for a small library")
		}
		insert(t, mount)
		absent()
	})
}

func TestPartialScanKeepsBackupFromBeforeRound(t *testing.T) {
	originalShare := songsShare
	defer func() { songsShare = originalShare }()
	manifest := func(t *testing.T, mount string) dbSnapshotManifest {
		t.Helper()
		m, ok, err := loadSnapshotManifest(mount)
		if err != nil || !ok || m.Current == nil {
			t.Fatalf("missing snapshot generation: ok=%v err=%v", ok, err)
		}
		files, err := filepath.Glob(filepath.Join(snapshotDir(mount), "m.db.gen-*"))
		most := 2
		if m.Round != nil { // the copy from before a round that is not over
			most = 3
		}
		if err != nil || len(files) > most {
			t.Fatalf("retained %d generation files, want at most %d: %v", len(files), most, err)
		}
		return m
	}
	edit := func(t *testing.T, path, sql string) {
		t.Helper()
		db, err := Open(path, false)
		check(t, err)
		mustExec(t, db, sql)
		check(t, db.Close())
	}
	cues := func(t *testing.T, path string) []byte {
		t.Helper()
		db, err := Open(path, true)
		check(t, err)
		defer db.Close()
		var b []byte
		check(t, db.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=600`).Scan(&b))
		return b
	}
	for _, tc := range []struct {
		name           string
		deferSave, del bool
	}{{name: "mount"}, {name: "guardian", deferSave: true}, {name: "intentional_deletion", del: true}} {
		t.Run(tc.name, func(t *testing.T) {
			songsShare = originalShare
			mount, path := checkedLibrary(t, 700)
			pass := func() Report {
				if !tc.deferSave {
					return insert(t, mount)
				}
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				r, err := HealMountWithOptions(ctx, mount, MountOptions{DataOnly: true, DeferSnapshot: true})
				if err != nil || !r.Healthy || r.BaseHealDeferred {
					t.Fatalf("guardian heal: %+v, %v", r, err)
				}
				PublishMountSnapshot(ctx, mount, &r)
				return r
			}
			pass()
			original := manifest(t, mount).Current.Generation
			want := cues(t, path)
			if len(want) <= 8 || !readable(want) {
				t.Fatal("fixture has no readable cues for track 600")
			}
			songsShare = 1
			editBlob(t, path, 600, "quickCues", []byte{0, 0, 0, 9, 1})
			for i, cursor := range []int64{250, 500, 0} {
				if i == 1 {
					edit(t, path, `UPDATE Track SET title='edited' WHERE id=1`)
					if tc.del {
						edit(t, path, `DELETE FROM Track WHERE id=2`)
					}
				}
				r := pass()
				m := manifest(t, mount)
				if m.Previous == nil {
					t.Fatal("no previous generation")
				}
				t.Logf("insert %d: current=%d previous=%d restored=%d", i+1, m.Current.Generation, m.Previous.Generation, r.ValuesRestored)
				if got := readChecked(mount, "test-library-uuid").from; got != cursor {
					t.Fatalf("insert %d: cursor=%d, want %d", i+1, got, cursor)
				}
				if i < 2 && (m.Current.Generation != original+uint64(i)+1 || r.ValuesRestored != 0) {
					t.Fatalf("insert %d did not publish before reaching the damaged row", i+1)
				}
				if tc.del && i == 1 && (m.MinAutoRestoreGen != m.Current.Generation || isAutoRestoreEligible(m, *m.Previous)) {
					t.Fatalf("automatic restore could undo the intentional deletion: %+v", m)
				}
				if i == 2 && (r.ValuesRestored != 1 || !bytes.Equal(cues(t, path), want)) {
					t.Fatal("track 600 did not recover its original cues")
				}
			}
		})
	}
	t.Run("advance_after_unchanged_completion", func(t *testing.T) {
		songsShare = originalShare
		mount, path := checkedLibrary(t, 700)
		insert(t, mount)
		songsShare = 1
		edit(t, path, `UPDATE Track SET title='first edit' WHERE id=1`)
		insert(t, mount)
		edit(t, path, `UPDATE Track SET title='second edit' WHERE id=1`)
		insert(t, mount)
		latest := manifest(t, mount).Current.Generation
		insert(t, mount) // finishes the first round without copying the unchanged database
		if got := manifest(t, mount).Current.Generation; got != latest {
			t.Fatalf("unchanged completion made generation %d, had %d", got, latest)
		}
		edit(t, path, `UPDATE Track SET title='next round' WHERE id=1`)
		insert(t, mount)
		if got := manifest(t, mount).Previous; got == nil || got.Generation != latest {
			t.Fatalf("next round should retain generation %d, got %+v", latest, got)
		}
	})
}

// What was set in a row behind the cursor stands only in the copy made during the round. That copy went first when the next one was made, and a row
// that broke after it came back as it was before the round, without the newer cue.
func TestPartialScanKeepsTheCueSetDuringTheRound(t *testing.T) {
	share := songsShare
	defer func() { songsShare = share }()
	mount, path := checkedLibrary(t, 700)
	cues := func() []byte {
		t.Helper()
		db, err := Open(path, true)
		check(t, err)
		defer db.Close()
		var b []byte
		check(t, db.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=1`).Scan(&b))
		return b
	}
	at := func(cursor int64) dbSnapshotManifest {
		t.Helper()
		m, ok, err := loadSnapshotManifest(mount)
		if err != nil || !ok || m.Current == nil {
			t.Fatalf("no copies: %v %v", ok, err)
		}
		if got := readChecked(mount, "test-library-uuid").from; got != cursor {
			t.Fatalf("cursor %d, want %d", got, cursor)
		}
		return m
	}
	insert(t, mount)
	first := at(0).Current.File
	songsShare = 1
	editBlob(t, path, 1, "quickCues", quickCuesBlobs(220500, true))
	insert(t, mount)
	want := cues()
	at(250)
	editBlob(t, path, 1, "quickCues", []byte{0, 0, 0, 9, 1})
	insert(t, mount)
	if m := at(500); m.Round == nil || m.Round.File != first || m.Previous == nil || m.Previous.File == first {
		t.Fatalf("the copy from before the round and the one made in it are both needed: %+v", m)
	}
	insert(t, mount)
	at(0)
	if r := insert(t, mount); r.ValuesRestored != 1 || !bytes.Equal(cues(), want) {
		t.Fatalf("restored %d, cues %x, want %x", r.ValuesRestored, cues(), want)
	}
	// With the round over and the next one looked through at once, there are two copies again.
	songsShare = share
	editBlob(t, path, 2, "quickCues", quickCuesBlobs(300000, true))
	insert(t, mount)
	editBlob(t, path, 3, "quickCues", quickCuesBlobs(300000, true))
	insert(t, mount)
	files, err := filepath.Glob(filepath.Join(snapshotDir(mount), "m.db.gen-*"))
	if m := at(0); err != nil || m.Round != nil || len(files) != 2 {
		t.Fatalf("%d copies, %+v, %v", len(files), m, err)
	}
}

// A drive that has no room for one more: the oldest of the three goes, and the new copy is made all the same.
func TestTheCopyFromBeforeTheRoundMakesRoomForANewOne(t *testing.T) {
	share, statfs := songsShare, statfsFreeBytesFn
	defer func() { songsShare, statfsFreeBytesFn = share, statfs }()
	mount, path := checkedLibrary(t, 700)
	edit := func(id int) { editBlob(t, path, id, "quickCues", quickCuesBlobs(float64(200000+id), true)) }
	insert(t, mount)
	songsShare = 1
	for id := 1; id < 3; id++ {
		edit(id)
		insert(t, mount)
	}
	was, _, err := loadSnapshotManifest(mount)
	if err != nil || was.Round == nil {
		t.Fatalf("no copy from before the round: %+v %v", was, err)
	}
	size := uint64(was.Current.Size)
	statfsFreeBytesFn = func(string) (uint64, error) {
		files, err := filepath.Glob(filepath.Join(snapshotDir(mount), "m.db.gen-*"))
		return size*7/2 + snapshotMinFreeBytes + size*2 - size*uint64(len(files)), err
	}
	edit(3)
	insert(t, mount)
	m, _, err := loadSnapshotManifest(mount)
	if err != nil || m.Current.Generation <= was.Current.Generation || m.Previous == nil || m.Previous.File != was.Current.File {
		t.Fatalf("no new copy on a drive with little room: %+v, was %+v (%v)", m, was, err)
	}
}

// The steps over the songs and the covers have a share of an insertion's time. What they do not get to is left to the next one,
// which begins where they ended, and the upkeep behind them runs. Before, the whole time went to them, at every insertion, for nothing.
func TestSongsAndCoversGoOnAtTheNextInsertion(t *testing.T) {
	const songs = 600
	mount, path := checkedLibrary(t, songs)
	defer func(a, b time.Duration) { songsShare, coversShare = a, b }(songsShare, coversShare)
	songsShare, coversShare = 1, 1
	r := insert(t, mount)
	if !r.SongsLeft || !r.CoversLeft {
		t.Fatalf("songs left %v, covers left %v", r.SongsLeft, r.CoversLeft)
	}
	for _, s := range r.Steps {
		if (s.Name == HealStepLibrary || s.Name == HealStepArtwork) && (s.Status != HealDeferred || !strings.Contains(s.Note, "goes on at the next mount")) {
			t.Errorf("the journal does not say so: %+v", s)
		}
	}
	if _, _, err := verifySnapshot(mount); err != nil {
		t.Errorf("no verified copy after the first insertion: %v", err)
	}
	known := func() int { return len(readChecked(mount, "test-library-uuid").known) }
	for was, inserts := known(), 2; known() < 2*songs; inserts++ {
		if inserts > songs {
			t.Fatal("it does not come to an end")
		}
		insert(t, mount)
		if known() <= was {
			t.Fatalf("insertion %d got no further than %d songs and covers", inserts, was)
		}
		was = known()
	}
	if tracks, _, _ := queryCounts(t, path); tracks != songs {
		t.Fatalf("%d songs", tracks)
	}
}

// What was found is kept when the insertion's time ends in the middle of it.
func TestWhatWasFoundIsKeptWhenTheTimeEnds(t *testing.T) {
	mount, path := checkedLibrary(t, 600)
	db, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	mem := readChecked(mount, "test-library-uuid")
	mustExec(t, db, "CREATE TEMP TABLE GuardianReanalysis(trackId INTEGER NOT NULL,field TEXT NOT NULL,reason TEXT NOT NULL,PRIMARY KEY(trackId,field))")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	pages := 0
	afterSongs = func() { // the time ends behind the second page
		if pages++; pages == 2 {
			cancel()
		}
	}
	defer func() { afterSongs = nil }()
	if err := healPerformance(withChecked(ctx, mem), tx, &Report{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	mem.save(false, false)
	if n := len(readChecked(mount, "test-library-uuid").known); n != 2*songsPage {
		t.Fatalf("%d songs were kept", n)
	}
}

// The memory says nothing about another library, and nothing when it is damaged or of an older kind.
func TestTheMemoryIsOfThisLibraryOnly(t *testing.T) {
	const songs = 300
	mount, path := checkedLibrary(t, songs)
	insert(t, mount)
	file := checkedPath(mount)
	good, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(){
		"cut short": func() { check(t, os.WriteFile(file, good[:len(good)-3], 0o644)) },
		"an older kind": func() {
			check(t, os.WriteFile(file, bytes.Replace(good, []byte("checked 1"), []byte("checked 0"), 1), 0o644))
		},
		"empty": func() { check(t, os.WriteFile(file, nil, 0o644)) },
		"another library": func() {
			check(t, os.WriteFile(file, bytes.Replace(good, []byte("test-library-uuid"), []byte("some-other-library"), 1), 0o644))
		},
		"a link": func() { _ = os.Remove(file); check(t, os.Symlink(path, file)) },
	} {
		change()
		if r := insert(t, mount); r.SongsKnown != 0 {
			t.Errorf("%s: %d songs were known", name, r.SongsKnown)
		}
		_ = os.Remove(file)
	}
	// An explicit full heal looks at everything.
	insert(t, mount)
	if r, err := HealMount(mount, 0); err != nil || r.SongsKnown != 0 {
		t.Errorf("full heal: known=%d %v", r.SongsKnown, err)
	}
	// A small library gets no file.
	small, _ := checkedLibrary(t, 40)
	insert(t, small)
	if _, err := os.Lstat(checkedPath(small)); !os.IsNotExist(err) {
		t.Errorf("a file for 40 songs: %v", err)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// slowCheck makes the check of the whole library take longer than there is time for it.
func slowCheck(t *testing.T) *int {
	t.Helper()
	begun := 0
	beforeIntegrityCheck = func(ctx context.Context) {
		begun++
		<-ctx.Done()
	}
	t.Cleanup(func() { beforeIntegrityCheck = nil })
	return &begun
}

// A library so large that no insertion gets through its check: the DJ's edits waited for good, and each insertion took all the time
// there is for a check that never came to its end. The second one knows that, writes the edits and lets the drive in.
func TestEditsGoIntoALibraryWhoseCheckNeverEnds(t *testing.T) {
	mount, path := seedPopulatedS4Mount(t, 30, 4)
	begun := slowCheck(t)
	e := &fakeEdits{waiting: true}
	var began []bool
	for n := range 9 {
		was, at := *begun, time.Now()
		healWithEdits(t, mount, 1500*time.Millisecond, e)
		began = append(began, *begun > was)
		if took := time.Since(at); !began[n] && took > time.Second {
			t.Errorf("insertion %d left the check out and took %v", n+1, took)
		}
	}
	if got := strings.Join(e.calls, ", "); got != "no time, apply" {
		t.Fatalf("calls %q", got)
	}
	// After seven insertions it is tried again.
	if fmt.Sprint(began) != "[true false false false false false false false true]" {
		t.Fatalf("the check was begun at %v", began)
	}
	if tracks, lists, _ := queryCounts(t, path); tracks != 30 || lists != 4 {
		t.Fatalf("%d songs, %d lists", tracks, lists)
	}
	// With a check that comes to its end everything is as ever.
	beforeIntegrityCheck = nil
	check(t, os.Remove(checkTriedPath(mount)))
	if r := healWithEdits(t, mount, time.Minute, e); r.BaseHealDeferred {
		t.Fatalf("%+v", r.Steps)
	}

	// A verified backup must not strand edits forever merely because this library's
	// integrity check keeps timing out. The backup is the safety net, not a reason
	// to regress the edit fallback used by libraries without one.
	mount, path = seedVerifiedS4Library(t, 30, 4)
	begun = slowCheck(t)
	e = &fakeEdits{waiting: true}
	healWithEdits(t, mount, 1500*time.Millisecond, e)
	firstBegun := *begun
	if firstBegun == 0 || fmt.Sprint(e.calls) != "[no time]" {
		t.Fatalf("verified insertion 1: begun=%d calls=%v", firstBegun, e.calls)
	}
	healWithEdits(t, mount, 1500*time.Millisecond, e)
	secondBegun := *begun
	if fmt.Sprint(e.calls) != "[no time apply]" {
		t.Fatalf("verified insertion 2: begun=%d first=%d calls=%v", secondBegun, firstBegun, e.calls)
	}
	healWithEdits(t, mount, 1500*time.Millisecond, e)
	if *begun <= secondBegun {
		t.Fatalf("verified insertion 3 did not retry the check: begun=%d second=%d", *begun, secondBegun)
	}
	if tracks, lists, _ := queryCounts(t, path); tracks != 30 || lists != 4 {
		t.Fatalf("verified library counts: %d songs, %d lists", tracks, lists)
	}
}

// A large library whose check comes to its end takes seconds all the same: it is gone through at one in four insertions, the DJ has the
// drive at once at the others. An edit that waits is no reason to leave the check out.
func TestTimedOutIndexCheckRespectsVerifiedBackupLimit(t *testing.T) {
	mount, path := seedVerifiedS4Library(t, 30, 4)
	editS4DB(t, path, "UPDATE Track SET title='changed' WHERE id=1")
	slowCheck(t)
	healWithEdits(t, mount, 1200*time.Millisecond, &fakeEdits{})
	tr, ok := readTried(checkTriedPath(mount))
	if !ok || !tr.Cut {
		t.Fatalf("check marker: %+v, ok=%v", tr, ok)
	}
	if tr.Left > leaveBacked {
		t.Fatalf("cut-off check with a verified backup left %d insertions", tr.Left)
	}
}

func TestALargeLibraryIsGoneThroughAtOneInFourInsertions(t *testing.T) {
	mount, _ := seedPopulatedS4Mount(t, 30, 4)
	defer func(f time.Duration) { slowFrom = f }(slowFrom)
	defer func(f func(string) (uint64, error)) { statfsFreeBytesFn = f }(statfsFreeBytesFn)
	statfsFreeBytesFn = func(string) (uint64, error) { return 0, nil } // no room for a verified copy
	slowFrom = 0
	run := func(e *fakeEdits) string {
		t.Helper()
		r := healWithEdits(t, mount, time.Minute, e)
		for _, s := range r.Steps {
			if s.Name == HealStepLibrary {
				return map[bool]string{true: "gone through", false: s.Note}[s.Ran]
			}
		}
		return "no step"
	}
	out := "left out: " + checkSlow
	var got []string
	for range 6 {
		got = append(got, run(&fakeEdits{}))
	}
	if want := []string{"gone through", out, out, out, "gone through", out}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %q", got)
	}
	e := &fakeEdits{waiting: true}
	if got := run(e); got != "gone through" || strings.Join(e.calls, ", ") != "apply" {
		t.Fatalf("with an edit that waits: %s, calls %q", got, e.calls)
	}
	// With a verified copy it is every second one.
	statfsFreeBytesFn = statfsFreeBytes
	check(t, os.Remove(checkTriedPath(mount)))
	run(&fakeEdits{})
	if _, _, err := verifySnapshot(mount); err != nil {
		t.Fatal(err)
	}
	check(t, os.Remove(checkTriedPath(mount)))
	got = nil
	for range 4 {
		got = append(got, run(&fakeEdits{}))
	}
	if want := []string{"gone through", out, "gone through", out}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("with a verified copy: %q", got)
	}
	// And a library that is quick is gone through every time.
	slowFrom = time.Minute
	insert(t, mount)
	if got := []string{run(&fakeEdits{}), run(&fakeEdits{})}; got[0] != "gone through" || got[1] != "gone through" {
		t.Fatalf("a quick one: %q", got)
	}
}

// With a verified copy the check is begun at every second insertion, so that a damaged library still gets it.
func TestADamagedLibraryIsStillRestoredWhenItsCheckWasTooLong(t *testing.T) {
	mount, path := seedVerifiedS4Library(t, 30, 4)
	editS4DB(t, path, "UPDATE Track SET title='changed' WHERE id=1") // no longer the library of the copy
	begun := slowCheck(t)
	e := &fakeEdits{}
	r := healWithEdits(t, mount, 1200*time.Millisecond, e)
	if *begun == 0 || !r.BaseHealDeferred {
		t.Fatalf("begun %d times, deferred %v", *begun, r.BaseHealDeferred)
	}
	beforeIntegrityCheck = nil
	b, err := os.ReadFile(path)
	check(t, err)
	for i := len(b) - 8192; i < len(b); i++ {
		b[i] = 0xA5
	}
	check(t, os.WriteFile(path, b, 0o644))
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		r, err = HealMountWithOptions(ctx, mount, MountOptions{DataOnly: true})
		cancel()
		if err == nil && r.RestoredFromBackup {
			if tracks, lists, _ := queryCounts(t, path); tracks != 30 || lists != 4 {
				t.Fatalf("%d songs, %d lists", tracks, lists)
			}
			return
		}
	}
	t.Fatalf("not restored in three insertions: %+v %v", r, err)
}

// A copy of the library that the time ends is thrown away. It was begun again at every insertion: seconds of waiting for nothing.
func TestTheVerifiedCopyIsNotBegunInVainEveryTime(t *testing.T) {
	mount, path := seedPopulatedS4Mount(t, 30, 4)
	insert(t, mount)
	st, err := os.Stat(path)
	check(t, err)
	note := copyTriedPath(mount)
	begun := 0
	defer func(f func(string) (uint64, error)) { statfsFreeBytesFn = f }(statfsFreeBytesFn)
	statfsFreeBytesFn = func(p string) (uint64, error) { begun++; return statfsFreeBytes(p) }
	change := func(i int) { editS4DB(t, path, fmt.Sprintf("UPDATE Track SET title='changed %d' WHERE id=1", i)) }
	tried{Size: st.Size(), MS: (50 * time.Second).Milliseconds(), Left: leaveCut, Cut: true}.write(note)
	for i := range leaveCut {
		change(i)
		insert(t, mount)
	}
	if begun != 0 {
		t.Fatalf("begun %d times", begun)
	}
	change(99)
	insert(t, mount) // the eighth
	if begun != 1 {
		t.Fatalf("begun %d times at the eighth insertion", begun)
	}
	if _, err := os.Lstat(note); !os.IsNotExist(err) {
		t.Fatalf("it came to its end and the note is still there: %v", err)
	}
	if _, meta, err := verifySnapshot(mount); err != nil || meta.Generation != 2 {
		t.Fatalf("generation %d, %v", meta.Generation, err)
	}
	// Twice the time, or half of the library: it is begun at once.
	for _, n := range []tried{{Size: st.Size(), MS: 1000, Left: 5, Cut: true}, {Size: st.Size() * 2, MS: 100000, Left: 5, Cut: true}} {
		n.write(note)
		if _, out := leaveOut(note, st.Size(), time.Minute); out {
			t.Errorf("%+v holds the copy back", n)
		}
	}
}

// Waiting edits get all of the time but what it takes to write them, not half of it.
func TestTheCheckForTheEditsHasTheTimeThereIs(t *testing.T) {
	for budget, want := range map[time.Duration]time.Duration{14 * time.Second: 11 * time.Second, 3 * time.Second: 2 * time.Second} {
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		c, stop := allBut(ctx, editsReserve)
		if got := timeLeft(c); got < want-200*time.Millisecond || got > want {
			t.Errorf("of %v the check gets %v, want %v", budget, got, want)
		}
		stop()
		cancel()
	}
}

// A cover that the library names and nobody has was looked for in its songs at every insertion.
func TestACoverThatIsNowhereIsNotLookedForEveryTime(t *testing.T) {
	const songs = 300
	mount, path := checkedLibrary(t, songs)
	for id := 1; id <= songs; id++ {
		sum := sha1.Sum(fmt.Appendf(nil, "cover %d", id))
		check(t, os.Remove(s11ArtFile(mount, sum[:])))
		full := filepath.Join(mount, "Music", fmt.Sprintf("%d.mp3", id))
		check(t, os.MkdirAll(filepath.Dir(full), 0o755))
		check(t, os.WriteFile(full, []byte("0123456789"), 0o644))
	}
	_ = path
	opened := 0
	heal := func() {
		t.Helper()
		opened = 0
		if r, err := HealMountWithOptions(context.Background(), mount, MountOptions{DataOnly: true, ExtractEmbeddedArtworkContext: func(context.Context, string) ([]byte, error) {
			opened++
			return nil, nil
		}}); err != nil || !r.Healthy {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if heal(); opened != songs {
		t.Fatalf("%d songs opened at first", opened)
	}
	if heal(); opened == 0 || opened > songs/4 {
		t.Fatalf("%d of %d songs opened again; one in %d is", opened, songs, noCoverRound)
	}
}

// Covers in the library itself are not read again either.
func TestACoverInTheLibraryIsReadOnce(t *testing.T) {
	const songs = 300
	mount, path := checkedLibrary(t, songs)
	db, err := Open(path, false)
	check(t, err)
	small := s11JPEG(t, 64, 64, 80, false)
	mustExec(t, db, "UPDATE AlbumArt SET albumArt=? WHERE id>1", small)
	check(t, db.Close())
	insert(t, mount)
	if r := insert(t, mount); r.Artwork != 0 {
		t.Fatalf("%d resized", r.Artwork)
	}
	mem := readChecked(mount, "test-library-uuid")
	known := 0
	for id := int64(2); id <= songs+1; id++ {
		sum := sha1.Sum(fmt.Appendf(nil, "cover %d", id-1))
		if mem.knows(blobCoverKey(artworkBlobMeta{id: id, size: int64(len(small)), hash: sum[:]})) {
			known++
		}
	}
	if known != songs {
		t.Fatalf("%d of %d covers in the library are known", known, songs)
	}
	db, err = Open(path, false)
	check(t, err)
	big := s11JPEG(t, 1600, 1600, 60, false)
	mustExec(t, db, "UPDATE AlbumArt SET albumArt=? WHERE id=5", big)
	check(t, db.Close())
	if r := insert(t, mount); r.Artwork != 1 {
		t.Fatalf("a new large cover: %d resized", r.Artwork)
	}
}

// An insertion with very little time left has it for the paths alone: half of it went into reading the library ahead, and a large
// one got through its paths half as fast, or not at all.
func TestAShortInsertionReadsNothingAheadOfThePaths(t *testing.T) {
	mount, _ := checkedLibrary(t, 40)
	reads := 0
	was := readLibraryAhead
	readLibraryAhead = func(ctx context.Context, path string) bool {
		reads++
		return was(ctx, path)
	}
	t.Cleanup(func() { readLibraryAhead = was })

	insert(t, mount) // with all the time there is
	if reads == 0 {
		t.Fatal("the library was not read ahead at all, so this test proves nothing")
	}
	reads = 0
	before := -1
	reached := takeShortMountPath(t, func() { before = reads })
	insert(t, mount)
	if *reached == 0 {
		t.Fatal("the mount did not take the short-budget order, so this test proves nothing")
	}
	if before != 0 {
		t.Fatalf("read ahead %d times before the paths had their turn", before)
	}
}
