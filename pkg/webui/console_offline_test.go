package webui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The console page's own script, run in node with the stand-in DOM of console_notice_script_test.go.
//   - One card that cannot load at start (here NAS) must not leave the cards after it empty: before, the start-up
//     chain stopped at the first failure, so Mods, sessions, history and the queue never appeared.
//   - A deck that is restarting or out of reach: the browser's "Failed to fetch" (Safari: "Load failed") showed in
//     English in every language, and the header kept its last state with a green dot.
func TestConsoleLoadsPastAFailedCardAndSaysWhenTheDeckIsGone(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	stub, _, ok := strings.Cut(noticeDriver, "let reply={}")
	if !ok {
		t.Fatal("the shared DOM stand-in moved")
	}
	dir := t.TempDir()
	pagePath, driverPath := filepath.Join(dir, "index.html"), filepath.Join(dir, "driver.js")
	if err := os.WriteFile(pagePath, page, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driverPath, []byte(stub+offlineDriver), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, driverPath, pagePath).CombinedOutput()
	if err != nil {
		t.Fatalf("the page script did not run: %v\n%s", err, out)
	}
	var r struct {
		Err, Notice, Down, Guard, BadGateway, GuardAfter, NasNeeded string
		Nas                                                         []string
		Asked                                                       []string
		Offline, OfflineAfter                                       bool
		Gone                                                        []string
	}
	if err := json.Unmarshal(out, &r); err != nil || r.Err != "" {
		t.Fatalf("driver output (%v): %s", err, out)
	}
	asked := strings.Join(r.Asked, " ")
	for _, want := range []string{"/api/nas", "/api/broadcast", "/api/mods", "/api/sessions", "/api/jobs"} {
		if !strings.Contains(asked, want) {
			t.Errorf("start-up never asked for %s after /api/nas failed: %s", want, asked)
		}
	}
	if r.Notice != "nas config unreadable" {
		t.Errorf("start-up notice %q, want the failed card's answer", r.Notice)
	}
	if r.Down == "" || r.Down == "deckDown" {
		t.Fatalf("no translation of deckDown: %q", r.Down)
	}
	for _, g := range r.Gone {
		if g != r.Down {
			t.Errorf("deck out of reach: notice %q, want %q", g, r.Down)
		}
	}
	if !r.Offline || r.Guard != r.Down {
		t.Errorf("header while the deck is gone: offline=%v text=%q", r.Offline, r.Guard)
	}
	if r.OfflineAfter || r.GuardAfter == r.Down {
		t.Errorf("header after the deck is back: offline=%v text=%q", r.OfflineAfter, r.GuardAfter)
	}
	// A server address the browser cannot read showed "Failed to construct 'URL': Invalid URL".
	if r.NasNeeded == "" || r.NasNeeded == "nasHostNeeded" {
		t.Fatalf("no translation of nasHostNeeded: %q", r.NasNeeded)
	}
	for _, n := range r.Nas {
		if n != r.NasNeeded {
			t.Errorf("unreadable server address: notice %q, want %q", n, r.NasNeeded)
		}
	}
	if r.BadGateway != "HTTP 502" {
		t.Errorf("an answer that is not JSON shows %q, want the status", r.BadGateway)
	}
}

