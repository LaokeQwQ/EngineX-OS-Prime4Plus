package bgxfrontend

import (
	"math"
	"sync"
)

const (
	DefaultSampleRate = 22050
	LogMelNFFT        = 1024
	LogMelHop         = 441
	LogMelFMin        = 30.0
	LogMelFMax        = 11000.0
	LogMelNMels       = 128
	LogMelLogMult     = 1000.0
	LogMelFPS         = 50.0
)

type melBand32 struct {
	start   int
	weights []float32 // pre-scaled by LogMelLogMult / sqrt(LogMelNFFT)
}

var (
	logMelTablesOnce sync.Once
	cachedHann32     []float32
	cachedMelBands32 []melBand32
)

func getLogMelTables() ([]float32, []melBand32) {
	logMelTablesOnce.Do(func() {
		nfft := LogMelNFFT
		nFreqs := nfft/2 + 1
		win := make([]float32, nfft)
		for i := 0; i < nfft; i++ {
			win[i] = float32(0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)/float64(nfft))))
		}
		cachedHann32 = win
		scale := LogMelLogMult / math.Sqrt(float64(nfft))
		cachedMelBands32 = buildSlaneyMelFilterbank32(nFreqs, LogMelFMin, LogMelFMax, LogMelNMels, DefaultSampleRate, scale)
	})
	return cachedHann32, cachedMelBands32
}

// LogMelExtractor computes Beat This!-compatible 128-bin log-mel spectrograms at 50 fps.
// Matches beat_this.preprocessing.LogMelSpect:
//
//	sample_rate=22050, n_fft=1024, hop_length=441, f_min=30, f_max=11000,
//	n_mels=128, mel_scale="slaney", norm=None, normalized="frame_length",
//	power=1, center=True, pad_mode="reflect", periodic Hann window, log1p(1000*mel).
type LogMelExtractor struct {
	SampleRate int
	NFFT       int
	HopLength  int
	NMels      int
	LogMult    float64

	rfft   *RealFFT32Plan
	window []float32
	bands  []melBand32

	// reusable per-frame scratch buffers
	re  []float32
	im  []float32
	mag []float32

	// optional fused 50-fps spectral-flux onset tracking (reuses re/im without a second FFT pass)
	onsetEnabled bool
	onsetLo      int
	onsetHi      int
	onsetPrev    []float32
	onsetHasPrev bool
	onsetOut     []float64
}

// NewLogMelExtractor constructs a Beat This! LogMelSpect-compatible extractor.
func NewLogMelExtractor() *LogMelExtractor {
	win, bands := getLogMelTables()
	nfft := LogMelNFFT
	nFreqs := nfft/2 + 1
	return &LogMelExtractor{
		SampleRate: DefaultSampleRate,
		NFFT:       nfft,
		HopLength:  LogMelHop,
		NMels:      LogMelNMels,
		LogMult:    LogMelLogMult,
		rfft:       NewRealFFT32Plan(nfft),
		window:     win,
		bands:      bands,
		re:         make([]float32, nFreqs),
		im:         make([]float32, nFreqs),
		mag:        make([]float32, nFreqs),
	}
}

func hzToMelSlaney(freq float64) float64 {
	const (
		fSp       = 200.0 / 3.0
		minLogHz  = 1000.0
		minLogMel = minLogHz / fSp // 15.0
	)
	logStep := math.Log(6.4) / 27.0
	if freq >= minLogHz {
		return minLogMel + math.Log(freq/minLogHz)/logStep
	}
	return freq / fSp
}

func melToHzSlaney(mel float64) float64 {
	const (
		fSp       = 200.0 / 3.0
		minLogHz  = 1000.0
		minLogMel = minLogHz / fSp
	)
	logStep := math.Log(6.4) / 27.0
	if mel >= minLogMel {
		return minLogHz * math.Exp(logStep*(mel-minLogMel))
	}
	return fSp * mel
}

