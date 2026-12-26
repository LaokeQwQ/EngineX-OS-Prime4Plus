package webui

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// #546: a library of hundreds of tracks gets better Stems in three taps: show only the tracks whose Stems can get better with the present choice under
// Deck, Stems, check all of them, recalculate. A song whose Stems end after a few seconds (#576, song 8) can always get better.
func TestConsoleStemsBulk_546(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"stemsMgrBetter", "stemsMgrAll"} {
		line := regexp.MustCompile(`(?m)^` + key + `:\[(.*)\],$`).FindSubmatch(page)
		if line == nil || len(regexp.MustCompile(`'(?:[^'\\]|\\.)+'`).FindAll(line[1], -1)) != 4 {
			t.Errorf("%s: %s", key, line)
		}
	}
	if !strings.Contains(string(page), `<input type="checkbox" class="ck" id="stemsAll" data-i18n-aria="stemsMgrAll" style="flex:none;margin:-4px 0 -4px 6px" disabled>`) {
		t.Error("no box to check all")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	var code strings.Builder
	for _, name := range []string{"stemKey", "stemRowOk", "stemLeftover", "stemRowPick", "stemsGrade", "stemBetter", "stemsNoneOn", "filteredStems", "selectedStemRows", "syncStemsButtons"} {
		line := regexp.MustCompile(`(?m)^function ` + name + `\(.*$`).Find(page)
		if line == nil {
			t.Fatalf("the page has no %s", name)
		}
		code.Write(line)
		code.WriteByte('\n')
	}
	tap := regexp.MustCompile(`(?m)^\$\('stemsAll'\)\.onchange=.*$`).Find(page)
	if tap == nil {
		t.Fatal("the box does nothing")
	}
	code.Write(tap)
	script := `const els={},$=id=>els[id]||(els[id]={value:''}),t=(k,n)=>k+(n===undefined?'':':'+n),stemsEngineText=()=>'',stemsSelected=new Set();let lastUI={},stemsNone=null;
const T={},renderStemsFiles=()=>syncStemsButtons();
const f=(id,engine,model,more)=>({drive:'STICK',engine,model,trackId:id,token:'t'+id,libraryUuid:'L',renderable:true,title:'song '+id,artist:'',album:'',trackPath:'',filename:'',engineLabel:'',...more});
let lastStemsData={files:[f(1,'hpss'),f(2,'stock'),f(3,'desktop'),f(4,'htdemucs','htdemucs'),f(5,'htdemucs','htdemucs_ft'),f(6,'engine'),f(7,'stock','',{renderable:false}),f(0,'stock','',{renderable:false,leftover:true}),f(8,'htdemucs','htdemucs_ft',{cut:true}),f(9,'htdemucs','htdemucs_ft',{cut:true,renderable:false})]};
` + code.String() + `
const out=[],say=(...x)=>out.push(x.join(' ')),better=(to,q)=>{lastUI={stemsTarget:to,stemsQuality:q};$('stemsEngineFilter').value='better';return filteredStems().map(f=>f.trackId).join(',')};
say('on the deck:',better('local','high'));say('official:',better('official','high'));say('computer:',better('lan','standard'));say('computer, high:',better('auto','high'));lastUI=null;say('no answer yet:',filteredStems().map(f=>f.trackId).join(','));
better('server','high');syncStemsButtons();const box=()=>[$('stemsAll').disabled,$('stemsAll').checked,$('stemsAll').indeterminate,$('stemsN').textContent,$('stemsAct').hidden].join(' ');say(box());
$('stemsAll').checked=true;$('stemsAll').onchange();say(box());
$('stemsEngineFilter').value='';syncStemsButtons();say('all shown:',box());
$('stemsSearch').value='song 5';syncStemsButtons();say('another one:',box());
$('stemsSearch').value='song 2';$('stemsAll').checked=false;$('stemsAll').onchange();say('one off:',box());
$('stemsSearch').value='nobody';syncStemsButtons();say('nothing shown:',box());
$('stemsSearch').value='';say('left:',selectedStemRows().map(f=>f.trackId).join(','));
process.stdout.write(out.join('\n'))`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	want := `on the deck: 8
official: 1,8
computer: 1,2,3,6,8
computer, high: 1,2,3,4,6,8
no answer yet: 1,8
false false false stemsMgrChecked:0 true
false true false stemsMgrChecked:6 false
all shown: false false true stemsMgrChecked:6 false
another one: false false false stemsMgrChecked:0 true
one off: false false false stemsMgrChecked:0 true
nothing shown: true false false stemsMgrChecked:0 true
left: 1,3,4,6,8`
	if err != nil || string(out) != want {
		t.Errorf("got (%v)\n%s\nwant\n%s", err, out, want)
	}
}
