package main

// The settings of a stick in another deck (0.48.0).
//
// The list can show the songs of a stick in another deck on the network. Engine reads such a stick's library and songs
// from the other deck through its own link (StageLinQ), and so does this for "<stick>/Track Tags/colours.json". Only
// reading: nothing is asked for but the list of sticks and that one file, and nothing is ever written there. This deck
// opens nothing others can connect to.
//
//   - Each deck calls out about once a second, on UDP 51337, which id it has and where it can be asked. That is listened
//     to for a few seconds, only when the list shows songs of another deck, next to Engine and on the broadcast
//     addresses alone: a message meant for just this deck still goes to Engine.
//   - Engine only answers a device that called out itself, and whose id is lower than its own: the lower one connects to
//     the higher one (0.48.1, seen with two real Engines 5.4.0; 0.48.0 got no answer). So this calls out too, as "Track
//     Tags" with port 0 (nothing to connect to), and says goodbye when it has the file, about a second later. Engine then
//     asks for our sticks and waits for the answer, so it gets one (none) before this goes.
//   - What comes in may come from anybody on the network: it is limited in size and time and checked like a stick's own
//     file. It is kept in memory, never on this deck or its sticks.
//
// The messages are described in github.com/chrisle/StageLinq and github.com/icedream/go-stagelinq (both MIT).

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
)

const (
	netKeep  = 8                // sticks of other decks remembered
	netAgain = 10 * time.Second // a stick shown again is read again after this
	netTalk  = 10 * time.Second // for one deck's answers, all together
	linkMsg  = 1 << 20          // longest message taken from a deck
	linkBye  = 0xffffffff       // no answer: only wait for its questions
	soReuse  = 0xf              // SO_REUSEPORT, not in package syscall for every processor
)

var (
	linkPort   = 51337
	netListen  = 4 * time.Second // decks call out about once a second
	netRetry   = []time.Duration{4 * time.Second, 15 * time.Second}
	errNetNone = errors.New("it sent none for this stick")
)

type netStick struct {
	name string // the stick's, for the screen
	has  bool
	look stickLook
	err  string // why its settings aren't shown, "" when they are or while nothing is known yet
	busy bool
	at   time.Time // last read (or tried)
}

type linkDecks struct {
	mu    sync.Mutex // one deck asked at a time
	token [16]byte   // this program's id in the link
	addr  map[string]string
}

// netKey is how the screen names a stick in another deck: "net:<deck id>/<stick>" (ccNetKey in the QML).
func netKey(key string) (host, volume string, ok bool) {
	rest, ok := strings.CutPrefix(key, "net:")
	if !ok {
		return "", "", false
	}
	host, volume, _ = strings.Cut(rest, "/")
	own, _ := ownNet.Load().(string)
	return host, volume, host != "" && netID(host) == host && host != own && validDrive(volume)
}

// noteNets: the list shows songs of these sticks in other decks. Their settings are read in the background.
func (s *state) noteNets(keys []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, k := range keys {
		host, volume, ok := netKey(k)
		if !ok || i >= netKeep {
			continue
		}
		n := s.nets[k]
		if n == nil {
			for len(s.nets) >= netKeep {
				if !s.dropNetLocked() {
					return
				}
			}
			if s.nets == nil {
				s.nets = map[string]*netStick{}
			}
			n = &netStick{name: unescaped(volume)}
			s.nets[k] = n
		}
		if n.busy || time.Since(n.at) < netAgain {
			continue
		}
		n.busy = true
		go s.readNet(n, host, volume)
	}
}

func (s *state) dropNetLocked() bool {
	old := ""
	for k, n := range s.nets {
		if !n.busy && (old == "" || n.at.Before(s.nets[old].at)) {
			old = k
		}
	}
	if old == "" {
		return false
	}
	if s.nets[old].has {
		s.rev++
	}
	delete(s.nets, old)
	return true
}

