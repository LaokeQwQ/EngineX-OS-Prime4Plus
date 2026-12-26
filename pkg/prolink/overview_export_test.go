package prolink

import (
	"bytes"
	"encoding/binary"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"os"
	"path/filepath"
	"testing"
)

func TestExportOverviewRoundTrip(t *testing.T) {
	for _, mode := range []string{"three-band", "rgb-only", "prefer-measured", "short", "empty"} {
		t.Run(mode, func(t *testing.T) {
			a := &rekordbox.Analysis{}
			bands := make([]byte, 3*2400)
			bands[3*(2*99+1)] = 255
			bands[3*(2*399+1)+1] = 210
			bands[3*(2*999+1)+2] = 242
			w := rekordbox.Waveform{Tag: "PWV7", EntryBytes: 3, Data: bands}
			switch mode {
			case "rgb-only":
				w = rekordbox.Waveform{Tag: "PWV5", EntryBytes: 2, Data: []byte{0xe0, 0x7c}}
			case "short":
				w.Data = []byte{21, 53, 87}
			case "prefer-measured":
				a.Waveforms = append(a.Waveforms, rekordbox.Waveform{Tag: "PWV6", EntryBytes: 3, Data: bytes.Repeat([]byte{41, 47, 51}, 1200)})
			}
			if mode != "empty" {
				a.Waveforms = append(a.Waveforms, w)
			}
			root := t.TempDir()
			rel, err := writeANLZ(root, 1, "track.mp3", a)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Dir(filepath.Join(root, rel))
			for _, sp := range []struct {
				ext, tag        string
				h, width, count int
			}{{"DAT", "PWAV", 20, 1, 400}, {"EXT", "PWV4", 24, 6, 1200}, {"2EX", "PWV6", 20, 3, 1200}} {
				b, err := os.ReadFile(filepath.Join(dir, "ANLZ0000."+sp.ext))
				if err != nil {
					t.Fatal(err)
				}
				parsed, err := rekordbox.ParseAnalysis(b)
				if err != nil {
					t.Fatal(err)
				}
				var data []byte
				for _, got := range parsed.Waveforms {
					if got.Tag == sp.tag {
						if got.EntryBytes != uint32(sp.width) {
							t.Fatal(got.Tag, got.EntryBytes)
						}
						data = got.Data
					} else if got.Tag == w.Tag {
						if !bytes.Equal(got.Data, w.Data) {
							t.Fatal("changed detail", got.Tag)
						}
					} else if width := map[string]int{"PWV2": 1, "PWV3": 1, "PWV5": 2, "PWV7": 3}[got.Tag]; mode == "empty" || width == 0 || got.EntryBytes != uint32(width) {
						t.Fatal("unexpected waveform", got.Tag, got.EntryBytes)
					} else if columns := len(w.Data) / int(w.EntryBytes); got.Tag != "PWV2" && len(got.Data) != width*columns || got.Tag == "PWV2" && len(got.Data) != 100 {
						t.Fatal("a made waveform has another length", got.Tag, len(got.Data)) // made from the one that was given, column by column
					}
				}
				if mode == "empty" {
					if len(data) != 0 {
						t.Fatal("fabricated preview")
					}
					continue
				}
				if len(data) != sp.width*sp.count {
					t.Fatalf("%s: len %d", sp.tag, len(data))
				}
				i := int(binary.BigEndian.Uint32(b[4:]))
				found := false
				for i < len(b) {
					h, n := int(binary.BigEndian.Uint32(b[i+4:])), int(binary.BigEndian.Uint32(b[i+8:]))
					if string(b[i:i+4]) == sp.tag {
						found = true
						if h != sp.h || n != h+len(data) {
							t.Fatal("bad section", sp.tag, h, n)
						}
						if sp.width == 1 {
							if binary.BigEndian.Uint32(b[i+12:]) != 400 || binary.BigEndian.Uint32(b[i+16:]) != 0x10000 {
								t.Fatal("PWAV prefix")
							}
						} else if int(binary.BigEndian.Uint32(b[i+12:])) != sp.width || binary.BigEndian.Uint32(b[i+16:]) != 1200 {
							t.Fatal("bad preview shape")
						}
					}
					i += n
				}
				if !found {
					t.Fatal("missing", sp.tag)
				}
				if sp.width == 1 {
					if mode == "three-band" && (data[33]&31 != 31 || data[133]&31 != 26 || data[333]&31 != 29) {
						t.Fatal("lost mono peak")
					}
					continue
				}
				offset := sp.width - 3
				at := func(i int) []byte { return data[i*sp.width+offset:][:3] }
				switch mode {
				case "three-band": // 255, 210 and 242 in the players' range (0..127), one factor for the whole song
					for i, x := range map[int][]byte{99: {127, 0, 0}, 399: {0, 105, 0}, 999: {0, 0, 121}, 98: {0, 0, 0}} {
						if !bytes.Equal(at(i), x) {
							t.Fatalf("%s[%d]=%v want %v", sp.tag, i, at(i), x)
						}
					}
				default:
					want := []byte{41, 47, 51}
					if mode == "short" {
						want = w.Data
					}
					if mode == "rgb-only" {
						want = []byte{127, 0, 0}
					}
					for i := 0; i < 1200; i++ {
						if !bytes.Equal(at(i), want) {
							t.Fatal(sp.tag, i, at(i), want)
						}
					}
				}
			}
		})
	}
}
