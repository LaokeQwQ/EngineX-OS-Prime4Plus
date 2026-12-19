package rekordbox

import (
	"bytes"
	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const extTestPage = 1024

// Independent synthetic page builder. nil rows represent deleted slots;
// their offsets deliberately do not point into the heap.
func extPage(bs int, n, typ, next uint32, rows ...[]byte) []byte {
	b := make([]byte, bs)
	le.PutUint32(b[4:], n)
	le.PutUint32(b[8:], typ)
	le.PutUint32(b[12:], next)
	le.PutUint16(b[24:], uint16(len(rows)))
	b[27] = 0x24
	used := 0
	for i, row := range rows {
		group := bs - 36*(i/16)
		idx := group - 6 - 2*(i%16)
		if row == nil {
			le.PutUint16(b[idx:], 0xffff)
			continue
		}
		le.PutUint16(b[idx:], uint16(used))
		le.PutUint16(b[group-4:], le.Uint16(b[group-4:])|1<<uint(i%16))
		copy(b[40+used:], row)
		used += len(row)
	}
	le.PutUint16(b[30:], uint16(used))
	return b
}
func extTestTag(id, parent, pos uint32, cat bool, name string, far bool) []byte {
	off := 32
	if far {
		off = 260
	}
	b := make([]byte, off)
	le.PutUint16(b, 0x680)
	b[29] = byte(off)
	if far {
		le.PutUint16(b, 0x684)
		le.PutUint16(b[30:], uint16(off))
	}
	le.PutUint32(b[12:], parent)
	le.PutUint32(b[16:], pos)
	le.PutUint32(b[20:], id)
	if cat {
		le.PutUint32(b[24:], 1)
	}
	return append(b, EncodeDeviceSQLString(name)...)
}
func extTestLink(track, tag uint32) []byte {
	b := make([]byte, 16)
	le.PutUint32(b[4:], track)
	le.PutUint32(b[8:], tag)
	return b
}
func extTable(h []byte, slot int, typ, first, last uint32) {
	a := h[28+16*slot:]
	le.PutUint32(a, typ)
	le.PutUint32(a[8:], first)
	le.PutUint32(a[12:], last)
}
func extFixture() []byte {
	h := make([]byte, extTestPage)
	le.PutUint32(h[4:], extTestPage)
	le.PutUint32(h[8:], 3)
	extTable(h, 0, 4, 3, 3)
	extTable(h, 1, 3, 1, 2)
	extTable(h, 2, 77, 1234567, 9999999)
	h = append(h, extPage(extTestPage, 1, 3, 2, extTestTag(2, 0, 1, true, "Vibe", false), extTestTag(90, 2, 1, false, "余韵🎵", true), nil)...)
	h = append(h, extPage(extTestPage, 2, 3, 0, extTestTag(1, 0, 0, true, "Form", false), extTestTag(35, 1, 2, false, "Bridge", false), extTestTag(34, 2, 0, false, strings.Repeat("a", 140), false))...)
	rows := make([][]byte, 14)
	rows = append(rows, extTestLink(7, 90), extTestLink(7, 34), extTestLink(9, 90), extTestLink(7, 35), extTestLink(7, 90))
	return append(h, extPage(extTestPage, 3, 4, 0, rows...)...)
}
func TestPDBExtTags(t *testing.T) {
	b := extFixture()
	path := filepath.Join(t.TempDir(), "exportExt.pdb")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	e, err := ReadPDBExtFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.TagCategories) != 2 || len(e.Tags) != 3 || !e.TagCategories[2].IsCategory || e.Tags[90].ParentID != 2 || e.Tags[90].SortOrder != 1 || e.Tags[90].IsCategory {
		t.Fatal("incorrect hierarchy", e)
	}
	if got, want := e.TrackTags[7], []uint32{35, 34, 90}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ordered tags %v want %v", got, want)
	}
	if got, want := e.TrackTagNames(7), []string{"Bridge", strings.Repeat("a", 140), "余韵🎵"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("names %v", got)
	}
	if ids := e.TracksByTag(90); !reflect.DeepEqual(ids, []uint32{7, 9}) {
		t.Fatalf("tracks %v", ids)
	}
	if len(e.TrackTagNames(12345)) != 0 || len(e.TracksByTag(12345)) != 0 {
		t.Fatal("missing references")
	}
	empty := make([]byte, extTestPage)
	le.PutUint32(empty[4:], extTestPage)
	if l, err := ParsePDBExt(bytes.NewReader(empty), int64(len(empty))); err != nil || len(l.Tags) != 0 {
		t.Fatalf("empty: %v %v", l, err)
	}
}

