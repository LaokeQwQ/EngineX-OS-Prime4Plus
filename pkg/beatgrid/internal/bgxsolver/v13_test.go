package bgxsolver

import (
	"encoding/json"
	"math"
	"math/rand"
	"testing"
)

func synthActivationsV13(durSec, fps float64, beatTimes []float64, dbMask []bool, meter, phase int, subPos int, subAmp float64) (beat, down []float64) {
	n := int(math.Round(durSec * fps))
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
			isDown := false
			if dbMask != nil {
				isDown = dbMask[idx]
			} else {
				isDown = (idx % meter) == (phase % meter)
			}
			if isDown {
				if v > down[k] {
					down[k] = v
				}
			} else if subPos >= 0 && subAmp > 0.0 {
				if modPos(idx-phase, meter) == subPos {
					av := subAmp * v
					if av > down[k] {
						down[k] = av
					}
				}
			}
		}
	}
	return beat, down
}

func makeConstBeats(durSec, bpm, phaseSec float64) []float64 {
	p := 60.0 / bpm
	var beats []float64
	for t := phaseSec; t < durSec-0.05; t += p {
		beats = append(beats, t)
	}
	return beats
}

func makeRampBeats(durSec, bpm0, bpm1, phaseSec float64) []float64 {
	var beats []float64
	for t := phaseSec; t < durSec-0.05; {
		beats = append(beats, t)
		bpm := bpm0 + (bpm1-bpm0)*(t/durSec)
		t += 60.0 / bpm
	}
	return beats
}

func TestV13MMMonotonicityRealisticAndStress(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))
	tol := 1e-11

	// 1,000 realistic trials + 200 wide-weight stress trials
	for tr := 0; tr < 1000; tr++ {
		N := 48 + rng.Intn(80)
		n := make([]float64, N)
		y := make([]float64, N)
		w := make([]float64, N)
		p0 := 0.35 + 0.40*rng.Float64()
		phi := 0.5 * rng.Float64()
		var knots []float64
		for kn := 16.0; kn < float64(N-9); kn += 16.0 {
			knots = append(knots, kn)
		}
		sc := make([]float64, len(knots))
		for k := range knots {
			if rng.Float64() < 0.35 {
				sc[k] = rng.NormFloat64() * 0.008
			}
		}
		for i := 0; i < N; i++ {
			ni := float64(i)
			n[i] = ni
			yi := phi + p0*ni + rng.NormFloat64()*0.006
			for k, kn := range knots {
				if ni > kn {
					yi += sc[k] * (ni - kn)
				}
			}
			if rng.Float64() < 0.05 {
				yi += rng.NormFloat64() * 0.04
			}
			y[i] = yi
			w[i] = 0.05 + 0.95*rng.Float64()
		}
		lamTV := 0.5
		if tr%2 == 1 {
			lamTV = 1.0
		}
		_, hist := TVHuberFitV13(n, y, w, knots, lamTV, 0.008, 25, EpsTVDefault, RhoRidgeDefault)
		for i := 1; i < len(hist); i++ {
			if diff := hist[i] - hist[i-1]; diff > tol {
				t.Fatalf("realistic trial %d iter %d increased J by %.3e > %.1e", tr, i, diff, tol)
			}
		}
	}

	for tr := 0; tr < 200; tr++ {
		N := 40 + rng.Intn(80)
		n := make([]float64, N)
		y := make([]float64, N)
		w := make([]float64, N)
		var knots []float64
		for kn := 16.0; kn < float64(N-9); kn += 16.0 {
			knots = append(knots, kn)
		}
		jump := rng.Intn(N)
		jumpAmt := -0.2 + 0.4*rng.Float64()
		for i := 0; i < N; i++ {
			n[i] = float64(i)
			y[i] = 0.1 + 0.5*float64(i) + rng.NormFloat64()*0.03
			if i >= jump {
				y[i] += jumpAmt
			}
			w[i] = math.Pow(10.0, -4.0+8.0*rng.Float64())
		}
		lamTV := math.Pow(10.0, -2.0+3.0*rng.Float64())
		_, hist := TVHuberFitV13(n, y, w, knots, lamTV, 0.008, 30, EpsTVDefault, RhoRidgeDefault)
		for i := 1; i < len(hist); i++ {
			if diff := hist[i] - hist[i-1]; diff > tol {
				t.Fatalf("stress trial %d iter %d increased J by %.3e > %.1e", tr, i, diff, tol)
			}
		}
	}

	// Review r5 #4 exact reproducer: alternating 1e-6 / 1e6 weights
	{
		N := 64
		n := make([]float64, N)
		y := make([]float64, N)
		w := make([]float64, N)
		for i := 0; i < N; i++ {
			n[i] = float64(i)
			y[i] = 0.2 + 0.5*float64(i) + 0.03
			if i >= 32 {
				y[i] += 1.75
			}
			if i%2 == 0 {
				w[i] = 1e-6
			} else {
				w[i] = 1e6
			}
		}
		knots := []float64{16, 32, 48}
		_, hist := TVHuberFitV13(n, y, w, knots, 0.5, 0.008, 30, EpsTVDefault, RhoRidgeDefault)
		for i := 1; i < len(hist); i++ {
			if diff := hist[i] - hist[i-1]; diff > tol {
				t.Fatalf("alternating 1e-6/1e6 iter %d increased J by %.3e > %.1e", i, diff, tol)
			}
		}
	}
}

