package analyzer

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// The overview must hold the bytes Engine writes for the same audio (overview_model.go): a level per band, not
// a per-track normalised peak. These tests pin the model with tones whose expected bytes are worked out here
// from the textbook response of a 2nd-order Butterworth filter, independently of the implementation.

func butterLPGain(f, fc float64) float64 { return 1 / math.Sqrt(1+math.Pow(f/fc, 4)) }
func butterHPGain(f, fc float64) float64 {
	x := math.Pow(f/fc, 2)
	return x / math.Sqrt(1+x*x)
}

func toneAudio(freq, amp float64, seconds int, from float64) *Audio {
	const sr = 44100
	a := &Audio{SampleRate: sr, Channels: 1, BitsPerSample: 16, Format: "wav", Samples: make([]float32, seconds*sr)}
	for i := range a.Samples {
		if float64(i)/sr >= from {
			a.Samples[i] = float32(amp * math.Sin(2*math.Pi*freq*float64(i)/sr))
		}
	}
	return a
}

func TestOverviewFollowsEngineModel(t *testing.T) {
	const amp = 0.5
	// Expected steady byte of each band for a sine of amplitude amp: RMS of the filtered tone for low and mid,
	// mean absolute value (2/pi of the peak) for high, times the band's scale.
	expect := func(f float64) [3]float64 {
		return [3]float64{
			overviewBandScale[0] * amp / math.Sqrt2 * butterLPGain(f, 200),
			overviewBandScale[1] * amp / math.Sqrt2 * butterHPGain(f, 150) * butterLPGain(f, 2000),
			overviewBandScale[2] * amp * 2 / math.Pi * butterHPGain(f, 2500),
		}
	}
	for _, f := range []float64{80, 800, 6000} {
		res, err := Analyze(toneAudio(f, amp, 8, 0), Options{})
		if err != nil {
			t.Fatal(err)
		}
		want := expect(f)
		for _, i := range []int{300, 512, 800} { // steady state, far from both ends
			p := res.Overview[i]
			got := [3]float64{float64(p.LowValue), float64(p.MidValue), float64(p.HighValue)}
			for b := 0; b < 3; b++ {
				if math.Abs(got[b]-want[b]) > 3 {
					t.Errorf("%.0f Hz bin %d band %d = %.0f, want %.1f (a level of the filtered tone, not a normalised peak)", f, i, b, got[b], want[b])
				}
			}
		}
		// No per-track normalisation: half the amplitude gives half the bytes.
		half, err := Analyze(toneAudio(f, amp/2, 8, 0), Options{})
		if err != nil {
			t.Fatal(err)
		}
		p, q := res.Overview[512], half.Overview[512]
		for b, pair := range [][2]uint8{{p.LowValue, q.LowValue}, {p.MidValue, q.MidValue}, {p.HighValue, q.HighValue}} {
			if math.Abs(float64(pair[0])/2-float64(pair[1])) > 2 {
				t.Errorf("%.0f Hz band %d: bytes %d at amplitude %.2f and %d at %.3f; they must scale with the level", f, b, pair[0], amp, pair[1], amp/2)
			}
		}
	}

	// The trailer is the largest byte of each band, and the band peaks of trackData are band RMS (80 Hz low tone).
	res, err := Analyze(toneAudio(80, amp, 8, 0), Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, ov, _ := PerformanceBlobsRaw(res)
	var top [3]uint8
	for i := 0; i < OverviewEntries; i++ {
		for b := 0; b < 3; b++ {
			top[b] = max(top[b], ov[24+3*i+b])
		}
	}
	if !bytes.Equal(ov[len(ov)-3:], top[:]) {
		t.Errorf("trailer %v is not the per-band maximum %v", ov[len(ov)-3:], top)
	}
	if want := amp / math.Sqrt2 * butterLPGain(80, 200); math.Abs(res.BandPeaks[0]-want) > 0.02 {
		t.Errorf("low band peak %.3f, want %.3f (the largest band RMS over ~14.5 ms)", res.BandPeaks[0], want)
	}

	// The level is smoothed (about 27 ms for low): a tone that starts at 4 s is not at full height in the
	// first bin after the start and is within a few bytes of it ~0.2 s later (bins are 7.8 ms long here).
	step, err := Analyze(toneAudio(80, amp, 8, 4), Options{})
	if err != nil {
		t.Fatal(err)
	}
	steady := float64(step.Overview[900].LowValue)
	if first := float64(step.Overview[513].LowValue); first > 0.6*steady || first < 0.05*steady {
		t.Errorf("first bin after the start: low byte %.0f against a steady %.0f; Engine's smoothed level is between 5%% and 60%% there", first, steady)
	}
	if later := float64(step.Overview[540].LowValue); later < 0.95*steady {
		t.Errorf("0.2 s after the start: low byte %.0f against a steady %.0f; the smoothing must have settled", later, steady)
	}
	for i := 0; i < 500; i++ {
		if step.Overview[i].LowValue|step.Overview[i].MidValue|step.Overview[i].HighValue != 0 {
			t.Fatalf("bin %d is before the tone starts and must be silent: %+v", i, step.Overview[i])
		}
	}

	// A loud band clamps at 255 and does not wrap.
	loud, err := Analyze(toneAudio(60, 1, 6, 0), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := loud.Overview[500].LowValue; got != 255 {
		t.Errorf("a full-scale 60 Hz tone gives low byte %d, want 255 (clamped)", got)
	}
}

// The streaming analysis builds the overview through the same model as the batch one, and cuts the 1024 bins at
// the same sample positions for a length that is not a multiple of 1024.
func TestOverviewStreamMatchesBatch(t *testing.T) {
	song := testaudio.Song(11)
	dir := t.TempDir()
	path := filepath.Join(dir, "song.wav")
	if err := os.WriteFile(path, testaudio.WAV(song), 0o644); err != nil {
		t.Fatal(err)
	}
	_, batch, err := AnalyzeFile(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenStream(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stream, _, err := AnalyzeStream(s, StreamAnalyzeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(stream.Overview) != OverviewEntries || len(batch.Overview) != OverviewEntries {
		t.Fatalf("overview sizes %d / %d", len(stream.Overview), len(batch.Overview))
	}
	var worst int
	for i := range batch.Overview {
		a, b := batch.Overview[i], stream.Overview[i]
		for _, d := range []int{int(a.LowValue) - int(b.LowValue), int(a.MidValue) - int(b.MidValue), int(a.HighValue) - int(b.HighValue)} {
			worst = max(worst, max(d, -d))
		}
	}
	if worst > 1 {
		t.Errorf("streaming and batch overview differ by up to %d bytes", worst)
	}
	for b := 0; b < 3; b++ {
		if math.Abs(batch.BandPeaks[b]-stream.BandPeaks[b]) > 1e-4 {
			t.Errorf("band %d peak: batch %.5f, stream %.5f", b, batch.BandPeaks[b], stream.BandPeaks[b])
		}
	}
	if math.Abs(batch.OverviewSamplesPerEntry-stream.OverviewSamplesPerEntry) > 1e-6 {
		t.Errorf("samples per entry: batch %v, stream %v", batch.OverviewSamplesPerEntry, stream.OverviewSamplesPerEntry)
	}

	// Bin edges: silence for the first half of a track whose length is not a multiple of 1024, then a tone.
	// Bins that end before the tone (minus the model's lag) are zero; the last bin is not.
	a := toneAudio(300, 0.5, 6, 3.0)
	a.Samples = a.Samples[:len(a.Samples)-777]
	res, err := Analyze(a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	firstOn := -1
	for i, p := range res.Overview {
		if p.LowValue|p.MidValue|p.HighValue != 0 {
			firstOn = i
			break
		}
	}
	// the tone starts at sample 3*44100 of len(a.Samples): that is bin 3*44100*1024/len, give or take one bin
	want := int(float64(3*44100) * OverviewEntries / float64(len(a.Samples)))
	if firstOn < want || firstOn > want+2 {
		t.Errorf("first non-silent bin %d, want %d..%d", firstOn, want, want+2)
	}
	if last := res.Overview[OverviewEntries-1]; last.MidValue == 0 {
		t.Errorf("the last bin is empty: %+v", last)
	}
}

func TestOverviewStreamProgressBlocksAreContiguous(t *testing.T) {
	song := testaudio.Song(13)
	dir := t.TempDir()
	path := filepath.Join(dir, "progress.wav")
	if err := os.WriteFile(path, testaudio.WAV(song), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := OpenStream(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var blocks [][]byte
	_, _, err = AnalyzeStream(s, StreamAnalyzeOptions{OnOverview: func(block []byte) error {
		blocks = append(blocks, append([]byte(nil), block...))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) < 2 {
		t.Fatalf("got %d progressive overview blocks, want at least 2", len(blocks))
	}
	var total, seen uint64
	for i, block := range blocks {
		if len(block) < 27 || (len(block)-27)%3 != 0 {
			t.Fatalf("block %d has invalid native length %d", i, len(block))
		}
		n := binary.BigEndian.Uint64(block[:8])
		if got := binary.BigEndian.Uint64(block[8:16]); got != OverviewEntries {
			t.Fatalf("block %d total bins %d, want %d", i, got, OverviewEntries)
		} else if total == 0 {
			total = got
		}
		if n != uint64((len(block)-27)/3) || n == 0 {
			t.Fatalf("block %d count=%d length=%d", i, n, len(block))
		}
		seen += n
	}
	if seen != total {
		t.Fatalf("progressive blocks cover %d bins, want %d", seen, total)
	}
}

func TestOverviewAccumulatorPreallocatesBoundedStorage(t *testing.T) {
	const total = int64(10 * 60 * 44100)
	acc := newOverviewAccHint(44100, total)
	want := int((total + int64(acc.cellLen) - 1) / int64(acc.cellLen))
	if want > maxOverviewCells {
		want = maxOverviewCells
	}
	if got := cap(acc.cells); got != want {
		t.Fatalf("cell capacity=%d, want bounded preallocation %d", got, want)
	}
}

func TestOverviewRateEquivalence(t *testing.T) {
	const seconds = 8
	const freq = 800.0
	makeOverview := func(sampleRate int) [OverviewEntries][3]uint8 {
		acc := newOverviewAccHint(float64(sampleRate), int64(sampleRate*seconds))
		chunk := make([]float32, 4096)
		remaining := sampleRate * seconds
		position := 0
		for remaining > 0 {
			n := min(len(chunk), remaining)
			for i := 0; i < n; i++ {
				chunk[i] = float32(0.5 * math.Sin(2*math.Pi*freq*float64(position+i)/float64(sampleRate)))
			}
			acc.process(chunk[:n])
			position += n
			remaining -= n
		}
		bins, _, ok := acc.finish()
		if !ok {
			t.Fatalf("sample rate %d did not produce an overview", sampleRate)
		}
		return bins
	}

	base := makeOverview(44100)
	for _, sampleRate := range []int{48000, 88200, 96000} {
		got := makeOverview(sampleRate)
		for i := range base {
			for band := 0; band < 3; band++ {
				delta := int(got[i][band]) - int(base[i][band])
				if delta < -4 || delta > 4 {
					t.Fatalf("rate %d differs at bin %d band %d by %d bytes", sampleRate, i, band, delta)
				}
			}
		}
	}
}

func BenchmarkOverviewProgress(b *testing.B) {
	const sampleRate = 44100
	const total = int64(180 * sampleRate)
	chunk := make([]float32, 16384)
	for n := 0; n < b.N; n++ {
		acc := newOverviewAccHint(sampleRate, total)
		for pos := int64(0); pos < total; {
			count := int64(len(chunk))
			if count > total-pos {
				count = total - pos
			}
			for i := int64(0); i < count; i++ {
				chunk[i] = float32(0.5 * math.Sin(2*math.Pi*800*float64(pos+i)/sampleRate))
			}
			acc.process(chunk[:int(count)])
			acc.progress(total)
			pos += count
		}
	}
}

// fillOverviewTestSignal writes a cheap, varied waveform (a deterministic pseudo-noise with a slow beat) at the
// given absolute position, for the tests that need minutes of input.
func fillOverviewTestSignal(buf []float32, pos int64) {
	for i := range buf {
		n := pos + int64(i)
		v := float32((n*7919)%2001-1000) / 4000
		if (n/22050)%2 == 0 {
			v *= 0.4
		}
		buf[i] = v
	}
}

// publishedBins feeds a track through the accumulator in chunks of the given sizes (cycled), asks for a progress
// block after every chunk, and returns every block's bins in order and the bin count of each block.
func publishedBins(t *testing.T, acc *overviewAcc, total int64, chunkSizes []int) (bins []byte, counts []int) {
	t.Helper()
	buf := make([]float32, 0)
	for pos, k := int64(0), 0; pos < total; k++ {
		n := min(int64(chunkSizes[k%len(chunkSizes)]), total-pos)
		if int(n) > cap(buf) {
			buf = make([]float32, n)
		}
		chunk := buf[:n]
		fillOverviewTestSignal(chunk, pos)
		acc.process(chunk)
		pos += n
		block, ok := acc.progress(total)
		if !ok {
			continue
		}
		count := binary.BigEndian.Uint64(block[:8])
		if count == 0 || len(block) != 24+3*int(count)+3 || binary.BigEndian.Uint64(block[8:16]) != OverviewEntries {
			t.Fatalf("malformed block: count=%d length=%d", count, len(block))
		}
		bins = append(bins, block[24:24+3*int(count)]...)
		counts = append(counts, int(count))
		if len(bins)/3 > OverviewEntries {
			t.Fatalf("%d bins published after %d samples, the overview has %d", len(bins)/3, pos, OverviewEntries)
		}
	}
	return bins, counts
}

// Every bin goes out exactly once, also across the merge of the energy cells: the merge used to reset the count of
// bins already sent, so the next block started again at bin 0 and a long track sent 1,298 bins of 1,024 (the deck
// side rejects that and falls back to stock Engine after the strip was drawn).
func TestOverviewProgressPublishesEachBinOnce(t *testing.T) {
	old := maxOverviewCells
	maxOverviewCells = 1 << 9 // a minute of audio reaches the merge many times over
	defer func() { maxOverviewCells = old }()
	const total = int64(60 * 44100)
	acc := newOverviewAccHint(44100, total)
	bins, _ := publishedBins(t, acc, total, []int{4096 + 77, 1000, 3001})
	if acc.progressEpoch < 3 {
		t.Fatalf("only %d merges of the cells: the test does not reach the case", acc.progressEpoch)
	}
	if len(bins)/3 != OverviewEntries {
		t.Fatalf("%d bins published, want %d", len(bins)/3, OverviewEntries)
	}
	if _, _, ok := acc.finish(); !ok {
		t.Fatal("the final overview is refused after the merges")
	}
}

// The default limit is reached by a long mix: 20 minutes at 44.1 kHz make 826,000 cells against 524,288 allowed.
func TestOverviewProgressTwentyMinutes(t *testing.T) {
	if testing.Short() {
		t.Skip("20 minutes of audio")
	}
	const total = int64(20 * 60 * 44100)
	acc := newOverviewAccHint(44100, total)
	bins, counts := publishedBins(t, acc, total, []int{16384})
	if acc.progressEpoch == 0 {
		t.Fatal("no merge of the cells: the test does not reach the case")
	}
	if len(bins)/3 != OverviewEntries {
		t.Fatalf("%d bins published in %d blocks, want %d", len(bins)/3, len(counts), OverviewEntries)
	}
	if _, _, ok := acc.finish(); !ok {
		t.Fatal("the final overview is refused")
	}
}

// Without a merge, the blocks are the final overview itself, byte for byte, whatever size the decoder's chunks have
// (the old incremental version integrated the unfinished cell and then skipped its remainder, so chunks that did not
// end on a cell boundary moved every later bin).
func TestOverviewProgressBinsEqualFinal(t *testing.T) {
	const total = int64(90 * 44100)
	acc := newOverviewAccHint(44100, total)
	bins, _ := publishedBins(t, acc, total, []int{1000, 3001, 777, 4096, 5})
	final, _, ok := acc.finish()
	if !ok || acc.progressEpoch != 0 {
		t.Fatalf("final ok=%v merges=%d", ok, acc.progressEpoch)
	}
	if len(bins)/3 != OverviewEntries {
		t.Fatalf("%d bins published, want %d", len(bins)/3, OverviewEntries)
	}
	for i := 0; i < OverviewEntries; i++ {
		for b := 0; b < 3; b++ {
			if got := bins[3*i+b]; got != final[i][b] {
				t.Fatalf("bin %d band %d: progressive %d, final %d", i, b, got, final[i][b])
			}
		}
	}
}

// The merge keeps every sample: an odd cell count used to lose the last, unpaired cell at every merge.
func TestOverviewCompactionConservesEnergy(t *testing.T) {
	old := maxOverviewCells
	defer func() { maxOverviewCells = old }()
	totals := func(a *overviewAcc) (n, sq0, sq1, sq2, abs float64) {
		all := append(append([]overviewCell{}, a.cells...), a.grp, a.cur)
		for _, c := range all {
			n += c.n
			sq0 += c.sq[0]
			sq1 += c.sq[1]
			sq2 += c.sq[2]
			abs += c.abs
		}
		return
	}
	const samples = 44100 * 30
	feed := func(limit int) *overviewAcc {
		maxOverviewCells = limit
		a := newOverviewAccHint(44100, samples)
		buf := make([]float32, 2999)
		for pos := int64(0); pos < samples; {
			n := min(int64(len(buf)), samples-pos)
			fillOverviewTestSignal(buf[:n], pos)
			a.process(buf[:n])
			pos += n
		}
		return a
	}
	ref := feed(1 << 30)
	merged := feed(1 << 9) // an even limit: every merge starts from an odd count, 513 cells
	if merged.progressEpoch == 0 {
		t.Fatal("no merge of the cells")
	}
	rn, r0, r1, r2, ra := totals(ref)
	mn, m0, m1, m2, ma := totals(merged)
	if mn != rn || mn != samples {
		t.Fatalf("the merged model represents %v samples, the reference %v, want %d", mn, rn, samples)
	}
	for name, pair := range map[string][2]float64{"low": {m0, r0}, "mid": {m1, r1}, "high": {m2, r2}, "abs": {ma, ra}} {
		if math.Abs(pair[0]-pair[1]) > 1e-6*math.Abs(pair[1]) {
			t.Errorf("%s energy %v after the merges, %v without", name, pair[0], pair[1])
		}
	}
}

// A stream longer than its length hint stops publishing once it runs past the hint: every block it sends has the
// same bin width. The width used to follow the growing sample count, so bins published before and after the hint
// were drawn at different scales in the progress view.
func TestOverviewProgressKeepsOneScaleWhenTheHintIsShort(t *testing.T) {
	const hint = int64(30 * 44100)
	acc := newOverviewAccHint(44100, hint)
	buf := make([]float32, 4096)
	var spans []float64
	for pos := int64(0); pos < 2*hint; pos += int64(len(buf)) {
		fillOverviewTestSignal(buf, pos)
		acc.process(buf)
		if block, ok := acc.progress(hint); ok {
			spans = append(spans, math.Float64frombits(binary.BigEndian.Uint64(block[16:24])))
		}
	}
	if len(spans) < 2 {
		t.Fatalf("%d blocks: the test does not reach the case", len(spans))
	}
	for i, s := range spans {
		if s != spans[0] {
			t.Fatalf("block %d has bin width %g samples, block 0 had %g", i, s, spans[0])
		}
	}
	if _, _, ok := acc.finish(); !ok {
		t.Fatal("the final overview is refused")
	}
}

// Compare the actual cell statistics, not only coincidentally equal byte bins.
func TestBiquadSIMDOverviewModelNEON(t *testing.T) {
	if !hasBandPair64SIMD {
		t.Skip("float64 ASIMD unavailable; keeping scalar analysis on this architecture")
	}
	for _, sr := range []float64{44100, 48000, 96000, 192000} {
		a, b := newOverviewAcc(sr), newOverviewAcc(sr)
		a.vector = false
		b.vector = true
		signal := make([]float32, int(sr)/3+27)
		for i := range signal {
			x := float64(i) / sr
			signal[i] = float32(.35*math.Sin(2*math.Pi*178*x) + .25*math.Sin(2*math.Pi*1610*x) + .15*math.Sin(2*math.Pi*8120*x))
		}
		signal[0], signal[len(signal)-1] = 1, -1
		for len(signal) > 0 {
			n := min(len(signal), 1471)
			a.process(signal[:n])
			b.process(signal[:n])
			signal = signal[n:]
		}
		if !reflect.DeepEqual(a.cells, b.cells) || a.cur != b.cur || a.peakRMS != b.peakRMS {
			t.Fatalf("%.0f Hz: different cell energy, absolute sum or peak RMS", sr)
		}
	}
}

// ARMv7 only has float32 NEON lanes. Measure the error from rounding the
// existing low-band recurrence to that type before contemplating dispatch.
func TestBiquadSIMDARMv7Float32PrecisionGate(t *testing.T) {
	if runtime.GOARCH != "arm" {
		t.Skip("ARMv7 VFP/NEON precision probe")
	}
	if hasBandPair64SIMD {
		t.Fatal("float64 ASIMD must not be selected on ARMv7")
	}
	for _, sr := range []int{44100, 48000, 96000, 192000} {
		f := makeLowpassFast(float64(sr), 200, butterworthQ)
		b0, b1, b2 := float32(f.b0), float32(f.b1), float32(f.b2)
		a1, a2 := float32(f.a1), float32(f.a2)
		var z1, z2 float32
		var maxErr float64
		for i := range sr {
			x := float32(.8 * math.Sin(2*math.Pi*200*float64(i)/float64(sr)))
			ref := f.tick(float64(x))
			got := b0*x + z1
			z1 = b1*x - a1*got + z2
			z2 = b2*x - a2*got
			maxErr = max(maxErr, math.Abs(float64(got)-ref))
		}
		t.Logf("NEON capability=%t, %d Hz, float32 vs float64 maximum absolute low-band error %.9g", hasMonoPeakSIMD, sr, maxErr)
	}
}

func TestOverview3BandVFP64BitExact(t *testing.T) {
	if !hasOverview3BandVFP64 {
		t.Skip("ARMv7 VFP64 3-band overview unavailable")
	}
	for _, sr := range []float64{44100, 48000, 96000, 192000} {
		a, b := newOverviewAcc(sr), newOverviewAcc(sr)
		a.vector, a.vfp64 = false, false
		b.vector, b.vfp64 = false, true
		signal := make([]float32, int(sr)/3+27)
		for i := range signal {
			x := float64(i) / sr
			signal[i] = float32(.35*math.Sin(2*math.Pi*178*x) + .25*math.Sin(2*math.Pi*1610*x) + .15*math.Sin(2*math.Pi*8120*x))
		}
		signal[0], signal[len(signal)-1] = 1, -1
		for len(signal) > 0 {
			n := min(len(signal), 1471)
			a.process(signal[:n])
			b.process(signal[:n])
			signal = signal[n:]
		}
		if !reflect.DeepEqual(a.cells, b.cells) || a.cur != b.cur || a.peakRMS != b.peakRMS {
			t.Fatalf("%.0f Hz VFP64: different cell energy, absolute sum or peak RMS", sr)
		}
	}
}
