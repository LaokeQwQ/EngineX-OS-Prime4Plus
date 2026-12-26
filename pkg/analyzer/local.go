package analyzer

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// DecodeLocalFile decodes any audio file of AudioExtensions to mono PCM, the way a library
// Analyze (a folder, a playlist, the single-track service) needs it. WAV, FLAC, Ogg Vorbis and
// uncompressed AIFF/AIFC are decoded in Go; MP3 uses the stock helper when installed, while
// AAC/M4A/MP4, ALAC, raw AAC, Opus and compressed AIFC go to the enginex-avdec helper (ffmpeg
// where that is installed instead). A file is sniffed by its
// content first, so a misnamed file still decodes, and a damaged native file is an error, never a
// silent hand-over to the helper. A format nothing here can read fails with ErrUnsupportedAudio and
// a message that names the reason.
func DecodeLocalFile(path string, ticker Ticker) (audio *Audio, err error) {
	defer func() {
		if p := recover(); p != nil {
			audio, err = nil, fmt.Errorf("analyzer: malformed audio: %v", p)
		}
	}()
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
		audio, err = DecodeWAV(br)
	case sniffFLAC:
		audio, err = DecodeFLAC(br)
	case sniffMP3Sync:
		if FindAVDecBinary() == "" {
			audio, err = DecodeMP3(br)
		} else {
			// The stock helper's optimized MP3 decoder is several times faster on
			// the armhf deck CPU than the pure-Go fallback used without a helper.
			err = fmt.Errorf("%w: MP3 uses the stock helper when installed", ErrUnsupportedAudio)
		}
	case sniffAIFF:
		audio, err = DecodeAIFF(br)
	case sniffOgg:
		if oggIsVorbis(br) {
			audio, err = decodeOggVorbis(br, ticker, MaxDecodedSamples)
		} else {
			err = fmt.Errorf("%w: Ogg audio that is not Vorbis (Opus)", ErrUnsupportedAudio)
		}
	default:
		// MP4/M4A, ALAC, raw AAC and anything else only the helper can name.
		err = fmt.Errorf("%w: %s", ErrUnsupportedAudio, containerName(kind, path))
	}
	_ = f.Close()
	if err == nil || !errors.Is(err, ErrUnsupportedAudio) {
		return audio, err
	}
	return decodeViaHelper(path, ticker, err)
}

// AnalyzeLocalFile is AnalyzeFile for every format of AudioExtensions (see DecodeLocalFile).
func AnalyzeLocalFile(path string, opts Options) (*Audio, *Result, error) {
	a, err := DecodeLocalFile(path, opts.Ticker)
	if err != nil {
		return nil, nil, err
	}
	res, err := Analyze(a, opts)
	if err != nil {
		return nil, nil, err
	}
	// A grid measured on libav's PCM is on libav's timeline; Engine plays some formats from another
	// start (an AAC with an edit list is trimmed twice), so it is moved onto Engine's, as BeatGridX's is.
	if a.Decoder != "" {
		if tl, terr := ProbeTimeline(path); terr == nil {
			res.alignToEngine(tl)
		}
	}
	return a, res, nil
}

// alignToEngine moves the DSP beat grid onto Engine's playback timeline: EngineSample = decoded sample +
// tl.FFmpegToEngineSamples, when the AudioTimeline rule for the file is exact. Positions inside the
// track keep their lattice; the first beat stays within the first beat period, like Analyze's own.
func (r *Result) alignToEngine(tl TimelineInfo) {
	shift := tl.FFmpegToEngineSec
	if !tl.Exact || shift == 0 || math.IsNaN(shift) || math.IsInf(shift, 0) || r.BPM <= 0 || r.SampleRate <= 0 {
		return
	}
	period := 60 / r.BPM
	fb := math.Mod(r.FirstBeat+shift, period)
	if fb < 0 {
		fb += period
	}
	r.FirstBeat = fb
	r.Beatgrid = buildBeatgrid(r.BPM, fb, r.SampleRate, r.TotalSamples)
}

