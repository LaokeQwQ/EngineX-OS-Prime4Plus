package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const otherDeck = "99e89023-6723-40ab-bb13-fdcbee75e4ef"

// standIn is the other deck: it calls out on UDP and hands out the files under root, like Engine does.
type standIn struct {
	root    string
	sources []string
	piece   int
	reqs    chan string // files asked for

	mu    sync.Mutex
	known map[string]bool // ids that called out
	calls []string        // ... "HOWDY", "EXIT"
	left  int             // connections that went without an answer to its question
}

func (d *standIn) start(t *testing.T) (addr string) {
	t.Helper()
	files, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d.reqs = make(chan string, 20)
	d.known = map[string]bool{}
	ears, err := (&net.ListenConfig{Control: shared}).ListenPacket(t.Context(), "udp4", fmt.Sprintf("127.255.255.255:%d", linkPort))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		b := make([]byte, 2048)
		for {
			n, _, err := ears.ReadFrom(b)
			if err != nil {
				return
			}
			r := &linkReader{b: bytes.Clone(b[:n])}
			if string(r.take(4)) != "airD" {
				continue
			}
			id := string(r.take(16))
			if r.str() != "Track Tags" {
				continue
			}
			action := strings.Trim(strings.TrimPrefix(r.str(), "DISCOVERER"), "_")
			d.mu.Lock()
			d.known[id] = action == "HOWDY"
			d.calls = append(d.calls, action)
			d.mu.Unlock()
		}
	}()
	port := linkPort
	token, _ := hex.DecodeString(strings.ReplaceAll(otherDeck, "-", ""))
	go func() {
		for {
			c, err := dir.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var w linkWriter
				w.u32(1) // the time
				w.Write(make([]byte, 40))
				w.u32(2)
				w.Write(token)
				_, _ = c.Write(w.Bytes())
				b := make([]byte, 20)
				if _, err := io.ReadFull(c, b); err != nil || binary.BigEndian.Uint32(b) != 2 {
					return
				}
				d.mu.Lock()
				ok := d.known[string(b[4:])] && bytes.Compare(b[4:], token) < 0
				d.mu.Unlock()
				if !ok { // it stays silent, as Engine does
					_, _ = io.Copy(io.Discard, c)
					return
				}
				w.Reset()
				for _, s := range []struct {
					n string
					p int
				}{{"StateMap", 1}, {"FileTransfer", files.Addr().(*net.TCPAddr).Port}} {
					w.u32(0)
					w.Write(token)
					w.str(s.n)
					w.u16(s.p)
				}
				_, _ = c.Write(w.Bytes())
				_, _ = io.Copy(io.Discard, c)
			}()
		}
	}()
	go func() {
		for {
			c, err := files.Accept()
			if err != nil {
				return
			}
			go d.files(c)
		}
	}()
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop); _ = ears.Close(); _ = files.Close(); _ = dir.Close() })
	go func() { // its call, as a broadcast on the loopback network
		s, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			return
		}
		defer s.Close()
		if rc, err := s.(*net.UDPConn).SyscallConn(); err == nil {
			_ = rc.Control(func(fd uintptr) { _ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1) })
		}
		var w linkWriter
		w.WriteString("airD")
		w.Write(token)
		for _, x := range []string{"sc live 4", "DISCOVERER_HOWDY_", "JC11", "4.0.0"} {
			w.str(x)
		}
		w.u16(dir.Addr().(*net.TCPAddr).Port)
		to := &net.UDPAddr{IP: net.IPv4(127, 255, 255, 255), Port: port}
		for {
			_, _ = s.WriteTo([]byte("junk"), to)
			_, _ = s.WriteTo(w.Bytes(), to)
			select {
			case <-stop:
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
	}()
	return dir.Addr().String()
}

