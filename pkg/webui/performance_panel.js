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
    missing: ['No matching Stems. Load a track with EngineX Stems or use Instant Stems.','没有匹配的分轨。请载入有 EngineX 分轨的曲目，或使用即时分轨。','沒有相符的分軌。請載入有 EngineX 分軌的曲目，或使用即時分軌。','No hay stems coincidentes. Carga una pista con stems de EngineX o usa stems instantáneos.'],
    native: ['The original Stems file has no forecast. Play with Vocal Radar on to see current vocals.','原厂分轨没有预览。开启人声雷达并播放，可查看当前人声。','原廠分軌沒有預覽。開啟人聲雷達並播放，可查看目前人聲。','Los Stems originales no tienen previsión. Reproduce con el radar activo para ver la voz actual.'],
    nativeNow: ['Vocals now: {0}/100','当前人声：{0}/100','目前人聲：{0}/100','Voz ahora: {0}/100'],
    nativeOnly: ['Original Stems show the current level only · No overlap forecast','原厂分轨仅显示当前强度，不预测人声重叠','原廠分軌僅顯示目前強度，不預測人聲重疊','Los Stems originales solo muestran el nivel actual · Sin previsión de cruce'],
    nativeTime: ['Snapshot at {0} · Refresh to update.','{0} 快照 · 点刷新更新。','{0} 快照 · 點按重新整理以更新。','Lectura de las {0} · Pulsa Actualizar para renovarla.'],
    analysis: ['Vocal analysis missing or unreadable. Analyze the track with the updated computer helper.','人声分析缺失或无法读取。请用新版电脑助手分析这首歌。','人聲分析缺少或無法讀取。請用新版電腦助手分析這首歌。','Falta el análisis vocal o no se puede leer. Analiza la pista con el asistente actualizado en el ordenador.'],
    short: ['Not enough complete bars left. Shorten the preview or move earlier in the track.','剩余完整小节不足，请缩短预览或移至曲目更早的位置。','剩餘完整小節不足，請縮短預覽或移到曲目較早的位置。','No quedan suficientes compases completos. Acorta la vista previa o retrocede en la pista.'],
    rendering: ['Waiting for Instant Stems. Keep the paired computer online.','正在等待即时分轨，请保持配对电脑在线。','正在等候即時分軌，請保持配對電腦在線。','Esperando los stems instantáneos. Mantén conectado el ordenador vinculado.'],
    tempo: ['Check the track BPM and beat grid.','请检查曲目 BPM 和节拍网格。','請檢查曲目 BPM 和節拍網格。','Comprueba el tempo y la rejilla de la pista.'],
    muted: ['Unmute the vocal stem.','请取消人声分轨静音。','請取消人聲分軌靜音。','Activa el stem vocal.'],
    transport: ['Wait for the track to load, then exit loop, scratch or cue preview.','请等曲目载入并退出循环、搓盘或预听。','請等曲目載入並退出循環、刷碟或預聽。','Espera a que cargue la pista. Sal del loop, scratch o preescucha.'],
    stale: ['No deck data yet. Load a track or check the selected deck.','未收到盘状态，请载入曲目或确认盘号。','尚無碟盤狀態，請載入曲目或確認盤號。','Aún no hay datos. Carga una pista o comprueba el deck elegido.'],
    partialRadar: ['Partial analysis · Striped cells are unknown, not silence.','仅显示已有分析。斜纹表示未知，不代表无人声。','僅顯示已有分析。斜紋表示未知，不代表無人聲。','Análisis parcial. El rayado indica datos desconocidos, no silencio.'],
    singleRadar: ['One deck available. Overlap needs two.','单盘人声强度可用，两盘都有数据后再对比重叠。','單盤人聲強度可用，兩盤都有資料後再比較重疊。','Actividad vocal de un deck. Se necesitan dos para comparar.'],
    noRadar: ['No vocal data yet','还没有可用的人声数据','尚無可用的人聲資料','Aún no hay datos de voz'],
    unknown: ['Unknown','未知','未知','Sin datos'],
    preview: ['Preview only · no changes saved','仅预览，不改盘号','僅預覽，不改盤號','Solo vista previa · no se guardan cambios'],
    reset: ['Use saved pair','恢复已选双盘','恢復已選雙盤','Usar el par guardado'],
    radarOff: ['On-deck radar is off. Refresh for a single snapshot or switch it on above.','机身人声雷达已关闭。可点刷新查看一次快照，或打开上方开关。','機身人聲雷達已關閉。可按重新整理查看一次快照，或開啟上方開關。','El radar del equipo está desactivado. Pulsa Actualizar para una lectura o actívalo arriba.'],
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
  let card, tabs, controls, status, results, manual, submit, preview;
  let settings, memoryNote;
  let active = false, tab = 'radar', locale, offset = 0;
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
      '#performancePanel .chip {flex:1 1 auto;justify-content:center;padding:8px;min-height:44px}',
      '#performancePanel summary {cursor:pointer;padding:8px 0;overflow-wrap:anywhere}',
      '#performancePanel .pm-grid .pm-unknown {background:repeating-linear-gradient(135deg,transparent 0 3px,var(--dim) 3px 5px);height:100%;opacity:.45}',
      '#performancePanel .pm-grid .pm-current {height:auto;min-height:32px;color:var(--a);align-items:center;font-weight:600}',
      '#performancePanel .pm-grid .pm-none {height:auto;min-height:32px;font-size:14px;color:var(--dim);align-items:center}',
      '#performancePanel .pm-grid {display:grid;grid-template-columns:auto minmax(0,1fr);align-items:center;gap:6px 10px;margin:12px 0;font-variant-numeric:tabular-nums}',
      '#performancePanel .pm-grid div {display:flex;align-items:flex-end;gap:1px;height:32px}',
      '#performancePanel .pm-grid i {flex:1;min-width:0;min-height:2px;border-radius:3px;background:var(--a)}',
      '#performancePanel .pm-grid i:nth-child(4n+5) {margin-left:clamp(0px,1vw,3px)}',
      '#performancePanel .pm-grid i.pm-hot {background:var(--c0)}'
    ].join('\n');
    card = add(host, 'section', undefined, 'card slab');
    tabs = document.getElementById('performanceTabs');
    controls = add(card, 'form');
    controls.onsubmit = e => { e.preventDefault(); offset = 0; refresh(); };
    status = small(card, '');
    status.setAttribute('role', 'status');
    results = add(card, 'div');
    // Never replace a card while the user is inspecting it, paging or confirming an edit.
    results.addEventListener('click', () => { if (memory()) clearTimeout(timer); });
    // Keep the original page URL for bookmarks. A direct link from Relay
    // targets its pair controls; the deck menu always leads to radar.
    for (const [id, tool] of [['relaySettings', 'pair'], ['performanceLink', 'radar']]) {
      document.getElementById(id).addEventListener('click', () => {
        if (tab === tool) return;
        tab = tool;
        offset = 0;
        if (visible()) render();
      }, true);
    }
  }

  function pairChanged() {
    const config = [lastUI.guideA, lastUI.guideB, lastUI.radarBars, !!lastUI.vocalRadar].join(':');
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
    const labels = { radar: t('tVocalRadar'), pair: t('pDeckPair'), next: t('pNextTrack'),
      mix: t('tMixMemory'), play: t('tGigMemory') };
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

  function renderControls(openPreview = false) {
    cancel();
    // Keep all settings in the deck search. Outside search, show only the
    // controls belonging to this tool; never duplicate a setting in a form.
    for (const group of page.querySelectorAll('[data-pm]')) group.classList.toggle('pm-away', group.dataset.pm !== tab);
    controls.replaceChildren();
    results.replaceChildren();
    status.textContent = '';
    card.hidden = tab === 'pair';
    if (card.hidden) return;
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
      const pair = 'A · D' + selected.a + ' / B · D' + selected.b;
      preview = add(controls, 'details');
      preview.open = openPreview;
      add(preview, 'summary', join(pair, selected.bars + ' ' + tr('bars'), tr('preview')));
      // These optional overrides are for the browser only. The persistent
      // selectors under Deck pair still swap A/B in a single settings write.
      for (const side of ['a', 'b']) {
        const other = side === 'a' ? 'b' : 'a';
        choices(preview, side, side.toUpperCase(), deckIDs, selected[side],
          n => side.toUpperCase() + ' · D' + n, n => {
            if (selected[other] === n) selected[other] = selected[side];
            selected[side] = n;
            renderControls(true);
          });
      }
      choices(preview, 'bars', tr('bars'), [8, 16, 32], selected.bars,
        n => n + ' ' + tr('bars'), n => { selected.bars = n; renderControls(true); });
      button(preview, tr('reset'), () => {
        settings = undefined;
        pairChanged();
        renderControls();
      });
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
    if (tab === 'radar' && !lastUI.vocalRadar && !openPreview) status.textContent = tr('radarOff');
    else refresh();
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

  // Each row is a prefix of *known* bars. A missing cell is not zero.
  function radarResults(data) {
    const { a, b, bars } = selected;
    const { voiceA = [], voiceB = [], clash = [], reasonA, reasonB, reason, nowA, nowB } = data;
    const current = nowA !== undefined || nowB !== undefined;
    const validMeter = (v, why, playing, series) => v === undefined ||
      (why === 'native' && playing === true && !series.length && Number.isInteger(v) && v >= 0 && v <= 100);
    const valid = series => Array.isArray(series) && series.length <= bars &&
      series.every(v => Number.isInteger(v) && v >= 0 && v <= 100);
    if (typeof data.ready !== 'boolean' || (data.a ?? a) !== a || (data.b ?? b) !== b || (data.bars ?? bars) !== bars ||
        ![voiceA, voiceB, clash].every(valid) || clash.length !== Math.min(voiceA.length, voiceB.length) ||
        data.ready !== (clash.length === bars) || !validMeter(nowA, reasonA, data.playingA, voiceA) ||
        !validMeter(nowB, reasonB, data.playingB, voiceB) ||
        (current && (!Number.isInteger(data.at) || data.at <= 0 || data.at > 8640000000000000 ||
          !Number.isInteger(data.feedAt) || data.feedAt <= 0 || data.feedAt > data.at + 250 || data.at - data.feedAt > 1250))) {
      status.textContent = tr('failed');
      return false;
    }

    const hot = [];
    const known = ['stale', 'tempo', 'muted', 'transport', 'pending', 'rendering', 'short', 'native', 'analysis', 'missing'];
    const why = code => tr(known.includes(code) ? code : 'failed');
    function draw(name, series, issue, level) {
      small(grid, name);
      // Keep native readings separate from the forecast cells, even when
      // the other deck has a full analysis. A measured zero is valid.
      if (level !== undefined) {
        add(grid, 'div', tr('nativeNow', level), 'pm-current');
        return;
      }
      if (!series.length) {
        add(grid, 'div', why(issue), 'pm-none');
        return;
      }
      const strip = add(grid, 'div');
      strip.setAttribute('role', 'img');
      const tail = series.length < bars ? ' · ' + tr('unknown') + ': ' + (bars - series.length) : '';
      strip.setAttribute('aria-label', name + ': ' + series.join(', ') + tail);
      for (let i = 0; i < bars; i++) {
        const cell = add(strip, 'i');
        const prefix = name + ' · ' + (i + 1) + ': ';
        if (i >= series.length) {
          cell.className = 'pm-unknown';
          cell.title = prefix + tr('unknown');
          continue;
        }
        const value = series[i];
        cell.title = prefix + value + '/100';
        cell.style.height = value + '%';
        cell.style.opacity = value ? '1' : '.25';
        if (series === clash && value >= 30) {
          cell.className = 'pm-hot';
          hot.push(i + 1);
        }
      }
      if (tail && series !== clash) small(results, join(name, why(issue)));
    }

    const either = voiceA.length || voiceB.length;
    // Older firmware only supplied a pair-wide reason. Don't assign it to
    // both decks when there is no way of telling which one needs attention.
    if (!either && !reasonA && !reasonB) {
      status.textContent = why(reason);
      return reason === 'pending' || reason === 'rendering';
    }
    const grid = add(results, 'div', undefined, 'pm-grid');
    draw('A · D' + a, voiceA, reasonA, nowA);
    draw('B · D' + b, voiceB, reasonB, nowB);
    if (clash.length) draw(tr('overlap'), clash);
    const incomplete = [voiceA, voiceB].some(s => s.length && s.length < bars);
    status.textContent = join(current && tr('nativeOnly'), !current && !either && tr('noRadar'),
      !current && either && !clash.length && tr('singleRadar'),
      incomplete && tr('partialRadar'), hot.length ? tr('clash', hot.join(', ')) : data.ready && tr('clear'));
    if (data.ready && Number.isInteger(data.delayBars) && data.delayBars > 0 && data.delayBars <= 8) {
      add(results, 'b', tr('delay', data.delayBars));
    }
    if (either || current) small(results, tr(either ? 'forecast' : 'nativeTime',
      new Date(data.at || Date.now()).toLocaleTimeString(document.documentElement.lang)));
    return [reasonA, reasonB].some(code => code === 'pending' || code === 'rendering');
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
    return !document.hidden && !host.hidden && !section.hidden &&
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
    if (visible()) {
      const pair = pairChanged();
      if (!active || locale !== lang || (pair && tab === 'radar')) render();
      else if (memory()) memoryNote.textContent = captureInfo();
      active = true;
    } else {
      if (active) {
        // A snapshot taken before hiding this page is no longer current.
        if (reading) reading.path = null;
        cancel();
        results.replaceChildren();
        status.textContent = '';
      }
      active = false;
      settings = undefined;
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
  // showUI can update an already visible pair without changing a DOM flag.
  window.refreshPerformancePanel = sync;
  sync();
})();
