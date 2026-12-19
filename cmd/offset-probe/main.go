// Command offset-probe prints what pkg/offsetengine reads and decides for audio files, one CSV row per file.
// It reads headers only and writes nothing. Used by the Audio Offset Benchmark and for field reports.
//
//	offset-probe [-list file] [files...]
package main

import (
	"bufio"
	"encoding/csv"
	"flag"
	"fmt"
	"os"
	"strconv"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/offsetengine"
)

func main() {
	list := flag.String("list", "", "file with one path per line")
	flag.Parse()
	paths := flag.Args()
	if *list != "" {
		f, err := os.Open(*list)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if sc.Text() != "" {
				paths = append(paths, sc.Text())
			}
		}
		f.Close()
	}
	w := csv.NewWriter(os.Stdout)
	_ = w.Write([]string{"path", "format", "rate", "class", "tag", "F", "encoder", "family", "D", "delay_field", "tag_crc",
		"crc_protected", "smpb", "elst", "empty_edits", "udta_first", "legacy_start", "legacy_rb", "engine_trim",
		"rekordbox_trim", "resolve_ok", "resolve_delta", "status", "applied", "applied_delta", "error"})
	for _, p := range paths {
		info, err := compat.AudioHeader(p)
		if err != nil {
			_ = w.Write(append([]string{p}, append(make([]string, 24), err.Error())...))
			continue
		}
		f, _ := offsetengine.Probe(p)
		r := offsetengine.Resolve(offsetengine.Rekordbox7, offsetengine.Engine53, f)
		d := offsetengine.RekordboxToEngine(f, info.RekordboxOffset())
		et, rt := offsetengine.TrimOf(offsetengine.Engine53, f), offsetengine.TrimOf(offsetengine.Rekordbox7, f)
		_ = w.Write([]string{p, f.Format, strconv.Itoa(f.SampleRate), f.Class(), f.Tag, strconv.Itoa(f.F), f.Encoder, f.Family,
			strconv.Itoa(f.D), strconv.FormatBool(f.DelayField), f.TagCRC, strconv.FormatBool(f.CRCProtected),
			strconv.Itoa(f.MP4.SMPBPriming), strconv.Itoa(f.MP4.ElstPriming), strconv.Itoa(f.MP4.EmptyEdits),
			strconv.FormatBool(f.MP4.UdtaBeforeTrak), strconv.Itoa(info.StartOffsetSamples), strconv.Itoa(info.RekordboxOffset()),
			et, rt, strconv.FormatBool(r.OK), strconv.Itoa(r.Delta), string(r.Status), d.Applied, strconv.Itoa(d.Delta), ""})
	}
	w.Flush()
}
