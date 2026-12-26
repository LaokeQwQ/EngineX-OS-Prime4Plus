package prolink

// Read-only dbserver subset for browsing one USB export. Wire references:
// https://djl-analysis.deepsymmetry.org/djl-analysis/track_metadata.html
// https://djl-analysis.deepsymmetry.org/djl-analysis/menus.html

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

const dbMagic uint32 = 0x872349ae

type dbField struct {
	tag  byte
	n    uint32
	data []byte
}

func dbNumber(n uint32) dbField { return dbField{tag: 0x11, n: n} }
func dbString(s string) dbField {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*(len(u)+1))
	for i, n := range u {
		binary.BigEndian.PutUint16(b[2*i:], n)
	}
	return dbField{tag: 0x26, data: b}
}
func (f dbField) text() string {
	u := make([]uint16, len(f.data)/2)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(f.data[2*i:])
	}
	return strings.TrimSuffix(string(utf16.Decode(u)), "\x00")
}
func (f dbField) argumentTag() byte {
	switch f.tag {
	case 0x11:
		return 6
	case 0x26:
		return 2
	case 0x14:
		return 3
	}
	return 0
}
func (f dbField) appendTo(b []byte) []byte {
	b = append(b, f.tag)
	switch f.tag {
	case 0x0f:
		v := f.n
		if v > math.MaxUint8 {
			v = math.MaxUint8
		}
		return append(b, byte(v))
	case 0x10:
		v := f.n
		if v > math.MaxUint16 {
			v = math.MaxUint16
		}
		return binary.BigEndian.AppendUint16(b, uint16(v))
	case 0x11:
		return binary.BigEndian.AppendUint32(b, f.n)
	default:
		n := len(f.data)
		if f.tag == 0x26 {
			n /= 2
		}
		b = binary.BigEndian.AppendUint32(b, uint32(n))
		return append(b, f.data...)
	}
}
func readDBField(r io.Reader) (dbField, error) { return readDBFieldMax(r, 65536) }

// readDBFieldMax reads a field whose blob may hold up to maxBlob bytes: rekordbox sends
// analysis data of hundreds of KiB, where a deck's client has no reason to send more than 64 KiB.
func readDBFieldMax(r io.Reader, maxBlob uint32) (dbField, error) {
	return readDBFieldBounded(r, maxBlob, 65536)
}

func readDBFieldBounded(r io.Reader, maxBlob, maxStr uint32) (dbField, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:1]); err != nil {
		return dbField{}, err
	}
	f := dbField{tag: head[0]}
	n := 4
	switch f.tag {
	case 0x0f:
		n = 1
	case 0x10:
		n = 2
	case 0x11, 0x14, 0x26:
	default:
		return f, errors.New("prolink: invalid dbserver field")
	}
	if _, err := io.ReadFull(r, head[1:n+1]); err != nil {
		return f, err
	}
	for _, b := range head[1 : n+1] {
		f.n = f.n<<8 | uint32(b)
	}
	if f.tag == 0x14 || f.tag == 0x26 {
		// Bound untrusted lengths before multiplying or allocating.
		if (f.tag == 0x26 && f.n > maxStr) || (f.tag == 0x14 && f.n > maxBlob) {
			return f, errors.New("prolink: dbserver field too large")
		}
		n = int(f.n)
		if f.tag == 0x26 {
			n *= 2
		}
		f.data = make([]byte, n)
		if _, err := io.ReadFull(r, f.data); err != nil {
			return f, err
		}
		if f.tag == 0x26 && (n < 2 || f.data[n-1] != 0 || f.data[n-2] != 0) {
			return f, errors.New("prolink: unterminated dbserver string")
		}
	}
	return f, nil
}

type dbMessage struct {
	tx   uint32
	kind uint16
	args []dbField
}

func (m dbMessage) bytes() []byte { return m.wire(false) }