func TestV13DegenerateInputsAndContract(t *testing.T) {
	dur, fps := 60.0, 50.0
	beats := makeConstBeats(dur, 120.0, 0.25)
	goodBeat, goodDown := synthActivationsV13(dur, fps, beats, nil, 4, 0, -1, 0)
	cfg := DefaultV13Config()

	type errCase struct {
		name string
		beat []float64
		down []float64
		cfg  Config
		on   []float64
		oFPS float64
		want string
	}
	badCfgFPS0 := cfg
	badCfgFPS0.FPS = 0
	badCfgFPSNeg := cfg
	badCfgFPSNeg.FPS = -50
	badCfgFPSNaN := cfg
	badCfgFPSNaN.FPS = math.NaN()
	badCfgMeter := cfg
	badCfgMeter.Meter = 1

	cases := []errCase{
		{"nil beat", nil, goodDown, cfg, nil, 0, "empty beat activation"},
		{"empty beat", []float64{}, goodDown, cfg, nil, 0, "empty beat activation"},
		{"short beat 1", []float64{0.5}, nil, cfg, nil, 0, "too few beat peaks"},
		{"short beat 3", []float64{0, 0.9, 0}, nil, cfg, nil, 0, "too few beat peaks"},
		{"zero beat", make([]float64, 1000), nil, cfg, nil, 0, "too few beat peaks"},
		{"NaN beat", []float64{0, math.NaN(), 0}, nil, cfg, nil, 0, "non-finite beat activation"},
		{"Inf beat", []float64{0, math.Inf(1), 0}, nil, cfg, nil, 0, "non-finite beat activation"},
		{"NaN down", goodBeat, []float64{0, math.NaN()}, cfg, nil, 0, "non-finite downbeat activation"},
		{"Inf onset", goodBeat, goodDown, cfg, []float64{math.Inf(-1)}, 100, "non-finite onset_env"},
		{"fps=0", goodBeat, goodDown, badCfgFPS0, nil, 0, "invalid fps"},
		{"fps=-50", goodBeat, goodDown, badCfgFPSNeg, nil, 0, "invalid fps"},
		{"fps=NaN", goodBeat, goodDown, badCfgFPSNaN, nil, 0, "invalid fps"},
		{"meter=1", goodBeat, goodDown, badCfgMeter, nil, 0, "invalid meter"},
	}
	for _, tc := range cases {
		res := SolveV13(tc.beat, tc.down, tc.cfg, tc.on, tc.oFPS)
		if res.Error == nil || *res.Error != tc.want {
			t.Fatalf("%s: got error %v, want %q", tc.name, res.Error, tc.want)
		}
		if errs := ValidateV13Contract(res, 0); len(errs) != 0 {
			t.Fatalf("%s: contract errors: %v", tc.name, errs)
		}
	}

	// Missing and flat downbeat abstain cleanly
	for _, tc := range []struct {
		name   string
		down   []float64
		reason string
	}{
		{"nil down", nil, "missing_downbeat_activation"},
		{"empty down", []float64{}, "missing_downbeat_activation"},
		{"zero down", make([]float64, len(goodBeat)), "flat_downbeat_activation"},
	} {
		res := SolveV13(goodBeat, tc.down, cfg, nil, 0)
		if res.Error != nil {
			t.Fatalf("%s: unexpected error %s", tc.name, *res.Error)
		}
		if res.Solver.BarAbstain == nil || !*res.Solver.BarAbstain {
			t.Fatalf("%s: expected bar_abstain=true", tc.name)
		}
		if res.Solver.BarAbstainReason == nil || *res.Solver.BarAbstainReason != tc.reason {
			t.Fatalf("%s: got reason %v, want %q", tc.name, res.Solver.BarAbstainReason, tc.reason)
		}
		if errs := ValidateV13Contract(res, dur); len(errs) != 0 {
			t.Fatalf("%s: contract errors: %v", tc.name, errs)
		}
	}

	// Empty onset_env matches nil onset_env identically
	ref := SolveV13(goodBeat, goodDown, cfg, nil, 0)
	resEmptyOn := SolveV13(goodBeat, goodDown, cfg, []float64{}, 100.0)
	if resEmptyOn.Error != nil || len(resEmptyOn.Beats) != len(ref.Beats) {
		t.Fatalf("empty onset_env diverged from nil onset_env")
	}
}

