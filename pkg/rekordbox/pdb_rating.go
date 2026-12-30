package rekordbox

import (
	"fmt"
)

// The fields of export.pdb that an edit of a row in place touches (the format as Deep Symmetry describes it, and as
// rekordbox's own exports show it). The file's header holds the number the next edit takes; a page holds the number of the
// edit that changed it last, how many of its rows that edit touched and the first of them, and each group of sixteen row
// offsets a bit for each touched row.
const (
	pdbHeaderSequence = 20 // in the file's header
	pdbPageSequence   = 16 // in a page's header
	pdbPageTouched    = 32
	pdbPageTouchedAt  = 34
	pdbRowRating      = 89 // in a track row
)

// SetPDBRatings gives tracks of an export.pdb their number of stars, 0 to 5, the way rekordbox edits a row: the rating's
// byte in the row, the page's and the header's edit numbers and the page's notes of which rows the edit touched. No row,
// string or page moves, so whatever else points into the file (exportExt.pdb) stays good, and every other byte is as it
// was. changed is false, and out is raw itself, when every track has its stars already.
func SetPDBRatings(raw []byte, stars map[uint32]int) (out []byte, changed bool, err error) {
	if len(stars) == 0 {
		return raw, false, nil
	}
	for id, n := range stars {
		if n < 0 || n > 5 {
			return nil, false, fmt.Errorf("pdb: track %d: %d stars", id, n)
		}
	}
	if len(raw) < 28 {
		return nil, false, fmt.Errorf("pdb header: EOF")
	}
	ps, nt := int(le.Uint32(raw[4:])), int(le.Uint32(raw[8:]))
	if ps < 512 || ps > 65536 || len(raw)%ps != 0 || nt < 0 || nt > (ps-28)/16 {
		return nil, false, fmt.Errorf("pdb: invalid page size/table count")
	}
	out = append([]byte(nil), raw...)
	sequence := le.Uint32(raw[pdbHeaderSequence:])
	found := make(map[uint32]bool, len(stars))
	for ti := 0; ti < nt; ti++ {
		table := raw[28+ti*16:]
		if le.Uint32(table) != 0 { // the track table
			continue
		}
		first, last := le.Uint32(table[8:]), le.Uint32(table[12:])
		seen := map[uint32]bool{}
		for n := first; n != 0; {
			if seen[n] || int64(n) >= int64(len(raw)/ps) {
				return nil, false, fmt.Errorf("pdb: invalid/cyclic page %d", n)
			}
			seen[n] = true
			page := out[int(n)*ps : int(n+1)*ps]
			if le.Uint32(page[4:]) != n || le.Uint32(page[8:]) != 0 {
				return nil, false, fmt.Errorf("pdb: page %d type/index mismatch", n)
			}
			if page[27]&0x40 == 0 {
				touched, err := setPageRatings(page, stars, found)
				if err != nil {
					return nil, false, fmt.Errorf("pdb: page %d: %w", n, err)
				}
				if len(touched) > 0 {
					changed = true
					notePageEdit(page, sequence, touched)
				}
			}
			if n == last {
				break
			}
			if n = le.Uint32(page[12:]); n == 0 {
				return nil, false, fmt.Errorf("pdb: page chain ends before last page")
			}
		}
	}
	for id := range stars {
		if !found[id] {
			return nil, false, fmt.Errorf("pdb: track %d is not in the file", id)
		}
	}
	if !changed {
		return raw, false, nil
	}
	le.PutUint32(out[pdbHeaderSequence:], sequence+1)
	return out, true, nil
}

// setPageRatings sets the rating of the page's wanted rows and returns the numbers of the rows it changed.
func setPageRatings(page []byte, stars map[uint32]int, found map[uint32]bool) (touched []int, err error) {
	ps := len(page)
	count := int(le.Uint32(page[24:]) & 0x1fff)
	indexBytes := (count / 16) * 36
	if rem := count % 16; rem != 0 {
		indexBytes += 4 + 2*rem
	}
	heapEnd := ps - indexBytes
	if heapEnd < 40 {
		return nil, fmt.Errorf("row index overlaps header")
	}
	for i := 0; i < count; i++ {
		base := ps - (i/16)*36
		if le.Uint16(page[base-4:])&(1<<uint(i%16)) == 0 { // a row that was taken out
			continue
		}
		off := 40 + int(le.Uint16(page[base-6-2*(i%16):]))
		if off < 40 || off+136 > heapEnd {
			return nil, fmt.Errorf("row outside heap")
		}
		id := le.Uint32(page[off+72:])
		n, ok := stars[id]
		if !ok || id == 0 {
			continue
		}
		found[id] = true
		if int(page[off+pdbRowRating]) == n {
			continue
		}
		page[off+pdbRowRating] = byte(n)
		touched = append(touched, i)
	}
	return touched, nil
}

// notePageEdit writes into the page's header and row groups that edit number sequence changed the rows touched.
func notePageEdit(page []byte, sequence uint32, touched []int) {
	ps := len(page)
	count := int(le.Uint32(page[24:]) & 0x1fff)
	le.PutUint32(page[pdbPageSequence:], sequence)
	le.PutUint16(page[pdbPageTouched:], uint16(len(touched)))
	le.PutUint16(page[pdbPageTouchedAt:], uint16(touched[0]))
	for g := 0; g*16 < count; g++ {
		var bits uint16
		for _, i := range touched {
			if i/16 == g {
				bits |= 1 << uint(i%16)
			}
		}
		// Every group, also the last one with fewer rows, has these bits in its last two bytes.
		le.PutUint16(page[ps-g*36-2:], bits)
	}
}