// wire is the message as it goes out. exact: the list of field kinds has one for each field, as a CDJ-3000 and rekordbox send it; the
// CDJ-2000 series pads it to twelve.
func (m dbMessage) wire(exact bool) []byte {
	b := dbNumber(dbMagic).appendTo(nil)
	b = dbNumber(m.tx).appendTo(b)
	b = (dbField{tag: 0x10, n: uint32(m.kind)}).appendTo(b)
	b = (dbField{tag: 0x0f, n: uint32(len(m.args))}).appendTo(b)
	tags := make([]byte, len(m.args))
	if !exact && len(tags) < 12 {
		tags = make([]byte, 12)
	}
	for i, f := range m.args {
		tags[i] = f.argumentTag()
	}
	b = (dbField{tag: 0x14, data: tags}).appendTo(b)
	for _, f := range m.args {
		if f.tag == 0x14 && len(f.data) == 0 {
			continue // an empty blob is left off the wire: a player reads the next field in its place
		}
		b = f.appendTo(b)
	}
	return b
}
func readDBMessage(r io.Reader) (dbMessage, error) { return readDBMessageMax(r, 65536) }

func readDBMessageMax(r io.Reader, maxBlob uint32) (dbMessage, error) {
	var h [5]dbField
	for i := range h {
		// Header tag list (h[4]) is at most 32 bytes; cap before allocating.
		f, err := readDBFieldBounded(r, 32, 0)
		if err != nil {
			return dbMessage{}, err
		}
		h[i] = f
	}
	// Players pad the tag list to 12; rekordbox sends exactly one tag per argument.
	if h[0].tag != 0x11 || h[0].n != dbMagic || h[1].tag != 0x11 || h[2].tag != 0x10 || h[3].tag != 0x0f || h[4].tag != 0x14 || len(h[4].data) < int(h[3].n) || len(h[4].data) > 32 {
		return dbMessage{}, errors.New("prolink: invalid dbserver header")
	}
	m := dbMessage{tx: h[1].n, kind: uint16(h[2].n)}
	remBlob := maxBlob
	remStr := uint32(65536)
	for i := uint32(0); i < h[3].n; i++ {
		if h[4].data[i] == 3 && i > 0 && m.args[i-1].tag == 0x11 && m.args[i-1].n == 0 {
			m.args = append(m.args, dbField{tag: 0x14}) // an empty blob is left off the wire
			continue
		}
		f, err := readDBFieldBounded(r, remBlob, remStr)
		if err != nil {
			return m, err
		}
		if f.argumentTag() == 0 || f.argumentTag() != h[4].data[i] {
			return m, errors.New("prolink: mismatched dbserver argument tag")
		}
		if f.tag == 0x14 {
			remBlob -= f.n
		} else if f.tag == 0x26 {
			remStr -= f.n
		}
		m.args = append(m.args, f)
	}
	return m, nil
}

type dbItem struct {
	parent, id, kind, position, art uint32
	flags, keyID, bpm, last         uint32
	keyIndex                        uint32
	label, secondary, keyName       string
}

// row is the item's fields: twelve, and four more with the key and the tempo for a CDJ-3000.
func (i dbItem) row(wide bool) []dbField {
	a, b := dbString(i.label), dbString(i.secondary)
	fields := []dbField{dbNumber(i.parent), dbNumber(i.id), dbNumber(uint32(len(a.data))), a, dbNumber(uint32(len(b.data))), b, dbNumber(i.kind), dbNumber(i.flags), dbNumber(i.art), dbNumber(i.position), dbNumber(i.last), dbNumber(i.keyIndex)}
	if wide {
		key := dbString(i.keyName)
		fields = append(fields, dbNumber(i.keyID), dbNumber(uint32(len(key.data))), key, dbNumber(i.bpm))
	}
	return fields
}

// DBServer implements the TCP 12523 port query and dbserver on the same port.
// dbserver is not an ONC RPC program: the port query, rather than portmapper,
// tells a CDJ where to connect. Library is immutable while listening.
type DBServer struct {
	Library  *rekordbox.Library
	Root     string
	Number   func() byte                      // zero means probing, collision, or unavailable media
	Streams  Streams                          // the songs of our SD slot, nil: there is none
	Read     func(rel string) ([]byte, error) // a file of Root; nil: read it there
	mu       sync.Mutex
	listener net.Listener
	clients  map[net.Conn]bool
	usb      *dbMedium  // Library, prepared
	held     []heldSong // the songs on our decks, whose answers stay here when their drive is gone
	streamed *dbMedium  // the last Library of Streams, prepared
	answers  answerCache
	files    fileReading
	wg       sync.WaitGroup
}

// dbMedium is one slot's library, prepared for the questions of a player.
type dbMedium struct {
	slot   byte
	lib    *rekordbox.Library
	tracks map[uint32]rekordbox.Track
	order  []uint32 // every song by title
	keys   map[string]uint32
	art    map[string]uint32
	memory bool // the drive is gone: the songs on our decks, for questions about them
}