func TestPDBExtRejectsInvalidBounds(t *testing.T) {
	for n, mut := range map[string]func([]byte) []byte{
		"short":                    func(b []byte) []byte { return b[:20] },
		"cycle":                    func(b []byte) []byte { le.PutUint32(b[extTestPage+12:], 1); return b },
		"chain ends early":         func(b []byte) []byte { le.PutUint32(b[extTestPage+12:], 0); return b },
		"duplicate row offset":     func(b []byte) []byte { le.PutUint16(b[2*extTestPage-8:], 0); return b },
		"row beyond heap":          func(b []byte) []byte { le.PutUint16(b[2*extTestPage-6:], 0xfff0); return b },
		"next row overlaps string": func(b []byte) []byte { le.PutUint16(b[2*extTestPage-8:], 33); return b },
		"name offset into header":  func(b []byte) []byte { b[extTestPage+40+29] = 3; return b },
		"name outside used heap":   func(b []byte) []byte { le.PutUint16(b[2*extTestPage+30:], 8); return b },
		"bad table count":          func(b []byte) []byte { le.PutUint32(b[8:], 0xffffffff); return b },
		"inconsistent page":        func(b []byte) []byte { le.PutUint32(b[extTestPage+8:], 4); return b },
	} {
		t.Run(n, func(t *testing.T) {
			b := mut(extFixture())
			if l, err := ParsePDBExt(bytes.NewReader(b), int64(len(b))); err == nil || l != nil {
				t.Fatal("accepted invalid input")
			}
		})
	}
	if _, err := ParsePDBExt(bytes.NewReader(nil), 1<<32); err == nil {
		t.Fatal("oversized")
	}
}
func TestPDBTrackAndPaletteColors(t *testing.T) {
	b := testfixture.PDB()
	page := testfixture.PageSize
	n := uint32(len(b) / page)
	h := b[:page]
	nt := le.Uint32(h[8:])
	le.PutUint32(h[8:], nt+1)
	extTable(h, int(nt), 6, n, n)
	col := make([]byte, 8)
	le.PutUint16(col[5:], 7)
	col = append(col, EncodeDeviceSQLString("海 🎵")...)
	b = append(b, extPage(page, n, 6, 0, col)...)
	// Existing internal/testfixture track table begins on data page 2, first row at 40.
	b[2*page+40+88] = 7
	l, err := ParsePDB(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	if l.Tracks[0].ColorID != 7 || l.Tracks[1].ColorID != 0 || l.Colors[7] != "海 🎵" {
		t.Fatal("color metadata mismatch")
	}
	tr, ok, err := FindPDBTrack(bytes.NewReader(b), int64(len(b)), func(id uint32, _ string) bool { return id == 1 })
	if !ok || err != nil || tr.ColorID != 7 {
		t.Fatal("single track", ok, err, tr.ColorID)
	}
	t1 := l.Tracks[0]
	h1 := RecordHash(t1)
	t1.ColorID = 0
	if RecordHash(t1) != h1 {
		t.Fatal("color changed legacy fingerprint")
	}
}
func TestPDBSkipsMalformedColorRows(t *testing.T) {
	b := testfixture.PDB()
	page := testfixture.PageSize
	n := uint32(len(b) / page)
	h := b[:page]
	nt := le.Uint32(h[8:])
	le.PutUint32(h[8:], nt+1)
	extTable(h, int(nt), 6, n, n)

	shortRow := make([]byte, 8)
	le.PutUint16(shortRow[5:], 3)
	truncatedStrRow := append(make([]byte, 8), 0x40, 0x10, 0x00, 0x00) // UTF-16LE header claiming 16 bytes, truncated
	le.PutUint16(truncatedStrRow[5:], 4)
	validRow := make([]byte, 8)
	le.PutUint16(validRow[5:], 7)
	validRow = append(validRow, EncodeDeviceSQLString("Green")...)

	b = append(b, extPage(page, n, 6, 0, shortRow, truncatedStrRow, validRow)...)
	l, err := ParsePDB(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("ParsePDB failed on malformed color row: %v", err)
	}
	if len(l.Tracks) == 0 {
		t.Fatal("expected tracks to be parsed")
	}
	if _, ok := l.Colors[3]; ok {
		t.Fatal("expected short color row to be skipped")
	}
	if _, ok := l.Colors[4]; ok {
		t.Fatal("expected truncated string color row to be skipped")
	}
	if l.Colors[7] != "Green" {
		t.Fatalf("Colors[7] = %q, want Green", l.Colors[7])
	}
}
func FuzzParsePDBExt(f *testing.F) {
	f.Add(extFixture())
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		lib, err := ParsePDBExt(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			if lib != nil {
				t.Fatal("partial result")
			}
			return
		}
		for track, ids := range lib.TrackTags {
			if len(lib.TrackTagNames(track)) > len(ids) {
				t.Fatal("invalid assignment count")
			}
		}
	})
}
