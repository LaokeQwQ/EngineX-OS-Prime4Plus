package analyzer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// Per-format tests for #290 "Analyze from folder browsing": every format Engine plays that the
// analyzer decodes is accepted, whatever the extension's letter case, and what cannot be decoded is
// refused with a message that says why. The fixtures are generated here and are a few KB each.

func TestAudioExtensionsAreCaseInsensitiveAndCoverEngineFormats(t *testing.T) {
	for _, name := range []string{
		"a.wav", "a.WAV", "a.Flac", "a.mp3", "a.MP3", "a.ogg", "a.OGG", "a.oga", "a.opus",
		"a.aif", "a.AIF", "a.aiff", "a.AIFF", "a.aifc", "a.m4a", "a.M4A", "a.mp4", "a.aac", "a.AAC", "a.alac", "A.ALAC",
		"/media/Drive/Some Folder/track.01.m4a",
	} {
		if !IsAudioExt(name) {
			t.Errorf("%s must be accepted", name)
		}
	}
	for _, name := range []string{"a.txt", "a.jpg", "a.cue", "a.nfo", "a", ".wav-backup", "a.wav.bak", "a.m3u", "a.pdf", "a.wma", ""} {
		if IsAudioExt(name) {
			t.Errorf("%s must be refused", name)
		}
	}
	got := strings.Join(AudioExtensions(), " ")
	for _, want := range []string{".aac", ".aif", ".aiff", ".alac", ".flac", ".m4a", ".mp3", ".ogg", ".wav"} {
		if !strings.Contains(got+" ", want+" ") {
			t.Errorf("AudioExtensions %q lacks %s", got, want)
		}
	}
}

// --- fixtures -------------------------------------------------------------------------------

func songFloat(seconds int) []float32 {
	s := testaudio.Song(seconds)
	out := make([]float32, len(s))
	for i, v := range s {
		out[i] = float32(v) / 32768
	}
	return out
}

func aiffExtendedBytes(rate int) []byte {
	exp := 0
	for 1<<(exp+1) <= rate {
		exp++
	}
	b := make([]byte, 10)
	binary.BigEndian.PutUint16(b[0:2], uint16(exp+16383))
	binary.BigEndian.PutUint64(b[2:10], uint64(rate)<<(63-exp))
	return b
}

type aiffSpec struct {
	form     string // AIFF or AIFC
	comp     string // AIFC compression type
	channels int
	bits     int
	rate     int
	frames   int
	data     []byte // the sound data
	ssndOff  int    // SSND offset field, with that many pad bytes before the data
	junk     bool   // an odd-sized unknown chunk before COMM, to exercise chunk padding
	ssndLast bool   // SSND before COMM
	short    int    // bytes cut off the end of the data (a truncated file)
}

func (s aiffSpec) bytes() []byte {
	chunk := func(id string, body []byte) []byte {
		b := append([]byte(id), 0, 0, 0, 0)
		binary.BigEndian.PutUint32(b[4:], uint32(len(body)))
		b = append(b, body...)
		if len(body)%2 == 1 {
			b = append(b, 0)
		}
		return b
	}
	comm := make([]byte, 18)
	binary.BigEndian.PutUint16(comm[0:], uint16(s.channels))
	binary.BigEndian.PutUint32(comm[2:], uint32(s.frames))
	binary.BigEndian.PutUint16(comm[6:], uint16(s.bits))
	copy(comm[8:], aiffExtendedBytes(s.rate))
	if s.form == "AIFC" {
		comm = append(comm, []byte(s.comp)...)
		comm = append(comm, 4, 'n', 'o', 'n', 'e') // pstring name (padded below to an even size)
		comm = append(comm, 0)
	}
	ssnd := make([]byte, 8+s.ssndOff)
	binary.BigEndian.PutUint32(ssnd[0:], uint32(s.ssndOff))
	ssnd = append(ssnd, s.data...)
	// The declared SSND size stays that of the whole sound data even when the file is cut short.
	ssndChunk := chunk("SSND", ssnd)
	if s.short > 0 {
		ssndChunk = ssndChunk[:len(ssndChunk)-s.short]
	}
	var body []byte
	if s.junk {
		body = append(body, chunk("ANNO", []byte("odd"))...)
	}
	if s.ssndLast {
		body = append(body, ssndChunk...)
		body = append(body, chunk("COMM", comm)...)
	} else {
		body = append(body, chunk("COMM", comm)...)
		body = append(body, ssndChunk...)
	}
	form := s.form
	if form == "" {
		form = "AIFF"
	}
	out := []byte("FORM\x00\x00\x00\x00" + form)
	out = append(out, body...)
	binary.BigEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out
}

