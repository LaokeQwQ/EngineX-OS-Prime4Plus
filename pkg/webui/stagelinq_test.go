package webui

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStageLinQDiscoveryCodecRoundtripAndErrors(t *testing.T) {
	tok := [16]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x80}
	want := StageLinQPacket{
		Token:           tok,
		Source:          "Denon DJ PRIME 4+ 🎵",
		Action:          StageLinQActionHowdy,
		SoftwareName:    "JC11S",
		SoftwareVersion: "5.4.0",
		Port:            49152,
	}
	wire := EncodeStageLinQDiscovery(want)
	if string(wire[:4]) != "airD" {
		t.Fatalf("magic = %q, want airD", wire[:4])
	}
	got, err := ParseStageLinQDiscovery(wire)
	if err != nil {
		t.Fatalf("ParseStageLinQDiscovery: %v", err)
	}
	if got != want {
		t.Fatalf("roundtrip mismatch:\n got: %+v\nwant: %+v", got, want)
	}
	if s := formatStageLinQToken(got.Token); s != "01234567-89ab-cdef-1020-304050607080" {
		t.Fatalf("formatStageLinQToken = %q", s)
	}

	// Empty strings roundtrip cleanly.
	emptyPkt := StageLinQPacket{Port: 0}
	if gotEmpty, err := ParseStageLinQDiscovery(EncodeStageLinQDiscovery(emptyPkt)); err != nil || gotEmpty != emptyPkt {
		t.Fatalf("empty roundtrip = %+v (%v), want %+v", gotEmpty, err, emptyPkt)
	}

	// Malformed frames must be rejected without panicking.
	badCases := map[string][]byte{
		"empty":          nil,
		"short":          []byte("airD12345"),
		"wrong magic":    append([]byte("NOPE"), wire[4:]...),
		"truncated port": wire[:len(wire)-1],
		"truncated body": wire[:26],
		"odd utf16 len":  append(append([]byte("airD"), make([]byte, 16)...), 0, 0, 0, 3, 'a', 'b', 'c'),
		"oversized len":  append(append([]byte("airD"), make([]byte, 16)...), 0x7f, 0xff, 0xff, 0xfe),
	}
	for name, raw := range badCases {
		if _, err := ParseStageLinQDiscovery(raw); err == nil {
			t.Errorf("case %q: expected error, got nil", name)
		}
	}
}

