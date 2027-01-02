package webui

import (
	"bytes"
	"os/exec"
	"testing"
)

// Exercise the embedded panel with the console's API mocked at its boundary.
// Resolve requests by hand to catch out-of-order render and retry regressions.
func TestPerformancePanelLifecycle(t *testing.T) {
	panel, err := assets.ReadFile("performance_panel.js")
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	cmd := exec.Command(node, "-")
	cmd.Stdin = bytes.NewReader(bytes.Join([][]byte{
		[]byte(performancePanelDOM), panel, []byte(performancePanelChecks),
	}, []byte("\n")))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("performance panel: %v\n%s", err, out)
	}
}

const performancePanelDOM = `
const assert = require('assert').strict;
class Element {
  constructor(tag) {
    this.tag = tag;
    this.attrs = {};
    this.style = {};
    this.dataset = {};
    this.textContent = '';
  }
  set innerHTML(_) { throw Error('use textContent for track metadata'); }
  set textContent(s) { this.text = String(s); this.children = []; }
  get textContent() { return this.text + this.children.map(n => typeof n === 'string' ? n : n.textContent).join(''); }
  setAttribute(k,v) { this.attrs[k] = v; }
  getAttribute(k) { return this.attrs[k]; }
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren() { this.textContent = ''; }
  addEventListener(k,f) { this[k] = f; }
  *all() {
    yield this;
    for (const n of this.children) if (n instanceof Element) yield* n.all();
  }
}
let sync;
class MutationObserver {
  constructor(fn) { sync = fn; }
  observe() {}
}
const host = new Element('div'), deck = new Element('section'), page = new Element('div');
const window = {}, tabs = new Element('div'), relay = new Element('button'), menu = new Element('button');
const settings = ['radar','pair','pair','mix','play'].map(pm => {
  const group = new Element('div');
  group.dataset.pm = pm;
  group.classList = {toggle: (name,on) => {assert.equal(name,'pm-away'); group.away = on;}};
  return group;
});
page.querySelectorAll = selector => {
  assert.equal(selector,'[data-pm]');
  return settings;
};
host.closest = sel => sel === '.pg' ? page : deck;
deck.classList = {contains: k => k === 'finding' && deck.finding};
page.classList = {contains: k => k === 'on' && page.on};
const document = {
  documentElement: {lang: 'en'}, hidden: false,
  getElementById: id => ({performancePanel:host,performanceTabs:tabs,relaySettings:relay,performanceLink:menu})[id],
  createElement: tag => new Element(tag),
  addEventListener(k,f) { this[k] = f; }
};
const LANGS = ['en','zh-Hans','zh-Hant','es'], t = k => k, mmss = ms => ms + 'ms';
let lastUI = null, lang = 'en', approved = false;
const gets = [], pending = [], writes = [], prompts = [], timers = new Map();
const api = path => {
  gets.push(path);
  return new Promise(done => pending.push(done));
};
const post = async (path, body) => writes.push([path, JSON.parse(JSON.stringify(body))]);
const confirm = async message => (prompts.push(message), approved);
const setTimeout = (fn,ms) => (timers.set(fn,ms), fn);
const clearTimeout = fn => timers.delete(fn);
`

