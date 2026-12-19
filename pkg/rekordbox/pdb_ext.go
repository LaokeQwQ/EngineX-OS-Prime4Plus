// Read-only access to the separate DeviceSQL exportExt.pdb schema.
// Binary layout: https://djl-analysis.deepsymmetry.org/rekordbox-export-analysis/exports.html
package rekordbox

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
)

// MyTag describes a tag or its category. SortOrder is local to its parent.
type MyTag struct {
	ID, ParentID, SortOrder uint32
	Name                    string
	IsCategory              bool
}

// ExtLibrary holds My Tag metadata; its IDs refer to the companion export.pdb.
type ExtLibrary struct {
	TagCategories, Tags map[uint32]MyTag
	TrackTags           map[uint32][]uint32 // category order, then tag order; no duplicates
}

// TrackTagNames omits dangling references (the raw IDs remain in TrackTags).
func (e *ExtLibrary) TrackTagNames(trackID uint32) []string {
	var names []string
	for _, id := range e.TrackTags[trackID] {
		if tag, ok := e.Tags[id]; ok {
			names = append(names, tag.Name)
		}
	}
	return names
}

// TracksByTag returns a fresh slice in ascending track ID order.
func (e *ExtLibrary) TracksByTag(tagID uint32) []uint32 {
	var tracks []uint32
	for track, tags := range e.TrackTags {
		if slices.Contains(tags, tagID) {
			tracks = append(tracks, track)
		}
	}
	slices.Sort(tracks)
	return tracks
}

func ReadPDBExtFile(path string) (*ExtLibrary, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	lib, err := ParsePDBExt(f, st.Size())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return lib, nil
}

// ParsePDBExt reads just the tag and assignment chains, not an entire USB image.
// These caps limit both input and expanded maps on embedded players. No partial
// library is returned if a known page is invalid or a budget is exceeded.
func ParsePDBExt(r io.ReaderAt, size int64) (*ExtLibrary, error) {
	const (
		maxBytes     = 512 << 20
		maxTags      = 1 << 16
		maxLinks     = 1 << 20
		maxNameBytes = 32 << 20
	)
	if r == nil || size < 512 || size > maxBytes {
		return nil, fmt.Errorf("ext pdb: invalid size %d", size)
	}
	read := func(dst []byte, off int64) error {
		n, err := r.ReadAt(dst, off)
		if n != len(dst) {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return err
		}
		if err != nil && err != io.EOF {
			return err
		}
		return nil
	}
	var hdr [28]byte
	if err := read(hdr[:], 0); err != nil {
		return nil, err
	}
	ps, nt := le.Uint32(hdr[4:]), le.Uint32(hdr[8:])
	if ps < 512 || ps > 65536 || size%int64(ps) != 0 || nt > (ps-28)/16 {
		return nil, fmt.Errorf("ext pdb: invalid page size/table count")
	}
	ptr := make([]byte, int(nt)*16)
	if len(ptr) > 0 {
		if err := read(ptr, 28); err != nil {
			return nil, err
		}
	}
	e := &ExtLibrary{TagCategories: make(map[uint32]MyTag), Tags: make(map[uint32]MyTag), TrackTags: make(map[uint32][]uint32)}
	pages := uint32(size / int64(ps))
	seen := make([]bool, pages)
	p := make([]byte, ps)
	links, names := 0, 0
	for i := 0; i < len(ptr); i += 16 {
		typ, first, last := le.Uint32(ptr[i:]), le.Uint32(ptr[i+8:]), le.Uint32(ptr[i+12:])
		if typ != 3 && typ != 4 {
			continue
		}
		if first == 0 && last == 0 {
			continue
		}
		if last == 0 || last >= pages {
			return nil, fmt.Errorf("ext pdb: invalid last page %d", last)
		}
		for n := first; ; n = le.Uint32(p[12:]) {
			if n == 0 || n >= pages || seen[n] {
				return nil, fmt.Errorf("ext pdb: invalid/repeated page %d", n)
			}
			seen[n] = true
			if err := read(p, int64(n)*int64(ps)); err != nil {
				return nil, err
			}
			if le.Uint32(p[4:]) != n || le.Uint32(p[8:]) != typ {
				return nil, fmt.Errorf("ext pdb: mismatched page %d", n)
			}
			if p[27]&0x40 == 0 {
				err := extRows(p, func(b []byte) error {
					if typ == 4 {
						if len(b) < 16 {
							return fmt.Errorf("short assignment")
						}
						if links >= maxLinks {
							return fmt.Errorf("assignment limit exceeded")
						}
						links++
						track, tag := le.Uint32(b[4:]), le.Uint32(b[8:])
						e.TrackTags[track] = append(e.TrackTags[track], tag)
						return nil
					}
					if len(e.Tags)+len(e.TagCategories) >= maxTags {
						return fmt.Errorf("tag limit exceeded")
					}
					tag, err := extTag(b)
					if err != nil {
						return err
					}
					if _, ok := e.Tags[tag.ID]; ok {
						return fmt.Errorf("duplicate tag %d", tag.ID)
					}
					if _, ok := e.TagCategories[tag.ID]; ok {
						return fmt.Errorf("duplicate category %d", tag.ID)
					}
					names += len(tag.Name)
					if names > maxNameBytes {
						return fmt.Errorf("tag name budget exceeded")
					}
					if tag.IsCategory {
						e.TagCategories[tag.ID] = tag
					} else {
						e.Tags[tag.ID] = tag
					}
					return nil
				})
				if err != nil {
					return nil, fmt.Errorf("ext pdb page %d: %w", n, err)
				}
			}
			if n == last {
				break
			}
		}
	}
	// The assignment table has no sequence column. Establish a deterministic
	// order from the category and tag positions, not heap allocation order.
	for k, ids := range e.TrackTags {
		sort.Slice(ids, func(i, j int) bool {
			a, oa := e.Tags[ids[i]]
			b, ob := e.Tags[ids[j]]
			if oa != ob {
				return oa
			}
			ca, cb := e.TagCategories[a.ParentID].SortOrder, e.TagCategories[b.ParentID].SortOrder
			if ca != cb {
				return ca < cb
			}
			if a.ParentID != b.ParentID {
				return a.ParentID < b.ParentID
			}
			if a.SortOrder != b.SortOrder {
				return a.SortOrder < b.SortOrder
			}
			return ids[i] < ids[j]
		})
		e.TrackTags[k] = slices.Compact(ids)
	}
	return e, nil
}

