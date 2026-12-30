// Package serato reads the hot cues and saved loops Serato DJ keeps in an MP3's ID3v2 tag (#591):
// the GEOB frames "Serato Markers2" and the older "Serato Markers_". It only reads. It never opens a
// file for writing, and every length it meets is bounded before it is used, so a damaged, truncated
// or hostile tag ends in an error, never in a large allocation.
//
// Which tag counts, per slot: Serato DJ takes the old tag where it has one (five hot cues and the
// saved loops), and a slot that tag says is empty is empty, whatever Serato Markers2 still holds.
// Hot cues 6 to 8 and every name exist in Serato Markers2 only. In files Serato wrote itself the two
// agree; they differ after another program rewrote one of them.
//
// Positions are whole milliseconds on Serato's own decoding of the file (pkg/offsetengine).
//
// Implemented from the public format descriptions linked in the issue; no code was taken from them.
package serato

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/pkg/id3tag"
)

const (
	descMarkers2 = "Serato Markers2"
	descMarkers  = "Serato Markers_"

	// MaxFrameBytes: a Serato tag larger than this is not read (Serato itself writes up to ~100 kB).
	MaxFrameBytes = 1 << 20
	maxRead       = 8 << 20 // all GEOB frames of one file together
	maxEntries    = 1024
	maxOld        = 64 // entries of the old tag (Serato writes 14)
	dayMS         = 24 * 3600 * 1000

	// Pads and Loops is what Engine has: eight of each. Serato has the same numbers.
	Slots    = 8
	oldCues  = 5
	oldEntry = 22
)

var (
	// ErrNoTag: the file has no ID3v2 tag, or the tag has neither Serato marker frame.
	ErrNoTag = errors.New("serato: no Serato data in the tag")
	// ErrMalformed: a Serato marker frame or the tag around it cannot be read.
	ErrMalformed = errors.New("serato: Serato data is damaged")
	// ErrTooLarge: a length is beyond the limits above.
	ErrTooLarge = errors.New("serato: Serato data is too large")
)

// Reason keys for what an import leaves out (the Web Console has words for them).
const (
	WhyBadSlot     = "unsupported-slot" // a hot cue or loop number beyond the eight Engine has
	WhyBadPosition = "bad-position"     // a loop that ends at or before its start, or a time beyond a day
	WhyDamaged     = "damaged-entry"    // one entry of a tag cannot be read
	WhyPadTaken    = "pad-taken"        // a second entry with the same number
	WhyRemoved     = "removed-in-serato"
	WhyNoPlace     = "no-place" // Serato Flip: Engine has nothing of the kind
)

// Skip is something of a tag the import leaves out, and why.
type Skip struct {
	What string
	Why  string
}

// Cue is a hot cue; Slot counts from 0 (pad A).
type Cue struct {
	Slot    int
	Name    string
	StartMS uint32
	Color   [3]byte // R, G, B as Serato stores it
}

// Loop is a saved loop; Slot counts from 0 (saved loop slot 1).
type Loop struct {
	Slot           int
	Name           string
	StartMS, EndMS uint32
	Color          [3]byte
	Locked         bool
}

// Plan is what a file asks Engine to hold, before timing correction.
type Plan struct {
	Cues    [Slots]*Cue
	Loops   [Slots]*Loop
	Skipped []Skip
}

// Empty reports whether the plan has no cue and no loop.
func (p Plan) Empty() bool {
	for i := range Slots {
		if p.Cues[i] != nil || p.Loops[i] != nil {
			return false
		}
	}
	return true
}

// Tags is the content of the two marker frames; a frame the file does not have is nil.
type Tags struct{ Markers2, Markers []byte }

