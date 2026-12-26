// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loris Linic

package main

// amdb: small read-only reader of an Engine library (Database2 folder).
// Usage: amdb probe "<.../Engine Library/Database2>"            what is in the library, for looking at
//        amdb scan <out folder> "<.../Database2>" [more ...]    track structures for the panel (see scan.go)
// It opens m.db read-only, takes no locks and never writes to the library.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func qUncompress(b []byte) ([]byte, error) {
	if len(b) < 5 {
		return nil, errors.New("short")
	}
	n := binary.BigEndian.Uint32(b[:4])
	if n > 64<<20 {
		return nil, errors.New("too big")
	}
	z, err := zlib.NewReader(bytes.NewReader(b[4:]))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	return io.ReadAll(io.LimitReader(z, int64(n)+1))
}

type Marker struct {
	Sample float64
	Beat   int64
	Count  uint32
}

type BeatGrid struct {
	SampleRate float64
	Samples    float64
	Grids      [2][]Marker
}

func parseBeatData(raw []byte) (*BeatGrid, error) {
	if len(raw) < 17 {
		return nil, errors.New("short beatData")
	}
	g := &BeatGrid{
		SampleRate: math.Float64frombits(binary.BigEndian.Uint64(raw[0:8])),
		Samples:    math.Float64frombits(binary.BigEndian.Uint64(raw[8:16])),
	}
	off := 17
	for i := 0; i < 2; i++ {
		if len(raw)-off < 8 {
			break
		}
		n := int(binary.BigEndian.Uint64(raw[off : off+8]))
		off += 8
		if n < 0 || n > 65536 || off+n*24 > len(raw) {
			return g, errors.New("bad marker count")
		}
		for k := 0; k < n; k++ {
			m := raw[off+k*24:]
			g.Grids[i] = append(g.Grids[i], Marker{
				Sample: math.Float64frombits(binary.LittleEndian.Uint64(m[0:8])),
				Beat:   int64(binary.LittleEndian.Uint64(m[8:16])),
				Count:  binary.LittleEndian.Uint32(m[16:20]),
			})
		}
		off += n * 24
	}
	return g, nil
}

type Overview struct {
	Bins int
	SPB  float64 // samples per bin
	Data []byte  // 3 bytes per bin: low, mid, high
}

func parseOverview(raw []byte) (*Overview, error) {
	if len(raw) < 27 {
		return nil, errors.New("short overview")
	}
	bins := binary.BigEndian.Uint64(raw[0:8])
	if bins == 0 || bins > 1<<20 || uint64(len(raw)) < 24+3*bins {
		return nil, fmt.Errorf("bad overview header bins=%d len=%d", bins, len(raw))
	}
	return &Overview{
		Bins: int(bins),
		SPB:  math.Float64frombits(binary.BigEndian.Uint64(raw[16:24])),
		Data: raw[24 : 24+3*bins],
	}, nil
}

// band summary: n columns, each 0-9, of band b (0 low, 1 mid, 2 high)
func bandRow(o *Overview, b, n int) string {
	var sb strings.Builder
	mx := 1
	for i := 0; i < o.Bins; i++ {
		if v := int(o.Data[i*3+b]); v > mx {
			mx = v
		}
	}
	for c := 0; c < n; c++ {
		a, e := c*o.Bins/n, (c+1)*o.Bins/n
		s, k := 0, 0
		for i := a; i < e; i++ {
			s += int(o.Data[i*3+b])
			k++
		}
		if k == 0 {
			k = 1
		}
		sb.WriteByte(byte('0' + (s/k)*9/mx))
	}
	return sb.String()
}

func mmss(s float64) string {
	if s < 0 {
		return "-" + mmss(-s)
	}
	return fmt.Sprintf("%d:%02d", int(s)/60, int(s)%60)
}

func str(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case string:
		return x
	case []byte:
		return fmt.Sprintf("<blob %d>", len(x))
	default:
		return fmt.Sprint(x)
	}
}

