// Package traktor reads the performance data Traktor embeds in an MP3's ID3v2 tag: the private
// frame owned by "TRAKTOR4" (#505). It only reads. It never opens a file for writing, and every
// length it meets is bounded before it is used, so a damaged, truncated or hostile tag ends in an
// error, never in a large allocation or a deep recursion.
//
// The private frame holds a tree of frames. Each frame is a 4-byte identifier stored back to
// front ("DMRT" for TRMD), a 32-bit little-endian length, a 32-bit little-endian child count and
// the content: the children when the count is not zero, else the value. Published descriptions do
// not say whether the length counts the child-count word, so the parser accepts the tree only when
// one reading makes every frame fit its parent exactly, and it tries both. Traktor fills a name of
// three letters with a blank in front (" HDR") and keeps some hundred zero bytes behind the tree.
//
// Implemented from the format descriptions linked in the issue; no code was taken from them.
package traktor

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/pkg/id3tag"
)

// Limits. Traktor's own data is a few kilobytes; a cover image may make the ID3 tag large, but
// the parser skips other frames without reading them.
const (
	MaxTagBytes     = id3tag.MaxTagBytes // an ID3v2 tag larger than this is not read
	MaxPayloadBytes = 1 << 20            // the TRAKTOR4 private frame
	maxDepth        = 8
	maxFrames       = 4096
	maxCues         = 256
	maxNameChars    = 1024
)

var (
	// ErrNoTag: the file has no ID3v2 tag, or the tag has no TRAKTOR4 frame.
	ErrNoTag = errors.New("traktor: no Traktor data in the tag")
	// ErrMalformed: the TRAKTOR4 frame or the tag around it cannot be read.
	ErrMalformed = errors.New("traktor: Traktor data is damaged")
	// ErrTooLarge: a length is beyond the limits above.
	ErrTooLarge = errors.New("traktor: Traktor data is too large")
	// ErrUnsupported: the frame is compressed or encrypted.
	ErrUnsupported = errors.New("traktor: Traktor data is stored in a form this reader does not support")
)

// CueType is Traktor's marker type.
type CueType uint32

const (
	TypeCue  CueType = 0
	TypeIn   CueType = 1 // fade in
	TypeOut  CueType = 2 // fade out
	TypeLoad CueType = 3
	TypeGrid CueType = 4
	TypeLoop CueType = 5
)

func (t CueType) String() string {
	switch t {
	case TypeCue:
		return "cue"
	case TypeIn:
		return "fade-in"
	case TypeOut:
		return "fade-out"
	case TypeLoad:
		return "load"
	case TypeGrid:
		return "grid"
	case TypeLoop:
		return "loop"
	}
	return fmt.Sprintf("type-%d", uint32(t))
}

// Cue is one CUEP entry. Times are milliseconds on Traktor's own decoding of the file.
type Cue struct {
	Name         string
	DisplayOrder uint32
	Type         CueType
	StartMS      float64
	LengthMS     float64
	Repeats      int32
	// HotCue is the Traktor hot cue button, counted from 0 (button 1 is 0); -1 is none.
	HotCue int32
}

// Metadata is what the importer uses from a TRAKTOR4 frame.
type Metadata struct {
	Version    uint32 // HDR/VRSN
	HasVersion bool
	BPM        float64 // DATA/HBPM (a 32-bit float)
	HasBPM     bool
	MusicalKey int    // DATA/MKEY: 0..11 C..B major, 12..23 C..B minor; -1 none
	KeyText    string // DATA/TKEY as Traktor shows it
	Cues       []Cue
	HasCues    bool // a CUEP frame was present (it may hold no entries)
}

type frame struct {
	id       string
	data     []byte
	children []frame
}

// ReadMP3 finds the TRAKTOR4 private frame in the ID3v2 tag at the start of r and parses it.
func ReadMP3(r io.ReaderAt, size int64) (*Metadata, []byte, error) {
	payload, err := FindPayload(r, size)
	if err != nil {
		return nil, nil, err
	}
	m, err := Parse(payload)
	return m, payload, err
}

