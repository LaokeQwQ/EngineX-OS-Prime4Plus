package enginedb

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// portions505 is a library of n analysed songs with one queued edit of each kind for every song that
// can have it: a Traktor import, a hot cue, the metadata, and for the last three a relocation.
type portions505 struct {
	t    *testing.T
	root string
	n    int
}

func newPortions505(t *testing.T, n int) portions505 {
	t.Helper()
	_, root, db := testlibrary.Create(t)
	f := portions505{t, root, n}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "New"), 0o755); err != nil {
		t.Fatal(err)
	}
	var q Pending
	for id := 1; id <= n; id++ {
		p, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 300, BPM: 124.9}, &rekordbox.Analysis{Beats: []rekordbox.Beat{{Number: 1, BPM: 124.9, TimeMS: 20}}})
		if err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO Track(id,path,filename,isAnalyzed) VALUES(?,?,?,1)`, id, f.old(id), filepath.Base(f.old(id)))
		exec(`UPDATE PerformanceData SET trackData=?,beatData=?,quickCues=?,loops=? WHERE trackId=?`, p.TrackData, p.Beats, p.QuickCues, p.Loops, id)
		c, err := EncodePerformanceOnDemand(rekordbox.Track{SampleRate: 44100, StartOffsetSamples: 1105, SampleCount: 44100 * 3600}, &rekordbox.Analysis{Cues: []rekordbox.Cue{{HotCue: 2, TimeMS: uint32(30000 + id)}}})
		if err != nil {
			t.Fatal(err)
		}
		grid, key, pos := 36.88, id%24, float64(1000*id)
		q.Traktor = append(q.Traktor, PendingTraktor{TrackID: int64(id), Path: f.old(id), Tag: fmt.Sprint("tag", id), Delta: 1105, Rate: 44100, QuickCues: c.QuickCues, GridMS: &grid, BPM: 125, Key: &key, Overwrite: true})
		q.HotCues = append(q.HotCues, PendingCue{TrackID: int64(id), Index: 5, Label: fmt.Sprint("mine ", id), Color: "#112233", PositionMS: &pos})
		q.TrackMetadata = append(q.TrackMetadata, PendingTrackMetadata{TrackID: int64(id), Genre: "House", Comment: fmt.Sprint("c", id)})
		if id > n-3 {
			q.Relocate = append(q.Relocate, Move{ID: int64(id), OldPath: f.old(id), NewPath: f.new(id)})
			if err := os.WriteFile(filepath.Join(root, "New", fmt.Sprintf("%03d.mp3", id)), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	db.Close()
	if err := writePending(pendingPath(root), q); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f portions505) old(id int) string { return fmt.Sprintf("../Music/%03d.mp3", id) }
func (f portions505) new(id int) string { return fmt.Sprintf("../New/%03d.mp3", id) }

// state is all that an edit can change, the record of the Traktor imports included.
func (f portions505) state(root string) string {
	f.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT t.id,t.path,t.filename,t.genre,t.comment,t.key,t.bpmAnalyzed,hex(p.beatData),hex(p.quickCues),hex(p.loops) FROM Track t JOIN PerformanceData p ON p.trackId=t.id ORDER BY t.id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	rec, err := readTraktorRecord(root)
	if err != nil {
		f.t.Fatal(err)
	}
	out := ""
	for rows.Next() {
		v, dst := make([]any, 10), make([]any, 10)
		for i := range v {
			dst[i] = &v[i]
		}
		if err := rows.Scan(dst...); err != nil {
			f.t.Fatal(err)
		}
		r := rec.Tracks[fmt.Sprint(v[0])]
		r.At = ""
		out += fmt.Sprintf("%v %+v\n", v, r)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f portions505) left() int {
	f.t.Helper()
	c, _, err := ReadPendingState(f.root)
	if err != nil {
		f.t.Fatal(err)
	}
	return c.Total()
}

// copyDrive is the drive as it is at this moment: what is on it when it is pulled out now.
func (f portions505) copyDrive() string {
	f.t.Helper()
	to := f.t.TempDir()
	if err := os.CopyFS(to, os.DirFS(f.root)); err != nil {
		f.t.Fatal(err)
	}
	return to
}

func onePerPortion(t *testing.T) {
	old := pendingPortion
	pendingPortion = 0
	t.Cleanup(func() { pendingPortion, pendingCommitted = old, nil })
}

// #505: the drive is pulled out right after a portion was written and before the queue is shorter,
// at every single edit of it. Whatever is on the drive then, the next insertion ends with the same
// library, and nothing is lost or applied to a wrong state.
func TestPendingDrivePulledOutBetweenAPortionAndItsQueue(t *testing.T) {
	onePerPortion(t)
	f := newPortions505(t, 8)
	total := f.left()
	var pulled []string
	pendingCommitted = func() { pulled = append(pulled, f.copyDrive()) }
	res, err := ApplyPendingEdits(context.Background(), f.root)
	pendingCommitted = nil
	if err != nil || res.Applied != total || res.Left.Total() != 0 || HasPending(f.root) {
		t.Fatalf("uninterrupted: %+v of %d, %v", res, total, err)
	}
	want := f.state(f.root)
	if len(pulled) != total {
		t.Fatalf("%d portions, want one for each of the %d edits", len(pulled), total)
	}
	for i, root := range pulled {
		if _, err := ApplyPendingEdits(context.Background(), root); err != nil {
			t.Fatalf("pulled out at edit %d: %v", i+1, err)
		}
		if got := f.state(root); got != want {
			t.Fatalf("pulled out at edit %d, the library is another one after the next insertion:\n%s\nwant\n%s", i+1, got, want)
		}
		if HasPending(root) {
			t.Fatalf("pulled out at edit %d: the queue is still there", i+1)
		}
	}
}

// A queue that does not fit an insertion gets further at every one, and says that time ran out.
func TestPendingGoesOnWhereTheTimeRanOut(t *testing.T) {
	onePerPortion(t)
	f := newPortions505(t, 8)
	total := f.left()
	for insert := 1; ; insert++ {
		if insert > total {
			t.Fatalf("still %d of %d left after %d insertions", f.left(), total, insert-1)
		}
		before := f.left()
		ctx, cancel := context.WithCancel(context.Background())
		portions := 0
		pendingCommitted = func() {
			if portions++; portions == 5 {
				cancel() // the end of this insertion's time
			}
		}
		res, err := ApplyPendingEdits(ctx, f.root)
		cancel()
		pendingCommitted = nil
		if err != nil {
			t.Fatalf("insertion %d: %v", insert, err)
		}
		if res.Left.Total() == 0 {
			break
		}
		if got := f.left(); got != before-5 || res.Applied != 5 || res.Why != PendingTime {
			t.Fatalf("insertion %d: %d left of %d, result %+v", insert, got, before, res)
		}
		if _, note, _ := ReadPendingState(f.root); note == nil || note.Why != PendingTime || note.Applied != 5 {
			t.Fatalf("insertion %d: the queue says %+v", insert, note)
		}
	}
	whole := newPortions505(t, 8)
	if _, err := ApplyPendingEdits(context.Background(), whole.root); err != nil {
		t.Fatal(err)
	}
	if got, want := f.state(f.root), whole.state(whole.root); got != want {
		t.Fatalf("in several insertions:\n%s\nin one:\n%s", got, want)
	}
}

// A deadline that is near keeps a portion from being begun at all, rather than losing it.
func TestPendingBeginsNoPortionItCannotCommit(t *testing.T) {
	f := newPortions505(t, 4)
	queue, _ := os.ReadFile(pendingPath(f.root))
	before := f.state(f.root)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	res, err := ApplyPendingEdits(ctx, f.root)
	if err != nil || res.Applied != 0 || res.Why != PendingTime || res.Left.Total() != f.left() {
		t.Fatalf("%+v %v", res, err)
	}
	if now, _ := os.ReadFile(pendingPath(f.root)); string(now) != string(queue) || f.state(f.root) != before {
		t.Fatal("something was written")
	}
}

// The safety copy a relocation needs cannot be made. The other edits do not wait for it.
func TestPendingRelocationWithoutItsBackupHoldsNothingElseBack(t *testing.T) {
	f := newPortions505(t, 6)
	total := f.left()
	backup := filepath.Join(filepath.Dir(pendingPath(f.root)), "m.db.bak.relocate")
	for _, p := range []string{backup, backup + ".last"} { // folders with something in them: nothing can be renamed over them
		if err := os.MkdirAll(filepath.Join(p, "x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	n, _ := ApplyPending(context.Background(), f.root)
	left, note, err := ReadPendingState(f.root)
	if err != nil || n != total-3 || left.Relocate != 3 || left.Total() != 3 {
		t.Fatalf("applied %d of %d, left %+v, %v", n, total, left, err)
	}
	if note == nil || note.Why != PendingBackup {
		t.Fatalf("the queue does not say why: %+v", note)
	}
	// Nothing new at the next insertion: nothing is written, the reason stands.
	queue, _ := os.ReadFile(pendingPath(f.root))
	if res, err := ApplyPendingEdits(context.Background(), f.root); err != nil || res.Applied != 0 || res.Why != PendingBackup {
		t.Fatalf("second insertion: %+v %v", res, err)
	}
	if now, _ := os.ReadFile(pendingPath(f.root)); string(now) != string(queue) {
		t.Fatal("the queue was written again without a change")
	}
}

// One entry of a Traktor import is damaged. The 587 others do not wait for it for ever.
func TestPendingDamagedTraktorEntryHoldsNothingBack(t *testing.T) {
	f := newPortions505(t, 4)
	if err := QueuePending(context.Background(), f.root, func(p *Pending) { p.Traktor[1].QuickCues = []byte("no cues") }); err != nil {
		t.Fatal(err)
	}
	total := f.left()
	n, err := ApplyPending(context.Background(), f.root)
	if err != nil || n != total-1 || HasPending(f.root) {
		t.Fatalf("applied %d of %d, %v, queue left: %v", n, total, err, HasPending(f.root))
	}
}

// Edits applied to a library that is then replaced by an older copy go back into the queue first.
func TestRequeuePendingRestoresTheQueue(t *testing.T) {
	f := newPortions505(t, 4)
	before, err := readPending(pendingPath(f.root))
	if err != nil {
		t.Fatal(err)
	}
	old := f.copyDrive()
	res, err := ApplyPendingEdits(context.Background(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	want := f.state(f.root)
	if err := RequeuePending(context.Background(), f.root, res.Done); err != nil {
		t.Fatal(err)
	}
	after, err := readPending(pendingPath(f.root))
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if err != nil || string(a) != string(b) {
		t.Fatalf("queue after putting back: %v\n%s\nwant\n%s", err, b, a)
	}
	for _, name := range []string{"m.db"} { // the older copy takes its place
		b, err := os.ReadFile(filepath.Join(old, "Engine Library", "Database2", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.root, "Engine Library", "Database2", name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ApplyPendingEdits(context.Background(), f.root); err != nil {
		t.Fatal(err)
	}
	if got := f.state(f.root); got != want {
		t.Fatal("the edits are not in the restored library")
	}
}

func TestDiscardPendingLeavesTheLibraryAlone(t *testing.T) {
	f := newPortions505(t, 3)
	total, before := f.left(), f.state(f.root)
	counts, err := DiscardPending(context.Background(), f.root)
	if err != nil || counts.Total() != total || HasPending(f.root) || f.state(f.root) != before {
		t.Fatalf("%+v %v", counts, err)
	}
	if counts, err = DiscardPending(context.Background(), f.root); err != nil || counts.Total() != 0 {
		t.Fatalf("without a queue: %+v %v", counts, err)
	}
}

// Without a library there is nothing to edit, and an empty one must not be made.
func TestPendingWithoutALibraryMakesNone(t *testing.T) {
	f := newPortions505(t, 3)
	db := filepath.Join(filepath.Dir(pendingPath(f.root)), "m.db")
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	res, err := ApplyPendingEdits(context.Background(), f.root)
	if _, serr := os.Stat(db); !os.IsNotExist(serr) || err != nil || res.Applied != 0 || res.Why != PendingNotReady || !HasPending(f.root) {
		t.Fatalf("%+v %v, m.db: %v", res, err, serr)
	}
}