const (
	slotSD  = 2 // our streaming songs (Streams)
	slotUSB = 3 // the drive that is exported
)

func newDBMedium(slot byte, lib *rekordbox.Library) *dbMedium {
	m := &dbMedium{slot: slot, lib: lib, tracks: make(map[uint32]rekordbox.Track, len(lib.Tracks)), keys: make(map[string]uint32, len(lib.Keys)), art: make(map[string]uint32, len(lib.Artwork))}
	for id, name := range lib.Keys {
		if old, ok := m.keys[name]; !ok || id < old {
			m.keys[name] = id
		}
	}
	for id, path := range lib.Artwork {
		if old, ok := m.art[path]; !ok || id < old {
			m.art[path] = id
		}
	}
	upper := make(map[uint32]string, len(lib.Tracks))
	for _, t := range lib.Tracks {
		if _, twice := m.tracks[t.ID]; !twice {
			m.order = append(m.order, t.ID)
		}
		m.tracks[t.ID], upper[t.ID] = t, strings.ToUpper(t.Title)
	}
	slices.SortStableFunc(m.order, func(a, b uint32) int { return strings.Compare(upper[a], upper[b]) })
	return m
}

// medium is what our player has in slot; nil: nothing.
func (s *DBServer) medium(slot byte) *dbMedium {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case slot == slotUSB && (s.Library != nil || s.usb != nil):
		if s.usb == nil {
			s.usb = newDBMedium(slotUSB, s.Library)
		}
		return s.usb
	case slot == slotSD && s.Streams != nil:
		lib := s.Streams.Library()
		if lib == nil {
			return nil
		}
		if s.streamed == nil || s.streamed.lib != lib {
			s.streamed = newDBMedium(slotSD, lib)
		}
		return s.streamed
	}
	return nil
}

// heldSong is a song on one of our decks: what a player may ask about it, in memory.
type heldSong struct {
	slot     byte
	t        rekordbox.Track
	analysis *trackAnalysis
	small    []byte
	large    []byte
}

const songsHeld = 6

// hold reads all about a song that one of our decks has loaded and keeps it.
func (s *DBServer) hold(slot byte, id uint32) (*rekordbox.Analysis, rekordbox.Track) {
	med := s.medium(slot)
	if med == nil {
		return nil, rekordbox.Track{}
	}
	t, ok := med.tracks[id]
	if !ok {
		return nil, t
	}
	h := heldSong{slot: slot, t: t, analysis: s.analysis(med, t, 0)}
	if art := med.artID(t.ArtworkPath); art != 0 {
		h.small, h.large = s.cover(med, art, false), s.cover(med, art, true)
	}
	s.mu.Lock()
	s.held = append(slices.DeleteFunc(s.held, func(o heldSong) bool { return o.slot == slot && o.t.ID == id }), h)
	if len(s.held) > songsHeld {
		s.held = s.held[1:]
	}
	s.mu.Unlock()
	if h.analysis == nil {
		return nil, t
	}
	return h.analysis.Analysis, t
}

// setLibrary puts another drive's library in the place of the one that is handed out, nil for none: then only the songs that our decks
// had loaded from it are still answered for, from memory. The players' connections stay.
func (s *DBServer) setLibrary(lib *rekordbox.Library, root string) {
	var usb *dbMedium
	if lib != nil {
		usb = newDBMedium(slotUSB, lib)
	}
	s.answers.clear()
	s.mu.Lock()
	defer s.mu.Unlock()
	if lib != nil {
		s.held = slices.DeleteFunc(s.held, func(h heldSong) bool { return h.slot == slotUSB })
	} else if s.Library != nil {
		gone := &rekordbox.Library{Keys: s.Library.Keys, Artwork: map[uint32]string{}}
		for _, h := range s.held {
			if h.slot != slotUSB {
				continue
			}
			gone.Tracks = append(gone.Tracks, h.t)
			for id, p := range s.Library.Artwork {
				if p == h.t.ArtworkPath {
					gone.Artwork[id] = p
				}
			}
			if h.analysis != nil {
				s.answers.put(answerKey{slotUSB, h.t.ID, h.t.AnalysisPath}, h.analysis)
			}
		}
		if len(gone.Tracks) > 0 {
			usb = newDBMedium(slotUSB, gone)
			usb.memory = true
		}
	} else {
		usb = s.usb // still none
	}
	s.Library, s.Root, s.usb = lib, root, usb
}

