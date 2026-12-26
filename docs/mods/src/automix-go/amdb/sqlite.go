// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loris Linic

package main

// Minimal read-only SQLite file reader (no cgo, no dependencies).
// It never writes and takes no locks: it only reads pages with ReadAt.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
)

type DB struct {
	f        *os.File
	pageSize int
	usable   int
	nPages   int
}

func OpenDB(path string) (*DB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	h := make([]byte, 100)
	if _, err := f.ReadAt(h, 0); err != nil {
		f.Close()
		return nil, err
	}
	if string(h[:15]) != "SQLite format 3" {
		f.Close()
		return nil, errors.New("not an SQLite file")
	}
	ps := int(binary.BigEndian.Uint16(h[16:18]))
	if ps == 1 {
		ps = 65536
	}
	st, _ := f.Stat()
	db := &DB{f: f, pageSize: ps, usable: ps - int(h[20])}
	db.nPages = int(st.Size() / int64(ps))
	if h[18] == 2 || h[19] == 2 {
		// WAL mode: the newest data may still be in m.db-wal; we read the main file only
	}
	return db, nil
}

func (db *DB) Close() { db.f.Close() }

func (db *DB) page(n int) ([]byte, error) {
	if n < 1 || n > db.nPages+1 {
		return nil, fmt.Errorf("bad page %d", n)
	}
	b := make([]byte, db.pageSize)
	_, err := db.f.ReadAt(b, int64(n-1)*int64(db.pageSize))
	return b, err
}

func varint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < 8 && i < len(b); i++ {
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
	}
	if len(b) >= 9 {
		return v<<8 | uint64(b[8]), 9
	}
	return v, len(b)
}

// Row: rowid plus a lazy payload reader.
type Row struct {
	db      *DB
	RowID   int64
	size    int
	local   []byte
	ovfl    int
	header  []uint64 // serial types
	offsets []int    // start of each value inside the payload
}

// read payload bytes [a, b)
func (r *Row) read(a, b int) ([]byte, error) {
	if b > r.size {
		b = r.size
	}
	if a >= b {
		return nil, nil
	}
	out := make([]byte, 0, b-a)
	if a < len(r.local) {
		e := b
		if e > len(r.local) {
			e = len(r.local)
		}
		out = append(out, r.local[a:e]...)
	}
	if b <= len(r.local) {
		return out, nil
	}
	pos := len(r.local)
	pg := r.ovfl
	chunk := r.db.usable - 4
	hdr := make([]byte, 4)
	for pg != 0 && pos < b {
		if pos+chunk <= a { // skip this page: only its next pointer is needed
			if _, err := r.db.f.ReadAt(hdr, int64(pg-1)*int64(r.db.pageSize)); err != nil {
				return nil, err
			}
			pg = int(binary.BigEndian.Uint32(hdr))
			pos += chunk
			continue
		}
		p, err := r.db.page(pg)
		if err != nil {
			return nil, err
		}
		data := p[4 : 4+chunk]
		s, e := 0, chunk
		if a > pos {
			s = a - pos
		}
		if b < pos+chunk {
			e = b - pos
		}
		out = append(out, data[s:e]...)
		pg = int(binary.BigEndian.Uint32(p[:4]))
		pos += chunk
	}
	if len(out) != b-a && b > a {
		return out, errors.New("short overflow chain")
	}
	return out, nil
}

func (r *Row) parseHeader() error {
	if r.header != nil {
		return nil
	}
	first, err := r.read(0, 10)
	if err != nil {
		return err
	}
	hs, _ := varint(first)
	h, err := r.read(0, int(hs))
	if err != nil {
		return err
	}
	_, n := varint(h)
	off := int(hs)
	for i := n; i < len(h); {
		t, k := varint(h[i:])
		i += k
		r.header = append(r.header, t)
		r.offsets = append(r.offsets, off)
		off += serialLen(t)
	}
	return nil
}

