package bgxmodel

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

const (
	bgxwMagic              = "BGXW"
	bgxwVersion            = 1
	DTypeFP32        uint8 = 0
	DTypeInt8PerChan uint8 = 1

	// Defensive bounds preventing OOM / integer overflow on malformed or untrusted .bgxw inputs.
	maxBGXWCfgBytes    uint32 = 1 << 20   // 1 MiB JSON config header
	maxBGXWTensors     uint32 = 4096      // max tensors in a single model archive
	maxBGXWNameLen     uint16 = 1024      // max tensor name length
	maxBGXWNDim        int    = 8         // max tensor rank
	maxBGXWDim         uint64 = 1 << 24   // max single dimension size
	maxBGXWTensorBytes uint64 = 64 << 20  // 64 MiB max payload per tensor
	maxBGXWTotalBytes  uint64 = 256 << 20 // 256 MiB max total tensor payload per file
	bgxwReadChunkBytes int    = 64 * 1024 // bounded incremental read chunk on truncated streams
)

// Config holds the architecture metadata stored in a .bgxw header.
type Config struct {
	Family    string `json:"family"`
	Size      int    `json:"size"`
	C1        int    `json:"c1"`
	C2        int    `json:"c2"`
	H         int    `json:"h"`
	Dilations []int  `json:"dilations,omitempty"`
	NLayers   int    `json:"n_layers,omitempty"`
	BNFolded  bool   `json:"bn_folded"`
	Quantize  string `json:"quantize"`
}

// Tensor holds either FP32 data or per-output-channel symmetric INT8 data.
type Tensor struct {
	Name   string
	DType  uint8
	Shape  []int
	F32    []float32
	Scales []float32
	I8     []int8
}

// Numel returns the total number of scalar elements in the tensor (0 on empty/invalid/overflow shape).
func (t *Tensor) Numel() int {
	if t == nil || len(t.Shape) == 0 {
		return 0
	}
	var n uint64 = 1
	for _, d := range t.Shape {
		if d <= 0 {
			return 0
		}
		ud := uint64(d)
		if n > uint64(math.MaxInt)/ud {
			return 0
		}
		n *= ud
	}
	return int(n)
}

// readExactBounded reads exactly n bytes from r without pre-allocating large buffers on
// truncated streams (reads in chunks up to bgxwReadChunkBytes).
func readExactBounded(r io.Reader, n uint64) ([]byte, error) {
	if n > maxBGXWTensorBytes {
		return nil, fmt.Errorf("bgxw: read length %d exceeds limit %d", n, maxBGXWTensorBytes)
	}
	total := int(n)
	if total <= bgxwReadChunkBytes {
		buf := make([]byte, total)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return buf, nil
	}
	out := make([]byte, 0, bgxwReadChunkBytes)
	chunk := make([]byte, bgxwReadChunkBytes)
	rem := total
	for rem > 0 {
		want := bgxwReadChunkBytes
		if rem < want {
			want = rem
		}
		if _, err := io.ReadFull(r, chunk[:want]); err != nil {
			return nil, err
		}
		out = append(out, chunk[:want]...)
		rem -= want
	}
	return out, nil
}

// BGXWFile holds parsed config and named tensors from a .bgxw file.
type BGXWFile struct {
	Version uint32
	Flags   uint32
	Config  Config
	Tensors map[string]*Tensor
}

// ReadBGXWFile reads a .bgxw file from disk.
func ReadBGXWFile(path string) (*BGXWFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadBGXW(bufio.NewReaderSize(f, 64*1024))
}