func TestV13MeterDetectionUnbiased(t *testing.T) {
	rng := rand.New(rand.NewSource(42013))
	L := 120
	trials := 500

	type scen struct {
		name     string
		mTrue    int
		subPos   int
		subAmp   float64
		wantHat  int
		wantAbst bool
	}
	scens := []scen{
		{"2/4", 2, -1, 0, 4, false},
		{"3/4", 3, -1, 0, 3, true},
		{"4/4", 4, -1, 0, 4, false},
		{"4/4_weak3", 4, 2, 0.30, 4, false},
		{"5/4", 5, -1, 0, 5, true},
		{"6/8", 6, -1, 0, 6, true},
		{"6/8_weak4", 6, 3, 0.30, 6, true},
		{"7/8", 7, -1, 0, 7, true},
	}

	for _, sc := range scens {
		correct := 0
		false6 := 0
		for tr := 0; tr < trials; tr++ {
			phase := rng.Intn(sc.mTrue)
			dv := make([]float64, L)
			for i := 0; i < L; i++ {
				dv[i] = 0.25 * rng.Float64()
				if i%sc.mTrue == phase {
					dv[i] += 0.55 + 0.35*rng.Float64()
				} else if sc.subPos >= 0 && modPos(i-phase, sc.mTrue) == sc.subPos {
					dv[i] += sc.subAmp * (0.55 + 0.35*rng.Float64())
				}
			}
			sel := SelectMeterV13(dv, 1.0, false, GammaSlipBarsDefault)
			hat := sel.MeterHat
			abst := sel.BarAbstain
			if hat == sc.wantHat && abst == sc.wantAbst {
				correct++
			}
			if (sc.name == "2/4" || sc.name == "3/4") && hat == 6 {
				false6++
			}
		}
		acc := float64(correct) / float64(trials)
		if acc < 0.99 {
			t.Fatalf("%s: accuracy %.4f < 0.99", sc.name, acc)
		}
		if false6 != 0 {
			t.Fatalf("%s: falsely classified as 6 in %d trials", sc.name, false6)
		}
	}

	// Review r5 #5 short-track stress: L=12 genuine 3/4 never misclassified as 6/8,
	// and L=12 genuine 4/4 with strong beat-3 accent rarely falsely abstains.
	shortTrials := 500
	false6Short := 0
	falseAbst4Short := 0
	for tr := 0; tr < shortTrials; tr++ {
		dv3 := make([]float64, 12)
		for i := 0; i < 12; i++ {
			dv3[i] = 0.25 * rng.Float64()
			if i%3 == 0 {
				dv3[i] += 0.55 + 0.35*rng.Float64()
			}
		}
		sel3 := SelectMeterV13(dv3, 1.0, false, GammaSlipBarsDefault)
		if sel3.MeterHat == 6 {
			false6Short++
		}

		dv4 := make([]float64, 12)
		for i := 0; i < 12; i++ {
			dv4[i] = 0.25 * rng.Float64()
			if i%4 == 0 {
				dv4[i] += 0.60 + 0.30*rng.Float64()
			} else if i%4 == 2 {
				dv4[i] += 0.35 + 0.20*rng.Float64()
			}
		}
		sel4 := SelectMeterV13(dv4, 1.0, false, GammaSlipBarsDefault)
		if sel4.BarAbstain {
			falseAbst4Short++
		}
	}
	if false6Short != 0 {
		t.Fatalf("short L=12 3/4 falsely classified as 6 in %d/%d trials", false6Short, shortTrials)
	}
	if float64(falseAbst4Short)/float64(shortTrials) >= 0.05 {
		t.Fatalf("short L=12 4/4 false abstention rate %.4f >= 0.05", float64(falseAbst4Short)/float64(shortTrials))
	}
}

