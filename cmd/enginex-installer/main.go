// Command enginex-installer installs EngineX OS on a supported deck
// with no input: it finds the deck, works out the model and picks the bundle (#88).
//
//	mode A: the deck is on the LAN with SSH open -> stream the Data-Bundle over SSH.
//	mode B: the deck is in fastboot (USB)         -> build a /data image and flash it.
//	mode C: Firmware Update Mode with AZ update interface -> build a 96 MiB /data image, write-part it over USB (#116).
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/Cd1s/EngineX-OS/internal/migration"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/internal/releasesig"
	"golang.org/x/crypto/ssh"

	"github.com/Cd1s/EngineX-OS/internal/installer/azimg"
	"github.com/Cd1s/EngineX-OS/internal/installer/proto"
	"github.com/Cd1s/EngineX-OS/internal/installer/proto/fastboot"
	"github.com/Cd1s/EngineX-OS/internal/installer/usb"
)

const (
	bundleSuffix  = "-EngineX-OS-Data-Bundle.tar.gz"
	bundleMaxDown = 64 << 20 // compressed, as the deck's own updater allows
	gen2ImgHeader = 128
	compatCmd     = "cat /sys/firmware/devicetree/base/compatible"
	// install.sh's own default; the variable is only set by tests.
	customDirSh = `"${ENGINEX_CUSTOM:-${` + migration.CustomEnv + `:-/data/enginex}}"`
)

var installerVersion = "dev" // set by build-installer.sh
var installerExecutable = os.Executable

// Only set by the PRIME 4+ packaging job. Keep installerVersion numeric:
// it is also the base version used for package file names.
var primeInstallerTag string

func primeInstaller() bool { return primeInstallerTag != "" }

func guiVersion() string {
	if primeInstaller() {
		return primeInstallerTag
	}
	return installerVersion
}

// options are the flags plus the seams the tests point at real local things.
type promptRequest struct {
	Kind             string
	Destructive      bool
	TitleZH, TitleEN string
	BodyZH, BodyEN   string
	Placeholder      string
}

type options struct {
	Bundle, Backup, Key, Password string
	SSHHostKey                    string
	Repo, API                     string
	Mirror                        string   // auto, gh-proxy, or off
	MirrorBase                    string   // optional GH-Proxy base override for tests (default https://gh-proxy.org/)
	GeoIPURLs                     []string // optional GeoIP probe URLs for tests
	Yes                           bool
	Uninstall                     bool
	RestoreStock                  bool
	SetupBackend                  bool
	Detect                        bool
	GUI, CLI, NoOpen              bool
	GUIAddr                       string
	OnSay                         func(zh, en string)
	OnProgress                    func(phase string, done, total int64)
	OnPrompt                      func(context.Context, promptRequest) (string, error)
	OnPhase                       func(phase string)
	runCtx                        context.Context
	HTTP                          *http.Client
	USB                           usb.Backend
	AirDAddr, EAASAddr            string        // StageLinQ and EAAS UDP listen addresses
	AirDWait                      time.Duration // how long to listen
	Subnets                       []string      // "192.168.1" prefixes (or whole addresses) to scan; nil = this machine's networks
	UIPort, SSHPort               int
	WorkDir                       string
	WaitUSB                       time.Duration
	Out                           io.Writer
	In                            io.Reader
	ListUSB                       func(context.Context) string // host USB devices, one "vid:pid name" per line
	hinted                        map[string]bool
	sshHostKeyMu                  sync.Mutex
	sshHostKeys                   map[string]string
	mirrorMu                      sync.Mutex
	chinaChecked                  bool
	chinaCheckedAt                time.Time
	chinaCacheTTL                 time.Duration
	chinaDetected                 bool
	chinaInflight                 chan struct{}
	// release is the tag the signed list of the package fetched from GitHub (or kept from such a
	// download) proves; empty for a file the user named. modeA checks it against the deck.
	release string
}

func (o *options) defaults() {
	if o.Repo == "" {
		o.Repo = defaultGitHubRepo
	}
	if o.API == "" {
		o.API = "https://api.github.com"
	}
	if o.Mirror == "" {
		o.Mirror = defaultMirrorMode
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: 10 * time.Minute}
	}
	if o.AirDAddr == "" {
		o.AirDAddr = ":51337"
	}
	if o.EAASAddr == "" {
		o.EAASAddr = ":11224"
	}
	if o.AirDWait == 0 {
		o.AirDWait = 3500 * time.Millisecond
	}
	if o.UIPort == 0 {
		o.UIPort = 8080
	}
	if o.SSHPort == 0 {
		o.SSHPort = 22
	}
	if o.WorkDir == "" {
		o.WorkDir = "."
	}
	if o.WaitUSB == 0 {
		o.WaitUSB = 10 * time.Minute
	}
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.In == nil {
		o.In = os.Stdin
	}
	if o.ListUSB == nil {
		o.ListUSB = func(ctx context.Context) string {
			devices, _ := o.enumerateUSB(ctx)
			var lines []string
			for _, info := range devices {
				lines = append(lines, usbLine(info))
			}
			return strings.Join(lines, "\n")
		}
	}
}

// hint prints a message once per run (the USB wait loop polls every second).
func (o *options) hint(key, zh, en string) {
	if o.hinted[key] {
		return
	}
	if o.hinted == nil {
		o.hinted = map[string]bool{}
	}
	o.hinted[key] = true
	o.say(zh, en)
}

var sayMu sync.Mutex

func (o *options) say(zh, en string) {
	if o.OnSay != nil {
		o.OnSay(zh, en)
	}
	sayMu.Lock()
	defer sayMu.Unlock()
	fmt.Fprintf(o.Out, "%s\n  %s\n", zh, en)
}

// firstGenGuide is shown at start-up and when no deck is found: the first-generation decks
// are invisible to this tool in normal operation (#104, "flasher doesn't see Prime Go").
const firstGenGuide = `==================================================================
 EngineX OS Installer · Denon DJ PRIME 4+ (JC11S) Edition
 [推荐 / Primary: Denon DJ PRIME 4+ (JC11S, Engine OS 5.4.0+)]
  保持 PRIME 4+ 正常开机并与电脑在同一局域网，或进入 Firmware Update Mode 并连接 USB-B 线，
  本工具将自动识别 PRIME 4+ 并完成一键安装 / 升级。
  Keep PRIME 4+ powered on in the same LAN as this computer, or boot into Firmware Update Mode
  and connect USB-B; this installer detects PRIME 4+ automatically for 1-click install/update.
 [一代机 / 1st-gen: SC5000 SC5000M SC6000 SC6000M PRIME GO PRIME 4 PRIME 2 Mixstream Pro]
  本工具在碟机正常开机时看不到一代机 / this tool cannot see a 1st-gen deck while it runs normally.
  方式 A（最简单，无需电脑）/ Option A (easiest, no computer):
    把对应机型的 *-Update.img 拷到 FAT32/exFAT U 盘根目录，插上碟机，
    点 Settings -> Update -> Reboot 即可刷入或恢复。
    Copy the model's *-Update.img to the root of a FAT32/exFAT USB stick, plug it into the
    deck, then tap Settings -> Update -> Reboot.
  方式 B（USB 线）/ Option B (USB cable):
    先在碟机上点 Settings -> Update -> Reboot to Computer Update Mode
    （进入电脑更新模式，USB ID 15e4:d006 等），再接 USB-B 线运行本工具。
    First tap Settings -> Update -> Reboot to Computer Update Mode on the deck
    (USB IDs 15e4:d006 and other model-specific IDs), then connect the USB-B cable and run this tool.
 [二代机 / 2nd-gen: SC LIVE 2/4, Mixstream Pro+/Go, PRIME 4+, PRIME GO+, PRIME 4 G2, SYSTEM ONE]
  碟机正常开机，并与电脑在同一 Wi-Fi / 局域网，本工具会自动发现并一键安装。
  Keep the deck powered on and on the same Wi-Fi / LAN as this computer; it is found and installed automatically.
==================================================================`

func (o *options) guide() {
	if primeInstaller() {
		o.say("仅限 PRIME 4+（JC11S，原厂 Engine OS 5.4.0+）。请只连接这一台碟机，使用同一局域网或 USB-B 更新模式。",
			"PRIME 4+ only (JC11S, stock Engine OS 5.4.0+). Connect only this deck, on the same LAN or in USB-B update mode.")
		return
	}
	fmt.Fprintln(o.Out, firstGenGuide)
}

// ---- boards -----------------------------------------------------------------

type model struct{ Prefix, Name string }

// The key is the board code: fastboot's "product" and the device tree's "inmusic,<code>".
var gen2Boards = map[string]model{
	"jp21": {"SCLIVE4", "Denon DJ SC LIVE 4"}, "jp20": {"SCLIVE2", "Denon DJ SC LIVE 2"},
	"jc11s": {"PRIME4PLUS", "Denon DJ PRIME 4+"}, "jp11s": {"PRIMEGOPLUS", "Denon DJ PRIME GO+"},
	"nh08s": {"MIXSTREAMPROPLUS", "Numark Mixstream Pro+"}, "nh10": {"MIXSTREAMPROGO", "Numark Mixstream Pro Go"},
	"jp24": {"PRIME4G2", "Denon DJ PRIME 4 G2"}, "rmz2": {"SYSTEMONE", "Rane SYSTEM ONE"},
}

var gen1Boards = map[string]model{
	"jp07": {"SC5000", "Denon DJ SC5000"}, "jp08": {"SC5000M", "Denon DJ SC5000M"}, "jp11": {"PRIMEGO", "Denon DJ PRIME GO"},
	"jp13": {"SC6000", "Denon DJ SC6000"}, "jp14": {"SC6000M", "Denon DJ SC6000M"},
	"jc11": {"PRIME4", "Denon DJ PRIME 4"}, "jc16": {"PRIME2", "Denon DJ PRIME 2"}, "nh08": {"MIXSTREAMPRO", "Numark Mixstream Pro"},
}

func boardCode(code string) string { return proto.BoardCode(code) }

func lookupBoard(code string) (m model, gen2, ok bool) {
	c := boardCode(code)
	if m, ok = gen2Boards[c]; ok {
		return m, true, true
	}
	m, ok = gen1Boards[c]
	return m, false, ok
}

// ---- discovery --------------------------------------------------------------

type announce struct {
	Source, Action, Software, Version string
	Port                              uint16
}

// parseAirD reads a StageLinQ discovery packet: "airD", a 16-byte token, four
// length-prefixed UTF-16BE strings (device, action, software, version), a port.
func parseAirD(b []byte) (a announce, err error) {
	if len(b) < 20 || string(b[:4]) != "airD" {
		return a, errors.New("not a StageLinQ discovery packet")
	}
	b = b[20:]
	var s [4]string
	for i := range s {
		if len(b) < 4 {
			return a, errors.New("truncated airD packet")
		}
		n := binary.BigEndian.Uint32(b)
		b = b[4:]
		if n%2 != 0 || uint64(n) > uint64(len(b)) {
			return a, errors.New("bad airD string length")
		}
		u := make([]uint16, n/2)
		for j := range u {
			u[j] = binary.BigEndian.Uint16(b[2*j:])
		}
		s[i], b = string(utf16.Decode(u)), b[n:]
	}
	if len(b) < 2 {
		return a, errors.New("truncated airD packet")
	}
	return announce{s[0], s[1], s[2], s[3], binary.BigEndian.Uint16(b)}, nil
}

