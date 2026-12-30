package analyzer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"

	"github.com/Cd1s/EngineX-OS/internal/audioheader"
)

// ComingHead is what the beginning of a song's file says of the whole, for a song that is still being downloaded.
type ComingHead struct {
	Format        string // mp3, flac, wav, aiff
	Rate          int
	Channels      int
	Bits          int   // of a lossless file; 0: MP3
	Float         bool  // the samples are floating point
	Frames        int64 // how many sample frames Engine plays of the whole file
	Shift         int64 // Engine's place = FFmpeg's place + Shift (TimelineInfo)
	FramesCounted bool  // Frames is not said by the file: it is what Engine takes for it, from the size and the bit rate of the first frames
}

var (
	// ErrComingMore: the bytes that are here do not say it yet.
	ErrComingMore = errors.New("analyzer: more of the song's beginning is needed")
	// ErrComingUnfit: the beginning cannot say how long the song is or where Engine begins it. It has to be whole first.
	ErrComingUnfit = errors.New("analyzer: this song has to be whole before it can be played")
)

// comingProbe is how much behind the leading tags has to be here: more than ProbeTimeline and audioheader.ReadMP3 look at.
const comingProbe = 160 << 10

// comingHeadMost: a head (tags with a cover picture) longer than this is not waited for.
const comingHeadMost = 16 << 20

// ReadComingHead reads the beginning of a file of size bytes, of which the first here bytes are there. It takes only files that say how
// long they are and that Engine begins at a place that is known to the sample.
func ReadComingHead(f io.ReaderAt, here, size int64) (ComingHead, error) {
	part := &comingPart{f: f, here: here, size: size}
	start, err := part.behindTags()
	if err != nil {
		return ComingHead{}, err
	}
	if here < min(size, start+comingProbe) {
		return ComingHead{}, ErrComingMore
	}
	t, err := ProbeTimelineReader(part)
	switch {
	case part.missed:
		return ComingHead{}, ErrComingMore
	case err != nil || !t.Exact:
		return ComingHead{}, ErrComingUnfit
	}
	h := ComingHead{Format: t.Format, Shift: t.FFmpegToEngineSamples}
	switch t.Format {
	case "mp3":
		err = h.mp3(part, start)
	case "flac":
		err = h.flac(part, start)
	case "wav":
		err = h.wav(part)
	case "aiff":
		err = h.aiff(part)
	default:
		err = ErrComingUnfit
	}
	if part.missed {
		return ComingHead{}, ErrComingMore
	}
	if err != nil || h.Rate < 8000 || h.Rate > 192000 || h.Channels < 1 || h.Channels > 2 || h.Frames <= 0 || h.Frames > 1<<40 {
		return ComingHead{}, ErrComingUnfit
	}
	return h, nil
}

// comingPart is a file whose end is not there. A read of the missing part fails and is noted, except for the last 160 bytes, where an MP3
// can have a tag: those read as zeros, "no tag". Nothing here is worked out from such a tag.
type comingPart struct {
	f              io.ReaderAt
	here, size, at int64
	missed         bool
}

func (p *comingPart) Seek(to int64, from int) (int64, error) {
	switch from {
	case io.SeekCurrent:
		to += p.at
	case io.SeekEnd:
		to += p.size
	}
	if to < 0 {
		return 0, errors.New("analyzer: seek before the start")
	}
	p.at = to
	return to, nil
}

func (p *comingPart) Read(b []byte) (int, error) {
	if p.at >= p.size {
		return 0, io.EOF
	}
	b = b[:min(int64(len(b)), p.size-p.at)]
	if p.at >= p.here {
		if p.at < p.size-160 {
			p.missed = true
			return 0, io.ErrUnexpectedEOF
		}
		clear(b)
		p.at += int64(len(b))
		return len(b), nil
	}
	n, err := p.f.ReadAt(b[:min(int64(len(b)), p.here-p.at)], p.at)
	p.at += int64(n)
	if n > 0 {
		err = nil
	}
	return n, err
}

// behindTags is where the sound's own bytes begin, behind the ID3v2 tags.
func (p *comingPart) behindTags() (int64, error) {
	at := int64(0)
	for tags := 0; tags < 16; tags++ {
		var h [10]byte
		if at+10 > p.size {
			return at, nil
		}
		if at+10 > p.here {
			return 0, ErrComingMore
		}
		if _, err := p.f.ReadAt(h[:], at); err != nil {
			return 0, ErrComingUnfit
		}
		if string(h[:3]) != "ID3" || (h[6]|h[7]|h[8]|h[9])&0x80 != 0 {
			return at, nil
		}
		at += 10 + (int64(h[6])<<21 | int64(h[7])<<14 | int64(h[8])<<7 | int64(h[9]))
		if h[5]&0x10 != 0 {
			at += 10
		}
		if at > comingHeadMost {
			return 0, ErrComingUnfit
		}
	}
	return 0, ErrComingUnfit
}

