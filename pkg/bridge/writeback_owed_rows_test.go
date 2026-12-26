package bridge

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Rows whose cues are owed on a rekordbox 7 stick: the row has the OneLibrary's cues from the insert, where the insert puts
// them (without the file's encoder delay) or where Engine's own correction moves them.

// owedOneStick is a stick with a OneLibrary and one analysed track of the given kind, imported on demand.
func owedOneStick(t *testing.T, kind string, cues []rekordbox.Cue) (mount, onePath string, note *rbstate.Track) {
	t.Helper()
	t.Setenv(rbstate.StageEnv, t.TempDir())
	mount = t.TempDir()
	rel := "Contents/A/Track.mp3"
	file := rules8File{kind, 0, 0}
	rate := "44100"
	if kind == "aac" || kind == "aac48" {
		rel = "Contents/A/Track.m4a"
	}
	if kind == "aac48" { // 48 kHz, and the library does not say so: the insert counts with 44.1
		testfixture.Write(t, mount, rel, m4aWithEdits(48000, [2]int64{48000 * 60, 1024}))
		rate = "NULL"
	} else {
		file.write(t, mount, rel, false)
	}
	issue381WriteTrackANLZ(t, mount, 1, cues, time.Unix(1700000000, 0))
	onePath = filepath.Join(mount, "PIONEER", "rekordbox", "exportLibrary.db")
	if err := os.MkdirAll(filepath.Dir(onePath), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", onePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`PRAGMA journal_mode=DELETE;
		CREATE TABLE content(content_id integer primary key, title varchar, bpmx100 integer, length integer, path varchar, samplingRate integer,
			djComment varchar, analysisDataFilePath varchar, hasModified integer, cueUpdateCount integer, analysisDataUpdateCount integer);
		CREATE TABLE cue(cue_id integer primary key, content_id integer, kind integer, colorTableIndex integer, cueComment varchar, isActiveLoop integer,
			beatLoopNumerator integer, beatLoopDenominator integer, inUsec integer, outUsec integer, in150FramePerSec integer, out150FramePerSec integer);
		INSERT INTO content VALUES (1, 'Track', 12000, 60, '/` + rel + `', ` + rate + `, '', '/` + issue381ANLZRel(1, "DAT") + `', 0, NULL, NULL)`); err == nil {
		err = db.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	insertOneLibCues(t, onePath, 1, 0, sql.NullInt64{}, sql.NullInt64{}, cues)
	mountNow(t, mount, MountOptions{OnDemand: true})
	s := snapshot(t, mount)
	return mount, onePath, trackOf(t, s, rel)
}

// movedStub is the cues and loops of the insert as Engine stores them after its load: moved by its own correction.
func movedStub(t *testing.T, note *rbstate.Track, shift float64) (cues, loops []byte) {
	t.Helper()
	raw, err := enginedb.QUncompress(note.FastCues, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	off := 8
	for range 8 {
		off += 1 + int(raw[off])
		if at := math.Float64frombits(binary.BigEndian.Uint64(raw[off:])); at >= 0 {
			binary.BigEndian.PutUint64(raw[off:], math.Float64bits(at-shift))
		}
		off += 12
	}
	if raw[off+8] != 0 { // the main cue, when the export set it
		binary.BigEndian.PutUint64(raw[off:], math.Float64bits(math.Float64frombits(binary.BigEndian.Uint64(raw[off:]))-shift))
	}
	if cues, err = enginedb.QCompress(raw); err != nil {
		t.Fatal(err)
	}
	loops = bytes.Clone(note.FastLoops)
	for off = 8; off < len(loops); off += 22 {
		off += 1 + int(loops[off])
		if loops[off+16] == 1 {
			for _, p := range []int{off, off + 8} {
				binary.LittleEndian.PutUint64(loops[p:], math.Float64bits(math.Float64frombits(binary.LittleEndian.Uint64(loops[p:]))-shift))
			}
		}
	}
	return cues, loops
}

// engineSavesStub is what Engine stores of a track whose row it read before the fill: rekordbox's grid and waveforms, which
// it got since, or its own grid, and the cues and loops of the insert.
func engineSavesStub(t *testing.T, mount string, note *rbstate.Track, shift float64, own bool) {
	t.Helper()
	p := onDemandPerf(t, mount, snapshot(t, mount).LibraryUUID, note)
	if own {
		p.Beats = ownGrid(t, p.Beats)
	}
	cues, loops := movedStub(t, note, shift)
	db := openStickDB(t, mount)
	defer db.Close()
	_, err := db.Exec(`UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?, quickCues=?, loops=?, thirdPartySourceId=NULL WHERE trackId=?`,
		p.TrackData, p.Overview, p.Beats, cues, loops, note.EngineID)
	if err == nil {
		_, err = db.Exec(`UPDATE Track SET isAnalyzed=1, lastEditTime=1700000900 WHERE id=?`, note.EngineID)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func rekordboxCues(t *testing.T, mount, onePath string) map[string][]string {
	t.Helper()
	list := func(cues []rekordbox.Cue) (out []string) {
		for _, c := range sortedCues(cues) {
			out = append(out, fmt.Sprintf("%d:%d-%d", c.HotCue, c.TimeMS, c.EndMS*b2u(c.Loop)))
		}
		return out
	}
	return map[string][]string{
		"DAT":        list(readSingleANLZCues(t, mount, issue381ANLZRel(1, "DAT"))),
		"EXT":        list(readSingleANLZCues(t, mount, issue381ANLZRel(1, "EXT"))),
		"OneLibrary": list(readOneLibTrack1(t, onePath).Cues),
	}
}

func b2u(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

// The deck shows the loops of the insert at the place the insert or Engine put them, which is off by the file's encoder delay,
// and by more where the library does not say the file's rate. They are rekordbox's own, not new ones of the DJ's: nothing is
// added to rekordbox's files for them, whether the snapshot has a note of the insert's cues or not.
func TestLoopsOfTheInsertAreNotAddedAsNewOnes(t *testing.T) {
	cues := []rekordbox.Cue{rules8A, {Loop: true, TimeMS: 1500, EndMS: 2500, Name: "Break"},
		{HotCue: 3, Loop: true, TimeMS: 2000, EndMS: 2400, Name: "HotLoop", Color: rules8A.Color}} // a hot loop takes a loop slot too
	for _, tc := range []struct {
		kind    string
		shift   float64
		unknown bool // an older snapshot: no note of what the insert wrote
	}{{"aac", 0, false}, {"lame", 2292, false}, {"restart", 2292, false}, {"lame", 0, false}, {"aac48", 0, false},
		{"aac", 0, true}, {"lame", 2292, true}, {"aac48", 0, true}} {
		t.Run(fmt.Sprintf("%s moved by %.0f, noted %v", tc.kind, tc.shift, !tc.unknown), func(t *testing.T) {
			mount, onePath, note := owedOneStick(t, tc.kind, cues)
			before := rekordboxCues(t, mount, onePath)
			if err := NoteCuesOwedOn(mount, snapshot(t, mount).LibraryUUID, note.EngineID); err != nil {
				t.Fatal(err)
			}
			engineSavesStub(t, mount, note, tc.shift, false)
			if tc.unknown {
				s := snapshot(t, mount)
				n := trackOf(t, s, note.Rel)
				n.FastCues, n.FastLoops, n.FastActive, n.FastKnown = nil, nil, 0, false
				if err := s.Save(dbDir(mount)); err != nil {
					t.Fatal(err)
				}
			}
			for i := range 4 {
				switch i {
				case 2: // the DJ's own hot cue goes beside them
					rules8Edit(t, mount, note.EngineID, 1, 1000, 1700001000)
				case 3: // a pad emptied on the deck leaves the hot loop's slot alone with it
					deletePad(t, mount, note.EngineID, 2)
				}
				passNow(t, mount)
				for file, had := range before {
					if got := rekordboxCues(t, mount, onePath)[file]; len(got) != len(had)+i/2 {
						t.Fatalf("pass %d: %s has %v, had %v", i+1, file, got, had)
					}
				}
			}
		})
	}
}

// Nothing is added while a file that can hold cues cannot be read: rekordbox may have the pad in it.
func TestNothingIsAddedBesideAFileThatCannotBeRead(t *testing.T) {
	mount, onePath, note := owedOneStick(t, "lame", []rekordbox.Cue{rules8A})
	if err := NoteCuesOwedOn(mount, snapshot(t, mount).LibraryUUID, note.EngineID); err != nil {
		t.Fatal(err)
	}
	engineSavesStub(t, mount, note, 2292, false)
	before := rekordboxCues(t, mount, onePath)
	dat := filepath.Join(mount, filepath.FromSlash(issue381ANLZRel(1, "DAT")))
	whole := mustReadFile(t, dat)
	if err := os.WriteFile(dat, whole[:len(whole)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	rules8Edit(t, mount, note.EngineID, 1, 1000, 1700001000)
	passNow(t, mount)
	if err := os.WriteFile(dat, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := rekordboxCues(t, mount, onePath); fmt.Sprint(got) != fmt.Sprint(before) {
		t.Fatalf("rekordbox's files have %v, had %v", got, before)
	}
	if passNow(t, mount); !extHasPad(t, mount, 1, 2) || !extHasPad(t, mount, 1, 1) {
		t.Fatal("the DJ's hot cue B is not beside A once the file can be read")
	}
}

// A row that owes cues and has some is compared with rekordbox's library once, not again at every change of the library: each
// time costs the whole library's decryption and a new snapshot on the stick, while the DJ plays.
func TestOwedRowIsComparedOnce(t *testing.T) {
	mount, tracks := storedWithoutCues(t, 2, true, true)
	reads := 0
	writeBackReadLibsHook = func() { reads++ }
	t.Cleanup(func() { writeBackReadLibsHook = nil })
	sess := &CueSession{keys: newKeyCache()}
	pass := func() {
		t.Helper()
		if _, err := WriteBackCues(t.Context(), mount, WriteBackOptions{DateDir: "2026-12-22", SkipPreparingCheck: true, Session: sess}); err != nil {
			t.Fatal(err)
		}
	}
	rules8Edit(t, mount, tracks[0].id, 1, 1000, 1700001000) // the DJ's own cue on the row
	pass()
	played := func(i int) { // Engine writes its library when another track is loaded
		db := openStickDB(t, mount)
		defer db.Close()
		if _, err := db.Exec("UPDATE Track SET timeLastPlayed=?, lastEditTime=? WHERE id=?", 1700002000+i, 1700002000+i, tracks[1].id); err != nil {
			t.Fatal(err)
		}
	}
	played(0)
	pass()
	reads = 0
	saved, _ := statIdent(filepath.Join(dbDir(mount), rbstate.SnapshotName))
	for i := range 4 {
		played(i + 1)
		pass()
	}
	now, _ := statIdent(filepath.Join(dbDir(mount), rbstate.SnapshotName))
	if reads != 0 || now != saved {
		t.Fatalf("rekordbox's library read %d times in 4 passes without an edit, snapshot written again: %v", reads, now != saved)
	}
	// An edit of the row itself is still seen.
	rules8Edit(t, mount, tracks[0].id, 2, 1300, 1700003000)
	if pass(); !extHasPad(t, mount, 1, 3) || !extHasPad(t, mount, 1, 1) {
		t.Fatal("the DJ's next cue on the row is not in rekordbox's file, or rekordbox's own is gone")
	}
}

// The next insert settles the row: what the session noted of it before is gone, also for an edit in the very second it noted.
func TestSettledRowIsComparedAgain(t *testing.T) {
	mount, tracks := storedWithoutCues(t, 1, false, true)
	const at = 1700000900
	stamp := func() {
		t.Helper()
		db := openStickDB(t, mount)
		defer db.Close()
		if _, err := db.Exec("UPDATE Track SET lastEditTime=? WHERE id=?", at, tracks[0].id); err != nil {
			t.Fatal(err)
		}
	}
	stamp()
	sess := &CueSession{keys: newKeyCache()}
	pass := func() {
		t.Helper()
		if _, err := WriteBackCues(t.Context(), mount, WriteBackOptions{DateDir: "2026-12-22", SkipPreparingCheck: true, Session: sess}); err != nil {
			t.Fatal(err)
		}
	}
	pass()
	if !sess.has(trackOf(t, snapshot(t, mount), tracks[0].rel).Key, at) {
		t.Fatal("the row is not noted")
	}
	mountNow(t, mount, MountOptions{OnDemand: true})
	s := snapshot(t, mount)
	note := trackOf(t, s, tracks[0].rel)
	if note.CuesOwed || !hookFill(t, mount, s.LibraryUUID, note, onDemandPerf(t, mount, s.LibraryUUID, note), rbstate.Rules) {
		t.Fatal("the insert did not settle the row")
	}
	rules8Edit(t, mount, tracks[0].id, 1, 1000, at)
	if pass(); !extHasPad(t, mount, 1, 2) || !extHasPad(t, mount, 1, 1) {
		t.Fatal("the DJ's hot cue B is not beside A in rekordbox's file")
	}
}

// Engine loaded the row before the fill, worked out the track itself and nobody could mark the row: the insert's cues stand
// where the insert or Engine's correction put them. A pass, and an edit of the DJ's, leave rekordbox's own where they are.
func TestCuesOfTheInsertStayAtRekordboxsPlace(t *testing.T) {
	late := rekordbox.Cue{HotCue: 4, TimeMS: 900, Name: "OrigD", Color: [4]byte{255, 0x30, 0x5a, 0xff}}
	start := rekordbox.Cue{HotCue: 1, TimeMS: 30, Name: "Start", Color: [4]byte{255, 0x30, 0x5a, 0xff}}
	loop := rekordbox.Cue{Loop: true, TimeMS: 1500, EndMS: 2500, Name: "Break"}
	intro := rekordbox.Cue{Loop: true, TimeMS: 20, EndMS: 1020, Name: "Intro"}
	for _, tc := range []struct {
		name, kind string
		shift      float64
		cues       []rekordbox.Cue
	}{
		{"m4a", "aac", 0, []rekordbox.Cue{rules8A, late, loop}},
		{"mp3", "lame", 2292, []rekordbox.Cue{rules8A, late, loop}},
		{"mp3 with another delay", "restart", 2292, []rekordbox.Cue{rules8A, late, loop}},
		{"cue at the start", "lame", 2292, []rekordbox.Cue{start, late, loop}},
		{"loop at the start", "lame", 2292, []rekordbox.Cue{rules8A, late, intro}},
	} {
		for _, edit := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, edit %v", tc.name, edit), func(t *testing.T) {
				mount, onePath, note := owedOneStick(t, tc.kind, tc.cues)
				before := rekordboxCues(t, mount, onePath)
				engineSavesStub(t, mount, note, tc.shift, true)
				passNow(t, mount)
				if edit {
					rules8Edit(t, mount, note.EngineID, 1, 1000, 1700001000)
					passNow(t, mount)
				}
				after := rekordboxCues(t, mount, onePath)
				for file, had := range before {
					got := map[string]bool{}
					for _, c := range after[file] {
						got[c] = true
					}
					for _, c := range had {
						if !got[c] {
							t.Errorf("%s has %v, had %v", file, after[file], had)
							break
						}
					}
				}
			})
		}
	}
}

// A track rekordbox has no beat grid for (speech, an a cappella): Engine works out its own. The DJ deletes a hot cue and sets
// another: both reach rekordbox's files, and the row is settled.
func TestEditsOfATrackRekordboxHasNoGridFor(t *testing.T) {
	d := rules8A
	d.HotCue, d.TimeMS, d.Name = 4, 900, "OrigD"
	mount, onePath, note := owedOneStick(t, "lame", []rekordbox.Cue{rules8A, d})
	engineSavesStub(t, mount, note, 2292, true)
	for _, ext := range []string{"DAT", "EXT"} {
		file := filepath.Join(mount, filepath.FromSlash(issue381ANLZRel(1, ext)))
		raw := mustReadFile(t, file)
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
		if err := os.WriteFile(file, out, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	passNow(t, mount)
	deletePad(t, mount, note.EngineID, 0)
	passNow(t, mount)
	rules8Edit(t, mount, note.EngineID, 1, 1000, 1700001001)
	passNow(t, mount)
	for file, got := range rekordboxCues(t, mount, onePath) {
		want := map[string]string{"DAT": "[2:1051-0]", "EXT": "[2:1051-0 4:900-0]", "OneLibrary": "[2:1051-0 4:900-0]"}[file]
		if fmt.Sprint(got) != want {
			t.Errorf("%s has %v, want %s", file, got, want)
		}
	}
}

// A hot cue only the .DAT and .EXT have, on a track with a memory loop: the loop takes the first loop slot, which is not pad A.
// Engine stored the row without the cue, so it stays in rekordbox's files.
func TestALoopSlotIsNotThePadOfThatNumber(t *testing.T) {
	loop := rekordbox.Cue{Loop: true, TimeMS: 1500, EndMS: 2500, Name: "Break"}
	mount, onePath, note := owedOneStick(t, "lame", []rekordbox.Cue{loop})
	issue381WriteTrackANLZ(t, mount, 1, []rekordbox.Cue{rules8A, loop}, time.Unix(1700000000, 0))
	before := rekordboxCues(t, mount, onePath)
	engineSavesStub(t, mount, note, 2292, true)
	for i := range 2 {
		if i == 1 {
			rules8Edit(t, mount, note.EngineID, 1, 1000, 1700001000)
		}
		passNow(t, mount)
		if after := rekordboxCues(t, mount, onePath); !extHasPad(t, mount, 1, 1) || len(after["DAT"]) != len(before["DAT"])+i {
			t.Fatalf("pass %d: rekordbox's files have %v, had %v", i+1, after, before)
		}
	}
}
