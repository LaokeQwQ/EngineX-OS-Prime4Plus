package beatgrid

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

func synthRampKicks(sr int, bpm0, bpm1, dur float64) []float32 {
	r := rand.New(rand.NewSource(77))
	n := int(dur * float64(sr))
	x := make([]float32, n)
	t := 0.35
	idx := 0
	for t < dur-0.5 {
		frac := t / dur
		bpm := bpm0 + (bpm1-bpm0)*frac
		s0 := int(math.Ceil(t * float64(sr)))
		ph := 0.0
		amp := 0.72
		if idx%4 == 0 {
			amp = 0.90
		}
		for k := 0; k < int(0.18*float64(sr)) && s0+k < n; k++ {
			tk := float64(k) / float64(sr)
			f := 48 + 110*math.Exp(-tk/0.025)
			ph += 2 * math.Pi * f / float64(sr)
			v := amp * math.Exp(-tk/0.085) * math.Sin(ph)
			if k < sr/1000 {
				v += 0.25 * (r.Float64()*2 - 1)
			}
			x[s0+k] += float32(v)
		}
		t += 60.0 / bpm
		idx++
	}
	return x
}

func writeWAV16Stereo(path string, sr int, mono []float32) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dataBytes := uint32(len(mono) * 4)
	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 36+dataBytes)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1)
	binary.LittleEndian.PutUint16(hdr[22:24], 2)
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sr))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sr*4))
	binary.LittleEndian.PutUint16(hdr[32:34], 4)
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataBytes)
	if _, err := f.Write(hdr[:]); err != nil {
		return err
	}
	buf := make([]byte, len(mono)*4)
	for i, v := range mono {
		iv := int(math.Round(float64(v) * 32767.0))
		if iv > 32767 {
			iv = 32767
		} else if iv < -32768 {
			iv = -32768
		}
		u := uint16(int16(iv))
		binary.LittleEndian.PutUint16(buf[i*4:], u)
		binary.LittleEndian.PutUint16(buf[i*4+2:], u)
	}
	_, err = f.Write(buf)
	return err
}

