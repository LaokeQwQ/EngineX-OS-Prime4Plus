package analyzer

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestProbeTimelineWAVAndMP3TagBehindBytes(t *testing.T) {
	// 1. A complete PCM WAV, not just an empty fmt header, proves zero offset.
	wav := timelineWAV(timelineWAVChunk("fmt ", timelineWAVFmt(1, 48000)), timelineWAVChunk("data", make([]byte, 4)))
	info, err := ProbeTimelineReader(bytes.NewReader(wav))
	if err != nil {
		t.Fatalf("ProbeTimelineReader WAV: %v", err)
	}
	if info.Format != "wav" || info.FFmpegToEngineSamples != 0 || !info.Exact {
		t.Fatalf("WAV info = %+v", info)
	}

	// 2. Normal MP3 (MPEG-1 L3, 128 kbps, 44100 Hz, stereo, frameBytes = 417) with Xing tag at offset 0 -> 0 offset
	makeMP3Frame := func(withXing, crc, vbri bool) []byte {
		f := make([]byte, 417)
		// 0xFF 0xFB (MPEG1, Layer III, no CRC) or 0xFA (with CRC), 0x90 (128kbps, 44100Hz, no pad), 0x00 (stereo)
		b1 := byte(0xFB)
		if crc {
			b1 = 0xFA
		}
		f[0], f[1], f[2], f[3] = 0xFF, b1, 0x90, 0x00
		if withXing {
			off := 4 + 32
			if crc {
				off += 2
			}
			copy(f[off:], "Xing")
		} else if vbri {
			copy(f[36:], "VBRI")
		}
		return f
	}
	normalMP3 := append(makeMP3Frame(true, false, false), makeMP3Frame(false, false, false)...)
	info, err = ProbeTimelineReader(bytes.NewReader(normalMP3))
	if err != nil {
		t.Fatalf("normal MP3: %v", err)
	}
	if info.Format != "mp3" || info.FFmpegToEngineSamples != 0 {
		t.Fatalf("normal MP3 info = %+v, want 0 offset", info)
	}

	// 3. Consecutive ID3v2 tags directly before Xing -> 0 offset (TRANSFER-SPEC §10)
	id3 := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 4, 'T', 'E', 'S', 'T'}
	dualID3 := append(append(append([]byte(nil), id3...), id3...), normalMP3...)
	info, err = ProbeTimelineReader(bytes.NewReader(dualID3))
	if err != nil {
		t.Fatalf("dual ID3 MP3: %v", err)
	}
	if info.Format != "mp3" || info.FFmpegToEngineSamples != 0 {
		t.Fatalf("dual ID3 MP3 info = %+v, want 0 offset", info)
	}

	// 4. MP3 with non-ID3 junk bytes before Xing tag frame -> AudioTimeline E24E/F: -1152 samples
	junkMP3 := append([]byte{0x00, 0x11, 0x22, 0x33}, normalMP3...)
	info, err = ProbeTimelineReader(bytes.NewReader(junkMP3))
	if err != nil {
		t.Fatalf("junk MP3: %v", err)
	}
	if info.Format != "mp3" || info.FFmpegToEngineSamples != -1152 {
		t.Fatalf("tag_behind_bytes MP3 info = %+v, want -1152 samples", info)
	}

	// 5. CRC-protected Xing behind junk -> -1152 samples
	crcMP3 := append([]byte{0xAA, 0xBB}, append(makeMP3Frame(true, true, false), makeMP3Frame(false, true, false)...)...)
	info, err = ProbeTimelineReader(bytes.NewReader(crcMP3))
	if err != nil {
		t.Fatalf("CRC junk MP3: %v", err)
	}
	if info.Format != "mp3" || info.FFmpegToEngineSamples != -1152 {
		t.Fatalf("CRC tag_behind_bytes MP3 info = %+v, want -1152 samples", info)
	}

	// 6. VBRI behind junk -> -1152 samples
	vbriMP3 := append([]byte{0xAA, 0xBB}, append(makeMP3Frame(false, false, true), makeMP3Frame(false, false, false)...)...)
	info, err = ProbeTimelineReader(bytes.NewReader(vbriMP3))
	if err != nil {
		t.Fatalf("VBRI junk MP3: %v", err)
	}
	if info.Format != "mp3" || info.FFmpegToEngineSamples != -1152 {
		t.Fatalf("VBRI tag_behind_bytes MP3 info = %+v, want -1152 samples", info)
	}
}

