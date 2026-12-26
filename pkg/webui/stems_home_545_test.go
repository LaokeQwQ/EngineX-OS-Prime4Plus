package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// #545: Stems the deck makes can go to a folder of ours on the drive, which Engine DJ Desktop's "Export Stems" leaves alone. The library's own Stems
// folder, Engine's way, is the default and leaves no line in settings.conf.
func TestStemsHomeSetting_545(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if code, v := uiPost(t, srv.URL, "bpmDecimals=2"); code != 200 || v.StemsHome != "library" || strings.Contains(conf(), "stems_home") {
		t.Fatalf("default: code=%d %q conf=%q", code, v.StemsHome, conf())
	}
	if code, v := uiPost(t, srv.URL, "stemsHome=enginex"); code != 200 || v.StemsHome != "enginex" || !strings.Contains(conf(), "\nstems_home=enginex\n") {
		t.Fatalf("ours: code=%d %q conf=%q", code, v.StemsHome, conf())
	}
	fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer fresh.Close()
	if got := fresh.loadUI().StemsHome; got != "enginex" {
		t.Fatalf("not restored from settings.conf: %q", got)
	}
	before := conf()
	for _, bad := range []string{"stemsHome=", "stemsHome=1", "stemsHome=EngineX", "stemsHome=/data"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 || conf() != before {
			t.Errorf("%s: code=%d, file changed %v", bad, code, conf() != before)
		}
	}
	if code, v := uiPost(t, srv.URL, "stemsHome=library"); code != 200 || v.StemsHome != "library" || strings.Contains(conf(), "stems_home") {
		t.Fatalf("back: code=%d %q conf=%q", code, v.StemsHome, conf())
	}
}

// Settings Copy: older versions refuse a whole copy over a key they do not know, so the choice only travels where it says something, and a copy without
// it means Engine's way.
func TestStemsHomeCopy_545(t *testing.T) {
	for _, c := range []struct{ from, had string }{{"enginex", "library"}, {"library", "enginex"}, {"enginex", "enginex"}} {
		sent := copyUIForOthers(uiSettings{StemsTarget: "auto", StemsHome: c.from})
		raw, ok := sent["stemsHome"]
		if ok != (c.from == "enginex") {
			t.Errorf("%s is sent: %v", c.from, ok)
		}
		in := map[string]json.RawMessage{"stemsTarget": sent["stemsTarget"]}
		if ok {
			in["stemsHome"] = raw
		}
		if got, _, err := copyUIMerge(uiSettings{StemsHome: c.had}, in, "PRIME4"); err != nil || got.StemsHome != c.from {
			t.Errorf("%s over %s arrives as %q (%v)", c.from, c.had, got.StemsHome, err)
		}
	}
	if got, _, err := copyUIMerge(uiSettings{StemsHome: "enginex"}, map[string]json.RawMessage{"autoGain": json.RawMessage("true")}, "PRIME4"); err != nil || got.StemsHome != "enginex" {
		t.Errorf("changed by a copy that says nothing about Stems: %q %v", got.StemsHome, err)
	}
	if _, _, err := copyUIMerge(uiSettings{}, map[string]json.RawMessage{"stemsHome": json.RawMessage(`"/data"`)}, "PRIME4"); err == nil {
		t.Error("an unknown place was accepted")
	}
}

func TestConsoleStemsHome_545(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile(`(?s)<div class="pg" data-pg="stems" data-t="padStems".*?data-lack`).Find(page)
	if !strings.Contains(string(row), `<select id="stemsHome" data-i18n-aria="tStemsHome"><option value="library" data-i18n="stemsHomeLibrary"></option><option value="enginex" data-i18n="stemsHomeOurs"></option></select>`) {
		t.Fatal("no choice under Deck, Stems")
	}
	for _, key := range []string{"tStemsHome", "sStemsHome", "stemsHomeLibrary", "stemsHomeOurs"} {
		line := regexp.MustCompile(`(?m)^` + key + `:\[(.*)\],$`).FindSubmatch(page)
		if line == nil {
			t.Fatalf("no words for %s", key)
		}
		if n := len(regexp.MustCompile(`'(?:[^'\\]|\\.)+'`).FindAll(line[1], -1)); n != 4 {
			t.Errorf("%s has %d languages", key, n)
		}
	}
	for _, line := range []string{`(?m)^ setVal\('stemsHome',`, `(?m)^\$\('stemsHome'\)\.onchange=.*stemsHome:`} {
		if !regexp.MustCompile(line).Match(page) {
			t.Errorf("the page lacks %s", line)
		}
	}
}

