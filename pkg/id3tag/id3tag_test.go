package id3tag

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"
)

func syncsafeTestBytes(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

func v24Frame(id string, plainSize bool, body []byte) []byte {
	h := make([]byte, 10)
	copy(h[:4], id)
	if plainSize {
		binary.BigEndian.PutUint32(h[4:8], uint32(len(body)))
	} else {
		copy(h[4:8], syncsafeTestBytes(len(body)))
	}
	return append(h, body...)
}

func v24Tag(body []byte) []byte {
	h := append([]byte{'I', 'D', '3', 4, 0, 0}, syncsafeTestBytes(len(body))...)
	return append(h, body...)
}

func TestV24PlainFrameSizeWithZerosInsidePicture(t *testing.T) {
	// 0x00010203 (66051): every byte is < 0x80, so Syncsafe decodes it as 16643.
	const plainLen = 0x00010203
	const wrongSyncLen = (1 << 14) | (2 << 7) | 3

	for name, zeroRun := range map[string]int{
		"one zero byte inside picture":   1,
		"twenty zero bytes inside cover": 20,
	} {
		t.Run(name, func(t *testing.T) {
			pic := bytes.Repeat([]byte{0xff, 0xd8}, plainLen/2+1)[:plainLen]
			for i := range zeroRun {
				pic[wrongSyncLen+i] = 0
			}
			pic[wrongSyncLen+zeroRun] = 0xd9

			raw := slices.Concat(
				v24Frame("APIC", true, pic),
				v24Frame("PRIV", true, []byte("TRAKTOR4\x00payload")),
				v24Frame("GEOB", true, []byte("\x00application/octet-stream\x00\x00Serato Markers2\x00data")),
				make([]byte, 32),
			)
			tag := v24Tag(raw)

			var got []string
			var sizes []int64
			end, err := Walk(bytes.NewReader(tag), int64(len(tag)), 0, func(f Frame) (bool, error) {
				got = append(got, f.ID)
				sizes = append(sizes, f.Size)
				return false, nil
			})
			if err != nil || end != int64(len(tag)) {
				t.Fatalf("Walk: end=%d err=%v", end, err)
			}
			if !slices.Equal(got, []string{"APIC", "PRIV", "GEOB"}) || sizes[0] != plainLen {
				t.Fatalf("frames=%v sizes=%v, want [APIC PRIV GEOB] with APIC=%d", got, sizes, plainLen)
			}
		})
	}

	// A genuine syncsafe frame followed by large zero padding where the plain reading also lands
	// inside the padding must keep its syncsafe length.
	syncBody := bytes.Repeat([]byte{'x'}, wrongSyncLen)
	padded := v24Tag(slices.Concat(v24Frame("APIC", false, syncBody), make([]byte, 60000)))
	var sizes []int64
	if _, err := Walk(bytes.NewReader(padded), int64(len(padded)), 0, func(f Frame) (bool, error) {
		sizes = append(sizes, f.Size)
		return false, nil
	}); err != nil || !slices.Equal(sizes, []int64{wrongSyncLen}) {
		t.Fatalf("syncsafe before large padding: sizes=%v err=%v", sizes, err)
	}

	// Dirty trailing bytes after a single zero padding byte behind a valid syncsafe frame still read without error.
	dirty := v24Tag(slices.Concat(v24Frame("TIT2", false, bytes.Repeat([]byte{'a'}, wrongSyncLen)), []byte{0x00, 0xff, 0xfe, 0xfd}))
	sizes = nil
	if _, err := Walk(bytes.NewReader(dirty), int64(len(dirty)), 0, func(f Frame) (bool, error) {
		sizes = append(sizes, f.Size)
		return false, nil
	}); err != nil || !slices.Equal(sizes, []int64{wrongSyncLen}) {
		t.Fatalf("dirty trailing padding: sizes=%v err=%v", sizes, err)
	}
}

func TestWalkTagsLimitsAndDamagedLaterTag(t *testing.T) {
	t1 := v24Tag(v24Frame("TIT2", false, []byte("\x00One")))
	t2 := v24Tag(v24Frame("PRIV", false, []byte("TRAKTOR4\x00two")))

	// MaxPadding zero bytes between two tags is crossed; MaxPadding+1 stops before the second tag.
	for _, tc := range []struct {
		pad  int
		want []string
	}{
		{0, []string{"TIT2", "PRIV"}},
		{9, []string{"TIT2", "PRIV"}},
		{100, []string{"TIT2", "PRIV"}},
		{MaxPadding, []string{"TIT2", "PRIV"}},
		{MaxPadding + 1, []string{"TIT2"}},
	} {
		raw := slices.Concat(t1, make([]byte, tc.pad), t2)
		var got []string
		err := WalkTags(bytes.NewReader(raw), int64(len(raw)), func() bool { return len(got) > 0 }, func(f Frame) (bool, error) {
			got = append(got, f.ID)
			return false, nil
		})
		if err != nil || !slices.Equal(got, tc.want) {
			t.Fatalf("pad=%d: got=%v err=%v, want %v", tc.pad, got, err, tc.want)
		}
	}

	// Up to MaxTags (8) tags are walked; a 9th is not.
	var nine []byte
	for i := range MaxTags + 1 {
		id := []byte{'T', '0', '0', byte('1' + i)}
		nine = append(nine, v24Tag(v24Frame(string(id), false, []byte{0}))...)
	}
	var ids []string
	if err := WalkTags(bytes.NewReader(nine), int64(len(nine)), nil, func(f Frame) (bool, error) {
		ids = append(ids, f.ID)
		return false, nil
	}); err != nil || len(ids) != MaxTags {
		t.Fatalf("MaxTags: got %d (%v), err=%v", len(ids), ids, err)
	}

	// What was read from an earlier tag stays when a later tag is damaged; when nothing was read yet, the error surfaces.
	damaged := slices.Concat(t1, make([]byte, 100), []byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f junk"))
	found := false
	if err := WalkTags(bytes.NewReader(damaged), int64(len(damaged)), func() bool { return found }, func(f Frame) (bool, error) {
		found = f.ID == "TIT2"
		return false, nil
	}); err != nil || !found {
		t.Fatalf("damaged later tag after match: found=%v err=%v", found, err)
	}
	if err := WalkTags(bytes.NewReader(damaged), int64(len(damaged)), func() bool { return false }, func(f Frame) (bool, error) {
		return false, nil
	}); err == nil {
		t.Fatal("damaged later tag without prior match must return an error")
	}
}