func checkMP3Timeline(t *testing.T, data []byte, rate int, rule string) {
	t.Helper()
	want := TimelineInfo{Format: "mp3", Codec: "mp3", SampleRate: rate, Rule: rule}
	switch rule {
	case "mp3_engine_matches_ffmpeg443":
		want.Exact = true
	case "mp3_tag_behind_bytes_engine_drop_frame":
		want.Exact = true
		want.FFmpegToEngineSamples = -1152
		want.FFmpegToEngineSec = -1152.0 / float64(rate)
	}
	if got, err := ProbeTimelineReader(bytes.NewReader(data)); err != nil || got != want {
		t.Errorf("%d bytes: got %+v, %v; want %+v", len(data), got, err, want)
	}
}

func timelineMP3Frames(n int) []byte {
	frame := make([]byte, 417) // MPEG-1 Layer III, 128 kbps, 44100 Hz
	copy(frame, []byte{0xff, 0xfb, 0x90, 0})
	return bytes.Repeat(frame, n)
}

func TestProbeTimelineMP3LeadingAPE(t *testing.T) {
	audio := timelineMP3Frames(2)
	copy(audio[36:], "Xing")
	checkMP3Timeline(t, append([]byte("APETAGEX"), audio...), 0, "mp3_leading_ape_tag")
	id3 := []byte("ID3\x04\x00\x00\x00\x00\x00\x04test")
	prefix := append(bytes.Repeat(id3, 2), "APETAGEX"...)
	checkMP3Timeline(t, append(prefix, audio...), 0, "mp3_leading_ape_tag")
	prefix[len(prefix)-1] = 'Y'
	checkMP3Timeline(t, append(prefix, audio...), 44100, "mp3_tag_behind_bytes_engine_drop_frame")
}

func TestProbeTimelineMP3StaleXingFrameBounds(t *testing.T) {
	// MPEG-2 mono, 64 kbps, 22050 Hz. At this rate a frame takes 26..523 bytes.
	// Neither the first frame's bitrate nor MPEG-1's bounds work here.
	frame := make([]byte, 208)
	copy(frame, []byte{0xff, 0xf3, 0x80, 0xc0})
	audio := bytes.Repeat(frame, 400)
	copy(audio[13:], "Xing")
	binary.BigEndian.PutUint32(audio[17:], 1)
	for _, tc := range []struct{ valid, stale uint32 }{{80, 79}, {6400, 6401}, {399, ^uint32(0)}} {
		binary.BigEndian.PutUint32(audio[21:], tc.valid)
		checkMP3Timeline(t, audio, 22050, "mp3_engine_matches_ffmpeg443")
		binary.BigEndian.PutUint32(audio[21:], tc.stale)
		checkMP3Timeline(t, audio, 22050, "mp3_stale_xing_tag")
	}
}

func TestProbeTimelineMP3StaleInfoSize(t *testing.T) {
	audio := timelineMP3Frames(400) // 166800 bytes, larger than the probe head
	audio[1] = 0xfa                 // CRC shifts the Info fields two bytes
	copy(audio[38:], "Info")
	binary.BigEndian.PutUint32(audio[42:], 3)
	binary.BigEndian.PutUint32(audio[46:], 399)
	// A difference of exactly 20% of the declared size is not enough.
	for _, n := range []uint32{139000, 208500, 166800} {
		binary.BigEndian.PutUint32(audio[50:], n)
		checkMP3Timeline(t, audio, 44100, "mp3_engine_matches_ffmpeg443")
	}
	for _, n := range []uint32{138999, 208501, ^uint32(0)} {
		binary.BigEndian.PutUint32(audio[50:], n)
		checkMP3Timeline(t, audio, 44100, "mp3_stale_xing_tag")
	}
	checkMP3Timeline(t, append([]byte{0}, audio...), 44100, "mp3_tag_behind_bytes_engine_drop_frame")
	checkMP3Timeline(t, audio[:65536], 44100, "mp3_engine_matches_ffmpeg443")
	checkMP3Timeline(t, audio[:65537], 44100, "mp3_stale_xing_tag")
	binary.BigEndian.PutUint32(audio[46:], 0)
	checkMP3Timeline(t, audio, 44100, "mp3_engine_matches_ffmpeg443")
	binary.BigEndian.PutUint32(audio[42:], 2)
	binary.BigEndian.PutUint32(audio[46:], 1)
	checkMP3Timeline(t, audio, 44100, "mp3_engine_matches_ffmpeg443")
}