// Find reads the Serato marker frames of the ID3v2 tags at the start of r. The first frame of each
// name counts.
func Find(r io.ReaderAt, size int64) (Tags, error) {
	var t Tags
	budget := int64(maxRead)
	have := func() bool { return t.Markers2 != nil || t.Markers != nil }
	err := id3tag.WalkTags(r, size, have, func(f id3tag.Frame) (bool, error) {
		if f.ID != "GEOB" {
			return false, nil
		}
		if f.Stored() > MaxFrameBytes {
			head := make([]byte, 128)
			if ok, err := f.Peek(head); err != nil || !ok {
				return false, err
			}
			if desc, _, ok := geob(head); ok && (desc == descMarkers2 || desc == descMarkers) {
				return false, id3tag.ErrTooLarge
			}
			return false, nil // someone else's large object
		}
		if budget -= f.Stored(); budget < 0 {
			return false, id3tag.ErrTooLarge
		}
		b, err := f.Body(MaxFrameBytes)
		if errors.Is(err, id3tag.ErrUnsupported) {
			return false, nil // compressed or encrypted: Serato writes neither
		}
		if err != nil {
			return false, err
		}
		desc, data, ok := geob(b)
		switch {
		case !ok:
		case desc == descMarkers2 && t.Markers2 == nil:
			t.Markers2 = data
		case desc == descMarkers && t.Markers == nil:
			t.Markers = data
		}
		return t.Markers2 != nil && t.Markers != nil, nil
	})
	switch {
	case errors.Is(err, id3tag.ErrNoTag):
	case errors.Is(err, id3tag.ErrTooLarge):
		return Tags{}, ErrTooLarge
	case errors.Is(err, id3tag.ErrMalformed):
		return Tags{}, fmt.Errorf("%w%s", ErrMalformed, strings.TrimPrefix(err.Error(), id3tag.ErrMalformed.Error()))
	case err != nil:
		return Tags{}, err
	}
	if !have() {
		return t, ErrNoTag
	}
	return t, nil
}

// geob splits the content of a GEOB frame: text encoding, MIME type, file name, content description,
// object.
func geob(b []byte) (desc string, data []byte, ok bool) {
	if len(b) < 1 || b[0] > 3 {
		return "", nil, false
	}
	enc := b[0]
	i := bytes.IndexByte(b[1:], 0) // the MIME type is always Latin-1
	if i < 0 {
		return "", nil, false
	}
	rest := b[1+i+1:]
	if _, rest, ok = text(rest, enc); !ok {
		return "", nil, false
	}
	desc, rest, ok = text(rest, enc)
	return desc, rest, ok
}

// text reads one terminated string in the frame's encoding.
func text(b []byte, enc byte) (string, []byte, bool) {
	if enc == 0 || enc == 3 {
		i := bytes.IndexByte(b, 0)
		if i < 0 {
			return "", nil, false
		}
		return string(b[:i]), b[i+1:], true
	}
	for i := 0; i+1 < len(b); i += 2 {
		if b[i] != 0 || b[i+1] != 0 {
			continue
		}
		s := b[:i]
		var order binary.ByteOrder = binary.BigEndian
		if len(s) >= 2 && s[0] == 0xff && s[1] == 0xfe {
			order, s = binary.LittleEndian, s[2:]
		} else if len(s) >= 2 && s[0] == 0xfe && s[1] == 0xff {
			s = s[2:]
		}
		u := make([]uint16, len(s)/2)
		for k := range u {
			u[k] = order.Uint16(s[2*k:])
		}
		return string(utf16.Decode(u)), b[i+2:], true
	}
	return "", nil, false
}

// Read reads the Serato markers of the MP3 at r and decides which tag counts for every slot. sum is
// what a change of the tags changes: it is what the importer remembers a file by.
func Read(r io.ReaderAt, size int64) (p Plan, sum []byte, err error) {
	t, err := Find(r, size)
	if err != nil {
		return Plan{}, nil, err
	}
	var m2 *Markers2
	var old *Old
	if t.Markers2 != nil {
		if m2, err = ParseMarkers2(t.Markers2); err != nil {
			return Plan{}, nil, err
		}
	}
	if t.Markers != nil {
		if old, err = ParseMarkers(t.Markers); err != nil {
			return Plan{}, nil, err
		}
	}
	sum = binary.BigEndian.AppendUint32(nil, uint32(len(t.Markers2)))
	sum = append(append(sum, t.Markers2...), t.Markers...)
	return Merge(m2, old), sum, nil
}

// Markers2 is what "Serato Markers2" holds, entry by entry.
type Markers2 struct {
	Cues    []Cue
	Loops   []Loop
	Skipped []Skip
}

