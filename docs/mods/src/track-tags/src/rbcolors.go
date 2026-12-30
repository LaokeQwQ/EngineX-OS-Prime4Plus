package main

// Reads rekordbox track colours from a USB export's PIONEER/rekordbox/export.pdb (DeviceSQL).
//
// The page/table walking, row-index decoding and DeviceSQL string decoding below are ported from
// EngineX OS (pkg/rekordbox/pdb.go and devicesql.go), copyright EngineX OS contributors, MIT licence.
//
// Track row layout (Deep Symmetry, "rekordbox Export Structure Analysis", Track Rows):
//   0x48 u32 id, 0x58 u8 color_id (0 = none, 1..8 = pink, red, orange, yellow, green, aqua,
//   blue, purple), 0x59 u8 rating, 0x5e 21 x u16 string offsets (index 20 = file_path).
// EngineX reads rating at b[89] (0x59) and the string offsets at b[94:]; color_id is the byte
// right before rating.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"golang.org/x/text/unicode/norm"
)

const (
	rbMaxPDBBytes    = 512 << 20
	rbTrackRowMin    = 136 // fixed part of a track row incl. the 21 string offsets
	rbTrackIDOff     = 0x48
	rbTrackColourOff = 0x58
	rbTrackStrOff    = 0x5e
	rbTrackPathStr   = 20
	rbPageHeapStart  = 40
)

type rbCacheEntry struct {
	size    int64
	mtime   time.Time
	colours map[string]uint8
	tracks  map[string]struct{} // every track path in the export (same form as colours' keys), coloured or not
	names   map[uint8]string    // the colours' names as the export lists them (renamed in rekordbox), by id 1..8
	err     error
}

var (
	rbCacheMu sync.Mutex
	rbCache   = map[string]*rbCacheEntry{}
)

// rbDir is rekordbox's folder on the drive. rekordbox on a Mac writes it as the hidden ".PIONEER" on a stick in the
// Mac's own format; EngineX reads both.
func rbDir(driveDir string) string {
	for _, n := range []string{"PIONEER", ".PIONEER"} {
		if st, err := os.Stat(filepath.Join(driveDir, n, "rekordbox")); err == nil && st.IsDir() {
			return filepath.Join(driveDir, n, "rekordbox")
		}
	}
	return filepath.Join(driveDir, "PIONEER", "rekordbox")
}

// rbGenerated: the drive's export.pdb (st) is one EngineX wrote itself, to share an Engine stick with CDJs over Pro DJ
// Link. It lists the stick's Engine tracks, so nothing on it came from rekordbox. EngineX notes the size and time of
// the file it wrote (pkg/prolink/engine_bridge.go, GeneratedExport); after a real export they no longer match.
func rbGenerated(driveDir string, st os.FileInfo) bool {
	b, err := os.ReadFile(filepath.Join(driveDir, "PIONEER", "rekordbox", ".enginex-generated"))
	return err == nil && string(b) == fmt.Sprintf("%d:%d", st.Size(), st.ModTime().UnixNano())
}

// rbExport finds the export.pdb rekordbox wrote on the drive; os.ErrNotExist when there is none.
func rbExport(driveDir string) (string, os.FileInfo, error) {
	p := filepath.Join(rbDir(driveDir), "export.pdb")
	st, err := os.Stat(p)
	if err == nil && rbGenerated(driveDir, st) {
		return "", nil, fmt.Errorf("%s: written by EngineX: %w", p, os.ErrNotExist)
	}
	return p, st, err
}

