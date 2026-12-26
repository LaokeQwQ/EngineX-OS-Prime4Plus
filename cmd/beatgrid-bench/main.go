// Command beatgrid-bench runs the AI beatgrid engine (pkg/beatgrid) or the current analyzer
// (pkg/analyzer) on a list of audio files and writes one prediction JSON per track
// (the benchmark's shared format: bpm, beats, downbeats, markers, wall_s, cpu_s, max_rss_kb).
//
//	beatgrid-bench -system ebg -model ebg.ebgw -list tracks.tsv -audio <dir> -out <dir>
//
// Each track is analysed in a fresh child process (-one) so cpu_s and max_rss_kb are per track.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid"
)

type marker struct {
	T    float64 `json:"t"`
	Beat int64   `json:"beat"`
}

type pred struct {
	BPM       float64   `json:"bpm"`
	Beats     []float64 `json:"beats"`
	Downbeats []float64 `json:"downbeats,omitempty"`
	// DownbeatsGrid: beats whose beat number % 4 == 0 for systems without a bar phase (enginex_main).
	DownbeatsGrid []float64          `json:"downbeats_grid,omitempty"`
	Markers       []marker           `json:"markers,omitempty"`
	Mode          string             `json:"mode,omitempty"`
	Extra         map[string]float64 `json:"extra,omitempty"`
	WallS         float64            `json:"wall_s"`
	CPUS          float64            `json:"cpu_s"`
	MaxRSSKB      int64              `json:"max_rss_kb"`
	Error         *string            `json:"error"`
}

