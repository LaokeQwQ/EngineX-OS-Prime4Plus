// Command offset-k1 dumps what a rekordbox export says about each track's timeline, for kit K1 of the Audio Offset
// Benchmark: track path, sample rate and length from the export, the PQTZ/PQT2 grid, cues, the detail waveforms
// (PWV3, PWV5, PWV7, base64) and the PVBR seek-index total of every ANLZ file. One JSON object per line. Read only.
//
//	offset-k1 <volume root containing PIONEER/>
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/offsetengine"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

type row struct {
	ID          uint32            `json:"id"`
	Path        string            `json:"path"`
	SampleRate  int               `json:"rate"`
	Duration    float64           `json:"duration"`
	SampleCount uint64            `json:"samples"`
	BPM         float64           `json:"bpm"`
	Beats       [][3]float64      `json:"beats"` // number, bpm, time in ms incl. PQT2 sub-ms
	Cues        []rekordbox.Cue   `json:"cues"`
	Waves       map[string]string `json:"waves"` // tag -> base64 (entry bytes in waveBytes)
	WaveBytes   map[string]uint32 `json:"waveBytes"`
	PVBRTotal   uint32            `json:"pvbrTotal"`
	Errors      []string          `json:"errors,omitempty"`
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: offset-k1 <volume root>")
		os.Exit(2)
	}
	root := os.Args[1]
	lib, err := rekordbox.ReadPDB(filepath.Join(root, "PIONEER", "rekordbox", "export.pdb"))
	if err != nil {
		lib, err = rekordbox.ReadSQLiteWhole(context.Background(), filepath.Join(root, "PIONEER", "rekordbox", "exportLibrary.db"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "offset-k1:", err)
		os.Exit(1)
	}
	enc := json.NewEncoder(os.Stdout)
	for _, t := range lib.Tracks {
		r := row{ID: t.ID, Path: t.Path, SampleRate: t.SampleRate, Duration: t.Duration, SampleCount: t.SampleCount,
			BPM: t.BPM, Cues: t.Cues, Waves: map[string]string{}, WaveBytes: map[string]uint32{}}
		base := strings.TrimSuffix(t.AnalysisPath, filepath.Ext(t.AnalysisPath))
		for _, ext := range []string{".DAT", ".EXT", ".2EX"} {
			p := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(base+ext, "/")))
			b, err := os.ReadFile(p)
			if err != nil {
				if ext != ".2EX" {
					r.Errors = append(r.Errors, err.Error())
				}
				continue
			}
			if ext == ".DAT" {
				if pv, err := offsetengine.ParsePVBR(b); err == nil {
					r.PVBRTotal = pv.Total
				}
			}
			a, err := rekordbox.ParseAnalysis(b)
			if err != nil {
				r.Errors = append(r.Errors, ext+": "+err.Error())
				continue
			}
			if len(a.Beats) > 0 && len(r.Beats) == 0 {
				for _, bt := range a.Beats {
					r.Beats = append(r.Beats, [3]float64{float64(bt.Number), bt.BPM, float64(bt.TimeMS) + float64(bt.SubUS)/1000})
				}
			}
			if len(a.Cues) > 0 && ext != ".DAT" {
				r.Cues = append(r.Cues, a.Cues...)
			}
			for _, w := range a.Waveforms {
				if w.Tag == "PWV3" || w.Tag == "PWV5" || w.Tag == "PWV7" || w.Tag == "PWAV" {
					r.Waves[w.Tag] = base64.StdEncoding.EncodeToString(w.Data)
					r.WaveBytes[w.Tag] = w.EntryBytes
				}
			}
		}
		_ = enc.Encode(r)
	}
}
