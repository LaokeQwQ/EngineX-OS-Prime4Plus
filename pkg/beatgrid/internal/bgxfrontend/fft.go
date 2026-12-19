package bgxfrontend

import "math"

// FFTPlan holds precomputed bit-reversal indices and twiddle factors for a power-of-2 FFT.
type FFTPlan struct {
	N      int
	bitRev []int
	cosTab []float64
	sinTab []float64
}

// NewFFTPlan creates a reusable radix-2 Cooley-Tukey FFT plan for power-of-2 length n.
func NewFFTPlan(n int) *FFTPlan {
	if n <= 0 || (n&(n-1)) != 0 {
		panic("frontend: FFT length must be a positive power of 2")
	}
	bits := 0
	for (1 << bits) < n {
		bits++
	}
	bitRev := make([]int, n)
	for i := 0; i < n; i++ {
		rev := 0
		x := i
		for b := 0; b < bits; b++ {
			rev = (rev << 1) | (x & 1)
			x >>= 1
		}
		bitRev[i] = rev
	}
	// Half-size twiddle table: W_N^k = cos(2*pi*k/N) - i*sin(2*pi*k/N) for k = 0..N/2-1
	half := n / 2
	cosTab := make([]float64, half)
	sinTab := make([]float64, half)
	angStep := 2.0 * math.Pi / float64(n)
	for k := 0; k < half; k++ {
		ang := angStep * float64(k)
		cosTab[k] = math.Cos(ang)
		sinTab[k] = math.Sin(ang)
	}
	return &FFTPlan{
		N:      n,
		bitRev: bitRev,
		cosTab: cosTab,
		sinTab: sinTab,
	}
}

// NextPow2 returns the smallest power of 2 >= n.
func NextPow2(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

// RealFFTPlan computes the real-to-complex forward DFT of length N (even power of 2)
// using a half-length N/2 complex FFT, yielding X[0..N/2] at 2x speed with exact precision.
type RealFFTPlan struct {
	N      int
	half   int
	cfft   *FFTPlan
	cosTab []float64 // cos(2*pi*k/N) for k = 0..N/2-1
	sinTab []float64 // sin(2*pi*k/N) for k = 0..N/2-1
	zRe    []float64
	zIm    []float64
}

// NewRealFFTPlan creates a reusable real-input FFT plan for even power-of-2 length n >= 2.
func NewRealFFTPlan(n int) *RealFFTPlan {
	if n < 2 || (n&(n-1)) != 0 {
		panic("frontend: RealFFT length must be a power of 2 >= 2")
	}
	half := n / 2
	cosTab := make([]float64, half)
	sinTab := make([]float64, half)
	step := 2.0 * math.Pi / float64(n)
	for k := 0; k < half; k++ {
		ang := step * float64(k)
		cosTab[k] = math.Cos(ang)
		sinTab[k] = math.Sin(ang)
	}
	return &RealFFTPlan{
		N:      n,
		half:   half,
		cfft:   NewFFTPlan(half),
		cosTab: cosTab,
		sinTab: sinTab,
		zRe:    make([]float64, half),
		zIm:    make([]float64, half),
	}
}

// Forward computes X[0..N/2] from real input x[0..N-1] into outRe[0..N/2] and outIm[0..N/2].
func (p *RealFFTPlan) Forward(x, outRe, outIm []float64) {
	half := p.half
	zRe := p.zRe
	zIm := p.zIm
	for i := 0; i < half; i++ {
		zRe[i] = x[2*i]
		zIm[i] = x[2*i+1]
	}
	p.cfft.Forward(zRe, zIm)

	outRe[0] = zRe[0] + zIm[0]
	outIm[0] = 0.0
	outRe[half] = zRe[0] - zIm[0]
	outIm[half] = 0.0

	cosTab := p.cosTab
	sinTab := p.sinTab
	quarter := half / 2
	for k := 1; k <= quarter; k++ {
		mk := half - k
		er := 0.5 * (zRe[k] + zRe[mk])
		ei := 0.5 * (zIm[k] - zIm[mk])
		or := 0.5 * (zIm[k] + zIm[mk])
		oi := -0.5 * (zRe[k] - zRe[mk])

		wr := cosTab[k]
		wi := -sinTab[k]
		tr := wr*or - wi*oi
		ti := wr*oi + wi*or

		outRe[k] = er + tr
		outIm[k] = ei + ti
		outRe[mk] = er - tr
		outIm[mk] = -ei + ti
	}
}

// Forward computes the in-place forward DFT:
// X[k] = sum_{j=0}^{N-1} x[j] * exp(-i * 2*pi*j*k / N).
func (p *FFTPlan) Forward(re, im []float64) {
	p.transform(re, im, false)
}

// Inverse computes the in-place inverse DFT (scaled by 1/N):
// x[j] = (1/N) * sum_{k=0}^{N-1} X[k] * exp(+i * 2*pi*j*k / N).
func (p *FFTPlan) Inverse(re, im []float64) {
	p.transform(re, im, true)
	invN := 1.0 / float64(p.N)
	for i := 0; i < p.N; i++ {
		re[i] *= invN
		im[i] *= invN
	}
}

func (p *FFTPlan) transform(re, im []float64, inverse bool) {
	n := p.N
	bitRev := p.bitRev
	for i := 0; i < n; i++ {
		j := bitRev[i]
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}

	cosTab := p.cosTab
	sinTab := p.sinTab
	sign := -1.0
	if inverse {
		sign = 1.0
	}

	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		step := n / size
		for start := 0; start < n; start += size {
			idx := 0
			for j := 0; j < half; j++ {
				wr := cosTab[idx]
				wi := sign * sinTab[idx]
				idx += step

				u := start + j
				v := u + half
				tr := wr*re[v] - wi*im[v]
				ti := wr*im[v] + wi*re[v]

				re[v] = re[u] - tr
				im[v] = im[u] - ti
				re[u] += tr
				im[u] += ti
			}
		}
	}
}
