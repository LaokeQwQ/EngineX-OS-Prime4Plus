package deemixclient

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectMPEGLayerIIIFrameVersions(t *testing.T) {
	// Synthetic header chains, not PCM decode fixtures. Each frame payload is
	// intentionally inert; Inspect derives format and quality from frame headers.
	for _, tc := range []struct {
		name                      string
		header                    uint32
		frameBytes, rate, bitrate int
		label                     string
	}{
		{"MPEG1", 0xfffb9000, 417, 44100, 128000, "[128k]"},
		{"MPEG2", 0xfff38400, 192, 24000, 64000, "[64k]"},
		{"MPEG2.5", 0xffe34400, 192, 12000, 32000, "[32k]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := make([]byte, tc.frameBytes)
			binary.BigEndian.PutUint32(frame, tc.header)
			path := filepath.Join(t.TempDir(), "track.mp3")
			if err := os.WriteFile(path, bytes.Repeat(frame, 3), 0600); err != nil {
				t.Fatal(err)
			}
			q, err := Inspect(path)
			want := Quality{Label: tc.label, Format: "mp3", SampleRate: tc.rate, Bitrate: tc.bitrate}
			if err != nil || q != want {
				t.Fatalf("got %+v, %v; want %+v", q, err, want)
			}
		})
	}
}
