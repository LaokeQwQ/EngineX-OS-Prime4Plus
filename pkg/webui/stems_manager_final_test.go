package webui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Issue #8: the final round of the Stems Manager. A Console request pins the full identity of its track, the server checks it
// again when it hands the request to the deck, every track of a shared origin is refused, and the POST names its epoch.

// smPin mirrors the request's pin as JSON (the test does not use the server's own type, so it also runs, and fails on its
// assertions, against a server without pins).
type smPin struct {
	LibraryUUID string `json:"libraryUuid"`
	TrackID     int64  `json:"trackId"`
	Drive       string `json:"drive"`
	LibraryRoot string `json:"libraryRoot"`
	StoredPath  string `json:"storedPath"`
	TrackPath   string `json:"trackPath"`
	AudioSize   int64  `json:"audioSize"`
	AudioMTime  int64  `json:"audioMtime"`
	Places      []struct {
		Root string `json:"root"`
		File string `json:"file"`
	} `json:"places"`
}

type smPinned struct {
	ID            string `json:"id"`
	Action        string `json:"action"`
	LibraryUUID   string `json:"libraryUuid"`
	TrackID       int64  `json:"trackId"`
	Status        string `json:"status"`
	Reason        string `json:"reason"`
	OriginTrackID int64  `json:"originTrackId"`
	OriginUUID    string `json:"originUuid"`
	Pin           *smPin `json:"pin"`
}

type smPinnedPost struct {
	Queued   []smPinned `json:"queued"`
	Rejected []struct {
		TrackID int64  `json:"trackId"`
		Reason  string `json:"reason"`
	} `json:"rejected"`
	Epoch string `json:"epoch"`
}

func (g *smRig) postPinned(t *testing.T, action string, tracks ...int64) smPinnedPost {
	t.Helper()
	items := ""
	for i, id := range tracks {
		if i > 0 {
			items += ","
		}
		items += fmt.Sprintf(`{"libraryUuid":%q,"trackId":%d}`, smUSBUUID, id)
	}
	w := g.do(smReq("POST", "/api/stems/requests", g.smWithTokens(t, `{"action":"`+action+`","items":[`+items+`]}`), ""))
	var r smPinnedPost
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
		t.Fatalf("POST = %d %s", w.Code, w.Body.String())
	}
	return r
}

