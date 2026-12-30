package bridge

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// damage makes the stick's library one SQLite cannot read: everything behind the file's own header in its first page is zero, as
// after a write that was cut off there. It returns the file's bytes.
func damage(t *testing.T, mount string) []byte {
	t.Helper()
	p := filepath.Join(dbDir(mount), "m.db")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	clear(b[100:4096])
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return b
}

func damageTrackRoot(t *testing.T, mount string) []byte {
	t.Helper()
	db := openStickDB(t, mount)
	var pageSize, root int
	if err := db.QueryRow(`PRAGMA page_size`).Scan(&pageSize); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT rootpage FROM sqlite_master WHERE type='table' AND name='Track'`).Scan(&root); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dbDir(mount), "m.db")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	start, end := (root-1)*pageSize, root*pageSize
	if start < 0 || end > len(b) {
		t.Fatalf("Track root page %d outside %d-byte database", root, len(b))
	}
	clear(b[start:end])
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestUnownedOrUnreadableLibraryIsNotSetAside(t *testing.T) {
	t.Run("stale_snapshot_native_uuid", func(t *testing.T) {
		mount := stick(t)
		mountNow(t, mount, MountOptions{})
		db := openStickDB(t, mount)
		if _, err := db.Exec(`UPDATE Information SET uuid='11111111-2222-3333-4444-555555555555', lastRekordBoxLibraryImportReadCounter=0`); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		broken := damageTrackRoot(t, mount)
		if err := setAsideDamaged(context.Background(), mount); err == nil {
			t.Fatal("a library with a stale snapshot identity was set aside")
		}
		if _, err := os.Lstat(filepath.Join(dbDir(mount), asideName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the unowned library was renamed: %v", err)
		}
		if got, err := os.ReadFile(filepath.Join(dbDir(mount), "m.db")); err != nil || !bytes.Equal(got, broken) {
			t.Fatalf("the unowned library changed: %v", err)
		}
	})
	t.Run("unreadable_identity", func(t *testing.T) {
		mount := stick(t)
		mountNow(t, mount, MountOptions{})
		broken := damage(t, mount)
		if _, err := ConvertDrive(context.Background(), mount, MountOptions{Unseen: true}); err != nil {
			t.Fatalf("the unreadable library was not rebuilt: %v", err)
		}
		kept, err := os.ReadFile(filepath.Join(dbDir(mount), asideName))
		if err != nil || !bytes.Equal(kept, broken) {
			t.Fatalf("the unreadable library was not kept: %v", err)
		}
		if got := query(t, mount, `SELECT count(*) FROM Track`); len(got) != 1 || got[0][0] != "5" {
			t.Fatalf("rebuilt library has wrong tracks: %v", got)
		}
	})
}

func TestPendingEditsAreSetAsideWithDamagedLibrary(t *testing.T) {
	mount := stick(t)
	mountNow(t, mount, MountOptions{})
	db := openStickDB(t, mount)
	if _, err := db.Exec(`UPDATE Track SET path='../formerly.wav' WHERE id=1`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	if err := enginedb.QueuePending(context.Background(), mount, func(p *enginedb.Pending) {
		p.TrackMetadata = append(p.TrackMetadata, enginedb.PendingTrackMetadata{TrackID: 1, Comment: "for formerly"})
	}); err != nil {
		t.Fatal(err)
	}
	damage(t, mount)
	for range 2 {
		if _, err := ConvertDrive(context.Background(), mount, MountOptions{Unseen: true}); err != nil {
			t.Fatal(err)
		}
	}
	if got := query(t, mount, `SELECT comment FROM Track WHERE id=1`); len(got) != 1 || len(got[0]) != 1 || got[0][0] == "for formerly" {
		t.Fatalf("the queued edit landed on the rebuilt track: %v", got)
	}
	live := filepath.Join(dbDir(mount), enginedb.PendingFile)
	if _, err := os.Lstat(live); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the queued edit remained live: %v", err)
	}
	kept := filepath.Join(dbDir(mount), enginedb.PendingFile+".damaged")
	b, err := os.ReadFile(kept)
	if err != nil || !bytes.Contains(b, []byte("for formerly")) {
		t.Fatalf("the queued edit was not kept beside the damaged library: %v", err)
	}
}

// A library that cannot be read any more (Engine writes before its journal is on the drive) ended every later insertion of a
// rekordbox stick in "database disk image is malformed", although the export beside it was whole. It is kept, and made anew.
func TestALibrarySQLiteCannotReadIsSetAsideAndMadeAnew(t *testing.T) {
	mount := stick(t)
	mountNow(t, mount, MountOptions{})
	want := query(t, mount, "SELECT path FROM Track ORDER BY path")
	export := filesUnder(t, filepath.Join(mount, "PIONEER"))
	broken := damage(t, mount)
	kept := filepath.Join(dbDir(mount), asideName)

	// Where Engine may have the library open, nothing is moved.
	if _, err := ConvertDrive(context.Background(), mount, MountOptions{}); !Damaged(err) {
		t.Fatalf("a drive that may be in use: %v", err)
	}
	if _, err := os.Lstat(kept); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("set aside although the drive may be in use: %v", err)
	}
	if _, err := ConvertDrive(context.Background(), mount, MountOptions{Unseen: true}); err != nil {
		t.Fatalf("the next insertion: %v", err)
	}
	if got := query(t, mount, "SELECT path FROM Track ORDER BY path"); len(got) != len(want) {
		t.Errorf("songs after it: %v, want %v", got, want)
	}
	if b, err := os.ReadFile(kept); err != nil || !bytes.Equal(b, broken) {
		t.Errorf("the damaged library is not kept as it was: %v", err)
	}
	if got := filesUnder(t, filepath.Join(mount, "PIONEER")); !maps.Equal(got, export) {
		t.Errorf("the export changed: %v", got)
	}
	// Damaged again: made anew again, and what was kept is not written over. Five are kept, then the drive stays as it is.
	all := [][]byte{broken}
	names := []string{asideName, asideName + "-2", asideName + "-3", asideName + "-4", asideName + "-5"}
	for n := 1; n < len(names); n++ {
		all = append(all, damage(t, mount))
		if _, err := ConvertDrive(context.Background(), mount, MountOptions{Unseen: true}); err != nil {
			t.Fatalf("damaged %d times: %v", n+1, err)
		}
		if got := query(t, mount, "SELECT path FROM Track ORDER BY path"); len(got) != len(want) {
			t.Errorf("songs after %d times: %v", n+1, got)
		}
	}
	sixth := damage(t, mount)
	if _, err := ConvertDrive(context.Background(), mount, MountOptions{Unseen: true}); !Damaged(err) {
		t.Fatalf("with five kept already: %v", err)
	}
	for n, name := range names {
		if b, err := os.ReadFile(filepath.Join(dbDir(mount), name)); err != nil || !bytes.Equal(b, all[n]) {
			t.Errorf("%s is not as it was put aside: %v", name, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dbDir(mount), "m.db")); err != nil || !bytes.Equal(b, sixth) {
		t.Errorf("the sixth damaged library was touched: %v", err)
	}
}

// filesUnder is the content of every file below root.
func filesUnder(t *testing.T, root string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		got[p] = string(b)
		return err
	})
	if err != nil || len(got) == 0 {
		t.Fatalf("%s: %d files, %v", root, len(got), err)
	}
	return got
}

// The power goes after the library was renamed and before the new one is there, or between the journal's rename and the library's.
func TestAStickCutWhileItsLibraryWasSetAsideHealsAtTheNextInsertion(t *testing.T) {
	for name, moved := range map[string]string{"the library is renamed": "m.db", "only the journal is renamed": "m.db-journal"} {
		t.Run(name, func(t *testing.T) {
			mount := stick(t)
			mountNow(t, mount, MountOptions{})
			want := len(query(t, mount, "SELECT path FROM Track"))
			damage(t, mount)
			db := filepath.Join(dbDir(mount), "m.db")
			if moved == "m.db" {
				if err := os.Rename(db, filepath.Join(dbDir(mount), asideName)); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(filepath.Join(dbDir(mount), asideName+"-journal"), []byte("kept"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := ConvertDrive(context.Background(), mount, MountOptions{Unseen: true}); err != nil {
				t.Fatalf("the next insertion: %v", err)
			}
			if got := len(query(t, mount, "SELECT path FROM Track")); got != want {
				t.Errorf("%d songs, want %d", got, want)
			}
			if _, err := os.Lstat(filepath.Join(dbDir(mount), asideName)); err != nil {
				t.Errorf("the damaged library is gone: %v", err)
			}
			if moved != "m.db" {
				if b, err := os.ReadFile(filepath.Join(dbDir(mount), asideName+"-journal")); err != nil || string(b) != "kept" {
					t.Errorf("the journal that was kept is gone: %q %v", b, err)
				}
			}
		})
	}
}

// A drive without room for a new library, and one whose export is gone, keep what they have.
func TestWithoutRoomOrExportTheDamagedLibraryStays(t *testing.T) {
	mount := stick(t)
	mountNow(t, mount, MountOptions{})
	broken := damage(t, mount)
	free := stickFree
	defer func() { stickFree = free }()
	stickFree = func(string) (int64, bool) { return 1 << 20, true }
	if err := setAsideDamaged(context.Background(), mount); err == nil {
		t.Fatal("set aside without room for a new one")
	}
	stickFree = free
	if err := os.Rename(filepath.Join(mount, "PIONEER"), filepath.Join(mount, "PIONEER.away")); err != nil {
		t.Fatal(err)
	}
	if err := setAsideDamaged(context.Background(), mount); err == nil {
		t.Fatal("set aside with no export to make it anew from")
	}
	if b, err := os.ReadFile(filepath.Join(dbDir(mount), "m.db")); err != nil || !bytes.Equal(b, broken) {
		t.Errorf("the library was touched: %v", err)
	}
}

// Only SQLite's word that the file is no whole database: not a busy one, and not a library the bridge did not make.
func TestOnlyALibraryThatCannotBeReadAndOursIsSetAside(t *testing.T) {
	mount := stick(t)
	mountNow(t, mount, MountOptions{})
	db, err := sql.Open("sqlite", filepath.Join(dbDir(mount), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	_, busy := db.Query("SELECT 1 FROM nothing")
	if Damaged(busy) || Damaged(context.DeadlineExceeded) || Damaged(os.ErrPermission) || Damaged(enginedb.ErrLibraryInUse) {
		t.Fatal("something else is taken for damage")
	}
	if err := setAsideDamaged(context.Background(), mount); err == nil {
		t.Fatal("a library that is in order was set aside")
	}
	_, _ = db.Exec("ROLLBACK")
	db.Close()
	damage(t, mount)
	if err := os.Remove(filepath.Join(dbDir(mount), ".rb-bridge-snapshot")); err != nil {
		t.Fatal(err)
	}
	if err := setAsideDamaged(context.Background(), mount); err == nil {
		t.Fatal("a library the bridge did not make was set aside")
	}
}
