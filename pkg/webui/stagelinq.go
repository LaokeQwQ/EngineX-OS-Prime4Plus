package webui

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/unix"
)

const (
	// StageLinQPort is the standard UDP discovery port used by Denon Engine OS,
	// SoundSwitch, Resolume, MixEmergency, and Engine DJ.
	StageLinQPort           = 51337
	StageLinQActionHowdy    = "DISCOVERER_HOWDY_"
	StageLinQActionExit     = "DISCOVERER_EXIT_"
	stageLinQMaxPeers       = 64
	stageLinQPeerTTL        = 15 * time.Second
	stageLinQRelayCooldown  = 1500 * time.Millisecond
	stageLinQMaxDedup       = 256
	stageLinQMaxPacketBytes = 2048
	stageLinQMaxStringBytes = 512

	bbrUnavailableNote = "Stock signed PRIME 4+ 5.4.0 kernel (LoadPin) ships tcp_cubic only; BBR auto-enables on kernels with tcp_bbr, while low-bufferbloat fq_codel + tcp_notsent_lowat=16384 is active."
)

// Overridable paths and hooks for deterministic off-deck unit tests.
var (
	netProcRoot            = "/proc"
	netSysRoot             = "/sys"
	netInterfacesFn        func() ([]net.Interface, error)
	netInterfaceAddrsFn    = func(iface net.Interface) ([]net.Addr, error) { return iface.Addrs() }
	netReadWiFiPSFn        func() (bool, bool)
	netSetWiFiPSFn         func(ctx context.Context, enable bool) error
	stageLinqListSubnetsFn func() []stageLinQSubnet
	stageLinqSendUDPFn     func(srcIP, dstIP net.IP, dstPort int, payload []byte) error
)

// StageLinQPacket represents a parsed StageLinQ UDP 51337 "airD" discovery frame.
type StageLinQPacket struct {
	Token           [16]byte
	Source          string
	Action          string
	SoftwareName    string
	SoftwareVersion string
	Port            uint16
}

// ParseStageLinQDiscovery decodes a StageLinQ "airD" discovery datagram:
// 4-byte "airD" magic, 16-byte UUID token, four uint32-byte-length-prefixed
// UTF-16BE strings (Source, Action, SoftwareName, SoftwareVersion), and a
// big-endian uint16 service port.
func ParseStageLinQDiscovery(pkt []byte) (StageLinQPacket, error) {
	var p StageLinQPacket
	if len(pkt) < 20 || string(pkt[:4]) != "airD" {
		return p, errors.New("not a StageLinQ discovery packet")
	}
	copy(p.Token[:], pkt[4:20])
	b := pkt[20:]
	var fields [4]string
	for i := range fields {
		if len(b) < 4 {
			return p, errors.New("truncated StageLinQ discovery packet")
		}
		n := binary.BigEndian.Uint32(b[:4])
		b = b[4:]
		if n%2 != 0 || n > stageLinQMaxStringBytes || uint64(n) > uint64(len(b)) {
			return p, errors.New("invalid StageLinQ UTF-16BE string length")
		}
		u := make([]uint16, n/2)
		for j := range u {
			u[j] = binary.BigEndian.Uint16(b[2*j : 2*j+2])
		}
		fields[i] = string(utf16.Decode(u))
		b = b[n:]
	}
	if len(b) < 2 {
		return p, errors.New("truncated StageLinQ discovery port")
	}
	p.Source = fields[0]
	p.Action = fields[1]
	p.SoftwareName = fields[2]
	p.SoftwareVersion = fields[3]
	p.Port = binary.BigEndian.Uint16(b[:2])
	return p, nil
}

// EncodeStageLinQDiscovery serializes p into the StageLinQ "airD" wire format.
func EncodeStageLinQDiscovery(p StageLinQPacket) []byte {
	buf := make([]byte, 0, 128)
	buf = append(buf, "airD"...)
	buf = append(buf, p.Token[:]...)
	for _, s := range []string{p.Source, p.Action, p.SoftwareName, p.SoftwareVersion} {
		u := utf16.Encode([]rune(s))
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(u)*2))
		for _, c := range u {
			buf = binary.BigEndian.AppendUint16(buf, c)
		}
	}
	return binary.BigEndian.AppendUint16(buf, p.Port)
}

func formatStageLinQToken(tok [16]byte) string {
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		tok[0:4], tok[4:6], tok[6:8], tok[8:10], tok[10:16])
}

