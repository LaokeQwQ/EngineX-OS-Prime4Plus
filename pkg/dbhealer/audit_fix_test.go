package dbhealer

import (
	"context"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

func TestReconcileArtworkExemptsOnDemandDirectArtworkHash(t *testing.T) {
	dbPath, root, db := testlibrary.Create(t)
	dbDir := filepath.Dir(dbPath)
	artPath := "/PIONEER/Artwork/00001/a1.jpg"
	directHash := rbstate.DirectArtworkHash(artPath)

	if _, err := db.Exec(`INSERT INTO AlbumArt(id,hash,albumArt) VALUES(2,?,NULL)`, directHash); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,albumArtId,isAnalyzed) VALUES(1,'../Music/t.mp3','t.mp3',2,0)`); err != nil {
		t.Fatal(err)
	}

	snap := &rbstate.Snapshot{
		Header: rbstate.Header{
			LibraryUUID: "test-library-uuid",
			Mode:        rbstate.ModeOnDemand,
			Commit:      1,
			Stamp:       "stamp-1",
		},
		Tracks: map[string]*rbstate.Track{
			"music/t.mp3": {
				Key:         "music/t.mp3",
				EngineID:    1,
				Rel:         "Music/t.mp3",
				ArtworkPath: artPath,
			},
		},
	}
	if err := snap.Save(dbDir); err != nil {
		t.Fatal(err)
	}
	if err := rbstate.SaveBrowseIndex(dbDir, snap); err != nil {
		t.Fatal(err)
	}

	extractCalled := 0
	var rep Report
	err := reconcileArtwork(context.Background(), db, root, nil, func(context.Context, string) ([]byte, error) {
		extractCalled++
		return []byte{0xff, 0xd8, 0xff, 0xd9}, nil
	}, nil, &rep)
	if err != nil {
		t.Fatalf("reconcileArtwork: %v", err)
	}
	if extractCalled != 0 {
		t.Fatalf("reconcileArtwork extracted embedded cover %d times on OnDemand stick", extractCalled)
	}
	if rep.ArtworkReconciled != 0 {
		t.Fatalf("ArtworkReconciled = %d, want 0", rep.ArtworkReconciled)
	}
	artFile := filepath.Join(root, "Engine Library", "Artwork", artworkFileName(directHash))
	if _, err := os.Stat(artFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no duplicate Artwork/%s on OnDemand stick, err=%v", artworkFileName(directHash), err)
	}
}

func TestPruneHistoryNoStat1RespectsLocksAndFreeSpaceGuard(t *testing.T) {
	mount, hm := stockHistoryMount(t)
	hdb, err := sql.Open("sqlite", hm)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, hdb, "INSERT INTO AlbumArt(id,hash,albumArt) VALUES(1,NULL,NULL)")
	mustExec(t, hdb, "INSERT INTO Track(id,path,filename,title,albumArtId,isAnalyzed) VALUES(1,'../Music/1.mp3','1.mp3','One',1,0),(2,'../Music/2.mp3','2.mp3','Two',1,0)")
	mustExec(t, hdb, "INSERT INTO Historylist(id,title,startTime,timezone,isDeleted) VALUES(1,'New',200,'UTC',0),(2,'Old',100,'UTC',0)")
	mustExec(t, hdb, "INSERT INTO HistorylistEntity(listId,trackId,startTime) VALUES(1,1,200),(2,2,100)")
	if err := hdb.Close(); err != nil {
		t.Fatal(err)
	}

	// 1. Volume lock blocks PruneHistoryDB.
	unlock, err := rbstate.LockVolume(mount, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctxShort, cancelShort := context.WithTimeout(context.Background(), 20*time.Millisecond)
	err = PruneHistoryDBContext(ctxShort, hm, 1)
	cancelShort()
	unlock()
	if err == nil {
		t.Fatal("PruneHistoryDBContext succeeded while volume lock was held")
	}

	// 2. libraryInUse blocks PruneHistoryDB.
	origInUse := mountLibraryInUse
	mountLibraryInUse = func(string) bool { return true }
	err = PruneHistoryDB(hm, 1)
	mountLibraryInUse = origInUse
	if !errors.Is(err, errLibraryInUse) {
		t.Fatalf("PruneHistoryDB while library in use = %v, want errLibraryInUse", err)
	}

	// 3. Insufficient free space skips VACUUM while still committing prune, and
	//    sqlite_stat1 is NEVER created.
	origAvail := historyFSAvailableBytes
	historyFSAvailableBytes = func(string) (uint64, error) { return 1024, nil }
	vacuumRan := false
	origBeforeVac := historyBeforeVacuum
	historyBeforeVacuum = func(string) { vacuumRan = true }
	err = PruneHistoryDB(hm, 1)
	historyBeforeVacuum = origBeforeVac
	historyFSAvailableBytes = origAvail
	if err != nil {
		t.Fatalf("PruneHistoryDB with low free space: %v", err)
	}
	if vacuumRan {
		t.Fatal("VACUUM ran despite insufficient free space")
	}

	check, err := Open(hm, true)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var stat1 int
	if err := check.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='sqlite_stat1'`).Scan(&stat1); err != nil {
		t.Fatal(err)
	}
	if stat1 != 0 {
		t.Fatal("PruneHistoryDB created sqlite_stat1 on hm.db")
	}
	var sessions int
	if err := check.QueryRow(`SELECT count(*) FROM Historylist`).Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("Historylist count = %d (err=%v), want 1", sessions, err)
	}
}