func TestStageLinQPassiveUDPListenerPeersExitExpiryAndCoexistence(t *testing.T) {
	// Pre-bind a UDP socket with SO_REUSEADDR/SO_REUSEPORT to simulate Engine OS
	// already owning the StageLinQ discovery port — our passive observer must coexist cleanly!
	lc := net.ListenConfig{Control: setStageLinQSocketOpts}
	engineSock, err := lc.ListenPacket(context.Background(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pre-bind engine socket: %v", err)
	}
	defer engineSock.Close()
	sharedAddr := engineSock.LocalAddr().String()

	s := New(Config{
		StateDir:      t.TempDir(),
		UIDir:         t.TempDir(),
		StageLinQAddr: sharedAddr,
	}, nil)
	defer s.Close()

	var clockMu sync.Mutex
	curTime := time.Unix(1700000000, 0)
	s.stageLinq.setNowFn(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	})

	snap := s.stageLinq.snapshot()
	if !snap.Listening {
		t.Fatalf("expected passive StageLinQ listener to coexist on %s", sharedAddr)
	}

	// Send real UDP DISCOVERER_HOWDY_ datagrams from SoundSwitch and Resolume.
	// Note: because two sockets share the port via SO_REUSEPORT on Linux, packets
	// hash by 4-tuple across sockets; close engineSock after verifying coexistence
	// so every test packet deterministically lands on s.stageLinq!
	engineSock.Close()

	udpTarget, err := net.ResolveUDPAddr("udp4", sharedAddr)
	if err != nil {
		t.Fatal(err)
	}
	sender, err := net.DialUDP("udp4", nil, udpTarget)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()

	tokSS := [16]byte{1, 1, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 5, 5, 5, 5}
	tokRes := [16]byte{9, 9, 9, 9, 8, 8, 7, 7, 6, 6, 5, 5, 4, 4, 3, 3}
	if _, err := sender.Write(EncodeStageLinQDiscovery(StageLinQPacket{
		Token:           tokSS,
		Source:          "SoundSwitch-Mac",
		Action:          StageLinQActionHowdy,
		SoftwareName:    "SoundSwitch",
		SoftwareVersion: "2.9.0",
		Port:            40123,
	})); err != nil {
		t.Fatal(err)
	}
	if _, err := sender.Write(EncodeStageLinQDiscovery(StageLinQPacket{
		Token:           tokRes,
		Source:          "Resolume-FOH",
		Action:          StageLinQActionHowdy,
		SoftwareName:    "Resolume",
		SoftwareVersion: "7.20.1",
		Port:            40456,
	})); err != nil {
		t.Fatal(err)
	}

	waitPeers := func(want int) StageLinQStatus {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			st := s.stageLinq.snapshot()
			if len(st.Peers) == want {
				return st
			}
		}
		t.Fatalf("timed out waiting for %d peers, got %+v", want, s.stageLinq.snapshot().Peers)
		return StageLinQStatus{}
	}

	st := waitPeers(2)
	if st.Peers[0].DeviceName != "Resolume-FOH" || st.Peers[1].DeviceName != "SoundSwitch-Mac" {
		t.Fatalf("unexpected peers order/values: %+v", st.Peers)
	}
	if st.Peers[1].Software != "SoundSwitch" || st.Peers[1].Port != 40123 || st.Peers[1].IP != "127.0.0.1" {
		t.Fatalf("unexpected SoundSwitch peer: %+v", st.Peers[1])
	}

	// Send DISCOVERER_EXIT_ for SoundSwitch -> cleanly removed!
	if _, err := sender.Write(EncodeStageLinQDiscovery(StageLinQPacket{
		Token:           tokSS,
		Source:          "SoundSwitch-Mac",
		Action:          StageLinQActionExit,
		SoftwareName:    "SoundSwitch",
		SoftwareVersion: "2.9.0",
		Port:            0,
	})); err != nil {
		t.Fatal(err)
	}
	st = waitPeers(1)
	if st.Peers[0].Software != "Resolume" {
		t.Fatalf("expected only Resolume after SoundSwitch EXIT, got %+v", st.Peers)
	}

	// Advance clock by 16s (> 15s TTL) -> Resolume expires cleanly on next snapshot().
	clockMu.Lock()
	curTime = curTime.Add(16 * time.Second)
	clockMu.Unlock()
	st = s.stageLinq.snapshot()
	if len(st.Peers) != 0 {
		t.Fatalf("expected stale peer to expire after 15s, got %+v", st.Peers)
	}
}

func TestStageLinQPeerMapBoundedAt64(t *testing.T) {
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()

	base := time.Unix(1700000000, 0)
	var step int64
	s.stageLinq.nowFn = func() time.Time {
		return base.Add(time.Duration(step) * time.Millisecond)
	}

	for i := 0; i < 80; i++ {
		step = int64(i * 10)
		var tok [16]byte
		tok[0] = byte(i + 1)
		raw := EncodeStageLinQDiscovery(StageLinQPacket{
			Token:           tok,
			Source:          "Peer",
			Action:          StageLinQActionHowdy,
			SoftwareName:    "SW",
			SoftwareVersion: "1.0",
			Port:            uint16(30000 + i),
		})
		s.stageLinq.handlePacket(raw, net.ParseIP("192.168.10.20"))
	}
	st := s.stageLinq.snapshot()
	if len(st.Peers) != stageLinQMaxPeers {
		t.Fatalf("peer count = %d, want bounded max %d", len(st.Peers), stageLinQMaxPeers)
	}
}

