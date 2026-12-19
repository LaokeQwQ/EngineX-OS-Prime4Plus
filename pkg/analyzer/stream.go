package analyzer

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/Cd1s/EngineX-OS/internal/audioheader"
	"github.com/hajimehoshi/go-mp3"
	"github.com/jfreymuth/oggvorbis"
	"github.com/mewkiz/flac"
)

// StreamMeta describes an open streaming audio source.
type StreamMeta struct {
	SampleRate      int
	Channels        int
	BitsPerSample   int
	Format          string // normalized format: wav, flac, mp3, ogg, aac, alac, aiff, ...
	Codec           string // codec name if known
	Decoder         string // "wav", "avdec", "ffmpeg", "flac", "mp3", "ogg"
	TotalFramesHint int64  // > 0 when known from container header (e.g. WAV/FLAC)
}

// MonoStream delivers mono float32 PCM samples in [-1, 1] incrementally in O(1) memory.
type MonoStream interface {
	Meta() StreamMeta
	SampleRate() int
	ReadMono(dst []float32) (int, error)
	Close() error
}

// OpenStream opens any audio file for O(1)-memory streaming mono float32 decoding at its
// native sample rate. Plain uncompressed RIFF/WAVE uses the zero-fork NEON WAV fast path;
// all other formats use enginex-avdec (stock libav 58/56/3) when installed, including MP3,
// falling back to native pure-Go streaming decoders (FLAC/OGG/MP3) and then ffmpeg CLI.
func OpenStream(path string, ticker Ticker) (MonoStream, error) {
	ti, _ := ProbeTimeline(path)
	return OpenStreamWithTimeline(path, ti, ticker)
}

// OpenStreamWithTimeline opens path for O(1)-memory streaming mono float32 decoding using a
// pre-probed TimelineInfo so callers that already inspected the file avoid a second probe.
func OpenStreamWithTimeline(path string, ti TimelineInfo, ticker Ticker) (MonoStream, error) {
	if ti.Format == "wav" {
		if ws, err := OpenWAVStream(path, ticker); err == nil {
			return ws, nil
		}
		// Compressed or non-standard WAV (ADPCM, MP3-in-WAV) falls through to avdec/ffmpeg.
	}
	if FindAVDecBinary() != "" {
		if avs, err := OpenAVDecFramed(path, 0, ticker); err == nil {
			return avs, nil
		} else if helperWasCanceled(err) {
			return nil, err
		}
	}
	// Pure-Go streaming fallbacks (WAV/FLAC/OGG/MP3 without external helper)
	if s, err := openNativeStream(path, ticker); err == nil {
		return s, nil
	}
	// Optional ffmpeg CLI fallback for M4A/AAC/ALAC/AIFF/Opus/WMA when enginex-avdec is absent
	if avs, err := OpenFFmpegStream(path, 0, ticker); err == nil {
		return avs, nil
	} else if helperWasCanceled(err) {
		return nil, err
	}
	return nil, fmt.Errorf("%w: %s", ErrUnsupportedAudio, path)
}

func openNativeStream(path string, ticker Ticker) (MonoStream, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	br, kind, err := openSniffedAudio(f, path, ticker)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	switch kind {
	case sniffWAV:
		s, err := newWAVStream(br, f, ticker)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		return s, nil
	case sniffFLAC:
		s, err := newFLACStream(br, f, ticker)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		return s, nil
	case sniffOgg:
		s, err := newOGGStream(br, f, ticker)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		return s, nil
	case sniffMP3Sync:
		// ReadAt keeps the buffered decoder's file position intact.
		var hint int64
		if st, e := f.Stat(); e == nil && st.Mode().IsRegular() {
			if info, e := audioheader.ReadMP3(io.NewSectionReader(f, 0, st.Size()), st.Size()); e == nil && info.Samples > 0 {
				// go-mp3 may return the leading tag frame; use an upper hint.
				hint = int64(info.Samples) + int64(info.TagFrameSamples)
			}
		}
		s, err := newMP3Stream(br, f, ticker)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		s.meta.TotalFramesHint = hint
		return s, nil
	case sniffAIFF:
		// Without the helper an uncompressed AIFF is decoded whole (bounded by MaxDecodedSamples).
		a, err := DecodeAIFF(br)
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		return newMemStream(a), nil
	default:
		_ = f.Close()
		return nil, fmt.Errorf("analyzer: no native stream decoder for %s", path)
	}
}