// readNet reads one stick's settings; a deck that doesn't answer is tried again twice.
func (s *state) readNet(n *netStick, host, volume string) {
	for try := 0; ; try++ {
		b, err := s.link.stickFile(host, volume)
		var l stickLook
		if err == nil {
			if l, err = parseStick(b); err != nil {
				err = errors.New("they can't be used: " + err.Error())
			}
		}
		again := err != nil && err != errNetNone && b == nil && try < len(netRetry)
		s.mu.Lock()
		has, look, why := n.has, n.look, ""
		switch {
		case err == nil:
			has, look = true, l
		case err == errNetNone || b != nil: // the file is gone, or not usable any more
			has, look, why = false, stickLook{}, err.Error()
		default: // no answer: what was read before stays
			if !has {
				why = err.Error()
			}
		}
		if has != n.has || why != n.err || !reflect.DeepEqual(look, n.look) {
			n.has, n.look, n.err = has, look, why
			s.rev++
		}
		n.busy, n.at = again, time.Now()
		s.mu.Unlock()
		if !again {
			return
		}
		time.Sleep(netRetry[try])
	}
}

// netLooksLocked adds the looks of sticks in other decks to those of this deck's sticks.
func (s *state) netLooksLocked(out map[string]deckLook) map[string]deckLook {
	for k, n := range s.nets {
		if !n.has {
			continue
		}
		l := n.look
		l.setLive(liveView{})
		c, err := withLook(s.deck, l)
		if err != nil {
			continue
		}
		if out == nil {
			out = map[string]deckLook{"": deckLookOf(s.cfgForDriveLocked(""))}
		}
		out[k] = deckLookOf(c)
	}
	return out
}

// netWhyLocked: the sticks in other decks whose settings can't be shown, and why (nil: none).
func (s *state) netWhyLocked() map[string]string {
	var out map[string]string
	for _, n := range s.nets {
		if n.err != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[n.name] = n.err
		}
	}
	return out
}

// ---- Engine's link ----

func (d *linkDecks) stickFile(host, volume string) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.addr == nil {
		d.addr = map[string]string{}
		_, _ = rand.Read(d.token[:])
		copy(d.token[:], "\x00\x00\x00\x00\x00\x00\x00\x00\x80") // lower than any deck's
	}
	if a := d.addr[host]; a != "" { // where it was the last time
		if b, err := d.fetch(a, volume); b != nil || err == errNetNone {
			return b, err
		}
		delete(d.addr, host)
	}
	a, err := findDeck(host)
	if err != nil {
		return nil, err
	}
	b, err := d.fetch(a, volume)
	if b != nil || err == errNetNone {
		d.addr[host] = a
	}
	return b, err
}

// findDeck listens until the deck with this id calls out, and gives the address it can be asked at.
func findDeck(host string) (string, error) {
	want, err := hex.DecodeString(strings.ReplaceAll(host, "-", ""))
	if err != nil || len(want) != 16 {
		return "", errors.New("the other deck's id isn't known here")
	}
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var e error
		if err := c.Control(func(fd uintptr) { // shared with Engine
			if e = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); e == nil {
				e = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, soReuse, 1)
			}
		}); err != nil {
			return err
		}
		return e
	}}
	found := make(chan string, 1)
	var wg sync.WaitGroup
	open := 0
	until := time.Now().Add(netListen)
	var conns []net.PacketConn
	for _, ip := range broadcastAddrs() {
		c, err := lc.ListenPacket(context.Background(), "udp4", (&net.UDPAddr{IP: ip, Port: linkPort}).String())
		if err != nil {
			continue
		}
		open++
		conns = append(conns, c)
		_ = c.SetReadDeadline(until)
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := make([]byte, 2048)
			for {
				n, from, err := c.ReadFrom(b)
				if err != nil {
					return
				}
				token, port, ok := parseHowdy(b[:n])
				u, isUDP := from.(*net.UDPAddr)
				if !ok || !isUDP || !bytes.Equal(token, want) {
					continue
				}
				select {
				case found <- (&net.TCPAddr{IP: u.IP, Port: port}).String():
				default:
				}
				return
			}
		}()
	}
	if open == 0 {
		return "", errors.New("this deck can't listen for the other one")
	}
	quiet := make(chan struct{})
	go func() { wg.Wait(); close(quiet) }()
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	select {
	case a := <-found:
		return a, nil
	case <-quiet:
	}
	select {
	case a := <-found:
		return a, nil
	default:
		return "", errors.New("the other deck wasn't heard on the network")
	}
}

