package serato

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
)

func readPlan(t *testing.T, mp3 []byte) Plan {
	t.Helper()
	p, _, err := Read(bytes.NewReader(mp3), int64(len(mp3)))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// text is the plan in one line per cue and loop, and what was left out.
func planText(p Plan) string {
	var out []string
	for i := range Slots {
		if c := p.Cues[i]; c != nil {
			out = append(out, fmt.Sprintf("cue %d %d %02x%02x%02x %q", i+1, c.StartMS, c.Color[0], c.Color[1], c.Color[2], c.Name))
		}
	}
	for i := range Slots {
		if l := p.Loops[i]; l != nil {
			out = append(out, fmt.Sprintf("loop %d %d-%d %02x%02x%02x %t %q", i+1, l.StartMS, l.EndMS, l.Color[0], l.Color[1], l.Color[2], l.Locked, l.Name))
		}
	}
	for _, s := range p.Skipped {
		out = append(out, "skipped "+s.What+": "+s.Why)
	}
	return strings.Join(out, "\n")
}

func samePlan(t *testing.T, got Plan, want ...string) {
	t.Helper()
	if g, w := planText(got), strings.Join(want, "\n"); g != w {
		t.Errorf("got:\n%s\nwant:\n%s", g, w)
	}
}

var sample = []string{
	`cue 1 0 cc0000 "Intro Ü"`,
	`cue 3 30732 cccc00 "Drop 中文 🎧"`,
	`cue 8 230436 0000cc ""`,
	`loop 1 64000-72000 27aae1 false "Break"`,
	`loop 4 128000-135680 27aae1 true ""`,
}

// The track of the issue: pads A, C and H, a cue at 0, names in several scripts and an empty one,
// two saved loops, one locked; both tags agree, as in a file Serato wrote.
func TestReadWhatSeratoWrites(t *testing.T) {
	samePlan(t, readPlan(t, tf.SeratoSampleMP3()), sample...)
}

func mp3Of(markers2, markers []byte) []byte {
	return tf.SeratoMP3(tf.SeratoFrames(markers2, markers), 8, 576)
}

func markers2(cues []tf.SeratoCue, loops []tf.SeratoLoop) []byte {
	return tf.SeratoMarkers2(tf.SeratoEntries(cues, loops)...)
}

func TestOnlyOneOfTheTwoTags(t *testing.T) {
	cues, loops := tf.SeratoSample()
	samePlan(t, readPlan(t, mp3Of(markers2(cues, loops), nil)), sample...)
	// The old tag has no names and no pads F to H.
	samePlan(t, readPlan(t, mp3Of(nil, tf.SeratoMarkers(cues, loops))),
		`cue 1 0 cc0000 ""`, `cue 3 30732 cccc00 ""`,
		`loop 1 64000-72000 27aae1 false ""`, `loop 4 128000-135680 27aae1 true ""`)
}

// Another program rewrote Markers2 and left the old tag: Serato shows the old one, slot by slot.
func TestTheOldTagDecidesItsSlots(t *testing.T) {
	old := tf.SeratoMarkers([]tf.SeratoCue{{Slot: 0, MS: 1000, RGB: 0xcc0000}, {Slot: 2, MS: 3000, RGB: 0x00cc00}},
		[]tf.SeratoLoop{{Slot: 0, Start: 9000, End: 10000, RGB: 0x27aae1}, {Slot: 8, Start: 1, End: 2, RGB: 0x27aae1}})
	now := markers2([]tf.SeratoCue{
		{Slot: 0, MS: 1000, RGB: 0xcc0000, Name: "A"},
		{Slot: 1, MS: 2000, RGB: 0xcc8800, Name: "deleted in Serato"},
		{Slot: 2, MS: 3999, RGB: 0x0000cc, Name: "moved"},
		{Slot: 5, MS: 6000, RGB: 0xcc00cc, Name: "F"},
	}, []tf.SeratoLoop{
		{Slot: 0, Start: 7000, End: 8000, RGB: 0x0000cc, Name: "L1"},
		{Slot: 1, Start: 11000, End: 12000, RGB: 0x27aae1, Name: "gone"},
	})
	samePlan(t, readPlan(t, mp3Of(now, old)),
		`cue 1 1000 cc0000 "A"`,
		`cue 3 3000 00cc00 "moved"`,
		`cue 6 6000 cc00cc "F"`,
		`loop 1 9000-10000 27aae1 false "L1"`,
		`skipped hot cue 2: removed-in-serato`,
		`skipped loop 2: removed-in-serato`,
		`skipped loop 9: unsupported-slot`)
}

func TestWhatHasNoPlaceIsListedNeverMoved(t *testing.T) {
	now := tf.SeratoMarkers2(
		tf.SeratoCue{Slot: 8, MS: 100, Name: "ninth"}.Entry(),
		tf.SeratoCue{Slot: 1, MS: 200}.Entry(),
		tf.SeratoCue{Slot: 1, MS: 300}.Entry(),
		tf.SeratoCue{Slot: 2, MS: 90_000_000}.Entry(),
		tf.SeratoLoop{Slot: 0, Start: 500, End: 500}.Entry(),
		tf.SeratoLoop{Slot: 9, Start: 500, End: 600}.Entry(),
		tf.SeratoEntry("FLIP", []byte{0, 0, 0, 0}),
		tf.SeratoEntry("SOMETHING NEW", []byte("whatever it holds")),
		tf.SeratoEntry("CUE", []byte{0, 3, 0}),
		tf.SeratoEntry("LOOP", []byte{0, 3, 0}),
		tf.SeratoEntry("CUE", append([]byte{0, 4, 0, 0, 0, 1, 0, 1, 2, 3, 0, 0}, "no end"...)),
		tf.SeratoCue{Slot: 5, MS: 700, Name: "after all that"}.Entry(),
	)
	samePlan(t, readPlan(t, mp3Of(now, nil)),
		`cue 2 200 000000 ""`,
		`cue 6 700 000000 "after all that"`,
		`skipped Flip: no-place`,
		`skipped hot cue: damaged-entry`,
		`skipped loop: damaged-entry`,
		`skipped hot cue 5: damaged-entry`,
		`skipped hot cue 9 at 100 ms: unsupported-slot`,
		`skipped hot cue 2 at 300 ms: pad-taken`,
		`skipped hot cue 3 at 90000000 ms: bad-position`,
		`skipped loop 1 at 500 ms: bad-position`,
		`skipped loop 10 at 500 ms: unsupported-slot`)
}

// The same content in every shape Serato and tag editors give Base64.
func TestMarkers2Text(t *testing.T) {
	want := readPlan(t, mp3Of(markers2([]tf.SeratoCue{{Slot: 1, MS: 5, Name: "x"}}, nil), nil))
	inner := []byte{1, 1}
	for _, e := range tf.SeratoEntries([]tf.SeratoCue{{Slot: 1, MS: 5, Name: "x"}}, nil) {
		inner = append(inner, e...)
	}
	inner = append(inner, 0)
	raw := base64.RawStdEncoding.EncodeToString(inner)
	for name, s := range map[string]string{
		"one line, no zero": raw,
		"padded":            base64.StdEncoding.EncodeToString(inner),
		"CR LF":             raw[:10] + "\r\n" + raw[10:],
		"short lines":       raw[:1] + "\n" + raw[1:2] + "\n" + raw[2:],
	} {
		got, err := ParseMarkers2(append([]byte{1, 1}, s...))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if g := planText(Merge(got, nil)); g != planText(want) {
			t.Errorf("%s: %s", name, g)
		}
	}
	// One letter more than a multiple of four, as Serato writes at times: the lost bits are zeros.
	for n := 0; n < 4; n++ {
		long := append([]byte{1, 1}, tf.SeratoCue{Slot: 0, MS: 1, Name: strings.Repeat("n", n)}.Entry()...)
		s := base64.RawStdEncoding.EncodeToString(long)
		if len(s)%4 != 0 {
			continue
		}
		got, err := ParseMarkers2(append([]byte{1, 1}, s+"A"...))
		if err != nil || len(got.Cues) != 1 {
			t.Errorf("length 1 over: %v %+v", err, got)
		}
	}
}

func TestDamagedTagsAreSaidNotGuessed(t *testing.T) {
	cues, loops := tf.SeratoSample()
	m2, m1 := markers2(cues, loops), tf.SeratoMarkers(cues, loops)
	badLength := func() []byte {
		inner := append([]byte{1, 1}, tf.SeratoEntry("CUE", make([]byte, 20))...)
		binary.BigEndian.PutUint32(inner[6:], 1<<30)
		return append([]byte{1, 1}, base64.RawStdEncoding.EncodeToString(inner)...)
	}
	for name, mp3 := range map[string][]byte{
		"not Base64":            mp3Of([]byte{1, 1, '!', '!', '!', '!'}, nil),
		"no header":             mp3Of([]byte{2, 2, 'A'}, nil),
		"an entry past the end": mp3Of(badLength(), nil),
		"old tag cut":           mp3Of(m2, m1[:100]),
		"old tag other version": mp3Of(m2, append([]byte{9, 9}, m1[2:]...)),
	} {
		if _, _, err := Read(bytes.NewReader(mp3), int64(len(mp3))); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	huge := tf.SeratoMP3(tf.SeratoFrames(make([]byte, MaxFrameBytes+1), nil), 8, 576)
	if _, _, err := Read(bytes.NewReader(huge), int64(len(huge))); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a tag of more than %d bytes: %v", MaxFrameBytes, err)
	}
	// An old entry whose flag is neither set nor empty: that slot alone is left out.
	odd := append([]byte(nil), m1...)
	odd[6+2*22] = 0x55
	got := readPlan(t, mp3Of(m2, odd))
	if got.Cues[2] != nil || got.Cues[0] == nil || !slices.Contains(got.Skipped, Skip{"hot cue 3", WhyDamaged}) {
		t.Errorf("odd flag:\n%s", planText(got))
	}
}

// Every shorter file is an error or a part of the whole, never a panic or an invented cue.
func TestCutFiles(t *testing.T) {
	mp3 := tf.SeratoSampleMP3()
	whole := planText(readPlan(t, mp3))
	audio := bytes.Index(mp3, []byte{0xff, 0xfb})
	for n := range audio {
		p, _, err := Read(bytes.NewReader(mp3[:n]), int64(n))
		if err == nil && planText(p) != whole {
			t.Fatalf("cut at %d:\n%s", n, planText(p))
		}
	}
	// Cut inside the objects, with the frame and tag sizes right: still no panic.
	cues, loops := tf.SeratoSample()
	m2, m1 := markers2(cues, loops), tf.SeratoMarkers(cues, loops)
	for n := range len(m2) {
		_, _ = ParseMarkers2(m2[:n])
	}
	for n := range len(m1) {
		if _, err := ParseMarkers(m1[:n]); err == nil && n < 6+14*22 {
			t.Fatalf("old tag of %d bytes accepted", n)
		}
	}
}

func unsync(b []byte) []byte {
	var out []byte
	for i, c := range b {
		out = append(out, c)
		if c == 0xff && (i+1 == len(b) || b[i+1] >= 0xe0 || b[i+1] == 0) {
			out = append(out, 0)
		}
	}
	return out
}

func syncsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

func TestTagShapes(t *testing.T) {
	cues, loops := tf.SeratoSample()
	m2, m1 := markers2(cues, loops), tf.SeratoMarkers(cues, loops)
	frames := tf.SeratoFrames(m2, m1)
	audio := tf.MP3Stream44k(8, 576)

	v23 := append(tf.ID3Tag(3, frames...), audio...)

	tag := tf.ID3Tag(3, frames...)
	body := unsync(tag[10:])
	whole := append(append([]byte{'I', 'D', '3', 3, 0, 0x80}, syncsafe(len(body))...), body...)

	var perFrame []byte
	for _, f := range frames {
		c := unsync(f.Content)
		perFrame = append(append(append(perFrame, "GEOB"...), syncsafe(len(c)+4)...), 0, 0x03) // unsynchronised, with a data length
		perFrame = append(append(perFrame, syncsafe(len(f.Content))...), c...)
	}
	v24 := append(append([]byte{'I', 'D', '3', 4, 0, 0}, syncsafe(len(perFrame))...), perFrame...)

	ext := tf.ID3Tag(4, frames...)
	extended := append(append([]byte{'I', 'D', '3', 4, 0, 0x40}, syncsafe(len(ext)-10+6)...), append(append(syncsafe(6), 1, 0), ext[10:]...)...)

	// A tag editor's own tag in front of Serato's, with and without zero padding between the two tags.
	stacked := append(tf.ID3Tag(3, tf.ID3Frame{ID: "TIT2", Content: []byte("\x00x")}), tf.ID3Tag(4, frames...)...)
	stackedGap := slices.Concat(tf.ID3Tag(3, tf.ID3Frame{ID: "TIT2", Content: []byte("\x00x")}), make([]byte, 100), tf.ID3Tag(4, frames...))
	splitGap := slices.Concat(tf.ID3Tag(4, tf.SeratoFrames(m2, nil)...), make([]byte, 100), tf.ID3Tag(4, tf.SeratoFrames(nil, m1)...))

	// Traktor's data and Serato's in one file.
	tree := tf.TraktorSample()
	both := append(tf.ID3Tag(3, append([]tf.ID3Frame{tf.PrivFrame("TRAKTOR4", tf.TraktorPayload(tree, false)), tf.GEOBFrame("Serato Overview", make([]byte, 4000))}, frames...)...), audio...)

	// Descriptions in UTF-16.
	var wide []tf.ID3Frame
	for _, f := range frames {
		i := bytes.Index(f.Content, []byte("Serato"))
		j := i + bytes.IndexByte(f.Content[i:], 0)
		w := []byte{1}
		w = append(w, "application/octet-stream\x00\xff\xfe\x00\x00\xff\xfe"...)
		for _, c := range f.Content[i:j] {
			w = append(w, c, 0)
		}
		wide = append(wide, tf.ID3Frame{ID: "GEOB", Content: append(append(w, 0, 0), f.Content[j+1:]...)})
	}

	// A broken second tag behind Serato's own does not take its cues away.
	onlyNew := append(tf.ID3Tag(4, tf.SeratoFrames(m2, nil)...), "ID3\x04\x00\x00\x7f\x7f\x7f\x7f junk"...)
	onlyNewGap := slices.Concat(tf.ID3Tag(4, tf.SeratoFrames(m2, nil)...), make([]byte, 100), []byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f junk"))
	// Both tags read: nothing behind them is looked at.
	broken := append(tf.ID3Tag(4, frames...), "ID3\x04\x00\x00\x7f\x7f\x7f\x7f junk"...)

	// ID3v2.4 cover picture with a plain 32-bit size (< 0x80 per byte) and zero bytes at the wrong syncsafe offset.
	cover := bytes.Repeat([]byte{0xff, 0xd8}, 0x00010203/2+1)[:0x00010203]
	cover[(1<<14)|(2<<7)|3] = 0
	plainCover := tf.ID3Tag(4, append([]tf.ID3Frame{{ID: "APIC", Content: cover}}, frames...)...)
	plainCover[10+4], plainCover[10+5], plainCover[10+6], plainCover[10+7] = 0, 1, 2, 3

	for name, mp3 := range map[string][]byte{
		"a broken tag behind": broken, "a broken tag behind the new tag alone": onlyNew, "a broken tag behind 100 zeros": onlyNewGap,
		"ID3v2.3": v23, "v2.3 unsynchronised": append(whole, audio...), "v2.4 unsynchronised frames": append(v24, audio...),
		"v2.4 plain cover size": append(plainCover, audio...),
		"extended header":       append(extended, audio...), "two tags": append(stacked, audio...),
		"two tags with 100 zeros": append(stackedGap, audio...), "markers split across 100 zeros": append(splitGap, audio...),
		"with Traktor data":   both,
		"UTF-16 descriptions": append(tf.ID3Tag(3, wide...), audio...),
	} {
		p, _, err := Read(bytes.NewReader(mp3), int64(len(mp3)))
		if err != nil || planText(p) != strings.Join(sample, "\n") {
			t.Errorf("%s: %v\n%s", name, err, planText(p))
		}
	}
	for name, mp3 := range map[string][]byte{
		"no tag": audio, "a tag without Serato": tf.TraktorMP3(&tree, 8, 576), "ID3v1 only": []byte("TAG"), "empty": nil,
		"another program's object": append(tf.ID3Tag(4, tf.GEOBFrame("Serato Overview", []byte{1, 2})), audio...),
	} {
		if _, _, err := Read(bytes.NewReader(mp3), int64(len(mp3))); !errors.Is(err, ErrNoTag) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Single-tag files read the exact same bytes as before (stopping inside the tag when both frames are
	// present, and probing only 10 bytes at the audio boundary when only Markers2 is present).
	bothOne := tf.SeratoSampleMP3()
	bothAudio := bytes.Index(bothOne, []byte{0xff, 0xfb})
	crBoth := &seratoCountReader{r: bytes.NewReader(bothOne)}
	if _, _, err := Read(crBoth, int64(len(bothOne))); err != nil || crBoth.maxEnd != int64(bothAudio-64+10) {
		t.Errorf("single tag with both frames: err=%v maxEnd=%d want %d", err, crBoth.maxEnd, bothAudio-64+10)
	}
	m2One := mp3Of(m2, nil)
	m2Audio := bytes.Index(m2One, []byte{0xff, 0xfb})
	crM2 := &seratoCountReader{r: bytes.NewReader(m2One)}
	if _, _, err := Read(crM2, int64(len(m2One))); err != nil || crM2.maxEnd != int64(m2Audio+10) {
		t.Errorf("single tag with Markers2 only: err=%v maxEnd=%d want %d", err, crM2.maxEnd, m2Audio+10)
	}
}

type seratoCountReader struct {
	r      *bytes.Reader
	maxEnd int64
}

func (c *seratoCountReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	if off+int64(n) > c.maxEnd {
		c.maxEnd = off + int64(n)
	}
	return n, err
}

// A change in either tag changes what the importer remembers the file by.
func TestSum(t *testing.T) {
	sum := func(mp3 []byte) string {
		_, s, err := Read(bytes.NewReader(mp3), int64(len(mp3)))
		if err != nil {
			t.Fatal(err)
		}
		return string(s)
	}
	cues, loops := tf.SeratoSample()
	m2, m1 := markers2(cues, loops), tf.SeratoMarkers(cues, loops)
	base := sum(mp3Of(m2, m1))
	if base != sum(tf.SeratoMP3(tf.SeratoFrames(m2, m1), 30, 0)) {
		t.Error("the audio is no part of it")
	}
	cues[0].MS++
	if base == sum(mp3Of(markers2(cues, loops), m1)) || base == sum(mp3Of(m2, tf.SeratoMarkers(cues, loops))) || base == sum(mp3Of(m2, nil)) {
		t.Error("a changed tag has the same sum")
	}
}

func FuzzRead(f *testing.F) {
	cues, loops := tf.SeratoSample()
	f.Add(tf.SeratoSampleMP3())
	f.Add(append(tf.ID3Tag(3, tf.SeratoFrames(markers2(cues, loops), nil)...), tf.MP3Stream44k(2, 576)...))
	f.Add([]byte("ID3\x04\x00\x40\x00\x00\x00\x20"))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, _, err := Read(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return
		}
		for i := range Slots {
			if c := p.Cues[i]; c != nil && (c.Slot != i || c.StartMS >= dayMS) {
				t.Fatalf("cue %+v", c)
			}
			if l := p.Loops[i]; l != nil && (l.Slot != i || l.EndMS <= l.StartMS || l.EndMS >= dayMS) {
				t.Fatalf("loop %+v", l)
			}
		}
		Carries(bytes.NewReader(b), int64(len(b)), ".flac")
	})
}

func FuzzParseMarkers(f *testing.F) {
	cues, loops := tf.SeratoSample()
	f.Add(markers2(cues, loops))
	f.Add(tf.SeratoMarkers(cues, loops))
	f.Fuzz(func(t *testing.T, b []byte) {
		m2, _ := ParseMarkers2(b)
		old, _ := ParseMarkers(b)
		Merge(m2, old)
	})
}

func TestCarriesInOtherContainers(t *testing.T) {
	cues, loops := tf.SeratoSample()
	id3 := tf.ID3Tag(4, tf.SeratoFrames(markers2(cues, loops), nil)...)
	flac := func(comment string) []byte {
		b := append([]byte("fLaC"), 0, 0, 0, 34)
		b = append(b, make([]byte, 34)...)
		c := []byte{0, 0, 0, 0, 1, 0, 0, 0}
		c = binary.LittleEndian.AppendUint32(c, uint32(len(comment)))
		c = append(c, comment...)
		b = append(b, 0x84, 0, 0, byte(len(c)))
		return append(b, c...)
	}
	box := func(kind string, body []byte) []byte {
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(8+len(body))), kind...), body...)
	}
	mp4 := func(moov string) []byte {
		return append(append(box("ftyp", []byte("M4A ")), box("mdat", make([]byte, 100))...), box("moov", []byte(moov))...)
	}
	chunked := func(magic, id string, order binary.ByteOrder, tag []byte) []byte {
		chunk := func(id string, body []byte) []byte {
			n := make([]byte, 4)
			order.PutUint32(n, uint32(len(body)))
			return append(append([]byte(id), n...), body...)
		}
		b := append(chunk("SSND", make([]byte, 33)), 0)
		b = append(b, chunk(id, tag)...)
		return append([]byte(magic+"\x00\x00\x00\x00WAVE"), b...)
	}
	for name, c := range map[string]struct {
		ext  string
		data []byte
		want bool
	}{
		"FLAC":          {".flac", flac("SERATO_MARKERS_V2=AAAA"), true},
		"FLAC without":  {".flac", flac("TITLE=x"), false},
		"M4A":           {".m4a", mp4("----meancom.serato.djname markersv2"), true},
		"M4A without":   {".M4A", mp4("----meancom.apple.iTunes"), false},
		"AIFF":          {".aiff", chunked("FORM", "ID3 ", binary.BigEndian, id3), true},
		"AIFF without":  {".aif", chunked("FORM", "ID3 ", binary.BigEndian, tf.ID3Tag(4)), false},
		"WAV":           {".wav", chunked("RIFF", "id3 ", binary.LittleEndian, id3), true},
		"WAV without":   {".wav", chunked("RIFF", "LIST", binary.LittleEndian, id3), false},
		"MP3 is Read's": {".mp3", tf.SeratoSampleMP3(), false},
		"not that type": {".flac", []byte("garbage"), false},
	} {
		if got := Carries(bytes.NewReader(c.data), int64(len(c.data)), c.ext); got != c.want {
			t.Errorf("%s: %t", name, got)
		}
		for n := 0; n < len(c.data); n += 7 {
			Carries(bytes.NewReader(c.data[:n]), int64(n), c.ext)
		}
	}
}
