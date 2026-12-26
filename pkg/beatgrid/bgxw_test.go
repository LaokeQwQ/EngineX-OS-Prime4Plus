package beatgrid

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

type testBGXWTensor struct {
	name  string
	shape []int
	f32   []float32
	quant bool
}

func buildTestBGXW(t *testing.T, cfg bgxwConfig, tensors []testBGXWTensor, int8Quant bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString(bgxwMagic)
	var flags uint32
	if int8Quant {
		flags = 1
		cfg.Quantize = "int8"
	} else {
		cfg.Quantize = "fp32"
	}
	cfg.BNFolded = true
	cfgBytes, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var hdr [16]byte
	binary.LittleEndian.PutUint32(hdr[0:4], bgxwVersion)
	binary.LittleEndian.PutUint32(hdr[4:8], flags)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(cfgBytes)))
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(tensors)))
	buf.Write(hdr[:])
	buf.Write(cfgBytes)

	for _, ts := range tensors {
		nb := []byte(ts.name)
		var th [4]byte
		binary.LittleEndian.PutUint16(th[0:2], uint16(len(nb)))
		useI8 := int8Quant && ts.quant
		if useI8 {
			th[2] = bgxwDTypeInt8Chan
		} else {
			th[2] = bgxwDTypeFP32
		}
		th[3] = uint8(len(ts.shape))
		buf.Write(th[:])
		buf.Write(nb)
		numel := 1
		for _, d := range ts.shape {
			var db [4]byte
			binary.LittleEndian.PutUint32(db[:], uint32(d))
			buf.Write(db[:])
			numel *= d
		}
		if len(ts.f32) != numel {
			t.Fatalf("tensor %s len=%d want %d", ts.name, len(ts.f32), numel)
		}
		if !useI8 {
			var sz [8]byte
			binary.LittleEndian.PutUint64(sz[:], uint64(numel*4))
			buf.Write(sz[:])
			for _, v := range ts.f32 {
				var fb [4]byte
				binary.LittleEndian.PutUint32(fb[:], math.Float32bits(v))
				buf.Write(fb[:])
			}
		} else {
			outC := ts.shape[0]
			stride := numel / outC
			var sz [8]byte
			binary.LittleEndian.PutUint64(sz[:], uint64(outC*4+numel))
			buf.Write(sz[:])
			scales := make([]float32, outC)
			qs := make([]byte, numel)
			for oc := 0; oc < outC; oc++ {
				maxAbs := float32(0)
				base := oc * stride
				for k := 0; k < stride; k++ {
					if a := float32(math.Abs(float64(ts.f32[base+k]))); a > maxAbs {
						maxAbs = a
					}
				}
				sc := maxAbs / 127.0
				if sc == 0 {
					sc = 1.0
				}
				scales[oc] = sc
				for k := 0; k < stride; k++ {
					q := int(math.Round(float64(ts.f32[base+k] / sc)))
					if q > 127 {
						q = 127
					} else if q < -127 {
						q = -127
					}
					qs[base+k] = byte(int8(q))
				}
			}
			for _, sc := range scales {
				var fb [4]byte
				binary.LittleEndian.PutUint32(fb[:], math.Float32bits(sc))
				buf.Write(fb[:])
			}
			buf.Write(qs)
		}
	}
	return buf.Bytes()
}

func randSlice(r *rand.Rand, n int, scale float64) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = float32((r.Float64()*2 - 1) * scale)
	}
	return out
}

