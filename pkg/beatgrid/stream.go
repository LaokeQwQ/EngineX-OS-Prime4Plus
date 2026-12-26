package beatgrid

import (
	"errors"
	"io"
	"math"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid/internal/bgxfrontend"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid/internal/bgxmodel"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid/internal/bgxsolver"
)

// TimelineInfo re-exports AudioTimeline container/codec offset provenance for beatgrid callers.
type TimelineInfo = analyzer.TimelineInfo

// ProbeTimeline inspects file headers and computes the exact AudioTimeline FFmpeg->Engine 5.3/5.4 offset.
func ProbeTimeline(path string) (TimelineInfo, error) {
	return analyzer.ProbeTimeline(path)
}

const (
	defaultStreamCoreFrames = 8192 // 163.84 s core window (O(1) RAM)
	defaultStreamHaloFrames = 512  // 10.24 s halo on each side
	// Cap 200-fps spectral-flux onset accumulation at 90 minutes (~8.6 MB) so multi-hour
	// DJ sets stay strictly bounded in RAM even when onset alignment is enabled.
	maxOnsetDurationSec = 90 * 60
)

// StreamAnalyzer runs the BeatGridX frontend (NEON resampler + float32 mixed-radix FFT LogMel
// + optional 200-fps OnsetStream) and bounded overlap-save neural inference (StreamRunner)
// incrementally on mono PCM chunks at the track's native sample rate, followed by O(N) Solver v1.3.
type StreamAnalyzer struct {
	mdl          *Model
	sr           int
	opt          Options
	tick         func() error
	resampler    *bgxfrontend.StreamResampler
	melStream    *bgxfrontend.LogMelStream
	onsetStream  *bgxfrontend.OnsetStream
	runner       *bgxmodel.StreamRunner
	ebgwMel      []float32 // only used when an explicit legacy EBGW override is loaded
	resBuf       []float32
	melBatch     [64 * melBins]float32
	batchCount   int
	totalSamples int64
	sumSq        float64
	onsetLimit   int64
	onsetCapped  bool
	frontDur     time.Duration
	modelDur     time.Duration
	onsetDur     time.Duration
}

// NewStreamAnalyzer constructs an O(1)-memory incremental BeatGridX analyzer for mono audio at sr Hz.
func NewStreamAnalyzer(sr int, opt Options) (*StreamAnalyzer, error) {
	if sr < 8000 || sr > 384000 {
		return nil, errors.New("beatgrid: invalid sample rate")
	}
	m := opt.Model
	if m == nil {
		var err error
		if m, err = DefaultModel(); err != nil {
			return nil, err
		}
	}
	tick := opt.Tick
	if tick == nil {
		tick = func() error { return nil }
	}
	sa := &StreamAnalyzer{
		mdl:        m,
		sr:         sr,
		opt:        opt,
		tick:       tick,
		resampler:  bgxfrontend.NewStreamResampler(sr, bgxfrontend.DefaultSampleRate),
		melStream:  bgxfrontend.NewLogMelStream(),
		resBuf:     make([]float32, 0, 16384),
		onsetLimit: int64(bgxfrontend.DefaultSampleRate) * maxOnsetDurationSec,
	}
	if m.bgxw != nil && m.bgxw.inner != nil {
		core := opt.ChunkFrames
		if core <= 0 {
			core = defaultStreamCoreFrames
		}
		halo := opt.HaloFrames
		if halo <= 0 {
			halo = defaultStreamHaloFrames
		}
		workers := opt.Workers
		if workers <= 0 {
			workers = 1
		}
		sa.runner = m.bgxw.inner.NewStreamRunner(bgxmodel.StreamConfig{
			CoreFrames: core,
			HaloFrames: halo,
			Workers:    workers,
		})
		if !opt.NoAlign && !opt.NoOnset {
			if opt.FastOnset {
				sa.melStream.EnableOnsetFlux()
			} else {
				sa.onsetStream = bgxfrontend.NewOnsetStream()
			}
		}
	}
	return sa, nil
}

