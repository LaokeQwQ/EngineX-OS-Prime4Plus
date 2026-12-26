package webui

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The deck names a local track net://<uuid>/<volume>/<path>, so it sends no
// drive. The server then took the first drive with any file of that name and
// wrote the deck's TrackId there: another song on another stick.
func TestDeckEditGoesToTheDriveThatHoldsTheTrack(t *testing.T) {
	media := t.TempDir()
	// Both sticks have the song; the deck's (B_STICK) calls it 7, where the other has another song.
	library := func(drive string, rows string) *sql.DB {
		dir := filepath.Join(media, drive, "Engine Library", "Database2")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, uri TEXT, genre TEXT, comment TEXT, label TEXT, isMetadataOfPackedTrackChanged BOOLEAN);
			INSERT INTO Track (id,path,filename,genre) VALUES ` + rows); err != nil {
			t.Fatal(err)
		}
		return db
	}
	a := library("A_STICK", `(3,'../Music/song.mp3','song.mp3',''), (7,'../Music/other.mp3','other.mp3','')`)
	b := library("B_STICK", `(7,'../Music/song.mp3','song.mp3','')`)
	s := New(Config{MediaRoot: media, StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	post := func(net, genre string) int {
		req := httptest.NewRequest(http.MethodPost, "/v1/enginex/track-metadata",
			strings.NewReader(`{"drive":"","trackId":7,"trackNetworkPath":"`+net+`","genre":"`+genre+`"}`))
		req.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code
	}
	genre := func(db *sql.DB, id int) (g string) {
		if err := db.QueryRow(`SELECT genre FROM Track WHERE id=?`, id).Scan(&g); err != nil {
			t.Fatal(err)
		}
		return g
	}
	untouched := func() {
		t.Helper()
		if genre(a, 3) != "" || genre(a, 7) != "" {
			t.Fatalf("the other stick was written: track 3 %q, track 7 %q", genre(a, 3), genre(a, 7))
		}
	}

	const unit = "net://849032fe-0000-4000-8000-000000000001/"
	if code := post(unit+"B_STICK/Music/song.mp3", "House"); code != http.StatusOK {
		t.Errorf("edit of the deck's track: HTTP %d", code)
	}
	untouched()
	if got := genre(b, 7); got != "House" {
		t.Errorf("deck's track genre = %q, want House", got)
	}
	// A track of the internal drive with a namesake on a stick: no stick is written.
	if code := post(unit+"(Unknown)/Music/song.mp3", "Techno"); code == http.StatusOK {
		t.Errorf("edit of an internal track accepted for a stick")
	}
	untouched()
	if got := genre(b, 7); got != "House" {
		t.Errorf("internal track's genre reached a stick: %q", got)
	}
	// The volume is named with a suffix the mount folder does not have.
	if code := post(unit+"B_STICK%20(1)/Music/song.mp3", "Disco"); code != http.StatusOK || genre(b, 7) != "Disco" {
		t.Errorf("edit under a suffixed volume name: HTTP %d, genre %q", code, genre(b, 7))
	}
	untouched()
}
