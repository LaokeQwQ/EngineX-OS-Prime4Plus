package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

const (
	bridgeOff   = "ENGINEX-RB-OFF"
	bridgeMerge = "ENGINEX-RB-MERGE"
)

// OFF wins even over an outstanding publication or an old MERGE directory.
func bridgeDisabled(mount string) bool {
	_, err := os.Lstat(filepath.Join(mount, bridgeOff))
	return !errors.Is(err, os.ErrNotExist)
}

// Off reports that the DJ switched the rekordbox import off for the drive: its analysis is not taken either.
func Off(mount string) bool { return bridgeDisabled(mount) }

// Check before opening m.db for editing (even library initialization can
// change Information), adopting old state, or publishing a pending swap.
// The caller holds the volume lock. A worker may stage; only a mount can
// replace the database and must have made a verified backup first.
func allowBridgeImport(ctx context.Context, mount, dir string, publish bool) (bool, error) {
	if bridgeDisabled(mount) {
		return false, nil
	}
	file := filepath.Join(dir, "m.db")
	info, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("bridge: unsafe library file")
	}
	if info.Size() == 0 {
		return true, nil
	}
	commit, uuid, _, err := liveIdentityRO(ctx, file)
	if err != nil {
		return false, err
	}
	if uuid != "" && commit > 0 {
		// A cut after SQL commit can leave its matching snapshot under the
		// pending name. Only a generation belonging to this database counts.
		for _, name := range []string{rbstate.SnapshotName, rbstate.SnapshotName + ".next", rbstate.SwapName} {
			h, e := rbstate.ReadHeaderFile(filepath.Join(dir, name))
			if e == nil && h.LibraryUUID == uuid && h.Commit == commit {
				return true, nil
			}
		}
	}
	_, content, err := liveLibrary(ctx, file)
	if err != nil || !content {
		return err == nil, err
	}
	consent, err := os.Lstat(filepath.Join(mount, bridgeMerge))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if (consent == nil || !consent.IsDir()) && !legacyOwned(ctx, file, dir) {
		return false, nil
	}
	// A restored native database can carry the original UUID without the
	// import commit. Do not apply the later snapshot's list IDs to it.
	if h, e := rbstate.ReadHeader(dir); e == nil && h.LibraryUUID == uuid && h.Commit != commit {
		return false, errors.New("bridge: saved import state belongs to another library revision")
	}
	if publish {
		if err := backupBeforeMerge(ctx, dir, file); err != nil {
			return false, fmt.Errorf("bridge: cannot back up the Engine library: %w", err)
		}
	}
	return true, nil
}

