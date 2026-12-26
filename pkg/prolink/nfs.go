package prolink

// Pioneer players export their SD and USB slots read-only over NFSv2 on UDP.
// This is the client side Deep Symmetry's crate-digger uses: portmapper (111)
// -> MOUNT v1 -> NFS v2 LOOKUP/READ, with path names in UTF-16LE. Replies come
// from any host on the LAN, so every field is bounds-checked and file sizes
// are capped. Read-only: no NFS procedure here changes anything on the player.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

const (
	rpcPortmap = 100000
	rpcMount   = 100005
	rpcNFS     = 100003
	nfsChunk   = 8192 // NFSv2's maximum READ size
	fhSize     = 32
)

// SlotExport is the NFS export of a status packet's media slot (2 = SD, 3 = USB).
func SlotExport(slot byte) (string, error) {
	switch slot {
	case 2:
		return "/B/", nil
	case 3:
		return "/C/", nil
	}
	return "", fmt.Errorf("prolink: slot %d has no NFS export", slot)
}

// NFSFile is what LOOKUP reports about a file.
type NFSFile struct {
	Size  uint32
	MTime uint32 // seconds
}

// NFSExport is one directory exported by a MOUNT v1 server (MOUNTPROC_EXPORT).
type NFSExport struct {
	Dir    string
	UTF8   bool     // true when ex_dir was encoded as UTF-8/ASCII rather than Pioneer UTF-16LE
	Groups []string // host/subnet access list entries from ex_groups
}

// NFSStatusError is a player's own word about a file it does not give, 2 for one that is not there.
type NFSStatusError struct {
	Path   string
	Status uint32
}

func (e *NFSStatusError) Error() string {
	return fmt.Sprintf("prolink: %s: NFS error %d", e.Path, e.Status)
}

// NFSAnswered is whether err is what the player said (no such medium, no such file) and not its silence.
func NFSAnswered(err error) bool {
	var mount *NFSMountError
	var status *NFSStatusError
	return errors.As(err, &mount) || errors.As(err, &status)
}

// NFSMountError is a non-zero MOUNT v1 status returned by mountd (for example 13 = NFSERR_ACCES).
type NFSMountError struct {
	Export string
	Status uint32
}

func (e *NFSMountError) Error() string {
	return fmt.Sprintf("prolink: mount %s failed (%d)", e.Export, e.Status)
}

// NFSClient reads files from one player. The zero Portmap means UDP 111. A nonzero
// SourcePort is the local UDP port calls are sent from (a computer's NFS server may
// want a privileged one); another is used when it is taken.
type NFSClient struct {
	IP         net.IP
	Portmap    int
	SourcePort int
	Timeout    time.Duration // per RPC attempt; default 1 s, three attempts
	UTF8       bool          // encode MOUNT/LOOKUP names as UTF-8 instead of Pioneer UTF-16LE
	portsMu    sync.Mutex
	ports      map[uint32]int
	pdbCache   *nfsPDBCache
}

// pioneerName encodes a path the way the players expect it.
func pioneerName(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[2*i:], v)
	}
	return b
}

func (c *NFSClient) encodeName(s string) []byte {
	if c.UTF8 {
		return []byte(s)
	}
	return pioneerName(s)
}

// decodeNFSName decodes an opaque dirpath/name from MOUNTPROC_EXPORT, reporting
// whether the wire bytes were UTF-8/ASCII (utf8=true) or Pioneer UTF-16LE (utf8=false).
func decodeNFSName(b []byte) (name string, utf8 bool) {
	if len(b) == 0 {
		return "", true
	}
	// Pioneer UTF-16LE paths are even-length and contain NUL high bytes for ASCII
	// path characters ('/', '\', ':', drive letters). UTF-8 paths never contain an
	// interior NUL byte (at most a single trailing C-string terminator).
	if len(b)%2 == 0 {
		hasInteriorNUL := bytes.IndexByte(b[:len(b)-1], 0) >= 0
		if hasInteriorNUL || (len(b) == 2 && b[0] != 0 && b[1] == 0) {
			return strings.TrimRight(decodeUTF16LE(b), "\x00"), false
		}
	}
	return strings.TrimRight(string(b), "\x00"), true
}

