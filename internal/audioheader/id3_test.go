package audioheader

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"testing"
)

func TestID3v24FooterAndAudioPrefix(t *testing.T) {
	header := []byte{'I', 'D', '3', 4, 0, 16, 0, 0, 0, 3}
	footer := append([]byte("3DI"), header[3:]...)
	data := append(append(append([]byte{}, header...), []byte("tag")...), footer...)
	data = append(data, []byte("fLaC")...)
	r := bufio.NewReader(bytes.NewReader(data))
	if err := SkipID3(r); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(r)
	if string(rest) != "fLaC" {
		t.Fatalf("wrong audio position: %q", rest)
	}
	data[13] = 'X'
	if err := SkipID3(bufio.NewReader(bytes.NewReader(data))); err == nil {
		t.Fatal("invalid footer accepted")
	}
}

func TestSkipID3SeekerKeepsMP4BoxStartAfterTag(t *testing.T) {
	tag := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0}
	box := []byte{0, 0, 0, 32, 'f', 't', 'y', 'p', 'M', '4', 'A', ' '}
	stream := append(append([]byte{}, tag...), box...)
	r := bytes.NewReader(stream)
	off, err := SkipID3Seeker(r, int64(len(stream)))
	if err != nil || off != int64(len(tag)) {
		t.Fatalf("offset=%d err=%v, want %d", off, err, len(tag))
	}
	got := make([]byte, len(box))
	if _, err := r.Read(got); err != nil || !bytes.Equal(got, box) {
		t.Fatalf("box=%x err=%v, want %x", got, err, box)
	}
}

func TestSkipID3SeekerMP4PaddingSizesAndNames(t *testing.T) {
	tag := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0}
	for _, padding := range []int{0, 1, 100, 511, 512, 513} {
		for _, name := range []string{"ftyp", "moov"} {
			t.Run(fmt.Sprintf("%d-%s", padding, name), func(t *testing.T) {
				box := append([]byte{0, 0, 0, 32}, append([]byte(name), []byte("M4A ")...)...)
				stream := append(append(append([]byte{}, tag...), make([]byte, padding)...), box...)
				r := bytes.NewReader(stream)
				off, err := SkipID3Seeker(r, int64(len(stream)))
				want := int64(len(tag) + padding)
				if err != nil || off != want {
					t.Fatalf("padding=%d %s offset=%d err=%v want %d", padding, name, off, err, want)
				}
			})
		}
	}
	mp3 := append(append([]byte{}, tag...), make([]byte, 100)...)
	mp3 = append(mp3, 0xff, 0xfb, 0x90, 0x64)
	if off, err := SkipID3Seeker(bytes.NewReader(mp3), int64(len(mp3))); err != nil || off != int64(len(tag)+100) {
		t.Fatalf("MP3 padding offset=%d err=%v", off, err)
	}
}

func TestSkipID3MultipleTagsAndPostTagZeroPadding(t *testing.T) {
	tag1 := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 2, 'A', 'B'}
	pad := []byte{0, 0, 0, 0}
	tag2 := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 1, 'C'}
	stream := append(append(append(append([]byte{}, tag1...), pad...), tag2...), pad...)
	stream = append(stream, []byte("fLaC")...)

	r := bufio.NewReader(bytes.NewReader(stream))
	if err := SkipID3(r); err != nil {
		t.Fatalf("SkipID3 failed on multi-tag padded stream: %v", err)
	}
	rest, _ := io.ReadAll(r)
	if string(rest) != "fLaC" {
		t.Fatalf("got %q, want fLaC", rest)
	}

	// More than 8 consecutive ID3v2 tags must be rejected rather than leaked downstream.
	var nine []byte
	for i := 0; i < 9; i++ {
		nine = append(nine, 'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0)
	}
	nine = append(nine, []byte("fLaC")...)
	if err := SkipID3(bufio.NewReader(bytes.NewReader(nine))); err == nil {
		t.Fatal("expected error on >8 ID3 headers")
	}
}
