package deemixclient

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// The title of an MP4 (TIDAL's and SoundCloud's AAC) is in moov/udta/meta/ilst, the box iTunes made. A file sent by a service has none,
// and Engine then shows the file's name on the deck (#513). Only moov is written anew. Where it stands before the sound it becomes
// longer, so the places of the sound in it (stco, co64) move along. A file that keeps places anywhere else is left alone.

type mp4Box struct {
	kind             string
	start, data, end int64 // the box from start to end, its content from data on
}

var errMP4Layout = errors.New("tags: an MP4 layout that is left alone")

// mp4Boxes lists the boxes from start to end. In a file the last one may say "to the end" instead of its size; inside another box that
// would take in what is added behind it.
func mp4Boxes(r io.ReaderAt, start, end int64, file bool) ([]mp4Box, error) {
	var boxes []mp4Box
	for at := start; end-at >= 8; {
		var h [16]byte
		if _, err := r.ReadAt(h[:8], at); err != nil {
			return nil, err
		}
		size, head := int64(binary.BigEndian.Uint32(h[:4])), int64(8)
		switch size {
		case 0:
			if file {
				size = end - at
			}
		case 1:
			if _, err := r.ReadAt(h[8:], at+8); err != nil {
				return nil, err
			}
			size, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		if size < head || size > end-at || len(boxes) == 1<<16 {
			return nil, errMP4Layout
		}
		boxes = append(boxes, mp4Box{string(h[4:8]), at, at + head, at + size})
		at += size
	}
	return boxes, nil
}

func mp4Make(kind string, parts ...[]byte) []byte {
	b := append(make([]byte, 4, 64), kind...)
	for _, p := range parts {
		b = append(b, p...)
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b
}

// mp4Moov finds the file's one moov and checks that nothing outside it holds a place that a longer moov would move.
func mp4Moov(r io.ReaderAt, size int64) (mp4Box, error) {
	boxes, err := mp4Boxes(r, 0, size, true)
	if err != nil {
		return mp4Box{}, err
	}
	var moov mp4Box
	for _, b := range boxes {
		switch b.kind {
		case "moov":
			if moov.kind != "" || b.end-b.start > 32<<20 {
				return mp4Box{}, errMP4Layout
			}
			moov = b
		case "sidx": // counts from its own end
			if moov.kind == "" {
				return mp4Box{}, errMP4Layout
			}
		case "mfra":
			return mp4Box{}, errMP4Layout
		case "moof":
			trafs, err := mp4Boxes(r, b.data, b.end, false)
			if err != nil {
				return mp4Box{}, err
			}
			for _, t := range trafs {
				if t.kind != "traf" {
					continue
				}
				in, err := mp4Boxes(r, t.data, t.end, false)
				if err != nil {
					return mp4Box{}, err
				}
				for _, f := range in {
					var flags [4]byte
					if f.kind != "tfhd" {
						continue
					}
					if _, err := r.ReadAt(flags[:], f.data); err != nil {
						return mp4Box{}, err
					}
					if flags[3]&1 != 0 { // base-data-offset
						return mp4Box{}, errMP4Layout
					}
				}
			}
		}
	}
	if moov.kind == "" {
		return mp4Box{}, errMP4Layout
	}
	return moov, nil
}

// mp4WithTags returns the file's moov and the one to put in its place, with fields (title, artist, album) added to what it says. It
// returns nil when the file has a title, and an error when it is laid out in a way this does not write.
func mp4WithTags(r io.ReaderAt, size int64, fields [][2]string) (moov mp4Box, made []byte, err error) {
	if moov, err = mp4Moov(r, size); err != nil {
		return moov, nil, err
	}
	old := make([]byte, moov.end-moov.data)
	if _, err = r.ReadAt(old, moov.data); err != nil {
		return moov, nil, err
	}
	in := bytes.NewReader(old)
	parts, err := mp4Boxes(in, 0, int64(len(old)), false)
	if err != nil {
		return moov, nil, err
	}
	var kept, more, others, items []byte // of moov, of udta, of meta, of ilst
	hdlr := mp4Make("hdlr", make([]byte, 8), []byte("mdirappl"), make([]byte, 9))
	have, seen := map[string]bool{}, map[string]bool{}
	for _, p := range parts {
		if p.kind != "udta" {
			continue
		}
		udta, err := mp4Boxes(in, p.data, p.end, false)
		if err != nil || seen["udta"] {
			return moov, nil, errMP4Layout
		}
		seen["udta"] = true
		for _, u := range udta {
			if u.kind != "meta" {
				more = append(more, old[u.start:u.end]...)
				continue
			}
			// Version and flags come first; QuickTime writes none, and another handler keeps its texts in another way.
			if u.end-u.data < 4 || seen["meta"] || !bytes.Equal(old[u.data:u.data+4], make([]byte, 4)) {
				return moov, nil, errMP4Layout
			}
			seen["meta"] = true
			meta, err := mp4Boxes(in, u.data+4, u.end, false)
			if err != nil {
				return moov, nil, err
			}
			for _, m := range meta {
				switch m.kind {
				case "hdlr":
					if m.end-m.data < 12 || string(old[m.data+8:m.data+12]) != "mdir" {
						return moov, nil, errMP4Layout
					}
					hdlr = old[m.start:m.end]
				case "ilst":
					list, err := mp4Boxes(in, m.data, m.end, false)
					if err != nil {
						return moov, nil, err
					}
					for _, i := range list {
						have[i.kind] = have[i.kind] || i.end-i.data > 16 // a data box and at least one letter
						if have[i.kind] || i.kind[0] != 0xa9 {
							items = append(items, old[i.start:i.end]...)
						}
					}
				case "free":
				default:
					others = append(others, old[m.start:m.end]...)
				}
			}
		}
	}
	for i, kind := range []string{"\xa9nam", "\xa9ART", "\xa9alb"} {
		if i == 0 && have[kind] {
			return moov, nil, nil
		}
		if v := fields[i][1]; v != "" && !have[kind] {
			items = append(items, mp4Make(kind, mp4Make("data", []byte{0, 0, 0, 1, 0, 0, 0, 0}, []byte(v)))...) // 1: UTF-8
		}
	}
	udta := mp4Make("udta", more, mp4Make("meta", make([]byte, 4), hdlr, others, mp4Make("ilst", items)))
	longer := int64(8+len(udta)) - (moov.end - moov.start)
	for _, p := range parts {
		if p.kind != "udta" {
			longer += p.end - p.start
		}
	}
	for _, p := range parts {
		if p.kind == "udta" {
			continue
		}
		if p.kind == "trak" {
			if err := mp4Shift(old, in, p, moov.end, longer); err != nil {
				return moov, nil, err
			}
		}
		kept = append(kept, old[p.start:p.end]...)
	}
	return moov, mp4Make("moov", kept, udta), nil
}

// mp4Shift moves the places of a track's sound that are behind from by longer.
func mp4Shift(old []byte, in io.ReaderAt, box mp4Box, from, longer int64) error {
	boxes, err := mp4Boxes(in, box.data, box.end, false)
	if err != nil {
		return err
	}
	for _, b := range boxes {
		wide := int64(4)
		switch b.kind {
		case "mdia", "minf", "stbl":
			if err := mp4Shift(old, in, b, from, longer); err != nil {
				return err
			}
			continue
		case "co64":
			wide = 8
		case "stco":
		case "saio": // places of an encrypted stream
			return errMP4Layout
		default:
			continue
		}
		if b.end-b.data < 8 || int64(binary.BigEndian.Uint32(old[b.data+4:]))*wide != b.end-b.data-8 {
			return errMP4Layout
		}
		for at := b.data + 8; at < b.end; at += wide {
			if wide == 8 {
				if v := int64(binary.BigEndian.Uint64(old[at:])); v >= from {
					binary.BigEndian.PutUint64(old[at:], uint64(v+longer))
				}
			} else if v := int64(binary.BigEndian.Uint32(old[at:])); v >= from {
				if v+longer > math.MaxUint32 {
					return errMP4Layout
				}
				binary.BigEndian.PutUint32(old[at:], uint32(v+longer))
			}
		}
	}
	return nil
}
