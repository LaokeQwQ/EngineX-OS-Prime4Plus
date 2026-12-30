package prolink

// The categories of a library: which ones a player gets, in which order, and what is in those that lead to songs by something else than an
// artist, an album or a playlist. Every row is what a CDJ-3000's software (3.22) says about the same stick in its own port when another player asks it
// (testdata/cdj3000-answers.json).

import (
	"cmp"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// dbCategory is a line of the main list. Its number is the one in the player's menu and in the stick's own table; bit is the one with which
// a player says that it can open it.
type dbCategory struct {
	kind uint32
	word string
	bit  uint
}

const (
	catGenre    = 1
	catArtist   = 2
	catAlbum    = 3
	catTrack    = 4
	catPlaylist = 5
	catBPM      = 6
	catRating   = 7
	catYear     = 8
	catLabel    = 10
	catKey      = 12
	catColor    = 15
	catSearch   = 18
	catTime     = 19
	catBitrate  = 20
	catFileName = 21
	catHistory  = 22
)

var dbCategories = map[uint16]dbCategory{
	catGenre: {0x80, "GENRE", 0}, catArtist: {0x81, "ARTIST", 1}, catAlbum: {0x82, "ALBUM", 2}, catTrack: {0x83, "TRACK", 3}, catPlaylist: {0x84, "PLAYLIST", 16},
	catBPM: {0x85, "BPM", 4}, catRating: {0x86, "RATING", 5}, catYear: {0x87, "YEAR", 6}, catLabel: {0x89, "LABEL", 8}, catKey: {0x8b, "KEY", 10},
	catColor: {0x8e, "COLOR", 12}, catSearch: {0x91, "SEARCH", 19}, catTime: {0x92, "TIME", 13}, catBitrate: {0x93, "BITRATE", 14}, catFileName: {0x94, "FILE NAME", 15},
	catHistory: {0x95, "HISTORY", 18},
}

// ourCategories is the main list of a medium that says nothing about it: an Engine library, the streaming songs.
var ourCategories = []uint16{catPlaylist, catTrack, catArtist, catAlbum, catGenre, catKey, catBPM, catRating, catHistory, catSearch}

// keyNames are the keys around the wheel, 1A 1B 2A ... 12B, as a player writes them.
var keyNames = [24]string{"Abm", "B", "Ebm", "F#", "Bbm", "Db", "Fm", "Ab", "Cm", "Eb", "Gm", "Bb", "Dm", "F", "Am", "C", "Em", "G", "Bm", "D", "F#m", "A", "Dbm", "E"}

// namePlace puts names in a player's order when compared: letters, capital or not, before digits, digits before signs, signs before every
// other script.
func namePlace(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 1
		case r >= 'A' && r <= 'Z':
			return r - 'A' + 1
		case r >= '0' && r <= '9':
			return r - '0' + 0x20
		}
		return min(r+0x40, 0x10ffff)
	}, name)
}

// byLabel sorts rows by their texts, in a player's order.
func byLabel(items []dbItem) {
	place := make(map[string]string, len(items))
	for _, i := range items {
		place[i.label] = namePlace(i.label)
	}
	slices.SortStableFunc(items, func(a, b dbItem) int { return cmp.Compare(place[a.label], place[b.label]) })
}

// categories is the main list. On a stick with the DJ's choice it is that choice and nothing else: a CDJ-3000 shows a heading with nothing
// behind it too, and "EMPTY" when it is opened. Our own list, for a medium where nobody has chosen, has only what there is.
func (m *dbMedium) categories(can uint32) []dbItem {
	order, empty := m.lib.Categories, map[uint16]bool{}
	if len(order) == 0 {
		order = ourCategories
		var artist, album, genre, tempo, key, rating bool
		for _, t := range m.tracks {
			artist, album, genre = artist || t.Artist != "", album || t.Album != "", genre || t.Genre != ""
			tempo, key, rating = tempo || t.BPM > 0, key || keyIndex(t.Key) != 0, rating || stars(t) > 0
		}
		empty = map[uint16]bool{catArtist: !artist, catAlbum: !album, catGenre: !genre, catBPM: !tempo, catKey: !key, catRating: !rating, catHistory: len(m.lib.Histories) == 0}
	}
	items := []dbItem{}
	for _, n := range order {
		if c, ours := dbCategories[n]; ours && can&(1<<c.bit) != 0 && !empty[n] {
			items = append(items, heading(uint32(n), c.kind, c.word))
		}
	}
	return items
}

