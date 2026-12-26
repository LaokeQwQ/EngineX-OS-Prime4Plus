package rekordbox_test

import (
	"bytes"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// #579: a list of a player's stick is sorted by the day each track was added.
func TestParsePDBReadsTheDateATrackWasAdded(t *testing.T) {
	raw := testfixture.SortPDB([]testfixture.SortTrack{
		{Title: "One", Added: "2025-06-10", Genre: "House", Comment: "warm up", Year: 2001, Artist: "A", Album: "B", Label: "L"},
		{Title: "Two"},
	})
	l, err := rekordbox.ParsePDB(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(l.Tracks) != 2 || len(l.Playlists) != 1 || len(l.Playlists[0].Tracks) != 2 {
		t.Fatalf("%v %+v", err, l)
	}
	one, two := l.Tracks[0], l.Tracks[1]
	if one.DateAdded != "2025-06-10" || one.Genre != "House" || one.Comment != "warm up" || one.Year != 2001 || one.Artist != "A" || one.Album != "B" || one.Label != "L" || two.DateAdded != "" {
		t.Fatalf("%+v %+v", one, two)
	}
	// The fingerprint of a track is what it was: a stick imported before is not imported again.
	with, without := one, one
	without.DateAdded = ""
	if rekordbox.RecordHash(with) != rekordbox.RecordHash(without) {
		t.Fatal("the date added changed the record's fingerprint")
	}
}
