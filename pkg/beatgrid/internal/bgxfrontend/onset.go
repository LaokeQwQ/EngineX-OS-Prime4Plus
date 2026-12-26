package bgxfrontend

import (
	"math"
	"sync"
)

const (
	OnsetSampleRate = 22050
	OnsetNFFT       = 1024
	OnsetHop        = 110
	OnsetFMin       = 30.0
	OnsetFMax       = 11000.0
	OnsetFPS        = float64(OnsetSampleRate) / float64(OnsetHop)
)

var (
	onsetTablesOnce sync.Once
	cachedOnsetWin  []float32
	cachedOnsetLo   int
	cachedOnsetHi   int
)

func getOnsetTables() ([]float32, int, int) {
	onsetTablesOnce.Do(func() {
		nfft := OnsetNFFT
		win := make([]float32, nfft)
		// numpy.hanning(N) is symmetric: 0.5 - 0.5*cos(2*pi*i/(N-1))
		for i := 0; i < nfft; i++ {
			win[i] = float32(0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)/float64(nfft-1))))
		}
		lo, hi := -1, 0
		for k := 0; k <= nfft/2; k++ {
			f := float64(k) * float64(OnsetSampleRate) / float64(nfft)
			if f >= OnsetFMin && f <= OnsetFMax {
				if lo < 0 {
					lo = k
				}
				hi = k + 1
			}
		}
		cachedOnsetWin = win
		cachedOnsetLo = lo
		cachedOnsetHi = hi
	})
	return cachedOnsetWin, cachedOnsetLo, cachedOnsetHi
}

// OnsetExtractor computes the DSP log-magnitude spectral flux envelope from BeatGridX solver/onset.py:
//
//	22.05 kHz, n_fft=1024, hop=110, zero-padded by n_fft/2 on both sides, symmetric Hann window
//	(matching numpy.hanning(1024)), unnormalized rfft, band 30 Hz..11 kHz, log1p(100*|S|),
//	half-wave rectified first difference summed across frequency.
type OnsetExtractor struct {
	rfft    *RealFFT32Plan
	window  []float32
	bandLo  int
	bandHi  int // exclusive
	re      []float32
	im      []float32
	prevLog []float32
	hasPrev bool
}

// NewOnsetExtractor creates a reusable onset flux extractor.
func NewOnsetExtractor() *OnsetExtractor {
	win, lo, hi := getOnsetTables()
	nfft := OnsetNFFT
	nFreqs := nfft/2 + 1
	return &OnsetExtractor{
		rfft:    NewRealFFT32Plan(nfft),
		window:  win,
		bandLo:  lo,
		bandHi:  hi,
		re:      make([]float32, nFreqs),
		im:      make([]float32, nFreqs),
		prevLog: make([]float32, hi-lo),
	}
}

// Extract computes the full onset flux envelope from mono 22,050 Hz samples.
// Returns (flux, envFPS).
func (o *OnsetExtractor) Extract(samples []float32) ([]float64, float64) {
	s := NewOnsetStream()
	if len(samples) > 0 {
		s.ReserveFrames(1 + len(samples)/OnsetHop)
	}
	s.Process(samples)
	return s.Finish()
}

func (o *OnsetExtractor) stepFrame32(frame []float32) float64 {
	o.rfft.ForwardWindowed(frame, o.window, o.re, o.im)
	lo := o.bandLo
	hi := o.bandHi
	n := hi - lo
	if !o.hasPrev {
		onsetFluxFast(o.re[lo:hi], o.im[lo:hi], o.prevLog, n, true)
		o.hasPrev = true
		return 0.0
	}
	return float64(onsetFluxFast(o.re[lo:hi], o.im[lo:hi], o.prevLog, n, false))
}

// OnsetStream computes the exact zero-padded onset flux envelope incrementally.
type OnsetStream struct {
	ext       *OnsetExtractor
	hop       int
	buf       []float32
	bufStart  int64
	totalSrc  int64
	nextFrame int64
	out       []float64
}

