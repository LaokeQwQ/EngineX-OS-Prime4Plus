package prolink

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// ExportConfig selects one mounted Rekordbox USB. Empty Root selects the first
// mounted export under /media. Address overrides allow isolated loopback tests.
type ExportConfig struct {
	Root                                                         string
	IP                                                           net.IP
	MAC                                                          net.HardwareAddr
	DBAddr, PortmapAddr, DiscoveryAddr, StatusAddr, AnnounceAddr string
	ProbeDuration                                                time.Duration
	// SecurityMode selects the wire security mode. The empty value is the
	// supported legacy plaintext path. Secure Pro DJ Link is intentionally not
	// implemented until an authorized integration supplies its protocol and
	// authentication mechanism.
	SecurityMode string
	// Observe receives valid status packets captured on the shared status port.
	Observe    func(Device)
	MediaCache *MediaCache // optional incoming status enrichment; allocated only while ON
	// BeatAddr also feeds Observe with CDJ-3000 absolute position packets (0x0b,
	// every 30 ms) for #49 shadow decks; default 0.0.0.0:50001 (see beatAddress).
	BeatAddr string
	// Peers lists Pro DJ Link devices seen on the LAN; the export binds to the
	// interface that reaches them (see exportIdentity).
	Peers func() []net.IP
	// AllowLinkOnly lets the exporter join Pro DJ Link (UDP 50000-50002
	// keepalives, status, beat, and tempo master) even when Root is empty
	// and no local Rekordbox/Engine drive is mounted yet, advertising no
	// local media until Rebind upgrades on drive arrival.
	AllowLinkOnly bool
	// Name is what a player shows for this unit, "" for exportName: up to 19 letters, beginning with "EngineX", by which other
	// units of ours know it.
	Name string
	// Streams are the unit's streaming songs, offered as the SD slot of our player beside whatever drive is in. With it the
	// export of a drive holds the drive's songs only; nil: the downloads are a folder of the drive's export, as they were.
	Streams Streams
}

type ExportStatus struct {
	Enabled          bool   `json:"enabled"`
	SecurityMode     string `json:"securityMode,omitempty"`
	SecurePeer       string `json:"securePeer,omitempty"` // a player on the link whose firmware encrypts: "CDJ-3000 3.64"
	Number           byte   `json:"number"`
	Players          string `json:"players,omitempty"` // one per deck of this unit: "1,3"
	Root             string `json:"root,omitempty"`
	DBAddress        string `json:"dbAddress,omitempty"`
	PortmapPort      int    `json:"portmapPort,omitempty"`
	DiscoveryAddress string `json:"discoveryAddress,omitempty"`
	StatusAddress    string `json:"statusAddress,omitempty"`
}

const (
	// ProlinkSecurityLegacy is the only wire mode implemented by this package.
	ProlinkSecurityLegacy = "legacy-unencrypted"
	// ProlinkSecuritySecure names the vendor-secure mode without claiming to
	// implement it; selecting it must fail closed in startExport.
	ProlinkSecuritySecure = "secure"
)

// encryptsLink reports whether a player with this firmware has AlphaTheta's encrypted Pro DJ Link (CDJ-3000 3.64, CDJ-3000X 1.83 and
// later). It asks its DJ about an "Unencrypted connection" when it meets one that has not.
func encryptsLink(name, firmware string) bool {
	switch name = strings.ToUpper(name); {
	case strings.HasPrefix(name, "CDJ-3000X"):
		return firmware >= "1.83"
	case strings.HasPrefix(name, "CDJ-3000"):
		return firmware >= "3.64"
	}
	return false
}

// securePeerLocked names the lowest player on the link whose firmware encrypts, "" when there is none.
func (r *exportRun) securePeerLocked() string {
	number, who := byte(0), ""
	for _, p := range r.peers {
		if encryptsLink(p.name, p.firmware) && (who == "" || p.number < number) {
			number, who = p.number, p.name+" "+p.firmware
		}
	}
	return who
}

// Exporter is inert until SetEnabled(true): constructing it, asking its status,
// or disabling it binds no sockets and starts no goroutines or timers.
type Exporter struct {
	mu sync.Mutex
	// heardAt is when a player that is no EngineX unit last announced itself, in ms (HasPlayers).
	heardAt atomic.Int64
	cfg     ExportConfig
	run     *exportRun
	deck    ExportDeck
	decks   []ExportDeck
}

// ExportDeck is what the status packets say about the decks this player plays
// (#49): playing, tempo, and whether one of them is tempo master. Without it
// the export looks like an idle player.
type ExportDeck struct {
	// Number is the EngineX deck (1-4) a player of ours stands for (SetDeck's decks).
	Number byte
	// Track, when not 0, is a rekordbox track id loaded from player Source's Slot
	// (a computer's collection: 4) of Type (1, rekordbox); the status says so as a
	// CDJ that loaded it over the link does, and rekordbox shows that track.
	Source, Slot, Type byte
	Track              uint32
	Playing, Master    bool
	BPM, Pitch         float64 // the track's BPM; pitch in percent
	// Beat is Engine's BeatNumber when read at At: beats into the bar, 0..4
	// (the integer part is the beat, the fraction the phase). As master and
	// playing, the export sends a beat packet (0x28) on every beat from it.
	Beat float64
	At   time.Time
	// File is the song's file on this unit, "" without one: the status names the song when it is in what we hand out.
	// PositionMS is where the deck was in it at At, on Engine's timeline of the file.
	File       string
	PositionMS float64
	// While the deck plays, Beat and PositionMS count from KnownFrom to KnownUntil (zero: no limit). Outside, the players get neither
	// beats nor its place: a beat that is missing moves no player, a wrong one does.
	KnownFrom, KnownUntil time.Time
}

// beatAt is where the master deck is in its bar at now: the beat (0..3) and
// how far into it (0..1). ok is false when it is not a playing master.
func (d ExportDeck) beatAt(now time.Time) (beat int, frac float64, ok bool) {
	bpm := d.BPM * (1 + d.Pitch/100)
	since := now.Sub(d.At)
	if !d.Master || !d.Playing || bpm <= 0 || d.At.IsZero() || d.Beat < 0 || since > 2*time.Second {
		return 0, 0, false
	}
	// The sender reads its tick before it takes the lock: a deck stored in between is
	// newer than now. It is where it was at At, never before it (a negative beat went
	// out as beat-in-bar 0).
	if since < 0 {
		since = 0
	}
	pos := d.Beat + since.Seconds()*bpm/60
	whole := math.Floor(pos)
	return int(whole) % 4, pos - whole, true
}

// Carried is d read again at now: the beat moved on with the tempo, so a deck
// that has not changed since At keeps its beat packets (beatAt gives up after 2 s).
func (d ExportDeck) Carried(now time.Time) ExportDeck {
	if d.At.IsZero() || now.Before(d.At) {
		return d // read before the deck was stored: it is newer than now, leave it
	}
	if d.Playing {
		d.PositionMS += now.Sub(d.At).Seconds() * 1000 * (1 + d.Pitch/100)
	}
	if bpm := d.BPM * (1 + d.Pitch/100); d.Playing && bpm > 0 && d.Beat >= 0 {
		d.Beat = math.Mod(d.Beat+now.Sub(d.At).Seconds()*bpm/60, 4)
	}
	d.At = now
	return d
}

// beatPacket is the beat packet of the master deck's player, frac into beat inBar of the bar, without a grid.
func (r *exportRun) beatPacket(d ExportDeck, inBar int, frac float64) []byte {
	var next [6]float64
	for i, n := range []int{1, 2, 4 - inBar, 4, 8 - inBar, 8} { // next beat, 2nd beat, next bar, 4th beat, 2nd bar, 8th beat
		next[i] = (float64(n) - frac) * 60000 / d.BPM
	}
	return r.beatPacketOf(r.masterPlayerLocked(), d, inBar, next, 0)
}

// beatPacketOf is a Pro DJ Link beat (0x28) of player n: the beat in the bar (0..3) just hit, the times to the following beats and bars
// at normal speed whatever the pitch, the pitch and the tempo. left is how much of the song is left, 0 when nobody knows: a beat
// behind its end is ffffffff.
func (r *exportRun) beatPacketOf(n byte, d ExportDeck, inBar int, next [6]float64, left float64) []byte {
	b := r.linkPacket(0x28, 0x60, 11)
	b[0x21], b[0x5f] = n, n
	binary.BigEndian.PutUint16(b[0x22:], 0x3c)
	for i, ms := range next {
		v := uint32(math.Round(max(0, ms)))
		if left > 0 && ms > left {
			v = 0xffffffff
		}
		binary.BigEndian.PutUint32(b[0x24+4*i:], v)
	}
	for i := 0x3c; i < 0x54; i++ {
		b[i] = 0xff
	}
	binary.BigEndian.PutUint32(b[0x54:], uint32(math.Round(0x100000*(1+d.Pitch/100))))
	binary.BigEndian.PutUint16(b[0x5a:], uint16(math.Round(d.BPM*100)))
	b[0x5c] = byte(inBar + 1)
	return b
}

var (
	punctual   = resourceguard.Punctual // tests put another one in its place
	unpunctual sync.Once                // said, for all links of this process
)