// rbColours returns, for the rekordbox export on the drive at driveDir, a map from each track's
// file path relative to the drive root, lower-cased, with forward slashes and no leading slash
// (e.g. "contents/artist/album/file.mp3"), to its rekordbox colour id 1..8. Tracks with colour 0
// are left out. The result is cached per driveDir and re-read only when export.pdb's size or
// modification time changes. A missing export.pdb returns an empty map and nil error.
//
// The returned map is shared with the cache and with other callers: treat it as read-only.
func rbColours(driveDir string) (map[string]uint8, error) {
	rbCacheMu.Lock()
	defer rbCacheMu.Unlock()
	p, st, err := rbExport(driveDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			delete(rbCache, driveDir)
			return map[string]uint8{}, nil
		}
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("rekordbox: %s is not a regular file", p)
	}
	if e := rbCache[driveDir]; e != nil && e.size == st.Size() && e.mtime.Equal(st.ModTime()) {
		return e.colours, e.err
	}
	colours, tracks, names, err := rbReadColours(p)
	if err != nil {
		colours, tracks = nil, nil
	}
	// Cache errors too, so a corrupt file is not re-parsed on every call until it changes.
	rbCache[driveDir] = &rbCacheEntry{size: st.Size(), mtime: st.ModTime(), colours: colours, tracks: tracks, names: names, err: err}
	return colours, err
}

// rbColourNames returns the names the drive's rekordbox export gives its eight track colours (a
// colour renamed in rekordbox has its new name), by colour id 1..8; empty when there are none.
func rbColourNames(driveDir string) map[uint8]string {
	if _, err := rbColours(driveDir); err != nil {
		return map[uint8]string{}
	}
	rbCacheMu.Lock()
	defer rbCacheMu.Unlock()
	if e := rbCache[driveDir]; e != nil && e.names != nil {
		return e.names
	}
	return map[uint8]string{}
}

// rbInExport: whether the file rel (relative to the drive root, any case or slashes) is a track in the
// drive's rekordbox export (0.13.1): only those tracks count as rekordbox tracks, so an old or
// unrelated export on an Engine stick doesn't make every track on it read-only. An export that can't
// be read counts every track as in it (read-only is the safe side).
func rbInExport(driveDir, rel string) bool {
	if _, err := rbColours(driveDir); err != nil {
		return true
	}
	rbCacheMu.Lock()
	defer rbCacheMu.Unlock()
	e := rbCache[driveDir]
	if e == nil {
		return false // no export (any more)
	}
	_, ok := e.tracks[rbNormPath(rel)]
	return ok
}

// rbHasExport: the drive has an export.pdb from rekordbox.
func rbHasExport(driveDir string) bool {
	_, st, err := rbExport(driveDir)
	return err == nil && st.Mode().IsRegular()
}

// rbReadable: the drive has a rekordbox export and it can be read.
func rbReadable(driveDir string) bool {
	if !rbHasExport(driveDir) {
		return false
	}
	_, err := rbColours(driveDir)
	return err == nil
}

// rbBroken: the last read of the drive's export failed (it isn't read here).
func rbBroken(driveDir string) bool {
	rbCacheMu.Lock()
	defer rbCacheMu.Unlock()
	e := rbCache[driveDir]
	return e != nil && e.err != nil
}

// rbReadColours opens export.pdb read-only and parses it: the tracks' colours and the colour names.
func rbReadColours(path string) (m map[string]uint8, tracks map[string]struct{}, names map[uint8]string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, nil, err
	}
	defer func() { // last line of defence; every offset below is bounds-checked
		if r := recover(); r != nil {
			m, tracks, names, err = nil, nil, nil, fmt.Errorf("rekordbox: %s: malformed export.pdb (%v)", path, r)
		}
	}()
	m, tracks, err = rbParseTracks(f, st.Size())
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	names, nerr := rbParseColourNames(f, st.Size())
	if nerr != nil {
		names = map[uint8]string{} // the colours still work without their names
	}
	return m, tracks, names, nil
}

type rbReaderAt interface {
	ReadAt(p []byte, off int64) (int, error)
}

// rbParseColours walks only the Track table (type 0) of a DeviceSQL file, one page at a time.
func rbParseColours(r rbReaderAt, size int64) (map[string]uint8, error) {
	out, _, err := rbParseTracks(r, size)
	return out, err
}

