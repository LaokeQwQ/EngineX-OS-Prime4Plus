package prolink

import (
	"encoding/binary"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestBuildPDBUsesRekordboxEntryHeaders(t *testing.T) {
	pdb, err := buildPDB([]rekordbox.Track{{
		ID: 1, Path: "/Music/one.wav", Title: "One", Artist: "Artist", BPM: 120, Duration: 60,
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var foundTrack, foundArtist bool
	for off := 4096; off+4096 <= len(pdb); off += 4096 {
		typ := binary.LittleEndian.Uint32(pdb[off+8:])
		if pdb[off+27] == 0x64 {
			continue
		}
		if typ == 0 && binary.LittleEndian.Uint16(pdb[off+24:]) > 0 {
			foundTrack = binary.LittleEndian.Uint16(pdb[off+40:]) == 0x24
		}
		if typ == 2 && binary.LittleEndian.Uint16(pdb[off+24:]) > 0 {
			foundArtist = binary.LittleEndian.Uint16(pdb[off+40:]) == 0x60 || binary.LittleEndian.Uint16(pdb[off+40:]) == 0x64
		}
	}
	if !foundTrack || !foundArtist {
		t.Fatalf("PDB rows lack rekordbox entry headers: track=%v artist=%v", foundTrack, foundArtist)
	}
}

// A rekordbox stick's stars go into Engine's library (enginedb.EngineRating) and out of it to a CDJ again: the same number of them.
func TestStarsGoToEngineAndBack(t *testing.T) {
	for stars := range 6 {
		if got := engineStars(int64(enginedb.EngineRating(stars))); got != stars {
			t.Errorf("%d stars are %d in Engine and %d on a CDJ", stars, enginedb.EngineRating(stars), got)
		}
	}
	for rating, want := range map[int64]int{0: 0, 1: 1, 5: 5, 9: 0, 10: 1, 20: 1, 29: 1, 30: 2, 50: 3, 69: 3, 70: 4, 89: 4, 90: 5, 100: 5, 101: 5, 1000: 5, -20: 0} {
		if got := engineStars(rating); got != want {
			t.Errorf("a rating of %d: %d stars, want %d", rating, got, want)
		}
	}
}
