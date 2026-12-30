package bridge

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// The insert takes Engine's main cue from rekordbox's first memory cue or loop, without the file's encoder delay. Engine
// moves the hot cues and loops of such a row by its own correction when it loads it and leaves the main cue where it is.
// Write-back read that as a main cue the DJ had set and added a second memory cue to rekordbox's files, 25 ms behind the first
// on a LAME MP3, although the DJ had changed nothing.

const (
	insertCueSong = "Contents/Track01.mp3" // no beat grid: Engine analyses it at its first load
	insertCueGrid = "Contents/Track02.mp3" // with a grid
)

var (
	insertCuePad    = rekordbox.Cue{HotCue: 1, TimeMS: 1000, Name: "A", Color: [4]byte{255, 0x30, 0x5a, 0xff}}
	insertCueMemory = rekordbox.Cue{TimeMS: 4000}
	insertCueLoop   = rekordbox.Cue{Loop: true, TimeMS: 6000, EndMS: 8000, Name: "Break"}
)

func insertCueANLZ(i int, ext string) string {
	return fmt.Sprintf("PIONEER/USBANLZ/P%03d/ANLZ0000.%s", i, ext)
}

// noBeatGrid is an analysis file as rekordbox leaves it for a track it has no beat grid for.
func noBeatGrid(raw []byte) []byte {
	head := int(binary.BigEndian.Uint32(raw[4:]))
	out := bytes.Clone(raw[:head])
	for off := head; off < len(raw); {
		n := int(binary.BigEndian.Uint32(raw[off+8:]))
		if tag := string(raw[off : off+4]); tag != "PQTZ" && tag != "PQT2" {
			out = append(out, raw[off:off+n]...)
		}
		off += n
	}
	binary.BigEndian.PutUint32(out[8:], uint32(len(out)))
	return out
}

// insertCueStick is a stick with only exportLibrary.db (rekordbox 7): two LAME MP3s with the same cues, the first without a grid.
func insertCueStick(t *testing.T, cues []rekordbox.Cue) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv(rbstate.StageEnv, filepath.Join(base, "stage"))
	mount := filepath.Join(base, "stick")
	onePath := filepath.Join(mount, "PIONEER", "rekordbox", "exportLibrary.db")
	if err := os.MkdirAll(filepath.Dir(onePath), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", onePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`PRAGMA journal_mode=DELETE`)
	exec(`CREATE TABLE content(content_id integer primary key, title varchar, bpmx100 integer, length integer, path varchar,
		samplingRate integer, djComment varchar, analysisDataFilePath varchar, hasModified integer, cueUpdateCount integer, analysisDataUpdateCount integer)`)
	exec(`CREATE TABLE cue(cue_id integer primary key, content_id integer, kind integer, colorTableIndex integer, cueComment varchar,
		isActiveLoop integer, beatLoopNumerator integer, beatLoopDenominator integer, inUsec integer, outUsec integer,
		in150FramePerSec integer, out150FramePerSec integer)`)
	for i, rel := range []string{insertCueSong, insertCueGrid} {
		id := i + 1
		testfixture.Write(t, mount, rel, makeLAMEFixtureMP3(25000))
		for ext, raw := range map[string][]byte{"DAT": testfixture.DAT(), "EXT": testfixture.EXT()} {
			out, _, err := rekordbox.RewriteANLZCues(raw, cues, ext == "EXT", false)
			if err != nil {
				t.Fatal(err)
			}
			if rel == insertCueSong {
				out = noBeatGrid(out)
			}
			testfixture.Write(t, mount, insertCueANLZ(id, ext), out)
		}
		tempo := 0
		if rel == insertCueGrid {
			tempo = 12000
		}
		exec(`INSERT INTO content(content_id,title,bpmx100,length,path,samplingRate,djComment,analysisDataFilePath) VALUES(?,?,?,?,?,?,?,?)`,
			id, fmt.Sprintf("Track %d", id), tempo, 650, "/"+rel, 44100, "", "/"+insertCueANLZ(id, "DAT"))
		for n, c := range cues {
			exec(`INSERT INTO cue(cue_id,content_id,kind,colorTableIndex,cueComment,isActiveLoop,beatLoopNumerator,beatLoopDenominator,inUsec,outUsec) VALUES(?,?,?,0,?,0,0,0,?,?)`,
				id*100+n, id, c.HotCue, c.Name, int64(c.TimeMS)*1000, int64(c.EndMS)*1000)
		}
	}
	return mount
}