func (sa *StreamAnalyzer) flushMelBatch() {
	if sa.batchCount == 0 {
		return
	}
	t0 := time.Now()
	if sa.runner != nil {
		for i := 0; i < sa.batchCount; i++ {
			sa.runner.PushMelFrame(sa.melBatch[i*melBins : (i+1)*melBins])
		}
	} else {
		sa.ebgwMel = append(sa.ebgwMel, sa.melBatch[:sa.batchCount*melBins]...)
	}
	sa.modelDur += time.Since(t0)
	sa.batchCount = 0
}

func (sa *StreamAnalyzer) pushMelRow(row []float32) {
	copy(sa.melBatch[sa.batchCount*melBins:(sa.batchCount+1)*melBins], row[:melBins])
	sa.batchCount++
	if sa.batchCount == 64 {
		sa.flushMelBatch()
	}
}

// Push feeds a chunk of mono float32 samples at the analyzer's native sample rate.
func (sa *StreamAnalyzer) Push(chunk []float32) error {
	if len(chunk) == 0 {
		return nil
	}
	if err := sa.tick(); err != nil {
		return err
	}
	sa.sumSq += bgxfrontend.SumSqF32(chunk)
	sa.totalSamples += int64(len(chunk))

	t0 := time.Now()
	sa.resBuf = sa.resampler.Process(chunk, sa.resBuf[:0])
	modelBefore := sa.modelDur
	sa.melStream.ProcessFrames(sa.resBuf, sa.pushMelRow)
	sa.frontDur += time.Since(t0) - (sa.modelDur - modelBefore)

	if sa.onsetStream != nil && !sa.onsetCapped {
		if sa.totalSamples*int64(bgxfrontend.DefaultSampleRate)/int64(sa.sr) > sa.onsetLimit {
			sa.onsetStream = nil
			sa.onsetCapped = true
		} else if len(sa.resBuf) > 0 {
			tOn := time.Now()
			sa.onsetStream.Process(sa.resBuf)
			sa.onsetDur += time.Since(tOn)
		}
	}
	return nil
}

// ReserveDuration pre-allocates streaming output and onset slices when the track's
// approximate duration is known from the container header, avoiding repeated slice growth.
func (sa *StreamAnalyzer) ReserveDuration(seconds float64) {
	if sa == nil || seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return
	}
	// Cap pre-allocation to 90 minutes so corrupt headers cannot trigger OOM.
	if seconds > maxOnsetDurationSec {
		seconds = maxOnsetDurationSec
	}
	if sa.runner != nil {
		sa.runner.ReserveOutput(int(seconds*bgxfrontend.LogMelFPS) + 64)
	}
	if sa.onsetStream != nil {
		sa.onsetStream.ReserveFrames(int(seconds*sa.onsetStream.FPS()) + 64)
	}
}

// Close releases any background worker goroutines if Finish was not called.
// Safe to call multiple times or after Finish.
func (sa *StreamAnalyzer) Close() {
	if sa == nil {
		return
	}
	if sa.runner != nil {
		sa.runner.Close()
	}
}

