package prolink

// One player's conversation with our dbserver. There are two dialects. A CDJ-2000 introduces itself with one number (its own) and
// pads every list of field kinds to twelve; a CDJ-3000 sends two (its own and 0x14), names exactly the fields it sends, asks for the
// rows of a list with eight numbers instead of six, and reads rows of sixteen fields instead of twelve. The second is what a real
// CDJ-3000 said to rekordbox 7.2.11 (testdata/cdj3000-session.json, recorded by the rbxport project), the first what two
// CDJ-2000nexus said to each other (testdata/captured-load.json).
//
// A player waits for the answer to a request before it sends the next one, and shows "Waiting.." meanwhile. So every request gets an
// answer, also one we do not know, except those that a player only announces.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

type dbSession struct {
	s          *DBServer
	c          net.Conn
	player     byte
	introduced bool
	wide       bool // the dialect of a CDJ-3000
	menus      map[uint32][]dbItem
	order      []uint32 // the menus, the one used longest ago first
	refused    map[uint16]bool
}

const (
	dbMenusKept    = 12               // a CDJ-3000 keeps a list open in six places, and we have two slots
	dbHelloWait    = 10 * time.Second // between connecting and the greeting
	dbWriteWait    = 30 * time.Second
	dbSlowAnswer   = 2 * time.Second
	dbNoData       = 0x32       // the state of an answer without data, to a CDJ-3000
	dbNothingFound = 0xffffffff // the number of rows for a song that does not exist
)

func (s *DBServer) serve(c net.Conn, port uint16) {
	_ = c.SetDeadline(time.Now().Add(dbHelloWait))
	r := bufio.NewReader(c)
	first, err := r.Peek(5)
	if err != nil {
		return
	}
	if bytes.Equal(first, []byte{0, 0, 0, 15, 'R'}) {
		q := make([]byte, 19)
		if _, err := io.ReadFull(r, q); err != nil || string(q[4:]) != "RemoteDBServer\x00" {
			return
		}
		if s.number() == 0 {
			linkNote("a player asked for our library while we have no player number yet")
			return
		}
		_, _ = c.Write(binary.BigEndian.AppendUint16(nil, port))
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second)) // the player hangs up first, as it does with another player
		_, _ = r.Peek(1)
		return
	}
	f, err := readDBField(r)
	if err != nil || f.tag != 0x11 || f.n != 1 {
		linkNote("another player speaks a form of Pro DJ Link that EngineX does not know (library, first bytes % x); hung up", first)
		noteUnknownForm()
		return
	}
	if _, err := c.Write(f.appendTo(nil)); err != nil {
		return
	}
	d := &dbSession{s: s, c: c, menus: map[uint32][]dbItem{}, refused: map[uint16]bool{}}
	for {
		// A player opens this connection when it finds us and keeps it between one touch of its browser and the next, for hours. If we
		// hang up, the list it shows is gone. One that vanished without a word is found by TCP's own keep-alive.
		_ = c.SetDeadline(time.Time{})
		m, err := readDBMessage(r)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				linkNote("player %d: the library connection broke off: %s", d.player, linkErr(err))
			}
			return
		}
		began := time.Now()
		_ = c.SetWriteDeadline(began.Add(dbWriteWait))
		if s.number() == 0 {
			linkNote("player %d asked 0x%04x while we have no player number; hung up", d.player, m.kind)
			return
		}
		if m.kind == 0x0100 {
			return
		}
		if err := d.answer(m); err != nil {
			if errors.Is(err, errHangUp) {
				return
			}
			linkNote("player %d went away while its request 0x%04x was open (%s)", d.player, m.kind, linkErr(err))
			return
		}
		if took := time.Since(began); took > dbSlowAnswer {
			linkNote("the answer to 0x%04x took %.1f s", m.kind, took.Seconds())
		}
	}
}

var errHangUp = errors.New("prolink: not a player's request")

