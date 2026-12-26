package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// A console page left in a background tab or on a phone with its screen off went on asking for the jobs every 2 seconds, the DVS
// status every second and the boot status every 5: every answer is work for the deck's processor that nobody looks at.
func TestConsoleAsksNothingWhileItIsHidden(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	// The page's script as index_script_test.go runs it, with the repeating timers kept and the requests written down.
	driver := regexp.MustCompile(`setInterval:\(\)=>0,`).ReplaceAllString(showUIDriver[:regexp.MustCompile(`const out=\[\];`).FindStringIndex(showUIDriver)[0]],
		`setInterval:(f,ms)=>{timers.push([f,ms]);return timers.length},`)
	driver = regexp.MustCompile(`const errors=\[\];`).ReplaceAllString(driver, `const timers=[],asked=[];`)
	driver = regexp.MustCompile(`fetch:async\(\)=>\(`).ReplaceAllString(driver, `fetch:async u=>(asked.push(String(u)),`)
	driver += `
(async()=>{await new Promise(r=>setImmediate(r));
vm.runInContext('lastUI={board:"JC11"}',ctx); // the deck's settings have arrived; its DVS row is shown
const round=async hidden=>{await new Promise(r=>setImmediate(r));document.hidden=hidden;asked.length=0;for(const [f] of timers)f();await new Promise(r=>setImmediate(r));return asked.map(u=>u.replace(/^\//,'').replace(/\?.*/,'')).sort().join(' ')};
console.log(JSON.stringify([await round(true),await round(false),timers.length]))})();
`
	dir := t.TempDir()
	pagePath, driverPath := filepath.Join(dir, "index.html"), filepath.Join(dir, "driver.js")
	if err := os.WriteFile(pagePath, page, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driverPath, []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, driverPath, pagePath).CombinedOutput()
	if err != nil {
		t.Fatalf("the page script did not run: %v\n%s", err, out)
	}
	want := `["","api/dvs/status api/jobs boot-status",3]` + "\n"
	if string(out) != want {
		t.Errorf("requests of the repeating timers, hidden then shown:\n got %swant %s", out, want)
	}
}