func encodeBE(samples []float32, channels, bytesPer int, le bool) []byte {
	var out []byte
	scale := float64(int64(1) << (8*uint(bytesPer) - 1))
	for _, v := range samples {
		for c := 0; c < channels; c++ {
			q := int64(math.Round(float64(v) * (scale - 1)))
			b := make([]byte, bytesPer)
			for i := 0; i < bytesPer; i++ {
				b[bytesPer-1-i] = byte(q >> (8 * uint(i)))
			}
			if le {
				for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
					b[i], b[j] = b[j], b[i]
				}
			}
			out = append(out, b...)
		}
	}
	return out
}

func writeFile(t *testing.T, dir, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func closeTo(t *testing.T, label string, got, want []float32, tol float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d samples, want %d", label, len(got), len(want))
	}
	for i := range got {
		if math.Abs(float64(got[i]-want[i])) > tol {
			t.Fatalf("%s: sample %d = %v, want %v", label, i, got[i], want[i])
		}
	}
}

// fakeHelper installs a script as enginex-avdec that answers with codec's EXAD header and mono PCM,
// the stream the real helper writes for an AAC/M4A/ALAC/Opus file. calls is a file the script
// appends to on every run, so a test can tell whether the helper was used at all.
func fakeHelper(t *testing.T, dir, codec string, sr int, pcm []float32) (calls string) {
	t.Helper()
	var buf bytes.Buffer
	var hdr [32]byte
	copy(hdr[0:4], "EXAD")
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(sr))
	binary.LittleEndian.PutUint32(hdr[8:12], 2)
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], codec)
	buf.Write(hdr[:])
	raw := make([]byte, 4*len(pcm))
	for i, v := range pcm {
		binary.LittleEndian.PutUint32(raw[4*i:], math.Float32bits(v))
	}
	buf.Write(raw)
	payload := writeFile(t, dir, "payload-"+codec+".bin", buf.Bytes())
	calls = filepath.Join(dir, "helper-calls-"+codec)
	script := writeFile(t, dir, "avdec-"+codec+".sh", []byte("#!/bin/sh\necho run >> '"+calls+"'\ncat '"+payload+"'\n"))
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", script)
	return calls
}

// noHelper hides every decoder helper, or skips the test on a host that has one in a fixed place.
func noHelper(t *testing.T) {
	t.Helper()
	t.Setenv("ENGINEX_AVDEC", "")
	t.Setenv("BGX_AVDEC", "")
	t.Setenv("PATH", t.TempDir())
	if FindAVDecBinary() != "" {
		t.Skip("this host has enginex-avdec in a fixed location")
	}
}

func fileMissing(p string) bool { _, err := os.Stat(p); return os.IsNotExist(err) }

// --- native AIFF ------------------------------------------------------------------------------

