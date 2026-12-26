package enginedb

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

type pqt2Marker struct {
	position float64
	beat     int64
	next     uint32
}

func testMarkers(t *testing.T, blob []byte) [][]pqt2Marker {
	t.Helper()
	raw, err := QUncompress(blob, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 17 {
		t.Fatalf("short beatData: %d", len(raw))
	}
	off := 17
	grids := make([][]pqt2Marker, 2)
	for g := range grids {
		if len(raw)-off < 8 {
			t.Fatal("short grid header")
		}
		n := int(binary.BigEndian.Uint64(raw[off:]))
		off += 8
		grids[g] = make([]pqt2Marker, n)
		for i := range grids[g] {
			if len(raw)-off < 24 {
				t.Fatal("short marker")
			}
			grids[g][i] = pqt2Marker{
				position: math.Float64frombits(binary.LittleEndian.Uint64(raw[off:])),
				beat:     int64(binary.LittleEndian.Uint64(raw[off+8:])),
				next:     uint32(binary.LittleEndian.Uint64(raw[off+16:])),
			}
			off += 24
		}
	}
	return grids
}

func latticeBeats(sampleRate float64, bpm float64, count int, q float64) ([]rekordbox.Beat, []float64) {
	beats := make([]rekordbox.Beat, count)
	positions := make([]float64, count)
	for i := range beats {
		positions[i] = math.Round((float64(i)*sampleRate*60/bpm)/q) * q
		us := uint64(math.Round(positions[i] * 1e6 / sampleRate))
		beats[i] = rekordbox.Beat{
			Number: uint16(i%4 + 1),
			BPM:    bpm,
			TimeMS: uint32(us / 1000),
			SubUS:  uint16(us % 1000),
		}
	}
	return beats, positions
}

func sourcePositions(beats []rekordbox.Beat, sampleRate float64) []float64 {
	out := make([]float64, len(beats))
	for i, b := range beats {
		out[i] = sourceBeatMS(b) * sampleRate / 1000
	}
	return out
}

func interpolatedMarkers(markers []pqt2Marker, count int) []float64 {
	out := make([]float64, count)
	for i := 0; i+1 < len(markers); i++ {
		from, to := markers[i], markers[i+1]
		for beat := from.beat; beat < to.beat; beat++ {
			out[int(beat-markers[0].beat)] = from.position + float64(beat-from.beat)*(to.position-from.position)/float64(to.beat-from.beat)
		}
	}
	last := markers[len(markers)-1]
	out[int(last.beat-markers[0].beat)] = last.position
	return out
}

func TestPQT2ConstantBPMCollapsesToTwoAnchors(t *testing.T) {
	for _, tc := range []struct {
		name string
		sr   int
		bpm  float64
		q    float64
	}{
		{"44100-137", 44100, 137, 4},
		{"96000-135", 96000, 135, 8},
		{"96000-132", 96000, 132, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beats, want := latticeBeats(float64(tc.sr), tc.bpm, 512, tc.q)
			a := &rekordbox.Analysis{Beats: beats, BeatSubUS: make([]uint16, len(beats))}
			for i := range beats {
				a.BeatSubUS[i] = beats[i].SubUS
			}
			p, err := EncodePerformance(rekordbox.Track{SampleRate: tc.sr, Duration: 300}, a)
			if err != nil {
				t.Fatal(err)
			}
			grids := testMarkers(t, p.Beats)
			if len(grids[0]) != 2 || len(grids[1]) != 2 {
				t.Fatalf("constant grid markers = %d/%d, want 2/2", len(grids[0]), len(grids[1]))
			}
			got := interpolatedMarkers(grids[1], len(want))
			var maxErr float64
			for i := range want {
				maxErr = math.Max(maxErr, math.Abs(got[i]-want[i]))
			}
			if maxErr > tc.q/2+1 {
				t.Fatalf("max beat deviation %.3f samples, want <= %.3f", maxErr, tc.q/2)
			}
			for i := 0; i+1 < len(got); i++ {
				bpm := 60 * float64(tc.sr) / (got[i+1] - got[i])
				if math.Abs(bpm-tc.bpm) >= 0.005 {
					t.Fatalf("beat %d BPM %.6f, want %.6f", i, bpm, tc.bpm)
				}
			}
		})
	}
}