func TestStageLinQCrossInterfaceRelayLoopSafeAndDedup(t *testing.T) {
	oldSubs := stageLinqListSubnetsFn
	oldSend := stageLinqSendUDPFn
	t.Cleanup(func() {
		stageLinqListSubnetsFn = oldSubs
		stageLinqSendUDPFn = oldSend
	})

	_, ethNet, _ := net.ParseCIDR("169.254.0.0/16")
	_, wlanNet, _ := net.ParseCIDR("192.168.20.0/24")
	dualSubnets := []stageLinQSubnet{
		{
			Iface:     "eth0",
			IP:        net.ParseIP("169.254.12.34").To4(),
			Network:   ethNet,
			Broadcast: net.ParseIP("169.254.255.255").To4(),
		},
		{
			Iface:     "wlan0",
			IP:        net.ParseIP("192.168.20.51").To4(),
			Network:   wlanNet,
			Broadcast: net.ParseIP("192.168.20.255").To4(),
		},
	}
	stageLinqListSubnetsFn = func() []stageLinQSubnet { return dualSubnets }

	type sentPacket struct {
		src, dst string
		port     int
		size     int
	}
	var mu sync.Mutex
	var sent []sentPacket
	stageLinqSendUDPFn = func(srcIP, dstIP net.IP, dstPort int, payload []byte) error {
		mu.Lock()
		sent = append(sent, sentPacket{src: srcIP.String(), dst: dstIP.String(), port: dstPort, size: len(payload)})
		mu.Unlock()
		return nil
	}

	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()

	now := time.Unix(1700000100, 0)
	s.stageLinq.nowFn = func() time.Time { return now }

	tok := [16]byte{0xaa, 0xbb, 0xcc, 0xdd, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	howdy := EncodeStageLinQDiscovery(StageLinQPacket{
		Token:           tok,
		Source:          "SoundSwitch-Booth",
		Action:          StageLinQActionHowdy,
		SoftwareName:    "SoundSwitch",
		SoftwareVersion: "2.9",
		Port:            41234,
	})

	// 1. Relay OFF by default -> zero forwards!
	s.stageLinq.handlePacket(howdy, net.ParseIP("169.254.50.10"))
	if len(sent) != 0 || s.stageLinq.snapshot().RelayedPackets != 0 {
		t.Fatalf("relayed packet while stageLinqRelayOn=false: sent=%+v", sent)
	}

	// 2. Enable relay -> packet from eth0 subnet (169.254.50.10) forwards ONLY to wlan0 directed broadcast (192.168.20.255:51337).
	s.stageLinqRelayOn.Store(true)
	s.stageLinq.handlePacket(howdy, net.ParseIP("169.254.50.10"))
	if len(sent) != 1 {
		t.Fatalf("expected 1 relayed packet, got %+v", sent)
	}
	if sent[0].src != "192.168.20.51" || sent[0].dst != "192.168.20.255" || sent[0].port != StageLinQPort {
		t.Fatalf("unexpected relay target: %+v", sent[0])
	}
	if got := s.stageLinq.snapshot().RelayedPackets; got != 1 {
		t.Fatalf("relayedPackets = %d, want 1", got)
	}

	// 3. Simulated kernel echo back from our own wlan0 IP (192.168.20.51) within 1500ms cooldown:
	// MUST be deduplicated (no loop!) AND MUST NOT overwrite SoundSwitch's real IP or mark it self=true!
	now = now.Add(200 * time.Millisecond)
	s.stageLinq.handlePacket(howdy, net.ParseIP("192.168.20.51"))
	if len(sent) != 1 {
		t.Fatalf("echoed relay packet looped! sent=%+v", sent)
	}
	st := s.stageLinq.snapshot()
	if len(st.Peers) != 1 || st.Peers[0].IP != "169.254.50.10" || st.Peers[0].Self {
		t.Fatalf("relayed echo corrupted peer record: %+v", st.Peers)
	}

	// 4. Repeat from origin within 1500ms -> still deduplicated.
	now = now.Add(1000 * time.Millisecond) // total +1200ms < 1500ms
	s.stageLinq.handlePacket(howdy, net.ParseIP("169.254.50.10"))
	if len(sent) != 1 {
		t.Fatalf("repeat within cooldown was not deduplicated: sent=%+v", sent)
	}

	// 5. After 1500ms cooldown elapses -> forwarded cleanly again.
	now = now.Add(400 * time.Millisecond) // total +1600ms >= 1500ms
	s.stageLinq.handlePacket(howdy, net.ParseIP("169.254.50.10"))
	if len(sent) != 2 || s.stageLinq.snapshot().RelayedPackets != 2 {
		t.Fatalf("expected relay after cooldown expiry, sent=%+v relayed=%d", sent, s.stageLinq.snapshot().RelayedPackets)
	}

	// 6. Same-subnet dual-homed (eth0 and wlan0 both on 192.168.1.0/24) -> NEVER forwards back onto the same subnet!
	_, sameNet, _ := net.ParseCIDR("192.168.1.0/24")
	stageLinqListSubnetsFn = func() []stageLinQSubnet {
		return []stageLinQSubnet{
			{Iface: "eth0", IP: net.ParseIP("192.168.1.50").To4(), Network: sameNet, Broadcast: net.ParseIP("192.168.1.255").To4()},
			{Iface: "wlan0", IP: net.ParseIP("192.168.1.51").To4(), Network: sameNet, Broadcast: net.ParseIP("192.168.1.255").To4()},
		}
	}
	now = now.Add(5 * time.Second)
	s.stageLinq.handlePacket(howdy, net.ParseIP("192.168.1.99"))
	if len(sent) != 2 {
		t.Fatalf("same-subnet packet must never be relayed: sent=%+v", sent)
	}

	// 7. Self announcement from local NIC IP marks peer.Self=true and selfAnnouncing=true.
	selfTok := [16]byte{0xde, 0xad, 0xbe, 0xef, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	s.stageLinq.handlePacket(EncodeStageLinQDiscovery(StageLinQPacket{
		Token:           selfTok,
		Source:          "Denon DJ PRIME 4+",
		Action:          StageLinQActionHowdy,
		SoftwareName:    "JC11S",
		SoftwareVersion: "5.4.0",
		Port:            39001,
	}), net.ParseIP("192.168.1.50"))
	st = s.stageLinq.snapshot()
	if !st.SelfAnnouncing {
		t.Fatalf("expected selfAnnouncing=true when local NIC IP announces, got %+v", st)
	}
}

func setupMockNetFS(t *testing.T, cc, avail, qdisc string) (procRoot, sysRoot string) {
	t.Helper()
	root := t.TempDir()
	procRoot = filepath.Join(root, "proc")
	sysRoot = filepath.Join(root, "sys")

	write := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(procRoot, "sys/net/ipv4/tcp_congestion_control"), cc+"\n")
	write(filepath.Join(procRoot, "sys/net/ipv4/tcp_available_congestion_control"), avail+"\n")
	write(filepath.Join(procRoot, "sys/net/core/default_qdisc"), qdisc+"\n")
	write(filepath.Join(procRoot, "sys/net/ipv4/tcp_notsent_lowat"), "16384\n")
	write(filepath.Join(procRoot, "sys/net/ipv4/tcp_fastopen"), "3\n")
	write(filepath.Join(procRoot, "sys/net/ipv4/tcp_autocorking"), "0\n")

	for _, dev := range []string{"eth0", "wlan0"} {
		write(filepath.Join(procRoot, "sys/net/ipv4/conf", dev, "arp_announce"), "2\n")
		write(filepath.Join(procRoot, "sys/net/ipv4/conf", dev, "arp_ignore"), "1\n")
		write(filepath.Join(procRoot, "sys/net/ipv4/conf", dev, "rp_filter"), "2\n")
	}
	write(filepath.Join(sysRoot, "class/net/eth0/operstate"), "up\n")
	write(filepath.Join(sysRoot, "class/net/eth0/flags"), "0x1003\n")
	write(filepath.Join(sysRoot, "class/net/eth0/carrier"), "1\n")
	write(filepath.Join(sysRoot, "class/net/eth0/address"), "aa:bb:cc:dd:ee:01\n")
	write(filepath.Join(sysRoot, "class/net/eth0/speed"), "1000\n")

	write(filepath.Join(sysRoot, "class/net/wlan0/operstate"), "up\n")
	write(filepath.Join(sysRoot, "class/net/wlan0/flags"), "0x1003\n")
	write(filepath.Join(sysRoot, "class/net/wlan0/carrier"), "1\n")
	write(filepath.Join(sysRoot, "class/net/wlan0/address"), "aa:bb:cc:dd:ee:02\n")
	if err := os.MkdirAll(filepath.Join(sysRoot, "class/net/wlan0/wireless"), 0o755); err != nil {
		t.Fatal(err)
	}

	oldProc, oldSys := netProcRoot, netSysRoot
	oldIfaces, oldAddrs := netInterfacesFn, netInterfaceAddrsFn
	oldReadPS := netReadWiFiPSFn
	t.Cleanup(func() {
		netProcRoot, netSysRoot = oldProc, oldSys
		netInterfacesFn, netInterfaceAddrsFn = oldIfaces, oldAddrs
		netReadWiFiPSFn = oldReadPS
	})
	netProcRoot = procRoot
	netSysRoot = sysRoot
	netInterfacesFn = func() ([]net.Interface, error) {
		return []net.Interface{
			{Name: "eth0", Flags: net.FlagUp | net.FlagBroadcast},
			{Name: "wlan0", Flags: net.FlagUp | net.FlagBroadcast},
		}, nil
	}
	netInterfaceAddrsFn = func(iface net.Interface) ([]net.Addr, error) {
		switch iface.Name {
		case "eth0":
			_, n, _ := net.ParseCIDR("192.168.1.50/24")
			n.IP = net.ParseIP("192.168.1.50")
			return []net.Addr{n}, nil
		case "wlan0":
			_, n, _ := net.ParseCIDR("192.168.1.51/24")
			n.IP = net.ParseIP("192.168.1.51")
			return []net.Addr{n}, nil
		}
		return nil, nil
	}
	netReadWiFiPSFn = func() (bool, bool) { return false, true }
	return procRoot, sysRoot
}

func TestNetworkStatusEndpointsBBRTelemetryAndAuth(t *testing.T) {
	procRoot, _ := setupMockNetFS(t, "cubic", "cubic reno", "fq_codel")

	const token = "NET-TEST-1234"
	s := New(Config{
		AccessToken:   token,
		StateDir:      t.TempDir(),
		UIDir:         t.TempDir(),
		StageLinQAddr: "127.0.0.1:0",
	}, nil)
	defer s.Close()

	srv := httptest.NewServer(s)
	defer srv.Close()

	// 1. Stock PRIME 4+ telemetry (cubic only, no bbr) via BOTH /v1/enginex/network/status (loopback) and /api/network/status (Bearer).
	for _, tc := range []struct {
		path string
		auth bool
	}{
		{"/v1/enginex/network/status", false},
		{"/api/network/status", true},
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+tc.path, nil)
		if tc.auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var st NetworkStatus
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
			resp.Body.Close()
			t.Fatalf("%s decode: %v", tc.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", tc.path, resp.StatusCode)
		}
		if st.TCPCongestion != "cubic" || !slices.Equal(st.TCPAvailable, []string{"cubic", "reno"}) ||
			st.BBRAvailable || st.BBRActive || st.DefaultQdisc != "fq_codel" ||
			st.TCPNotsentLowat != 16384 || st.TCPFastOpen != 3 || st.TCPAutocorking != 0 {
			t.Fatalf("%s unexpected TCP telemetry: %+v", tc.path, st)
		}
		if !strings.Contains(st.BBRNote, "LoadPin") {
			t.Fatalf("expected stock LoadPin note when BBR unavailable, got %q", st.BBRNote)
		}
		if len(st.Interfaces) != 2 || st.Interfaces[0].Name != "eth0" || st.Interfaces[1].Name != "wlan0" {
			t.Fatalf("unexpected interfaces: %+v", st.Interfaces)
		}
		eth, wlan := st.Interfaces[0], st.Interfaces[1]
		if !eth.Up || !eth.Carrier || eth.IPv4 != "192.168.1.50/24" || eth.SpeedMbps != 1000 ||
			eth.ARPAnnounce != 2 || eth.ARPIgnore != 1 || eth.RPFilter != 2 {
			t.Fatalf("unexpected eth0: %+v", eth)
		}
		if !wlan.Up || !wlan.Carrier || wlan.IPv4 != "192.168.1.51/24" || wlan.WiFiPowerSave == nil || *wlan.WiFiPowerSave != false ||
			wlan.ARPAnnounce != 2 || wlan.ARPIgnore != 1 || wlan.RPFilter != 2 {
			t.Fatalf("unexpected wlan0: %+v", wlan)
		}
		if !st.StageLinQ.Listening || st.StageLinQ.RelayEnabled {
			t.Fatalf("unexpected stageLinq section: %+v", st.StageLinQ)
		}
	}

	// 2. BBR-capable kernel telemetry: bbrAvailable=true, bbrActive=true, defaultQdisc=fq.
	os.WriteFile(filepath.Join(procRoot, "sys/net/ipv4/tcp_available_congestion_control"), []byte("cubic reno bbr\n"), 0o644)
	os.WriteFile(filepath.Join(procRoot, "sys/net/ipv4/tcp_congestion_control"), []byte("bbr\n"), 0o644)
	os.WriteFile(filepath.Join(procRoot, "sys/net/core/default_qdisc"), []byte("fq\n"), 0o644)

	respBBR, err := http.Get(srv.URL + "/v1/enginex/network/status")
	if err != nil {
		t.Fatal(err)
	}
	var stBBR NetworkStatus
	_ = json.NewDecoder(respBBR.Body).Decode(&stBBR)
	respBBR.Body.Close()
	if !stBBR.BBRAvailable || !stBBR.BBRActive || stBBR.TCPCongestion != "bbr" || stBBR.DefaultQdisc != "fq" {
		t.Fatalf("BBR telemetry mismatch: %+v", stBBR)
	}
	if !strings.Contains(stBBR.BBRNote, "BBR") || strings.Contains(stBBR.BBRNote, "LoadPin") {
		t.Fatalf("unexpected BBR active note: %q", stBBR.BBRNote)
	}

	// 3. Auth / loopback enforcement checks:
	// - /api/network/* without Bearer token -> 401
	// - /v1/enginex/network/* from remote IP or relayed header -> 403
	for _, p := range []struct{ method, path string }{
		{http.MethodGet, "/api/network/status"},
		{http.MethodPost, "/api/network/optimize"},
		{http.MethodPost, "/api/network/stagelinq/ping"},
	} {
		req := httptest.NewRequest(p.method, p.path, nil)
		req.RemoteAddr = "192.168.1.99:5555"
		rw := httptest.NewRecorder()
		s.ServeHTTP(rw, req)
		if rw.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without auth = %d, want 401", p.method, p.path, rw.Code)
		}
	}
	for _, p := range []struct{ method, path string }{
		{http.MethodGet, "/v1/enginex/network/status"},
		{http.MethodPost, "/v1/enginex/network/optimize"},
		{http.MethodPost, "/v1/enginex/network/stagelinq/ping"},
	} {
		req := httptest.NewRequest(p.method, p.path, nil)
		req.RemoteAddr = "192.168.1.99:5555"
		rw := httptest.NewRecorder()
		s.ServeHTTP(rw, req)
		if rw.Code != http.StatusForbidden {
			t.Errorf("%s %s from remote IP = %d, want 403", p.method, p.path, rw.Code)
		}
	}
}

