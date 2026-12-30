package dbhealer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

// Engine's file layer lets a change reach the drive without a journal that could undo it: pulled, or the power gone, half way, and
// the table has the new row while an index does not, or the other way round. quick_check, which the insertion runs, does not compare
// the two. A song is then missing from a sorted list, and the next change to it ends in "database disk image is malformed", which
// used to put the whole verified copy in place of the library. An index is nothing but its table sorted: made anew, nothing is lost.
//
// integrity_check does compare, and takes several times as long as quick_check (1,500 to 25,000 songs: a few hundredths of a second
// to a second more, on a machine much faster than a unit). So it takes the place of the insertion's check only for a drive that was
// not ejected. The drive carries a note: an insertion marks it "in use", and a proper Eject (tools/edisksd-hook:
// note_ejected_library) writes down what m.db is like then. A drive that comes back as it was ejected gets the quick check. One that
// was pulled, or whose player lost power or was turned off with it, or that a computer wrote to, is compared.
const (
	verifiedFile = ".enginex-backup/verified"
	verifiedHead = "EngineX verified 1\n" // another number when the comparison looks for more
	inUseHead    = "EngineX in use 1\n"   // compared, or as ejected: a proper Eject may write the record
	noteSize     = 512
	indexTried   = ".enginex-indexes-tried" // in Database2: a comparison did not come to its end (checked.go, tried)
)

// errNotAnIndex: what the comparison found is not repaired by making an index anew.
var errNotAnIndex = errors.New("damage beyond the indexes")

var brokenIndex = lazyre.New(`(?:row \d+ missing from index|wrong # of entries in index|non-unique entry in index) (\S+)`)

// verifiedNow is what the record says of the library on mount as it is: what SQLite counts up with every change (bytes 24 to 27 of its
// header), and the file's size and time. A library with a journal that holds something has none: a change is under way, or was cut off.
func verifiedNow(mount string) (string, bool) {
	p := filepath.Join(mount, "Engine Library", "Database2", "m.db")
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	_, counter, ok, err := readSQLiteHeader(p)
	if err != nil || !ok {
		return "", false
	}
	if j, err := os.Lstat(p + "-journal"); err == nil && j.Size() > 0 {
		return "", false
	}
	return fmt.Sprintf("%sm.db %d %d %d\n", verifiedHead, counter, st.Size(), st.ModTime().Unix()), true
}

func readVerified(mount string) string {
	p := filepath.Join(mount, verifiedFile)
	if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() || st.Size() != noteSize {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(b), "\x00")
}