// A legacy marker is not evidence on its own. Match every track by both
// local ID and path. A list ID alone cannot establish ownership of extras.
func legacyOwned(ctx context.Context, file, dir string) bool {
	old := filepath.Join(dir, oldStateName)
	if st, err := os.Lstat(old); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return false
	}
	db, err := openRO(file, 1000)
	if err != nil {
		return false
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "ATTACH DATABASE ? AS legacy", roURI(old)); err != nil {
		return false
	}
	var owned bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM Track)
 AND NOT EXISTS(SELECT 1 FROM Track t WHERE NOT EXISTS
  (SELECT 1 FROM legacy.BridgeState b WHERE b.path=t.path AND b.trackId=t.id))
 AND NOT EXISTS(SELECT 1 FROM Playlist p WHERE NOT EXISTS
  (SELECT 1 FROM legacy.BridgePlaylist b WHERE b.listId=p.id))`).Scan(&owned)
	return err == nil && owned
}

// Engine can rebuild an entire exported tree as empty root folders with new
// IDs. Match the complete set of source keys before recovering that scaffold.
// An empty root playlist could be the DJ's: never fill it based on its title.
func (w *window) recoverEmptyRoots(live map[int64]bool) error {
	if w.partial || w.view == nil || len(live) == 0 {
		return nil
	}
	for _, l := range w.snap.Lists {
		if l.EngineID <= 0 || live[l.EngineID] {
			return nil
		}
	}
	roots := map[string]*rbstate.List{}
	seen := make(map[string]bool, len(w.view.Lists))
	for _, l := range w.view.Lists {
		old := w.snap.Lists[l.Key]
		if seen[l.Key] {
			return nil
		}
		seen[l.Key] = true
		if old == nil {
			// A list the previous source tree did not have (a new root
			// folder, a new root playlist or a new descendant) is not part
			// of the rebuilt scaffold: only old root folders are matched
			// below, every Engine list must be one of them, and the merge
			// creates the new list afterwards. The DJ's own lists stay safe
			// through the Engine-side checks (no memberships at all, and no
			// Engine list beyond the old root folders).
			continue
		}
		if l.Parent != "" {
			continue
		}
		if !l.Folder || roots[l.Name] != nil {
			return nil
		}
		roots[l.Name] = old
	}
	// Every list from the previous source tree must still be present. New
	// descendants are allowed, but a missing or renamed old child means the
	// source tree is not the rebuilt scaffold we can safely recover.
	if len(seen) < len(w.snap.Lists) {
		return nil
	}
	for key := range w.snap.Lists {
		if !seen[key] {
			return nil
		}
	}
	if len(roots) != len(live) {
		return nil
	}
	db, err := openRO(w.file(), 1000)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(w.ctx, `SELECT id,title FROM Playlist WHERE parentListId=0
 AND isPersisted=1 AND isExplicitlyExported=1 AND NOT EXISTS(SELECT 1 FROM PlaylistEntity)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	recovered := make(map[*rbstate.List]int64)
	for rows.Next() {
		var id int64
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			return err
		}
		if l := roots[title]; l != nil {
			recovered[l] = id
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(recovered) == len(live) {
		for l, id := range recovered {
			l.EngineID, l.Hash = id, ""
		}
		w.dirty = true
	}
	return nil
}

type mergeReader struct {
	ctx context.Context
	r   io.Reader
}

func (r mergeReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

func backupBeforeMerge(ctx context.Context, dir, file string) error {
	if enginedb.OpenElsewhere(file) != 0 {
		return enginedb.ErrLibraryInUse
	}
	if err := checkSQLiteSidecars(file); err != nil {
		return err
	}
	state := enginedb.LibraryState(file)
	src, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer src.Close()
	// A new directory for each attempt works on FAT32 (no hard links).
	// Until readback succeeds, no file in it is called m.db.
	folder, err := os.MkdirTemp(dir, "EngineX-backup-")
	if err != nil {
		return err
	}
	partial := filepath.Join(folder, "m.db.partial")
	defer os.Remove(folder)
	defer os.Remove(partial)
	dst, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(dst, sum), mergeReader{ctx, src})
	if err == nil {
		err = dst.Sync()
	}
	if e := dst.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}

	copyFile, err := os.Open(partial)
	if err != nil {
		return err
	}
	check := sha256.New()
	_, err = io.Copy(check, mergeReader{ctx, copyFile})
	copyFile.Close()
	if err != nil {
		return err
	}
	if !bytes.Equal(sum.Sum(nil), check.Sum(nil)) {
		return errors.New("backup checksum mismatch")
	}
	db, err := openRO(partial, 1000)
	if err != nil {
		return err
	}
	var status string
	err = db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&status)
	db.Close()
	if err != nil {
		return err
	}
	if status != "ok" {
		return errors.New("backup failed SQLite quick_check")
	}
	if err := checkSQLiteSidecars(file); err != nil {
		return err
	}
	if state == "" || state != enginedb.LibraryState(file) || enginedb.OpenElsewhere(file) != 0 {
		return enginedb.ErrLibraryChanged
	}
	if err := os.Rename(partial, filepath.Join(folder, "m.db")); err != nil {
		return err
	}
	for _, d := range []string{folder, dir} {
		f, err := os.Open(d)
		if err != nil {
			return err
		}
		err = f.Sync()
		f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