func TestDecodeAIFFVariants(t *testing.T) {
	mono := songFloat(2)[:20000]
	for _, tc := range []struct {
		name string
		spec aiffSpec
		data func() []byte
		tol  float64
	}{
		{"aiff_16_mono", aiffSpec{channels: 1, bits: 16, rate: 22050}, func() []byte { return encodeBE(mono, 1, 2, false) }, 1e-3},
		{"aiff_24_mono", aiffSpec{channels: 1, bits: 24, rate: 44100}, func() []byte { return encodeBE(mono, 1, 3, false) }, 1e-5},
		{"aiff_32_mono", aiffSpec{channels: 1, bits: 32, rate: 48000}, func() []byte { return encodeBE(mono, 1, 4, false) }, 1e-6},
		{"aiff_16_stereo_same_channels", aiffSpec{channels: 2, bits: 16, rate: 22050}, func() []byte { return encodeBE(mono, 2, 2, false) }, 1e-3},
		{"aiff_8_signed", aiffSpec{channels: 1, bits: 8, rate: 22050}, func() []byte { return encodeBE(mono, 1, 1, false) }, 2e-2},
		{"aiff_12_bit_left_justified", aiffSpec{channels: 1, bits: 12, rate: 22050}, func() []byte { return encodeBE(mono, 1, 2, false) }, 1e-3},
		{"aifc_none", aiffSpec{form: "AIFC", comp: "NONE", channels: 1, bits: 16, rate: 22050}, func() []byte { return encodeBE(mono, 1, 2, false) }, 1e-3},
		{"aifc_sowt_little_endian", aiffSpec{form: "AIFC", comp: "sowt", channels: 1, bits: 16, rate: 22050}, func() []byte { return encodeBE(mono, 1, 2, true) }, 1e-3},
		{"aiff_chunk_padding_and_ssnd_offset", aiffSpec{junk: true, ssndOff: 6, channels: 1, bits: 16, rate: 22050}, func() []byte { return encodeBE(mono, 1, 2, false) }, 1e-3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.spec.data = tc.data()
			tc.spec.frames = len(mono)
			a, err := DecodeAIFF(bytes.NewReader(tc.spec.bytes()))
			if err != nil {
				t.Fatal(err)
			}
			if a.Format != "aiff" || a.SampleRate != tc.spec.rate || a.Channels != tc.spec.channels || a.BitsPerSample != tc.spec.bits {
				t.Fatalf("audio: %s %d Hz %d ch %d bit", a.Format, a.SampleRate, a.Channels, a.BitsPerSample)
			}
			closeTo(t, tc.name, a.Samples, mono, tc.tol)
		})
	}
	// Float and unsigned 8-bit AIFC.
	f32 := make([]byte, 0, 4*len(mono))
	for _, v := range mono {
		f32 = binary.BigEndian.AppendUint32(f32, math.Float32bits(v))
	}
	a, err := DecodeAIFF(bytes.NewReader(aiffSpec{form: "AIFC", comp: "fl32", channels: 1, bits: 32, rate: 22050, frames: len(mono), data: f32}.bytes()))
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, "fl32", a.Samples, mono, 1e-7)
	raw := make([]byte, len(mono))
	for i, v := range mono {
		raw[i] = byte(math.Round(float64(v)*127) + 128)
	}
	a, err = DecodeAIFF(bytes.NewReader(aiffSpec{form: "AIFC", comp: "raw ", channels: 1, bits: 8, rate: 22050, frames: len(mono), data: raw}.bytes()))
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, "raw", a.Samples, mono, 2e-2)
}

func TestDecodeAIFFRefusesWhatItCannotRead(t *testing.T) {
	mono := songFloat(1)
	data := encodeBE(mono, 1, 2, false)
	good := aiffSpec{channels: 1, bits: 16, rate: 22050, frames: len(mono), data: data}
	// Not decodable here, but a helper might: ErrUnsupportedAudio, the cue to hand the file over.
	for name, spec := range map[string]aiffSpec{
		"ima4":             {form: "AIFC", comp: "ima4", channels: 1, bits: 16, rate: 22050, frames: len(mono), data: data},
		"ulaw":             {form: "AIFC", comp: "ulaw", channels: 1, bits: 16, rate: 22050, frames: len(mono), data: data},
		"ssnd_before_comm": {ssndLast: true, channels: 1, bits: 16, rate: 22050, frames: len(mono), data: data},
	} {
		if _, err := DecodeAIFF(bytes.NewReader(spec.bytes())); !errors.Is(err, ErrUnsupportedAudio) {
			t.Errorf("%s: %v, want ErrUnsupportedAudio", name, err)
		}
	}
	// Damaged: a plain error, never ErrUnsupportedAudio (a helper must not be asked to paper over it).
	cut := good
	cut.short = 1000
	badRate := good
	badRate.rate = 100
	zeroFrames := good
	zeroFrames.frames = 0
	for name, b := range map[string][]byte{
		"truncated":   cut.bytes(),
		"slow_rate":   badRate.bytes(),
		"zero_frames": zeroFrames.bytes(),
		"not_aiff":    []byte("RIFF\x00\x00\x00\x00WAVE"),
		"empty":       nil,
		"just_form":   []byte("FORM\x00\x00\x00\x04AIFF"),
	} {
		a, err := DecodeAIFF(bytes.NewReader(b))
		if err == nil || a != nil || errors.Is(err, ErrUnsupportedAudio) {
			t.Errorf("%s: audio=%v err=%v, want a plain decode error", name, a != nil, err)
		}
	}
}

