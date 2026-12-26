package webui

import (
	"encoding/json"
	"os/exec"
	"regexp"
	"testing"
	"time"
)

func (g *oldRig) progress() *stemsProgress {
	g.t.Helper()
	w := g.do(smReq("GET", "/api/stems/requests", "", ""))
	var v struct{ Progress *stemsProgress }
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		g.t.Fatal(err)
	}
	return v.Progress
}

// ago moves what the service noted into the past, as if the songs had taken that long.
func (g *oldRig) ago(d time.Duration) {
	st := &g.s.stemsMgr
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.waiting {
		st.waiting[i].began = st.waiting[i].began.Add(-d)
	}
	st.run.ended = st.run.ended.Add(-d)
}

// #576: "A progress indication in the web UI would be nice to see the number of processed tracks / ETA."
func TestStemsRunSaysHowManyAreLeftAndHowLong(t *testing.T) {
	g := newOldRig(t)
	if p := g.progress(); p != nil {
		t.Fatalf("nothing is asked for: %+v", p)
	}
	g.recalc("recalculate", 1, 2, 3)
	if p := g.progress(); p == nil || *p != (stemsProgress{Left: 3}) {
		t.Fatalf("asked for: %+v", p)
	}
	a := g.next("?left=0")
	g.engineDeletes(smDeckStem)
	g.report(a, "done", "render_started") // Engine has it; it is not made yet
	b := g.next("?left=1")
	g.engineDeletes(smOwnStem)
	g.report(b, "done", "render_started")
	if p := g.progress(); p == nil || *p != (stemsProgress{Left: 3}) {
		t.Fatalf("two in Engine's queue: %+v", p)
	}
	g.ago(100 * time.Second)
	g.made(smDeckStem)
	c := g.next("?left=1") // the first is through
	if p := g.progress(); p == nil || p.Done != 1 || p.Left != 2 || p.SecondsEach != 100 {
		t.Fatalf("one made: %+v", p)
	}
	g.engineDeletes(smDeskStem)
	g.report(c, "done", "render_started")
	g.ago(60 * time.Second)
	g.made(smOwnStem)
	g.next("?left=1") // the second waited 100 s in the queue and took 60
	if p := g.progress(); p == nil || p.Done != 2 || p.Left != 1 || p.SecondsEach != 80 {
		t.Fatalf("two made: %+v", p)
	}
	g.ago(time.Second)
	g.next("?left=0") // the third fails: Engine is through with it and there is no file
	if p := g.progress(); p != nil {
		t.Fatalf("nothing left: %+v", p)
	}
	st := &g.s.stemsMgr
	if st.run.done != 2 || len(st.run.took) != 2 {
		t.Fatalf("one that failed counts as made: %+v", st.run)
	}
	g.recalc("recalculate", 1)
	if p := g.progress(); p == nil || *p != (stemsProgress{Left: 1}) {
		t.Fatalf("the next run begins at the end of the last: %+v", p)
	}
}

func TestConsoleShowsTheStemsRun(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := regexp.MustCompile(`(?m)^function renderStemsRun\(.*$`).Find(page)
	if fn == nil {
		t.Fatal("the page shows no progress")
	}
	script := `const t=(k,...a)=>k+'('+a.join(',')+')',b={},$=()=>b;` + string(fn) + `
const out=[];for(const p of [undefined,{done:0,left:700},{done:3,left:7,secondsEach:80},{done:3,left:100,secondsEach:95},{done:9,left:1,secondsEach:5}]){renderStemsRun(p);out.push(b.hidden?'hidden':b.textContent)}
process.stdout.write(out.join('\n'))`
	got, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	same(t, "the page", string(got), `hidden
stemsRunN(0,700)
stemsRunN(3,10) · stemsRunMin(10)
stemsRunN(3,103) · stemsRunHours(2,39)
stemsRunN(9,10) · stemsRunMin(1)`)
}