func TestNetworkOptimizeAndStageLinQPingEndpoints(t *testing.T) {
	procRoot, _ := setupMockNetFS(t, "cubic", "cubic reno bbr", "fq_codel")
	// Simulate degraded ARP/rp_filter before optimize runs.
	for _, dev := range []string{"eth0", "wlan0"} {
		os.WriteFile(filepath.Join(procRoot, "sys/net/ipv4/conf", dev, "arp_announce"), []byte("0\n"), 0o644)
		os.WriteFile(filepath.Join(procRoot, "sys/net/ipv4/conf", dev, "arp_ignore"), []byte("0\n"), 0o644)
		os.WriteFile(filepath.Join(procRoot, "sys/net/ipv4/conf", dev, "rp_filter"), []byte("1\n"), 0o644)
	}

	var wifiPSCalls atomic.Int32
	var perfCalls atomic.Int32
	oldSetPS := netSetWiFiPSFn
	oldPerf := perfTuneRunner
	t.Cleanup(func() {
		netSetWiFiPSFn = oldSetPS
		perfTuneRunner = oldPerf
	})
	netSetWiFiPSFn = func(_ context.Context, enable bool) error {
		if enable {
			t.Errorf("optimize called setWiFiPowerSave(true), want false")
		}
		wifiPSCalls.Add(1)
		return nil
	}
	perfTuneRunner = func(_ context.Context) error {
		perfCalls.Add(1)
		// Simulate enginex-perf-tune enabling BBR + fq.
		_ = os.WriteFile(filepath.Join(procRoot, "sys/net/ipv4/tcp_congestion_control"), []byte("bbr\n"), 0o644)
		_ = os.WriteFile(filepath.Join(procRoot, "sys/net/core/default_qdisc"), []byte("fq\n"), 0o644)
		return nil
	}

	// Open a real UDP receiver to verify POST /v1/enginex/network/stagelinq/ping transmits a valid EngineX-Diag probe!
	probeRecv, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer probeRecv.Close()

	// Bind s.stageLinq on its own ephemeral addr, and test both loopback ping AND multi-interface broadcast ping.
	s := New(Config{
		AccessToken:   "OPT-TOKEN",
		StateDir:      t.TempDir(),
		UIDir:         t.TempDir(),
		StageLinQAddr: "127.0.0.1:0",
	}, nil)
	defer s.Close()

	srv := httptest.NewServer(s)
	defer srv.Close()

	// 1. POST /v1/enginex/network/optimize re-applies ARP, rp_filter=2, Wi-Fi power_save=false, perf-tune, and returns refreshed status!
	oresp, err := http.Post(srv.URL+"/v1/enginex/network/optimize", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var optSt NetworkStatus
	if err := json.NewDecoder(oresp.Body).Decode(&optSt); err != nil {
		oresp.Body.Close()
		t.Fatal(err)
	}
	oresp.Body.Close()
	if oresp.StatusCode != http.StatusOK {
		t.Fatalf("optimize status = %d, want 200", oresp.StatusCode)
	}
	if wifiPSCalls.Load() != 1 || perfCalls.Load() != 1 {
		t.Fatalf("wifiPSCalls=%d perfCalls=%d, want 1 each", wifiPSCalls.Load(), perfCalls.Load())
	}
	if !optSt.BBRActive || optSt.TCPCongestion != "bbr" || optSt.DefaultQdisc != "fq" {
		t.Fatalf("optimize did not return refreshed BBR status: %+v", optSt)
	}
	for _, iface := range optSt.Interfaces {
		if iface.ARPAnnounce != 2 || iface.ARPIgnore != 1 || iface.RPFilter != 2 {
			t.Fatalf("optimize did not restore ARP/rp_filter on %s: %+v", iface.Name, iface)
		}
	}

	// 2. POST /v1/enginex/network/stagelinq/ping via mocked multi-interface broadcast sender.
	oldSubs, oldSend := stageLinqListSubnetsFn, stageLinqSendUDPFn
	t.Cleanup(func() {
		stageLinqListSubnetsFn = oldSubs
		stageLinqSendUDPFn = oldSend
	})
	_, n1, _ := net.ParseCIDR("192.168.10.0/24")
	_, n2, _ := net.ParseCIDR("192.168.20.0/24")
	stageLinqListSubnetsFn = func() []stageLinQSubnet {
		return []stageLinQSubnet{
			{Iface: "eth0", IP: net.ParseIP("192.168.10.5").To4(), Network: n1, Broadcast: net.ParseIP("192.168.10.255").To4()},
			{Iface: "wlan0", IP: net.ParseIP("192.168.20.6").To4(), Network: n2, Broadcast: net.ParseIP("192.168.20.255").To4()},
		}
	}
	var pingTargets []string
	var lastPing StageLinQPacket
	stageLinqSendUDPFn = func(srcIP, dstIP net.IP, dstPort int, payload []byte) error {
		pkt, err := ParseStageLinQDiscovery(payload)
		if err != nil {
			t.Errorf("ping sent invalid airD payload: %v", err)
		}
		lastPing = pkt
		pingTargets = append(pingTargets, dstIP.String())
		return nil
	}

	presp, err := http.Post(srv.URL+"/v1/enginex/network/stagelinq/ping", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var pingBody struct {
		OK             bool `json:"ok"`
		SentInterfaces int  `json:"sentInterfaces"`
	}
	_ = json.NewDecoder(presp.Body).Decode(&pingBody)
	presp.Body.Close()
	if presp.StatusCode != http.StatusOK || !pingBody.OK || pingBody.SentInterfaces != 2 {
		t.Fatalf("ping response = %d %+v, want 200 ok=true sentInterfaces=2", presp.StatusCode, pingBody)
	}
	if lastPing.Action != StageLinQActionHowdy || lastPing.SoftwareName != "EngineX-Diag" || lastPing.Port != 0 {
		t.Fatalf("unexpected ping packet: %+v", lastPing)
	}
	if !slices.Equal(pingTargets, []string{"192.168.10.255", "192.168.20.255"}) {
		t.Fatalf("ping targets = %v", pingTargets)
	}

	// 3. Real UDP loopback ping path (no send hook): sends to configured StageLinQAddr and does NOT pollute peers list!
	stageLinqSendUDPFn = nil
	s2 := New(Config{
		StateDir: t.TempDir(),
		UIDir:    t.TempDir(),
	}, nil)
	s2.stageLinq.cfgAddr = probeRecv.LocalAddr().String()
	defer s2.Close()

	if n := s2.stageLinq.SendDiscoveryPing(); n != 1 {
		t.Fatalf("loopback SendDiscoveryPing = %d, want 1", n)
	}
	buf := make([]byte, 512)
	_ = probeRecv.SetReadDeadline(time.Now().Add(time.Second))
	rn, _, err := probeRecv.ReadFrom(buf)
	if err != nil {
		t.Fatalf("did not receive real UDP StageLinQ ping: %v", err)
	}
	pkt, err := ParseStageLinQDiscovery(buf[:rn])
	if err != nil || pkt.SoftwareName != "EngineX-Diag" || pkt.Action != StageLinQActionHowdy || pkt.Port != 0 {
		t.Fatalf("unexpected real UDP ping payload: %+v (%v)", pkt, err)
	}
	// Self-ping handled by s2 must be ignored and never added to peers!
	s2.stageLinq.handlePacket(buf[:rn], net.ParseIP("127.0.0.1"))
	if got := len(s2.stageLinq.snapshot().Peers); got != 0 {
		t.Fatalf("own EngineX-Diag ping polluted peers: %+v", s2.stageLinq.snapshot().Peers)
	}
}
