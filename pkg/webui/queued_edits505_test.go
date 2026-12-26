package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// drivesNow is what the page gets for its drives, by name.
func drivesNow(t *testing.T, s *Server) map[string]dropDrive {
	t.Helper()
	w := httptest.NewRecorder()
	s.dropDrivesGet(w, httptest.NewRequest(http.MethodGet, "/api/drives", nil))
	var list []dropDrive
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	out := map[string]dropDrive{}
	for _, d := range list {
		out[d.Name] = d
	}
	return out
}

// A drive with waiting edits says so (#505): the reporter had 587 of them on the card, and nothing on
// the page said that they were there, let alone why the insertion had left them.
func TestDrivesSayWhichEditsWait(t *testing.T) {
	s, drive, _ := traktorServer(t)
	root := filepath.Join(s.mediaRoot(), drive)
	if d := drivesNow(t, s)[drive]; d.Name == "" || d.Queued != nil {
		t.Fatalf("without a queue: %+v", d)
	}
	ctx := context.Background()
	if err := enginedb.QueuePending(ctx, root, func(p *enginedb.Pending) {
		for id := int64(1); id <= 587; id++ {
			p.Traktor = append(p.Traktor, enginedb.PendingTraktor{TrackID: id, Path: "x.mp3", Rate: 44100})
		}
		p.HotCues = append(p.HotCues, enginedb.PendingCue{TrackID: 1}, enginedb.PendingCue{TrackID: 2})
	}); err != nil {
		t.Fatal(err)
	}
	if q := drivesNow(t, s)[drive].Queued; q == nil || q.Total != 589 || q.Traktor != 587 || q.HotCues != 2 || q.Why != "" {
		t.Fatalf("queued, not inserted again yet: %+v", q)
	}
	if err := enginedb.NotePending(ctx, root, enginedb.PendingDamaged, ""); err != nil {
		t.Fatal(err)
	}
	if q := drivesNow(t, s)[drive].Queued; q == nil || q.Total != 589 || q.Why != enginedb.PendingDamaged {
		t.Fatalf("after an insertion that left them: %+v", q)
	}

	db := filepath.Join(root, "Engine Library", "Database2", "m.db")
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "?drive=", "?drive=..", "?drive=nobody"} {
		if code, _ := traktorCall(t, s.queueDiscard, http.MethodPost, "/api/library/queue/discard"+bad, ""); code != http.StatusNotFound {
			t.Fatalf("discard%s: %d", bad, code)
		}
	}
	code, v := traktorCall(t, s.queueDiscard, http.MethodPost, "/api/library/queue/discard?drive="+drive, "")
	if code != 200 || v["discarded"] != float64(589) {
		t.Fatalf("discard: %d %v", code, v)
	}
	after, err := os.ReadFile(db)
	if err != nil || string(after) != string(before) {
		t.Fatalf("discarding touched the library (%v)", err)
	}
	if d := drivesNow(t, s)[drive]; d.Queued != nil {
		t.Fatalf("after discarding: %+v", d.Queued)
	}
}

