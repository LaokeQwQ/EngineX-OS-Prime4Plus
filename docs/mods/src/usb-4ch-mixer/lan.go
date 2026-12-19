package usb4ch

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	// UDP audio transport & auto-discovery ports.
	// Zero UDP sockets are opened unless the user selects LAN Peer / Right Sender mode.
	LANAudioPort     = 17842
	LANDiscoveryPort = 17843

	lanPacketMagic   = "EX4P"
	lanPacketVersion = 1
	lanHeaderBytes   = 16
	// 96 frames = 2.0 ms @ 48 kHz -> 96*4*3 = 1152 B payload + 16 B hdr = 1168 B (zero fragmentation,
	// halves Wi-Fi packet rate from 1000 pps to 500 pps for cleaner airtime & lower CPU overhead).
	lanChunkFrames = 96
	// Over wired Ethernet/USB, flush Engine's 225-frame bursts immediately in <=113-frame packets
	// (1372 B + 28 B IP/UDP = 1400 B, zero fragmentation, zero accumulator remainder -> <1 ms relative delay).
	lanWiredMaxChunk = 113
	lanMaxPayload    = 256 * 4 * 3

	// Optional header flags at pkt[10:12] (0 = legacy / unknown).
	lanFlagSenderWired uint16 = 1 << 0
	lanFlagSenderWiFi  uint16 = 1 << 1

	wiredBeaconTTL = 4 * time.Second
)

type lanBeacon struct {
	Mod      string `json:"mod"`
	Role     string `json:"role"`
	HostSide string `json:"hostSide,omitempty"`
	Port     int    `json:"port"`
	Mixer    string `json:"mixer,omitempty"`
	Iface    string `json:"iface,omitempty"`
	Wired    bool   `json:"wired,omitempty"`
}

type ifaceIPv4 struct {
	Name      string
	IP        net.IP
	Net       *net.IPNet
	Bcast     net.IP
	Transport string
	Wired     bool
}

type peerRoute struct {
	PeerIP    string
	LocalIP   string
	Transport string
	Wired     bool
}

// classifyIfaceName maps a Linux/macOS interface name to transport label and wired status.
func classifyIfaceName(name string) (transport string, wired bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasPrefix(n, "eth") || strings.HasPrefix(n, "en"):
		return "ethernet", true
	case strings.HasPrefix(n, "usb") || strings.HasPrefix(n, "rndis"):
		return "usb", true
	case strings.HasPrefix(n, "wlan") || strings.HasPrefix(n, "wl"):
		return "wifi", false
	default:
		return "lan", false
	}
}

func directedBroadcastIPv4(ipNet *net.IPNet) net.IP {
	if ipNet == nil {
		return nil
	}
	ip4 := ipNet.IP.To4()
	if ip4 == nil {
		return nil
	}
	mask := ipNet.Mask
	if len(mask) == 16 {
		mask = mask[12:16]
	}
	if len(mask) != 4 {
		return nil
	}
	if mask[0] == 255 && mask[1] == 255 && mask[2] == 255 && mask[3] == 255 {
		return nil
	}
	return net.IPv4(
		ip4[0]|^mask[0],
		ip4[1]|^mask[1],
		ip4[2]|^mask[2],
		ip4[3]|^mask[3],
	)
}

func listIPv4Interfaces() []ifaceIPv4 {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []ifaceIPv4
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		transport, wired := classifyIfaceName(ifc.Name)
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() {
				continue
			}
			out = append(out, ifaceIPv4{
				Name:      ifc.Name,
				IP:        ip4,
				Net:       ipNet,
				Bcast:     directedBroadcastIPv4(ipNet),
				Transport: transport,
				Wired:     wired,
			})
		}
	}
	return out
}

func matchLocalIfaceIn(ifaces []ifaceIPv4, peerIP net.IP, preferWired bool) (localIP, transport string, wired bool) {
	ip4 := peerIP.To4()
	if ip4 == nil {
		return "", "lan", false
	}
	var fallback *ifaceIPv4
	for i := range ifaces {
		ifc := &ifaces[i]
		if ifc.Net == nil || !ifc.Net.Contains(ip4) {
			continue
		}
		if ifc.Wired && preferWired {
			return ifc.IP.String(), ifc.Transport, true
		}
		if !ifc.Wired && !preferWired {
			return ifc.IP.String(), ifc.Transport, false
		}
		if fallback == nil {
			fallback = ifc
		}
	}
	if fallback != nil {
		return fallback.IP.String(), fallback.Transport, fallback.Wired
	}
	if ip4[0] == 169 && ip4[1] == 254 {
		return "", "ethernet", true
	}
	return "", "wifi", false
}

