// Package enginedb writes the measured Engine OS 5.0.4 Database2 layout.
package enginedb

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

var big = binary.BigEndian
var little = binary.LittleEndian

func QCompress(raw []byte) ([]byte, error) {
	var out bytes.Buffer
	_ = binary.Write(&out, big, uint32(len(raw)))
	// Keep compressors across GC cycles: under -race, sync.Pool drops ~1 MiB
	// deflate tables on every GC and triggers repeated large allocations (#301).
	var w *zlib.Writer
	select {
	case w = <-zlibWriters:
		w.Reset(&out)
	default:
		w = zlib.NewWriter(&out)
	}
	defer func() {
		w.Reset(io.Discard)
		select {
		case zlibWriters <- w:
		default:
		}
	}()
	if _, e := w.Write(raw); e != nil {
		return nil, e
	}
	if e := w.Close(); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}

var zlibWriters = make(chan *zlib.Writer, 16)

// QUncompress is bounded and rejects both trailing compressed data and incorrect lengths.
func QUncompress(blob []byte, limit int) ([]byte, error) {
	if limit < 0 {
		return nil, fmt.Errorf("qCompress: negative size limit")
	}
	if len(blob) < 4 {
		return nil, fmt.Errorf("qCompress: missing length")
	}
	n := uint64(big.Uint32(blob))
	if n > uint64(limit) {
		return nil, fmt.Errorf("qCompress: size limit")
	}
	r := bytes.NewReader(blob[4:])
	z, e := zlib.NewReader(r)
	if e != nil {
		return nil, e
	}
	raw, e := io.ReadAll(io.LimitReader(z, int64(n)+1))
	ce := z.Close()
	if e != nil {
		return nil, e
	}
	if ce != nil {
		return nil, ce
	}
	if uint64(len(raw)) != n || r.Len() != 0 {
		return nil, fmt.Errorf("qCompress: length/trailing data mismatch")
	}
	return raw, nil
}

type Performance struct {
	TrackData, Overview, Beats, QuickCues, Loops []byte
	ActiveLoops                                  uint32
	Complete                                     bool
	// Digest is WrittenDigest of Beats, QuickCues and Loops when the builder has it already.
	Digest []byte
}

func put(b *bytes.Buffer, order binary.ByteOrder, v any) { _ = binary.Write(b, order, v) }

