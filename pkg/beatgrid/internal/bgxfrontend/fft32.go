package bgxfrontend

import "math"

type fft32StageTwiddle struct {
	q      int
	packed []float32 // [q/4][6][4]: w1r(4), w1i(4), w2r(4), w2i(4), w3r(4), w3i(4)
}

// RealFFT32Plan computes the real-to-complex forward DFT of length N (power of 2 >= 4)
// in float32 using a half-length N/2 complex mixed radix-2/radix-4 Cooley-Tukey FFT.
// For N = 1024 (M = 512), the 512-point complex transform executes 1 radix-2 stage followed
// by 4 radix-4 stages (with 4-wide NEON SIMD butterflies on stages q = 8, 32, 128).
type RealFFT32Plan struct {
	N         int
	half      int
	oddBits   bool
	bitRev    []int
	invBitRev []int
	cTwCos    []float32
	cTwSin    []float32
	stages    []fft32StageTwiddle
	rCos      []float32
	rSin      []float32
	zRe       []float32
	zIm       []float32
}

// NewRealFFT32Plan constructs a reusable float32 real-input FFT plan for power-of-2 length n >= 4.
func NewRealFFT32Plan(n int) *RealFFT32Plan {
	if n < 4 || (n&(n-1)) != 0 {
		panic("frontend: RealFFT32 length must be a power of 2 >= 4")
	}
	half := n / 2
	bits := 0
	for (1 << bits) < half {
		bits++
	}
	bitRev := make([]int, half)
	for i := 0; i < half; i++ {
		rev := 0
		x := i
		rem := bits
		// Mixed radix-4 (2-bit digits) + optional leading radix-2 (1-bit digit) reversal
		for rem >= 2 {
			rev = (rev << 2) | (x & 3)
			x >>= 2
			rem -= 2
		}
		if rem == 1 {
			rev = (rev << 1) | (x & 1)
		}
		bitRev[i] = rev
	}
	invBitRev := make([]int, half)
	for i, j := range bitRev {
		invBitRev[j] = i << 1
	}
	cTwCos := make([]float32, half)
	cTwSin := make([]float32, half)
	cStep := 2.0 * math.Pi / float64(half)
	for k := 0; k < half; k++ {
		ang := cStep * float64(k)
		cTwCos[k] = float32(math.Cos(ang))
		cTwSin[k] = float32(math.Sin(ang))
	}

	// Precompute contiguous packed [q/4][6][4] twiddle vectors for all radix-4 stages with q >= 4.
	var stages []fft32StageTwiddle
	size := 1
	if bits&1 == 1 {
		size = 2
	}
	for size < half {
		q := size
		next := size << 2
		step := half / next
		var packed []float32
		if q >= 4 {
			packed = make([]float32, (q/4)*24)
			for g := 0; g < q/4; g++ {
				base := g * 24
				for lane := 0; lane < 4; lane++ {
					j := g*4 + lane
					idx := j * step
					idx2 := idx << 1
					idx3 := idx2 + idx
					packed[base+0+lane] = cTwCos[idx]
					packed[base+4+lane] = -cTwSin[idx]
					packed[base+8+lane] = cTwCos[idx2]
					packed[base+12+lane] = -cTwSin[idx2]
					packed[base+16+lane] = cTwCos[idx3]
					packed[base+20+lane] = -cTwSin[idx3]
				}
			}
		}
		stages = append(stages, fft32StageTwiddle{q: q, packed: packed})
		size = next
	}

	q := half/2 + 1
	rCos := make([]float32, q)
	rSin := make([]float32, q)
	rStep := 2.0 * math.Pi / float64(n)
	for k := 0; k < q; k++ {
		ang := rStep * float64(k)
		rCos[k] = float32(math.Cos(ang))
		rSin[k] = float32(math.Sin(ang))
	}
	return &RealFFT32Plan{
		N:         n,
		half:      half,
		oddBits:   bits&1 == 1,
		bitRev:    bitRev,
		invBitRev: invBitRev,
		cTwCos:    cTwCos,
		cTwSin:    cTwSin,
		stages:    stages,
		rCos:      rCos,
		rSin:      rSin,
		zRe:       make([]float32, half),
		zIm:       make([]float32, half),
	}
}

