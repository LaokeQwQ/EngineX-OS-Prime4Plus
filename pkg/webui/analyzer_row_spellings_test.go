package webui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// Every spelling a first load looks up is a real name of the file: storedPathIsFile, the check a request with a
// track id gets, accepts each one. So the lookup never finds a row the guard would then read as another file's,
// and the list stays a few dozen entries long whatever the layout.
func TestFirstLoadSpellingsAreAllNamesOfTheFile(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	data := filepath.Join(root, "data")
	usb := filepath.Join(root, "media", "USB")
	usbLib := filepath.Join(usb, "Engine Library")
	internal := filepath.Join(data, "AppDataUser", "AIR Music Technology", "Engine", "Engine Library")
	song := filepath.Join(usb, "Music", "Artist", "song.wav")
	exported := filepath.Join(usbLib, "Music", "exported.flac") // a computer export puts the audio in the Engine Library folder
	download := filepath.Join(data, "downloads", "TIDAL", identitySHA+".flac")
	named := filepath.Join(data, "downloads", "Beatport", "Track Name.mp3")
	for _, p := range []string{song, exported, download, named} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, lib, file string
		must            []string
	}{
		{"a drive's file", usbLib, song, []string{"../Music/Artist/song.wav", "Music/Artist/song.wav", song, `..\Music\Artist\song.wav`, `Music\Artist\song.wav`}},
		{"a computer export inside the Engine Library folder", usbLib, exported, []string{"Music/exported.flac", "Engine Library/Music/exported.flac", exported}},
		{"a download from a drive's library", usbLib, download, []string{
			"../../../data/downloads/TIDAL/" + identitySHA, "../../../data/downloads/TIDAL/" + identitySHA + ".flac",
			"../../../../../data/downloads/TIDAL/" + identitySHA, `..\..\..\data\downloads\TIDAL\` + identitySHA,
			download, strings.TrimSuffix(download, ".flac"),
		}},
		{"a download from the internal library", internal, download, []string{
			"../../../../downloads/TIDAL/" + identitySHA + ".flac", "../../../../downloads/TIDAL/" + identitySHA,
			"../../../../../data/downloads/TIDAL/" + identitySHA,
		}},
		{"a download with a plain name", internal, named, []string{"../../../../../data/downloads/Beatport/Track Name.mp3", named}},
	} {
		got := trackPathSpellings(c.lib, data, c.file, c.file)
		if len(got) > 2*4*(downloadMaxUp+3) {
			t.Errorf("%s: %d spellings", c.name, len(got))
		}
		for _, m := range c.must {
			if !slices.Contains(got, m) {
				t.Errorf("%s: no spelling %q in %q", c.name, m, got)
			}
		}
		for _, s := range got {
			if !storedPathIsFile(c.lib, data, s, c.file) {
				t.Errorf("%s: spelling %q does not name %s", c.name, s, c.file)
			}
		}
	}
	// A plain name is never offered without its extension: only a 40-hex download name is stored that way.
	for _, s := range trackPathSpellings(internal, data, named, named) {
		if strings.HasSuffix(s, "Track Name") {
			t.Errorf("bare spelling %q of a plain download name", s)
		}
	}
	// The request's own path (before symlinks) is spelled as well as the resolved file.
	link := filepath.Join(root, "media", "LINK")
	if err := os.Symlink(usb, link); err != nil {
		t.Fatal(err)
	}
	asked := filepath.Join(link, "Music", "Artist", "song.wav")
	if got := trackPathSpellings(usbLib, data, asked, song); !slices.Contains(got, asked) || !slices.Contains(got, song) {
		t.Errorf("spellings %q miss the asked path %s or the file %s", got, asked, song)
	}
}

// The first-load lookup runs on Track.path's index (C_path UNIQUE in Engine's schema) and reads PerformanceData by
// its primary key: no step of its plan scans a table, whatever the number of spellings.
func TestFirstLoadLookupUsesThePathIndex(t *testing.T) {
	_, _, db := testlibrary.Create(t)
	for _, n := range []int{1, 3, 2 * 4 * (downloadMaxUp + 3)} {
		args := make([]any, n)
		for i := range args {
			args[i] = strings.Repeat("../", i) + "Music/a.wav"
		}
		rows, err := db.Query("EXPLAIN QUERY PLAN "+firstLoadQuery(n), args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		usesIndex := false
		for _, d := range plan {
			if strings.HasPrefix(d, "SCAN ") {
				t.Errorf("%d spellings: plan step %q scans a table; plan %q", n, d, plan)
			}
			usesIndex = usesIndex || strings.HasPrefix(d, "SEARCH t USING") && strings.Contains(d, "INDEX") && strings.Contains(d, "path=?")
		}
		if !usesIndex {
			t.Errorf("%d spellings: no search on the path index in plan %q", n, plan)
		}
	}
}
