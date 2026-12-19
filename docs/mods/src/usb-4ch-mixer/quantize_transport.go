package usb4ch

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/textproto"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultEngineWebUIURL  = "http://127.0.0.1:8080"
	defaultQuantizeTarget  = "udp://127.0.0.1:17846"
	quantizeClockPollEvery = 80 * time.Millisecond
)

func envEngineWebUIURL() string {
	if u := strings.TrimSpace(os.Getenv("ENGINEX_WEBUI_URL")); u != "" {
		return strings.TrimRight(u, "/")
	}
	return defaultEngineWebUIURL
}

func envQuantizeTarget() string {
	if u := strings.TrimSpace(os.Getenv("ENGINEX_QUANTIZE_TARGET")); u != "" {
		return u
	}
	return defaultQuantizeTarget
}

// quantizeSink writes fixed-size EXQM packets to either a dedicated UDP endpoint
// (default udp://127.0.0.1:17846) or a Unix datagram socket (unixgram:///path).
type quantizeSink struct {
	target   string
	udpConn  *net.UDPConn
	udpDst   *net.UDPAddr
	unixConn *net.UnixConn
	unixDst  *net.UnixAddr
}

func openQuantizeSink(target string) (*quantizeSink, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		target = defaultQuantizeTarget
	}
	if strings.HasPrefix(target, "unixgram://") {
		sockPath := strings.TrimPrefix(target, "unixgram://")
		if sockPath == "" {
			return nil, errors.New("empty unixgram socket path")
		}
		dst := &net.UnixAddr{Name: sockPath, Net: "unixgram"}
		conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: "", Net: "unixgram"})
		if err != nil {
			return nil, err
		}
		return &quantizeSink{target: target, unixConn: conn, unixDst: dst}, nil
	}
	hostPort := strings.TrimPrefix(target, "udp://")
	dst, err := net.ResolveUDPAddr("udp4", hostPort)
	if err != nil {
		return nil, fmt.Errorf("resolve quantize UDP target %q: %w", target, err)
	}
	var bindAddr *net.UDPAddr
	if dst.IP == nil || dst.IP.IsLoopback() {
		bindAddr = &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0}
	} else {
		bindAddr = &net.UDPAddr{Port: 0}
	}
	conn, err := net.ListenUDP("udp4", bindAddr)
	if err != nil && bindAddr.IP != nil {
		conn, err = net.ListenUDP("udp4", &net.UDPAddr{Port: 0})
	}
	if err != nil {
		return nil, err
	}
	return &quantizeSink{target: target, udpConn: conn, udpDst: dst}, nil
}

func (s *quantizeSink) Send(pkt []byte) error {
	if s == nil {
		return nil
	}
	if s.udpConn != nil && s.udpDst != nil {
		_ = s.udpConn.SetWriteDeadline(time.Now().Add(20 * time.Millisecond))
		_, err := s.udpConn.WriteToUDP(pkt, s.udpDst)
		return err
	}
	if s.unixConn != nil && s.unixDst != nil {
		_ = s.unixConn.SetWriteDeadline(time.Now().Add(20 * time.Millisecond))
		_, err := s.unixConn.WriteToUnix(pkt, s.unixDst)
		return err
	}
	return nil
}

func (s *quantizeSink) Close() {
	if s == nil {
		return
	}
	if s.udpConn != nil {
		_ = s.udpConn.Close()
		s.udpConn = nil
	}
	if s.unixConn != nil {
		_ = s.unixConn.Close()
		s.unixConn = nil
	}
}

type quantizeHTTPStatusError struct{ status string }

func (e quantizeHTTPStatusError) Error() string { return "HTTP " + e.status }

func parseLoopbackHTTPBase(base string) (addr, prefix string, err error) {
	rest, ok := strings.CutPrefix(base, "http://")
	if !ok {
		return "", "", fmt.Errorf("unsupported webui url %q", base)
	}
	hostPort, p, hasSlash := strings.Cut(rest, "/")
	if hostPort == "" {
		return "", "", fmt.Errorf("missing host in %q", base)
	}
	if !strings.Contains(hostPort, ":") || (strings.HasPrefix(hostPort, "[") && !strings.Contains(hostPort, "]:")) {
		hostPort += ":80"
	}
	if hasSlash && p != "" {
		prefix = "/" + strings.TrimRight(p, "/")
	}
	return hostPort, prefix, nil
}