func (d *standIn) files(c net.Conn) {
	defer c.Close()
	head := make([]byte, 4+16+4+24+2) // the caller's id and "FileTransfer"
	if _, err := io.ReadFull(c, head); err != nil || !bytes.Contains(head, []byte("\x00F\x00i\x00l\x00e")) {
		return
	}
	send := func(f func(w *linkWriter)) {
		var w linkWriter
		w.WriteString("fltx")
		f(&w)
		_, _ = c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(w.Len())), w.Bytes()...))
	}
	var data []byte
	asked, answered := false, false
	defer func() {
		d.mu.Lock()
		if asked && !answered {
			d.left++
		}
		d.mu.Unlock()
	}()
	for {
		l := make([]byte, 4)
		if _, err := io.ReadFull(c, l); err != nil {
			return
		}
		b := make([]byte, binary.BigEndian.Uint32(l))
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		r := &linkReader{b: b[8:]}
		if about := binary.BigEndian.Uint32(b[4:]); about == 77 {
			answered = r.u32() == 3 && r.u32() == 0 && string(r.b) == "\x01\x01\x01"
			continue
		}
		if !asked { // Engine's own question may come at any moment
			asked = true
			time.AfterFunc(50*time.Millisecond, func() { send(func(w *linkWriter) { w.u32(77); w.u32(0x7d2); w.u32(0) }) })
		}
		switch r.u32() {
		case 0x7d2:
			send(func(w *linkWriter) {
				w.u32(0)
				w.u32(3)
				w.u32(uint32(len(d.sources)))
				for _, s := range d.sources {
					w.str(s)
				}
				w.WriteString("\x01\x01\x01")
			})
		case 0x7d4:
			p := r.str()
			d.reqs <- p
			i := strings.Index(p[1:], "/")
			data, _ = os.ReadFile(filepath.Join(d.root, strings.TrimSuffix(p[1:i+1], " (USB 1)"), p[i+1:]))
			send(func(w *linkWriter) { w.u32(0); w.u32(4); w.u32(0); w.u32(uint32(len(data))); w.u32(5) })
		case 0x7d5:
			r.take(12)
			from := int(r.u32())
			r.u32()
			to := int(r.u32())
			for i := from; i <= to && i*d.piece < len(data); i++ {
				p := data[i*d.piece : min(len(data), (i+1)*d.piece)]
				send(func(w *linkWriter) {
					w.u32(0)
					w.u32(5)
					w.u32(0)
					w.u32(uint32(i * d.piece))
					w.u32(uint32(len(p)))
					w.Write(p)
				})
			}
		case 0x7d6:
			data = nil
		}
	}
}

func netLook(word string, pad int) string {
	return fmt.Sprintf(`{"trackTags":1,"rules":[{"words":[%q],"color":"#112233"}],"tint":0.3,"stripe":9,"saved":%q}`, word, strings.Repeat("x", pad))
}