func makeSyntheticBGXW(t *testing.T, family string, int8Quant bool) ([]byte, bgxwConfig, map[string][]float32) {
	t.Helper()
	r := rand.New(rand.NewSource(42 + int64(family[0])))
	cfg := bgxwConfig{
		Family: family,
		Size:   16,
		C1:     4,
		C2:     8,
		H:      10,
	}
	switch family {
	case "D":
		cfg.NLayers = 2
	case "A", "B":
		cfg.Dilations = []int{1, 2, 4}
	}

	var tensors []testBGXWTensor
	add := func(name string, quant bool, vals []float32, shape ...int) {
		tensors = append(tensors, testBGXWTensor{name: name, shape: shape, f32: vals, quant: quant})
	}
	ones := make([]float32, melBins)
	for i := range ones {
		ones[i] = 0.8 + float32(i%5)*0.1
	}
	add("stem.bn_in.scale", false, ones, melBins)
	add("stem.bn_in.bias", false, randSlice(r, melBins, 0.2), melBins)
	add("stem.conv1.weight", true, randSlice(r, cfg.C1*1*3*4, 0.3), cfg.C1, 1, 3, 4)
	add("stem.conv1.bias", false, randSlice(r, cfg.C1, 0.1), cfg.C1)
	add("stem.conv2.weight", true, randSlice(r, cfg.C2*cfg.C1*3*4, 0.2), cfg.C2, cfg.C1, 3, 4)
	add("stem.conv2.bias", false, randSlice(r, cfg.C2, 0.1), cfg.C2)
	add("stem.proj.weight", true, randSlice(r, cfg.H*cfg.C2*4, 0.2), cfg.H, cfg.C2*4)
	add("stem.proj.bias", false, randSlice(r, cfg.H, 0.1), cfg.H)

	switch family {
	case "D":
		for i := 0; i < cfg.NLayers; i++ {
			p := fmt.Sprintf("core.blocks.%d.", i)
			add(p+"bn.scale", false, randSlice(r, cfg.H, 0.5), cfg.H)
			add(p+"bn.bias", false, randSlice(r, cfg.H, 0.1), cfg.H)
			for _, dir := range []string{"fw", "bw"} {
				add(p+dir+".logit_r", false, randSlice(r, cfg.H, 2.0), cfg.H)
				add(p+dir+".theta", false, randSlice(r, cfg.H, math.Pi), cfg.H)
				add(p+dir+".c_r", false, randSlice(r, cfg.H, 0.4), cfg.H)
				add(p+dir+".c_i", false, randSlice(r, cfg.H, 0.4), cfg.H)
				add(p+dir+".skip_d", false, randSlice(r, cfg.H, 0.3), cfg.H)
			}
			add(p+"pw.weight", true, randSlice(r, 2*cfg.H*cfg.H, 0.25), 2*cfg.H, cfg.H)
			add(p+"pw.bias", false, randSlice(r, 2*cfg.H, 0.1), 2*cfg.H)
		}
	case "A":
		for i := range cfg.Dilations {
			add(fmt.Sprintf("core.blocks.%d.weight", i), true, randSlice(r, cfg.H*cfg.H*3, 0.2), cfg.H, cfg.H, 3)
			add(fmt.Sprintf("core.blocks.%d.bias", i), false, randSlice(r, cfg.H, 0.1), cfg.H)
		}
	case "B":
		for i := range cfg.Dilations {
			p := fmt.Sprintf("core.blocks.%d.", i)
			add(p+"dw.weight", true, randSlice(r, cfg.H*3, 0.3), cfg.H, 3)
			add(p+"dw.bias", false, randSlice(r, cfg.H, 0.1), cfg.H)
			add(p+"pw.weight", true, randSlice(r, cfg.H*cfg.H, 0.2), cfg.H, cfg.H)
			add(p+"pw.bias", false, randSlice(r, cfg.H, 0.1), cfg.H)
		}
	}

	add("head.weight", true, randSlice(r, 4*cfg.H, 0.3), 4, cfg.H)
	add("head.bias", false, randSlice(r, 4, 0.1), 4)

	blob := buildTestBGXW(t, cfg, tensors, int8Quant)
	rawMap := make(map[string][]float32, len(tensors))
	for _, ts := range tensors {
		rawMap[ts.name] = ts.f32
	}
	return blob, cfg, rawMap
}

func refGELU64(x float64) float64 {
	return 0.5 * x * (1.0 + math.Erf(x/math.Sqrt2))
}

func refSigmoid64(x float64) float64 {
	return 1.0 / (1.0 + math.Exp(-x))
}

