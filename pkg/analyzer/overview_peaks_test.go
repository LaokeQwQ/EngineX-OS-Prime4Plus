package analyzer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
)

func TestOverviewFileFingerprint(t *testing.T) {
	dir := t.TempDir()

	// Empty file
	empty := filepath.Join(dir, "empty.bin")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	gotEmpty, err := OverviewFileFingerprint(empty)
	if err != nil {
		t.Fatal(err)
	}
	var z [8]byte
	wantEmpty := sha256.Sum256(z[:])
	if gotEmpty != hex.EncodeToString(wantEmpty[:]) {
		t.Fatalf("empty fingerprint: got %s want %x", gotEmpty, wantEmpty)
	}

	// Exact 64 KiB boundary (single head read, no duplicate tail read)
	exact := filepath.Join(dir, "exact.bin")
	buf64k := bytes.Repeat([]byte{0x5a, 0xa5}, 32<<10)
	if err := os.WriteFile(exact, buf64k, 0o644); err != nil {
		t.Fatal(err)
	}
	got64, err := OverviewFileFingerprint(exact)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	binary.LittleEndian.PutUint64(z[:], uint64(len(buf64k)))
	h.Write(z[:])
	h.Write(buf64k)
	if got64 != hex.EncodeToString(h.Sum(nil)) {
		t.Fatalf("64k fingerprint mismatch: %s", got64)
	}

	// >128 KiB file: changing middle bytes stays identical, changing tail changes fingerprint
	big := filepath.Join(dir, "big.bin")
	data := make([]byte, 200<<10)
	for i := range data {
		data[i] = byte(i * 31)
	}
	if err := os.WriteFile(big, data, 0o644); err != nil {
		t.Fatal(err)
	}
	fp1, err := OverviewFileFingerprint(big)
	if err != nil {
		t.Fatal(err)
	}
	data[100<<10] ^= 0xff // middle
	if err := os.WriteFile(big, data, 0o644); err != nil {
		t.Fatal(err)
	}
	fp2, err := OverviewFileFingerprint(big)
	if err != nil {
		t.Fatal(err)
	}
	if fp1 != fp2 {
		t.Fatalf("middle byte change altered fingerprint: %s != %s", fp1, fp2)
	}
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(big, data, 0o644); err != nil {
		t.Fatal(err)
	}
	fp3, err := OverviewFileFingerprint(big)
	if err != nil {
		t.Fatal(err)
	}
	if fp1 == fp3 {
		t.Fatalf("tail byte change did not alter fingerprint")
	}
}

func writeWAVHeader(w *bytes.Buffer, sr, ch, bps, nSamples int) {
	dataBytes := nSamples * ch * (bps / 8)
	w.WriteString("RIFF")
	_ = binary.Write(w, binary.LittleEndian, uint32(36+dataBytes))
	w.WriteString("WAVE")
	w.WriteString("fmt ")
	_ = binary.Write(w, binary.LittleEndian, uint32(16))
	_ = binary.Write(w, binary.LittleEndian, uint16(1))
	_ = binary.Write(w, binary.LittleEndian, uint16(ch))
	_ = binary.Write(w, binary.LittleEndian, uint32(sr))
	_ = binary.Write(w, binary.LittleEndian, uint32(sr*ch*(bps/8)))
	_ = binary.Write(w, binary.LittleEndian, uint16(ch*(bps/8)))
	_ = binary.Write(w, binary.LittleEndian, uint16(bps))
	w.WriteString("data")
	_ = binary.Write(w, binary.LittleEndian, uint32(dataBytes))
}

