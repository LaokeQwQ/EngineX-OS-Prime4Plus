package djay

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestResolveTrackPathCJKAndNFD(t *testing.T) {
	mount := t.TempDir()
	files := []string{
		"Music/周杰伦 - 晴天 #1? [Live].flac",
		"Music/Re:Zero - 12:00.wav",
		"Music/がく.mp3",
		"Music/한글.mp3",
		"Music/Café.aiff",
	}
	for _, rel := range files {
		createDummyAudio(t, filepath.Join(mount, filepath.FromSlash(rel)))
	}

	queries := []struct {
		name string
		raw  string
		want string
	}{
		{"chinese_file_url", "file:///Volumes/DJUSB/Music/" + url.PathEscape("周杰伦 - 晴天 #1? [Live].flac"), "Music/周杰伦 - 晴天 #1? [Live].flac"},
		{"colon_file_url", "file:///Volumes/DJUSB/Music/" + url.PathEscape("Re:Zero - 12:00.wav"), "Music/Re:Zero - 12:00.wav"},
		{"japanese_nfd_file_url", "file:///Volumes/DJUSB/Music/" + url.PathEscape(norm.NFD.String("がく.mp3")), "Music/がく.mp3"},
		{"korean_nfd_rel", "Music/" + norm.NFD.String("한글.mp3"), "Music/한글.mp3"},
		{"latin_nfd_case_fold", "music/" + norm.NFD.String("café.aiff"), "Music/Café.aiff"},
	}
	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			abs, rel, ok := resolveTrackPath(mount, tc.raw)
			if !ok || rel != tc.want || abs != filepath.Join(mount, filepath.FromSlash(tc.want)) {
				t.Fatalf("resolveTrackPath(%q) = (%q, %q, %v), want rel=%q ok=true", tc.raw, abs, rel, ok, tc.want)
			}
		})
	}
}

// Both importers must return the real on-disk spelling, not just accept a
// differently normalized name in a standalone resolver call.
func TestDiscoverNormalizedSQLiteAndM3UPaths(t *testing.T) {
	mount := t.TempDir()
	const want = "Music/A:B がく.mp3"
	createDummyAudio(t, filepath.Join(mount, want))
	query := norm.NFD.String("music/a:b がく.mp3")
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(mount, "djay_music_library.db"))}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE tracks (id TEXT, path TEXT)"); err == nil {
		_, err = db.Exec("INSERT INTO tracks VALUES ('one', ?)", query)
	}
	if closeErr := db.Close(); err != nil || closeErr != nil {
		t.Fatalf("creating djay fixture: %v, close: %v", err, closeErr)
	}
	dir := filepath.Join(mount, "djay")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Set.m3u8"), []byte("../"+query+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	libs, err := Discover(mount)
	if err != nil || len(libs) != 2 {
		t.Fatalf("Discover: %d libraries, err=%v", len(libs), err)
	}
	for _, lib := range libs {
		if len(lib.Tracks) != 1 || lib.Tracks[0].RelativePath != want || lib.Tracks[0].AbsPath != filepath.Join(mount, want) {
			t.Fatalf("%s: expected %q, got %+v", lib.Path, want, lib.Tracks)
		}
	}
}
