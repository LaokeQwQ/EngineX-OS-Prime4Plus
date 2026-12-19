package dbhealer

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func cutRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func cutWrite(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func cutOpen(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func cutClose(t *testing.T, db *sql.DB) {
	t.Helper()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func cutSeed(t *testing.T) (string, string) {
	t.Helper()
	mount, path := seedPopulatedS4Mount(t, 3, 1)
	db := cutOpen(t, path)
	for id := 1; id <= 3; id++ {
		mustExec(t, db, "UPDATE Track SET isAnalyzed=1 WHERE id=?", id)
		mustExec(t, db, `UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?, quickCues=?, loops=?, thirdPartySourceId=?, activeOnLoadLoops=1 WHERE trackId=?`,
			rawTrack(1e7), s19TestOverviewBlob(1e7/1024, byte(id)), rawBeats(nil),
			quickCuesBlob(float64(id)*1000, [4]byte{255, 10, 20, byte(id)}), rawLoop(22050, 44100), 40+id, id)
	}
	cutClose(t, db)
	return mount, path
}

// Typed values preserve NULL, types and every payload byte. Include track IDs and
// paths, all performance fields, playlist members, and next pointers, not just counts.
func cutState(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var state []string
	for _, q := range []string{
		"SELECT id,path FROM Track ORDER BY id",
		"SELECT trackId,trackData,overviewWaveFormData,beatData,quickCues,loops,thirdPartySourceId,activeOnLoadLoops FROM PerformanceData ORDER BY trackId",
		"SELECT id,title FROM Playlist ORDER BY id",
		"SELECT id,listId,trackId,databaseUuid,nextEntityId,membershipReference FROM PlaylistEntity ORDER BY id",
	} {
		state = append(state, cutRows(t, db, q)...)
	}
	return state
}

func cutRows(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	rows, err := db.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		values := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%#v", values))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Includes all persistent rows (including sequence counters and maintenance tables)
// and DDL bodies, independently of page layout, schema-cookie changes or traversal order.
func cutLogicalDB(t *testing.T, path string) map[string][]string {
	t.Helper()
	db := cutOpen(t, path)
	defer cutClose(t, db)
	rows, err := db.Query("SELECT name FROM sqlite_schema WHERE type='table'")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{"sqlite_schema": cutRows(t, db, "SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name")}
	for _, name := range names {
		rs := cutRows(t, db, `SELECT * FROM "`+strings.ReplaceAll(name, `"`, `""`)+`"`)
		slices.Sort(rs)
		out[name] = rs
	}
	return out
}

func cutLiveState(t *testing.T, path string) []string {
	t.Helper()
	db := cutOpen(t, path)
	defer cutClose(t, db)
	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity_check = %q, %v", integrity, err)
	}
	return cutState(t, db)
}

func cutWantState(t *testing.T, path string, want []string) {
	t.Helper()
	got := cutLiveState(t, path)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("live track, performance data or playlist differs from the last committed state")
	}
}

func cutHeal(t *testing.T, mount string) Report {
	t.Helper()
	r, err := HealMount(mount, 0)
	if err != nil || !r.Healthy || r.BaseHealDeferred {
		t.Fatalf("full heal: %+v, %v", r, err)
	}
	return r
}

func cutMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("want absent %s: %v", path, err)
	}
}

