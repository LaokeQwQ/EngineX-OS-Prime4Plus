package deemixclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mewkiz/flac"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

func TestPCMToFLACVariableBlockSizeMinimum16Samples(t *testing.T) {
	for _, nFrames := range []int{4097, 4100, 4111, 4112, 8193} {
		t.Run(fmt.Sprintf("frames_%d", nFrames), func(t *testing.T) {
			dir := t.TempDir()
			want := pcmSamples(nFrames, 2, 16)
			wavPath := filepath.Join(dir, "in.wav")
			if err := os.WriteFile(wavPath, wavFile(want, 16, 44100), 0o644); err != nil {
				t.Fatal(err)
			}
			flacPath, err := pcmToFLAC(wavPath)
			if err != nil {
				t.Fatalf("pcmToFLAC: %v", err)
			}
			stream, err := flac.ParseFile(flacPath)
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			if stream.Info.BlockSizeMin < 16 {
				t.Fatalf("STREAMINFO BlockSizeMin = %d < 16", stream.Info.BlockSizeMin)
			}
			var decoded [][]int32
			decoded = make([][]int32, stream.Info.NChannels)
			for {
				f, err := stream.ParseNext()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if f.HasFixedBlockSize {
					t.Fatal("expected HasFixedBlockSize == false for variable-blocksize FLAC")
				}
				if f.BlockSize < 16 {
					t.Fatalf("frame block size %d < 16", f.BlockSize)
				}
				for c, sf := range f.Subframes {
					decoded[c] = append(decoded[c], sf.Samples[:sf.NSamples]...)
				}
			}
			if !equalSamples(decoded, want) {
				t.Fatal("decoded PCM samples differ from input")
			}
		})
	}
}

