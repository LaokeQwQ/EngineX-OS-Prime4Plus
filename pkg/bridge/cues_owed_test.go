package bridge

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// engineSaves is what Engine stores of a track it had read before the row was filled: rekordbox's grid and waveforms,
// which it got since, and its own empty cues and loops over whatever the row holds.
func engineSaves(t *testing.T, mount string, id int64, p rbstate.Perf) {
	t.Helper()
	none, err := enginedb.EncodePerformance(rekordbox.Track{Duration: 60, SampleRate: 44100}, &rekordbox.Analysis{})
	if err != nil {
		t.Fatal(err)
	}
	db := openStickDB(t, mount)
	defer db.Close()
	if _, err = db.Exec(`UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?, quickCues=?, loops=?, activeOnLoadLoops=0, thirdPartySourceId=NULL WHERE trackId=?`,
		p.TrackData, p.Overview, p.Beats, none.QuickCues, none.Loops, id); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE Track SET isAnalyzed=1, lastEditTime=1700000900 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
}

// owedStick is a stick with one track with hot cue A. filled: another read filled the row before Engine stored its own
// copy of it, which had been read empty; else the row was empty until then.
func owedStick(t *testing.T, filled bool) (mount string, tr rules8Track, uuid string) {
	t.Helper()
	tracks := []rules8Track{{file: rules8File{"lavc", 2257, 2257}}}
	mount = rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
	tr = tracks[0]
	s := snapshot(t, mount)
	uuid = s.LibraryUUID
	note := trackOf(t, s, tr.rel)
	perf := onDemandPerf(t, mount, uuid, note)
	if !filled {
		root, err := rbstate.StageRoot()
		if err != nil {
			t.Fatal(err)
		}
		if err = os.RemoveAll(root + "/" + uuid); err != nil {
			t.Fatal(err)
		}
	}
	if err := NoteCuesOwed(uuid, tr.id); err != nil { // the analyzer asked: Engine had read the row empty
		t.Fatal(err)
	}
	engineSaves(t, mount, tr.id, perf)
	return mount, tr, uuid
}

func anlzCueCount(t *testing.T, mount string) int {
	t.Helper()
	return len(readSingleANLZCues(t, mount, issue381ANLZRel(1, "DAT"))) + len(readSingleANLZCues(t, mount, issue381ANLZRel(1, "EXT")))
}

func writeBackKeeps(t *testing.T, mount, when string) {
	t.Helper()
	before := anlzCueCount(t, mount)
	if before == 0 {
		t.Fatal("rekordbox's files have no cue to lose")
	}
	if _, err := WriteBackCues(t.Context(), mount, WriteBackOptions{DateDir: "2026-12-22", SkipPreparingCheck: true}); err != nil {
		t.Fatal(err)
	}
	if after := anlzCueCount(t, mount); after != before {
		t.Fatalf("%s: rekordbox's files had %d cues and have %d now", when, before, after)
	}
}

// Engine read the row empty and stored its copy without rekordbox's hot cues. The DJ deleted nothing: the cues stay in
// rekordbox's files, and the next insert and load bring them back to the deck, where an edit is written back as ever.
func TestCuesOwedComeBackAndAreNeverDeleted(t *testing.T) {
	for _, tc := range []struct {
		name                string
		filled, anotherDeck bool
	}{{"the row was empty", false, false}, {"the row was filled in between", true, false}, {"the stick goes to another deck", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			mount, tr, uuid := owedStick(t, tc.filled)
			writeBackKeeps(t, mount, "after the load")
			writeBackKeeps(t, mount, "at the next pass")
			if !trackOf(t, snapshot(t, mount), tr.rel).CuesOwed {
				t.Fatal("the stick does not say that the row's cues are owed")
			}
			if tc.anotherDeck {
				t.Setenv(rbstate.StageEnv, t.TempDir())
			}
			mountNow(t, mount, MountOptions{OnDemand: true})
			s := snapshot(t, mount)
			note := trackOf(t, s, tr.rel)
			if !readPerfRow(t, mount, tr.id).untouched() || note.CuesOwed || len(cuesOwed(uuid)) != 0 {
				t.Fatalf("after the insert: row blank %v, still owed %v, %d marks", readPerfRow(t, mount, tr.id).untouched(), note.CuesOwed, len(cuesOwed(uuid)))
			}
			if !hookFill(t, mount, uuid, note, onDemandPerf(t, mount, uuid, note), rbstate.Rules) {
				t.Fatal("the load does not fill the row")
			}
			rules8CheckDeckA(t, mount, tr.id, tr.file.now)
			writeBackKeeps(t, mount, "after the second load")
			// The usual write-back is back: the DJ adds hot cue B.
			rules8Edit(t, mount, tr.id, 1, 1000, 1700001000)
			rules8WriteBack(t, mount, 1)
			if n := anlzCueCount(t, mount); n != 4 {
				t.Fatalf("A and B in both files, got %d cues", n)
			}
			// An insert with nothing owed is the quick one again.
			if res := mountNow(t, mount, MountOptions{OnDemand: true}); !res.Bypassed {
				t.Fatalf("the next insert is not the quick one: %+v", res)
			}
		})
	}
}

