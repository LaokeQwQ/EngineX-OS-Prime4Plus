package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// Review round for the player's Stems source label (lane deck-stems), part 2: a scan that could not read every library,
// and labels that must outlive the 64 render receipts stems-processor keeps.

func TestStemsSourcesIncompleteScanKeepsUnreadLibrariesAndIsRetriedWithBackoff(t *testing.T) {
	g := newSSRig(t)
	g.set(func() {
		g.files = []stems.StemFileInfo{
			{LibraryUUID: "AAAA-1", TrackID: 7, Engine: stems.EngineHTDemucs},
			{LibraryUUID: "BBBB-2", TrackID: 1, Engine: stems.EngineHPSS},
		}
	})
	g.get(t, "")
	g.waitScan(t)
	// A scan that read only library A: B's database was busy.
	g.set(func() {
		g.sig = "b"
		g.now = g.now.Add(time.Minute)
		g.err = errStemsScanIncomplete
		g.files = []stems.StemFileInfo{{LibraryUUID: "AAAA-1", TrackID: 7, Engine: stems.EngineOfficial}}
	})
	g.get(t, "")
	g.waitScan(t)
	_, r := g.getQuery(t, "")
	if r.Version != 2 || r.Libraries["aaaa-1"]["7"] != "engine" || r.Libraries["bbbb-2"]["1"] != "hpss" {
		t.Fatalf("after the incomplete scan = %+v: A is replaced, B keeps its labels", r)
	}
	calls := g.calls.Load()
	// Not final: the same signature is scanned again once the gap has passed, and the gap doubled (30 s, not 15 s).
	g.set(func() { g.now = g.now.Add(29 * time.Second) })
	g.get(t, "")
	time.Sleep(20 * time.Millisecond)
	if got := g.calls.Load(); got != calls {
		t.Fatalf("an incomplete scan was retried after 29 s (%d more scans)", got-calls)
	}
	g.set(func() {
		g.now = g.now.Add(2 * time.Second)
		g.err = nil
		g.files = []stems.StemFileInfo{
			{LibraryUUID: "AAAA-1", TrackID: 7, Engine: stems.EngineOfficial},
			{LibraryUUID: "BBBB-2", TrackID: 1, Engine: stems.EngineOfficial},
		}
	})
	g.get(t, "")
	g.waitScan(t)
	_, r = g.getQuery(t, "")
	if r.Version != 3 || r.Libraries["bbbb-2"]["1"] != "engine" {
		t.Fatalf("after the retry = %+v", r)
	}
	// Now it is final: nothing more is scanned while the signature stays.
	calls = g.calls.Load()
	for i := 0; i < 3; i++ {
		g.set(func() { g.now = g.now.Add(10 * time.Minute) })
		g.get(t, "")
	}
	time.Sleep(20 * time.Millisecond)
	if got := g.calls.Load(); got != calls {
		t.Fatalf("a complete scan was repeated %d times with an unchanged signature", got-calls)
	}
}

// --- the label memory ---

func memFile(name string, engine, model string, size, mtime int64) stems.StemFileInfo {
	return stems.StemFileInfo{LibraryUUID: "AAAA-1", Filename: name, TrackID: 1, Engine: engine, Model: model, SizeBytes: size, MTimeUnix: mtime}
}

