package analyzer

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
)

func cosine(freq, dbfs, seconds float64, sr int) []float32 {
	amp := math.Pow(10, dbfs/20)
	x := make([]float32, int(seconds*float64(sr)))
	for i := range x {
		x[i] = float32(amp * math.Cos(2*math.Pi*freq*float64(i)/float64(sr)))
	}
	return x
}

func stereoLUFS(t *testing.T, l, r []float32, sr int) Loudness {
	t.Helper()
	m := NewStereoLoudnessMeter(sr)
	m.WriteStereo(l, r)
	res, ok := m.Result()
	if !ok {
		t.Fatal("no reading")
	}
	return res
}

// BS.1770-4: a 0 dBFS 997 Hz sine in the left channel only reads -3.01 LKFS; the same in both channels is 3.01 LU
// more, 0.0 LUFS. EBU Tech 3341 test 1 and 2: a stereo 1 kHz sine at -23 / -33 dBFS (each channel) reads -23.0 /
// -33.0 LUFS, tolerance 0.1 LU. The sample peak of the sines is their level.
func TestStereoMeterReferenceValues(t *testing.T) {
	for _, sr := range []int{44100, 48000, 96000} {
		silent := make([]float32, 20*sr)
		l, ok := func() (Loudness, bool) {
			m := NewStereoLoudnessMeter(sr)
			m.WriteStereo(cosine(997, 0, 20, sr), silent)
			return m.Result()
		}()
		if !ok || math.Abs(l.LUFS-(-3.01)) > 0.05 || math.Abs(l.PeakDBFS()) > 0.01 {
			t.Errorf("%d Hz: 0 dBFS 997 Hz in L only = %.3f LUFS peak %.3f (ok=%v), want -3.01 and 0 dBFS", sr, l.LUFS, l.PeakDBFS(), ok)
		}
		both := stereoLUFS(t, cosine(997, 0, 20, sr), cosine(997, 0, 20, sr), sr)
		if math.Abs(both.LUFS) > 0.05 {
			t.Errorf("%d Hz: 0 dBFS 997 Hz in both = %.3f LUFS, want 0.0", sr, both.LUFS)
		}
		for _, level := range []float64{-23, -33} {
			x := cosine(1000, level, 20, sr)
			got := stereoLUFS(t, x, x, sr)
			if math.Abs(got.LUFS-level) > 0.1 || math.Abs(got.PeakDBFS()-level) > 0.01 {
				t.Errorf("%d Hz: stereo 1 kHz at %.0f dBFS = %.3f LUFS peak %.3f, want %.1f", sr, level, got.LUFS, got.PeakDBFS(), level)
			}
		}
	}
}

// The reason for the stereo meter: a pair in opposite phase has no mono mix, yet it is as loud as any stereo
// programme. The dual-mono meter, fed with the mix, finds nothing; the stereo meter reads -23.0.
func TestStereoMeterSeesWhatTheMonoMixHides(t *testing.T) {
	const sr = 48000
	l := cosine(1000, -23, 20, sr)
	r := make([]float32, len(l))
	mix := make([]float32, len(l))
	for i := range l {
		r[i] = -l[i]
		mix[i] = (l[i] + r[i]) / 2
	}
	if _, ok := MeasureLoudness(mix, sr); ok {
		t.Error("the mono mix of an opposite-phase pair has a reading")
	}
	if got := stereoLUFS(t, l, r, sr); math.Abs(got.LUFS-(-23)) > 0.1 {
		t.Errorf("stereo reading of the opposite-phase pair = %.3f LUFS, want -23.0", got.LUFS)
	}
	// A wide pair (two different tones) is louder than its mix reads: the mix keeps half the amplitude of each.
	r2 := cosine(440, -23, 20, sr)
	for i := range l {
		mix[i] = (l[i] + r2[i]) / 2
	}
	mono, _ := MeasureLoudness(mix, sr)
	if st := stereoLUFS(t, l, r2, sr); st.LUFS < mono.LUFS+0.8 {
		t.Errorf("stereo %.2f LUFS is not above the mono mix %.2f LUFS by about 1 LU", st.LUFS, mono.LUFS)
	}
}

