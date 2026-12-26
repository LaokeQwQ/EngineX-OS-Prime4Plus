package audioheader

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

// mp3Mask matches FFmpeg's MP3_MASK (0xFFFE0CCF) in mpegaudiodecheader.h when
// verifying two consecutive MPEG audio frames.
const (
	mp3Mask         = 0xfffe0ccf
	mp3ScanWindow   = 64 * 1024
	mpaMaxFrameSize = 2884
	maxMP3Kbps      = 640
	lameDecoderPad  = 528 + 1 // FFmpeg libavformat/mp3dec.c: start_pad + 528 + 1
)

var mpaBitrateTab = [2][3][15]int{
	{
		{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448},
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},
	},
	{
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
	},
}

var mpaFreqTab = [3]int{44100, 48000, 32000}

// MP3Info describes the start of an MPEG stream. Engine's MP3 demuxer drops a
// valid Xing/Info tag and, for LAME/Lavf/Lavc, trims start_pad + 529. The
// analyzer's StartOffsetSamples and the legacy import offset below do not
// include a VBRI frame; pkg/offsetengine models its trim separately.
type MP3Info struct {
	SampleRate         int
	Channels           int
	Bitrate            int // kbps
	Samples            uint64
	Duration           float64
	MPEGVersion        int // 1, 2, or 25 (MPEG 2.5)
	Layer              int // 1, 2, or 3
	SamplesPerFrame    int
	HasXing            bool
	Tag                string // "Xing", "Info", "VBRI", or ""
	Encoder            string // 9-byte LAME extension encoder field (trimmed of trailing NULs)
	LAMEApplied        bool   // true when Encoder starts with "LAME", "Lavf", or "Lavc"
	EncoderDelay       int    // 12-bit start_pad
	EndPadding         int    // 12-bit end_pad
	StartOffsetSamples int    // what Engine's decoder leaves out at the start; pkg/analyzer's plays it (>= 0)
	// RekordboxOffsetSamples preserves the pre-offsetengine #318 heuristic
	// (Lavc/Lavf omit the tag). It is a fallback, not the measured offset:
	// callers importing positions use offsetengine.RekordboxOffset instead.
	RekordboxOffsetSamples int
	OffsetClass            string // "", "xing:<samples>", or "lame:<samples>"

	// Structural facts for pkg/offsetengine. They do not change any value above.
	RBMapStart      int    // last change of rekordbox's four-field MPEG key in frames 0..3, including the tag
	RBMapKnown      bool   // complete, consecutive prefix with a common sample clock and at least one audio frame
	TagFrameSamples int    // samples of the leading Xing/Info/VBRI tag frame (0 when there is none)
	CRCProtected    bool   // the first frame header has the MPEG CRC flag set
	TagCRC          string // LAME-style tag CRC: "valid", "valid190" (FFmpeg mp3enc's fixed 190 bytes), "invalid", or "" without an extension
	VBRIDelay       int    // the VBRI header's delay field (unused by FFmpeg)
	// JunkBytes: bytes between the ID3v2 tag and the first MPEG frame FFmpeg's resync accepts (a frame whose header
	// matches the next one under MP3_MASK). FFmpeg then parses no Xing/Info/LAME tag (it looks only at the exact
	// post-ID3 offset). If the accepted frame is the tag frame, it is decoded as silent audio (trim 0); if the tag
	// frame's header differs from the audio frames' (Lavc writes stereo mode on a joint-stereo stream), the resync
	// skips it with the junk (trim = one frame). No gapless delay either way (stock lavf58, E-R8-1).
	JunkBytes      int
	JunkTag        string
	JunkTagSkipped bool // the tag frame lies in the skipped bytes (its header differs from the audio frames)
}

type mpegHeader struct {
	version    int
	lsf        int
	layer      int
	sampleRate int
	bitrate    int // kbps
	channels   int
	frameSize  int
	spf        int
	sideInfo   int
}

