package beatgrid

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func encodeRawEBGW(hdrLen uint32, hdr, payload []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString("EBGW")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
	_ = binary.Write(&buf, binary.LittleEndian, hdrLen)
	buf.Write(hdr)
	buf.Write(payload)
	return buf.Bytes()
}

func encodeMetaEBGW(t *testing.T, cfg ModelConfig, tensors []tensorInfo, payload []byte) []byte {
	t.Helper()
	hdr, err := json.Marshal(struct {
		Cfg     ModelConfig  `json:"cfg"`
		Tensors []tensorInfo `json:"tensors"`
	}{Cfg: cfg, Tensors: tensors})
	if err != nil {
		t.Fatal(err)
	}
	return encodeRawEBGW(uint32(len(hdr)), hdr, payload)
}

func TestCheckedMulCountRejectsOverflowAndBounds(t *testing.T) {
	if got, ok := checkedMulCount(maxTensorFloats, 64, 64, 3); !ok || got != 12288 {
		t.Fatalf("checkedMulCount(64,64,3) = (%d, %v), want (12288, true)", got, ok)
	}
	cases := []struct {
		name  string
		limit uint64
		dims  []int
	}{
		{"empty", maxTensorFloats, nil},
		{"too_many_dims", maxTensorFloats, []int{1, 1, 1, 1, 1, 1, 1, 1, 1}},
		{"zero_dim", maxTensorFloats, []int{4, 0}},
		{"negative_dim", maxTensorFloats, []int{4, -2}},
		{"dim_over_max", maxTensorFloats, []int{maxTensorDim + 1}},
		{"wrap32_65536x65536", maxTensorFloats, []int{65536, 65536}},
		{"sign32_32768x65536", maxTensorFloats, []int{32768, 65536}},
		{"wrap32_0x40000000x4", maxTensorFloats, []int{0x40000000, 4}},
		{"wrap32_bytes_268435456x4", maxTensorFloats, []int{268435456, 4}},
		{"over_float_limit", maxTensorFloats, []int{4097, 4096}},
		{"over_int32_bytes_unbounded_limit", math.MaxUint64, []int{1 << 15, 1 << 15}},
		{"over_max_dim_unbounded_limit", math.MaxUint64, []int{0x40000000, 4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if cnt, ok := checkedMulCount(tc.limit, tc.dims...); ok || cnt != 0 {
				t.Fatalf("checkedMulCount(%d, %v) = (%d, %v), want (0, false)", tc.limit, tc.dims, cnt, ok)
			}
		})
	}
}

