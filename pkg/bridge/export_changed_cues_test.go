package bridge

import (
	"bytes"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// rekordbox deleted a hot cue and moved a loop of a track the deck had not loaded yet, and exported again: the load shows what
// rekordbox has now, and the DJ's next cue brings nothing back into its files.
func TestCuesChangedInRekordboxBeforeTheFirstLoad(t *testing.T) {
	for _, earlier := range []bool{false, true} { // true: an earlier version noted the new export for the row, and left its cues
		t.Run(fmt.Sprintf("earlier version %v", earlier), func(t *testing.T) { cuesChangedBeforeTheFirstLoad(t, earlier) })
	}
}

func cuesChangedBeforeTheFirstLoad(t *testing.T, earlier bool) {
	d := rules8A
	d.HotCue, d.TimeMS, d.Name = 4, 900, "OrigD"
	loop := rekordbox.Cue{Loop: true, TimeMS: 1500, EndMS: 2500, Name: "Break"}
	mount, onePath, note := owedOneStick(t, "lame", []rekordbox.Cue{rules8A, d, loop})
	loop.TimeMS, loop.EndMS = 1700, 2700
	issue381WriteTrackANLZ(t, mount, 1, []rekordbox.Cue{d, loop}, time.Unix(1700009000, 0))
	insertOneLibCues(t, onePath, 1, 0, sql.NullInt64{}, sql.NullInt64{}, []rekordbox.Cue{d, loop})
	if earlier {
		old := snapshot(t, mount)
		view := viewOf(t, mount)
		vt, ok := view.Track(note.Key)
		if !ok {
			t.Fatal("no track in the export")
		}
		trackOf(t, old, note.Rel).Row = vt.Hash
		if err := old.Save(dbDir(mount)); err != nil {
			t.Fatal(err)
		}
	}
	mountNow(t, mount, MountOptions{OnDemand: true})
	s := snapshot(t, mount)
	note = trackOf(t, s, note.Rel)
	// The stub shows on the deck until the load has filled the row.
	stub := readPerfRow(t, mount, note.EngineID)
	if !stub.untouched() || !bytes.Equal(stub.cues, note.FastCues) || !s.Pending.None() {
		t.Fatalf("the row is no stub of the new export, or work is pending: %+v", s.Pending)
	}
	p := onDemandPerf(t, mount, s.LibraryUUID, note)
	deck, err := enginedb.ParseDeckCuesAndLoops(p.TrackData, p.QuickCues, p.Loops, 0)
	if err != nil {
		t.Fatal(err)
	}
	loops := 0
	for _, l := range deck.Loops {
		if l != nil {
			loops++
		}
	}
	if deck.HotCues[0] != nil || deck.HotCues[3] == nil || loops != 1 {
		t.Errorf("the load gives pad A %v, pad D %v, %d loops: want none, one, one", deck.HotCues[0], deck.HotCues[3], loops)
	}
	if !hookFill(t, mount, s.LibraryUUID, note, p, rbstate.Rules) {
		t.Fatal("not filled")
	}
	rules8Edit(t, mount, note.EngineID, 1, 1000, 1700001000)
	passNow(t, mount)
	for file, got := range rekordboxCues(t, mount, onePath) {
		want := map[string]string{"DAT": "[0:1700-2700 2:1051-0]", "EXT": "[0:1700-2700 2:1051-0 4:900-0]", "OneLibrary": "[0:1700-2700 2:1051-0 4:900-0]"}[file]
		if fmt.Sprint(got) != want {
			t.Errorf("%s has %v, want %s", file, got, want)
		}
	}
	if res := mountNow(t, mount, MountOptions{OnDemand: true}); !res.Bypassed {
		t.Errorf("the next insert is not the quick one: %+v", res)
	}
}

func viewOf(t *testing.T, mount string) *View {
	t.Helper()
	r, err := compat.NewResolver(mount)
	if err != nil {
		t.Fatal(err)
	}
	files, err := FindSources(r, mount)
	if err != nil {
		t.Fatal(err)
	}
	libs, _, err := ReadSources(t.Context(), r, mount, files, newKeyCache())
	if err != nil {
		t.Fatal(err)
	}
	view, err := BuildView(libs, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return view
}
