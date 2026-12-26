package webui

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// #534: the Mods page is told which Mod asks for the headphones, what the DJ has set, and whether this unit can do it at all.
func TestModSoundAPI_534(t *testing.T) {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	for name, text := range map[string]string{"mod.json": `{"id":"player","version":"1.0.0","script":"start.sh","headphoneSound":true}`, "start.sh": "exit 0\n"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	s := New(Config{UIDir: filepath.Join(t.TempDir(), "ui"), StateDir: t.TempDir()}, nil)
	defer s.Close()
	call := func(method, path, kind string, body []byte) (int, map[string]json.RawMessage) {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:4010"
		if kind != "" {
			req.Header.Set("Content-Type", kind)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		var v map[string]json.RawMessage
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		return rec.Code, v
	}
	if _, v := call("GET", "/v1/enginex/mods", "", nil); v["headphones"] != nil {
		t.Errorf("no Mod asks, and the page is told %s", v["headphones"])
	}
	if code, v := call("POST", "/v1/enginex/mods/upload", "application/gzip", archive.Bytes()); code != 200 {
		t.Fatalf("upload: %d %s", code, v["error"])
	}
	_, v := call("GET", "/v1/enginex/mods", "", nil)
	if string(v["headphones"]) != `"none"` { // the machine of a test is no unit with headphones
		t.Errorf("headphones: %s", v["headphones"])
	}
	if !strings.Contains(string(v["mods"]), `"headphoneSound":true`) {
		t.Errorf("the page is not told that the Mod asks: %s", v["mods"])
	}
	for body, want := range map[string]string{
		`{"id":"player","action":"sound","on":true}`:  "no headphones",
		`{"id":"nobody","action":"sound","on":true}`:  "not found",
		`{"id":"player","action":"sound","level":11}`: "1 to 10",
	} {
		if code, v := call("POST", "/v1/enginex/mods", "application/json", []byte(body)); code != 400 || !strings.Contains(string(v["error"]), want) {
			t.Errorf("%s: %d %s", body, code, v["error"])
		}
	}
	if code, _ := call("POST", "/v1/enginex/mods", "application/json", []byte(`{"id":"player","action":"sound","level":3}`)); code != 200 {
		t.Errorf("a level: %d", code)
	}
	if _, v := call("GET", "/v1/enginex/mods", "", nil); !strings.Contains(string(v["mods"]), `"sound":{"on":false,"level":3}`) {
		t.Errorf("not kept: %s", v["mods"])
	}
}

// The page's own code, in node: one switch and one level under the card of a Mod that asks, and nowhere else.
func TestModSoundCard_534(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `if(installed&&m.headphoneSound&&m.valid!==false)box.append(modSoundRow(m,nm.textContent,v.headphones))`) {
		t.Error("the card does not ask the Mod")
	}
	for _, key := range []string{"modSound", "modSoundSub", "modSoundNone", "modSoundOff", "modSoundWaits", "modSoundLevel", "modSoundLevelName"} {
		m := regexp.MustCompile(`(?m)^` + key + `:\[(.*)\],$`).FindSubmatch(page)
		if m == nil || strings.Count(string(m[1]), "','") != 3 {
			t.Errorf("%s is not there in four languages", key)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := regexp.MustCompile(`(?s)\nfunction modSoundRow\(.*?\n return row\}`).Find(page)
	if fn == nil {
		t.Fatal("no modSoundRow")
	}
	script := `
const made=k=>({k,kids:[],a:{},append(...x){this.kids.push(...x)},setAttribute(n,v){this.a[n]=v}});
const document={createElement:made},t=(k,...a)=>[k,...a].join(' '),sent=[],fillRange=()=>{};
const action=f=>f(),modPost=async b=>{sent.push(JSON.stringify(b))},showMods=async()=>{sent.push('look')};
` + string(fn) + `
const flat=e=>[e,...e.kids.flatMap(flat)];
const show=r=>flat(r).map(e=>e.type==='checkbox'?'switch:'+e.checked:e.type==='range'?'slider:'+[e.min,e.max,e.value]:e.textContent||'').filter(Boolean).join('|');
(async()=>{
 const m=(sound)=>({id:'player',headphoneSound:true,sound});
 console.log(show(modSoundRow(m(),'Player','yes')));
 console.log(show(modSoundRow(m({on:true,level:4}),'Player','yes')));
 console.log(show(modSoundRow(m({on:true,level:4}),'Player','none')));
 console.log(show(modSoundRow(m({on:true,level:4}),'Player','off')));
 console.log(show(modSoundRow({...m({on:true,level:4}),soundWaits:true},'Player','yes')));
 const r=flat(modSoundRow(m({on:true,level:4}),'Player','yes')),c=r.find(e=>e.type==='checkbox'),s=r.find(e=>e.type==='range');
 s.value='6';s.oninput();await s.onchange();c.checked=false;await c.onchange();
 console.log(sent.join(' '));
})()`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	want := `modSound|modSoundSub|switch:false
modSound|modSoundSub|modSoundLevel 4|switch:true|slider:1,10,4
modSound|modSoundNone
modSound|modSoundOff
modSound|modSoundWaits|modSoundLevel 4|switch:true|slider:1,10,4
{"id":"player","action":"sound","level":6} look {"id":"player","action":"sound","on":false} look
`
	if err != nil || string(out) != want {
		t.Errorf("%v\n%s", err, out)
	}
}

// The hook's list of features and the page's name for it.
func TestModSoundOffWithTheSoundFunctions_534(t *testing.T) {
	if got := hookFeaturesOffWithNeeds([]string{"dsp-guards"}); !strings.Contains(strings.Join(got, " "), "mod-sound") {
		t.Errorf("without the master chain no Mod can play: %v", got)
	}
	if b, err := os.ReadFile("../../tools/ui-mod/hook_features.h"); err != nil || !strings.Contains(string(b), `X(MOD_SOUND, "mod-sound")`) {
		t.Errorf("the hook does not know the name (%v)", err)
	}
}
