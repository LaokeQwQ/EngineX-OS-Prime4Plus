package enginedb

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestMirrorLibraryNeverCallsPaceInsideSQLiteTransaction(t *testing.T) {
	ctx := context.Background()
	live, _, db := testlibrary.Create(t)
	for i := 1; i <= 16; i++ {
		if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAnalyzed) VALUES(?,?,?,100,1)`,
			i, fmt.Sprintf("../Music/t%d.mp3", i), fmt.Sprintf("t%d.mp3", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	writer, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: live, RawQuery: "_pragma=busy_timeout(0)"}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	writer.SetMaxOpenConns(1)

	next := filepath.Join(t.TempDir(), "next.db")
	var m Mirror
	paceCalls := 0
	pace := func(time.Duration) error {
		paceCalls++
		// If MirrorLibrary called pace while holding an open transaction (and thus
		// a SQLite SHARED lock on attached `live`), this immediate write with
		// busy_timeout=0 would fail with SQLITE_BUSY.
		tx, err := writer.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE Information SET currentPlayedIndiciator = COALESCE(currentPlayedIndiciator,0) + 1`); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	}

	if _, err := MirrorLibrary(ctx, live, next, &m, pace); err != nil {
		t.Fatalf("fresh MirrorLibrary blocked concurrent writer during pace: %v", err)
	}
	if paceCalls == 0 {
		t.Fatal("expected pace to be called")
	}

	// Also exercise incremental update path (DELETE + INSERT inside mr.plain).
	if _, err := writer.Exec(`UPDATE Track SET title='Updated' WHERE id <= 8`); err != nil {
		t.Fatal(err)
	}
	prevCalls := paceCalls
	if _, err := MirrorLibrary(ctx, live, next, &m, pace); err != nil {
		t.Fatalf("incremental MirrorLibrary blocked concurrent writer during pace: %v", err)
	}
	if paceCalls == prevCalls {
		t.Fatal("expected incremental pace calls")
	}
}

func TestEncodePerformanceZeroLengthLoopAndDecoderTrimTolerance(t *testing.T) {
	tr := rekordbox.Track{SampleRate: 44100, Duration: 10, SampleCount: 441000}
	p, err := EncodePerformance(tr, &rekordbox.Analysis{
		Cues: []rekordbox.Cue{
			{HotCue: 1, TimeMS: 1000, Name: "ValidCue"},
			{HotCue: 2, Loop: true, Active: true, TimeMS: 2000, EndMS: 2000, Name: "ZeroLoop"},
			{HotCue: 3, Loop: true, Active: true, TimeMS: 3000, EndMS: 5000, Name: "GoodLoop"},
		},
	})
	if err != nil {
		t.Fatalf("EncodePerformance: %v", err)
	}
	if p.ActiveLoops&(1<<1) != 0 {
		t.Fatalf("zero-length loop slot 2 should not set ActiveLoops bit: %#x", p.ActiveLoops)
	}
	if p.ActiveLoops&(1<<2) == 0 {
		t.Fatalf("valid loop slot 3 should set ActiveLoops bit: %#x", p.ActiveLoops)
	}
	deck, err := ParseDeckCuesAndLoops(p.TrackData, p.QuickCues, p.Loops, int64(p.ActiveLoops))
	if err != nil {
		t.Fatalf("ParseDeckCuesAndLoops rejected encoded zero-length loop: %v", err)
	}
	if deck.Loops[1] != nil {
		t.Fatalf("expected skipped zero-length loop in slot 1, got %+v", deck.Loops[1])
	}
	if deck.Loops[2] == nil || !deck.Loops[2].Active {
		t.Fatalf("expected valid active loop in slot 2, got %+v", deck.Loops[2])
	}

	// Cue slightly past trimmed SampleCount (within displayDecoderTrim) must parse.
	trShort := rekordbox.Track{SampleRate: 44100, Duration: 10, SampleCount: 441000}
	pTrim, err := EncodePerformance(trShort, &rekordbox.Analysis{
		Cues: []rekordbox.Cue{
			{HotCue: 1, TimeMS: 10050, Name: "EndCue"}, // 443205 samples = SampleCount + 2205 <= displayDecoderTrim
		},
	})
	if err != nil {
		t.Fatalf("EncodePerformance trim: %v", err)
	}
	if _, err := ParseDeckCuesAndLoops(pTrim.TrackData, pTrim.QuickCues, pTrim.Loops, 0); err != nil {
		t.Fatalf("ParseDeckCuesAndLoops failed on cue within displayDecoderTrim: %v", err)
	}
}

