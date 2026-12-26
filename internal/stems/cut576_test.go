package stems

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// #576: up to 5.4.0.5 r4 a song of up to a minute that a computer made got silent Stems after three seconds and counted as made.
// Nobody can tell from the list which songs these are, so the list has to say it.
func TestTheListFindsStemsThatEndAfterAFewSeconds_576(t *testing.T) {
	const own = "11111111-1111-1111-1111-111111111111"
	lan := RenderReceipt{Engine: EngineHTDemucs, Backend: EngineHTDemucs, Model: EngineHTDemucs, Target: "lan", Host: "studio"}
	songs := []struct {
		what          string
		seconds, size int64
		made          *RenderReceipt
		cut           bool
	}{
		{"three seconds of sound in a minute", 60, 330_000, &lan, true},
		{"a whole minute", 60, 4_830_000, &lan, false},
		{"a whole song of 20 s", 20, 1_610_000, &lan, false},
		{"a quiet song", 200, 6_000_000, &lan, false},
		{"made by the deck's own Engine", 60, 330_000, nil, false},
		{"made by the deck after the computer went away", 60, 330_000, &RenderReceipt{Engine: EngineHPSS, Target: "local", Fallback: true}, false},
		{"a jingle", 3, 20_000, &lan, false},
		{"a song without a length", 0, 330_000, &lan, false},
	}
	for _, length := range []string{", length INTEGER", ""} {
		lib := t.TempDir()
		for _, d := range []string{"Stems", "Database2"} {
			if err := os.Mkdir(filepath.Join(lib, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		db, err := sql.Open("sqlite", filepath.Join(lib, "Database2", "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.Exec(q, args...); err != nil {
				t.Fatal(err)
			}
		}
		exec(`CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)`)
		exec(`INSERT INTO Information VALUES(1, ?)`, own)
		exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, title TEXT, artist TEXT, album TEXT, originTrackId INTEGER, originDatabaseUuid TEXT` + length + `)`)
		now := time.Now().Add(-time.Hour)
		var receipts []RenderReceipt
		for i, s := range songs {
			name := fmt.Sprintf("%d %s", i+1, own)
			exec(`INSERT INTO Track(id, path, filename, title, originTrackId, originDatabaseUuid) VALUES(?, 'x.mp3', 'x.mp3', ?, ?, ?)`, i+1, s.what, i+1, own)
			if length != "" && s.seconds > 0 {
				exec(`UPDATE Track SET length = ? WHERE id = ?`, s.seconds, i+1)
			}
			file, at := filepath.Join(lib, "Stems", name+".stems"), now.Add(time.Duration(i)*time.Minute)
			if err := os.WriteFile(file, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(file, s.size); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(file, at, at); err != nil {
				t.Fatal(err)
			}
			if s.made != nil {
				r := *s.made
				r.Identifier, r.CompletedAt, r.FileSize, r.FileMTime = filepath.Join(lib, name), at.Unix(), s.size, at.Unix()
				receipts = append(receipts, r)
			}
		}
		db.Close()
		files, err := ScanLibrary(context.Background(), ScanOptions{LibraryRoot: lib, Receipts: receipts})
		if err != nil || len(files) != len(songs) {
			t.Fatalf("%d files, %v", len(files), err)
		}
		for _, f := range files {
			if s := songs[f.TrackID-1]; f.Cut != (s.cut && length != "") {
				t.Errorf("%s (length known: %v): cut = %v, made by %s", s.what, length != "", f.Cut, f.Engine)
			}
		}
	}
}