// ParseMarkers2 reads the object of a "Serato Markers2" frame: 01 01, Base64 text broken into lines,
// zero bytes behind it. The text decodes to 01 01 and a list of named entries. An entry of a name
// this reader does not use is stepped over by its length.
func ParseMarkers2(data []byte) (*Markers2, error) {
	if len(data) > MaxFrameBytes {
		return nil, ErrTooLarge
	}
	if len(data) < 2 || data[0] != 1 || data[1] != 1 {
		return nil, fmt.Errorf("%w: Markers2 header", ErrMalformed)
	}
	body := data[2:]
	if i := bytes.IndexByte(body, 0); i >= 0 {
		body = body[:i]
	}
	text := make([]byte, 0, len(body)+1)
	for _, c := range body {
		if c != '\n' && c != '\r' {
			text = append(text, c)
		}
	}
	text = bytes.TrimRight(text, "=")
	if len(text)%4 == 1 {
		text = append(text, 'A') // Serato's text can be one letter longer than Base64 allows
	}
	d := make([]byte, base64.RawStdEncoding.DecodedLen(len(text)))
	n, err := base64.RawStdEncoding.Decode(d, text)
	if err != nil {
		return nil, fmt.Errorf("%w: Markers2 Base64", ErrMalformed)
	}
	d = d[:n]
	if len(d) < 2 || d[0] != 1 || d[1] != 1 {
		return nil, fmt.Errorf("%w: Markers2 content", ErrMalformed)
	}
	m := &Markers2{}
	d = d[2:]
	for count := 0; len(d) > 0 && d[0] != 0; count++ {
		if count >= maxEntries {
			return nil, ErrTooLarge
		}
		i := bytes.IndexByte(d, 0)
		if i < 0 || i > 32 || len(d)-i-1 < 4 {
			return nil, fmt.Errorf("%w: truncated entry", ErrMalformed)
		}
		kind := string(d[:i])
		size := binary.BigEndian.Uint32(d[i+1:])
		d = d[i+5:]
		if uint64(size) > uint64(len(d)) {
			return nil, fmt.Errorf("%w: entry runs past the tag", ErrMalformed)
		}
		m.entry(kind, d[:size])
		d = d[size:]
	}
	return m, nil
}

func (m *Markers2) entry(kind string, p []byte) {
	switch kind {
	case "CUE": // 00, slot, position u32, 00, R G B, 00 00, name 00
		if len(p) < 13 {
			m.Skipped = append(m.Skipped, Skip{"hot cue", WhyDamaged})
			return
		}
		name, ok := cueName(p[12:])
		if !ok {
			m.Skipped = append(m.Skipped, Skip{fmt.Sprintf("hot cue %d", int(p[1])+1), WhyDamaged})
			return
		}
		m.Cues = append(m.Cues, Cue{Slot: int(p[1]), StartMS: binary.BigEndian.Uint32(p[2:]), Color: [3]byte(p[7:10]), Name: name})
	case "LOOP": // 00, slot, start u32, end u32, ff ff ff ff, A R G B, 00, locked, name 00
		if len(p) < 21 {
			m.Skipped = append(m.Skipped, Skip{"loop", WhyDamaged})
			return
		}
		name, ok := cueName(p[20:])
		if !ok {
			m.Skipped = append(m.Skipped, Skip{fmt.Sprintf("loop %d", int(p[1])+1), WhyDamaged})
			return
		}
		m.Loops = append(m.Loops, Loop{Slot: int(p[1]), StartMS: binary.BigEndian.Uint32(p[2:]), EndMS: binary.BigEndian.Uint32(p[6:]),
			Color: [3]byte(p[15:18]), Locked: p[19] != 0, Name: name})
	case "FLIP":
		m.Skipped = append(m.Skipped, Skip{"Flip", WhyNoPlace})
	}
	// COLOR (the track's colour in Serato's list), BPMLOCK and anything newer are not cues.
}

// cueName reads a zero-terminated UTF-8 name. An empty name stays empty: Engine shows its own.
func cueName(b []byte) (string, bool) {
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return "", false
	}
	return strings.ToValidUTF8(string(b[:i]), "\uFFFD"), true
}

// Old is what "Serato Markers_" holds: a fixed row of entries, five hot cues and then the saved
// loops, each either set or empty. It has no names.
type Old struct {
	NCues, NLoops int // the slots the tag has entries for
	Cues          [oldCues]*Cue
	Loops         [maxOld]*Loop
	badCue        [oldCues]bool
	badLoop       [maxOld]bool
}

// ParseMarkers reads the object of a "Serato Markers_" frame: 02 05, the number of entries, entries
// of 22 bytes, the track colour. Positions and colours are three bytes spread over four of seven bits.
func ParseMarkers(data []byte) (*Old, error) {
	if len(data) > MaxFrameBytes {
		return nil, ErrTooLarge
	}
	if len(data) < 6 || data[0] != 2 || data[1] != 5 {
		return nil, fmt.Errorf("%w: Markers_ header", ErrMalformed)
	}
	n := binary.BigEndian.Uint32(data[2:])
	if n > maxOld {
		return nil, ErrTooLarge
	}
	if uint64(len(data)-6) < uint64(n)*oldEntry {
		return nil, fmt.Errorf("%w: Markers_ is shorter than its entries", ErrMalformed)
	}
	o := &Old{NCues: min(int(n), oldCues), NLoops: max(int(n)-oldCues, 0)}
	for i := range int(n) {
		e := data[6+i*oldEntry:][:oldEntry]
		start, startSet, startOK := oldPos(e[0], e[1:5])
		end, endSet, endOK := oldPos(e[5], e[6:10])
		rgb, rgbOK := serato32(e[16:20])
		color := [3]byte{byte(rgb >> 16), byte(rgb >> 8), byte(rgb)}
		if i < oldCues {
			switch {
			case !startOK, startSet && (!rgbOK || e[20] != 1):
				o.badCue[i] = true
			case startSet:
				o.Cues[i] = &Cue{Slot: i, StartMS: start, Color: color}
			}
			continue
		}
		k := i - oldCues
		switch {
		case !startOK, !endOK, startSet != endSet, startSet && (!rgbOK || e[20] != 3):
			o.badLoop[k] = true
		case startSet:
			o.Loops[k] = &Loop{Slot: k, StartMS: start, EndMS: end, Color: color, Locked: e[21] != 0}
		}
	}
	return o, nil
}

