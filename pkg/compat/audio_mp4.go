package compat

import (
	"encoding/binary"
	"io"
	"math/bits"
	"strconv"
	"strings"
)

type mp4AudioBox struct {
	name      string
	data, end int64
}

func IsMP4AudioPath(path string) bool {
	path = strings.ToLower(path)
	return strings.HasSuffix(path, ".m4a") || strings.HasSuffix(path, ".mp4")
}

func MP4AudioHeaderPrefix(r io.ReaderAt, size int64) (AudioInfo, error) {
	return mp4AudioHeader(r, 0, size)
}

// Walk only the requested children. Payloads (notably mdat and cover art) are
// skipped, and declared box bounds never extend outside the parent.
func mp4AudioFind(r io.ReaderAt, parent mp4AudioBox, name string) mp4AudioBox {
	for pos, n := parent.data, 0; pos <= parent.end-8 && n < 4096; n++ {
		var b [16]byte
		if _, err := r.ReadAt(b[:8], pos); err != nil {
			break
		}
		size, head := uint64(binary.BigEndian.Uint32(b[:4])), int64(8)
		switch size {
		case 0:
			size = uint64(parent.end - pos)
		case 1:
			if pos > parent.end-16 {
				return mp4AudioBox{}
			}
			if _, err := r.ReadAt(b[8:], pos+8); err != nil {
				return mp4AudioBox{}
			}
			size, head = binary.BigEndian.Uint64(b[8:]), 16
		}
		if size < uint64(head) || size > uint64(parent.end-pos) {
			break
		}
		end := pos + int64(size)
		if string(b[4:8]) == name {
			return mp4AudioBox{name, pos + head, end}
		}
		pos = end
	}
	return mp4AudioBox{}
}

func mp4AudioRead(r io.ReaderAt, box mp4AudioBox, off int64, b []byte) bool {
	if off < 0 || off > box.end-box.data || int64(len(b)) > box.end-box.data-off {
		return false
	}
	_, err := r.ReadAt(b, box.data+off)
	return err == nil
}

func mp4AudioHeader(r io.ReaderAt, start, end int64) (AudioInfo, error) {
	moov := mp4AudioFind(r, mp4AudioBox{data: start, end: end}, "moov")
	// A partial moov can contain the sample rate but not the priming tag.
	var last [1]byte
	if moov.name == "" || !mp4AudioRead(r, moov, moov.end-moov.data-1, last[:]) {
		return AudioInfo{}, io.ErrUnexpectedEOF
	}
	for next, n := moov.data, 0; next < moov.end && n < 32; n++ {
		trak := mp4AudioFind(r, mp4AudioBox{data: next, end: moov.end}, "trak")
		if trak.name == "" {
			break
		}
		next = trak.end
		mdia := mp4AudioFind(r, trak, "mdia")
		var typ [4]byte
		if !mp4AudioRead(r, mp4AudioFind(r, mdia, "hdlr"), 8, typ[:]) || string(typ[:]) != "soun" {
			continue
		}
		header := mp4AudioFind(r, mdia, "mdhd")
		var h [32]byte
		if !mp4AudioRead(r, header, 0, h[:20]) {
			continue
		}
		var scale, units uint64
		switch h[0] {
		case 0:
			scale, units = uint64(binary.BigEndian.Uint32(h[12:])), uint64(binary.BigEndian.Uint32(h[16:]))
			if units == 0xffffffff {
				continue
			}
		case 1:
			if !mp4AudioRead(r, header, 0, h[:32]) {
				continue
			}
			scale, units = uint64(binary.BigEndian.Uint32(h[20:])), binary.BigEndian.Uint64(h[24:])
		default:
			continue
		}
		stsd := mp4AudioFind(r, mp4AudioFind(r, mp4AudioFind(r, mdia, "minf"), "stbl"), "stsd")
		if stsd.end-stsd.data < 8 {
			continue
		}
		entries := mp4AudioBox{data: stsd.data + 8, end: stsd.end}
		entry := mp4AudioFind(r, entries, "mp4a")
		alac := entry.name == ""
		if alac {
			entry = mp4AudioFind(r, entries, "alac")
		}
		var a [28]byte
		if !mp4AudioRead(r, entry, 0, a[:]) {
			continue
		}
		channels := int(binary.BigEndian.Uint16(a[16:]))
		rate := uint64(binary.BigEndian.Uint32(a[24:]) >> 16)
		depth := 0
		if alac {
			// Apple Lossless says it in its own box: the entry's 16 bits cannot hold a rate over 65,535 Hz.
			var c [28]byte // version and flags, then ALACSpecificConfig
			if mp4AudioRead(r, mp4AudioFind(r, mp4AudioBox{data: entry.data + 28, end: entry.end}, "alac"), 0, c[:]) {
				rate, depth, channels = uint64(binary.BigEndian.Uint32(c[24:])), int(c[9]), int(c[13])
			}
		}
		if rate < 8000 || channels == 0 || channels > 16 || scale == 0 || units == 0 {
			continue
		}
		hi, lo := bits.Mul64(units, rate)
		if hi >= scale {
			continue
		}
		samples, rem := bits.Div64(hi, lo, scale)
		if rem != 0 || samples/rate > 1e7 {
			continue
		}
		if alac {
			// Lossless: nothing to trim. Without it the deck had no length and no rate from the file, and a rekordbox
			// stick's ALAC track no large waveform. No timeline: offsetengine reads ALAC's own timing for that.
			return AudioInfo{Format: "alac", SampleRate: int(rate), Channels: channels, BitDepth: depth, Samples: samples, Duration: float64(samples) / float64(rate)}, nil
		}
		// Keep the container's full decoded sample count in trackData. Engine
		// compares it with the decoder's duration; priming only shifts the
		// grid/cue positions through EncodePerformance.
		prime := mp4AudioPriming(r, moov)
		if prime == 0 {
			prime = mp4EditListPriming(r, trak, scale, rate)
		}
		if samples <= uint64(prime) {
			continue
		}
		info := AudioInfo{Format: "aac", SampleRate: int(rate), Channels: channels, Samples: samples, Duration: float64(samples) / float64(rate), StartOffsetSamples: prime}
		info.Timeline.MP4 = readMP4Timing(r, start, end)
		info.Timeline.Parsed = info.Timeline.MP4.OK
		return info, nil
	}
	return AudioInfo{}, nil
}

