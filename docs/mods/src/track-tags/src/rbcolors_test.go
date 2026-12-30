package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
)

// Test-only DeviceSQL writer, modelled on EngineX OS pkg/rekordbox/pdb_write.go
// (serializeRawPDB) and internal/testfixture/export.go (EngineX OS contributors, MIT licence).

type rbtestTrack struct {
	id     uint32
	colour uint8
	path   string
	title  string
}

// rbtestString encodes s as rekordbox does: short ASCII, long ASCII (0x40) or UTF-16LE (0x90).
func rbtestString(s string) []byte {
	le := binary.LittleEndian
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
		}
	}
	switch {
	case ascii && len(s)+1 <= 0x7f:
		return append([]byte{byte((len(s)+1)<<1 | 1)}, s...)
	case ascii:
		out := make([]byte, 4, 4+len(s))
		out[0] = 0x40
		le.PutUint16(out[1:], uint16(4+len(s)))
		return append(out, s...)
	default:
		u := utf16.Encode([]rune(s))
		out := make([]byte, 4+2*len(u))
		out[0] = 0x90
		le.PutUint16(out[1:], uint16(len(out)))
		for i, c := range u {
			le.PutUint16(out[4+2*i:], c)
		}
		return out
	}
}

func rbtestTrackRow(t rbtestTrack) []byte {
	le := binary.LittleEndian
	b := make([]byte, 136)
	le.PutUint16(b[0:], 0x24)
	le.PutUint32(b[8:], 44100)
	le.PutUint32(b[56:], 12800)
	le.PutUint32(b[72:], t.id)
	le.PutUint16(b[80:], 2024)
	le.PutUint16(b[84:], 300)
	le.PutUint16(b[86:], 0x29)
	b[88] = t.colour
	b[89] = 3 // rating, next to colour: must not be mistaken for it
	for i := 0; i < 21; i++ {
		s := ""
		switch i {
		case 14:
			s = fmt.Sprintf("/PIONEER/USBANLZ/P%03X/ANLZ%04d.DAT", t.id%4096, t.id)
		case 17:
			s = t.title
		case 19:
			s = filepath.Base(t.path)
		case 20:
			s = t.path
		}
		le.PutUint16(b[94+2*i:], uint16(len(b)))
		b = append(b, rbtestString(s)...)
	}
	return b
}

type rbtestTable struct {
	typ  uint32
	rows [][]byte
}

// rbtestPDB lays tables out as rekordbox does: page 0 file header, then per table a header
// (index) page followed by a chain of data pages. deleted marks row indexes (per table, in
// order) whose present flag is cleared.
func rbtestPDB(pageSize int, tables []rbtestTable, deleted map[int]bool) []byte {
	le := binary.LittleEndian
	pages := [][]byte{make([]byte, pageSize)}
	ranges := make([][2]uint32, len(tables))
	for ti, t := range tables {
		header := make([]byte, pageSize)
		headerNo := uint32(len(pages))
		le.PutUint32(header[4:], headerNo)
		le.PutUint32(header[8:], t.typ)
		header[27] = 0x64
		pages = append(pages, header)
		last := headerNo
		if len(t.rows) > 0 {
			var page []byte
			var pageNo uint32
			rowCount, rowOff := 0, 40
			start := func() {
				pageNo = uint32(len(pages))
				page = make([]byte, pageSize)
				le.PutUint32(page[4:], pageNo)
				le.PutUint32(page[8:], t.typ)
				page[27] = 0x24
				rowCount, rowOff = 0, 40
				pages = append(pages, page)
			}
			finish := func() {
				le.PutUint16(page[24:], uint16(rowCount))
				le.PutUint16(page[30:], uint16(rowOff-40))
			}
			start()
			le.PutUint32(header[12:], pageNo)
			for ri, row := range t.rows {
				next := rowCount + 1
				idx := (next / 16) * 36
				if rem := next % 16; rem != 0 {
					idx += 4 + 2*rem
				}
				if rowOff+len(row) > pageSize-idx {
					finish()
					le.PutUint32(page[12:], uint32(len(pages)))
					start()
				}
				copy(page[rowOff:], row)
				base := pageSize - (rowCount/16)*36
				le.PutUint16(page[base-6-2*(rowCount%16):], uint16(rowOff-40))
				if !(t.typ == 0 && deleted[ri]) {
					f := le.Uint16(page[base-4:])
					le.PutUint16(page[base-4:], f|1<<uint(rowCount%16))
				}
				rowOff += len(row)
				rowCount++
			}
			finish()
			last = pageNo
		}
		ranges[ti] = [2]uint32{headerNo, last}
	}
	h := pages[0]
	le.PutUint32(h[4:], uint32(pageSize))
	le.PutUint32(h[8:], uint32(len(tables)))
	le.PutUint32(h[12:], uint32(len(pages)))
	for i, r := range ranges {
		o := 28 + i*16
		le.PutUint32(h[o:], tables[i].typ)
		le.PutUint32(h[o+8:], r[0])
		le.PutUint32(h[o+12:], r[1])
	}
	out := make([]byte, 0, len(pages)*pageSize)
	for _, p := range pages {
		out = append(out, p...)
	}
	return out
}

