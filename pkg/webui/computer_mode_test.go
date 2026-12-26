package webui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func mockCompatible(t *testing.T, board string) {
	t.Helper()
	file, was := filepath.Join(t.TempDir(), "compatible"), deviceCompatiblePath
	if err := os.WriteFile(file, []byte(board+"\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	deviceCompatiblePath = file
	t.Cleanup(func() { deviceCompatiblePath = was })
}

// #571: the choice is one word in a file of its own beside ui/, which the starter reads and takes back; never a line of settings.conf.
func TestComputerModeStartSetting_571(t *testing.T) {
	mockCompatible(t, "inmusic,nh10")
	root := t.TempDir()
	ui, file := filepath.Join(root, "ui"), filepath.Join(root, "start-computer-mode")
	if err := os.MkdirAll(ui, 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Config{UIDir: ui, StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	word := func() string { b, _ := os.ReadFile(file); return string(b) }
	if code, v := uiPost(t, srv.URL, "bootFilm=1"); code != 200 || v.ComputerModeStart != "off" || !v.Capabilities.ComputerMode || word() != "" {
		t.Fatalf("default: %d %q %v file %q", code, v.ComputerModeStart, v.Capabilities.ComputerMode, word())
	}
	for _, mode := range []string{"always", "next", "button"} {
		if code, v := uiPost(t, srv.URL, "computerModeStart="+mode); code != 200 || v.ComputerModeStart != mode || word() != mode+"\n" {
			t.Fatalf("%s: %d %q file %q", mode, code, v.ComputerModeStart, word())
		}
	}
	for _, bad := range []string{"computerModeStart=", "computerModeStart=1", "computerModeStart=Next", "computerModeStart=off&bootFilm=0"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 || word() != "button\n" {
			t.Errorf("%s: %d file %q", bad, code, word())
		}
	}
	// Another setting saved afterwards neither writes nor loses it, and the settings file never hears of it.
	if code, v := uiPost(t, srv.URL, "bootFilm=0"); code != 200 || v.ComputerModeStart != "button" {
		t.Fatalf("after another setting: %d %q", code, v.ComputerModeStart)
	}
	conf, _ := os.ReadFile(filepath.Join(ui, "settings.conf"))
	if !strings.Contains(string(conf), "boot_film=0") || regexp.MustCompile(`(?i)computer`).Match(conf) {
		t.Fatalf("settings.conf: %q", conf)
	}
	// The starter took "next" back: the console says Off, and nothing it saves later brings the wish back.
	if code, _ := uiPost(t, srv.URL, "computerModeStart=next"); code != 200 {
		t.Fatal(code)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if code, v := uiPost(t, srv.URL, "bootFilm=1"); code != 200 || v.ComputerModeStart != "off" || word() != "" {
		t.Fatalf("taken back: %d %q file %q", code, v.ComputerModeStart, word())
	}
	// A new choice counts, whatever a start that was cut short has left; off takes the file away, also when there is none.
	try := filepath.Join(root, ".start-computer-mode-try")
	if err := os.WriteFile(try, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := uiPost(t, srv.URL, "computerModeStart=always"); code != 200 {
		t.Fatal(code)
	}
	if _, err := os.Stat(try); !os.IsNotExist(err) {
		t.Errorf("the note of the cut start is still there: %v", err)
	}
	for range 2 {
		if code, v := uiPost(t, srv.URL, "computerModeStart=off"); code != 200 || v.ComputerModeStart != "off" || word() != "" {
			t.Fatalf("off: %d %q file %q", code, v.ComputerModeStart, word())
		}
	}
	// What the starter does not know is off here too.
	if err := os.WriteFile(file, []byte("sometimes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.computerModeStart(); got != "off" {
		t.Errorf("an unknown word reads as %q", got)
	}
}

// The 14 models with a 32-bit system have Computer Mode, the two 64-bit ones have not: no choice, and a request is refused.
func TestComputerModeStartModels_571(t *testing.T) {
	n := 0
	for _, prefix := range imagePrefixes {
		want := prefix != "PRIME4G2" && prefix != "SYSTEMONE"
		if got := boardCapabilities(prefix).ComputerMode; got != want {
			t.Errorf("%s: %v, want %v", prefix, got, want)
		}
		if want {
			n++
		}
	}
	if n != 14 || boardCapabilities("").ComputerMode {
		t.Errorf("%d models, unknown model %v", n, boardCapabilities("").ComputerMode)
	}
	mockCompatible(t, "inmusic,jp24")
	root := t.TempDir()
	ui := filepath.Join(root, "ui")
	if err := os.MkdirAll(ui, 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Config{UIDir: ui, StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	if code, _ := uiPost(t, srv.URL, "computerModeStart=always"); code != 400 {
		t.Errorf("a PRIME 4 G2 took it: %d", code)
	}
	if _, err := os.Stat(filepath.Join(root, "start-computer-mode")); !os.IsNotExist(err) {
		t.Error("and wrote the file")
	}
	if code, v := uiPost(t, srv.URL, "computerModeStart=off"); code != 200 || v.ComputerModeStart != "off" {
		t.Errorf("off on a PRIME 4 G2: %d %q", code, v.ComputerModeStart)
	}
}

// Another unit must not start as a controller because this one does.
func TestComputerModeStartIsNotCopied_571(t *testing.T) {
	for name, sent := range map[string]map[string]json.RawMessage{
		"another unit": copyUIForOthers(uiSettings{ComputerModeStart: "always"}), "undo": copyUIExport(uiSettings{ComputerModeStart: "always"})} {
		if _, ok := sent["computerModeStart"]; ok {
			t.Errorf("%s: in the settings copy", name)
		}
	}
	if _, _, err := copyUIMerge(uiSettings{}, map[string]json.RawMessage{"computerModeStart": json.RawMessage(`"always"`)}, "SCLIVE4"); err == nil {
		t.Error("accepted from a settings copy")
	}
}

// The Web Console: one row under Deck, Screen, in four languages, only where the unit has Computer Mode, and it sends the setting alone.
func TestConsoleComputerModeStart_571(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	screen := regexp.MustCompile(`(?s)<div class="pg" data-pg="screen".*?data-lack`).Find(page)
	row := regexp.MustCompile(`<div class="setting" id="computerModeStartRow" hidden>.*?<select id="computerModeStart" data-i18n-aria="tComputerModeStart">(.*?)</select></div>`).FindSubmatch(screen)
	if row == nil {
		t.Fatal("no row under Deck, Screen")
	}
	var offered []string
	for _, m := range regexp.MustCompile(`<option value="(\w+)" data-i18n="(\w+)">`).FindAllSubmatch(row[1], -1) {
		offered = append(offered, string(m[1]))
	}
	if strings.Join(offered, " ") != strings.Join(uiComputerModeStarts, " ") {
		t.Fatalf("offered %v, taken %v", offered, uiComputerModeStarts)
	}
	for _, key := range []string{"tComputerModeStart", "sComputerModeStart", "cmStartOff", "cmStartNext", "cmStartAlways", "cmStartButton"} {
		line := regexp.MustCompile(`(?m)^` + key + `:\[(.*)\],$`).FindSubmatch(page)
		if line == nil {
			t.Fatalf("no words for %s", key)
		}
		if n := len(regexp.MustCompile(`'(?:[^'\\]|\\.)+'`).FindAll(line[1], -1)); n != 4 {
			t.Errorf("%s has %d languages", key, n)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	change := regexp.MustCompile(`(?m)^\$\('computerModeStart'\)\.onchange=.*$`).Find(page)
	show := regexp.MustCompile(`(?m)^ \$\('computerModeStartRow'\)\.hidden=.*$`).Find(page)
	if change == nil || show == nil {
		t.Fatal("the row is not wired")
	}
	script := `const els={},$=id=>els[id]||(els[id]={}),sent=[],setVal=(id,v)=>{$(id).value=v};let shown=0;
const api=async(p,o)=>{sent.push(o.method+' '+p);return {}},showUI=()=>{shown++},action=f=>f();
const show=(v,caps)=>{` + string(show) + `};
` + string(change) + `
(async()=>{const out=[];
show({computerModeStart:'next'},{computerMode:true});out.push($('computerModeStartRow').hidden,$('computerModeStart').value);
show({},{});out.push($('computerModeStartRow').hidden,$('computerModeStart').value);
$('computerModeStart').value='always';$('computerModeStart').onchange();await 0;await 0;
console.log(JSON.stringify([out,sent,shown]))})()`
	b, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, b)
	}
	if got, want := strings.TrimSpace(string(b)), `[[false,"next",true,"off"],["POST ui?computerModeStart=always"],1]`; got != want {
		t.Errorf("the page: %s, want %s", got, want)
	}
}