// ForwardWindowed applies win[0..N-1] to real input x[0..N-1], packs bit-reversed directly
// into complex buffers (fusing windowing + bit-reversal in one pass), runs the mixed
// radix-2/radix-4 complex FFT, and unpacks X[0..N/2] into outRe, outIm.
func (p *RealFFT32Plan) ForwardWindowed(x, win, outRe, outIm []float32) {
	half := p.half
	zRe := p.zRe
	zIm := p.zIm
	_ = x[p.N-1]
	_ = win[p.N-1]
	_ = zRe[half-1]
	_ = zIm[half-1]

	if p.oddBits && len(p.stages) > 0 && p.stages[0].q == 2 {
		// Fuse window + bit-reversal + Stage 0 (radix-2) + Stage 1 (radix-4, q=2)
		// into one sequential register pass per 8 complex elements, avoiding 1024
		// scattered stores and 1024 reloads per frame across all LogMel and Onset FFTs.
		inv := p.invBitRev
		_ = inv[half-1]
		const invSqrt2 = float32(0.7071067811865475)
		for s := 0; s < half; s += 8 {
			k0 := inv[s+0]
			k1 := inv[s+1]
			k2 := inv[s+2]
			k3 := inv[s+3]
			k4 := inv[s+4]
			k5 := inv[s+5]
			k6 := inv[s+6]
			k7 := inv[s+7]

			a0r, a0i := x[k0]*win[k0], x[k0+1]*win[k0+1]
			a1r, a1i := x[k1]*win[k1], x[k1+1]*win[k1+1]
			a2r, a2i := x[k2]*win[k2], x[k2+1]*win[k2+1]
			a3r, a3i := x[k3]*win[k3], x[k3+1]*win[k3+1]
			a4r, a4i := x[k4]*win[k4], x[k4+1]*win[k4+1]
			a5r, a5i := x[k5]*win[k5], x[k5+1]*win[k5+1]
			a6r, a6i := x[k6]*win[k6], x[k6+1]*win[k6+1]
			a7r, a7i := x[k7]*win[k7], x[k7+1]*win[k7+1]

			// Stage 0 (radix-2)
			r0, i0 := a0r+a1r, a0i+a1i
			r1, i1 := a0r-a1r, a0i-a1i
			r2, i2 := a2r+a3r, a2i+a3i
			r3, i3 := a2r-a3r, a2i-a3i
			r4, i4 := a4r+a5r, a4i+a5i
			r5, i5 := a4r-a5r, a4i-a5i
			r6, i6 := a6r+a7r, a6i+a7i
			r7, i7 := a6r-a7r, a6i-a7i

			// Stage 1, j=0 (twiddles = 1) on (0, 2, 4, 6)
			t0r, t0i := r0+r4, i0+i4
			t1r, t1i := r0-r4, i0-i4
			t2r, t2i := r2+r6, i2+i6
			t3r, t3i := i2-i6, r6-r2
			zRe[s+0], zIm[s+0] = t0r+t2r, t0i+t2i
			zRe[s+2], zIm[s+2] = t1r+t3r, t1i+t3i
			zRe[s+4], zIm[s+4] = t0r-t2r, t0i-t2i
			zRe[s+6], zIm[s+6] = t1r-t3r, t1i-t3i

			// Stage 1, j=1 (w1=(c,-c), w2=(0,-1), w3=(-c,-c), c=sqrt(2)/2) on (1, 3, 5, 7)
			u1r := invSqrt2 * (r3 + i3)
			u1i := invSqrt2 * (i3 - r3)
			u2r := i5
			u2i := -r5
			u3r := invSqrt2 * (i7 - r7)
			u3i := -invSqrt2 * (r7 + i7)

			v0r, v0i := r1+u2r, i1+u2i
			v1r, v1i := r1-u2r, i1-u2i
			v2r, v2i := u1r+u3r, u1i+u3i
			v3r, v3i := u1i-u3i, u3r-u1r
			zRe[s+1], zIm[s+1] = v0r+v2r, v0i+v2i
			zRe[s+3], zIm[s+3] = v1r+v3r, v1i+v3i
			zRe[s+5], zIm[s+5] = v0r-v2r, v0i-v2i
			zRe[s+7], zIm[s+7] = v1r-v3r, v1i-v3i
		}
		p.complexForwardStages(zRe, zIm, 1)
		p.unpackReal(zRe, zIm, outRe, outIm)
		return
	}

	bitRev := p.bitRev
	_ = bitRev[half-1]
	for i := 0; i < half; i++ {
		j := bitRev[i]
		i2 := i << 1
		zRe[j] = x[i2] * win[i2]
		zIm[j] = x[i2+1] * win[i2+1]
	}
	p.complexForwardBitReversed(zRe, zIm)
	p.unpackReal(zRe, zIm, outRe, outIm)
}