// --- Native Streaming WAV (unlimited length, ARMv7 NEON stereo 16-bit fast path) ---

const (
	maxWAVFmtChunkBytes  = 64 * 1024
	maxWAVSkipChunkBytes = 64 * 1024 * 1024
	maxWAVHeaderChunks   = 1024
)

var (
	guidWAVPCM   = [16]byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}
	guidWAVFloat = [16]byte{0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}
)

type wavStream struct {
	meta       StreamMeta
	audioFmt   uint16
	blockAlign int
	r          *bufio.Reader
	closer     io.Closer
	ticker     Ticker
	remaining  uint64
	unbounded  bool
	rawBuf     []byte
	tap        *stereoTap
}

// OpenWAVStream opens a WAV file for unlimited-duration O(1)-RAM streaming mono float32 decoding.
func OpenWAVStream(path string, ticker Ticker) (MonoStream, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(f, 64*1024)
	s, err := newWAVStream(br, f, ticker)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return s, nil
}

func newWAVStream(br *bufio.Reader, closer io.Closer, ticker Ticker) (*wavStream, error) {
	var riff [12]byte
	if _, err := io.ReadFull(br, riff[:]); err != nil {
		return nil, fmt.Errorf("analyzer: wav: read header: %w", err)
	}
	if string(riff[0:4]) != "RIFF" || string(riff[8:12]) != "WAVE" {
		return nil, errors.New("analyzer: not a RIFF/WAVE file")
	}
	var (
		audioFmt   uint16
		channels   int
		sampleRate int
		bits       int
		blockAlign int
		dataSize   uint64
		gotFmt     bool
		gotData    bool
	)
	for chunks := 0; !gotData; chunks++ {
		if chunks >= maxWAVHeaderChunks {
			return nil, errors.New("analyzer: wav: too many chunks before data")
		}
		var chdr [8]byte
		if _, err := io.ReadFull(br, chdr[:]); err != nil {
			return nil, fmt.Errorf("analyzer: wav: missing data chunk: %w", err)
		}
		id := string(chdr[0:4])
		size := uint64(binary.LittleEndian.Uint32(chdr[4:8]))
		switch id {
		case "fmt ":
			if size < 16 || size > maxWAVFmtChunkBytes {
				return nil, errors.New("analyzer: wav: invalid fmt chunk size")
			}
			buf := make([]byte, size)
			if _, err := io.ReadFull(br, buf); err != nil {
				return nil, err
			}
			audioFmt = binary.LittleEndian.Uint16(buf[0:2])
			channels = int(binary.LittleEndian.Uint16(buf[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(buf[4:8]))
			blockAlign = int(binary.LittleEndian.Uint16(buf[12:14]))
			bits = int(binary.LittleEndian.Uint16(buf[14:16]))
			if audioFmt == wavFormatExtensible {
				if size < 40 {
					return nil, errors.New("analyzer: wav: extensible fmt chunk too short")
				}
				var sub [16]byte
				copy(sub[:], buf[24:40])
				switch sub {
				case guidWAVPCM:
					audioFmt = wavFormatPCM
				case guidWAVFloat:
					audioFmt = wavFormatFloat
				default:
					return nil, errors.New("analyzer: wav: unsupported extensible subformat")
				}
			}
			if audioFmt != wavFormatPCM && audioFmt != wavFormatFloat {
				return nil, fmt.Errorf("analyzer: wav: unsupported format %#x", audioFmt)
			}
			if channels < 1 || channels > 8 || sampleRate < 8000 || sampleRate > 384000 {
				return nil, errors.New("analyzer: wav: invalid channel count or sample rate")
			}
			if audioFmt == wavFormatPCM && bits != 8 && bits != 16 && bits != 24 && bits != 32 {
				return nil, fmt.Errorf("analyzer: wav: unsupported PCM bit depth %d", bits)
			}
			if audioFmt == wavFormatFloat && bits != 32 && bits != 64 {
				return nil, fmt.Errorf("analyzer: wav: unsupported float bit depth %d", bits)
			}
			minBA := channels * (bits / 8)
			if blockAlign < minBA {
				blockAlign = minBA
			}
			if blockAlign > 64 {
				return nil, errors.New("analyzer: wav: invalid block align")
			}
			if size%2 == 1 {
				_, _ = br.ReadByte()
			}
			gotFmt = true
		case "data":
			if !gotFmt {
				return nil, errors.New("analyzer: wav: data before fmt")
			}
			dataSize = size
			gotData = true
		default:
			if size > maxWAVSkipChunkBytes {
				return nil, errors.New("analyzer: wav: metadata chunk too large")
			}
			skip := size + (size & 1)
			if _, err := io.CopyN(io.Discard, br, int64(skip)); err != nil {
				return nil, err
			}
		}
	}
	unbounded := dataSize == 0 || dataSize == 0xFFFFFFFF
	var hint int64
	if !unbounded && blockAlign > 0 {
		hint = int64(dataSize / uint64(blockAlign))
	}
	return &wavStream{
		meta: StreamMeta{
			SampleRate:      sampleRate,
			Channels:        channels,
			BitsPerSample:   bits,
			Format:          "wav",
			Codec:           "pcm",
			Decoder:         "wav",
			TotalFramesHint: hint,
		},
		audioFmt:   audioFmt,
		blockAlign: blockAlign,
		r:          br,
		closer:     closer,
		ticker:     ticker,
		remaining:  dataSize,
		unbounded:  unbounded,
	}, nil
}

func (w *wavStream) Meta() StreamMeta    { return w.meta }
func (w *wavStream) SampleRate() int     { return w.meta.SampleRate }
func (w *wavStream) setTap(t *stereoTap) { w.tap = t }

func (w *wavStream) Close() error {
	if w.closer != nil {
		err := w.closer.Close()
		w.closer = nil
		return err
	}
	return nil
}

func (w *wavStream) ReadMono(dst []float32) (int, error) {
	if w.ticker != nil {
		if err := w.ticker.Tick(); err != nil {
			return 0, err
		}
	}
	if !w.unbounded && w.remaining == 0 {
		return 0, io.EOF
	}
	maxFrames := len(dst)
	if !w.unbounded {
		avail := w.remaining / uint64(w.blockAlign)
		if avail == 0 {
			return 0, errors.New("analyzer: truncated WAV frame")
		}
		if uint64(maxFrames) > avail {
			maxFrames = int(avail)
		}
	}
	need := maxFrames * w.blockAlign
	if cap(w.rawBuf) < need {
		w.rawBuf = make([]byte, need)
	}
	raw := w.rawBuf[:need]
	nRead, err := io.ReadFull(w.r, raw)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, err
	}
	// Even open-ended WAVs must end on a whole PCM frame.
	if err != nil && nRead%w.blockAlign != 0 {
		return 0, errors.New("analyzer: truncated WAV frame")
	}
	frames := nRead / w.blockAlign
	if !w.unbounded {
		if uint64(nRead) >= w.remaining {
			w.remaining = 0
		} else {
			w.remaining -= uint64(nRead)
		}
	}
	// A short copy can end on an exact ReadMono boundary. In that
	// case ReadFull returns zero bytes and EOF while data is still owed.
	if frames == 0 {
		if !w.unbounded && err != nil {
			return 0, errors.New("analyzer: truncated WAV data")
		}
		return 0, io.EOF
	}
	ch := w.meta.Channels
	bits := w.meta.BitsPerSample
	bps := bits / 8
	// With a stereo tap the generic loop runs: it is the one that sees each channel on its own.
	if w.tap == nil && w.audioFmt == wavFormatPCM && bits == 16 && ch == 2 && w.blockAlign == 4 {
		decodeStereo16Fast(raw[:frames*4], dst[:frames], frames)
	} else if w.tap == nil && w.audioFmt == wavFormatPCM && bits == 16 && ch == 1 && w.blockAlign == 2 {
		const inv16 = float32(1.0 / 32768.0)
		for i := 0; i < frames; i++ {
			off := i * 2
			s := int16(uint16(raw[off]) | uint16(raw[off+1])<<8)
			dst[i] = float32(s) * inv16
		}
	} else if w.tap == nil && w.audioFmt == wavFormatPCM && bits == 24 && ch == 2 && w.blockAlign == 6 {
		const scale24Stereo = float32(0.5 / 8388608.0)
		_ = raw[frames*6-1]
		_ = dst[frames-1]
		i := 0
		for ; i+3 < frames; i += 4 {
			b := raw[i*6 : i*6+24]
			l0 := int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24) >> 8
			r0 := int32(uint32(b[3])<<8|uint32(b[4])<<16|uint32(b[5])<<24) >> 8
			l1 := int32(uint32(b[6])<<8|uint32(b[7])<<16|uint32(b[8])<<24) >> 8
			r1 := int32(uint32(b[9])<<8|uint32(b[10])<<16|uint32(b[11])<<24) >> 8
			l2 := int32(uint32(b[12])<<8|uint32(b[13])<<16|uint32(b[14])<<24) >> 8
			r2 := int32(uint32(b[15])<<8|uint32(b[16])<<16|uint32(b[17])<<24) >> 8
			l3 := int32(uint32(b[18])<<8|uint32(b[19])<<16|uint32(b[20])<<24) >> 8
			r3 := int32(uint32(b[21])<<8|uint32(b[22])<<16|uint32(b[23])<<24) >> 8
			dst[i] = float32(l0+r0) * scale24Stereo
			dst[i+1] = float32(l1+r1) * scale24Stereo
			dst[i+2] = float32(l2+r2) * scale24Stereo
			dst[i+3] = float32(l3+r3) * scale24Stereo
		}
		for ; i < frames; i++ {
			b := raw[i*6 : i*6+6]
			l := int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24) >> 8
			r := int32(uint32(b[3])<<8|uint32(b[4])<<16|uint32(b[5])<<24) >> 8
			dst[i] = float32(l+r) * scale24Stereo
		}
	} else {
		invCh := 1.0 / float64(ch)
		for i := 0; i < frames; i++ {
			base := i * w.blockAlign
			var sum float64
			for c := 0; c < ch; c++ {
				b := raw[base+c*bps:]
				var v float64
				switch {
				case w.audioFmt == wavFormatPCM && bits == 8:
					v = (float64(b[0]) - 128.0) / 128.0
				case w.audioFmt == wavFormatPCM && bits == 16:
					v = float64(int16(binary.LittleEndian.Uint16(b))) / 32768.0
				case w.audioFmt == wavFormatPCM && bits == 24:
					iv := int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24) >> 8
					v = float64(iv) / 8388608.0
				case w.audioFmt == wavFormatPCM && bits == 32:
					v = float64(int32(binary.LittleEndian.Uint32(b))) / 2147483648.0
				case w.audioFmt == wavFormatFloat && bits == 32:
					v = float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
				case w.audioFmt == wavFormatFloat && bits == 64:
					v = math.Float64frombits(binary.LittleEndian.Uint64(b))
				}
				if math.IsNaN(v) || math.IsInf(v, 0) {
					return 0, errors.New("analyzer: wav: non-finite sample")
				}
				if w.tap != nil {
					w.tap.put(i, c, ch, v)
				}
				sum += v * invCh
			}
			dst[i] = float32(sum)
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		if !w.unbounded && w.remaining > 0 {
			return frames, errors.New("analyzer: truncated WAV data")
		}
		return frames, io.EOF
	}
	if !w.unbounded && w.remaining == 0 {
		return frames, io.EOF
	}
	return frames, nil
}

