package webui

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// R3 review of the 5.4.0.3 analyzer service, two P1 findings in the row guard (#11):
//   - one track id accepted two recordings: a download row stored as a bare 40-hex name took the extension of
//     whichever file the request named, so a .wav and a .flac beside one hash were both "the track's file";
//   - a first load (track_id 0, the only kind the deck's hook sends) looked the row up only by its "../" spelling, so
//     an analyzed or locked row stored as "Music/..." or as an absolute path was taken for a new track.
// These tests use only what the service had before the fix, so they run against the old code as well.

const identitySHA = "0123456789abcdef0123456789abcdef01234567"

// analyzerDataRoot points the deck's data root at a new folder for one test and returns it, symlinks followed. It is set
// before the harness starts its server and restored after the server has stopped.
func analyzerDataRoot(t *testing.T) string {
	t.Helper()
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := shadowDataRoot
	shadowDataRoot = data
	t.Cleanup(func() { shadowDataRoot = old })
	return data
}

func insertAnalyzerRow(t *testing.T, db *sql.DB, path string, analyzed, locked int) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable,isBeatGridLocked,pdbImportKey) VALUES(?,?,'x',?,1,?,0)`,
		path, filepath.Base(path), analyzed, locked)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// hookRequest is the request the deck's hook sends on a first load (tools/ui-mod/engine_ui_hook.c).
func hookRequest(lib, file string) map[string]any {
	return map[string]any{"library": lib, "track_id": 0, "path": file, "sample_rate": 0, "format": "", "source": "engine-load", "timeout_ms": 0}
}

// P1 (1), the reviewer's case: one TIDAL row stored as an absolute bare hash. With a single recording the row names it;
// once a second recording sits beside the hash the row names neither, whichever the request asks for.
func TestAnalyzerDownloadHashNamesOneRecordingOnly(t *testing.T) {
	data := analyzerDataRoot(t)
	h := newAnalyzerSocketHarness(t, data)
	lib := filepath.Join(h.root, "Engine Library")
	dir := filepath.Join(data, "downloads", "TIDAL")
	wav := filepath.Join(dir, identitySHA+".wav")
	writeBarredWAV(t, wav, 12) // 128 BPM
	id := insertAnalyzerRow(t, h.db, filepath.Join(dir, identitySHA), 0, 0)
	req := func(file string) map[string]any {
		return map[string]any{"library": lib, "track_id": id, "path": file, "source": "engine-load", "format": "", "timeout_ms": 19000}
	}
	if code, body := h.post(req(wav)); code != 200 {
		t.Fatalf("the one recording of the hash: status %d (%.80q), want 200", code, body)
	}

	flac := filepath.Join(dir, identitySHA+".flac")
	if err := os.WriteFile(flac, flacSong(t), 0o644); err != nil { // about 120 BPM: another recording
		t.Fatal(err)
	}
	for _, f := range []string{wav, flac} {
		if code, body := h.post(req(f)); code != 422 {
			t.Errorf("%s with two recordings beside the hash: status %d (%.80q), want 422", filepath.Base(f), code, body)
		}
	}
	// The same row on a first load (track_id 0, no id to trust) is refused too.
	for _, f := range []string{wav, flac} {
		if code, body := h.post(hookRequest(lib, f)); code != 422 {
			t.Errorf("first load of %s with two recordings beside the hash: status %d (%.80q), want 422", filepath.Base(f), code, body)
		}
	}
}

// A bare hash is completed with an extension only inside the deck's download folders (<data>/downloads/<service>/).
// The old code took the requested file's extension anywhere: on a drive, in the downloads root, in a sub-folder.
func TestStoredPathCompletesAHashOnlyInTheDownloadFolders(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	data := filepath.Join(root, "data")
	lib := filepath.Join(root, "media", "USB", "Engine Library")
	deck := filepath.Join(data, "downloads", "TIDAL", identitySHA)
	onDrive := filepath.Join(root, "media", "USB", "data", "downloads", "TIDAL", identitySHA)
	inRoot := filepath.Join(data, "downloads", identitySHA)
	nested := filepath.Join(data, "downloads", "TIDAL", "old", identitySHA)
	for _, p := range []string{deck, onDrive, inRoot, nested} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p+".flac", []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, stored string
		want         bool
	}{
		{"the deck's download, absolute", deck, true},
		{"the deck's download, spelled from the drive", "../../../data/downloads/TIDAL/" + identitySHA, true},
		{"a drive's own data/downloads folder, absolute", onDrive, false},
		{"the downloads root, not a service folder", inRoot, false},
		{"a sub-folder of a service folder", nested, false},
	} {
		file := filepath.Join(filepath.Dir(c.stored), identitySHA+".flac")
		if !filepath.IsAbs(c.stored) {
			file = deck + ".flac"
		}
		if got := storedPathIsFile(lib, data, c.stored, file); got != c.want {
			t.Errorf("%s: stored %q, file %q: got %v, want %v", c.name, c.stored, file, got, c.want)
		}
	}
}

// Two recordings beside one hash: the stored name names neither, in every spelling of it. A full name (with its
// extension) still names its own file, as does a bare hash with one recording.
func TestStoredPathHashWithTwoRecordingsNamesNeither(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	data := filepath.Join(root, "data")
	lib := filepath.Join(root, "media", "USB", "Engine Library")
	dir := filepath.Join(data, "downloads", "TIDAL")
	flac, mp3 := filepath.Join(dir, identitySHA+".flac"), filepath.Join(dir, identitySHA+".mp3")
	other := "fedcba9876543210fedcba9876543210fedcba98"
	single := filepath.Join(dir, other+".m4a")
	for _, p := range []string{flac, mp3, single} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		stored, file string
		want         bool
	}{
		{filepath.Join(dir, identitySHA), flac, false},
		{filepath.Join(dir, identitySHA), mp3, false},
		{"../../../data/downloads/TIDAL/" + identitySHA, flac, false},
		{"../../../../../data/downloads/TIDAL/" + identitySHA, mp3, false},
		{"../../../data/downloads/TIDAL/" + identitySHA + ".flac", flac, true},
		{filepath.Join(dir, identitySHA+".mp3"), mp3, true},
		{"../../../data/downloads/TIDAL/" + other, single, true},
	} {
		if got := storedPathIsFile(lib, data, c.stored, c.file); got != c.want {
			t.Errorf("stored %q, file %q: got %v, want %v", c.stored, filepath.Base(c.file), got, c.want)
		}
	}
}

// P1 (2), the reviewer's case: the deck's first-load request (track_id 0) for a file whose row is stored as
// "../Music/song.wav", "Music/song.wav" or the absolute path. Every spelling finds the row, and its flags decide:
// analyzed, locked or both are refused (409); a row with neither, a row for another file and no row at all are served.
func TestAnalyzerFirstLoadFindsTheRowInEverySpelling(t *testing.T) {
	for _, flags := range []struct {
		name             string
		analyzed, locked int
		want             int
	}{
		{"analyzed and locked", 1, 1, 409},
		{"analyzed, not locked", 1, 0, 409},
		{"locked, not analyzed", 0, 1, 409},
		{"neither", 0, 0, 200},
	} {
		for _, form := range []string{"../Music/song.wav", "Music/song.wav", "absolute"} {
			t.Run(flags.name+"/"+form, func(t *testing.T) {
				h := newAnalyzerSocketHarness(t)
				lib := filepath.Join(h.root, "Engine Library")
				file := filepath.Join(h.root, "Music", "song.wav")
				writeBarredWAV(t, file, 12)
				file, _ = filepath.EvalSymlinks(file)
				stored := form
				if form == "absolute" {
					stored = file
				}
				insertAnalyzerRow(t, h.db, stored, flags.analyzed, flags.locked)
				if code, body := h.post(hookRequest(lib, file)); code != flags.want {
					t.Fatalf("row %q (%s): status %d (%.80q), want %d", stored, flags.name, code, body, flags.want)
				}
			})
		}
	}
	t.Run("a locked row for another file", func(t *testing.T) {
		h := newAnalyzerSocketHarness(t)
		lib := filepath.Join(h.root, "Engine Library")
		file := filepath.Join(h.root, "Music", "song.wav")
		writeBarredWAV(t, file, 12)
		writeBarredWAV(t, filepath.Join(h.root, "Music", "other.wav"), 6)
		for _, p := range []string{"../Music/other.wav", "Music/other.wav", filepath.Join(h.root, "Music", "other.wav"), "../Music/song.wav.bak", "Music/song"} {
			insertAnalyzerRow(t, h.db, p, 1, 1)
		}
		if code, body := h.post(hookRequest(lib, file)); code != 200 {
			t.Fatalf("status %d (%.80q), want 200: no row is this file's", code, body)
		}
	})
	t.Run("no row: a new track", func(t *testing.T) {
		h := newAnalyzerSocketHarness(t)
		file := filepath.Join(h.root, "Music", "new.wav")
		writeBarredWAV(t, file, 12)
		if code, body := h.post(hookRequest(filepath.Join(h.root, "Engine Library"), file)); code != 200 {
			t.Fatalf("status %d (%.80q), want 200", code, body)
		}
	})
}

// Two rows that both name the file: nothing says which one Engine loaded, so a first load is refused, whichever two
// spellings they use and even when neither row is analyzed or locked.
func TestAnalyzerFirstLoadRefusesTwoRowsForOneFile(t *testing.T) {
	for _, pair := range [][2]string{
		{"../Music/song.wav", "Music/song.wav"},
		{"../Music/song.wav", "absolute"},
		{"Music/song.wav", "absolute"},
	} {
		t.Run(pair[0]+"+"+pair[1], func(t *testing.T) {
			h := newAnalyzerSocketHarness(t)
			lib := filepath.Join(h.root, "Engine Library")
			file := filepath.Join(h.root, "Music", "song.wav")
			writeBarredWAV(t, file, 12)
			file, _ = filepath.EvalSymlinks(file)
			for _, p := range pair {
				if p == "absolute" {
					p = file
				}
				insertAnalyzerRow(t, h.db, p, 0, 0)
			}
			if code, body := h.post(hookRequest(lib, file)); code != 409 {
				t.Fatalf("status %d (%.80q), want 409: two rows name the file", code, body)
			}
		})
	}
}

// The deck's internal library and one of its streaming downloads, as the hook sends them: a file outside /media is
// asked for with the internal library. Engine spells the download's row from the root ("../../../../../data/
// downloads/...", or from a drive's depth), often without the extension. Each of those rows is found on a first
// load; a new download, and a row with no analysis, are still served.
func TestAnalyzerFirstLoadOfADownloadOnTheInternalLibrary(t *testing.T) {
	newInternal := func(t *testing.T) (h *analyzerSocketHarness, lib, file string, db *sql.DB) {
		t.Helper()
		data := analyzerDataRoot(t)
		engine := filepath.Join(data, "AppDataUser", "AIR Music Technology", "Engine")
		testlibrary.ExportDrive(t, engine)
		lib = filepath.Join(engine, "Engine Library")
		db, err := sql.Open("sqlite", filepath.Join(lib, "Database2", "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		h = newAnalyzerSocketHarness(t, data)
		file = filepath.Join(data, "downloads", "TIDAL", identitySHA+".wav")
		writeBarredWAV(t, file, 12)
		return h, lib, file, db
	}
	for _, c := range []struct {
		name, stored     string
		analyzed, locked int
		want             int
	}{
		{"bare hash from the root, analyzed and locked", "../../../../../data/downloads/TIDAL/" + identitySHA, 1, 1, 409},
		{"bare hash from a drive's depth, locked", "../../../data/downloads/TIDAL/" + identitySHA, 0, 1, 409},
		{"full name from the root, analyzed", "../../../../../data/downloads/TIDAL/" + identitySHA + ".wav", 1, 0, 409},
		{"bare hash from the root, no analysis", "../../../../../data/downloads/TIDAL/" + identitySHA, 0, 0, 200},
		{"no row: a new download", "", 0, 0, 200},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, lib, file, db := newInternal(t)
			if c.stored != "" {
				insertAnalyzerRow(t, db, c.stored, c.analyzed, c.locked)
			}
			if code, body := h.post(hookRequest(lib, file)); code != c.want {
				t.Fatalf("row %q: status %d (%.80q), want %d", c.stored, code, body, c.want)
			}
		})
	}
	t.Run("absolute bare hash, analyzed", func(t *testing.T) {
		h, lib, file, db := newInternal(t)
		insertAnalyzerRow(t, db, filepath.Join(filepath.Dir(file), identitySHA), 1, 0)
		if code, body := h.post(hookRequest(lib, file)); code != 409 {
			t.Fatalf("status %d (%.80q), want 409", code, body)
		}
	})
}
