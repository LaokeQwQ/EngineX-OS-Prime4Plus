package webui

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// #540: Headphone Gain is 0 dB by default and then not written, is written the way engine_ui_hook.c reads it, survives a restart, and a value
// outside -10 to +10 changes nothing.
func TestHeadphoneGainSettings540(t *testing.T) {
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if v := ui.loadUI(); v.HeadphoneGain != 0 {
		t.Fatalf("default: %d", v.HeadphoneGain)
	}
	if code, _ := uiPost(t, srv.URL, "bpmDecimals=2"); code != 200 || strings.Contains(conf(), "headphone_gain") {
		t.Fatalf("the default was written: %d %q", code, conf())
	}
	for _, c := range []struct {
		set  string
		want int
	}{{"10", 10}, {"-10", -10}, {"3", 3}} {
		code, v := uiPost(t, srv.URL, "headphoneGain="+c.set)
		if code != 200 || v.HeadphoneGain != c.want || !strings.Contains(conf(), "\nheadphone_gain="+c.set+"\n") {
			t.Fatalf("%s: %d %d %q", c.set, code, v.HeadphoneGain, conf())
		}
	}
	if code, v := uiPost(t, srv.URL, "outputEqLow=2"); code != 200 || v.HeadphoneGain != 3 || !strings.Contains(conf(), "\nheadphone_gain=3\n") {
		t.Fatalf("another setting dropped it: %d %d", code, v.HeadphoneGain)
	}
	if again := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI(); again.HeadphoneGain != 3 {
		t.Fatalf("lost over a restart: %d", again.HeadphoneGain)
	}
	before := conf()
	for _, bad := range []string{"headphoneGain=11", "headphoneGain=-11", "headphoneGain=1.5", "headphoneGain=", "headphoneGain=loud", "headphoneGain=5&micFx=x"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 || conf() != before {
			t.Errorf("%s: %d, file changed %v", bad, code, conf() != before)
		}
	}
	if code, v := uiPost(t, srv.URL, "headphoneGain=0"); code != 200 || v.HeadphoneGain != 0 || strings.Contains(conf(), "headphone_gain") {
		t.Fatalf("back to 0 dB: %d %d %q", code, v.HeadphoneGain, conf())
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("lang=en\nheadphone_gain=40\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI(); v.HeadphoneGain != 0 {
		t.Fatalf("a value out of range was read: %d", v.HeadphoneGain)
	}
	if copyUIAllowed("headphoneGain") {
		t.Error("Settings Copy would carry one model's headphone level to another")
	}
}

// One list of lines for the hook (test_headphone_gain.c) and for the service: the headphones never play louder than what both screens say.
func TestHeadphoneGainLines540(t *testing.T) {
	list, err := os.ReadFile(filepath.Join("..", "..", "tools", "ui-mod", "headphone_gain_lines.h"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	lines := regexp.MustCompile(`(?m)^LINE\(("(?:[^"\\]|\\.)*"), (-?\d+)\)$`).FindAllStringSubmatch(string(list), -1)
	if len(lines) < 30 || len(lines) != strings.Count(string(list), "\nLINE(") {
		t.Fatalf("%d lines read of %d", len(lines), strings.Count(string(list), "\nLINE("))
	}
	for _, line := range lines {
		text, err := strconv.Unquote(line[1])
		if err != nil {
			t.Fatalf("%s: %v", line[1], err)
		}
		if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := strconv.Itoa(ui.loadUI().HeadphoneGain); got != line[2] {
			t.Errorf("%s: the service says %s dB, the list %s dB", line[1], got, line[2])
		}
	}
}

// The models with it are the same in the hook (which knows their output pair), in the service and on the deck's screen, and none of them has the
// official setting or no headphone socket.
func TestHeadphoneGainModels540(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", path))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	find := func(what, text, expr string) string {
		m := regexp.MustCompile(expr).FindStringSubmatch(text)
		if m == nil {
			t.Fatal("no list in " + what)
		}
		return m[1]
	}
	models := func(list, expr string) (out []string) {
		for _, m := range regexp.MustCompile(expr).FindAllStringSubmatch(list, -1) {
			p := imagePrefixes["inmusic,"+strings.ToLower(m[1])]
			if p == "" {
				t.Errorf("no model with the board code %s", m[1])
			}
			out = append(out, p)
		}
		slices.Sort(out)
		return out
	}
	hook := models(find("the hook", read("tools/ui-mod/engine_ui_hook.c"), `(?s)static int headphone_pair_of\(.*?boards\[\] = \{(.*?)\n    \};`), `\{"(\w+)", [1-3]\}`)
	screen := models(find("the screen", read("tools/ui-mod/build_packs.py"), `scHasHeadphoneGain: \[([^\]]*)\]\.indexOf\(scBoard\)`), `"(\w+)"`)
	var service []string
	for board := range headphoneGainBoards {
		service = append(service, board)
		if c := boardCapabilities(board); !c.HeadphoneGain || !c.Mixer {
			t.Errorf("%s: headphoneGain %v, mixer %v", board, c.HeadphoneGain, c.Mixer)
		}
	}
	slices.Sort(service)
	if len(hook) == 0 || !slices.Equal(hook, service) || !slices.Equal(screen, service) {
		t.Fatalf("hook %v\nscreen %v\nservice %v", hook, screen, service)
	}
	for _, board := range []string{"PRIME4", "PRIME4PLUS", "SC5000", "SC5000M", "SC6000", "SC6000M", ""} {
		if boardCapabilities(board).HeadphoneGain {
			t.Errorf("%q has it", board)
		}
	}
}

// The Web Console's row: named in four languages, its value in dB, and only where the model has it.
func TestHeadphoneGainConsoleRow540(t *testing.T) {
	page, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(page), `<div class="setting" data-sound="phones"><div class="txt"><b data-i18n="tPhonesGain"></b><span class="sub" data-i18n="sPhonesGain"></span><span class="sub" data-val="headphoneGain"></span></div><input type="range" min="-10" max="10" step="1" data-num="headphoneGain" data-i18n-aria="tPhonesGain"></div>`) != 1 {
		t.Fatal("no row for the Headphone Gain in the console")
	}
	for _, key := range []string{"tPhonesGain", "sPhonesGain"} {
		if !regexp.MustCompile(`(?m)^` + key + `:\['((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)'\],$`).Match(page) {
			t.Errorf("%s is not translated into four languages", key)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	block := regexp.MustCompile(`(?m)^\{const eq=caps\.outputEq===true.*$`).Find(page)
	numText := regexp.MustCompile(`(?m)^const numText=.*$`).Find(page)
	if block == nil || numText == nil {
		t.Fatal("no sound block in the page")
	}
	script := `const v=JSON.parse(process.argv[1]),caps=JSON.parse(process.argv[2]),off=JSON.parse(process.argv[3]),vals={},setVal=()=>{};
const row={dataset:{sound:'phones'},hidden:false},num={dataset:{num:'headphoneGain'},value:null};
const document={activeElement:null,querySelectorAll:s=>s==='[data-sound]'?[row]:[num],querySelector:s=>vals[s]||(vals[s]={})};
` + string(numText) + "\n" + string(block) + `
process.stdout.write((row.hidden?'hidden':'shown')+' '+num.value+' '+vals['[data-val="headphoneGain"]'].textContent)`
	for _, c := range [][4]string{
		{`{"headphoneGain":3}`, `{"headphoneGain":true}`, `[]`, "shown 3 +3 dB"},
		{`{"headphoneGain":-10}`, `{"headphoneGain":true}`, `[]`, "shown -10 -10 dB"},
		{`{}`, `{"headphoneGain":true}`, `[]`, "shown 0 0 dB"},
		{`{}`, `{"headphoneGain":false}`, `[]`, "hidden 0 0 dB"},
		{`{}`, `{}`, `[]`, "hidden 0 0 dB"},
		{`{}`, `{"headphoneGain":true}`, `["dsp-guards"]`, "hidden 0 0 dB"},
	} {
		if out, err := exec.Command(node, "-e", script, c[0], c[1], c[2]).CombinedOutput(); err != nil || string(out) != c[3] {
			t.Errorf("%s %s %s: %q %v, want %q", c[0], c[1], c[2], out, err, c[3])
		}
	}
}

// A slider of the console that was used last keeps the focus. What the unit sets afterwards must still move its knob, or the next press of an arrow key
// starts from the old value: 15 dB up when the unit had been turned from +8 to -6. Under the finger, and until its own changes are answered, it stays.
func TestConsoleSliderFollowsTheUnit540(t *testing.T) {
	page, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script := `const k={dataset:{num:'headphoneGain'},value:'0'},label={},waiting=[],said=[];
const document={activeElement:k,querySelectorAll:s=>s==='[data-num]'?[k]:[],querySelector:()=>label},setVal=()=>{};
let last={headphoneGain:0};
function showUI(v){last=v;const caps={headphoneGain:true},off=[];
@BLOCK@
}
const api=(q)=>new Promise((yes,no)=>waiting.push({q,yes,no})),action=async f=>{try{await f()}catch(e){showUI(last)}};
@NUMTEXT@
@HANDLERS@
const tick=()=>new Promise(r=>setTimeout(r,0)),say=what=>said.push(what+': '+k.value+' '+label.textContent);
const turn=x=>{k.value=String(x);k.oninput()},let_go=()=>{if(k.onpointerup)k.onpointerup()};
(async()=>{
turn(8);let_go();k.onchange();waiting.shift().yes({headphoneGain:8});await tick();say('set here');
showUI({headphoneGain:-6});say('set on the unit');
turn(-4);showUI({headphoneGain:-6});say('under the finger');
k.value='-6';k.oninput();let_go();showUI({headphoneGain:2});say('let go where it was');
turn(3);k.onchange();turn(4);k.onchange();const [a,b]=waiting.splice(0);a.yes({headphoneGain:3});await tick();say('two presses, one answered');b.yes({headphoneGain:4});await tick();say('both answered');
turn(9);k.onchange();waiting.shift().no(new Error('not saved'));await tick();say('not saved');
process.stdout.write(said.join(' | '));
})()`
	for name, expr := range map[string]string{
		"@BLOCK@":    `(?m)^\{const eq=caps\.outputEq===true.*$`,
		"@NUMTEXT@":  `(?m)^const numText=.*$`,
		"@HANDLERS@": `(?m)^for\(const e of document\.querySelectorAll\('\[data-num\]'\)\)\{const k=.*$`,
	} {
		code := regexp.MustCompile(expr).FindAllString(string(page), -1)
		if len(code) != 1 {
			t.Fatalf("%s: %d places in the page", name, len(code))
		}
		script = strings.Replace(script, name, code[0], 1)
	}
	want := "set here: 8 +8 dB | set on the unit: -6 -6 dB | under the finger: -4 -4 dB | let go where it was: 2 +2 dB | two presses, one answered: 4 +4 dB | both answered: 4 +4 dB | not saved: 4 +4 dB"
	if out, err := exec.Command(node, "-e", script).CombinedOutput(); err != nil || string(out) != want {
		t.Errorf("%v\n got %s\nwant %s", err, out, want)
	}
}
