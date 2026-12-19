package bgxsolver

import (
	"math"
	"sort"
)

func modPos(x, m int) int {
	r := x % m
	if r < 0 {
		r += m
	}
	return r
}

// quickselectFloat64 partitions a in-place so that a[k] holds the k-th smallest element
// (and all elements before k are <= a[k], all after are >= a[k]). Average O(n).
func quickselectFloat64(a []float64, k int) float64 {
	lo, hi := 0, len(a)-1
	for lo < hi {
		mid := lo + (hi-lo)>>1
		if a[mid] < a[lo] {
			a[lo], a[mid] = a[mid], a[lo]
		}
		if a[hi] < a[lo] {
			a[lo], a[hi] = a[hi], a[lo]
		}
		if a[mid] < a[hi] {
			a[mid], a[hi] = a[hi], a[mid]
		}
		pivot := a[hi]
		lt, i, gt := lo, lo, hi
		for i <= gt {
			v := a[i]
			if v < pivot {
				a[lt], a[i] = v, a[lt]
				lt++
				i++
			} else if v > pivot {
				a[i], a[gt] = a[gt], v
				gt--
			} else {
				i++
			}
		}
		if k < lt {
			hi = lt - 1
		} else if k > gt {
			lo = gt + 1
		} else {
			return a[k]
		}
	}
	return a[lo]
}

func percentileLinear(vals []float64, q float64) float64 {
	n := len(vals)
	if n == 0 {
		return 0.0
	}
	if n == 1 {
		return vals[0]
	}
	cp := make([]float64, n)
	copy(cp, vals)
	for _, v := range cp {
		if math.IsNaN(v) {
			sort.Float64s(cp)
			pos := (q / 100.0) * float64(n-1)
			if pos <= 0 {
				return cp[0]
			}
			if pos >= float64(n-1) {
				return cp[n-1]
			}
			lo := int(math.Floor(pos))
			hi := int(math.Ceil(pos))
			frac := pos - float64(lo)
			return cp[lo] + frac*(cp[hi]-cp[lo])
		}
	}
	pos := (q / 100.0) * float64(n-1)
	if pos <= 0 {
		return quickselectFloat64(cp, 0)
	}
	if pos >= float64(n-1) {
		return quickselectFloat64(cp, n-1)
	}
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	vLo := quickselectFloat64(cp, lo)
	if hi == lo {
		return vLo
	}
	vHi := cp[hi]
	for i := hi + 1; i < n; i++ {
		if cp[i] < vHi {
			vHi = cp[i]
		}
	}
	frac := pos - float64(lo)
	return vLo + frac*(vHi-vLo)
}

func median(vals []float64) float64 {
	n := len(vals)
	if n == 0 {
		return 0.0
	}
	if n == 1 {
		return vals[0]
	}
	cp := make([]float64, n)
	copy(cp, vals)
	mid := n / 2
	if n <= 64 {
		sort.Float64s(cp)
		if n%2 == 1 {
			return cp[mid]
		}
		return 0.5 * (cp[mid-1] + cp[mid])
	}
	for _, v := range cp {
		if math.IsNaN(v) {
			sort.Float64s(cp)
			if n%2 == 1 {
				return cp[mid]
			}
			return 0.5 * (cp[mid-1] + cp[mid])
		}
	}
	vMid := quickselectFloat64(cp, mid)
	if n%2 == 1 {
		return vMid
	}
	vPrev := cp[0]
	for i := 1; i < mid; i++ {
		if cp[i] > vPrev {
			vPrev = cp[i]
		}
	}
	return 0.5 * (vPrev + vMid)
}

// interpLinear evaluates linear interpolation of act (indexed 0..len(act)-1) at x = t*fps,
// returning 0 outside [0, len(act)-1] (matching numpy.interp(..., left=0.0, right=0.0)).
func interpScalar(act []float64, fps, t float64) float64 {
	n := len(act)
	if n == 0 {
		return 0.0
	}
	x := t * fps
	if x < 0.0 || x > float64(n-1) {
		return 0.0
	}
	lo := int(x)
	if lo >= n-1 {
		return act[n-1]
	}
	frac := x - float64(lo)
	return act[lo] + frac*(act[lo+1]-act[lo])
}

func interpSlice(act []float64, fps float64, ts []float64) []float64 {
	out := make([]float64, len(ts))
	for i, t := range ts {
		out[i] = interpScalar(act, fps, t)
	}
	return out
}

