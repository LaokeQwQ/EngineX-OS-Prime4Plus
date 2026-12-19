package bgxfrontend

import (
	"math"
	"sync"
)

// ResampleMono resamples a mono float32 signal from srcRate to dstRate using
// an anti-aliased windowed-sinc filter (Kaiser-windowed sinc, beta=5.0, 16 zero-crossings per side).
// When srcRate == dstRate, it returns a direct copy (or exact pass-through).
func ResampleMono(x []float32, srcRate, dstRate int) []float32 {
	if srcRate <= 0 || dstRate <= 0 || len(x) == 0 {
		return nil
	}
	if srcRate == dstRate {
		out := make([]float32, len(x))
		copy(out, x)
		return out
	}
	r := NewStreamResampler(srcRate, dstRate)
	outLen := int(math.Ceil(float64(len(x)) * float64(dstRate) / float64(srcRate)))
	out := make([]float32, 0, outLen)
	out = r.Process(x, out)
	out = r.Flush(out)
	return out
}

type resamplePlan struct {
	srcRate   int
	dstRate   int
	ratio     float64
	up        int
	down      int
	rational  bool // true when up <= 512 (exact rational polyphase, no linear interpolation)
	halfWidth int
	taps      int
	nPhases   int
	filt      [][]float32 // [up][taps] when rational, else [nPhases+1][taps]
	filtFlat  []float32   // contiguous [up * taps] backing filt rows when rational
	fHalf     []float32   // symmetric first half of phase 0 (for up == 1 fast path)
	fHalfEven []float32   // even-indexed taps fHalf[0], fHalf[2], ...
	fHalfOdd  []float32   // odd-indexed taps fHalf[1], fHalf[3], ...
	fCenter   float32     // center tap of phase 0
}

var resamplePlanCache sync.Map // [2]int{srcRate, dstRate} -> *resamplePlan

func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func getResamplePlan(srcRate, dstRate int) *resamplePlan {
	key := [2]int{srcRate, dstRate}
	if v, ok := resamplePlanCache.Load(key); ok {
		return v.(*resamplePlan)
	}
	ratio := float64(srcRate) / float64(dstRate)
	cutoff := 1.0
	if dstRate < srcRate {
		// Slight 0.96 rolloff guard to suppress aliasing near Nyquist
		cutoff = 0.96 * float64(dstRate) / float64(srcRate)
	}
	const zeroCrossings = 16
	halfWidth := int(math.Ceil(float64(zeroCrossings) / cutoff))
	if halfWidth > 64 {
		halfWidth = 64
	}
	taps := 2*halfWidth + 1
	const kaiserBeta = 5.0
	i0Beta := besselI0(kaiserBeta)

	g := gcdInt(srcRate, dstRate)
	up := dstRate / g
	down := srcRate / g
	rational := up <= 512

	buildRow := func(frac float64) []float32 {
		row64 := make([]float64, taps)
		var sum float64
		for k := -halfWidth; k <= halfWidth; k++ {
			d := float64(k) - frac
			u := d / float64(halfWidth)
			var w float64
			if math.Abs(u) < 1.0 {
				w = besselI0(kaiserBeta*math.Sqrt(1.0-u*u)) / i0Beta
			}
			val := cutoff * sinc(cutoff*d) * w
			row64[k+halfWidth] = val
			sum += val
		}
		row32 := make([]float32, taps)
		if sum > 0 {
			inv := 1.0 / sum
			for j := range row64 {
				row32[j] = float32(row64[j] * inv)
			}
		}
		return row32
	}

	plan := &resamplePlan{
		srcRate:   srcRate,
		dstRate:   dstRate,
		ratio:     ratio,
		up:        up,
		down:      down,
		rational:  rational,
		halfWidth: halfWidth,
		taps:      taps,
	}
	if rational {
		plan.nPhases = up
		plan.filt = make([][]float32, up)
		plan.filtFlat = make([]float32, up*taps)
		for p := 0; p < up; p++ {
			row := buildRow(float64(p) / float64(up))
			dstRow := plan.filtFlat[p*taps : (p+1)*taps]
			copy(dstRow, row)
			plan.filt[p] = dstRow
		}
		if up == 1 {
			f0 := plan.filt[0]
			plan.fCenter = f0[halfWidth]
			plan.fHalf = make([]float32, halfWidth)
			copy(plan.fHalf, f0[:halfWidth])
			nEven := (halfWidth + 1) >> 1
			nOdd := halfWidth >> 1
			plan.fHalfEven = make([]float32, nEven)
			plan.fHalfOdd = make([]float32, nOdd)
			for m := 0; m < nEven; m++ {
				plan.fHalfEven[m] = plan.fHalf[2*m]
			}
			for m := 0; m < nOdd; m++ {
				plan.fHalfOdd[m] = plan.fHalf[2*m+1]
			}
		}
	} else {
		const nPhases = 256
		plan.nPhases = nPhases
		plan.filt = make([][]float32, nPhases+1)
		for p := 0; p <= nPhases; p++ {
			plan.filt[p] = buildRow(float64(p) / float64(nPhases))
		}
	}

	// Cache standard audio rates to bound map size
	if dstRate == DefaultSampleRate {
		switch srcRate {
		case 8000, 11025, 16000, 22050, 24000, 32000, 44100, 48000, 88200, 96000, 176400, 192000:
			resamplePlanCache.Store(key, plan)
		}
	}
	return plan
}

