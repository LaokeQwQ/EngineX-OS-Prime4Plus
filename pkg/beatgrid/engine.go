package beatgrid

import (
	"errors"
	"math"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// onsetLag is how much later the 1 kHz onset envelope peaks than the transient start (s);
// measured 1.3–1.7 ms on exact synthetic kicks at 44.1/48 kHz (TestOnsetLagCalibration); to be re-checked
// on the synthetic benchmark sets.
const onsetLag = 0.0014

// Options control one analysis. Zero values take defaults.
type Options struct {
	Model   *Model // nil: the embedded default model
	Fit     FitOptions
	NoAlign bool // skip DSP fine alignment
	// MinSharpness is the folded-onset peak/mean ratio needed to apply fine alignment (default 2).
	MinSharpness float64
	Tick         func() error
	// Ticker is the caller's worker ticker (normally a *resourceguard.Throttle). AnalyzeFile hands it
	// to the decoder as is, so a ticker with a Context() lets helper reads stop at its deadline the
	// same way as on the main analysis path; a bare Tick only reaches the decoder's polling
	// fallback. When Tick is nil, AnalyzeFile uses Ticker.Tick for the analyzer as well.
	Ticker analyzer.Ticker
	// DSP is a grid from a DSP analyzer (Refine passes the current analyzer's). With it the engine works
	// as AI + DSP: the DSP grid is kept unless the network's own grid is better supported by the network's
	// beat activation by NetMargin; the network then sets the bar phase (downbeats), checks the tempo
	// octave and the alignment of whichever grid is kept.
	DSP *Grid
	// NetMargin: support the network's grid needs over the DSP grid to replace it (default 0.15).
	NetMargin float64
	// BarMin: downbeat-activation margin needed to re-number the bars (default 0.05).
	BarMin float64
	// NoOnset skips the 200-fps spectral-flux onset stream (faster on low-spec CPUs; default false).
	NoOnset bool
	// FastOnset fuses 50-fps spectral-flux onset extraction into the LogMel FFT pass,
	// avoiding the separate 200-fps STFT while keeping onset support for Solver v1.3.
	FastOnset bool
	// AlignEngine applies verified AudioTimeline Engine 5.3/5.4 sample-origin offset in AnalyzeFile.
	AlignEngine bool
	// ChunkFrames / HaloFrames / Workers tune overlap-save streaming inference (0 = defaults 8192/512/1).
	ChunkFrames int
	HaloFrames  int
	Workers     int
}

// Result is a full engine run.
type Result struct {
	Grid Grid
	// Source is "network" or "dsp": whose beat positions the grid has.
	Source string
	// Support of the network's and the DSP grid (mean beat activation at their beats, 0–1).
	NetSupport, DSPSupport float64
	// Rebarred: the bar phase was set from the downbeat activations.
	Rebarred bool
	// OctaveFixed: the network's grid was at half tempo and the onset envelope showed attacks on every
	// half beat, so the tempo was doubled.
	OctaveFixed     bool
	Align           AlignResult
	Frames          int
	Duration        float64
	SampleRate      int
	Meter           int
	BarAbstain      bool
	Decoder         string
	Timeline        TimelineInfo
	TimelineApplied bool
	Timing          Timing
}

// Timing records wall time per stage.
type Timing struct {
	Frontend, Model, Fit, Align time.Duration
}

// ErrNoGrid means the engine found no usable beat structure (the caller keeps its fallback).
var ErrNoGrid = errors.New("beatgrid: no usable beat grid")

// Analyze runs frontend, network, fitter and fine alignment on mono audio.
func Analyze(samples []float32, sr int, opt Options) (*Result, error) {
	m := opt.Model
	if m == nil {
		var err error
		if m, err = DefaultModel(); err != nil {
			return nil, err
		}
	}
	// BeatGridX BGXW models use the O(1)-RAM NEON streaming pipeline + Solver v1.3 directly.
	if m.bgxw != nil && m.bgxw.inner != nil {
		opt.Model = m
		sa, err := NewStreamAnalyzer(sr, opt)
		if err != nil {
			return nil, err
		}
		const step = 32768
		for off := 0; off < len(samples); off += step {
			end := off + step
			if end > len(samples) {
				end = len(samples)
			}
			if err := sa.Push(samples[off:end]); err != nil {
				return nil, err
			}
		}
		return sa.Finish()
	}
	tick := opt.Tick
	if tick == nil {
		tick = func() error { return nil }
	}
	if opt.MinSharpness <= 0 {
		opt.MinSharpness = 2
	}
	if opt.NetMargin <= 0 {
		opt.NetMargin = 0.15
	}
	if opt.BarMin <= 0 {
		opt.BarMin = 0.05
	}
	res := &Result{}
	t0 := time.Now()
	mel, T, err := LogMel(samples, sr, tick)
	if err != nil {
		return nil, err
	}
	res.Frames = T
	t1 := time.Now()
	beat, down, err := m.Forward(mel, T, tick)
	if err != nil {
		return nil, err
	}
	mel = nil
	t2 := time.Now()
	dur := float64(len(samples)) / float64(sr)
	g := Fit(beat, down, dur, opt.Fit)
	t3 := time.Now()
	res.Timing = Timing{Frontend: t1.Sub(t0), Model: t2.Sub(t1), Fit: t3.Sub(t2)}
	netOK := g.Mode != "none" && len(g.Beats) >= 8 && plausible(g, dur, opt.Fit)
	res.Source = "network"
	active := false
	if opt.DSP != nil && len(opt.DSP.Beats) >= 8 {
		var lo, hi float64
		lo, hi, active = activeSpan(beat)
		res.DSPSupport = support(opt.DSP.Beats, beat, lo, hi)
		if netOK {
			res.NetSupport = support(g.Beats, beat, lo, hi)
		}
		if !netOK || res.NetSupport < res.DSPSupport+opt.NetMargin {
			g = *opt.DSP
			res.Source = "dsp"
		}
		if netOK || active {
			if ng, ok := rephase(g, down, opt.BarMin); ok {
				g, res.Rebarred = ng, true
			}
		}
	} else if !netOK {
		res.Grid = g
		return res, ErrNoGrid
	}
	var env []float64
	if g.Mode == "constant" && g.BPM < octaveCheckBelow {
		low, high := bandEnvelopes(samples, sr)
		env = make([]float64, len(low))
		for i := range env {
			env[i] = 2*low[i] + high[i]
		}
		// kick-band attacks on the half beats prove the faster tempo; hats alone do not (half-time genres)
		if r := halfBeatStrength(low, g.Beats); r >= octaveMidRatio {
			g = doubleTempo(g, down, dur)
			res.OctaveFixed = true
		}
	}
	if g.Mode == "constant" && (res.Source == "network" || res.OctaveFixed) {
		snapConstant(&g, dur)
	}
	if !opt.NoAlign {
		if err := tick(); err != nil {
			return nil, err
		}
		if env == nil {
			env = onsetEnvelope(samples, sr)
		}
		off, sharp := alignOffset(env, g.Beats)
		res.Align = AlignResult{Measured: off, Sharpness: sharp}
		if sharp >= opt.MinSharpness {
			shift := math.Max(-alignMax, math.Min(alignMax, off-onsetLag))
			res.Align.Shift, res.Align.Applied = shift, true
			shiftGrid(&g, shift, dur)
		}
		res.Timing.Align = time.Since(t3)
	}
	if !netOK && !active && !res.Rebarred && !res.OctaveFixed && !res.Align.Applied {
		res.Grid = g
		return res, ErrNoGrid
	}
	res.Grid = g
	return res, nil
}

const (
	// octaveCheckBelow: constant grids slower than this are checked for half-tempo errors (DJ material is
	// rarely slower than 90 BPM; true 60–89 BPM tracks have no attacks on the half beats and stay).
	octaveCheckBelow = 90.0
	// octaveMidRatio: half-beat attack strength, relative to the beats', that proves the faster tempo.
	octaveMidRatio = 0.5
)

// halfBeatStrength returns the mean onset strength at the half-beat midpoints relative to the beats
// (each the max within ±10 ms).
func halfBeatStrength(env []float64, beats []float64) float64 {
	at := func(t float64) (float64, bool) {
		c := int(math.Round(t * envRate))
		if c-10 < 0 || c+10 >= len(env) {
			return 0, false
		}
		m := 0.0
		for i := c - 10; i <= c+10; i++ {
			m = math.Max(m, env[i])
		}
		return m, true
	}
	var on, mid float64
	n := 0
	for i := 0; i+1 < len(beats); i++ {
		a, ok1 := at(beats[i])
		b, ok2 := at((beats[i] + beats[i+1]) / 2)
		if ok1 && ok2 {
			on += a
			mid += b
			n++
		}
	}
	if n < 8 || on <= 0 {
		return 0
	}
	return mid / on
}

// doubleTempo rebuilds a constant grid at twice the tempo, with the bar phase taken again from the
// downbeat activations.
func doubleTempo(g Grid, down []float32, dur float64) Grid {
	P := 60 / g.BPM / 2
	m0 := g.Markers[0]
	t0 := m0.Time - float64(m0.Beat)*2*P // time of old beat 0
	kmin := int64(math.Floor((0-t0)/P)) - 4
	kmax := int64(math.Ceil((dur-t0)/P)) + 1
	var kin []int64
	var tin []float64
	for k := kmin; k <= kmax; k++ {
		if t := t0 + float64(k)*P; t >= 0 && t <= dur {
			kin, tin = append(kin, k), append(tin, t)
		}
	}
	d := make([]float64, len(down))
	for i, v := range down {
		d[i] = float64(v)
	}
	out := Grid{Mode: "constant", BPM: 2 * g.BPM, Conf: g.Conf}
	if len(tin) < 2 || len(d) == 0 {
		return g
	}
	p4, conf := barPhase(tin, d)
	out.Conf.BarPhase = conf
	shift := kin[0] + int64(p4)
	out.Beats = tin
	for i, k := range kin {
		if ((k-shift)%4+4)%4 == 0 {
			out.Downbeats = append(out.Downbeats, tin[i])
		}
	}
	out.Markers = []Marker{{t0 + float64(kmin)*P, kmin - shift}, {t0 + float64(kmax)*P, kmax - shift}}
	return out
}

// activeSpan returns the first and last time (s) with a beat activation peak above 0.3,
// and reports whether any activation exceeded that threshold.
func activeSpan(act []float32) (float64, float64, bool) {
	first, last := -1, -1
	for i, v := range act {
		if v > 0.3 {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return 0, float64(len(act)) / FPS, false
	}
	return float64(first)/FPS - 1, float64(last)/FPS + 1, true
}

// support is the mean, over a grid's beats inside [lo, hi], of the beat activation's maximum within ±40 ms.
func support(beats []float64, act []float32, lo, hi float64) float64 {
	var s float64
	n := 0
	for _, b := range beats {
		if b < lo || b > hi {
			continue
		}
		c := int(math.Round(b * FPS))
		if c-2 < 0 || c+2 >= len(act) {
			continue
		}
		m := float32(0)
		for i := c - 2; i <= c+2; i++ {
			if act[i] > m {
				m = act[i]
			}
		}
		s += float64(m)
		n++
	}
	if n == 0 {
		return 0
	}
	return s / float64(n)
}

// rephase re-numbers a grid's beats so the beats the downbeat activation favours get beatNumber % 4 == 0.
// Beat positions do not change. ok is false when the evidence margin is below minMargin.
func rephase(g Grid, down []float32, minMargin float64) (Grid, bool) {
	if len(g.Markers) < 2 || len(down) == 0 {
		return g, false
	}
	t, k := gridTimes(g.Markers, math.Inf(1))
	var sc [4]float64
	var cnt [4]int
	n := len(down)
	for i, bt := range t {
		fi := int(math.Round(bt * FPS))
		if fi < 0 || fi >= n {
			continue
		}
		m := float32(0)
		for j := max(0, fi-2); j <= min(n-1, fi+2); j++ {
			if down[j] > m {
				m = down[j]
			}
		}
		r := ((k[i] % 4) + 4) % 4
		sc[r] += float64(m)
		cnt[r]++
	}
	best, second := -1, -1
	for r := 0; r < 4; r++ {
		if cnt[r] == 0 {
			return g, false
		}
		sc[r] /= float64(cnt[r])
		if best < 0 || sc[r] > sc[best] {
			best, second = r, best
		} else if second < 0 || sc[r] > sc[second] {
			second = r
		}
	}
	if sc[best]-sc[second] < minMargin {
		return g, false
	}
	out := g
	out.Markers = make([]Marker, len(g.Markers))
	for i, mk := range g.Markers {
		out.Markers[i] = Marker{Time: mk.Time, Beat: mk.Beat - int64(best)}
	}
	out.Downbeats = nil
	for i, bt := range t {
		if (((k[i]-int64(best))%4)+4)%4 == 0 && bt >= 0 {
			out.Downbeats = append(out.Downbeats, bt)
		}
	}
	out.Conf.BarPhase = sc[best] - sc[second]
	return out, true
}

// GridFromBeatMarkers turns Engine anchors (analyzer.BeatMarker, samples at sr) into a Grid over
// [0, dur]: two anchors are a constant grid, more a fluid one.
func GridFromBeatMarkers(ms []analyzer.BeatMarker, sr int, dur float64) Grid {
	var g Grid
	if len(ms) < 2 || sr <= 0 {
		return g
	}
	g.Markers = make([]Marker, len(ms))
	for i, m := range ms {
		g.Markers[i] = Marker{Time: m.SampleOffset / float64(sr), Beat: m.BeatNumber}
	}
	t, k := gridTimes(g.Markers, dur)
	g.Beats = t
	for i := range t {
		if ((k[i]%4)+4)%4 == 0 {
			g.Downbeats = append(g.Downbeats, t[i])
		}
	}
	g.Mode = "fluid"
	if len(ms) == 2 {
		g.Mode = "constant"
	}
	g.BPM = gridBPM(g.Markers)
	return g
}

// plausible rejects grids whose tempo is outside the search range or whose beats leave long holes
// (sparse peaks on material the network does not understand): the analyzer's grid is kept then.
func plausible(g Grid, dur float64, fo FitOptions) bool {
	fo.defaults()
	if !(g.BPM >= fo.BPMLo*0.97 && g.BPM <= fo.BPMHi*1.03) {
		return false
	}
	if g.Mode != "fluid" {
		return true
	}
	ibi := diffs(g.Beats)
	med := median(ibi)
	if !(med > 0) || 60/med < fo.BPMLo*0.97 || 60/med > fo.BPMHi*1.03 {
		return false
	}
	span := g.Beats[len(g.Beats)-1] - g.Beats[0]
	covered := float64(len(g.Beats)-1) * med
	return span > 0 && covered/span > 0.8 && span > 0.5*dur
}

// snapConstant rounds a constant tempo to an integer BPM when that moves no beat inside the
// track by more than 5 ms (most electronic music is produced at integer tempi).
func snapConstant(g *Grid, dur float64) {
	if len(g.Markers) != 2 || g.BPM <= 0 {
		return
	}
	r := math.Round(g.BPM)
	if r == g.BPM {
		return
	}
	P, Pr := 60/g.BPM, 60/r
	// anchor on the first downbeat (beat 0), the grid's reference in the middle of the evidence
	t0 := g.Markers[0].Time + float64(-g.Markers[0].Beat)*P
	nBeats := dur / P
	if math.Abs(Pr-P)*nBeats > 0.005 {
		return
	}
	// re-anchor at the centre of the track to halve the worst-case displacement
	kc := math.Round((dur/2 - t0) / P)
	tc := t0 + kc*P
	for i := range g.Markers {
		g.Markers[i].Time = tc + float64(int64(g.Markers[i].Beat)-int64(kc))*Pr
	}
	for i, b := range g.Beats {
		k := math.Round((b - t0) / P)
		g.Beats[i] = tc + (k-kc)*Pr
	}
	for i, b := range g.Downbeats {
		k := math.Round((b - t0) / P)
		g.Downbeats[i] = tc + (k-kc)*Pr
	}
	g.BPM = r
}

func shiftGrid(g *Grid, s, dur float64) {
	for i := range g.Markers {
		g.Markers[i].Time += s
	}
	keep := func(x []float64) []float64 {
		out := x[:0]
		for _, v := range x {
			if v+s >= 0 && v+s <= dur {
				out = append(out, v+s)
			}
		}
		return out
	}
	g.Beats = keep(g.Beats)
	g.Downbeats = keep(g.Downbeats)
}

// BeatMarkers converts the grid to Engine beatData anchors (analyzer.BeatMarker, sample offsets).
// A fluid grid's collinear runs are merged (within 0.5 ms) to keep beatData small.
func (g Grid) BeatMarkers(sr int) []analyzer.BeatMarker {
	ms := g.Markers
	if g.Mode == "fluid" && len(ms) > 2 {
		ms = simplify(ms, 0.0005)
	}
	out := make([]analyzer.BeatMarker, len(ms))
	for i, m := range ms {
		out[i] = analyzer.BeatMarker{SampleOffset: m.Time * float64(sr), BeatNumber: m.Beat}
		if i+1 < len(ms) {
			out[i].NumBeats = int32(ms[i+1].Beat - m.Beat)
		}
	}
	return out
}

// simplify drops interior anchors whose removal moves no beat by more than tol seconds.
func simplify(ms []Marker, tol float64) []Marker {
	out := []Marker{ms[0]}
	i := 0
	for i < len(ms)-1 {
		j := i + 1
		for j+1 < len(ms) {
			a, b := ms[i], ms[j+1]
			ok := true
			for k := i + 1; k <= j; k++ {
				lin := a.Time + (b.Time-a.Time)*float64(ms[k].Beat-a.Beat)/float64(b.Beat-a.Beat)
				if math.Abs(lin-ms[k].Time) > tol {
					ok = false
					break
				}
			}
			if !ok {
				break
			}
			j++
		}
		out = append(out, ms[j])
		i = j
	}
	return out
}

// Refine replaces res's BPM and beatgrid with the engine's when it finds a valid grid and leaves
// res untouched otherwise (the current analyzer stays the fallback). It never touches cues, loops,
// key or waveforms. used reports whether the AI grid was applied.
func Refine(a *analyzer.Audio, res *analyzer.Result, opt Options) (used bool, r *Result, err error) {
	if a == nil || res == nil || a.SampleRate <= 0 {
		return false, nil, errors.New("beatgrid: no audio")
	}
	if opt.Fit.HintBPM == 0 && res.BPM > 0 {
		opt.Fit.HintBPM, opt.Fit.HintPhase = res.BPM, res.FirstBeat
	}
	if opt.DSP == nil && len(res.Beatgrid) >= 2 {
		dg := GridFromBeatMarkers(res.Beatgrid, a.SampleRate, a.Duration())
		opt.DSP = &dg
	}
	r, err = Analyze(a.Samples, a.SampleRate, opt)
	if err != nil {
		if errors.Is(err, ErrNoGrid) {
			return false, r, nil
		}
		return false, r, err
	}
	g := r.Grid
	ms := g.BeatMarkers(a.SampleRate)
	if len(ms) < 2 || !(g.BPM > 0) || math.IsInf(g.BPM, 0) {
		return false, r, nil
	}
	for i := 1; i < len(ms); i++ {
		if !(ms[i].SampleOffset > ms[i-1].SampleOffset) || ms[i].BeatNumber <= ms[i-1].BeatNumber {
			return false, r, nil
		}
	}
	res.BPM = math.Round(g.BPM*100) / 100
	if len(g.Downbeats) > 0 {
		res.FirstBeat = g.Downbeats[0]
	} else {
		res.FirstBeat = g.Beats[0]
	}
	res.Beatgrid = ms
	return true, r, nil
}
