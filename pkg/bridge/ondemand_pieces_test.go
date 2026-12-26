package bridge

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// piecesStick is a stick with one track the bridge has a row for, its first note in the snapshot, and a function that
// saves the snapshot after the test changed that note.
func piecesStick(t *testing.T) (stick string, tr *rbstate.Track, save func()) {
	t.Helper()
	stick = t.TempDir()
	testfixture.LargeExport(t, stick, 1)
	if _, err := ConvertAtMount(context.Background(), stick, MountOptions{OnDemand: true}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(stick, "Engine Library", "Database2")
	snap, err := rbstate.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range snap.Tracks {
		tr = x
	}
	return stick, tr, func() {
		t.Helper()
		if err := snap.Save(dir); err != nil {
			t.Fatal(err)
		}
	}
}

func shorten(t *testing.T, file string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, b[:len(b)/2], 0o644); err != nil {
		t.Fatal(err)
	}
}

// Each of rekordbox's three files that cannot be used is done without: the track keeps its grid and gets the waveform of
// the next best file, and Engine has nothing to analyse. Before, one bad file made Engine analyse the whole track.
func TestOnDemandUsesEveryReadablePiece(t *testing.T) {
	anlz := func(stick, ext string) string { return filepath.Join(stick, "PIONEER/USBANLZ/P001/ANLZ0000"+ext) }
	for _, tc := range []struct {
		name    string
		damage  func(t *testing.T, stick string, tr *rbstate.Track)
		missing string // what the log line names, "" when nothing is missing
	}{
		{"nothing is wrong", func(*testing.T, string, *rbstate.Track) {}, ""},
		{"the .2EX is damaged", func(t *testing.T, stick string, _ *rbstate.Track) { shorten(t, anlz(stick, ".2EX")) }, ".2EX"},
		{"the .EXT is damaged", func(t *testing.T, stick string, _ *rbstate.Track) { shorten(t, anlz(stick, ".EXT")) }, ".EXT"},
		{"the .2EX is too large", func(t *testing.T, stick string, _ *rbstate.Track) {
			if err := os.Truncate(anlz(stick, ".2EX"), onDemandMaxANLZBytes+1); err != nil {
				t.Fatal(err)
			}
		}, ".2EX"},
		{"the .2EX is not a file", func(t *testing.T, stick string, _ *rbstate.Track) {
			if err := errors.Join(os.Remove(anlz(stick, ".2EX")), os.Mkdir(anlz(stick, ".2EX"), 0o755)); err != nil {
				t.Fatal(err)
			}
		}, ".2EX"},
		{"the audio header is not understood", func(t *testing.T, stick string, tr *rbstate.Track) {
			audio := filepath.Join(stick, filepath.FromSlash(tr.Rel))
			if err := os.WriteFile(audio, bytes.Repeat([]byte{0x55}, 200<<10), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "audio header"},
		{"the export moved the files after the row was built", func(t *testing.T, stick string, tr *rbstate.Track) {
			tr.Built.ANLZ = []rbstate.FileSig{{Rel: "PIONEER/USBANLZ/P0FF/0000AAAA/ANLZ0000.DAT", Size: 9}, {Rel: "PIONEER/USBANLZ/P0FF/0000AAAA/ANLZ0000.EXT", Size: 9}}
		}, ""},
		{"the row was built when only the .DAT was there", func(t *testing.T, stick string, tr *rbstate.Track) {
			tr.Built.ANLZ = []rbstate.FileSig{{Rel: strings.TrimLeft(tr.AnalysisPath, "/"), Size: 9}}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stick, tr, save := piecesStick(t)
			tr.SampleRate, tr.Duration = 44100, 3
			tc.damage(t, stick, tr)
			save()
			req := OnDemandRequest{Mount: stick, EnginePath: "../" + tr.Rel, EngineID: tr.EngineID, EngineKey: -1}
			b := NewOnDemandBuilder()
			if _, err := b.InspectIdentity(context.Background(), req); err != nil {
				t.Fatalf("the track is not found: %v", err)
			}
			res, err := b.Build(context.Background(), req)
			if err != nil {
				t.Fatalf("Engine would analyse the track: %v", err)
			}
			perf, err := rbstate.DecodePerf(res.RBXA1)
			if err != nil || !perf.Complete || len(perf.Beats) == 0 || len(perf.Overview) == 0 {
				t.Fatalf("grid %d bytes, overview %d bytes, complete %v, %v", len(perf.Beats), len(perf.Overview), perf.Complete, err)
			}
			if tc.missing == "" && res.Missing != nil || tc.missing != "" && (res.Missing == nil || !strings.Contains(res.Missing.Error(), tc.missing)) {
				t.Fatalf("left out: %v, want %q", res.Missing, tc.missing)
			}
		})
	}
}

// Without the .DAT there is no grid, and nothing can stand in for it: Engine has to analyse the track, and the error
// says which file was the reason.
func TestOnDemandNamesTheFileThatEndsIt(t *testing.T) {
	stick, tr, _ := piecesStick(t)
	shorten(t, filepath.Join(stick, "PIONEER/USBANLZ/P001/ANLZ0000.DAT"))
	_, err := NewOnDemandBuilder().Build(context.Background(), OnDemandRequest{Mount: stick, EnginePath: "../" + tr.Rel, EngineID: tr.EngineID, EngineKey: -1})
	if !errors.Is(err, ErrOnDemandDegraded) || !strings.Contains(err.Error(), ".DAT") || !strings.Contains(err.Error(), "beat grid") {
		t.Fatalf("got %v", err)
	}
}

// An Eject keeps everybody off the drive while Engine tries it. When it failed the DJ plays on from that drive, and the mark stays until the
// drive is put in again: the songs loaded meanwhile came without cues, grid and waveform.
func TestOnDemandAfterAnEjectThatFailed(t *testing.T) {
	defer func(dir string) { prolink.EjectingDir = dir }(prolink.EjectingDir)
	prolink.EjectingDir = t.TempDir()
	stick, tr, _ := piecesStick(t)
	req := OnDemandRequest{Mount: stick, EnginePath: "../" + tr.Rel, EngineID: tr.EngineID, EngineKey: -1}
	if err := os.WriteFile(prolink.EjectingMark(stick), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewOnDemandBuilder().Build(context.Background(), req); !errors.Is(err, ErrOnDemandUnavailable) {
		t.Fatalf("while Engine ejects the drive: %v", err)
	}
	ago := time.Now().Add(-30 * time.Second)
	if err := os.Chtimes(prolink.EjectingMark(stick), ago, ago); err != nil {
		t.Fatal(err)
	}
	if _, err := NewOnDemandBuilder().Build(context.Background(), req); err != nil {
		t.Fatalf("after an Eject that failed: %v", err)
	}
}

// FromExport finds a track the bridge has no row for: Engine made the row, or the drive has no library of the bridge's.
func TestOnDemandFromExport(t *testing.T) {
	ctx := context.Background()
	stick, tr, save := piecesStick(t)
	req := OnDemandRequest{Mount: stick, EnginePath: "../" + tr.Rel, EngineKey: -1}
	want, err := NewOnDemandBuilder().Build(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	same := func(what string) {
		t.Helper()
		req := req
		if _, err := NewOnDemandBuilder().Build(ctx, req); !errors.Is(err, ErrOnDemandNotFound) {
			t.Fatalf("%s: the row fill must leave it alone, got %v", what, err)
		}
		req.FromExport = true
		got, err := NewOnDemandBuilder().Build(ctx, req)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		a, _ := rbstate.DecodePerf(got.RBXA1)
		b, _ := rbstate.DecodePerf(want.RBXA1)
		if !bytes.Equal(a.Beats, b.Beats) || !bytes.Equal(a.Overview, b.Overview) || !bytes.Equal(a.TrackData, b.TrackData) {
			t.Fatalf("%s: another analysis than the bridge's own row has", what)
		}
	}
	tr.Native = true
	save()
	same("a row Engine made")
	if err := os.RemoveAll(filepath.Join(stick, "Engine Library")); err != nil {
		t.Fatal(err)
	}
	same("a drive without a library")
	req.EnginePath, req.FromExport = "../Contents/not in the export.mp3", true
	if _, err := NewOnDemandBuilder().Build(ctx, req); !errors.Is(err, ErrOnDemandDegraded) {
		t.Fatalf("a file rekordbox does not know: %v", err)
	}
}

// A stick of rekordbox 5 has an export.pdb, .DAT and .EXT files, and nothing newer: every kind of file gets its grid and
// waveforms from them at the load, also when a player without a clock wrote the export with a date in the past.
func TestOnDemandRekordbox5Stick(t *testing.T) {
	ctx := context.Background()
	stick := t.TempDir()
	paths := writeRB5Export(t, stick)
	old := time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(stick, "PIONEER/rekordbox/export.pdb"), old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := ConvertAtMount(ctx, stick, MountOptions{OnDemand: true}); err != nil {
		t.Fatal(err)
	}
	b := NewOnDemandBuilder()
	for _, rel := range paths {
		res, err := b.Build(ctx, OnDemandRequest{Mount: stick, EnginePath: "../" + rel, EngineKey: -1})
		if err != nil {
			t.Errorf("%s: Engine would analyse it: %v", rel, err)
			continue
		}
		perf, err := rbstate.DecodePerf(res.RBXA1)
		if err != nil || !perf.Complete || len(perf.Beats) == 0 || len(perf.Overview) == 0 || len(perf.TrackData) == 0 || res.Missing != nil {
			t.Errorf("%s: complete %v, %d bytes of grid, %d of overview, without %v, %v", rel, perf.Complete, len(perf.Beats), len(perf.Overview), res.Missing, err)
		}
	}
}