// The stereo meter chunked and whole agree, and a stereo meter of two equal channels equals dual mono.
func TestStereoMeterChunkingAndDualMono(t *testing.T) {
	l, r := testaudio.Style("house", 20)
	sr := testaudio.StyleRate
	whole := stereoLUFS(t, l, r, sr)
	m := NewStereoLoudnessMeter(sr)
	for i := 0; i < len(l); i += 3001 {
		j := min(len(l), i+3001)
		m.WriteStereo(l[i:j], r[i:j])
	}
	if c, _ := m.Result(); c.LUFS != whole.LUFS || c.Peak != whole.Peak {
		t.Errorf("chunked %v vs whole %v", c, whole)
	}
	dual, _ := MeasureLoudness(l, sr)
	if st := stereoLUFS(t, l, l, sr); math.Abs(st.LUFS-dual.LUFS) > 1e-9 || st.Peak != dual.Peak {
		t.Errorf("stereo of equal channels %v vs dual mono %v", st, dual)
	}
	// NaN counts as silence in both channels, and the shorter channel decides the length.
	m = NewStereoLoudnessMeter(sr)
	m.WriteStereo([]float32{float32(math.NaN()), 1}, []float32{0})
	if pk, sp := m.peakSummary(); pk != 0 || sp != 0 {
		t.Errorf("NaN or unpaired sample reached the peak: peak=%v samplePeak=%v", pk, sp)
	}
}

// ---- files ---------------------------------------------------------------------------------------------------

func putLE(b *bytes.Buffer, vals ...any) {
	for _, v := range vals {
		if err := binary.Write(b, binary.LittleEndian, v); err != nil {
			panic(err)
		}
	}
}

func wavStereo(l, r []float32, sr, bits int, float bool) []byte {
	ba := 2 * bits / 8
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+ba*len(l)))
	b.WriteString("WAVEfmt ")
	format := uint16(1)
	if float {
		format = 3
	}
	putLE(&b, uint32(16), format, uint16(2), uint32(sr), uint32(sr*ba), uint16(ba), uint16(bits))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(ba*len(l)))
	put := func(v float32) {
		switch {
		case float && bits == 32:
			binary.Write(&b, binary.LittleEndian, v)
		case float:
			binary.Write(&b, binary.LittleEndian, float64(v))
		case bits == 16:
			binary.Write(&b, binary.LittleEndian, int16(math.Round(float64(v)*32767)))
		case bits == 24:
			q := int32(math.Round(float64(v) * 8388607))
			b.Write([]byte{byte(q), byte(q >> 8), byte(q >> 16)})
		case bits == 32:
			binary.Write(&b, binary.LittleEndian, int32(math.Round(float64(v)*2147483647)))
		}
	}
	for i := range l {
		put(l[i])
		put(r[i])
	}
	return b.Bytes()
}

