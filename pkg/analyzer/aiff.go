package analyzer

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// DecodeAIFF decodes uncompressed AIFF and AIFC audio in pure Go: 1 to 32 bit big-endian PCM,
// AIFC "sowt" (little-endian PCM), "raw " (unsigned 8 bit) and "fl32"/"fl64" float. Channels are
// averaged to mono, like the other decoders. A compressed AIFC (ima4, ulaw, alaw, ...) or a file
// whose SSND chunk comes before its COMM chunk fails with ErrUnsupportedAudio, which is the cue to
// hand the file to the libav helper; a truncated or damaged file fails with a plain error and is
// never retried, so a broken AIFF cannot pass as a shorter good one.
func DecodeAIFF(r io.Reader) (audio *Audio, err error) { return decodeAIFF(r, nil) }

// aiffSink receives the channels of each decoded block of an AIFF. With one, decodeAIFF keeps no samples: the
// loudness measurement reads a file of any length in O(1) memory and meets the real left and right channels.
type aiffSink func(rate int, l, r []float32) error

func decodeAIFF(r io.Reader, sink aiffSink) (audio *Audio, err error) {
	defer func() {
		if p := recover(); p != nil {
			audio, err = nil, fmt.Errorf("analyzer: aiff: malformed stream: %v", p)
		}
	}()
	var form [12]byte
	if _, err := io.ReadFull(r, form[:]); err != nil {
		return nil, err
	}
	aifc := string(form[8:12]) == "AIFC"
	if string(form[0:4]) != "FORM" || (string(form[8:12]) != "AIFF" && !aifc) {
		return nil, errors.New("analyzer: not a FORM/AIFF file")
	}
	var (
		channels, bits, rate int
		frames               int64
		comp                 = "NONE"
		haveComm             bool
	)
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return nil, fmt.Errorf("analyzer: aiff: missing SSND chunk: %w", err)
		}
		id := string(hdr[0:4])
		size := int64(binary.BigEndian.Uint32(hdr[4:8]))
		switch id {
		case "COMM":
			minSize := int64(18)
			if aifc {
				minSize = 22
			}
			if size < minSize || size > 4096 {
				return nil, errors.New("analyzer: aiff: COMM chunk size is invalid")
			}
			buf := make([]byte, size)
			if _, err := io.ReadFull(r, buf); err != nil {
				return nil, err
			}
			channels = int(binary.BigEndian.Uint16(buf[0:2]))
			frames = int64(binary.BigEndian.Uint32(buf[2:6]))
			bits = int(binary.BigEndian.Uint16(buf[6:8]))
			sr := aiffExtended(buf[8:18])
			if sr < 8000 || sr > 384000 {
				return nil, errors.New("analyzer: aiff: invalid sample rate")
			}
			rate = int(math.Round(sr))
			if aifc {
				comp = string(buf[18:22])
			}
			haveComm = true
		case "SSND":
			if !haveComm {
				return nil, fmt.Errorf("%w: AIFF with its sound data before its format chunk", ErrUnsupportedAudio)
			}
			if size < 8 {
				return nil, errors.New("analyzer: aiff: SSND chunk is too short")
			}
			var ss [8]byte
			if _, err := io.ReadFull(r, ss[:]); err != nil {
				return nil, err
			}
			offset := int64(binary.BigEndian.Uint32(ss[0:4]))
			if offset > size-8 {
				return nil, errors.New("analyzer: aiff: SSND offset is invalid")
			}
			if offset > 0 {
				if _, err := io.CopyN(io.Discard, r, offset); err != nil {
					return nil, err
				}
			}
			return decodeAIFFDataSink(io.LimitReader(r, size-8-offset), size-8-offset, comp, channels, bits, rate, frames, sink)
		default:
			if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
				return nil, err
			}
			continue
		}
		if size%2 == 1 {
			if _, err := io.CopyN(io.Discard, r, 1); err != nil {
				return nil, err
			}
		}
	}
}

// aiffExtended converts the 80-bit IEEE extended sample rate of a COMM chunk; 0 when it is not finite.
func aiffExtended(b []byte) float64 {
	exp := int(binary.BigEndian.Uint16(b[0:2]) & 0x7fff)
	mant := binary.BigEndian.Uint64(b[2:10])
	if b[0]&0x80 != 0 || exp == 0x7fff || (exp == 0 && mant == 0) {
		return 0
	}
	return math.Ldexp(float64(mant), exp-16383-63)
}

func decodeAIFFData(r io.Reader, avail int64, comp string, channels, bits, rate int, frames int64) (*Audio, error) {
	return decodeAIFFDataSink(r, avail, comp, channels, bits, rate, frames, nil)
}