type deck struct {
	IP, Name, Board  string
	Announced, Known bool   // Known: a deck we can act on (its board code is ours, or it answers like EngineX)
	UIBoard          string // unverified console model: display and mismatch checks only
	FromEAAS         bool   // unauthenticated discovery hint; never a board identity
}

func isLocalIP(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if n.IP.Equal(parsed) {
				return true
			}
		}
	}
	return false
}

// listenAirD collects the decks that announce themselves for o.AirDWait.
func listenAirD(o *options) map[string]announce { return listenAirDContext(context.Background(), o) }
func listenAirDContext(ctx context.Context, o *options) map[string]announce {
	found := map[string]announce{}
	lc := net.ListenConfig{Control: setReuseControl}
	pc, err := lc.ListenPacket(ctx, "udp4", o.AirDAddr)
	if err != nil {
		o.say("无法监听 StageLinQ 端口（"+err.Error()+"），只用局域网扫描。", "Cannot listen for StageLinQ ("+err.Error()+"); scanning only.")
		return found
	}
	defer pc.Close()
	stop := context.AfterFunc(ctx, func() { pc.Close() })
	defer stop()
	pc.SetReadDeadline(time.Now().Add(o.AirDWait))
	buf := make([]byte, 2048)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return found
		}
		a, err := parseAirD(buf[:n])
		if err != nil {
			continue
		}
		if strings.Contains(a.Action, "EXIT") {
			delete(found, from.(*net.UDPAddr).IP.String())
			continue
		}
		found[from.(*net.UDPAddr).IP.String()] = a
	}
}

// isEAAS accepts only the six-byte beacon captured on the Mixstream Pro+ (#164).
// It carries no model or authentication information.
func isEAAS(b []byte) bool {
	return len(b) == 6 && string(b) == "EAAS\x01\x00"
}

// listenEAAS collects candidate IPs, not verified decks or model identities.
func listenEAAS(o *options) map[string]bool { return listenEAASContext(context.Background(), o) }
func listenEAASContext(ctx context.Context, o *options) map[string]bool {
	found := map[string]bool{}
	lc := net.ListenConfig{Control: setReuseControl}
	pc, err := lc.ListenPacket(ctx, "udp4", o.EAASAddr)
	if err != nil {
		o.say("无法监听 EAAS 端口（"+err.Error()+"），只用 StageLinQ 与扫描。", "Cannot listen for EAAS ("+err.Error()+"); scanning only.")
		return found
	}
	defer pc.Close()
	stop := context.AfterFunc(ctx, func() { pc.Close() })
	defer stop()
	pc.SetReadDeadline(time.Now().Add(o.AirDWait))
	// Hold any UDP datagram: Windows reports WSAEMSGSIZE on truncation, which
	// would otherwise stop discovery when unrelated larger broadcasts arrive.
	buf := make([]byte, 65535)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return found
		}
		if isEAAS(buf[:n]) {
			udpAddr, ok := from.(*net.UDPAddr)
			if !ok {
				continue
			}
			ip := udpAddr.IP.String()
			// Bound memory even if many spoofed source addresses send valid beacons.
			if len(found) < 256 && !udpAddr.IP.IsUnspecified() && !udpAddr.IP.IsMulticast() && !isLocalIP(ip) {
				found[ip] = true
			}
		}
	}
}

func localSubnets() []string {
	addrs, _ := net.InterfaceAddrs()
	return subnetsOf(addrs)
}

// subnetsOf names the /24s to look through: the computer's own ones first. Some routers give out one network that is larger (192.168.4.0/22),
// and the deck gets an address in another part of it (#613): up to a /22 all of it is looked through. Of a larger one only the computer's part.
// Where two /24s of such a network meet, .255 and .0 are addresses like any other: they stand at the end, one by one.
func subnetsOf(addrs []net.Addr) []string {
	var out, more, between []string
	seen := map[string]bool{}
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.To4() == nil {
			continue
		}
		ip := n.IP.To4()
		p := fmt.Sprintf("%d.%d.%d", ip[0], ip[1], ip[2])
		if !seen[p] {
			seen[p], out = true, append(out, p)
		}
		if ones, bits := n.Mask.Size(); bits == 32 && ones >= 22 && ones < 24 {
			first, parts := ip.Mask(n.Mask), 1<<(24-ones)
			for i := range parts {
				p := fmt.Sprintf("%d.%d.%d", first[0], first[1], int(first[2])+i)
				more = append(more, p)
				if i > 0 {
					between = append(between, p+".0")
				}
				if i < parts-1 {
					between = append(between, p+".255")
				}
			}
		}
	}
	for _, p := range append(more, between...) {
		if !seen[p] {
			seen[p], out = true, append(out, p)
		}
	}
	return out
}

// hostsOf names the addresses of a /24, or the one that was given whole.
func hostsOf(p string) []string {
	if strings.Count(p, ".") == 3 {
		return []string{p}
	}
	out := make([]string, 0, 254)
	for i := 1; i < 255; i++ {
		out = append(out, fmt.Sprintf("%s.%d", p, i))
	}
	return out
}

// probeDeckUI probes the current UI, then reads a pre-5.3.0.5 deck during an upgrade, or
// (403/401 when the console asks for its access code) the login page on / is the Stream Sync one (#164).
// Older releases are probed only when the current endpoint is absent.
func probeDeckUI(ctx context.Context, c *http.Client, host string, port int) (string, bool) {
	get := func(path string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:%d%s", host, port, path), nil)
		if err != nil {
			return nil, err
		}
		return c.Do(req)
	}
	for _, prefix := range []string{"/v1/enginex", migration.APIPrefix} {
		resp, err := get(prefix + "/ui")
		if err != nil {
			return "", false
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && readErr == nil {
			var ui struct {
				Board, Language string
				OK              bool
			}
			if json.Unmarshal(body, &ui) == nil {
				if _, _, ok := lookupBoard(ui.Board); ok {
					return boardCode(ui.Board), true
				}
				if ui.Language != "" || ui.OK {
					return "", true
				}
			}
			continue
		}
		if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized {
			continue
		}
		page, err := get("/")
		if err != nil {
			return "", false
		}
		html, _ := io.ReadAll(io.LimitReader(page.Body, 2048))
		page.Body.Close()
		if page.StatusCode == http.StatusOK && bytes.Contains(html, []byte("<title>Stream Sync</title>")) {
			return "", true
		}
	}
	return "", false
}

func isDeckUI(c *http.Client, host string, port int) bool {
	_, ok := probeDeckUI(context.Background(), c, host, port)
	return ok
}

// scanLAN probes every host of the /24s with 64 workers: two seconds for one of them, seven for four.
// shortcut: only EngineX's web UI is probed, so a deck without it is found by StageLinQ
// alone; SSH banners are not scanned, as a bare port 22 says nothing about a deck.
func scanLAN(ctx context.Context, o *options) map[string]string {
	prefixes := o.Subnets
	if prefixes == nil {
		prefixes = localSubnets()
	}
	c := &http.Client{Timeout: 400 * time.Millisecond, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	jobs := make(chan string)
	var mu sync.Mutex
	hits := map[string]string{}
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for h := range jobs {
				if board, ok := probeDeckUI(ctx, c, h, o.UIPort); ok {
					mu.Lock()
					hits[h] = board
					mu.Unlock()
				}
			}
		}()
	}
send:
	for _, p := range prefixes {
		for _, h := range hostsOf(p) {
			select {
			case <-ctx.Done():
				break send
			case jobs <- h:
			}
		}
	}
	close(jobs)
	wg.Wait()
	return hits
}