func TestLoadModelRejectsMalformedOverflowAndOversizedConfigs(t *testing.T) {
	validCfg := ModelConfig{C1: 1, C2: 1, Ch: 2, Blocks: 1, Kernel: 3, Stride: 1, Pool2: 4}

	t.Run("header_length_bounds_and_32bit_overflow", func(t *testing.T) {
		hdr := []byte(`{"cfg":{"c1":1,"c2":1,"ch":2,"blocks":1,"kernel":3,"stride":1,"pool2":4},"tensors":[]}`)
		for _, tc := range []struct {
			name   string
			hdrLen uint32
		}{
			{"zero", 0},
			{"past_eof", uint32(len(hdr) + 1)},
			{"int32_max", 0x7fffffff},
			{"uint32_max", 0xffffffff},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m, err := LoadModel(encodeRawEBGW(tc.hdrLen, hdr, nil))
				if err == nil || m != nil {
					t.Fatalf("LoadModel(%s) = (%v, %v), want error", tc.name, m, err)
				}
			})
		}
	})

	t.Run("tensor_shape_overflow_and_truncation", func(t *testing.T) {
		cases := []struct {
			name    string
			shape   []int
			payload []byte
			wantSub string
		}{
			// 32-bit int wraps 65536*65536 == 0, which bypassed off+4*cnt > len(blob) without checked math.
			{"wrap32_65536x65536", []int{65536, 65536}, nil, "bad tensor shape"},
			{"sign32_32768x65536", []int{32768, 65536}, nil, "bad tensor shape"},
			{"wrap32_0x40000000x4", []int{0x40000000, 4}, make([]byte, 16), "bad tensor shape"},
			{"wrap32_bytes_268435456x4", []int{268435456, 4}, make([]byte, 16), "bad tensor shape"},
			{"over_maxTensorFloats", []int{1 << 20, 32}, make([]byte, 16), "bad tensor shape"},
			{"valid_limit_but_truncated", []int{4096, 4096}, make([]byte, 64), "truncated"},
			{"empty_shape", []int{}, nil, "bad tensor shape"},
			{"zero_dim", []int{16, 0}, nil, "bad tensor shape"},
			{"negative_dim", []int{16, -9}, nil, "bad tensor shape"},
			{"too_many_dims", []int{1, 1, 1, 1, 1, 1, 1, 1, 1}, nil, "bad tensor shape"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				blob := encodeMetaEBGW(t, validCfg, []tensorInfo{{Name: "conv1.w", Shape: tc.shape}}, tc.payload)
				m, err := LoadModel(blob)
				if err == nil || m != nil {
					t.Fatalf("LoadModel(%s) = (%v, %v), want error", tc.name, m, err)
				}
				if !strings.Contains(err.Error(), tc.wantSub) {
					t.Fatalf("LoadModel(%s) error = %q, want substring %q", tc.name, err.Error(), tc.wantSub)
				}
			})
		}
	})

	t.Run("oversized_config_products", func(t *testing.T) {
		configs := []struct {
			name string
			cfg  ModelConfig
		}{
			{"c1_over_max", ModelConfig{C1: 65536, C2: 65536, Ch: 64, Blocks: 1, Kernel: 3, Stride: 2, Pool2: 4}},
			{"ch_over_max", ModelConfig{C1: 16, C2: 32, Ch: 1 << 20, Blocks: 1, Kernel: 3, Stride: 2, Pool2: 4}},
			{"kernel_over_max", ModelConfig{C1: 16, C2: 32, Ch: 64, Blocks: 1, Kernel: 65, Stride: 2, Pool2: 4}},
			{"blocks_over_max", ModelConfig{C1: 16, C2: 32, Ch: 64, Blocks: 17, Kernel: 3, Stride: 2, Pool2: 4}},
			{"stride_over_max", ModelConfig{C1: 16, C2: 32, Ch: 64, Blocks: 1, Kernel: 3, Stride: 9, Pool2: 4}},
			{"bad_pool2", ModelConfig{C1: 16, C2: 32, Ch: 64, Blocks: 1, Kernel: 3, Stride: 2, Pool2: 3}},
			// Each field within scalar caps, but proj.w = 1024*1024*32 exceeds maxTensorFloats.
			{"proj_product_over_limit", ModelConfig{C1: 1024, C2: 1024, Ch: 1024, Blocks: 1, Kernel: 3, Stride: 1, Pool2: 1}},
			// Each tensor <= maxTensorFloats, but aggregate TCN weights exceed maxTensorFloats.
			{"aggregate_tcn_over_limit", ModelConfig{C1: 16, C2: 32, Ch: 1024, Blocks: 16, Kernel: 3, Stride: 2, Pool2: 4}},
		}
		for _, tc := range configs {
			t.Run(tc.name, func(t *testing.T) {
				blob := encodeMetaEBGW(t, tc.cfg, nil, nil)
				m, err := LoadModel(blob)
				if err == nil || m != nil {
					t.Fatalf("LoadModel(%s) = (%v, %v), want error", tc.name, m, err)
				}
			})
		}
	})

	t.Run("duplicate_trailing_and_wrong_shape", func(t *testing.T) {
		valid := buildSyntheticEBGW(t, validCfg, 0.01)
		if _, err := LoadModel(append(append([]byte(nil), valid...), 0, 0, 0, 0)); err == nil {
			t.Fatal("expected error for trailing model data")
		}
		dupBlob := encodeMetaEBGW(t, validCfg, []tensorInfo{
			{Name: "conv1.w", Shape: []int{1, 9}},
			{Name: "conv1.w", Shape: []int{1, 9}},
		}, make([]byte, 2*9*4))
		if _, err := LoadModel(dupBlob); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("expected duplicate tensor error, got %v", err)
		}
		wrongShape := encodeMetaEBGW(t, validCfg, []tensorInfo{
			{Name: "conv1.w", Shape: []int{16, 16}},
		}, make([]byte, 16*16*4))
		if _, err := LoadModel(wrongShape); err == nil || !strings.Contains(err.Error(), "want 9") {
			t.Fatalf("expected shape mismatch error, got %v", err)
		}
	})
}

func TestModelForwardRejectsOversizedT(t *testing.T) {
	m, err := LoadModel(buildSyntheticEBGW(t, ModelConfig{C1: 1, C2: 1, Ch: 2, Blocks: 1, Kernel: 3, Stride: 1, Pool2: 4}, 0.01))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Forward(nil, math.MaxInt32, nil); err == nil {
		t.Fatal("expected Forward to reject oversized T cleanly")
	}
}
