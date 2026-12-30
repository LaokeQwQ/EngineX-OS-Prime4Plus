package webui

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// #592: a row of the Folder view is no library's row. The screen asks for the file, and the answer is its row in the
// library of its drive, with what the screen needs to name it to Engine: the library's uuid, the origin its Stems file
// is named after, and whether that file is there.
func TestStemsTrackIDAnswersFromTheLibraryOfTheFilesDrive(t *testing.T) {
	data, media := t.TempDir(), t.TempDir()
	shadowDataRoot = data
	defer func() { shadowDataRoot = "/data" }()
	lib := filepath.Join(media, "CARD/Engine Library")
	for _, dir := range []string{filepath.Join(lib, "Database2"), filepath.Join(lib, "Stems"), filepath.Join(media, "CARD/Music"), filepath.Join(media, "BARE/Music")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(lib, "Database2/m.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE Information (uuid TEXT)`,
		`INSERT INTO Information VALUES ('C7ED0ECB-1412-4B5A-B106-7B4214EA4B0C')`,
		`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, originTrackId INTEGER, originDatabaseUuid TEXT)`,
		`INSERT INTO Track VALUES (8, '../Music/#2 100% new Ü.wav', '#2 100% new Ü.wav', 8, 'c7ed0ecb-1412-4b5a-b106-7b4214ea4b0c'),
			(9, '../Music/export.wav', 'export.wav', 88, '49870D09-176C-405C-93E8-CB253C5EBAA9')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	srv := httptest.NewServer(New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), MediaRoot: media}, nil))
	defer srv.Close()
	ask := func(file string) (got stemsLibraryRow) {
		t.Helper()
		tidalGet(t, srv.URL, "/v1/enginex/stems/track-id?path="+url.QueryEscape(filepath.Join(media, file)), 200, &got)
		got.Full = false // the free space of the host that runs the test
		return got
	}
	const uuid = "c7ed0ecb-1412-4b5a-b106-7b4214ea4b0c"
	// "drive": the number is that of a drive's library, not Engine's id of the song.
	if got, want := ask("CARD/Music/#2 100% new Ü.wav"), (stemsLibraryRow{TrackID: 8, UUID: uuid, Drive: true}); got != want {
		t.Fatalf("a song of the card: %+v, want %+v", got, want)
	}
	if err := os.WriteFile(filepath.Join(lib, "Stems/8 "+uuid+".stems"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ask("CARD/Music/#2 100% new Ü.wav"); !got.Stems {
		t.Fatalf("its Stems are not seen: %+v", got)
	}
	// Keep new Stems in: EngineX folder (#545).
	ours := filepath.Join(lib, ".enginex/stems")
	if err := os.MkdirAll(ours, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(lib, "Stems/8 "+uuid+".stems"), filepath.Join(ours, "8 "+uuid+".stems")); err != nil {
		t.Fatal(err)
	}
	if got := ask("CARD/Music/#2 100% new Ü.wav"); !got.Stems {
		t.Fatalf("its Stems in the EngineX folder are not seen: %+v", got)
	}
	// An Engine DJ Desktop export: named by its origin, and so is its Stems file.
	if got, want := ask("CARD/Music/export.wav"), (stemsLibraryRow{TrackID: 9, UUID: uuid, Origin: "88 49870d09-176c-405c-93e8-cb253c5ebaa9", Drive: true}); got != want {
		t.Fatalf("an exported song: %+v, want %+v", got, want)
	}
	// Not in the library yet, and a drive that has no library yet: nothing found, no error.
	for _, file := range []string{"CARD/Music/new.wav", "BARE/Music/new.wav"} {
		if got := ask(file); got != (stemsLibraryRow{Drive: true}) {
			t.Fatalf("%s: %+v, want nothing", file, got)
		}
	}
}

// A streamed song's download kept on an SD card: Engine imports it into the card's library and its Stems lie there. The
// streamed Stems list and the swap to the stemmed copy ask whether it has them.
func TestStemsOfADownloadKeptOnACardAreSeen(t *testing.T) {
	data, media := t.TempDir(), t.TempDir()
	shadowDataRoot = data
	defer func() { shadowDataRoot = "/data" }()
	lib := filepath.Join(media, "enginex-sd-cache/Engine Library")
	stream := filepath.Join(media, "enginex-sd-cache/Music/Stream/Stems/a")
	for _, dir := range []string{filepath.Join(lib, "Database2"), filepath.Join(lib, "Stems"), stream} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(lib, "Database2/m.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE Information (uuid TEXT)`,
		`INSERT INTO Information VALUES ('c7ed0ecb-1412-4b5a-b106-7b4214ea4b0c')`,
		`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT)`,
		`INSERT INTO Track VALUES (1, '../Music/Stream/Stems/a/one.flac', 'one.flac'), (2, '../Music/Stream/Stems/a/two.flac', 'two.flac')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	// The unit's own library, as every deck has one: it knows nothing of the card's files.
	own := filepath.Join(data, "AppDataUser/AIR Music Technology/Engine/Engine Library/Database2")
	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}
	unit, err := sql.Open("sqlite", filepath.Join(own, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unit.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT)`); err != nil {
		t.Fatal(err)
	}
	unit.Close()
	if err := os.WriteFile(filepath.Join(lib, "Stems/1 c7ed0ecb-1412-4b5a-b106-7b4214ea4b0c.stems"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), MediaRoot: media}, nil)
	one, two, three := filepath.Join(stream, "one.flac"), filepath.Join(stream, "two.flac"), filepath.Join(stream, "three.flac")
	ctx := context.Background()
	if !s.stemsReadyAt(ctx, one) || s.stemsReadyAt(ctx, two) || s.stemsReadyAt(ctx, three) {
		t.Fatalf("ready: %v %v %v, want true false false", s.stemsReadyAt(ctx, one), s.stemsReadyAt(ctx, two), s.stemsReadyAt(ctx, three))
	}
	// A file that is in no library counts as done, as on the unit.
	if got := s.stemsPendingAt(ctx, []string{one, two, three}); got[one] || !got[two] || got[three] {
		t.Fatalf("pending: %v, want the second only", got)
	}
}

