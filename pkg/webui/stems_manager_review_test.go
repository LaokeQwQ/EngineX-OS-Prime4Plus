package webui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An expired running request carries a reason code, never English text.
func TestStemsManagerExpiredRunningReasonIsCode(t *testing.T) {
	g := newSMRig(t)
	g.post(t, `{"action":"delete","items":[{"libraryUuid":"`+smUSBUUID+`","trackId":1}]}`)
	g.do(smReq("GET", "/v1/enginex/stems/requests/next", "", ""))
	g.s.stemsMgr.mu.Lock()
	g.s.stemsMgr.reqs[0].At = time.Now().Add(-2 * stemsRunningDeadline).Unix()
	g.s.stemsMgr.mu.Unlock()
	g.s.stemsMgr.mu.Lock()
	g.s.stemsMgr.expireRunning(time.Now())
	r := g.s.stemsMgr.reqs[0]
	g.s.stemsMgr.mu.Unlock()
	if r.Status != "failed" || r.Reason != "no_answer" {
		t.Fatalf("expired request = %+v, want failed/no_answer", r)
	}
}

// Two listed libraries with one Information.uuid (a copied stick): both rows
// stay visible, neither is actionable, and the POST path refuses them.
func TestStemsManagerTwinLibrariesAreNotActionable(t *testing.T) {
	media, state := t.TempDir(), t.TempDir()
	const u = "aaaaaaaa-1111-2222-3333-444444444444"
	row := fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid) VALUES (7, '../Music/A.flac', 'A.flac', 'Twin Song', 'Artist', '', 7, '%s')`, u)
	a := smDrive(t, media, "STICK_A", u, row)
	b := smDrive(t, media, "STICK_B", u, row)
	for _, d := range []string{a, b} {
		if err := os.WriteFile(filepath.Join(d, "7 "+u+".stems"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Config{AccessToken: smToken, MediaRoot: media, StateDir: state, UIDir: t.TempDir()}, nil)
	defer s.Close()
	g := &smRig{s: s, media: media, state: state}
	files := g.files(t, "")
	if len(files) != 2 {
		t.Fatalf("both twin rows must stay visible, got %d", len(files))
	}
	for k, f := range files {
		if f.Renderable || f.BlockedReason != "twin_library" {
			t.Fatalf("%s: renderable=%v blockedReason=%q, want false/twin_library", k, f.Renderable, f.BlockedReason)
		}
	}
	code, r := g.post(t, `{"action":"delete","items":[{"libraryUuid":"`+u+`","trackId":7}]}`)
	if code != 200 || len(r.Queued) != 0 || len(r.Rejected) != 1 {
		t.Fatalf("POST for a twin identity = %d %+v, want rejected", code, r)
	}
}

// A twin mounted without any Stems file lists no row, but the deck can still
// resolve (UUID, track id) to it: the other library's rows must not be actionable.
func TestStemsManagerTwinLibraryWithoutStemsStillBlocks(t *testing.T) {
	g := newSMRig(t)
	smDrive(t, g.media, "EMPTY_CLONE", smUSBUUID, `INSERT INTO Track(id,path,filename,title) VALUES (1,'Music/Other.flac','Other.flac','Other song')`)
	n := 0
	for k, f := range g.files(t, "") {
		if f.LibraryUUID != smUSBUUID {
			continue
		}
		n++
		if f.Renderable || f.BlockedReason != "twin_library" {
			t.Fatalf("%s: renderable=%v blockedReason=%q, want false/twin_library", k, f.Renderable, f.BlockedReason)
		}
	}
	if n == 0 {
		t.Fatal("the fixture's rows must stay visible")
	}
	code, r := g.post(t, `{"action":"delete","items":[{"libraryUuid":"`+smUSBUUID+`","trackId":2}]}`)
	if code != 200 || len(r.Queued) != 0 || len(r.Rejected) != 1 {
		t.Fatalf("POST for a twin identity = %d %+v, want rejected", code, r)
	}
}

// Libraries with different UUIDs stay actionable (the fixture has two libraries).
func TestStemsManagerDistinctLibrariesStayActionable(t *testing.T) {
	g := newSMRig(t)
	for k, f := range g.files(t, "") {
		if !f.Renderable || f.BlockedReason != "" {
			t.Fatalf("%s: renderable=%v blockedReason=%q", k, f.Renderable, f.BlockedReason)
		}
	}
}

// A cloned library with diverged contents: same identity on two mounts, no action.
func TestStemsManagerClonedLibraryIsNotActionable(t *testing.T) {
	g := newSMRig(t)
	mirror := smDrive(t, g.media, "MIRROR", smUSBUUID, `INSERT INTO Track(id,path,filename,title) VALUES (1,'Music/Other.flac','Other.flac','Other song')`)
	if err := os.WriteFile(filepath.Join(mirror, smDeckStem), []byte("different stem"), 0o644); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range g.files(t, "") {
		if f.LibraryUUID == smUSBUUID && f.TrackID == 1 {
			n++
			if f.Renderable || f.BlockedReason != "twin_library" {
				t.Fatalf("row %s renderable=%v blockedReason=%q", f.Drive, f.Renderable, f.BlockedReason)
			}
		}
	}
	if n != 2 {
		t.Fatalf("expected two rows with the shared identity, got %d", n)
	}
}

// A stick whose Database2 is a symlink to another library's database must not
// borrow that library's tracks; the same for a symlinked m.db.
func TestStemsManagerSymlinkedDatabaseIsNotActionable(t *testing.T) {
	for _, mode := range []string{"Database2", "m.db"} {
		t.Run(mode, func(t *testing.T) {
			g := newSMRig(t)
			evil := filepath.Join(g.media, "EVIL", "Engine Library")
			if err := os.MkdirAll(filepath.Join(evil, "Stems"), 0o755); err != nil {
				t.Fatal(err)
			}
			victim := filepath.Join(g.media, "USB_DJ", "Engine Library", "Database2")
			if mode == "Database2" {
				if err := os.Symlink(victim, filepath.Join(evil, "Database2")); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(filepath.Join(evil, "Database2"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(victim, "m.db"), filepath.Join(evil, "Database2", "m.db")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(evil, "Stems", smOwnStem), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			f, ok := g.files(t, "")["EVIL/"+smOwnStem]
			if !ok {
				t.Fatal("the stem must stay visible")
			}
			if f.Renderable || f.BlockedReason != "linked_database" || f.LibraryUUID == smUSBUUID {
				t.Fatalf("hostile row: %+v", f)
			}
			code, r := g.post(t, `{"action":"delete","items":[{"libraryUuid":"`+smUSBUUID+`","trackId":2}]}`)
			if code != 200 || len(r.Queued) != 1 {
				t.Fatalf("the real library must stay actionable: %d %+v", code, r)
			}
		})
	}
}

func setStemMTime(t *testing.T, p string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

// A time-window-only receipt (no track id) must not relabel an Engine DJ Desktop file.
func TestStemsManagerDesktopLabelSurvivesUnrelatedReceipt(t *testing.T) {
	g := newSMRig(t)
	deck, err := os.Stat(filepath.Join(g.usb, smDeckStem))
	if err != nil {
		t.Fatal(err)
	}
	setStemMTime(t, filepath.Join(g.usb, smDeskStem), deck.ModTime())
	f := g.files(t, "")["USB_DJ/"+smDeskStem]
	if f.Engine != "desktop" || f.EngineLabel != "Engine DJ Desktop" {
		t.Fatalf("Desktop file inside a receipt window: engine=%q label=%q", f.Engine, f.EngineLabel)
	}
	// Inside the window proper (receipt covers now-20s..now-10s).
	setStemMTime(t, filepath.Join(g.usb, smDeskStem), time.Now().Add(-15*time.Second))
	if f = g.files(t, "")["USB_DJ/"+smDeskStem]; f.Engine != "desktop" {
		t.Fatalf("Desktop file inside the window: %q", f.EngineLabel)
	}
}

// Neighbours: a deck-made stem inside the receipt window keeps the htdemucs
// LAN label; a stock stem with no receipt stays Deck; a receipt that names the
// stem by identifier still wins.
func TestStemsManagerReceiptLabelsNeighbours(t *testing.T) {
	g := newSMRig(t)
	files := g.files(t, "")
	if f := files["USB_DJ/"+smDeckStem]; f.Engine != "htdemucs" || f.EngineLabel == "" {
		t.Fatalf("deck render with receipt: %+v", f)
	}
	if f := files["USB_DJ/"+smOwnStem]; f.Engine != "stock" {
		t.Fatalf("stem without receipt: %+v", f)
	}
	// A receipt that names the Desktop-named file explicitly is trusted.
	now := time.Now()
	rc, _ := json.Marshal([]map[string]any{{"engine": "htdemucs", "backend": "htdemucs", "model": "htdemucs", "target": "lan", "host": "mac.local",
		"identifier": filepath.Join(g.media, "USB_DJ", "Engine Library", "88 "+smDesktop),
		"startedAt":  now.Add(-20 * time.Second).Unix(), "completedAt": now.Add(-10 * time.Second).Unix()}})
	if err := os.WriteFile(filepath.Join(g.state, "stems-render-history.json"), rc, 0o644); err != nil {
		t.Fatal(err)
	}
	setStemMTime(t, filepath.Join(g.usb, smDeskStem), now.Add(-15*time.Second))
	if f := g.files(t, "")["USB_DJ/"+smDeskStem]; f.Engine != "htdemucs" {
		t.Fatalf("identifier receipt must still win: %+v", f)
	}
}
