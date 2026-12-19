package bgxmodel

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
)

func TestFoldBatchNormEquivalence(t *testing.T) {
	outC, inC := 4, 6
	convW := make([]float32, outC*inC)
	for i := range convW {
		convW[i] = float32(math.Sin(float64(i+1)*0.7)) * 0.5
	}
	bnW := []float32{1.2, 0.8, 1.5, 0.6}
	bnB := []float32{0.1, -0.2, 0.05, 0.3}
	rm := []float32{0.2, -0.1, 0.0, 0.4}
	rv := []float32{0.5, 1.3, 0.25, 0.9}
	const eps = 1e-5

	fw, fb, err := FoldBatchNorm(convW, outC, inC, bnW, bnB, rm, rv, eps)
	if err != nil {
		t.Fatalf("FoldBatchNorm: %v", err)
	}
	x := []float32{0.3, -0.7, 1.1, 0.2, -0.4, 0.9}
	for o := 0; o < outC; o++ {
		raw := dotF32(convW[o*inC:(o+1)*inC], x)
		unfolded := bnW[o]*(raw-rm[o])/float32(math.Sqrt(float64(rv[o])+eps)) + bnB[o]
		folded := dotF32(fw[o*inC:(o+1)*inC], x) + fb[o]
		if d := math.Abs(float64(folded - unfolded)); d > 1e-6 {
			t.Fatalf("channel %d: folded=%v unfolded=%v diff=%g", o, folded, unfolded, d)
		}
	}
}

func makeSyntheticBGXW(t *testing.T, family string, quantInt8 bool) []byte {
	t.Helper()
	c1, c2, h := 4, 6, 8
	cfg := Config{
		Family:   family,
		Size:     16,
		C1:       c1,
		C2:       c2,
		H:        h,
		BNFolded: true,
		Quantize: "fp32",
	}
	if quantInt8 {
		cfg.Quantize = "int8"
	}
	if family == "A" || family == "B" {
		cfg.Dilations = []int{1, 2, 4}
	} else {
		cfg.NLayers = 2
	}

	type tSpec struct {
		name  string
		shape []int
		quant bool
		vals  []float32
	}
	var specs []tSpec
	seed := 1
	add := func(name string, shape []int, quant bool, biasVal float32, scale float64) {
		n := 1
		for _, d := range shape {
			n *= d
		}
		vals := make([]float32, n)
		for i := 0; i < n; i++ {
			seed = (seed*1103515245 + 12345) & 0x7fffffff
			u := (float64(seed)/float64(0x7fffffff))*2.0 - 1.0
			vals[i] = float32(u*scale) + biasVal
		}
		specs = append(specs, tSpec{name: name, shape: shape, quant: quant, vals: vals})
	}

	add("stem.bn_in.scale", []int{128}, false, 1.0, 0.1)
	add("stem.bn_in.bias", []int{128}, false, 0.0, 0.1)
	add("stem.conv1.weight", []int{c1, 1, 3, 4}, true, 0.0, 0.2)
	add("stem.conv1.bias", []int{c1}, false, 0.0, 0.1)
	add("stem.conv2.weight", []int{c2, c1, 3, 4}, true, 0.0, 0.2)
	add("stem.conv2.bias", []int{c2}, false, 0.0, 0.1)
	add("stem.proj.weight", []int{h, c2 * 4}, true, 0.0, 0.2)
	add("stem.proj.bias", []int{h}, false, 0.0, 0.1)

	switch family {
	case "A":
		for i := range cfg.Dilations {
			add("core.blocks."+itoa(i)+".weight", []int{h, h, 3}, true, 0.0, 0.15)
			add("core.blocks."+itoa(i)+".bias", []int{h}, false, 0.0, 0.1)
		}
	case "B":
		for i := range cfg.Dilations {
			add("core.blocks."+itoa(i)+".dw.weight", []int{h, 3}, true, 0.0, 0.2)
			add("core.blocks."+itoa(i)+".dw.bias", []int{h}, false, 0.0, 0.1)
			add("core.blocks."+itoa(i)+".pw.weight", []int{h, h}, true, 0.0, 0.15)
			add("core.blocks."+itoa(i)+".pw.bias", []int{h}, false, 0.0, 0.1)
		}
	case "D":
		for i := 0; i < cfg.NLayers; i++ {
			p := "core.blocks." + itoa(i)
			add(p+".bn.scale", []int{h}, false, 1.0, 0.1)
			add(p+".bn.bias", []int{h}, false, 0.0, 0.1)
			for _, dir := range []string{"fw", "bw"} {
				add(p+"."+dir+".logit_r", []int{h}, false, 2.0, 1.0)
				add(p+"."+dir+".theta", []int{h}, false, 0.3, 0.2)
				add(p+"."+dir+".c_r", []int{h}, false, 0.0, 0.5)
				add(p+"."+dir+".c_i", []int{h}, false, 0.0, 0.5)
				add(p+"."+dir+".skip_d", []int{h}, false, 0.0, 0.2)
			}
			add(p+".pw.weight", []int{2 * h, h}, true, 0.0, 0.15)
			add(p+".pw.bias", []int{2 * h}, false, 0.0, 0.1)
		}
	}
	add("head.weight", []int{4, h}, true, 0.0, 0.2)
	add("head.bias", []int{4}, false, 0.0, 0.1)

	cfgBytes, _ := json.Marshal(cfg)
	var out bytes.Buffer
	out.WriteString(bgxwMagic)
	var flags uint32
	if quantInt8 {
		flags = 1
	}
	_ = binary.Write(&out, binary.LittleEndian, uint32(bgxwVersion))
	_ = binary.Write(&out, binary.LittleEndian, flags)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(cfgBytes)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(specs)))
	out.Write(cfgBytes)

	for _, sp := range specs {
		dtype := DTypeFP32
		if quantInt8 && sp.quant {
			dtype = DTypeInt8PerChan
		}
		_ = binary.Write(&out, binary.LittleEndian, uint16(len(sp.name)))
		out.WriteByte(dtype)
		out.WriteByte(uint8(len(sp.shape)))
		out.WriteString(sp.name)
		for _, d := range sp.shape {
			_ = binary.Write(&out, binary.LittleEndian, uint32(d))
		}
		if dtype == DTypeFP32 {
			_ = binary.Write(&out, binary.LittleEndian, uint64(len(sp.vals)*4))
			for _, v := range sp.vals {
				_ = binary.Write(&out, binary.LittleEndian, v)
			}
		} else {
			oc := sp.shape[0]
			inner := len(sp.vals) / oc
			scales := make([]float32, oc)
			q := make([]int8, len(sp.vals))
			for o := 0; o < oc; o++ {
				var mx float32
				for k := 0; k < inner; k++ {
					av := float32(math.Abs(float64(sp.vals[o*inner+k])))
					if av > mx {
						mx = av
					}
				}
				sc := mx / 127.0
				if sc == 0 {
					sc = 1.0
				}
				scales[o] = sc
				for k := 0; k < inner; k++ {
					qv := math.Round(float64(sp.vals[o*inner+k] / sc))
					if qv > 127 {
						qv = 127
					} else if qv < -127 {
						qv = -127
					}
					q[o*inner+k] = int8(qv)
				}
			}
			_ = binary.Write(&out, binary.LittleEndian, uint64(oc*4+len(q)))
			for _, sc := range scales {
				_ = binary.Write(&out, binary.LittleEndian, sc)
			}
			for _, qi := range q {
				out.WriteByte(byte(qi))
			}
		}
	}
	return out.Bytes()
}