func putLook(t *testing.T, root, stick, text string) {
	t.Helper()
	p := filepath.Join(root, stick, stickDir, stickName)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNetStick(t *testing.T) {
	linkPort, netRetry = 41337, []time.Duration{100 * time.Millisecond}
	defer func() { linkPort = 51337 }()
	t.Setenv("TRACK_TAGS_MEDIA_ROOT", t.TempDir())
	d := &standIn{root: t.TempDir(), sources: []string{"OLD", "MIX (USB 1)"}, piece: 5000}
	d.start(t)
	putLook(t, d.root, "MIX", netLook("theirs", 30000))
	s := &state{dir: t.TempDir(), deck: defaults(), cfg: defaults(), sticks: map[string]*stickState{}}
	key := "net:" + otherDeck + "/MIX"

	read := func(k string) {
		t.Helper()
		s.mu.Lock()
		if n := s.nets[k]; n != nil {
			n.at = time.Time{}
		}
		s.mu.Unlock()
		s.noteNets([]string{k})
		for i := 0; i < 1500; i++ {
			s.mu.Lock()
			busy := s.nets[k] != nil && s.nets[k].busy
			s.mu.Unlock()
			if !busy {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("still busy")
	}
	look := func() (deckLook, map[string]string, bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		m := s.deckLooksLocked()
		_, own := m[""]
		l, ok := m[key]
		if ok != own {
			t.Fatalf("the deck's own look must come along: %v", m)
		}
		return l, s.netWhyLocked(), ok
	}

	// Engine holds the port too: both must keep getting the calls.
	eng, err := (&net.ListenConfig{Control: shared}).ListenPacket(t.Context(), "udp4", ":41337")
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	read(key)
	l, why, ok := look()
	if !ok || why != nil || l.Rules[0].Words[0] != "theirs" || l.Stripe != 9 {
		t.Fatalf("%+v %v %v", l, why, ok)
	}
	if p := <-d.reqs; p != "/MIX (USB 1)/Track Tags/colours.json" {
		t.Fatal(p)
	}
	_ = eng.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := eng.ReadFrom(make([]byte, 999)); err != nil {
		t.Fatal("Engine's own link lost the calls:", err)
	}

	time.Sleep(50 * time.Millisecond)
	d.mu.Lock()
	if strings.Join(d.calls, " ") != "HOWDY EXIT" || d.left != 0 {
		t.Fatalf("%v, %d without an answer", d.calls, d.left)
	}
	d.mu.Unlock()

	// Changed there; the same again; broken; gone.
	rev := s.rev
	putLook(t, d.root, "MIX", netLook("newer", 0))
	read(key)
	if l, _, _ := look(); l.Rules[0].Words[0] != "newer" || s.rev != rev+1 {
		t.Fatalf("%+v %d", l, s.rev-rev)
	}
	if read(key); s.rev != rev+1 {
		t.Fatal("nothing changed, but the deck is told so")
	}
	for text, want := range map[string]string{`{"rules":[]}`: "mark", "{": "JSON", netLook("x", stickMaxBytes): "too big", "": errNetNone.Error()} {
		putLook(t, d.root, "MIX", text)
		read(key)
		if _, why, ok := look(); ok || !strings.Contains(why["MIX"], want) {
			t.Fatalf("%q: %v %v", want, why, ok)
		}
	}

	// Never asked for: this deck's own songs, names that aren't a stick's.
	noteNetID(otherDeck)
	s.nets = nil
	s.noteNets([]string{key})
	noteNetID("11e89023-6723-40ab-bb13-fdcbee75e4ef")
	s.noteNets([]string{"USB", "net:/MIX", "net:zz/MIX", "net:" + otherDeck + "/..", "net:" + otherDeck + "/a/b"})
	if len(s.nets) != 0 {
		t.Fatalf("%v", s.nets)
	}
	many := []string{}
	for i := range 30 {
		many = append(many, fmt.Sprintf("net:%s/S%d", otherDeck, i))
	}
	s.noteNets(many)
	s.mu.Lock()
	if len(s.nets) != netKeep {
		t.Errorf("%d sticks remembered", len(s.nets))
	}
	s.mu.Unlock()
	for _, k := range many[:netKeep] { // all done before the next test
		for busy := true; busy; time.Sleep(10 * time.Millisecond) {
			s.mu.Lock()
			busy = s.nets[k].busy
			s.mu.Unlock()
		}
	}
}

// A deck that goes away: what was read stays. One that never answers: the reason is told.
func TestNetStickGone(t *testing.T) {
	linkPort, netRetry, netListen = 41338, nil, time.Second
	defer func() { linkPort, netListen = 51337, 4*time.Second }()
	t.Setenv("TRACK_TAGS_MEDIA_ROOT", t.TempDir())
	s := &state{dir: t.TempDir(), deck: defaults(), cfg: defaults(), sticks: map[string]*stickState{}}
	l, err := parseStick([]byte(netLook("kept", 0)))
	if err != nil {
		t.Fatal(err)
	}
	a, b := &netStick{name: "A", has: true, look: l}, &netStick{name: "B"}
	s.nets = map[string]*netStick{"net:" + otherDeck + "/A": a, "net:" + otherDeck + "/B": b}
	done := make(chan bool, 2)
	go func() { s.readNet(a, otherDeck, "A"); done <- true }()
	go func() { s.readNet(b, otherDeck, "B"); done <- true }()
	<-done
	<-done
	if !a.has || a.err != "" || b.has || !strings.Contains(b.err, "wasn't heard") {
		t.Fatalf("%+v %+v", a, b)
	}
}

func TestLinkJunk(t *testing.T) {
	for _, b := range []string{"", "airD", "airD" + strings.Repeat("\xff", 40), strings.Repeat("\x00", 100)} {
		if _, _, ok := parseHowdy([]byte(b)); ok {
			t.Errorf("%q", b)
		}
	}
	junk := []string{"\x00\x00\x00\x05hello", "\xff\xff\xff\xffabc", "\x00\x00\x00\x10fltx\x00\x00\x00\x00\x00\x00\x00\x03\xff\xff\xff\xff"}
	for _, j := range junk {
		a, b := net.Pipe()
		go func() { _, _ = io.Copy(io.Discard, b) }()
		go func() { _, _ = b.Write([]byte(j)); _ = b.Close() }()
		if out, err := readLinkFile(a, "MIX"); err == nil || out != nil {
			t.Errorf("%q: %v %v", j, out, err)
		}
	}
	for v, want := range map[string]string{"MIX": "MIX (USB 1)", "MIX%20(USB%201)": "MIX (USB 1)", "MIX (USB 2)": "MIX (USB 1)", "TWO": "", "..": "", "SD": "SD"} {
		if got := pickSource([]string{"..", "SD", "MIX (USB 1)", "TWO (USB 1)", "TWO (USB 2)"}, v); got != want {
			t.Errorf("%s: %q", v, got)
		}
	}
}

func shared(_, _ string, c syscall.RawConn) error {
	return c.Control(func(fd uintptr) {
		_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, soReuse, 1)
	})
}