func decodeAIFFDataSink(r io.Reader, avail int64, comp string, channels, bits, rate int, frames int64, sink aiffSink) (*Audio, error) {
	if channels < 1 || channels > 8 || bits < 1 || bits > 64 || frames <= 0 {
		return nil, errors.New("analyzer: aiff: invalid format")
	}
	if sink != nil && channels > 2 {
		return nil, errNotStereo
	}
	bps := (bits + 7) / 8
	if bps > 4 && comp != "fl64" && comp != "FL64" {
		return nil, errors.New("analyzer: aiff: PCM wider than 32 bit")
	}
	var conv func([]byte) float64
	switch comp {
	case "NONE", "twos", "in24", "in32":
		conv = func(b []byte) float64 {
			var v int32
			for i := 0; i < bps; i++ {
				v = v<<8 | int32(b[i])
			}
			v = v << (32 - 8*uint(bps)) >> (32 - 8*uint(bps)) // sign-extend the sample's own width
			return float64(v) / float64(int64(1)<<(8*uint(bps)-1))
		}
	case "sowt":
		conv = func(b []byte) float64 {
			var v int32
			for i := bps - 1; i >= 0; i-- {
				v = v<<8 | int32(b[i])
			}
			v = v << (32 - 8*uint(bps)) >> (32 - 8*uint(bps))
			return float64(v) / float64(int64(1)<<(8*uint(bps)-1))
		}
	case "raw ":
		if bps != 1 {
			return nil, fmt.Errorf("%w: AIFC raw audio that is not 8 bit", ErrUnsupportedAudio)
		}
		conv = func(b []byte) float64 { return (float64(b[0]) - 128) / 128 }
	case "fl32", "FL32":
		if bps != 4 {
			return nil, errors.New("analyzer: aiff: float32 data with a wrong sample size")
		}
		conv = func(b []byte) float64 { return float64(math.Float32frombits(binary.BigEndian.Uint32(b))) }
	case "fl64", "FL64":
		if bps != 8 {
			return nil, errors.New("analyzer: aiff: float64 data with a wrong sample size")
		}
		conv = func(b []byte) float64 { return math.Float64frombits(binary.BigEndian.Uint64(b)) }
	default:
		return nil, fmt.Errorf("%w: AIFC with the %q compression", ErrUnsupportedAudio, comp)
	}
	frame := int64(bps * channels)
	if frames > MaxDecodedSamples && sink == nil {
		return nil, errors.New("analyzer: PCM memory limit exceeded")
	}
	if avail < frames*frame {
		return nil, errors.New("analyzer: truncated AIFF data")
	}
	a := &Audio{SampleRate: rate, Channels: channels, BitsPerSample: bits, Format: "aiff", Samples: make([]float32, 0)}
	buf := make([]byte, int(frame)*4096)
	inv := 1 / float64(channels)
	for left := frames; left > 0; {
		want := min(left, 4096)
		n, err := io.ReadFull(r, buf[:want*frame])
		if int64(n) != want*frame {
			if err == nil || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
				return nil, errors.New("analyzer: truncated AIFF data")
			}
			return nil, err
		}
		decoded := make([]float32, 0, want)
		var chL, chR []float32
		if sink != nil {
			chL, chR = make([]float32, 0, want), make([]float32, 0, want)
		}
		for off := 0; off < n; off += int(frame) {
			sum := 0.0
			for c := 0; c < channels; c++ {
				v := conv(buf[off+c*bps:])
				if math.IsNaN(v) || math.IsInf(v, 0) {
					return nil, errors.New("analyzer: aiff: non-finite sample")
				}
				sum += v * inv
				if sink != nil && c < 2 {
					if c == 0 {
						chL = append(chL, float32(v))
						if channels == 1 {
							chR = append(chR, float32(v))
						}
					} else {
						chR = append(chR, float32(v))
					}
				}
			}
			mono := float32(sum)
			if math.IsInf(float64(mono), 0) {
				return nil, errors.New("analyzer: aiff: sample exceeds float32 range")
			}
			decoded = append(decoded, mono)
		}
		if sink != nil {
			if err := sink(rate, chL, chR); err != nil {
				return nil, err
			}
		} else {
			a.Samples = appendMonoSamples(a.Samples, decoded)
		}
		left -= want
	}
	return a, nil
}

// memStream serves an already decoded Audio as a MonoStream.
type memStream struct {
	meta StreamMeta
	a    *Audio
	pos  int
}

func newMemStream(a *Audio) *memStream {
	return &memStream{a: a, meta: StreamMeta{
		SampleRate: a.SampleRate, Channels: a.Channels, BitsPerSample: a.BitsPerSample,
		Format: a.Format, Decoder: a.Format, TotalFramesHint: int64(len(a.Samples)),
	}}
}

func (m *memStream) Meta() StreamMeta { return m.meta }
func (m *memStream) SampleRate() int  { return m.meta.SampleRate }
func (m *memStream) Close() error     { return nil }
func (m *memStream) ReadMono(dst []float32) (int, error) {
	if m.pos >= len(m.a.Samples) {
		return 0, io.EOF
	}
	n := copy(dst, m.a.Samples[m.pos:])
	m.pos += n
	return n, nil
}
