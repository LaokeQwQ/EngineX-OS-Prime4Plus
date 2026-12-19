// Package beatgrid is the EngineX AI Beatgrid Engine: a small beat/downbeat network on a log-mel
// frontend, a DJ grid fitter (constant or fluid tempo, bar phase), DSP fine alignment and a grid audit.
// Everything runs offline at analysis time in pure Go (no cgo); results are persisted by the caller.
package beatgrid

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// ModelConfig mirrors the training configuration (ebg/train.py Student).
type ModelConfig struct {
	C1      int     `json:"c1"`
	C2      int     `json:"c2"`
	Ch      int     `json:"ch"`
	Blocks  int     `json:"blocks"`
	Kernel  int     `json:"kernel"`
	Dropout float64 `json:"dropout"`
	Stride  int     `json:"stride"`
	// Pool2 is the second frequency max-pool (32 bins -> 32/Pool2); 0 means 4 (models before it existed).
	Pool2 int `json:"pool2"`
}

type tensorInfo struct {
	Name  string `json:"name"`
	Shape []int  `json:"shape"`
}

// Model holds folded float32 weights for either legacy EBGW v1 or BeatGridX BGXW v1 models.
type Model struct {
	Cfg     ModelConfig
	t       map[string][]float32
	nMels   int
	melPool int // frequency bins after the two max-pools
	bgxw    *bgxwModel
}

// Format reports the loaded model container format ("BGXW" or "EBGW").
func (m *Model) Format() string {
	if m != nil && m.bgxw != nil {
		return bgxwMagic
	}
	return "EBGW"
}

// Family reports the network family ("D", "A", "B" for BGXW; "EBGW-TCN" for legacy EBGW).
func (m *Model) Family() string {
	if m != nil && m.bgxw != nil {
		return m.bgxw.family
	}
	return "EBGW-TCN"
}

const (
	melBins          = 128
	maxModelChannels = 1024
	maxModelKernel   = 63
	maxTensorDim     = 1 << 20
	maxTensorDims    = 8
	maxTensorFloats  = 16 << 20 // 64 MiB of float32 (matches maxOverrideModelBytes)
)

// checkedMulCount multiplies positive dims in uint64, rejecting dimensions outside
// [1, maxTensorDim], overflow, or products exceeding limit (and 32-bit int32 byte bounds).
func checkedMulCount(limit uint64, dims ...int) (int, bool) {
	if len(dims) == 0 || len(dims) > maxTensorDims {
		return 0, false
	}
	prod := uint64(1)
	for _, d := range dims {
		if d <= 0 || d > maxTensorDim {
			return 0, false
		}
		ud := uint64(d)
		if ud > limit || prod > limit/ud {
			return 0, false
		}
		prod *= ud
	}
	if prod > uint64(math.MaxInt32/4) {
		return 0, false
	}
	return int(prod), true
}

func buildExpectedTensors(c ModelConfig, melPool int) (map[string]int, bool) {
	want := make(map[string]int, 12+2*c.Blocks)
	var total uint64
	add := func(name string, dims ...int) bool {
		cnt, ok := checkedMulCount(maxTensorFloats, dims...)
		if !ok {
			return false
		}
		uc := uint64(cnt)
		if uc > maxTensorFloats || total > maxTensorFloats-uc {
			return false
		}
		total += uc
		want[name] = cnt
		return true
	}
	if !add("conv1.w", c.C1, 9) || !add("conv1.b", c.C1) ||
		!add("dw2.w", c.C1, 9) || !add("dw2.b", c.C1) ||
		!add("pw2.w", c.C2, c.C1) || !add("pw2.b", c.C2) ||
		!add("proj.w", c.Ch, c.C2, melPool) || !add("proj.b", c.Ch) ||
		!add("bnp.scale", c.Ch) || !add("bnp.shift", c.Ch) ||
		!add("head.w", 2, c.Stride, c.Ch) || !add("head.b", 2, c.Stride) {
		return nil, false
	}
	for i := 0; i < c.Blocks; i++ {
		if !add(fmt.Sprintf("tcn%d.w", i), c.Ch, c.Ch, c.Kernel) ||
			!add(fmt.Sprintf("tcn%d.b", i), c.Ch) {
			return nil, false
		}
	}
	return want, true
}

