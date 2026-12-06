package djay

import (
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
		p := filepath.Join(mount, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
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
			if !ok || rel != tc.want {
				t.Fatalf("resolveTrackPath(%q) = (%q, %q, %v), want rel=%q ok=true", tc.raw, abs, rel, ok, tc.want)
			}
		})
	}
}
