package webui

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// deckSticks makes drives under one media root and posts a deck's metadata edit.
func deckSticks(t *testing.T, sticks map[string]string) (post func(id int, net, genre string) int, genres func(drive string) string, data string) {
	t.Helper()
	media := t.TempDir()
	data = t.TempDir()
	old := shadowDataRoot
	shadowDataRoot = data
	t.Cleanup(func() { shadowDataRoot = old })
	dbs := map[string]*sql.DB{}
	for drive, rows := range sticks {
		dir := filepath.Join(media, drive, "Engine Library", "Database2")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, genre TEXT DEFAULT '', comment TEXT, label TEXT, isMetadataOfPackedTrackChanged BOOLEAN);
			INSERT INTO Track (id,path,filename) VALUES ` + rows); err != nil {
			t.Fatal(err)
		}
		dbs[drive] = db
	}
	s := New(Config{MediaRoot: media, StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	t.Cleanup(func() { s.Close() })
	post = func(id int, net, genre string) int {
		body := `{"drive":"","trackId":` + strconv.Itoa(id) + `,"trackNetworkPath":"` + net + `","genre":"` + genre + `"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/enginex/track-metadata", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code
	}
	// "id:genre" of the edited rows.
	genres = func(drive string) string {
		var out sql.NullString
		if err := dbs[drive].QueryRow(`SELECT group_concat(id||':'||genre) FROM (SELECT id,genre FROM Track WHERE genre<>'' ORDER BY id)`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out.String
	}
	return post, genres, data
}

const deckUnit = "net://849032fe-0000-4000-8000-000000000001/"

// The internal library is mounted as az01-internal and named "<product> (Internal)" by Engine.
func TestDeckEditOfTheInternalLibrary(t *testing.T) {
	post, genres, data := deckSticks(t, map[string]string{
		"az01-internal": `(7,'Music/song.mp3','song.mp3'), (8,'Music/both.mp3','both.mp3')`,
		"STICK":         `(7,'../Music/other.mp3','other.mp3'), (8,'../Engine Library/Music/both.mp3','both.mp3')`,
	})
	const vol = deckUnit + "PRIME 4 (Internal)/Engine Library/"
	if code := post(7, vol+"Music/song.mp3", "House"); code != http.StatusOK || genres("az01-internal") != "7:House" || genres("STICK") != "" {
		t.Fatalf("HTTP %d, internal %q stick %q", code, genres("az01-internal"), genres("STICK"))
	}
	if code := post(8, vol+"Music/both.mp3", "Disco"); code == http.StatusOK {
		t.Errorf("a path two drives hold was written: internal %q stick %q", genres("az01-internal"), genres("STICK"))
	}
	// A file of that path on /data is another file.
	writeFile(t, filepath.Join(data, "Engine Library", "Music", "song.mp3"))
	if code := post(7, vol+"Music/song.mp3", "Funk"); code == http.StatusOK || genres("az01-internal") != "7:House" {
		t.Errorf("another file of that path on /data: HTTP %d, internal %q", code, genres("az01-internal"))
	}
}

// A volume that is a mounted drive's name never reaches another drive's row.
func TestDeckEditStaysOnTheNamedDrive(t *testing.T) {
	post, genres, _ := deckSticks(t, map[string]string{
		"A_STICK": `(7,'../Music/song.mp3','song.mp3')`,
		"B_STICK": `(3,'../Music/other.mp3','other.mp3')`,
	})
	if code := post(7, deckUnit+"B_STICK (USB 2)/Music/song.mp3", "House"); code == http.StatusOK || genres("A_STICK") != "" {
		t.Errorf("HTTP %d, A %q: the deck named B_STICK", code, genres("A_STICK"))
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Engine can name a volume by an identifier instead of the mount's name; the path then has to
// point at one file only.
func TestDeckEditUnderAVolumeIdentifier(t *testing.T) {
	post, genres, data := deckSticks(t, map[string]string{
		"A_STICK": `(3,'../Music/song.mp3','song.mp3'), (7,'../Music/other.mp3','other.mp3'), (8,'../Music/twice.mp3','twice.mp3')`,
		"B_STICK": `(7,'../Music/song.mp3','song.mp3'), (8,'../Music/twice.mp3','twice.mp3')`,
	})
	const vol = deckUnit + "c54d975471d04323/"
	if code := post(7, vol+"Music/song.mp3", "House"); code != http.StatusOK || genres("B_STICK") != "7:House" || genres("A_STICK") != "" {
		t.Fatalf("one stick holds the path: HTTP %d, A %q B %q", code, genres("A_STICK"), genres("B_STICK"))
	}
	if code := post(8, vol+"Music/twice.mp3", "Disco"); code == http.StatusOK {
		t.Errorf("a path two sticks hold was written: A %q B %q", genres("A_STICK"), genres("B_STICK"))
	}
	writeFile(t, filepath.Join(data, "Music", "song.mp3"))
	if code := post(7, vol+"Music/song.mp3", "Funk"); code == http.StatusOK || genres("B_STICK") != "7:House" {
		t.Errorf("the deck's own storage holds the path too: HTTP %d, B %q", code, genres("B_STICK"))
	}
}

// Another unit's volume is not this deck's, though a copy of the drive holds the same path.
func TestDeckEditOfALinkedUnitsTrack(t *testing.T) {
	media := t.TempDir()
	dir := filepath.Join(media, "COPY", "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, genre TEXT DEFAULT '', comment TEXT, label TEXT);
		INSERT INTO Track (id,path,filename) VALUES (7,'../Music/song.mp3','song.mp3')`); err != nil {
		t.Fatal(err)
	}
	s := New(Config{MediaRoot: media, StateDir: t.TempDir(), UIDir: t.TempDir(), LinkUUID: "849032fe-0000-4000-8000-000000000001"}, nil)
	defer s.Close()
	post := func(unit string) int {
		req := httptest.NewRequest(http.MethodPost, "/v1/enginex/track-metadata",
			strings.NewReader(`{"trackId":7,"trackNetworkPath":"net://`+unit+`/KDATA (USB 1)/Music/song.mp3","genre":"House"}`))
		req.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code
	}
	if code := post("11111111-0000-4000-8000-000000000002"); code == http.StatusOK {
		t.Errorf("another unit's track written to the copy here")
	}
	if code := post("849032fe-0000-4000-8000-000000000001"); code != http.StatusOK {
		t.Errorf("own track under another volume name: HTTP %d", code)
	}
}

// Without a TrackId the file name alone picked the row: the first drive with a namesake, or the
// newest namesake in another folder.
func TestDeckEditWithoutATrackIdFollowsThePath(t *testing.T) {
	post, genres, _ := deckSticks(t, map[string]string{
		"A_STICK": `(3,'../Music/song.mp3','song.mp3')`,
		"B_STICK": `(4,'../Music/song.mp3','song.mp3'), (5,'../Sets/song.mp3','song.mp3')`,
	})
	if code := post(0, deckUnit+"B_STICK (USB 2)/Music/song.mp3", "House"); code != http.StatusOK || genres("B_STICK") != "4:House" || genres("A_STICK") != "" {
		t.Fatalf("HTTP %d, A %q B %q, want B row 4 alone", code, genres("A_STICK"), genres("B_STICK"))
	}
	if code := post(0, deckUnit+"B_STICK (USB 2)/Other/song.mp3", "Disco"); code == http.StatusOK || genres("B_STICK") != "4:House" || genres("A_STICK") != "" {
		t.Errorf("a file the libraries do not list: HTTP %d, A %q B %q", code, genres("A_STICK"), genres("B_STICK"))
	}
}

// The same with the drive named by a file path.
func TestFindTrackIDFollowsThePathOnOneDrive(t *testing.T) {
	dir := t.TempDir()
	dbDir := filepath.Join(dir, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Row 3 is stored decomposed, as macOS writes names.
	if _, err = db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, filename TEXT, path TEXT);
		INSERT INTO Track VALUES (1,'01.mp3','../Music/A/01.mp3'), (2,'01.mp3','../Music/B/01.mp3'), (3,?,?)`,
		"Cafe\u0301.mp3", "../Music/Cafe\u0301.mp3"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int64{
		"file:///media/USB/Music/A/01.mp3":                   1,
		"/media/USB/Music/B/01.mp3?databaseUuid=x&trackId=9": 2,
		"file:///media/USB/Music/Caf%C3%A9.mp3":              3,
		"file:///media/USB/Music/C/01.mp3":                   0, // not listed
		"01.mp3":                                             0, // two files of that name
		"net://unit/USB/Music/A/01.mp3":                      1,
		"net://unit/USB (USB 1)/Music/Caf\u00e9.mp3":         3,
	} {
		id, err := findTrackID(t.Context(), dir, name, "")
		if id != want || (err == nil) != (want != 0) {
			t.Errorf("%s: row %d (%v), want %d", name, id, err, want)
		}
	}
}

// An edit made at once on a library without the Sync Manager column was refused (#521).
func TestDeckEditOnALibraryWithoutTheSyncColumn(t *testing.T) {
	media := t.TempDir()
	dir := filepath.Join(media, "OLD", "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, genre TEXT, comment TEXT, label TEXT);
		INSERT INTO Track (id,path,filename) VALUES (1,'../Music/a.mp3','a.mp3')`); err != nil {
		t.Fatal(err)
	}
	s := New(Config{MediaRoot: media, StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/enginex/track-metadata", strings.NewReader(`{"drive":"OLD","trackId":1,"genre":"House"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	var genre sql.NullString
	if err := db.QueryRow(`SELECT genre FROM Track WHERE id=1`).Scan(&genre); w.Code != http.StatusOK || err != nil || genre.String != "House" {
		t.Fatalf("HTTP %d %s, genre %q %v", w.Code, w.Body.String(), genre.String, err)
	}
}