func TestHealPerformanceSkipsNullBlobsForUnanalyzedTracks(t *testing.T) {
	db, _ := newLibrary(t)
	mustExec(t, db, "INSERT INTO Track(id,path,isAnalyzed) VALUES(1,'Music/unanalyzed.mp3',0)")
	r, err := Heal(db)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if r.ReanalysisPending != 0 || r.Waveforms != 0 {
		t.Fatalf("unanalyzed track flagged for reanalysis: %+v", r)
	}
}

func TestCleanPathSweepStampAndLazyBridgeManaged(t *testing.T) {
	dbPath, root, db := testlibrary.Create(t)
	music := filepath.Join(root, "Music")
	if err := os.MkdirAll(music, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(music, "ok.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAnalyzed) VALUES(1,'../Music/ok.mp3','ok.mp3',5,0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Put a deliberately unreadable/corrupt .rb-bridge-snapshot next to m.db.
	// Because every track path exists on disk, lazy bridgeManaged loading must
	// never touch the snapshot, and the clean sweep must still write the stamp.
	if err := os.WriteFile(filepath.Join(filepath.Dir(dbPath), rbstate.SnapshotName), []byte("corrupt-gob"), 0o644); err != nil {
		t.Fatal(err)
	}

	r1, err := HealMountDataOnly(root, 0)
	if err != nil || !r1.Healthy || r1.BaseHealDeferred {
		t.Fatalf("mount 1: %+v err=%v", r1, err)
	}
	if _, err := os.Stat(cleanPathStampPath(root)); err != nil {
		t.Fatalf("expected %s after clean mount sweep: %v", pathCleanStampFile, err)
	}
	if !matchesCleanPathStamp(context.Background(), root, "test-library-uuid") {
		t.Fatal("matchesCleanPathStamp = false immediately after clean sweep")
	}

	// Mutating m.db bumps SQLite's changeCounter, invalidating the clean stamp.
	wdb, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wdb.Exec(`UPDATE Track SET title='Changed' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := wdb.Close(); err != nil {
		t.Fatal(err)
	}
	if matchesCleanPathStamp(context.Background(), root, "test-library-uuid") {
		t.Fatal("matchesCleanPathStamp stayed true after m.db changeCounter moved")
	}
}

func TestThumbnailFastPaths(t *testing.T) {
	ctx := context.Background()

	// 1. *image.YCbCr (JPEG decode format)
	ycbcr := image.NewYCbCr(image.Rect(0, 0, 1024, 1024), image.YCbCrSubsampleRatio420)
	for i := range ycbcr.Y {
		ycbcr.Y[i] = 128
	}
	for i := range ycbcr.Cb {
		ycbcr.Cb[i] = 128
		ycbcr.Cr[i] = 128
	}
	outY, err := thumbnail(ctx, ycbcr)
	if err != nil || outY.Bounds().Dx() != artworkTargetMaxDim || outY.Bounds().Dy() != artworkTargetMaxDim {
		t.Fatalf("YCbCr thumbnail = (%v, %v)", outY.Bounds(), err)
	}

	// 2. *image.NRGBA transparent pixel composites over white.
	nrgba := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	for y := 0; y < 1024; y++ {
		for x := 0; x < 1024; x++ {
			nrgba.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
		}
	}
	outN, err := thumbnail(ctx, nrgba)
	if err != nil {
		t.Fatalf("NRGBA thumbnail: %v", err)
	}
	c := outN.At(10, 10).(color.RGBA)
	if c.R != 255 || c.G != 255 || c.B != 255 || c.A != 255 {
		t.Fatalf("transparent NRGBA composited = %+v, want opaque white", c)
	}

	// 3. *image.RGBA solid red stays red.
	rgba := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	for y := 0; y < 1024; y++ {
		for x := 0; x < 1024; x++ {
			rgba.SetRGBA(x, y, color.RGBA{R: 200, G: 20, B: 10, A: 255})
		}
	}
	outR, err := thumbnail(ctx, rgba)
	if err != nil {
		t.Fatalf("RGBA thumbnail: %v", err)
	}
	cr := outR.At(10, 10).(color.RGBA)
	if cr.R != 200 || cr.G != 20 || cr.B != 10 || cr.A != 255 {
		t.Fatalf("RGBA thumbnail pixel = %+v, want {200 20 10 255}", cr)
	}
}