// refBGXWForward is an independent unoptimized float64 reference for Stem + Family A/B/D + Head.
func refBGXWForward(cfg bgxwConfig, w map[string][]float32, mel []float32, T int) (beat, down []float64) {
	c1, c2, h := cfg.C1, cfg.C2, cfg.H
	// bn_in
	bn := make([]float64, T*melBins)
	for t := 0; t < T; t++ {
		for m := 0; m < melBins; m++ {
			bn[t*melBins+m] = float64(mel[t*melBins+m])*float64(w["stem.bn_in.scale"][m]) + float64(w["stem.bn_in.bias"][m])
		}
	}
	// conv1 (c1, 1, 3, 4), stride (1,4), pad (1,0) + GELU
	c1Out := make([]float64, T*c1*32)
	for t := 0; t < T; t++ {
		for oc := 0; oc < c1; oc++ {
			for f := 0; f < 32; f++ {
				acc := float64(w["stem.conv1.bias"][oc])
				for kt := 0; kt < 3; kt++ {
					tt := t + kt - 1
					if tt < 0 || tt >= T {
						continue
					}
					for kf := 0; kf < 4; kf++ {
						acc += float64(w["stem.conv1.weight"][oc*12+kt*4+kf]) * bn[tt*melBins+f*4+kf]
					}
				}
				c1Out[(t*c1+oc)*32+f] = refGELU64(acc)
			}
		}
	}
	// conv2 (c2, c1, 3, 4), stride (1,4), pad (1,0) + GELU + maxpool(1,2) + proj + GELU
	x := make([]float64, T*h)
	for t := 0; t < T; t++ {
		pooled := make([]float64, c2*4)
		for oc := 0; oc < c2; oc++ {
			var row [8]float64
			for f := 0; f < 8; f++ {
				acc := float64(w["stem.conv2.bias"][oc])
				for ic := 0; ic < c1; ic++ {
					for kt := 0; kt < 3; kt++ {
						tt := t + kt - 1
						if tt < 0 || tt >= T {
							continue
						}
						for kf := 0; kf < 4; kf++ {
							wIdx := ((oc*c1+ic)*3+kt)*4 + kf
							acc += float64(w["stem.conv2.weight"][wIdx]) * c1Out[(tt*c1+ic)*32+f*4+kf]
						}
					}
				}
				row[f] = refGELU64(acc)
			}
			for p := 0; p < 4; p++ {
				pooled[oc*4+p] = math.Max(row[2*p], row[2*p+1])
			}
		}
		for o := 0; o < h; o++ {
			acc := float64(w["stem.proj.bias"][o])
			for k := 0; k < c2*4; k++ {
				acc += float64(w["stem.proj.weight"][o*c2*4+k]) * pooled[k]
			}
			x[t*h+o] = refGELU64(acc)
		}
	}

	switch cfg.Family {
	case "D":
		for i := 0; i < cfg.NLayers; i++ {
			p := fmt.Sprintf("core.blocks.%d.", i)
			y := make([]float64, T*h)
			for ch := 0; ch < h; ch++ {
				u := make([]float64, T)
				for t := 0; t < T; t++ {
					u[t] = x[t*h+ch]*float64(w[p+"bn.scale"][ch]) + float64(w[p+"bn.bias"][ch])
				}
				runDir := func(dir string, rev bool) []float64 {
					r := diagSSMRMax * refSigmoid64(float64(w[p+dir+".logit_r"][ch]))
					th := float64(w[p+dir+".theta"][ch])
					ar, ai := r*math.Cos(th), r*math.Sin(th)
					gam := math.Sqrt(math.Max(1.0-r*r, 1e-12))
					cr, ci := float64(w[p+dir+".c_r"][ch]), float64(w[p+dir+".c_i"][ch])
					sd := float64(w[p+dir+".skip_d"][ch])
					out := make([]float64, T)
					var sr, si float64
					if !rev {
						for t := 0; t < T; t++ {
							nsr := ar*sr - ai*si + gam*u[t]
							nsi := ai*sr + ar*si
							sr, si = nsr, nsi
							out[t] = cr*sr - ci*si + sd*u[t]
						}
					} else {
						for t := T - 1; t >= 0; t-- {
							nsr := ar*sr - ai*si + gam*u[t]
							nsi := ai*sr + ar*si
							sr, si = nsr, nsi
							out[t] = cr*sr - ci*si + sd*u[t]
						}
					}
					return out
				}
				fw := runDir("fw", false)
				bw := runDir("bw", true)
				for t := 0; t < T; t++ {
					y[t*h+ch] = refGELU64(fw[t] + bw[t])
				}
			}
			pwW, pwB := w[p+"pw.weight"], w[p+"pw.bias"]
			for t := 0; t < T; t++ {
				for ch := 0; ch < h; ch++ {
					a := float64(pwB[ch])
					g := float64(pwB[ch+h])
					for k := 0; k < h; k++ {
						a += float64(pwW[ch*h+k]) * y[t*h+k]
						g += float64(pwW[(ch+h)*h+k]) * y[t*h+k]
					}
					x[t*h+ch] += a * refSigmoid64(g)
				}
			}
		}
	case "A":
		for i, d := range cfg.Dilations {
			ww := w[fmt.Sprintf("core.blocks.%d.weight", i)]
			bb := w[fmt.Sprintf("core.blocks.%d.bias", i)]
			nxt := make([]float64, T*h)
			for t := 0; t < T; t++ {
				for oc := 0; oc < h; oc++ {
					acc := float64(bb[oc])
					for ic := 0; ic < h; ic++ {
						for k := 0; k < 3; k++ {
							tt := t + (k-1)*d
							if tt >= 0 && tt < T {
								acc += float64(ww[(oc*h+ic)*3+k]) * x[tt*h+ic]
							}
						}
					}
					nxt[t*h+oc] = x[t*h+oc] + refGELU64(acc)
				}
			}
			x = nxt
		}
	case "B":
		for i, d := range cfg.Dilations {
			p := fmt.Sprintf("core.blocks.%d.", i)
			dwW, dwB := w[p+"dw.weight"], w[p+"dw.bias"]
			pwW, pwB := w[p+"pw.weight"], w[p+"pw.bias"]
			mid := make([]float64, T*h)
			for t := 0; t < T; t++ {
				for ch := 0; ch < h; ch++ {
					acc := float64(dwB[ch])
					for k := 0; k < 3; k++ {
						tt := t + (k-1)*d
						if tt >= 0 && tt < T {
							acc += float64(dwW[ch*3+k]) * x[tt*h+ch]
						}
					}
					mid[t*h+ch] = refGELU64(acc)
				}
			}
			for t := 0; t < T; t++ {
				for oc := 0; oc < h; oc++ {
					acc := float64(pwB[oc])
					for ic := 0; ic < h; ic++ {
						acc += float64(pwW[oc*h+ic]) * mid[t*h+ic]
					}
					x[t*h+oc] += refGELU64(acc)
				}
			}
		}
	}

	beat = make([]float64, T)
	down = make([]float64, T)
	hw, hb := w["head.weight"], w["head.bias"]
	for t := 0; t < T; t++ {
		s0, s1 := float64(hb[0]), float64(hb[1])
		for k := 0; k < h; k++ {
			s0 += float64(hw[k]) * x[t*h+k]
			s1 += float64(hw[h+k]) * x[t*h+k]
		}
		beat[t] = refSigmoid64(s0)
		down[t] = refSigmoid64(s1)
	}
	return beat, down
}