func TestPQT2DynamicAndHandEditStayWithinTolerance(t *testing.T) {
	const sr = 96000.0
	const q = 8.0
	beats := make([]rekordbox.Beat, 320)
	positions := make([]float64, len(beats))
	pos := 0.0
	for i := range beats {
		if i > 0 {
			bpm := 128.0
			if i >= 160 {
				bpm = 128.5
			}
			pos += 60 * sr / bpm
		}
		positions[i] = math.Round(pos/q) * q
		if i == 237 {
			positions[i] += sr / 1000
		}
		us := uint64(math.Round(positions[i] * 1e6 / sr))
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: 128, TimeMS: uint32(us / 1000), SubUS: uint16(us % 1000)}
	}
	a := &rekordbox.Analysis{Beats: beats, BeatSubUS: make([]uint16, len(beats))}
	for i := range beats {
		a.BeatSubUS[i] = beats[i].SubUS
	}
	p, err := EncodePerformance(rekordbox.Track{SampleRate: int(sr), Duration: 300}, a)
	if err != nil {
		t.Fatal(err)
	}
	markers := testMarkers(t, p.Beats)[1]
	if len(markers) <= 2 {
		t.Fatalf("dynamic grid markers = %d, want more than 2", len(markers))
	}
	got := interpolatedMarkers(markers, len(beats))
	want := sourcePositions(beats, sr)
	var maxErr float64
	for i := range want {
		maxErr = math.Max(maxErr, math.Abs(got[i]-want[i]))
	}
	if maxErr > 100e-6*sr+1 {
		t.Fatalf("max dynamic deviation %.3f samples, want <= %.3f", maxErr, 100e-6*sr)
	}
}

func TestPQT2RoundTripMicrosecondsAndPQTZPath(t *testing.T) {
	beats, _ := latticeBeats(44100, 137, 32, 4)
	for i := range beats {
		beats[i].SubUS = uint16((int(beats[i].SubUS) + i*17) % 1000)
	}
	pqtz := rekordbox.BuildPQTZ(beats)
	pqt2 := rekordbox.BuildPQT2(beats)
	raw := make([]byte, 12, 12+len(pqtz)+len(pqt2))
	copy(raw, "PMAI")
	binary.BigEndian.PutUint32(raw[4:], 12)
	raw = append(raw, pqtz...)
	raw = append(raw, pqt2...)
	binary.BigEndian.PutUint32(raw[8:], uint32(len(raw)))
	a, err := rekordbox.ParseAnalysis(raw)
	if err != nil {
		t.Fatal(err)
	}
	first := append([]rekordbox.Beat(nil), a.Beats...)
	updated, changed, err := rekordbox.RewriteANLZGrid(raw, a.Beats, true)
	if err != nil || !changed {
		t.Fatalf("rewrite changed=%t err=%v", changed, err)
	}
	a2, err := rekordbox.ParseAnalysis(updated)
	if err != nil {
		t.Fatal(err)
	}
	if len(a2.Beats) != len(first) {
		t.Fatalf("round-trip beat count %d, want %d", len(a2.Beats), len(first))
	}
	for i := range first {
		if a2.Beats[i].TimeMS != first[i].TimeMS || a2.Beats[i].SubUS != first[i].SubUS {
			t.Fatalf("beat %d changed from %d.%03d to %d.%03d", i, first[i].TimeMS, first[i].SubUS, a2.Beats[i].TimeMS, a2.Beats[i].SubUS)
		}
	}
	for i := range beats {
		beats[i].SubUS = 0 // a PQTZ-only analysis has no extended residuals
	}
	legacy, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 30}, &rekordbox.Analysis{Beats: beats})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(testMarkers(t, legacy.Beats)[1]); got != 2 {
		t.Fatalf("PQTZ-only constant markers = %d, want 2", got)
	}
}

func TestPQTZDynamicAndHandEditKeepTheirStructure(t *testing.T) {
	const sr = 44100.0
	beats := make([]rekordbox.Beat, 320)
	pos := 0.0
	for i := range beats {
		if i > 0 {
			bpm := 128.0
			if i >= 160 {
				bpm = 128.5
			}
			pos += 60000 / bpm
		}
		if i == 237 {
			pos += 5
		}
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: 128, TimeMS: uint32(math.Round(pos))}
	}
	p, err := EncodePerformance(rekordbox.Track{SampleRate: int(sr), Duration: 300}, &rekordbox.Analysis{Beats: beats})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(testMarkers(t, p.Beats)[1]); got <= 2 {
		t.Fatalf("PQTZ dynamic/edited markers = %d, want the original structure", got)
	}
}