// ReadBGXW parses a .bgxw stream with strict bounds and overflow checks prior to allocation.
func ReadBGXW(r io.Reader) (*BGXWFile, error) {
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return nil, fmt.Errorf("bgxw: read magic: %w", err)
	}
	if string(magic[:]) != bgxwMagic {
		return nil, fmt.Errorf("bgxw: invalid magic %q", string(magic[:]))
	}
	var hdr [16]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, fmt.Errorf("bgxw: read header: %w", err)
	}
	ver := binary.LittleEndian.Uint32(hdr[0:4])
	if ver != bgxwVersion {
		return nil, fmt.Errorf("bgxw: unsupported version %d", ver)
	}
	flags := binary.LittleEndian.Uint32(hdr[4:8])
	if flags & ^uint32(1) != 0 {
		return nil, fmt.Errorf("bgxw: unsupported flags 0x%x", flags)
	}
	cfgLen := binary.LittleEndian.Uint32(hdr[8:12])
	numTensors := binary.LittleEndian.Uint32(hdr[12:16])

	if cfgLen == 0 || cfgLen > maxBGXWCfgBytes {
		return nil, fmt.Errorf("bgxw: invalid config length %d (allowed 1..%d)", cfgLen, maxBGXWCfgBytes)
	}
	if numTensors == 0 || numTensors > maxBGXWTensors {
		return nil, fmt.Errorf("bgxw: invalid tensor count %d (allowed 1..%d)", numTensors, maxBGXWTensors)
	}

	cfgBytes, err := readExactBounded(r, uint64(cfgLen))
	if err != nil {
		return nil, fmt.Errorf("bgxw: read config: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
		return nil, fmt.Errorf("bgxw: parse config json: %w", err)
	}
	if cfg.Size < 0 {
		return nil, fmt.Errorf("bgxw: invalid config size %d", cfg.Size)
	}
	if !cfg.BNFolded {
		return nil, errors.New("bgxw: requires bn_folded=true")
	}
	var wantFlags uint32
	switch cfg.Quantize {
	case "fp32":
		wantFlags = 0
	case "int8":
		wantFlags = 1
	default:
		return nil, fmt.Errorf("bgxw: unsupported quantize %q", cfg.Quantize)
	}
	if flags != wantFlags {
		return nil, fmt.Errorf("bgxw: flags 0x%x disagree with quantize %q", flags, cfg.Quantize)
	}

	initCap := int(numTensors)
	if initCap > 256 {
		initCap = 256
	}
	tensors := make(map[string]*Tensor, initCap)
	var totalBytes uint64

	for i := uint32(0); i < numTensors; i++ {
		var th [4]byte
		if _, err := io.ReadFull(r, th[:]); err != nil {
			return nil, fmt.Errorf("bgxw: read tensor %d header: %w", i, err)
		}
		nameLen := binary.LittleEndian.Uint16(th[0:2])
		dtype := th[2]
		ndim := int(th[3])

		if nameLen == 0 || nameLen > maxBGXWNameLen {
			return nil, fmt.Errorf("bgxw: tensor %d invalid name length %d", i, nameLen)
		}
		if dtype != DTypeFP32 && dtype != DTypeInt8PerChan {
			return nil, fmt.Errorf("bgxw: tensor %d unknown dtype %d", i, dtype)
		}
		if cfg.Quantize == "fp32" && dtype == DTypeInt8PerChan {
			return nil, fmt.Errorf("bgxw: fp32 model cannot contain int8 tensor %d", i)
		}
		if ndim == 0 || ndim > maxBGXWNDim {
			return nil, fmt.Errorf("bgxw: tensor %d invalid ndim %d (allowed 1..%d)", i, ndim, maxBGXWNDim)
		}

		nameBytes := make([]byte, nameLen)
		if _, err := io.ReadFull(r, nameBytes); err != nil {
			return nil, fmt.Errorf("bgxw: read tensor %d name: %w", i, err)
		}
		name := string(nameBytes)
		if _, dup := tensors[name]; dup {
			return nil, fmt.Errorf("bgxw: duplicate tensor name %q", name)
		}

		shape := make([]int, ndim)
		var dimBuf [4]byte
		var numel uint64 = 1
		for d := 0; d < ndim; d++ {
			if _, err := io.ReadFull(r, dimBuf[:]); err != nil {
				return nil, fmt.Errorf("bgxw: read tensor %q shape: %w", name, err)
			}
			v := uint64(binary.LittleEndian.Uint32(dimBuf[:]))
			if v == 0 || v > maxBGXWDim {
				return nil, fmt.Errorf("bgxw: tensor %q invalid dim %d", name, v)
			}
			if numel > maxBGXWTensorBytes/v {
				return nil, fmt.Errorf("bgxw: tensor %q shape element count overflow", name)
			}
			numel *= v
			shape[d] = int(v)
		}

		var sizeBuf [8]byte
		if _, err := io.ReadFull(r, sizeBuf[:]); err != nil {
			return nil, fmt.Errorf("bgxw: read tensor %q data bytes: %w", name, err)
		}
		dataBytes := binary.LittleEndian.Uint64(sizeBuf[:])

		var expect uint64
		switch dtype {
		case DTypeFP32:
			if numel > maxBGXWTensorBytes/4 {
				return nil, fmt.Errorf("bgxw: tensor %q fp32 size exceeds limit", name)
			}
			expect = numel * 4
		case DTypeInt8PerChan:
			oc := uint64(shape[0])
			if oc > maxBGXWTensorBytes/4 || numel > maxBGXWTensorBytes-oc*4 {
				return nil, fmt.Errorf("bgxw: tensor %q int8 size exceeds limit", name)
			}
			expect = oc*4 + numel
		}
		if expect != dataBytes {
			return nil, fmt.Errorf("bgxw: tensor %q byte mismatch (expected %d, got %d)", name, expect, dataBytes)
		}
		if dataBytes > maxBGXWTensorBytes || totalBytes > maxBGXWTotalBytes-dataBytes {
			return nil, fmt.Errorf("bgxw: tensor %q payload (%d bytes) exceeds memory budget", name, dataBytes)
		}

		payload, err := readExactBounded(r, dataBytes)
		if err != nil {
			return nil, fmt.Errorf("bgxw: read tensor %q payload: %w", name, err)
		}
		totalBytes += dataBytes

		nElem := int(numel)
		t := &Tensor{
			Name:  name,
			DType: dtype,
			Shape: shape,
		}
		switch dtype {
		case DTypeFP32:
			t.F32 = make([]float32, nElem)
			for k := 0; k < nElem; k++ {
				v := math.Float32frombits(binary.LittleEndian.Uint32(payload[k*4 : k*4+4]))
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					return nil, fmt.Errorf("bgxw: fp32 tensor %q has non-finite value at %d", name, k)
				}
				t.F32[k] = v
			}
		case DTypeInt8PerChan:
			oc := shape[0]
			const maxInt8Scale = math.MaxFloat32 / 128.0
			t.Scales = make([]float32, oc)
			for c := 0; c < oc; c++ {
				sc := math.Float32frombits(binary.LittleEndian.Uint32(payload[c*4 : c*4+4]))
				if !(sc > 0) || math.IsInf(float64(sc), 0) || sc > maxInt8Scale {
					return nil, fmt.Errorf("bgxw: int8 tensor %q invalid scale %v at channel %d", name, sc, c)
				}
				t.Scales[c] = sc
			}
			raw := payload[oc*4:]
			t.I8 = make([]int8, nElem)
			for k := 0; k < nElem; k++ {
				t.I8[k] = int8(raw[k])
			}
		}
		tensors[name] = t
	}

	return &BGXWFile{
		Version: ver,
		Flags:   flags,
		Config:  cfg,
		Tensors: tensors,
	}, nil
}

