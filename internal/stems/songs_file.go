package stems

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// songMark begins every packet of a Stems file that a computer made: tools/ui-mod/stems_plain.h SC_STEMS_PLAIN, drive_stems.py MARK. The hook hands only
// such packets to Engine without its cipher. A file with a packet that lacks it would be noise, or nothing at all.
const songMark = "EngineX plain 1\x00"

const (
	songFrame     = 1024     // samples of a packet
	songPacketMax = 8 << 10  // eight channels of AAC have at most 6,144 bytes, and the mark
	songTailMax   = 16 << 20 // the sizes of all packets and what stands around them
)

// songHead is how such a file begins, up to the size of the sound.
var songHead = []byte("\x00\x00\x00\x1cftypisom\x00\x00\x02\x00isomiso2mp41\x00\x00\x00\x08free")

// songRates are AAC's, in the order of its table.
var songRates = []int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000}

// songFile looks at a finished Stems file while it passes, so that it need not be read again from a slow drive: it is laid out as Engine's writer does
// (drive_stems.py StemsFile), every packet has our mark, and it is as long as it says.
type songFile struct {
	head  []byte
	data  int64 // of the sound; known from the head
	at    int64 // how much of it has passed
	block []byte
	marks []uint32 // the places of our mark, in blocks of 16 bytes
	tail  []byte
	err   error
}

func (c *songFile) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 && c.err == nil {
		switch {
		case len(c.head) < len(songHead)+8:
			k := min(len(p), len(songHead)+8-len(c.head))
			c.head, p = append(c.head, p[:k]...), p[k:]
			if len(c.head) == len(songHead)+8 {
				c.data = int64(binary.BigEndian.Uint32(c.head[len(songHead):])) - 8
				if !bytes.HasPrefix(c.head, songHead) || string(c.head[len(songHead)+4:]) != "mdat" || c.data <= 0 || c.data%16 != 0 || c.data > MaxSongStems {
					c.err = errors.New("not a Stems file")
				}
			}
		case c.at < c.data:
			k := int(min(int64(len(p)), c.data-c.at-int64(len(c.block))))
			c.look(p[:k])
			p = p[k:]
		default:
			if len(c.tail)+len(p) > songTailMax {
				c.err = errors.New("too much behind the sound")
				break
			}
			c.tail, p = append(c.tail, p...), nil
		}
	}
	return n, c.err
}

func (c *songFile) look(p []byte) {
	for len(p) > 0 {
		if len(c.block) == 0 && len(p) >= 16 { // whole blocks, without a copy
			if p[0] == songMark[0] && string(p[:16]) == songMark {
				c.marks = append(c.marks, uint32(c.at/16))
			}
			c.at, p = c.at+16, p[16:]
			continue
		}
		k := min(len(p), 16-len(c.block))
		c.block, p = append(c.block, p[:k]...), p[k:]
		if len(c.block) == 16 {
			if string(c.block) == songMark {
				c.marks = append(c.marks, uint32(c.at/16))
			}
			c.at += 16
			c.block = c.block[:0]
		}
	}
}

// finish says whether the whole file has passed and is good, how many milliseconds of music it has, and their rate.
func (c *songFile) finish() (ms int64, rate int, err error) {
	if c.err != nil {
		return 0, 0, c.err
	}
	if c.data == 0 || c.at != c.data || len(c.block) > 0 {
		return 0, 0, errors.New("the file ends in the middle of the sound")
	}
	bad := func(what string) (int64, int, error) { return 0, 0, fmt.Errorf("not a Stems file: %s", what) }
	root, ok := songBoxes(c.tail)
	if !ok || len(root) != 1 || root["moov"] == nil {
		return bad("its index")
	}
	at := func(b []byte, path ...string) []byte {
		for _, name := range path {
			in, ok := songBoxes(b)
			if !ok {
				return nil
			}
			b = in[name]
		}
		return b
	}
	track := at(root["moov"], "trak")
	table := at(track, "mdia", "minf", "stbl")
	u := func(b []byte, i int) int64 { // the i-th number of a box
		if len(b) < 4*i+4 {
			return -1
		}
		return int64(binary.BigEndian.Uint32(b[4*i:]))
	}
	rate = int(u(at(track, "mdia", "mdhd"), 3))
	index := slices.Index(songRates, rate)
	if index < 0 {
		return bad("its rate")
	}
	if kind := at(table, "stsd"); u(kind, 1) != 1 || len(kind) < 16 || string(kind[12:16]) != "mp4a" || !bytes.Contains(kind, songSound(index)) {
		return bad("its sound")
	}
	sizes, times, chunk, place, edit := at(table, "stsz"), at(table, "stts"), at(table, "stsc"), at(table, "stco"), at(track, "edts", "elst")
	n := u(sizes, 2)
	if n < 2 || u(sizes, 1) != 0 || int64(len(sizes)) != 12+4*n || len(times) != 16 || u(times, 1) != 1 || u(times, 2) != n || u(times, 3) != songFrame ||
		len(chunk) != 20 || u(chunk, 1) != 1 || u(chunk, 2) != 1 || u(chunk, 3) != n || u(chunk, 4) != 1 || len(place) != 12 || u(place, 1) != 1 ||
		u(place, 2) != int64(len(c.head)) || u(edit, 1) != 1 || u(edit, 3) != songFrame {
		return bad("its table")
	}
	var end int64
	marks := c.marks
	for i := range n {
		size := u(sizes, 3+int(i))
		if size < 32 || size > songPacketMax || size%16 != 0 {
			return bad("a packet's size")
		}
		for len(marks) > 0 && int64(marks[0])*16 < end {
			marks = marks[1:]
		}
		if len(marks) == 0 || int64(marks[0])*16 != end {
			return 0, 0, errors.New("a packet without our mark")
		}
		end += size
	}
	if end != c.data {
		return bad("its packets do not fill it")
	}
	// The edit list has the length in milliseconds, rounded up; the packets are one more than the music fills, the encoder's delay.
	ms = u(edit, 2)
	if most := (n - 1) * songFrame * 1000; ms*int64(rate) > most+int64(rate) || ms*int64(rate) <= most-songFrame*1000 {
		return bad("its length")
	}
	return ms, rate, nil
}

// songBoxes are the boxes in b, by name; false: they do not fill it, or one is there twice.
func songBoxes(b []byte) (map[string][]byte, bool) {
	out := map[string][]byte{}
	for len(b) > 0 {
		if len(b) < 8 {
			return nil, false
		}
		n := int64(binary.BigEndian.Uint32(b))
		name := string(b[4:8])
		if n < 8 || n > int64(len(b)) || out[name] != nil {
			return nil, false
		}
		out[name], b = b[8:n:n], b[n:]
	}
	return out, true
}

// songSound is the description of the sound (AudioSpecificConfig) that Engine's encoder writes, for this place in songRates: AAC-LC, eight channels.
func songSound(rate int) []byte {
	b := []byte("\x05\x80\x80\x80\x1c\x12\x00\x05\x08\x48\x00\x20\x08\xc8\x20\x0e\x4c\x61\x76\x63\x35\x38\x2e\x31\x33\x34\x2e\x31\x30\x30\x56\xe5\x00")
	put := func(bit int) { // four bits, from this bit of the description on
		for i := range 4 {
			at, v := 5*8+bit+i, byte(rate>>(3-i)&1)
			b[at/8] = b[at/8]&^(0x80>>(at%8)) | v<<(7-at%8)
		}
	}
	put(5)
	put(22)
	return b
}