func expand(ms []analyzer.BeatMarker, sr int, dur float64) (beats, downs []float64) {
	for i := 0; i+1 < len(ms); i++ {
		a, b := ms[i], ms[i+1]
		if b.BeatNumber <= a.BeatNumber {
			continue
		}
		last := b.BeatNumber
		if i+2 < len(ms) {
			last--
		}
		for n := a.BeatNumber; n <= last; n++ {
			x := (a.SampleOffset + (b.SampleOffset-a.SampleOffset)*float64(n-a.BeatNumber)/float64(b.BeatNumber-a.BeatNumber)) / float64(sr)
			if x >= 0 && x <= dur {
				beats = append(beats, x)
				if ((n%4)+4)%4 == 0 {
					downs = append(downs, x)
				}
			}
		}
	}
	return
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func analyseOne(system, model, path string) pred {
	var p pred
	fail := func(err error) pred { s := err.Error(); p.Error = &s; return p }
	switch system {
	case "bgx_v13", "bgx_v13_noonset":
		var m *beatgrid.Model
		var err error
		if model != "" {
			blob, rerr := os.ReadFile(model)
			if rerr != nil {
				return fail(rerr)
			}
			m, err = beatgrid.LoadModel(blob)
		} else {
			m, err = beatgrid.DefaultModel()
		}
		if err != nil {
			return fail(err)
		}
		r, err := beatgrid.AnalyzeFile(path, beatgrid.Options{
			Model:       m,
			NoOnset:     system == "bgx_v13_noonset",
			AlignEngine: true,
		})
		if r != nil {
			p.Extra = map[string]float64{
				"frontend_s": r.Timing.Frontend.Seconds(), "model_s": r.Timing.Model.Seconds(),
				"fit_s": r.Timing.Fit.Seconds(), "onset_s": r.Timing.Align.Seconds(),
				"timeline_shift_ms": r.Timeline.FFmpegToEngineSec * 1000,
			}
			p.Mode = r.Grid.Mode
		}
		if err != nil {
			return fail(err)
		}
		g := r.Grid
		p.BPM, p.Beats, p.Downbeats = g.BPM, g.Beats, g.Downbeats
		for _, mk := range g.Markers {
			p.Markers = append(p.Markers, marker{mk.Time, mk.Beat})
		}
		return p
	case "enginex_import_stream", "enginex_import_stream_fast":
		var m *beatgrid.Model
		var err error
		if model != "" {
			blob, rerr := os.ReadFile(model)
			if rerr != nil {
				return fail(rerr)
			}
			m, err = beatgrid.LoadModel(blob)
		} else {
			m, err = beatgrid.DefaultModel()
		}
		if err != nil {
			return fail(err)
		}
		stream, err := analyzer.OpenStream(path, nil)
		if err != nil {
			return fail(err)
		}
		defer func() {
			if stream != nil {
				_ = stream.Close()
			}
		}()
		opts := beatgrid.Options{Model: m, AlignEngine: true, Workers: 1}
		if system == "enginex_import_stream_fast" {
			opts.FastOnset = true
		}
		sa, err := beatgrid.NewStreamAnalyzer(stream.SampleRate(), opts)
		if err != nil {
			return fail(err)
		}
		defer sa.Close()
		res, meta, err := analyzer.AnalyzeStream(stream, analyzer.StreamAnalyzeOptions{OnChunk: sa.Push})
		if err != nil {
			return fail(err)
		}
		cerr := stream.Close()
		stream = nil
		if cerr != nil {
			return fail(cerr)
		}
		r, err := sa.Finish()
		if err != nil {
			return fail(err)
		}
		p.Mode = r.Grid.Mode
		p.BPM, p.Beats, p.Downbeats = r.Grid.BPM, r.Grid.Beats, r.Grid.Downbeats
		p.Extra = map[string]float64{
			"frontend_s": r.Timing.Frontend.Seconds(), "model_s": r.Timing.Model.Seconds(),
			"fit_s": r.Timing.Fit.Seconds(), "onset_s": r.Timing.Align.Seconds(),
			"wave_pts": float64(len(res.Waveform)), "key_id": float64(res.Key.EngineID),
			"sr": float64(meta.SampleRate),
		}
		for _, mk := range r.Grid.Markers {
			p.Markers = append(p.Markers, marker{mk.Time, mk.Beat})
		}
		return p
	}
	a, err := analyzer.DecodeFile(path)
	if err != nil {
		return fail(err)
	}
	dur := a.Duration()
	switch system {
	case "enginex_main":
		res, err := analyzer.Analyze(a, analyzer.Options{})
		if err != nil {
			return fail(err)
		}
		p.BPM = res.BPM
		p.Beats, p.DownbeatsGrid = expand(res.Beatgrid, a.SampleRate, dur)
		for _, m := range res.Beatgrid {
			p.Markers = append(p.Markers, marker{m.SampleOffset / float64(a.SampleRate), m.BeatNumber})
		}
	case "ebg_path": // what ships: the analyzer, then Refine (DSP hint, fallback to the analyzer's grid)
		blob, err := os.ReadFile(model)
		if err != nil {
			return fail(err)
		}
		m, err := beatgrid.LoadModel(blob)
		if err != nil {
			return fail(err)
		}
		res, err := analyzer.Analyze(a, analyzer.Options{})
		if err != nil {
			return fail(err)
		}
		used, r, err := beatgrid.Refine(a, res, beatgrid.Options{Model: m})
		if err != nil {
			return fail(err)
		}
		p.Mode = "fallback"
		if used {
			p.Mode = r.Grid.Mode + "/" + r.Source
			p.Extra = map[string]float64{"net_support": r.NetSupport, "dsp_support": r.DSPSupport,
				"rebarred": b2f(r.Rebarred), "octave": b2f(r.OctaveFixed), "align_shift_ms": r.Align.Shift * 1000,
				"frontend_s": r.Timing.Frontend.Seconds(), "model_s": r.Timing.Model.Seconds(), "fit_s": r.Timing.Fit.Seconds(), "align_s": r.Timing.Align.Seconds()}
		}
		p.BPM = res.BPM
		p.Beats, p.Downbeats = expand(res.Beatgrid, a.SampleRate, dur)
		for _, mk := range res.Beatgrid {
			p.Markers = append(p.Markers, marker{mk.SampleOffset / float64(a.SampleRate), mk.BeatNumber})
		}
	case "ebg", "ebg_noalign":
		blob, err := os.ReadFile(model)
		if err != nil {
			return fail(err)
		}
		m, err := beatgrid.LoadModel(blob)
		if err != nil {
			return fail(err)
		}
		r, err := beatgrid.Analyze(a.Samples, a.SampleRate, beatgrid.Options{Model: m, NoAlign: system == "ebg_noalign"})
		if r != nil {
			p.Extra = map[string]float64{
				"frontend_s": r.Timing.Frontend.Seconds(), "model_s": r.Timing.Model.Seconds(),
				"fit_s": r.Timing.Fit.Seconds(), "align_s": r.Timing.Align.Seconds(),
				"align_shift_ms": r.Align.Shift * 1000, "align_sharp": r.Align.Sharpness,
				"hold": r.Grid.Conf.Hold, "bar_conf": r.Grid.Conf.BarPhase,
			}
			p.Mode = r.Grid.Mode
		}
		if err != nil {
			return fail(err)
		}
		g := r.Grid
		p.BPM, p.Beats, p.Downbeats = g.BPM, g.Beats, g.Downbeats
		for _, mk := range g.Markers {
			p.Markers = append(p.Markers, marker{mk.Time, mk.Beat})
		}
	default:
		return fail(fmt.Errorf("unknown system %q", system))
	}
	return p
}

func main() {
	system := flag.String("system", "bgx_v13", "bgx_v13 | bgx_v13_noonset | enginex_import_stream | ebg | ebg_noalign | ebg_path | enginex_main")
	model := flag.String("model", "", "EBGW model file (ebg)")
	list := flag.String("list", "", "tracks.tsv (track_id, audio path relative to -audio)")
	audioDir := flag.String("audio", "", "audio directory")
	out := flag.String("out", "", "output directory")
	one := flag.String("one", "", "internal: analyse one file and print JSON")
	timeout := flag.Duration("timeout", 10*time.Minute, "per-track timeout")
	flag.Parse()
	if *one != "" {
		json.NewEncoder(os.Stdout).Encode(analyseOne(*system, *model, *one))
		return
	}
	f, err := os.Open(*list)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	defer f.Close()
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	self, _ := os.Executable()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		cols := strings.Split(sc.Text(), "\t")
		if len(cols) < 2 || cols[0] == "track_id" {
			continue
		}
		id, rel := cols[0], cols[1]
		dst := filepath.Join(*out, id+".json")
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		path := rel
		if !filepath.IsAbs(rel) {
			path = filepath.Join(*audioDir, rel)
		}
		cmd := exec.Command(self, "-one", path, "-system", *system, "-model", *model)
		cmd.Stderr = os.Stderr
		start := time.Now()
		done := make(chan struct{})
		timer := time.AfterFunc(*timeout, func() { _ = cmd.Process.Kill() })
		outb, err := cmd.Output()
		timer.Stop()
		close(done)
		var p pred
		if err != nil || json.Unmarshal(outb, &p) != nil {
			msg := fmt.Sprintf("child failed: %v", err)
			p = pred{Error: &msg}
		}
		p.WallS = time.Since(start).Seconds()
		if st, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok && st != nil {
			p.CPUS = time.Duration(st.Utime.Nano() + st.Stime.Nano()).Seconds()
			p.MaxRSSKB = int64(st.Maxrss)
		}
		b, _ := json.Marshal(p)
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		n++
	}
	fmt.Fprintf(os.Stderr, "%d tracks\n", n)
}