// Finish flushes all streaming stages, runs Solver v1.3 (for BGXW) or legacy Fit (for EBGW),
// and returns the final beatgrid Result.
func (sa *StreamAnalyzer) Finish() (*Result, error) {
	if err := sa.tick(); err != nil {
		return nil, err
	}
	if sa.totalSamples == 0 {
		return nil, ErrNoGrid
	}
	dur := float64(sa.totalSamples) / float64(sa.sr)
	rms := math.Sqrt(sa.sumSq / float64(sa.totalSamples))

	t0 := time.Now()
	sa.resBuf = sa.resampler.Flush(sa.resBuf[:0])
	modelBefore := sa.modelDur
	if len(sa.resBuf) > 0 {
		sa.melStream.ProcessFrames(sa.resBuf, sa.pushMelRow)
	}
	sa.melStream.FinishFrames(sa.pushMelRow)
	sa.flushMelBatch()
	sa.frontDur += time.Since(t0) - (sa.modelDur - modelBefore)

	var onsetEnv []float64
	var onsetFPS float64
	if sa.onsetStream != nil {
		tOn := time.Now()
		if len(sa.resBuf) > 0 {
			sa.onsetStream.Process(sa.resBuf)
		}
		onsetEnv, onsetFPS = sa.onsetStream.Finish()
		sa.onsetDur += time.Since(tOn)
	} else if sa.opt.FastOnset && !sa.opt.NoAlign && !sa.opt.NoOnset {
		onsetEnv, onsetFPS = sa.melStream.OnsetFlux()
	}
	sa.resBuf = nil

	if err := sa.tick(); err != nil {
		return nil, err
	}

	// Legacy EBGW override path
	if sa.runner == nil {
		T := len(sa.ebgwMel) / melBins
		tM := time.Now()
		beat, down, err := sa.mdl.Forward(sa.ebgwMel, T, sa.tick)
		sa.ebgwMel = nil
		if err != nil {
			return nil, err
		}
		sa.modelDur += time.Since(tM)
		if rms < 1e-5 {
			return &Result{Frames: T, Duration: dur, SampleRate: sa.sr}, ErrNoGrid
		}
		tFit := time.Now()
		g := Fit(beat, down, dur, sa.opt.Fit)
		fitDur := time.Since(tFit)
		res := &Result{
			Grid:       g,
			Source:     "network",
			Frames:     T,
			Duration:   dur,
			SampleRate: sa.sr,
			Timing: Timing{
				Frontend: sa.frontDur,
				Model:    sa.modelDur,
				Fit:      fitDur,
				Align:    sa.onsetDur,
			},
		}
		if g.Mode == "none" || len(g.Beats) < 8 || !plausible(g, dur, sa.opt.Fit) {
			return res, ErrNoGrid
		}
		if g.Mode == "constant" {
			snapConstant(&res.Grid, dur)
		}
		return res, nil
	}

	tM := time.Now()
	mdlOut := sa.runner.Finish()
	sa.modelDur += time.Since(tM)

	if err := sa.tick(); err != nil {
		return nil, err
	}

	T := mdlOut.T
	res := &Result{
		Source:     "network",
		Frames:     T,
		Duration:   dur,
		SampleRate: sa.sr,
		Timing: Timing{
			Frontend: sa.frontDur,
			Model:    sa.modelDur,
			Align:    sa.onsetDur,
		},
	}

	// Digital silence / ultra-short track guard
	if rms < 1e-5 || T < 100 {
		res.Grid.Mode = "none"
		return res, ErrNoGrid
	}

	beatProb := make([]float64, T)
	downProb := make([]float64, T)
	for i := 0; i < T; i++ {
		bp := bgxmodel.Sigmoid64(float64(mdlOut.BeatLogit[i]))
		dp := bgxmodel.Sigmoid64(float64(mdlOut.DownLogit[i]))
		beatProb[i] = bp
		downProb[i] = dp
	}
	// Check rhythmic peak contrast so pure drones/noise without beat structure return ErrNoGrid
	if !hasBeatContrast(beatProb) {
		res.Grid.Mode = "none"
		return res, ErrNoGrid
	}

	tFit := time.Now()
	cfg := bgxsolver.DefaultV15Config()
	solRes := bgxsolver.SolveV15(beatProb, downProb, cfg, onsetEnv, onsetFPS)
	res.Timing.Fit = time.Since(tFit)

	if solRes.Error != nil || solRes.BPM == nil || len(solRes.Beats) < 8 {
		res.Grid.Mode = "none"
		return res, ErrNoGrid
	}

	g, meter, abstain := gridFromV13(solRes, beatProb, dur)
	res.Meter = meter
	res.BarAbstain = abstain

	if g.Mode == "none" || len(g.Beats) < 8 || !plausible(g, dur, sa.opt.Fit) {
		res.Grid = g
		return res, ErrNoGrid
	}
	if g.Mode == "constant" {
		snapConstant(&g, dur)
	}
	res.Grid = g
	return res, nil
}