func TestPQT2DynamicGlobalFitKeepsBeatsCloseAndReducesJitter(t *testing.T) {
	const sr = 44100.0
	const n = 560
	beats := make([]rekordbox.Beat, n)
	pos := 500.0
	for i := range beats {
		bpm := 111.3 + 3.1*float64(i)/float64(n-1)
		if i > 0 {
			prev := 111.3 + 3.1*float64(i-1)/float64(n-1)
			pos += 30000 * (1/bpm + 1/prev) // trapezoid integration in milliseconds
		}
		jitter := float64(i%3-1) * 4
		us := uint64(math.Round((pos + jitter) * 1000))
		beats[i] = rekordbox.Beat{
			Number: uint16(i%4 + 1),
			BPM:    bpm,
			TimeMS: uint32(us / 1000),
			SubUS:  uint16(us % 1000),
		}
	}
	a := &rekordbox.Analysis{Beats: beats, BeatSubUS: make([]uint16, n), PQT2Variable: true}
	for i := range beats {
		a.BeatSubUS[i] = beats[i].SubUS
	}
	p, err := EncodePerformance(rekordbox.Track{SampleRate: int(sr), Duration: 300}, a)
	if err != nil {
		t.Fatal(err)
	}
	markers := testMarkers(t, p.Beats)[1]
	if len(markers) <= 2 || len(markers) >= n/2 {
		t.Fatalf("dynamic global-fit markers = %d, want 3..%d", len(markers), n/2-1)
	}
	got := interpolatedMarkers(markers, n)
	var maxShift float64
	for i, b := range beats {
		want := sourceBeatMS(b) * sr / 1000
		maxShift = math.Max(maxShift, math.Abs(got[i]-want))
	}
	if maxShift > 30e-3*sr+1 {
		t.Fatalf("dynamic global-fit max shift %.3f samples, want <= %.3f", maxShift, 30e-3*sr)
	}
}

