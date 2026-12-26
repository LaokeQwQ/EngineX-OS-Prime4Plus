package webui

import (
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// #549, the report of 2026-12-24: "no track was shown under 'without stems' despite 300+ songs lacking
// stems, but after a minute or two the songs were correctly shown". While an answer is on its way the
// page says that it looks, and how far, whatever is chosen above the list; "none" is an answer.
func TestConsoleSaysThatTheStemsManagerIsStillLooking(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	var code strings.Builder
	for _, name := range []string{"stemKey", "stemItem", "stemRowOk", "stemLeftover", "stemRowPick", "stemsGrade", "stemBetter", "stemsNoneOn", "stemsNoneAll", "stemsNoneFits", "loadStemsNone", "stemsWaits", "stemsLook",
		"stemsLookPoll", "stemsLookSay", "stemsFilter", "filteredStems", "selectedStemRows", "syncStemsButtons", "fillStemsFilter", "renderStemsFiles", "loadStemsFiles"} {
		if line := regexp.MustCompile(`(?ms)^(?:async )?function ` + name + `\(.*?^(?:async function|function|//|let |\$\()`).Find(page); line != nil {
			code.Write(line[:strings.LastIndex(string(line), "\n")+1])
		}
	}
	script := `const T={},t=(k,...a)=>k+(a.length?'('+a.join(',')+')':''),fmtBytes=n=>n+'B',stemsEngineText=f=>f.engine,srvText=x=>x;let lastUI={},stemsFilesSent=0,stemsFilesApplied=0,lastStemsData=null,stemsLooks=0,stemsLookAt=null,stemsLookErr='',stemsLookTimer=0;
const stemsSelected=new Set();let stemsNone=null,stemsNoneSent=0,stemsNoneApplied=0;
class El{constructor(){this.children=[];this.value='';this.textContent=''}append(...c){this.children.push(...c)}replaceChildren(...c){this.children=c}get options(){return this.children}}
const els={},$=id=>els[id]||(els[id]=new El()),document={createElement:()=>new El()},action=f=>f().catch(()=>{});
let timers=[];const setTimeout=f=>timers.push(f),clearTimeout=()=>{timers=[]},later=async()=>{const l=timers;timers=[];for(const f of l)await f();await tick()},tick=()=>new Promise(r=>setImmediate(r));
let look={looking:true,drive:'CARD',percent:0};const open={},api=p=>p==='stems/look'?Promise.resolve(look):new Promise((yes,no)=>{open[p.split('?')[0]]={yes,no}});
` + code.String() + `
const song=(id,drive,engine)=>({drive,trackId:id,token:'t',libraryUuid:'L',renderable:true,title:'song '+id,artist:'',album:'',trackPath:'',filename:'',engine,engineLabel:'',sizeBytes:0});
const out=[],now=()=>[$('stemsMgrState').textContent.trim(),...$('stemsRows').children.map(c=>c.textContent||'row')].join(' | ')||'NOTHING SAID',say=w=>out.push(w+': '+now());
(async()=>{loadStemsFiles().catch(()=>{});await tick();say('opened');look.percent=43;await later();say('a second later');
$('stemsEngineFilter').value='better';stemsFilter();await tick();say('better ones, no list yet');
$('stemsEngineFilter').value='none';stemsFilter();await tick();say('without Stems');
open['stems/missing'].yes({files:[song(1,'CARD',''),song(2,'CARD','')],total:900});await tick();say('answered');
$('stemsDriveFilter').value='STICK';stemsFilter();await tick();say('another drive');renderStemsFiles();say('drawn again meanwhile');
open['stems/missing'].yes({files:[],total:0});await tick();say('none on it');
$('stemsEngineFilter').value='hpss';$('stemsDriveFilter').value='';stemsFilter();await tick();say('a source, first list still open');
open['stems/files'].no(Error('no answer'));await tick();say('failed');
loadStemsFiles().catch(()=>{});await tick();say('tried again');open['stems/files'].yes({files:[song(3,'CARD','hpss')],drives:['CARD','STICK'],engines:['hpss']});await tick();say('there');
$('stemsDriveFilter').value='STICK';stemsFilter();say('really none');
process.stdout.write(out.join('\n'))})().catch(e=>{console.log(e.stack);process.exit(1)})`
	got, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	same(t, "the page", string(got), `opened: stemsMgrNoneLook
a second later: stemsMgrNoneLook stemsMgrLookAt(CARD,43)
better ones, no list yet: stemsMgrNoneLook stemsMgrLookAt(CARD,43)
without Stems: stemsMgrNoneLook stemsMgrLookAt(CARD,43)
answered: stemsMgrNoneMost(2,900) | row | row
another drive: stemsMgrNoneLook stemsMgrLookAt(CARD,43)
drawn again meanwhile: stemsMgrNoneLook stemsMgrLookAt(CARD,43)
none on it: stemsMgrNoneN(0,0) | nNothing
a source, first list still open: stemsMgrNoneLook stemsMgrLookAt(CARD,43)
failed: stemsMgrLookFail(no answer)
tried again: stemsMgrNoneLook
there: stemsMgrSummary(1,0B) | row
really none: stemsMgrSummary(0,0B) | nNothing`)
}

// What the page is told: that a list is being made, of which drive, and how far it is.
func TestStemsLookSaysHowFar(t *testing.T) {
	s := New(Config{MediaRoot: t.TempDir(), UIDir: t.TempDir(), StateDir: t.TempDir(), DataRoot: t.TempDir()}, nil)
	ask := func() (v struct {
		Looking bool
		Drive   string
		Percent int
	}) {
		t.Helper()
		w := httptest.NewRecorder()
		s.stemsLookGet(w, httptest.NewRequest("GET", "/api/stems/look", nil))
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return
	}
	if ask().Looking {
		t.Fatal("nothing is being looked for")
	}
	end := s.stemsMgr.look.begin()
	s.stemsMgr.look.part("CARD", 0, 50)(300, 600)
	if v := ask(); !v.Looking || v.Drive != "CARD" || v.Percent != 25 {
		t.Fatalf("half of the first half: %+v", v)
	}
	s.stemsMgr.look.part("", 50, 100)(600, 600)
	if v := ask(); v.Percent != 99 {
		t.Fatalf("not there before the answer is: %+v", v)
	}
	end()
	if ask().Looking {
		t.Fatal("the list is made")
	}
	s.stemsMgr.look.begin()
	if v := ask(); v.Percent != 0 || v.Drive != "" {
		t.Fatalf("the next list begins at the end of the last: %+v", v)
	}
}

// A large library: the two lists tell how far they are, and say the same as before.
func TestStemsListsTellHowFarTheyAre(t *testing.T) {
	g := newNoneRig(t)
	want := g.none("").String()
	for _, p := range []string{"/api/stems/files", "/api/stems/missing"} {
		if w := g.do(smReq("GET", p, "", "")); w.Code != 200 {
			t.Fatalf("%s: %d", p, w.Code)
		}
		l := &g.s.stemsMgr.look
		l.mu.Lock()
		if l.lists != 0 {
			t.Errorf("%s: still counted as being made", p)
		}
		l.mu.Unlock()
	}
	if got := g.none("").String(); got != want {
		t.Fatalf("%s, want %s", got, want)
	}
}