func shOurs(t *testing.T, g *smRig) string {
	t.Helper()
	dir := stems.Dir(filepath.Dir(g.usb), true)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A sync from the computer empties the Stems folder. What lies in ours is still listed under its track, and the library's own file comes first.
func TestStemsManagerKnowsOurFolder_545(t *testing.T) {
	g := newSMRig(t)
	ours := shOurs(t, g)
	was := g.files(t, "")
	slPut(t, ours, smDeckStem)
	both := g.files(t, "")
	if len(both) != len(was) {
		t.Fatalf("the same name in both folders is %d rows instead of %d", len(both), len(was))
	}
	if err := os.RemoveAll(g.usb); err != nil { // "Export Stems"
		t.Fatal(err)
	}
	var resp struct {
		Files []struct {
			Drive, Filename, Title string
			Ours, Renderable       bool
			TrackID                int64 `json:"trackId"`
		} `json:"files"`
	}
	w := g.do(smReq("GET", "/api/stems/files", "", ""))
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != http.StatusOK {
		t.Fatal(w.Code, err)
	}
	var usb []string
	for _, f := range resp.Files {
		if f.Drive != "USB_DJ" {
			continue
		}
		usb = append(usb, f.Filename)
		if !f.Ours || !f.Renderable || f.TrackID != 1 || f.Title != "One More Time" {
			t.Errorf("our file is listed as %+v", f)
		}
	}
	if !slices.Equal(usb, []string{smDeckStem}) {
		t.Fatalf("after the sync the drive lists %v", usb)
	}
	sig := g.s.stemsSourcesSignature()
	slPut(t, ours, smOwnStem)
	if later := time.Now().Add(time.Hour); os.Chtimes(ours, later, later) != nil { // a folder's time may be coarse
		t.Fatal("no time")
	}
	if g.s.stemsSourcesSignature() == sig {
		t.Error("a new file in our folder does not make the deck look again")
	}
}

// A folder that leads elsewhere is not ours.
func TestStemsManagerRefusesALinkedFolder_545(t *testing.T) {
	g := newSMRig(t)
	elsewhere := t.TempDir()
	slPut(t, elsewhere, smDeckStem)
	lib := filepath.Dir(g.usb)
	if err := os.Mkdir(filepath.Join(lib, ".enginex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, stems.Dir(lib, true)); err != nil {
		t.Skip(err)
	}
	if err := stems.VerifyStemsDir(lib, stems.Dir(lib, true)); err == nil {
		t.Fatal("a link passes for our folder")
	}
}

// Something else in the place of our folder must not cost the DJ the library's own Stems: they are listed, and a Recalculate goes on
// after the old ones are gone.
func TestStemsManagerWithoutAFolderOfOurs_545(t *testing.T) {
	for what, spoil := range map[string]func(lib string) error{
		"a file for .enginex": func(lib string) error { return os.WriteFile(filepath.Join(lib, ".enginex"), []byte("x"), 0o644) },
		"a file for .enginex/stems": func(lib string) error {
			return errors.Join(os.Mkdir(filepath.Join(lib, ".enginex"), 0o755), os.WriteFile(stems.Dir(lib, true), []byte("x"), 0o644))
		},
		"a link for .enginex/stems": func(lib string) error {
			return errors.Join(os.Mkdir(filepath.Join(lib, ".enginex"), 0o755), os.Symlink(t.TempDir(), stems.Dir(lib, true)))
		},
		"a link for .enginex": func(lib string) error {
			other := t.TempDir()
			return errors.Join(os.Mkdir(filepath.Join(other, "stems"), 0o755), os.Symlink(other, filepath.Join(lib, ".enginex")))
		},
	} {
		t.Run(what, func(t *testing.T) {
			g := newSMRig(t)
			was := g.files(t, "")
			if err := spoil(filepath.Dir(g.usb)); err != nil {
				t.Fatal(err)
			}
			if now := g.files(t, ""); len(now) != len(was) {
				t.Fatalf("%d files are listed instead of %d", len(now), len(was))
			}
			q := g.recalculateAndRemove(t, 1, smDeckStem)
			w := g.do(smReq("POST", "/v1/enginex/stems/requests/verify", fmt.Sprintf(`{"id":%q,"requireRemoved":true}`, q.ID), ""))
			if !strings.Contains(w.Body.String(), `"removed":true`) {
				t.Fatalf("after the removal: %s", w.Body.String())
			}
		})
	}
}

func TestStemsManagerDeletesALeftOverOfOurFolder_545(t *testing.T) {
	g, gone := slRig(t)
	ours := shOurs(t, g)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	mine := slPut(t, ours, slGone)
	keep := slPut(t, ours, smOwnStem)
	f := slList(t, g)["USB_DJ/"+slGone]
	if !f.Leftover || f.Token == "" {
		t.Fatalf("our left-over file is %+v", f)
	}
	if r := slDelete(t, g, f); !slices.Equal(r.Deleted, []string{f.Token}) || slExists(mine) || !slExists(keep) {
		t.Fatalf("delete = %+v; still there: %v, the other one: %v", r, slExists(mine), slExists(keep))
	}
}