func setStageLinQSocketOpts(_, _ string, c syscall.RawConn) error {
	var sockErr error
	err := c.Control(func(fd uintptr) {
		sockErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
		if sockErr == nil {
			_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
			_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1)
		}
	})
	if err != nil {
		return err
	}
	return sockErr
}

type stageLinQSubnet struct {
	Iface     string
	IP        net.IP
	Network   *net.IPNet
	Broadcast net.IP
}

func ipv4Broadcast(ip net.IP, mask net.IPMask) net.IP {
	ip4 := ip.To4()
	if ip4 == nil || len(mask) != 4 {
		return nil
	}
	ones, bits := mask.Size()
	if bits != 32 || ones >= 31 {
		return nil
	}
	bcast := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		bcast[i] = ip4[i] | ^mask[i]
	}
	return bcast
}

func defaultStageLinQSubnets() []stageLinQSubnet {
	listFn := netInterfacesFn
	if listFn == nil {
		listFn = net.Interfaces
	}
	ifaces, err := listFn()
	if err != nil {
		return nil
	}
	var out []stageLinQSubnet
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, err := netInterfaceAddrsFn(iface)
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() {
				continue
			}
			bcast := ipv4Broadcast(ip4, ipNet.Mask)
			if bcast == nil {
				continue
			}
			out = append(out, stageLinQSubnet{
				Iface:     iface.Name,
				IP:        append(net.IP(nil), ip4...),
				Network:   &net.IPNet{IP: ip4.Mask(ipNet.Mask), Mask: ipNet.Mask},
				Broadcast: bcast,
			})
		}
	}
	return out
}

func defaultStageLinQSendUDP(srcIP, dstIP net.IP, dstPort int, payload []byte) error {
	lc := net.ListenConfig{
		Control: func(_, _ string, c syscall.RawConn) error {
			var sockErr error
			if err := c.Control(func(fd uintptr) {
				sockErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1)
			}); err != nil {
				return err
			}
			return sockErr
		},
	}
	bindAddr := "0.0.0.0:0"
	if ip4 := srcIP.To4(); ip4 != nil {
		bindAddr = net.JoinHostPort(ip4.String(), "0")
	}
	pc, err := lc.ListenPacket(context.Background(), "udp4", bindAddr)
	if err != nil {
		return err
	}
	defer pc.Close()
	_ = pc.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err = pc.WriteTo(payload, &net.UDPAddr{IP: dstIP, Port: dstPort})
	return err
}

// StageLinQPeer describes a live StageLinQ announcer seen on UDP 51337.
type StageLinQPeer struct {
	Token        string `json:"token"`
	DeviceName   string `json:"deviceName"`
	Software     string `json:"software"`
	Version      string `json:"version"`
	IP           string `json:"ip"`
	Port         uint16 `json:"port"`
	Self         bool   `json:"self"`
	LastSeenUnix int64  `json:"lastSeenUnix"`
	AgeSec       int64  `json:"ageSec"`
}

// StageLinQStatus is the StageLinQ diagnostics section of NetworkStatus.
type StageLinQStatus struct {
	Listening      bool            `json:"listening"`
	RelayEnabled   bool            `json:"relayEnabled"`
	RelayedPackets int64           `json:"relayedPackets"`
	SelfAnnouncing bool            `json:"selfAnnouncing"`
	Peers          []StageLinQPeer `json:"peers"`
}

// NetworkInterfaceStatus reports link and ARP/rp_filter hardening state per NIC.
type NetworkInterfaceStatus struct {
	Name          string `json:"name"`
	Up            bool   `json:"up"`
	Carrier       bool   `json:"carrier"`
	IPv4          string `json:"ipv4,omitempty"`
	MAC           string `json:"mac,omitempty"`
	SpeedMbps     int    `json:"speedMbps,omitempty"`
	WiFiPowerSave *bool  `json:"wifiPowerSave,omitempty"`
	ARPAnnounce   int    `json:"arpAnnounce"`
	ARPIgnore     int    `json:"arpIgnore"`
	RPFilter      int    `json:"rpFilter"`
}

