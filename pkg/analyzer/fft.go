package analyzer

import (
	"math"
	"math/cmplx"
)

type fftStageTwiddle struct {
	half int
	re   []float64
	im   []float64
}

// fft 是一个原地、迭代的 radix-2 复数 FFT，len(x) 必须是 2 的幂。
type fft struct {
	n       int
	twiddle []complex128
	stages  []fftStageTwiddle
	rev     []int
	re      []float64
	im      []float64
}

func newFFT(n int) *fft {
	if n&(n-1) != 0 || n < 2 {
		panic("analyzer: fft size must be a power of two")
	}
	f := &fft{
		n:       n,
		twiddle: make([]complex128, n/2),
		rev:     make([]int, n),
		re:      make([]float64, n),
		im:      make([]float64, n),
	}
	for i := range f.twiddle {
		f.twiddle[i] = cmplx.Rect(1, -2*math.Pi*float64(i)/float64(n))
	}
	for size := 2; size <= n; size <<= 1 {
		half := size / 2
		step := n / size
		twRe := make([]float64, half)
		twIm := make([]float64, half)
		for k := 0; k < half; k++ {
			w := f.twiddle[k*step]
			twRe[k] = real(w)
			twIm[k] = imag(w)
		}
		f.stages = append(f.stages, fftStageTwiddle{half: half, re: twRe, im: twIm})
	}
	bits := 0
	for 1<<bits < n {
		bits++
	}
	for i := range f.rev {
		r := 0
		for b := 0; b < bits; b++ {
			if i&(1<<b) != 0 {
				r |= 1 << (bits - 1 - b)
			}
		}
		f.rev[i] = r
	}
	return f
}

func (f *fft) transform(x []complex128) {
	re := f.re
	im := f.im
	_ = x[f.n-1]
	_ = re[f.n-1]
	_ = im[f.n-1]
	for i, c := range x[:f.n] {
		r := f.rev[i]
		re[r] = real(c)
		im[r] = imag(c)
	}
	f.transformSplitNoBitRev()
	for i := 0; i < f.n; i++ {
		x[i] = complex(re[i], im[i])
	}
}

func (f *fft) transformSplitNoBitRev() {
	re := f.re
	im := f.im
	n := f.n
	_ = re[n-1]
	_ = im[n-1]
	startStage := 1
	if n >= 4 && len(f.stages) >= 2 {
		// Fuse size-2 and size-4 stages (twiddles = 1, -i) in registers.
		for s := 0; s < n; s += 4 {
			a0r, a0i := re[s], im[s]
			a1r, a1i := re[s+1], im[s+1]
			a2r, a2i := re[s+2], im[s+2]
			a3r, a3i := re[s+3], im[s+3]

			t0r, t0i := a0r+a1r, a0i+a1i
			t1r, t1i := a0r-a1r, a0i-a1i
			t2r, t2i := a2r+a3r, a2i+a3i
			t3r, t3i := a2r-a3r, a2i-a3i

			re[s] = t0r + t2r
			im[s] = t0i + t2i
			re[s+2] = t0r - t2r
			im[s+2] = t0i - t2i
			re[s+1] = t1r + t3i
			im[s+1] = t1i - t3r
			re[s+3] = t1r - t3i
			im[s+3] = t1i + t3r
		}
		startStage = 2
	} else {
		// Size-2 stage (twiddle = 1): purely additions and subtractions.
		for start := 0; start < n; start += 2 {
			ar, ai := re[start], im[start]
			br, bi := re[start+1], im[start+1]
			re[start] = ar + br
			im[start] = ai + bi
			re[start+1] = ar - br
			im[start+1] = ai - bi
		}
	}
	for _, st := range f.stages[startStage:] {
		half := st.half
		size := half << 1
		twRe := st.re
		twIm := st.im
		_ = twRe[half-1]
		_ = twIm[half-1]
		for start := 0; start < n; start += size {
			uRe := re[start : start+size]
			uIm := im[start : start+size]
			_ = uRe[size-1]
			_ = uIm[size-1]
			for k := 0; k < half; k++ {
				wr, wi := twRe[k], twIm[k]
				xr, xi := uRe[k+half], uIm[k+half]
				tr := wr*xr - wi*xi
				ti := wr*xi + wi*xr
				ar, ai := uRe[k], uIm[k]
				uRe[k+half] = ar - tr
				uIm[k+half] = ai - ti
				uRe[k] = ar + tr
				uIm[k] = ai + ti
			}
		}
	}
}

// stft 对实信号做短时傅里叶变换，每帧回调一次幅度谱（长度 n/2+1）。
// 帧 i 覆盖样本 [i*hop, i*hop+n)，越界部分补零。
// When n >= 4, uses a packed N/2-point complex FFT to halve transform work.
type stft struct {
	f      *fft
	half   int
	window []float64
	twRe   []float64
	twIm   []float64
	mag    []float64
	hop    int
}

