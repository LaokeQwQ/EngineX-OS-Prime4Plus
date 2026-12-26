package webui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The Performance Mode picker asks in an in-page dialog (not a bare confirm), and every card a level pauses shows one hint line.
func TestConsolePerformanceModeConfirmAndPausedHints(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	i := strings.Index(page, "$('performanceMode').onchange=")
	if i < 0 {
		t.Fatal("no performanceMode handler")
	}
	handler := page[i : i+strings.Index(page[i:], "\n")]
	if i2 := strings.Index(page[i:], "\n$("); i2 > 0 {
		handler = page[i : i+i2]
	}
	if strings.Contains(handler, "confirm(") {
		t.Errorf("handler still uses a bare confirm: %s", handler)
	}
	for _, want := range []string{"perfDialog(pm,restart)", "$('performanceMode').value=prev"} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
	if !strings.Contains(page, `<dialog id="perfDlg"`) {
		t.Error("no in-page dialog")
	}
	if n := strings.Count(page, `data-paused hidden`); n < 5 {
		t.Errorf("paused hints: got %d, want streaming, downloads, Stems, Live Stream and library analysis (5)", n)
	}
	for _, key := range []string{"perfAskClub", "perfAskMinimal", "perfAskUltra", "perfBodyClub", "perfBodyMinimal", "perfBodyUltra", "perfBack", "perfPaused", "perfSwitch", "perfCancel", "perfRestartNow"} {
		if !regexp.MustCompile(key + `:\[('(?:[^'\\]|\\.)*'),('(?:[^'\\]|\\.)*'),('(?:[^'\\]|\\.)*'),('(?:[^'\\]|\\.)*')\]`).MatchString(page) {
			t.Errorf("%s: not a four-language entry", key)
		}
	}
}

// The dialog's fallback for a browser without HTMLDialogElement.showModal() asks with window.confirm. It ran in node with a stand-in DOM:
// the text is the level's title and body, Cancel resolves null (the select resets), Switch resolves the restart choice, and for Standard
// the restart question resolves {restart:true} or {restart:false} (Later). A name that is not defined throws here (it once used `cap`).
func TestConsolePerformanceDialogFallbackWithoutShowModal(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pagePath, driverPath := filepath.Join(dir, "index.html"), filepath.Join(dir, "driver.js")
	if err := os.WriteFile(pagePath, page, 0o644); err != nil {
		t.Fatal(err)
	}
	prefix := showUIDriver[:strings.Index(showUIDriver, "const out=[];")]
	driver := prefix + `
document.getElementById('perfDlg').showModal=undefined;
const seen=[];
ctx.confirm=m=>{seen.push(m);return ctx.__ans};
(async()=>{const res=[];
 for(const [pm,restart,ans] of [['club',false,true],['club',false,false],['minimal',true,true],['minimal',true,false],['ultra',true,true],['standard',true,true],['standard',true,false]]){
  ctx.__ans=ans;seen.length=0;
  const r=await vm.runInContext('perfDialog('+JSON.stringify(pm)+','+restart+')',ctx);
  res.push({pm,restart,ans,r,text:seen[0]||''})}
 console.log(JSON.stringify(res))})().catch(e=>{console.log(JSON.stringify({err:String(e)}))});
`
	if err := os.WriteFile(driverPath, []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, driverPath, pagePath, "[]").CombinedOutput()
	if err != nil {
		t.Fatalf("driver: %v\n%s", err, out)
	}
	var runs []struct {
		Pm      string
		Restart bool
		Ans     bool
		R       *struct{ Restart bool }
		Text    string
		Err     string
	}
	if err := json.Unmarshal(out, &runs); err != nil || len(runs) != 7 {
		t.Fatalf("driver output (%v): %s", err, out)
	}
	for _, r := range runs {
		switch r.Pm {
		case "club", "minimal", "ultra":
			title := map[string]string{"club": "Switch to Club?", "minimal": "Switch to Minimal?", "ultra": "Switch to Ultra?"}[r.Pm]
			if !strings.Contains(r.Text, title) || !strings.Contains(r.Text, "Switch back any time in Settings") {
				t.Errorf("%s: confirm text %q", r.Pm, r.Text)
			}
			if r.Ans && (r.R == nil || r.R.Restart != r.Restart) {
				t.Errorf("%s Switch: got %+v, want restart=%v", r.Pm, r.R, r.Restart)
			}
			if !r.Ans && r.R != nil {
				t.Errorf("%s Cancel: got %+v, want null", r.Pm, r.R)
			}
		default:
			if !strings.Contains(r.Text, "Restart Engine?") {
				t.Errorf("standard: confirm text %q", r.Text)
			}
			if r.R == nil || r.R.Restart != r.Ans {
				t.Errorf("standard answer %v: got %+v", r.Ans, r.R)
			}
		}
	}
}
