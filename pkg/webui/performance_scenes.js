// Browser-local PRIME 4+ scenes. Never store or export a UI response: even a
// future console setting must be opted in here and in performance_scene_guard.go.
(() => {
 'use strict';
 const root = document.getElementById('performanceScenes');
 if (!root || typeof PAD_MODES === 'undefined' || typeof PAD_KINDS === 'undefined') return;
 const format = 'enginex.prime4plus.scene/v1', storeKey = 'enginex-performance-scenes-v1', limit = 16;
 const supports = v => v?.board === 'PRIME4PLUS' && typeof v.keyPlayHold === 'boolean';
 const copy = {
  title:['Performance scenes','演出场景','演出場景','Escenas de actuación'],
  hint:['Preview pads, Key Play and visual guides. Apply only when all decks are stopped.','预览打击垫、Key Play 和屏幕提示。所有盘停播后才能应用。','預覽打擊墊、Key Play 和螢幕提示。所有盤停播後才能套用。','Revisa los pads, Key Play y las guías. Aplica solo con todos los decks parados.'],
  slots:['Pad modes','打击垫模式','打擊墊模式','Modos de pad'],
  factory:['Presets','内置场景','內建場景','Preajustes'],
  local:['This browser','此浏览器','此瀏覽器','Este navegador'],
  Club:['Club','Club · 俱乐部','Club · 俱樂部','Club'],
  Festival:['Festival','Festival · 音乐节','Festival · 音樂節','Festival'],
  Wedding:['Wedding','Wedding · 婚礼','Wedding · 婚禮','Boda'],
  Scratch:['Scratch','Scratch · 搓碟','Scratch · 刷碟','Scratch'],
  Practice:['Practice','Practice · 练习','Practice · 練習','Práctica'],
  preview:['Preview changes','预览更改','預覽變更','Ver cambios'],
  changes:['Current → scene','当前 → 场景','目前 → 場景','Actual → escena'],
  same:['These settings already match.','当前设置与场景相同。','目前設定與場景相同。','Los ajustes ya coinciden.'],
  apply:['Apply scene','应用场景','套用場景','Aplicar escena'],
  confirm:['Apply “{0}”? Release all pads first. Only the changes shown will be saved.','应用“{0}”？请先松开所有打击垫。仅保存预览中列出的更改。','套用「{0}」？請先放開所有打擊墊。只會儲存預覽中列出的變更。','¿Aplicar «{0}»? Suelta todos los pads. Solo se guardarán los cambios indicados.'],
  done:['Scene applied.','场景已应用。','場景已套用。','Escena aplicada.'],
  localHint:['Saved in this browser only. Export a JSON file to your computer or USB drive to take it with you.','仅保存在此浏览器。可导出 JSON 文件到电脑或 U 盘。','只儲存在此瀏覽器。可匯出 JSON 檔至電腦或隨身碟。','Solo se guarda en este navegador. Exporta el archivo JSON al ordenador o a una memoria USB.'],
  name:['Scene name','场景名称','場景名稱','Nombre de escena'],
  save:['Save current settings','保存当前设置','儲存目前設定','Guardar ajustes actuales'],
  saved:['Saved in this browser.','已保存到此浏览器。','已儲存至此瀏覽器。','Guardada en este navegador.'],
  replace:['Replace “{0}” in this browser?','覆盖此浏览器中的“{0}”？','要覆寫此瀏覽器的「{0}」嗎？','¿Reemplazar «{0}» en este navegador?'],
  remove:['Delete','删除','刪除','Eliminar'],
  forget:['Delete “{0}” from this browser?','从此浏览器删除“{0}”？','從此瀏覽器刪除「{0}」？','¿Eliminar «{0}» de este navegador?'],
  export:['Export JSON','导出 JSON','匯出 JSON','Exportar JSON'],
  import:['Import JSON','导入 JSON','匯入 JSON','Importar JSON'],
  imported:['Imported. Preview to compare before applying.','已导入。先预览差异，再决定是否应用。','已匯入。先預覽差異，再決定是否套用。','Importada. Revisa los cambios antes de aplicar.'],
  invalid:['Not a valid PRIME 4+ scene (JSON, up to 16 KB).','不是有效的 PRIME 4+ 场景（JSON，最多 16 KB）。','不是有效的 PRIME 4+ 場景（JSON，最多 16 KB）。','Escena PRIME 4+ no válida (JSON, hasta 16 KB).'],
  badName:['Enter a name of 1–40 characters.','请输入 1 至 40 个字符的名称。','請輸入 1 至 40 個字元的名稱。','Escribe un nombre de 1 a 40 caracteres.'],
  full:['Delete a local scene first (16 maximum).','最多 16 个场景，请先删除一个本机场景。','最多 16 個場景，請先刪除一個本機場景。','Elimina una escena local primero (máximo 16).'],
  storage:['Browser storage unavailable or changed. Reload before saving.','浏览器存储不可用或已更改，请刷新后再保存。','瀏覽器儲存空間無法使用或已變更，請重新整理後再儲存。','Almacenamiento no disponible o modificado. Recarga antes de guardar.'],
  changed:['Deck settings changed. Preview again.','设备设置有变，请重新预览。','裝置設定有變，請重新預覽。','Los ajustes han cambiado. Revisa de nuevo.'],
  idle:['Idle not confirmed. Stop all decks, release the pads and wait a few seconds.','未确认设备空闲。请停止所有盘、松开打击垫并稍等几秒。','未確認裝置閒置。請停止所有盤、放開打擊墊並稍候幾秒。','No se confirma el reposo. Para todos los decks, suelta los pads y espera unos segundos.'],
  failed:['Could not verify the settings. Check the connection and preview again.','无法确认设置，请检查连接并重新预览。','無法確認設定，請檢查連線並重新預覽。','No se pudieron verificar los ajustes. Comprueba la conexión y vuelve a revisar.']
 };
 const say = (key, name) => copy[key][Math.max(0, LANGS.indexOf(lang))].replace('{0}', () => name);
 const fail = key => { throw new Error(key); };
 const modes = new Map(PAD_MODES), jobs = new Set(PAD_KINDS.flatMap(k => k[2].map(pair => pair[0])));
 const list = (n, values) => v => Array.isArray(v) && v.length === n && v.every(x => values.has(x));
 const one = (...choices) => v => choices.includes(v);
 const bool = v => typeof v === 'boolean', deck = one(1,2,3,4), cue = one(1,2,3,4,5,6,7,8);
 const schema = {
  padModeSlots:list(4, modes), customPadsSplit:bool, customPads:list(16, jobs),
  keyShiftPads:bool, keyShiftCue:v => v === 0 || cue(v), keyPlayHold:bool,
  keyPlayScale:one('chromatic','major','minor'), keyPlayGlide:one('off','short','long'), keyPlayVocal:bool,
  buildCurve:one('even','late','early'), buildSpace:bool, wordPitch:one(0,12,-12,7,-5), wordDecay:bool,
  relayLatch:bool, guideA:deck, guideB:deck, dropGuide:bool, guideCueA:cue, guideCueB:cue,
  vocalRadar:bool, radarBars:one(8,16,32)
 };
 const keys = Object.keys(schema);
 const object = v => !!v && typeof v === 'object' && !Array.isArray(v);
 function capture(v) {
  const settings = {};
  for (const k of keys) {
   if (!Object.prototype.hasOwnProperty.call(v,k) || !schema[k](v[k])) fail('invalid');
   settings[k] = Array.isArray(v[k]) ? v[k].slice() : v[k];
  }
  if (settings.guideA === settings.guideB) fail('invalid');
  return settings;
 }
 function validName(name) {
  return typeof name === 'string' && name.length <= 40 && name.trim() !== '' &&
   !/[\x00-\x1f\x7f-\x9f\u2028-\u202e\u2066-\u2069]/.test(name);
 }
 function decode(scene) {
  if (!object(scene) || scene.format !== format || Object.keys(scene).length !== 3 ||
      !validName(scene.name) || !object(scene.settings) || Object.keys(scene.settings).length !== keys.length) fail('invalid');
  return {format, name:scene.name.trim(), settings:capture(scene.settings)};
 }
 const preset = (name, pads, overrides) => ({format, name, settings:{
  padModeSlots:['Default','Default','Default','CUSTOM'], customPadsSplit:false, customPads:pads.concat(pads),
  keyShiftPads:true, keyShiftCue:0, keyPlayHold:true, keyPlayScale:'chromatic', keyPlayGlide:'off', keyPlayVocal:false,
  buildCurve:'even', buildSpace:false, wordPitch:0, wordDecay:true, relayLatch:false,
  guideA:1, guideB:2, dropGuide:false, guideCueA:1, guideCueB:1, vocalRadar:false, radarBars:16,
  ...overrides
 }});
 const presets = [
  preset('Club', ['LOOP_4','LOOP_8','DRUM_ROLL_1/2','VOCAL_ROLL_1/4','JUMP_BACK_8','JUMP_FWD_8','AUTO_BUILD_UP_8','LAST_WORD_1'],
   {keyPlayScale:'minor',keyPlayGlide:'short',vocalRadar:true}),
  preset('Festival', ['AUTO_BUILD_UP_8','AUTO_BUILD_UP_16','AUTO_BUILD_UP_32','DRUM_ROLL_1/8','LAST_WORD_1/2','LAST_WORD_2','STEM_RELAY_VOCAL','STEM_RELAY_DRUMS'],
   {buildCurve:'late',buildSpace:true,wordPitch:7,dropGuide:true,vocalRadar:true,radarBars:32}),
  preset('Wedding', ['CUE1','CUE2','CUE3','CUE4','LOOP_4','LOOP_8','JUMP_BACK_4','JUMP_FWD_4'],
   {keyPlayScale:'major',vocalRadar:true,radarBars:8}),
  preset('Scratch', ['CUE1','CUE2','CUE3','CUE4','ROLL_1/8','ROLL_1/4','JUMP_BACK_1','JUMP_FWD_1'], {}),
  preset('Practice', ['LOOP_1','LOOP_2','LOOP_4','LOOP_8','JUMP_BACK_4','JUMP_FWD_4','JUMP_BACK_16','JUMP_FWD_16'],
   {dropGuide:true,guideCueB:2,vocalRadar:true})
 ];

 function changes(from, to) {
  return keys.filter(k => JSON.stringify(from[k]) !== JSON.stringify(to[k]));
 }
 function query(plan) {
  const q = new URLSearchParams({applyScene:'1'});
  for (const k of plan.diff) {
   const x = plan.to[k];
   q.set(k, typeof x === 'boolean' ? (x ? '1' : '0') : String(x));
  }
  // The shared deck pair is validated as a unit, including one-sided edits.
  if (q.has('guideA') || q.has('guideB')) {
   q.set('guideA', String(plan.to.guideA));
   q.set('guideB', String(plan.to.guideB));
  }
  return 'ui?' + q.toString();
 }

 const fieldLabel = k => k === 'padModeSlots' ? say('slots') : t(k === 'customPadsSplit' ? 'tCustomSplit' : 't' + k[0].toUpperCase() + k.slice(1));
 const choiceLabels = {chromatic:'keyPlayChromatic',major:'keyPlayMajor',minor:'keyPlayMinor',
  off:'off',short:'keyPlayShort',long:'keyPlayLong',even:'curveEven',late:'curveLate',early:'curveEarly'};
 function valueLabel(k, x) {
  if (k === 'padModeSlots') return x.map(slot => t(modes.get(slot))).join(' · ');
  if (k === 'keyShiftCue' && !x) return t('keyShiftCueOff');
  if (typeof x === 'boolean') return t(x ? 'on' : 'off');
  if (typeof x === 'string') return t(choiceLabels[x]);
  return String(x);
 }
 function jobLabel(job) {
  const kind = padKind(job);
  return (t(kind[0]) + ' ' + padWhat(kind, job)).trim();
 }
 function node(tag, text, cls) {
  const e = document.createElement(tag);
  if (text !== undefined) e.textContent = text;
  if (cls) e.className = cls;
  return e;
 }
 function bar(...items) {
  const e = node('div', '', 'bar');
  e.append(...items);
  return e;
 }
 function showChanges(out, {from,to,diff}) {
  out.replaceChildren(node('b',say(diff.length ? 'changes' : 'same')));
  const line = (label, before, after) => out.append(node('small',label + ': ' + before + ' → ' + after));
  for (const k of diff) {
   if (k !== 'customPads') {
    line(fieldLabel(k), valueLabel(k,from[k]), valueLabel(k,to[k]));
    continue;
   }
   const mirror = !from.customPadsSplit && !to.customPadsSplit &&
    [from,to].every(v => v.customPads.slice(8).every((x,i) => x === v.customPads[i]));
   to.customPads.forEach((job,i) => {
    if (job === from.customPads[i] || (mirror && i >= 8)) return;
    const side = mirror ? '' : t(i < 8 ? 'cpLeft' : 'cpRight') + ' · ';
    line(side + t('cpPad',i%8+1), jobLabel(from.customPads[i]), jobLabel(job));
   });
  }
  // Explain inactive jobs using the same rules as the pad editor. Never turn
  // on Stems FX, dsp-guards or other features to satisfy a preset.
  const warnings = new Set();
  if (to.padModeSlots.includes('CUSTOM')) {
   for (const job of to.customPads.slice(0,to.customPadsSplit ? 16 : 8)) warnings.add(padDark(job));
  }
  if (to.keyShiftPads && to.keyPlayVocal) warnings.add(stemActionBlock(lastUI));
  for (const warning of warnings) if (warning) out.append(node('small',t(warning),'warnt'));
 }

 function mount() {
  const details = node('details'), labels = new Map();
  const label = (tag, key, cls) => {
   const e = node(tag,'',cls);
   labels.set(e,key);
   return e;
  };
  const button = (key, primary) => {
   const b = label('button',key,primary ? 'btn primary' : 'btn');
   b.type = 'button';
   b.id = 'scene-' + key;
   return b;
  };
  const pick = node('select'), name = node('input'), file = node('input');
  pick.id = 'scene-picker';
  name.id = 'scene-name';
  name.maxLength = 40;
  name.autocomplete = 'off';
  file.id = 'scene-file';
  file.type = 'file';
  file.accept = '.json,application/json';
  file.hidden = true;
  const preview = button('preview'), apply = button('apply',true), save = button('save');
  const download = button('export'), upload = button('import'), remove = button('remove');
  const diffView = node('div'), status = node('small');
  diffView.id = 'scene-changes';
  diffView.style.overflowWrap = 'anywhere';
  status.id = 'scene-status';
  status.setAttribute('role','status');
  details.append(label('summary','title'),label('small','hint'),bar(pick,preview),diffView,
   bar(apply),status,bar(name,save),bar(download,upload,remove),file,label('small','localHint'));
  root.className = 'slab';
  root.replaceChildren(details);

  let locale, saved = [], storageRaw, plan = null, busy = false;
  const selected = () => presets.concat(saved)[Number(pick.value)];
  function controls() {
   for (const el of [pick,name,file,preview,download,upload,save]) el.disabled = busy;
   apply.disabled = busy || !plan?.diff.length;
   const builtin = Number(pick.value) < presets.length;
   remove.hidden = builtin;
   remove.disabled = busy || builtin;
  }
  function reset(message = '') {
   plan = null;
   diffView.replaceChildren();
   status.textContent = message;
   controls();
  }
  function rebuild(index) {
   pick.replaceChildren();
   for (const [list,offset] of [[presets,0],[saved,presets.length]]) {
    if (!list.length) continue;
    const group = node('optgroup');
    group.label = say(offset ? 'local' : 'factory');
    list.forEach((scene,i) => {
     const opt = node('option',offset ? scene.name : say(scene.name));
     opt.value = String(offset + i);
     group.append(opt);
    });
    pick.append(group);
   }
   pick.value = String(index);
   controls();
  }
  function refresh() {
   if (locale !== lang) {
    locale = lang;
    for (const [el,key] of labels) el.textContent = say(key);
    name.placeholder = say('name');
    name.setAttribute('aria-label',say('name'));
    pick.setAttribute('aria-label',say('title'));
    rebuild(Number(pick.value) || 0);
    reset();
   }
   if (plan && !busy && (plan.epoch !== lastUI.epoch || changes(plan.from,lastUI).length)) reset(say('changed'));
  }
  refresh();
  try {
   const raw = localStorage.getItem(storeKey);
   if (raw && raw.length > 65536) fail('storage');
   const list = raw === null ? [] : JSON.parse(raw);
   if (!Array.isArray(list) || list.length > limit) fail('storage');
   const records = list.map(decode);
   if (new Set(records.map(r => r.name)).size !== records.length) fail('storage');
   saved = records;
   storageRaw = raw;
   rebuild(0);
  } catch {
   status.textContent = say('storage');
  }
  function persist(next, index) {
   try {
    // Do not clobber another tab's edit or a library we could not decode.
    if (storageRaw !== localStorage.getItem(storeKey)) fail('storage');
    const raw = JSON.stringify(next);
    localStorage.setItem(storeKey,raw);
    storageRaw = raw;
   } catch { fail('storage'); }
   saved = next;
   rebuild(index);
   reset();
  }
  async function add(scene, message) {
   const record = decode(scene);
   const index = saved.findIndex(x => x.name === record.name);
   if (index !== -1 && !await confirm(say('replace',record.name))) return;
   const next = saved.slice(), at = index === -1 ? next.length : index;
   if (at >= limit) fail('full');
   next[at] = record;
   persist(next,presets.length + at);
   name.value = '';
   status.textContent = say(message);
  }

  function run(action) {
   return async () => {
    if (busy || !supports(lastUI)) return;
    busy = true;
    controls();
    try {
     await action();
    } catch (e) {
     const reason = e?.message;
     const key = reason === 'performance scene requires confirmed idle' ? 'idle' :
      ['invalid','badName','full','storage','changed'].includes(reason) ? reason : 'failed';
     reset(say(key));
    } finally {
     busy = false;
     controls();
    }
   };
  }
  async function current() {
   if (!supports(lastUI)) fail('changed');
   const v = await api('ui',{cache:'no-store'});
   if (!supports(v) || !supports(lastUI)) fail('changed');
   showUI(v,true);
   return lastUI;
  }
  pick.onchange = () => reset();
  preview.onclick = run(async () => {
   reset();
   const scene = decode(selected());
   const v = await current(), from = capture(v), to = scene.settings;
   plan = {from,to,epoch:v.epoch,diff:changes(from,to)};
   showChanges(diffView,plan);
  });
  apply.onclick = run(async () => {
   const target = plan;
   if (!target?.diff.length || !await confirm(say('confirm',selected().name))) return;
   // A device or another browser may have edited settings during confirmation.
   // Re-read before the single guarded write; never submit a stale preview.
   const latest = await current();
   if (plan !== target || latest.epoch !== target.epoch || changes(target.from,latest).length) fail('changed');
   const result = await api(query(target),{method:'POST'});
   if (!supports(result) || !supports(lastUI)) fail('changed');
   showUI(result,true);
   if (result.settingsUnsaved) return reset(t('settingsUnsaved'));
   if (changes(target.to,result).length || changes(target.to,lastUI).length) fail('changed');
   reset(say('done'));
  });
  save.onclick = run(async () => {
   const value = name.value.trim();
   if (!validName(value)) fail('badName');
   await add({format,name:value,settings:capture(await current())},'saved');
  });
  remove.onclick = run(async () => {
   const index = Number(pick.value) - presets.length;
   if (!saved[index] || !await confirm(say('forget',saved[index].name))) return;
   persist(saved.filter((_,i) => i !== index),0);
  });
  upload.onclick = () => file.click();
  file.onchange = run(async () => {
   const source = file.files[0];
   file.value = '';
   if (!source) return;
   let scene;
   try {
    if (source.size > 16384) fail('invalid');
    scene = JSON.parse(await source.text());
   } catch { fail('invalid'); }
   await add(scene,'imported');
  });
  download.onclick = run(() => {
   const scene = decode(selected()), link = node('a');
   const blob = new Blob([JSON.stringify(scene,null,2) + '\n'],{type:'application/json'});
   link.href = URL.createObjectURL(blob);
   link.download = 'PRIME4Plus-' + scene.name.replace(/[\\/:*?"<>|]/g,'-') + '.json';
   document.body.append(link);
   try { link.click(); }
   finally {
    link.remove();
    setTimeout(() => URL.revokeObjectURL(link.href),1000);
   }
  });
  return {refresh,reset};
 }
 let panel;
 window.refreshPerformanceScenes = () => {
  root.hidden = typeof lastUI === 'undefined' || !supports(lastUI);
  if (root.hidden) {
   panel?.reset();
   return;
  }
  if (!panel) panel = mount();
  else panel.refresh();
 };
 window.refreshPerformanceScenes();
})();