// FoldBatchNorm folds BatchNorm1d/2d parameters into conv weights and biases in float64 precision.
// Exported so unit tests can independently verify folded vs unfolded equivalence.
func FoldBatchNorm(
	convW []float32, outC, innerDim int,
	bnWeight, bnBias, runningMean, runningVar []float32, eps float64,
) (foldedW []float32, foldedB []float32, err error) {
	if outC <= 0 || innerDim <= 0 || uint64(outC) > uint64(math.MaxInt)/uint64(innerDim) {
		return nil, nil, errors.New("FoldBatchNorm: invalid dimensions")
	}
	if len(convW) != outC*innerDim {
		return nil, nil, errors.New("FoldBatchNorm: convW size mismatch")
	}
	if len(bnWeight) != outC || len(bnBias) != outC || len(runningMean) != outC || len(runningVar) != outC {
		return nil, nil, errors.New("FoldBatchNorm: batchnorm parameter length mismatch")
	}
	foldedW = make([]float32, len(convW))
	foldedB = make([]float32, outC)
	for o := 0; o < outC; o++ {
		denom := float64(runningVar[o]) + eps
		if denom <= 0.0 || math.IsNaN(denom) || math.IsInf(denom, 0) {
			return nil, nil, errors.New("FoldBatchNorm: non-positive or non-finite variance")
		}
		invStd := float64(bnWeight[o]) / math.Sqrt(denom)
		foldedB[o] = float32(float64(bnBias[o]) - float64(runningMean[o])*invStd)
		base := o * innerDim
		for k := 0; k < innerDim; k++ {
			foldedW[base+k] = float32(float64(convW[base+k]) * invStd)
		}
	}
	return foldedW, foldedB, nil
}
