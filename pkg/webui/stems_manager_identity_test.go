package webui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Issue #12: a Console request acts only on the very track the DJ chose and the server verified. Every listed row carries an
// opaque identity token; a POST is queued only with the token the track still yields, and the hand-off checks the token and the
// audio file's content again. These tests use only the HTTP routes and the filesystem, so they also run (and fail on their
// assertions) against the #8 server.

// smRowToken is the token the list gives a track's rows now ("" when it gives none).
func (g *smRig) smRowToken(t *testing.T, uuid string, track int64) string {
	t.Helper()
	w := g.do(smReq("GET", "/api/stems/files", "", ""))
	var list struct {
		Files []struct {
			LibraryUUID string `json:"libraryUuid"`
			TrackID     int64  `json:"trackId"`
			Title       string `json:"title"`
			Token       string `json:"token"`
		} `json:"files"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil {
		t.Fatalf("GET files = %d %s", w.Code, w.Body.String())
	}
	for _, f := range list.Files {
		if f.LibraryUUID == uuid && f.TrackID == track {
			return f.Token
		}
	}
	return ""
}

// smPostRaw posts exactly the given items (no token filled in) and decodes the answer.
func (g *smRig) smPostRaw(t *testing.T, action, items string) smPinnedPost {
	t.Helper()
	w := g.do(smReq("POST", "/api/stems/requests", `{"action":"`+action+`","items":[`+items+`]}`, ""))
	var r smPinnedPost
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
		t.Fatalf("POST = %d %s", w.Code, w.Body.String())
	}
	return r
}

// smItem is one POST item; a row without a token is posted as the #8 page did, without the field.
func smItem(uuid string, track int64, token string) string {
	if token == "" {
		return fmt.Sprintf(`{"libraryUuid":%q,"trackId":%d}`, uuid, track)
	}
	return fmt.Sprintf(`{"libraryUuid":%q,"trackId":%d,"token":%q}`, uuid, track, token)
}

// smNothingHandedOut asserts that the deck is given no request now.
func (g *smRig) smNothingHandedOut(t *testing.T, what string) {
	t.Helper()
	if req := g.nextPinned(t); req != nil {
		t.Fatalf("%s: the deck was given %+v, want nothing", what, req)
	}
}

// P1 stale row: the list showed USB row 2 "Levels"; before the POST the library's track 2 became Music/Other.mp3. A request sent
// with the row the DJ saw is refused as "changed" and nothing is handed out. A list read after the change gives a new token, and
// a request with that one is queued.
func TestStemsManagerAStaleRowNeverAuthorizesTheReplacementSong(t *testing.T) {
	for _, action := range []string{"delete", "recalculate"} {
		t.Run(action, func(t *testing.T) {
			g := newSMRig(t)
			levels := g.smRowToken(t, smUSBUUID, 2)
			g.usbDB(t, `UPDATE Track SET path='../Music/Other.mp3', filename='Other.mp3', title='Other Song', artist='Someone' WHERE id=2`)
			r := g.smPostRaw(t, action, smItem(smUSBUUID, 2, levels))
			if len(r.Queued) != 0 || len(r.Rejected) != 1 || r.Rejected[0].Reason != "changed" {
				t.Fatalf("POST with the Levels row: queued %+v rejected %+v, want refused as changed", r.Queued, r.Rejected)
			}
			// A request without a token is not a request for whatever is there now either.
			if r := g.smPostRaw(t, action, fmt.Sprintf(`{"libraryUuid":%q,"trackId":2}`, smUSBUUID)); len(r.Queued) != 0 || len(r.Rejected) != 1 || r.Rejected[0].Reason != "changed" {
				t.Fatalf("POST without a token: queued %+v rejected %+v, want refused as changed", r.Queued, r.Rejected)
			}
			g.smNothingHandedOut(t, "after the refused POSTs")
			if levels == "" {
				t.Fatalf("the Levels row carries no identity token")
			}
			if list := g.listPinned(t); len(list) != 0 {
				t.Fatalf("list = %+v, want no request", list)
			}
			// The DJ reads the list again: the row now shows Other.mp3 with its own token, and that request is queued.
			other := g.smRowToken(t, smUSBUUID, 2)
			if other == "" || other == levels {
				t.Fatalf("token after the change = %q, want a new one (was %q)", other, levels)
			}
			if r := g.smPostRaw(t, action, smItem(smUSBUUID, 2, other)); len(r.Queued) != 1 || r.Queued[0].Pin == nil || r.Queued[0].Pin.StoredPath != "Music/Other.mp3" {
				t.Fatalf("POST with the new row: queued %+v rejected %+v", r.Queued, r.Rejected)
			}
		})
	}
}

// smMoveAndRecreateUSB moves the USB drive's folder away and makes a new library at the same path: the same library UUID, track
// numbers, file names and Stems files, and Music/Two.mp3 with other audio of the same size and modification time.
func (g *smRig) smMoveAndRecreateUSB(t *testing.T, at time.Time, audio string) {
	t.Helper()
	if err := os.Rename(filepath.Join(g.media, "USB_DJ"), filepath.Join(t.TempDir(), "original")); err != nil {
		t.Fatal(err)
	}
	usb := smDrive(t, g.media, "USB_DJ", smUSBUUID, fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid) VALUES
		(1, '../Music/One.flac', 'One.flac', 'One More Time', 'Daft Punk', '', 1, '%[1]s'),
		(2, '../Music/Two.mp3', 'Two.mp3', 'Levels', 'Avicii', '', 2, '%[1]s'),
		(3, '../Music/Three.wav', 'Three.wav', 'Strobe', 'deadmau5', '', 88, '%[2]s')`, smUSBUUID, smDesktop))
	for _, name := range []string{smDeckStem, smOwnStem, smDeskStem} {
		smStemAt(t, usb, name, time.Hour)
	}
	g.usb = usb
	g.smAudio(t, "Music/Two.mp3", audio, at)
}

