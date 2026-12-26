package enginedb

import (
	"fmt"
	"testing"
)

// Missing tracks were matched one by one through every tier, and the loose tiers ignore the size:
// a missing "01.mp3" took the file of another album's "01.mp3" before that track's turn, and its
// cues and grid then sat on another song (#74).
func TestRelocateDoesNotGiveAFileToTheWrongNamesake(t *testing.T) {
	missing := []missingTrack{
		{id: 1, path: "../Old/X/01.mp3", name: "01.mp3", bytes: 100},
		{id: 2, path: "../Old/Y/01.mp3", name: "01.mp3", bytes: 200},
	}
	show := func(moves []Move) string {
		s := ""
		for _, m := range moves {
			s += fmt.Sprintf("%d:%s:%d ", m.ID, m.NewPath, m.Tier)
		}
		return s
	}
	for _, c := range []struct {
		name  string
		files []driveFile
		want  string
	}{
		{"the size names the owner", []driveFile{{"New/01.mp3", 200}}, "2:../New/01.mp3:1 "},
		{"neither size fits", []driveFile{{"New/01.mp3", 300}}, ""},
		{"neither size fits, other case", []driveFile{{"New/01.MP3", 300}}, ""},
		{"both found", []driveFile{{"New/A/01.mp3", 100}, {"New/B/01.mp3", 200}}, "1:../New/A/01.mp3:1 2:../New/B/01.mp3:1 "},
	} {
		if got := show(match(missing, c.files, map[string]bool{})); got != c.want {
			t.Errorf("%s: moves %q, want %q", c.name, got, c.want)
		}
	}
	// One claimant only: a re-tagged file of another size still moves.
	if got := show(match(missing[:1], []driveFile{{"New/01.mp3", 300}}, map[string]bool{})); got != "1:../New/01.mp3:2 " {
		t.Errorf("only claimant: moves %q", got)
	}
	// A closer name beats a looser one.
	two := []missingTrack{
		{id: 1, path: "../Old/01 - Song.mp3", name: "01 - Song.mp3"},
		{id: 2, path: "../Old/song.mp3", name: "song.mp3"},
	}
	if got := show(match(two, []driveFile{{"New/Song.mp3", 5}}, map[string]bool{})); got != "2:../New/Song.mp3:2 " {
		t.Errorf("closer name: moves %q", got)
	}
}