// NetworkStatus is returned by GET /v1/enginex/network/status and GET /api/network/status.
type NetworkStatus struct {
	TCPCongestion   string                   `json:"tcpCongestion"`
	TCPAvailable    []string                 `json:"tcpAvailable"`
	BBRAvailable    bool                     `json:"bbrAvailable"`
	BBRActive       bool                     `json:"bbrActive"`
	BBRNote         string                   `json:"bbrNote"`
	DefaultQdisc    string                   `json:"defaultQdisc"`
	TCPNotsentLowat int                      `json:"tcpNotsentLowat"`
	TCPFastOpen     int                      `json:"tcpFastOpen"`
	TCPAutocorking  int                      `json:"tcpAutocorking"`
	Interfaces      []NetworkInterfaceStatus `json:"interfaces"`
	StageLinQ       StageLinQStatus          `json:"stageLinq"`
}

type stageLinQPeerRecord struct {
	token      string
	deviceName string
	software   string
	version    string
	ip         string
	port       uint16
	self       bool
	lastSeen   time.Time
}

type stageLinQRelayKey struct {
	token  [16]byte
	action string
	port   uint16
}

type stageLinQRelayRecord struct {
	at       time.Time
	originIP string
}

type stageLinqMonitor struct {
	s         *Server
	cfgAddr   string
	stateDir  string
	pingToken [16]byte
	nowFn     func() time.Time

	mu           sync.Mutex
	conn         net.PacketConn
	boundAddr    string
	listening    bool
	peers        map[string]stageLinQPeerRecord
	relayDedup   map[stageLinQRelayKey]stageLinQRelayRecord
	relayedCount atomic.Int64

	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

func newStageLinqMonitor(s *Server) *stageLinqMonitor {
	m := &stageLinqMonitor{
		s:          s,
		nowFn:      time.Now,
		peers:      make(map[string]stageLinQPeerRecord),
		relayDedup: make(map[stageLinQRelayKey]stageLinQRelayRecord),
		stop:       make(chan struct{}),
	}
	if s != nil {
		m.cfgAddr = strings.TrimSpace(s.cfg.StageLinQAddr)
		m.stateDir = s.cfg.StateDir
	}
	_, _ = rand.Read(m.pingToken[:])
	return m
}

func (m *stageLinqMonitor) setNowFn(fn func() time.Time) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.nowFn = fn
	m.mu.Unlock()
}

func (m *stageLinqMonitor) now() time.Time {
	if m == nil {
		return time.Now()
	}
	m.mu.Lock()
	fn := m.nowFn
	m.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

func (m *stageLinqMonitor) subnets() []stageLinQSubnet {
	if fn := stageLinqListSubnetsFn; fn != nil {
		return fn()
	}
	return defaultStageLinQSubnets()
}

func (m *stageLinqMonitor) Addr() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.boundAddr
}

func (m *stageLinqMonitor) start(listenAddr string) {
	lc := net.ListenConfig{Control: setStageLinQSocketOpts}
	pc, err := lc.ListenPacket(context.Background(), "udp4", listenAddr)
	if err != nil {
		log.Printf("stream-sync: StageLinQ passive observer could not bind %s: %v", listenAddr, err)
		return
	}
	m.mu.Lock()
	m.conn = pc
	m.boundAddr = pc.LocalAddr().String()
	m.listening = true
	m.mu.Unlock()

	m.wg.Add(1)
	go m.readLoop(pc)
}

func (m *stageLinqMonitor) close() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() {
		close(m.stop)
		m.mu.Lock()
		conn := m.conn
		m.conn = nil
		m.listening = false
		m.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
	})
	m.wg.Wait()
}

func (m *stageLinqMonitor) readLoop(pc net.PacketConn) {
	defer m.wg.Done()
	buf := make([]byte, stageLinQMaxPacketBytes)
	for {
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			select {
			case <-m.stop:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if n < 20 {
			continue
		}
		var srcIP net.IP
		if ua, ok := addr.(*net.UDPAddr); ok && ua != nil {
			srcIP = ua.IP
		}
		raw := make([]byte, n)
		copy(raw, buf[:n])
		m.handlePacket(raw, srcIP)
	}
}

func (m *stageLinqMonitor) isLocalIP(ip net.IP, subs []stageLinQSubnet) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	for _, sub := range subs {
		if sub.IP != nil && sub.IP.Equal(ip4) {
			return true
		}
	}
	return false
}

func peerMapKey(p StageLinQPacket, ipStr string) string {
	var zero [16]byte
	if p.Token != zero {
		return formatStageLinQToken(p.Token)
	}
	return fmt.Sprintf("zero:%s:%s:%d", ipStr, p.SoftwareName, p.Port)
}

