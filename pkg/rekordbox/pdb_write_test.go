package rekordbox

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

func TestRewritePDBMetadataRetainsUnknownRowsAndVariableStrings(t *testing.T) {
	raw := testfixture.PDB()
	updated, err := RewritePDBMetadata(raw, map[uint32]Metadata{
		1: {
			Genre:   "House",
			Comment: strings.Repeat("备注", 100),
			Label:   strings.Repeat("Label-", 40),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	lib, err := ParsePDB(bytes.NewReader(updated), int64(len(updated)))
	if err != nil {
		t.Fatal(err)
	}
	var found *Track
	for i := range lib.Tracks {
		if lib.Tracks[i].ID == 1 {
			found = &lib.Tracks[i]
			break
		}
	}
	if found == nil {
		t.Fatal("updated track is missing")
	}
	if found.Genre != "House" || found.Label != strings.Repeat("Label-", 40) || found.Comment != strings.Repeat("备注", 100) {
		t.Fatalf("metadata = %+v", *found)
	}
	if !bytes.Contains(updated, []byte("opaque column definition")) {
		t.Fatal("unknown type-16 row was not retained")
	}
	if len(updated) <= len(raw) {
		t.Fatalf("variable strings did not expand export: before=%d after=%d", len(raw), len(updated))
	}
}

// exportOfSongs is an export.pdb as rekordbox 7 writes it: twenty tables, each with its index page and a page set aside for its next rows, some of
// those behind the end of the file. (Its layout, not its code, comes from a real export.)
func exportOfSongs(songs int, comment func(i int) string) []byte {
	const ps = 4096
	pages := [][]byte{make([]byte, ps)}
	header := pages[0]
	le.PutUint32(header[4:], ps)
	le.PutUint32(header[8:], 20)
	le.PutUint32(header[16:], 5)
	le.PutUint32(header[20:], 424)
	rows := make([][][]byte, 20)
	for i := 1; i <= songs; i++ {
		row := make([]byte, 136)
		le.PutUint16(row, 0x24)
		le.PutUint32(row[4:], 0xc0700)
		le.PutUint32(row[56:], uint32(12000+i))
		le.PutUint32(row[60:], uint32(1+i%3)) // genre
		le.PutUint32(row[68:], 1)
		le.PutUint32(row[72:], uint32(i))
		row[89] = byte(i % 6)
		for s := range 21 {
			text := ""
			switch s {
			case 10:
				text = "2026-12-01"
			case 14:
				text = fmt.Sprintf("/PIONEER/USBANLZ/P016/%08X/ANLZ0000.DAT", i)
			case 16:
				text = comment(i)
			case 17:
				text = fmt.Sprintf("Song %d", i)
				if i%4 == 0 {
					text = fmt.Sprintf("Líed %d", i)
				}
			case 20:
				text = fmt.Sprintf("/Contents/Artist/Song %d.mp3", i)
			}
			b := EncodeDeviceSQLString(text)
			if b[0]&1 == 0 {
				row = append(row, make([]byte, (4-len(row)%4)%4)...)
			}
			le.PutUint16(row[94+2*s:], uint16(len(row)))
			row = append(row, b...)
		}
		rows[0] = append(rows[0], append(row, make([]byte, 44+(4-len(row)%4)%4)...))
	}
	name := func(id uint32, s string) []byte {
		b := append(le.AppendUint32(nil, id), EncodeDeviceSQLString(s)...)
		return append(b, make([]byte, (4-len(b)%4)%4)...)
	}
	rows[1] = [][]byte{name(1, "House"), name(2, "Techno"), name(3, "Disco")}
	artist := append([]byte{0x60, 0, 0, 0, 1, 0, 0, 0, 3, 10}, EncodeDeviceSQLString("Artist")...)
	rows[2] = [][]byte{append(artist, make([]byte, (4-len(artist)%4)%4)...)}
	rows[4] = [][]byte{name(1, "A Label")}
	rows[16] = [][]byte{[]byte("opaque column definition")}
	last := make([]uint32, 20)
	for typ := range rows {
		index := make([]byte, ps)
		n := uint32(len(pages))
		pages = append(pages, index)
		le.PutUint32(index[4:], n)
		le.PutUint32(index[8:], uint32(typ))
		le.PutUint32(index[16:], 1)
		index[27] = 0x64
		copy(index[32:], []byte{0xff, 0x1f, 0xff, 0x1f, 0xec, 0x03})
		le.PutUint32(index[40:], n)
		le.PutUint32(index[44:], 0x03ffffff)
		le.PutUint32(index[48:], 0x03ffffff)
		le.PutUint16(index[58:], 0x1fff)
		for at := 60; at < ps-20; at += 4 {
			le.PutUint32(index[at:], 0x1ffffff8)
		}
		before, p, used := index, []byte(nil), 0
		for _, row := range rows[typ] {
			count := 0
			if p != nil {
				count = int(le.Uint32(p[24:]) & 0x1fff)
			}
			if free := ps - 40 - used - (count+16)/16*36; p == nil || len(row) > free {
				p, used, count = make([]byte, ps), 0, 0
				n = uint32(len(pages))
				pages = append(pages, p)
				le.PutUint32(p[4:], n)
				le.PutUint32(p[8:], uint32(typ))
				le.PutUint32(p[16:], 7)
				p[27] = 0x24
				le.PutUint32(before[12:], n)
				if before[27] == 0x64 {
					le.PutUint32(before[44:], n)
				}
				before = p
			}
			if typ == 0 {
				le.PutUint16(row[2:], uint16(count*0x20))
			}
			copy(p[40+used:], row)
			base := ps - count/16*36
			le.PutUint16(p[base-6-2*(count%16):], uint16(used))
			le.PutUint16(p[base-4:], le.Uint16(p[base-4:])|1<<(count%16))
			used, count = used+len(row), count+1
			le.PutUint32(p[24:], 0x24<<24|uint32(count)<<13|uint32(count))
			index := count/16*36 + min(count%16, 1)*4 + count%16*2
			le.PutUint16(p[28:], uint16(ps-40-used-index))
			le.PutUint16(p[30:], uint16(used))
		}
		last[typ] = n
		if typ < 16 && typ != 1 { // set aside in the file
			le.PutUint32(before[12:], uint32(len(pages)))
			pages = append(pages, make([]byte, ps))
		}
	}
	unused := uint32(len(pages))
	for typ := range rows {
		n := last[typ]
		if le.Uint32(pages[n][12:]) == 0 { // set aside behind the end
			le.PutUint32(pages[n][12:], unused)
			unused++
		}
		h := header[28+16*typ:]
		le.PutUint32(h, uint32(typ))
		le.PutUint32(h[4:], le.Uint32(pages[n][12:]))
		le.PutUint32(h[12:], n)
	}
	first := uint32(1)
	for typ := range rows {
		for le.Uint32(pages[first][8:]) != uint32(typ) || pages[first][27] != 0x64 {
			first++
		}
		le.PutUint32(header[28+16*typ+8:], first)
	}
	le.PutUint32(header[12:], unused)
	return bytes.Join(pages, nil)
}

// checkPDBBooks looks at everything in an export.pdb that a player relies on when it writes into the file itself. odd: rows and strings may begin
// anywhere, and a row may have the number it had in another page, as 5.4.0.5 left them. The songs' own bytes are not changed to put a file right:
// they are what the next insertion knows a song by, and a CDJ reads them.
func checkPDBBooks(t *testing.T, what string, raw []byte, odd ...bool) {
	t.Helper()
	ps, pages, unused := int(le.Uint32(raw[4:])), uint32(len(raw)/int(le.Uint32(raw[4:]))), le.Uint32(raw[12:])
	bad := func(format string, a ...any) { t.Helper(); t.Fatalf(what+": "+format, a...) }
	page := func(n uint32) []byte { return raw[int(n)*ps : int(n+1)*ps] }
	held, aside := map[uint32]uint32{}, map[uint32]uint32{}
	if unused < pages {
		bad("the next unused page %d is one of the file's %d", unused, pages)
	}
	for i := range int(le.Uint32(raw[8:])) {
		h := raw[28+16*i:]
		typ, empty, last := le.Uint32(h), le.Uint32(h[4:]), le.Uint32(h[12:])
		if o, taken := aside[empty]; taken || empty == 0 || empty >= unused {
			bad("table %d: page %d is set aside (next unused %d, also for table %d)", typ, empty, unused, o)
		}
		aside[empty] = typ
		index := page(le.Uint32(h[8:]))
		listed := map[uint32]bool{}
		if index[27] != 0x64 || le.Uint16(index[36:]) != 0x3ec || le.Uint32(index[40:]) != le.Uint32(index[4:]) {
			bad("table %d: its index page has the head % x", typ, index[24:48])
		}
		num := 0
		for e := range int(le.Uint16(index[38:])) {
			if v := le.Uint32(index[60+4*e:]); v != 0x1ffffff8 {
				listed[v>>3] = true
				num++
			} else if le.Uint16(index[58:]) == 0x1fff {
				bad("table %d: entry %d of its index page is empty and nobody says so", typ, e)
			}
		}
		if num != int(le.Uint16(index[56:])) || len(listed) != num {
			bad("table %d: %d entries in its index page, it says %d", typ, num, le.Uint16(index[56:]))
		}
		for n, k := le.Uint32(h[8:]), 0; ; k++ {
			p := page(n)
			if _, twice := held[n]; twice || le.Uint32(p[4:]) != n || le.Uint32(p[8:]) != typ {
				bad("table %d: page %d has the head % x", typ, n, p[:28])
			}
			held[n] = typ
			if k == 1 && le.Uint32(index[44:]) != n {
				bad("table %d: the index page says that its rows begin in page %d, not %d", typ, le.Uint32(index[44:]), n)
			}
			if k > 0 {
				v := le.Uint32(p[24:]) & 0xffffff
				count, rows, live := int(v&0x1fff), int(v>>13), 0
				used, free, end := int(le.Uint16(p[30:])), int(le.Uint16(p[28:])), 0
				var begins []int
				for r := range (count + 15) / 16 * 16 {
					base := ps - r/16*36
					if le.Uint16(p[base-4:])&(1<<(r%16)) == 0 {
						continue
					}
					if live++; r >= count {
						bad("page %d: row %d of %d", n, r, count)
					}
					off := int(le.Uint16(p[base-6-2*(r%16):]))
					begins = append(begins, off)
					if off%4 != 0 && len(odd) == 0 {
						bad("page %d: row %d begins at %d", n, r, off)
					}
					if end = max(end, off); typ == 0 {
						row := p[40+off:]
						if le.Uint16(row[2:]) != uint16(r*0x20) && len(odd) == 0 {
							bad("page %d: row %d says it is number %d", n, r, le.Uint16(row[2:])/0x20)
						}
						for s := range 21 {
							at := int(le.Uint16(row[94+2*s:]))
							if m, err := pdbStringLength(row, at); err != nil || row[at]&1 == 0 && at%4 != 0 && len(odd) == 0 {
								bad("page %d: row %d: string %d at %d, %d bytes, %v", n, r, s, at, m, err)
							} else {
								end = max(end, off+at+m)
							}
						}
					}
				}
				slices.Sort(begins)
				if len(slices.Compact(begins)) != live {
					bad("page %d: two rows at one place: %v", n, begins)
				}
				size := count/16*36 + min(count%16, 1)*4 + count%16*2
				if rows != live || used+free+40+size != ps || end > used {
					bad("page %d: %d rows, it says %d; used %d (rows end at %d) and free %d of %d", n, live, rows, used, end, free, ps-40-size)
				}
				if gone := live != count; gone != (p[27] == 0x34) || gone != listed[n] {
					bad("page %d: %d of %d rows are gone, kind %#x, listed %v", n, count-live, count, p[27], listed[n])
				}
			}
			if n == last {
				if le.Uint32(p[12:]) != empty {
					bad("table %d: after its last page comes %d, set aside is %d", typ, le.Uint32(p[12:]), empty)
				}
				break
			}
			n = le.Uint32(p[12:])
		}
	}
	for n, typ := range aside {
		if o, taken := held[n]; taken {
			bad("page %d is set aside for table %d and holds rows of table %d", n, typ, o)
		}
		if n < pages && slices.ContainsFunc(page(n), func(b byte) bool { return b != 0 }) {
			bad("page %d is set aside for table %d and is not empty", n, typ)
		}
	}
}

func songsOfPDB(t *testing.T, raw []byte) map[uint32]Track {
	t.Helper()
	lib, err := ParsePDB(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[uint32]Track{}
	for _, tr := range lib.Tracks {
		out[tr.ID] = tr
	}
	return out
}

func otherPages(a, b []byte) (out []int) {
	for n := range len(b) / 4096 {
		if (n+1)*4096 > len(a) || !bytes.Equal(a[n*4096:(n+1)*4096], b[n*4096:(n+1)*4096]) {
			out = append(out, n)
		}
	}
	return out
}

func metadataOf(t Track) Metadata {
	return Metadata{Genre: t.Genre, Label: t.Label, Comment: t.Comment}
}

// A comment, a genre or a label set on the unit goes into export.pdb as rekordbox itself writes it: into the song's row. Until 5.4.0.5 the
// whole file was laid out anew. The songs read well afterwards, but the page heads counted other rows, and the pages set aside for the
// tables' next rows were other tables' pages: a CDJ that wrote its history onto the stick wrote over labels, keys or playlists.
func TestRewritePDBMetadataLeavesTheFileInOrder(t *testing.T) {
	raw := exportOfSongs(75, func(i int) string { return strings.Repeat("c", i%7) })
	checkPDBBooks(t, "the export itself", raw)
	was := songsOfPDB(t, raw)
	rows := rowsOfTracks(raw)
	onPage := map[int][]uint32{}
	for id, at := range rows {
		onPage[at[0]] = append(onPage[at[0]], id)
	}
	edit := func(name string, in []byte, up map[uint32]Metadata) []byte {
		t.Helper()
		given := bytes.Clone(in)
		out, err := RewritePDBMetadata(in, up)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(given, in) {
			t.Fatalf("%s: the bytes that were given are not the caller's any more", name)
		}
		checkPDBBooks(t, name, out)
		before, after := songsOfPDB(t, in), songsOfPDB(t, out)
		if len(after) != len(before) {
			t.Fatalf("%s: %d songs, before %d", name, len(after), len(before))
		}
		for id, tr := range after {
			if m, ok := up[id]; ok {
				if metadataOf(tr) != m || tr.Path != before[id].Path || tr.Title != before[id].Title || tr.Rating != before[id].Rating || tr.AnalysisPath != before[id].AnalysisPath {
					t.Fatalf("%s: song %d is %+v", name, id, tr)
				}
			} else if tr.RecordHash != before[id].RecordHash {
				t.Fatalf("%s: song %d is not what it was: %+v", name, id, tr)
			}
		}
		if same, err := RewritePDBMetadata(out, up); err != nil || !bytes.Equal(same, out) {
			t.Fatalf("%s: the same once more changes the file (%v)", name, err)
		}
		return out
	}

	const id = 30
	m := metadataOf(was[id])
	m.Comment += "x"
	out := edit("one letter more", raw, map[uint32]Metadata{id: m})
	if got := otherPages(raw, out); len(out) != len(raw) || !slices.Equal(got, []int{0, rows[id][0]}) {
		t.Errorf("one letter more changes the pages %v of a file of %d pages; the song is in page %d", got, len(out)/4096, rows[id][0])
	}
	if le.Uint32(out[20:]) != 425 || le.Uint32(out[rows[id][0]*4096+16:]) != 424 {
		t.Errorf("the edit has the number %d in its page, the next one gets %d", le.Uint32(out[rows[id][0]*4096+16:]), le.Uint32(out[20:]))
	}

	// More than its place has: into the free rest of its page, or, when that is full, to the end of the table.
	in := map[uint32]Metadata{}
	for _, ids := range onPage {
		slices.Sort(ids)
		m := metadataOf(was[ids[1]])
		m.Comment = strings.Repeat("long ", 60)
		in[ids[1]] = m
	}
	out = edit("a long comment in each page", raw, in)
	moved := 0
	for id := range in {
		if rowsOfTracks(out)[id][0] != rows[id][0] {
			moved++
		}
	}
	if moved < 5 {
		t.Errorf("%d of %d songs have moved to another page: this test needs full pages", moved, len(in))
	}
	for n := range 3 { // and the same songs again and again
		for id, m := range in {
			m.Comment = strings.Repeat("Über ", 60+50*n)
			in[id] = m
		}
		out = edit(fmt.Sprintf("longer still, %d", n), out, in)
	}

	out = edit("new names", raw, map[uint32]Metadata{3: {Genre: "Néw", Label: "Fresh"}, 4: {Genre: "Néw"}, 5: {Genre: "Disco", Label: "A Label", Comment: "c"}})
	if got := otherPages(raw, out); len(got) > 6 {
		t.Errorf("two new names and three songs change the pages %v", got)
	}

	// Stars and tags of one round, and tags after stars.
	out, changed, err := SetPDBRatings(out, map[uint32]int{3: 5, 60: 1})
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	checkPDBBooks(t, "stars after it", out)
	edit("tags after stars", out, map[uint32]Metadata{3: {Genre: "House", Comment: strings.Repeat("z", 200)}})

	if nothing, err := RewritePDBMetadata(raw, map[uint32]Metadata{1: metadataOf(was[1]), 999: {Comment: "nobody"}}); err != nil || !bytes.Equal(nothing, raw) {
		t.Errorf("nothing to change, and the file is another one (%v)", err)
	}
}

// Hundreds of edits in one file: after each of them it is in order and says what was asked for, and it does not grow without need.
func TestRewritePDBMetadataManyTimes(t *testing.T) {
	r := rand.New(rand.NewPCG(179, 610))
	raw := exportOfSongs(120, func(i int) string { return strings.Repeat("ab", r.IntN(30)) })
	want := map[uint32]Metadata{}
	hashes := map[uint32]string{}
	for id, tr := range songsOfPDB(t, raw) {
		want[id], hashes[id] = metadataOf(tr), tr.RecordHash
	}
	words := []string{"", "x", "Ü", "peak time", "Ваши", "warm up ", "备注"}
	names := []string{"", "House", "Techno", "Disco", "Trance", "Ambient", "Dub", "Ítalo"}
	pages := len(raw) / 4096
	for round := range 400 {
		up := map[uint32]Metadata{}
		for range 1 + r.IntN(3) {
			id := uint32(1 + r.IntN(120))
			m := want[id]
			switch r.IntN(4) {
			case 0:
				m.Genre = names[r.IntN(len(names))]
			case 1:
				m.Label = names[r.IntN(len(names))]
			default:
				m.Comment = strings.Repeat(words[r.IntN(len(words))], r.IntN(60))
			}
			up[id], want[id] = m, m
			delete(hashes, id)
		}
		out, err := RewritePDBMetadata(raw, up)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		raw = out
		if round%10 != 0 && round < 390 {
			continue
		}
		checkPDBBooks(t, fmt.Sprintf("round %d", round), raw)
		for id, tr := range songsOfPDB(t, raw) {
			if metadataOf(tr) != want[id] {
				t.Fatalf("round %d: song %d has %+v, want %+v", round, id, metadataOf(tr), want[id])
			}
			if h, ok := hashes[id]; ok && h != tr.RecordHash {
				t.Fatalf("round %d: song %d was not touched and is not what it was", round, id)
			}
		}
	}
	if grown := len(raw)/4096 - pages; grown > 60 {
		t.Errorf("the file has %d pages more after 400 edits", grown)
	}
}

// The only song of a page: the free rest of the page counted as the song's own, and one letter more did not fit into a page any more.
func TestRewritePDBMetadataOfTheOnlySongOfAPage(t *testing.T) {
	raw := exportOfSongs(1, func(int) string { return "" })
	out, err := RewritePDBMetadata(raw, map[uint32]Metadata{1: {Genre: "Techno", Comment: strings.Repeat("a", 500)}})
	if err != nil {
		t.Fatal(err)
	}
	checkPDBBooks(t, "the only song", out)
	if got := songsOfPDB(t, out)[1]; got.Comment != strings.Repeat("a", 500) || got.Genre != "Techno" || len(out) != len(raw) {
		t.Errorf("%d bytes, before %d: %+v", len(out), len(raw), got)
	}
	if _, err := RewritePDBMetadata(raw, map[uint32]Metadata{1: {Comment: strings.Repeat("a", 5000)}}); err == nil {
		t.Error("a comment larger than a page: no error")
	}
}

// A file that 5.4.0.5 r10 has written on the unit is put right with the next edit, and by the round that only writes stars.
func TestRewritePDBMetadataPutsAnOldRewriteRight(t *testing.T) {
	z, err := os.Open("testdata/export_rewritten_by_5405r10.pdb.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	g, err := gzip.NewReader(z)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(g)
	if err != nil {
		t.Fatal(err)
	}
	was := songsOfPDB(t, raw)
	if len(was) != 75 || le.Uint32(raw[12:]) != uint32(len(raw)/4096) {
		t.Fatalf("%d songs, next unused page %d of %d", len(was), le.Uint32(raw[12:]), len(raw)/4096)
	}
	for name, up := range map[string]map[uint32]Metadata{"stars alone": nil, "a comment": {9: {Genre: was[9].Genre, Label: was[9].Label, Comment: strings.Repeat("new ", 40)}}} {
		out, err := RewritePDBMetadata(raw, up)
		if err != nil {
			t.Fatal(name, err)
		}
		checkPDBBooks(t, name, out, true)
		for id, tr := range songsOfPDB(t, out) {
			if m, ok := up[id]; ok && metadataOf(tr) != m || !ok && tr.RecordHash != was[id].RecordHash {
				t.Errorf("%s: song %d is %+v", name, id, tr)
			}
		}
		if again, err := RewritePDBMetadata(out, up); err != nil || !bytes.Equal(again, out) {
			t.Errorf("%s: put right a second time (%v)", name, err)
		}
	}
}

// Strings that share a place, as other programs write them: the one comment changes, not every empty string.
func TestRewritePDBMetadataWithSharedStrings(t *testing.T) {
	row := make([]byte, 136)
	le.PutUint32(row[72:], 7)
	for s := range 21 {
		le.PutUint16(row[94+2*s:], 136)
	}
	le.PutUint16(row[94+2*20:], 137)
	row = append(append(row, EncodeDeviceSQLString("")...), EncodeDeviceSQLString("/m/7.mp3")...)
	for _, comment := range []string{"short", strings.Repeat("Ä", 70), ""} {
		out, err := pdbTrackWithComment(append(bytes.Clone(row), 0, 0, 0), comment)
		if err != nil {
			t.Fatal(err)
		}
		for s := range 21 {
			want := ""
			if s == 16 {
				want = comment
			} else if s == 20 {
				want = "/m/7.mp3"
			}
			if got, err := readDeviceSQLString(out, int(le.Uint16(out[94+2*s:]))); err != nil || got != want {
				t.Errorf("comment %q: string %d is %q, %v", comment, s, got, err)
			}
		}
	}
}
