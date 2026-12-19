package bridge

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestIssue381ANLZOnlyRefreshesBridgeRowsNotDeckEdits(t *testing.T) {
	for _, mode := range []struct {
		name     string
		onDemand bool
	}{{name: "Full"}, {name: "OnDemand", onDemand: true}} {
		t.Run(mode.name, func(t *testing.T) {
			t0 := time.Unix(1700000100, 0)
			mount, _ := issue381Stick(t, 3, false, t0)
			mountNow(t, mount, MountOptions{Full: true, Publish: true})
			issue381StageTracks(t, mount, 1, 2, 3)
			mountNow(t, mount, MountOptions{Full: true, Publish: true})
			if mode.onDemand {
				mountNow(t, mount, MountOptions{OnDemand: true, Full: true, Publish: true})
			}

			s := snapshot(t, mount)
			original := trackOf(t, s, issue381TrackRel(1))
			beforeGrid := readPerfRow(t, mount, original.EngineID).beats
			edited := trackOf(t, s, issue381TrackRel(2))
			// Keep the snapshot's existing bridge state deliberately: a recent local edit
			// discovered only when publishing must be protected as well as known PerfDeck.
			issue381WriteDeckEditToDB(t, mount, edited.EngineID, 2200, "Deck edit", 1)
			beforeEdit := readPerfRow(t, mount, edited.EngineID)
			untouched := trackOf(t, s, issue381TrackRel(3))
			beforeUntouched := readPerfRow(t, mount, untouched.EngineID)
			mdb := filepath.Join(dbDir(mount), "m.db")
			liveBefore, err := os.ReadFile(mdb)
			if err != nil {
				t.Fatal(err)
			}

			// Modify the ANLZ siblings only. No rekordbox export DB contents, size or
			// modification times change, so this keeps the production mount stamp.
			for i := 1; i <= 2; i++ {
				issue381WriteTrackANLZ(t, mount, i, []rekordbox.Cue{
					{HotCue: 1, TimeMS: 1200, Name: "ANLZ only"},
					{HotCue: 2, TimeMS: 1350, EndMS: 1600, Loop: true, Name: "Loop"},
				}, t0.Add(time.Minute))
			}
			// Move the grid in both formats so .EXT cannot restore the older
			// sub-millisecond markers over the updated PQTZ from .DAT.
			beats := []rekordbox.Beat{
				{Number: 1, BPM: 125, TimeMS: 75},
				{Number: 2, BPM: 125, TimeMS: 555},
				{Number: 3, BPM: 125, TimeMS: 1035},
				{Number: 4, BPM: 125, TimeMS: 1515},
			}
			for _, ext := range []string{"DAT", "EXT"} {
				path := filepath.Join(mount, issue381ANLZRel(1, ext))
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				grid, _, err := rekordbox.RewriteANLZGrid(raw, beats, ext == "EXT")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, grid, 0o644); err != nil {
					t.Fatal(err)
				}
			}

			r, err := FillInBackground(context.Background(), mount, FillOptions{OnDemand: mode.onDemand})
			if err != nil {
				t.Fatalf("background refresh: %v", err)
			}
			if !r.Publish {
				t.Fatalf("ANLZ-only change did not publish (database stamp unchanged): %+v", r)
			}
			if after, err := os.ReadFile(mdb); err != nil || !bytes.Equal(liveBefore, after) {
				t.Fatalf("background wrote to live m.db: %v", err)
			}
			mountNow(t, mount, MountOptions{OnDemand: mode.onDemand, Publish: true})
			now := snapshot(t, mount)
			if now.Stamp != s.Stamp {
				t.Fatalf("unmodified export DB changed the stamp: %q -> %q", s.Stamp, now.Stamp)
			}
			updated := trackOf(t, now, issue381TrackRel(1))
			row := readPerfRow(t, mount, updated.EngineID)
			if bytes.Equal(beforeGrid, row.beats) {
				t.Fatal("ANLZ-only grid update did not change the imported grid")
			}

			p := rbstate.Perf{TrackData: mustReadTrackData(t, mount, updated.EngineID), QuickCues: row.cues, Loops: row.loops}
			issue381AssertHotCue(t, p, 1, 1200, "ANLZ only")
			issue381AssertHotCue(t, p, 2, 1350, "Loop")
			if !readPerfRow(t, mount, edited.EngineID).same(beforeEdit) {
				t.Fatal("locally modified performance was overwritten")
			}
			if !readPerfRow(t, mount, untouched.EngineID).same(beforeUntouched) {
				t.Fatal("unrelated track was changed")
			}
		})
	}
}