const performancePanelChecks = `
const find = fn => [...tabs.all(),...host.all()].find(fn);
const visiblePrefs = () => settings.filter(n=>!n.away).map(n=>n.dataset.pm);
const count = cls => [...host.all()].filter(n=>n.className===cls).length;
const group = key => find(n => n.dataset.choice === key);
const pick = (groupKey,i) => group(groupKey).children[i].onclick();
const press = name => find(n => n.tag === 'button' && n.textContent === name).onclick();
const submit = () => find(n => n.tag === 'form').onsubmit({preventDefault(){}});
const tick = () => new Promise(resolve => setImmediate(resolve));
const reply = async (path,body) => {
  assert.equal(pending.length,1,'one in-flight read');
  assert.equal(gets[gets.length - 1], 'performance/' + path);
  pending.shift()(body);
  await tick();
};
const field = (name,value) => {
  const n = find(n => n.name === name);
  n.value = value;
  n.oninput();
};
const markers = [...'●■○'];

(async () => {
  assert.equal(host.children.length,0);
  lastUI = {board:'SC5000'};
  sync();
  assert.equal(host.children.length,0);
  lastUI = {board:'PRIME4PLUS'};
  sync();
  assert.equal(gets.length,0,'inactive page');
  page.on = true;
  sync();
  assert.deepEqual(visiblePrefs(),['radar'],'no intermediate open step');
  assert.equal(gets.length,0,'radar off: no automatic requests');
  assert.ok(host.textContent.includes('radar is off'));
  relay.click();
  assert.deepEqual(visiblePrefs(),['pair','pair']);
  assert.ok(find(n=>n.tag==='section').hidden,'pair preferences need no separate tool');
  assert.equal(gets.length,0);
  menu.click();
  assert.deepEqual(visiblePrefs(),['radar']);
  press('pNextTrack');
  assert.deepEqual(visiblePrefs(),[]);
  pick('deck',2);
  pick('mode',0);
  assert.equal(gets.length,1);
  await reply('next?deck=0&mode=stay',{indexing:true,items:[{title:'obsolete'}]});
  assert.ok(!host.textContent.includes('obsolete'));
  assert.equal(timers.size,0);
  await reply('next?deck=2&mode=up',{needs:'bpm'});
  assert.ok(host.textContent.includes('30–300'));
  field('bpm','29');
  submit();
  assert.equal(gets.length,2);
  field('bpm','126,5');
  field('key','F#m');
  submit();
  const path = 'next?deck=2&mode=up&bpm=126.5&key=F%23m';
  for (let i=0;i<6;i++) {
    await reply(path,{indexing:true,partial:true,deck:2,bpm:126.5,scanned:12,
      items:Array.from({length:6},(_,n)=>({title:'<Track '+n+'>',bpm:128,delta:1.5,reasons:['fileReady','tempoUp']}))});
    assert.ok(host.textContent.includes('<Track 4>') && !host.textContent.includes('<Track 5>'));
    if (i === 5) break;
    assert.equal(timers.size,1);
    const [fn,ms] = timers.entries().next().value;
    assert.equal(ms,2000);
    timers.delete(fn);
    fn();
  }
  assert.equal(timers.size,0,'stop after five retries');
  assert.ok(host.textContent.includes('Refresh to continue'));

  lastUI.vocalRadar = true;
  window.refreshPerformancePanel();
  press('tVocalRadar');
  await reply('radar?a=1&b=2&bars=16',{ready:false,reason:'pending'});
  assert.equal(timers.size,1);
  document.hidden = true;
  document.visibilitychange();
  assert.equal(timers.size,0);
  document.hidden = false;
  document.visibilitychange();
  await reply('radar?a=1&b=2&bars=16',{ready:false,reason:'missing'});
  assert.equal(timers.size,0);
  pick('a',1);
  const voice = Array(16).fill(62);
  await reply('radar?a=2&b=1&bars=16',{ready:true,a:2,b:1,voiceA:voice,voiceB:voice,
    clash:[29,30,...Array(14).fill(0)],delayBars:4});
  assert.ok(host.textContent.includes('bars 2'));
  assert.ok(host.textContent.includes('4 bars later'));
  assert.equal(count('pm-hot'),1);

  // A stopped or unanalysed deck must not erase its partner's usable prefix.
  const partial = 'radar?a=2&b=1&bars=8';
  pick('bars',0);
  await reply(partial,{ready:false,voiceB:[0,74],reasonA:'native',reasonB:'short',delayBars:4});
  assert.equal(count('pm-none'),1);
  assert.equal(count('pm-unknown'),6);
  assert.ok(host.textContent.includes('original Stems') && host.textContent.includes('Shorten'));
  assert.ok(find(n=>n.getAttribute('aria-label')==='B · D1: 0, 74 · Unknown: 6'));
  assert.ok(!host.textContent.includes('bars later')&&!host.textContent.includes('No strong overlap'));
  submit();
  await reply(partial,{ready:false,voiceA:[30,0,45],voiceB:[60],clash:[30],reasonA:'short',reasonB:'rendering',delayBars:4});
  assert.equal(count('pm-hot'),1);
  assert.equal(count('pm-unknown'),5+7+7);
  assert.ok(!host.textContent.includes('bars later')&&host.textContent.includes('Waiting for Instant Stems'));
  assert.equal(timers.size,1);
  lastUI.guideA=3;
  window.refreshPerformancePanel();
  assert.equal(timers.size,0);
  assert.equal(count('pm-hot'),0);
  const selectedRadar = 'radar?a=3&b=2&bars=16';
  await reply(selectedRadar,{ready:false,reasonA:'analysis',reasonB:'muted'});
  assert.equal(count('pm-none'),2);
  assert.ok(host.textContent.includes('computer helper')&&host.textContent.includes('Unmute'));
  submit();
  await reply(selectedRadar,{ready:false,voiceA:[65],reasonA:'short',reasonB:'stale'});
  assert.ok(host.textContent.includes('One deck available'));
  assert.equal(count('pm-unknown'),15);
  submit();
  await reply(selectedRadar,{ready:false,voiceA:[64],voiceB:[82],clash:[0],reasonA:'short',reasonB:'short'});
  assert.ok(!host.textContent.includes('No strong overlap'));
  submit();
  await reply(selectedRadar,{ready:true,voiceA:[64],voiceB:[82],clash:[0]});
  assert.equal(count('pm-grid'),0,'invalid complete pair');
  // Current native levels are snapshots, not the first forecast bar.
  const native = {a:3,b:2,bars:16,at:42000,feedAt:41800,ready:false,playingA:true,playingB:true,
                  reasonA:'native',reasonB:'native',nowA:0,nowB:100,delayBars:3};
  submit();
  await reply(selectedRadar,native);
  assert.equal(count('pm-current'),2);
  assert.equal(count('pm-none') + count('pm-hot') + count('pm-unknown'),0);
  assert.ok(host.textContent.includes('Vocals now: 0/100') && host.textContent.includes('Vocals now: 100/100'));
  assert.ok(host.textContent.includes('Snapshot at') && host.textContent.includes('No overlap forecast'));
  assert.ok(!host.textContent.includes('No vocal data') && !host.textContent.includes('bars later'));
  assert.equal(timers.size,0,'a native snapshot must not start web polling');
  submit();
  await reply(selectedRadar,{...native,nowA:undefined,reasonA:'short',voiceA:[38,77],nowB:54});
  assert.equal(count('pm-current'),1);
  assert.equal(count('pm-unknown'),14);
  assert.ok(host.textContent.includes('Vocals now: 54/100') && host.textContent.includes('One bar per cell'));
  assert.ok(!host.textContent.includes('One deck available') && !host.textContent.includes('No strong overlap'));
  for (const bad of [{nowA:null},{nowA:'55'},{nowA:1.2},{nowA:-1},{nowB:101},{playingA:false},
                     {reasonA:'muted'},{voiceA:[20]},{feedAt:100},{feedAt:42999},{at:undefined},{b:1}]) {
    submit();
    await reply(selectedRadar,{...native,...bad});
    assert.equal(count('pm-grid'),0,'invalid current level: '+JSON.stringify(bad));
  }
  lastUI.vocalRadar=false;
  window.refreshPerformancePanel();
  assert.equal(pending.length,0);
  submit();
  await reply(selectedRadar,{ready:false,voiceA:voice,reasonB:'pending'});
  assert.equal(timers.size,1);
  deck.finding=true;
  sync();
  assert.equal(timers.size,0,'search pauses retries');
  deck.finding=false;
  sync();
  assert.equal(pending.length,0,'manual snapshots never enable radar');
  assert.equal(writes.length,0);

  const point = {deck:1,title:'Intro',positionMs:2400,artist:'A',keyName:'9A',keyOffset:2};
  const journal = {session:100,persistent:true,
    plays:Array.from({length:9},(_,n)=>({...point,id:50-n,at:700-n,title:'Play #'+n})),
    mixes:[{id:90,at:500,from:point,to:{...point,deck:2,title:'Second'},fromEndMs:3400,toEndMs:3400,
      durationMs:1000,bars:0.5,recordingMs:0,events:[{ms:0,deck:1,kind:'parts',value:'9'}]}]};
  press('tMixMemory');
  assert.deepEqual(visiblePrefs(),['mix']);
  const afterSaveDelay = () => {
    assert.equal(timers.size,1);
    const [fn,ms] = timers.entries().next().value;
    assert.equal(ms,4000);
    timers.delete(fn);
    fn();
  };
  await reply('mix',{...journal,pending:true});
  assert.ok(host.textContent.includes('Waiting to save'));
  assert.ok(!host.textContent.includes('Kept across restarts'));
  afterSaveDelay();
  await reply('mix',journal);
  assert.ok(host.textContent.includes('Kept across restarts'));
  assert.equal(timers.size,0);
  assert.ok(markers.every(s=>host.textContent.includes(s)));
  assert.ok(host.textContent.includes('Recording: 0ms'));
  assert.ok(host.textContent.includes('cpVocal + cpDrums'));
  await press('stemsMgrDel');
  assert.equal(writes.length,0);
  approved = true;
  const edit = async (name, action, id) => {
    await press(name);
    const body = {action,session:100};
    if (id) body.id = id;
    assert.deepEqual(writes.pop(),['performance/mix',body]);
    await reply('mix',journal);
  };
  await edit('stemsMgrDel','deleteMix',90);
  await edit('Clear mixes','clearMix');
  press('tGigMemory');
  assert.deepEqual(visiblePrefs(),['play']);
  const delayed = {...journal,pending:true,persistent:false};
  await reply('mix',delayed);
  assert.ok(host.textContent.includes('Waiting to save'));
  assert.ok(!host.textContent.includes('Not saved across restarts'));
  afterSaveDelay();
  await reply('mix',delayed);
  assert.equal(timers.size,0,'a slow save must not start a polling loop');
  submit();
  await reply('mix',{...journal,persistent:false});
  assert.ok(host.textContent.includes('Not saved across restarts'));
  assert.ok(!host.textContent.includes('Play #8'));
  press('Next');
  assert.ok(host.textContent.includes('Play #8'));
  await edit('stemsMgrDel','deletePlay',42);
  await edit('Clear plays','clearPlay');
  await edit('New set','new');
  assert.equal(prompts.length,6);
  for (const [code,label] of [['zh-Hans','新场次'],['zh-Hant','新場次'],['es','Nueva sesión']]) {
    lang=code;
    sync();
    await reply('mix',journal);
    assert.ok(host.textContent.includes(label));
  }
  submit();
  await reply('mix',delayed);
  assert.equal(timers.size,1);
  press('pNextTrack');
  assert.equal(timers.size,0,'switching tools cancels the save check');
  page.on = false;
  sync();
  await reply(path,{indexing:true,items:[]});
  assert.equal(timers.size,0,'closed tools must stay idle');
  assert.equal(pending.length,0);
})().catch(err=>{console.error(err);process.exitCode=1});
`