// send writes the answers to one request in one go.
func (d *dbSession) send(answers ...dbMessage) error {
	var b []byte
	for _, a := range answers {
		b = append(b, a.wire(d.wide)...)
		if len(b) > 32<<10 {
			if _, err := d.c.Write(b); err != nil {
				return err
			}
			_ = d.c.SetWriteDeadline(time.Now().Add(dbWriteWait))
			b = b[:0]
		}
	}
	if len(b) == 0 {
		return nil
	}
	_, err := d.c.Write(b)
	return err
}

func (d *dbSession) number(m dbMessage, kind uint16, args ...uint32) error {
	a := dbMessage{tx: m.tx, kind: kind}
	for _, n := range args {
		a.args = append(a.args, dbNumber(n))
	}
	return d.send(a)
}

// num is a number of the request, 0 where it has none.
func (m dbMessage) num(i int) uint32 {
	if i < len(m.args) && m.args[i].tag == 0x11 {
		return m.args[i].n
	}
	return 0
}

// refuse answers what we do not know, and says so in the log once.
func (d *dbSession) refuse(m dbMessage) error {
	if !d.refused[m.kind] {
		d.refused[m.kind] = true
		linkNote("player %d asked 0x%04x with %d fields, answered as \"not available\"", d.player, m.kind, len(m.args))
	}
	if m.kind >= 0x1000 && m.kind < 0x2000 { // a list: there is nothing in it
		d.keep(m.num(0), nil)
		return d.number(m, 0x4000, uint32(m.kind), 0)
	}
	return d.number(m, 0x4003, uint32(m.kind))
}

