package analyzer

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// Loudness-only analysis of a file (Track Gain on Load, tracks that have no sidecar line): decode, run the
// BS.1770-4 meter, nothing else. No beat grid, no key, no waveform, and nothing is written to Engine's m.db.
//
// WAV, FLAC, Ogg Vorbis, MP3 and AIFF are read by the native streaming decoders with a stereo tap: the decoder
// hands over the real left and right channels next to its usual mono mix, and the meter measures a real stereo
// pair (NewStereoLoudnessMeter). Everything is streamed: memory does not grow with the length of the track.
// MP3, and a file with more than two channels or in a format only the libav helper reads (AAC/M4A, ALAC, Opus,
// WMA, ...), are measured on the helper's stereo output (enginex-avdec --framed-stereo, libav's own mixdown above
// two channels) when the helper is installed: a few seconds, where the Go MP3 decoder needs about a minute on a
// deck. Without the helper, or when it fails on the file, MP3 goes through its native reader and the others through
// the helper's mono mix as dual mono. That mix is what the analyzer has always measured, up to about 1 LU low for
// a wide stereo track (see loudness.go). FileLoudness.Stereo says which one it was: true for a real stereo pair,
// false for a mono mix or a mixdown of more than two channels.

// ErrNoLoudness is returned for a file with no loudness: shorter than 400 ms, or below the -70 LUFS gate.
var ErrNoLoudness = errors.New("analyzer: no loudness reading (silence or shorter than 400 ms)")

// errNotStereo means "this file does not go through the native stereo reader"; the caller tries the mono path.
var errNotStereo = errors.New("analyzer: not a native stereo source")

// FileLoudness is the result of MeasureFileLoudness.
type FileLoudness struct {
	LUFS   float64 // integrated loudness, BS.1770-4
	PeakDB float64 // true peak in dBTP (4x oversampled): max(|L|,|R|) for Stereo, of the mono mix otherwise
	Stereo bool    // measured on the real channels (false: on the mono mix, as dual mono)
}

// stereoTap is a pair of buffers a stream fills with each channel of the frames ReadMono returns, next to its
// mono mix. The buffers are at least as long as the dst the caller passes to ReadMono.
type stereoTap struct{ l, r []float32 }

// put stores channel c (of channels) of frame i. A mono source feeds both sides.
func (t *stereoTap) put(i, c, channels int, v float64) {
	switch c {
	case 0:
		t.l[i] = float32(v)
		if channels == 1 {
			t.r[i] = float32(v)
		}
	case 1:
		t.r[i] = float32(v)
	}
}

type tappedStream interface {
	MonoStream
	setTap(*stereoTap)
}

const loudnessChunk = 16384

// MeasureFileLoudness measures the integrated loudness and the sample peak of an audio file. ticker (may be nil)
// is polled while it reads, for pacing and cancellation, like the analyzer's own.
func MeasureFileLoudness(path string, ticker Ticker) (fl FileLoudness, err error) {
	defer func() {
		if p := recover(); p != nil {
			fl, err = FileLoudness{}, fmt.Errorf("analyzer: malformed audio: %v", p)
		}
	}()
	return measureFile(path, ticker)
}

// measureFile picks the reader. The helper's stereo output goes first for the formats it reads much faster than the
// Go decoders (avdecFirst), and takes everything the native readers refuse (errNotStereo). Without a helper, or when
// the helper fails on the file, the native stereo reader and then the helper's mono mix are tried as before.
func measureFile(path string, ticker Ticker) (FileLoudness, error) {
	kind := sniffFile(path)
	triedHelper := false
	if avdecFirst(kind) {
		triedHelper = true
		fl, err := measureAVDecStereo(path, ticker)
		if err == nil || !avdecStereoUnavailable(err) {
			return fl, err
		}
	}
	fl, err := measureNativeStereo(path, ticker)
	if errors.Is(err, errNotStereo) {
		if !triedHelper {
			fl, err = measureAVDecStereo(path, ticker)
			if err == nil || !avdecStereoUnavailable(err) {
				return fl, err
			}
		}
		return measureMonoMix(path, ticker)
	}
	return fl, err
}

