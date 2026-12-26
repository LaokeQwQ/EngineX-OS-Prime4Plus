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

// #547: the official microphone echo of PRIME 4 G2 and SYSTEM ONE on the lead deck's beat. Off (the official speed) is the default and writes no line.
func TestMicEchoBeatsSetting_547(t *testing.T) {
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if v := ui.loadUI(); v.MicEchoBeats != "off" {
		t.Fatalf("default: %q", v.MicEchoBeats)
	}
	if code, _ := uiPost(t, srv.URL, "micFxBeats=0.75"); code != 200 || strings.Contains(conf(), "mic_echo_beats") {
		t.Fatalf("another setting wrote it: %d %q", code, conf())
	}
	for _, beats := range []string{"0.25", "0.5", "0.75", "1"} {
		if code, v := uiPost(t, srv.URL, "micEchoBeats="+beats); code != 200 || v.MicEchoBeats != beats || v.MicFXBeats != "0.75" || !strings.Contains(conf(), "\nmic_echo_beats="+beats+"\n") {
			t.Fatalf("%s: %d %q %q", beats, code, v.MicEchoBeats, conf())
		}
		if again := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI(); again.MicEchoBeats != beats {
			t.Fatalf("%s is lost over a restart: %q", beats, again.MicEchoBeats)
		}
	}
	before := conf()
	for _, bad := range []string{"micEchoBeats=", "micEchoBeats=2", "micEchoBeats=1/4", "micEchoBeats=0", "micEchoBeats=1&micFx=x"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 || conf() != before {
			t.Errorf("%s: %d, file changed %v", bad, code, conf() != before)
		}
	}
	if code, v := uiPost(t, srv.URL, "micEchoBeats=off"); code != 200 || v.MicEchoBeats != "off" || strings.Contains(conf(), "mic_echo_beats") {
		t.Fatalf("taken back: %d %q", code, conf())
	}
}

// Only the two models whose Engine has that echo open for everybody have it, and a copy of settings carries it only where it says something:
// an older version refuses a whole copy over a key it does not know.
func TestMicEchoBeatsModelsAndCopy_547(t *testing.T) {
	for board := range uiBoardNames(t) {
		if got, want := boardCapabilities(board).MicEchoBeats, board == "PRIME4G2" || board == "SYSTEMONE"; got != want {
			t.Errorf("%s: %v", board, got)
		}
	}
	v := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil).loadUI()
	if _, ok := copyUIForOthers(v)["micEchoBeats"]; ok {
		t.Error("the official speed is sent")
	}
	on := v
	on.MicEchoBeats = "0.75"
	sent := copyUIForOthers(on)
	if string(sent["micEchoBeats"]) != `"0.75"` {
		t.Fatalf("not sent: %s", sent["micEchoBeats"])
	}
	for board, want := range map[string]string{"PRIME4G2": "0.75", "SYSTEMONE": "0.75", "SCLIVE4": "off", "PRIME4": "off"} {
		if got, _, err := copyUIMerge(v, sent, board); err != nil || got.MicEchoBeats != want {
			t.Errorf("%s has %q (%v)", board, got.MicEchoBeats, err)
		}
	}
	if _, _, err := copyUIMerge(v, map[string]json.RawMessage{"micEchoBeats": json.RawMessage(`"2"`)}, "PRIME4G2"); err == nil {
		t.Error("a part of a beat that is not offered is accepted")
	}
}

// uiBoardNames are the names this file's rules know a model by.
func uiBoardNames(t *testing.T) map[string]bool {
	t.Helper()
	names := map[string]bool{"PRIME4G2": true, "SYSTEMONE": true, "PRIME4": true, "PRIME4PLUS": true}
	for _, m := range []map[string]bool{playerBoards, mixstreamBoards, az04Boards, headphoneGainBoards} {
		for board := range m {
			names[board] = true
		}
	}
	return names
}

// The Web Console: one row beside the other microphone settings, on those two models only, and what is chosen is sent.
func TestConsoleMicEchoBeats_547(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile(`(?m)^ *<div class="setting" data-sound="echoBeat">.*$`).Find(page)
	if row == nil || !strings.Contains(string(row), `<select id="micEchoBeats" data-i18n-aria="micFxBeats"><option value="off" data-i18n="trackGainOff"></option><option value="0.25">1/4</option><option value="0.5">1/2</option><option value="0.75">3/4</option><option value="1">1</option></select>`) {
		t.Fatalf("the row: %s", row)
	}
	if hint := regexp.MustCompile(`(?m)^micEchoBeatsHint:\['[^']+','[^']+','[^']+','[^']+'\],$`); !hint.Match(page) {
		t.Error("its hint is not there in four languages")
	}
	if !strings.Contains(string(page), "$('micEchoBeats').onchange=()=>action(async()=>showUI(await api('ui?micEchoBeats='+encodeURIComponent($('micEchoBeats').value),{method:'POST'})));") {
		t.Error("the choice is not sent")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	block := regexp.MustCompile(`(?m)^\{const eq=caps\.outputEq===true.*$`).Find(page)
	if block == nil {
		t.Fatal("no sound block in the page")
	}
	script := `const v=JSON.parse(process.argv[1]),caps=JSON.parse(process.argv[2]),off=JSON.parse(process.argv[3]),set={},rows=['mic','micEcho','echoBeat'].map(k=>({dataset:{sound:k},hidden:false}));
const document={activeElement:null,querySelectorAll:s=>s==='[data-sound]'?rows:[],querySelector:()=>({})},setVal=(k,x)=>set[k]=x,numText=()=>'';
` + string(block) + `
process.stdout.write(rows.filter(r=>!r.hidden).map(r=>r.dataset.sound).join(' ')+' | '+set.micEchoBeats)`
	for _, c := range []struct{ v, caps, off, want string }{
		{`{"micEchoBeats":"0.5"}`, `{"micEchoBeats":true}`, `[]`, "echoBeat | 0.5"},
		{`{"micFx":"echo"}`, `{"micEchoBeats":true}`, `[]`, "echoBeat | off"},
		{`{"micEchoBeats":"0.5"}`, `{"micEchoBeats":true}`, `["dsp-guards"]`, " | 0.5"},
		{`{"micFx":"echo"}`, `{"micFx":true}`, `[]`, "mic micEcho | off"},
	} {
		if out, err := exec.Command(node, "-e", script, c.v, c.caps, c.off).CombinedOutput(); err != nil || string(out) != c.want {
			t.Errorf("%s %s: got %q (%v), want %q", c.v, c.caps, out, err, c.want)
		}
	}
}