// beatLoop sends a beat packet to the players each time one of our decks that play crosses a beat, as every player does. It stays
// parked without a timer unless a deck is playing with at least one Pro DJ Link peer present.
func (r *exportRun) beatLoop() {
	defer r.wg.Done()
	const (
		playPoll  = 5 * time.Millisecond
		beatAgain = 60.0 // ms
	)
	// A thread of its own, which ends with this loop. The others of the service have the lowest priority, and the kernel lets one that wakes up
	// for a beat wait until those that compute had their turn: 15 to 50 ms while a song is analysed.
	runtime.LockOSThread()
	if err := punctual(); err != nil {
		unpunctual.Do(func() {
			log.Printf("prolink: our beats can be late for the CDJs while songs are analysed, their thread got no ordinary priority: %v", err)
		})
	}
	type beatSeen struct {
		inBar  int
		number uint32
	}
	last := map[byte]beatSeen{}
	step := func(now time.Time) bool {
		r.mu.Lock()
		playing := false
		if peers := r.peerIPsLocked(); len(peers) > 0 {
			for _, n := range r.players {
				d := r.spokenLocked(n)
				inBar, _, next, number, ok := r.beatOf(d, now)
				if !ok {
					playing = playing || d.soon(now)
					delete(last, n)
					continue
				}
				playing = true
				is := beatSeen{inBar, number}
				was, known := last[n]
				if known && is != was && is.inBar == (was.inBar+3)%4 && (is.number == 0 || is.number+1 == was.number) && next[0] < beatAgain*(1+d.Pitch/100) {
					continue // a new report put the deck a few ms back over a beat that was already told
				}
				if last[n] = is; !known || is == was { // not on the first sample: that is mid-beat
					continue
				}
				left := 0.0
				if s := r.songs[d.File]; s != nil && s.ms > 0 {
					if ms, on := d.positionAt(now, s); on {
						left = max(1, float64(s.ms)-ms)
					}
				}
				pkt := r.beatPacketOf(n, d, inBar, next, left)
				for _, ip := range peers {
					r.sendLocked(r.beatConn(), pkt, &net.UDPAddr{IP: ip, Port: 50001})
				}
			}
		}
		r.mu.Unlock()
		if !playing {
			clear(last)
		}
		return playing
	}
	for playing := step(time.Now()); ; playing = step(time.Now()) {
		if playing {
			select {
			case <-r.done:
				return
			case <-r.beatWake: // it is looked at in a moment anyway
			default:
			}
			resourceguard.Sleep(playPoll)
			continue
		}
		select {
		case <-r.done:
			return
		case <-r.beatWake:
		}
	}
}

// SetDeck updates the status packets: d is this unit's decks taken together (master,
// and the tempo and beat of the master deck), decks each deck on its own. Each deck
// is a player of its own, numbered as EngineX numbers it, as an XDJ-XZ shows two
// players from one address; without decks the unit is one player. Losing master
// ends a handoff we granted, and the next deck to take master claims it again.
func (e *Exporter) SetDeck(d ExportDeck, decks ...ExportDeck) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.deck, e.decks = d, decks
	if e.run == nil {
		return
	}
	r := e.run
	r.mu.Lock()
	r.deck = d
	numbers := func(ds []ExportDeck) (n []byte) {
		for _, d := range ds {
			n = append(n, d.Number)
		}
		return n
	}
	renumber := !slices.Equal(numbers(r.decks), numbers(decks))
	r.decks = decks
	r.songLocked(d.File)
	for _, d := range decks {
		r.songLocked(d.File)
	}
	if !d.Master {
		r.handoff, r.yielded, r.bySilence = 0, false, false
	}
	old, oldPlayers := r.player, r.players
	if renumber {
		r.chooseLocked(time.Now())
	}
	moved := !slices.Equal(oldPlayers, r.players)
	r.mu.Unlock()
	if old != r.number() && r.db != nil {
		r.db.closeClients()
	}
	if moved {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
	r.wakeBeat()
	r.wakePosition()
}

// CachedAnalysis exposes only the already observed track; it cannot start export
// or perform network I/O, and never takes the exporter lifecycle mutex.
func (e *Exporter) CachedAnalysis(dev Device, host net.IP) (*rekordbox.Analysis, string, string) {
	return e.cfg.MediaCache.CachedAnalysis(dev, host)
}

// DisplayMediaCache is immutable configuration. Display polling never takes the
// lifecycle mutex, which may be waiting for network workers during shutdown.
func (e *Exporter) DisplayMediaCache() *MediaCache { return e.cfg.MediaCache }

// RequestMaster asks the tempo master at ip to hand master over to this player
// (Pro DJ Link master handoff request, type 0x26, to its beat port).
func (e *Exporter) RequestMaster(ip net.IP) error {
	e.mu.Lock()
	r := e.run
	e.mu.Unlock()
	if r == nil {
		return errors.New("prolink: export is off")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.player == 0 {
		return errors.New("prolink: no player number yet")
	}
	// The master answers (0x27) and names us in its status; until then, for a
	// second at most, our status does not claim master: two masters at once are
	// what a handoff is there to avoid. No answer for half a second: ask again
	// (heardLocked), the request is one UDP packet.
	now := time.Now()
	r.yielded, r.bySilence, r.asked, r.claimAt, r.askUntil = false, false, now, now.Add(masterWait), now.Add(masterAsk)
	r.sendLocked(r.beatConn(), r.handoffPacket(0x26, 0x28), &net.UDPAddr{IP: ip, Port: 50001})
	return nil
}

// ClaimMaster takes a tempo master that no player holds: one of our decks
// took Engine's master and there is nobody to ask. Without it a master we once
// handed to a player that has since left stayed given away until a restart.
func (e *Exporter) ClaimMaster() {
	e.mu.Lock()
	r := e.run
	e.mu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	r.yielded, r.claimAt, r.askUntil = false, time.Time{}, time.Time{}
	r.bySilence = r.bySilence || len(r.masters) > 0 // the player that has it does not answer, and never let go of it
	r.mu.Unlock()
}

const (
	masterWait  = time.Second            // our status claims master this long after asking for it at the latest
	masterAsk   = 3 * time.Second        // how long an unanswered request is repeated
	masterAgain = 500 * time.Millisecond // between two requests
)

// handoffPacket is a master handoff request (0x26) or response (0x27, yes), as
// CDJ-2000nexus players send them (dysentery's Sync-Master capture): the
// request's length field is 4, the response's 8.
func (r *exportRun) handoffPacket(kind byte, length int) []byte {
	b := r.linkPacket(kind, length, 11)
	b[0x21], b[0x27] = r.masterPlayerLocked(), r.masterPlayerLocked()
	binary.BigEndian.PutUint16(b[0x22:], uint16(length-0x24))
	if kind == 0x27 {
		b[0x2b] = 1
	}
	return b
}

func (r *exportRun) beatConn() *net.UDPConn {
	if r.beat != nil {
		return r.beat
	}
	return r.status
}

func NewExporter(cfg ExportConfig) *Exporter { return &Exporter{cfg: cfg} }
func (e *Exporter) SetEnabled(on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !on {
		if e.run != nil {
			e.run.close()
			e.run = nil
		}
		return nil
	}
	if e.run != nil {
		return nil
	}
	return e.startLocked()
}

// startLocked brings the export up. Caller holds e.mu.
func (e *Exporter) startLocked() error {
	r, err := startExport(e.cfg, e.deck, e.decks, &e.heardAt)
	if err != nil {
		return err
	}
	e.run = r
	return nil
}
func (e *Exporter) Close() { _ = e.SetEnabled(false) }

// Rebind brings a running export in step with the unit: another network, another drive, a library that was written anew. A drive that
// comes, goes or changes is exchanged in the running export, so our player stays on the link with its number and its MASTER. Only
// another address (or an export without the streaming songs, whose servers come and go with the drive) begins it anew.
func (e *Exporter) Rebind() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.run == nil {
		return nil
	}
	r := e.run
	ip, _, _, _, err := exportIdentity(e.cfg)
	ipChanged := err == nil && !ip.Equal(r.ip)
	r.mu.Lock()
	mounted, linkOnly, root, tried, same := r.mounted, r.linkOnly, r.root, r.tried, r.unchangedLocked()
	r.mu.Unlock()
	if !ipChanged && mounted && same && e.cfg.Root != "" {
		return nil
	}
	want := e.cfg.Root
	if want == "" {
		if roots := e.cfg.drives(); len(roots) > 0 {
			want = roots[0]
		} else if !e.cfg.AllowLinkOnly {
			r.close()
			e.run = nil
			return nil
		}
		if !ipChanged && (want == "" && linkOnly && tried == "" || want != "" && want == root && mounted && same && !linkOnly) {
			return nil
		}
	}
	stamp := ""
	if want != "" {
		if stamp = driveStamp(want); !ipChanged && linkOnly && tried == stamp {
			return nil // the library that could not be read is still the same
		}
	}
	if !ipChanged && r.stay && r.nfs != nil && r.db != nil {
		r.exchange(e.openDrive(want), stamp)
		return nil
	}
	r.close()
	e.run = nil
	return e.startLocked()
}

// openDrive is the library on the drive at root, nil when there is none that can be handed out.
func (e *Exporter) openDrive(root string) *exportMedia {
	if root == "" {
		return nil
	}
	m, err := openExportMedia(e.cfg, root)
	if err != nil {
		linkNote("the library on the drive cannot be handed out, the unit stays on the link without it: %s", driveErr(err, root))
		return nil
	}
	return m
}

// drives are the drives whose library can be exported now.
func (c ExportConfig) drives() []string {
	roots := mountedExports()
	if c.Streams != nil { // the downloads have a slot of their own and need no folder on the unit
		roots = slices.DeleteFunc(slices.Clone(roots), func(root string) bool { return root == StreamExportRoot })
	}
	return roots
}

func (e *Exporter) Status() ExportStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.run == nil {
		return ExportStatus{}
	}
	r := e.run
	var players []string
	r.mu.Lock()
	for _, n := range r.players {
		players = append(players, strconv.Itoa(int(n)))
	}
	r.mu.Unlock()
	st := ExportStatus{Enabled: true, SecurityMode: r.securityMode, Number: r.number(), Players: strings.Join(players, ","), DiscoveryAddress: r.discovery.LocalAddr().String(), StatusAddress: r.status.LocalAddr().String()}
	r.mu.Lock()
	st.Root, st.SecurePeer = r.root, r.securePeerLocked()
	offered := r.driveLocked() || r.streamedLocked() != nil // the servers stay when a drive is pulled, with nothing in them
	r.mu.Unlock()
	if r.nfs != nil && offered {
		st.PortmapPort = r.nfs.PortmapPort()
	}
	if r.db != nil && offered {
		st.DBAddress = r.db.Addr().String()
	}
	return st
}