// item is a song's row in a list.
func (m *dbMedium) item(t rekordbox.Track, position uint32) dbItem {
	item := dbItem{id: t.ID, kind: 4, label: t.Title, position: position, flags: 0x0100_0000, bpm: tempo100(t), last: 0x100, art: m.artID(t.ArtworkPath)}
	if id, ok := m.keys[t.Key]; ok {
		item.keyID = id
	}
	item.keyName, item.keyIndex = t.Key, keyIndex(t.Key)
	return item
}

func (m *dbMedium) keyID(name string) (uint32, bool) {
	id, ok := m.keys[name]
	return id, ok
}

func (m *dbMedium) artID(path string) uint32 {
	if path == "" {
		return 0
	}
	return m.art[path]
}

// nameID is an artist's or album's number: made from its name, so it stays the same while the library changes.
func nameID(name string) uint32 {
	if name == "" {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return h.Sum32() | 1
}

// fileReading reads analysis files for the players: whoever asks for what is being read already waits for that one answer, and few are read
// at once. A song of some hours has up to 32 MB in each of its three files, and every player has several connections.
type fileReading struct {
	mu    sync.Mutex
	under map[readingKey]*reading
	slots chan struct{}
}

type readingKey struct {
	of        any // the medium, or the analysis that a song without files is made from
	path, tag string
}

type reading struct {
	done  chan struct{}
	value any
}

const filesAtOnce = 2

func (r *fileReading) share(k readingKey, read func() any) any {
	r.mu.Lock()
	if p := r.under[k]; p != nil {
		r.mu.Unlock()
		<-p.done
		return p.value
	}
	if r.under == nil {
		r.under, r.slots = map[readingKey]*reading{}, make(chan struct{}, filesAtOnce)
	}
	p := &reading{done: make(chan struct{})}
	r.under[k] = p
	r.mu.Unlock()
	r.slots <- struct{}{}
	defer func() {
		<-r.slots
		r.mu.Lock()
		delete(r.under, k)
		r.mu.Unlock()
		close(p.done)
	}()
	p.value = read()
	return p.value
}

// answerCache keeps the analyses asked for last: a player asks for one song's in half a dozen requests, and goes on asking after the
// stick was pulled while the song plays from memory.
type answerCache struct {
	mu   sync.Mutex
	keys []answerKey // the oldest first
	of   map[answerKey]*trackAnalysis
}

type answerKey struct {
	slot byte
	id   uint32
	path string
}

const (
	answersKept  = 8
	answersBytes = 24 << 20 // of files they were made from; the last one asked for stays whatever its size
)

func (c *answerCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys, c.of = nil, nil
}

func (c *answerCache) get(k answerKey) *trackAnalysis {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.of[k]
	if a != nil {
		c.keys = append(slices.DeleteFunc(c.keys, func(o answerKey) bool { return o == k }), k)
	}
	return a
}

func (c *answerCache) put(k answerKey, a *trackAnalysis) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.of == nil {
		c.of = map[answerKey]*trackAnalysis{}
	}
	c.keys = append(slices.DeleteFunc(c.keys, func(o answerKey) bool { return o == k }), k)
	c.of[k] = a
	size := 0
	for _, a := range c.of {
		size += a.size
	}
	for len(c.keys) > answersKept || size > answersBytes && len(c.keys) > 1 {
		size -= c.of[c.keys[0]].size
		delete(c.of, c.keys[0])
		c.keys = c.keys[1:]
	}
}

// dbClients is how many connections are open at once: a CDJ-3000 has a few.
const dbClients = 48

// streamAnalysisWait is how long an answer waits for a streamed song's analysis that is being made. The player shows its other lists
// meanwhile late, but it does not give up.
const (
	streamAnalysisWait = 700 * time.Millisecond
	streamLoadWait     = 2500 * time.Millisecond // a player that takes a song waits that long for it to begin to come in, then it cannot load it
	streamListWait     = 3 * time.Second         // and one that opens a list, for its songs; the next time it opens it they are there
)

