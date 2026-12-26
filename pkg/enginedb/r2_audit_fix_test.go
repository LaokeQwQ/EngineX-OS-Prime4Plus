package enginedb

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestR2_EncodePerformanceLargeDurationAndSampleCountNoPanic(t *testing.T) {
	// P0 #1: huge Duration (1e13 s) and huge SampleCount (MaxUint64) must never
	// overflow signed int capHint or uint64(math.Round(...)) or panic in makeslice.
	cues := []rekordbox.Cue{{HotCue: 1, TimeMS: 2000, Name: "Intro"}}
	for _, tc := range []struct {
		name string
		tr   rekordbox.Track
	}{
		{"huge_duration_1e13", rekordbox.Track{SampleRate: 44100, Duration: 1e13, BPM: 128}},
		{"max_uint64_sample_count", rekordbox.Track{SampleRate: 44100, Duration: 60, SampleCount: math.MaxUint64, BPM: 128}},
		{"huge_duration_48k", rekordbox.Track{SampleRate: 48000, Duration: 1e30, BPM: 140}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := EncodePerformance(tc.tr, &rekordbox.Analysis{Cues: cues})
			if err != nil {
				t.Fatalf("EncodePerformance(%s): %v", tc.name, err)
			}
			if len(p.TrackData) == 0 || len(p.Beats) == 0 {
				t.Fatalf("expected valid TrackData and synthesized Beats for %s", tc.name)
			}
			raw, err := QUncompress(p.TrackData, 4096)
			if err != nil {
				t.Fatalf("QUncompress TrackData: %v", err)
			}
			sc := binary.BigEndian.Uint64(raw[8:16])
			maxAllowed := uint64(tc.tr.SampleRate) * uint64(maxTrackDurationSeconds)
			if sc == 0 || sc > maxAllowed {
				t.Fatalf("sampleCount=%d out of clamped range (0, %d]", sc, maxAllowed)
			}
		})
	}

	// NaN / Inf / negative durations are rejected cleanly.
	for _, badDur := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: badDur, BPM: 120}, nil); err == nil {
			t.Fatalf("expected error for bad duration %v", badDur)
		}
	}
}

func TestR2_PrepareBeatGridExtends2To15BeatAndExtrapolatesBackward(t *testing.T) {
	pwv7 := []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: bytes.Repeat([]byte{80, 60, 40}, 64)}}

	t.Run("truncated_4_beat_grid_on_real_track_extended", func(t *testing.T) {
		tr := rekordbox.Track{SampleRate: 44100, Duration: 180, BPM: 120}
		p, err := EncodePerformance(tr, &rekordbox.Analysis{
			Beats: []rekordbox.Beat{
				{Number: 1, BPM: 120, TimeMS: 100},
				{Number: 2, BPM: 120, TimeMS: 600},
				{Number: 3, BPM: 120, TimeMS: 1100},
				{Number: 4, BPM: 120, TimeMS: 1600},
			},
			Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 120100, Name: "LateCue"}},
			Waveforms: pwv7,
		})
		if err != nil {
			t.Fatalf("EncodePerformance: %v", err)
		}
		_, samples, pos, _, _ := decodeBeatGridMarkersForTest(t, p.Beats)
		if pos[len(pos)-1] < samples {
			t.Fatalf("4-beat truncated grid on 180s track ended at %v < samples %v", pos[len(pos)-1], samples)
		}
		if _, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
			t.Fatalf("ParseDisplayPerformance: %v", err)
		}
	})

	t.Run("late_start_single_anchor_extrapolated_backward_preserving_downbeat", func(t *testing.T) {
		// Single anchor at 30.0s (beat 1 downbeat) on a 60s 120 BPM track (step = 0.5s).
		tr := rekordbox.Track{SampleRate: 44100, Duration: 60, BPM: 120}
		p, err := EncodePerformance(tr, &rekordbox.Analysis{
			Beats:     []rekordbox.Beat{{Number: 1, BPM: 120, TimeMS: 30000}},
			Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 2000, Name: "EarlyCue"}},
			Waveforms: pwv7,
		})
		if err != nil {
			t.Fatalf("EncodePerformance: %v", err)
		}
		sr, samples, pos, beats, _ := decodeBeatGridMarkersForTest(t, p.Beats)
		step := 60 * sr / 120
		if pos[0] > step {
			t.Fatalf("late-start single anchor not extrapolated backward: pos[0]=%v > step=%v", pos[0], step)
		}
		if pos[len(pos)-1] < samples {
			t.Fatalf("late-start single anchor not extended forward: last=%v < samples=%v", pos[len(pos)-1], samples)
		}
		if beats[0] < 0 {
			t.Fatalf("first beat index negative: %d", beats[0])
		}
		// Original 30.0s anchor must still be a downbeat (beatIndex % 4 == 0).
		target := 30.0 * sr
		found := false
		for i, bp := range pos {
			if math.Abs(bp-target) < 1.0 {
				found = true
				if beats[i]%4 != 0 {
					t.Fatalf("30.0s anchor lost downbeat phase: beatIndex=%d", beats[i])
				}
			}
		}
		if !found {
			t.Fatalf("original 30.0s anchor missing from extrapolated grid")
		}
		if IsStockOverwrittenPerformance(StockOverwrittenRow{
			TrackData: p.TrackData, Overview: p.Overview, Beats: p.Beats, QuickCues: p.QuickCues, Loops: p.Loops,
		}) {
			t.Fatal("extrapolated grid mistaken for stock OA grid")
		}
		if _, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
			t.Fatalf("ParseDisplayPerformance: %v", err)
		}
	})
}

