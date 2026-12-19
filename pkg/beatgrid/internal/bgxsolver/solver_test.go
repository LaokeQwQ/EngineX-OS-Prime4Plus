package bgxsolver

import (
	"math"
	"testing"
)

func synthActivations(durSec, fps float64, beatTimes []float64, meter int) (beat, down []float64) {
	n := int(durSec * fps)
	beat = make([]float64, n)
	down = make([]float64, n)
	sigma := 0.018
	for idx, bt := range beatTimes {
		c := int(math.Round(bt * fps))
		for k := c - 4; k <= c+4; k++ {
			if k < 0 || k >= n {
				continue
			}
			dt := float64(k)/fps - bt
			v := math.Exp(-0.5 * (dt / sigma) * (dt / sigma))
			if v > beat[k] {
				beat[k] = v
			}
			if idx%meter == 0 && v > down[k] {
				down[k] = v
			}
		}
	}
	return beat, down
}

func TestSolveV12Constant44(t *testing.T) {
	fps := 50.0
	dur := 60.0
	period := 0.5 // 120 BPM
	var beats []float64
	for bt := 0.25; bt < dur; bt += period {
		beats = append(beats, bt)
	}
	beatAct, downAct := synthActivations(dur, fps, beats, 4)
	res := SolveV12(beatAct, downAct, DefaultV12Config(), nil, 0)
	if res.Error != nil {
		t.Fatalf("unexpected error: %s", *res.Error)
	}
	if res.BPM == nil || math.Abs(*res.BPM-120.0) > 0.1 {
		t.Fatalf("BPM = %v, want 120.0", res.BPM)
	}
	if res.Solver.V11Dynamic == nil || *res.Solver.V11Dynamic {
		t.Fatalf("expected constant track, got dynamic=%v", res.Solver.V11Dynamic)
	}
	if res.Solver.MeterHat == nil || *res.Solver.MeterHat != 4 {
		t.Fatalf("expected meter_hat=4, got %v", res.Solver.MeterHat)
	}
	if res.Solver.BarAbstain == nil || *res.Solver.BarAbstain {
		t.Fatalf("expected bar_abstain=false")
	}
	if len(res.Downbeats) < 20 {
		t.Fatalf("too few downbeats: %d", len(res.Downbeats))
	}
}

func TestSolveV12Non44MeterAbstention(t *testing.T) {
	fps := 50.0
	dur := 60.0
	period := 0.5
	var beats []float64
	for bt := 0.2; bt < dur; bt += period {
		beats = append(beats, bt)
	}
	beatAct, downAct := synthActivations(dur, fps, beats, 5)
	res := SolveV12(beatAct, downAct, DefaultV12Config(), nil, 0)
	if res.Error != nil {
		t.Fatalf("unexpected error: %s", *res.Error)
	}
	if res.Solver.MeterHat == nil || *res.Solver.MeterHat != 5 {
		t.Fatalf("expected meter_hat=5, got %v", res.Solver.MeterHat)
	}
	if res.Solver.BarAbstain == nil || !*res.Solver.BarAbstain {
		t.Fatalf("expected bar_abstain=true for 5/4 meter")
	}
	if len(res.Downbeats) != 0 || len(res.Markers) != 0 {
		t.Fatalf("expected empty downbeats/markers when abstaining, got %d/%d", len(res.Downbeats), len(res.Markers))
	}
	if len(res.Solver.DownbeatsMeter) < 20 {
		t.Fatalf("expected downbeats_meter populated, got %d", len(res.Solver.DownbeatsMeter))
	}
}

func TestSolveV12DynamicRamp(t *testing.T) {
	fps := 50.0
	dur := 120.0
	var beats []float64
	tCur := 0.2
	for tCur < dur {
		beats = append(beats, tCur)
		// Gradual tempo ramp from 118 BPM to 126 BPM across 120s
		bpm := 118.0 + 8.0*(tCur/dur)
		tCur += 60.0 / bpm
	}
	beatAct, downAct := synthActivations(dur, fps, beats, 4)
	res := SolveV12(beatAct, downAct, DefaultV12Config(), nil, 0)
	if res.Error != nil {
		t.Fatalf("unexpected error: %s", *res.Error)
	}
	if res.Solver.V11Dynamic == nil || !*res.Solver.V11Dynamic {
		d95 := 0.0
		if res.Solver.V11D95Ms != nil {
			d95 = *res.Solver.V11D95Ms
		}
		t.Fatalf("expected dynamic=true on ramp track (D95=%.2f ms)", d95)
	}
	// Verify monotonicity
	for i := 1; i < len(res.Beats); i++ {
		if res.Beats[i] <= res.Beats[i-1] {
			t.Fatalf("non-monotone beat at %d", i)
		}
	}
}
