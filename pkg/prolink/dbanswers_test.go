package prolink

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func capturedBlob(t *testing.T, name string, arg int) []byte {
	t.Helper()
	m, err := readDBMessage(bytes.NewReader(capturedLoad(t)[name].reply))
	if err != nil {
		t.Fatal(name, err)
	}
	return m.args[arg].data
}

// The cue list of a CDJ-2000nexus for hot cues A, B and C, byte for byte, from the same three places.
func TestCueListIsThePlayersOwn(t *testing.T) {
	a := &trackAnalysis{Analysis: &rekordbox.Analysis{Cues: []rekordbox.Cue{{HotCue: 1, TimeMS: 0x10f}, {HotCue: 2, TimeMS: 0xf99e}, {HotCue: 3, TimeMS: 0x15d0b}, {HotCue: 4, TimeMS: 90000}}}}
	got := (dbMessage{tx: 0x380036f, kind: 0x4702, args: append([]dbField{dbNumber(0x2104), dbNumber(0)}, a.cueArgs()...)}).bytes()
	if want := capturedLoad(t)["S06 2104"].reply; !bytes.Equal(got, want) {
		t.Fatalf("cue list\n got % x\nwant % x", got, want)
	}
}

func TestGridAndDetailHeadsAreThePlayersOwn(t *testing.T) {
	raw := capturedLoad(t)
	beats := make([]rekordbox.Beat, 0x40e)
	for i := range beats {
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: 132.01, TimeMS: 0x10f + uint32(i)*454}
	}
	a := &trackAnalysis{Analysis: &rekordbox.Analysis{Beats: beats, Waveforms: []rekordbox.Waveform{{Tag: "PWV3", EntryBytes: 1, Data: bytes.Repeat([]byte{0xe0}, 0x1145f)}}}}
	// Behind the four fields the blob begins at 0x34; its last header word differs from song to song.
	const blob = 0x34
	grid, detail := raw["S06 2204"], raw["S06 2904"]
	if g := a.grid(); len(g)+blob+5 != grid.replyBytes || !bytes.Equal(g[:16], grid.reply[blob:blob+16]) || !bytes.Equal(g[20:36], grid.reply[blob+20:blob+36]) {
		t.Fatalf("grid head % x, a player's % x", a.grid()[:36], grid.reply[blob:blob+36])
	}
	if d := a.detail(); len(d)+blob != detail.replyBytes || !bytes.Equal(d[:16], detail.reply[blob:blob+16]) {
		t.Fatalf("detail head % x, a player's % x", a.detail()[:16], detail.reply[blob:blob+16])
	}
	if p := capturedBlob(t, "S06 2004", 3); len(p) != 900 || p[0] != 0x10 || p[2] != 0x13 {
		t.Fatal("captured preview")
	}
	mono := make([]byte, 400)
	mono[0], mono[1] = 0x10, 0x13|3<<5
	section := section("PWAV", 20, append([]byte{0, 0, 1, 0x90, 0, 1, 0, 0}, mono...))
	b := &trackAnalysis{sections: map[string][][]byte{}, Analysis: &rekordbox.Analysis{}}
	b.add("DAT", pmai(section))
	if p := b.preview(); len(p) != 900 || p[0] != 0x10 || p[1] != 0 || p[2] != 0x13 || p[3] != 3 {
		t.Fatalf("preview columns % x (%d)", p[:4], len(p))
	}
}

