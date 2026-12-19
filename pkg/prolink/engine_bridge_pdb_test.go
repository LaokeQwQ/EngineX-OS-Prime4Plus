package prolink

import (
	"encoding/binary"
	"testing"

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