// oldPos reads a flag (00 set, 7f empty) and the position behind it.
func oldPos(flag byte, b []byte) (ms uint32, set, ok bool) {
	switch flag {
	case 0x7f:
		return 0, false, true
	case 0x00:
		v, ok := serato32(b)
		return v, ok, ok
	}
	return 0, false, false
}

// serato32 decodes four bytes of seven bits each into three bytes of eight.
func serato32(b []byte) (uint32, bool) {
	var v uint32
	for _, c := range b[:4] {
		if c&0x80 != 0 {
			return 0, false
		}
		v = v<<7 | uint32(c)
	}
	return v, v <= 0xffffff
}

// Merge decides per slot (see the package comment). Either argument may be nil.
func Merge(m2 *Markers2, old *Old) Plan {
	var p Plan
	if m2 != nil {
		p.Skipped = append(p.Skipped, m2.Skipped...)
		for i := range m2.Cues {
			c := m2.Cues[i]
			what := fmt.Sprintf("hot cue %d at %d ms", c.Slot+1, c.StartMS)
			switch {
			case c.Slot >= Slots:
				p.Skipped = append(p.Skipped, Skip{what, WhyBadSlot})
			case c.StartMS >= dayMS:
				p.Skipped = append(p.Skipped, Skip{what, WhyBadPosition})
			case p.Cues[c.Slot] != nil:
				p.Skipped = append(p.Skipped, Skip{what, WhyPadTaken})
			default:
				p.Cues[c.Slot] = &c
			}
		}
		for i := range m2.Loops {
			l := m2.Loops[i]
			what := fmt.Sprintf("loop %d at %d ms", l.Slot+1, l.StartMS)
			switch {
			case l.Slot >= Slots:
				p.Skipped = append(p.Skipped, Skip{what, WhyBadSlot})
			case l.EndMS <= l.StartMS || l.EndMS >= dayMS:
				p.Skipped = append(p.Skipped, Skip{what, WhyBadPosition})
			case p.Loops[l.Slot] != nil:
				p.Skipped = append(p.Skipped, Skip{what, WhyPadTaken})
			default:
				p.Loops[l.Slot] = &l
			}
		}
	}
	if old == nil {
		return p
	}
	for i := range old.NCues {
		what := fmt.Sprintf("hot cue %d", i+1)
		have := p.Cues[i]
		p.Cues[i] = nil
		switch o := old.Cues[i]; {
		case old.badCue[i]:
			p.Skipped = append(p.Skipped, Skip{what, WhyDamaged})
		case o == nil:
			if have != nil {
				p.Skipped = append(p.Skipped, Skip{what, WhyRemoved})
			}
		case o.StartMS >= dayMS:
			p.Skipped = append(p.Skipped, Skip{what, WhyBadPosition})
		default:
			c := *o
			if have != nil {
				c.Name = have.Name
			}
			p.Cues[i] = &c
		}
	}
	for i := range old.NLoops {
		what := fmt.Sprintf("loop %d", i+1)
		if i >= Slots {
			if old.Loops[i] != nil {
				p.Skipped = append(p.Skipped, Skip{what, WhyBadSlot})
			}
			continue
		}
		have := p.Loops[i]
		p.Loops[i] = nil
		switch o := old.Loops[i]; {
		case old.badLoop[i]:
			p.Skipped = append(p.Skipped, Skip{what, WhyDamaged})
		case o == nil:
			if have != nil {
				p.Skipped = append(p.Skipped, Skip{what, WhyRemoved})
			}
		case o.EndMS <= o.StartMS || o.EndMS >= dayMS:
			p.Skipped = append(p.Skipped, Skip{what, WhyBadPosition})
		default:
			l := *o
			if have != nil {
				l.Name = have.Name
			}
			p.Loops[i] = &l
		}
	}
	return p
}