func (m *stageLinqMonitor) prunePeersLocked(now time.Time) {
	for k, rec := range m.peers {
		if now.Sub(rec.lastSeen) > stageLinQPeerTTL {
			delete(m.peers, k)
		}
	}
}

func (m *stageLinqMonitor) pruneDedupLocked(now time.Time) {
	if len(m.relayDedup) == 0 {
		return
	}
	cutoff := stageLinQRelayCooldown * 4
	for k, rec := range m.relayDedup {
		if now.Sub(rec.at) > cutoff {
			delete(m.relayDedup, k)
		}
	}
	for len(m.relayDedup) > stageLinQMaxDedup {
		var oldestKey stageLinQRelayKey
		var oldestAt time.Time
		first := true
		for k, rec := range m.relayDedup {
			if first || rec.at.Before(oldestAt) {
				oldestKey = k
				oldestAt = rec.at
				first = false
			}
		}
		delete(m.relayDedup, oldestKey)
	}
}

func (m *stageLinqMonitor) handlePacket(raw []byte, srcIP net.IP) {
	pkt, err := ParseStageLinQDiscovery(raw)
	if err != nil {
		return
	}
	// Never record or relay our own benign diagnostic discovery pings.
	if pkt.Token == m.pingToken && pkt.SoftwareName == "EngineX-Diag" && pkt.Port == 0 {
		return
	}
	ipStr := ""
	if ip4 := srcIP.To4(); ip4 != nil {
		ipStr = ip4.String()
	} else if srcIP != nil {
		ipStr = srcIP.String()
	}
	now := m.now()
	subs := m.subnets()
	isSelf := m.isLocalIP(srcIP, subs)
	tokStr := formatStageLinQToken(pkt.Token)
	key := peerMapKey(pkt, ipStr)

	if pkt.Action == StageLinQActionExit {
		m.mu.Lock()
		var zero [16]byte
		if pkt.Token != zero {
			delete(m.peers, key)
		} else {
			for k, rec := range m.peers {
				if rec.ip == ipStr && (rec.software == pkt.SoftwareName || (pkt.Port != 0 && rec.port == pkt.Port)) {
					delete(m.peers, k)
				}
			}
		}
		m.mu.Unlock()
		return
	}

	if pkt.Action != StageLinQActionHowdy {
		return
	}

	relayKey := stageLinQRelayKey{token: pkt.Token, action: pkt.Action, port: pkt.Port}
	var relayTargets []stageLinQSubnet

	m.mu.Lock()
	m.prunePeersLocked(now)
	m.pruneDedupLocked(now)

	// Detect echoed broadcasts of packets we just relayed out another NIC so we neither
	// re-relay them nor overwrite the remote peer's IP with our own NIC's IP.
	dedupRec, seenRecent := m.relayDedup[relayKey]
	if seenRecent && now.Sub(dedupRec.at) >= stageLinQRelayCooldown {
		seenRecent = false
	}
	isRelayedEcho := seenRecent && isSelf && dedupRec.originIP != "" && dedupRec.originIP != ipStr

	if !isRelayedEcho {
		if _, exists := m.peers[key]; !exists && len(m.peers) >= stageLinQMaxPeers {
			// Evict oldest non-self peer (or oldest peer if all are self).
			var evictKey string
			var evictAt time.Time
			found := false
			for k, rec := range m.peers {
				if !found || (!rec.self && m.peers[evictKey].self) || (rec.self == m.peers[evictKey].self && rec.lastSeen.Before(evictAt)) {
					evictKey = k
					evictAt = rec.lastSeen
					found = true
				}
			}
			if found {
				delete(m.peers, evictKey)
			}
		}
		m.peers[key] = stageLinQPeerRecord{
			token:      tokStr,
			deviceName: pkt.Source,
			software:   pkt.SoftwareName,
			version:    pkt.SoftwareVersion,
			ip:         ipStr,
			port:       pkt.Port,
			self:       isSelf,
			lastSeen:   now,
		}
	}

	if m.s != nil && m.s.stageLinqRelayOn.Load() && !seenRecent {
		relayTargets = selectRelayTargets(srcIP, subs)
		if len(relayTargets) > 0 {
			m.relayDedup[relayKey] = stageLinQRelayRecord{
				at:       now,
				originIP: ipStr,
			}
		}
	}
	m.mu.Unlock()

	if len(relayTargets) > 0 {
		sendFn := stageLinqSendUDPFn
		if sendFn == nil {
			sendFn = defaultStageLinQSendUDP
		}
		for _, target := range relayTargets {
			if err := sendFn(target.IP, target.Broadcast, StageLinQPort, raw); err == nil {
				m.relayedCount.Add(1)
			}
		}
	}
}