// analysis is what the files of song t say, nil without any.
func (s *DBServer) analysis(m *dbMedium, t rekordbox.Track, wait time.Duration) *trackAnalysis {
	if m.slot == slotSD {
		a := s.Streams.Analysis(t.ID, wait)
		if a == nil {
			return nil
		}
		k := answerKey{m.slot, t.ID, fmt.Sprintf("%p", a)}
		if kept := s.answers.get(k); kept != nil {
			return kept
		}
		return s.files.share(readingKey{of: a}, func() any {
			if kept := s.answers.get(k); kept != nil {
				return kept
			}
			kept := analysisOf(t.Path, a)
			if kept != nil {
				kept.of = a // keeps the address in the key this analysis' own
				s.answers.put(k, kept)
			}
			return kept
		}).(*trackAnalysis)
	}
	k := answerKey{m.slot, t.ID, t.AnalysisPath}
	if kept := s.answers.get(k); kept != nil {
		return kept
	}
	if t.AnalysisPath == "" {
		return nil
	}
	return s.files.share(readingKey{of: m, path: t.AnalysisPath}, func() any {
		if kept := s.answers.get(k); kept != nil { // it was read just before
			return kept
		}
		a := readTrackAnalysis(t.AnalysisPath, s.read)
		if a != nil && s.medium(m.slot) == m { // not when another drive came meanwhile
			s.answers.put(k, a)
		}
		return a
	}).(*trackAnalysis)
}