func TestR2_MoveTracksAndRelocateRecoverIsAvailable(t *testing.T) {
	ctx := context.Background()
	dbPath, root, db := testlibrary.Create(t)

	// 1. Existing NFC file stuck at isAvailable=0 is recovered by Relocate without altering lastEditTime.
	writeAudio(t, root, "日本語/がく.mp3", 40)
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable,lastEditTime) VALUES(1,'../日本語/がく.mp3','がく.mp3',40,0,1700000123)`); err != nil {
		t.Fatal(err)
	}
	res, err := Relocate(ctx, RelocateOptions{Root: root})
	if err != nil || !res.Applied || res.Missing != 1 || len(res.Moves) != 1 {
		t.Fatalf("Relocate existing isAvailable=0: res=%+v err=%v", res, err)
	}
	var avail int
	var editTime int64
	if err := db.QueryRow(`SELECT COALESCE(isAvailable,0), COALESCE(lastEditTime,0) FROM Track WHERE id=1`).Scan(&avail, &editTime); err != nil {
		t.Fatal(err)
	}
	if avail != 1 || editTime != 1700000123 {
		t.Fatalf("after Relocate: isAvailable=%d lastEditTime=%d, want 1 and 1700000123", avail, editTime)
	}

	// 2. Batch.MoveTracks restores isAvailable=1 when moving a track.
	if _, err := db.Exec(`UPDATE Track SET isAvailable=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	lib, err := OpenLibrary(ctx, filepath.Dir(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	b, err := lib.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.MoveTracks(ctx, map[int64]string{1: "Moved/がく.mp3"}); err != nil {
		b.Rollback()
		t.Fatalf("MoveTracks: %v", err)
	}
	if err := b.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	lib.Close()

	checkDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer checkDB.Close()
	if err := checkDB.QueryRow(`SELECT COALESCE(isAvailable,0) FROM Track WHERE id=1`).Scan(&avail); err != nil {
		t.Fatal(err)
	}
	if avail != 1 {
		t.Fatalf("MoveTracks left isAvailable=%d, want 1", avail)
	}
}

func TestR2_RelocateBackupGlobMetacharMountLabel(t *testing.T) {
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

func TestR2_MirrorAndBatchSuspendEscapeSQLIdentifiers(t *testing.T) {
	ctx := context.Background()
	dbPath, _, db := testlibrary.Create(t)
	// Create an attacker-controlled extra table, column, index, and trigger with embedded double-quotes.
	evilTable := `Evil"; CREATE TABLE pwned(x INT); --`
	evilCol := `col"; CREATE TABLE pwned_col(x INT); --`
	evilTrig := `trig"; CREATE TABLE pwned_trig(x INT); --`
	evilIdx := `idx"; CREATE TABLE pwned_idx(x INT); --`
	if _, err := db.Exec(`CREATE TABLE ` + quoteSQLIdent(evilTable) + ` (id INTEGER PRIMARY KEY, ` + quoteSQLIdent(evilCol) + ` TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO ` + quoteSQLIdent(evilTable) + ` (id, ` + quoteSQLIdent(evilCol) + `) VALUES (1, 'v')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER ` + quoteSQLIdent(evilTrig) + ` AFTER INSERT ON Track BEGIN SELECT 1; END`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE INDEX ` + quoteSQLIdent(evilIdx) + ` ON Track(title)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// 1. MirrorLibrary fresh + incremental mirror must escape every identifier and never execute injected SQL.
	nextPath := filepath.Join(t.TempDir(), "next.db")
	var m Mirror
	if _, err := MirrorLibrary(ctx, dbPath, nextPath, &m, nil); err != nil {
		t.Fatalf("MirrorLibrary fresh with quoted identifiers: %v", err)
	}
	// Mutate evil table so incremental mirror runs plain() -> DROP TRIGGER + DELETE/INSERT on quoted table.
	wdb, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wdb.Exec(`UPDATE ` + quoteSQLIdent(evilTable) + ` SET ` + quoteSQLIdent(evilCol) + `='v2' WHERE id=1`); err != nil {
		wdb.Close()
		t.Fatal(err)
	}
	wdb.Close()
	if _, err := MirrorLibrary(ctx, dbPath, nextPath, &m, nil); err != nil {
		t.Fatalf("MirrorLibrary incremental with quoted identifiers: %v", err)
	}

	checkNext, err := sql.Open("sqlite", nextPath)
	if err != nil {
		t.Fatal(err)
	}
	defer checkNext.Close()
	for _, bad := range []string{"pwned", "pwned_col", "pwned_trig", "pwned_idx"} {
		var cnt int
		if err := checkNext.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name=?`, bad).Scan(&cnt); err != nil || cnt != 0 {
			t.Fatalf("SQL injection created table %s (cnt=%d err=%v)", bad, cnt, err)
		}
	}

	// 2. Batch.suspend must escape index names and reject unknown kinds.
	lib, err := OpenLibrary(ctx, filepath.Dir(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	lib.bulk = true
	b, err := lib.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin bulk with quoted index name: %v", err)
	}
	if err := b.Commit(ctx); err != nil {
		t.Fatalf("Commit bulk: %v", err)
	}
	lib.Close()

	checkLive, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer checkLive.Close()
	var pwnedCnt int
	if err := checkLive.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='pwned_idx'`).Scan(&pwnedCnt); err != nil || pwnedCnt != 0 {
		t.Fatalf("Batch.suspend SQL injection occurred: cnt=%d err=%v", pwnedCnt, err)
	}
}

func TestR2_ApplyPendingRejectsPathTraversalAndAbsPath(t *testing.T) {
	ctx := context.Background()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.mp3")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath, root, db := testlibrary.Create(t)
	// Create a symlink inside root pointing outside root.
	symTarget := filepath.Join(root, "Music", "escape.mp3")
	if err := os.MkdirAll(filepath.Dir(symTarget), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, symTarget); err != nil {
		t.Fatal(err)
	}
	relEscape, err := filepath.Rel(filepath.Join(root, "Engine Library"), outsideFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		id   int64
		path string
	}{
		{1, "../Old/abs.mp3"},
		{2, "../Old/trav.mp3"},
		{3, "../Old/sym.mp3"},
	} {
		if _, err := db.Exec(`INSERT INTO Track(id,path,filename,isAvailable) VALUES(?,?,?,0)`, r.id, r.path, filepath.Base(r.path)); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	pendingPath := filepath.Join(filepath.Dir(dbPath), PendingFile)
	if err := writePending(pendingPath, Pending{
		Relocate: []Move{
			{ID: 1, OldPath: "../Old/abs.mp3", NewPath: outsideFile},
			{ID: 2, OldPath: "../Old/trav.mp3", NewPath: filepath.ToSlash(relEscape)},
			{ID: 3, OldPath: "../Old/sym.mp3", NewPath: "../Music/escape.mp3"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	n, err := ApplyPending(ctx, root)
	if err != nil {
		t.Fatalf("ApplyPending: %v", err)
	}
	if n != 0 {
		t.Fatalf("ApplyPending applied %d unsafe moves, want 0", n)
	}
}

func TestR2_ParseDisplayBeatsToleratesTrailingNaNSentinel(t *testing.T) {
	// Engine 5.3.0 can append a trailing NaN sentinel marker after a numBeats==0 terminator.
	sr := 44100.0
	samples := 441000.0
	var b bytes.Buffer
	put(&b, big, sr)
	put(&b, big, samples)
	b.WriteByte(1)
	for g := 0; g < 2; g++ {
		put(&b, big, uint64(3))
		// Marker 0: beat 0, numBeats = 4
		put(&b, little, 0.0)
		put(&b, little, int64(0))
		put(&b, little, uint32(4))
		put(&b, little, uint32(0))
		// Marker 1: beat 4, numBeats = 0 (terminator)
		put(&b, little, 88200.0)
		put(&b, little, int64(4))
		put(&b, little, uint32(0))
		put(&b, little, uint32(0))
		// Marker 2: Engine 5.3.0 trailing NaN sentinel
		put(&b, little, math.NaN())
		put(&b, little, int64(5))
		put(&b, little, uint32(0))
		put(&b, little, uint32(0))
	}
	b.WriteByte(0)
	beatBlob, err := QCompress(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	basePerf, err := EncodePerformance(
		rekordbox.Track{SampleRate: int(sr), Duration: 10, SampleCount: uint64(samples)},
		&rekordbox.Analysis{Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: bytes.Repeat([]byte{40, 30, 20}, 64)}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	disp, err := ParseDisplayPerformance(basePerf.TrackData, basePerf.Overview, beatBlob, basePerf.QuickCues, basePerf.Loops)
	if err != nil {
		t.Fatalf("ParseDisplayPerformance rejected Engine 5.3.0 trailing NaN sentinel: %v", err)
	}
	if len(disp.Beats) != 5 {
		t.Fatalf("expected 5 expanded beats (0..4), got %d", len(disp.Beats))
	}
	trackSec, beatSec := AnalyzedDurationSeconds(basePerf.TrackData, beatBlob)
	if trackSec != 10.0 || math.Abs(beatSec-2.0) > 0.01 {
		t.Fatalf("AnalyzedDurationSeconds = (%v, %v), want (10.0, 2.0)", trackSec, beatSec)
	}
}

func TestR2_PutArtworkBoundedConcurrentTempFiles(t *testing.T) {
	dir := t.TempDir()
	// Valid minimal JPEG bytes.
	jpegData := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9}
	sum := []byte("0123456789abcdef")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- putArtworkBounded(dir, sum, jpegData, nil)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent putArtworkBounded failed: %v", err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || filepath.Ext(entries[0].Name()) != ".jpg" {
		t.Fatalf("unexpected files left in artwork dir: %v", entries)
	}
	got, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil || !bytes.Equal(got, jpegData) {
		t.Fatalf("artwork content mismatch: len=%d err=%v", len(got), err)
	}
}