func ownIPv4Set() map[string]struct{} {
	ifaces := listIPv4Interfaces()
	set := make(map[string]struct{}, len(ifaces))
	for _, ifc := range ifaces {
		set[ifc.IP.String()] = struct{}{}
	}
	return set
}

func matchLocalIface(peerIP net.IP, preferWired bool) (localIP, transport string, wired bool) {
	return matchLocalIfaceIn(listIPv4Interfaces(), peerIP, preferWired)
}

// peerSelector prefers wired (Ethernet/USB) beacons over Wi-Fi and honors linkMode ("auto"|"ethernet"|"wifi").
type peerSelector struct {
	mu      sync.Mutex
	wired   peerRoute
	wiredAt time.Time
	wifi    peerRoute
	wifiAt  time.Time
}

func (s *peerSelector) Observe(now time.Time, r peerRoute, linkMode string) peerRoute {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Wired {
		s.wired = r
		s.wiredAt = now
	} else {
		s.wifi = r
		s.wifiAt = now
	}
	return s.bestLocked(now, linkMode)
}

func (s *peerSelector) Best(now time.Time, linkMode string) (peerRoute, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.bestLocked(now, linkMode)
	return r, r.PeerIP != ""
}

func (s *peerSelector) bestLocked(now time.Time, linkMode string) peerRoute {
	wiredFresh := s.wired.PeerIP != "" && now.Sub(s.wiredAt) <= wiredBeaconTTL
	switch linkMode {
	case LinkModeEthernet:
		if wiredFresh {
			return s.wired
		}
		return peerRoute{}
	case LinkModeWiFi:
		return s.wifi
	default: // auto: wired first, automatic fallback to Wi-Fi
		if wiredFresh {
			return s.wired
		}
		if s.wifi.PeerIP != "" {
			return s.wifi
		}
		return s.wired
	}
}

// EncodeLANPacket packs up to 256 frames of 4-channel float32 audio into a compact S24_3LE UDP packet.
func EncodeLANPacket(seq uint32, frames4 []float32, dst []byte) (int, error) {
	return EncodeLANPacketWithFlags(seq, 0, frames4, dst)
}

// EncodeLANPacketWithFlags packs up to 256 frames of 4-channel float32 audio with transport flags.
func EncodeLANPacketWithFlags(seq uint32, flags uint16, frames4 []float32, dst []byte) (int, error) {
	frames := len(frames4) / 4
	if frames <= 0 || frames > 256 {
		return 0, errors.New("invalid frame count")
	}
	need := lanHeaderBytes + frames*4*3
	if len(dst) < need {
		return 0, errors.New("packet buffer too small")
	}
	copy(dst[0:4], lanPacketMagic)
	binary.LittleEndian.PutUint16(dst[4:6], lanPacketVersion)
	binary.LittleEndian.PutUint16(dst[6:8], 4)
	binary.LittleEndian.PutUint16(dst[8:10], uint16(frames))
	binary.LittleEndian.PutUint16(dst[10:12], flags)
	binary.LittleEndian.PutUint32(dst[12:16], seq)
	Float32ToS24_3LE(frames4[:frames*4], dst[lanHeaderBytes:need])
	return need, nil
}

// DecodeLANPacket validates a UDP PCM packet and unpacks 4-channel float32 samples into dst.
// Returns (seq, frames, err).
func DecodeLANPacket(pkt []byte, dst []float32) (uint32, int, error) {
	seq, frames, _, err := DecodeLANPacketWithFlags(pkt, dst)
	return seq, frames, err
}

// DecodeLANPacketWithFlags validates a UDP PCM packet and returns (seq, frames, flags, err).
func DecodeLANPacketWithFlags(pkt []byte, dst []float32) (uint32, int, uint16, error) {
	if len(pkt) < lanHeaderBytes || string(pkt[0:4]) != lanPacketMagic {
		return 0, 0, 0, errors.New("bad packet magic")
	}
	ver := binary.LittleEndian.Uint16(pkt[4:6])
	ch := binary.LittleEndian.Uint16(pkt[6:8])
	frames := int(binary.LittleEndian.Uint16(pkt[8:10]))
	flags := binary.LittleEndian.Uint16(pkt[10:12])
	if ver != lanPacketVersion || ch != 4 || frames <= 0 || frames > 256 {
		return 0, 0, 0, errors.New("unsupported packet header")
	}
	need := lanHeaderBytes + frames*4*3
	if len(pkt) < need || len(dst) < frames*4 {
		return 0, 0, 0, errors.New("truncated packet")
	}
	seq := binary.LittleEndian.Uint32(pkt[12:16])
	S24_3LEToFloat32(pkt[lanHeaderBytes:need], dst[:frames*4])
	return seq, frames, flags, nil
}