func serialLen(t uint64) int {
	switch {
	case t <= 4:
		return []int{0, 1, 2, 3, 4}[t]
	case t == 5:
		return 6
	case t == 6 || t == 7:
		return 8
	case t == 8 || t == 9:
		return 0
	case t >= 12:
		return int((t - 12) / 2)
	}
	return 0
}

// Col returns column i as int64, float64, string, []byte or nil.
func (r *Row) Col(i int) (interface{}, error) {
	if err := r.parseHeader(); err != nil {
		return nil, err
	}
	if i >= len(r.header) {
		return nil, nil
	}
	t := r.header[i]
	n := serialLen(t)
	b, err := r.read(r.offsets[i], r.offsets[i]+n)
	if err != nil {
		return nil, err
	}
	switch {
	case t == 0:
		return nil, nil
	case t >= 1 && t <= 6:
		var v int64
		for _, c := range b {
			v = v<<8 | int64(c)
		}
		if len(b) > 0 && b[0]&0x80 != 0 && len(b) < 8 {
			v -= 1 << (8 * uint(len(b)))
		}
		return v, nil
	case t == 7:
		return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
	case t == 8:
		return int64(0), nil
	case t == 9:
		return int64(1), nil
	case t >= 12 && t%2 == 0:
		return b, nil
	case t >= 13:
		return string(b), nil
	}
	return nil, nil
}

func (r *Row) ColLen(i int) int {
	if r.parseHeader() != nil || i >= len(r.header) {
		return -1
	}
	return serialLen(r.header[i])
}

// Scan walks a table b-tree; fn returns false to stop.
func (db *DB) Scan(root int, fn func(*Row) bool) error {
	stop := false
	var walk func(pg int, depth int) error
	walk = func(pg int, depth int) error {
		if stop || depth > 40 {
			return nil
		}
		p, err := db.page(pg)
		if err != nil {
			return err
		}
		hdr := 0
		if pg == 1 {
			hdr = 100
		}
		typ := p[hdr]
		n := int(binary.BigEndian.Uint16(p[hdr+3:]))
		switch typ {
		case 5: // interior table
			ptrs := hdr + 12
			for i := 0; i < n && !stop; i++ {
				c := int(binary.BigEndian.Uint16(p[ptrs+2*i:]))
				child := int(binary.BigEndian.Uint32(p[c:]))
				if err := walk(child, depth+1); err != nil {
					return err
				}
			}
			if !stop {
				return walk(int(binary.BigEndian.Uint32(p[hdr+8:])), depth+1)
			}
		case 13: // leaf table
			ptrs := hdr + 8
			U := db.usable
			X := U - 35
			for i := 0; i < n && !stop; i++ {
				c := int(binary.BigEndian.Uint16(p[ptrs+2*i:]))
				psz, k1 := varint(p[c:])
				rid, k2 := varint(p[c+k1:])
				start := c + k1 + k2
				P := int(psz)
				r := &Row{db: db, RowID: int64(rid), size: P}
				if P <= X {
					r.local = p[start : start+P]
				} else {
					M := ((U-12)*32/255 - 23)
					K := M + ((P - M) % (U - 4))
					L := M
					if K <= X {
						L = K
					}
					r.local = p[start : start+L]
					r.ovfl = int(binary.BigEndian.Uint32(p[start+L:]))
				}
				if !fn(r) {
					stop = true
				}
			}
		default:
			return fmt.Errorf("page %d: not a table page (type %d)", pg, typ)
		}
		return nil
	}
	return walk(root, 0)
}

type TableInfo struct {
	Name string
	Root int
	SQL  string
}

func (db *DB) Tables() ([]TableInfo, error) {
	var out []TableInfo
	err := db.Scan(1, func(r *Row) bool {
		typ, _ := r.Col(0)
		name, _ := r.Col(1)
		root, _ := r.Col(3)
		sql, _ := r.Col(4)
		if s, ok := typ.(string); ok && s == "table" {
			ti := TableInfo{}
			ti.Name, _ = name.(string)
			if v, ok := root.(int64); ok {
				ti.Root = int(v)
			}
			ti.SQL, _ = sql.(string)
			out = append(out, ti)
		}
		return true
	})
	return out, err
}
