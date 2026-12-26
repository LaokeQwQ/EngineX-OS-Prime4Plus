package enginedb

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"github.com/Cd1s/EngineX-OS/pkg/traktor"
)

// The fixture MP3 is a LAME CBR file (Info frame, encoder delay 576) at 44.1 kHz: Engine trims the
// tag frame, the delay and 529; Traktor (inferred) the tag frame only, so Traktor's times are
// 576 + 529 = 1105 samples later than Engine's.
const traktorDelta = 1105.0

func traktorSamples(ms float64) float64 { return ms*44.1 - traktorDelta }

type traktorFixture struct {
	t    *testing.T
	root string
	db   *sql.DB
	file string
	data []byte
	mod  time.Time
}

// newTraktorFixture makes a library with track 1 = Music/a.mp3 carrying tree (nil: no tag),
// analysed by Engine (automatic grid at 124.9 BPM, no cues) unless analysed is false.
func newTraktorFixture(t *testing.T, tree *tf.TraktorFrame, analysed bool) *traktorFixture {
	t.Helper()
	_, root, db := testlibrary.Create(t)
	f := &traktorFixture{t: t, root: root, db: db, file: filepath.Join(root, "Music", "a.mp3")}
	if err := os.MkdirAll(filepath.Dir(f.file), 0o755); err != nil {
		t.Fatal(err)
	}
	f.data = tf.TraktorMP3(tree, 40, 576)
	if err := os.WriteFile(f.file, f.data, 0o444); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2018, 12, 23, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(f.file, old, old); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(f.file)
	f.mod = st.ModTime()
	f.exec(`INSERT INTO Track(id,path,filename,isAnalyzed) VALUES(1,'../Music/a.mp3','a.mp3',?)`, analysed)
	if analysed {
		p, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 300, BPM: 124.9},
			&rekordbox.Analysis{Beats: []rekordbox.Beat{{Number: 1, BPM: 124.9, TimeMS: 20}}})
		if err != nil {
			t.Fatal(err)
		}
		f.exec(`UPDATE PerformanceData SET trackData=?,beatData=?,quickCues=?,loops=? WHERE trackId=1`, p.TrackData, p.Beats, p.QuickCues, p.Loops)
		f.exec(`UPDATE Track SET key=3, bpmAnalyzed=124.9 WHERE id=1`)
	}
	return f
}

func (f *traktorFixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *traktorFixture) row() (cues, loops, beats []byte, key sql.NullInt64, bpm sql.NullFloat64) {
	f.t.Helper()
	if err := f.db.QueryRow(`SELECT p.quickCues,p.loops,p.beatData,t.key,t.bpmAnalyzed FROM PerformanceData p JOIN Track t ON t.id=p.trackId WHERE t.id=1`).Scan(&cues, &loops, &beats, &key, &bpm); err != nil {
		f.t.Fatal(err)
	}
	return
}

func (f *traktorFixture) pads() [8]float64 {
	f.t.Helper()
	cues, _, _, _, _ := f.row()
	var out [8]float64
	for i := range out {
		out[i] = cueSlotPos(f.t, cues, i)
	}
	return out
}

// gridAnchor returns the sample position of beat 0 of the adjusted grid and its BPM.
func (f *traktorFixture) gridAnchor() (float64, float64, bool) {
	f.t.Helper()
	_, _, beats, _, _ := f.row()
	raw, err := QUncompress(beats, 8<<20)
	if err != nil {
		f.t.Fatal(err)
	}
	def, adj, ok := beatGrids(raw)
	if !ok || len(adj) < 8+48 {
		f.t.Fatalf("grid does not parse")
	}
	p0 := math.Float64frombits(little.Uint64(adj[8:]))
	b0 := int64(little.Uint64(adj[16:]))
	n := float64(little.Uint32(adj[24:]))
	p1 := math.Float64frombits(little.Uint64(adj[32:]))
	spb := (p1 - p0) / n
	return p0 - float64(b0)*spb, 60 * 44100 / spb, bytes.Equal(def, adj)
}