// numbers are the values that songs have, each once, as rows of a kind; up: the lowest first. A song without a value (0) counts only where
// zero is one.
func (m *dbMedium) numbers(kind uint32, up, zero bool, of func(rekordbox.Track) uint32) []dbItem {
	seen, out := map[uint32]bool{}, []dbItem{}
	for _, id := range m.order {
		if n := of(m.tracks[id]); !seen[n] && (n != 0 || zero) {
			seen[n] = true
			out = append(out, dbItem{id: n, kind: kind})
		}
	}
	slices.SortFunc(out, func(a, b dbItem) int {
		if up {
			return cmp.Compare(a.id, b.id)
		}
		return cmp.Compare(b.id, a.id)
	})
	return out
}

func trackGenre(t rekordbox.Track) string { return t.Genre }
func trackLabel(t rekordbox.Track) string { return t.Label }
func trackFile(t rekordbox.Track) string  { return path.Base(t.Path) }
func bitrate(t rekordbox.Track) uint32    { return uint32(max(0, t.Bitrate)) }
func wholeTempo(t rekordbox.Track) uint32 { return uint32(math.Round(t.BPM)) * 100 }
func decade(t rekordbox.Track) uint32     { return year(t) / 10 * 10 }
func year(t rekordbox.Track) uint32       { return uint32(max(0, t.Year)) }
func minutes(t rekordbox.Track) uint32    { return uint32(max(0, t.Duration) / 60) }
func stars(t rekordbox.Track) uint32      { return uint32(min(5, max(0, t.Rating))) }

// withAll puts "ALL" before a choice that is one: of several rows, or of one that leaves songs out.
func withAll(items []dbItem, more bool) []dbItem {
	if len(items) != 1 || more {
		return append([]dbItem{heading(dbAll, 0xa0, "ALL")}, items...)
	}
	return items
}

// beside says whether a song in key goes with the key on the wheel: 0 only that key, 1 the major or minor of the same number too, 2 the keys
// at both sides as well.
func beside(key string, wheel, how uint32) bool {
	n := keyIndex(key)
	if n == 0 || wheel == 0 || wheel > 24 {
		return false
	}
	number, mode, its, itsMode := (wheel-1)/2, (wheel-1)%2, (n-1)/2, (n-1)%2
	switch {
	case n == wheel:
		return true
	case number == its:
		return how >= 1
	}
	return how >= 2 && mode == itsMode && ((its+1)%12 == number || (number+1)%12 == its)
}

// keyChoices are the three rows below a key: how far from it the songs may be, with the names of the keys.
func keyChoices(wheel uint32) []dbItem {
	if wheel == 0 || wheel > 24 {
		return []dbItem{}
	}
	name := func(number, mode uint32) string { return keyNames[number%12*2+mode] }
	number, mode := (wheel-1)/2, (wheel-1)%2
	own := name(number, mode)
	both := own + ", " + name(number, 1-mode)
	all := both + ", " + name(number+11, mode) + ", " + name(number+1, mode)
	items := []dbItem{}
	for how, label := range []string{own, both, all} {
		items = append(items, dbItem{parent: uint32(how), id: wheel, kind: 0xf, label: label})
	}
	return items
}