// --- Native Streaming FLAC (O(1) RAM, unlimited duration) ---

type flacStream struct {
	meta    StreamMeta
	stream  *flac.Stream
	closer  io.Closer
	ticker  Ticker
	scale   float64
	pend    []float32
	pOff    int
	eof     bool
	decoded uint64
	tap     *stereoTap
	pendL   []float32 // the channels of pend, filled only with a stereo tap
	pendR   []float32
}

func newFLACStream(br *bufio.Reader, closer io.Closer, ticker Ticker) (*flacStream, error) {
	stream, err := flac.New(br)
	if err != nil {
		return nil, fmt.Errorf("analyzer: flac: %w", err)
	}
	info := stream.Info
	if info.BitsPerSample < 8 || info.BitsPerSample > 32 || info.NChannels < 1 || info.NChannels > 8 ||
		info.SampleRate < 8000 || info.SampleRate > 384000 {
		return nil, errors.New("analyzer: flac: invalid sample format")
	}
	scale := 1.0 / (float64(int64(1)<<(info.BitsPerSample-1)) * float64(info.NChannels))
	return &flacStream{
		meta: StreamMeta{
			SampleRate:      int(info.SampleRate),
			Channels:        int(info.NChannels),
			BitsPerSample:   int(info.BitsPerSample),
			Format:          "flac",
			Codec:           "flac",
			Decoder:         "flac",
			TotalFramesHint: int64(info.NSamples),
		},
		stream: stream,
		closer: closer,
		ticker: ticker,
		scale:  scale,
	}, nil
}

