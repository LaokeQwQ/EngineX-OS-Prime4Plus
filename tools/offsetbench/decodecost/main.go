// Command decodecost measures what decoding the first N seconds of an MP3 with the pure-Go decoder EngineX already
// ships (go-mp3) costs on the deck's CPU: the price of on-deck waveform evidence for the offset engine.
//
//	decodecost -s 20 files...
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/audioheader"
	"github.com/hajimehoshi/go-mp3"
)

func main() {
	secs := flag.Float64("s", 20, "seconds to decode")
	flag.Parse()
	var total time.Duration
	var audio float64
	for _, p := range flag.Args() {
		f, err := os.Open(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		start := time.Now()
		br := bufio.NewReaderSize(f, 8192)
		if err := audioheader.SkipID3(br); err != nil {
			f.Close()
			continue
		}
		d, err := mp3.NewDecoder(br)
		if err != nil {
			f.Close()
			continue
		}
		want := int64(*secs * float64(d.SampleRate()) * 4)
		n, _ := io.CopyN(io.Discard, d, want)
		el := time.Since(start)
		f.Close()
		total += el
		audio += float64(n) / 4 / float64(d.SampleRate())
	}
	fmt.Printf("files=%d audio=%.1fs cpu_wall=%.3fs realtime_factor=%.1fx per_file_ms=%.1f\n", len(flag.Args()), audio,
		total.Seconds(), audio/total.Seconds(), total.Seconds()*1000/float64(max(1, len(flag.Args()))))
}