func (g *smRig) nextPinned(t *testing.T) *smPinned {
	t.Helper()
	w := g.do(smReq("GET", "/v1/enginex/stems/requests/next", "", ""))
	var resp struct {
		Request *smPinned `json:"request"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil {
		t.Fatalf("next = %d %s", w.Code, w.Body.String())
	}
	return resp.Request
}

func (g *smRig) listPinned(t *testing.T) []smPinned {
	t.Helper()
	w := g.do(smReq("GET", "/api/stems/requests", "", ""))
	var resp struct {
		Requests []smPinned `json:"requests"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil {
		t.Fatalf("GET requests = %d %s", w.Code, w.Body.String())
	}
	return resp.Requests
}

// smAudio writes a track's audio file on the rig's USB drive with a fixed modification time.
func (g *smRig) smAudio(t *testing.T, rel, body string, at time.Time) string {
	t.Helper()
	p := filepath.Join(g.media, "USB_DJ", filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	return p
}

func (g *smRig) usbDB(t *testing.T, q string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(g.media, "USB_DJ", "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
	smEnsureAudio(t, filepath.Join(g.media, "USB_DJ", "Engine Library"))
}

// A USB track's Delete and Recalculate carry the full verified identity to the deck and run when nothing changed.
func TestStemsManagerUSBRequestIsPinnedAndRunsWhenNothingChanged(t *testing.T) {
	g := newSMRig(t)
	at := time.Unix(1_700_000_000, 0)
	audio := g.smAudio(t, "Music/Two.mp3", "levels-audio", at)
	drive := filepath.Join(g.media, "USB_DJ")
	lib := filepath.Join(drive, "Engine Library")
	for _, action := range []string{"delete", "recalculate"} {
		r := g.postPinned(t, action, 2)
		if len(r.Queued) != 1 || r.Epoch == "" {
			t.Fatalf("%s: queued %+v rejected %+v epoch %q", action, r.Queued, r.Rejected, r.Epoch)
		}
		want := smPin{LibraryUUID: smUSBUUID, TrackID: 2, Drive: drive, LibraryRoot: lib, StoredPath: "Music/Two.mp3", TrackPath: audio,
			AudioSize: int64(len("levels-audio")), AudioMTime: at.UnixMilli()}
		want.Places = append(want.Places, struct {
			Root string `json:"root"`
			File string `json:"file"`
		}{filepath.ToSlash(lib), filepath.ToSlash(audio)})
		got := r.Queued[0].Pin
		if got == nil || fmt.Sprint(*got) != fmt.Sprint(want) {
			t.Fatalf("%s: pin = %+v, want %+v", action, got, want)
		}
		req := g.nextPinned(t)
		if req == nil || req.ID != r.Queued[0].ID || req.Status != "running" || req.Pin == nil || fmt.Sprint(*req.Pin) != fmt.Sprint(want) {
			t.Fatalf("%s: hand-out = %+v, want the pinned request", action, req)
		}
		if code := g.do(smReq("POST", "/v1/enginex/stems/requests/result", fmt.Sprintf(`{"id":%q,"status":"done"}`, req.ID), "")).Code; code != 200 {
			t.Fatalf("%s: result = %d", action, code)
		}
	}
	list := g.listPinned(t)
	if len(list) != 2 || list[0].Status != "done" || list[1].Status != "done" {
		t.Fatalf("list = %+v", list)
	}
}

// Anything about the target that changes between the POST and the hand-off ends the request with its own reason, and the deck
// is not given it. A request behind it that did not change is still handed out.
func TestStemsManagerHandOffRefusesATargetThatChanged(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	cases := []struct {
		name   string
		track  int64
		change func(t *testing.T, g *smRig)
		reason string
	}{
		{"audio file replaced, another size", 2, func(t *testing.T, g *smRig) { g.smAudio(t, "Music/Two.mp3", "a longer and different audio file", at) }, "changed"},
		{"audio file touched", 2, func(t *testing.T, g *smRig) { g.smAudio(t, "Music/Two.mp3", "levels-audio", at.Add(time.Hour)) }, "changed"},
		{"audio file gone", 2, func(t *testing.T, g *smRig) { _ = os.Remove(filepath.Join(g.media, "USB_DJ", "Music", "Two.mp3")) }, "changed"},
		{"track moved to another file", 2, func(t *testing.T, g *smRig) { g.usbDB(t, `UPDATE Track SET path='../Music/Other.mp3' WHERE id=2`) }, "changed"},
		{"Stems file gone", 2, func(t *testing.T, g *smRig) { _ = os.Remove(filepath.Join(g.usb, smOwnStem)) }, "target_gone"},
		{"drive unplugged", 2, func(t *testing.T, g *smRig) {
			_ = os.Rename(filepath.Join(g.media, "USB_DJ"), filepath.Join(t.TempDir(), "gone"))
		}, "drive_gone"},
		{"drive read-only now", 2, func(t *testing.T, g *smRig) {
			root := filepath.Join(g.media, "USB_DJ")
			g.s.stemsMgr.readOnly = func(p string) bool { return filepath.Clean(p) == root }
		}, "read_only"},
		{"origin shared now", 3, func(t *testing.T, g *smRig) {
			g.usbDB(t, fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid) VALUES (4, '../Music/Copy.wav', 'Copy.wav', 'Copy', 'x', '', 88, '%s')`, smDesktop))
		}, "shared_origin"},
		{"newest Stems file is another one now", 3, func(t *testing.T, g *smRig) { smStemAt(t, g.usb, "3 "+smUSBUUID+".stems", time.Second) }, "origin_changed"},
		{"a replacement drive with the same library and track number", 2, func(t *testing.T, g *smRig) {
			// The stick is pulled and another one with a copied library is mounted at the same place: the same UUID and
			// track 2, but its own folder of music.
			_ = os.Rename(filepath.Join(g.media, "USB_DJ"), filepath.Join(t.TempDir(), "gone"))
			usb := smDrive(t, g.media, "USB_DJ", smUSBUUID, `INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid) VALUES
				(1, '../Other/One.flac', 'One.flac', 'Something Else', 'x', '', 1, '`+smUSBUUID+`'),
				(2, '../Other/Two.mp3', 'Two.mp3', 'Something Else 2', 'x', '', 2, '`+smUSBUUID+`')`)
			smStemAt(t, usb, smOwnStem, time.Hour)
			smStemAt(t, usb, smDeckStem, time.Hour)
			g.smAudio(t, "Other/Two.mp3", "levels-audio", at)
		}, "changed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := newSMRig(t)
			g.smAudio(t, "Music/Two.mp3", "levels-audio", at)
			g.smAudio(t, "Music/Three.wav", "strobe-audio", at)
			first := g.postPinned(t, "recalculate", c.track)
			if len(first.Queued) != 1 {
				t.Fatalf("queued %+v rejected %+v", first.Queued, first.Rejected)
			}
			// A request for the SD drive's track waits behind it and does not change.
			w := g.do(smReq("POST", "/api/stems/requests", g.smWithTokens(t, `{"action":"delete","items":[{"libraryUuid":"`+smSDUUID+`","trackId":1}]}`), ""))
			if w.Code != 200 {
				t.Fatalf("SD POST = %d", w.Code)
			}
			c.change(t, g)
			req := g.nextPinned(t)
			if req == nil || req.LibraryUUID != smSDUUID {
				t.Fatalf("hand-out = %+v, want the unchanged SD request, never the changed one", req)
			}
			list := g.listPinned(t)
			if len(list) != 2 || list[0].Status != "failed" || list[0].Reason != c.reason {
				t.Fatalf("list = %+v, want the first request failed with %q", list, c.reason)
			}
		})
	}
}

// Every track that carries a shared origin is refused, not only the one the shared file's name resolves to: with separately
// named Stems files, and with or without the shared file itself.
func TestStemsManagerSharedOriginBlocksEveryTrackOfIt(t *testing.T) {
	for _, withSharedFile := range []bool{true, false} {
		t.Run(fmt.Sprint("shared file present=", withSharedFile), func(t *testing.T) {
			g := newSMRig(t)
			g.usbDB(t, fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid) VALUES (4, '../Music/Copy.wav', 'Copy.wav', 'Strobe (copy)', 'deadmau5', '', 88, '%s')`, smDesktop))
			smStemAt(t, g.usb, "3 "+smUSBUUID+".stems", time.Minute)
			smStemAt(t, g.usb, "4 "+smUSBUUID+".stems", 2*time.Minute)
			if !withSharedFile {
				if err := os.Remove(filepath.Join(g.usb, smDeskStem)); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range g.files(t, "") {
				if (f.TrackID == 3 || f.TrackID == 4) && (f.Renderable || f.BlockedReason != "shared_origin") {
					t.Fatalf("%s (track %d): renderable=%v reason=%q, want false/shared_origin", f.Filename, f.TrackID, f.Renderable, f.BlockedReason)
				}
				if f.TrackID == 2 && !f.Renderable {
					t.Fatalf("track 2 does not share an origin: %+v", f)
				}
			}
			r := g.postPinned(t, "delete", 3, 4, 2)
			if len(r.Queued) != 1 || r.Queued[0].TrackID != 2 {
				t.Fatalf("queued %+v, want only track 2", r.Queued)
			}
			if len(r.Rejected) != 2 || r.Rejected[0].Reason != "not_identified" || r.Rejected[1].Reason != "not_identified" {
				t.Fatalf("rejected %+v, want tracks 3 and 4 refused", r.Rejected)
			}
		})
	}
}

// The POST answer names the epoch of the list its requests went into, the same one the list carries, so a page that sees
// another epoch before it has listed them knows a restart lost them.
func TestStemsManagerPostNamesTheEpochOfItsList(t *testing.T) {
	g := newSMRig(t)
	r := g.postPinned(t, "delete", 2)
	if r.Epoch == "" || r.Epoch != g.listMeta(t).Epoch {
		t.Fatalf("POST epoch %q, list epoch %q: want the same, set", r.Epoch, g.listMeta(t).Epoch)
	}
}

// The page's list stays light: it carries no pins (only the POST answer and the deck's hand-out do).
func TestStemsManagerListCarriesNoPins(t *testing.T) {
	g := newSMRig(t)
	if r := g.postPinned(t, "delete", 2); len(r.Queued) != 1 || r.Queued[0].Pin == nil {
		t.Fatalf("queued %+v", r.Queued)
	}
	if list := g.listPinned(t); len(list) != 1 || list[0].Pin != nil {
		t.Fatalf("list = %+v, want one request without its pin", list)
	}
	if req := g.nextPinned(t); req == nil || req.Pin == nil {
		t.Fatalf("hand-out = %+v, want the pin", req)
	}
}
