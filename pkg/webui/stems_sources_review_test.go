package webui

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// Review round for the player's Stems source label (lane deck-stems): a restarted server, failed and long scans, two files for
// one track. The tests that need the label memory and incomplete scans are in stems_source_memory_test.go.

type ssFull struct {
	Version   int                          `json:"version"`
	Epoch     string                       `json:"epoch"`
	Ready     bool                         `json:"ready"`
	Libraries map[string]map[string]string `json:"libraries"`
	Origins   map[string]map[string]string `json:"origins"`
}

// getQuery asks for /v1/enginex/stems/sources<query> (query includes the leading "?").
func (g *ssRig) getQuery(t *testing.T, query string) (int, ssFull) {
	t.Helper()
	w := httptest.NewRecorder()
	g.s.ServeHTTP(w, smReq("GET", "/v1/enginex/stems/sources"+query, "", ""))
	var r ssFull
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
			t.Fatalf("bad json %q: %v", w.Body.String(), err)
		}
	}
	return w.Code, r
}

func TestStemsSourcesAnotherServerProcessIsNotMistakenForTheOldOne(t *testing.T) {
	old := newSSRig(t)
	old.get(t, "")
	old.waitScan(t)
	_, o := old.getQuery(t, "")
	fresh := newSSRig(t)
	fresh.set(func() {
		fresh.files = []stems.StemFileInfo{{LibraryUUID: "AAAA-1", TrackID: 7, Engine: stems.EngineOfficial}}
	})
	fresh.get(t, "")
	fresh.waitScan(t)
	_, f := fresh.getQuery(t, "")
	// The trap: both servers count their changes from 1, so the version number alone cannot tell them apart.
	if o.Version != 1 || f.Version != 1 || o.Libraries["aaaa-1"]["7"] != "htdemucs" || f.Libraries["aaaa-1"]["7"] != "engine" {
		t.Fatalf("setup: old %+v, fresh %+v", o, f)
	}
	if o.Epoch == "" || f.Epoch == "" || o.Epoch == f.Epoch {
		t.Fatalf("epochs must name the process: old %q, fresh %q", o.Epoch, f.Epoch)
	}
	// The deck still holds the old server's version and epoch: it must get the new labels, not "unchanged".
	code, r := fresh.getQuery(t, "?since=1&epoch="+o.Epoch)
	if code != 200 || r.Libraries["aaaa-1"]["7"] != "engine" {
		t.Fatalf("stale deck got %d %+v, want 200 with the new labels", code, r)
	}
	if code, _ := fresh.getQuery(t, "?since=1&epoch="+f.Epoch); code != 204 {
		t.Fatalf("matching version and epoch = %d, want 204", code)
	}
	if code, _ := fresh.getQuery(t, "?since=1&epoch="); code != 200 {
		t.Fatalf("empty epoch = %d, want 200 (a deck that has not heard from the server yet)", code)
	}
	if code, _ := fresh.getQuery(t, "?since=1"); code != 204 {
		t.Fatalf("a caller without an epoch is compared by version alone: %d, want 204", code)
	}
}

func TestStemsSourcesFailedScansBackOff(t *testing.T) {
	g := newSSRig(t)
	g.set(func() { g.err = fmt.Errorf("db busy") })
	g.get(t, "")
	g.waitScan(t)
	// After one failure the gap doubles to 30 s: 16 s later is too early, 31 s is not.
	g.set(func() { g.now = g.now.Add(16 * time.Second) })
	g.get(t, "")
	time.Sleep(20 * time.Millisecond)
	if got := g.calls.Load(); got != 1 {
		t.Fatalf("scans = %d: a failed scan must wait longer than the normal gap", got)
	}
	g.set(func() { g.now = g.now.Add(15 * time.Second) })
	g.get(t, "")
	g.waitScan(t)
	if got := g.calls.Load(); got != 2 {
		t.Fatalf("scans = %d, want 2 after 31 s", got)
	}
}

