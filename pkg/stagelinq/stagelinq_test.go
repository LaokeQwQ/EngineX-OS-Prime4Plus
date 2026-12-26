package stagelinq

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestDiscoveryEncodeDecodeAndMixerFilter(t *testing.T) {
	pkt := DiscoveryPacket{
		Token:           [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
		Source:          "X1850 PRIME",
		Action:          ActionHowdy,
		SoftwareName:    "StageLinQ Mixer",
		SoftwareVersion: "1.6.0",
		Port:            54321,
	}
	raw, err := EncodeDiscovery(pkt)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeDiscovery(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got != pkt {
		t.Fatalf("roundtrip mismatch: %+v vs %+v", got, pkt)
	}
	if !IsMixerDevice(got) {
		t.Fatal("expected X1850 PRIME to match IsMixerDevice")
	}
	player := DiscoveryPacket{Source: "SC6000 PRIME", Action: ActionHowdy, SoftwareName: "JP13"}
	if IsMixerDevice(player) {
		t.Fatal("SC6000 player must not match IsMixerDevice")
	}
}

func TestStageLinQMonitorEndToEndX1850StateMap(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Mock StateMap server
	smLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer smLn.Close()
	smPort := uint16(smLn.Addr().(*net.TCPAddr).Port)

	emitCh := make(chan [2]string, 16)
	go func() {
		conn, err := smLn.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		// Read client's initial serviceAnnouncement ("StateMap", localPort)
		var msgID uint32
		if binary.Read(conn, binary.BigEndian, &msgID) != nil || msgID != msgServiceAnnounce {
			return
		}
		var tok [16]byte
		_, _ = io.ReadFull(conn, tok[:])
		_, _ = readUTF16BEString(conn)
		var cport uint16
		_ = binary.Read(conn, binary.BigEndian, &cport)

		// Drain 10 subscribe frames
		for i := 0; i < 10; i++ {
			var ln uint32
			if binary.Read(conn, binary.BigEndian, &ln) != nil {
				return
			}
			_, _ = io.ReadFull(conn, make([]byte, ln))
		}
		for {
			select {
			case <-ctx.Done():
				return
			case pair := <-emitCh:
				if WriteSmaaEmit(conn, pair[0], pair[1]) != nil {
					return
				}
			}
		}
	}()

	// Mock Directory server
	dirLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer dirLn.Close()
	dirPort := uint16(dirLn.Addr().(*net.TCPAddr).Port)
	mixerTok := [16]byte{9, 9, 9, 9}

	go func() {
		conn, err := dirLn.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var msgID uint32
		if binary.Read(conn, binary.BigEndian, &msgID) != nil || msgID != msgServicesRequest {
			return
		}
		var ctok [16]byte
		_, _ = io.ReadFull(conn, ctok[:])

		// Reply with StateMap service port
		_ = binary.Write(conn, binary.BigEndian, msgServiceAnnounce)
		_, _ = conn.Write(mixerTok[:])
		_ = writeUTF16BEString(conn, "StateMap")
		_ = binary.Write(conn, binary.BigEndian, smPort)
		<-ctx.Done()
	}()

	mon := NewMonitor()
	mon.ObserveDiscovery(ctx, "127.0.0.1", DiscoveryPacket{
		Token:        mixerTok,
		Source:       "Denon DJ X1850",
		Action:       ActionHowdy,
		SoftwareName: "X1850",
		Port:         dirPort,
	})

	emitCh <- [2]string{"/Mixer/CH1faderPosition", `{"type":1,"value":0.92}`}
	emitCh <- [2]string{"/Mixer/CH2faderPosition", `{"type":1,"value":0.0}`}
	emitCh <- [2]string{"/Mixer/ChannelAssignment1", `{"string":"A"}`}
	emitCh <- [2]string{"/Mixer/ChannelAssignment3", `{"string":"B"}`}
	emitCh <- [2]string{"/Mixer/CH3faderPosition", `{"type":1,"value":0.85}`}
	emitCh <- [2]string{"/Mixer/CrossfaderPosition", `{"type":1,"value":0.0}`} // hard Left (Side A): cuts Side B (CH3)!

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		on1, k1 := mon.ChannelOnAir(1, time.Now())
		on2, k2 := mon.ChannelOnAir(2, time.Now())
		on3, k3 := mon.ChannelOnAir(3, time.Now())
		if k1 && k2 && k3 && on1 && !on2 && !on3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	now := time.Now()
	if on1, k1 := mon.ChannelOnAir(1, now); !k1 || !on1 {
		t.Fatalf("CH1 expected on-air, got on=%v known=%v", on1, k1)
	}
	if on2, k2 := mon.ChannelOnAir(2, now); !k2 || on2 {
		t.Fatalf("CH2 (fader 0) expected off-air, got on=%v known=%v", on2, k2)
	}
	if on3, k3 := mon.ChannelOnAir(3, now); !k3 || on3 {
		t.Fatalf("CH3 (assigned B while crossfader=0.0 A) expected cut, got on=%v known=%v", on3, k3)
	}

	// Move crossfader to center -> CH3 becomes audible!
	emitCh <- [2]string{"/Mixer/CrossfaderPosition", `{"type":1,"value":0.5}`}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if on3, _ := mon.ChannelOnAir(3, time.Now()); on3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if on3, _ := mon.ChannelOnAir(3, time.Now()); !on3 {
		t.Fatal("CH3 expected on-air after crossfader moved to center")
	}

	// DISCOVERER_EXIT_ disconnects cleanly
	mon.ObserveDiscovery(ctx, "127.0.0.1", DiscoveryPacket{
		Token:  mixerTok,
		Source: "Denon DJ X1850",
		Action: ActionExit,
	})
	if _, known := mon.ChannelOnAir(1, time.Now()); known {
		t.Fatal("expected mixer state unknown after DISCOVERER_EXIT_")
	}
}

// #360: Engine finds the other linked units on the same UDP port. Whichever of the two starts first, both get the port
// and both hear a broadcast.
func TestMonitorSharesDiscoveryPortWithEngine(t *testing.T) {
	for _, opt := range []struct {
		name string
		opt  int
	}{{"SO_REUSEADDR", unix.SO_REUSEADDR}, {"SO_REUSEPORT", unix.SO_REUSEPORT}} {
		for _, engineFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s engineFirst=%v", opt.name, engineFirst), func(t *testing.T) {
				engine := func(addr string) net.PacketConn {
					t.Helper()
					lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
						var serr error
						if err := c.Control(func(fd uintptr) { serr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, opt.opt, 1) }); err != nil {
							return err
						}
						return serr
					}}
					pc, err := lc.ListenPacket(t.Context(), "udp4", addr)
					if err != nil {
						t.Fatalf("Engine's receiver cannot bind %s: %v", addr, err)
					}
					t.Cleanup(func() { _ = pc.Close() })
					return pc
				}
				probe := engine(":0") // a free port
				port := probe.LocalAddr().(*net.UDPAddr).Port
				addr := fmt.Sprintf(":%d", port)
				if !engineFirst {
					_ = probe.Close()
				}
				m := NewMonitor()
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- m.ListenAndServe(ctx, addr) }()
				defer func() {
					cancel()
					if err := <-done; err != nil {
						t.Errorf("the monitor's listener: %v", err)
					}
				}()
				rx := probe
				if !engineFirst {
					time.Sleep(100 * time.Millisecond)
					rx = engine(addr)
				}
				raw, err := EncodeDiscovery(DiscoveryPacket{Token: [16]byte{9}, Source: "X1850 PRIME", Action: ActionHowdy,
					SoftwareName: "X1850", SoftwareVersion: "1.6.0", Port: 9})
				if err != nil {
					t.Fatal(err)
				}
				tx := engine(":0")
				raw2, err := tx.(*net.UDPConn).SyscallConn()
				if err != nil {
					t.Fatal(err)
				}
				_ = raw2.Control(func(fd uintptr) { _ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1) })
				heard := func() bool { return m.Snapshot().DeviceName == "X1850 PRIME" }
				buf, got := make([]byte, 2048), 0
				for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && (got == 0 || !heard()); {
					if _, err := tx.WriteTo(raw, &net.UDPAddr{IP: net.IPv4(127, 255, 255, 255), Port: port}); err != nil {
						t.Fatal(err)
					}
					_ = rx.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
					if n, _, err := rx.ReadFrom(buf); err == nil {
						got = n
					}
				}
				if got != len(raw) || !heard() {
					t.Fatalf("one broadcast for both: Engine got %d of %d bytes, the monitor heard it: %v", got, len(raw), heard())
				}
			})
		}
	}
}