// StreamResampler performs streaming anti-aliased windowed-sinc resampling from srcRate to dstRate.
// Uses a Kaiser-windowed sinc filter (beta=5.0, half-width 16 zero-crossings) with cached float32
// polyphase filter tables and NEON-accelerated symmetric 2:1 decimation & dot products.
type StreamResampler struct {
	srcRate    int
	dstRate    int
	plan       *resamplePlan
	buf        []float32 // history + current samples
	evenBuf    []float32 // scratch for split 2:1 decimation
	oddBuf     []float32 // scratch for split 2:1 decimation
	bufStart   int64     // global source sample index of buf[0]
	nextOutIdx int64     // next output sample index to produce
	totalSrc   int64     // total source samples received so far
}

// NewStreamResampler constructs a streaming windowed-sinc resampler.
func NewStreamResampler(srcRate, dstRate int) *StreamResampler {
	if srcRate == dstRate {
		return &StreamResampler{srcRate: srcRate, dstRate: dstRate}
	}
	return &StreamResampler{
		srcRate: srcRate,
		dstRate: dstRate,
		plan:    getResamplePlan(srcRate, dstRate),
	}
}

// Process feeds a chunk of source samples and appends resampled output to dst.
func (r *StreamResampler) Process(in []float32, dst []float32) []float32 {
	if len(in) == 0 {
		return dst
	}
	if r.srcRate == r.dstRate {
		return append(dst, in...)
	}
	r.buf = append(r.buf, in...)
	r.totalSrc += int64(len(in))

	hw := r.plan.halfWidth
	maxSafeSrc := r.totalSrc - int64(hw) - 2
	dst = r.emitUpTo(maxSafeSrc, false, dst)

	// Discard history samples no longer needed for future outputs
	minNeeded := int64(math.Floor(float64(r.nextOutIdx)*r.plan.ratio)) - int64(hw) - 1
	if minNeeded > r.bufStart {
		drop := int(minNeeded - r.bufStart)
		if drop > len(r.buf) {
			drop = len(r.buf)
		}
		copy(r.buf, r.buf[drop:])
		r.buf = r.buf[:len(r.buf)-drop]
		r.bufStart += int64(drop)
	}
	return dst
}

// Flush emits remaining output samples at end-of-stream (zero-padded beyond totalSrc).
func (r *StreamResampler) Flush(dst []float32) []float32 {
	if r.srcRate == r.dstRate || r.totalSrc == 0 {
		return dst
	}
	expectedOut := int64(math.Ceil(float64(r.totalSrc) * float64(r.dstRate) / float64(r.srcRate)))
	dst = r.emitUpTo(expectedOut, true, dst)
	r.buf = r.buf[:0]
	return dst
}

