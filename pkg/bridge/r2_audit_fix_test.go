package bridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func buildTestWAV(t *testing.T, dst string, sr uint32, durationSec uint32) {
	t.Helper()
	// Minimal PCM 16-bit stereo RIFF/WAVE header advertising sr and durationSec.
	const channels = 2
	const bitsPerSample = 16
	byteRate := sr * channels * (bitsPerSample / 8)
	blockAlign := uint16(channels * (bitsPerSample / 8))
	dataBytes := sr * durationSec * uint32(blockAlign)

	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataBytes))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&buf, binary.LittleEndian, sr)
	_ = binary.Write(&buf, binary.LittleEndian, byteRate)
	_ = binary.Write(&buf, binary.LittleEndian, blockAlign)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(bitsPerSample))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataBytes)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Truncate(int64(44) + int64(dataBytes)); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func buildWaveformlessDAT(bpm float64, beats int) []byte {
	var pqtz bytes.Buffer
	pqtz.WriteString("PQTZ")
	_ = binary.Write(&pqtz, binary.BigEndian, uint32(24))
	_ = binary.Write(&pqtz, binary.BigEndian, uint32(24+beats*8))
	_ = binary.Write(&pqtz, binary.BigEndian, uint32(0))
	_ = binary.Write(&pqtz, binary.BigEndian, uint32(0x80000))
	_ = binary.Write(&pqtz, binary.BigEndian, uint32(beats))
	stepMS := 60000.0 / bpm
	for i := 0; i < beats; i++ {
		_ = binary.Write(&pqtz, binary.BigEndian, uint16(i%4+1))
		_ = binary.Write(&pqtz, binary.BigEndian, uint16(math.Round(bpm*100)))
		_ = binary.Write(&pqtz, binary.BigEndian, uint32(math.Round(100+float64(i)*stepMS)))
	}
	total := 28 + pqtz.Len()
	var pmai bytes.Buffer
	pmai.WriteString("PMAI")
	_ = binary.Write(&pmai, binary.BigEndian, uint32(28))
	_ = binary.Write(&pmai, binary.BigEndian, uint32(total))
	pmai.Write(make([]byte, 16))
	pmai.Write(pqtz.Bytes())
	return pmai.Bytes()
}