func decodeMPEGHeader(h uint32) (mpegHeader, bool) {
	if h&0xffe00000 != 0xffe00000 {
		return mpegHeader{}, false
	}
	verBits := (h >> 19) & 3
	if verBits == 1 {
		return mpegHeader{}, false
	}
	layerBits := (h >> 17) & 3
	if layerBits == 0 {
		return mpegHeader{}, false
	}
	bitrateIdx := (h >> 12) & 0xf
	if bitrateIdx == 0 || bitrateIdx == 0xf {
		return mpegHeader{}, false
	}
	srIdx := (h >> 10) & 3
	if srIdx == 3 {
		return mpegHeader{}, false
	}

	var m mpegHeader
	var mpeg25 int
	switch verBits {
	case 3:
		m.version, m.lsf, mpeg25 = 1, 0, 0
	case 2:
		m.version, m.lsf, mpeg25 = 2, 1, 0
	default:
		m.version, m.lsf, mpeg25 = 25, 1, 1
	}
	m.layer = int(4 - layerBits)
	m.sampleRate = mpaFreqTab[srIdx] >> (m.lsf + mpeg25)
	if m.sampleRate <= 0 {
		return mpegHeader{}, false
	}
	padding := int((h >> 9) & 1)
	if (h>>6)&3 == 3 {
		m.channels = 1
	} else {
		m.channels = 2
	}
	m.bitrate = mpaBitrateTab[m.lsf][m.layer-1][bitrateIdx]
	if m.bitrate == 0 {
		return mpegHeader{}, false
	}
	switch m.layer {
	case 1:
		m.frameSize = ((m.bitrate*12000)/m.sampleRate + padding) * 4
		m.spf = 384
	case 2:
		m.frameSize = (m.bitrate*144000)/m.sampleRate + padding
		m.spf = 1152
	default:
		m.frameSize = (m.bitrate*144000)/(m.sampleRate<<m.lsf) + padding
		if m.lsf == 0 {
			m.spf = 1152
		} else {
			m.spf = 576
		}
	}
	if m.frameSize < 4 {
		return mpegHeader{}, false
	}
	if m.lsf == 0 {
		if m.channels == 1 {
			m.sideInfo = 17
		} else {
			m.sideInfo = 32
		}
	} else {
		if m.channels == 1 {
			m.sideInfo = 9
		} else {
			m.sideInfo = 17
		}
	}
	return m, true
}

// LayerIIIFrame reads the bitrate (kbps), sample rate (Hz) and total size
// (bytes) from one MPEG-1, MPEG-2 or MPEG-2.5 Layer III frame header.
// It does not scan for sync or validate the audio payload.
func LayerIIIFrame(h uint32) (kbps, sampleRate, frameSize int, ok bool) {
	m, ok := decodeMPEGHeader(h)
	if !ok || m.layer != 3 {
		return 0, 0, 0, false
	}
	return m.bitrate, m.sampleRate, m.frameSize, true
}

// OpenMP3 inspects the MP3 header at path without decoding audio frames.
func OpenMP3(path string) (MP3Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return MP3Info{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return MP3Info{}, err
	}
	return ReadMP3(f, st.Size())
}