// NewOnsetStream creates a streaming onset flux extractor using default OnsetHop (110, ~200 fps).
func NewOnsetStream() *OnsetStream {
	return NewOnsetStreamWithHop(OnsetHop)
}

// NewOnsetStreamWithHop creates a streaming onset flux extractor with an explicit hop size in samples
// at 22,050 Hz (e.g., 110 -> 200.45 fps, 220 -> 100.23 fps). Defaults to OnsetHop if hop <= 0.
func NewOnsetStreamWithHop(hop int) *OnsetStream {
	if hop <= 0 {
		hop = OnsetHop
	}
	return &OnsetStream{
		ext: NewOnsetExtractor(),
		hop: hop,
	}
}

// HopLength returns the active hop length in samples at 22,050 Hz.
func (s *OnsetStream) HopLength() int {
	if s.hop <= 0 {
		return OnsetHop
	}
	return s.hop
}

// FPS returns the onset envelope sample rate in frames per second.
func (s *OnsetStream) FPS() float64 {
	return float64(OnsetSampleRate) / float64(s.HopLength())
}

// ReserveFrames pre-allocates capacity for nFrames onset flux frames.
func (s *OnsetStream) ReserveFrames(nFrames int) {
	if nFrames <= 0 {
		return
	}
	if cap(s.out) < nFrames {
		nb := make([]float64, len(s.out), nFrames)
		copy(nb, s.out)
		s.out = nb
	}
}

// Process feeds a chunk of 22,050 Hz mono samples.
func (s *OnsetStream) Process(chunk []float32) {
	if len(chunk) == 0 {
		return
	}
	s.buf = append(s.buf, chunk...)
	s.totalSrc += int64(len(chunk))

	const pad = int64(OnsetNFFT / 2)
	const nfft = int64(OnsetNFFT)
	hop := int64(s.HopLength())

	var frame [OnsetNFFT]float32
	for {
		start := s.nextFrame*hop - pad
		end := start + nfft
		if end > s.totalSrc {
			break
		}
		if start >= 0 {
			local := int(start - s.bufStart)
			s.out = append(s.out, s.ext.stepFrame32(s.buf[local:local+OnsetNFFT]))
		} else {
			for i := 0; i < OnsetNFFT; i++ {
				g := start + int64(i)
				if g < 0 {
					frame[i] = 0
				} else {
					frame[i] = s.buf[int(g-s.bufStart)]
				}
			}
			s.out = append(s.out, s.ext.stepFrame32(frame[:]))
		}
		s.nextFrame++
	}

	minKeep := s.nextFrame*hop - pad
	if minKeep < 0 {
		minKeep = 0
	}
	if minKeep > s.bufStart {
		drop := int(minKeep - s.bufStart)
		if drop > len(s.buf) {
			drop = len(s.buf)
		}
		copy(s.buf, s.buf[drop:])
		s.buf = s.buf[:len(s.buf)-drop]
		s.bufStart += int64(drop)
	}
}

// Finish flushes trailing zero-padded frames and returns (flux, envFPS).
func (s *OnsetStream) Finish() ([]float64, float64) {
	n := s.totalSrc
	fps := s.FPS()
	if n == 0 {
		return nil, fps
	}
	const pad = int64(OnsetNFFT / 2)
	hop := int64(s.HopLength())
	nFrames := 1 + n/hop

	var frame [OnsetNFFT]float32
	for s.nextFrame < nFrames {
		start := s.nextFrame*hop - pad
		for i := 0; i < OnsetNFFT; i++ {
			g := start + int64(i)
			if g < 0 || g >= n {
				frame[i] = 0
			} else {
				frame[i] = s.buf[int(g-s.bufStart)]
			}
		}
		s.out = append(s.out, s.ext.stepFrame32(frame[:]))
		s.nextFrame++
	}
	s.buf = nil
	return s.out, fps
}