func (f *traktorFixture) sourceUntouched() {
	f.t.Helper()
	b, err := os.ReadFile(f.file)
	st, serr := os.Stat(f.file)
	if err != nil || serr != nil || !bytes.Equal(b, f.data) || !st.ModTime().Equal(f.mod) {
		f.t.Fatalf("the MP3 changed: err=%v sameBytes=%v mtime %v -> %v", err, bytes.Equal(b, f.data), f.mod, st.ModTime())
	}
}

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func sampleTree() *tf.TraktorFrame { t := tf.TraktorSample(); return &t }

// The reporter's sample: pad A and pad G at Traktor's times less the MP3 offset, B-F and H empty,
// the grid anchored at the AutoGrid marker with Traktor's BPM, key C minor; the MP3 never changes.
func TestTraktorImportReporterSample(t *testing.T) {
	ctx := context.Background()
	f := newTraktorFixture(t, sampleTree(), true)
	rep, err := ImportTraktor(ctx, f.root, TraktorOptions{SlotMode: traktor.SlotsAfterGrid})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Checked != 1 || rep.WithTag != 1 || rep.Imported != 1 || len(rep.Tracks) != 1 {
		t.Fatalf("report: %+v", rep)
	}
	pads := f.pads()
	if !approx(pads[0], traktorSamples(30756.881)) || !approx(pads[6], traktorSamples(230436.881)) {
		t.Fatalf("pad A %v (want %v), pad G %v (want %v)", pads[0], traktorSamples(30756.881), pads[6], traktorSamples(230436.881))
	}
	for _, i := range []int{1, 2, 3, 4, 5, 7} {
		if pads[i] != -1 {
			t.Fatalf("pad %c: %v, want empty", 'A'+i, pads[i])
		}
	}
	anchor, bpm, auto := f.gridAnchor()
	if !approx(anchor, traktorSamples(36.882)) || math.Abs(bpm-125.0002670288086) > 1e-6 || !auto {
		t.Fatalf("grid anchor %v (want %v), bpm %v, default=adjusted %v", anchor, traktorSamples(36.882), bpm, auto)
	}
	_, _, _, key, bpmCol := f.row()
	if !key.Valid || key.Int64 != 3 || math.Abs(bpmCol.Float64-125.0002670288086) > 1e-6 {
		t.Fatalf("an analysed key stays (3), bpmAnalyzed follows the grid: key %v bpm %v", key, bpmCol)
	}
	line := rep.Tracks[0]
	if line.Result != TraktorImported || len(line.Pads) != 2 || line.Grid == "" || line.Offset == "" {
		t.Fatalf("line: %+v", line)
	}
	f.sourceUntouched()
	rec, err := readTraktorRecord(f.root)
	if err != nil || rec.Tracks["1"].Tag == "" || rec.Tracks["1"].Delta != int(traktorDelta) || rec.Tracks["1"].Grid == "" {
		t.Fatalf("record: %+v %v", rec, err)
	}
}

func TestTraktorImportButtonsMode(t *testing.T) {
	f := newTraktorFixture(t, sampleTree(), true)
	if _, err := ImportTraktor(context.Background(), f.root, TraktorOptions{SlotMode: traktor.SlotsButtons}); err != nil {
		t.Fatal(err)
	}
	pads := f.pads()
	if pads[0] != -1 || !approx(pads[1], traktorSamples(30756.881)) || !approx(pads[7], traktorSamples(230436.881)) {
		t.Fatalf("buttons: %v", pads)
	}
}

