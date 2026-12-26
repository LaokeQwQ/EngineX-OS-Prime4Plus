package prolink

// Read-only portmapper + MOUNT v1 + NFS v2 over UDP, serving one drive as a
// player's USB slot ("/C/") the way Pioneer players export theirs (#63). It is
// the server side of nfs.go. Requests come from anyone on the LAN, so:
// nothing is ever written, every name is one plain path component, symlinks
// are refused at every step, and file handles are opaque indexes into a
// bounded table, so a handle can never name a path outside the root.

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/text/unicode/norm"
)

const (
	nfsOK     = 0
	nfsNoEnt  = 2
	nfsIO     = 5
	nfsAccess = 13
	nfsNotDir = 20
	nfsROFS   = 30
	nfsStale  = 70
	maxHandle = 1 << 17 // paths remembered before the table restarts (old handles go stale)
)

// NFSServer serves Root. Start it with Serve; Close stops it.
type NFSServer struct {
	Root      string
	Available func() bool // optional media-generation guard
	// StreamDirs are served as /EngineX_Stream: a name is looked up in each
	// directory in turn, each pinned like Root.
	StreamDirs []string
	// Streams is served as a second export, "/B/": the SD slot of our player. Root may be "" then.
	Streams Streams
	files   *streamFiles
	// READs of songs that are still coming in, by asker and call: they are answered from a goroutine of their own, so the
	// other players and the other songs never wait behind one, and a repeated call is not served twice.
	waiting map[string]bool

	mu      sync.Mutex
	gen     uint32
	paths   []string // handle index -> path relative to Root ("" is the root)
	index   map[string]uint32
	conns   []*net.UDPConn
	streams []*os.Root
	wg      sync.WaitGroup

	// rootInfo is Root as Listen found it. Each request opens Root afresh and refuses a
	// different directory there; holding it open kept the stick busy, so Eject failed.
	rootInfo os.FileInfo
}

// Listen binds the portmapper on pmAddr (":111" on a deck) and MOUNT+NFS on
// one ephemeral port of the same IP.
func (s *NFSServer) Listen(pmAddr string) error {
	s.mu.Lock()
	active := len(s.conns) != 0
	s.mu.Unlock()
	if active {
		return errors.New("prolink: nfs server already listening")
	}
	var rootInfo os.FileInfo
	if s.Root != "" || s.Streams == nil {
		root, err := os.OpenRoot(s.Root)
		if err != nil {
			return err
		}
		rootInfo, err = root.Stat(".")
		root.Close()
		if err != nil {
			return err
		}
	}
	pa, err := net.ResolveUDPAddr("udp4", pmAddr)
	if err != nil {
		return err
	}
	pm, err := net.ListenUDP("udp4", pa)
	if err != nil {
		return err
	}
	svc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: pa.IP})
	if err != nil {
		pm.Close()
		return err
	}
	var g [4]byte
	_, _ = rand.Read(g[:])
	s.mu.Lock()
	if len(s.conns) != 0 { // lost a race with another Listen
		s.mu.Unlock()
		pm.Close()
		svc.Close()
		return errors.New("prolink: nfs server already listening")
	}
	s.gen = binary.BigEndian.Uint32(g[:])
	s.paths, s.index = []string{""}, map[string]uint32{"": 0}
	s.conns = []*net.UDPConn{pm, svc}
	s.rootInfo = rootInfo
	s.files, s.waiting = nil, map[string]bool{}
	if s.Streams != nil {
		if s.files, _ = s.Streams.(*streamFiles); s.files == nil {
			s.files = &streamFiles{Streams: s.Streams}
		}
	}
	s.streams = nil
	for _, d := range s.StreamDirs {
		if r, err := os.OpenRoot(d); err == nil {
			s.streams = append(s.streams, r)
		}
	}
	s.mu.Unlock()
	port := uint32(svc.LocalAddr().(*net.UDPAddr).Port)
	for _, c := range s.conns {
		s.wg.Add(1)
		go func(c *net.UDPConn) {
			defer s.wg.Done()
			s.serve(c, port)
		}(c)
	}
	return nil
}

