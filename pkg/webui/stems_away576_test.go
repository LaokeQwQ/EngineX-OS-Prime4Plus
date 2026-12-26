package webui

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// #576: the deck's Stems helper has to know that it makes a list: only then a song waits for the computer as long as it takes.
func TestTheListIsMarkedWhileItIsMade(t *testing.T) {
	g := newOldRig(t)
	mark := stemsListMark()
	there := func(want bool, when string) {
		t.Helper()
		if _, err := os.Stat(mark); (err == nil) != want {
			t.Fatalf("%s: mark there %v, want %v", when, err == nil, want)
		}
	}
	os.MkdirAll(filepath.Dir(mark), 0o755)
	os.WriteFile(mark, nil, 0o644) // left behind by the service before a restart, whose list is gone with it
	g.next("?left=0")
	there(false, "nothing is asked for")
	g.recalc("recalculate", 1, 2)
	a := g.next("?left=0")
	there(true, "the first song goes to the deck")
	g.engineDeletes(smDeckStem)
	g.report(a, "done", "render_started")
	b := g.next("?left=1")
	g.engineDeletes(smOwnStem)
	g.report(b, "done", "render_started")
	g.next("?left=2")
	there(true, "both are in Engine's queue")
	g.made(smDeckStem)
	g.next("?left=1")
	there(true, "one is left")
	g.made(smOwnStem)
	g.next("?left=0")
	there(false, "all are made")
}

// Engine makes one song at a time. A list that waits for its computer would hold up what the DJ asks for at the deck itself.
func TestAListThatWaitsLetsTheDJsOwnSongThrough(t *testing.T) {
	g := newOldRig(t)
	old := stems.AwayNote
	stems.AwayNote = filepath.Join(t.TempDir(), "away.json")
	t.Cleanup(func() { stems.AwayNote = old })
	there := func(want bool, when string) {
		t.Helper()
		if _, err := os.Stat(stemsListMark()); (err == nil) != want {
			t.Fatalf("%s: the list waits %v, want %v", when, err == nil, want)
		}
	}
	g.recalc("recalculate", 1, 2)
	a := g.next("?left=0")
	g.engineDeletes(smDeckStem)
	g.report(a, "done", "render_started")
	b := g.next("?left=1")
	g.engineDeletes(smOwnStem)
	g.report(b, "done", "render_started")
	g.next("?left=3")
	there(true, "one of the DJ's own stands behind them, the computer is there")
	os.WriteFile(stems.AwayNote, fmt.Appendf(nil, `{"since":1,"pid":%d}`, os.Getpid()), 0o644)
	g.next("?left=2")
	there(true, "the computer is gone, only songs of the list are in the queue")
	g.next("?left=3")
	there(false, "one of the DJ's own stands behind a song that waits")
	os.Remove(stems.AwayNote) // the deck makes the first song itself
	g.made(smDeckStem)
	g.next("?left=2")
	there(false, "the list's second song comes before the DJ's")
	g.made(smOwnStem)
	g.next("?left=1")
	g.next("?left=0")
	there(false, "all are made")
	g.recalc("recalculate", 1)
	g.next("?left=0")
	there(true, "a new list")
}

// A song that came to the deck while the DJ loaded another one was marked as failed ("a deck's state is unknown"), and its Stems were
// not made. In a run with 150-second songs in the real Engine, a DJ who loaded two decks lost one song in three.
func TestASongWaitsWhileTheDJLoads(t *testing.T) {
	g := newOldRig(t)
	g.recalc("recalculate", 1, 2)
	a := g.next("?left=0")
	g.report(a, "failed", "deck_unknown")
	if q := g.next("?left=0"); q != nil {
		t.Fatalf("handed over again at once: %+v", q)
	}
	st := &g.s.stemsMgr
	later := func() {
		st.mu.Lock()
		defer st.mu.Unlock()
		for i := range st.reqs {
			st.reqs[i].notBefore = time.Time{}
		}
	}
	later()
	b := g.next("?left=0")
	if b == nil || b.ID != a.ID {
		t.Fatalf("the next look goes to %+v, not to the same song", b)
	}
	g.engineDeletes(smDeckStem)
	g.report(b, "done", "render_started")
	// A deck that never says how it is does not keep a song for ever.
	for i := 0; ; i++ {
		later()
		c := g.next("?left=1")
		if c == nil || c.TrackID != 2 {
			t.Fatalf("look %d: %+v", i, c)
		}
		g.report(c, "failed", "deck_unknown")
		w := g.do(smReq("GET", "/api/stems/requests", "", ""))
		var v struct{ Requests []stemsRequest }
		json.Unmarshal(w.Body.Bytes(), &v)
		if q := v.Requests[len(v.Requests)-1]; q.Status == "failed" {
			if q.Reason != "deck_unknown" || i != stemsAskAgain {
				t.Fatalf("ended after %d looks with %q", i, q.Reason)
			}
			return
		} else if i > stemsAskAgain {
			t.Fatal("asked for ever")
		}
	}
}

func TestTheConsoleSaysWhatTheSongsWaitFor(t *testing.T) {
	g := newOldRig(t)
	old := stems.AwayNote
	stems.AwayNote = filepath.Join(t.TempDir(), "away.json")
	t.Cleanup(func() { stems.AwayNote = old })
	ask := func() string {
		w := g.do(smReq("GET", "/api/stems/requests", "", ""))
		var v struct{ WaitsFor json.RawMessage }
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return string(v.WaitsFor)
	}
	if got := ask(); got != "" {
		t.Fatalf("nothing waits: %s", got)
	}
	os.WriteFile(stems.AwayNote, fmt.Appendf(nil, `{"since":1766600000,"who":"MacBook-Pro","pid":%d}`, os.Getpid()), 0o644)
	got := ask()
	if got != `{"since":1766600000,"who":"MacBook-Pro"}` {
		t.Fatalf("waits for %s", got)
	}
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := regexp.MustCompile(`(?m)^function renderStemsAway\(.*$`).Find(page)
	texts := regexp.MustCompile(`(?m)^stemsAway\w+:\[.*\],$`).FindAll(page, -1)
	if fn == nil || len(texts) != 2 {
		t.Fatalf("function %v, texts %d", fn != nil, len(texts))
	}
	js := "const T={" + string(texts[0]) + string(texts[1]) + "};for(let lang=0;lang<4;lang++){const b={};const $=()=>b;const t=(k,...a)=>T[k][lang].replace(/\\{(\\d)\\}/g,(_,n)=>a[n]);" + string(fn) +
		";renderStemsAway(" + got + ");if(b.hidden||!b.textContent.includes('MacBook-Pro')||/\\{|undefined/.test(b.textContent))throw new Error(lang+b.textContent);" +
		"renderStemsAway({since:1});if(b.hidden||!b.textContent.includes(T.stemsAwayComputer[lang]))throw new Error(b.textContent);renderStemsAway(undefined);if(!b.hidden||b.textContent)throw new Error('stays')}"
	if out, err := exec.Command(node, "-e", js).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