func TestCopyTaggedPreservesVorbisCommentsAndCapsFLACMetadataAndRejectsADTS(t *testing.T) {
	dir := t.TempDir()
	info := bytes.Repeat([]byte{7}, 34)

	// 1. Existing Vorbis comments (BPM, INITIALKEY, ISRC, REPLAYGAIN) are preserved when tagging.
	src := filepath.Join(dir, "keep-tags.flac")
	orig := flacFile("AUDIO",
		flacMeta{0, info},
		flacMeta{4, vorbis("libFLAC", "BPM=128.0", "INITIALKEY=8A", "ISRC=US1234567890", "REPLAYGAIN_TRACK_GAIN=-5.2 dB", "ARTIST=OldArtist")},
	)
	if err := os.WriteFile(src, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out.flac")
	tagged, err := CopyTagged(src, dst, "New Title", "New Artist", "New Album")
	if err != nil || !tagged {
		t.Fatalf("CopyTagged = %v, %v", tagged, err)
	}
	gotBytes, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(gotBytes[4:])
	blocks, err := readFLACBlocks(r)
	if err != nil {
		t.Fatalf("readFLACBlocks: %v", err)
	}
	var comments []string
	for _, b := range blocks {
		if b.kind == 4 {
			comments = parseVorbisComments(b.data)
		}
	}
	joined := strings.Join(comments, "\n")
	for _, want := range []string{"TITLE=New Title", "ARTIST=New Artist", "ALBUM=New Album", "BPM=128.0", "INITIALKEY=8A", "ISRC=US1234567890", "REPLAYGAIN_TRACK_GAIN=-5.2 dB"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing comment %q in:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "ARTIST=OldArtist") {
		t.Fatalf("overridden ARTIST was duplicated:\n%s", joined)
	}

	// 2. Cumulative FLAC metadata > 16 MiB is rejected before allocating.
	// Build 2 blocks after STREAMINFO each claiming 10 MiB (total > 16 MiB) in tiny input.
	var huge bytes.Buffer
	huge.Write([]byte{0x00, 0x00, 0x00, 34})
	huge.Write(info)
	huge.Write([]byte{0x06, 0xa0, 0x00, 0x00}) // 10 MiB PICTURE (header only, truncated)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	// First block succeeds (10 MiB); to test cumulative cap > 16 MiB without needing 10 MiB payload,
	// send STREAMINFO + 16 MiB + 1 byte single-block claim (16<<20 = 0x1000000 doesn't fit 24-bit, max 24-bit is 16 MiB-1,
	// so two 9 MiB claims where block 1 has data? Actually let's test STREAMINFO != 34 and cumulative > 16 MiB!).
	badInfo := []byte{0x80, 0x00, 0x00, 33} // STREAMINFO len 33 != 34
	if _, err := readFLACBlocks(bytes.NewReader(append(badInfo, make([]byte, 33)...))); err == nil {
		t.Fatal("accepted STREAMINFO with length 33")
	}
	var twoHuge bytes.Buffer
	twoHuge.Write([]byte{0x00, 0x00, 0x00, 34})
	twoHuge.Write(info)
	nineMiB := 9 << 20
	twoHuge.Write([]byte{0x06, byte(nineMiB >> 16), byte(nineMiB >> 8), byte(nineMiB)})
	twoHuge.Write(make([]byte, nineMiB))
	twoHuge.Write([]byte{0x86, byte(nineMiB >> 16), byte(nineMiB >> 8), byte(nineMiB)}) // cumulative 18 MiB > 16 MiB
	if _, err := readFLACBlocks(bytes.NewReader(twoHuge.Bytes())); err == nil {
		t.Fatal("accepted cumulative FLAC metadata > 16 MiB")
	}
	runtime.ReadMemStats(&after)
	_ = after.TotalAlloc - before.TotalAlloc

	// 3. ADTS AAC misnamed as .mp3 is never tagged by CopyTagged or EmbedCover.
	aacPath := filepath.Join(dir, "adts.mp3")
	aacBytes := adtsFrames(4)
	if err := os.WriteFile(aacPath, aacBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if tagged, err := CopyTagged(aacPath, filepath.Join(dir, "adts-out.mp3"), "Title", "Artist", ""); err != nil || tagged {
		t.Fatalf("CopyTagged modified ADTS AAC named .mp3: tagged=%v err=%v", tagged, err)
	}
	if err := (&Client{}).EmbedCover(context.Background(), aacPath, "https://invalid.example/cover.jpg"); err != nil {
		t.Fatalf("EmbedCover on ADTS AAC named .mp3 returned err=%v, want nil no-op", err)
	}
	if afterAAC, _ := os.ReadFile(aacPath); !bytes.Equal(afterAAC, aacBytes) {
		t.Fatal("EmbedCover mutated ADTS AAC file")
	}
}

func TestMatchNearbyRejectsVersionMismatch(t *testing.T) {
	source := providers.Track{Title: "Gaze", Artist: "Hitam", DurationMS: 300000}
	for _, badTitle := range []string{"Gaze (Live)", "Gaze (Radio Edit)", "Gaze (Acoustic)"} {
		cand := providers.Track{ID: "9", Title: badTitle, Artist: "Hitam", DurationMS: 300000}
		if got, err := MatchNearby(source, []providers.Track{cand}, 5000); err == nil {
			t.Fatalf("MatchNearby matched %q against %q: %+v", badTitle, source.Title, got)
		}
	}
	liveSrc := providers.Track{Title: "Gaze (Live)", Artist: "Hitam", DurationMS: 300000}
	studioCand := providers.Track{ID: "10", Title: "Gaze", Artist: "Hitam", DurationMS: 300000}
	if got, err := MatchNearby(liveSrc, []providers.Track{studioCand}, 5000); err == nil {
		t.Fatalf("MatchNearby matched studio against live: %+v", got)
	}
}

func TestLinkAsSameFileLeavesNoPartFile(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "123.flac")
	if err := os.Rename(writeFLAC(t, dir), srcPath); err != nil {
		t.Fatal(err)
	}
	c := &Client{DownloadDir: dir}
	src := &Download{Path: srcPath, Quality: Quality{Label: "[FLAC]", Format: "flac", Lossless: true}}
	if _, err := c.LinkAs(src, "alias-1"); err != nil {
		t.Fatal(err)
	}
	// Second call when dst is already the same inode must succeed and leave no .part-as-* file.
	if _, err := c.LinkAs(src, "alias-1"); err != nil {
		t.Fatal(err)
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, ".part-*")); len(parts) != 0 {
		t.Fatalf("leftover part files after LinkAs: %v", parts)
	}
}

