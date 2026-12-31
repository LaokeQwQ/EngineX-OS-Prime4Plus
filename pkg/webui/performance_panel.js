// PRIME 4+ performance tools. Render inside the console, never over the decks.
// Only the visible tool reads the device. Suggestions and radar cannot load a deck.
(() => {
  'use strict';
  const host = document.getElementById('performancePanel');
  if (!host || host.dataset.mounted) return;
  host.dataset.mounted = '1';
  const page = host.closest('.pg'), section = host.closest('.sec');

  // Same language order as LANGS in index.html; use t() for shared controls.
  const words = {
    tools: ['Live tools & set history','演出工具与记录','演出工具與紀錄','Herramientas e historial de sesión'],
    next: ['Next Track','下一首','下一首','Siguiente pista'],
    loading: ['Reading…','读取中…','讀取中…','Leyendo…'],
    failed: ['Could not read the deck. Refresh to retry.','未能读取设备，请刷新重试。','未能讀取裝置，請重新整理再試。','No se pudo leer el equipo. Prueba a actualizar.'],
    deck: ['Reference deck','参考盘','參考盤','Deck de referencia'],
    mode: ['Match by','推荐方式','推薦方式','Criterio'],
    up: ['Faster','提速','加速','Más rápida'],
    stay: ['Steady','稳速','穩速','Ritmo similar'],
    down: ['Slower','降速','減速','Más lenta'],
    key: ['Harmonic','和声匹配','和聲配對','Armonía'],
    local: ['Local','本地','本機','Local'],
    manual: ['Override BPM or key','手动指定速度或调性','手動指定速度或調性','Ajustar BPM o tonalidad'],
    pitch: ['Key','调性','調性','Tonalidad'],
    match: ['Find tracks','查找曲目','尋找曲目','Buscar pistas'],
    needBPM: ['Set a BPM (30–300) or choose a deck with a tempo.','请输入 30–300 BPM，或选择已有速度的盘。','請輸入 30–300 BPM，或選擇已有速度的盤。','Indica un tempo (30–300 BPM) o elige un deck con tempo.'],
    needKey: ['Enter a key (e.g. 8A or Am) or choose a deck with a key.','请输入调性（如 8A 或 Am），或选择已有调性的盘。','請輸入調性（如 8A 或 Am），或選擇已有調性的盤。','Indica una tonalidad (p. ej. 8A o Am) o elige un deck con tonalidad.'],
    hint: ['Local suggestions only. Tempo is not energy. Nothing loads automatically.','仅推荐本地曲目，速度不等于能量。不会自动载入。','僅推薦本機曲目，速度不等於能量。不會自動載入。','Solo sugerencias locales. El tempo no mide la energía. No se carga nada.'],
    scanned: ['{0} scanned','已扫描 {0} 首','已掃描 {0} 首','{0} analizadas'],
    indexing: ['Indexing…','索引中…','索引中…','Indexando…'],
    partial: ['Partial results','仅部分结果','僅部分結果','Resultados parciales'],
    resume: ['Refresh to continue','刷新以继续','重新整理以繼續','Actualiza para continuar'],
    noMatch: ['No local match','暂无匹配的本地曲目','暫無相符的本機曲目','Sin coincidencias locales'],
    keyMatch: ['Same key','同调','同調','Misma tonalidad'],
    keyCompatible: ['Compatible key','调性兼容','調性相容','Tonalidad compatible'],
    fileReady: ['File ready','文件可用','檔案可用','Archivo disponible'],
    repeatArtist: ['Repeat artist','同艺人','同藝人','Artista repetido'],
    remix: ['Other version','同曲异版','同曲異版','Otra versión'],
    bars: ['Bars','小节','小節','Compases'],
    overlap: ['Overlap','重叠','重疊','Cruce'],
    forecast: ['Snapshot at {0} · One bar per cell. Refresh to update.','{0} 快照 · 每格一小节。点刷新更新。','{0} 快照 · 每格一小節。點按重新整理以更新。','Lectura de las {0} · Un compás por celda. Pulsa Actualizar para renovarla.'],
    clash: ['Strong overlap · bars {0}','人声重叠明显 · 第 {0} 小节','人聲重疊明顯 · 第 {0} 小節','Cruce intenso · compases {0}'],
    clear: ['No strong overlap predicted','未预测到明显的人声重叠','未預測到明顯的人聲重疊','No se prevén cruces intensos'],
    delay: ['Try starting B {0} bars later.','建议将 B 盘推迟 {0} 小节进入。','建議將 B 盤延後 {0} 小節進入。','Prueba a iniciar B {0} compases más tarde.'],
    pending: ['Reading vocal analysis…','正在读取人声分析…','正在讀取人聲分析…','Leyendo el análisis de voz…'],
    missing: ['Both decks need vocal analysis.','两盘都需要有效的人声分析。','兩盤都需要有效的人聲分析。','Ambos decks necesitan análisis de voz.'],
    tempo: ['Both decks need a BPM.','两盘都需要有效的 BPM。','兩盤都需要有效的 BPM。','Ambos decks necesitan un tempo.'],
    muted: ['Vocals muted','人声已静音','人聲已靜音','Voz silenciada'],
    transport: ['Forecast unavailable in this playback mode.','当前播放状态不支持预测。','目前播放狀態不支援預測。','No hay previsión en este modo de reproducción.'],
    stale: ['Waiting for deck data. Load both tracks and turn on Vocal Radar.','等待设备状态，请载入两首歌并启用人声雷达。','等待裝置狀態，請載入兩首歌並啟用人聲雷達。','Esperando datos. Carga las dos pistas y activa el radar vocal.'],
    session: ['Set since {0}','本场开始于 {0}','本場開始於 {0}','Sesión desde {0}'],
    saving: ['Waiting to save…','待保存…','待儲存…','Pendiente de guardar…'],
    saved: ['Kept across restarts','重启后保留','重新啟動後保留','Se conserva al reiniciar'],
    temporary: ['Not saved across restarts','重启后不保留','重新啟動後不保留','No se conserva al reiniciar'],
    memory: ['Automatic capture','自动记录','自動記錄','Registro automático'],
    how: ['How it works','记录规则','紀錄規則','Cómo funciona'],
    rules: ['Main output only: 8 s per track, 1 s of overlap for a mix. Up to 256 plays and 128 mixes.','仅记主输出：曲目播满 8 秒，混音交叠至少 1 秒。最多 256 条播放、128 条混音。','僅記主輸出：曲目播滿 8 秒，混音交疊至少 1 秒。最多 256 筆播放、128 筆混音。','Solo la salida principal: 8 s por tema, 1 s de solape por mezcla. Hasta 256 temas y 128 mezclas.'],
    marks: ['● Played · ■ Other version · ○ Same artist','● 已播 · ■ 同曲异版 · ○ 同艺人','● 已播 · ■ 同曲異版 · ○ 同藝人','● Reproducido · ■ Otra versión · ○ Mismo artista'],
    empty: ['No records yet','暂无记录','暫無紀錄','Sin registros'],
    recording: ['Recording','录音位置','錄音位置','Grabación'],
    shift: ['Key Shift','移调','移調','Transposición'],
    loop: ['Loop','循环','循環','Bucle'],
    parts: ['Audible','可听分轨','可聽分軌','Pistas audibles'],
    prev: ['Previous','上一页','上一頁','Anterior'],
    more: ['Next','下一页','下一頁','Siguiente'],
    clearMix: ['Clear mixes','清空混音','清空混音','Vaciar mezclas'],
    clearPlay: ['Clear plays','清空播放记录','清空播放紀錄','Vaciar temas'],
    new: ['New set','新场次','新場次','Nueva sesión'],
    confirmNew: ['Start a new set? This deletes both play and mix history.','开始新场次？将清空本场所有播放和混音记录。','開始新場次？將清空本場所有播放與混音紀錄。','¿Iniciar otra sesión? Se borrarán los temas y las mezclas de esta sesión.'],
    confirmClear: ['{0}? This cannot be undone.','确定要{0}吗？此操作无法撤销。','確定要{0}嗎？此操作無法復原。','¿{0}? No se puede deshacer.'],
    confirmDelete: ['Delete this record?','删除这条记录吗？','刪除這筆紀錄嗎？','¿Eliminar este registro?'],
    unchanged: ['Change not confirmed. Refresh before retrying.','未能确认更改，请先刷新再重试。','未能確認變更，請先重新整理再試。','Cambio sin confirmar. Actualiza antes de reintentar.']
  };
  const tr = (key, value) => words[key][Math.max(0, LANGS.indexOf(lang))].replace(/\{0\}/g, () => value);

  function add(parent, tag, text, cls) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined) node.textContent = text;
    parent.append(node);
    return node;
  }
  function button(parent, text, click, cls = 'btn') {
    const node = add(parent, 'button', text, cls);
    node.type = 'button';
    node.onclick = click;
    return node;
  }
  const small = (parent, text) => add(parent, 'small', text);
  const row = parent => add(parent, 'div', undefined, 'pm-row');
  const bar = parent => add(parent, 'div', undefined, 'bar');
  const join = (...items) => items.filter(Boolean).join(' · ');
  const signed = n => (n > 0 ? '+' : '') + n;
  const track = item => [item.title || '—', item.artist].filter(Boolean).join(' — ');
  const metadata = item => join(item.bpm > 0 && item.bpm + ' BPM', item.keyName || item.key,
    item.keyOffset && tr('shift') + ' ' + signed(item.keyOffset));
  const memory = () => tab === 'mix' || tab === 'play';
  const deckIDs = [1, 2, 3, 4];
  const selected = { deck: 0, mode: 'stay', bpm: '', key: '' };
  let card, fold, summary, tabs, controls, status, results, manual, submit;
  let settings, memoryNote;
  let active = false, tab = 'next', locale, offset = 0;
  let generation = 0, timer, reading, writing = false;

  function mount() {
    const style = add(host, 'style');
    style.textContent = [
      '#performancePanel {overflow-wrap:anywhere}',
      '#performancePanel small {display:block;margin:4px 0}',
      '#performancePanel .pm-row {border-top:1px solid var(--edge);padding:10px 0}',
      '#performancePanel .pm-row summary {padding:4px 0}',
      '#performancePanel .pm-row summary small {font-weight:400}',
      '#performancePanel .chips {margin:6px 0 12px}',
      '#performancePanel .chip {flex:1 1 auto;justify-content:center;padding:8px}',
      '#performancePanel .pm-tabs .chip {flex:1 1 44%}',
      '#performancePanel .pm-grid {display:grid;grid-template-columns:auto minmax(0,1fr);align-items:center;gap:6px 10px;margin:12px 0;font-variant-numeric:tabular-nums}',
      '#performancePanel .pm-grid div {display:flex;align-items:end;gap:2px;height:32px}',
      '#performancePanel .pm-grid i {flex:1;min-height:2px;border-radius:3px;background:var(--a)}',
      '#performancePanel .pm-grid i:nth-child(4n+5) {margin-left:3px}',
      '#performancePanel .pm-grid i.pm-hot {background:var(--c0)}'
    ].join('\n');
    card = add(host, 'section', undefined, 'card slab');
    fold = add(card, 'details');
    summary = add(fold, 'summary');
    tabs = add(fold, 'div', undefined, 'pm-tabs');
    controls = add(fold, 'form');
    controls.onsubmit = e => { e.preventDefault(); offset = 0; refresh(); };
    status = small(fold, '');
    status.setAttribute('role', 'status');
    results = add(fold, 'div');
    // Never replace a card while the user is inspecting it, paging or confirming an edit.
    results.addEventListener('click', () => { if (memory()) clearTimeout(timer); });
    fold.addEventListener('toggle', sync);
  }

  function pairChanged() {
    const config = [lastUI.guideA, lastUI.guideB, lastUI.radarBars].join(':');
    if (settings === config) return false;
    settings = config;
    selected.a = Number(lastUI.guideA) || 1;
    selected.b = Number(lastUI.guideB) || 2;
    if (selected.b === selected.a) selected.b = selected.a === 1 ? 2 : 1;
    selected.bars = Number(lastUI.radarBars) || 16;
    return true;
  }

  function choices(parent, key, label, values, current, name, change) {
    const group = add(parent, 'div', undefined, 'chips');
    group.setAttribute('role', 'group');
    group.setAttribute('aria-label', label);
    group.dataset.choice = key;
    for (const v of values) {
      const chip = button(group, name(v), () => {
        if (chip.getAttribute('aria-pressed') === 'true') return;
        for (const other of group.children) other.setAttribute('aria-pressed', String(other === chip));
        change(v);
      }, 'chip');
      chip.setAttribute('aria-pressed', String(v === current));
    }
  }

  function render() {
    tabs.replaceChildren();
    const labels = { next: tr('next'), radar: t('tVocalRadar'), mix: t('tMixMemory'), play: t('tGigMemory') };
    choices(tabs, 'tool', tr('tools'), Object.keys(labels), tab, key => labels[key], value => {
      tab = value;
      offset = 0;
      renderControls();
    });
    renderControls();
  }

  function captureInfo() {
    const enabled = tab === 'mix' ? lastUI.mixMemory : lastUI.gigMemory;
    return join(tr('how'), tr('memory') + ': ' + t(enabled === false ? 'off' : 'on'));
  }

  function renderControls() {
    controls.replaceChildren();
    if (tab === 'next') {
      choices(controls, 'deck', tr('deck'), [0, ...deckIDs], selected.deck,
        n => n ? 'D' + n : t('stemsTargetAuto'), n => { selected.deck = n; refresh(); });
      choices(controls, 'mode', tr('mode'), ['up', 'stay', 'down', 'key', 'local'], selected.mode,
        tr, mode => { selected.mode = mode; refresh(); });
      manual = add(controls, 'details');
      add(manual, 'summary', tr('manual'));
      manual.open = !!(selected.bpm || selected.key);
      const fields = bar(manual);
      for (const key of ['bpm', 'key']) {
        const label = add(fields, 'label', undefined, 'f');
        add(label, 'span', key === 'bpm' ? 'BPM' : tr('pitch'));
        const input = add(label, 'input');
        input.value = selected[key];
        input.name = key;
        input.placeholder = key === 'bpm' ? '30–300' : '8A / Am';
        input.maxLength = key === 'bpm' ? 8 : 32;
        if (key === 'bpm') input.inputMode = 'decimal';
        input.oninput = () => {
          selected[key] = input.value;
          cancel();
          results.replaceChildren();
          status.textContent = '';
        };
      }
      small(controls, tr('hint'));
    } else if (tab === 'radar') {
      for (const side of ['a', 'b']) {
        const other = side === 'a' ? 'b' : 'a';
        choices(controls, side, side.toUpperCase(), deckIDs, selected[side],
          n => side.toUpperCase() + ' · D' + n, n => {
            // A and B must differ. Selecting the other deck swaps the pair.
            if (selected[other] === n) {
              selected[other] = selected[side];
              selected[side] = n;
              renderControls();
            } else {
              selected[side] = n;
              refresh();
            }
          });
      }
      choices(controls, 'bars', tr('bars'), [8, 16, 32], selected.bars,
        n => n + ' ' + tr('bars'), n => { selected.bars = n; refresh(); });
    } else {
      const note = add(controls, 'details');
      memoryNote = add(note, 'summary', captureInfo());
      small(note, tr('rules'));
      const marks = small(note);
      for (const [i, item] of tr('marks').split(' · ').entries()) {
        if (i) marks.append(' · ');
        const glyph = add(marks, 'b', item[0]);
        glyph.style.color = ['#42c778', '#efa63b', '#be9cff'][i];
        marks.append(item.slice(1));
      }
    }
    submit = add(controls, 'button', tab === 'next' ? tr('match') : t('netRefreshBtn'), 'btn wide');
    submit.type = 'submit';
    refresh();
  }

  function nextResults(data) {
    if (data.needs) {
      manual.open = true;
      status.textContent = tr(data.needs === 'key' ? 'needKey' : 'needBPM');
      return;
    }
    status.textContent = join(data.deck && 'D' + data.deck, metadata(data), tr('scanned', data.scanned),
      data.indexing && tr('indexing'), data.partial && tr('partial'));
    if (!data.items.length && !data.indexing) small(results, tr('noMatch'));
    const reason = { tempoUp: 'up', tempoStable: 'stay', tempoDown: 'down', keyMatch: 'keyMatch',
      keyCompatible: 'keyCompatible', fileReady: 'fileReady', repeatArtist: 'repeatArtist', remix: 'remix' };
    for (const item of data.items.slice(0, 5)) {
      const r = row(results);
      add(r, 'b', track(item));
      small(r, join(metadata(item), data.bpm > 0 && 'Δ ' + signed(item.delta) + ' BPM',
        ...(item.reasons || []).filter(k => Object.prototype.hasOwnProperty.call(reason, k)).map(k => tr(reason[k]))));
    }
    return data.indexing === true;
  }

  // Render the snapshot as aligned bar strips. Height is strength, not a probability.
  function radarResults(data) {
    if (!data.ready) {
      const { reason } = data;
      status.textContent = tr(['pending', 'missing', 'tempo', 'muted', 'transport', 'stale'].includes(reason) ? reason : 'failed');
      return reason === 'pending';
    }
    const hot = [];
    const grid = add(results, 'div', undefined, 'pm-grid');
    for (const [name, series] of [['A · D' + data.a, data.voiceA], ['B · D' + data.b, data.voiceB], [tr('overlap'), data.clash]]) {
      small(grid, name);
      const strip = add(grid, 'div');
      strip.setAttribute('role', 'img');
      strip.setAttribute('aria-label', name + ': ' + series.join(', '));
      series.forEach((value, i) => {
        const cell = add(strip, 'i');
        cell.title = name + ' · ' + (i + 1) + ': ' + value + '/100';
        cell.style.height = value + '%';
        cell.style.opacity = value ? '1' : '.25';
        if (series === data.clash && value >= 30) {
          cell.className = 'pm-hot';
          hot.push(i + 1);
        }
      });
    }
    status.textContent = hot.length ? tr('clash', hot.join(', ')) : tr('clear');
    if (data.delayBars > 0) add(results, 'b', tr('delay', data.delayBars));
    small(results, tr('forecast', new Date().toLocaleTimeString(document.documentElement.lang)));
  }

  function eventLabel({ ms, deck, kind, value }) {
    let label = kind, state = value || t('off');
    switch (kind) {
      case 'parts':
        label = tr('parts');
        state = ['cpVocal', 'cpMelody', 'cpBass', 'cpDrums']
          .filter((_, i) => Number(value) & (1 << i)).map(k => t(k)).join(' + ') || t('off');
        break;
      case 'key':
        label = tr('shift');
        state = signed(Number(value));
        break;
      case 'loop':
      case 'stems':
        label = kind === 'loop' ? tr('loop') : 'Stems';
        state = t(value === 'true' ? 'on' : 'off');
        break;
      case 'fx': label = 'FX'; break;
      case 'roll': label = 'Roll'; break;
    }
    return join('+' + (ms / 1000).toFixed(2) + ' s', 'D' + deck, label + ': ' + state);
  }

  function mixDetails(r, item) {
    for (const [deck, end] of [[item.from, item.fromEndMs], [item.to, item.toEndMs]]) {
      add(r, 'b', join('D' + deck.deck, track(deck)));
      small(r, join(mmss(deck.positionMs) + ' → ' + mmss(end), metadata(deck)));
    }
    if (item.recordingMs != null) small(r, tr('recording') + ': ' + mmss(item.recordingMs));
    for (const event of item.events || []) small(r, eventLabel(event));
  }

  function memoryResults(data) {
    const mix = tab === 'mix', items = mix ? data.mixes : data.plays, count = 8;
    const date = new Date(data.session).toLocaleString(document.documentElement.lang);
    status.textContent = join(tr('session', date), items.length ? String(items.length) : tr('empty'),
      tr(data.pending ? 'saving' : data.persistent ? 'saved' : 'temporary'));
    offset = Math.min(offset, Math.max(0, Math.floor((items.length - 1) / count) * count));
    for (const item of items.slice(offset, offset + count)) {
      const name = mix ? track(item.from) + ' → ' + track(item.to) : track(item);
      const detail = add(results, 'details', undefined, 'pm-row');
      const heading = add(detail, 'summary', name);
      const time = new Date(item.at).toLocaleTimeString(document.documentElement.lang);
      small(heading, mix
        ? join(time, (item.durationMs / 1000).toFixed(1) + ' s', item.bars > 0 && item.bars + ' ' + tr('bars'))
        : join(time, 'D' + item.deck, metadata(item)));
      if (mix) mixDetails(detail, item);
      else small(detail, join('D' + item.deck, mmss(item.positionMs)));
      button(detail, t('stemsMgrDel'), () => changeMemory(data.session, mix ? 'deleteMix' : 'deletePlay',
        tr('confirmDelete') + '\n\n' + name, item.id));
    }
    if (items.length > count) {
      const pages = bar(results);
      const move = by => {
        offset += by;
        results.replaceChildren();
        memoryResults(data);
      };
      button(pages, tr('prev'), () => move(-count)).disabled = offset === 0;
      small(pages, (offset + 1) + '–' + Math.min(items.length, offset + count) + ' / ' + items.length);
      button(pages, tr('more'), () => move(count)).disabled = offset + count >= items.length;
    }
    const actions = bar(results), clear = mix ? 'clearMix' : 'clearPlay';
    if (items.length) button(actions, tr(clear), () => changeMemory(data.session, clear, tr('confirmClear', tr(clear))));
    button(actions, tr('new'), () => changeMemory(data.session, 'new', tr('confirmNew')));
  }

  async function changeMemory(session, action, message, id) {
    const stamp = generation;
    if (writing || !await confirm(message) || stamp !== generation || !visible()) return;
    writing = true;
    cancel();
    submit.disabled = true;
    status.textContent = tr('loading');
    results.replaceChildren();
    let changed = false;
    try {
      // Reject edits of a different set (e.g. another phone started a new set).
      await post('performance/mix', { action, session, id });
      changed = true;
    } catch { /* Do not retry a write automatically. */ }
    writing = false;
    if (!visible() || !memory()) return;
    submit.disabled = false;
    if (changed) refresh();
    else status.textContent = tr('unchanged');
  }

  function cancel() {
    ++generation;
    clearTimeout(timer);
    if (submit) submit.disabled = false;
  }

  function visible() {
    return !!fold?.open && !document.hidden && !host.hidden && !section.hidden &&
      page.classList.contains('on') && !section.classList.contains('finding') &&
      lastUI?.board === 'PRIME4PLUS';
  }

  function requestPath() {
    if (memory()) return 'performance/mix';
    const { deck, mode, a, b, bars } = selected;
    if (tab === 'radar') return 'performance/radar?' + new URLSearchParams({ a, b, bars });
    const params = new URLSearchParams({ deck, mode });
    const bpm = selected.bpm.trim().replace(',', '.'), key = selected.key.trim();
    if (bpm && (!/^\d+(\.\d+)?$/.test(bpm) || Number(bpm) < 30 || Number(bpm) > 300)) {
      manual.open = true;
      status.textContent = tr('needBPM');
      return;
    }
    if (bpm) params.set('bpm', String(Number(bpm)));
    if (key) params.set('key', key);
    return 'performance/next?' + params;
  }

  // At most one GET at a time. Share an identical in-flight read; a rapid series
  // of deck/mode changes waits for it and sends only the final selection. Never
  // abort deckFetch (a fetch rejection changes the whole console's link state).
  async function refresh(attempt = 0) {
    cancel();
    if (!visible()) return;
    const stamp = generation;
    if (!attempt || memory()) {
      results.replaceChildren();
      status.textContent = tr('loading');
    }
    submit.disabled = true;
    if (writing && memory()) return;
    try {
      const path = requestPath();
      if (!path) return;
      if (reading && reading.path !== path) {
        await reading.promise.catch(() => {});
        if (stamp !== generation || !visible()) return;
      }
      if (!reading) {
        const promise = api(path, { cache: 'no-store' }).finally(() => { reading = null; });
        reading = { path, promise };
      }
      const data = await reading.promise;
      if (stamp !== generation || !visible()) return;
      results.replaceChildren();
      if (memory()) {
        memoryResults(data);
        // Writes are batched for 3 s. Check once, even if the disk is still busy.
        if (data.pending && !attempt) timer = setTimeout(() => refresh(1), 4000);
        return;
      }
      const pending = tab === 'next' ? nextResults(data) : radarResults(data);
      if (pending && attempt < 5) timer = setTimeout(() => refresh(attempt + 1), 2000);
      else if (pending) status.textContent = join(status.textContent, tr('resume'));
    } catch (err) {
      if (stamp !== generation || !visible()) return;
      results.replaceChildren();
      if (tab === 'next' && err.message === 'invalid key') {
        manual.open = true;
        status.textContent = tr('needKey');
      } else status.textContent = tr('failed');
    } finally {
      if (stamp === generation) submit.disabled = false;
    }
  }

  function sync() {
    if (!card && !host.hidden && lastUI?.board === 'PRIME4PLUS') mount();
    if (!card) return;
    if (locale !== lang) summary.textContent = tr('tools');
    if (visible()) {
      const pair = pairChanged();
      if (!active || locale !== lang || (pair && tab === 'radar')) render();
      else if (memory()) memoryNote.textContent = captureInfo();
      active = true;
    } else {
      if (active) {
        cancel();
        results.replaceChildren();
        status.textContent = '';
      }
      active = false;
    }
    locale = lang;
  }

  // The console toggles the deck section, performance page and search mode in
  // place. Observe only those flags, not every settings row or status update.
  const observer = new MutationObserver(sync);
  for (const node of [host, page, section]) {
    observer.observe(node, { attributes: true, attributeFilter: ['hidden', 'class'] });
  }
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ['lang'] });
  document.addEventListener('visibilitychange', sync);
  sync();
})();