// Support implements solver/onset.py:support(peaks_s, env, env_fps, win_s=0.025).
func Support(peaksSec []float64, env []float64, envFPS float64, winSec float64) []float64 {
	out := make([]float64, len(peaksSec))
	if len(env) == 0 || len(peaksSec) == 0 {
		return out
	}
	ref := percentileLinear(env, 95.0) + 1e-12
	w := int(math.RoundToEven(winSec * envFPS))
	nEnv := len(env)
	for i, p := range peaksSec {
		c := int(math.RoundToEven(p * envFPS))
		a := c - w
		if a < 0 {
			a = 0
		}
		b := c + w + 1
		if b > nEnv {
			b = nEnv
		}
		if b > a {
			mx := env[a]
			for j := a + 1; j < b; j++ {
				if env[j] > mx {
					mx = env[j]
				}
			}
			v := mx / ref
			if v < 0.0 {
				v = 0.0
			} else if v > 1.0 {
				v = 1.0
			}
			out[i] = v
		}
	}
	return out
}

// solveSPD solves A*x = b for symmetric positive-definite m×m matrix A (row-major) via Cholesky,
// falling back to Gaussian elimination with partial pivoting if needed.
func solveSPD(A []float64, b []float64, m int) []float64 {
	L := make([]float64, m*m)
	ok := true
	for i := 0; i < m; i++ {
		for j := 0; j <= i; j++ {
			sum := A[i*m+j]
			for k := 0; k < j; k++ {
				sum -= L[i*m+k] * L[j*m+k]
			}
			if i == j {
				if sum <= 0.0 || math.IsNaN(sum) {
					ok = false
					break
				}
				L[i*m+j] = math.Sqrt(sum)
			} else {
				L[i*m+j] = sum / L[j*m+j]
			}
		}
		if !ok {
			break
		}
	}
	if ok {
		y := make([]float64, m)
		for i := 0; i < m; i++ {
			sum := b[i]
			for k := 0; k < i; k++ {
				sum -= L[i*m+k] * y[k]
			}
			y[i] = sum / L[i*m+i]
		}
		x := make([]float64, m)
		for i := m - 1; i >= 0; i-- {
			sum := y[i]
			for k := i + 1; k < m; k++ {
				sum -= L[k*m+i] * x[k]
			}
			x[i] = sum / L[i*m+i]
		}
		return x
	}
	return solveLinearGE(A, b, m)
}

// solveLinearGE solves A*x = b via Gaussian elimination with partial pivoting.
func solveLinearGE(A []float64, b []float64, m int) []float64 {
	M := make([]float64, m*m)
	copy(M, A)
	rhs := make([]float64, m)
	copy(rhs, b)

	for col := 0; col < m; col++ {
		piv := col
		maxVal := math.Abs(M[col*m+col])
		for row := col + 1; row < m; row++ {
			v := math.Abs(M[row*m+col])
			if v > maxVal {
				maxVal = v
				piv = row
			}
		}
		if piv != col {
			for k := col; k < m; k++ {
				M[col*m+k], M[piv*m+k] = M[piv*m+k], M[col*m+k]
			}
			rhs[col], rhs[piv] = rhs[piv], rhs[col]
		}
		diag := M[col*m+col]
		if math.Abs(diag) < 1e-18 {
			continue
		}
		invDiag := 1.0 / diag
		for row := col + 1; row < m; row++ {
			f := M[row*m+col] * invDiag
			if f == 0 {
				continue
			}
			M[row*m+col] = 0
			for k := col + 1; k < m; k++ {
				M[row*m+k] -= f * M[col*m+k]
			}
			rhs[row] -= f * rhs[col]
		}
	}
	x := make([]float64, m)
	for i := m - 1; i >= 0; i-- {
		sum := rhs[i]
		for k := i + 1; k < m; k++ {
			sum -= M[i*m+k] * x[k]
		}
		diag := M[i*m+i]
		if math.Abs(diag) < 1e-18 {
			x[i] = 0
		} else {
			x[i] = sum / diag
		}
	}
	return x
}

