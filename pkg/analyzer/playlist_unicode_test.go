package analyzer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// The title match ignores letter case for every script, not only ASCII: "Über" is found by "über".
func TestPlaylistTracksTitleFoldsUnicodeCase(t *testing.T) {
	path, root, _ := testlibrary.Create(t)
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
	titles := []string{"Über", "Ñandú", "ΕΛΛΆΔΑ", "Привет", "Plain"}
	for i, title := range titles {
		file := filepath.Join(root, "Set", string(rune('a'+i))+".wav")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, testaudio.WAV(song), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := lib.Import(ctx, Import{Path: file, Playlist: title, Result: res}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ ask, want string }{
		{"über", "a.wav"}, {"ÜBER", "a.wav"}, {"ñANDÚ", "b.wav"}, {"ελλάδα", "c.wav"}, {"ПРИВЕТ", "d.wav"}, {"plain", "e.wav"}, {"  PLAIN ", "e.wav"},
	} {
		got, err := lib.PlaylistTracks(ctx, c.ask)
		if err != nil || len(got) != 1 || filepath.Base(got[0].File) != c.want {
			t.Errorf("PlaylistTracks(%q) = %v, %v; want the track %s", c.ask, got, err, c.want)
		}
	}
	// Letter case is the only difference ignored: a different letter is a different title.
	if got, err := lib.PlaylistTracks(ctx, "Uber"); err == nil {
		t.Errorf("PlaylistTracks(Uber) = %v; want no playlist", got)
	}
}
