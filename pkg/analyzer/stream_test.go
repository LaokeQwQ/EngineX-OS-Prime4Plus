package analyzer

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

func TestAnalyzeStreamMatchesBatchWAVAndFLAC(t *testing.T) {
	song := testaudio.Song(16)
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "song.wav")
	if err := os.WriteFile(wavPath, testaudio.WAV(song), 0o644); err != nil {
		t.Fatal(err)
	}
	var flacBuf bytes.Buffer
	if err := testaudio.FLAC(&flacBuf, song); err != nil {
		t.Fatal(err)
	}
	flacPath := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(flacPath, flacBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	refAudio, refRes, err := AnalyzeFile(wavPath, Options{})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, path, wantFmt string
	}{
		{"wav", wavPath, "wav"},
		{"flac", flacPath, "flac"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := OpenStream(tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var seen int64
			res, meta, err := AnalyzeStream(s, StreamAnalyzeOptions{
				OnChunk: func(c []float32) error {
					seen += int64(len(c))
					return nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if meta.Format != tc.wantFmt {
				t.Fatalf("format = %q, want %q", meta.Format, tc.wantFmt)
			}
			if res.TotalSamples != int64(len(refAudio.Samples)) || seen != res.TotalSamples {
				t.Fatalf("samples=%d seen=%d want %d", res.TotalSamples, seen, len(refAudio.Samples))
			}
			if res.Key.Name != refRes.Key.Name || res.Key.Camelot != refRes.Key.Camelot {
				t.Fatalf("key = %+v, want %+v", res.Key, refRes.Key)
			}
			if math.Abs(res.Loudness-refRes.Loudness) > 1e-4 {
				t.Fatalf("loudness = %.6f, want %.6f", res.Loudness, refRes.Loudness)
			}
			if len(res.Overview) != OverviewEntries || len(res.Waveform) != len(refRes.Waveform) {
				t.Fatalf("waveform len=%d want %d, overview=%d", len(res.Waveform), len(refRes.Waveform), len(res.Overview))
			}
			var maxWaveDiff int
			for i := range res.Waveform {
				a, b := res.Waveform[i], refRes.Waveform[i]
				for _, d := range []int{
					int(a.LowValue) - int(b.LowValue),
					int(a.MidValue) - int(b.MidValue),
					int(a.HighValue) - int(b.HighValue),
				} {
					if d < 0 {
						d = -d
					}
					if d > maxWaveDiff {
						maxWaveDiff = d
					}
				}
			}
			if maxWaveDiff > 2 {
				t.Fatalf("streaming vs batch waveform max diff = %d (>2)", maxWaveDiff)
			}
		})
	}
}

func writeFakeEXADPayload(t *testing.T, dir, name string, sr, samples int) string {
	t.Helper()
	var buf bytes.Buffer
	var hdr [32]byte
	copy(hdr[0:4], "EXAD")
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(sr))
	binary.LittleEndian.PutUint32(hdr[8:12], 2)
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], "aac")
	buf.Write(hdr[:])
	pcm := make([]byte, samples*4)
	for i := 0; i < samples; i++ {
		v := float32(0.25 * math.Sin(2*math.Pi*440*float64(i)/float64(sr)))
		binary.LittleEndian.PutUint32(pcm[i*4:i*4+4], math.Float32bits(v))
	}
	buf.Write(pcm)
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAVDecMidStreamFailureAbortsAnalysis(t *testing.T) {
	dir := t.TempDir()
	// Both a non-multiple (5s = 220500) and an exact 16384-buffer multiple (12*16384 = 196608, ~4.45s)
	for _, tc := range []struct {
		name    string
		samples int
	}{
		{"partial_last_read", 44100 * 5},
		{"exact_chunk_boundary", 16384 * 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := writeFakeEXADPayload(t, dir, tc.name+".bin", 44100, tc.samples)
			script := filepath.Join(dir, tc.name+".sh")
			body := "#!/bin/sh\ncat \"" + payload + "\"\necho \"avdec simulated mid-stream failure\" >&2\nexit 1\n"
			if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ENGINEX_AVDEC", script)
			dummyAudio := filepath.Join(dir, "dummy.m4a")
			if err := os.WriteFile(dummyAudio, []byte("dummy"), 0o644); err != nil {
				t.Fatal(err)
			}

			s, err := OpenAVDecFramed(dummyAudio, 0, nil)
			if err != nil {
				t.Fatalf("OpenAVDecFramed: %v", err)
			}
			res, _, aerr := AnalyzeStream(s, StreamAnalyzeOptions{})
			cerr := s.Close()
			if aerr == nil {
				t.Fatalf("AnalyzeStream silently succeeded on non-zero helper exit (dur=%.2fs, closeErr=%v)", res.Duration, cerr)
			}
			if !strings.Contains(aerr.Error(), "avdec simulated mid-stream failure") {
				t.Fatalf("error %q missing stderr snippet", aerr.Error())
			}
			// Idempotent Close must stay safe and not hang or panic.
			_ = s.Close()
		})
	}
}

