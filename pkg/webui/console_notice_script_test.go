package webui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// #497: the console page's own script, run in node with a stand-in DOM.
//   - Safe mode (stock Engine without EngineX): turning Hide Roll Triplets over saves it, asks for no Engine restart
//     (a restart would bring back stock Engine and apply nothing) and says under the switch when it applies; the
//     safe-mode banner says the same for every setting.
//   - Storage full (the answer says settingsUnsaved: stream-sync kept the settings only in its /run copy and did not
//     restart Engine): the banner shows, and the switch says it was not saved and Engine was not restarted.
//   - Neither: the restart is asked for and sent, and nothing extra is shown.
//
// Fails on the page before #497: no safeModeApply, settingsUnsaved or storageFullNoRestart rows, the safe-mode switch
// asked for and sent restart=1, and no banner reacted to settingsUnsaved.
func TestConsoleSafeModeAndStorageFullNotices(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"safeModeApply", "settingsUnsaved", "storageFullNoRestart"} {
		m := strings.Index(string(page), "\n"+k+":['")
		if m < 0 {
			t.Fatalf("no translation row %q in index.html", k)
		}
		row := string(page)[m:]
		row = row[:strings.Index(row, "],\n")]
		if n := strings.Count(row, "','"); n != 3 {
			t.Errorf("%s: %d languages, want 4: %s", k, n+1, row)
		}
	}
	if !strings.Contains(string(page), `id="settingsUnsaved"`) {
		t.Fatal(`no element id="settingsUnsaved" in index.html`)
	}
	dir := t.TempDir()
	pagePath, driverPath := filepath.Join(dir, "index.html"), filepath.Join(dir, "driver.js")
	if err := os.WriteFile(pagePath, page, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driverPath, []byte(noticeDriver), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, driverPath, pagePath).CombinedOutput()
	if err != nil {
		t.Fatalf("the page script did not run: %v\n%s", err, out)
	}
	var r struct {
		Err          string
		Texts        map[string]string
		Banner       string
		BannerHidden bool
		Runs         []struct {
			Name, URL, Why string
			Confirms       int
			UnsavedHidden  bool
		}
	}
	if err := json.Unmarshal(out, &r); err != nil || r.Err != "" || len(r.Runs) != 3 {
		t.Fatalf("driver output (%v): %s", err, out)
	}
	tx := r.Texts
	for k, v := range tx {
		if v == "" || v == k {
			t.Fatalf("translation %q missing: %q", k, v)
		}
	}
	if r.BannerHidden || !strings.HasSuffix(r.Banner, " "+tx["safeModeApply"]) {
		t.Errorf("safe-mode banner hidden=%v text=%q, want it to end with %q", r.BannerHidden, r.Banner, tx["safeModeApply"])
	}
	safe, full, normal := r.Runs[0], r.Runs[1], r.Runs[2]
	if safe.Confirms != 0 || strings.Contains(safe.URL, "restart=1") || !strings.Contains(safe.URL, "rollHideTriplets=1") || safe.Why != tx["safeModeApply"] {
		t.Errorf("safe mode: confirms=%d url=%q why=%q", safe.Confirms, safe.URL, safe.Why)
	}
	if full.Confirms != 1 || !strings.Contains(full.URL, "rollHideTriplets=1&restart=1") || full.Why != tx["storageFullNoRestart"] || full.UnsavedHidden {
		t.Errorf("storage full: confirms=%d url=%q why=%q bannerHidden=%v", full.Confirms, full.URL, full.Why, full.UnsavedHidden)
	}
	if normal.Confirms != 1 || !strings.Contains(normal.URL, "rollHideTriplets=1&restart=1") || normal.Why != "" || !normal.UnsavedHidden {
		t.Errorf("normal: confirms=%d url=%q why=%q bannerHidden=%v", normal.Confirms, normal.URL, normal.Why, normal.UnsavedHidden)
	}
}