// broadcastTo: the address of everybody on the network that ip is on.
func broadcastTo(ip net.IP) net.IP {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && n.Contains(ip) {
			if b := lastAddr(n); b != nil {
				return b
			}
		}
	}
	return net.IPv4bcast
}

func lastAddr(n *net.IPNet) net.IP {
	ip, m := n.IP.To4(), n.Mask
	if ip == nil || len(m) != 4 {
		return nil
	}
	b := make(net.IP, 4)
	for k := range b {
		b[k] = ip[k] | ^m[k]
	}
	return b
}

// broadcastAddrs: the addresses that messages to everybody go to, on each network this deck is in.
func broadcastAddrs() []net.IP {
	out := []net.IP{net.IPv4bcast}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		test := i.Flags&net.FlagLoopback != 0 && os.Getenv("TRACK_TAGS_MEDIA_ROOT") != ""
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagBroadcast == 0 && !test {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok {
				if b := lastAddr(n); b != nil && !b.Equal(n.IP) {
					out = append(out, b)
				}
			}
		}
	}
	return out
}

// parseHowdy reads a deck's call: its id and the port it can be asked at.
func parseHowdy(b []byte) (token []byte, port int, ok bool) {
	r := &linkReader{b: b}
	if string(r.take(4)) != "airD" {
		return nil, 0, false
	}
	token = bytes.Clone(r.take(16))
	r.str() // the deck's name
	action := r.str()
	r.str()
	r.str() // its program and version
	p := r.take(2)
	if r.bad || action != "DISCOVERER_HOWDY_" {
		return nil, 0, false
	}
	port = int(binary.BigEndian.Uint16(p))
	return token, port, port != 0
}

// fetch asks the deck at addr for the settings file of one of its sticks.
func (d *linkDecks) fetch(addr, volume string) ([]byte, error) {
	until := time.Now().Add(netTalk)
	dial := func(a string) (net.Conn, error) {
		c, err := net.DialTimeout("tcp4", a, 2*time.Second)
		if err == nil {
			_ = c.SetDeadline(until)
		}
		return c, err
	}
	host, _, _ := net.SplitHostPort(addr)
	ip := net.ParseIP(host)
	defer func() { _ = d.call(ip, "DISCOVERER_EXIT_") }()
	port := 0
	for try := 0; port == 0; try++ { // the call may get lost, or be heard too late
		if err := d.call(ip, "DISCOVERER_HOWDY_"); err != nil {
			return nil, errors.New("this deck can't call the other one")
		}
		time.Sleep(time.Duration(300+400*try) * time.Millisecond)
		dir, err := dial(addr)
		if err != nil {
			return nil, errors.New("the other deck didn't take the call")
		}
		defer dir.Close() // stays open while the file is read
		_ = dir.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
		if port, err = d.filePort(dir); err != nil && try == 2 {
			return nil, err
		}
		_ = dir.SetReadDeadline(until)
		go func() { _, _ = io.Copy(io.Discard, dir) }() // it goes on telling the time
	}
	fc, err := dial((&net.TCPAddr{IP: ip, Port: port}).String())
	if err != nil {
		return nil, errors.New("the other deck didn't open its files")
	}
	defer fc.Close()
	var hello linkWriter
	hello.u32(0)
	hello.Write(d.token[:])
	hello.str("FileTransfer")
	mine := 0
	if a, ok := fc.LocalAddr().(*net.TCPAddr); ok {
		mine = a.Port
	}
	hello.u16(mine)
	if _, err := fc.Write(hello.Bytes()); err != nil {
		return nil, errNetQuiet
	}
	return readLinkFile(fc, volume)
}

