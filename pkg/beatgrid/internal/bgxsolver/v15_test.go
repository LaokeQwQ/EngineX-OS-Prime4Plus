package bgxsolver

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestV15HalfPeriodMultiHitResistanceAndContracts(t *testing.T) {
	fps := 50.0
	dur := 90.0
	cfg := DefaultV15Config()

	// 1. Half-tempo candidate with broad subharmonic alignment: 1-to-1 F1 prevents
	// multiple peaks inside a wider tolerance from beating true quarter-note period.
	beats140 := makeConstBeats(dur, 140.0, 0.21)
	db140 := make([]bool, len(beats140))
	for i := range beats140 {
		db140[i] = i%4 == 0
	}
	b140, d140 := synthModulatedV14(dur, fps, beats140, nil, db140, nil, 0)
	res140 := SolveV15(b140, d140, cfg, nil, 0)
	if res140.Error != nil {
		t.Fatalf("unexpected v15 error: %s", *res140.Error)
	}
	if errs := ValidateV15Contract(res140, dur); len(errs) > 0 {
		t.Fatalf("contract errors (140): %v", errs)
	}
	if res140.BPM == nil || math.Abs(*res140.BPM-140.0) > 0.5 {
		t.Fatalf("expected ~140 BPM, got %v", res140.BPM)
	}

	// 2. Degenerate & error JSON schema check (version='v1.5' only).
	errRes := SolveV15(nil, nil, cfg, nil, 0)
	if errRes.Error == nil || *errRes.Error != "empty beat activation" {
		t.Fatalf("unexpected error: %v", errRes.Error)
	}
	if errs := ValidateV15Contract(errRes, 0); len(errs) > 0 {
		t.Fatalf("error contract violation: %v", errs)
	}
	raw, err := json.Marshal(errRes)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	solObj, ok := parsed["solver"].(map[string]any)
	if !ok || len(solObj) != 1 || solObj["version"] != "v1.5" {
		t.Fatalf("expected error JSON solver={\"version\":\"v1.5\"}, got %s", string(raw))
	}

	// 3. Dynamic 4/4 track contract & bar-phase slip recovery.
	ramp := makeRampBeats(120.0, 118.0, 126.0, 0.20)
	dbMask := make([]bool, len(ramp))
	for i, bt := range ramp {
		if bt < 60.0 {
			dbMask[i] = i%4 == 0
		} else {
			dbMask[i] = i%4 == 2
		}
	}
	bDyn, dDyn := synthActivationsV13(120.0, fps, ramp, dbMask, 4, 0, -1, 0)
	resDyn := SolveV15(bDyn, dDyn, cfg, nil, 0)
	if resDyn.Error != nil {
		t.Fatalf("dynamic v15 error: %s", *resDyn.Error)
	}
	if errs := ValidateV15Contract(resDyn, 120.0); len(errs) > 0 {
		t.Fatalf("dynamic contract violation: %v", errs)
	}
	if resDyn.Solver.V11Dynamic == nil || !*resDyn.Solver.V11Dynamic {
		t.Fatalf("expected dynamic flag true")
	}
	if resDyn.Solver.BarPhaseSlips == nil || *resDyn.Solver.BarPhaseSlips != 1 {
		t.Fatalf("expected 1 bar phase slip, got %v", resDyn.Solver.BarPhaseSlips)
	}
}

func TestV15PythonGoParityIfNumPyAvailable(t *testing.T) {
	_, thisFile, _, _ := runtime.Caller(0)
	solverDir := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "solver"))
	if _, err := os.Stat(filepath.Join(solverDir, "gridsolver_v15.py")); err != nil {
		t.Skip("solver/gridsolver_v15.py not present in this repo")
	}
	pyBin, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	chk := exec.Command(pyBin, "-c", "import numpy")
	if err := chk.Run(); err != nil {
		t.Skip("numpy not available for python3")
	}

	dur, fps := 90.0, 50.0
	beats := makeConstBeats(dur, 126.0, 0.14)
	beat, down := synthActivationsV13(dur, fps, beats, nil, 4, 0, -1, 0)
	goRes := SolveV15(beat, down, DefaultV15Config(), nil, 0)
	if goRes.Error != nil {
		t.Fatalf("SolveV15 error: %s", *goRes.Error)
	}

	inJSON, err := json.Marshal(struct {
		Beat []float64 `json:"beat"`
		Down []float64 `json:"down"`
	}{Beat: beat, Down: down})
	if err != nil {
		t.Fatalf("marshal inputs: %v", err)
	}
	script := `import json, sys; sys.path.insert(0, sys.argv[1]); import gridsolver_v15 as g; d=json.load(sys.stdin); r=g.solve(d["beat"], d["down"], fps=50.0); print(json.dumps({"bpm": r["bpm"], "beats": r["beats"], "downbeats": r["downbeats"], "errs": g.validate_contract_v15(r, 90.0)}))`
	cmd := exec.Command(pyBin, "-c", script, solverDir)
	cmd.Stdin = strings.NewReader(string(inJSON))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python gridsolver_v15 failed: %v", err)
	}
	var pyRes struct {
		BPM       float64   `json:"bpm"`
		Beats     []float64 `json:"beats"`
		Downbeats []float64 `json:"downbeats"`
		Errs      []string  `json:"errs"`
	}
	if err := json.Unmarshal(out, &pyRes); err != nil {
		t.Fatalf("unmarshal py out: %v", err)
	}
	if len(pyRes.Errs) > 0 {
		t.Fatalf("python contract errs: %v", pyRes.Errs)
	}
	if len(pyRes.Beats) != len(goRes.Beats) || len(pyRes.Downbeats) != len(goRes.Downbeats) {
		t.Fatalf("length mismatch py(%d,%d) vs go(%d,%d)", len(pyRes.Beats), len(pyRes.Downbeats), len(goRes.Beats), len(goRes.Downbeats))
	}
	if math.Abs(pyRes.BPM-*goRes.BPM) > 1e-9 {
		t.Fatalf("BPM mismatch py=%v go=%v", pyRes.BPM, *goRes.BPM)
	}
	var maxDiff float64
	for i := range goRes.Beats {
		if d := math.Abs(pyRes.Beats[i] - goRes.Beats[i]); d > maxDiff {
			maxDiff = d
		}
	}
	if maxDiff > 1e-8 {
		t.Fatalf("beat timing parity diff %g > 1e-8", maxDiff)
	}
}
