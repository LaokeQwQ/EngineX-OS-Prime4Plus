package webui

// #470, after the first carry: the work follows the song from the row it leaves to the other one, and never over newer work.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// row reads a row as the carry does.
func (d *carryDeck) row(t *testing.T, stream bool) perfRow {
	t.Helper()
	mdb, id := filepath.Join(d.lib, "Database2/m.db"), 1
	if stream {
		mdb, id = filepath.Join(d.drive, "Database2/m.db"), 4
	}
	rows, err := readPerfRows(context.Background(), mdb, "WHERE t.id = ?", []any{id}, func(string, string) bool { return true })
	if err != nil || len(rows) != 1 {
		t.Fatalf("row %d of %s: %d rows, %v", id, mdb, len(rows), err)
	}
	return rows[0]
}

// streamStatements is what waits for the hook for the streamed row.
func (d *carryDeck) streamStatements() string {
	b, _ := os.ReadFile(filepath.Join(stemsCarryDir, stemsCarryStreamKey("uuid-stick", carryURI)))
	return string(b)
}

// fill runs what waits under key on row id of db, as the hook does when Engine reads that row (tools/ui-mod/stems_carry.h): a row that
// took it is noted, and what waited is gone.
func (d *carryDeck) fill(t *testing.T, db *sql.DB, key, uuid string, id int) {
	t.Helper()
	file := filepath.Join(stemsCarryDir, key)
	b, err := os.ReadFile(file)
	if err != nil {
		return
	}
	total := func() (n int) {
		if err := db.QueryRow("SELECT total_changes()").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := total()
	d.exec(t, db, strings.ReplaceAll(string(b), "@ID", strconv.Itoa(id)))
	if total() == before {
		return
	}
	os.MkdirAll(stemsCarriedDir, 0o755)
	if err := os.WriteFile(filepath.Join(stemsCarriedDir, key), fmt.Appendf(nil, "%s %d\n", uuid, id), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Remove(file)
}

// loadStream is Engine reading the streamed row.
func (d *carryDeck) loadStream(t *testing.T) perfRow {
	t.Helper()
	d.fill(t, d.prepared, stemsCarryStreamKey("uuid-stick", carryURI), "uuid-stick", 4)
	return d.row(t, true)
}

// loadCopy is a load of the song with its Stems: the deck asks, and Engine reads the copy's row.
func (d *carryDeck) loadCopy(t *testing.T) perfRow {
	t.Helper()
	d.carry()
	d.fill(t, d.own, stemsCarryKey(d.copyPath), "uuid-own", 1)
	return d.row(t, false)
}

// djSets is the DJ moving hot cue slot to pos (-1: deleting it) on a row, as Engine writes it.
func (d *carryDeck) djSets(t *testing.T, stream bool, slot int, pos float64) {
	t.Helper()
	q, err := decodeQuickCues(d.row(t, stream).cues)
	if err != nil {
		t.Fatal(err)
	}
	q.slots[slot-1] = quickCue{name: []byte("Cue é"), pos: pos, color: [4]byte{255, byte(slot), 2, 3}}
	if pos == -1 {
		q.slots[slot-1] = quickCue{pos: -1}
	}
	blob, err := q.encode()
	if err != nil {
		t.Fatal(err)
	}
	db, id := d.own, 1
	if stream {
		db, id = d.prepared, 4
	}
	d.exec(t, db, "UPDATE PerformanceData SET quickCues=? WHERE trackId=?", blob, id)
}

func hotOf(t *testing.T, row perfRow) map[int]float64 {
	t.Helper()
	hot, _, _, _ := prepared(t, row)
	return hot
}

// The DJ's work follows the song: stream to copy, to the stream again after Delete Stems, to the copy again when they are made again.
// The copy starts 1105 samples into the stream, so every position moves one way and back.
func TestStemsCarryFollowsTheSongBothWays(t *testing.T) {
	const by = -1105
	d := newCarryDeck(t, carrySong(carryLen)[-by:])
	if got := hotOf(t, d.loadCopy(t)); got[2] != 150018+by {
		t.Fatalf("the first carry: %v", got)
	}

	// On the copy the DJ moves two cues, deletes one, and then deletes the Stems.
	d.djSets(t, false, 1, 40000)
	d.djSets(t, false, 2, 160000)
	d.djSets(t, false, 8, -1)
	d.s.carryBack(d.copyPath)
	if d.streamStatements() == "" {
		t.Fatal("nothing waits for the streamed row")
	}
	row := d.loadStream(t)
	if got, want := hotOf(t, row), (map[int]float64{1: 40000 - by, 2: 160000 - by}); !reflect.DeepEqual(got, want) {
		t.Fatalf("the streamed song after Delete Stems has %v, want the copy's %v", got, want)
	}
	_, cue, loops, grid := prepared(t, row)
	_, wantLoops := movedBy(0)
	if cue != 120007 || !reflect.DeepEqual(loops, wantLoops) || grid != -90000+22615 {
		t.Fatalf("cue %v, loops %v, grid %v: not where they were on the stream", cue, loops, grid)
	}

	// There the DJ moves one; the Stems are made again.
	d.djSets(t, true, 1, 55555)
	if got := hotOf(t, d.loadCopy(t)); got[1] != 55555+by || got[2] != 160000 || len(got) != 2 { // 2 went to the stream and came back to the same sample
		t.Fatalf("the copy after the Stems were made again: %v", got)
	}

	// Nothing new on either: another load and another deletion write nothing.
	d.carry()
	d.s.carryBack(d.copyPath)
	if d.statements() != "" || d.streamStatements() != "" {
		t.Fatalf("statements although nothing was done:\n%s\n%s", d.statements(), d.streamStatements())
	}

	// New work on both rows: each keeps its own, at a deletion and at a load.
	d.djSets(t, false, 3, 70000)
	d.djSets(t, true, 4, 80000)
	copyWas, streamWas := d.row(t, false), d.row(t, true)
	d.s.carryBack(d.copyPath)
	d.carry()
	if d.statements() != "" || d.streamStatements() != "" {
		t.Fatalf("statements although both rows have new work:\n%s\n%s", d.statements(), d.streamStatements())
	}
	if !reflect.DeepEqual(d.row(t, false).cues, copyWas.cues) || !reflect.DeepEqual(d.row(t, true).cues, streamWas.cues) {
		t.Fatal("a row with new work was written")
	}
}

// Statements that wait for the streamed row are only for the row as it was read.
func TestStemsCarryBackNeverOverwritesWhatCameInBetween(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	d.djSets(t, false, 1, 40000)
	d.s.carryBack(d.copyPath)
	if d.streamStatements() == "" {
		t.Fatal("nothing waits for the streamed row")
	}
	d.djSets(t, true, 5, 90000) // prepared on another unit, say, before this one read the row
	was := d.row(t, true)
	if got := d.loadStream(t); !reflect.DeepEqual(got.cues, was.cues) {
		t.Fatalf("the streamed row was overwritten: %v", hotOf(t, got))
	}
}

// The other one has changed, the one the song leaves has not: nothing is done.
func TestStemsCarryBackLeavesAStreamWithNewWork(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	d.djSets(t, true, 5, 90000)
	d.s.carryBack(d.copyPath)
	if s := d.streamStatements(); s != "" {
		t.Fatalf("statements for a streamed row that has newer work:\n%s", s)
	}
}

// A song without anything on it gets Stems, the DJ prepares on the copy and deletes them: the streamed song has it. The same for a copy
// prepared before this version, whose streamed row is empty.
func TestStemsCarryBackToAnEmptyStream(t *testing.T) {
	for name, early := range map[string]bool{"prepared after the load": false, "prepared before": true} {
		t.Run(name, func(t *testing.T) {
			d := newCarryDeck(t, carrySong(carryLen))
			d.exec(t, d.prepared, "UPDATE PerformanceData SET beatData=?, quickCues=?, loops=?, activeOnLoadLoops=0 WHERE trackId=4",
				carryBeats(t, carryLen, 0), carryCues(t, nil, 0, false), carryLoops(nil))
			d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1",
				carryTrackData(t, carryLen), carryBeats(t, carryLen, 0), carryCues(t, nil, 0, false), carryLoops(nil))
			if early {
				d.djSets(t, false, 6, 123456)
			}
			d.carry()
			if d.statements() != "" {
				t.Fatal("statements for a copy although the stream has nothing")
			}
			if !early {
				d.djSets(t, false, 6, 123456)
			}
			d.s.carryBack(d.copyPath)
			if got := hotOf(t, d.loadStream(t)); !reflect.DeepEqual(got, map[int]float64{6: 123456}) {
				t.Fatalf("the streamed song has %v, want the copy's cue", got)
			}
		})
	}
}

// The drive with the streamed row is gone: nothing is done, and nothing fails.
func TestStemsCarryBackWithoutTheDrive(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	d.djSets(t, false, 1, 40000)
	if err := os.RemoveAll(d.drive); err != nil {
		t.Fatal(err)
	}
	d.s.carryBack(d.copyPath)
	if s := d.streamStatements(); s != "" {
		t.Fatalf("statements without the drive:\n%s", s)
	}
}

// The grid the DJ corrects on the copy goes over too.
func TestStemsCarryBackTakesTheGrid(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	d.exec(t, d.own, "UPDATE PerformanceData SET beatData=? WHERE trackId=1", carryBeats(t, carryLen, 500))
	d.s.carryBack(d.copyPath)
	if _, _, _, grid := prepared(t, d.loadStream(t)); grid != -90000+500 {
		t.Fatalf("the DJ's grid on the streamed row starts at %v, want %v", grid, -90000+500)
	}
}

// Engine's analysis of the copy can set its grid back to Engine's own right after a load. That is nobody's work: it takes no grid away from
// the streamed song, and does not keep the streamed song's later work from the copy.
func TestStemsCarryDoesNotTakeEnginesOwnGridForWork(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	reset := func() {
		d.exec(t, d.own, "UPDATE PerformanceData SET beatData=? WHERE trackId=1", carryBeats(t, carryLen, 0))
	}
	reset()
	d.s.carryBack(d.copyPath)
	if s := d.streamStatements(); s != "" {
		t.Fatalf("statements although only Engine touched the copy:\n%s", s)
	}
	d.djSets(t, true, 3, 70000)
	row := d.loadCopy(t)
	if _, _, _, grid := prepared(t, row); hotOf(t, row)[3] != 70000 || grid != -90000+22615 {
		t.Fatalf("the copy has %v with the grid at %v; want the stream's new cue and its corrected grid", hotOf(t, row), grid)
	}
	reset()
	d.djSets(t, false, 4, 80000)
	d.s.carryBack(d.copyPath)
	row = d.loadStream(t)
	if _, _, _, grid := prepared(t, row); hotOf(t, row)[4] != 80000 || grid != -90000+22615 {
		t.Fatalf("the streamed song has %v with the grid at %v; want the copy's new cue and the corrected grid kept", hotOf(t, row), grid)
	}
}

// The deck's report that a deletion is done is what brings the work back.
func TestStemsDeletedOnTheDeckBringsTheCuesBack(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	d.djSets(t, false, 1, 40000)
	d.s.stemsMgr.mu.Lock()
	d.s.stemsMgr.reqs = append(d.s.stemsMgr.reqs, stemsRequest{ID: "r1", Action: stemsActionDelete, Status: "running", Pin: &stemsPin{TrackPath: d.copyPath}})
	d.s.stemsMgr.mu.Unlock()
	body, _ := json.Marshal(map[string]string{"id": "r1", "status": "done"})
	req := httptest.NewRequest(http.MethodPost, "/v1/enginex/stems/requests/result", strings.NewReader(string(body)))
	req.RemoteAddr = "127.0.0.1:41000"
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	d.s.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("result: %d %s", w.Code, w.Body.String())
	}
	for deadline := time.Now().Add(20 * time.Second); d.streamStatements() == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("nothing waits for the streamed row")
		}
	}
	if got := hotOf(t, d.loadStream(t)); math.Abs(got[1]-40000) > 0 {
		t.Fatalf("hot cue 1 at %v", got[1])
	}
}