// LoadModel parses an EBGW v1 blob (ebg/export.py) or a BeatGridX BGXW v1 blob (export_bgxw.py).
func LoadModel(blob []byte) (*Model, error) {
	if len(blob) >= 4 && string(blob[:4]) == bgxwMagic {
		return loadBGXWModel(blob)
	}
	if len(blob) < 12 || string(blob[:4]) != "EBGW" {
		return nil, errors.New("beatgrid: not an EBGW model")
	}
	if v := binary.LittleEndian.Uint32(blob[4:]); v != 1 {
		return nil, fmt.Errorf("beatgrid: unsupported model version %d", v)
	}
	hdrLen := binary.LittleEndian.Uint32(blob[8:])
	if hdrLen == 0 || uint64(hdrLen) > uint64(len(blob)-12) {
		return nil, errors.New("beatgrid: corrupt model header")
	}
	n := int(hdrLen)
	var meta struct {
		Cfg     ModelConfig  `json:"cfg"`
		Tensors []tensorInfo `json:"tensors"`
	}
	if err := json.NewDecoder(bytes.NewReader(blob[12 : 12+n])).Decode(&meta); err != nil {
		return nil, fmt.Errorf("beatgrid: model header: %w", err)
	}
	c := meta.Cfg
	if c.Pool2 == 0 {
		c.Pool2 = 4
	}
	if c.Pool2 != 1 && c.Pool2 != 2 && c.Pool2 != 4 {
		return nil, fmt.Errorf("beatgrid: bad model pool2 %d", c.Pool2)
	}
	if c.C1 <= 0 || c.C1 > maxModelChannels || c.C2 <= 0 || c.C2 > maxModelChannels || c.Ch <= 0 || c.Ch > maxModelChannels ||
		c.Blocks <= 0 || c.Blocks > 16 || c.Kernel <= 0 || c.Kernel > maxModelKernel || c.Kernel%2 == 0 || c.Stride <= 0 || c.Stride > 8 {
		return nil, fmt.Errorf("beatgrid: bad model config %+v", c)
	}
	melPool := melBins / 4 / c.Pool2
	want, ok := buildExpectedTensors(c, melPool)
	if !ok {
		return nil, fmt.Errorf("beatgrid: bad model config %+v", c)
	}
	m := &Model{Cfg: c, t: map[string][]float32{}, nMels: melBins, melPool: melPool}
	off := 12 + n
	var totalRead uint64
	for _, ti := range meta.Tensors {
		cnt, ok := checkedMulCount(maxTensorFloats, ti.Shape...)
		if !ok {
			return nil, fmt.Errorf("beatgrid: bad tensor shape %s %v", ti.Name, ti.Shape)
		}
		avail := (len(blob) - off) / 4
		if cnt > avail {
			return nil, fmt.Errorf("beatgrid: model truncated at %s", ti.Name)
		}
		if _, dup := m.t[ti.Name]; dup {
			return nil, fmt.Errorf("beatgrid: duplicate tensor %s", ti.Name)
		}
		if wantCnt, expected := want[ti.Name]; expected && cnt != wantCnt {
			return nil, fmt.Errorf("beatgrid: tensor %s has %d values, want %d", ti.Name, cnt, wantCnt)
		}
		if uc := uint64(cnt); uc > maxTensorFloats || totalRead > maxTensorFloats-uc {
			return nil, fmt.Errorf("beatgrid: model exceeds tensor budget at %s", ti.Name)
		} else {
			totalRead += uc
		}
		v := make([]float32, cnt)
		for i := range v {
			v[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[off+4*i:]))
		}
		off += 4 * cnt
		m.t[ti.Name] = v
	}
	if off != len(blob) {
		return nil, errors.New("beatgrid: trailing model data")
	}
	for k, cnt := range want {
		if len(m.t[k]) != cnt {
			return nil, fmt.Errorf("beatgrid: tensor %s has %d values, want %d", k, len(m.t[k]), cnt)
		}
	}
	initActLUTs()
	return m, nil
}