func hasBeatContrast(prob []float64) bool {
	if len(prob) < 32 {
		return false
	}
	// A fixed hop can always hit the same phase (e.g. 25 frames at
	// 120 BPM), so it may miss every peak or see only peaks. Test
	// max - upper median >= 0.08 exactly, without sorting or modifying
	// solver input: strictly more than half must be that far below max.
	peak := 0.0
	for _, p := range prob {
		if p > peak {
			peak = p
		}
	}
	if peak < 0.20 {
		return false
	}
	quiet := 0
	for _, p := range prob {
		if peak-p >= 0.08 {
			quiet++
			if quiet > len(prob)/2 {
				return true
			}
		}
	}
	return false
}

// gridFromV13 converts a BeatGridX Solver v1.3 output into EngineX-OS's Grid structure
// with canonical Engine beatData anchor markers (2 anchors spanning [-4..end] for constant
// tempo, or collinear-simplified per-beat anchors for dynamic/fluid tempo) and calibrated
// Confidence fields for AuditGrid.
func gridFromV13(solRes bgxsolver.Result, beatProb []float64, dur float64) (Grid, int, bool) {
	bpm := *solRes.BPM
	beats := solRes.Beats
	L := len(beats)
	dynamic := solRes.Solver.V11Dynamic != nil && *solRes.Solver.V11Dynamic
	abstain := solRes.Solver.BarAbstain != nil && *solRes.Solver.BarAbstain
	meter := 4
	if solRes.Solver.MeterHat != nil && *solRes.Solver.MeterHat > 0 {
		meter = *solRes.Solver.MeterHat
	}

	var downs []float64
	if !abstain && len(solRes.Downbeats) > 0 {
		downs = append([]float64(nil), solRes.Downbeats...)
	}

	// Find index in beats of the first downbeat (beat 0 in Engine numbering).
	firstIdx := 0
	if len(downs) > 0 {
		bestDist := math.Inf(1)
		d0 := downs[0]
		for i, bt := range beats {
			if d := math.Abs(bt - d0); d < bestDist {
				bestDist = d
				firstIdx = i
			}
			if bt > d0+0.1 {
				break
			}
		}
	}

	mode := "constant"
	var markers []Marker
	if !dynamic {
		P := 60.0 / bpm
		if solRes.Solver.V11ConstPeriodS != nil && *solRes.Solver.V11ConstPeriodS > 0 {
			P = *solRes.Solver.V11ConstPeriodS
			bpm = 60.0 / P
		} else if L >= 2 {
			P = (beats[L-1] - beats[0]) / float64(L-1)
			bpm = 60.0 / P
		}
		t0 := beats[firstIdx]
		kMin := int64(math.Floor((0-t0)/P)) - 4
		kMax := int64(math.Ceil((dur-t0)/P)) + 1
		if kMax <= kMin {
			kMax = kMin + int64(L) + 4
		}
		markers = []Marker{
			{Time: t0 + float64(kMin)*P, Beat: kMin},
			{Time: t0 + float64(kMax)*P, Beat: kMax},
		}
	} else {
		mode = "fluid"
		raw := make([]Marker, 0, L+2)
		if L >= 2 {
			p0 := beats[1] - beats[0]
			if p0 > 0 && beats[0] > 0 {
				kPre := int64(math.Ceil(beats[0]/p0)) + 4
				raw = append(raw, Marker{Time: beats[0] - float64(kPre)*p0, Beat: int64(-firstIdx) - kPre})
			}
		}
		for i, bt := range beats {
			raw = append(raw, Marker{Time: bt, Beat: int64(i - firstIdx)})
		}
		if L >= 2 {
			pEnd := beats[L-1] - beats[L-2]
			if pEnd > 0 && beats[L-1] < dur {
				kPost := int64(math.Ceil((dur-beats[L-1])/pEnd)) + 1
				raw = append(raw, Marker{Time: beats[L-1] + float64(kPost)*pEnd, Beat: int64(L-1-firstIdx) + kPost})
			}
		}
		markers = simplify(raw, 0.0005)
	}

	// Compute activation-backed Confidence metrics for AuditGrid.
	conf := computeV13Confidence(beats, beatProb, solRes, abstain)
	return Grid{
		Mode:      mode,
		BPM:       bpm,
		Beats:     append([]float64(nil), beats...),
		Downbeats: downs,
		Markers:   markers,
		Conf:      conf,
	}, meter, abstain
}

