package webui

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/dbhealer"
)

// The arrangement the edisksd hook makes of a rekordbox drive it mounted read-only: the drive is
// read-only and its Engine Library is a writable one on the deck. "Always read-only" must keep
// comments there, where the pad cues are, and still refuse what would reach a drive.
func TestHotCueCommentsOnAReadOnlyDriveWithItsLibraryOnTheDeck(t *testing.T) {
	mediaRoot, deck := t.TempDir(), t.TempDir()
	bind := func(source, target string, readOnly bool) {
		t.Helper()
		if err := syscall.Mount(source, target, "", syscall.MS_BIND, ""); err != nil {
			t.Skipf("bind mounts need root: %v", err)
		}
		t.Cleanup(func() { _ = syscall.Unmount(target, syscall.MNT_DETACH) })
		// systemd shares its mounts: without this the deck's library, mounted on the drive, would show on the card as well.
		if err := syscall.Mount("", target, "", syscall.MS_PRIVATE, ""); err != nil {
			t.Fatalf("private mount: %v", err)
		}
		if readOnly {
			if err := syscall.Mount("", target, "", syscall.MS_BIND|syscall.MS_REMOUNT|syscall.MS_RDONLY, ""); err != nil {
				t.Skipf("read-only remount: %v", err)
			}
		}
	}
	var cues bytes.Buffer // eight empty hot cues, as a library row has them
	_ = binaryWriteBigEndian(&cues, uint64(8))
	for range 8 {
		cues.WriteByte(0)
		_ = binaryWriteBigEndian(&cues, -1.0)
		cues.Write([]byte{0, 0, 0, 0})
	}
	library := func(dir string) {
		t.Helper()
		db2 := filepath.Join(dir, "Database2")
		if err := os.MkdirAll(db2, 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", filepath.Join(db2, "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`
			CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT);
			INSERT INTO Track VALUES (10, 'Music/Test.mp3', 'Test.mp3');
			CREATE TABLE PerformanceData (trackId INTEGER PRIMARY KEY, quickCues BLOB);
		`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO PerformanceData VALUES (10, ?)", dbhealer.EncodeQCompress(cues.Bytes())); err != nil {
			t.Fatal(err)
		}
	}
	// drive mounts a read-only drive at /media/<name>; onDeck puts a writable library over its own.
	drive := func(name string, onDeck string) (card string) {
		t.Helper()
		card = t.TempDir()
		library(filepath.Join(card, "Engine Library"))
		target := filepath.Join(mediaRoot, name)
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal(err)
		}
		bind(card, target, true)
		if onDeck != "" {
			bind(onDeck, filepath.Join(target, "Engine Library"), false)
		}
		return card
	}
	library(deck)
	rekordbox := drive("REKORDBOX", deck)
	drive("ENGINEDJ", "")
	cardDB := filepath.Join(rekordbox, "Engine Library", "Database2", "m.db")
	before, err := os.ReadFile(cardDB)
	if err != nil {
		t.Fatal(err)
	}

	uiDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("read_only_media=always\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ui := New(Config{AccessToken: "test-token", MediaRoot: mediaRoot, UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer ui.Close()
	srv := httptest.NewServer(ui)
	defer srv.Close()
	post := func(drive string) (int, string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"drive": drive, "trackId": 10, "index": 0, "label": "Drop", "color": "#E53935"})
		resp, err := srv.Client().Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		said, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(said)
	}

	if code, said := post("REKORDBOX"); code != 200 {
		t.Fatalf("read-only drive with its library on the deck: status %d, want 200: %s", code, said)
	}
	if _, err := os.Stat(filepath.Join(deck, "Database2", "enginex_hotcues.json")); err != nil {
		t.Fatalf("the comment is not in the deck's library: %v", err)
	}
	if slots, ok := readHotCuesFromDB(filepath.Join(deck, "Database2", "m.db"), 10); !ok || slots[0].Label != "Drop" {
		t.Fatalf("the deck's library has cues %+v", slots)
	}
	if entries, err := os.ReadDir(filepath.Join(rekordbox, "Engine Library", "Database2")); err != nil || len(entries) != 1 {
		t.Fatalf("the drive changed: %v %v", entries, err)
	}
	if after, err := os.ReadFile(cardDB); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("the drive's library changed: %v", err)
	}
	if code, _ := post("ENGINEDJ"); code != 403 {
		t.Fatalf("read-only drive with its own library: status %d, want 403", code)
	}
}