func TestStemsSourcesGapGrowsWithTheScanDuration(t *testing.T) {
	g := newSSRig(t)
	// The scan that just ended took a minute.
	g.s.stemsSrc.took = func() time.Duration { return time.Minute }
	g.get(t, "")
	g.waitScan(t)
	// A change comes in: a scan that took 60 s is not started again within 4 x 60 s of its start.
	g.set(func() { g.sig = "b"; g.now = g.now.Add(239 * time.Second) })
	g.get(t, "")
	time.Sleep(20 * time.Millisecond)
	if got := g.calls.Load(); got != 1 {
		t.Fatalf("a 60 s scan was repeated after 239 s (scans = %d)", got)
	}
	g.set(func() { g.now = g.now.Add(2 * time.Second) }) // 241 s
	g.get(t, "")
	g.waitScan(t)
	if got := g.calls.Load(); got != 2 {
		t.Fatalf("scans = %d, want 2", got)
	}
}

func TestStemsSourcesNewestFileOfATrackIsTheOneInUse(t *testing.T) {
	older := stems.StemFileInfo{LibraryUUID: "u", TrackID: 5, Engine: stems.EngineStock, MTimeUnix: 100, Filename: "5 aaa.stems"}
	newer := stems.StemFileInfo{LibraryUUID: "u", TrackID: 5, Engine: stems.EngineHTDemucs, MTimeUnix: 200, Filename: "5 bbb.stems"}
	for _, rows := range [][]stems.StemFileInfo{{older, newer}, {newer, older}} {
		if got := stemsSourcesFromFiles(rows)["u"]["5"]; got != "htdemucs" {
			t.Fatalf("rows %v: tag = %q, want the newest file's htdemucs", rows, got)
		}
	}
	older.Engine, newer.Engine = stems.EngineHTDemucs, stems.EngineStock
	for _, rows := range [][]stems.StemFileInfo{{older, newer}, {newer, older}} {
		if got := stemsSourcesFromFiles(rows)["u"]["5"]; got != "stock" {
			t.Fatalf("rows %v: tag = %q, want the newest file's stock", rows, got)
		}
	}
	// The same time: the file name decides, in any order.
	older.MTimeUnix, newer.MTimeUnix = 300, 300
	older.Engine, newer.Engine = stems.EngineHPSS, stems.EngineOfficial
	for _, rows := range [][]stems.StemFileInfo{{older, newer}, {newer, older}} {
		if got := stemsSourcesFromFiles(rows)["u"]["5"]; got != "hpss" {
			t.Fatalf("rows %v: tag = %q, want hpss (smaller file name)", rows, got)
		}
	}
	// A newest file of an unknown maker hides no older file's label: it says nothing, and so does the track.
	older.MTimeUnix, newer.MTimeUnix = 100, 200
	older.Engine, newer.Engine = stems.EngineHTDemucs, "mystery"
	if got := stemsSourcesFromFiles([]stems.StemFileInfo{older, newer})["u"]["5"]; got != "" {
		t.Fatalf("tag = %q, want none while the file in use has an unknown maker", got)
	}
}

// --- fix round after the Task 153 review: queue identity needs the origin of Engine DJ Desktop exports, and failures stay listed ---

func TestStemsSourcesCarryTheOriginOfAnEngineDJDesktopExport(t *testing.T) {
	g := newSSRig(t)
	g.set(func() {
		g.files = []stems.StemFileInfo{
			// "88 <desktop uuid>.stems" for library AAAA-1's track 3: Engine names that track's render job "88 <desktop uuid>"
			{LibraryUUID: "AAAA-1", TrackID: 3, Engine: stems.EngineDesktop, OriginTrackID: 88, OriginDatabaseUUID: "DESK-UUID", MTimeUnix: 5},
			// named after itself: no origin to report
			{LibraryUUID: "AAAA-1", TrackID: 7, Engine: stems.EngineHTDemucs, OriginTrackID: 7, OriginDatabaseUUID: "AAAA-1", MTimeUnix: 5},
			{LibraryUUID: "AAAA-1", TrackID: 8, Engine: stems.EngineStock, MTimeUnix: 5},
		}
	})
	g.get(t, "")
	g.waitScan(t)
	_, r := g.getQuery(t, "")
	want := map[string]map[string]string{"aaaa-1": {"3": "88 desk-uuid"}}
	if r.Version != 1 || fmt.Sprint(r.Origins) != fmt.Sprint(want) {
		t.Fatalf("origins = %v (version %d), want %v", r.Origins, r.Version, want)
	}
	// A change of the origin alone, with the same label, is a new version: the deck must hear about it.
	g.set(func() {
		g.sig = "b"
		g.now = g.now.Add(time.Minute)
		g.files[0].OriginDatabaseUUID = "OTHER-DESK"
	})
	g.get(t, "")
	g.waitScan(t)
	if code, _ := g.getQuery(t, "?since=1"); code != 200 {
		t.Fatalf("since=1 after an origin change = %d, want 200", code)
	}
	_, r = g.getQuery(t, "")
	if r.Version != 2 || r.Origins["aaaa-1"]["3"] != "88 other-desk" {
		t.Fatalf("after the change: version %d, origins %v", r.Version, r.Origins)
	}
}

