package dbhealer

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"golang.org/x/text/unicode/norm"
)

func TestHealMountDataOnlyRestoresIsAvailableForCJKAndNFD(t *testing.T) {
	_, root, db := testlibrary.Create(t)
	write := func(rel string) {
		p := filepath.Join(root, "Engine Library", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 32), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		id       int
		dbPath   string
		diskPath string
	}{
		{1, "../日本語/" + norm.NFD.String("がく.mp3"), "../日本語/がく.mp3"},
		{2, "../한국어/" + norm.NFD.String("한글.mp3"), "../한국어/한글.mp3"},
		{3, "../Latin/" + norm.NFD.String("Café.mp3"), "../Latin/Café.mp3"},
		{4, "../中文/Re:Zero #1?.flac", "../中文/RE:ZERO #1?.flac"},
		{5, "../" + norm.NFD.String("가나다") + "/track.mp3", "../가나다/track.mp3"},
	}
	for _, tc := range cases {
		write(tc.diskPath)
		if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable,isAnalyzed) VALUES(?,?,?,?,0,0)`,
			tc.id, tc.dbPath, filepath.Base(tc.dbPath), 32); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE Track SET lastEditTime=1700000000 WHERE id=?`, tc.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	rep, err := HealMountDataOnly(root, 0)
	if err != nil {
		t.Fatalf("HealMountDataOnly: %v", err)
	}
	if rep.PathsNormalized != len(cases) {
		t.Fatalf("PathsNormalized=%d, want %d (%+v)", rep.PathsNormalized, len(cases), rep)
	}

	check, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	for _, tc := range cases {
		var gotPath, gotName string
		var avail int
		var editTime int64
		if err := check.QueryRow(`SELECT path, filename, COALESCE(isAvailable, 0), COALESCE(lastEditTime, 0) FROM Track WHERE id=?`, tc.id).
			Scan(&gotPath, &gotName, &avail, &editTime); err != nil {
			t.Fatal(err)
		}
		if gotPath != tc.diskPath || gotName != filepath.Base(tc.diskPath) {
			t.Errorf("track %d path=%q name=%q, want %q / %q", tc.id, gotPath, gotName, tc.diskPath, filepath.Base(tc.diskPath))
		}
		if avail != 1 {
			t.Errorf("track %d isAvailable=%d, want 1", tc.id, avail)
		}
		if editTime != 1700000000 {
			t.Errorf("track %d lastEditTime=%d, want preserved 1700000000", tc.id, editTime)
		}
	}
}

func TestRepairedAvailabilityRequiresVerifiedLocalFile(t *testing.T) {
	_, _, db := testlibrary.Create(t)
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if !hasTrackAvailability(t.Context(), tx) {
		t.Fatal("test schema incomplete")
	}
	for i, tc := range []struct {
		source, uri string
		size        int64
		want        int
	}{
		{"", "", 32, 1}, {"", "", -1, 0}, {"", "", 33, 0}, {"", "", 0, 0}, {"cloud", "", 32, 0}, {"", "demo://artist/track", 32, 0},
	} {
		name := string(rune('a'+i)) + ".mp3"
		oldPath, newPath := "../old/"+name, "../new/"+name
		if _, err := tx.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable,isAnalyzed,streamingSource,uri) VALUES(?,?,?,32,0,0,?,?)`, i+1, oldPath, name, tc.source, tc.uri); err != nil {
			t.Fatal(err)
		}
		if err := updateRepairedTrack(tx, true, int64(i+1), oldPath, newPath, nil, tc.size); err != nil {
			t.Fatal(err)
		}
		var got int
		var path string
		if err := tx.QueryRow("SELECT isAvailable,path FROM Track WHERE id=?", i+1).Scan(&got, &path); err != nil || got != tc.want || path != newPath {
			t.Errorf("case %d: got available=%d path=%q err=%v", i, got, path, err)
		}
	}
	root := t.TempDir()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if nfcRepairSize(root, filepath.Join(root, "alias", "file")) > 0 {
		t.Fatal("followed symlink directory")
	}
}
