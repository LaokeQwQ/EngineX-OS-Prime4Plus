//go:build ignore

// Sandbox only (stem-fx-sandbox.sh), never shipped: a test track made of four known parts, and a stand-in for Engine's Stems processor that
// answers with exactly those parts, so what a deck plays can be told apart by its frequencies.
//
//	stem-fx-parts wav <file> <seconds>    writes the track (48 kHz, stereo, 16 bit)
//	stem-fx-parts other <file> <seconds>  writes another one, a 300 Hz tone
//	stem-fx-parts renderer <address>      a LAN renderer for Live Stems (internal/stems/live_backend.go): vocal, bass and drums of the track
//	stem-fx-parts stems-processor ...     answers Engine's Stems child protocol (internal/stems/local.go) with the parts
//
// One beat is 22704 frames (126.85 BPM). Vocal: 1400 Hz, the first 60 % of each beat, the right side at half level. Bass: 100 Hz.
// Drums: a 5 kHz burst on the beat. Melody: 523 Hz.
package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
)

const (
	rate = 48000
	beat = 22704
)

func osc(hz float64, t int) float64 {
	return math.Sin(2 * math.Pi * math.Mod(hz*float64(t)/rate, 1))
}

// part returns one sample of part p (0 vocal, 1 bass, 2 drums, 3 melody), left and right.
func part(p, t int) (float64, float64) {
	at := t % beat
	switch p {
	case 0:
		const on, edge = beat * 6 / 10, 480
		if at >= on {
			return 0, 0
		}
		g := 1.0
		if at < edge {
			g = 0.5 - 0.5*math.Cos(math.Pi*float64(at)/edge)
		} else if at > on-edge {
			g = 0.5 - 0.5*math.Cos(math.Pi*float64(on-at)/edge)
		}
		v := 0.20 * g * osc(1400, t)
		return v, v / 2
	case 1:
		v := 0.12 * osc(100, t)
		return v, v
	case 2:
		v := 0.25 * math.Exp(-float64(at)/960) * osc(5000, at)
		return v, v
	}
	v := 0.12 * osc(523, t)
	return v, v
}

func wav(path string, seconds int, sound func(t int) (float64, float64)) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	n := seconds * rate * 4
	w.WriteString("RIFF")
	binary.Write(w, binary.LittleEndian, uint32(36+n))
	w.WriteString("WAVEfmt ")
	binary.Write(w, binary.LittleEndian, []uint32{16, 1 | 2<<16, rate, rate * 4, 4 | 16<<16})
	w.WriteString("data")
	binary.Write(w, binary.LittleEndian, uint32(n))
	for t := 0; t < seconds*rate; t++ {
		l, r := sound(t)
		binary.Write(w, binary.LittleEndian, []int16{int16(math.Round(l * 32767)), int16(math.Round(r * 32767))})
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return f.Close()
}

// all four parts together
func mix(t int) (l, r float64) {
	for p := 0; p < 4; p++ {
		a, b := part(p, t)
		l, r = l+a, r+b
	}
	return l, r
}

// another track, with nothing of the first one in it
func other(t int) (float64, float64) {
	v := 0.2 * osc(300, t)
	return v, v
}

func header(r *bufio.Reader) (map[string]string, error) {
	f := map[string]string{}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return f, err
		}
		if line = strings.TrimRight(line, "\r\n"); line == "" {
			if len(f) == 0 {
				continue
			}
			return f, nil
		}
		k, v, _ := strings.Cut(line, "=")
		f[k] = v
	}
}

