/* The home page. All words and facts come from intro.js, which GitHub's README is written from as well. */
(function () {
  const I = window.ENGINEX_INTRO, D = window.DOCS;
  const GH = "https://github.com/Cd1s/EngineX-OS";
  const SHOTS = { s: "zh-CN", t: "zh-TW", e: "en" };
  const V = "2026122321"; // cache number of pictures and clips
  const UI = {
    s: { play: "播放", pause: "暂停", sound: "打开声音", mute: "关闭声音", big: "放大", parts: "本页内容", get: "下载", home: "首页", docs: "指南", dl: "下载", mods: "Mod 社区", rel: "更新日志" },
    t: { play: "播放", pause: "暫停", sound: "開啟聲音", mute: "關閉聲音", big: "放大", parts: "本頁內容", get: "下載", home: "首頁", docs: "指南", dl: "下載", mods: "Mod 社群", rel: "更新紀錄" },
    e: { play: "Play", pause: "Pause", sound: "Sound on", mute: "Sound off", big: "Enlarge", parts: "On this page", get: "Download", home: "Home", docs: "Guide", dl: "Downloads", mods: "Mod Hub", rel: "Releases" },
  };
  // The eight hot cue colours of the unit, one per section in the overview strip.
  const CUE = ["#eac532", "#ea8f32", "#b855bf", "#ff5a6e", "#86c64b", "#20c67c", "#12b5c0", "#3b9bf0"];
  const ICON = {
    play: '<path d="M7 4.5v15l12-7.5z" fill="currentColor"/>',
    pause: '<path d="M7 5h3.6v14H7zM13.4 5H17v14h-3.6z" fill="currentColor"/>',
    sound: '<path d="M4 9.5h3.5L12 5.5v13l-4.5-4H4z" fill="currentColor"/><path d="M15.5 8.8a4.6 4.6 0 0 1 0 6.4M18 6.4a8 8 0 0 1 0 11.2" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/>',
    mute: '<path d="M4 9.5h3.5L12 5.5v13l-4.5-4H4z" fill="currentColor"/><path d="m16 9.5 5 5m0-5-5 5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/>',
    big: '<path d="M9 4H4v5M15 4h5v5M9 20H4v-5M15 20h5v-5" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>',
  };
  const svg = (n) => `<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">${ICON[n]}</svg>`;
  // The signs of Ko-fi, WeChat, Binance and GitHub, from Simple Icons (CC0).
  const SIGN = {
    github: "M12 .297c-6.63 0-12 5.373-12 12 0 5.303 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61C4.422 18.07 3.633 17.7 3.633 17.7c-1.087-.744.084-.729.084-.729 1.205.084 1.838 1.236 1.838 1.236 1.07 1.835 2.809 1.305 3.495.998.108-.776.417-1.305.76-1.605-2.665-.3-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.092 24 17.592 24 12.297c0-6.627-5.373-12-12-12",
    kofi: "M23.881 8.948c-.773-4.085-4.859-4.593-4.859-4.593H.723c-.604 0-.679.798-.679.798s-.082 7.324-.022 11.822c.164 2.424 2.586 2.672 2.586 2.672s8.267-.023 11.966-.049c2.438-.426 2.683-2.566 2.658-3.734 4.352.24 7.422-2.831 6.649-6.916zm-11.062 3.511c-1.246 1.453-4.011 3.976-4.011 3.976s-.121.119-.31.023c-.076-.057-.108-.09-.108-.09-.443-.441-3.368-3.049-4.034-3.954-.709-.965-1.041-2.7-.091-3.71.951-1.01 3.005-1.086 4.363.407 0 0 1.565-1.782 3.468-.963 1.904.82 1.832 3.011.723 4.311zm6.173.478c-.928.116-1.682.028-1.682.028V7.284h1.77s1.971.551 1.971 2.638c0 1.913-.985 2.667-2.059 3.015z",
    wechat: "M8.691 2.188C3.891 2.188 0 5.476 0 9.53c0 2.212 1.17 4.203 3.002 5.55a.59.59 0 0 1 .213.665l-.39 1.48c-.019.07-.048.141-.048.213 0 .163.13.295.29.295a.326.326 0 0 0 .167-.054l1.903-1.114a.864.864 0 0 1 .717-.098 10.16 10.16 0 0 0 2.837.403c.276 0 .543-.027.811-.05-.857-2.578.157-4.972 1.932-6.446 1.703-1.415 3.882-1.98 5.853-1.838-.576-3.583-4.196-6.348-8.596-6.348zM5.785 5.991c.642 0 1.162.529 1.162 1.18a1.17 1.17 0 0 1-1.162 1.178A1.17 1.17 0 0 1 4.623 7.17c0-.651.52-1.18 1.162-1.18zm5.813 0c.642 0 1.162.529 1.162 1.18a1.17 1.17 0 0 1-1.162 1.178 1.17 1.17 0 0 1-1.162-1.178c0-.651.52-1.18 1.162-1.18zm5.34 2.867c-1.797-.052-3.746.512-5.28 1.786-1.72 1.428-2.687 3.72-1.78 6.22.942 2.453 3.666 4.229 6.884 4.229.826 0 1.622-.12 2.361-.336a.722.722 0 0 1 .598.082l1.584.926a.272.272 0 0 0 .14.047c.134 0 .24-.111.24-.247 0-.06-.023-.12-.038-.177l-.327-1.233a.582.582 0 0 1-.023-.156.49.49 0 0 1 .201-.398C23.024 18.48 24 16.82 24 14.98c0-3.21-2.931-5.837-6.656-6.088V8.89c-.135-.01-.27-.027-.407-.03zm-2.53 3.274c.535 0 .969.44.969.982a.976.976 0 0 1-.969.983.976.976 0 0 1-.969-.983c0-.542.434-.982.97-.982zm4.844 0c.535 0 .969.44.969.982a.976.976 0 0 1-.969.983.976.976 0 0 1-.969-.983c0-.542.434-.982.969-.982z",
    binance: "M16.624 13.9202l2.7175 2.7154-7.353 7.353-7.353-7.352 2.7175-2.7164 4.6355 4.6595 4.6356-4.6595zm4.6366-4.6366L24 12l-2.7154 2.7164L18.5682 12l2.6924-2.7164zm-9.272.001l2.7163 2.6914-2.7164 2.7174v-.001L9.2721 12l2.7164-2.7154zm-9.2722-.001L5.4088 12l-2.6914 2.6924L0 12l2.7164-2.7164zM11.9885.0115l7.353 7.329-2.7174 2.7154-4.6356-4.6356-4.6355 4.6595-2.7174-2.7154 7.353-7.353z",
  };
  const sign = (n) => `<svg class="sign" viewBox="0 0 24 24" aria-hidden="true"><path d="${SIGN[n]}"/></svg>`;
  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => [...r.querySelectorAll(s)];

  let lang = "e", seen = null, cues = [], stripOff = null;
  const attr = (x) => x.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
  const raw = (o) => (typeof o === "string" ? o : o[lang]).replace(/\{v\}/g, D.version);
  const T = (o) => raw(o).replace(/&/g, "&amp;").replace(/</g, "&lt;")
    .replace(/`([^`]+)`/g, "<code>$1</code>").replace(/\*\*([^*]+)\*\*/g, "<b>$1</b>");
  const plain = (o) => raw(o).replace(/[`*]/g, "");
  const quiet = () => matchMedia("(prefers-reduced-motion: reduce)").matches || !!(navigator.connection && navigator.connection.saveData);

  const shotSrc = (n) => `assets/screenshots/${SHOTS[lang]}/${n}?v=${V}`;
  const picture = (n, alt, eager) => `<img class="zoom" src="${shotSrc(n)}" alt="${attr(alt)}" width="1280" height="800"${eager ? "" : ' loading="lazy"'}>`;

  function media(f, alt, eager) {
    const r = f.video && I.recordings[f.video];
    if (!r) return `<figure class="rec">${picture(f.shot, alt, eager)}</figure>`;
    const u = UI[lang], w = r.w || 1280, h = r.h || 800, src = `assets/videos/${f.video}`;
    if (f.behind) return `<div class="duo"><figure class="rec">${picture(f.behind, alt, eager)}</figure>${media({ video: f.video, shot: f.shot }, alt, eager)}</div>`;
    return `<figure class="rec${h > w ? " tall" : ""}" data-shot="${f.shot || ""}">
      <video muted loop playsinline preload="none" width="${w}" height="${h}" poster="${src}.jpg?v=${V}" aria-label="${attr(alt)}"><source src="${src}.mp4?v=${V}" type="video/mp4"></video>
      <div class="rec-ui">
        <button type="button" data-do="play" aria-label="${u.play}" title="${u.play}">${svg("play")}</button>
        ${r.sound ? `<button type="button" data-do="sound" aria-label="${u.sound}" title="${u.sound}">${svg("mute")}</button>` : ""}
        <button type="button" data-do="big" aria-label="${u.big}" title="${u.big}">${svg("big")}</button>
      </div></figure>`;
  }

  function feature(f, i) {
    const c = CUE[i % CUE.length];
    const q = f.quote ? `<blockquote><p lang="en">“${T(f.quote.q)}”</p><footer>${T(f.quote.by)}</footer></blockquote>` : "";
    const note = f.note ? `<p class="ft-note">${T(f.note)}</p>` : "";
    return `<section class="ft${i ? "" : " ft-first"}${f.small ? " ft-small" : ""}" id="h-${f.id}" style="--cue:${c}">
      <div class="ft-text"><h3>${T(f.t)}</h3><p class="ft-d">${T(f.d)}</p>${q}</div>
      <div class="ft-more">${f.points.length ? `<ul>${f.points.map((p) => `<li>${T(p)}</li>`).join("")}</ul>` : ""}${note}
        <p class="ft-on"><span>${T(I.works_on)}</span>${T(f.on)}</p>
        <a class="more" href="${f.href}" aria-label="${attr(plain(I.guide_link) + ": " + plain(f.t))}">${T(I.guide_link)}</a></div>
      <div class="ft-media">${media(f, plain(f.t))}${f.caption && I.recordings[f.video] ? `<p class="ft-cap">${T(f.caption)}</p>` : ""}</div>
    </section>`;
  }

  function cell(col, v) {
    const W = I.models.words;
    if (v === true) return `<td class="y"><i></i><span class="sr">${T(W.yes)}</span></td>`;
    if (!v) return `<td class="n"><i></i><span class="sr">${T(W.no)}</span></td>`;
    return `<td class="${col === "dvs" ? "hot" : "w"}">${W[v] ? T(W[v]) : v}</td>`;
  }

  function models() {
    const M = I.models;
    return `<div class="mt" tabindex="0"><table><thead><tr><th>${T(M.model)}</th>${M.cols.map((c) => `<th>${T(c.t)}</th>`).join("")}</tr></thead>
      <tbody>${M.rows.map((r) => `<tr><th>${r.m.join("<br>")}</th>${M.cols.map((c) => cell(c.id, r.c[c.id])).join("")}</tr>`).join("")}</tbody></table></div>`;
  }

  function picker() {
    const P = I.install, opts = (g, l) => `<optgroup label="${attr(plain(l))}">${D.models.map((m, i) => ((m.gen === "gen1") === g ? `<option value="${i}">${m.name}</option>` : "")).join("")}</optgroup>`;
    return `<div class="pick"><label for="h-model">${T(P.pick)}</label>
      <select id="h-model">${opts(true, P.gen1)}${opts(false, P.gen2)}</select>
      <a class="btn pri" id="h-get" href="#downloads"></a><p id="h-how"></p>
      <h4>${T(P.installer)}</h4><p class="inst">${D.installers.map((x) => `<a href="${x.url}">${x.name}</a>`).join("")}</p>
      <a class="more" href="#downloads">${T(P.every)}</a></div>`;
  }
  function pick() {
    const m = D.models[+$("#h-model").value], a = $("#h-get");
    a.href = m.url; a.textContent = `${UI[lang].get} ${m.short}`;
    $("#h-how").innerHTML = `<code>${m.file}</code><br>${T(m.gen === "gen1" ? I.install.gen1 : I.install.gen2)}`;
  }

  const G = I.support.give, KOFI = G.ways[0].href, codeSrc = (w) => `assets/support/${w.code}?v=2`;
  const star = (kind) => `<a class="${kind}" href="${GH}" target="_blank" rel="noopener">${sign("github")}${T(I.cta.star)}</a>`;
  const kofi = () => `<a class="btn gold" href="${KOFI}" target="_blank" rel="noopener" data-give="kofi">${sign("kofi")}${T(G.button)}</a>`;
  // Support: three ways next to each other, lit like the pads of a unit. They open the panel of give.js; it never opens by itself.
  function support() {
    const pad = (w) => {
      const go = w.id === "kofi"; // to scan or to click; on a phone only to click
      const inner = `<b>${sign(w.id)}${T(w.t)}</b><span class="pay-q"><img${w.href ? "" : ' class="zoom"'} src="${codeSrc(w)}" alt="${attr(plain(w.t))}" width="200" height="200" loading="lazy"></span><span class="pay-go">${go ? sign("kofi") : ""}${T(w.d)}</span>`;
      return w.href ? `<a class="pay ${w.id}" href="${w.href}" target="_blank" rel="noopener" data-give="${w.id}">${inner}</a>` : `<div class="pay ${w.id}">${inner}</div>`;
    };
    return `<section id="h-support"><div class="give"><div class="give-t"><h2>${T(G.title)}</h2><p>${T(G.text)}</p><p class="give-f">${T(G.fine)}</p><p class="give-s">${T(G.star)}</p>${star("btn star")}</div>
      <div class="pads">${G.ways.map(pad).join("")}</div></div></section>`;
  }
  // The same in one line, below the downloads.
  function supportLine(l) {
    lang = l;
    return `<div class="give-line blk">${sign("kofi")}<p>${T(G.line)}</p><div>${kofi()}<a class="more" href="#h-support" data-give="wechat">${G.ways.slice(1).map((w) => T(w.t)).join(" · ")}</a>${star("more star")}</div></div>`;
  }

  function render(l) {
    lang = l;
    const u = UI[lang], P = I.install, S = I.support;
    const parts = I.features.map((f) => ["h-" + f.id, f.nav])
      .concat([["h-all", { s: "全部", t: "全部", e: "All" }], ["h-models", { s: "机型", t: "機型", e: "Models" }], ["h-news", { s: "新内容", t: "新內容", e: "New" }], ["h-install", { s: "安装", t: "安裝", e: "Install" }]]);
    const strip = `<div class="strip-bar"><nav class="strip" aria-label="${u.parts}"><canvas aria-hidden="true"></canvas><i class="head" aria-hidden="true"></i>${
      parts.map(([id, n], i) => `<a href="#${id}" style="--cue:${CUE[i % CUE.length]}"><span>${T(n)}</span></a>`).join("")}</nav></div>`;
    // The mark stands here as soon as there is one in the header (index.html, between the "logo" comments).
    // It is shown large and alone: the name stands right above it in the header.
    const logo = $(".brand-mark"), v = logo ? logo.getAttribute("src").split("?")[1] : "";
    const mark = logo ? `<img src="site/icon-192.png?${v}" width="72" height="72" alt="EngineX OS">` : "EngineX OS";
    const start = I.recordings.startup ? `<div>${media({ video: "startup" }, plain(P.film))}<p class="ft-cap">${T(P.film)}</p></div>` : "";
    $("#home").innerHTML = `<div class="home">
      <section class="hero">
        <div class="hero-a"><h1>${mark}<span class="tagline">${T(I.tagline)}</span></h1></div>
        <div class="hero-b"><p>${T(I.lead)}</p>
          <div class="ctas"><a class="btn pri" href="#h-install">${T(I.cta.download)}</a><a class="btn" href="#install">${T(I.cta.guide)}</a>${star("btn star")}</div></div>
        <div class="hero-m">${media(I.hero, plain(I.hero.alt), true)}</div>
      </section>
      ${strip}
      <section class="what" aria-label="${attr(plain(I.what.title))}">${I.what.items.map((x) => `<div><h3>${T(x.t)}</h3><p>${T(x.d)}</p></div>`).join("")}</section>
      <h2 class="h-sec">${T(I.features_title)}</h2>
      ${Object.keys(I.recordings).length ? `<p class="h-rec">${T(I.recorded)}</p>` : ""}
      ${I.features.map(feature).join("")}
      <section class="meas"><h3>${T(I.measured.title)}</h3><div class="mt"><table><thead><tr>${I.measured.head.map((h) => `<th>${T(h)}</th>`).join("")}</tr></thead>
        <tbody>${I.measured.rows.map((r) => `<tr>${r.map((c, i) => (i ? `<td>${T(c)}</td>` : `<th>${T(c)}</th>`)).join("")}</tr>`).join("")}</tbody></table></div></section>
      <section id="h-all"><h2 class="h-sec">${T(I.all.title)}</h2><div class="all">${I.all.groups.map((g) => `<div><h3>${T(g.t)}</h3><ul>${g.items.map((x) => `<li>${T(x)}</li>`).join("")}</ul></div>`).join("")}</div></section>
      <section id="h-models"><h2 class="h-sec">${T(I.models.title)}</h2><p class="h-text">${T(I.models.text)}</p>${models()}<p class="h-fine">${T(I.models.note)}</p></section>
      <section id="h-news"><h2 class="h-sec">${T(I.news.title)}</h2><ul class="news">${I.news.items.map((x) => `<li>${T(x)}</li>`).join("")}</ul>${I.news.before ? `<h3 class="news-b">${T(I.news.before.title)}</h3><ul class="news">${I.news.before.items.map((x) => `<li>${T(x)}</li>`).join("")}</ul>` : ""}<a class="more" href="#whatsnew">${T(I.news.more)}</a></section>
      <section id="h-install"><h2 class="h-sec">${T(P.title)}</h2>
        <ol class="three">${P.steps.map((x) => `<li><h3>${T(x.t)}</h3><p>${T(x.d)}</p></li>`).join("")}</ol>
        <div class="get${start ? " two" : ""}">${picker()}${start}</div>
        <div class="ends"><div><h3>${T(P.back_title)}</h3><p>${T(P.back)}</p><a class="more" href="#update-restore">${T(I.guide_link)}</a></div>
          <div><h3>${T(S.title)}</h3><p>${T(S.text)}</p><a class="more" href="${GH}/issues" target="_blank" rel="noopener">${T(S.issues)}</a> <a class="more" href="${GH}/discussions" target="_blank" rel="noopener">${T(S.talk)}</a> <a class="more" href="#h-support">${T(S.sponsor)}</a></div></div>
      </section>
      ${support()}
      <footer class="h-foot"><p>${T(S.licence)}</p>
        <p><a href="#downloads">${u.dl}</a><a href="#install">${u.docs}</a><a href="#mods">${u.mods}</a><a href="${GH}/releases" target="_blank" rel="noopener">${u.rel}</a><a href="${GH}" target="_blank" rel="noopener">GitHub</a><a href="#h-support">${T(G.nav)}</a></p></footer>
    </div>`;
    pick();
    $("#h-model").addEventListener("change", pick);
    watch();
    waveform(parts.map((p) => p[0]));
  }

  /* ---- recordings: run only while they are on the screen ---- */
  function show(v) {
    const b = $('[data-do="play"]', v.closest(".rec")), u = UI[lang], n = v.paused ? "play" : "pause";
    if (b) { b.innerHTML = svg(n); b.title = u[n]; b.setAttribute("aria-label", u[n]); }
  }
  const run = (v) => { const p = v.play(); if (p) p.catch(() => {}); };
  function watch() {
    if (seen) seen.disconnect();
    const still = quiet();
    seen = new IntersectionObserver((es) => es.forEach(({ target: v, isIntersecting: on }) => {
      if (!on) v.pause(); else if (!still && !v.dataset.held) run(v);
    }), { threshold: 0.4 });
    $$("#home video").forEach((v) => {
      seen.observe(v);
      v.addEventListener("play", () => show(v));
      v.addEventListener("pause", () => show(v));
      // A clip that cannot be loaded gives its place to the picture of the same feature.
      $("source", v).addEventListener("error", () => { const f = v.closest(".rec"), s = f.dataset.shot; if (s) { if (!f.closest(".duo")) f.classList.remove("tall"); f.innerHTML = picture(s, v.getAttribute("aria-label")); } else f.remove(); });
    });
  }
  function mute(v, off) {
    v.muted = off;
    const b = $('[data-do="sound"]', v.closest(".rec")), u = UI[lang], n = off ? "sound" : "mute";
    if (b) { b.innerHTML = svg(off ? "mute" : "sound"); b.title = u[n]; b.setAttribute("aria-label", u[n]); b.classList.toggle("on", !off); }
  }
  function enlarge(v) {
    const lb = $("#lb"), w = $("video", lb);
    v.pause();
    w.poster = v.poster; w.src = $("source", v).src; w.muted = !$('[data-do="sound"]', v.closest(".rec"));
    lb.className = "on film"; run(w); w.focus();
  }
  document.addEventListener("click", (e) => {
    const fig = e.target.closest("#home .rec");
    if (!fig) return;
    const v = $("video", fig), b = e.target.closest("[data-do]");
    if (!v) { if (e.target.matches("img")) { $("#lb img").src = e.target.src; $("#lb").className = "on"; } return; }
    const act = b ? b.dataset.do : "big";
    if (act === "play") { if (v.paused) { delete v.dataset.held; run(v); } else { v.dataset.held = "1"; v.pause(); } }
    else if (act === "sound") { const on = v.muted; $$("#home video").forEach((x) => x !== v && mute(x, true)); mute(v, !on); if (on) run(v); }
    else enlarge(v);
  });

  /* ---- the page's own overview: a track waveform with a hot cue at every part ---- */
  function waveform(ids) {
    if (stripOff) stripOff();
    const nav = $(".strip"), cv = $("canvas", nav), head = $(".head", nav), links = $$("a", nav);
    cues = ids.map((id) => document.getElementById(id));
    function draw() {
      const w = nav.clientWidth, h = cv.clientHeight, r = devicePixelRatio || 1, n = ids.length;
      if (!w || !h) return;
      cv.width = w * r; cv.height = h * r;
      const g = cv.getContext("2d"); g.scale(r, r);
      let x = 7; const rnd = () => ((x = (x * 16807) % 2147483647) / 2147483647);
      const level = [0.7, 1, 0.86, 1, 0.62, 0.95, 0.78, 1, 0.7, 0.34, 0.82, 0.96, 0.6];
      for (let i = 0; i < w; i += 2) { // a breakdown before every part, a drop at its start
        const p = (i / w) * n, part = Math.floor(p), at = p - part;
        const body = at > 0.86 ? 0.3 + (at - 0.86) * 2 : level[part % 13], kick = i % 8 === 0 ? 1 : 0.72 + 0.2 * rnd();
        const low = h * body * kick * (0.82 + 0.18 * rnd()), mid = low * (0.46 + 0.2 * rnd()), high = low * (0.14 + 0.2 * rnd());
        [["#2f6bff", low], ["#f5a800", mid], ["#ffffff", high]].forEach(([c, y]) => { g.fillStyle = c; g.fillRect(i, h - y, 2, y); });
      }
      follow();
    }
    function follow() {
      const line = nav.getBoundingClientRect().bottom + 60, tops = cues.map((c) => c.getBoundingClientRect().top);
      const end = document.documentElement.scrollHeight - innerHeight - scrollY < 4;
      let i = tops.findIndex((t) => t > line); if (i < 0 || end) i = tops.length;
      const from = i ? tops[i - 1] : line + 1, to = i < tops.length ? tops[i] : $("#home").getBoundingClientRect().bottom;
      const at = i ? (end ? tops.length - 0.02 : i - 1 + Math.min(1, (line - from) / Math.max(1, to - from))) : 0;
      head.style.width = `${(at / tops.length) * 100}%`;
      links.forEach((a, k) => { a.classList.toggle("on", k === i - 1); if (k === i - 1) a.setAttribute("aria-current", "true"); else a.removeAttribute("aria-current"); });
    }
    let tick = 0;
    const onScroll = () => { if (!tick) tick = requestAnimationFrame(() => { tick = 0; if (document.body.dataset.view === "home") follow(); }); };
    addEventListener("scroll", onScroll, { passive: true }); addEventListener("resize", draw);
    const ro = new ResizeObserver(draw); ro.observe(nav);
    stripOff = () => { removeEventListener("scroll", onScroll); removeEventListener("resize", draw); ro.disconnect(); };
  }

  function clip(name, cap, alt) { // the same recording inside the guide
    const r = I.recordings[name], src = `assets/videos/${name}`;
    return r ? `<figure class="shot blk"><video controls loop playsinline preload="none" width="${r.w || 1280}" height="${r.h || 800}" poster="${src}.jpg?v=${V}" aria-label="${attr(alt)}" src="${src}.mp4?v=${V}"></video><figcaption>${cap}</figcaption></figure>` : "";
  }

  window.EXHome = { render, clip, supportLine, sign, codeSrc, supportTab: (l) => { lang = l; return `<a class="give-tab" href="#h-support" data-give="kofi">${sign("kofi")}<span>${T(G.nav)}</span></a>`; } };
})();