// runLANReceiver listens on UDP :17842 for 4-channel S24_3LE packets from Right SC5000
// and broadcasts 1 Hz per-interface discovery beacons on :17843 (Ethernet prioritized over Wi-Fi).
func (f *mixerMod) runLANReceiver(stop <-chan struct{}) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: LANAudioPort})
	if err != nil {
		f.setRightErr("LAN UDP bind failed: " + err.Error())
		return
	}
	defer conn.Close()
	_ = conn.SetReadBuffer(524288)
	setUDPAudioQoS(conn)

	// Start 1 Hz per-interface LAN beacon so Right Sender discovers Left Host automatically.
	go f.runLANBeaconSender(stop)

	pkt := make([]byte, lanHeaderBytes+lanMaxPayload)
	floats := make([]float32, 256*4)
	var lastSeq uint32
	var haveSeq bool
	var prevTail [4]float32
	var haveTail bool
	var lastPeerAddr netip.Addr
	var lastFlags uint16
	var lastClassifyAt time.Time
	var deadlineAt time.Time

	for {
		select {
		case <-stop:
			return
		default:
		}
		now := time.Now()
		if now.After(deadlineAt) {
			_ = conn.SetReadDeadline(now.Add(200 * time.Millisecond))
			deadlineAt = now.Add(100 * time.Millisecond)
		}
		n, addrPort, err := conn.ReadFromUDPAddrPort(pkt)
		if err != nil {
			deadlineAt = time.Time{}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			select {
			case <-stop:
				return
			default:
				continue
			}
		}
		seq, frames, flags, err := DecodeLANPacketWithFlags(pkt[:n], floats)
		if err != nil {
			continue
		}

		gap := false
		if haveSeq {
			diff := seq - lastSeq
			if diff > 1 && diff < 1000 {
				f.rightLost.Add(uint64(diff - 1))
				gap = true
			}
		}
		lastSeq = seq
		haveSeq = true

		// Short 16-frame (0.33 ms) boundary crossfade across packet loss so drops never produce hard clicks.
		if gap && haveTail {
			blend := 16
			if frames < blend {
				blend = frames
			}
			for i := 0; i < blend; i++ {
				a := float32(i+1) / float32(blend+1)
				inv := 1.0 - a
				o := i * 4
				floats[o+0] = prevTail[0]*inv + floats[o+0]*a
				floats[o+1] = prevTail[1]*inv + floats[o+1]*a
				floats[o+2] = prevTail[2]*inv + floats[o+2]*a
				floats[o+3] = prevTail[3]*inv + floats[o+3]*a
			}
		}
		tailOff := (frames - 1) * 4
		prevTail[0] = floats[tailOff+0]
		prevTail[1] = floats[tailOff+1]
		prevTail[2] = floats[tailOff+2]
		prevTail[3] = floats[tailOff+3]
		haveTail = true

		now = time.Now()
		peerAddr := addrPort.Addr().Unmap()
		if peerAddr.IsValid() {
			if peerAddr != lastPeerAddr || flags != lastFlags || now.Sub(lastClassifyAt) >= 2*time.Second {
				peerStr := peerAddr.String()
				peerIP := net.IP(peerAddr.AsSlice())
				senderWired := flags&lanFlagSenderWired != 0
				senderWiFi := flags&lanFlagSenderWiFi != 0
				_, localTrans, localWired := matchLocalIface(peerIP, !senderWiFi)
				endToEndWired := localWired && !senderWiFi
				if flags != 0 && !senderWired {
					endToEndWired = false
				}
				transport := localTrans
				if !endToEndWired {
					transport = "wifi"
					f.rightQueue.SetTargetFill(driftTargetFillWiFi)
				} else {
					if transport == "lan" || transport == "" {
						transport = "ethernet"
					}
					f.rightQueue.SetTargetFill(f.currentWiredTarget())
				}
				if peerAddr != lastPeerAddr && lastPeerAddr.IsValid() {
					// Peer switched link (e.g., Wi-Fi -> direct Ethernet): reset queue cleanly.
					f.rightQueue.Reset()
				}
				lastPeerAddr = peerAddr
				lastFlags = flags
				lastClassifyAt = now
				f.mu.Lock()
				f.rightPeerAddr = peerStr
				f.rightTransport = transport
				f.rightErr = ""
				f.mu.Unlock()
			}
		}

		if f.mixerActive.Load() {
			f.rightQueue.Push(floats[:frames*4])
		}
		f.rightPackets.Add(1)
		f.rightLastRxNs.Store(now.UnixNano())
	}
}

