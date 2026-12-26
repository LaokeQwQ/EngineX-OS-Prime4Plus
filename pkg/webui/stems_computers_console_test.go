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

// #548: one choice under Stems, "One song at a time" (Engine's way, the default, no line in settings.conf) or "All computers at once".
func TestStemsComputersSetting_548(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if code, v := uiPost(t, srv.URL, "bpmDecimals=2"); code != 200 || v.StemsComputers != "one" || strings.Contains(conf(), "stems_computers") {
		t.Fatalf("default: code=%d %q conf=%q", code, v.StemsComputers, conf())
	}
	if code, v := uiPost(t, srv.URL, "stemsComputers=all"); code != 200 || v.StemsComputers != "all" || !strings.Contains(conf(), "\nstems_computers=all\n") {
		t.Fatalf("all: code=%d %q conf=%q", code, v.StemsComputers, conf())
	}
	fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer fresh.Close()
	if got := fresh.loadUI().StemsComputers; got != "all" || !fresh.stemsComputersOn() {
		t.Fatalf("not restored from settings.conf: %q", got)
	}
	before := conf()
	for _, bad := range []string{"stemsComputers=", "stemsComputers=2", "stemsComputers=All"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 || conf() != before {
			t.Errorf("%s: code=%d, file changed %v", bad, code, conf() != before)
		}
	}
	if code, v := uiPost(t, srv.URL, "stemsComputers=one"); code != 200 || v.StemsComputers != "one" || strings.Contains(conf(), "stems_computers") {
		t.Fatalf("back: code=%d %q conf=%q", code, v.StemsComputers, conf())
	}
}

// Older versions refuse a whole copy over a key they do not know: the choice only travels where it says something.
func TestStemsComputersCopy_548(t *testing.T) {
	for _, c := range []struct{ from, had string }{{"all", "one"}, {"one", "all"}, {"all", "all"}} {
		sent := copyUIForOthers(uiSettings{StemsTarget: "auto", StemsComputers: c.from})
		raw, ok := sent["stemsComputers"]
		if ok != (c.from == "all") {
			t.Errorf("%s is sent: %v", c.from, ok)
		}
		in := map[string]json.RawMessage{"stemsTarget": sent["stemsTarget"]}
		if ok {
			in["stemsComputers"] = raw
		}
		if got, _, err := copyUIMerge(uiSettings{StemsComputers: c.had}, in, "PRIME4"); err != nil || got.StemsComputers != c.from {
			t.Errorf("%s over %s arrives as %q (%v)", c.from, c.had, got.StemsComputers, err)
		}
	}
	if _, _, err := copyUIMerge(uiSettings{}, map[string]json.RawMessage{"stemsComputers": json.RawMessage(`"many"`)}, "PRIME4"); err == nil {
		t.Error("an unknown choice was accepted")
	}
}

func TestConsoleShowsTheComputers_548(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile(`(?s)<div class="pg" data-pg="stems" data-t="padStems".*?data-lack`).Find(page)
	if !strings.Contains(string(row), `<select id="stemsComputers" data-i18n-aria="tStemsComputers"><option value="one" data-i18n="stemsComputersOne"></option><option value="all" data-i18n="stemsComputersAll"></option></select>`) {
		t.Fatal("no choice under Deck, Stems")
	}
	for _, line := range []string{`(?m)setVal\('stemsComputers',`, `(?m)^\$\('stemsComputers'\)\.onchange=.*stemsComputers:`, `renderStemsHelpers\(v\.computers\)`} {
		if !regexp.MustCompile(line).Match(page) {
			t.Errorf("the page lacks %s", line)
		}
	}
	// Every reason a request can end with here has words.
	for _, why := range []string{stemsWhyDriveFull, stemsWhyDriveFailed, stemsWhyDriveGone, stemsWhyMade, stemsWhyHasStems, stemsWhyChanged, stemsWhyAudioUnreadable} {
		if !strings.Contains(string(page), "\nstemsMgrWhy_"+why+":[") {
			t.Errorf("no words for %s", why)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := func(name string) string {
		b := regexp.MustCompile(`(?m)^(async )?function ` + name + `\(.*$`).Find(page)
		if b == nil {
			t.Fatalf("the page has no %s", name)
		}
		return string(b)
	}
	list, _ := json.Marshal([]stemsComputerRow{
		{Name: "MacBook", Made: 12, State: "works", Songs: []stemsSongRow{{Title: "A - One", State: "made", Percent: 43}, {Title: "B - Two", State: "waits"}}},
		{Name: "PC", State: "works", Songs: []stemsSongRow{{Title: "C - <b>Three", State: "sends"}}},
		{Name: "Mini", Made: 1, State: "works", Songs: []stemsSongRow{{Title: "D", State: "saves", Percent: 100}}},
		{Name: "Old", Made: 3, State: "away"}, {Name: "", State: "free"}, {Name: "Bad", State: "rests"}, {Name: "Low", State: "other"}})
	script := `const t=(k,...a)=>k+(a.length?'('+a.join(',')+')':'');let html=0;
const el=()=>({kids:[],append(...x){this.kids.push(...x)},replaceChildren(){this.kids=[]},set innerHTML(v){html++}});
const document={createElement:el},b=el(),$=()=>b;` + fn("renderStemsHelpers") + `
renderStemsHelpers(undefined);console.log(b.hidden);renderStemsHelpers([]);console.log(b.hidden);
renderStemsHelpers(` + string(list) + `);console.log(b.hidden,html);for(const r of b.kids){const[n,s]=r.kids[0].kids;console.log(n.textContent+': '+s.textContent)}
` + strings.Replace(fn("renderStemsRun"), "function renderStemsRun", "function run", 1) + `
run({done:3,left:27,secondsEach:80,secondsLeft:600});console.log(b.textContent);
let lastUI;` + fn("stemsAll") + `
for(const u of [undefined,{stemsComputers:'one'},{stemsComputers:'all',stemsTarget:'auto'},{stemsComputers:'all',stemsTarget:'local'}]){lastUI=u;console.log('['+stemsAll()+']')}`
	got, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	same(t, "the page", strings.TrimSpace(string(got)), `true
true
false 0
MacBook: stemsHelperMakes(A - One,43) · stemsHelperNext(B - Two) · stemsHelperMade(12)
PC: stemsHelperSends(C - <b>Three)
Mini: stemsHelperSaves(D) · stemsHelperMade(1)
Old: stemsHelper_away · stemsHelperMade(3)
stemsAwayComputer: stemsHelper_free
Bad: stemsHelper_rests
Low: stemsHelper_other
stemsRunN(3,30) · stemsRunMin(10)
[]
[]
[All]
[]`)
}
