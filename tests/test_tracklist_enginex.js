// #199 r2: the console's Set tracklist picker lists EngineX sets (Live Stream / Auto
// Tracklist on Record) and downloads them from /api/tracklist/export in TXT, CUE,
// Mixcloud and JSON, while Engine history sets keep /api/tracklists/export (TXT, CSV).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const page = fs.readFileSync('pkg/webui/index.html', 'utf8');
for (const id of ['tracklistCue', 'tracklistMixcloud', 'tracklistJson']) {
  assert.ok(page.includes('id="' + id + '"'), id + ' button exists');
}
const elements = {
  tracklistSet: {
    options: [], selected: '',
    get value() { return this.options.some(o => o.value === this.selected) ? this.selected : this.options[0]?.value || ''; },
    set value(v) { this.selected = v; },
    replaceChildren() { this.options = []; this.selected = ''; },
    append(o) { this.options.push(o); },
  },
  tracklistTxt: {}, tracklistCsv: {}, tracklistCue: {}, tracklistMixcloud: {}, tracklistJson: {}, tracklistState: {},
};
const calls = [];
const context = vm.createContext({
  $: id => elements[id], URLSearchParams, location: {},
  document: { createElement: () => ({ dataset: {}, set innerHTML(v) { throw Error('Unsafe label rendering: ' + v); } }) },
  t: (key, arg) => key + (arg ? ': ' + arg : ''),
});
const start = page.indexOf('let lastTracklists=');
const end = page.indexOf('function renderSessions()', start);
vm.runInContext(page.slice(start, end), context);

const history = { drive: 'USB1', id: 7, title: 'Engine history', startTime: '2026-12-20T21:00:00Z' };
const live = { id: 'set-20261221-220000-0000', title: 'Friday <b>Club</b>', startedAt: '2026-12-21T22:00:00Z', active: false };
context.api = async path => {
  calls.push(path);
  if (path === 'tracklists') return { sets: [history], unavailable: [] };
  if (path === 'tracklist') return { sessions: [live] };
  throw Error('unexpected ' + path);
};
const href = () => new URL(context.location.href, 'http://console.invalid');
(async () => {
  await vm.runInContext('showTracklists()', context);
  assert.deepEqual(calls.sort(), ['tracklist', 'tracklists']);
  const opts = elements.tracklistSet.options;
  assert.equal(opts.length, 2);
  assert.equal(opts[0].textContent, 'EngineX · ' + live.title + ' · ' + live.startedAt, 'EngineX set listed as text');
  assert.equal(elements.tracklistSet.value, opts[0].value);
  assert.equal(elements.tracklistCue.disabled, false);
  assert.equal(elements.tracklistMixcloud.disabled, false);
  assert.equal(elements.tracklistJson.disabled, false);
  assert.equal(elements.tracklistCsv.disabled, true, 'CSV is only for Engine history');
  for (const format of ['txt', 'cue', 'mixcloud', 'json']) {
    vm.runInContext('downloadTracklist(' + JSON.stringify(format) + ')', context);
    assert.equal(href().pathname, '/api/tracklist/export');
    assert.equal(href().searchParams.get('id'), live.id);
    assert.equal(href().searchParams.get('format'), format);
  }

  // Picking the Engine history set keeps the #268 export.
  elements.tracklistSet.value = opts[1].value;
  vm.runInContext('tracklistButtons()', context);
  assert.equal(elements.tracklistCsv.disabled, false);
  assert.equal(elements.tracklistCue.disabled, true);
  vm.runInContext('downloadTracklist("csv")', context);
  assert.equal(href().pathname, '/api/tracklists/export');
  assert.equal(href().searchParams.get('drive'), 'USB1');
  assert.equal(href().searchParams.get('id'), '7');

  // Only EngineX sets (no drive history) still enable the download.
  context.api = async path => path === 'tracklists' ? { sets: [], unavailable: [] } : { sessions: [live] };
  await vm.runInContext('showTracklists()', context);
  assert.equal(elements.tracklistTxt.disabled, false);
  assert.equal(elements.tracklistSet.disabled, false);

  // The live-set list failing must not break the Engine history list.
  context.api = async path => { if (path === 'tracklist') throw Error('down'); return { sets: [history], unavailable: [] }; };
  await vm.runInContext('showTracklists()', context);
  assert.equal(elements.tracklistSet.options.length, 1);
  assert.equal(elements.tracklistCsv.disabled, false);
  console.log('tracklist EngineX sets: PASS');
})().catch(error => { console.error(error); process.exitCode = 1; });