// The DJ set a hot cue on the track while Engine had it without rekordbox's: the row stays the DJ's, rekordbox's own cue is
// not taken for deleted, at this insert or later, and the DJ's is put beside it.
func TestCuesOwedRowTheDJWorkedOnStays(t *testing.T) {
	for _, filled := range []bool{false, true} {
		mount, tr, _ := owedStick(t, filled)
		rules8Edit(t, mount, tr.id, 2, 1300, 1700001000)
		rules8WriteBack(t, mount, 1)
		for _, ext := range []string{"DAT", "EXT"} {
			cues := readSingleANLZCues(t, mount, issue381ANLZRel(1, ext))
			if len(cues) != 2 || cues[0].HotCue != 1 || !near(cues[0].TimeMS, rules8A.TimeMS) || cues[1].HotCue != 3 {
				t.Fatalf(".%s has %+v, want rekordbox's A and the DJ's C", ext, cues)
			}
		}
		want := readPerfRow(t, mount, tr.id)
		mountNow(t, mount, MountOptions{OnDemand: true})
		if got := readPerfRow(t, mount, tr.id); !bytes.Equal(got.cues, want.cues) || !bytes.Equal(got.beats, want.beats) {
			t.Fatal("the DJ's hot cue is gone")
		}
		writeBackKeeps(t, mount, "after the insert")
		if res := mountNow(t, mount, MountOptions{OnDemand: true}); !res.Bypassed {
			t.Fatalf("a kept row makes every insert a slow one: %+v", res)
		}
	}
}

// The insert that puts an owed row right reads the marked rows, not the exports: these are as they were.
func TestCuesOwedInsertDoesNotReadTheExports(t *testing.T) {
	mount, tr, _ := owedStick(t, false)
	if _, err := WriteBackCues(t.Context(), mount, WriteBackOptions{DateDir: "2026-12-22", SkipPreparingCheck: true}); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, mount).Header
	pdb := filepath.Join(mount, "PIONEER", "rekordbox", "export.pdb")
	st, err := os.Stat(pdb)
	if err != nil {
		t.Fatal(err)
	}
	// Unreadable now, by the same size and time: a window that reads it would leave the stick's library out.
	if err = os.WriteFile(pdb, make([]byte, st.Size()), 0o600); err == nil {
		err = os.Chtimes(pdb, st.ModTime(), st.ModTime())
	}
	if err != nil {
		t.Fatal(err)
	}
	res := mountNow(t, mount, MountOptions{OnDemand: true})
	after := snapshot(t, mount)
	if res.Applied != 1 || !readPerfRow(t, mount, tr.id).untouched() || after.Header.CuesOwed {
		t.Fatalf("the row was not put right: %+v, still owed %v", res, after.Header.CuesOwed)
	}
	if h := after.Header; h.Stamp != before.Stamp || h.Pending != before.Pending || !rbstate.BrowseIndexMatches(dbDir(mount), h) || trackOf(t, after, tr.rel).AnalysisPath == "" {
		t.Fatalf("the insert changed more than the row: %+v, was %+v", h, before)
	}
	if res = mountNow(t, mount, MountOptions{OnDemand: true}); !res.Bypassed {
		t.Fatalf("the insert after that is not the quick one: %+v", res)
	}
}
