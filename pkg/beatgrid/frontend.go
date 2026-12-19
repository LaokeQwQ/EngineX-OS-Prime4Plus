package beatgrid

import (
	"errors"
	"math"
	"math/cmplx"
	"sync"
)

// Frontend constants: identical to Beat This! LogMelSpect (22.05 kHz, n_fft 1024, hop 441 = 50 fps,
// periodic Hann, centred reflect padding, magnitude / sqrt(n_fft), 128 Slaney mel bands 30–11000 Hz
// without filter normalisation, log1p(1000·x)).
const (
	FrontendRate = 22050
	FPS          = 50.0
	nFFT         = 1024
	hop          = 441
	fMin         = 30.0
	fMax         = 11000.0
)

type resamplePlan struct {
	up, down int
	half     int
	taps     int
	filt     [][]float32
}

var (
	resampleCache sync.Map // sr (int) -> *resamplePlan

	frontendOnce sync.Once
	cachedWin    []float64
	cachedBank   []melFilterScaled
	cachedTw     *twiddles
)

type melFilterScaled struct {
	start int
	w     []float64 // mel weight pre-multiplied by 1000 / sqrt(nFFT)
}

func getFrontendTables() ([]float64, []melFilterScaled, *twiddles) {
	frontendOnce.Do(func() {
		win := make([]float64, nFFT)
		for i := range win {
			win[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/nFFT) // periodic Hann
		}
		cachedWin = win
		normScale := 1000.0 / math.Sqrt(nFFT)
		rawBank := melBank()
		scaled := make([]melFilterScaled, len(rawBank))
		for m, f := range rawBank {
			ws := make([]float64, len(f.w))
			for i, v := range f.w {
				ws[i] = float64(v) * normScale
			}
			scaled[m] = melFilterScaled{start: f.start, w: ws}
		}
		cachedBank = scaled
		cachedTw = newTwiddles(nFFT / 2)
	})
	return cachedWin, cachedBank, cachedTw
}

func getResamplePlan(sr int) *resamplePlan {
	if v, ok := resampleCache.Load(sr); ok {
		return v.(*resamplePlan)
	}
	g := gcd(sr, FrontendRate)
	up, down := FrontendRate/g, sr/g // out = in * up / down
	ratio := float64(FrontendRate) / float64(sr)
	cutoff := 0.945 * math.Min(1, ratio) // closest Kaiser match to soxr HQ top band (TestLogMelParity)
	const zc = 24
	half := int(math.Ceil(zc / cutoff))
	taps := 2*half + 1
	beta := 8.0
	i0b := besselI0(beta)
	filt := make([][]float32, up)
	for p := 0; p < up; p++ {
		frac := float64(p) / float64(up) // output time = input index n0 + frac
		f := make([]float32, taps)
		var sum float64
		for k := 0; k < taps; k++ {
			tt := float64(k-half) - frac
			arg := tt * cutoff
			var s float64
			if math.Abs(arg) < 1e-12 {
				s = 1
			} else {
				s = math.Sin(math.Pi*arg) / (math.Pi * arg)
			}
			r := tt / float64(half+1)
			w := 0.0
			if r*r < 1 {
				w = besselI0(beta*math.Sqrt(1-r*r)) / i0b
			}
			v := s * w * cutoff
			f[k] = float32(v)
			sum += v
		}
		for k := range f {
			f[k] = float32(float64(f[k]) / sum)
		}
		filt[p] = f
	}
	plan := &resamplePlan{up: up, down: down, half: half, taps: taps, filt: filt}
	// Cache common standard audio rates to keep memory bounded.
	switch sr {
	case 44100, 48000, 88200, 96000, 32000, 16000, 11025:
		resampleCache.Store(sr, plan)
	}
	return plan
}

