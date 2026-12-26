package prolink

// dbserver client for a computer running rekordbox 7 with LINK on: browse its
// collection and ask where a track's audio file is. Wire shapes follow what
// rekordbox answered to cmd/rbx-probe: one sequential session per asking player,
// its own collection slot 4, track type 1, a 0x0100 teardown at the end.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	rekordboxQueryPort = 12523
	rekordboxPlayer    = 5 // the asking player number when a deck has none of its own (rekordbox accepts 1, 4, 5 and 7, not 41)
	rbxCollection      = 4
	rbxMainMenu        = 1
	rbxDataMenu        = 8
	rbxTimeout         = 5 * time.Second
	rbxChunk           = 64
	rbxMaxRows         = 1 << 16
	rbxMaxBlob         = 16 << 20
)

// Menu row kinds of a rekordbox collection.
const (
	RekordboxFolder   = 1
	RekordboxPlaylist = 8
	rbxPath           = 0
)

// RekordboxItem is one menu row: a track, a playlist or a folder. Second is the row's second
// text, which a track list's sort order turns into the artist, or the tempo and key; Parent is
// then the tempo times 100. Art is a track row's artwork id (0: none).
type RekordboxItem struct {
	Parent, ID, Kind, Art uint32
	Label, Second         string
}

// RekordboxTrack is a row of a track list with its artist, tempo and key. Artist and key are
// empty and BPM 0 where rekordbox has none, or did not say.
type RekordboxTrack struct {
	ID, Art       uint32 // Art: the artwork id for Artwork, 0 when the track has none
	Title, Artist string
	BPM           float64
	Key           string
	DurationMS    int64
	Rating        int // stars, 0 to 5; a computer is only asked for them when a list is sorted by them (Ratings)
	// What a list can be sorted by besides (#579). A player's medium has all four in its export. A computer is asked for
	// genre, comment and the date when a list is sorted by one (Column); rekordbox has no sort order that names the year.
	Genre, Comment string
	Year           int
	Added          string // the day it joined the collection, YYYY-MM-DD
	Album, Label   string // looked at by a search (#580); a computer is asked for them when its collection is read for one
}

// RekordboxLink is one dbserver session with a computer running rekordbox. Not for
// concurrent use: the computer serves one session per asking player at a time.
type RekordboxLink struct {
	c      net.Conn
	r      *bufio.Reader
	tx     uint32
	player byte
	stop   func() bool
}

// DialRekordbox opens a session with the rekordbox computer at ip, asking as the deck's own
// Pro DJ Link player number (0: the deck has none, and 5 is used). Close it when done.
func DialRekordbox(ctx context.Context, ip net.IP, player byte) (*RekordboxLink, error) {
	return dialRekordbox(ctx, ip, rekordboxQueryPort, player)
}

// RekordboxPort asks the computer whether its library is offered. Announcements
// continue with LINK off; a database port is advertised only while LINK is on.
// This query does not open a dbserver session or reserve a player number.
func RekordboxPort(ctx context.Context, ip net.IP) (int, error) {
	return rekordboxPort(ctx, ip, rekordboxQueryPort)
}

func rekordboxPort(ctx context.Context, ip net.IP, queryPort int) (int, error) {
	d := net.Dialer{Timeout: rbxTimeout}
	q, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), strconv.Itoa(queryPort)))
	if err != nil {
		return 0, err
	}
	defer q.Close()
	stop := context.AfterFunc(ctx, func() { q.Close() })
	defer stop()
	_ = q.SetDeadline(time.Now().Add(rbxTimeout))
	var port [2]byte
	_, err = q.Write(append([]byte{0, 0, 0, 15}, "RemoteDBServer\x00"...))
	if err == nil {
		_, err = io.ReadFull(q, port[:])
	}
	if err != nil {
		return 0, err
	}
	n := binary.BigEndian.Uint16(port[:])
	if n == 0 || n == 0xffff {
		return 0, errors.New("prolink: rekordbox does not serve its library (LINK is off)")
	}
	return int(n), nil
}

func dialRekordbox(ctx context.Context, ip net.IP, queryPort int, player byte) (*RekordboxLink, error) {
	if player == 0 {
		player = rekordboxPlayer
	}
	n, err := rekordboxPort(ctx, ip, queryPort)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: rbxTimeout}
	c, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), strconv.Itoa(n)))
	if err != nil {
		return nil, err
	}
	l := &RekordboxLink{c: c, r: bufio.NewReader(c), player: player, stop: context.AfterFunc(ctx, func() { c.Close() })}
	hello := dbNumber(1).appendTo(nil)
	_ = c.SetDeadline(time.Now().Add(rbxTimeout))
	got := make([]byte, len(hello))
	if _, err = c.Write(hello); err == nil {
		_, err = io.ReadFull(l.r, got)
	}
	if err == nil && !bytes.Equal(got, hello) {
		err = errors.New("prolink: rekordbox did not greet back")
	}
	if err == nil {
		var ack dbMessage
		if ack, err = l.exchange(dbMessage{0xfffffffe, 0, []dbField{dbNumber(uint32(player))}}); err == nil && ack.kind != 0x4000 {
			err = fmt.Errorf("prolink: rekordbox refused the session (0x%04x)", ack.kind)
		}
	}
	if err != nil {
		l.stop()
		c.Close()
		return nil, err
	}
	return l, nil
}