// TrackPath is the file behind track id of the export this deck serves (the id
// a CDJ reports after loading from it), or "" when it is not exported.
func (e *Exporter) TrackPath(id uint32) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.run == nil {
		return ""
	}
	e.run.mu.Lock()
	lib, root := e.run.lib, e.run.root
	e.run.mu.Unlock()
	if root == "" && e.run.nfs != nil {
		root, _ = e.run.nfs.at()
	}
	if lib == nil || root == "" {
		return ""
	}
	for _, t := range lib.Tracks {
		if t.ID == id {
			if f := StreamFile(t.Path); f != "" {
				return f
			}
			if rel, ok := SafeRel(t.Path); ok {
				return filepath.Join(root, rel)
			}
			return ""
		}
	}
	return ""
}

type exportPeer struct {
	number    byte
	name      string
	seen      time.Time
	ip        net.IP
	first     time.Time // its first keepalive
	heard     bool      // it has sent us a status packet
	firmware  string    // what its status packets say, "" before the first
	sixPlayer bool      // supports 6-player Pro DJ Link (CDJ-3000 / XDJ-AZ / model code != 0)
}

func peerSupportsSix(name string, pkt []byte) bool {
	if len(pkt) > 0x35 && pkt[0x35] != 0 {
		return true
	}
	if len(pkt) > 0x24 && pkt[0x24] >= 5 && pkt[0x24] <= 6 {
		return true
	}
	u := strings.ToUpper(name)
	return strings.HasPrefix(u, "CDJ-3000") || strings.HasPrefix(u, "XDJ-AZ")
}

// exportFirmware is the least firmware version the status packets announce.
const exportFirmware = "3.30"

// firmwareWait is how long a new player gets no status from us while we have
// not read its own (it sends one every 200 ms once it has our keepalive).
const firmwareWait = 500 * time.Millisecond

type exportRun struct {
	name              string                 // what the other players show for us
	stay              bool                   // our player is there without a drive too
	root              string                 // the drive that is handed out, "" without one
	tried             string                 // the drive whose library could not be read (driveStamp)
	byFile            map[uint64]uint32      // songKey -> the song's number in lib
	songs             map[string]*exportSong // the files our decks play; nil: a file we do not hand out
	songsStreamed     *rekordbox.Library     // the streaming songs when that was looked up
	positionWake      chan struct{}
	heardAt           *atomic.Int64
	streams           Streams // our SD slot, nil: there is none
	room              sync.Mutex
	roomy             bool // under room: the process has more processors from us
	nfs               *NFSServer
	db                *DBServer
	discovery, status *net.UDPConn
	beat              *net.UDPConn // nil when the port is taken
	statusCast        *net.UDPConn // the status port's broadcasts (rekordbox's 0x29); nil in tests
	beatOwn           *net.UDPConn // what players send to our address alone on the beat port, MASTER and SYNC; nil in most tests
	deck              ExportDeck
	decks             []ExportDeck       // each deck of this unit, a player of its own
	players           []byte             // our player numbers, players[0] == player; empty while we have none
	given             map[byte]time.Time // numbers we gave way to a player claiming them, until then
	handoff           byte               // the player we agreed to hand master to
	// Tempo master on the link (#217). yielded: that player took it, so our
	// status no longer claims it though Engine's own deck still leads our decks.
	// asked, claimAt, askUntil: see RequestMaster. syncN is our sync counter
	// (status bytes 84-87), syncMax the largest another player reported.
	yielded                  bool
	bySilence                bool               // MASTER is ours only because the player that had it fell silent: it never let go of it
	masters                  map[byte]time.Time // player number -> when its status last claimed master
	wasMaster                bool
	asked, claimAt, askUntil time.Time
	granted                  time.Time // when a player last handed it to us; it says that it is master until it has heard us
	syncN, syncMax           uint32
	ip                       net.IP
	mac                      net.HardwareAddr
	announce                 *net.UDPAddr
	media                    *net.UDPAddr
	lib                      *rekordbox.Library
	pdb                      string
	pdbInfo                  os.FileInfo
	capacity, free           uint64
	mu                       sync.Mutex
	peers                    map[string]exportPeer
	player                   byte
	securityMode             string
	probed                   bool
	mounted                  bool
	linkOnly                 bool // active Pro DJ Link presence without a local USB/Engine export root
	first                    bool
	statusCounter            uint32
	firmware                 string    // the newest firmware a player on the link reported, "" before any
	announced                time.Time // since when the status loop has a player number
	floodUntil               time.Time
	observe                  func(Device)
	observer                 *Discovery
	updates                  chan Device
	cancel                   context.CancelFunc
	mediaCache               *MediaCache
	network                  *net.IPNet
	done                     chan struct{}
	wake                     chan struct{}
	beatWake                 chan struct{}
	statusWake               chan struct{}
	wg                       sync.WaitGroup
}

func (r *exportRun) wakeBeat() {
	if r.beatWake != nil {
		select {
		case r.beatWake <- struct{}{}:
		default:
		}
	}
}

func (r *exportRun) wakeStatus() {
	if r.statusWake != nil {
		select {
		case r.statusWake <- struct{}{}:
		default:
		}
	}
}

func (r *exportRun) hasLivePeersLocked(now time.Time) bool {
	for _, p := range r.peers {
		if now.Sub(p.seen) <= 10*time.Second {
			return true
		}
	}
	return false
}

func (r *exportRun) hasPeers() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hasLivePeersLocked(time.Now())
}

// mountedExports is MountedExports; tests override it to simulate drive arrival/removal.
var mountedExports = MountedExports