// Forward computes X[0..N/2] from real input x[0..N-1] into outRe[0..N/2] and outIm[0..N/2].
func (p *RealFFT32Plan) Forward(x, outRe, outIm []float32) {
	half := p.half
	zRe := p.zRe
	zIm := p.zIm
	bitRev := p.bitRev
	_ = x[p.N-1]
	_ = zRe[half-1]
	_ = zIm[half-1]
	_ = bitRev[half-1]

	for i := 0; i < half; i++ {
		j := bitRev[i]
		i2 := i << 1
		zRe[j] = x[i2]
		zIm[j] = x[i2+1]
	}
	p.complexForwardBitReversed(zRe, zIm)
	p.unpackReal(zRe, zIm, outRe, outIm)
}

func (p *RealFFT32Plan) complexForwardBitReversed(re, im []float32) {
	n := p.half
	_ = re[n-1]
	_ = im[n-1]

	startStage := 0
	if p.oddBits && len(p.stages) > 0 && p.stages[0].q == 2 {
		// Fuse Stage 0 (radix-2) + Stage 1 (radix-4, q=2) into a single cache-hot 8-point DFT
		// per 8 elements with zero twiddle table lookups (only sqrt(2)/2).
		const invSqrt2 = float32(0.7071067811865475)
		for s := 0; s < n; s += 8 {
			a0r, a0i := re[s+0], im[s+0]
			a1r, a1i := re[s+1], im[s+1]
			a2r, a2i := re[s+2], im[s+2]
			a3r, a3i := re[s+3], im[s+3]
			a4r, a4i := re[s+4], im[s+4]
			a5r, a5i := re[s+5], im[s+5]
			a6r, a6i := re[s+6], im[s+6]
			a7r, a7i := re[s+7], im[s+7]

			// Stage 0 (radix-2)
			r0, i0 := a0r+a1r, a0i+a1i
			r1, i1 := a0r-a1r, a0i-a1i
			r2, i2 := a2r+a3r, a2i+a3i
			r3, i3 := a2r-a3r, a2i-a3i
			r4, i4 := a4r+a5r, a4i+a5i
			r5, i5 := a4r-a5r, a4i-a5i
			r6, i6 := a6r+a7r, a6i+a7i
			r7, i7 := a6r-a7r, a6i-a7i

			// Stage 1, j=0 (twiddles = 1) on (0, 2, 4, 6)
			t0r, t0i := r0+r4, i0+i4
			t1r, t1i := r0-r4, i0-i4
			t2r, t2i := r2+r6, i2+i6
			t3r, t3i := i2-i6, r6-r2
			re[s+0], im[s+0] = t0r+t2r, t0i+t2i
			re[s+2], im[s+2] = t1r+t3r, t1i+t3i
			re[s+4], im[s+4] = t0r-t2r, t0i-t2i
			re[s+6], im[s+6] = t1r-t3r, t1i-t3i

			// Stage 1, j=1 (w1=(c,-c), w2=(0,-1), w3=(-c,-c), c=sqrt(2)/2) on (1, 3, 5, 7)
			u1r := invSqrt2 * (r3 + i3)
			u1i := invSqrt2 * (i3 - r3)
			u2r := i5
			u2i := -r5
			u3r := invSqrt2 * (i7 - r7)
			u3i := -invSqrt2 * (r7 + i7)

			v0r, v0i := r1+u2r, i1+u2i
			v1r, v1i := r1-u2r, i1-u2i
			v2r, v2i := u1r+u3r, u1i+u3i
			v3r, v3i := u1i-u3i, u3r-u1r
			re[s+1], im[s+1] = v0r+v2r, v0i+v2i
			re[s+3], im[s+3] = v1r+v3r, v1i+v3i
			re[s+5], im[s+5] = v0r-v2r, v0i-v2i
			re[s+7], im[s+7] = v1r-v3r, v1i-v3i
		}
		startStage = 1
	} else if p.oddBits {
		for i := 0; i < n; i += 2 {
			r0, i0 := re[i], im[i]
			r1, i1 := re[i+1], im[i+1]
			re[i] = r0 + r1
			im[i] = i0 + i1
			re[i+1] = r0 - r1
			im[i+1] = i0 - i1
		}
	}

	// Remaining Radix-4 stages
	p.complexForwardStages(re, im, startStage)
}

