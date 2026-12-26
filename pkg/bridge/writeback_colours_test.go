package bridge

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// cueColours is the colour numbers of the track's cues in the OneLibrary, by pad (0: memory cues and loops), and the .EXT's.
func cueColours(t *testing.T, mount, onePath string) (one, ext map[uint32]string) {
	t.Helper()
	db, err := sql.Open("sqlite", onePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT kind, colorTableIndex FROM cue WHERE content_id=1")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	one, ext = map[uint32]string{}, map[uint32]string{}
	for rows.Next() {
		var pad, colour uint32
		if err := rows.Scan(&pad, &colour); err != nil {
			t.Fatal(err)
		}
		one[pad] = fmt.Sprint(colour)
	}
	for _, c := range readSingleANLZCues(t, mount, issue381ANLZRel(1, "EXT")) {
		ext[c.HotCue] = fmt.Sprintf("%d %x", c.ColorCode, c.Color)
	}
	return one, ext
}

// The DJ loads a track and sets a hot cue at once, before a pass has seen the filled row. The colours of the other cues are
// rekordbox's: one without a colour stays without.
func TestColoursOfOtherCuesStayWhenACueIsSet(t *testing.T) {
	cues := []rekordbox.Cue{
		{HotCue: 1, TimeMS: 500, Name: "Plain"},
		{HotCue: 2, TimeMS: 700},
		{HotCue: 3, TimeMS: 900, Name: "Blue", Color: [4]byte{255, 0x30, 0x5a, 0xff}, ColorCode: 1},
		{HotCue: 5, TimeMS: 1100, EndMS: 1350, Loop: true, Name: "Roll"},
		{TimeMS: 1500, EndMS: 2500, Loop: true, Name: "Break"},
	}
	for _, between := range []bool{false, true} {
		t.Run(fmt.Sprintf("a pass between the load and the edit %v", between), func(t *testing.T) {
			mount, onePath, note := owedOneStick(t, "lame", cues)
			s := snapshot(t, mount)
			if !hookFill(t, mount, s.LibraryUUID, note, onDemandPerf(t, mount, s.LibraryUUID, note), 9) {
				t.Fatal("not filled")
			}
			one, ext := cueColours(t, mount, onePath)
			if between { // Engine stores the row it loaded
				db := openStickDB(t, mount)
				if _, err := db.Exec("UPDATE Track SET lastEditTime=1700000900 WHERE id=?", note.EngineID); err != nil {
					t.Fatal(err)
				}
				db.Close()
				passNow(t, mount)
			}
			rules8Edit(t, mount, note.EngineID, 3, 1000, 1700001000)
			passNow(t, mount)
			oneNow, extNow := cueColours(t, mount, onePath)
			if len(oneNow) != len(one)+1 {
				t.Errorf("the OneLibrary has cues on %d pads, had %d and the DJ set one", len(oneNow), len(one))
			}
			for pad, had := range one {
				if oneNow[pad] != had {
					t.Errorf("OneLibrary pad %d: colour %s, had %s", pad, oneNow[pad], had)
				}
			}
			for pad, had := range ext {
				if extNow[pad] != had {
					t.Errorf(".EXT pad %d: colour %s, had %s", pad, extNow[pad], had)
				}
			}
		})
	}
}
