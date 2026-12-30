package rekordbox

import (
	"bytes"
	"fmt"
	"math"
	"math/bits"
	"slices"
)

// The rest of an export.pdb's format that an edit has to keep right, as rekordbox 7's own exports show it.
const (
	pdbHeaderUnused = 12         // in the file's header: the first page number that nobody has yet
	pdbPageNext     = 12         // in a page's header; the last page of a table names the one that is set aside for it
	pdbPageCounts   = 24         // 13 bits: the row numbers of the page, 11 bits: how many of them are rows
	pdbPageKind     = 27         // 0x40: an index page, 0x10: rows have gone from it
	pdbPageFree     = 28         // bytes between the last row and the row numbers
	pdbPageUsed     = 30         // bytes of the rows
	pdbIndexMark    = 0x3ec      // of an index page, at 36
	pdbIndexNobody  = 0x03ffffff // no page
	pdbIndexNone    = 0x1fff
	pdbIndexEmpty   = pdbIndexNobody << 3 // an entry of an index page
	pdbTrackComment = 16                  // the comment among a track's strings
	pdbTrackStrings = 21
	pdbTrackSpare   = 44 // rekordbox leaves this much behind the strings of a new track row
)

// RewritePDBMetadata gives tracks of an export.pdb another genre, label and comment the way rekordbox edits its own file: a row is changed
// where it stands, one that does not fit there any more goes to the end of its table, and a table that is full goes on in the page that is set
// aside for it. No other row, string or page moves. A CDJ writes its play history into the pages set aside for that; until 5.4.0.5 the whole
// file was laid out anew here, and they were other tables' pages afterwards (No. 179 of #610). Such a file is put right on the way.
func RewritePDBMetadata(raw []byte, updates map[uint32]Metadata) ([]byte, error) {
	f, err := openPDB(raw)
	if err != nil {
		if len(updates) == 0 {
			return bytes.Clone(raw), nil
		}
		return nil, err
	}
	changed := f.mend()
	tracks := f.find(0)
	if tracks < 0 {
		updates = nil
	}
	if err := f.number(tracks, 1, 60, updates, &changed); err != nil { // the genre's number in a track row
		return nil, err
	}
	if err := f.number(tracks, 4, 40, updates, &changed); err != nil { // the label's
		return nil, err
	}
	if err := f.comments(tracks, updates, &changed); err != nil {
		return nil, err
	}
	if !changed {
		return bytes.Clone(raw), nil
	}
	f.finish()
	return f.b, nil
}

// pdbFile is an export.pdb that is being edited in memory.
type pdbFile struct {
	b        []byte
	ps       int
	sequence uint32           // the number of this edit
	chains   [][]uint32       // the pages of each table, its index page first
	held     map[uint32]bool  // all of them
	touched  map[uint32][]int // the rows that this edit has written, by page
	left     map[uint32]bool  // pages that a row has gone from
}

func openPDB(raw []byte) (*pdbFile, error) {
	if len(raw) < 28 {
		return nil, fmt.Errorf("pdb header: EOF")
	}
	ps, nt := int(le.Uint32(raw[4:])), int(le.Uint32(raw[8:]))
	if ps < 512 || ps > 65536 || len(raw)%ps != 0 || nt < 0 || nt > (ps-28)/16 {
		return nil, fmt.Errorf("pdb: invalid page size/table count")
	}
	if len(raw) < ps || nt == 0 {
		return nil, fmt.Errorf("pdb: truncated header")
	}
	f := &pdbFile{b: bytes.Clone(raw), ps: ps, sequence: le.Uint32(raw[pdbHeaderSequence:]), held: map[uint32]bool{}, touched: map[uint32][]int{}, left: map[uint32]bool{}}
	for t := range nt {
		h := f.table(t)
		typ, last := le.Uint32(h), le.Uint32(h[12:])
		var chain []uint32
		for n := le.Uint32(h[8:]); n != 0; {
			if f.held[n] || int64(n) >= int64(len(raw)/ps) {
				return nil, fmt.Errorf("pdb: invalid/cyclic page %d", n)
			}
			f.held[n] = true
			p := f.page(n)
			if le.Uint32(p[4:]) != n || le.Uint32(p[8:]) != typ {
				return nil, fmt.Errorf("pdb: page %d type/index mismatch", n)
			}
			chain = append(chain, n)
			if n == last {
				break
			}
			if n = le.Uint32(p[pdbPageNext:]); n == 0 {
				return nil, fmt.Errorf("pdb: page chain ends before last page")
			}
		}
		if len(chain) == 0 {
			return nil, fmt.Errorf("pdb: table %d has no pages", typ)
		}
		f.chains = append(f.chains, chain)
	}
	return f, nil
}

