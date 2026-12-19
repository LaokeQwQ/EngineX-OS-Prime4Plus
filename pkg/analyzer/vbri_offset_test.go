package analyzer

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// withVBRIFrame prepends one silent MPEG-1 Layer III frame carrying a Fraunhofer VBRI header (after any ID3v2 tag),
// the layout FFmpeg's demuxer (and so Engine) seeks past without decoding.
func withVBRIFrame(t *testing.T, b []byte) []byte {
	t.Helper()
	id3 := 0
	if string(b[:3]) == "ID3" {
		id3 = 10 + (int(b[6])<<21 | int(b[7])<<14 | int(b[8])<<7 | int(b[9]))
	}
	h := binary.BigEndian.Uint32(b[id3:]) &^ (1 << 9)
	kbps := [15]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}[(h>>12)&15]
	if (h>>19)&3 != 3 || (h>>17)&3 != 1 || (h>>10)&3 != 0 {
		t.Fatalf("fixture is not MPEG-1 Layer III 44.1 kHz: %08x", h)
	}
	size := 144000 * kbps / 44100
	fr := make([]byte, size)
	binary.BigEndian.PutUint32(fr, h)
	copy(fr[36:], "VBRI")
	binary.BigEndian.PutUint16(fr[40:], 1)
	binary.BigEndian.PutUint16(fr[42:], 1105)
	binary.BigEndian.PutUint16(fr[44:], 75)
	audio := b[id3:]
	binary.BigEndian.PutUint32(fr[46:], uint32(len(audio)+size))
	binary.BigEndian.PutUint32(fr[50:], uint32(len(audio)/size+1))
	return append(append(append([]byte{}, b[:id3]...), fr...), audio...)
}

// Engine (stock lavf58) drops a VBRI tag frame; the analyzer must place sample 0 where Engine does, or every grid it
// writes for a Fraunhofer VBR file sits 1152 samples (26 ms) late (offset-engine H2 measurement, 2026-12-06).
func TestDecodeMP3DropsTheVBRIFrameLikeEngine(t *testing.T) {
	plain, err := os.ReadFile("../../internal/audioheader/testdata/05-headerless-lame-44100.mp3")
	if err != nil {
		t.Fatal(err)
	}
	a, err := DecodeMP3(bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	v, err := DecodeMP3(bytes.NewReader(withVBRIFrame(t, plain)))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Samples) != len(a.Samples) {
		t.Fatalf("VBRI decode has %d samples, the same audio without the tag frame %d (want equal: the tag frame is not audio)",
			len(v.Samples), len(a.Samples))
	}
	maxd := 0.0
	for i := range a.Samples {
		maxd = math.Max(maxd, math.Abs(float64(a.Samples[i]-v.Samples[i])))
	}
	if maxd > 1e-3 {
		t.Fatalf("VBRI decode differs from the untagged decode by %g", maxd)
	}
}

// Junk before a tag frame whose header differs from the audio frames (FFmpeg's libmp3lame writes its Info frame in
// stereo mode on a joint-stereo stream): Engine's resync skips the tag frame and applies no gapless delay (stock lavf58,
// E-R8-1); go-mp3 decodes it. The analyzer must drop exactly that frame: its output is then the clean file's gapless
// decode plus the encoder delay and 529 that Engine no longer trims.
func TestDecodeMP3JunkBeforeASkippedTagFrame(t *testing.T) {
	clean, err := os.ReadFile("../../internal/audioheader/testdata/08-lavc-cbr-info-48000-noid3.mp3")
	if err != nil {
		t.Fatal(err)
	}
	c, err := DecodeMP3(bytes.NewReader(clean))
	if err != nil {
		t.Fatal(err)
	}
	j, err := DecodeMP3(bytes.NewReader(append([]byte{1, 2, 3}, clean...)))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(j.Samples)-len(c.Samples), 576+529; got != want {
		t.Fatalf("junk decode has %d samples more than the clean gapless decode, want %d (delay + 529, not the tag frame)", got, want)
	}
}

func TestDecodeFilePostID3ZeroPaddingKeepsLavfTagFrame(t *testing.T) {
	clean, err := os.ReadFile("../../internal/audioheader/testdata/08-lavc-cbr-info-48000-noid3.mp3")
	if err != nil {
		t.Fatal(err)
	}
	base, err := DecodeMP3(bytes.NewReader(clean))
	if err != nil {
		t.Fatal(err)
	}
	id3 := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0}
	p := filepath.Join(t.TempDir(), "padded.mp3")
	if err := os.WriteFile(p, append(append(id3, 0, 0, 0, 0), clean...), 0o600); err != nil {
		t.Fatal(err)
	}
	padded, err := DecodeFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(padded.Samples)-len(base.Samples), 1105; got != want {
		t.Fatalf("post-ID3 zero padding trim difference = %d, want %d", got, want)
	}
}

func TestMisnamed30sFLACWithMP3ExtensionStillSniffsFLAC(t *testing.T) {
	var buf bytes.Buffer
	samples := testaudio.Song(30)
	if err := testaudio.FLAC(&buf, samples); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "bpm-preview.mp3")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	audio, err := DecodeFile(p)
	if err != nil {
		t.Fatalf("DecodeFile misnamed 30s FLAC: %v", err)
	}
	if audio.Format != "flac" || len(audio.Samples) != len(samples) {
		t.Fatalf("DecodeFile misnamed 30s FLAC: format=%q samples=%d want=%d", audio.Format, len(audio.Samples), len(samples))
	}
	ov, err := ComputeOverviewPeaks(context.Background(), p, nil)
	if err != nil {
		t.Fatalf("ComputeOverviewPeaks misnamed 30s FLAC: %v", err)
	}
	if ov == nil || ov.Format != "flac" {
		t.Fatalf("ComputeOverviewPeaks misnamed 30s FLAC: %+v", ov)
	}
}
