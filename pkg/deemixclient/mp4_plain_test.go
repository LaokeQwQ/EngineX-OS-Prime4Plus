package deemixclient

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"strings"
	"testing"
)

func be32(v ...uint32) (b []byte) {
	for _, n := range v {
		b = binary.BigEndian.AppendUint32(b, n)
	}
	return b
}

// piecesHead is the moov of a fragmented file: 44100 packets of time a second, 1000 a second for the file, sound number 1.
func piecesHead(codec string, trex ...uint32) []byte {
	mvhd, tkhd, mdhd := make([]byte, 100), make([]byte, 84), make([]byte, 24)
	binary.BigEndian.PutUint32(mvhd[12:], 1000)
	binary.BigEndian.PutUint32(tkhd[12:], 1)
	binary.BigEndian.PutUint32(mdhd[12:], 44100)
	entry := mp4Make(codec, make([]byte, 28))
	stbl := mp4Make("stbl", mp4Make("stsd", be32(0, 1), entry), mp4Make("stts", be32(0, 0)), mp4Make("stco", be32(0, 0)))
	minf := mp4Make("minf", mp4Make("smhd", make([]byte, 8)), mp4Make("dinf", mp4Make("dref", be32(0, 0))), stbl)
	mdia := mp4Make("mdia", mp4Make("mdhd", mdhd), mp4Make("hdlr", be32(0, 0), []byte("soun"), make([]byte, 13)), minf)
	edts := mp4Make("edts", mp4Make("elst", be32(0, 1, 0, 1024, 0x10000)))
	return mp4Make("moov", mp4Make("mvhd", mvhd), mp4Make("trak", mp4Make("tkhd", tkhd), edts, mdia), mp4Make("mvex", mp4Make("trex", be32(append([]uint32{0, 1, 1}, trex...)...))))
}

func plainOf(t *testing.T, file []byte) []byte {
	t.Helper()
	p, err := NewPlainMP4(bytes.NewReader(file), int64(len(file)))
	if err != nil || p == nil {
		t.Fatalf("%v %v", p, err)
	}
	all, err := io.ReadAll(io.NewSectionReader(p, 0, 1<<30))
	if err != nil || int64(len(all)) != p.Size() {
		t.Fatalf("%d of %d bytes: %v", len(all), p.Size(), err)
	}
	return all
}

// packetsOf reads a plain file by its table alone, as a player does.
func packetsOf(t *testing.T, file []byte) (packets []string, seconds float64) {
	t.Helper()
	in := func(b []byte, path string) []byte {
		for _, kind := range strings.Split(path, "/") {
			boxes, err := mp4Boxes(bytes.NewReader(b), 0, int64(len(b)), false)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, v := range boxes {
				if v.kind == kind && !found {
					b, found = b[v.data:v.end], true
				}
			}
			if !found {
				t.Fatalf("no %s of %s", kind, path)
			}
		}
		return b
	}
	stbl := in(file, "moov/trak/mdia/minf/stbl")
	stsz, stsc, stco, stts := in(stbl, "stsz"), in(stbl, "stsc"), in(stbl, "stco"), in(stbl, "stts")
	n := 0
	for chunk := uint32(1); chunk <= mp4Uint(stco, 4); chunk++ {
		at, each := mp4Uint(stco, 4+4*int(chunk)), uint32(0)
		for i := 0; i < int(mp4Uint(stsc, 4)) && mp4Uint(stsc, 8+12*i) <= chunk; i++ {
			each = mp4Uint(stsc, 12+12*i)
		}
		for range each {
			long := mp4Uint(stsz, 12+4*n)
			packets = append(packets, string(file[at:at+long]))
			at, n = at+long, n+1
		}
	}
	if n != int(mp4Uint(stsz, 8)) {
		t.Fatalf("%d packets in the pieces, %d in the table", n, mp4Uint(stsz, 8))
	}
	total, count := 0, 0
	for i := range int(mp4Uint(stts, 4)) {
		count += int(mp4Uint(stts, 8+8*i))
		total += int(mp4Uint(stts, 8+8*i) * mp4Uint(stts, 12+8*i))
	}
	mdhd, mvhd := in(file, "moov/trak/mdia/mdhd"), in(file, "moov/mvhd")
	if count != n || int(mp4Uint(mdhd, 16)) != total || int(mp4Uint(mvhd, 16)) != total*1000/44100 {
		t.Fatalf("%d packets and %d long in the times, %d long in mdhd, %d in mvhd", count, total, mp4Uint(mdhd, 16), mp4Uint(mvhd, 16))
	}
	return packets, float64(total) / 44100
}