func itoa(i int) string {
	return string(rune('0' + i))
}

func TestSyntheticForwardAllFamiliesFP32AndINT8(t *testing.T) {
	T := 64
	mel := make([]float32, T*128)
	for i := range mel {
		mel[i] = float32(math.Sin(float64(i)*0.03) * 0.5)
	}
	for _, fam := range []string{"A", "B", "D"} {
		bF32 := makeSyntheticBGXW(t, fam, false)
		bI8 := makeSyntheticBGXW(t, fam, true)
		mF32, err := LoadReader(bytes.NewReader(bF32))
		if err != nil {
			t.Fatalf("Load %s FP32: %v", fam, err)
		}
		mI8, err := LoadReader(bytes.NewReader(bI8))
		if err != nil {
			t.Fatalf("Load %s INT8: %v", fam, err)
		}
		oF32, err := mF32.Forward(mel, T)
		if err != nil {
			t.Fatalf("Forward %s FP32: %v", fam, err)
		}
		oI8, err := mI8.Forward(mel, T)
		if err != nil {
			t.Fatalf("Forward %s INT8: %v", fam, err)
		}
		var maxDiff float64
		for i := 0; i < T; i++ {
			for _, pair := range [][2]float32{
				{oF32.BeatLogit[i], oI8.BeatLogit[i]},
				{oF32.DownLogit[i], oI8.DownLogit[i]},
				{oF32.BeatOffset[i], oI8.BeatOffset[i]},
				{oF32.DownOffset[i], oI8.DownOffset[i]},
			} {
				if math.IsNaN(float64(pair[0])) || math.IsNaN(float64(pair[1])) {
					t.Fatalf("NaN output in family %s", fam)
				}
				if d := math.Abs(float64(pair[0] - pair[1])); d > maxDiff {
					maxDiff = d
				}
			}
		}
		if maxDiff > 0.05 {
			t.Fatalf("family %s INT8 vs FP32 max diff %g > 0.05", fam, maxDiff)
		}
	}
}

