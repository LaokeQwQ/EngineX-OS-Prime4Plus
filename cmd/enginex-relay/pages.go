package main

import (
	"html/template"
	"log"
	"net/http"
)

type langLink struct {
	Code   string
	Label  string
	Href   string
	Active bool
}

type pageData struct {
	Lang                    string
	LangLinks               []langLink
	Title, Message, Error   string
	Token, Provider, UserID string
	Done                    bool
	// Spotify
	ClientID, HTTPSRedirect, AuthHTTPS, AuthLoopback string
	Auto                                             bool
	// panel
	Backend   string
	TunnelURL string
	Decks     []deckView
	Stems     stemsStatus
}

func renderPage(w http.ResponseWriter, r *http.Request, code int, name string, d pageData) {
	if d.Lang == "" {
		d.Lang = requestLang(r)
	}
	d.LangLinks = make([]langLink, 0, len(supportedLangs))
	for _, opt := range supportedLangs {
		d.LangLinks = append(d.LangLinks, langLink{
			Code:   opt.Code,
			Label:  opt.Label,
			Href:   langSwitchHref(r, opt.Code),
			Active: opt.Code == d.Lang,
		})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(code)
	if err := pages.ExecuteTemplate(w, name, d); err != nil {
		log.Printf("template %s: %v", name, err)
	}
}

var pageFuncs = template.FuncMap{
	"T": func(lang, key string, args ...any) string {
		return tr(lang, key, args...)
	},
	"TH": func(lang, key string, args ...any) template.HTML {
		return template.HTML(tr(lang, key, args...))
	},
}

var pages = template.Must(template.New("").Funcs(pageFuncs).Parse(`
{{define "head"}}<!doctype html><html lang="{{.Lang}}"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<meta name="color-scheme" content="dark"><title>{{.Title}}</title>
<style>
:root{--bg:#0d0f14;--card:#171a22;--line:#262a35;--fg:#e8eaf0;--mute:#8b91a1;--acc:#1ed760;--dz:#a238ff;--err:#ff5d6c}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:16px/1.55 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"PingFang SC","Noto Sans CJK SC",sans-serif;padding:max(20px,env(safe-area-inset-top)) 16px 40px}
.wrap{max-width:520px;margin:0 auto}.wide{max-width:860px}
.topbar{display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap;margin-bottom:10px}
.brand{display:inline-flex;align-items:center;gap:6px;font-size:12px;font-weight:700;letter-spacing:.02em;color:#9ff0bf;background:#10251a;border:1px solid #1f5a37;border-radius:999px;padding:3px 10px}
.langs{display:inline-flex;gap:6px;flex-wrap:wrap}
.langs a{font-size:12px;color:var(--mute);text-decoration:none;border:1px solid var(--line);border-radius:999px;padding:2px 9px}
.langs a.active{color:var(--fg);border-color:#4b5263;background:var(--card);font-weight:600}
h1{font-size:22px;margin:8px 0 4px}h2{font-size:17px;margin:0 0 10px}.sub{color:var(--mute);font-size:14px;margin:0 0 14px}
.trust{color:var(--mute);font-size:13px;margin:0 0 14px}
.card{background:var(--card);border:1px solid var(--line);border-radius:16px;padding:18px;margin:14px 0}
label{display:block;font-weight:600;margin:4px 0 6px}.hint{color:var(--mute);font-size:13px;margin:6px 0 0}
input,textarea{width:100%;background:#0f1218;border:1px solid var(--line);border-radius:12px;color:var(--fg);padding:13px 14px;font-size:16px;font-family:inherit}
textarea{min-height:84px;resize:vertical;word-break:break-all}input:focus,textarea:focus{outline:none;border-color:#4b5263}
.btn{display:block;width:100%;text-align:center;border:0;border-radius:999px;padding:15px 18px;font-size:17px;font-weight:700;cursor:pointer;text-decoration:none;margin-top:14px}
.green{background:var(--acc);color:#04130a}.purple{background:var(--dz);color:#fff}.ghost{background:transparent;color:var(--fg);border:1px solid var(--line)}
.small{display:inline-block;width:auto;padding:9px 14px;font-size:14px;margin:8px 8px 0 0}
.err{background:#2a1418;border:1px solid #5a2630;color:#ffc2c8;border-radius:12px;padding:12px 14px;margin:12px 0}
.ok{background:#10251a;border:1px solid #1f5a37;color:#b9f5cf;border-radius:12px;padding:12px 14px;margin:12px 0}
.big{font-size:64px;text-align:center;margin:30px 0 0}.center{text-align:center}
code,.mono{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:13px;word-break:break-all}
.copy{background:#0f1218;border:1px dashed var(--line);border-radius:10px;padding:10px;margin-top:8px;user-select:all}
details summary{cursor:pointer;color:var(--mute)}.or{color:var(--mute);text-align:center;margin:10px 0;font-size:13px}
table{width:100%;border-collapse:collapse;font-size:13px}td,th{border-bottom:1px solid var(--line);padding:6px 4px;text-align:left;vertical-align:top}
.kv{display:grid;grid-template-columns:auto 1fr;gap:6px 14px;font-size:14px}.kv b{color:var(--mute);font-weight:500}
.badge{display:inline-block;border-radius:999px;padding:1px 8px;font-size:12px;background:#262a35}.warn{background:#4a3410;color:#ffd58a}.good{background:#103a22;color:#9ff0bf}
</style></head><body>{{end}}

{{define "topbar"}}<div class="topbar"><span class="brand">EngineX OS · {{T .Lang "brand.badge"}}</span><nav class="langs" aria-label="Language">{{range .LangLinks}}<a href="{{.Href}}"{{if .Active}} class="active"{{end}}>{{.Label}}</a>{{end}}</nav></div>{{end}}

{{define "errorPage"}}{{template "head" .}}<div class="wrap">{{template "topbar" .}}<div class="big">⚠️</div><h1 class="center">{{.Title}}</h1><p class="sub center">{{.Message}}</p></div></body></html>{{end}}

{{define "donePage"}}{{template "head" .}}<div class="wrap">{{template "topbar" .}}<div class="big">✅</div>
<h1 class="center">{{T .Lang "done.heading"}}</h1><p class="sub center">{{if eq .Provider "deezer"}}{{T .Lang "done.deezerHint"}}<br>{{end}}{{T .Lang "done.body"}}</p></div></body></html>{{end}}

{{define "soundcloudPage"}}{{template "head" .}}<div class="wrap">{{template "topbar" .}}
<h1>{{T .Lang "sc.title"}}</h1><p class="sub">{{T .Lang "sub.qr"}}</p><p class="trust">{{T .Lang "brand.trust"}}</p>
{{if .Done}}<div class="ok">{{T .Lang "sc.done"}}</div>{{end}}
{{if .Error}}<div class="err">{{.Error}}</div>{{end}}
{{if .AuthLoopback}}<div class="card"><h2>{{T .Lang "sc.m1"}}</h2>
<a class="btn green" href="{{.AuthLoopback}}">{{T .Lang "sc.authBtn"}}</a>
<p class="hint">{{T .Lang "sc.authHint"}}</p>
<form method="post" id="scLogin">
<input id="callback" name="callback" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="http://127.0.0.1:8765/callback?code=...">
<button class="btn ghost" type="button" onclick="navigator.clipboard.readText().then(function(t){document.getElementById('callback').value=t.trim();document.getElementById('scLogin').submit()}).catch(function(){document.getElementById('callback').focus()})">{{T .Lang "sc.pasteClip"}}</button>
<button class="btn ghost" type="submit">{{T .Lang "sc.pasteSubmit"}}</button>
</form></div>{{end}}
<form method="post" class="card"><h2>{{T .Lang "sc.m2"}}</h2>
<label for="user">{{T .Lang "sc.userLabel"}}</label>
<input id="user" name="user" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="{{T .Lang "sc.userPh"}}">
<p class="hint">{{T .Lang "sc.userHint"}}</p>
<label for="clientId">{{T .Lang "sc.cidLabel"}}</label>
<input id="clientId" name="clientId" autocomplete="off" autocapitalize="off" spellcheck="false">
<label for="clientSecret">{{T .Lang "sc.csecLabel"}}</label>
<input id="clientSecret" name="clientSecret" type="password" autocomplete="off" autocapitalize="off" spellcheck="false">
<label for="token">{{T .Lang "sc.tokLabel"}}</label>
<input id="token" name="token" type="password" autocomplete="off" autocapitalize="off" spellcheck="false">
<p class="hint">{{T .Lang "sc.apiNote"}}</p>
<button class="btn purple" type="submit">{{T .Lang "sc.submit"}}</button>
</form></div></body></html>{{end}}

{{define "beatportPage"}}{{template "head" .}}<div class="wrap">{{template "topbar" .}}
<h1>{{T .Lang "bp.title"}}</h1><p class="sub">{{T .Lang "sub.qr"}}</p><p class="trust">{{T .Lang "brand.trust"}}</p>
{{if .Done}}<div class="ok">{{T .Lang "bp.done"}}</div>{{end}}
{{if .Error}}<div class="err">{{.Error}}</div>{{end}}
<form class="card" method="post" action="/m/beatport?t={{.Token}}&amp;lang={{.Lang}}">
<label for="bp-user">{{T .Lang "bp.user"}}</label>
<input id="bp-user" name="user" autocomplete="username" autocapitalize="off" spellcheck="false" placeholder="{{T .Lang "bp.userPh"}}">
<label for="bp-pass" style="margin-top:12px">{{T .Lang "bp.pass"}}</label>
<input id="bp-pass" name="password" type="password" autocomplete="current-password">
<p class="hint">{{T .Lang "bp.hint"}}</p>
<details style="margin-top:12px"><summary>{{T .Lang "bp.pasteSummary"}}</summary>
<textarea name="token" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="{{T .Lang "bp.tokenPh"}}"></textarea></details>
<button class="btn green">{{T .Lang "bp.submit"}}</button>
</form></div></body></html>{{end}}

{{define "deezerPage"}}{{template "head" .}}<div class="wrap">{{template "topbar" .}}
<h1>{{T .Lang "dz.title"}}</h1><p class="sub">{{T .Lang "sub.qr"}}</p><p class="trust">{{T .Lang "brand.trust"}}</p>
{{if .Done}}<div class="ok">{{T .Lang "dz.done"}}</div>{{end}}
{{if .Error}}<div class="err">{{.Error}}</div>{{end}}
<div class="card">
<h2>{{T .Lang "dz.m1"}}</h2>
<p class="hint">{{T .Lang "dz.m1Hint"}}</p>
<button id="dz-start" class="btn purple" type="button">{{T .Lang "dz.start"}}</button>
<p id="dz-status" class="hint" role="status" aria-live="polite"></p>
<div id="dz-window" hidden>
<img id="dz-frame" width="390" height="680" draggable="false" alt="{{T .Lang "dz.frameAlt"}}" style="display:block;width:100%;max-width:390px;height:auto;margin:12px auto;touch-action:none;user-select:none">
<p class="hint">{{T .Lang "dz.frameHint"}}</p>
<button class="btn ghost small" type="button" data-dz-wheel="-420">{{T .Lang "dz.scrollUp"}}</button>
<button class="btn ghost small" type="button" data-dz-wheel="420">{{T .Lang "dz.scrollDown"}}</button>
<label for="dz-text">{{T .Lang "dz.inputLabel"}}</label>
<input id="dz-text" type="password" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="{{T .Lang "dz.inputPh"}}">
<button id="dz-fill" class="btn ghost" type="button">{{T .Lang "dz.fill"}}</button>
<button class="btn ghost small" type="button" data-dz-key="Enter">{{T .Lang "dz.enter"}}</button>
<button class="btn ghost small" type="button" data-dz-key="Tab">{{T .Lang "dz.tab"}}</button>
<button class="btn ghost small" type="button" data-dz-key="Backspace">{{T .Lang "dz.backspace"}}</button>
<button id="dz-stop" class="btn ghost" type="button">{{T .Lang "dz.stop"}}</button>
</div></div>
<script>
(()=>{
 const token={{.Token}}, lang={{.Lang}}, base='/m/deezer', query='?t='+encodeURIComponent(token)+'&lang='+encodeURIComponent(lang);
 const i18n={done:{{T .Lang "dz.jsDone"}},unavail:{{T .Lang "dz.jsUnavail"}},frameErr:{{T .Lang "dz.jsFrameErr"}},prompt:{{T .Lang "dz.jsPrompt"}},stopped:{{T .Lang "dz.jsStopped"}},starting:{{T .Lang "dz.jsStarting"}}};
 const start=document.getElementById('dz-start'), win=document.getElementById('dz-window'), img=document.getElementById('dz-frame'), status=document.getElementById('dz-status'), input=document.getElementById('dz-text');
 let active=false, timer, blobURL, chain=Promise.resolve();
 function queue(fn){const p=chain.then(fn);chain=p.catch(()=>{});return p;}
 function clearImage(){if(blobURL){URL.revokeObjectURL(blobURL);blobURL=null;}img.removeAttribute('src');}
 function stopped(message){active=false;clearTimeout(timer);win.hidden=true;start.disabled=false;input.value='';clearImage();status.textContent=message;}
 function done(){stopped(i18n.done);location.replace(base+query);}
 async function response(r){const j=await r.json();if(!r.ok||!j.ok)throw new Error(j.error||i18n.unavail);if(j.status==='done'){done();return false;}return true;}
 async function frame(){
  if(!active)return;
  const r=await fetch(base+'/frame'+query+'&poll=1',{cache:'no-store',signal:AbortSignal.timeout(30000)});
  if(!(r.headers.get('Content-Type')||'').startsWith('image/jpeg')){await response(r);return;}
  if(!r.ok)throw new Error(i18n.frameErr);
  const blob=await r.blob();if(!active)return;
  const next=URL.createObjectURL(blob), old=blobURL;blobURL=next;img.src=next;if(old)URL.revokeObjectURL(old);
  status.textContent=i18n.prompt;
 }
 function schedule(){clearTimeout(timer);if(active)timer=setTimeout(()=>queue(async()=>{try{await frame();schedule();}catch(e){stopped(e.message);}}),1000);}
 function act(action){
  clearTimeout(timer);
  return queue(async()=>{
   if(!active&&action.type!=='start')return;
   try{
    const r=await fetch(base+'/act'+query,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(action),signal:AbortSignal.timeout(30000)});
    if(!await response(r))return;
    if(action.type==='stop'){stopped(i18n.stopped);return;}
    active=true;win.hidden=false;start.disabled=true;
    await frame();schedule();
   }catch(e){stopped(e.message);}
  });
 }
 start.onclick=()=>{start.disabled=true;status.textContent=i18n.starting;act({type:'start'});};
 document.getElementById('dz-stop').onclick=()=>act({type:'stop'});
 document.getElementById('dz-fill').onclick=()=>{const text=input.value;input.value='';if(text)act({type:'text',text});};
 document.querySelectorAll('[data-dz-key]').forEach(b=>b.onclick=()=>act({type:'key',key:b.dataset.dzKey}));
 document.querySelectorAll('[data-dz-wheel]').forEach(b=>b.onclick=()=>act({type:'wheel',dy:Number(b.dataset.dzWheel)}));
 let pointer;
 img.onpointerdown=e=>{if(!active)return;e.preventDefault();pointer={x:e.clientX,y:e.clientY,id:e.pointerId};img.setPointerCapture(e.pointerId);};
 img.onpointercancel=()=>{pointer=null;};
 img.onpointerup=e=>{
  if(!pointer||pointer.id!==e.pointerId)return;e.preventDefault();const p=pointer;pointer=null;
  const dy=p.y-e.clientY;
  if(Math.abs(dy)>15){act({type:'wheel',dy:Math.max(-1500,Math.min(1500,dy*2))});return;}
  const r=img.getBoundingClientRect(),x=(e.clientX-r.left)*390/r.width,y=(e.clientY-r.top)*680/r.height;
  if(x>=0&&x<390&&y>=0&&y<680)act({type:'click',x,y});
 };
 img.addEventListener('wheel',e=>{e.preventDefault();if(e.deltaY)act({type:'wheel',dy:Math.max(-1500,Math.min(1500,e.deltaY))});},{passive:false});
 // Pausing polling while hidden does not refresh the server idle deadline.
 document.addEventListener('visibilitychange',()=>{if(document.hidden)clearTimeout(timer);else schedule();});
 window.addEventListener('pagehide',()=>{clearTimeout(timer);input.value='';clearImage();if(active)fetch(base+'/act'+query,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({type:'stop'}),keepalive:true}).catch(()=>{});});
})();
</script>
<form method="post" class="card">
<h2>{{T .Lang "dz.m2"}}</h2>
<label for="user">{{T .Lang "dz.userLabel"}}</label>
<input id="user" name="user" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="{{T .Lang "dz.userPh"}}">
<p class="hint">{{T .Lang "dz.userHint"}}{{if .UserID}} {{T .Lang "dz.curUID"}} <code>{{.UserID}}</code>{{end}}</p>
<div class="or">{{T .Lang "dz.or"}}</div>
<label for="arl">{{T .Lang "dz.arlLabel"}}</label>
<textarea id="arl" name="arl" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="{{T .Lang "dz.arlPh"}}"></textarea>
<p class="hint">{{TH .Lang "dz.arlHint"}}</p>
<button class="btn purple" type="submit">{{T .Lang "dz.submit"}}</button>
</form></div></body></html>{{end}}

{{define "spotifyPage"}}{{template "head" .}}<div class="wrap">{{template "topbar" .}}
<h1>{{T .Lang "sp.title"}}</h1><p class="sub">{{T .Lang "sub.qr"}}</p><p class="trust">{{T .Lang "brand.trust"}}</p>
{{if .Done}}<div class="ok">{{T .Lang "sp.done"}}</div>{{end}}
{{if .Error}}<div class="err">{{.Error}}</div>{{end}}
{{if .Auto}}
<div class="card"><a class="btn green" href="{{.AuthHTTPS}}">{{T .Lang "sp.authBtn"}}</a>
<p class="hint">{{T .Lang "sp.authHint"}}</p></div>
<details class="card"><summary>{{T .Lang "sp.fallback"}}</summary>
<a class="btn ghost" href="{{.AuthLoopback}}">{{T .Lang "sp.loopBtn"}}</a>
{{template "pasteForm" .}}</details>
{{else}}
<div class="card"><a class="btn green" href="{{.AuthLoopback}}">{{T .Lang "sp.step1Btn"}}</a>
<p class="hint">{{TH .Lang "sp.step1Hint"}}</p></div>
<div class="card"><label>{{T .Lang "sp.step2Label"}}</label>{{template "pasteForm" .}}</div>
<div class="card"><h2>{{T .Lang "sp.autoTitle"}}</h2>
<p class="hint">{{T .Lang "sp.autoHint1"}}</p>
<div class="copy mono">{{.HTTPSRedirect}}</div>
<p class="hint">{{T .Lang "sp.autoHint2"}}</p>
<a class="btn ghost" href="{{.AuthHTTPS}}">{{T .Lang "sp.autoBtn"}}</a></div>
{{end}}
<details class="card"><summary>{{T .Lang "sp.cidSummary"}}</summary>
<form method="get"><input type="hidden" name="t" value="{{.Token}}"><input type="hidden" name="lang" value="{{.Lang}}">
<p class="hint">{{T .Lang "sp.cidCurrent"}} <code>{{.ClientID}}</code></p>
<input name="client_id" placeholder="{{T .Lang "sp.cidPh"}}" autocomplete="off" autocapitalize="off" spellcheck="false" pattern="[0-9a-fA-F]{32}">
<button class="btn ghost" type="submit">{{T .Lang "sp.cidBtn"}}</button></form></details>
</div></body></html>{{end}}

{{define "pasteForm"}}<form method="post" id="pf">
<textarea name="code" id="code" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="http://127.0.0.1:8080/oauth/spotify/callback?code=…"></textarea>
<button class="btn green" type="button" id="clip">{{T .Lang "paste.clip"}}</button>
<button class="btn ghost" type="submit">{{T .Lang "paste.submit"}}</button></form>
<script>
document.getElementById('clip').onclick=async function(){
 const emptyMsg={{T .Lang "paste.empty"}}, failMsg={{T .Lang "paste.fail"}};
 try{const t=await navigator.clipboard.readText();if(!t){alert(emptyMsg);return}
 document.getElementById('code').value=t.trim();document.getElementById('pf').submit()}
 catch(e){alert(failMsg)}};
</script>{{end}}

{{define "loginPage"}}{{template "head" .}}<div class="wrap">{{template "topbar" .}}
<h1>EngineX OS</h1><p class="sub">{{T .Lang "login.sub"}}</p>
{{if .Error}}<div class="err">{{.Error}}</div>{{end}}
<form method="post" action="login?lang={{.Lang}}" class="card"><label for="pw">{{T .Lang "login.pwLabel"}}</label>
<input id="pw" type="password" name="password" placeholder="{{T .Lang "login.pwPh"}}" autocomplete="current-password" autofocus>
<button class="btn purple" type="submit">{{T .Lang "login.submit"}}</button></form></div></body></html>{{end}}

{{define "panelPage"}}{{template "head" .}}<div class="wrap wide">{{template "topbar" .}}
<div style="display:flex;justify-content:space-between;align-items:center"><h1>{{T .Lang "panel.title"}}</h1>
<form method="post" action="logout"><button class="btn ghost small" type="submit">{{T .Lang "panel.logout"}}</button></form></div>
<div id="msg"></div>
<div class="card"><h2>{{T .Lang "panel.decks"}}</h2>
<p class="hint">{{T .Lang "panel.decksHint"}}</p>
<div id="decks">{{if .Decks}}{{range .Decks}}<div style="border-top:1px solid var(--line);padding:10px 0;margin-top:8px"><div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:8px"><div><b>{{.Name}}</b> {{if .Online}}<span class="badge good">{{T $.Lang "panel.online"}}</span>{{else}}<span class="badge warn">{{T $.Lang "panel.offline"}}</span>{{end}}{{if .Role}} <span class="badge">Role {{.Role}}</span>{{end}}{{if .Version}} <span class="badge">{{.Version}}</span>{{end}}</div>{{if .LANIP}}<a class="btn ghost small" style="margin:0" href="http://{{.LANIP}}:8080" target="_blank" rel="noreferrer">{{T $.Lang "panel.openDeck"}} (http://{{.LANIP}}:8080)</a>{{end}}</div><div class="hint" style="margin-top:6px">{{T $.Lang "panel.lanIP"}} <code>{{.LANIP}}</code> · {{T $.Lang "panel.loggedIn"}} {{if .LoggedIn}}{{range .LoggedIn}}<span class="badge good" style="margin-right:4px">{{.}}</span>{{end}}{{else}}<span class="badge">{{T $.Lang "panel.none"}}</span>{{end}}</div></div>{{end}}{{else}}<p class="hint">{{T .Lang "panel.noDecks"}}</p>{{end}}</div></div>

<div class="card"><h2>{{T .Lang "panel.stems"}}</h2>
<div id="stemsstate">{{if .Stems.Online}}<span class="badge good">{{if .Stems.Device}}{{.Stems.Device}}{{else}}stemsd{{end}} · {{if .Stems.Backend}}{{.Stems.Backend}}{{else}}hpss{{end}} · {{if .Stems.Busy}}{{T .Lang "panel.busy"}}{{else}}{{T .Lang "panel.online"}}{{end}}</span>{{else}}<span class="badge warn">{{T .Lang "panel.stemsOff"}}</span>{{end}}</div>
<p class="hint">{{T .Lang "panel.stemsHint"}}</p></div>

<div class="card"><h2>{{T .Lang "panel.backend"}}</h2><div class="kv">
<b>{{T .Lang "panel.bAddr"}}</b><span class="mono" id="backend">{{.Backend}}</span>
<b>{{T .Lang "panel.tunnel"}}</b><span class="mono" id="tunnelurl">{{if .TunnelURL}}{{.TunnelURL}}{{else if .Backend}}{{.Backend}}{{else}}{{T .Lang "panel.tunnelWait"}}{{end}}</span>
<b>{{T .Lang "panel.pwState"}}</b><span id="pwstate">…</span>
<b>{{T .Lang "panel.spRedir"}}</b><span class="mono" id="redir"></span></div>
<p class="hint">{{T .Lang "panel.relayNote"}}</p></div>

<div class="card"><h2>Deezer ARL Cookie</h2><p class="hint" id="arlstate">…</p>
<textarea id="arl" placeholder="{{T .Lang "panel.arlPh"}}" autocomplete="off" spellcheck="false"></textarea>
<button class="btn purple small" onclick="save({deezerArl:val('arl')})">{{T .Lang "panel.arlSave"}}</button>
<button class="btn ghost small" onclick="if(confirm({{T .Lang "panel.arlConfirm"}}))save({clearArl:'1'})">{{T .Lang "panel.arlClear"}}</button></div>

<div class="card"><h2>Deezer User ID</h2>
<input id="uid" placeholder="{{T .Lang "panel.uidPh"}}" autocomplete="off" spellcheck="false">
<button class="btn purple small" onclick="save({deezerUserId:val('uid')})">{{T .Lang "panel.save"}}</button></div>

<div class="card"><h2>Spotify Client ID</h2>
<input id="cid" placeholder="{{T .Lang "panel.cidPh"}}" autocomplete="off" spellcheck="false">
<button class="btn green small" onclick="save({spotifyClientId:val('cid')})">{{T .Lang "panel.save"}}</button></div>

<div class="card"><h2>{{T .Lang "panel.bpm"}}</h2><p class="hint" id="bpmstate">…</p>
<input id="scid" placeholder="{{T .Lang "panel.scidPh"}}" autocomplete="off" spellcheck="false" style="margin-bottom:8px">
<input id="scsec" type="password" placeholder="{{T .Lang "panel.scsecPh"}}" autocomplete="off" spellcheck="false" style="margin-bottom:8px">
<input id="sctok" type="password" placeholder="{{T .Lang "panel.sctokPh"}}" autocomplete="off" spellcheck="false" style="margin-bottom:8px">
<input id="gsb" type="password" placeholder="{{T .Lang "panel.gsbPh"}}" autocomplete="off">
<button class="btn green small" onclick="save({soundcloudClientId:val('scid'),soundcloudClientSecret:val('scsec'),soundcloudToken:val('sctok'),getSongBpmKey:val('gsb')}).then(()=>{el('scid').value='';el('scsec').value='';el('sctok').value='';el('gsb').value=''})">{{T .Lang "panel.save"}}</button>
<button class="btn ghost small" onclick="if(confirm({{T .Lang "panel.bpmConfirm"}}))save({clearBpm:'1'})">{{T .Lang "panel.clear"}}</button>
<p class="hint"><a href="https://getsongbpm.com" target="_blank" rel="noreferrer">BPM data by GetSongBPM</a></p></div>

<div class="card"><h2>{{T .Lang "panel.am"}}</h2><p class="hint" id="amstate">…</p>
<input id="amurl" placeholder="{{T .Lang "panel.amurlPh"}}" autocomplete="off" spellcheck="false" style="margin-bottom:8px">
<input id="amlurl" placeholder="{{T .Lang "panel.amlurlPh"}}" autocomplete="off" spellcheck="false" style="margin-bottom:8px">
<input id="amtok" type="password" placeholder="{{T .Lang "panel.amtokPh"}}" autocomplete="off">
<button class="btn green small" onclick="save({appleMusicHelperUrl:val('amurl'),appleMusicHelperLoginUrl:val('amlurl'),appleMusicHelperToken:val('amtok')}).then(()=>{el('amtok').value=''})">{{T .Lang "panel.save"}}</button>
<button class="btn ghost small" onclick="if(confirm({{T .Lang "panel.amConfirm"}}))save({clearAppleMusicHelper:'1'})">{{T .Lang "panel.clear"}}</button></div>

<div class="card"><h2>{{T .Lang "panel.pwTitle"}}</h2>
<input id="cur" type="password" placeholder="{{T .Lang "panel.pwCurPh"}}" autocomplete="current-password" style="margin-bottom:8px">
<input id="np" type="password" placeholder="{{T .Lang "panel.pwNewPh"}}" autocomplete="new-password">
<button class="btn ghost small" onclick="save({currentPassword:val('cur'),newPassword:val('np')}).then(()=>{el('cur').value='';el('np').value=''})">{{T .Lang "panel.pwBtn"}}</button></div>

</div>
<script>
const el=id=>document.getElementById(id),val=id=>el(id).value.trim();
const lang={{.Lang}}, pI18n={
 tunnelOff:{{T .Lang "panel.tunnelOff"}}, pwDef:{{T .Lang "panel.pwDef"}}, pwCustom:{{T .Lang "panel.pwCustom"}},
 arlSet:{{T .Lang "panel.arlSet"}}, arlUser:{{T .Lang "panel.arlUser"}}, arlUnset:{{T .Lang "panel.arlUnset"}}, arlUnsetHint:{{T .Lang "panel.arlUnsetHint"}},
 set:{{T .Lang "panel.set"}}, unset:{{T .Lang "panel.unset"}}, amAddr:{{T .Lang "panel.amAddr"}}, amAuto:{{T .Lang "panel.amAuto"}},
 amurlPh:{{T .Lang "panel.amurlPh"}}, amlurlPh:{{T .Lang "panel.amlurlPh"}},
 online:{{T .Lang "panel.online"}}, offline:{{T .Lang "panel.offline"}}, busy:{{T .Lang "panel.busy"}}, stemsOff:{{T .Lang "panel.stemsOff"}},
 none:{{T .Lang "panel.none"}}, openDeck:{{T .Lang "panel.openDeck"}}, lanIP:{{T .Lang "panel.lanIP"}}, loggedIn:{{T .Lang "panel.loggedIn"}}, noDecks:{{T .Lang "panel.noDecks"}}
};
function esc(s){return String(s??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))}
function show(ok,lines){el('msg').innerHTML=lines.length?'<div class="'+(ok?'ok':'err')+'">'+lines.map(esc).join('<br>')+'</div>':''}
function render(c){
 if(c.backendUrl)el('backend').textContent=c.backendUrl;
 if(el('tunnelurl'))el('tunnelurl').textContent=c.tunnelUrl||c.backendUrl||pI18n.tunnelOff;
 el('pwstate').innerHTML=c.passwordIsDefault?'<span class="badge warn">'+esc(pI18n.pwDef)+'</span>':'<span class="badge good">'+esc(pI18n.pwCustom)+'</span>'+(c.passwordChangedAt?' '+esc(new Date(c.passwordChangedAt).toLocaleString()):'');
 el('redir').textContent=c.spotifyRedirect;
 el('arlstate').innerHTML=c.deezerArlSet?esc(pI18n.arlSet)+' <code>'+esc(c.deezerArlMasked)+'</code>'+(c.deezerArlUser?' · '+esc(pI18n.arlUser)+' '+esc(c.deezerArlUser):''):'<span class="badge warn">'+esc(pI18n.arlUnset)+'</span> '+esc(pI18n.arlUnsetHint);
 el('bpmstate').textContent='SoundCloud Client ID: '+(c.soundcloudClientIdSet?pI18n.set:pI18n.unset)+' · Secret: '+(c.soundcloudSecretSet?pI18n.set:pI18n.unset)+' · Token: '+(c.soundcloudTokenSet?pI18n.set:pI18n.unset)+' · GetSongBPM: '+(c.getSongBpmKeySet?pI18n.set:pI18n.unset);
 el('amstate').textContent=pI18n.amAddr+' '+(c.appleMusicHelperUrl||pI18n.unset)+(c.appleMusicHelperAuto?pI18n.amAuto:'')+' · Token: '+(c.appleMusicHelperTokenSet?pI18n.set:pI18n.unset);
 el('amurl').value=c.appleMusicHelperAuto?'':(c.appleMusicHelperUrl||'');el('amurl').placeholder=(c.appleMusicHelperAuto&&c.appleMusicHelperUrl)||pI18n.amurlPh;
 el('amlurl').value=c.appleMusicHelperLoginAuto?'':(c.appleMusicHelperLoginUrl||'');el('amlurl').placeholder=(c.appleMusicHelperLoginAuto&&c.appleMusicHelperLoginUrl)||pI18n.amlurlPh;
 const stems=c.stems||{};
 el('stemsstate').innerHTML=stems.online?'<span class="badge good">'+esc((stems.device||'stemsd')+' · '+(stems.backend||'hpss')+' · '+(stems.busy?pI18n.busy:pI18n.online))+'</span>':'<span class="badge warn">'+esc(pI18n.stemsOff)+'</span>';
 const decks=Array.isArray(c.decks)?c.decks:[];
 el('decks').innerHTML=decks.length?decks.map(d=>{const svcs=Array.isArray(d.loggedIn)&&d.loggedIn.length?d.loggedIn.map(x=>'<span class="badge good" style="margin-right:4px">'+esc(x)+'</span>').join(''):'<span class="badge">'+esc(pI18n.none)+'</span>';const u=d.consoleUrl||(d.lanIp?'http://'+d.lanIp+':8080':'');return '<div style="border-top:1px solid var(--line);padding:10px 0;margin-top:8px"><div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:8px"><div><b>'+esc(d.name||d.model||'SC5000')+'</b> '+(d.online?'<span class="badge good">'+esc(pI18n.online)+'</span>':'<span class="badge warn">'+esc(pI18n.offline)+'</span>')+(d.role?' <span class="badge">Role '+esc(d.role)+'</span>':'')+(d.version?' <span class="badge">'+esc(d.version)+'</span>':'')+'</div>'+(u?'<a class="btn ghost small" style="margin:0" href="'+esc(u)+'" target="_blank" rel="noreferrer">'+esc(pI18n.openDeck)+' ('+esc(u)+')</a>':'')+'</div><div class="hint" style="margin-top:6px">'+esc(pI18n.lanIP)+' <code>'+esc(d.lanIp||'-')+'</code> · '+esc(pI18n.loggedIn)+' '+svcs+'</div></div>'}).join(''):'<p class="hint">'+esc(pI18n.noDecks)+'</p>';
 el('uid').value=c.deezerUserId||'';el('cid').value=c.spotifyClientId||'';}
async function api(path,opt){const r=await fetch(path,Object.assign({credentials:'same-origin',headers:{'Content-Type':'application/json','Accept-Language':lang}},opt||{}));
 if(r.status==401){location.reload();throw new Error('unauthorized')}return r.json()}
async function load(){const j=await api('api/config');render(j.config)}
async function save(body){const j=await api('api/config',{method:'POST',body:JSON.stringify(body)});
 if(j.config)render(j.config);show(j.ok,j.ok?(j.messages||[]):[j.error]);if(j.ok)el('arl').value=''}
load();
</script></body></html>{{end}}
`))