func (p *RealFFT32Plan) complexForwardStages(re, im []float32, startStage int) {
	n := p.half
	cosTab := p.cTwCos
	sinTab := p.cTwSin
	_ = re[n-1]
	_ = im[n-1]
	for _, st := range p.stages[startStage:] {
		q := st.q
		if q >= 4 && fft32Radix4StageFast(re, im, st.packed, n, q) {
			continue
		}
		next := q << 2
		step := n / next
		if q == 1 {
			for s := 0; s < n; s += 4 {
				r0, i0 := re[s], im[s]
				r1, i1 := re[s+1], im[s+1]
				r2, i2 := re[s+2], im[s+2]
				r3, i3 := re[s+3], im[s+3]

				a0r, a0i := r0+r2, i0+i2
				a1r, a1i := r0-r2, i0-i2
				a2r, a2i := r1+r3, i1+i3
				a3r, a3i := i1-i3, r3-r1

				re[s] = a0r + a2r
				im[s] = a0i + a2i
				re[s+1] = a1r + a3r
				im[s+1] = a1i + a3i
				re[s+2] = a0r - a2r
				im[s+2] = a0i - a2i
				re[s+3] = a1r - a3r
				im[s+3] = a1i - a3i
			}
		} else {
			for s := 0; s < n; s += next {
				{
					u0 := s
					u1 := u0 + q
					u2 := u1 + q
					u3 := u2 + q
					r0, i0 := re[u0], im[u0]
					r1, i1 := re[u1], im[u1]
					r2, i2 := re[u2], im[u2]
					r3, i3 := re[u3], im[u3]

					t0r, t0i := r0+r2, i0+i2
					t1r, t1i := r0-r2, i0-i2
					t2r, t2i := r1+r3, i1+i3
					t3r, t3i := i1-i3, r3-r1

					re[u0] = t0r + t2r
					im[u0] = t0i + t2i
					re[u1] = t1r + t3r
					im[u1] = t1i + t3i
					re[u2] = t0r - t2r
					im[u2] = t0i - t2i
					re[u3] = t1r - t3r
					im[u3] = t1i - t3i
				}
				idx := step
				for j := 1; j < q; j++ {
					w1r := cosTab[idx]
					w1i := -sinTab[idx]
					idx2 := idx << 1
					w2r := cosTab[idx2]
					w2i := -sinTab[idx2]
					idx3 := idx2 + idx
					w3r := cosTab[idx3]
					w3i := -sinTab[idx3]
					idx += step

					u0 := s + j
					u1 := u0 + q
					u2 := u1 + q
					u3 := u2 + q

					r0, i0 := re[u0], im[u0]
					x1r, x1i := re[u1], im[u1]
					x2r, x2i := re[u2], im[u2]
					x3r, x3i := re[u3], im[u3]

					r1 := w1r*x1r - w1i*x1i
					i1 := w1r*x1i + w1i*x1r
					r2 := w2r*x2r - w2i*x2i
					i2 := w2r*x2i + w2i*x2r
					r3 := w3r*x3r - w3i*x3i
					i3 := w3r*x3i + w3i*x3r

					t0r, t0i := r0+r2, i0+i2
					t1r, t1i := r0-r2, i0-i2
					t2r, t2i := r1+r3, i1+i3
					t3r, t3i := i1-i3, r3-r1

					re[u0] = t0r + t2r
					im[u0] = t0i + t2i
					re[u1] = t1r + t3r
					im[u1] = t1i + t3i
					re[u2] = t0r - t2r
					im[u2] = t0i - t2i
					re[u3] = t1r - t3r
					im[u3] = t1i - t3i
				}
			}
		}
	}
}

