// Command gomp3raw writes the go-mp3 decode of an MP3 (every frame, no start trim) as mono float32, the raw reference
// offset-library aligns stored waveforms against. Used to verify that go-mp3 trims nothing: its lag against Engine's
// decode must equal Engine's trim in every class.
//
//	gomp3raw in.mp3 out.f32
package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/Cd1s/EngineX-OS/internal/audioheader"
	"github.com/hajimehoshi/go-mp3"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: gomp3raw in.mp3 out.f32")
		os.Exit(2)
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	br := bufio.NewReaderSize(f, 8192)
	if err := audioheader.SkipID3(br); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	d, err := mp3.NewDecoder(br)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	out, err := os.Create(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	w := bufio.NewWriter(out)
	buf := make([]byte, 4096)
	var b [4]byte
	for {
		n, err := io.ReadFull(d, buf)
		for i := 0; i+3 < n; i += 4 {
			l := int16(binary.LittleEndian.Uint16(buf[i:]))
			r := int16(binary.LittleEndian.Uint16(buf[i+2:]))
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(float32((float64(l)+float64(r))/65536)))
			w.Write(b[:])
		}
		if err != nil {
			break
		}
	}
	w.Flush()
	out.Close()
	fmt.Printf("{\"rate\":%d}\n", d.SampleRate())
}
