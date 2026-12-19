// Command offset-library measures, on a real rekordbox USB export, how rekordbox's timeline relates to the audio
// files: for every MP3 header class it infers which structural atoms rekordbox trims (tag frame, encoder delay, 529)
// from rekordbox's own stored waveforms, pooled over the library, and compares that with the engine's rekordbox rules.
// Read only: it decodes the first seconds of each file with the pure-Go decoders and writes nothing to the stick.
//
//	offset-library [-limit N] [-seconds S] <volume root containing PIONEER/>  > report.json
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/audioheader"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/offsetengine"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"github.com/hajimehoshi/go-mp3"
)

type fileRow struct {
	Path      string  `json:"path"`
	Class     string  `json:"class"`
	Entries   int     `json:"entries"`
	EntryRate float64 `json:"entryRate"`
	PVBR      uint32  `json:"pvbrTotal,omitempty"`
	Shift     float64 `json:"shift"`
	Rho       float64 `json:"rho"`
	Margin    float64 `json:"margin"`
	Plateau   float64 `json:"plateau"`
	Info      bool    `json:"informative"`
	Err       string  `json:"error,omitempty"`
}

type classRow struct {
	offsetengine.ClassPosterior
	BestName   string `json:"best"`
	SecondName string `json:"second"`
	RuleTrim   string `json:"rekordboxRuleTrim"`
	RuleStatus string `json:"rekordboxRuleStatus"`
	Agrees     string `json:"agreesWithRule"`
}

func main() {
	limit := flag.Int("limit", 0, "tracks to look at (0: all)")
	secs := flag.Float64("seconds", 25, "seconds decoded per track")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: offset-library [-limit N] [-seconds S] <volume root>")
		os.Exit(2)
	}
	root := flag.Arg(0)
	lib, err := rekordbox.ReadPDB(filepath.Join(root, "PIONEER", "rekordbox", "export.pdb"))
	if err != nil {
		lib, err = rekordbox.ReadSQLiteWhole(context.Background(), filepath.Join(root, "PIONEER", "rekordbox", "exportLibrary.db"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "offset-library:", err)
		os.Exit(1)
	}
	res, err := compat.NewResolver(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "offset-library:", err)
		os.Exit(1)
	}
	var rows []fileRow
	var obs []offsetengine.Observation
	var phases []float64
	for i, t := range lib.Tracks {
		if *limit > 0 && i >= *limit {
			break
		}
		row := fileRow{Path: t.Path}
		rel, err := res.Resolve(t.Path)
		if err != nil {
			row.Err = "resolve: " + err.Error()
			rows = append(rows, row)
			continue
		}
		path := res.FullPath(rel)
		facts, err := offsetengine.Probe(path)
		if err != nil {
			row.Err = "probe: " + err.Error()
			rows = append(rows, row)
			continue
		}
		row.Class = facts.Class()
		heights, pvbr, err := storedHeights(root, t.AnalysisPath)
		if err != nil {
			row.Err = "anlz: " + err.Error()
			rows = append(rows, row)
			continue
		}
		row.PVBR = pvbr
		x, rate, err := rawDecode(path, facts, *secs)
		if err != nil {
			row.Err = "decode: " + err.Error()
			rows = append(rows, row)
			continue
		}
		length := t.Duration
		if pvbr > 0 && rate > 0 {
			length = float64(pvbr) / float64(rate)
		}
		row.Entries = len(heights)
		if length > 0 {
			row.EntryRate = snapRate(float64(len(heights)) / length)
		}
		if row.EntryRate == 0 {
			row.Err = "no length for the entry rate"
			rows = append(rows, row)
			continue
		}
		m, ok := offsetengine.MatchWaveform(heights, x, rate, row.EntryRate, 120)
		if !ok {
			row.Err = "match: too little audio"
			rows = append(rows, row)
			continue
		}
		row.Shift, row.Rho, row.Margin, row.Plateau, row.Info = m.Shift, m.Rho, m.Margin, m.Plateau, m.Informative()
		rows = append(rows, row)
		switch facts.Format {
		case "mp3":
			obs = append(obs, offsetengine.Observation{Key: t.Path, Facts: facts, Match: m})
		case "wav", "flac":
			if m.Informative() {
				phases = append(phases, m.Shift)
			}
		}
	}
	phase, phaseN := 0.0, len(phases)
	if phaseN > 0 {
		sort.Float64s(phases)
		phase = phases[phaseN/2]
	}
	var classes []classRow
	for _, cp := range offsetengine.SolveLibrary(obs, phase) {
		c := classRow{ClassPosterior: cp, BestName: cp.Best.String(), SecondName: cp.Second.String()}
		f := offsetengine.Facts{} // the rule's trim as text for the first file of the class
		for _, o := range obs {
			if o.Facts.Class() == cp.Class {
				f = o.Facts
				break
			}
		}
		c.RuleTrim = offsetengine.TrimOf(offsetengine.Rekordbox7, f)
		c.RuleStatus = offsetengine.StatusOf(offsetengine.Rekordbox7, f)
		if c.RuleTrim != "" {
			c.Agrees = fmt.Sprint(c.RuleTrim == fmt.Sprint(offsetengine.TrimAtoms(offsetengine.Atom(cp.Best), f)))
		}
		classes = append(classes, c)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", " ")
	_ = enc.Encode(map[string]any{"tracks": len(lib.Tracks), "phase": phase, "phaseFromLossless": phaseN,
		"classes": classes, "files": rows})
}

