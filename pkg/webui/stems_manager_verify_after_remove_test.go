package webui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Engine signals tracksRemoved before QML requests verification.
// Only the old output is gone; the original library row and audio are intact.
func TestStemsManagerVerifyAfterEngineRemovesOutput(t *testing.T) {
	for _, tc := range []struct {
		drive, uuid, name string
		id                int64
	}{
		{"USB_DJ", smUSBUUID, smOwnStem, 2},
		{"SD_DJ", smSDUUID, "1 " + smSDUUID + ".stems", 1},
	} {
		t.Run(tc.drive, func(t *testing.T) {
			g := newSMRig(t)
			item := smItem(tc.uuid, tc.id, g.smRowToken(t, tc.uuid, tc.id))
			post := g.smPostRaw(t, "recalculate", item)
			if len(post.Queued) != 1 {
				t.Fatal("not queued")
			}
			req := g.nextPinned(t)
			if req == nil || req.Status != "running" || req.TrackID != tc.id || req.LibraryUUID != tc.uuid {
				t.Fatal("wrong handoff")
			}
			code, ok, why := g.smVerify(t, req.ID)
			t.Logf("handoff=running; output present: HTTP %d ok=%t reason=%q", code, ok, why)
			if code != 200 || !ok {
				t.Fatal("control failed")
			}
			path := filepath.Join(g.media, tc.drive, "Engine Library", "Stems", tc.name)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			code, ok, why = g.smVerify(t, req.ID)
			if code != 200 || !ok {
				t.Errorf("removed only %s: HTTP %d ok=%t reason=%q; want 200 ok=true", tc.name, code, ok, why)
			}
		})
	}
}

// A native removal need not produce a usable tracksRemoved signal. Only
// positive proof for the same running request can replace it.
func TestStemsManagerRemovalProof(t *testing.T) {
	for _, action := range []string{"delete", "recalculate"} {
		t.Run(action, func(t *testing.T) {
			g := newSMRig(t)
			g.postPinned(t, action, 2)
			req := g.nextPinned(t)
			if req == nil {
				t.Fatal("no handoff")
			}
			check := func(want bool) {
				t.Helper()
				w := g.do(smReq("POST", "/v1/enginex/stems/requests/verify", `{"id":"`+req.ID+`","requireRemoved":true}`, ""))
				var got struct {
					OK      bool
					Removed bool
				}
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Removed != want || got.OK != want {
					t.Fatalf("HTTP %d %s want ok and removed=%v", w.Code, w.Body.String(), want)
				}
			}
			check(false)
			if err := os.Remove(filepath.Join(g.usb, smDeckStem)); err != nil {
				t.Fatal(err)
			}
			check(false)
			if err := os.Remove(filepath.Join(g.usb, smOwnStem)); err != nil {
				t.Fatal(err)
			}
			check(true)
			g.s.stemsMgr.mountStamp = func(string) string { return "new mount" }
			check(false)
		})
	}
}

