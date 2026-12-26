package analyzer

import (
	"errors"
	"fmt"
	"io"
	"math"
)

// StreamAnalyzeOptions configures single-pass O(1)-RAM streaming analysis.
type StreamAnalyzeOptions struct {
	Ticker Ticker
	// OnChunk, if non-nil, receives every decoded mono float32 chunk at the stream's
	// native sample rate in the same pass as waveform and key extraction.
	OnChunk func(chunk []float32) error
	// OnOverview receives progressive native overview blocks while decoding. The
	// blocks use the same 24-byte header and RGB bytes as the final overview,
	// with the first header count set to the number of bins in that block and
	// the second count set to OverviewEntries. It is only called when the input
	// has a reliable TotalFramesHint.
	OnOverview func(block []byte) error
	// SkipKey disables streaming key detection (leaves Result.Key zero).
	SkipKey bool
	// SkipWaveform skips building the high-resolution 105 pts/s Res.Waveform
	// slice while still computing Overview, BandPeaks, Loudness, and Key.
	SkipWaveform bool
	// MaxKeySeconds overrides the default 600 s key-analysis window when > 0.
	MaxKeySeconds int
}

// Cap streaming waveform raw bins to keep multi-hour DJ sets to a few MB of RAM (about 21 minutes
// at the full 105 pts/s; longer tracks halve the resolution each time the cap is reached, keeping
// the exact 1024-bin Overview and exact TotalSamples). A variable only so tests can lower it.
var maxStreamWaveformEntries = 128 * 1024

const (
	// Cap harmonic chroma accumulation at 10 minutes so multi-hour DJ sets do not waste
	// CPU running thousands of redundant key FFTs.
	maxStreamKeySeconds = 600
)

type waveRawAcc struct {
	peak [3]float32
	sq   [3]float32
}

// biquadFast is a value-typed RBJ biquad (Direct Form II Transposed, float64 state)
// with zero heap indirection for fast streaming 3-band crossover filtering.
type biquadFast struct {
	b0, b1, b2, a1, a2 float64
	z1, z2             float64
}

func makeLowpassFast(sr, fc, q float64) biquadFast {
	w := 2 * math.Pi * fc / sr
	alpha := math.Sin(w) / (2 * q)
	cos := math.Cos(w)
	a0 := 1 + alpha
	return biquadFast{
		b0: (1 - cos) / 2 / a0, b1: (1 - cos) / a0, b2: (1 - cos) / 2 / a0,
		a1: -2 * cos / a0, a2: (1 - alpha) / a0,
	}
}

func makeHighpassFast(sr, fc, q float64) biquadFast {
	w := 2 * math.Pi * fc / sr
	alpha := math.Sin(w) / (2 * q)
	cos := math.Cos(w)
	a0 := 1 + alpha
	return biquadFast{
		b0: (1 + cos) / 2 / a0, b1: -(1 + cos) / a0, b2: (1 + cos) / 2 / a0,
		a1: -2 * cos / a0, a2: (1 - alpha) / a0,
	}
}

type streamKeyState struct {
	factor int
	decim  int
	lowSR  int
	f1, f2 biquadFast
	inIdx  int64
	maxIn  int64
	st     *stft
	acc    *keyAccumulator
	ring   []float32
	cfg    keyConfig
}

func newStreamKeyState(sr, maxKeySec int) *streamKeyState {
	factor := int(math.Round(float64(sr) / float64(analysisRate)))
	if factor < 1 {
		factor = 1
	}
	lowSR := sr / factor
	if lowSR < 1 {
		lowSR = sr
	}
	cut := 0.45 * float64(lowSR)
	cfg := defaultKeyConfig
	if maxKeySec <= 0 {
		maxKeySec = maxStreamKeySeconds
	}
	return &streamKeyState{
		factor: factor,
		lowSR:  lowSR,
		f1:     makeLowpassFast(float64(sr), cut, butterworthQ),
		f2:     makeLowpassFast(float64(sr), cut, butterworthQ),
		maxIn:  int64(sr) * int64(maxKeySec),
		st:     newSTFT(cfg.fft, cfg.hop),
		acc:    newKeyAccumulator(cfg, lowSR),
		ring:   make([]float32, 0, cfg.fft+cfg.hop),
		cfg:    cfg,
	}
}