func (d *dbSession) answer(m dbMessage) error {
	if m.kind == 0 {
		if n := m.num(0); len(m.args) == 0 || m.args[0].tag != 0x11 || n < 1 || n > 6 {
			linkNote("a player introduced itself as number %d with %d fields; hung up", n, len(m.args))
			return errHangUp
		}
		d.introduced, d.player, d.wide = true, byte(m.num(0)), len(m.args) > 1
		linkNote("player %d opened our library (%d-field greeting)", d.player, len(m.args))
		if d.wide {
			return d.number(m, 0, uint32(d.s.number()), m.num(1))
		}
		return d.number(m, 0x4000, 0, uint32(d.s.number()))
	}
	if !d.introduced {
		linkNote("a player asked 0x%04x before it introduced itself; hung up", m.kind)
		return errHangUp
	}
	switch m.kind {
	case 0x0001, 0x2005, 0x2205, 0x3001, 0x3101, 0x3201, 0x3203, 0x3503:
		return nil // told us, not asked: a player that gets an answer here takes it for the answer to its next request
	case 0x3007: // which songs are to be filtered out, when the connection opens
		if len(m.args) == 0 {
			return d.number(m, 0x4000)
		}
		return d.number(m, 0x4000, uint32(m.kind), 0)
	case 0x3e03: // are we rekordbox for phones, and what is our name there
		return d.send(dbMessage{m.tx, 0x4b02, []dbField{dbNumber(uint32(m.kind)), dbNumber(0), dbNumber(2), dbString("")}})
	case 0x3006: // the account for KUVO, asked for after a song was loaded: without an answer the player's browser stands still
		return d.send(dbMessage{m.tx, 0x4d02, []dbField{dbNumber(uint32(m.kind)), dbNumber(0), dbNumber(160), {tag: 0x14, data: make([]byte, 160)}}})
	case 0x3303: // what kind of library: one with a database
		return d.number(m, 0x4000, uint32(m.kind), 1)
	case 0x3b03, 0x3402, 0x3903, 0x2804: // has it been played, two notices, the grid's shift
		return d.number(m, 0x4000, uint32(m.kind), 0)
	case 0x2705: // save a cue: our library is read only. After any other "no" a CDJ-3000 sends the cue again, for ever.
		return d.send(dbMessage{m.tx, 0x4e02, []dbField{dbNumber(uint32(m.kind)), dbNumber(dbNoData), dbNumber(0), {tag: 0x14}, dbNumber(0)}})
	case 0x2105:
		return d.send(dbMessage{m.tx, 0x4702, []dbField{dbNumber(uint32(m.kind)), dbNumber(dbNoData), dbNumber(0), {tag: 0x14}, dbNumber(36),
			dbNumber(0), dbNumber(0), dbNumber(0), {tag: 0x14}}})
	case 0x2107, 0x2605, 0x3002, 0x3102, 0x3202: // rating, grid, tag list: not changed
		return d.number(m, 0x4000, uint32(m.kind), 1)
	case 0x3a03: // our keys have the new numbers
		return d.number(m, 0x4000, uint32(m.kind), min(m.num(1), 24))
	}
	where := m.num(0)
	if len(m.args) == 0 || m.args[0].tag != 0x11 || byte(where>>16) > 0x0f || byte(where>>24) != d.player || byte(where) != 1 || d.s.medium(byte(where>>8)) == nil {
		if d.refused[m.kind] {
			return d.number(m, 0x4003, uint32(m.kind))
		}
		d.refused[m.kind] = true
		linkNote("player %d asked 0x%04x of slot %d, track type %d: nothing there", d.player, m.kind, byte(where>>8), byte(where))
		return d.number(m, 0x4003, uint32(m.kind))
	}
	switch m.kind {
	case 0x3000:
		return d.render(m)
	case 0x3100: // where a row stands in the list shown there
		at := slices.IndexFunc(d.menus[where], func(i dbItem) bool { return i.id == m.num(1) })
		return d.number(m, 0x4000, uint32(m.kind), uint32(max(at, 0)))
	case 0x3008, 0x3d03:
		n := uint32(0)
		if t, ok := d.s.medium(byte(where >> 8)).tracks[m.num(1)]; ok {
			if n = keyIndex(t.Key); m.kind == 0x3008 {
				n = uint32(math.Round(t.BPM * 100))
			}
		}
		return d.number(m, 0x4000, uint32(m.kind), n)
	}
	if a, ok := d.s.analysisReply(m, d.wide); ok {
		return d.send(a)
	}
	items, err := d.s.list(m, d.wide)
	switch {
	case errors.Is(err, errNoSuchTrack):
		d.keep(where, nil)
		return d.number(m, 0x4000, uint32(m.kind), dbNothingFound)
	case err != nil:
		return d.refuse(m)
	}
	d.keep(where, items)
	return d.number(m, 0x4000, uint32(m.kind), uint32(len(items)))
}

// keep holds a list until its rows are asked for. Each place on the player's screen (main list, second column, song info) has its own.
func (d *dbSession) keep(where uint32, items []dbItem) {
	if items == nil {
		items = []dbItem{}
	}
	d.order = append(slices.DeleteFunc(d.order, func(k uint32) bool { return k == where }), where)
	d.menus[where] = items
	if len(d.order) > dbMenusKept {
		delete(d.menus, d.order[0])
		d.order = d.order[1:]
	}
}

// render sends the rows of the list that was asked for last at that place: from, how many, and more numbers we have no use for.
func (d *dbSession) render(m dbMessage) error {
	items, there := d.menus[m.num(0)]
	if !there && !d.wide {
		return d.refuse(m)
	}
	from := min(uint64(m.num(1)), uint64(len(items)))
	to := min(from+uint64(max(m.num(2), 1)), uint64(len(items)))
	out := make([]dbMessage, 0, to-from+2)
	out = append(out, dbMessage{m.tx, 0x4001, []dbField{dbNumber(1), dbNumber(uint32(from))}})
	for _, item := range items[from:to] {
		out = append(out, dbMessage{m.tx, 0x4101, item.row(d.wide)})
	}
	return d.send(append(out, dbMessage{tx: m.tx, kind: 0x4201})...)
}

