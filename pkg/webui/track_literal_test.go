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

func TestTrackMetadataLiteralFileName(t *testing.T) {
	media := t.TempDir()
	dir := filepath.Join(media, "USB", "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, genre TEXT, comment TEXT, label TEXT, isMetadataOfPackedTrackChanged BOOLEAN DEFAULT 0);
 INSERT INTO Track VALUES
 (1,'../Music/set_100%.mp3','set_100%.mp3','','','',0),
 (2,'../Music/setX100b.mp3','setX100b.mp3','','','',0),
 (3,'../Music/other-set_100%.mp3','other-set_100%.mp3','','','',0)`); err != nil {
		t.Fatal(err)
	}
	ui := New(Config{MediaRoot: media, StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer ui.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/enginex/track-metadata", strings.NewReader(`{"drive":"USB","trackUri":"file:///media/USB/Music/set_100%25.mp3","genre":"House"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	ui.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	var ids string
	if err := db.QueryRow("SELECT group_concat(id) FROM Track WHERE genre = 'House'").Scan(&ids); err != nil {
		t.Fatal(err)
	}
	if ids != "1" {
		t.Fatalf("edit reached track %s, want literal name at 1", ids)
	}
}

func TestTrackMetadataUnderscoreIsNotAWildcard(t *testing.T) {
	dir := t.TempDir()
	dbDir := filepath.Join(dir, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, filename TEXT, path TEXT);
 INSERT INTO Track VALUES (1,'set_1.mp3','../Music/set_1.mp3'), (2,'setX1.mp3','../Music/setX1.mp3')`); err != nil {
		t.Fatal(err)
	}
	id, err := findTrackID(t.Context(), dir, "file:///media/USB/Music/set_1.mp3", "")
	if id != 1 || err != nil {
		t.Fatalf("edit targets track %d (%v); want track 1, not the similarly named track 2", id, err)
	}
}