// writeNote writes the note and waits for the drive: "in use" has to be there before anybody writes into the library, or a pulled
// drive comes back with the record of the Eject before. It is always of one size and written in place: one sector, and no change to
// the file system once it is there. A note that was cut off says nothing, and the drive is compared.
func writeNote(mount, content string) {
	p := filepath.Join(mount, verifiedFile)
	if st, err := os.Lstat(filepath.Dir(p)); errors.Is(err, os.ErrNotExist) {
		if os.Mkdir(filepath.Dir(p), 0o755) != nil {
			return
		}
	} else if err != nil || !st.IsDir() {
		return
	}
	if st, err := os.Lstat(p); err == nil && !st.Mode().IsRegular() {
		return
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	b := make([]byte, noteSize)
	copy(b, content)
	if _, err := f.Write(b); err == nil && f.Truncate(noteSize) == nil {
		_ = f.Sync()
	}
}

// NoteEjected writes the record at a proper Eject, after the last write to the drive. Only for a drive that was marked in use: a
// library that nothing has compared gets none. On a unit the mount hook does this itself, without starting a program (tools/edisksd-hook:
// note_ejected_library); this is for whatever ejects a drive without the hook, the gates and the tests.
func NoteEjected(mount string) {
	if !strings.HasPrefix(readVerified(mount), inUseHead) {
		return
	}
	if now, ok := verifiedNow(mount); ok {
		writeNote(mount, now)
	}
}

// beforeIndexCompare, when a test sets it, runs before the indexes are compared, with the time the comparison gets.
var beforeIndexCompare func(context.Context)

// verifiedIndexes is one insertion's look at the indexes.
type verifiedIndexes struct {
	mount                    string
	due                      bool          // not as the record says: to be compared
	rebuilt                  []string      // index names
	entries, performanceRows int           // removed: they stood for a song that is not there
	took                     time.Duration // by the comparison: not held against the library as time that it takes at every insertion
}

// arrive reads the note as the drive came and, before anything writes into the library, takes the record of the last Eject away.
func (v *verifiedIndexes) arrive() {
	now, ok := verifiedNow(v.mount)
	note := readVerified(v.mount)
	v.due = !ok || note != now
	if !v.due {
		v.inOrder()
	} else if note != "" {
		_ = os.Remove(filepath.Join(v.mount, verifiedFile))
	}
}

func (v *verifiedIndexes) inOrder() {
	v.due = false
	if !strings.HasPrefix(readVerified(v.mount), inUseHead) {
		writeNote(v.mount, inUseHead)
	}
}

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// compare says what SQLite finds wrong with a database, its indexes against its tables included; nothing when it is in order.
func compare(ctx context.Context, q querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, "PRAGMA main.integrity_check")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var said []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, err
		}
		said = append(said, line)
	}
	if err := rows.Err(); err != nil || len(said) == 1 && said[0] == "ok" {
		return nil, err
	}
	return said, nil
}

func namedIndexes(said []string, into []string) []string {
	for _, line := range said {
		for _, m := range brokenIndex.FindAllStringSubmatch(line, -1) {
			if !slices.Contains(into, m[1]) {
				into = append(into, m[1])
			}
		}
	}
	return into
}

