package analyzer

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// A playlist title is only ever a title. The deck's Analyze Playlist button sends the title of the
// selected playlist, and DJs name playlists "128", "2025" or "1": reading such a title as a
// playlist id analyzed another playlist, or found none. An id has its own method.
func TestPlaylistTracksTitleIsNeverReadAsAnId(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	lib, err := OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	song := testaudio.Song(6)
	a, err := DecodeWAV(strings.NewReader(string(testaudio.WAV(song))))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Analyze(a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	imp := func(name, playlist string) {
		t.Helper()
		file := filepath.Join(root, "Set", name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, testaudio.WAV(song), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := lib.Import(ctx, Import{Path: file, Playlist: playlist, Result: res}); err != nil {
			t.Fatal(err)
		}
	}
	files := func(ts []PlaylistTrack) string {
		var out []string
		for _, x := range ts {
			out = append(out, filepath.Base(x.File))
		}
		return strings.Join(out, ",")
	}

	imp("a1.wav", "Alpha")
	var alphaID int64
	if err := db.QueryRow(`SELECT id FROM Playlist WHERE title='Alpha'`).Scan(&alphaID); err != nil {
		t.Fatal(err)
	}
	idText := strconv.FormatInt(alphaID, 10)

	// An id-looking title that no playlist carries is "no such playlist", never Alpha.
	if got, err := lib.PlaylistTracks(ctx, idText); err == nil || !strings.Contains(err.Error(), "no playlist named") || !strings.Contains(err.Error(), "playlist_id") {
		t.Fatalf("title %q (Alpha's id, no such title): got %v, %v", idText, files(got), err)
	}
	if got, err := lib.PlaylistTracks(ctx, "128"); err == nil {
		t.Fatalf("title 128, no such title: got %v", files(got))
	}

	// A playlist whose title is Alpha's id: the title finds it, the id finds Alpha.
	imp("b1.wav", idText)
	imp("c1.wav", "128")
	if got, err := lib.PlaylistTracks(ctx, idText); err != nil || files(got) != "b1.wav" {
		t.Fatalf("title %q: %v, %v; want the playlist of that title (b1.wav)", idText, files(got), err)
	}
	if got, err := lib.PlaylistTracks(ctx, "128"); err != nil || files(got) != "c1.wav" {
		t.Fatalf("title 128: %v, %v; want c1.wav", files(got), err)
	}
	if got, err := lib.PlaylistTracksByID(ctx, alphaID); err != nil || files(got) != "a1.wav" {
		t.Fatalf("id %d: %v, %v; want Alpha's a1.wav", alphaID, files(got), err)
	}
	if got, err := lib.PlaylistTracksByID(ctx, 987654); err == nil || !strings.Contains(err.Error(), "no playlist with id 987654") {
		t.Fatalf("missing id: %v, %v", files(got), err)
	}

	// Title matching is exact apart from letter case and surrounding blanks.
	for _, title := range []string{"alpha", "ALPHA", "  Alpha  "} {
		if got, err := lib.PlaylistTracks(ctx, title); err != nil || files(got) != "a1.wav" {
			t.Fatalf("title %q: %v, %v", title, files(got), err)
		}
	}
	for _, title := range []string{"Alph", "Alpha 2", "lpha", ""} {
		if got, err := lib.PlaylistTracks(ctx, title); err == nil {
			t.Fatalf("title %q matched %v", title, files(got))
		}
	}

	// Two playlists with one title: an error that points to the id, which still picks each.
	imp("d1.wav", "DupOne")
	imp("d2.wav", "DupTwo")
	// Engine allows one title once per folder: the second "Same" sits inside Alpha.
	if _, err := db.Exec(`UPDATE Playlist SET title='Same' WHERE title='DupOne'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE Playlist SET title='Same',parentListId=? WHERE title='DupTwo'`, alphaID); err != nil {
		t.Fatal(err)
	}
	if got, err := lib.PlaylistTracks(ctx, "same"); err == nil || !strings.Contains(err.Error(), "2 playlists") || !strings.Contains(err.Error(), "playlist_id") {
		t.Fatalf("ambiguous title: %v, %v", files(got), err)
	}
	var dupID int64
	if err := db.QueryRow(`SELECT id FROM Playlist WHERE title='Same' ORDER BY id LIMIT 1`).Scan(&dupID); err != nil {
		t.Fatal(err)
	}
	if got, err := lib.PlaylistTracksByID(ctx, dupID); err != nil || files(got) != "d1.wav" {
		t.Fatalf("dup id %d: %v, %v", dupID, files(got), err)
	}
}
