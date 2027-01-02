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
 playlistButtons:true,showStemsSource:true,autoSched:true,autoGc:true,stageLinqRelay:true,githubMirror:'gh-proxy',githubRepo:'test/firmware'};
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
 for(const [section,k] of [['s-deck','thermal'],['s-deck','performance'],['s-deck','theme'],['s-deck','network'],['s-help','updates']]){
  const part=html.split('<section class="sec'+(section==='s-help'?' hp':'')+'" id="'+section+'">')[1].split('<section class="sec')[0];
  assert(part.includes('data-go="'+section+'.'+k+'"')&&part.includes('data-pg="'+k+'"'),k);
 }
 run('showUI('+JSON.stringify(ui)+')');
 assert.equal(el('bootStockLabel').textContent,run("t('bootStockPlus')"));
 for(const k of ['fanMode','perfProfile','githubMirror','stagelinqTimeout','keyShiftCue'])assert.equal(el(k).value,String(ui[k]),k);
 for(const k of ['imeFuzzy','keyShiftPads','autoSched','autoGc','stageLinqRelay','playlistButtons','showStemsSource'])assert(toggle(k).checked&&typeof toggle(k).onchange==='function',k);
 assert(html.includes('data-seg="imeMode"')&&modes[1].on&&!modes[0].on);
 // Refreshing the import menus must retain both the PRIME 4+ SATA badge
 // and the upstream mount identity used to guard the drop target.
 const strip=el('healthStrip'),sata=el('sataBadge');
 strip.querySelectorAll=()=>[sata];
 replies.drives=[{name:'SSD',kind:'hd',mount:'m1',free:2**30,total:2**34}];
 await run('showDrives()');
 assert(!strip.hidden&&!sata.hidden&&el('sataBadgeTxt').textContent.includes('1.0'));
 el('dropDrive').value='SSD';el('dropPlaylist').value=' Friday ';
 const target=run('dropTarget()');
 assert.equal(target.drive.mount,'m1');assert.equal(target.playlist,'Friday');
 replies.drives=[];await run('showDrives()');
 assert(strip.hidden&&sata.hidden&&!run('dropTarget().drive'));
 assert.equal(target.drive.mount,'m1');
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
 // Opening or editing the panel never enables a performance pad, Drop Guide or Radar.
 for(const k of ['rollShiftLayer','keyPlayHold','keyPlayVocal','buildSpace','wordDecay','relayLatch','dropGuide','vocalRadar'])assert.equal(toggle(k).checked,false,k);
 for(const k of ['mixMemory','gigMemory','streamStemsAuto'])assert.equal(toggle(k).checked,true,k);
 for(const [k,v] of Object.entries({keyPlayScale:'chromatic',keyPlayGlide:'off',buildCurve:'even',wordPitch:'0',guideA:'1',guideB:'2',guideCueA:'1',guideCueB:'1',radarBars:'16'})){
  assert.equal(el(k).value,v,k);assert.equal(typeof el(k).onchange,'function',k);
 }
 assert(!el('keyPlayScaleRow').hidden&&!el('performancePanel').hidden&&!el('performanceScenes').hidden);
 assert(el('guideCueARow').hidden&&el('guideCueBRow').hidden&&el('radarBarsRow').hidden);
 assert(html.includes('<script defer src="/performance_panel.js"></script>')&&html.includes('<script defer src="/performance_scenes.js"></script>'));
 const paintPrefs=()=>run('showUI('+JSON.stringify(ui)+')');
 assert(!el('rollShiftLayerRow').hidden&&el('rollShiftMap').hidden&&!el('performanceTabs').hidden);
 // Search before assigning any Custom pads or enabling a layer. Use the actual
 // Deck rows and their alias keys, not a second copy of the translation table.
 {
  const deck=html.split('id="s-deck"')[1].split('<section class="sec')[0],pages=[],targets=new Map();
  const classes=()=>({contains:()=>false,toggle(k,v){this[k]=v}});
  ui.beatFxNames=['Echo','Delay'];paintPrefs();
  const list={id:'beatFxHideList',hidden:el('beatFxHideList').hidden,classList:classes(),querySelector:()=>null};
  for(const part of deck.split('<div class="pg"').slice(1)){
   const rows=[],pg={classList:classes(),querySelectorAll:q=>q==='.setting'?rows:[]};
   for(const [,attrs,alias,title] of part.matchAll(/<div class="setting"([^>]*data-search="([^"]+)"[^>]*)>\s*<div class="txt"><b data-i18n="([^"]+)"/g)){
    const id=attrs.match(/\bid="([^"]+)"/)?.[1];
    const row={classList:classes(),dataset:{search:alias},hidden:id&&el(id).hidden,
     querySelector:q=>q==='b',textContent:run("t('"+title+"')")};
    rows.push(row);targets.set(title,{row,pg});
    if(id==='beatFxHideRow')rows.push(list);
   }
   if(rows.length)pages.push(pg);
  }
  const input=el('find'),query=document.querySelectorAll,timer=ctx.setTimeout,prev=run('area');
  const fx=targets.get('tBeatFxHide').row;
  const group={querySelector:()=>[fx,list].find(r=>!r.hidden&&!r.classList.miss)};
  document.querySelectorAll=q=>q==='#s-deck .pg'?pages:q==='#s-deck .audioGroup'?[group]:query(q);
  ctx.setTimeout=f=>f(); // flush the input debounce without sleeping
  run("area='s-deck'");
  assert(el('customPadsRow').hidden&&!el('performanceSettings').hidden);
  for(const [title,terms] of [
   ['tVocalRadar',['人声雷达','双盘雷达','A/B Radar']],
   ['tRollShiftLayer',['鼓组Roll','Vocal Roll','Drum Roll','自动加花','AutoBuildUp']],
   ['tInstantStems',['即时分轨','Instant Stems']],
   ['tPadModeSlot1',['模式键','Mode keys']],
   ['tPadModeSlot4',['模式鍵','Pad modes']]
  ]){
   const target=targets.get(title);
   assert(target,title+' missing from Deck search');
   for(const term of terms){
    input.value=term;input.oninput();
    assert(target.pg.classList.on&&!target.row.hidden&&target.row.classList.miss===false,term+' → '+title);
   }
  }
  // The Beat FX checkboxes have no title of their own. They follow their parent in search.
  input.value='节拍效果';input.oninput();
  assert(!group.hidden&&!fx.classList.miss&&!list.hidden&&list.classList.miss===false);
  input.value='no-such-deck-setting';input.oninput();
  assert(group.hidden&&list.classList.miss,'an unmatched group should not take up space');
  assert(!el('foundNone').hidden,'old matches must clear');
  input.value='';document.querySelectorAll=query;ctx.setTimeout=timer;run('area='+JSON.stringify(prev));
  delete ui.beatFxNames;paintPrefs();
 }
 // The physical Shift + ROLL layer is independent of Custom and Echo.
 ui.rollShiftLayer=true;ui.stemsFx=false;paintPrefs();
 assert(toggle('rollShiftLayer').checked&&!el('rollShiftMap').hidden&&el('rollShiftNotice').hidden);
 assert(el('customPadsRow').hidden);
 assert(!el('buildCurveRow').hidden&&!el('buildSpaceRow').hidden);
 assert(el('wordPitchRow').hidden&&el('wordDecayRow').hidden&&el('relaySettings').hidden);
 for(const [key,value,msg] of [['performanceMode','club','rollLayerStandard'],['featuresOff',['stems'],'cpStemRollOff'],
                               ['featuresOff',['dsp-guards'],'cpStemRollDsp'],['safeMode',true,'safeModeApply']]){
  ui[key]=value;paintPrefs();
  assert(!el('rollShiftNotice').hidden&&toggle('rollShiftLayer').checked);
  assert.equal(el('rollShiftNotice').textContent,run("t('"+msg+"')"));
  delete ui[key];
 }
 ui.rollShiftLayer=false;paintPrefs();
 assert(el('rollShiftMap').hidden&&el('rollShiftNotice').hidden);
 assert(el('buildCurveRow').hidden&&el('buildSpaceRow').hidden);
 Object.assign(ui,{dropGuide:true,vocalRadar:true,keyShiftPads:false,keyPlayVocal:true,mixMemory:false,gigMemory:false,streamStemsAuto:false});paintPrefs();
 assert(el('keyShiftCueRow').hidden&&el('keyPlayScaleRow').hidden&&!el('guideCueARow').hidden&&!el('guideCueBRow').hidden&&!el('radarBarsRow').hidden);
 for(const k of ['mixMemory','gigMemory','streamStemsAuto'])assert.equal(toggle(k).checked,false,k);
 ui.keyShiftPads=true;paintPrefs();
 assert.equal(el('keyPlayVocalHint').textContent,run("t('cpNoFx')"));
 assert(!el('keyShiftCueRow').hidden);
 assert.equal(el('keyShiftCue').disabled,true);
 const priorCue=el('keyShiftCue').value;
 ui.keyPlayVocal=false;paintPrefs();
 assert.equal(el('keyShiftCue').disabled,false);
 assert.equal(el('keyShiftCue').value,priorCue);
 ui.keyPlayVocal=true;paintPrefs();
 for(const [k,v,query] of [['guideA','2','guideA=2&guideB=1'],['guideB','1','guideA=2&guideB=1'],['guideB','4','guideA=1&guideB=4'],
                            ['keyPlayScale','minor'],['keyPlayGlide','long'],['buildCurve','early'],['wordPitch','-12'],['guideCueA','8'],['guideCueB','5'],['radarBars','32']]){
  calls.length=0;el(k).value=v;const write=el(k).onchange();
  if(k==='guideA'||k==='guideB')assert(el('guideA').disabled&&el('guideB').disabled);
  await write;
  assert(!el('guideA').disabled&&!el('guideB').disabled);
  assert(calls.includes('POST /api/ui?'+(query||k+'='+v)),k);
 }
 for(const k of ['rollShiftLayer','keyPlayHold','keyPlayVocal','buildSpace','wordDecay','relayLatch','dropGuide','vocalRadar','mixMemory','gigMemory','streamStemsAuto']){
  calls.length=0;const button=toggle(k),next=!button.checked;button.checked=next;await button.onchange();
  assert(calls.includes('POST /api/ui?'+k+'='+(next?1:0)),k);
 }
 // The Custom editor posts one action on the selected side. Its two stem
 // rolls have all six lengths irrespective of the regular Roll triplet bank.
 document.createElement=id=>{
  const e=mk(id);e.style.setProperty=()=>{};e.append=(...a)=>e.children.push(...a);return e
 };
 let picker;
 el('customPadsPick').replaceChildren=(...nodes)=>picker=nodes;
 const pick=k=>picker[1].children.find(e=>e.dataset.cp===k),lengths=()=>picker[2].children.map(e=>e.textContent);
 const pads=Array(16).fill('CUE1');
 Object.assign(ui,{customPads:pads,customPadsSplit:true,padModeSlots:['CUSTOM'],stemsFx:false});
 const select=(slot)=>run('cpAt='+slot+';showUI('+JSON.stringify(ui)+')');
 select(10);
 assert(pick('cpVocalRoll')&&pick('cpDrumRoll')&&pick('cpFx')&&pick('cpRoll'));
 const choose=async(button,slot,job)=>{
  const want=pads.slice();want[slot]=job;calls.length=0;
  await button.onclick();assert(calls.includes('POST /api/ui?customPads='+encodeURIComponent(want.join(','))),job);
  pads[slot]=job;select(slot);
 };
 await choose(pick('cpVocalRoll'),10,'VOCAL_ROLL_1/2');
 assert.equal(picker[3].textContent,run("t('cpNoFx')"));
 ui.stemsFx=true;select(10);
 assert.equal(picker[3].textContent,run("t('cpStemRollHint')"));
 const beats=['1/32','1/16','1/8','1/4','1/2','1'];
 assert.deepEqual(lengths(),beats);
 await choose(picker[2].children[0],10,'VOCAL_ROLL_1/32');
 ui.rollHideTriplets=true;select(3);
 await choose(pick('cpDrumRoll'),3,'DRUM_ROLL_1/2');
 assert.deepEqual(lengths(),beats);
 await choose(picker[2].children[5],3,'DRUM_ROLL_1');
 assert.equal(pads[10],'VOCAL_ROLL_1/32');
 assert.equal(run("padDark('ROLL_1/4T')"),'cpNoRoll');
 // Performance pads are independent, including their right-hand assignments.
 assert(el('buildCurveRow').hidden&&el('buildSpaceRow').hidden&&el('wordPitchRow').hidden&&el('wordDecayRow').hidden&&el('relaySettings').hidden);
 await choose(pick('cpBuildUp'),3,'AUTO_BUILD_UP_8');
 assert.deepEqual(lengths(),['4','8','16','32']);
 assert(!el('buildCurveRow').hidden&&!el('buildSpaceRow').hidden);
 await choose(picker[2].children[3],3,'AUTO_BUILD_UP_32');
 select(11);await choose(pick('cpLastWord'),11,'LAST_WORD_1');
 assert.deepEqual(lengths(),['1/4','1/2','1','2','3','4']);
 assert(!el('wordPitchRow').hidden&&!el('wordDecayRow').hidden);
 await choose(picker[2].children[0],11,'LAST_WORD_1/4');
 select(15);await choose(pick('cpRelay'),15,'STEM_RELAY_VOCAL');
 assert.deepEqual(lengths(),['cpVocal','cpDrums','cpBass','cpMelody','cpMashup'].map(k=>run("t('"+k+"')")));
 assert(!el('relaySettings').hidden);
 await choose(picker[2].children[4],15,'STEM_RELAY_MASHUP');
 assert.equal(picker[3].textContent,run("t('cpMashupHint')"));
 ui.customPadsSplit=false;select(3);
 assert(!el('buildCurveRow').hidden&&el('wordPitchRow').hidden&&el('relaySettings').hidden);
 ui.customPadsSplit=true;ui.stemsFx=false;select(3);
 const assigned=[pads[3],pads[11],pads[15]];
 for(const id of assigned)assert.equal(run("padDark('"+id+"')"),'cpNoFx',id);
 ui.stemsFx=true;ui.featuresOff=['dsp-guards'];select(3);
 for(const id of assigned)assert.equal(run("padDark('"+id+"')"),'cpStemRollDsp',id);
 assert.equal(el('keyPlayVocalHint').textContent,run("t('cpStemRollDsp')"));
 assert.equal(pads[10],'VOCAL_ROLL_1/32');
 pads[3]='DRUM_ROLL_1';
 // Stem rolls need the main output clock. Neither a stock Roll nor Echo does.
 ui.featuresOff=['dsp-guards'];select(3);
 assert.equal(picker[3].textContent,run("t('cpStemRollDsp')"));
 assert.deepEqual(lengths(),beats);
 assert.equal(run("padDark('STEMFX_DRUMS')"),'');
 assert.equal(run("padDark('ROLL_1/4')"),'');
 ui.featuresOff=[];run("lastHF={features:[{name:'dsp-guards',running:'off'}]}");select(10);
 assert.equal(picker[3].textContent,run("t('cpStemRollDsp')"));
 run("lastHF=null");select(10);
 assert.equal(picker[3].textContent,run("t('cpStemRollHint')"));
 ui.featuresOff=['stems'];select(3);
 assert.equal(picker[3].textContent,run("t('cpStemRollOff')"));
 ui.rollShiftLayer=true;ui.board='PRIME4';select(3);
 assert.equal(el('bootStockLabel').textContent,run("t('bootStock')"));
 assert(el('rollShiftLayerRow').hidden&&el('rollShiftMap').hidden&&el('performanceTabs').hidden);
 assert(el('buildCurveRow').hidden&&el('buildSpaceRow').hidden);
 assert(!pick('cpBuildUp')&&!pick('cpLastWord')&&!pick('cpRelay'));
 assert(el('performancePanel').hidden&&el('performanceScenes').hidden&&el('keyPlayHoldRow').hidden&&el('streamStemsAutoRow').hidden);
 assert(!pick('cpDrumRoll')&&!pick('cpVocalRoll')&&pick('cpRoll')&&pick('cpFx'));
 assert.equal(picker[3].textContent,run("t('cpStemRollModel')"));
 assert.deepEqual(lengths(),[]);
})().catch(e=>{console.error(e);process.exitCode=1});
`