func anlzFixture(t *testing.T, n int) (string, time.Time) {
	t.Helper()
	now := time.Unix(1_700_000_000, 0)
	m, _ := issue381Stick(t, n, false, now)
	ids := make([]int, n)
	for i := range ids {
		ids[i] = i + 1
	}
	mountNow(t, m, MountOptions{Full: true, Publish: true})
	issue381StageTracks(t, m, ids...)
	mountNow(t, m, MountOptions{Full: true, Publish: true})
	return m, now
}
func changeANLZ(t *testing.T, m string, n int, now time.Time, name string) {
	t.Helper()
	issue381WriteTrackANLZ(t, m, n, []rekordbox.Cue{{HotCue: 1, TimeMS: 1100, Name: name}}, now)
}
func anlzFill(t *testing.T, m string) FillResult {
	t.Helper()
	r, e := FillInBackground(context.Background(), m, FillOptions{VerifyANLZOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestIssue381ANLZOnlyCheckStartsOutsideMount(t *testing.T) {
	m, now := anlzFixture(t, 1)
	changeANLZ(t, m, 1, now.Add(time.Minute), "New")
	c, bg := 0, 0
	before := readPerfRow(t, m, trackOf(t, snapshot(t, m), issue381TrackRel(1)).EngineID)
	r := mountNow(t, m, MountOptions{StartVerification: func() error { c++; return nil }, StartBackground: func() error { bg++; return nil }})
	if c != 1 || bg != 0 || !r.Bypassed || r.Background {
		t.Fatalf("verify=%d import=%d %+v", c, bg, r)
	}
	if !readPerfRow(t, m, trackOf(t, snapshot(t, m), issue381TrackRel(1)).EngineID).same(before) {
		t.Fatal("mount applied unverified data")
	}
}
func TestIssue381ANLZOnlyProtectedRowsNeverFallBack(t *testing.T) {
	m, now := anlzFixture(t, 8)
	s := snapshot(t, m)
	db := openStickDB(t, m)
	for i, q := range []string{"UPDATE Track SET isBeatGridLocked=1 WHERE id=?", "UPDATE PerformanceData SET thirdPartySourceId=9 WHERE trackId=?", "UPDATE Track SET lastEditTime=coalesce(lastEditTime,0)+5 WHERE id=?", "UPDATE PerformanceData SET activeOnLoadLoops=8 WHERE trackId=?", "UPDATE Track SET genre='deck tag' WHERE id=?", "UPDATE PerformanceData SET trackData=NULL WHERE trackId=?"} {
		if _, e := db.Exec(q, trackOf(t, s, issue381TrackRel(i+1)).EngineID); e != nil {
			t.Fatal(e)
		}
	}
	db.Close()
	trackOf(t, s, issue381TrackRel(7)).Native = true
	trackOf(t, s, issue381TrackRel(8)).Written = nil
	if e := s.Save(dbDir(m)); e != nil {
		t.Fatal(e)
	}
	stage, e := rbstate.OpenStage(s.LibraryUUID)
	if e != nil {
		t.Fatal(e)
	}
	if e = stage.Reset(""); e != nil {
		t.Fatal(e)
	}
	stage.Close()
	before := make([]perfRow, 8)
	for i := range before {
		before[i] = readPerfRow(t, m, trackOf(t, s, issue381TrackRel(i+1)).EngineID)
		changeANLZ(t, m, i+1, now.Add(time.Hour), "new")
	}
	r, e := FillInBackground(context.Background(), m, FillOptions{})
	if e != nil || r.Publish || r.Staged != 0 {
		t.Fatalf("fell into generic fill: %+v,%v", r, e)
	}
	for i, x := range before {
		if !readPerfRow(t, m, trackOf(t, s, issue381TrackRel(i+1)).EngineID).same(x) {
			t.Fatalf("altered row %d", i+1)
		}
	}
}
func TestIssue381ANLZOnlyActiveFlagRefresh(t *testing.T) {
	m, now := anlzFixture(t, 1)
	id := trackOf(t, snapshot(t, m), issue381TrackRel(1)).EngineID
	loop := rekordbox.Cue{HotCue: 0, TimeMS: 800, EndMS: 1500, Loop: true, Name: "loop"}
	for i := 0; i < 2; i++ {
		loop.Active = i != 0
		issue381WriteTrackANLZ(t, m, 1, []rekordbox.Cue{loop}, now.Add(time.Duration(i+1)*time.Minute))
		if !anlzFill(t, m).Publish {
			t.Fatal("not published")
		}
		mountNow(t, m, MountOptions{Publish: true})
		row := readPerfRow(t, m, id)
		if (row.active.Int64 != 0) != loop.Active {
			t.Fatalf("requested active=%t actual=%v", loop.Active, row.active)
		}
	}
}
func TestIssue381ANLZOnlyConcurrentNote(t *testing.T) {
	for _, phase := range []string{"while building", "after offer"} {
		t.Run(phase, func(t *testing.T) {
			m, now := anlzFixture(t, 2)
			s := snapshot(t, m)
			key := trackOf(t, s, issue381TrackRel(2)).Key
			id := trackOf(t, s, issue381TrackRel(1)).EngineID
			before := readPerfRow(t, m, id)
			changeANLZ(t, m, 1, now.Add(time.Minute), "new")
			note := func() {
				ctx, u, e := rbstate.HoldVolume(context.Background(), m, time.Second)
				if e != nil {
					t.Fatal(e)
				}
				defer u()
				_, e = noteWriteBackCtx(ctx, m, nil, map[string]noted{key: {edit: 499, digest: []byte("deck side writeback")}}, nil, false, 0, false)
				if e != nil {
					t.Fatal(e)
				}
			}
			if phase == "while building" {
				at, release := make(chan struct{}), make(chan struct{})
				old := cut
				cut = func(s string) {
					if s == "anlz compiled" {
						close(at)
						<-release
					}
				}
				defer func() { cut = old }()
				done := make(chan error, 1)
				go func() {
					r, e := FillInBackground(context.Background(), m, FillOptions{VerifyANLZOnly: true})
					if r.Publish {
						e = errors.New("obsolete offer accepted")
					}
					done <- e
				}()
				select {
				case <-at:
				case e := <-done:
					t.Fatalf("no build: %v", e)
				case <-time.After(5 * time.Second):
					t.Fatal("no build")
				}
				note()
				close(release)
				if e := <-done; e != nil {
					t.Fatal(e)
				}
			} else {
				if !anlzFill(t, m).Publish {
					t.Fatal("not published")
				}
				note()
			}
			mountNow(t, m, MountOptions{Publish: true})
			if !readPerfRow(t, m, id).same(before) {
				t.Fatal("stale candidate applied")
			}
			u := snapshot(t, m).Tracks[key]
			if u.Edit != 499 || string(u.Synced) != "deck side writeback" || !u.ANLZDeckOwned {
				t.Fatalf("metadata lost: %+v", u)
			}
		})
	}
}
func TestIssue381ANLZOnlyInterruptedPreparation(t *testing.T) {
	m, now := anlzFixture(t, 1)
	s := snapshot(t, m)
	changeANLZ(t, m, 1, now.Add(time.Minute), "first")
	old := cut
	func() {
		defer func() {
			cut = old
			if recover() != "cut after prepared" {
				t.Fatal("missing interruption")
			}
		}()
		cut = func(step string) {
			if step == "anlz prepared" {
				panic("cut after prepared")
			}
		}
		anlzFill(t, m)
	}()
	name, _ := deltaName(m, s.LibraryUUID)
	if _, e := os.Stat(name + ".prep"); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(name); !os.IsNotExist(e) {
		t.Fatal("unoffered delta visible")
	}
	orig := readPerfRow(t, m, trackOf(t, s, issue381TrackRel(1)).EngineID)
	mountNow(t, m, MountOptions{Publish: true})
	if !readPerfRow(t, m, trackOf(t, s, issue381TrackRel(1)).EngineID).same(orig) {
		t.Fatal("guessed prepared generation")
	}
	changeANLZ(t, m, 1, now.Add(2*time.Minute), "second")
	if !anlzFill(t, m).Publish {
		t.Fatal("orphan blocked rebuild")
	}
	mountNow(t, m, MountOptions{Publish: true})
	id := trackOf(t, s, issue381TrackRel(1)).EngineID
	row := readPerfRow(t, m, id)
	issue381AssertHotCue(t, rbstate.Perf{TrackData: row.trackData, QuickCues: row.cues, Loops: row.loops}, 1, 1100, "second")
}
func TestIssue381ANLZOnlySourceChangedAfterOfferSameStat(t *testing.T) {
	m, now := anlzFixture(t, 1)
	id := trackOf(t, snapshot(t, m), issue381TrackRel(1)).EngineID
	original := readPerfRow(t, m, id)
	ts := now.Add(time.Minute)
	changeANLZ(t, m, 1, ts, "first")
	if !anlzFill(t, m).Publish {
		t.Fatal("no offer")
	}
	changeANLZ(t, m, 1, ts, "other")
	mountNow(t, m, MountOptions{Publish: true})
	if !readPerfRow(t, m, id).same(original) {
		t.Fatal("stale ANLZ bytes with identical size/mtime published")
	}
}

// A real process exit, not deferred Go cleanup: prove the unoffered generation
// cannot be consumed and the SQLite commit journal is recovered after restart.
func TestIssue381ANLZOnlyProcessCut(t *testing.T) {
	if m := os.Getenv("ISSUE381_TEST_CHILD_MOUNT"); m != "" {
		t.Setenv(rbstate.StageEnv, os.Getenv("ISSUE381_TEST_SHARED_STAGE"))
		step := os.Getenv("ISSUE381_TEST_CUT_POINT")
		cut = func(s string) {
			if s == step {
				os.Exit(92)
			}
		}
		if step == "anlz prepared" {
			_, _ = FillInBackground(context.Background(), m, FillOptions{VerifyANLZOnly: true})
		} else {
			_, _ = ConvertAtMount(context.Background(), m, MountOptions{Publish: true})
		}
		t.Fatal("child never reached boundary")
	}
	for _, step := range []string{"anlz prepared", "anlz before commit", "anlz committed"} {
		t.Run(step, func(t *testing.T) {
			m, now := anlzFixture(t, 1)
			s := snapshot(t, m)
			id := trackOf(t, s, issue381TrackRel(1)).EngineID
			old := readPerfRow(t, m, id)
			changeANLZ(t, m, 1, now.Add(time.Minute), "after")
			if step != "anlz prepared" && !anlzFill(t, m).Publish {
				t.Fatal("no offered generation")
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestIssue381ANLZOnlyProcessCut$")
			cmd.Env = append(os.Environ(), "ISSUE381_TEST_SHARED_STAGE="+os.Getenv(rbstate.StageEnv), "ISSUE381_TEST_CHILD_MOUNT="+m, "ISSUE381_TEST_CUT_POINT="+step)
			b, e := cmd.CombinedOutput()
			var x *exec.ExitError
			if !errors.As(e, &x) || x.ExitCode() != 92 {
				t.Fatalf("child did not hit %s: %v, %s", step, e, b)
			}
			mountNow(t, m, MountOptions{Publish: true})
			row := readPerfRow(t, m, id)
			if step == "anlz committed" {
				if snapshot(t, m).Commit != s.Commit+1 {
					t.Fatal("committed delta snapshot not recovered")
				}
			} else {
				if !old.same(row) {
					t.Fatal("uncommitted generation applied")
				}
				// A rollback may change the database revision. Never adopt a delta
				// built against the rolled-back file; let the next worker recompile.
				if !anlzFill(t, m).Publish {
					t.Fatal("uncommitted generation not re-offered after recovery")
				}
				mountNow(t, m, MountOptions{Publish: true})
			}
			row = readPerfRow(t, m, id)
			issue381AssertHotCue(t, rbstate.Perf{TrackData: row.trackData, QuickCues: row.cues, Loops: row.loops}, 1, 1100, "after")
		})
	}
}
func TestIssue381ANLZOnlyEqualStatContentWithWitness(t *testing.T) {
	m, now := anlzFixture(t, 1)
	s := snapshot(t, m)
	t0 := trackOf(t, s, issue381TrackRel(1))
	ts := now.Add(time.Minute)
	changeANLZ(t, m, 1, ts, "alpha")
	if !anlzFill(t, m).Publish {
		t.Fatal("no first generation")
	}
	mountNow(t, m, MountOptions{Publish: true})
	t1 := trackOf(t, snapshot(t, m), issue381TrackRel(1))
	if t1.Built.ANLZHash == ([32]byte{}) || t0.Built.ANLZHash != ([32]byte{}) {
		t.Fatal("missing bound new content witness or invented old one")
	}
	changeANLZ(t, m, 1, ts, "bravo")
	if !anlzFill(t, m).Publish {
		t.Fatal("same-stat re-export not seen despite recorded baseline")
	}
	mountNow(t, m, MountOptions{Publish: true})
	row := readPerfRow(t, m, t1.EngineID)
	issue381AssertHotCue(t, rbstate.Perf{TrackData: row.trackData, QuickCues: row.cues, Loops: row.loops}, 1, 1100, "bravo")
	if anlzFill(t, m).Publish {
		t.Fatal("unchanged source remount loop")
	}
}

// A foreign process must not be able to reserve a writer during our commit.
// No write is issued; this detects incorrect descriptor closure on POSIX.
func TestIssue381ANLZOnlySQLLockSurvivesFinalChecks(t *testing.T) {
	if m := os.Getenv("ISSUE381_LOCK_PROBE"); m != "" {
		db := openStickDB(t, m)
		defer db.Close()
		if _, err := db.Exec("BEGIN IMMEDIATE"); err == nil {
			_, _ = db.Exec("ROLLBACK")
			t.Fatal("foreign writer entered before publication")
		} else if !strings.Contains(strings.ToLower(err.Error()), "locked") && !strings.Contains(strings.ToLower(err.Error()), "busy") {
			t.Fatalf("unexpected error rather than SQLite lock: %v", err)
		}
		return
	}
	m, now := anlzFixture(t, 1)
	changeANLZ(t, m, 1, now.Add(time.Minute), "after")
	if !anlzFill(t, m).Publish {
		t.Fatal("expected offer")
	}
	old := cut
	defer func() { cut = old }()
	tested := false
	cut = func(s string) {
		if s != "anlz before commit" {
			return
		}
		tested = true
		cmd := exec.Command(os.Args[0], "-test.run=^TestIssue381ANLZOnlySQLLockSurvivesFinalChecks$")
		cmd.Env = append(os.Environ(), "ISSUE381_LOCK_PROBE="+m)
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Errorf("process lock probe: %v, %s", e, b)
		}
	}
	mountNow(t, m, MountOptions{Publish: true})
	if !tested {
		t.Fatal("never tested lock")
	}
}

func TestIssue381ANLZOnlyCarryForwardDeckOwnership(t *testing.T) {
	for _, prior := range []bool{false, true} {
		base, current := rbstate.New("test-uuid"), rbstate.New("test-uuid")
		base.Tracks["a"] = &rbstate.Track{Key: "a", EngineID: 8, ANLZDeckOwned: prior}
		current.Tracks["a"] = &rbstate.Track{Key: "a", EngineID: 8, ANLZDeckOwned: !prior}
		takeLive(current, base, enginedb.MirrorChange{Tracks: []int64{8}})
		if !current.Tracks["a"].ANLZDeckOwned {
			t.Fatal("lost sticky deck ownership during mirror reconciliation")
		}
	}
}