// PeekMP3StartOffset inspects the first post-ID3 MPEG frame in br without
// consuming bytes and returns the number of leading decoded PCM samples
// FFmpeg/Engine trims (Xing/Info frame samples plus LAME/Lavf/Lavc start_pad + 529).
func PeekMP3StartOffset(br *bufio.Reader) int {
	hdr, _ := br.Peek(4)
	if len(hdr) < 4 {
		return 0
	}
	if _, ok := decodeMPEGHeader(binary.BigEndian.Uint32(hdr)); !ok {
		return peekJunkTagSkip(br)
	}
	f, ok := decodeMPEGHeader(binary.BigEndian.Uint32(hdr))
	if !ok || f.layer != 3 {
		return 0
	}
	crcProtected := binary.BigEndian.Uint32(hdr)&0x10000 == 0
	frame, _ := br.Peek(f.frameSize)
	if len(frame) < f.frameSize {
		return 0
	}
	p, _, ok := findXingInfo(frame, f, crcProtected)
	if !ok {
		// FFmpeg's mp3_parse_vbri_tag: a version-1 VBRI header with a frame or byte count makes the demuxer seek past
		// the whole frame, so Engine never decodes it (stock lavf58 measured, offset-engine H2). Without this the
		// analyzer's grid sits one frame late on Fraunhofer VBR files.
		if _, ok := findVBRI(frame, f, crcProtected); ok {
			return f.spf
		}
		return 0
	}
	flags := binary.BigEndian.Uint32(frame[p+4 : p+8])
	p += 8
	var frames, headerFilesize uint32
	fieldsOK := true
	if flags&0x01 != 0 {
		if p+4 <= len(frame) {
			frames = binary.BigEndian.Uint32(frame[p : p+4])
			p += 4
		} else {
			fieldsOK = false
		}
	}
	if fieldsOK && flags&0x02 != 0 {
		if p+4 <= len(frame) {
			headerFilesize = binary.BigEndian.Uint32(frame[p : p+4])
			p += 4
		} else {
			fieldsOK = false
		}
	}
	if fieldsOK && flags&0x04 != 0 {
		if p+100 <= len(frame) {
			p += 100
		} else {
			fieldsOK = false
		}
	}
	if fieldsOK && flags&0x08 != 0 {
		if p+4 <= len(frame) {
			p += 4
		} else {
			fieldsOK = false
		}
	}
	lameSkip := 0
	if fieldsOK && p+24 <= len(frame) {
		prefix := string(frame[p : p+4])
		if prefix == "LAME" || prefix == "Lavf" || prefix == "Lavc" {
			v := uint32(frame[p+21])<<16 | uint32(frame[p+22])<<8 | uint32(frame[p+23])
			lameSkip = int(v>>12) + lameDecoderPad
		}
	}
	if frames == 0 && headerFilesize == 0 {
		return lameSkip
	}
	return f.spf + lameSkip
}

