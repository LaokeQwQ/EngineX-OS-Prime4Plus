/* EngineX OS website renderer — content lives in content.js */
(function () {
  const D = window.DOCS;
  const UI = {
    s: {
      lang: "s", search: "搜索指南…", docsTitle: "EngineX OS 使用指南",
      model: "机型", board: "板号", type: "安装方式", file: "下载",
      all: "全部", gen1: "一代 · 32 位", gen2: "二代 · 32 位", gen2_64: "二代 · 64 位",
      none: "没有匹配的内容", top: "本页目录", img: "U 盘直刷", bundle: "解锁后刷 .img",
      tHome: "首页", tDocs: "指南", tDl: "下载", tMods: "Mod 社区",
      mMenu: "目录", mJump: "切换页面…", prev: "上一页", next: "下一页",
      searchHits: (n) => `找到 ${n} 条结果`, releases: "更新日志",
    },
    t: {
      lang: "t", search: "搜尋指南…", docsTitle: "EngineX OS 使用指南",
      model: "機型", board: "板號", type: "安裝方式", file: "下載",
      all: "全部", gen1: "一代 · 32 位元", gen2: "二代 · 32 位元", gen2_64: "二代 · 64 位元",
      none: "沒有符合的內容", top: "本頁目錄", img: "隨身碟直刷", bundle: "解鎖後刷 .img",
      tHome: "首頁", tDocs: "指南", tDl: "下載", tMods: "Mod 社群",
      mMenu: "目錄", mJump: "切換頁面…", prev: "上一頁", next: "下一頁",
      searchHits: (n) => `找到 ${n} 筆結果`, releases: "更新紀錄",
    },
    e: {
      lang: "e", search: "Search guide…", docsTitle: "EngineX OS Guide",
      model: "Model", board: "Board", type: "Install", file: "Download",
      all: "All", gen1: "Gen 1 · 32-bit", gen2: "Gen 2 · 32-bit", gen2_64: "Gen 2 · 64-bit",
      none: "Nothing matches", top: "On this page", img: "USB stick", bundle: "Unlock + .img",
      tHome: "Home", tDocs: "Guide", tDl: "Downloads", tMods: "Mod Hub",
      mMenu: "Menu", mJump: "Jump to page…", prev: "Previous", next: "Next",
      searchHits: (n) => `${n} matching results`, releases: "Releases",
    },
  };

  const NOTE_T = {
    s: { info: "提示", warn: "注意", new: "下版预告" },
    t: { info: "提示", warn: "注意", new: "下版預告" },
    e: { info: "NOTE", warn: "WARNING", new: "COMING NEXT" },
  };

  const TITLE = document.title;

  const ALIASES = {
    start: "install",
    "start-downloads": "downloads",
    "start-which": "downloads",
    prolink: "rekordbox",
    "4deck": "views",
    "mods-guide": "webui",
    "dmx-studio": "webui",
    menus: "controls",
    roadmap: "whatsnew",
    "roadmap-next": "whatsnew-next",
  };

  const SHOT_DIR = { s: "zh-CN", t: "zh-TW", e: "en" };
  const SHOT_V = "2026122321";
  const GH = "https://github.com/Cd1s/EngineX-OS";
  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => [...r.querySelectorAll(s)];
  const esc = (x) => String(x).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));

  let lang = pickLang();
  let query = "";
  let gen = "all";
  let activeSec = D.sections[0].id;

  function pickLang() {
    const q = new URLSearchParams(location.search).get("lang");
    const saved = localStorage.getItem("enginex-docs-lang");
    const v = q || saved || navigator.language || "";
    if (["s", "t", "e"].includes(v)) return v;
    if (/zh.*(TW|HK|MO|Hant)/i.test(v)) return "t";
    if (/^zh/i.test(v)) return "s";
    return "e";
  }

  const md = (x) =>
    x.replace(/`([^`]+)`/g, (_, c) => "<code>" + c.replace(/</g, "&lt;").replace(/>/g, "&gt;") + "</code>")
      .replace(/\*\*([^*]+)\*\*/g, "<b>$1</b>")
      .replace(/\*([^*]+)\*/g, "<i>$1</i>");
  const T = (o) => md(typeof o === "string" ? o : o[lang]);
  const plain = (o) => T(o).replace(/<[^>]+>/g, "");
  const hid = (sec, b) => sec.id + "-" + b.id;
  const heads = (sec) => sec.blocks.filter((b) => b.k === "h");
  const shotSrc = (s) => (s.src ? (typeof s.src === "string" ? s.src : s.src[lang]) : `assets/screenshots/${SHOT_DIR[lang]}/${s.name.replace(/^zh:/, "")}?v=${SHOT_V}`);

  function renderShot(s) {
    const src = shotSrc(s);
    const cap = s.cap ? `<figcaption>${T(s.cap)}</figcaption>` : "";
    const alt = s.cap ? plain(s.cap) : "";
    return `<figure class="shot blk"><img loading="lazy" src="${esc(src)}" alt="${esc(alt)}">${cap}</figure>`;
  }

  function block(sec, b) {
    const u = UI[lang];
    switch (b.k) {
      case "h":
        return `<h3 id="${hid(sec, b)}" class="blk">${T(b.x)}</h3>`;
      case "p":
        return `<p class="blk">${T(b.x)}</p>`;
      case "ul":
      case "ol":
        return `<${b.k} class="blk">${b.x.map((i) => `<li>${T(i)}</li>`).join("")}</${b.k}>`;
      case "steps":
        return `<ol class="steps blk">${b.items.map((st, idx) => {
          const pic = st.shot ? renderShot({ name: st.shot, cap: st.cap }) : "";
          const sub = st.d ? `<p>${T(st.d)}</p>` : "";
          return `<li class="step"><span class="step-n">${idx + 1}</span><div class="step-b"><p>${T(st.t)}</p>${sub}${pic}</div></li>`;
        }).join("")}</ol>`;
      case "note": {
        const tone = b.tone || "info";
        const label = (NOTE_T[lang] && NOTE_T[lang][tone]) || NOTE_T.e.info;
        return `<div class="note blk ${b.tone || ""}"><span class="note-t">${label}</span>${T(b.x)}</div>`;
      }
      case "shot":
        return renderShot(b);
      case "rec": // a clip of docs/assets/videos, left out while it does not exist
        return window.EXHome.clip(b.name, T(b.cap), plain(b.cap));
      case "shots":
        return `<div class="shot-grid blk">${b.items.map(renderShot).join("")}</div>`;
      case "table":
        return `<div class="tbl blk"><table><thead><tr>${b.head.map((h) => `<th>${T(h)}</th>`).join("")}</tr></thead><tbody>${b.rows.map((r) => `<tr>${r.map((c) => `<td>${T(c)}</td>`).join("")}</tr>`).join("")}</tbody></table></div>`;
      case "models": {
        const chips = ["all", "gen1", "gen2", "gen2_64"].map((g) => `<button data-gen="${g}" class="${gen === g ? "on" : ""}">${u[g]}</button>`).join("");
        const rows = D.models.filter((m) => gen === "all" || m.gen === gen).map((m) =>
          `<tr><td><b>${esc(m.name)}</b></td><td><code>${m.board}</code></td><td><span class="tag ${m.gen}">${m.gen === "gen1" ? u.img : u.bundle}</span></td><td><a class="dl" href="${m.url}">${esc(m.file)}</a></td></tr>`
        ).join("");
        return `<div class="blk"><div class="chips">${chips}</div><div class="tbl models"><table><thead><tr><th>${u.model}</th><th>${u.board}</th><th>${u.type}</th><th>${u.file}</th></tr></thead><tbody>${rows}</tbody></table></div></div>`;
      }
      case "installers":
        return `<div class="insts blk">${D.installers.map((i) => `<a href="${i.url}"><b>${esc(i.name)}</b><small>${esc(i.file)}</small></a>`).join("")}</div>`;
      case "support": // Ko-fi, WeChat and Binance in one line
        return window.EXHome.supportLine(lang);
      case "faq":
        return b.items.map((i) => `<details class="qa blk"><summary>${T(i.q)}</summary><div class="a">${T(i.a)}</div></details>`).join("");
    }
    return "";
  }

  function home() {
    const u = UI[lang];
    $("#give").innerHTML = window.EXHome.supportTab(lang);
    $("#tabs").innerHTML = `<a href="#" data-tab="home">${u.tHome}</a><a href="#install" data-tab="docs">${u.tDocs}</a><a href="#downloads" data-tab="dl">${u.tDl}</a><a href="#mods" data-tab="mods">${u.tMods}</a>`;
    window.EXHome.render(lang);
  }

  function renderMain() {
    const u = UI[lang];
    const q = query.trim().toLowerCase();
    if (q) {
      let hits = 0;
      const html = D.sections.map((s) => {
        const inner = s.blocks.map((b) => block(s, b)).join("");
        return `<section class="sec" id="${s.id}"><h2>${T(s.title)}</h2>${inner}</section>`;
      }).join("");
      $("#main").innerHTML = `<div class="search-banner" id="search-banner"></div>${html}<div class="empty hide" id="empty">${u.none}</div>`;
      $$("section.sec").forEach((sec) => {
        let any = false;
        $$(".blk", sec).forEach((el) => {
          const ok = el.textContent.toLowerCase().includes(q);
          el.classList.toggle("hide", !ok);
          if (ok) { any = true; hits++; if (el.tagName === "DETAILS") el.open = true; }
        });
        sec.classList.toggle("hide", !any);
      });
      $("#search-banner").textContent = u.searchHits(hits);
      $("#empty").classList.toggle("hide", hits > 0);
      mark(q);
      $("#toc").innerHTML = "";
      return;
    }

    const idx = Math.max(0, D.sections.findIndex((s) => s.id === activeSec));
    const sec = D.sections[idx];
    const prev = D.sections[idx - 1];
    const next = D.sections[idx + 1];
    const pager = `<nav class="pager" aria-label="Pagination">${
      prev ? `<a class="prev" href="#${prev.id}"><small>← ${u.prev}</small><b>${T(prev.nav || prev.title)}</b></a>` : ""
    }${
      next ? `<a class="next" href="#${next.id}"><small>${u.next} →</small><b>${T(next.nav || next.title)}</b></a>` : ""
    }</nav>`;
    $("#main").innerHTML = `<section class="sec" id="${sec.id}"><h2>${T(sec.title)}</h2>${sec.blocks.map((b) => block(sec, b)).join("")}</section>${pager}`;
    updateToc(sec);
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

  function updateToc(sec) {
    const hs = heads(sec);
    $("#toc").innerHTML = hs.length
      ? `<h4>${UI[lang].top}</h4><div class="lst">${hs.map((b) => `<a href="#${hid(sec, b)}" data-h="${hid(sec, b)}">${T(b.nav || b.x)}</a>`).join("")}</div>`
      : "";
    $$("#nav .grp").forEach((g) => g.classList.toggle("on", g.dataset.s === sec.id));
    const ms = $("#mob-sec");
    if (ms && document.activeElement !== ms) ms.value = sec.id;
  }

  function spy() {
    if (document.body.dataset.view !== "docs" || query.trim()) return;
    const sec = D.sections.find((s) => s.id === activeSec);
    if (!sec) return;
    const h = $$("h3.blk", $("#main")).filter((x) => x.getBoundingClientRect().top < 120).pop();
    $$("#toc a, #nav .sub a").forEach((a) => a.classList.toggle("on", !!h && a.dataset.h === h.id));
    const ms = $("#mob-sec");
    if (ms && document.activeElement !== ms) ms.value = h ? h.id : sec.id;
  }

  function setView(v, sub) {
    document.body.dataset.view = v;
    if (v !== "mods") $$("dialog[open]").forEach((d) => d.close());
    document.title =
      v === "home" ? TITLE
      : v === "mods" ? UI[lang].tMods + " · EngineX OS"
      : plain(D.sections.find((s) => s.id === activeSec)?.title || UI[lang].docsTitle) + " · EngineX OS";
    if (v === "mods" && window.EXMods) window.EXMods.render(lang, sub);
    const activeTab = v === "home" ? "home" : v === "mods" ? "mods" : activeSec === "downloads" ? "dl" : "docs";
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
    if (query) { query = ""; $("#q").value = ""; }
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
    $("#ver").textContent = "v" + D.version;
    const tabLinks = `<a href="#" data-tab="home">${u.tHome}</a><a href="#install" data-tab="docs">${u.tDocs}</a><a href="#downloads" data-tab="dl">${u.tDl}</a><a href="#mods" data-tab="mods">${u.tMods}</a>`;
    const give = window.EXHome.supportTab(lang);
    window.EXGive.words(lang);
    $("#nav").innerHTML = `<div class="nav-tabs">${tabLinks}</div>` +
      D.sections.map((s) =>
        `<div class="grp" data-s="${s.id}"><a href="#${s.id}">${T(s.nav || s.title)}</a><div class="sub">${heads(s).map((b) => `<a href="#${hid(s, b)}" data-h="${hid(s, b)}">${T(b.nav || b.x)}</a>`).join("")}</div></div>`
      ).join("");
    $("#mob-bar").innerHTML = `<div class="mob-tabs">${tabLinks}${give}</div><div class="mob-doc-nav"><button type="button" class="mob-menu-btn" id="mob-open-nav"><svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M4 6h16M4 12h16M4 18h16"/></svg><span>${u.mMenu}</span></button><select id="mob-sec" aria-label="${u.mJump}">${D.sections.map((s) => `<optgroup label="${esc(plain(s.nav || s.title))}"><option value="${s.id}">${esc(plain(s.nav || s.title))}</option>${heads(s).map((b) => `<option value="${hid(s, b)}">  · ${esc(plain(b.nav || b.x))}</option>`).join("")}</optgroup>`).join("")}</select></div>`;
    renderMain();
  }

  function resolveHash(raw) {
    const h = ALIASES[raw] || raw;
    for (const s of D.sections) {
      if (h === s.id) return { secId: s.id, anchor: "" };
      if (h.startsWith(s.id + "-")) return { secId: s.id, anchor: h };
    }
    return { secId: D.sections[0].id, anchor: "" };
  }

  function route() {
    const raw = decodeURIComponent(location.hash.slice(1));
    if (!raw || raw === "home") {
      if (!query.trim()) setView("home");
      return;
    }
    const give = /^support(?:\/(\w+))?$/.exec(raw); // the links on GitHub: the support section with its panel open, #support/wechat with the code for WeChat
    if (raw.startsWith("h-") || give) { // a part of the home page
      if (query) { query = ""; $("#q").value = ""; }
      const here = document.body.dataset.view === "home"; // glide inside the page, jump when coming from elsewhere
      setView("home");
      const el = document.getElementById(give ? "h-support" : raw);
      if (el) el.scrollIntoView({ behavior: here ? "auto" : "instant" });
      if (give) window.EXGive.open(give[1]);
      return;
    }
    if (raw === "mods" || raw.startsWith("mods/")) {
      setView("mods", raw.slice(5));
      if (!raw.slice(5)) scrollTo({ top: 0, behavior: "instant" });
      return;
    }
    const { secId, anchor } = resolveHash(raw);
    activeSec = secId;
    if (query) { query = ""; $("#q").value = ""; }
    renderMain();
    setView("docs");
    if (anchor) {
      const el = document.getElementById(anchor);
      if (el) el.scrollIntoView({ behavior: "instant" });
    } else {
      scrollTo({ top: 0, behavior: "instant" });
    }
    spy();
  }

  let ticking = false;
  addEventListener("scroll", () => {
    if (!ticking) { ticking = true; requestAnimationFrame(() => { ticking = false; spy(); }); }
  }, { passive: true });

  $("#lang").addEventListener("change", (e) => {
    lang = e.target.value; localStorage.setItem("enginex-docs-lang", lang); render(); route();
  });
  $("#theme").addEventListener("click", () => {
    const t = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
    document.documentElement.dataset.theme = t; localStorage.setItem("enginex-docs-theme", t);
  });
  $("#q").addEventListener("input", (e) => {
    query = e.target.value;
    renderMain();
    if (query.trim()) setView("docs");
    else route();
  });
  document.addEventListener("keydown", (e) => {
    const typing = /INPUT|TEXTAREA/.test(document.activeElement.tagName);
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") { e.preventDefault(); $("#q").focus(); $("#q").select(); }
    else if (e.key === "/" && !typing) { e.preventDefault(); $("#q").focus(); }
    else if (e.key === "Escape") {
      closeBox();
      if (typing) { $("#q").value = ""; query = ""; $("#q").blur(); route(); }
    }
  });
  $("#main").addEventListener("click", (e) => {
    const g = e.target.closest("[data-gen]");
    if (g) { gen = g.dataset.gen; renderMain(); return; }
    if (e.target.matches(".shot img")) { $("#lb img").src = e.target.src; $("#lb").className = "on"; }
  });
  $("#main").addEventListener("error", (e) => { if (e.target.matches(".shot img")) e.target.closest(".shot").classList.add("broken"); }, true);
  function closeBox() { $("#lb").className = ""; $("#lb video").pause(); }
  $("#lb").addEventListener("click", (e) => { if (!e.target.matches("video")) closeBox(); });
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