// Two genuine SQLite transactions. Keep all frames of the first commit and a
// torn final frame of the second; the independently damaged SHM must be rebuilt.
// Reading just the main file would see neither commit, and trusting a torn frame
// would apply both. Neither is acceptable.
func TestPowerCutTornWALPreservesLastCompleteCue(t *testing.T) {
	mount, path := cutSeed(t)
	db := cutOpen(t, path)
	mustExec(t, db, "PRAGMA journal_mode=WAL")
	mustExec(t, db, "PRAGMA wal_autocheckpoint=0")
	main := cutRead(t, path)
	before := cutState(t, db)
	update := func(n float64) {
		mustExec(t, db, "UPDATE PerformanceData SET quickCues=? WHERE trackId=1", quickCuesBlob(n, [4]byte{255, 3, 9, 7}))
	}
	update(9001)
	want := cutState(t, db)
	committed := cutRead(t, path+"-wal")
	update(58000)
	later := cutRead(t, path+"-wal")
	if len(committed) <= 32 || len(later) <= len(committed)+1 || !bytes.Equal(later[:len(committed)], committed) || reflect.DeepEqual(before, want) || reflect.DeepEqual(want, cutState(t, db)) {
		t.Fatal("fixture did not isolate two distinct WAL commits")
	}
	cutClose(t, db)
	cutWrite(t, path, main)
	cutWrite(t, path+"-wal", later[:len(later)-1])
	cutWrite(t, path+"-shm", []byte("incomplete shm"))
	cutHeal(t, mount)
	cutWantState(t, path, want)
}

func TestPowerCutCorruptCompanions(t *testing.T) {
	for _, kind := range []string{"intact-main", "truncated-unbacked", "truncated-backed"} {
		t.Run(kind, func(t *testing.T) {
			mount, path := cutSeed(t)
			want := cutLiveState(t, path)
			var backup string
			var originalBackup []byte
			if kind == "truncated-backed" {
				cutHeal(t, mount)
				var err error
				backup, _, err = verifySnapshot(mount)
				if err != nil {
					t.Fatal(err)
				}
				originalBackup = cutRead(t, backup)
			}
			data := cutRead(t, path)
			if kind != "intact-main" {
				data = data[:57]
				cutWrite(t, path, data)
			}
			wal := []byte("not a complete WAL header")
			shm := []byte("torn SHM index")
			cutWrite(t, path+"-wal", wal)
			cutWrite(t, path+"-shm", shm)
			r, err := HealMount(mount, 0)
			switch kind {
			case "truncated-unbacked":
				if err == nil || r.Healthy || r.RestoredFromBackup {
					t.Fatalf("no verified source: %+v %v", r, err)
				}
				for suffix, w := range map[string][]byte{"": data, "-wal": wal, "-shm": shm} {
					if !bytes.Equal(cutRead(t, path+suffix), w) {
						t.Fatalf("%q changed", suffix)
					}
				}
			default:
				if err != nil || !r.Healthy || r.RestoredFromBackup != (kind == "truncated-backed") {
					t.Fatalf("heal %s: %+v %v", kind, r, err)
				}
				cutWantState(t, path, want)
				if backup != "" {
					if !bytes.Equal(cutRead(t, backup), originalBackup) {
						t.Fatal("known-good snapshot clobbered")
					}
					dirs, err := filepath.Glob(filepath.Join(snapshotDir(mount), "corrupt-*"))
					if err != nil || len(dirs) != 1 {
						t.Fatalf("quarantine: %v %v", dirs, err)
					}
					for suffix, w := range map[string][]byte{"": data, "-wal": wal, "-shm": shm} {
						if !bytes.Equal(cutRead(t, filepath.Join(dirs[0], "m.db"+suffix)), w) {
							t.Fatalf("quarantined %q differs from damaged input", suffix)
						}
					}
				}
			}
		})
	}
}

