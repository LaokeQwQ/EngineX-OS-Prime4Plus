package soundfile_test

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/soundfile"
	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

func TestBeginsAsSound(t *testing.T) {
	var flac bytes.Buffer
	if err := testaudio.FLAC(&flac, testaudio.Song(1)); err != nil {
		t.Fatal(err)
	}
	frames := func(second, third byte, size int) []byte {
		return bytes.Repeat(append([]byte{0xff, second, third, 0}, make([]byte, size-4)...), 3)
	}
	id3 := append([]byte{'I', 'D', '3', 3, 0, 0, 0, 0, 1, 0}, make([]byte, 128)...)
	random := make([]byte, 50_000)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range random {
		random[i] = byte(r.Uint32()) &^ 0x80 // no frame can begin in it
	}
	for name, b := range map[string][]byte{
		"WAV": testaudio.WAV(testaudio.Song(1)), "AIFF": testaudio.AIFF(testaudio.Song(1), 44100, false), "FLAC": flac.Bytes(),
		"FLAC behind a tag": append(bytes.Clone(id3), flac.Bytes()...), "RF64": []byte("RF64\xff\xff\xff\xffWAVEds64"),
		"M4A behind a tag": append(bytes.Clone(id3), "\x00\x00\x00\x14ftypM4A \x00\x00\x00\x00M4A "...),
		"M4A":              append([]byte{0, 0, 0, 0x20}, "ftypM4A "...), "QuickTime": append([]byte{0, 1, 0, 0}, "moov...."...), "the sound first": append([]byte{0, 1, 0, 0}, "mdat...."...),
		"MP3": frames(0xfb, 0x90, 417), "MP3 behind a tag": append(bytes.Clone(id3), frames(0xfb, 0x90, 417)...), "MP3 behind something else": append(bytes.Clone(random[:9000]), frames(0xfb, 0x90, 417)...),
		"MPEG layer II": frames(0xfd, 0x90, 417), "AAC": frames(0xf1, 0x50, 300), "AAC behind a tag": append(bytes.Clone(id3), frames(0xf1, 0x50, 300)...), "AAC in LOAS": {0x56, 0xe1, 0x20, 0, 0, 0, 0, 0},
		"a tag that is cut off": {'I', 'D', '3', 3, 0, 0, 0x7f, 0x7f, 0, 0, 0, 0},
	} {
		if !soundfile.BeginsAsSound(bytes.NewReader(b), int64(len(b))) {
			t.Error(name)
		}
	}
	for name, b := range map[string][]byte{
		"WebP": []byte("RIFF....WEBPVP8 "),
		"PDF":  append([]byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"), random...), "ZIP": append([]byte("PK\x03\x04\x14\x00"), random...), "JPEG": append([]byte{0xff, 0xd8, 0xff, 0xe0, 0, 16}, "JFIF\x00"...),
		"PNG": append([]byte("\x89PNG\r\n\x1a\n"), random...), "gzip": append([]byte{0x1f, 0x8b, 8, 0}, random...), "zeros": make([]byte, 100_000), "nothing": nil, "three bytes": {1, 2, 3},
		"text in UTF-16": {0xff, 0xfe, '<', 0, 'h', 0, 't', 0, 'm', 0, 'l', 0}, "a page": []byte("<html><body>Sign in</body></html>"), "anything": random,
	} {
		if soundfile.BeginsAsSound(bytes.NewReader(b), int64(len(b))) {
			t.Error(name)
		}
	}
}