func TestR2_OnDemandFastCuesSampleRateMismatchAndDualExport(t *testing.T) {
	ctx := context.Background()

	// 1. 48 kHz WAV audio whose FastCues were encoded with tr.SampleRate=0 (default 44100 Hz)
	// must decode Hot Cue 1 at 120000 ms (2:00) without -8.125% sample-rate shift.
	stick := t.TempDir()
	audioRel := "Contents/hi_res_48k.wav"
	buildTestWAV(t, filepath.Join(stick, filepath.FromSlash(audioRel)), 48000, 180)
	anlzRel := "PIONEER/USBANLZ/P001/00000001/ANLZ0000.DAT"
	// Use a .DAT with beatgrid only (no PCOB/PCO2 cues) so OneLibrary FastCues supply slots 1 & 2.
	testfixture.Write(t, stick, anlzRel, buildWaveformlessDAT(128.0, 20))

	// Encode FastCues with SampleRate=0 (FastBaseForTrack uses 44100 Hz!).
	fastBase := enginedb.FastBaseForTrack(rekordbox.Track{
		ID:         1,
		Path:       "/" + audioRel,
		Duration:   180,
		SampleRate: 0,
		Cues: []rekordbox.Cue{
			{HotCue: 1, TimeMS: 120000, Name: "Drop2Min", Extended: true},
			{HotCue: 2, Loop: true, Active: true, TimeMS: 60000, EndMS: 68000, Name: "Loop8s", Extended: true},
		},
	})
	dbDir := filepath.Join(stick, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	snap := rbstate.New("uuid-sr-48k")
	snap.Mode = rbstate.ModeOnDemand
	key := rbstate.FoldPath(audioRel)
	snap.Tracks[key] = &rbstate.Track{
		Key:          key,
		EngineID:     1,
		Rel:          audioRel,
		Row:          "row-1",
		AnalysisPath: "/" + anlzRel,
		Duration:     180,
		SampleRate:   0, // djay/OneLibrary often leaves samplingRate=0
		FastKnown:    true,
		FastCues:     fastBase.Cues,
		FastLoops:    fastBase.Loops,
		FastActive:   fastBase.Active,
	}
	if err := snap.SaveNext(dbDir); err != nil {
		t.Fatal(err)
	}
	if err := rbstate.Promote(dbDir); err != nil {
		t.Fatal(err)
	}

	res, err := NewOnDemandBuilder().Build(ctx, OnDemandRequest{
		Mount:      stick,
		UUID:       "uuid-sr-48k",
		EnginePath: "../" + audioRel,
		EngineID:   1,
		EngineBPM:  128.0,
		EngineLen:  180,
	})
	if err != nil {
		t.Fatalf("OnDemand Build (48kHz audio + 44.1kHz FastCues): %v", err)
	}
	perf, err := rbstate.DecodePerf(res.RBXA1)
	if err != nil {
		t.Fatalf("DecodePerf: %v", err)
	}
	deck, err := enginedb.ParseDeckCuesAndLoops(perf.TrackData, perf.QuickCues, perf.Loops, int64(perf.ActiveLoops))
	if err != nil {
		t.Fatalf("ParseDeckCuesAndLoops: %v", err)
	}
	if deck.SampleRate != 48000 {
		t.Fatalf("decoded TrackData sampleRate=%v, want 48000", deck.SampleRate)
	}
	if deck.HotCues[0] == nil {
		t.Fatal("Hot Cue 1 dropped")
	}
	gotMS := deck.HotCues[0].Samples * 1000.0 / deck.SampleRate
	if math.Abs(gotMS-120000.0) > 2.0 {
		t.Fatalf("Hot Cue 1 drifted: got %.2f ms, want 120000.00 ms (sample-rate mismatch!)", gotMS)
	}
	if deck.Loops[1] == nil {
		t.Fatal("Hot Loop 2 dropped")
	}
	gotLoopStart := deck.Loops[1].StartSamples * 1000.0 / deck.SampleRate
	gotLoopEnd := deck.Loops[1].EndSamples * 1000.0 / deck.SampleRate
	if math.Abs(gotLoopStart-60000.0) > 2.0 || math.Abs(gotLoopEnd-68000.0) > 2.0 {
		t.Fatalf("Hot Loop 2 drifted: [%.2f, %.2f] ms, want [60000, 68000]", gotLoopStart, gotLoopEnd)
	}

	// 2. Sub-0.5ms loop in FastLoops must NOT emit a 0-ms loop or turn Hot Cue into orange loop.
	var rawLoops bytes.Buffer
	rawLoops.WriteByte(8)
	rawLoops.Write(make([]byte, 7))
	// Slot 0: 5 samples long at 44100 Hz (~0.11 ms) — rounds to identical startMS and endMS.
	rawLoops.WriteByte(byte(len("Tiny")))
	rawLoops.WriteString("Tiny")
	_ = binary.Write(&rawLoops, binary.LittleEndian, float64(44100))
	_ = binary.Write(&rawLoops, binary.LittleEndian, float64(44105))
	rawLoops.Write([]byte{1, 1, 255, 255, 127, 0})
	for slot := 1; slot < 8; slot++ {
		rawLoops.WriteByte(0)
		_ = binary.Write(&rawLoops, binary.LittleEndian, float64(-1))
		_ = binary.Write(&rawLoops, binary.LittleEndian, float64(-1))
		rawLoops.Write(make([]byte, 6))
	}
	hc1Base := enginedb.FastBaseForTrack(rekordbox.Track{
		SampleRate: 44100,
		Duration:   60,
		Cues:       []rekordbox.Cue{{HotCue: 1, TimeMS: 1000, Name: "HC1", Extended: true}},
	})
	an := &rekordbox.Analysis{}
	mergeFastCues(an, &rbstate.Track{
		FastKnown:  true,
		FastCues:   hc1Base.Cues,
		FastLoops:  rawLoops.Bytes(),
		FastActive: 1,
	}, 44100, 44100*60, 60)
	for _, c := range an.Cues {
		if c.Loop {
			t.Fatalf("sub-0.5ms loop in FastLoops emitted bogus loop cue: %+v", c)
		}
	}

	// 3. Dual-export stick where ensureExport() matches export.pdb (which has no cues):
	// FastCues from OneLibrary must still be merged instead of skipped by !hasExpTrack.
	dualStick := t.TempDir()
	testfixture.Export(t, dualStick)
	dualRes, err := ConvertAtMount(ctx, dualStick, MountOptions{OnDemand: true})
	if err != nil {
		t.Fatalf("ConvertAtMount dual stick: %v", err)
	}
	_ = dualRes
	dualDB := filepath.Join(dualStick, "Engine Library", "Database2")
	dualSnap, err := rbstate.Load(dualDB)
	if err != nil {
		t.Fatal(err)
	}
	var targetTR *rbstate.Track
	for _, c := range dualSnap.Tracks {
		if !c.Native {
			targetTR = c
			break
		}
	}
	if targetTR == nil {
		t.Fatal("no bridged track found in testfixture")
	}
	// Clear AnalysisPath on snapshot so buildOnce triggers ensureExport() against export.pdb!
	// Also attach a OneLibrary-only Hot Cue 5 in FastCues (slot 5 is absent from fixture ANLZ).
	targetTR.AnalysisPath = ""
	targetTR.SampleRate = 44100
	olBase := enginedb.FastBaseForTrack(rekordbox.Track{
		SampleRate: 44100,
		Duration:   180,
		Cues:       []rekordbox.Cue{{HotCue: 5, TimeMS: 1234, Name: "OneLibCue5", Extended: true}},
	})
	targetTR.FastKnown = true
	targetTR.FastCues = olBase.Cues
	targetTR.FastLoops = olBase.Loops
	targetTR.FastActive = olBase.Active
	if err := dualSnap.SaveNext(dualDB); err != nil {
		t.Fatal(err)
	}
	if err := rbstate.Promote(dualDB); err != nil {
		t.Fatal(err)
	}
	odDual, err := NewOnDemandBuilder().Build(ctx, OnDemandRequest{
		Mount:      dualStick,
		UUID:       dualSnap.LibraryUUID,
		EnginePath: "../" + targetTR.Rel,
		EngineID:   targetTR.EngineID,
		EngineBPM:  128.0,
		EngineLen:  180,
	})
	if err != nil {
		t.Fatalf("dual-export OnDemand Build: %v", err)
	}
	if !odDual.Timing.UsedExport {
		t.Fatalf("expected ensureExport() to run against export.pdb")
	}
	dualPerf, err := rbstate.DecodePerf(odDual.RBXA1)
	if err != nil {
		t.Fatal(err)
	}
	dualDeck, err := enginedb.ParseDeckCuesAndLoops(dualPerf.TrackData, dualPerf.QuickCues, dualPerf.Loops, int64(dualPerf.ActiveLoops))
	if err != nil {
		t.Fatal(err)
	}
	if dualDeck.HotCues[4] == nil || dualDeck.HotCues[4].Name != "OneLibCue5" {
		t.Fatalf("dual-export stick dropped OneLibrary FastCue slot 5 when export.pdb matched: %+v", dualDeck.HotCues[4])
	}
}

func TestR2_OnDemandSynthesizesGridAndCuesWithoutANLZOrWaveform(t *testing.T) {
	ctx := context.Background()

	// 1. Track with NO ANLZ files at all + OneLibrary BPM + FastCues synthesizes cue-aligned grid.
	stick := t.TempDir()
	audioRel := "Contents/djay_no_anlz.wav"
	buildTestWAV(t, filepath.Join(stick, filepath.FromSlash(audioRel)), 44100, 120)
	dbDir := filepath.Join(stick, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fastBase := enginedb.FastBaseForTrack(rekordbox.Track{
		SampleRate: 44100,
		Duration:   120,
		Cues:       []rekordbox.Cue{{HotCue: 1, TimeMS: 4000, Name: "IntroCue", Extended: true}},
	})
	snap := rbstate.New("uuid-no-anlz")
	snap.Mode = rbstate.ModeOnDemand
	snap.Header.DjayOneLibrary = true
	key := rbstate.FoldPath(audioRel)
	snap.Tracks[key] = &rbstate.Track{
		Key:        key,
		EngineID:   10,
		Rel:        audioRel,
		Row:        "row-no-anlz",
		Duration:   120,
		SampleRate: 44100,
		FastKnown:  true,
		FastCues:   fastBase.Cues,
		FastLoops:  fastBase.Loops,
		FastActive: fastBase.Active,
	}
	if err := snap.SaveNext(dbDir); err != nil {
		t.Fatal(err)
	}
	if err := rbstate.Promote(dbDir); err != nil {
		t.Fatal(err)
	}
	res, err := NewOnDemandBuilder().Build(ctx, OnDemandRequest{
		Mount:      stick,
		UUID:       "uuid-no-anlz",
		EnginePath: "../" + audioRel,
		EngineID:   10,
		EngineBPM:  128.0,
		EngineLen:  120,
	})
	if err != nil {
		t.Fatalf("no-ANLZ OneLibrary BPM+FastCues OnDemand Build failed: %v", err)
	}
	perf, err := rbstate.DecodePerf(res.RBXA1)
	if err != nil {
		t.Fatal(err)
	}
	if !perf.Complete || len(perf.TrackData) == 0 || len(perf.Beats) == 0 {
		t.Fatalf("expected Complete=true with TrackData and synthesized Beats: complete=%v td=%d beats=%d", perf.Complete, len(perf.TrackData), len(perf.Beats))
	}
	deck, err := enginedb.ParseDeckCuesAndLoops(perf.TrackData, perf.QuickCues, perf.Loops, int64(perf.ActiveLoops))
	if err != nil || deck.HotCues[0] == nil || deck.HotCues[0].Name != "IntroCue" {
		t.Fatalf("synthesized no-ANLZ cues lost: deck=%+v err=%v", deck.HotCues[0], err)
	}

	// 2. Waveform-less .DAT (only PQTZ, no PWAV/PWV7) + FastCues succeeds in OnDemand.
	anlzRel := "PIONEER/USBANLZ/P001/00000002/ANLZ0000.DAT"
	testfixture.Write(t, stick, anlzRel, buildWaveformlessDAT(124.0, 20))
	snap.Tracks[key].AnalysisPath = "/" + anlzRel
	if err := snap.SaveNext(dbDir); err != nil {
		t.Fatal(err)
	}
	if err := rbstate.Promote(dbDir); err != nil {
		t.Fatal(err)
	}
	res2, err := NewOnDemandBuilder().Build(ctx, OnDemandRequest{
		Mount:      stick,
		UUID:       "uuid-no-anlz",
		EnginePath: "../" + audioRel,
		EngineID:   10,
		EngineBPM:  124.0,
		EngineLen:  120,
	})
	if err != nil {
		t.Fatalf("waveform-less .DAT OnDemand Build failed: %v", err)
	}
	perf2, err := rbstate.DecodePerf(res2.RBXA1)
	if err != nil || !perf2.Complete || len(perf2.Beats) == 0 {
		t.Fatalf("waveform-less .DAT DecodePerf failed: complete=%v beats=%d err=%v", perf2.Complete, len(perf2.Beats), err)
	}
}

func TestR2_NextRoomForOnDemandIgnoresStagedFilesAndApplyFallsThroughOnErrNoNext(t *testing.T) {
	ctx := context.Background()

	// 1. nextRoomFor(..., onDemand=true) must NOT count leftover StageRoot/<uuid> files.
	stageDir := t.TempDir()
	t.Setenv(rbstate.StageEnv, stageDir)
	uuid := "uuid-leftover-stage"
	if err := os.MkdirAll(filepath.Join(stageDir, uuid), 0o755); err != nil {
		t.Fatal(err)
	}
	// Put 50 MiB of leftover Full-mode staged files on /data.
	if err := os.WriteFile(filepath.Join(stageDir, uuid, "track1.perf"), make([]byte, 50<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	dbDir := filepath.Join(t.TempDir(), "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dbDir, "m.db"), make([]byte, 2<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	origFree := stickFree
	defer func() { stickFree = origFree }()
	stickFree = func(string) (int64, bool) { return 20 << 20, true }
	if err := nextRoomFor(dbDir, uuid, true); err != nil {
		t.Fatalf("nextRoomFor(20 MiB free, onDemand=true) with 50 MiB leftover stage failed: %v", err)
	}
	if err := nextRoomFor(dbDir, uuid, false); err == nil {
		t.Fatalf("nextRoomFor(20 MiB free, onDemand=false) should fail with 50 MiB staged files")
	}

	// 2. On a low-space stick (< m.db + 8 MiB free, e.g. carrying a 1.5 GB firmware .img),
	// apply() must fall through to chunked in-place mount writes instead of deferring forever
	// when !w.st.fits(rows) triggers apply.go:847.
	buildView200 := func() *View {
		v := &View{
			Tracks: make([]ViewTrack, 200),
			Lists: []ViewList{
				{Key: "pl-1", Name: "OneLib Set", Tracks: []string{rbstate.FoldPath("Contents/t000.mp3"), rbstate.FoldPath("Contents/t001.mp3")}},
			},
		}
		for i := range v.Tracks {
			rel := filepath.ToSlash(filepath.Join("Contents", "t"+string(rune('0'+i/100))+string(rune('0'+(i/10)%10))+string(rune('0'+i%10))+".mp3"))
			v.Tracks[i] = ViewTrack{
				Key:  rbstate.FoldPath(rel),
				Rel:  rel,
				Hash: "h",
				Track: rekordbox.Track{
					ID:    uint32(i + 1),
					Path:  "/" + rel,
					Title: "Track",
				},
			}
		}
		return v
	}

	makeWindow := func(t *testing.T, freeBytes int64) (*window, func()) {
		t.Helper()
		mount := t.TempDir()
		mountDBDir := filepath.Join(mount, "Engine Library", "Database2")
		if err := os.MkdirAll(mountDBDir, 0o755); err != nil {
			t.Fatal(err)
		}
		lib, err := enginedb.OpenLibrary(ctx, mountDBDir)
		if err != nil {
			t.Fatal(err)
		}
		snap := rbstate.New(lib.UUID())
		snap.Mode = rbstate.ModeOnDemand
		stickFree = func(string) (int64, bool) { return freeBytes, true }
		// 200 adds cost ~5.25s in work.cost(), exceeding 3.0s left before kill-spare
		// so !w.st.fits(rows) is true while real wall-clock budget (~3s+) easily commits chunks.
		deadline := time.Now().Add(spare + 3*time.Second)
		opts := MountOptions{OnDemand: true, Deadline: deadline}
		w := &window{
			ctx:   ctx,
			mount: mount,
			dir:   mountDBDir,
			lib:   lib,
			snap:  snap,
			view:  buildView200(),
			st:    newSteps(opts),
			o:     opts,
			res:   &MountResult{},
			index: map[string]enginedb.Row{},
		}
		return w, func() { lib.Close() }
	}

	// Control: when stick has ample free space (200 MiB), apply() defers to FillInBackground.
	wRoomy, closeRoomy := makeWindow(t, 200<<20)
	defer closeRoomy()
	if err := wRoomy.apply(Diff(wRoomy.view, wRoomy.snap)); err != nil {
		t.Fatalf("roomy apply: %v", err)
	}
	if !wRoomy.left || wRoomy.res.Added != 0 {
		t.Fatalf("expected roomy stick to defer to background job: left=%v res=%+v", wRoomy.left, *wRoomy.res)
	}

	// Bug fix: when stick has only 2 MiB free (errNoNext, e.g. firmware .img present),
	// apply() falls through to chunked in-place mount writes so playlists bridge cleanly.
	wLow, closeLow := makeWindow(t, 2<<20)
	defer closeLow()
	if err := wLow.apply(Diff(wLow.view, wLow.snap)); err != nil {
		t.Fatalf("low-space apply: %v", err)
	}
	if wLow.res.Added == 0 || !wLow.res.PlaylistsChanged {
		t.Fatalf("apply() on errNoNext stick did not fall through to chunked in-place writes: left=%v res=%+v", wLow.left, *wLow.res)
	}
}

func TestR2_CleanWriteBackLeftoversUnderBracketMountLabel(t *testing.T) {
	parent := t.TempDir()
	mount := filepath.Join(parent, "[2026] DJ SET")
	dbDir := filepath.Join(mount, "Engine Library", "Database2")
	anlzDir := filepath.Join(mount, "PIONEER", "USBANLZ")
	for _, d := range []string{dbDir, anlzDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tmp1 := filepath.Join(anlzDir, ".enginex-12345.tmp")
	tmp2 := filepath.Join(anlzDir, ".bak-999.tmp")
	keep := filepath.Join(anlzDir, "ANLZ0000.DAT")
	for _, p := range []string{tmp1, tmp2, keep} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mark := filepath.Join(dbDir, writeBackMarkName)
	if err := os.WriteFile(mark, []byte("PIONEER/USBANLZ\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	removed := CleanWriteBackLeftovers(mount)
	if removed != 2 {
		t.Fatalf("CleanWriteBackLeftovers under bracket mount removed %d files, want 2", removed)
	}
	for _, gone := range []string{tmp1, tmp2, mark} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, stat err=%v", gone, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("non-tmp file removed: %v", err)
	}
}
