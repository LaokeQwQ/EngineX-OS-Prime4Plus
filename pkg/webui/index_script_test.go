package webui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The console page's own script, run in node with a stand-in DOM: showUI (what every settings answer goes through) must
// not throw for the Track Gain on Load rows, whatever the model says. A `const` used above its declaration (the
// temporal dead zone) throws a ReferenceError and leaves the settings page half drawn; the first Track Gain version
// read `caps` and `off` before `const caps=...,off=...` in showUI. Fails on that code.
func TestConsoleShowUIDoesNotThrowForTrackGain(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	// Every translation key and element id the Track Gain rows use exists (a missing key shows the key, a missing id throws).
	for _, k := range []string{"trackGain", "trackGainHint", "trackGainOff", "tgBackfill", "tgBackfillHint", "tgBackfillStop", "tgBackfillCount", "tgBackfillWait", "hfd_track_gain", "analyzeQueued", "restartAsk"} {
		if !strings.Contains(string(page), "\n"+k+":[") {
			t.Errorf("no translation row %q in index.html", k)
		}
	}
	for _, id := range []string{"trackGain", "tgBackfillBar", "tgBackfillState", "tgBackfillBtn"} {
		if !strings.Contains(string(page), `id="`+id+`"`) {
			t.Errorf("no element with id %q in index.html", id)
		}
	}
	dir := t.TempDir()
	pagePath, driverPath := filepath.Join(dir, "index.html"), filepath.Join(dir, "driver.js")
	if err := os.WriteFile(pagePath, page, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driverPath, []byte(showUIDriver), 0o644); err != nil {
		t.Fatal(err)
	}
	states := `[
 {"board":"JP21","capabilities":{"trackGain":true,"mixer":true},"trackGain":"-3","trackGainLive":true},
 {"board":"JP21","capabilities":{"trackGain":true,"mixer":true},"trackGain":"off","trackGainLive":false},
 {"board":"JP24","capabilities":{"trackGain":false},"trackGain":"off"},
 {"board":"JP07","capabilities":{"trackGain":false},"featuresOff":["track-gain"]},
 {"board":"JP21","capabilities":{"trackGain":true},"featuresOff":["track-gain"]},
 {}]`
	out, err := exec.Command(node, driverPath, pagePath, states).CombinedOutput()
	if err != nil {
		t.Fatalf("the page script did not load: %v\n%s", err, out)
	}
	var runs []struct {
		Board, Err, Err2, State, TrackGainValue string
		TrackGainHidden, BackfillHidden         bool
	}
	if err := json.Unmarshal(out, &runs); err != nil || len(runs) != 6 {
		t.Fatalf("driver output (%v): %s", err, out)
	}
	wantHidden := []bool{false, false, true, true, true, false}
	for i, r := range runs {
		if r.Err != "" || r.Err2 != "" {
			t.Errorf("state %d (%s): %s %s", i, r.Board, r.Err, r.Err2)
			continue
		}
		if r.TrackGainHidden != wantHidden[i] || r.BackfillHidden != wantHidden[i] {
			t.Errorf("state %d (%s): rows hidden = %v / %v, want %v", i, r.Board, r.TrackGainHidden, r.BackfillHidden, wantHidden[i])
		}
		if !strings.Contains(r.State, "4 / 10") && i == 0 {
			t.Errorf("backfill line %q", r.State)
		}
	}
	if runs[0].TrackGainValue != "-3" {
		t.Errorf("the level was not shown: %q", runs[0].TrackGainValue)
	}
}

const showUIDriver = `const vm=require('node:vm'),fs=require('node:fs');
const page=fs.readFileSync(process.argv[2],'utf8');
const s=page.indexOf('<script>')+8,e=page.lastIndexOf('</script>');
const script=page.slice(s,e);
function mk(id){const o0=function(){};const o=Object.assign(o0,{id,style:{},dataset:{},classList:{add(){},remove(){},toggle(){},contains(){return false}},children:[],childNodes:[],
 value:'',textContent:'',innerHTML:'',hidden:false,checked:false,disabled:false,options:[],listeners:{},
 addEventListener(){},removeEventListener(){},append(){},appendChild(x){return x},prepend(){},remove(){},setAttribute(){},removeAttribute(){},getAttribute(){return null},
 closest(){return o.__c||(o.__c=mk(id+'.setting'))},querySelector(){return mk('q')},querySelectorAll(){return[]},focus(){},click(){},select(){},getContext(){return {}},
 insertAdjacentHTML(){}, scrollIntoView(){}});
 return new Proxy(o,{get(t,p){if(p in t)return t[p];if(typeof p==='symbol')return undefined;return function(){return mk(String(p))}},set(t,p,v){t[p]=v;return true},apply(){return mk('call')}})}
const els={};
const document={getElementById:id=>els[id]||(els[id]=mk(id)),querySelector:()=>mk('q'),querySelectorAll:()=>[],createElement:()=>mk('new'),
 addEventListener(){},documentElement:{lang:'en',style:{}},body:mk('body'),title:'',createTextNode:()=>mk('txt'),head:mk('head')};
const errors=[];
const ctx=vm.createContext({document,navigator:{language:'en-US',userAgent:'x'},location:{hostname:'deck',href:'http://deck/',search:'',hash:'',protocol:'http:',host:'deck',reload(){}},
 console,setTimeout:()=>0,setInterval:()=>0,clearTimeout(){},clearInterval(){},URLSearchParams,URL,Date,JSON,Math,Promise,
 localStorage:{getItem:()=>null,setItem(){},removeItem(){}},sessionStorage:{getItem:()=>null,setItem(){}},
 confirm:()=>false,alert(){},matchMedia:()=>({matches:false,addEventListener(){}}),requestAnimationFrame:()=>0,
 fetch:async()=>({ok:true,status:200,json:async()=>({}),text:async()=>'',headers:{get:()=>null}}),
 window:{},addEventListener(){},EventSource:function(){},WebSocket:function(){},Image:function(){return mk('img')},FileReader:function(){},Blob:function(){},FormData:function(){},AbortController:function(){return {signal:{},abort(){}}},
 history:{replaceState(){}},screen:{},performance:{now:()=>0},QRCode:undefined});
ctx.window=ctx;
vm.runInContext(script,ctx,{filename:'index.html'});
const out=[];
for(const v of JSON.parse(process.argv[3])){
 const r={board:v.board||''};
 try{vm.runInContext('showUI('+JSON.stringify(v)+')',ctx);r.err='';
  r.trackGainHidden=!!document.getElementById('trackGain').closest().hidden;
  r.trackGainValue=document.getElementById('trackGain').value;
  r.backfillHidden=!!document.getElementById('tgBackfillBtn').closest().hidden}
 catch(e){r.err=String(e)}
 try{vm.runInContext('tgBackfillShow({state:"running",total:10,done:3,failed:1,progress:0.4,current:"a.mp3",paused:"deck playing"})',ctx);
  r.state=document.getElementById('tgBackfillState').textContent}catch(e){r.err2=String(e)}
 out.push(r)}
console.log(JSON.stringify(out));
`
