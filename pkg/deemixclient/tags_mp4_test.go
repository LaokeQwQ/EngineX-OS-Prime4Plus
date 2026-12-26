package deemixclient

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// mp4Sound is an MP4 whose three pieces of sound lie one after the other in mdat. order: the boxes of the file, "moov" and "mdat" among
// them; more goes into moov behind the track, wide writes 64-bit places.
func mp4Sound(t *testing.T, order []string, wide bool, extra map[string][]byte, more ...[]byte) []byte {
	t.Helper()
	sound := []string{"first piece", "second", "the third piece"}
	mdat := mp4Make("mdat", []byte("xx"+strings.Join(sound, "")))
	build := func(at int64) []byte {
		places := []byte{0, 0, 0, 0, 0, 0, 0, 3}
		for _, s := range sound {
			if wide {
				places = binary.BigEndian.AppendUint64(places, uint64(at))
			} else {
				places = binary.BigEndian.AppendUint32(places, uint32(at))
			}
			at += int64(len(s))
		}
		kind := "stco"
		if wide {
			kind = "co64"
		}
		trak := mp4Make("trak", mp4Make("tkhd", make([]byte, 84)), mp4Make("mdia", mp4Make("mdhd", make([]byte, 24)),
			mp4Make("minf", mp4Make("stbl", mp4Make("stsd", make([]byte, 8)), mp4Make(kind, places)))))
		return mp4Make("moov", append([][]byte{mp4Make("mvhd", make([]byte, 100)), trak}, more...)...)
	}
	file, at := []byte{}, int64(0)
	for pass := 0; pass < 2; pass++ {
		file = file[:0]
		for _, kind := range order {
			switch kind {
			case "moov":
				file = append(file, build(at)...)
			case "mdat":
				at = int64(len(file)) + 10
				file = append(file, mdat...)
			case "ftyp":
				file = append(file, mp4Make("ftyp", []byte("M4A \x00\x00\x00\x00"))...)
			default:
				file = append(file, extra[kind]...)
			}
		}
	}
	return file
}

// mp4Read walks to a box by its path; "meta" is a full box.
func mp4Read(t *testing.T, file []byte, path ...string) []byte {
	t.Helper()
	for _, kind := range path {
		if kind == "ilst" {
			file = file[4:]
		}
		boxes, err := mp4Boxes(bytes.NewReader(file), 0, int64(len(file)), true)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		var found []byte
		for _, b := range boxes {
			if b.kind == kind && found == nil {
				found = file[b.data:b.end]
			}
		}
		if found == nil {
			return nil
		}
		file = found
	}
	return file
}

func mp4Text(t *testing.T, file []byte, kind string) string {
	t.Helper()
	b := mp4Read(t, file, "moov", "udta", "meta", "ilst", kind, "data")
	if b == nil {
		return "-"
	}
	if !bytes.Equal(b[:8], []byte{0, 0, 0, 1, 0, 0, 0, 0}) {
		t.Fatalf("%q is not marked as text: %x", kind, b[:8])
	}
	return string(b[8:])
}

func mp4Pieces(t *testing.T, file []byte) string {
	t.Helper()
	b, wide := mp4Read(t, file, "moov", "trak", "mdia", "minf", "stbl", "stco"), 4
	if b == nil {
		b, wide = mp4Read(t, file, "moov", "trak", "mdia", "minf", "stbl", "co64"), 8
	}
	var out []string
	for i, n := range []int{11, 6, 15} {
		at := uint64(binary.BigEndian.Uint32(b[8+i*wide:]))
		if wide == 8 {
			at = binary.BigEndian.Uint64(b[8+i*wide:])
		}
		out = append(out, string(file[at:int(at)+n]))
	}
	return strings.Join(out, "|")
}