func TestStemsManagerPlayerRequest(t *testing.T) {
	for _, action := range []string{"recalculate", "delete"} {
		t.Run(action, func(t *testing.T) {
			g := newSMRig(t)
			const route = "/v1/enginex/stems/requests/player"
			prepare := func(file, origin string, code int) stemsRequest {
				t.Helper()
				b, err := json.Marshal(map[string]any{"libraryUuid": smUSBUUID, "trackId": 2,
					"action": action, "root": filepath.Dir(g.usb), "file": filepath.Join(g.media, "USB_DJ", "Music", file)})
				if err != nil {
					t.Fatal(err)
				}
				w := g.do(smReq("POST", route, string(b), origin))
				var got struct{ Request stemsRequest }
				if w.Code != code || (code == 200 && json.Unmarshal(w.Body.Bytes(), &got) != nil) {
					t.Fatalf("HTTP %d %s; want %d", w.Code, w.Body.String(), code)
				}
				return got.Request
			}
			prepare("Two.mp3", "https://example.org", 403)
			prepare("Other.mp3", "", 409)
			q := prepare("Two.mp3", "", 200)
			if q.Status != "running" || q.ID == "" || q.Pin == nil || q.TrackID != 2 || q.Action != action {
				t.Fatalf("not the selected player request: %+v", q)
			}
			prepare("Two.mp3", "", 409)
			if g.nextPinned(t) != nil {
				t.Fatal("player request delivered twice")
			}
			if err := os.Remove(filepath.Join(g.usb, smOwnStem)); err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(map[string]any{"id": q.ID, "requireRemoved": true})
			w := g.do(smReq("POST", "/v1/enginex/stems/requests/verify", string(b), ""))
			var proof struct{ OK, Removed bool }
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &proof) != nil || !proof.OK || !proof.Removed {
				t.Fatalf("missing player proof: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

// A missing output may be expected; a missing or different source never is.
func TestStemsManagerVerifyRemovedSource(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *smRig)
		want   string
	}{
		{"audio changed", func(t *testing.T, g *smRig) {
			g.smAudio(t, "Music/Two.mp3", "replacement audio", smAudioTime)
		}, "changed"},
		{"row replaced", func(t *testing.T, g *smRig) {
			g.usbDB(t, `UPDATE Track SET path='../Music/Other.mp3' WHERE id=2`)
		}, "changed"},
		{"row removed", func(t *testing.T, g *smRig) {
			g.usbDB(t, `DELETE FROM Track WHERE id=2`)
		}, "changed"},
		{"metadata changed", func(t *testing.T, g *smRig) {
			g.usbDB(t, `UPDATE Track SET artist='Different artist' WHERE id=2`)
		}, "changed"},
		{"mount changed", func(t *testing.T, g *smRig) {
			g.s.stemsMgr.mountStamp = func(string) string { return "replacement" }
		}, "changed"},
		{"audio unreadable", func(t *testing.T, g *smRig) {
			g.s.stemsMgr.openAudio = func(string) (*os.File, error) { return nil, os.ErrPermission }
		}, "changed"},
		{"database gone", func(t *testing.T, g *smRig) {
			if err := os.Remove(filepath.Join(filepath.Dir(g.usb), "Database2", "m.db")); err != nil {
				t.Fatal(err)
			}
		}, "changed"},
		{"twin without outputs", func(t *testing.T, g *smRig) {
			smDrive(t, g.media, "COPY", smUSBUUID, "SELECT 1")
		}, "changed"},
		{"shared origin", func(t *testing.T, g *smRig) {
			g.usbDB(t, `UPDATE Track SET originTrackId=2 WHERE id=1`)
		}, "shared_origin"},
		{"origin of locally named file changed", func(t *testing.T, g *smRig) {
			g.usbDB(t, `UPDATE Track SET originTrackId=99 WHERE id=2`)
		}, "changed"},
		{"read only", func(t *testing.T, g *smRig) {
			g.s.stemsMgr.readOnly = func(string) bool { return true }
		}, "read_only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newSMRig(t)
			req := g.recalculateAndRemove(t, 2, smOwnStem)
			tc.change(t, g)
			if code, ok, why := g.smVerify(t, req.ID); code != 200 || ok || why != tc.want {
				t.Fatalf("verify: HTTP %d ok=%t reason=%q; want false/%s", code, ok, why, tc.want)
			}
		})
	}
}

func (g *smRig) recalculateAndRemove(t *testing.T, track int64, name string) *smPinned {
	t.Helper()
	if r := g.postPinned(t, "recalculate", track); len(r.Queued) != 1 {
		t.Fatalf("not queued: %v", r.Rejected)
	}
	req := g.nextPinned(t)
	if req == nil || req.Status != "running" || req.TrackID != track {
		t.Fatal("wrong handoff")
	}
	if err := os.Remove(filepath.Join(g.usb, name)); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestStemsManagerVerifyRemovedDesktopOrigin(t *testing.T) {
	g := newSMRig(t)
	req := g.recalculateAndRemove(t, 3, smDeskStem)
	if code, ok, why := g.smVerify(t, req.ID); code != 200 || !ok {
		t.Fatalf("Desktop: %d %t %q", code, ok, why)
	}
	g.usbDB(t, `UPDATE Track SET originTrackId=89 WHERE id=3`)
	if code, ok, why := g.smVerify(t, req.ID); code != 200 || ok || why != "changed" {
		t.Fatalf("replaced origin: %d %t %q", code, ok, why)
	}
}

func TestStemsManagerVerifyWithOutputStillPresent(t *testing.T) {
	g := newSMRig(t)
	g.postPinned(t, "recalculate", 3)
	req := g.nextPinned(t)
	if req == nil {
		t.Fatal("not handed out")
	}
	smStemAt(t, g.usb, "3 "+smUSBUUID+".stems", time.Second)
	if code, ok, why := g.smVerify(t, req.ID); code != 200 || ok || why != "origin_changed" {
		t.Fatalf("newest output changed: %d %t %q", code, ok, why)
	}
}