func TestActLUTAccuracy(t *testing.T) {
	initActLUTs()
	var maxGelu, maxSig, maxElu float64
	for i := -2000; i <= 2000; i++ {
		x := float32(i) * 0.01
		xf := float64(x)
		dg := math.Abs(float64(fastGelu32(x)) - refGELU64(xf))
		if dg > maxGelu {
			maxGelu = dg
		}
		ds := math.Abs(float64(fastSigmoid32(x)) - refSigmoid64(xf))
		if ds > maxSig {
			maxSig = ds
		}
		wantElu := xf
		if xf < 0 {
			wantElu = math.Expm1(xf)
		}
		de := math.Abs(float64(fastElu32(x)) - wantElu)
		if de > maxElu {
			maxElu = de
		}
	}
	if maxGelu > 1e-6 || maxSig > 1e-6 || maxElu > 1e-6 {
		t.Fatalf("LUT error too large: gelu=%.3e sig=%.3e elu=%.3e", maxGelu, maxSig, maxElu)
	}
	nan := float32(math.NaN())
	if !math.IsNaN(float64(fastGelu32(nan))) || !math.IsNaN(float64(fastSigmoid32(nan))) || !math.IsNaN(float64(fastElu32(nan))) {
		t.Fatal("LUT failed to preserve NaN")
	}
}