func discover(ctx context.Context, o *options) []deck {
	var mu sync.Mutex
	byIP := map[string]*deck{}
	get := func(ip string) *deck {
		if byIP[ip] == nil {
			byIP[ip] = &deck{IP: ip}
		}
		return byIP[ip]
	}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for ip, a := range listenAirDContext(ctx, o) {
			mu.Lock()
			d := get(ip)
			d.Announced, d.Name = true, strings.Map(func(r rune) rune {
				if r < 32 || r == 127 {
					return -1
				}
				return r
			}, a.Source)
			if _, _, ok := lookupBoard(a.Software); ok { // decks announce their board code as the software name
				d.Board, d.Known = boardCode(a.Software), true
			}
			mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for ip := range listenEAASContext(ctx, o) {
			mu.Lock()
			d := get(ip)
			d.Announced = true
			d.FromEAAS = true
			if d.Name == "" {
				d.Name = "Unverified EAAS device"
			}
			mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for ip, board := range scanLAN(ctx, o) {
			mu.Lock()
			d := get(ip)
			d.Known, d.UIBoard = true, board
			mu.Unlock()
		}
	}()
	wg.Wait()
	var out []deck
	for _, d := range byIP {
		// What the scan has found by itself needs no beacon, and one that is heard beside it takes nothing away from it (#613).
		if d.Known && d.UIBoard != "" {
			d.FromEAAS = false
		}
		if m, _, ok := lookupBoard(d.UIBoard); ok {
			if d.Name == "" || d.Name == "Unverified EAAS device" {
				d.Name = m.Name
			} else if d.Board == "" && boardCode(d.Name) != d.UIBoard {
				d.Name += " [" + m.Name + "]"
			}
		}
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

// ---- bundle -----------------------------------------------------------------

func isGen2UpdateImgName(name, prefix string) bool {
	return strings.HasPrefix(name, prefix+"-") && strings.Contains(name, "-EngineX-OS-") && strings.HasSuffix(name, "-Update.img")
}

func isGen2BundleName(name, prefix string) bool {
	return strings.HasPrefix(name, prefix+"-") && strings.HasSuffix(name, bundleSuffix)
}

type release struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

// fetchBundle prefers this installer's matching signed sibling, else downloads the latest Gen-2 *-Update.img (or legacy Data-Bundle.tar.gz fallback)
// for prefix into dir and verifies the signed SHA-256 (#215, #239). The bridge installer keeps
// legacy input compatibility; the 5.3.0.5 on-deck updater discovers only *-Update.img.
func fetchBundle(ctx context.Context, o *options, prefix, dir string) (string, error) {
	if path, err := ownVersionPackage(o, prefix); path != "" || err != nil {
		return path, err
	}
	var rel release
	err := getJSON(ctx, o, o.API+"/repos/"+o.Repo+"/releases/latest", &rel)
	if err != nil {
		if ctx.Err() == nil {
			if local := localBundle(dir, prefix); local != "" {
				// Found by the installer, not named by the user: it must carry the signed list kept at its download.
				tag, err := verifyCached(local)
				if err != nil {
					return "", err
				}
				o.release = tag
				o.say("无法读取 GitHub 最新版本，使用已有的 "+filepath.Base(local),
					"Cannot check the latest GitHub release; using the package already here: "+filepath.Base(local))
				return local, nil
			}
		}
		return "", fmt.Errorf("GitHub release: %w", err)
	}
	pick := func(match func(string) bool) (name, url, digest string, ok bool) {
		for _, a := range rel.Assets {
			if match(a.Name) && strings.HasPrefix(a.URL, "https://") {
				return a.Name, a.URL, a.Digest, true
			}
		}
		return "", "", "", false
	}
	name, url, digest, ok := pick(func(n string) bool { return isGen2UpdateImgName(n, prefix) })
	if !ok {
		name, url, digest, ok = pick(func(n string) bool { return isGen2BundleName(n, prefix) })
	}
	if !ok {
		return "", fmt.Errorf("release %s has no %s-*-EngineX-OS-*-Update.img or %s-*%s", rel.Tag, prefix, prefix, bundleSuffix)
	}
	// The release's signed SHA256SUMS.txt is the root of trust (#239): GitHub's digest only has to agree.
	sums, sig, err := signedSums(ctx, o, &rel)
	if err != nil {
		return "", err
	}
	wantSHA, err := signedDigest(sums, name, digest)
	if err != nil {
		return "", err
	}
	dest := filepath.Join(dir, filepath.Base(name))
	if got, err := fileSHA256(dest); err == nil && strings.EqualFold(got, wantSHA) {
		o.say("使用已有的 "+filepath.Base(dest)+" ("+rel.Tag+")",
			"Using the package already here: "+filepath.Base(dest)+" ("+rel.Tag+")")
		keepSums(o, dir, sums, sig, rel.Tag)
		o.release = rel.Tag
		return dest, nil
	}
	o.say("下载 "+name+" ("+rel.Tag+")", "Downloading "+name)
	if err := download(ctx, o, url, wantSHA, dest); err != nil {
		return "", err
	}
	keepSums(o, dir, sums, sig, rel.Tag)
	o.release = rel.Tag
	return dest, nil
}

// fetchImage flashes only a file whose SHA-256 is in the release's signed SHA256SUMS.txt (#239).
// gen1Image is the first-generation *-Update.img to install: the one --image/--bundle names (it must
// be this model's EngineX AZ01 image), else a matching signed sibling or the latest release's (BH-G2-7: both Gen-1 paths always
// downloaded, so an offline install failed and an online one could flash another build).
func gen1Image(ctx context.Context, o *options, prefix string) (string, error) {
	o.release = ""
	if o.RestoreStock {
		return stockImage(ctx, o, prefix)
	}
	if o.Bundle == "" {
		return fetchImage(ctx, o, prefix)
	}
	base := filepath.Base(o.Bundle)
	if !strings.HasPrefix(base, prefix+"-") || !strings.Contains(base, "-EngineX-OS-") || !strings.HasSuffix(base, "-Update.img") {
		return "", fmt.Errorf("%s 不是这台碟机的 EngineX 镜像（应为 %s-*-EngineX-OS-*-Update.img），没有刷写任何东西 / "+
			"%s is not an EngineX image for this deck (want %s-*-EngineX-OS-*-Update.img); nothing flashed", base, prefix, base, prefix)
	}
	f, err := os.Open(o.Bundle)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil || string(magic[:]) != "AZ01" {
		return "", fmt.Errorf("%s 不是一代机的 AZ01 固件镜像，没有刷写任何东西 / %s is not a first-generation AZ01 firmware image; nothing flashed", base, base)
	}
	if err := verifyLocal(o, o.Bundle); err != nil {
		return "", err
	}
	o.say("使用指定的镜像 "+base, "Using the selected image "+base)
	return o.Bundle, nil
}

func fetchImage(ctx context.Context, o *options, prefix string) (string, error) {
	if path, err := ownVersionPackage(o, prefix); path != "" || err != nil {
		return path, err
	}
	var rel release
	if err := getJSON(ctx, o, o.API+"/repos/"+o.Repo+"/releases/latest", &rel); err != nil {
		return "", err
	}
	for _, a := range rel.Assets {
		if !strings.HasPrefix(a.Name, prefix+"-") || !strings.Contains(a.Name, "-EngineX-OS-") || !strings.HasSuffix(a.Name, "-Update.img") || !strings.HasPrefix(a.URL, "https://") {
			continue
		}
		sums, sig, err := signedSums(ctx, o, &rel)
		if err != nil {
			return "", err
		}
		digest, err := signedDigest(sums, a.Name, a.Digest)
		if err != nil {
			return "", err
		}
		path := filepath.Join(o.WorkDir, filepath.Base(a.Name))
		if err := downloadLimit(ctx, o, a.URL, digest, path, 2<<30); err != nil {
			return "", err
		}
		keepSums(o, o.WorkDir, sums, sig, rel.Tag)
		o.release = rel.Tag
		return path, nil
	}
	return "", fmt.Errorf("release %s has no %s update image", rel.Tag, prefix)
}

// Decode each candidate into a fresh release: a broken mirror response must
// neither suppress the direct retry nor leave partial metadata in the result.
func getJSON(ctx context.Context, o *options, url string, out *release) error {
	candidates := githubCandidates(ctx, o, url)
	var lastErr error
	for i, target := range candidates {
		resp, err := doGitHubCandidateGET(ctx, o, target, i, len(candidates), "application/vnd.github+json")
		if err == nil {
			var cand release
			if resp.StatusCode != http.StatusOK {
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			} else {
				err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&cand)
				if err == nil && strings.TrimSpace(cand.Tag) == "" {
					err = errors.New("unexpected response (not a GitHub release)")
				}
			}
			resp.Body.Close()
			if err == nil {
				*out = cand
				return nil
			}
		}
		lastErr = err
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return lastErr
}

func download(ctx context.Context, o *options, url, wantSHA, dest string) error {
	return downloadLimit(ctx, o, url, wantSHA, dest, bundleMaxDown+gen2ImgHeader)
}

type guiProgressWriter struct {
	w           io.Writer
	o           *options
	done, total int64
	lastPercent int
	last        time.Time
}

func (p *guiProgressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	if p.o != nil && p.o.OnProgress != nil && (p.total <= 0 || int(p.done*100/p.total) != p.lastPercent || time.Since(p.last) > 250*time.Millisecond) {
		p.lastPercent = int(p.done * 100 / max64(p.total, 1))
		p.last = time.Now()
		p.o.OnProgress("download", p.done, p.total)
	}
	return n, err
}
func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func downloadLimit(ctx context.Context, o *options, url, wantSHA, dest string, limit int64) error {
	if wantSHA == "" {
		return errors.New("download refused: missing SHA-256")
	}
	candidates := githubCandidates(ctx, o, url)
	var lastErr error
	for i, target := range candidates {
		err := downloadOne(ctx, o, target, i, len(candidates), wantSHA, dest, limit)
		if err == nil {
			return nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return lastErr
}

func downloadOne(ctx context.Context, o *options, targetURL string, idx, total int, wantSHA, dest string, limit int64) error {
	resp, err := doGitHubCandidateGET(ctx, o, targetURL, idx, total, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	part := dest + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	h := sha256.New()
	var dst io.Writer = io.MultiWriter(f, h)
	if o.OnProgress != nil {
		dst = &guiProgressWriter{w: dst, o: o, total: resp.ContentLength}
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n > limit {
		return errors.New("download exceeds size limit")
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, wantSHA) {
		return fmt.Errorf("download SHA-256 mismatch: got %s, release says %s", got, wantSHA)
	}
	return os.Rename(part, dest)
}

// obtainBundle uses --bundle/--image, else a matching signed sibling, else checks the latest release and reuses a local package
// in the work dir only when its SHA-256 matches the latest asset (or when the latest release cannot
// be read due to network/HTTP/proxy errors) (#215, #218).
func obtainBundle(ctx context.Context, o *options, prefix string) (*bundleInfo, error) {
	o.release = ""
	path := o.Bundle
	if path != "" {
		if !strings.HasPrefix(filepath.Base(path), prefix+"-") {
			return nil, fmt.Errorf("%s is not a %s image/bundle: wrong model refused", filepath.Base(path), prefix)
		}
		if err := verifyLocal(o, path); err != nil {
			return nil, err
		}
	} else {
		var err error
		if path, err = fetchBundle(ctx, o, prefix, o.WorkDir); err != nil {
			return nil, err
		}
	}
	b, err := readBundle(ctx, path)
	if err != nil {
		return nil, err
	}
	if b.bundle.Model().Prefix != prefix {
		return nil, fmt.Errorf("%s is for %s, not %s: wrong model refused", filepath.Base(path), b.bundle.Model().Prefix, prefix)
	}
	return b, nil
}

func localBundle(dir, prefix string) string {
	path, _ := localPackage(dir, prefix, "")
	return path
}

// The offline cache (version empty) and the files beside the installer can both
// contain a stale image and a Data Bundle from a different release. Let the
// kept list choose across both formats. The caller still verifies the result.
func localPackage(dir, prefix, version string) (string, error) {
	entries, err := os.ReadDir(dir) // a literal directory, including names like "Downloads [DJ]"
	if err != nil {
		return "", err
	}
	type candidate struct {
		path     string
		image    bool
		modified time.Time
		revision int
	}
	var files []candidate
	base := prefix + "-" + version + "-EngineX-OS-"
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || (version != "" && !strings.HasPrefix(name, base)) {
			continue
		}
		// Both generations use the image naming scheme. Only Gen-2 takes a raw bundle.
		image := isGen2UpdateImgName(name, prefix)
		if !image {
			if !isGen2BundleName(name, prefix) || (version != "" && name != base+"Data-Bundle.tar.gz") {
				continue
			}
			if _, ok := bundleModel(name); !ok {
				continue
			}
		}
		c := candidate{path: filepath.Join(dir, name), image: image, revision: revisionOf(name)}
		if version == "" {
			c.modified = mtime(c.path) // stat each cached package once, never in the sort
		}
		files = append(files, c)
	}
	if len(files) == 0 {
		return "", nil
	}
	// When both are listed, keep preferring the image. Equal timestamps
	// (e.g. after unpacking) go by revision, then ReadDir's file-name order.
	sort.SliceStable(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if a.image != b.image {
			return a.image
		}
		if !a.modified.Equal(b.modified) {
			return a.modified.After(b.modified)
		}
		return a.revision > b.revision
	})
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.path
	}
	return ofKeptRelease(dir, paths), nil
}

var fileRevision = regexp.MustCompile(`-r([0-9]{2})-Update\.img$`)

// revisionOf is the number of the re-release a file name carries (...-JP07-r02-Update.img), 0 for a name without one.
func revisionOf(name string) int {
	if m := fileRevision.FindStringSubmatch(name); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// ofKeptRelease picks one of paths, all in dir: the first that the list of the release kept in dir names, because a
// folder can hold the files of several releases and only one list (discussion 554). Without such a file the first one is
// returned, and verifyCached says what is wrong with it.
func ofKeptRelease(dir string, paths []string) string {
	if sums, err := os.ReadFile(filepath.Join(dir, sumsFile)); err == nil {
		for _, p := range paths {
			if _, err := releasesig.LookupSHA256(sums, filepath.Base(p)); err == nil {
				return p
			}
		}
	}
	if len(paths) > 0 {
		return paths[0]
	}
	return ""
}

func ownVersionPackage(o *options, prefix string) (string, error) {
	if installerVersion == "dev" {
		return "", nil
	}
	exe, err := installerExecutable()
	if err != nil {
		return "", err
	}
	path, err := localPackage(filepath.Dir(exe), prefix, installerVersion)
	if err != nil || path == "" {
		return "", err
	}
	if o.release, err = verifyCached(path); err != nil {
		return "", err
	}
	if primeInstaller() && o.release != primeInstallerTag {
		return "", fmt.Errorf("本地安装包为 %s，请将 %s 安装器和对应的签名包放入同一独立目录 / local package and installer revisions differ; use a separate folder for each release", o.release, primeInstallerTag)
	}
	o.say("使用安装器同版本的本地文件 "+filepath.Base(path), "Using the local package matching this installer: "+filepath.Base(path))
	return path, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func mtime(p string) time.Time {
	st, err := os.Stat(p)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// ---- mode A: SSH ------------------------------------------------------------

var errInstallerHostKey = errors.New("SSH host key verification failed")

func (o *options) sshHostKeyCallback(ip string) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if key == nil {
			return fmt.Errorf("%w: server presented empty host key", errInstallerHostKey)
		}
		gotFP := ssh.FingerprintSHA256(key)
		want := strings.TrimSpace(o.SSHHostKey)
		if want != "" {
			if !strings.HasPrefix(want, "SHA256:") {
				rawHex := sha256.Sum256(key.Marshal())
				gotHex := hex.EncodeToString(rawHex[:])
				if subtle.ConstantTimeCompare([]byte(strings.ToLower(want)), []byte(gotHex)) == 1 {
					return nil
				}
			}
			if subtle.ConstantTimeCompare([]byte(want), []byte(gotFP)) != 1 {
				return fmt.Errorf("%w: host key mismatch for %s (got %s, want %s)", errInstallerHostKey, ip, gotFP, want)
			}
			return nil
		}
		o.sshHostKeyMu.Lock()
		defer o.sshHostKeyMu.Unlock()
		if o.sshHostKeys == nil {
			o.sshHostKeys = map[string]string{}
		}
		if prev, ok := o.sshHostKeys[ip]; ok {
			if subtle.ConstantTimeCompare([]byte(prev), []byte(gotFP)) != 1 {
				return fmt.Errorf("%w: host key changed mid-session for %s (was %s, now %s)", errInstallerHostKey, ip, prev, gotFP)
			}
			return nil
		}
		o.sshHostKeys[ip] = gotFP
		return nil
	}
}

func dialSSH(ctx context.Context, o *options, ip string) (*ssh.Client, error) {
	var auth []ssh.AuthMethod
	var signers []ssh.Signer
	keys := []string{o.Key}
	if o.Key == "" {
		home, _ := os.UserHomeDir()
		keys = []string{filepath.Join(home, ".ssh/id_ed25519"), filepath.Join(home, ".ssh/id_rsa"), filepath.Join(home, ".ssh/id_ecdsa")}
	}
	for _, k := range keys {
		pem, err := os.ReadFile(k)
		if err != nil {
			if o.Key != "" {
				return nil, err
			}
			continue
		}
		if s, err := ssh.ParsePrivateKey(pem); err == nil {
			signers = append(signers, s)
		} else if o.Key != "" {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
	}
	if len(signers) > 0 {
		auth = append(auth, ssh.PublicKeys(signers...))
	}
	passwords := []string{"denon"} // FreeMyPrime-unlocked decks
	if o.Password != "" {
		passwords = []string{o.Password, "denon"}
	}
	for _, p := range passwords {
		auth = append(auth, ssh.Password(p))
	}
	cfg := &ssh.ClientConfig{User: "root", Auth: auth, Timeout: 5 * time.Second,
		HostKeyCallback: o.sshHostKeyCallback(ip)}
	addr := net.JoinHostPort(ip, strconv.Itoa(o.SSHPort))
	conn, err := (&net.Dialer{Timeout: cfg.Timeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	// ssh.Dial's Timeout covers only the TCP connect: a deck that accepts and then says
	// nothing would hold the handshake for ever.
	conn.SetDeadline(time.Now().Add(4 * cfg.Timeout))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if !stop() || err != nil {
		conn.Close()
		if err == nil {
			err = ctx.Err()
		}
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	cl := ssh.NewClient(c, chans, reqs)
	go keepAlive(cl, sshKeepAlive)
	return cl, nil
}

// BH-G2-9: SSH work follows the context (Ctrl+C), a read-only command has a deadline, and a
// deck that stops answering is dropped. Vars for the tests.
var (
	sshKeepAlive   = 15 * time.Second
	sshReadTimeout = 30 * time.Second
)

// keepAlive closes the connection after three unanswered keepalives (deck powered off, cable
// pulled): a TCP connection to a dead peer would otherwise wait for ever.
func keepAlive(c *ssh.Client, every time.Duration) {
	for missed := 0; missed < 3; {
		time.Sleep(every)
		answered := make(chan error, 1)
		go func() { _, _, err := c.SendRequest("keepalive@openssh.com", true, nil); answered <- err }()
		select {
		case err := <-answered:
			if err != nil {
				return // closed
			}
			missed = 0
		case <-time.After(every):
			missed++
		}
	}
	c.Close()
}

func isAuthErr(err error) bool { return strings.Contains(err.Error(), "unable to authenticate") }

// sshRun runs cmd on the deck until it ends or ctx is done. Closing the connection is the only way
// to give up on a session that does not answer; a command already running on the deck may still
// finish there.
func sshRun(ctx context.Context, c *ssh.Client, cmd string, stdin io.Reader) (string, error) {
	type result struct {
		out []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		s, err := c.NewSession()
		if err != nil {
			done <- result{nil, err}
			return
		}
		defer s.Close()
		s.Stdin = stdin
		out, err := s.CombinedOutput(cmd) // not one Buffer for both pipes: their copiers race on it
		done <- result{out, err}
	}()
	select {
	case r := <-done:
		return string(r.out), r.err
	case <-ctx.Done():
		c.Close()
		<-done
		return "", fmt.Errorf("SSH 连接已中止，碟机上已开始的操作可能仍在进行 / SSH connection abandoned, anything already started on the deck may still be running: %w", ctx.Err())
	}
}

// sshRead runs a read-only command with a deadline.
func sshRead(ctx context.Context, c *ssh.Client, cmd string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, sshReadTimeout)
	defer cancel()
	return sshRun(ctx, c, cmd, nil)
}

// installCmd unpacks the streamed tarball in the deck's temp dir, runs install.sh, and marks gen2-unlocked (#215).
func installCmd(top string) string {
	return fmt.Sprintf(`set -e; cd "${TMPDIR:-/tmp}"; trap 'rm -rf %[1]s' EXIT; rm -rf %[1]s; tar -xzf -; sh %[1]s/install.sh; printf '1\n' > %[2]s/gen2-unlocked; rm -f %[2]s/gen2-locked`, top, customDirSh)
}

func parseCompatible(out string) (code string, m model, gen2, ok bool) {
	for _, c := range strings.Split(out, "\x00") {
		c = strings.ToLower(strings.TrimSpace(c))
		if strings.HasPrefix(c, "inmusic,") {
			if m, gen2, ok = lookupBoard(c); ok {
				return boardCode(c), m, gen2, true
			}
		}
	}
	return "", model{}, false, false
}

// A PRIME 4+ release carries one device image. Treat an incompatible or
// ambiguous selection as a hard stop, even if the user skips the GUI.
// Discovery is only a hint: the actual board is checked again separately.
func checkInstallerModel(m model) error {
	if primeInstaller() && m.Prefix != gen2Boards["jc11s"].Prefix {
		return fmt.Errorf("此安装器仅支持 PRIME 4+（JC11S），无法用于 %s / PRIME 4+ only; nothing flashed", m.Name)
	}
	return nil
}

func checkInstallerDecks(decks []deck) error {
	if !primeInstaller() {
		return nil
	}
	count := 0
	for _, d := range decks {
		if !d.Known && !d.FromEAAS {
			continue
		}
		if d.Known && !(d.FromEAAS && d.Board == "") {
			count++
		}
		for _, code := range []string{d.Board, d.UIBoard} {
			if code != "" && boardCode(code) != "jc11s" {
				return fmt.Errorf("发现非 PRIME 4+ 型号 %q，请仅连接一台 PRIME 4+ / connect only a PRIME 4+ (JC11S); nothing flashed", code)
			}
		}
	}
	if count > 1 {
		return errors.New("局域网中发现多台碟机，请仅连接一台 PRIME 4+ / multiple decks found; connect only one PRIME 4+")
	}
	return nil
}

func modeA(ctx context.Context, o *options, d deck) error {
	if err := checkInstallerDecks([]deck{d}); err != nil {
		return err
	}
	label := fmt.Sprintf("%s (%s)", d.Name, d.IP)
	// An EAAS beacon does not prove this is a deck. Even a matching HTTP response
	// must not upgrade this hint into permission to send SSH credentials (#164).
	if d.FromEAAS && d.Board == "" {
		if o.Uninstall || o.RestoreStock {
			return fmt.Errorf("%s: 收到未验证的 EAAS 广播，无法执行网络卸载 / received unverified EAAS beacon, cannot uninstall over SSH", label)
		}
		return modeAB(ctx, o, d)
	}
	cl, err := dialSSH(ctx, o, d.IP)
	if err != nil {
		// An identity failure is not an offline deck. Never continue into
		// the USB fallback after rejecting the selected host's key.
		if errors.Is(err, errInstallerHostKey) {
			return fmt.Errorf("%s: %w", label, err)
		}
		if o.RestoreStock {
			return stockRescue()
		}
		if o.Uninstall {
			return fmt.Errorf("%s: 卸载需通过 SSH 连接碟机，无法连接 SSH / --uninstall requires SSH access to the deck, cannot connect: %w", label, err)
		}
		if isAuthErr(err) {
			return fmt.Errorf("%s: SSH 登录失败 / SSH login failed; use --key or --password", label)
		}
		return modeAB(ctx, o, d)
	}
	defer cl.Close()
	out, err := sshRead(ctx, cl, compatCmd)
	if err != nil {
		return fmt.Errorf("%s: cannot read the board: %w", label, err)
	}
	code, m, gen2, ok := parseCompatible(out)
	if !ok {
		return fmt.Errorf("%s: 未知型号 / unknown board %q", label, strings.TrimSpace(out))
	}
	if err := checkInstallerModel(m); err != nil {
		return err
	}
	if (d.Board != "" && boardCode(d.Board) != code) || (d.UIBoard != "" && d.UIBoard != code) {
		return fmt.Errorf("%s: LAN model mismatch with device tree (%s); nothing flashed", label, code)
	}
	if o.RestoreStock && !gen2 {
		return prepareStockRestore(ctx, o, cl, d, code, m)
	}
	if o.Uninstall || o.RestoreStock {
		if !gen2 {
			return fmt.Errorf("%s (%s): 一代机请使用 U 盘刷回官方固件 / 1st-generation deck; copy the stock firmware *.img to a USB stick to revert to stock", label, m.Name)
		}
		if err := confirm(o, fmt.Sprintf("确认从 %s 卸载 EngineX OS 并恢复原厂系统？", label), fmt.Sprintf("Uninstall EngineX OS from %s and revert to stock firmware?", label)); err != nil {
			return err
		}
		// A deck whose bundle predates 5.3.0.3 never ran the #103 migration: its install is still
		// the real the legacy data directory, and there is no /data/enginex to run uninstall.sh from.
		uninstallCmd := `d=` + customDirSh + `; [ -f "$d/bundle/uninstall.sh" ] || d=$(dirname "$d")/` + migration.DataName + `; ` +
			`sh "$d/bundle/uninstall.sh" && (systemctl reboot || reboot || :)`
		if out, err := sshRun(ctx, cl, uninstallCmd, nil); err != nil {
			return fmt.Errorf("%s: uninstall failed: %w\n%s", label, err, out)
		}
		o.say("已从 /data 卸载 EngineX OS，碟机正在重启回到原厂系统",
			"EngineX OS removed from /data; the deck is rebooting to stock firmware")
		return nil
	}
	if !gen2 {
		path, err := gen1Image(ctx, o, m.Prefix)
		if err != nil {
			return err
		}
		if err := refuseOlder(ctx, o, cl, label); err != nil {
			return err
		}
		if err := confirm(o, "将更新一代机 "+m.Name+"，请确认已备份数据。", "Update "+m.Name+"; confirm you have backed up your data."); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		image, err := azimg.Open(ctx, f, st.Size(), azimg.Limits{})
		if err != nil {
			return err
		}
		if image.Format() != azimg.FormatAZ01 || !image.SupportsBoard(code) {
			return errors.New("AZ01 image does not support this deck; nothing installed")
		}
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		cmd := fmt.Sprintf("set -e; cat > /data/az01-update.img; echo '%x  /data/az01-update.img' | sha256sum -c -; /usr/sbin/az01-update --file /data/az01-update.img", h.Sum(nil))
		// Not cut off by Ctrl+C: closing the session could stop az01-update while it writes the
		// firmware. A deck that stops answering is still dropped (keepAlive).
		o.say("正在上传并写入固件，期间无法中断，请勿断电…", "Uploading and writing the firmware; this cannot be interrupted, do not power off the deck...")
		out, err := sshRun(context.WithoutCancel(ctx), cl, cmd, f)
		if err != nil {
			return fmt.Errorf("update failed: %w\n%s", err, out)
		}
		return nil
	}
	o.say(fmt.Sprintf("发现 %s，型号 %s (%s)，在线安装，保留所有音乐和曲库。", label, m.Name, code),
		"Found "+label+", "+m.Name+"; installing online, your music and library stay.")
	b, err := obtainBundle(ctx, o, m.Prefix)
	if err != nil {
		return err
	}
	if err := refuseOlder(ctx, o, cl, label); err != nil {
		return err
	}
	// Reject explicit older bundles before streaming their installer to the deck.
	installed, err := readInstalledRelease(ctx, cl, label)
	if err != nil {
		return err
	}
	if releasesig.NewerVersion(installed, releasesig.InstalledRelease(b.Version, []string{b.Tag})) {
		return fmt.Errorf("%s: downgrade is no longer supported; upgrade to the latest EngineX OS", label)
	}
	sayGen2Steps(o, filepath.Base(b.Path))
	if out, err := sshRun(ctx, cl, installCmd(b.Top), bytes.NewReader(b.TarGz)); err != nil {
		return fmt.Errorf("%s: install failed: %w\n%s", label, err, out)
	}
	got, err := sshRead(ctx, cl, "cat "+customDirSh+"/version.txt")
	if err != nil || strings.TrimSpace(got) != b.Version {
		return fmt.Errorf("%s: installed version reads back as %q, expected %s", label, strings.TrimSpace(got), b.Version)
	}
	if out, err := sshRun(ctx, cl, `sh `+customDirSh+`/bundle/boot-activate.sh`, nil); err != nil {
		return fmt.Errorf("%s: activation failed: %w\n%s", label, err, out)
	}
	o.say(fmt.Sprintf("完成：%s 已安装 EngineX OS %s，Engine 正在重启。", label, b.Version),
		fmt.Sprintf("Done: EngineX OS %s installed on %s; Engine is restarting.", b.Version, label))
	if marker, err := sshRead(ctx, cl, "cat "+customDirSh+"/gen2-unlocked"); err == nil && strings.TrimSpace(marker) == "1" {
		sayGen2Unlocked(o, b, m.Prefix)
	}
	return nil
}

// ---- mode B: fastboot -------------------------------------------------------

var (
	geteuid = os.Geteuid
	goos    = runtime.GOOS
)

func formatBytes(b int64) string {
	switch {
	case b >= 1024*1024*1024:
		return fmt.Sprintf("%.1f GB", float64(b)/(1024*1024*1024))
	case b >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(b)/(1024*1024))
	case b >= 1024:
		return fmt.Sprintf("%.1f KB", float64(b)/1024)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

// IsRockchipUSBLoader reports whether line describes a Rockchip USB loader device:
// 2207:350b (RK3588 RMZ2/JP24) or 2207:320a (RK3288).
func IsRockchipUSBLoader(line string) bool {
	lower := strings.ToLower(line)
	return strings.Contains(lower, "2207:350b") || strings.Contains(lower, "2207:320a")
}

// gen2USB is the USB id each 2nd-gen U-Boot DTB sets (inmusic,usb-vendor/-product); Engine keeps the
// same id in normal operation, where RattyDAVE's PRIME 4+ showed 15e4:d007 (#129).
// Mixstream Pro+ uses 15e4:103f (computer mode) and 15e4:303f (firmware update mode),
// both captured on NH08S in #164. NH10's id is 15e4:2059: the NH10 U-Boot DTB in the official
// MIXSTREAMPROGO-5.4.0 image sets inmusic,usb-product = 0x2059, as NH08S's sets 0x303f.
var gen2USB = map[string]string{
	"15e4:d007": "jc11s", "15e4:c00c": "jp11s", "15e4:d011": "jp20", "15e4:d012": "jp21",
	azPrime4G2ID: "jp24", // PRIME 4 G2 seen on a Mac (#311); the interface determines the mode.
	"15e4:103f":  "nh08s", "15e4:303f": "nh08s", "15e4:2059": "nh10",
}

// gen1USB is the usb_devices table of the official 5.3.0 1st-gen images, in their compatible order.
// Their fastboot has no "getvar product" ("Variable not implemented" on an SC5000), so modeB
// names the deck by this id; all boards of one image group get the same image anyway.
var gen1USB = map[string]string{
	"15e4:d006": "jp07", "15e4:d00a": "jp08", "15e4:d00c": "jp11", "15e4:d00d": "jp13", "15e4:d00e": "jp14",
	"15e4:d008": "jc11", "15e4:d00b": "jc16", "15e4:203f": "nh08",
}

var vidPID = regexp.MustCompile(`(?i)\b[0-9a-f]{4}:[0-9a-f]{4}\b`)

// usbDeck returns the board and host USB line of the first deck from ids on the bus.
// The first VID:PID on the line identifies the device, so product names cannot impersonate a deck.
func usbDeck(ctx context.Context, o *options, ids map[string]string) (board, line string) {
	for _, l := range strings.Split(o.ListUSB(ctx), "\n") {
		// The first VID:PID identifies the device; later IDs may be part of its name.
		if id := vidPID.FindString(l); id != "" {
			if b := ids[strings.ToLower(id)]; b != "" {
				return b, strings.TrimSpace(l)
			}
		}
	}
	return "", ""
}

// isDeckUSB reports whether a host USB line looks like a 2nd-gen deck in an update mode (#129):
// a Rockchip loader, Rockchip / Google fastboot ids, or inMusic / PRIME 4 / SC LIVE / Mixstream product names.
func isDeckUSB(line string) bool {
	lower := strings.ToLower(line)
	id := vidPID.FindString(lower)
	if id == "15e4:e008" || strings.HasSuffix(strings.TrimSpace(lower), " hub") {
		return false
	}
	return IsRockchipUSBLoader(lower) || gen1USB[id] != "" || gen2USB[id] != "" || id == "2207:0006" || id == "18d1:4ee0" ||
		strings.Contains(lower, "inmusic") || strings.Contains(lower, "prime 4") || strings.Contains(lower, "sc live") || strings.Contains(lower, "mixstream")
}

// diagnoseUSB distinguishes a connected deck from an available update protocol.
func diagnoseUSB(ctx context.Context, o *options) {
	var hits []string
	for _, line := range strings.Split(o.ListUSB(ctx), "\n") {
		if isDeckUSB(line) && !slices.Contains(hits, strings.TrimSpace(line)) {
			hits = append(hits, strings.TrimSpace(line))
		}
	}
	if len(hits) == 0 {
		return
	}
	dev := strings.Join(hits, "; ")
	if IsRockchipUSBLoader(dev) || strings.Contains(dev, "2207:0006") {
		o.hint("usb", "USB 恢复模式（"+dev+"）暂不支持写入，请重启并选择 Firmware Update Mode。",
			"Rockchip Loader/recovery mode ("+dev+") writes are disabled. Reboot and select Firmware Update Mode.")
		return
	}
	zh, en := "碟机已连接（"+dev+"），但更新协议尚不可用。请在碟机上选择 Firmware Update Mode，保持 USB 连接。",
		"The deck is connected ("+dev+") but the update protocol is not available. Select Firmware Update Mode on the deck and keep USB connected."
	if goos == "windows" {
		zh += "本工具会自动为支持的更新接口配置 Windows 内置 WinUSB 驱动，需要时请批准管理员授权。"
		en += " This tool automatically configures the in-box WinUSB driver for supported update interfaces; approve administrator access if requested."
	} else if goos == "linux" && geteuid() != 0 {
		zh += "若提示权限不足，请用 sudo 运行本工具。"
		en += " For a permission error, run this tool with sudo."
	}
	o.hint("usb", zh, en)
}

// firewallHint: decks announce themselves by UDP broadcast to port 51337 or 11224, which host firewalls
// (ufw, Windows Defender) drop by default (#129, #164).
func firewallHint(o *options) {
	var how string
	switch goos {
	case "windows":
		how = `netsh advfirewall firewall add rule name="EngineX StageLinQ" dir=in action=allow protocol=UDP localport=51337 && netsh advfirewall firewall add rule name="EngineX EAAS" dir=in action=allow protocol=UDP localport=11224`
	case "darwin":
		how = "System Settings → Network → Firewall: allow enginex-installer"
	default:
		how = "sudo ufw allow 51337/udp && sudo ufw allow 11224/udp   (firewalld: sudo firewall-cmd --add-port=51337/udp --add-port=11224/udp)"
	}
	o.say("局域网里没有碟机应答。如果电脑开着防火墙，请放行 UDP 51337（StageLinQ）与 11224（EAAS）后重试：\n  "+how+"\n  原厂未解锁的二代机（如 Mixstream Pro+、SC LIVE 系列）也可以直接进入 Firmware Update Mode 并用 USB 线连接后再运行本工具。",
		"No deck answered on the LAN. If this computer runs a firewall, allow UDP 51337 (StageLinQ) and 11224 (EAAS) and try again:\n  "+how+"\n  A stock 2nd-gen deck (e.g. Mixstream Pro+, SC LIVE) can also be booted into Firmware Update Mode and connected via USB before running this tool.")
}

// modeAB: a stock deck is on the LAN but has no SSH. Ask the user to put it in fastboot and wait.
func modeAB(ctx context.Context, o *options, d deck) error {
	if err := checkInstallerDecks([]deck{d}); err != nil {
		return err
	}
	name := d.Name
	if name == "" {
		name = "EngineX"
	}
	where := d.IP
	if where == "" {
		where = "USB"
	}
	label := fmt.Sprintf("%s (%s)", name, where)
	model := ""
	if m, _, ok := lookupBoard(d.Board); ok {
		model = " [" + m.Name + "]"
	}
	if o.RestoreStock {
		stockUSBGuide(o)
	} else if d.FromEAAS && d.Board == "" {
		o.say("收到来自 "+d.IP+" 的 EAAS 广播，尚不能确认设备型号。如果这是你的碟机，请在碟机上进入 Firmware Update Mode 并连接 USB；将通过 fastboot 确认型号。",
			"Received an unverified EAAS beacon from "+d.IP+"; its model is unknown. If this is your deck, enter Firmware Update Mode on the deck and connect USB; fastboot must identify the model.")
	} else {
		o.say(fmt.Sprintf("已自动发现你的碟机 %s%s，当前处于原厂未解锁状态。\n  请在碟机屏幕点击 Settings → About / Update → Firmware Update Mode (Reboot)，并用 USB 线连接电脑。程序正在自动等待 USB 连接…", label, model),
			fmt.Sprintf("Found your deck %s%s, still locked. On the deck tap Settings → About / Update → Firmware Update Mode (Reboot), then connect USB. Waiting for fastboot...", label, model))
	}
	deadline := time.Now().Add(o.WaitUSB)
	for {
		if found, err := tryUSBWithHint(ctx, o, d.Board, d.UIBoard); found {
			return err
		} else if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			o.hint("usb-open", "USB: "+err.Error(), "USB: "+err.Error())
		}
		diagnoseUSB(ctx, o)
		if time.Now().After(deadline) {
			return errors.New("等待 USB Fastboot 超时 / timed out waiting for fastboot")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// dataPartition accepts only positive sizes from this fastboot session.
func dataPartition(ctx context.Context, client *fastboot.Client) (string, int64, error) {
	for _, name := range []string{"data", "userdata"} {
		size, err := client.GetPartitionSize(ctx, name)
		if err == nil && size > 0 {
			return name, size, nil
		}
		if err != nil && !errors.Is(err, fastboot.ErrUnsupportedVar) {
			return "", 0, err
		}
	}
	return "", 0, errors.New("cannot verify a data partition size; nothing flashed")
}

// JC11S must use its stock data partition, never an unrelated userdata entry.
func jc11sDataPartition(ctx context.Context, client *fastboot.Client) (int64, error) {
	size, err := client.GetPartitionSize(ctx, "data")
	if err != nil || size <= 0 {
		return 0, errors.New("JC11S: cannot verify the stock data partition size; refusing userdata fallback, nothing flashed")
	}
	kind, err := client.GetPartitionType(ctx, "data")
	if err != nil || kind != "ext4" {
		return 0, errors.New("JC11S: expected partition-type:data: ext4; target not verified, nothing flashed")
	}
	return size, nil
}

// sshPublicKey is the .pub of --key, else of the first ~/.ssh/id_* that has one; "" when there is none.
func sshPublicKey(o *options) string {
	if o.Key != "" {
		if p := o.Key + ".pub"; fileExists(p) {
			return p
		}
		return ""
	}
	home, _ := os.UserHomeDir()
	for _, n := range []string{"id_ed25519", "id_rsa", "id_ecdsa"} {
		if p := filepath.Join(home, ".ssh", n+".pub"); fileExists(p) {
			return p
		}
	}
	return ""
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func confirmPrompt(o *options, destructive bool, titleZH, titleEN, zh, en string) error {
	if o.Yes {
		return nil
	}
	if o.OnPrompt != nil {
		ctx := o.runCtx
		if ctx == nil {
			ctx = context.Background()
		}
		ans, err := o.OnPrompt(ctx, promptRequest{Kind: "confirm", Destructive: destructive, TitleZH: titleZH, TitleEN: titleEN, BodyZH: zh, BodyEN: en})
		if err != nil {
			return err
		}
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans != "yes" && ans != "y" {
			return errors.New("已取消，没有刷写任何东西 / cancelled, nothing flashed")
		}
		return nil
	}
	o.say(zh+" 输入 yes 继续：", en+" Type yes to continue:")
	if s := strings.ToLower(readLine(o)); s != "yes" && s != "y" {
		return errors.New("已取消，没有刷写任何东西 / cancelled, nothing flashed")
	}
	return nil
}

func confirm(o *options, zh, en string) error {
	return confirmPrompt(o, false, "确认操作", "Confirm operation", zh, en)
}

// readLine reads one answer line through one shared reader, so a second question gets the next line.
func readLine(o *options) string {
	line, _ := readLineEOF(o)
	return line
}

func readLineEOF(o *options) (string, bool) {
	br, ok := o.In.(*bufio.Reader)
	if !ok {
		br = bufio.NewReader(o.In)
		o.In = br
	}
	line, err := br.ReadString('\n')
	trimmed := strings.TrimSpace(line)
	return trimmed, trimmed == "" && err != nil
}

var stockVersionRE = regexp.MustCompile(`\d+(?:\.\d+){1,3}`)

// stockBaseOK reports whether the version a stock deck shows is official Engine OS 5.4.0 or newer.
func stockBaseOK(answer string) bool {
	v := stockVersionRE.FindString(answer)
	return v != "" && !releasesig.NewerVersion("5.4.0", v)
}

// confirmStockBase (#311, #516): a 2nd-gen first install writes EngineX's data over official Engine OS 5.4.0 or newer,
// and a deck in update mode cannot report its version. A deck still on older stock firmware did not boot after the
// install, so a first install asks for the version Settings → About / Update shows and stops below 5.4.0.
// Blank lines (such as an accidental extra Enter after "yes") re-prompt instead of reporting the deck as older than 5.4.0.
func confirmStockBase(o *options) error {
	if o.Yes {
		return nil
	}
	stockZH := "首次安装前，碟机必须已在运行官方 Engine OS 5.4.0 或更新版本；更早的原厂系统（例如 5.3.0 或 5.0.x）写入 EngineX 后无法开机。请输入碟机正常开机时「设置 → 关于 / 更新」显示的版本号（例如 5.4.0）："
	stockEN := "Before a first install the deck must already run official Engine OS 5.4.0 or newer; on older stock firmware (for example 5.3.0 or 5.0.x) it does not boot once EngineX is written. Type the version Settings → About / Update shows on the running deck (for example 5.4.0):"
	if o.OnPrompt != nil {
		ctx := o.runCtx
		if ctx == nil {
			ctx = context.Background()
		}
		for tries := 0; tries < 3; tries++ {
			answer, err := o.OnPrompt(ctx, promptRequest{Kind: "stock_version", TitleZH: "检查原厂版本", TitleEN: "Check stock firmware", BodyZH: stockZH, BodyEN: stockEN, Placeholder: "5.4.0"})
			if err != nil {
				return err
			}
			answer = strings.TrimSpace(answer)
			if answer == "" {
				continue
			}
			if stockVersionRE.FindString(answer) == "" {
				continue
			}
			if !stockBaseOK(answer) {
				return errors.New("碟机原厂系统低于 5.4.0：请先用 Denon DJ 官方更新工具把碟机升级到 Engine OS 5.4.0 或更新版本，再运行本安装器；没有刷写任何东西 / the deck's stock firmware is older than 5.4.0; update it first; nothing flashed")
			}
			return nil
		}
		return errors.New("未输入版本号 / no version entered; nothing flashed")
	}
	o.say(stockZH, stockEN)
	var answer string
	for tries := 0; tries < 3; tries++ {
		var eof bool
		answer, eof = readLineEOF(o)
		if answer != "" || eof {
			break
		}
		if tries < 2 {
			o.say("未检测到输入：请直接输入版本号（例如 5.4.0）并按回车，不要留空：",
				"No version entered — type the version number (for example 5.4.0) and press Enter:")
		}
	}
	if answer == "" {
		return errors.New("未输入版本号：安装器无法从引导模式自动读取碟机版本，请手动输入「设置 → 关于 / 更新」显示的版本号（例如 5.4.0），或确认已在 5.4.0+ 后加 --yes 运行；没有刷写任何东西 / " +
			"no version entered: the installer cannot read the deck's version in update mode, so type the version Settings → About / Update shows (for example 5.4.0), or run with --yes if already on 5.4.0+; nothing flashed")
	}
	if stockVersionRE.FindString(answer) == "" {
		return fmt.Errorf("无法识别版本号 %q：请输入类似 5.4.0 的版本号；没有刷写任何东西 / "+
			"version %q was not recognised: type a version like 5.4.0; nothing flashed", answer, answer)
	}
	if !stockBaseOK(answer) {
		return errors.New("碟机原厂系统低于 5.4.0：请先用 Denon DJ 官方更新工具把碟机升级到 Engine OS 5.4.0 或更新版本，再运行本安装器；没有刷写任何东西 / " +
			"the deck's stock firmware is older than 5.4.0: update it to official Engine OS 5.4.0 or newer with Denon DJ's updater first, then run this installer again; nothing flashed")
	}
	return nil
}

func confirmFreshData(o *options, partition string) error {
	return confirmPrompt(o, true, "确认清空内置存储", "Confirm internal storage erase", "即将刷写全新的 "+partition+" 分区：碟机内置存储上的所有音乐、曲库和设置将被清空（外接 U 盘/SD 卡不受影响）。引导程序无法读取备份，本工具无法先备份；如需保留数据，请取消并在碟机正常开机时备份。解锁后后续升级请使用 OTA，保留数据。", "This flashes a brand-new "+partition+" partition: ALL music, library and settings on the deck's internal storage are erased (USB drives and SD cards are not). The bootloader cannot read a backup; this tool cannot back up first. Cancel and back up from the running deck if you need to keep them. After unlocking, use OTA for later updates to keep your data.")
}

func modeB(ctx context.Context, o *options, session *updateSession) error {
	board := session.board
	m, gen2, ok := lookupBoard(board)
	switch {
	case !ok:
		return fmt.Errorf("未知型号 %q，不刷写 / unknown board, nothing flashed", board)
	}
	if err := checkInstallerModel(m); err != nil {
		return err
	}
	o.say("USB Fastboot 识别到 "+m.Name+" ("+board+")", "Fastboot found "+m.Name)
	if !gen2 {
		return modeBGen1(ctx, o, session, m)
	}
	if o.RestoreStock {
		return errors.New("2nd-gen stock restore uses LAN/SSH --uninstall; nothing flashed")
	}
	b, err := obtainBundle(ctx, o, m.Prefix)
	if err != nil {
		return err
	}
	part, size := "data", int64(0)
	if boardCode(board) == "jc11s" {
		size, err = jc11sDataPartition(ctx, session.fb)
		if err != nil {
			return err
		}
	} else {
		part, size, err = dataPartition(ctx, session.fb)
		if err != nil {
			return err
		}
	}
	maxDown, err := session.fb.GetMaxDownloadSize(ctx)
	if err != nil {
		return err
	}
	img, fresh, err := buildImage(ctx, o, b, size, "userdata-enginex.img", "az01-data")
	if err != nil {
		return err
	}
	defer os.RemoveAll(filepath.Dir(img))
	if fresh {
		if err = confirmFreshData(o, part); err == nil {
			err = confirmStockBase(o)
		}
	} else {
		err = confirm(o, "即将把 "+img+" 刷入 "+part+" 分区，必须是这台碟机的 data 备份。", "This flashes "+img+" to "+part+"; it must be a backup of this deck's data.")
	}
	if err != nil {
		return err
	}
	sayGen2Steps(o, filepath.Base(b.Path))
	var sizeStr string
	if fi, err := os.Stat(img); err == nil && fi.Size() > 0 {
		sizeStr = " (" + formatBytes(fi.Size()) + ")"
	}
	o.say(fmt.Sprintf("正在向碟机写入 %s 分区%s，通过 USB 传输可能需要几分钟，请勿断开连接或关闭电源…", part, sizeStr),
		fmt.Sprintf("Flashing %s partition%s over USB; this may take several minutes. Do not disconnect USB or power off the deck...", part, sizeStr))
	if err := flashFile(ctx, o, session, part, img, maxDown); err != nil {
		return fmt.Errorf("fastboot flash %s: %w", part, err)
	}
	o.say("正在重启碟机…", "Rebooting deck...")
	if err := session.fb.Reboot(ctx); err != nil {
		return fmt.Errorf("fastboot reboot: %w", err)
	}
	if boardCode(board) == "jc11s" {
		imgPattern := fmt.Sprintf("%s-%s-EngineX-OS-*-Update.img", m.Prefix, b.Version)
		o.say(
			fmt.Sprintf("USB 写入完成（已写入 gen2-unlocked 解锁标记）；重启后的激活尚未验证。请在 Settings → About 确认显示 EngineX OS 并检查 EngineX 页面：激活成功后，今后升级无需电脑，可直接通过 U 盘或 Settings -> About / Update 刷入 %s。若仍为原厂 Engine OS，请保留日志并报告 #169；不要重复清空 data 或恢复出厂。", imgPattern),
			fmt.Sprintf("USB write complete; activation after reboot is not verified. Confirm EngineX OS in Settings → About and open the EngineX page: once active, future updates can flash %s directly from a USB drive or on-deck Settings -> About / Update without a computer. If it still shows stock Engine OS, keep this log and report #169; do not repeatedly erase data or factory-reset.", imgPattern),
		)
		return nil
	}
	o.say(fmt.Sprintf("完成：EngineX OS %s 已刷入 %s，碟机正在重启，首次启动后自动激活。", b.Version, m.Name),
		fmt.Sprintf("Done: EngineX OS %s flashed to %s; the deck reboots and activates itself.", b.Version, m.Name))
	sayGen2Unlocked(o, b, m.Prefix)
	return nil
}

func sayGen2Steps(o *options, filename string) {
	o.say("[1/2] 正在一键解锁二代机 .img 升级链路（gen2-unlocked + 更新器预加载）…",
		"[1/2] Unlocking 2nd-generation .img update chain (gen2-unlocked + updater preload)...")
	o.say("[2/2] 正在刷入 "+filename+"…",
		"[2/2] Flashing "+filename+"...")
}

// sayGen2Unlocked tells the user that the 2nd-generation deck is unlocked and flashed (#119, #215).
func sayGen2Unlocked(o *options, b *bundleInfo, prefix string) {
	imgPattern := fmt.Sprintf("%s-%s-EngineX-OS-*-Update.img", prefix, b.Version)
	o.say(
		fmt.Sprintf("碟机已完成一键解锁与刷入：今后升级无需电脑，可直接把 %s 拷入 U 盘插上碟机升级，或在碟机屏幕点击 Settings -> About / Update 在线更新；恢复出厂设置不会丢失 EngineX OS。", imgPattern),
		fmt.Sprintf("Deck is unlocked and flashed: future updates can flash %s directly from a USB drive or on-deck Settings -> About / Update without a computer, and Factory Reset keeps EngineX OS.", imgPattern),
	)
}

func modeBGen1(ctx context.Context, o *options, session *updateSession, m model) error {
	path, err := gen1Image(ctx, o, m.Prefix)
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return err
	}
	image, err := azimg.Open(ctx, file, st.Size(), azimg.Limits{})
	if err != nil {
		return err
	}
	if image.Format() != azimg.FormatAZ01 || !image.SupportsBoard(session.board) {
		return errors.New("AZ01 image does not support this deck; nothing flashed")
	}
	tmp, err := os.MkdirTemp(o.WorkDir, ".enginex-rootfs-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	rootfs := filepath.Join(tmp, "rootfs.ext2")
	out, err := os.OpenFile(rootfs, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = image.ExtractRootfs(ctx, out)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if o.RestoreStock {
		firmware := stockFirmware[m.Prefix]
		digest := sha256.New()
		if _, err := io.Copy(digest, io.NewSectionReader(file, 0, st.Size())); err != nil {
			return err
		}
		if hex.EncodeToString(digest.Sum(nil)) != firmware.SHA256 {
			return errors.New("official image changed during validation; nothing flashed")
		}
	}
	maxDown, err := session.fb.GetMaxDownloadSize(ctx)
	if err != nil {
		return err
	}
	zh, en := "将解锁并刷写 "+m.Name+" 的 rootfs，可能损坏设备或数据，请先备份。", "Unlock and flash "+m.Name+" rootfs; device or data could be damaged. Back up first."
	if o.RestoreStock {
		zh, en = "将把 "+m.Name+" 恢复为官方 Engine OS 5.4.0，移除 EngineX。确认已备份，并保持 USB 和电源连接。", "Restore official Engine OS 5.4.0 on "+m.Name+" and remove EngineX. Confirm your backup; keep USB and power connected."
	}
	if err := confirm(o, zh, en); err != nil {
		return err
	}
	o.say("正在解锁碟机…", "Unlocking deck...")
	if err := session.fb.UnlockGen1(ctx); err != nil {
		return fmt.Errorf("fastboot oem unlock: %w", err)
	}
	var sizeStr string
	if fi, err := os.Stat(rootfs); err == nil && fi.Size() > 0 {
		sizeStr = " (" + formatBytes(fi.Size()) + ")"
	}
	o.say(fmt.Sprintf("正在向碟机写入 rootfs 分区%s，通过 USB 传输可能需要几分钟，请勿断开连接或关闭电源…", sizeStr),
		fmt.Sprintf("Flashing rootfs partition%s over USB; this may take several minutes. Do not disconnect USB or power off the deck...", sizeStr))
	if err := flashFile(ctx, o, session, "rootfs", rootfs, maxDown); err != nil {
		return fmt.Errorf("fastboot flash rootfs: %w", err)
	}
	o.say("正在重启碟机…", "Rebooting deck...")
	if err := session.fb.Reboot(ctx); err != nil {
		return fmt.Errorf("fastboot reboot: %w", err)
	}
	return nil
}

// ---- mode C: Firmware Update Mode without fastboot -------------------------

const (
	azID         = "1cc5:2027"
	azPrime4G2ID = "15e4:d014"
	// 96 MiB is the minimum fresh transfer image.  The actual size is raised from
	// the verified bundle when a future payload needs it; a 64 MiB image has only
	// about 14,287 free 4 KiB blocks before injection and is unsafe for r5.
	azDataSize = 96 << 20
)

// azNames match the USB product string when nothing else names the deck; most specific first.
var azNames = []struct{ name, board string }{
	{"system one", "rmz2"}, {"prime 4 g2", "jp24"}, {"prime 4+", "jc11s"}, {"prime 4 plus", "jc11s"},
	{"sc live 4", "jp21"}, {"sc live 2", "jp20"}, {"prime go+", "jp11s"}, {"mixstream pro+", "nh08s"}, {"mixstream pro go", "nh10"},
}

// azModel: the board seen on the LAN (if an AZ04 deck without fastboot), else the --bundle file name, else the USB product name.
func azModel(o *options, board, line string) (model, bool) {
	m, err := azResolve(o, board, line)
	return m, err == nil
}

// errAZUnknown: nothing names the deck in Firmware Update Mode.
var errAZUnknown = errors.New("unknown AZ update model")

// azResolve picks the model to flash in mode C. What the hardware reports (the AZ04 board seen on
// the LAN, the USB product string) wins; a --bundle/--image filename only fills a missing identity
// and must agree with every identity the hardware gives (BH-G2-2): the header check in obtainBundle
// compares against this model, so a wrong pick here would let a wrong package through.
func azResolve(o *options, board, line string) (model, error) {
	type id struct {
		m    model
		from string
	}
	var ids []id
	lanGen2 := false
	if lm, gen2, ok := lookupBoard(board); ok && gen2 {
		lanGen2 = true
		ids = append(ids, id{lm, "LAN"})
	}
	l := strings.ToLower(line)
	if vidPID.FindString(l) == azPrime4G2ID {
		ids = append(ids, id{gen2Boards["jp24"], "USB ID"})
	}
	for _, n := range azNames {
		if strings.Contains(l, n.name) {
			ids = append(ids, id{gen2Boards[n.board], "USB"})
			break
		}
	}
	if o.Bundle != "" {
		if bm, ok := bundleModel(o.Bundle); ok {
			ids = append(ids, id{bm, filepath.Base(o.Bundle)})
		}
	}
	for _, x := range ids[min(1, len(ids)):] {
		if x.m.Prefix != ids[0].m.Prefix {
			return model{}, fmt.Errorf("型号不一致：%s 是 %s，%s 却是 %s；没有刷写任何东西 / "+
				"model mismatch: %s says %s but %s says %s; nothing flashed",
				ids[0].from, ids[0].m.Name, x.from, x.m.Name, ids[0].from, ids[0].m.Name, x.from, x.m.Name)
		}
	}
	// Only AZ04 decks without fastboot (rmz2 SYSTEM ONE, jp24 PRIME 4 G2) use USB write-part.
	// A fastboot deck (e.g. nh08s, jp21) discovered on the LAN must never be passed to modeAZ (#164).
	if b := boardCode(board); lanGen2 && (b == "rmz2" || b == "jp24") {
		return ids[0].m, nil
	}
	// A fastboot deck's LAN board alone does not pick mode C (#164); next to a USB name or a bundle it only has to agree.
	if len(ids) > 0 && !(lanGen2 && len(ids) == 1) {
		return ids[0].m, nil
	}
	// Last resort: exactly one 2nd-gen model's *-Update.img or Data-Bundle.tar.gz already in the work directory.
	if o.Bundle == "" && board == "" {
		var matched model
		seen := map[string]bool{}
		entries, _ := os.ReadDir(o.WorkDir)
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			n := e.Name()
			if m, ok := bundleModel(n); ok && (isGen2UpdateImgName(n, m.Prefix) || isGen2BundleName(n, m.Prefix)) {
				matched = m
				seen[m.Prefix] = true
			}
		}
		if len(seen) == 1 {
			return matched, nil
		}
	}
	return model{}, errAZUnknown
}

func bundleModel(path string) (model, bool) {
	base := filepath.Base(path)
	for _, m := range gen2Boards {
		if strings.HasPrefix(base, m.Prefix+"-") {
			return m, true
		}
	}
	return model{}, false
}

func modeAZ(ctx context.Context, o *options, session *updateSession, board, line string) error {
	m, err := azResolve(o, board, line)
	if err != nil && !errors.Is(err, errAZUnknown) {
		return err
	}
	if err != nil {
		return fmt.Errorf("碟机处于 Firmware Update Mode（%s），但认不出型号：请用 --image 或 --bundle 指定该机型的 *-Update.img，没有刷写任何东西 / "+
			"the deck is in Firmware Update Mode (%s) but its model is unknown: pass --image or --bundle <MODEL>-<VERSION>-EngineX-OS-*-Update.img; nothing flashed", line, line)
	}
	if err := checkInstallerModel(m); err != nil {
		return err
	}
	tag := vidPID.FindString(line)
	o.say("USB Firmware Update Mode（"+tag+"）识别到 "+m.Name, "Firmware Update Mode ("+tag+") found "+m.Name)
	if o.Backup != "" {
		return errors.New("Firmware Update Mode uses a fresh data image; --userdata-backup is only supported by fastboot Mode B, nothing flashed")
	}
	b, err := obtainBundle(ctx, o, m.Prefix)
	if err != nil {
		return err
	}
	imageSize, err := azDataImageSize(ctx, b)
	if err != nil {
		return fmt.Errorf("size the fresh data image: %w", err)
	}
	if imageSize > az04DataPartitionBytes {
		return fmt.Errorf("fresh data image needs %d bytes, above the verified AZ04 data partition of %d bytes; nothing flashed", imageSize, az04DataPartitionBytes)
	}
	// Mode C is a destructive transfer of a fresh /data image.  A supplied
	// userdata backup belongs to fastboot Mode B; accepting it here recreated
	// the old 64 MiB/one-block-short failure when that backup was reused.
	img, _, err := buildImage(ctx, o, b, imageSize, "data-enginex.img", "data")
	if err != nil {
		return err
	}
	defer os.RemoveAll(filepath.Dir(img))
	if err = confirmFreshData(o, "data"); err == nil {
		err = confirmStockBase(o)
	}
	if err != nil {
		return err
	}
	sayGen2Steps(o, filepath.Base(b.Path))
	o.say("正在通过 USB 写入 data 分区，请勿断开连接或关闭电源…", "Writing the data partition over USB. Do not disconnect USB or power off the deck...")
	if err := usbFlash(ctx, o, session, img); err != nil {
		return fmt.Errorf("USB %s write-part: %w", tag, err)
	}
	// AZ update has no reboot command over USB.
	o.say(fmt.Sprintf("完成：EngineX OS %s 已写入 %s。请按电源键关机再开机（或拔插电源），开机后自动激活。", b.Version, m.Name),
		fmt.Sprintf("Done: EngineX OS %s written to %s. Press the power button to turn it off and on again (or replug power); it activates on boot.", b.Version, m.Name))
	sayGen2Unlocked(o, b, m.Prefix)
	return nil
}

// ---- main -------------------------------------------------------------------

func run(ctx context.Context, o *options) error {
	ignoreSIGPIPE()
	o.defaults()
	mode, err := normalizeMirrorMode(o.Mirror)
	if err != nil {
		return err
	}
	o.Mirror = mode
	o.runCtx = ctx
	defer func() { o.runCtx = nil }()
	if o.Detect {
		return detectOnly(ctx, o)
	}
	if o.SetupBackend {
		return setupBackend(ctx, o)
	}
	if o.RestoreStock && primeInstaller() {
		if o.Bundle != "" {
			return errors.New("PRIME 4+ 恢复仅使用局域网，不接受镜像 / PRIME 4+ restore uses LAN only, without an image")
		}
		o.say("恢复原厂：只连接一台已启动 EngineX 的 PRIME 4+，与电脑使用同一局域网。", "Restore stock: connect just one PRIME 4+ running EngineX on this LAN.")
	} else if o.RestoreStock {
		o.say("恢复官方固件：请先让 EngineX 正常启动，并连接到电脑所在的网络。一代机会先清理共享 QML 缓存并关机，二代机使用网络卸载。", "Restore official firmware: first boot EngineX on the same LAN as this computer. First-gen decks clear their shared QML cache and power off; second-gen decks use LAN uninstall.")
	} else {
		o.guide()
	}
	var usbErr error
	if !o.Uninstall && !o.RestoreStock {
		var found bool
		found, usbErr = tryUSB(ctx, o, "")
		if found {
			return usbErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	o.say("正在局域网中寻找碟机…", "Looking for decks on the LAN...")
	var errs []error
	n := 0
	var eaas []deck
	devices := discover(ctx, o)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, d := range devices {
		if d.UIBoard != "" && d.Board != "" && d.Board != d.UIBoard {
			return fmt.Errorf("conflicting LAN models for %s: StageLinQ %s, console %s; nothing flashed", d.IP, d.Board, d.UIBoard)
		}
	}
	if err := checkInstallerDecks(devices); err != nil {
		return err
	}
	if o.RestoreStock {
		var candidates []deck
		for _, d := range devices {
			if d.Known && !(d.FromEAAS && d.Board == "") {
				candidates = append(candidates, d)
			}
		}
		if len(candidates) == 0 {
			firewallHint(o)
			return stockRescue()
		}
		if len(candidates) != 1 {
			return errors.New("multiple decks found on the LAN; connect only the deck to restore")
		}
		return modeA(ctx, o, candidates[0])
	}
	for _, d := range devices {
		if d.FromEAAS && d.Board == "" {
			eaas = append(eaas, d)
			continue
		}
		if !d.Known && !d.FromEAAS {
			o.say("跳过非碟机的 StageLinQ 设备 "+d.Name+" ("+d.IP+")", "Skipping StageLinQ device "+d.Name+" ("+d.IP+")")
			continue
		}
		n++
		if err := modeA(ctx, o, d); err != nil {
			errs = append(errs, err)
		}
	}
	if n == 0 {
		if o.Uninstall {
			return errors.New("局域网中未发现可卸载的碟机：--uninstall 需碟机开机、接入同一网络并开启 SSH / no deck found on the LAN to uninstall: --uninstall requires the deck to be powered on, on the same network, with SSH accessible")
		}
		if board, line := usbDeck(ctx, o, gen2USB); board != "" { // a stock 2nd-gen deck on USB, in any mode: wait for it to reboot into fastboot
			return modeAB(ctx, o, deck{Name: line, Board: board, Known: true})
		}
		// Every unverified candidate shares the same host USB bus. Wait once,
		// rather than giving each unauthenticated IP its own full USB timeout.
		if len(eaas) > 0 {
			return modeAB(ctx, o, eaas[0])
		}
		if usbErr != nil {
			return fmt.Errorf("native USB: %w", usbErr)
		}
		diagnoseUSB(ctx, o)
		firewallHint(o)
		o.guide()
		return errors.New("没有发现碟机：请开机并接入同一局域网，或把碟机进入 Firmware Update Mode 后用 USB 连接 / no deck found: power it on in this LAN, or boot it into Firmware Update Mode and connect USB")
	}
	return errors.Join(errs...)
}

// detectOnly never claims an interface, installs drivers, dials SSH or selects a package.
func detectOnly(ctx context.Context, o *options) error {
	devices, usbErr := o.enumerateUSB(ctx)
	writeDetection(o.Out, devices, discover(ctx, o))
	return errors.Join(usbErr, ctx.Err())
}

// Format the snapshot already collected for either the CLI or the GUI.
func writeDetection(out io.Writer, devices []usb.DeviceInfo, decks []deck) {
	fmt.Fprintf(out, "EngineX %s %s/%s: detection only, no installation\n", guiVersion(), goos, runtime.GOARCH)
	for _, info := range devices {
		id := fmt.Sprintf("%04x:%04x", info.VID, info.PID)
		if id == "15e4:e008" {
			fmt.Fprintln(out, "USB 15e4:e008 PRIME 4+ hub (ignored)")
			continue
		}
		board := gen2USB[id]
		if board == "" {
			board = gen1USB[id]
		}
		m, _, known := lookupBoard(board)
		if !known && id != azID && id != "18d1:4ee0" && !strings.HasPrefix(id, "2207:") {
			continue
		}
		fmt.Fprintf(out, "USB %s %s: %d interface(s), %d update/recovery candidate(s)\n", id, m.Name, len(info.Interfaces), len(updateCandidates([]usb.DeviceInfo{info})))
		for _, it := range uniqueInterfaces(info.Interfaces) {
			fmt.Fprintf(out, "  interface %d alt %d class %02x/%02x/%02x\n", it.Number, it.Alternate, it.Class, it.Subclass, it.Protocol)
		}
	}
	candidates := updateCandidates(devices)
	if len(candidates) > 1 {
		fmt.Fprintln(out, ambiguousUSB(candidates))
	}
	if len(candidates) == 0 {
		fmt.Fprintln(out, "No supported USB update interface. Select Firmware Update Mode on the deck.")
	}
	if len(decks) == 0 {
		fmt.Fprintln(out, "No LAN announcements or EngineX consoles found.")
	}
	for _, d := range decks {
		code := d.Board
		if code == "" {
			code = d.UIBoard
		}
		label := "model unknown"
		if m, _, ok := lookupBoard(code); ok {
			label = m.Name
		}
		if d.Board != "" && d.UIBoard != "" && d.Board != d.UIBoard {
			label = "model conflict"
		}
		fmt.Fprintf(out, "LAN %s: %s (StageLinQ=%q console=%q EAAS=%t; unverified)\n", d.IP, label, d.Board, d.UIBoard, d.FromEAAS)
	}
}

func registerFlags(fs *flag.FlagSet, o *options) {
	fs.StringVar(&o.Bundle, "bundle", "", "*-Update.img or Data-Bundle.tar.gz to install (use a signed matching-version package beside this installer when present; otherwise default: latest release; a package in the folder is reused only when its SHA-256 matches)")
	fs.StringVar(&o.Bundle, "image", "", "alias for -bundle: *-Update.img to install")
	fs.StringVar(&o.Backup, "userdata-backup", "", "mode B: a backup image of the deck's data partition to inject into (keeps the user's files; if omitted, a fresh partition is created)")
	fs.StringVar(&o.Key, "key", "", "mode A: SSH private key (default ~/.ssh/id_*; password denon is also tried)")
	fs.StringVar(&o.Password, "password", "", "mode A: SSH password for root")
	fs.StringVar(&o.SSHHostKey, "ssh-host-key", "", "mode A: optional expected SSH host key SHA-256 fingerprint (default: session TOFU)")
	fs.StringVar(&o.Repo, "repo", defaultGitHubRepo, "GitHub repository to download from")
	fs.StringVar(&o.Mirror, "mirror", defaultMirrorMode, "GitHub download mirror mode: auto (China IP GH-Proxy acceleration + fallback), gh-proxy, or off")
	fs.BoolVar(&o.Yes, "yes", false, "do not ask before flashing")
	fs.BoolVar(&o.RestoreStock, "restore-stock", false, "restore official Engine OS 5.4.0 on a 1st-gen deck; uninstall over LAN on 2nd-gen decks")
	fs.BoolVar(&o.Detect, "detect", false, "list USB and LAN model evidence without opening USB, logging in or installing")
	fs.BoolVar(&o.SetupBackend, "setup-backend", false, "set the backend address on a running deck (asks for its console code; no firmware write)")
	fs.BoolVar(&o.GUI, "gui", false, "open the interactive desktop GUI")
	fs.BoolVar(&o.CLI, "cli", false, "run in terminal mode without opening the GUI")
	fs.StringVar(&o.GUIAddr, "gui-addr", "127.0.0.1:0", "loopback address for the GUI server")
	fs.BoolVar(&o.NoOpen, "no-open", false, "start the GUI server without opening a browser window")
	fs.BoolVar(&o.Uninstall, "uninstall", false, "remove the EngineX data bundle from a 2nd-generation deck over SSH and return to stock")
}

func shouldStartGUI(o *options, nflag, narg int) bool {
	if o.CLI {
		return false
	}
	if o.GUI {
		return true
	}
	st, err := os.Stdin.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0 && nflag == 0 && narg == 0 && os.Getenv("ENGINEX_CLI") != "1"
}

func main() {
	o := &options{}
	registerFlags(flag.CommandLine, o)
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	gui := shouldStartGUI(o, flag.NFlag(), flag.NArg())
	var err error
	if gui {
		err = runGUI(ctx, o)
	} else {
		err = run(ctx, o)
	}
	if err == nil && !gui && !o.Detect && !o.SetupBackend && !o.Uninstall && !o.RestoreStock {
		o.say("开机后可运行 --setup-backend 设置后端地址。", "After the deck boots, run --setup-backend to configure its backend address.")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误 / Error:", err)
	}
	if !gui {
		if st, e := os.Stdin.Stat(); e == nil && st.Mode()&os.ModeCharDevice != 0 && !o.Yes && os.Getenv("ENGINEX_LAUNCHER") != "1" { // double-clicked: keep the window
			fmt.Print("\n按回车退出 / Press Enter to exit")
			bufio.NewReader(os.Stdin).ReadString('\n')
		}
	}
	if err != nil {
		os.Exit(1)
	}
}
