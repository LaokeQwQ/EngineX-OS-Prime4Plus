package beatgrid

import (
	"math"
	"sync"
)

const (
	geluLUTMin     = -8.0
	geluLUTMax     = 8.0
	geluLUTSteps   = 8192
	geluLUTInvStep = float32(geluLUTSteps) / (geluLUTMax - geluLUTMin) // 512.0

	sigLUTMin     = -16.0
	sigLUTMax     = 16.0
	sigLUTSteps   = 8192
	sigLUTInvStep = float32(sigLUTSteps) / (sigLUTMax - sigLUTMin) // 256.0

	eluLUTMin     = -16.0
	eluLUTMax     = 0.0
	eluLUTSteps   = 8192
	eluLUTInvStep = float32(eluLUTSteps) / (eluLUTMax - eluLUTMin) // 512.0

	invSqrt2 = 0.70710678118654752440084436210484903928483593768847
)

var (
	actLUTOnce sync.Once
	geluLUT    [geluLUTSteps + 1]float32
	sigLUT     [sigLUTSteps + 1]float32
	eluLUT     [eluLUTSteps + 1]float32
)

func initActLUTs() {
	actLUTOnce.Do(func() {
		for i := 0; i <= geluLUTSteps; i++ {
			x := geluLUTMin + (geluLUTMax-geluLUTMin)*float64(i)/float64(geluLUTSteps)
			geluLUT[i] = float32(0.5 * x * (1.0 + math.Erf(x*invSqrt2)))
		}
		for i := 0; i <= sigLUTSteps; i++ {
			x := sigLUTMin + (sigLUTMax-sigLUTMin)*float64(i)/float64(sigLUTSteps)
			sigLUT[i] = float32(1.0 / (1.0 + math.Exp(-x)))
		}
		for i := 0; i <= eluLUTSteps; i++ {
			x := eluLUTMin + (eluLUTMax-eluLUTMin)*float64(i)/float64(eluLUTSteps)
			eluLUT[i] = float32(math.Expm1(x))
		}
	})
}

// fastGelu32 evaluates exact PyTorch F.gelu(approximate="none") within <= 5e-7 max abs error.
// Callers must invoke initActLUTs() once before use.
func fastGelu32(x float32) float32 {
	if x <= geluLUTMin {
		return 0
	}
	if x >= geluLUTMax {
		return x
	}
	if x != x {
		return x
	}
	u := (x - geluLUTMin) * geluLUTInvStep
	i := int(u)
	if i >= geluLUTSteps {
		return geluLUT[geluLUTSteps]
	}
	f := u - float32(i)
	a := geluLUT[i]
	return a + f*(geluLUT[i+1]-a)
}

// fastSigmoid32 evaluates 1/(1+exp(-x)) within <= 3e-7 max abs error.
// Callers must invoke initActLUTs() once before use.
func fastSigmoid32(x float32) float32 {
	if x <= sigLUTMin {
		return 0
	}
	if x >= sigLUTMax {
		return 1
	}
	if x != x {
		return x
	}
	u := (x - sigLUTMin) * sigLUTInvStep
	i := int(u)
	if i >= sigLUTSteps {
		return sigLUT[sigLUTSteps]
	}
	f := u - float32(i)
	a := sigLUT[i]
	return a + f*(sigLUT[i+1]-a)
}

// fastElu32 evaluates ELU(x) within <= 5e-7 max abs error.
// Callers must invoke initActLUTs() once before use.
func fastElu32(x float32) float32 {
	if x >= 0 {
		return x
	}
	if x <= eluLUTMin {
		return -1
	}
	if x != x {
		return x
	}
	u := (x - eluLUTMin) * eluLUTInvStep
	i := int(u)
	if i >= eluLUTSteps {
		return eluLUT[eluLUTSteps]
	}
	f := u - float32(i)
	a := eluLUT[i]
	return a + f*(eluLUT[i+1]-a)
}