// P1 a matching path is not a drive identity: the original folder is moved away and a new library is made at the same mount path
// with the same UUID, number, file names, size and time, but other audio. Neither a request made before the move nor a list read
// before it may act on the new library.
func TestStemsManagerAMovedFolderWithTheSameMetadataIsRefused(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	const original, replacement = "levels-audio-original", "levels-audio-REPLACED"
	if len(original) != len(replacement) {
		t.Fatal("the two audio files must have the same size")
	}
	for _, action := range []string{"delete", "recalculate"} {
		t.Run(action+"/queued before the move", func(t *testing.T) {
			g := newSMRig(t)
			g.smAudio(t, "Music/Two.mp3", original, at)
			if r := g.postPinned(t, action, 2); len(r.Queued) != 1 {
				t.Fatalf("queued %+v rejected %+v", r.Queued, r.Rejected)
			}
			g.smMoveAndRecreateUSB(t, at, replacement)
			g.smNothingHandedOut(t, "after the folder was replaced")
			if list := g.listPinned(t); len(list) != 1 || list[0].Status != "failed" || list[0].Reason != "changed" {
				t.Fatalf("list = %+v, want the request failed as changed", list)
			}
		})
		t.Run(action+"/listed before the move, sent after it", func(t *testing.T) {
			g := newSMRig(t)
			g.smAudio(t, "Music/Two.mp3", original, at)
			tok := g.smRowToken(t, smUSBUUID, 2)
			g.smMoveAndRecreateUSB(t, at, replacement)
			r := g.smPostRaw(t, action, smItem(smUSBUUID, 2, tok))
			if len(r.Queued) != 0 || len(r.Rejected) != 1 || r.Rejected[0].Reason != "changed" {
				t.Fatalf("queued %+v rejected %+v, want refused as changed", r.Queued, r.Rejected)
			}
			g.smNothingHandedOut(t, "after the refused POST")
		})
	}
}

// An audio file that is not there or cannot be read never matches: the track is not offered, and a request for it is not queued
// or handed out.
func TestStemsManagerAMissingOrUnreadableAudioFileIsRefused(t *testing.T) {
	t.Run("missing when the request is made", func(t *testing.T) {
		g := newSMRig(t)
		_ = os.Remove(filepath.Join(g.media, "USB_DJ", "Music", "Two.mp3"))
		for _, f := range g.files(t, "") {
			if f.TrackID == 2 && f.LibraryUUID == smUSBUUID && (f.Renderable || f.BlockedReason != "audio_missing") {
				t.Fatalf("row of a track without its audio file: renderable=%v reason=%q, want false/audio_missing", f.Renderable, f.BlockedReason)
			}
		}
		r := g.smPostRaw(t, "delete", smItem(smUSBUUID, 2, "any"))
		if len(r.Queued) != 0 || len(r.Rejected) != 1 {
			t.Fatalf("queued %+v rejected %+v, want refused", r.Queued, r.Rejected)
		}
		g.smNothingHandedOut(t, "a track without its audio file")
	})
	t.Run("unreadable when the request is made", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads a file without permissions; stems_manager_identity_hooks_test.go covers this case for root")
		}
		g := newSMRig(t)
		if err := os.Chmod(filepath.Join(g.media, "USB_DJ", "Music", "Two.mp3"), 0); err != nil {
			t.Fatal(err)
		}
		// The token is read after the chmod (which moves ctime), so only the unreadable file can refuse it.
		tok := g.smRowToken(t, smUSBUUID, 2)
		r := g.smPostRaw(t, "recalculate", smItem(smUSBUUID, 2, tok))
		if len(r.Queued) != 0 || len(r.Rejected) != 1 || r.Rejected[0].Reason != "audio_unreadable" {
			t.Fatalf("queued %+v rejected %+v, want refused as audio_unreadable", r.Queued, r.Rejected)
		}
		g.smNothingHandedOut(t, "an unreadable audio file")
	})
	t.Run("unreadable when it is handed out", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads a file without permissions; stems_manager_identity_hooks_test.go covers this case for root")
		}
		g := newSMRig(t)
		if r := g.postPinned(t, "delete", 2); len(r.Queued) != 1 {
			t.Fatalf("queued %+v rejected %+v", r.Queued, r.Rejected)
		}
		if err := os.Chmod(filepath.Join(g.media, "USB_DJ", "Music", "Two.mp3"), 0); err != nil {
			t.Fatal(err)
		}
		g.smNothingHandedOut(t, "an audio file that became unreadable")
		if list := g.listPinned(t); len(list) != 1 || list[0].Status != "failed" || list[0].Reason != "changed" {
			t.Fatalf("list = %+v, want failed/changed", list)
		}
	})
}