func TestOverviewSidecarRoundTripAndRejectsCorruption(t *testing.T) {
	dir := t.TempDir()
	wav := filepath.Join(dir, "tone.wav")
	sr, n := 44100, 44100*6
	var rawWAV bytes.Buffer
	writeWAVHeader(&rawWAV, sr, 2, 16, n)
	for i := 0; i < n; i++ {
		s := int16(20000 * math.Sin(2*math.Pi*120*float64(i)/float64(sr)))
		_ = binary.Write(&rawWAV, binary.LittleEndian, s)
		_ = binary.Write(&rawWAV, binary.LittleEndian, s)
	}
	if err := os.WriteFile(wav, rawWAV.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	ov, err := ComputeOverviewPeaks(context.Background(), wav, nil)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := OverviewFileFingerprint(wav)
	if err != nil {
		t.Fatal(err)
	}
	sidecar, err := WriteOverviewSidecar(filepath.Join(dir, "ov"), fp, ov, 3)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := os.ReadFile(sidecar)
	if err != nil {
		t.Fatal(err)
	}
	raw, z, err := ParseOverviewSidecar(blob)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, ov.Raw[:]) || !bytes.Equal(z, ov.Compressed) {
		t.Fatalf("roundtrip bytes differ")
	}

	// Reject corrupt magic, CRC bit flip, truncation, bad header, and out-of-range byte
	badMagic := append([]byte(nil), blob...)
	badMagic[0] = 'X'
	if _, _, err := ParseOverviewSidecar(badMagic); err == nil {
		t.Fatal("accepted bad magic")
	}
	badCRC := append([]byte(nil), blob...)
	badCRC[30] ^= 1
	if _, _, err := ParseOverviewSidecar(badCRC); err == nil {
		t.Fatal("accepted bad CRC")
	}
	if _, _, err := ParseOverviewSidecar(blob[:len(blob)-1]); err == nil {
		t.Fatal("accepted truncated sidecar")
	}

	// Re-encode with corrupt raw value (> 127) must be rejected by EncodeOverviewSidecar
	badRaw := ov.Raw
	badRaw[24] = 128
	if _, err := EncodeOverviewSidecar(badRaw[:], ov.Compressed); err == nil {
		t.Fatal("accepted band byte > 127")
	}

	// Verify LRU pruning cap (maxEntries = 3)
	ovDir := filepath.Join(dir, "ov")
	for i := 1; i <= 4; i++ {
		time.Sleep(5 * time.Millisecond)
		f2 := make([]byte, 64)
		for k := range f2 {
			f2[k] = byte('a' + i)
		}
		if _, err := WriteOverviewSidecar(ovDir, string(f2), ov, 3); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(ovDir)
	ovCount := 0
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".ov" {
			ovCount++
		}
	}
	if ovCount != 3 {
		t.Fatalf("LRU cap failed: got %d .ov files want 3", ovCount)
	}
}

