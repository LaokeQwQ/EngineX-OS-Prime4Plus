package analyzer

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

func TestComputeOverviewPeaksRejectsTruncatedFLACAndWAV(t *testing.T) {
	dir := t.TempDir()
	song := testaudio.Song(4)

	// 1. Truncated FLAC (header declares full NSamples, file cut halfway through frames).
	var flacBuf bytes.Buffer
	if err := testaudio.FLAC(&flacBuf, song); err != nil {
		t.Fatal(err)
	}
	fullFLAC := flacBuf.Bytes()
	// Cut at a frame boundary roughly halfway through (or mid-stream).
	truncFLAC := filepath.Join(dir, "trunc.flac")
	if err := os.WriteFile(truncFLAC, fullFLAC[:len(fullFLAC)/2], 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ComputeOverviewPeaks(context.Background(), truncFLAC, nil); err == nil {
		t.Fatal("ComputeOverviewPeaks accepted truncated FLAC")
	}

	// 2. Truncated WAV (whole frames, cut short of declared data chunk size).
	fullWAV := testaudio.WAV(song)
	// Strip an exact multiple of 2 bytes (mono 16-bit frame) from the end.
	cut := len(fullWAV) - 4096
	if cut <= 44 {
		t.Fatalf("unexpectedly short WAV: %d", len(fullWAV))
	}
	truncWAV := filepath.Join(dir, "trunc.wav")
	if err := os.WriteFile(truncWAV, fullWAV[:cut], 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ComputeOverviewPeaks(context.Background(), truncWAV, nil); err == nil {
		t.Fatal("ComputeOverviewPeaks accepted truncated WAV")
	}
}

func TestComputeOverviewPeaksCancelsMidDecodeWithNilTicker(t *testing.T) {
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "long.wav")
	if err := os.WriteFile(wavPath, testaudio.WAV(testaudio.Song(4)), 0644); err != nil {
		t.Fatal(err)
	}
	// Cancel context after a few ticks by wrapping a cancellable ctx that cancels on first tick.
	ctx, cancel := context.WithCancel(context.Background())
	// Verify ctxTicker stops computeWAVPeaks mid-stream when ticker is nil in ComputeOverviewPeaks.
	var calls int
	r := &cancelAfterReads{
		r:      bytes.NewReader(testaudio.WAV(testaudio.Song(4))),
		after:  2,
		cancel: cancel,
		calls:  &calls,
	}
	if _, err := computeWAVPeaks(r, ctxTicker{ctx: ctx}); !errors.Is(err, context.Canceled) {
		t.Fatalf("computeWAVPeaks with ctxTicker: err=%v, want context.Canceled", err)
	}
	// Already canceled ctx with nil ticker returns immediately.
	if _, err := ComputeOverviewPeaks(ctx, wavPath, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("ComputeOverviewPeaks canceled ctx: err=%v, want context.Canceled", err)
	}
}

type cancelAfterReads struct {
	r      *bytes.Reader
	after  int
	cancel context.CancelFunc
	calls  *int
}

func (c *cancelAfterReads) Read(p []byte) (int, error) {
	*c.calls++
	if *c.calls == c.after {
		c.cancel()
	}
	return c.r.Read(p)
}

func TestDecodeFLACDoesNotPreallocate128MiBOnCraftedHeader(t *testing.T) {
	// 42-byte FLAC with valid STREAMINFO claiming 32M samples and no frames.
	hdr := make([]byte, 4+4+34)
	copy(hdr[0:4], "fLaC")
	hdr[4] = 0x80 // last metadata block, type 0 (STREAMINFO)
	hdr[7] = 34   // block length 34
	// min/max block size = 4096
	binary.BigEndian.PutUint16(hdr[8:10], 4096)
	binary.BigEndian.PutUint16(hdr[10:12], 4096)
	// sampleRate=44100 (20 bits), channels=1 (3 bits: 0), bps=16 (5 bits: 15), totalSamples=32_000_000 (36 bits)
	const sr = 44100
	const total = uint64(32000000)
	hdr[18] = byte((sr >> 12) & 0xff)
	hdr[19] = byte((sr >> 4) & 0xff)
	hdr[20] = byte((sr&0xf)<<4) | 0 | byte((15>>4)&1)
	hdr[21] = byte((15&0xf)<<4) | byte((total>>32)&0xf)
	binary.BigEndian.PutUint32(hdr[22:26], uint32(total))

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := DecodeFLAC(bytes.NewReader(hdr))
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Fatal("crafted empty FLAC header succeeded")
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 16<<20 {
		t.Fatalf("crafted 42-byte FLAC allocated %d bytes (want < 16 MiB)", alloc)
	}
}

func TestFastFLACDetectsCorruptFrameCRC16(t *testing.T) {
	var buf bytes.Buffer
	if err := testaudio.FLAC(&buf, testaudio.Song(2)); err != nil {
		t.Fatal(err)
	}
	data := append([]byte(nil), buf.Bytes()...)
	// Flip a bit in the final frame CRC-16 byte.
	data[len(data)-1] ^= 0x01
	_, err := computeFLACPeaksFast(bytes.NewReader(data), nil)
	if !errors.Is(err, errFastFLACFallback) {
		t.Fatalf("corrupted FLAC CRC-16: err=%v, want errFastFLACFallback", err)
	}
}

func TestPeakFilterBankRejectsZeroBPS(t *testing.T) {
	if _, err := newPeakFilterBank(44100, 2, 0, 1000); err == nil {
		t.Fatal("newPeakFilterBank accepted bps=0")
	}
}

func TestGrowSamplesCapsCapacity(t *testing.T) {
	s := make([]float32, 0, 600)
	s = growSamples(s, 700, 1000)
	if cap(s) > 1000 {
		t.Fatalf("growSamples capacity %d exceeded maxSamples 1000", cap(s))
	}
}

func TestCombSearchTickCadence(t *testing.T) {
	env := make([]float64, 512)
	for i := 0; i < len(env); i += 43 {
		env[i] = 1
	}
	var ticks atomic.Int64
	th := tickerFunc(funcTicker(func() error {
		ticks.Add(1)
		return nil
	}))
	_, _, ok, err := combSearch(env, 86.13, 120, 0.5, 0.05, 0.5, th)
	if err != nil || !ok {
		t.Fatalf("combSearch: ok=%v err=%v", ok, err)
	}
	// ~21 BPM steps * ~86 phases = ~1806 iterations -> only tick(0) fires (1 tick, not 1806!).
	if got := ticks.Load(); got > 4 {
		t.Fatalf("combSearch called Ticker.Tick %d times (expected <= 4, not per-iteration)", got)
	}
}

type funcTicker func() error

func (f funcTicker) Tick() error { return f() }