// --- every format through AnalyzeLocalFile --------------------------------------------------------

func TestAnalyzeLocalFileDecodesEveryFormatInAnyLetterCase(t *testing.T) {
	dir := t.TempDir()
	song := testaudio.Song(8)
	songF := songFloat(8)
	var wavBuf, flacBuf bytes.Buffer
	wavBuf.Write(testaudio.WAV(song))
	if err := testaudio.FLAC(&flacBuf, song); err != nil {
		t.Fatal(err)
	}
	aiff16 := aiffSpec{channels: 1, bits: 16, rate: testaudio.Rate, frames: len(songF), data: encodeBE(songF, 1, 2, false)}.bytes()
	aifc := aiffSpec{form: "AIFC", comp: "sowt", channels: 1, bits: 16, rate: testaudio.Rate, frames: len(songF), data: encodeBE(songF, 1, 2, true)}.bytes()
	songUp := make([]float32, 0, 2*len(songF)) // the same 8 s at 44.1 kHz
	for _, v := range songF {
		songUp = append(songUp, v, v)
	}
	aiff24stereo := aiffSpec{channels: 2, bits: 24, rate: 44100, frames: len(songUp), data: encodeBE(songUp, 2, 3, false)}.bytes()

	// Native decoders: the file is read by Go alone, no helper is installed.
	noHelper(t)
	for _, tc := range []struct {
		name, format string
		rate         int
		body         []byte
	}{
		{"track.wav", "wav", testaudio.Rate, wavBuf.Bytes()},
		{"TRACK.WAV", "wav", testaudio.Rate, wavBuf.Bytes()},
		{"track.flac", "flac", testaudio.Rate, flacBuf.Bytes()},
		{"Track.FlAc", "flac", testaudio.Rate, flacBuf.Bytes()},
		{"track.aif", "aiff", testaudio.Rate, aiff16},
		{"TRACK.AIF", "aiff", testaudio.Rate, aiff16},
		{"track.aiff", "aiff", testaudio.Rate, aiff16},
		{"track.AIFF", "aiff", testaudio.Rate, aiff16},
		{"track.aifc", "aiff", testaudio.Rate, aifc},
		{"stereo24.aiff", "aiff", 44100, aiff24stereo},
		// The content decides, not the name: a WAV named .m4a decodes as the WAV it is.
		{"misnamed.m4a", "wav", testaudio.Rate, wavBuf.Bytes()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := writeFile(t, dir, tc.name, tc.body)
			a, res, err := AnalyzeLocalFile(p, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if a.Format != tc.format || a.SampleRate != tc.rate {
				t.Fatalf("decoded as %s at %d Hz", a.Format, a.SampleRate)
			}
			if math.Abs(res.BPM-120) > 3 || res.Duration < 7.9 || res.Duration > 8.1 || len(res.Beatgrid) < 2 {
				t.Fatalf("analysis: bpm %.2f, %.2f s, %d markers", res.BPM, res.Duration, len(res.Beatgrid))
			}
		})
	}

	// Ogg Vorbis (the generated fixture is 8 s, 16 kHz, stereo) and MP3 (silent frames).
	t.Run("track.OGG", func(t *testing.T) {
		a, err := DecodeLocalFile(writeFile(t, dir, "track.OGG", oggStereo(t)), nil)
		if err != nil || a.Format != "ogg" || a.SampleRate != 16000 || a.Duration() < 7.9 {
			t.Fatalf("ogg: %+v %v", a, err)
		}
	})
	t.Run("track.MP3", func(t *testing.T) {
		frames := bytes.Repeat(append([]byte{0xff, 0xfb, 0x90, 0}, make([]byte, 413)...), 200)
		a, err := DecodeLocalFile(writeFile(t, dir, "track.MP3", frames), nil)
		if err != nil || a.Format != "mp3" || a.SampleRate != 44100 || len(a.Samples) == 0 {
			t.Fatalf("mp3: %v %v", a, err)
		}
	})
}

