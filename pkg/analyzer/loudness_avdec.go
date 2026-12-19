package analyzer

import (
	"errors"
	"io"
	"os/exec"
)

// Loudness of a file read by the libav helper in STEREO (enginex-avdec --framed-stereo): MP3, AAC/M4A, ALAC, Opus,
// WMA and the other formats the native readers do not take, and a file with more than two channels (mixed down to
// L/R by libav). The helper decodes a track in a few seconds where the pure-Go decoders need a minute on the deck,
// and the meter measures a real stereo pair instead of the mono mix (up to about 1 LU low for a wide stereo track).
//
// The helper is a child of the worker thread that calls MeasureFileLoudness. Go forks it from that thread, so it
// inherits the thread's SCHED_IDLE, nice, I/O class and CPU set (resourceguard.Guard.Run); nothing here resets
// them. A read the caller ends (its ticker returns an error: a deck needs the disk, the job is cancelled) closes
// the stream, and closing kills the child and waits for it: no zombie, no orphan.

// avdecStereoUnavailable reports an error that is the helper's, not the caller's: no helper installed, one that does
// not know the stereo mode, a decode failure or a crash. The caller falls back to the paths that need no helper
// stereo mode. Anything else (a cancelled context, an error the ticker returned) ends the measurement as it is.
func avdecStereoUnavailable(err error) bool {
	if err == nil || helperWasCanceled(err) {
		return false
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return true
	}
	return errors.Is(err, errAVDecStereoHeader)
}

var errAVDecStereoHeader = errors.New("analyzer: avdec stereo stream not started")

// measureAVDecStereo measures path on the helper's stereo PCM. It returns an error for which avdecStereoUnavailable
// is true when the helper cannot do it.
func measureAVDecStereo(path string, ticker Ticker) (FileLoudness, error) {
	if FindAVDecBinary() == "" {
		return FileLoudness{}, errAVDecStereoHeader
	}
	s, err := OpenAVDecFramedStereo(path, 0, ticker)
	if err != nil {
		if helperWasCanceled(err) {
			return FileLoudness{}, err
		}
		// A start or header failure (an old helper that does not know the mode, a file libav cannot open).
		return FileLoudness{}, errors.Join(errAVDecStereoHeader, err)
	}
	defer s.Close() // kills and reaps the child if the read ends early
	outCh := s.OutChannels()
	sr := s.Meta().SampleRate
	m := NewLoudnessMeter(sr, true)
	if outCh == 2 {
		m = NewStereoLoudnessMeter(sr)
	}
	l := make([]float32, loudnessChunk)
	var r []float32
	if outCh == 2 {
		r = make([]float32, loudnessChunk)
	}
	frames := 0
	for {
		n, rerr := s.ReadChannels(l, r)
		if n > 0 {
			frames += n
			if outCh == 2 {
				m.WriteStereo(l[:n], r[:n])
			} else {
				m.Write(l[:n])
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return FileLoudness{}, rerr
		}
	}
	if frames == 0 {
		return FileLoudness{}, errAVDecStereoHeader // the helper decoded nothing: let the other readers try
	}
	// Stereo is "measured on the real channels": a mixdown of more than two channels is not.
	return finishLoudness(m, s.Meta().Channels <= 2)
}