// engineClockClient polls EngineX's existing loopback beat/playback clock endpoint
// (/v1/enginex/clock with /peer/decks fallback) via raw HTTP/1.0 over TCP so the
// static Mod helper avoids pulling net/http into the binary.
type engineClockClient struct {
	baseURL             string
	clockAPIAbsentUntil time.Time
}

func newEngineClockClient(baseURL string) *engineClockClient {
	return &engineClockClient{baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/")}
}

func (c *engineClockClient) fetchJSON(path string, out any) error {
	if c == nil || c.baseURL == "" {
		return errors.New("empty webui url")
	}
	addr, prefix, err := parseLoopbackHTTPBase(c.baseURL)
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("tcp", addr, 120*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(200 * time.Millisecond))
	reqPath := prefix + path
	if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.0\r\nHost: %s\r\nConnection: close\r\n\r\n", reqPath, addr); err != nil {
		return err
	}
	r := bufio.NewReader(conn)
	tp := textproto.NewReader(r)
	line, err := tp.ReadLine()
	if err != nil {
		return err
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[1] != "200" {
		status := line
		if len(fields) >= 2 {
			status = fields[1]
		}
		return quantizeHTTPStatusError{status: status}
	}
	if _, err := tp.ReadMIMEHeader(); err != nil {
		return err
	}
	return json.NewDecoder(io.LimitReader(r, 256<<10)).Decode(out)
}

func (c *engineClockClient) FetchDecks() ([]engineClockDeck, error) {
	now := time.Now()
	if now.After(c.clockAPIAbsentUntil) {
		var resp struct {
			ClockAPI bool              `json:"clockApi"`
			Now      int64             `json:"now"`
			Decks    []engineClockDeck `json:"decks"`
		}
		err := c.fetchJSON("/v1/enginex/clock", &resp)
		if err == nil && resp.ClockAPI {
			return resp.Decks, nil
		}
		if err == nil {
			c.clockAPIAbsentUntil = now.Add(60 * time.Second)
		} else {
			var hs quantizeHTTPStatusError
			if errors.As(err, &hs) && (hs.status == "404" || hs.status == "501") {
				c.clockAPIAbsentUntil = now.Add(30 * time.Second)
			} else {
				return nil, err
			}
		}
	}

	// Fallback for stream-sync builds exposing /peer/decks without /v1/enginex/clock.
	var peerResp struct {
		Decks []engineClockDeck `json:"decks"`
	}
	if err := c.fetchJSON("/peer/decks", &peerResp); err != nil {
		return nil, err
	}
	for i := range peerResp.Decks {
		peerResp.Decks[i].Source = "local"
		peerResp.Decks[i].SourceID = fmt.Sprintf("local:%d", peerResp.Decks[i].Deck)
		if peerResp.Decks[i].At == 0 {
			peerResp.Decks[i].At = peerResp.Decks[i].Sent
		}
	}
	return peerResp.Decks, nil
}

// runQuantizeLANReceiver listens on dedicated UDP port :17845 for EXQM metadata packets
// from the Right SC5000 peer. Completely decoupled from PCM UDP (:17842) so metadata loss
// or malformed packets never stall or mute audio.
func (f *mixerMod) runQuantizeLANReceiver(stop <-chan struct{}) {
	port := f.quantizeLANPort
	if port <= 0 {
		port = LANQuantizeMetaPort
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
	if err != nil {
		f.quantize.logger.Logf(f.quantize.nowNs(), "lan_rx_bind", "LAN metadata UDP bind :%d failed: %v", port, err)
		return
	}
	defer conn.Close()
	_ = conn.SetReadBuffer(65536)

	buf := make([]byte, 256)
	for {
		select {
		case <-stop:
			return
		default:
		}
		_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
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
		_, _, _ = f.quantize.IngestLANPacket(buf[:n])
	}
}

// runQuantizeLeftHost runs the low-rate (25 Hz + immediate event) EngineX clock poller
// and local DJM-450 firmware EXQM metadata publisher completely off the PCM/ALSA audio thread.
func (f *mixerMod) runQuantizeLeftHost(stop <-chan struct{}, rightSrc string) {
	var subDone chan struct{}
	if rightSrc == RightSourceLANPeer {
		subDone = make(chan struct{})
		go func() {
			defer close(subDone)
			f.runQuantizeLANReceiver(stop)
		}()
	}
	defer func() {
		if subDone != nil {
			<-subDone
		}
	}()

	sink, err := openQuantizeSink(f.quantizeTarget)
	if err != nil {
		f.quantize.logger.Logf(f.quantize.nowNs(), "sink_open", "quantize sink open failed: %v", err)
	}
	defer sink.Close()

	client := newEngineClockClient(f.webUIURL)
	var pktBuf [QuantizePacketBytes]byte

	pollClock := func() {
		if f.clockPollFunc != nil {
			f.quantize.ObserveEngineDeck(f.clockPollFunc())
			return
		}
		decks, err := client.FetchDecks()
		if err != nil {
			f.quantize.ObserveEngineDeck(nil)
			return
		}
		f.quantize.ObserveEngineDeck(selectLocalEngineDeck(decks))
	}

	publishOnce := func() {
		now := f.quantize.nowNs()
		pkt, ok := f.quantize.BuildLocalPublishPacket(now)
		if !ok {
			return
		}
		n, err := EncodeQuantizePacket(pkt, pktBuf[:])
		if err != nil {
			return
		}
		if sink != nil {
			_ = sink.Send(pktBuf[:n])
		}
	}

	pollTick := time.NewTicker(quantizeClockPollEvery)
	defer pollTick.Stop()
	pubTick := time.NewTicker(QuantizePublishInterval)
	defer pubTick.Stop()

	pollClock()
	publishOnce()

	for {
		select {
		case <-stop:
			return
		case <-pollTick.C:
			pollClock()
		case <-pubTick.C:
			publishOnce()
		case <-f.quantize.notifyCh:
			publishOnce()
		}
	}
}

// runQuantizeRightSender runs on the Right SC5000 independently of the 1.5 ms PCM UDP loop,
// transmitting EXQM beat metadata packets to Left Host on dedicated UDP port :17845 at 25 Hz
// plus immediate updates on play, pause, seek, deck-layer change, or beatgrid phase reset.
func (f *mixerMod) runQuantizeRightSender(stop <-chan struct{}, discoveredRoute *atomic.Value, manualPeer string) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: 0})
	if err != nil {
		f.quantize.logger.Logf(f.quantize.nowNs(), "lan_tx_open", "LAN metadata UDP sender init failed: %v", err)
		return
	}
	defer conn.Close()

	port := f.quantizeLANPort
	if port <= 0 {
		port = LANQuantizeMetaPort
	}
	client := newEngineClockClient(f.webUIURL)
	var pktBuf [QuantizePacketBytes]byte

	resolveDst := func() (netip.AddrPort, bool) {
		peerIP := strings.TrimSpace(manualPeer)
		if peerIP == "" && discoveredRoute != nil {
			if route, ok := discoveredRoute.Load().(peerRoute); ok {
				peerIP = route.PeerIP
			}
		}
		if peerIP == "" {
			return netip.AddrPort{}, false
		}
		addr, err := netip.ParseAddr(peerIP)
		if err != nil {
			return netip.AddrPort{}, false
		}
		return netip.AddrPortFrom(addr.Unmap(), uint16(port)), true
	}

	pollClock := func() {
		if f.clockPollFunc != nil {
			f.quantize.ObserveEngineDeck(f.clockPollFunc())
			return
		}
		decks, err := client.FetchDecks()
		if err != nil {
			f.quantize.ObserveEngineDeck(nil)
			return
		}
		f.quantize.ObserveEngineDeck(selectLocalEngineDeck(decks))
	}

	sendOnce := func() {
		dst, ok := resolveDst()
		if !ok {
			return
		}
		now := f.quantize.nowNs()
		pkt, ok := f.quantize.BuildLANPeerPublishPacket(now)
		if !ok {
			return
		}
		n, err := EncodeQuantizePacket(pkt, pktBuf[:])
		if err != nil {
			return
		}
		_ = conn.SetWriteDeadline(time.Now().Add(20 * time.Millisecond))
		_, _ = conn.WriteToUDPAddrPort(pktBuf[:n], dst)
	}

	pollTick := time.NewTicker(quantizeClockPollEvery)
	defer pollTick.Stop()
	pubTick := time.NewTicker(QuantizePublishInterval)
	defer pubTick.Stop()

	pollClock()
	sendOnce()

	for {
		select {
		case <-stop:
			return
		case <-pollTick.C:
			pollClock()
		case <-pubTick.C:
			sendOnce()
		case <-f.quantize.notifyCh:
			sendOnce()
		}
	}
}