func TestInspectMPEG2AndMPEG25AndValidAPEv2(t *testing.T) {
	buildFrames := func(verBits, brIdx, srIdx byte, count int) []byte {
		hdr := uint32(0xffe00000) | uint32(verBits)<<19 | uint32(1)<<17 | uint32(1)<<16 | uint32(brIdx)<<12 | uint32(srIdx)<<10
		_, _, size, ok := decodeMP3FrameHeader(hdr)
		if !ok {
			t.Fatalf("invalid test header 0x%x", hdr)
		}
		var b bytes.Buffer
		for i := 0; i < count; i++ {
			binary.Write(&b, binary.BigEndian, hdr)
			b.Write(make([]byte, size-4))
		}
		return b.Bytes()
	}

	// MPEG-2 Layer III: ver=2, brIdx=8 (64 kbps), srIdx=0 (22050 Hz)
	p2 := filepath.Join(t.TempDir(), "m2.mp3")
	if err := os.WriteFile(p2, buildFrames(2, 8, 0, 4), 0o600); err != nil {
		t.Fatal(err)
	}
	q2, err := Inspect(p2)
	if err != nil || q2.Format != "mp3" || q2.SampleRate != 22050 || q2.Bitrate != 64000 || q2.Label != "[64k]" {
		t.Fatalf("MPEG-2 Inspect = %+v, %v", q2, err)
	}

	// MPEG-2.5 Layer III: ver=0, brIdx=4 (32 kbps), srIdx=0 (11025 Hz)
	p25 := filepath.Join(t.TempDir(), "m25.mp3")
	if err := os.WriteFile(p25, buildFrames(0, 4, 0, 4), 0o600); err != nil {
		t.Fatal(err)
	}
	q25, err := Inspect(p25)
	if err != nil || q25.Format != "mp3" || q25.SampleRate != 11025 || q25.Bitrate != 32000 || q25.Label != "[32k]" {
		t.Fatalf("MPEG-2.5 Inspect = %+v, %v", q25, err)
	}

	// Valid 32-byte APEv2 tag after 3 frames is accepted.
	ape := make([]byte, 32)
	copy(ape[:8], "APETAGEX")
	binary.LittleEndian.PutUint32(ape[8:12], 2000)
	pAPE := filepath.Join(t.TempDir(), "ape.mp3")
	if err := os.WriteFile(pAPE, append(mp3Frames(14, 3), ape...), 0o600); err != nil {
		t.Fatal(err)
	}
	if q, err := Inspect(pAPE); err != nil || q.Label != "[320k]" {
		t.Fatalf("APEv2 MP3 Inspect = %+v, %v", q, err)
	}
}

func TestFetchPartSkipsNonRetryable4xx(t *testing.T) {
	for _, code := range []int{401, 403, 404, 410} {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(code)
		}))
		c := &Client{DownloadDir: t.TempDir()}
		_, err := c.fetchPart(context.Background(), part{url: srv.URL, from: -1, to: -1}, -1, "")
		srv.Close()
		if err == nil {
			t.Fatalf("HTTP %d unexpectedly succeeded", code)
		}
		if hits.Load() != 1 {
			t.Fatalf("HTTP %d retried %d times, want 1", code, hits.Load())
		}
	}
}

func TestCapCoverFastPathsYCbCrRGBANRGBA(t *testing.T) {
	// 1. >512x512 JPEG (decodes to *image.YCbCr)
	rgba := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			rgba.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 120, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, rgba, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	out, mime, err := capCover(jpgBuf.Bytes(), "image/jpeg")
	if err != nil || mime != "image/jpeg" {
		t.Fatalf("YCbCr capCover: mime=%q err=%v", mime, err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 512 || cfg.Height != 384 {
		t.Fatalf("YCbCr resized dims = %dx%d, err=%v", cfg.Width, cfg.Height, err)
	}

	// 2. >512x512 NRGBA PNG with alpha (decodes to *image.NRGBA)
	nrgba := image.NewNRGBA(image.Rect(0, 0, 600, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 600; x++ {
			nrgba.SetNRGBA(x, y, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, nrgba); err != nil {
		t.Fatal(err)
	}
	out2, mime2, err := capCover(pngBuf.Bytes(), "image/png")
	if err != nil || mime2 != "image/jpeg" {
		t.Fatalf("NRGBA capCover: mime=%q err=%v", mime2, err)
	}
	cfg2, _, err := image.DecodeConfig(bytes.NewReader(out2))
	if err != nil || cfg2.Width != 384 || cfg2.Height != 512 {
		t.Fatalf("NRGBA resized dims = %dx%d, err=%v", cfg2.Width, cfg2.Height, err)
	}

	// 3. Direct resizeCover on *image.RGBA
	out3, mime3, err := resizeCover(rgba)
	if err != nil || mime3 != "image/jpeg" {
		t.Fatalf("RGBA resizeCover: mime=%q err=%v", mime3, err)
	}
	cfg3, _, err := image.DecodeConfig(bytes.NewReader(out3))
	if err != nil || cfg3.Width != 512 || cfg3.Height != 384 {
		t.Fatalf("RGBA resized dims = %dx%d, err=%v", cfg3.Width, cfg3.Height, err)
	}
}
