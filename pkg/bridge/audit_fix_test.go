package bridge

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestMergeFastCuesPreservesARGBColorOrder(t *testing.T) {
	hotColor := [4]byte{255, 0x11, 0x22, 0x33}
	loopColor := [4]byte{255, 0xaa, 0xbb, 0xcc}
	perf, err := enginedb.EncodePerformance(
		rekordbox.Track{Duration: 60, SampleRate: 44100, SampleCount: 60 * 44100},
		&rekordbox.Analysis{
			Cues: []rekordbox.Cue{
				{HotCue: 1, TimeMS: 1000, Name: "Intro", Color: hotColor, Extended: true},
				{HotCue: 0, Loop: true, TimeMS: 4000, EndMS: 8000, Name: "Break", Color: loopColor, Extended: true},
			},
		},
	)
	if err != nil {
		t.Fatalf("EncodePerformance: %v", err)
	}
	an := &rekordbox.Analysis{}
	mergeFastCues(an, &rbstate.Track{
		FastCues:   perf.QuickCues,
		FastLoops:  perf.Loops,
		FastActive: perf.ActiveLoops,
	}, 44100, 60*44100, 60)

	var gotHot, gotLoop *rekordbox.Cue
	for i := range an.Cues {
		if an.Cues[i].HotCue == 1 {
			gotHot = &an.Cues[i]
		} else if an.Cues[i].HotCue == 0 && an.Cues[i].Loop {
			gotLoop = &an.Cues[i]
		}
	}
	if gotHot == nil || gotHot.Color != hotColor {
		t.Fatalf("hot cue color = %+v, want %v", gotHot, hotColor)
	}
	if gotLoop == nil || gotLoop.Color != loopColor {
		t.Fatalf("loop cue color = %+v, want %v", gotLoop, loopColor)
	}
}

func TestMergeANLZSigsPreservesUntouched2EXSibling(t *testing.T) {
	existing := []rbstate.FileSig{
		{Rel: "PIONEER/USBANLZ/P001/ANLZ0000.DAT", Size: 100, MTimeNS: 1},
		{Rel: "PIONEER/USBANLZ/P001/ANLZ0000.EXT", Size: 200, MTimeNS: 2},
		{Rel: "PIONEER/USBANLZ/P001/ANLZ0000.2EX", Size: 300, MTimeNS: 3},
	}
	updated := []rbstate.FileSig{
		{Rel: "PIONEER/USBANLZ/P001/ANLZ0000.EXT", Size: 220, MTimeNS: 22},
		{Rel: "PIONEER/USBANLZ/P001/ANLZ0000.DAT", Size: 110, MTimeNS: 11},
	}
	got := mergeANLZSigs(existing, updated)
	want := []rbstate.FileSig{
		{Rel: "PIONEER/USBANLZ/P001/ANLZ0000.DAT", Size: 110, MTimeNS: 11},
		{Rel: "PIONEER/USBANLZ/P001/ANLZ0000.EXT", Size: 220, MTimeNS: 22},
		{Rel: "PIONEER/USBANLZ/P001/ANLZ0000.2EX", Size: 300, MTimeNS: 3},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("mergeANLZSigs = %+v, want %+v", got, want)
	}
}

func TestStagedWholeRecognizesExportOneLibraryDBPrimeParity(t *testing.T) {
	dir := t.TempDir()
	// A PMAI ANLZ payload must NOT validate as exportOneLibrary.db (it would have
	// passed the default ANLZ branch before exportonelibrary.db was added).
	anlz := make([]byte, 28)
	copy(anlz[0:4], "PMAI")
	anlz[7] = 28
	anlz[11] = 28
	tmp := filepath.Join(dir, ".staged.tmp")
	if err := os.WriteFile(tmp, anlz, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "exportOneLibrary.db")
	if stagedWholeCtxKeys(context.Background(), tmp, dst, nil) {
		t.Fatal("stagedWholeCtxKeys accepted PMAI ANLZ bytes as exportOneLibrary.db")
	}
}