// deckPositions rewrites a row's hot cues, loops and main cue: move is given each position that is set.
func deckPositions(t *testing.T, cues, loops []byte, move, moveMain func(float64) float64) ([]byte, []byte) {
	t.Helper()
	q, err := enginedb.QUncompress(cues, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	for i, at := 0, 8; i < 8; i++ {
		at += 1 + int(q[at])
		if v := math.Float64frombits(binary.BigEndian.Uint64(q[at:])); v >= 0 {
			binary.BigEndian.PutUint64(q[at:], math.Float64bits(move(v)))
		}
		at += 12
	}
	for _, at := range []int{len(q) - 17, len(q) - 8} {
		if v := math.Float64frombits(binary.BigEndian.Uint64(q[at:])); v >= 0 {
			binary.BigEndian.PutUint64(q[at:], math.Float64bits(moveMain(v)))
		}
	}
	if cues, err = enginedb.QCompress(q); err != nil {
		t.Fatal(err)
	}
	loops = bytes.Clone(loops)
	for i, at := 0, 8; i < 8; i++ {
		at += 1 + int(loops[at])
		for range 2 {
			if v := math.Float64frombits(binary.LittleEndian.Uint64(loops[at:])); v >= 0 {
				binary.LittleEndian.PutUint64(loops[at:], math.Float64bits(move(v)))
			}
			at += 8
		}
		at += 6
	}
	return cues, loops
}

// engineLoadsStub is what Engine does with a marked row it loads and analyses, as seen in the real Engine: its own correction
// moves the hot cues and loops, the main cue stays, the mark goes and its analysis is stored beside them.
func engineLoadsStub(t *testing.T, mount, rel string, shiftMain bool) int64 {
	t.Helper()
	s := snapshot(t, mount)
	tr := trackOf(t, s, rel)
	row := readPerfRow(t, mount, tr.EngineID)
	if row.mark.Int64 != 1 || row.beats != nil {
		t.Fatalf("%s: not the insert's stub: mark %v, %d bytes of grid", rel, row.mark, len(row.beats))
	}
	analysis := onDemandPerf(t, mount, s.LibraryUUID, trackOf(t, s, insertCueGrid))
	shift := func(v float64) float64 { return max(v-enginedb.EngineLoadShift, 0) }
	main := func(v float64) float64 { return v }
	if shiftMain {
		main = shift
	}
	cues, loops := deckPositions(t, row.cues, row.loops, shift, main)
	db := openStickDB(t, mount)
	defer db.Close()
	_, err := db.Exec(`UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?, quickCues=?, loops=?, thirdPartySourceId=NULL WHERE trackId=?`,
		analysis.TrackData, analysis.Overview, ownGrid(t, analysis.Beats), cues, loops, tr.EngineID)
	if err == nil {
		_, err = db.Exec(`UPDATE Track SET isAnalyzed=1, bpmAnalyzed=120, lastEditTime=1800000000 WHERE id=?`, tr.EngineID)
	}
	if err != nil {
		t.Fatal(err)
	}
	return tr.EngineID
}

// deckSets changes the row as Engine does for the DJ: a hot cue on pad (0 is A) or, with pad -1, the main cue, at ms of the file.
func deckSets(t *testing.T, mount, rel string, id int64, pad int, ms float64) {
	t.Helper()
	r, err := compat.NewResolver(mount)
	if err != nil {
		t.Fatal(err)
	}
	offset, ok := trackRekordboxOffset(r, rel)
	if !ok || offset == 0 {
		t.Fatalf("%s: no encoder delay to test with", rel)
	}
	row := readPerfRow(t, mount, id)
	q, err := enginedb.QUncompress(row.cues, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	at := math.Round(ms*44.1 - offset)
	if pad < 0 {
		binary.BigEndian.PutUint64(q[len(q)-17:], math.Float64bits(at))
		q[len(q)-9] = 1
		binary.BigEndian.PutUint64(q[len(q)-8:], math.Float64bits(at))
	} else {
		out, off := bytes.Clone(q[:8]), 8
		for i := range 8 {
			n := 1 + int(q[off]) + 12
			entry := q[off : off+n]
			if i == pad {
				entry = binary.BigEndian.AppendUint64([]byte{1, 'N'}, math.Float64bits(at))
				entry = append(entry, 255, 0, 255, 0)
			}
			out = append(out, entry...)
			off += n
		}
		q = append(out, q[off:]...)
	}
	cues, err := enginedb.QCompress(q)
	if err != nil {
		t.Fatal(err)
	}
	db := openStickDB(t, mount)
	defer db.Close()
	if _, err = db.Exec(`UPDATE PerformanceData SET quickCues=? WHERE trackId=?`, cues, id); err == nil {
		_, err = db.Exec(`UPDATE Track SET lastEditTime=lastEditTime+10 WHERE id=?`, id)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func pioneerFiles(t *testing.T, mount string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(filepath.Join(mount, "PIONEER"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out[p], err = os.ReadFile(p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func changedPioneerFiles(t *testing.T, mount string, before map[string][]byte) []string {
	t.Helper()
	after := pioneerFiles(t, mount)
	var out []string
	for p, b := range after {
		if !bytes.Equal(before[p], b) {
			rel, _ := filepath.Rel(mount, p)
			out = append(out, rel)
		}
	}
	for p := range before {
		if after[p] == nil {
			out = append(out, "gone "+p)
		}
	}
	slices.Sort(out)
	return out
}

// cuesInFile is a track's cue list in one of its analysis files, as "M4000 A1000 Mloop6000-8000".
func cuesInFile(t *testing.T, mount string, i int, ext string) string {
	t.Helper()
	var out []string
	for _, c := range readSingleANLZCues(t, mount, insertCueANLZ(i, ext)) {
		name := "M"
		if c.HotCue > 0 {
			name = string(rune('A' + c.HotCue - 1))
		}
		if c.Loop {
			out = append(out, fmt.Sprintf("%sloop%d-%d", name, c.TimeMS, c.EndMS))
		} else {
			out = append(out, fmt.Sprintf("%s%d", name, c.TimeMS))
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestWriteBackLeavesAnUntouchedMainCueOfTheInsertAlone(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cues      []rekordbox.Cue
		shiftMain bool
	}{
		{"a memory cue", []rekordbox.Cue{insertCuePad, insertCueMemory}, false},
		{"a loop's start as main cue", []rekordbox.Cue{insertCuePad, insertCueLoop}, false},
		{"a memory cue and a loop", []rekordbox.Cue{insertCuePad, insertCueMemory, insertCueLoop}, false},
		{"a main cue Engine moved with the rest", []rekordbox.Cue{insertCuePad, insertCueMemory}, true},
	} {
		for _, song := range []string{insertCueSong, insertCueGrid} { // a grid's row too, when the load could not fill it
			t.Run(tc.name+", "+filepath.Base(song), func(t *testing.T) {
				mount := insertCueStick(t, tc.cues)
				before := pioneerFiles(t, mount)
				mountNow(t, mount, MountOptions{OnDemand: true})
				engineLoadsStub(t, mount, song, tc.shiftMain)
				for range 2 {
					passNow(t, mount)
				}
				if changed := changedPioneerFiles(t, mount, before); len(changed) != 0 {
					t.Errorf("loaded and nothing touched, but changed: %v (.DAT now %s / %s)", changed, cuesInFile(t, mount, 1, "DAT"), cuesInFile(t, mount, 2, "DAT"))
				}
			})
		}
	}
}

// What the DJ does set still goes into rekordbox's files, and only that.
func TestWriteBackAfterAnInsertWritesWhatTheDJSet(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pad       int
		ms        float64
		dat, more string
	}{
		{"a hot cue on pad C", 2, 2000, "A1000 C2000 M4000", ""},
		{"the main cue moved", -1, 7000, "A1000 M4000 M7000", ""},
		{"the main cue moved to near the memory cue", -1, 4040, "A1000 M4000 M4040", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mount := insertCueStick(t, []rekordbox.Cue{insertCuePad, insertCueMemory})
			mountNow(t, mount, MountOptions{OnDemand: true})
			id := engineLoadsStub(t, mount, insertCueSong, false)
			passNow(t, mount)
			deckSets(t, mount, insertCueSong, id, tc.pad, tc.ms)
			passNow(t, mount)
			for _, ext := range []string{"DAT", "EXT"} {
				if got := cuesInFile(t, mount, 1, ext); got != tc.dat {
					t.Errorf(".%s holds %q, want %q", ext, got, tc.dat)
				}
			}
			if got := cuesInFile(t, mount, 2, "DAT"); got != "A1000 M4000" {
				t.Errorf("the other track's .DAT holds %q", got)
			}
		})
	}
}

// A row the load filled has its main cue where it belongs: an edit of a pad writes no second memory cue, before as now.
func TestWriteBackAfterAFillWritesNoMemoryCue(t *testing.T) {
	mount := insertCueStick(t, []rekordbox.Cue{insertCuePad, insertCueMemory})
	before := pioneerFiles(t, mount)
	mountNow(t, mount, MountOptions{OnDemand: true})
	s := snapshot(t, mount)
	tr := trackOf(t, s, insertCueGrid)
	if !hookFill(t, mount, s.LibraryUUID, tr, onDemandPerf(t, mount, s.LibraryUUID, tr), rbstate.Rules) {
		t.Fatal("not filled")
	}
	passNow(t, mount)
	if changed := changedPioneerFiles(t, mount, before); len(changed) != 0 {
		t.Fatalf("filled and nothing touched, but changed: %v", changed)
	}
	deckSets(t, mount, insertCueGrid, tr.EngineID, 2, 2000)
	passNow(t, mount)
	if got := cuesInFile(t, mount, 2, "DAT"); got != "A1000 C2000 M4000" {
		t.Errorf(".DAT holds %q", got)
	}
}

// A stick on which an earlier build has added the second memory cue already: it stays (nothing is taken out of rekordbox's
// files that the DJ did not delete), and no third one comes.
func TestWriteBackAddsNoFurtherMemoryCue(t *testing.T) {
	mount := insertCueStick(t, []rekordbox.Cue{insertCuePad, insertCueMemory, {TimeMS: 4025}})
	before := pioneerFiles(t, mount)
	mountNow(t, mount, MountOptions{OnDemand: true})
	engineLoadsStub(t, mount, insertCueSong, false)
	passNow(t, mount)
	if changed := changedPioneerFiles(t, mount, before); len(changed) != 0 {
		t.Errorf("changed: %v (.DAT now %s)", changed, cuesInFile(t, mount, 1, "DAT"))
	}
}

func insertCueLosslessStick(t *testing.T, cues []rekordbox.Cue) string {
	t.Helper()
	mount := insertCueStick(t, cues)
	old := filepath.Join(mount, insertCueSong)
	testfixture.Write(t, mount, "Contents/Track01.wav", testfixture.WAV(false))
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(mount, "PIONEER", "rekordbox", "exportLibrary.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE content SET path=? WHERE content_id=1`, "/Contents/Track01.wav"); err != nil {
		t.Fatal(err)
	}
	return mount
}

func deckSetsMainCueZero(t *testing.T, mount string, id int64) {
	t.Helper()
	row := readPerfRow(t, mount, id)
	q, err := enginedb.QUncompress(row.cues, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	binary.BigEndian.PutUint64(q[len(q)-17:], math.Float64bits(0))
	q[len(q)-9] = 1
	binary.BigEndian.PutUint64(q[len(q)-8:], math.Float64bits(0))
	cues, err := enginedb.QCompress(q)
	if err != nil {
		t.Fatal(err)
	}
	db := openStickDB(t, mount)
	defer db.Close()
	if _, err := db.Exec(`UPDATE PerformanceData SET quickCues=? WHERE trackId=?`, cues, id); err != nil {
		t.Fatal(err)
	}
}

func TestWriteBackPreservesZeroMainCueOnLosslessTrack(t *testing.T) {
	mount := insertCueLosslessStick(t, []rekordbox.Cue{insertCuePad, {TimeMS: 20}})
	mountNow(t, mount, MountOptions{OnDemand: true})
	id := engineLoadsStub(t, mount, "Contents/Track01.wav", false)
	deckSetsMainCueZero(t, mount, id)
	passNow(t, mount)
	for _, ext := range []string{"DAT", "EXT"} {
		got := cuesInFile(t, mount, 1, ext)
		if !strings.Contains(got, "M0") || !strings.Contains(got, "M20") {
			t.Fatalf(".%s holds %q, want both M0 and M20", ext, got)
		}
	}
}