func buildSlaneyMelFilterbank32(nFreqs int, fMin, fMax float64, nMels, sampleRate int, scale float64) []melBand32 {
	allFreqs := make([]float64, nFreqs)
	nyq := float64(sampleRate / 2)
	for k := 0; k < nFreqs; k++ {
		allFreqs[k] = nyq * float64(k) / float64(nFreqs-1)
	}
	mMin := hzToMelSlaney(fMin)
	mMax := hzToMelSlaney(fMax)
	fPts := make([]float64, nMels+2)
	for i := 0; i < nMels+2; i++ {
		m := mMin + (mMax-mMin)*float64(i)/float64(nMels+1)
		fPts[i] = melToHzSlaney(m)
	}

	bands := make([]melBand32, nMels)
	for m := 0; m < nMels; m++ {
		fLeft := fPts[m]
		fCenter := fPts[m+1]
		fRight := fPts[m+2]
		dLeft := fCenter - fLeft
		dRight := fRight - fCenter

		start := -1
		end := -1
		tmp := make([]float32, nFreqs)
		for k := 0; k < nFreqs; k++ {
			f := allFreqs[k]
			down := (f - fLeft) / dLeft
			up := (fRight - f) / dRight
			w := down
			if up < w {
				w = up
			}
			if w > 0.0 {
				tmp[k] = float32(w * scale)
				if start < 0 {
					start = k
				}
				end = k + 1
			}
		}
		if start >= 0 {
			wSlice := make([]float32, end-start)
			copy(wSlice, tmp[start:end])
			bands[m] = melBand32{start: start, weights: wSlice}
		}
	}
	return bands
}

// reflectIndex mirrors index i into [0, n-1] without repeating boundary samples (matching PyTorch reflect pad).
func reflectIndex(i, n int) int {
	if n <= 1 {
		return 0
	}
	period := 2 * (n - 1)
	i %= period
	if i < 0 {
		i += period
	}
	if i >= n {
		i = period - i
	}
	return i
}

// Extract computes the log-mel spectrogram for mono 22,050 Hz samples.
// Returns flat row-major float32 slice of length nFrames * 128 and nFrames.
func (e *LogMelExtractor) Extract(samples []float32) ([]float32, int) {
	n := len(samples)
	if n == 0 {
		return nil, 0
	}
	pad := e.NFFT / 2
	nFrames := 1 + n/e.HopLength
	out := make([]float32, nFrames*e.NMels)

	for t := 0; t < nFrames; t++ {
		center := t * e.HopLength
		start := center - pad
		if start >= 0 && start+e.NFFT <= n {
			e.computeFrame(samples[start:start+e.NFFT], out[t*e.NMels:(t+1)*e.NMels])
		} else {
			var frame [LogMelNFFT]float32
			for i := 0; i < e.NFFT; i++ {
				frame[i] = samples[reflectIndex(start+i, n)]
			}
			e.computeFrame(frame[:], out[t*e.NMels:(t+1)*e.NMels])
		}
	}
	return out, nFrames
}

