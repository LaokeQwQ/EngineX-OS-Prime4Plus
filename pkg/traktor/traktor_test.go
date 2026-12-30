package traktor

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"testing"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
)

func parseFile(t *testing.T, file []byte) (*Metadata, error) {
	t.Helper()
	m, _, err := ReadMP3(bytes.NewReader(file), int64(len(file)))
	return m, err
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// The reporter's sample (#505): TRMD, VRSN 7, CUEP 3, HBPM 125.0002670288086; AutoGrid at 36.882 ms
// on button 1, cues at 30756.881 ms (hot cue 1) and 230436.881 ms (hot cue 7).
func TestReporterSample(t *testing.T) {
	tree := tf.TraktorSample()
	for _, counts := range []bool{false, true} {
		file := append(tf.ID3Tag(3, tf.PrivFrame("TRAKTOR4", tf.TraktorPayload(tree, counts))), tf.MP3Stream44k(8, 576)...)
		m, err := parseFile(t, file)
		if err != nil {
			t.Fatalf("countsChildWord=%v: %v", counts, err)
		}
		if !m.HasVersion || m.Version != 7 || !m.HasBPM || math.Abs(m.BPM-125.0002670288086) > 1e-12 || len(m.Cues) != 3 || m.MusicalKey != 12 || m.KeyText != "10m" {
			t.Fatalf("countsChildWord=%v: %+v", counts, m)
		}
		want := []Cue{
			{Name: "AutoGrid", DisplayOrder: 0, Type: TypeGrid, StartMS: 36.882, Repeats: -1, HotCue: 0},
			{Name: "n.n.", DisplayOrder: 1, Type: TypeCue, StartMS: 30756.881, Repeats: -1, HotCue: 1},
			{Name: "n.n.", DisplayOrder: 2, Type: TypeCue, StartMS: 230436.881, Repeats: -1, HotCue: 7},
		}
		for i := range want {
			if m.Cues[i] != want[i] {
				t.Fatalf("cue %d: %+v, want %+v", i, m.Cues[i], want[i])
			}
		}
		p := MakePlan(m, SlotsAfterGrid)
		if !p.Shifted || p.Pads[0] == nil || !near(p.Pads[0].StartMS, 30756.881) || p.Pads[6] == nil || !near(p.Pads[6].StartMS, 230436.881) {
			t.Fatalf("pads: %+v", p.Pads)
		}
		for i := 1; i <= 5; i++ {
			if p.Pads[i] != nil {
				t.Fatalf("pad %c should stay empty: %+v", 'A'+i, p.Pads[i])
			}
		}
		if p.Pads[7] != nil || p.Pads[0].Name != "" {
			t.Fatalf("pad H %+v, pad A name %q", p.Pads[7], p.Pads[0].Name)
		}
		if p.Grid == nil || !near(p.Grid.AnchorMS, 36.882) || math.Abs(p.Grid.BPM-125.000267) > 1e-6 || p.Key != "Cm" {
			t.Fatalf("grid %+v key %q", p.Grid, p.Key)
		}
		if len(p.Skipped) != 1 || p.Skipped[0].Why != WhyGridMarker {
			t.Fatalf("the AutoGrid marker must be reported as never a pad: %+v", p.Skipped)
		}
	}
}

// Eight real tags of the reporter (#505) were all "damaged" to the importer: Traktor stores a name of three letters with a
// blank in front (" HDR", in the file 52 44 48 20) and keeps 300 to 500 zero bytes behind the tree.
func TestRealFileLayout(t *testing.T) {
	for _, counts := range []bool{false, true} {
		tree := tf.TraktorSample().Bytes(counts)
		if !bytes.Contains(tree, []byte("RDH ")) {
			t.Fatal("the test data is not laid out like a real file")
		}
		for name, payload := range map[string][]byte{
			"with room behind": tf.TraktorPayload(tf.TraktorSample(), counts),
			"one zero behind":  slices.Concat(tree, []byte{0}),
			"nothing behind":   tree,
			"blank at the end": bytes.Replace(tree, []byte("RDH "), []byte(" RDH"), 1),
		} {
			m, err := Parse(payload)
			if err != nil || m.Version != 7 || !m.HasBPM || len(m.Cues) != 3 || m.Cues[2].HotCue != 7 {
				t.Errorf("countsChildWord=%v, %s: %+v, %v", counts, name, m, err)
			}
		}
		for name, payload := range map[string][]byte{
			"junk after the room":    slices.Concat(tree, make([]byte, 300), []byte{7}),
			"zeros and nothing else": make([]byte, 600),
			"a name of blanks":       bytes.Replace(tree, []byte("RDH "), []byte("    "), 1),
			"a blank between":        bytes.Replace(tree, []byte("RDH "), []byte("R H "), 1),
			// zeros behind the children of a frame: its length does not match them
			"zeros inside": tf.TraktorFrame{ID: "TRMD", Data: append(tf.TraktorFrame{ID: "DATA", Data: []byte{1}}.Bytes(counts), 0, 0, 0, 0)}.Bytes(counts),
		} {
			if name == "zeros inside" {
				payload[8] = 1 // one child
			}
			if m, err := Parse(payload); !errors.Is(err, ErrMalformed) {
				t.Errorf("countsChildWord=%v, %s was read: %+v, %v", counts, name, m, err)
			}
		}
	}
}

func TestSlotModesAndSparseSlots(t *testing.T) {
	m := &Metadata{MusicalKey: -1, Cues: []Cue{
		{Type: TypeGrid, StartMS: 10, HotCue: 0},
		{Type: TypeCue, StartMS: 100, HotCue: 2},
		{Type: TypeCue, StartMS: 200, HotCue: 5},
	}}
	p := MakePlan(m, SlotsButtons)
	if p.Shifted || p.Pads[0] != nil || p.Pads[2] == nil || p.Pads[5] == nil {
		t.Fatalf("buttons: %+v", p.Pads)
	}
	p = MakePlan(m, SlotsAfterGrid)
	if !p.Shifted || p.Pads[1] == nil || p.Pads[4] == nil || p.Pads[2] != nil || p.Pads[5] != nil {
		t.Fatalf("after-grid: %+v", p.Pads)
	}
	// A real cue on button 1: no shift in either mode, and the grid marker is still no pad.
	m.Cues = append(m.Cues, Cue{Type: TypeCue, StartMS: 5, HotCue: 0})
	p = MakePlan(m, SlotsAfterGrid)
	if p.Shifted || p.Pads[0] == nil || p.Pads[0].StartMS != 5 || p.Pads[2] == nil {
		t.Fatalf("cue on button 1: %+v", p.Pads)
	}
	// No grid at all: nothing shifts.
	p = MakePlan(&Metadata{MusicalKey: -1, Cues: []Cue{{Type: TypeCue, StartMS: 1, HotCue: 3}}}, SlotsAfterGrid)
	if p.Shifted || p.Pads[3] == nil || p.Grid != nil {
		t.Fatalf("no grid: %+v", p)
	}
}

func TestLoopsLoadAndMemoryCues(t *testing.T) {
	m := &Metadata{MusicalKey: -1, Cues: []Cue{
		{Name: "Drop loop", Type: TypeLoop, StartMS: 64000, LengthMS: 7680, HotCue: 3},
		{Name: "Outro", Type: TypeLoop, StartMS: 200000, LengthMS: 3840, HotCue: -1},
		{Name: "Load", Type: TypeLoad, StartMS: 1500, HotCue: -1},
		{Name: "Memo", Type: TypeCue, StartMS: 9000, HotCue: -1},
		{Name: "Zero loop", Type: TypeLoop, StartMS: 5000, LengthMS: 0, HotCue: 4},
		{Type: TypeCue, StartMS: 1, HotCue: 3}, // a second marker on button 4
	}}
	p := MakePlan(m, SlotsButtons)
	if c := p.Pads[3]; c == nil || !c.Loop || c.Name != "Drop loop" || c.StartMS != 64000 || c.LengthMS != 7680 {
		t.Fatalf("hot loop: %+v", c)
	}
	if c := p.Pads[4]; c == nil || c.Loop {
		t.Fatalf("a zero-length loop is a point cue: %+v", c)
	}
	if len(p.MemoryLoops) != 1 || p.MemoryLoops[0].Name != "Outro" || p.MainMS == nil || *p.MainMS != 1500 {
		t.Fatalf("memory loop %+v main %v", p.MemoryLoops, p.MainMS)
	}
	whys := map[string]int{}
	for _, s := range p.Skipped {
		whys[s.Why]++
	}
	if whys[WhyNoButton] != 1 || whys[WhyPadTaken] != 1 {
		t.Fatalf("skipped: %+v", p.Skipped)
	}
}

func TestGridMarkers(t *testing.T) {
	beat := 60000 / 125.0
	aligned := &Metadata{MusicalKey: -1, BPM: 125, HasBPM: true, Cues: []Cue{
		{Type: TypeGrid, StartMS: 100 + 64*beat, HotCue: -1},
		{Type: TypeGrid, StartMS: 100, HotCue: 0},
	}}
	if p := MakePlan(aligned, SlotsAfterGrid); p.Grid == nil || p.Grid.AnchorMS != 100 || p.Grid.Markers != 2 {
		t.Fatalf("aligned markers: %+v", p.Grid)
	}
	drift := &Metadata{MusicalKey: -1, BPM: 125, HasBPM: true, Cues: []Cue{
		{Type: TypeGrid, StartMS: 100, HotCue: 0},
		{Type: TypeGrid, StartMS: 100 + 64*beat + 20, HotCue: -1},
	}}
	if p := MakePlan(drift, SlotsAfterGrid); p.Grid != nil || p.Skipped[len(p.Skipped)-1].Why != WhyTempoChanges {
		t.Fatalf("markers off one tempo must not become a grid: %+v %+v", p.Grid, p.Skipped)
	}
	noBPM := &Metadata{MusicalKey: -1, Cues: []Cue{{Type: TypeGrid, StartMS: 100, HotCue: 0}}}
	if p := MakePlan(noBPM, SlotsAfterGrid); p.Grid != nil || p.Skipped[len(p.Skipped)-1].Why != WhyNoBPM {
		t.Fatalf("a marker without a BPM: %+v", p)
	}
	bpmOnly := &Metadata{MusicalKey: -1, BPM: 125, HasBPM: true}
	if p := MakePlan(bpmOnly, SlotsAfterGrid); p.Grid != nil {
		t.Fatalf("a BPM alone never makes a grid: %+v", p.Grid)
	}
}

func TestKeys(t *testing.T) {
	for k, want := range map[int]string{0: "C", 9: "A", 12: "Cm", 21: "Am", 23: "Bm"} {
		if got := KeyName(k); got != want {
			t.Errorf("MKEY %d: %q, want %q", k, got, want)
		}
	}
	for s, want := range map[string]string{"1d": "C", "2d": "G", "1m": "Am", "10m": "Cm", "12d": "F"} {
		if got := openKey(s); got != want {
			t.Errorf("Open Key %s: %q, want %q", s, got, want)
		}
	}
	if p := MakePlan(&Metadata{MusicalKey: -1, KeyText: "9m"}, SlotsAfterGrid); p.Key != "Fm" {
		t.Fatalf("TKEY fallback: %q", p.Key)
	}
}

func TestNoTraktorData(t *testing.T) {
	cases := map[string][]byte{
		"plain mp3":         tf.MP3Stream44k(8, 576),
		"id3 without priv":  append(tf.ID3Tag(3, tf.ID3Frame{ID: "TIT2", Content: []byte("\x00x")}), tf.MP3Stream44k(8, 576)...),
		"other owner":       append(tf.ID3Tag(4, tf.PrivFrame("www.example.com", []byte{1, 2, 3})), tf.MP3Stream44k(8, 576)...),
		"empty":             {},
		"id3v2.2":           append([]byte("ID3\x02\x00\x00\x00\x00\x00\x10"), make([]byte, 16)...),
		"short":             []byte("ID3"),
		"only padding left": tf.ID3Tag(3),
	}
	for name, file := range cases {
		if _, err := parseFile(t, file); !errors.Is(err, ErrNoTag) {
			t.Errorf("%s: %v, want ErrNoTag", name, err)
		}
	}
}

func TestID3Variants(t *testing.T) {
	tree := tf.TraktorSample()
	payload := tree.Bytes(false)
	big := tf.ID3Frame{ID: "APIC", Content: bytes.Repeat([]byte{0xff, 0xd8, 0x00}, 300000)} // cover first
	v24 := append(tf.ID3Tag(4, big, tf.PrivFrame("TRAKTOR4", payload)), tf.MP3Stream44k(8, 576)...)
	if m, err := parseFile(t, v24); err != nil || len(m.Cues) != 3 {
		t.Fatalf("ID3v2.4 after a large cover: %v", err)
	}
	// ID3v2.4 frame sizes written as plain integers (a known writer bug), including a cover picture
	// whose bytes at the wrong syncsafe offset happen to be zero.
	tag := tf.ID3Tag(4, tf.ID3Frame{ID: "TXXX", Content: bytes.Repeat([]byte{'a'}, 200)}, tf.PrivFrame("TRAKTOR4", payload))
	tag[10+4], tag[10+5], tag[10+6], tag[10+7] = 0, 0, 0, 200
	if m, err := parseFile(t, append(tag, tf.MP3Stream44k(8, 576)...)); err != nil || len(m.Cues) != 3 {
		t.Fatalf("plain sizes in ID3v2.4: %v", err)
	}
	cover := bytes.Repeat([]byte{0xff, 0xd8}, 0x00010203/2+1)[:0x00010203]
	for i := range 16 {
		cover[((1<<14)|(2<<7)|3)+i] = 0
	}
	plainCoverTag := tf.ID3Tag(4, tf.ID3Frame{ID: "APIC", Content: cover}, tf.PrivFrame("TRAKTOR4", payload))
	plainCoverTag[10+4], plainCoverTag[10+5], plainCoverTag[10+6], plainCoverTag[10+7] = 0, 1, 2, 3
	if m, err := parseFile(t, append(plainCoverTag, tf.MP3Stream44k(8, 576)...)); err != nil || len(m.Cues) != 3 {
		t.Fatalf("plain cover size with zeros at syncsafe offset in ID3v2.4: %v (m=%+v)", err, m)
	}
	// ID3v2.3 with the whole tag unsynchronised.
	priv := tf.PrivFrame("TRAKTOR4", payload)
	raw := tf.ID3Tag(3, priv)
	body := raw[10:]
	var un []byte
	for i, b := range body {
		un = append(un, b)
		if b == 0xff && (i+1 == len(body) || body[i+1]&0xe0 == 0xe0 || body[i+1] == 0) {
			un = append(un, 0)
		}
	}
	// Recompute frame size over the unsynchronised content is not needed: v2.3 sizes are of the
	// synchronised data. Only the tag size changes.
	h := append([]byte("ID3\x03\x00\x80"), syncsafeBytes(len(un))...)
	if m, err := parseFile(t, append(append(h, un...), tf.MP3Stream44k(8, 576)...)); err != nil || len(m.Cues) != 3 {
		t.Fatalf("unsynchronised ID3v2.3: %v", err)
	}
	// A file with one tag reads no more bytes than walking that single tag once.
	oneTag := tf.ID3Tag(3, tf.PrivFrame("TRAKTOR4", payload))
	singleFile := append(append([]byte(nil), oneTag...), tf.MP3Stream44k(32, 576)...)
	cr := &countingReaderAt{r: bytes.NewReader(singleFile)}
	if m, _, err := ReadMP3(cr, int64(len(singleFile))); err != nil || len(m.Cues) != 3 {
		t.Fatalf("single-tag counted read: %v", err)
	}
	// 10-byte ID3 header + 10-byte PRIV header + 9-byte owner Peek + PRIV body (excludes the 64-byte tag padding and all audio).
	if wantEnd := int64(len(oneTag) - 64); cr.bytes != int(wantEnd)+len("TRAKTOR4\x00") || cr.maxEnd != wantEnd {
		t.Fatalf("single-tag read %d bytes up to %d, want %d bytes up to %d", cr.bytes, cr.maxEnd, int(wantEnd)+len("TRAKTOR4\x00"), wantEnd)
	}
	// Two consecutive ID3v2 tags without and with 100 zero bytes between them, Traktor's data in the second.
	firstTag := tf.ID3Tag(3, tf.ID3Frame{ID: "TIT2", Content: []byte("\x00Title")})
	secondTag := tf.ID3Tag(4, tf.PrivFrame("TRAKTOR4", payload))
	for name, gap := range map[string][]byte{"no gap": nil, "100 zero bytes": make([]byte, 100)} {
		stacked := slices.Concat(firstTag, gap, secondTag, tf.MP3Stream44k(8, 576))
		if m, err := parseFile(t, stacked); err != nil || len(m.Cues) != 3 {
			t.Errorf("second ID3 tag (%s): %v (m=%+v)", name, err, m)
		}
	}
	// A broken later tag does not discard Traktor's data read from an earlier tag.
	brokenBehind := slices.Concat(secondTag, make([]byte, 100), []byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f junk"))
	if m, err := parseFile(t, brokenBehind); err != nil || len(m.Cues) != 3 {
		t.Errorf("broken later tag: %v (m=%+v)", err, m)
	}
}

type countingReaderAt struct {
	r      *bytes.Reader
	bytes  int
	maxEnd int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.bytes += n
	if off+int64(n) > c.maxEnd {
		c.maxEnd = off + int64(n)
	}
	return n, err
}

func syncsafeBytes(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

func TestMalformedTags(t *testing.T) {
	good := tf.TraktorSample().Bytes(false)
	mutate := func(f func([]byte) []byte) []byte { return f(append([]byte(nil), good...)) }
	cases := map[string][]byte{
		"truncated":       good[:len(good)-7],
		"one byte":        good[:1],
		"child count":     mutate(func(b []byte) []byte { b[8] = 9; return b }),
		"huge length":     mutate(func(b []byte) []byte { b[4], b[5], b[6], b[7] = 0xff, 0xff, 0xff, 0x7f; return b }),
		"bad id":          mutate(func(b []byte) []byte { b[0] = 0x01; return b }),
		"trailing junk":   append(append([]byte(nil), good...), 1, 2, 3),
		"cuep extra":      cuepTree(append(tf.TraktorCUEP(tf.TraktorSampleCues), 0)),
		"cuep short":      cuepTree(tf.TraktorCUEP(tf.TraktorSampleCues)[:50]),
		"cuep many":       cuepTree(tf.TraktorU32(1 << 30)),
		"cuep long name":  cuepTree(append(tf.TraktorU32(1), append(tf.TraktorU32(1), tf.TraktorU32(1<<20)...)...)),
		"no trmd":         tf.TraktorFrame{ID: "ABCD", Data: []byte{1}}.Bytes(false),
		"empty":           {},
		"too deep":        deepTree(20).Bytes(false),
		"too many frames": manyFrames(5000).Bytes(false),
	}
	for name, payload := range cases {
		m, err := Parse(payload)
		if err == nil {
			t.Errorf("%s: parsed: %+v", name, m)
		} else if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Damaged ID3 around a good payload.
	file := append(tf.ID3Tag(3, tf.PrivFrame("TRAKTOR4", good)), tf.MP3Stream44k(4, 576)...)
	for name, f := range map[string][]byte{
		"tag past eof": file[:40],
		"size not syncsafe": func() []byte {
			b := append([]byte(nil), file...)
			b[6] = 0x80
			return b
		}(),
		"frame past tag": func() []byte {
			b := append([]byte(nil), file...)
			b[10+4] = 0x7f
			return b
		}(),
	} {
		if _, err := parseFile(t, f); err == nil || errors.Is(err, ErrNoTag) && name != "tag past eof" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A compressed TRAKTOR4 frame is reported, not misread.
	c := tf.ID3Tag(3, tf.PrivFrame("TRAKTOR4", good))
	c[10+9] = 0x80
	if _, err := parseFile(t, append(c, tf.MP3Stream44k(4, 576)...)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("compressed frame: %v", err)
	}
}

func cuepTree(cuep []byte) []byte {
	return tf.TraktorFrame{ID: "TRMD", Kids: []tf.TraktorFrame{{ID: "DATA", Kids: []tf.TraktorFrame{{ID: "CUEP", Data: cuep}}}}}.Bytes(false)
}

func deepTree(n int) tf.TraktorFrame {
	f := tf.TraktorFrame{ID: "LEAF", Data: []byte{1}}
	for i := 0; i < n; i++ {
		f = tf.TraktorFrame{ID: "NODE", Kids: []tf.TraktorFrame{f}}
	}
	return tf.TraktorFrame{ID: "TRMD", Kids: []tf.TraktorFrame{f}}
}

func manyFrames(n int) tf.TraktorFrame {
	kids := make([]tf.TraktorFrame, n)
	for i := range kids {
		kids[i] = tf.TraktorFrame{ID: "XXXX", Data: nil}
	}
	return tf.TraktorFrame{ID: "TRMD", Kids: []tf.TraktorFrame{{ID: "DATA", Kids: kids}}}
}

func TestBadValuesAreSkippedNotImported(t *testing.T) {
	m := &Metadata{MusicalKey: -1, Cues: []Cue{
		{Type: TypeCue, StartMS: math.NaN(), HotCue: 1},
		{Type: TypeCue, StartMS: -5, HotCue: 2},
		{Type: TypeCue, StartMS: 5, HotCue: 8},
		{Type: TypeCue, StartMS: 5, HotCue: -7},
		{Type: CueType(9), StartMS: 5, HotCue: 3},
		{Type: TypeLoop, StartMS: 5, LengthMS: math.Inf(1), HotCue: 4},
	}}
	p := MakePlan(m, SlotsButtons)
	for i, c := range p.Pads {
		if c != nil {
			t.Fatalf("pad %d imported from a bad entry: %+v", i, c)
		}
	}
	if len(p.Skipped) != 6 {
		t.Fatalf("skipped %+v", p.Skipped)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(tf.TraktorSample().Bytes(false))
	f.Add(tf.TraktorPayload(tf.TraktorSample(), true))
	f.Add(cuepTree(tf.TraktorCUEP([]tf.TraktorCue{{Type: 5, StartMS: 1, LengthMS: 2, HotCue: 3}})))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := Parse(b)
		if err != nil {
			return
		}
		if len(m.Cues) > maxCues {
			t.Fatalf("%d cues", len(m.Cues))
		}
		_ = MakePlan(m, SlotsAfterGrid)
		_ = MakePlan(m, SlotsButtons)
	})
}

func FuzzReadMP3(f *testing.F) {
	tree := tf.TraktorSample()
	f.Add(tf.TraktorMP3(&tree, 4, 576))
	f.Add(append(tf.ID3Tag(4, tf.PrivFrame("TRAKTOR4", tree.Bytes(true))), tf.MP3Stream44k(2, 576)...))
	f.Add([]byte("ID3\x04\x00\x40\x00\x00\x00\x20"))
	f.Fuzz(func(t *testing.T, b []byte) {
		payload, err := FindPayload(bytes.NewReader(b), int64(len(b)))
		if err == nil && len(payload) > MaxPayloadBytes {
			t.Fatalf("payload of %d bytes", len(payload))
		}
		if err == nil {
			_, _ = Parse(payload)
		}
	})
}