// The hook names a streamed row's statements the same way (tools/ui-mod/test_stems_carry.c).
func TestStemsCarryStreamKey(t *testing.T) {
	if got := stemsCarryStreamKey("uuid-stick", carryURI); got != "u-ba73239410a69116" {
		t.Fatalf("key %s", got)
	}
}

func TestStemsCarryFreshAnalysisDoesNotDeleteBanks(t *testing.T) {
	p := &stemsPair{}
	p.Base.Copy.Hot[0], p.Base.Copy.Hot[1] = "old-1", "old-2"
	p.Base.Copy.Loops[0] = "old-loop"
	p.freshBanks(stemsWork{Hot: [8]string{"new-1"}, Loops: [8]string{"new-loop"}}, true)
	if p.Base.Copy.Hot != [8]string{} || p.Base.Copy.Loops != [8]string{} || p.Base.Copy.Active != 0 {
		t.Fatalf("fresh analysis retained old banks: %+v", p.Base.Copy)
	}
}

func TestStemsCarryFreshAnalysisDoesNotDeleteUnchangedPads(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	d.carry() // settle the first hand-over and record the original analysis
	freshTrack := carryTrackData(t, carryLen+1)
	freshBeat := carryBeats(t, carryLen+1, 0)
	d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1",
		freshTrack, freshBeat, carryCues(t, map[int]float64{5: 80000}, 0, false), carryLoops(nil))
	d.s.carryBack(d.copyPath)
	if d.streamStatements() == "" {
		t.Fatal("fresh analysis did not hand the new pad back")
	}
	got := d.loadStream(t)
	hot, _, loops, _ := prepared(t, got)
	if hot[5] != 80000 || hot[1] != carryHot[1] || hot[2] != carryHot[2] || hot[8] != carryHot[8] {
		t.Fatalf("fresh analysis deleted pads: %v", hot)
	}
	if len(loops) != len(carryLoop) {
		t.Fatalf("fresh analysis deleted loops: %v", loops)
	}
}

