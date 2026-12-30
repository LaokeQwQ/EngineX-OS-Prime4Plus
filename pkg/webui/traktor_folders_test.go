package webui

// #505: the "Browse" button of the Traktor / Serato import. Requests go through the server's route
// table, as a signed-in page's do; the sign-in in front of it has its own test below.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

type folderAnswer struct {
	Folders []string `json:"folders"`
	More    bool     `json:"more"`
	Error   string   `json:"error"`
}

func askFolders(t *testing.T, s *Server, query string) (int, folderAnswer, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/traktor/folders?"+query, nil)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	var v folderAnswer
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v, w.Body.String()
}

func inFolder(drive, folder string) string {
	return "drive=" + url.QueryEscape(drive) + "&folder=" + url.QueryEscape(folder)
}

func makeFolders(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(n)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// Names as DJs write them: umlauts, Chinese, emoji, spaces at either end, % # & + ?.
var oddFolders = []string{" spaced ", "100% #1 & + ?", "Müller Söhne", "中文 歌单", "🔥 bangers"}

func TestImportFolderListShowsOneLevelOfFolderNames(t *testing.T) {
	s, drive, _ := traktorServer(t)
	root := filepath.Join(s.mediaRoot(), drive)
	for _, n := range oddFolders {
		makeFolders(t, root, "Music/Sets/"+n+"/deeper")
	}
	makeFolders(t, root, "PIONEER/rekordbox", "Pioneer DJ", "System Volume Information", "$RECYCLE.BIN", "lost+found",
		".Trashes", ".hidden", "Music/.hidden", "Engine Library/Music/Artist")

	code, v, body := askFolders(t, s, inFolder(drive, ""))
	if want := []string{"Engine Library/Music", "Music", "Pioneer DJ"}; code != 200 || !slices.Equal(v.Folders, want) || v.More {
		t.Fatalf("the drive: %d %s", code, body)
	}
	// Folders only, not the song in there, one level.
	if code, v, body = askFolders(t, s, inFolder(drive, "Music")); code != 200 || !slices.Equal(v.Folders, []string{"Sets"}) {
		t.Fatalf("Music: %d %s", code, body)
	}
	code, v, body = askFolders(t, s, inFolder(drive, "Music/Sets"))
	got := slices.Clone(v.Folders)
	slices.Sort(got)
	want := slices.Clone(oddFolders)
	slices.Sort(want)
	if code != 200 || !slices.Equal(got, want) {
		t.Fatalf("Music/Sets: %d %q", code, got)
	}
	// Every name asks for its own folder again exactly as it came.
	for _, n := range v.Folders {
		if code, sub, body := askFolders(t, s, inFolder(drive, "Music/Sets/"+n)); code != 200 || !slices.Equal(sub.Folders, []string{"deeper"}) {
			t.Fatalf("%q: %d %s", n, code, body)
		}
	}
	if code, v, body = askFolders(t, s, inFolder(drive, "Engine Library/Music")); code != 200 || !slices.Equal(v.Folders, []string{"Artist"}) {
		t.Fatalf("Engine DJ's music: %d %s", code, body)
	}
}

func TestImportFolderListStaysInsideTheDrive(t *testing.T) {
	s, drive, _ := traktorServer(t)
	root := filepath.Join(s.mediaRoot(), drive)
	outside := t.TempDir()
	makeFolders(t, outside, "secret/inner")
	makeFolders(t, root, "PIONEER/secret", "Engine Library/Database2/secret", "Music/in")
	up, err := filepath.Rel(filepath.Join(root, "Music"), outside)
	if err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"out": outside, "Music/up": up, "Music/top": "/", "loop": "loop"} {
		if err := os.Symlink(to, filepath.Join(root, filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
	}
	// A link is never listed.
	if code, v, body := askFolders(t, s, inFolder(drive, "Music")); code != 200 || !slices.Equal(v.Folders, []string{"in"}) {
		t.Fatalf("Music: %d %s", code, body)
	}
	if code, v, body := askFolders(t, s, inFolder(drive, "")); code != 200 || slices.Contains(v.Folders, "out") || slices.Contains(v.Folders, "loop") {
		t.Fatalf("top: %d %s", code, body)
	}
	for _, folder := range []string{"..", "../..", "Music/..", "Music/../..", "Music/../../" + filepath.Base(outside), "/", "/etc", outside,
		"./Music", "Music/", "Music//in", "out", "out/secret", "Music/up", "Music/up/secret", "Music/top", "Music/top/etc", "loop", "loop/x",
		"PIONEER", "pioneer", "PIONEER.", "PIONEER/secret", "Engine Library", "Engine Library/Database2", "Engine Library/Music/../Database2",
		"%2e%2e", "%2e%2e%2f%2e%2e", "..\\..", "Music\x00/..", "\xc0\xae\xc0\xae", "．．", "Music/in/nothing", "a.mp3", "Music/a.mp3"} {
		code, v, body := askFolders(t, s, inFolder(drive, folder))
		if code == 200 || len(v.Folders) != 0 || v.Error == "" || strings.Contains(body, "secret") {
			t.Errorf("folder %q: %d %s", folder, code, body)
		}
	}
	// Once decoded by the query string is all the decoding there is.
	if code, _, body := askFolders(t, s, "drive="+drive+"&folder=%2e%2e%2f%2e%2e"); code != http.StatusBadRequest {
		t.Errorf("encoded dots: %d %s", code, body)
	}
	for _, d := range []string{"", ".", "..", "../" + drive, drive + "/Music", outside, "no-such-drive"} {
		code, v, body := askFolders(t, s, inFolder(d, ""))
		if code == 200 || v.Error == "" || len(v.Folders) != 0 {
			t.Errorf("drive %q: %d %s", d, code, body)
		}
	}
	// A link in the media root is not a drive.
	if err := os.Symlink(outside, filepath.Join(s.mediaRoot(), "linked")); err != nil {
		t.Fatal(err)
	}
	if code, _, body := askFolders(t, s, inFolder("linked", "")); code == 200 {
		t.Errorf("a linked drive: %d %s", code, body)
	}
}

func TestImportFolderListSaysWhatIsGoneAndWhatIsLeftOut(t *testing.T) {
	s, drive, _ := traktorServer(t)
	root := filepath.Join(s.mediaRoot(), drive)
	if code, v, _ := askFolders(t, s, inFolder(drive, "Music/pulled")); code != 404 || v.Error != "the folder is not there" {
		t.Fatalf("a folder that is gone: %d %+v", code, v)
	}
	for i := range 1100 {
		makeFolders(t, root, fmt.Sprintf("many/%04d", i))
	}
	if code, v, _ := askFolders(t, s, inFolder(drive, "many")); code != 200 || len(v.Folders) != 1000 || !v.More {
		t.Fatalf("thousands: %d, %d folders, more=%v", code, len(v.Folders), v.More)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if code, v, _ := askFolders(t, s, inFolder(drive, "many")); code != 404 || v.Error != "the drive is no longer there" {
		t.Fatalf("a drive that is gone: %d %+v", code, v)
	}
}

// The whole way: browse two levels down into a folder with an umlaut, preview, and only its
// songs are looked at. A folder ending in a space is taken as it is.
func TestImportOfAFolderPickedWithBrowse(t *testing.T) {
	for _, picked := range []string{"Müller Söhne 100% #1", "trailing space ", "中文 🔥"} {
		t.Run(picked, func(t *testing.T) {
			s, drive, _ := traktorServer(t) // Music/a.mp3 lies outside the picked folder
			root := filepath.Join(s.mediaRoot(), drive)
			makeFolders(t, root, "Music/Sets/"+picked)
			tree := tf.TraktorSample()
			if err := os.WriteFile(filepath.Join(root, "Music", "Sets", picked, "b.mp3"), tf.TraktorMP3(&tree, 40, 576), 0o644); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`INSERT INTO Track(id,path,filename) VALUES(2,?,'b.mp3')`, "../Music/Sets/"+picked+"/b.mp3"); err != nil {
				t.Fatal(err)
			}
			at := ""
			for _, step := range []string{"Music", "Sets", picked} {
				code, v, body := askFolders(t, s, inFolder(drive, at))
				if code != 200 || !slices.Contains(v.Folders, step) {
					t.Fatalf("browse %q: %d %s", at, code, body)
				}
				at = strings.TrimPrefix(at+"/"+step, "/")
			}
			if code, v := traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true}`); code != 200 {
				t.Fatalf("enable: %d %v", code, v)
			}
			code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?preview=1&"+inFolder(drive, at), "")
			tracks, _ := v["tracks"].([]any)
			if code != 200 || v["checked"] != float64(1) || v["preview"] != float64(1) || len(tracks) != 1 ||
				tracks[0].(map[string]any)["path"] != "../Music/Sets/"+picked+"/b.mp3" {
				t.Fatalf("preview: %d %v", code, v)
			}
		})
	}
}

func TestImportFolderListOfTheNAS(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), MediaRoot: t.TempDir(), HTTP: http.DefaultClient}, nil)
	s.tidal.mu.Lock()
	for i, id := range []string{"Sets/Müller 100%/a.mp3", "Sets/Müller 100%/b.mp3", "Sets/ spaced /c.mp3", "Sets/top.mp3",
		"Other/d.mp3", "Lossless/e.flac", ".hidden/f.mp3"} {
		s.tidal.tracks[int64(100+i)] = trackRef{track: providers.Track{ID: id, Title: id, Provider: "smb"}, session: nasScope}
	}
	s.tidal.mu.Unlock()
	for folder, want := range map[string][]string{"": {"Other", "Sets"}, "Sets": {" spaced ", "Müller 100%"}, "Sets/ spaced ": {},
		"..": {}, "Nowhere": {}} {
		code, v, body := askFolders(t, s, "source=nas&folder="+url.QueryEscape(folder))
		if code != 200 || !slices.Equal(v.Folders, want) {
			t.Errorf("NAS %q: %d %s", folder, code, body)
		}
	}
	for folder, n := range map[string]int{"Sets": 4, "Sets/ spaced ": 1, "Sets/Müller 100%": 2} {
		if got := len(s.traktorNASRemotes(folder)); got != n {
			t.Errorf("import under %q: %d tracks, want %d", folder, got, n)
		}
	}
}

// A WebDAV server names its files by escaped addresses. They were decoded twice: "Mix%20A" was shown as a second "Mix A", so that an
// import of the one took the songs of both, and "100% Hits" stood there as "100%25%20Hits" (#606).
func TestImportFolderNamesOfAWebDAVServer(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), MediaRoot: t.TempDir(), HTTP: http.DefaultClient}, nil)
	folders := []string{"100% Hits", "Mix A", "Mix%20A", "Müller+Söhne"}
	s.tidal.mu.Lock()
	for i, folder := range folders {
		href := (&url.URL{Path: "/Sets/" + folder + "/a.mp3"}).EscapedPath()
		s.tidal.tracks[int64(100+i)] = trackRef{track: providers.Track{ID: href, Title: "a", Provider: webdavScope}, session: webdavScope}
	}
	s.tidal.mu.Unlock()
	if code, v, body := askFolders(t, s, "source=nas&folder=Sets"); code != 200 || !slices.Equal(v.Folders, folders) {
		t.Errorf("folders of the server: %d %s", code, body)
	}
	for _, folder := range folders {
		if got := s.traktorNASRemotes("Sets/" + folder); len(got) != 1 || got[0].Name != "/Sets/"+folder+"/a.mp3" {
			t.Errorf("import under %q: %+v", folder, got)
		}
	}
}

// Same sign-in as the import itself: a stranger on the network gets the same answer from both.
func TestImportFolderListNeedsTheSameSignIn(t *testing.T) {
	s, drive, _ := traktorServer(t)
	call := func(method, target string) int {
		req := httptest.NewRequest(method, target, nil)
		req.RemoteAddr = "192.0.2.7:40000"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code
	}
	imp, list := call(http.MethodPost, "/api/traktor/import?preview=1&drive="+drive), call(http.MethodGet, "/api/traktor/folders?drive="+drive)
	if list != imp || list < 400 {
		t.Fatalf("import %d, folders %d", imp, list)
	}
}

// A folder name may end or begin with a space; what is typed with stray spaces is still trimmed.
func TestImportFolderNameWithSpacesAtItsEnds(t *testing.T) {
	s, drive, _ := traktorServer(t) // Music/a.mp3
	root := filepath.Join(s.mediaRoot(), drive)
	makeFolders(t, root, "Sets ")
	tree := tf.TraktorSample()
	if err := os.WriteFile(filepath.Join(root, "Sets ", "b.mp3"), tf.TraktorMP3(&tree, 40, 576), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename) VALUES(2,'../Sets /b.mp3','b.mp3')`); err != nil {
		t.Fatal(err)
	}
	if code, v := traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true}`); code != 200 {
		t.Fatalf("enable: %d %v", code, v)
	}
	for folder, path := range map[string]string{"Sets ": "../Sets /b.mp3", "  Music  ": "../Music/a.mp3"} {
		code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?preview=1&"+inFolder(drive, folder), "")
		tracks, _ := v["tracks"].([]any)
		if code != 200 || v["checked"] != float64(1) || len(tracks) != 1 || tracks[0].(map[string]any)["path"] != path {
			t.Errorf("folder %q: %d %v", folder, code, v)
		}
	}
}
