package enginedb

// A steady track of an older rekordbox stick (PQTZ in whole milliseconds, no PQT2) read 127.93 on the deck and jumped to
// 128.21 for single beats: 5.4.0.4 took the milliseconds as they are when it reads a track on demand.

import (
	"bytes"
	"fmt"
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// msGrid is the PQTZ grid of n beats of one tempo: whole ms, rounded or cut off, with the BPM label rekordbox gives it.
func msGrid(n int, firstMS, bpm, label float64, cutOff bool) []rekordbox.Beat {
	beats := make([]rekordbox.Beat, n)
	for i := range beats {
		at := firstMS + float64(i)*60000/bpm
		if !cutOff {
			at = math.Round(at)
		}
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: label, TimeMS: uint32(at)}
	}
	return beats
}

// asRead is the grid as 5.4.0.4 and 5.4.0.5 filled it, every beat at its millisecond: a PQT2 section of zeros says the
// same to the encoder.
func asRead(t testing.TB, tr rekordbox.Track, beats []rekordbox.Beat) []byte {
	t.Helper()
	p, err := EncodePerformanceOnDemand(tr, &rekordbox.Analysis{Beats: beats, BeatSubUS: make([]uint16, len(beats))})
	if err != nil {
		t.Fatal(err)
	}
	return p.Beats
}

func onDemandGrid(t *testing.T, tr rekordbox.Track, beats []rekordbox.Beat) []byte {
	t.Helper()
	p, err := EncodePerformanceOnDemand(tr, &rekordbox.Analysis{Beats: beats})
	if err != nil {
		t.Fatal(err)
	}
	return p.Beats
}

// oneTempo checks that every beat of the row's grids has the same tempo, and that no beat is a millisecond or more away
// from where rekordbox has it. It returns that tempo.
func oneTempo(t *testing.T, blob []byte, tr rekordbox.Track, beats []rekordbox.Beat) float64 {
	t.Helper()
	grids := testMarkers(t, blob)
	sr := float64(tr.SampleRate)
	var step float64
	for g, m := range grids {
		if len(m) != len(beats) {
			t.Fatalf("grid %d has %d markers for %d beats", g, len(m), len(beats))
		}
		step = (m[len(m)-1].position - m[0].position) / float64(len(m)-1)
		for i := range m {
			if want := float64(beats[i].TimeMS)*sr/1000 - float64(tr.StartOffsetSamples); math.Abs(m[i].position-want)*1000/sr > 1+1e-6 {
				t.Fatalf("beat %d is %.3f ms away from rekordbox's", i, (m[i].position-want)*1000/sr)
			}
			if m[i].beat != int64(i)+int64(beats[0].Number)-1 {
				t.Fatalf("marker %d is beat %d", i, m[i].beat)
			}
			if i > 0 && math.Abs(m[i].position-m[i-1].position-step) > 1e-5 {
				t.Fatalf("beat %d reads %.2f BPM in a track of %.2f", i, 60*sr/(m[i].position-m[i-1].position), 60*sr/step)
			}
		}
	}
	return 60 * sr / step
}

func TestOnDemandSteadyTrackReadsOneTempo(t *testing.T) {
	for _, bpm := range []float64{128, 129, 174, 93.7, 87.35, 61.5, 64, 256} {
		for _, first := range []float64{0, 37.4, 1234.9} {
			for _, cutOff := range []bool{true, false} {
				for _, tr := range []rekordbox.Track{
					{SampleRate: 44100, Duration: 400},
					{SampleRate: 44100, Duration: 400, StartOffsetSamples: 2257},
					{SampleRate: 48000, Duration: 400, StartOffsetSamples: 1105},
					{SampleRate: 96000, Duration: 400},
				} {
					t.Run(fmt.Sprintf("%v/first=%v/cutOff=%v/%d-%d", bpm, first, cutOff, tr.SampleRate, tr.StartOffsetSamples), func(t *testing.T) {
						beats := msGrid(700, first, bpm, bpm, cutOff)
						if got := oneTempo(t, onDemandGrid(t, tr, beats), tr, beats); math.Abs(got-bpm) > 1e-6 {
							t.Fatalf("reads %.6f BPM", got)
						}
					})
				}
			}
		}
	}
}

