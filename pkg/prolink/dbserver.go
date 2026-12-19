package prolink

// Read-only dbserver subset for browsing one USB export. Wire references:
// https://djl-analysis.deepsymmetry.org/djl-analysis/track_metadata.html
// https://djl-analysis.deepsymmetry.org/djl-analysis/menus.html

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"sort"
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

func (m dbMessage) bytes() []byte {
	b := dbNumber(dbMagic).appendTo(nil)
	b = dbNumber(m.tx).appendTo(b)
	b = (dbField{tag: 0x10, n: uint32(m.kind)}).appendTo(b)
	b = (dbField{tag: 0x0f, n: uint32(len(m.args))}).appendTo(b)
	tags := make([]byte, max(12, len(m.args)))
	for i, f := range m.args {
		tags[i] = f.argumentTag()
	}
	b = (dbField{tag: 0x14, data: tags}).appendTo(b)
	for _, f := range m.args {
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
	flags, keyID, bpm               uint32
	label, secondary, keyName       string
	cdj3000                         bool
}

func (i dbItem) fields() []dbField {
	a, b := dbString(i.label), dbString(i.secondary)
	fields := []dbField{dbNumber(i.parent), dbNumber(i.id), dbNumber(uint32(len(a.data))), a, dbNumber(uint32(len(b.data))), b, dbNumber(i.kind), dbNumber(i.flags), dbNumber(i.art), dbNumber(i.position), dbNumber(0), dbNumber(0)}
	if i.cdj3000 {
		key := dbString(i.keyName)
		fields = append(fields, dbNumber(i.keyID), dbNumber(uint32(len(key.data))), key, dbNumber(i.bpm))
	}
	return fields
}

// DBServer implements the TCP 12523 port query and dbserver on the same port.
// dbserver is not an ONC RPC program: the port query, rather than portmapper,
// tells a CDJ where to connect. Library is immutable while listening.
type DBServer struct {
	Library    *rekordbox.Library
	Root       string
	Number     func() byte // zero means probing, collision, or unavailable media
	mu         sync.Mutex
	listener   net.Listener
	clients    map[net.Conn]bool
	tracks     map[uint32]rekordbox.Track
	trackItems []dbItem
	wg         sync.WaitGroup
}

func (s *DBServer) analysisReply(m dbMessage) (dbMessage, bool) {
	want := map[uint16]uint16{0x2003: 0x4002, 0x2004: 0x4402, 0x2104: 0x4702, 0x2204: 0x4602, 0x2904: 0x4a02, 0x2b04: 0x4e02, 0x2c04: 0x4f02}
	replyKind, ok := want[m.kind]
	if !ok || s.Library == nil || s.Root == "" || len(m.args) < 2 {
		return dbMessage{}, false
	}
	id := m.args[1].n
	if m.kind == 0x2004 && len(m.args) > 2 {
		id = m.args[2].n
	}
	var blob []byte
	if m.kind == 0x2003 {
		for _, t := range s.Library.Tracks {
			item := s.trackItem(t, 0)
			if item.art == id && t.ArtworkPath != "" {
				blob, _ = os.ReadFile(filepath.Join(s.Root, filepath.FromSlash(strings.TrimPrefix(t.ArtworkPath, "/"))))
				break
			}
		}
	} else if t, found := s.tracks[id]; found {
		blob = s.analysisBlob(t, m.kind)
	}
	args := []dbField{dbNumber(uint32(m.kind)), dbNumber(0), dbNumber(uint32(len(blob))), {tag: 0x14, data: blob}}
	if m.kind == 0x2104 || m.kind == 0x2204 || m.kind == 0x2904 || m.kind == 0x2b04 || m.kind == 0x2c04 {
		args = append(args, dbNumber(0))
	}
	return dbMessage{tx: m.tx, kind: replyKind, args: args}, true
}

func (s *DBServer) analysisBlob(t rekordbox.Track, kind uint16) []byte {
	path := filepath.Join(s.Root, filepath.FromSlash(strings.TrimPrefix(t.AnalysisPath, "/")))
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	a, err := rekordbox.ParseAnalysis(b)
	if err != nil {
		return nil
	}
	if kind == 0x2204 {
		out := make([]byte, 20)
		binary.LittleEndian.PutUint32(out[4:], uint32(len(a.Beats)))
		for _, beat := range a.Beats {
			entry := make([]byte, 16)
			entry[0] = byte(beat.Number)
			binary.LittleEndian.PutUint16(entry[2:], uint16(math.Round(beat.BPM*100)))
			binary.LittleEndian.PutUint32(entry[4:], beat.TimeMS)
			for i := 8; i < len(entry); i++ {
				entry[i] = 0xff
			}
			out = append(out, entry...)
		}
		return out
	}
	want := map[uint16]string{0x2004: "PWV4", 0x2904: "PWV7"}[kind]
	for _, w := range a.Waveforms {
		if want == "" || w.Tag == want {
			return append([]byte(nil), w.Data...)
		}
	}
	if kind == 0x2104 {
		return make([]byte, 0)
	}
	return nil
}

func (s *DBServer) Listen(address string) error {
	if s.Library == nil {
		return errors.New("prolink: dbserver needs a Rekordbox library")
	}
	s.mu.Lock()
	active := s.listener != nil
	s.mu.Unlock()
	if active {
		return errors.New("prolink: dbserver already listening")
	}
	tracks := make(map[uint32]rekordbox.Track, len(s.Library.Tracks))
	for _, t := range s.Library.Tracks {
		tracks[t.ID] = t
	}
	trackItems := make([]dbItem, 0, len(s.Library.Tracks))
	for _, t := range s.Library.Tracks {
		trackItems = append(trackItems, s.trackItem(t, 0))
	}
	sort.SliceStable(trackItems, func(i, j int) bool {
		return strings.ToUpper(trackItems[i].label) < strings.ToUpper(trackItems[j].label)
	})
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
	s.tracks, s.trackItems = tracks, trackItems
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
			if s.listener == nil || len(s.clients) >= 16 {
				s.mu.Unlock()
				c.Close()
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
func (s *DBServer) serve(c net.Conn, port uint16) {
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(c)
	first, err := r.Peek(5)
	if err != nil {
		return
	}
	if bytes.Equal(first, []byte{0, 0, 0, 15, 'R'}) {
		q := make([]byte, 19)
		if _, err := io.ReadFull(r, q); err != nil || string(q[4:]) != "RemoteDBServer\x00" || s.number() == 0 {
			return
		}
		_, _ = c.Write(binary.BigEndian.AppendUint16(nil, port))
		return
	}
	f, err := readDBField(r)
	if err != nil || f.tag != 0x11 || f.n != 1 {
		return
	}
	if _, err := c.Write(f.appendTo(nil)); err != nil {
		return
	}
	menus := make(map[uint32][]dbItem)
	var menuOrder []uint32
	introduced := false
	var requester byte
	for {
		_ = c.SetDeadline(time.Now().Add(30 * time.Second))
		m, err := readDBMessage(r)
		if err != nil {
			return
		}
		number := s.number()
		if number == 0 {
			return
		}
		if m.kind == 0x0100 {
			return
		}
		reply := func(kind uint16, args ...dbField) error {
			_, err := c.Write((dbMessage{m.tx, kind, args}).bytes())
			return err
		}
		unavailable := func() error { return reply(0x4003, dbNumber(uint32(m.kind))) }
		if m.kind == 0 {
			if len(m.args) != 1 || m.args[0].tag != 0x11 || m.args[0].n < 1 || m.args[0].n > 6 {
				return
			}
			introduced = true
			requester = byte(m.args[0].n)
			if reply(0x4000, dbNumber(0), dbNumber(uint32(number))) != nil {
				return
			}
			continue
		}
		if !introduced {
			return
		}
		if m.kind == 0x3007 {
			if reply(0x4000) != nil {
				return
			}
			continue
		}
		valid := len(m.args) > 0
		for _, f := range m.args {
			valid = valid && f.tag == 0x11
		}
		if !valid || byte(m.args[0].n>>16) > 0x0f || byte(m.args[0].n>>24) != requester || byte(m.args[0].n>>8) != 3 || byte(m.args[0].n) != 1 {
			if unavailable() != nil {
				return
			}
			continue
		}
		if m.kind == 0x3000 {
			items := menus[m.args[0].n]
			if len(m.args) != 6 || items == nil {
				if unavailable() != nil {
					return
				}
				continue
			}
			if reply(0x4001, dbNumber(1), dbNumber(0)) != nil {
				return
			}
			start := min(uint64(m.args[1].n), uint64(len(items)))
			end := min(start+uint64(m.args[2].n), uint64(len(items)))
			for idx, item := range items[start:end] {
				if idx > 0 && idx%256 == 0 {
					_ = c.SetDeadline(time.Now().Add(30 * time.Second))
				}
				if reply(0x4101, item.fields()...) != nil {
					return
				}
			}
			if reply(0x4201) != nil {
				return
			}
			continue
		}
		if reply, ok := s.analysisReply(m); ok {
			if err := func() error { _, err := c.Write(reply.bytes()); return err }(); err != nil {
				return
			}
			continue
		}
		items, err := s.query(m)
		if err != nil {
			if unavailable() != nil {
				return
			}
			continue
		}
		// Menu locations are independent (main, submenu, metadata, etc.).
		key := m.args[0].n
		if _, ok := menus[key]; ok {
			for i, k := range menuOrder {
				if k == key {
					menuOrder = append(menuOrder[:i], menuOrder[i+1:]...)
					break
				}
			}
		} else if len(menuOrder) == 4 {
			delete(menus, menuOrder[0])
			menuOrder = menuOrder[1:]
		}
		menuOrder = append(menuOrder, key)
		menus[key] = items
		if reply(0x4000, dbNumber(uint32(m.kind)), dbNumber(uint32(len(items)))) != nil {
			return
		}
	}
}

func (s *DBServer) trackItem(t rekordbox.Track, position uint32) dbItem {
	item := dbItem{id: t.ID, kind: 0x0001_0004, label: t.Title, secondary: t.Artist, position: position, flags: 0x0100_0000, bpm: uint32(math.Round(t.BPM * 100)), cdj3000: true}
	for id, name := range s.Library.Keys {
		if name == t.Key {
			item.keyID, item.keyName = id, name
			break
		}
	}
	for id, path := range s.Library.Artwork {
		if path == t.ArtworkPath {
			item.art = id
			break
		}
	}
	return item
}

func (s *DBServer) query(m dbMessage) ([]dbItem, error) {
	items := make([]dbItem, 0)
	track := func(t rekordbox.Track, position uint32) dbItem {
		return s.trackItem(t, position)
	}
	switch m.kind {
	case 0x1000:
		if len(m.args) != 3 {
			break
		}
		return []dbItem{{id: 5, kind: 0x84, label: "\ufffaPLAYLIST\ufffb"}, {id: 4, kind: 0x83, label: "\ufffaTRACK\ufffb"}}, nil
	case 0x1004:
		if len(m.args) != 2 {
			break
		}
		return s.trackItems, nil
	case 0x1105:
		if len(m.args) != 4 {
			break
		}
		id, folder := m.args[2].n, m.args[3].n
		if folder == 1 {
			if id != 0 {
				found := false
				for _, p := range s.Library.Playlists {
					found = found || p.ID == id && p.Folder
				}
				if !found {
					break
				}
			}
			for _, p := range s.Library.Playlists {
				if p.ParentID == id {
					kind := uint32(8)
					if p.Folder {
						kind = 1
					}
					items = append(items, dbItem{parent: id, id: p.ID, kind: kind, label: p.Name})
				}
			}
			return items, nil
		}
		if folder == 0 {
			for _, p := range s.Library.Playlists {
				if p.ID != id || p.Folder {
					continue
				}
				for i, tid := range p.Tracks {
					if t, ok := s.tracks[tid]; ok {
						items = append(items, track(t, uint32(i+1)))
					}
				}
				return items, nil
			}
		}
	case 0x2002, 0x2102:
		if len(m.args) != 2 {
			break
		}
		t, ok := s.tracks[m.args[1].n]
		if !ok {
			break
		}
		{
			if m.kind == 0x2102 {
				// Get Track Information returns one audio path item. ANLZ paths
				// come from export.pdb over NFS, not an invented second item.
				items = append(items, dbItem{parent: uint32(t.FileSize), id: t.ID, kind: 0, label: t.Path})
				return items, nil
			}
			return []dbItem{{id: t.ID, kind: 4, label: t.Title}, {kind: 7, label: t.Artist}, {kind: 2, label: t.Album}, {kind: 0xb, id: uint32(math.Round(t.Duration))}, {kind: 0xd, id: uint32(math.Round(t.BPM * 100))}, {kind: 0xf, label: t.Key}, {kind: 0x23, label: t.Comment}}, nil
		}
	}
	return nil, fmt.Errorf("prolink: unavailable dbserver query 0x%04x", m.kind)
}