func (k *streamKeyState) process(chunk []float32) {
	if k.inIdx >= k.maxIn {
		return
	}
	rem := k.maxIn - k.inIdx
	if int64(len(chunk)) > rem {
		chunk = chunk[:rem]
	}
	if k.factor == 1 {
		k.ring = append(k.ring, chunk...)
		k.inIdx += int64(len(chunk))
	} else if hasDecimBiquadSIMD && len(chunk) > 0 {
		need := 0
		if len(chunk) > k.decim {
			need = (len(chunk)-1-k.decim)/k.factor + 1
		}
		base := len(k.ring)
		var dst *float32
		if need > 0 {
			if cap(k.ring) < base+need {
				bigger := make([]float32, base+need, max(base+need, cap(k.ring)*2))
				copy(bigger, k.ring)
				k.ring = bigger
			} else {
				k.ring = k.ring[:base+need]
			}
			dst = &k.ring[base]
		}
		wrote := decimBiquadSIMD(&chunk[0], dst, &k.f1, &k.f2, len(chunk), k.factor, &k.decim)
		k.ring = k.ring[:base+wrote]
		k.inIdx += int64(len(chunk))
	} else {
		f1, f2 := k.f1, k.f2
		fac := k.factor
		decim := k.decim
		for _, v := range chunk {
			x := float64(v)
			y1 := f1.b0*x + f1.z1
			f1.z1 = f1.b1*x - f1.a1*y1 + f1.z2
			f1.z2 = f1.b2*x - f1.a2*y1
			y2 := f2.b0*y1 + f2.z1
			f2.z1 = f2.b1*y1 - f2.a1*y2 + f2.z2
			f2.z2 = f2.b2*y1 - f2.a2*y2
			if decim == 0 {
				k.ring = append(k.ring, float32(y2))
				decim = fac
			}
			decim--
		}
		k.f1, k.f2 = f1, f2
		k.decim = decim
		k.inIdx += int64(len(chunk))
	}
	for len(k.ring) >= k.cfg.fft {
		k.acc.addMag(k.st.frameRange(k.ring[:k.cfg.fft], 0, k.acc.lo-1, k.acc.hi+1))
		n := copy(k.ring, k.ring[k.cfg.hop:])
		k.ring = k.ring[:n]
	}
}

func (k *streamKeyState) finish() (Key, float64) {
	if len(k.ring) > 0 {
		k.acc.addMag(k.st.frameRange(k.ring, 0, k.acc.lo-1, k.acc.hi+1))
		k.ring = nil
	}
	return k.acc.result()
}

// MeasureFile decodes a whole file without analyzing it: length, format and loudness, so a file that is damaged, cut
// off or another recording than expected is noticed. No tempo, grid, key or waveform.
func MeasureFile(path string, ticker Ticker) (meta StreamMeta, res *Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			res, err = nil, fmt.Errorf("analyzer: malformed audio: %v", p)
		}
	}()
	s, err := OpenStream(path, ticker)
	if err != nil {
		return StreamMeta{}, nil, err
	}
	open := true
	defer func() {
		if open {
			_ = s.Close()
		}
	}()
	meta = s.Meta()
	if meta.SampleRate < 8000 || meta.SampleRate > 384000 {
		return meta, nil, errors.New("analyzer: invalid sample rate (8000..384000)")
	}
	lm := NewLoudnessMeter(meta.SampleRate, true)
	buf := make([]float32, loudnessChunk)
	res = &Result{SampleRate: meta.SampleRate}
	for {
		if ticker != nil {
			if err := ticker.Tick(); err != nil {
				return meta, nil, err
			}
		}
		n, rerr := s.ReadMono(buf)
		lm.Write(buf[:n])
		res.TotalSamples += int64(n)
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return meta, nil, rerr
		}
	}
	open = false
	if err := s.Close(); err != nil { // a decoder that failed in the middle says so only here
		return meta, nil, err
	}
	if res.Duration = float64(res.TotalSamples) / float64(meta.SampleRate); res.Duration < 4 {
		return meta, nil, ErrTooShort
	}
	res.setLoudness(lm.Result())
	return meta, res, nil
}

// AnalyzeStream computes RGB Waveform, 1024-bin Overview, Loudness, BandPeaks, and Key
// in a single O(1)-PCM-memory streaming pass while forwarding every decoded chunk to
// opts.OnChunk (so BeatGridX neural inference runs in the exact same pass without
// materializing full-track PCM or duplicating decode work).
// bandPair64 is seven rows for two independent float64 biquads (low/high).
// The assembly holds a pair in each .2D register; z1/z2 occupy the final rows.
type bandPair64 [7][2]float64

func newBandPair64(low, high biquadFast) bandPair64 {
	return bandPair64{
		{low.b0, high.b0}, {low.b1, high.b1}, {low.b2, high.b2},
		{low.a1, high.a1}, {low.a2, high.a2}, {low.z1, high.z1}, {low.z2, high.z2},
	}
}

