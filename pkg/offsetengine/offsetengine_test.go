package offsetengine

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

const fixtures = "../../internal/audioheader/testdata"

// Pin both the historical #318 values and the actual applied offsets.
// Both 01-LAME and 04-Xing-only start stereo over joint-stereo payload.
func TestRekordboxToEngineOnRealFixtures(t *testing.T) {
	want := map[string]struct {
		class         string
		legacy, delta int
	}{
		"01-lame-cbr-info-44100.mp3":       {"mp3:Info:LAME", 2257, 2257},
		"01-lame-cbr-info-48000.mp3":       {"mp3:Info:LAME", 2257, 1105},
		"03-lavc-vbr-xing-44100.mp3":       {"mp3:Xing:Lavc", 1105, 1105},
		"04-xing-only-44100.mp3":           {"mp3:Xing:none", 1152, 0},
		"04-xing-only-48000.mp3":           {"mp3:Xing:none", 1152, 0},
		"05-headerless-lame-44100.mp3":     {"mp3:none:none", 0, 0},
		"05-headerless-lame-48000.mp3":     {"mp3:none:none", 0, 0},
		"06-headerless-shine-44100.mp3":    {"mp3:none:none", 0, 0},
		"07-lavc-cbr-info-48000-id3.mp3":   {"mp3:Info:Lavc", 1105, 1105},
		"08-lavc-cbr-info-48000-noid3.mp3": {"mp3:Info:Lavc", 1105, 1105},
		"09-lavc-vbr-xing-48000-id3.mp3":   {"mp3:Xing:Lavc", 1105, 1105},
		"10-lavc-vbr-xing-48000-noid3.mp3": {"mp3:Xing:Lavc", 1105, 1105},
	}
	files, _ := filepath.Glob(filepath.Join(fixtures, "*.mp3"))
	if len(files) != len(want) {
		t.Fatalf("%d fixtures, table has %d", len(files), len(want))
	}
	for _, p := range files {
		name := filepath.Base(p)
		info, err := compat.AudioHeader(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Probe(p)
		if err != nil {
			t.Fatal(err)
		}
		w := want[name]
		d := RekordboxToEngine(f, info.RekordboxOffset())
		if f.Class() != w.class || info.RekordboxOffset() != w.legacy || d.Delta != w.delta || RekordboxOffset(info) != w.delta {
			t.Errorf("%s: class %q legacy %d decision %+v, want %+v", name, f.Class(), info.RekordboxOffset(), d, w)
		}
		if name == "01-lame-cbr-info-44100.mp3" {
			// 626 + 626 + 627 bytes required; the third frame is one byte short.
			if d.Result.OK || d.Result.Status != Open || d.Applied != "legacy" {
				t.Errorf("%s: incomplete frame must preserve legacy: %+v", name, d)
			}
		} else if !d.Result.OK || d.Result.Status != Measured || d.Applied != "engine" {
			t.Errorf("%s: expected a measured offset, got %+v", name, d)
		}
	}
}

func rewriteEncoder(t *testing.T, src, name string) string {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b, []byte("LAME3.100"))
	if i < 0 {
		t.Fatal("no LAME extension in fixture")
	}
	copy(b[i:], name)
	p := filepath.Join(t.TempDir(), "x.mp3")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// Rewriting only the extension on a stereo tag over joint-stereo payload
// changes Engine's gapless trim, never rekordbox's frame-1 restart.
func TestMP3RBMapEncoderRewrite(t *testing.T) {
	for _, c := range []struct {
		enc, class string
		delay      bool
		want       int
	}{
		{"Lame3.100", "mp3:Info:Lame", false, 0},
		{"iTunes12.", "mp3:Info:iTunes", false, 0},
		{"LAME3.100", "mp3:Info:LAME", true, 1105},
	} {
		p := rewriteEncoder(t, filepath.Join(fixtures, "01-lame-cbr-info-48000.mp3"), c.enc)
		info, err := compat.AudioHeader(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Probe(p)
		if err != nil {
			t.Fatal(err)
		}
		if f.Class() != c.class || f.DelayField != c.delay || TrimOf(Rekordbox7, f) != "1152" ||
			StatusOf(Rekordbox7, f) != string(Measured) || RekordboxOffset(info) != c.want {
			t.Errorf("%s: facts %+v result %+v, want class %s delta %d", c.enc, f, Resolve(Rekordbox7, Engine53, f), c.class, c.want)
		}
	}
}

// rbMapStream builds 48 kHz MPEG-1 Layer III frames (128 kb/s, no padding).
// modes[0] belongs to the tag itself, not the first audio frame.
func rbMapStream(tag, encoder, modes string) []byte {
	const size = 384
	b := make([]byte, len(modes)*size)
	for i := range modes {
		binary.BigEndian.PutUint32(b[i*size:], 0xfffb9400|uint32(modes[i]-'0')<<6)
	}
	if tag == "VBRI" {
		copy(b[36:], tag)
		binary.BigEndian.PutUint16(b[40:], 1)
		binary.BigEndian.PutUint32(b[46:], uint32(len(b)))
		binary.BigEndian.PutUint32(b[50:], uint32(len(modes)-1))
	} else {
		p := 36
		if modes[0] == '3' {
			p = 21
		}
		copy(b[p:], tag)
		binary.BigEndian.PutUint32(b[p+4:], 1)
		binary.BigEndian.PutUint32(b[p+8:], uint32(len(modes)-1))
		copy(b[p+12:], encoder)
		b[p+12+21] = 0x24 // delay 0x240 = 576 samples
	}
	return b
}

func TestMP3RBMapControlsAppliedOffset(t *testing.T) {
	for _, tc := range []struct {
		tag, enc, modes    string
		legacy, engine, rb int
	}{
		{"Info", "LAME3.100", "01111", 2257, 2257, 1152},
		{"Xing", "Lavc61.19", "00001", 1105, 2257, 0}, // a change at frame 4 is too late
		{"Info", "Lavf61.7.", "33333", 1105, 2257, 0}, // mono
		{"Info", "Lavf61.7.", "00", 1105, 2257, 0},    // clean EOF after one complete audio frame
		{"Info", "Lame3.100", "0000", 1152, 1152, 0},
		{"Info", "Lame3.100", "0111", 1152, 1152, 1152},
		{"Xing", "iTunes12.", "0000", 1152, 1152, 0},
		{"Xing", "iTunes12.", "0222", 1152, 1152, 1152},
		{"VBRI", "", "0000", 0, 1152, 0},
		{"VBRI", "", "0111", 0, 1152, 1152},
	} {
		b := rbMapStream(tc.tag, tc.enc, tc.modes)
		for _, id3 := range [][]byte{nil, {'I', 'D', '3', 4, 0, 0, 0, 0, 0, 2, 'x', 'y'}} {
			data := append(id3, b...)
			info, err := compat.AudioHeaderReader(bytes.NewReader(data), int64(len(data)), "test.mp3")
			if err != nil {
				t.Fatal(err)
			}
			f := FactsOf(info)
			d := RekordboxToEngine(f, info.RekordboxOffset())
			want := tc.engine - tc.rb
			if got := RekordboxOffset(info); got != want || info.RekordboxOffset() != tc.legacy ||
				!d.Result.OK || d.Result.Status != Measured || d.Applied != "engine" || d.Delta != want ||
				TrimOf(Engine53, f) != strconv.Itoa(tc.engine) || TrimOf(Rekordbox7, f) != strconv.Itoa(tc.rb) {
				t.Errorf("%s %q modes %s ID3=%t: applied=%d legacy=%d decision=%+v, want %d - %d = %d measured",
					tc.tag, tc.enc, tc.modes, len(id3) > 0, got, info.RekordboxOffset(), d, tc.engine, tc.rb, want)
			}
		}
	}
}

func TestMP3RBMapOpenKeepsLegacy(t *testing.T) {
	stream := func(modes string) []byte { return rbMapStream("Info", "Lavc61.19", modes) }
	rateChange := stream("0000")
	binary.BigEndian.PutUint32(rateChange, 0xfffb9000) // 44.1 kHz tag, 48 kHz payload
	rateChange = append(append(rateChange[:384:384], make([]byte, 417-384)...), rateChange[384:]...)
	for name, b := range map[string][]byte{
		"restart-at-2":  stream("01000"),
		"restart-at-3":  stream("01100"),
		"truncated":     stream("0000")[:4*384-1],
		"tag-only":      stream("0000")[:384],
		"mixed-rate":    rateChange,
		"gap-after-tag": append(append(stream("0000")[:384:384], 1, 2, 3), stream("0000")[384:]...),
	} {
		info, err := compat.AudioHeaderReader(bytes.NewReader(b), int64(len(b)), "test.mp3")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		f := FactsOf(info)
		d := RekordboxToEngine(f, info.RekordboxOffset())
		if d.Result.OK || d.Result.Status != Open || d.Applied != "legacy" || RekordboxOffset(info) != 1105 ||
			RekordboxToEngine(f, 0).Delta != 0 ||
			TrimOf(Rekordbox7, f) != "" || StatusOf(Rekordbox7, f) != string(Open) || TrimOf(Engine53, f) != "2257" {
			t.Errorf("%s: decision=%+v facts=%+v, want open / legacy 1105, Engine still 2257", name, d, f)
		}
	}
}

// vbriFile prepends one silent frame carrying a Fraunhofer VBRI header to an untagged MP3.
func vbriFile(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtures, "05-headerless-lame-48000.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	id3 := 0
	if string(b[:3]) == "ID3" {
		id3 = 10 + (int(b[6])<<21 | int(b[7])<<14 | int(b[8])<<7 | int(b[9]))
	}
	h := binary.BigEndian.Uint32(b[id3:]) &^ (1 << 9)
	kbps := [15]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}[(h>>12)&15]
	if (h>>19)&3 != 3 || (h>>17)&3 != 1 || (h>>10)&3 != 1 {
		t.Fatalf("fixture is not MPEG-1 Layer III 48 kHz: %08x", h)
	}
	size := 144000 * kbps / 48000
	fr := make([]byte, size)
	binary.BigEndian.PutUint32(fr, h)
	copy(fr[36:], "VBRI")
	binary.BigEndian.PutUint16(fr[40:], 1)
	binary.BigEndian.PutUint16(fr[42:], 1105)
	binary.BigEndian.PutUint16(fr[44:], 75)
	audio := b[id3:]
	binary.BigEndian.PutUint32(fr[46:], uint32(len(audio)+size))
	binary.BigEndian.PutUint32(fr[50:], uint32(len(audio)/size+1))
	out := append(append(append([]byte{}, b[:id3]...), fr...), audio...)
	p := filepath.Join(t.TempDir(), "vbri.mp3")
	if err := os.WriteFile(p, out, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVBRIIsATagFrameForEngineAndPlayedOnMatchingHeaders(t *testing.T) {
	f, err := Probe(vbriFile(t))
	if err != nil {
		t.Fatal(err)
	}
	if f.Class() != "mp3:VBRI:none" || f.F != 1152 {
		t.Fatalf("facts %+v class %q", f, f.Class())
	}
	if r, ok := Engine53.rule(f.Class()); !ok || trim(r.Trim, f) != 1152 {
		t.Fatalf("engine trim of a VBRI frame: %+v", r)
	}
	if r := Resolve(Rekordbox7, Engine53, f); !r.OK || r.Status != Measured || r.Delta != 1152 {
		t.Fatalf("matching VBRI tag: %+v, want measured delta 1152", r)
	}
}

func TestTagCRCAndStructuralFacts(t *testing.T) {
	f, err := Probe(filepath.Join(fixtures, "08-lavc-cbr-info-48000-noid3.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	if f.TagCRC != "valid" || f.F != 1152 || f.D != 576 || f.Family != "Lavc" || f.CRCProtected {
		t.Fatalf("facts %+v", f)
	}
}

func TestAACPrimingPrecedenceFollowsBoxOrder(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.m4a")
	if err := os.WriteFile(p, testfixture.AACWithPriming(), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Probe(p)
	if err != nil {
		t.Fatal(err)
	}
	info, err := compat.AudioHeader(p)
	if err != nil {
		t.Fatal(err)
	}
	if f.Format != "aac" || f.MP4.SMPBPriming != 2048 || f.Class() != "aac:smpb" {
		t.Fatalf("facts %+v class %q", f, f.Class())
	}
	if d := RekordboxToEngine(f, info.RekordboxOffset()); d.Delta != 2048 || info.RekordboxOffset() != 2048 {
		t.Fatalf("decision %+v legacy %d", d, info.RekordboxOffset())
	}
	// libavformat 58 (H2's M4A matrix): an iTunSMPB in a udta after the trak overrides the edit list; one in a udta
	// before the trak is ignored, with or without an edit list.
	g := f
	g.MP4.ElstPriming = 1024
	if trim(AtomLastMP4, g) != 2048 {
		t.Fatal("udta after trak: iTunSMPB must win")
	}
	g.MP4.UdtaBeforeTrak = true
	if trim(AtomLastMP4, g) != 1024 || g.Class() != "aac:smpb:elst:udtafirst:disagree" {
		t.Fatalf("udta before trak: the edit list must win (class %q)", g.Class())
	}
	h := f
	h.MP4.UdtaBeforeTrak = true
	if trim(AtomLastMP4, h) != 0 {
		t.Fatal("udta before trak and no edit list: Engine trims nothing (stock lavf58: 353824 samples, no trim)")
	}
	if d := RekordboxToEngine(g, 0); d.Delta != 2048 || d.Result.Status != Measured {
		t.Fatalf("udta before trak: the player takes the edit list twice: %+v", d)
	}
	// With no edit list the source is still inferred. A possible legacy value stays.
	if d := RekordboxToEngine(f, 0); d.Delta != 0 || d.Applied != "legacy" {
		t.Fatalf("an Inferred rule moved a possible legacy AAC offset: %+v", d)
	}
}

// playerM4A builds container headers only. Go through AudioHeaderReader rather than
// injecting Facts: compat's actual legacy value must not win over the player rule.
func playerM4A(e, s int, before, empty bool) []byte {
	box := func(name string, parts ...[]byte) []byte {
		b := make([]byte, 8)
		copy(b[4:], name)
		for _, part := range parts {
			b = append(b, part...)
		}
		binary.BigEndian.PutUint32(b, uint32(len(b)))
		return b
	}
	mdhd, hdlr := make([]byte, 24), make([]byte, 24)
	binary.BigEndian.PutUint32(mdhd[12:], 44100)
	binary.BigEndian.PutUint32(mdhd[16:], 44100*60)
	copy(hdlr[8:], "soun")
	stsd, mp4a := make([]byte, 8), make([]byte, 28)
	stsd[7], mp4a[17], mp4a[19] = 1, 2, 16
	binary.BigEndian.PutUint32(mp4a[24:], 44100<<16)
	mdia := box("mdia", box("mdhd", mdhd), box("hdlr", hdlr),
		box("minf", box("stbl", box("stsd", stsd, box("mp4a", mp4a)))))
	var edts, udta []byte
	if e > 0 {
		elst := make([]byte, 8)
		elst[7] = 1
		if empty {
			elst[7]++
			elst = append(elst, 0, 0, 0, 1, 0xff, 0xff, 0xff, 0xff, 0, 1, 0, 0)
		}
		entry := make([]byte, 12)
		binary.BigEndian.PutUint32(entry, 44100*60)
		binary.BigEndian.PutUint32(entry[4:], uint32(e))
		entry[9] = 1 // rate 1.0
		edts = box("edts", box("elst", elst, entry))
	}
	if s > 0 {
		text := fmt.Sprintf(" 00000000 %08X 000001C0 0000000000279F00", s)
		item := box("----", box("mean", make([]byte, 4), []byte("com.apple.iTunes")),
			box("name", make([]byte, 4), []byte("iTunSMPB")), box("data", make([]byte, 8), []byte(text)))
		udta = box("udta", box("meta", make([]byte, 4), box("ilst", item)))
	}
	first, second := box("trak", edts, mdia), udta
	if before {
		first, second = second, first
	}
	return bytes.Join([][]byte{box("ftyp", []byte("M4A \x00\x00\x00\x00")), box("moov", first, second),
		box("mdat", make([]byte, 1024))}, nil)
}

func TestAACPlayerEditListOffsets(t *testing.T) {
	for _, tc := range []struct {
		e, s          int
		before, empty bool
		want          int // -1: seek ambiguity, preserve legacy
	}{
		{1024, 0, false, false, 2048},
		{1024, 0, false, true, 2048},
		{1024, 1024, false, false, 2048},
		{1024, 1024, false, true, 2048},
		{2112, 2112, false, false, 4224},
		{3328, 734, false, false, 6400},
		{512, 2560, false, false, 3072},
		{512, 2560, true, false, 1024},
		{0, 2112, false, false, 2112},
		{1024, 2112, false, false, -1},
		{1024, 2112, false, true, -1},
		{3329, 734, false, false, -1},
		{3328, 734, false, true, -1},
		{512, 2560, false, true, -1},
		{1446, 2747, false, false, -1},
	} {
		b := playerM4A(tc.e, tc.s, tc.before, tc.empty)
		info, err := compat.AudioHeaderReader(bytes.NewReader(b), int64(len(b)), "sample.m4a")
		f := FactsOf(info)
		legacy := info.RekordboxOffset()
		wantLegacy := tc.s
		if wantLegacy == 0 {
			wantLegacy = tc.e
		}
		if err != nil || f.Format != "aac" || !f.MP4.OK || f.MP4.ElstPriming != tc.e || f.MP4.SMPBPriming != tc.s ||
			f.MP4.UdtaBeforeTrak != tc.before || (f.MP4.EmptyEdits > 0) != tc.empty ||
			legacy != wantLegacy {
			t.Fatalf("%+v: header %+v legacy=%d err=%v", tc, f, legacy, err)
		}
		d := RekordboxToEngine(f, legacy)
		got := RekordboxOffset(info)
		if tc.want < 0 {
			if d.Result.OK || d.Result.Status != Open || d.Applied != "legacy" || d.Delta != legacy || got != legacy ||
				TrimOf(Engine53, f) != "" || StatusOf(Engine53, f) != string(Open) {
				t.Errorf("%+v: want Open and legacy=%d, got %+v offset=%d", tc, legacy, d, got)
			}
			continue
		}
		if !d.Result.OK || d.Result.Delta != tc.want || d.Applied != "engine" || d.Delta != tc.want || got != tc.want ||
			(tc.e > 0 && d.Result.Status != Measured) || TrimOf(Engine53, f) != strconv.Itoa(tc.want) {
			t.Errorf("%+v: legacy=%d, got %+v offset=%d", tc, legacy, d, got)
		}
	}
}

func TestPVBRWitness(t *testing.T) {
	body := make([]byte, 4+401*4) // 4 header bytes beyond the common 12 (len_header 16)
	binary.BigEndian.PutUint32(body[4+400*4:], 117*1152)
	dat := testfixture.PMAI(testfixture.Section("PVBR", 16, body))
	p, err := ParsePVBR(dat)
	if err != nil {
		t.Fatal(err)
	}
	f := Facts{Format: "mp3", Tag: "Info", F: 1152}
	if c, ok := p.TagFrameCounted(f, 116); !ok || !c {
		t.Fatalf("117 counted of 116 audio frames: counted=%v ok=%v", c, ok)
	}
	if c, ok := p.TagFrameCounted(f, 117); !ok || c {
		t.Fatalf("117 counted of 117 audio frames: counted=%v ok=%v", c, ok)
	}
	if _, ok := p.TagFrameCounted(f, 100); ok {
		t.Fatal("a total that fits neither reading must not decide")
	}
}

// appliedTable is RekordboxToEngine's applied offset for one file of every class the rules know, with an impossible
// legacy value (999999): every entry shows what the engine applies on its own, 999999 where it defers to legacy.
// Tagged MP3s pin both matching headers and a restart at frame one, in that order.
func appliedTable() string {
	var b strings.Builder
	mp3 := func(tag, enc string, delay bool) Facts {
		return Facts{Format: "mp3", SampleRate: 44100, Tag: tag, F: map[bool]int{true: 1152, false: 0}[tag != ""],
			Encoder: enc, Family: family(enc), D: map[bool]int{true: 576, false: 0}[delay], DelayField: delay,
			RBMapKnown: tag != ""}
	}
	cases := []Facts{
		mp3("Info", "LAME3.100", true), mp3("Xing", "LAME3.100", true), mp3("Info", "Lavc61.19", true),
		mp3("Xing", "Lavc61.19", true), mp3("Info", "Lavf58.76", true), mp3("Xing", "", false),
		mp3("Info", "iTunes12.", false), mp3("Info", "Lame3.100", false), mp3("VBRI", "", false), mp3("", "", false),
		{Format: "aac", MP4: compat.MP4Timing{OK: true, SMPBPriming: 2112}},
		{Format: "aac", MP4: compat.MP4Timing{OK: true, ElstPriming: 1024}},
		{Format: "aac", MP4: compat.MP4Timing{OK: true, ElstPriming: 2112, SMPBPriming: 2112}},
		{Format: "aac", MP4: compat.MP4Timing{OK: true, ElstPriming: 1024, SMPBPriming: 2112}},
		{Format: "aac", MP4: compat.MP4Timing{OK: true, SMPBPriming: 1024, UdtaBeforeTrak: true}},
		{Format: "wav"}, {Format: "flac"}, {Format: "aiff"},
	}
	for _, f := range cases {
		if f.Tag == "VBRI" {
			f.Family = ""
		}
		d := RekordboxToEngine(f, 999999)
		b.WriteString(f.Class() + "=" + strconv.Itoa(d.Delta))
		if f.RBMapKnown {
			f.RBMapStart = 1
			b.WriteString("/" + strconv.Itoa(RekordboxToEngine(f, 999999).Delta))
		}
		b.WriteByte(';')
	}
	return b.String()
}

// The applied offsets are part of every staged track (rbstate.Rules). Changing what the engine applies must raise
// Rules (and SC_RBS_RULES) in the same commit, so already-imported sticks are converted again exactly once; then
// update both pins here.
func TestAppliedOffsetsArePinnedToRules(t *testing.T) {
	const pinnedRules = 9
	if ModelVersion != 2 || Engine53.Version != 3 || Rekordbox7.Version != 2 {
		t.Errorf("Rules %d require model/Engine53/Rekordbox7 versions 2/3/2, got %d/%d/%d",
			pinnedRules, ModelVersion, Engine53.Version, Rekordbox7.Version)
	}
	const pinned = "mp3:Info:LAME=2257/1105;mp3:Xing:LAME=2257/1105;mp3:Info:Lavc=2257/1105;mp3:Xing:Lavc=2257/1105;" +
		"mp3:Info:Lavf=2257/1105;mp3:Xing:none=1152/0;mp3:Info:iTunes=1152/0;mp3:Info:Lame=1152/0;mp3:VBRI:none=1152/0;" +
		"mp3:none:none=0;aac:smpb=2112;aac:elst=2048;aac:smpb:elst=4224;aac:smpb:elst:disagree=999999;" +
		"aac:smpb:udtafirst=0;wav=0;flac=0;aiff=0;"
	if got := appliedTable(); got != pinned || rbstate.Rules != pinnedRules {
		t.Fatalf("applied offsets or Rules changed without updating the pins:\n got %s (Rules %d)\nwant %s (Rules %d)",
			got, rbstate.Rules, pinned, pinnedRules)
	}
}

// A hand-built AudioInfo (no header facts) must keep its legacy offset: TestRbxApplyHeaderUsesInfoLinkTimeline in
// pkg/webui builds one with RekordboxOffsetSamples 1105 and no Timeline facts.
func TestFactlessAudioInfoKeepsLegacy(t *testing.T) {
	info := compat.AudioInfo{Format: "mp3", SampleRate: 44100, StartOffsetSamples: 2257, RekordboxOffsetSamples: 1105}
	if got := RekordboxOffset(info); got != 1105 {
		t.Fatalf("RekordboxOffset = %d, want the legacy 1105", got)
	}
	aac := compat.AudioInfo{Format: "aac", SampleRate: 44100, StartOffsetSamples: 2112}
	if got := RekordboxOffset(aac); got != 2112 {
		t.Fatalf("AAC RekordboxOffset = %d, want the legacy 2112", got)
	}
	for _, format := range []string{"flac", "wav", "aiff", "alac"} {
		info := compat.AudioInfo{Format: format, SampleRate: 44100, StartOffsetSamples: 777}
		if got := RekordboxOffset(info); got != 777 {
			t.Fatalf("%s RekordboxOffset = %d, want the legacy 777", format, got)
		}
	}
}

// An M4A whose iTunSMPB sits in a udta before the trak and has no edit list: stock lavf58 trims nothing (H2), but the
// legacy rule applied the iTunSMPB priming. No rekordbox behaviour (keep, trim iTunSMPB, trim the edit list) can make
// that legacy value right, so the engine replaces it although the rekordbox AAC rule is only inferred.
func TestImpossibleLegacyAACOffsetIsReplaced(t *testing.T) {
	f := Facts{Format: "aac", SampleRate: 44100, MP4: compat.MP4Timing{OK: true, Codec: "mp4a", SMPBPriming: 1024, UdtaBeforeTrak: true}}
	if c := f.Class(); c != "aac:smpb:udtafirst" {
		t.Fatalf("class %q", c)
	}
	d := RekordboxToEngine(f, 1024)
	if d.Delta != 0 || d.Applied != "engine-legacy-impossible" {
		t.Fatalf("decision %+v, want 0 replacing the impossible legacy 1024", d)
	}
	// A legacy value some source behaviour can produce stays while the rekordbox rule is inferred.
	g := Facts{Format: "aac", SampleRate: 44100, MP4: compat.MP4Timing{OK: true, Codec: "mp4a", SMPBPriming: 2112, ElstPriming: 1024}}
	if d := RekordboxToEngine(g, 1088); d.Delta != 1088 || d.Applied != "legacy" {
		t.Fatalf("possible legacy (a source that trims the edit list) replaced: %+v", d)
	}
}

// Engine's timeline for an M4A whose iTunSMPB (after the trak) disagrees with its edit list differs between linear
// playback and positions after a seek, so no offset is right for both: the class is open and legacy stays.
func TestSeekInconsistentAACClassIsOpen(t *testing.T) {
	f := Facts{Format: "aac", SampleRate: 44100, MP4: compat.MP4Timing{OK: true, Codec: "mp4a", SMPBPriming: 2112, ElstPriming: 1024}}
	if c := f.Class(); c != "aac:smpb:elst:disagree" {
		t.Fatalf("class %q", c)
	}
	if r := Resolve(Rekordbox7, Engine53, f); r.OK || r.Status != Open {
		t.Fatalf("resolve %+v, want open", r)
	}
	if d := RekordboxToEngine(f, 2112); d.Delta != 2112 || d.Applied != "legacy" {
		t.Fatalf("decision %+v", d)
	}
}

// Junk before the first frame: FFmpeg's resync skips a tag frame whose header differs from the audio frames
// (stock lavf58 drops it and applies no gapless delay: E-R8-1). The class must say so, not "no tag".
func TestJunkBeforeTheTagFrameIsItsOwnClass(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(fixtures, "08-lavc-cbr-info-48000-noid3.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "junk.mp3")
	if err := os.WriteFile(p, append([]byte{1, 2, 3}, b...), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Probe(p)
	if err != nil {
		t.Fatal(err)
	}
	if f.Class() != "mp3:junk:Info:skipped" || TrimOf(Engine53, f) != "1152" {
		t.Fatalf("class %q engine trim %q, want mp3:junk:Info:skipped / 1152", f.Class(), TrimOf(Engine53, f))
	}
	info, err := compat.AudioHeader(p)
	if err != nil {
		t.Fatal(err)
	}
	if d := RekordboxToEngine(f, info.RekordboxOffset()); d.Delta != info.RekordboxOffset() {
		t.Fatalf("an open rekordbox class moved the legacy offset: %+v", d)
	}
}