// rebuildBrokenIndexes makes anew the indexes that said names, and keeps that only when SQLite then finds the whole database in order.
func rebuildBrokenIndexes(ctx context.Context, db *sql.DB, said []string) ([]string, error) {
	names := namedIndexes(said, nil)
	if len(names) == 0 {
		return nil, errNotAnIndex
	}
	err := transactionContext(ctx, db, func(tx *sql.Tx) error {
		// SQLite says at most 100 things at once: an index can be named only after another was made anew.
		for done := 0; done < len(names); {
			for ; done < len(names); done++ {
				if _, err := tx.ExecContext(ctx, `REINDEX main."`+strings.ReplaceAll(names[done], `"`, `""`)+`"`); err != nil {
					return err
				}
			}
			left, err := compare(ctx, tx)
			if err != nil || left == nil {
				return err
			}
			if names = namedIndexes(left, names); done == len(names) {
				return errNotAnIndex
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

// sideNames are the drive's other databases. They are small, and the insertion has its own look at whether they are damaged.
var sideNames = []string{"hm.db", "sm.db", "stm.db"}

// check is the insertion's check of a library that is due: quick_check's answer, from a comparison of the indexes too. "ok" when the
// library is in order or was made so. Whatever it cannot repair is answered with quick_check's own words, so that nothing is done to a
// library that the check before would have left alone: the verified copy takes its place for no more than it did.
//
// A comparison takes longer than the check it stands in for, so it gets half of the time there is and quick_check the rest: a library
// too large for it is checked as before, at this insertion. After one that did not come to its end, or found what it cannot repair, the
// next insertions do not try again (checked.go).
func (v *verifiedIndexes) check(ctx context.Context, db *sql.DB) (string, error) {
	quick := func() (string, error) {
		var said string
		err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&said)
		return said, err
	}
	dir := filepath.Join(v.mount, "Engine Library", "Database2")
	size, _, _, err := readSQLiteHeader(filepath.Join(dir, "m.db"))
	if err != nil {
		return quick()
	}
	triedPath, all := filepath.Join(dir, indexTried), timeLeft(ctx)
	if _, out := leaveOut(triedPath, size, all); out {
		return quick()
	}
	// SQLite's comparison looks every row up in every index: with the usual 2 MiB of pages it asks the system for them again and again.
	_, _ = db.ExecContext(ctx, "PRAGMA cache_size=-16000")
	half, cancel := halfOfTheTime(ctx)
	defer cancel()
	began := time.Now()
	if beforeIndexCompare != nil {
		beforeIndexCompare(half)
	}
	said, err := compare(half, db)
	var rebuilt []string
	if err == nil && said != nil {
		rebuilt, err = rebuildBrokenIndexes(half, db, said)
	}
	if err != nil {
		v.took += time.Since(began)
		cut := errors.Is(half.Err(), context.DeadlineExceeded)
		if ctx.Err() != nil || !cut && (isSQLiteBusy(err) || isOperationalIOError(err)) {
			return "", err // nothing was learned about the library
		}
		if all > 0 {
			tried{Size: size, MS: all.Milliseconds(), Left: leaveCut, Cut: cut}.write(triedPath)
		}
		return quick()
	}
	v.took += time.Since(began)
	_ = os.Remove(triedPath)
	v.rebuilt = append(v.rebuilt, rebuilt...)
	if err := v.dropHalves(ctx, db); err != nil && (ctx.Err() != nil || isOperationalIOError(err)) {
		return "", err
	}
	for _, name := range sideNames {
		v.rebuildSide(ctx, filepath.Join(dir, name), name)
	}
	v.inOrder()
	return "ok", nil
}

// rebuildSide does the same for one of the other databases, as far as it can. One with a journal beside it is left to whoever owns that.
func (v *verifiedIndexes) rebuildSide(ctx context.Context, p, name string) {
	if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() || pendingJournalWhy(p) != "" {
		return
	}
	// Read once from its start to its end, as the insertion does with m.db: page by page, a history of 3 MB takes a slow drive seconds.
	half, cancel := halfOfTheTime(ctx)
	readLibraryAhead(half, p)
	cancel()
	db, err := openWithBusyTimeout(ctx, p, false, probeBusyTimeoutMS(ctx))
	if err != nil {
		return
	}
	defer db.Close()
	said, err := compare(ctx, db)
	if err != nil || said == nil {
		return
	}
	rebuilt, err := rebuildBrokenIndexes(ctx, db, said)
	if err != nil {
		return
	}
	for _, index := range rebuilt {
		v.rebuilt = append(v.rebuilt, name+": "+index)
	}
}

// dropHalves removes what only half of a change leaves behind and integrity_check does not see. A row of cues and grid without its
// song: Engine makes that row itself when it adds a song, and cannot add one whose number such a row has. A playlist entry of this
// library's own for a song that is not there (another library's has that library's uuid): it shows nothing, and it is removed only
// where the same library shows that a change was cut off, a library that came like this from somewhere else keeps it as before.
func (v *verifiedIndexes) dropHalves(ctx context.Context, db *sql.DB) error {
	var uuid string
	if err := db.QueryRowContext(ctx, "SELECT COALESCE(uuid,'') FROM Information LIMIT 1").Scan(&uuid); err != nil {
		return err
	}
	for _, half := range []struct {
		table, where string
		args         []any
		count        *int
		when         bool
	}{
		{"PerformanceData", "NOT EXISTS(SELECT 1 FROM Track t WHERE t.id = PerformanceData.trackId)", nil, &v.performanceRows, true},
		{"PlaylistEntity", "databaseUuid = ? AND databaseUuid <> '' AND trackId > 0 AND NOT EXISTS(SELECT 1 FROM Track t WHERE t.id = PlaylistEntity.trackId)", []any{uuid}, &v.entries, len(v.rebuilt) > 0},
	} {
		if !half.when {
			continue
		}
		var there bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+half.table+" WHERE "+half.where+")", half.args...).Scan(&there); err != nil {
			return err
		}
		if !there {
			continue
		}
		res, err := db.ExecContext(ctx, "DELETE FROM "+half.table+" WHERE "+half.where, half.args...)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		*half.count += int(n)
	}
	return nil
}
