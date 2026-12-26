package webui

// Fallbacks for what a rekordbox computer answers over dbserver (#434).
//
// A rekordbox 7.3 computer was reported (#434) to give a deck its grid but no cues and no
// overview, so a Prime deck analysed the track again for several seconds. The likely causes,
// not seen against a live 7.3 (none was at hand): 0x2c04 (one ANLZ tag) answers status 50 for
// the waveform tags, or 0x2b04 (the coloured cue list) answers empty, with padding, or with a
// slot Engine does not have. The requests a CDJ makes answer where those do not: 0x2904 is the
// scrolling waveform, 0x2004 the preview and 0x2104 the plain cue list (beat-link's
// WaveformDetail, WaveformPreview and CueList; Deep Symmetry's dysentery documents the
// layouts). They are asked only when the better answer is missing, so a rekordbox that answers
// as before sees the same requests as before, and fewer.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"math"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// rbxWaveTags are the waveform tags 0x2c04 can hand out, best first: Engine's overview takes
// the best one it is given, so a lower tag is asked only when a better one has not answered.
var rbxWaveTags = [][2]string{{"PWV7", "2EX"}, {"PWV5", "EXT"}, {"PWV4", "EXT"}, {"PWV3", "EXT"}, {"PWAV", "DAT"}}

// rbxWaveHasData reports whether w draws anything. rekordbox answers a track it has not analysed
// with a waveform of zeros, which is no waveform: a deck given it would show a flat overview
// and never analyse the track itself. A PWAV or PWV3 entry is a height in its low five bits
// (the whiteness above it does not make a column); PWV4, PWV5 and PWV7 entries are colour or
// band heights, silent only when every byte is zero.
func rbxWaveHasData(w rekordbox.Waveform) bool {
	switch w.Tag {
	case "PWAV", "PWV3":
		return rbxWaveHeights(w.Data)
	}
	return !rbxPadding(w.Data)
}

// rbxHasWave reports whether a holds a waveform Engine's overview can be made from.
func rbxHasWave(a *rekordbox.Analysis) bool {
	for _, w := range a.Waveforms {
		if rbxWaveHasData(w) {
			return true
		}
	}
	return false
}

// rbxFallbackWaveform asks the waveform requests of a CDJ's dbserver session: the scrolling
// waveform (0x2904) first, as it has the finer overview, then the preview (0x2004). err is a
// request that failed, as opposed to one rekordbox answered with nothing.
func rbxFallbackWaveform(link rbxLink, id uint32) (rekordbox.Waveform, bool, error) {
	var failed error
	if l, ok := link.(interface{ WaveformDetail(uint32) ([]byte, error) }); ok {
		b, err := l.WaveformDetail(id)
		if err != nil {
			failed = err
		} else if w, ok := rbxDetailWaveform(b); ok {
			return w, true, nil
		}
	}
	if l, ok := link.(interface{ WaveformPreview(uint32) ([]byte, error) }); ok {
		b, err := l.WaveformPreview(id)
		if err != nil {
			failed = err
		} else if w, ok := rbxPreviewWaveform(b); ok {
			return w, true, nil
		}
	}
	return rekordbox.Waveform{}, false, failed
}

// rbxWaveHeights reports whether any entry of a one-byte-per-entry waveform has a height: a
// waveform of zeros is what a track rekordbox has not analysed answers with, not a waveform.
func rbxWaveHeights(b []byte) bool {
	for _, v := range b {
		if v&0x1f != 0 {
			return true
		}
	}
	return false
}

// rbxSectionWaveform reads a reply that is an ANLZ section itself (PWAV, PWV3, PWV4, PWV5 or
// PWV7 with its own header), as 0x2c04 gives them, instead of the bare entries.
func rbxSectionWaveform(b []byte) (rekordbox.Waveform, bool) {
	if len(b) < 24 {
		return rekordbox.Waveform{}, false
	}
	switch string(b[:4]) {
	case "PWAV", "PWV3", "PWV4", "PWV5", "PWV7":
	default:
		return rekordbox.Waveform{}, false
	}
	own := uint64(binary.BigEndian.Uint32(b[8:]))
	if own < 12 || own > uint64(len(b)) {
		return rekordbox.Waveform{}, false
	}
	file := make([]byte, 12, 12+own)
	copy(file, "PMAI")
	binary.BigEndian.PutUint32(file[4:], 12)
	file = append(file, b[:own]...)
	binary.BigEndian.PutUint32(file[8:], uint32(len(file)))
	a, err := rekordbox.ParseAnalysis(file)
	if err != nil || len(a.Waveforms) != 1 || !rbxWaveHasData(a.Waveforms[0]) {
		return rekordbox.Waveform{}, false
	}
	return a.Waveforms[0], true
}

// rbxDetailJunk is how many bytes a dbserver 0x2904 reply puts before the waveform entries
// (beat-link's WaveformDetail.LEADING_DBSERVER_JUNK_BYTES): an analysis file read directly has
// none. Reading them as heights shifts the whole waveform and lifts its first column.
const rbxDetailJunk = 19

// rbxDetailWaveform reads 0x2904: after rbxDetailJunk bytes, one byte per half frame (150 a
// second), the height in the low five bits and the whiteness in the top three, which is PWV3
// of an analysis file. A reply that is an analysis section itself is read as one.
func rbxDetailWaveform(b []byte) (rekordbox.Waveform, bool) {
	if w, ok := rbxSectionWaveform(b); ok {
		return w, true
	}
	if len(b) < rbxDetailJunk+150 {
		return rekordbox.Waveform{}, false
	}
	entries := b[rbxDetailJunk:]
	if !rbxWaveHeights(entries) {
		return rekordbox.Waveform{}, false
	}
	return rekordbox.Waveform{Tag: "PWV3", EntryBytes: 1, Data: bytes.Clone(entries)}, true
}

