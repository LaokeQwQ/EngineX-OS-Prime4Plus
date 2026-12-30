package main

// A small read-only reader for SQLite database files (https://www.sqlite.org/fileformat.html),
// enough to read one table's rows: the database header, the schema, table b-trees with overflow
// pages, records, and the write-ahead log (-wal) so that changes Engine hasn't checkpointed yet are
// seen. It never writes, locks or creates anything.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf16"
)

type sqliteRO struct {
	f        *os.File
	wal      *os.File
	pageSize int
	usable   int
	encoding uint32
	walPages map[uint32]int64 // page number -> offset of its newest committed copy in the -wal file
	nPages   uint32
}

func openSQLiteRO(path string) (*sqliteRO, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	db := &sqliteRO{f: f}
	hdr := make([]byte, 100)
	if _, err := f.ReadAt(hdr, 0); err != nil {
		f.Close()
		return nil, fmt.Errorf("reading database header: %w", err)
	}
	if string(hdr[:16]) != "SQLite format 3\x00" {
		f.Close()
		return nil, errors.New("not an SQLite database")
	}
	ps := int(binary.BigEndian.Uint16(hdr[16:18]))
	if ps == 1 {
		ps = 65536
	}
	if ps < 512 || ps&(ps-1) != 0 {
		f.Close()
		return nil, errors.New("bad page size")
	}
	db.pageSize = ps
	db.usable = ps - int(hdr[20])
	db.encoding = binary.BigEndian.Uint32(hdr[56:60])
	db.nPages = binary.BigEndian.Uint32(hdr[28:32])
	if err := db.loadWAL(path + "-wal"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (db *sqliteRO) Close() {
	db.f.Close()
	if db.wal != nil {
		db.wal.Close()
	}
}

// loadWAL indexes the frames of the -wal file that belong to committed transactions with valid
// checksums, as SQLite itself would when opening the database.
func (db *sqliteRO) loadWAL(path string) error {
	w, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	hdr := make([]byte, 32)
	if _, err := w.ReadAt(hdr, 0); err != nil {
		w.Close()
		if err == io.EOF {
			return nil // empty -wal: nothing to apply
		}
		return err
	}
	magic := binary.BigEndian.Uint32(hdr[0:4])
	if magic != 0x377f0682 && magic != 0x377f0683 {
		w.Close()
		return nil // not a valid -wal: SQLite ignores it too
	}
	bigEndianSum := magic&1 == 1
	if int(binary.BigEndian.Uint32(hdr[8:12])) != db.pageSize {
		w.Close()
		return nil
	}
	salt1, salt2 := binary.BigEndian.Uint32(hdr[16:20]), binary.BigEndian.Uint32(hdr[20:24])
	s0, s1 := walChecksum(hdr[:24], 0, 0, bigEndianSum)
	if s0 != binary.BigEndian.Uint32(hdr[24:28]) || s1 != binary.BigEndian.Uint32(hdr[28:32]) {
		w.Close()
		return nil
	}
	frame := make([]byte, 24+db.pageSize)
	pending := map[uint32]int64{}
	committed := map[uint32]int64{}
	var nPages uint32
	for off := int64(32); ; off += int64(len(frame)) {
		if _, err := w.ReadAt(frame, off); err != nil {
			break
		}
		if binary.BigEndian.Uint32(frame[8:12]) != salt1 || binary.BigEndian.Uint32(frame[12:16]) != salt2 {
			break
		}
		s0, s1 = walChecksum(frame[:8], s0, s1, bigEndianSum)
		s0, s1 = walChecksum(frame[24:], s0, s1, bigEndianSum)
		if s0 != binary.BigEndian.Uint32(frame[16:20]) || s1 != binary.BigEndian.Uint32(frame[20:24]) {
			break
		}
		pending[binary.BigEndian.Uint32(frame[0:4])] = off + 24
		if commitSize := binary.BigEndian.Uint32(frame[4:8]); commitSize != 0 {
			for p, o := range pending {
				committed[p] = o
			}
			pending = map[uint32]int64{}
			nPages = commitSize
		}
	}
	if len(committed) == 0 {
		w.Close()
		return nil
	}
	db.wal, db.walPages = w, committed
	db.nPages = nPages
	return nil
}

func walChecksum(b []byte, s0, s1 uint32, bigEndian bool) (uint32, uint32) {
	for i := 0; i+8 <= len(b); i += 8 {
		var x0, x1 uint32
		if bigEndian {
			x0, x1 = binary.BigEndian.Uint32(b[i:]), binary.BigEndian.Uint32(b[i+4:])
		} else {
			x0, x1 = binary.LittleEndian.Uint32(b[i:]), binary.LittleEndian.Uint32(b[i+4:])
		}
		s0 += x0 + s1
		s1 += x1 + s0
	}
	return s0, s1
}

func (db *sqliteRO) page(n uint32) ([]byte, error) {
	if n == 0 || (db.nPages != 0 && n > db.nPages) {
		return nil, fmt.Errorf("page %d out of range", n)
	}
	b := make([]byte, db.pageSize)
	if off, ok := db.walPages[n]; ok {
		if _, err := db.wal.ReadAt(b, off); err != nil {
			return nil, err
		}
		return b, nil
	}
	if _, err := db.f.ReadAt(b, int64(n-1)*int64(db.pageSize)); err != nil {
		return nil, err
	}
	return b, nil
}

func varint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < 9 && i < len(b); i++ {
		if i == 8 {
			return v<<8 | uint64(b[i]), 9
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
	}
	return v, len(b)
}

// scanTable calls fn for each row of the table b-tree rooted at root: its rowid and its record.
func (db *sqliteRO) scanTable(root uint32, fn func(rowid int64, rec []byte) error) error {
	visited := map[uint32]bool{}
	var walk func(n uint32, depth int) error
	walk = func(n uint32, depth int) error {
		if depth > 40 {
			return errors.New("b-tree too deep")
		}
		if visited[n] { // a page appears once in a b-tree: a repeat means a damaged file
			return errors.New("b-tree loops")
		}
		visited[n] = true
		if len(visited) > 5_000_000 {
			return errors.New("too many pages")
		}
		p, err := db.page(n)
		if err != nil {
			return err
		}
		h := 0
		if n == 1 {
			h = 100
		}
		kind := p[h]
		nCells := int(binary.BigEndian.Uint16(p[h+3 : h+5]))
		hdrLen := 8
		if kind == 0x05 {
			hdrLen = 12
		}
		if h+hdrLen+2*nCells > len(p) {
			return errors.New("bad cell count")
		}
		switch kind {
		case 0x05: // interior table page
			ptrs := h + 12
			for i := 0; i < nCells; i++ {
				c := int(binary.BigEndian.Uint16(p[ptrs+2*i:]))
				if c+4 > len(p) {
					return errors.New("bad cell")
				}
				if err := walk(binary.BigEndian.Uint32(p[c:c+4]), depth+1); err != nil {
					return err
				}
			}
			return walk(binary.BigEndian.Uint32(p[h+8:h+12]), depth+1)
		case 0x0d: // leaf table page
			ptrs := h + 8
			for i := 0; i < nCells; i++ {
				c := int(binary.BigEndian.Uint16(p[ptrs+2*i:]))
				if c >= len(p) {
					return errors.New("bad cell")
				}
				size, k := varint(p[c:])
				rowid, k2 := varint(p[c+k:])
				rec, err := db.payload(p, c+k+k2, int(size))
				if err != nil {
					return err
				}
				if err := fn(int64(rowid), rec); err != nil {
					return err
				}
			}
			return nil
		}
		return fmt.Errorf("unexpected page type %#x", kind)
	}
	return walk(root, 0)
}

// payload reads a cell's record, following its overflow pages.
func (db *sqliteRO) payload(p []byte, at, size int) ([]byte, error) {
	if size < 0 || size > 32<<20 {
		return nil, errors.New("bad record size")
	}
	u := db.usable
	x := u - 35
	local := size
	if size > x {
		m := ((u-12)*32/255 - 23)
		k := m + (size-m)%(u-4)
		if k <= x {
			local = k
		} else {
			local = m
		}
	}
	if at+local > len(p) {
		return nil, errors.New("bad cell")
	}
	capHint := size
	if capHint > 64<<10 {
		capHint = 64 << 10 // grow as pages are actually read, not on a damaged size field
	}
	out := make([]byte, 0, capHint)
	out = append(out, p[at:at+local]...)
	if local == size {
		return out, nil
	}
	if at+local+4 > len(p) {
		return nil, errors.New("bad cell")
	}
	next := binary.BigEndian.Uint32(p[at+local:])
	for hops := 0; len(out) < size; hops++ {
		if next == 0 || hops > 100000 {
			return nil, errors.New("broken overflow chain")
		}
		op, err := db.page(next)
		if err != nil {
			return nil, err
		}
		next = binary.BigEndian.Uint32(op[0:4])
		n := size - len(out)
		if n > u-4 {
			n = u - 4
		}
		out = append(out, op[4:4+n]...)
	}
	return out, nil
}

// columns decodes a record into Go values: nil, int64, float64 (as its bits, unused here),
// string or []byte.
func (db *sqliteRO) columns(rec []byte) ([]any, error) {
	hsize, k := varint(rec)
	if int(hsize) > len(rec) || hsize == 0 {
		return nil, errors.New("bad record header")
	}
	var types []uint64
	for i := k; i < int(hsize); {
		t, n := varint(rec[i:])
		types = append(types, t)
		i += n
	}
	out := make([]any, 0, len(types))
	pos := int(hsize)
	for _, t := range types {
		var n int
		switch {
		case t == 0, t == 8, t == 9:
			n = 0
		case t >= 1 && t <= 4:
			n = int(t)
		case t == 5:
			n = 6
		case t == 6, t == 7:
			n = 8
		case t >= 12:
			if (t-12)/2 > uint64(len(rec)) {
				return nil, errors.New("record too short")
			}
			n = int((t - 12) / 2)
		default:
			return nil, errors.New("bad serial type")
		}
		if n > len(rec)-pos {
			return nil, errors.New("record too short")
		}
		v := rec[pos : pos+n]
		pos += n
		switch {
		case t == 0:
			out = append(out, nil)
		case t == 8:
			out = append(out, int64(0))
		case t == 9:
			out = append(out, int64(1))
		case t >= 1 && t <= 6:
			var x int64
			if v[0]&0x80 != 0 {
				x = -1
			}
			for _, c := range v {
				x = x<<8 | int64(c)
			}
			out = append(out, x)
		case t == 7:
			out = append(out, binary.BigEndian.Uint64(v))
		case t >= 12 && t%2 == 0:
			out = append(out, append([]byte(nil), v...))
		default:
			out = append(out, db.text(v))
		}
	}
	return out, nil
}

func (db *sqliteRO) text(v []byte) string {
	if db.encoding != 2 && db.encoding != 3 {
		return string(v)
	}
	u := make([]uint16, len(v)/2)
	for i := range u {
		if db.encoding == 2 {
			u[i] = binary.LittleEndian.Uint16(v[2*i:])
		} else {
			u[i] = binary.BigEndian.Uint16(v[2*i:])
		}
	}
	return string(utf16.Decode(u))
}

// table finds a table's root page and the position of each named column in its records.
// A column declared INTEGER PRIMARY KEY is the rowid: its position is -1.
func (db *sqliteRO) table(name string) (root uint32, cols map[string]int, err error) {
	err = db.scanTable(1, func(_ int64, rec []byte) error {
		c, err := db.columns(rec)
		if err != nil || len(c) < 5 {
			return nil
		}
		typ, _ := c[0].(string)
		tname, _ := c[1].(string)
		rp, _ := c[3].(int64)
		sqlText, _ := c[4].(string)
		if typ != "table" || !strings.EqualFold(tname, name) {
			return nil
		}
		root, cols = uint32(rp), parseColumns(sqlText)
		return errFound
	})
	if err == errFound {
		err = nil
	}
	if err == nil && root == 0 {
		err = fmt.Errorf("no table %s", name)
	}
	return
}

var errFound = errors.New("found")

func parseColumns(sqlText string) map[string]int {
	open := strings.Index(sqlText, "(")
	if open < 0 {
		return nil
	}
	body := sqlText[open+1:]
	if cl := strings.LastIndex(body, ")"); cl >= 0 {
		body = body[:cl]
	}
	var defs []string
	depth, start := 0, 0
	for i, r := range body {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				defs = append(defs, body[start:i])
				start = i + 1
			}
		}
	}
	defs = append(defs, body[start:])
	cols := map[string]int{}
	pos := 0
	for _, d := range defs {
		d = strings.TrimSpace(d)
		f := strings.Fields(d)
		if len(f) == 0 {
			continue
		}
		up := strings.ToUpper(f[0])
		if up == "PRIMARY" || up == "UNIQUE" || up == "FOREIGN" || up == "CONSTRAINT" || up == "CHECK" {
			continue
		}
		name := strings.Trim(f[0], "`\"[]'")
		if strings.Contains(strings.ToUpper(d), "INTEGER PRIMARY KEY") && len(f) > 1 && strings.EqualFold(f[1], "INTEGER") {
			cols[strings.ToLower(name)] = -1
		} else {
			cols[strings.ToLower(name)] = pos
		}
		pos++
	}
	return cols
}