// rbtestLibrary builds an export with n generated tracks plus a few special ones.
// It returns the file bytes and the expected rbColours map.
func rbtestLibrary(n int) ([]byte, map[string]uint8) {
	var tracks []rbtestTrack
	want := map[string]uint8{}
	add := func(t rbtestTrack, key string) {
		tracks = append(tracks, t)
		if t.colour != 0 {
			want[key] = t.colour
		}
	}
	add(rbtestTrack{1, 2, "/Contents/Artist/Album/File.MP3", "Red"}, "contents/artist/album/file.mp3")
	add(rbtestTrack{2, 0, "/Contents/Artist/Album/NoColour.mp3", "None"}, "")
	add(rbtestTrack{3, 6, "/Contents/Café ガポ각/Ölbum/Ünïcode Träck.flac", "Unicode"}, "contents/café ガポ각/ölbum/ünïcode träck.flac")
	long := "/Contents/" + strings.Repeat("Long Folder Name ", 10) + "/Track.wav" // > 126 bytes: long ASCII
	add(rbtestTrack{4, 8, long, "Long"}, strings.ToLower(strings.TrimPrefix(long, "/")))
	add(rbtestTrack{5, 1, "Contents\\Win\\Path.aiff", "Backslash"}, "contents/win/path.aiff")
	for i := 0; i < n; i++ {
		id := uint32(100 + i)
		c := uint8(i % 9) // includes colour 0
		p := fmt.Sprintf("/Contents/Gen %d/Album/%05d Track.mp3", i%37, i)
		add(rbtestTrack{id, c, p, fmt.Sprintf("Track %d", i)}, strings.ToLower(p[1:]))
	}
	// A deleted row: present flag cleared, must be ignored.
	deletedIdx := len(tracks)
	tracks = append(tracks, rbtestTrack{99999, 4, "/Contents/Deleted.mp3", "Deleted"})
	rows := make([][]byte, len(tracks))
	for i, t := range tracks {
		rows[i] = rbtestTrackRow(t)
	}
	artist := make([]byte, 10)
	binary.LittleEndian.PutUint16(artist, 0x60)
	binary.LittleEndian.PutUint32(artist[4:], 1)
	artist[9] = 10
	artist = append(artist, rbtestString("Artist")...)
	tables := []rbtestTable{
		{0, rows},
		{1, nil},
		{2, [][]byte{artist}},
		{6, nil}, // colors table, unused by the reader
		{16, [][]byte{[]byte("opaque column definition")}},
	}
	return rbtestPDB(4096, tables, map[int]bool{deletedIdx: true}), want
}

