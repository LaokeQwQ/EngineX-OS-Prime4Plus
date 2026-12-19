package webui

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid"
)

func TestAnalyzeFileFormatsShiftsOverviewOnceOnNonMP3TimelineAndSkipsNativeMP3(t *testing.T) {
	restore := beatgrid.SetOverrideModelPath(filepath.Join(t.TempDir(), "none.ebgw"))
	defer restore()

	dir := t.TempDir()
	const sr = 44100
	a := synthBarredTestTrack(sr, 128.0, 0.45, 20)
	// Boost one beat burst at mid-track (~10 s) well above the rest so its overview bin dominates cleanly.
	midStart := sr * 10
	for i := midStart; i < midStart+4096 && i < len(a.Samples); i++ {
		a.Samples[i] = 0.98 * float32(math.Sin(2*math.Pi*90*float64(i)/float64(sr)))
	}
	for i := range a.Samples {
		if i < midStart || i >= midStart+4096 {
			a.Samples[i] *= 0.25
		}
	}

	var exad bytes.Buffer
	var hdr [40]byte
	copy(hdr[0:4], "EXA2")
	binary.LittleEndian.PutUint32(hdr[4:8], sr)
	binary.LittleEndian.PutUint32(hdr[8:12], 2)
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], "aac")
	binary.LittleEndian.PutUint64(hdr[32:40], uint64(len(a.Samples)))
	exad.Write(hdr[:])
	pcm := make([]byte, len(a.Samples)*4)
	for i, v := range a.Samples {
		binary.LittleEndian.PutUint32(pcm[i*4:i*4+4], math.Float32bits(v))
	}
	exad.Write(pcm)
	payload := filepath.Join(dir, "burst.exad")
	if err := os.WriteFile(payload, exad.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(dir, "avdec.sh")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\ncat \""+payload+"\"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", helper)

	makeBox := func(typ string, body []byte) []byte {
		out := make([]byte, 8+len(body))
		binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
		copy(out[4:8], typ)
		copy(out[8:], body)
		return out
	}
	makeM4A := func(elst []byte) []byte {
		mdhdBody := make([]byte, 24)
		binary.BigEndian.PutUint32(mdhdBody[12:16], sr)
		hdlrBody := make([]byte, 24)
		copy(hdlrBody[8:12], "soun")
		mp4aEntry := make([]byte, 36)
		binary.BigEndian.PutUint32(mp4aEntry[0:4], 36)
		copy(mp4aEntry[4:8], "mp4a")
		binary.BigEndian.PutUint16(mp4aEntry[32:34], sr)
		stsdBody := append(make([]byte, 8), mp4aEntry...)
		binary.BigEndian.PutUint32(stsdBody[4:8], 1)
		mdia := makeBox("mdia", append(append(makeBox("mdhd", mdhdBody), makeBox("hdlr", hdlrBody)...), makeBox("minf", makeBox("stbl", makeBox("stsd", stsdBody)))...))
		trak := makeBox("trak", append(makeBox("edts", makeBox("elst", elst)), mdia...))
		return append(makeBox("ftyp", []byte("M4A \x00\x00\x00\x00M4A ")), makeBox("moov", trak)...)
	}

	// Inexact MP4 (leading empty edit) vs exact MP4 with 4096 priming (~-4.76 overview bins on 20 s track).
	inexactElst := make([]byte, 8+24)
	binary.BigEndian.PutUint32(inexactElst[4:8], 2)
	binary.BigEndian.PutUint32(inexactElst[8:12], 1000)
	binary.BigEndian.PutUint32(inexactElst[12:16], 0xffffffff)
	binary.BigEndian.PutUint32(inexactElst[16:20], 0x00010000)
	binary.BigEndian.PutUint32(inexactElst[20:24], sr)
	binary.BigEndian.PutUint32(inexactElst[24:28], 4096)
	binary.BigEndian.PutUint32(inexactElst[28:32], 0x00010000)

	exactElst := make([]byte, 8+12)
	binary.BigEndian.PutUint32(exactElst[4:8], 1)
	binary.BigEndian.PutUint32(exactElst[8:12], sr)
	binary.BigEndian.PutUint32(exactElst[12:16], 4096)
	binary.BigEndian.PutUint32(exactElst[16:20], 0x00010000)

	inexactPath := filepath.Join(dir, "inexact.m4a")
	exactPath := filepath.Join(dir, "exact.m4a")
	if err := os.WriteFile(inexactPath, makeM4A(inexactElst), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exactPath, makeM4A(exactElst), 0o644); err != nil {
		t.Fatal(err)
	}

	jobs := NewJobs(Pipeline{})
	defer jobs.Close()
	jobs.aiBeatgrid = func() bool { return true }

	metaInexact, resInexact, err := jobs.analyzeImportFile(inexactPath, nil)
	if err != nil {
		t.Fatalf("analyzeImportFile(inexact): %v", err)
	}
	metaExact, resExact, err := jobs.analyzeImportFile(exactPath, nil)
	if err != nil {
		t.Fatalf("analyzeImportFile(exact): %v", err)
	}
	if metaInexact.Decoder != "avdec" || metaExact.Decoder != "avdec" {
		t.Fatalf("unexpected decoders: inexact=%q exact=%q", metaInexact.Decoder, metaExact.Decoder)
	}
	peakBin := func(ov []analyzer.WavePoint) int {
		bestIdx, bestVal := -1, 0
		for i, p := range ov {
			if v := int(p.LowValue); v > bestVal {
				bestVal = v
				bestIdx = i
			}
		}
		return bestIdx
	}
	inexactBin := peakBin(resInexact.Overview)
	exactBin := peakBin(resExact.Overview)
	wantShiftBins := int(math.Round(4096.0 / resInexact.OverviewSamplesPerEntry))
	if inexactBin <= 0 || exactBin <= 0 || (inexactBin-exactBin) < wantShiftBins-1 || (inexactBin-exactBin) > wantShiftBins+1 {
		t.Fatalf("overview peak did not shift as expected: inexactBin=%d exactBin=%d wantDiff~%d (spe=%.2f)",
			inexactBin, exactBin, wantShiftBins, resInexact.OverviewSamplesPerEntry)
	}

	// Native go-mp3 fallback (avdec absent) decodes on Engine timeline already: must NOT double-shift even when ProbeTimeline reports -1152.
	t.Setenv("ENGINEX_AVDEC", filepath.Join(dir, "missing-avdec"))
	mp3Frame := make([]byte, 417) // MPEG-1 Layer III, 128 kbps, 44100 Hz
	copy(mp3Frame, []byte{0xff, 0xfb, 0x90, 0x00})
	tagged := append(make([]byte, 16), bytes.Repeat(mp3Frame, 200)...)
	copy(tagged[16+36:], "Xing")
	mp3Path := filepath.Join(dir, "tagged.mp3")
	if err := os.WriteFile(mp3Path, tagged, 0o644); err != nil {
		t.Fatal(err)
	}
	tl, terr := analyzer.ProbeTimeline(mp3Path)
	if terr != nil || !tl.Exact || tl.FFmpegToEngineSamples != -1152 {
		t.Fatalf("unexpected tagged mp3 timeline: %+v, err=%v", tl, terr)
	}
	metaMP3, resMP3, err := jobs.analyzeImportFile(mp3Path, nil)
	if err != nil {
		t.Fatalf("analyzeImportFile(mp3): %v", err)
	}
	if metaMP3.Decoder != "mp3" {
		t.Fatalf("expected native mp3 decoder, got %q", metaMP3.Decoder)
	}
	s, err := analyzer.OpenStream(mp3Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	wantMP3, _, err := analyzer.AnalyzeStream(s, analyzer.StreamAnalyzeOptions{SkipKey: true})
	if err != nil {
		t.Fatal(err)
	}
	_, gotOV, _ := analyzer.PerformanceBlobsRaw(resMP3)
	_, wantOV, _ := analyzer.PerformanceBlobsRaw(wantMP3)
	if !bytes.Equal(gotOV, wantOV) {
		t.Fatal("native mp3 overview was altered instead of preserving Engine-timeline coordinates")
	}

	// QA P2-6: progressive OnOverview must be omitted when ShiftOverview shifts non-MP3 bins,
	// while zero-shift tracks continue streaming progressive overview blocks.
	t.Setenv("ENGINEX_AVDEC", helper)
	var exactBlocks, inexactBlocks int
	if _, exactRes, err := jobs.analyzeLocalFileProgress(exactPath, nil, func([]byte) error {
		exactBlocks++
		return nil
	}); err != nil {
		t.Fatalf("analyzeLocalFileProgress(exact): %v", err)
	} else if exactBlocks != 0 || len(exactRes.Overview) != analyzer.OverviewEntries {
		t.Fatalf("exact progressive blocks=%d len(overview)=%d, want 0/%d", exactBlocks, len(exactRes.Overview), analyzer.OverviewEntries)
	}
	if _, inexactRes, err := jobs.analyzeLocalFileProgress(inexactPath, nil, func([]byte) error {
		inexactBlocks++
		return nil
	}); err != nil {
		t.Fatalf("analyzeLocalFileProgress(inexact): %v", err)
	} else if inexactBlocks == 0 || len(inexactRes.Overview) != analyzer.OverviewEntries {
		t.Fatalf("inexact progressive blocks=%d len(overview)=%d, want >0/%d", inexactBlocks, len(inexactRes.Overview), analyzer.OverviewEntries)
	}
}