func TestStemSourceMemoryKeepsTheMakerAfterTheReceiptRolledOver(t *testing.T) {
	dir := t.TempDir()
	mem := loadStemSourceMemory(dir)
	files := []stems.StemFileInfo{memFile("1 x.stems", stems.EngineHTDemucs, "htdemucs_ft", 100, 5000)}
	if !mem.reconcile(files, true) {
		t.Fatal("a newly labelled file must change the memory")
	}
	mem.save(dir)
	if again := mem.reconcile(files, true); again {
		t.Fatal("the same scan twice must not change the memory")
	}

	// Many renders later the receipt is gone: the scan takes the file for the deck's own Engine's.
	loaded := loadStemSourceMemory(dir)
	rolled := []stems.StemFileInfo{memFile("1 x.stems", stems.EngineStock, "", 100, 5000)}
	loaded.reconcile(rolled, true)
	if got := stems.SourceTag(rolled[0]); got != "htdemucs:htdemucs_ft" {
		t.Fatalf("tag after the receipt rolled over = %q, want the remembered htdemucs:htdemucs_ft", got)
	}
	// FAT rounds modification times to 2 s.
	slack := []stems.StemFileInfo{memFile("1 x.stems", stems.EngineStock, "", 100, 5002)}
	loaded.reconcile(slack, true)
	if got := stems.SourceTag(slack[0]); got != "htdemucs:htdemucs_ft" {
		t.Fatalf("tag with 2 s of rounding = %q", got)
	}
	// A different file under the same name (re-rendered by the deck's own Engine) is not the remembered one.
	other := []stems.StemFileInfo{memFile("1 x.stems", stems.EngineStock, "", 101, 5000)}
	if !loaded.reconcile(other, true) {
		t.Fatal("forgetting a replaced file changes the memory")
	}
	if got := stems.SourceTag(other[0]); got != "stock" {
		t.Fatalf("tag of a replaced file = %q, want stock", got)
	}
	if got := loaded.entries(); got != 0 {
		t.Fatalf("entries after the file was replaced = %d", got)
	}
	touched := loadStemSourceMemory(dir)
	late := []stems.StemFileInfo{memFile("1 x.stems", stems.EngineStock, "", 100, 5003)}
	touched.reconcile(late, true)
	if got := stems.SourceTag(late[0]); got != "stock" {
		t.Fatalf("tag with a 3 s difference = %q, want stock (not the same file)", got)
	}
}

func TestStemSourceMemoryForgetsGoneFilesOnlyAfterACompleteScan(t *testing.T) {
	mem := newStemSourceMemory()
	two := []stems.StemFileInfo{
		memFile("1 x.stems", stems.EngineHTDemucs, "", 10, 1),
		memFile("2 x.stems", stems.EngineOfficial, "", 10, 1),
	}
	mem.reconcile(two, true)
	if mem.entries() != 2 {
		t.Fatalf("entries = %d", mem.entries())
	}
	one := []stems.StemFileInfo{memFile("1 x.stems", stems.EngineHTDemucs, "", 10, 1)}
	if mem.reconcile(one, false) || mem.entries() != 2 {
		t.Fatalf("an incomplete scan forgot a file: %d entries", mem.entries())
	}
	if !mem.reconcile(one, true) || mem.entries() != 1 {
		t.Fatalf("a complete scan keeps a gone file: %d entries", mem.entries())
	}
	// A library that did not take part in the scan keeps what it had.
	mem.Libs["zzzz"] = map[string]stemSourceMemo{"9 x.stems": {Engine: stems.EngineHPSS, Size: 1, MTime: 1}}
	mem.reconcile(one, true)
	if mem.Libs["zzzz"]["9 x.stems"].Engine != stems.EngineHPSS {
		t.Fatal("a stick that is not mounted lost its labels")
	}
	// Blocked rows (twin or linked libraries) and rows without a library are never remembered.
	blocked := memFile("3 x.stems", stems.EngineHTDemucs, "", 10, 1)
	blocked.BlockedReason = stems.BlockedTwinLibrary
	nolib := memFile("4 x.stems", stems.EngineHTDemucs, "", 10, 1)
	nolib.LibraryUUID = ""
	before := mem.entries()
	mem.reconcile([]stems.StemFileInfo{blocked, nolib}, false)
	if mem.entries() != before {
		t.Fatalf("blocked or library-less rows were remembered")
	}
}