type xdr struct{ bytes.Buffer }

func (x *xdr) u32(v uint32) *xdr {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	x.Write(b[:])
	return x
}

func (x *xdr) opaque(b []byte) *xdr {
	x.u32(uint32(len(b)))
	x.Write(b)
	x.Write(make([]byte, (4-len(b)%4)%4))
	return x
}

type reader struct {
	b   []byte
	err error
}

func (r *reader) u32() uint32 {
	if r.err != nil || len(r.b) < 4 {
		r.err = errors.New("prolink: short NFS reply")
		return 0
	}
	v := binary.BigEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v
}

func (r *reader) fixed(n int) []byte {
	if r.err != nil || n < 0 || len(r.b) < n {
		r.err = errors.New("prolink: short NFS reply")
		return nil
	}
	v := r.b[:n]
	r.b = r.b[min((n+3)&^3, len(r.b)):]
	return v
}

func (r *reader) opaque(max int) []byte {
	n := r.u32()
	if r.err == nil && (max < 0 || uint64(n) > uint64(max) || uint64(n)+3 > uint64(^uint(0)>>1)) {
		r.err = errors.New("prolink: oversized NFS field")
	}
	if r.err != nil {
		return nil
	}
	pad := (int(n) + 3) &^ 3
	if len(r.b) < pad {
		if len(r.b) < int(n) {
			r.err = errors.New("prolink: short NFS reply")
			return nil
		}
		pad = int(n) // tolerate a missing pad on the last field
	}
	v := r.b[:n]
	r.b = r.b[pad:]
	return v
}

func rpcMessage(xid, prog, vers, proc uint32, args []byte) []byte {
	msg := &xdr{}
	msg.u32(xid).u32(0).u32(2).u32(prog).u32(vers).u32(proc)
	cred := &xdr{} // AUTH_UNIX: stamp, empty machine name, uid 0, gid 0, no groups
	cred.u32(0).opaque(nil).u32(0).u32(0).u32(0)
	msg.u32(1).opaque(cred.Bytes()).u32(0).u32(0)
	msg.Write(args)
	return msg.Bytes()
}

func rpcAccepted(r *reader, prog, proc uint32) (*reader, error) {
	if r.u32() != 1 || r.u32() != 0 {
		return nil, errors.New("prolink: NFS call rejected")
	}
	r.u32()
	r.opaque(400)
	if st := r.u32(); r.err != nil || st != 0 {
		return nil, fmt.Errorf("prolink: RPC program %d proc %d failed (%d)", prog, proc, st)
	}
	return r, nil
}

func (c *NFSClient) dial(port int) (*net.UDPConn, error) {
	remote := &net.UDPAddr{IP: c.IP, Port: port}
	conn, err := net.DialUDP("udp4", &net.UDPAddr{Port: c.SourcePort}, remote)
	// A pipelined copy keeps its socket. Concurrent lookups/copies must still
	// use a privileged port when the server requires one.
	if c.SourcePort > 0 && c.SourcePort < 1024 {
		for source := c.SourcePort - 1; source > 0 && errors.Is(err, syscall.EADDRINUSE); source-- {
			conn, err = net.DialUDP("udp4", &net.UDPAddr{Port: source}, remote)
		}
	}
	if err != nil && c.SourcePort != 0 {
		conn, err = net.DialUDP("udp4", nil, remote)
	}
	return conn, err
}

func (c *NFSClient) invalidatePort(prog uint32, port int) {
	if prog == rpcPortmap {
		return
	}
	c.portsMu.Lock()
	if c.ports[prog] == port {
		// A restarted peer rebinds both MOUNT and NFS; drop all cached ports for it.
		clear(c.ports)
	}
	c.portsMu.Unlock()
}