func (f *flacStream) Meta() StreamMeta    { return f.meta }
func (f *flacStream) SampleRate() int     { return f.meta.SampleRate }
func (f *flacStream) setTap(t *stereoTap) { f.tap = t }
func (f *flacStream) Close() error {
	if f.closer != nil {
		err := f.closer.Close()
		f.closer = nil
		return err
	}
	return nil
}

func (f *flacStream) ReadMono(dst []float32) (written int, err error) {
	defer func() {
		if p := recover(); p != nil {
			written, err = 0, fmt.Errorf("analyzer: flac: malformed stream: %v", p)
		}
	}()
	for written < len(dst) {
		if f.pOff < len(f.pend) {
			n := copy(dst[written:], f.pend[f.pOff:])
			if f.tap != nil {
				copy(f.tap.l[written:written+n], f.pendL[f.pOff:])
				copy(f.tap.r[written:written+n], f.pendR[f.pOff:])
			}
			written += n
			f.pOff += n
			continue
		}
		if f.eof {
			if written == 0 {
				return 0, io.EOF
			}
			return written, io.EOF
		}
		if f.ticker != nil {
			if terr := f.ticker.Tick(); terr != nil {
				return written, terr
			}
		}
		fr, rerr := f.stream.Next()
		if rerr == io.EOF {
			// Whole FLAC frames remain valid after a copy is interrupted.
			// Match DecodeFLAC: zero STREAMINFO samples means unknown.
			if n := f.stream.Info.NSamples; n != 0 && f.decoded != n {
				return written, errors.New("analyzer: truncated FLAC samples")
			}
			f.eof = true
			if written == 0 {
				return 0, io.EOF
			}
			return written, io.EOF
		}
		if rerr != nil {
			return written, fmt.Errorf("analyzer: flac: %w", rerr)
		}
		info := f.stream.Info
		if fr.BitsPerSample == 0 {
			fr.BitsPerSample = info.BitsPerSample
		}
		if fr.SampleRate == 0 {
			fr.SampleRate = info.SampleRate
		}
		if fr.BitsPerSample != info.BitsPerSample || fr.SampleRate != info.SampleRate || fr.Channels.Count() != int(info.NChannels) {
			return written, errors.New("analyzer: flac: frame format differs from STREAMINFO")
		}
		if perr := fr.Parse(); perr != nil {
			return written, fmt.Errorf("analyzer: flac: %w", perr)
		}
		ns := fr.Subframes[0].NSamples
		f.decoded += uint64(ns)
		if cap(f.pend) < ns {
			f.pend = make([]float32, ns)
		}
		f.pend = f.pend[:ns]
		for i := 0; i < ns; i++ {
			var sum int64
			for _, sf := range fr.Subframes {
				sum += int64(sf.Samples[i])
			}
			f.pend[i] = float32(float64(sum) * f.scale)
		}
		if f.tap != nil {
			if cap(f.pendL) < ns {
				f.pendL, f.pendR = make([]float32, ns), make([]float32, ns)
			}
			f.pendL, f.pendR = f.pendL[:ns], f.pendR[:ns]
			one := 1 / float64(int64(1)<<(info.BitsPerSample-1)) // the mono scale without the division by the channel count
			right := fr.Subframes[len(fr.Subframes)-1]           // a mono file feeds both sides
			for i := 0; i < ns; i++ {
				f.pendL[i] = float32(float64(fr.Subframes[0].Samples[i]) * one)
				f.pendR[i] = float32(float64(right.Samples[i]) * one)
			}
		}
		f.pOff = 0
	}
	return written, nil
}

