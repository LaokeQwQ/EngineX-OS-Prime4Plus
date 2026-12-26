package bridge

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Write-back never removes a cue from rekordbox's files that the DJ did not delete on the deck.

func passNow(t *testing.T, mount string) WriteBackResult {
	t.Helper()
	wb, err := WriteBackCues(t.Context(), mount, WriteBackOptions{DateDir: "2026-12-22", SkipPreparingCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	return wb
}

func extHasPad(t *testing.T, mount string, idx int, pad uint32) bool {
	t.Helper()
	for _, c := range readSingleANLZCues(t, mount, issue381ANLZRel(idx, "EXT")) {
		if c.HotCue == pad {
			return true
		}
	}
	return false
}

// storedWithoutCues is a stick with n tracks with hot cue A; Engine stored the first one without it. mark: this deck knows.
func storedWithoutCues(t *testing.T, n int, filled, mark bool) (string, []rules8Track) {
	t.Helper()
	tracks := make([]rules8Track, n)
	for i := range tracks {
		tracks[i].file = rules8File{"lame", 2257, 2257}
	}
	mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
	s := snapshot(t, mount)
	perf := onDemandPerf(t, mount, s.LibraryUUID, trackOf(t, s, tracks[0].rel))
	if !filled {
		root, err := rbstate.StageRoot()
		if err != nil {
			t.Fatal(err)
		}
		if err = os.RemoveAll(filepath.Join(root, s.LibraryUUID)); err != nil {
			t.Fatal(err)
		}
	}
	if mark {
		if err := NoteCuesOwed(s.LibraryUUID, tracks[0].id); err != nil {
			t.Fatal(err)
		}
	}
	engineSaves(t, mount, tracks[0].id, perf)
	return mount, tracks
}

// One track that Engine stored without its cues does not stop the write-back of the others: the DJ's cues on them reach
// rekordbox's files in the same session.
func TestCuesOwedDoNotStopTheOtherTracks(t *testing.T) {
	mount, tracks := storedWithoutCues(t, 2, true, true)
	passNow(t, mount)
	if h := snapshot(t, mount).Header; !h.CuesOwed || !h.Pending.None() {
		t.Fatalf("owed %v, pending %+v: want the row noted and nothing pending", h.CuesOwed, h.Pending)
	}
	rules8Edit(t, mount, tracks[1].id, 1, 1000, 1700001000)
	if passNow(t, mount); !extHasPad(t, mount, 2, 2) {
		t.Fatal("the hot cue the DJ set on another track is not in rekordbox's file")
	}
	if !extHasPad(t, mount, 1, 1) {
		t.Fatal("the first track's own hot cue is gone")
	}
	// The next insert, on another deck, still looks at the row, and only once.
	t.Setenv(rbstate.StageEnv, t.TempDir())
	mountNow(t, mount, MountOptions{OnDemand: true})
	if !readPerfRow(t, mount, tracks[0].id).untouched() || snapshot(t, mount).Header.CuesOwed {
		t.Fatal("the next insert did not put the row right")
	}
	if res := mountNow(t, mount, MountOptions{OnDemand: true}); !res.Bypassed {
		t.Fatalf("the insert after that is not the quick one: %+v", res)
	}
}

// A row without rekordbox's cues that nothing on this deck knows of: Engine analysed the track itself, or the mark is on
// another deck and the stick was pulled before a pass. It never becomes the baseline of the DJ's next edits.
func TestRowWithoutCuesIsNeverTheBaseline(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		filled, moved, insert, now bool
	}{
		{name: "Engine analysed it"},
		{name: "edited before the first pass", now: true},
		{name: "another deck", moved: true},
		{name: "another deck, row filled in between", filled: true, moved: true},
		{name: "another deck, with an insert", filled: true, moved: true, insert: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mount, tracks := storedWithoutCues(t, 1, tc.filled, tc.moved)
			if tc.moved {
				t.Setenv(rbstate.StageEnv, t.TempDir())
			}
			if tc.insert {
				mountNow(t, mount, MountOptions{OnDemand: true})
			}
			if !tc.now {
				passNow(t, mount)
			}
			for i, slot := range []int{1, 2} {
				rules8Edit(t, mount, tracks[0].id, slot, 1000+300*float64(i), 1700001000+int64(i))
				if passNow(t, mount); !extHasPad(t, mount, 1, 1) {
					t.Fatalf("rekordbox's hot cue A is gone after the DJ's cue %d", i+1)
				}
			}
		})
	}
}

