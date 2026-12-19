package webui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Issue #5: follow-ups of the issue #2 review of the Stems Manager.

type smListMeta struct {
	Epoch        string     `json:"epoch"`
	DeckPolledAt int64      `json:"deckPolledAt"`
	Now          int64      `json:"now"`
	Requests     []smQueued `json:"requests"`
}

func (g *smRig) listMeta(t *testing.T) smListMeta {
	t.Helper()
	w := g.do(smReq("GET", "/api/stems/requests", "", ""))
	var m smListMeta
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &m) != nil {
		t.Fatalf("GET requests = %d %s", w.Code, w.Body.String())
	}
	return m
}

// A restart empties the list. The list names its process, so the page can tell "the Console restarted and N requests
// were lost" from "nothing is left".
func TestStemsManagerRequestListNamesItsProcess(t *testing.T) {
	g := newSMRig(t)
	g.post(t, `{"action":"delete","items":[{"libraryUuid":"`+smUSBUUID+`","trackId":1}]}`)
	a, b := g.listMeta(t), g.listMeta(t)
	if a.Epoch == "" || a.Epoch != b.Epoch {
		t.Fatalf("epoch must be set and stay the same within one process: %q, %q", a.Epoch, b.Epoch)
	}
	if len(a.Requests) != 1 {
		t.Fatalf("requests = %+v", a.Requests)
	}
	// A new process over the same drives and state: an empty list under another epoch.
	fresh := New(Config{AccessToken: smToken, MediaRoot: g.media, StateDir: g.state, UIDir: t.TempDir()}, nil)
	t.Cleanup(func() { fresh.Close() })
	g2 := &smRig{s: fresh, media: g.media, state: g.state, usb: g.usb}
	c := g2.listMeta(t)
	if c.Epoch == "" || c.Epoch == a.Epoch {
		t.Fatalf("a restarted Console must carry another epoch: old %q, new %q", a.Epoch, c.Epoch)
	}
	if len(c.Requests) != 0 {
		t.Fatalf("a restarted Console keeps no request: %+v", c.Requests)
	}
}

// The list says when the deck last asked for a request, on the server's own clock, so the page can say the deck is not
// picking requests up.
func TestStemsManagerListSaysWhenTheDeckLastAsked(t *testing.T) {
	g := newSMRig(t)
	g.post(t, `{"action":"delete","items":[{"libraryUuid":"`+smUSBUUID+`","trackId":1}]}`)
	m := g.listMeta(t)
	if m.DeckPolledAt != 0 {
		t.Fatalf("deckPolledAt before any deck poll = %d, want 0", m.DeckPolledAt)
	}
	if d := time.Now().Unix() - m.Now; m.Now == 0 || d < -2 || d > 2 {
		t.Fatalf("now = %d, want the server's clock", m.Now)
	}
	// The Console's own reads and posts are not the deck asking.
	g.post(t, `{"action":"delete","items":[{"libraryUuid":"`+smUSBUUID+`","trackId":2}]}`)
	if m = g.listMeta(t); m.DeckPolledAt != 0 {
		t.Fatalf("deckPolledAt after Console calls = %d, want 0", m.DeckPolledAt)
	}
	if w := g.do(smReq("GET", "/v1/enginex/stems/requests/next", "", "")); w.Code != 200 {
		t.Fatalf("next = %d", w.Code)
	}
	// A poll that gets nothing (one request already runs) still counts as the deck asking.
	time.Sleep(1100 * time.Millisecond)
	before := time.Now().Unix()
	if w := g.do(smReq("GET", "/v1/enginex/stems/requests/next", "", "")); w.Code != 200 || !strings.Contains(w.Body.String(), `"request":null`) {
		t.Fatalf("second next = %d %s", w.Code, w.Body.String())
	}
	m = g.listMeta(t)
	if m.DeckPolledAt < before || m.DeckPolledAt > time.Now().Unix() {
		t.Fatalf("deckPolledAt = %d, want the time of the last deck poll (>= %d)", m.DeckPolledAt, before)
	}
}

type smOriginQueued struct {
	Queued []struct {
		TrackID       int64  `json:"trackId"`
		OriginTrackID int64  `json:"originTrackId"`
		OriginUUID    string `json:"originUuid"`
	} `json:"queued"`
	Rejected []struct {
		TrackID int64  `json:"trackId"`
		Reason  string `json:"reason"`
	} `json:"rejected"`
}

func (g *smRig) postOrigin(t *testing.T, body string) smOriginQueued {
	t.Helper()
	w := g.do(smReq("POST", "/api/stems/requests", g.smWithTokens(t, body), ""))
	var r smOriginQueued
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
		t.Fatalf("POST = %d %s", w.Code, w.Body.String())
	}
	return r
}

func smStemAt(t *testing.T, dir, name string, age time.Duration) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("stem-"+name), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

