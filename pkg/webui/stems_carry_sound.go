package webui

// Whether the copy with Stems is the sound the DJ prepared on, and on which samples (#470).

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
)

// stemsSound says where the copy's sound lies: sample p of the prepared song is sample p+shift of the copy, which has samples of them.
type stemsSound struct {
	shift, samples int64
	how            string
}

var (
	errStemsSoundDiffers = errors.New("the sound of the copy is not that of the streamed song")
	errStemsListen       = errors.New("only listening to both can tell") // stems_carry_ear.go does that
)

// stemsFiles are those of streams that can be the file the row was analysed from: of the size Engine recorded, when it did.
func stemsFiles(source perfRow, streams []string) (files []string) {
	size := source.bytes.Int64
	for _, p := range streams {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || size > 0 && st.Size() != size || size <= 0 && strings.HasSuffix(p, ".temp") {
			continue
		}
		files = append(files, p)
	}
	return files
}

var compareStemsAudio = deemixclient.SameAudio

// stemsSameSound compares the copy with the song as it was prepared. source holds the length Engine counted for it and the size of the file
// it analysed; files (stemsFiles) may be that one. A file of that size is it: with the audio of the copy, or else compared with the copy
// sample by sample. Without one, only the very same length says that it is the same sound. ear paces and pauses the decoding; without one
// nothing is decoded, and where that takes decoding the answer is errStemsListen.
func stemsSameSound(ctx context.Context, source perfRow, copies []perfRow, copyPath string, files []string, ear analyzer.Ticker) (stemsSound, error) {
	var none stemsSound
	rate, prepared, ok := trackLength(source.track)
	if !ok {
		return none, errors.New("the prepared row has no length")
	}
	// The copy's length: as Engine counted it, else as a lossless file says it, else decoded.
	var length int64
	counted := false
	for _, c := range copies {
		if r, n, ok := trackLength(c.track); ok {
			if r != rate {
				return none, fmt.Errorf("the copy has %g Hz, the streamed song %g Hz", r, rate)
			}
			length, counted = n, true
		}
	}
	if length == 0 {
		if r, n, ok := losslessLength(copyPath); ok {
			if float64(r) != rate {
				return none, fmt.Errorf("the copy has %d Hz, the streamed song %g Hz", r, rate)
			}
			length, counted = n, true
		}
	}
	// Only what a comparison reads is kept of either file: two whole songs are a great deal of a unit's memory.
	maxLag := int(stemsCarryMaxShift * rate)
	ofStream, ofCopy := comparedStretches(int(prepared), maxLag)
	var song decodedSong
	heard := false
	hearCopy := func() error {
		if heard {
			return nil
		}
		if ear == nil {
			return errStemsListen
		}
		var err error
		if song, err = decodeSong(ctx, copyPath, ear, ofCopy); err != nil {
			return fmt.Errorf("the copy could not be read: %w", err)
		}
		if float64(song.rate) != rate {
			return fmt.Errorf("the copy has %d Hz, the streamed song %g Hz", song.rate, rate)
		}
		heard = true
		return nil
	}
	near := func(a, b int64) bool { return max(a, b)-min(a, b) <= stemsCarrySlack }
	size := source.bytes.Int64
	// The downloaded file and its copy are often hard links. Check every
	// candidate before queuing any read behind another song.
	if copyInfo, err := os.Stat(copyPath); err == nil {
		for _, p := range files {
			st, err := os.Stat(p)
			if err == nil && os.SameFile(copyInfo, st) && (size > 0 || length == prepared) {
				if !counted {
					length = prepared
				}
				return stemsSound{samples: length, how: "the same file as the stream"}, nil
			}
		}
	}
	var others []string
	for _, p := range files {
		if ear == nil { // even identical tagged files can take seconds to read
			return none, errStemsListen
		}
		if same, err := compareStemsAudio(copyPath, p); err != nil || !same {
			others = append(others, p)
			continue
		}
		if size > 0 { // the very file the DJ prepared on
			if !counted {
				length = prepared
			}
			return stemsSound{samples: length, how: "the same file as the stream"}, nil
		}
		// The row does not say which file it was: the lengths have to agree.
		if length == 0 {
			if err := hearCopy(); err != nil {
				return none, err
			}
			length = song.length()
		}
		if near(length, prepared) && (!counted || length == prepared) {
			return stemsSound{samples: prepared, how: "the same file as the stream"}, nil
		}
	}
	differs := false
	for _, p := range others {
		if ear == nil {
			return none, errStemsListen
		}
		stream, err := decodeSong(ctx, p, ear, ofStream)
		if err != nil || float64(stream.rate) != rate || size <= 0 && !near(stream.length(), prepared) {
			if ctx.Err() != nil {
				return none, ctx.Err()
			}
			continue // another deck's song, or a format nothing here reads
		}
		if err := hearCopy(); err != nil {
			return none, err
		}
		lag, ok := soundLag(ear, stream, song, int(prepared), maxLag)
		if err := ctx.Err(); err != nil {
			return none, err
		}
		if !ok {
			differs = true // another song of the very same size: the next one
			continue
		}
		if !stream.exact || !song.exact {
			return none, errors.New("where Engine starts this kind of file is not known to the sample")
		}
		if !counted {
			length = song.length()
		}
		return stemsSound{shift: int64(lag) + song.start - stream.start, samples: length, how: "compared with the stream"}, nil
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if differs {
		return none, errStemsSoundDiffers
	}
	if length == 0 {
		if err := hearCopy(); err != nil {
			return none, err
		}
		length = song.length()
	}
	if length != prepared {
		return none, fmt.Errorf("the lengths differ (the streamed song %d samples, the copy %d) and the stream is not at hand", prepared, length)
	}
	return stemsSound{samples: length, how: "the same length to the sample"}, nil
}

// decodedSong is what was kept of a file's mono sound, its length, and where Engine starts it: Engine's sample = decoded sample + start.
type decodedSong struct {
	parts []stretch // as asked for, in that order
	total int64     // the decoded samples of the whole file
	rate  int
	start int64
	exact bool // start is known to the sample
}

// stretch is a run of samples that starts at sample from of its file.
type stretch struct {
	from int
	s    []float32
}

func (d decodedSong) length() int64 { return d.total + d.start }

// stemsLongest ends the reading of a file that is no song.
const stemsLongest = 3 * 60 * 60 * 192000

var decodeSong = func(ctx context.Context, path string, ticker analyzer.Ticker, keep [][2]int) (song decodedSong, err error) {
	defer func() {
		if p := recover(); p != nil {
			song, err = decodedSong{}, fmt.Errorf("malformed audio: %v", p)
		}
	}()
	timeline, timelineErr := analyzer.ProbeTimeline(path)
	stream, err := analyzer.OpenStreamWithTimeline(path, timeline, ticker)
	if err != nil {
		return song, err
	}
	defer func() {
		if cerr := stream.Close(); err == nil && cerr != nil { // a helper that fails part-way says so here
			song, err = decodedSong{}, cerr
		}
	}()
	meta := stream.Meta()
	song = decodedSong{rate: meta.SampleRate, exact: true, parts: make([]stretch, len(keep))}
	switch meta.Decoder {
	case "avdec", "ffmpeg": // libav's start is not always Engine's
		song.start, song.exact = timeline.FFmpegToEngineSamples, timelineErr == nil && timeline.Exact
	case "mp3":
		song.exact = false
	}
	for i, k := range keep {
		song.parts[i] = stretch{from: max(k[0], 0), s: make([]float32, 0, max(k[1]-max(k[0], 0), 0))}
	}
	buf := make([]float32, 16384)
	for {
		if err := ctx.Err(); err != nil {
			return song, err
		}
		if ticker != nil {
			if err := ticker.Tick(); err != nil {
				return song, err
			}
		}
		n, readErr := stream.ReadMono(buf)
		at := int(song.total)
		for i, k := range keep {
			if from, to := max(k[0], at), min(k[1], at+n); from < to {
				song.parts[i].s = append(song.parts[i].s, buf[from-at:to-at]...)
			}
		}
		song.total += int64(n)
		switch {
		case errors.Is(readErr, io.EOF):
			return song, nil
		case readErr != nil:
			return song, readErr
		case song.total > stemsLongest:
			return song, errors.New("the file does not end")
		}
	}
}

// losslessLength reads the rate and the number of samples a FLAC or WAV file says it has, without decoding it.
func losslessLength(path string) (rate int, samples int64, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	head := make([]byte, 42)
	if _, err := io.ReadFull(f, head); err != nil {
		return 0, 0, false
	}
	if bytes.Equal(head[:4], []byte("fLaC")) && head[4]&0x7f == 0 { // STREAMINFO is the first block
		v := binary.BigEndian.Uint64(head[18:26])
		rate, samples = int(v>>44), int64(v&(1<<36-1))
		return rate, samples, rate > 0 && samples > 0
	}
	if !bytes.Equal(head[:4], []byte("RIFF")) || !bytes.Equal(head[8:12], []byte("WAVE")) {
		return 0, 0, false
	}
	block := int64(0)
	for at := int64(12); at < 1<<20; {
		var chunk [24]byte
		if n, err := f.ReadAt(chunk[:], at); n < 8 || err != nil && n < 24 && string(chunk[:4]) == "fmt " {
			break
		}
		size := int64(binary.LittleEndian.Uint32(chunk[4:]))
		switch string(chunk[:4]) {
		case "fmt ":
			rate, block = int(binary.LittleEndian.Uint32(chunk[12:])), int64(binary.LittleEndian.Uint16(chunk[20:]))
		case "data":
			if block > 0 && rate > 0 {
				return rate, size / block, size >= block
			}
			return 0, 0, false
		}
		at += 8 + size + size&1
	}
	return 0, 0, false
}

const (
	stemsCarryMaxShift = 3.0     // seconds either way: a cut at the start, or an encoder's lead-in
	lagWindow          = 1 << 17 // samples compared at each place
	lagStep            = 16      // of the first, coarse search
	lagAlike           = 0.9     // how alike the two must be where they are compared
	lagClear           = 0.004   // and by how much more than at any other place
)

var lagParts = [3]float64{0.12, 0.45, 0.78} // the places of a song that are compared

// comparedAt gives, for a song of n samples, how many samples are compared at each place, and the places.
func comparedAt(n int) (window int, places [3]int) {
	for i, part := range lagParts {
		places[i] = int(part * float64(n))
	}
	return min(lagWindow, n/4), places
}

// comparedStretches are the parts of the two files that soundLag reads: of the first the window around each place (where the loudest is
// looked for), of the second that and maxLag either way.
func comparedStretches(n, maxLag int) (first, second [][2]int) {
	window, places := comparedAt(n)
	for _, at := range places {
		first = append(first, [2]int{at - window, at + window*3/2})
		second = append(second, [2]int{at - window - maxLag, at + window*3/2 + maxLag})
	}
	return first, second
}

// soundLag is the lag of b against a, b[i+lag] being the sound of a[i]: the same at three places of the song of n samples, or ok is false.
// a and b hold comparedStretches(n, maxLag).
func soundLag(ear analyzer.Ticker, a, b decodedSong, n, maxLag int) (lag int, ok bool) {
	window, places := comparedAt(n)
	if window < 1<<13 || len(a.parts) != len(places) || len(b.parts) != len(places) {
		return 0, false
	}
	found := 0
	for i, place := range places {
		at := loudest(a.parts[i], place, window)
		if at < 0 {
			continue // silence there
		}
		x := a.parts[i].s[at-a.parts[i].from:][:window]
		l, ok := lagAt(ear, x, b.parts[i], at, maxLag)
		if !ok || found > 0 && l != lag {
			return 0, false
		}
		lag, found = l, found+1
	}
	return lag, found >= 2
}

// loudest is where the loudest window near at starts, -1 when all of it is silent.
func loudest(a stretch, at, window int) int {
	best, bestEnergy := -1, 1e-4*float64(window)/64
	for _, start := range []int{at - window, at - window/2, at, at + window/2} {
		if start < a.from || start+window > a.from+len(a.s) {
			continue
		}
		e := 0.0
		for i := start - a.from; i < start-a.from+window; i += 16 {
			e += float64(a.s[i]) * float64(a.s[i])
		}
		if e > bestEnergy {
			best, bestEnergy = start, e
		}
	}
	return best
}

// lagAt finds the piece x of one file, which starts at its sample at, in the stretch b of the other, at most maxLag samples from there.
func lagAt(ear analyzer.Ticker, x []float32, b stretch, at, maxLag int) (int, bool) {
	coarseX := thinned(x, lagStep)
	from, to := max(at-maxLag, b.from), min(at+maxLag+len(x), b.from+len(b.s))
	if to-from < len(x) {
		return 0, false
	}
	coarseB := thinned(b.s[from-b.from:to-b.from], lagStep)
	scores := make([]float64, max(len(coarseB)-len(coarseX)+1, 0))
	best := -1
	for i := range scores {
		if i%64 == 0 && ear.Tick() != nil {
			return 0, false
		}
		scores[i] = correlation(coarseX, coarseB[i:i+len(coarseX)])
		if best < 0 || scores[i] > scores[best] {
			best = i
		}
	}
	if best < 0 {
		return 0, false
	}
	// Full rate around the coarse place.
	lag, top := 0, -2.0
	for l := from + best*lagStep - at - 2*lagStep; l <= from+best*lagStep-at+2*lagStep; l++ {
		if i := at + l - b.from; i >= 0 && i+len(x) <= len(b.s) {
			if c := correlation(x, b.s[i:i+len(x)]); c > top {
				lag, top = l, c
			}
		}
	}
	if top < lagAlike {
		return 0, false
	}
	// A song that repeats is alike at more than one place: then no place is the answer.
	for i, c := range scores {
		if (i < best-4 || i > best+4) && c > scores[best]-lagClear {
			return 0, false
		}
	}
	return lag, true
}

// thinned is every step samples as one, their mean.
func thinned(a []float32, step int) []float32 {
	out := make([]float32, len(a)/step)
	for i := range out {
		var sum float32
		for _, v := range a[i*step : (i+1)*step] {
			sum += v
		}
		out[i] = sum / float32(step)
	}
	return out
}

// correlation is the normalised correlation of two pieces of one length.
func correlation(x, y []float32) float64 {
	var xy, xx, yy float64
	for i, v := range x {
		w := y[i]
		xy += float64(v) * float64(w)
		xx += float64(v) * float64(v)
		yy += float64(w) * float64(w)
	}
	if xx == 0 || yy == 0 {
		return 0
	}
	return xy / math.Sqrt(xx*yy)
}
