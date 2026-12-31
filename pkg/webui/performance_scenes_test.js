// Run by TestPerformanceScenesConsole. Exercise the actual console pad vocabulary
// and a tiny DOM; scene selection/import must never write settings by itself.
'use strict';
const assert = require('assert').strict;
const fs = require('fs');
const vm = require('vm');
const index = fs.readFileSync('index.html','utf8');
const pads = index.match(/^const PAD_MODES=.*$/m)[0] + '\n' +
 index.slice(index.indexOf('const PAD_LENGTHS='),index.indexOf('function cpButton('));
const script = fs.readFileSync('performance_scenes.js','utf8');
const clone = x => JSON.parse(JSON.stringify(x));
const fields = {
 padModeSlots:['CUES','LOOPS','ROLL','Default'], customPadsSplit:true,
 customPads:Array(8).fill('CUE1').concat(Array(8).fill('CUE7')),
 keyShiftPads:false, keyShiftCue:8, keyPlayHold:false, keyPlayScale:'major', keyPlayGlide:'off', keyPlayVocal:false,
 buildCurve:'early', buildSpace:true, wordPitch:-5, wordDecay:true, relayLatch:false, guideA:1, guideB:4,
 dropGuide:false, guideCueA:1, guideCueB:8, vocalRadar:false, radarBars:8
};
const deck = {board:'PRIME4PLUS',epoch:'abc',...fields,session:'private',login:'private',remoteLoad:true,
 volume:0.5,performanceMode:'standard',stemsFx:false,streamStemsAuto:true};

function browser(device = clone(deck), db = new Map()) {
 const nodes = new Map(), posts = [];
 let exported, requests = 0;
 class Element {
  constructor() { this.children = []; this.style = {}; this.value = ''; }
  set id(id) { nodes.set(id,this); }
  setAttribute(k,v) { this[k] = v; }
  append(...items) { this.children.push(...items); }
  replaceChildren(...items) { this.children = items; }
  click() {}
  remove() {}
 }
 const root = new Element();
 root.id = 'performanceScenes';
 const env = {
  lastUI:clone(device), lastHF:null, lang:'en', LANGS:['en','zh-Hans','zh-Hant','es'], t:k=>k,
  window:{}, document:{getElementById:id=>nodes.get(id),createElement:()=>new Element(),body:new Element()},
  localStorage:{getItem:k=>db.get(k) ?? null,setItem:(k,v)=>db.set(k,v)},
  Blob:class { constructor(parts) { this.text = parts.join(''); } },
  URL:{createObjectURL(blob) { exported = blob.text; return 'blob:scene'; },revokeObjectURL() {}},
  URLSearchParams, setTimeout:fn=>fn(), confirm:async()=>false,
  showUI(v) { env.lastUI = v; env.window.refreshPerformanceScenes(); },
  async api(path,opts) {
   ++requests;
   if (path === 'ui') return clone(device);
   assert.equal(opts.method,'POST');
   assert(!('body' in opts));
   assert(path.startsWith('ui?'));
   const q = new URLSearchParams(path.slice(3));
   assert.deepEqual(q.getAll('applyScene'),['1']);
   posts.push(q);
   if (env.conflict) throw Error('performance scene requires confirmed idle');
   for (const [key,v] of q) {
    if (key === 'applyScene') continue;
    assert(Object.prototype.hasOwnProperty.call(fields,key),key);
    assert.equal(q.getAll(key).length,1);
    device[key] = Array.isArray(fields[key]) ? v.split(',') :
     typeof fields[key] === 'boolean' ? v === '1' : typeof fields[key] === 'number' ? +v : v;
   }
   return clone(device);
  }
 };
 vm.runInNewContext(pads + '\n' + script,env);
 const get = key => nodes.get('scene-' + key);
 const click = key => get(key).onclick();
 const select = n => { get('picker').value = String(n); get('picker').onchange(); };
 const read = async () => { exported = null; await click('export'); return JSON.parse(exported); };
 const upload = async (text,size = text.length) => {
  get('file').files = [{size,text:async()=>text}];
  await get('file').onchange();
 };
 return {root,get,click,select,read,upload,env,posts,requests:()=>requests};
}