// A row that has all of rekordbox's cues is the baseline on a deck that did not fill it too: the DJ's edits are written.
func TestWholeRowOfAnotherDeckIsStillTheBaseline(t *testing.T) {
	tracks := []rules8Track{{file: rules8File{"lame", 2257, 2257}}}
	mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
	t.Setenv(rbstate.StageEnv, t.TempDir())
	passNow(t, mount)
	rules8Edit(t, mount, tracks[0].id, 1, 1000, 1700001000)
	if passNow(t, mount); !extHasPad(t, mount, 1, 1) || !extHasPad(t, mount, 1, 2) {
		t.Fatal("A and the DJ's B are not both in rekordbox's file")
	}
	if snapshot(t, mount).Header.CuesOwed {
		t.Fatal("a whole row is taken for one without cues")
	}
}

// Engine has eight loop slots. A track with more loops in rekordbox keeps them all when the DJ sets a hot cue.
func TestWriteBackKeepsLoopsEngineHasNoSlotFor(t *testing.T) {
	cues := []rekordbox.Cue{rules8A}
	for i := range uint32(10) {
		cues = append(cues, rekordbox.Cue{Loop: true, TimeMS: 300 + 100*i, EndMS: 350 + 100*i, Name: "L"})
	}
	tracks := []rules8Track{{file: rules8File{"lame", 2257, 2257}}}
	mount := rules8Stick(t, tracks, cues, true)
	passNow(t, mount)
	rules8Edit(t, mount, tracks[0].id, 1, 1000, 1700001000)
	passNow(t, mount)
	loops := 0
	for _, c := range readSingleANLZCues(t, mount, issue381ANLZRel(1, "EXT")) {
		if c.Loop && c.HotCue == 0 {
			loops++
		}
	}
	if loops != 10 || !extHasPad(t, mount, 1, 2) {
		t.Fatalf("%d of rekordbox's 10 loops left, the DJ's hot cue B written: %v", loops, extHasPad(t, mount, 1, 2))
	}
	// Eight are Engine's to keep in step: deleted on the deck, one goes from rekordbox's files too.
	eight := cues[1:9]
	deck := enginedb.DeckCues{SampleRate: 44100}
	for i, c := range eight[1:] {
		deck.Loops[i] = &enginedb.DeckLoop{StartSamples: float64(c.TimeMS) * 44.1, EndSamples: float64(c.EndMS) * 44.1}
	}
	if left := mergeEngineCues(eight, deck, 0, false); len(left) != 7 {
		t.Fatalf("%d loops left of eight after one was deleted, want 7", len(left))
	}
}

// ownGrid is a grid Engine's own analysis makes of the track beats is of: beat -4 to the end at one tempo.
func ownGrid(t *testing.T, beats []byte) []byte {
	t.Helper()
	raw, err := enginedb.QUncompress(beats, 1<<20)
	if err != nil || len(raw) < 17 {
		t.Fatalf("%d bytes of grid, %v", len(raw), err)
	}
	const spb, first, n = 22050.0, 700.0, 100 // 120 BPM at 44.1 kHz
	out := bytes.Clone(raw[:17])
	for range 2 {
		out = binary.BigEndian.AppendUint64(out, 2)
		for _, m := range []struct {
			beat int64
			next uint32
		}{{-4, n + 4}, {n, 0}} {
			out = binary.LittleEndian.AppendUint64(out, math.Float64bits(first+float64(m.beat)*spb))
			out = binary.LittleEndian.AppendUint64(out, uint64(m.beat))
			out = binary.LittleEndian.AppendUint32(out, m.next)
			out = binary.LittleEndian.AppendUint32(out, 0)
		}
	}
	blob, err := enginedb.QCompress(append(out, make([]byte, 9)...))
	if err != nil || !enginedb.StockShapedGrid(blob) {
		t.Fatalf("not the shape of Engine's grids: %v", err)
	}
	return blob
}