// FindPayload returns the content of the TRAKTOR4 private frame after its owner string. Consecutive
// ID3v2 tags at the start of r are walked by pkg/id3tag: only frame headers and that frame are read,
// unless a whole ID3v2.3 tag is unsynchronised, when that tag is read (at most MaxTagBytes).
func FindPayload(r io.ReaderAt, size int64) ([]byte, error) {
	const owner = "TRAKTOR4\x00" // no 0xFF byte, so unsynchronisation leaves it alone
	var payload []byte
	err := id3tag.WalkTags(r, size, func() bool { return payload != nil }, func(f id3tag.Frame) (bool, error) {
		if f.ID != "PRIV" || f.Size < int64(len(owner)) {
			return false, nil
		}
		// Peek at the owner before reading a possibly large frame of someone else.
		var head [len(owner)]byte
		if ok, err := f.Peek(head[:]); err != nil || !ok || string(head[:]) != owner {
			return false, err
		}
		buf, err := f.Body(MaxPayloadBytes + int64(len(owner)))
		if err != nil {
			return false, err
		}
		if !bytes.HasPrefix(buf, []byte(owner)) {
			return false, nil
		}
		payload = buf[len(owner):]
		return true, nil
	})
	switch {
	case errors.Is(err, id3tag.ErrNoTag):
		return nil, ErrNoTag // ID3v2.2 has no private frame; Traktor writes 2.3 or 2.4
	case errors.Is(err, id3tag.ErrMalformed):
		return nil, fmt.Errorf("%w%s", ErrMalformed, strings.TrimPrefix(err.Error(), id3tag.ErrMalformed.Error()))
	case errors.Is(err, id3tag.ErrTooLarge):
		return nil, ErrTooLarge
	case errors.Is(err, id3tag.ErrUnsupported):
		return nil, ErrUnsupported
	case err != nil:
		return nil, err
	case payload == nil:
		return nil, ErrNoTag
	}
	return payload, nil
}

// Parse reads the frame tree of a TRAKTOR4 payload.
func Parse(payload []byte) (*Metadata, error) {
	if len(payload) > MaxPayloadBytes {
		return nil, ErrTooLarge
	}
	var roots []frame
	var err error
	for _, countsChildWord := range []bool{false, true} {
		budget := maxFrames
		roots, err = parseFrames(payload, -1, 0, countsChildWord, &budget)
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	var trmd *frame
	for i := range roots {
		if roots[i].id == "TRMD" {
			trmd = &roots[i]
			break
		}
	}
	if trmd == nil {
		return nil, fmt.Errorf("%w: no TRMD frame", ErrMalformed)
	}
	m := &Metadata{MusicalKey: -1}
	if hdr := child(trmd, "HDR"); hdr != nil {
		if v := child(hdr, "VRSN"); v != nil && len(v.data) == 4 && len(v.children) == 0 {
			m.Version, m.HasVersion = binary.LittleEndian.Uint32(v.data), true
		}
	}
	data := child(trmd, "DATA")
	if data == nil {
		return m, nil
	}
	if f := child(data, "HBPM"); f != nil && len(f.data) == 4 && len(f.children) == 0 {
		bpm := float64(math.Float32frombits(binary.LittleEndian.Uint32(f.data)))
		if bpm > 0 && !math.IsInf(bpm, 0) && !math.IsNaN(bpm) {
			m.BPM, m.HasBPM = bpm, true
		}
	}
	if f := child(data, "MKEY"); f != nil && len(f.data) == 4 && len(f.children) == 0 {
		if k := binary.LittleEndian.Uint32(f.data); k < 24 {
			m.MusicalKey = int(k)
		}
	}
	if f := child(data, "TKEY"); f != nil && len(f.children) == 0 {
		if s, rest, err := readString(f.data); err == nil && len(rest) == 0 {
			m.KeyText = s
		}
	}
	if f := child(data, "CUEP"); f != nil {
		if len(f.children) != 0 {
			return nil, fmt.Errorf("%w: CUEP has children", ErrMalformed)
		}
		cues, err := parseCues(f.data)
		if err != nil {
			return nil, err
		}
		m.Cues, m.HasCues = cues, true
	}
	return m, nil
}

func child(f *frame, id string) *frame {
	for i := range f.children {
		if f.children[i].id == id {
			return &f.children[i]
		}
	}
	return nil
}

// parseFrames reads frames until b is used up. want is the child count (-1 at the top level).
func parseFrames(b []byte, want, depth int, countsChildWord bool, budget *int) ([]frame, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%w: frames nested too deep", ErrMalformed)
	}
	var out []frame
	for len(b) > 0 {
		if depth == 0 && len(out) > 0 && !slices.ContainsFunc(b, func(c byte) bool { return c != 0 }) {
			break // room Traktor keeps behind the tree (#505): zeros up to the end, nothing else
		}
		if want >= 0 && len(out) == want {
			return nil, fmt.Errorf("%w: more data than child frames", ErrMalformed)
		}
		if *budget--; *budget < 0 {
			return nil, ErrTooLarge
		}
		if len(b) < 12 {
			return nil, fmt.Errorf("%w: truncated frame header", ErrMalformed)
		}
		id, ok := treeID(b[:4])
		if !ok {
			return nil, fmt.Errorf("%w: frame id", ErrMalformed)
		}
		length := uint64(binary.LittleEndian.Uint32(b[4:8]))
		children := binary.LittleEndian.Uint32(b[8:12])
		var content []byte
		var next uint64
		if countsChildWord {
			if length < 4 || 8+length > uint64(len(b)) {
				return nil, fmt.Errorf("%w: frame length", ErrMalformed)
			}
			content, next = b[12:8+length], 8+length
		} else {
			if 12+length > uint64(len(b)) {
				return nil, fmt.Errorf("%w: frame length", ErrMalformed)
			}
			content, next = b[12:12+length], 12+length
		}
		f := frame{id: id}
		if children > 0 {
			if uint64(children) > uint64(len(content))/12 {
				return nil, fmt.Errorf("%w: child count", ErrMalformed)
			}
			kids, err := parseFrames(content, int(children), depth+1, countsChildWord, budget)
			if err != nil {
				return nil, err
			}
			f.children = kids
		} else {
			f.data = content
		}
		out = append(out, f)
		b = b[next:]
	}
	if want >= 0 && len(out) != want {
		return nil, fmt.Errorf("%w: fewer child frames than counted", ErrMalformed)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: empty frame tree", ErrMalformed)
	}
	return out, nil
}