func TestHealIdempotencyFullPass(t *testing.T) {
	mount, path := cutSeed(t)
	// A deliberately non-ID entity order: 2 -> 1 -> 3. Only its tail is damaged.
	db := cutOpen(t, path)
	mustExec(t, db, "UPDATE PlaylistEntity SET nextEntityId=CASE id WHEN 2 THEN 1 WHEN 1 THEN 3 ELSE 0 END")
	// Backdate before either pass; an unintended repeated Track timestamp update
	// cannot hide behind the two passes sharing a one-second clock tick.
	mustExec(t, db, "UPDATE Track SET lastEditTime=946684800")
	want := cutState(t, db)
	mustExec(t, db, "UPDATE PlaylistEntity SET nextEntityId=99 WHERE id=3")
	cutClose(t, db)
	if r := cutHeal(t, mount); r.PlaylistEntities != 1 {
		t.Fatalf("broken chain tail was not repaired: %+v", r)
	}
	cutWantState(t, path, want)
	logical := cutLogicalDB(t, path)
	dbSum := hashFile(t, path)
	// The administrative full heal reinstalls helper DDL. Compare logical state,
	// not SQLite page layout or schema cookies, in this mode.
	if r := cutHeal(t, mount); libraryChanges(r) != 0 || r.RestoredFromBackup || r.ReanalysisPending != 0 {
		t.Fatalf("unexpected repeat repair: %+v", r)
	}
	cutWantState(t, path, want)
	after := cutLogicalDB(t, path)
	// SQLite owns sqlite_stat1. PRAGMA optimize can populate optimizer stats for
	// the indexes installed on the first pass; that is not DJ library data.
	plannerSame := reflect.DeepEqual(logical["sqlite_stat1"], after["sqlite_stat1"])
	delete(logical, "sqlite_stat1")
	delete(after, "sqlite_stat1")
	if !reflect.DeepEqual(logical, after) {
		for key, before := range logical {
			if !reflect.DeepEqual(before, after[key]) {
				t.Errorf("second full pass mutated %s", key)
			}
		}
		t.Fatalf("second full pass changed persistent library state (%d -> %d tables)", len(logical), len(after))
	}
	t.Logf("second administrative pass: all application rows and DDL identical; planner stats unchanged: %t; m.db bytes unchanged: %t", plannerSame, dbSum == hashFile(t, path))
	// The deployed data-only on-mount path must also leave the file byte-identical
	// once it has settled, not just produce the same results in a query.
	if r, err := HealMountDataOnly(mount, 0); err != nil || !r.Healthy {
		t.Fatalf("data-only: %+v %v", r, err)
	}
	sum := hashFile(t, path)
	if r, err := HealMountDataOnly(mount, 0); err != nil || !r.Healthy || libraryChanges(r) != 0 || hashFile(t, path) != sum {
		t.Fatalf("repeat data-only pass modified live library: %+v %v", r, err)
	}
	cutWantState(t, path, want)
}

func TestInterruptedHealStaleRestoreAndNewerCue(t *testing.T) {
	for _, partial := range []bool{true, false} {
		t.Run(fmt.Sprintf("partial=%v", partial), func(t *testing.T) {
			mount, path := cutSeed(t)
			cutHeal(t, mount)
			backup, _, err := verifySnapshot(mount)
			if err != nil {
				t.Fatal(err)
			}
			image := cutRead(t, backup)
			tmp := filepath.Join(filepath.Dir(path), ".m.db.restore.tmp")
			if partial {
				cutWrite(t, tmp, image[:len(image)/2])
			} else {
				cutWrite(t, tmp, image)
			}
			// This is not a healer-owned backup; it must not be "cleaned up".
			userBackup := filepath.Join(filepath.Dir(path), "my-m.db.bak")
			cutWrite(t, userBackup, image)
			db := cutOpen(t, path)
			mustExec(t, db, "UPDATE PerformanceData SET quickCues=? WHERE trackId=2", quickCuesBlob(707, [4]byte{255, 77, 55, 33}))
			want := cutState(t, db)
			cutClose(t, db)
			if r := cutHeal(t, mount); r.RestoredFromBackup {
				t.Fatal("stale staged image replaced intact library")
			}
			cutMissing(t, tmp)
			cutMissing(t, restorePendingPath(mount))
			cutWantState(t, path, want)
			if !bytes.Equal(cutRead(t, userBackup), image) || !bytes.Equal(cutRead(t, backup), image) {
				t.Fatal("backup was changed")
			}
		})
	}
}