// ExtractWindow computes exact reflect-padded log-mel frames for global frame indices [w0, w1),
// where pcm holds 22,050 Hz mono samples starting at global sample index pcmStartSample and
// totalSamples is the track's total sample length (used only for boundary reflection at EOF).
func (e *LogMelExtractor) ExtractWindow(pcm []float32, pcmStartSample, totalSamples int64, w0, w1 int) []float32 {
	count := w1 - w0
	if count <= 0 || len(pcm) == 0 {
		return nil
	}
	pad := int64(e.NFFT / 2)
	nfft := int64(e.NFFT)
	hop := int64(e.HopLength)
	pcmEnd := pcmStartSample + int64(len(pcm))
	out := make([]float32, count*e.NMels)
	var frameBuf [LogMelNFFT]float32
	for i := 0; i < count; i++ {
		t := int64(w0 + i)
		start := t*hop - pad
		dst := out[i*e.NMels : (i+1)*e.NMels]
		if start >= pcmStartSample && start+nfft <= pcmEnd {
			local := int(start - pcmStartSample)
			e.computeFrame(pcm[local:local+e.NFFT], dst)
		} else {
			for k := 0; k < e.NFFT; k++ {
				g := start + int64(k)
				var idx int64
				if totalSamples <= pad {
					idx = int64(reflectIndex(int(g), int(totalSamples)))
				} else {
					idx = g
					if idx < 0 {
						idx = -idx
					} else if idx >= totalSamples {
						idx = 2*(totalSamples-1) - idx
					}
				}
				local := int(idx - pcmStartSample)
				if local < 0 {
					local = 0
				} else if local >= len(pcm) {
					local = len(pcm) - 1
				}
				frameBuf[k] = pcm[local]
			}
			e.computeFrame(frameBuf[:], dst)
		}
	}
	return out
}

func (e *LogMelExtractor) computeFrame(frame []float32, dst []float32) {
	re := e.re
	im := e.im
	mag := e.mag
	nFreqs := e.NFFT/2 + 1
	e.rfft.ForwardWindowed(frame, e.window, re, im)
	if e.onsetEnabled && len(e.onsetOut) < 270000 {
		lo, hi := e.onsetLo, e.onsetHi
		n := hi - lo
		if !e.onsetHasPrev {
			onsetFluxFast(re[lo:hi], im[lo:hi], e.onsetPrev, n, true)
			e.onsetHasPrev = true
			e.onsetOut = append(e.onsetOut, 0.0)
		} else {
			v := float64(onsetFluxFast(re[lo:hi], im[lo:hi], e.onsetPrev, n, false))
			e.onsetOut = append(e.onsetOut, v)
		}
	}
	magScaleF32Fast(re, im, mag, 1.0, nFreqs)

	_ = dst[e.NMels-1]
	for m, b := range e.bands {
		w := b.weights
		nw := len(w)
		if nw == 0 {
			dst[m] = 0
			continue
		}
		s := mag[b.start : b.start+nw]
		var sum float32
		j := 0
		for ; j+3 < nw; j += 4 {
			sum += s[j]*w[j] + s[j+1]*w[j+1] + s[j+2]*w[j+2] + s[j+3]*w[j+3]
		}
		for ; j < nw; j++ {
			sum += s[j] * w[j]
		}
		dst[m] = sum
	}
	log1pVecF32Fast(dst, e.NMels)
}

// LogMelStream computes exact reflect-padded Beat This! log-mel spectrograms incrementally
// over chunks of 22,050 Hz mono samples without buffering the entire waveform in memory.
type LogMelStream struct {
	ext       *LogMelExtractor
	buf       []float32
	bufStart  int64 // global index of buf[0]
	totalSrc  int64
	nextFrame int64
	out       []float32
	zeroRow   [LogMelNMels]float32
	rowBuf    [LogMelNMels]float32
}

// NewLogMelStream creates a streaming log-mel extractor.
func NewLogMelStream() *LogMelStream {
	return &LogMelStream{
		ext: NewLogMelExtractor(),
	}
}

// EnableOnsetFlux fuses 50 fps log-magnitude spectral flux computation into
// the streaming LogMel FFT pass so callers avoid running a separate 200 fps STFT.
func (s *LogMelStream) EnableOnsetFlux() {
	_, lo, hi := getOnsetTables()
	s.ext.onsetEnabled = true
	s.ext.onsetLo = lo
	s.ext.onsetHi = hi
	s.ext.onsetPrev = make([]float32, hi-lo)
	s.ext.onsetHasPrev = false
	s.ext.onsetOut = nil
}

// OnsetFlux returns the accumulated spectral flux envelope and its frame rate (LogMelFPS).
func (s *LogMelStream) OnsetFlux() ([]float64, float64) {
	out := s.ext.onsetOut
	s.ext.onsetOut = nil
	return out, LogMelFPS
}