// keyIndex is a key's place on the wheel as players count it: 1A is 1, 1B is 2, up to 24 for 12B, 0 for none.
func keyIndex(key string) uint32 {
	n, mode, ok := enginedb.Camelot(key)
	if !ok {
		return 0
	}
	return uint32(2*n-1) + uint32(mode-'A')
}

// The orders a player can ask for; the number is also a category's in the root menu.
const (
	sortDefault = 0
	sortTitle   = 1
	sortArtist  = 2
	sortAlbum   = 3
	sortBPM     = 4
	sortRating  = 5
	sortKey     = 0xc
)

const dbAll = 0xffffffff // "every album", "every artist"

// heading is a word of the player's own, which it shows in its own language.
func heading(id, kind uint32, word string) dbItem {
	return dbItem{id: id, kind: kind, label: "\ufffa" + word + "\ufffb"}
}

// songs are rows of a list, in the order asked for, with what they are sorted by beside the title. listed: they are the songs of a
// playlist, an artist or an album, not of the whole library.
func (m *dbMedium) songs(ids []uint32, by uint32, listed, wide bool) []dbItem {
	type row struct {
		dbItem
		t rekordbox.Track
	}
	rows := make([]row, 0, len(ids))
	for i, id := range ids {
		if t, ok := m.tracks[id]; ok {
			item := m.item(t, uint32(i+1))
			if !listed && wide {
				item.flags, item.position = 0, 0
			}
			item.column(t, by)
			rows = append(rows, row{item, t})
		}
	}
	order := func(less func(a, b rekordbox.Track) bool) {
		slices.SortStableFunc(rows, func(a, b row) int {
			switch {
			case less(a.t, b.t):
				return -1
			case less(b.t, a.t):
				return 1
			}
			return 0
		})
	}
	text := func(of func(rekordbox.Track) string) {
		order(func(a, b rekordbox.Track) bool { return strings.ToUpper(of(a)) < strings.ToUpper(of(b)) })
	}
	switch by {
	case sortTitle:
		text(func(t rekordbox.Track) string { return t.Title })
	case sortArtist:
		text(func(t rekordbox.Track) string { return t.Artist })
	case sortAlbum:
		text(func(t rekordbox.Track) string { return t.Album })
	case sortBPM:
		order(func(a, b rekordbox.Track) bool { return a.BPM < b.BPM })
	case sortRating:
		order(func(a, b rekordbox.Track) bool { return a.Rating > b.Rating })
	case sortKey:
		order(func(a, b rekordbox.Track) bool { return keyIndex(a.Key) < keyIndex(b.Key) })
	}
	out := make([]dbItem, len(rows))
	for i := range rows {
		out[i] = rows[i].dbItem
	}
	return out
}

// column puts what a list is sorted by into the second column; its number stands in the row's first field, its kind above the row's.
func (i *dbItem) column(t rekordbox.Track, by uint32) {
	tempo := ""
	if t.BPM > 0 {
		tempo = fmt.Sprintf("%.1f bpm", t.BPM)
	}
	both := func(a, b string) string {
		if a == "" || b == "" {
			return a + b
		}
		return a + " - " + b
	}
	switch by {
	case sortAlbum:
		i.kind, i.parent, i.secondary = 0x0204, nameID(t.Album), t.Album
	case sortBPM:
		i.kind, i.parent, i.secondary = 0x0d04, i.bpm, both(tempo, t.Key)
	case sortRating:
		i.kind, i.parent, i.secondary = 0x0a04, uint32(min(5, max(0, t.Rating))), ""
	case sortKey:
		i.kind, i.parent, i.secondary = 0x0f04, i.keyID, both(t.Key, tempo)
	default:
		i.kind, i.parent, i.secondary = 0x0704, nameID(t.Artist), t.Artist
	}
}