// MountedExports does no polling and accepts read-only mounts too. Exporting
// never changes Engine's database or the Rekordbox drive.
func MountedExports() []string {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil
	}
	defer f.Close()
	var roots []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 2 || !strings.HasPrefix(fields[1], "/media/") {
			continue
		}
		root := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\134`, `\`).Replace(fields[1])
		mdb, mdbErr := os.Stat(filepath.Join(root, "Engine Library", "Database2", "m.db"))
		hasMDB := mdbErr == nil && mdb.Mode().IsRegular()
		// A rekordbox export.pdb (PIONEER or .PIONEER), or an Engine library the bridge exports for CDJs (#63).
		if hasExportPDB(root) || (hasMDB && !hasNativeRekordboxExport(root)) {
			roots = append(roots, root)
		}
	}
	sort.Strings(roots)
	// No USB library: still export the streaming downloads (created by startExport).
	if len(roots) == 0 && len(scanStreams()) > 0 {
		roots = []string{StreamExportRoot}
	}
	return roots
}

// Both the existing passive observer and the optional exporter need broadcast
// discovery. SO_REUSEADDR delivers broadcasts to both; no export socket exists
// until enabled. Unicast media requests go to the export listener.
func listenLinkUDP(address string, broadcast bool) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if e := c.Control(func(fd uintptr) {
			err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
			if err == nil && broadcast {
				err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
			}
		}); e != nil {
			return e
		}
		return err
	}}
	p, err := lc.ListenPacket(context.Background(), "udp4", address)
	if err != nil {
		return nil, err
	}
	return p.(*net.UDPConn), nil
}

// linkRank puts a cable before Wi-Fi. The kernel lists a network adapter in a USB socket after
// Wi-Fi, because it came later: an SC LIVE 2 or SC LIVE 4 with one announced itself on Wi-Fi, and
// what listened on its cable never heard of it (#577). Last comes what leads to no player: a socket
// without a cable, and the unit's own network to a computer on its USB port.
func linkRank(iface net.Interface) int {
	switch {
	case iface.Flags&net.FlagRunning == 0, strings.HasPrefix(iface.Name, "usb"):
		return 2
	case strings.HasPrefix(iface.Name, "wl"):
		return 1
	}
	return 0
}

type linkInterface struct {
	net.Interface
	addresses []net.Addr
}

// linkInterfaces lists what the unit is connected with; tests put another unit's in its place.
var linkInterfaces = func() ([]linkInterface, error) {
	all, err := net.Interfaces()
	var out []linkInterface
	for _, iface := range all {
		addresses, _ := iface.Addrs()
		out = append(out, linkInterface{iface, addresses})
	}
	return out, err
}

// exportIdentity picks the interface to export on: the one whose subnet holds a
// Pro DJ Link device we have seen (cfg.Peers, our own addresses ignored), else
// the first usable one, both in the order of linkRank. A deck on Wi-Fi with a bare
// link-local eth0 then follows the players to Wi-Fi, and a booth cable keeps eth0.
func exportIdentity(cfg ExportConfig) (net.IP, net.HardwareAddr, net.IP, *net.IPNet, error) {
	interfaces, err := linkInterfaces()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	slices.SortStableFunc(interfaces, func(a, b linkInterface) int { return linkRank(a.Interface) - linkRank(b.Interface) })
	explicit := cfg.IP != nil && !cfg.IP.IsUnspecified()
	var peers []net.IP
	if cfg.Peers != nil && !explicit {
		peers = cfg.Peers()
	}
	var first func() (net.IP, net.HardwareAddr, net.IP, *net.IPNet, error)
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		for _, address := range iface.addresses {
			n, ok := address.(*net.IPNet)
			if !ok || n.IP.To4() == nil {
				continue
			}
			ip := n.IP.To4()
			if explicit {
				if !ip.Equal(cfg.IP) {
					// Explicit loopback identities can use isolated 127/8 test
					// addresses without adding system interface aliases.
					if len(cfg.MAC) == 6 && cfg.IP.IsLoopback() && ip.IsLoopback() && n.Contains(cfg.IP) {
						ip = cfg.IP.To4()
					} else {
						continue
					}
				}
			} else if ip.IsLoopback() || len(iface.HardwareAddr) != 6 {
				continue
			}
			identity := func() (net.IP, net.HardwareAddr, net.IP, *net.IPNet, error) {
				mac := iface.HardwareAddr
				if len(cfg.MAC) != 0 {
					mac = cfg.MAC
				}
				if len(mac) != 6 {
					return nil, nil, nil, nil, errors.New("prolink: export needs a six-byte interface MAC")
				}
				broadcast := append(net.IP(nil), ip...)
				mask := n.Mask
				if len(mask) == 16 {
					mask = mask[12:]
				}
				for i := range broadcast {
					broadcast[i] |= ^mask[i]
				}
				return append(net.IP(nil), ip...), append(net.HardwareAddr(nil), mac...), broadcast, &net.IPNet{IP: ip.Mask(mask), Mask: mask}, nil
			}
			if len(peers) == 0 {
				return identity()
			}
			for _, p := range peers {
				if p = p.To4(); p != nil && !p.Equal(ip) && n.Contains(p) {
					return identity()
				}
			}
			if first == nil {
				first = identity
			}
		}
	}
	if first != nil {
		return first()
	}
	return nil, nil, nil, nil, errors.New("prolink: no IPv4 interface for export")
}

// exportMedia is a drive with its library, opened to be handed out.
type exportMedia struct {
	root           string
	lib            *rekordbox.Library
	pdb            string
	info           os.FileInfo
	capacity, free uint64
	byFile         map[uint64]uint32
}

// driveStamp says which library is on a drive now, to see that it is another one.
func driveStamp(root string) string {
	stamp := root
	for _, rel := range []string{"PIONEER/rekordbox/export.pdb", ".PIONEER/rekordbox/export.pdb", "Engine Library/Database2/m.db"} {
		if st, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			stamp += fmt.Sprintf("|%d:%d", st.Size(), st.ModTime().UnixNano())
		}
	}
	return stamp
}

// driveErr is an error about a drive without the drive's name or a song's.
func driveErr(err error, root string) string {
	var p *os.PathError
	if errors.As(err, &p) {
		return p.Op + ": " + p.Err.Error()
	}
	return strings.ReplaceAll(err.Error(), root, "the drive")
}

// openExportMedia opens the library on the drive at root. A song whose path leads out of the drive is left out; it does not keep the
// others from the players.
func openExportMedia(cfg ExportConfig, root string) (*exportMedia, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if root == StreamExportRoot {
		if err := os.MkdirAll(root, 0755); err != nil {
			return nil, err
		}
	}
	if st, err := os.Lstat(root); err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("prolink: export root must be a real directory")
	}
	// An Engine-only drive gets an export.pdb for the CDJs; a real rekordbox export is left alone.
	if err := syncEngineExport(root, cfg.Streams == nil); err != nil {
		if !hasExportPDB(root) {
			return nil, err
		}
		linkNote("the drive's Engine library could not be brought up to date for the players; they get the one from before: %s", driveErr(err, root))
	}
	look := &NFSServer{Root: root}
	resolveExportPDB := func(pdir string) (string, error) {
		rel := ""
		for _, part := range []string{pdir, "rekordbox", "export.pdb"} {
			var status uint32
			rel, status = look.child(rel, part)
			if status != nfsOK {
				return "", errors.New("prolink: invalid export.pdb path")
			}
			if _, status = look.stat(rel); status != nfsOK {
				return "", errors.New("prolink: export.pdb must not follow symlinks")
			}
		}
		return rel, nil
	}
	rel, err := resolveExportPDB("PIONEER")
	if err != nil {
		if dotRel, dotErr := resolveExportPDB(".PIONEER"); dotErr == nil {
			rel, err = dotRel, nil
		}
	}
	if err != nil {
		return nil, err
	}
	m := &exportMedia{root: root, pdb: filepath.Join(root, rel)}
	fs, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer fs.Close()
	f, err := fs.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if m.info, err = f.Stat(); err != nil || !m.info.Mode().IsRegular() {
		return nil, errors.New("prolink: export.pdb must be a regular file")
	}
	if m.lib, err = rekordbox.ParsePDB(f, m.info.Size()); err != nil {
		return nil, err
	}
	unsafe := map[uint32]bool{}
	for i := range m.lib.Tracks {
		t := &m.lib.Tracks[i]
		for _, p := range []*string{&t.Path, &t.AnalysisPath} {
			if *p == "" {
				continue
			}
			rel, ok := SafeRel(*p)
			if !ok {
				if cfg.Root != "" && !cfg.AllowLinkOnly {
					return nil, fmt.Errorf("prolink: unsafe path in track %d", t.ID)
				}
				if p == &t.Path {
					unsafe[t.ID] = true
				}
				*p = ""
				continue
			}
			*p = "/" + filepath.ToSlash(rel)
		}
	}
	if len(unsafe) > 0 {
		linkNote("%d songs of the drive's library have a path that leads out of the drive and are left out", len(unsafe))
		m.lib.Tracks = slices.DeleteFunc(m.lib.Tracks, func(t rekordbox.Track) bool { return unsafe[t.ID] })
		for i := range m.lib.Playlists {
			p := &m.lib.Playlists[i]
			p.Tracks = slices.DeleteFunc(p.Tracks, func(id uint32) bool { return unsafe[id] })
		}
	}
	if err := m.lib.Validate(); err != nil {
		return nil, err
	}
	m.byFile = make(map[uint64]uint32, len(m.lib.Tracks))
	for _, t := range m.lib.Tracks {
		if t.Path != "" {
			m.byFile[songKey(t.Path)] = t.ID
		}
	}
	var disk syscall.Statfs_t
	if syscall.Statfs(root, &disk) == nil {
		m.capacity = uint64(disk.Blocks) * uint64(disk.Bsize)
		m.free = uint64(disk.Bavail) * uint64(disk.Bsize)
	}
	return m, nil
}

// takeLocked makes m the drive that is handed out, nil: none. Caller holds r.mu, or nobody else knows r yet.
func (r *exportRun) takeLocked(m *exportMedia) {
	if m == nil {
		m = &exportMedia{}
	}
	r.root, r.lib, r.pdb, r.pdbInfo, r.capacity, r.free, r.byFile = m.root, m.lib, m.pdb, m.info, m.capacity, m.free, m.byFile
	r.mounted, r.linkOnly = m.lib != nil, m.lib == nil
	r.refreshSongsLocked()
}

// exchange puts another drive (nil: none) into the running export. Our player, its number and the players' connections stay.
func (r *exportRun) exchange(m *exportMedia, stamp string) {
	root := ""
	var lib *rekordbox.Library
	if m != nil {
		root, lib = m.root, m.lib
	}
	r.nfs.setRoot(root)
	r.db.setLibrary(lib, root)
	r.mu.Lock()
	r.takeLocked(m)
	if r.tried = ""; m == nil {
		r.tried = stamp
	}
	r.songLocked(r.deck.File)
	for _, d := range r.decks {
		r.songLocked(d.File)
	}
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}: // the medium's own announcement goes out at once
	default:
	}
	r.wakeStatus()
}

// unchangedLocked: the drive's export.pdb is the one that was read. Caller holds r.mu.
func (r *exportRun) unchangedLocked() bool {
	if r.pdb == "" {
		return true
	}
	st, err := os.Stat(r.pdb)
	return err == nil && os.SameFile(r.pdbInfo, st) && r.pdbInfo.ModTime().Equal(st.ModTime()) && r.pdbInfo.Size() == st.Size()
}

// mountedNowLocked: the drive that is handed out is still there. Our own export of an Engine library is written anew while it grows:
// what was read of it goes on until Rebind has the new one. Caller holds r.mu.
func (r *exportRun) mountedNowLocked() bool {
	if r.pdb == "" {
		return false
	}
	return r.unchangedLocked() || r.stay && GeneratedExport(r.root) && hasRegularFile(r.pdb)
}

func startExport(cfg ExportConfig, deck ExportDeck, decks []ExportDeck, heardAt *atomic.Int64) (*exportRun, error) {
	securityMode := cfg.SecurityMode
	if securityMode == "" {
		securityMode = ProlinkSecurityLegacy
	}
	if securityMode != ProlinkSecurityLegacy {
		return nil, fmt.Errorf("prolink: unsupported security mode %q; refusing to send unknown or encrypted traffic", securityMode)
	}
	root := cfg.Root
	if root == "" {
		if roots := cfg.drives(); len(roots) > 0 {
			root = roots[0]
		} else if !cfg.AllowLinkOnly {
			return nil, errors.New("prolink: mount a Rekordbox USB export first")
		}
	}
	var media *exportMedia
	tried := ""
	if root != "" {
		var err error
		if media, err = openExportMedia(cfg, root); err != nil {
			if !cfg.AllowLinkOnly || cfg.Root != "" {
				return nil, err
			}
			// One library that cannot be read must not keep the unit off the link.
			linkNote("the library on the drive cannot be handed out, the unit joins the link without it: %s", driveErr(err, root))
			tried = driveStamp(root)
		}
	}
	var nfs *NFSServer
	if media != nil {
		nfs = &NFSServer{Root: media.root}
		if cfg.Streams == nil {
			nfs.StreamDirs = StreamDirs
		}
	}
	ip, mac, broadcast, network, err := exportIdentity(cfg)
	if err != nil {
		return nil, err
	}
	address := func(given string, port string) string {
		if given != "" {
			return given
		}
		return net.JoinHostPort(ip.String(), port)
	}
	if cfg.Streams != nil {
		if nfs == nil {
			nfs = &NFSServer{}
		}
		cfg.Streams = &streamFiles{Streams: cfg.Streams}
		nfs.Streams = cfg.Streams
	}
	r := &exportRun{name: cfg.Name, stay: cfg.AllowLinkOnly, tried: tried, heardAt: heardAt, streams: cfg.Streams, network: network, observe: cfg.Observe, nfs: nfs, deck: deck, decks: decks, ip: ip, mac: mac, securityMode: securityMode,
		peers: make(map[string]exportPeer), done: make(chan struct{}), wake: make(chan struct{}, 1), beatWake: make(chan struct{}, 1), statusWake: make(chan struct{}, 1), positionWake: make(chan struct{}, 1)}
	r.takeLocked(media)
	if nfs != nil {
		nfs.Available = r.mediaAvailable
	}
	discoveryAddress := cfg.DiscoveryAddr
	if discoveryAddress == "" {
		discoveryAddress = "0.0.0.0:50000"
	}
	r.discovery, err = listenLinkUDP(discoveryAddress, true)
	if err != nil {
		return nil, err
	}
	r.status, err = listenLinkUDP(address(cfg.StatusAddr, "50002"), true)
	if err != nil {
		r.discovery.Close()
		return nil, err
	}
	announce := cfg.AnnounceAddr
	if announce == "" {
		announce = net.JoinHostPort(broadcast.String(), "50000")
	}
	r.announce, err = net.ResolveUDPAddr("udp4", announce)
	if err != nil {
		r.status.Close()
		r.discovery.Close()
		return nil, err
	}
	r.media = &net.UDPAddr{IP: r.announce.IP, Port: 50002}
	if nfs != nil {
		if err = nfs.Listen(address(cfg.PortmapAddr, "111")); err != nil {
			r.status.Close()
			r.discovery.Close()
			return nil, err
		}
		r.db = &DBServer{Library: r.lib, Root: r.root, Number: r.number, Streams: cfg.Streams, Read: nfs.file}
		if err = r.db.Listen(address(cfg.DBAddr, "12523")); err != nil {
			nfs.Close()
			r.status.Close()
			r.discovery.Close()
			return nil, err
		}
	}
	probe := cfg.ProbeDuration
	if probe <= 0 {
		probe = 2500 * time.Millisecond // captured keepalive cadence can exceed two seconds
	}
	if cfg.Observe != nil {
		ctx, cancel := context.WithCancel(context.Background())
		r.cancel = cancel
		if cfg.MediaCache != nil {
			cache := MediaCache{Context: ctx, Dir: cfg.MediaCache.Dir, Enabled: cfg.MediaCache.Enabled, Portmap: cfg.MediaCache.Portmap}
			r.mediaCache = &cache
			r.observer = NewDiscovery()
			r.observer.SetMediaCache(&cache)
		}
		r.updates = make(chan Device, 16)
		r.wg.Add(1)
		go r.observeLoop()
	}
	if r.beat, err = listenLinkUDP(beatAddress(cfg, ip), true); err != nil {
		log.Printf("prolink: no absolute positions on the beat port: %v", err)
		r.beat, err = nil, nil
	} else {
		r.wg.Add(1)
		go r.receiveBeats()
		r.listenOwnBeats(ip)
	}
	// rekordbox broadcasts its status (0x29, the master flag); Linux gives a broadcast
	// only to a socket on the wildcard or the broadcast address, never to one on the
	// interface's own, which players' unicast status needs (rb-bridge has the wildcard).
	if cfg.StatusAddr == "" {
		if r.statusCast, err = listenLinkUDP(net.JoinHostPort(broadcast.String(), "50002"), true); err != nil {
			log.Printf("prolink: no broadcast status: %v", err)
			r.statusCast, err = nil, nil
		} else {
			r.wg.Add(1)
			go r.receiveMedia(r.statusCast)
		}
	}
	r.wg.Add(5)
	go r.positionLoop()
	go r.receivePeers()
	go r.receiveMedia(r.status)
	go r.announceLoop(probe)
	go r.beatLoop()
	return r, nil
}

// listenOwnBeats opens the beat port on our own address. rb-bridge has the wildcard too, and of two such sockets the system gives a packet for one
// address to a single one, that which was opened last: a CDJ that asked us for MASTER was never answered when it was the bridge's (#579). A
// socket on the address itself comes before both.
func (r *exportRun) listenOwnBeats(ip net.IP) {
	at, ok := r.beat.LocalAddr().(*net.UDPAddr)
	if !ok || !at.IP.IsUnspecified() {
		return
	}
	c, err := listenLinkUDP(net.JoinHostPort(ip.String(), strconv.Itoa(at.Port)), false)
	if err != nil {
		log.Printf("prolink: what players send to us alone may get lost: %v", err)
		return
	}
	r.beatOwn = c
	r.wg.Add(1)
	go r.receiveBeatsOn(c)
}

// beatAddress is where the export listens on the beat port. Players broadcast
// their beat packets and, by the protocol analysis, a CDJ-3000 its absolute
// positions too; Linux gives a broadcast only to sockets on the wildcard
// address, never to one on the interface's own (#217: the deck then had the
// status packets' beat positions only). An explicit loopback identity keeps
// its own address, so tests stay apart.
func beatAddress(cfg ExportConfig, ip net.IP) string {
	if cfg.BeatAddr != "" {
		return cfg.BeatAddr
	}
	if ip.IsLoopback() {
		return net.JoinHostPort(ip.String(), "50001")
	}
	return "0.0.0.0:50001"
}
func (r *exportRun) number() byte         { r.mu.Lock(); defer r.mu.Unlock(); return r.player }
func (r *exportRun) mediaAvailable() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.mounted }
func (r *exportRun) close() {
	close(r.done)
	defer r.makeRoom(false)
	if r.cancel != nil {
		r.cancel()
	}
	r.discovery.Close()
	r.status.Close()
	if r.statusCast != nil {
		r.statusCast.Close()
	}
	if r.beat != nil {
		r.beat.Close()
	}
	if r.beatOwn != nil {
		r.beatOwn.Close()
	}
	r.mu.Lock()
	r.player, r.players = 0, nil
	r.mu.Unlock()
	if r.db != nil {
		r.db.Close()
	}
	if r.nfs != nil {
		stopEngineExportWorker(r.nfs.Root)
		r.nfs.Close()
	}
	r.wg.Wait()
}
func (r *exportRun) chooseLocked(now time.Time) {
	r.reclaimMasterLocked(now)
	used := [7]bool{}
	playerPeers := 0
	allowSix := true
	for key, p := range r.peers {
		if now.Sub(p.seen) > 10*time.Second {
			delete(r.peers, key)
		} else {
			if p.number >= 1 && p.number <= 6 {
				used[p.number] = true
				playerPeers++
				if !p.sixPlayer {
					allowSix = false
				}
			}
		}
	}
	allowSix = playerPeers > 0 && allowSix
	for n, until := range r.given {
		if now.Before(until) {
			if n >= 1 && n <= 6 {
				used[n] = true
			}
		} else {
			delete(r.given, n)
		}
	}
	r.first = len(r.peers) == 0
	old := r.player
	r.player, r.players = 0, nil
	if !r.probed || (!r.linkOnly && !r.mounted && !r.stay) || now.Before(r.floodUntil) {
		return
	}
	// Each deck is the player of its own number, unless a player holds it (#198).
	for _, d := range r.decks {
		if n := d.Number; n >= 1 && n <= 4 && !used[n] && !slices.Contains(r.players, n) {
			r.players = append(r.players, n)
		}
	}
	slices.Sort(r.players)
	if len(r.players) > 0 {
		r.player = r.players[0]
		return
	}
	// No decks, or players hold all their numbers: one free number of our own.
	// Stay in 1..4 on legacy 4-player networks; fall back to 5..6 on 6-player
	// networks (CDJ-3000 / XDJ-AZ) when 1..4 are occupied.
	if old > 0 && (old <= 4 || allowSix && old <= 6) && !used[old] {
		r.player = old
	}
	for n := byte(4); n > 0 && r.player == 0; n-- {
		if !used[n] {
			r.player = n
		}
	}
	if allowSix {
		for n := byte(6); n >= 5 && r.player == 0; n-- {
			if !used[n] {
				r.player = n
			}
		}
	}
	if r.player != 0 {
		r.players = []byte{r.player}
	}
}

// oursLocked: n is one of our player numbers. Caller holds r.mu.
func (r *exportRun) oursLocked(n byte) bool {
	return n != 0 && (n == r.player || slices.Contains(r.players, n))
}

// masterPlayerLocked is the player that speaks for Engine's master deck (its
// status claims master, its beat packets and handoff requests and answers go
// out), else our first. Caller holds r.mu.
func (r *exportRun) masterPlayerLocked() byte {
	for _, d := range r.decks {
		if d.Master && slices.Contains(r.players, d.Number) {
			return d.Number
		}
	}
	return r.player
}

// deckLocked is the deck player n stands for; the unit's decks taken together
// when it is not a deck's own number. Caller holds r.mu.
func (r *exportRun) deckLocked(n byte) ExportDeck {
	for _, d := range r.decks {
		if d.Number == n && slices.Contains(r.players, n) {
			return d
		}
	}
	return r.deck
}

// readRetryWait pauses briefly after a transient UDP read error unless export is closing.
func (r *exportRun) readRetryWait() bool {
	timer := time.NewTimer(20 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-r.done:
		return false
	case <-timer.C:
		return true
	}
}

func (r *exportRun) receivePeers() {
	defer r.wg.Done()
	b := make([]byte, 2048)
	for {
		n, addr, err := r.discovery.ReadFromUDP(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if !r.readRetryWait() {
				return
			}
			continue
		}
		if n >= 0x26 && string(b[:10]) == magic && (b[10] == 0 || b[10] == 2 || b[10] == 4) && r.network.Contains(addr.IP) {
			r.mu.Lock()
			old, oldPlayers := r.player, r.players
			r.claimLocked(b[:n], time.Now())
			changed, moved := old != r.player, !slices.Equal(oldPlayers, r.players)
			r.mu.Unlock()
			r.renumbered(changed, moved)
			continue
		}
		noteForm(b[:n], 50000, r.network.Contains(addr.IP))
		d, err := ParsePacket(b[:n], 50000, addr.IP)
		// A computer with rekordbox is a peer too: it serves NFS only to a player whose
		// status it gets (left deck, 2026-11-17), and its number (16-31) is not ours to avoid.
		if err != nil || (d.Number < 1 || d.Number > 6) && !IsRekordbox(d) || !r.network.Contains(addr.IP) {
			continue
		}
		mac := b[0x26:0x2c]
		// Our own announcement, whichever interface it looped back on: a deck with
		// eth0 and wlan0 on one subnet hears it from its Wi-Fi address too, and
		// yielding to itself flipped numbers in a keepalive/media storm (#100).
		if bytes.Equal(mac, r.mac) && d.Name == r.called() {
			continue
		}
		// The number too: one unit can be several players from one address (an XDJ-XZ,
		// our per-deck players on another deck).
		if !strings.HasPrefix(d.Name, "EngineX") && r.heardAt != nil {
			r.heardAt.Store(time.Now().UnixMilli())
		}
		key := addr.IP.String() + "/" + net.HardwareAddr(mac).String() + "/" + strconv.Itoa(int(d.Number))
		r.mu.Lock()
		if _, ok := r.peers[key]; !ok && len(r.peers) >= 64 {
			r.player, r.players = 0, nil
			r.floodUntil = time.Now().Add(10 * time.Second) // resume after the bounded peer window expires
			r.mu.Unlock()
			if r.db != nil {
				r.db.closeClients()
			}
			continue
		}
		p := exportPeer{number: d.Number, name: d.Name, seen: time.Now(), ip: append(net.IP(nil), addr.IP...), sixPlayer: peerSupportsSix(d.Name, b[:n])}
		if old, ok := r.peers[key]; ok {
			p.first, p.heard = old.first, old.heard
		} else {
			p.first = p.seen
		}
		r.peers[key] = p
		old, oldPlayers := r.player, r.players
		// No disk, menu work, or periodic timer on the collision path.
		if r.oursLocked(d.Number) || (r.player == 0 && p.sixPlayer) || (r.player > 4 && !p.sixPlayer) {
			r.chooseLocked(time.Now())
		}
		changed, moved := old != r.player, !slices.Equal(oldPlayers, r.players)
		r.mu.Unlock()
		r.renumbered(changed, moved)
		r.wakeBeat()
		r.wakeStatus()
	}
}

// renumbered ends dbserver sessions when our first number changed (they asked
// that player) and announces at once when any of our numbers did.
func (r *exportRun) renumbered(changed, moved bool) {
	if changed && r.db != nil {
		r.db.closeClients()
	}
	if moved {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

// claimLocked: a player claims a device number (dysentery's startup: 0x00 stage 1,
// 0x02 stage 2 with the number at 0x2e, 0x04 final with it at 0x24). Our per-deck
// players give way, as we never defend a number: the number it claims is not ours
// for 10 s (its keepalives hold it after that), and a player that finds no number
// free (a CDJ-2000NXS2 knows 1-4, a CDJ-3000, 0x21 = 3, 1-6) gets one of ours, but
// not our last. Its deck is then not on the link. Caller holds r.mu.
func (r *exportRun) claimLocked(b []byte, now time.Time) {
	var n byte
	switch {
	case b[10] == 0x02 && b[0x0b] == 0 && len(b) >= 0x32:
		n = b[0x2e]
	case b[10] == 0x04:
		n = b[0x24]
	case b[10] == 0x00 && b[0x25] == 1 && len(r.players) > 1: // a player's (a mixer's is 2)
		top := byte(4)
		if b[0x21] == 3 {
			top = 6
		}
		for m := byte(1); m <= top; m++ {
			if !r.oursLocked(m) && !r.peerHoldsLocked(m, now) {
				return // it has a free number (one we gave way counts)
			}
		}
		for _, m := range r.players {
			if m != r.masterPlayerLocked() {
				n = m // the highest that is not the master deck's
			}
		}
	default:
		return
	}
	if !r.oursLocked(n) {
		return
	}
	if r.given == nil {
		r.given = map[byte]time.Time{}
	}
	r.given[n] = now.Add(10 * time.Second)
	r.chooseLocked(now)
}

// peerHoldsLocked: another player has number n. Caller holds r.mu.
func (r *exportRun) peerHoldsLocked(n byte, now time.Time) bool {
	for _, p := range r.peers {
		if p.number == n && now.Sub(p.seen) <= 10*time.Second {
			return true
		}
	}
	return false
}
func (r *exportRun) receiveMedia(c *net.UDPConn) {
	defer r.wg.Done()
	b := make([]byte, 2048)
	for {
		n, addr, err := c.ReadFromUDP(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if !r.readRetryWait() {
				return
			}
			continue
		}
		if r.observe != nil {
			if d, err := ParsePacket(b[:n], 50002, addr.IP); err == nil && ((d.Number >= 1 && d.Number <= 6) || IsRekordbox(d)) && r.network.Contains(addr.IP) {
				select {
				case r.updates <- d:
				default:
				}
			}
		}
		if n < 0x30 || string(b[:10]) != magic {
			noteForm(b[:n], 50002, r.network.Contains(addr.IP))
			continue
		}
		if !r.network.Contains(addr.IP) { // who is not on our link gets nothing, the media answer neither
			continue
		}
		r.mu.Lock()
		r.heardLocked(addr.IP, b[:n])
		if b[10] == 5 && r.player != 0 && b[0x2b] == r.player {
			switch b[0x2f] {
			case slotUSB:
				if r.driveLocked() {
					r.sendLocked(r.status, r.mediaPacket(), addr)
				}
			case slotSD:
				if lib := r.streamedLocked(); lib != nil { // asked once: the last song can go at any moment
					r.sendLocked(r.status, r.streamMediaPacket(lib), addr)
				}
			}
		}
		r.mu.Unlock()
	}
}

// heardLocked notes a packet from a player on the status port: it now knows us,
// and its status carries its firmware version (bytes 0x7c..0x7f, "1.44"). Ours
// is never below the newest one on the link (#217; the warning itself was byte
// 0xb6, see statusPacket). Caller holds r.mu.
func (r *exportRun) heardLocked(ip net.IP, b []byte) {
	fw := ""
	if len(b) >= 0x80 && b[10] == 0x0a {
		if v := b[0x7c:0x80]; v[1] == '.' && digit(v[0]) && digit(v[2]) && digit(v[3]) {
			fw = string(v)
		}
	}
	for key, p := range r.peers {
		if p.ip.Equal(ip) && (!p.heard || fw != "" && p.firmware != fw) {
			p.heard = true
			if fw != "" {
				p.firmware = fw
			}
			r.peers[key] = p
		}
	}
	var number, flags, to byte
	switch {
	case len(b) >= 0x38 && b[10] == 0x29 && IsRekordbox(Device{Number: b[0x21]}):
		// A computer with rekordbox sends a mixer's status: the master flag at 0x27,
		// the handoff at 0x36 (dysentery). It takes and hands over master as a player does.
		number, flags, to = b[0x21], b[0x27], b[0x36]
	case len(b) >= 0x80 && b[10] == 0x0a:
		r.firmware = max(r.firmware, fw)
		if len(b) < 0xa0 {
			return
		}
		if card, ok := r.streams.(*streamFiles); ok && b[0x29] == slotSD && r.oursLocked(b[0x28]) { // where its song is from
			card.loaded(binary.BigEndian.Uint32(b[0x2c:]))
		}
		r.syncMax = max(r.syncMax, binary.BigEndian.Uint32(b[0x84:]))
		number, flags, to = b[0x21], b[0x89], b[0x9f]
	default:
		return
	}
	now := time.Now()
	if flags&0x20 == 0 {
		// A player let go of master. When no other player holds it either, the one
		// we gave it to (or whoever got it after) has left it vacant, and it is
		// ours again: Engine's deck led our decks all along.
		if _, was := r.masters[number]; was {
			delete(r.masters, number)
			// A paused deck leaves it vacant, as a paused CDJ would (MASTER pressed takes it).
			if r.yielded && !r.peerMasterLocked(now) && r.leadPlaysLocked() {
				r.yielded, r.bySilence = false, false
			}
		}
		return
	}
	if r.player == 0 {
		return
	}
	// Another player's status says it is tempo master.
	if r.masters == nil {
		r.masters = map[byte]time.Time{}
	}
	r.peerMasterLocked(now) // prune expired entries before checking the 16-entry cap
	if len(r.masters) < 16 || !r.masters[number].IsZero() {
		r.masters[number] = now
	}
	switch {
	case r.oursLocked(to):
		// It hands master to us: claim it now. The request is settled, so a late
		// or repeated answer to it changes nothing any more.
		r.yielded, r.bySilence, r.claimAt, r.askUntil, r.granted = false, false, time.Time{}, time.Time{}, now
	case r.handoff != 0 && number == r.handoff:
		r.yielded, r.handoff, r.askUntil = true, 0, time.Time{} // the player we agreed to has taken it
	case r.deck.Master && !r.yielded && r.handoff == 0 && !bytes.HasPrefix(b[11:], []byte("EngineX")):
		switch {
		case now.Before(r.askUntil):
			if now.Sub(r.asked) >= masterAgain {
				r.asked = now
				r.sendLocked(r.beatConn(), r.handoffPacket(0x26, 0x28), &net.UDPAddr{IP: ip, Port: 50001})
			}
		case !r.leadPlaysLocked() && !now.Before(r.claimAt):
			// It holds master and our master deck is paused, and nobody pressed MASTER
			// on ours: a CDJ would not take it, so neither do we (rekordbox's Link panel
			// showed our paused deck as MASTER next to its own).
			r.yielded = true
		case r.bySilence:
			// It was only out of hearing (its cable, a switch that started again) and is MASTER still: it keeps it. A CDJ-3000 does
			// not let go of it when it hears ours, so both said that they are MASTER for good.
			r.yielded, r.bySilence = true, false
		}
	}
}

// peerMasterLocked prunes expired peer masters and reports whether another player's
// status claimed tempo master within the last second (they send one every 200 ms).
// Caller holds r.mu.
func (r *exportRun) peerMasterLocked(now time.Time) bool {
	active := false
	for number, at := range r.masters {
		if now.Sub(at) >= time.Second {
			delete(r.masters, number)
		} else {
			active = true
		}
	}
	return active
}

// reclaimMasterLocked prunes expired peer masters and clears yielded once no live
// peer holds tempo master and our master deck is playing. Caller holds r.mu.
func (r *exportRun) reclaimMasterLocked(now time.Time) {
	if !r.peerMasterLocked(now) && r.yielded && r.deck.Master && r.deckLocked(r.masterPlayerLocked()).Playing {
		r.yielded = false
	}
}

// leadPlaysLocked: the deck that is Engine's master plays. A CDJ can have the number of that deck, then another of our players speaks for it.
// Caller holds r.mu.
func (r *exportRun) leadPlaysLocked() bool { return r.spokenLocked(r.masterPlayerLocked()).Playing }

// masterGone: a player that was MASTER and has said nothing for so long has left the link (its keepalives count as long). For the tests.
var masterGone = 10 * time.Second

// masterLeftLocked gives MASTER back to our deck when the player that had it was switched off or its cable was pulled: it did not let go of
// it, and it can come back under another number. Caller holds r.mu.
func (r *exportRun) masterLeftLocked(now time.Time) {
	for n, at := range r.masters {
		if now.Sub(at) > masterGone {
			delete(r.masters, n)
		}
	}
	if r.yielded && r.handoff == 0 && len(r.masters) == 0 && r.leadPlaysLocked() {
		r.yielded, r.bySilence = false, true
		r.wakeStatus()
	}
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

// receiveBeats passes CDJ-3000 absolute position packets straight to Observe:
// at 30 ms they filled the status queue and status packets (play/pause) were
// dropped, so a paused CDJ still looked like it was playing.
func (r *exportRun) receiveBeats() { r.receiveBeatsOn(r.beat) }

func (r *exportRun) receiveBeatsOn(c *net.UDPConn) {
	defer r.wg.Done()
	b := make([]byte, 512)
	for {
		n, addr, err := c.ReadFromUDP(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if !r.readRetryWait() {
				return
			}
			continue
		}
		noteForm(b[:n], 50001, r.network.Contains(addr.IP))
		if n >= 0x2c && string(b[:10]) == magic && b[10] == 0x27 && b[0x2b] == 1 && r.network.Contains(addr.IP) {
			r.mu.Lock()
			if time.Now().Before(r.askUntil) { // an answer to our request, once
				r.yielded, r.bySilence, r.claimAt, r.askUntil, r.granted = false, false, time.Time{}, time.Time{}, time.Now() // the master agreed: claim it now
				r.wakeStatus()
			}
			r.mu.Unlock()
			continue
		}
		if n >= 0x28 && string(b[:10]) == magic && b[10] == 0x26 && r.network.Contains(addr.IP) {
			// Another player asks the master for it. While we are the master: agree,
			// and name it in our status until it has taken it (heardLocked) or Engine
			// moves master to its shadow deck (SetDeck). Our own request, if one was
			// still open, is over.
			r.mu.Lock()
			if asker := b[0x21]; r.player != 0 && r.masterLocked(time.Now()) && (asker >= 1 && asker <= 6 || IsRekordbox(Device{Number: asker})) && !r.oursLocked(asker) {
				r.sendLocked(r.beat, r.handoffPacket(0x27, 0x2c), &net.UDPAddr{IP: addr.IP, Port: 50001})
				r.handoff, r.askUntil = asker, time.Time{}
			}
			r.mu.Unlock()
			continue
		}
		if r.observe != nil {
			if d, err := ParsePacket(b[:n], 50001, addr.IP); err == nil && d.PacketType == 0x0b && d.Number >= 1 && d.Number <= 6 && r.network.Contains(addr.IP) {
				r.observe(d)
			}
		}
	}
}

func (r *exportRun) applySyncControlLocked(b []byte) {
	if len(b) < 0x2c || !r.oursLocked(b[0x27]) {
		return
	}
	target := b[0x27]
	command := binary.BigEndian.Uint32(b[0x28:0x2c])
	setSync := func(d *ExportDeck, sync bool) {
		if d.Number == target {
			d.Sync = sync
		}
	}
	switch command {
	case 0x10:
		setSync(&r.deck, true)
		for i := range r.decks {
			setSync(&r.decks[i], true)
		}
	case 0x20:
		setSync(&r.deck, false)
		for i := range r.decks {
			setSync(&r.decks[i], false)
		}
	case 0x01:
		r.deck.Master = true
		for i := range r.decks {
			if r.decks[i].Number == target {
				r.decks[i].Master = true
			}
		}
		r.yielded, r.bySilence, r.handoff, r.askUntil = false, false, 0, time.Time{}
	}
	r.wakeStatus()
	r.wakeBeat()
}

func (r *exportRun) observeLoop() {
	defer r.wg.Done()
	for {
		select {
		case <-r.done:
			return
		case d := <-r.updates:
			if r.observer != nil && (r.mediaCache.Enabled == nil || r.mediaCache.Enabled()) {
				ready := true
				if d.SourcePlayer != d.Number {
					r.mu.Lock()
					var source net.IP
					for _, p := range r.peers {
						if p.number == d.SourcePlayer {
							source = p.ip
							break
						}
					}
					r.mu.Unlock()
					if source == nil && d.SourcePlayer != 0 {
						// An all-in-one XDJ (XDJ-AZ/XDJ-XZ) hosts its own USB slots on its
						// own IP even when SourcePlayer names an unexposed internal deck.
						if strings.HasPrefix(strings.ToUpper(d.Name), "XDJ-") {
							source = net.ParseIP(d.Address)
						}
					}
					if source == nil && d.SourcePlayer != 0 {
						ready = false
					}
					if source != nil {
						r.observer.Observe(Device{Number: d.SourcePlayer, Address: source.String(), PacketType: 6})
					}
				}
				if ready {
					d = r.observer.Observe(d)
				}
			}
			select {
			case <-r.done:
				return
			default:
			}
			r.observe(d)
		}
	}
}
func (r *exportRun) sendLocked(c *net.UDPConn, b []byte, to *net.UDPAddr) {
	_ = c.SetWriteDeadline(time.Now().Add(10 * time.Millisecond))
	_, _ = c.WriteToUDP(b, to)
}
func (r *exportRun) announceLoop(probe time.Duration) {
	defer r.wg.Done()
	timer := time.NewTimer(probe)
	defer timer.Stop()
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	var statusTicker *time.Ticker
	var statusC <-chan time.Time
	defer func() {
		if statusTicker != nil {
			statusTicker.Stop()
		}
	}()
	syncStatusTicker := func(hasPeers bool) {
		if hasPeers {
			if statusTicker == nil {
				statusTicker = time.NewTicker(200 * time.Millisecond)
				statusC = statusTicker.C
			}
		} else if statusTicker != nil {
			statusTicker.Stop()
			statusTicker = nil
			statusC = nil
		}
	}
	syncStatusTicker(r.hasPeers())
	for {
		select {
		case <-r.done:
			return
		case <-timer.C:
			now := time.Now()
			r.mu.Lock()
			r.probed = true
			r.mounted = r.mountedNowLocked()
			r.chooseLocked(now)
			hasPeers := r.hasLivePeersLocked(now)
			r.mu.Unlock()
			syncStatusTicker(hasPeers)
		case <-statusC:
			syncStatusTicker(r.sendStatus())
			continue
		case <-r.statusWake:
			syncStatusTicker(r.hasPeers())
			continue
		case <-ticker.C:
			now := time.Now()
			r.makeRoom(r.heardAt != nil && now.Sub(time.UnixMilli(r.heardAt.Load())) < 10*time.Second)
			r.mu.Lock()
			old := r.player
			r.mounted = r.mountedNowLocked()
			r.chooseLocked(now)
			r.masterLeftLocked(now)
			changed := old != r.player
			hasPeers := r.hasLivePeersLocked(now)
			r.mu.Unlock()
			syncStatusTicker(hasPeers)
			if changed && r.db != nil {
				r.db.closeClients()
			}
		case <-r.wake:
		}
		// Each send holds the identity lock for at most its 10ms deadline, so a
		// received claim cannot be followed by a queued old-number announcement.
		r.mu.Lock()
		for _, n := range r.players {
			b := r.announcement()
			b[0x24] = n
			r.sendLocked(r.discovery, b, r.announce)
		}
		r.mu.Unlock()
		r.mu.Lock()
		if r.player != 0 && r.driveLocked() {
			r.sendLocked(r.status, r.mediaPacket(), r.media)
		}
		if lib := r.streamedLocked(); r.player != 0 && lib != nil {
			r.sendLocked(r.status, r.streamMediaPacket(lib), r.media)
		}
		r.mu.Unlock()
	}
}

// makeRoom gives a process with one Go processor two more while somebody follows our beats, on the same core of the unit: one for the beats
// and one for the rest beside whatever computes. With one the runtime takes it from a song that is analysed, a long list or the garbage only
// after 10 to 20 ms, and a beat that is due goes out that much late. close and announceLoop call it.
func (r *exportRun) makeRoom(on bool) {
	r.room.Lock()
	defer r.room.Unlock()
	switch {
	case on && !r.roomy && runtime.GOMAXPROCS(0) == 1:
		r.roomy = true
		runtime.GOMAXPROCS(3)
	case !on && r.roomy:
		r.roomy = false
		runtime.GOMAXPROCS(1)
	}
}

// called is what the other players show for us.
func (r *exportRun) called() string {
	if r.name != "" {
		return r.name[:min(len(r.name), 19)]
	}
	return exportName
}

func (r *exportRun) linkPacket(kind byte, length, nameOffset int) []byte {
	b := linkPacket(kind, length, nameOffset)
	clear(b[nameOffset : nameOffset+20])
	copy(b[nameOffset:nameOffset+20], r.called())
	return b
}
func linkPacket(kind byte, length, nameOffset int) []byte {
	b := make([]byte, length)
	copy(b, magic)
	b[10] = kind
	copy(b[nameOffset:nameOffset+20], exportName)
	b[nameOffset+20] = 1
	return b
}
func (r *exportRun) announcement() []byte {
	b := r.linkPacket(6, 0x36, 12)
	b[0x21] = 2
	binary.BigEndian.PutUint16(b[0x22:], 0x36)
	b[0x24], b[0x25] = r.player, 1
	if r.first {
		b[0x25] = 2
	}
	copy(b[0x26:], r.mac)
	copy(b[0x2c:], r.ip.To4())
	b[0x30], b[0x34] = byte(min(len(r.peers)+max(1, len(r.players)), 6)), 1
	// Model code: a CDJ-3000's (dysentery, beat-link). With 00, a legacy player, a
	// CDJ-3000 set to player 5 or 6 shows a warning and drops off the link (#198).
	b[0x35] = 0x64
	return b
}
func (r *exportRun) mediaPacket() []byte {
	b := r.linkPacket(6, 0xc0, 11)
	b[0x21] = r.player
	binary.BigEndian.PutUint16(b[0x22:], 0x9c)
	b[0x27], b[0x2b] = r.player, 3
	u := utf16.Encode([]rune(filepath.Base(cmp.Or(r.root, r.nfs.Root))))
	limit := min(len(u), 31)
	if limit > 0 && u[limit-1] >= 0xd800 && u[limit-1] <= 0xdbff {
		limit--
	}
	for i, n := range u[:limit] {
		binary.BigEndian.PutUint16(b[0x2c+2*i:], n)
	}
	mediaText(b, 0x6c, r.lib.Exported)
	if r.lib.Exported != "" {
		mediaText(b, 0x84, "1000")
	}
	binary.BigEndian.PutUint16(b[0xa6:], uint16(min(len(r.lib.Tracks), 65535)))
	b[0xaa] = 1
	binary.BigEndian.PutUint16(b[0xae:], uint16(min(len(r.lib.Playlists), 65535)))
	binary.BigEndian.PutUint64(b[0xb0:], r.capacity)
	binary.BigEndian.PutUint64(b[0xb8:], r.free)
	return b
}

// mediaText writes a text of a media answer: the name, the day of the export, its version.
func mediaText(b []byte, at int, s string) {
	for i, u := range utf16.Encode([]rune(s)) {
		binary.BigEndian.PutUint16(b[at+2*i:], u)
	}
}

// driveLocked: our player's USB slot holds a drive. Caller holds r.mu.
func (r *exportRun) driveLocked() bool {
	return !r.linkOnly && r.mounted && r.nfs != nil && r.lib != nil
}

// streamedLocked is what our player's SD slot holds, nil: it is empty. Caller holds r.mu.
func (r *exportRun) streamedLocked() *rekordbox.Library {
	if r.streams == nil {
		return nil
	}
	return r.streams.Library()
}

// streamMediaPacket is the media information of the streaming songs. A CDJ-2000nexus says the date of its export and "1000" with it.
func (r *exportRun) streamMediaPacket(lib *rekordbox.Library) []byte {
	b := r.linkPacket(6, 0xc0, 11)
	b[0x21] = r.player
	binary.BigEndian.PutUint16(b[0x22:], 0x9c)
	b[0x27], b[0x2b] = r.player, slotSD
	mediaText(b, 0x2c, StreamFolder)
	mediaText(b, 0x6c, time.Now().Format("2006-01-02"))
	mediaText(b, 0x84, "1000")
	binary.BigEndian.PutUint16(b[0xa6:], uint16(min(len(lib.Tracks), 65535)))
	b[0xaa] = 1
	binary.BigEndian.PutUint16(b[0xae:], uint16(min(len(lib.Playlists), 65535)))
	binary.BigEndian.PutUint64(b[0xb0:], 32<<30)
	return b
}

// Real captures and Beat Link use 0x11c bytes for the extended legacy status
// layout (not 0x110, which is the offset of its final row). Advertise this
// common layout; native CDJ-3000 status extensions are not implemented.
func (r *exportRun) statusPacket() []byte {
	n := r.masterPlayerLocked()
	d := r.deckLocked(n)
	if r.deck.Master && !d.Master {
		d = r.deck // the master deck has no player of its own (a CDJ holds its number): ours speaks for it
	}
	return r.statusFor(n, d, true)
}

// statusFor is player n's status for deck d. Only the unit's status (the master
// deck's player) keeps the master state; our first player has the media.
func (r *exportRun) statusFor(n byte, d ExportDeck, unit bool) []byte {
	b := r.linkPacket(0x0a, 0x11c, 11)
	b[0x20], b[0x21], b[0x24], b[0x26] = 4, n, n, 1
	binary.BigEndian.PutUint16(b[0x22:], uint16(len(b)-0x24))
	b[0x6a], b[0x6b], b[0x6f], b[0x73] = 4, 4, 0, 4             // USB mounted, no SD
	b[0x75] = 1                                                 // LINK available while the exported USB is mounted
	binary.BigEndian.PutUint16(b[0x90:], 0x7fff)                // no loaded track / meaningful master BPM
	copy(b[0x7c:0x80], max(exportFirmware, r.firmware))         // never older than a player on the link (heardLocked)
	b[0x89], b[0x8b], b[0x9f], b[0xcc] = 0x84, 0x7e, 0xff, 0x0f // idle, no master/sync
	// 0xb6 is 1 in real players' status (nexus capture, beat-link); at 0 a CDJ shows
	// "Linked to player with older firmware" whatever 7c-7f say (prolink-go, #198).
	// 0xb7: a CDJ-3000's media presence, the USB bit (we only send while mounted).
	b[0xb6], b[0xb7] = 1, 2
	b[0x74] = 1                                              // which kinds of media the players have, as two CDJ-2000nexus say it (S15b): 1 USB, 2 SD
	if r.linkOnly || r.stay && !r.mounted || n != r.player { // no drive, or a deck's player that is not our first
		b[0x6f], b[0x74], b[0x75], b[0xb7] = 4, 0, 0, 0
	}
	if n == r.player && r.streamedLocked() != nil { // the streaming songs are our SD card
		b[0x73], b[0x75] = 0, 1
		b[0x74] |= 2
		b[0xb7] |= 1
	}
	for _, off := range []int{0x8c, 0x98, 0xc0, 0xc4} {
		binary.BigEndian.PutUint32(b[off:], 0x00100000)
	}
	binary.BigEndian.PutUint16(b[0x92:], 0xffff)
	binary.BigEndian.PutUint32(b[0xa0:], 0xffffffff)
	binary.BigEndian.PutUint16(b[0xa4:], 0x01ff) // no saved cue ahead
	master := false
	if unit {
		now := time.Now()
		r.reclaimMasterLocked(now)
		master = r.masterLocked(now)
		if r.wasMaster && !master {
			r.syncN = max(r.syncN, r.syncMax) + 1 // as a player does when it gives master up
		}
		if r.wasMaster = master; !master {
			r.handoff = 0 // nothing to hand over
		}
	}
	binary.BigEndian.PutUint32(b[0x84:], max(r.syncN, 1))
	song := r.songs[d.File]
	switch {
	case d.Track != 0:
		b[0x28], b[0x29], b[0x2a] = d.Source, d.Slot, d.Type
		binary.BigEndian.PutUint32(b[0x2c:], d.Track)
	case d.File != "" && song != nil:
		b[0x28], b[0x29], b[0x2a] = r.player, song.slot, 1 // our first player has the media
		binary.BigEndian.PutUint32(b[0x2c:], song.id)
	}
	if d.Master || d.Playing || d.Track != 0 || song != nil {
		// The play mode bytes (P1, P2, P3, the activity flag) as players and Beat
		// Link's virtual CDJ send them; ours said "no track loaded" next to the play flag.
		b[0x7b], b[0x9d] = 5, 1
		if d.Playing {
			b[0x89] |= 0x40
			b[0x27], b[0x7b], b[0x8b], b[0x9d] = 1, 3, 0x7a, 9
		}
		if master {
			b[0x89] |= 0x20
			b[0x9e] = 1 // Mm: a master's status has it next to the flag (Sync-Master capture)
			if d.BPM <= 0 {
				b[0x9e] = 2 // master that cannot send tempo and beat (a player's non-rekordbox track): our deck has no beat data
			}
		}
		if d.BPM > 0 {
			binary.BigEndian.PutUint16(b[0x90:], 0x8000)
			binary.BigEndian.PutUint16(b[0x92:], uint16(math.Round(d.BPM*100)))
		}
		if f := 1 + d.Pitch/100; f > 0 {
			rawPitch := uint32(math.Round(0x100000 * f))
			for _, off := range []int{0x8c, 0x98, 0xc0, 0xc4} {
				binary.BigEndian.PutUint32(b[off:], rawPitch)
			}
		}
	}
	if r.handoff != 0 && master {
		b[0x9f] = r.handoff
	}
	if beat, _, _, number, ok := r.beatOf(d, time.Now()); ok {
		b[0xa6] = byte(beat + 1)
		if number > 0 {
			binary.BigEndian.PutUint32(b[0xa0:], number)
		}
	} else if ms, there := d.positionAt(time.Now(), song); there { // paused in the song
		if i, _, on := song.gridAt(ms); on {
			b[0xa6] = byte(song.beats[i].Number)
			binary.BigEndian.PutUint32(b[0xa0:], uint32(i+1))
		}
	}
	r.statusCounter++
	binary.BigEndian.PutUint32(b[0xc8:], r.statusCounter)
	return b
}

// masterLocked: we are tempo master on the link. Engine's deck leads, we have
// not handed master to a player, and one we asked for it has had its time to
// answer. Caller holds r.mu.
func (r *exportRun) masterLocked(now time.Time) bool {
	return r.deck.Master && !r.yielded && !now.Before(r.claimAt)
}

// peerIPsLocked lists the players (and a computer with rekordbox) seen in the last
// 10 s, at most 6. For
// status packets (announced: since when we have a player number), only those
// whose firmware we could have read: a status packet with a lower version than
// the player's own would raise its warning. Caller holds r.mu.
func (r *exportRun) peerIPsLocked(announced ...time.Time) []net.IP {
	peers := make([]net.IP, 0, len(r.peers))
	seen := make(map[string]bool)
	for _, p := range r.peers {
		if len(announced) > 0 && !p.heard && time.Since(p.first) < firmwareWait+max(0, announced[0].Sub(p.first)) {
			continue
		}
		if time.Since(p.seen) <= 10*time.Second && !seen[p.ip.String()] && len(peers) < 6 {
			peers = append(peers, p.ip)
			seen[p.ip.String()] = true
		}
	}
	return peers
}

func (r *exportRun) sendStatus() bool {
	r.mu.Lock()
	now := time.Now()
	r.reclaimMasterLocked(now)
	hasPeers := r.hasLivePeersLocked(now)
	if r.player == 0 {
		r.announced = time.Time{}
		r.mu.Unlock()
		return hasPeers
	}
	if r.announced.IsZero() {
		r.announced = now
	}
	peers := r.peerIPsLocked(r.announced)
	if len(peers) == 0 {
		r.mu.Unlock()
		return hasPeers
	}
	masterPlayer := r.masterPlayerLocked()
	pkts := make([][]byte, 0, max(1, len(r.players)))
	pkts = append(pkts, r.statusPacket())
	for _, n := range r.players {
		if n != masterPlayer {
			pkts = append(pkts, r.statusFor(n, r.deckLocked(n), false))
		}
	}
	conn := r.status
	r.mu.Unlock()

	for _, pkt := range pkts {
		for _, ip := range peers {
			r.sendLocked(conn, pkt, &net.UDPAddr{IP: ip, Port: 50002})
		}
	}
	return hasPeers
}