func TestV13DynamicBarPhaseViterbiRelock(t *testing.T) {
	dur, fps := 120.0, 50.0
	beats := makeRampBeats(dur, 118.0, 126.0, 0.2)
	slipBeat := 0
	for i, bt := range beats {
		if bt >= 60.0 {
			slipBeat = i
			break
		}
	}
	cfg := DefaultV13Config()

	// No-slip dynamic ramp
	bNoSlip, dNoSlip := synthActivationsV13(dur, fps, beats, nil, 4, 0, -1, 0)
	resNoSlip := SolveV13(bNoSlip, dNoSlip, cfg, nil, 0)
	if resNoSlip.Error != nil {
		t.Fatalf("no-slip error: %s", *resNoSlip.Error)
	}
	if resNoSlip.Solver.V11Dynamic == nil || !*resNoSlip.Solver.V11Dynamic {
		t.Fatalf("expected dynamic=true on ramp track")
	}
	if resNoSlip.Solver.BarPhaseSlips == nil || *resNoSlip.Solver.BarPhaseSlips != 0 {
		sl := -1
		if resNoSlip.Solver.BarPhaseSlips != nil {
			sl = *resNoSlip.Solver.BarPhaseSlips
		}
		t.Fatalf("expected 0 slips on no-slip dynamic track, got %d", sl)
	}
	if errs := ValidateV13Contract(resNoSlip, dur); len(errs) != 0 {
		t.Fatalf("no-slip contract errors: %v", errs)
	}

	// Injected +1, +2, +3 beat bar-phase slips
	for _, delta := range []int{1, 2, 3} {
		mask := make([]bool, len(beats))
		for i := range beats {
			if i < slipBeat {
				mask[i] = (i % 4) == 0
			} else {
				mask[i] = (i % 4) == (delta % 4)
			}
		}
		bAct, dAct := synthActivationsV13(dur, fps, beats, mask, 4, 0, -1, 0)
		res := SolveV13(bAct, dAct, cfg, nil, 0)
		if res.Error != nil {
			t.Fatalf("slip +%d error: %s", delta, *res.Error)
		}
		if res.Solver.V11Dynamic == nil || !*res.Solver.V11Dynamic {
			t.Fatalf("slip +%d: expected dynamic=true", delta)
		}
		if res.Solver.BarAbstain == nil || *res.Solver.BarAbstain {
			t.Fatalf("slip +%d: expected bar_abstain=false", delta)
		}
		if res.Solver.BarPhaseSlips == nil || *res.Solver.BarPhaseSlips != 1 {
			sl := -1
			if res.Solver.BarPhaseSlips != nil {
				sl = *res.Solver.BarPhaseSlips
			}
			t.Fatalf("slip +%d: expected bar_phase_slips=1, got %d", delta, sl)
		}
		if len(res.Solver.BarPhaseSegments) != 2 {
			t.Fatalf("slip +%d: expected 2 segments, got %d", delta, len(res.Solver.BarPhaseSegments))
		}
		diff := res.Solver.BarPhaseSegments[1].StartBeat - slipBeat
		if diff < 0 {
			diff = -diff
		}
		if diff > 8 {
			t.Fatalf("slip +%d: relock beat %d too far from true slip %d", delta, res.Solver.BarPhaseSegments[1].StartBeat, slipBeat)
		}
		if errs := ValidateV13Contract(res, dur); len(errs) != 0 {
			t.Fatalf("slip +%d contract errors: %v", delta, errs)
		}
	}
}