func TestPowerCutReadOnlyPendingJournal(t *testing.T) {
	mount, path := cutSeed(t)
	dbBytes := cutRead(t, path)
	// Never open the crashed set for writing just to inspect it on read-only media.
	wal := []byte("short wal header")
	cutWrite(t, path+"-wal", wal)
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	r, err := HealMount(mount, 0)
	if err == nil || !r.ReadOnly || r.Healthy {
		t.Fatalf("read-only library with pending WAL: %+v %v", r, err)
	}
	if !bytes.Equal(cutRead(t, path), dbBytes) || !bytes.Equal(cutRead(t, path+"-wal"), wal) {
		t.Fatal("inspection changed the library/sidecars")
	}
	for _, p := range []string{path + "-journal", path + "-shm", filepath.Join(mount, ".enginex-backup")} {
		cutMissing(t, p)
	}
}

func TestPowerCutPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory mode bits; read-only case runs independently")
	}
	mount, path := cutSeed(t)
	dir := filepath.Dir(path)
	sum := hashFile(t, path)
	if err := os.Chmod(dir, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
	r, err := HealMount(mount, 0)
	if !errors.Is(err, os.ErrPermission) || r.Healthy {
		t.Fatalf("denied directory: %+v %v", r, err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if hashFile(t, path) != sum {
		t.Fatal("denied heal modified m.db")
	}
	for _, p := range []string{path + "-journal", path + "-shm", path + "-wal", filepath.Join(mount, ".enginex-backup")} {
		cutMissing(t, p)
	}
}

// Keep a genuine SQLite read transaction open in a second process. It signals
// readiness only after SELECT has acquired the read lock; closure of stdin
// releases it, including on parent failure. No sleeps or global test hooks.
func TestPowerCutActiveReader(t *testing.T) {
	const env = "ENGINEX_TEST_CUT_READER"
	if path := os.Getenv(env); path != "" {
		db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM Track").Scan(&n); err != nil || n != 3 {
			t.Fatalf("reader: %d %v", n, err)
		}
		f := os.NewFile(3, "ready")
		if _, err := f.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
		return
	}
	if runtime.GOOS != "linux" {
		t.Skip("mount in-use detection relies on Linux /proc")
	}
	mount, path := cutSeed(t)
	before := hashFile(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPowerCutActiveReader$")
	cmd.Env = append(os.Environ(), env+"="+path)
	cmd.Stderr = os.Stderr
	rfd, wfd, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rfd.Close()
	defer wfd.Close()
	cmd.ExtraFiles = []*os.File{wfd}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = input.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("reader process: %v", err)
		}
	}()
	wfd.Close()
	var ready [1]byte
	if _, err := io.ReadFull(rfd, ready[:]); err != nil || ready[0] != 1 {
		t.Fatalf("reader not ready: %v", err)
	}
	r, err := HealMount(mount, 0)
	if !errors.Is(err, errLibraryInUse) || r.Healthy {
		t.Fatalf("active reader: %+v %v", r, err)
	}
	if hashFile(t, path) != before {
		t.Fatal("in-use refusal changed m.db")
	}
	for _, p := range []string{path + "-journal", path + "-shm", path + "-wal", filepath.Join(mount, ".enginex-backup")} {
		cutMissing(t, p)
	}
}

func TestPowerCutSQLiteBusy(t *testing.T) {
	mount, path := cutSeed(t)
	sum := hashFile(t, path)
	// Same-process connections are excluded from the /proc Engine guard. This
	// forces SQLite itself to reject the heal, rather than exercising that guard twice.
	owner := cutOpen(t, path)
	mustExec(t, owner, "BEGIN EXCLUSIVE")
	defer owner.Exec("ROLLBACK")
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	r, err := HealMountWithOptions(ctx, mount, MountOptions{})
	if err == nil || r.Healthy || (!isSQLiteBusy(err) && !errors.Is(err, context.DeadlineExceeded)) {
		t.Fatalf("SQLite lock was not refused: %+v %v", r, err)
	}
	if hashFile(t, path) != sum {
		t.Fatal("busy heal modified m.db")
	}
	for _, p := range []string{path + "-journal", path + "-shm", path + "-wal", filepath.Join(mount, ".enginex-backup")} {
		cutMissing(t, p)
	}
}