// byCategory is a list of one of the categories here, ok false for another request.
func (m *dbMedium) byCategory(q dbMessage, wide bool) (items []dbItem, ok bool) {
	by := q.num(1)
	songs := func(keep func(rekordbox.Track) bool) ([]dbItem, bool) {
		return m.songs(m.pick(keep), by, false, wide), true
	}
	is := func(n uint32, name string) bool { return n == dbAll || nameID(name) == n && name != "" }
	switch q.kind {
	case 0x1001:
		return m.names(m.order, 6, trackGenre), true
	case 0x100a:
		return m.names(m.order, 0xe, trackLabel), true
	case 0x1101, 0x110a: // the artists of a genre, of a label
		of := trackGenre
		if q.kind == 0x110a {
			of = trackLabel
		}
		ids := m.pick(func(t rekordbox.Track) bool { return is(q.num(2), of(t)) })
		return withAll(m.names(ids, 7, trackArtist), m.lack(ids, trackArtist)), true
	case 0x1201, 0x120a: // their albums
		of := trackGenre
		if q.kind == 0x120a {
			of = trackLabel
		}
		ids := m.pick(func(t rekordbox.Track) bool { return is(q.num(2), of(t)) && is(q.num(3), t.Artist) })
		return withAll(m.names(ids, 2, trackAlbum), m.lack(ids, trackAlbum)), true
	case 0x1301, 0x130a:
		of := trackGenre
		if q.kind == 0x130a {
			of = trackLabel
		}
		return songs(func(t rekordbox.Track) bool {
			return is(q.num(2), of(t)) && is(q.num(3), t.Artist) && is(q.num(4), t.Album)
		})
	case 0x1006: // whole tempos: 101.25 and 101.33 are one row
		return m.numbers(0xd, true, false, wholeTempo), true
	case 0x1106: // exactly this tempo, or up to six percent beside it
		for n := uint32(0); n <= 6; n++ {
			items = append(items, dbItem{id: n, kind: 0xd})
		}
		return items, true
	case 0x1206:
		tempo := math.Round(float64(q.num(2)) / 100)
		return songs(func(t rekordbox.Track) bool {
			return wholeTempo(t) > 0 && math.Abs(float64(wholeTempo(t)/100)-tempo) <= tempo*float64(min(q.num(3), 6))/100
		})
	case 0x1007:
		return m.numbers(0xa, false, true, stars), true
	case 0x1107:
		return songs(func(t rekordbox.Track) bool { return stars(t) == q.num(2) })
	case 0x1008:
		return m.numbers(0x11, false, false, decade), true
	case 0x1108:
		years := (&dbMedium{tracks: m.tracks, order: m.pick(func(t rekordbox.Track) bool { return decade(t) == q.num(2) })}).numbers(0x11, false, false, year)
		return withAll(years, false), true
	case 0x1208:
		return songs(func(t rekordbox.Track) bool {
			return year(t) != 0 && decade(t) == q.num(2) && (q.num(3) == dbAll || year(t) == q.num(3))
		})
	case 0x100d:
		for id := uint32(1); id <= 8; id++ {
			items = append(items, dbItem{id: id, kind: 0x13 + id, label: m.lib.Colors[id]})
		}
		return items, true
	case 0x110d:
		return songs(func(t rekordbox.Track) bool { return uint32(t.ColorID) == q.num(2) && t.ColorID != 0 })
	case 0x1010:
		return m.numbers(0xb, false, true, minutes), true
	case 0x1110:
		return songs(func(t rekordbox.Track) bool { return minutes(t) == q.num(2) })
	case 0x1011:
		return m.numbers(0x10, false, true, bitrate), true
	case 0x1111:
		return songs(func(t rekordbox.Track) bool { return bitrate(t) == q.num(2) })
	case 0x1012: // what was played, the last evening first
		for _, h := range slices.Backward(m.lib.Histories) {
			items = append(items, dbItem{id: h.ID, kind: 0x24, label: h.Name})
		}
		return items, true
	case 0x1112:
		for _, h := range m.lib.Histories {
			if h.ID == q.num(2) {
				return m.songs(h.Tracks, by, true, wide), true
			}
		}
		return nil, true
	case 0x1013: // the songs by the names of their files
		items = m.songs(m.order, sortDefault, false, wide)
		for i := range items {
			items[i].label = trackFile(m.tracks[items[i].id])
		}
		byLabel(items)
		return items, true
	case 0x1014:
		for i, name := range keyNames {
			items = append(items, dbItem{id: uint32(i + 1), kind: 0xf, label: name})
		}
		return items, true
	case 0x1114:
		return keyChoices(q.num(2)), true
	case 0x1214:
		return songs(func(t rekordbox.Track) bool { return beside(t.Key, q.num(2), q.num(3)) })
	}
	return nil, false
}

// lack: one of these songs has no such name, and only "ALL" leads to it.
func (m *dbMedium) lack(ids []uint32, of func(rekordbox.Track) string) bool {
	return slices.ContainsFunc(ids, func(id uint32) bool { return of(m.tracks[id]) == "" })
}

// find is a search, letter by letter: the artists, the albums and the songs whose name has every word of the text in it.
func (m *dbMedium) find(text string, by uint32, wide bool) []dbItem {
	words := strings.Fields(strings.ToUpper(text))
	if len(words) == 0 {
		return []dbItem{}
	}
	has := func(s string) bool {
		s = strings.ToUpper(s)
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(s, w) })
	}
	named := func(kind uint32, of func(rekordbox.Track) string) []dbItem {
		return m.names(m.pick(func(t rekordbox.Track) bool { return has(of(t)) }), kind, of)
	}
	songs := m.songs(m.pick(func(t rekordbox.Track) bool { return has(t.Title) }), by, false, wide)
	for i := range songs {
		songs[i].kind, songs[i].flags = songs[i].kind&0xffff, 0x0200_0000
	}
	return slices.Concat(named(7, trackArtist), named(2, trackAlbum), songs)
}
