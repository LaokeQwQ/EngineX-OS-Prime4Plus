package webui

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// seratoServer is traktorServer with a song that carries Serato data beside the Traktor one.
func seratoServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, drive, _ := traktorServer(t)
	root := filepath.Join(s.mediaRoot(), drive)
	if err := os.WriteFile(filepath.Join(root, "Music", "s.mp3"), tf.SeratoSampleMP3(), 0o444); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename) VALUES(2,'../Music/s.mp3','s.mp3')`); err != nil {
		t.Fatal(err)
	}
	return s, drive
}

// A settings file written before #591 keeps working and stays Traktor; the page's choice is kept; a
// run names its program, and without a name it is the Traktor import it always was.
func TestSeratoImportFromTheConsole(t *testing.T) {
	s, drive := seratoServer(t)
	if err := os.WriteFile(s.traktorSettingsPath(), []byte(`{"enabled":true,"slots":"buttons"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, v := traktorCall(t, s.handleTraktorSettings, http.MethodGet, "/api/traktor", "")
	if code != 200 || v["enabled"] != true || v["slots"] != "buttons" || v["program"] != nil {
		t.Fatalf("old settings: %d %v", code, v)
	}
	if code, v = traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true,"program":"serato"}`); code != 200 || v["program"] != "serato" {
		t.Fatalf("save: %d %v", code, v)
	}
	if _, v = traktorCall(t, s.handleTraktorSettings, http.MethodGet, "/api/traktor", ""); v["program"] != "serato" {
		t.Fatalf("kept: %v", v)
	}
	if code, _ = traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true,"program":"rekordbox"}`); code != http.StatusBadRequest {
		t.Fatalf("a third program: %d", code)
	}
	run := func(query string) (int, map[string]any) {
		return traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?drive="+drive+query, "")
	}
	if code, _ := run("&program=rekordbox"); code != http.StatusBadRequest {
		t.Fatalf("a third program: %d", code)
	}
	// No program: Traktor, whatever the page was left on.
	code, v = run("&preview=1")
	if code != 200 || v["withTag"] != float64(1) || v["preview"] != float64(1) || v["tracks"].([]any)[0].(map[string]any)["path"] != "../Music/a.mp3" {
		t.Fatalf("traktor preview: %d %v", code, v)
	}
	var buf syncBuffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	code, v = run("&program=serato&preview=1")
	if code != 200 || v["withTag"] != float64(1) || v["preview"] != float64(1) || v["tracks"].([]any)[0].(map[string]any)["path"] != "../Music/s.mp3" {
		t.Fatalf("serato preview: %d %v", code, v)
	}
	if want := "serato preview from a drive: checked=2 withSeratoData=1 imported=0 queued=0 wouldImport=1 skipped=0"; !strings.Contains(buf.String(), want) || strings.Contains(buf.String(), "s.mp3") {
		t.Fatalf("log: %s", buf.String())
	}
	if code, v = run("&program=serato"); code != 200 || v["imported"] != float64(1) {
		t.Fatalf("serato import: %d %v", code, v)
	}
	if code, v = run("&program=traktor"); code != 200 || v["imported"] != float64(1) {
		t.Fatalf("traktor after it: %d %v", code, v)
	}
	// Turned off, both are off.
	if code, _ = traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":false}`); code != 200 {
		t.Fatal(code)
	}
	if code, v = run("&program=serato"); code != http.StatusConflict || !strings.Contains(v["error"].(string), "Serato") {
		t.Fatalf("off: %d %v", code, v)
	}
}

// Waiting Serato edits are counted as such on the drive's row.
func TestDrivesSayWhichSeratoEditsWait(t *testing.T) {
	s, drive := seratoServer(t)
	root := filepath.Join(s.mediaRoot(), drive)
	if err := enginedb.QueuePending(t.Context(), root, func(p *enginedb.Pending) {
		p.Traktor = append(p.Traktor,
			enginedb.PendingTraktor{TrackID: 1, Path: "../Music/a.mp3", Rate: 44100},
			enginedb.PendingTraktor{TrackID: 2, Path: "../Music/s.mp3", Rate: 44100, Source: enginedb.SourceSerato})
	}); err != nil {
		t.Fatal(err)
	}
	if q := drivesNow(t, s)[drive].Queued; q == nil || q.Total != 2 || q.Traktor != 1 || q.Serato != 1 {
		b, _ := json.Marshal(q)
		t.Fatalf("%s", b)
	}
}