// Close ends the session so the computer frees the asking player number at once.
func (l *RekordboxLink) Close() {
	l.stop()
	_ = l.c.SetDeadline(time.Now().Add(250 * time.Millisecond))
	if _, err := l.c.Write((dbMessage{0xfffffffe, 0x0100, nil}).bytes()); err == nil {
		_ = l.c.SetReadDeadline(time.Now().Add(25 * time.Millisecond))
		_, _ = l.c.Read(make([]byte, 1))
	}
	l.c.Close()
}

func (l *RekordboxLink) exchange(m dbMessage) (dbMessage, error) { return l.exchangeMax(m, rbxMaxBlob) }

func (l *RekordboxLink) exchangeMax(m dbMessage, max uint32) (dbMessage, error) {
	_ = l.c.SetDeadline(time.Now().Add(rbxTimeout))
	if _, err := l.c.Write(m.bytes()); err != nil {
		return dbMessage{}, err
	}
	return readDBMessageMax(l.r, max)
}

func (l *RekordboxLink) call(kind uint16, args ...dbField) (dbMessage, error) {
	l.tx++
	return l.exchange(dbMessage{l.tx, kind, args})
}

// where is the first argument of a request: asking player, menu, slot 4, track type 1 (rekordbox).
func (l *RekordboxLink) where(menu byte) uint32 {
	return uint32(l.player)<<24 | uint32(menu)<<16 | rbxCollection<<8 | 1
}

// menu runs a request on the collection's main menu and reads every row it lists.
func (l *RekordboxLink) menu(kind uint16, args ...uint32) ([]RekordboxItem, error) {
	var items []RekordboxItem
	err := l.menuFrom(kind, 0, func(chunk []RekordboxItem) bool { items = append(items, chunk...); return true }, args...)
	return items, err
}

// menuFrom is menu from row from on, handing over a chunk at a time until more says stop.
func (l *RekordboxLink) menuFrom(kind uint16, from int, more func([]RekordboxItem) bool, args ...uint32) error {
	where := l.where(rbxMainMenu)
	fields := []dbField{dbNumber(where)}
	for _, a := range args {
		fields = append(fields, dbNumber(a))
	}
	r, err := l.call(kind, fields...)
	if err != nil {
		return err
	}
	if r.kind != 0x4000 || len(r.args) < 2 {
		return fmt.Errorf("prolink: rekordbox answered 0x%04x to 0x%04x", r.kind, kind)
	}
	count := r.args[1].n
	if count == 0xffffffff { // no results
		count = 0
	}
	count = min(count, rbxMaxRows)
	for off := uint32(from); off < count; off += rbxChunk {
		n := min(count-off, rbxChunk)
		items := make([]RekordboxItem, 0, n)
		h, err := l.call(0x3000, dbNumber(where), dbNumber(off), dbNumber(n), dbNumber(0), dbNumber(count), dbNumber(0))
		if err != nil {
			return err
		}
		if h.kind != 0x4001 {
			return fmt.Errorf("prolink: rekordbox answered 0x%04x to a menu render", h.kind)
		}
		for i := uint32(0); ; i++ {
			_ = l.c.SetReadDeadline(time.Now().Add(rbxTimeout))
			m, err := readDBMessageMax(l.r, rbxMaxBlob)
			if err != nil {
				more(items) // what came is kept
				return err
			}
			if m.kind == 0x4201 {
				break
			}
			if i == n || m.kind != 0x4101 || len(m.args) < 7 || m.args[3].tag != 0x26 {
				more(items)
				return errors.New("prolink: malformed rekordbox menu row")
			}
			clean := func(f dbField) string { return strings.TrimSuffix(strings.TrimPrefix(f.text(), "\ufffa"), "\ufffb") }
			item := RekordboxItem{Parent: m.args[0].n, ID: m.args[1].n, Kind: m.args[6].n, Label: clean(m.args[3])}
			if len(m.args) > 5 && m.args[5].tag == 0x26 {
				item.Second = clean(m.args[5])
			}
			if len(m.args) > 8 {
				item.Art = m.args[8].n
			}
			items = append(items, item)
		}
		if !more(items) {
			break
		}
	}
	return nil
}

