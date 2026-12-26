package webui

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// #493: the console's Sound page shows Mic 2's rows as the deck does. The page's own block of showUI, run in node.
func TestConsoleMic2Rows_493(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	rows := regexp.MustCompile(`(?m)^ *<div class="setting" data-sound="mic\w*">.*$`).FindAll(page, -1)
	var order []string
	for _, r := range rows {
		order = append(order, string(regexp.MustCompile(`data-sound="(\w+)"`).FindSubmatch(r)[1]))
	}
	if got := strings.Join(order, " "); got != "mic micOn micEcho mic2 mic2On" {
		t.Fatalf("the microphone rows: %s", got)
	}
	if !regexp.MustCompile(`<select id="micFx2" data-i18n-aria="micFx2"><option value="same" data-i18n="micFx2Same"></option><option value="off" data-i18n="trackGainOff"></option><option value="reverb">Reverb</option><option value="echo">Echo</option></select>`).Match(page) {
		t.Fatal("Mic 2 FX does not offer Same as Mic 1, Off, Reverb and Echo")
	}
	// the same words as on the deck, in the four languages
	for key, want := range map[string]string{
		"micFx2":       "['Mic 2 FX','麦克风 2 效果','麥克風 2 效果','FX del mic 2']",
		"micFx2Same":   "['Same as Mic 1','与麦克风 1 相同','與麥克風 1 相同','Igual que el mic 1']",
		"micFx2Amount": "['Mic 2 FX Amount','麦克风 2 效果量','麥克風 2 效果量','Cantidad de FX del mic 2']",
	} {
		if !strings.Contains(string(page), "\n"+key+":"+want+",\n") {
			t.Errorf("%s is not %s", key, want)
		}
	}
	// the Mic FX row says it is for both, only where there are two
	if !strings.Contains(string(page), `<span class="sub" data-sound="mic2" data-i18n="micFxBoth"></span>`) {
		t.Error("the Mic FX row does not say that it is for both microphones")
	}
	if !strings.Contains(string(page), "\nmicFxBoth:['For both microphones, unless Mic 2 has its own','两支麦克风共用，麦克风 2 单独设置时除外','兩支麥克風共用，麥克風 2 單獨設定時除外','Para los dos micrófonos, salvo que el mic 2 tenga el suyo'],\n") {
		t.Error("micFxBoth is not the deck's hint in four languages")
	}
	if !strings.Contains(string(page), "for(const id of ['micFx','micFxBeats','micFx2'])") {
		t.Error("choosing Mic 2's effect is not sent")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	block := regexp.MustCompile(`(?m)^\{const eq=caps\.outputEq===true.*$`).Find(page)
	numText := regexp.MustCompile(`(?m)^const numText=.*$`).Find(page)
	if block == nil || numText == nil {
		t.Fatal("no sound block in the page")
	}
	script := `const [v]=[JSON.parse(process.argv[1])],caps={micFx:true,micFx2:process.argv[2]!=='sclive2'},off=[],set={},vals={};
const rows=['mic','micOn','micEcho','mic2','mic2On'].map(k=>({dataset:{sound:k},hidden:false})),nums=['micFxAmount','micFx2Amount'].map(k=>({dataset:{num:k},value:0}));
const document={activeElement:null,querySelectorAll:s=>s==='[data-sound]'?rows:nums,querySelector:s=>vals[s]||(vals[s]={})},setVal=(k,x)=>set[k]=x;
` + string(numText) + "\n" + string(block) + `
process.stdout.write(rows.filter(r=>!r.hidden).map(r=>r.dataset.sound).join(' ')+' | '+set.micFx2+' | '+nums[1].value+' '+vals['[data-val="micFx2Amount"]'].textContent)`
	for _, c := range []struct{ v, want string }{
		{`{"micFx":"off","micFx2":"same"}`, "mic mic2 | same | 0 0%"},
		{`{"micFx":"reverb","micFx2":"same","micFx2Amount":50}`, "mic micOn mic2 | same | 50 50%"},
		{`{"micFx":"reverb","micFx2":"off","micFx2Amount":35}`, "mic micOn mic2 | off | 35 35%"},
		{`{"micFx":"off","micFx2":"reverb","micFx2Amount":35}`, "mic mic2 mic2On | reverb | 35 35%"},
		{`{"micFx":"reverb","micFx2":"echo","micFx2Amount":80}`, "mic micOn micEcho mic2 mic2On | echo | 80 80%"},
		// SC LIVE 4 with the second input on AUX
		{`{"micFx":"reverb","micFx2":"echo","micFx2Amount":80,"mic2Aux":true}`, "mic micOn | echo | 80 80%"},
		{`{"micFx":"echo","micFx2":"reverb","micFx2Amount":80,"mic2Aux":true}`, "mic micOn micEcho | reverb | 80 80%"},
	} {
		out, err := exec.Command(node, "-e", script, c.v).CombinedOutput()
		if err != nil || string(out) != c.want {
			t.Errorf("%s\n got %q (%v)\nwant %q", c.v, out, err, c.want)
		}
	}
	// the SC LIVE 2 has one microphone: its page is as it was, whatever the file says about a second one
	v := `{"micFx":"reverb","micFx2":"echo","micFx2Amount":80}`
	if out, err := exec.Command(node, "-e", script, v, "sclive2").CombinedOutput(); err != nil || string(out) != "mic micOn | echo | 80 80%" {
		t.Errorf("SC LIVE 2: %q (%v)", out, err)
	}
}