// 0x2c04 names a section and the file it stands in: each comes from there as it is, behind its length, and the kinds a file
// does not have are made from the detail there is.
func TestSectionsComeFromTheFileThatIsNamed(t *testing.T) {
	bands := make([]byte, 3*1500)
	for i := range bands {
		bands[i] = byte(i * 7)
	}
	grid := []rekordbox.Beat{{Number: 1, BPM: 120, TimeMS: 10}, {Number: 2, BPM: 120, TimeMS: 510}}
	cues := []rekordbox.Cue{{HotCue: 1, TimeMS: 510, Name: "Drop", Color: [4]byte{255, 0x28, 0xe2, 0x14}}, {TimeMS: 10}}
	dat, ext, two, err := analysisFiles("/Contents/a.mp3", &rekordbox.Analysis{Beats: grid, Cues: cues, Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: bands}}})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"/x/ANLZ0000.DAT": dat, "/x/ANLZ0000.EXT": ext, "/x/ANLZ0000.2EX": two}
	a := readTrackAnalysis("/x/ANLZ0000.DAT", func(p string) ([]byte, error) { return files[p], nil })
	for _, c := range []struct {
		tag, ext string
		n        int // bytes of the sections, 0: any
	}{{"PWV3", "EXT", 24 + 1500}, {"PWV4", "EXT", 24 + 7200}, {"PWV5", "EXT", 24 + 3000}, {"PWV6", "2EX", 20 + 3600}, {"PWV7", "2EX", 24 + 4500}, {"PWAV", "DAT", 420}, {"PQTZ", "DAT", 24 + 16}, {"PQT2", "EXT", 56 + 4}, {"PCO2", "EXT", 0}} {
		got := a.section(c.tag, c.ext)
		if len(got) < 16 || string(got[4:8]) != c.tag {
			t.Fatalf("%s of %s: %d bytes", c.tag, c.ext, len(got))
		}
		n := int(binary.LittleEndian.Uint32(got))
		if n != int(binary.BigEndian.Uint32(got[12:])) || c.n != 0 && (n != c.n || len(got) != 4+n) || !bytes.Contains(files["/x/ANLZ0000."+c.ext], got[4:4+n]) {
			t.Errorf("%s of %s: length %d of %d bytes, want the file's own %d", c.tag, c.ext, n, len(got), c.n)
		}
	}
	if got := a.section("PSSI", "EXT"); got != nil {
		t.Errorf("phrases nobody made: %d bytes", len(got))
	}
	// A stick exported for older players has the colour detail only.
	old := &trackAnalysis{sections: map[string][][]byte{}, Analysis: &rekordbox.Analysis{}}
	old.add("EXT", pmai(waveformSection(colorDetail(rekordbox.Waveform{Tag: "PWV7", EntryBytes: 3, Data: bands}))))
	if got := old.section("PWV7", "2EX"); len(got) != 4+24+4500 {
		t.Errorf("3-band detail from the colour one: %d bytes", len(got))
	}
	if n := len(old.detail()); n != 20+1500 {
		t.Errorf("blue detail from the colour one: %d bytes", n)
	}
	// The coloured cue list as rekordbox sends it to a CDJ-3000: size, hot cue, kind, place in ms, name, colour.
	list := a.cueArgsColor()
	b := list[1].data
	if b[4] == 0 { // the memory cue stands first
		b = b[binary.LittleEndian.Uint32(b):]
	}
	if list[2].n != 2 || binary.LittleEndian.Uint32(b) != uint32(0x4a+10+4+0x2c) || b[4] != 1 || b[6] != 1 || binary.LittleEndian.Uint32(b[12:]) != 510 || binary.LittleEndian.Uint16(b[0x48:]) != 10 || b[0x4a] != 'D' {
		t.Errorf("coloured cues % x", b[:0x60])
	}
	if at := 0x4e + 10; b[at+1] != 0x28 || b[at+2] != 0xe2 || b[at+3] != 0x14 || b[at] == 0 {
		t.Errorf("cue colour % x", b[at:at+4])
	}
}

func TestPlayerCoverIsSmallJPEG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	for y := range 500 {
		for x := range 1000 {
			img.SetRGBA(x, y, color.RGBA{200, 30, 60, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	for _, large := range []bool{false, true} {
		want := map[bool]int{false: 80, true: 240}[large]
		small, err := jpeg.Decode(bytes.NewReader(playerCover(b.Bytes(), large)))
		if err != nil {
			t.Fatal(err)
		}
		r, _, _, _ := small.At(10, 10).RGBA()
		if s := small.Bounds(); s.Dx() != want || s.Dy() != want/2 || r>>8 < 185 || r>>8 > 215 {
			t.Fatalf("cover %v red %d, want %d wide", s, r>>8, want)
		}
	}
	if playerCover([]byte("no picture"), false) != nil {
		t.Fatal("a cover that is none")
	}
}