func probe(dir string) {
	t0 := time.Now()
	mdb := filepath.Join(dir, "m.db")
	fmt.Println("== amdb probe", mdb)
	db, err := OpenDB(mdb)
	if err != nil {
		fmt.Println("open failed:", err)
		return
	}
	defer db.Close()
	fmt.Printf("page size %d, pages %d\n", db.pageSize, db.nPages)
	tabs, err := db.Tables()
	if err != nil {
		fmt.Println("schema read failed:", err)
	}
	roots := map[string]int{}
	var names []string
	for _, t := range tabs {
		roots[t.Name] = t.Root
		names = append(names, t.Name)
	}
	sort.Strings(names)
	fmt.Println("tables:", strings.Join(names, " "))
	for _, t := range tabs {
		if t.Name == "PerformanceData" || t.Name == "Information" {
			s := strings.Join(strings.Fields(t.SQL), " ")
			if len(s) > 300 {
				s = s[:300]
			}
			fmt.Println("schema", t.Name+":", s)
		}
	}
	// Information: uuid (OverviewData folder name)
	uuid := ""
	if r, ok := roots["Information"]; ok {
		db.Scan(r, func(row *Row) bool {
			v, _ := row.Col(1)
			uuid = str(v)
			return false
		})
		fmt.Println("database uuid:", uuid)
	}
	// Tracks
	nTracks, nAnalyzed := 0, 0
	titles := map[int64]string{}
	lengths := map[int64]float64{}
	if r, ok := roots["Track"]; ok {
		err := db.Scan(r, func(row *Row) bool {
			nTracks++
			an, _ := row.Col(25)
			if v, ok := an.(int64); ok && v == 1 {
				nAnalyzed++
			}
			if len(titles) < 400 {
				ti, _ := row.Col(11)
				ar, _ := row.Col(12)
				titles[row.RowID] = str(ar) + " - " + str(ti)
				l, _ := row.Col(2)
				if v, ok := l.(int64); ok {
					lengths[row.RowID] = float64(v)
				}
			}
			return true
		})
		if err != nil {
			fmt.Println("Track scan error:", err)
		}
		fmt.Printf("tracks: %d, analyzed: %d (%.1f s)\n", nTracks, nAnalyzed, time.Since(t0).Seconds())
	}
	// PerformanceData: first 3 rows with a beat grid
	shown := 0
	if r, ok := roots["PerformanceData"]; ok {
		nPerf := 0
		err := db.Scan(r, func(row *Row) bool {
			nPerf++
			if shown >= 3 || row.ColLen(3) < 20 {
				return true
			}
			shown++
			id := row.RowID
			fmt.Printf("== track %d: %s (length %s)\n", id, titles[id], mmss(lengths[id]))
			fmt.Printf("blob sizes: trackData %d, overview %d, beatData %d, quickCues %d\n", row.ColLen(1), row.ColLen(2), row.ColLen(3), row.ColLen(4))
			bd, _ := row.Col(3)
			if b, ok := bd.([]byte); ok {
				raw, err := qUncompress(b)
				if err != nil {
					fmt.Println("beatData:", err)
				} else if g, err := parseBeatData(raw); err != nil {
					fmt.Println("beatData parse:", err)
				} else {
					fmt.Printf("beatData: rate %.0f, length %s\n", g.SampleRate, mmss(g.Samples/g.SampleRate))
					for gi, ms := range g.Grids {
						var parts []string
						for k, m := range ms {
							if k >= 4 {
								parts = append(parts, "…")
								break
							}
							parts = append(parts, fmt.Sprintf("beat %d @ %.3fs (+%d)", m.Beat, m.Sample/g.SampleRate, m.Count))
						}
						if len(ms) >= 2 {
							a, z := ms[0], ms[len(ms)-1]
							bpm := 60 * g.SampleRate * float64(z.Beat-a.Beat) / (z.Sample - a.Sample)
							parts = append(parts, fmt.Sprintf("= %.2f BPM", bpm))
						}
						fmt.Printf("grid %d (%d markers): %s\n", gi, len(ms), strings.Join(parts, ", "))
					}
				}
			}
			ov, _ := row.Col(2)
			var ovRaw []byte
			src := "blob"
			if b, ok := ov.([]byte); ok && len(b) > 8 {
				ovRaw, _ = qUncompress(b)
			}
			if len(ovRaw) < 27 && uuid != "" {
				ovRaw = nil
				f := filepath.Join(dir, "OverviewData", uuid, fmt.Sprintf("%d.rgb", id))
				if b, err := os.ReadFile(f); err == nil {
					ovRaw, _ = qUncompress(b)
					src = "file " + filepath.Base(f)
				} else {
					fmt.Println("overview file:", err)
				}
			}
			if ovRaw != nil {
				if o, err := parseOverview(ovRaw); err != nil {
					fmt.Println("overview:", err)
				} else {
					sec := o.SPB * float64(o.Bins) / 44100
					fmt.Printf("overview (%s): %d bins, %.0f samples/bin (%.2f s/bin at 44.1k, total %s)\n", src, o.Bins, o.SPB, o.SPB/44100, mmss(sec))
					fmt.Println("LOW  " + bandRow(o, 0, 80))
					fmt.Println("MID  " + bandRow(o, 1, 80))
					fmt.Println("HIGH " + bandRow(o, 2, 80))
				}
			}
			return true
		})
		if err != nil {
			fmt.Println("PerformanceData scan error:", err)
		}
		fmt.Printf("performance rows: %d\n", nPerf)
	} else {
		fmt.Println("no PerformanceData table")
	}
	fmt.Printf("done in %.1f s\n", time.Since(t0).Seconds())
}

func main() {
	if len(os.Args) >= 3 && os.Args[1] == "probe" {
		for _, d := range os.Args[2:] {
			probe(d)
		}
		return
	}
	if len(os.Args) >= 4 && os.Args[1] == "scan" {
		if err := scan(os.Args[2], os.Args[3:]); err != nil {
			fmt.Println("scan failed:", err)
			os.Exit(1)
		}
		return
	}
	fmt.Fprintln(os.Stderr, "usage: amdb probe <Database2 dir>... | amdb scan <out dir> <Database2 dir>...")
	os.Exit(2)
}
