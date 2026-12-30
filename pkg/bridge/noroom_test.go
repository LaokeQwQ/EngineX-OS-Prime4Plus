//go:build linux

package bridge

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// stickTree is every file and folder under root with its content.
func stickTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			out[rel] = "folder"
			return nil
		}
		b, err := os.ReadFile(p)
		out[rel] = fmt.Sprintf("%x", sha256.Sum256(b))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantTree(t *testing.T, what string, was, now map[string]string) {
	t.Helper()
	for p := range was {
		if now[p] != was[p] {
			t.Errorf("%s: %s is changed or gone", what, p)
		}
	}
	for p := range now {
		if was[p] == "" {
			t.Errorf("%s: %s is new", what, p)
		}
	}
}

func setFree(t *testing.T, bytes int64) {
	t.Helper()
	old := stickFree
	t.Cleanup(func() { stickFree = old })
	stickFree = func(string) (int64, bool) { return bytes, true }
}

func noRoomNotes(t *testing.T) {
	t.Helper()
	old := noRoomDir
	t.Cleanup(func() { noRoomDir = old })
	noRoomDir = filepath.Join(t.TempDir(), "run")
}

func askRoom(t *testing.T, mount, kept string) Room {
	t.Helper()
	a, err := AskRoom(context.Background(), mount, kept)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func sqlFile(t *testing.T, file string, stmts ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range stmts {
		if _, err = db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// Asked before anything is written, and answered with "from the unit" only for a stick that has no library and no room for one.
func TestRoomIsNeverAskedOfAStickWithALibrary(t *testing.T) {
	noRoomNotes(t)
	mount := stick(t)
	was := stickTree(t, mount)
	for _, c := range []struct {
		free int64
		want Room
	}{{0, RoomNone}, {200 << 10, RoomNone}, {1 << 20, RoomNone}, {3 << 20, RoomNone}, {8 << 20, RoomNone}, {20 << 20, RoomUsual}} {
		setFree(t, c.free)
		if a := askRoom(t, mount, ""); a != c.want {
			t.Errorf("no library, %d KiB free: %d, want %d", c.free>>10, a, c.want)
		}
	}
	wantTree(t, "the question alone", was, stickTree(t, mount))

	// Its own library: never, whatever is free. The branch before asked here too, and hid the DJ's cues behind a new library.
	mountNow(t, mount, MountOptions{OnDemand: true})
	testfixture.Write(t, dbDir(mount), "hm.db", []byte("Engine has opened it"))
	was = stickTree(t, mount)
	setFree(t, 0)
	if a := askRoom(t, mount, ""); a != RoomUsual {
		t.Errorf("full stick with its library: %d", a)
	}
	if a := askRoom(t, mount, t.TempDir()); a != RoomOwn {
		t.Errorf("full stick with its library, the unit has one too: %d", a)
	}
	if res := mountNow(t, mount, MountOptions{OnDemand: true}); res.Added+res.Removed != 0 {
		t.Errorf("full stick with its library: %+v", res)
	}
	wantTree(t, "a full stick with its library", was, stickTree(t, mount))
}

// An earlier version put the library on a stick with room for it and for nothing else: Engine could not open it and showed no song.
func TestALibraryEngineCannotOpenIsShownFromTheUnit(t *testing.T) {
	noRoomNotes(t)
	mount := stick(t)
	mountNow(t, mount, MountOptions{OnDemand: true})
	was, kept := stickTree(t, mount), t.TempDir()
	for _, c := range []struct {
		free int64
		kept string
		want Room
	}{{0, "", RoomNone}, {60 << 10, "", RoomNone}, {0, kept, RoomNone}, {200 << 10, "", RoomUsual}, {200 << 10, kept, RoomOwn}} {
		setFree(t, c.free)
		if a := askRoom(t, mount, c.kept); a != c.want {
			t.Errorf("%d KiB free, kept %q: %d, want %d", c.free>>10, c.kept, a, c.want)
		}
	}
	wantTree(t, "a library Engine cannot open", was, stickTree(t, mount)) // it stays: a cue may be in it
	// The library of a computer's Engine DJ is not the bridge's.
	if err := os.Remove(filepath.Join(dbDir(mount), rbstate.SnapshotName)); err != nil {
		t.Fatal(err)
	}
	setFree(t, 0)
	if a := askRoom(t, mount, ""); a != RoomUsual {
		t.Errorf("without the bridge's mark: %d", a)
	}
}

func TestRoomOfAnEmptyLibraryAndOfOneTheUnitKeeps(t *testing.T) {
	noRoomNotes(t)
	mount, kept := stick(t), filepath.Join(t.TempDir(), "library-0000000000000000")
	testfixture.Write(t, kept, "Database2/m.db", make([]byte, 5<<20))
	sqlFile(t, filepath.Join(dbDir(mount), "m.db"), `CREATE TABLE Information(uuid TEXT)`, `INSERT INTO Information VALUES('e')`,
		`CREATE TABLE Track(id INTEGER PRIMARY KEY AUTOINCREMENT)`, `CREATE TABLE Playlist(id INTEGER)`)
	was := stickTree(t, mount)
	setFree(t, 1<<20)
	if a := askRoom(t, mount, ""); a != RoomNone {
		t.Errorf("Engine's empty library, full: %d", a)
	}
	if a := askRoom(t, mount, kept); a != RoomNone {
		t.Errorf("full, the unit has its library: %d", a)
	}
	setFree(t, 12<<20) // enough for a new one, not for the 5 MB on the unit: that one stays in use
	if a := askRoom(t, mount, kept); a != RoomNone {
		t.Errorf("room for a new library, but not for the unit's: %d", a)
	}
	setFree(t, 15<<20)
	if a := askRoom(t, mount, kept); a != RoomMove {
		t.Errorf("room for the unit's library: %d", a)
	}
	// Songs were played from the bare stick: the history Engine wrote there is not swept away with the empty library.
	sqlFile(t, filepath.Join(dbDir(mount), "hm.db"), `CREATE TABLE HistorylistEntity(id INTEGER)`)
	if a := askRoom(t, mount, kept); a != RoomMove {
		t.Errorf("an empty history: %d", a)
	}
	sqlFile(t, filepath.Join(dbDir(mount), "hm.db"), `INSERT INTO HistorylistEntity VALUES(1)`)
	if a := askRoom(t, mount, kept); a != RoomOwn {
		t.Errorf("a history on the stick: %d", a)
	}
	if err := os.Remove(filepath.Join(dbDir(mount), "hm.db")); err != nil {
		t.Fatal(err)
	}
	// What a job left half made on the stick counts as there; where the way goes over the unit after all, it goes.
	testfixture.Write(t, mount, "Engine Library/Database2/"+nextDB, make([]byte, 300<<10))
	setFree(t, 8<<20+100<<10+16*4096)
	if a := askRoom(t, mount, ""); a != RoomUsual {
		t.Errorf("a job goes on with what it has: %d", a)
	}
	setFree(t, 1<<20)
	if a := askRoom(t, mount, ""); a != RoomNone {
		t.Errorf("full with a job's leftovers: %d", a)
	}
	wantTree(t, "Engine's empty library", was, stickTree(t, mount))
	sqlFile(t, filepath.Join(dbDir(mount), "m.db"), `INSERT INTO Track DEFAULT VALUES`)
	if a := askRoom(t, mount, ""); a != RoomUsual {
		t.Errorf("Engine DJ's library with one song: %d", a)
	}
}

// A library made on the unit while a drive was full must not replace a
// Database2 with recovery files or other data added after that insert.
func TestRoomMoveDoesNotSweepOtherDatabaseFiles(t *testing.T) {
	kept := t.TempDir()
	testfixture.Write(t, kept, "Database2/m.db", make([]byte, 5<<20))
	setFree(t, 15<<20)
	mount := stick(t)
	if a := askRoom(t, mount, kept); a != RoomMove {
		t.Errorf("no Database2: got %d, want %d", a, RoomMove)
	}
	sqlFile(t, filepath.Join(dbDir(mount), "m.db"), `CREATE TABLE Information(uuid TEXT)`, `INSERT INTO Information VALUES('e')`,
		`CREATE TABLE Track(id INTEGER PRIMARY KEY AUTOINCREMENT)`, `CREATE TABLE Playlist(id INTEGER)`)
	sqlFile(t, filepath.Join(dbDir(mount), "hm.db"), `CREATE TABLE HistorylistEntity(id INTEGER)`)
	for _, name := range []string{"sm.db", "stm.db"} {
		sqlFile(t, filepath.Join(dbDir(mount), name), `CREATE TABLE Track(id INTEGER)`, `CREATE TABLE Playlist(id INTEGER)`)
	}
	// Stock Engine leaves these four databases, their empty journals and sometimes OverviewData.
	for _, name := range []string{"m.db-journal", "hm.db-journal", "sm.db-journal", "stm.db-journal"} {
		testfixture.Write(t, dbDir(mount), name, nil)
	}
	testfixture.Write(t, dbDir(mount), "OverviewData/e/song.rgb", []byte("rebuildable overview"))
	if a := askRoom(t, mount, kept); a != RoomMove {
		t.Errorf("Engine's empty library folder: got %d, want %d", a, RoomMove)
	}
	for _, db := range []string{"m.db", "hm.db", "sm.db", "stm.db"} {
		for _, suffix := range []string{"-wal", "-shm"} {
			testfixture.Write(t, dbDir(mount), db+suffix, nil)
		}
	}
	for _, name := range []string{".rb-bridge-browse", ".enginex-checked", ".rb-cues-filled.new"} {
		testfixture.Write(t, dbDir(mount), name, []byte("rebuildable note"))
	}
	if a := askRoom(t, mount, kept); a != RoomMove {
		t.Errorf("empty library with SQLite sidecars and our notes: got %d, want %d", a, RoomMove)
	}
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, string)
	}{
		{"empty sm.db with only Track", func(t *testing.T, dir string) {
			sqlFile(t, filepath.Join(dir, "sm.db"), `CREATE TABLE Track(id INTEGER)`)
		}},
		{"populated sm.db", func(t *testing.T, dir string) {
			sqlFile(t, filepath.Join(dir, "sm.db"), `CREATE TABLE Track(id INTEGER)`, `INSERT INTO Track VALUES(1)`)
		}},
		{"populated stm.db", func(t *testing.T, dir string) {
			sqlFile(t, filepath.Join(dir, "stm.db"), `CREATE TABLE Track(id INTEGER)`, `CREATE TABLE Playlist(id INTEGER)`, `INSERT INTO Track VALUES(1)`, `INSERT INTO Playlist VALUES(1)`)
		}},
		{"corrupt stm.db", func(t *testing.T, dir string) {
			testfixture.Write(t, dir, "stm.db", []byte("corrupt"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := stick(t)
			tc.setup(t, dbDir(m))
			was := stickTree(t, m)
			want := RoomOwn
			if tc.name == "empty sm.db with only Track" {
				want = RoomMove
			}
			if a := askRoom(t, m, kept); a != want {
				t.Errorf("secondary library: got %d, want %d", a, want)
			}
			wantTree(t, "secondary library preserved", was, stickTree(t, m))
		})
	}
	for _, name := range []string{asideName, asideName + "-2", asideState, "m.db.bak", "m.db.bak.beatgrid", "enginex-pending.json", "notes.txt"} {
		t.Run(name, func(t *testing.T) {
			mount := stick(t)
			if name == "m.db.bak.beatgrid" {
				sqlFile(t, filepath.Join(dbDir(mount), name), `CREATE TABLE Track(id INTEGER)`, `INSERT INTO Track VALUES(1)`)
			} else {
				testfixture.Write(t, dbDir(mount), name, []byte("keep these bytes"))
			}
			was := stickTree(t, mount)
			if a := askRoom(t, mount, kept); a != RoomOwn {
				t.Errorf("would replace Database2: got %d, want %d", a, RoomOwn)
			}
			setFree(t, 1<<20)
			if a := askRoom(t, mount, kept); a != RoomNone {
				t.Errorf("full: got %d, want %d", a, RoomNone)
			}
			wantTree(t, "the drive with a recovery or data file", was, stickTree(t, mount))
		})
	}
}

// TestLocalStageNoSpaceIsNotStickErrNoRoom keeps a full deck-side staging filesystem
// distinct from a full removable volume. The stick itself has ample room.
func TestLocalStageNoSpaceIsNotStickErrNoRoom(t *testing.T) {
	noRoomNotes(t)
	mount := stick(t)
	stageVol := t.TempDir()
	if err := syscall.Mount("tmpfs", stageVol, "tmpfs", 0, "size=64k"); err != nil {
		t.Skipf("needs the right to mount: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Unmount(stageVol, syscall.MNT_DETACH) })
	var fs syscall.Statfs_t
	if err := syscall.Statfs(stageVol, &fs); err != nil {
		t.Fatal(err)
	}
	free := int64(fs.Bavail) * int64(fs.Bsize)
	if err := os.WriteFile(filepath.Join(stageVol, "filler"), make([]byte, free), 0o600); err != nil && !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	t.Setenv(rbstate.StageEnv, filepath.Join(stageVol, "stage"))
	_, err := ConvertAtMount(context.Background(), mount, MountOptions{OnDemand: true})
	if err == nil {
		t.Fatal("expected local staging failure")
	}
	var sqliteFull interface{ Code() int }
	space := errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) ||
		errors.As(err, &sqliteFull) && sqliteFull.Code()&0xff == 13
	if !space {
		t.Fatalf("got %v, want local space error", err)
	}
	if errors.Is(err, ErrNoRoom) {
		t.Fatalf("local staging failure was classified as stick-full: %v", err)
	}
}

// smallStick is a real file system of that size with a rekordbox export and some of the DJ's own files.
func smallStick(t *testing.T, kb, songs int) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv(rbstate.StageEnv, filepath.Join(base, "stage"))
	mount := filepath.Join(base, "stick")
	if err := os.MkdirAll(mount, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount("tmpfs", mount, "tmpfs", 0, fmt.Sprintf("size=%dk", kb)); err != nil {
		t.Skipf("needs the right to mount: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Unmount(mount, syscall.MNT_DETACH) })
	testfixture.LargeExport(t, mount, songs)
	testfixture.Write(t, mount, "Engine Library/Music/own.mp3", []byte("the DJ's"))
	testfixture.Write(t, mount, "Engine Library/Database2/notes.txt", []byte("the DJ's"))
	return mount
}

// fillUp leaves kb free.
func fillUp(t *testing.T, mount string, kb int64) {
	t.Helper()
	p := filepath.Join(mount, "Contents/filler")
	_ = os.Remove(p)
	free, _ := stickFree(mount)
	if err := os.WriteFile(p, make([]byte, free-kb<<10), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The estimate was wrong, or somebody filled the stick meanwhile: whatever step the space ends at, the library is whole or it is
// gone, with its own files only, and the job had been started all the same.
func TestAFirstLibraryThatRunsOutOfRoomIsTakenBack(t *testing.T) {
	noRoomNotes(t)
	mount := smallStick(t, 4<<10, 300)
	whole, none := 0, 0
	for kb := int64(0); kb <= 900; kb += 20 {
		fillUp(t, mount, kb)
		was := stickTree(t, mount)
		started := 0
		res, err := ConvertAtMount(context.Background(), mount, MountOptions{OnDemand: true, StartBackground: func() error { started++; return nil }})
		switch {
		case err == nil:
			if n := query(t, mount, `SELECT count(*) FROM Track`); n[0][0] != "300" || res.Added != 300 {
				t.Fatalf("%d KiB free: %s songs, %+v", kb, n[0][0], res)
			}
			whole++
			for _, e := range slices.Collect(maps.Keys(stickTree(t, mount))) {
				if was[e] == "" {
					_ = os.RemoveAll(filepath.Join(mount, e))
				}
			}
		case errors.Is(err, ErrNoRoom):
			none++
			wantTree(t, fmt.Sprintf("%d KiB free", kb), was, stickTree(t, mount))
		default:
			t.Fatalf("%d KiB free: %v", kb, err)
		}
		if t.Failed() {
			return
		}
	}
	if whole < 3 || none < 10 {
		t.Fatalf("%d whole, %d taken back: the steps between are not tried", whole, none)
	}
}

// A stick with its library that fills up under a new export: the library stays with everything in it.
func TestAnOldLibraryIsNotTakenBack(t *testing.T) {
	noRoomNotes(t)
	mount := smallStick(t, 6<<10, 60)
	mountNow(t, mount, MountOptions{OnDemand: true})
	engineWrites(t, mount, `UPDATE Track SET rating=60 WHERE id=1`)
	testfixture.Write(t, dbDir(mount), "hm.db", []byte("Engine has opened it"))
	testfixture.LargeExport(t, mount, 900)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(mount, "PIONEER/rekordbox/export.pdb"), later, later); err != nil {
		t.Fatal(err)
	}
	for _, kb := range []int64{0, 60, 200, 400} {
		fillUp(t, mount, kb)
		if a := askRoom(t, mount, ""); a != RoomUsual {
			t.Fatalf("%d KiB free: %d", kb, a)
		}
		_, err := ConvertAtMount(context.Background(), mount, MountOptions{OnDemand: true})
		if errors.Is(err, ErrNoRoom) {
			t.Fatalf("%d KiB free: the hook would hide the stick's library: %v", kb, err)
		}
		if n := query(t, mount, `SELECT rating,(SELECT count(*) FROM Track)>=60 FROM Track WHERE id=1`); len(n) != 1 || n[0][0] != "60" || n[0][1] != "1" {
			t.Fatalf("%d KiB free: the old library lost something: %v (%v)", kb, n, err)
		}
	}
}

// A window that ends for want of time is no full stick: nothing is removed.
func TestAWindowOutOfTimeRemovesNothing(t *testing.T) {
	noRoomNotes(t)
	mount := stick(t)
	testfixture.LargeExport(t, mount, 400)
	testfixture.Write(t, mount, "Engine Library/Music/own.mp3", []byte("the DJ's"))
	testfixture.Write(t, mount, "Engine Library/Database2/notes.txt", []byte("the DJ's"))
	was := stickTree(t, mount)
	started := 0
	for _, left := range []time.Duration{spare, spare + 5*time.Millisecond, spare + 50*time.Millisecond, commitReserve} {
		_, err := ConvertAtMount(context.Background(), mount, MountOptions{OnDemand: true, Deadline: time.Now().Add(left), StartBackground: func() error { started++; return nil }})
		if errors.Is(err, ErrNoRoom) {
			t.Fatalf("%v left: %v", left, err)
		}
		for p, sum := range stickTree(t, mount) {
			if was[p] != "" && was[p] != sum {
				t.Fatalf("%v left: %s changed", left, p)
			}
		}
		for p := range was {
			if _, err := os.Lstat(filepath.Join(mount, p)); err != nil {
				t.Fatalf("%v left: %s is gone", left, p)
			}
		}
	}
	if started == 0 {
		t.Fatal("the job was not started")
	}
}

// The job makes a large first library while the stick is in use, and the DJ records onto it: what it made goes, and the stick is
// shown from the unit at the next insert. It asks for that once.
func TestTheJobGivesAFullStickBack(t *testing.T) {
	noRoomNotes(t)
	mount := smallStick(t, 12<<10, 900)
	fillUp(t, mount, 260)
	was := stickTree(t, mount)
	_, err := FillInBackground(context.Background(), mount, FillOptions{OnDemand: true})
	if !errors.Is(err, ErrNoRoom) {
		t.Fatalf("the job on a full stick: %v", err)
	}
	wantTree(t, "after the job", was, stickTree(t, mount))
	// What was free then is not enough, whatever the estimate says; twice that is worth another try.
	files, _ := os.ReadDir(noRoomDir)
	if len(files) != 1 {
		t.Fatalf("notes: %v", files)
	}
	note := filepath.Join(noRoomDir, files[0].Name())
	if b, _ := os.ReadFile(note); len(b) == 0 {
		t.Fatal("an empty note")
	}
	if err = os.WriteFile(note, []byte(strconv.Itoa(30<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	real := stickFree
	for free, want := range map[int64]Room{30 << 20: RoomNone, 59 << 20: RoomNone, 60 << 20: RoomUsual} {
		setFree(t, free)
		if a := askRoom(t, mount, ""); a != want {
			t.Fatalf("the next insert, %d MB free: %d", free>>20, a)
		}
	}
	stickFree = real
	fillUp(t, mount, 260)
	if _, err = FillInBackground(context.Background(), mount, FillOptions{OnDemand: true}); err == nil || errors.Is(err, ErrNoRoom) {
		t.Fatalf("a second time: %v", err)
	}
}

func TestHandOverWaitsWhenTrackCannotBeCompared(t *testing.T) {
	handover := func(t *testing.T, mount string, want bool) {
		t.Helper()
		done, err := HandOver(context.Background(), mount, MountOptions{OnDemand: true})
		t.Logf("handover done=%v, err=%v", done, err)
		if done != want || err != nil {
			t.Errorf("handover done=%v, err=%v; want done=%v and no error", done, err, want)
		}
	}
	t.Run("unreadable_audio", func(t *testing.T) {
		mount, _ := issue381Stick(t, 2, true, time.Unix(1700000000, 0))
		mountNow(t, mount, MountOptions{OnDemand: true})
		s := snapshot(t, mount)
		tr := trackOf(t, s, issue381TrackRel(1))
		if !hookFill(t, mount, s.LibraryUUID, tr, onDemandPerf(t, mount, s.LibraryUUID, tr), rbstate.Rules) {
			t.Fatal("the load filled nothing")
		}
		rules8Edit(t, mount, tr.EngineID, 1, 1000, 1700001001)
		file := filepath.Join(mount, issue381TrackRel(1))
		if err := os.Rename(file, file+".away"); err != nil {
			t.Fatal(err)
		}
		hasEdit := func() bool {
			for _, cue := range readSingleANLZCues(t, mount, issue381ANLZRel(1, "EXT")) {
				if cue.HotCue == 2 && cue.TimeMS == 1000 {
					return true
				}
			}
			return false
		}
		handover(t, mount, false)
		if hasEdit() {
			t.Fatal("the edit was written without its audio timebase")
		}
		if err := os.Rename(file+".away", file); err != nil {
			t.Fatal(err)
		}
		handover(t, mount, true)
		if !hasEdit() {
			t.Fatal("the recovered handover did not write the cue")
		}
	})
	t.Run("unreadable_ext", func(t *testing.T) {
		mount, id := cueFillStick(t)
		cueFillLoad(t, mount, id)
		cueFillPasses(t, mount)
		ext := filepath.Join(mount, issue381ANLZRel(cueFillBare, "EXT"))
		good := mustReadFile(t, ext)
		if err := os.WriteFile(ext, []byte("PMAI damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
		cueFillPad(t, mount, id, 0, -1)
		handover(t, mount, false)
		if err := os.WriteFile(ext, good, 0o600); err != nil {
			t.Fatal(err)
		}
		handover(t, mount, true)
		cueFillFiles(t, mount, "recovered handover", "D900;loop1500-1750;")
	})
}

// The unit kept a library for the stick, and by now the stick has one that another unit made. The cues of this unit go into
// rekordbox's own files, once; nothing the other unit did is touched.
func TestCuesOfTheUnitGoIntoRekordboxsFiles(t *testing.T) {
	noRoomNotes(t)
	mount, _ := issue381Stick(t, 3, true, time.Unix(1700000000, 0))
	engineLib, kept := filepath.Join(mount, "Engine Library"), filepath.Join(filepath.Dir(mount), "kept")
	over := func(f func()) { // as the hook lays it over the stick's own
		t.Helper()
		aside := engineLib + ".aside"
		if err := errors.Join(os.Rename(engineLib, aside), os.Rename(kept, engineLib)); err != nil {
			t.Fatal(err)
		}
		f()
		if err := errors.Join(os.Rename(engineLib, kept), os.Rename(aside, engineLib)); err != nil {
			t.Fatal(err)
		}
	}
	load := func(i int) *rbstate.Track {
		t.Helper()
		s := snapshot(t, mount)
		tr := trackOf(t, s, issue381TrackRel(i))
		if !hookFill(t, mount, s.LibraryUUID, tr, onDemandPerf(t, mount, s.LibraryUUID, tr), rbstate.Rules) {
			t.Fatal("the load filled nothing")
		}
		return tr
	}
	cues := func(i int) (out []string) {
		t.Helper()
		r, files := mustSources(t, mount)
		_ = files
		for _, c := range readANLZCues(r, issue381ANLZRel(i, "DAT")) {
			out = append(out, fmt.Sprintf("%d@%d", c.HotCue, c.TimeMS))
		}
		slices.Sort(out)
		return out
	}
	// This unit, while the stick was full: a cue on song 1.
	mountNow(t, mount, MountOptions{OnDemand: true})
	rules8Edit(t, mount, load(1).EngineID, 1, 1000, 1700001001)
	if err := os.Rename(engineLib, kept); err != nil {
		t.Fatal(err)
	}
	// Another unit, after the DJ made room: its library is on the stick, with a cue on song 2 that is in rekordbox's files.
	mountNow(t, mount, MountOptions{OnDemand: true})
	rules8Edit(t, mount, load(2).EngineID, 1, 1200, 1700002001)
	if res := passNow(t, mount); res.TracksChanged != 1 {
		t.Fatalf("the other unit's write-back: %+v", res)
	}
	one, two, three := cues(1), cues(2), cues(3)
	if strings.Contains(strings.Join(one, " "), "@1000") {
		t.Fatalf("song 1 has the cue already: %v", one)
	}
	own := stickTree(t, engineLib)
	for pass := range 2 {
		over(func() {
			done, err := HandOver(context.Background(), mount, MountOptions{OnDemand: true})
			if err != nil || !done {
				t.Fatalf("pass %d: %v %v", pass, done, err)
			}
		})
		now := cues(1)
		if n := strings.Count(strings.Join(now, " "), "@1000"); n != 1 || !slices.Equal(cues(2), two) || !slices.Equal(cues(3), three) {
			t.Fatalf("pass %d: song 1 %v (was %v), song 2 %v (was %v), song 3 %v (was %v)", pass, now, one, cues(2), two, cues(3), three)
		}
		wantTree(t, "the library on the stick", own, stickTree(t, engineLib))
	}
	// The other unit's library takes the cue in like any that came with a new export: at the song's next load.
	mountNow(t, mount, MountOptions{OnDemand: true})
	s := snapshot(t, mount)
	if p := onDemandPerf(t, mount, s.LibraryUUID, trackOf(t, s, issue381TrackRel(1))); len(p.QuickCues) == 0 {
		t.Fatal("no cues at the load")
	} else {
		issue381AssertHotCue(t, p, 2, 1000, "DeckB")
	}
}