// ReadMP3 skips any leading ID3v2 tags, parses a leading Layer III Xing/Info +
// LAME tag frame using FFmpeg 7.1's mp3_parse_info_tag rules, and validates the
// audio stream header. Encoder names in ID3 tags or audio ancillary data are
// ignored when no Xing/Info tag frame is present.
func ReadMP3(r io.ReadSeeker, size int64) (MP3Info, error) {
	if size < 4 {
		return MP3Info{}, errors.New("mp3: file too short")
	}
	off, err := SkipID3SeekerNoPadding(r, size)
	if err != nil {
		return MP3Info{}, err
	}
	if size-off < 4 {
		return MP3Info{}, errors.New("mp3: missing MPEG frame")
	}

	var (
		info     MP3Info
		vbrFrame mpegHeader
		xingSkip int
		lameSkip int
		vbrKbps  int
		frames   uint32
	)

	// Match FFmpeg's mp3_read_header -> mp3_parse_vbr_tags at exact post-ID3 offset.
	var firstHdr [4]byte
	if _, err := io.ReadFull(r, firstHdr[:]); err != nil {
		return MP3Info{}, err
	}
	if f, ok := decodeMPEGHeader(binary.BigEndian.Uint32(firstHdr[:])); ok && f.layer == 3 && off+int64(f.frameSize) <= size {
		info.CRCProtected = binary.BigEndian.Uint32(firstHdr[:])&0x10000 == 0
		frame := make([]byte, f.frameSize)
		copy(frame, firstHdr[:])
		if _, err := io.ReadFull(r, frame[4:]); err != nil {
			return MP3Info{}, err
		}
		p, tag, foundTag := findXingInfo(frame, f, info.CRCProtected)
		if foundTag {
			isCBR := tag == "Info"
			flags := binary.BigEndian.Uint32(frame[p+4 : p+8])
			p += 8
			var headerFilesize uint32
			fieldsOK := true
			if flags&0x01 != 0 {
				if p+4 <= len(frame) {
					frames = binary.BigEndian.Uint32(frame[p : p+4])
					p += 4
				} else {
					fieldsOK = false
				}
			}
			if fieldsOK && flags&0x02 != 0 {
				if p+4 <= len(frame) {
					headerFilesize = binary.BigEndian.Uint32(frame[p : p+4])
					p += 4
				} else {
					fieldsOK = false
				}
			}
			fsize := uint64(size - off)
			if fsize > 0 && headerFilesize > 0 {
				lo := min(fsize, uint64(headerFilesize))
				delta := max(fsize, uint64(headerFilesize)) - lo
				if fsize > uint64(headerFilesize) && delta > lo>>4 {
					frames = 0
				}
			}
			if fieldsOK && flags&0x04 != 0 {
				if p+100 <= len(frame) {
					p += 100
				} else {
					fieldsOK = false
				}
			}
			if fieldsOK && flags&0x08 != 0 {
				if p+4 <= len(frame) {
					p += 4
				} else {
					fieldsOK = false
				}
			}
			if fieldsOK && p+24 <= len(frame) {
				ver := frame[p : p+9]
				info.Encoder = strings.TrimRight(string(ver), "\x00")
				prefix := string(ver[:4])
				if prefix == "LAME" || prefix == "Lavf" || prefix == "Lavc" {
					v := uint32(frame[p+21])<<16 | uint32(frame[p+22])<<8 | uint32(frame[p+23])
					info.EncoderDelay = int(v >> 12)
					info.EndPadding = int(v & 0xfff)
					info.LAMEApplied = true
					lameSkip = info.EncoderDelay + lameDecoderPad
				}
				if p+36 <= len(frame) {
					info.TagCRC = lameTagCRC(frame, p)
				}
			}
			if frames != 0 || headerFilesize != 0 {
				info.HasXing = true
				info.Tag = tag
				vbrFrame = f
				xingSkip = f.spf
				if !isCBR && frames != 0 {
					audioBytes := uint64(headerFilesize)
					if audioBytes == 0 {
						audioBytes = uint64(size - off - int64(f.frameSize))
					}
					vbrKbps = computeVBRKbps(audioBytes, frames, f.spf, f.sampleRate)
				}
			}
		} else if vbriPos, ok := findVBRI(frame, f, info.CRCProtected); ok {
			version := binary.BigEndian.Uint16(frame[vbriPos+4 : vbriPos+6])
			vbriBytes := uint64(binary.BigEndian.Uint32(frame[vbriPos+10 : vbriPos+14]))
			vbriFrames := uint64(binary.BigEndian.Uint32(frame[vbriPos+14 : vbriPos+18]))
			minFrame := uint64(minMPEGFrameSize(f.lsf, f.layer, f.sampleRate))
			actualAudioSize := uint64(0)
			if size > off {
				actualAudioSize = uint64(size - off)
			}
			maxFrames := actualAudioSize / minFrame
			if version == 1 &&
				actualAudioSize >= uint64(f.frameSize) &&
				vbriFrames > 0 && vbriFrames <= maxFrames &&
				vbriBytes > 0 && vbriBytes <= actualAudioSize &&
				vbriBytes >= vbriFrames*minFrame &&
				uint64(vbriFrames)*uint64(f.spf)/uint64(f.sampleRate) <= 1e7 {
				info.Tag = "VBRI"
				info.VBRIDelay = int(binary.BigEndian.Uint16(frame[vbriPos+6 : vbriPos+8]))
				vbrFrame = f
				frames = uint32(vbriFrames)
				vbrKbps = computeVBRKbps(vbriBytes, frames, f.spf, f.sampleRate)
			}
		}
	}

	tagSize := int64(vbrFrame.frameSize)
	if _, err := r.Seek(off+tagSize, io.SeekStart); err != nil {
		return MP3Info{}, err
	}
	rem := size - off - tagSize
	if rem == 0 && (info.HasXing || info.Tag == "VBRI") {
		return finalizeMP3Info(info, vbrFrame, vbrKbps, xingSkip, lameSkip, frames, size), nil
	}
	winLen := int(min(rem, int64(mp3ScanWindow+mpaMaxFrameSize+4)))
	if winLen < 4 {
		return MP3Info{}, errors.New("mp3: no valid MPEG audio frame")
	}
	win := make([]byte, winLen)
	if _, err := io.ReadFull(r, win); err != nil {
		return MP3Info{}, err
	}

	if tagSize != 0 {
		// Frame zero was already read in full. Use the same bounded window
		// for the next three frames, before any demuxer resynchronization.
		info.RBMapStart, info.RBMapKnown = rbMapStart(binary.BigEndian.Uint32(firstHdr[:]), win)
		off += tagSize
	}

	for i := 0; i+4 <= len(win) && i < mp3ScanWindow; i++ {
		h1 := binary.BigEndian.Uint32(win[i : i+4])
		f1, ok := decodeMPEGHeader(h1)
		if !ok {
			continue
		}
		next := i + f1.frameSize
		if next+4 <= len(win) {
			if i == 0 && off+int64(next)+128 == size && string(win[next:next+3]) == "TAG" {
				return finalizeMP3Info(info, f1, vbrKbps, xingSkip, lameSkip, frames, size), nil
			}
			h2 := binary.BigEndian.Uint32(win[next : next+4])
			if _, ok2 := decodeMPEGHeader(h2); ok2 && (h1&mp3Mask) == (h2&mp3Mask) {
				if i > 0 && info.Tag == "" {
					info.JunkBytes = i
					if t := frameTagWithCRC(win[i:next], f1, info.CRCProtected); t != "" {
						info.JunkTag = t // the resync lands on the tag frame: FFmpeg decodes it as (silent) audio
					} else if t := skippedTag(win[:i]); t != "" {
						info.JunkTag, info.JunkTagSkipped = t, true // the resync skipped a tag frame whose header differs
					}
				}
				return finalizeMP3Info(info, f1, vbrKbps, xingSkip, lameSkip, frames, size), nil
			}
		} else if i == 0 && off+int64(next) == size {
			return finalizeMP3Info(info, f1, vbrKbps, xingSkip, lameSkip, frames, size), nil
		}
	}
	return MP3Info{}, errors.New("mp3: failed to find valid MPEG audio frames")
}

