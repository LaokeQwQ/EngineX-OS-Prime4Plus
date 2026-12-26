package bridge

import (
	"fmt"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// A loop or cue rekordbox has past the file's last sample (an end loop rounded up by a millisecond, or a file cut since) made
// the deck's row unreadable to write-back, so no hot cue the DJ set or deleted on that track reached rekordbox's files.
func TestCueEditsOfATrackWithCuesPastItsEndReachTheStick(t *testing.T) {
	for _, tc := range []struct {
		name string
		past rekordbox.Cue
		want string
	}{
		// testfixture.WAV is 2 s long.
		{"a loop 1 ms past the end", rekordbox.Cue{Loop: true, TimeMS: 1500, EndMS: 2001, Name: "Outro"}, "0:1500-2001"},
		{"a loop set near the end", rekordbox.Cue{Loop: true, TimeMS: 1900, EndMS: 3900, Name: "4 beats"}, "0:1900-3900"},
		{"a hot cue at the padded end", rekordbox.Cue{HotCue: 3, TimeMS: 2040, Name: "Last"}, "3:2040-0"},
		{"a memory cue at the padded end", rekordbox.Cue{TimeMS: 2040}, "0:2040-0"},
		{"a hot loop past the end", rekordbox.Cue{HotCue: 3, Loop: true, TimeMS: 1500, EndMS: 2050, Name: "Out"}, "3:1500-2050"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mount, _ := issue381Stick(t, 1, false, time.Unix(1700000000, 0))
			issue381WriteTrackANLZ(t, mount, 1, []rekordbox.Cue{rules8A, tc.past}, time.Unix(1700000000, 0))
			mountNow(t, mount, MountOptions{OnDemand: true})
			s := snapshot(t, mount)
			tr := trackOf(t, s, issue381TrackRel(1))
			if !hookFill(t, mount, s.LibraryUUID, tr, onDemandPerf(t, mount, s.LibraryUUID, tr), rbstate.Rules) {
				t.Fatal("the load filled nothing")
			}
			has := func(ext string) string {
				var out []string
				for _, c := range sortedCues(readSingleANLZCues(t, mount, issue381ANLZRel(1, ext))) {
					out = append(out, fmt.Sprintf("%d:%d-%d", c.HotCue, c.TimeMS, c.EndMS*b2u(c.Loop)))
				}
				return fmt.Sprint(out)
			}
			before := has("EXT")
			passNow(t, mount)
			if got := has("EXT"); got != before {
				t.Fatalf("a pass without an edit changed rekordbox's cues: %s, were %s", got, before)
			}
			rules8Edit(t, mount, tr.EngineID, 1, 1000, 1700001001) // the DJ sets pad B
			passNow(t, mount)
			deletePad(t, mount, tr.EngineID, 0) // and deletes pad A
			passNow(t, mount)
			want := fmt.Sprint(map[bool][]string{true: {tc.want, "2:1000-0"}, false: {"2:1000-0", tc.want}}[tc.past.HotCue < 2])
			for _, ext := range []string{"DAT", "EXT"} {
				if got := has(ext); got != want {
					t.Errorf("%s has %s, want %s", ext, got, want)
				}
			}
		})
	}
}
