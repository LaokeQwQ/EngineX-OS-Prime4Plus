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
host.closest = sel => sel === '.pg' ? page : deck;
deck.classList = {contains: k => k === 'finding' && deck.finding};
page.classList = {contains: k => k === 'on' && page.on};
const document = {
  documentElement: {lang: 'en'}, hidden: false,
  getElementById: id => id === 'performancePanel' && host,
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
const find = fn => [...host.all()].find(fn);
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
  const fold = find(n => n.tag === 'details');
  assert.ok(fold);
  fold.open = true;
  fold.toggle();
  assert.equal(gets.length,0,'inactive page');
  page.on = true;
  sync();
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

  pick('tool',1);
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
  assert.equal([...host.all()].filter(n=>n.className==='pm-hot').length,1);

  const point = {deck:1,title:'Intro',positionMs:2400,artist:'A',keyName:'9A',keyOffset:2};
  const journal = {session:100,persistent:true,
    plays:Array.from({length:9},(_,n)=>({...point,id:50-n,at:700-n,title:'Play #'+n})),
    mixes:[{id:90,at:500,from:point,to:{...point,deck:2,title:'Second'},fromEndMs:3400,toEndMs:3400,
      durationMs:1000,bars:0.5,recordingMs:0,events:[{ms:0,deck:1,kind:'parts',value:'9'}]}]};
  pick('tool',2);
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
  pick('tool',3);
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
  pick('tool',0);
  assert.equal(timers.size,0,'switching tools cancels the save check');
  fold.open = false;
  fold.toggle();
  await reply(path,{indexing:true,items:[]});
  assert.equal(timers.size,0,'closed tools must stay idle');
  assert.equal(pending.length,0);
})().catch(err=>{console.error(err);process.exitCode=1});
`
