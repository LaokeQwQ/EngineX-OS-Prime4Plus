//go:build ignore

// Sandbox only (clip-recorder.sh), never ships: takes the place of stems-processor and hands Engine the parts of a song that a computer
// separated before (HTDemucs, what EngineX's Stems computer runs), because the host that films is too slow to separate while it films.
//
//	clip-stems stems-processor     CLIP_PARTS=<dir>: vocals.f32 bass.f32 drums.f32 other.f32, float32 stereo at 44.1 kHz; CLIP_PARTS_SHIFT:
//	                               frames that Engine's decoder is ahead of the one the parts were made with; the sound Engine sent is
//	                               kept in <dir>/asked.f32, which tells that number
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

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
	r, w := bufio.NewReader(in), bufio.NewWriterSize(out, 1<<20)
	fmt.Fprint(w, "session=FFFFFFFFFFFFFFFF\n\n")
	w.Flush()
	h, err := header(r)
	if err != nil {
		return nil // Engine only asks whether it is there
	}
	if h["numChannels"] != "2" || !strings.HasPrefix(h["sampleRate"], "44100") {
		return fmt.Errorf("only 2 channels at 44.1 kHz, not %v", h)
	}
	dir := os.Getenv("CLIP_PARTS")
	shift, _ := strconv.ParseInt(os.Getenv("CLIP_PARTS_SHIFT"), 10, 64)
	var parts [4]*os.File
	for p, n := range []string{"vocals", "bass", "drums", "other"} {
		if parts[p], err = os.Open(dir + "/" + n + ".f32"); err != nil {
			return err
		}
	}
	asked, _ := os.Create(dir + "/asked.f32")
	fmt.Fprint(w, "preparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n")
	w.Flush()
	for at := int64(0); ; {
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
		sound := make([]byte, n*8)
		if _, err := io.ReadFull(r, sound); err != nil {
			return err
		}
		if asked != nil {
			asked.Write(sound)
		}
		fmt.Fprintf(w, "returnFrames=%d\n\n", n)
		back := make([]byte, n*32) // channel after channel: part 1 left, part 1 right, part 2 left ...
		for p, f := range parts {
			frames := make([]byte, n*8)
			if from := at + shift; from >= 0 {
				f.ReadAt(frames, from*8)
			}
			for i := 0; i < n; i++ {
				copy(back[(2*p*n+i)*4:], frames[i*8:i*8+4])
				copy(back[((2*p+1)*n+i)*4:], frames[i*8+4:i*8+8])
			}
		}
		w.Write(back)
		if err := w.Flush(); err != nil {
			return err
		}
		at += int64(n)
	}
}

func main() {
	if err := processor(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "clip-stems:", err)
		os.Exit(1)
	}
}
