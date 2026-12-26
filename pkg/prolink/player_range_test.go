package prolink

import (
	"bytes"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// rekordbox never writes a height above 127 into the colour and 3-band waveforms, and Engine's bytes go to 255: a CDJ draws those over the
// edge, an XDJ-AZ was reported to start anew.
func TestWaveformHeightsStayInThePlayersRange(t *testing.T) {
	bins := make([]byte, 0, 1025*3)
	for i := range 1025 {
		bins = append(bins, byte(i), byte(255-i%256), byte(i/5))
	}
	raw := append(make([]byte, 24), bins...)
	raw[6], raw[14] = 4, 4 // 1024 bins, twice
	copy(raw[16:], []byte{0x40, 0x8f, 0x40, 0, 0, 0, 0, 0})
	waves, err := engineWaveforms(raw, 200)
	if err != nil {
		t.Fatal(err)
	}
	top := func(b []byte) (m byte) {
		for _, v := range b {
			m = max(m, v)
		}
		return m
	}
	var three *rekordbox.Waveform
	for i := range waves {
		if waves[i].Tag == "PWV7" {
			three = &waves[i]
		}
	}
	if three == nil || top(three.Data) != 127 {
		t.Fatal("the 3-band detail does not use the range 0 to 127")
	}
	bands := previewBands(rekordbox.Waveform{Tag: "PWV7", EntryBytes: 3, Data: bins[:1024*3]})
	mono, color, bars := previewSections(bands)
	if got := top(color[24:]); got != 127 {
		t.Fatalf("PWV4 goes to %d", got)
	}
	if got := top(bars[20:]); got != 127 {
		t.Fatalf("PWV6 goes to %d", got)
	}
	if mono[20+200]&31 != 31 {
		t.Fatalf("the blue overview lost its height: %d of 31", mono[20+200]&31)
	}
	if color := bandDetail(rekordbox.Waveform{Tag: "PWV5", EntryBytes: 2, Data: []byte{0xe0, 0x7c, 0x1c, 0x7c}}); top(color.Data) > 127 {
		t.Fatal("made from a colour waveform:", color.Data)
	}
	if real := []byte{127, 3, 90, 0, 12, 50}; !bytes.Equal(playerRange(real), real) {
		t.Fatal("rekordbox's own heights were changed")
	}
}