// snapRate returns the detail waveform's entries per second: 150 or 200 when the measured ratio is within 2 %.
func snapRate(r float64) float64 {
	for _, c := range []float64{150, 200} {
		if math.Abs(r-c)/c < 0.02 {
			return c
		}
	}
	return r
}

func storedHeights(root, analysisPath string) ([]float64, uint32, error) {
	base := strings.TrimSuffix(analysisPath, filepath.Ext(analysisPath))
	var pvbr uint32
	if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(base+".DAT", "/")))); err == nil {
		if p, err := offsetengine.ParsePVBR(b); err == nil {
			pvbr = p.Total
		}
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(base+".EXT", "/"))))
	if err != nil {
		return nil, pvbr, err
	}
	a, err := rekordbox.ParseAnalysis(b)
	if err != nil {
		return nil, pvbr, err
	}
	for _, tag := range []string{"PWV3", "PWV5"} {
		for _, w := range a.Waveforms {
			if w.Tag != tag {
				continue
			}
			var h []float64
			switch tag {
			case "PWV3":
				for _, v := range w.Data {
					h = append(h, float64(v&31))
				}
			case "PWV5":
				for i := 0; i+1 < len(w.Data); i += 2 {
					v := int(w.Data[i])<<8 | int(w.Data[i+1])
					h = append(h, float64((v>>2)&31))
				}
			}
			return h, pvbr, nil
		}
	}
	return nil, pvbr, fmt.Errorf("no PWV3/PWV5")
}

// rawDecode returns the first secs seconds, mono, decoded without any start trim (MP3: every frame, tag frames
// included, as go-mp3 does; lossless: as stored).
func rawDecode(path string, f offsetengine.Facts, secs float64) ([]float64, int, error) {
	switch f.Format {
	case "mp3":
		fh, err := os.Open(path)
		if err != nil {
			return nil, 0, err
		}
		defer fh.Close()
		br := bufio.NewReaderSize(fh, 8192)
		if err := audioheader.SkipID3(br); err != nil {
			return nil, 0, err
		}
		d, err := mp3.NewDecoder(br)
		if err != nil {
			return nil, 0, err
		}
		n := int(secs * float64(d.SampleRate()))
		buf := make([]byte, 4*n)
		got, _ := io.ReadFull(d, buf)
		x := make([]float64, got/4)
		for i := range x {
			l := int16(uint16(buf[4*i]) | uint16(buf[4*i+1])<<8)
			r := int16(uint16(buf[4*i+2]) | uint16(buf[4*i+3])<<8)
			x[i] = (float64(l) + float64(r)) / 65536
		}
		return x, d.SampleRate(), nil
	case "wav", "flac":
		a, err := analyzer.DecodeFile(path)
		if err != nil {
			return nil, 0, err
		}
		n := min(len(a.Samples), int(secs*float64(a.SampleRate)))
		x := make([]float64, n)
		for i := range x {
			x[i] = float64(a.Samples[i])
		}
		return x, a.SampleRate, nil
	}
	return nil, 0, fmt.Errorf("format %q not decoded", f.Format)
}