// rbxPreviewWaveform reads 0x2004. A player's reply is 900 bytes: 400 columns of two bytes (the
// height 0 to 31 in the first, the whiteness 0 to 7 in the second: beat-link's WaveformPreview
// segmentHeight and segmentColor) and 100 bytes of the compact preview. A column is packed as
// PWAV of an analysis file has it, the height in the low five bits and the whiteness above, so
// that only the height decides whether a column is there. A bare 400-byte PWAV and the
// 1200-column colour preview (PWV4, six bytes) are read too.
func rbxPreviewWaveform(b []byte) (rekordbox.Waveform, bool) {
	if w, ok := rbxSectionWaveform(b); ok {
		return w, true
	}
	var cols []byte
	switch len(b) {
	case 900, 800:
		cols = make([]byte, 400)
		for i := range cols {
			cols[i] = b[2*i]&0x1f | (b[2*i+1]&0x07)<<5
		}
	case 400:
		cols = bytes.Clone(b)
	case 1200 * 6:
		if rbxPadding(b) {
			return rekordbox.Waveform{}, false
		}
		return rekordbox.Waveform{Tag: "PWV4", EntryBytes: 6, Data: bytes.Clone(b)}, true
	default:
		return rekordbox.Waveform{}, false
	}
	if !rbxWaveHeights(cols) {
		return rekordbox.Waveform{}, false
	}
	return rekordbox.Waveform{Tag: "PWAV", EntryBytes: 1, Data: cols}, true
}

// rbxReadCues reads the track's cues the way a CDJ is told them: the coloured list (0x2b04)
// first, then the plain one (0x2104) when it has none. ok is false while the lists do not
// settle it; a valid answer with no cue in it is a track without cues, and says so (its hash
// is the fingerprint of the answer, so a cue set later is noticed).
//
// An empty coloured list is not enough to say the track has no cues: rekordbox 7.3 answers it
// empty for tracks that have some. Where the plain list can be asked it must answer validly
// too; if it fails (a dropped session, a cut reply) nothing is known, so the refresh at a load
// leaves the cues it has instead of replacing them with none.
func rbxReadCues(link rbxLink, id uint32) (cues []rekordbox.Cue, hash [sha256.Size]byte, ok bool) {
	extEmpty := false
	if l, can := link.(interface{ CuesExtended(uint32) ([]byte, error) }); can {
		if b, err := l.CuesExtended(id); err == nil {
			if got, valid := rbxParseCueList(b); valid {
				if len(got) > 0 {
					return got, sha256.Sum256(b), true
				}
				extEmpty, hash = true, sha256.Sum256(b)
			}
		}
	}
	l, can := link.(interface{ Cues(uint32) ([]byte, error) })
	if !can {
		return nil, hash, extEmpty
	}
	b, err := l.Cues(id)
	if err != nil {
		return nil, [sha256.Size]byte{}, false
	}
	got, valid := rbxParseLegacyCueList(b)
	switch {
	case !valid:
		return nil, [sha256.Size]byte{}, false
	case len(got) > 0:
		return got, sha256.Sum256(b), true
	case extEmpty:
		return nil, hash, true
	}
	return nil, sha256.Sum256(b), true
}

// rbxHalfFrameMS is a position of 0x2104 in half frames (150 a second) in milliseconds. ok is
// false for one that does not fit a 32-bit millisecond count (about 49 days, far beyond any
// track): wrapping it would put a cue at a time nobody set.
func rbxHalfFrameMS(h uint32) (ms uint32, ok bool) {
	v := (uint64(h)*100 + 7) / 15
	if v > math.MaxUint32 {
		return 0, false
	}
	return uint32(v), true
}

// rbxParseLegacyCueList reads 0x2104's cues: entries of 36 bytes with the loop flag at 0,
// the cue flag at 1 and the hot cue (0 a memory cue, 1 to 8 A to H) at 2; position and loop
// end are little-endian half frames at 12 and 16 (beat-link's CueList). An entry with neither
// flag nor hot cue is an empty slot. valid is false for bytes that are not whole entries,
// unless they are padding.
func rbxParseLegacyCueList(b []byte) (cues []rekordbox.Cue, valid bool) {
	const size = 36
	whole := len(b) / size * size
	for off := 0; off < whole; off += size {
		e := b[off : off+size]
		hot := uint32(e[2])
		if e[1] == 0 && hot == 0 || hot > 8 {
			continue
		}
		start := binary.LittleEndian.Uint32(e[12:])
		if start == 0xffffffff {
			continue
		}
		startMS, inRange := rbxHalfFrameMS(start)
		if !inRange {
			continue
		}
		c := rekordbox.Cue{HotCue: hot, TimeMS: startMS}
		if e[0] != 0 {
			end := binary.LittleEndian.Uint32(e[16:])
			if end == 0xffffffff || end < start {
				continue
			}
			if c.EndMS, inRange = rbxHalfFrameMS(end); !inRange {
				continue
			}
			c.Loop = true
		}
		cues = append(cues, c)
	}
	return cues, rbxPadding(b[whole:])
}

// rbxPadding reports whether b is nothing but zero bytes: how rekordbox pads a reply.
func rbxPadding(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}