func mp4AudioPriming(r io.ReaderAt, moov mp4AudioBox) int {
	meta := mp4AudioFind(r, mp4AudioFind(r, moov, "udta"), "meta")
	if meta.end-meta.data < 4 {
		return 0
	}
	meta.data += 4 // FullBox version and flags.
	ilst := mp4AudioFind(r, meta, "ilst")
	for next, n := ilst.data, 0; next < ilst.end && n < 256; n++ {
		item := mp4AudioFind(r, mp4AudioBox{data: next, end: ilst.end}, "----")
		if item.name == "" {
			break
		}
		next = item.end
		mean, name := mp4AudioFind(r, item, "mean"), mp4AudioFind(r, item, "name")
		var vendor [16]byte
		var tag [8]byte
		if !mp4AudioRead(r, mean, 4, vendor[:]) || string(vendor[:]) != "com.apple.iTunes" ||
			!mp4AudioRead(r, name, 4, tag[:]) || string(tag[:]) != "iTunSMPB" {
			continue
		}
		data := mp4AudioFind(r, item, "data")
		var value [256]byte
		n := data.end - data.data - 8 // type and locale
		if n <= 0 || n > int64(len(value)) || !mp4AudioRead(r, data, 8, value[:n]) {
			continue
		}
		words := strings.Fields(string(value[:n]))
		if len(words) >= 4 {
			if priming, err := strconv.ParseUint(words[1], 16, 16); err == nil && priming < 16384 {
				return int(priming)
			}
		}
	}
	return 0
}

// mp4ElstMaxEmpty bounds the leading empty edits mp4EditListPriming steps over.
const mp4ElstMaxEmpty = 8

// mp4EditListPriming is the priming an edit list hides: the media_time of its first edit that is
// not empty, the samples libavformat (Engine's decoder) skips before the first one it plays. A
// leading empty edit (media_time -1, an encoder's or an editor's lead-in) only moves the stream's
// timestamps; mov_fix_index steps over it and trims the next edit's media_time all the same, so
// it is stepped over here too (#318). rekordbox reads no edit list and plays those samples. 0: no
// edit list, an edit list of empty edits only, a first edit at media_time 0 (a remux), a rate
// other than 1.0, a malformed box, or a priming of 16384 samples or more.
func mp4EditListPriming(r io.ReaderAt, trak mp4AudioBox, scale, rate uint64) int {
	elst := mp4AudioFind(r, mp4AudioFind(r, trak, "edts"), "elst")
	var h [8]byte
	if !mp4AudioRead(r, elst, 0, h[:]) {
		return 0
	}
	version := h[0]
	count := binary.BigEndian.Uint32(h[4:8])
	if count == 0 || scale == 0 || rate == 0 {
		return 0
	}
	var entrySize int64
	switch version {
	case 0:
		entrySize = 12
	case 1:
		entrySize = 20
	default:
		return 0
	}
	payload := elst.end - elst.data - 8
	if payload < 0 || uint64(count) > uint64(payload)/uint64(entrySize) {
		return 0
	}
	var mt int64
	var rateInt, rateFrac int16
	for i := int64(0); ; i++ {
		if i >= int64(count) || i > mp4ElstMaxEmpty {
			return 0 // empty edits only, or more of them than any encoder writes
		}
		var e [20]byte
		if !mp4AudioRead(r, elst, 8+i*entrySize, e[:entrySize]) {
			return 0
		}
		if version == 0 {
			mt = int64(int32(binary.BigEndian.Uint32(e[4:8])))
			rateInt = int16(binary.BigEndian.Uint16(e[8:10]))
			rateFrac = int16(binary.BigEndian.Uint16(e[10:12]))
		} else {
			mt = int64(binary.BigEndian.Uint64(e[8:16]))
			rateInt = int16(binary.BigEndian.Uint16(e[16:18]))
			rateFrac = int16(binary.BigEndian.Uint16(e[18:20]))
		}
		if mt != -1 {
			break
		}
	}
	if mt <= 0 || rateInt != 1 || rateFrac != 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(mt), rate)
	if hi >= scale {
		return 0
	}
	priming, _ := bits.Div64(hi, lo, scale)
	if priming == 0 || priming >= 16384 {
		return 0
	}
	return int(priming)
}

