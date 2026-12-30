package bridge

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// A rekordbox stick filled to its last megabytes has no room for the library Engine reads, and without that library Engine shows
// no song of it. Such a stick is used like a write-protected one: mounted read-only, its library on the unit. The mount hook
// (edisksd_hook.c, "full drives") asks here before anything is written. A stick that has a library of its own is shown with it,
// whatever its free space is, unless it is one that Engine cannot open for want of room (cannotOpen).

// ErrNoRoom: the stick ran out of space while its first library was made. What was written of it is gone again.
var ErrNoRoom = errors.New("bridge: the stick has no room for its Engine library")

// NoRoomExit is rb-bridge's exit code for ErrNoRoom and for RoomNone (ENOSPC's number).
const NoRoomExit = 28

// Room is what the hook does with a stick. The numbers are rb-bridge --room's exit codes.
type Room int

const (
	RoomUsual Room = 0          // as ever: the stick has a library of its own, or room for one
	RoomNone  Room = NoRoomExit // no library and no room: it is shown from the unit
	RoomMove  Room = 29         // no library, room, and the unit keeps one: that one goes onto the stick
	RoomOwn   Room = 30         // a library made elsewhere, and the unit keeps one: its cues go into rekordbox's files
)

// firstReserve is what stays free beside a first library: the margin a window works with (#418), out of which Engine then writes
// grids, cues, waveforms and covers of the songs that are played.
const firstReserve = 8 << 20

// emptyLibraryMax is the size up to which an m.db can be the empty one Engine makes on a drive (edisksd_hook.c, ENGINE_EMPTY_DB_MAX).
const emptyLibraryMax = 1 << 20

var noRoomDir = "/run/enginex" // a variable for tests

// AskRoom answers for the stick at mount. kept is the library the unit has for it from an insert without room, "" without one.
func AskRoom(ctx context.Context, mount, kept string) (Room, error) {
	if bridgeDisabled(mount) {
		return RoomUsual, nil
	}
	r, err := compat.NewResolver(mount)
	if err != nil {
		return RoomUsual, err
	}
	files, err := FindSources(r, mount)
	if err != nil || len(files) == 0 {
		return RoomUsual, err
	}
	ctx, unlock, err := rbstate.HoldVolume(ctx, mount, lockWait)
	if err != nil {
		return RoomUsual, err
	}
	defer unlock()
	dir := filepath.Join(mount, filepath.FromSlash(databaseSubdir))
	free, cluster, ok := stickRoom(mount)
	if hasOwnLibrary(ctx, dir) {
		if ok && free < openRoom+4*cluster && cannotOpen(dir) {
			log.Printf("rb-bridge: %s has %d KiB free, too little for Engine to open the library on it: it is shown from the unit", mount, free>>10)
			return RoomNone, nil // the unit's library begins as a copy of it
		}
		if kept != "" {
			return RoomOwn, nil
		}
		return RoomUsual, nil
	}
	if !ok {
		return RoomUsual, nil
	}
	need, fits := int64(0), RoomUsual
	if kept != "" {
		// The empty library's folder goes when the unit's takes its place, but never over history or recovery files.
		if fits = RoomMove; hasHistory(ctx, dir) || hasSideLibrary(ctx, dir) || hasOtherDatabaseFiles(dir) {
			fits = RoomOwn
		}
		need, err = treeRoom(kept, cluster)
	} else {
		// A job that was stopped goes on with what it has: that much is on the stick already.
		need = firstLibraryBytes(files) - ownBytes(dir)
	}
	if err != nil {
		return RoomUsual, err
	}
	need += firstReserve + 16*cluster
	if kept == "" {
		need = max(need, 2*noRoomNoted(files))
	}
	if free >= need {
		return fits, nil
	}
	log.Printf("rb-bridge: %s has %d KiB free and no library yet, which takes about %d KiB: it is shown from the unit", mount, free>>10, need>>10)
	dropFirstLibrary(dir, nil)
	return RoomNone, nil
}

// firstLibraryBytes is the size of a first library of these exports: m.db, its snapshot and its browse index take 190 KB and
// 2.2 to 2.4 times the export file (60 to 5,000 songs).
func firstLibraryBytes(files []rbstate.FileSig) int64 {
	var largest int64
	for _, f := range files {
		largest = max(largest, f.Size)
	}
	return 300<<10 + 3*largest
}

// hasOwnLibrary: the stick's Engine library holds something, or cannot be read. Then the stick is left as it is.
func hasOwnLibrary(ctx context.Context, dir string) bool {
	if st, err := os.Lstat(filepath.Join(dir, oldStateName)); err == nil && st.Size() > 0 {
		return true
	}
	file := filepath.Join(dir, "m.db")
	st, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) || err == nil && st.Mode().IsRegular() && st.Size() == 0 {
		return false
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > emptyLibraryMax {
		return true
	}
	if checkSQLiteSidecars(file) != nil {
		return true
	}
	_, content, err := liveLibrary(ctx, file)
	return err != nil || content
}

