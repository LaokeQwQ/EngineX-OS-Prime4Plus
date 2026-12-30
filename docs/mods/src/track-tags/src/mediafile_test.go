package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMediaFile(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TRACK_TAGS_MEDIA_ROOT", root)
	for _, f := range []string{"MIX/Contents/A/x.mp3", "SC LIVE 4/Music/y.mp3", "MIX/Same/z.mp3", "SC LIVE 4/Same/z.mp3"} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(f)), 0o755)
		os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644)
	}
	x := root + "/MIX/Contents/A/x.mp3"
	cases := []struct {
		file DeckRow
		want string // "" = error
	}{
		{DeckRow{Path: x}, x},
		{DeckRow{URI: "file://" + x}, x},
		{DeckRow{Path: "/mnt/usb/MIX/Contents/A/x.mp3"}, x},
		{DeckRow{Path: "MIX/Contents/A/x.mp3"}, x},
		{DeckRow{URI: "file://MIX/Contents/A/x.mp3"}, x},
		{DeckRow{Path: "MIX:/Contents/A/x.mp3"}, x},
		{DeckRow{Path: "/run/media/sda1/Contents/A/x.mp3"}, x},
		{DeckRow{Path: "/SC LIVE 4/Music/y.mp3"}, root + "/SC LIVE 4/Music/y.mp3"},
		{DeckRow{Path: "/elsewhere/Same/z.mp3"}, ""}, // on two drives
		{DeckRow{Path: "/elsewhere/x.mp3"}, ""},      // only a file name: never
		{DeckRow{Path: "/nope/Contents/A/q.mp3"}, ""},
		{DeckRow{}, ""},
	}
	for _, tc := range cases {
		got, err := mediaFile(tc.file)
		if tc.want == "" {
			if err == nil {
				t.Errorf("%+v: got %q, want an error", tc.file, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%+v: got %q %v, want %q", tc.file, got, err, tc.want)
		}
	}
	if _, err := mediaFile(DeckRow{Path: "/x/q.mp3"}); err == nil || !strings.Contains(err.Error(), "/x/q.mp3") {
		t.Errorf("error should name what the deck reported: %v", err)
	}
}