// rbMapStart walks from a complete leading tag, never scanning through junk.
// The version, layer, sample-rate index and channel mode bits matter; bitrate,
// padding, protection and mode extension do not. A mixed clock/layer still
// records the last restart, but does not justify a single sample offset.
func rbMapStart(tag uint32, audio []byte) (start int, known bool) {
	const timing = 3<<19 | 3<<17 | 3<<10
	const key = timing | 3<<6
	prev, stable := tag, true
	for i := 1; i < 4; i++ {
		if len(audio) == 0 || len(audio) == 128 && string(audio[:3]) == "TAG" {
			return start, stable && i > 1 // clean short stream, with or without ID3v1
		}
		if len(audio) < 4 {
			return start, false
		}
		h := binary.BigEndian.Uint32(audio)
		frame, ok := decodeMPEGHeader(h)
		if !ok || frame.frameSize > len(audio) {
			return start, false
		}
		if (prev^h)&key != 0 {
			start = i
			if (prev^h)&timing != 0 {
				stable = false
			}
		}
		prev, audio = h, audio[frame.frameSize:]
	}
	return start, stable
}

func minMPEGFrameSize(lsf, layer, sampleRate int) int {
	if layer < 1 || layer > 3 || lsf < 0 || lsf > 1 || sampleRate <= 0 {
		return 24
	}
	minBitrate := mpaBitrateTab[lsf][layer-1][1]
	minSize := (minBitrate * 144000) / (sampleRate << lsf)
	if minSize < 24 {
		return 24
	}
	return minSize
}

