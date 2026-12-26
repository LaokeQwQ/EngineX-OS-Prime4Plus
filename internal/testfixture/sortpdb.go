package testfixture

import "slices"

// SortTrack is a track of SortPDB with the values a list can be sorted by besides the tempo and the key (#579).
type SortTrack struct {
	Title, Artist, Album, Label string
	Genre, Comment, Added       string // Added: "date added", YYYY-MM-DD
	Year                        int
}

// SortPDB is an export.pdb with the tracks, their lookup tables and one playlist, "Matrix", that holds them all in the
// order given. Track n (from 1) has id n, the path /Contents/<title>.wav and no analysis.
func SortPDB(tracks []SortTrack) []byte { return sortPDB(tracks) }

type table struct {
	typ  uint32
	rows [][]byte
}

func sortPDB(tracks []SortTrack, more ...table) []byte {
	var rows, entries [][]byte
	names := map[uint32][]string{} // lookup table type -> names, ids from 1
	id := func(typ uint32, name string) uint32 {
		if name == "" {
			return 0
		}
		if i := slices.Index(names[typ], name); i >= 0 {
			return uint32(i + 1)
		}
		names[typ] = append(names[typ], name)
		return uint32(len(names[typ]))
	}
	for i, t := range tracks {
		n := uint32(i + 1)
		b := make([]byte, 136)
		le.PutUint32(b[8:], 48000)
		le.PutUint32(b[40:], id(4, t.Label))
		le.PutUint32(b[56:], 12000)
		le.PutUint32(b[60:], id(1, t.Genre))
		le.PutUint32(b[64:], id(3, t.Album))
		le.PutUint32(b[68:], id(2, t.Artist))
		le.PutUint32(b[72:], n)
		le.PutUint16(b[80:], uint16(t.Year))
		le.PutUint16(b[84:], 120)
		for s := 0; s < 21; s++ {
			v := map[int]string{10: t.Added, 16: t.Comment, 17: t.Title, 20: "/Contents/" + t.Title + ".wav"}[s]
			le.PutUint16(b[94+2*s:], uint16(len(b)))
			b = append(b, str(v)...)
		}
		rows = append(rows, b)
		entries = append(entries, entry(n, n, 1))
	}
	named := func(typ uint32, row func(id uint32, name string) []byte) table {
		out := table{typ: typ}
		for i, name := range names[typ] {
			out.rows = append(out.rows, row(uint32(i+1), name))
		}
		return out
	}
	tables := []table{{0, rows},
		named(1, func(id uint32, name string) []byte { return append(le.AppendUint32(nil, id), str(name)...) }),
		named(2, func(id uint32, name string) []byte {
			b := make([]byte, 10)
			le.PutUint32(b[4:], id)
			b[9] = 10
			return append(b, str(name)...)
		}),
		named(3, func(id uint32, name string) []byte {
			b := make([]byte, 22)
			le.PutUint32(b[12:], id)
			b[21] = 22
			return append(b, str(name)...)
		}),
		named(4, func(id uint32, name string) []byte { return append(le.AppendUint32(nil, id), str(name)...) }),
		{7, [][]byte{playlist(1, 0, 1, "Matrix", false)}},
		{8, entries},
	}
	tables = append(tables, more...)
	out := make([]byte, PageSize)
	le.PutUint32(out[4:], PageSize)
	le.PutUint32(out[8:], uint32(len(tables)))
	for i, t := range tables {
		h := 28 + i*16
		first, left := len(out)/PageSize, t.rows
		for {
			n := len(out) / PageSize
			p := make([]byte, PageSize)
			le.PutUint32(p[4:], uint32(n))
			le.PutUint32(p[8:], t.typ)
			p[27] = 0x24
			off, count := 40, 0
			for count < len(left) && off+len(left[count])+(count+16)/16*36 <= PageSize {
				copy(p[off:], left[count])
				base := PageSize - (count/16)*36
				le.PutUint16(p[base-6-2*(count%16):], uint16(off-40))
				le.PutUint16(p[base-4:], le.Uint16(p[base-4:])|1<<uint(count%16))
				off += len(left[count])
				count++
			}
			le.PutUint16(p[24:], uint16(count))
			le.PutUint16(p[30:], uint16(off-40))
			left = left[count:]
			if len(left) > 0 {
				le.PutUint32(p[12:], uint32(n+1))
			}
			out = append(out, p...)
			if len(left) == 0 {
				break
			}
		}
		le.PutUint32(out[h:], t.typ)
		le.PutUint32(out[h+8:], uint32(first))
		le.PutUint32(out[h+12:], uint32(len(out)/PageSize-1))
	}
	le.PutUint32(out[12:], uint32(len(out)/PageSize))
	return out
}

// PlayerTables are the tables of an export.pdb that a player's screen goes by.
type PlayerTables struct {
	Categories [][4]uint16 // column, number in the menu, flags (0x100: not shown), place
	Histories  []History
	Day        string
}

// History is what was played from a medium in one evening.
type History struct {
	ID     uint32
	Name   string
	Tracks []uint32
}

// PDBOfAPlayer is an export.pdb with two songs, 1 and 2, and what a player shows for the medium.
func PDBOfAPlayer(p PlayerTables) []byte {
	var categories, histories, played [][]byte
	for _, c := range p.Categories {
		var b []byte
		for _, n := range c {
			b = le.AppendUint16(b, n)
		}
		categories = append(categories, b)
	}
	for _, h := range p.Histories {
		histories = append(histories, append(le.AppendUint32(nil, h.ID), str(h.Name)...))
		for i, id := range h.Tracks {
			played = append(played, le.AppendUint32(le.AppendUint32(le.AppendUint32(nil, id), h.ID), uint32(i+1)))
		}
	}
	day := append(le.AppendUint32(le.AppendUint32(le.AppendUint32(nil, 0x280), 2), 0), str(p.Day)...)
	return sortPDB([]SortTrack{{Title: "One"}, {Title: "Two"}}, table{11, histories}, table{12, played}, table{17, categories}, table{19, [][]byte{day}})
}