// Tracks lists every track of the collection, in rekordbox's own order.
func (l *RekordboxLink) Tracks() ([]RekordboxTrack, error) {
	return l.trackList(0x1004, func(sort uint32) []uint32 { return []uint32{sort} })
}

// Playlists lists the folders and playlists inside folder (0 is the top).
func (l *RekordboxLink) Playlists(folder uint32) ([]RekordboxItem, error) {
	return l.menu(0x1105, 0, folder, 1)
}

// PlaylistTracks lists the tracks of a playlist, in its order.
func (l *RekordboxLink) PlaylistTracks(id uint32) ([]RekordboxTrack, error) {
	return l.trackList(0x1105, func(sort uint32) []uint32 { return []uint32{sort, id, 0} })
}

// rbxColumns are the sort orders that give track rows a second text. rekordbox names the
// column in the high byte of the row's kind: 0x0704 title and artist (sort 2), 0x0d04 title and
// tempo (sort 4: second text "126.0 bpm - Cm", and the row's Parent is 12600). Sorted by key
// (12) it only says the same again, "Cm - 126.0 bpm", so the tempo order gives both.
var rbxColumns = []struct {
	sort, kind uint32
	set        func(*RekordboxTrack, RekordboxItem)
}{
	{2, 0x07, func(t *RekordboxTrack, r RekordboxItem) { t.Artist = r.Second }},
	{4, 0x0d, func(t *RekordboxTrack, r RekordboxItem) {
		t.BPM = float64(r.Parent) / 100
		_, key, _ := strings.Cut(r.Second, " - ")
		t.Key = strings.TrimSpace(key)
	}},
	{8, 0x0b, func(t *RekordboxTrack, r RekordboxItem) { t.DurationMS = int64(r.Parent) * 1000 }},
}

// trackList asks a track list in the plain order, then with the artist, tempo/key and duration
// columns, and joins the rows by track id: three more requests per
// list, never one per row. Those orders reorder the rows (by artist, by tempo), so the plain
// order is the result's order.
func (l *RekordboxLink) trackList(kind uint16, args func(sort uint32) []uint32) ([]RekordboxTrack, error) {
	plain, err := l.menu(kind, args(0)...)
	tracks := make([]RekordboxTrack, len(plain))
	at := map[uint32][]int{} // a playlist may hold a track twice
	for i, it := range plain {
		tracks[i] = RekordboxTrack{ID: it.ID, Art: it.Art, Title: it.Label}
		at[it.ID] = append(at[it.ID], i)
	}
	if err != nil || len(plain) == 0 {
		return tracks, err
	}
	for _, c := range rbxColumns {
		rows, err := l.menu(kind, args(c.sort)...)
		for _, r := range rows {
			if r.Kind>>8 == c.kind {
				for _, i := range at[r.ID] {
					c.set(&tracks[i], r)
				}
			}
		}
		if err != nil {
			return tracks, err
		}
	}
	return tracks, nil
}

// Ratings are the stars (1 to 5) of a playlist's tracks, or of the whole collection's, by track id.
// The order "by rating" (sort 5) names them in the row's Parent, as the tempo order does with the
// tempo; the high byte of the row's kind is 0x0a.
func (l *RekordboxLink) Ratings(playlist uint32, collection bool) (map[uint32]int, error) {
	kind, args := uint16(0x1105), []uint32{5, playlist, 0}
	if collection {
		kind, args = 0x1004, []uint32{5}
	}
	rows, err := l.menu(kind, args...)
	stars := map[uint32]int{}
	for _, r := range rows {
		if r.Kind>>8 == 0x0a && r.Parent >= 1 && r.Parent <= 5 {
			stars[r.ID] = int(r.Parent)
		}
	}
	return stars, err
}

// rbxSortColumns are the values of a list's rows that rekordbox gives as the second text of a sort order, asked for
// only when a list is sorted by one: the genre (order 6, the row kind's high byte 0x06), the comment (7, 0x23) and
// the date the track was added (17, 0x2e).
var rbxSortColumns = map[string]struct{ sort, kind uint32 }{
	"genre":        {6, 0x06},
	"comment":      {7, 0x23},
	"dateImported": {0x11, 0x2e},
}

// Column is one of those values ("genre", "comment" or "dateImported") for every track of a playlist, or of the whole
// collection, by track id. Tracks without one are not in the map.
func (l *RekordboxLink) Column(playlist uint32, collection bool, column string) (map[uint32]string, error) {
	c, ok := rbxSortColumns[column]
	if !ok {
		return nil, fmt.Errorf("prolink: rekordbox has no sort order for %q", column)
	}
	kind, args := uint16(0x1105), []uint32{c.sort, playlist, 0}
	if collection {
		kind, args = 0x1004, []uint32{c.sort}
	}
	rows, err := l.menu(kind, args...)
	values := map[uint32]string{}
	for _, r := range rows {
		if (r.Kind&0xffff)>>8 == c.kind && r.Second != "" {
			values[r.ID] = r.Second
		}
	}
	return values, err
}

