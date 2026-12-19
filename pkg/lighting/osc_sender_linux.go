//go:build linux

package lighting

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

const MaestroOSCPort = 7672

var ErrOSCDestination = errors.New("OSC requires explicit loopback or a directly connected private IPv4 unicast address")
var ErrOSCBusy = errors.New("OSC dropped: rate limit, concurrent send or socket busy")

// MaestroOSCConfig is explicit opt-in: an empty destination does not open a
// socket. IPv4 literals only; no discovery, DNS or multicast on the beat loop.
type MaestroOSCConfig struct {
	IP    string
	Port  uint16 // 0 uses the documented MaestroDMX port
	MaxHz int    // 0 uses 20; hard maximum 60 per sender
}

// A non-loopback target must match a live on-link prefix. Reject ambiguous
// network and directed-broadcast addresses, even across overlapping subnets.
func unicastOK(ip netip.Addr, prefixes []netip.Prefix) bool {
	if ip == netip.MustParseAddr("127.0.0.1") {
		return true
	}
	if !ip.Is4() || !ip.IsPrivate() {
		return false
	}
	found := false
	for _, prefix := range prefixes {
		if !prefix.Addr().Is4() || !prefix.Contains(ip) {
			continue
		}
		found = true
		if prefix.Bits() > 30 {
			continue
		} // point-to-point /31 and host /32 have no broadcast
		a := ip.As4()
		netaddr := prefix.Masked().Addr().As4()
		host := binaryIPv4(a) ^ binaryIPv4(netaddr)
		if host == 0 || host == ^uint32(0)>>prefix.Bits() {
			return false
		}
	}
	return found
}
func binaryIPv4(a [4]byte) uint32 {
	return uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
}

func localPrefixes() ([]netip.Prefix, error) {
	ifs, e := net.Interfaces()
	if e != nil {
		return nil, e
	}
	var result []netip.Prefix
	for _, iface := range ifs {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, e := iface.Addrs()
		if e != nil {
			return nil, e
		}
		for _, a := range addrs {
			if p, e := netip.ParsePrefix(a.String()); e == nil {
				result = append(result, p)
			}
		}
	}
	return result, nil
}

type OSCSender struct {
	mu       sync.Mutex
	fd       int
	open     bool // zero-value sender is closed; never close descriptor 0 by mistake
	interval time.Duration
	next     time.Time
}

// OpenMaestroOSC opens one nonblocking connected UDP socket, outside the beat
// loop. It never enables SO_BROADCAST. No sender goroutine, timer or queue.
func OpenMaestroOSC(cfg MaestroOSCConfig) (*OSCSender, error) {
	ip, err := netip.ParseAddr(cfg.IP)
	if err != nil || !ip.Is4() {
		return nil, ErrOSCDestination
	}
	hz := cfg.MaxHz
	if hz == 0 {
		hz = 20
	}
	if hz < 1 || hz > 60 {
		return nil, errors.New("OSC MaxHz must be 1..60")
	}
	var prefixes []netip.Prefix
	if !ip.IsLoopback() {
		prefixes, err = localPrefixes()
		if err != nil {
			return nil, err
		}
	}
	if !unicastOK(ip, prefixes) {
		return nil, ErrOSCDestination
	}
	port := cfg.Port
	if port == 0 {
		port = MaestroOSCPort
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, syscall.IPPROTO_UDP)
	if err != nil {
		return nil, err
	}
	if err = syscall.Connect(fd, &syscall.SockaddrInet4{Port: int(port), Addr: ip.As4()}); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return &OSCSender{fd: fd, open: true, interval: (time.Second + time.Duration(hz) - 1) / time.Duration(hz)}, nil
}

// TrySend drops rather than waiting for a socket or another sender. One
// attempt per interval (including failed writes), no retry or catch-up burst.
// Use from the lighting helper, not Engine's RT/audio callback.
func (s *OSCSender) TrySend(p OSCPacket) error {
	if len(p.wire) == 0 {
		return ErrOSCPacket
	}
	if !s.mu.TryLock() {
		return ErrOSCBusy
	}
	defer s.mu.Unlock()
	if !s.open {
		return net.ErrClosed
	}
	now := time.Now()
	if now.Before(s.next) {
		return ErrOSCBusy
	}
	s.next = now.Add(s.interval)
	n, err := syscall.Write(s.fd, p.wire)
	if err == syscall.EAGAIN {
		return ErrOSCBusy
	}
	if err != nil {
		return err
	}
	if n != len(p.wire) {
		return io.ErrShortWrite
	}
	return nil
}

func (s *OSCSender) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.open {
		return nil
	}
	s.open = false
	return syscall.Close(s.fd)
}
