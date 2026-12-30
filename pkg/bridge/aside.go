package bridge

// The library the bridge made on a rekordbox stick can be damaged beyond use: Engine writes a library before its journal is on the
// drive, so a stick pulled, or the power gone, while it did leaves a file SQLite cannot read, and every later insertion ended in that
// error although the export beside it was whole. Such a file is kept on the stick under another name, and the export is converted
// anew. Nothing of it is deleted and nothing of the export is written. Playlists made on the unit, and cues, loops and stars that
// were not written back into the export yet, are in the kept file only; the History is a database of its own and stays.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"modernc.org/sqlite"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

const (
	asideName    = "m.db.damaged" // a damaged library that is kept: the first under this name, the next under -2 to -5
	asideState   = ".rb-bridge-snapshot.damaged"
	asidePending = enginedb.PendingFile + ".damaged"
	asideMost    = 5
)

// freeAside is the number's ending of the first name that holds nothing, so that no kept library or journal is written over: ""
// for the first, then "-2" and on. A journal that lies alone under a name belongs to the library whose renaming was cut off, and
// that library takes the name with it.
func freeAside(dir string) (string, error) {
	there := func(p string) bool { _, err := os.Lstat(p); return !errors.Is(err, os.ErrNotExist) }
	journal := there(filepath.Join(dir, "m.db-journal"))
	pending := there(filepath.Join(dir, enginedb.PendingFile))
	for n := 1; n <= asideMost; n++ {
		end := ""
		if n > 1 {
			end = fmt.Sprintf("-%d", n)
		}
		name := filepath.Join(dir, asideName+end)
		if !there(name) && !(journal && there(name+"-journal")) && !(pending && there(filepath.Join(dir, asidePending+end))) {
			return end, nil
		}
	}
	return "", fmt.Errorf("%d damaged libraries are kept there already (%s to %s-%d)", asideMost, asideName, asideName, asideMost)
}

// Damaged: SQLite's own word that a file is not a whole database (SQLITE_CORRUPT, SQLITE_NOTADB). A busy file, a read that failed,
// a full or a protected drive and a time that ran out are none of that.
func Damaged(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && (se.Code()&0xff == 11 || se.Code()&0xff == 26)
}

// ConvertDrive is the window of an insertion, and what follows when it ends in SQLite's word that the drive's library cannot be
// read: that library is set aside and the window runs once more, which makes a new one. A drive that is in order is one window.
func ConvertDrive(ctx context.Context, mount string, o MountOptions) (MountResult, error) {
	res, err := ConvertAtMount(ctx, mount, o)
	if !Damaged(err) {
		return res, err
	}
	if !o.Unseen {
		log.Printf("rb-bridge: SQLite cannot read the drive's library; it stays where it is: Engine may have it open")
		return res, err
	}
	if aside := setAsideDamaged(ctx, mount); aside != nil {
		log.Printf("rb-bridge: SQLite cannot read the drive's library (%v); it stays where it is: %v", err, aside)
		return res, err
	}
	return ConvertAtMount(ctx, mount, o)
}

// setAsideDamaged renames the stick's library when SQLite cannot read it, so that the next window converts the export anew. Only for
// a drive Engine has not been told of, only a library the bridge made, only with room for a new one, and never over one that was
// kept before: five are kept, then it stays. An error says why it stays where it is.
func setAsideDamaged(ctx context.Context, mount string) error {
	dir := filepath.Join(mount, filepath.FromSlash(databaseSubdir))
	db := filepath.Join(dir, "m.db")
	ctx, unlock, err := rbstate.HoldVolume(ctx, mount, lockWait)
	if err != nil {
		return err
	}
	defer unlock()
	if !writableLibrary(mount) {
		return errors.New("the drive is read-only")
	}
	if st, err := os.Lstat(db); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not an ordinary file (%v)", db, err)
	}
	snapUUIDs := map[string]bool{}
	for _, name := range []string{rbstate.SnapshotName, rbstate.SnapshotName + ".next", rbstate.SwapName} {
		if h, err := rbstate.ReadHeaderFile(filepath.Join(dir, name)); err == nil && h.LibraryUUID != "" {
			snapUUIDs[h.LibraryUUID] = true
		}
	}
	if len(snapUUIDs) == 0 {
		return errors.New("it was not made from this drive's rekordbox export")
	}
	if _, uuid, exists, err := liveIdentityRO(ctx, db); err == nil && exists && uuid != "" && !snapUUIDs[uuid] {
		return errors.New("it was not made from this drive's rekordbox export")
	}
	if said, err := quickCheck(ctx, db); err != nil && !Damaged(err) {
		return fmt.Errorf("it cannot be looked at: %w", err)
	} else if err == nil && said == "ok" {
		return errors.New("SQLite finds it in order: what failed is something else")
	}
	if enginedb.OpenElsewhere(db) != 0 {
		return enginedb.ErrLibraryInUse
	}
	end, err := freeAside(dir)
	if err != nil {
		return err
	}
	r, err := compat.NewResolver(mount)
	if err != nil {
		return err
	}
	files, err := FindSources(r, mount)
	if err != nil || len(files) == 0 {
		return fmt.Errorf("no rekordbox export to make it anew from (%v)", err)
	}
	if free, ok := stickFree(mount); !ok || free < firstLibraryBytes(files)+firstReserve {
		return errors.New("the drive has no room for a new one")
	}
	// Keep the queued edits with the damaged library too: their numeric IDs may
	// refer to a different song after the export is rebuilt.
	kept := asideName + end
	if err := os.Rename(filepath.Join(dir, enginedb.PendingFile), filepath.Join(dir, asidePending+end)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Its journal first: never beside the new library. Then the library: from that rename on the drive has none, and the next window
	// makes one, whatever happens to the rest.
	if err := os.Rename(db+"-journal", filepath.Join(dir, kept+"-journal")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(db, filepath.Join(dir, kept)); err != nil {
		return err
	}
	_ = os.Rename(filepath.Join(dir, rbstate.SnapshotName), filepath.Join(dir, asideState+end))
	_ = rbstate.DropNext(dir)
	_ = os.Remove(filepath.Join(dir, rbstate.SwapName))
	if f, err := os.Open(dir); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
	log.Printf("rb-bridge: SQLite cannot read the drive's library: it is kept as %s/%s and made anew from the rekordbox export. Playlists made on the unit and cues not yet written back are in the kept file only", databaseSubdir, kept)
	return nil
}

func quickCheck(ctx context.Context, path string) (said string, err error) {
	db, err := openRO(path, 1000)
	if err != nil {
		return "", err
	}
	defer db.Close()
	err = db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&said)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return said, err
}
