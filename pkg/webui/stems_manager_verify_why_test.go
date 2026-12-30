package webui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #593: the deck's removal check could refuse for a dozen reasons, the deck threw the reason away and reported "no_answer" after
// 20 s, and nothing was written to any log. The check now says where it stopped: in the answer, on the request and once in the log.
func TestStemsManagerRemovalCheckSaysWhereItStopped(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*testing.T, *smRig)
		why, at string
	}{
		{"Engine left the file", nil, "still_present", "stems_folder"},
		{"a second library with the same uuid", func(t *testing.T, g *smRig) {
			smDrive(t, g.media, "COPY", smUSBUUID, "SELECT 1")
		}, "changed", "second_library_same_uuid"},
		{"another mount", func(t *testing.T, g *smRig) {
			g.s.stemsMgr.mountStamp = func(string) string { return "replacement" }
		}, "changed", "mount_stamp"},
		{"the library cannot be read", func(t *testing.T, g *smRig) {
			if err := os.Remove(filepath.Join(filepath.Dir(g.usb), "Database2", "m.db")); err != nil {
				t.Fatal(err)
			}
		}, "changed", "library_database_unread"},
		{"the row says something else", func(t *testing.T, g *smRig) {
			g.usbDB(t, `UPDATE Track SET artist='Different artist' WHERE id=2`)
		}, "changed", "track_row"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newSMRig(t)
			var said bytes.Buffer
			log.SetOutput(&said)
			defer log.SetOutput(os.Stderr)
			if r := g.postPinned(t, "recalculate", 2); len(r.Queued) != 1 {
				t.Fatalf("not queued: %v", r.Rejected)
			}
			req := g.nextPinned(t)
			if req == nil {
				t.Fatal("not handed out")
			}
			if tc.change != nil {
				if err := os.Remove(filepath.Join(g.usb, smOwnStem)); err != nil {
					t.Fatal(err)
				}
				tc.change(t, g)
			}
			for range 3 { // the deck asks every second
				w := g.do(smReq("POST", "/v1/enginex/stems/requests/verify", fmt.Sprintf(`{"id":%q,"requireRemoved":true}`, req.ID), ""))
				var a struct {
					OK     bool   `json:"ok"`
					Reason string `json:"reason"`
					At     string `json:"at"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.OK || a.Reason != tc.why || a.At != tc.at {
					t.Fatalf("check: %s; want reason=%s at=%s", w.Body.String(), tc.why, tc.at)
				}
			}
			line := fmt.Sprintf("EngineX stems recalculate request=%s track=2 removed=no reason=%s at=%s", req.ID, tc.why, tc.at)
			if n := strings.Count(said.String(), line); n != 1 {
				t.Fatalf("the log has %d of %q, want 1:\n%s", n, line, said.String())
			}
			listed := func() (status, reason, detail string) {
				var l struct {
					Requests []struct {
						ID, Status, Reason, Detail string
					} `json:"requests"`
				}
				w := g.do(smReq("GET", "/api/stems/requests", "", ""))
				if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil {
					t.Fatal(err)
				}
				for _, q := range l.Requests {
					if q.ID == req.ID {
						return q.Status, q.Reason, q.Detail
					}
				}
				t.Fatalf("not listed: %s", w.Body.String())
				return
			}
			g.do(smReq("POST", "/v1/enginex/stems/requests/result", fmt.Sprintf(`{"id":%q,"status":"failed","reason":%q}`, req.ID, tc.why), ""))
			if status, reason, detail := listed(); status != "failed" || reason != tc.why || detail != tc.at {
				t.Fatalf("listed %s/%s/%s, want failed/%s/%s", status, reason, detail, tc.why, tc.at)
			}
			if end := fmt.Sprintf("track=2 status=failed reason=%s", tc.why); !strings.Contains(said.String(), end) {
				t.Fatalf("the log does not say how it ended (%q):\n%s", end, said.String())
			}
		})
	}
}

// #593: the deck says what Engine was doing with its jobs when a removal never came. It is kept on the request and logged; anything
// that could name a song or a path is dropped.
func TestStemsManagerKeepsWhatEngineWasDoing(t *testing.T) {
	for _, tc := range []struct{ said, kept string }{
		{"suspended=true running=0 jobs=1(Remove Stems)", "suspended=true running=0 jobs=1(Remove Stems)"},
		{"/media/STICK/Somebody - A Song.mp3", ""},
	} {
		g := newSMRig(t)
		var said bytes.Buffer
		log.SetOutput(&said)
		defer log.SetOutput(os.Stderr)
		g.postPinned(t, "recalculate", 2)
		req := g.nextPinned(t)
		if req == nil {
			t.Fatal("not handed out")
		}
		g.do(smReq("POST", "/v1/enginex/stems/requests/result", fmt.Sprintf(`{"id":%q,"status":"failed","reason":"no_answer","detail":%q}`, req.ID, tc.said), ""))
		var l struct {
			Requests []struct{ ID, Status, Detail string } `json:"requests"`
		}
		w := g.do(smReq("GET", "/api/stems/requests", "", ""))
		if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || len(l.Requests) != 1 || l.Requests[0].Detail != tc.kept {
			t.Fatalf("%q: listed %s, want detail %q", tc.said, w.Body.String(), tc.kept)
		}
		if line := "status=failed reason=no_answer " + tc.kept; !strings.Contains(said.String(), line) || tc.kept == "" && strings.Contains(said.String(), "Somebody") {
			t.Fatalf("%q: the log says %s", tc.said, said.String())
		}
	}
}