// --- Native Streaming Ogg Vorbis (O(1) RAM, unlimited duration) ---

type oggStream struct {
	meta   StreamMeta
	dec    *oggvorbis.Reader
	closer io.Closer
	ticker Ticker
	rawBuf []float32
	tap    *stereoTap
}

func newOGGStream(br *bufio.Reader, closer io.Closer, ticker Ticker) (*oggStream, error) {
	dec, err := oggvorbis.NewReader(tickReader{br, ticker})
	if err != nil {
		return nil, fmt.Errorf("analyzer: ogg: %w", err)
	}
	sr, ch := dec.SampleRate(), dec.Channels()
	if sr < 8000 || sr > 384000 || ch < 1 || ch > 8 {
		return nil, errors.New("analyzer: ogg: invalid sample format")
	}
	return &oggStream{
		meta: StreamMeta{
			SampleRate:    sr,
			Channels:      ch,
			BitsPerSample: 16,
			Format:        "ogg",
			Codec:         "vorbis",
			Decoder:       "ogg",
		},
		dec:    dec,
		closer: closer,
		ticker: ticker,
	}, nil
}

func (o *oggStream) setTap(t *stereoTap) { o.tap = t }
func (o *oggStream) Meta() StreamMeta    { return o.meta }
func (o *oggStream) SampleRate() int     { return o.meta.SampleRate }
func (o *oggStream) Close() error {
	if o.closer != nil {
		err := o.closer.Close()
		o.closer = nil
		return err
	}
	return nil
}

