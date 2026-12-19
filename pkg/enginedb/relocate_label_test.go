package enginedb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestR2_RelocateBackupGlobMetacharMountLabelPrimeParity(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	root := filepath.Join(parent, "[2026] DJ SET")
	dbDir := filepath.Join(root, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dbDir, "m.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	defer db.Close()

	// Seed first backup and an old timestamped backup under a bracketed mount path.
	first := dbPath + ".bak.relocate"
	stale := first + ".1700000000"
	for _, p := range []string{first, stale} {
		if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := relocateBackup(ctx, db, dbPath); err != nil {
		t.Fatalf("relocateBackup under bracket mount: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale timestamped backup was not removed under bracket mount: %v", err)
	}
}