// The page with Serato chosen: every word it says has four languages, the run names the program, the
// report says what was left out of a tag, and no Traktor wording is left.
func TestConsoleRunsTheSeratoImport(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"tkProgram", "tkHint_sr", "tkOn_sr", "tkOverwrite_sr", "tkOverwriteAsk_sr", "tkOff_sr", "tkDone_sr", "tkWould_sr", "tkDoneNAS_sr", "qSerato",
		"tkWhy_tag_damaged_sr", "tkWhy_timing_unknown_sr", "tkWhy_nothing_to_import_sr", "tkWhy_" + strings.ReplaceAll(enginedb.WhyNotMP3, "-", "_"),
		"tkSkip_unsupported_slot", "tkSkip_bad_position", "tkSkip_damaged_entry", "tkSkip_pad_taken", "tkSkip_removed_in_serato", "tkSkip_no_place"}
	for _, k := range keys {
		m := regexp.MustCompile(`(?m)^` + k + `:\[(.*)\],$`).FindSubmatch(page)
		if m == nil {
			t.Errorf("the page has no words for %s", k)
			continue
		}
		if n := len(regexp.MustCompile(`'(?:[^'\\]|\\.)*'`).FindAll(m[1], -1)); n != 4 {
			t.Errorf("%s has %d languages", k, n)
		}
		if k != "tkProgram" && strings.Contains(string(m[1]), "Traktor") {
			t.Errorf("%s speaks of Traktor", k)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	var code strings.Builder
	line := regexp.MustCompile(`(?m)^const runTraktor=.*$`).Find(page)
	if line == nil {
		t.Fatal("the page has no runTraktor")
	}
	code.Write(line)
	script := `const T=new Proxy({},{get:(_,k)=>/^(tkWhy|tkSkip)_|_sr$/.test(k)&&!String(k).startsWith('tkWhy_not_mp3_')?1:undefined}),t=(k,...a)=>k+(a.length?'('+a.join(',')+')':'');
class El{constructor(){this.value='';this.textContent='';this.checked=false}}
const els={},$=id=>els[id]||(els[id]=new El()),asked=[],sent=[];let busy=null,lastDrives=[{name:'CARD'}],report={};const confirm=async(m,b)=>{asked.push(m);return true},action=f=>busy=f();
const post=async p=>{sent.push(p);return report},showDrives=async()=>{};
` + code.String() + `
const out=[];
(async()=>{$('tkProgram').value='serato';runTraktor(true);await busy.catch(e=>out.push(e.message));
$('tkOn').checked=true;$('tkDrive').value='CARD';report={preview:1,skipped:1,withTag:2,checked:2,tracks:[{path:'a.mp3',result:'would-import',pads:['A 0.000 s'],skippedMarkers:[{what:'hot cue 2',why:'removed-in-serato'}]},{path:'b.flac',result:'skipped',why:'not-mp3'}],left:[{path:'b.flac',result:'skipped',why:'not-mp3',detail:'flac'},{path:'c.mp3',result:'skipped',why:'nothing-to-import'}]};
runTraktor(true);await busy;out.push($('tkState').textContent,$('tkReport').textContent.replaceAll('\n',' ~ '));
report={imported:1,queued:0,skipped:0,withTag:1,checked:1,tracks:[]};$('tkOverwrite').checked=true;runTraktor(false);await busy;out.push(asked.join(),$('tkState').textContent,sent.join());
process.stdout.write(out.join('\n'))})().catch(e=>{console.log(e.stack);process.exit(1)})`
	got, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	same(t, "the page", string(got), `tkOff_sr
tkWould_sr(1,1,2,2)
tkLeft tkWhy_not_mp3 ~   b.flac (flac) ~  ~ tkLeft tkWhy_nothing_to_import_sr ~   c.mp3 ~  ~ a.mp3 | would-import | A 0.000 s | hot cue 2: tkSkip_removed_in_serato
tkOverwriteAsk_sr
tkDone_sr(1,0,0,1,1)
traktor/import?drive=CARD&preview=1&program=serato,traktor/import?drive=CARD&overwrite=1&program=serato`)
}