// call tells the network that this is there, or that it goes.
func (d *linkDecks) call(to net.IP, action string) error {
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: broadcastTo(to), Port: linkPort})
	if err != nil {
		return err
	}
	defer c.Close()
	var w linkWriter
	w.WriteString("airD")
	w.Write(d.token[:])
	for _, s := range []string{"Track Tags", action, "TrackTags", "1.0"} {
		w.str(s)
	}
	w.u16(0)
	_, err = c.Write(w.Bytes())
	return err
}

var errNetQuiet = errors.New("the other deck stopped answering")

// filePort asks a deck which services it has, and gives the port of the one for files.
func (d *linkDecks) filePort(c net.Conn) (int, error) {
	ask := func() error {
		var w linkWriter
		w.u32(2)
		w.Write(d.token[:])
		_, err := c.Write(w.Bytes())
		return err
	}
	if ask() != nil {
		return 0, errNetQuiet
	}
	asked, head := 1, make([]byte, 20)
	for n := 0; n < 64; n++ {
		if _, err := io.ReadFull(c, head); err != nil {
			break
		}
		switch binary.BigEndian.Uint32(head) {
		case 0: // a service: its name and port
			l := make([]byte, 4)
			if _, err := io.ReadFull(c, l); err != nil {
				return 0, errNetQuiet
			}
			size := binary.BigEndian.Uint32(l)
			if size > 512 {
				return 0, errNetQuiet
			}
			b := make([]byte, size+2)
			if _, err := io.ReadFull(c, b); err != nil {
				return 0, errNetQuiet
			}
			if utf16BE(b[:size]) == "FileTransfer" {
				if p := int(binary.BigEndian.Uint16(b[size:])); p != 0 {
					return p, nil
				}
			}
		case 1: // the time
			if _, err := io.ReadFull(c, make([]byte, 24)); err != nil {
				return 0, errNetQuiet
			}
		case 2: // it asks for ours (none); a deck may only listen from here on
			if asked < 2 {
				asked++
				if ask() != nil {
					return 0, errNetQuiet
				}
			}
		default:
			return 0, errNetQuiet
		}
	}
	return 0, errors.New("the other deck didn't say how to read its files")
}

