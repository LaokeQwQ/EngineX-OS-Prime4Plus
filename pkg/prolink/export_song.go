package prolink

// The songs on our decks as another player sees them. A player that shows our song (its title, its waveform beside the player's
// own, the place in it) takes four things from us: our status names the song as one of a player's medium, that player's library
// answers for it (dbserver), the position packets say where it is, and the beat packets when the next beat comes. We name a song
// only when it is in the library we hand out, by its file: never a song that merely looks the same.

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// exportSong is a song of ours that a deck has loaded.
type exportSong struct {
	slot  byte
	id    uint32
	beats []rekordbox.Beat // on rekordbox's timeline of the file; nil until read, or without a grid
	shift float64          // ms that a place on that timeline is later than on Engine's
	ms    uint32           // how long it is
}

// songKey is a path on a medium whatever its case and the way its accents are written: a stick's library and its files differ there.
func songKey(rel string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.ToLower(norm.NFC.String(strings.Trim(filepath.ToSlash(rel), "/")))))
	return h.Sum64()
}

// songLocked is the song in the file a deck plays, nil when we do not hand it out. Its grid is read beside, once. Caller holds r.mu.
func (r *exportRun) songLocked(file string) *exportSong {
	if file == "" {
		return nil
	}
	streamed := r.streamedLocked()
	if streamed != r.songsStreamed { // a song that was not among them can be there now: it was fetched for the deck that plays it
		r.songsStreamed = streamed
		for f, s := range r.songs {
			if s == nil {
				delete(r.songs, f)
			}
		}
	}
	if s, known := r.songs[file]; known {
		return s
	}
	var s *exportSong
	if r.root != "" && r.driveLocked() {
		if rel, err := filepath.Rel(r.root, file); err == nil && filepath.IsLocal(rel) {
			if id := r.byFile[songKey(rel)]; id != 0 {
				s = &exportSong{slot: slotUSB, id: id}
			}
		}
	}
	if s == nil {
		if of, ok := r.streams.(interface{ SongOf(file string) uint32 }); ok {
			if id := of.SongOf(file); id != 0 && streamed != nil {
				s = &exportSong{slot: slotSD, id: id}
			}
		}
	}
	if len(r.songs) >= 32 {
		clear(r.songs)
	}
	if r.songs == nil {
		r.songs = map[string]*exportSong{}
	}
	r.songs[file] = s
	if s == nil || r.db == nil {
		return s
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.readSong(file, s)
	}()
	return s
}