// decoderPad: the 528 samples of the MPEG decoder and one more that FFmpeg leaves out beside an encoder's own delay.
const decoderPad = 529

// mp3 counts as libavformat 58 does (mp3_parse_info_tag): with a Xing/Info tag of LAME, Lavf or Lavc the encoder's delay goes off at the
// start and its padding at the end; a VBRI tag or a Xing tag without that says the frames alone.
func (h *ComingHead) mp3(p *comingPart, start int64) error {
	if _, err := p.Seek(0, io.SeekStart); err != nil {
		return err
	}
	m, err := audioheader.ReadMP3(p, p.size)
	if err != nil || m.Layer != 3 || m.JunkBytes != 0 || h.Shift != 0 {
		return ErrComingUnfit
	}
	h.Rate, h.Channels = m.SampleRate, m.Channels
	frames, constant, err := p.mpegFrames(start, m)
	if err != nil {
		return err
	}
	if frames == 0 { // no tag says how many
		if !constant {
			return ErrComingUnfit
		}
		// Engine, too, takes the file for as long as its size and the bit rate of its beginning make it, whatever follows: a picture tag at the end
		// is silence there, and a song that changes to a lower rate is cut (FFmpeg's estimate_timings_from_bit_rate; read in the real Engine's
		// library after a LOAD of the whole file). The same number here: what a deck plays and what Engine keeps is not another thing because
		// the song came in this way.
		rate := int64(m.Bitrate) * 1000
		h.Frames, h.FramesCounted = ((p.size-start)*8*int64(m.SampleRate)+rate/2)/rate, true
		return nil
	}
	h.Frames = frames * int64(m.SamplesPerFrame)
	if m.HasXing && m.LAMEApplied {
		h.Frames -= int64(m.EncoderDelay) + decoderPad
		h.Frames -= max(0, int64(m.EndPadding)-decoderPad)
	}
	return nil
}

// mpegFrames reads what the leading tag says of the number of frames (0: no tag, or one without a number), and walks the frames that are
// here: whether all have the same bit rate, 128 kbit/s or more (an encoder that changes it begins with less in a quiet beginning).
func (p *comingPart) mpegFrames(start int64, m audioheader.MP3Info) (tagged int64, constant bool, err error) {
	buf := make([]byte, comingProbe)
	n, err := p.f.ReadAt(buf[:min(comingProbe, p.here-start)], start)
	if err != nil && err != io.EOF {
		return 0, false, err
	}
	buf = buf[:n]
	if len(buf) < 4 {
		return 0, false, ErrComingUnfit
	}
	if m.Tag != "" {
		_, _, size, ok := audioheader.LayerIIIFrame(binary.BigEndian.Uint32(buf))
		if !ok || size > len(buf) {
			return 0, false, ErrComingUnfit
		}
		first := buf[:size]
		if m.Tag == "VBRI" {
			if i := bytes.Index(first, []byte("VBRI")); i > 0 && i+18 <= len(first) {
				return int64(binary.BigEndian.Uint32(first[i+14:])), false, nil
			}
			return 0, false, ErrComingUnfit
		}
		i := bytes.Index(first, []byte(m.Tag))
		if i < 0 || i+12 > len(first) || first[i+7]&1 == 0 {
			return 0, false, ErrComingUnfit // a tag that does not say how many: FFmpeg guesses the length then, and Engine counts
		}
		if first[i+7]&2 != 0 && i+16 <= len(first) { // FFmpeg does not believe the number when the file is longer than the tag says
			if said, is := int64(binary.BigEndian.Uint32(first[i+12:])), p.size-start; said != 0 && is > said && is-said > said>>4 {
				return 0, false, ErrComingUnfit
			}
		}
		return int64(binary.BigEndian.Uint32(first[i+8:])), false, nil
	}
	if f, ok := parseMP3Header(buf); !ok || hasMP3TagFrame(buf[:min(f.frameBytes, len(buf))], f) {
		return 0, false, ErrComingUnfit // a tag that says nothing: FFmpeg plays its frame, less the encoder's delay
	}
	count := 0
	for at := 0; at+4 <= len(buf); count++ {
		kbps, rate, size, ok := audioheader.LayerIIIFrame(binary.BigEndian.Uint32(buf[at:]))
		if !ok || rate != m.SampleRate || kbps != m.Bitrate || kbps < 128 {
			return 0, false, nil
		}
		at += size
	}
	return 0, count > 100, nil
}