async function main() {
 for (const unsupported of [null,{board:'PRIME4PLUS'},{...deck,board:'PRIME4'}]) {
  const b = browser(unsupported);
  assert(b.root.hidden && !b.get('apply'));
  assert.equal(b.requests(),0);
 }
 const device = clone(deck), db = new Map();
 const {get,env,click,select,read,upload,posts,requests} = browser(device,db);
 const choices = ['Club','Festival','Wedding','Scratch','Practice'];
 for (const [n,title] of choices.entries()) {
  select(n);
  const scene = await read();
  assert.equal(scene.name,title);
  assert.equal(scene.settings.customPads.length,16);
  assert(scene.settings.padModeSlots.includes('CUSTOM'));
  assert.deepEqual(Object.keys(scene.settings).sort(),Object.keys(fields).sort());
 }
 assert.equal(requests(),0);
 assert.equal(db.size,0);
 for (const lang of env.LANGS) {
  env.lang = lang;
  env.window.refreshPerformanceScenes();
  assert(get('preview').textContent);
 }
 env.lang = 'en';
 env.window.refreshPerformanceScenes();
 get('name').value = 'Main set';
 await click('save');
 assert.equal(db.size,1);
 const saved = [...db.values()][0];
 assert(!saved.includes('private'));
 const record = await read();
 assert.deepEqual(record.settings,fields);
 assert.deepEqual(JSON.parse(saved),[record]);
 const reopened = browser(device,db);
 reopened.select(5);
 assert.deepEqual(await reopened.read(),record);
 await click('preview');
 assert(get('apply').disabled); // no changes
 await click('apply');
 assert.equal(posts.length,0);

 // Names are text; neither prototype keys nor settings outside the whitelist
 // make it to localStorage. A malformed file never displaces the last scene.
 for (const bad of [
  '!', JSON.stringify({...record,name:'\u202eError'}), JSON.stringify({...record,extra:true}),
  JSON.stringify({...record,format:'v2'}), JSON.stringify({...record,settings:{...fields,restart:true}}),
  JSON.stringify({...record,settings:{...fields,guideB:1}}),
  JSON.stringify({...record,settings:{...fields,keyPlayHold:1}}),
  JSON.stringify({...record,settings:{...fields,wordPitch:11}}),
  JSON.stringify({...record,settings:{...fields,customPads:['CUE1']}}),
  JSON.stringify({...record,settings:{...fields,customPads:Array(16).fill('OTHER')}}),
  JSON.stringify(record).replace('"guideB":4','"__proto__":4')
 ]) {
  await upload(bad);
  assert.match(get('status').textContent,/not a valid/i);
  assert.equal([...db.values()][0],saved);
 }
 const imported = JSON.stringify({...record,name:'From USB'});
 await upload(imported,16385);
 assert.equal([...db.values()][0],saved);
 await upload(imported);
 assert.equal((await read()).name,'From USB');
 assert.equal(JSON.parse([...db.values()][0]).length,2);
 await click('remove'); // cancelled
 assert.equal(JSON.parse([...db.values()][0]).length,2);
 env.confirm = async()=>true;
 await click('remove');
 assert.equal([...db.values()][0],saved);
 assert.equal(posts.length,0);

 select(0);
 await click('apply'); // no preview
 assert.equal(posts.length,0);
 await click('preview');
 assert(!get('apply').disabled);
 assert(get('changes').children.some(e=>e.textContent === 'cpNoFx'));
 env.confirm = async()=>false;
 await click('apply');
 assert.equal(posts.length,0);
 env.confirm = async()=>{ device.keyPlayVocal = true; return true; };
 await click('apply'); // another client edited the deck
 assert.equal(posts.length,0);
 assert(get('apply').disabled);
 assert.match(get('status').textContent,/changed/);
 env.confirm = async()=>true;
 env.conflict = true;
 await click('preview');
 await click('apply');
 assert.match(get('status').textContent,/idle/i);
 assert.equal(posts.length,1);
 assert(get('apply').disabled);
 env.conflict = false;
 await click('preview');
 const before = clone(device), club = (await read()).settings;
 await Promise.all([click('apply'),click('apply')]); // double tap
 assert.equal(posts.length,2);
 assert.equal(posts[1].get('guideA'),'1');
 assert.equal(posts[1].get('guideB'),'2');
 assert.equal(posts[1].get('keyPlayGlide'),'short'); // Club differs from Off
 for (const [key,value] of Object.entries(club)) {
  // Guide decks travel together; other settings must be a minimal patch.
  if (key !== 'guideA' && key !== 'guideB')
   assert.equal(posts[1].has(key),JSON.stringify(before[key]) !== JSON.stringify(value),key);
  assert.deepEqual(device[key],value,key);
 }
 assert.equal(posts[1].get('keyPlayVocal'),'0');
 assert.equal(posts[1].get('customPads').split(',').length,16);
 assert.equal(device.volume,deck.volume);
 assert.equal(device.stemsFx,false);
 assert.equal(device.performanceMode,'standard');
 assert.match(get('status').textContent,/applied/);
 assert.equal([...db.values()][0],saved);
}
main().catch(e=>{ console.error(e); process.exitCode = 1; });