func computeVBRKbps(audioBytes uint64, frames uint32, spf, sampleRate int) int {
	if frames == 0 || spf <= 0 || sampleRate <= 0 || audioBytes == 0 {
		return 0
	}
	minBytes := uint64(frames) * 24
	maxBytes := uint64(frames) * mpaMaxFrameSize
	if audioBytes < minBytes || audioBytes > maxBytes {
		return 0
	}
	denom := uint64(frames) * uint64(spf) * 1000
	if denom == 0 {
		return 0
	}
	if audioBytes > (math.MaxUint64-denom/2)/(8*uint64(sampleRate)) {
		return 0
	}
	kbps := (audioBytes*8*uint64(sampleRate) + denom/2) / denom
	if kbps < 1 || kbps > maxMP3Kbps {
		return 0
	}
	return int(kbps)
}

func finalizeMP3Info(info MP3Info, audio mpegHeader, vbrKbps, xingSkip, lameSkip int, frames uint32, size int64) MP3Info {
	info.SampleRate = audio.sampleRate
	info.Channels = audio.channels
	info.Bitrate = audio.bitrate
	if vbrKbps > 0 {
		info.Bitrate = vbrKbps
	}
	info.MPEGVersion = audio.version
	info.Layer = audio.layer
	info.SamplesPerFrame = audio.spf
	if frames > 0 && audio.sampleRate > 0 {
		minFrame := uint64(minMPEGFrameSize(audio.lsf, audio.layer, audio.sampleRate))
		if (size > 0 && uint64(frames) > uint64(size)/minFrame) || uint64(frames)*uint64(audio.spf)/uint64(audio.sampleRate) > 1e7 {
			frames = 0
		} else {
			info.Samples = uint64(frames) * uint64(audio.spf)
			info.Duration = float64(info.Samples) / float64(audio.sampleRate)
		}
	}
	info.TagFrameSamples = 0
	if info.HasXing || info.Tag == "VBRI" {
		info.TagFrameSamples = audio.spf // the tag frame has the stream's MPEG version, so its frame length
	}
	info.StartOffsetSamples = xingSkip + lameSkip
	if info.LAMEApplied && !strings.HasPrefix(info.Encoder, "LAME") {
		info.RekordboxOffsetSamples = lameSkip
	} else {
		info.RekordboxOffsetSamples = info.StartOffsetSamples
	}
	if info.StartOffsetSamples > 0 {
		if info.LAMEApplied {
			info.OffsetClass = fmt.Sprintf("lame:%d", info.StartOffsetSamples)
		} else if info.HasXing {
			info.OffsetClass = fmt.Sprintf("xing:%d", info.StartOffsetSamples)
		}
	}
	return info
}

// lameTagCRC checks the 16-bit tag CRC at ext+34 of a Xing/Info frame. LAME covers every byte before the CRC field;
// FFmpeg's mp3enc covers a fixed 190 bytes (with the field still zero), which differs for mono and MPEG-2 frames.
func lameTagCRC(frame []byte, ext int) string {
	stored := binary.BigEndian.Uint16(frame[ext+34 : ext+36])
	if crc16ARC(frame[:ext+34], 0) == stored {
		return "valid"
	}
	if len(frame) >= 190 {
		var buf [190]byte
		copy(buf[:], frame[:190])
		if ext+36 <= 190 {
			buf[ext+34], buf[ext+35] = 0, 0
		}
		if crc16ARC(buf[:], 0) == stored {
			return "valid190"
		}
	}
	return "invalid"
}