// PortmapPort is the bound portmapper port (for tests on an ephemeral port).
func (s *NFSServer) PortmapPort() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.conns) == 0 {
		return 0
	}
	return s.conns[0].LocalAddr().(*net.UDPAddr).Port
}

// Close closes both sockets and waits for the goroutines to end.
func (s *NFSServer) Close() {
	s.mu.Lock()
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for _, c := range conns {
		c.Close()
	}
	s.wg.Wait()
	s.mu.Lock()
	s.rootInfo = nil
	for _, r := range s.streams {
		r.Close()
	}
	s.streams = nil
	files := s.files
	s.mu.Unlock()
	if files != nil {
		files.release()
	}
}

// nfsServed is the most a READ brings at once. NFSv2 ends at 8 KB; a CDJ-3000 asks for 16 to 32 KB and gets them from rekordbox
// in one datagram, so a shorter answer would look like the end of the song.
const nfsServed = 60 << 10

// setRoot puts another drive in the place of the one that is served, "" for none. Handles of files of the old one are stale; those of
// the streaming songs stay good, so a song that plays from there is not touched.
func (s *NFSServer) setRoot(dir string) {
	var info os.FileInfo
	if dir != "" {
		if root, err := os.OpenRoot(dir); err == nil {
			info, _ = root.Stat(".")
			root.Close()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Root, s.rootInfo = dir, info
	for i, p := range s.paths {
		if !strings.HasPrefix(p, streamHandle) {
			delete(s.index, p)
			s.paths[i] = goneHandle
		}
	}
}

// goneHandle stands in the table of handles for a file of a drive that was taken out.
const goneHandle = "\x00gone"

// at is the drive that is served, and what it was when it came.
func (s *NFSServer) at() (string, os.FileInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Root, s.rootInfo
}

// hasRoot: there is a drive to serve.
func (s *NFSServer) hasRoot() bool {
	root, _ := s.at()
	return root != "" || s.Streams == nil
}

const (
	// streamReadWait is the longest a player waits for a piece of a song that is still coming in; then it is told that it cannot
	// read it, its ordinary "cannot load". A real player waited 0.9 s for one READ and did not repeat it (S15a of Deep Symmetry's
	// captures); longer is not known, so a song that comes in slowly gets one READ after the other, never a held one.
	streamReadWait = 3 * time.Second
	// streamReadsHeld is how many READs may wait at once.
	streamReadsHeld = 24
)

func (s *NFSServer) serve(c *net.UDPConn, port uint32) {
	_ = c.SetWriteBuffer(1 << 20) // several answers of nfsServed at once
	buf := make([]byte, 9000)
	for {
		n, addr, err := c.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(20 * time.Millisecond) // do not spin on a persistent error
			continue
		}
		reply, late := s.answer(buf[:n], port)
		if reply != nil {
			_, _ = c.WriteToUDP(reply, addr)
		}
		if late == nil {
			continue
		}
		call := addr.String() + "/" + string(buf[:min(n, 4)])
		s.mu.Lock()
		busy := s.waiting[call] || len(s.waiting) >= streamReadsHeld
		if !busy {
			s.waiting[call] = true
			s.wg.Add(1)
		}
		s.mu.Unlock()
		if busy {
			continue
		}
		go func() {
			defer s.wg.Done()
			reply := late()
			s.mu.Lock()
			delete(s.waiting, call)
			s.mu.Unlock()
			if reply != nil {
				_, _ = c.WriteToUDP(reply, addr)
			}
		}()
	}
}

func decodeUTF16LE(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// handle answers one RPC call, or returns nil to drop it. It waits for a song that is still coming in.
func (s *NFSServer) handle(b []byte, port uint32) []byte {
	reply, late := s.answer(b, port)
	if late != nil {
		return late()
	}
	return reply
}

// answer is handle without the waiting: late, when there is one, makes the reply once the bytes are here.
func (s *NFSServer) answer(b []byte, port uint32) (reply []byte, late func() []byte) {
	reply = s.call(b, port, &late)
	if late != nil {
		return nil, late
	}
	return reply, nil
}

func (s *NFSServer) call(b []byte, port uint32, late *func() []byte) []byte {
	r := &reader{b: b}
	xid := r.u32()
	if r.u32() != 0 || r.u32() != 2 { // CALL, RPC v2
		return nil
	}
	prog, vers, proc := r.u32(), r.u32(), r.u32()
	r.u32()
	r.opaque(400) // credentials
	r.u32()
	r.opaque(400) // verifier
	if r.err != nil {
		return nil
	}
	out := &xdr{}
	out.u32(xid).u32(1).u32(0).u32(0).u32(0) // REPLY, MSG_ACCEPTED, AUTH_NULL verifier
	accept := func(st uint32) []byte { return out.u32(st).Bytes() }
	switch {
	case prog == rpcPortmap && vers == 2 && proc == 0, prog == rpcMount && proc == 0, prog == rpcNFS && vers == 2 && proc == 0:
		return accept(0) // NULL
	case prog == rpcPortmap && vers == 2 && proc == 3: // GETPORT
		p, v := r.u32(), r.u32()
		protocol := r.u32()
		r.u32()
		if r.err != nil {
			return nil
		}
		out.u32(0)
		if protocol == 17 && (p == rpcMount && v == 1 || p == rpcNFS && v == 2) {
			return out.u32(port).Bytes()
		}
		return out.u32(0).Bytes()
	case prog == rpcMount && vers == 1 && proc == 1: // MNT
		dir := r.opaque(1024)
		if r.err != nil {
			return nil
		}
		out.u32(0)
		switch p := decodeUTF16LE(dir); {
		case (p == "/C/" || p == "/C") && s.hasRoot():
			out.u32(nfsOK)
			out.Write(s.fh(""))
		case (p == "/B/" || p == "/B") && s.files != nil && s.files.current() != nil:
			out.u32(nfsOK)
			out.Write(s.fh(streamHandle))
		default:
			linkNote("a player wants to mount a medium we do not have (%q)", strings.Map(func(r rune) rune {
				if r > ' ' && r < 0x7f {
					return r
				}
				return -1
			}, p[:min(len(p), 8)]))
			out.u32(nfsNoEnt)
		}
		return out.Bytes()
	case prog == rpcMount && vers == 1 && proc == 3: // UMNT
		return accept(0)
	case prog == rpcMount && vers == 1 && proc == 5: // EXPORT
		out.u32(0) // SUCCESS
		if s.files != nil && s.files.current() != nil {
			out.u32(1).opaque(pioneerName("/B/")).u32(1).opaque([]byte("*")).u32(0)
		}
		if s.hasRoot() && (s.Available == nil || s.Available()) {
			out.u32(1).opaque(pioneerName("/C/")).u32(1).opaque([]byte("*")).u32(0)
		}
		return out.u32(0).Bytes()
	case prog == rpcNFS && vers == 2:
		out.u32(0)
		return s.nfs(proc, r, out, late)
	case prog == rpcPortmap || prog == rpcMount || prog == rpcNFS:
		return accept(3) // PROC_UNAVAIL
	}
	return accept(1) // PROG_UNAVAIL
}

func (s *NFSServer) nfs(proc uint32, r *reader, out *xdr, late *func() []byte) []byte {
	switch proc {
	case 2, 8, 9, 10, 11, 12, 13, 14, 15: // SETATTR, WRITE, CREATE, REMOVE, RENAME, LINK, SYMLINK, MKDIR, RMDIR
		return out.u32(nfsROFS).Bytes()
	}
	rel, ok := s.lookupFH(r.fixed(fhSize))
	if r.err != nil {
		return nil
	}
	if ok && strings.HasPrefix(rel, streamHandle) {
		return s.nfsStream(proc, strings.TrimPrefix(strings.TrimPrefix(rel, streamHandle), "/"), r, out, late)
	}
	if !ok || s.Available != nil && !s.Available() {
		return out.u32(nfsStale).Bytes()
	}
	var fs *os.Root
	if proc == 1 || proc == 4 || proc == 6 || proc == 16 {
		if _, _, isStream := s.stream(rel); !isStream && s.rootInfo != nil {
			var err error
			fs, err = s.openRoot()
			if err != nil {
				return out.u32(nfsNoEnt).Bytes()
			}
			defer fs.Close()
		}
	}
	switch proc {
	case 1: // GETATTR
		fi, st := s.statIn(fs, rel)
		if st != nfsOK {
			return out.u32(st).Bytes()
		}
		out.u32(nfsOK)
		s.fattr(out, rel, fi)
	case 4: // LOOKUP
		name := decodeUTF16LE(r.opaque(1024))
		if r.err != nil {
			return nil
		}
		child, st := s.childIn(fs, rel, name)
		if st != nfsOK {
			noteLookup(rel, name, st)
			return out.u32(st).Bytes()
		}
		fi, st := s.statIn(fs, child)
		if st != nfsOK {
			noteLookup(rel, name, st)
			return out.u32(st).Bytes()
		}
		out.u32(nfsOK)
		out.Write(s.fh(child))
		s.fattr(out, child, fi)
	case 6: // READ
		off, count := r.u32(), r.u32()
		r.u32()
		if r.err != nil {
			return nil
		}
		fi, st := s.statIn(fs, rel)
		if st == nfsOK && !fi.Mode().IsRegular() {
			st = nfsAccess
		}
		var data []byte
		if st == nfsOK {
			data, st = s.read(rel, off, min(count, nfsServed))
		}
		if st != nfsOK {
			linkNote("a player could not read %s at %d KB: state %d", fileKind(rel), off>>10, st)
			return out.u32(st).Bytes()
		}
		out.u32(nfsOK)
		s.fattr(out, rel, fi)
		out.opaque(data)
	case 16: // READDIR
		cookie, count := r.u32(), r.u32()
		if r.err != nil {
			return nil
		}
		fi, st := s.statIn(fs, rel)
		if st == nfsOK && !fi.IsDir() {
			st = nfsNotDir
		}
		if st != nfsOK {
			return out.u32(st).Bytes()
		}
		entries, err := s.readDirIn(fs, rel)
		if err != nil {
			return out.u32(nfsIO).Bytes()
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		out.u32(nfsOK)
		budget, eof := int(min(count, 8192))-16, uint32(1)
		for i := int(min(uint64(cookie), uint64(len(entries)))); i < len(entries); i++ {
			e := entries[i]
			if e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := pioneerName(e.Name())
			if budget -= 16 + len(name) + 3; budget < 0 {
				eof = 0
				break
			}
			out.u32(1).u32(fileID(path.Join(rel, e.Name()))).opaque(name).u32(uint32(i + 1))
		}
		out.u32(0).u32(eof)
	case 17: // STATFS
		root, _ := s.at()
		var fs syscall.Statfs_t
		if err := syscall.Statfs(root, &fs); err != nil {
			return out.u32(nfsIO).Bytes()
		}
		out.u32(nfsOK).u32(nfsChunk).u32(uint32(fs.Bsize)).u32(uint32(min(uint64(fs.Blocks), uint64(1<<32-1)))).u32(uint32(min(uint64(fs.Bfree), uint64(1<<32-1)))).u32(uint32(min(uint64(fs.Bavail), uint64(1<<32-1))))
	default:
		out.Truncate(out.Len() - 4)
		return out.u32(3).Bytes() // PROC_UNAVAIL
	}
	return out.Bytes()
}

// streamHandle stands in front of the paths of "/B/" in the table of handles; no path of a drive begins like that.
const streamHandle = "\x00B"

// nfsStream answers for the streaming songs.
func (s *NFSServer) nfsStream(proc uint32, rel string, r *reader, out *xdr, late *func() []byte) []byte {
	attr := func(out *xdr, p string, i streamInfo) {
		kind, mode := uint32(1), uint32(0o100444)
		if i.dir {
			kind, mode = 2, 0o40555
		}
		size, t := uint32(min(i.size, 1<<32-1)), uint32(i.mod.Unix())
		out.u32(kind).u32(mode).u32(1).u32(0).u32(0).u32(size).u32(4096).u32(0).u32((size + 511) / 512).u32(2).u32(fileID(p))
		for i := 0; i < 3; i++ {
			out.u32(t).u32(0)
		}
	}
	head := bytes.Clone(out.Bytes())
	// soon answers now when it can. What has to wait for a file that is being made or fetched does so beside: the songs that other players
	// read go on meanwhile.
	soon := func(answer func(out *xdr, wait time.Duration) error, wait time.Duration) []byte {
		try := func(wait time.Duration) ([]byte, error) {
			again := &xdr{}
			again.Write(head)
			err := answer(again, wait)
			return again.Bytes(), err
		}
		b, err := try(0)
		if errors.Is(err, ErrNotYet) {
			*late = func() []byte {
				b, _ := try(wait)
				return b
			}
		}
		return b
	}
	switch proc {
	case 1: // GETATTR
		return soon(func(out *xdr, wait time.Duration) error {
			i, st, err := s.files.stat(rel, false, wait)
			if out.u32(st); st == nfsOK {
				attr(out, rel, i)
			}
			return err
		}, streamAnalysisWait)
	case 4: // LOOKUP
		name := decodeUTF16LE(r.opaque(1024))
		if r.err != nil {
			return nil
		}
		child, ok := s.files.lookup(rel, name)
		if !ok {
			noteLookup("streams/"+rel, name, nfsNoEnt)
			return out.u32(nfsNoEnt).Bytes()
		}
		return soon(func(out *xdr, wait time.Duration) error {
			i, st, err := s.files.stat(child, true, wait)
			if out.u32(st); st == nfsOK {
				out.Write(s.fh(streamHandle + "/" + child))
				attr(out, child, i)
			} else if err == nil || wait > 0 {
				noteLookup("streams/"+rel, name, st)
			}
			return err
		}, streamAnalysisWait)
	case 6: // READ
		off, count := r.u32(), r.u32()
		r.u32()
		if r.err != nil {
			return nil
		}
		return soon(func(out *xdr, wait time.Duration) error {
			i, st, err := s.files.stat(rel, false, wait)
			if st == nfsOK && i.dir {
				st = nfsAccess
			}
			if st != nfsOK {
				out.u32(st)
				return err
			}
			data, st, err := s.files.read(rel, int64(off), int(min(count, nfsServed)), wait)
			if out.u32(st); st == nfsOK {
				attr(out, rel, i)
				out.opaque(data)
			}
			return err
		}, streamReadWait)
	case 16: // READDIR
		cookie, count := r.u32(), r.u32()
		if r.err != nil {
			return nil
		}
		t := s.files.current()
		if t == nil {
			return out.u32(nfsStale).Bytes()
		}
		names, ok := t.dirs[rel]
		if !ok {
			return out.u32(nfsNotDir).Bytes()
		}
		out.u32(nfsOK)
		budget, eof := int(min(count, 8192))-16, uint32(1)
		for i := int(min(uint64(cookie), uint64(len(names)))); i < len(names); i++ {
			name := pioneerName(names[i])
			if budget -= 16 + len(name) + 3; budget < 0 {
				eof = 0
				break
			}
			out.u32(1).u32(fileID(path.Join(rel, names[i]))).opaque(name).u32(uint32(i + 1))
		}
		out.u32(0).u32(eof)
	case 17: // STATFS
		out.u32(nfsOK).u32(nfsChunk).u32(4096).u32(1 << 20).u32(0).u32(0)
	default:
		out.Truncate(out.Len() - 4)
		return out.u32(3).Bytes() // PROC_UNAVAIL
	}
	return out.Bytes()
}

// noteLookup says what a player looked for and did not find, without its name.
func noteLookup(dir, name string, st uint32) {
	level := 1
	if dir != "" {
		level += 1 + strings.Count(dir, "/")
	}
	linkNote("a player looked for %s on level %d of a medium and did not get it: state %d", fileKind(name), level, st)
}

// fileKind is a file's ending when it is one that a player reads.
func fileKind(name string) string {
	switch ext := strings.ToLower(path.Ext(name)); ext {
	case ".mp3", ".m4a", ".mp4", ".aac", ".flac", ".wav", ".aif", ".aiff", ".pdb", ".db", ".dat", ".ext", ".2ex", ".jpg":
		return "a " + ext + " file"
	}
	return "a folder or another file"
}

// child resolves one path component below dir. Names that are not a single
// plain component are refused; a case-insensitive match is accepted, as on
// the FAT/exFAT sticks players use.
func (s *NFSServer) child(dir, name string) (string, uint32) {
	return s.childIn(nil, dir, name)
}

func (s *NFSServer) childIn(fs *os.Root, dir, name string) (string, uint32) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", nfsNoEnt
	}
	rel := path.Join(dir, name)
	if _, err := s.lstatIn(fs, rel); err == nil {
		return rel, nfsOK
	}
	entries, err := s.readDirIn(fs, dir)
	if err != nil {
		return "", nfsNoEnt
	}
	for _, e := range entries {
		if strings.EqualFold(norm.NFC.String(e.Name()), norm.NFC.String(name)) {
			return path.Join(dir, e.Name()), nfsOK
		}
	}
	return "", nfsNoEnt
}

// stat refuses a path if any component is a symlink.
func (s *NFSServer) stat(rel string) (os.FileInfo, uint32) {
	return s.statIn(nil, rel)
}

func (s *NFSServer) statIn(fs *os.Root, rel string) (os.FileInfo, uint32) {
	p := ""
	var fi os.FileInfo
	var err error
	parts := strings.Split(rel, "/")
	if rel == "" {
		parts = nil
	}
	if fi, err = s.lstatIn(fs, p); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return nil, nfsNoEnt
	}
	for _, part := range parts {
		p = filepath.Join(p, part)
		if fi, err = s.lstatIn(fs, p); err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return nil, nfsNoEnt
		}
	}
	return fi, nfsOK
}

