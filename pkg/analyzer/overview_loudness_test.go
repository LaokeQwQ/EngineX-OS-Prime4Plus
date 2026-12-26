package analyzer

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
)

// writeMonoWAV writes a 6 s 16-bit mono tone sweep with a breakdown.
func writeMonoWAV(t *testing.T, path string) {
	t.Helper()
	const sr = 44100
	n := sr * 6
	var buf bytes.Buffer
	writeWAVHeader(&buf, sr, 1, 16, n)
	for i := 0; i < n; i++ {
		ts := float64(i) / sr
		v := 0.5*math.Sin(2*math.Pi*(110+40*ts)*ts) + 0.2*math.Sin(2*math.Pi*3000*ts)
		if ts > 2 && ts < 3 {
			v *= 0.1
		}
		_ = binary.Write(&buf, binary.LittleEndian, int16(math.Round(v*32767)))
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeStereoFLAC writes the 16-bit stereo samples of a WAV written by writeLoudMasterWAV as FLAC (verbatim
// subframes), with the right channel at a different level so the stereo reading differs from a mono mix.
func writeStereoFLAC(t *testing.T, wav, path string) {
	t.Helper()
	raw, err := os.ReadFile(wav)
	if err != nil {
		t.Fatal(err)
	}
	data := raw[44:]
	n := len(data) / 4
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	enc, err := flac.NewEncoder(f, &meta.StreamInfo{BlockSizeMin: 4096, BlockSizeMax: 4096, SampleRate: 44100, NChannels: 2, BitsPerSample: 16, NSamples: uint64(n)})
	if err != nil {
		t.Fatal(err)
	}
	for off := 0; off < n; off += 4096 {
		cur := min(4096, n-off)
		s0, s1 := make([]int32, cur), make([]int32, cur)
		for i := 0; i < cur; i++ {
			s0[i] = int32(int16(binary.LittleEndian.Uint16(data[(off+i)*4:])))
			s1[i] = int32(int16(binary.LittleEndian.Uint16(data[(off+i)*4+2:]))) / 3
		}
		fr := &frame.Frame{
			Header: frame.Header{BlockSize: uint16(cur), SampleRate: 44100, Channels: frame.ChannelsLR, BitsPerSample: 16},
			Subframes: []*frame.Subframe{
				{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: s0, NSamples: cur},
				{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: s1, NSamples: cur},
			},
		}
		if err := enc.WriteFrame(fr); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
}

// The loudness a stream-overview pass measures on the samples it decodes is Track Gain's own measurement of the
// same file (MeasureFileLoudness: the stereo BS.1770-4 meter, true peak), so Track Gain can take it as its own:
// stereo WAV (loud, quiet), mono WAV, stereo FLAC with unequal channels, and MP3 when an encoder is installed.
// A decode that only gives a mono mix of a stereo file (AIFF through DecodeAIFF) reports no reading.
func TestOverviewPassLoudnessIsTrackGainsMeasurement(t *testing.T) {
	dir := t.TempDir()
	loud := filepath.Join(dir, "loud.wav")
	writeLoudMasterWAV(t, loud, 24)
	mono := filepath.Join(dir, "mono.wav")
	writeMonoWAV(t, mono)
	fl := filepath.Join(dir, "unequal.flac")
	writeStereoFLAC(t, loud, fl)
	files := []string{loud, mono, fl}
	if lame, err := exec.LookPath("lame"); err == nil {
		mp3 := filepath.Join(dir, "loud.mp3")
		if out, err := exec.Command(lame, "--quiet", "-b", "320", loud, mp3).CombinedOutput(); err != nil {
			t.Fatalf("lame: %v %s", err, out)
		}
		files = append(files, mp3)
	} else {
		t.Log("no lame: MP3 not covered here")
	}
	for _, p := range files {
		ov, err := ComputeOverviewPeaks(context.Background(), p, nil)
		if err != nil {
			t.Fatal(err)
		}
		want, err := MeasureFileLoudness(p, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: pass %.4f LUFS %.4f dBTP, Track Gain %.4f LUFS %.4f dBTP, scaled=%t", filepath.Base(p), ov.Loudness.LUFS, ov.Loudness.PeakDB, want.LUFS, want.PeakDB, ov.Scaled)
		if !ov.HasLoudness {
			t.Fatalf("%s: no loudness from the pass", filepath.Base(p))
		}
		if math.Abs(ov.Loudness.LUFS-want.LUFS) > 0.01 || math.Abs(ov.Loudness.PeakDB-want.PeakDB) > 0.01 {
			t.Errorf("%s: pass reads %.4f LUFS / %.4f dBTP, Track Gain measures %.4f / %.4f", filepath.Base(p), ov.Loudness.LUFS, ov.Loudness.PeakDB, want.LUFS, want.PeakDB)
		}
	}
	// The loud master scales its bands for drawing, so its reading is what Track Gain must use.
	if ov, _ := ComputeOverviewPeaks(context.Background(), loud, nil); !ov.Scaled {
		t.Error("the loud master was not scaled")
	}
	// A stereo AIFF goes through DecodeAIFF, which gives the overview a mono mix: no reading from that pass.
	raw, err := os.ReadFile(loud)
	if err != nil {
		t.Fatal(err)
	}
	pcm := raw[44:]
	be := make([]byte, len(pcm))
	for i := 0; i+1 < len(pcm); i += 2 {
		be[i], be[i+1] = pcm[i+1], pcm[i]
	}
	aiff := filepath.Join(dir, "loud.aiff")
	if err := os.WriteFile(aiff, aiffSpec{channels: 2, bits: 16, rate: 44100, frames: len(pcm) / 4, data: be}.bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if ov, err := ComputeOverviewPeaks(context.Background(), aiff, nil); err != nil || ov.HasLoudness {
		t.Errorf("stereo AIFF through the mono-mix decoder: err %v, reading %v (want none)", err, ov != nil && ov.HasLoudness)
	}
}
