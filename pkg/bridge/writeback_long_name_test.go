package bridge

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Engine's row keeps 255 bytes of a cue's name. A later edit of any cue of the track wrote that cut back over rekordbox's
// own comment (a hundred Hangul letters became eighty-five).
func TestALongCueCommentIsNotCutByALaterEdit(t *testing.T) {
	long := strings.Repeat("드롭 여기 ", 20) + "끝" // 283 bytes
	mount, _ := issue381Stick(t, 1, false, time.Unix(1700000000, 0))
	a := rules8A
	a.Name, a.Extended = long, true
	issue381WriteTrackANLZ(t, mount, 1, []rekordbox.Cue{a, {Loop: true, TimeMS: 1500, EndMS: 1900, Name: long}}, time.Unix(1700000000, 0))
	mountNow(t, mount, MountOptions{OnDemand: true})
	s := snapshot(t, mount)
	tr := trackOf(t, s, issue381TrackRel(1))
	if !hookFill(t, mount, s.LibraryUUID, tr, onDemandPerf(t, mount, s.LibraryUUID, tr), rbstate.Rules) {
		t.Fatal("the load filled nothing")
	}
	names := func() (out []string) {
		for _, c := range sortedCues(readSingleANLZCues(t, mount, issue381ANLZRel(1, "EXT"))) {
			out = append(out, c.Name)
		}
		slices.Sort(out)
		return out
	}
	passNow(t, mount)
	rules8Edit(t, mount, tr.EngineID, 1, 1000, 1700001001) // the DJ sets pad B
	passNow(t, mount)
	if got, want := names(), []string{"DeckB", long, long}; !slices.Equal(got, want) {
		t.Fatalf("after setting pad B: %q, want %q", got, want)
	}
	// A comment the DJ changes on the deck is the DJ's.
	rules8Edit(t, mount, tr.EngineID, 0, 500, 1700001002)
	passNow(t, mount)
	if got, want := names(), []string{"DeckA", "DeckB", long}; !slices.Equal(got, want) {
		t.Fatalf("after renaming pad A on the deck: %q, want %q", got, want)
	}
}
