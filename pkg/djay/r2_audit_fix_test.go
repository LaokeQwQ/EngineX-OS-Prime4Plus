package djay

import (
	"database/sql"
	"math"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestR2_DjaySQLiteReadsUncheckpointedWAL(t *testing.T) {
	mount := t.TempDir()
	audioPath := filepath.Join(mount, "Music", "wal_track.mp3")
	if err := os.MkdirAll(filepath.Dir(audioPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(audioPath, []byte("mp3data"), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(mount, "Algoriddim", "MediaLibrary.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	wdb, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Keep WAL open and disable auto-checkpoint so the inserted row lives only in -wal.
	if _, err := wdb.Exec(`
		PRAGMA journal_mode=WAL;
		PRAGMA wal_autocheckpoint=0;
		CREATE TABLE mediaItems (id TEXT, path TEXT, title TEXT, bpm REAL, duration_sec REAL);
		CREATE TABLE mediaItemCuePoints (track_id TEXT, slot INTEGER, position_ms REAL, label TEXT);
		CREATE TABLE mediaItemLoops (track_id TEXT, slot INTEGER, start_ms REAL, length_ms REAL, label TEXT);
		INSERT INTO mediaItems VALUES ('1', 'Music\wal_track.mp3', 'WAL Track', 124.0, 210.0);
		INSERT INTO mediaItemCuePoints VALUES ('1', 0, 1500.0, 'GoodCue'), ('1', 1, -50.0, 'NegCue');
		INSERT INTO mediaItemLoops VALUES ('1', 0, 4000.0, 8000.0, 'GoodLoop'), ('1', 1, -10.0, 4000.0, 'NegStart'), ('1', 2, 4000.0, -5.0, 'NegLen'), ('1', 3, 4000.0, 0.0, 'ZeroLen');
	`); err != nil {
		wdb.Close()
		t.Fatal(err)
	}
	defer wdb.Close()

	if st, err := os.Stat(dbPath + "-wal"); err != nil || st.Size() == 0 {
		t.Fatalf("expected non-empty -wal sidecar, stat=(%v, %v)", st, err)
	}

	libs, err := Discover(mount)
	if err != nil {
		t.Fatalf("DetectAndRead: %v", err)
	}
	if len(libs) != 1 || len(libs[0].Tracks) != 1 {
		t.Fatalf("expected 1 track from uncheckpointed WAL + Windows backslash path, got %+v", libs)
	}
	tr := libs[0].Tracks[0]
	if tr.Title != "WAL Track" || tr.RelativePath != "Music/wal_track.mp3" {
		t.Fatalf("unexpected WAL track: %+v", tr)
	}
	if len(tr.Cues) != 1 || tr.Cues[0].Label != "GoodCue" {
		t.Fatalf("negative cue was not filtered: %+v", tr.Cues)
	}
	if len(tr.Loops) != 1 || tr.Loops[0].Label != "GoodLoop" {
		t.Fatalf("invalid loops were not filtered: %+v", tr.Loops)
	}
}

func TestR2_DjayM3UBOMBackslashAndInvalidCueLoopTimes(t *testing.T) {
	mount := t.TempDir()
	djayDir := filepath.Join(mount, "djay")
	cjkPath := filepath.Join(mount, "Music", "日本語", "曲.mp3")
	winPath := filepath.Join(mount, "Music", "WinFolder", "track.mp3")
	for _, p := range []string{cjkPath, winPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(djayDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// M3U with UTF-8 BOM on line 1, Windows backslash relative and drive-letter paths,
	// and invalid negative/NaN/Inf cues, loops, BPM, and duration.
	m3u := "\ufeff#EXTM3U\n" +
		"#EXTINF:-10,Artist - CJK Track\n" +
		"#EXTDJAY:BPM=NaN,OFFSET=Inf,CUES=0:1200:Drop:#FF0000;1:-50:Neg;2:NaN:BadNaN;3:Inf:BadInf,LOOPS=0:2000:4000:LoopOK;1:-100:2000:NegStart;2:2000:-500:NegLen;3:2000:NaN:NaNLen\n" +
		"..\\Music\\日本語\\曲.mp3\n" +
		"#EXTINF:180,Win Artist - Win Track\n" +
		"E:\\Music\\WinFolder\\track.mp3\n"
	m3uFile := filepath.Join(djayDir, "set.m3u8")
	if err := os.WriteFile(m3uFile, []byte(m3u), 0o644); err != nil {
		t.Fatal(err)
	}

	// Also test BOM directly before a first track line (no #EXTM3U header).
	bomDirect := "\ufeff..\\Music\\日本語\\曲.mp3\n"
	if err := os.WriteFile(filepath.Join(djayDir, "direct.m3u8"), []byte(bomDirect), 0o644); err != nil {
		t.Fatal(err)
	}

	libs, err := Discover(mount)
	if err != nil {
		t.Fatalf("DetectAndRead: %v", err)
	}
	if len(libs) != 1 || len(libs[0].Playlists) != 2 {
		t.Fatalf("unexpected libs: %+v", libs)
	}
	var setPL, directPL *Playlist
	for i := range libs[0].Playlists {
		switch libs[0].Playlists[i].Name {
		case "set":
			setPL = &libs[0].Playlists[i]
		case "direct":
			directPL = &libs[0].Playlists[i]
		}
	}
	if setPL == nil || len(setPL.Tracks) != 2 {
		t.Fatalf("expected 2 tracks in set playlist, got %+v", setPL)
	}
	t0 := setPL.Tracks[0]
	if t0.RelativePath != "Music/日本語/曲.mp3" {
		t.Fatalf("unexpected CJK rel path: %q", t0.RelativePath)
	}
	if t0.DurationSec != 0 || t0.BPM != 0 || math.IsNaN(t0.BeatGridOffset) || math.IsInf(t0.BeatGridOffset, 0) {
		t.Fatalf("invalid metadata not rejected: dur=%v bpm=%v offset=%v", t0.DurationSec, t0.BPM, t0.BeatGridOffset)
	}
	if len(t0.Cues) != 1 || t0.Cues[0].Label != "Drop" || t0.Cues[0].PositionMS != 1200 {
		t.Fatalf("unexpected cues after filtering: %+v", t0.Cues)
	}
	if len(t0.Loops) != 1 || t0.Loops[0].Label != "LoopOK" || t0.Loops[0].StartMS != 2000 || t0.Loops[0].LengthMS != 4000 {
		t.Fatalf("unexpected loops after filtering: %+v", t0.Loops)
	}
	t1 := setPL.Tracks[1]
	if t1.RelativePath != "Music/WinFolder/track.mp3" || t1.DurationSec != 180 {
		t.Fatalf("Windows drive path failed to resolve: %+v", t1)
	}
	if directPL == nil || len(directPL.Tracks) != 1 || directPL.Tracks[0].RelativePath != "Music/日本語/曲.mp3" {
		t.Fatalf("BOM-prefixed first CJK track failed: %+v", directPL)
	}
}
