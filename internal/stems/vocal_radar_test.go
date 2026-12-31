package stems

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testsongs"
)

// An older receiver must accept a computer's new file without knowing the hint,
// while still enforcing the original packet layout and marks.
func TestSongRadarPadding(t *testing.T) {
	be := binary.BigEndian
	plain := testsongs.Stems(2000, 8000)
	moov := 36 + int(be.Uint32(plain[36:]))
	payload := append([]byte{0, 100}, "EXVR0001"...)
	payload = be.AppendUint32(payload, 250)
	payload = be.AppendUint32(payload, 2)
	sum := crc32.NewIEEE()
	sum.Write(plain[44:76])
	sum.Write(plain[moov-32 : moov])
	sum.Write(be.AppendUint32(nil, uint32(moov-44)))
	sum.Write(payload)
	padded := be.AppendUint32(bytes.Clone(plain), uint32(12+len(payload)))
	padded = append(padded, "free"...)
	padded = append(padded, payload...)
	padded = be.AppendUint32(padded, sum.Sum32())
	be.PutUint32(padded[moov:], uint32(len(padded)-moov))
	for _, file := range [][]byte{plain, padded} {
		var recv songFile
		for len(file) > 0 {
			n := min(31, len(file))
			if _, err := recv.Write(file[:n]); err != nil {
				t.Fatal(err)
			}
			file = file[n:]
		}
		if ms, rate, err := recv.finish(); err != nil || ms != 250 || rate != 8000 {
			t.Fatalf("duration=%d rate=%d err=%v", ms, rate, err)
		}
	}
	padded[44] = 'X'
	var bad songFile
	_, _ = bad.Write(padded)
	if _, _, err := bad.finish(); err == nil {
		t.Fatal("accepted a damaged packet")
	}
}
