package webui

import (
	"os"
	"path/filepath"
	"testing"
)

// With track_id, the file must be the row's own file, whatever form the row stores its path in. Only "../" paths
// used to be compared: a row holding a volume-root, absolute, empty or streaming path passed the guard with any file,
// so the service answered the analysis of another file for that track.
func TestAnalyzerTrackIDMustNameTheRowsOwnFile(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	lib := filepath.Join(h.root, "Engine Library")
	file := filepath.Join(h.root, "Music", "asked.wav")
	other := filepath.Join(h.root, "Music", "other.wav")
	writeBarredWAV(t, file, 12)
	writeBarredWAV(t, other, 6)
	file, _ = filepath.EvalSymlinks(file)
	other, _ = filepath.EvalSymlinks(other)

	row := func(path any) int64 {
		t.Helper()
		res, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable) VALUES(?,'x','x',0,1)`, path)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	for name, stored := range map[string]any{
		"volume-root path of another file": "Music/other.wav",
		"absolute path of another file":    other,
		"empty path":                       "",
		"no path":                          nil,
		"streaming URI":                    "streaming://TIDAL/Track/9",
	} {
		id := row(stored)
		code, body := h.post(map[string]any{"library": lib, "track_id": id, "path": file, "source": "engine-load", "format": "wav", "timeout_ms": 19000})
		if code != 422 {
			t.Fatalf("%s: status %d (%.60q), want 422: the file is not the row's", name, code, body)
		}
	}

	// The row's own file, stored relative to the volume root, is analyzed.
	id := row("Music/asked.wav")
	if code, body := h.post(map[string]any{"library": lib, "track_id": id, "path": file, "source": "engine-load", "format": "wav", "timeout_ms": 19000}); code != 200 {
		t.Fatalf("volume-root path of the file itself: status %d (%.60q)", code, body)
	}
}

func TestStoredPathIsFileForEveryPathForm(t *testing.T) {
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root)
	lib := filepath.Join(root, "USB", "Engine Library")
	file := filepath.Join(root, "USB", "Music", "a.flac")
	sha := "0123456789abcdef0123456789abcdef01234567"
	dl := filepath.Join(root, "data", "downloads", "TIDAL", sha+".flac")
	for _, p := range []string{file, dl} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "USB", "Music", "link.flac")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		stored, file string
		want         bool
	}{
		{"../Music/a.flac", file, true},
		{"Music/a.flac", file, true},
		{`Music\a.flac`, file, true},
		{file, file, true},
		{"../Music/link.flac", file, true}, // a symlink to the file
		{"../Music/b.flac", file, false},
		{"Music/b.flac", file, false},
		{"/elsewhere/a.flac", file, false},
		{"", file, false},
		{"streaming://x/1", file, false},
		{"../Music/a", file, false},                                 // an extensionless name that is not a download hash
		{"../../../data/downloads/TIDAL/" + sha, dl, true},          // Engine's download, stored without the extension
		{"../../../../../../data/downloads/TIDAL/" + sha, dl, true}, // the same download spelled from another depth
		{"../../../data/downloads/TIDAL/" + sha + ".flac", dl, true},
		{"../../../data/downloads/Beatport/" + sha + ".mp3", dl, false},
		{"../../../data/downloads/TIDAL/" + sha, file, false},
	} {
		if got := storedPathIsFile(lib, filepath.Join(root, "data"), c.stored, c.file); got != c.want {
			t.Errorf("stored %q, file %q: got %v, want %v", c.stored, c.file, got, c.want)
		}
	}
}