// treeID turns a stored name round. A shorter name than four letters is filled with blanks: real
// files have them in front (" HDR"), behind is taken as well, between letters never.
func treeID(b []byte) (string, bool) {
	id := strings.Trim(string([]byte{b[3], b[2], b[1], b[0]}), " ")
	return id, id != "" && id3tag.ValidFrameID([]byte(id))
}

// readString reads a length-prefixed UTF-16LE string (the length counts characters).
func readString(b []byte) (string, []byte, error) {
	if len(b) < 4 {
		return "", nil, fmt.Errorf("%w: string length", ErrMalformed)
	}
	n := uint64(binary.LittleEndian.Uint32(b))
	if n > maxNameChars {
		return "", nil, fmt.Errorf("%w: string too long", ErrMalformed)
	}
	if 4+2*n > uint64(len(b)) {
		return "", nil, fmt.Errorf("%w: truncated string", ErrMalformed)
	}
	u := make([]uint16, n)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[4+2*i:])
	}
	s := string(utf16.Decode(u))
	s = strings.TrimRight(s, "\x00")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return s, b[4+2*n:], nil
}

func parseCues(b []byte) ([]Cue, error) {
	if len(b) < 4 {
		return nil, fmt.Errorf("%w: CUEP count", ErrMalformed)
	}
	n := binary.LittleEndian.Uint32(b)
	if n > maxCues {
		return nil, ErrTooLarge
	}
	b = b[4:]
	cues := make([]Cue, 0, n)
	for i := uint32(0); i < n; i++ {
		if len(b) < 4 {
			return nil, fmt.Errorf("%w: truncated cue", ErrMalformed)
		}
		name, rest, err := readString(b[4:]) // the first word is not used (it is 1 in every sample)
		if err != nil {
			return nil, err
		}
		if len(rest) < 32 {
			return nil, fmt.Errorf("%w: truncated cue", ErrMalformed)
		}
		c := Cue{
			Name:         name,
			DisplayOrder: binary.LittleEndian.Uint32(rest[0:4]),
			Type:         CueType(binary.LittleEndian.Uint32(rest[4:8])),
			StartMS:      math.Float64frombits(binary.LittleEndian.Uint64(rest[8:16])),
			LengthMS:     math.Float64frombits(binary.LittleEndian.Uint64(rest[16:24])),
			Repeats:      int32(binary.LittleEndian.Uint32(rest[24:28])),
			HotCue:       int32(binary.LittleEndian.Uint32(rest[28:32])),
		}
		cues = append(cues, c)
		b = rest[32:]
	}
	if len(b) != 0 {
		return nil, fmt.Errorf("%w: %d bytes after the last cue", ErrMalformed, len(b))
	}
	return cues, nil
}