func TestBGXWFamiliesParityFP32AndInt8(t *testing.T) {
	// T=530 crosses the 512-frame stem chunk halo boundary.
	const T = 530
	r := rand.New(rand.NewSource(7))
	mel := make([]float32, T*melBins)
	for i := range mel {
		mel[i] = r.Float32() * 3.0
	}

	for _, fam := range []string{"D", "A", "B"} {
		t.Run("FP32_"+fam, func(t *testing.T) {
			blob, cfg, raw := makeSyntheticBGXW(t, fam, false)
			m, err := LoadModel(blob)
			if err != nil {
				t.Fatalf("LoadModel(%s fp32): %v", fam, err)
			}
			if m.Format() != "BGXW" || m.Family() != fam {
				t.Fatalf("got fmt=%s fam=%s, want BGXW/%s", m.Format(), m.Family(), fam)
			}
			beat, down, err := m.Forward(mel, T, nil)
			if err != nil {
				t.Fatalf("Forward(%s fp32): %v", fam, err)
			}
			refB, refD := refBGXWForward(cfg, raw, mel, T)
			var maxB, maxD float64
			for i := 0; i < T; i++ {
				if d := math.Abs(float64(beat[i]) - refB[i]); d > maxB {
					maxB = d
				}
				if d := math.Abs(float64(down[i]) - refD[i]); d > maxD {
					maxD = d
				}
			}
			if maxB > 2e-5 || maxD > 2e-5 {
				t.Fatalf("family %s fp32 parity mismatch: maxB=%.3e maxD=%.3e", fam, maxB, maxD)
			}
		})

		t.Run("INT8_"+fam, func(t *testing.T) {
			blob, _, _ := makeSyntheticBGXW(t, fam, true)
			m, err := LoadModel(blob)
			if err != nil {
				t.Fatalf("LoadModel(%s int8): %v", fam, err)
			}
			beat, down, err := m.Forward(mel, T, nil)
			if err != nil {
				t.Fatalf("Forward(%s int8): %v", fam, err)
			}
			if len(beat) != T || len(down) != T {
				t.Fatalf("unexpected output lens %d %d", len(beat), len(down))
			}
			for i := 0; i < T; i++ {
				if math.IsNaN(float64(beat[i])) || beat[i] < 0 || beat[i] > 1 ||
					math.IsNaN(float64(down[i])) || down[i] < 0 || down[i] > 1 {
					t.Fatalf("invalid activation at t=%d: b=%v d=%v", i, beat[i], down[i])
				}
			}
		})
	}
}

func TestBGXWTickCancelAndOverrideHotSwap(t *testing.T) {
	blob, _, _ := makeSyntheticBGXW(t, "D", true)
	m, err := LoadModel(blob)
	if err != nil {
		t.Fatal(err)
	}
	mel := make([]float32, 32*melBins)
	wantErr := errors.New("cancelled")
	if _, _, err := m.Forward(mel, 32, func() error { return wantErr }); !errors.Is(err, wantErr) {
		t.Fatalf("expected tick cancel error, got %v", err)
	}

	dir := t.TempDir()
	ovr := filepath.Join(dir, "beatgrid-model.ebgw")
	if err := os.WriteFile(ovr, blob, 0600); err != nil {
		t.Fatal(err)
	}
	restore := SetOverrideModelPath(ovr)
	defer restore()
	got, err := DefaultModel()
	if err != nil {
		t.Fatalf("DefaultModel with BGXW override failed: %v", err)
	}
	if got.Format() != "BGXW" || got.Family() != "D" || got.Cfg.Ch != m.Cfg.Ch || got.Cfg.Ch == 90 {
		t.Fatalf("got fmt=%s fam=%s ch=%d, want override BGXW/D ch=%d (not embedded 90)", got.Format(), got.Family(), got.Cfg.Ch, m.Cfg.Ch)
	}
}