// An unreadable cue blob is not evidence that either bank was cleared. A
// temporarily unreadable copy, restored without any DJ work, must not prevent a
// later edit on the streamed row travelling to that same copy.
func TestStemsCarryAnUnreadableBankIsNoClear(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	original := d.loadCopy(t)
	d.carry() // settle the first transfer
	note := loadStemsPair(d.copyPath)
	if note == nil || note.Next != nil || note.Base.Copy.Hot == [8]string{} {
		t.Fatal("initial carry did not settle")
	}
	d.exec(t, d.own, "UPDATE PerformanceData SET quickCues=X'FF' WHERE trackId=1")
	d.carry()
	afterUnreadable := loadStemsPair(d.copyPath)
	if afterUnreadable == nil {
		t.Fatal("lost pair note")
	}
	d.exec(t, d.own, "UPDATE PerformanceData SET quickCues=? WHERE trackId=1", original.cues)
	d.djSets(t, true, 1, 55555)
	got := hotOf(t, d.loadCopy(t))
	if afterUnreadable.Base.Copy != note.Base.Copy || got[1] != 55555 {
		t.Fatalf("unreadable bank was accepted as empty=%v; restored copy had cue1=%v, want streamed edit 55555", afterUnreadable.Base.Copy.Hot == [8]string{}, got[1])
	}
}

