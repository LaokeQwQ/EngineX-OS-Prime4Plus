package enginedb

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// A backup of m.db that ran out of room (or power) stayed under the backup's
// name, and later runs kept it as the drive's first backup.
func TestLibraryBackupLeavesNoPartialCopy(t *testing.T) {
	if dbPath := os.Getenv("ENGINEX_BACKUP_CHILD"); dbPath != "" {
		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		signal.Ignore(syscall.SIGXFSZ)
		if err := unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: 64 << 10, Max: 64 << 10}); err != nil {
			t.Fatal(err)
		}
		if _, err := relocateBackup(context.Background(), db, dbPath); err == nil {
			t.Fatal("relocation backup succeeded past the size limit")
		}
		if _, err := beatgridBackup(context.Background(), db, dbPath); err == nil {
			t.Fatal("beatgrid backup succeeded past the size limit")
		}
		return
	}
	dbPath := filepath.Join(t.TempDir(), "m.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE Track (b BLOB); WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<256) INSERT INTO Track SELECT randomblob(4096) FROM n`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLibraryBackupLeavesNoPartialCopy$", "-test.v")
	cmd.Env = append(os.Environ(), "ENGINEX_BACKUP_CHILD="+dbPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	left, _ := filepath.Glob(dbPath + ".*")
	if len(left) != 0 {
		t.Fatalf("partial backups left beside m.db: %v", left)
	}
	// With room again, both backups are whole copies.
	db, err = sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A copy a pull left under its temporary name does not stay on the drive.
	cut := dbPath + BeatgridRepairBackupSuffix + ".tmp-1"
	if err := os.WriteFile(cut, []byte("part"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := os.Stat(cut); !os.IsNotExist(err) {
			t.Errorf("cut copy still there: %v", err)
		}
	}()
	for _, backup := range []func(context.Context, *sql.DB, string) (string, error){relocateBackup, beatgridBackup} {
		p, err := backup(context.Background(), db, dbPath)
		if err != nil {
			t.Fatal(err)
		}
		c, err := sql.Open("sqlite", p)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		err = c.QueryRow(`SELECT count(*) FROM Track`).Scan(&n)
		c.Close()
		if err != nil || n != 256 {
			t.Fatalf("%s: %d rows, %v", p, n, err)
		}
	}
}