// rbParseTracks: the coloured tracks (as rbParseColours) and every track path in the export.
func rbParseTracks(r rbReaderAt, size int64) (map[string]uint8, map[string]struct{}, error) {
	out, all := map[string]uint8{}, map[string]struct{}{}
	err := rbWalkTable(r, size, 0, func(p []byte) error { return rbParseTrackPage(p, out, all) })
	if err != nil {
		return nil, nil, err
	}
	return out, all, nil
}

// rbParseColourNames walks the Colors table (type 6): rows of {u16 id at 5, DeviceSQL name at 8}.
func rbParseColourNames(r rbReaderAt, size int64) (map[uint8]string, error) {
	le := binary.LittleEndian
	out := map[uint8]string{}
	err := rbWalkTable(r, size, 6, func(p []byte) error {
		return rbRows(p, func(b []byte) error {
			if len(b) < 9 {
				return nil
			}
			id := le.Uint16(b[5:])
			name, err := rbDeviceSQLString(b, 8)
			if err != nil || id < 1 || id > 8 {
				return nil
			}
			if name = strings.TrimSpace(name); name != "" {
				out[uint8(id)] = name
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// rbWalkTable calls fn with each data page of table typ, following its page chain.
func rbWalkTable(r rbReaderAt, size int64, typ uint32, fn func(p []byte) error) error {
	le := binary.LittleEndian
	if size <= 0 || size > rbMaxPDBBytes {
		return fmt.Errorf("rekordbox: invalid pdb size %d", size)
	}
	h := make([]byte, 28)
	if _, err := r.ReadAt(h, 0); err != nil {
		return fmt.Errorf("rekordbox: pdb header: %w", err)
	}
	ps32, nt32 := le.Uint32(h[4:]), le.Uint32(h[8:])
	if ps32 < 512 || ps32 > 65536 || size%int64(ps32) != 0 || nt32 == 0 || nt32 > (ps32-28)/16 {
		return errors.New("rekordbox: invalid page size/table count")
	}
	ps, nt := int(ps32), int(nt32)
	tables := make([]byte, nt*16)
	if _, err := r.ReadAt(tables, 28); err != nil {
		return fmt.Errorf("rekordbox: pdb table list: %w", err)
	}
	var first, last uint32
	found := false
	for ti := 0; ti < nt; ti++ {
		t := tables[ti*16 : ti*16+16]
		if le.Uint32(t) == typ {
			first, last = le.Uint32(t[8:]), le.Uint32(t[12:])
			found = true
			break
		}
	}
	if !found || first == 0 {
		return nil
	}
	numPages := uint32(size / int64(ps))
	seen := make([]bool, numPages) // also caps the walk at numPages iterations
	p := make([]byte, ps)
	for n := first; ; {
		if n >= numPages || seen[n] {
			return fmt.Errorf("rekordbox: invalid/cyclic page %d", n)
		}
		seen[n] = true
		if _, err := r.ReadAt(p, int64(n)*int64(ps)); err != nil {
			return fmt.Errorf("rekordbox: page %d: %w", n, err)
		}
		if le.Uint32(p[4:]) != n || le.Uint32(p[8:]) != typ {
			return fmt.Errorf("rekordbox: page %d type/index mismatch", n)
		}
		if p[27]&0x40 == 0 { // data page
			if err := fn(p); err != nil {
				return fmt.Errorf("rekordbox: page %d: %w", n, err)
			}
		}
		if n == last {
			break
		}
		n = le.Uint32(p[12:])
		if n == 0 {
			return errors.New("rekordbox: page chain ends before last page")
		}
	}
	return nil
}

// rbRows calls fn with each live row of a data page (the bytes from the row to the end of the heap).
func rbRows(p []byte, fn func(b []byte) error) error {
	le := binary.LittleEndian
	ps := len(p)
	count := int(le.Uint32(p[24:]) & 0x1fff) // num_row_offsets (13 bits)
	indexBytes := (count / 16) * 36          // groups of 16 offsets + present flags + padding
	if rem := count % 16; rem != 0 {
		indexBytes += 4 + 2*rem
	}
	heapEnd := ps - indexBytes
	if heapEnd < rbPageHeapStart {
		return errors.New("row index overlaps header")
	}
	for i := 0; i < count; i++ {
		base := ps - (i/16)*36
		if le.Uint16(p[base-4:])&(1<<uint(i%16)) == 0 {
			continue // deleted row
		}
		off := rbPageHeapStart + int(le.Uint16(p[base-6-2*(i%16):]))
		if off >= heapEnd {
			return errors.New("row outside heap")
		}
		// Strings are addressed relative to the row start and may sit anywhere after the fixed
		// part, so bound them by the heap rather than by the next row's start.
		if err := fn(p[off:heapEnd]); err != nil {
			return err
		}
	}
	return nil
}

// rbParseTrackPage reads every live row of one Track data page into out.
func rbParseTrackPage(p []byte, out map[string]uint8, all map[string]struct{}) error {
	le := binary.LittleEndian
	return rbRows(p, func(b []byte) error {
		if len(b) < rbTrackRowMin {
			return errors.New("short track row")
		}
		if le.Uint32(b[rbTrackIDOff:]) == 0 {
			return nil
		}
		colour := b[rbTrackColourOff]
		so := int(le.Uint16(b[rbTrackStrOff+2*rbTrackPathStr:]))
		path, err := rbDeviceSQLString(b, so)
		if err != nil {
			if colour == 0 || colour > 8 {
				return nil // as before 0.13.1: an uncoloured row's path was never read
			}
			return fmt.Errorf("track path: %w", err)
		}
		key := rbNormPath(path)
		if key == "" {
			return nil
		}
		all[key] = struct{}{}
		if colour >= 1 && colour <= 8 { // 0: none; above 8: unknown palette
			out[key] = colour
		}
		return nil
	})
}

// rbNormPath lower-cases, uses forward slashes and drops leading slashes. Accents are put in one form: a Mac can store
// "é" as "e" plus an accent where the export has the single letter, and EngineX takes the two as the same file.
func rbNormPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimLeft(p, "/")
	return norm.NFC.String(strings.ToLower(norm.NFC.String(p)))
}

var rbErrShortString = errors.New("truncated DeviceSQL string")

// rbDeviceSQLString decodes the DeviceSQL string at buf[off] (short ASCII, long ASCII 0x40,
// long UTF-16LE 0x90). Ported from EngineX OS devicesql.go (MIT).
func rbDeviceSQLString(buf []byte, off int) (string, error) {
	le := binary.LittleEndian
	if off < 0 || off >= len(buf) {
		return "", rbErrShortString
	}
	kind := buf[off]
	if kind&1 == 1 { // short ASCII: total length incl. header byte in the upper 7 bits
		n := int(kind >> 1)
		if n == 0 {
			return "", nil
		}
		if off+n > len(buf) {
			return "", rbErrShortString
		}
		return string(buf[off+1 : off+n]), nil
	}
	if off+4 > len(buf) {
		return "", rbErrShortString
	}
	n := int(le.Uint16(buf[off+1:]))
	if n < 4 || off+n > len(buf) {
		return "", rbErrShortString
	}
	body := buf[off+4 : off+n]
	switch kind {
	case 0x40:
		return string(body), nil
	case 0x90:
		u := make([]uint16, len(body)/2)
		for i := range u {
			u[i] = le.Uint16(body[2*i:])
		}
		return strings.TrimRight(string(utf16.Decode(u)), "\x00"), nil
	default:
		return "", fmt.Errorf("unknown DeviceSQL string kind 0x%02x", kind)
	}
}