// stream maps /EngineX_Stream/<rest> to the stream directory holding rest
// (rest "" is the virtual directory itself: the first stream directory).
func (s *NFSServer) stream(rel string) (*os.Root, string, bool) {
	first, rest, _ := strings.Cut(rel, "/")
	if first != StreamPrefix || len(s.streams) == 0 {
		return nil, "", false
	}
	if rest == "" {
		return s.streams[0], ".", true
	}
	for _, r := range s.streams {
		if _, err := r.Lstat(rest); err == nil {
			return r, rest, true
		}
	}
	return s.streams[0], rest, true
}

func (s *NFSServer) lstatIn(fs *os.Root, rel string) (os.FileInfo, error) {
	if r, sub, ok := s.stream(rel); ok {
		return r.Lstat(sub)
	}
	root, info := s.at()
	if info != nil {
		fs, err := s.openRoot()
		if err != nil {
			return nil, err
		}
		defer fs.Close()
		if rel == "" {
			rel = "."
		}
		return fs.Lstat(rel)
	}
	if root == "" {
		return nil, os.ErrNotExist
	}
	return os.Lstat(filepath.Join(root, rel))
}

func (s *NFSServer) readDirIn(fs *os.Root, rel string) ([]os.DirEntry, error) {
	if r, sub, ok := s.stream(rel); ok {
		if sub == "." { // the virtual directory lists every stream directory
			var all []os.DirEntry
			for _, r := range s.streams {
				all = append(all, rootDir(r, ".")...)
			}
			return all, nil
		}
		return rootDir(r, sub), nil
	}
	if root, info := s.at(); info == nil {
		if root == "" {
			return nil, os.ErrNotExist
		}
		return os.ReadDir(filepath.Join(root, rel))
	}
	opened, err := s.openRoot()
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	if rel == "" {
		rel = "."
	}
	f, err := opened.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// EjectingDir holds the edisksd hook's mark of an Eject of a mounted volume, made anew with each attempt and kept
// until the volume is mounted again (tests move it). Who reads asks EjectingNow; who writes to the drive goes by the mark itself.
var EjectingDir = "/run"

// EjectingMark is that mark for a mount path: FNV-1a 64 of the path, as the hook names it.
func EjectingMark(root string) string {
	h := fnv.New64a()
	h.Write([]byte(root))
	return filepath.Join(EjectingDir, fmt.Sprintf("enginex-ejecting-%016x", h.Sum64()))
}

// ejectingFor is how long after its last try an Eject goes on for sure: Engine tries once a second.
const ejectingFor = 4 * time.Second

// EjectingNow reports whether the drive mounted at root is being ejected in this moment. The mount hook makes the mark anew with each
// of Engine's tries, one a second for half a minute, and it stays when they were in vain: an old mark holds nobody up. Whoever reads
// a drive's files for longer than a moment asks this, and lets go (discussion 554).
func EjectingNow(root string) bool {
	st, err := os.Lstat(EjectingMark(root))
	if err != nil {
		return false
	}
	age := time.Since(st.ModTime())
	return age > -ejectingFor && age < ejectingFor
}

// openRoot opens Root for one request, refusing it once another directory is there
// (the stick was replaced or remounted elsewhere) or while Engine ejects it, so a
// peer's reads cannot keep it busy. The caller closes it.
func (s *NFSServer) openRoot() (*os.Root, error) {
	root, info := s.at()
	if info == nil {
		return nil, os.ErrNotExist
	}
	if EjectingNow(root) { // not after an Eject that failed: the linked players would have lost the drive until it is put in again
		return nil, errors.New("prolink: export root is being ejected")
	}
	fs, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	if fi, err := fs.Stat("."); err != nil || !os.SameFile(fi, info) {
		fs.Close()
		return nil, errors.New("prolink: export root replaced")
	}
	return fs, nil
}

// file is a whole small file of the drive (an analysis file, a cover), under the rules of every READ: no symlink, no other
// directory at the same place, not while the drive is being ejected.
func (s *NFSServer) file(rel string) ([]byte, error) {
	fi, st := s.stat(rel)
	if st != nfsOK || !fi.Mode().IsRegular() || fi.Size() > maxAnalysisFile {
		return nil, os.ErrNotExist
	}
	fs, err := s.openRoot()
	if err != nil {
		return nil, err
	}
	f, err := fs.Open(rel)
	fs.Close()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBounded(f)
}

func (s *NFSServer) read(rel string, off, count uint32) ([]byte, uint32) {
	var f *os.File
	var err error
	if r, sub, ok := s.stream(rel); ok {
		f, err = r.Open(sub)
	} else if root, info := s.at(); info != nil {
		var fs *os.Root
		if fs, err = s.openRoot(); err == nil {
			f, err = fs.Open(rel)
			fs.Close() // the open file keeps its own reference until read returns
		}
	} else if root == "" {
		err = os.ErrNotExist
	} else {
		f, err = os.Open(filepath.Join(root, rel))
	}
	if err != nil {
		return nil, nfsIO
	}
	defer f.Close()
	b := make([]byte, count)
	n, err := f.ReadAt(b, int64(off))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nfsIO
	}
	return b[:n], nfsOK
}