func TestPendingUTF8TruncationUniqueSkipAndErrorPropagation(t *testing.T) {
	ctx := context.Background()
	dbPath, root, db := testlibrary.Create(t)
	perf, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 10}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAnalyzed) VALUES
		(1,'../Music/old1.mp3','old1.mp3',10,1),
		(2,'../Music/taken.mp3','taken.mp3',10,1),
		(3,'../Music/old3.mp3','old3.mp3',10,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE PerformanceData SET trackData=?, quickCues=? WHERE trackId=1`, perf.TrackData, perf.QuickCues); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Create on-disk target files for relocations.
	musicDir := filepath.Join(root, "Music")
	if err := os.MkdirAll(musicDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"taken.mp3", "moved3.mp3"} {
		if err := os.WriteFile(filepath.Join(musicDir, name), []byte("0123456789"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. UTF-8 rune-boundary truncation (>255 bytes of 3-byte CJK runes) +
	//    UNIQUE collision on track 1 skipped while track 3 still relocates.
	longLabel := strings.Repeat("音", 100) // 300 bytes
	pos := 1000.0
	pendingPath := filepath.Join(filepath.Dir(dbPath), PendingFile)
	if err := writePending(pendingPath, Pending{
		Relocate: []Move{
			{ID: 1, OldPath: "../Music/old1.mp3", NewPath: "../Music/taken.mp3"}, // collides with track 2
			{ID: 3, OldPath: "../Music/old3.mp3", NewPath: "../Music/moved3.mp3"},
		},
		HotCues: []PendingCue{
			{TrackID: 1, Index: 0, Label: longLabel, Color: "#112233", PositionMS: &pos},
			{TrackID: 999, Index: 0, Label: "MissingTrack", Color: "#112233", PositionMS: &pos},
		},
	}); err != nil {
		t.Fatal(err)
	}

	n, err := ApplyPending(ctx, root)
	if err != nil {
		t.Fatalf("ApplyPending failed on UNIQUE collision: %v", err)
	}
	if n != 2 {
		t.Fatalf("applied = %d, want 2 (relocate track 3 + cue track 1)", n)
	}

	check, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var path3 string
	if err := check.QueryRow(`SELECT path FROM Track WHERE id=3`).Scan(&path3); err != nil || path3 != "../Music/moved3.mp3" {
		t.Fatalf("track 3 path = %q err=%v, want ../Music/moved3.mp3", path3, err)
	}
	var qc []byte
	if err := check.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=1`).Scan(&qc); err != nil {
		t.Fatal(err)
	}
	deck, err := ParseDeckCuesAndLoops(perf.TrackData, qc, nil, 0)
	if err != nil {
		t.Fatalf("ParseDeckCuesAndLoops rejected truncated UTF-8 label: %v", err)
	}
	if deck.HotCues[0] == nil || !utf8.ValidString(deck.HotCues[0].Name) || len(deck.HotCues[0].Name) != 255 {
		t.Fatalf("truncated label invalid: valid=%v len=%d", utf8.ValidString(deck.HotCues[0].Name), len(deck.HotCues[0].Name))
	}

	// 2. Non-missing SetQuickCue error (e.g. invalid color) is propagated instead
	//    of silently swallowing and deleting enginex-pending.json.
	if err := writePending(pendingPath, Pending{
		HotCues: []PendingCue{
			{TrackID: 1, Index: 0, Label: "Bad", Color: "not-a-color"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyPending(ctx, root); err == nil {
		t.Fatal("ApplyPending swallowed non-missing SetQuickCue error")
	}
	if _, statErr := os.Stat(pendingPath); statErr != nil {
		t.Fatalf("enginex-pending.json should remain after error: %v", statErr)
	}
}

func TestExtractMP4ArtworkDepthLimit(t *testing.T) {
	// Craft 40 nested moov containers to ensure parseMP4AtomsContext stops cleanly at depth 16.
	const levels = 40
	buf := make([]byte, levels*8)
	for i := 0; i < levels; i++ {
		rem := uint32((levels - i) * 8)
		binary.BigEndian.PutUint32(buf[i*8:], rem)
		copy(buf[i*8+4:], "moov")
	}
	_, err := extractMP4ArtworkContext(context.Background(), bytes.NewReader(buf))
	if !errors.Is(err, ErrNoArtwork) {
		t.Fatalf("err = %v, want ErrNoArtwork", err)
	}
}

func TestFixMP3GridsWritesStampWhenZeroCandidates(t *testing.T) {
	dbPath, root, db := testlibrary.Create(t)
	wavRel := "../Music/song.wav"
	testfixture.Write(t, root, "Music/song.wav", testfixture.WAV(false))
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAnalyzed) VALUES(1,?,?,100,1)`, wavRel, "song.wav"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	rep1, err := FixMP3Grids(context.Background(), root, MP3GridOptions{})
	if err != nil {
		t.Fatalf("FixMP3Grids pass 1: %v", err)
	}
	if rep1.Candidates != 0 || rep1.Bypassed {
		t.Fatalf("pass 1 = %+v, want Candidates=0 Bypassed=false", rep1)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dbPath), MP3GridStampFile)); err != nil {
		t.Fatalf("expected stamp file after 0-candidate scan: %v", err)
	}
	rep2, err := FixMP3Grids(context.Background(), root, MP3GridOptions{})
	if err != nil || !rep2.Bypassed {
		t.Fatalf("pass 2 = (%+v, %v), want Bypassed=true", rep2, err)
	}
}

func TestRelocateBackupFirstIsAtomic(t *testing.T) {
	dbPath, _, db := testlibrary.Create(t)
	defer db.Close()
	bak, err := relocateBackup(context.Background(), db, dbPath)
	if err != nil {
		t.Fatalf("relocateBackup: %v", err)
	}
	if bak != dbPath+".bak.relocate" {
		t.Fatalf("backup = %q", bak)
	}
	if _, err := os.Stat(bak); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	matches, _ := filepath.Glob(bak + ".tmp-*")
	if len(matches) != 0 {
		t.Fatalf("leftover temp files: %v", matches)
	}
}