func (c *NFSClient) call(ctx context.Context, port int, prog, vers, proc uint32, args []byte) (*reader, error) {
	var id [4]byte
	_, _ = rand.Read(id[:])
	xid := binary.BigEndian.Uint32(id[:])
	msg := rpcMessage(xid, prog, vers, proc, args)
	conn, err := c.dial(port)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stopCancel := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopCancel()
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = time.Second
	}
	buf := make([]byte, 64<<10)
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// The read deadline below ends with ctx: the timer that cancels ctx may
		// not have run yet, and three such reads would be "no reply".
		if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
			return nil, context.DeadlineExceeded
		}
		if _, err := conn.Write(msg); err != nil {
			if errors.Is(err, syscall.ECONNREFUSED) {
				c.invalidatePort(prog, port)
			}
			return nil, err
		}
		deadline := time.Now().Add(timeout)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		_ = conn.SetReadDeadline(deadline)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					break // resend
				}
				if errors.Is(err, syscall.ECONNREFUSED) {
					c.invalidatePort(prog, port)
				}
				return nil, err
			}
			r := &reader{b: append([]byte(nil), buf[:n]...)}
			if r.u32() != xid || r.err != nil {
				continue // stale or foreign datagram
			}
			return rpcAccepted(r, prog, proc)
		}
	}
	c.invalidatePort(prog, port)
	return nil, fmt.Errorf("prolink: no reply from %s:%d", c.IP, port)
}

func (c *NFSClient) port(ctx context.Context, prog, vers uint32) (int, error) {
	c.portsMu.Lock()
	p0, ok := c.ports[prog]
	c.portsMu.Unlock()
	if ok {
		return p0, nil
	}
	pm := c.Portmap
	if pm == 0 {
		pm = 111
	}
	args := &xdr{}
	args.u32(prog).u32(vers).u32(17).u32(0) // GETPORT, UDP
	r, err := c.call(ctx, pm, rpcPortmap, 2, 3, args.Bytes())
	if err != nil {
		return 0, err
	}
	p := r.u32()
	if r.err != nil || p == 0 || p > 65535 {
		return 0, fmt.Errorf("prolink: program %d is not registered", prog)
	}
	c.portsMu.Lock()
	if c.ports == nil {
		c.ports = map[uint32]int{}
	}
	c.ports[prog] = int(p)
	c.portsMu.Unlock()
	return int(p), nil
}

// NFSPort asks the portmapper where NFSv2 (UDP) listens: a cheap reachability probe.
func (c *NFSClient) NFSPort(ctx context.Context) (int, error) { return c.port(ctx, rpcNFS, 2) }

// Exports asks MOUNT v1 (MOUNTPROC_EXPORT, procedure 5) which directories the server exports.
func (c *NFSClient) Exports(ctx context.Context) ([]NFSExport, error) {
	mp, err := c.port(ctx, rpcMount, 1)
	if err != nil {
		return nil, err
	}
	r, err := c.call(ctx, mp, rpcMount, 1, 5, nil)
	if err != nil {
		return nil, err
	}
	const (
		maxExports = 256
		maxGroups  = 64
	)
	var out []NFSExport
	for len(out) < maxExports {
		more := r.u32()
		if r.err != nil {
			return nil, r.err
		}
		if more == 0 {
			break
		}
		rawDir := r.opaque(1024)
		if r.err != nil {
			return nil, r.err
		}
		dir, isUTF8 := decodeNFSName(rawDir)
		var groups []string
		for len(groups) < maxGroups {
			gmore := r.u32()
			if r.err != nil {
				return nil, r.err
			}
			if gmore == 0 {
				break
			}
			rawGroup := r.opaque(255)
			if r.err != nil {
				return nil, r.err
			}
			grp, _ := decodeNFSName(rawGroup)
			if grp != "" {
				groups = append(groups, grp)
			}
		}
		if dir != "" {
			out = append(out, NFSExport{Dir: dir, UTF8: isUTF8, Groups: groups})
		}
	}
	return out, nil
}

