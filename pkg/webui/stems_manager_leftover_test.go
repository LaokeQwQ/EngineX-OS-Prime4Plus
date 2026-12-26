package webui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// #538: a Stems file whose song is in no library any more cannot be removed by the deck (Engine acts on tracks, and there
// is no track), so the Console deletes it itself. It may do that only with proof: any row anywhere that could mean the file,
// or anything that cannot be read, keeps it.

const slGone = "7 " + smUSBUUID + ".stems"

type slFile struct {
	Drive         string `json:"drive"`
	Filename      string `json:"filename"`
	LibraryUUID   string `json:"libraryUuid"`
	OriginTrackID int64  `json:"originTrackId"`
	Renderable    bool   `json:"renderable"`
	Leftover      bool   `json:"leftover"`
	Token         string `json:"token"`
	BlockedReason string `json:"blockedReason"`
}

func slPut(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("stem-"+name), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func slList(t *testing.T, g *smRig) map[string]slFile {
	t.Helper()
	w := g.do(smReq("GET", "/api/stems/files", "", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("GET files = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Files []slFile `json:"files"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	out := map[string]slFile{}
	for _, f := range resp.Files {
		out[f.Drive+"/"+f.Filename] = f
	}
	return out
}

type slResult struct {
	Deleted  []string `json:"deleted"`
	Rejected []struct {
		Token  string `json:"token"`
		Reason string `json:"reason"`
	} `json:"rejected"`
}

func slDelete(t *testing.T, g *smRig, f slFile) slResult {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"items": []map[string]any{{"libraryUuid": f.LibraryUUID, "originTrackId": f.OriginTrackID, "token": f.Token}}})
	w := g.do(smReq("POST", "/api/stems/leftovers", string(body), ""))
	if w.Code != http.StatusOK {
		t.Fatalf("POST leftovers = %d: %s", w.Code, w.Body.String())
	}
	var r slResult
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func slExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func slSQL(t *testing.T, path string, queries ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// slRig is the Stems Manager rig with one left-over file on the USB drive.
func slRig(t *testing.T) (*smRig, string) {
	t.Helper()
	g := newSMRig(t)
	g.s.stemsMgr.mountStamp = func(string) string { return "mount-1" }
	g.s.cfg.USBPreparingPath = filepath.Join(t.TempDir(), "usb-preparing")
	return g, slPut(t, g.usb, slGone)
}

func (g *smRig) slDB() string { return filepath.Join(filepath.Dir(g.usb), "Database2", "m.db") }

func TestStemsManagerDeletesALeftOverFileAndNothingElse(t *testing.T) {
	g, gone := slRig(t)
	// A file named by Engine DJ Desktop whose song is in no library either.
	desk := slPut(t, g.usb, "501 "+smDesktop+".stems")
	before, _ := os.ReadDir(g.usb)
	list := slList(t, g)
	for _, name := range []string{slGone, "501 " + smDesktop + ".stems"} {
		f := list["USB_DJ/"+name]
		if !f.Leftover || f.Token == "" || f.Renderable || f.BlockedReason != "" {
			t.Fatalf("%s: %+v, want a left-over row with a token and no track actions", name, f)
		}
	}
	for _, name := range []string{smDeckStem, smOwnStem, smDeskStem} {
		if f := list["USB_DJ/"+name]; f.Leftover {
			t.Fatalf("%s belongs to a song and must not be a left-over: %+v", name, f)
		}
	}
	f := list["USB_DJ/"+slGone]
	r := slDelete(t, g, f)
	if !slices.Equal(r.Deleted, []string{f.Token}) || len(r.Rejected) != 0 {
		t.Fatalf("delete = %+v, want the one token deleted", r)
	}
	if slExists(gone) {
		t.Fatal("the left-over file is still there")
	}
	after, _ := os.ReadDir(g.usb)
	if len(after) != len(before)-1 || !slExists(desk) {
		t.Fatalf("Stems folder went from %d to %d files, want exactly the one gone", len(before), len(after))
	}
	// The same token again: nothing is there to act on.
	if r := slDelete(t, g, f); len(r.Deleted) != 0 || len(r.Rejected) != 1 || r.Rejected[0].Reason != stemsWhyChanged {
		t.Fatalf("second delete = %+v, want changed", r)
	}
}

func TestStemsManagerKeepsAFileAnyLibraryMayStillMean(t *testing.T) {
	track := func(id, originID int64, originUUID string) string {
		return fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, originTrackId, originDatabaseUuid) VALUES(%d, '../Music/x%d.mp3', 'x%d.mp3', 'x', %d, '%s')`,
			id, id, id, originID, originUUID)
	}
	const other = "55555555-aaaa-bbbb-cccc-666666666666"
	for name, setup := range map[string]func(t *testing.T, g *smRig){
		// Another drive's library carries this one's UUID (a copied stick) and has the track.
		"second library with the same UUID": func(t *testing.T, g *smRig) {
			smDrive(t, g.media, "COPY", smUSBUUID, track(7, 7, smUSBUUID))
		},
		"a track of another drive came from it": func(t *testing.T, g *smRig) {
			smDrive(t, g.media, "OTHER", other, track(3, 7, smUSBUUID))
		},
		"same number, origin elsewhere": func(t *testing.T, g *smRig) {
			slSQL(t, g.slDB(), track(7, 700, other))
		},
		// A streamed song is only in the streaming database beside m.db.
		"a streamed row": func(t *testing.T, g *smRig) {
			slSQL(t, filepath.Join(filepath.Dir(g.slDB()), "stm.db"), `CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)`,
				fmt.Sprintf(`INSERT INTO Information VALUES(1, '%s')`, other), `CREATE TABLE Track (id INTEGER PRIMARY KEY, uri TEXT)`,
				`INSERT INTO Track VALUES(7, 'streaming://TIDAL/Track/1')`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			g, gone := slRig(t)
			row := slList(t, g)["USB_DJ/"+slGone]
			if !row.Leftover {
				t.Fatalf("precondition: %+v", row)
			}
			setup(t, g)
			// Listed again, the file is not offered; and the row the DJ saw before must not delete it either.
			f, listed := slList(t, g)["USB_DJ/"+slGone]
			if listed && f.Leftover {
				t.Fatalf("still offered: %+v", f)
			}
			r := slDelete(t, g, row)
			if len(r.Deleted) != 0 || !slExists(gone) {
				t.Fatalf("deleted a file a library may mean: %+v", r)
			}
		})
	}
}

func TestStemsManagerKeepsTheFileWhenInDoubt(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		setup        func(t *testing.T, g *smRig)
	}{
		{"read-only drive", "read_only", func(t *testing.T, g *smRig) {
			g.s.stemsMgr.readOnly = func(string) bool { return true }
		}},
		{"unknown mount", "drive_unverified", func(t *testing.T, g *smRig) {
			g.s.stemsMgr.mountStamp = func(string) string { return "" }
		}},
		{"drive being prepared", "leftover_preparing", func(t *testing.T, g *smRig) {
			if err := os.WriteFile(g.s.cfg.USBPreparingPath, []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"library with no songs yet", "leftover_empty", func(t *testing.T, g *smRig) {
			slSQL(t, g.slDB(), `DELETE FROM Track`)
		}},
		{"another library cannot be read", "leftover_unreadable", func(t *testing.T, g *smRig) {
			p := filepath.Join(g.media, "SD_DJ", "Engine Library", "Database2", "m.db")
			if err := os.WriteFile(p, []byte("not a database, long enough to be read as one and refused by SQLite"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"a write not finished", "leftover_unreadable", func(t *testing.T, g *smRig) {
			slPut(t, filepath.Dir(g.slDB()), "m.db-journal")
		}},
		// A library that lost its UUID cannot tell which file names are its own.
		{"library with an empty UUID", "leftover_unreadable", func(t *testing.T, g *smRig) {
			slSQL(t, g.slDB(), `UPDATE Information SET uuid=''`)
		}},
		{"library with no UUID", "leftover_unreadable", func(t *testing.T, g *smRig) {
			slSQL(t, g.slDB(), `UPDATE Information SET uuid=NULL`)
		}},
		// The mount changed after the DJ saw the list: a stick was pulled and put back, or another one took its place.
		{"another mount", "", func(t *testing.T, g *smRig) {
			g.s.stemsMgr.mountStamp = func(string) string { return "mount-2" }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, gone := slRig(t)
			row := slList(t, g)["USB_DJ/"+slGone]
			if !row.Leftover {
				t.Fatalf("precondition: %+v", row)
			}
			tc.setup(t, g)
			if f, ok := slList(t, g)["USB_DJ/"+slGone]; ok && (f.Leftover != (tc.reason == "") || f.BlockedReason != tc.reason) {
				t.Fatalf("listed %+v, want not offered with reason %q", f, tc.reason)
			}
			r := slDelete(t, g, row)
			if len(r.Deleted) != 0 || len(r.Rejected) != 1 || !slExists(gone) {
				t.Fatalf("delete = %+v (file there: %v), want refused", r, slExists(gone))
			}
		})
	}
}

func TestStemsManagerKeepsALeftOverFileThatIsOpenOrNotTheOneListed(t *testing.T) {
	g, gone := slRig(t)
	row := slList(t, g)["USB_DJ/"+slGone]
	held, err := os.Open(gone)
	if err != nil {
		t.Fatal(err)
	}
	r := slDelete(t, g, row)
	held.Close()
	if len(r.Deleted) != 0 || len(r.Rejected) != 1 || r.Rejected[0].Reason != "leftover_in_use" || !slExists(gone) {
		t.Fatalf("delete while open = %+v, want leftover_in_use", r)
	}
	// Another file under the same name (another stick, a new render) is not the one the DJ saw.
	if err := os.WriteFile(gone, []byte("a different and longer file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := slDelete(t, g, row); len(r.Deleted) != 0 || !slExists(gone) {
		t.Fatalf("deleted a file that changed: %+v", r)
	}
	// A link in its place: neither the link's target nor the link goes.
	target := slPut(t, filepath.Dir(g.usb), "elsewhere.bin")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, gone); err != nil {
		t.Fatal(err)
	}
	if r := slDelete(t, g, row); len(r.Deleted) != 0 || !slExists(gone) || !slExists(target) {
		t.Fatalf("acted on a link: %+v", r)
	}
}

func TestStemsManagerLeftOverRouteRefusesOthers(t *testing.T) {
	g, gone := slRig(t)
	row := slList(t, g)["USB_DJ/"+slGone]
	body := fmt.Sprintf(`{"items":[{"libraryUuid":%q,"originTrackId":7,"token":%q}]}`, row.LibraryUUID, row.Token)
	if w := g.do(smReq("POST", "/api/stems/leftovers", body, "http://evil.example")); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin = %d", w.Code)
	}
	// A file whose name Engine did not make is never deleted here.
	odd := slPut(t, g.usb, "my set.stems")
	f := slList(t, g)["USB_DJ/my set.stems"]
	if f.Leftover || f.BlockedReason != "leftover_name" {
		t.Fatalf("odd name: %+v", f)
	}
	// A file of a song that is there has no token this route accepts.
	real := slList(t, g)["USB_DJ/"+smOwnStem]
	if r := slDelete(t, g, real); len(r.Deleted) != 0 || !slExists(filepath.Join(g.usb, smOwnStem)) {
		t.Fatalf("deleted a song's Stems: %+v", r)
	}
	if !slExists(gone) || !slExists(odd) {
		t.Fatal("something was deleted")
	}
}
