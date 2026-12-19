package bgxsolver

import (
	"math"
	"testing"
)

func synthModulatedV14(durSec, fps float64, beatTimes []float64, beatAmps []float64, dbMask []bool, extraTimes []float64, extraAmp float64) (beat, down []float64) {
	n := int(math.Round(durSec * fps))
	beat = make([]float64, n)
	down = make([]float64, n)
	sigma := 0.018
	add := func(ts []float64, amps []float64, constAmp float64, dst []float64) {
		for i, bt := range ts {
			a := constAmp
			if amps != nil {
				a = amps[i]
			}
			c := int(math.Round(bt * fps))
			for k := c - 4; k <= c+4; k++ {
				if k < 0 || k >= n {
					continue
				}
				dt := float64(k)/fps - bt
				v := a * math.Exp(-0.5*(dt/sigma)*(dt/sigma))
				if v > dst[k] {
					dst[k] = v
				}
			}
		}
	}
	add(beatTimes, beatAmps, 1.0, beat)
	if dbMask != nil {
		var dts []float64
		for i, bt := range beatTimes {
			if dbMask[i] {
				dts = append(dts, bt)
			}
		}
		add(dts, nil, 1.0, down)
	}
	if len(extraTimes) > 0 {
		add(extraTimes, nil, extraAmp, beat)
	}
	return beat, down
}

func TestV14HalfDoubleAndRatioDisambiguation(t *testing.T) {
	fps := 50.0
	dur := 90.0
	cfg := DefaultV14Config()

	// 1. Half-time 174 BPM trap
	beats174 := makeConstBeats(dur, 174.0, 0.18)
	amps174 := make([]float64, len(beats174))
	db174 := make([]bool, len(beats174))
	for i := range beats174 {
		if i%2 == 0 {
			amps174[i] = 0.96
		} else {
			amps174[i] = 0.42
		}
		db174[i] = i%4 == 0
	}
	b174, d174 := synthModulatedV14(dur, fps, beats174, amps174, db174, nil, 0)
	res174 := SolveV14(b174, d174, cfg, nil, 0)
	if errs := ValidateV14Contract(res174, dur); len(errs) > 0 {
		t.Fatalf("contract errors (174): %v", errs)
	}
	if res174.BPM == nil || math.Abs(*res174.BPM-174.0) > 0.5 {
		t.Fatalf("expected ~174 BPM, got %v", res174.BPM)
	}

	// 2. Double-time 90 BPM trap (syncopated 8ths + soft 16ths)
	beats90 := makeConstBeats(dur, 90.0, 0.22)
	p90 := 60.0 / 90.0
	amps90 := make([]float64, len(beats90))
	db90 := make([]bool, len(beats90))
	var extras90, soft90 []float64
	for i := range beats90 {
		amps90[i] = 0.95
		db90[i] = i%4 == 0
		if i < len(beats90)-1 {
			if i%2 == 0 {
				extras90 = append(extras90, beats90[i]+0.5*p90)
			}
			soft90 = append(soft90, beats90[i]+0.25*p90, beats90[i]+0.75*p90)
		}
	}
	b90, d90 := synthModulatedV14(dur, fps, beats90, amps90, db90, extras90, 0.36)
	bSoft, _ := synthModulatedV14(dur, fps, soft90, nil, nil, nil, 0)
	for i := range b90 {
		if 0.12*bSoft[i] > b90[i] {
			b90[i] = 0.12 * bSoft[i]
		}
	}
	res13 := SolveV13(b90, d90, DefaultV13Config(), nil, 0)
	res90 := SolveV14(b90, d90, cfg, nil, 0)
	if res13.BPM == nil || math.Abs(*res13.BPM-180.0) > 1.0 {
		t.Fatalf("expected v13 baseline to mis-pick 180 BPM, got %v", res13.BPM)
	}
	if errs := ValidateV14Contract(res90, dur); len(errs) > 0 {
		t.Fatalf("contract errors (90): %v", errs)
	}
	if res90.BPM == nil || math.Abs(*res90.BPM-90.0) > 0.5 {
		t.Fatalf("expected ~90 BPM, got %v", res90.BPM)
	}

	// 3. 4:3 polyrhythmic 160 BPM trap (120 BPM poly pulses)
	beats160 := makeConstBeats(dur, 160.0, 0.20)
	amps160 := make([]float64, len(beats160))
	db160 := make([]bool, len(beats160))
	for i := range beats160 {
		if i%2 == 0 {
			amps160[i] = 0.95
		} else {
			amps160[i] = 0.65
		}
		db160[i] = i%4 == 0
	}
	poly120 := makeConstBeats(dur, 120.0, 0.20)
	b160, d160 := synthModulatedV14(dur, fps, beats160, amps160, db160, poly120, 0.55)
	res160 := SolveV14(b160, d160, cfg, nil, 0)
	if errs := ValidateV14Contract(res160, dur); len(errs) > 0 {
		t.Fatalf("contract errors (160): %v", errs)
	}
	if res160.BPM == nil || math.Abs(*res160.BPM-160.0) > 1.0 {
		t.Fatalf("expected ~160 BPM, got %v", res160.BPM)
	}
}

func TestV14DegenerateAndDynamicContracts(t *testing.T) {
	cfg := DefaultV14Config()
	resErr := SolveV14(nil, nil, cfg, nil, 0)
	if resErr.Error == nil || *resErr.Error != "empty beat activation" {
		t.Fatalf("unexpected error: %v", resErr.Error)
	}
	if errs := ValidateV14Contract(resErr, 0); len(errs) > 0 {
		t.Fatalf("error contract violation: %v", errs)
	}

	dur := 120.0
	fps := 50.0
	ramp := makeRampBeats(dur, 118.0, 126.0, 0.20)
	dbMask := make([]bool, len(ramp))
	for i, bt := range ramp {
		if bt < 60.0 {
			dbMask[i] = i%4 == 0
		} else {
			dbMask[i] = i%4 == 2
		}
	}
	b, d := synthActivationsV13(dur, fps, ramp, dbMask, 4, 0, -1, 0)
	res := SolveV14(b, d, cfg, nil, 0)
	if res.Error != nil {
		t.Fatalf("unexpected error: %v", *res.Error)
	}
	if errs := ValidateV14Contract(res, dur); len(errs) > 0 {
		t.Fatalf("dynamic contract violation: %v", errs)
	}
	if res.Solver.V11Dynamic == nil || !*res.Solver.V11Dynamic {
		t.Fatalf("expected dynamic flag true")
	}
	if res.Solver.BarPhaseSlips == nil || *res.Solver.BarPhaseSlips != 1 {
		t.Fatalf("expected 1 bar phase slip, got %v", res.Solver.BarPhaseSlips)
	}
}