func TestV13DynamicBoundaryDiagnosticAndErrorJSON(t *testing.T) {
	dur, fps := 120.0, 50.0
	cfg := DefaultV13Config()

	// Constant 4/4 track: bar_phase_boundary_unidentifiable_beats == 0
	constBeats := makeConstBeats(60.0, 120.0, 0.25)
	bConst, dConst := synthActivationsV13(60.0, fps, constBeats, nil, 4, 0, -1, 0)
	resConst := SolveV13(bConst, dConst, cfg, nil, 0)
	if resConst.Error != nil {
		t.Fatalf("const error: %s", *resConst.Error)
	}
	if resConst.Solver.BarPhaseBoundaryUnidentifiableBeats == nil || *resConst.Solver.BarPhaseBoundaryUnidentifiableBeats != 0 {
		t.Fatalf("expected 0 boundary unidentifiable beats on constant track, got %v", resConst.Solver.BarPhaseBoundaryUnidentifiableBeats)
	}

	// Review r5 #6: dynamic 4/4 track reports ceil(gamma_slip_bars * meter_hat) = ceil(2.5 * 4) = 10
	rampBeats := makeRampBeats(dur, 118.0, 126.0, 0.2)
	bDyn, dDyn := synthActivationsV13(dur, fps, rampBeats, nil, 4, 0, -1, 0)
	resDyn := SolveV13(bDyn, dDyn, cfg, nil, 0)
	if resDyn.Error != nil {
		t.Fatalf("dyn error: %s", *resDyn.Error)
	}
	if resDyn.Solver.BarPhaseBoundaryUnidentifiableBeats == nil || *resDyn.Solver.BarPhaseBoundaryUnidentifiableBeats != 10 {
		t.Fatalf("expected 10 boundary unidentifiable beats on dynamic 4/4 track, got %v", resDyn.Solver.BarPhaseBoundaryUnidentifiableBeats)
	}

	// Review r5 #10: error JSON solver object contains ONLY {"version": "v1.3"} (no t4_tstat or dynamic_flag)
	errRes := SolveV13(nil, nil, cfg, nil, 0)
	if errs := ValidateV13Contract(errRes, 0); len(errs) != 0 {
		t.Fatalf("error result contract errors: %v", errs)
	}
	raw, err := json.Marshal(errRes)
	if err != nil {
		t.Fatalf("json.Marshal(errRes) failed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("json.Unmarshal(errRes) failed: %v", err)
	}
	solObj, ok := parsed["solver"].(map[string]any)
	if !ok {
		t.Fatalf("missing solver map in error JSON: %s", string(raw))
	}
	if len(solObj) != 1 || solObj["version"] != "v1.3" {
		t.Fatalf("expected error JSON solver={\"version\":\"v1.3\"}, got %v (full: %s)", solObj, string(raw))
	}
}