func (f *mixerMod) runLANBeaconSender(stop <-chan struct{}) {
	tick := time.NewTicker(1 * time.Second)
	defer tick.Stop()

	hostSide := f.currentHostSide()
	sendOnce := func() {
		ifaces := listIPv4Interfaces()
		sentAny := false
		for _, ifc := range ifaces {
			if ifc.Bcast == nil {
				continue
			}
			conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ifc.IP, Port: 0})
			if err != nil {
				continue
			}
			payload, _ := json.Marshal(lanBeacon{
				Mod:      "usb-4ch-mixer",
				Role:     "left-host",
				HostSide: hostSide,
				Port:     LANAudioPort,
				Mixer:    "DJM-450",
				Iface:    ifc.Name,
				Wired:    ifc.Wired,
			})
			_, _ = conn.WriteToUDP(payload, &net.UDPAddr{IP: ifc.Bcast, Port: LANDiscoveryPort})
			_ = conn.Close()
			sentAny = true
		}
		if !sentAny {
			if conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: 0}); err == nil {
				payload, _ := json.Marshal(lanBeacon{
					Mod:      "usb-4ch-mixer",
					Role:     "left-host",
					HostSide: hostSide,
					Port:     LANAudioPort,
					Mixer:    "DJM-450",
				})
				_, _ = conn.WriteToUDP(payload, &net.UDPAddr{IP: net.IPv4bcast, Port: LANDiscoveryPort})
				_ = conn.Close()
			}
		}
	}

	sendOnce()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			sendOnce()
		}
	}
}

// discoverLeftHost listens for Left Host UDP beacons on :17843 and selects the best route
// according to linkMode ("auto" prefers wired over Wi-Fi; "ethernet" requires wired; "wifi" forces Wi-Fi).
func discoverLeftHost(stop <-chan struct{}, getLinkMode func() string, onRoute func(peerRoute)) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: LANDiscoveryPort})
	if err != nil {
		return
	}
	defer conn.Close()
	var sel peerSelector
	buf := make([]byte, 512)
	var lastPublished peerRoute
	var lastCheck time.Time
	ownIPs := ownIPv4Set()
	lastOwnRefresh := time.Now()
	for {
		select {
		case <-stop:
			return
		default:
		}
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, addr, err := conn.ReadFromUDP(buf)
		now := time.Now()
		if now.Sub(lastOwnRefresh) >= 5*time.Second {
			ownIPs = ownIPv4Set()
			lastOwnRefresh = now
		}
		mode := LinkModeAuto
		if getLinkMode != nil {
			mode = getLinkMode()
		}
		if err != nil {
			// Check if wired beacon expired or linkMode changed so route updates promptly.
			if now.Sub(lastCheck) >= 300*time.Millisecond {
				lastCheck = now
				best, _ := sel.Best(now, mode)
				if best != lastPublished {
					lastPublished = best
					onRoute(best)
				}
			}
			continue
		}
		var b lanBeacon
		if json.Unmarshal(buf[:n], &b) != nil || b.Mod != "usb-4ch-mixer" {
			continue
		}
		if b.Role != "left-host" && b.Role != "right-host" && b.Role != "host" {
			continue
		}
		if addr == nil || addr.IP.IsLoopback() {
			continue
		}
		ip := strings.TrimSpace(addr.IP.String())
		if ip == "" {
			continue
		}
		if _, self := ownIPs[ip]; self {
			continue
		}
		localIP, localTrans, localWired := matchLocalIface(addr.IP, b.Wired)
		// End-to-end link is wired only when both sides are on wired interfaces (or peer beacon had no iface info and local is wired).
		wired := localWired && (b.Wired || b.Iface == "")
		transport := localTrans
		if !wired {
			transport = "wifi"
		}
		best := sel.Observe(now, peerRoute{
			PeerIP:    ip,
			LocalIP:   localIP,
			Transport: transport,
			Wired:     wired,
		}, mode)
		if best != lastPublished {
			lastPublished = best
			onRoute(best)
		}
	}
}