func TestStreamChunkedMatchesSingleWindowAndHandlesFluidAndSilence(t *testing.T) {
	restore := SetOverrideModelPath(filepath.Join(t.TempDir(), "none.ebgw"))
	defer restore()

	// 1. Multi-chunk streaming (small core=512, halo=128) matches single-window on 128 BPM track.
	x, _ := synthKicks(44100, 128, 0.3, 30, 11)
	full, err := Analyze(x, 44100, Options{ChunkFrames: 8192, HaloFrames: 512})
	if err != nil {
		t.Fatalf("full Analyze: %v", err)
	}
	chunked, err := Analyze(x, 44100, Options{ChunkFrames: 512, HaloFrames: 128})
	if err != nil {
		t.Fatalf("chunked Analyze: %v", err)
	}
	if math.Abs(full.Grid.BPM-128) > 0.2 || math.Abs(chunked.Grid.BPM-full.Grid.BPM) > 0.2 {
		t.Fatalf("BPM mismatch: full=%.3f chunked=%.3f", full.Grid.BPM, chunked.Grid.BPM)
	}
	if f := matchFrac(full.Grid.Beats, chunked.Grid.Beats, 0.015); f < 0.98 {
		t.Fatalf("chunked beat parity F15=%.3f (<0.98)", f)
	}
	if full.Grid.Mode != "constant" || len(full.Grid.Markers) != 2 {
		t.Fatalf("constant track markers=%d mode=%s", len(full.Grid.Markers), full.Grid.Mode)
	}

	// 2. Fluid tempo ramp (120 -> 128 BPM over 36 s) emits fluid mode with strictly increasing anchors.
	ramp := synthRampKicks(44100, 120, 128, 36)
	rRes, err := Analyze(ramp, 44100, Options{})
	if err != nil {
		t.Fatalf("fluid Analyze: %v", err)
	}
	if rRes.Grid.Mode != "fluid" || len(rRes.Grid.Markers) < 3 {
		t.Fatalf("expected fluid grid with >=3 anchors, got mode=%s anchors=%d bpm=%.2f",
			rRes.Grid.Mode, len(rRes.Grid.Markers), rRes.Grid.BPM)
	}
	for i := 1; i < len(rRes.Grid.Markers); i++ {
		if !(rRes.Grid.Markers[i].Time > rRes.Grid.Markers[i-1].Time) || rRes.Grid.Markers[i].Beat <= rRes.Grid.Markers[i-1].Beat {
			t.Fatalf("non-monotone fluid anchors at %d: %+v", i, rRes.Grid.Markers[i-1:i+1])
		}
	}

	// 3. Silence returns ErrNoGrid cleanly.
	if _, err := Analyze(make([]float32, 44100*12), 44100, Options{}); !errors.Is(err, ErrNoGrid) {
		t.Fatalf("silence err = %v, want ErrNoGrid", err)
	}

	// 4. Mid-stream tick cancellation stops immediately.
	wantErr := errors.New("stop-now")
	calls := 0
	_, err = Analyze(x, 44100, Options{
		Tick: func() error {
			calls++
			if calls >= 3 {
				return wantErr
			}
			return nil
		},
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("cancel err = %v, want %v", err, wantErr)
	}
}

func TestAnalyzeFileAllFormatsAndAudioTimelineAlignment(t *testing.T) {
	restore := SetOverrideModelPath(filepath.Join(t.TempDir(), "none.ebgw"))
	defer restore()

	dir := t.TempDir()
	x, _ := synthKicks(44100, 128, 0.35, 16, 21)
	wavPath := filepath.Join(dir, "track.wav")
	if err := writeWAV16Stereo(wavPath, 44100, x); err != nil {
		t.Fatal(err)
	}
	var flacBuf bytes.Buffer
	if err := testaudio.FLAC(&flacBuf, testaudio.Song(16)); err != nil {
		t.Fatal(err)
	}
	flacPath := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(flacPath, flacBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	wRes, err := AnalyzeFile(wavPath, Options{AlignEngine: true})
	if err != nil {
		t.Fatalf("AnalyzeFile wav: %v", err)
	}
	if math.Abs(wRes.Grid.BPM-128) > 0.3 || !wRes.Timeline.Exact || wRes.Timeline.FFmpegToEngineSamples != 0 {
		t.Fatalf("wav result: bpm=%.2f timeline=%+v", wRes.Grid.BPM, wRes.Timeline)
	}
	fRes, err := AnalyzeFile(flacPath, Options{AlignEngine: true})
	if err != nil {
		t.Fatalf("AnalyzeFile flac: %v", err)
	}
	if math.Abs(fRes.Grid.BPM-120) > 0.5 || !fRes.Timeline.Exact {
		t.Fatalf("flac result: bpm=%.2f timeline=%+v", fRes.Grid.BPM, fRes.Timeline)
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not on PATH; skipping M4A/MP3/ALAC/OGG/AIFF transcode matrix")
	}

	// Transcode the same 128 BPM track into MP3, M4A (AAC with elst=1024), ALAC, OGG, AIFF.
	targets := []struct {
		name      string
		args      []string
		wantExact bool
		wantShift int64
	}{
		{"mp3", []string{"-c:a", "libmp3lame", "-b:a", "192k", filepath.Join(dir, "track.mp3")}, true, 0},
		{"m4a_aac", []string{"-c:a", "aac", "-b:a", "192k", filepath.Join(dir, "track.m4a")}, true, -1024},
		{"m4a_alac", []string{"-c:a", "alac", filepath.Join(dir, "track_alac.m4a")}, true, 0},
		{"ogg", []string{"-c:a", "libvorbis", filepath.Join(dir, "track.ogg")}, true, 0},
		{"aiff", []string{filepath.Join(dir, "track.aiff")}, true, 0},
	}
	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			outPath := tc.args[len(tc.args)-1]
			cmd := exec.Command("ffmpeg", append([]string{"-v", "error", "-y", "-i", wavPath}, tc.args...)...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg %s: %v (%s)", tc.name, err, string(out))
			}
			res, err := AnalyzeFile(outPath, Options{AlignEngine: true})
			if err != nil {
				t.Fatalf("AnalyzeFile(%s): %v", tc.name, err)
			}
			if math.Abs(res.Grid.BPM-128) > 0.4 {
				t.Fatalf("%s BPM = %.2f, want ~128", tc.name, res.Grid.BPM)
			}
			if res.Timeline.Exact != tc.wantExact {
				t.Fatalf("%s Timeline.Exact = %v, want %v (%+v)", tc.name, res.Timeline.Exact, tc.wantExact, res.Timeline)
			}
			if tc.wantShift != 0 && res.Timeline.FFmpegToEngineSamples != tc.wantShift {
				t.Fatalf("%s FFmpegToEngineSamples = %d, want %d (%+v)", tc.name, res.Timeline.FFmpegToEngineSamples, tc.wantShift, res.Timeline)
			}
			if tc.wantShift != 0 && !res.TimelineApplied {
				t.Fatalf("%s expected TimelineApplied=true", tc.name)
			}
		})
	}
	_ = analyzer.FindAVDecBinary()
}