// selectRelayTargets finds all active non-loopback IPv4 interfaces on DIFFERENT
// subnets from srcIP. If srcIP does not belong to any local subnet, or if every
// interface shares srcIP's subnet, it returns nil so packets never loop back.
func selectRelayTargets(srcIP net.IP, subs []stageLinQSubnet) []stageLinQSubnet {
	ip4 := srcIP.To4()
	if ip4 == nil || len(subs) < 2 {
		return nil
	}
	originBcasts := make(map[string]struct{})
	matchedOrigin := false
	for _, sub := range subs {
		if sub.Network != nil && sub.Network.Contains(ip4) {
			matchedOrigin = true
			if sub.Broadcast != nil {
				originBcasts[sub.Broadcast.String()] = struct{}{}
			}
		}
	}
	if !matchedOrigin {
		return nil
	}
	seenTargetBcast := make(map[string]struct{})
	var targets []stageLinQSubnet
	for _, sub := range subs {
		if sub.Network == nil || sub.Broadcast == nil {
			continue
		}
		if sub.Network.Contains(ip4) {
			continue
		}
		bKey := sub.Broadcast.String()
		if _, sameOrigin := originBcasts[bKey]; sameOrigin {
			continue
		}
		if _, dup := seenTargetBcast[bKey]; dup {
			continue
		}
		seenTargetBcast[bKey] = struct{}{}
		targets = append(targets, sub)
	}
	return targets
}

// SendDiscoveryPing broadcasts a benign StageLinQ DISCOVERER_HOWDY_ probe
// (SoftwareName: "EngineX-Diag", port 0) to every UP non-loopback IPv4
// interface's broadcast address on UDP 51337 (or to the configured test address).
func (m *stageLinqMonitor) SendDiscoveryPing() int {
	if m == nil {
		return 0
	}
	pkt := EncodeStageLinQDiscovery(StageLinQPacket{
		Token:           m.pingToken,
		Source:          "EngineX OS",
		Action:          StageLinQActionHowdy,
		SoftwareName:    "EngineX-Diag",
		SoftwareVersion: "1.0",
		Port:            0,
	})

	// Explicit test UDP sender hook always tests the multi-interface broadcast path.
	if sendFn := stageLinqSendUDPFn; sendFn != nil {
		subs := m.subnets()
		seen := make(map[string]struct{})
		sent := 0
		for _, sub := range subs {
			if sub.Broadcast == nil {
				continue
			}
			key := sub.Iface + "|" + sub.Broadcast.String()
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			if err := sendFn(sub.IP, sub.Broadcast, StageLinQPort, pkt); err == nil {
				sent++
			}
		}
		return sent
	}

	// Configured test listener address (e.g. "127.0.0.1:0" or "127.0.0.1:55555").
	if m.cfgAddr != "" {
		targetAddr := m.Addr()
		if targetAddr == "" {
			targetAddr = m.cfgAddr
		}
		udpAddr, err := net.ResolveUDPAddr("udp4", targetAddr)
		if err != nil {
			return 0
		}
		if err := defaultStageLinQSendUDP(nil, udpAddr.IP, udpAddr.Port, pkt); err != nil {
			return 0
		}
		return 1
	}

	// Never broadcast onto the host LAN outside a real deck.
	if !isDeckStateDir(m.stateDir) {
		return 0
	}

	subs := m.subnets()
	seen := make(map[string]struct{})
	sent := 0
	for _, sub := range subs {
		if sub.Broadcast == nil {
			continue
		}
		key := sub.Iface + "|" + sub.Broadcast.String()
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if err := defaultStageLinQSendUDP(sub.IP, sub.Broadcast, StageLinQPort, pkt); err == nil {
			sent++
		}
	}
	return sent
}

