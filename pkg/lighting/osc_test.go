//go:build linux

package lighting

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestOSCGolden(t *testing.T) {
	msg, e := OSCMessage("/x", int32(-2), float32(0.5), "abcd", "")
	if e != nil {
		t.Fatal(e)
	}
	want := "2f7800002c69667373000000fffffffe3f000000616263640000000000000000"
	if got := hex.EncodeToString(msg.Bytes()); got != want {
		t.Fatalf("got %s", got)
	}
	// An external byte slice cannot change an encoded packet or bundle.
	copyOf := msg.Bytes()
	copyOf[0] = 0
	nested, e := OSCBundle(1, msg)
	if e != nil {
		t.Fatal(e)
	}
	if got := hex.EncodeToString(nested.Bytes()); got != "2362756e646c6500000000000000000100000020"+want {
		t.Fatalf("bundle %s", got)
	}
	a, e := OSCMessage("/abc")
	if e != nil {
		t.Fatal(e)
	}
	if got := hex.EncodeToString(a.Bytes()); got != "2f616263000000002c000000" {
		t.Fatalf("empty args %s", got)
	}
	b, e := OSCBundle(2, a, nested)
	if !errors.Is(e, ErrOSCPacket) {
		t.Fatalf("invalid nested timetag accepted: %x", b.Bytes())
	}
	later, _ := OSCBundle(3)
	joined, e := OSCBundle(2, a, later)
	if e != nil || len(joined.wire) != 16+(4+12)+(4+16) {
		t.Fatalf("nested length=%d, err=%v", len(joined.wire), e)
	}
	empty, _ := OSCBundle(1)
	if got := hex.EncodeToString(empty.Bytes()); got != "2362756e646c65000000000000000001" {
		t.Fatal(got)
	}
}
func TestOSCLimits(t *testing.T) {
	for _, s := range []string{"", "abc", "/", "//x", "/x/", "/é", "/x y", "/global/*", "/x\x00z", "/x,z", "/x/{1,2}"} {
		if _, e := OSCMessage(s); e == nil {
			t.Errorf("bad address %q", s)
		}
	}
	for _, v := range []any{nil, 1, float64(1), float32(math.NaN()), float32(math.Inf(1)), "é", "a\x00", "na" + strings.Repeat("x", 1200)} {
		if _, e := OSCMessage("/x", v); e == nil {
			t.Errorf("accepted %T", v)
		}
	}
	limit, e := OSCMessage("/x", strings.Repeat("x", 1191))
	if e != nil || len(limit.wire) != 1200 {
		t.Fatalf("%d %v", len(limit.wire), e)
	}
	if _, e = OSCMessage("/x", strings.Repeat("x", 1192)); e == nil {
		t.Fatal("one byte beyond")
	}
	if _, e = OSCBundle(1, limit); e == nil {
		t.Fatal("overlong bundle")
	}
	if _, e = OSCBundle(1, OSCPacket{}); e == nil {
		t.Fatal("uninitialized child")
	}
}
func TestOSCUnicastDestinations(t *testing.T) {
	p := []netip.Prefix{netip.MustParsePrefix("192.168.5.128/25"), netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("10.0.0.0/31")}
	for ip, want := range map[string]bool{"127.0.0.1": true, "127.0.0.255": false, "192.168.5.200": true, "192.168.5.255": false, "192.168.5.128": false, "192.168.0.0": false, "10.0.0.1": true, "10.2.0.7": false, "10.0.0.0": true, "8.8.8.8": false, "172.16.4.1": false, "0.0.0.0": false, "255.255.255.255": false, "224.0.0.1": false, "::ffff:127.0.0.1": false, "::1": false, "169.254.0.1": false} {
		if got := unicastOK(netip.MustParseAddr(ip), p); got != want {
			t.Errorf("%s = %v", ip, got)
		}
	}
	for _, c := range []MaestroOSCConfig{{}, {IP: "maestro.local"}, {IP: "127.0.0.1", MaxHz: 61}, {IP: "127.0.0.1", MaxHz: -1}} {
		s, e := OpenMaestroOSC(c)
		if e == nil {
			s.Close()
			t.Fatalf("accepted %+v", c)
		}
	}
}
func TestOSCLoopbackAndStorm(t *testing.T) {
	rx, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer rx.Close()
	s, e := OpenMaestroOSC(MaestroOSCConfig{IP: "127.0.0.1", Port: uint16(rx.LocalAddr().(*net.UDPAddr).Port), MaxHz: 1})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if b, e := syscall.GetsockoptInt(s.fd, syscall.SOL_SOCKET, syscall.SO_BROADCAST); e != nil || b != 0 {
		t.Fatalf("broadcast option %d: %v", b, e)
	}
	m, _ := OSCMessage("/fixture", int32(42))
	if e = s.TrySend(m); e != nil {
		t.Fatal(e)
	}
	count := 64
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for range count {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- s.TrySend(m) }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if !errors.Is(e, ErrOSCBusy) {
			t.Fatalf("burst escaped: %v", e)
		}
	}
	rx.SetReadDeadline(time.Now().Add(time.Second))
	var b [MaxOSCPacket]byte
	n, _, e := rx.ReadFromUDP(b[:])
	if e != nil || !bytes.Equal(b[:n], m.wire) {
		t.Fatalf("UDP got %x %v", b[:n], e)
	}
	rx.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if _, _, e = rx.ReadFromUDP(b[:]); e == nil {
		t.Fatal("unexpected queued/extra datagram")
	}
	s.mu.Lock()
	s.next = time.Now().Add(-time.Hour)
	s.mu.Unlock() // controlled interval expiry
	if e = s.TrySend(m); e != nil {
		t.Fatalf("eligible send: %v", e)
	}
	s.mu.Lock()
	if e = s.TrySend(m); !errors.Is(e, ErrOSCBusy) {
		t.Fatalf("contended call didn't return busy: %v", e)
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			_ = s.TrySend(m)
		}
	}()
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	<-done
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	if e = s.TrySend(m); !errors.Is(e, net.ErrClosed) {
		t.Fatal(e)
	}
	var zero OSCSender
	if e = zero.Close(); e != nil {
		t.Fatal(e)
	}
	if e = zero.TrySend(m); !errors.Is(e, net.ErrClosed) {
		t.Fatal(e)
	}
}