func writeFakeEXADFromMono(t *testing.T, dir, name string, sr int, mono []float32) string {
	t.Helper()
	var buf bytes.Buffer
	var hdr [32]byte
	copy(hdr[0:4], "EXAD")
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(sr))
	binary.LittleEndian.PutUint32(hdr[8:12], 2)
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], "aac")
	buf.Write(hdr[:])
	pcm := make([]byte, len(mono)*4)
	for i, v := range mono {
		binary.LittleEndian.PutUint32(pcm[i*4:i*4+4], math.Float32bits(v))
	}
	buf.Write(pcm)
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func makeMP4Box(typ string, body []byte) []byte {
	out := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	copy(out[4:8], typ)
	copy(out[8:], body)
	return out
}

func TestAnalyzeFileSkipsShiftWhenTimelineNotExactAndAbortsOnHelperFail(t *testing.T) {
	dir := t.TempDir()
	// Synthesize a 16s 128 BPM track with first beat at 0.50s.
	const sr = 44100
	mono := synthRampKicks(sr, 128.0, 128.0, 16)
	payload := writeFakeEXADFromMono(t, dir, "pcm.bin", sr, mono)

	// Build an MP4 with a leading empty edit (-1) followed by media_time=1024:
	// ProbeTimeline returns FFmpegToEngineSamples=-1024 (non-zero!) with Exact=false.
	elstBody := make([]byte, 8+24)
	binary.BigEndian.PutUint32(elstBody[4:8], 2)
	// Entry 0: empty edit (media_time = -1)
	binary.BigEndian.PutUint32(elstBody[8:12], 1000)
	binary.BigEndian.PutUint32(elstBody[12:16], 0xffffffff)
	binary.BigEndian.PutUint32(elstBody[16:20], 0x00010000)
	// Entry 1: media_time = 1024, unit rate
	binary.BigEndian.PutUint32(elstBody[20:24], 44100)
	binary.BigEndian.PutUint32(elstBody[24:28], 1024)
	binary.BigEndian.PutUint32(elstBody[28:32], 0x00010000)
	edts := makeMP4Box("edts", makeMP4Box("elst", elstBody))

	mdhdBody := make([]byte, 24)
	binary.BigEndian.PutUint32(mdhdBody[12:16], sr)
	hdlrBody := make([]byte, 24)
	copy(hdlrBody[8:12], "soun")
	mp4aEntry := make([]byte, 36)
	binary.BigEndian.PutUint32(mp4aEntry[0:4], 36)
	copy(mp4aEntry[4:8], "mp4a")
	binary.BigEndian.PutUint16(mp4aEntry[32:34], sr)
	stsdBody := append(make([]byte, 8), mp4aEntry...)
	binary.BigEndian.PutUint32(stsdBody[4:8], 1)

	mdia := makeMP4Box("mdia", append(append(makeMP4Box("mdhd", mdhdBody), makeMP4Box("hdlr", hdlrBody)...), makeMP4Box("minf", makeMP4Box("stbl", makeMP4Box("stsd", stsdBody)))...))
	trak := makeMP4Box("trak", append(edts, mdia...))
	mp4Bytes := append(makeMP4Box("ftyp", []byte("M4A \x00\x00\x00\x00M4A ")), makeMP4Box("moov", trak)...)
	m4aPath := filepath.Join(dir, "inexact.m4a")
	if err := os.WriteFile(m4aPath, mp4Bytes, 0o644); err != nil {
		t.Fatal(err)
	}

	okHelper := filepath.Join(dir, "ok-avdec.sh")
	if err := os.WriteFile(okHelper, []byte("#!/bin/sh\ncat \""+payload+"\"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", okHelper)

	resAligned, err := AnalyzeFile(m4aPath, Options{AlignEngine: true})
	if err != nil {
		t.Fatalf("AnalyzeFile ok: %v", err)
	}
	if resAligned.Timeline.Exact {
		t.Fatalf("expected Exact=false for empty-edit MP4, got %+v", resAligned.Timeline)
	}
	if resAligned.Timeline.FFmpegToEngineSec == 0 {
		t.Fatalf("expected non-zero informational FFmpegToEngineSec, got %+v", resAligned.Timeline)
	}
	if resAligned.TimelineApplied {
		t.Fatalf("TimelineApplied must stay false when Timeline.Exact is false")
	}

	// Now verify a failing helper after writing >=4s PCM aborts AnalyzeFile with an error.
	failHelper := filepath.Join(dir, "fail-avdec.sh")
	if err := os.WriteFile(failHelper, []byte("#!/bin/sh\ncat \""+payload+"\"\necho \"corrupt m4a frame\" >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", failHelper)
	if _, err := AnalyzeFile(m4aPath, Options{AlignEngine: true}); err == nil || !strings.Contains(err.Error(), "corrupt m4a frame") {
		t.Fatalf("AnalyzeFile should fail on non-zero avdec exit with stderr, got: %v", err)
	}
}

func TestStreamAnalyzerCloseStopsMultiWorkerGoroutines(t *testing.T) {
	// Warm up default model before measuring goroutines.
	if _, err := DefaultModel(); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	base := runtime.NumGoroutine()

	for i := 0; i < 4; i++ {
		sa, err := NewStreamAnalyzer(44100, Options{Workers: 2})
		if err != nil {
			t.Fatal(err)
		}
		if err := sa.Push(make([]float32, 44100)); err != nil {
			sa.Close()
			t.Fatal(err)
		}
		// Abort without calling Finish; Close must tear down all worker + collector goroutines.
		sa.Close()
		sa.Close() // idempotent
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= base+1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutine leak after StreamAnalyzer.Close(): base=%d now=%d", base, runtime.NumGoroutine())
}

func TestStreamFastOnsetMatchesBeatGrid(t *testing.T) {
	restore := SetOverrideModelPath(filepath.Join(t.TempDir(), "none.ebgw"))
	defer restore()

	const sr = 44100
	for _, tc := range []struct {
		name string
		pcm  []float32
	}{
		{"constant_128", func() []float32 { x, _ := synthKicks(sr, 128, 0.25, 32, 17); return x }()},
		{"fluid_120_128", synthRampKicks(sr, 120, 128, 36)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			std, err := Analyze(tc.pcm, sr, Options{})
			if err != nil {
				t.Fatalf("std Analyze: %v", err)
			}
			fast, err := Analyze(tc.pcm, sr, Options{FastOnset: true})
			if err != nil {
				t.Fatalf("fast Analyze: %v", err)
			}
			if diff := math.Abs(fast.Grid.BPM - std.Grid.BPM); diff > 0.05 {
				t.Fatalf("BPM mismatch: fast=%.4f std=%.4f (diff=%.4f)", fast.Grid.BPM, std.Grid.BPM, diff)
			}
			if f := matchFrac(std.Grid.Beats, fast.Grid.Beats, 0.015); f < 0.99 {
				t.Fatalf("beat F15 = %.4f, want >= 0.99", f)
			}
		})
	}
}