// names are the artists or albums of songs as rows, each once, by name.
func (m *dbMedium) names(ids []uint32, kind uint32, of func(rekordbox.Track) string) []dbItem {
	seen := map[string]bool{}
	var out []dbItem
	for _, id := range ids {
		t := m.tracks[id]
		name := of(t)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		item := dbItem{id: nameID(name), kind: kind, label: name}
		if kind == 2 {
			item.art = m.artID(t.ArtworkPath)
		}
		out = append(out, item)
	}
	slices.SortStableFunc(out, func(a, b dbItem) int { return strings.Compare(strings.ToUpper(a.label), strings.ToUpper(b.label)) })
	return out
}

func trackArtist(t rekordbox.Track) string { return t.Artist }
func trackAlbum(t rekordbox.Track) string  { return t.Album }

// pick are the library's songs, by title, for which keep says yes.
func (m *dbMedium) pick(keep func(rekordbox.Track) bool) []uint32 {
	out := []uint32{}
	for _, id := range m.order {
		if keep(m.tracks[id]) {
			out = append(out, id)
		}
	}
	return out
}

// list is the menu a request asks for.
func (s *DBServer) list(m dbMessage, wide bool) ([]dbItem, error) {
	med := s.medium(byte(m.num(0) >> 8))
	if med == nil {
		return nil, fmt.Errorf("prolink: no medium for dbserver query 0x%04x", m.kind)
	}
	by := m.num(1)
	if med.memory && m.kind < 0x2000 {
		return nil, fmt.Errorf("prolink: the drive of dbserver query 0x%04x is gone", m.kind)
	}
	switch m.kind {
	case 0x1000: // the categories; the player says with one bit each which it can open
		all := []struct {
			dbItem
			bit uint
		}{{heading(5, 0x84, "PLAYLIST"), 16}, {heading(4, 0x83, "TRACK"), 3}, {heading(2, 0x81, "ARTIST"), 1}, {heading(3, 0x82, "ALBUM"), 2}, {heading(0x12, 0x91, "SEARCH"), 19}}
		can := uint32(0xffffffff)
		if len(m.args) > 2 {
			can = m.num(2)
		}
		items := []dbItem{}
		for _, c := range all {
			if can&(1<<c.bit) != 0 {
				items = append(items, c.dbItem)
			}
		}
		return items, nil
	case 0x1400: // the orders of a list of songs
		return []dbItem{heading(sortDefault, 0xa1, "DEFAULT"), heading(sortTitle, 0xa2, "ALPHABET"), heading(sortArtist, 0x81, "ARTIST"), heading(sortAlbum, 0x82, "ALBUM"),
			heading(sortBPM, 0x85, "BPM"), heading(sortRating, 0x86, "RATING"), heading(sortKey, 0x8b, "KEY")}, nil
	case 0x1004: // every song
		return med.songs(med.order, by, false, wide), nil
	case 0x1200: // the same, or the one song that was found by a search
		if id := m.num(2); id != 0 {
			return med.songs([]uint32{id}, by, false, wide), nil
		}
		return med.songs(med.order, by, false, wide), nil
	case 0x1002:
		return med.names(med.order, 7, trackArtist), nil
	case 0x1003:
		return med.names(med.order, 2, trackAlbum), nil
	case 0x1102: // an artist's albums
		songs := med.pick(func(t rekordbox.Track) bool { return nameID(t.Artist) == m.num(2) })
		albums := med.names(songs, 2, trackAlbum)
		if len(albums) != 1 || slices.ContainsFunc(songs, func(id uint32) bool { return med.tracks[id].Album == "" }) {
			albums = append([]dbItem{heading(dbAll, 0xa0, "ALL")}, albums...)
		}
		return albums, nil
	case 0x1103: // an album's songs
		return med.songs(med.pick(func(t rekordbox.Track) bool { return t.Album != "" && nameID(t.Album) == m.num(2) }), by, true, wide), nil
	case 0x1202: // an artist's songs, of one album or of all
		return med.songs(med.pick(func(t rekordbox.Track) bool {
			return (m.num(2) == dbAll || nameID(t.Artist) == m.num(2)) && (m.num(3) == dbAll || nameID(t.Album) == m.num(3))
		}), by, true, wide), nil
	case 0x1300, 0x1500: // search, letter by letter
		text := ""
		for _, f := range m.args[1:] {
			if f.tag == 0x26 {
				text = strings.ToUpper(strings.TrimSpace(f.text()))
			}
		}
		if text == "" {
			return []dbItem{}, nil
		}
		return med.songs(med.pick(func(t rekordbox.Track) bool {
			return strings.Contains(strings.ToUpper(t.Title), text) || strings.Contains(strings.ToUpper(t.Artist), text) || strings.Contains(strings.ToUpper(t.Album), text)
		}), by, false, wide), nil
	case 0x1105:
		return s.playlist(med, m.num(2), by, m.num(3) != 0, wide)
	case 0x2002, 0x2102, 0x2602:
		t, ok := med.tracks[m.num(1)]
		if !ok {
			return nil, errNoSuchTrack
		}
		if m.kind == 0x2102 {
			if med.slot == slotSD {
				if !s.Streams.Loading(t.ID, streamLoadWait) {
					return nil, fmt.Errorf("prolink: a song did not come from its source")
				}
				if med = s.medium(slotSD); med == nil {
					return nil, fmt.Errorf("prolink: the songs are gone")
				}
				if t, ok = med.tracks[t.ID]; !ok {
					return nil, fmt.Errorf("prolink: the song is gone")
				}
			}
			return med.fileInfo(t, wide), nil
		}
		if m.kind == 0x2602 {
			return med.deliveryInfo(t), nil
		}
		return med.info(t, wide), nil
	}
	return nil, fmt.Errorf("prolink: unavailable dbserver query 0x%04x", m.kind)
}

