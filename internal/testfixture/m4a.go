package testfixture

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func AACExport(t testing.TB, root string) string {
	t.Helper()
	LargeExport(t, root, 1)
	old := LargeTrackPath(1)
	newPath := strings.TrimSuffix(old, ".mp3") + ".m4a"
	pdb := bytes.ReplaceAll(LargePDB(1), str("/"+old), str("/"+newPath))
	Write(t, root, "PIONEER/rekordbox/export.pdb", pdb)
	Write(t, root, newPath, AACWithPriming())
	return newPath
}

// AACWithPriming models an AAC file whose priming metadata comes after cover
// art. The container has 21,435,392 samples; Engine skips the first 2,048.
func AACWithPriming() []byte {
	box := func(name string, parts ...[]byte) []byte {
		b := make([]byte, 8)
		copy(b[4:], name)
		for _, part := range parts {
			b = append(b, part...)
		}
		binary.BigEndian.PutUint32(b, uint32(len(b)))
		return b
	}
	mdhd := make([]byte, 24)
	binary.BigEndian.PutUint32(mdhd[12:], 44100)
	binary.BigEndian.PutUint32(mdhd[16:], 21435392)
	hdlr := make([]byte, 24)
	copy(hdlr[8:], "soun")
	stsd, mp4a := make([]byte, 8), make([]byte, 28)
	stsd[7], mp4a[17], mp4a[19] = 1, 2, 16
	binary.BigEndian.PutUint32(mp4a[24:], 44100<<16)
	trak := box("trak", box("mdia", box("mdhd", mdhd), box("hdlr", hdlr),
		box("minf", box("stbl", box("stsd", stsd, box("mp4a", mp4a))))))
	data := box("data", make([]byte, 8), []byte(" 00000000 00000800 000002EA 0000000001470916"))
	item := box("----", box("mean", make([]byte, 4), []byte("com.apple.iTunes")),
		box("name", make([]byte, 4), []byte("iTunSMPB")), data)
	meta := box("udta", box("meta", make([]byte, 4), box("ilst", box("covr", make([]byte, 70<<10)), item)))
	return append(append(box("ftyp", []byte("M4A \x00\x00\x00\x00")), box("moov", trak, meta)...), box("mdat", make([]byte, 100<<10))...)
}

// ALAC is an Apple Lossless .m4a of samples samples as ffmpeg and iTunes write one: the mdhd in the track's own rate,
// a sample entry whose 16-bit rate field cannot hold 96000, and the ALAC box with the real one.
func ALAC(rate, samples uint32, depth byte) []byte {
	box := func(name string, parts ...[]byte) []byte {
		b := make([]byte, 8)
		copy(b[4:], name)
		for _, part := range parts {
			b = append(b, part...)
		}
		be.PutUint32(b, uint32(len(b)))
		return b
	}
	mdhd := make([]byte, 24)
	be.PutUint32(mdhd[12:], rate)
	be.PutUint32(mdhd[16:], samples)
	hdlr := make([]byte, 24)
	copy(hdlr[8:], "soun")
	stsd, entry := make([]byte, 8), make([]byte, 28)
	stsd[7], entry[17], entry[19] = 1, 2, 16
	be.PutUint32(entry[24:], rate<<16)
	cookie := make([]byte, 28) // version and flags, then ALACSpecificConfig
	cookie[9], cookie[13] = depth, 2
	be.PutUint32(cookie[24:], rate)
	moov := box("moov", box("trak", box("mdia", box("mdhd", mdhd), box("hdlr", hdlr),
		box("minf", box("stbl", box("stsd", stsd, box("alac", entry, box("alac", cookie))))))))
	return append(append(box("ftyp", []byte("M4A \x00\x00\x00\x00")), moov...), box("mdat", make([]byte, 64))...)
}

// ALACExport is LargeExport's one track as an ALAC .m4a of samples samples at 44.1 kHz.
func ALACExport(t testing.TB, root string, samples uint32) string {
	t.Helper()
	LargeExport(t, root, 1)
	old := LargeTrackPath(1)
	newPath := strings.TrimSuffix(old, ".mp3") + ".m4a"
	Write(t, root, "PIONEER/rekordbox/export.pdb", bytes.ReplaceAll(LargePDB(1), str("/"+old), str("/"+newPath)))
	Write(t, root, newPath, ALAC(44100, samples, 16))
	return newPath
}
