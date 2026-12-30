package webui

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// #333: a reporter could only see that a signal was there. The status line of the page says which record each DVS deck has
// recognised, or that it has not recognised one. The page's own function, run in node.
func TestConsoleDVSStatusNamesTheRecord(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	fn := regexp.MustCompile(`(?m)^function renderDvsStatus\(v\).*$`).Find(page)
	if fn == nil {
		t.Fatal("no renderDvsStatus in the page")
	}
	if row := regexp.MustCompile(`(?m)^dvsUnknown:\[.*$`).Find(page); strings.Count(string(row), "','") != 3 {
		t.Fatalf("dvsUnknown is not there in four languages: %s", row)
	}
	for _, k := range []string{"dvsBound", "dvsRefused", "dvsNoPlace"} { // t() fills in {0}; "%1" stood on the page as it is
		if row := regexp.MustCompile(`(?m)^` + k + `:\[.*$`).Find(page); strings.Count(string(row), "{0}") != 4 {
			t.Errorf("%s has no place for its value in every language: %s", k, row)
		}
	}
	for _, k := range []string{"dvsCh3zone", "dvsCh3refused", "dvsCh3setup", "dvsCh3format", "dvsMissing_aux", "dvsMissing_auxcut", "dvsMissing_mic2switch", "dvsMissing_oneonly", "dvsMissing_mic1", "dvsMissing_mic2", "dvsWhy_left", "dvsWhy_right", "dvsWhy_record", "dvsWhy_sound"} {
		if row := regexp.MustCompile(`(?m)^` + k + `:\[.*$`).Find(page); strings.Count(string(row), "','") != 3 {
			t.Errorf("%s is not there in four languages: %s", k, row)
		}
	}
	script := `const T={dvsCh3zone:1,dvsCh3refused:1,dvsMissing_auxcut:1,dvsWhy_left:1},el={},$=()=>el,t=(k,a)=>a===undefined?k:k+'('+a+')';` + string(fn) + `;renderDvsStatus(JSON.parse(process.argv[1]));process.stdout.write(el.textContent)`
	const bound = `"captureBound":true,"rate":44100,"captureChannels":[0,0,0,0,5219,4908,0,0],"ringDropped":0,"mmapDupFrames":0`
	for _, c := range []struct{ status, want string }{
		{`{` + bound + `,"decks":[{"deck":3,"active":false,"pair":2,"pairPeak":0},{"deck":4,"active":true,"signal":true,"locked":true,"profile":"traktor_b","pitch":1.0004,"pair":3,"pairPeak":5219}]}`,
			"dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0 · D4:C5/6=5219 traktor_b 1.00"},
		{`{` + bound + `,"decks":[{"deck":4,"active":true,"signal":true,"locked":false,"profile":"","pitch":0,"pair":3,"pairPeak":5219}]}`,
			"dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0 · D4:C5/6=5219 dvsUnknown"},
		// #506: a record that is known, and for a moment its place is not read (dust, a scratch, a hand): its owner read "record not recognised" beside a deck that played on.
		{`{` + bound + `,"decks":[{"deck":4,"active":true,"signal":true,"locked":false,"profile":"traktor_b","carrierHz":2000,"pitch":1.0004,"pair":3,"pairPeak":5219}]}`,
			"dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0 · D4:C5/6=5219 dvsNoPlace(traktor_b)"},
		{`{` + bound + `,"decks":[{"deck":4,"active":true,"signal":true,"locked":false,"profile":"traktor_b","carrierHz":0,"pitch":0,"pair":3,"pairPeak":5219}]}`,
			"dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0 · D4:C5/6=5219 dvsUnknown"},
		{`{` + bound + `,"decks":[{"deck":4,"active":true,"signal":true,"locked":false,"why":"left","profile":"traktor_b","carrierHz":2000,"pitch":0,"pair":3,"pairPeak":5219}]}`,
			"dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0 · D4:C5/6=5219 dvsWhy_left"},
		{`{` + bound + `,"decks":[{"deck":4,"active":true,"signal":true,"locked":false,"why":"left","profile":"","pitch":0,"pair":3,"pairPeak":5219}]}`,
			"dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0 · D4:C5/6=5219 dvsWhy_left"},
		// #606: music instead of a control record is silent between two beats, and the unit keeps its reason for ten seconds. The page dropped it at once:
		// 3 of 11 looks gave a level and no word.
		{`{` + bound + `,"decks":[{"deck":4,"active":true,"signal":false,"locked":false,"why":"left","profile":"","pitch":0,"pair":3,"pairPeak":8}]}`,
			"dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0 · D4:C5/6=8 dvsWhy_left"},
		{`{` + bound + `,"decks":[{"deck":4,"active":true,"signal":true,"locked":false,"why":"a word of a later version","profile":"","pitch":0,"pair":3,"pairPeak":5219}]}`,
			"dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0 · D4:C5/6=5219 dvsUnknown"},
		{`{` + bound + `,"decks":[{"deck":3,"active":true,"signal":false,"locked":false,"pair":2,"pairPeak":0},{"deck":4,"active":true,"signal":true,"locked":true,"profile":"serato_2a","pitch":-0.5,"pair":3,"pairPeak":5219}]}`,
			"dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0 · D3:C3/4=0 · D4:C5/6=5219 serato_2a -0.50"},
		{`{` + bound + `,"ch3":"zone","decks":[]}`, "dvsBound(44100) · dvsCh3zone · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0"},
		{`{` + bound + `,"ch3":"","decks":[]}`, "dvsBound(44100) · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0"},
		{`{` + bound + `,"missing":"auxcut","decks":[]}`, "dvsBound(44100) · dvsMissing_auxcut · C1:0 C2:0 C3:0 C4:0 C5:5219 C6:4908 C7:0 C8:0"},
		{`{"captureBound":false,"captureRefused":"deck2:no-input","decks":[]}`, "dvsRefused(deck2:no-input)"},
	} {
		out, err := exec.Command(node, "-e", script, c.status).CombinedOutput()
		if err != nil || string(out) != c.want {
			t.Errorf("%s\n got %q (%v)\nwant %q", c.status, out, err, c.want)
		}
	}
}