// AAC/M4A/MP4, ALAC, raw AAC and Opus have no Go decoder: the libav helper reads them. The helper
// here is a script that answers with a known stream, which tests that those files are accepted by
// content, sent to the helper whatever their extension's case, and analyzed from what it returns.
func TestAnalyzeLocalFileSendsHelperFormatsToTheHelper(t *testing.T) {
	dir := t.TempDir()
	song := songFloat(8)
	mp4 := append([]byte{0, 0, 0, 0x14, 'f', 't', 'y', 'p', 'M', '4', 'A', ' ', 0, 0, 0, 0, 'M', '4', 'A', ' '}, make([]byte, 64)...)
	adts := append([]byte{0xff, 0xf1, 0x50, 0x80, 0x02, 0x1f, 0xfc}, make([]byte, 64)...)
	opus := append(append([]byte("OggS"), make([]byte, 24)...), append([]byte("OpusHead"), make([]byte, 40)...)...)
	for _, tc := range []struct {
		file, codec, format string
		body                []byte
	}{
		{"track.m4a", "aac", "aac", mp4},
		{"TRACK.M4A", "aac", "aac", mp4},
		{"track.mp4", "aac", "aac", mp4},
		{"track.alac", "alac", "alac", mp4},
		{"Track.ALAC", "alac", "alac", mp4},
		{"alac-in-m4a.m4a", "alac", "alac", mp4},
		{"track.aac", "aac", "aac", adts},
		{"TRACK.AAC", "aac", "aac", adts},
		{"track.opus", "opus", "ogg", opus},
		{"track.oga", "opus", "ogg", opus},
	} {
		t.Run(tc.file, func(t *testing.T) {
			calls := fakeHelper(t, t.TempDir(), tc.codec, testaudio.Rate, song)
			p := writeFile(t, dir, tc.file, tc.body)
			a, res, err := AnalyzeLocalFile(p, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if fileMissing(calls) {
				t.Fatal("the helper was not asked to decode the file")
			}
			if a.Format != tc.format || a.SampleRate != testaudio.Rate || math.Abs(res.BPM-120) > 3 || res.Duration < 7.9 {
				t.Fatalf("decoded as %s at %d Hz, bpm %.2f, %.2f s", a.Format, a.SampleRate, res.BPM, res.Duration)
			}
		})
	}
}

// Without the helper the formats that need it are refused with a message that names the format,
// the file and what is missing, and that errors.Is(ErrUnsupportedAudio) recognises.
func TestDecodeLocalFileRefusesHelperFormatsClearlyWhenNoHelperIsInstalled(t *testing.T) {
	noHelper(t)
	dir := t.TempDir()
	mp4 := append([]byte{0, 0, 0, 0x14, 'f', 't', 'y', 'p', 'M', '4', 'A', ' ', 0, 0, 0, 0, 'M', '4', 'A', ' '}, make([]byte, 64)...)
	for _, name := range []string{"song.m4a", "SONG.M4A", "song.alac"} {
		_, err := DecodeLocalFile(writeFile(t, dir, name, mp4), nil)
		if !errors.Is(err, ErrUnsupportedAudio) {
			t.Fatalf("%s: %v", name, err)
		}
		for _, want := range []string{"MP4/M4A", strings.ToLower(name), "enginex-avdec is not installed"} {
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(want)) {
				t.Errorf("%s: message %q lacks %q", name, err, want)
			}
		}
	}
	// Unknown content under an audio extension is refused the same way, not guessed.
	if _, err := DecodeLocalFile(writeFile(t, dir, "mystery.aac", []byte("this is not audio at all, just text")), nil); !errors.Is(err, ErrUnsupportedAudio) {
		t.Fatalf("mystery.aac: %v", err)
	}
	// An Opus stream in Ogg has no Go decoder either.
	opus := append(append([]byte("OggS"), make([]byte, 24)...), append([]byte("OpusHead"), make([]byte, 40)...)...)
	if _, err := DecodeLocalFile(writeFile(t, dir, "voice.opus", opus), nil); !errors.Is(err, ErrUnsupportedAudio) || !strings.Contains(err.Error(), "Opus") && !strings.Contains(err.Error(), "Ogg without Vorbis") {
		t.Fatalf("voice.opus: %v", err)
	}
}