func (o *oggStream) ReadMono(dst []float32) (frames int, err error) {
	defer func() {
		if recover() != nil {
			frames, err = 0, errors.New("analyzer: ogg: malformed Vorbis stream")
		}
	}()
	if o.ticker != nil {
		if terr := o.ticker.Tick(); terr != nil {
			return 0, terr
		}
	}
	ch := o.meta.Channels
	need := len(dst) * ch
	if cap(o.rawBuf) < need {
		o.rawBuf = make([]float32, need)
	}
	buf := o.rawBuf[:need]
	n, rerr := o.dec.Read(buf)
	frames = n / ch
	inv := 1.0 / float64(ch)
	for i := 0; i < frames; i++ {
		var sum float64
		base := i * ch
		for c := 0; c < ch; c++ {
			v := float64(buf[base+c])
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return 0, errors.New("analyzer: ogg: non-finite sample")
			}
			sum += v
			if o.tap != nil {
				o.tap.put(i, c, ch, v)
			}
		}
		m := float32(sum * inv)
		if m < -1 {
			m = -1
		} else if m > 1 {
			m = 1
		}
		dst[i] = m
	}
	if rerr == io.EOF {
		return frames, io.EOF
	}
	if rerr != nil {
		return frames, fmt.Errorf("analyzer: ogg: %w", rerr)
	}
	return frames, nil
}