func (m *stageLinqMonitor) snapshot() StageLinQStatus {
	st := StageLinQStatus{
		Peers: []StageLinQPeer{},
	}
	if m == nil {
		return st
	}
	if m.s != nil {
		st.RelayEnabled = m.s.stageLinqRelayOn.Load()
	}
	st.RelayedPackets = m.relayedCount.Load()

	now := m.now()
	m.mu.Lock()
	st.Listening = m.listening
	m.prunePeersLocked(now)
	peers := make([]StageLinQPeer, 0, len(m.peers))
	for _, rec := range m.peers {
		age := int64(now.Sub(rec.lastSeen).Seconds())
		if age < 0 {
			age = 0
		}
		if rec.self {
			st.SelfAnnouncing = true
		}
		peers = append(peers, StageLinQPeer{
			Token:        rec.token,
			DeviceName:   rec.deviceName,
			Software:     rec.software,
			Version:      rec.version,
			IP:           rec.ip,
			Port:         rec.port,
			Self:         rec.self,
			LastSeenUnix: rec.lastSeen.Unix(),
			AgeSec:       age,
		})
	}
	m.mu.Unlock()

	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Self != peers[j].Self {
			return peers[i].Self
		}
		if peers[i].DeviceName != peers[j].DeviceName {
			return peers[i].DeviceName < peers[j].DeviceName
		}
		if peers[i].IP != peers[j].IP {
			return peers[i].IP < peers[j].IP
		}
		return peers[i].Token < peers[j].Token
	})
	st.Peers = peers
	return st
}

// startStageLinQ initializes the passive StageLinQ UDP monitor. It only binds a
// UDP socket on a real deck (isDeckStateDir -> ":51337") or when StageLinQAddr
// is explicitly configured (unit tests).
func (s *Server) startStageLinQ() {
	if s == nil {
		return
	}
	m := newStageLinqMonitor(s)
	s.stageLinq = m
	addr := strings.TrimSpace(s.cfg.StageLinQAddr)
	if addr == "" && isDeckStateDir(s.cfg.StateDir) {
		addr = fmt.Sprintf(":%d", StageLinQPort)
	}
	if addr != "" {
		m.start(addr)
	}
}

func (s *Server) closeStageLinQ() {
	if s == nil || s.stageLinq == nil {
		return
	}
	s.stageLinq.close()
}

// RegisterNetworkRoutes exposes the StageLinQ & Network Diagnostics HTTP API
// on s.mux (/api/network/* for the authenticated Web Console and /v1/enginex/network/*)
// and on s.tidal.mux (/v1/enginex/network/* for deck-local loopback clients).
func (s *Server) RegisterNetworkRoutes() {
	if s == nil {
		return
	}
	safeRegisterRoute(s.mux, "GET /api/network/status", s.handleNetworkStatus)
	safeRegisterRoute(s.mux, "POST /api/network/optimize", s.handleNetworkOptimize)
	safeRegisterRoute(s.mux, "POST /api/network/stagelinq/ping", s.handleStageLinQPing)

	safeRegisterRoute(s.mux, "GET /v1/enginex/network/status", s.handleNetworkStatus)
	safeRegisterRoute(s.mux, "POST /v1/enginex/network/optimize", s.handleNetworkOptimize)
	safeRegisterRoute(s.mux, "POST /v1/enginex/network/stagelinq/ping", s.handleStageLinQPing)
	if s.tidal != nil && s.tidal.mux != nil {
		safeRegisterRoute(s.tidal.mux, "GET /v1/enginex/network/status", s.handleNetworkStatus)
		safeRegisterRoute(s.tidal.mux, "POST /v1/enginex/network/optimize", s.handleNetworkOptimize)
		safeRegisterRoute(s.tidal.mux, "POST /v1/enginex/network/stagelinq/ping", s.handleStageLinQPing)
	}
}