func TestStemsRequestCarriesTheOriginOfAnEngineDJDesktopExport(t *testing.T) {
	g := newSMRig(t)
	// Track 3 of the USB library has the Stems file "88 <desktop uuid>.stems"; track 1 has one named after itself.
	code, resp := g.post(t, fmt.Sprintf(`{"action":"recalculate","items":[{"libraryUuid":%q,"trackId":3},{"libraryUuid":%q,"trackId":1}]}`, smUSBUUID, smUSBUUID))
	if code != 200 || len(resp.Queued) != 2 {
		t.Fatalf("post = %d %+v", code, resp)
	}
	w := g.do(smReq("GET", "/api/stems/requests", "", ""))
	var list struct {
		Requests []struct {
			TrackID       int64  `json:"trackId"`
			OriginTrackID int64  `json:"originTrackId"`
			OriginUUID    string `json:"originUuid"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Requests) != 2 {
		t.Fatalf("requests = %s (%v)", w.Body.String(), err)
	}
	for _, q := range list.Requests {
		switch q.TrackID {
		case 3:
			if q.OriginTrackID != 88 || q.OriginUUID != smDesktop {
				t.Fatalf("desktop export carries origin %d %q, want 88 %q", q.OriginTrackID, q.OriginUUID, smDesktop)
			}
		case 1:
			if q.OriginTrackID != 0 || q.OriginUUID != "" {
				t.Fatalf("a Stems file named after its own track carries origin %d %q", q.OriginTrackID, q.OriginUUID)
			}
		default:
			t.Fatalf("unexpected request %+v", q)
		}
	}
}

func TestStemsRequestListKeepsFailuresWhenItIsFull(t *testing.T) {
	g := newSMRig(t)
	st := &g.s.stemsMgr
	st.mu.Lock()
	st.reqs = append(st.reqs, stemsRequest{ID: "early", Action: "recalculate", LibraryUUID: "x", TrackID: 1, Title: "FIRST", Status: "failed", Reason: "render_not_started"})
	for i := 0; i < maxStemsRequests-1; i++ {
		st.reqs = append(st.reqs, stemsRequest{ID: fmt.Sprintf("d%d", i), Action: "recalculate", LibraryUUID: "x", TrackID: int64(i + 2), Status: "done"})
	}
	st.mu.Unlock()
	// One more request: the list is over its limit by one, and the oldest request is the failed one.
	code, resp := g.post(t, fmt.Sprintf(`{"action":"recalculate","items":[{"libraryUuid":%q,"trackId":2}]}`, smUSBUUID))
	if code != 200 || len(resp.Queued) != 1 {
		t.Fatalf("post = %d %+v", code, resp)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.reqs) != maxStemsRequests {
		t.Fatalf("list holds %d requests, want %d", len(st.reqs), maxStemsRequests)
	}
	ids := func(id string) bool {
		return slices.ContainsFunc(st.reqs, func(q stemsRequest) bool { return q.ID == id })
	}
	if !ids("early") {
		t.Fatal("the early failed request was dropped before the done ones")
	}
	if ids("d0") {
		t.Fatal("the oldest done request is still there")
	}
}
