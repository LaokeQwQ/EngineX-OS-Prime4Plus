package enginedb

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

const streamedURI = StreamingURIPrefix + "42"

type streamedFixture struct {
	t        *testing.T
	root     string
	mdb, stm *sql.DB
	mp3      []byte
	opens    atomic.Int32
}

// newStreamedFixture is the internal library as a deck has it after a NAS track was played: Engine's
// streamed row in stm.db (id 5, analysed, isAnalyzed=0 as Engine leaves it there) and, with the
// internal library selected, a row for the same uri in m.db (id 9).
func newStreamedFixture(t *testing.T) *streamedFixture {
	t.Helper()
	mdbPath, root, mdb := testlibrary.Create(t)
	stmPath := filepath.Join(filepath.Dir(mdbPath), STMFile)
	b, err := os.ReadFile(mdbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stmPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	stm, err := sql.Open("sqlite", stmPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stm.Close() })
	p, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 300, BPM: 124.9},
		&rekordbox.Analysis{Beats: []rekordbox.Beat{{Number: 1, BPM: 124.9, TimeMS: 20}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		db       *sql.DB
		id       int
		analysed bool
	}{{stm, 5, false}, {mdb, 9, true}} {
		if _, err := x.db.Exec(`INSERT INTO Track(id,path,filename,uri,isAnalyzed) VALUES(?, '../../../data/downloads/TIDAL/0123456789abcdef0123456789abcdef01234567.mp3', 'x.mp3', ?, ?)`, x.id, streamedURI, x.analysed); err != nil {
			t.Fatal(err)
		}
		if _, err := x.db.Exec(`UPDATE PerformanceData SET trackData=?,beatData=?,quickCues=?,loops=? WHERE trackId=?`, p.TrackData, p.Beats, p.QuickCues, p.Loops, x.id); err != nil {
			t.Fatal(err)
		}
	}
	tree := tf.TraktorSample()
	return &streamedFixture{t: t, root: root, mdb: mdb, stm: stm, mp3: tf.TraktorMP3(&tree, 40, 576)}
}

func (f *streamedFixture) libs() []TraktorStreamLib {
	return []TraktorStreamLib{{Root: f.root, DB: STMFile}, {Root: f.root, DB: "m.db"}}
}

func (f *streamedFixture) remote(uri string) TraktorRemote {
	return TraktorRemote{URI: uri, Name: "Sets/a.mp3", Open: func(ctx context.Context) (io.ReaderAt, int64, func(), error) {
		f.opens.Add(1)
		return bytes.NewReader(f.mp3), int64(len(f.mp3)), func() {}, nil
	}}
}