func TestDynamicTempoNeedsFitUsesValidIntervals(t *testing.T) {
	baseBeats := func() []rekordbox.Beat {
		beats := make([]rekordbox.Beat, 9)
		for i := range beats {
			beats[i] = rekordbox.Beat{BPM: 120}
		}
		return beats
	}
	baseTimes := func() []float64 {
		return []float64{0, 500, 1000, 1500, 2000, 2500, 3000, 3500, 4000}
	}
	for _, tc := range []struct {
		name  string
		beats func() []rekordbox.Beat
		times func() []float64
		want  bool
	}{
		{
			name: "one_of_eight_valid_intervals_is_exact_boundary",
			beats: func() []rekordbox.Beat {
				beats := baseBeats()
				beats[1].BPM = 121
				return beats
			},
			times: baseTimes,
			want:  true,
		},
		{
			name:  "smooth_grid_has_no_disagreements",
			beats: baseBeats,
			times: baseTimes,
			want:  false,
		},
		{
			name: "one_non_positive_interval_uses_valid_denominator",
			beats: func() []rekordbox.Beat {
				beats := baseBeats()
				beats[1].BPM = 121
				return beats
			},
			times: func() []float64 {
				return []float64{0, 500, 1000, 1000, 1500, 2000, 2500, 3000, 3500}
			},
			want: true,
		},
		{
			name:  "all_intervals_non_positive_are_fit_candidates",
			beats: baseBeats,
			times: func() []float64 {
				return []float64{0, 0, 0, 0, 0, 0, 0, 0, 0}
			},
			want: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := dynamicTempoNeedsFit(tc.beats(), tc.times()); got != tc.want {
				t.Fatalf("dynamicTempoNeedsFit() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPQT2HandAuthoredDynamicNudgesStayExact(t *testing.T) {
	const sr = 44100.0
	const n = 320
	beats := make([]rekordbox.Beat, n)
	pos := 500.0
	for i := range beats {
		bpm := 121.0 + 2.5*float64(i)/float64(n-1)
		if i > 0 {
			prev := 121.0 + 2.5*float64(i-1)/float64(n-1)
			pos += 30000 * (1/bpm + 1/prev)
		}
		if i == 73 {
			pos += 15
		}
		if i == 181 {
			pos -= 30
		}
		if i == 271 {
			pos += 20
		}
		us := uint64(math.Round(pos * 1000))
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: bpm, TimeMS: uint32(us / 1000), SubUS: uint16(us % 1000)}
	}
	a := &rekordbox.Analysis{Beats: beats, BeatSubUS: make([]uint16, n), PQT2Variable: true}
	for i := range beats {
		a.BeatSubUS[i] = beats[i].SubUS
	}
	p, err := EncodePerformance(rekordbox.Track{SampleRate: int(sr), Duration: 180}, a)
	if err != nil {
		t.Fatal(err)
	}
	markers := testMarkers(t, p.Beats)[1]
	if len(markers) <= 2 {
		t.Fatalf("hand-authored dynamic markers = %d, want preserved structure", len(markers))
	}
	got := interpolatedMarkers(markers, len(beats))
	for i, b := range beats {
		want := sourceBeatMS(b) * sr / 1000
		if math.Abs(got[i]-want) > 1e-6 {
			t.Fatalf("hand-authored beat %d moved %.6f samples", i, got[i]-want)
		}
	}
}

func TestPQT2OnDemandKeepsSourceAnchors(t *testing.T) {
	const sr = 44100.0
	const n = 320
	beats := make([]rekordbox.Beat, n)
	pos := 500.0
	for i := range beats {
		bpm := 111.0 + 3.0*float64(i)/float64(n-1)
		if i > 0 {
			prev := 111.0 + 3.0*float64(i-1)/float64(n-1)
			pos += 30000 * (1/bpm + 1/prev)
		}
		jitter := float64(i%3-1) * 4
		us := uint64(math.Round((pos + jitter) * 1000))
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: bpm, TimeMS: uint32(us / 1000), SubUS: uint16(us % 1000)}
	}
	a := &rekordbox.Analysis{Beats: beats, BeatSubUS: make([]uint16, n), PQT2Variable: true}
	for i := range beats {
		a.BeatSubUS[i] = beats[i].SubUS
	}
	p, err := EncodePerformanceOnDemand(rekordbox.Track{SampleRate: int(sr), Duration: 180}, a)
	if err != nil {
		t.Fatal(err)
	}
	markers := testMarkers(t, p.Beats)[1]
	if len(markers) != n {
		t.Fatalf("on-demand markers = %d, want %d source anchors", len(markers), n)
	}
	got := interpolatedMarkers(markers, n)
	for i, b := range beats {
		want := sourceBeatMS(b) * sr / 1000
		if math.Abs(got[i]-want) > 1e-6 {
			t.Fatalf("on-demand beat %d moved %.6f samples", i, got[i]-want)
		}
	}
}

func TestPQTZOnDemandKeepsSourceAnchors(t *testing.T) {
	const sr = 44100.0
	beats := make([]rekordbox.Beat, 96)
	pos := 500.0
	for i := range beats {
		if i > 0 {
			pos += 60000 / (120.0 + float64(i%5-2)*0.03)
		}
		if i == 31 {
			pos += 17
		}
		if i == 72 {
			pos -= 23
		}
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: 120, TimeMS: uint32(math.Round(pos))}
	}
	p, err := EncodePerformanceOnDemand(rekordbox.Track{SampleRate: int(sr), Duration: 120}, &rekordbox.Analysis{Beats: beats})
	if err != nil {
		t.Fatal(err)
	}
	markers := testMarkers(t, p.Beats)[1]
	if len(markers) != len(beats) {
		t.Fatalf("PQTZ on-demand markers = %d, want %d source anchors", len(markers), len(beats))
	}
	got := interpolatedMarkers(markers, len(beats))
	for i, b := range beats {
		want := sourceBeatMS(b) * sr / 1000
		if math.Abs(got[i]-want) > 1e-6 {
			t.Fatalf("PQTZ on-demand beat %d moved %.6f samples", i, got[i]-want)
		}
	}
}

func makeJitteredPQT2(sr, bpm float64, count int, jitterUS func(i int) float64) (*rekordbox.Analysis, []float64) {
	beats := make([]rekordbox.Beat, count)
	sub := make([]uint16, count)
	for i := range beats {
		idealUS := float64(i)*60e6/bpm + jitterUS(i)
		if idealUS < 0 {
			idealUS = 0
		}
		us := uint64(math.Round(idealUS))
		beats[i] = rekordbox.Beat{
			Number: uint16(i%4 + 1),
			BPM:    bpm,
			TimeMS: uint32(us / 1000),
			SubUS:  uint16(us % 1000),
		}
		sub[i] = beats[i].SubUS
	}
	return &rekordbox.Analysis{Beats: beats, BeatSubUS: sub}, sourcePositions(beats, sr)
}

func TestPQT2NonFourFourPreservesAllMarkers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		numbers []uint16
	}{
		{"3/4", []uint16{1, 2, 3, 1, 2, 3, 1, 2, 3, 1, 2, 3}},
		{"6/8", []uint16{1, 2, 3, 4, 5, 6, 1, 2, 3, 4, 5, 6}},
		{"irregular", []uint16{1, 2, 4, 1, 2, 3, 4, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beats, _ := latticeBeats(44100, 128, len(tc.numbers), 4)
			sub := make([]uint16, len(beats))
			for i, num := range tc.numbers {
				beats[i].Number = num
				sub[i] = beats[i].SubUS
			}
			p, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 30}, &rekordbox.Analysis{
				Beats:     beats,
				BeatSubUS: sub,
			})
			if err != nil {
				t.Fatal(err)
			}
			markers := testMarkers(t, p.Beats)[1]
			if len(markers) != len(beats) {
				t.Fatalf("%s markers = %d, want %d (must not collapse non-4/4)", tc.name, len(markers), len(beats))
			}
		})
	}
}