func TestBandPeakSeparationAndFastFLACParity(t *testing.T) {
	dir := t.TempDir()
	sr := 44100
	n := sr * 6 // 2s 90 Hz (low), 2s 1000 Hz (mid), 2s 6000 Hz (high)
	flacPath := filepath.Join(dir, "bands.flac")

	// Write multi-band 16-bit stereo FLAC using mewkiz/flac (variable LPC & FIXED frames)
	f, err := os.Create(flacPath)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := flac.NewEncoder(f, &meta.StreamInfo{
		BlockSizeMin:  4096,
		BlockSizeMax:  4096,
		SampleRate:    uint32(sr),
		NChannels:     2,
		BitsPerSample: 16,
		NSamples:      uint64(n),
	})
	if err != nil {
		t.Fatal(err)
	}
	const bs = 4096
	for off := 0; off < n; off += bs {
		cur := bs
		if off+cur > n {
			cur = n - off
		}
		s0 := make([]int32, cur)
		s1 := make([]int32, cur)
		for i := 0; i < cur; i++ {
			pos := off + i
			tSec := float64(pos) / float64(sr)
			var freq float64
			switch {
			case pos < sr*2:
				freq = 90
			case pos < sr*4:
				freq = 1000
			default:
				freq = 6000
			}
			v := int32(28000 * math.Sin(2*math.Pi*freq*tSec))
			s0[i] = v
			s1[i] = -v / 2
		}
		fr := &frame.Frame{
			Header: frame.Header{
				BlockSize:     uint16(cur),
				SampleRate:    uint32(sr),
				Channels:      frame.ChannelsLR,
				BitsPerSample: 16,
			},
			Subframes: []*frame.Subframe{
				{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: s0, NSamples: cur},
				{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: s1, NSamples: cur},
			},
		}
		if err := enc.WriteFrame(fr); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	// Fast FLAC path vs mewkiz/flac slow fallback path must agree
	fastOv, err := ComputeOverviewPeaks(context.Background(), flacPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	rawF, err := os.Open(flacPath)
	if err != nil {
		t.Fatal(err)
	}
	slowOv, err := computeFLACPeaksSlow(rawF, nil)
	rawF.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fastOv.Raw[:], slowOv.Raw[:]) {
		t.Fatalf("fast FLAC and slow FLAC differed")
	}

	// Verify band dominance in each third (skipping boundary bins where filters ring)
	lowBin := 24 + 170*3
	midBin := 24 + 512*3
	highBin := 24 + 850*3
	if fastOv.Raw[lowBin] <= fastOv.Raw[midBin]*2 || fastOv.Raw[lowBin] < 80 {
		t.Fatalf("expected Low dominance at 90Hz, got bin=%v", fastOv.Raw[lowBin:lowBin+3])
	}
	if fastOv.Raw[midBin+1] <= fastOv.Raw[midBin]*2 || fastOv.Raw[midBin+1] < 80 {
		t.Fatalf("expected Mid dominance at 1kHz, got bin=%v", fastOv.Raw[midBin:midBin+3])
	}
	if fastOv.Raw[highBin+2] <= fastOv.Raw[highBin]*2 || fastOv.Raw[highBin+2] < 80 {
		t.Fatalf("expected High dominance at 6kHz, got bin=%v", fastOv.Raw[highBin:highBin+3])
	}
}

func TestMP4ReturnsUnsupportedOverviewFormat(t *testing.T) {
	dir := t.TempDir()
	mp4 := filepath.Join(dir, "track.mp4")
	if err := os.WriteFile(mp4, []byte("\x00\x00\x00\x18ftypM4A \x00\x00\x00\x00M4A isom"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := ComputeOverviewPeaks(context.Background(), mp4, nil)
	if !errors.Is(err, ErrUnsupportedOverviewFormat) {
		t.Fatalf("got %v, want ErrUnsupportedOverviewFormat", err)
	}
}

func TestComputeOverviewPeaksRespectsCanceledContext(t *testing.T) {
	dir := t.TempDir()
	wav := filepath.Join(dir, "c.wav")
	_ = os.WriteFile(wav, []byte("RIFF\x24\x00\x00\x00WAVE"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ComputeOverviewPeaks(ctx, wav, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v want context.Canceled", err)
	}
}

func TestOverviewSidecarRejectsCompressedRawMismatch(t *testing.T) {
	dir := t.TempDir()
	wav := filepath.Join(dir, "tone.wav")
	sr, n := 44100, 44100*4
	var rawWAV bytes.Buffer
	writeWAVHeader(&rawWAV, sr, 2, 16, n)
	for i := 0; i < n; i++ {
		s := int16(18000 * math.Sin(2*math.Pi*140*float64(i)/float64(sr)))
		_ = binary.Write(&rawWAV, binary.LittleEndian, s)
		_ = binary.Write(&rawWAV, binary.LittleEndian, s)
	}
	if err := os.WriteFile(wav, rawWAV.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	ov, err := ComputeOverviewPeaks(context.Background(), wav, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Valid CRC over a 0-byte qCompress payload (prefix 0, empty deflate stream).
	emptyZ, err := enginedb.QCompress(nil)
	if err != nil {
		t.Fatal(err)
	}
	badEmpty, err := EncodeOverviewSidecar(ov.Raw[:], emptyZ)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseOverviewSidecar(badEmpty); err == nil {
		t.Fatal("ParseOverviewSidecar accepted valid-CRC sidecar whose compressed half inflates to 0 bytes")
	}

	// Valid CRC over a 3099-byte qCompress payload whose contents differ from raw.
	otherRaw := ov.Raw
	otherRaw[24] ^= 0x3f
	otherZ, err := enginedb.QCompress(otherRaw[:])
	if err != nil {
		t.Fatal(err)
	}
	badMismatch, err := EncodeOverviewSidecar(ov.Raw[:], otherZ)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseOverviewSidecar(badMismatch); err == nil {
		t.Fatal("ParseOverviewSidecar accepted valid-CRC sidecar whose compressed half does not match raw")
	}
}

func TestOverviewPeaksAdditionalFormats(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not available to generate test fixtures")
	}
	for _, tc := range []struct{ ext, codec string }{
		{"m4a", "aac"}, {"m4a", "alac"}, {"aiff", "pcm_s16be"}, {"caf", "alac"}, {"opus", "libopus"}, {"aac", "aac"}, {"wma", "wmav2"}, {"wav", "adpcm_ima_wav"},
	} {
		t.Run(tc.ext+"_"+tc.codec, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fixture."+tc.ext)
			out, err := exec.Command(ffmpeg, "-v", "error", "-nostdin", "-f", "lavfi", "-i", "sine=frequency=700:sample_rate=44100:duration=1", "-c:a", tc.codec, path).CombinedOutput()
			if err != nil {
				t.Fatalf("generate fixture: %v: %s", err, out)
			}
			p, err := ComputeOverviewPeaks(context.Background(), path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Raw) != 3099 || p.Samples < 40000 {
				t.Fatalf("unexpected overview size %d, samples %d", len(p.Raw), p.Samples)
			}
			if err := validateOverviewRaw(p.Raw[:]); err != nil {
				t.Fatal(err)
			}
			if bytes.Count(p.Raw[24:3096], []byte{0}) == 3072 {
				t.Fatal("no waveform energy")
			}
		})
	}
}

func TestOverviewPeaksMP3HelperPreservesStereoAndFallback(t *testing.T) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg needed to generate mono and out-of-phase stereo MP3 fixtures")
	}
	dir := t.TempDir()
	for _, tc := range []struct {
		label, expr string
		channels    int
	}{
		{"mono", "0.3*sin(2*PI*310*t)", 1},
		{"stereo", "0.3*sin(2*PI*310*t)|-0.3*sin(2*PI*310*t)", 2},
	} {
		t.Run(tc.label, func(t *testing.T) {
			path := filepath.Join(dir, tc.label+".mp3")
			out, err := exec.Command(bin, "-v", "error", "-f", "lavfi", "-i", "aevalsrc="+tc.expr+":s=44100:d=1", "-ac", strconv.Itoa(tc.channels), "-c:a", "libmp3lame", path).CombinedOutput()
			if err != nil {
				t.Fatalf("generate MP3: %v: %s", err, out)
			}
			helper := filepath.Join(dir, "avdec-"+tc.label)
			payload := writeFakeEXADPayload(t, dir, tc.label+".exad", 32000, 32000)
			d, err := os.ReadFile(payload)
			if err != nil {
				t.Fatal(err)
			}
			binary.LittleEndian.PutUint32(d[8:12], uint32(tc.channels))
			copy(d[16:], "mp3")
			if err := os.WriteFile(payload, d, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(helper, []byte("#!/bin/sh\nexec cat '"+payload+"'\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ENGINEX_AVDEC", helper)
			got, err := ComputeOverviewPeaks(context.Background(), path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.channels == 1 {
				if got.SampleRate != 32000 || got.Samples != 32000 {
					t.Fatalf("mono helper not used: %+v", got.SampleRate)
				}
			} else if got.Channels != 2 || got.SampleRate != 44100 || bytes.Count(got.Raw[24:3096], []byte{0}) == 3072 {
				t.Fatalf("stereo lost through helper: channels=%d rate=%d", got.Channels, got.SampleRate)
			}
			if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 3\n"), 0700); err != nil {
				t.Fatal(err)
			}
			fallback, err := ComputeOverviewPeaks(context.Background(), path, nil)
			if err != nil || fallback.SampleRate != 44100 {
				t.Fatalf("native fallback: rate or error: %v", err)
			}
			if tc.channels == 2 && got.Raw != fallback.Raw {
				t.Fatal("helper presence changed stereo bytes")
			}
		})
	}
}

func TestOverviewPeaksMP3StereoAVDecPreservesOutOfPhasePeaks(t *testing.T) {
	dir := t.TempDir()
	mp3Path := filepath.Join(dir, "dummy.mp3")
	// Minimal MP3 sync header so sniffMP3Sync routes into sniffMP3Sync case.
	mp3Hdr := append([]byte{0xff, 0xfb, 0x90, 0x00}, make([]byte, 512)...)
	if err := os.WriteFile(mp3Path, mp3Hdr, 0600); err != nil {
		t.Fatal(err)
	}

	const sr = 44100
	const frames = 22050
	var exa3 bytes.Buffer
	var hdr [40]byte
	copy(hdr[0:4], "EXA3")
	binary.LittleEndian.PutUint32(hdr[4:8], sr)
	binary.LittleEndian.PutUint32(hdr[8:12], 2)
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], "mp3")
	binary.LittleEndian.PutUint64(hdr[32:40], frames)
	exa3.Write(hdr[:])
	for i := 0; i < frames; i++ {
		s := float32(0.45 * math.Sin(2*math.Pi*310*float64(i)/sr))
		_ = binary.Write(&exa3, binary.LittleEndian, s)
		_ = binary.Write(&exa3, binary.LittleEndian, -s)
	}
	payload := filepath.Join(dir, "stereo.exa3")
	if err := os.WriteFile(payload, exa3.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(dir, "avdec-exa3")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nif [ \"$1\" = \"--framed-stereo\" ]; then exec cat '"+payload+"'; fi\nexit 2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", helper)

	got, err := ComputeOverviewPeaks(context.Background(), mp3Path, nil)
	if err != nil {
		t.Fatalf("EXA3 stereo ComputeOverviewPeaks: %v", err)
	}
	if got.Channels != 2 || got.SampleRate != sr || got.Samples != frames {
		t.Fatalf("got channels=%d sr=%d samples=%d, want 2/%d/%d", got.Channels, got.SampleRate, got.Samples, sr, frames)
	}
	if bytes.Count(got.Raw[24:3096], []byte{0}) == 3072 {
		t.Fatal("out-of-phase EXA3 stereo peaks collapsed to zero")
	}

	// Verify context cancellation surfaces instead of falling back.
	slowHelper := filepath.Join(dir, "avdec-slow")
	if err := os.WriteFile(slowHelper, []byte("#!/bin/sh\nsleep 2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", slowHelper)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := ComputeOverviewPeaks(ctx, mp3Path, nil); err == nil {
		t.Fatal("expected canceled EXA3 helper to fail without falling back")
	}
}