// smVerify is the deck's question right before its render: is the running request's track still exactly the verified one?
func (g *smRig) smVerify(t *testing.T, id string) (int, bool, string) {
	t.Helper()
	w := g.do(smReq("POST", "/v1/enginex/stems/requests/verify", fmt.Sprintf(`{"id":%q}`, id), ""))
	var r struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &r)
	return w.Code, r.OK, r.Reason
}

// Normal USB Delete and Recalculate still work end to end: the row carries a token, the request is queued with it and pinned with
// the drive's mount and the audio file's fingerprint, the deck is given it, the deck's verify before the render answers ok, and the
// deck's result is recorded.
func TestStemsManagerUSBDeleteAndRecalculateStillRunWithTheirToken(t *testing.T) {
	g := newSMRig(t)
	g.smAudio(t, "Music/Two.mp3", "levels-audio", time.Unix(1_700_000_000, 0))
	for _, action := range []string{"delete", "recalculate"} {
		tok := g.smRowToken(t, smUSBUUID, 2)
		if tok == "" {
			t.Fatalf("%s: the row carries no token", action)
		}
		w := g.do(smReq("POST", "/api/stems/requests", `{"action":"`+action+`","items":[`+smItem(smUSBUUID, 2, tok)+`]}`, ""))
		var r struct {
			Queued []struct {
				ID  string         `json:"id"`
				Pin map[string]any `json:"pin"`
			} `json:"queued"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || len(r.Queued) != 1 {
			t.Fatalf("%s: POST = %d %s", action, w.Code, w.Body.String())
		}
		for _, k := range []string{"mountStamp", "audioFingerprint"} {
			if v, _ := r.Queued[0].Pin[k].(string); v == "" {
				t.Fatalf("%s: pin %s missing: %+v", action, k, r.Queued[0].Pin)
			}
		}
		req := g.nextPinned(t)
		if req == nil || req.ID != r.Queued[0].ID || req.Status != "running" {
			t.Fatalf("%s: hand-out = %+v", action, req)
		}
		if code, ok, why := g.smVerify(t, req.ID); code != 200 || !ok || why != "" {
			t.Fatalf("%s: verify = %d ok=%v reason=%q, want 200 ok", action, code, ok, why)
		}
		if code := g.do(smReq("POST", "/v1/enginex/stems/requests/result", fmt.Sprintf(`{"id":%q,"status":"done"}`, req.ID), "")).Code; code != 200 {
			t.Fatalf("%s: result = %d", action, code)
		}
	}
	if list := g.listPinned(t); len(list) != 2 || list[0].Status != "done" || list[1].Status != "done" {
		t.Fatalf("list = %+v", list)
	}
	// The verify route is the deck's: a page (an Origin) is refused, and only a running request is verified.
	if w := g.do(smReq("POST", "/v1/enginex/stems/requests/verify", `{"id":"x"}`, "https://evil.example")); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin verify = %d, want 403", w.Code)
	}
	if code, ok, _ := g.smVerify(t, "nope"); code != http.StatusNotFound || ok {
		t.Fatalf("verify of an unknown request = %d ok=%v, want 404", code, ok)
	}
}

// The deck's verify before the render catches a change made after the hand-off: the track moved to another file, or the drive's
// folder replaced by a copy with other audio of the same size and time.
func TestStemsManagerVerifyBeforeTheRenderRefusesATrackThatChangedAfterTheHandOff(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	for name, change := range map[string]func(t *testing.T, g *smRig){
		"track moved":     func(t *testing.T, g *smRig) { g.usbDB(t, `UPDATE Track SET path='../Music/Other.mp3' WHERE id=2`) },
		"folder replaced": func(t *testing.T, g *smRig) { g.smMoveAndRecreateUSB(t, at, "levels-audio-REPLACED") },
	} {
		t.Run(name, func(t *testing.T) {
			g := newSMRig(t)
			g.smAudio(t, "Music/Two.mp3", "levels-audio-original", at)
			if r := g.postPinned(t, "recalculate", 2); len(r.Queued) != 1 {
				t.Fatalf("queued %+v", r.Queued)
			}
			req := g.nextPinned(t)
			if req == nil {
				t.Fatal("not handed out")
			}
			change(t, g)
			if code, ok, why := g.smVerify(t, req.ID); code != 200 || ok || why != "changed" {
				t.Fatalf("verify = %d ok=%v reason=%q, want 200, not ok, changed", code, ok, why)
			}
		})
	}
}