func flacStereo(t *testing.T, l, r []float32, sr int) []byte {
	t.Helper()
	q := func(x []float32) []int32 {
		o := make([]int32, len(x))
		for i, v := range x {
			o[i] = int32(math.Round(float64(v) * 32767))
		}
		return o
	}
	ql, qr := q(l), q(r)
	var buf bytes.Buffer
	enc, err := flac.NewEncoder(&buf, &meta.StreamInfo{BlockSizeMin: 4096, BlockSizeMax: 4096, SampleRate: uint32(sr), NChannels: 2, BitsPerSample: 16, NSamples: uint64(len(l))})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(ql); i += 4096 {
		j := min(len(ql), i+4096)
		sub := func(s []int32) *frame.Subframe {
			return &frame.Subframe{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: s, NSamples: len(s)}
		}
		f := &frame.Frame{Header: frame.Header{BlockSize: uint16(j - i), SampleRate: uint32(sr), Channels: frame.ChannelsLR, BitsPerSample: 16}, Subframes: []*frame.Subframe{sub(ql[i:j]), sub(qr[i:j])}}
		if err := enc.WriteFrame(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// aiffStereo writes 16 or 24 bit stereo AIFF/AIFC, with the aiffSpec of formats_test.go.
func aiffStereo(l, r []float32, sr, bits int, sowt bool) []byte {
	inter := make([]float32, 0, 2*len(l))
	for i := range l {
		inter = append(inter, l[i], r[i])
	}
	spec := aiffSpec{channels: 2, bits: bits, rate: sr, frames: len(l)}
	var raw []byte
	scale := float64(int64(1)<<(bits-1)) - 1
	for _, v := range inter {
		q := int64(math.Round(float64(v) * scale))
		b := make([]byte, bits/8)
		for i := range b {
			b[len(b)-1-i] = byte(q >> (8 * uint(i)))
		}
		if sowt {
			for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
				b[i], b[j] = b[j], b[i]
			}
		}
		raw = append(raw, b...)
	}
	spec.data = raw
	if sowt {
		spec.form, spec.comp = "AIFC", "sowt"
	}
	return spec.bytes()
}

// loudProgramme: L 1 kHz at -20 dBFS, R 440 Hz at -26 dBFS, 8 s. Two different channels, so a mono mix is not
// the same thing as the pair, and a sample of -0.75 in L and 0.5 in R give the peak a known value (-2.5 dBFS).
func loudProgramme(sr int) (l, r []float32) {
	l, r = cosine(1000, -20, 8, sr), cosine(440, -26, 8, sr)
	l[sr] = -0.75
	r[2*sr] = 0.5
	return
}

func TestMeasureFileLoudnessFormats(t *testing.T) {
	noHelper(t) // the native readers must do it without any helper
	const sr = 44100
	l, r := loudProgramme(sr)
	want := stereoLUFS(t, l, r, sr)
	wantPeak := 20 * math.Log10(0.75)
	if math.Abs(want.PeakDBFS()-wantPeak) > 1e-6 {
		t.Fatalf("test programme peak %.4f, want %.4f", want.PeakDBFS(), wantPeak)
	}
	dir := t.TempDir()
	files := map[string][]byte{
		"pcm16.wav":   wavStereo(l, r, sr, 16, false),
		"pcm24.wav":   wavStereo(l, r, sr, 24, false),
		"pcm32.wav":   wavStereo(l, r, sr, 32, false),
		"float32.wav": wavStereo(l, r, sr, 32, true),
		"float64.wav": wavStereo(l, r, sr, 64, true),
		"stereo.flac": flacStereo(t, l, r, sr),
		"pcm16.aiff":  aiffStereo(l, r, sr, 16, false),
		"pcm24.aiff":  aiffStereo(l, r, sr, 24, false),
		"sowt.aifc":   aiffStereo(l, r, sr, 16, true),
	}
	for name, data := range files {
		got, err := MeasureFileLoudness(writeFile(t, dir, name, data), nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !got.Stereo || math.Abs(got.LUFS-want.LUFS) > 0.02 || math.Abs(got.PeakDB-wantPeak) > 0.02 {
			t.Errorf("%s: %+v, want stereo %.3f LUFS peak %.3f dBFS", name, got, want.LUFS, wantPeak)
		}
	}
	// The mono mix would be about 1.4 LU lower here: the measurement must not be it.
	mix := make([]float32, len(l))
	for i := range l {
		mix[i] = (l[i] + r[i]) / 2
	}
	if dual, _ := MeasureLoudness(mix, sr); want.LUFS-dual.LUFS < 0.9 {
		t.Errorf("test programme does not tell stereo (%.2f) from dual mono (%.2f)", want.LUFS, dual.LUFS)
	}
}

// A WAV of 8 bit, a mono WAV (both channels the same), and the sample rates of the other tests.
func TestMeasureFileLoudnessMonoAndOddRates(t *testing.T) {
	noHelper(t)
	dir := t.TempDir()
	for _, sr := range []int{22050, 48000, 96000} {
		x := cosine(1000, -23, 10, sr)
		got, err := MeasureFileLoudness(writeFile(t, dir, "s.wav", wavStereo(x, x, sr, 16, false)), nil)
		if err != nil || !got.Stereo || math.Abs(got.LUFS-(-23)) > 0.1 {
			t.Errorf("%d Hz: %+v err=%v, want -23.0", sr, got, err)
		}
	}
	// A mono WAV is one channel on both sides: -23 dBFS reads -23 LUFS (EBU Tech 3341 mono is dual mono).
	var b bytes.Buffer
	x := cosine(1000, -23, 10, 48000)
	b.Write(testaudio.WAV(nil)[:36])
	mono := testaudio.WAV(make([]int32, len(x)))
	for i, v := range x {
		binary.LittleEndian.PutUint16(mono[44+2*i:], uint16(int16(math.Round(float64(v)*32767))))
	}
	binary.LittleEndian.PutUint32(mono[24:], 48000)
	binary.LittleEndian.PutUint32(mono[28:], 96000)
	got, err := MeasureFileLoudness(writeFile(t, dir, "mono.wav", mono), nil)
	if err != nil || !got.Stereo || math.Abs(got.LUFS-(-23)) > 0.1 {
		t.Errorf("mono WAV: %+v err=%v, want -23.0 (dual mono)", got, err)
	}
}

// More than two channels, or a format only the libav helper reads, goes through the helper's mono mix.
func TestMeasureFileLoudnessMonoMixFallback(t *testing.T) {
	dir := t.TempDir()
	const sr = 48000
	// Three channels in a WAV: the native reader does not take them as a stereo pair; OpenStream averages them.
	n := 10 * sr
	x := cosine(1000, -23, 10, sr)
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+6*n))
	b.WriteString("WAVEfmt ")
	putLE(&b, uint32(16), uint16(1), uint16(3), uint32(sr), uint32(sr*6), uint16(6), uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(6*n))
	for i := 0; i < n; i++ {
		q := int16(math.Round(float64(x[i]) * 32767))
		putLE(&b, q, q, q)
	}
	got, err := MeasureFileLoudness(writeFile(t, dir, "three.wav", b.Bytes()), nil)
	want, _ := MeasureLoudness(x, sr)
	if err != nil || got.Stereo || math.Abs(got.LUFS-want.LUFS) > 0.02 {
		t.Errorf("3-channel WAV: %+v err=%v, want mono mix %.3f", got, err, want.LUFS)
	}
	// An M4A: the helper (here a script) writes the mono PCM.
	pcm := cosine(1000, -23, 10, sr)
	calls := fakeHelper(t, dir, "aac", sr, pcm)
	m4a := writeFile(t, dir, "song.m4a", ftypM4Atest())
	got, err = MeasureFileLoudness(m4a, nil)
	if err != nil || got.Stereo || math.Abs(got.LUFS-want.LUFS) > 0.02 {
		t.Errorf("m4a: %+v err=%v, want %.3f from the helper", got, err, want.LUFS)
	}
	if fileMissing(calls) {
		t.Error("the helper was not run for the M4A")
	}
	// Without a helper an M4A is "unsupported", and says so.
	noHelper(t)
	if _, err := MeasureFileLoudness(m4a, nil); err == nil || !errors.Is(err, ErrUnsupportedAudio) {
		t.Errorf("m4a without helper: %v, want ErrUnsupportedAudio", err)
	}
}

func TestMeasureFileLoudnessErrors(t *testing.T) {
	noHelper(t)
	const sr = 44100
	dir := t.TempDir()
	silent := make([]float32, 5*sr)
	if _, err := MeasureFileLoudness(writeFile(t, dir, "silence.wav", wavStereo(silent, silent, sr, 16, false)), nil); !errors.Is(err, ErrNoLoudness) {
		t.Errorf("silence: %v", err)
	}
	short := cosine(1000, -20, 0.3, sr)
	if _, err := MeasureFileLoudness(writeFile(t, dir, "short.wav", wavStereo(short, short, sr, 16, false)), nil); !errors.Is(err, ErrNoLoudness) {
		t.Errorf("300 ms: %v", err)
	}
	if _, err := MeasureFileLoudness(filepath.Join(dir, "missing.wav"), nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	if _, err := MeasureFileLoudness(writeFile(t, dir, "noise.wav", []byte("RIFFxxxxWAVEnonsense")), nil); err == nil {
		t.Error("garbage WAV accepted")
	}
	// A truncated file is an error, never a shorter good one.
	x := cosine(1000, -20, 5, sr)
	full := wavStereo(x, x, sr, 16, false)
	if _, err := MeasureFileLoudness(writeFile(t, dir, "cut.wav", full[:len(full)/2]), nil); err == nil {
		t.Error("truncated WAV accepted")
	}
	flacData := flacStereo(t, x, x, sr)
	if _, err := MeasureFileLoudness(writeFile(t, dir, "cut.flac", flacData[:len(flacData)/2]), nil); err == nil {
		t.Error("truncated FLAC accepted")
	}
	// The ticker's error stops the read (cancellation, a deadline).
	stop := errors.New("stop")
	if _, err := MeasureFileLoudness(writeFile(t, dir, "ok.wav", full), tickFunc(func() error { return stop })); !errors.Is(err, stop) {
		t.Errorf("ticker error: %v", err)
	}
	if _, err := MeasureFileLoudness(writeFile(t, dir, "ok.flac", flacData), tickFunc(func() error { return stop })); !errors.Is(err, stop) {
		t.Errorf("ticker error on FLAC: %v", err)
	}
	if _, err := MeasureFileLoudness(writeFile(t, dir, "ok.aiff", aiffStereo(x, x, sr, 16, false)), tickFunc(func() error { return stop })); !errors.Is(err, stop) {
		t.Errorf("ticker error on AIFF: %v", err)
	}
}

type tickFunc func() error

func (f tickFunc) Tick() error { return f() }

// MP3 and Ogg Vorbis: the stereo tap sees the same samples as the mono mix does (mono = (L+R)/2), and a real
// stereo reading comes out of the file.
func TestMeasureFileLoudnessMP3AndOgg(t *testing.T) {
	noHelper(t)
	dir := t.TempDir()
	mp3, err := base64.StdEncoding.DecodeString(loudnessMP3Fixture)
	if err != nil {
		t.Fatal(err)
	}
	ogg := oggStereo(t)
	for name, data := range map[string][]byte{"fixture.mp3": mp3, "fixture.ogg": ogg} {
		path := writeFile(t, dir, name, data)
		open := func() tappedStream {
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { f.Close() })
			br, kind, err := openSniffedAudio(f, path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if kind == sniffOgg {
				s, err := newOGGStream(br, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			s, err := newMP3Stream(br, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		s := open()
		tap := &stereoTap{l: make([]float32, 1000), r: make([]float32, 1000)}
		s.setTap(tap)
		mono := make([]float32, 1000)
		var frames int
		var diff float64
		var sawSide bool
		for {
			n, err := s.ReadMono(mono)
			for i := 0; i < n; i++ {
				diff = math.Max(diff, math.Abs(float64(mono[i])-float64(tap.l[i]+tap.r[i])/2))
				if math.Abs(float64(tap.l[i]-tap.r[i])) > 0.01 {
					sawSide = true
				}
			}
			frames += n
			if err != nil {
				break
			}
		}
		if frames == 0 || diff > 1e-4 || !sawSide {
			t.Errorf("%s: %d frames, mono vs (L+R)/2 differ by %g, channels differ: %v", name, frames, diff, sawSide)
		}
		got, err := MeasureFileLoudness(path, nil)
		if err != nil || !got.Stereo {
			t.Errorf("%s: %+v err=%v", name, got, err)
		}
		if name == "fixture.mp3" && (math.Abs(got.LUFS-(-23.0)) > 0.6 || got.PeakDB > -19 || got.PeakDB < -21.5) {
			t.Errorf("mp3: %+v, want about -23.0 LUFS (ffmpeg ebur128) and peak about -20.3 dBFS", got)
		}
	}
}

func TestMeasureFileLoudnessDoesNotHoldTheTrackInMemory(t *testing.T) {
	noHelper(t)
	const sr = 44100
	x := cosine(1000, -20, 20, sr)
	path := writeFile(t, t.TempDir(), "long.wav", wavStereo(x, x, sr, 16, false))
	var peak uint64
	var ms0, ms1 = new(runtimeMemStats), new(runtimeMemStats)
	readMem(ms0)
	if _, err := MeasureFileLoudness(path, tickFunc(func() error {
		var ms runtimeMemStats
		readMem(&ms)
		peak = max(peak, ms.HeapAlloc)
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	readMem(ms1)
	// 20 s of stereo float32 would be 7 MB as a slice of samples; the stream stays far below that.
	if peak > ms0.HeapAlloc+4<<20 {
		t.Errorf("heap grew by %d bytes while measuring", peak-ms0.HeapAlloc)
	}
}

// ---- sidecar -------------------------------------------------------------------------------------------------

func TestSidecarFileStamp(t *testing.T) {
	old := LoudnessDir
	LoudnessDir = t.TempDir()
	defer func() { LoudnessDir = old }()
	const uuid = "0a1b2c3d-1111-2222-3333-444455556666"
	path := writeFile(t, t.TempDir(), "a.wav", []byte("0123456789"))
	fi, _ := os.Stat(path)
	st := StampOf(fi)
	if err := RecordFileLoudness(uuid, 5, FileLoudness{LUFS: -5.6537, PeakDB: -0.1, Stereo: true}, st); err != nil {
		t.Fatal(err)
	}
	// A line from a library analysis has no stamp and is trusted as before.
	RecordLoudness(uuid, 6, &Result{LoudnessOK: true, LUFS: -9, SamplePeak: 0.5})
	e, ok := LookupLoudnessEntry(uuid, 5)
	if !ok || e.LUFS != -5.65 || e.PeakDB != -0.1 || !e.PeakKnown || e.Source != LoudnessBS1770 || e.Stamp != st || !e.ValidFor(fi, false) {
		t.Fatalf("entry 5 = %+v ok=%v", e, ok)
	}
	if l, ok := LookupLoudness(uuid, 5); !ok || l.LUFS != -5.65 { // the old reader still reads it
		t.Errorf("LookupLoudness of a stamped line: %+v %v", l, ok)
	}
	e6, _ := LookupLoudnessEntry(uuid, 6)
	if e6.Stamp != (FileStamp{}) || !e6.ValidFor(fi, false) {
		t.Errorf("unstamped line = %+v", e6)
	}
	// The file changes (same name, new size or new modification time): the stamped reading no longer stands.
	if err := os.WriteFile(path, []byte("0123456789ab"), 0o644); err != nil {
		t.Fatal(err)
	}
	fi2, _ := os.Stat(path)
	if e.ValidFor(fi2, false) {
		t.Error("stamped reading still valid after the size changed")
	}
	if err := os.WriteFile(path, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Now(), time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	fi3, _ := os.Stat(path)
	if fi3.Size() != fi.Size() || e.ValidFor(fi3, false) {
		t.Error("stamped reading still valid after the modification time changed")
	}
	idx, err := LoadLoudnessIndex(uuid)
	if err != nil || len(idx) != 2 || idx[5].LUFS != -5.65 || idx[6].LUFS != -9 {
		t.Errorf("index = %+v err=%v", idx, err)
	}
	if idx, err := LoadLoudnessIndex("0a1b2c3d-9999-2222-3333-444455556666"); err != nil || len(idx) != 0 {
		t.Errorf("index of a library with no sidecar: %v %v", idx, err)
	}
	// Invalid input is refused, silence is stored as -200 dBFS (JSON has no -Inf).
	for _, bad := range []struct {
		uuid string
		id   int64
		fl   FileLoudness
	}{{"../x", 1, FileLoudness{LUFS: -10}}, {uuid, 0, FileLoudness{LUFS: -10}}, {uuid, 1, FileLoudness{LUFS: math.NaN()}}} {
		if RecordFileLoudness(bad.uuid, bad.id, bad.fl, st) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := RecordFileLoudness(uuid, 7, FileLoudness{LUFS: -30, PeakDB: math.Inf(-1)}, st); err != nil {
		t.Fatal(err)
	}
	if e7, _ := LookupLoudnessEntry(uuid, 7); e7.PeakDB != -200 {
		t.Errorf("silent peak stored as %v", e7.PeakDB)
	}
	// Compaction keeps the stamp.
	sidecarMu.Lock()
	compactSidecar(filepath.Join(LoudnessDir, uuid+".jsonl"))
	sidecarMu.Unlock()
	if e, _ := LookupLoudnessEntry(uuid, 5); e.Stamp != st {
		t.Errorf("compaction lost the stamp: %+v", e)
	}
}