// The deck's own storage: Engine's internal library lies deeper than the one other decks see.
func TestInternalDriveSaysWhichEditsWait(t *testing.T) {
	media := t.TempDir()
	internal := filepath.Join(media, internalDriveName)
	engine := filepath.Join(internal, "AppDataUser", "AIR Music Technology", "Engine")
	if err := os.MkdirAll(filepath.Join(engine, "Engine Library", "Database2"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: "c", MediaRoot: media, DataRoot: internal, StateDir: t.TempDir()}, nil)
	if err := enginedb.QueuePending(context.Background(), engine, func(p *enginedb.Pending) {
		p.TrackMetadata = append(p.TrackMetadata, enginedb.PendingTrackMetadata{TrackID: 1})
	}); err != nil {
		t.Fatal(err)
	}
	if q := drivesNow(t, s)[internalDriveName].Queued; q == nil || q.Total != 1 || q.TrackMetadata != 1 {
		t.Fatalf("%+v", q)
	}
	// A list that is damaged is shown too, or nobody could get rid of it.
	if err := os.WriteFile(filepath.Join(engine, "Engine Library", "Database2", enginedb.PendingFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if q := drivesNow(t, s)[internalDriveName].Queued; q == nil || q.Why != queueUnreadable {
		t.Fatalf("damaged list: %+v", q)
	}
	if code, v := traktorCall(t, s.queueDiscard, http.MethodPost, "/api/library/queue/discard?drive="+internalDriveName, ""); code != 200 || enginedb.HasPending(engine) {
		t.Fatalf("discard: %d %v", code, v)
	}
}

// What the page makes of it: the drives' waiting edits, the question before they are thrown away, and
// the songs the Traktor preview leaves out, by name and with the reason in words.
func TestConsoleShowsWaitingEditsAndNamesTheSkippedSongs(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, why := range []string{enginedb.PendingTime, enginedb.PendingInUse, enginedb.PendingDamaged, enginedb.PendingNotReady, enginedb.PendingBackup, enginedb.PendingNoTrack, enginedb.PendingFailed, queueUnreadable} {
		if !strings.Contains(string(page), "\nqWhy_"+strings.ReplaceAll(why, "-", "_")+":[") {
			t.Errorf("the page has no words for %q", why)
		}
	}
	for _, why := range []string{enginedb.WhyAlreadyImported, enginedb.WhyAlreadyQueued, enginedb.WhyTagDamaged, enginedb.WhyTimingUnknown, enginedb.WhyNothingToImport, enginedb.WhyNothingNew,
		enginedb.WhyGridWaits, enginedb.WhyFileUnreadable, enginedb.WhyRowChanged, enginedb.WhyNASUnreadable, enginedb.WhyNASUnreachable} {
		if !strings.Contains(string(page), "\ntkWhy_"+strings.ReplaceAll(why, "-", "_")+":[") {
			t.Errorf("the page has no words for %q", why)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	var code strings.Builder
	for _, start := range []string{`function renderQueue\(`, `const runTraktor=`} {
		line := regexp.MustCompile(`(?m)^` + start + `.*$`).Find(page)
		if line == nil {
			t.Fatalf("the page has no %s", start)
		}
		code.Write(append(line, '\n'))
	}
	script := `const T=new Proxy({},{get:(_,k)=>/^(qWhy|tkWhy)_/.test(k)?1:undefined}),t=(k,...a)=>k+(a.length?'('+a.join(',')+')':'');
class El{constructor(){this.children=[];this.value='';this.textContent='';this.checked=false}append(...c){this.children.push(...c)}replaceChildren(...c){this.children=c}setAttribute(){}}
const els={},$=id=>els[id]||(els[id]=new El()),document={createElement:()=>new El()},asked=[],sent=[];let yes=true,said='',busy=null,lastDrives=[],report={};const confirm=async(m,b)=>{asked.push(m+' ['+b+']');return yes},notice=m=>{said=m},action=f=>busy=f();
const post=async p=>{sent.push(p);return p.startsWith('traktor')?report:{discarded:589}},showDrives=async()=>{sent.push('drives');renderQueue()};
` + code.String() + `
const out=[],rows=()=>$('queueRows').children.map(r=>r.children[0].children.map(c=>c.textContent).join(' / ')).join(' ; ');
(async()=>{lastDrives=[{name:'CARD',kind:'sd'}];renderQueue();out.push('none: '+$('queueCard').hidden);
lastDrives=[{name:'CARD',kind:'sd',queued:{total:589,traktor:587,hotCues:2,why:'time',applied:128}},{name:'az01-internal',kind:'internal',queued:{total:1,relocate:1}},{name:'OLD',kind:'usb',queued:{total:0,why:'unreadable'}}];renderQueue();out.push('some: '+$('queueCard').hidden+' '+rows());
const x=$('queueRows').children[0].children[1];yes=false;x.onclick();await busy;out.push('no: '+asked.join()+' '+sent.length);yes=true;x.onclick();await busy;out.push('yes: '+sent.join()+' '+said);
sent.length=0;$('tkOn').checked=true;$('tkDrive').value='CARD';report={preview:587,skipped:1,withTag:588,checked:632,tracks:[{path:'a.mp3',result:'would-import',pads:['B 1.0 s']},{path:'odd.mp3',result:'skipped',why:'timing-unknown'}],left:[{path:'odd.mp3',result:'skipped',why:'timing-unknown',detail:'no rule'}]};runTraktor(true);await busy;out.push('preview: '+$('tkReport').textContent.replaceAll('\n',' ~ '));
report={queued:3,skipped:0,withTag:3,checked:3,tracks:[]};runTraktor(false);await busy;out.push('queued: '+sent.join());
process.stdout.write(out.join('\n'))})().catch(e=>{console.log(e.stack);process.exit(1)})`
	got, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	same(t, "the page", string(got), `none: true
some: false qCount(CARD,589) / qTraktor(587), qCues(2). qWhy_time(128) qNext ; qCount(kInternal,1) / qMove(1). qNextDeck ; qCount(OLD,0) / qWhy_unreadable(0)
no: qDiscardAsk(CARD,589) [qDiscard] 0
yes: library/queue/discard?drive=CARD,drives qDiscarded(589)
preview: tkLeft tkWhy_timing_unknown ~   odd.mp3 (no rule) ~  ~ a.mp3 | would-import | B 1.0 s
queued: traktor/import?drive=CARD&preview=1,traktor/import?drive=CARD,drives`)
}
