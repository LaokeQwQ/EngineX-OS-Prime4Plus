package deemixclient

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"sort"
)

// SoundCloud and Beatport send a song's AAC in many pieces that each say what is in them (a fragmented MP4: moov with mvex, then moof and
// mdat again and again). Engine plays that. A CDJ is made for what iTunes writes: one table of all packets, and the sound behind it.

// PlainMP4 is an AAC file as every player reads it. The sound comes from the file it is made of and only the table is new, some ten KB of
// it: nothing is converted, and nothing is written.
type PlainMP4 struct {
	head   []byte
	pieces []mp4Piece
	size   int64
	r      io.ReaderAt
}

// mp4Piece is n bytes of sound: where they are in the plain file, and where in the other one.
type mp4Piece struct{ at, from, n int64 }

var (
	errNoAAC  = errors.New("audio: not an AAC file that a player reads")
	errMP4End = errors.New("audio: an MP4 file that ends too early")
)

const mp4PacketsMost = 1 << 20 // six hours

// NewPlainMP4 returns nil without an error for a file that is plain as it is.
func NewPlainMP4(r io.ReaderAt, size int64) (*PlainMP4, error) {
	boxes, err := mp4Boxes(r, 0, size, true)
	if err != nil {
		return nil, err
	}
	var h *mp4Head
	content := func(b mp4Box, most int64) ([]byte, error) {
		if b.end-b.data > most {
			return nil, errMP4Layout
		}
		in := make([]byte, b.end-b.data)
		_, err := r.ReadAt(in, b.data)
		return in, err
	}
	for _, b := range boxes {
		switch b.kind {
		case "moov":
			if h != nil {
				return nil, errMP4Layout
			}
			in, err := content(b, 32<<20)
			if err != nil {
				return nil, err
			}
			if h, err = mp4ReadHead(in); h == nil {
				return nil, err
			}
		case "moof":
			if h == nil {
				return nil, errMP4Layout
			}
			in, err := content(b, 4<<20)
			if err != nil {
				return nil, err
			}
			if err := h.add(in, b.start, size); err != nil {
				return nil, err
			}
		}
	}
	if h == nil || len(h.packets) == 0 {
		return nil, errNoAAC
	}
	i := 0
	for _, p := range h.pieces { // whatever a piece says of its place, its sound is in an mdat, one behind the other
		for i < len(boxes) && (boxes[i].kind != "mdat" || boxes[i].end < p.from+p.n) {
			i++
		}
		if i == len(boxes) || p.from < boxes[i].data {
			return nil, errMP4Layout
		}
	}
	if h.total > math.MaxUint32 || h.sound > math.MaxUint32-32<<20 { // four GB
		return nil, errMP4Layout
	}
	head := mp4Make("ftyp", []byte("M4A \x00\x00\x00\x00M4A mp42isom"))
	start := int64(len(head) + len(h.table(0)) + 8)
	head = append(head, h.table(start)...)
	head = binary.BigEndian.AppendUint32(head, uint32(h.sound)+8)
	head = append(head, "mdat"...)
	for i := range h.pieces {
		h.pieces[i].at += start
	}
	return &PlainMP4{head: head, pieces: h.pieces, size: start + h.sound, r: r}, nil
}