// Forward runs the network on a log-mel spectrogram (T frames x 128, row-major) and returns
// sigmoid beat and downbeat activations (T each). tick is called periodically for throttling.
func (m *Model) Forward(mel []float32, T int, tick func() error) (beat, down []float32, err error) {
	if m == nil || m.Cfg.C1 <= 0 || m.Cfg.C2 <= 0 || m.Cfg.Ch <= 0 || m.Cfg.Stride <= 0 ||
		T <= 0 || len(mel)%melBins != 0 || len(mel)/melBins != T ||
		uint64(T) > uint64(math.MaxInt32/4)/uint64(m.Cfg.Ch) {
		return nil, nil, errors.New("beatgrid: bad spectrogram size")
	}
	if tick == nil {
		tick = func() error { return nil }
	}
	if m.bgxw != nil {
		return m.bgxw.forward(mel, T, tick)
	}
	initActLUTs()

	c := m.Cfg
	F1 := melBins / 4  // after first pool (32)
	F2 := F1 / c.Pool2 // after second pool
	P2 := c.Pool2
	conv1w, conv1b := m.t["conv1.w"], m.t["conv1.b"]
	dw2w, dw2b := m.t["dw2.w"], m.t["dw2.b"]
	pw2w, pw2b := m.t["pw2.w"], m.t["pw2.b"]
	projw, projb := m.t["proj.w"], m.t["proj.b"]

	// Stage 1 per frame: conv1 (3x3, pad 1) + ELU + maxpool(1,4) -> p1[t] = [C1][F1].
	// ELU is monotonic, so the max is taken before the activation (exact).
	padded := [3][]float32{make([]float32, melBins+2), make([]float32, melBins+2), make([]float32, melBins+2)}
	pre := make([]float32, melBins)
	stage1 := func(t int, out []float32) {
		for dt := 0; dt < 3; dt++ {
			row := padded[dt]
			tt := t + dt - 1
			if tt < 0 || tt >= T {
				for i := range row {
					row[i] = 0
				}
				continue
			}
			row[0] = 0
			copy(row[1:melBins+1], mel[tt*melBins:(tt+1)*melBins])
			row[melBins+1] = 0
		}
		r0, r1, r2 := padded[0], padded[1], padded[2]
		for ch := 0; ch < c.C1; ch++ {
			w := conv1w[ch*9 : ch*9+9]
			w0, w1, w2, w3, w4, w5, w6, w7, w8 := w[0], w[1], w[2], w[3], w[4], w[5], w[6], w[7], w[8]
			bias := conv1b[ch]
			for f := 0; f < melBins; f++ {
				pre[f] = bias +
					w0*r0[f] + w1*r0[f+1] + w2*r0[f+2] +
					w3*r1[f] + w4*r1[f+1] + w5*r1[f+2] +
					w6*r2[f] + w7*r2[f+1] + w8*r2[f+2]
			}
			o := out[ch*F1 : (ch+1)*F1]
			for fb := range o {
				off := fb * 4
				mx := pre[off]
				if pre[off+1] > mx {
					mx = pre[off+1]
				}
				if pre[off+2] > mx {
					mx = pre[off+2]
				}
				if pre[off+3] > mx {
					mx = pre[off+3]
				}
				o[fb] = fastElu32(mx)
			}
		}
	}
	// ring of three stage-1 frames (t-1, t, t+1)
	ring := [3][]float32{make([]float32, c.C1*F1), make([]float32, c.C1*F1), make([]float32, c.C1*F1)}
	zero := make([]float32, c.C1*F1)
	valid := [3]int{-2, -2, -2}
	get1 := func(t int) []float32 {
		if t < 0 || t >= T {
			return zero
		}
		i := t % 3
		if valid[i] != t {
			stage1(t, ring[i])
			valid[i] = t
		}
		return ring[i]
	}
	dwOut := make([]float32, c.C1*F1)
	pwOut := make([]float32, c.C2*F1)
	flat := make([]float32, c.C2*F2)
	proj := make([]float32, T*c.Ch) // [T][Ch]
	flatLen := len(flat)
	for t := 0; t < T; t++ {
		prev, cur, next := get1(t-1), get1(t), get1(t+1)
		// depthwise 3x3 with branchless interior f in [1, F1-1)
		for ch := 0; ch < c.C1; ch++ {
			w := dw2w[ch*9 : ch*9+9]
			w0, w1, w2, w3, w4, w5, w6, w7, w8 := w[0], w[1], w[2], w[3], w[4], w[5], w[6], w[7], w[8]
			bias := dw2b[ch]
			rp := prev[ch*F1 : (ch+1)*F1]
			rc := cur[ch*F1 : (ch+1)*F1]
			rn := next[ch*F1 : (ch+1)*F1]
			do := dwOut[ch*F1 : (ch+1)*F1]
			// f = 0
			do[0] = bias + w1*rp[0] + w2*rp[1] + w4*rc[0] + w5*rc[1] + w7*rn[0] + w8*rn[1]
			for f := 1; f < F1-1; f++ {
				do[f] = bias +
					w0*rp[f-1] + w1*rp[f] + w2*rp[f+1] +
					w3*rc[f-1] + w4*rc[f] + w5*rc[f+1] +
					w6*rn[f-1] + w7*rn[f] + w8*rn[f+1]
			}
			// f = F1-1
			fLast := F1 - 1
			do[fLast] = bias + w0*rp[fLast-1] + w1*rp[fLast] + w3*rc[fLast-1] + w4*rc[fLast] + w6*rn[fLast-1] + w7*rn[fLast]
		}
		// pointwise C1 -> C2 + pool + ELU
		for o := 0; o < c.C2; o++ {
			w := pw2w[o*c.C1 : (o+1)*c.C1]
			dst := pwOut[o*F1 : (o+1)*F1]
			bo := pw2b[o]
			for f := 0; f < F1; f += 4 {
				dst[f], dst[f+1], dst[f+2], dst[f+3] = bo, bo, bo, bo
			}
			for i := 0; i < c.C1; i++ {
				wi := w[i]
				src := dwOut[i*F1 : (i+1)*F1]
				for f := 0; f < F1; f += 4 {
					dst[f] += wi * src[f]
					dst[f+1] += wi * src[f+1]
					dst[f+2] += wi * src[f+2]
					dst[f+3] += wi * src[f+3]
				}
			}
			for f := 0; f < F2; f++ {
				q := dst[f*P2 : f*P2+P2]
				mx := q[0]
				for _, v := range q[1:] {
					if v > mx {
						mx = v
					}
				}
				flat[o*F2+f] = fastElu32(mx)
			}
		}
		// projection (4x unrolled)
		dst := proj[t*c.Ch : (t+1)*c.Ch]
		for o := 0; o < c.Ch; o++ {
			w := projw[o*flatLen : (o+1)*flatLen]
			s := projb[o]
			i := 0
			for ; i+3 < flatLen; i += 4 {
				s += w[i]*flat[i] + w[i+1]*flat[i+1] + w[i+2]*flat[i+2] + w[i+3]*flat[i+3]
			}
			for ; i < flatLen; i++ {
				s += w[i] * flat[i]
			}
			dst[o] = s
		}
		if t&63 == 0 {
			if err := tick(); err != nil {
				return nil, nil, err
			}
		}
	}

	// optional temporal pooling, then BN affine + ELU; layout [Ch][Tp]
	S := c.Stride
	Tp := (T + S - 1) / S
	h := make([]float32, c.Ch*Tp)
	sc, sh := m.t["bnp.scale"], m.t["bnp.shift"]
	invS := float32(1) / float32(S)
	for o := 0; o < c.Ch; o++ {
		sco := sc[o] * invS
		sho := sh[o]
		ho := h[o*Tp : (o+1)*Tp]
		for tp := 0; tp < Tp; tp++ {
			var s float32
			base := tp * S
			for j := 0; j < S; j++ {
				if t := base + j; t < T {
					s += proj[t*c.Ch+o]
				}
			}
			ho[tp] = fastElu32(s*sco + sho)
		}
	}
	proj = nil

	tmp := make([]float32, c.Ch*Tp)
	K := c.Kernel
	const tTile = 512
	for b := 0; b < c.Blocks; b++ {
		d := 1 << b
		w, bias := m.t[fmt.Sprintf("tcn%d.w", b)], m.t[fmt.Sprintf("tcn%d.b", b)]
		if K == 3 {
			// Cache-tiled, 3-tap-fused, 4-output-channel-unrolled dilated Conv1d
			o := 0
			for ; o+3 < c.Ch; o += 4 {
				d0 := tmp[(o+0)*Tp : (o+1)*Tp]
				d1 := tmp[(o+1)*Tp : (o+2)*Tp]
				d2 := tmp[(o+2)*Tp : (o+3)*Tp]
				d3 := tmp[(o+3)*Tp : (o+4)*Tp]
				b0, b1, b2, b3 := bias[o], bias[o+1], bias[o+2], bias[o+3]
				wb0 := (o + 0) * c.Ch * 3
				wb1 := (o + 1) * c.Ch * 3
				wb2 := (o + 2) * c.Ch * 3
				wb3 := (o + 3) * c.Ch * 3
				for t0 := 0; t0 < Tp; t0 += tTile {
					t1 := t0 + tTile
					if t1 > Tp {
						t1 = Tp
					}
					for t := t0; t < t1; t++ {
						d0[t], d1[t], d2[t], d3[t] = b0, b1, b2, b3
					}
					// Split [t0, t1) into edge + branchless interior [inLo, inHi)
					inLo := t0
					if inLo < d {
						inLo = d
					}
					inHi := t1
					if inHi > Tp-d {
						inHi = Tp - d
					}
					for i := 0; i < c.Ch; i++ {
						src := h[i*Tp : (i+1)*Tp]
						w00, w01, w02 := w[wb0+i*3], w[wb0+i*3+1], w[wb0+i*3+2]
						w10, w11, w12 := w[wb1+i*3], w[wb1+i*3+1], w[wb1+i*3+2]
						w20, w21, w22 := w[wb2+i*3], w[wb2+i*3+1], w[wb2+i*3+2]
						w30, w31, w32 := w[wb3+i*3], w[wb3+i*3+1], w[wb3+i*3+2]

						if inLo < inHi {
							// Left boundary [t0, inLo)
							for t := t0; t < inLo; t++ {
								vc := src[t]
								var vl, vr float32
								if t >= d {
									vl = src[t-d]
								}
								if t+d < Tp {
									vr = src[t+d]
								}
								d0[t] += w00*vl + w01*vc + w02*vr
								d1[t] += w10*vl + w11*vc + w12*vr
								d2[t] += w20*vl + w21*vc + w22*vr
								d3[t] += w30*vl + w31*vc + w32*vr
							}
							// Branchless interior [inLo, inHi)
							sl := src[inLo-d : inHi-d]
							sc := src[inLo:inHi]
							sr := src[inLo+d : inHi+d]
							dd0 := d0[inLo:inHi]
							dd1 := d1[inLo:inHi]
							dd2 := d2[inLo:inHi]
							dd3 := d3[inLo:inHi]
							for k := range dd0 {
								vl, vc, vr := sl[k], sc[k], sr[k]
								dd0[k] += w00*vl + w01*vc + w02*vr
								dd1[k] += w10*vl + w11*vc + w12*vr
								dd2[k] += w20*vl + w21*vc + w22*vr
								dd3[k] += w30*vl + w31*vc + w32*vr
							}
							// Right boundary [inHi, t1)
							for t := inHi; t < t1; t++ {
								vc := src[t]
								var vl, vr float32
								if t >= d {
									vl = src[t-d]
								}
								if t+d < Tp {
									vr = src[t+d]
								}
								d0[t] += w00*vl + w01*vc + w02*vr
								d1[t] += w10*vl + w11*vc + w12*vr
								d2[t] += w20*vl + w21*vc + w22*vr
								d3[t] += w30*vl + w31*vc + w32*vr
							}
						} else {
							for t := t0; t < t1; t++ {
								vc := src[t]
								var vl, vr float32
								if t >= d {
									vl = src[t-d]
								}
								if t+d < Tp {
									vr = src[t+d]
								}
								d0[t] += w00*vl + w01*vc + w02*vr
								d1[t] += w10*vl + w11*vc + w12*vr
								d2[t] += w20*vl + w21*vc + w22*vr
								d3[t] += w30*vl + w31*vc + w32*vr
							}
						}
					}
				}
				if err := tick(); err != nil {
					return nil, nil, err
				}
			}
			for ; o < c.Ch; o++ {
				dst := tmp[o*Tp : (o+1)*Tp]
				bo := bias[o]
				for t := range dst {
					dst[t] = bo
				}
				wb := o * c.Ch * 3
				for i := 0; i < c.Ch; i++ {
					src := h[i*Tp : (i+1)*Tp]
					w0, w1, w2 := w[wb+i*3], w[wb+i*3+1], w[wb+i*3+2]
					for t := 0; t < Tp; t++ {
						s := w1 * src[t]
						if t >= d {
							s += w0 * src[t-d]
						}
						if t+d < Tp {
							s += w2 * src[t+d]
						}
						dst[t] += s
					}
				}
				if err := tick(); err != nil {
					return nil, nil, err
				}
			}
		} else {
			half := d * (K - 1) / 2
			for o := 0; o < c.Ch; o++ {
				dst := tmp[o*Tp : (o+1)*Tp]
				for t := range dst {
					dst[t] = bias[o]
				}
				for i := 0; i < c.Ch; i++ {
					src := h[i*Tp : (i+1)*Tp]
					for k := 0; k < K; k++ {
						wk := w[(o*c.Ch+i)*K+k]
						shift := k*d - half
						lo, hi := 0, Tp
						if shift < 0 {
							lo = -shift
						} else {
							hi = Tp - shift
						}
						if lo >= hi {
							continue
						}
						s := src[lo+shift : hi+shift]
						dd := dst[lo:hi]
						for t := range dd {
							dd[t] += wk * s[t]
						}
					}
				}
				if err := tick(); err != nil {
					return nil, nil, err
				}
			}
		}
		for i := range h {
			h[i] += fastElu32(tmp[i])
		}
	}

	hw, hb := m.t["head.w"], m.t["head.b"]
	beat = make([]float32, T)
	down = make([]float32, T)
	for cls := 0; cls < 2; cls++ {
		dstAll := beat
		if cls == 1 {
			dstAll = down
		}
		for j := 0; j < S; j++ {
			oc := cls*S + j
			w := hw[oc*c.Ch : (oc+1)*c.Ch]
			for tp := 0; tp < Tp; tp++ {
				t := tp*S + j
				if t >= T {
					continue
				}
				s := hb[oc]
				for i := 0; i < c.Ch; i++ {
					s += w[i] * h[i*Tp+tp]
				}
				dstAll[t] = float32(1 / (1 + math.Exp(-float64(s))))
			}
		}
	}
	return beat, down, nil
}