var errNoSuchTrack = errors.New("prolink: no such track")

// playlist is what is in a folder (0 is the top), or the songs of a list.
func (s *DBServer) playlist(med *dbMedium, id, by uint32, folder, wide bool) ([]dbItem, error) {
	items := []dbItem{}
	if folder {
		if s.Streams != nil && med.slot == slotSD {
			s.Streams.Opened(id, 0) // the list that was open before is not any more
		}
		for _, p := range med.lib.Playlists {
			if p.ParentID != id {
				continue
			}
			kind := uint32(8)
			if p.Folder {
				kind = 1
			}
			items = append(items, dbItem{parent: id, id: p.ID, kind: kind, label: p.Name})
			if wide {
				items[len(items)-1].parent, items[len(items)-1].position = 0, uint32(len(items))
			}
		}
		return items, nil // nothing in it, or it is gone: an empty list, which a player shows as such
	}
	if s.Streams != nil && med.slot == slotSD {
		s.Streams.Opened(id, streamListWait)
		if med = s.medium(slotSD); med == nil {
			return items, nil
		}
	}
	for _, p := range med.lib.Playlists {
		if p.ID == id && !p.Folder {
			return med.songs(p.Tracks, by, true, wide), nil
		}
	}
	return items, nil
}

// fileInfo is what a player asks first when it loads a song: how to play it and where the file is. Six rows between two CDJ-2000nexus,
// a seventh with the key for a CDJ-3000.
func (m *dbMedium) fileInfo(t rekordbox.Track, wide bool) []dbItem {
	keyID, _ := m.keyID(t.Key)
	first := dbItem{id: audioKind(t.Path), kind: 4}
	if wide {
		first = dbItem{parent: 1, id: audioKind(t.Path), kind: 0x2304, last: 0x100, keyIndex: keyIndex(t.Key), keyID: keyID, keyName: t.Key, bpm: tempo100(t)}
	}
	rows := []dbItem{first, {id: seconds(t), kind: 0xb}, {id: tempo100(t), kind: 0xd}, {id: t.ID, kind: 0x23, label: t.Comment},
		{parent: uint32(min(t.FileSize, math.MaxUint32)), id: t.ID, kind: 0, label: t.Path}, {id: 1, kind: 0x2f}}
	if wide {
		rows = append(rows, dbItem{id: keyID, kind: 0xf, label: t.Key})
	}
	return rows
}