func (p *RealFFT32Plan) unpackReal(zRe, zIm, outRe, outIm []float32) {
	half := p.half
	outRe[0] = zRe[0] + zIm[0]
	outIm[0] = 0
	outRe[half] = zRe[0] - zIm[0]
	outIm[half] = 0

	rCos := p.rCos
	rSin := p.rSin
	quarter := half >> 1
	_ = outRe[half]
	_ = outIm[half]
	start := unpackRealFast(zRe, zIm, rCos, rSin, outRe, outIm, half) + 1
	for k := start; k <= quarter; k++ {
		mk := half - k
		zrK, ziK := zRe[k], zIm[k]
		zrM, ziM := zRe[mk], zIm[mk]

		er := float32(0.5) * (zrK + zrM)
		ei := float32(0.5) * (ziK - ziM)
		or := float32(0.5) * (ziK + ziM)
		oi := float32(-0.5) * (zrK - zrM)

		wr := rCos[k]
		wi := -rSin[k]
		tr := wr*or - wi*oi
		ti := wr*oi + wi*or

		outRe[k] = er + tr
		outIm[k] = ei + ti
		outRe[mk] = er - tr
		outIm[mk] = -ei + ti
	}
}

// fastLog1pf32 computes ln(1 + x) for x >= 0 in float32 with <= 1.1e-6 max absolute error
// using IEEE-754 exponent extraction and a degree-8 minimax polynomial on [sqrt(0.5)-1, sqrt(2)-1].
func fastLog1pf32(x float32) float32 {
	if x <= 0 {
		return 0
	}
	if x < 1e-3 {
		return x * (1.0 - 0.5*x)
	}
	y := float32(1.0) + x
	bits := math.Float32bits(y)
	b2 := bits + (0x3f800000 - 0x3f3504f3)
	e := int32(b2>>23) - 127
	mBits := (b2 & 0x007fffff) + 0x3f3504f3
	f := math.Float32frombits(mBits) - 1.0
	const (
		c2  = float32(-0.5000066757202148)
		c3  = float32(0.3333594501018524)
		c4  = float32(-0.24957844614982605)
		c5  = float32(0.19870620965957642)
		c6  = float32(-0.17350903153419495)
		c7  = float32(0.1645689159631729)
		c8  = float32(-0.10094170272350311)
		ln2 = float32(0.6931471805599453)
	)
	p := (((((c8*f+c7)*f+c6)*f+c5)*f+c4)*f+c3)*f + c2
	return float32(e)*ln2 + f + f*f*p
}
