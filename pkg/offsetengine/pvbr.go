package offsetengine

import (
	"encoding/binary"
	"errors"
)

// PVBR is rekordbox's MP3 seek index (.DAT): 400 byte offsets and the total sample count rekordbox counted.
// dj-usb-tkit (docs/WAVEFORMS.md, checked against four rekordbox exports) reports total = counted frames × 1152,
// with the Xing/Info frame counted for LAME/iTunes extensions and not for Lavc/Lavf/mixed-case Lame ones.
type PVBR struct {
	Total uint32
}

// ParsePVBR finds the PVBR section in an ANLZ .DAT file's bytes.
func ParsePVBR(dat []byte) (PVBR, error) {
	if len(dat) < 12 || string(dat[:4]) != "PMAI" {
		return PVBR{}, errors.New("offsetengine: not an ANLZ file")
	}
	pos := int(binary.BigEndian.Uint32(dat[4:8]))
	for n := 0; pos+12 <= len(dat) && n < 64; n++ {
		tag := string(dat[pos : pos+4])
		lh := int(binary.BigEndian.Uint32(dat[pos+4 : pos+8]))
		lt := int(binary.BigEndian.Uint32(dat[pos+8 : pos+12]))
		if lt < 12 || lh < 12 || lh > lt || pos+lt > len(dat) {
			break
		}
		if tag == "PVBR" {
			body := dat[pos+lh : pos+lt]
			if len(body) < 401*4 {
				return PVBR{}, errors.New("offsetengine: short PVBR")
			}
			return PVBR{Total: binary.BigEndian.Uint32(body[400*4 : 401*4])}, nil
		}
		pos += lt
	}
	return PVBR{}, errors.New("offsetengine: no PVBR")
}

// TagFrameCounted says whether rekordbox counted f's tag frame in its seek index: true or false, and ok=false
// when the total does not fit either reading (or f has no tag frame or no frame count).
// audioFrames is the number of audio frames after the tag frame (the Xing frame count, or a frame scan).
func (p PVBR) TagFrameCounted(f Facts, audioFrames uint64) (counted, ok bool) {
	if f.F == 0 || audioFrames == 0 || p.Total == 0 {
		return false, false
	}
	switch uint64(p.Total) {
	case audioFrames * uint64(f.F):
		return false, true
	case (audioFrames + 1) * uint64(f.F):
		return true, true
	}
	return false, false
}