func rbtestWriteDrive(t *testing.T, dir string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, "PIONEER", "rekordbox", "export.pdb")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func rbtestCompare(t *testing.T, got, want map[string]uint8) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("got %d entries, want %d", len(got), len(want))
	}
	bad := 0
	for k, v := range want {
		if got[k] != v {
			if bad++; bad <= 5 {
				t.Errorf("colour[%q] = %d, want %d", k, got[k], v)
			}
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			if bad++; bad <= 5 {
				t.Errorf("unexpected key %q", k)
			}
		}
	}
}

func TestRbColoursBasic(t *testing.T) {
	data, want := rbtestLibrary(2000)
	if pages := len(data) / 4096; pages < 20 {
		t.Fatalf("fixture only %d pages; want a multi-page track table", pages)
	}
	dir := t.TempDir()
	rbtestWriteDrive(t, dir, data)
	got, err := rbColours(dir)
	if err != nil {
		t.Fatal(err)
	}
	rbtestCompare(t, got, want)
	for _, k := range []string{"contents/artist/album/nocolour.mp3", "contents/deleted.mp3"} {
		if _, ok := got[k]; ok {
			t.Errorf("%q should be omitted", k)
		}
	}
	if got["contents/café ガポ각/ölbum/ünïcode träck.flac"] != 6 {
		t.Errorf("UTF-16 path not read")
	}
	for k, v := range got {
		if strings.HasPrefix(k, "/") || strings.Contains(k, "\\") || k != strings.ToLower(k) || v < 1 || v > 8 {
			t.Errorf("bad entry %q=%d", k, v)
		}
	}
}

func TestRbColoursLarge(t *testing.T) {
	data, want := rbtestLibrary(50000)
	dir := t.TempDir()
	rbtestWriteDrive(t, dir, data)
	start := time.Now()
	got, err := rbColours(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("50k tracks, %d KiB, %d coloured, parsed in %v", len(data)>>10, len(got), time.Since(start))
	rbtestCompare(t, got, want)
}

func TestRbColoursMissing(t *testing.T) {
	dir := t.TempDir()
	got, err := rbColours(dir)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("missing export: got %v, %v", got, err)
	}
	got, err = rbColours(filepath.Join(dir, "no-such-drive"))
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("missing drive: got %v, %v", got, err)
	}
}

func TestRbColoursCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	data, _ := rbtestLibrary(10)
	p := rbtestWriteDrive(t, dir, data)
	m1, err := rbColours(dir)
	if err != nil || m1["contents/artist/album/file.mp3"] != 2 {
		t.Fatalf("first read: %v %v", m1["contents/artist/album/file.mp3"], err)
	}
	// Same size and mtime: cached map returned as is.
	m2, _ := rbColours(dir)
	if fmt.Sprintf("%p", m1) != fmt.Sprintf("%p", m2) {
		t.Errorf("expected cached map on unchanged file")
	}
	// Change only a colour byte (same size), bump mtime: must re-read.
	rows := []rbtestTable{{0, [][]byte{rbtestTrackRow(rbtestTrack{1, 7, "/Contents/Artist/Album/File.MP3", "Red"})}}}
	data2 := rbtestPDB(4096, rows, nil)
	if err := os.WriteFile(p, data2, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(p, future, future); err != nil {
		t.Fatal(err)
	}
	m3, err := rbColours(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(m3) != 1 || m3["contents/artist/album/file.mp3"] != 7 {
		t.Fatalf("after change: %v", m3)
	}
	// Deleting the export empties the result.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if m4, err := rbColours(dir); err != nil || len(m4) != 0 {
		t.Fatalf("after delete: %v %v", m4, err)
	}
}