func (h *ComingHead) flac(p *comingPart, start int64) error {
	var b [42]byte
	if _, err := p.Seek(start, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.ReadFull(p, b[:]); err != nil || string(b[:4]) != "fLaC" || b[4]&0x7f != 0 {
		return ErrComingUnfit
	}
	v := binary.BigEndian.Uint64(b[18:]) // 20 bits rate, 3 channels - 1, 5 bits - 1, 36 samples
	h.Rate, h.Channels, h.Bits, h.Frames = int(v>>44), int(v>>41&7)+1, int(v>>36&31)+1, int64(v&(1<<36-1))
	return nil
}

func (h *ComingHead) wav(p *comingPart) error {
	return p.chunks(12, binary.LittleEndian, func(id string, size int64, body io.Reader) error {
		switch id {
		case "fmt ":
			b := make([]byte, min(size, 40))
			if _, err := io.ReadFull(body, b); err != nil || len(b) < 16 {
				return ErrComingUnfit
			}
			tag := binary.LittleEndian.Uint16(b)
			if tag == wavFormatExtensible && len(b) == 40 {
				tag = binary.LittleEndian.Uint16(b[24:])
			}
			h.Channels, h.Rate, h.Bits = int(binary.LittleEndian.Uint16(b[2:])), int(binary.LittleEndian.Uint32(b[4:])), int(binary.LittleEndian.Uint16(b[14:]))
			h.Float = tag == wavFormatFloat
			if tag != wavFormatPCM && tag != wavFormatFloat || h.Channels < 1 || h.Channels > 2 || h.Bits < 8 ||
				int(binary.LittleEndian.Uint16(b[12:])) != h.Channels*h.Bits/8 {
				return ErrComingUnfit
			}
		case "data":
			if h.Bits == 0 {
				return ErrComingUnfit
			}
			h.Frames = size / int64(h.Channels*h.Bits/8)
			return io.EOF
		}
		return nil
	})
}

func (h *ComingHead) aiff(p *comingPart) error {
	return p.chunks(12, binary.BigEndian, func(id string, size int64, body io.Reader) error {
		switch id {
		case "COMM":
			b := make([]byte, min(size, 22))
			if _, err := io.ReadFull(body, b); err != nil || len(b) < 18 {
				return ErrComingUnfit
			}
			h.Channels, h.Frames, h.Bits = int(binary.BigEndian.Uint16(b)), int64(binary.BigEndian.Uint32(b[2:])), int(binary.BigEndian.Uint16(b[6:]))
			if len(b) >= 22 { // AIFC names how the samples lie
				switch string(b[18:22]) {
				case "NONE", "sowt", "twos", "in24":
				default:
					return ErrComingUnfit
				}
			}
			exp := int(binary.BigEndian.Uint16(b[8:])) - 16383 - 63 // the rate is an 80-bit number
			if m := binary.BigEndian.Uint64(b[10:]); exp <= 0 && exp > -64 {
				h.Rate = int(m >> -exp)
			}
		case "SSND":
			if h.Bits == 0 || h.Frames*int64(h.Channels*((h.Bits+7)/8))+8 > size {
				return ErrComingUnfit
			}
			return io.EOF
		}
		return nil
	})
}

// chunks walks a RIFF or IFF file until see says io.EOF.
func (p *comingPart) chunks(at int64, order binary.ByteOrder, see func(id string, size int64, body io.Reader) error) error {
	for n := 0; n < 64; n++ {
		var b [8]byte
		if _, err := p.Seek(at, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.ReadFull(p, b[:]); err != nil {
			return ErrComingUnfit
		}
		size := int64(order.Uint32(b[4:]))
		if size > p.size-at-8 {
			return ErrComingUnfit
		}
		switch err := see(string(b[:4]), size, io.LimitReader(p, size)); {
		case err == io.EOF:
			return nil
		case err != nil:
			return err
		}
		at += 8 + size + size&1
	}
	return ErrComingUnfit
}

// comingTicker gives a helper process a context and nothing else.
type comingTicker struct{ ctx context.Context }

func (t comingTicker) Tick() error              { return t.ctx.Err() }
func (t comingTicker) Context() context.Context { return t.ctx }

// OpenComing decodes a song while it comes in: r waits for what is not here yet. The samples are those the decoder gives of the finished
// file, at the file's own rate. started is called with the decoder's process number. r ends with ctx.
func OpenComing(ctx context.Context, r io.Reader, started func(pid int)) (*AVDecStereoStream, error) {
	bin := FindAVDecBinary()
	if bin == "" {
		return nil, errors.New("analyzer: enginex-avdec binary not found")
	}
	in, feed, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// The unit's FFmpeg has no "pipe:"; the name of the pipe as a file does the same.
	cmd := exec.Command(bin, "--framed-stereo", "/proc/self/fd/0", "0")
	cmd.Stdin = in
	go func() {
		_, _ = io.Copy(feed, r) // a decoder that has ended is not this one's business
		_ = feed.Close()
	}()
	stop := context.AfterFunc(ctx, func() { _ = feed.Close() })
	defer func() { _ = in.Close() }()
	proc, out, meta, err := openAVDecFramedHeader(cmd, true, "", comingTicker{ctx})
	if err != nil {
		stop()
		_ = feed.Close()
		return nil, err
	}
	if started != nil {
		started(cmd.Process.Pid)
	}
	return &AVDecStereoStream{meta: meta, outCh: min(meta.Channels, 2), r: bufio.NewReaderSize(out, 64<<10), proc: proc}, nil
}
