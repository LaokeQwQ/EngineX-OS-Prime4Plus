package bgxsolver

import (
	"fmt"
	"math"
	"sort"

	frontend "github.com/Cd1s/EngineX-OS/pkg/beatgrid/internal/bgxfrontend"
)

const (
	EpsTVDefault               = 1e-6
	RhoRidgeDefault            = 1e-12
	GammaSlipBarsDefault       = 2.5
	TieEps                     = 1e-9
	MinBarsNon4Default         = 3
	MeterLenPenaltyDefault     = 0.75
	MeterNon4ZMinDefault       = 1.5
	MeterSublatticeZMinDefault = 4.2
)

func errorResultV13(msg string) Result {
	m := msg
	return Result{
		Beats:     []float64{},
		Downbeats: []float64{},
		Markers:   []Marker{},
		Error:     &m,
		Solver:    SolverInfo{Version: "v1.3"},
	}
}

func allFinite(xs []float64) bool {
	for _, v := range xs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// TVHuberObjective evaluates the exact strictly convex Charbonnier-Huber spline objective:
//
//	J(beta) = sum_i w_i * rho_delta(y_i - (X beta)_i)
//	        + lam_tv * sum_{j >= 2} sqrt(beta_j^2 + eps_tv^2)
//	        + 0.5 * rho_ridge * ||beta||_2^2
func TVHuberObjective(X []float64, N, m int, y, w, beta []float64, lamTV, delta, epsTV, rhoRidge float64) float64 {
	var dataTerm float64
	for i := 0; i < N; i++ {
		row := X[i*m : (i+1)*m]
		var pred float64
		for j := 0; j < m; j++ {
			pred += row[j] * beta[j]
		}
		r := y[i] - pred
		ar := math.Abs(r)
		var hub float64
		if ar <= delta {
			hub = 0.5 * r * r
		} else {
			hub = delta*ar - 0.5*delta*delta
		}
		dataTerm += w[i] * hub
	}
	var tvTerm float64
	for j := 2; j < m; j++ {
		tvTerm += math.Sqrt(beta[j]*beta[j] + epsTV*epsTV)
	}
	tvTerm *= lamTV
	var ridgeTerm float64
	for j := 0; j < m; j++ {
		ridgeTerm += beta[j] * beta[j]
	}
	ridgeTerm *= 0.5 * rhoRidge
	return dataTerm + tvTerm + ridgeTerm
}

// solveAugQR solves min_beta 0.5*||sqrt(W)*(X*beta - y)||^2 + 0.5*sum_j diagPen[j]*beta_j^2
// via Householder QR on the (N + m) x m stacked matrix (strictly full column rank whenever diagPen > 0).
func solveAugQR(X []float64, N, m int, y, W, diagPen []float64) []float64 {
	rows := N + m
	R := make([]float64, rows*m)
	qty := make([]float64, rows)
	for i := 0; i < N; i++ {
		wi := W[i]
		if wi < 0.0 {
			wi = 0.0
		}
		sw := math.Sqrt(wi)
		qty[i] = y[i] * sw
		src := X[i*m : (i+1)*m]
		dst := R[i*m : (i+1)*m]
		for j := 0; j < m; j++ {
			dst[j] = src[j] * sw
		}
	}
	for j := 0; j < m; j++ {
		pj := diagPen[j]
		if pj < 0.0 {
			pj = 0.0
		}
		R[(N+j)*m+j] = math.Sqrt(pj)
	}

	for k := 0; k < m; k++ {
		var norm2 float64
		for i := k; i < rows; i++ {
			v := R[i*m+k]
			norm2 += v * v
		}
		norm := math.Sqrt(norm2)
		if norm == 0.0 {
			continue
		}
		rkk := R[k*m+k]
		alpha := norm
		if rkk > 0.0 {
			alpha = -norm
		}
		v0 := rkk - alpha
		vNorm2 := norm2 - rkk*rkk + v0*v0
		if vNorm2 == 0.0 {
			continue
		}
		invBeta := 2.0 / vNorm2
		R[k*m+k] = alpha

		for j := k + 1; j < m; j++ {
			dot := v0 * R[k*m+j]
			for i := k + 1; i < rows; i++ {
				dot += R[i*m+k] * R[i*m+j]
			}
			s := invBeta * dot
			R[k*m+j] -= s * v0
			for i := k + 1; i < rows; i++ {
				R[i*m+j] -= s * R[i*m+k]
			}
		}
		dotY := v0 * qty[k]
		for i := k + 1; i < rows; i++ {
			dotY += R[i*m+k] * qty[i]
		}
		sY := invBeta * dotY
		qty[k] -= sY * v0
		for i := k + 1; i < rows; i++ {
			qty[i] -= sY * R[i*m+k]
		}
	}

	beta := make([]float64, m)
	for i := m - 1; i >= 0; i-- {
		sum := qty[i]
		for j := i + 1; j < m; j++ {
			sum -= R[i*m+j] * beta[j]
		}
		rii := R[i*m+i]
		if rii == 0.0 {
			if sum == 0.0 {
				beta[i] = 0.0
			} else {
				beta[i] = math.NaN()
			}
		} else {
			beta[i] = sum / rii
		}
	}
	return beta
}

// givens computes an overflow-safe Givens rotation (c, s, r) with r >= 0 such that:
//
//	[ c  s] [a] = [r]
//	[-s  c] [b]   [0]
func givens(a, b float64) (c, s, r float64) {
	if b == 0.0 {
		if a >= 0.0 {
			return 1.0, 0.0, a
		}
		return -1.0, 0.0, -a
	}
	if a == 0.0 {
		if b >= 0.0 {
			return 0.0, 1.0, b
		}
		return 0.0, -1.0, -b
	}
	aa := math.Abs(a)
	ab := math.Abs(b)
	if aa >= ab {
		t := b / a
		u := math.Sqrt(1.0 + t*t)
		if a < 0.0 {
			u = -u
		}
		c = 1.0 / u
		s = c * t
		r = a * u
		return c, s, r
	}
	t := a / b
	u := math.Sqrt(1.0 + t*t)
	if b < 0.0 {
		u = -u
	}
	s = 1.0 / u
	c = s * t
	r = b * u
	return c, s, r
}

// splineBandedContext stores the exact change-of-basis from truncated-power parameters beta
// to knot values z = f(u_r), reducing TV-Huber MM/IRLS from O(N*m^2) dense QR to O(N + m)
// exact banded Givens QR with full QR conditioning.
type splineBandedContext struct {
	N, m     int
	u        []float64 // m strictly increasing abscissas: u[0] < k_1 < ... < k_K < u[K+1]
	h        []float64 // m-1 step sizes h[r] = u[r+1] - u[r] > 0
	invH     []float64 // m-1 reciprocals 1 / h[r]
	seg      []int     // interval index r in [0, m-2] for each data point i
	alpha    []float64 // (n[i] - u[r]) / h[r] for each data point i
	g00      []float64 // reusable interval 2x2 QR scratch (length m-1)
	g01      []float64
	gy0      []float64
	g11      []float64
	gy1      []float64
	R0       []float64 // reusable banded upper-triangular factor (length m)
	R1       []float64
	R2       []float64
	rhs      []float64
	zScratch []float64
}

func newSplineBandedContext(n, knots []float64) (*splineBandedContext, bool) {
	N := len(n)
	K := len(knots)
	if N == 0 || K == 0 {
		return nil, false
	}
	for r := 1; r < K; r++ {
		if !(knots[r] > knots[r-1]) {
			return nil, false
		}
	}
	nMin, nMax := n[0], n[0]
	for _, ni := range n[1:] {
		if ni < nMin {
			nMin = ni
		}
		if ni > nMax {
			nMax = ni
		}
	}
	m := K + 2
	u := make([]float64, m)
	for r := 0; r < K; r++ {
		u[r+1] = knots[r]
	}
	if nMin < knots[0]-1e-6 {
		u[0] = nMin
	} else {
		u[0] = knots[0] - 1.0
	}
	if nMax > knots[K-1]+1e-6 {
		u[m-1] = nMax
	} else {
		u[m-1] = knots[K-1] + 1.0
	}
	h := make([]float64, m-1)
	invH := make([]float64, m-1)
	for r := 0; r < m-1; r++ {
		hr := u[r+1] - u[r]
		if !(hr > 0.0) || math.IsNaN(hr) || math.IsInf(hr, 0) {
			return nil, false
		}
		h[r] = hr
		invH[r] = 1.0 / hr
	}
	seg := make([]int, N)
	alpha := make([]float64, N)
	for i, ni := range n {
		var r int
		if ni <= u[1] {
			r = 0
		} else if ni >= u[m-2] {
			r = m - 2
		} else {
			// Binary search for largest r in [1, m-3] with u[r] <= ni
			idx := sort.Search(K, func(j int) bool { return knots[j] > ni })
			r = idx // knots[idx-1] <= ni < knots[idx], u[idx] = knots[idx-1]
			if r < 1 {
				r = 1
			} else if r > m-2 {
				r = m - 2
			}
		}
		seg[i] = r
		alpha[i] = (ni - u[r]) * invH[r]
	}
	return &splineBandedContext{
		N:        N,
		m:        m,
		u:        u,
		h:        h,
		invH:     invH,
		seg:      seg,
		alpha:    alpha,
		g00:      make([]float64, m-1),
		g01:      make([]float64, m-1),
		gy0:      make([]float64, m-1),
		g11:      make([]float64, m-1),
		gy1:      make([]float64, m-1),
		R0:       make([]float64, m),
		R1:       make([]float64, m),
		R2:       make([]float64, m),
		rhs:      make([]float64, m),
		zScratch: make([]float64, m),
	}, true
}

// betaToZ converts truncated-power spline parameters beta to knot values z = f(u_r) in O(m).
func (ctx *splineBandedContext) betaToZ(beta, z []float64) {
	m := ctx.m
	z[0] = beta[0] + beta[1]*ctx.u[0]
	slope := beta[1]
	for r := 0; r < m-1; r++ {
		if r >= 1 {
			slope += beta[r+1]
		}
		z[r+1] = z[r] + slope*ctx.h[r]
	}
}

// zToBeta converts knot values z = f(u_r) back to truncated-power parameters beta in O(m).
func (ctx *splineBandedContext) zToBeta(z, beta []float64) {
	m := ctx.m
	sPrev := (z[1] - z[0]) * ctx.invH[0]
	beta[0] = z[0] - ctx.u[0]*sPrev
	beta[1] = sPrev
	for r := 1; r < m-1; r++ {
		sCur := (z[r+1] - z[r]) * ctx.invH[r]
		beta[r+1] = sCur - sPrev
		sPrev = sCur
	}
}

// objective evaluates the exact Charbonnier-Huber TV-spline objective J(beta) in O(N + m).
func (ctx *splineBandedContext) objective(y, w, beta []float64, lamTV, delta, epsTV, rhoRidge float64) float64 {
	z := ctx.zScratch
	ctx.betaToZ(beta, z)
	var dataTerm float64
	seg := ctx.seg
	alpha := ctx.alpha
	for i := 0; i < ctx.N; i++ {
		r := seg[i]
		pred := z[r] + alpha[i]*(z[r+1]-z[r])
		res := y[i] - pred
		ar := math.Abs(res)
		var hub float64
		if ar <= delta {
			hub = 0.5 * res * res
		} else {
			hub = delta*ar - 0.5*delta*delta
		}
		dataTerm += w[i] * hub
	}
	var tvTerm float64
	for j := 2; j < ctx.m; j++ {
		tvTerm += math.Sqrt(beta[j]*beta[j] + epsTV*epsTV)
	}
	tvTerm *= lamTV
	var ridgeTerm float64
	for j := 0; j < ctx.m; j++ {
		ridgeTerm += beta[j] * beta[j]
	}
	ridgeTerm *= 0.5 * rhoRidge
	return dataTerm + tvTerm + ridgeTerm
}

// solveBandedQR solves the exact augmented weighted least-squares step
// min_beta 0.5*||sqrt(W)*(X*beta - y)||^2 + 0.5*sum_j diagPen[j]*beta_j^2
// via exact O(N + m) banded Givens QR in the knot-value basis.
func (ctx *splineBandedContext) solveBandedQR(y, W, diagPen []float64) []float64 {
	m := ctx.m
	g00, g01, gy0, g11, gy1 := ctx.g00, ctx.g01, ctx.gy0, ctx.g11, ctx.gy1
	for r := 0; r < m-1; r++ {
		g00[r] = 0
		g01[r] = 0
		gy0[r] = 0
		g11[r] = 0
		gy1[r] = 0
	}

	// Step 1: Compress all data rows in each knot interval [u_r, u_{r+1}] into a 2x2 orthogonal QR factor.
	seg := ctx.seg
	alpha := ctx.alpha
	for i := 0; i < ctx.N; i++ {
		wi := W[i]
		if wi <= 0.0 {
			continue
		}
		sw := math.Sqrt(wi)
		ai := alpha[i]
		a := sw * (1.0 - ai)
		b := sw * ai
		v := sw * y[i]
		r := seg[i]

		if a != 0.0 {
			cs, sn, nr := givens(g00[r], a)
			g00[r] = nr
			nb := -sn*g01[r] + cs*b
			g01[r] = cs*g01[r] + sn*b
			nv := -sn*gy0[r] + cs*v
			gy0[r] = cs*gy0[r] + sn*v
			b, v = nb, nv
		}
		if b != 0.0 {
			cs, sn, nr := givens(g11[r], b)
			g11[r] = nr
			gy1[r] = cs*gy1[r] + sn*v
		}
	}

	// Step 2: Column-by-column exact bandwidth-2 Givens QR elimination in O(m).
	R0, R1, R2, rhs := ctx.R0, ctx.R1, ctx.R2, ctx.rhs
	invH := ctx.invH
	u0 := ctx.u[0]

	var cur1_00, cur1_01, cur1_y float64
	var cur2_00, cur2_y float64
	var wait2_00, wait2_y float64

	for c := 0; c < m; c++ {
		var r0, r1, r2, ry float64
		var nc1_00, nc1_01, nc1_y float64
		var nc2_00, nc2_y float64

		addRow := func(a0, a1, a2, ay float64) {
			var b1, b2, by float64
			if a0 != 0.0 {
				cs, sn, nr := givens(r0, a0)
				r0 = nr
				nr1 := cs*r1 + sn*a1
				b1 = -sn*r1 + cs*a1
				r1 = nr1
				nr2 := cs*r2 + sn*a2
				b2 = -sn*r2 + cs*a2
				r2 = nr2
				nry := cs*ry + sn*ay
				by = -sn*ry + cs*ay
				ry = nry
			} else {
				b1, b2, by = a1, a2, ay
			}
			if b1 != 0.0 {
				cs, sn, nr := givens(nc1_00, b1)
				nc1_00 = nr
				n01 := cs*nc1_01 + sn*b2
				rem2 := -sn*nc1_01 + cs*b2
				nc1_01 = n01
				ny0 := cs*nc1_y + sn*by
				remy := -sn*nc1_y + cs*by
				nc1_y = ny0
				b2, by = rem2, remy
			}
			if b2 != 0.0 {
				cs, sn, nr := givens(nc2_00, b2)
				nc2_00 = nr
				nc2_y = cs*nc2_y + sn*by
			}
		}

		// Carry-over rows from columns c-1 and c-2
		if cur1_00 != 0.0 || cur1_01 != 0.0 || cur1_y != 0.0 {
			addRow(cur1_00, cur1_01, 0.0, cur1_y)
		}
		if cur2_00 != 0.0 || cur2_y != 0.0 {
			addRow(cur2_00, 0.0, 0.0, cur2_y)
		}
		// Compressed data rows touching column c
		if c < m-1 && (g00[c] != 0.0 || g01[c] != 0.0 || gy0[c] != 0.0) {
			addRow(g00[c], g01[c], 0.0, gy0[c])
		}
		if c >= 1 && (g11[c-1] != 0.0 || gy1[c-1] != 0.0) {
			addRow(g11[c-1], 0.0, 0.0, gy1[c-1])
		}
		// Penalty rows starting at column c
		if c == 0 {
			if diagPen[0] > 0.0 {
				sp0 := math.Sqrt(diagPen[0])
				t0 := u0 * invH[0]
				addRow(sp0*(1.0+t0), -sp0*t0, 0.0, 0.0)
			}
			if diagPen[1] > 0.0 {
				sp1 := math.Sqrt(diagPen[1])
				addRow(-sp1*invH[0], sp1*invH[0], 0.0, 0.0)
			}
		}
		if c <= m-3 && diagPen[c+2] > 0.0 {
			sp := math.Sqrt(diagPen[c+2])
			iL := invH[c]
			iR := invH[c+1]
			addRow(sp*iL, -sp*(iL+iR), sp*iR, 0.0)
		}

		R0[c] = r0
		R1[c] = r1
		R2[c] = r2
		rhs[c] = ry

		cur1_00, cur1_01, cur1_y = nc1_00, nc1_01, nc1_y
		cur2_00, cur2_y = wait2_00, wait2_y
		wait2_00, wait2_y = nc2_00, nc2_y
	}

	// Step 3: O(m) banded back-substitution for z, then exact O(m) transform z -> beta.
	z := ctx.zScratch
	for i := m - 1; i >= 0; i-- {
		sum := rhs[i]
		if i+1 < m {
			sum -= R1[i] * z[i+1]
		}
		if i+2 < m {
			sum -= R2[i] * z[i+2]
		}
		rii := R0[i]
		if rii == 0.0 {
			if sum == 0.0 {
				z[i] = 0.0
			} else {
				z[i] = math.NaN()
			}
		} else {
			z[i] = sum / rii
		}
	}
	beta := make([]float64, m)
	ctx.zToBeta(z, beta)
	return beta
}

// evalSplineOnGrid evaluates a piecewise-linear spline parameterized by beta over an ascending
// integer sequence ns = iMin..iMax in O(len(ns) + len(knots)) without allocating an N x m matrix.
func evalSplineOnGrid(iMin, iMax int, knots, beta []float64) []float64 {
	count := iMax - iMin + 1
	if count <= 0 {
		return nil
	}
	out := make([]float64, count)
	K := len(knots)
	// Fast O(N + K) sweep when knots are sorted ascending (always true in SolveV13)
	sorted := true
	for r := 1; r < K; r++ {
		if knots[r] < knots[r-1] {
			sorted = false
			break
		}
	}
	if !sorted {
		m := 2 + K
		for idx := 0; idx < count; idx++ {
			ni := float64(iMin + idx)
			val := beta[0] + beta[1]*ni
			for r := 0; r < K && 2+r < m; r++ {
				if d := ni - knots[r]; d > 0.0 {
					val += beta[2+r] * d
				}
			}
			out[idx] = val
		}
		return out
	}
	// Running slope and intercept: for ni >= knots[r], beta[2+r]*(ni - knots[r]) adds
	// +beta[2+r] to slope and -beta[2+r]*knots[r] to intercept.
	slope := beta[1]
	intercept := beta[0]
	kIdx := 0
	for idx := 0; idx < count; idx++ {
		ni := float64(iMin + idx)
		for kIdx < K && ni > knots[kIdx] {
			bk := beta[2+kIdx]
			slope += bk
			intercept -= bk * knots[kIdx]
			kIdx++
		}
		out[idx] = intercept + slope*ni
	}
	return out
}

// TVHuberFitV13 runs the provably monotone Charbonnier-Huber MM/IRLS spline fit
// with deterministic convex-combination backtracking and monotonic acceptance safeguard,
// guaranteeing J(beta^(t+1)) <= J(beta^(t)) even under extreme ill-conditioned weights.
// Uses an exact O(N + m) banded Givens QR factorization in the knot-value basis whenever
// knots are strictly increasing (falling back to dense Householder QR for m <= 2 or degenerate knots).
func TVHuberFitV13(n, y, w, knots []float64, lamTV, delta float64, iters int, epsTV, rhoRidge float64) ([]float64, []float64) {
	N := len(n)
	m := 2 + len(knots)
	wClean := make([]float64, N)
	for i := 0; i < N; i++ {
		if w[i] > 0.0 {
			wClean[i] = w[i]
		}
	}
	initPen := make([]float64, m)
	for j := 0; j < m; j++ {
		initPen[j] = rhoRidge
	}

	if ctx, ok := newSplineBandedContext(n, knots); ok {
		beta := ctx.solveBandedQR(y, wClean, initPen)
		if !allFinite(beta) {
			beta = make([]float64, m)
		}
		curObj := ctx.objective(y, wClean, beta, lamTV, delta, epsTV, rhoRidge)
		hist := make([]float64, 0, iters+1)
		hist = append(hist, curObj)

		W := make([]float64, N)
		diagPen := make([]float64, m)
		betaTry := make([]float64, m)
		zCur := make([]float64, m)
		seg := ctx.seg
		alpha := ctx.alpha

		for it := 0; it < iters; it++ {
			ctx.betaToZ(beta, zCur)
			for i := 0; i < N; i++ {
				r := seg[i]
				pred := zCur[r] + alpha[i]*(zCur[r+1]-zCur[r])
				ar := math.Abs(y[i] - pred)
				hw := 1.0
				if ar > delta {
					if ar < 1e-12 {
						ar = 1e-12
					}
					hw = delta / ar
				}
				W[i] = wClean[i] * hw
			}
			for j := 0; j < m; j++ {
				diagPen[j] = rhoRidge
				if j >= 2 {
					diagPen[j] += lamTV / math.Sqrt(beta[j]*beta[j]+epsTV*epsTV)
				}
			}
			betaCand := ctx.solveBandedQR(y, W, diagPen)
			if allFinite(betaCand) {
				candObj := ctx.objective(y, wClean, betaCand, lamTV, delta, epsTV, rhoRidge)
				if !math.IsNaN(candObj) && !math.IsInf(candObj, 0) && candObj <= curObj {
					beta = betaCand
					curObj = candObj
				} else if !math.IsNaN(candObj) && !math.IsInf(candObj, 0) {
					step := 0.5
					for bt := 0; bt < 10; bt++ {
						for j := 0; j < m; j++ {
							betaTry[j] = (1.0-step)*beta[j] + step*betaCand[j]
						}
						tryObj := ctx.objective(y, wClean, betaTry, lamTV, delta, epsTV, rhoRidge)
						if !math.IsNaN(tryObj) && !math.IsInf(tryObj, 0) && tryObj <= curObj {
							copy(beta, betaTry)
							curObj = tryObj
							break
						}
						step *= 0.5
					}
				}
			}
			hist = append(hist, curObj)
		}
		return beta, hist
	}

	X := splineBasis(n, knots)
	beta := solveAugQR(X, N, m, y, wClean, initPen)
	if !allFinite(beta) {
		beta = make([]float64, m)
	}

	curObj := TVHuberObjective(X, N, m, y, wClean, beta, lamTV, delta, epsTV, rhoRidge)
	hist := make([]float64, 0, iters+1)
	hist = append(hist, curObj)

	W := make([]float64, N)
	diagPen := make([]float64, m)
	betaTry := make([]float64, m)
	for it := 0; it < iters; it++ {
		for i := 0; i < N; i++ {
			row := X[i*m : (i+1)*m]
			var pred float64
			for j := 0; j < m; j++ {
				pred += row[j] * beta[j]
			}
			ar := math.Abs(y[i] - pred)
			hw := 1.0
			if ar > delta {
				if ar < 1e-12 {
					ar = 1e-12
				}
				hw = delta / ar
			}
			W[i] = wClean[i] * hw
		}
		for j := 0; j < m; j++ {
			diagPen[j] = rhoRidge
			if j >= 2 {
				diagPen[j] += lamTV / math.Sqrt(beta[j]*beta[j]+epsTV*epsTV)
			}
		}
		betaCand := solveAugQR(X, N, m, y, W, diagPen)
		if allFinite(betaCand) {
			candObj := TVHuberObjective(X, N, m, y, wClean, betaCand, lamTV, delta, epsTV, rhoRidge)
			if !math.IsNaN(candObj) && !math.IsInf(candObj, 0) && candObj <= curObj {
				beta = betaCand
				curObj = candObj
			} else if !math.IsNaN(candObj) && !math.IsInf(candObj, 0) {
				step := 0.5
				for bt := 0; bt < 10; bt++ {
					for j := 0; j < m; j++ {
						betaTry[j] = (1.0-step)*beta[j] + step*betaCand[j]
					}
					tryObj := TVHuberObjective(X, N, m, y, wClean, betaTry, lamTV, delta, epsTV, rhoRidge)
					if !math.IsNaN(tryObj) && !math.IsInf(tryObj, 0) && tryObj <= curObj {
						copy(beta, betaTry)
						curObj = tryObj
						break
					}
					step *= 0.5
				}
			}
		}
		hist = append(hist, curObj)
	}
	return beta, hist
}

// MeterScoreV13 holds the 1-hot Pearson meter score for one candidate meter M.
type MeterScoreV13 struct {
	Corr  float64
	BestK int
	Means []float64
}

func rawCorr1Hot(dv []float64, M, minBars int) (float64, int) {
	L := len(dv)
	if L < minBars*M {
		return 0.0, 0
	}
	var sumD float64
	for _, v := range dv {
		sumD += v
	}
	meanD := sumD / float64(L)
	dc := make([]float64, L)
	var varD float64
	for i, v := range dv {
		d := v - meanD
		dc[i] = d
		varD += d * d
	}
	if varD <= 1e-24 {
		return 0.0, 0
	}
	cnt := make([]int, M)
	for i := 0; i < L; i++ {
		cnt[i%M]++
	}
	bestR := -2.0
	bestK := 0
	for k := 0; k < M; k++ {
		uMean := float64(cnt[k]) / float64(L)
		var cov, varU float64
		for i := 0; i < L; i++ {
			u := 0.0
			if i%M == k {
				u = 1.0
			}
			uc := u - uMean
			cov += dc[i] * uc
			varU += uc * uc
		}
		rVal := 0.0
		if varU > 1e-24 {
			rVal = cov / math.Sqrt(varD*varU)
		}
		if k == 0 || rVal > bestR+1e-12 {
			bestR = rVal
			bestK = k
		}
	}
	return bestR, bestK
}

// MeterScoresV13 computes harmonic-unbiased raw 1-hot template Pearson correlations r(M, k)
// for M in {2, 3, 4, 5, 6, 7}.
func MeterScoresV13(dv []float64) map[int]MeterScoreV13 {
	L := len(dv)
	out := make(map[int]MeterScoreV13, len(candidateMeters))
	if L == 0 {
		for _, M := range candidateMeters {
			out[M] = MeterScoreV13{Corr: 0.0, BestK: 0, Means: make([]float64, M)}
		}
		return out
	}
	for _, M := range candidateMeters {
		means := make([]float64, M)
		cnt := make([]int, M)
		for i, v := range dv {
			pos := i % M
			means[pos] += v
			cnt[pos]++
		}
		for k := 0; k < M; k++ {
			if cnt[k] > 0 {
				means[k] /= float64(cnt[k])
			}
		}
		bestR, bestK := rawCorr1Hot(dv, M, 2)
		out[M] = MeterScoreV13{Corr: bestR, BestK: bestK, Means: means}
	}
	return out
}

type vitResV13 struct {
	states []int
	slips  int
	score  float64
}

// MeterSelectionV13 holds the calibrated meter classification output matching select_meter_v13.
type MeterSelectionV13 struct {
	MeterHat   int
	BarAbstain bool
	AdjScores  map[int]float64
	RawScores  map[int]MeterScoreV13
	vitCache   map[int]vitResV13
}

// SelectMeterV13 applies finite-length calibration (minimum 3 bars for non-4/4,
// multiple-phase extreme-value & DoF penalty, minimum z-evidence, and symmetric
// 2->6 / 3->6 sub-lattice disambiguation) matching solver/gridsolver_v13.py select_meter_v13.
func SelectMeterV13(dv []float64, prior4 float64, dynamic bool, gammaSlipBars float64) MeterSelectionV13 {
	L := len(dv)
	sc := MeterScoresV13(dv)
	rawEff := make(map[int]float64, len(candidateMeters))
	adj := make(map[int]float64, len(candidateMeters))
	vitCache := make(map[int]vitResV13, len(candidateMeters))

	for _, M := range candidateMeters {
		mb := MinBarsNon4Default
		if M == 2 || M == 4 {
			mb = 2
		}
		if L < mb*M {
			rawEff[M] = 0.0
			adj[M] = 0.0
			continue
		}
		rM := sc[M].Corr
		if dynamic {
			st, sl, vs := DecodeBarPhaseViterbi(dv, M, gammaSlipBars)
			vitCache[M] = vitResV13{states: st, slips: sl, score: vs}
			if sl > 0 && vs > rM {
				rM = vs
			}
		}
		rawEff[M] = rM
		if rM <= 0.0 {
			adj[M] = 0.0
		} else {
			pen := MeterLenPenaltyDefault * math.Sqrt(math.Log(float64(M))/float64(L))
			dof := 1.0 - float64(M)/float64(L)
			if dof < 0.0 {
				dof = 0.0
			}
			val := (rM - pen) * math.Sqrt(dof)
			if val < 0.0 {
				val = 0.0
			}
			adj[M] = val
		}
	}

	fam4 := adj[2]
	if adj[4] > fam4 {
		fam4 = adj[4]
	}
	fam4 *= prior4

	mBest := 3
	bestOther := adj[3]
	for _, M := range []int{5, 6, 7} {
		if adj[M] > bestOther+TieEps {
			mBest = M
			bestOther = adj[M]
		}
	}

	if bestOther > fam4+TieEps && rawEff[mBest]*math.Sqrt(float64(L)) >= MeterNon4ZMinDefault {
		if mBest == 3 && L >= MinBarsNon4Default*6 {
			sl3 := 0
			if vr, ok := vitCache[3]; dynamic && ok {
				sl3 = vr.slips
			}
			if sl3 == 0 {
				k3 := sc[3].BestK
				var dv3 []float64
				for i := k3; i < L; i += 3 {
					dv3 = append(dv3, dv[i])
				}
				if len(dv3) >= 6 {
					r2_3, _ := rawCorr1Hot(dv3, 2, 2)
					if r2_3*math.Sqrt(float64(len(dv3))) > MeterSublatticeZMinDefault && rawEff[6] > math.Sqrt(0.4)*rawEff[3]+0.05 {
						mBest = 6
					}
				}
			}
		}
		return MeterSelectionV13{
			MeterHat:   mBest,
			BarAbstain: true,
			AdjScores:  adj,
			RawScores:  sc,
			vitCache:   vitCache,
		}
	}

	if adj[2] > adj[4]+TieEps && L >= MinBarsNon4Default*6 {
		sl2 := 0
		if vr, ok := vitCache[2]; dynamic && ok {
			sl2 = vr.slips
		}
		if sl2 == 0 {
			k2 := sc[2].BestK
			var dve []float64
			for i := k2; i < L; i += 2 {
				dve = append(dve, dv[i])
			}
			if len(dve) >= 6 {
				re2, _ := rawCorr1Hot(dve, 2, 2)
				re3, _ := rawCorr1Hot(dve, 3, 2)
				if re3 > re2+TieEps && re3*math.Sqrt(float64(len(dve))) > MeterSublatticeZMinDefault && rawEff[6] > math.Sqrt(0.2)*rawEff[2]+0.05 {
					return MeterSelectionV13{
						MeterHat:   6,
						BarAbstain: true,
						AdjScores:  adj,
						RawScores:  sc,
						vitCache:   vitCache,
					}
				}
			}
		}
	}

	return MeterSelectionV13{
		MeterHat:   4,
		BarAbstain: false,
		AdjScores:  adj,
		RawScores:  sc,
		vitCache:   vitCache,
	}
}

// DecodeBarPhaseViterbi decodes dynamic-track bar phases with a scale-invariant M-state Viterbi DP.
func DecodeBarPhaseViterbi(dv []float64, meter int, gammaSlipBars float64) (states []int, slips int, meanScore float64) {
	L := len(dv)
	states = make([]int, L)
	if L == 0 || meter < 2 {
		return states, 0, 0.0
	}
	var sumD float64
	for _, v := range dv {
		sumD += v
	}
	meanD := sumD / float64(L)
	var sumSq float64
	for _, v := range dv {
		d := v - meanD
		sumSq += d * d
	}
	stdD := math.Sqrt(sumSq / float64(L))
	if stdD <= 1e-12 {
		return states, 0, 0.0
	}

	zD := make([]float64, L)
	for i, v := range dv {
		zD[i] = (v - meanD) / stdD
	}
	M := meter
	posScale := math.Sqrt(float64(M - 1))
	negScale := -1.0 / posScale
	penalty := gammaSlipBars * (float64(M*M) / float64(M-1))

	dp := make([]float64, L*M)
	bp := make([]int, L*M)
	for z := 0; z < M; z++ {
		scale := negScale
		if 0%M == z {
			scale = posScale
		}
		dp[z] = zD[0] * scale
		bp[z] = z
	}
	for i := 1; i < L; i++ {
		rem := i % M
		zi := zD[i]
		prevRow := dp[(i-1)*M : i*M]
		curRow := dp[i*M : (i+1)*M]
		bpRow := bp[i*M : (i+1)*M]
		for z := 0; z < M; z++ {
			scale := negScale
			if rem == z {
				scale = posScale
			}
			em := zi * scale
			bestPrev := z
			bestVal := prevRow[z]
			for p := 0; p < M; p++ {
				if p == z {
					continue
				}
				cand := prevRow[p] - penalty
				if cand > bestVal+1e-12 {
					bestVal = cand
					bestPrev = p
				}
			}
			curRow[z] = bestVal + em
			bpRow[z] = bestPrev
		}
	}

	lastRow := dp[(L-1)*M : L*M]
	bestLast := 0
	bestTotal := lastRow[0]
	for z := 1; z < M; z++ {
		if lastRow[z] > bestTotal+1e-12 {
			bestTotal = lastRow[z]
			bestLast = z
		}
	}
	states[L-1] = bestLast
	for i := L - 2; i >= 0; i-- {
		states[i] = bp[(i+1)*M+states[i+1]]
	}
	for i := 1; i < L; i++ {
		if states[i] != states[i-1] {
			slips++
		}
	}
	return states, slips, bestTotal / float64(L)
}

func segmentsFromStates(states []int, beats []float64) []BarPhaseSegment {
	L := len(states)
	if L == 0 {
		return []BarPhaseSegment{}
	}
	var segs []BarPhaseSegment
	start := 0
	cur := states[0]
	for i := 1; i < L; i++ {
		if states[i] != cur {
			segs = append(segs, BarPhaseSegment{
				StartBeat: start,
				EndBeat:   i - 1,
				Phase:     cur,
				StartT:    beats[start],
				EndT:      beats[i-1],
			})
			start = i
			cur = states[i]
		}
	}
	segs = append(segs, BarPhaseSegment{
		StartBeat: start,
		EndBeat:   L - 1,
		Phase:     cur,
		StartT:    beats[start],
		EndT:      beats[L-1],
	})
	return segs
}

func tempoCandidatesV13(act []float64, fps float64, k int) []float64 {
	n := len(act)
	if n < 4 {
		return nil
	}
	var mean float64
	for _, v := range act {
		mean += v
	}
	mean /= float64(n)

	fftN := frontend.NextPow2(2 * n)
	half := fftN / 2
	buf := make([]float64, fftN)
	for i := 0; i < n; i++ {
		buf[i] = act[i] - mean
	}
	rplan := frontend.NewRealFFTPlan(fftN)
	outRe := make([]float64, half+1)
	outIm := make([]float64, half+1)
	rplan.Forward(buf, outRe, outIm)

	buf[0] = outRe[0]*outRe[0] + outIm[0]*outIm[0]
	buf[half] = outRe[half]*outRe[half] + outIm[half]*outIm[half]
	for i := 1; i < half; i++ {
		p := outRe[i]*outRe[i] + outIm[i]*outIm[i]
		buf[i] = p
		buf[fftN-i] = p
	}
	// Real symmetric power spectrum: IFFT(P)[j] = (1/fftN) * Re(RealFFT(P)[j]) for j = 0..half >= n.
	rplan.Forward(buf, outRe, outIm)
	invN := 1.0 / float64(fftN)
	ac := outRe[:n]
	for i := 0; i < n; i++ {
		ac[i] *= invN
	}

	lo := int(fps * 60.0 / BPMMax)
	hi := int(fps*60.0/BPMMin) + 1
	if hi > n-2 {
		hi = n - 2
	}
	if hi-lo < 2 {
		return nil
	}
	seg := ac[lo : hi+1]
	type pkItem struct {
		idx int
		val float64
	}
	var pks []pkItem
	for p := 1; p < len(seg)-1; p++ {
		if seg[p] > seg[p-1] && seg[p] >= seg[p+1] {
			pks = append(pks, pkItem{idx: p, val: seg[p]})
		}
	}
	sort.SliceStable(pks, func(i, j int) bool {
		return pks[i].val > pks[j].val
	})
	if len(pks) > k {
		pks = pks[:k]
	}

	candMap := make(map[float64]struct{})
	minP := 60.0 / BPMMax
	maxP := 60.0 / BPMMin
	for _, pk := range pks {
		p := pk.idx
		y0, y1, y2 := seg[p-1], seg[p], seg[p+1]
		den := y0 - 2.0*y1 + y2
		off := 0.0
		if math.Abs(den) > 1e-12 {
			off = 0.5 * (y0 - y2) / den
		}
		P := (float64(lo+p) + off) / fps
		for _, mult := range [3]float64{0.5, 1.0, 2.0} {
			Q := P * mult
			if Q >= minP && Q <= maxP {
				qRound := math.RoundToEven(Q*1e6) / 1e6
				candMap[qRound] = struct{}{}
			}
		}
	}
	cands := make([]float64, 0, len(candMap))
	for q := range candMap {
		cands = append(cands, q)
	}
	sort.Float64s(cands)
	return cands
}

func phaseScanV13(actS []float64, fps, P, dur float64) float64 {
	nAct := len(actS)
	if nAct == 0 {
		return 0.0
	}
	step := 0.25 / fps
	nPhis := int(math.Ceil(P / step))
	nb := int(dur/P) + 1
	last := float64(nAct - 1)
	best := -1.0
	bphi := 0.0
	for k := 0; k < nPhis; k++ {
		phi := float64(k) * step
		if phi >= P {
			break
		}
		var s float64
		for n := 0; n < nb; n++ {
			x := (phi + float64(n)*P) * fps
			if x < 0.0 || x > last {
				continue
			}
			lo := int(x)
			if lo >= nAct-1 {
				s += actS[nAct-1]
			} else {
				s += actS[lo] + (x-float64(lo))*(actS[lo+1]-actS[lo])
			}
		}
		if s > best {
			best = s
			bphi = phi
		}
	}
	return bphi
}

func solveV0CoreV13(beat []float64, fps float64) Result {
	dur := float64(len(beat)) / fps
	smooth := convolveSame(beat, []float64{0.25, 0.5, 0.25})
	peaks, heights := subFramePeaks(beat, fps, 0.1)
	if len(peaks) < 8 {
		return errorResultV13("too few beat peaks")
	}
	cands := tempoCandidatesV13(beat, fps, 6)
	if len(cands) == 0 {
		return errorResultV13("no tempo candidate")
	}

	var strong []float64
	for i, h := range heights {
		if h > 0.3 {
			strong = append(strong, peaks[i])
		}
	}
	if len(strong) == 0 {
		strong = make([]float64, len(peaks))
		copy(strong, peaks)
	}
	sort.Float64s(strong)

	ones32 := make([]float64, 32)
	for i := range ones32 {
		ones32[i] = 1.0
	}

	hasBest := false
	bestScore := -1.0
	var bestPhi, bestP float64
	var bestGrid, bestN, bestR []float64

	for _, P0 := range cands {
		phi := phaseScanV13(smooth, fps, P0, dur)
		P := P0
		var nfit, rfit []float64

		nb := int(dur/P) + 1
		centres := make([]float64, nb)
		for i := 0; i < nb; i++ {
			centres[i] = phi + float64(i)*P
		}
		cAct := interpSlice(smooth, fps, centres)
		mass := convolveSame(cAct, ones32)
		maxIdx := 0
		for i := 1; i < len(mass) && i < len(centres); i++ {
			if mass[i] > mass[maxIdx] {
				maxIdx = i
			}
		}
		c := centres[maxIdx]
		half := 16.0 * P

		for {
			var nOk, pOk, hOk []float64
			for i, pk := range peaks {
				if math.Abs(pk-c) <= half {
					ni := math.RoundToEven((pk - phi) / P)
					if math.Abs(pk-(phi+ni*P)) < 0.25*P {
						nOk = append(nOk, ni)
						pOk = append(pOk, pk)
						hOk = append(hOk, heights[i])
					}
				}
			}
			if len(nOk) >= 8 {
				phiFit, PFit, rTmp, _ := huberLine(nOk, pOk, hOk, 0.015, 20)
				if !math.IsNaN(PFit) && !math.IsInf(PFit, 0) && PFit > 0.0 {
					phi = phiFit
					P = PFit
					nfit = nOk
					rfit = rTmp
				}
			}
			if half >= dur {
				break
			}
			half *= 2.0
		}

		if math.IsNaN(P) || math.IsInf(P, 0) || P <= 0.0 {
			continue
		}
		n0 := int(math.Ceil(-phi / P))
		n1 := int(math.Floor((dur - phi) / P))
		var grid []float64
		if n1 >= n0 {
			grid = make([]float64, n1-n0+1)
			for i := n0; i <= n1; i++ {
				grid[i-n0] = phi + float64(i)*P
			}
		}
		score := fPeaks(grid, strong, 0.07)
		if !hasBest || score > bestScore {
			hasBest = true
			bestScore = score
			bestPhi = phi
			bestP = P
			bestGrid = grid
			bestN = nfit
			bestR = rfit
		}
	}

	if !hasBest {
		return errorResultV13("no tempo candidate")
	}

	var kept []float64
	for _, tv := range bestGrid {
		if tv >= 0.0 && tv <= dur {
			kept = append(kept, tv)
		}
	}
	if len(kept) == 0 {
		return errorResultV13("no tempo candidate")
	}

	bpm := 60.0 / bestP
	tstat := 0.0
	if len(bestN) > 0 {
		tstat = t4Test(bestN, bestR, 8)
	}
	dynFlag := math.Abs(tstat) > 4.0
	return Result{
		BPM:       &bpm,
		Beats:     kept,
		Downbeats: []float64{},
		Markers:   []Marker{},
		Solver: SolverInfo{
			Version:     "v1.3",
			PhaseS:      bestPhi,
			PeriodS:     bestP,
			PeakF:       bestScore,
			T4TStat:     &tstat,
			DynamicFlag: &dynFlag,
		},
	}
}

// SolveV13 implements BeatGridX Global Grid Solver v1.3 with exact parity to solver/gridsolver_v13.py.
func SolveV13(beat, down []float64, cfg Config, onsetEnv []float64, onsetFPS float64) Result {
	if math.IsNaN(cfg.FPS) || math.IsInf(cfg.FPS, 0) || cfg.FPS <= 0.0 {
		return errorResultV13("invalid fps")
	}
	if cfg.Meter < 2 {
		return errorResultV13("invalid meter")
	}
	if len(beat) == 0 {
		return errorResultV13("empty beat activation")
	}
	if !allFinite(beat) {
		return errorResultV13("non-finite beat activation")
	}
	if len(down) > 0 && !allFinite(down) {
		return errorResultV13("non-finite downbeat activation")
	}
	if len(onsetEnv) > 0 && !allFinite(onsetEnv) {
		return errorResultV13("non-finite onset_env")
	}

	epsTV := cfg.EpsTV
	if epsTV <= 0.0 {
		epsTV = EpsTVDefault
	}
	rhoRidge := cfg.RhoRidge
	if rhoRidge <= 0.0 {
		rhoRidge = RhoRidgeDefault
	}
	gammaSlip := cfg.GammaSlipBars
	if gammaSlip <= 0.0 {
		gammaSlip = GammaSlipBarsDefault
	}
	prior4 := cfg.Prior4
	if prior4 <= 0.0 {
		prior4 = 1.0
	}

	dur := float64(len(beat)) / cfg.FPS
	base := solveV0CoreV13(beat, cfg.FPS)
	if base.Error != nil {
		return base
	}

	phi := base.Solver.PhaseS
	P := base.Solver.PeriodS
	peaks, heights := subFramePeaks(beat, cfg.FPS, 0.1)
	if cfg.PeakMode == "frame" {
		for i, pk := range peaks {
			peaks[i] = math.RoundToEven(pk*cfg.FPS) / cfg.FPS
		}
	}
	if len(onsetEnv) > 0 && !math.IsNaN(onsetFPS) && !math.IsInf(onsetFPS, 0) && onsetFPS > 0.0 {
		sup := Support(peaks, onsetEnv, onsetFPS, 0.025)
		for i := range heights {
			s := sup[i]
			if s < cfg.OnsetFloor {
				s = cfg.OnsetFloor
			}
			heights[i] *= s
		}
	}

	n, p, h, ok := assignSlidingWindows(peaks, heights, phi, P, cfg.FitThr, 32, 16, cfg.AssignTol, cfg.HuberDelta)
	sol := base.Solver
	var tKeep []float64
	var bpmVal float64
	var dynamic bool

	if !ok || len(n) < 32 {
		tKeep = base.Beats
		dynamic = false
		sol.V11Fallback = "fallback_constant_few_peaks"
		sol.V11Dynamic = &dynamic
		zeroInc := 0.0
		sol.V13MMMaxIncrease = &zeroInc
		bpmVal = *base.BPM
	} else {
		c0, c1, _, _ := huberLine(n, p, h, cfg.HuberDelta, 20)
		nMin, nMax := n[0], n[0]
		for _, ni := range n[1:] {
			if ni < nMin {
				nMin = ni
			}
			if ni > nMax {
				nMax = ni
			}
		}

		var knots []float64
		kStep := float64(cfg.KnotStep)
		kLimit := nMax - kStep/2.0
		for ik := 1; ; ik++ {
			kn := nMin + float64(ik)*kStep
			if kn >= kLimit {
				break
			}
			knots = append(knots, kn)
		}

		beta, objHist := TVHuberFitV13(n, p, h, knots, cfg.LamTV, cfg.HuberDelta, 40, epsTV, rhoRidge)
		maxInc := 0.0
		for i := 1; i < len(objHist); i++ {
			if diff := objHist[i] - objHist[i-1]; diff > maxInc {
				maxInc = diff
			}
		}
		if math.IsNaN(maxInc) || math.IsInf(maxInc, 0) || maxInc > 1e-11 {
			return errorResultV13("mm monotonicity violated")
		}

		iMin := int(nMin)
		iMax := int(nMax)
		nAllCount := iMax - iMin + 1
		tSp := evalSplineOnGrid(iMin, iMax, knots, beta)
		dev := make([]float64, nAllCount)
		for i := 0; i < nAllCount; i++ {
			tC := c0 + c1*float64(iMin+i)
			dev[i] = math.Abs(tSp[i]-tC) * 1e3
		}

		validDyn := nAllCount >= 2
		for i := 1; i < nAllCount && validDyn; i++ {
			dt := tSp[i] - tSp[i-1]
			if !(dt > 0.5*c1 && dt < 2.0*c1) {
				validDyn = false
			}
		}
		d95 := percentileLinear(dev, 95.0)
		dynamic = (d95 > cfg.EpsMs) && validDyn

		var tAll []float64
		if dynamic {
			slope0 := tSp[1] - tSp[0]
			slope1 := tSp[nAllCount-1] - tSp[nAllCount-2]
			nPre := int(math.Floor(tSp[0] / slope0))
			for k := nPre; k >= 1; k-- {
				tAll = append(tAll, tSp[0]-float64(k)*slope0)
			}
			tAll = append(tAll, tSp...)
			nPost := int(math.Floor((dur - tSp[nAllCount-1]) / slope1))
			for k := 1; k <= nPost; k++ {
				tAll = append(tAll, tSp[nAllCount-1]+float64(k)*slope1)
			}
		} else {
			k0 := int(math.Ceil(-c0 / c1))
			k1 := int(math.Floor((dur - c0) / c1))
			for k := k0; k <= k1; k++ {
				tAll = append(tAll, c0+c1*float64(k))
			}
		}

		for _, tv := range tAll {
			if tv >= 0.0 && tv <= dur {
				tKeep = append(tKeep, tv)
			}
		}
		if len(tKeep) == 0 {
			return errorResultV13("no tempo candidate")
		}
		for i := 1; i < len(tKeep); i++ {
			if !(tKeep[i] > tKeep[i-1]) {
				return errorResultV13("non-monotone grid")
			}
		}

		if len(tKeep) > 2 {
			diffs := make([]float64, len(tKeep)-1)
			for i := 1; i < len(tKeep); i++ {
				diffs[i-1] = tKeep[i] - tKeep[i-1]
			}
			bpmVal = 60.0 / median(diffs)
		} else {
			bpmVal = *base.BPM
		}

		nAssigned := len(n)
		epsMs := cfg.EpsMs
		sol.V11D95Ms = &d95
		sol.V11Dynamic = &dynamic
		sol.V11EpsMs = &epsMs
		sol.V11NAssigned = &nAssigned
		sol.V11ConstPhaseS = &c0
		sol.V11ConstPeriodS = &c1
		sol.V11DynValid = &validDyn
		sol.V13MMMaxIncrease = &maxInc
	}

	out := Result{
		BPM:       &bpmVal,
		Beats:     tKeep,
		Downbeats: []float64{},
		Markers:   []Marker{},
		Solver:    sol,
	}

	L := len(tKeep)
	if len(down) == 0 || L < 4 {
		abstain := true
		reason := "missing_downbeat_activation"
		zeroSlips := 0
		zeroBoundary := 0
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = &reason
		out.Solver.DownbeatsMeter = []float64{}
		out.Solver.BarPhaseSlips = &zeroSlips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &zeroBoundary
		out.Solver.BarPhaseSegments = []BarPhaseSegment{}
		return out
	}

	dv := interpSlice(down, cfg.FPS, tKeep)
	var sumD float64
	for _, v := range dv {
		sumD += v
	}
	meanD := sumD / float64(L)
	var sumSq float64
	for _, v := range dv {
		d := v - meanD
		sumSq += d * d
	}
	stdD := math.Sqrt(sumSq / float64(L))

	if stdD <= 1e-12 {
		mScores := make(map[int]float64, len(candidateMeters))
		for _, M := range candidateMeters {
			mScores[M] = 0.0
		}
		abstain := true
		reason := "flat_downbeat_activation"
		zeroSlips := 0
		zeroBoundary := 0
		out.Solver.MeterScores = mScores
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = &reason
		out.Solver.DownbeatsMeter = []float64{}
		out.Solver.BarPhaseSlips = &zeroSlips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &zeroBoundary
		out.Solver.BarPhaseSegments = []BarPhaseSegment{}
		return out
	}

	sel := SelectMeterV13(dv, prior4, dynamic, gammaSlip)
	sc := sel.RawScores
	vitCache := sel.vitCache
	out.Solver.MeterScores = sel.AdjScores

	maxRaw := -2.0
	for _, M := range candidateMeters {
		rM := sc[M].Corr
		if vr, ok := vitCache[M]; dynamic && ok && vr.slips > 0 && vr.score > rM {
			rM = vr.score
		}
		if rM > maxRaw {
			maxRaw = rM
		}
	}
	if maxRaw <= TieEps {
		abstain := true
		reason := "flat_downbeat_activation"
		zeroSlips := 0
		zeroBoundary := 0
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = &reason
		out.Solver.DownbeatsMeter = []float64{}
		out.Solver.BarPhaseSlips = &zeroSlips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &zeroBoundary
		out.Solver.BarPhaseSegments = []BarPhaseSegment{}
		return out
	}

	if sel.BarAbstain {
		mBest := sel.MeterHat
		var states []int
		var slips int
		if vr, ok := vitCache[mBest]; dynamic && ok {
			states = vr.states
			slips = vr.slips
		} else {
			states = make([]int, L)
			kM := sc[mBest].BestK
			for i := range states {
				states[i] = kM
			}
			slips = 0
		}
		boundaryUnid := 0
		if dynamic {
			boundaryUnid = int(math.Ceil(gammaSlip * float64(mBest)))
			if boundaryUnid > L {
				boundaryUnid = L
			}
		}
		dbMeter := []float64{}
		for i, tv := range tKeep {
			if i%mBest == states[i] {
				dbMeter = append(dbMeter, tv)
			}
		}
		abstain := true
		reason := "non_4_4_meter"
		mh := mBest
		out.Solver.MeterHat = &mh
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = &reason
		out.Solver.DownbeatsMeter = dbMeter
		out.Solver.BarPhaseSlips = &slips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &boundaryUnid
		out.Solver.BarPhaseSegments = segmentsFromStates(states, tKeep)
		out.Downbeats = []float64{}
		out.Markers = []Marker{}
	} else {
		s4 := sc[4].Means
		k4 := sc[4].BestK
		srt := make([]float64, 4)
		copy(srt, s4)
		sort.Slice(srt, func(i, j int) bool { return srt[i] > srt[j] })
		margin := srt[0] - srt[1]
		denom := s4[k4]
		if denom < 1e-9 {
			denom = 1e-9
		}
		halfRatio := s4[(k4+2)%4] / denom

		var states []int
		var slips int
		if vr, ok := vitCache[4]; dynamic && ok {
			states = vr.states
			slips = vr.slips
		} else {
			states = make([]int, L)
			for i := range states {
				states[i] = k4
			}
			slips = 0
		}
		boundaryUnid := 0
		if dynamic {
			boundaryUnid = int(math.Ceil(gammaSlip * 4.0))
			if boundaryUnid > L {
				boundaryUnid = L
			}
		}
		dbs := []float64{}
		firstIdx := -1
		for i, tv := range tKeep {
			if i%4 == states[i] {
				if firstIdx < 0 {
					firstIdx = i
				}
				dbs = append(dbs, tv)
			}
		}
		dbMeter := make([]float64, len(dbs))
		copy(dbMeter, dbs)

		abstain := false
		mh := 4
		out.Solver.MeterHat = &mh
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = nil
		out.Solver.BarPosMeans = s4
		out.Solver.BarMargin = &margin
		out.Solver.BarHalfBarRatio = &halfRatio
		out.Solver.DownbeatsMeter = dbMeter
		out.Solver.BarPhaseSlips = &slips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &boundaryUnid
		out.Solver.BarPhaseSegments = segmentsFromStates(states, tKeep)
		out.Downbeats = dbs
		if !dynamic && firstIdx >= 0 {
			out.Markers = []Marker{
				{T: tKeep[firstIdx], Beat: 0},
				{T: tKeep[L-1], Beat: L - 1 - firstIdx},
			}
		} else {
			out.Markers = []Marker{}
		}
	}

	return out
}

// ValidateV13Contract checks every schema & abstention invariant in solver/CONTRACT_V13.md.
// Returns a slice of violation strings (empty == valid).
func ValidateV13Contract(res Result, dur float64) []string {
	var errs []string
	if res.Beats == nil || res.Downbeats == nil || res.Markers == nil {
		errs = append(errs, "beats/downbeats/markers must be non-nil slices")
		return errs
	}
	if res.Error != nil {
		if res.BPM != nil {
			errs = append(errs, "error result must have BPM=nil")
		}
		if len(res.Beats) != 0 || len(res.Downbeats) != 0 || len(res.Markers) != 0 {
			errs = append(errs, "error result must have empty beats/downbeats/markers")
		}
		sol := res.Solver
		if sol.Version != "v1.3" || sol.T4TStat != nil || sol.DynamicFlag != nil ||
			sol.BarAbstain != nil || sol.MeterHat != nil || sol.BarPhaseSlips != nil ||
			sol.BarPhaseBoundaryUnidentifiableBeats != nil {
			errs = append(errs, "error result solver must contain only version='v1.3'")
		}
		return errs
	}

	if res.BPM == nil || math.IsNaN(*res.BPM) || math.IsInf(*res.BPM, 0) || *res.BPM <= 0.0 {
		errs = append(errs, "invalid BPM on non-error result")
	}
	if len(res.Beats) == 0 {
		errs = append(errs, "non-error result has empty beats")
	}
	for i := 1; i < len(res.Beats); i++ {
		if !(res.Beats[i] > res.Beats[i-1]) {
			errs = append(errs, fmt.Sprintf("non-monotone beats at %d", i))
			break
		}
	}
	if dur > 0.0 && len(res.Beats) > 0 {
		if res.Beats[0] < -1e-12 || res.Beats[len(res.Beats)-1] > dur+1e-12 {
			errs = append(errs, "beats outside [0, dur]")
		}
	}

	sol := res.Solver
	if sol.BarAbstain == nil {
		errs = append(errs, "solver.BarAbstain must be set")
		return errs
	}
	abstain := *sol.BarAbstain
	dynamic := sol.V11Dynamic != nil && *sol.V11Dynamic
	if sol.BarPhaseSlips == nil || *sol.BarPhaseSlips < 0 {
		errs = append(errs, "solver.BarPhaseSlips must be non-negative")
	}
	if sol.BarPhaseBoundaryUnidentifiableBeats == nil || *sol.BarPhaseBoundaryUnidentifiableBeats < 0 || *sol.BarPhaseBoundaryUnidentifiableBeats > len(res.Beats) {
		errs = append(errs, "solver.BarPhaseBoundaryUnidentifiableBeats must be in [0, len(beats)]")
	} else if (!dynamic || sol.MeterHat == nil) && *sol.BarPhaseBoundaryUnidentifiableBeats != 0 {
		errs = append(errs, "BarPhaseBoundaryUnidentifiableBeats must be 0 when constant or MeterHat is nil")
	} else if dynamic && sol.MeterHat != nil && len(res.Beats) > 0 && *sol.BarPhaseBoundaryUnidentifiableBeats == 0 {
		errs = append(errs, "BarPhaseBoundaryUnidentifiableBeats must be > 0 on dynamic tracks with MeterHat")
	}
	if sol.DownbeatsMeter == nil {
		errs = append(errs, "solver.DownbeatsMeter must be non-nil")
	}
	if sol.BarPhaseSegments == nil {
		errs = append(errs, "solver.BarPhaseSegments must be non-nil")
	}

	beatSet := make(map[float64]struct{}, len(res.Beats))
	for _, b := range res.Beats {
		beatSet[b] = struct{}{}
	}

	if abstain {
		if sol.BarAbstainReason == nil {
			errs = append(errs, "bar_abstain=true requires bar_abstain_reason")
		} else {
			r := *sol.BarAbstainReason
			if r != "missing_downbeat_activation" && r != "flat_downbeat_activation" && r != "non_4_4_meter" {
				errs = append(errs, fmt.Sprintf("invalid bar_abstain_reason: %s", r))
			}
			if r == "non_4_4_meter" {
				if sol.MeterHat == nil || (*sol.MeterHat != 3 && *sol.MeterHat != 5 && *sol.MeterHat != 6 && *sol.MeterHat != 7) {
					errs = append(errs, "non_4_4_meter requires meter_hat in {3,5,6,7}")
				}
				for i := 1; i < len(sol.DownbeatsMeter); i++ {
					if !(sol.DownbeatsMeter[i] > sol.DownbeatsMeter[i-1]) {
						errs = append(errs, "downbeats_meter not strictly increasing")
						break
					}
				}
				for _, x := range sol.DownbeatsMeter {
					if _, ok := beatSet[x]; !ok {
						errs = append(errs, "downbeats_meter not subset of beats")
						break
					}
				}
			} else {
				if sol.MeterHat != nil {
					errs = append(errs, "missing/flat downbeat must have meter_hat=nil")
				}
				if len(sol.DownbeatsMeter) != 0 {
					errs = append(errs, "missing/flat downbeat must have empty downbeats_meter")
				}
				if len(sol.BarPhaseSegments) != 0 {
					errs = append(errs, "missing/flat downbeat must have empty bar_phase_segments")
				}
			}
		}
		if len(res.Downbeats) != 0 {
			errs = append(errs, "downbeats must be empty when bar_abstain=true")
		}
		if len(res.Markers) != 0 {
			errs = append(errs, "markers must be empty when bar_abstain=true")
		}
	} else {
		if sol.BarAbstainReason != nil {
			errs = append(errs, "bar_abstain=false must have bar_abstain_reason=nil")
		}
		if sol.MeterHat == nil || *sol.MeterHat != 4 {
			errs = append(errs, "bar_abstain=false requires meter_hat=4")
		}
		for i := 1; i < len(res.Downbeats); i++ {
			if !(res.Downbeats[i] > res.Downbeats[i-1]) {
				errs = append(errs, "downbeats not strictly increasing")
				break
			}
		}
		for _, x := range res.Downbeats {
			if _, ok := beatSet[x]; !ok {
				errs = append(errs, "downbeats not subset of beats")
				break
			}
		}
		if len(sol.DownbeatsMeter) != len(res.Downbeats) {
			errs = append(errs, "downbeats_meter must equal downbeats when bar_abstain=false")
		} else {
			for i := range res.Downbeats {
				if sol.DownbeatsMeter[i] != res.Downbeats[i] {
					errs = append(errs, "downbeats_meter value mismatch")
					break
				}
			}
		}
		if !dynamic {
			if sol.BarPhaseSlips != nil && *sol.BarPhaseSlips != 0 {
				errs = append(errs, "constant track must have bar_phase_slips == 0")
			}
			if len(res.Downbeats) > 0 {
				if len(res.Markers) != 2 {
					errs = append(errs, "constant 4/4 must have 2 markers")
				} else {
					if res.Markers[0].Beat != 0 || res.Markers[0].T != res.Downbeats[0] {
						errs = append(errs, "marker[0] must anchor downbeats[0] at beat 0")
					}
					if res.Markers[1].T != res.Beats[len(res.Beats)-1] {
						errs = append(errs, "marker[1] must anchor last beat")
					}
				}
			}
		} else if len(res.Markers) != 0 {
			errs = append(errs, "dynamic track must have empty markers")
		}
	}

	if len(sol.BarPhaseSegments) > 0 {
		segs := sol.BarPhaseSegments
		if sol.BarPhaseSlips != nil && len(segs) != *sol.BarPhaseSlips+1 {
			errs = append(errs, "len(bar_phase_segments) != bar_phase_slips + 1")
		}
		if segs[0].StartBeat != 0 || segs[len(segs)-1].EndBeat != len(res.Beats)-1 {
			errs = append(errs, "bar_phase_segments do not span [0, len(beats)-1]")
		}
		for i, s := range segs {
			if s.StartBeat < 0 || s.StartBeat > s.EndBeat || s.EndBeat >= len(res.Beats) {
				errs = append(errs, "segment bounds invalid")
				break
			}
			if sol.MeterHat != nil && (s.Phase < 0 || s.Phase >= *sol.MeterHat) {
				errs = append(errs, "segment phase out of range")
				break
			}
			if s.StartT != res.Beats[s.StartBeat] || s.EndT != res.Beats[s.EndBeat] {
				errs = append(errs, "segment timestamp mismatch")
				break
			}
			if i > 0 {
				if s.StartBeat != segs[i-1].EndBeat+1 {
					errs = append(errs, "segments not contiguous")
					break
				}
				if s.Phase == segs[i-1].Phase {
					errs = append(errs, "adjacent segments have same phase")
					break
				}
			}
		}
	}

	return errs
}