// A second run adds nothing, and a pad the DJ cleared after the import stays clear; only an
// explicit overwrite brings Traktor's cues back.
func TestTraktorImportIdempotentAndKeepsLaterEdits(t *testing.T) {
	ctx := context.Background()
	f := newTraktorFixture(t, sampleTree(), true)
	if _, err := ImportTraktor(ctx, f.root, TraktorOptions{}); err != nil {
		t.Fatal(err)
	}
	cues1, loops1, beats1, _, _ := f.row()
	rep, err := ImportTraktor(ctx, f.root, TraktorOptions{})
	if err != nil || rep.Imported != 0 || rep.Skipped != 1 || rep.Tracks[0].Why != WhyAlreadyImported {
		t.Fatalf("second run: %+v %v", rep, err)
	}
	cues2, loops2, beats2, _, _ := f.row()
	if !bytes.Equal(cues1, cues2) || !bytes.Equal(loops1, loops2) || !bytes.Equal(beats1, beats2) {
		t.Fatal("second run changed the row")
	}
	// The DJ clears pad A on the deck.
	empty, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 300}, nil)
	if err != nil {
		t.Fatal(err)
	}
	slots, tail, _ := traktorQuickSlots(mustUncompress(t, cues2))
	es, _, _ := traktorQuickSlots(mustUncompress(t, empty.QuickCues))
	slots[0] = es[0]
	f.exec(`UPDATE PerformanceData SET quickCues=? WHERE trackId=1`, mustCompress(t, joinQuick(slots, tail)))
	if _, err := ImportTraktor(ctx, f.root, TraktorOptions{}); err != nil {
		t.Fatal(err)
	}
	if p := f.pads(); p[0] != -1 || !approx(p[6], traktorSamples(230436.881)) {
		t.Fatalf("the cleared pad came back: %v", p)
	}
	if _, err := ImportTraktor(ctx, f.root, TraktorOptions{Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	if p := f.pads(); !approx(p[0], traktorSamples(30756.881)) {
		t.Fatalf("overwrite: %v", p)
	}
	f.sourceUntouched()
}

func mustUncompress(t *testing.T, b []byte) []byte {
	t.Helper()
	raw, err := QUncompress(b, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func mustCompress(t *testing.T, b []byte) []byte {
	t.Helper()
	c, err := QCompress(b)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func joinQuick(slots [8][]byte, tail []byte) []byte {
	out := big.AppendUint64(nil, 8)
	for _, s := range slots {
		out = append(out, s...)
	}
	return append(out, tail...)
}

// Engine's own pads, an edited grid and a locked grid stay unless the DJ asks to overwrite; a
// locked grid stays even then.
func TestTraktorImportKeepsEngineEdits(t *testing.T) {
	ctx := context.Background()
	f := newTraktorFixture(t, sampleTree(), true)
	pos := 1000.0
	if err := SetQuickCue(ctx, f.db, 1, 0, "Mine", "#FF0000", &pos); err != nil {
		t.Fatal(err)
	}
	// An edited grid: the adjusted grid differs from the default one.
	_, _, beats, _, _ := f.row()
	raw := mustUncompress8(t, beats)
	def, _, _ := beatGrids(raw)
	edited := append([]byte(nil), raw...)
	at := 17 + len(def) + 8 // the adjusted grid's first marker position
	little.PutUint64(edited[at:], math.Float64bits(math.Float64frombits(little.Uint64(edited[at:]))+300))
	f.exec(`UPDATE PerformanceData SET beatData=? WHERE trackId=1`, mustCompress(t, edited))
	_, _, editedBlob, _, _ := f.row()

	rep, err := ImportTraktor(ctx, f.root, TraktorOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p := f.pads()
	if p[0] != 44100 || !approx(p[6], traktorSamples(230436.881)) {
		t.Fatalf("pads %v", p)
	}
	_, _, b2, _, _ := f.row()
	if !bytes.Equal(b2, editedBlob) {
		t.Fatal("an edited grid was replaced without overwrite")
	}
	kept := map[string]bool{}
	for _, k := range rep.Tracks[0].Kept {
		kept[k] = true
	}
	if !kept["pad A"] || !kept["grid: edited on the deck"] {
		t.Fatalf("kept: %v", rep.Tracks[0].Kept)
	}

	// Locked: never, even with overwrite.
	f.exec(`UPDATE Track SET isBeatGridLocked=1 WHERE id=1`)
	if _, err := ImportTraktor(ctx, f.root, TraktorOptions{Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, b3, _, _ := f.row(); !bytes.Equal(b3, editedBlob) {
		t.Fatal("a locked grid was replaced")
	}
	if p := f.pads(); !approx(p[0], traktorSamples(30756.881)) {
		t.Fatalf("overwrite replaces Engine's pad A: %v", p)
	}
	f.exec(`UPDATE Track SET isBeatGridLocked=0 WHERE id=1`)
	if _, err := ImportTraktor(ctx, f.root, TraktorOptions{Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	if a, _, _ := f.gridAnchor(); !approx(a, traktorSamples(36.882)) {
		t.Fatalf("overwrite replaces an edited, unlocked grid: anchor %v", a)
	}
}

func mustUncompress8(t *testing.T, b []byte) []byte {
	t.Helper()
	raw, err := QUncompress(b, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// While Engine has the library open the import waits in the pending edits; engine-guardian's
// ApplyPending writes it before Engine opens the library again, and the record follows.
func TestTraktorImportQueuedWhileEngineHasTheLibrary(t *testing.T) {
	ctx := context.Background()
	f := newTraktorFixture(t, sampleTree(), true)
	before, _, beatsBefore, _, _ := f.row()
	release := holdOpen(t, filepath.Join(f.root, "Engine Library", "Database2", "m.db"))
	rep, err := ImportTraktor(ctx, f.root, TraktorOptions{})
	if err != nil || rep.Queued != 1 || rep.Tracks[0].Result != TraktorQueued || len(rep.Tracks[0].Pads) != 2 {
		t.Fatalf("queued: %+v %v", rep, err)
	}
	if c, _, b, _, _ := f.row(); !bytes.Equal(c, before) || !bytes.Equal(b, beatsBefore) {
		t.Fatal("m.db was written while Engine had it open")
	}
	again, err := ImportTraktor(ctx, f.root, TraktorOptions{})
	if err != nil || again.Tracks[0].Why != WhyAlreadyQueued {
		t.Fatalf("second run while queued: %+v %v", again, err)
	}
	release()
	n, err := ApplyPending(ctx, f.root)
	if err != nil || n != 1 {
		t.Fatalf("apply: %d %v", n, err)
	}
	if p := f.pads(); !approx(p[0], traktorSamples(30756.881)) || !approx(p[6], traktorSamples(230436.881)) {
		t.Fatalf("applied pads %v", p)
	}
	if a, _, _ := f.gridAnchor(); !approx(a, traktorSamples(36.882)) {
		t.Fatalf("applied grid %v", a)
	}
	if rec, _ := readTraktorRecord(f.root); rec.Tracks["1"].Tag == "" {
		t.Fatal("no record after apply")
	}
	if _, err := os.Stat(pendingPath(f.root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("queue left: %v", err)
	}
	if r, _ := ImportTraktor(ctx, f.root, TraktorOptions{}); r.Tracks[0].Why != WhyAlreadyImported {
		t.Fatalf("after apply: %+v", r)
	}
}

// A row Engine has not analysed gets its cues but no grid (Engine's first analysis would replace it).
func TestTraktorImportUnanalysedRow(t *testing.T) {
	f := newTraktorFixture(t, sampleTree(), false)
	rep, err := ImportTraktor(context.Background(), f.root, TraktorOptions{})
	if err != nil || rep.Imported != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	if p := f.pads(); !approx(p[0], traktorSamples(30756.881)) {
		t.Fatalf("pads %v", p)
	}
	_, _, beats, key, _ := f.row()
	if len(beats) != 0 || !key.Valid || key.Int64 != int64(EngineKey("Cm").(int)) {
		t.Fatalf("beats %d bytes, key %v (want Cm = %v)", len(beats), key, EngineKey("Cm"))
	}
}

func TestTraktorImportLeavesRekordboxLibrariesAlone(t *testing.T) {
	f := newTraktorFixture(t, sampleTree(), true)
	state := filepath.Join(f.root, "Engine Library", "Database2", ".rb-bridge-state.db")
	if err := os.WriteFile(state, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _, _, _, _ := f.row()
	if _, err := ImportTraktor(context.Background(), f.root, TraktorOptions{Overwrite: true}); !errors.Is(err, ErrRekordboxLibrary) {
		t.Fatalf("err %v", err)
	}
	if c, _, _, _, _ := f.row(); !bytes.Equal(c, before) {
		t.Fatal("a rekordbox library changed")
	}
}

func TestTraktorImportPreviewWritesNothing(t *testing.T) {
	f := newTraktorFixture(t, sampleTree(), true)
	before, _, beats, _, _ := f.row()
	rep, err := ImportTraktor(context.Background(), f.root, TraktorOptions{DryRun: true})
	if err != nil || rep.Preview != 1 || rep.Tracks[0].Result != TraktorWouldImport || len(rep.Tracks[0].Pads) != 2 || rep.Tracks[0].Grid == "" {
		t.Fatalf("%+v %v", rep, err)
	}
	if c, _, b, _, _ := f.row(); !bytes.Equal(c, before) || !bytes.Equal(b, beats) {
		t.Fatal("preview wrote")
	}
	if _, err := os.Stat(traktorRecordPath(f.root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview wrote a record")
	}
}

func TestTraktorImportFilesWithoutDataAndFolders(t *testing.T) {
	ctx := context.Background()
	f := newTraktorFixture(t, nil, true)
	rep, err := ImportTraktor(ctx, f.root, TraktorOptions{})
	if err != nil || rep.Checked != 1 || rep.WithTag != 0 || len(rep.Tracks) != 0 {
		t.Fatalf("no tag: %+v %v", rep, err)
	}
	// A damaged tag is reported, not imported.
	bad := append(tf.ID3Tag(3, tf.PrivFrame("TRAKTOR4", []byte{1, 2, 3})), tf.MP3Stream44k(8, 576)...)
	if err := os.WriteFile(filepath.Join(f.root, "Music", "bad.mp3"), bad, 0o644); err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO Track(id,path,filename) VALUES(2,'../Music/bad.mp3','bad.mp3'),(3,'../Other/x.mp3','x.mp3'),(4,'../Music/c.flac','c.flac')`)
	rep, err = ImportTraktor(ctx, f.root, TraktorOptions{Folder: filepath.Join(f.root, "Music")})
	if err != nil || rep.Checked != 2 || rep.WithTag != 1 || rep.Tracks[0].Why != WhyTagDamaged {
		t.Fatalf("folder: %+v %v", rep, err)
	}
	// What could not be read is said, not only that something could not.
	js, _ := json.Marshal(rep)
	if !bytes.Contains(js, []byte(`"why":"tag-damaged","detail":"Traktor data is damaged: truncated frame header"`)) || rep.Reasons[WhyTagDamaged] != 1 || len(rep.Reasons) != 1 {
		t.Fatalf("json: %s", js)
	}
}

// brokenDrive gives a file's data up to a point, and then what a dying stick or server gives.
type brokenDrive struct {
	data []byte
	from int64
	err  error
}

func (b brokenDrive) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > b.from {
		return 0, b.err
	}
	return bytes.NewReader(b.data).ReadAt(p, off)
}

// A file the drive does not give is unreadable, not "tag-damaged", wherever the reading breaks off; and what goes into the log
// about it names no file.
func TestTraktorImportOfAFileTheDriveDoesNotGive(t *testing.T) {
	tree := tf.TraktorSample()
	mp3 := tf.TraktorMP3(&tree, 40, 576)
	eio := &fs.PathError{Op: "read", Path: "/media/STICK/Music/Artist - Title.mp3", Err: syscall.EIO}
	priv := int64(bytes.Index(mp3, []byte("TRAKTOR4")))
	audio := int64(bytes.Index(mp3, []byte{0xff, 0xfb}))
	if priv < 20 || audio < priv {
		t.Fatalf("fixture: tag at %d, audio at %d", priv, audio)
	}
	for _, from := range []int64{0, 12, priv, priv + 20, audio} {
		job, why := readTraktorJobFrom(brokenDrive{mp3, from, eio}, int64(len(mp3)), "Artist - Title.mp3", traktorCandidate{}, TraktorOptions{})
		if why != WhyFileUnreadable || job == nil || job.detail != "input/output error" {
			t.Errorf("from byte %d: why %q, job %+v", from, why, job)
		}
	}
	if _, why := readTraktorJobFrom(brokenDrive{mp3, int64(len(mp3)), eio}, int64(len(mp3)), "x.mp3", traktorCandidate{}, TraktorOptions{}); why != "" {
		t.Errorf("a file read whole: %q", why)
	}
}

// The beat grid repair leaves a grid the Traktor import wrote alone, like a rekordbox grid.
func TestBeatgridRepairRefusesATraktorGrid(t *testing.T) {
	ctx := context.Background()
	f := newTraktorFixture(t, sampleTree(), true)
	if _, err := ImportTraktor(ctx, f.root, TraktorOptions{}); err != nil {
		t.Fatal(err)
	}
	_, _, beats, _, _ := f.row()
	_, err := RepairBeatgrid(ctx, f.root, BeatgridRepair{TrackID: 1, Audited: beats, Anchors: []GridAnchor{{SamplePos: 0, Beat: 0}, {SamplePos: 44100 * 60, Beat: 125}}})
	if !errors.Is(err, ErrGridImported) {
		t.Fatalf("repair: %v", err)
	}
	if err := QueueBeatgridRepair(ctx, f.root, beats, 1, []GridAnchor{{SamplePos: 0, Beat: 0}, {SamplePos: 44100 * 60, Beat: 125}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyPending(ctx, f.root); err != nil {
		t.Fatal(err)
	}
	if _, _, b, _, _ := f.row(); !bytes.Equal(b, beats) {
		t.Fatal("a queued repair replaced the Traktor grid")
	}
}

// A row Engine had not analysed gets the cues first; once Engine analysed it, the next run brings
// the grid alone and leaves the cues as the DJ has them now (found in the real-Engine sandbox: the
// first import met Engine's fresh, unanalysed row).
func TestTraktorImportGridFollowsEngineAnalysis(t *testing.T) {
	ctx := context.Background()
	f := newTraktorFixture(t, sampleTree(), false)
	if _, err := ImportTraktor(ctx, f.root, TraktorOptions{}); err != nil {
		t.Fatal(err)
	}
	if rec, _ := readTraktorRecord(f.root); !rec.Tracks["1"].GridPending {
		t.Fatalf("the grid should wait for Engine's analysis: %+v", rec.Tracks["1"])
	}
	// Still unanalysed: nothing to do, the grid keeps waiting.
	if rep, _ := ImportTraktor(ctx, f.root, TraktorOptions{}); rep.Imported != 0 || rep.Tracks[0].Why != WhyGridWaits {
		t.Fatalf("unanalysed again: %+v", rep)
	}
	if rec, _ := readTraktorRecord(f.root); !rec.Tracks["1"].GridPending {
		t.Fatal("the grid stopped waiting")
	}
	// The DJ moves pad A on the deck; Engine analyses the row (automatic grid, its own key).
	pos := 1000.0
	p, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 300, BPM: 124.9},
		&rekordbox.Analysis{Beats: []rekordbox.Beat{{Number: 1, BPM: 124.9, TimeMS: 20}}})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE PerformanceData SET trackData=?,beatData=? WHERE trackId=1`, p.TrackData, p.Beats)
	f.exec(`UPDATE Track SET isAnalyzed=1, key=3 WHERE id=1`)
	if err := SetQuickCue(ctx, f.db, 1, 0, "", "", &pos); err != nil {
		t.Fatal(err)
	}
	cuesBefore, loopsBefore, _, _, _ := f.row()
	rep, err := ImportTraktor(ctx, f.root, TraktorOptions{})
	if err != nil || rep.Imported != 1 || rep.Tracks[0].Grid == "" || len(rep.Tracks[0].Pads) != 0 {
		t.Fatalf("grid follow-up: %+v %v", rep, err)
	}
	cues, loops, _, key, _ := f.row()
	if !bytes.Equal(cues, cuesBefore) || !bytes.Equal(loops, loopsBefore) || key.Int64 != 3 {
		t.Fatal("the grid follow-up touched the cues, loops or key")
	}
	if a, _, _ := f.gridAnchor(); !approx(a, traktorSamples(36.882)) {
		t.Fatalf("grid anchor %v", a)
	}
	if rec, _ := readTraktorRecord(f.root); rec.Tracks["1"].GridPending || rec.Tracks["1"].Grid == "" {
		t.Fatalf("record after the grid: %+v", rec.Tracks["1"])
	}
	if r, _ := ImportTraktor(ctx, f.root, TraktorOptions{}); r.Tracks[0].Why != WhyAlreadyImported {
		t.Fatalf("third run: %+v", r)
	}
	f.sourceUntouched()
}

// Saved loops keep Traktor's exact start and length: a hot loop in its pad's loop slot (with its hot
// cue at the loop start, as the rekordbox import does), a loop without a button in the first free
// loop slot; names are kept.
func TestTraktorImportLoopsExact(t *testing.T) {
	tree := tf.TraktorTree(125, -1, []tf.TraktorCue{
		{Name: "Drop loop", Type: 5, StartMS: 64000.5, LengthMS: 7680.25, HotCue: 3},
		{Name: "Outro", Type: 5, StartMS: 200000.75, LengthMS: 3840.125, HotCue: -1},
		{Name: "Intro", Type: 0, StartMS: 1234.567, HotCue: 1},
	})
	f := newTraktorFixture(t, &tree, true)
	rep, err := ImportTraktor(context.Background(), f.root, TraktorOptions{SlotMode: traktor.SlotsButtons})
	if err != nil || rep.Imported != 1 || len(rep.Tracks[0].Loops) != 2 {
		t.Fatalf("%+v %v", rep, err)
	}
	cues, loops, _, _, _ := f.row()
	_, slots, ok := traktorLoopSlots(loops)
	if !ok {
		t.Fatal("loops do not parse")
	}
	check := func(i int, start, length float64, name string) {
		t.Helper()
		s, e, set := loopSet(slots[i])
		if !set || !approx(s, traktorSamples(start)) || !approx(e, traktorSamples(start+length)) || string(slots[i][1:1+slots[i][0]]) != name {
			t.Fatalf("loop %c: set=%v %v..%v name %q, want %v..%v %q", 'A'+i, set, s, e, slots[i][1:1+slots[i][0]], traktorSamples(start), traktorSamples(start+length), name)
		}
	}
	check(3, 64000.5, 7680.25, "Drop loop")
	check(0, 200000.75, 3840.125, "Outro")
	if p := f.pads(); !approx(p[3], traktorSamples(64000.5)) || !approx(p[1], traktorSamples(1234.567)) || p[0] != -1 {
		t.Fatalf("pads %v", p)
	}
	raw := mustUncompress(t, cues)
	qs, _, _ := traktorQuickSlots(raw)
	if got := string(qs[1][1 : 1+qs[1][0]]); got != "Intro" {
		t.Fatalf("pad B name %q", got)
	}
}

// The reporter's preview of 632 songs said "skipped 1: timing-unknown" and did not say which (#505).
// The songs left out are listed once more by themselves, also those beyond the limit of the list.
func TestTraktorReportNamesTheSongsItLeavesOut(t *testing.T) {
	f := newTraktorFixture(t, sampleTree(), true)
	odd := append(tf.ID3Tag(3, tf.PrivFrame("TRAKTOR4", tf.TraktorPayload(*sampleTree(), false))), bytes.Repeat([]byte("no MPEG frames in here "), 400)...)
	if err := os.WriteFile(filepath.Join(f.root, "Music", "odd.mp3"), odd, 0o644); err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO Track(id,path,filename) VALUES(2,'../Music/odd.mp3','odd.mp3')`)
	rep, err := ImportTraktor(context.Background(), f.root, TraktorOptions{DryRun: true, MaxListed: 1})
	if err != nil || rep.Preview != 1 || rep.Skipped != 1 || len(rep.Tracks) != 1 || rep.More != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	if len(rep.Left) != 1 || rep.Left[0].Path != "../Music/odd.mp3" || rep.Left[0].Why != WhyTimingUnknown || rep.Left[0].Detail == "" {
		t.Fatalf("left out: %+v", rep.Left)
	}
}
