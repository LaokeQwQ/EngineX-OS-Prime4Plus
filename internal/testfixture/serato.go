package testfixture

// Synthetic Serato data for the #591 tests: the objects of the "Serato Markers2" and "Serato
// Markers_" frames and MP3 files that carry them. Built from the published format descriptions and
// laid out as Serato lays them out (lines of 72 letters, room up to 470 bytes, five cue entries and
// nine loop entries in the old tag); no file written by Serato is part of the repository.

import (
	"encoding/base64"
	"encoding/binary"
)

// SeratoCue is a hot cue (number from 0); SeratoLoop a saved loop.
type SeratoCue struct {
	Slot int
	MS   uint32
	RGB  uint32
	Name string
}

type SeratoLoop struct {
	Slot       int
	Start, End uint32
	RGB        uint32
	Name       string
	Locked     bool
}

// SeratoEntry is one named entry of Markers2.
func SeratoEntry(kind string, p []byte) []byte {
	b := append([]byte(kind), 0)
	b = binary.BigEndian.AppendUint32(b, uint32(len(p)))
	return append(b, p...)
}

// Entry encodes the cue as a CUE entry.
func (c SeratoCue) Entry() []byte {
	p := []byte{0, byte(c.Slot)}
	p = binary.BigEndian.AppendUint32(p, c.MS)
	p = append(p, 0, byte(c.RGB>>16), byte(c.RGB>>8), byte(c.RGB), 0, 0)
	return SeratoEntry("CUE", append(append(p, c.Name...), 0))
}

// Entry encodes the loop as a LOOP entry.
func (l SeratoLoop) Entry() []byte {
	p := []byte{0, byte(l.Slot)}
	p = binary.BigEndian.AppendUint32(p, l.Start)
	p = binary.BigEndian.AppendUint32(p, l.End)
	locked := byte(0)
	if l.Locked {
		locked = 1
	}
	p = append(p, 0xff, 0xff, 0xff, 0xff, 0, byte(l.RGB>>16), byte(l.RGB>>8), byte(l.RGB), 0, locked)
	return SeratoEntry("LOOP", append(append(p, l.Name...), 0))
}

// SeratoEntries is the content of Markers2 as Serato writes it: the track colour, the cues, the
// loops, the beat grid lock.
func SeratoEntries(cues []SeratoCue, loops []SeratoLoop) [][]byte {
	out := [][]byte{SeratoEntry("COLOR", []byte{0, 0xff, 0xff, 0xff})}
	for _, c := range cues {
		out = append(out, c.Entry())
	}
	for _, l := range loops {
		out = append(out, l.Entry())
	}
	return append(out, SeratoEntry("BPMLOCK", []byte{0}))
}

// SeratoMarkers2 is the object of the Markers2 frame holding entries.
func SeratoMarkers2(entries ...[]byte) []byte {
	inner := []byte{1, 1}
	for _, e := range entries {
		inner = append(inner, e...)
	}
	inner = append(inner, 0)
	text := base64.RawStdEncoding.EncodeToString(inner)
	out := []byte{1, 1}
	for len(text) > 72 {
		out = append(append(out, text[:72]...), '\n')
		text = text[72:]
	}
	out = append(out, text...)
	if len(out) < 470 {
		out = append(out, make([]byte, 470-len(out))...)
	}
	return append(out, 0)
}

func serato32(v uint32) []byte {
	return []byte{byte(v >> 21 & 0x7f), byte(v >> 14 & 0x7f), byte(v >> 7 & 0x7f), byte(v & 0x7f)}
}

// SeratoMarkers is the object of the old Markers_ frame: five cue entries, nine loop entries, the
// track colour. A number that is not given is an empty entry. Cues beyond five and loops beyond
// nine have no entry, as in Serato.
func SeratoMarkers(cues []SeratoCue, loops []SeratoLoop) []byte {
	unset := []byte{0x7f, 0x7f, 0x7f, 0x7f, 0x7f}
	middle := []byte{0, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f}
	out := []byte{2, 5, 0, 0, 0, 14}
	for i := range 14 {
		e := append(append(append([]byte{}, unset...), unset...), middle...)
		e = append(e, 0, 0, 0, 0)
		kind, locked := byte(0), byte(0)
		if i >= 5 {
			kind = 3
		}
		for _, c := range cues {
			if i < 5 && c.Slot == i {
				e = append(append(append(append([]byte{0}, serato32(c.MS)...), unset...), middle...), serato32(c.RGB)...)
				kind = 1
			}
		}
		for _, l := range loops {
			if i >= 5 && l.Slot == i-5 {
				e = append(append(append(append(append([]byte{0}, serato32(l.Start)...), 0), serato32(l.End)...), middle...), serato32(l.RGB)...)
				if l.Locked {
					locked = 1
				}
			}
		}
		out = append(out, append(e, kind, locked)...)
	}
	return append(out, serato32(0xffffff)...)
}

// GEOBFrame is a General Encapsulated Object as Serato writes it: Latin-1, no file name.
func GEOBFrame(description string, data []byte) ID3Frame {
	b := append([]byte{0}, "application/octet-stream\x00\x00"...)
	b = append(append(b, description...), 0)
	return ID3Frame{ID: "GEOB", Content: append(b, data...)}
}

// SeratoFrames are the two marker frames; a nil object gives none.
func SeratoFrames(markers2, markers []byte) []ID3Frame {
	var fs []ID3Frame
	if markers != nil {
		fs = append(fs, GEOBFrame("Serato Markers_", markers))
	}
	if markers2 != nil {
		fs = append(fs, GEOBFrame("Serato Markers2", markers2))
	}
	return fs
}

// SeratoMP3 is a complete MP3 file: an ID3v2.4 tag with a title, the given frames, then
// MP3Stream44k.
func SeratoMP3(frames []ID3Frame, audioFrames, delay int) []byte {
	fs := append([]ID3Frame{{ID: "TIT2", Content: append([]byte{0}, "Sample"...)}}, frames...)
	return append(ID3Tag(4, fs...), MP3Stream44k(audioFrames, delay)...)
}

// SeratoSample is a tag as the issue describes a track: hot cues on pads A, C and H (one at 0, one
// named in three scripts, one without a name), two saved loops, one of them locked.
func SeratoSample() ([]SeratoCue, []SeratoLoop) {
	cues := []SeratoCue{
		{Slot: 0, MS: 0, RGB: 0xcc0000, Name: "Intro Ü"},
		{Slot: 2, MS: 30732, RGB: 0xcccc00, Name: "Drop 中文 🎧"},
		{Slot: 7, MS: 230436, RGB: 0x0000cc},
	}
	loops := []SeratoLoop{
		{Slot: 0, Start: 64000, End: 72000, RGB: 0x27aae1, Name: "Break"},
		{Slot: 3, Start: 128000, End: 135680, RGB: 0x27aae1, Locked: true},
	}
	return cues, loops
}

// SeratoSampleMP3 carries SeratoSample in both tags, as Serato does.
func SeratoSampleMP3() []byte {
	cues, loops := SeratoSample()
	return SeratoMP3(SeratoFrames(SeratoMarkers2(SeratoEntries(cues, loops)...), SeratoMarkers(cues, loops)), 40, 576)
}