// TIDAL's AAC has no title, so the deck showed "Artist - Title.mp4" (#513). The copy Engine imports says what it is, and its sound is
// where the file says it is, whichever of the two comes first.
func TestCopyTaggedMP4(t *testing.T) {
	cover := mp4Make("covr", mp4Make("data", make([]byte, 8), []byte("jpeg")))
	priming := mp4Make("----", mp4Make("mean", make([]byte, 4), []byte("com.apple.iTunes")), mp4Make("name", make([]byte, 4), []byte("iTunSMPB")))
	hdlr := mp4Make("hdlr", make([]byte, 8), []byte("mdirappl"), make([]byte, 9))
	udta := mp4Make("udta", mp4Make("name", []byte("Main")), mp4Make("meta", make([]byte, 4), hdlr, mp4Make("ilst", cover, mp4Make("\xa9nam", mp4Make("data", make([]byte, 8))), priming), mp4Make("free", make([]byte, 40))))
	moof := mp4Make("moof", mp4Make("mfhd", make([]byte, 8)), mp4Make("traf", mp4Make("tfhd", []byte{0, 2, 0, 0, 0, 0, 0, 1}), mp4Make("trun", make([]byte, 12))))
	extra := map[string][]byte{"free": mp4Make("free", make([]byte, 9)), "moof": moof, "sidx": mp4Make("sidx", make([]byte, 32))}
	dir := t.TempDir()
	for name, file := range map[string][]byte{
		"the sound last":   mp4Sound(t, []string{"ftyp", "moov", "free", "mdat"}, false, extra),
		"the sound first":  mp4Sound(t, []string{"ftyp", "mdat", "moov"}, false, extra),
		"wide places":      mp4Sound(t, []string{"ftyp", "free", "moov", "mdat"}, true, extra),
		"with a cover":     mp4Sound(t, []string{"ftyp", "moov", "mdat"}, false, extra, udta),
		"udta in between":  mp4Sound(t, []string{"ftyp", "moov", "mdat"}, false, extra, mp4Make("udta", mp4Make("name", []byte("Main")), make([]byte, 4)), mp4Make("mvex", make([]byte, 8))),
		"sent in segments": mp4Sound(t, []string{"ftyp", "moov", "sidx", "moof", "mdat", "moof", "mdat"}, false, extra),
	} {
		src, dst := filepath.Join(dir, "official-tidal-6.mp4"), filepath.Join(dir, "named.mp4")
		if err := os.WriteFile(src, file, 0o640); err != nil {
			t.Fatal(err)
		}
		if tagged, err := CopyTagged(src, dst, "冲动的惩罚", "刀郎", "2002年的第一场雪"); err != nil || !tagged {
			t.Errorf("%s: CopyTagged = %v, %v", name, tagged, err)
			continue
		}
		got, _ := os.ReadFile(dst)
		if a, b, c := mp4Text(t, got, "\xa9nam"), mp4Text(t, got, "\xa9ART"), mp4Text(t, got, "\xa9alb"); a != "冲动的惩罚" || b != "刀郎" || c != "2002年的第一场雪" {
			t.Errorf("%s: title %q, artist %q, album %q", name, a, b, c)
		}
		if was, now := mp4Pieces(t, file), mp4Pieces(t, got); now != was || !strings.HasPrefix(now, "first piece|second|") {
			t.Errorf("%s: the places lead to %q, before %q", name, now, was)
		}
		if name == "with a cover" {
			for _, kept := range [][]byte{cover, priming, mp4Make("name", []byte("Main"))} {
				if !bytes.Contains(got, kept) {
					t.Errorf("%s: %q is gone", name, kept[4:12])
				}
			}
			if n := bytes.Count(got, []byte("\xa9nam")); n != 1 {
				t.Errorf("%s: %d titles", name, n)
			}
		}
		for i, b := range [2][]byte{file, got} { // everything beside moov, as it was
			boxes, _ := mp4Boxes(bytes.NewReader(b), 0, int64(len(b)), true)
			rest := []byte{}
			for _, x := range boxes {
				if x.kind != "moov" {
					rest = append(rest, b[x.start:x.end]...)
				}
			}
			if i == 0 {
				file = rest
			} else if !bytes.Equal(rest, file) {
				t.Errorf("%s: the copy differs beside its moov", name)
			}
		}
		if same, err := SameAudio(src, dst); err != nil || !same {
			t.Errorf("%s: the copy does not count as the download's audio: %v, %v", name, same, err)
		}
		if tagged, err := CopyTagged(dst, filepath.Join(dir, "again.mp4"), "Other", "", ""); err != nil || tagged {
			t.Errorf("%s: a titled file was tagged again: %v, %v", name, tagged, err)
		}
		if tagged, err := TagInPlace(src, "In place", "", ""); err != nil || !tagged {
			t.Errorf("%s: TagInPlace = %v, %v", name, tagged, err)
		}
		now, _ := os.ReadFile(src)
		if st, _ := os.Stat(src); mp4Text(t, now, "\xa9nam") != "In place" || mp4Text(t, now, "\xa9ART") != "-" || st.Mode().Perm() != 0o640 {
			t.Errorf("%s: in place: %q, %v", name, mp4Text(t, now, "\xa9nam"), st.Mode())
		}
	}
	other := filepath.Join(dir, "other.mp4")
	os.WriteFile(other, bytes.ReplaceAll(mp4Sound(t, []string{"ftyp", "moov", "mdat"}, false, nil), []byte("second"), []byte("SECOND")), 0o644)
	os.WriteFile(filepath.Join(dir, "one.mp4"), mp4Sound(t, []string{"ftyp", "moov", "mdat"}, false, nil), 0o644)
	if same, err := SameAudio(other, filepath.Join(dir, "one.mp4")); err != nil || same {
		t.Errorf("another sound counts as the same: %v, %v", same, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// What would not be right afterwards is left as it is: no copy, no error, and the caller links the file.
func TestCopyTaggedLeavesOddMP4Alone(t *testing.T) {
	plain := func(order []string, extra map[string][]byte, more ...[]byte) []byte {
		return mp4Sound(t, order, false, extra, more...)
	}
	usual := []string{"ftyp", "moov", "mdat"}
	hdlr := func(kind string) []byte {
		return mp4Make("hdlr", make([]byte, 8), []byte(kind+"appl"), make([]byte, 9))
	}
	based := mp4Make("moof", mp4Make("traf", mp4Make("tfhd", []byte{0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 9, 9})))
	dir := t.TempDir()
	for name, file := range map[string][]byte{
		"titled":                 plain(usual, nil, mp4Make("udta", mp4Make("meta", make([]byte, 4), hdlr("mdir"), mp4Make("ilst", mp4Make("\xa9nam", mp4Make("data", make([]byte, 8), []byte("T"))))))),
		"QuickTime's meta":       plain(usual, nil, mp4Make("udta", mp4Make("meta", hdlr("mdir")))),
		"another handler":        plain(usual, nil, mp4Make("udta", mp4Make("meta", make([]byte, 4), hdlr("mdta")))),
		"two udta":               plain(usual, nil, mp4Make("udta"), mp4Make("udta")),
		"two moov":               plain([]string{"ftyp", "moov", "moov", "mdat"}, nil),
		"places in the segments": plain([]string{"ftyp", "moov", "x", "mdat"}, map[string][]byte{"x": based}),
		"an index at the end":    plain([]string{"ftyp", "moov", "mdat", "x"}, map[string][]byte{"x": mp4Make("mfra", make([]byte, 16))}),
		"an index at the start":  plain([]string{"ftyp", "x", "moov", "mdat"}, map[string][]byte{"x": mp4Make("sidx", make([]byte, 32))}),
		"an encrypted track":     plain(usual, nil, mp4Make("trak", mp4Make("mdia", mp4Make("minf", mp4Make("stbl", mp4Make("saio", make([]byte, 12))))))),
		"wrong table":            plain(usual, nil, mp4Make("trak", mp4Make("mdia", mp4Make("minf", mp4Make("stbl", mp4Make("stco", []byte{0, 0, 0, 0, 0, 0, 0, 9, 0, 0, 0, 1})))))),
		"an open box inside":     plain(usual, nil, make([]byte, 4), []byte("free")),
		"cut off":                plain(usual, nil)[:200],
		"only the first box":     []byte("\x00\x00\x00\x20ftypM4A "),
		"no moov":                plain([]string{"ftyp", "mdat"}, nil),
	} {
		src, dst := filepath.Join(dir, "in.mp4"), filepath.Join(dir, "out.mp4")
		os.WriteFile(src, file, 0o644)
		if tagged, err := CopyTagged(src, dst, "Title", "Artist", "Album"); err != nil || tagged {
			t.Errorf("%s: CopyTagged = %v, %v", name, tagged, err)
		}
		if _, err := os.Stat(dst); err == nil {
			t.Errorf("%s: a copy was written", name)
			os.Remove(dst)
		}
		if now, _ := os.ReadFile(src); !bytes.Equal(now, file) {
			t.Errorf("%s: the file itself changed", name)
		}
	}
}

func FuzzCopyTaggedMP4(f *testing.F) {
	t := &testing.T{}
	f.Add(mp4Sound(t, []string{"ftyp", "moov", "mdat"}, false, nil))
	f.Add(mp4Sound(t, []string{"ftyp", "mdat", "moov"}, true, nil, mp4Make("udta", mp4Make("meta", make([]byte, 4)))))
	f.Fuzz(func(t *testing.T, b []byte) {
		fields := [][2]string{{"TITLE", "T"}, {"ARTIST", "A"}, {"ALBUM", ""}}
		moov, made, err := mp4WithTags(bytes.NewReader(b), int64(len(b)), fields)
		if err != nil || made == nil {
			return
		}
		again := append(append(append([]byte{}, b[:moov.start]...), made...), b[moov.end:]...)
		if _, more, err := mp4WithTags(bytes.NewReader(again), int64(len(again)), fields); err != nil || more != nil {
			t.Fatalf("what was written is not a titled MP4: %v", err)
		}
	})
}

// Two taggers of one file at the same time (a load beside a prefetch or the offline list): the places of the sound in the written file must
// still be the sound's. The MP4 path read the file's layout from one open and copied from a second one, which could be the other's file.
func TestTagInPlaceTwiceAtOnceKeepsTheSound_513(t *testing.T) {
	u32 := func(n int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(n)) }
	ftyp := mp4Make("ftyp", []byte("M4A \x00\x00\x00\x00"))
	moovAt := func(sound int) []byte {
		stco := mp4Make("stco", make([]byte, 4), u32(1), u32(sound))
		return mp4Make("moov", mp4Make("trak", mp4Make("mdia", mp4Make("minf", mp4Make("stbl", stco)))))
	}
	sound := bytes.Repeat([]byte("SOUND!"), 100_000)
	at := len(ftyp) + len(moovAt(0)) + 8
	whole := append(append(append([]byte(nil), ftyp...), moovAt(at)...), mp4Make("mdat", sound)...)
	p := filepath.Join(t.TempDir(), "a.mp4")
	for round := 0; round < 100; round++ {
		if err := os.WriteFile(p, whole, 0o644); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := TagInPlace(p, "Title", "Artist", "Album"); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		i := bytes.Index(got, []byte("stco"))
		if i < 0 {
			t.Fatalf("round %d: no stco", round)
		}
		place := int(binary.BigEndian.Uint32(got[i+12:]))
		if want := bytes.Index(got, sound); place != want || len(got) != len(whole)+want-at {
			t.Fatalf("round %d: the sound is at %d, the file says %d (%d bytes, %d before)", round, want, place, len(got), len(whole))
		}
	}
}
