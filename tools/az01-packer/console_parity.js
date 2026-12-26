// Test only (test_console_parity.py), never shipped. Runs inside a copy of the Web Console before the page's own script: the canned answers
// of a deck, a log of every request, and the hand that presses the controls. ?job=n says which job; the answer goes to the parent page.
(() => {
  const job = %JOBS%[+new URLSearchParams(location.search).get('job')], has = x => (job.state || []).includes(x), log = [], asks = [];
  const T0 = [['Glass Harbour', 'Norrvik', 224], ['Platform Nine Lights', 'Norrvik', 221], ['Slow Tide', 'Mira Solvane', 235], ['Low Ceiling', 'Dr. Halogen', 228], ['Broken Compass', 'Pia Rook', 228],
    ['<img src=x onerror=parent.postMessage("markup","*")>', 'A "quoted" & <b>name</b>', 305]];
  const track = i => ({id: 't' + i, title: T0[i][0], artist: T0[i][1], durationMs: T0[i][2] * 1000});
  const work = (i, state, progress, x) => Object.assign({id: 'j' + i, sessionId: 'spo', track: track(i), playlist: T0[5][0], state, progress}, x);
  const jobs = [work(0, 'downloading', .39), work(2, 'analyzing', .65), work(4, 'queued', 0), work(3, 'error', 0, {error: 'source is not logged in'}), work(5, 'done', 1, {quality: 'FLAC'})];
  let sessions = [{id: 'net', provider: 'netease', ready: !has('signedout')}, {id: 'spo', provider: 'spotify', ready: true}, {id: 'sou', provider: 'soundcloud', ready: true},
    {id: 'dee', provider: 'deezer', ready: true}, {id: 'bea', provider: 'beatport', ready: false}];
  if (has('empty')) sessions = [];
  const ui = {version: '5.4.0.5', board: 'PRIME4PLUS', language: 'en', quality: 'flac', performanceMode: has('ultra') ? 'ultra' : has('club') ? 'club' : 'standard', safeMode: has('safe'), settingsUnsaved: has('full'),
    outputEq: true, outputEqLow: 5, outputEqMid: 0, outputEqHigh: -4, micFx: 'echo', micFxAmount: 35, micFxBeats: '0.5', masterLimiter: true, trackGain: 'off', trackGainLive: !has('gainoff'), loudnessOnDrive: true,
    analyzer: 'beatgridx', stemsTarget: 'lan', stemsQuality: 'standard', dvsDeck1: 'serato', dvsStart1: 17, dvsStart2: 10, dvsStart3: 10, dvsStart4: 10, colorFxAvailable: !has('stopped'), colorFxSlot: 'all', pioneerFx: 'dub_echo', upfaderEcho: true, driveProtect: true,
    sdHighSpeed: true, sdHighSpeedPending: true, bootFilm: true, readOnlyMedia: 'ask', phonoA: 'line', phonoB: 'line', beatFxNames: has('stopped') ? [] : ['Echo', 'Delay', 'Roll', 'Reverb'], beatFxHidden: ['Delay'],
    keyboardLayouts: ['en_US', 'ru_RU'], cloudAvailable: ['onedrive', 'googledrive'], featuresOff: [],
    capabilities: {outputEq: true, outputEqBooth: true, micFx: true, mixer: true, trackGain: true, remoteStems: true, dvs: true, dvsDecks: 4, jogWheel: true, stemsEq: true, apfsShadow: true}};
  const groups = {streaming: ['deemixd', 'rb-bridge', 'gateway'], engine: ['stems', 'stems-encode'], drives: ['mount-hook'], audio: ['dvs'], data: ['sqlite-tuning'], ui: ['ui-packs']};
  const stem = (i, x) => Object.assign({libraryUuid: 'u', trackId: i + 1, token: 'k' + i, title: T0[i][0], artist: T0[i][1], trackPath: 'Music/' + i + '.flac', filename: i + ' u.stems', drive: i % 2 ? 'CLUB-SD' : 'DJ-STICK',
    engine: ['htdemucs', 'stock'][i % 2], engineLabel: 'x', host: 'STUDIO-PC', target: 'lan', sizeBytes: 41e6, mtimeUnix: 1.7655e9, renderable: true}, x);
  const answers = {
    ui: () => ui, jobs: () => ({jobs: has('empty') ? [] : jobs, resourceGuard: {cpus: [3], nice: 10}}), sessions: () => sessions,
    drives: () => [{name: 'DJ-STICK', kind: 'usb', free: 42 * 2 ** 30, total: 119 * 2 ** 30}, {name: 'CLUB-SD', kind: 'sd', free: 9 * 2 ** 30, total: 59 * 2 ** 30}, {name: 'az01-internal', kind: 'internal', free: 11 * 2 ** 30, total: 14 * 2 ** 30}],
    relay: () => ({relayUrl: 'https://relay.example.com', deemixPasswordSet: true, lanStems: {online: true, hostname: 'STUDIO-PC', backend: 'htdemucs'}}),
    tunnel: () => has('remote') ? {enabled: true, status: 'running', publicUrl: 'https://amber-river-lens.example.com'} : {enabled: false, status: 'stopped'},
    signin: () => ({pin: has('pin'), rests: has('pinrests'), browsers: 3}),
    spotify: () => ({set: true, clientId: '65b7…87bd', redirectUri: 'http://127.0.0.1:4381/login'}), 'cloud/config': () => ({}),
    applemusic: () => has('apple') ? {configured: true, online: true, signedIn: false, loginState: '2fa', helperUrl: 'http://studio-pc.lan:8091', tokenSet: true, loginPageUrl: 'http://studio-pc.lan:8091/'} : {configured: true, online: true, signedIn: false, loginState: 'signed-out', helperUrl: 'http://studio-pc.lan:8091'},
    bluetooth: () => ({layers: ['Master', 'Booth', 'Zone'], assignLayer: 'Master'}), bpm: () => ({soundcloudSet: true}), nas: () => ({protocol: 'webdav', url: 'https://nas.lan:5006/music/dj', username: 'dj', hasPassword: true, enabled: true}),
    broadcast: () => ({serverUrl: 'http://stream.example.com:8000', mountpoint: '/live', username: 'source', protocol: 'shoutcast', bitrate: 192, passwordSet: true, enabled: has('onair') || has('connecting') || has('refused') || has('recording'),
      streaming: has('onair'), lastError: has('refused') ? 'dial tcp 192.0.2.1:8000: i/o timeout' : '', audioSupported: !has('player'), bytesSent: 49369088}),
    tailscale: () => ({supported: true, installed: !has('tsnew'), running: true, state: 'Running', enabled: !has('tsoff'), deviceName: 'prime-4-plus', ips: ['100.84.12.7'], authUrl: has('tslogin') ? 'https://login.example.com/a/x' : '', hostname: 'prime-4-plus', forward: {webui: true}}),
    ssh: () => ({enabled: true, running: true, port: 22, hasAuthorizedKey: true, hasPassword: true, canClearPassword: true}),
    'hook-features': () => ({engineKnown: !has('stopped'), restartNeeded: false, features: Object.keys(groups).flatMap(g => groups[g].map(n => ({name: n, group: g, off: n === 'dvs' && has('dvsoff'), needs: n === 'stems-encode' ? ['stems'] : [], depth: n === 'stems-encode' ? 1 : 0, reboot: n === 'deemixd'})))}),
    'unlock-gen2': () => ({generation: 2, unlocked: false}),
    mods: () => ({safeModeQuarantined: has('quarantine'), mods: [{id: 'tailscale-remote', name: 'Tailscale / Headscale Remote Access', version: '1.104.5', author: 'EngineX Official', category: 'network', official: true, installed: true, enabled: true, qmlCount: 0},
      {id: 'dmx-studio', name: 'DMX Studio', version: '2.1.0', author: 'EngineX Official', category: 'lighting', official: true, installed: false}, {id: 'settings-polish', name: T0[5][0], version: '1.1.0', author: T0[5][1], installed: true, enabled: false, drive: 'internal', qmlCount: 3}],
      community: [{id: 'steady', name: {e: 'Steady LEDs'}, version: '0.1.0', author: 'Sebluu', models: 'PRIME 4 (JC11)', compatibility: 'Engine OS 5.4.0', size: 9}]}),
    'rkb-switch': () => ({modEnabled: true, installed: true, active: has('rkbon'), name: 'RKB System', bootMode: 'enginex'}),
    history: () => ({plays: [0, 5].map(i => ({title: T0[i][0], artist: T0[i][1], startedMs: 1.7655e12}))}), prepare: () => ({items: [{id: 'p1', title: T0[0][0], artist: T0[0][1], path: 'x'}, {id: 'p2', title: T0[5][0], artist: T0[5][1], path: 'y'}]}),
    'audio-xruns': () => ({xruns: 0, ebadfdRecoveries: 0, rateHz: 44100, hookActive: true}), 'trackgain/backfill': () => has('gainrun') ? {state: 'running', total: 742, done: 314, failed: 2, progress: .43, current: 'x.flac'} : {state: 'idle'},
    'stems/live/status': () => ({enabled: true, externalComputeOnline: true, backend: 'htdemucs', endpoint: 'STUDIO-PC', decks: {}}), traktor: () => ({enabled: true, slots: 'after-grid'}),
    'dvs/status': () => ({captureBound: true, rate: 44100, decks: [{deck: 1, active: true, pair: 3, pairPeak: 5219, locked: true, profile: 'serato_2a', pitch: 1}]}),
    tracklists: () => ({sets: [{drive: 'DJ-STICK', id: 41, title: 'History 41', startTime: '2026-12-05 23:10'}], unavailable: []}), tracklist: () => ({sessions: [{id: 's1', title: 'Harbour Nights', startedAt: '2026-12-19 22:04'}]}),
    'stems/files': () => ({drives: ['DJ-STICK', 'CLUB-SD'], engines: ['htdemucs', 'stock'], files: has('empty') ? [] : [...T0.map((_, i) => stem(i)), stem(1, {trackId: 90, token: 'ro', renderable: false, blockedReason: 'read_only'}), stem(2, {trackId: 0, originTrackId: 7, title: '', artist: '', trackPath: '', filename: '7 a1b2c3.stems', leftover: true, renderable: false, token: 'left'})]}),
    'stems/requests': () => ({epoch: 'e', now: 1000, deckPolledAt: 999, requests: has('requests') ? [{id: 1, title: T0[5][0], trackId: 3, action: 'delete', status: 'skipped', reason: 'loaded', at: 500, libraryUuid: 'u'}] : []}),
  };
  const ok = v => ({ok: true, status: 200, type: 'basic', headers: {get: () => 'application/json'}, json: async () => v, text: async () => JSON.stringify(v), blob: async () => new Blob(['123456789'])});
  const answer = (method, path, query, body) => {
    let x;
    if (path === '/boot-status') return {fallback: has('fallback'), driveAvailable: true, retryAvailable: true, retry: true, canRetry: true};
    const p = path.replace(/^\/?api\//, ''), b = typeof body === 'string' && /^[[{]/.test(body) ? JSON.parse(body) : {};
    if (other[p] && (method === 'GET' || !answers[p])) return other[p]();
    if (method === 'POST' && p === 'ui') {
      for (const [k, v] of new URLSearchParams(query)) if (k !== 'restart') ui[k] = v === '1' && !/Eq(Low|Mid|High)/.test(k) ? true : v === '0' && !/Eq|trackGain/.test(k) ? false : v;
      return ui;
    }
    if (method === 'POST' && p === 'sessions') {
      let s = sessions.find(s => s.provider === b.provider && !!s.guest === !!b.guest);
      if (!s) sessions = [...sessions, s = {id: 'n' + sessions.length, provider: b.provider, guest: b.guest, ready: b.provider === 'deezer'}];
      return s;
    }
    if (x = /^sessions\/(\w+)\/login$/.exec(p)) return {url: 'https://login.example.com/', userCode: ''};
    if (/^sessions\/\w+\/poll$/.test(p)) return {code: 801};
    if (method === 'DELETE' && (x = /^sessions\/(\w+)$/.exec(p))) return sessions = sessions.filter(s => s.id !== x[1]), {};
    if (/\/playlists$/.test(p)) return [['Peak Time', 48], [T0[5][0], 36]].map((v, i) => ({id: 'p' + i, title: v[0], count: v[1]}));
    if (/\/tracks$/.test(p)) return T0.map((_, i) => track(i));
    if (/waveform$/.test(p)) return {overview: Array.from({length: 64}, () => ({LowValue: 90, MidValue: 60, HighValue: 30}))};
    if (p === 'relocate') return {dryRun: b.dryRun, drives: [{name: 'DJ-STICK', missing: 3, unresolved: 1, moves: [{oldPath: 'Old/' + T0[5][0], newPath: 'Music/a.flac', tier: 1}]}]};
    if (p === 'traktor/import' || p === 'traktor') return Object.assign(answers.traktor(), {files: [], tracks: 0});
    if (method === 'POST' && p === 'broadcast') return Object.assign(answers.broadcast(), b);
    return answers[p] ? answers[p]() : {};
  };
  // [what, ms]: answers that arrive late. [what, status, error]: requests the deck refuses. Both are matched against "METHOD address".
  const late = job.late || [], refused = [], other = {};
  let away = has('gone');
  const text = b => b === undefined || b === null ? '' : typeof b === 'string' ? b : b instanceof File ? 'file ' + b.name + ' ' + b.size : b instanceof FormData ? 'form ' + JSON.stringify([...b.entries()].map(([k, v]) => [k, v.name || v])) : String(b);
  window.fetch = async (u, o = {}) => {
    const url = new URL(String(u), 'http://deck.test/'), method = (o.method || 'GET').toUpperCase();
    log.push([method, url.pathname + url.search, text(o.body)]);
    if (away) throw new TypeError('Failed to fetch');
    if (has('slow') && /\/(login|playlists|tracks)(\?|$)/.test(url.pathname)) await new Promise(r => setTimeout(r, 2000));
    const asked = method + ' ' + url.pathname + url.search, hit = list => list.find(([what]) => new RegExp(what).test(asked)), no = hit(refused);
    const said = no ? Object.assign(ok({error: no[2]}), {ok: false, status: no[1]}) : ok(answer(method, url.pathname, url.search, o.body)), slow = hit(late);
    if (slow) await new Promise(r => setTimeout(r, slow[1])); // the deck has answered; the answer is still on its way
    return said;
  };
  window.XMLHttpRequest = class {
    constructor() { this.upload = {}; this.status = 200; this.responseText = '{}'; }
    open(m, u) { this.m = m; this.u = u; } setRequestHeader() {} abort() {} getResponseHeader() { return null; }
    send(b) { log.push([this.m, new URL(this.u, 'http://deck.test/').pathname + new URL(this.u, 'http://deck.test/').search, text(b)]); setTimeout(() => { this.onload && this.onload(); this.onloadend && this.onloadend(); }, 5); }
  };
  // Downloads the page starts by going to an address: the test copy says __went= instead of location.href=.
  Object.defineProperty(window, '__went', {set(v) { log.push(['GO', String(v), '']); }});
  // A clock of our own: waits cost nothing and always end in the same order. The page's own polling runs only in the jobs that watch it.
  const realTimeout = window.setTimeout.bind(window), bell = new MessageChannel(), waiting = [], born = Date.now();
  let now = 0, serial = 0;
  const put = (f, ms, args, every) => { waiting.push({id: ++serial, at: now + Math.max(0, +ms || 0), f, args, every}); return serial; };
  window.setTimeout = (f, ms, ...args) => put(f, ms, args, 0);
  window.setInterval = (f, ms, ...args) => job.what === 'clock' ? put(f, ms, args, Math.max(1, +ms || 0)) : 0;
  window.clearTimeout = window.clearInterval = id => { const i = waiting.findIndex(w => w.id === id); if (i >= 0) waiting.splice(i, 1); };
  Date.now = () => born + now;
  const events = async () => { for (let i = 0; i < 4; i++) await new Promise(r => { bell.port1.onmessage = r; bell.port2.postMessage(0); }); };
  const sleep = async ms => {
    for (const end = now + ms; ;) {
      await events();
      const next = waiting.filter(w => w.at <= end).sort((a, b) => a.at - b.at || a.id - b.id)[0];
      if (!next) { now = end; return; }
      now = Math.max(now, next.at);
      if (next.every) next.at += next.every; else waiting.splice(waiting.indexOf(next), 1);
      next.f(...next.args);
    }
  };
  window.confirm = m => { asks.push(m); return job.answer !== 'no'; };
  try { localStorage.setItem('enginex-console-lang', job.lang || 'en'); } catch (e) { /* no storage, the page copes */ }

  const all = s => [...document.querySelectorAll(s)], shown = e => !!e && e.getClientRects().length > 0 && getComputedStyle(e).visibility !== 'hidden';
  const word = e => (e.getAttribute('aria-label') || e.textContent).trim();
  // The i-th control in a list whose name is the page's own word for it: "Open", or "Open: Peak Time".
  const named = (box, key, i) => all(box + ' button,' + box + ' a').filter(e => { const n = word(e), k = t(key); return n === k || n.startsWith(k + ':') || n.startsWith(k + ' '); })[i];
  const reply = async () => {
    const no = job.answer === 'no', a = document.getElementById('askDlg'), p = document.getElementById('perfDlg');
    if (a && a.open) { asks.push(document.getElementById('askT').textContent + ' ' + document.getElementById('askP').textContent); document.getElementById(no ? 'askNo' : 'askYes').click(); }
    if (p && p.open) { asks.push(document.getElementById('perfDlgTitle').textContent); document.getElementById(no ? 'perfDlgNo' : 'perfDlgYes').click(); }
  };
  const settle = async n => { for (let i = 0; i < n; i += 140) { await sleep(140); await reply(); } };
  const kinds = {
    click: s => all(s)[0].click(), nth: (s, i) => all(s)[i].click(), named: (box, key, i) => named(box, key, i || 0).click(),
    choose: async (s, v) => { const e = all(s)[0]; e.value = v; e.dispatchEvent(new Event('change', {bubbles: true})); },
    pick: (s, i) => { const e = all(s)[0]; e.selectedIndex = i; e.dispatchEvent(new Event('change', {bubbles: true})); },
    slide: (s, v) => { const e = all(s)[0]; e.value = v; e.dispatchEvent(new Event('input', {bubbles: true})); e.dispatchEvent(new Event('change', {bubbles: true})); },
    // Something else happens at the deck: another phone changes an answer, or the deck starts to refuse.
    deck: (p, v) => { other[p] = Array.isArray(v) || !answers[p] ? () => v : () => Object.assign({}, answers[p](), v); }, refuse: (...what) => { refused.push(what); }, away: v => { away = v; }, shut: s => new Promise(r => { const d = all(s)[0]; d.addEventListener('close', r, {once: true}); d.close(); }), 
    // The Back key: another address, and the page's open question notices or not.
    back: h => Promise.race([new Promise(r => { all('dialog[open]')[0].addEventListener('close', r, {once: true}); location.hash = h; }), new Promise(r => realTimeout(r, 1500))]),
    js: x => { (0, eval)(x); },
    wake: () => document.dispatchEvent(new Event('visibilitychange')),
    // A finger: n taps on the same spot, each on whatever is there by then.
    tap: (s, n) => { const e = all(s).find(shown); e.scrollIntoView({block: 'center'}); const r = e.getBoundingClientRect(), x = r.left + r.width / 2, y = r.top + r.height / 2;
      for (let i = 0; i < (n || 1); i++) document.elementFromPoint(x, y).dispatchEvent(new MouseEvent('click', {bubbles: true, cancelable: true, detail: i + 1, clientX: x, clientY: y})); },
    go: h => go(h), wait: ms => sleep(ms), put: (s, v) => { all(s)[0].value = v; }, submit: s => all(s)[0].requestSubmit(),
    fill: () => { for (const e of all('input[id]')) if (['text', 'password', 'number', 'search', 'url'].includes(e.type) && e.id !== 'find') e.value = e.type === 'number' ? '7' : /Code$/.test(e.id) ? '123456' : 'v-' + e.id; },
    files: (s, names) => { const d = new DataTransfer(); for (const n of names) d.items.add(new File(['12345'], n)); const e = all(s)[0]; e.files = d.files; e.dispatchEvent(new Event('change', {bubbles: true})); },
  };
  // Every control of the page, by a name both pages know it by.
  const controls = () => {
    const out = [], add = (sel, kind, values) => { if (all(sel).length) out.push({sel, kind, values, shown: all(sel).some(e => shown(e))}); };
    for (const e of all('details')) e.open = true;
    for (const e of all('button[id],summary')) if (e.tagName === 'SUMMARY') { const c = e.parentElement; if (c.id) add('#' + c.id + '>summary', 'fold'); } else add('#' + e.id, 'click');
    for (const e of all('button[onclick]:not([id])')) add('button[onclick="' + e.getAttribute('onclick') + '"]', 'click');
    for (const e of all('button[data-provider]')) add('[data-provider="' + e.dataset.provider + '"]', 'click');
    for (const e of all('[data-seg]')) for (const b of e.querySelectorAll('button')) add('[data-seg="' + e.dataset.seg + '"] button[data-v="' + b.dataset.v + '"]', 'click');
    for (const e of all('button[data-lang]')) add('button[data-lang="' + e.dataset.lang + '"]', 'click');
    for (const e of all('input[type=checkbox]')) if (e.dataset.toggle) add('[data-toggle="' + e.dataset.toggle + '"]', 'click'); else if (e.id) add('#' + e.id, 'click');
    for (const e of all('select[id]')) add('#' + e.id, 'choose', [...e.options].map(o => o.value));
    for (const e of all('input[type=range]')) add(e.id ? '#' + e.id : '[data-num="' + e.dataset.num + '"]', 'slide', [e.min, e.max, String((+e.min + +e.max) / 2 + 1)]);
    for (const e of all('input[id]:not([type=checkbox]):not([type=range])')) add('#' + e.id, 'field');
    for (const e of all('a[href]')) if (/^(\/|https?:)/.test(e.getAttribute('href'))) add('a[href="' + e.getAttribute('href') + '"]', 'link');
    return out;
  };
  // A select shown as a row of buttons is there for the hand, not as the browser's own list.
  const within = s => { const e = all(s)[0]; return !!e && (all(s).some(shown) || !!e.chipBox && shown(e.chipBox)); };
  // What comes into sight with one tap on its page: the bar for checked Stems, the formats once the sets are listed.
  const TAPS = {'s-files.stems': '#stemsRows input[type=checkbox]', 's-files.sets': 'button[onclick="action(showTracklists)"]'};
  // What does not fit where the page is now: words over an edge, cut off or squeezed into a column of letters, controls too small for a finger or without a
  // name, faint words, and leftovers such as {0} or the bare name of a text. Colours are worked out as the eye gets them: every ground under the word, mixed.
  const numbers = c => (c.match(/[\d.]+/g) || [0, 0, 0, 0]).map(Number), over = (a, b, k = a[3] === undefined ? 1 : a[3]) => [0, 1, 2].map(i => a[i] * k + b[i] * (1 - k));
  const light = c => { const [r, g, b] = c.map(v => (v /= 255) <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4); return .2126 * r + .7152 * g + .0722 * b; };
  const ground = e => {
    const grounds = [];
    for (let x = e; x && x !== document.documentElement; x = x.parentElement) {
      const c = numbers(getComputedStyle(x).backgroundColor), stripe = x.matches('.nav a') ? [...x.parentElement.children].indexOf(x) : -1;
      if (x.matches('.band')) c.splice(0, 4, ...numbers(getComputedStyle(all('.rib div')[+document.body.dataset.area]).borderTopColor)); // a stripe is the border of a box behind the word
      else if (stripe >= 0 && c[3] === 0) c.splice(0, 4, ...numbers(getComputedStyle(all('.fan div')[stripe]).borderTopColor));
      if (c[3] !== 0) grounds.unshift(c);
      if (c[3] === undefined || c[3] === 1) break;
    }
    return grounds.reduce((under, c) => over(c, under), numbers(getComputedStyle(document.body).backgroundColor));
  };
  const lines = e => { const r = document.createRange(); r.selectNodeContents(e); return [...r.getClientRects()].filter(x => x.width > 0); };
  const misfits = (place, found) => {
    const W = innerWidth, add = (what, e, more) => { const s = place + ': ' + what + ' ' + (e.id ? '#' + e.id : e.tagName.toLowerCase()) + ' "' + word(e).slice(0, 40) + '"' + (more ? ' ' + more : ''); if (!found.includes(s)) found.push(s); };
    if (document.documentElement.scrollWidth > W + 1) add('the page is wider than the screen', document.body, document.documentElement.scrollWidth + ' > ' + W);
    for (const e of all('body *')) {
      if (!shown(e) || e.closest('.fan,.rib,svg,script,style')) continue;
      const c = getComputedStyle(e), r = e.getBoundingClientRect(), says = e.textContent.trim();
      if (c.position !== 'absolute' && r.width && (r.right > W + 1 || r.left < -1)) add('over the edge of the screen', e, Math.round(r.left) + ' to ' + Math.round(r.right));
      if (c.clip === 'auto' && [...e.childNodes].some(n => n.nodeType === 3 && n.data.trim())) {
        if (/undefined|NaN|\[object|\{\d\}/.test(says) || T[says] && says.length > 4) add('a leftover', e);
        const rows = new Set(lines(e).map(x => Math.round(x.top))).size;
        if (rows > 3 && says.length / rows < 5) add('a column of letters', e, rows + ' lines');
        if (c.overflow !== 'visible' && c.textOverflow !== 'ellipsis' && e.clientHeight && (e.scrollHeight > e.clientHeight + 3 || e.scrollWidth > e.clientWidth + 1) && !e.matches('pre')) add('cut off', e);
        const label = e.closest('label'), off = e.closest(':disabled,.no') || label && label.querySelector(':disabled');
        if (!off) {
          let k = 1;
          for (let x = e; x; x = x.parentElement) k *= +getComputedStyle(x).opacity;
          const b = ground(e), a = [light(over(over(numbers(c.color), b), b, k)), light(b)].sort((x, y) => y - x), size = parseFloat(c.fontSize), ratio = (a[0] + .05) / (a[1] + .05);
          if (ratio < (size >= 24 || size >= 18.6 && +c.fontWeight >= 700 ? 3 : 4.5)) add('faint', e, ratio.toFixed(2));
        }
      }
      if (e.matches('button,a[href],input,select,summary')) {
        const boxes = [r, ...[e.closest('label'), e.matches('.over') && e.parentElement].filter(Boolean).map(x => x.getBoundingClientRect())], by = e.getAttribute('aria-labelledby');
        if (Math.max(...boxes.map(x => x.width)) < 43.5 || Math.max(...boxes.map(x => x.height)) < 43.5) add('too small for a finger', e, Math.round(r.width) + ' x ' + Math.round(r.height));
        if (![e.getAttribute('aria-label'), by && by.split(' ').map(i => document.getElementById(i).textContent).join(' '), ...[...e.labels || []].map(l => l.textContent), !e.matches('input,select') && says, ...[...e.querySelectorAll('img')].map(i => i.alt)].some(n => n && n.trim())) add('without a name', e);
      }
    }
    // Words set in the page's own letters, against the shape they stand on: a stripe bends away at two thirds of a phone, an arch leaves its middle half.
    for (const [words, on, from, to] of [['.nav b', '.nav a', .01, W < 1000 && document.body.classList.contains('home') ? .66 : .99], ['.onair button b,.onair button span', 'button', .26, .74], ['.btn,.chip,.hero b,.hero small', '.btn,.chip,.hero', .01, .99]])
      for (const e of all(words)) {
        const q = shown(e) && word(e) ? lines(e) : [], b = e.closest(on).getBoundingClientRect();
        if (q.length && (Math.min(...q.map(x => x.left)) < b.left + b.width * from - 1 || Math.max(...q.map(x => x.right)) > b.left + b.width * to + 1)) add('over the edge of its shape', e);
      }
    for (const e of all('.rg [data-val]')) if (shown(e) && new Set(lines(e).map(x => Math.round(x.top))).size > 1) add('a value in two lines', e);
    // A word of a button or a stripe that is broken in two, because it has no room.
    for (const e of all('.nav b,.onair button b,.onair button span,.btn,.hero b')) if (shown(e)) for (const n of [e, ...e.querySelectorAll('span')].flatMap(x => [...x.childNodes])) if (n.nodeType === 3)
      for (const m of n.data.matchAll(/[A-Za-z\u00c0-\u024f]{4,}/g)) { const w = document.createRange(); w.setStart(n, m.index); w.setEnd(n, m.index + m[0].length); if (new Set([...w.getClientRects()].map(x => Math.round(x.top))).size > 1) add('a broken word', e); }
  };
  const tell = v => parent.postMessage({n: job.n, ...v}, '*');
  for (const [p, v] of job.deck || []) kinds.deck(p, v);
  addEventListener('load', async () => {
    try {
      await sleep(900);
      const load = log.splice(0);
      if (job.what === 'controls') return tell({controls: controls()});
      if (job.what === 'clock') { await sleep(job.clock); return tell({load, log}); }
      if (job.what === 'fits') {
        const found = [];
        document.documentElement.dataset.light = job.light;
        for (const h of job.places) {
          location.hash = h; route(); await sleep(60);
          misfits(h || 'first screen', found);
          for (const e of all('.ex[aria-expanded=false],.mo')) if (shown(e)) e.click();
          for (const e of all('.st details,.slab details')) if (shown(e)) e.open = true;
          if (TAPS[h] && all(TAPS[h])[0]) { all(TAPS[h])[0].click(); await settle(280); }
          await sleep(20);
          misfits(h || 'first screen', found);
        }
        for (const ask of [() => all('#langDlg')[0].showModal(), () => askSheet(t('modConfirm'), 'modUninstall'), ...['club', 'minimal', 'ultra'].map(m => () => perfDialog(m, true))]) {
          ask();
          misfits('a question', found);
          for (const d of all('dialog[open]')) d.close();
        }
        return tell({found});
      }
      if (job.what === 'places') {
        const found = {}, sent = {}, ways = {};
        for (const h of job.places) {
          log.length = 0; location.hash = h; route(); await sleep(60);
          ways[h] = all('[data-go],a[href^="#"],[data-provider],#tidalInfo').filter(shown).map(e => e.dataset.go || (e.dataset.provider ? 's-music.' + e.dataset.provider : e.id === 'tidalInfo' ? 's-music.tidal' : e.getAttribute('href').slice(1)));
          for (const e of all('.ex[aria-expanded=false]')) if (shown(e)) e.click();
          for (const e of all('details:not([id])')) if (shown(e)) e.open = true;
          await sleep(20);
          for (const s of job.want) if (!found[s] && within(s)) found[s] = h || '(first)';
          if (log.length) sent[h] = log.splice(0);
          if (TAPS[h] && all(TAPS[h])[0]) { all(TAPS[h])[0].click(); await settle(280); for (const s of job.want) if (!found[s] && within(s)) found[s] = h + ', after a tap'; log.length = 0; }
        }
        for (const [open, s] of [['#langBtn', 'dialog']]) if (all(open)[0]) { all(open)[0].click(); await sleep(60); for (const w of job.want) if (!found[w] && within(w)) found[w] = s; }
        return tell({found, sent, ways});
      }
      // Several tasks share a page: between them the deck's answers, the settings on the page and its place are as at the start.
      const before = JSON.stringify(ui), who = JSON.stringify(sessions), done = [];
      for (const task of job.tasks) {
        if (done.length) {
          for (const k of Object.keys(ui)) delete ui[k];
          Object.assign(ui, JSON.parse(before)); sessions = JSON.parse(who);
          if (typeof route === 'function') { location.hash = ''; route(); }
          showUI(ui); await refreshSessions(); await settle(560);
        }
        job.answer = task.answer; log.length = asks.length = 0;
        for (const [kind, ...args] of task.steps) if (kind.startsWith('now:')) await kinds[kind.slice(4)](...args); else { await kinds[kind](...args); await settle(kind === 'choose' || kind === 'slide' ? 420 : 560); }
        done.push({log: log.slice(), asks: asks.slice(), seen: task.look ? (0, eval)(task.look) : null});
      }
      tell({done});
    } catch (e) { tell({error: String(e && e.stack || e), log, asks}); }
  });
})();