func TestMalformedBGXWRejectedWithoutPanicOrOOM(t *testing.T) {
	// 1. Review r5 #3 exact reproducer: FromBGXW with rank-0 / nil Shape on head.weight must return error, never panic
	names := []string{
		"stem.bn_in.scale", "stem.bn_in.bias",
		"stem.conv1.weight", "stem.conv1.bias",
		"stem.conv2.weight", "stem.conv2.bias",
		"stem.proj.weight", "stem.proj.bias",
	}
	ts := map[string]*Tensor{}
	for _, n := range names {
		ts[n] = &Tensor{Name: n, Shape: []int{1}, F32: []float32{1}}
	}
	ts["head.weight"] = &Tensor{Name: "head.weight", Shape: nil}
	ts["head.bias"] = &Tensor{Name: "head.bias", Shape: []int{1}, F32: []float32{0}}
	f := &BGXWFile{Config: Config{Family: "A", C1: 1, C2: 1, H: 1, Dilations: []int{1}}, Tensors: ts}
	if _, err := FromBGXW(f); err == nil {
		t.Fatalf("expected error from malformed FromBGXW tensors, got nil")
	}

	// 2. Header with cfgLen=0xFFFFFFFF must be rejected immediately without allocating
	var bCfg bytes.Buffer
	bCfg.WriteString(bgxwMagic)
	_ = binary.Write(&bCfg, binary.LittleEndian, uint32(bgxwVersion))
	_ = binary.Write(&bCfg, binary.LittleEndian, uint32(0))
	_ = binary.Write(&bCfg, binary.LittleEndian, uint32(0xFFFFFFFF))
	_ = binary.Write(&bCfg, binary.LittleEndian, uint32(1))
	if _, err := ReadBGXW(&bCfg); err == nil {
		t.Fatalf("expected error on cfgLen=0xFFFFFFFF")
	}

	// 3. Header with numTensors=0 or numTensors=0xFFFFFFFF must be rejected
	for _, nt := range []uint32{0, 0xFFFFFFFF} {
		var bNT bytes.Buffer
		bNT.WriteString(bgxwMagic)
		_ = binary.Write(&bNT, binary.LittleEndian, uint32(bgxwVersion))
		_ = binary.Write(&bNT, binary.LittleEndian, uint32(0))
		_ = binary.Write(&bNT, binary.LittleEndian, uint32(2))
		_ = binary.Write(&bNT, binary.LittleEndian, nt)
		bNT.WriteString("{}")
		if _, err := ReadBGXW(&bNT); err == nil {
			t.Fatalf("expected error on numTensors=%d", nt)
		}
	}

	// 4. Tensor shape overflow and attacker-sized dataBytes on truncated stream
	minCfg := `{"bn_folded":true,"quantize":"fp32"}`
	var bOv bytes.Buffer
	bOv.WriteString(bgxwMagic)
	_ = binary.Write(&bOv, binary.LittleEndian, uint32(bgxwVersion))
	_ = binary.Write(&bOv, binary.LittleEndian, uint32(0))
	_ = binary.Write(&bOv, binary.LittleEndian, uint32(len(minCfg)))
	_ = binary.Write(&bOv, binary.LittleEndian, uint32(1))
	bOv.WriteString(minCfg)
	_ = binary.Write(&bOv, binary.LittleEndian, uint16(1))
	bOv.WriteByte(DTypeFP32)
	bOv.WriteByte(3)
	bOv.WriteString("x")
	_ = binary.Write(&bOv, binary.LittleEndian, uint32(0x00100000))
	_ = binary.Write(&bOv, binary.LittleEndian, uint32(0x00100000))
	_ = binary.Write(&bOv, binary.LittleEndian, uint32(0x00100000))
	_ = binary.Write(&bOv, binary.LittleEndian, uint64(0xFFFFFFFFFFFFFFFC))
	if _, err := ReadBGXW(&bOv); err == nil {
		t.Fatalf("expected error on shape overflow / oversized dataBytes")
	}

	// 5. Valid-sized 16 MiB payload claimed on a 0-byte truncated stream must fail fast via bounded chunk read
	var bTrunc bytes.Buffer
	bTrunc.WriteString(bgxwMagic)
	_ = binary.Write(&bTrunc, binary.LittleEndian, uint32(bgxwVersion))
	_ = binary.Write(&bTrunc, binary.LittleEndian, uint32(0))
	_ = binary.Write(&bTrunc, binary.LittleEndian, uint32(len(minCfg)))
	_ = binary.Write(&bTrunc, binary.LittleEndian, uint32(1))
	bTrunc.WriteString(minCfg)
	_ = binary.Write(&bTrunc, binary.LittleEndian, uint16(1))
	bTrunc.WriteByte(DTypeFP32)
	bTrunc.WriteByte(1)
	bTrunc.WriteString("w")
	_ = binary.Write(&bTrunc, binary.LittleEndian, uint32(4*1024*1024)) // 16 MiB FP32
	_ = binary.Write(&bTrunc, binary.LittleEndian, uint64(16*1024*1024))
	if _, err := ReadBGXW(&bTrunc); err == nil {
		t.Fatalf("expected EOF error on truncated 16 MiB tensor payload")
	}

	// 6. Wrong backing slice length on valid-looking BGXWFile must error cleanly in FromBGXW
	validBytes := makeSyntheticBGXW(t, "D", false)
	parsed, err := ReadBGXW(bytes.NewReader(validBytes))
	if err != nil {
		t.Fatalf("ReadBGXW valid synthetic: %v", err)
	}
	parsed.Tensors["head.weight"].F32 = parsed.Tensors["head.weight"].F32[:1]
	if _, err := FromBGXW(parsed); err == nil {
		t.Fatalf("expected error when head.weight backing slice is truncated")
	}

	// 7. Strict quantize/bn_folded/flags consistency and finite FP32 / positive finite INT8 scale validation
	validInt8Bytes := makeSyntheticBGXW(t, "D", true)
	mutateFirstTensorPayload := func(src []byte, wantDType uint8, mut func(payload []byte)) []byte {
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

	strictCases := []struct {
		name string
		blob []byte
	}{
		{"invalid_quantize", func() []byte {
			b := bytes.Replace(validInt8Bytes, []byte(`"quantize":"int8"`), []byte(`"quantize":"garb"`), 1)
			if bytes.Equal(b, validInt8Bytes) {
				t.Fatal("failed to mutate quantize")
			}
			return b
		}()},
		{"bn_folded_false", func() []byte {
			cfgLen := int(binary.LittleEndian.Uint32(validBytes[12:16]))
			var c Config
			if err := json.Unmarshal(validBytes[20:20+cfgLen], &c); err != nil {
				t.Fatal(err)
			}
			c.BNFolded = false
			nc, _ := json.Marshal(c)
			var buf bytes.Buffer
			buf.Write(validBytes[:12])
			var cl [4]byte
			binary.LittleEndian.PutUint32(cl[:], uint32(len(nc)))
			buf.Write(cl[:])
			buf.Write(validBytes[16:20])
			buf.Write(nc)
			buf.Write(validBytes[20+cfgLen:])
			return buf.Bytes()
		}()},
		{"flags_quantize_mismatch_fp32", func() []byte {
			b := append([]byte(nil), validBytes...)
			binary.LittleEndian.PutUint32(b[8:12], 1)
			return b
		}()},
		{"flags_quantize_mismatch_int8", func() []byte {
			b := append([]byte(nil), validInt8Bytes...)
			binary.LittleEndian.PutUint32(b[8:12], 0)
			return b
		}()},
		{"fp32_config_with_int8_tensor", func() []byte {
			b := bytes.Replace(validInt8Bytes, []byte(`"quantize":"int8"`), []byte(`"quantize":"fp32"`), 1)
			binary.LittleEndian.PutUint32(b[8:12], 0)
			return b
		}()},
		{"int8_nan_scale", mutateFirstTensorPayload(validInt8Bytes, DTypeInt8PerChan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(float32(math.NaN())))
		})},
		{"int8_zero_scale", mutateFirstTensorPayload(validInt8Bytes, DTypeInt8PerChan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(0))
		})},
		{"int8_neg_scale", mutateFirstTensorPayload(validInt8Bytes, DTypeInt8PerChan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(-0.01))
		})},
		{"int8_inf_scale", mutateFirstTensorPayload(validInt8Bytes, DTypeInt8PerChan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(float32(math.Inf(1))))
		})},
		{"int8_overflow_scale", mutateFirstTensorPayload(validInt8Bytes, DTypeInt8PerChan, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(math.MaxFloat32))
		})},
		{"fp32_nan_weight", mutateFirstTensorPayload(validBytes, DTypeFP32, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(float32(math.NaN())))
		})},
		{"fp32_inf_weight", mutateFirstTensorPayload(validBytes, DTypeFP32, func(p []byte) {
			binary.LittleEndian.PutUint32(p[0:4], math.Float32bits(float32(math.Inf(-1))))
		})},
	}
	for _, tc := range strictCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadReader(bytes.NewReader(tc.blob)); err == nil {
				t.Fatalf("case %s: expected error, got nil", tc.name)
			}
		})
	}
}