func TestProbeTimelineMP3StaleXingTrailers(t *testing.T) {
	audio := timelineMP3Frames(200)
	copy(audio[36:], "Xing")
	binary.BigEndian.PutUint32(audio[40:], 3)
	binary.BigEndian.PutUint32(audio[44:], 199)
	id3 := make([]byte, 10+32768)
	copy(id3, "ID3\x04\x00\x00\x00\x02\x00\x00")
	v1 := make([]byte, 128)
	copy(v1, "TAG")
	ape := make([]byte, 32768)
	footer := ape[len(ape)-32:]
	copy(footer, "APETAGEX")
	binary.LittleEndian.PutUint32(footer[8:], 2000)
	binary.LittleEndian.PutUint32(footer[12:], uint32(len(ape)-32)) // header excluded
	binary.LittleEndian.PutUint32(footer[20:], 1<<31)
	copy(ape, footer)
	binary.LittleEndian.PutUint32(ape[20:], 1<<31|1<<29)
	for _, tail := range [][]byte{v1, ape, append(ape, v1...), append(v1, ape...)} {
		// Exactly on the 20% boundary after stripping all metadata, so even
		// counting just the optional APE header would give a false positive.
		binary.BigEndian.PutUint32(audio[48:], 69500)
		checkMP3Timeline(t, bytes.Join([][]byte{id3, audio, tail}, nil), 44100, "mp3_engine_matches_ffmpeg443")
		binary.BigEndian.PutUint32(audio[48:], 104251)
		checkMP3Timeline(t, bytes.Join([][]byte{id3, audio, tail}, nil), 44100, "mp3_stale_xing_tag")
	}
	binary.BigEndian.PutUint32(audio[48:], 69500)
	// Only a real APEv1/v2 footer can exclude the trailing bytes.
	binary.LittleEndian.PutUint32(footer[8:], 1000)
	binary.LittleEndian.PutUint32(footer[20:], 0)
	checkMP3Timeline(t, append(audio, ape[32:]...), 44100, "mp3_engine_matches_ffmpeg443")
	binary.LittleEndian.PutUint32(footer[8:], 999)
	checkMP3Timeline(t, append(audio, ape[32:]...), 44100, "mp3_stale_xing_tag")
	// An impossible extent must not shrink the audio or hide a real ID3v1 tag.
	binary.LittleEndian.PutUint32(footer[8:], 2000)
	binary.LittleEndian.PutUint32(footer[12:], ^uint32(0))
	checkMP3Timeline(t, append(audio, ape...), 44100, "mp3_stale_xing_tag")
	copy(v1[96:], footer)
	checkMP3Timeline(t, append(audio, v1...), 44100, "mp3_engine_matches_ffmpeg443")
}

func TestProbeTimelineMP3StaleXingGaplessCount(t *testing.T) {
	audio := timelineMP3Frames(200)
	copy(audio[36:], "Xing")
	binary.BigEndian.PutUint32(audio[40:], 15) // count, size, TOC, quality
	binary.BigEndian.PutUint32(audio[48:], uint32(len(audio)))
	for _, encoder := range []string{"LAME", "Lavf", "Lavc"} {
		copy(audio[52+100+4:], encoder)
		binary.BigEndian.PutUint32(audio[44:], 199)
		checkMP3Timeline(t, audio, 44100, "mp3_engine_matches_ffmpeg443")
		binary.BigEndian.PutUint32(audio[44:], 198)
		checkMP3Timeline(t, audio[:len(audio)-1], 44100, "mp3_engine_matches_ffmpeg443")
		checkMP3Timeline(t, audio, 44100, "mp3_stale_xing_tag")
	}
}

func timelineWAVChunk(id string, body []byte) []byte {
	b := make([]byte, 8+len(body)+len(body)%2)
	copy(b, id)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(body)))
	copy(b[8:], body)
	return b
}

func timelineWAV(chunks ...[]byte) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WAVE")
	for _, chunk := range chunks {
		b = append(b, chunk...)
	}
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