func (f *pdbFile) table(t int) []byte   { return f.b[28+16*t : 28+16*(t+1)] }
func (f *pdbFile) page(n uint32) []byte { return f.b[int(n)*f.ps : int(n+1)*f.ps] }

// find is the number of the table of this kind, -1 without one.
func (f *pdbFile) find(typ uint32) int {
	for t := range f.chains {
		if le.Uint32(f.table(t)) == typ {
			return t
		}
	}
	return -1
}

// pdbRow is a row number of a data page: where its row begins and ends in the page, with the room behind it. !live: the row is gone.
type pdbRow struct {
	off, end int
	live     bool
}

func pdbIndexBytes(count int) int {
	n := (count / 16) * 36
	if rem := count % 16; rem != 0 {
		n += 4 + 2*rem
	}
	return n
}

// pdbRows are the rows of a data page, and heap is where the next one would go. A row ends where the next one begins; its size is written nowhere.
func pdbRows(p []byte) (rows []pdbRow, heap int, err error) {
	count := int(le.Uint32(p[pdbPageCounts:]) & 0x1fff)
	index := len(p) - pdbIndexBytes(count)
	if index < 40 {
		return nil, 0, fmt.Errorf("pdb: row index overlaps header")
	}
	rows, heap = make([]pdbRow, count), 40+int(le.Uint16(p[pdbPageUsed:]))
	var begins []int
	for i := range rows {
		base := len(p) - (i/16)*36
		rows[i] = pdbRow{off: 40 + int(le.Uint16(p[base-6-2*(i%16):])), live: le.Uint16(p[base-4:])&(1<<uint(i%16)) != 0}
		if rows[i].live {
			if rows[i].off >= index {
				return nil, 0, fmt.Errorf("pdb: row outside heap")
			}
			begins = append(begins, rows[i].off)
		}
	}
	slices.Sort(begins)
	if heap > index || len(begins) > 0 && heap <= begins[len(begins)-1] {
		heap = index // some programs do not say how much of a page is used
	}
	begins = append(begins, heap)
	for i := range rows {
		if !rows[i].live {
			continue
		}
		at, _ := slices.BinarySearch(begins, rows[i].off)
		if rows[i].end = begins[at+1]; rows[i].end <= rows[i].off {
			return nil, 0, fmt.Errorf("pdb: overlapping row")
		}
	}
	return rows, heap, nil
}