func fileID(rel string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(rel))
	return h.Sum32() | 1
}

func (s *NFSServer) fattr(out *xdr, rel string, fi os.FileInfo) {
	kind, mode := uint32(1), uint32(0o100444)
	if fi.IsDir() {
		kind, mode = 2, 0o40555
	}
	size := uint32(min(uint64(max(fi.Size(), 0)), uint64(1<<32-1)))
	blocks := uint32((uint64(size) + 511) / 512)
	t := uint32(fi.ModTime().Unix())
	out.u32(kind).u32(mode).u32(1).u32(0).u32(0).u32(size).u32(4096).u32(0).u32(blocks).u32(1).u32(fileID(rel))
	for i := 0; i < 3; i++ {
		out.u32(t).u32(0)
	}
}

func (s *NFSServer) fh(rel string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.index[rel]
	if !ok {
		if len(s.paths) >= maxHandle {
			s.gen++
			s.paths, s.index = []string{""}, map[string]uint32{"": 0}
		}
		i = uint32(len(s.paths))
		s.paths = append(s.paths, rel)
		s.index[rel] = i
	}
	b := make([]byte, fhSize)
	binary.BigEndian.PutUint32(b, s.gen)
	binary.BigEndian.PutUint32(b[4:], i)
	return b
}

func (s *NFSServer) lookupFH(b []byte) (string, bool) {
	if len(b) != fhSize {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := binary.BigEndian.Uint32(b[4:])
	if binary.BigEndian.Uint32(b) != s.gen || uint64(i) >= uint64(len(s.paths)) {
		return "", false
	}
	return s.paths[i], true
}

func rootDir(r *os.Root, rel string) []os.DirEntry {
	f, err := r.Open(rel)
	if err != nil {
		return nil
	}
	defer f.Close()
	entries, _ := f.ReadDir(-1)
	return entries
}
