package beatgrid

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// TestFitParityWithPython compares Fit with the Python prototype (ebg/fitter.py) on teacher activations.
func TestFitParityWithPython(t *testing.T) {
	dir := os.Getenv("BGE_FITGOLD")
	if dir == "" {
		t.Skip("BGE_FITGOLD not set")
	}
	var idx []struct {
		Name      string    `json:"name"`
		T         int       `json:"T"`
		Mode      string    `json:"mode"`
		BPM       float64   `json:"bpm"`
		Beats     []float64 `json:"beats"`
		Downbeats []float64 `json:"downbeats"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatal(err)
	}
	same := 0
	for _, it := range idx {
		a := readF32(t, filepath.Join(dir, it.Name+".f32"))
		g := Fit(a[:it.T], a[it.T:], 0, FitOptions{})
		f := matchFrac(g.Beats, it.Beats, 0.001)
		fd := matchFrac(g.Downbeats, it.Downbeats, 0.001)
		ok := g.Mode == it.Mode && f > 0.99 && fd > 0.99 && math.Abs(g.BPM-it.BPM) < 1e-6
		if ok {
			same++
		} else {
			t.Logf("%s: go %s %.4f py %s %.4f beats %.3f downs %.3f", it.Name, g.Mode, g.BPM, it.Mode, it.BPM, f, fd)
		}
	}
	t.Logf("%d/%d identical", same, len(idx))
	if same < len(idx) {
		t.Fail()
	}
}