// ReserveFrames pre-allocates capacity for nFrames output frames to avoid slice doubling overhead.
func (s *LogMelStream) ReserveFrames(nFrames int) {
	if nFrames <= 0 {
		return
	}
	want := nFrames * s.ext.NMels
	if cap(s.out) < want {
		nb := make([]float32, len(s.out), want)
		copy(nb, s.out)
		s.out = nb
	}
}

// ProcessFrames feeds a chunk of 22,050 Hz mono samples and invokes onFrame for each
// newly completed 128-bin log-mel frame without buffering the full spectrogram in memory.
// The slice passed to onFrame is reused across calls and must be copied if retained.
func (s *LogMelStream) ProcessFrames(chunk []float32, onFrame func(row []float32)) {
	if len(chunk) == 0 {
		return
	}
	s.buf = append(s.buf, chunk...)
	s.totalSrc += int64(len(chunk))

	pad := int64(s.ext.NFFT / 2)
	nfft := int64(s.ext.NFFT)
	hop := int64(s.ext.HopLength)

	if s.totalSrc <= pad {
		return
	}

	var frameBuf [LogMelNFFT]float32
	row := s.rowBuf[:]
	for {
		start := s.nextFrame*hop - pad
		end := start + nfft
		if end > s.totalSrc {
			break
		}
		if start >= 0 {
			local := int(start - s.bufStart)
			s.ext.computeFrame(s.buf[local:local+s.ext.NFFT], row)
		} else {
			for i := 0; i < s.ext.NFFT; i++ {
				g := start + int64(i)
				if g < 0 {
					g = -g
				}
				frameBuf[i] = s.buf[int(g-s.bufStart)]
			}
			s.ext.computeFrame(frameBuf[:], row)
		}
		onFrame(row)
		s.nextFrame++
	}

	minKeep := s.nextFrame*hop - pad
	if minKeep < 0 {
		minKeep = 0
	}
	rightKeep := s.totalSrc - pad - 1
	if rightKeep < minKeep {
		minKeep = rightKeep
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

// FinishFrames flushes the trailing right-reflect-padded frames through onFrame and returns
// the total number of frames emitted across the stream.
func (s *LogMelStream) FinishFrames(onFrame func(row []float32)) int {
	n := s.totalSrc
	if n == 0 {
		return 0
	}
	pad := int64(s.ext.NFFT / 2)
	hop := int64(s.ext.HopLength)
	nFrames := 1 + n/hop

	var frameBuf [LogMelNFFT]float32
	row := s.rowBuf[:]
	for s.nextFrame < nFrames {
		start := s.nextFrame*hop - pad
		for i := 0; i < s.ext.NFFT; i++ {
			g := start + int64(i)
			var idx int64
			if n <= pad {
				idx = int64(reflectIndex(int(g), int(n)))
			} else {
				idx = g
				if idx < 0 {
					idx = -idx
				} else if idx >= n {
					idx = 2*(n-1) - idx
				}
			}
			frameBuf[i] = s.buf[int(idx-s.bufStart)]
		}
		s.ext.computeFrame(frameBuf[:], row)
		onFrame(row)
		s.nextFrame++
	}
	s.buf = nil
	return int(nFrames)
}

// Process feeds a chunk of 22,050 Hz mono samples and accumulates log-mel frames internally.
func (s *LogMelStream) Process(chunk []float32) {
	s.ProcessFrames(chunk, func(row []float32) {
		s.out = append(s.out, row...)
	})
}

// Finish flushes the final right-reflect-padded frames and returns (flat [T*128], T).
func (s *LogMelStream) Finish() ([]float32, int) {
	nFrames := s.FinishFrames(func(row []float32) {
		s.out = append(s.out, row...)
	})
	if nFrames == 0 {
		return nil, 0
	}
	return s.out, nFrames
}
