package analyzer

import (
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

func TestParseOverviewRejectsGarbage(t *testing.T) {
	for _, raw := range [][]byte{nil, make([]byte, 10), make([]byte, 24+3*1024+3)} { // last: count 0
		if _, err := ParseOverview(raw); err == nil {
			t.Errorf("accepted %d bytes", len(raw))
		}
	}
}

// The estimate from the overview bytes is within 2 dB of BS.1770 on every style track (the fit's worst is 1.6 dB),
// and it ranks the tracks the same way within that error.
func TestOverviewLoudnessEstimate(t *testing.T) {
	for _, name := range testaudio.Styles {
		l, r := testaudio.Style(name, 40)
		m := make([]float32, len(l))
		for i := range m {
			m[i] = (l[i] + r[i]) / 2
		}
		res, err := Analyze(&Audio{SampleRate: testaudio.StyleRate, Channels: 1, Samples: m}, Options{})
		if err != nil || !res.LoudnessOK {
			t.Fatal(name, err)
		}
		_, ov, _ := PerformanceBlobsRaw(res)
		bins, err := ParseOverview(ov)
		if err != nil {
			t.Fatal(name, err)
		}
		est, ok := EstimateOverviewLUFS(bins)
		if !ok || math.Abs(est-res.LUFS) > 2 {
			t.Errorf("%s: estimate %.2f LUFS vs BS.1770 %.2f (ok=%v)", name, est, res.LUFS, ok)
		}
	}
	if _, ok := EstimateOverviewLUFS(make([][3]uint8, 1024)); ok {
		t.Error("an all-zero overview gave a loudness")
	}
}

// The estimate published for a track known by its overview is the model's plus the bias measured on real music
// (+1.4 dB over 152 tracks). Real case, library row 7: the model said -8.10, BS.1770 gave about -6.7.
func TestOverviewTrackLUFSAddsTheMeasuredBias(t *testing.T) {
	if got := correctOverviewLUFS(-8.10); math.Abs(got-(-6.70)) > 1e-9 {
		t.Errorf("row 7: raw -8.10 gives %.4f, want -6.70", got)
	}
	bins := make([][3]uint8, 1024)
	for i := range bins {
		bins[i] = [3]uint8{60, 70, 80}
	}
	raw, ok1 := EstimateOverviewLUFS(bins)
	pub, ok2 := OverviewTrackLUFS(bins)
	if !ok1 || !ok2 || math.Abs(pub-raw-1.4) > 1e-9 {
		t.Errorf("published %.4f vs model %.4f (ok %v %v), want +1.4", pub, raw, ok1, ok2)
	}
	if _, ok := OverviewTrackLUFS(make([][3]uint8, 1024)); ok {
		t.Error("an all-zero overview gave a loudness")
	}
}
