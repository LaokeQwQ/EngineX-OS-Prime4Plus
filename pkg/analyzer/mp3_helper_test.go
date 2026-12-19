package analyzer

import (
	"bytes"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

func TestDecodeLocalFileUsesStockHelperForMP3WhenAvailable(t *testing.T) {
	calls := fakeHelper(t, t.TempDir(), "mp3", testaudio.Rate, songFloat(8))
	path := writeFile(t, t.TempDir(), "track.mp3", bytes.Repeat([]byte{0xff, 0xfb, 0x90, 0}, 200))
	audio, _, err := AnalyzeLocalFile(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if audio.Decoder != "avdec" || fileMissing(calls) {
		t.Fatalf("decoder=%q helperCalled=%v, want avdec helper", audio.Decoder, !fileMissing(calls))
	}
}