// partner is a mixer's directory that takes everybody and says nothing: what counts is who comes and who leaves.
func partner(t *testing.T) (howdy DiscoveryPacket, came, left chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	came, left = make(chan struct{}, 16), make(chan struct{}, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			came <- struct{}{}
			go func() { _, _ = io.Copy(io.Discard, c); _ = c.Close(); left <- struct{}{} }()
		}
	}()
	return DiscoveryPacket{Token: [16]byte{5, 8, 3}, Source: "X1850 PRIME", Action: ActionHowdy, SoftwareName: "X1850",
		Port: uint16(ln.Addr().(*net.TCPAddr).Port)}, came, left
}

func within(t *testing.T, c <-chan struct{}, d time.Duration, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(d):
		t.Fatal(what)
	}
}

// #583: one set ends and another begins at once. The listener of the first comes to its end while the second already talks to the mixer.
func TestAnEndingListenerLeavesTheNextSessionAlone(t *testing.T) {
	howdy, came, left := partner(t)
	m := NewMonitor()
	first, endFirst := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- m.ListenAndServe(first, "127.0.0.1:0") }()
	time.Sleep(50 * time.Millisecond) // it listens
	m.ObserveDiscovery(t.Context(), "127.0.0.1", howdy)
	within(t, came, 5*time.Second, "the second set's session never came")
	endFirst()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-left:
		t.Fatal("the first listener ended the second one's session")
	case <-time.After(300 * time.Millisecond):
	}
}

// A greeting that is read as the set stops begins nothing, and is not in the way of the next one.
func TestAGreetingReadWhileStoppingBlocksNothing(t *testing.T) {
	howdy, came, _ := partner(t)
	m := NewMonitor()
	over, end := context.WithCancel(t.Context())
	end()
	m.ObserveDiscovery(over, "127.0.0.1", howdy)
	time.Sleep(50 * time.Millisecond)
	m.ObserveDiscovery(t.Context(), "127.0.0.1", howdy)
	within(t, came, 5*time.Second, "the next set never reached the mixer")
}
