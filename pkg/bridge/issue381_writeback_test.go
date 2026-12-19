package bridge

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Check the actual Device Library and OneLibrary records, not only their
// in-memory projection. Start with an empty OneLibrary cue list: a target
// missing type information must not contradict the typed ANLZ source.
func TestIssue381IndependentLoopWriteback(t *testing.T) {
	t.Setenv(rbstate.StageEnv, filepath.Join(t.TempDir(), "stage"))
	point := rekordbox.Cue{HotCue: 1, TimeMS: 800, Name: "Shared"}
	loop := rekordbox.Cue{TimeMS: 800, EndMS: 1600, Loop: true, Name: "Shared"}
	// An actual Hot Loop on C has a separate memory loop with identical
	// bounds. A sparse target must learn C's type without claiming both.
	hotC := rekordbox.Cue{HotCue: 3, TimeMS: 3000, EndMS: 3800, Loop: true, Name: "Hot C"}
	copyC := rekordbox.Cue{TimeMS: 3000, EndMS: 3800, Loop: true, Name: "Memory C"}
	root, dat, ext, one := setupReviewR6Stick(t, []rekordbox.Cue{point, loop, hotC, copyC}, false)
	audio, err := compat.AudioHeader(filepath.Join(root, "Contents/FixtureA/Track01.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	dbDir := filepath.Join(root, "Engine Library", "Database2")
	insertOneLibCues(t, one, 1, 1, sql.NullInt64{}, sql.NullInt64{}, nil)
	refreshOnDemandSnapExport(t, root, dbDir)
	opts := WriteBackOptions{OnEject: true, SkipPreparingCheck: true}
	run := func(pads ...rekordbox.Cue) {
		t.Helper()
		want := append([]rekordbox.Cue{hotC, copyC}, pads...)
		perf, err := enginedb.EncodePerformance(rekordbox.Track{Duration: 650, SampleRate: 44100, StartOffsetSamples: audio.RekordboxOffset()},
			&rekordbox.Analysis{Cues: want})
		if err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		var beforeEdit int64
		if err = db.QueryRow("SELECT COALESCE(lastEditTime,0) FROM Track WHERE id=1").Scan(&beforeEdit); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE PerformanceData SET trackData=?, quickCues=?, loops=?, activeOnLoadLoops=? WHERE trackId=1", perf.TrackData, perf.QuickCues, perf.Loops, perf.ActiveLoops); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE Track SET lastEditTime=MAX(COALESCE(lastEditTime,0),?)+500 WHERE id=1", beforeEdit); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if r, err := WriteBackCues(context.Background(), root, opts); err != nil || r.TracksChanged != 1 {
			t.Fatalf("write: %+v, %v", r, err)
		}
		for source, got := range map[string][]rekordbox.Cue{
			"DAT": readSingleANLZCues(t, root, dat), "EXT": readSingleANLZCues(t, root, ext), "OneLibrary": readOneLibTrack1(t, one).Cues,
		} {
			if len(got) != len(want) {
				t.Errorf("%s: got %+v; want %+v", source, got, want)
				continue
			}
			for _, w := range want {
				found := false
				for _, c := range got {
					if c.HotCue == w.HotCue && c.Loop == w.Loop && near(c.TimeMS, w.TimeMS) && (!w.Loop || near(c.EndMS, w.EndMS)) {
						found = true
					}
				}
				if !found {
					t.Errorf("%s: missing %+v in %+v", source, w, got)
				}
			}
		}
		if t.Failed() {
			t.FailNow()
		}
		if r, err := WriteBackCues(context.Background(), root, opts); err != nil || r.TracksChanged != 0 || r.FilesUpdated != 0 {
			t.Fatalf("no new edit should write nothing: %+v, %v", r, err)
		}
	}
	// No name or colour heuristics; the identical start and a resized loop
	// cannot turn the source's ordinary hot cue into a hot loop.
	loop.EndMS = 2200
	run(point, loop)
	run(loop)        // delete only the cue
	run(point, loop) // add an ordinary cue back beside the remaining loop
	run(point)       // delete only the loop
}

func TestIssue381UnknownQuickCuesKeepsDistinctLoopEnds(t *testing.T) {
	hot := rekordbox.Cue{HotCue: 1, TimeMS: 1000, EndMS: 2999, Loop: true, Name: "hot", LoopNumerator: 4, LoopDenominator: 1, Extended: true}
	mem := rekordbox.Cue{TimeMS: 1000, EndMS: 3000, Loop: true, Name: "memory", LoopNumerator: 8, LoopDenominator: 1, Extended: true}
	src := []rekordbox.Cue{hot, mem}
	deck := enginedb.DeckCues{SampleRate: 44100, MainCue: -1, QuickCuesUnknown: true}
	deck.Loops[0] = &enginedb.DeckLoop{StartSamples: 44100, EndSamples: 132300, Name: "memory", Color: engineDefaultLoopColor}
	got := mergeEngineCues(src, deck, 0, false)
	if len(got) != 2 || got[0] != hot || got[1].HotCue != 0 || !got[1].Loop || got[1].EndMS != mem.EndMS || got[1].LoopNumerator != mem.LoopNumerator {
		t.Fatalf("NULL quickCues: independent memory loop consumed as the hot loop: %+v", got)
	}
	// A genuine hot loop with an edited end still updates when no source
	// memory loop claims its span; a missing quickCues blob isn't a deletion.
	deck.Loops[0].EndSamples = 176400
	got = mergeEngineCues([]rekordbox.Cue{hot}, deck, 0, false)
	if len(got) != 1 || got[0].HotCue != 1 || !got[0].Loop || got[0].EndMS != 4000 {
		t.Fatalf("genuine resized hot loop: %+v", got)
	}
}
