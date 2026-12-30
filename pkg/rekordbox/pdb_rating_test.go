package rekordbox

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

// shortSongsPDB is an export.pdb of n songs whose rows are short: more than sixteen fit on a page, so a page has a second group of rows.
func shortSongsPDB(n int) []byte {
	ps := testfixture.PageSize
	var pages [][]byte
	var p []byte
	off, count := 0, 0
	for i := 1; i <= n; i++ {
		row := make([]byte, 136)
		le.PutUint32(row[72:], uint32(i))
		for j := 0; j < 21; j++ {
			s := ""
			if j == 20 {
				s = fmt.Sprintf("/m/%02d.mp3", i)
			}
			le.PutUint16(row[94+2*j:], uint16(len(row)))
			row = append(row, EncodeDeviceSQLString(s)...)
		}
		if p == nil || off+len(row)+((count+16)/16)*36 > ps {
			p, off, count = make([]byte, ps), 40, 0
			pages = append(pages, p)
			le.PutUint32(p[4:], uint32(len(pages)))
			p[27] = 0x24
		}
		copy(p[off:], row)
		base := ps - (count/16)*36
		le.PutUint16(p[base-6-2*(count%16):], uint16(off-40))
		le.PutUint16(p[base-4:], le.Uint16(p[base-4:])|1<<uint(count%16))
		off += len(row)
		count++
		le.PutUint16(p[24:], uint16(count))
	}
	out := make([]byte, ps, ps*(len(pages)+1))
	le.PutUint32(out[4:], uint32(ps))
	le.PutUint32(out[8:], 1) // one table, of songs
	le.PutUint32(out[12:], uint32(len(pages)+1))
	le.PutUint32(out[36:], 1)
	le.PutUint32(out[40:], uint32(len(pages)))
	for i, p := range pages {
		if i+1 < len(pages) {
			le.PutUint32(p[12:], uint32(i+2))
		}
		out = append(out, p...)
	}
	return out
}

// rowsOfTracks finds where each track's row is in an export.pdb: its page, its number on the page and its offset in the file.
func rowsOfTracks(raw []byte) map[uint32][3]int {
	ps := int(le.Uint32(raw[4:]))
	out := map[uint32][3]int{}
	for n := 1; n < len(raw)/ps; n++ {
		p := raw[n*ps : (n+1)*ps]
		if le.Uint32(p[8:]) != 0 || p[27]&0x40 != 0 || int(le.Uint32(p[4:])) != n {
			continue
		}
		for i := 0; i < int(le.Uint32(p[24:])&0x1fff); i++ {
			base := ps - (i/16)*36
			if le.Uint16(p[base-4:])&(1<<uint(i%16)) != 0 {
				off := n*ps + 40 + int(le.Uint16(p[base-6-2*(i%16):]))
				out[le.Uint32(raw[off+72:])] = [3]int{n, i, off}
			}
		}
	}
	return out
}

// Stars given on the unit go back into export.pdb (discussion 567) as rekordbox edits a row: the rating's byte, the page's and the file's
// edit numbers and the page's notes of the rows that were touched. Every other byte stays.
func TestSetPDBRatings_567(t *testing.T) {
	const songs = 60
	raw := shortSongsPDB(songs)
	le.PutUint32(raw[20:], 424) // the number the next edit takes
	ps := testfixture.PageSize
	rows := rowsOfTracks(raw)
	if len(rows) != songs {
		t.Fatalf("the fixture has %d rows of %d", len(rows), songs)
	}
	want := map[uint32]int{2: 5, 3: 1, 19: 4, 57: 3}
	if rows[2][0] != rows[19][0] || rows[19][1] < 16 || rows[57][0] == rows[2][0] {
		t.Fatalf("this test needs a second group of rows and a second page: %v %v %v", rows[2], rows[19], rows[57])
	}
	given := bytes.Clone(raw)
	out, changed, err := SetPDBRatings(raw, want)
	if err != nil || !changed {
		t.Fatalf("set: %v %v", changed, err)
	}
	if !bytes.Equal(raw, given) {
		t.Fatal("the bytes that were given are not the caller's any more")
	}

	expect := bytes.Clone(given)
	pages := map[int][]int{}
	for id, n := range want {
		at := rows[id]
		expect[at[2]+89] = byte(n)
		pages[at[0]] = append(pages[at[0]], at[1])
	}
	for n, touched := range pages {
		p := expect[n*ps : (n+1)*ps]
		first := touched[0]
		var bits [8]uint16
		for _, i := range touched {
			first = min(first, i)
			bits[i/16] |= 1 << uint(i%16)
		}
		le.PutUint32(p[16:], 424)
		le.PutUint16(p[32:], uint16(len(touched)))
		le.PutUint16(p[34:], uint16(first))
		for g := 0; g*16 < int(le.Uint32(p[24:])&0x1fff); g++ {
			le.PutUint16(p[ps-g*36-2:], bits[g])
		}
	}
	le.PutUint32(expect[20:], 425)
	if !bytes.Equal(out, expect) {
		for i := range out {
			if out[i] != expect[i] {
				t.Fatalf("byte %d (page %d, at %d) is %#x, want %#x", i, i/ps, i%ps, out[i], expect[i])
			}
		}
		t.Fatalf("length %d, want %d", len(out), len(expect))
	}

	lib, err := ParsePDB(bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range lib.Tracks {
		if tr.Rating != want[tr.ID] {
			t.Errorf("track %d reads %d stars, want %d", tr.ID, tr.Rating, want[tr.ID])
		}
	}

	// The same stars again: nothing to do, and no new edit number. Taking them away is an edit again.
	same, changed, err := SetPDBRatings(out, want)
	if err != nil || changed || !bytes.Equal(same, out) {
		t.Fatalf("the same stars again: changed %v, %v", changed, err)
	}
	gone, changed, err := SetPDBRatings(out, map[uint32]int{2: 0})
	if err != nil || !changed || gone[rows[2][2]+89] != 0 || le.Uint32(gone[20:]) != 426 || le.Uint32(gone[rows[2][0]*ps+16:]) != 425 {
		t.Fatalf("taking the stars away: changed %v, %v", changed, err)
	}
	if page := gone[rows[2][0]*ps : (rows[2][0]+1)*ps]; le.Uint16(page[32:]) != 1 || le.Uint16(page[ps-2:]) != 1<<uint(rows[2][1]) || le.Uint16(page[ps-38:]) != 0 {
		t.Error("the page still notes the rows of the edit before")
	}

	for name, bad := range map[string]map[uint32]int{"a track the file does not have": {999: 1}, "six stars": {2: 6}} {
		if _, _, err := SetPDBRatings(raw, bad); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, _, err := SetPDBRatings(raw[:len(raw)-1], want); err == nil {
		t.Error("a cut file: no error")
	}
}