func computeV13Confidence(beats []float64, beatProb []float64, solRes bgxsolver.Result, abstain bool) Confidence {
	var conf Confidence
	if len(beatProb) == 0 || len(beats) == 0 {
		return conf
	}
	// Adaptive local peak threshold so both calibrated and prior-odds-weighted models score cleanly.
	pks, _ := localPeaks(beatProb, 0.30, 3)
	if len(pks) < 4 {
		pks, _ = localPeaks(beatProb, 0.15, 3)
	}
	if len(pks) > 0 {
		conf.Hold = matchFrac(pks, beats, 0.035)
		conf.Rec = matchFrac(pks, beats, 0.050)
		conf.Prec = matchFrac(beats, pks, 0.050)
		if conf.Rec+conf.Prec > 0 {
			conf.ConstF = 2 * conf.Rec * conf.Prec / (conf.Rec + conf.Prec)
		}
	}
	if solRes.Solver.PeakF > conf.ConstF {
		conf.ConstF = solRes.Solver.PeakF
	}
	if !abstain && solRes.Solver.BarMargin != nil {
		conf.BarPhase = *solRes.Solver.BarMargin
	}
	return conf
}

// ApplyTimelineShift adjusts a beatgrid's anchors, beats, and downbeats by shiftSec
// (EngineTimeS = DecodedTimeS + shiftSec), keeping all times aligned to Engine 5.3/5.4 playback.
func ApplyTimelineShift(g *Grid, shiftSec, dur float64) {
	if g == nil || shiftSec == 0 || math.IsNaN(shiftSec) || math.IsInf(shiftSec, 0) {
		return
	}
	shiftGrid(g, shiftSec, dur)
}

// AnalyzeFile opens any supported audio format (WAV, FLAC, MP3, OGG, Opus, M4A/AAC, ALAC, AIFF,
// WMA, MP4) using O(1)-memory streaming (native WAV NEON / enginex-avdec / native Go / ffmpeg),
// runs BeatGridX streaming inference + Solver v1.3, and optionally applies verified AudioTimeline
// Engine 5.3/5.4 sample-origin alignment (when opt.AlignEngine is true).
func AnalyzeFile(path string, opt Options) (*Result, error) {
	tl, _ := analyzer.ProbeTimeline(path)
	ticker := opt.Ticker
	if ticker == nil && opt.Tick != nil {
		ticker = tickFuncAdapter(opt.Tick)
	}
	if opt.Tick == nil && opt.Ticker != nil {
		opt.Tick = opt.Ticker.Tick
	}
	stream, err := analyzer.OpenStream(path, ticker)
	if err != nil {
		return nil, err
	}
	defer func() {
		if stream != nil {
			_ = stream.Close()
		}
	}()

	meta := stream.Meta()
	sa, err := NewStreamAnalyzer(stream.SampleRate(), opt)
	if err != nil {
		return nil, err
	}
	defer sa.Close()
	buf := make([]float32, 16384)
	for {
		n, rerr := stream.ReadMono(buf)
		if n > 0 {
			if perr := sa.Push(buf[:n]); perr != nil {
				return nil, perr
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}
	cerr := stream.Close()
	stream = nil
	if cerr != nil {
		return nil, cerr
	}
	res, err := sa.Finish()
	if res != nil {
		res.Timeline = tl
		res.Decoder = meta.Decoder
		// Native go-mp3 fallback already trims Engine 5.3 start offset via PeekMP3StartOffset;
		// only apply FFmpegToEngineSec when timeline provenance is verified Exact and decoded
		// via libav (avdec/ffmpeg) or lossless/MP4.
		if opt.AlignEngine && err == nil && tl.Exact && tl.FFmpegToEngineSec != 0 && meta.Decoder != "mp3" {
			ApplyTimelineShift(&res.Grid, tl.FFmpegToEngineSec, res.Duration)
			res.TimelineApplied = true
		}
	}
	return res, err
}

type tickFuncAdapter func() error

func (f tickFuncAdapter) Tick() error { return f() }