// The sound of a song that came in pieces is all there in the plain file, each packet at the place that the table says, whatever way the
// pieces tell of it.
func TestAPlainFileOfASongInPieces(t *testing.T) {
	ftyp := mp4Make("ftyp", []byte("iso5\x00\x00\x02\x00"))
	piece := func(flags uint32, tfhd []uint32, truns ...[]byte) []byte { // the places in truns count from the moof
		traf := [][]byte{mp4Make("tfhd", be32(append([]uint32{flags, 1}, tfhd...)...)), mp4Make("tfdt", be32(0, 0))}
		for _, r := range truns {
			traf = append(traf, mp4Make("trun", r))
		}
		return mp4Make("moof", mp4Make("mfhd", be32(0, 1)), mp4Make("traf", traf...))
	}
	file := append(append([]byte{}, ftyp...), piecesHead("mp4a", 1024, 0, 0)...)
	// 1: sizes with each packet, the rest from the head of the file; between two pieces stands what players skip.
	first := piece(0x20000, nil, be32(0x201, 3, 0, 5, 6, 7))
	binary.BigEndian.PutUint32(first[len(first)-16:], uint32(len(first)+8))
	file = append(append(file, first...), mp4Make("mdat", []byte("AAAAABBBBBBCCCCCCC"))...)
	file = append(append(file, mp4Make("styp", []byte("msdh\x00\x00\x00\x00"))...), mp4Make("sidx", make([]byte, 44))...)
	// 2: one size and one length for all, and a second row that goes on where the first ends.
	second := piece(0x20018, []uint32{1024, 4}, be32(0x1, 2, 0), be32(0, 1))
	binary.BigEndian.PutUint32(second[len(second)-20:], uint32(len(second)+8))
	file = append(append(file, second...), mp4Make("mdat", []byte("DDDDEEEEFFFF"))...)
	// 3: a place in the file, with 64 bits; a length with each packet, the last one is short.
	third := piece(0x1, []uint32{0, 0}, be32(0x305, 2, 0, 0x2000000, 1024, 3, 500, 8))
	at := uint32(len(file))
	i := bytes.Index(third, []byte("tfhd"))
	binary.BigEndian.PutUint32(third[i+4+8+4:], at)
	binary.BigEndian.PutUint32(third[len(third)-24:], uint32(len(third)+8))
	file = append(append(file, third...), mp4Make("mdat", []byte("GGGHHHHHHHH"))...)

	plain := plainOf(t, file)
	packets, seconds := packetsOf(t, plain)
	if got := strings.Join(packets, " "); got != "AAAAA BBBBBB CCCCCCC DDDD EEEE FFFF GGG HHHHHHHH" || seconds != (7*1024+500)/44100.0 {
		t.Fatalf("%q, %.3f s", got, seconds)
	}
	if string(plain[4:12]) != "ftypM4A " || bytes.Contains(plain, []byte("moof")) || bytes.Contains(plain, []byte("elst")) || bytes.Contains(plain, []byte("mvex")) {
		t.Fatalf("%q", plain)
	}
	if mdat := plain[len(plain)-41-8:]; string(mdat[4:8]) != "mdat" || mp4Uint(mdat, 0) != 49 || string(mdat[8:]) != strings.ReplaceAll(strings.Join(packets, ""), " ", "") {
		t.Fatalf("%q", mdat)
	}
	p, _ := NewPlainMP4(bytes.NewReader(file), int64(len(file)))
	for off := range len(plain) + 3 { // a player reads it in any pieces
		for _, n := range []int{1, 7, 30} {
			b := make([]byte, n)
			got, err := p.ReadAt(b, int64(off))
			want := plain[min(off, len(plain)):min(off+n, len(plain))]
			if !bytes.Equal(b[:got], want) || (err == nil) != (got == n) {
				t.Fatalf("%d from %d: %q %v, want %q", n, off, b[:got], err, want)
			}
		}
	}

	// A piece that says its place in a way that is not known here, or a place where no sound is: nobody plays wrong bytes.
	odd := func(old, new []byte, twice bool) []byte {
		b := bytes.Replace(first, old, new, 1)
		if bytes.Equal(b, first) {
			t.Fatal("nothing changed")
		}
		if twice { // a second traf
			moof, _, _ := bytes.Cut(b, []byte("traf"))
			traf := b[len(moof)-4:]
			b = append(append([]byte{}, b...), traf...)
			binary.BigEndian.PutUint32(b, uint32(len(b)))
		}
		return append(append(append(append([]byte{}, ftyp...), piecesHead("mp4a", 1024, 0, 0)...), b...), mp4Make("mdat", []byte("AAAAABBBBBBCCCCCCC"))...)
	}
	tfhd := func(flags uint32) []byte { return append([]byte("tfhd"), be32(flags, 1)...) }
	row := func(flags uint32) []byte { return append([]byte("trun"), be32(flags, 3)...) }
	place := func(n int) []byte { return be32(3, uint32(len(first)+8+n)) }
	if p, err := NewPlainMP4(bytes.NewReader(odd(tfhd(0x20000), tfhd(0), false)), 1<<20); p != nil || err == nil {
		t.Error("longer than it is:", p, err)
	}
	plainOf(t, odd(tfhd(0x20000), tfhd(0), false)) // the one piece of a moof counts from that

	for name, bad := range map[string][]byte{
		"a way that is not known":    odd(tfhd(0x20000), tfhd(0x60000), false),
		"another version":            odd(tfhd(0x20000), tfhd(0x1020000), false),
		"a row in an unknown way":    odd(row(0x201), row(0x1201), false),
		"a row of another version":   odd(row(0x201), row(0x2000201), false),
		"nobody says where it is":    odd(row(0x201), row(0x204), false),
		"a second one says nothing":  odd(tfhd(0x20000), tfhd(0), true),
		"the place is before":        odd(place(0), place(-8), false),
		"the place is behind":        odd(place(0), place(1), false),
		"the place is the next moof": odd(place(0), place(-60), false),
		"ends in the last piece":     file[:len(file)-2],
		"ends in a table":            file[:len(file)-30],
		"nothing but the head":       append(append([]byte{}, ftyp...), piecesHead("mp4a", 1024, 0, 0)...),
		"protected":                  append(append(append([]byte{}, ftyp...), piecesHead("enca", 1024, 0, 0)...), first...),
		"no sound":                   []byte("ID3 this is another kind of file"),
		"empty":                      nil,
	} {
		if p, err := NewPlainMP4(bytes.NewReader(bad), int64(len(bad))); p != nil || err == nil {
			t.Errorf("%s: %v %v", name, p, err)
		}
	}
}