// A damaged file of a format Go decodes is an error, not a job for the helper: libav would decode
// a truncated WAV up to the cut and a damaged track would pass as a shorter good one.
func TestDecodeLocalFileNeverHandsADamagedNativeFileToTheHelper(t *testing.T) {
	dir := t.TempDir()
	song := songFloat(8)
	calls := fakeHelper(t, t.TempDir(), "aac", testaudio.Rate, song)
	wav := testaudio.WAV(testaudio.Song(8))
	aiff := aiffSpec{channels: 1, bits: 16, rate: testaudio.Rate, frames: len(song), data: encodeBE(song, 1, 2, false)}.bytes()
	var flacBuf bytes.Buffer
	if err := testaudio.FLAC(&flacBuf, testaudio.Song(8)); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"cut.wav":  wav[:len(wav)-5001],
		"cut.aif":  aiff[:len(aiff)-5001],
		"cut.flac": flacBuf.Bytes()[:flacBuf.Len()-5001],
	} {
		if _, err := DecodeLocalFile(writeFile(t, dir, name, body), nil); err == nil || errors.Is(err, ErrUnsupportedAudio) {
			t.Errorf("%s: %v, want a plain decode error", name, err)
		}
	}
	if !fileMissing(calls) {
		t.Fatal("a damaged native file was handed to the helper")
	}
}

// The helper dying part-way is an error: PCM that stops early is never analyzed as a whole track.
func TestDecodeLocalFileRejectsAHelperThatFailsMidStream(t *testing.T) {
	dir := t.TempDir()
	var hdr [32]byte
	copy(hdr[0:4], "EXAD")
	binary.LittleEndian.PutUint32(hdr[4:8], testaudio.Rate)
	binary.LittleEndian.PutUint32(hdr[8:12], 2)
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], "alac")
	payload := writeFile(t, dir, "p.bin", append(hdr[:], make([]byte, 4*1000)...))
	script := writeFile(t, dir, "bad.sh", []byte("#!/bin/sh\ncat '"+payload+"'\necho 'decoder died' >&2\nexit 1\n"))
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", script)
	mp4 := append([]byte{0, 0, 0, 0x14, 'f', 't', 'y', 'p', 'M', '4', 'A', ' ', 0, 0, 0, 0, 'M', '4', 'A', ' '}, make([]byte, 64)...)
	a, err := DecodeLocalFile(writeFile(t, dir, "x.m4a", mp4), nil)
	if err == nil || a != nil || !strings.Contains(err.Error(), "decoder died") {
		t.Fatalf("audio=%v err=%v", a != nil, err)
	}
}

