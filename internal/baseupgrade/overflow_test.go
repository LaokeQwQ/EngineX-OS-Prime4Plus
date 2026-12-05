package baseupgrade

import (
	"encoding/binary"
	"testing"
)

func TestParseGNUBuildIDNote32BitOverflow(t *testing.T) {
	// Crafted PT_NOTE with namesz/descsz = 0xfffffffc that wraps to 0 on 32-bit int alignment.
	var bad [24]byte
	binary.LittleEndian.PutUint32(bad[0:4], 0xfffffffc)
	binary.LittleEndian.PutUint32(bad[4:8], 0xfffffffc)
	binary.LittleEndian.PutUint32(bad[8:12], 3)
	if got := parseGNUBuildIDNote(bad[:], binary.LittleEndian); got != "" {
		t.Fatalf("expected empty build id on crafted overflow note, got %q", got)
	}

	// Second crafted case: namesz = 0x7ffffffd (wraps negative on 32-bit signed int).
	binary.LittleEndian.PutUint32(bad[0:4], 0x7ffffffd)
	binary.LittleEndian.PutUint32(bad[4:8], 4)
	if got := parseGNUBuildIDNote(bad[:], binary.LittleEndian); got != "" {
		t.Fatalf("expected empty build id on crafted large namesz, got %q", got)
	}
}
