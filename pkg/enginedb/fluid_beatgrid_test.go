package enginedb

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Exercise real ANLZ section parsing/merge, Engine blob serialization, and the
// display consumer. The input timestamps, independent of BPM labels, are the oracle.
func mergedFluidGrid(t *testing.T, beats []rekordbox.Beat, fine bool) *rekordbox.Analysis {
	t.Helper()
	out := &rekordbox.Analysis{}
	sections := [][]byte{rekordbox.BuildPQTZ(beats)}
	if fine {
		sections = append(sections, rekordbox.BuildPQT2(beats))
	}
	for _, section := range sections {
		file := make([]byte, 12, 12+len(section))
		copy(file, "PMAI")
		binary.BigEndian.PutUint32(file[4:], 12)
		binary.BigEndian.PutUint32(file[8:], uint32(12+len(section)))
		parsed, err := rekordbox.ParseAnalysis(append(file, section...))
		if err != nil {
			t.Fatal(err)
		}
		out.Merge(parsed)
	}
	return out
}

func TestFluidBeatGridSourceToDisplay(t *testing.T) {
	for _, name := range []string{"ramp4", "step3", "manual", "zero-fractions"} {
		t.Run(name, func(t *testing.T) {
			meter := 4
			if name == "step3" {
				meter = 3
			}
			n := 64*meter + 1
			beats := make([]rekordbox.Beat, n)
			pos := 125.713
			for i := range beats {
				bpm := 130.0
				switch name {
				case "ramp4":
					bpm = 100 + 28*float64(i)/float64(n-1)
				case "step3":
					bpm = 128
					if i >= 32*meter {
						bpm = 95
					}
				}
				us := int64(math.Round(pos * 1000))
				ms := uint32(us / 1000)
				sub := uint16(us % 1000)
				if name == "manual" {
					sub = 0
					if i == 77 {
						ms += 18
					}
				}
				if name == "zero-fractions" {
					sub = 0
				}
				beats[i] = rekordbox.Beat{Number: uint16((i+1)%meter + 1), BPM: math.Round(bpm*100) / 100, TimeMS: ms, SubUS: sub}
				pos += 60000 / bpm
			}
			a := mergedFluidGrid(t, beats, name != "manual")
			a.Waveforms = []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: []byte{7, 9, 11}}}
			for _, rate := range []int{8000, 44100, 48000, 96000} {
				for _, offset := range []int{0, 91} {
					p, err := EncodePerformance(rekordbox.Track{SampleRate: rate, Duration: 180, StartOffsetSamples: offset}, a)
					if err != nil {
						t.Fatal(err)
					}
					decoded, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops)
					if err != nil || len(decoded.Beats) != n {
						t.Fatalf("decode count=%d err=%v", len(decoded.Beats), err)
					}
					var worst float64
					for i, b := range decoded.Beats {
						want := float64(beats[i].TimeMS) + float64(beats[i].SubUS)/1000 - float64(offset)*1000/float64(rate)
						worst = math.Max(worst, math.Abs(b.MS-want))
						if b.Number != int64(i+1) || b.Number%int64(meter) != int64(beats[i].Number-1) {
							t.Fatalf("beat %d index %d, source beat-in-bar %d", i, b.Number, beats[i].Number)
						}
					}
					if !(worst < 0.00001) {
						t.Fatalf("rate=%d shift=%d worst %g ms (including tail)", rate, offset, worst)
					}
					t.Logf("rate=%d shift=%d beats=%d max=%.9f ms", rate, offset, n, worst)
				}
			}
		})
	}
}

func TestFluidBeatGridRealignProof(t *testing.T) {
	a := mergedFluidGrid(t, []rekordbox.Beat{{Number: 1, BPM: 125, TimeMS: 150, SubUS: 700}, {Number: 2, BPM: 122, TimeMS: 630, SubUS: 900}, {Number: 3, BPM: 95, TimeMS: 1122, SubUS: 510}}, true)
	makePerf := func(off int) Performance {
		p, err := EncodePerformance(rekordbox.Track{SampleRate: 48000, Duration: 7, StartOffsetSamples: off}, a)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	old, next := makePerf(0), makePerf(1105)
	moved, _, _, ok := realignKept(old.Beats, old.QuickCues, old.Loops, next, false)
	if !ok || !bytes.Equal(moved, next.Beats) {
		t.Fatal("uniform MP3 translation lost a fluid anchor")
	}
	// mp3grid.go's standalone migration accepts only a proven legacy 2-marker
	// analyzer row; a bridge grid must not be passed to its two-anchor shifter.
	if _, _, _, ok := parsePreR4AnalyzerBeatData(old.Beats); ok {
		t.Fatal("fluid grid eligible for legacy migration")
	}
	raw, err := QUncompress(old.Beats, 4096)
	if err != nil {
		t.Fatal(err)
	}
	def, adj, ok := beatGrids(raw)
	if !ok {
		t.Fatal("invalid encoded grids")
	}
	for _, g := range [][]byte{def, adj} {
		for k := 8; k < len(g); k += 24 {
			little.PutUint64(g[k+8:], little.Uint64(g[k+8:])+1)
		}
	}
	other, err := QCompress(raw)
	if err != nil {
		t.Fatal(err)
	}
	if moved, _, _, ok := realignKept(other, old.QuickCues, old.Loops, next, false); ok || !bytes.Equal(other, moved) {
		t.Fatal("realigner treated a different beat-number grid as offset-only")
	}
}

func FuzzDecodeBeatData(f *testing.F) {
	p, err := EncodePerformance(rekordbox.Track{SampleRate: 48000, Duration: 8}, &rekordbox.Analysis{Beats: []rekordbox.Beat{{Number: 1, BPM: 120}, {Number: 2, BPM: 125, TimeMS: 500, SubUS: 271}}})
	if err != nil {
		f.Fatal(err)
	}
	raw, err := QUncompress(p.Beats, 4096)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(raw)
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 4096 {
			t.Skip()
		}
		blob, err := QCompress(raw)
		if err != nil {
			t.Fatal(err)
		}
		b, err := parseDisplayBeats(blob, 48000, 8*48000)
		if err != nil {
			return
		}
		for i, v := range b {
			if !finiteFloat(v.MS) || v.MS < 0 || v.MS > 8000 || (i > 0 && v.Number <= b[i-1].Number) {
				t.Fatalf("invalid decoded point %d", i)
			}
		}
	})
}
