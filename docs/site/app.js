/* EngineX OS 文档站渲染器：数据全在 content.js，这里不放任何文案以外的业务内容。 */
(function () {
  const D = window.DOCS;
  const UI = {
    s: { lang: "s", search: "搜索文档…", heroT: "EngineX OS 使用文档", heroP: "16 款 Denon DJ / Numark / Rane 独立设备的安装、功能与排障指南。", model: "机型", board: "板号", type: "类型", file: "下载", all: "全部", gen1: "一代 · 32 位", gen2: "二代 · 32 位", gen2_64: "二代 · 64 位", none: "没有匹配的内容", top: "本页目录", hits: "条匹配", img: ".img 刷机包", bundle: "解锁直刷 .img", tHome: "首页", tDocs: "使用文档", tDl: "下载", tMods: "Mod 社区", mMenu: "章节目录", mJump: "跳转章节…" },
    t: { lang: "t", search: "搜尋文件…", heroT: "EngineX OS 使用文件", heroP: "16 款 Denon DJ / Numark / Rane 獨立設備的安裝、功能與排障指南。", model: "機型", board: "板號", type: "類型", file: "下載", all: "全部", gen1: "一代 · 32 位元", gen2: "二代 · 32 位元", gen2_64: "二代 · 64 位元", none: "沒有符合的內容", top: "本頁目錄", hits: "筆符合", img: ".img 刷機包", bundle: "解鎖直刷 .img", tHome: "首頁", tDocs: "使用文件", tDl: "下載", tMods: "Mod 社群", mMenu: "章節目錄", mJump: "跳轉章節…" },
    e: { lang: "e", search: "Search the docs…", heroT: "EngineX OS Documentation", heroP: "Install, use and troubleshoot all 16 Denon DJ / Numark / Rane standalone units.", model: "Model", board: "Board", type: "Type", file: "Download", all: "All", gen1: "Gen 1 · 32-bit", gen2: "Gen 2 · 32-bit", gen2_64: "Gen 2 · 64-bit", none: "Nothing matches", top: "On this page", hits: "matches", img: ".img image", bundle: "Unlock + .img", tHome: "Home", tDocs: "Docs", tDl: "Downloads", tMods: "Mod Hub", mMenu: "Chapters", mJump: "Jump to section…" },
  };
  const NOTE_T = { warn: "WARNING", new: "NEW" };
  const SHOT_DIR = { s: "zh-CN", t: "zh-TW", e: "en" };
  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => [...r.querySelectorAll(s)];
  const esc = (x) => x.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));

  let lang = pickLang();
  let query = "";
  let gen = "all";

  function pickLang() {
    const q = new URLSearchParams(location.search).get("lang");
    const saved = localStorage.getItem("enginex-docs-lang");
    const v = q || saved || navigator.language || "";
    if (["s", "t", "e"].includes(v)) return v;
    if (/zh.*(TW|HK|MO|Hant)/i.test(v)) return "t";
    if (/^zh/i.test(v)) return "s";
    return "e";
  }
  // 内容是自家 content.js，可信：只展开 **粗体** 与 `代码`，其余（含 <a>）原样输出。
  const md = (x) => x.replace(/`([^`]+)`/g, (_, c) => "<code>" + c.replace(/</g, "&lt;").replace(/>/g, "&gt;") + "</code>").replace(/\*\*([^*]+)\*\*/g, "<b>$1</b>").replace(/\*([^*]+)\*/g, "<i>$1</i>");
  const T = (o) => md(typeof o === "string" ? o : o[lang]);
  const stripTags = (s) => {
    let cur = String(s || ""), prev;
    do {
      prev = cur;
      cur = cur.replace(/<[^>]*>/g, "");
    } while (cur !== prev);
    return cur.replace(/[<>]/g, "");
  };
  const hid = (sec, b) => sec.id + "-" + b.id;
  const heads = (sec) => sec.blocks.filter((b) => b.k === "h");

  function block(sec, b) {
    const u = UI[lang];
    switch (b.k) {
      case "h": return `<h3 id="${hid(sec, b)}" class="blk">${T(b.x)}</h3>`;
      case "p": return `<p class="blk">${T(b.x)}</p>`;
      case "ul": case "ol": return `<${b.k} class="blk">${b.x.map((i) => `<li>${T(i)}</li>`).join("")}</${b.k}>`;
      case "note": return `<div class="note blk ${b.tone || ""}"><span class="note-t">${NOTE_T[b.tone] || "NOTE"}</span>${T(b.x)}</div>`;
      case "shot": {
        const src = b.src ? (typeof b.src === "string" ? b.src : b.src[lang]) : `assets/screenshots/${SHOT_DIR[lang]}/${b.name.replace(/^zh:/, "")}`;
        return `<figure class="shot blk"><img loading="lazy" src="${esc(src)}" alt="${esc(stripTags(T(b.cap)))}"><figcaption>${T(b.cap)}</figcaption></figure>`;
      }
      case "table": return `<div class="tbl blk"><table><thead><tr>${b.head.map((h) => `<th>${T(h)}</th>`).join("")}</tr></thead><tbody>${b.rows.map((r) => `<tr>${r.map((c) => `<td>${T(c)}</td>`).join("")}</tr>`).join("")}</tbody></table></div>`;
      case "models": {
        const chips = ["all", "gen1", "gen2", "gen2_64"].map((g) => `<button data-gen="${g}" class="${gen === g ? "on" : ""}">${u[g]}</button>`).join("");
        const rows = D.models.filter((m) => gen === "all" || m.gen === gen).map((m) =>
          `<tr><td><b>${esc(m.name)}</b></td><td><code>${m.board}</code></td><td><span class="tag ${m.gen}">${m.gen === "gen1" ? u.img : u.bundle}</span></td><td><a class="dl" href="${m.url}">${esc(m.file)}</a></td></tr>`).join("");
        return `<div class="blk"><div class="chips">${chips}</div><div class="tbl models"><table><thead><tr><th>${u.model}</th><th>${u.board}</th><th>${u.type}</th><th>${u.file}</th></tr></thead><tbody>${rows}</tbody></table></div></div>`;
      }
      case "installers": return `<div class="insts blk">${D.installers.map((i) => `<a href="${i.url}"><b>${esc(i.name)}</b><small>${esc(i.file)}</small></a>`).join("")}</div>`;
      case "faq": return b.items.map((i) => `<details class="qa blk"><summary>${T(i.q)}</summary><div class="a">${T(i.a)}</div></details>`).join("");
    }
    return "";
  }

  const GH = "https://github.com/Cd1s/EngineX-OS";
  function home() {
    const H = D.home, u = UI[lang];
    $("#tabs").innerHTML = `<a href="#" data-tab="home">${u.tHome}</a><a href="#start" data-tab="docs">${u.tDocs}</a><a href="#start-downloads" data-tab="dl">${u.tDl}</a><a href="#mods" data-tab="mods">${u.tMods}</a>`;
    const head = (t, p) => `<div class="h-head"><h2>${T(t)}</h2><p>${T(p)}</p></div>`;
    const cards = (xs) => xs.map((f) => `<a class="card" href="${f.href}">${f.tag ? `<em>${T(f.tag)}</em>` : ""}<b>${T(f.t)}</b><span>${T(f.d)}</span><i aria-hidden="true">→</i></a>`).join("");
    $("#home").innerHTML = `<div class="home">
      <section class="h-hero">
        <a class="badge" href="${GH}/releases/tag/${D.tag || "v" + D.version}" target="_blank" rel="noopener">${T(H.badge)}</a>
        <h1>EngineX OS <span class="h-ver">${D.label || D.version}</span></h1>
        <p class="h-lead">${T(H.title)}</p>
        <p class="h-sub">${T(H.sub)}</p>
        <div class="ctas"><a class="btn pri" href="#start">${T(H.cta.docs)}</a><a class="btn" href="#start-downloads">${T(H.cta.dl)}</a><a class="btn" href="#mods">${T(H.cta.mods)}</a><a class="btn ghost" href="${GH}" target="_blank" rel="noopener">${T(H.cta.gh)}</a></div>
        <figure class="h-visual"><img src="${esc(H.shot.name ? `assets/screenshots/${SHOT_DIR[lang]}/${H.shot.name.replace(/^zh:/, "")}` : (typeof H.shot.src === "string" ? H.shot.src : H.shot.src[lang]))}" alt="EngineX OS ${D.label || D.version}" width="1280" height="800"><figcaption>${T(H.shot.cap)}</figcaption></figure>
      </section>
      <div class="h-stats">${H.stats.map(([n, l, d]) => `<div><b>${n}</b><span>${T(l)}</span><small>${T(d)}</small></div>`).join("")}</div>
      <section class="h-sec">${head(H.featT, H.featP)}<div class="h-grid">${cards(H.features)}</div></section>
      <section class="h-sec">${head(H.dlT, H.dlP)}<div class="h-grid">${cards(H.downloads)}</div></section>
      <footer class="h-foot"><span>EngineX OS · MIT License</span><span><a href="${GH}" target="_blank" rel="noopener">GitHub</a><a href="#start">${u.tDocs}</a><a href="#mods">${u.tMods}</a><a href="${GH}/issues" target="_blank" rel="noopener">Issues</a></span></footer>
    </div>`;
  }

  /* ---- 三个视图：首页（无 hash）、三栏文档（章节 hash 或在搜索）、Mod 社区（#mods，见 mods.js） ---- */
  function setView(v, sub) {
    document.body.dataset.view = v;
    if (v !== "mods") $$("dialog[open]").forEach((d) => d.close());
    document.title = v === "home" ? "EngineX OS — Custom OS for Denon DJ, Numark & Rane Standalone Units" : v === "mods" ? UI[lang].tMods + " · EngineX OS" : UI[lang].heroT + " · EngineX OS";
    if (v === "mods" && window.EXMods) window.EXMods.render(lang, sub);
    const h = location.hash;
    const activeTab = v === "home" ? "home" : v === "mods" ? "mods" : h.startsWith("#start-downloads") ? "dl" : "docs";
    $$("#tabs [data-tab], .mob-tabs [data-tab], .nav-tabs [data-tab]").forEach((a) => a.classList.toggle("on", a.dataset.tab === activeTab));
  }
  function toggleDrawer(force) {
    const open = typeof force === "boolean" ? force : !$("#nav").classList.contains("open");
    $("#nav").classList.toggle("open", open);
    $("#nav-mask").classList.toggle("on", open);
  }
  function goHome(e) {
    e.preventDefault();
    toggleDrawer(false);
    if (query) { query = ""; $("#q").value = ""; applySearch(); }
    history.replaceState(null, "", location.pathname + location.search);
    setView("home");
    scrollTo({ top: 0, behavior: "instant" });
  }

  function render() {
    const u = UI[lang];
    home();
    document.documentElement.lang = { s: "zh-CN", t: "zh-TW", e: "en" }[lang];
    $("#q").placeholder = u.search;
    $("#lang").value = lang;
    $("#ver").textContent = "v" + (D.label || D.version);
    const tabLinks = `<a href="#" data-tab="home">${u.tHome}</a><a href="#start" data-tab="docs">${u.tDocs}</a><a href="#start-downloads" data-tab="dl">${u.tDl}</a><a href="#mods" data-tab="mods">${u.tMods}</a>`;
    $("#nav").innerHTML = `<div class="nav-tabs">${tabLinks}</div>` +
      D.sections.map((s) => `<div class="grp" data-s="${s.id}"><a href="#${s.id}">${T(s.nav || s.title)}</a><div class="sub">${heads(s).map((b) => `<a href="#${hid(s, b)}" data-h="${hid(s, b)}">${T(b.nav || b.x)}</a>`).join("")}</div></div>`).join("");
    $("#mob-bar").innerHTML = `<div class="mob-tabs">${tabLinks}</div><div class="mob-doc-nav"><button type="button" class="mob-menu-btn" id="mob-open-nav"><svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M4 6h16M4 12h16M4 18h16"/></svg><span>${u.mMenu}</span></button><select id="mob-sec" aria-label="${u.mJump}">${D.sections.map((s) => `<optgroup label="${esc(stripTags(T(s.nav || s.title)))}"><option value="${s.id}">${esc(stripTags(T(s.nav || s.title)))}</option>${heads(s).map((b) => `<option value="${hid(s, b)}">  · ${esc(stripTags(T(b.nav || b.x)))}</option>`).join("")}</optgroup>`).join("")}</select></div>`;
    $("#main").innerHTML = `<div class="hero"><h1>${u.heroT}</h1><p>${u.heroP}</p></div>` +
      D.sections.map((s) => `<section class="sec" id="${s.id}"><h2>${T(s.title)}</h2>${s.blocks.map((b) => block(s, b)).join("")}</section>`).join("") +
      `<div class="empty hide" id="empty">${u.none}</div>`;
    applySearch();
    buildToc();
  }

  /* ---- search: hide non-matching blocks, mark matches ---- */
  function applySearch() {
    // Drop the old <mark> wrappers first, so they never nest or outlive a cleared query.
    const wrappers = new Set($$("#main mark").map((m) => m.parentNode));
    wrappers.forEach((p) => p.replaceWith(document.createTextNode(p.textContent)));
    $("#main").normalize();
    const q = query.trim().toLowerCase();
    let hits = 0;
    $$("section.sec").forEach((sec) => {
      let any = false;
      $$(".blk", sec).forEach((el) => {
        const ok = !q || el.textContent.toLowerCase().includes(q);
        el.classList.toggle("hide", !ok);
        if (ok) { any = true; if (q) hits++; if (q && el.tagName === "DETAILS") el.open = true; }
      });
      sec.classList.toggle("hide", !any);
    });
    $("#empty").classList.toggle("hide", !q || hits > 0);
    if (q) setView("docs");
    if (q) mark(q);
  }
  function mark(q) {
    const re = new RegExp(q.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "gi");
    $$(".blk:not(.hide)").forEach((root) => {
      const w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      const nodes = [];
      while (w.nextNode()) if (re.test(w.currentNode.nodeValue)) nodes.push(w.currentNode), (re.lastIndex = 0);
      nodes.forEach((n) => {
        const text = n.nodeValue || "";
        const frag = document.createDocumentFragment();
        let last = 0;
        re.lastIndex = 0;
        let m;
        while ((m = re.exec(text)) !== null) {
          if (m.index > last) frag.appendChild(document.createTextNode(text.slice(last, m.index)));
          const mk = document.createElement("mark");
          mk.textContent = m[0];
          frag.appendChild(mk);
          last = m.index + m[0].length;
          if (!m[0].length) break;
        }
        if (last < text.length) frag.appendChild(document.createTextNode(text.slice(last)));
        const span = document.createElement("span");
        span.appendChild(frag);
        n.replaceWith(span);
      });
    });
  }

  /* ---- right TOC + nav highlight (scroll spy) ---- */
  let tocSec = null;
  function buildToc() { tocSec = null; spy(); }
  function setToc(id) {
    const s = D.sections.find((x) => x.id === id) || D.sections[0];
    if (tocSec === s.id) return;
    tocSec = s.id;
    const hs = heads(s);
    $("#toc").innerHTML = hs.length ? `<h4>${UI[lang].top}</h4><div class="lst">` + hs.map((b) => `<a href="#${hid(s, b)}" data-h="${hid(s, b)}">${T(b.nav || b.x)}</a>`).join("") + "</div>" : "";
    $$("#nav .grp").forEach((g) => g.classList.toggle("on", g.dataset.s === s.id));
  }
  function spy() {
    const secs = $$("section.sec:not(.hide)");
    const sec = secs.find((x) => x.getBoundingClientRect().bottom > 120) || secs[secs.length - 1];
    if (!sec || document.body.dataset.view !== "docs") return;
    setToc(sec.id);
    const h = $$("h3.blk:not(.hide)", sec).filter((x) => x.getBoundingClientRect().top < 120).pop();
    $$("#toc a, #nav .sub a").forEach((a) => a.classList.toggle("on", !!h && a.dataset.h === h.id));
    const ms = $("#mob-sec");
    if (ms && document.activeElement !== ms) ms.value = h ? h.id : sec.id;
  }
  let ticking = false;
  addEventListener("scroll", () => { if (!ticking) { ticking = true; requestAnimationFrame(() => { ticking = false; spy(); }); } }, { passive: true });

  /* ---- hash routing: #install  #streaming/#streaming-login ... ---- */
  function route() {
    const h = decodeURIComponent(location.hash.slice(1));
    if (!h || h === "home") { if (!query) setView("home"); return; }
    if (h === "mods" || h.startsWith("mods/")) { setView("mods", h.slice(5)); if (!h.slice(5)) scrollTo({ top: 0, behavior: "instant" }); return; }
    setView("docs");
    const el = document.getElementById(h) || document.getElementById(D.sections.map((s) => s.id).find((id) => h === id));
    if (el && !el.closest(".hide")) el.scrollIntoView({ behavior: "instant" });
    spy();
  }

  /* ---- events ---- */
  $("#lang").addEventListener("change", (e) => {
    lang = e.target.value; localStorage.setItem("enginex-docs-lang", lang); render(); route();
  });
  $("#theme").addEventListener("click", () => {
    const t = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
    document.documentElement.dataset.theme = t; localStorage.setItem("enginex-docs-theme", t);
  });
  $("#q").addEventListener("input", (e) => { query = e.target.value; applySearch(); buildToc(); });
  document.addEventListener("keydown", (e) => {
    const typing = /INPUT|TEXTAREA/.test(document.activeElement.tagName);
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") { e.preventDefault(); $("#q").focus(); $("#q").select(); }
    else if (e.key === "/" && !typing) { e.preventDefault(); $("#q").focus(); }
    else if (e.key === "Escape") { $("#lb").classList.remove("on"); if (typing) { $("#q").value = ""; query = ""; applySearch(); $("#q").blur(); } }
  });
  $("#main").addEventListener("click", (e) => {
    const g = e.target.closest("[data-gen]");
    if (g) { gen = g.dataset.gen; render(); return; }
    if (e.target.matches(".shot img")) { $("#lb img").src = e.target.src; $("#lb").classList.add("on"); }
  });
  $("#main").addEventListener("error", (e) => { if (e.target.matches(".shot img")) e.target.closest(".shot").classList.add("broken"); }, true);
  $("#lb").addEventListener("click", () => $("#lb").classList.remove("on"));
  $(".brand").addEventListener("click", goHome);
  $("#tabs").addEventListener("click", (e) => { if (e.target.closest('[data-tab="home"]')) goHome(e); });
  $("#mob-bar").addEventListener("click", (e) => {
    if (e.target.closest('[data-tab="home"]')) goHome(e);
    else if (e.target.closest("#mob-open-nav")) toggleDrawer();
  });
  $("#mob-bar").addEventListener("change", (e) => {
    if (e.target.id === "mob-sec" && e.target.value) location.hash = "#" + e.target.value;
  });
  $(".burger").addEventListener("click", () => toggleDrawer());
  $("#nav-mask").addEventListener("click", () => toggleDrawer(false));
  $("#nav").addEventListener("click", (e) => {
    if (e.target.closest('[data-tab="home"]')) { goHome(e); return; }
    if (e.target.closest("a")) toggleDrawer(false);
  });
  addEventListener("hashchange", route);

  render();
  route();
})();