func rowCues(t *testing.T, db *sql.DB, id int) []byte {
	t.Helper()
	var b []byte
	if err := db.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=?`, id).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func rowAnchor(t *testing.T, db *sql.DB, id int) float64 {
	t.Helper()
	var beats []byte
	if err := db.QueryRow(`SELECT beatData FROM PerformanceData WHERE trackId=?`, id).Scan(&beats); err != nil {
		t.Fatal(err)
	}
	_, adj, ok := beatGrids(mustUncompress8(t, beats))
	if !ok {
		t.Fatal("grid")
	}
	p0 := math.Float64frombits(little.Uint64(adj[8:]))
	b0 := int64(little.Uint64(adj[16:]))
	n := float64(little.Uint32(adj[24:]))
	p1 := math.Float64frombits(little.Uint64(adj[32:]))
	return p0 - float64(b0)*(p1-p0)/n
}

// A NAS track's Traktor data goes to Engine's streamed rows only through the queue; ApplyPending
// (engine-guardian, before Engine opens the library) writes stm.db and m.db; the record keeps both.
func TestTraktorStreamedQueuesThenAppliesBeforeEngine(t *testing.T) {
	ctx := context.Background()
	f := newStreamedFixture(t)
	stmBefore, mdbBefore := rowCues(t, f.stm, 5), rowCues(t, f.mdb, 9)
	rep, err := ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{f.remote(streamedURI)}, TraktorStreamOptions{})
	if err != nil || rep.Checked != 1 || rep.WithTag != 1 || rep.Queued != 2 || f.opens.Load() != 1 {
		t.Fatalf("import: %+v %v opens=%d", rep, err, f.opens.Load())
	}
	for _, l := range rep.Tracks {
		if l.Result != TraktorQueued || len(l.Pads) != 2 || l.Grid == "" {
			t.Fatalf("line %+v", l)
		}
	}
	if !bytes.Equal(rowCues(t, f.stm, 5), stmBefore) || !bytes.Equal(rowCues(t, f.mdb, 9), mdbBefore) {
		t.Fatal("a streamed row was written outside the queue")
	}
	pend, err := readPending(pendingPath(f.root))
	if err != nil || len(pend.Traktor) != 2 || pend.Traktor[0].URI != streamedURI {
		t.Fatalf("queue: %+v %v", pend, err)
	}
	if again, _ := ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{f.remote(streamedURI)}, TraktorStreamOptions{}); again.Queued != 0 || again.Tracks[0].Why != WhyAlreadyQueued {
		t.Fatalf("second run while queued: %+v", again)
	}
	n, err := ApplyPending(ctx, f.root)
	if err != nil || n != 2 {
		t.Fatalf("apply: %d %v", n, err)
	}
	for _, x := range []struct {
		db *sql.DB
		id int
	}{{f.stm, 5}, {f.mdb, 9}} {
		c := rowCues(t, x.db, x.id)
		if a, g := cueSlotPos(t, c, 0), cueSlotPos(t, c, 6); !approx(a, traktorSamples(30756.881)) || !approx(g, traktorSamples(230436.881)) || cueSlotPos(t, c, 1) != -1 {
			t.Fatalf("row %d: A %v G %v", x.id, a, g)
		}
		if a := rowAnchor(t, x.db, x.id); !approx(a, traktorSamples(36.882)) {
			t.Fatalf("row %d grid %v", x.id, a)
		}
	}
	rec, _ := readTraktorRecord(f.root)
	if rec.Tracks["stm:5"].Path != streamedURI || rec.Tracks["9"].Path != streamedURI {
		t.Fatalf("record: %+v", rec.Tracks)
	}
	if _, err := os.Stat(pendingPath(f.root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("queue left: %v", err)
	}
	if again, _ := ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{f.remote(streamedURI)}, TraktorStreamOptions{}); again.Queued != 0 || again.Skipped != 2 || again.Tracks[0].Why != WhyAlreadyImported {
		t.Fatalf("after apply: %+v", again)
	}
}

// Engine has stm.db open: the m.db part is written, the stm.db part waits for the next start.
func TestTraktorStreamedKeepsTheSTMPartWhileItIsOpen(t *testing.T) {
	ctx := context.Background()
	f := newStreamedFixture(t)
	if _, err := ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{f.remote(streamedURI)}, TraktorStreamOptions{}); err != nil {
		t.Fatal(err)
	}
	stmBefore := rowCues(t, f.stm, 5)
	release := holdOpen(t, filepath.Join(f.root, "Engine Library", "Database2", STMFile))
	n, err := ApplyPending(ctx, f.root)
	if err != nil || n != 1 || !bytes.Equal(rowCues(t, f.stm, 5), stmBefore) {
		t.Fatalf("apply while stm.db is open: %d %v", n, err)
	}
	pend, _ := readPending(pendingPath(f.root))
	if len(pend.Traktor) != 1 || pend.Traktor[0].DB != STMFile {
		t.Fatalf("kept: %+v", pend.Traktor)
	}
	release()
	if n, err := ApplyPending(ctx, f.root); err != nil || n != 1 {
		t.Fatalf("next start: %d %v", n, err)
	}
	if a := cueSlotPos(t, rowCues(t, f.stm, 5), 0); !approx(a, traktorSamples(30756.881)) {
		t.Fatalf("stm row after the next start: %v", a)
	}
}

// A queued import whose row now names another track (Engine reused the id) is dropped untouched.
func TestTraktorStreamedDropsARowThatChanged(t *testing.T) {
	ctx := context.Background()
	f := newStreamedFixture(t)
	if _, err := ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{f.remote(streamedURI)}, TraktorStreamOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.stm.Exec(`UPDATE Track SET uri=? WHERE id=5`, StreamingURIPrefix+"77"); err != nil {
		t.Fatal(err)
	}
	before := rowCues(t, f.stm, 5)
	if _, err := ApplyPending(ctx, f.root); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rowCues(t, f.stm, 5), before) {
		t.Fatal("a row of another track was written")
	}
	if _, err := os.Stat(pendingPath(f.root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the stale entry stayed queued: %v", err)
	}
}

// A slow or vanished NAS: each file gets PerFile, and after MaxFailures in a row the rest is not
// tried; a track Engine has no row for is never read; preview queues nothing; Engine's own pad stays.
func TestTraktorStreamedBoundsTheNetwork(t *testing.T) {
	ctx := context.Background()
	f := newStreamedFixture(t)
	var hung atomic.Int32
	stuck := func(uri string) TraktorRemote {
		return TraktorRemote{URI: uri, Name: "gone.mp3", Open: func(ctx context.Context) (io.ReaderAt, int64, func(), error) {
			hung.Add(1)
			<-ctx.Done()
			return nil, 0, nil, ctx.Err()
		}}
	}
	for _, id := range []int{6, 7, 8} {
		if _, err := f.stm.Exec(`INSERT INTO Track(id,path,filename,uri) VALUES(?, ?, 'p.mp3', ?)`, id, "p"+string(rune('0'+id)), StreamingURIPrefix+string(rune('0'+id))); err != nil {
			t.Fatal(err)
		}
	}
	remotes := []TraktorRemote{stuck(StreamingURIPrefix + "6"), stuck(StreamingURIPrefix + "7"), stuck(StreamingURIPrefix + "8"), f.remote(StreamingURIPrefix + "999")}
	start := time.Now()
	rep, err := ImportTraktorStreamed(ctx, f.libs(), remotes, TraktorStreamOptions{PerFile: 150 * time.Millisecond, MaxFailures: 2})
	if err != nil || hung.Load() != 2 || f.opens.Load() != 0 || time.Since(start) > 2*time.Second {
		t.Fatalf("vanished NAS: %+v %v hung=%d opens=%d took %v", rep, err, hung.Load(), f.opens.Load(), time.Since(start))
	}
	whys := map[string]int{}
	for _, l := range rep.Tracks {
		whys[l.Why]++
	}
	if whys[WhyNASUnreadable] != 2 || whys[WhyNASUnreachable] != 1 || rep.Checked != 4 || rep.NotInEngine != 1 {
		t.Fatalf("report: %+v", rep)
	}
	// A server that stops in the middle of a file: listed and counted as unreadable, not as a file with Traktor data.
	dying := TraktorRemote{URI: streamedURI, Name: "x.mp3", Open: func(context.Context) (io.ReaderAt, int64, func(), error) {
		return brokenDrive{f.mp3, 12, errors.New("webdav: ranged read HTTP 503")}, int64(len(f.mp3)), func() {}, nil
	}}
	rep, err = ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{dying}, TraktorStreamOptions{})
	if err != nil || rep.Checked != 1 || rep.WithTag != 0 || rep.Skipped != 1 || rep.Reasons[WhyFileUnreadable] != 1 || rep.Tracks[0].Detail != "webdav: ranged read HTTP 503" {
		t.Fatalf("a server that stops: %+v %v", rep, err)
	}
	// Preview, with Engine's own pad A on the stm row: kept, nothing queued.
	pos := 1000.0
	if err := SetQuickCue(ctx, f.stm, 5, 0, "", "", &pos); err != nil {
		t.Fatal(err)
	}
	rep, err = ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{f.remote(streamedURI)}, TraktorStreamOptions{TraktorOptions: TraktorOptions{DryRun: true}})
	if err != nil || rep.Preview != 2 || rep.Queued != 0 || rep.Tracks[0].Kept[0] != "pad A" {
		t.Fatalf("preview: %+v %v", rep, err)
	}
	if _, err := os.Stat(pendingPath(f.root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview queued")
	}
}
