package bridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// A stick with only export.pdb and a track rekordbox has no beat grid for (#606 No. 23): its hot cues and loops never
// reached the pads. The load gives the row the cues and loops alone, and write-back moves or removes one of rekordbox's
// cues only where the files still have what that load gave.

var cueFillCues = []rekordbox.Cue{
	{HotCue: 1, TimeMS: 500, Name: "A", Color: [4]byte{255, 0x30, 0x5a, 0xff}},
	{HotCue: 4, TimeMS: 900, Name: "D", Color: [4]byte{255, 0x30, 0x5a, 0xff}},
	{Loop: true, TimeMS: 1500, EndMS: 1750, Name: "Break"},
}

const (
	cueFillBare = 1 // the track without a grid
	cueFillFull = 2 // one with a grid: what the tests take Engine's own analysis from
)

// cueFillExport is rekordbox's export of the bare track's cue lists.
func cueFillExport(t *testing.T, mount string, cues []rekordbox.Cue) {
	t.Helper()
	issue381WriteTrackANLZ(t, mount, cueFillBare, cues, time.Unix(1700000000, 0))
	for _, ext := range []string{"DAT", "EXT"} {
		file := filepath.Join(mount, issue381ANLZRel(cueFillBare, ext))
		if err := os.WriteFile(file, noBeatGrid(mustReadFile(t, file)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func cueFillStick(t *testing.T) (mount string, id int64) {
	t.Helper()
	base := t.TempDir()
	t.Setenv(rbstate.StageEnv, filepath.Join(base, "stage"))
	mount = filepath.Join(base, "stick")
	wav := testfixture.WAV(false)
	pdb := issue381BuildPDB(2, uint32(len(wav)))
	le := binary.LittleEndian
	for off := testfixture.PageSize; off+136 < len(pdb); off += 2 {
		if le.Uint32(pdb[off+72:]) == cueFillBare && le.Uint32(pdb[off+8:]) == 48000 && le.Uint32(pdb[off+56:]) == 12000 {
			le.PutUint32(pdb[off+56:], 0) // no tempo
		}
	}
	for i := 1; i <= 2; i++ {
		testfixture.Write(t, mount, issue381TrackRel(i), wav)
		issue381WriteTrackANLZ(t, mount, i, cueFillCues, time.Unix(1700000000, 0))
	}
	cueFillExport(t, mount, cueFillCues)
	testfixture.Write(t, mount, "PIONEER/rekordbox/export.pdb", pdb)
	mountNow(t, mount, MountOptions{OnDemand: true})
	return mount, trackOf(t, snapshot(t, mount), issue381TrackRel(cueFillBare)).EngineID
}

func cueFillAsk(t *testing.T, mount string) (*OnDemandResult, *CuesOnly, error) {
	t.Helper()
	s := snapshot(t, mount)
	tr := trackOf(t, s, issue381TrackRel(cueFillBare))
	res, err := NewOnDemandBuilder().Build(context.Background(), OnDemandRequest{Mount: mount, UUID: s.LibraryUUID, EnginePath: "../" + tr.Rel, EngineID: tr.EngineID, EngineKey: -1})
	var cues *CuesOnly
	errors.As(err, &cues)
	return res, cues, err
}

// cueFillLoad is the first load: the note, the row as the hook writes it, and Engine's own analysis beside the cues it read.
func cueFillLoad(t *testing.T, mount string, id int64) {
	t.Helper()
	_, cues, err := cueFillAsk(t, mount)
	if cues == nil {
		t.Fatalf("the load gets no cues for a track without a grid: %v", err)
	}
	if !errors.Is(err, ErrOnDemandDegraded) {
		t.Fatalf("to everyone else the track is one Engine has to analyse: %v", err)
	}
	s := snapshot(t, mount)
	if err = NoteCuesFilled(mount, s.LibraryUUID, cues); err != nil {
		t.Fatal(err)
	}
	p, err := rbstate.DecodePerf(cues.Result.RBXA1)
	if err != nil || len(p.Beats) != 0 || len(p.TrackData) != 0 || p.Complete {
		t.Fatalf("an answer with an analysis in it: %v", err)
	}
	cueFillEngine(t, mount, id, p.QuickCues, p.Loops)
}

// cueFillEngine stores the row as Engine does after it analysed the track itself: its own grid, and the cues it had read.
func cueFillEngine(t *testing.T, mount string, id int64, cues, loops []byte) {
	t.Helper()
	s := snapshot(t, mount)
	other := onDemandPerf(t, mount, s.LibraryUUID, trackOf(t, s, issue381TrackRel(cueFillFull)))
	if cues == nil { // no pad set, the CUE point not moved
		q := []byte{0, 0, 0, 0, 0, 0, 0, 8}
		for range 8 {
			q = append(binary.BigEndian.AppendUint64(append(q, 0), math.Float64bits(-1)), 0, 0, 0, 0)
		}
		var err error
		if cues, err = enginedb.QCompress(append(q, make([]byte, 17)...)); err != nil {
			t.Fatal(err)
		}
	}
	db := openStickDB(t, mount)
	defer db.Close()
	_, err := db.Exec(`UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?, quickCues=?, loops=? WHERE trackId=?`,
		other.TrackData, other.Overview, ownGrid(t, other.Beats), cues, loops, id)
	if err == nil {
		_, err = db.Exec(`UPDATE Track SET isAnalyzed=1, bpmAnalyzed=120, lastEditTime=1800000000 WHERE id=?`, id)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// cueFillEdits dates the deck's edits apart: write-back tells one from the last by Track.lastEditTime, in seconds.
var cueFillEdits int64 = 1800000000

// cueFillPad is the DJ on pad (0 is A): a hot cue at ms, or, with ms < 0, the pad cleared.
func cueFillPad(t *testing.T, mount string, id int64, pad int, ms float64) {
	t.Helper()
	q, err := enginedb.QUncompress(readPerfRow(t, mount, id).cues, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	out, off := bytes.Clone(q[:8]), 8
	for i := range 8 {
		n := 1 + int(q[off]) + 12
		entry := q[off : off+n]
		if i == pad && ms >= 0 {
			entry = append(binary.BigEndian.AppendUint64([]byte{1, 'N'}, math.Float64bits(ms*48)), 255, 0, 255, 0)
		} else if i == pad {
			entry = append(binary.BigEndian.AppendUint64([]byte{0}, math.Float64bits(-1)), 0, 0, 0, 0)
		}
		out = append(out, entry...)
		off += n
	}
	cues, err := enginedb.QCompress(append(out, q[off:]...))
	if err != nil {
		t.Fatal(err)
	}
	db := openStickDB(t, mount)
	defer db.Close()
	if _, err = db.Exec(`UPDATE PerformanceData SET quickCues=? WHERE trackId=?`, cues, id); err == nil {
		cueFillEdits += 10
		_, err = db.Exec(`UPDATE Track SET lastEditTime=? WHERE id=?`, cueFillEdits, id)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// cueText is one cue of a file as "A500;" or "loop1500-1750;".
func cueText(c rekordbox.Cue) string {
	name := ""
	if c.HotCue > 0 {
		name = string(rune('A' + c.HotCue - 1))
	}
	if c.Loop {
		return fmt.Sprintf("%sloop%d-%d;", name, c.TimeMS, c.EndMS)
	}
	return fmt.Sprintf("%s%d;", name, c.TimeMS)
}

// cueFillFiles checks both cue files of the bare track, which never get a grid. want is the .EXT; the .DAT has
// pads A to C alone.
func cueFillFiles(t *testing.T, mount, when, want string) {
	t.Helper()
	for _, ext := range []string{"DAT", "EXT"} {
		var list []string
		for _, c := range readSingleANLZCues(t, mount, issue381ANLZRel(cueFillBare, ext)) {
			list = append(list, cueText(c))
		}
		slices.Sort(list)
		got, want := strings.Join(list, ""), want
		if ext == "DAT" {
			want = strings.ReplaceAll(want, "D900;", "")
		}
		if got != want {
			t.Errorf("%s: .%s has %q, want %q", when, ext, got, want)
		}
		raw := mustReadFile(t, filepath.Join(mount, issue381ANLZRel(cueFillBare, ext)))
		if bytes.Contains(raw, []byte("PQTZ")) || bytes.Contains(raw, []byte("PQT2")) {
			t.Errorf("%s: .%s got a beat grid", when, ext)
		}
	}
}

func cueFillPasses(t *testing.T, mount string) {
	t.Helper()
	for range 2 {
		passNow(t, mount)
	}
}

const cueFillAsExported = "A500;D900;loop1500-1750;"

func TestCuesOfATrackWithoutAGridReachItsRowAndComeBackAsSet(t *testing.T) {
	mount, id := cueFillStick(t)
	files := pioneerFiles(t, mount)
	if row := readPerfRow(t, mount, id); row.cues != nil || row.loops != nil {
		t.Fatal("the insert already gave the row cues")
	}
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	mountNow(t, mount, MountOptions{OnDemand: true}) // out and in again
	cueFillPasses(t, mount)
	if changed := changedPioneerFiles(t, mount, files); len(changed) != 0 {
		t.Fatalf("loaded and nothing touched, but changed: %v", changed)
	}

	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "a new pad C", "A500;C2000;D900;loop1500-1750;")
	cueFillPad(t, mount, id, 2, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "C cleared again", cueFillAsExported)
	cueFillPad(t, mount, id, 3, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "rekordbox's D cleared", "A500;loop1500-1750;")
	cueFillPad(t, mount, id, 0, 700)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "A moved", "A700;loop1500-1750;")
}

// Engine can store a row it read before the cues were in it. Its empty pads are no deletions.
func TestARowEngineStoredWithoutTheCuesDeletesNoneOfThem(t *testing.T) {
	mount, id := cueFillStick(t)
	_, cues, err := cueFillAsk(t, mount)
	if cues == nil {
		t.Fatal(err)
	}
	if err = NoteCuesFilled(mount, snapshot(t, mount).LibraryUUID, cues); err != nil {
		t.Fatal(err)
	}
	cueFillEngine(t, mount, id, nil, nil)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "stored without cues", cueFillAsExported)
	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "then a pad C", "A500;C2000;D900;loop1500-1750;")
	cueFillPad(t, mount, id, 0, 3000) // the pad rekordbox has its A on: the deck never saw it, rekordbox's stays
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "then a pad A", "A500;C2000;D900;loop1500-1750;")
}

// rekordbox changed the cues after the load gave them: two readings, so none of rekordbox's is moved or brought back.
func TestANewExportsCuesStandBesideARowFilledFromTheOldOne(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	moved := []rekordbox.Cue{{HotCue: 1, TimeMS: 700, Name: "A"}, {Loop: true, TimeMS: 1500, EndMS: 1750, Name: "Break"}} // A moved, D deleted
	cueFillExport(t, mount, moved)
	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "a pad C after a new export", "A700;C2000;loop1500-1750;")
}

// A power cut can leave a note half written; the next one must still be read.
func TestAHalfWrittenNoteOfCuesDoesNotTakeTheNextWithIt(t *testing.T) {
	mount, id := cueFillStick(t)
	note := filepath.Join(dbDir(mount), cuesFilledName)
	if err := os.WriteFile(note, []byte("\n{\"u\":\"cut"), 0o644); err != nil {
		t.Fatal(err)
	}
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	cueFillPad(t, mount, id, 3, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "D cleared", "A500;loop1500-1750;")
}

// A track whose files cannot all be read stays as it is, and so does a track that has no cues.
func TestNoCuesAreGivenFromFilesThatCannotBeRead(t *testing.T) {
	mount, id := cueFillStick(t)
	ext := filepath.Join(mount, issue381ANLZRel(cueFillBare, "EXT"))
	good := mustReadFile(t, ext)
	if err := os.WriteFile(ext, []byte("PMAI damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, cues, err := cueFillAsk(t, mount); res != nil || cues != nil || err == nil {
		t.Fatalf("cues from half the files: %v", err)
	}
	if err := os.WriteFile(ext, good, 0o600); err != nil {
		t.Fatal(err)
	}
	cueFillExport(t, mount, nil)
	if _, cues, err := cueFillAsk(t, mount); cues != nil {
		t.Fatalf("an answer with no cues in it: %v", err)
	}
	if row := readPerfRow(t, mount, id); row.cues != nil {
		t.Fatal("the row changed")
	}
}

// The same through the next insert: nothing of the old cues goes into the new export's files.
func TestTheInsertOfANewExportWritesNoneOfTheOldCuesBack(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	cueFillExport(t, mount, []rekordbox.Cue{{HotCue: 1, TimeMS: 700, Name: "A"}})
	later := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(filepath.Join(mount, "PIONEER/rekordbox/export.pdb"), later, later); err != nil {
		t.Fatal(err)
	}
	files := pioneerFiles(t, mount)
	mountNow(t, mount, MountOptions{OnDemand: true})
	cueFillPasses(t, mount)
	if changed := changedPioneerFiles(t, mount, files); len(changed) != 0 {
		t.Fatalf("a new export inserted and nothing touched, but changed: %v", changed)
	}
	// The row is its stub again (the insert found it as the last load left it), and the next load gives the new cues.
	if row := readPerfRow(t, mount, id); row.cues != nil || row.loops != nil || row.beats != nil {
		t.Fatalf("the row after the insert of the new export: %d bytes of cues, %d of grid", len(row.cues), len(row.beats))
	}
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "a pad C after loading the new export", "A700;C2000;")
}

// cueFillLibrary is every row of every table of the stick's library, to compare row by row.
func cueFillLibrary(t *testing.T, mount string) map[string]bool {
	t.Helper()
	db := openStickDB(t, mount)
	defer db.Close()
	out := map[string]bool{}
	for _, table := range query(t, mount, `SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`) {
		rows, err := db.Query(`SELECT * FROM "` + table[0] + `"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(cols))
			for i := range values {
				values[i] = new(any)
			}
			if err = rows.Scan(values...); err != nil {
				t.Fatal(err)
			}
			line := table[0]
			for i, v := range values {
				line += fmt.Sprintf(" %s=%x", cols[i], fmt.Sprint(*v.(*any)))
			}
			out[line] = true
		}
		if err = errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// Write-back writes rekordbox's files and the bridge's notes, never a row of the library.
func TestWriteBackOfARowWithCuesAloneLeavesEveryRowOfTheLibrary(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPad(t, mount, id, 2, 2000)
	before := cueFillLibrary(t, mount)
	cueFillPasses(t, mount)
	mountNow(t, mount, MountOptions{OnDemand: true})
	cueFillFiles(t, mount, "a pad C", "A500;C2000;D900;loop1500-1750;")
	after := cueFillLibrary(t, mount)
	for line := range before {
		if !after[line] {
			t.Errorf("a row is not as it was: %.200s", line)
		}
	}
	if len(before) != len(after) || len(before) < 6 {
		t.Errorf("%d rows, had %d", len(after), len(before))
	}
}

func TestDryRunDoesNotWriteCuesFilledNote(t *testing.T) {
	unsettled := errors.New("the library changed during the read")
	for _, tc := range []struct {
		name string
		dry  bool
	}{{"preview", true}, {"unsettled", false}} {
		t.Run(tc.name, func(t *testing.T) {
			mount, id := cueFillStick(t)
			cueFillLoad(t, mount, id)
			cueFillPad(t, mount, id, 2, 2000)
			path := filepath.Join(dbDir(mount), cuesFilledName)
			before := mustReadFile(t, path)
			files := pioneerFiles(t, mount)
			opts := WriteBackOptions{DryRun: tc.dry, SkipPreparingCheck: true}
			if !tc.dry {
				opts.Settled = func() error { return unsettled }
			}
			r, err := WriteBackCues(context.Background(), mount, opts)
			if tc.dry && (err != nil || r.TracksChanged != 1) || !tc.dry && !errors.Is(err, unsettled) {
				t.Fatalf("pass: %+v, %v", r, err)
			}
			after := mustReadFile(t, path)
			t.Logf("note bytes before=%d after=%d; reported bytes written=%d", len(before), len(after), r.BytesWritten)
			if !bytes.Equal(before, after) || r.BytesWritten != 0 || r.FilesUpdated != 0 {
				t.Error("the pass wrote a note or files")
			}
			if got := changedPioneerFiles(t, mount, files); len(got) != 0 {
				t.Errorf("export changed: %v", got)
			}
			cueFillPasses(t, mount)
			cueFillFiles(t, mount, "actual write after the skipped pass", "A500;C2000;D900;loop1500-1750;")
			if bytes.Equal(before, mustReadFile(t, path)) {
				t.Error("the actual write did not record its cue state")
			}
		})
	}
}

// A cue restored in the computer export is not ours to delete when a later deck edit adds another cue.
func TestRestoredComputerCueSurvivesLaterDeckEdit(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	cueFillPad(t, mount, id, 3, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "D cleared", "A500;loop1500-1750;")
	cueFillExport(t, mount, cueFillCues)
	cueFillFiles(t, mount, "computer restored D", cueFillAsExported)
	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "adding C keeps computer-restored D", "A500;C2000;D900;loop1500-1750;")
}

func TestCuesFilledNoteStaysBoundedAndCompact(t *testing.T) {
	t.Run("3000_songs", func(t *testing.T) {
		mount, id := cueFillStick(t)
		dir, uuid := dbDir(mount), snapshot(t, mount).LibraryUUID
		var b bytes.Buffer
		for i := int64(100); i < 3100; i++ {
			line, err := json.Marshal(cueState{UUID: uuid, ID: i, Cues: []byte("named cue state with a little payload"), Loops: []byte("loop")})
			if err != nil {
				t.Fatal(err)
			}
			b.WriteByte('\n')
			b.Write(line)
			b.WriteByte('\n')
		}
		note := filepath.Join(dir, cuesFilledName)
		if err := os.WriteFile(note, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		before := int64(len(b.Bytes()))
		cueFillLoad(t, mount, id)
		st, err := os.Stat(note)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size()-before > 2048 {
			t.Fatalf("load rewrote too much: before=%d after=%d", before, st.Size())
		}
		if len(cueStatesOn(dir, uuid)) != 3001 {
			t.Fatalf("states=%d", len(cueStatesOn(dir, uuid)))
		}
		cueFillPad(t, mount, id, 2, 2000)
		cueFillPasses(t, mount)
		cueFillFiles(t, mount, "write-back with 3000 songs", "A500;C2000;D900;loop1500-1750;")
	})
	t.Run("2000_edits", func(t *testing.T) {
		mount, id := cueFillStick(t)
		cueFillLoad(t, mount, id)
		dir := dbDir(mount)
		uuid := snapshot(t, mount).LibraryUUID
		for i := 0; i < 2000; i++ {
			s := cueState{UUID: uuid, ID: id, Cues: []byte(fmt.Sprintf("cue-%d", i))}
			if err := noteCueState(dir, s); err != nil {
				t.Fatal(err)
			}
			if err := commitCueState(dir, s); err != nil {
				t.Fatal(err)
			}
			st, err := os.Stat(filepath.Join(dir, cuesFilledName))
			if err != nil {
				t.Fatal(err)
			}
			if st.Size() > cuesFilledCompactMin+2048 {
				t.Fatalf("receipt grew to %d", st.Size())
			}
		}
		if len(cueStatesOn(dir, uuid)[id]) != 1 {
			t.Fatal("more than one current state")
		}
	})
	t.Run("leftover_new", func(t *testing.T) {
		mount, id := cueFillStick(t)
		dir := dbDir(mount)
		uuid := snapshot(t, mount).LibraryUUID
		line, _ := json.Marshal(cueState{UUID: uuid, ID: id})
		if err := os.WriteFile(filepath.Join(dir, cuesFilledTempName), line, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := cueStatesOn(dir, uuid); got != nil {
			t.Fatal("read fixed temp note")
		}
	})
	t.Run("17mib_self_heal", func(t *testing.T) {
		mount, id := cueFillStick(t)
		note := filepath.Join(dbDir(mount), cuesFilledName)
		if err := os.WriteFile(note, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(note, 17<<20); err != nil {
			t.Fatal(err)
		}
		cueFillLoad(t, mount, id)
		cueFillPad(t, mount, id, 3, -1)
		cueFillPasses(t, mount)
		cueFillPad(t, mount, id, 2, 2000)
		cueFillPasses(t, mount)
		cueFillFiles(t, mount, "oversized note costs no cue", "A500;C2000;D900;loop1500-1750;")
		st, err := os.Stat(note)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() >= cuesFilledCompactMin {
			t.Fatalf("note not healed: %d", st.Size())
		}
	})
}

func TestGridlessWriteBackPreservesConflictingDATCue(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	dat := issue381ANLZRel(cueFillBare, "DAT")
	ext := issue381ANLZRel(cueFillBare, "EXT")
	rewriteSingleANLZVariantCues(t, mount, dat, []rekordbox.Cue{
		{HotCue: 1, TimeMS: 750, Name: "A"},
		{Loop: true, TimeMS: 1500, EndMS: 1750, Name: "Break"},
	}, false)
	cueTextList := func(rel string) string {
		var list []string
		for _, c := range readSingleANLZCues(t, mount, rel) {
			list = append(list, cueText(c))
		}
		slices.Sort(list)
		return strings.Join(list, "")
	}
	if got := cueTextList(dat); got != "A750;loop1500-1750;" {
		t.Fatalf(".DAT before deck edit: %q", got)
	}
	if got := cueTextList(ext); got != "A500;D900;loop1500-1750;" {
		t.Fatalf(".EXT before deck edit: %q", got)
	}
	cueFillPad(t, mount, id, 0, -1)
	cueFillPasses(t, mount)
	if got := cueTextList(dat); got != "A750;loop1500-1750;" {
		t.Fatalf("clearing A deleted the conflicting .DAT cue: %q", got)
	}
	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	if got := cueTextList(dat); got != "A750;C2000;loop1500-1750;" {
		t.Fatalf("adding C lost the conflicting .DAT cue: %q", got)
	}
}

// A file that cannot be read at write-back says nothing about its cues: the row waits, nothing is taken away, and the
// edit goes out once the file reads again.
func TestAFileThatCannotBeReadAtWriteBackDeletesNoCue(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	ext := filepath.Join(mount, issue381ANLZRel(cueFillBare, "EXT"))
	good := mustReadFile(t, ext)
	if err := os.WriteFile(ext, []byte("PMAI damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := pioneerFiles(t, mount)
	cueFillPad(t, mount, id, 0, -1) // A cleared
	cueFillPasses(t, mount)
	if changed := changedPioneerFiles(t, mount, files); len(changed) != 0 {
		t.Fatalf("written beside a file that cannot be read: %v", changed)
	}
	if err := os.WriteFile(ext, good, 0o600); err != nil {
		t.Fatal(err)
	}
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "the file reads again", "D900;loop1500-1750;")
}

// Power cuts in a write-back: after the note and before the files, and after the files and before the snapshot.
func TestAPowerCutInTheWriteBackOfARowWithCuesAlone(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	cueFillPad(t, mount, id, 2, 2000)
	row := readPerfRow(t, mount, id)
	uuid := snapshot(t, mount).LibraryUUID
	if err := noteCueState(dbDir(mount), cueState{UUID: uuid, ID: id, Cues: row.cues, Loops: row.loops, Active: row.active.Int64}); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(dbDir(mount), rbstate.SnapshotName)
	old := mustReadFile(t, snap)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "noted, then cut: the next pass", "A500;C2000;D900;loop1500-1750;")
	if err := os.WriteFile(snap, old, 0o600); err != nil {
		t.Fatal(err)
	}
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "cut before the snapshot: the next pass", "A500;C2000;D900;loop1500-1750;")
	cueFillPad(t, mount, id, 2, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "C cleared after both", cueFillAsExported)
}

// A new export, and a file that cannot be read at the load after it: the row stays without cues, rekordbox's files keep
// them, and nothing is written for a pad the DJ then sets but that pad.
func TestANewExportWhoseFilesCannotBeReadAtTheLoadLosesNoCue(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	later := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(filepath.Join(mount, "PIONEER/rekordbox/export.pdb"), later, later); err != nil {
		t.Fatal(err)
	}
	mountNow(t, mount, MountOptions{OnDemand: true})
	ext := filepath.Join(mount, issue381ANLZRel(cueFillBare, "EXT"))
	good := mustReadFile(t, ext)
	if err := os.WriteFile(ext, []byte("PMAI damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, cues, _ := cueFillAsk(t, mount); res != nil || cues != nil {
		t.Fatal("cues from half the files")
	}
	if err := os.WriteFile(ext, good, 0o600); err != nil {
		t.Fatal(err)
	}
	cueFillEngine(t, mount, id, nil, nil) // Engine analysed the stub meanwhile
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "stored without cues after the new export", cueFillAsExported)
	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "then a pad C", "A500;C2000;D900;loop1500-1750;")
}

// An older version does not know the note: the cue the DJ set there is in the files and in the row, and not noted. It is
// no reason to keep what the DJ then clears or moves here.
func TestACueAnOlderVersionWroteLeavesTheOthersTheDJs(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	cueFillPad(t, mount, id, 2, 2000)
	cueFillExport(t, mount, append([]rekordbox.Cue{{HotCue: 3, TimeMS: 2000, Name: "N"}}, cueFillCues...)) // as it wrote them
	cueFillPasses(t, mount)
	cueFillPad(t, mount, id, 3, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "rekordbox's D cleared", "A500;C2000;loop1500-1750;")
	cueFillPad(t, mount, id, 2, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "then the older version's C cleared", "A500;loop1500-1750;")
}