// oggIsVorbis peeks at the first Ogg packet: Vorbis starts with "\x01vorbis", Opus with "OpusHead".
// It reads nothing from br.
func oggIsVorbis(br interface{ Peek(int) ([]byte, error) }) bool {
	head, _ := br.Peek(64)
	return bytes.Contains(head, []byte("\x01vorbis")) || !bytes.Contains(head, []byte("OpusHead"))
}

func containerName(kind sniffKind, path string) string {
	switch kind {
	case sniffMP4:
		return "MP4/M4A audio (AAC or ALAC)"
	case sniffADTS:
		return "raw AAC audio"
	}
	if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."); ext != "" {
		return "." + ext + " audio"
	}
	return "this audio"
}

// decodeViaHelper decodes path with enginex-avdec (stock libav), or with ffmpeg when no helper is
// installed, reading all of it into mono PCM bounded by MaxDecodedSamples. why is the reason the
// native decoders could not take the file; when the helper cannot either, the error wraps why
// (so errors.Is(err, ErrUnsupportedAudio) holds) and says what is missing.
func decodeViaHelper(path string, ticker Ticker, why error) (*Audio, error) {
	var s MonoStream
	var helperErr error
	avdecAvailable := FindAVDecBinary() != ""
	if avdecAvailable {
		if avs, err := OpenAVDecFramed(path, 0, ticker); err == nil {
			s = avs
		} else if helperWasCanceled(err) {
			return nil, err
		} else {
			helperErr = err
		}
	}
	if s == nil {
		if avs, err := OpenFFmpegStream(path, 0, ticker); err == nil {
			s = avs
		} else if helperWasCanceled(err) {
			return nil, err
		} else if helperErr == nil {
			helperErr = err
		}
	}
	if s == nil {
		if !avdecAvailable && errors.Is(helperErr, exec.ErrNotFound) {
			return nil, fmt.Errorf("%w for %s: enginex-avdec is not installed, so this format cannot be decoded", why, filepath.Base(path))
		}
		if !avdecAvailable {
			// A known unsupported codec from an installed ffmpeg remains an
			// unsupported-format answer. An installed enginex-avdec failure,
			// however, is a real decoder failure and must keep its original error.
			return nil, fmt.Errorf("%w for %s: ffmpeg could not decode it: %w", why, filepath.Base(path), helperErr)
		}
		return nil, fmt.Errorf("analyzer: decoder helper could not open %s: %w", filepath.Base(path), helperErr)
	}
	return readAllMono(s)
}

// readAllMono drains s into an Audio and closes it. A helper that fails part-way is an error: PCM
// that stops early is never analyzed as if it were the whole track.
func readAllMono(s MonoStream) (a *Audio, err error) {
	meta := s.Meta()
	defer func() {
		if cerr := s.Close(); err == nil && cerr != nil {
			a, err = nil, cerr
		}
	}()
	out := &Audio{SampleRate: meta.SampleRate, Channels: meta.Channels, BitsPerSample: meta.BitsPerSample, Format: meta.Format, Decoder: meta.Decoder}
	buf := make([]float32, 16384)
	for {
		n, rerr := s.ReadMono(buf)
		if len(out.Samples)+n > MaxDecodedSamples {
			return nil, errors.New("analyzer: PCM memory limit exceeded")
		}
		out.Samples = appendMonoSamples(out.Samples, buf[:n])
		if errors.Is(rerr, io.EOF) {
			return out, nil
		}
		if rerr != nil {
			return nil, rerr
		}
	}
}

func appendMonoSamples(dst, src []float32) []float32 {
	need := len(dst) + len(src)
	if need > cap(dst) {
		grow := cap(dst) / 8
		if grow < 16384 {
			grow = 16384
		}
		capacity := cap(dst) + grow
		if capacity < need {
			capacity = need
		}
		if capacity > MaxDecodedSamples {
			capacity = MaxDecodedSamples
		}
		next := make([]float32, len(dst), capacity)
		copy(next, dst)
		dst = next
	}
	dst = dst[:need]
	copy(dst[len(dst)-len(src):], src)
	return dst
}