// readLinkFile finds the stick among the deck's and reads its settings file.
func readLinkFile(c net.Conn, volume string) ([]byte, error) {
	say := func(id, code uint32, rest func(w *linkWriter)) error { // id: the question it belongs to
		var w linkWriter
		w.WriteString("fltx")
		w.u32(id)
		w.u32(code)
		if rest != nil {
			rest(&w)
		}
		b := binary.BigEndian.AppendUint32(nil, uint32(w.Len()))
		if _, err := c.Write(append(b, w.Bytes()...)); err != nil {
			return errNetQuiet
		}
		return nil
	}
	send := func(code uint32, rest func(w *linkWriter)) error { return say(0, code, rest) }
	// next waits for one kind of answer; others are left out.
	answered := false
	next := func(id uint32) (*linkReader, error) {
		l := make([]byte, 4)
		for n := 0; n < 1000; n++ {
			if _, err := io.ReadFull(c, l); err != nil {
				return nil, errNetQuiet
			}
			size := binary.BigEndian.Uint32(l)
			if size < 12 || size > linkMsg {
				return nil, errNetQuiet
			}
			b := make([]byte, size)
			if _, err := io.ReadFull(c, b); err != nil {
				return nil, errNetQuiet
			}
			r := &linkReader{b: b}
			if string(r.take(4)) != "fltx" {
				return nil, errNetQuiet
			}
			about, code := r.u32(), r.u32()
			if code == 0x7d2 { // it asks for our sticks, and waits: none
				if err := say(about, 3, func(w *linkWriter) { w.u32(0); w.WriteString("\x01\x01\x01") }); err != nil {
					return nil, err
				}
				answered = true
				if id == linkBye {
					return r, nil
				}
			}
			if about != 0 {
				continue
			}
			switch code {
			case id:
				return r, nil
			case 9: // it is being switched off
				return nil, errNetQuiet
			}
		}
		return nil, errNetQuiet
	}

	// Goodbye: not before its question is answered. It would wait for that, and its list of sticks with it.
	defer func() {
		for n := 0; n < 10; n++ {
			wait := 1500 * time.Millisecond
			if answered {
				wait = 200 * time.Millisecond
			}
			_ = c.SetReadDeadline(time.Now().Add(wait))
			if _, err := next(linkBye); err != nil {
				return
			}
		}
	}()
	if err := send(8, func(w *linkWriter) { w.u32(0xffffffff) }); err != nil { // Engine's own programs begin so: no name
		return nil, err
	}
	if err := send(0x7d2, func(w *linkWriter) { w.u32(0) }); err != nil {
		return nil, err
	}
	r, err := next(3)
	if err != nil {
		return nil, err
	}
	var sources []string
	for n := r.u32(); n > 0 && !r.bad; n-- {
		sources = append(sources, r.str())
	}
	source := pickSource(sources, volume)
	if source == "" {
		return nil, errors.New("the other deck doesn't list this stick")
	}

	name := "/" + source + "/" + stickDir + "/" + stickName
	if err := send(0x7d4, func(w *linkWriter) { w.str(name); w.u32(0) }); err != nil {
		return nil, err
	}
	if r, err = next(4); err != nil {
		return nil, err
	}
	high, size, tx := r.u32(), r.u32(), r.u32()
	if r.bad {
		return nil, errNetQuiet
	}
	if high != 0 || size > stickMaxBytes {
		_ = send(0x7d6, nil)
		return []byte{}, errors.New("the file is too big")
	}
	if size == 0 {
		return nil, errNetNone
	}
	// The deck chooses how much a piece holds, so the first one tells how many there are.
	pieces := func(from, to uint32) error {
		return send(0x7d5, func(w *linkWriter) {
			w.u32(0)
			w.u32(tx)
			w.u32(0)
			w.u32(from)
			w.u32(0)
			w.u32(to)
		})
	}
	if err := pieces(0, 0); err != nil {
		return nil, err
	}
	var out []byte
	for uint32(len(out)) < size {
		if r, err = next(5); err != nil {
			return nil, err
		}
		r.take(12)
		n := uint32(len(r.b))
		if r.bad || n == 0 {
			return nil, errNetQuiet
		}
		if len(out) == 0 && n < size {
			if err := pieces(1, (size-1)/n); err != nil {
				return nil, err
			}
		}
		out = append(out, r.b...)
	}
	_ = send(0x7d6, nil)
	return out[:size], nil
}

// pickSource: the deck's own name for the stick that a song's address calls volume ("MIX", "MIX (USB 1)").
func pickSource(sources []string, volume string) string {
	v := unescaped(volume)
	for _, same := range []func(string) bool{
		func(x string) bool { return x == volume },
		func(x string) bool { return x == v },
	} {
		for _, x := range sources {
			if same(x) && validDrive(x) {
				return x
			}
		}
	}
	bare := func(x string) string {
		if i := strings.LastIndex(x, " ("); i > 0 && strings.HasSuffix(x, ")") {
			return x[:i]
		}
		return x
	}
	hit := ""
	for _, x := range sources {
		if bare(x) == bare(v) && validDrive(x) {
			if hit != "" { // two sticks of that name: can't tell which
				return ""
			}
			hit = x
		}
	}
	return hit
}

type linkWriter struct{ bytes.Buffer }

func (w *linkWriter) u32(v uint32) { w.Write(binary.BigEndian.AppendUint32(nil, v)) }
func (w *linkWriter) u16(v int)    { w.Write(binary.BigEndian.AppendUint16(nil, uint16(v))) }
func (w *linkWriter) str(s string) {
	u := utf16.Encode([]rune(s))
	w.u32(uint32(2 * len(u)))
	for _, c := range u {
		w.u16(int(c))
	}
}

type linkReader struct {
	b   []byte
	bad bool // it was shorter than it should be
}

func (r *linkReader) take(n int) []byte {
	if r.bad || n > len(r.b) {
		r.bad = true
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *linkReader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (r *linkReader) str() string {
	n := r.u32()
	if n > linkMsg {
		r.bad = true
	}
	return utf16BE(r.take(int(n)))
}

func utf16BE(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}
