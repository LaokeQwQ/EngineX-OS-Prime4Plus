package bgxmodel

import (
	"fmt"
	"math"
)

const invSqrt2 = 0.70710678118654752440084436210484903928483593768847 // 1 / sqrt(2)

// gelu32 computes the Gaussian Error Linear Unit matching PyTorch F.gelu(approximate='none')
// within <= 5e-7 max abs error using an interpolated float32 LUT.
func gelu32(x float32) float32 {
	initActLUTs()
	return fastGelu32(x)
}

// sigmoid32 computes 1 / (1 + exp(-x)) within <= 3e-7 max abs error using an interpolated LUT.
func sigmoid32(x float32) float32 {
	initActLUTs()
	return fastSigmoid32(x)
}

// Sigmoid64 computes 1 / (1 + exp(-x)) in float64.
func Sigmoid64(x float64) float64 {
	if x >= 0 {
		return 1.0 / (1.0 + math.Exp(-x))
	}
	ex := math.Exp(x)
	return ex / (1.0 + ex)
}

// dotF32 computes the dot product of two equal-length float32 slices with float32 accumulation.
func dotF32(a, b []float32) float32 {
	var sum float32
	n := len(a)
	i := 0
	for ; i+3 < n; i += 4 {
		sum += a[i]*b[i] + a[i+1]*b[i+1] + a[i+2]*b[i+2] + a[i+3]*b[i+3]
	}
	for ; i < n; i++ {
		sum += a[i] * b[i]
	}
	return sum
}

// dotI8F32 computes sum_i float32(w[i]) * x[i] (caller multiplies by per-channel scale).
func dotI8F32(w []int8, x []float32) float32 {
	var sum float32
	n := len(w)
	i := 0
	for ; i+3 < n; i += 4 {
		sum += float32(w[i])*x[i] + float32(w[i+1])*x[i+1] + float32(w[i+2])*x[i+2] + float32(w[i+3])*x[i+3]
	}
	for ; i < n; i++ {
		sum += float32(w[i]) * x[i]
	}
	return sum
}

// linearWeight stores a 2D weight matrix [outC, inC] in either FP32 or per-channel INT8 form.
type linearWeight struct {
	outC   int
	inC    int
	isInt8 bool
	f32    []float32
	i8     []int8
	scales []float32
	bias   []float32
}

func validateShape(name string, t *Tensor, wantShape []int) (int, error) {
	if t == nil {
		return 0, fmt.Errorf("model: tensor %q is nil", name)
	}
	if len(t.Shape) != len(wantShape) {
		return 0, fmt.Errorf("model: tensor %q rank mismatch: got %v, want %v", name, t.Shape, wantShape)
	}
	numel := 1
	for i, d := range wantShape {
		if d <= 0 || t.Shape[i] != d {
			return 0, fmt.Errorf("model: tensor %q shape mismatch: got %v, want %v", name, t.Shape, wantShape)
		}
		numel *= d
	}
	return numel, nil
}

func validateFP32Tensor(name string, t *Tensor, wantShape ...int) error {
	numel, err := validateShape(name, t, wantShape)
	if err != nil {
		return err
	}
	if t.DType != DTypeFP32 {
		return fmt.Errorf("model: tensor %q dtype mismatch: got %d, want FP32 (%d)", name, t.DType, DTypeFP32)
	}
	if len(t.F32) != numel {
		return fmt.Errorf("model: tensor %q fp32 length mismatch: got %d, want %d", name, len(t.F32), numel)
	}
	for i, v := range t.F32 {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("model: tensor %q has non-finite value at %d", name, i)
		}
	}
	return nil
}

func validateWeightTensor(name string, t *Tensor, wantShape ...int) error {
	numel, err := validateShape(name, t, wantShape)
	if err != nil {
		return err
	}
	switch t.DType {
	case DTypeFP32:
		if len(t.F32) != numel {
			return fmt.Errorf("model: tensor %q fp32 length mismatch: got %d, want %d", name, len(t.F32), numel)
		}
		for i, v := range t.F32 {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return fmt.Errorf("model: tensor %q has non-finite value at %d", name, i)
			}
		}
	case DTypeInt8PerChan:
		oc := wantShape[0]
		if len(t.I8) != numel {
			return fmt.Errorf("model: tensor %q int8 length mismatch: got %d, want %d", name, len(t.I8), numel)
		}
		if len(t.Scales) != oc {
			return fmt.Errorf("model: tensor %q int8 scales length mismatch: got %d, want %d", name, len(t.Scales), oc)
		}
		const maxInt8Scale = math.MaxFloat32 / 128.0
		for c, sc := range t.Scales {
			if !(sc > 0) || math.IsInf(float64(sc), 0) || sc > maxInt8Scale {
				return fmt.Errorf("model: tensor %q invalid int8 scale %v at channel %d", name, sc, c)
			}
		}
	default:
		return fmt.Errorf("model: tensor %q unsupported dtype %d", name, t.DType)
	}
	return nil
}

func makeLinearWeightChecked(prefix string, w *Tensor, b *Tensor, wantOutC, wantInC int) (linearWeight, error) {
	if err := validateWeightTensor(prefix+".weight", w, wantOutC, wantInC); err != nil {
		return linearWeight{}, err
	}
	if err := validateFP32Tensor(prefix+".bias", b, wantOutC); err != nil {
		return linearWeight{}, err
	}
	lw := linearWeight{
		outC:   wantOutC,
		inC:    wantInC,
		isInt8: w.DType == DTypeInt8PerChan,
		bias:   b.F32,
	}
	if lw.isInt8 {
		lw.i8 = w.I8
		lw.scales = w.Scales
	} else {
		lw.f32 = w.F32
	}
	return lw, nil
}