// Two hours. The label has two decimals: a track of 128.004 is 0.3 s away from 128.00 at its end.
func TestOnDemandTwoHoursStayWithinAMillisecond(t *testing.T) {
	tr := rekordbox.Track{SampleRate: 44100, Duration: 7200}
	for _, bpm := range []float64{128, 128.004, 127.9951, 128.0001, 93.7049} {
		beats := msGrid(int(7200*bpm/60), 512.3, bpm, math.Round(bpm*100)/100, true)
		if got := oneTempo(t, onDemandGrid(t, tr, beats), tr, beats); math.Abs(got-bpm) > 0.0001 {
			t.Fatalf("%v reads %.6f BPM", bpm, got)
		}
	}
}

// What is not one steady tempo in whole milliseconds keeps every beat where rekordbox has it, bit for bit.
func TestOnDemandOtherGridsStayExact(t *testing.T) {
	tr := rekordbox.Track{SampleRate: 44100, Duration: 400, StartOffsetSamples: 1105}
	grids := map[string][]rekordbox.Beat{}
	labelled := msGrid(400, 80, 128, 128, false)
	for i := 200; i < 400; i++ {
		labelled[i].BPM = 130
		labelled[i].TimeMS = uint32(math.Round(float64(labelled[199].TimeMS) + 468.75 + float64(i-200)*60000/130))
	}
	grids["a change of tempo"] = labelled
	small := msGrid(400, 80, 128, 128, false) // by a tenth, for the last 60 beats
	for i := 340; i < 400; i++ {
		small[i].BPM = 128.1
		small[i].TimeMS = uint32(math.Round(float64(small[339].TimeMS) + float64(i-339)*60000/128.1))
	}
	grids["a small change of tempo"] = small
	unlabelled := bytesOf(labelled)
	for i := range unlabelled {
		unlabelled[i].BPM = 128
	}
	grids["a change of tempo without a label"] = unlabelled
	moved := msGrid(400, 80, 128, 128, false)
	moved[237].TimeMS += 3
	grids["one beat moved by hand"] = moved
	part := msGrid(400, 80, 128, 128, false)
	for i := 250; i < len(part); i++ {
		part[i].TimeMS += 4
	}
	grids["the rest of the track moved by hand"] = part
	micro := msGrid(400, 80, 128, 128, true)
	for i := range micro {
		micro[i].SubUS = uint16(math.Mod(80000+float64(i)*468750, 1000))
	}
	grids["microseconds"] = micro
	for name, beats := range grids {
		if got := onDemandGrid(t, tr, beats); !bytes.Equal(got, asRead(t, tr, beats)) {
			t.Errorf("%s: the grid is not rekordbox's any more", name)
		}
	}
}

func bytesOf(beats []rekordbox.Beat) []rekordbox.Beat { return append([]rekordbox.Beat(nil), beats...) }

// A DJ who moved such a grid on a deck with 5.4.0.4 or 5.4.0.5 has the jumps in rekordbox's files too: every beat was
// written back with the tempo of its own milliseconds.
func TestOnDemandSteadyGridWrittenBackWithJumpsReadsOneTempo(t *testing.T) {
	tr := rekordbox.Track{SampleRate: 44100, Duration: 400}
	beats := msGrid(640, 105, 128, 128, false)
	for i := range beats {
		next := min(i+1, len(beats)-1)
		beats[i].BPM = math.Round(6000000/float64(beats[next].TimeMS-beats[next-1].TimeMS)) / 100
	}
	if beats[0].BPM == beats[1].BPM && beats[1].BPM == beats[2].BPM && beats[2].BPM == beats[3].BPM {
		t.Fatal("no jumps in the fixture")
	}
	if got := oneTempo(t, onDemandGrid(t, tr, beats), tr, beats); math.Abs(got-128) > 0.001 {
		t.Fatalf("reads %.6f BPM", got)
	}
}