// --- Native Streaming MP3 (O(1) RAM, unlimited duration, Engine53 start trim) ---

type mp3Stream struct {
	meta      StreamMeta
	dec       *mp3.Decoder
	closer    io.Closer
	ticker    Ticker
	startTrim int
	trimmed   int
	rawBuf    []byte
	tap       *stereoTap
}

func newMP3Stream(br *bufio.Reader, closer io.Closer, ticker Ticker) (*mp3Stream, error) {
	startTrim := audioheader.PeekMP3StartOffset(br)
	dec, err := mp3.NewDecoder(br)
	if err != nil {
		return nil, fmt.Errorf("analyzer: mp3: %w", err)
	}
	sr := dec.SampleRate()
	if sr < 8000 || sr > 384000 {
		return nil, errors.New("analyzer: mp3: invalid sample rate")
	}
	return &mp3Stream{
		meta: StreamMeta{
			SampleRate:    sr,
			Channels:      2,
			BitsPerSample: 16,
			Format:        "mp3",
			Codec:         "mp3",
			Decoder:       "mp3",
		},
		dec:       dec,
		closer:    closer,
		ticker:    ticker,
		startTrim: startTrim,
	}, nil
}

func (m *mp3Stream) setTap(t *stereoTap) { m.tap = t }
func (m *mp3Stream) Meta() StreamMeta    { return m.meta }
func (m *mp3Stream) SampleRate() int     { return m.meta.SampleRate }
func (m *mp3Stream) Close() error {
	if m.closer != nil {
		err := m.closer.Close()
		m.closer = nil
		return err
	}
	return nil
}

func (m *mp3Stream) ReadMono(dst []float32) (written int, err error) {
	defer func() {
		if p := recover(); p != nil {
			written, err = 0, fmt.Errorf("analyzer: mp3: malformed stream: %v", p)
		}
	}()
	for written < len(dst) {
		if m.ticker != nil {
			if terr := m.ticker.Tick(); terr != nil {
				return written, terr
			}
		}
		wantFrames := len(dst) - written
		if m.trimmed < m.startTrim {
			wantFrames += m.startTrim - m.trimmed
			if wantFrames > 16384 {
				wantFrames = 16384
			}
		}
		need := wantFrames * 4
		if cap(m.rawBuf) < need {
			m.rawBuf = make([]byte, need)
		}
		raw := m.rawBuf[:need]
		nRead, rerr := io.ReadFull(m.dec, raw)
		if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
			return written, fmt.Errorf("analyzer: mp3: %w", rerr)
		}
		frames := nRead / 4
		start := 0
		if m.trimmed < m.startTrim {
			skip := m.startTrim - m.trimmed
			if skip > frames {
				skip = frames
			}
			m.trimmed += skip
			start = skip
		}
		avail := frames - start
		if avail > len(dst)-written {
			avail = len(dst) - written
		}
		if avail > 0 {
			decodeStereo16Fast(raw[start*4:(start+avail)*4], dst[written:written+avail], avail)
			if m.tap != nil {
				const inv16 = float32(1.0 / 32768.0)
				for i := 0; i < avail; i++ {
					off := (start + i) * 4
					m.tap.l[written+i] = float32(int16(uint16(raw[off])|uint16(raw[off+1])<<8)) * inv16
					m.tap.r[written+i] = float32(int16(uint16(raw[off+2])|uint16(raw[off+3])<<8)) * inv16
				}
			}
			written += avail
		}
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			return written, io.EOF
		}
	}
	return written, nil
}
