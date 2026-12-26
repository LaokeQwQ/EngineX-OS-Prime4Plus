package webui

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

func padColor(t *testing.T, dbPath string, index int) string {
	t.Helper()
	slots, ok := readHotCuesFromDB(dbPath, 10)
	if !ok {
		t.Fatal("no hot cues in m.db")
	}
	return slots[index].Color
}

// A deck pad rename sends a label and no colour. The server filled the colour in
// from what it had seen before and wrote it, so a colour set on the deck since
// then went back to the old one.
func TestHotCueRenameKeepsTheDecksColour(t *testing.T) {
	ctx := context.Background()
	rename := func(t *testing.T, url, label string) {
		postCue(t, url, map[string]any{"drive": "CUES", "trackId": 10, "index": 0, "label": label})
	}
	deckColour := func(t *testing.T, mediaRoot, dbPath, colour string) {
		held, release, err := enginedb.HoldForEdit(ctx, filepath.Join(mediaRoot, "CUES"))
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		db, err := enginedb.OpenLibraryRW(held, filepath.Join(mediaRoot, "CUES"), "")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := enginedb.SetQuickCue(held, db, 10, 0, "Intro", colour, nil); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("colour changed after an earlier console edit", func(t *testing.T) {
		mediaRoot, dbPath, _ := hotCueLibrary(t)
		srv := httptest.NewServer(New(Config{AccessToken: "t", MediaRoot: mediaRoot, UIDir: t.TempDir(), StateDir: t.TempDir()}, nil))
		defer srv.Close()
		postCue(t, srv.URL, map[string]any{"drive": "CUES", "trackId": 10, "index": 0, "label": "Intro", "color": "#E53935"})
		deckColour(t, mediaRoot, dbPath, "#1E88E5")
		rename(t, srv.URL, "Verse")
		if got := padColor(t, dbPath, 0); got != "#1E88E5" {
			t.Fatalf("pad colour after a rename: %s, want the deck's #1E88E5", got)
		}
	})

	t.Run("colour changed while the rename waits", func(t *testing.T) {
		mediaRoot, dbPath, _ := hotCueLibrary(t)
		deckColour(t, mediaRoot, dbPath, "#E53935")
		f, err := os.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		engine := exec.Command("sleep", "60")
		engine.ExtraFiles = []*os.File{f}
		if err := engine.Start(); err != nil {
			t.Fatal(err)
		}
		f.Close()
		defer func() { engine.Process.Kill(); engine.Wait() }()
		srv := httptest.NewServer(New(Config{AccessToken: "t", MediaRoot: mediaRoot, UIDir: t.TempDir(), StateDir: t.TempDir()}, nil))
		defer srv.Close()
		rename(t, srv.URL, "Verse")
		deckColour(t, mediaRoot, dbPath, "#1E88E5") // Engine's own write
		engine.Process.Kill()
		engine.Wait()
		if n, err := enginedb.ApplyPending(ctx, filepath.Join(mediaRoot, "CUES")); err != nil || n != 1 {
			t.Fatalf("apply: %d %v", n, err)
		}
		slots, _ := readHotCuesFromDB(dbPath, 10)
		if slots[0].Color != "#1E88E5" || slots[0].Label != "Verse" {
			t.Fatalf("applied rename: %+v, want label Verse with the deck's #1E88E5", slots[0])
		}
	})
}