const offlineDriver = `let down=false,gateway=false;const asked=[];
const fetch=async(url)=>{url=String(url);if(down)throw new TypeError('Load failed');asked.push(url.split('?')[0]);
 if(gateway)return {ok:false,status:502,json:async()=>{throw new SyntaxError('Unexpected token <')},headers:{get:()=>null}};
 const bad=url==='/api/nas';
 return {ok:!bad,status:bad?500:200,json:async()=>bad?{error:'nas config unreadable'}:/api\/(drives|sessions)$/.test(url)?[]:url==='/api/bluetooth'?{layers:[]}:{},text:async()=>'{}',headers:{get:()=>null}}};
const classes=new Set();
document.body.classList={add:c=>classes.add(c),remove:c=>classes.delete(c),toggle:(c,on)=>on?classes.add(c):classes.delete(c),contains:c=>classes.has(c)};
const ctx=vm.createContext({document,navigator:{language:'en-US',userAgent:'x'},location:{hostname:'deck',href:'http://deck/',search:'',hash:'',protocol:'http:',host:'deck',reload(){}},
 console,setTimeout:()=>0,setInterval:()=>0,clearTimeout(){},clearInterval(){},URLSearchParams,URL,Date,JSON,Math,Promise,
 localStorage:{getItem:()=>null,setItem(){},removeItem(){}},sessionStorage:{getItem:()=>null,setItem(){}},
 confirm:()=>true,alert(){},matchMedia:()=>({matches:false,addEventListener(){}}),requestAnimationFrame:()=>0,
 fetch,window:{},addEventListener(){},EventSource:function(){},WebSocket:function(){},Image:function(){return mk('img')},FileReader:function(){},Blob:function(){},FormData:function(){},AbortController:function(){return {signal:{},abort(){}}},
 history:{replaceState(){}},screen:{},performance:{now:()=>0},QRCode:undefined});
ctx.window=ctx;
const settle=async()=>{for(let i=0;i<400;i++)await new Promise(r=>setImmediate(r))};
(async()=>{const res={err:'',gone:[],nas:[]};const el=id=>document.getElementById(id),run=c=>vm.runInContext(c,ctx);
try{
 run(page.slice(s,e));
 await settle();
 res.asked=asked.slice();res.notice=el('notice').textContent;res.down=run("t('deckDown')");
 down=true;
 for(const c of ["action(()=>api('history'))","action(()=>post('prepare',{}))","action(()=>modReq('mods'))"]){await run(c);res.gone.push(el('notice').textContent)}
 res.guard=el('guard').textContent;res.offline=classes.has('offline');
 down=false;await run("api('history')");res.offlineAfter=classes.has('offline');res.guardAfter=el('guard').textContent;
 res.nasNeeded=run("t('nasHostNeeded')");
 for(const h of ['','a b']){el('nasHost').value=h;await run('action(saveNAS)');res.nas.push(el('notice').textContent)}
 gateway=true;await run("action(()=>api('history'))");res.badGateway=el('notice').textContent;
}catch(err){res.err=String(err&&err.stack||err)}
console.log(JSON.stringify(res))})();
`

// Cosmetic rules seen in the browser walk: field hints cut mid-letter on a phone, two empty boxes on the Stems
// card before its first scan.
func TestConsoleFieldsStayTidyOnAPhone(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"input{text-overflow:ellipsis}",
		"#stemsManagerCard select:empty{display:none}",
		"#spClient,#cloudOneId,#amToken,#cfToken,#analyzePath{flex-basis:100%}",
		`<select id="stemsDriveFilter" data-i18n-aria="stemsMgrDrive"></select>`,
	} {
		if !strings.Contains(string(page), want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
}

// The sign-in page is the first screen: it carries the console's name, not the daemon's.
func TestConsoleSignInPageCarriesTheConsoleName(t *testing.T) {
	for _, want := range []string{"<title>EngineX OS</title>", "<h1>EngineX OS</h1>"} {
		if !strings.Contains(consoleLoginPage, want) {
			t.Errorf("sign-in page lacks %s", want)
		}
	}
}

// Seen with a signed-in deck: the account list said "netease", and play times followed the browser's language
// instead of the one chosen on the page.
func TestConsoleAccountsAndTimesFollowTheChosenLanguage(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(page), "toLocaleString()") {
		t.Error("a time is formatted in the browser's language, not the console's")
	}
	if !strings.Contains(string(page), "o.textContent=provName(s.provider)+' · '") {
		t.Error("the account list shows the service's internal id")
	}
}