// resample converts mono audio to FrontendRate with a windowed-sinc polyphase filter
// (Kaiser, beta 8, 24 zero crossings at the lower Nyquist). Exact integer decimation (e.g. 2:1)
// uses a symmetric half-tap fast path.
func resample(x []float32, sr int, tick func() error) ([]float32, error) {
	if sr == FrontendRate {
		out := make([]float32, len(x))
		copy(out, x)
		return out, nil
	}
	if sr < 8000 || sr > 384000 {
		return nil, errors.New("beatgrid: unsupported sample rate")
	}
	plan := getResamplePlan(sr)
	up, down := plan.up, plan.down
	half, taps := plan.half, plan.taps
	nIn := len(x)
	nOut := int(int64(nIn) * int64(up) / int64(down))
	out := make([]float32, nOut)

	// Fast path for exact integer decimation (e.g. 44.1 kHz -> 22.05 kHz, up=1, down=2):
	// filter phase 0 is strictly symmetric (f[k] == f[taps-1-k]), halving multiplies,
	// and 2-output-sample sharing with 4 accumulators saturates ARM FMA pipes with BCE.
	if up == 1 {
		f := plan.filt[0]
		fCenter := f[half]
		lastTap := taps - 1
		fHalf := f[:half:half]
		if half > 0 {
			_ = fHalf[half-1]
		}
		j := 0
		// Compute interior range [jStart, jEnd) where lo >= 0 and lo+taps <= nIn.
		jStart := (half + down - 1) / down
		jEnd := (nIn - taps + half) / down
		if jStart > nOut {
			jStart = nOut
		}
		if jEnd < jStart {
			jEnd = jStart
		}
		if jEnd > nOut {
			jEnd = nOut
		}
		// Left edge
		for ; j < jStart; j++ {
			lo := j*down - half
			var s float32
			for k := 0; k < taps; k++ {
				if i := lo + k; i >= 0 && i < nIn {
					s += f[k] * x[i]
				}
			}
			out[j] = s
		}
		// Interior: 2 output samples per iteration sharing fHalf[k] loads and 4 accumulators each
		for ; j+1 < jEnd; j += 2 {
			if j&0xfffe == 0 {
				if err := tick(); err != nil {
					return nil, err
				}
			}
			lo0 := j*down - half
			lo1 := lo0 + down
			s0 := x[lo0 : lo0+taps]
			s1 := x[lo1 : lo1+taps]
			_ = s0[lastTap]
			_ = s1[lastTap]
			a0, a1, a2, a3 := fCenter*s0[half], float32(0), float32(0), float32(0)
			b0, b1, b2, b3 := fCenter*s1[half], float32(0), float32(0), float32(0)
			k := 0
			r := lastTap
			for ; k+3 < half; k, r = k+4, r-4 {
				f0, f1, f2, f3 := fHalf[k], fHalf[k+1], fHalf[k+2], fHalf[k+3]
				a0 += f0 * (s0[k] + s0[r])
				a1 += f1 * (s0[k+1] + s0[r-1])
				a2 += f2 * (s0[k+2] + s0[r-2])
				a3 += f3 * (s0[k+3] + s0[r-3])
				b0 += f0 * (s1[k] + s1[r])
				b1 += f1 * (s1[k+1] + s1[r-1])
				b2 += f2 * (s1[k+2] + s1[r-2])
				b3 += f3 * (s1[k+3] + s1[r-3])
			}
			for ; k < half; k, r = k+1, r-1 {
				fk := fHalf[k]
				a0 += fk * (s0[k] + s0[r])
				b0 += fk * (s1[k] + s1[r])
			}
			out[j] = (a0 + a1) + (a2 + a3)
			out[j+1] = (b0 + b1) + (b2 + b3)
		}
		// Remaining interior + right edge
		for ; j < nOut; j++ {
			lo := j*down - half
			var s float32
			if lo >= 0 && lo+taps <= nIn {
				seg := x[lo : lo+taps]
				s = fCenter * seg[half]
				for k := 0; k < half; k++ {
					s += fHalf[k] * (seg[k] + seg[lastTap-k])
				}
			} else {
				for k := 0; k < taps; k++ {
					if i := lo + k; i >= 0 && i < nIn {
						s += f[k] * x[i]
					}
				}
			}
			out[j] = s
		}
		return out, nil
	}

	// General rational polyphase path with additive phase accumulator and 4-way FMA unroll.
	qStep := down / up
	rStep := down % up
	n0, p := 0, 0
	for j := 0; j < nOut; j++ {
		f := plan.filt[p]
		var s float32
		lo := n0 - half
		if lo >= 0 && lo+taps <= nIn {
			seg := x[lo : lo+taps]
			_ = f[taps-1]
			_ = seg[taps-1]
			var s0, s1, s2, s3 float32
			k := 0
			for ; k+3 < taps; k += 4 {
				s0 += f[k] * seg[k]
				s1 += f[k+1] * seg[k+1]
				s2 += f[k+2] * seg[k+2]
				s3 += f[k+3] * seg[k+3]
			}
			s = (s0 + s1) + (s2 + s3)
			for ; k < taps; k++ {
				s += f[k] * seg[k]
			}
		} else {
			for k := 0; k < taps; k++ {
				if i := lo + k; i >= 0 && i < nIn {
					s += f[k] * x[i]
				}
			}
		}
		out[j] = s
		n0 += qStep
		p += rStep
		if p >= up {
			p -= up
			n0++
		}
		if j&0xffff == 0 {
			if err := tick(); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func besselI0(x float64) float64 {
	s, t := 1.0, 1.0
	for k := 1; k < 50; k++ {
		t *= (x / (2 * float64(k))) * (x / (2 * float64(k)))
		s += t
		if t < 1e-12*s {
			break
		}
	}
	return s
}

func hzToMelSlaney(f float64) float64 {
	const fsp = 200.0 / 3
	const minLogHz = 1000.0
	minLogMel := minLogHz / fsp
	logstep := math.Log(6.4) / 27
	if f >= minLogHz {
		return minLogMel + math.Log(f/minLogHz)/logstep
	}
	return f / fsp
}

func melToHzSlaney(m float64) float64 {
	const fsp = 200.0 / 3
	const minLogHz = 1000.0
	minLogMel := minLogHz / fsp
	logstep := math.Log(6.4) / 27
	if m >= minLogMel {
		return minLogHz * math.Exp(logstep*(m-minLogMel))
	}
	return fsp * m
}

// melBank returns sparse triangular filters (start bin + weights) over nFFT/2+1 bins.
type melFilter struct {
	start int
	w     []float32
}

func melBank() []melFilter {
	nf := nFFT/2 + 1
	mlo, mhi := hzToMelSlaney(fMin), hzToMelSlaney(fMax)
	fpts := make([]float64, melBins+2)
	for i := range fpts {
		fpts[i] = melToHzSlaney(mlo + (mhi-mlo)*float64(i)/float64(melBins+1))
	}
	bank := make([]melFilter, melBins)
	for m := 0; m < melBins; m++ {
		var ws []float32
		start := -1
		for b := 0; b < nf; b++ {
			f := float64(b) * (FrontendRate / 2) / float64(nf-1)
			down := (f - fpts[m]) / (fpts[m+1] - fpts[m])
			up := (fpts[m+2] - f) / (fpts[m+2] - fpts[m+1])
			v := math.Max(0, math.Min(down, up))
			if v > 0 {
				if start < 0 {
					start = b
				}
				for len(ws) < b-start {
					ws = append(ws, 0)
				}
				ws = append(ws, float32(v))
			}
		}
		if start < 0 {
			start = 0
		}
		bank[m] = melFilter{start: start, w: ws}
	}
	return bank
}

// LogMel computes the T x 128 log-mel spectrogram of mono audio at sample rate sr.
func LogMel(x []float32, sr int, tick func() error) ([]float32, int, error) {
	if tick == nil {
		tick = func() error { return nil }
	}
	y, err := resample(x, sr, tick)
	if err != nil {
		return nil, 0, err
	}
	n := len(y)
	if n < nFFT {
		return nil, 0, errors.New("beatgrid: audio too short")
	}
	T := 1 + n/hop // torch.stft with center=True
	win, bank, tw := getFrontendTables()
	buf := make([]complex128, nFFT/2)
	mag := make([]float64, nFFT/2+1)
	out := make([]float32, T*melBins)
	pad := nFFT / 2
	at := func(i int) float64 { // reflect padding
		j := i - pad
		if j < 0 {
			j = -j
		}
		if j >= n {
			j = 2*(n-1) - j
		}
		if j < 0 || j >= n {
			return 0
		}
		return float64(y[j])
	}
	for t := 0; t < T; t++ {
		base := t * hop
		if base >= pad && base+nFFT <= n+pad {
			seg := y[base-pad : base-pad+nFFT]
			for k := 0; k < nFFT/2; k++ {
				k2 := 2 * k
				buf[k] = complex(float64(seg[k2])*win[k2], float64(seg[k2+1])*win[k2+1])
			}
		} else {
			for k := 0; k < nFFT/2; k++ {
				i0, i1 := base+2*k, base+2*k+1
				var a, b float64
				if i0 >= pad && i1 < n+pad && i0-pad < n {
					a, b = float64(y[i0-pad]), float64(y[i1-pad])
				} else {
					a, b = at(i0), at(i1)
				}
				buf[k] = complex(a*win[2*k], b*win[2*k+1])
			}
		}
		tw.fft(buf)
		realSpectrum(buf, mag, tw)
		row := out[t*melBins : (t+1)*melBins]
		for m, f := range bank {
			var s float64
			mSlice := mag[f.start : f.start+len(f.w)]
			for i, w := range f.w {
				s += w * mSlice[i]
			}
			row[m] = float32(math.Log1p(s))
		}
		if t&255 == 0 {
			if err := tick(); err != nil {
				return nil, 0, err
			}
		}
	}
	return out, T, nil
}

// twiddles is an iterative radix-2 complex FFT of size n.
type twiddles struct {
	n   int
	w   []complex128
	rev []int
	big []complex128 // e^{-2πik/(2n)} for the real-FFT split
}

func newTwiddles(n int) *twiddles {
	t := &twiddles{n: n, w: make([]complex128, n/2), rev: make([]int, n), big: make([]complex128, n)}
	for i := range t.w {
		t.w[i] = cmplx.Exp(complex(0, -2*math.Pi*float64(i)/float64(n)))
	}
	bits := 0
	for 1<<bits < n {
		bits++
	}
	for i := range t.rev {
		r := 0
		for b := 0; b < bits; b++ {
			if i&(1<<b) != 0 {
				r |= 1 << (bits - 1 - b)
			}
		}
		t.rev[i] = r
	}
	for k := range t.big {
		t.big[k] = cmplx.Exp(complex(0, -math.Pi*float64(k)/float64(n)))
	}
	return t
}

func (t *twiddles) fft(x []complex128) {
	n := t.n
	rev := t.rev
	for i, r := range rev {
		if i < r {
			x[i], x[r] = x[r], x[i]
		}
	}
	tw := t.w
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		step := n / size
		for s := 0; s < n; s += size {
			idx := 0
			for k := 0; k < half; k++ {
				w := tw[idx]
				idx += step
				a, b := x[s+k], w*x[s+k+half]
				x[s+k], x[s+k+half] = a+b, a-b
			}
		}
	}
}

// realSpectrum turns the packed half-size FFT Z of a real signal into |X[k]|, k = 0..n.
func realSpectrum(z []complex128, mag []float64, t *twiddles) {
	n := t.n
	big := t.big
	// k = 0 and k = n (pure real DC and Nyquist)
	z0r, z0i := real(z[0]), imag(z[0])
	mag[0] = math.Abs(z0r + z0i)
	mag[n] = math.Abs(z0r - z0i)
	for k := 1; k < n; k++ {
		zk := z[k]
		znk := z[n-k]
		// e = (zk + conj(znk))/2, o = (zk - conj(znk))/(2i)
		er := 0.5 * (real(zk) + real(znk))
		ei := 0.5 * (imag(zk) - imag(znk))
		or := 0.5 * (imag(zk) + imag(znk))
		oi := 0.5 * (real(znk) - real(zk))
		bk := big[k]
		br, bi := real(bk), imag(bk)
		xr := er + br*or - bi*oi
		xi := ei + br*oi + bi*or
		mag[k] = math.Sqrt(xr*xr + xi*xi)
	}
}
