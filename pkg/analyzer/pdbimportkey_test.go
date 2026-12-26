package analyzer

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// Engine 5.4.0 writes pdbImportKey=0 (not NULL) on every row it adds itself; only a rekordbox-converted
// row has a positive key. Every place that decides from pdbImportKey whether a row belongs to
// rekordbox (and so is never analyzed) must read "IS NOT NULL" as "> 0". These tests use rows with 0,
// NULL and a positive key, and fail on the code that tested "IS NOT NULL".
func TestEngineAddedRowsWithZeroPdbImportKeyAreAnalyzedAndRekordboxRowsAreNot(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	lib, err := OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	ctx := context.Background()
	song := testaudio.Song(6)
	for _, name := range []string{"zero", "null", "rekordbox"} {
		file := filepath.Join(root, "Set", name+".wav")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, testaudio.WAV(song), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The rows as the three kinds of owner leave them, none analyzed yet.
	if _, err := db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable,pdbImportKey) VALUES
		('../Set/zero.wav','zero.wav','zero',0,1,0),
		('../Set/null.wav','null.wav','null',0,1,NULL),
		('../Set/rekordbox.wav','rekordbox.wav','rekordbox',0,1,7)`); err != nil {
		t.Fatal(err)
	}
	file := func(name string) string { return filepath.Join(root, "Set", name+".wav") }

	// 1. ExistingTrackAnalyzed (folder jobs ask it before every file).
	for name, want := range map[string]bool{"zero": false, "null": false, "rekordbox": true} {
		got, err := lib.ExistingTrackAnalyzed(ctx, file(name))
		if err != nil || got != want {
			t.Errorf("ExistingTrackAnalyzed(%s) = %v, %v; want %v", name, got, err, want)
		}
	}

	// 2. PrepareExisting + CommitExisting: the Engine-added row is analyzed, the rekordbox row is left.
	for _, name := range []string{"zero", "null", "rekordbox"} {
		_, res, err := lib.AnalyzeExisting(ctx, file(name), Options{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var analyzed int
		var beats []byte
		db.QueryRow(`SELECT COALESCE(t.isAnalyzed,0),p.beatData FROM Track t LEFT JOIN PerformanceData p ON p.trackId=t.id WHERE t.path=?`, "../Set/"+name+".wav").Scan(&analyzed, &beats)
		if name == "rekordbox" {
			if res != nil || analyzed != 0 || len(beats) != 0 {
				t.Errorf("rekordbox row was analyzed: result=%v isAnalyzed=%d beatData=%d", res != nil, analyzed, len(beats))
			}
			continue
		}
		if res == nil || analyzed != 1 || len(beats) == 0 {
			t.Errorf("%s row (pdbImportKey %s) was not analyzed: result=%v isAnalyzed=%d beatData=%d", name, map[string]string{"zero": "0", "null": "NULL"}[name], res != nil, analyzed, len(beats))
		}
	}

	// 3. Force clears a third-party marker only on a row that is not rekordbox-owned.
	for _, c := range []struct {
		name         string
		key          string
		wantCleared  bool
		thirdPartyID int
	}{
		{"zero", "0", true, 1},
		{"null", "NULL", true, 1},
		{"rekordbox", "7", false, 1},
	} {
		if _, err := db.Exec(fmt.Sprintf(`UPDATE Track SET pdbImportKey=%s WHERE path=?`, c.key), "../Set/"+c.name+".wav"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO PerformanceData(trackId,thirdPartySourceId) SELECT id,? FROM Track WHERE path=? ON CONFLICT(trackId) DO UPDATE SET thirdPartySourceId=excluded.thirdPartySourceId`, c.thirdPartyID, "../Set/"+c.name+".wav"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := lib.AnalyzeExisting(ctx, file(c.name), Options{Force: true}); err != nil {
			t.Fatalf("%s forced: %v", c.name, err)
		}
		var third sql.NullInt64
		db.QueryRow(`SELECT p.thirdPartySourceId FROM PerformanceData p JOIN Track t ON t.id=p.trackId WHERE t.path=?`, "../Set/"+c.name+".wav").Scan(&third)
		if cleared := !third.Valid; cleared != c.wantCleared {
			t.Errorf("forced Analyze of the %s row (pdbImportKey %s): third-party marker cleared=%v, want %v", c.name, c.key, cleared, c.wantCleared)
		}
	}
}

// Playlist Analyze reports a row's `Analyzed` from the same rule.
func TestPlaylistTracksReadsPdbImportKeyZeroAsNotRekordbox(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	lib, err := OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	ctx := context.Background()
	song := testaudio.Song(6)
	a, err := DecodeWAV(strings.NewReader(string(testaudio.WAV(song))))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Analyze(a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"zero", "null", "rekordbox"} {
		file := filepath.Join(root, "Set", name+".wav")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, testaudio.WAV(song), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := lib.Import(ctx, Import{Path: file, Playlist: "Mix", Result: res}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`UPDATE Track SET isAnalyzed=0, pdbImportKey=CASE WHEN path LIKE '%zero.wav' THEN 0 WHEN path LIKE '%rekordbox.wav' THEN 7 ELSE NULL END`); err != nil {
		t.Fatal(err)
	}
	got, err := lib.PlaylistTracks(ctx, "Mix")
	if err != nil {
		t.Fatal(err)
	}
	analyzed := map[string]bool{}
	for _, tr := range got {
		analyzed[strings.TrimSuffix(filepath.Base(tr.File), ".wav")] = tr.Analyzed
	}
	if len(analyzed) != 3 || analyzed["zero"] || analyzed["null"] || !analyzed["rekordbox"] {
		t.Fatalf("Analyzed by row: %v; want only the rekordbox row (pdbImportKey 7)", analyzed)
	}
}