// What has all its packets in one table is left as it is.
func TestAPlainFileStaysAsItIs(t *testing.T) {
	file := mp4Sound(t, []string{"ftyp", "moov", "mdat"}, false, nil)
	if p, err := NewPlainMP4(bytes.NewReader(file), int64(len(file))); p != nil || err != nil {
		t.Fatalf("%v %v", p, err)
	}
}

// Whether a file comes in pieces is known when its moov or its sound is there, and nothing is said before that.
func TestWhetherAnMP4ComesInPieces(t *testing.T) {
	pieces, err := os.ReadFile("testdata/pieces.mp4")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		file   []byte
		at     int
		pieces bool
	}{
		"in pieces":   {pieces, 28 + 736, true},
		"moov first":  {mp4Sound(t, []string{"ftyp", "moov", "mdat"}, false, nil), 0, false},
		"sound first": {mp4Sound(t, []string{"ftyp", "mdat", "moov"}, false, nil), 0, false},
	} {
		from := 0
		for n := range min(len(c.file), 4000) + 1 {
			p, known := MP4InPieces(bytes.NewReader(c.file[:n]), int64(n))
			if known && from == 0 {
				from = n
			}
			if p != (known && c.pieces) || !known && from > 0 {
				t.Fatalf("%s: with %d bytes %v %v", name, n, p, known)
			}
		}
		if from == 0 || c.at > 0 && from != c.at {
			t.Errorf("%s: known with %d bytes", name, from)
		}
	}
}

// A file that says it has a thousand million packets costs nothing.
func TestAPlainFileOfNonsense(t *testing.T) {
	file := piecesHead("mp4a", 1024, 0, 0)
	for range 4 {
		file = append(file, mp4Make("moof", mp4Make("traf", mp4Make("tfhd", be32(0x20000, 1)), mp4Make("trun", be32(0, 0xffffffff)), mp4Make("trun", be32(0, 1<<20))))...)
	}
	if n := testing.AllocsPerRun(1, func() {
		if p, err := NewPlainMP4(bytes.NewReader(file), int64(len(file))); p != nil || err == nil {
			t.Fatalf("%v %v", p, err)
		}
	}); n > 1000 {
		t.Fatalf("%.0f allocations", n)
	}
}

// A real one, twelve seconds made with a known encoder and cut into pieces of three seconds as services do: every packet of it is in the
// plain file.
func TestAPlainFileOfARealOne(t *testing.T) {
	file, err := os.ReadFile("testdata/pieces.mp4")
	if err != nil {
		t.Fatal(err)
	}
	packets, seconds := packetsOf(t, plainOf(t, file))
	at := 0
	for i, p := range packets {
		n := bytes.Index(file[at:], []byte(p))
		if n < 0 {
			t.Fatalf("packet %d is not in the file behind the one before it", i)
		}
		at += n + len(p)
	}
	if len(packets) != 518 || seconds < 12 || seconds > 12.1 {
		t.Fatalf("%d packets, %.3f s", len(packets), seconds)
	}
}
