package bridge_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"golang.org/x/text/unicode/norm"
)

func TestIssue417ProbeFastPublishUsesOnDiskSpelling(t *testing.T) {
	root := t.TempDir()
	names := [5]string{
		"plain.wav",
		"真夜中のドア:Stay With Me.wav",
		"ボクが傍にいるから.wav",
		"four.wav",
		"five.wav",
	}
	exportNames := [5]string{}
	diskNames := [5]string{}
	for i, name := range names {
		exportNames[i] = norm.NFD.String(name)
		diskNames[i] = norm.NFC.String(name)
	}
	testfixture.Write(t, root, "PIONEER/rekordbox/export.pdb", testfixture.PDBNamed(exportNames, "citypop"))
	base := "PIONEER/USBANLZ/P001/ANLZ0000"
	testfixture.Write(t, root, base+".DAT", testfixture.DAT())
	testfixture.Write(t, root, base+".EXT", testfixture.EXT())
	testfixture.Write(t, root, base+".2EX", testfixture.EX2())
	for _, name := range diskNames {
		testfixture.Write(t, root, "Music/"+name, testfixture.WAV(false))
	}
	testfixture.Write(t, root, "Music/"+norm.NFC.String(testfixture.UnicodeName), testfixture.WAV(true))

	if _, err := bridge.ConvertAtMount(context.Background(), root, bridge.MountOptions{
		Deadline:        time.Now().Add(30 * time.Second),
		OnDemand:        true,
		StartBackground: func() error { return nil },
	}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(root, "Engine Library/Database2/m.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT path FROM Track ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		if !fileExists(filepath.Join(root, "Engine Library", filepath.FromSlash(p))) {
			t.Errorf("fast-published path %q is not an on-disk file", p)
		}
		t.Logf("fast row path=%q exists=true", p)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var playlistID int64
	if err := db.QueryRow("SELECT id FROM Playlist WHERE title=?", "citypop").Scan(&playlistID); err != nil {
		t.Fatal(err)
	}
	orderRows, err := db.Query("SELECT trackId FROM PlaylistEntity WHERE listId=? ORDER BY id", playlistID)
	if err != nil {
		t.Fatal(err)
	}
	var order []int64
	for orderRows.Next() {
		var id int64
		if err := orderRows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		order = append(order, id)
	}
	if err := orderRows.Close(); err != nil {
		t.Fatal(err)
	}
	wantOrder := []int64{1, 2}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Fatalf("fast-published playlist order=%v, want rekordbox order %v", order, wantOrder)
	}
	t.Logf("fast playlist order=%v", order)
	rows.Close()
	db.Close()
	if _, err := bridge.FillInBackground(context.Background(), root, bridge.FillOptions{OnDemand: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.ConvertAtMount(context.Background(), root, bridge.MountOptions{Publish: true, OnDemand: true}); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", "file:"+filepath.Join(root, "Engine Library/Database2/m.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err = db.Query("SELECT path FROM Track ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		if !fileExists(filepath.Join(root, "Engine Library", filepath.FromSlash(p))) {
			t.Errorf("post-background path %q is not an on-disk file", p)
		}
		t.Logf("post-background row path=%q exists=true", p)
	}
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
