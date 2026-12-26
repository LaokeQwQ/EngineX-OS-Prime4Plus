package analyzer

import (
	"bytes"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// fakeMP3Body is MP3 frame-sync bytes that sniff as MP3 but that no real decoder can turn into a
// track: only the helper (which ignores the file and replays its payload) yields audio from it.
func fakeMP3Body() []byte { return bytes.Repeat([]byte{0xff, 0xfb, 0x90, 0}, 200) }

// The streaming entry point must hand MP3 to the stock helper when it is installed, like the
// whole-file one: the pure-Go MP3 decoder is several times slower on the deck CPU.
func TestOpenStreamUsesStockHelperForMP3WhenAvailable(t *testing.T) {
	calls := fakeHelper(t, t.TempDir(), "mp3", testaudio.Rate, songFloat(2))
	s, err := OpenStream(writeFile(t, t.TempDir(), "track.mp3", fakeMP3Body()), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Meta().Decoder; got != "avdec" || fileMissing(calls) {
		t.Fatalf("decoder=%q helperCalled=%v, want the avdec helper", got, !fileMissing(calls))
	}
}

// DecodeLocalFile (folder, playlist and single-track Analyze) must send MP3 to the helper and keep
// the helper's PCM in the bounded-growth buffer (appendMonoSamples): plain append grows by about a
// quarter, which for a long track overshoots the memory the analysis needs by megabytes.
func TestDecodeLocalFileMP3UsesHelperWithBoundedPCMGrowth(t *testing.T) {
	// Several lengths, so a plain append cannot pass by landing just under a growth step.
	for _, n := range []int{1_000_000, 1_090_000, 1_180_000, 1_270_000, 1_360_000, 1_450_000} {
		pcm := make([]float32, n)
		for i := range pcm {
			pcm[i] = float32(i%200-100) / 128
		}
		calls := fakeHelper(t, t.TempDir(), "mp3", 44100, pcm)
		audio, err := DecodeLocalFile(writeFile(t, t.TempDir(), "track.mp3", fakeMP3Body()), nil)
		if err != nil {
			t.Fatalf("n=%d: %v", n, err)
		}
		if audio.Decoder != "avdec" || fileMissing(calls) {
			t.Fatalf("n=%d: decoder=%q helperCalled=%v, want the avdec helper", n, audio.Decoder, !fileMissing(calls))
		}
		if len(audio.Samples) != n {
			t.Fatalf("n=%d: decoded %d samples", n, len(audio.Samples))
		}
		slack := n / 8
		if slack < 16384 {
			slack = 16384
		}
		if c := cap(audio.Samples); c > n+slack {
			t.Fatalf("n=%d: PCM capacity %d exceeds bounded growth limit %d", n, c, n+slack)
		}
	}
}
