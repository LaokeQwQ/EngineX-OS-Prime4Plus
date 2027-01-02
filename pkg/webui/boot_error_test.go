package webui

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBootErrorPublicPageIsReadOnly(t *testing.T) {
	s, dir, restarts := bootTestServer(t)
	const remote = "192.0.2.9:7"
	const path = "/boot-error?message=private-value"
	before := bootRequest(s, "GET", path, "", remote, "")
	putBootTestFile(t, dir, "safe-mode", "ui-ready-timeout\n")
	putBootTestFile(t, dir, "boot-stage", "private-value\n")
	after := bootRequest(s, "GET", path, "", remote, "")
	if before.Code != 200 || after.Code != 200 || before.Body.String() != bootErrorPage || after.Body.String() != bootErrorPage {
		t.Fatal("the public page must not vary by boot state or request parameters")
	}
	if after.Header().Get("Content-Type") != "text/html; charset=utf-8" || after.Header().Get("Cache-Control") != "no-store" || after.Header().Get("Set-Cookie") != "" {
		t.Fatal("expected uncached HTML without a new session")
	}
	for _, raw := range []string{"private-value", "TEST-CODE", "ui-ready-timeout", "/api/", "setInterval", "innerHTML", "http://", "https://"} {
		if strings.Contains(bootErrorPage, raw) {
			t.Fatalf("unexpected public page content: %s", raw)
		}
	}
	for _, code := range []string{"", "TEST-CODE"} {
		w := bootRequest(s, "GET", "/", "", remote, code)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `id="bootErrorLink" href="/boot-error" hidden`) {
			t.Fatal("both login and console should start with a hidden link")
		}
	}
	if w := bootRequest(s, "POST", "/boot-error", "", remote, ""); w.Code != 405 {
		t.Fatalf("POST /boot-error: %d", w.Code)
	}
	if *restarts != 0 || !bootMarker(dir, "safe-mode") {
		t.Fatal("reading the page changed recovery state")
	}
}

func TestBootErrorStatusAndLinks(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	const start = "async function showBootStatus()"
	_, rest, found := strings.Cut(string(page), start)
	status, _, end := strings.Cut(rest, "\nshowBootStatus();")
	if !found || !end {
		t.Fatal("missing console boot status handler")
	}
	login, _, ok := strings.Cut(bootLoginNoticeScript, "\nshowBootNotice();")
	if !ok {
		t.Fatal("missing sign-in boot status handler")
	}
	const driver = `
const assert=require('node:assert/strict'),vm=require('node:vm');
const [html,login,consoleStatus]=require('node:fs').readFileSync(0,'utf8').split('\0');
const script=html.split('<script>')[1].split('</script>')[0];
const ids=new Set(Array.from(html.matchAll(/\bid="([^"]+)"/g),m=>m[1]));
(async()=>{
 for(const [fallback,preparing,reportSaved,driveAvailable,locale,title,report] of [
  [true,false,true,true,'zh-CN','EngineX 启动异常','已导出至 U 盘或 SD 卡'],
  [true,false,true,false,'zh-TW','EngineX 啟動異常','已儲存在碟機上'],
  [true,false,false,false,'es','Error al iniciar EngineX','Aún no disponible'],
  [false,true,false,false,'en','Startup status'],
  [false,false,false,false,'en','Startup status'],
  ['false',false,false,false,'en','Startup status']
 ]){
  const data={fallback,preparing,reportSaved,driveAvailable,message:'untrusted text'};
  const nodes={},calls=[],el=id=>nodes[id]??={classList:{toggle(){}},setAttribute(){}};
  const ctx={navigator:{language:locale},document:{documentElement:{},getElementById:id=>{assert(ids.has(id),id);return el(id)}},
   fetch:async (url,options)=>{calls.push([url,options.method||'GET']);return {ok:true,json:async()=>data}}};
  await vm.runInNewContext(script,ctx);
  const active=fallback===true;
  assert.equal(el('title').textContent,title);
  assert.equal(el('steps').hidden,!active);
  assert.equal(el('report').hidden,!active);
  if(active)assert.equal(el('saved').textContent,report);
  else assert.match(el('summary').textContent,preparing?/still starting/:fallback===false?/No startup fallback/:/Cannot read/);
  el('language').value='en';el('language').onchange();
  assert.equal(el('openConsole').textContent,'Open console');
  assert(!JSON.stringify(nodes).includes('untrusted text'));
  assert.deepEqual(calls,[['/boot-status','GET']]);
  ctx.document.getElementById=el;
  Object.assign(ctx,{l:'en',$:el,t:k=>k,paint(){}});
  for(const handler of [login+'\nshowBootNotice()',consoleStatus+'\nshowBootStatus()']){
   el('bootErrorLink').hidden=active;
   await vm.runInNewContext(handler,ctx);
   assert.equal(el('bootErrorLink').hidden,!active);
  }
 }
})().catch(err=>{console.error(err);process.exitCode=1});
`
	cmd := exec.Command(node, "-e", driver)
	cmd.Stdin = strings.NewReader(bootErrorPage + "\x00" + login + "\x00" + start + status)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("boot error page: %v\n%s", err, out)
	}
}