// Path asks where a track's audio file is on the computer.
func (l *RekordboxLink) Path(id uint32) (string, error) {
	rows, err := l.menu(0x2102, id)
	for _, r := range rows {
		if r.Kind&0xffff == rbxPath && r.Label != "" {
			return r.Label, nil
		}
	}
	if err == nil {
		err = errors.New("prolink: rekordbox gave no file path for the track")
	}
	return "", err
}

// Metadata lists a track's facts as rows: kind 4 title, 7 artist, 2 album, 0xb length in
// seconds, 0xd tempo times 100, 0xf key.
func (l *RekordboxLink) Metadata(id uint32) ([]RekordboxItem, error) { return l.menu(0x2002, id) }

// blob asks for analysis data, which rekordbox answers as: request, status (0 ok, 50 none),
// length, bytes. nil means it has none for the track.
func (l *RekordboxLink) blob(kind, replyKind uint16, menu byte, args ...uint32) ([]byte, error) {
	fields := []dbField{dbNumber(l.where(menu))}
	for _, a := range args {
		fields = append(fields, dbNumber(a))
	}
	r, err := l.call(kind, fields...)
	if err != nil {
		return nil, err
	}
	if r.tx != l.tx || r.kind != replyKind || len(r.args) < 4 ||
		r.args[0].tag != 0x11 || r.args[0].n != uint32(kind) ||
		r.args[1].tag != 0x11 || r.args[2].tag != 0x11 ||
		r.args[3].tag != 0x14 || r.args[2].n != uint32(len(r.args[3].data)) {
		return nil, fmt.Errorf("prolink: malformed rekordbox reply 0x%04x to 0x%04x", r.kind, kind)
	}
	if r.args[1].n != 0 {
		return nil, nil
	}
	return r.args[3].data, nil
}

// RekordboxArtMax bounds a cover: a reply declaring more is refused before it is read.
const RekordboxArtMax = 512 << 10

// Artwork is the picture with artwork id art (0x2003), as rekordbox stores it: JPEG as a rule.
// The reply is 0x4002 to this request: request kind, status (0 ok), length, bytes. nil when
// rekordbox has none.
func (l *RekordboxLink) Artwork(art uint32) ([]byte, error) {
	l.tx++
	r, err := l.exchangeMax(dbMessage{l.tx, 0x2003, []dbField{dbNumber(l.where(rbxDataMenu)), dbNumber(art)}}, RekordboxArtMax)
	if err != nil {
		return nil, err
	}
	if r.tx != l.tx || r.kind != 0x4002 || len(r.args) < 4 ||
		r.args[0].tag != 0x11 || r.args[0].n != 0x2003 ||
		r.args[1].tag != 0x11 || r.args[2].tag != 0x11 ||
		r.args[3].tag != 0x14 || r.args[2].n != uint32(len(r.args[3].data)) {
		return nil, fmt.Errorf("prolink: malformed rekordbox artwork reply 0x%04x", r.kind)
	}
	if r.args[1].n != 0 {
		return nil, nil
	}
	return r.args[3].data, nil
}

// BeatGrid is the track's beat grid, as 0x2204 gives it.
func (l *RekordboxLink) BeatGrid(id uint32) ([]byte, error) {
	return l.blob(0x2204, 0x4602, rbxDataMenu, id)
}

// WaveformPreview is the track's overview waveform (0x2004).
func (l *RekordboxLink) WaveformPreview(id uint32) ([]byte, error) {
	return l.blob(0x2004, 0x4402, rbxDataMenu, 4, id, 0)
}

// WaveformDetail is the track's scrolling waveform (0x2904).
func (l *RekordboxLink) WaveformDetail(id uint32) ([]byte, error) {
	return l.blob(0x2904, 0x4a02, rbxMainMenu, id, 0)
}

// Cues are the track's memory and hot cues (0x2104), CuesExtended their coloured form (0x2b04).
func (l *RekordboxLink) Cues(id uint32) ([]byte, error) {
	return l.blob(0x2104, 0x4702, rbxDataMenu, id)
}
func (l *RekordboxLink) CuesExtended(id uint32) ([]byte, error) {
	return l.blob(0x2b04, 0x4e02, rbxDataMenu, id, 0)
}

// Analysis is one tag of the track's ANLZ files, e.g. ("PWV5", "EXT"): 0x2c04 hands the
// tag out alone, in the file's own byte layout.
func (l *RekordboxLink) Analysis(id uint32, tag, file string) ([]byte, error) {
	le := func(s string) uint32 { return binary.LittleEndian.Uint32(append([]byte(s), 0, 0, 0, 0)[:4]) }
	return l.blob(0x2c04, 0x4f02, rbxMainMenu, id, le(tag), le(file))
}
