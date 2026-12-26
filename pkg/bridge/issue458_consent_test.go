package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

func TestIssue458BackupAndOpenLibrary(t *testing.T) {
	file, m, db := testlibrary.Create(t)
	t.Setenv(rbstate.StageEnv, filepath.Join(t.TempDir(), "stage"))
	if _, err := db.Exec("INSERT INTO Track(path) VALUES('../original.wav')"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	testfixture.Export(t, m)
	allowMerge458(t, m)
	dir := dbDir(m)
	first, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	prior := filepath.Join(dir, "EngineX-backup-existing")
	if err = os.Mkdir(prior, 0700); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(prior, "m.db")
	if err = os.WriteFile(previous, []byte("prior"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Run("live", func(t *testing.T) {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		cmd := exec.Command("sleep", "30")
		cmd.ExtraFiles = []*os.File{f}
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
		if _, err = ConvertAtMount(context.Background(), m, MountOptions{}); !errors.Is(err, enginedb.ErrLibraryInUse) {
			t.Fatalf("live: %v", err)
		}
	})
	blocked := filepath.Join(dir, "missing", "parent")
	if err := backupBeforeMerge(context.Background(), blocked, file); err == nil {
		t.Fatal("accepted failed backup")
	}
	if b, err := os.ReadFile(file); err != nil || !bytes.Equal(first, b) {
		t.Fatal("changed while blocked")
	}
	mountNow(t, m, MountOptions{})
	if b, err := os.ReadFile(previous); err != nil || string(b) != "prior" {
		t.Fatal("overwrote backup")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "EngineX-backup-*", "m.db"))
	if len(files) != 2 {
		t.Fatal(files)
	}
}

func TestIssue458VolumeSpelling(t *testing.T) {
	_, m, db := testlibrary.Create(t)
	t.Setenv(rbstate.StageEnv, filepath.Join(t.TempDir(), "stage"))
	testfixture.LargeExport(t, m, 3)
	path := strings.ToUpper(testfixture.LargeTrackPath(2))
	if _, err := db.Exec("INSERT INTO Track(id,path,title) VALUES(31,?,'native')", path); err != nil {
		t.Fatal(err)
	}
	db.Close()
	allowMerge458(t, m)
	for i := 0; i < 2; i++ {
		mountNow(t, m, MountOptions{OnDemand: true})
		tr := snapshot(t, m).Tracks[rbstate.FoldPath(path)]
		if tr == nil || tr.EngineID != 31 || !tr.Native || fmt.Sprint(query(t, m, "SELECT count(*) FROM Track")) != "[[3]]" {
			t.Fatalf("volume path was duplicated or claimed: %+v", tr)
		}
	}
}

func TestIssue458MixedLibrary(t *testing.T) {
	path, m, db := testlibrary.Create(t)
	t.Setenv(rbstate.StageEnv, filepath.Join(t.TempDir(), "stage"))
	testfixture.LargeExport(t, m, 2155)
	issue381WriteOneLibrary(t, m, 5, nil, time.Now())
	for i := 1; i <= 5; i++ {
		testfixture.Write(t, m, issue381TrackRel(i), testfixture.WAV(false))
	}
	_, err := db.Exec(`
 UPDATE Information SET uuid='ab3fc609-f722-4891-9439-14137424be8e',currentPlayedIndiciator=1,lastRekordBoxLibraryImportReadCounter=0;
 WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<2007)
 INSERT INTO Track(id,path,filename,title) SELECT i,printf('../owned/%d.mp3',i),printf('%d.mp3',i),printf('Track %d',i) FROM n;
 WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<497)
 INSERT INTO Playlist(id,title,parentListId,nextListId,isPersisted,isExplicitlyExported) SELECT i,CASE i WHEN 1 THEN 'Large Set' WHEN 2 THEN 'Device Library' WHEN 3 THEN 'Merged Library' ELSE printf('Original %03d',i) END,0,CASE i WHEN 497 THEN 0 ELSE i+1 END,1,1 FROM n;
 WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<13761)
 INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId,membershipReference)
 SELECT i,1+(i-1)%497,1+(i-1)%2007,(SELECT uuid FROM Information),CASE WHEN i+497<=13761 THEN i+497 ELSE 0 END,0 FROM n;`)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 200; i++ {
		_, err = tx.Exec("UPDATE Track SET path=?,filename=? WHERE id=?", "../"+testfixture.LargeTrackPath(i), filepath.Base(testfixture.LargeTrackPath(i)), i)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.Close()
	state := func() [32]byte {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(b)
	}
	counts := func() [][]string {
		return query(t, m, "SELECT (SELECT count(*) FROM Track),(SELECT count(*) FROM Playlist),(SELECT count(*) FROM PlaylistEntity),(SELECT count(*) FROM PlaylistEntity WHERE listId<=497)")
	}
	members := func() [32]byte {
		return sha256.Sum256([]byte(fmt.Sprint(query(t, m, "SELECT e.id,e.trackId,e.databaseUuid,e.nextEntityId,t.path,p.id,p.title,p.parentListId FROM PlaylistEntity e JOIN Playlist p ON p.id=e.listId JOIN Track t ON t.id=e.trackId WHERE p.id<=497 ORDER BY e.id"))))
	}
	before, expected := state(), members()
	t.Log("before", counts())
	res, err := ConvertAtMount(context.Background(), m, MountOptions{OnDemand: true, StartBackground: func() error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("untouched=%t added=%d after=%v", before == state(), res.Added, counts())
	if members() != expected {
		t.Error("native data changed")
	}
	if before != state() {
		t.Error("import ran without consent")
	}
	allowMerge458(t, m)
	res = mountNow(t, m, MountOptions{OnDemand: true})
	if res.Added == 0 || members() != expected {
		t.Errorf("authorized import: added=%d, native intact=%t", res.Added, members() == expected)
	}
	files, err := filepath.Glob(filepath.Join(dbDir(m), "EngineX-backup-*", "m.db"))
	if err != nil || len(files) != 1 {
		t.Fatalf("backups %v: %v", files, err)
	}
	backup, err := os.ReadFile(files[0])
	if err != nil || sha256.Sum256(backup) != before {
		t.Fatalf("backup differs from original: %v", err)
	}
	merged := state()
	if again := mountNow(t, m, MountOptions{OnDemand: true}); !again.Bypassed || state() != merged {
		t.Errorf("repeat changed database: %+v", again)
	}
	p5Reexport(t, m, testfixture.LargePDB(200))
	if err := os.Mkdir(filepath.Join(m, "ENGINEX-RB-OFF"), 0755); err != nil {
		t.Fatal(err)
	}
	if r := mountNow(t, m, MountOptions{Full: true}); !r.Bypassed || state() != merged {
		t.Error("OFF did not prevent refresh")
	}
	if err := os.Remove(filepath.Join(m, "ENGINEX-RB-OFF")); err != nil {
		t.Fatal(err)
	}
	mountNow(t, m, MountOptions{OnDemand: true})
	if members() != expected {
		t.Error("native entries changed on refresh")
	}
	t.Log("after refresh", counts())
}

func allowMerge458(t *testing.T, mount string) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(mount, "ENGINEX-RB-MERGE"), 0755); err != nil {
		t.Fatal(err)
	}
}

func TestIssue458OffOnFirstInsert(t *testing.T) {
	m := stick(t)
	if err := os.Mkdir(filepath.Join(m, "ENGINEX-RB-OFF"), 0755); err != nil {
		t.Fatal(err)
	}
	r := mountNow(t, m, MountOptions{})
	if _, err := os.Stat(dbDir(m)); !os.IsNotExist(err) || !r.Bypassed {
		t.Fatal("off created a database directory")
	}
}

func TestIssue458SameNameDoesNotConveyOwnership(t *testing.T) {
	m := stick(t)
	mountNow(t, m, MountOptions{})
	db := p5DB(t, m)
	var id, parent int64
	var name string
	if err := db.QueryRow("SELECT id,parentListId,title FROM Playlist WHERE parentListId>0 AND EXISTS(SELECT 1 FROM PlaylistEntity WHERE listId=Playlist.id) LIMIT 1").Scan(&id, &parent, &name); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM Playlist WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	replacement := p5NativeList(t, db, name, parent, []int64{3, 1}, true)
	if _, err := db.Exec("UPDATE PlaylistEntity SET membershipReference=98,nextEntityId=(SELECT id FROM PlaylistEntity WHERE listId=? AND trackId=1) WHERE listId=? AND trackId=3", replacement, replacement); err != nil {
		t.Fatal(err)
	}
	db.Close()
	members := func() string {
		return fmt.Sprint(query(t, m, "SELECT id,trackId,databaseUuid,nextEntityId,membershipReference FROM PlaylistEntity WHERE listId=? ORDER BY id", replacement))
	}
	before := members()
	mountNow(t, m, MountOptions{Full: true})
	if before != members() {
		t.Fatalf("replacement list was adopted: %s -> %s", before, members())
	}
	for _, l := range snapshot(t, m).Lists {
		if l.EngineID == replacement {
			t.Fatal("native list in ownership snapshot")
		}
	}
}

func TestIssue458MixedPartialAndLegacy(t *testing.T) {
	file, m, db := testlibrary.Create(t)
	t.Setenv(rbstate.StageEnv, filepath.Join(t.TempDir(), "stage"))
	testfixture.Export(t, m)
	testfixture.Write(t, m, "PIONEER/rekordbox/exportLibrary.db", []byte("incomplete"))
	if _, err := db.Exec("INSERT INTO Track(id,path,title) VALUES(1,'../native.wav','Native'); INSERT INTO Playlist(id,title,parentListId) VALUES(1,'Native',0); INSERT INTO PlaylistEntity(listId,trackId,databaseUuid) VALUES(1,1,'test-library-uuid')"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	dir := dbDir(m)
	state, err := sql.Open("sqlite", filepath.Join(dir, oldStateName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.Exec("CREATE TABLE BridgeState(path TEXT,trackId INTEGER,fingerprint TEXT); CREATE TABLE BridgePlaylist(listId INTEGER); INSERT INTO BridgePlaylist VALUES(1); INSERT INTO BridgeState VALUES('../wrong.wav',1,'old')"); err != nil {
		t.Fatal(err)
	}
	state.Close()
	orig, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if r := mountNow(t, m, MountOptions{}); !r.Bypassed {
		t.Error("legacy marker authorized merge")
	}
	if r, err := FillInBackground(context.Background(), m, FillOptions{}); err == nil || r.Publish {
		t.Fatal("worker ignored consent")
	}
	if b, err := os.ReadFile(file); err != nil || !bytes.Equal(orig, b) {
		t.Fatal("default changed native library")
	}
	allowMerge458(t, m)
	mountNow(t, m, MountOptions{})
	if s := snapshot(t, m); s.Stamp != "" || !s.Pending.Verify {
		t.Fatalf("partial not marked: %+v", s.Pending)
	}
	if got := query(t, m, "SELECT trackId FROM PlaylistEntity WHERE listId=1"); fmt.Sprint(got) != "[[1]]" {
		t.Fatalf("lost native members %v", got)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "EngineX-backup-*", "m.db"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	b, err := os.ReadFile(files[0])
	if err != nil || !bytes.Equal(orig, b) {
		t.Fatal("missing original")
	}
	mountNow(t, m, MountOptions{})
	if files, _ = filepath.Glob(filepath.Join(dir, "EngineX-backup-*", "m.db")); len(files) != 1 {
		t.Fatal(files)
	}
}