func extTag(b []byte) (MyTag, error) {
	if len(b) < 31 {
		return MyTag{}, fmt.Errorf("short tag")
	}
	var off int
	switch le.Uint16(b) {
	case 0x680:
		off = int(b[29])
		if off < 31 {
			return MyTag{}, fmt.Errorf("name inside tag header")
		}
	case 0x684:
		if len(b) < 34 {
			return MyTag{}, fmt.Errorf("short far tag")
		}
		off = int(le.Uint16(b[30:]))
		if off < 34 {
			return MyTag{}, fmt.Errorf("name inside far tag header")
		}
	default:
		return MyTag{}, fmt.Errorf("unrecognized tag subtype %#x", le.Uint16(b))
	}
	name, err := readDeviceSQLString(b, off)
	if err != nil {
		return MyTag{}, err
	}
	return MyTag{ID: le.Uint32(b[20:]), ParentID: le.Uint32(b[12:]), SortOrder: le.Uint32(b[16:]), IsCategory: le.Uint32(b[24:]) != 0, Name: name}, nil
}

func extRows(p []byte, visit func([]byte) error) error {
	const start = 40
	count := int(le.Uint32(p[24:]) & 0x1fff)
	indexStart := len(p) - 2*count - 4*((count+15)/16)
	end := start + int(le.Uint16(p[30:]))
	if end > indexStart {
		return fmt.Errorf("heap overlaps row index")
	}
	offsets := make([]int, 0, count)
	for i := 0; i < count; i++ {
		base := len(p) - 36*(i/16)
		if le.Uint16(p[base-4:])&(1<<uint(i%16)) == 0 {
			continue
		}
		off := start + int(le.Uint16(p[base-6-2*(i%16):]))
		if off >= end {
			return fmt.Errorf("row outside used heap")
		}
		offsets = append(offsets, off)
	}
	slices.Sort(offsets)
	for i, off := range offsets {
		limit := end
		if i+1 < len(offsets) {
			limit = offsets[i+1]
		}
		if limit <= off {
			return fmt.Errorf("overlapping rows")
		}
		if err := visit(p[off:limit]); err != nil {
			return err
		}
	}
	return nil
}
