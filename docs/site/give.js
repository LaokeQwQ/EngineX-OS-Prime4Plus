/* Support without leaving the page: a panel with Ko-fi's own form, the WeChat code and the Binance ID, and the button that floats at the bottom left.
   All words come from intro.js. Nothing of Ko-fi is loaded before somebody opens the panel. Its page stays one tap away: a browser may keep it out of a frame.
   At times Ko-fi puts a security check in front of its whole site. A browser refuses to show that check inside another page ("refused to connect"), and a page is
   not told so. A small picture of Ko-fi's, asked for anew, meets the same check: the form goes in here only when it comes, or else a button opens Ko-fi's own window. */
(function () {
  const G = window.ENGINEX_INTRO.support.give, P = G.panel, WAYS = G.ways, sign = window.EXHome.sign;
  const way = Object.fromEntries(WAYS.map((w) => [w.id, w]));
  const FORM = `${way.kofi.href}/?hidefeed=true&widget=true&embed=true&preview=true`;
  const SMALL = "https://ko-fi.com/img/githubbutton_sm.svg"; // the picture; were it gone one day, the button is there instead of the form
  const can = typeof HTMLDialogElement === "function"; // an old browser follows the links instead
  const $ = (s, r = box) => r.querySelector(s);
  let lang = "e", tab = "kofi", form = null, asked = null, box = null, fab = null;
  const say = (o) => (typeof o === "string" ? o : o[lang]);

  if (can) {
    fab = document.createElement("button");
    fab.type = "button"; fab.className = "give-fab"; fab.dataset.give = "kofi";
    fab.innerHTML = `${sign("kofi")}<span></span>`;
    box = document.createElement("dialog");
    box.className = "give-box";
    box.innerHTML = `<div class="gb">
      <div class="gb-top"><h2 id="gb-name"></h2><button type="button" class="icon-btn" data-gb="close"><svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6 6 18"/></svg></button></div>
      <div class="gb-tabs" role="tablist" aria-labelledby="gb-name">${WAYS.map((w) => `<button type="button" role="tab" class="${w.id}" id="gb-t-${w.id}" aria-controls="gb-p-${w.id}" data-gb="${w.id}">${sign(w.id)}<span></span></button>`).join("")}</div>
      <div class="gb-body">
        <div role="tabpanel" id="gb-p-kofi" aria-labelledby="gb-t-kofi" class="gb-form"><p class="gb-wait"><i></i><i></i><i></i><i></i><i></i><span></span></p>
          <div class="gb-check" hidden>${sign("kofi")}<p></p><a class="btn gold" target="_blank" rel="noopener"></a></div></div>
        <div role="tabpanel" id="gb-p-wechat" aria-labelledby="gb-t-wechat" class="gb-code"><span class="gb-q"><img src="" alt="" width="260" height="260"></span><p></p></div>
        <div role="tabpanel" id="gb-p-binance" aria-labelledby="gb-t-binance" class="gb-code"><span class="gb-q"><img src="" alt="" width="260" height="260"></span><p></p>
          <button type="button" class="gb-id" data-gb="copy"><code></code><span></span></button><a class="more" target="_blank" rel="noopener"></a></div>
      </div>
      <p class="gb-foot"><span></span> <a target="_blank" rel="noopener"></a></p></div>`;
    document.body.append(fab, box);
    box.setAttribute("aria-labelledby", "gb-name");
  }

  function words(l) { // the form stays as it is: whatever somebody has typed there is not lost by another language or tab
    lang = l;
    if (!can) return;
    $("span", fab).textContent = say(G.title); fab.setAttribute("aria-label", say(G.title));
    $("#gb-name").textContent = say(G.title);
    $("[data-gb=close]").setAttribute("aria-label", say(P.close)); $("[data-gb=close]").title = say(P.close);
    for (const w of WAYS) $(`#gb-t-${w.id} span`).textContent = say(w.short || w.t);
    $(".gb-wait span").textContent = say(P.wait);
    $(".gb-check p").textContent = say(P.check); $(".gb-check a").textContent = say(P.window); $(".gb-check a").href = way.kofi.href;
    $("#gb-p-wechat p").textContent = say(P.wechat);
    $("#gb-p-binance p").textContent = say(P.binance);
    $(".gb-id code").textContent = way.binance.id_text;
    $(".gb-id span").textContent = say(P.copy);
    $("#gb-p-binance .more").textContent = say(P.binance_open); $("#gb-p-binance .more").href = way.binance.href;
    $(".gb-foot span").textContent = say(P.fine); $(".gb-foot a").textContent = say(P.page); $(".gb-foot a").href = way.kofi.href;
    for (const id of ["wechat", "binance"]) $(`#gb-p-${id} img`).alt = say(way[id].t);
  }

  function show(id) {
    tab = way[id] ? id : "kofi";
    for (const w of WAYS) {
      const on = w.id === tab, t = $(`#gb-t-${w.id}`);
      t.setAttribute("aria-selected", on); t.tabIndex = on ? 0 : -1;
      $(`#gb-p-${w.id}`).hidden = !on;
    }
    foot();
    const img = $(`#gb-p-${tab} img`);
    if (img && !img.getAttribute("src")) img.src = window.EXHome.codeSrc(way[tab]);
    if (tab === "kofi" && !form) ask();
  }
  function foot() { // its link says the same as the button of the check
    $(".gb-foot").hidden = tab !== "kofi"; $(".gb-foot a").hidden = !$(".gb-check").hidden;
  }
  function ask() { // again each time the panel is opened: a check may be over by then
    if (asked) return;
    const img = asked = new Image();
    const end = (comes) => {
      if (asked !== img) return;
      clearTimeout(late); asked = null;
      $(".gb-check").hidden = comes; foot();
      if (comes) fill();
    };
    const late = setTimeout(() => end(false), 6000);
    img.onload = () => end(true); img.onerror = () => end(false);
    img.src = `${SMALL}?${Date.now()}`;
  }
  function fill() {
    form = document.createElement("iframe");
    form.title = say(P.form); form.allow = "payment *";
    form.addEventListener("load", () => $("#gb-p-kofi").classList.add("here"));
    form.src = FORM;
    $("#gb-p-kofi").append(form);
  }

  function open(id) {
    if (!can) return false;
    show(id);
    if (!box.open) {
      const root = document.documentElement; // the page behind stands still, and does not get wider by its scroll bar
      root.style.setProperty("--bar", innerWidth - root.clientWidth + "px"); root.classList.add("held");
      box.classList.remove("out"); box.showModal();
    }
    return true;
  }
  function close() {
    if (!box.open || box.classList.contains("out")) return;
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) { box.close(); closed(); return; }
    box.classList.add("out");
    setTimeout(() => { box.close(); closed(); }, 170);
  }
  function closed() { // also called by the browser, which may close a dialog without asking
    if (box.open) return;
    box.classList.remove("out"); document.documentElement.classList.remove("held");
    if (/^#support\b/.test(location.hash)) history.replaceState(null, "", location.pathname + location.search + "#h-support"); // a page loaded again stays closed
  }

  if (can) {
    box.addEventListener("cancel", (e) => { e.preventDefault(); close(); });
    box.addEventListener("close", closed);
    box.addEventListener("click", (e) => {
      if (e.target === box) { close(); return; } // beside the panel
      const own = e.target.closest(".gb-check a");
      if (own && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey && matchMedia("(pointer: fine)").matches) { // a phone opens a page as ever
        const w = Math.min(480, screen.availWidth), h = Math.min(860, screen.availHeight - 60);
        const small = window.open(own.href, "enginex-kofi", `popup,width=${w},height=${h},left=${Math.round(screenX + (outerWidth - w) / 2)},top=${Math.round(screenY + Math.max(0, outerHeight - h) / 2)}`);
        if (small) { small.opener = null; small.focus(); e.preventDefault(); } // refused: the link opens a page
        return;
      }
      const b = e.target.closest("[data-gb]"), what = b && b.dataset.gb;
      if (what === "close") close();
      else if (what === "copy") {
        navigator.clipboard?.writeText(way.binance.id_text).then(() => { $(".gb-id span").textContent = say(P.copied); setTimeout(() => { $(".gb-id span").textContent = say(P.copy); }, 1800); }, () => {});
      } else if (what) show(what);
    });
    $(".gb-tabs").addEventListener("keydown", (e) => {
      const step = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
      if (!step) return;
      const i = WAYS.findIndex((w) => w.id === tab), next = WAYS[(i + step + WAYS.length) % WAYS.length].id;
      show(next); $(`#gb-t-${next}`).focus();
    });
  }

  // Every link that says data-give opens the panel. With a key held down, with the middle button or in an old browser it is the link it looks like.
  document.addEventListener("click", (e) => {
    const a = e.target.closest("[data-give]");
    if (!a || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    if (a.dataset.give === "binance" && matchMedia("(pointer: coarse)").matches) return; // a phone opens the Binance app
    if (open(a.dataset.give)) e.preventDefault();
  });

  // The floating button is round while somebody reads, and gone where the page itself offers the same. On a phone it goes on the way down and comes back on the way up.
  let tick = 0, was = 0;
  function place() {
    tick = 0;
    fab.classList.toggle("small", scrollY > 240);
    if (Math.abs(scrollY - was) > 6) { fab.classList.toggle("down", scrollY > was && scrollY > 240); was = scrollY; }
    const seen = [...document.querySelectorAll("#h-support,.give-line")].some((x) => { const r = x.getBoundingClientRect(); return r.height && r.top < innerHeight - 60 && r.bottom > 60; });
    fab.classList.toggle("off", seen);
  }
  const later = () => { if (!tick) tick = requestAnimationFrame(place); };
  if (can) { addEventListener("scroll", later, { passive: true }); addEventListener("resize", later); addEventListener("hashchange", later); }

  window.EXGive = { words: (l) => { words(l); if (can) later(); }, open };
})();
