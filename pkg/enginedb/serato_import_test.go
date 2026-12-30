package enginedb

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// The fixture MP3 is LAME CBR at 44.1 kHz with an encoder delay of 576. Serato counts from the tag
// frame and trims nothing; Engine trims the frame, the delay and 529 (#591).
const seratoDelta = 1152 + 576 + 529

func seratoSamples(ms uint32) float64 { return max(0, float64(ms)*44.1-seratoDelta) }

// newSeratoFixture is the Traktor fixture with data as Music/a.mp3.
func newSeratoFixture(t *testing.T, data []byte, analysed bool) *traktorFixture {
	t.Helper()
	f := newTraktorFixture(t, nil, analysed)
	f.data = data
	if err := os.Remove(f.file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.file, data, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f.file, f.mod, f.mod); err != nil {
		t.Fatal(err)
	}
	return f
}

type cueShown struct {
	Name  string
	Pos   float64
	Color string // ARGB
}

type loopShown struct {
	Name       string
	Start, End float64
	Color      string
}

func shownCues(t *testing.T, blob []byte) (out [8]*cueShown) {
	t.Helper()
	slots, _, ok := traktorQuickSlots(mustUncompress(t, blob))
	if !ok {
		t.Fatal("hot cues do not parse")
	}
	for i, s := range slots {
		if pos, set := quickCueSet(s); set {
			out[i] = &cueShown{string(s[1 : 1+int(s[0])]), pos, fmt.Sprintf("%x", s[len(s)-4:])}
		}
	}
	return out
}

func shownLoops(t *testing.T, blob []byte) (out [8]*loopShown) {
	t.Helper()
	_, slots, ok := traktorLoopSlots(blob)
	if !ok {
		t.Fatal("loops do not parse")
	}
	for i, s := range slots {
		if start, end, set := loopSet(s); set {
			out[i] = &loopShown{string(s[1 : 1+int(s[0])]), start, end, fmt.Sprintf("%x", s[len(s)-4:])}
		}
	}
	return out
}