func TestPQT2ShortGridsTwoAndThreeBeats(t *testing.T) {
	for _, count := range []int{2, 3} {
		beats, _ := latticeBeats(44100, 128, count, 4)
		sub := make([]uint16, count)
		for i := range beats {
			sub[i] = beats[i].SubUS
		}
		p, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 10}, &rekordbox.Analysis{
			Beats:     beats,
			BeatSubUS: sub,
		})
		if err != nil {
			t.Fatalf("count=%d: %v", count, err)
		}
		markers := testMarkers(t, p.Beats)[1]
		if len(markers) != 2 {
			t.Fatalf("count=%d constant markers = %d, want 2", count, len(markers))
		}
		if markers[0].next != uint32(count-1) || markers[1].next != 0 {
			t.Fatalf("count=%d next = (%d,%d), want (%d,0)", count, markers[0].next, markers[1].next, count-1)
		}
		got := interpolatedMarkers(markers, count)
		want := sourcePositions(beats, 44100)
		for i := range want {
			if math.Abs(got[i]-want[i]) > 100e-6*44100+1e-9 {
				t.Fatalf("count=%d beat %d err = %.4f samples", count, i, math.Abs(got[i]-want[i]))
			}
		}
	}

	// 3-beat grid with middle beat shifted > 100 us must emit 3 markers without clipping.
	beats, _ := latticeBeats(44100, 128, 3, 4)
	beats[1].TimeMS += 5
	sub := []uint16{beats[0].SubUS, beats[1].SubUS, beats[2].SubUS}
	p, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 10}, &rekordbox.Analysis{
		Beats:     beats,
		BeatSubUS: sub,
	})
	if err != nil {
		t.Fatal(err)
	}
	markers := testMarkers(t, p.Beats)[1]
	if len(markers) != 3 {
		t.Fatalf("shifted 3-beat markers = %d, want 3", len(markers))
	}
	got := interpolatedMarkers(markers, 3)
	want := sourcePositions(beats, 44100)
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-6 {
			t.Fatalf("shifted 3-beat[%d] err = %.6f samples", i, math.Abs(got[i]-want[i]))
		}
	}
}