func readIntFileDefault(path string, def int) int {
	raw := readTrimmedFile(path)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

func isVirtualOrIgnoredIface(name string) bool {
	if name == "" || name == "lo" {
		return true
	}
	for _, pfx := range []string{"docker", "veth", "br-", "virbr", "tun", "tap", "sit", "ip6tnl"} {
		if strings.HasPrefix(name, pfx) {
			return true
		}
	}
	return false
}

func ifaceOrderWeight(name string) int {
	switch name {
	case "eth0":
		return 0
	case "wlan0":
		return 1
	default:
		if strings.HasPrefix(name, "eth") || strings.HasPrefix(name, "en") {
			return 2
		}
		if strings.HasPrefix(name, "wlan") || strings.HasPrefix(name, "wl") {
			return 3
		}
		return 4
	}
}

func (s *Server) collectNetworkInterfaces() []NetworkInterfaceStatus {
	liveByName := make(map[string]net.Interface)
	liveIPv4 := make(map[string]string)
	listFn := netInterfacesFn
	if listFn == nil && netSysRoot == "/sys" {
		listFn = net.Interfaces
	}
	if listFn != nil {
		if ifaces, err := listFn(); err == nil {
			for _, iface := range ifaces {
				liveByName[iface.Name] = iface
				if addrs, err := netInterfaceAddrsFn(iface); err == nil {
					for _, a := range addrs {
						if ipNet, ok := a.(*net.IPNet); ok && ipNet != nil && ipNet.IP.To4() != nil {
							liveIPv4[iface.Name] = ipNet.String()
							break
						}
					}
				}
			}
		}
	}

	var names []string
	sysNetDir := filepath.Join(netSysRoot, "class/net")
	if entries, err := os.ReadDir(sysNetDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if netSysRoot == "/sys" {
				if isVirtualOrIgnoredIface(name) {
					continue
				}
			} else if name == "lo" {
				continue
			}
			names = append(names, name)
		}
	} else if netSysRoot == "/sys" {
		for name := range liveByName {
			if !isVirtualOrIgnoredIface(name) {
				names = append(names, name)
			}
		}
	}

	sort.Slice(names, func(i, j int) bool {
		wi, wj := ifaceOrderWeight(names[i]), ifaceOrderWeight(names[j])
		if wi != wj {
			return wi < wj
		}
		return names[i] < names[j]
	})

	confRoot := filepath.Join(netProcRoot, "sys/net/ipv4/conf")
	out := make([]NetworkInterfaceStatus, 0, len(names))
	for _, name := range names {
		devDir := filepath.Join(sysNetDir, name)
		st := NetworkInterfaceStatus{
			Name:        name,
			ARPAnnounce: readIntFileDefault(filepath.Join(confRoot, name, "arp_announce"), 0),
			ARPIgnore:   readIntFileDefault(filepath.Join(confRoot, name, "arp_ignore"), 0),
			RPFilter:    readIntFileDefault(filepath.Join(confRoot, name, "rp_filter"), 0),
		}

		operstate := readTrimmedFile(filepath.Join(devDir, "operstate"))
		flagsRaw := readTrimmedFile(filepath.Join(devDir, "flags"))
		if flagsRaw != "" {
			if fl, err := strconv.ParseUint(flagsRaw, 0, 64); err == nil {
				st.Up = fl&1 != 0
			}
		}
		if !st.Up && operstate == "up" {
			st.Up = true
		}

		carrierRaw := readTrimmedFile(filepath.Join(devDir, "carrier"))
		switch carrierRaw {
		case "1":
			st.Carrier = true
		case "0":
			st.Carrier = false
		default:
			st.Carrier = operstate == "up"
		}

		if mac := readTrimmedFile(filepath.Join(devDir, "address")); mac != "" {
			st.MAC = mac
		}
		if spd := readIntFileDefault(filepath.Join(devDir, "speed"), 0); spd > 0 {
			st.SpeedMbps = spd
		}
		if ipStr, ok := liveIPv4[name]; ok {
			st.IPv4 = ipStr
		}
		if live, ok := liveByName[name]; ok {
			if flagsRaw == "" && operstate == "" {
				st.Up = live.Flags&net.FlagUp != 0
			}
			if st.MAC == "" && len(live.HardwareAddr) > 0 {
				st.MAC = live.HardwareAddr.String()
			}
		}

		isWiFi := strings.HasPrefix(name, "wlan") || strings.HasPrefix(name, "wl")
		if !isWiFi {
			if _, err := os.Stat(filepath.Join(devDir, "wireless")); err == nil {
				isWiFi = true
			}
		}
		if isWiFi {
			var ps bool
			var ok bool
			if netReadWiFiPSFn != nil {
				ps, ok = netReadWiFiPSFn()
			} else if netSysRoot == "/sys" && name == "wlan0" {
				ps, ok = readWiFiPowerSave()
			}
			if ok {
				psVal := ps
				st.WiFiPowerSave = &psVal
			}
		}

		out = append(out, st)
	}
	return out
}