// openRoom is what Engine writes when it opens a library of the bridge for the first time: without it the list stays empty
// (measured: 0 songs with nothing free, all of them with 100 KB). With a library Engine has opened before, a full stick shows its songs.
const openRoom = 128 << 10

// cannotOpen: the library is the bridge's own work, and Engine's history, which it puts beside every library it opens, is not
// there. An earlier version left such a library on a stick that had room for it and for nothing else.
func cannotOpen(dir string) bool {
	if st, err := os.Lstat(filepath.Join(dir, rbstate.SnapshotName)); err != nil || st.Size() == 0 {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, "hm.db"))
	return errors.Is(err, os.ErrNotExist)
}

// hasHistory: songs were played from the drive as it is, and Engine wrote them down.
func hasHistory(ctx context.Context, dir string) bool {
	file := filepath.Join(dir, "hm.db")
	if st, err := os.Lstat(file); err != nil || st.Size() == 0 {
		return err != nil && !errors.Is(err, os.ErrNotExist)
	}
	db, err := openRO(file, 1000)
	if err != nil {
		return true
	}
	defer db.Close()
	var some bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM HistorylistEntity)`).Scan(&some)
	return err != nil || some
}

// hasSideLibrary reports whether Engine's secondary databases hold streamed rows,
// or cannot be read safely. Empty SQLite skeletons are rebuildable and do not veto RoomMove.
func hasSideLibrary(ctx context.Context, dir string) bool {
	for _, name := range []string{"sm.db", "stm.db"} {
		file := filepath.Join(dir, name)
		st, err := os.Lstat(file)
		if errors.Is(err, os.ErrNotExist) || err == nil && st.Mode().IsRegular() && st.Size() == 0 {
			continue
		}
		if err != nil || !st.Mode().IsRegular() || checkSQLiteSidecars(file) != nil {
			return true
		}
		db, err := openRO(file, 1000)
		if err != nil {
			return true
		}
		rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name IN ('Track','Playlist')`)
		if err != nil {
			_ = db.Close()
			return true
		}
		var tables []string
		for rows.Next() {
			var tbl string
			if err := rows.Scan(&tbl); err != nil {
				_ = rows.Close()
				_ = db.Close()
				return true
			}
			tables = append(tables, tbl)
		}
		rerr := rows.Err()
		_ = rows.Close()
		if rerr != nil {
			_ = db.Close()
			return true
		}
		for _, tbl := range tables {
			var some bool
			err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM "`+tbl+`")`).Scan(&some)
			if err != nil || some {
				_ = db.Close()
				return true
			}
		}
		_ = db.Close()
	}
	return false
}

// engineEmptyEntry reports files that Engine can leave in an empty library.
// The live library and its history are checked separately before a move.
func engineEmptyEntry(e fs.DirEntry) bool {
	name := e.Name()
	if name == "OverviewData" {
		return e.IsDir()
	}
	if !e.Type().IsRegular() {
		return false
	}
	for _, base := range []string{"m.db", "hm.db", "sm.db", "stm.db"} {
		if name == base || name == base+"-journal" || name == base+"-wal" || name == base+"-shm" {
			return true
		}
	}
	return false
}

// hasOtherDatabaseFiles reports whether replacing Database2 would also remove
// a recovery file, queued edits or anything outside the usual empty-library files and notes.
func hasOtherDatabaseFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	for _, e := range entries {
		if !engineEmptyEntry(e) && !(e.Type().IsRegular() && ownName(e.Name())) {
			return true
		}
	}
	return false
}

// stickRoom is the drive's free space and the size of its clusters.
func stickRoom(mount string) (free, cluster int64, ok bool) {
	free, ok = stickFree(mount)
	var st syscall.Statfs_t
	if syscall.Statfs(mount, &st) == nil {
		cluster = int64(st.Bsize)
	}
	return free, cluster, ok
}

// treeRoom is what the files under root take on a drive with clusters of that size.
func treeRoom(root string, cluster int64) (n int64, err error) {
	cluster = max(cluster, 1)
	err = filepath.WalkDir(root, func(_ string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		size := int64(1)
		if e.Type().IsRegular() {
			st, err := e.Info()
			if err != nil {
				return err
			}
			size = st.Size()
		}
		n += (size + cluster - 1) / cluster * cluster
		return nil
	})
	return n, err
}

// ownName: a file of the bridge in a stick's Database2, except snapshots kept for recovery.
func ownName(name string) bool {
	if strings.HasPrefix(name, asideState) {
		return false
	}
	return strings.HasPrefix(name, ".rb-") || strings.HasPrefix(name, ".enginex-")
}

func ownBytes(dir string) (n int64) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if st, err := e.Info(); err == nil && ownName(e.Name()) {
			n += st.Size()
		}
	}
	return n
}

// dropFirstLibrary takes back what the bridge wrote for a stick's first library: its own files in Database2 and, where before is
// the m.db the window found (nil: it made none), the m.db it put there. Folders go only when nothing is left in them.
func dropFirstLibrary(dir string, before *libraryBefore) {
	names := []string{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if ownName(e.Name()) && !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	if before != nil && !before.same(dir) {
		names = append(names, "m.db", "m.db-journal", "m.db-wal", "m.db-shm")
	}
	for _, name := range names {
		if err := rbstate.RemoveFile(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("rb-bridge: %s not removed: %v", name, err)
		}
	}
	if len(names) > 0 {
		_ = os.Remove(dir)
		_ = os.Remove(filepath.Dir(dir))
	}
}

// libraryBefore is the m.db a window found: none, Engine's empty one, or a library.
type libraryBefore struct{ st os.FileInfo }

func (b *libraryBefore) same(dir string) bool {
	st, err := os.Lstat(filepath.Join(dir, "m.db"))
	if err != nil {
		return true // nothing there to take back
	}
	return b.st != nil && os.SameFile(b.st, st)
}

// localStageErr marks a space failure on the deck's staging filesystem, not on the stick.
type localStageErr struct{ err error }

func (e localStageErr) Error() string { return e.err.Error() }
func (e localStageErr) Unwrap() error { return e.err }

// outOfRoom reports that err came from a full file system.
func outOfRoom(err error) bool {
	var local localStageErr
	if errors.As(err, &local) {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return true
	}
	var se interface{ Code() int }
	return errors.As(err, &se) && se.Code()&0xff == 13 // SQLITE_FULL
}

// The job makes a large first library while the stick is in use. When the room runs out then (the DJ records onto the stick),
// what it wrote goes, and how much was free with it gone is noted until the next start: that much is not enough for this export,
// whatever the estimate says.
func noRoomNote(files []rbstate.FileSig) string {
	h := sha1.New()
	for _, f := range files {
		fmt.Fprintf(h, "%s %d %d\n", f.Rel, f.Size, f.MTimeNS)
	}
	return filepath.Join(noRoomDir, fmt.Sprintf("rb-no-room-%x", h.Sum(nil)[:8]))
}

func noRoomNoted(files []rbstate.FileSig) (free int64) {
	b, _ := os.ReadFile(noRoomNote(files))
	free, _ = strconv.ParseInt(string(b), 10, 64)
	return free
}

// giveUpFirstLibrary is the job's end when the stick is full: called with the error of its build, snap nil (no window made a
// library). It reports ErrNoRoom when the stick has to be put in again to be shown from the unit.
func giveUpFirstLibrary(ctx context.Context, mount, dir string, files []rbstate.FileSig, cause error) error {
	ctx, unlock, err := rbstate.HoldVolume(ctx, mount, fillLockWait)
	if err != nil {
		return cause
	}
	defer unlock()
	var st syscall.Statfs_t
	if syscall.Statfs(mount, &st) != nil || st.Flags&1 != 0 || hasOwnLibrary(ctx, dir) { // ST_RDONLY: the library is on the unit already
		return cause
	}
	uuid, _ := nextIdentity(ctx, mount, filepath.Join(dir, nextDB))
	discardNext(dir, uuid)
	dropFirstLibrary(dir, nil)
	_ = os.Remove(dir) // the window made both for the job; one with something in it stays
	_ = os.Remove(filepath.Dir(dir))
	if _, e := os.Lstat(noRoomNote(files)); e == nil {
		return cause // the unit had no room for it either: not again until the next start
	}
	free, _ := stickFree(mount)
	if err = os.MkdirAll(noRoomDir, 0o755); err == nil {
		err = os.WriteFile(noRoomNote(files), []byte(strconv.FormatInt(free, 10)), 0o600)
	}
	if err != nil {
		return fmt.Errorf("%w (not noted: %v)", cause, err)
	}
	return fmt.Errorf("%w: %w", ErrNoRoom, cause)
}

// HandOver brings the cues of a library the unit kept for a full stick into rekordbox's own files, after the stick got a library
// elsewhere. The hook has laid the kept library over the stick's, where nobody else sees it. The window first takes in what the
// export has become since; then the write-back writes what the DJ changed on this unit, as it does on any stick. done: nothing
// of it is left to write. A library that is not brought up to date in this window is asked for again at the next insert.
func HandOver(ctx context.Context, mount string, o MountOptions) (done bool, err error) {
	o.StartBackground, o.StartVerification = nil, nil
	r, err := ConvertAtMount(ctx, mount, o)
	if err != nil || r.Protected {
		return false, err
	}
	if !o.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, o.Deadline.Add(-time.Second))
		defer cancel()
	}
	res, skipped, err := writeBackCues(ctx, mount, WriteBackOptions{SkipPreparingCheck: true})
	return err == nil && skipped == "" && res.PendingTargets == 0 && res.PendingSettle == 0 && res.DeferredTracks == 0, err
}
