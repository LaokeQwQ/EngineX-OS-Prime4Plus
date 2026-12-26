package webui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// #541: what a knob past 12 o'clock does in Stems EQ Mode. Louder, Engine's own way, is the default and leaves no line in settings.conf.
func TestStemsEqPastSetting_541(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if code, v := uiPost(t, srv.URL, "stemsEqMode=1"); code != 200 || v.StemsEqPast != "louder" || strings.Contains(conf(), "stems_eq_past") {
		t.Fatalf("default: code=%d %q conf=%q", code, v.StemsEqPast, conf())
	}
	if code, v := uiPost(t, srv.URL, "stemsEqPast=only"); code != 200 || v.StemsEqPast != "only" || !v.StemsEqMode || !strings.Contains(conf(), "\nstems_eq_past=only\n") {
		t.Fatalf("only: code=%d %+v conf=%q", code, v.StemsEqPast, conf())
	}
	fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	if got := fresh.loadUI().StemsEqPast; got != "only" {
		t.Fatalf("not restored from settings.conf: %q", got)
	}
	fresh.Close()
	before := conf()
	for _, bad := range []string{"stemsEqPast=", "stemsEqPast=1", "stemsEqPast=Only", "stemsEqMode=0&stemsEqPast=solo"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 || conf() != before {
			t.Errorf("%s: code=%d, file changed %v", bad, code, conf() != before)
		}
	}
	if code, v := uiPost(t, srv.URL, "stemsEqPast=louder"); code != 200 || v.StemsEqPast != "louder" || strings.Contains(conf(), "stems_eq_past") {
		t.Fatalf("back: code=%d %q conf=%q", code, v.StemsEqPast, conf())
	}
	// a line this version does not know is the default
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("stems_eq_past=later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer other.Close()
	if got := other.loadUI().StemsEqPast; got != "louder" {
		t.Fatalf("an unknown value is %q", got)
	}
}

// Settings Copy: the choice arrives as it is on every model with channels, and never on a player. A copy without the key (the default, or an older
// version) means louder; older versions refuse a whole copy over a key they do not know, so it only travels where it says something.
func TestStemsEqPastCopy_541(t *testing.T) {
	for board := range imagePrefixBoards541() {
		mixer := !playerBoards[board]
		if got := copyUISupported("stemsEqPast", board); got != mixer {
			t.Errorf("%s: offered %v, want %v", board, got, mixer)
		}
		for _, c := range []struct{ from, had, want string }{{"only", "louder", "only"}, {"louder", "only", "louder"}, {"only", "only", "only"}} {
			sent := copyUIForOthers(uiSettings{StemsEqMode: true, StemsEqPast: c.from})
			if _, ok := sent["stemsEqPast"]; ok != (c.from == "only") {
				t.Errorf("%s is sent: %v", c.from, ok)
			}
			got, skipped, err := copyUIMerge(uiSettings{StemsEqPast: c.had}, map[string]json.RawMessage{"stemsEqMode": sent["stemsEqMode"]}, board)
			if raw, ok := sent["stemsEqPast"]; ok {
				got, skipped, err = copyUIMerge(uiSettings{StemsEqPast: c.had}, map[string]json.RawMessage{"stemsEqMode": sent["stemsEqMode"], "stemsEqPast": raw}, board)
			}
			want := c.want
			if !mixer {
				want = c.had
			}
			if err != nil || got.StemsEqPast != want || (!mixer && !slices.Contains(skipped, "stemsEqMode")) {
				t.Errorf("%s: %s over %s arrives as %q (%v, %v)", board, c.from, c.had, got.StemsEqPast, skipped, err)
			}
		}
	}
	// from a player, which has no such knobs: nothing changes
	if got, _, err := copyUIMerge(uiSettings{StemsEqPast: "only"}, map[string]json.RawMessage{"autoGain": json.RawMessage("true")}, "SCLIVE4"); err != nil || got.StemsEqPast != "only" {
		t.Errorf("changed by a copy without Stems EQ Mode: %q %v", got.StemsEqPast, err)
	}
	if _, _, err := copyUIMerge(uiSettings{}, map[string]json.RawMessage{"stemsEqPast": json.RawMessage(`"solo"`)}, "SCLIVE4"); err == nil {
		t.Error("an unknown value was accepted")
	}
}

func imagePrefixBoards541() map[string]bool {
	return map[string]bool{"SC5000": true, "SC5000M": true, "SC6000": true, "SC6000M": true, "PRIME4": true, "PRIME2": true, "PRIMEGO": true, "MIXSTREAMPRO": true,
		"SCLIVE4": true, "SCLIVE2": true, "PRIME4PLUS": true, "PRIMEGOPLUS": true, "MIXSTREAMPROPLUS": true, "MIXSTREAMPROGO": true, "PRIME4G2": true, "SYSTEMONE": true}
}

// The Web Console: one row under Deck, Stems, in four languages, only on units whose channels can have their EQ knobs on the Stems.
func TestConsoleStemsEqPast_541(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	stems := regexp.MustCompile(`(?s)<div class="pg" data-pg="stems" data-t="padStems".*?data-lack`).Find(page)
	if !strings.Contains(string(stems), `<select id="stemsEqPast" data-i18n-aria="tStemsEqPast"><option value="louder" data-i18n="stemsEqPastLouder"></option><option value="only" data-i18n="stemsEqPastOnly"></option></select>`) {
		t.Fatal("no choice under Deck, Stems")
	}
	for _, key := range []string{"tStemsEqPast", "sStemsEqPast", "stemsEqPastLouder", "stemsEqPastOnly"} {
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
	show := regexp.MustCompile(`(?m)^ \$\('stemsEqPastRow'\).*$`).Find(page)
	set := regexp.MustCompile(`(?m)^ setVal\('stemsEqPast'.*$`).Find(page)
	send := regexp.MustCompile(`(?m)^\$\('stemsEqPast'\)\.onchange=.*$`).Find(page)
	if show == nil || set == nil || send == nil {
		t.Fatal("the page does not show, set or send the choice")
	}
	script := `const {caps,off,v}=JSON.parse(process.argv[1]),els={},$=id=>els[id]||(els[id]={}),setVal=(id,x)=>$(id).value=x,sent=[];
const action=f=>f(),showUI=()=>{},api=async p=>{sent.push(p)};
` + string(set) + "\n" + string(show) + "\n" + string(send) + `
$('stemsEqPast').onchange();process.stdout.write([$('stemsEqPastRow').hidden,$('stemsEqPast').value,sent[0]].join(' '))`
	for _, c := range []struct{ in, want string }{
		{`{"caps":{"stemsEq":true},"off":[],"v":{"stemsEqPast":"only"}}`, "false only ui?stemsEqPast=only"},
		{`{"caps":{"stemsEq":true},"off":[],"v":{}}`, "false louder ui?stemsEqPast=louder"}, // a service that does not know it yet
		{`{"caps":{"stemsEq":false},"off":[],"v":{"stemsEqPast":"louder"}}`, "true louder ui?stemsEqPast=louder"},
		{`{"caps":{"stemsEq":true},"off":["stems-eq"],"v":{}}`, "true louder ui?stemsEqPast=louder"},
		{`{"caps":{"stemsEq":true},"off":["stems"],"v":{}}`, "true louder ui?stemsEqPast=louder"},
	} {
		out, err := exec.Command(node, "-e", script, c.in).CombinedOutput()
		if err != nil || string(out) != c.want {
			t.Errorf("%s\n got %q (%v)\nwant %q", c.in, out, err, c.want)
		}
	}
}