func (p *bandPair64) restore(low, high *biquadFast) {
	low.z1, high.z1 = p[5][0], p[5][1]
	low.z2, high.z2 = p[6][0], p[6][1]
}

func AnalyzeStream(s MonoStream, opts StreamAnalyzeOptions) (*Result, StreamMeta, error) {
	return analyzeStream(s, opts, hasBandPair64SIMD)
}

func analyzeStream(s MonoStream, opts StreamAnalyzeOptions, vector bool) (*Result, StreamMeta, error) {
	meta := s.Meta()
	if meta.SampleRate < 8000 || meta.SampleRate > 384000 {
		return nil, meta, errors.New("analyzer: invalid sample rate (8000..384000)")
	}
	sr := float64(meta.SampleRate)
	spe := sr / WaveformEntriesPerSecond
	var (
		raw      []waveRawAcc
		lp1, lp2 biquadFast
		mh1, mh2 biquadFast
		ml1, ml2 biquadFast
		hp1, hp2 biquadFast
		stage1   bandPair64
		stage2   bandPair64
	)
	if !opts.SkipWaveform {
		initCap := 4096
		if meta.TotalFramesHint > 0 {
			est := int(min(float64(maxStreamWaveformEntries), math.Ceil(float64(meta.TotalFramesHint)/spe)))
			if est > initCap {
				initCap = est + 16
			}
		}
		raw = make([]waveRawAcc, 0, initCap)

		lp1 = makeLowpassFast(sr, 200, butterworthQ)
		lp2 = makeLowpassFast(sr, 200, butterworthQ)
		mh1 = makeHighpassFast(sr, 200, butterworthQ)
		mh2 = makeHighpassFast(sr, 200, butterworthQ)
		ml1 = makeLowpassFast(sr, 2500, butterworthQ)
		ml2 = makeLowpassFast(sr, 2500, butterworthQ)
		hp1 = makeHighpassFast(sr, 2500, butterworthQ)
		hp2 = makeHighpassFast(sr, 2500, butterworthQ)
		stage1, stage2 = newBandPair64(lp1, hp1), newBandPair64(lp2, hp2)
	}
	ov := newOverviewAccHint(sr, meta.TotalFramesHint)
	ov.vector = vector
	lm := NewLoudnessMeter(meta.SampleRate, true)
	var keySt *streamKeyState
	if !opts.SkipKey {
		keySt = newStreamKeyState(meta.SampleRate, opts.MaxKeySeconds)
	}

	const chunkSize = 16384
	buf := make([]float32, chunkSize)
	var (
		totalSamples int64
		totalSq      float64
		curEntry     int
		nextBoundary = spe
		curPeak0     float32
		curPeak1     float32
		curPeak2     float32
		curSq0       float32
		curSq1       float32
		curSq2       float32
		hadInBin     bool
	)

	flushBin := func() {
		if !hadInBin {
			return
		}
		if curEntry < maxStreamWaveformEntries {
			raw = append(raw, waveRawAcc{
				peak: [3]float32{curPeak0, curPeak1, curPeak2},
				sq:   [3]float32{curSq0, curSq1, curSq2},
			})
		} else {
			// Coarsen 2:1 if track exceeds ~80 minutes so RAM remains bounded.
			half := len(raw) / 2
			for i := 0; i < half; i++ {
				a, b := raw[2*i], raw[2*i+1]
				for c := 0; c < 3; c++ {
					if b.peak[c] > a.peak[c] {
						a.peak[c] = b.peak[c]
					}
					a.sq[c] += b.sq[c]
				}
				raw[i] = a
			}
			raw = raw[:half]
			spe *= 2
			curEntry = half
			// The bin in progress is only the first half of the new, twice as wide entry `half`: it keeps
			// collecting until that entry's end (the caller moves the boundary there). Storing it now made
			// that entry half full and the next one one and a half entries wide.
			return
		}
		curEntry++
		curPeak0, curPeak1, curPeak2 = 0, 0, 0
		curSq0, curSq1, curSq2 = 0, 0, 0
		hadInBin = false
	}

	for {
		if opts.Ticker != nil {
			if err := opts.Ticker.Tick(); err != nil {
				return nil, meta, err
			}
		}
		n, rerr := s.ReadMono(buf)
		if n > 0 {
			chunk := buf[:n]
			if opts.SkipWaveform {
				totalSq += sumSqF32Fast(chunk)
				totalSamples += int64(len(chunk))
			} else {
				for len(chunk) > 0 {
					// Split at the same integer sample as the old per-sample >= check.
					// flushBin can move the boundary when it coarsens.
					take := min(int64(len(chunk)), int64(math.Ceil(nextBoundary))-totalSamples)
					if vector {
						// Preserve the float32 rounding before peak/energy accumulation.
						stats := [4]float32{curPeak0, curPeak2, curSq0, curSq2}
						wavePairASIMD(&stats, &stage1, &stage2, chunk[:take])
						curPeak0, curPeak2, curSq0, curSq2 = stats[0], stats[1], stats[2], stats[3]
						for _, v := range chunk[:take] {
							x := float64(v)
							totalSq += x * x
							// Mid 200 Hz .. 2.5 kHz
							m1 := mh1.b0*x + mh1.z1
							mh1.z1 = mh1.b1*x - mh1.a1*m1 + mh1.z2
							mh1.z2 = mh1.b2*x - mh1.a2*m1
							m2 := mh2.b0*m1 + mh2.z1
							mh2.z1 = mh2.b1*m1 - mh2.a1*m2 + mh2.z2
							mh2.z2 = mh2.b2*m1 - mh2.a2*m2
							m3 := ml1.b0*m2 + ml1.z1
							ml1.z1 = ml1.b1*m2 - ml1.a1*m3 + ml1.z2
							ml1.z2 = ml1.b2*m2 - ml1.a2*m3
							m4 := ml2.b0*m3 + ml2.z1
							ml2.z1 = ml2.b1*m3 - ml2.a1*m4 + ml2.z2
							ml2.z2 = ml2.b2*m3 - ml2.a2*m4

							fm := float32(m4)
							am := fm
							if am < 0 {
								am = -am
							}
							if am > curPeak1 {
								curPeak1 = am
							}
							curSq1 += fm * fm
						}
					} else {
						for _, v := range chunk[:take] {
							x := float64(v)
							totalSq += x * x

							// Low < 200 Hz (4th order Butterworth)
							l1 := lp1.b0*x + lp1.z1
							lp1.z1 = lp1.b1*x - lp1.a1*l1 + lp1.z2
							lp1.z2 = lp1.b2*x - lp1.a2*l1
							l2 := lp2.b0*l1 + lp2.z1
							lp2.z1 = lp2.b1*l1 - lp2.a1*l2 + lp2.z2
							lp2.z2 = lp2.b2*l1 - lp2.a2*l2

							// Mid 200 Hz .. 2.5 kHz
							m1 := mh1.b0*x + mh1.z1
							mh1.z1 = mh1.b1*x - mh1.a1*m1 + mh1.z2
							mh1.z2 = mh1.b2*x - mh1.a2*m1
							m2 := mh2.b0*m1 + mh2.z1
							mh2.z1 = mh2.b1*m1 - mh2.a1*m2 + mh2.z2
							mh2.z2 = mh2.b2*m1 - mh2.a2*m2
							m3 := ml1.b0*m2 + ml1.z1
							ml1.z1 = ml1.b1*m2 - ml1.a1*m3 + ml1.z2
							ml1.z2 = ml1.b2*m2 - ml1.a2*m3
							m4 := ml2.b0*m3 + ml2.z1
							ml2.z1 = ml2.b1*m3 - ml2.a1*m4 + ml2.z2
							ml2.z2 = ml2.b2*m3 - ml2.a2*m4

							// High > 2.5 kHz
							h1 := hp1.b0*x + hp1.z1
							hp1.z1 = hp1.b1*x - hp1.a1*h1 + hp1.z2
							hp1.z2 = hp1.b2*x - hp1.a2*h1
							h2 := hp2.b0*h1 + hp2.z1
							hp2.z1 = hp2.b1*h1 - hp2.a1*h2 + hp2.z2
							hp2.z2 = hp2.b2*h1 - hp2.a2*h2

							fl, fm, fh := float32(l2), float32(m4), float32(h2)
							al, am, ah := fl, fm, fh
							if al < 0 {
								al = -al
							}
							if am < 0 {
								am = -am
							}
							if ah < 0 {
								ah = -ah
							}
							if al > curPeak0 {
								curPeak0 = al
							}
							if am > curPeak1 {
								curPeak1 = am
							}
							if ah > curPeak2 {
								curPeak2 = ah
							}
							curSq0 += fl * fl
							curSq1 += fm * fm
							curSq2 += fh * fh
						}
					}
					hadInBin = true
					chunk = chunk[take:]
					totalSamples += take
					if float64(totalSamples) >= nextBoundary {
						flushBin()
						nextBoundary = float64(curEntry+1) * spe
					}
				}
			}
			chunk = buf[:n]
			ov.process(chunk)
			lm.Write(chunk)
			if opts.OnOverview != nil {
				if block, ok := ov.progress(meta.TotalFramesHint); ok {
					if err := opts.OnOverview(block); err != nil {
						return nil, meta, err
					}
				}
			}
			if keySt != nil {
				keySt.process(chunk)
			}
			if opts.OnChunk != nil {
				if err := opts.OnChunk(chunk); err != nil {
					return nil, meta, err
				}
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return nil, meta, rerr
		}
	}
	if opts.OnOverview != nil {
		if block, ok := ov.finishProgress(meta.TotalFramesHint); ok {
			if err := opts.OnOverview(block); err != nil {
				return nil, meta, err
			}
		}
	}
	if !opts.SkipWaveform {
		flushBin()
		if hadInBin {
			// The flush at EOF reached the entry cap: it coarsened the entries and kept the bin in progress as the
			// first part of the new, twice as wide entry. Nothing follows it, so store it now; without this the
			// track's tail (and a peak only there) was lost from the waveform and BandPeaks.
			flushBin()
		}
	}

	dur := float64(totalSamples) / sr
	if totalSamples == 0 || dur < 4 {
		return nil, meta, ErrTooShort
	}

	res := &Result{
		SampleRate:              meta.SampleRate,
		TotalSamples:            totalSamples,
		Duration:                dur,
		Loudness:                math.Min(1, math.Sqrt(totalSq/float64(totalSamples))*math.Sqrt2),
		WaveformSamplesPerEntry: spe,
		OverviewSamplesPerEntry: float64(totalSamples) / OverviewEntries,
	}

	if !opts.SkipWaveform {
		entries := len(raw)
		var maxPeak, maxRMS [3]float64
		invSpe := 1.0 / spe
		for i := range raw {
			for b := 0; b < 3; b++ {
				rv := math.Sqrt(float64(raw[i].sq[b]) * invSpe)
				raw[i].sq[b] = float32(rv)
				if pk := float64(raw[i].peak[b]); pk > maxPeak[b] {
					maxPeak[b] = pk
				}
				if rv > maxRMS[b] {
					maxRMS[b] = rv
				}
			}
		}
		for b := 0; b < 3; b++ {
			if math.IsNaN(maxPeak[b]) || math.IsInf(maxPeak[b], 0) || maxPeak[b] <= 0 {
				res.BandPeaks[b] = 0
			} else {
				res.BandPeaks[b] = math.Min(1, maxPeak[b])
			}
		}
		commonPeak := max(maxPeak[0], maxPeak[1], maxPeak[2])
		commonRMS := max(maxRMS[0], maxRMS[1], maxRMS[2])
		scale := func(v float32, m float64) uint8 {
			if m <= 0 {
				return 0
			}
			return uint8(math.Round(math.Min(1, float64(v)/m) * 255))
		}
		res.Waveform = make([]WavePoint, entries)
		for i := range raw {
			p := &res.Waveform[i]
			p.LowValue, p.LowOpacity = scale(raw[i].peak[0], commonPeak), scale(raw[i].sq[0], commonRMS)
			p.MidValue, p.MidOpacity = scale(raw[i].peak[1], commonPeak), scale(raw[i].sq[1], commonRMS)
			p.HighValue, p.HighOpacity = scale(raw[i].peak[2], commonPeak), scale(raw[i].sq[2], commonRMS)
		}
		raw = nil
		res.Overview = make([]WavePoint, OverviewEntries)
		for i := range res.Overview {
			o := &res.Overview[i]
			start := max(0, min(len(res.Waveform)-1, int(float64(i)*res.OverviewSamplesPerEntry/spe)))
			end := min(len(res.Waveform), max(start+1, int(math.Ceil(float64(i+1)*res.OverviewSamplesPerEntry/spe))))
			for _, p := range res.Waveform[start:end] {
				o.LowValue, o.LowOpacity = max(o.LowValue, p.LowValue), max(o.LowOpacity, p.LowOpacity)
				o.MidValue, o.MidOpacity = max(o.MidValue, p.MidValue), max(o.MidOpacity, p.MidOpacity)
				o.HighValue, o.HighOpacity = max(o.HighValue, p.HighValue), max(o.HighOpacity, p.HighOpacity)
			}
		}
	}

	// Engine's own overview model replaces the nearest-point overview above (see overview_model.go) when
	// the signal has at least one sample per bin.
	if !ov.apply(res) && len(res.Overview) != OverviewEntries {
		res.Overview = make([]WavePoint, OverviewEntries)
	}
	if keySt != nil {
		res.Key, res.KeyConfidence = keySt.finish()
	}
	res.setLoudness(lm.Result())
	return res, meta, nil
}