// crc16ARC is CRC-16/ARC (polynomial 0xA001 reflected), the LAME tag CRC.
func crc16ARC(b []byte, crc uint16) uint16 {
	for _, c := range b {
		crc ^= uint16(c)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

// skippedTag returns the tag of a Layer III tag frame that starts inside the skipped bytes b, or "".
func skippedTag(b []byte) string {
	for j := 0; j+4 <= len(b); j++ {
		f, ok := decodeMPEGHeader(binary.BigEndian.Uint32(b[j:]))
		if !ok || f.layer != 3 {
			continue
		}
		end := min(len(b), j+f.frameSize)
		if t := frameTag(b[j:end], f); t != "" {
			return t
		}
	}
	return ""
}

// frameTag returns "Xing", "Info" or "VBRI" when the Layer III frame (starting at frame[0]) carries that tag.
func frameTag(frame []byte, f mpegHeader) string {
	return frameTagWithCRC(frame, f, false)
}

func frameTagWithCRC(frame []byte, f mpegHeader, crcProtected bool) string {
	if f.layer != 3 {
		return ""
	}
	if _, tag, ok := findXingInfo(frame, f, crcProtected); ok {
		return tag
	}
	if _, ok := findVBRI(frame, f, crcProtected); ok {
		return "VBRI"
	}
	return ""
}

func findXingInfo(frame []byte, f mpegHeader, crcProtected bool) (int, string, bool) {
	positions := []int{4 + f.sideInfo}
	if crcProtected {
		positions = append(positions, 4+2+f.sideInfo)
	}
	for _, p := range positions {
		if p+8 <= len(frame) {
			tag := string(frame[p : p+4])
			if tag == "Xing" || tag == "Info" {
				return p, tag, true
			}
		}
	}
	return 0, "", false
}

func findVBRI(frame []byte, f mpegHeader, crcProtected bool) (int, bool) {
	positions := []int{36}
	if crcProtected {
		positions = append(positions, 38)
	}
	for _, p := range positions {
		if p+26 <= len(frame) && string(frame[p:p+4]) == "VBRI" && binary.BigEndian.Uint16(frame[p+4:p+6]) == 1 &&
			(binary.BigEndian.Uint32(frame[p+10:p+14]) != 0 || binary.BigEndian.Uint32(frame[p+14:p+18]) != 0) {
			return p, true
		}
	}
	return 0, false
}

// peekJunkTagSkip handles junk before the first frame within the reader's buffer: FFmpeg's resync accepts the first
// frame whose header matches the next one (MP3_MASK) and skips a tag frame whose header differs, so Engine never
// decodes it, while go-mp3 does. It returns that tag frame's samples, or 0 (no junk tag frame, or the resync lands
// on the tag frame and Engine decodes it as silent audio too).
func peekJunkTagSkip(br *bufio.Reader) int {
	win, _ := br.Peek(br.Size())
	for i := 0; i+4 <= len(win); i++ {
		h1 := binary.BigEndian.Uint32(win[i:])
		f1, ok := decodeMPEGHeader(h1)
		if !ok {
			continue
		}
		next := i + f1.frameSize
		if next+4 > len(win) {
			return 0
		}
		h2 := binary.BigEndian.Uint32(win[next:])
		if _, ok2 := decodeMPEGHeader(h2); !ok2 || h1&mp3Mask != h2&mp3Mask {
			continue
		}
		if frameTag(win[i:next], f1) != "" {
			return 0
		}
		for j := 0; j+4 <= i; j++ {
			fj, ok := decodeMPEGHeader(binary.BigEndian.Uint32(win[j:]))
			if ok && fj.layer == 3 && frameTag(win[j:min(i, j+fj.frameSize)], fj) != "" {
				return fj.spf
			}
		}
		return 0
	}
	return 0
}