func newSTFT(n, hop int) *stft {
	win := make([]float64, n)
	for i := range win {
		win[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	if n >= 4 {
		half := n / 2
		twRe := make([]float64, half)
		twIm := make([]float64, half)
		for k := 0; k < half; k++ {
			w := cmplx.Rect(1, -2*math.Pi*float64(k)/float64(n))
			twRe[k] = real(w)
			twIm[k] = imag(w)
		}
		return &stft{f: newFFT(half), half: half, window: win, twRe: twRe, twIm: twIm, mag: make([]float64, half+1), hop: hop}
	}
	return &stft{f: newFFT(n), window: win, mag: make([]float64, n/2+1), hop: hop}
}

func (s *stft) frames(nsamples int) int {
	if nsamples <= 0 {
		return 0
	}
	return (nsamples + s.hop - 1) / s.hop
}

// frame 计算第 i 帧并返回内部复用的幅度谱切片。
func (s *stft) frame(x []float32, i int) []float64 {
	return s.frameRange(x, i, 0, len(s.mag)-1)
}

// frameRange computes magnitudes for bins in [lo, hi] into s.mag and returns s.mag.
func (s *stft) frameRange(x []float32, i, lo, hi int) []float64 {
	if lo < 0 {
		lo = 0
	}
	if hi >= len(s.mag) {
		hi = len(s.mag) - 1
	}
	if hi < lo {
		return s.mag
	}
	n := len(s.window)
	off := i * s.hop
	rev := s.f.rev
	re := s.f.re
	im := s.f.im
	win := s.window
	if s.half == 0 {
		for j := 0; j < n; j++ {
			v := 0.0
			if k := off + j; k >= 0 && k < len(x) {
				v = float64(x[k])
			}
			r := rev[j]
			re[r] = v * win[j]
			im[r] = 0
		}
		s.f.transformSplitNoBitRev()
		for j := lo; j <= hi; j++ {
			rj, ij := re[j], im[j]
			s.mag[j] = math.Sqrt(rj*rj + ij*ij)
		}
		return s.mag
	}
	half := s.half
	avail := len(x) - off
	_ = re[half-1]
	_ = im[half-1]
	_ = rev[half-1]
	if avail >= n && off >= 0 {
		src := x[off : off+n]
		_ = src[n-1]
		for k := 0; k < half; k++ {
			j := 2 * k
			r := rev[k]
			re[r] = float64(src[j]) * win[j]
			im[r] = float64(src[j+1]) * win[j+1]
		}
	} else {
		for k := 0; k < half; k++ {
			j := 2 * k
			var rVal, iVal float64
			if k0 := off + j; k0 >= 0 && k0 < len(x) {
				rVal = float64(x[k0]) * win[j]
			}
			if k1 := off + j + 1; k1 >= 0 && k1 < len(x) {
				iVal = float64(x[k1]) * win[j+1]
			}
			r := rev[k]
			re[r] = rVal
			im[r] = iVal
		}
	}
	s.f.transformSplitNoBitRev()
	z0r, z0i := re[0], im[0]
	if lo == 0 {
		s.mag[0] = math.Abs(z0r + z0i)
	}
	if half >= lo && half <= hi {
		s.mag[half] = math.Abs(z0r - z0i)
	}
	twRe := s.twRe
	twIm := s.twIm
	mag := s.mag
	qMid := half >> 1
	for k := 1; k < qMid; k++ {
		mk := half - k
		needK := k >= lo && k <= hi
		needMK := mk >= lo && mk <= hi
		if !needK && !needMK {
			continue
		}
		ar, ai := re[k], im[k]
		br, bi := re[mk], -im[mk]
		xer, xei := 0.5*(ar+br), 0.5*(ai+bi)
		xor, xoi := 0.5*(ai-bi), -0.5*(ar-br)
		wr, wi := twRe[k], twIm[k]
		tr := wr*xor - wi*xoi
		ti := wr*xoi + wi*xor
		if needK {
			rx, ix := xer+tr, xei+ti
			mag[k] = math.Sqrt(rx*rx + ix*ix)
		}
		if needMK {
			rm, imM := xer-tr, ti-xei
			mag[mk] = math.Sqrt(rm*rm + imM*imM)
		}
	}
	if qMid >= 1 && qMid < half && qMid >= lo && qMid <= hi {
		k := qMid
		ar, ai := re[k], im[k]
		br, bi := re[k], -im[k]
		xer, xei := 0.5*(ar+br), 0.5*(ai+bi)
		xor, xoi := 0.5*(ai-bi), -0.5*(ar-br)
		wr, wi := twRe[k], twIm[k]
		tr := wr*xor - wi*xoi
		ti := wr*xoi + wi*xor
		rx, ix := xer+tr, xei+ti
		mag[k] = math.Sqrt(rx*rx + ix*ix)
	}
	return mag
}

// powerRange computes the power spectrum (re*re + im*im) of frame i for bins [minBin, maxBin],
// avoiding cmplx.Abs (math.Hypot) calls and unused frequency bins.
func (s *stft) powerRange(x []float32, i, minBin, maxBin int) []float64 {
	n := len(s.window)
	off := i * s.hop
	for j := 0; j < n; j++ {
		v := 0.0
		if k := off + j; k < len(x) {
			v = float64(x[k])
		}
		s.buf[j] = complex(v*s.window[j], 0)
	}
	s.f.transform(s.buf)
	if minBin < 0 {
		minBin = 0
	}
	if maxBin >= len(s.mag) {
		maxBin = len(s.mag) - 1
	}
	for j := minBin; j <= maxBin; j++ {
		c := s.buf[j]
		re, im := real(c), imag(c)
		s.mag[j] = re*re + im*im
	}
	return s.mag
}