// Discussion 554: the song on a deck. Engine names it by the unit, the drive and the path below it; a real unit writes the socket behind the drive's name.
func TestStemsTrackIDOfTheSongOnADeck(t *testing.T) {
	data, media := t.TempDir(), t.TempDir()
	shadowDataRoot = data
	defer func() { shadowDataRoot = "/data" }()
	const own, other = "4f0f6d3e-1111-4a4a-8b8b-000000000001", "4f0f6d3e-2222-4a4a-8b8b-000000000002"
	const card, unit = "c7ed0ecb-1412-4b5a-b106-7b4214ea4b0c", "0d5b9a3c-6a51-4f2e-9e0f-5a7f1e5b2c11"
	library := func(lib, uuid string, id int, file, stored string) {
		t.Helper()
		for _, dir := range []string{filepath.Join(lib, "Database2"), filepath.Join(lib, "Stems"), filepath.Dir(file)} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(file, []byte("song"), 0o644); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", filepath.Join(lib, "Database2/m.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, q := range []string{
			`CREATE TABLE Information (uuid TEXT)`,
			`INSERT INTO Information VALUES ('` + uuid + `')`,
			`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, originTrackId INTEGER, originDatabaseUuid TEXT)`,
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.Exec(`INSERT INTO Track VALUES (?, ?, ?, NULL, NULL)`, id, stored, filepath.Base(file)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lib, "Stems", fmt.Sprintf("%d %s.stems", id, uuid)), []byte("stems"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	library(filepath.Join(media, "KDATA/Engine Library"), card, 8, filepath.Join(media, "KDATA/Contents/A/one 100% Ü.mp3"), "../Contents/A/one 100% Ü.mp3")
	library(filepath.Join(data, "AppDataUser/AIR Music Technology/Engine/Engine Library"), unit, 21,
		filepath.Join(data, "enginex/Stream/Stems/k/Artist - Song.flac"), "../../../../enginex/Stream/Stems/k/Artist - Song.flac")
	srv := httptest.NewServer(New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), MediaRoot: media, LinkUUID: own}, nil))
	defer srv.Close()
	ask := func(net string, status int) (got stemsLibraryRow) {
		t.Helper()
		var into any = &got
		if status != 200 {
			into = nil
		}
		tidalGet(t, srv.URL, "/v1/enginex/stems/track-id?net="+url.QueryEscape(net), status, into)
		got.Full = false // the free space of the host that runs the test
		return got
	}
	want := stemsLibraryRow{TrackID: 8, UUID: card, Stems: true, Drive: true}
	for _, volume := range []string{"KDATA", "KDATA (USB 2)", "KDATA (SD)"} {
		if got := ask("net://"+own+"/"+volume+"/Contents/A/one 100% Ü.mp3", 200); got != want {
			t.Errorf("%s: %+v, want %+v", volume, got, want)
		}
	}
	// The copy that EngineX keeps of a streamed song lies on the unit.
	if got, want := ask("net://"+own+"/(Unknown)/enginex/Stream/Stems/k/Artist - Song.flac", 200), (stemsLibraryRow{TrackID: 21, UUID: unit, Stems: true}); got != want {
		t.Errorf("a song of the unit's own library: %+v, want %+v", got, want)
	}
	// Two players with a copy of the same stick: what made the other one's Stems is not known here.
	ask("net://"+other+"/KDATA (USB 2)/Contents/A/one 100% Ü.mp3", 404)
	ask("net://"+own+"/KDATA (USB 2)/Contents/A/two.mp3", 404)
	ask("net://"+own+"/KDATA/../../etc/passwd", 404)
	ask("streaming://TIDAL/Track/5", 404)
	// Two drives with that file, and none with the name: nobody can say which one the deck has.
	library(filepath.Join(media, "OTHER/Engine Library"), "11111111-1412-4b5a-b106-7b4214ea4b0c", 3, filepath.Join(media, "OTHER/Contents/A/one 100% Ü.mp3"), "../Contents/A/one 100% Ü.mp3")
	ask("net://"+own+"/0c5a (USB 1)/Contents/A/one 100% Ü.mp3", 404)
	if got := ask("net://"+own+"/KDATA/Contents/A/one 100% Ü.mp3", 200); got != want {
		t.Errorf("the drive that has the name: %+v, want %+v", got, want)
	}
}