// Engine may already have analysed the copy, and the DJ may have set a cue
// point and a grid on it. The first transfer brings the pads and the loops, and
// nothing over that cue point and grid. The same when it is worked out twice:
// at a second LOAD before Engine has read the copy, and when Engine has taken
// it back with its own transaction, which leaves the hook's note behind.
func TestStemsCarryATransferTakenBackIsMadeAgain(t *testing.T) {
	for _, lost := range []string{"a second load", "taken back", "taken back, and unreadable at the next load"} {
		d := newCarryDeck(t, carrySong(carryLen))
		d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1", carryTrackData(t, carryLen), carryBeats(t, carryLen, 777), carryCues(t, nil, 99999, true), carryLoops(nil))
		d.exec(t, d.own, "UPDATE Track SET isAnalyzed=1 WHERE id=1")
		before := d.row(t, false)
		_, _, _, ownGrid := prepared(t, before)
		d.carry()
		if d.statements() == "" {
			t.Fatal("no first handover")
		}
		if lost != "a second load" {
			d.exec(t, d.own, "BEGIN")
			d.fill(t, d.own, stemsCarryKey(d.copyPath), "uuid-own", 1) // mirrors C hook receipt after nested savepoint
			d.exec(t, d.own, "ROLLBACK")
			if len(hotOf(t, d.row(t, false))) != 0 || d.statements() != "" || !stemsMarked(stemsCarryKeys(d.copyPath), d.row(t, false)) {
				t.Fatal("fixture did not leave receipt only")
			}
		}
		if strings.Contains(lost, "unreadable") {
			d.exec(t, d.own, "UPDATE PerformanceData SET quickCues=X'FF' WHERE trackId=1")
			d.carry()
			d.exec(t, d.own, "UPDATE PerformanceData SET quickCues=? WHERE trackId=1", before.cues)
		}
		hot, cue, loops, grid := prepared(t, d.loadCopy(t))
		if !reflect.DeepEqual(hot, carryHot) || !reflect.DeepEqual(loops, carryLoop) || cue != 99999 || grid != ownGrid {
			t.Errorf("%q: hot cues %v, loops %v, cue point %v, grid %v; want %v, %v, the copy's own 99999 and %v", lost, hot, loops, cue, grid, carryHot, carryLoop, ownGrid)
		}
	}
}