func TestStemSourceMemoryIsBoundedAndSurvivesABrokenFile(t *testing.T) {
	dir := t.TempDir()
	for _, content := range []string{"", "not json", `{"v":99,"libs":{"a":{"x":{"e":"hpss"}}}}`, `{"v":1}`} {
		if err := os.WriteFile(filepath.Join(dir, stemSourceMemoryName), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if m := loadStemSourceMemory(dir); m == nil || m.Libs == nil || m.entries() != 0 {
			t.Fatalf("content %q gave %+v, want an empty memory", content, m)
		}
	}
	// Past the limit, sticks that are not in this scan go first.
	m := newStemSourceMemory()
	m.Libs["old-stick"] = map[string]stemSourceMemo{}
	for i := 0; i <= stemSourceMemoryMaxEntries; i++ {
		m.Libs["old-stick"][fmt.Sprintf("%d x.stems", i)] = stemSourceMemo{Engine: stems.EngineHPSS, Size: 1, MTime: 1}
	}
	m.reconcile([]stems.StemFileInfo{memFile("1 x.stems", stems.EngineHTDemucs, "", 10, 1)}, true)
	if m.entries() != 1 || m.Libs["aaaa-1"]["1 x.stems"].Engine != stems.EngineHTDemucs {
		t.Fatalf("entries = %d: the stick in use must stay and the absent one go", m.entries())
	}
}

// --- the real scan over real library fixtures ---

func labelsOf(files []stems.StemFileInfo) map[string]map[string]string {
	return stemsSourcesFromFiles(files)
}

func TestStemsSourcesScanLabelsSurviveTheReceiptHistoryAndTrackTheFile(t *testing.T) {
	g := newSMRig(t)
	ctx := context.Background()
	usb := strings.ToLower(smUSBUUID)
	files, err := g.s.stemsSourcesScanFn(ctx)
	if err != nil {
		t.Fatalf("scan error: %v", err)
	}
	got := labelsOf(files)
	if got[usb]["1"] != "htdemucs" || got[usb]["2"] != "stock" || got[usb]["3"] != "desktop" || got[strings.ToLower(smSDUUID)]["1"] != "stock" {
		t.Fatalf("labels = %v", got)
	}
	// stems-processor keeps only the newest 64 receipts: here the history no longer has this render.
	if err := os.WriteFile(filepath.Join(g.state, stems.RenderHistoryName), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Without the memory this row reads "stock" (shown as "Deck").
	files, err = g.s.stemsSourcesScanFn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := labelsOf(files); got[usb]["1"] != "htdemucs" || got[usb]["3"] != "desktop" || got[usb]["2"] != "stock" {
		t.Fatalf("labels after the receipt history rolled over = %v", got)
	}
	if _, err := os.Stat(filepath.Join(g.state, stemSourceMemoryName)); err != nil {
		t.Fatalf("memory file: %v", err)
	}
	// A restart reads the memory back.
	g.s.stemsSrc.mem, g.s.stemsSrc.memDir = nil, ""
	files, _ = g.s.stemsSourcesScanFn(ctx)
	if got := labelsOf(files); got[usb]["1"] != "htdemucs" {
		t.Fatalf("labels after a restart = %v", got)
	}
	// The deck's own Engine renders the track again: a new file under the same name is not the remembered one.
	stem := filepath.Join(g.usb, smDeckStem)
	if err := os.WriteFile(stem, []byte("a different render, longer than before"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, _ = g.s.stemsSourcesScanFn(ctx)
	if got := labelsOf(files); got[usb]["1"] != "stock" {
		t.Fatalf("labels after a re-render = %v, want stock", got)
	}
	// A file that was replaced is forgotten at once; a file that is deleted is forgotten by the next complete scan.
	onDisk := func() stemSourceMemory {
		var m stemSourceMemory
		b, err := os.ReadFile(filepath.Join(g.state, stemSourceMemoryName))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("memory file: %v", err)
		}
		return m
	}
	if _, ok := onDisk().Libs[usb][smDeckStem]; ok {
		t.Fatalf("the replaced file is still remembered: %+v", onDisk())
	}
	if _, ok := onDisk().Libs[usb][smDeskStem]; !ok {
		t.Fatalf("the Desktop file is not remembered: %+v", onDisk())
	}
	if err := os.Remove(filepath.Join(g.usb, smDeskStem)); err != nil {
		t.Fatal(err)
	}
	g.s.stemsSourcesScanFn(ctx)
	if _, ok := onDisk().Libs[usb][smDeskStem]; ok {
		t.Fatalf("a deleted file is still remembered: %+v", onDisk())
	}
}

func TestStemsSourcesScanWithAnUnreadableDatabaseIsIncompleteAndKeepsTheOthers(t *testing.T) {
	g := newSMRig(t)
	ctx := context.Background()
	if _, err := g.s.stemsSourcesScanFn(ctx); err != nil {
		t.Fatalf("healthy scan: %v", err)
	}
	// Engine holds the stick's database busy (here: it is unreadable).
	mdb := filepath.Join(g.media, "USB_DJ", "Engine Library", "Database2", "m.db")
	if err := os.WriteFile(mdb, []byte("this is not a database"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := g.s.stemsSourcesScanFn(ctx)
	if err != errStemsScanIncomplete {
		t.Fatalf("scan error = %v, want errStemsScanIncomplete", err)
	}
	if got := labelsOf(files); len(got[strings.ToLower(smUSBUUID)]) != 0 || got[strings.ToLower(smSDUUID)]["1"] != "stock" {
		t.Fatalf("labels = %v: the unreadable stick has none, the SD card still has its own", got)
	}
	// The same scan through the cache: the old labels of the unreadable stick stay and the scan is not final.
	c := &stemsSourceCache{}
	c.finish("a", []stems.StemFileInfo{
		{LibraryUUID: smUSBUUID, TrackID: 1, Engine: stems.EngineHTDemucs},
		{LibraryUUID: smSDUUID, TrackID: 1, Engine: stems.EngineStock},
	}, nil, 0)
	c.finish("b", files, err, 0)
	if c.libs[strings.ToLower(smUSBUUID)]["1"] != "htdemucs" || c.hasSig {
		t.Fatalf("after the incomplete scan: libs %v, hasSig %v", c.libs, c.hasSig)
	}
}

func TestStemsSourcesStemFilesThatNameNoTrackDoNotMakeEveryScanIncomplete(t *testing.T) {
	g := newSMRig(t)
	// A third stick holds only a file whose name names no track: nothing ever reads its database, so it has no UUID.
	odd := smDrive(t, g.media, "USB_ODD", "55555555-aaaa-bbbb-cccc-666666666666", `INSERT INTO Track(id) VALUES(1)`)
	if err := os.WriteFile(filepath.Join(odd, "mystery.stems"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := g.s.stemsSourcesScanFn(context.Background()); err != nil {
		t.Fatalf("scan error = %v, want none", err)
	}
}

func TestStemsRequestTrimDropsFailuresOnlyWhenNoDoneRequestIsLeftAndNeverUnfinishedOnes(t *testing.T) {
	st := &stemsManagerState{}
	has := func(id string) bool {
		return slices.ContainsFunc(st.reqs, func(q stemsRequest) bool { return q.ID == id })
	}
	st.reqs = append(st.reqs, stemsRequest{ID: "f1", Status: "failed"}, stemsRequest{ID: "s1", Status: "skipped"}, stemsRequest{ID: "p1", Status: "pending"})
	for i := 0; i < maxStemsRequests-2; i++ {
		st.reqs = append(st.reqs, stemsRequest{ID: fmt.Sprintf("r%d", i), Status: "running"})
	}
	st.trim() // 201 requests and no done one: the oldest failure goes, nothing unfinished does
	if has("f1") || !has("s1") || !has("p1") || len(st.reqs) != maxStemsRequests {
		t.Fatalf("after trim: %d requests, f1=%v s1=%v p1=%v", len(st.reqs), has("f1"), has("s1"), has("p1"))
	}
	// Only unfinished requests: nothing may go, even over the limit.
	st = &stemsManagerState{}
	for i := 0; i < maxStemsRequests+5; i++ {
		st.reqs = append(st.reqs, stemsRequest{ID: fmt.Sprintf("p%d", i), Status: "pending"})
	}
	st.trim()
	if len(st.reqs) != maxStemsRequests+5 {
		t.Fatalf("trim dropped pending requests: %d left", len(st.reqs))
	}
}

func TestStemFileOriginIsReportedOnlyWhenTheFileNamesAnotherLibraryOrNumber(t *testing.T) {
	cases := []struct {
		name string
		f    stems.StemFileInfo
		id   int64
		uuid string
	}{
		{"desktop export", stems.StemFileInfo{TrackID: 3, LibraryUUID: "AAAA", OriginTrackID: 88, OriginDatabaseUUID: "DESK"}, 88, "desk"},
		{"same library, other number", stems.StemFileInfo{TrackID: 3, LibraryUUID: "AAAA", OriginTrackID: 4, OriginDatabaseUUID: "aaaa"}, 4, "aaaa"},
		{"named after itself", stems.StemFileInfo{TrackID: 3, LibraryUUID: "AAAA", OriginTrackID: 3, OriginDatabaseUUID: "aaaa"}, 0, ""},
		{"no origin in the name", stems.StemFileInfo{TrackID: 3, LibraryUUID: "AAAA"}, 0, ""},
		{"origin without a library", stems.StemFileInfo{TrackID: 3, LibraryUUID: "AAAA", OriginTrackID: 9}, 0, ""},
	}
	for _, c := range cases {
		if id, uuid := stemFileOrigin(c.f); id != c.id || uuid != c.uuid {
			t.Errorf("%s: origin = %d %q, want %d %q", c.name, id, uuid, c.id, c.uuid)
		}
	}
}

func TestStemSourceMemoryKeepsHTDemucsOnDesktopExportedTrackAfterRollover(t *testing.T) {
	g := newSMRig(t)
	ctx := context.Background()
	usb := strings.ToLower(smUSBUUID)
	usbLib := filepath.Join(g.media, "USB_DJ", "Engine Library")
	now := time.Now()
	// Make track 3 (exported from Engine DJ Desktop, filename "88 <smDesktop>.stems")
	// freshly rendered on the deck with an untagged HTDemucs receipt + hook placement log.
	deskPath := filepath.Join(g.usb, smDeskStem)
	if err := os.WriteFile(deskPath, []byte("htdemucs-rendered-"+smDeskStem), 0o644); err != nil {
		t.Fatal(err)
	}
	stamp := now.Add(-10 * time.Second)
	if err := os.Chtimes(deskPath, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(deskPath)
	if err != nil {
		t.Fatal(err)
	}
	rc, _ := json.Marshal([]map[string]any{
		{
			"engine":      "htdemucs",
			"backend":     "htdemucs",
			"model":       "htdemucs",
			"target":      "server",
			"host":        "mac.local",
			"startedAt":   now.Add(-20 * time.Second).Unix(),
			"completedAt": now.Add(-11 * time.Second).Unix(),
		},
	})
	if err := os.WriteFile(filepath.Join(g.state, stems.RenderHistoryName), rc, 0o644); err != nil {
		t.Fatal(err)
	}
	logLine := fmt.Sprintf("%d\t%d\t%d\t%s\n",
		stamp.Unix(), fi.Size(), stamp.Unix(), filepath.Join(usbLib, "88 "+smDesktop))
	if err := os.WriteFile(filepath.Join(g.state, stems.RenderedLogName), []byte(logLine), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := g.s.stemsSourcesScanFn(ctx)
	if err != nil {
		t.Fatalf("scan error: %v", err)
	}
	if got := labelsOf(files)[usb]["3"]; got != "htdemucs" {
		t.Fatalf("fresh Desktop-exported track rendered on deck = %q, want htdemucs", got)
	}

	// Receipt history + hook log roll over / clear out: heuristic scan falls back to "desktop",
	// so memory must preserve "htdemucs" on BOTH deck scan (reconcile) and Stems Manager (fill).
	if err := os.WriteFile(filepath.Join(g.state, stems.RenderHistoryName), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(g.state, stems.RenderedLogName)); err != nil {
		t.Fatal(err)
	}
	files, err = g.s.stemsSourcesScanFn(ctx)
	if err != nil {
		t.Fatalf("post-rollover scan error: %v", err)
	}
	if got := labelsOf(files)[usb]["3"]; got != "htdemucs" {
		t.Fatalf("after rollover deck label = %q, want htdemucs (must not overwrite with desktop)", got)
	}
	if f := g.files(t, "")["USB_DJ/"+smDeskStem]; f.Engine != stems.EngineHTDemucs {
		t.Fatalf("after rollover Stems Manager engine = %q (%q), want htdemucs", f.Engine, f.EngineLabel)
	}

	// If Engine DJ Desktop later overwrites the .stems file (different size), label reverts to "desktop".
	if err := os.WriteFile(deskPath, []byte("desktop-reexported-different-size"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err = g.s.stemsSourcesScanFn(ctx)
	if err != nil {
		t.Fatalf("post-replace scan error: %v", err)
	}
	if got := labelsOf(files)[usb]["3"]; got != stems.EngineDesktop {
		t.Fatalf("after Desktop overwrite = %q, want desktop", got)
	}
	if f := g.files(t, "")["USB_DJ/"+smDeskStem]; f.Engine != stems.EngineDesktop {
		t.Fatalf("after Desktop overwrite Stems Manager = %q, want desktop", f.Engine)
	}
}

func TestStemsSourcesSignatureTracksRenderedLog(t *testing.T) {
	g := newSMRig(t)
	sig1 := g.s.stemsSourcesSignature()
	p := filepath.Join(g.state, stems.RenderedLogName)
	if err := os.WriteFile(p, []byte("1000\t10\t1000\t/tmp/1 a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sig2 := g.s.stemsSourcesSignature()
	if sig1 == sig2 {
		t.Fatalf("signature did not change after creating %s: %q", stems.RenderedLogName, sig1)
	}
	if err := os.WriteFile(p, []byte("1000\t10\t1000\t/tmp/1 a\n1001\t20\t1001\t/tmp/2 b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sig3 := g.s.stemsSourcesSignature()
	if sig2 == sig3 {
		t.Fatalf("signature did not change after appending %s: %q", stems.RenderedLogName, sig2)
	}
}