// Lookup mounts export ("/C/") and walks path ("/PIONEER/rekordbox/export.pdb").
func (c *NFSClient) Lookup(ctx context.Context, export, path string) ([]byte, NFSFile, error) {
	var file NFSFile
	mp, err := c.port(ctx, rpcMount, 1)
	if err != nil {
		return nil, file, err
	}
	np, err := c.port(ctx, rpcNFS, 2)
	if err != nil {
		return nil, file, err
	}
	r, err := c.call(ctx, mp, rpcMount, 1, 1, (&xdr{}).opaque(c.encodeName(export)).Bytes())
	if err != nil {
		return nil, file, err
	}
	if st := r.u32(); r.err != nil || st != 0 {
		if r.err != nil {
			return nil, file, r.err
		}
		return nil, file, &NFSMountError{Export: export, Status: st}
	}
	fh := r.fixed(fhSize)
	if r.err != nil {
		return nil, file, r.err
	}
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	if len(parts) == 0 {
		return nil, file, errors.New("prolink: empty NFS path")
	}
	for _, name := range parts {
		if name == "." || name == ".." {
			return nil, file, errors.New("prolink: unsafe NFS path")
		}
		args := &xdr{}
		args.Write(fh)
		args.opaque(c.encodeName(name))
		r, err := c.call(ctx, np, rpcNFS, 2, 4, args.Bytes())
		if err != nil {
			return nil, file, err
		}
		if st := r.u32(); r.err != nil || st != 0 {
			return nil, file, &NFSStatusError{Path: path, Status: st}
		}
		fh = append([]byte(nil), r.fixed(fhSize)...)
		attr := r.fixed(68)
		if r.err != nil {
			return nil, file, r.err
		}
		file = NFSFile{Size: binary.BigEndian.Uint32(attr[20:]), MTime: binary.BigEndian.Uint32(attr[52:])}
	}
	return fh, file, nil
}

// Fetch reads a whole file of at most max bytes.
func (c *NFSClient) Fetch(ctx context.Context, export, path string, max uint32) ([]byte, NFSFile, error) {
	var b bytes.Buffer
	file, err := c.FetchTo(ctx, export, path, &b, max)
	return b.Bytes(), file, err
}

// FetchOn reads the rest of a file whose first bytes are here already, and returns all of it; with an error, what there is of it now.
func (c *NFSClient) FetchOn(ctx context.Context, export, path string, have []byte, max uint32) ([]byte, error) {
	fh, file, err := c.Lookup(ctx, export, path)
	if err != nil {
		return have, err
	}
	if file.Size > max || uint32(len(have)) > file.Size {
		return nil, fmt.Errorf("prolink: %s is %d bytes now, the limit is %d", path, file.Size, max)
	}
	port, err := c.port(ctx, rpcNFS, 2)
	if err != nil {
		return have, err
	}
	b := bytes.NewBuffer(have)
	err = c.readRest(ctx, port, fh, uint32(len(have)), file.Size, b, nfsReadWindow)
	return b.Bytes(), err
}

// FetchPrefix reads up to limit bytes and reports the size of the whole file.
func (c *NFSClient) FetchPrefix(ctx context.Context, export, path string, limit uint32) ([]byte, NFSFile, error) {
	fh, file, err := c.Lookup(ctx, export, path)
	if err != nil {
		return nil, file, err
	}
	port, err := c.port(ctx, rpcNFS, 2)
	if err != nil {
		return nil, file, err
	}
	var b bytes.Buffer
	err = c.readFile(ctx, port, fh, min(limit, file.Size), &b, nfsReadWindow)
	return b.Bytes(), file, err
}

// FetchTo streams a bounded file in order while several 8 KiB READs are in flight.
func (c *NFSClient) FetchTo(ctx context.Context, export, path string, w io.Writer, max uint32) (NFSFile, error) {
	fh, file, err := c.Lookup(ctx, export, path)
	if err != nil {
		return file, err
	}
	if file.Size > max {
		return file, fmt.Errorf("prolink: %s is %d bytes, over the %d limit", path, file.Size, max)
	}
	if p, ok := w.(*fetchProgress); ok {
		p.total = int64(file.Size)
	}
	np, err := c.port(ctx, rpcNFS, 2)
	if err != nil {
		return file, err
	}
	return file, c.readFile(ctx, np, fh, file.Size, w, nfsReadWindow)
}