func (s *Server) networkStatusSnapshot() NetworkStatus {
	ipv4Root := filepath.Join(netProcRoot, "sys/net/ipv4")
	coreRoot := filepath.Join(netProcRoot, "sys/net/core")

	cc := readTrimmedFile(filepath.Join(ipv4Root, "tcp_congestion_control"))
	avail := strings.Fields(readTrimmedFile(filepath.Join(ipv4Root, "tcp_available_congestion_control")))
	if avail == nil {
		avail = []string{}
	}
	qdisc := readTrimmedFile(filepath.Join(coreRoot, "default_qdisc"))
	lowat := readIntFileDefault(filepath.Join(ipv4Root, "tcp_notsent_lowat"), 0)
	tfo := readIntFileDefault(filepath.Join(ipv4Root, "tcp_fastopen"), 0)
	autocork := readIntFileDefault(filepath.Join(ipv4Root, "tcp_autocorking"), 0)

	bbrAvail := slices.Contains(avail, "bbr")
	bbrActive := cc == "bbr"
	var bbrNote string
	switch {
	case bbrActive:
		q := qdisc
		if q == "" {
			q = "fq"
		}
		bbrNote = fmt.Sprintf("TCP BBR congestion control is active (%s qdisc, tcp_notsent_lowat=%d).", q, lowat)
	case bbrAvail:
		bbrNote = "TCP BBR is available in this kernel; run Optimize Network to enable BBR with fq pacing."
	default:
		bbrNote = bbrUnavailableNote
	}

	return NetworkStatus{
		TCPCongestion:   cc,
		TCPAvailable:    avail,
		BBRAvailable:    bbrAvail,
		BBRActive:       bbrActive,
		BBRNote:         bbrNote,
		DefaultQdisc:    qdisc,
		TCPNotsentLowat: lowat,
		TCPFastOpen:     tfo,
		TCPAutocorking:  autocork,
		Interfaces:      s.collectNetworkInterfaces(),
		StageLinQ:       s.stageLinq.snapshot(),
	}
}

// triggerPerfTune runs enginex-perf-tune synchronously (without --if-changed)
// so network sysctls, qdisc, and congestion control are immediately refreshed.
// Safe no-op in unit tests unless perfTuneRunner is explicitly injected.
func (s *Server) triggerPerfTune() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.triggerPerfTuneContext(ctx)
}

func (s *Server) triggerPerfTuneContext(parent context.Context) {
	runner := perfTuneRunner
	if runner == nil && !isDeckStateDir(s.cfg.StateDir) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	stopCancel := make(chan struct{})
	defer close(stopCancel)
	if s != nil && s.closed != nil {
		go func() {
			select {
			case <-s.closed:
				cancel()
			case <-stopCancel:
			}
		}()
	}
	if runner != nil {
		if err := runner(ctx); err != nil && ctx.Err() == nil {
			log.Printf("stream-sync: perf-tune failed: %v", err)
		}
		return
	}
	if script := resolvePerfTuneScript(); script != "" {
		cmd := exec.CommandContext(ctx, script)
		if out, err := cmd.CombinedOutput(); err != nil && ctx.Err() == nil {
			log.Printf("stream-sync: enginex-perf-tune failed: %v (%s)", err, strings.TrimSpace(string(out)))
		}
	}
}

func (s *Server) handleNetworkStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	respond(w, s.networkStatusSnapshot())
}

func (s *Server) handleNetworkOptimize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	conf := filepath.Join(netProcRoot, "sys/net/ipv4/conf")
	if netProcRoot != "/proc" || isDeckStateDir(s.cfg.StateDir) {
		if err := ownARPAddress(conf); err != nil {
			log.Printf("stream-sync: network optimize ARP/rp_filter: %v", err)
		}
	}
	if guardHostCommand("ip") == nil {
		_ = guardRoutesOnce(ctx, conf)
	}
	if netSetWiFiPSFn != nil {
		_ = netSetWiFiPSFn(ctx, false)
	} else if guardHostCommand("iw") == nil {
		_ = setWiFiPowerSave(ctx, false)
	}
	s.triggerPerfTuneContext(ctx)

	respond(w, s.networkStatusSnapshot())
}

func (s *Server) handleStageLinQPing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	sent := 0
	if s.stageLinq != nil {
		sent = s.stageLinq.SendDiscoveryPing()
	}
	respond(w, map[string]any{
		"ok":             true,
		"sentInterfaces": sent,
	})
}