// MP4InPieces reports whether a file of which only the first have bytes are here comes in pieces, and whether that is known yet.
func MP4InPieces(r io.ReaderAt, have int64) (pieces, known bool) {
	for at := int64(0); have-at >= 16; {
		var h [16]byte
		if _, err := r.ReadAt(h[:], at); err != nil {
			return false, false
		}
		size, head := int64(mp4Uint(h[:], 0)), int64(8)
		if size == 1 {
			size, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		switch string(h[4:8]) {
		case "mdat":
			return false, true
		case "moof":
			return true, true
		case "moov":
			if size < head || size > have-at {
				return false, size < head
			}
			boxes, _ := mp4Boxes(r, at+head, at+size, false)
			return slices.ContainsFunc(boxes, func(b mp4Box) bool { return b.kind == "mvex" }), true
		}
		if size < head || size > math.MaxInt64-at {
			return false, true // whatever it is
		}
		at += size
	}
	return false, false
}

func (p *PlainMP4) Size() int64 { return p.size }

func (p *PlainMP4) ReadAt(b []byte, off int64) (n int, err error) {
	if off < 0 {
		return 0, errors.New("audio: before the start")
	}
	if off < int64(len(p.head)) {
		n = copy(b, p.head[off:])
	}
	i := sort.Search(len(p.pieces), func(i int) bool { return p.pieces[i].at+p.pieces[i].n > off+int64(n) })
	for ; n < len(b) && i < len(p.pieces); i++ {
		c, at := p.pieces[i], off+int64(n)
		part := b[n:min(int64(len(b)), int64(n)+c.at+c.n-at)]
		got, err := p.r.ReadAt(part, c.from+at-c.at)
		if n += got; got < len(part) {
			return n, err
		}
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// mp4Head is what a fragmented file says before its first piece, and what its pieces add to it.
type mp4Head struct {
	mvhd, tkhd, mdhd, hdlr, smhd, dinf, stsd []byte // boxes

	id           uint32
	scale, movie uint32 // units in a second: of the sound, of the file
	length, size uint32 // of a packet for which nothing else is said

	packets []uint32    // their sizes
	times   [][2]uint32 // so many packets last so long
	pieces  []mp4Piece
	chunks  []uint32 // packets in each piece
	total   uint64   // time
	sound   int64    // bytes
}

func mp4Uint(b []byte, at int) uint32 { return binary.BigEndian.Uint32(b[at:]) }

// mp4ReadHead reads the content of a moov. It returns nil without an error when all packets are in there already.
func mp4ReadHead(moov []byte) (*mp4Head, error) {
	var first error
	inside := func(b []byte) map[string][][]byte { // the contents of the boxes in b
		in := map[string][][]byte{}
		boxes, err := mp4Boxes(bytes.NewReader(b), 0, int64(len(b)), false)
		if err != nil && first == nil {
			first = err
		}
		for _, v := range boxes {
			in[v.kind] = append(in[v.kind], b[v.data:v.end])
		}
		return in
	}
	one := func(in map[string][][]byte, kind string, least int) []byte {
		if len(in[kind]) != 1 || len(in[kind][0]) < least { // more than one trak: a picture beside the sound, or two sounds
			if first == nil {
				first = errNoAAC
			}
			return make([]byte, 128)
		}
		return in[kind][0]
	}
	all := inside(moov)
	if len(all["mvex"]) == 0 {
		return nil, first
	}
	trak := inside(one(all, "trak", 8))
	mdia := inside(one(trak, "mdia", 8))
	minf := inside(one(mdia, "minf", 8))
	stbl := inside(one(minf, "stbl", 8))
	mvhd, tkhd, mdhd := one(all, "mvhd", 100), one(trak, "tkhd", 84), one(mdia, "mdhd", 24)
	hdlr, stsd := one(mdia, "hdlr", 12), one(stbl, "stsd", 8+36)
	if first != nil {
		return nil, first
	}
	for i, b := range [][]byte{mvhd, tkhd, mdhd} { // version 1 has 64 bits for the dates and the length
		if b[0] > 1 || b[0] == 1 && len(b) < []int{112, 96, 36}[i] {
			return nil, errNoAAC
		}
	}
	if string(hdlr[8:12]) != "soun" || mp4Uint(stsd, 4) != 1 || string(stsd[12:16]) != "mp4a" { // enca: a protected one
		return nil, errNoAAC
	}
	h := &mp4Head{mvhd: mp4Make("mvhd", mvhd), tkhd: mp4Make("tkhd", tkhd), mdhd: mp4Make("mdhd", mdhd), hdlr: mp4Make("hdlr", hdlr),
		smhd: mp4Make("smhd", one(minf, "smhd", 8)), dinf: mp4Make("dinf", one(minf, "dinf", 8)), stsd: mp4Make("stsd", stsd),
		id: mp4Uint(tkhd, 12+8*int(tkhd[0])), scale: mp4Uint(mdhd, 12+8*int(mdhd[0])), movie: mp4Uint(mvhd, 12+8*int(mvhd[0]))}
	for _, x := range inside(all["mvex"][0])["trex"] {
		if len(x) >= 24 && mp4Uint(x, 4) == h.id {
			h.length, h.size = mp4Uint(x, 12), mp4Uint(x, 16)
		}
	}
	if first == nil && (h.scale == 0 || h.movie == 0) {
		first = errNoAAC
	}
	if first != nil {
		return nil, first
	}
	return h, nil
}

// add takes the packets of one moof, which begins at start in a file of that size.
func (h *mp4Head) add(moof []byte, start, size int64) error {
	trafs, err := mp4Boxes(bytes.NewReader(moof), 0, int64(len(moof)), false)
	if err != nil {
		return err
	}
	first := true
	for _, t := range trafs {
		if t.kind != "traf" {
			continue
		}
		traf := moof[t.data:t.end]
		boxes, err := mp4Boxes(bytes.NewReader(traf), 0, int64(len(traf)), false)
		if err != nil {
			return err
		}
		length, each, base, next, known := h.length, h.size, start, int64(-1), false
		for _, v := range boxes {
			f := mp4Fields{b: traf[v.data:v.end]}
			switch v.kind {
			case "senc", "saio", "saiz": // of a protected stream
				return errNoAAC
			case "tfhd":
				flags := f.next()
				if known = f.next() == h.id; !known || flags&^0x2003b != 0 || !first && flags&0x20001 == 0 { // a version or a way that is not known here
					return errMP4Layout
				}
				first = false
				if flags&0x1 != 0 {
					base = int64(f.next())<<32 | int64(f.next())
				}
				if flags&0x2 != 0 {
					f.next()
				}
				if flags&0x8 != 0 {
					length = f.next()
				}
				if flags&0x10 != 0 {
					each = f.next()
				}
			case "trun":
				flags, n := f.next(), int64(f.next())
				if flags&^0x1000f05 != 0 {
					return errMP4Layout
				}
				if flags&0x1 != 0 {
					next = base + int64(int32(f.next()))
				} else if next < 0 { // the first row of a piece has to say where it begins
					return errMP4Layout
				}
				if flags&0x4 != 0 {
					f.next()
				}
				if !known || n > mp4PacketsMost-int64(len(h.packets)) || flags&0xf00 != 0 && n > int64(len(f.b)) {
					return errMP4Layout
				}
				run := mp4Piece{at: h.sound, from: next}
				for range n {
					last, bytes := length, each
					if flags&0x100 != 0 {
						last = f.next()
					}
					if flags&0x200 != 0 {
						bytes = f.next()
					}
					if flags&0x400 != 0 {
						f.next()
					}
					if flags&0x800 != 0 {
						f.next()
					}
					h.packets = append(h.packets, bytes)
					if l := len(h.times); l > 0 && h.times[l-1][1] == last {
						h.times[l-1][0]++
					} else {
						h.times = append(h.times, [2]uint32{1, last})
					}
					h.total += uint64(last)
					run.n += int64(bytes)
				}
				if f.bad {
					return errMP4Layout
				}
				if run.from < 0 || run.n > size || run.from > size-run.n {
					return errMP4End
				}
				if n > 0 {
					h.pieces, h.chunks = append(h.pieces, run), append(h.chunks, uint32(n))
				}
				h.sound += run.n
				next += run.n
			}
			if f.bad {
				return errMP4Layout
			}
		}
	}
	return nil
}

// mp4Fields gives one number after the other.
type mp4Fields struct {
	b   []byte
	bad bool
}

func (f *mp4Fields) next() uint32 {
	if len(f.b) < 4 {
		f.bad = true
		return 0
	}
	v := mp4Uint(f.b, 0)
	f.b = f.b[4:]
	return v
}

// table is the moov of the plain file, whose sound begins at start. It has no edit list: a CDJ reads none and plays from the first packet,
// and so does Engine with a fragmented file, whatever its edit list says. Both are at the same place that way.
func (h *mp4Head) table(start int64) []byte {
	put := binary.BigEndian.AppendUint32
	say := func(box []byte, at int, v uint64) []byte { // the length, which comes after the dates
		if box[8] == 1 {
			binary.BigEndian.PutUint64(box[8+at+8:], v)
		} else {
			binary.BigEndian.PutUint32(box[8+at:], uint32(v))
		}
		return box
	}
	long := h.total * uint64(h.movie) / uint64(h.scale)
	stts := put(make([]byte, 4), uint32(len(h.times)))
	for _, v := range h.times {
		stts = put(put(stts, v[0]), v[1])
	}
	stsc, groups := []byte(nil), uint32(0)
	for i, n := range h.chunks {
		if i == 0 || n != h.chunks[i-1] {
			stsc = put(put(put(stsc, uint32(i+1)), n), 1)
			groups++
		}
	}
	stsz := put(make([]byte, 8, 12+4*len(h.packets)), uint32(len(h.packets)))
	for _, n := range h.packets {
		stsz = put(stsz, n)
	}
	stco := put(make([]byte, 4), uint32(len(h.pieces)))
	for _, c := range h.pieces {
		stco = put(stco, uint32(start+c.at))
	}
	stbl := mp4Make("stbl", h.stsd, mp4Make("stts", stts), mp4Make("stsc", put(make([]byte, 4), groups), stsc), mp4Make("stsz", stsz), mp4Make("stco", stco))
	mdia := mp4Make("mdia", say(h.mdhd, 16, h.total), h.hdlr, mp4Make("minf", h.smhd, h.dinf, stbl))
	return mp4Make("moov", say(h.mvhd, 16, long), mp4Make("trak", say(h.tkhd, 20, long), mdia))
}