func timelineWAVFmt(tag uint16, rate uint32) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint16(b, tag)
	binary.LittleEndian.PutUint16(b[2:], 2)
	binary.LittleEndian.PutUint32(b[4:], rate)
	bits := uint16(16)
	if tag == 3 {
		bits = 32
	}
	block := 2 * bits / 8
	binary.LittleEndian.PutUint32(b[8:], uint32(block)*rate)
	binary.LittleEndian.PutUint16(b[12:], block)
	binary.LittleEndian.PutUint16(b[14:], bits)
	return b
}

func TestProbeTimelineWAVFormatsAndClocks(t *testing.T) {
	ext := func(guid [16]byte) []byte {
		b := append(timelineWAVFmt(binary.LittleEndian.Uint16(guid[:]), 48000), make([]byte, 24)...)
		binary.LittleEndian.PutUint16(b, 0xfffe)
		binary.LittleEndian.PutUint16(b[16:], 22)
		copy(b[18:20], b[14:16])
		copy(b[24:], guid[:])
		return b
	}
	fakePCM := guidWAVPCM
	fakePCM[15] ^= 1
	shortExt := ext(guidWAVPCM)
	shortExt[16] = 2
	mp3 := []byte{0xff, 0xfb, 0x90, 0x00, 0, 0, 0, 0} // MPEG-1 Layer III, 44.1 kHz
	const lossless, wrapped, mismatch = "lossless_zero_offset", "wav_compressed_wrapper", "wav_mp3_clock_mismatch"
	for _, tt := range []struct {
		name         string
		format, data []byte
		codec, rule  string
	}{
		{"pcm", timelineWAVFmt(1, 48000), mp3, "pcm", lossless},
		{"float", timelineWAVFmt(3, 48000), mp3, "pcm", lossless},
		{"extensible_pcm", ext(guidWAVPCM), mp3, "pcm", lossless},
		{"extensible_float", ext(guidWAVFloat), mp3, "pcm", lossless},
		{"different_guid", ext(fakePCM), mp3, "compressed", wrapped},
		{"short_extension", shortExt, mp3, "compressed", wrapped},
		{"adpcm", timelineWAVFmt(2, 48000), mp3, "compressed", wrapped},
		{"mp3_44100_in_48000", timelineWAVFmt(0x55, 48000), mp3, "mp3_in_wav", mismatch},
		{"mp3_same_rate", timelineWAVFmt(0x55, 48000), []byte{0xff, 0xfb, 0x94, 0}, "mp3_in_wav", wrapped},
		{"mpeg_layer_ii", timelineWAVFmt(0x50, 48000), []byte{0xff, 0xfd, 0x90, 0}, "mp3_in_wav", mismatch},
		{"mpeg_layer_i", timelineWAVFmt(0x50, 48000), []byte{0xff, 0xff, 0x90, 0}, "mp3_in_wav", mismatch},
		{"mpeg_2_5_free_format", timelineWAVFmt(0x55, 48000), []byte{0xff, 0xe3, 0, 0}, "mp3_in_wav", mismatch},
		{"junk_before_mpeg", timelineWAVFmt(0x55, 48000), append([]byte{0, 0, 0}, mp3...), "mp3_in_wav", mismatch},
		{"first_header_wins", timelineWAVFmt(0x55, 48000), append([]byte{0xff, 0xfb, 0x94, 0}, mp3...), "mp3_in_wav", wrapped},
		{"reserved_rate", timelineWAVFmt(0x55, 48000), []byte{0xff, 0xfb, 0x9c, 0}, "mp3_in_wav", wrapped},
		{"short_data_no_trailer_scan", timelineWAVFmt(0x55, 48000), mp3[:2], "mp3_in_wav", wrapped},
		{"beyond_data_prefix", timelineWAVFmt(0x55, 48000), append(make([]byte, 4096), mp3...), "mp3_in_wav", wrapped},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := timelineWAV(timelineWAVChunk("JUNK", []byte{42}), timelineWAVChunk("fmt ", tt.format),
				timelineWAVChunk("data", tt.data), timelineWAVChunk("LIST", mp3))
			got, err := ProbeTimelineReader(bytes.NewReader(b))
			want := TimelineInfo{Format: "wav", Codec: tt.codec, SampleRate: 48000, Exact: tt.rule == lossless, Rule: tt.rule}
			if err != nil || got != want {
				t.Fatalf("got %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestProbeTimelineWAVChunkBounds(t *testing.T) {
	fmtChunk := timelineWAVChunk("fmt ", timelineWAVFmt(1, 44100))
	data := timelineWAVChunk("data", make([]byte, 8))
	junk := timelineWAVChunk("JUNK", nil)
	tiny := timelineWAV(fmtChunk, data)
	beyondRIFF := timelineWAV(fmtChunk, data)
	binary.LittleEndian.PutUint32(beyondRIFF[4:], 4)
	for name, b := range map[string][]byte{
		"legacy_stub":      []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00"),
		"no_fmt":           timelineWAV(data),
		"short_fmt":        timelineWAV(timelineWAVChunk("fmt ", []byte{1}), data),
		"partial_fmt_body": tiny[:21],
		"truncated_data":   tiny[:len(tiny)-1],
		"duplicate_fmt":    timelineWAV(fmtChunk, fmtChunk, data),
		"zero_clock":       timelineWAV(timelineWAVChunk("fmt ", timelineWAVFmt(1, 0)), data),
		"outside_riff":     beyondRIFF,
		"oversized_chunk":  timelineWAV([]byte("JUNK\xff\xff\xff\xff"), fmtChunk, data),
		"too_many_chunks":  timelineWAV(bytes.Repeat(junk, 64), fmtChunk, data),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ProbeTimelineReader(bytes.NewReader(b))
			if err != nil || got.Format != "wav" || got.Exact {
				t.Fatalf("invalid WAV got %+v, %v; want inexact WAV", got, err)
			}
		})
	}
	t.Run("data_at_chunk_64", func(t *testing.T) {
		got, err := ProbeTimelineReader(bytes.NewReader(timelineWAV(bytes.Repeat(junk, 62), fmtChunk, data)))
		if err != nil || !got.Exact || got.SampleRate != 44100 {
			t.Fatalf("valid WAV at chunk limit got %+v, %v", got, err)
		}
	})
	t.Run("streamed_sizes", func(t *testing.T) {
		b := timelineWAV(fmtChunk, data)
		binary.LittleEndian.PutUint32(b[4:], 0xffffffff)
		binary.LittleEndian.PutUint32(b[12+len(fmtChunk)+4:], 0xffffffff)
		got, err := ProbeTimelineReader(bytes.NewReader(b))
		if err != nil || !got.Exact || got.SampleRate != 44100 {
			t.Fatalf("streamed PCM WAV got %+v, %v", got, err)
		}
	})
}

func makeBox(typ string, body []byte) []byte {
	out := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	copy(out[4:8], typ)
	copy(out[8:], body)
	return out
}

func makeHDLR(handler string) []byte {
	body := make([]byte, 24)
	copy(body[8:12], handler)
	return makeBox("hdlr", body)
}

func TestProbeTimelineMP4AACEditListAndCoverTrack(t *testing.T) {
	// Preceding cover-art video trak with bogus elst=5000 must be ignored in favor of the soun trak!
	vidElstBody := make([]byte, 20)
	binary.BigEndian.PutUint32(vidElstBody[4:8], 1)
	binary.BigEndian.PutUint32(vidElstBody[8:12], 1000)
	binary.BigEndian.PutUint32(vidElstBody[12:16], 5000)
	binary.BigEndian.PutUint32(vidElstBody[16:20], 0x00010000)
	vidTrak := makeBox("trak", append(makeBox("edts", makeBox("elst", vidElstBody)), makeBox("mdia", makeHDLR("vide"))...))

	// Sound trak with elst media_time=1024, mdhd timescale=44100, stsd mp4a 44100
	elstBody := make([]byte, 20)
	binary.BigEndian.PutUint32(elstBody[4:8], 1)
	binary.BigEndian.PutUint32(elstBody[8:12], 1000)
	binary.BigEndian.PutUint32(elstBody[12:16], 1024)
	binary.BigEndian.PutUint32(elstBody[16:20], 0x00010000)
	edts := makeBox("edts", makeBox("elst", elstBody))

	mdhdBody := make([]byte, 24)
	binary.BigEndian.PutUint32(mdhdBody[12:16], 44100)
	mdhd := makeBox("mdhd", mdhdBody)

	mp4aEntry := make([]byte, 36)
	binary.BigEndian.PutUint32(mp4aEntry[0:4], 36)
	copy(mp4aEntry[4:8], "mp4a")
	binary.BigEndian.PutUint16(mp4aEntry[32:34], 44100)
	stsdBody := append(make([]byte, 8), mp4aEntry...)
	binary.BigEndian.PutUint32(stsdBody[4:8], 1)
	stsd := makeBox("stsd", stsdBody)

	mdiaBody := append(append(mdhd, makeHDLR("soun")...), makeBox("minf", makeBox("stbl", stsd))...)
	sounTrak := makeBox("trak", append(edts, makeBox("mdia", mdiaBody)...))
	moov := makeBox("moov", append(vidTrak, sounTrak...))
	ftyp := makeBox("ftyp", []byte("M4A \x00\x00\x00\x00M4A "))
	mp4 := append(ftyp, moov...)

	info, err := ProbeTimelineReader(bytes.NewReader(mp4))
	if err != nil {
		t.Fatalf("MP4 probe: %v", err)
	}
	if info.Format != "mp4" || info.Codec != "aac" || info.FFmpegToEngineSamples != -1024 || !info.Exact {
		t.Fatalf("MP4 AAC elst=1024 with vide cover trak info = %+v, want -1024 samples exact", info)
	}

	// ALAC track -> 0 offset
	alacEntry := make([]byte, 36)
	binary.BigEndian.PutUint32(alacEntry[0:4], 36)
	copy(alacEntry[4:8], "alac")
	binary.BigEndian.PutUint16(alacEntry[32:34], 44100)
	alacStsdBody := append(make([]byte, 8), alacEntry...)
	binary.BigEndian.PutUint32(alacStsdBody[4:8], 1)
	alacMdia := append(append(mdhd, makeHDLR("soun")...), makeBox("minf", makeBox("stbl", makeBox("stsd", alacStsdBody)))...)
	alacMP4 := append(ftyp, makeBox("moov", makeBox("trak", makeBox("mdia", alacMdia)))...)
	info, err = ProbeTimelineReader(bytes.NewReader(alacMP4))
	if err != nil {
		t.Fatalf("ALAC probe: %v", err)
	}
	if info.Format != "mp4" || info.Codec != "alac" || info.FFmpegToEngineSamples != 0 {
		t.Fatalf("ALAC info = %+v, want 0 offset", info)
	}
}

func makeSTSD(codec string, sr uint16) []byte {
	entry := make([]byte, 36)
	binary.BigEndian.PutUint32(entry[0:4], 36)
	copy(entry[4:8], codec)
	binary.BigEndian.PutUint16(entry[32:34], sr)
	body := append(make([]byte, 8), entry...)
	binary.BigEndian.PutUint32(body[4:8], 1)
	return makeBox("stsd", body)
}

func makeMDHD(timescale uint32) []byte {
	body := make([]byte, 24)
	binary.BigEndian.PutUint32(body[12:16], timescale)
	return makeBox("mdhd", body)
}

func makeELSTv0(entries [][3]uint32) []byte {
	body := make([]byte, 8+12*len(entries))
	binary.BigEndian.PutUint32(body[4:8], uint32(len(entries)))
	for i, e := range entries {
		off := 8 + 12*i
		binary.BigEndian.PutUint32(body[off:off+4], e[0])
		binary.BigEndian.PutUint32(body[off+4:off+8], e[1])
		binary.BigEndian.PutUint32(body[off+8:off+12], e[2])
	}
	return makeBox("elst", body)
}

func makeELSTv1(entries []struct {
	dur  uint64
	mt   int64
	rate uint32
}) []byte {
	body := make([]byte, 8+20*len(entries))
	body[0] = 1
	binary.BigEndian.PutUint32(body[4:8], uint32(len(entries)))
	for i, e := range entries {
		off := 8 + 20*i
		binary.BigEndian.PutUint64(body[off:off+8], e.dur)
		binary.BigEndian.PutUint64(body[off+8:off+16], uint64(e.mt))
		binary.BigEndian.PutUint32(body[off+16:off+20], e.rate)
	}
	return makeBox("elst", body)
}

func buildTestMP4(trakBoxes ...[]byte) []byte {
	ftyp := makeBox("ftyp", []byte("M4A \x00\x00\x00\x00M4A "))
	var moovBody []byte
	for _, b := range trakBoxes {
		moovBody = append(moovBody, b...)
	}
	return append(ftyp, makeBox("moov", moovBody)...)
}

func buildAudioTrak(codec string, sr uint16, mdhdScale uint32, elstBox []byte) []byte {
	var mdiaBody []byte
	mdiaBody = append(mdiaBody, makeMDHD(mdhdScale)...)
	mdiaBody = append(mdiaBody, makeHDLR("soun")...)
	if codec != "" {
		mdiaBody = append(mdiaBody, makeBox("minf", makeBox("stbl", makeSTSD(codec, sr)))...)
	}
	var trakBody []byte
	if elstBox != nil {
		trakBody = append(trakBody, makeBox("edts", elstBox)...)
	}
	trakBody = append(trakBody, makeBox("mdia", mdiaBody)...)
	return makeBox("trak", trakBody)
}

func TestProbeTimelineMP4Hardening(t *testing.T) {
	t.Run("no_moov_not_exact", func(t *testing.T) {
		ftypOnly := makeBox("ftyp", []byte("M4A \x00\x00\x00\x00M4A "))
		info, err := ProbeTimelineReader(bytes.NewReader(ftypOnly))
		if err != nil {
			t.Fatal(err)
		}
		if info.Format != "mp4" || info.Exact {
			t.Fatalf("no moov: got %+v, want Exact=false", info)
		}
	})

	t.Run("video_only_not_exact", func(t *testing.T) {
		vidTrak := makeBox("trak", makeBox("mdia", makeHDLR("vide")))
		info, err := ProbeTimelineReader(bytes.NewReader(buildTestMP4(vidTrak)))
		if err != nil {
			t.Fatal(err)
		}
		if info.Format != "mp4" || info.Exact {
			t.Fatalf("video-only MP4: got %+v, want Exact=false", info)
		}
	})

	t.Run("unknown_codec_not_exact", func(t *testing.T) {
		mp4 := buildTestMP4(buildAudioTrak("ac-3", 48000, 48000, nil))
		info, err := ProbeTimelineReader(bytes.NewReader(mp4))
		if err != nil {
			t.Fatal(err)
		}
		if info.Format != "mp4" || info.Exact || info.Codec != "ac-3" {
			t.Fatalf("unknown codec ac-3: got %+v, want Exact=false codec=ac-3", info)
		}
	})

	t.Run("missing_stsd_not_exact", func(t *testing.T) {
		mp4 := buildTestMP4(buildAudioTrak("", 44100, 44100, nil))
		info, err := ProbeTimelineReader(bytes.NewReader(mp4))
		if err != nil {
			t.Fatal(err)
		}
		if info.Format != "mp4" || info.Exact {
			t.Fatalf("missing stsd: got %+v, want Exact=false", info)
		}
	})

	t.Run("id3_prefixed_mp4_parsed_cleanly", func(t *testing.T) {
		id3 := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 4, 'T', 'A', 'G', '!'}
		elst := makeELSTv0([][3]uint32{{44100, 1024, 0x00010000}})
		mp4 := append(id3, buildTestMP4(buildAudioTrak("mp4a", 44100, 44100, elst))...)
		info, err := ProbeTimelineReader(bytes.NewReader(mp4))
		if err != nil {
			t.Fatal(err)
		}
		if info.Format != "mp4" || info.Codec != "aac" || !info.Exact || info.FFmpegToEngineSamples != -1024 {
			t.Fatalf("ID3-prefixed MP4: got %+v, want Exact=true -1024", info)
		}
		// ID3-prefixed truncated MP4 without moov must be Exact=false.
		trunc := append(id3, makeBox("ftyp", []byte("M4A \x00\x00\x00\x00M4A "))...)
		info, err = ProbeTimelineReader(bytes.NewReader(trunc))
		if err != nil {
			t.Fatal(err)
		}
		if info.Format != "mp4" || info.Exact {
			t.Fatalf("ID3-prefixed truncated MP4: got %+v, want Exact=false", info)
		}
	})

	t.Run("elst_ver_gt_1_not_exact", func(t *testing.T) {
		body := make([]byte, 20)
		body[0] = 2 // unsupported version
		binary.BigEndian.PutUint32(body[4:8], 1)
		binary.BigEndian.PutUint32(body[8:12], 1000)
		binary.BigEndian.PutUint32(body[12:16], 1024)
		binary.BigEndian.PutUint32(body[16:20], 0x00010000)
		mp4 := buildTestMP4(buildAudioTrak("mp4a", 44100, 44100, makeBox("elst", body)))
		info, err := ProbeTimelineReader(bytes.NewReader(mp4))
		if err != nil {
			t.Fatal(err)
		}
		if info.Exact || info.FFmpegToEngineSamples != 0 {
			t.Fatalf("elst ver=2: got %+v, want Exact=false shift=0", info)
		}
	})

	t.Run("elst_non_unit_media_rate_not_exact", func(t *testing.T) {
		for _, rate := range []uint32{0x00000000, 0x00020000, 0x00010001} {
			elst := makeELSTv0([][3]uint32{{44100, 1024, rate}})
			mp4 := buildTestMP4(buildAudioTrak("mp4a", 44100, 44100, elst))
			info, err := ProbeTimelineReader(bytes.NewReader(mp4))
			if err != nil {
				t.Fatal(err)
			}
			if info.Exact || info.FFmpegToEngineSamples != 0 {
				t.Fatalf("elst rate=0x%08x: got %+v, want Exact=false shift=0", rate, info)
			}
		}
	})

	t.Run("elst_v1_valid_and_overflow_and_priming_cap", func(t *testing.T) {
		// Valid v1 priming < 16384
		elstOK := makeELSTv1([]struct {
			dur  uint64
			mt   int64
			rate uint32
		}{{44100, 2112, 0x00010000}})
		info, err := ProbeTimelineReader(bytes.NewReader(buildTestMP4(buildAudioTrak("mp4a", 44100, 44100, elstOK))))
		if err != nil {
			t.Fatal(err)
		}
		if !info.Exact || info.FFmpegToEngineSamples != -2112 {
			t.Fatalf("elst v1 2112: got %+v", info)
		}

		// Boundary 16383 -> Exact=true; 16384 and 3-second offset -> Exact=false, shift=0
		elst16383 := makeELSTv0([][3]uint32{{44100, 16383, 0x00010000}})
		info, _ = ProbeTimelineReader(bytes.NewReader(buildTestMP4(buildAudioTrak("mp4a", 44100, 44100, elst16383))))
		if !info.Exact || info.FFmpegToEngineSamples != -16383 {
			t.Fatalf("elst 16383: got %+v", info)
		}
		for _, mt := range []uint32{16384, 44100 * 3} {
			elstBig := makeELSTv0([][3]uint32{{44100, mt, 0x00010000}})
			info, _ = ProbeTimelineReader(bytes.NewReader(buildTestMP4(buildAudioTrak("mp4a", 44100, 44100, elstBig))))
			if info.Exact || info.FFmpegToEngineSamples != 0 {
				t.Fatalf("elst %d: got %+v, want Exact=false shift=0", mt, info)
			}
		}

		// int64 multiplication overflow in media_time * sr
		elstOv := makeELSTv1([]struct {
			dur  uint64
			mt   int64
			rate uint32
		}{{1000, 1 << 62, 0x00010000}})
		info, err = ProbeTimelineReader(bytes.NewReader(buildTestMP4(buildAudioTrak("mp4a", 44100, 1000, elstOv))))
		if err != nil {
			t.Fatal(err)
		}
		if info.Exact || info.FFmpegToEngineSamples != 0 {
			t.Fatalf("elst overflow: got %+v, want Exact=false shift=0", info)
		}
	})

	t.Run("readMP4BoxHeader_overflow_guards", func(t *testing.T) {
		for _, rawSize := range []uint64{0x7fffffffffffffff, 0xffffffffffffffff, 0x8000000000000000, 15} {
			buf := make([]byte, 32)
			// Box at pos=8 with size=1 (64-bit extended size)
			binary.BigEndian.PutUint32(buf[8:12], 1)
			copy(buf[12:16], "moov")
			binary.BigEndian.PutUint64(buf[16:24], rawSize)
			if _, _, _, ok := readMP4BoxHeader(bytes.NewReader(buf), 8, int64(len(buf))); ok {
				t.Fatalf("readMP4BoxHeader accepted overflowing/invalid 64-bit size 0x%x", rawSize)
			}
		}
		if _, _, _, ok := readMP4BoxHeader(bytes.NewReader(make([]byte, 16)), -1, 16); ok {
			t.Fatal("readMP4BoxHeader accepted negative pos")
		}
		if _, _, _, ok := readMP4BoxHeader(bytes.NewReader(make([]byte, 16)), 20, 16); ok {
			t.Fatal("readMP4BoxHeader accepted pos > end")
		}
	})
}
