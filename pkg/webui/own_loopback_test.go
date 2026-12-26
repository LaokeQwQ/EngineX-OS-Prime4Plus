package webui

import (
	"math/rand/v2"
	"net"
	"strconv"
	"testing"
)

// Pro DJ Link and rekordbox's DBServer use fixed ports. On a fixed loopback address such a port exists once per machine, and a
// second test run beside this one failed with "address already in use" (or skipped). A test takes addresses of its own instead.

func randomLoopback() net.IP {
	return net.IPv4(127, 100+byte(rand.IntN(100)), byte(rand.IntN(256)), byte(1+rand.IntN(250)))
}

// ownPort listens on port at a loopback address nobody else has it on.
func ownPort(t *testing.T, port int) (string, net.Listener) {
	t.Helper()
	var err error
	for range 100 {
		ip := randomLoopback().String()
		var ln net.Listener
		if ln, err = net.Listen("tcp4", net.JoinHostPort(ip, strconv.Itoa(port))); err == nil {
			return ip, ln
		}
	}
	t.Fatal("no loopback address with the port free:", err)
	return "", nil
}

// loopNet is a /24 of loopback addresses that one test has to itself.
type loopNet struct{ a, b byte }

// ownNet takes a /24 and holds it until the test ends: the listener on its .254 is what a second run finds taken.
func ownNet(t *testing.T) loopNet {
	t.Helper()
	var err error
	for range 100 {
		n := loopNet{100 + byte(rand.IntN(100)), byte(rand.IntN(256))}
		var ln net.Listener
		if ln, err = net.Listen("tcp4", n.at(254, 50999)); err == nil {
			t.Cleanup(func() { ln.Close() })
			return n
		}
	}
	t.Fatal("no free loopback net:", err)
	return loopNet{}
}

func (n loopNet) ip(last byte) net.IP { return net.IPv4(127, n.a, n.b, last) }

func (n loopNet) host(last byte) string { return n.ip(last).String() }

func (n loopNet) at(last byte, port int) string {
	return net.JoinHostPort(n.host(last), strconv.Itoa(port))
}