// readSong reads what a song's analysis says: the grid for our beats, and all of it for the players that will ask, so that their
// answers come from memory when the stick is gone.
func (r *exportRun) readSong(file string, s *exportSong) {
	a, t := r.db.hold(s.slot, s.id)
	shift := 0.0
	switch strings.ToLower(filepath.Ext(file)) {
	case ".mp3", ".m4a", ".mp4", ".aac":
		if info, err := compat.AudioHeader(file); err == nil && info.SampleRate > 0 {
			shift = rekordboxShift(file) * 1000 / float64(info.SampleRate)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s.shift, s.ms = shift, uint32(max(0, min(t.Duration*1000, math.MaxUint32)))
	if a != nil {
		s.beats = a.Beats
		if n := len(a.Beats); n > 0 && s.ms == 0 {
			s.ms = a.Beats[n-1].TimeMS
		}
	}
}

// refreshSongs forgets which song is which: the library changed. Caller holds r.mu.
func (r *exportRun) refreshSongsLocked() { r.songs = nil }

// unsure: the deck plays, and where it is is not known well enough now.
func (d ExportDeck) unsure(now time.Time) bool {
	return d.Playing && (now.Before(d.KnownFrom) || !d.KnownUntil.IsZero() && now.After(d.KnownUntil))
}

// soon: its place will count in a moment, without another word from the deck.
func (d ExportDeck) soon(now time.Time) bool { return d.Playing && now.Before(d.KnownFrom) }

// positionAt is where a deck is in its song at now, in ms on rekordbox's timeline; ok false when it did not say.
func (d ExportDeck) positionAt(now time.Time, s *exportSong) (ms float64, ok bool) {
	if s == nil || d.unsure(now) || d.At.IsZero() || d.PositionMS < 0 || now.Sub(d.At) > 2*time.Second && d.Playing {
		return 0, false
	}
	ms = d.PositionMS
	if since := now.Sub(d.At); d.Playing && since > 0 {
		ms += since.Seconds() * 1000 * (1 + d.Pitch/100)
	}
	return ms + s.shift, true
}

// gridAt is the beat of the song's grid at ms: its place in the list (0 is the first), the ms since it began, and false before the
// first beat or without a grid.
func (s *exportSong) gridAt(ms float64) (i int, since float64, ok bool) {
	if s == nil || len(s.beats) < 2 {
		return 0, 0, false
	}
	i = sort.Search(len(s.beats), func(i int) bool { return float64(s.beats[i].TimeMS) > ms }) - 1
	if i < 0 {
		return 0, 0, false
	}
	return i, ms - float64(s.beats[i].TimeMS), true
}

// beatOf is how deck d stands at now: the beat in the bar (0..3), how far into it (0..1), and the times to the beats that a beat
// packet names (next, second, next bar, fourth, second bar, eighth), in ms of the song at normal speed: a player multiplies them
// with the pitch in the same packet (dysentery, "Beat Packets"). number counts the song's beats from 1, 0 without its grid.
func (r *exportRun) beatOf(d ExportDeck, now time.Time) (inBar int, frac float64, next [6]float64, number uint32, ok bool) {
	if !d.Playing || d.unsure(now) || d.BPM <= 0 {
		return 0, 0, next, 0, false
	}
	if s := r.songs[d.File]; d.File != "" {
		if ms, known := d.positionAt(now, s); known {
			if i, since, on := s.gridAt(ms); on {
				beats, last := s.beats, len(s.beats)-1
				step := 60000 / d.BPM
				at := func(n int) float64 { // the n-th beat from here; behind the end of the grid it goes on as it was
					if i+n <= last {
						return float64(beats[i+n].TimeMS) - ms
					}
					return float64(beats[last].TimeMS) - ms + float64(i+n-last)*step
				}
				inBar = int(beats[i].Number+3) % 4
				toBar := 4 - inBar
				for k, n := range []int{1, 2, toBar, 4, toBar + 4, 8} {
					next[k] = max(0, at(n))
				}
				if whole := since + at(1); whole > 0 {
					frac = min(since/whole, 1)
				}
				return inBar, frac, next, uint32(i + 1), true
			}
		}
	}
	// Without a grid of the song: Engine's own beat, which goes on at the deck's tempo.
	since := now.Sub(d.At)
	if d.At.IsZero() || d.Beat < -1 || since > 2*time.Second {
		return 0, 0, next, 0, false
	}
	pos := d.Beat + max(0, since.Seconds())*d.BPM*(1+d.Pitch/100)/60
	whole := math.Floor(pos)
	inBar, frac = (int(whole)%4+4)%4, pos-whole
	step := 60000 / d.BPM
	for k, n := range []int{1, 2, 4 - inBar, 4, 8 - inBar, 8} {
		next[k] = (float64(n) - frac) * step
	}
	return inBar, frac, next, 0, true
}

// positionPacket is a CDJ-3000's absolute position (0x0b, every 30 ms while a song is loaded): the song's length, the place in it, the
// pitch and the tempo heard.
func (r *exportRun) positionPacket(n byte, d ExportDeck, now time.Time) []byte {
	s := r.songs[d.File]
	ms, ok := d.positionAt(now, s)
	if !ok || s.ms == 0 {
		return nil
	}
	b := r.linkPacket(0x0b, 0x3c, 11)
	b[0x20], b[0x21] = 2, n
	binary.BigEndian.PutUint16(b[0x22:], 0x18)
	binary.BigEndian.PutUint32(b[0x24:], s.ms/1000)
	binary.BigEndian.PutUint32(b[0x28:], uint32(max(0, min(ms, float64(s.ms)))))
	binary.BigEndian.PutUint32(b[0x2c:], uint32(int32(math.Round(d.Pitch*100))))
	tempo := uint32(0xffffffff)
	if d.BPM > 0 {
		tempo = uint32(math.Round(d.BPM * (1 + d.Pitch/100) * 10))
	}
	binary.BigEndian.PutUint32(b[0x38:], tempo)
	return b
}

// positionLoop sends the position packets, only while a CDJ-3000 or a newer player is there and a deck has a song that we name. The
// older players do not know them.
func (r *exportRun) positionLoop() {
	defer r.wg.Done()
	const every = 30 * time.Millisecond
	fast := time.NewTicker(every)
	defer fast.Stop()
	idle := false
	for {
		select {
		case <-r.done:
			return
		case <-r.positionWake:
			if idle {
				fast.Reset(every)
				idle = false
			}
		case <-fast.C:
		}
		now := time.Now()
		r.mu.Lock()
		sent := false
		for _, ip := range r.positionPeersLocked(now) {
			for _, n := range r.players {
				sent = sent || r.spokenLocked(n).soon(now) // nothing goes out, and it is not over
				if b := r.positionPacket(n, r.spokenLocked(n), now); b != nil {
					r.sendLocked(r.beatConn(), b, &net.UDPAddr{IP: ip, Port: 50001})
					sent = true
				}
			}
		}
		r.mu.Unlock()
		if !sent && !idle {
			fast.Stop() // parked until a deck reports or a player comes
			idle = true
		}
	}
}

// positionPeersLocked are the players that read position packets. Caller holds r.mu.
func (r *exportRun) positionPeersLocked(now time.Time) []net.IP {
	var out []net.IP
	seen := map[string]bool{}
	for _, p := range r.peers {
		if p.sixPlayer && now.Sub(p.seen) <= 10*time.Second && !seen[p.ip.String()] && !strings.HasPrefix(p.name, "EngineX") {
			seen[p.ip.String()] = true
			out = append(out, p.ip)
		}
	}
	return out
}

func (r *exportRun) wakePosition() {
	select {
	case r.positionWake <- struct{}{}:
	default:
	}
}

// spokenLocked is the deck player n speaks for: its own, and the unit's master deck where that has no player of its own (a CDJ holds
// its number). Caller holds r.mu.
func (r *exportRun) spokenLocked(n byte) ExportDeck {
	d := r.deckLocked(n)
	if n == r.masterPlayerLocked() && r.deck.Master && !d.Master {
		return r.deck
	}
	return d
}

// SetUnit is SetDeck for a unit that is one player on the link whatever its decks are: the Stock layout of a player, an all-in-one. d
// is the deck it speaks for. Its number stays what it was.
//
// Tempo master: on such a unit nothing shows the other players' decks to Engine, so Engine's own master is only ever one of ours. It
// is the link's master when nobody else is, as a CDJ that starts to play while there is none. pressed: the DJ pressed MASTER on one
// of our decks; that asks the player that has it for it. A deck of ours that merely starts to play never takes it away from a CDJ.
func (e *Exporter) SetUnit(d ExportDeck, pressed bool) {
	e.mu.Lock()
	r := e.run
	e.mu.Unlock()
	var ask []net.IP
	if r != nil && d.Master {
		r.mu.Lock()
		now := time.Now()
		held := r.peerMasterLocked(now)
		switch {
		case held && pressed:
			for ip := range r.masterIPsLocked(now) {
				ask = append(ask, net.ParseIP(ip))
			}
		case held && !r.wasMaster && !now.Before(r.askUntil) && now.Sub(r.granted) > masterWait:
			r.yielded = true
		case !held && r.yielded && d.Playing && r.handoff == 0:
			r.yielded, r.bySilence = false, true
		}
		r.mu.Unlock()
	}
	e.SetDeck(d)
	for _, ip := range ask {
		_ = e.RequestMaster(ip)
	}
	if pressed && len(ask) == 0 && d.Master {
		e.ClaimMaster()
	}
}

// LeaveMaster leaves the tempo master with the player that has it: a deck of ours has become Engine's master by itself, nobody pressed
// MASTER. It is ours when that player lets go of it.
func (e *Exporter) LeaveMaster() {
	e.mu.Lock()
	r := e.run
	e.mu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if now := time.Now(); r.peerMasterLocked(now) && now.Sub(r.granted) > masterWait {
		r.yielded, r.askUntil = true, time.Time{}
	}
}

// masterIPsLocked are the addresses of the players that say they are tempo master. Caller holds r.mu.
func (r *exportRun) masterIPsLocked(now time.Time) map[string]bool {
	out := map[string]bool{}
	for _, p := range r.peers {
		if at, ok := r.masters[p.number]; ok && now.Sub(at) < time.Second && !strings.HasPrefix(p.name, "EngineX") {
			out[p.ip.String()] = true
		}
	}
	return out
}

// HasPlayers reports whether another maker's player (or a computer with rekordbox) is on the link: somebody who wants to know what our
// decks do. It takes no lock that a start or stop of the export holds.
func (e *Exporter) HasPlayers() bool {
	return time.Since(time.UnixMilli(e.heardAt.Load())) < 10*time.Second
}
