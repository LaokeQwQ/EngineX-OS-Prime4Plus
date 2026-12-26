// Sandbox only, never shipped: what check_soak.py (two linked players) and tidal-stems-driver.py soak (streamed tracks) run inside Engine
// to measure an evening. ui_soak_report.py reads the lines, ui-soak-trace.c answers SNAP. Kept free of double quotes over lines: eval gets it whole.
(function(){
 const g = p => { const q = Planck.getProperty(p); return q && q.translator || {} };
 const t = Qt.createQmlObject('import QtQml;Timer{interval:10;repeat:true;running:true;property var tick;onTriggered:tick()}', root, 'rtSoak');
 let last = 0, gaps = [], want = null;
 const say = s => console.warn('UIMK ' + s);
 const name = d => String(g('/Engine/Deck' + d + '/Track/SongName').string || '') + '/' + String(g('/Engine/Deck' + d + '/Track/FileName').string || '');
 t.tick = function(){
  const now = Date.now(); if (last) gaps.push(now - last); last = now;
  if (!want) return;
  const T = '/Engine/Deck' + want.deck + '/Track/', n = name(want.deck);
  if (!want.loaded && n !== want.old && g(T + 'SongLoaded').state && !g(T + 'SongLoading').state) { want.loaded = now; say('SOAK|' + want.n + '|deck' + want.deck + '|' + want.what + '|' + n + '|loaded=' + (now - want.at)) }
  if (want.loaded && g(T + 'SongAnalyzed').state) { say('SOAK|' + want.n + '|analysed=' + (now - want.at)); want = null }
 };
 return {
  timer: t,
  lag: function(n, what){
   const s = gaps.sort((a, b) => a - b); gaps = []; let all = 0, late = 0;
   for (const x of s) { all += x; if (x > 40) late += x - 40 }
   if (s.length) say('LAG|' + n + '|' + what + '|ms=' + all + '|ticks=' + s.length + '|p50=' + s[s.length >> 1] + '|p95=' + s[Math.floor(s.length * 0.95)] + '|max=' + s[s.length - 1] + '|late=' + late);
   return 'lag' },
  watch: function(n, deck, what){ want = {n: n, deck: deck, what: what, at: Date.now(), old: name(deck), loaded: 0}; return 'watching' },
  busy: function(){ return want ? 1 : 0 },
  gc: function(n){ for (const k of ['first', 'again']) { const t0 = Date.now(); gc(); say('GC|' + n + '|' + k + '|' + (Date.now() - t0)) } return 'collected' },
  snap: function(n){ say('SNAP|' + n); return 'measured' },
  trim: function(){ say('TRIM|trim'); return 'trimmed' }
 };
})()
