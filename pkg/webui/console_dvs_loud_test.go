package webui

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// A microphone input takes 110 mV, a phono preamp gives three to five times that: the record is clipped until nobody can read it, and the page only said that it
// was not recognised. The page's own function, run in node.
func TestConsoleSaysThatARecordIsTooLoud(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	fn := regexp.MustCompile(`(?m)^function dvsTooLoud\(v\).*$`).Find(page)
	if fn == nil {
		t.Fatal("no dvsTooLoud in the page")
	}
	if !regexp.MustCompile(`(?m)^async function showDvsStatus\(\).*renderDvsStatus\(v\);dvsTooLoud\(v\)`).Match(page) {
		t.Fatal("the status line does not ask it")
	}
	if row := string(regexp.MustCompile(`(?m)^dvsTooLoud:\[.*$`).Find(page)); strings.Count(row, "','") != 3 || strings.Count(row, "{0}") != 4 {
		t.Fatalf("dvsTooLoud is not there in four languages, with the deck: %s", row)
	}
	script := `const el={textContent:'x'},$=()=>el,t=(k,a)=>k+'('+a+')';` + string(fn) + `;dvsTooLoud(JSON.parse(process.argv[1]));process.stdout.write(el.textContent)`
	for _, c := range []struct{ status, want string }{
		{`{"decks":[{"deck":1,"active":true,"signal":true,"pairPeak":12000},{"deck":2,"active":true,"signal":true,"pairPeak":32767}]}`, "x · dvsTooLoud(D2)"},
		{`{"decks":[{"deck":1,"active":true,"signal":true,"pairPeak":32767},{"deck":2,"active":true,"signal":true,"locked":true,"pairPeak":32767}]}`, "x · dvsTooLoud(D1, D2)"},
		{`{"decks":[{"deck":1,"active":true,"signal":true,"pairPeak":32000},{"deck":2,"active":false,"signal":true,"pairPeak":32767}]}`, "x"},
		{`{"captureBound":false}`, "x"},
	} {
		out, err := exec.Command(node, "-e", script, c.status).CombinedOutput()
		if err != nil || string(out) != c.want {
			t.Errorf("%s\n got %q (%v)\nwant %q", c.status, out, err, c.want)
		}
	}
}