// Another read filled the row, but Engine had read it empty, analysed the track itself and stored that, and nobody could
// mark it. Engine's own grid says so: the cues were never on the deck.
func TestEnginesOwnGridSaysTheCuesWereNeverThere(t *testing.T) {
	for _, seen := range []bool{false, true} { // true: a pass had seen the filled row before
		tracks := []rules8Track{{file: rules8File{"lame", 2257, 2257}}}
		mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
		s := snapshot(t, mount)
		perf := onDemandPerf(t, mount, s.LibraryUUID, trackOf(t, s, tracks[0].rel))
		if seen {
			trackOf(t, s, tracks[0].rel).Written = enginedb.WrittenDigest(perf.Beats, perf.QuickCues, perf.Loops)
			if err := s.Save(dbDir(mount)); err != nil {
				t.Fatal(err)
			}
		}
		perf.Beats = ownGrid(t, perf.Beats)
		engineSaves(t, mount, tracks[0].id, perf)
		passNow(t, mount)
		if !extHasPad(t, mount, 1, 1) {
			t.Fatalf("seen=%t: rekordbox's hot cue A is gone", seen)
		}
		rules8Edit(t, mount, tracks[0].id, 1, 1000, 1700001000)
		if passNow(t, mount); !extHasPad(t, mount, 1, 1) {
			t.Fatalf("seen=%t: rekordbox's hot cue A is gone after the DJ's cue", seen)
		}
	}
}

// A pass had seen the row whole, then Engine stored its copy without the cues, with rekordbox's grid, and the stick was
// pulled. Nothing in the row tells it from one whose cues the DJ deleted: the mark on the stick does, on the next deck.
func TestMarkGoesWithTheStick(t *testing.T) {
	for _, insert := range []bool{false, true} {
		tracks := []rules8Track{{file: rules8File{"lame", 2257, 2257}}}
		mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
		s := snapshot(t, mount)
		perf := onDemandPerf(t, mount, s.LibraryUUID, trackOf(t, s, tracks[0].rel))
		trackOf(t, s, tracks[0].rel).Written = enginedb.WrittenDigest(perf.Beats, perf.QuickCues, perf.Loops)
		if err := s.Save(dbDir(mount)); err != nil {
			t.Fatal(err)
		}
		if err := NoteCuesOwedOn(mount, s.LibraryUUID, tracks[0].id); err != nil {
			t.Fatal(err)
		}
		engineSaves(t, mount, tracks[0].id, perf)
		t.Setenv(rbstate.StageEnv, t.TempDir()) // the next deck
		if insert {
			mountNow(t, mount, MountOptions{OnDemand: true})
			if !readPerfRow(t, mount, tracks[0].id).untouched() {
				t.Fatal("the insert did not put the row right")
			}
			if _, err := os.Stat(filepath.Join(dbDir(mount), cuesOwedName)); err == nil {
				t.Fatal("the mark is still on the stick")
			}
		}
		if passNow(t, mount); !extHasPad(t, mount, 1, 1) {
			t.Fatalf("insert=%t: rekordbox's hot cue A is gone", insert)
		}
	}
}

// A snapshot without a note of the row (an older EngineX) knows nothing of its cues either.
func TestRowNobodyNotedKeepsRekordboxsCues(t *testing.T) {
	for _, state := range []rbstate.PerfState{rbstate.PerfNone, rbstate.PerfDeck} {
		mount, tracks := storedWithoutCues(t, 1, false, false)
		s := snapshot(t, mount)
		note := trackOf(t, s, tracks[0].rel)
		note.Synced, note.FastKnown, note.Perf = nil, false, state
		if err := s.Save(dbDir(mount)); err != nil {
			t.Fatal(err)
		}
		for i := range 3 {
			if i > 0 {
				rules8Edit(t, mount, tracks[0].id, i, 1000+300*float64(i), 1700001000+int64(i))
			}
			if passNow(t, mount); !extHasPad(t, mount, 1, 1) {
				t.Fatalf("state %v: rekordbox's hot cue A is gone after pass %d", state, i+1)
			}
		}
	}
}