func processor(in io.Reader, out io.Writer) error {
	r, w := bufio.NewReader(in), bufio.NewWriter(out)
	fmt.Fprint(w, "session=FFFFFFFFFFFFFFFF\n\n")
	w.Flush()
	h, err := header(r)
	if err != nil {
		return nil // Engine only asks whether it is there
	}
	ch, _ := strconv.Atoi(h["numChannels"])
	hz, _ := strconv.ParseFloat(h["sampleRate"], 64)
	if ch != 2 || hz <= 0 {
		return fmt.Errorf("only tracks with 2 channels, not %v", h)
	}
	_, err = os.Stat("/mnt/ex/split")
	split := err == nil // any song: every part is a quarter of the sound itself, so that all of them together are the song
	fmt.Fprint(w, "preparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n")
	w.Flush()
	at := 0
	for {
		h, err := header(r)
		if err != nil {
			return err
		}
		if h["action"] == "done" {
			fmt.Fprint(w, "returnFrames=0\n\n")
			return w.Flush()
		}
		n, err := strconv.Atoi(h["numSamples"])
		if err != nil || n < 0 {
			return fmt.Errorf("numSamples %q", h["numSamples"])
		}
		heard := make([]byte, n*ch*4)
		if _, err := io.ReadFull(r, heard); err != nil {
			return err
		}
		fmt.Fprintf(w, "returnFrames=%d\n\n", n)
		buf := make([]byte, n*8*4)
		for p := 0; p < 4; p++ {
			for i := 0; i < n; i++ {
				a, b := part(p, at+i)
				if split {
					a = float64(math.Float32frombits(binary.LittleEndian.Uint32(heard[i*4:]))) / 4
					b = float64(math.Float32frombits(binary.LittleEndian.Uint32(heard[(n+i)*4:]))) / 4
				}
				binary.LittleEndian.PutUint32(buf[(2*p*n+i)*4:], math.Float32bits(float32(a)))
				binary.LittleEndian.PutUint32(buf[((2*p+1)*n+i)*4:], math.Float32bits(float32(b)))
			}
		}
		w.Write(buf)
		if err := w.Flush(); err != nil {
			return err
		}
		at += n
	}
}

// segment answers one Live Stems request (LiveSegmentRequest) with the first three parts, as a neural renderer does; the melody is what is left.
func segment(w http.ResponseWriter, r *http.Request) {
	const parts = 3
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	le := binary.LittleEndian
	if err != nil || len(b) < 56 || string(b[:4]) != "EXLS" || le.Uint32(b[32:]) != rate || le.Uint16(b[36:]) != 2 {
		http.Error(w, "only the test track", http.StatusBadRequest)
		return
	}
	start, core := int(le.Uint64(b[16:])), int(le.Uint32(b[48:]))
	out := make([]byte, 40+core*2*parts*2)
	copy(out, "EXLR")
	le.PutUint16(out[4:], 1)
	copy(out[8:24], b[8:24]) // generation and first frame
	le.PutUint32(out[24:], uint32(core))
	le.PutUint32(out[28:], rate)
	le.PutUint16(out[32:], 2)
	out[34] = parts
	le.PutUint32(out[36:], uint32(len(out)-40))
	for p := 0; p < parts; p++ {
		for i := 0; i < core; i++ {
			l, r := part(p, start+i)
			at := 40 + (p*core+i)*4
			le.PutUint16(out[at:], uint16(int16(math.Round(l*32767))))
			le.PutUint16(out[at+2:], uint16(int16(math.Round(r*32767))))
		}
	}
	w.Write(out)
	fmt.Printf("segment %d + %d\n", start, core)
}

func renderer(address string) error {
	http.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"ok":true,"protocol":"engine-5.0.4","backend":"htdemucs","realtime":true,"realtime_protocol":1}`)
	})
	http.HandleFunc("POST /v1/stems/segment", segment)
	return http.ListenAndServe(address, nil)
}

func main() {
	var err error
	switch {
	case len(os.Args) == 4 && (os.Args[1] == "wav" || os.Args[1] == "other"):
		sound := mix
		if os.Args[1] == "other" {
			sound = other
		}
		var s int
		if s, err = strconv.Atoi(os.Args[3]); err == nil {
			err = wav(os.Args[2], s, sound)
		}
	case len(os.Args) == 3 && os.Args[1] == "renderer":
		err = renderer(os.Args[2])
	case len(os.Args) > 1 && os.Args[1] == "stems-processor":
		err = processor(os.Stdin, os.Stdout)
	default:
		err = fmt.Errorf("usage: stem-fx-parts wav|other <file> <seconds> | renderer <address> | stems-processor")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "stem-fx-parts:", err)
		os.Exit(1)
	}
}
