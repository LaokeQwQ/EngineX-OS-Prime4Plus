package webui

import (
	"os"
	"path/filepath"
	"testing"
)

// #11 (1): a row must name exactly one file. An absolute stored path used to get a second candidate built from the
// requested file's own "/data/downloads/" prefix, so with two drives mounted a row for drive A's download also
// accepted the same name on drive B; a plain relative path was tried against two bases, which can name two
// different existing files.
func TestAnalyzerRowNeverAcceptsAnotherDrivesFile(t *testing.T) {
	driveB := t.TempDir()
	h := newAnalyzerSocketHarness(t, driveB)
	lib := filepath.Join(h.root, "Engine Library")
	onA := filepath.Join(h.root, "data", "downloads", "TIDAL", "song.wav")
	onB := filepath.Join(driveB, "data", "downloads", "TIDAL", "song.wav")
	for _, p := range []string{onA, onB} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		writeBarredWAV(t, p, 12)
	}
	onA, _ = filepath.EvalSymlinks(onA)
	onB, _ = filepath.EvalSymlinks(onB)
	res, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable) VALUES(?,'x','x',0,1)`, onA)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	if code, body := h.post(map[string]any{"library": lib, "track_id": id, "path": onB, "source": "engine-load", "format": "wav", "timeout_ms": 19000}); code != 422 {
		t.Fatalf("row for drive A's file, request for drive B's: status %d (%.60q), want 422", code, body)
	}
	if code, body := h.post(map[string]any{"library": lib, "track_id": id, "path": onA, "source": "engine-load", "format": "wav", "timeout_ms": 19000}); code != 200 {
		t.Fatalf("the row's own absolute file: status %d (%.60q), want 200", code, body)
	}
}

func TestAnalyzerRowNamingTwoExistingFilesIsRefused(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	lib := filepath.Join(h.root, "Engine Library")
	atVolume := filepath.Join(h.root, "Music", "a.wav")
	inLibrary := filepath.Join(lib, "Music", "a.wav")
	for _, p := range []string{atVolume, inLibrary} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		writeBarredWAV(t, p, 12)
	}
	res, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable) VALUES('Music/a.wav','x','x',0,1)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	for _, p := range []string{atVolume, inLibrary} {
		if code, body := h.post(map[string]any{"library": lib, "track_id": id, "path": p, "source": "engine-load", "format": "wav", "timeout_ms": 19000}); code != 422 {
			t.Fatalf("%s: status %d (%.60q), want 422: the row names two existing files", p, code, body)
		}
	}
}

func TestStoredPathHasOneBase(t *testing.T) {
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root)
	data := filepath.Join(root, "data")
	libA := filepath.Join(root, "media", "A", "Engine Library")
	sha := "0123456789abcdef0123456789abcdef01234567"
	aSong := filepath.Join(root, "media", "A", "data", "downloads", "TIDAL", "song.flac")
	bSong := filepath.Join(root, "media", "B", "data", "downloads", "TIDAL", "song.flac")
	bDL := filepath.Join(root, "media", "B", "data", "downloads", "TIDAL", sha+".flac")
	deckDL := filepath.Join(data, "downloads", "TIDAL", sha+".flac")
	volFile := filepath.Join(root, "media", "A", "Music", "a.flac")
	libFile := filepath.Join(libA, "Music", "a.flac")
	onlyVol := filepath.Join(root, "media", "A", "Music", "b.flac")
	for _, p := range []string{aSong, bSong, bDL, deckDL, volFile, libFile, onlyVol} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, stored, file string
		want               bool
	}{
		{"absolute path on drive A, file on drive B", aSong, bSong, false},
		{"absolute path on drive A, its own file", aSong, aSong, true},
		{"download spelled relative, file of the same name on drive B", "../../../../data/downloads/TIDAL/" + sha, bDL, false},
		{"download spelled relative, the deck's download", "../../../../data/downloads/TIDAL/" + sha, deckDL, true},
		{"volume-root path naming a file at the volume root and in the Engine Library", "Music/a.flac", volFile, false},
		{"the same, asked for the Engine Library copy", "Music/a.flac", libFile, false},
		{"volume-root path naming one file", "Music/b.flac", onlyVol, true},
		{"download path that escapes the downloads folder", "../../data/downloads/../../etc/x.flac", deckDL, false},
	} {
		if got := storedPathIsFile(libA, data, c.stored, c.file); got != c.want {
			t.Errorf("%s: stored %q, file %q: got %v, want %v", c.name, c.stored, c.file, got, c.want)
		}
	}
}