// Two Stems files of one track: the request carries the origin of the newest file, the one the deck's labels and origins
// use, never the stale file's because it came last in display order.
func TestStemsManagerRequestCarriesTheNewestFilesOrigin(t *testing.T) {
	body := `{"action":"delete","items":[{"libraryUuid":"` + smUSBUUID + `","trackId":3}]}`

	// Track 3 has the Desktop export "88 <desktop>" (48 h old) and, newer, a file named after itself, which sorts first.
	g := newSMRig(t)
	smStemAt(t, g.usb, "3 "+smUSBUUID+".stems", time.Minute)
	r := g.postOrigin(t, body)
	if len(r.Queued) != 1 || r.Queued[0].TrackID != 3 {
		t.Fatalf("queued = %+v rejected = %+v", r.Queued, r.Rejected)
	}
	if r.Queued[0].OriginTrackID != 0 || r.Queued[0].OriginUUID != "" {
		t.Fatalf("the newest file is named after the track itself, yet the request carries origin %d %q",
			r.Queued[0].OriginTrackID, r.Queued[0].OriginUUID)
	}

	// The other way round: the Desktop export is the newest file, so its origin goes with the request.
	g = newSMRig(t)
	smStemAt(t, g.usb, "3 "+smUSBUUID+".stems", 96*time.Hour)
	r = g.postOrigin(t, body)
	if len(r.Queued) != 1 || r.Queued[0].OriginTrackID != 88 || r.Queued[0].OriginUUID != smDesktop {
		t.Fatalf("queued = %+v, want the Desktop origin 88 %s", r.Queued, smDesktop)
	}
}

// Two tracks of one library carry the same origin (one Desktop track exported twice): the file's name points at both. Its
// row stays listed but is not actionable, and no request for either track is queued.
func TestStemsManagerSharedOriginIsNotActionable(t *testing.T) {
	g := newSMRig(t)
	db, err := sql.Open("sqlite", filepath.Join(g.media, "USB_DJ", "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid)
		VALUES (4, '../Music/Three copy.wav', 'Three copy.wav', 'Strobe (copy)', 'deadmau5', '', 88, '%s')`, smDesktop)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	smEnsureAudio(t, filepath.Join(g.media, "USB_DJ", "Engine Library"))

	all := g.files(t, "")
	if len(all) != 4 {
		t.Fatalf("got %d files, want 4 (the shared file stays listed): %+v", len(all), all)
	}
	for name, f := range all {
		shared := strings.HasPrefix(f.Filename, "88 ")
		if shared && (f.Renderable || f.BlockedReason != "shared_origin") {
			t.Fatalf("%s: renderable=%v reason=%q, want false/shared_origin", name, f.Renderable, f.BlockedReason)
		}
		if !shared && (!f.Renderable || f.BlockedReason != "") {
			t.Fatalf("%s is not shared: renderable=%v reason=%q", name, f.Renderable, f.BlockedReason)
		}
	}
	r := g.postOrigin(t, `{"action":"delete","items":[{"libraryUuid":"`+smUSBUUID+`","trackId":3},{"libraryUuid":"`+smUSBUUID+`","trackId":4},{"libraryUuid":"`+smUSBUUID+`","trackId":2}]}`)
	if len(r.Queued) != 1 || r.Queued[0].TrackID != 2 {
		t.Fatalf("queued = %+v, want only track 2", r.Queued)
	}
	if len(r.Rejected) != 2 || r.Rejected[0].Reason != "not_identified" || r.Rejected[1].Reason != "not_identified" {
		t.Fatalf("rejected = %+v, want tracks 3 and 4 not_identified", r.Rejected)
	}

	// A track whose other Stems file is the shared one cannot be acted on through its own file either: Engine's removal acts
	// on the track and would still reach the shared file.
	smStemAt(t, g.usb, "4 "+smUSBUUID+".stems", time.Minute)
	var own smFile
	for _, f := range g.files(t, "") {
		if f.Filename == "4 "+smUSBUUID+".stems" {
			own = f
		}
	}
	if own.TrackID == 4 && (own.Renderable || own.BlockedReason != "shared_origin") {
		t.Fatalf("own file of a track that also resolves the shared file: %+v", own)
	}

	// The deck's labels still read the shared file (the rule is the Stems Manager's alone).
	files, _, _ := g.s.scanAllStemFilesStatus(t.Context())
	labels := stemsSourcesFromFiles(files)[smUSBUUID]
	if labels["3"] == "" && labels["4"] == "" {
		t.Fatalf("labels = %v, want the shared Desktop file still labelled", labels)
	}
}

// Neighbour of the shared-origin count: a track returned twice by the chunked lookup (once by id, once by origin) is one
// track, not a collision.
func TestStemsManagerOneTrackFoundTwiceIsNotASharedOrigin(t *testing.T) {
	g := newSMRig(t)
	// 450 more Stems files push the Desktop origin (88) into a second lookup chunk, away from track 3's own id.
	db, err := sql.Open("sqlite", filepath.Join(g.media, "USB_DJ", "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := db.Begin()
	for id := 100; id < 550; id++ {
		if _, err := tx.Exec(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid) VALUES (?, ?, ?, ?, 'x', '', ?, ?)`,
			id, fmt.Sprintf("../Music/%d.mp3", id), fmt.Sprintf("%d.mp3", id), fmt.Sprintf("t%d", id), id, smUSBUUID); err != nil {
			t.Fatal(err)
		}
		smStemAt(t, g.usb, fmt.Sprintf("%d %s.stems", id, smUSBUUID), time.Hour)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.Close()
	smEnsureAudio(t, filepath.Join(g.media, "USB_DJ", "Engine Library"))
	smStemAt(t, g.usb, "3 "+smUSBUUID+".stems", 96*time.Hour)
	for name, f := range g.files(t, "") {
		if f.BlockedReason != "" || !f.Renderable {
			t.Fatalf("%s: renderable=%v reason=%q, want every row actionable", name, f.Renderable, f.BlockedReason)
		}
	}
}