func TestBGXWMalformedRejectedWithoutPanicOrOOM(t *testing.T) {
	validBlob, _, _ := makeSyntheticBGXW(t, "D", false)
	validInt8Blob, _, _ := makeSyntheticBGXW(t, "D", true)

	mutateFirstTensorPayload := func(src []byte, wantDType byte, mut func(payload []byte)) []byte {
		b := append([]byte(nil), src...)
		cfgLen := int(binary.LittleEndian.Uint32(b[12:16]))
		numTensors := int(binary.LittleEndian.Uint32(b[16:20]))
		off := 20 + cfgLen
		for i := 0; i < numTensors; i++ {
			nameLen := int(binary.LittleEndian.Uint16(b[off : off+2]))
			dtype := b[off+2]
			ndim := int(b[off+3])
			off += 4 + nameLen + ndim*4
			dbytes := int(binary.LittleEndian.Uint64(b[off : off+8]))
			off += 8
			if dtype == wantDType {
				mut(b[off : off+dbytes])
				return b
			}
			off += dbytes
		}
		t.Fatalf("no tensor of dtype %d found", wantDType)
		return nil
	}

	cases := []struct {
		name string
		blob []byte
	}{
		{"short_magic", []byte("BGXW123")},
		{"bad_version", func() []byte {
			b := append([]byte(nil), validBlob...)
			binary.LittleEndian.PutUint32(b[4:8], 99)
			return b
		}()},
		{"bad_flags", func() []byte {
			b := append([]byte(nil), validBlob...)
			binary.LittleEndian.PutUint32(b[8:12], 0x80)
			return b
		}()},
		{"huge_cfg_len", func() []byte {
			b := append([]byte(nil), validBlob[:20]...)
			binary.LittleEndian.PutUint32(b[12:16], 0xffffffff)
			return b
		}()},
		{"huge_tensor_count", func() []byte {
			b := append([]byte(nil), validBlob[:20]...)
			binary.LittleEndian.PutUint32(b[16:20], 0x7fffffff)
			return b
		}()},
		{"truncated_payload", validBlob[:len(validBlob)-5]},
		{"trailing_garbage", append(append([]byte(nil), validBlob...), 0xde, 0xad)},
		{"unknown_family", func() []byte {
			cfg := []byte(`{"family":"Z","c1":4,"c2":8,"h":10,"n_layers":1}`)
			var buf bytes.Buffer
			buf.WriteString(bgxwMagic)
			var hdr [16]byte
			binary.LittleEndian.PutUint32(hdr[0:4], 1)
			binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(cfg)))
			binary.LittleEndian.PutUint32(hdr[12:16], 1)
			buf.Write(hdr[:])
			buf.Write(cfg)
			return buf.Bytes()
		}()},
		{"shape_overflow_no_oom", func() []byte {
			cfg := []byte(`{"family":"D","c1":4,"c2":8,"h":10,"n_layers":1,"bn_folded":true,"quantize":"fp32"}`)
			var buf bytes.Buffer
			buf.WriteString(bgxwMagic)
			var hdr [16]byte
			binary.LittleEndian.PutUint32(hdr[0:4], 1)
			binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(cfg)))
			binary.LittleEndian.PutUint32(hdr[12:16], 1)
			buf.Write(hdr[:])
			buf.Write(cfg)
			// tensor with ndim=2, shape=[1<<20, 1<<20] -> rejected before alloc
			buf.Write([]byte{4, 0, 0, 2})
			buf.WriteString("head")
			var d [4]byte
			binary.LittleEndian.PutUint32(d[:], 1<<20)
			buf.Write(d[:])
			buf.Write(d[:])
			var sz [8]byte
			binary.LittleEndian.PutUint64(sz[:], 1<<42)
			buf.Write(sz[:])
			return buf.Bytes()
		}()},
		{"rank0_tensor_rejected", func() []byte {
			cfg := []byte(`{"family":"D","c1":4,"c2":8,"h":10,"n_layers":1,"bn_folded":true,"quantize":"fp32"}`)
			var buf bytes.Buffer
			buf.WriteString(bgxwMagic)
			var hdr [16]byte
			binary.LittleEndian.PutUint32(hdr[0:4], 1)
			binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(cfg)))
			binary.LittleEndian.PutUint32(hdr[12:16], 1)
			buf.Write(hdr[:])
			buf.Write(cfg)
			buf.Write([]byte{11, 0, 0, 0})
			buf.WriteString("head.weight")
			var sz [8]byte
			buf.Write(sz[:])
			return buf.Bytes()
		}()},
		{"invalid_quantize", func() []byte {
			b := bytes.Replace(validInt8Blob, []byte(`"quantize":"int8"`), []byte(`"quantize":"garb"`), 1)
			if bytes.Equal(b, validInt8Blob) {
				t.Fatal("failed to mutate quantize field")
			}
			return b
		}()},
		{"bn_folded_false", func() []byte {
			cfgLen := int(binary.LittleEndian.Uint32(validBlob[12:16]))
			var c bgxwConfig
			if err := json.Unmarshal(validBlob[20:20+cfgLen], &c); err != nil {
				t.Fatal(err)
			}
			c.BNFolded = false
			nc, _ := json.Marshal(c)
			var buf bytes.Buffer
			buf.Write(validBlob[:12])
			var cl [4]byte
			binary.LittleEndian.PutUint32(cl[:], uint32(len(nc)))
			buf.Write(cl[:])
			buf.Write(validBlob[16:20])
			buf.Write(nc)
			buf.Write(validBlob[20+cfgLen:])
			return buf.Bytes()
		}()},
		{"flags_quantize_mismatch_fp32", func() []byte {
			b := append([]byte(nil), validBlob...)
			binary.LittleEndian.PutUint32(b[8:12], 1)
			return b
		}()},
		{"flags_quantize_mismatch_int8", func() []byte {
			b := append([]byte(nil), validInt8Blob...)
			binary.LittleEndian.PutUint32(b[8:12], 0)
			return b
		}()},
		{"fp32_config_with_int8_tensor", func() []byte {
			b := bytes.Replace(validInt8Blob, []byte(`"quantize":"int8"`), []byte(`"quantize":"fp32"`), 1)
			binary.LittleEndian.PutUint32(b[8:12], 0)
			return b
		}()},
		{"int8_nan_scale", mutateFirstTensorPayload(validInt8Blob, bgxwDTypeInt8Chan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(float32(math.NaN())))
		})},
		{"int8_zero_scale", mutateFirstTensorPayload(validInt8Blob, bgxwDTypeInt8Chan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(0))
		})},
		{"int8_neg_scale", mutateFirstTensorPayload(validInt8Blob, bgxwDTypeInt8Chan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(-0.01))
		})},
		{"int8_inf_scale", mutateFirstTensorPayload(validInt8Blob, bgxwDTypeInt8Chan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(float32(math.Inf(1))))
		})},
		{"int8_overflow_scale", mutateFirstTensorPayload(validInt8Blob, bgxwDTypeInt8Chan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(math.MaxFloat32))
		})},
		{"fp32_nan_weight", mutateFirstTensorPayload(validBlob, bgxwDTypeFP32, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(float32(math.NaN())))
		})},
		{"fp32_inf_weight", mutateFirstTensorPayload(validBlob, bgxwDTypeFP32, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(float32(math.Inf(-1))))
		})},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadModel(tc.blob); err == nil {
				t.Fatalf("case %s: expected error, got nil", tc.name)
			}
		})
	}
}