func seconds(t rekordbox.Track) uint32  { return uint32(math.Round(t.Duration)) }
func tempo100(t rekordbox.Track) uint32 { return uint32(math.Round(t.BPM * 100)) }

// audioKind is rekordbox's number for a kind of file; a player picks its decoder by it.
func audioKind(path string) uint32 {
	switch strings.ToLower(path[strings.LastIndexByte(path, '.')+1:]) {
	case "m4a", "mp4", "aac":
		return 4
	case "flac":
		return 5
	case "wav":
		return 0xb
	case "aif", "aiff":
		return 0xc
	}
	return 1
}

// info is a song's facts: ten rows between two CDJ-2000nexus, sixteen for a CDJ-3000.
func (m *dbMedium) info(t rekordbox.Track, wide bool) []dbItem {
	keyID, _ := m.keyID(t.Key)
	title := dbItem{parent: 1, id: t.ID, kind: 4, label: t.Title, flags: 0x0100_0000, art: m.artID(t.ArtworkPath), last: 0x100}
	artist, album := dbItem{parent: 1, kind: 7, label: t.Artist}, dbItem{parent: 1, kind: 2, label: t.Album}
	length, tempo := dbItem{kind: 0xb, id: seconds(t)}, dbItem{kind: 0xd, id: tempo100(t)}
	comment, key := dbItem{id: t.ID, kind: 0x23, label: t.Comment}, dbItem{parent: 1, id: keyID, kind: 0xf, label: t.Key}
	rating, color, genre := dbItem{kind: 0xa, id: uint32(min(5, max(0, t.Rating)))}, dbItem{kind: 0x13}, dbItem{parent: 1, kind: 6, label: t.Genre}
	if !wide {
		return []dbItem{title, artist, album, length, tempo, comment, key, rating, color, genre}
	}
	title = m.item(t, 0)
	title.flags = 0
	title.column(t, sortDefault)
	artist.id, album.id, genre.parent = nameID(t.Artist), nameID(t.Album), 0
	if t.ColorID > 0 && t.ColorID <= 8 {
		color.id, color.kind = uint32(t.ColorID), 0x13+uint32(t.ColorID)
	}
	return []dbItem{title, artist, album, length, tempo, key, rating, color, genre, {parent: 1, id: t.ID, kind: 0x2e}, comment,
		{kind: 0x10, id: uint32(max(0, t.Bitrate))}, {kind: 0x11, id: uint32(max(0, t.Year))}, {kind: 0xe, label: t.Label}, {kind: 0x28, label: t.Composer}, {kind: 0x29, label: t.Remixer}}
}

// deliveryInfo is what a player would tell KUVO about the song it loaded; it asks for it after 0x3006.
func (m *dbMedium) deliveryInfo(t rekordbox.Track) []dbItem {
	keyID, _ := m.keyID(t.Key)
	return []dbItem{{kind: 0x36}, {id: nameID(t.Artist), label: t.Artist, kind: 7}, {id: keyID, kind: 0xf}, {id: seconds(t), kind: 0xb},
		{parent: t.ID, id: t.ID, label: t.Title, kind: 4, flags: 0x0100_0000, art: m.artID(t.ArtworkPath), last: 0x100, bpm: tempo100(t)},
		{id: t.ID, label: t.Comment, kind: 0x23}, {kind: 2}, {id: tempo100(t), kind: 0xd}, {id: t.ID, kind: 0x37}, {kind: 0xe}, {id: audioKind(t.Path), kind: 0x12},
		{label: t.Genre, kind: 6}, {parent: t.ID, kind: 0x4f, art: 1}}
}