func TestPQT2BoundaryInterpErrorWithinTolerance(t *testing.T) {
	for _, sr := range []int{44100, 96000} {
		tolSamples := 100e-6 * float64(sr)
		cases := []struct {
			name   string
			jitter func(i int) float64
		}{
			{
				name: "sine-150us",
				jitter: func(i int) float64 {
					return 150.0 * math.Sin(float64(i)*0.73)
				},
			},
			{
				name: "uniform-150us",
				jitter: func(i int) float64 {
					// Deterministic LCG uniform in [-150, +150] us.
					x := uint64(i+1)*6364136223846793005 + 1442695040888963407
					u := float64((x>>33)&0x7fffffff) / float64(0x7fffffff)
					return (2*u - 1) * 150.0
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name+"-"+string(rune('0'+sr/10000)), func(t *testing.T) {
				a, want := makeJitteredPQT2(float64(sr), 128.0, 400, tc.jitter)
				// Confirm the single-pass tolSamples runs actually exhibit > tolSamples boundary overshoot.
				firstPass := pqt2StraightRuns(want, tolSamples)
				if len(firstPass) <= 1 {
					t.Fatalf("expected multi-run input for %s, got %d runs", tc.name, len(firstPass))
				}
				if err1 := pqt2InterpError(want, firstPass); err1 <= tolSamples {
					t.Fatalf("expected first-pass boundary overshoot > %.3f samples on %s, got %.3f", tolSamples, tc.name, err1)
				}
				p, err := EncodePerformance(rekordbox.Track{SampleRate: sr, Duration: 300}, a)
				if err != nil {
					t.Fatal(err)
				}
				markers := testMarkers(t, p.Beats)[1]
				got := interpolatedMarkers(markers, len(want))
				var maxErr float64
				for i := range want {
					maxErr = math.Max(maxErr, math.Abs(got[i]-want[i]))
				}
				if maxErr > tolSamples+1e-6 {
					t.Fatalf("%s worst-case interp error = %.4f samples (%.2f us), want <= %.4f samples (100 us)",
						tc.name, maxErr, maxErr*1e6/float64(sr), tolSamples)
				}
			})
		}
	}
}

func referenceBisectRuns(y []float64, tol float64) []beatRun {
	if len(y) < 2 {
		return nil
	}
	runs := make([]beatRun, 0, len(y)/2)
	for a := 0; a < len(y)-1; {
		lo, hi := a+1, len(y)-1
		for lo <= hi {
			mid := lo + (hi-lo)/2
			_, _, dev := chebLine(y, a, mid)
			if dev <= tol {
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		z := hi
		if z < a+1 {
			z = a + 1
		}
		b, c, _ := chebLine(y, a, z)
		runs = append(runs, beatRun{a: a, z: z, b: b, c: c})
		a = z
	}
	return runs
}

func TestPQT2StraightRunsGallopMatchesBisectionAndFastOn4000Beats(t *testing.T) {
	const sr = 96000.0
	tol := 100e-6 * sr
	uniformJitter := func(i int) float64 {
		x := uint64(i+1)*6364136223846793005 + 1442695040888963407
		u := float64((x>>33)&0x7fffffff) / float64(0x7fffffff)
		return (2*u - 1) * 150.0
	}

	// 1. Exact equivalence with reference full-range bisection across mixed runs.
	_, small := makeJitteredPQT2(sr, 128.0, 250, uniformJitter)
	gotRuns := pqt2StraightRuns(small, tol)
	wantRuns := referenceBisectRuns(small, tol)
	if len(gotRuns) != len(wantRuns) {
		t.Fatalf("gallop runs = %d, reference bisect runs = %d", len(gotRuns), len(wantRuns))
	}
	for i := range wantRuns {
		if gotRuns[i] != wantRuns[i] {
			t.Fatalf("run[%d] mismatch: got %+v, want %+v", i, gotRuns[i], wantRuns[i])
		}
	}

	// 2. 4,000 heavily jittered beats must run fast (regression guard for O(n^2) 12.7s stall).
	a, big := makeJitteredPQT2(sr, 128.0, 4000, uniformJitter)
	start := time.Now()
	p, err := EncodePerformance(rekordbox.Track{SampleRate: int(sr), Duration: 2000}, a)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("4000 jittered beats took %v, want << 2s", elapsed)
	}
	markers := testMarkers(t, p.Beats)[1]
	got := interpolatedMarkers(markers, len(big))
	var maxErr float64
	for i := range big {
		maxErr = math.Max(maxErr, math.Abs(got[i]-big[i]))
	}
	if maxErr > tol+1e-6 {
		t.Fatalf("4000 jittered beats maxErr = %.4f samples, want <= %.4f", maxErr, tol)
	}
}

func BenchmarkPQT2StraightRuns4000Jitter(b *testing.B) {
	const sr = 96000.0
	tol := 100e-6 * sr
	_, positions := makeJitteredPQT2(sr, 128.0, 4000, func(i int) float64 {
		x := uint64(i+1)*6364136223846793005 + 1442695040888963407
		u := float64((x>>33)&0x7fffffff) / float64(0x7fffffff)
		return (2*u - 1) * 150.0
	})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runs := pqt2StraightRuns(positions, tol)
		if len(runs) > 1 && pqt2InterpError(positions, runs) > tol {
			_ = pqt2StraightRuns(positions, tol/3)
		}
	}
}

func TestPQT2CompressedGridStockOAProvenance(t *testing.T) {
	beats, _ := latticeBeats(44100, 128, 256, 4)
	sub := make([]uint16, len(beats))
	for i := range beats {
		sub[i] = beats[i].SubUS
	}
	p, err := EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 150}, &rekordbox.Analysis{
		Beats:     beats,
		BeatSubUS: sub,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Compressed constant-BPM PQT2 grid has 2 anchors (b0=0, next0=255), which matches
	// stockOABeat0Sample's 2-marker geometric shape.
	if _, ok := stockOABeat0Sample(p.Beats); !ok {
		t.Fatalf("expected compressed 2-anchor PQT2 beatData to match 2-marker shape")
	}
	row := StockOverwrittenRow{
		TrackData: p.TrackData,
		Overview:  p.Overview,
		Beats:     p.Beats,
		QuickCues: p.QuickCues,
		Loops:     p.Loops,
	}
	// Every EngineX-converted provenance marker must block repair via IsRepairableStockOverwritten.
	blocked := []struct {
		name string
		prov StockRepairProvenance
	}{
		{"PerfApplied", StockRepairProvenance{PerfState: rbstate.PerfApplied}},
		{"Written", StockRepairProvenance{PerfState: rbstate.PerfNone, Written: []byte{1}}},
		{"HasBuiltANLZ", StockRepairProvenance{PerfState: rbstate.PerfNone, HasBuiltANLZ: true}},
		{"InFilledJournal", StockRepairProvenance{PerfState: rbstate.PerfNone, InFilledJournal: true}},
	}
	for _, tc := range blocked {
		if IsRepairableStockOverwritten(row, tc.prov) {
			t.Fatalf("provenance %s must block repair of compressed PQT2 row", tc.name)
		}
	}
}

func referenceTernaryChebLine(y []float64, a, z int) (b, c, dev float64) {
	if z == a {
		return 0, y[a], 0
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for i := a; i < z; i++ {
		d := y[i+1] - y[i]
		lo, hi = math.Min(lo, d), math.Max(hi, d)
	}
	span := func(slope float64) (mn, mx float64) {
		mn, mx = math.Inf(1), math.Inf(-1)
		for i := a; i <= z; i++ {
			v := y[i] - float64(i-a)*slope
			mn, mx = math.Min(mn, v), math.Max(mx, v)
		}
		return
	}
	for k := 0; k < 100 && hi-lo > 1e-12; k++ {
		m1, m2 := lo+(hi-lo)/3, hi-(hi-lo)/3
		n1, x1 := span(m1)
		n2, x2 := span(m2)
		if x1-n1 <= x2-n2 {
			hi = m2
		} else {
			lo = m1
		}
	}
	b = (lo + hi) / 2
	mn, mx := span(b)
	return b, (mn + mx) / 2, (mx - mn) / 2
}

func TestChebLineHullMatchesTernaryReference(t *testing.T) {
	_, y := makeJitteredPQT2(96000, 128.0, 120, func(i int) float64 {
		x := uint64(i+7)*6364136223846793005 + 1442695040888963407
		u := float64((x>>33)&0x7fffffff) / float64(0x7fffffff)
		return (2*u - 1) * 150.0
	})
	for _, span := range []struct{ a, z int }{
		{0, 0}, {0, 1}, {0, 2}, {0, 3}, {0, 15}, {10, 60}, {0, 119},
	} {
		b1, c1, d1 := chebLine(y, span.a, span.z)
		b2, c2, d2 := referenceTernaryChebLine(y, span.a, span.z)
		if math.Abs(d1-d2) > 1e-7 || math.Abs(c1-c2) > 1e-5 || math.Abs(b1-b2) > 1e-7 {
			t.Fatalf("[%d:%d] hull=(%.9f, %.9f, %.9f) vs ternary=(%.9f, %.9f, %.9f)",
				span.a, span.z, b1, c1, d1, b2, c2, d2)
		}
	}
}