// Engine stores labels with an 8-bit UTF-8 byte length. Edits and imports
// must truncate at the same complete character, not just the same byte.
func cueLabelText(s string) string {
	if len(s) > 255 {
		s = s[:255]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

func label(b *bytes.Buffer, s string) {
	s = cueLabelText(s)
	b.WriteByte(byte(len(s)))
	b.WriteString(s)
}

func sourceBeatMS(b rekordbox.Beat) float64 {
	return float64(b.TimeMS) + float64(b.SubUS)/1000
}

// PQTZ alone rounds/truncates times to whole milliseconds. Keep the legacy
// de-jittering for a genuinely straight grid but do not average out a hand
// edit (even if every BPM label is identical).
func beatPositionsWithOffset(beats []rekordbox.Beat, sampleRate, offsetSamples float64) []float64 {
	if len(beats) < 2 || !(beats[0].BPM > 0) || !finiteFloat(beats[0].BPM) {
		return exactBeatPositions(beats, sampleRate, offsetSamples)
	}
	first := float64(beats[0].TimeMS)
	step := 60000 / beats[0].BPM
	span := float64(len(beats) - 1)
	last := float64(beats[len(beats)-1].TimeMS)
	if math.Abs(first+step*span-last) > 1 {
		step = (last - first) / span
	}
	for i, b := range beats {
		if b.SubUS != 0 || b.BPM != beats[0].BPM ||
			math.Abs(first+float64(i)*step-float64(b.TimeMS)) > 1 {
			return exactBeatPositions(beats, sampleRate, offsetSamples)
		}
	}
	positions := make([]float64, len(beats))
	for i := range positions {
		positions[i] = (first+float64(i)*step)*sampleRate/1000 - offsetSamples
	}
	return positions
}

func exactBeatPositions(beats []rekordbox.Beat, sampleRate, offsetSamples float64) []float64 {
	positions := make([]float64, len(beats))
	for i, b := range beats {
		positions[i] = sourceBeatMS(b)*sampleRate/1000 - offsetSamples
	}
	return positions
}

type beatRun struct {
	a, z int
	b, c float64
}

// chebLine returns the exact minimax (L_infinity) line c+(i-a)*b over y[a:z],
// together with its maximum absolute residual, in O(z-a) time using the upper
// and lower convex hulls of the x-sorted points (i-a, y[i]).
func chebLine(y []float64, a, z int) (b, c, dev float64) {
	return chebLineScratch(y, a, z, nil, nil)
}

func chebLineScratch(y []float64, a, z int, lower, upper []int) (b, c, dev float64) {
	m := z - a
	switch m {
	case 0:
		return 0, y[a], 0
	case 1:
		return y[a+1] - y[a], y[a], 0
	case 2:
		b = 0.5 * (y[a+2] - y[a])
		v0 := 0.0
		v1 := (y[a+1] - y[a]) - b
		mn, mx := v0, v1
		if mn > mx {
			mn, mx = mx, mn
		}
		return b, y[a] + 0.5*(mn+mx), 0.5 * (mx - mn)
	}
	// Detrend by the endpoint chord y[a] + (i-a)*baseSlope so all hull coordinates
	// stay O(jitter) and avoid float64 cancellation on long/high-sample-rate tracks.
	y0 := y[a]
	baseSlope := (y[z] - y0) / float64(m)
	dy := func(i int) float64 {
		return (y[i] - y0) - float64(i-a)*baseSlope
	}
	lower = lower[:0]
	upper = upper[:0]
	for i := a; i <= z; i++ {
		yi := dy(i)
		for len(lower) >= 2 {
			p, q := lower[len(lower)-2], lower[len(lower)-1]
			yp, yq := dy(p), dy(q)
			if float64(q-p)*(yi-yp)-(yq-yp)*float64(i-p) <= 0 {
				lower = lower[:len(lower)-1]
			} else {
				break
			}
		}
		lower = append(lower, i)
		for len(upper) >= 2 {
			p, q := upper[len(upper)-2], upper[len(upper)-1]
			yp, yq := dy(p), dy(q)
			if float64(q-p)*(yi-yp)-(yq-yp)*float64(i-p) >= 0 {
				upper = upper[:len(upper)-1]
			} else {
				break
			}
		}
		upper = append(upper, i)
	}
	// Sweep candidate slope adjustments in ascending order: lower hull edges
	// forward and upper hull edges backward both have monotonically increasing slopes.
	iL, iU := 0, len(upper)-1
	bestSpan := math.Inf(1)
	bestDB := 0.0
	for iL < len(lower)-1 || iU > 0 {
		sL := math.Inf(1)
		if iL < len(lower)-1 {
			sL = (dy(lower[iL+1]) - dy(lower[iL])) / float64(lower[iL+1]-lower[iL])
		}
		sU := math.Inf(1)
		if iU > 0 {
			sU = (dy(upper[iU]) - dy(upper[iU-1])) / float64(upper[iU]-upper[iU-1])
		}
		slope := sL
		if sU < slope {
			slope = sU
		}
		ui, li := upper[iU], lower[iL]
		sp := (dy(ui) - float64(ui-a)*slope) - (dy(li) - float64(li-a)*slope)
		if sp < bestSpan {
			bestSpan = sp
			bestDB = slope
		}
		if sL <= sU {
			iL++
		}
		if sU <= sL {
			iU--
		}
	}
	mn, mx := math.Inf(1), math.Inf(-1)
	for i := a; i <= z; i++ {
		v := dy(i) - float64(i-a)*bestDB
		if v < mn {
			mn = v
		}
		if v > mx {
			mx = v
		}
	}
	return baseSlope + bestDB, y0 + 0.5*(mn+mx), 0.5 * (mx - mn)
}

// pqt2StraightRuns greedily partitions a fine-resolution grid into the
// longest Chebyshev straight runs accepted by tol samples. It uses a galloping
// probe (step = 2, 4, 8, ...) from each run start so short jittered runs stay
// near-linear instead of degrading to O(n^2) bisection from len(y)-1.
func pqt2StraightRuns(y []float64, tol float64) []beatRun {
	if len(y) < 2 {
		return nil
	}
	last := len(y) - 1
	runs := make([]beatRun, 0, len(y)/2)
	lower := make([]int, 0, len(y))
	upper := make([]int, 0, len(y))
	for a := 0; a < last; {
		z := a + 1
		if z < last {
			hi := last
			for step := 2; ; step *= 2 {
				p := a + step
				if p > last {
					p = last
				}
				_, _, dev := chebLineScratch(y, a, p, lower, upper)
				if dev <= tol {
					z = p
					if p == last {
						hi = last - 1
						break
					}
				} else {
					hi = p - 1
					break
				}
			}
			lo := z + 1
			for lo <= hi {
				mid := lo + (hi-lo)/2
				_, _, dev := chebLineScratch(y, a, mid, lower, upper)
				if dev <= tol {
					z = mid
					lo = mid + 1
				} else {
					hi = mid - 1
				}
			}
		}
		b, c, _ := chebLineScratch(y, a, z, lower, upper)
		runs = append(runs, beatRun{a: a, z: z, b: b, c: c})
		a = z
	}
	return runs
}

// pqt2InterpError returns the worst-case absolute deviation (in samples) between
// positions and the piecewise-linear beat positions Engine reconstructs from
// the emitted run boundary markers. Adjacent runs can differ in opposite
// directions at their shared boundary by up to 2*tol, so a tighter pass at
// tol/3 guarantees the shipped interpolated grid stays strictly within tol.
func pqt2InterpError(positions []float64, runs []beatRun) float64 {
	if len(runs) == 0 {
		return 0
	}
	var maxErr float64
	for k, r := range runs {
		startPos := r.c
		var endPos float64
		if k+1 < len(runs) {
			endPos = runs[k+1].c
		} else {
			endPos = r.c + float64(r.z-r.a)*r.b
		}
		span := float64(r.z - r.a)
		for i := r.a; i < r.z; i++ {
			interp := startPos + float64(i-r.a)*(endPos-startPos)/span
			if d := math.Abs(interp - positions[i]); d > maxErr {
				maxErr = d
			}
		}
	}
	last := runs[len(runs)-1]
	lastPos := last.c + float64(last.z-last.a)*last.b
	if d := math.Abs(lastPos - positions[last.z]); d > maxErr {
		maxErr = d
	}
	return maxErr
}

func pqt2FourFour(beats []rekordbox.Beat) bool {
	haveNumbers := false
	for _, b := range beats {
		if b.Number != 0 {
			haveNumbers = true
			break
		}
	}
	if !haveNumbers {
		return true
	}
	for i, b := range beats {
		if b.Number < 1 || b.Number > 4 || i > 0 && b.Number != beats[i-1].Number%4+1 {
			return false
		}
	}
	return true
}

func variableTempoLabels(beats []rekordbox.Beat) bool {
	if len(beats) < 2 {
		return false
	}
	first := beats[0].BPM
	for _, b := range beats[1:] {
		if b.BPM != first {
			return true
		}
	}
	return false
}

// dynamicTempoNeedsFit distinguishes rekordbox's rounded dynamic lattice from
// an already smooth hand/continuous grid. The latter is covered by #343's
// source-fidelity contract and should retain its exact anchors.
func dynamicTempoNeedsFit(beats []rekordbox.Beat, timesMS []float64) bool {
	if len(beats) < 8 || len(timesMS) != len(beats) {
		return true
	}
	noisy := 0
	valid := 0
	for i := 1; i < len(beats); i++ {
		dt := timesMS[i] - timesMS[i-1]
		if dt <= 0 {
			continue
		}
		valid++
		observed := 60000 / dt
		if math.Abs(observed-beats[i].BPM) > 0.25 {
			noisy++
		}
	}
	if valid == 0 {
		return true
	}
	return noisy*8 >= valid
}

// dynamicBeatRuns ports the bounded global fit used for rekordbox dynamic grids.
// Each segment is at most 64 beats, has a Huber timing cost (10 ms scale), and
// may move its shared endpoints by a 4 ms lattice in [-20,20] ms. A 30 ms hard
// cap keeps every reconstructed beat close to rekordbox while the boundary cost
// prefers bar starts. Each segment is anchored at its source endpoints, so
// adjacent segments are continuous without carrying a separate offset state.
func dynamicBeatRuns(timesMS []float64, beats []rekordbox.Beat, sampleRate, offsetSamples float64) []beatRun {
	const (
		maxLen = 64
		capMS  = 30.0
		sigma  = 10.0
	)
	n := len(timesMS)
	if n < 2 {
		return nil
	}

	type predecessor struct {
		length int
	}
	best := make([]float64, n)
	back := make([]predecessor, n)
	for i := range best {
		best[i] = math.Inf(1)
	}
	best[0] = 0

	for end := 1; end < n; end++ {
		for length := 1; length <= min(maxLen, end); length++ {
			start := end - length
			invLength := 1.0 / float64(length)
			span := timesMS[end] - timesMS[start]
			step := span * invLength
			cost := 0.0
			valid := true
			for i := 1; i <= length; i++ {
				err := timesMS[start] + float64(i)*step - timesMS[start+i]
				if math.Abs(err) > capMS {
					valid = false
					break
				}
				a := math.Abs(err)
				if a <= sigma {
					cost += (err / sigma) * (err / sigma)
				} else {
					cost += (2*sigma*a - sigma*sigma) / (sigma * sigma)
				}
			}
			if !valid {
				continue
			}
			boundaryCost := 0.0
			if end != n-1 && beats[end].Number > 0 && beats[end].Number != 1 {
				boundaryCost = 4
			}
			segmentCost := 6.0
			if short := 16.0/float64(length) - 1; short > 0 {
				segmentCost += 4 * short
			}
			value := best[start] + cost + segmentCost + boundaryCost
			if value < best[end] {
				best[end] = value
				back[end] = predecessor{length: length}
			}
		}
	}

	end := n - 1
	if math.IsInf(best[end], 1) {
		return nil
	}
	runs := make([]beatRun, 0, n/maxLen+2)
	for end > 0 {
		p := back[end]
		if p.length < 1 || p.length > end {
			return nil
		}
		start := end - p.length
		startPos := timesMS[start] * sampleRate / 1000
		endPos := timesMS[end] * sampleRate / 1000
		runs = append(runs, beatRun{
			a: start,
			z: end,
			b: (endPos - startPos) / float64(p.length),
			c: startPos - offsetSamples,
		})
		end = start
	}
	slices.Reverse(runs)
	return runs
}

// Engine 5.3.0 trackData (68 bytes): sample rate, sample count, key, then the
// low/mid/high waveform peaks (0..1) and the same three for stems. Engine reads
// the peaks as floats and ignores an all-zero triple; its analyser sets them and
// emits ITrackData::waveformPeakChanged. 5.0.4 rows end after the first triple.
// Engine-analysed tracks on a real drive had median peaks 0.68/0.40/0.18, and a
// peak of 0.0066/0.0035/0.0016 per unit of their own overview's band maximum.
var (
	defaultPeaks        = [3]float64{0.68, 0.40, 0.18}
	peakPerOverviewByte = [3]float64{0.0066, 0.0035, 0.0016}
)

// TrackDataPeaks returns raw trackData in Engine 5.3.0's 68-byte form. A 5.0.4
// row (44 bytes), or one whose peaks are zero (Engine ignores those), gets
// peaks from the band maxima of its raw overview (>q q d, 3-byte entries, 3-byte max).
func TrackDataPeaks(track, overview []byte) []byte {
	if len(track) < 20 {
		return track
	}
	out := make([]byte, 68)
	copy(out, track)
	if len(track) >= 44 && binary.BigEndian.Uint64(out[20:])|binary.BigEndian.Uint64(out[28:])|binary.BigEndian.Uint64(out[36:]) != 0 {
		return out
	}
	peaks := defaultPeaks
	if len(overview) >= 27 {
		var top [3]byte
		for i := 24; i+3 <= len(overview)-3; i += 3 {
			for c := range top {
				top[c] = max(top[c], overview[i+c])
			}
		}
		for c := range peaks {
			if top[c] > 0 {
				peaks[c] = min(1, float64(top[c])*peakPerOverviewByte[c])
			}
		}
	}
	for c, v := range peaks {
		binary.BigEndian.PutUint64(out[20+8*c:], math.Float64bits(v))
	}
	return out
}

// OverviewMaxima returns raw overviewWaveFormData with its 3-byte band-maxima
// trailer populated if the trailer was zero and the waveform has non-zero bins.
func OverviewMaxima(raw []byte) []byte {
	if len(raw) < 27 || len(raw)%3 != 0 {
		return raw
	}
	top := raw[len(raw)-3:]
	if top[0]|top[1]|top[2] != 0 {
		return raw
	}
	var maxima [3]byte
	for i, v := range raw[24 : len(raw)-3] {
		maxima[i%3] = max(maxima[i%3], v)
	}
	if maxima[0]|maxima[1]|maxima[2] == 0 {
		return raw
	}
	out := make([]byte, len(raw))
	copy(out, raw)
	copy(out[len(out)-3:], maxima[:])
	return out
}

func EncodePerformance(t rekordbox.Track, a *rekordbox.Analysis) (Performance, error) {
	return encodePerformance(t, a, false, true)
}

// EncodePerformanceOnDemand emits the source beat positions without the Rules 9
// reconversion. It is used by direct-read/UI paths, where the request may be
// waiting for this one track. Rules 9 fitting belongs to the background bridge
// import, which publishes the converted library before the deck reads it.
func EncodePerformanceOnDemand(t rekordbox.Track, a *rekordbox.Analysis) (Performance, error) {
	return encodePerformance(t, a, false, false)
}

func encodeCuesOnly(t rekordbox.Track, cues []rekordbox.Cue) (Performance, error) {
	return encodePerformance(t, &rekordbox.Analysis{Cues: cues}, true, true)
}

func encodePerformance(t rekordbox.Track, a *rekordbox.Analysis, cuesOnly, reconvertGrid bool) (Performance, error) {
	if a == nil {
		a = &rekordbox.Analysis{}
	}
	if t.StartOffsetSamples < 0 {
		return Performance{}, fmt.Errorf("invalid negative start offset %d", t.StartOffsetSamples)
	}
	sr := t.SampleRate
	if sr == 0 {
		if t.StartOffsetSamples != 0 {
			return Performance{}, fmt.Errorf("missing sample rate for track %d with %d-sample start offset", t.ID, t.StartOffsetSamples)
		}
		log.Printf("rb-bridge: track %d (%s): missing sample rate, falling back to 44100 Hz", t.ID, t.Path)
		sr = 44100
	}
	if sr < 1 || sr > 768000 || t.Duration < 0 || math.IsNaN(t.Duration) || math.IsInf(t.Duration, 0) {
		return Performance{}, fmt.Errorf("invalid track duration/sample rate")
	}
	dur := t.Duration
	if dur > maxTrackDurationSeconds {
		dur = maxTrackDurationSeconds
	}
	maxSamples := uint64(sr) * uint64(maxTrackDurationSeconds)
	offset := float64(t.StartOffsetSamples)
	sampleCount := t.SampleCount
	if sampleCount > maxSamples {
		sampleCount = maxSamples
	}
	if sampleCount == 0 && dur > 0 {
		est := math.Round(dur * float64(sr))
		if !math.IsNaN(est) && !math.IsInf(est, 0) && est > 0 {
			if est >= float64(maxSamples) {
				sampleCount = maxSamples
			} else {
				sampleCount = uint64(est)
			}
		}
	}
	if sampleCount == 0 {
		// Short exports may omit duration/sample count but still contain analysis.
		sampleCount = 1024
		if len(a.Beats) > 0 {
			if last := sourceBeatMS(a.Beats[len(a.Beats)-1])*float64(sr)/1000 - offset; last >= 0 {
				sampleCount = max(sampleCount, uint64(last)+1)
			}
		}
		for _, w := range a.Waveforms {
			if w.EntryBytes > 0 {
				sampleCount = max(sampleCount, uint64(len(w.Data))/uint64(w.EntryBytes))
			}
		}
	}
	sampleCount = min(sampleCount, maxSamples)
	samples := float64(sampleCount)
	p := Performance{}
	var e error
	// Keep PQT2 sub-millisecond positions on the upstream path. The PRIME
	// import path also handles incomplete grids found in djay exports.
	lateCue, duplicateTime := false, false
	for i := 1; i < len(a.Beats); i++ {
		if sourceBeatMS(a.Beats[i]) == sourceBeatMS(a.Beats[i-1]) {
			duplicateTime = true
			break
		}
	}
	if len(a.Beats) > 0 {
		last := sourceBeatMS(a.Beats[len(a.Beats)-1])
		for _, cue := range a.Cues {
			if float64(cue.TimeMS) > last+2000 {
				lateCue = true
				break
			}
		}
	}
	if !cuesOnly && len(a.BeatSubUS) == 0 && (len(a.Beats) == 0 && len(a.Cues) > 0 || len(a.Beats) > 0 && (a.Beats[0].Number == 0 || duplicateTime || lateCue || len(a.Beats) == 1 && len(a.Cues) > 0)) {
		positions, firstBeat := prepareBeatGrid(t, a, sr, samples, offset, cuesOnly)
		if len(positions) >= 2 {
			// Engine beatData natively supports negative pre-zero sample_position anchors
			// (see stock samples and ParseDisplayPerformance), keeping bar-1 BPM exact.
			var b bytes.Buffer
			put(&b, big, float64(sr))
			put(&b, big, samples)
			b.WriteByte(1)
			for grid := 0; grid < 2; grid++ {
				put(&b, big, uint64(len(positions)))
				for i, pos := range positions {
					put(&b, little, pos)
					put(&b, little, int64(i)+firstBeat-1)
					next := uint32(1)
					if i == len(positions)-1 {
						next = 0
					}
					put(&b, little, next)
					put(&b, little, uint32(0))
				}
			}
			b.WriteByte(0)
			p.Beats, e = QCompress(b.Bytes())
			if e != nil {
				return p, e
			}
		}
	} else if len(a.Beats) == 1 {
		p.Beats, e = encodeSingleBeatGrid(a.Beats[0], t.BPM, sr, samples, offset)
		if e != nil {
			return p, e
		}
	} else if len(a.Beats) > 1 {
		// Engine beatData natively supports negative pre-zero sample_position anchors
		// (see stock samples and ParseDisplayPerformance), keeping bar-1 BPM exact.
		var positions []float64
		if !reconvertGrid || len(a.BeatSubUS) == len(a.Beats) {
			// ParseAnalysis/Merge attached the matching PQT2 residuals to Beats.
			// A residual of zero is just as authoritative as a nonzero one.
			positions = exactBeatPositions(a.Beats, float64(sr), offset)
		} else {
			positions = beatPositionsWithOffset(a.Beats, float64(sr), offset)
		}
		for i, b := range a.Beats {
			if b.SubUS > 999 || i > 0 && (sourceBeatMS(b) <= sourceBeatMS(a.Beats[i-1]) || positions[i] <= positions[i-1]) {
				return p, fmt.Errorf("invalid or non-increasing beatgrid")
			}
		}
		type marker struct {
			position float64
			beat     int64
			next     uint32
		}
		markers := make([]marker, 0, len(positions))
		hasPQT2 := len(a.BeatSubUS) == len(a.Beats)
		var runs []beatRun
		if reconvertGrid && hasPQT2 && pqt2FourFour(a.Beats) {
			timesMS := make([]float64, len(a.Beats))
			for i, b := range a.Beats {
				timesMS[i] = sourceBeatMS(b)
			}
			if a.PQT2Variable || variableTempoLabels(a.Beats) {
				if dynamicTempoNeedsFit(a.Beats, timesMS) {
					runs = dynamicBeatRuns(timesMS, a.Beats, float64(sr), offset)
				}
				// A variable grid whose interval labels already agree with its
				// positions is hand-authored or otherwise smooth. Keep every
				// source beat exact; do not apply even the 100 µs lattice fit.
			} else {
				tolSamples := 100e-6 * float64(sr)
				runs = pqt2StraightRuns(positions, tolSamples)
				if len(runs) > 1 && pqt2InterpError(positions, runs) > tolSamples {
					runs = pqt2StraightRuns(positions, tolSamples/3)
				}
			}
		} else if reconvertGrid && !hasPQT2 && pqt2FourFour(a.Beats) && !variableTempoLabels(a.Beats) {
			// PQTZ stores whole milliseconds. E21's 606-grid scan found the
			// constant class within a 0.6 ms floor; retain edits and real tempo
			// changes by collapsing only when the complete grid is one run.
			tolSamples := 600e-6 * float64(sr)
			candidate := pqt2StraightRuns(positions, tolSamples)
			if len(candidate) == 1 && pqt2InterpError(positions, candidate) <= tolSamples {
				runs = candidate
			}
		}
		if len(runs) > 0 {
			firstBeat := int64(a.Beats[0].Number) - 1
			for _, r := range runs {
				markers = append(markers, marker{
					position: r.c,
					beat:     int64(r.a) + firstBeat,
					next:     uint32(r.z - r.a),
				})
			}
			last := runs[len(runs)-1]
			markers = append(markers, marker{
				position: last.c + float64(last.z-last.a)*last.b,
				beat:     int64(last.z) + firstBeat,
				next:     0,
			})
		} else {
			markers = make([]marker, len(positions))
			for i, position := range positions {
				next := uint32(1)
				if i == len(positions)-1 {
					next = 0
				}
				markers[i] = marker{position: position, beat: int64(i) + int64(a.Beats[0].Number) - 1, next: next}
			}
		}
		var b bytes.Buffer
		put(&b, big, float64(sr))
		put(&b, big, samples)
		b.WriteByte(1)
		for grid := 0; grid < 2; grid++ {
			put(&b, big, uint64(len(markers)))
			for _, m := range markers {
				put(&b, little, m.position)
				put(&b, little, m.beat)
				put(&b, little, m.next)
				put(&b, little, uint32(0))
			}
		}
		b.WriteByte(0)
		p.Beats, e = QCompress(b.Bytes())
		if e != nil {
			return p, e
		}
	}
	var wave *rekordbox.Waveform
	var top [3]byte // the whole track's peak per band
	priority := map[string]int{"PWAV": 1, "PWV2": 1, "PWV3": 2, "PWV4": 3, "PWV5": 4, "PWV7": 5}
	for i := range a.Waveforms {
		w := &a.Waveforms[i]
		if len(w.Data) > 0 && (wave == nil || priority[w.Tag] > priority[wave.Tag]) {
			wave = w
		}
	}
	if wave != nil {
		if wave.EntryBytes == 0 || uint64(wave.EntryBytes) > uint64(len(wave.Data)) || uint64(len(wave.Data))%uint64(wave.EntryBytes) != 0 {
			return p, fmt.Errorf("invalid waveform entries")
		}
		var b bytes.Buffer
		const bins = 1024
		put(&b, big, uint64(bins))
		put(&b, big, uint64(bins))
		put(&b, big, samples/bins)
		n := uint64(len(wave.Data)) / uint64(wave.EntryBytes)
		// Preserve peaks when downsampling. PWV5 uses 5-bit height and 3-bit RGB.
		for i := 0; i < bins; i++ {
			lo, hi := uint64(i)*n/bins, uint64(i+1)*n/bins
			if hi <= lo {
				hi = lo + 1
			}
			var peak [3]byte
			for j := lo; j < hi && j < n; j++ {
				v := WaveRGB(*wave, int(j))
				for c := 0; c < 3; c++ {
					peak[c] = max(peak[c], v[c])
					top[c] = max(top[c], v[c])
				}
			}
			b.Write(peak[:])
		}
		// Engine scales each band by this band-maximum trailer; with zeros it draws
		// the bytes unscaled, a third of the height of a track it analysed itself.
		b.Write(top[:])
		p.Overview, e = QCompress(b.Bytes())
		if e != nil {
			return p, e
		}
	}
	if !cuesOnly {
		peaks := defaultPeaks
		if wave != nil && wave.Tag == "PWV7" { // PWV7 bytes share Engine's overview scale
			for c := range peaks {
				if top[c] > 0 {
					peaks[c] = min(1, float64(top[c])*peakPerOverviewByte[c])
				}
			}
		}
		var track bytes.Buffer
		put(&track, big, float64(sr))
		put(&track, big, sampleCount)
		key := uint32(0)
		if k, ok := EngineKey(t.Key).(int); ok {
			key = uint32(k)
		}
		put(&track, big, key)
		put(&track, big, peaks)
		put(&track, big, [3]float64{}) // stem peaks: Engine keeps its own while these are zero
		p.TrackData, e = QCompress(track.Bytes())
		if e != nil {
			return p, e
		}
	}
	var hot [8]*rekordbox.Cue
	var memory []rekordbox.Cue
	var memoryLoops []rekordbox.Cue
	for i := range a.Cues {
		c := &a.Cues[i]
		if c.HotCue > 8 {
			return p, fmt.Errorf("unsupported hot cue slot %d", c.HotCue)
		}
		if c.Loop && c.EndMS <= c.TimeMS {
			// Keep the cue without reserving or activating a zero-length
			// loop slot. The source analysis may be shared by other readers.
			cue := *c
			cue.Loop, cue.Active = false, false
			c = &cue
		}
		if c.HotCue > 0 {
			hot[c.HotCue-1] = c
		} else {
			memory = append(memory, *c)
			if c.Loop {
				memoryLoops = append(memoryLoops, *c)
			}
		}
	}
	// Rekordbox stores memory cues in creation order; the earliest is the main cue.
	byTime := func(a, b rekordbox.Cue) int { return cmp.Compare(a.TimeMS, b.TimeMS) }
	slices.SortStableFunc(memory, byTime)
	slices.SortStableFunc(memoryLoops, byTime)
	var q bytes.Buffer
	put(&q, big, uint64(8))
	writeCue := func(c *rekordbox.Cue) {
		if c == nil {
			label(&q, "")
			put(&q, big, float64(-1))
			q.Write([]byte{0, 0, 0, 0})
			return
		}
		label(&q, c.Name)
		put(&q, big, clampCueSample(c.TimeMS, sr, offset, samples))
		color := cueColor(*c)
		q.Write(color[:])
	}
	for _, c := range hot {
		writeCue(c)
	}
	main := float64(-1)
	var mainAdjusted byte
	if len(memory) > 0 {
		main = clampCueSample(memory[0].TimeMS, sr, offset, samples)
		mainAdjusted = 1
	}
	put(&q, big, main)
	q.WriteByte(mainAdjusted)
	put(&q, big, main)
	p.QuickCues, e = QCompress(q.Bytes())
	if e != nil {
		return p, e
	}
	var loops bytes.Buffer
	loops.WriteByte(8)
	loops.Write(make([]byte, 7))
	writeLoop := func(c *rekordbox.Cue) {
		if c == nil || !c.Loop {
			label(&loops, "")
			put(&loops, little, float64(-1))
			put(&loops, little, float64(-1))
			loops.Write(make([]byte, 6))
			return
		}
		label(&loops, c.Name)
		start := clampCueSample(c.TimeMS, sr, offset, samples)
		end := max(0, float64(c.EndMS)*float64(sr)/1000-offset)
		if c.EndMS > c.TimeMS && end <= start {
			end = min(samples, start+max(1, float64(c.EndMS-c.TimeMS)*float64(sr)/1000))
		}
		put(&loops, little, start)
		put(&loops, little, end)
		loops.Write([]byte{1, 1})
		color := cueColor(*c)
		loops.Write(color[:])
	}
	// Memory loops fill unused loop slots, never the independent Hot Cue slots.
	loopSlots := hot
	for _, c := range memoryLoops {
		for i, existing := range loopSlots {
			if existing == nil || !existing.Loop {
				copy := c
				loopSlots[i] = &copy
				break
			}
		}
	}
	for i, c := range loopSlots {
		writeLoop(c)
		if c != nil && c.Loop && c.Active {
			p.ActiveLoops |= 1 << uint(i)
		}
	}
	p.Loops = loops.Bytes()
	p.Complete = len(p.Beats) > 0 && wave != nil
	return p, nil
}

// encodeSingleBeatGrid expands a single beatgrid anchor into a constant-BPM 2-marker
// Engine beatData blob anchored at b0 while preserving downbeat phase. When neither
// b0.BPM nor trackBPM yields a valid tempo, it returns nil so the track remains
// unanalyzed rather than emitting a 1-marker grid that breaks Quantize.
func encodeSingleBeatGrid(b0 rekordbox.Beat, trackBPM float64, sr int, samples, offset float64) ([]byte, error) {
	if b0.SubUS > 999 {
		return nil, fmt.Errorf("invalid or non-increasing beatgrid")
	}
	bpm := b0.BPM
	if !finiteFloat(bpm) || bpm < 1.0 || bpm >= 499.5 {
		bpm = trackBPM
	}
	if !finiteFloat(bpm) || bpm < 1.0 || bpm >= 499.5 {
		return nil, nil
	}
	spb := 60.0 / bpm * float64(sr)
	anchor := sourceBeatMS(b0)*float64(sr)/1000 - offset
	beatIdx := int64(0)
	if b0.Number > 0 {
		beatIdx = int64(b0.Number) - 1
	}
	var nBack int64
	if anchor > 0 {
		nBack = int64(math.Ceil(anchor / spb))
	}
	startPos := anchor - float64(nBack)*spb
	startBeat := beatIdx - nBack
	spanBeats := int64(math.Ceil(max(0, samples-startPos) / spb))
	if spanBeats < 1 {
		spanBeats = 1
	}
	endBeat := startBeat + spanBeats
	endPos := startPos + float64(spanBeats)*spb
	if spanBeats >= 65536 || spanBeats > math.MaxUint32 ||
		startBeat < -1000000 || endBeat > 1000000 ||
		math.Abs(startPos) > 1e12 || math.Abs(endPos) > 1e12 || !(endPos > startPos) {
		return nil, nil
	}
	var b bytes.Buffer
	put(&b, big, float64(sr))
	put(&b, big, samples)
	b.WriteByte(1)
	for grid := 0; grid < 2; grid++ {
		put(&b, big, uint64(2))
		put(&b, little, startPos)
		put(&b, little, startBeat)
		put(&b, little, uint32(spanBeats))
		put(&b, little, uint32(0))
		put(&b, little, endPos)
		put(&b, little, endBeat)
		put(&b, little, uint32(0))
		put(&b, little, uint32(0))
	}
	b.WriteByte(0)
	return QCompress(b.Bytes())
}

// Older PCOB entries have implicit Pioneer pad colors, not transparent pads.
// Explicit PCP2 RGB (including opaque black) takes precedence over the palette.
func cueColor(c rekordbox.Cue) [4]byte {
	if c.Color != [4]byte{} {
		return [4]byte{255, c.Color[1], c.Color[2], c.Color[3]}
	}
	palette := [9][4]byte{{}, {255, 255, 0, 127}, {255, 255, 0, 0}, {255, 255, 127, 0}, {255, 255, 255, 0}, {255, 0, 255, 0}, {255, 0, 255, 255}, {255, 0, 0, 255}, {255, 127, 0, 255}}
	if c.ColorID > 0 && int(c.ColorID) < len(palette) {
		return palette[c.ColorID]
	}
	if c.Loop {
		return [4]byte{255, 255, 127, 0}
	}
	return [4]byte{255, 0, 255, 0}
}

// WaveRGB is entry i of a rekordbox waveform as Engine's low, mid, high. PWV7 holds its
// bytes in that order (TestPWV7BandsAreLowMidHighOnRekordboxDemoTracks), not the mid,
// high, low of Deep Symmetry's ANLZ documentation.
func WaveRGB(w rekordbox.Waveform, i int) [3]byte {
	offset := uint64(i) * uint64(w.EntryBytes)
	if i < 0 || w.EntryBytes == 0 || offset >= uint64(len(w.Data)) || uint64(w.EntryBytes) > uint64(len(w.Data))-offset {
		return [3]byte{}
	}
	p := w.Data[int(offset):]
	switch w.Tag {
	case "PWV7", "PWV6":
		if w.EntryBytes >= 3 {
			return [3]byte{p[0], p[1], p[2]}
		}
	case "PWV5":
		if w.EntryBytes >= 2 {
			v := big.Uint16(p)
			height := float64((v>>2)&31) / 31
			return [3]byte{byte(float64((v>>13)&7) * 255 / 7 * height), byte(float64((v>>10)&7) * 255 / 7 * height), byte(float64((v>>7)&7) * 255 / 7 * height)}
		}
	case "PWV4":
		if w.EntryBytes >= 6 {
			return [3]byte{p[3], p[4], p[5]}
		}
	}
	v := byte(int(p[0]&31) * 255 / 31)
	return [3]byte{v, v, v}
}

const maxTrackDurationSeconds = 86400.0

func validGridBPM(bpm float64) bool {
	return !math.IsNaN(bpm) && !math.IsInf(bpm, 0) && bpm >= 20 && bpm < 499.5
}

func beatTimeMS(b rekordbox.Beat) float64 {
	ms := float64(b.TimeMS)
	if b.SubUS > 0 && b.SubUS < 1000 {
		ms += float64(b.SubUS) / 1000.0
	}
	return ms
}

func prepareBeatGrid(t rekordbox.Track, a *rekordbox.Analysis, sr int, samples, offset float64, cuesOnly bool) ([]float64, int64) {
	srF := float64(sr)
	if len(a.Beats) > 0 {
		clean := make([]rekordbox.Beat, 0, len(a.Beats))
		for i, beat := range a.Beats {
			if math.IsNaN(beat.BPM) || math.IsInf(beat.BPM, 0) || beat.BPM < 0 {
				beat.BPM = 0
			}
			if i == 0 {
				clean = append(clean, beat)
				continue
			}
			if beatTimeMS(beat) <= beatTimeMS(clean[len(clean)-1]) {
				continue // skip duplicate/backtracking timestamps instead of degrading the track
			}
			clean = append(clean, beat)
		}
		rawPos := beatPositionsWithOffset(clean, srF, offset)
		positions := make([]float64, 0, len(clean))
		kept := make([]rekordbox.Beat, 0, len(clean))
		for i, pos := range rawPos {
			if math.IsNaN(pos) || math.IsInf(pos, 0) {
				pos = beatTimeMS(clean[i])*srF/1000 - offset
			}
			if math.IsNaN(pos) || math.IsInf(pos, 0) {
				continue
			}
			if len(positions) > 0 && pos <= positions[len(positions)-1] {
				exact := beatTimeMS(clean[i])*srF/1000 - offset
				if math.IsNaN(exact) || math.IsInf(exact, 0) || exact <= positions[len(positions)-1] {
					continue
				}
				pos = exact
			}
			positions = append(positions, pos)
			kept = append(kept, clean[i])
		}
		if len(positions) == 0 {
			return nil, 0
		}
		firstBeat := int64(kept[0].Number)
		if firstBeat < 1 {
			firstBeat = 1
		}
		firstStep := 0.0
		switch {
		case validGridBPM(kept[0].BPM):
			firstStep = 60 * srF / kept[0].BPM
		case validGridBPM(t.BPM):
			firstStep = 60 * srF / t.BPM
		case len(positions) >= 2:
			firstStep = positions[1] - positions[0]
		default:
			firstStep = 60 * srF / 120
		}
		stepSamples := 0.0
		lastBPM := kept[len(kept)-1].BPM
		switch {
		case validGridBPM(lastBPM):
			stepSamples = 60 * srF / lastBPM
		case validGridBPM(t.BPM):
			stepSamples = 60 * srF / t.BPM
		case len(positions) >= 2:
			stepSamples = positions[len(positions)-1] - positions[len(positions)-2]
		default:
			stepSamples = 60 * srF / 120
		}
		minStep, maxStep := 60*srF/500, 60*srF/20
		if math.IsNaN(firstStep) || math.IsInf(firstStep, 0) || firstStep < minStep {
			firstStep = minStep
		} else if firstStep > maxStep {
			firstStep = maxStep
		}
		if math.IsNaN(stepSamples) || math.IsInf(stepSamples, 0) || stepSamples < minStep {
			stepSamples = minStep
		} else if stepSamples > maxStep {
			stepSamples = maxStep
		}
		origCount := len(positions)
		// Extrapolate backward toward 0 when the beatgrid starts late so early Hot Cues
		// before the first anchor still quantize cleanly, preserving downbeat bar phase.
		if len(positions) < maxSynthBeatAnchors && positions[0] > 2*firstStep {
			leadF := math.Floor(positions[0] / firstStep)
			maxLead := maxSynthBeatAnchors - len(positions)
			lead := maxLead
			if !math.IsNaN(leadF) && !math.IsInf(leadF, 0) && leadF < float64(maxLead) {
				lead = int(leadF)
			}
			if lead > 0 {
				prefix := make([]float64, 0, lead+len(positions))
				for k := lead; k >= 1; k-- {
					p := positions[0] - float64(k)*firstStep
					if len(prefix) > 0 && p <= prefix[len(prefix)-1] {
						continue
					}
					if p < positions[0] {
						prefix = append(prefix, p)
					}
				}
				if added := len(prefix); added > 0 {
					positions = append(prefix, positions...)
					firstBeat = ((firstBeat-1-int64(added))%4+4)%4 + 1
				}
			}
		}
		// Engine rejects 1-anchor beatgrids ("beat grid must have at least two anchors").
		// Emit at least 3 markers (beats_until_next == 1) so stock_oa never confuses it
		// with a 2-marker stock OfflineAnalyzer grid.
		if origCount == 1 {
			base := positions[len(positions)-1]
			for k := 1; len(positions) < maxSynthBeatAnchors; k++ {
				nextPos := base + float64(k)*stepSamples
				positions = append(positions, nextPos)
				if len(positions) >= 3 && (samples <= 0 || nextPos >= samples) {
					break
				}
			}
		} else if samples > 0 && positions[len(positions)-1] < samples-2*stepSamples &&
			(origCount >= 16 || (origCount >= 2 && samples >= 30*srF && positions[len(positions)-1] < 0.8*samples)) {
			// Extend prematurely truncated real-track grids (including 2..15-beat truncated
			// PQTZ grids on full-length tracks) so late-song Hot Cues align under Quantize.
			base := positions[len(positions)-1]
			for k := 1; len(positions) < maxSynthBeatAnchors; k++ {
				nextPos := base + float64(k)*stepSamples
				positions = append(positions, nextPos)
				if nextPos >= samples {
					break
				}
			}
		}
		return positions, firstBeat
	}

	// OneLibrary tracks exported with Hot Cues and valid BPM but no PQTZ beatgrid:
	// synthesize a cue-phase-aligned constant-BPM grid so Quantize Hot Cues work immediately.
	if cuesOnly || len(a.Cues) == 0 || !validGridBPM(t.BPM) || samples <= 0 {
		return nil, 0
	}
	stepSamples := 60 * srF / t.BPM
	anchor := -1.0
	for _, c := range a.Cues {
		if c.HotCue > 0 {
			p := clampCueSample(c.TimeMS, sr, offset, samples)
			if anchor < 0 || p < anchor {
				anchor = p
			}
		}
	}
	if anchor < 0 {
		for _, c := range a.Cues {
			p := clampCueSample(c.TimeMS, sr, offset, samples)
			if anchor < 0 || p < anchor {
				anchor = p
			}
		}
	}
	if anchor < 0 {
		anchor = 0
	}
	start := anchor - math.Floor(anchor/stepSamples)*stepSamples
	if start < 0 || math.IsNaN(start) {
		start = 0
	}
	capHint := maxSynthBeatAnchors
	if est := samples/stepSamples + 4; !math.IsNaN(est) && !math.IsInf(est, 0) && est > 0 && est < float64(capHint) {
		capHint = int(est)
	}
	positions := make([]float64, 0, capHint)
	for k := 0; len(positions) < maxSynthBeatAnchors; k++ {
		pos := start + float64(k)*stepSamples
		positions = append(positions, pos)
		if len(positions) >= 3 && pos >= samples {
			break
		}
	}
	return positions, 1
}

const maxSynthBeatAnchors = 20000

func clampCueSample(ms uint32, sr int, offset, samples float64) float64 {
	pos := float64(ms)*float64(sr)/1000 - offset
	if math.IsNaN(pos) || math.IsInf(pos, 0) || pos < 0 {
		pos = 0
	}
	if samples >= 5*float64(sr) && pos >= samples {
		pos = max(0, samples-1)
	}
	return pos
}