// read is a file of the exported drive.
func (s *DBServer) read(path string) ([]byte, error) {
	rel, ok := SafeRel(path)
	if !ok || s.Root == "" && s.Read == nil {
		return nil, os.ErrNotExist
	}
	if s.Read != nil {
		return s.Read(filepath.ToSlash(rel))
	}
	f, err := os.Open(filepath.Join(s.Root, rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBounded(f)
}

// cover is a picture of a medium as the player wants it: 80 or 240 pixels.
func (s *DBServer) cover(m *dbMedium, id uint32, large bool) []byte {
	if m.slot == slotSD {
		return playerCover(s.Streams.Cover(id), large)
	}
	path := m.lib.Artwork[id]
	if m.memory {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, h := range s.held {
			if h.slot == m.slot && h.t.ArtworkPath == path && path != "" {
				if large {
					return h.large
				}
				return h.small
			}
		}
		return nil
	}
	if path == "" {
		return nil
	}
	if large { // rekordbox writes the larger one beside it
		if b, err := s.read(strings.TrimSuffix(path, filepath.Ext(path)) + "_m" + filepath.Ext(path)); err == nil {
			return playerCover(b, large)
		}
	}
	b, _ := s.read(path)
	return playerCover(b, large)
}

// analysisReply answers what a player asks about one song, ok false for another request.
func (s *DBServer) analysisReply(m dbMessage, wide bool) (dbMessage, bool) {
	want := map[uint16]uint16{0x2003: 0x4002, 0x2004: 0x4402, 0x2104: 0x4702, 0x2204: 0x4602, 0x2504: 0x4502, 0x2904: 0x4a02, 0x2103: 0x4002, 0x2b04: 0x4e02, 0x2c04: 0x4f02, 0x2d04: 0x4f02}
	replyKind, ok := want[m.kind]
	if !ok || len(m.args) < 2 {
		return dbMessage{}, false
	}
	med := s.medium(byte(m.args[0].n >> 8))
	if med == nil {
		return dbMessage{}, false
	}
	id := m.num(1)
	if m.kind == 0x2004 {
		id = m.num(2)
	}
	args := []dbField{dbNumber(uint32(m.kind)), dbNumber(0)}
	blob := func(b []byte) []dbField {
		if len(b) == 0 && wide {
			return []dbField{dbNumber(uint32(m.kind)), dbNumber(dbNoData), dbNumber(0), {tag: 0x14}}
		}
		return append(args, dbNumber(uint32(len(b))), dbField{tag: 0x14, data: b})
	}
	reply := func(fields []dbField) (dbMessage, bool) {
		return dbMessage{tx: m.tx, kind: replyKind, args: fields}, true
	}
	if m.kind == 0x2003 || m.kind == 0x2103 {
		if m.kind == 0x2103 { // by the song's number instead of the picture's
			id = med.artID(med.tracks[id].ArtworkPath)
		}
		return reply(blob(s.cover(med, id, m.num(2) == 1)))
	}
	t, found := med.tracks[id]
	letters := func(n uint32) string { // a section and a file are named as numbers, their letters from the low byte up
		return strings.TrimRight(string([]byte{byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24)}), "\x00")
	}
	if found && (m.kind == 0x2c04 || m.kind == 0x2d04) && med.slot == slotUSB {
		// One section alone: a CDJ-3000 asks for the small waveform of every row it shows.
		tag, ext := letters(m.num(2)), letters(m.num(3))
		b := s.files.share(readingKey{of: med, path: t.AnalysisPath + "." + ext, tag: tag}, func() any { return s.fileSection(t.AnalysisPath, tag, ext) }).([]byte)
		if b != nil {
			return reply(append(blob(b), dbNumber(1)))
		}
	}
	var a *trackAnalysis
	if found {
		wait := time.Duration(0)
		if m.kind != 0x2004 && m.kind != 0x2104 && m.kind != 0x2b04 { // these come before the player has begun to read the song
			wait = streamAnalysisWait
		}
		a = s.analysis(med, t, wait)
	}
	if a == nil {
		a = &trackAnalysis{Analysis: &rekordbox.Analysis{}}
	}
	switch m.kind {
	case 0x2004:
		b := a.preview()
		if wide && b != nil {
			b = append(b, 0, 0, 0, 0) // rekordbox has four more bytes, which nobody knows
		}
		return reply(blob(b))
	case 0x2104:
		return reply(append(args, a.cueArgs()...))
	case 0x2204:
		return reply(append(blob(a.grid()), dbNumber(0)))
	case 0x2504:
		return reply(blob(a.vbrIndex()))
	case 0x2904:
		return reply(blob(a.detail()))
	case 0x2b04:
		list := a.cueArgsColor()
		if list[2].n == 0 {
			return reply(append([]dbField{dbNumber(uint32(m.kind)), dbNumber(1)}, list...)) // there is a song, and it has no cues
		}
		return reply(append(args, list...))
	}
	section := a.section(letters(m.num(2)), letters(m.num(3)))
	n := uint32(0)
	if len(section) > 0 {
		n = 1
	}
	return reply(append(blob(section), dbNumber(n)))
}

// fileSection is one section of a song's analysis file as a player asks for it, nil without it: every section of that name, each behind
// its length. It reads that one file only and keeps nothing.
func (s *DBServer) fileSection(path, tag, ext string) []byte {
	base := strings.TrimSuffix(path, filepath.Ext(path))
	if base == "" || len(tag) != 4 || ext != "DAT" && ext != "EXT" && ext != "2EX" {
		return nil
	}
	b, err := s.read(base + "." + ext)
	if err != nil {
		return nil
	}
	var out []byte
	eachSection(b, func(name string, section []byte) {
		if name == tag {
			out = binary.LittleEndian.AppendUint32(out, uint32(len(section)))
			out = append(out, section...)
		}
	})
	return out
}

func (s *DBServer) Listen(address string) error {
	if s.Library == nil && s.Streams == nil {
		return errors.New("prolink: dbserver needs a Rekordbox library")
	}
	s.mu.Lock()
	active := s.listener != nil
	s.mu.Unlock()
	if active {
		return errors.New("prolink: dbserver already listening")
	}
	var usb *dbMedium
	if s.Library != nil {
		usb = newDBMedium(slotUSB, s.Library)
	}
	l, err := net.Listen("tcp4", address)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.listener != nil { // lost a race with another Listen
		s.mu.Unlock()
		l.Close()
		return errors.New("prolink: dbserver already listening")
	}
	s.usb = usb
	s.listener, s.clients = l, make(map[net.Conn]bool)
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(20 * time.Millisecond) // e.g. EMFILE: retry without spinning
				continue
			}
			s.mu.Lock()
			if s.listener == nil || len(s.clients) >= dbClients {
				full := s.listener != nil
				s.mu.Unlock()
				c.Close()
				if full {
					linkNote("more than %d library connections at once: one was refused", dbClients)
				}
				continue
			}
			s.clients[c] = true
			s.wg.Add(1)
			s.mu.Unlock()
			go func() {
				defer s.wg.Done()
				defer func() { c.Close(); s.mu.Lock(); delete(s.clients, c); s.mu.Unlock() }()
				s.serve(c, uint16(l.Addr().(*net.TCPAddr).Port))
			}()
		}
	}()
	return nil
}
func (s *DBServer) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}
func (s *DBServer) closeClients() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		c.Close()
	}
}
func (s *DBServer) Close() {
	s.mu.Lock()
	l := s.listener
	s.listener = nil
	if l != nil {
		l.Close()
	}
	for c := range s.clients {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}
func (s *DBServer) number() byte {
	if s.Number == nil {
		return 0
	}
	return s.Number()
}