// deletePad empties a pad as Engine does.
func deletePad(t *testing.T, mount string, id int64, slot int) {
	t.Helper()
	raw, err := enginedb.QUncompress(readPerfRow(t, mount, id).cues, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	off := 8
	for range slot {
		off += 1 + int(raw[off]) + 12
	}
	out := append(bytes.Clone(raw[:off]), 0)
	out = binary.BigEndian.AppendUint64(out, math.Float64bits(-1))
	out = append(append(out, 0, 0, 0, 0), raw[off+1+int(raw[off])+12:]...)
	blob, err := enginedb.QCompress(out)
	if err != nil {
		t.Fatal(err)
	}
	db := openStickDB(t, mount)
	defer db.Close()
	if _, err = db.Exec("UPDATE PerformanceData SET quickCues=? WHERE trackId=?", blob, id); err == nil {
		_, err = db.Exec("UPDATE Track SET lastEditTime=1700001000 WHERE id=?", id)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// What the deck had and the DJ deleted goes from rekordbox's files, the track's only cue too.
func TestDeletedCueGoesFromRekordboxsFiles(t *testing.T) {
	d := rules8A
	d.HotCue, d.TimeMS, d.Name = 4, 900, "OrigD"
	for _, cues := range [][]rekordbox.Cue{{rules8A}, {rules8A, d}} {
		tracks := []rules8Track{{file: rules8File{"lame", 2257, 2257}}}
		mount := rules8Stick(t, tracks, cues, true)
		deletePad(t, mount, tracks[0].id, 0)
		if passNow(t, mount); extHasPad(t, mount, 1, 1) || extHasPad(t, mount, 1, 4) != (len(cues) == 2) {
			t.Fatalf("%d cues: A still there %v, D there %v", len(cues), extHasPad(t, mount, 1, 1), extHasPad(t, mount, 1, 4))
		}
	}
}

// Only the cues and the grid wait: a comment the DJ writes on such a track reaches rekordbox's library at once, and again.
func TestTagsOfARowWhoseCuesAreOwed(t *testing.T) {
	t.Setenv(rbstate.StageEnv, t.TempDir())
	mount := t.TempDir()
	testfixture.Export(t, mount)
	mountNow(t, mount, MountOptions{OnDemand: true})
	s := snapshot(t, mount)
	var note *rbstate.Track
	for _, tr := range s.Tracks {
		if tr.AnalysisPath != "" && (note == nil || tr.EngineID < note.EngineID) {
			note = tr
		}
	}
	perf := onDemandPerf(t, mount, s.LibraryUUID, note)
	if err := NoteCuesOwed(s.LibraryUUID, note.EngineID); err != nil {
		t.Fatal(err)
	}
	engineSaves(t, mount, note.EngineID, perf)
	cues := func() int {
		a, err := rekordbox.ReadAnalysis(filepath.Join(mount, "PIONEER/USBANLZ/P001/ANLZ0000.EXT"))
		if err != nil {
			t.Fatal(err)
		}
		return len(a.Cues)
	}
	before := cues()
	for i, comment := range []string{"first", "second"} {
		db := openStickDB(t, mount)
		if _, err := db.Exec("UPDATE Track SET comment=? WHERE id=?", comment, note.EngineID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE Track SET lastEditTime=? WHERE id=?", 1700001000+i, note.EngineID); err != nil {
			t.Fatal(err)
		}
		db.Close()
		if wb := passNow(t, mount); wb.TracksChanged != 1 || cues() != before || before == 0 {
			t.Fatalf("%s: %+v, %d of %d cues", comment, wb, cues(), before)
		}
		if !trackOf(t, snapshot(t, mount), note.Rel).CuesOwed {
			t.Fatal("the row is no longer noted")
		}
		if wb := passNow(t, mount); wb.TracksChanged != 0 {
			t.Fatalf("%s: written twice: %+v", comment, wb)
		}
	}
}

// Hot cue pads above H, entries of another type and bytes behind the last entry are nothing the deck can show. The DJ sets a
// cue on the deck: they are still in the .DAT and .EXT, byte for byte.
func TestDeckEditKeepsEntriesNobodyUnderstands(t *testing.T) {
	tracks := []rules8Track{{file: rules8File{"lame", 2257, 2257}}}
	mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
	be := binary.BigEndian
	kept := map[string][]byte{}
	for ext, list := range map[string]struct {
		tag           string
		head, countAt int
	}{"DAT": {"PCOB", 24, 18}, "EXT": {"PCO2", 20, 16}} {
		file := filepath.Join(mount, filepath.FromSlash(issue381ANLZRel(1, ext)))
		raw := mustReadFile(t, file)
		at := bytes.Index(raw, append([]byte(list.tag), 0, 0, 0, byte(list.head)))
		size := int(be.Uint32(raw[at+8:]))
		entry := bytes.Clone(raw[at+list.head : at+size]) // cue A
		for number, cueType := range map[uint32]byte{9: 1, 3: 7} {
			e := bytes.Clone(entry)
			be.PutUint32(e[12:], number)
			e[map[string]int{"PCOB": 28, "PCO2": 16}[list.tag]] = cueType
			e[len(e)-1] = 0x5a
			kept[ext] = append(kept[ext], e...)
		}
		kept[ext] = append(kept[ext], "tail"...)
		out := append(bytes.Clone(raw[:at+size]), kept[ext]...)
		out = append(out, raw[at+size:]...)
		be.PutUint32(out[at+8:], uint32(size+len(kept[ext])))
		be.PutUint16(out[at+list.countAt:], be.Uint16(raw[at+list.countAt:])+2)
		be.PutUint32(out[8:], uint32(len(out)))
		if err := os.WriteFile(file, out, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	passNow(t, mount)
	rules8Edit(t, mount, tracks[0].id, 1, 1000, 1700001000)
	if wb := passNow(t, mount); wb.FilesUpdated != 2 {
		t.Fatalf("%d files written, want the .DAT and the .EXT (%s)", wb.FilesUpdated, wb.SkippedReason)
	}
	for ext, want := range kept {
		raw := mustReadFile(t, filepath.Join(mount, filepath.FromSlash(issue381ANLZRel(1, ext))))
		if !bytes.Contains(raw, want) {
			t.Errorf(".%s: the entries are gone or changed", ext)
		}
		if cues := readSingleANLZCues(t, mount, issue381ANLZRel(1, ext)); len(cues) != 2 {
			t.Errorf(".%s: cues %+v, want A and the DJ's B", ext, cues)
		}
	}
}

// What the DJ sets on a track that lacks rekordbox's cues reaches rekordbox's files beside them: a hot cue on a free pad.
// Nothing of rekordbox's is replaced or taken away, at once and after the next insert, which leaves the row to the DJ.
func TestDJsCuesAreAddedToRekordboxsWhenTheRowLacksThem(t *testing.T) {
	mount, tracks := storedWithoutCues(t, 1, true, true)
	at := func(pad uint32) (ms uint32) {
		for _, c := range readSingleANLZCues(t, mount, issue381ANLZRel(1, "EXT")) {
			if c.HotCue == pad {
				ms = c.TimeMS
			}
		}
		return ms
	}
	a := at(1)
	passNow(t, mount)
	rules8Edit(t, mount, tracks[0].id, 1, 1000, 1700001000) // B
	rules8Edit(t, mount, tracks[0].id, 0, 3000, 1700001001) // a cue of the DJ's own on A
	if passNow(t, mount); at(2) == 0 || at(1) != a {
		t.Fatalf("B at %d ms, A at %d ms: want B written and A still at %d", at(2), at(1), a)
	}
	if wb := passNow(t, mount); wb.FilesUpdated != 0 {
		t.Fatalf("%d files written again without an edit", wb.FilesUpdated)
	}
	mountNow(t, mount, MountOptions{OnDemand: true})
	if s := snapshot(t, mount); !trackOf(t, s, tracks[0].rel).CuesKept {
		t.Fatal("the next insert did not leave the row to the DJ")
	}
	rules8Edit(t, mount, tracks[0].id, 2, 2000, 1700001002) // C
	if passNow(t, mount); at(3) == 0 || at(2) == 0 || at(1) != a {
		t.Fatalf("A %d, B %d, C %d ms: want A at %d and both of the DJ's", at(1), at(2), at(3), a)
	}
	// Taking one away again on the deck takes nothing out of rekordbox's files: this row's gaps say nothing.
	db := openStickDB(t, mount)
	if err := enginedb.SetQuickCue(t.Context(), db, tracks[0].id, 2, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE Track SET lastEditTime=1700001003"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if passNow(t, mount); at(3) == 0 || at(1) != a {
		t.Fatalf("A %d, C %d ms after the deck lost C", at(1), at(3))
	}
}
