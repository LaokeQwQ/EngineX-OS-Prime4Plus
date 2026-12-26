package beatgrid

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

func buildSyntheticEBGW(t *testing.T, c ModelConfig, fill float32) []byte {
	t.Helper()
	if c.Pool2 == 0 {
		c.Pool2 = 4
	}
	melPool := melBins / 4 / c.Pool2
	specs := []struct {
		name  string
		shape []int
	}{
		{"conv1.w", []int{c.C1, 1, 3, 3}},
		{"conv1.b", []int{c.C1}},
		{"dw2.w", []int{c.C1, 1, 3, 3}},
		{"dw2.b", []int{c.C1}},
		{"pw2.w", []int{c.C2, c.C1, 1, 1}},
		{"pw2.b", []int{c.C2}},
		{"proj.w", []int{c.Ch, c.C2 * melPool}},
		{"proj.b", []int{c.Ch}},
		{"bnp.scale", []int{c.Ch}},
		{"bnp.shift", []int{c.Ch}},
		{"head.w", []int{2 * c.Stride, c.Ch}},
		{"head.b", []int{2 * c.Stride}},
	}
	for i := 0; i < c.Blocks; i++ {
		specs = append(specs,
			struct {
				name  string
				shape []int
			}{fmt.Sprintf("tcn%d.w", i), []int{c.Ch, c.Ch, c.Kernel}},
			struct {
				name  string
				shape []int
			}{fmt.Sprintf("tcn%d.b", i), []int{c.Ch}},
		)
	}
	var tensors []tensorInfo
	total := 0
	for _, s := range specs {
		cnt := 1
		for _, d := range s.shape {
			cnt *= d
		}
		total += cnt
		tensors = append(tensors, tensorInfo{Name: s.name, Shape: s.shape})
	}
	hdr, err := json.Marshal(struct {
		Cfg     ModelConfig  `json:"cfg"`
		Tensors []tensorInfo `json:"tensors"`
	}{Cfg: c, Tensors: tensors})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.WriteString("EBGW")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(hdr)))
	buf.Write(hdr)
	bits := math.Float32bits(fill)
	for i := 0; i < total; i++ {
		_ = binary.Write(&buf, binary.LittleEndian, bits)
	}
	return buf.Bytes()
}

func TestDefaultModelEmbedded(t *testing.T) {
	restore := SetOverrideModelPath(filepath.Join(t.TempDir(), "missing-override.ebgw"))
	defer restore()

	m, err := DefaultModel()
	if err != nil {
		t.Fatalf("DefaultModel embedded: %v", err)
	}
	if m.Format() != "BGXW" || m.Family() != "D" {
		t.Fatalf("unexpected embedded format/family: %s/%s", m.Format(), m.Family())
	}
	if m.Cfg.C1 != 16 || m.Cfg.C2 != 32 || m.Cfg.Ch != 90 || m.Cfg.Blocks != 6 || m.Cfg.Kernel != 3 || m.Cfg.Stride != 1 || m.Cfg.Pool2 != 2 {
		t.Fatalf("unexpected embedded config: %+v", m.Cfg)
	}
	x, _ := synthKicks(44100, 128, 0.3, 20, 42)
	res, err := Analyze(x, 44100, Options{})
	if err != nil {
		t.Fatalf("Analyze with embedded model: %v", err)
	}
	if math.Abs(res.Grid.BPM-128) > 0.5 {
		t.Fatalf("embedded model BPM = %.2f, want ~128", res.Grid.BPM)
	}
}

func TestDefaultModelOverrideLifecycleAndErrorFallback(t *testing.T) {
	p := filepath.Join(t.TempDir(), "beatgrid-model.ebgw")
	restore := SetOverrideModelPath(p)
	defer restore()

	// 1. Absent override uses embedded BGXW DiagSSM model (Ch=90).
	m0, err := DefaultModel()
	if err != nil {
		t.Fatalf("absent override: %v", err)
	}
	if m0.Format() != "BGXW" || m0.Family() != "D" || m0.Cfg.Ch != 90 {
		t.Fatalf("expected embedded BGXW/D Ch=90, got %s/%s Ch=%d", m0.Format(), m0.Family(), m0.Cfg.Ch)
	}

	// 2. Valid drop-in override replaces embedded model and caches.
	blob1 := buildSyntheticEBGW(t, ModelConfig{C1: 1, C2: 1, Ch: 2, Blocks: 1, Kernel: 3, Stride: 1, Pool2: 4}, 0.01)
	if err := os.WriteFile(p, blob1, 0o644); err != nil {
		t.Fatal(err)
	}
	m1, err := DefaultModel()
	if err != nil {
		t.Fatalf("valid override: %v", err)
	}
	if m1.Format() != "EBGW" || m1.Cfg.Ch != 2 || m1.Cfg.Stride != 1 {
		t.Fatalf("expected EBGW override Ch=2 Stride=1, got fmt=%s cfg=%+v", m1.Format(), m1.Cfg)
	}
	m1Again, err := DefaultModel()
	if err != nil || m1Again != m1 {
		t.Fatalf("expected cached override pointer, got %v %v", m1Again == m1, err)
	}

	// 3. Updated override file invalidates cache and loads new weights.
	blob2 := buildSyntheticEBGW(t, ModelConfig{C1: 1, C2: 1, Ch: 3, Blocks: 1, Kernel: 3, Stride: 1, Pool2: 4}, 0.02)
	if err := os.WriteFile(p, blob2, 0o644); err != nil {
		t.Fatal(err)
	}
	m2, err := DefaultModel()
	if err != nil {
		t.Fatalf("updated override: %v", err)
	}
	if m2.Cfg.Ch != 3 {
		t.Fatalf("expected reloaded Ch=3, got %d", m2.Cfg.Ch)
	}

	// 4. Corrupt override returns an error (so Refine falls back to DSP) rather than hiding corruption.
	if err := os.WriteFile(p, []byte("not-ebgw"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DefaultModel(); err == nil {
		t.Fatal("expected error for corrupt override")
	}
	x, _ := synthKicks(44100, 128, 0.3, 12, 7)
	dspRes := &analyzer.Result{
		BPM:       128,
		FirstBeat: 0.3,
		Beatgrid: []analyzer.BeatMarker{
			{SampleOffset: 0.3 * 44100, BeatNumber: 0, NumBeats: 20},
			{SampleOffset: (0.3 + 20*(60.0/128.0)) * 44100, BeatNumber: 20},
		},
	}
	used, _, rerr := Refine(&analyzer.Audio{Samples: x, SampleRate: 44100}, dspRes, Options{})
	if used || rerr == nil || dspRes.BPM != 128 || dspRes.FirstBeat != 0.3 {
		t.Fatalf("expected Refine failure to leave dspRes untouched: used=%v err=%v res=%+v", used, rerr, dspRes)
	}

	// 5. Removing override returns cleanly to embedded model.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	m3, err := DefaultModel()
	if err != nil || m3.Format() != "BGXW" || m3.Cfg.Ch != 90 {
		t.Fatalf("after removal: err=%v fmt=%s cfg=%+v", err, m3.Format(), m3)
	}
}
