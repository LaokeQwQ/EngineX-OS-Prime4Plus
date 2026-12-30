package enginedb_test

import (
	"runtime"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb/enginedbtest"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func damagedBase(t testing.TB) enginedb.Performance {
	t.Helper()
	p, err := enginedb.EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 4}, &rekordbox.Analysis{
		Beats:     []rekordbox.Beat{{TimeMS: 0, BPM: 120, Number: 1}, {TimeMS: 500, BPM: 120, Number: 2}, {TimeMS: 1000, BPM: 120, Number: 3}},
		Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: []byte{20, 40, 60, 80, 100, 120}}},
		Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 500, Name: "drop"}, {TimeMS: 1000}, {HotCue: 2, TimeMS: 1500, EndMS: 2500, Loop: true, Name: "loop"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// within fails when a reader of one damaged row takes a second or asks for more memory than any real row needs.
func within(t *testing.T, read func()) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	read()
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	if took > time.Second || after.TotalAlloc-before.TotalAlloc > 48<<20 {
		t.Errorf("took %v and %d MB", took, (after.TotalAlloc-before.TotalAlloc)>>20)
	}
}

// No damaged field may stop the program, keep it busy or make it ask for gigabytes.
func TestDamagedFieldsAreBounded(t *testing.T) {
	for _, f := range enginedbtest.All(damagedBase(t)) {
		t.Run(f.Column+"/"+f.Name, func(t *testing.T) {
			r := f.Row
			within(t, func() {
				_, _ = enginedb.ParseDisplayWave(r.Overview)
				_, _ = enginedb.ParseDisplayPerformance(r.TrackData, r.Overview, r.Beats, r.QuickCues, r.Loops)
				if d, err := enginedb.ParseDeckCuesAndLoops(r.TrackData, r.QuickCues, r.Loops, 0xff); err == nil {
					_ = enginedb.NewCueCountdown(d, r.Beats, 120, enginedb.AllCueTargets)
				}
				enginedb.AnalyzedDurationSeconds(r.TrackData, r.Beats)
				enginedb.StockShapedGrid(r.Beats)
				enginedb.BeatDataFirstBPM(r.Beats)
				if raw, err := enginedb.QUncompress(r.Overview, 8<<20); err == nil {
					enginedb.TrackDataPeaks(r.TrackData, enginedb.OverviewMaxima(raw))
				}
				enginedb.WrittenDigest(r.Beats, r.QuickCues, r.Loops)
				enginedb.RawWrittenDigest(r.Beats, r.QuickCues, r.Loops)
				enginedb.SyncedDigest(nil, r.QuickCues, r.Loops, 0, "", "", "")
				enginedb.UnadjustedLegacyMatches(r.Beats, r.QuickCues, r.Loops, r.QuickCues, []byte("0123456789abcdef"))
			})
		})
	}
}

// A field of cues or loops that cannot be read whole is never "the DJ has no cues": the write-back into rekordbox's files takes
// what a reader returns without an error for what the DJ has now, and would delete the rest there.
func TestDamagedCuesAreNeverNoCues(t *testing.T) {
	good := damagedBase(t)
	want, err := enginedb.ParseDeckCuesAndLoops(good.TrackData, good.QuickCues, good.Loops, 0)
	if err != nil {
		t.Fatal(err)
	}
	pads := func(d enginedb.DeckCues) (hot, loops int) {
		for i := range d.HotCues {
			if d.HotCues[i] != nil {
				hot++
			}
			if d.Loops[i] != nil {
				loops++
			}
		}
		return
	}
	hot, loops := pads(want)
	if hot == 0 || loops == 0 || want.MainCue < 0 {
		t.Fatalf("the good row has no cues to lose: %d %d %v", hot, loops, want.MainCue)
	}
	for _, f := range enginedbtest.All(good) {
		if f.Column != enginedbtest.Cues && f.Column != enginedbtest.Loops {
			continue
		}
		t.Run(f.Column+"/"+f.Name, func(t *testing.T) {
			got, err := enginedb.ParseDeckCuesAndLoops(f.Row.TrackData, f.Row.QuickCues, f.Row.Loops, 0)
			if err != nil {
				return
			}
			gotHot, gotLoops := pads(got)
			if f.Column == enginedbtest.Cues && !got.QuickCuesUnknown && (gotHot != hot || got.MainCue != want.MainCue) {
				t.Errorf("read without an error as %d hot cues and main cue %v, the row had %d and %v", gotHot, got.MainCue, hot, want.MainCue)
			}
			if f.Column == enginedbtest.Loops && !got.LoopsUnknown && gotLoops != loops {
				t.Errorf("read without an error as %d loops, the row had %d", gotLoops, loops)
			}
		})
	}
}