func (f *traktorFixture) serato(t *testing.T, opts TraktorOptions) TraktorReport {
	t.Helper()
	opts.Source = SourceSerato
	rep, err := ImportTraktor(context.Background(), f.root, opts)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func checkSeratoSample(t *testing.T, f *traktorFixture) {
	t.Helper()
	cueBlob, loopBlob, _, _, _ := f.row()
	cues, loops := shownCues(t, cueBlob), shownLoops(t, loopBlob)
	wantCues := [8]*cueShown{
		0: {"Intro Ü", 0, "ffcc0000"},
		2: {"Drop 中文 🎧", seratoSamples(30732), "ffcccc00"},
		7: {"", seratoSamples(230436), "ff0000cc"},
	}
	wantLoops := [8]*loopShown{
		0: {"Break", seratoSamples(64000), seratoSamples(72000), "ff27aae1"},
		3: {"", seratoSamples(128000), seratoSamples(135680), "ff27aae1"},
	}
	for i := range 8 {
		if !reflect.DeepEqual(cues[i], wantCues[i]) {
			t.Errorf("pad %c: %+v, want %+v", 'A'+i, cues[i], wantCues[i])
		}
		if !reflect.DeepEqual(loops[i], wantLoops[i]) {
			t.Errorf("saved loop %d: %+v, want %+v", i+1, loops[i], wantLoops[i])
		}
	}
}

// Pads A, C and H with names and colours, the two loops in saved loops 1 and 4 and on no pad; grid,
// key and main cue stay as Engine had them; preview says what the import does.
func TestSeratoImport(t *testing.T) {
	f := newSeratoFixture(t, tf.SeratoSampleMP3(), true)
	_, _, beats, key, bpm := f.row()
	before := mustUncompress(t, func() []byte { c, _, _, _, _ := f.row(); return c }())
	preview := f.serato(t, TraktorOptions{DryRun: true})
	if c, _, _, _, _ := f.row(); !bytes.Equal(mustUncompress(t, c), before) {
		t.Fatal("preview wrote")
	}
	if preview.Preview != 1 || preview.WithTag != 1 || preview.Tracks[0].Result != TraktorWouldImport {
		t.Fatalf("preview: %+v", preview)
	}
	rep := f.serato(t, TraktorOptions{})
	if rep.Imported != 1 || rep.Checked != 1 || rep.WithTag != 1 {
		t.Fatalf("import: %+v", rep)
	}
	line := rep.Tracks[0]
	line.Result = TraktorWouldImport
	if !reflect.DeepEqual(line, preview.Tracks[0]) || len(line.Pads) != 3 || len(line.Loops) != 2 || line.Grid != "" || line.Key != "" || line.Main != "" {
		t.Fatalf("preview %+v\nimport %+v", preview.Tracks[0], line)
	}
	checkSeratoSample(t, f)
	cues, _, b2, k2, bpm2 := f.row()
	after := mustUncompress(t, cues)
	if !bytes.Equal(b2, beats) || k2 != key || bpm2 != bpm || !bytes.Equal(after[len(after)-17:], before[len(before)-17:]) {
		t.Error("the grid, the key or the main cue changed")
	}
	f.sourceUntouched()
	rec, err := readImportRecord(f.root, SourceSerato)
	if err != nil || rec.Tracks["1"].Tag == "" || rec.Tracks["1"].Delta != seratoDelta {
		t.Fatalf("record: %+v %v", rec, err)
	}
	if _, err := os.Stat(importRecordPath(f.root, "")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the Serato import wrote the Traktor record: %v", err)
	}
	// Twice in a row: nothing.
	blob1, loop1, _, _, _ := f.row()
	again := f.serato(t, TraktorOptions{})
	if again.Imported != 0 || again.Tracks[0].Why != WhyAlreadyImported {
		t.Fatalf("second run: %+v", again)
	}
	if b, l, _, _, _ := f.row(); !bytes.Equal(b, blob1) || !bytes.Equal(l, loop1) {
		t.Fatal("second run changed the row")
	}
}

// The DJ's own pad and loop stay unless the DJ asks to replace them; a pad Serato does not have
// stays in both cases.
func TestSeratoImportKeepAndReplace(t *testing.T) {
	ctx := context.Background()
	f := newSeratoFixture(t, tf.SeratoSampleMP3(), true)
	for slot, ms := range map[int]float64{0: 1000, 4: 2000} {
		v := ms * 44.1
		if err := SetQuickCue(ctx, f.db, 1, slot, "Mine", "#FF0000", &v); err != nil {
			t.Fatal(err)
		}
	}
	_, loopBlob, _, _, _ := f.row()
	head, slots, ok := traktorLoopSlots(loopBlob)
	if !ok {
		t.Fatal("no loops blob")
	}
	mine := []byte{4, 'M', 'i', 'n', 'e'}
	mine = little.AppendUint64(mine, math.Float64bits(4410))
	mine = little.AppendUint64(mine, math.Float64bits(8820))
	slots[0] = append(mine, 1, 1, 255, 1, 2, 3)
	blob := append([]byte(nil), head...)
	for _, s := range slots {
		blob = append(blob, s...)
	}
	f.exec(`UPDATE PerformanceData SET loops=? WHERE trackId=1`, blob)

	rep := f.serato(t, TraktorOptions{})
	cueBlob, loopBlob, _, _, _ := f.row()
	cues, loops := shownCues(t, cueBlob), shownLoops(t, loopBlob)
	if cues[0].Name != "Mine" || cues[4].Name != "Mine" || cues[2] == nil || cues[7] == nil || loops[0].Name != "Mine" || loops[3] == nil {
		t.Fatalf("keep: %+v %+v", cues, loops)
	}
	if got := strings.Join(rep.Tracks[0].Kept, ","); got != "loop A,pad A" {
		t.Fatalf("kept: %q", got)
	}
	rep = f.serato(t, TraktorOptions{Overwrite: true})
	cueBlob, loopBlob, _, _, _ = f.row()
	cues, loops = shownCues(t, cueBlob), shownLoops(t, loopBlob)
	if rep.Imported != 1 || cues[0].Name != "Intro Ü" || cues[4] == nil || cues[4].Name != "Mine" || loops[0].Name != "Break" {
		t.Fatalf("replace: %+v %+v %+v", rep, cues, loops)
	}
}

// Both programs in one file: each import is its own, and neither counts as done for the other.
func TestSeratoAndTraktorInOneFile(t *testing.T) {
	ctx := context.Background()
	cues, loops := tf.SeratoSample()
	tree := tf.TraktorSample()
	frames := append([]tf.ID3Frame{tf.PrivFrame("TRAKTOR4", tf.TraktorPayload(tree, false))}, tf.SeratoFrames(tf.SeratoMarkers2(tf.SeratoEntries(cues, loops)...), nil)...)
	f := newSeratoFixture(t, tf.SeratoMP3(frames, 40, 576), true)
	if rep := f.serato(t, TraktorOptions{}); rep.Imported != 1 {
		t.Fatalf("serato: %+v", rep)
	}
	checkSeratoSample(t, f)
	rep, err := ImportTraktor(ctx, f.root, TraktorOptions{})
	if err != nil || rep.Tracks[0].Why == WhyAlreadyImported || rep.Imported != 1 {
		t.Fatalf("traktor after serato: %+v %v", rep, err)
	}
	// Traktor's pad A is Serato's now and is kept; its pad G was free.
	cueBlob, _, _, _, _ := f.row()
	got := shownCues(t, cueBlob)
	if got[0].Name != "Intro Ü" || got[6] == nil {
		t.Fatalf("pads: %+v", got)
	}
	if rep := f.serato(t, TraktorOptions{}); rep.Tracks[0].Why != WhyAlreadyImported {
		t.Fatalf("serato again: %+v", rep)
	}
	f.sourceUntouched()
}

// While Engine has the library open the import waits; a queued Traktor import of the same song is not
// thrown away by a Serato one, and the preview counts it.
func TestSeratoImportQueued(t *testing.T) {
	ctx := context.Background()
	cues, loops := tf.SeratoSample()
	tree := tf.TraktorSample()
	frames := append([]tf.ID3Frame{tf.PrivFrame("TRAKTOR4", tf.TraktorPayload(tree, false))}, tf.SeratoFrames(tf.SeratoMarkers2(tf.SeratoEntries(cues, loops)...), tf.SeratoMarkers(cues, loops))...)
	f := newSeratoFixture(t, tf.SeratoMP3(frames, 40, 576), true)
	before, _, _, _, _ := f.row()
	release := holdOpen(t, filepath.Join(f.root, "Engine Library", "Database2", "m.db"))
	if rep, err := ImportTraktor(ctx, f.root, TraktorOptions{}); err != nil || rep.Queued != 1 {
		t.Fatalf("traktor queued: %+v %v", rep, err)
	}
	preview := f.serato(t, TraktorOptions{DryRun: true})
	if got := strings.Join(preview.Tracks[0].Kept, ","); got != "pad A" {
		t.Fatalf("the preview does not count the waiting Traktor import: kept %q, %+v", got, preview.Tracks[0])
	}
	rep := f.serato(t, TraktorOptions{})
	if rep.Queued != 1 || rep.Tracks[0].Result != TraktorQueued || !reflect.DeepEqual(rep.Tracks[0].Pads, preview.Tracks[0].Pads) {
		t.Fatalf("serato queued: %+v", rep)
	}
	if again := f.serato(t, TraktorOptions{}); again.Tracks[0].Why != WhyAlreadyQueued {
		t.Fatalf("serato while queued: %+v", again)
	}
	if c, _, _, _, _ := f.row(); !bytes.Equal(c, before) {
		t.Fatal("m.db was written while Engine had it open")
	}
	counts, _, err := ReadPendingState(f.root)
	if err != nil || counts.Serato != 1 || counts.Traktor != 1 || counts.Total() != 2 {
		t.Fatalf("counts: %+v %v", counts, err)
	}
	release()
	if n, err := ApplyPending(ctx, f.root); err != nil || n != 2 {
		t.Fatalf("apply: %d %v", n, err)
	}
	cueBlob, loopBlob, _, _, _ := f.row()
	got := shownCues(t, cueBlob)
	if got[0] == nil || got[2] == nil || got[2].Name != "Drop 中文 🎧" || got[6] == nil || got[7] == nil || shownLoops(t, loopBlob)[3] == nil {
		t.Fatalf("applied: %+v", got)
	}
	for _, source := range []string{"", SourceSerato} {
		if rec, _ := readImportRecord(f.root, source); rec.Tracks["1"].Tag == "" {
			t.Fatalf("no record for %q", source)
		}
	}
	if rep := f.serato(t, TraktorOptions{}); rep.Tracks[0].Why != WhyAlreadyImported {
		t.Fatalf("after apply: %+v", rep)
	}
}

func TestSeratoCanBeRetriedAfterDiscardingAnOverlappingTraktorImport(t *testing.T) {
	ctx := context.Background()
	cues, _ := tf.SeratoSample()
	cues = cues[:1] // only pad A, which the queued Traktor import also fills
	tree := tf.TraktorSample()
	frames := append([]tf.ID3Frame{tf.PrivFrame("TRAKTOR4", tf.TraktorPayload(tree, false))}, tf.SeratoFrames(tf.SeratoMarkers2(tf.SeratoEntries(cues, nil)...), tf.SeratoMarkers(cues, nil))...)
	f := newSeratoFixture(t, tf.SeratoMP3(frames, 40, 576), true)
	before, _, _, _, _ := f.row()
	release := holdOpen(t, filepath.Join(f.root, "Engine Library", "Database2", "m.db"))
	if rep, err := ImportTraktor(ctx, f.root, TraktorOptions{}); err != nil || rep.Queued != 1 {
		t.Fatalf("Traktor queued: %+v %v", rep, err)
	}
	if rep := f.serato(t, TraktorOptions{}); rep.Imported != 0 || rep.Queued != 0 || rep.Skipped != 1 {
		t.Fatalf("Serato should find the forecast already fills the same pad: %+v", rep)
	}
	if rec, _ := readImportRecord(f.root, SourceSerato); rec.Tracks["1"].Tag != "" {
		t.Errorf("Serato was recorded done before its pad was set")
	}
	if counts, err := DiscardPending(ctx, f.root); err != nil || counts.Traktor != 1 || counts.Serato != 0 {
		t.Fatalf("discard the uncommitted Traktor import: %+v %v", counts, err)
	}
	if c, _, _, _, _ := f.row(); !bytes.Equal(c, before) {
		t.Fatal("m.db was written while Engine had it open")
	}
	release()
	if rep := f.serato(t, TraktorOptions{}); rep.Imported != 1 {
		t.Fatalf("ordinary Serato import after discard: %+v", rep)
	}
	c, _, _, _, _ := f.row()
	if shownCues(t, c)[0] == nil {
		t.Fatal("Serato pad A was not set")
	}
}

// The drive is pulled out, or the power fails, between the write and the shortening of the queue:
// the next insertion ends with the same library.
func TestSeratoImportPowerCut(t *testing.T) {
	ctx := context.Background()
	onePerPortion(t)
	f := newSeratoFixture(t, tf.SeratoSampleMP3(), true)
	release := holdOpen(t, filepath.Join(f.root, "Engine Library", "Database2", "m.db"))
	f.serato(t, TraktorOptions{Overwrite: true})
	release()
	p := pendingPath(f.root)
	queue, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var cut []byte
	pendingCommitted = func() { cut, _ = os.ReadFile(p) }
	_, err = ApplyPending(ctx, f.root)
	pendingCommitted = nil
	if err != nil || !bytes.Equal(cut, queue) {
		t.Fatalf("the queue was shortened before the write: %v", err)
	}
	cues, loops, _, _, _ := f.row()
	if err := os.WriteFile(p, queue, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyPending(ctx, f.root); err != nil {
		t.Fatal(err)
	}
	if c, l, _, _, _ := f.row(); !bytes.Equal(c, cues) || !bytes.Equal(l, loops) || HasPending(f.root) {
		t.Fatal("applied a second time, the library is another one")
	}
	checkSeratoSample(t, f)
}

// What is left out is said: a damaged tag, a kind of MP3 without a timing rule, a tag without cues,
// Serato data in another container. A file without Serato data is counted and not listed.
func TestSeratoImportSaysWhatItLeavesOut(t *testing.T) {
	cues, loops := tf.SeratoSample()
	f := newSeratoFixture(t, tf.SeratoSampleMP3(), true)
	write := func(id int, name string, data []byte) {
		if err := os.WriteFile(filepath.Join(f.root, "Music", name), data, 0o644); err != nil {
			t.Fatal(err)
		}
		f.exec(`INSERT INTO Track(id,path,filename) VALUES(?,?,?)`, id, "../Music/"+name, name)
	}
	m2 := tf.SeratoMarkers2(tf.SeratoEntries(cues, loops)...)
	write(2, "damaged.mp3", tf.SeratoMP3(tf.SeratoFrames([]byte{1, 1, '!'}, nil), 8, 576))
	audio32 := make([]byte, 8*576) // MPEG-1 L3, 128 kbps, 32 kHz: 576 bytes a frame, led by a LAME Info frame
	for i := 0; i < len(audio32); i += 576 {
		copy(audio32[i:], []byte{0xff, 0xfb, 0x98, 0x40})
	}
	copy(audio32[36:], tf.MP3Stream44k(1, 576)[36:64+36])
	write(3, "slow.mp3", append(tf.ID3Tag(4, tf.SeratoFrames(m2, nil)...), audio32...))
	write(4, "analysed.mp3", tf.SeratoMP3(tf.SeratoFrames(tf.SeratoMarkers2(tf.SeratoEntries(nil, nil)...), tf.SeratoMarkers(nil, nil)), 8, 576))
	write(5, "plain.mp3", tf.TraktorMP3(nil, 8, 576))
	flac := append([]byte("fLaC\x00\x00\x00\x22"), make([]byte, 34)...)
	comment := "SERATO_MARKERS_V2=AAAA"
	flac = append(flac, 0x84, 0, 0, byte(12+len(comment)), 0, 0, 0, 0, 1, 0, 0, 0, byte(len(comment)), 0, 0, 0)
	write(6, "other.flac", append(flac, comment...))
	write(7, "plain.flac", []byte("fLaC\x80\x00\x00\x00"))

	rep := f.serato(t, TraktorOptions{DryRun: true})
	why := map[string]string{}
	for _, l := range rep.Tracks {
		why[filepath.Base(l.Path)] = l.Why
	}
	want := map[string]string{"a.mp3": "", "damaged.mp3": WhyTagDamaged, "slow.mp3": WhyTimingUnknown, "analysed.mp3": WhyNothingToImport, "other.flac": WhyNotMP3}
	if !reflect.DeepEqual(why, want) || rep.Checked != 7 || rep.WithTag != 5 || rep.Preview != 1 || rep.Skipped != 4 {
		js, _ := json.Marshal(rep)
		t.Fatalf("%s", js)
	}
	// The Traktor import looks at MP3 files only, as before.
	tk, err := ImportTraktor(context.Background(), f.root, TraktorOptions{DryRun: true})
	if err != nil || tk.Checked != 5 || tk.WithTag != 0 {
		t.Fatalf("traktor: %+v %v", tk, err)
	}
}

func TestSeratoImportLeavesRekordboxLibrariesAlone(t *testing.T) {
	f := newSeratoFixture(t, tf.SeratoSampleMP3(), true)
	if err := os.WriteFile(filepath.Join(f.root, "Engine Library", "Database2", ".rb-bridge-state.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportTraktor(context.Background(), f.root, TraktorOptions{Source: SourceSerato, Overwrite: true}); !errors.Is(err, ErrRekordboxLibrary) {
		t.Fatalf("err %v", err)
	}
}

// A NAS song's Serato data goes into Engine's streamed rows the same way, through the queue, with a
// record of its own.
func TestSeratoStreamedQueuesThenApplies(t *testing.T) {
	ctx := context.Background()
	f := newStreamedFixture(t)
	f.mp3 = tf.SeratoSampleMP3()
	opts := TraktorStreamOptions{TraktorOptions: TraktorOptions{Source: SourceSerato}}
	rep, err := ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{f.remote(streamedURI)}, opts)
	if err != nil || rep.Queued != 2 || rep.WithTag != 1 {
		t.Fatalf("import: %+v %v", rep, err)
	}
	if again, _ := ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{f.remote(streamedURI)}, opts); again.Queued != 0 || again.Tracks[0].Why != WhyAlreadyQueued {
		t.Fatalf("while queued: %+v", again)
	}
	if n, err := ApplyPending(ctx, f.root); err != nil || n != 2 {
		t.Fatalf("apply: %d %v", n, err)
	}
	for _, x := range []struct {
		db *sql.DB
		id int
	}{{f.stm, 5}, {f.mdb, 9}} {
		c := rowCues(t, x.db, x.id)
		if !approx(cueSlotPos(t, c, 2), seratoSamples(30732)) || cueSlotPos(t, c, 1) != -1 {
			t.Fatalf("row %d: %v", x.id, cueSlotPos(t, c, 2))
		}
	}
	rec, _ := readImportRecord(f.root, SourceSerato)
	if rec.Tracks["stm:5"].Path != streamedURI || rec.Tracks["9"].Path != streamedURI {
		t.Fatalf("record: %+v", rec.Tracks)
	}
	if _, err := os.Stat(traktorRecordPath(f.root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a Traktor record: %v", err)
	}
	if again, _ := ImportTraktorStreamed(ctx, f.libs(), []TraktorRemote{f.remote(streamedURI)}, opts); again.Queued != 0 || again.Tracks[0].Why != WhyAlreadyImported {
		t.Fatalf("after apply: %+v", again)
	}
}

// A loop that begins in the start of the file that Engine trims (here 51 ms) keeps its length, within
// a millisecond of the song's start; one that begins behind it is where Serato has it.
func TestSeratoLoopAtTheStartKeepsItsLength(t *testing.T) {
	loops := []tf.SeratoLoop{{Slot: 0, Start: 0, End: 4000, RGB: 0x27aae1}, {Slot: 1, Start: 51, End: 2051, RGB: 0x27aae1}, {Slot: 2, Start: 52, End: 1052, RGB: 0x27aae1}}
	f := newSeratoFixture(t, tf.SeratoMP3(tf.SeratoFrames(tf.SeratoMarkers2(tf.SeratoEntries(nil, loops)...), nil), 40, 576), true)
	f.serato(t, TraktorOptions{})
	_, blob, _, _, _ := f.row()
	got := shownLoops(t, blob)
	for i, ms := range []float64{4000, 2000, 1000} {
		l := got[i]
		if l == nil || l.Start < 0 || l.Start > 44.1 || math.Abs(l.End-l.Start-ms*44.1) > 1e-6 {
			t.Errorf("loop %d: %+v", i+1, l)
		}
	}
	if got[2] != nil && !approx(got[2].Start, seratoSamples(52)) {
		t.Errorf("a loop behind the trimmed start moved: %+v", got[2])
	}
}

// The file was replaced by one at another sample rate, and Engine has not analysed it again yet. With the library open on the unit the
// import said "the library has all of it already" and noted the song as done: it was passed over for good (#606).
func TestAnImportBesideAnOldAnalysisIsNotDone(t *testing.T) {
	f := newSeratoFixture(t, tf.SeratoSampleMP3(), true)
	var fresh []byte
	if err := f.db.QueryRow("SELECT trackData FROM PerformanceData WHERE trackId=1").Scan(&fresh); err != nil {
		t.Fatal(err)
	}
	old, err := EncodePerformance(rekordbox.Track{SampleRate: 48000, Duration: 300, BPM: 125}, &rekordbox.Analysis{Beats: []rekordbox.Beat{{Number: 1, BPM: 125, TimeMS: 20}}})
	if err != nil {
		t.Fatal(err)
	}
	f.exec("UPDATE PerformanceData SET trackData=? WHERE trackId=1", old.TrackData)
	release := holdOpen(t, filepath.Join(f.root, "Engine Library", "Database2", "m.db"))
	for _, dry := range []bool{true, false} {
		if r := f.serato(t, TraktorOptions{DryRun: dry}); len(r.Tracks) != 1 || r.Tracks[0].Why != WhyRowChanged || r.Queued != 0 {
			t.Fatalf("beside the old analysis, only looked at %v: %+v", dry, r)
		}
	}
	release()
	f.exec("UPDATE PerformanceData SET trackData=? WHERE trackId=1", fresh)
	if r := f.serato(t, TraktorOptions{}); r.Imported != 1 {
		t.Fatalf("after the new analysis: %+v", r)
	}
	checkSeratoSample(t, f)
}