func TestRbColoursCorrupt(t *testing.T) {
	good, _ := rbtestLibrary(500)
	le := binary.LittleEndian
	const firstData = 2 // page 0 file header, page 1 track table header, page 2 first track data page
	cases := map[string][]byte{
		"empty":           {},
		"tiny":            good[:10],
		"truncated mid":   good[:len(good)-1000],
		"truncated pages": good[:len(good)/2/4096*4096],
		"zeros":           make([]byte, 8192),
	}
	mut := func(name string, f func(b []byte)) {
		b := append([]byte(nil), good...)
		f(b)
		cases[name] = b
	}
	mut("bad page size", func(b []byte) { le.PutUint32(b[4:], 1000) })
	mut("huge table count", func(b []byte) { le.PutUint32(b[8:], 1<<30) })
	mut("cyclic chain", func(b []byte) { le.PutUint32(b[firstData*4096+12:], uint32(firstData)) })
	mut("chain past end", func(b []byte) { le.PutUint32(b[firstData*4096+12:], 1<<20) })
	mut("page index mismatch", func(b []byte) { le.PutUint32(b[firstData*4096+4:], 77) })
	mut("row count overflow", func(b []byte) { le.PutUint16(b[firstData*4096+24:], 0x1fff) })
	mut("row offset outside heap", func(b []byte) { le.PutUint16(b[firstData*4096+4096-6:], 0xfff0) })
	mut("bad path string offset", func(b []byte) {
		row := firstData*4096 + 40
		b[row+88] = 3
		le.PutUint16(b[row+94+40:], 0xffff)
	})
	mut("bad path string kind", func(b []byte) {
		row := firstData*4096 + 40
		b[row+88] = 3
		so := int(le.Uint16(b[row+94+40:]))
		b[row+so] = 0x42
	})
	mut("bad path string length", func(b []byte) {
		row := firstData*4096 + 40
		b[row+88] = 3
		so := int(le.Uint16(b[row+94+40:]))
		b[row+so] = 0x90 // long UTF-16 claiming far more bytes than the page holds
		le.PutUint16(b[row+so+1:], 0xfff0)
	})
	for name, data := range cases {
		t.Run(strings.ReplaceAll(name, " ", "_"), func(t *testing.T) {
			dir := t.TempDir()
			rbtestWriteDrive(t, dir, data)
			got, err := rbColours(dir)
			if err == nil {
				t.Fatalf("no error; got %d entries", len(got))
			}
			if got != nil {
				t.Errorf("map returned alongside error")
			}
			// Cached error is returned again without re-parsing.
			if _, err2 := rbColours(dir); err2 == nil {
				t.Errorf("second call lost the error")
			}
		})
	}
	// Random byte corruption must never panic (recover in rbReadColours would turn a panic into
	// an error, so call the parser directly to prove the bounds checks hold on their own).
	seed := uint32(12345)
	for i := 0; i < 3000; i++ {
		b := append([]byte(nil), good...)
		for j := 0; j < 1+i%20; j++ {
			seed = seed*1664525 + 1013904223
			pos := int(seed>>8) % len(b)
			seed = seed*1664525 + 1013904223
			b[pos] = byte(seed >> 24)
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic on fuzzed input %d: %v", i, r)
				}
			}()
			_, _ = rbParseColours(rbtestBytesReader(b), int64(len(b)))
		}()
	}
}

// rbtestBytesReader is a ReaderAt over a byte slice.
type rbtestBytesReader []byte

func (r rbtestBytesReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(r)) {
		return 0, fmt.Errorf("EOF")
	}
	n := copy(p, r[off:])
	if n < len(p) {
		return n, fmt.Errorf("EOF")
	}
	return n, nil
}

func TestRbColoursConcurrent(t *testing.T) {
	data, want := rbtestLibrary(3000)
	dirs := []string{t.TempDir(), t.TempDir()}
	for _, d := range dirs {
		rbtestWriteDrive(t, d, data)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m, err := rbColours(dirs[i%2])
			if err == nil && len(m) != len(want) {
				err = fmt.Errorf("got %d entries", len(m))
			}
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
