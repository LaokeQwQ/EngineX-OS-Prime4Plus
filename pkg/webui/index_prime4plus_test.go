package webui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The generic settings driver invents a DOM node for every id. That hid a
// fatal startup error when the PRIME 4+ handlers survived a console redesign
// but the fan selector did not. Run both scripts against the ids in the page,
// then exercise the new cards without contacting a deck or a release server.
func TestPrime4PlusConsoleCards(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, ok := strings.Cut(showUIDriver, "vm.runInContext(script,ctx,")
	if !ok {
		t.Fatal("console driver initialization changed")
	}
	dir := t.TempDir()
	pagePath, driverPath := filepath.Join(dir, "index.html"), filepath.Join(dir, "cards.js")
	if err := os.WriteFile(pagePath, page, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driverPath, []byte(prefix+prime4PlusConsoleDriver), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, driverPath, pagePath).CombinedOutput(); err != nil {
		t.Fatalf("console cards: %v\n%s", err, out)
	}
}

const prime4PlusConsoleDriver = `
const assert=require('node:assert/strict'),run=s=>vm.runInContext(s,ctx);
const html=page.slice(0,s-8),ids=[...html.matchAll(/\bid="([\w-]+)"/g)].map(m=>m[1]);
assert.equal(ids.length,new Set(ids).size,'duplicate element id');
const get=document.getElementById;
const el=document.getElementById=id=>{assert(ids.includes(id),'missing element: '+id);return get(id)};
const toggles=[...html.matchAll(/data-toggle="([^"]+)"/g)].map(m=>{const e=mk(m[1]);e.dataset.toggle=m[1];return e});
const toggle=k=>toggles.find(e=>e.dataset.toggle===k);
const ime=mk('imeMode');ime.dataset.seg='imeMode';ime.matches=()=>false;
const modes=['native','zh'].map(v=>{const b=mk(v);b.dataset.v=v;b.classList.toggle=(_,on)=>b.on=on;return b});
ime.querySelectorAll=()=>modes;
document.querySelectorAll=q=>q==='[data-toggle]'?toggles:q==='[data-seg]'?[ime]:[];
for(let i=1;i<=4;i++){const m=el('mixstreamFx'+i);m.append=o=>m.options.push(o.value)}
const calls=[];
const ui={board:'PRIME4PLUS',capabilities:{stagelinqTimeout:true},stagelinqTimeout:15,
 imeMode:'zh',imeFuzzy:true,keyShiftPads:true,keyShiftCue:0,fanMode:'cool',perfProfile:'performance',
 autoSched:true,autoGc:true,stageLinqRelay:true,githubMirror:'gh-proxy',githubRepo:'test/firmware'};
const replies={
 ui,bluetooth:{layers:[]},drives:[],sessions:[],'hook-features':{features:[]},jobs:{jobs:[]},thermal:{available:true,tempValid:false,fanPercent:94,memAvailMB:300,memTotalMB:1024,schedTier:'cool'},
 theme:{bootAnim:'vinyl',wallpaper:{opacity:0}},'network/status':{tcpCongestion:'cubic',stageLinq:{listening:true}},
 update:{currentVersion:'1',latestVersion:'2',updateAvailable:true,releaseUrl:'https://example.org/release'}
};
ctx.fetch=async(url,opts={})=>{
 calls.push((opts.method||'GET')+' '+url);
 return {ok:true,status:200,json:async()=>replies[url.split('?')[0].slice(5)]||{},headers:{get:()=>null}}
};
(async()=>{
 for(const script of page.matchAll(/<script(?: [^>]*)?>([\s\S]*?)<\/script>/g))run(script[1]);
 await new Promise(r=>setImmediate(r));
 assert(!calls.some(c=>c.includes('/update')),'opening the console must not start an update check');
 for(const [section,k] of [['s-deck','thermal'],['s-deck','theme'],['s-deck','network'],['s-help','updates']]){
  const part=html.split('<section class="sec'+(section==='s-help'?' hp':'')+'" id="'+section+'">')[1].split('<section class="sec')[0];
  assert(part.includes('data-go="'+section+'.'+k+'"')&&part.includes('data-pg="'+k+'"'),k);
 }
 run('showUI('+JSON.stringify(ui)+')');
 for(const k of ['fanMode','perfProfile','githubMirror','stagelinqTimeout','keyShiftCue'])assert.equal(el(k).value,String(ui[k]),k);
 for(const k of ['imeFuzzy','keyShiftPads','autoSched','autoGc','stageLinqRelay'])assert(toggle(k).checked&&typeof toggle(k).onchange==='function',k);
 assert(html.includes('data-seg="imeMode"')&&modes[1].on&&!modes[0].on);
 for(let i=1;i<=4;i++)assert.deepEqual(el('mixstreamFx'+i).options,Array.from(run('MIXSTREAM_FX')));
 const sl=el('stagelinqTimeout');
 assert(!sl.closest().hidden);
 document.activeElement=sl;sl.value='30';
 run('showUI({...lastUI,featuresOff:["stagelinq-timeout"]})');
 assert(sl.closest().hidden);assert.equal(sl.value,'30');document.activeElement=null;
 for(const [pg,endpoint] of [['thermal','thermal'],['theme','theme'],['network','network/status']]){
  calls.length=0;await run("area='s-deck';page='"+pg+"';refreshDeckPage()");
  assert(calls.includes('GET /api/'+endpoint),pg);
 }
 assert(el('thermalBadgeTxt').textContent.includes('94%'));
 assert(el('schedStatusVal').textContent.includes('cool'));
 assert.equal(el('bootAnim').value,'vinyl');assert.equal(el('wpOpacityVal').textContent,'0%');
 assert(el('netTcpVal').textContent.includes('CUBIC'));
 for(const k of ['wpFile','bsFile','themeImportFile','bootAnim','wpOpacity'])assert.equal(typeof el(k).onchange,'function',k);
 for(const k of ['wpCropCancel','wpCropConfirm','themeSaveColors','bsPreviewDeckBtn','netOptBtn','netPingBtn','netRefreshBtn','reclaimBtn'])assert.equal(typeof el(k).onclick,'function',k);
 run("setLang('es',false,true)");assert(el('thermalBadgeTxt').textContent.includes('Error'));
 calls.length=0;
 for(const [k,v] of [['githubMirror','off'],['keyShiftCue','8'],['fanMode','quiet'],['perfProfile','balanced']]){
  el(k).value=v;await el(k).onchange();assert(calls.includes('POST /api/ui?'+k+'='+v),k);
 }
 toggle('stageLinqRelay').checked=false;await toggle('stageLinqRelay').onchange();
 assert(calls.includes('POST /api/ui?stageLinqRelay=0')&&calls.includes('GET /api/network/status'));
 assert.equal(el('fwSource').textContent,ui.githubRepo);
 assert(!calls.some(c=>c.includes('/update')));
 calls.length=0;
 const link=el('releaseLink');link.removeAttribute=k=>link[k]=null;
 await el('checkUpdate').onclick();
 assert.equal(link.href,replies.update.releaseUrl);assert(!link.hidden);
 replies.update.releaseUrl='ftp://example.org/release';
 await el('checkUpdate').onclick();assert(link.hidden&&!link.href);
 assert.deepEqual(calls,['GET /api/update','GET /api/update']);
 run("cfShow({publicUrl:'mailto:example@example.org'});tsShow({authUrl:'ftp://example.org/release'})");
 assert(el('cfUrlRow').hidden&&el('tsLink').hidden);
 run("Object.assign(wpCrop,{img:{},nw:2000,nh:800,ox:-5000,oy:200});wpCropClamp()");
 assert.equal(run('wpCrop.ox'),-720);assert.equal(run('wpCrop.oy'),0);
})().catch(e=>{console.error(e);process.exitCode=1});
`