func TestFoldProfileBoundaryWrap(t *testing.T) {
	const nbins = 48
	act := make([]float64, 512)
	for i := range act {
		act[i] = 1.0
	}
	h := make([]float64, nbins)
	c := make([]float64, nbins)
	// Exercise periods whose inverse hits near-integer phase boundaries.
	for _, period := range []float64{13.0, 29.0, 37.0, 48.0, 60.0 * FPS / 128.0, 60.0 * FPS / 173.3} {
		foldProfile(act, period, nbins, h, c)
		for i := 0; i < nbins; i++ {
			if math.IsNaN(h[i]) || c[i] < 0 || h[i] < -1e-9 || h[i] > 1.0+1e-9 {
				t.Fatalf("period=%v bin=%d bad h=%v c=%v", period, i, h[i], c[i])
			}
		}
	}
}

func TestResampleUp1TickCancel(t *testing.T) {
	// 44.1 kHz -> 22.05 kHz (up=1, down=2), enough samples to cross the 65536 tick boundary.
	x := make([]float32, 140000*2)
	wantErr := errors.New("resample-cancelled")
	calls := 0
	_, err := resample(x, 44100, func() error {
		calls++
		return wantErr
	})
	if !errors.Is(err, wantErr) || calls == 0 {
		t.Fatalf("expected resample cancellation error, got err=%v calls=%d", err, calls)
	}
}