func TestAVDecSuccessAndEarlyClose(t *testing.T) {
	dir := t.TempDir()
	payload := writeFakeEXADPayload(t, dir, "ok.bin", 44100, 44100*5)
	dummyAudio := filepath.Join(dir, "dummy.m4a")
	if err := os.WriteFile(dummyAudio, []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}

	okScript := filepath.Join(dir, "ok.sh")
	if err := os.WriteFile(okScript, []byte("#!/bin/sh\ncat \""+payload+"\"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", okScript)
	s, err := OpenAVDecFramed(dummyAudio, 0, nil)
	if err != nil {
		t.Fatalf("OpenAVDecFramed ok: %v", err)
	}
	res, _, aerr := AnalyzeStream(s, StreamAnalyzeOptions{})
	if aerr != nil {
		t.Fatalf("AnalyzeStream ok: %v", aerr)
	}
	if res.TotalSamples != 44100*5 {
		t.Fatalf("TotalSamples = %d, want %d", res.TotalSamples, 44100*5)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close ok: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close ok: %v", err)
	}

	// Early Close before EOF must kill and reap promptly without error.
	hangScript := filepath.Join(dir, "hang.sh")
	if err := os.WriteFile(hangScript, []byte("#!/bin/sh\ncat \""+payload+"\"\nsleep 30\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", hangScript)
	s2, err := OpenAVDecFramed(dummyAudio, 0, nil)
	if err != nil {
		t.Fatalf("OpenAVDecFramed hang: %v", err)
	}
	buf := make([]float32, 1024)
	if n, err := s2.ReadMono(buf); err != nil || n == 0 {
		t.Fatalf("initial ReadMono = (%d, %v)", n, err)
	}
	t0 := time.Now()
	if err := s2.Close(); err != nil {
		t.Fatalf("early Close: %v", err)
	}
	if time.Since(t0) > 5*time.Second {
		t.Fatalf("early Close took too long: %v", time.Since(t0))
	}
	if err := s2.Close(); err != nil {
		t.Fatalf("second early Close: %v", err)
	}
}

func TestStreamEXA2FrameHintKeepsPCMAligned(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		n    uint64
		want int64
	}{
		{"valid", 78901, 78901}, {"oversized", 1<<48 + 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(dir, "helper-"+tc.name)
			payload := filepath.Join(dir, "audio-"+tc.name)
			h := make([]byte, 48)
			copy(h, "EXA2")
			binary.LittleEndian.PutUint32(h[4:], 48000)
			binary.LittleEndian.PutUint32(h[8:], 1)
			binary.LittleEndian.PutUint32(h[12:], 16)
			copy(h[16:], "aac")
			binary.LittleEndian.PutUint64(h[32:], tc.n)
			binary.LittleEndian.PutUint32(h[40:], math.Float32bits(-0.25))
			binary.LittleEndian.PutUint32(h[44:], 0x7fc00000)
			if err := os.WriteFile(payload, h, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec cat \""+payload+"\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ENGINEX_AVDEC", bin)
			s, err := OpenAVDecFramed("placeholder.m4a", 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var pcm [2]float32
			if n, err := s.ReadMono(pcm[:]); err != nil || n != 2 || pcm != [2]float32{-0.25, 0} {
				t.Fatalf("PCM: n=%d values=%v err=%v", n, pcm, err)
			}
			if got := s.Meta().TotalFramesHint; got != tc.want {
				t.Fatalf("hint = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestStreamNativeMP3PublishesOverviewWithCount(t *testing.T) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not available to generate fixture")
	}
	path := filepath.Join(t.TempDir(), "track.mp3")
	if out, err := exec.Command(bin, "-v", "error", "-f", "lavfi", "-i", "sine=duration=5:sample_rate=44100", "-c:a", "libmp3lame", path).CombinedOutput(); err != nil {
		t.Fatalf("generate MP3: %v: %s", err, out)
	}
	s, err := openNativeStream(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	n := 0
	r, meta, err := AnalyzeStream(s, StreamAnalyzeOptions{SkipKey: true, OnOverview: func(b []byte) error {
		n += len(b)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if meta.TotalFramesHint < int64(r.TotalSamples) || meta.TotalFramesHint > int64(r.TotalSamples)+4*1152 || n == 0 {
		t.Fatalf("hint=%d decoded=%d progressive bytes=%d", meta.TotalFramesHint, r.TotalSamples, n)
	}
}

func TestSTFTRealPackedMatchesComplex(t *testing.T) {
	const n = 256
	const hop = 128
	x := make([]float32, n+hop/2)
	for i := range x {
		x[i] = float32(0.5*math.Sin(2*math.Pi*440*float64(i)/11025.0) + 0.3*math.Cos(2*math.Pi*1230*float64(i)/11025.0))
	}
	st := newSTFT(n, hop)
	fullFFT := newFFT(n)
	buf := make([]complex128, n)
	for frameIdx := 0; frameIdx < 2; frameIdx++ {
		got := st.frame(x, frameIdx)
		off := frameIdx * hop
		for j := 0; j < n; j++ {
			v := 0.0
			if off+j < len(x) {
				v = float64(x[off+j])
			}
			buf[j] = complex(v*st.window[j], 0)
		}
		fullFFT.transform(buf)
		for k := 0; k <= n/2; k++ {
			want := math.Hypot(real(buf[k]), imag(buf[k]))
			if diff := math.Abs(got[k] - want); diff > 1e-9 {
				t.Fatalf("frame %d bin %d: got %.12f want %.12f (diff=%.3e)", frameIdx, k, got[k], want, diff)
			}
		}
	}
}

func TestAnalyzeStreamSkipWaveformMatchesOverviewAndBandPeaks(t *testing.T) {
	song := testaudio.Song(16)
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "song.wav")
	if err := os.WriteFile(wavPath, testaudio.WAV(song), 0o644); err != nil {
		t.Fatal(err)
	}
	sFull, err := OpenStream(wavPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sFull.Close()
	full, _, err := AnalyzeStream(sFull, StreamAnalyzeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	sFast, err := OpenStream(wavPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sFast.Close()
	fast, _, err := AnalyzeStream(sFast, StreamAnalyzeOptions{SkipWaveform: true})
	if err != nil {
		t.Fatal(err)
	}

	if fast.Waveform != nil {
		t.Fatalf("expected nil Waveform when SkipWaveform=true, got len=%d", len(fast.Waveform))
	}
	if fast.Key != full.Key || math.Abs(fast.Loudness-full.Loudness) > 1e-9 || fast.BandPeaks != full.BandPeaks {
		t.Fatalf("scalar mismatch: fast=(key=%+v loud=%v peaks=%v) full=(key=%+v loud=%v peaks=%v)",
			fast.Key, fast.Loudness, fast.BandPeaks, full.Key, full.Loudness, full.BandPeaks)
	}
	full.Beatgrid = []BeatMarker{{SampleOffset: 0, BeatNumber: 0, NumBeats: 8}, {SampleOffset: 4 * 44100, BeatNumber: 8, NumBeats: 0}}
	fast.Beatgrid = full.Beatgrid
	tFull, ovFull, btFull := PerformanceBlobsRaw(full)
	tFast, ovFast, btFast := PerformanceBlobsRaw(fast)
	if !bytes.Equal(tFast, tFull) || !bytes.Equal(ovFast, ovFull) || !bytes.Equal(btFast, btFull) {
		t.Fatalf("PerformanceBlobsRaw diverged between SkipWaveform=true and false")
	}
}

func TestOpenFFmpegStreamReportsMonoChannels(t *testing.T) {
	const sr = 48000
	const frames = 2400
	pcmBytes := make([]byte, frames*4)
	for i := 0; i < frames; i++ {
		binary.LittleEndian.PutUint32(pcmBytes[i*4:], math.Float32bits(0.25))
	}

	for _, tc := range []struct {
		name     string
		targetSR int
		probe    string
	}{
		{name: "stereo_ffprobe", probe: "sample_rate=48000\nchannels=2\ncodec_name=aac\nduration=0.05\n"},
		{name: "multichannel_ffprobe", probe: "sample_rate=48000\nchannels=6\ncodec_name=flac\nduration=0.05\n"},
		{name: "default_without_ffprobe", targetSR: sr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			pcmPath := filepath.Join(dir, "mono.f32le")
			if err := os.WriteFile(pcmPath, pcmBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			argsLog := filepath.Join(dir, "args.txt")
			helperScript(t, filepath.Join(dir, "ffmpeg"), "printf '%s\\n' \"$@\" > \""+argsLog+"\"\nexec /bin/cat \""+pcmPath+"\"")
			if tc.probe != "" {
				helperScript(t, filepath.Join(dir, "ffprobe"), "printf '"+tc.probe+"'")
			}
			audioPath := filepath.Join(dir, "stereo.m4a")
			if err := os.WriteFile(audioPath, []byte("stub"), 0o600); err != nil {
				t.Fatal(err)
			}

			s, err := OpenFFmpegStream(audioPath, tc.targetSR, nil)
			if err != nil {
				t.Fatalf("OpenFFmpegStream: %v", err)
			}
			defer s.Close()

			meta := s.Meta()
			if meta.SampleRate != sr || meta.Channels != 1 || meta.Decoder != "ffmpeg" {
				t.Fatalf("Meta() = %+v, want sr=%d channels=1 decoder=ffmpeg", meta, sr)
			}
			buf := make([]float32, frames+64)
			var got int
			for {
				n, rerr := s.ReadMono(buf[got:])
				got += n
				if rerr != nil {
					break
				}
			}
			if got != frames {
				t.Fatalf("decoded %d mono samples, want %d", got, frames)
			}
			rawArgs, err := os.ReadFile(argsLog)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(rawArgs), "\n-ac\n1\n") {
				t.Fatalf("ffmpeg args missing -ac 1: %q", string(rawArgs))
			}
		})
	}
}