func (r *StreamResampler) emitUpTo(limit int64, byOutIdx bool, dst []float32) []float32 {
	plan := r.plan
	hw := plan.halfWidth
	taps := plan.taps
	buf := r.buf
	bufLen := len(buf)
	bufStart := r.bufStart

	// Fast path 1: exact 2:1 integer decimation (44.1 kHz -> 22.05 kHz, 48 -> 24 kHz, etc.)
	if plan.rational && plan.up == 1 && plan.down == 2 {
		f0 := plan.filt[0]
		// Determine target end output index (exclusive)
		var outEnd int64
		if byOutIdx {
			outEnd = limit
		} else {
			if limit < 0 {
				return dst
			}
			outEnd = limit/2 + 1
		}
		if outEnd <= r.nextOutIdx {
			return dst
		}
		// Left boundary samples where base = (2*j - bufStart) - hw < 0
		for r.nextOutIdx < outEnd {
			base := int(r.nextOutIdx*2-bufStart) - hw
			if base >= 0 {
				break
			}
			var acc float32
			for k := 0; k < taps; k++ {
				if idx := base + k; idx >= 0 && idx < bufLen {
					acc += buf[idx] * f0[k]
				}
			}
			dst = append(dst, acc)
			r.nextOutIdx++
		}
		// Bulk interior samples where base >= 0 and base + taps <= bufLen
		if r.nextOutIdx < outEnd {
			// Max j with (2*j - bufStart) - hw + taps <= bufLen => 2*j <= bufStart + bufLen + hw - taps
			maxCenter := bufStart + int64(bufLen+hw-taps)
			if maxCenter >= 0 {
				intEnd := maxCenter/2 + 1
				if intEnd > outEnd {
					intEnd = outEnd
				}
				if intEnd > r.nextOutIdx {
					count := int(intEnd - r.nextOutIdx)
					base0 := int(r.nextOutIdx*2-bufStart) - hw
					oldLen := len(dst)
					if cap(dst) < oldLen+count {
						nb := make([]float32, oldLen+count, maxInt(oldLen+count, cap(dst)*2))
						copy(nb, dst)
						dst = nb
					} else {
						dst = dst[:oldLen+count]
					}
					if hw > 0 {
						nPairs := count + hw - 1
						if cap(r.evenBuf) < nPairs+1 {
							r.evenBuf = make([]float32, nPairs+1)
						} else {
							r.evenBuf = r.evenBuf[:nPairs+1]
						}
						if cap(r.oddBuf) < nPairs {
							r.oddBuf = make([]float32, nPairs)
						} else {
							r.oddBuf = r.oddBuf[:nPairs]
						}
						deinterleaveF32Fast(buf[base0:], r.evenBuf, r.oddBuf, nPairs)
						r.evenBuf[nPairs] = buf[base0+2*nPairs]
						resampleDecim2SymSplitFast(r.evenBuf, r.oddBuf, plan.fHalfEven, plan.fHalfOdd, plan.fCenter, dst[oldLen:oldLen+count], count, hw)
					} else {
						resampleDecim2SymFast(buf[base0:], plan.fHalf, plan.fCenter, dst[oldLen:oldLen+count], count, hw)
					}
					r.nextOutIdx = intEnd
				}
			}
		}
		// Right boundary samples (only during Flush)
		for r.nextOutIdx < outEnd {
			base := int(r.nextOutIdx*2-bufStart) - hw
			var acc float32
			for k := 0; k < taps; k++ {
				if idx := base + k; idx >= 0 && idx < bufLen {
					acc += buf[idx] * f0[k]
				}
			}
			dst = append(dst, acc)
			r.nextOutIdx++
		}
		return dst
	}

	// Fast path 2: exact rational polyphase (e.g. 48 kHz -> 22.05 kHz, 88.2 -> 22.05, 96 -> 22.05)
	if plan.rational {
		up := int64(plan.up)
		down := int64(plan.down)
		qStep := down / up
		rStep := down % up
		prod := r.nextOutIdx * down
		center := prod / up
		p := int(prod % up)
		// Left boundary samples where base = (center - bufStart) - hw < 0
		for {
			if byOutIdx && r.nextOutIdx >= limit {
				return dst
			}
			if !byOutIdx && center > limit {
				return dst
			}
			base := int(center-bufStart) - hw
			if base >= 0 {
				break
			}
			row := plan.filt[p]
			var acc float32
			for k := 0; k < taps; k++ {
				if idx := base + k; idx >= 0 && idx < bufLen {
					acc += buf[idx] * row[k]
				}
			}
			dst = append(dst, acc)
			r.nextOutIdx++
			center += qStep
			p += int(rStep)
			if p >= int(up) {
				p -= int(up)
				center++
			}
		}
		// Bulk interior samples where base >= 0 and base + taps <= bufLen
		maxCenter := bufStart + int64(bufLen+hw-taps)
		if !byOutIdx && limit < maxCenter {
			maxCenter = limit
		}
		if maxCenter >= 0 {
			intEnd := (maxCenter*up+up-1)/down + 1
			if byOutIdx && limit < intEnd {
				intEnd = limit
			}
			if intEnd > r.nextOutIdx {
				count := int(intEnd - r.nextOutIdx)
				oldLen := len(dst)
				if cap(dst) < oldLen+count {
					nb := make([]float32, oldLen+count, maxInt(oldLen+count, cap(dst)*2))
					copy(nb, dst)
					dst = nb
				} else {
					dst = dst[:oldLen+count]
				}
				base0 := int(center-bufStart) - hw
				resamplePolyBatchFast(buf[base0:], plan.filtFlat, dst[oldLen:oldLen+count], count, taps, int(up), int(qStep), int(rStep), p)
				r.nextOutIdx = intEnd
				prod = r.nextOutIdx * down
				center = prod / up
				p = int(prod % up)
			}
		}
		// Right boundary samples (only during Flush)
		for {
			if byOutIdx && r.nextOutIdx >= limit {
				break
			}
			if !byOutIdx && center > limit {
				break
			}
			row := plan.filt[p]
			base := int(center-bufStart) - hw
			var acc float32
			if base >= 0 && base+taps <= bufLen {
				acc = dotF32Fast(row, buf[base:base+taps])
			} else {
				for k := 0; k < taps; k++ {
					if idx := base + k; idx >= 0 && idx < bufLen {
						acc += buf[idx] * row[k]
					}
				}
			}
			dst = append(dst, acc)
			r.nextOutIdx++
			center += qStep
			p += int(rStep)
			if p >= int(up) {
				p -= int(up)
				center++
			}
		}
		return dst
	}

	// General fallback for non-rational / high-up ratios
	nPhases := float64(plan.nPhases)
	for {
		if byOutIdx && r.nextOutIdx >= limit {
			break
		}
		srcPos := float64(r.nextOutIdx) * plan.ratio
		center := int64(math.Floor(srcPos))
		if !byOutIdx && center > limit {
			break
		}
		frac := srcPos - float64(center)
		pf := frac * nPhases
		p0 := int(pf)
		alpha := float32(pf - float64(p0))
		if p0 >= plan.nPhases {
			p0 = plan.nPhases - 1
			alpha = 1.0
		}
		row0 := plan.filt[p0]
		row1 := plan.filt[p0+1]
		w0 := float32(1.0) - alpha
		w1 := alpha
		base := int(center-bufStart) - hw
		var acc float32
		if base >= 0 && base+taps <= bufLen {
			s := buf[base : base+taps]
			for j := 0; j < taps; j++ {
				acc += s[j] * (w0*row0[j] + w1*row1[j])
			}
		} else {
			for j := 0; j < taps; j++ {
				if idx := base + j; idx >= 0 && idx < bufLen {
					acc += buf[idx] * (w0*row0[j] + w1*row1[j])
				}
			}
		}
		dst = append(dst, acc)
		r.nextOutIdx++
	}
	return dst
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func sinc(x float64) float64 {
	if math.Abs(x) < 1e-12 {
		return 1.0
	}
	px := math.Pi * x
	return math.Sin(px) / px
}

// besselI0 computes the modified Bessel function of the first kind, order 0.
func besselI0(x float64) float64 {
	sum := 1.0
	term := 1.0
	halfX := 0.5 * x
	for k := 1; k <= 25; k++ {
		term *= (halfX / float64(k))
		t2 := term * term
		sum += t2
		if t2 < 1e-16*sum {
			break
		}
	}
	return sum
}