// MP4Timing is the start-trim evidence of an MP4 audio track, for pkg/offsetengine. Each decoder decides from it on
// its own: FFmpeg lets the value parsed last win (an iTunSMPB in a udta after the trak overrides the edit list; one
// before it is overridden by the edit list), EngineX's import has preferred iTunSMPB.
type MP4Timing struct {
	OK             bool   // a sound track with a sample entry was found in a complete moov
	Codec          string // sample entry type, e.g. "mp4a", "alac"
	SampleRate     int
	SMPBPriming    int  // iTunSMPB priming, 0 when absent
	ElstPriming    int  // first non-empty edit's media_time in samples, 0 when absent
	EmptyEdits     int  // leading empty edits
	UdtaBeforeTrak bool // moov's udta comes before the sound trak
}

// ReadMP4Timing reads MP4Timing from container headers only.
func ReadMP4Timing(r io.ReaderAt, size int64) MP4Timing { return readMP4Timing(r, 0, size) }

func readMP4Timing(r io.ReaderAt, start, end int64) MP4Timing {
	var t MP4Timing
	moov := mp4AudioFind(r, mp4AudioBox{data: start, end: end}, "moov")
	var last [1]byte
	if moov.name == "" || !mp4AudioRead(r, moov, moov.end-moov.data-1, last[:]) {
		return t
	}
	for next, n := moov.data, 0; next < moov.end && n < 32; n++ {
		trak := mp4AudioFind(r, mp4AudioBox{data: next, end: moov.end}, "trak")
		if trak.name == "" {
			break
		}
		next = trak.end
		mdia := mp4AudioFind(r, trak, "mdia")
		var typ [4]byte
		if !mp4AudioRead(r, mp4AudioFind(r, mdia, "hdlr"), 8, typ[:]) || string(typ[:]) != "soun" {
			continue
		}
		header := mp4AudioFind(r, mdia, "mdhd")
		var h [32]byte
		if !mp4AudioRead(r, header, 0, h[:20]) {
			continue
		}
		var scale uint64
		if h[0] == 1 {
			if !mp4AudioRead(r, header, 0, h[:32]) {
				continue
			}
			scale = uint64(binary.BigEndian.Uint32(h[20:]))
		} else {
			scale = uint64(binary.BigEndian.Uint32(h[12:]))
		}
		stsd := mp4AudioFind(r, mp4AudioFind(r, mp4AudioFind(r, mdia, "minf"), "stbl"), "stsd")
		var e [36]byte
		if !mp4AudioRead(r, mp4AudioBox{data: stsd.data + 8, end: stsd.end}, 0, e[:]) {
			continue
		}
		t.Codec = string(e[4:8])
		t.SampleRate = int(binary.BigEndian.Uint32(e[32:36]) >> 16)
		t.OK = true
		t.SMPBPriming = mp4AudioPriming(r, moov)
		t.ElstPriming = mp4EditListPriming(r, trak, scale, uint64(t.SampleRate))
		elst := mp4AudioFind(r, mp4AudioFind(r, trak, "edts"), "elst")
		var eh [8]byte
		if mp4AudioRead(r, elst, 0, eh[:]) && (eh[0] == 0 || eh[0] == 1) {
			size := int64(12)
			if eh[0] == 1 {
				size = 20
			}
			count := int64(binary.BigEndian.Uint32(eh[4:8]))
			for i := int64(0); i < count && i <= mp4ElstMaxEmpty; i++ {
				var en [20]byte
				if !mp4AudioRead(r, elst, 8+i*size, en[:size]) {
					break
				}
				var mt int64
				if eh[0] == 0 {
					mt = int64(int32(binary.BigEndian.Uint32(en[4:8])))
				} else {
					mt = int64(binary.BigEndian.Uint64(en[8:16]))
				}
				if mt != -1 {
					break
				}
				t.EmptyEdits++
			}
		}
		if udta := mp4AudioFind(r, moov, "udta"); udta.name != "" {
			t.UdtaBeforeTrak = udta.data < trak.data
		}
		return t
	}
	return t
}
