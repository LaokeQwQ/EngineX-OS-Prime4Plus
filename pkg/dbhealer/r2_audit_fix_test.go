package dbhealer

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"golang.org/x/text/unicode/norm"
)

func TestR2_RecoverExistingIsAvailableZeroAndInvalidateCleanStamp(t *testing.T) {
	ctx := context.Background()
	dbPath, root, db := testlibrary.Create(t)

	musicDir := filepath.Join(root, "日本語")
	if err := os.MkdirAll(musicDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(musicDir, "がく.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Track 1: already-NFC file exists on disk, but Engine left isAvailable=0 (red track).
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable,isAnalyzed) VALUES(1,'../日本語/がく.mp3','がく.mp3',5,0,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE Track SET lastEditTime=1700000555 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	// Track 2: file genuinely missing on disk and isAvailable=0.
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable,isAnalyzed) VALUES(2,'../日本語/absent.mp3','absent.mp3',5,0,0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate an existing clean path stamp matching current m.db identity.
	sz, cc, ok := pathSweepDBIdentity(ctx, root)
	if !ok {
		t.Fatal("pathSweepDBIdentity failed")
	}
	writeCleanPathStamp(root, "test-library-uuid", sz, cc)
	if !matchesCleanPathStamp(ctx, root, "test-library-uuid") {
		t.Fatal("expected clean stamp to match before heal")
	}

	// Mount 1: must invalidate clean stamp, recover track 1 to isAvailable=1 without touching
	// filename/lastEditTime, and NOT rewrite a clean stamp while track 2 remains isAvailable=0.
	r1, err := HealMountDataOnly(root, 0)
	if err != nil || !r1.Healthy {
		t.Fatalf("HealMountDataOnly mount 1: %+v err=%v", r1, err)
	}
	if _, err := os.Stat(cleanPathStampPath(root)); !os.IsNotExist(err) {
		t.Fatalf("clean stamp should be invalidated while track 2 is unavailable: %v", err)
	}
	checkDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var avail1, avail2 int
	var edit1 int64
	if err := checkDB.QueryRow(`SELECT COALESCE(isAvailable,0), COALESCE(lastEditTime,0) FROM Track WHERE id=1`).Scan(&avail1, &edit1); err != nil {
		checkDB.Close()
		t.Fatal(err)
	}
	if err := checkDB.QueryRow(`SELECT COALESCE(isAvailable,0) FROM Track WHERE id=2`).Scan(&avail2); err != nil {
		checkDB.Close()
		t.Fatal(err)
	}
	checkDB.Close()
	if avail1 != 1 || edit1 != 1700000555 {
		t.Fatalf("track 1: isAvailable=%d lastEditTime=%d, want 1 and 1700000555", avail1, edit1)
	}
	if avail2 != 0 {
		t.Fatalf("missing track 2 unexpectedly flipped to isAvailable=%d", avail2)
	}

	// User copies absent.mp3 back onto the USB stick without touching m.db.
	// Mount 2 must recover track 2 to isAvailable=1!
	if err := os.WriteFile(filepath.Join(musicDir, "absent.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	r2, err := HealMountDataOnly(root, 0)
	if err != nil || !r2.Healthy {
		t.Fatalf("HealMountDataOnly mount 2: %+v err=%v", r2, err)
	}
	checkDB2, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer checkDB2.Close()
	if err := checkDB2.QueryRow(`SELECT COALESCE(isAvailable,0) FROM Track WHERE id=2`).Scan(&avail2); err != nil {
		t.Fatal(err)
	}
	if avail2 != 1 {
		t.Fatalf("restored track 2 stayed isAvailable=%d, want 1", avail2)
	}

	// Also verify applyDropboxUpdatesTx sets isAvailable=1.
	if _, err := checkDB2.Exec(`INSERT INTO Track(id,path,filename,streamingSource,isAvailable) VALUES(3,'../日本語/drop.mp3','drop.mp3','Dropbox',0)`); err != nil {
		t.Fatal(err)
	}
	tx, err := checkDB2.Begin()
	if err != nil {
		t.Fatal(err)
	}
	fixed, _, err := applyDropboxUpdatesTx(tx, []dropboxResolvedUpdate{{id: 3, oldPath: "../日本語/drop.mp3"}})
	if err != nil || fixed != 1 {
		tx.Rollback()
		t.Fatalf("applyDropboxUpdatesTx: fixed=%d err=%v", fixed, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var avail3 int
	if err := checkDB2.QueryRow(`SELECT COALESCE(isAvailable,0) FROM Track WHERE id=3`).Scan(&avail3); err != nil {
		t.Fatal(err)
	}
	if avail3 != 1 {
		t.Fatalf("applyDropboxUpdatesTx left isAvailable=%d, want 1", avail3)
	}
}

func TestR2_ReserveChecksWorkUnderBracketMountLabel(t *testing.T) {
	ctx := context.Background()
	for _, label := range []string{"[2026] DJ SET", "[unclosed-bracket"} {
		t.Run(label, func(t *testing.T) {
			parent := t.TempDir()
			mount := filepath.Join(parent, label)
			dbDir := filepath.Join(mount, "Engine Library", "Database2")
			if err := os.MkdirAll(dbDir, 0o755); err != nil {
				t.Fatal(err)
			}
			// Create a valid Engine m.db inside the bracket-labeled mount.
			srcPath, _, srcDB := testlibrary.Create(t)
			srcDB.Close()
			raw, err := os.ReadFile(srcPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dbDir, "m.db"), raw, 0o644); err != nil {
				t.Fatal(err)
			}
			if nonZero, err := anySiblingReserveNonZero(ctx, dbDir, nil); err != nil || nonZero {
				t.Fatalf("anySiblingReserveNonZero(%q) = (%v, %v), want (false, nil)", label, nonZero, err)
			}
			if _, _, err := normalizeDatabase2(ctx, ctx, dbDir, nil, true); err != nil {
				t.Fatalf("normalizeDatabase2(%q) failed: %v", label, err)
			}
			rep, err := HealMountDataOnly(mount, 0)
			if err != nil || !rep.Healthy {
				t.Fatalf("HealMountDataOnly(%q) = (%+v, %v)", label, rep, err)
			}
		})
	}
}

func TestR2_PathBatchSkipsErrNoRowsZeroRowsAffectedUniqueAndRollbackReport(t *testing.T) {
	ctx := context.Background()
	_, root, db := testlibrary.Create(t)
	defer db.Close()

	// Create NFC directory with a combining mark ("がく" differs between NFC and NFD).
	nfcDir := filepath.Join(root, "がく")
	if err := os.MkdirAll(nfcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nfcDir, "がく.mp3"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nfcDir, "別.mp3"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	nfdPath := "../がく/" + norm.NFD.String("がく.mp3")
	nfdName := norm.NFD.String("がく.mp3")
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable) VALUES(1,?,?,1,0)`, nfdPath, nfdName); err != nil {
		t.Fatal(err)
	}
	// Track 2 has NFC path already colliding with unique constraint for a duplicate test.
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable) VALUES(2,'../がく/別.mp3','別.mp3',1,1)`); err != nil {
		t.Fatal(err)
	}
	// Track 3 has NFD folder colliding with Track 2's NFC path (will trigger UNIQUE constraint).
	nfdPath2 := "../" + norm.NFD.String("がく") + "/別.mp3"
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable) VALUES(3,?,'別.mp3',1,0)`, nfdPath2); err != nil {
		t.Fatal(err)
	}

	// 1. commitTrackPathBatch must skip sql.ErrNoRows (row 999 absent), skip 0-row UPDATE (stale oldPath),
	// skip UNIQUE collision (row 3), and still commit valid row 1 with accurate PathsNormalized == 1.
	var rep Report
	batch := []pendingTrackPathUpdate{
		{row: trackPathRow{id: 999, path: "../がく/ghost.mp3", filename: "ghost.mp3"}, newPath: "../がく/ghost_nfc.mp3", newName: "ghost_nfc.mp3"},
		{row: trackPathRow{id: 1, path: "../がく/wrong_old_path.mp3", filename: "がく.mp3"}, newPath: "../がく/がく.mp3", newName: "がく.mp3"},
		{row: trackPathRow{id: 3, path: nfdPath2, filename: "別.mp3"}, newPath: "../がく/別.mp3", newName: "別.mp3"},
		{row: trackPathRow{id: 1, path: nfdPath, filename: nfdName}, newPath: "../がく/がく.mp3", newName: "がく.mp3"},
	}
	committed, _, err := commitTrackPathBatch(ctx, db, nil, batch, &rep)
	if err != nil {
		t.Fatalf("commitTrackPathBatch: %v", err)
	}
	if committed != 1 || rep.PathsNormalized != 1 {
		t.Fatalf("committed=%d PathsNormalized=%d, want 1/1", committed, rep.PathsNormalized)
	}

	// 2. normalizeTrackPathsBatch with stale NFD Track.filename even when path base is NFC updates filename!
	nfdDirNFCFile := "../" + norm.NFD.String("がく") + "/がく.mp3"
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable) VALUES(4,?,?,1,0)`, nfdDirNFCFile, nfdName); err != nil {
		t.Fatal(err)
	}
	// Reset row 1 out of the way so row 4 can normalize cleanly.
	if _, err := db.Exec(`DELETE FROM Track WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nfcDir, "ghost.mp3"), []byte("g"), 0o644); err != nil {
		t.Fatal(err)
	}
	var rep2 Report
	_, _, _, _, err = normalizeTrackPathsBatch(ctx, db, nil, root, []trackPathCandidate{
		{id: 998, path: "../" + norm.NFD.String("がく") + "/ghost.mp3", filename: "ghost_old.mp3", nfcPath: "../がく/ghost.mp3"},
		{id: 4, path: nfdDirNFCFile, filename: nfdName, nfcPath: "../がく/がく.mp3"},
	}, map[int64]bool{}, map[string]int64{}, map[string]map[string]bool{}, &rep2)
	if err != nil {
		t.Fatalf("normalizeTrackPathsBatch: %v", err)
	}
	var gotName string
	if err := db.QueryRow(`SELECT filename FROM Track WHERE id=4`).Scan(&gotName); err != nil {
		t.Fatal(err)
	}
	if gotName != "がく.mp3" || rep2.PathsNormalized != 1 {
		t.Fatalf("row 4 filename=%q PathsNormalized=%d, want NFC がく.mp3 and 1", gotName, rep2.PathsNormalized)
	}

	// 3. normalizeTrackPathsTx cancelled before commit must NOT increment caller's Report.PathsNormalized.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	var rbRep Report
	if _, err := normalizeTrackPathsTx(cancelCtx, tx, root, "test-library-uuid", &rbRep); err == nil {
		t.Fatal("expected canceled error from normalizeTrackPathsTx")
	}
	if rbRep.PathsNormalized != 0 {
		t.Fatalf("PathsNormalized mutated on canceled outerTx: %d", rbRep.PathsNormalized)
	}
}

func TestR2_ColonFilenameUnderEngineLibraryAccepted(t *testing.T) {
	if hasWindowsDrivePrefix("A:B Mix.wav") {
		t.Fatal("hasWindowsDrivePrefix falsely rejected colon filename 'A:B Mix.wav'")
	}
	if rel, ok := cleanLiteralMountRel("A:B Mix.wav"); !ok || rel != "Engine Library/A:B Mix.wav" {
		t.Fatalf("cleanLiteralMountRel('A:B Mix.wav') = (%q, %v), want ('Engine Library/A:B Mix.wav', true)", rel, ok)
	}
	if !hasWindowsDrivePrefix("C:/Music/a.mp3") || !hasWindowsDrivePrefix("C:") {
		t.Fatal("hasWindowsDrivePrefix failed to reject real Windows drive prefix")
	}
}

func TestR2_ParseBeatsToleratesEngine530TrailingNaNSentinel(t *testing.T) {
	var raw bytes.Buffer
	putBE := func(v any) { _ = binary.Write(&raw, binary.BigEndian, v) }
	putLE := func(v any) { _ = binary.Write(&raw, binary.LittleEndian, v) }
	putBE(float64(44100))
	putBE(float64(441000))
	raw.WriteByte(1)
	for g := 0; g < 2; g++ {
		putBE(uint64(3))
		// Marker 0: beat 0, numBeats = 4
		putLE(float64(0))
		putLE(int64(0))
		putLE(uint32(4))
		putLE(uint32(0))
		// Marker 1: beat 4, numBeats = 0 (terminator)
		putLE(float64(88200))
		putLE(int64(4))
		putLE(uint32(0))
		putLE(uint32(0))
		// Marker 2: Engine 5.3.0 trailing NaN sentinel after numBeats==0
		putLE(math.NaN())
		putLE(int64(5))
		putLE(uint32(0))
		putLE(uint32(0))
	}
	raw.WriteByte(0)
	beatBlob := EncodeQCompress(raw.Bytes())

	grid, err := parseBeats(beatBlob)
	if err != nil {
		t.Fatalf("parseBeats rejected Engine 5.3.0 trailing NaN sentinel: %v", err)
	}
	if len(grid.markers) != 2 {
		t.Fatalf("expected 2 valid markers before sentinel, got %d", len(grid.markers))
	}

	// Verify healPerformance does NOT queue a valid Engine 5.3.0 trailing-NaN beatgrid for reanalysis.
	_, _, db := testlibrary.Create(t)
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,isAnalyzed,isAvailable) VALUES(1,'../Music/ok.mp3','ok.mp3',1,1)`); err != nil {
		t.Fatal(err)
	}
	ovBlob := placeholder(441000)
	tdRaw := make([]byte, 44)
	binary.BigEndian.PutUint64(tdRaw[0:8], math.Float64bits(44100))
	binary.BigEndian.PutUint64(tdRaw[8:16], 441000)
	tdBlob := EncodeQCompress(tdRaw)
	if _, err := db.Exec(`UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=? WHERE trackId=1`, tdBlob, ovBlob, beatBlob); err != nil {
		t.Fatal(err)
	}
	var rep Report
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := healPerformance(context.Background(), tx, &rep); err != nil {
		tx.Rollback()
		t.Fatalf("healPerformance: %v", err)
	}
	var queued int
	if err := tx.QueryRow(`SELECT count(*) FROM GuardianReanalysis`).Scan(&queued); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	tx.Rollback()
	if queued != 0 {
		t.Fatalf("Engine 5.3.0 trailing NaN sentinel beatgrid was queued in GuardianReanalysis (%d rows)", queued)
	}
}