const noticeDriver = `const vm=require('node:vm'),fs=require('node:fs');
const page=fs.readFileSync(process.argv[2],'utf8');
const s=page.indexOf('<script>')+8,e=page.lastIndexOf('</script>');
const script=page.slice(s,e);
function mk(id){const o0=function(){};const o=Object.assign(o0,{id,style:{},dataset:{},classList:{add(){},remove(){},toggle(){},contains(){return false}},children:[],childNodes:[],
 value:'',textContent:'',innerHTML:'',hidden:false,checked:false,disabled:false,options:[],listeners:{},
 addEventListener(){},removeEventListener(){},append(){},appendChild(x){return x},prepend(){},remove(){},setAttribute(){},removeAttribute(){},getAttribute(){return null},
 closest(){return o.__c||(o.__c=mk(id+'.setting'))},querySelector(){return mk('q')},querySelectorAll(){return[]},focus(){},click(){},select(){},getContext(){return {}},
 insertAdjacentHTML(){}, scrollIntoView(){}});
 return new Proxy(o,{get(t,p){if(p in t)return t[p];if(typeof p==='symbol')return undefined;return function(){return mk(String(p))}},set(t,p,v){t[p]=v;return true},apply(){return mk('call')}})}
// The Hide Roll Triplets row: input -> .setting -> .txt, where why() puts its note.
const txt={why:null,querySelector(sel){return sel==='.why'?this.why:null},append(x){this.why=x;x.remove=()=>{this.why=null}}};
const row={querySelector(sel){return sel==='.txt'?txt:null}};
const toggle=mk('rollHideTriplets');toggle.dataset.toggle='rollHideTriplets';toggle.closest=()=>row;
const els={};
const document={getElementById:id=>els[id]||(els[id]=mk(id)),querySelector:()=>mk('q'),querySelectorAll:sel=>sel==='[data-toggle]'?[toggle]:[],
 createElement:()=>mk('new'),addEventListener(){},documentElement:{lang:'en',style:{}},body:mk('body'),title:'',createTextNode:()=>mk('txt'),head:mk('head')};
let reply={},urls=[],confirms=0;
const fetch=async(url,opts)=>{urls.push(String(url));const body=String(url).startsWith('/boot-status')?{fallback:true,preparing:false,reportSaved:false,driveAvailable:false}:reply;
 return {ok:true,status:200,json:async()=>body,text:async()=>JSON.stringify(body),headers:{get:()=>null}}};
const ctx=vm.createContext({document,navigator:{language:'en-US',userAgent:'x'},location:{hostname:'deck',href:'http://deck/',search:'',hash:'',protocol:'http:',host:'deck',reload(){}},
 console,setTimeout:()=>0,setInterval:()=>0,clearTimeout(){},clearInterval(){},URLSearchParams,URL,Date,JSON,Math,Promise,
 localStorage:{getItem:()=>null,setItem(){},removeItem(){}},sessionStorage:{getItem:()=>null,setItem(){}},
 confirm:()=>{confirms++;return true},alert(){},matchMedia:()=>({matches:false,addEventListener(){}}),requestAnimationFrame:()=>0,
 fetch,window:{},addEventListener(){},EventSource:function(){},WebSocket:function(){},Image:function(){return mk('img')},FileReader:function(){},Blob:function(){},FormData:function(){},AbortController:function(){return {signal:{},abort(){}}},
 history:{replaceState(){}},screen:{},performance:{now:()=>0},QRCode:undefined});
ctx.window=ctx;
(async()=>{const res={err:'',texts:{},runs:[]};
try{
 vm.runInContext(script,ctx,{filename:'index.html'});
 for(const k of ['safeModeApply','settingsUnsaved','storageFullNoRestart'])res.texts[k]=vm.runInContext('t('+JSON.stringify(k)+')',ctx);
 await vm.runInContext('showBootStatus()',ctx);
 res.banner=document.getElementById('bootFallback').textContent;res.bannerHidden=!!document.getElementById('bootFallback').hidden;
 const cases=[['safe',{safeMode:true},{safeMode:true,rollHideTriplets:true}],['full',{},{rollHideTriplets:true,settingsUnsaved:true}],['normal',{},{rollHideTriplets:true}]];
 for(const [name,state,answer] of cases){
  vm.runInContext('showUI('+JSON.stringify(state)+')',ctx);
  reply=answer;urls=[];confirms=0;txt.why=null;toggle.checked=true;
  await toggle.onchange();
  const api=urls.filter(u=>u.startsWith('/api/ui'));
  res.runs.push({name,url:api[api.length-1]||'',why:txt.why?txt.why.textContent:'',confirms,unsavedHidden:!!document.getElementById('settingsUnsaved').hidden});
 }
}catch(e){res.err=String(e&&e.stack||e)}
console.log(JSON.stringify(res))})();
`