// eachRow calls do for every row of the data pages of table t.
func (f *pdbFile) eachRow(t int, do func(n uint32, i int, row []byte) error) error {
	for _, n := range f.chains[t] {
		if f.page(n)[pdbPageKind]&0x40 != 0 {
			continue
		}
		rows, _, err := pdbRows(f.page(n))
		if err != nil {
			return err
		}
		for i, r := range rows {
			if r.live {
				if err := do(n, i, f.page(n)[r.off:r.end]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// number gives the tracks the number of their genre (typ 1) or label (typ 4), which gets a row of its own when the file does not know the name.
func (f *pdbFile) number(tracks int, typ uint32, field int, updates map[uint32]Metadata, changed *bool) error {
	if len(updates) == 0 {
		return nil
	}
	names, ids, most := map[uint32]string{}, map[string]uint32{}, uint32(0)
	t := f.find(typ)
	if t >= 0 {
		if err := f.eachRow(t, func(_ uint32, _ int, row []byte) error {
			if len(row) < 5 {
				return nil
			}
			id := le.Uint32(row)
			if name, err := readDeviceSQLString(row, 4); err == nil {
				names[id], ids[name] = name, id
				most = max(most, id)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	type edit struct {
		page uint32
		row  int
		name string
	}
	var edits []edit
	if err := f.eachRow(tracks, func(n uint32, i int, row []byte) error {
		if len(row) < 136 {
			return nil
		}
		m, ok := updates[le.Uint32(row[72:])]
		if !ok {
			return nil
		}
		want := m.Genre
		if typ == 4 {
			want = m.Label
		}
		if have := le.Uint32(row[field:]); want == "" && have == 0 || want != "" && have != 0 && names[have] == want {
			return nil
		}
		edits = append(edits, edit{n, i, want})
		return nil
	}); err != nil {
		return err
	}
	for _, e := range edits {
		id := ids[e.name]
		if e.name == "" {
			id = 0
		} else if id == 0 {
			encoded := EncodeDeviceSQLString(e.name)
			if len(encoded) > math.MaxUint16 {
				return fmt.Errorf("pdb: lookup string is too long")
			}
			if t < 0 {
				var err error
				if t, err = f.addTable(typ); err != nil {
					return err
				}
			}
			most++
			id = most
			if err := f.add(t, append(le.AppendUint32(nil, id), encoded...), 0); err != nil {
				return err
			}
			names[id], ids[e.name] = e.name, id
		}
		p := f.page(e.page)
		base := f.ps - (e.row/16)*36
		le.PutUint32(p[40+int(le.Uint16(p[base-6-2*(e.row%16):]))+field:], id)
		f.touch(e.page, e.row)
		*changed = true
	}
	return nil
}

// comments gives the tracks their comment.
func (f *pdbFile) comments(tracks int, updates map[uint32]Metadata, changed *bool) error {
	if len(updates) == 0 {
		return nil
	}
	type edit struct {
		page uint32
		row  int
		b    []byte
	}
	var edits []edit
	if err := f.eachRow(tracks, func(n uint32, i int, row []byte) error {
		if len(row) < 136 {
			return nil
		}
		m, ok := updates[le.Uint32(row[72:])]
		if !ok {
			return nil
		}
		if have, err := readDeviceSQLString(row, int(le.Uint16(row[94+2*pdbTrackComment:]))); err == nil && have == m.Comment {
			return nil
		}
		b, err := pdbTrackWithComment(row, m.Comment)
		if err != nil {
			return err
		}
		edits = append(edits, edit{n, i, b})
		return nil
	}); err != nil {
		return err
	}
	for _, e := range edits {
		*changed = true
		if f.put(e.page, e.row, e.b) {
			continue
		}
		// As rekordbox does it: the row's number stays without a row, and the row goes to the end of the table.
		if err := f.add(tracks, e.b, pdbTrackSpare); err != nil {
			return err
		}
		f.drop(tracks, e.page, e.row)
	}
	return nil
}

// pdbTrackWithComment is a track row with another comment, up to the end of its last string. The strings keep their order, and a long one begins
// at a multiple of four bytes.
func pdbTrackWithComment(row []byte, comment string) ([]byte, error) {
	encoded := EncodeDeviceSQLString(comment)
	if len(encoded) > math.MaxUint16 {
		return nil, fmt.Errorf("pdb: track string is too long")
	}
	at := func(s int) int { return int(le.Uint16(row[94+2*s:])) }
	type part struct {
		off   int
		b     []byte
		slots []int
	}
	var parts []part
	for s := range pdbTrackStrings {
		if s == pdbTrackComment {
			continue
		}
		off := at(s)
		if k := slices.IndexFunc(parts, func(p part) bool { return p.off == off }); k >= 0 {
			parts[k].slots = append(parts[k].slots, s)
			continue
		}
		if off == 0 || off >= len(row) { // no string
			continue
		}
		n, err := pdbStringLength(row, off)
		if err != nil && row[off] == 1 {
			n, err = 1, nil
		}
		if err != nil { // not one that rekordbox writes: the comment goes behind all of the row, and everything else stays
			out := append(bytes.Clone(row), make([]byte, (4-len(row)%4)%4)...)
			if len(out) > math.MaxUint16 {
				return nil, fmt.Errorf("pdb: string offset overflow")
			}
			le.PutUint16(out[94+2*pdbTrackComment:], uint16(len(out)))
			return append(out, encoded...), nil
		}
		parts = append(parts, part{off, row[off : off+n], []int{s}})
	}
	slices.SortFunc(parts, func(a, b part) int { return a.off - b.off })
	// Its place is where the old one stands, or behind the string before it in number.
	from := at(pdbTrackComment)
	if from < 136 || from >= len(row) {
		from = 136
		for _, p := range parts {
			if p.slots[0] < pdbTrackComment {
				from = max(from, p.off+len(p.b))
			}
		}
	}
	k := slices.IndexFunc(parts, func(p part) bool { return p.off > from || p.off == from && p.slots[0] > pdbTrackComment })
	if k < 0 {
		k = len(parts)
	}
	out := bytes.Clone(row[:from])
	if k > 0 { // the old comment was another string's, too: that one stays
		out = append(out, row[from:max(from, parts[k-1].off+len(parts[k-1].b))]...)
	}
	for _, p := range slices.Insert(slices.Clone(parts), k, part{b: encoded, slots: []int{pdbTrackComment}})[k:] {
		if p.b[0]&1 == 0 {
			for len(out)%4 != 0 {
				out = append(out, 0)
			}
		}
		if len(out) > math.MaxUint16 {
			return nil, fmt.Errorf("pdb: string offset overflow")
		}
		for _, s := range p.slots {
			le.PutUint16(out[94+2*s:], uint16(len(out)))
		}
		out = append(out, p.b...)
	}
	return out, nil
}

func pdbStringLength(buf []byte, off int) (int, error) {
	if off < 0 || off >= len(buf) {
		return 0, fmt.Errorf("pdb: string offset outside row")
	}
	kind := buf[off]
	if kind&1 == 1 {
		n := int(kind >> 1)
		if n == 0 || off+n > len(buf) {
			return 0, fmt.Errorf("pdb: invalid short string")
		}
		return n, nil
	}
	if off+4 > len(buf) {
		return 0, fmt.Errorf("pdb: truncated string header")
	}
	n := int(le.Uint16(buf[off+1:]))
	if n < 4 || off+n > len(buf) {
		return 0, fmt.Errorf("pdb: invalid string length")
	}
	return n, nil
}

// put writes row i of page n anew where it stands; the rows behind it move up as far as they are in its way. false: the page has no room.
func (f *pdbFile) put(n uint32, i int, row []byte) bool {
	p := f.page(n)
	rows, heap, err := pdbRows(p)
	if err != nil {
		return false
	}
	r := rows[i]
	if more := (len(row) - (r.end - r.off) + 3) &^ 3; more > 0 {
		if heap+more > f.ps-pdbIndexBytes(len(rows)) {
			return false
		}
		copy(p[r.end+more:heap+more], p[r.end:heap])
		for k := range rows {
			if rows[k].off >= r.end {
				le.PutUint16(p[f.ps-(k/16)*36-6-2*(k%16):], uint16(rows[k].off+more-40))
			}
		}
		r.end += more
		heap += more
	}
	copy(p[r.off:], row)
	clear(p[r.off+len(row) : r.end])
	pdbCounts(p, heap)
	f.touch(n, i)
	return true
}

// pdbCounts writes into a data page's header how many rows it has and how much of it is used.
func pdbCounts(p []byte, heap int) {
	count := int(le.Uint32(p[pdbPageCounts:]) & 0x1fff)
	rows := 0
	for g := 0; g*16 < count; g++ {
		mask := uint16(0xffff)
		if n := count - g*16; n < 16 {
			mask = 1<<uint(n) - 1
		}
		rows += bits.OnesCount16(le.Uint16(p[len(p)-g*36-4:]) & mask)
	}
	le.PutUint32(p[pdbPageCounts:], uint32(p[pdbPageKind])<<24|uint32(rows)<<13|uint32(count))
	le.PutUint16(p[pdbPageFree:], uint16(len(p)-pdbIndexBytes(count)-heap))
	le.PutUint16(p[pdbPageUsed:], uint16(heap-40))
}

// add puts a row at the end of table t, with up to spare bytes behind it.
func (f *pdbFile) add(t int, row []byte, spare int) error {
	size := (len(row) + 3) &^ 3
	for range 2 {
		n := f.chains[t][len(f.chains[t])-1]
		if p := f.page(n); p[pdbPageKind]&0x40 == 0 {
			rows, heap, err := pdbRows(p)
			if err != nil {
				return err
			}
			i := len(rows)
			index := f.ps - pdbIndexBytes(i+1)
			if at := (heap + 3) &^ 3; at+size <= index && i < 0x1fff {
				base := f.ps - (i/16)*36
				if i%16 == 0 {
					clear(p[base-4 : base])
				}
				le.PutUint16(p[base-6-2*(i%16):], uint16(at-40))
				le.PutUint16(p[base-4:], le.Uint16(p[base-4:])|1<<uint(i%16))
				le.PutUint32(p[pdbPageCounts:], le.Uint32(p[pdbPageCounts:])&^0x1fff|uint32(i+1))
				end := min(at+size+(spare+3)&^3, index&^3)
				clear(p[at:end])
				copy(p[at:], row)
				if le.Uint32(p[8:]) == 0 && le.Uint16(p[at:]) == 0x24 { // a track row knows its number in the page
					le.PutUint16(p[at+2:], uint16(i)*0x20)
				}
				pdbCounts(p, end)
				f.touch(n, i)
				return nil
			}
		}
		if size > f.ps-pdbIndexBytes(1)-40 {
			return fmt.Errorf("pdb: row is too large for a page")
		}
		f.addPage(t)
	}
	return fmt.Errorf("pdb: no room for a row in a new page")
}

// drop takes row i out of page n: its number stays without a row, and the table's index page lists the page as one with room.
func (f *pdbFile) drop(t int, n uint32, i int) {
	p := f.page(n)
	_, heap, _ := pdbRows(p)
	at := f.ps - (i/16)*36 - 4
	le.PutUint16(p[at:], le.Uint16(p[at:])&^(1<<uint(i%16)))
	p[pdbPageKind] |= 0x10
	pdbCounts(p, heap)
	f.left[n] = true
	x := f.page(f.chains[t][0])
	if x[pdbPageKind]&0x40 == 0 || le.Uint16(x[36:]) != pdbIndexMark {
		return
	}
	entry := func(k int) []byte { return x[60+4*k:] }
	next, k := int(le.Uint16(x[38:])), int(le.Uint16(x[58:]))
	if next > (f.ps-80)/4 {
		return
	}
	for e := range next {
		if le.Uint32(entry(e))>>3 == n {
			return
		}
	}
	if k >= next { // none of the entries so far is empty
		if k = next; k >= (f.ps-80)/4 {
			return
		}
		next++
	}
	le.PutUint32(entry(k), n<<3)
	empty := pdbIndexNone
	for e := next - 1; e > k; e-- {
		if le.Uint32(entry(e)) == pdbIndexEmpty {
			empty = e
		}
	}
	le.PutUint16(x[38:], uint16(next))
	le.PutUint16(x[56:], le.Uint16(x[56:])+1)
	le.PutUint16(x[58:], uint16(empty))
	le.PutUint32(x[pdbPageSequence:], f.sequence)
	le.PutUint16(x[pdbPageTouched:], 1)
	le.PutUint16(x[pdbPageTouchedAt:], uint16(k))
}

// aside is the page that is set aside for the next rows of table t. A number that somebody has already, or that this file cannot have, is not one.
func (f *pdbFile) aside(t int) uint32 {
	n := le.Uint32(f.table(t)[4:])
	if n == 0 || f.held[n] || n >= f.unused() {
		return 0
	}
	for o := range f.chains {
		if o != t && le.Uint32(f.table(o)[4:]) == n {
			return 0
		}
	}
	if int(n) < len(f.b)/f.ps && slices.ContainsFunc(f.page(n), func(b byte) bool { return b != 0 }) {
		return 0
	}
	return n
}

// unused is the first page number that nobody has yet.
func (f *pdbFile) unused() uint32 {
	return max(le.Uint32(f.b[pdbHeaderUnused:]), uint32(len(f.b)/f.ps))
}

// setAside gives table t a new page number for its next rows. The page itself comes into the file when it is needed.
func (f *pdbFile) setAside(t int) uint32 {
	n := f.unused()
	le.PutUint32(f.b[pdbHeaderUnused:], n+1)
	le.PutUint32(f.table(t)[4:], n)
	return n
}

// addPage makes the page that is set aside for table t its last one.
func (f *pdbFile) addPage(t int) {
	n := f.aside(t)
	if n == 0 {
		n = f.setAside(t)
	}
	if more := int(n+1)*f.ps - len(f.b); more > 0 {
		f.b = append(f.b, make([]byte, more)...)
	}
	typ, before := le.Uint32(f.table(t)), f.page(f.chains[t][len(f.chains[t])-1])
	le.PutUint32(before[pdbPageNext:], n)
	if before[pdbPageKind]&0x40 != 0 && le.Uint16(before[36:]) == pdbIndexMark {
		le.PutUint32(before[44:], n) // its first page with rows
	}
	f.held[n] = true
	f.chains[t] = append(f.chains[t], n)
	le.PutUint32(f.table(t)[12:], n)
	p := f.page(n)
	clear(p)
	le.PutUint32(p[4:], n)
	le.PutUint32(p[8:], typ)
	le.PutUint32(p[pdbPageNext:], f.setAside(t))
	p[pdbPageKind] = 0x24
	pdbCounts(p, 40)
}

// addTable gives the file a table it does not have, without rows.
func (f *pdbFile) addTable(typ uint32) (int, error) {
	t := len(f.chains)
	if t >= (f.ps-28)/16 {
		return 0, fmt.Errorf("pdb: too many tables")
	}
	n := f.unused()
	le.PutUint32(f.b[pdbHeaderUnused:], n+1)
	if more := int(n+1)*f.ps - len(f.b); more > 0 {
		f.b = append(f.b, make([]byte, more)...)
	}
	le.PutUint32(f.b[8:], uint32(t+1))
	h := f.table(t)
	le.PutUint32(h, typ)
	le.PutUint32(h[8:], n)
	le.PutUint32(h[12:], n)
	f.chains, f.held[n] = append(f.chains, []uint32{n}), true
	f.indexPage(t, f.setAside(t))
	return t, nil
}

// indexPage writes the index page of table t anew, with no page listed as one with room.
func (f *pdbFile) indexPage(t int, next uint32) {
	n, p := f.chains[t][0], f.page(f.chains[t][0])
	first := uint32(pdbIndexNobody)
	if len(f.chains[t]) > 1 {
		first = f.chains[t][1]
	}
	clear(p)
	le.PutUint32(p[4:], n)
	le.PutUint32(p[8:], le.Uint32(f.table(t)))
	le.PutUint32(p[pdbPageNext:], next)
	le.PutUint32(p[pdbPageSequence:], f.sequence)
	p[pdbPageKind] = 0x64
	le.PutUint32(p[pdbPageTouched:], pdbIndexNone<<16|pdbIndexNone)
	le.PutUint16(p[36:], pdbIndexMark)
	le.PutUint32(p[40:], n)
	le.PutUint32(p[44:], first)
	le.PutUint32(p[48:], pdbIndexNobody)
	le.PutUint16(p[58:], pdbIndexNone)
	for at := 60; at < f.ps-20; at += 4 {
		le.PutUint32(p[at:], pdbIndexEmpty)
	}
}

// mend puts right what 5.4.0.5 and earlier made of the file when they laid it out anew: index pages without their kind and with the page numbers
// from before, page heads that count the rows of another page, and pages set aside that other tables have by now. Such a file is known by
// its index pages: their kind is empty while their mark is still there.
func (f *pdbFile) mend() bool {
	if !slices.ContainsFunc(f.chains, func(chain []uint32) bool {
		p := f.page(chain[0])
		return le.Uint32(p[pdbPageCounts:]) == 0 && le.Uint16(p[36:]) == pdbIndexMark
	}) {
		return false
	}
	for t, chain := range f.chains {
		for _, n := range chain[1:] {
			p := f.page(n)
			rows, heap, err := pdbRows(p)
			if err != nil || p[pdbPageKind]&0x40 != 0 {
				continue
			}
			for g := 0; g*16 < len(rows); g++ {
				at := f.ps - g*36
				if left := len(rows) - g*16; left < 16 {
					le.PutUint16(p[at-4:], le.Uint16(p[at-4:])&(1<<uint(left)-1))
				}
				le.PutUint16(p[at-2:], 0)
			}
			le.PutUint32(p[pdbPageTouched:], pdbIndexNone<<16|pdbIndexNone)
			pdbCounts(p, heap)
		}
		aside := f.aside(t)
		if aside == 0 {
			aside = f.setAside(t)
		}
		le.PutUint32(f.page(chain[len(chain)-1])[pdbPageNext:], aside)
		next := aside
		if len(chain) > 1 {
			next = chain[1]
		}
		if p := f.page(chain[0]); le.Uint16(p[36:]) == pdbIndexMark {
			f.indexPage(t, next)
		}
	}
	return true
}

func (f *pdbFile) touch(n uint32, i int) {
	if !slices.Contains(f.touched[n], i) {
		f.touched[n] = append(f.touched[n], i)
	}
}

// finish writes down which rows this edit has touched, and the number of the next one.
func (f *pdbFile) finish() {
	for n, rows := range f.touched {
		p := f.page(n)
		rows = slices.DeleteFunc(rows, func(i int) bool { return le.Uint16(p[f.ps-(i/16)*36-4:])&(1<<uint(i%16)) == 0 }) // gone again
		if len(rows) == 0 {
			f.left[n] = true
			continue
		}
		slices.Sort(rows)
		notePageEdit(p, f.sequence, rows)
		delete(f.left, n)
	}
	for n := range f.left {
		p := f.page(n)
		le.PutUint32(p[pdbPageSequence:], f.sequence)
		le.PutUint32(p[pdbPageTouched:], pdbIndexNone<<16|pdbIndexNone)
		for g := 0; g*16 < int(le.Uint32(p[pdbPageCounts:])&0x1fff); g++ {
			le.PutUint16(p[f.ps-g*36-2:], 0)
		}
	}
	le.PutUint32(f.b[pdbHeaderSequence:], f.sequence+1)
}
