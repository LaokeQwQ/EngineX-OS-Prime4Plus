package webui

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/bridge/bridgetest"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

const changedMessage = "This drive has been taken out or changed in the meantime. Nothing was done."

func listedMount(t *testing.T, s *Server, name string) string {
	t.Helper()
	w := httptest.NewRecorder()
	s.dropDrivesGet(w, httptest.NewRequest("GET", "/api/drives", nil))
	var drives []struct{ Name, Mount string }
	if err := json.Unmarshal(w.Body.Bytes(), &drives); err != nil {
		t.Fatal(err)
	}
	for _, d := range drives {
		if d.Name == name {
			if d.Mount == "" {
				t.Error("no mount in", w.Body)
			}
			return d.Mount
		}
	}
	t.Fatalf("no drive %s in %s", name, w.Body)
	return ""
}

// Include the pending queue, import records, uploads and any backups as well as m.db.
func driveBytes(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			files[path] = ""
			return nil
		}
		b, err := os.ReadFile(path)
		files[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// #606: each writer must still work for the unit's clients that don't send a mount.
func TestDriveMountWrites(t *testing.T) {
	for _, route := range []string{"drop", "library/queue/discard", "traktor", "serato", "relocate", "rekordbox/writeback",
		"hotcues", "track-metadata", "library/save-queued", "beatgrid/repair", "library/analyze"} {
		for _, which := range []string{"wrong", "right", "absent"} {
			t.Run(route+"/"+which, func(t *testing.T) {
				s, name := seratoServer(t)
				defer s.Close()
				root := filepath.Join(s.mediaRoot(), name)
				if route == "rekordbox/writeback" {
					name = "EXPORT"
					root = filepath.Join(s.mediaRoot(), name)
					testfixture.LargeExport(t, root, 1)
					bridgetest.Import(t, root)
				}
				mount := ""
				if which == "right" {
					mount = listedMount(t, s, name)
				}
				if which == "wrong" {
					mount = "previous"
				}
				q := url.Values{"drive": {name}}
				body := map[string]any{"drive": name}
				if which != "absent" {
					q.Set("mount", mount)
					body["mount"] = mount
				}
				want := 200
				var handler http.HandlerFunc
				var result string
				var buf bytes.Buffer
				content := "application/json"
				switch route {
				case "drop":
					handler = s.drop
					mw := multipart.NewWriter(&buf)
					f, err := mw.CreateFormFile("file", "a.mp3")
					if err != nil {
						t.Fatal(err)
					}
					if _, err := f.Write([]byte("music")); err != nil {
						t.Fatal(err)
					}
					if err := mw.Close(); err != nil {
						t.Fatal(err)
					}
					content = mw.FormDataContentType()
					result = `"saved":["Wi-Fi Drop/`
				case "library/queue/discard", "library/save-queued":
					if err := enginedb.QueuePending(t.Context(), root, func(p *enginedb.Pending) {
						p.TrackMetadata = []enginedb.PendingTrackMetadata{{TrackID: 1, Genre: "House"}}
					}); err != nil {
						t.Fatal(err)
					}
					handler, result = s.queueDiscard, `"discarded":1`
					if route == "library/save-queued" {
						handler, result = s.saveQueued, `"saved":1`
					}
				case "traktor", "serato":
					if c, v := traktorCall(t, s.handleTraktorSettings, "POST", "/api/traktor", `{"enabled":true}`); c != 200 {
						t.Fatal(c, v)
					}
					handler, result = s.handleTraktorImport, `"imported":1`
					q.Set("program", route)
				case "relocate":
					if err := os.Rename(filepath.Join(root, "Music"), filepath.Join(root, "Moved")); err != nil {
						t.Fatal(err)
					}
					handler, result = s.relocate, `"applied":true`
					body["dryRun"] = false
				case "rekordbox/writeback":
					handler, result = s.handleRekordboxWriteback, `"tracksChecked":1`
				case "hotcues":
					if rep, err := enginedb.ImportTraktor(t.Context(), root, enginedb.TraktorOptions{}); err != nil || rep.Imported != 1 {
						t.Fatal(rep, err)
					}
					handler, result = s.handleHotCues, "new cue"
					body["trackId"], body["label"] = 1, "new cue"
				case "track-metadata":
					handler, result = s.handleTrackMetadata, "House"
					body["trackId"], body["genre"] = 1, "House"
				case "beatgrid/repair":
					handler, result = s.handleBeatgridRepair, `"state":"applied"`
					q.Set("track", "1")
					blob := auditBeatData(t)
					db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
					if err != nil {
						t.Fatal(err)
					}
					defer db.Close()
					if _, err := db.Exec(`INSERT INTO PerformanceData(trackId,beatData) VALUES(1,?) ON CONFLICT(trackId) DO UPDATE SET beatData=excluded.beatData`, blob); err != nil {
						t.Fatal(err)
					}
					beatgridProposals.Store(name+"/1", beatgridProposal{sha: enginedb.BeatDataSHA256(blob), anchors: []enginedb.GridAnchor{{SamplePos: 10}, {SamplePos: 44100*30 + 10, Beat: 60}}})
					defer beatgridProposals.Delete(name + "/1")
				case "library/analyze":
					handler, want = s.handleLibraryAnalyze, http.StatusAccepted
					delete(body, "drive")
					body["path"] = root
				}
				switch route {
				case "relocate", "hotcues", "track-metadata", "library/analyze":
					q = nil // JSON requests carry mount in the body alone.
					if err := json.NewEncoder(&buf).Encode(body); err != nil {
						t.Fatal(err)
					}
				}
				req := httptest.NewRequest("POST", "/api/"+route+"?"+q.Encode(), &buf)
				req.Header.Set("Content-Type", content)
				req.RemoteAddr = "127.0.0.1:1234"
				w := httptest.NewRecorder()
				before := driveBytes(t, root)
				handler(w, req)
				if which == "wrong" {
					if w.Code != 409 || strings.TrimSpace(w.Body.String()) != fmt.Sprintf(`{"error":%q}`, changedMessage) {
						t.Errorf("wrong mount: %d %s", w.Code, w.Body)
					}
					if !reflect.DeepEqual(before, driveBytes(t, root)) {
						t.Error("changed the drive")
					}
				} else if w.Code != want || !strings.Contains(w.Body.String(), result) {
					t.Fatalf("want %d with %q, got %d %s", want, result, w.Code, w.Body)
				}
			})
		}
	}
}

func TestDriveMountRelocatePreview(t *testing.T) {
	s, name, _ := traktorServer(t)
	defer s.Close()
	root := filepath.Join(s.mediaRoot(), name)
	if err := os.Rename(filepath.Join(root, "Music"), filepath.Join(root, "Moved")); err != nil {
		t.Fatal(err)
	}
	code, v := traktorCall(t, s.relocate, "POST", "/api/relocate", `{"dryRun":true}`)
	if code != 200 {
		t.Fatal(code, v)
	}
	d := v["drives"].([]any)[0].(map[string]any)
	if d["mount"] != listedMount(t, s, name) || d["name"] != name {
		t.Fatalf("preview %v", d)
	}
	other := filepath.Join(s.mediaRoot(), "OTHER")
	testlibrary.ExportDrive(t, other)
	if err := os.Rename(filepath.Join(other, "Music"), filepath.Join(other, "Moved")); err != nil {
		t.Fatal(err)
	}
	untouched := driveBytes(t, other)
	first := driveBytes(t, root)
	target := fmt.Sprintf(`{"name":%q,"mount":%q}`, name, d["mount"])
	for _, bad := range []string{`{"dryRun":false,"drive":"` + name + `","mount":null}`, `{"dryRun":false,"drive":"` + name + `","mount":""}`, `{"dryRun":false,"drives":null}`} {
		if c, got := traktorCall(t, s.relocate, "POST", "/api/relocate", bad); c != 400 && c != 409 {
			t.Fatal(c, got)
		}
	}
	for _, list := range []string{target + `,{"name":"OTHER","mount":"old"}`, `{"name":"gone","mount":"old"}`, ""} {
		c, got := traktorCall(t, s.relocate, "POST", "/api/relocate", `{"dryRun":false,"drives":[`+list+`]}`)
		if list == "" && c != 200 || list != "" && (c != 409 || got["error"] != changedMessage) {
			t.Fatal(c, got)
		}
		if !reflect.DeepEqual(first, driveBytes(t, root)) || !reflect.DeepEqual(untouched, driveBytes(t, other)) {
			t.Fatal("partial relocation")
		}
	}
	c, got := traktorCall(t, s.relocate, "POST", "/api/relocate", `{"dryRun":false,"drives":[`+target+`]}`)
	if c != 200 || len(got["drives"].([]any)) != 1 || reflect.DeepEqual(first, driveBytes(t, root)) || !reflect.DeepEqual(untouched, driveBytes(t, other)) {
		t.Fatal(c, got)
	}
}