// pinvSym3 computes the Moore-Penrose pseudoinverse of a 3×3 symmetric matrix via Jacobi eigendecomposition.
func pinvSym3(A [3][3]float64) [3][3]float64 {
	D := A
	V := [3][3]float64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	for iter := 0; iter < 50; iter++ {
		// Find largest off-diagonal element
		p, q := 0, 1
		mx := math.Abs(D[0][1])
		if v := math.Abs(D[0][2]); v > mx {
			p, q, mx = 0, 2, v
		}
		if v := math.Abs(D[1][2]); v > mx {
			p, q, mx = 1, 2, v
		}
		if mx < 1e-15 {
			break
		}
		app, aqq, apq := D[p][p], D[q][q], D[p][q]
		tau := (aqq - app) / (2.0 * apq)
		var t float64
		if tau >= 0 {
			t = 1.0 / (tau + math.Sqrt(1.0+tau*tau))
		} else {
			t = -1.0 / (-tau + math.Sqrt(1.0+tau*tau))
		}
		c := 1.0 / math.Sqrt(1.0+t*t)
		s := t * c

		D[p][p] = app - t*apq
		D[q][q] = aqq + t*apq
		D[p][q] = 0
		D[q][p] = 0
		for r := 0; r < 3; r++ {
			if r != p && r != q {
				arp, arq := D[r][p], D[r][q]
				D[r][p] = c*arp - s*arq
				D[p][r] = D[r][p]
				D[r][q] = s*arp + c*arq
				D[q][r] = D[r][q]
			}
		}
		for r := 0; r < 3; r++ {
			vrp, vrq := V[r][p], V[r][q]
			V[r][p] = c*vrp - s*vrq
			V[r][q] = s*vrp + c*vrq
		}
	}
	maxEig := math.Max(math.Abs(D[0][0]), math.Max(math.Abs(D[1][1]), math.Abs(D[2][2])))
	tol := 1e-15 * 3.0 * maxEig
	var inv [3][3]float64
	for k := 0; k < 3; k++ {
		if math.Abs(D[k][k]) > tol {
			iv := 1.0 / D[k][k]
			for i := 0; i < 3; i++ {
				for j := 0; j < 3; j++ {
					inv[i][j] += iv * V[i][k] * V[j][k]
				}
			}
		}
	}
	return inv
}

// solveLstsqQR solves min ||X*beta - y||_2 for n×m matrix X (row-major) via Householder QR,
// falling back to lightly damped normal equations if rank-deficient.
func solveLstsqQR(X []float64, y []float64, n, m int) []float64 {
	if n < m {
		// Underdetermined: solve (X^T X + 1e-12 I) beta = X^T y
		return solveNormalEq(X, y, n, m, 1e-12)
	}
	R := make([]float64, n*m)
	copy(R, X)
	qty := make([]float64, n)
	copy(qty, y)

	for k := 0; k < m; k++ {
		var norm2 float64
		for i := k; i < n; i++ {
			v := R[i*m+k]
			norm2 += v * v
		}
		norm := math.Sqrt(norm2)
		if norm < 1e-14 {
			continue
		}
		alpha := norm
		if R[k*m+k] > 0 {
			alpha = -norm
		}
		v0 := R[k*m+k] - alpha
		vNorm2 := norm2 - R[k*m+k]*R[k*m+k] + v0*v0
		if vNorm2 < 1e-30 {
			continue
		}
		invBeta := 2.0 / vNorm2
		R[k*m+k] = alpha
		// Store Householder vector implicitly: v[k]=v0, v[i]=R[i*m+k] for i>k
		for j := k + 1; j < m; j++ {
			dot := v0 * R[k*m+j]
			for i := k + 1; i < n; i++ {
				dot += R[i*m+k] * R[i*m+j]
			}
			s := invBeta * dot
			R[k*m+j] -= s * v0
			for i := k + 1; i < n; i++ {
				R[i*m+j] -= s * R[i*m+k]
			}
		}
		dotY := v0 * qty[k]
		for i := k + 1; i < n; i++ {
			dotY += R[i*m+k] * qty[i]
		}
		sY := invBeta * dotY
		qty[k] -= sY * v0
		for i := k + 1; i < n; i++ {
			qty[i] -= sY * R[i*m+k]
		}
	}

	// Check diagonal condition
	maxDiag := 0.0
	for k := 0; k < m; k++ {
		if d := math.Abs(R[k*m+k]); d > maxDiag {
			maxDiag = d
		}
	}
	if maxDiag == 0 {
		return make([]float64, m)
	}
	for k := 0; k < m; k++ {
		if math.Abs(R[k*m+k]) < 1e-12*maxDiag {
			return solveNormalEq(X, y, n, m, 1e-10)
		}
	}

	beta := make([]float64, m)
	for i := m - 1; i >= 0; i-- {
		sum := qty[i]
		for j := i + 1; j < m; j++ {
			sum -= R[i*m+j] * beta[j]
		}
		beta[i] = sum / R[i*m+i]
	}
	return beta
}

func solveNormalEq(X []float64, y []float64, n, m int, ridge float64) []float64 {
	A := make([]float64, m*m)
	rhs := make([]float64, m)
	for i := 0; i < n; i++ {
		row := X[i*m : (i+1)*m]
		yi := y[i]
		for j := 0; j < m; j++ {
			rj := row[j]
			rhs[j] += rj * yi
			for k := j; k < m; k++ {
				A[j*m+k] += rj * row[k]
			}
		}
	}
	for j := 0; j < m; j++ {
		A[j*m+j] += ridge
		for k := 0; k < j; k++ {
			A[j*m+k] = A[k*m+j]
		}
	}
	return solveSPD(A, rhs, m)
}
