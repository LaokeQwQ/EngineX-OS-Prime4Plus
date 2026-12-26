package beatgrid

import "testing"

// engineGrid is a confident constant 128 BPM grid with beat 0 (a downbeat) at 0.5 s over 300 s.
func engineGrid() Grid {
	P := 60.0 / 128
	g := Grid{Mode: "constant", BPM: 128, Conf: Confidence{Hold: 0.98, Prec: 0.95, BarPhase: 0.4}}
	for k := -1; ; k++ {
		t := 0.5 + float64(k)*P
		if t > 300 {
			break
		}
		if t < 0 {
			continue
		}
		g.Beats = append(g.Beats, t)
		if k%4 == 0 {
			g.Downbeats = append(g.Downbeats, t)
		}
	}
	g.Markers = []Marker{{0.5 - 5*P, -5}, {0.5 + 640*P, 640}}
	return g
}

func constGrid(bpm, beat0 float64, beat0Num int64) []Marker {
	P := 60 / bpm
	return []Marker{{beat0 - 4*P, beat0Num - 4}, {beat0 + 700*P, beat0Num + 700}}
}

func TestAuditClassifiesInjectedErrors(t *testing.T) {
	g := engineGrid()
	P := 60.0 / 128
	cases := []struct {
		name string
		ms   []Marker
		want string
	}{
		{"same grid", constGrid(128, 0.5, 0), VerdictOK},
		{"5 ms late is fine", constGrid(128, 0.505, 0), VerdictOK},
		{"half tempo", constGrid(64, 0.5, 0), VerdictOctave},
		{"double tempo", constGrid(256, 0.5, 0), VerdictOctave},
		{"three-halves", constGrid(192, 0.5, 0), VerdictOctave},
		{"off-beat", constGrid(128, 0.5+P/2, 0), VerdictOffbeat},
		{"35 ms late", constGrid(128, 0.535, 0), VerdictPhase},
		{"drift 0.05 BPM", constGrid(128.05, 0.5, 0), VerdictDrift},
		{"bar 1 on beat 2", constGrid(128, 0.5+P, 0), VerdictBar},
		{"unrelated tempo", constGrid(100, 0.5, 0), VerdictTempo},
	}
	for _, c := range cases {
		a := AuditGrid(c.ms, g, 300)
		if a.Verdict != c.want {
			t.Errorf("%s: verdict %s (%s), want %s", c.name, a.Verdict, a.Detail, c.want)
			continue
		}
		if (c.want == VerdictOK) != (a.Proposed == nil) {
			t.Errorf("%s: proposed %v", c.name, a.Proposed)
		}
	}
}

// An unconfident engine never proposes a repair.
func TestAuditNoRepairWithoutConfidence(t *testing.T) {
	g := engineGrid()
	g.Conf.Hold = 0.5
	a := AuditGrid(constGrid(64, 0.5, 0), g, 300)
	if a.Verdict != VerdictUnknown || a.Proposed != nil {
		t.Fatalf("%+v", a)
	}
}
