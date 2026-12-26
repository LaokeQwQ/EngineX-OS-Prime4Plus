// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loris Linic

package main

// scan: read every analysed track (read-only) and write the song structure for the panel.
// Output: <out>/amstructs-<unix time>.qml, a QtObject whose property t maps
// lower-case file name -> [length, bpm, t0, drop, outro, soundEnd, b1start, b1end, b2start, ...]
// (seconds; t0 = time of beat 0 of the beat grid; drop/outro/breaks on 4-bar steps; -1 = none).

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type trackInfo struct {
	file   string
	length float64
}

func r2(x float64) float64 { return math.Round(x*100) / 100 }

func analyse(g *BeatGrid, o *Overview, length float64) []float64 {
	sr := g.SampleRate
	if sr <= 0 {
		sr = 44100
	}
	grid := g.Grids[1]
	if len(grid) < 2 {
		grid = g.Grids[0]
	}
	if len(grid) < 2 {
		return nil
	}
	a, z := grid[0], grid[len(grid)-1]
	spbBeat := (z.Sample - a.Sample) / float64(z.Beat-a.Beat) / sr // seconds per beat
	if !(spbBeat > 0.2 && spbBeat < 2) {
		return nil
	}
	bpm := 60 / spbBeat
	t0 := a.Sample/sr - float64(a.Beat)*spbBeat // time of beat 0
	if length <= 0 {
		length = g.Samples / sr
	}
	n := o.Bins
	binS := o.SPB / sr
	low := make([]float64, n)
	snd := make([]float64, n)
	for i := 0; i < n; i++ {
		low[i] = float64(o.Data[i*3])
		snd[i] = float64(o.Data[i*3]) + float64(o.Data[i*3+1]) + float64(o.Data[i*3+2])
	}
	win := int(math.Round(2 / binS))
	if win < 1 {
		win = 1
	}
	smooth := func(v []float64) []float64 {
		out := make([]float64, n)
		for i := range v {
			s, k := 0.0, 0
			for j := i - win; j <= i+win; j++ {
				if j >= 0 && j < n {
					s += v[j]
					k++
				}
			}
			out[i] = s / float64(k)
		}
		return out
	}
	sl, ss := smooth(low), smooth(snd)
	pct := func(v []float64, p float64) float64 {
		c := append([]float64(nil), v...)
		sort.Float64s(c)
		return c[int(float64(len(c)-1)*p)]
	}
	ref := pct(sl, 0.9)
	if ref < 2 {
		return []float64{r2(length), r2(bpm), r2(t0), -1, -1, r2(length)}
	}
	on := make([]bool, n)
	st := false
	for i := 0; i < n; i++ {
		q := sl[i] / ref
		if !st && q > 0.55 {
			st = true
		} else if st && q < 0.38 {
			st = false
		}
		on[i] = st
	}
	sec := func(i int) float64 { return float64(i) * binS }
	step := 16 * spbBeat // 4 bars
	snap := func(t float64) float64 { return t0 + math.Round((t-t0)/step)*step }
	first, last := -1, -1
	for i := 0; i < n; i++ {
		if on[i] {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	sndRef := pct(ss, 0.9)
	soundEnd := length
	for i := n - 1; i > last && i >= 0; i-- {
		if ss[i] > sndRef*0.15 {
			break
		}
		soundEnd = sec(i)
	}
	if first < 0 {
		return []float64{r2(length), r2(bpm), r2(t0), -1, -1, r2(soundEnd)}
	}
	drop := snap(sec(first))
	outro := snap(sec(last + 1))
	if soundEnd-outro < 8 {
		outro = -1
	}
	res := []float64{r2(length), r2(bpm), r2(t0), r2(math.Max(0, drop)), r2(outro), r2(soundEnd)}
	bs := -1
	for i := first; i <= last; i++ {
		if !on[i] && bs < 0 {
			bs = i
		}
		if on[i] && bs >= 0 {
			if sec(i)-sec(bs) >= 8 {
				s, e := snap(sec(bs)), snap(sec(i))
				if e > s {
					res = append(res, r2(s), r2(e))
				}
			}
			bs = -1
		}
	}
	return res
}

func scan(out string, dirs []string) error {
	t0 := time.Now()
	all := map[string][]float64{}
	seen := 0
	for _, dir := range dirs {
		db, err := OpenDB(filepath.Join(dir, "m.db"))
		if err != nil {
			fmt.Println(dir, err)
			continue
		}
		tabs, _ := db.Tables()
		roots := map[string]int{}
		for _, t := range tabs {
			roots[t.Name] = t.Root
		}
		uuid := ""
		if r, ok := roots["Information"]; ok {
			db.Scan(r, func(row *Row) bool { v, _ := row.Col(1); uuid = str(v); return false })
		}
		tracks := map[int64]trackInfo{}
		if r, ok := roots["Track"]; ok {
			db.Scan(r, func(row *Row) bool {
				f, _ := row.Col(6)
				l, _ := row.Col(2)
				ti := trackInfo{}
				ti.file, _ = f.(string)
				if v, ok := l.(int64); ok {
					ti.length = float64(v)
				}
				if ti.file != "" {
					tracks[row.RowID] = ti
				}
				return true
			})
		}
		if r, ok := roots["PerformanceData"]; ok {
			err := db.Scan(r, func(row *Row) bool {
				ti, ok := tracks[row.RowID]
				if !ok || row.ColLen(3) < 20 {
					return true
				}
				bd, err := row.Col(3)
				if err != nil {
					return true
				}
				b, _ := bd.([]byte)
				rawB, err := qUncompress(b)
				if err != nil {
					return true
				}
				g, err := parseBeatData(rawB)
				if err != nil {
					return true
				}
				var ovRaw []byte
				if row.ColLen(2) > 8 {
					if ov, err := row.Col(2); err == nil {
						if b2, ok := ov.([]byte); ok {
							ovRaw, _ = qUncompress(b2)
						}
					}
				}
				if len(ovRaw) < 27 && uuid != "" {
					if b3, err := os.ReadFile(filepath.Join(dir, "OverviewData", uuid, fmt.Sprintf("%d.rgb", row.RowID))); err == nil {
						ovRaw, _ = qUncompress(b3)
					}
				}
				o, err := parseOverview(ovRaw)
				if err != nil {
					return true
				}
				if res := analyse(g, o, ti.length); res != nil {
					all[strings.ToLower(ti.file)] = res
					seen++
				}
				return true
			})
			if err != nil {
				fmt.Println(dir, "scan error:", err)
			}
		}
		db.Close()
	}
	js, err := json.Marshal(all)
	if err != nil {
		return err
	}
	stamp := time.Now().Unix()
	name := filepath.Join(out, fmt.Sprintf("amstructs-%d.qml", stamp))
	body := "import QtQuick 2.0\nQtObject {\n    property int count: " + fmt.Sprint(seen) + "\n    property var t: (" + string(js) + ")\n}\n"
	if err := os.WriteFile(name+".tmp", []byte(body), 0644); err != nil {
		return err
	}
	if err := os.Rename(name+".tmp", name); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(out, "amstructs-*.qml"))
	for _, f := range old {
		if f != name {
			os.Remove(f)
		}
	}
	fmt.Printf("scan: %d tracks with structure, %s, %.1f s\n", seen, filepath.Base(name), time.Since(t0).Seconds())
	return nil
}