// avdecFirst says which native formats are measured on the helper's stereo output first (see sniffFile). Measured
// on a SC LIVE 4 (idle priority, a 3.6 minute track, Go decoder against enginex-avdec --framed-stereo): MP3 32 s
// against 2.3 s, FLAC 19.5 s against 3.5 s, Ogg Vorbis 6.4 s against 1.8 s, AIFF 3.3 s against 1.9 s (it also reads
// the AIFF without holding it in memory). The readings agree within 0.001 LU on MP3, FLAC and AIFF; the helper's
// sample peak is the decoded float peak, up to about 1 dB above the Go decoders' 16-bit clipped one. WAV stays on
// the native reader, which is the faster one.
func avdecFirst(kind sniffKind) bool {
	switch kind {
	case sniffMP3Sync, sniffFLAC, sniffOgg, sniffAIFF:
		return true
	}
	return false
}

// sniffFile returns the container the native readers would see, or sniffUnknown.
func sniffFile(path string) sniffKind {
	f, err := os.Open(path)
	if err != nil {
		return sniffUnknown
	}
	defer f.Close()
	_, kind, err := openSniffedAudio(f, path, nil)
	if err != nil {
		return sniffUnknown
	}
	return kind
}

func finishLoudness(m *LoudnessMeter, stereo bool) (FileLoudness, error) {
	l, ok := m.Result()
	if !ok {
		return FileLoudness{}, ErrNoLoudness
	}
	return FileLoudness{LUFS: l.LUFS, PeakDB: l.PeakDBFS(), Stereo: stereo}, nil
}

func measureNativeStereo(path string, ticker Ticker) (FileLoudness, error) {
	f, err := os.Open(path)
	if err != nil {
		return FileLoudness{}, err
	}
	defer f.Close()
	br, kind, err := openSniffedAudio(f, path, ticker)
	if err != nil {
		return FileLoudness{}, err
	}
	var s tappedStream
	// A header the native reader does not take is not an error here: the mono path (helper) may read the file.
	// What fails after the header is read is the file's fault and is returned as it is.
	switch kind {
	case sniffWAV:
		w, e := newWAVStream(br, nil, ticker)
		if e != nil {
			return FileLoudness{}, errNotStereo
		}
		s = w
	case sniffFLAC:
		fs, e := newFLACStream(br, nil, ticker)
		if e != nil {
			return FileLoudness{}, errNotStereo
		}
		s = fs
	case sniffOgg:
		if !oggIsVorbis(br) {
			return FileLoudness{}, errNotStereo
		}
		og, e := newOGGStream(br, nil, ticker)
		if e != nil {
			return FileLoudness{}, errNotStereo
		}
		s = og
	case sniffMP3Sync:
		ms, e := newMP3Stream(br, nil, ticker)
		if e != nil {
			return FileLoudness{}, errNotStereo
		}
		s = ms
	case sniffAIFF:
		return measureAIFF(br, ticker)
	default:
		return FileLoudness{}, errNotStereo
	}
	meta := s.Meta()
	if meta.Channels > 2 || meta.Channels < 1 {
		return FileLoudness{}, errNotStereo
	}
	m := NewStereoLoudnessMeter(meta.SampleRate)
	tap := &stereoTap{l: make([]float32, loudnessChunk), r: make([]float32, loudnessChunk)}
	s.setTap(tap)
	mono := make([]float32, loudnessChunk)
	for {
		n, rerr := s.ReadMono(mono)
		if n > 0 {
			m.WriteStereo(tap.l[:n], tap.r[:n])
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return FileLoudness{}, rerr
		}
	}
	return finishLoudness(m, true)
}

func measureAIFF(br io.Reader, ticker Ticker) (FileLoudness, error) {
	var m *LoudnessMeter
	_, err := decodeAIFF(br, func(rate int, l, r []float32) error {
		if m == nil {
			m = NewStereoLoudnessMeter(rate)
		}
		m.WriteStereo(l, r)
		if ticker != nil {
			return ticker.Tick()
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrUnsupportedAudio) || errors.Is(err, errNotStereo) {
			return FileLoudness{}, errNotStereo // compressed AIFC, more than two channels: the helper's
		}
		return FileLoudness{}, err
	}
	if m == nil {
		return FileLoudness{}, ErrNoLoudness
	}
	return finishLoudness(m, true)
}

// measureMonoMix measures the mono mix of any file OpenStream reads (the libav helper's formats, more than two
// channels) as dual mono.
func measureMonoMix(path string, ticker Ticker) (FileLoudness, error) {
	s, err := OpenStream(path, ticker)
	if err != nil {
		return FileLoudness{}, err
	}
	defer s.Close()
	m := NewLoudnessMeter(s.SampleRate(), true)
	buf := make([]float32, loudnessChunk)
	for {
		n, rerr := s.ReadMono(buf)
		if n > 0 {
			m.Write(buf[:n])
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return FileLoudness{}, rerr
		}
	}
	return finishLoudness(m, false)
}