// Without the helper an AIFF still streams (BeatGridX mode): it is decoded in Go, whole.
func TestOpenStreamReadsAIFFWithoutTheHelper(t *testing.T) {
	noHelper(t)
	song := songFloat(6)
	p := writeFile(t, t.TempDir(), "s.aiff", aiffSpec{channels: 1, bits: 16, rate: testaudio.Rate, frames: len(song), data: encodeBE(song, 1, 2, false)}.bytes())
	s, err := OpenStream(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if m := s.Meta(); m.Format != "aiff" || m.SampleRate != testaudio.Rate {
		t.Fatalf("meta %+v", m)
	}
	var got []float32
	buf := make([]float32, 4096)
	for {
		n, err := s.ReadMono(buf)
		got = append(got, buf[:n]...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	closeTo(t, "stream", got, song, 1e-3)
	// And the whole-file analysis agrees with the streamed one.
	if _, res, err := AnalyzeLocalFile(p, Options{}); err != nil || math.Abs(res.BPM-120) > 3 {
		t.Fatalf("analysis: %v %v", res, err)
	}
}

// The existing whole-file analysis keeps its decoders: AIFF and M4A are not its formats, so a cloud
// import of one still takes the metadata route instead of being analyzed.
func TestAnalyzeFileKeepsItsNativeOnlyDecoders(t *testing.T) {
	song := songFloat(6)
	p := writeFile(t, t.TempDir(), "s.aiff", aiffSpec{channels: 1, bits: 16, rate: testaudio.Rate, frames: len(song), data: encodeBE(song, 1, 2, false)}.bytes())
	if _, _, err := AnalyzeFile(p, Options{}); err == nil || !strings.Contains(err.Error(), "unsupported audio format") {
		t.Fatalf("AnalyzeFile on an AIFF: %v", err)
	}
}

// A DSP grid measured on libav's PCM is moved onto Engine's playback timeline, as BeatGridX's is. Engine
// trims an AAC's priming twice when the file has an edit list (AudioTimeline rule mp4_aac_elst_engine_double_trim),
// so the same audio from such an M4A has its first beat earlier than from a WAV; a file with no such
// rule (WAV, ALAC, an AAC without an edit list) keeps the grid it was measured at.
func TestAnalyzeLocalFileAlignsHelperGridsToEngineTimeline(t *testing.T) {
	dir := t.TempDir()
	song := songFloat(8)
	fakeHelper(t, t.TempDir(), "aac", testaudio.Rate, song)

	_, wavRes, err := AnalyzeLocalFile(writeFile(t, dir, "plain.wav", testaudio.WAV(testaudio.Song(8))), Options{})
	if err != nil {
		t.Fatal(err)
	}
	withElst := buildTestMP4(buildAudioTrak("mp4a", testaudio.Rate, testaudio.Rate, makeELSTv0([][3]uint32{{1000, 1024, 0x00010000}})))
	p := writeFile(t, dir, "edit-list.m4a", withElst)
	tl, err := ProbeTimeline(p)
	if err != nil || !tl.Exact || tl.FFmpegToEngineSamples != -1024 {
		t.Fatalf("fixture timeline: %+v %v; the test needs an exact -1024 sample shift", tl, err)
	}
	a, res, err := AnalyzeLocalFile(p, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if a.Decoder != "avdec" {
		t.Fatalf("decoder %q", a.Decoder)
	}
	period := 60 / wavRes.BPM
	want := math.Mod(wavRes.FirstBeat+tl.FFmpegToEngineSec+period, period)
	if math.Abs(res.BPM-wavRes.BPM) > 0.01 || math.Abs(res.FirstBeat-want) > 0.001 || res.FirstBeat == wavRes.FirstBeat {
		t.Fatalf("first beat %.4f s (bpm %.3f); the WAV's %.4f s moved by %.4f s should be %.4f s (bpm %.3f)", res.FirstBeat, res.BPM, wavRes.FirstBeat, tl.FFmpegToEngineSec, want, wavRes.BPM)
	}
	m := res.Beatgrid
	if len(m) != 2 || math.Abs(m[0].SampleOffset-(res.FirstBeat*float64(res.SampleRate)-4*60*float64(res.SampleRate)/res.BPM)) > 1 || m[1].SampleOffset < float64(res.TotalSamples) {
		t.Fatalf("grid anchors: %+v for first beat %.4f, %d samples", m, res.FirstBeat, res.TotalSamples)
	}

	// No edit list, ALAC and the plain ftyp-only file: the grid stays where it was measured.
	for name, body := range map[string][]byte{
		"no-elst.m4a": buildTestMP4(buildAudioTrak("mp4a", testaudio.Rate, testaudio.Rate, nil)),
		"alac.m4a":    buildTestMP4(buildAudioTrak("alac", testaudio.Rate, testaudio.Rate, makeELSTv0([][3]uint32{{1000, 1024, 0x00010000}}))),
		"bare.m4a":    ftypM4Atest(),
	} {
		_, r, err := AnalyzeLocalFile(writeFile(t, dir, name, body), Options{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if math.Abs(r.FirstBeat-wavRes.FirstBeat) > 0.001 {
			t.Errorf("%s: first beat %.4f, want %.4f (no shift applies)", name, r.FirstBeat, wavRes.FirstBeat)
		}
	}
}

func ftypM4Atest() []byte {
	return append([]byte{0, 0, 0, 0x14, 'f', 't', 'y', 'p', 'M', '4', 'A', ' ', 0, 0, 0, 0, 'M', '4', 'A', ' '}, make([]byte, 64)...)
}
