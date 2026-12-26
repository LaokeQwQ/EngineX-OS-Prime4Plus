package analyzer

import (
	"context"
	"math"
	"testing"
)

// The libav helper's --framed-stereo output of a source with more than two channels is its L/R downmix (the EXA3
// header still names the source's channel count). Track Gain's own measurement of such a file is that downmix with
// Stereo=false, not a reading of the real channels, so the overview pass gives no reading for it; the stream-overview
// queue then writes no scaled overview (reason=no-loudness). A mono and a stereo source through the same helper are
// what Track Gain's measurement reads, and give its reading (re-check 3 of c43ebdec9).
func TestOverviewPassLoudnessOfAHelperDownmix(t *testing.T) {
	const sr = 44100
	l, r := loudProgramme(sr)
	mp3Head := append([]byte{0xff, 0xfb, 0x90, 0x00}, make([]byte, 512)...)
	for _, tc := range []struct {
		name    string
		source  int
		payload []float32
		exact   bool
	}{
		{"mono", 1, l, true},
		{"stereo", 2, interleave(l, r), true},
		{"3 channels", 3, interleave(l, r), false},
		{"5.1", 6, interleave(l, r), false},
		{"7.1", 8, interleave(l, r), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			stereoHelper(t, dir, append(exaHeader("EXA3", sr, tc.source, "mp3"), f32le(tc.payload...)...), "exit 2")
			song := writeFile(t, dir, "song.mp3", mp3Head)
			ov, err := ComputeOverviewPeaks(context.Background(), song, nil)
			if err != nil {
				t.Fatal(err)
			}
			if ov.Samples != int64(len(l)) {
				t.Fatalf("the pass read %d frames, the helper wrote %d: it did not take the helper's stereo output", ov.Samples, len(l))
			}
			tg, err := MeasureFileLoudness(song, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tg.Stereo != tc.exact {
				t.Fatalf("Track Gain's own measurement: Stereo=%v, the test expects %v", tg.Stereo, tc.exact)
			}
			if !tc.exact {
				if ov.HasLoudness {
					t.Fatalf("%d-channel source downmixed by the helper: the pass offers %+v as Track Gain's reading, but Track Gain's own measurement of the file is the downmix with Stereo=false", tc.source, ov.Loudness)
				}
				return
			}
			if !ov.HasLoudness || !ov.Loudness.Stereo {
				t.Fatalf("%d-channel source: the pass gives no reading (%+v), Track Gain measures %+v", tc.source, ov.Loudness, tg)
			}
			if math.Abs(ov.Loudness.LUFS-tg.LUFS) > 0.01 || math.Abs(ov.Loudness.PeakDB-tg.PeakDB) > 0.01 {
				t.Fatalf("%d-channel source: pass %.4f LUFS / %.4f dBTP, Track Gain %.4f / %.4f", tc.source, ov.Loudness.LUFS, ov.Loudness.PeakDB, tg.LUFS, tg.PeakDB)
			}
			t.Logf("%s: pass %.4f LUFS %.4f dBTP, Track Gain %.4f LUFS %.4f dBTP", tc.name, ov.Loudness.LUFS, ov.Loudness.PeakDB, tg.LUFS, tg.PeakDB)
		})
	}
}
