package prolink

// SYNC on a deck of ours beside a player that is MASTER. Engine follows its own decks and other units of ours, it knows nothing of a CDJ: a
// deck whose SYNC was on went on at its own tempo (#579). The CDJ says its beat to everybody (0x28) and its pitch with every status and
// position. Here is where that beat is now, how far our deck is from it, and what the deck has to do to be on it.

import (
	"math"
	"strings"
	"time"
)

// A player number can be reused; it alone does not identify a source of tempo.
type leadPeer struct{ address, name string }

// leadLine is where a player is in its bar, from its beat packets.
type leadLine struct {
	at      time.Time // the player was there
	pos     float64   // beats into the bar, 0..4
	bpm     float64   // the tempo that is heard
	track   float64   // the song's own
	beat    time.Time // when its last beat came
	agreed  int       // beats in a row that were where the line said
	strange int       // and those that were not
	peer    leadPeer  // the source of the beats, not just its player number
}

const (
	leadSure  = 3    // so many beats before the line counts
	leadApart = 25.0 // ms: a beat that is further from the line is not from the same run
)

func (l *leadLine) carry(now time.Time) {
	if d := now.Sub(l.at); d > 0 {
		l.pos = math.Mod(l.pos+d.Seconds()*l.bpm/60, 4)
		l.at = now
	}
}

// pitched takes a new pitch between two beats.
func (l *leadLine) pitched(now time.Time, pitch float64) {
	if bpm := l.track * (1 + pitch/100); bpm > 0 {
		l.carry(now)
		l.bpm = bpm
	}
}

// heard takes a beat packet: beat inBar (0..3) of the bar begins now.
func (l *leadLine) heard(now time.Time, inBar int, track, pitch float64) {
	bpm := track * (1 + pitch/100)
	if bpm <= 0 {
		return
	}
	l.carry(now)
	off := around(l.pos-float64(inBar), 4)
	fresh := l.agreed > 0 && now.Sub(l.beat).Seconds() < 2.5*60/l.bpm
	l.track, l.bpm, l.beat = track, bpm, now
	if ms := off * 60000 / bpm; !fresh || math.Abs(ms) > leadApart {
		if l.strange++; fresh && l.strange < 2 && l.agreed >= leadSure {
			return // a single one that is late: the next one tells
		}
		*l = leadLine{at: now, pos: float64(inBar), bpm: bpm, track: track, beat: now, agreed: 1, peer: l.peer}
		return
	}
	// A packet can be late, never early: one that comes before the line says more than one behind it.
	take := 0.15
	if off < 0 {
		take = 0.4
	}
	l.strange, l.agreed = 0, l.agreed+1
	l.pos = math.Mod(l.pos-off*max(take, 1/float64(l.agreed))+4, 4)
}

// beatIn is where the player is in its bar at now; not known before it has said a few beats, nor when it says none any more.
func (l *leadLine) beatIn(now time.Time) (pos float64, ok bool) {
	if l == nil || l.agreed < leadSure || l.bpm <= 0 || now.Sub(l.beat).Seconds() > 2.5*60/l.bpm {
		return 0, false
	}
	return math.Mod(l.pos+max(0, now.Sub(l.at).Seconds())*l.bpm/60, 4), true
}

// around is v in the middle of a ring that is n long: -n/2 <= v < n/2.
func around(v, n float64) float64 {
	v = math.Mod(v, n)
	switch {
	case v >= n/2:
		v -= n
	case v < -n/2:
		v += n
	}
	return v
}

// leadHeard takes a beat or a position of another player. Units of ours keep each other's beat through Engine.
func (r *exportRun) leadHeard(d Device) {
	if strings.HasPrefix(d.Name, "EngineX") {
		return
	}
	peer := leadPeer{address: d.Address, name: d.Name}
	r.mu.Lock()
	defer r.mu.Unlock()
	if at := r.masters[d.Number]; !at.IsZero() && d.LastSeen.Sub(at) < time.Second && r.leadMasters[d.Number] != peer {
		return // a late beat or position from the old owner must not replace the new master's line
	}
	l := r.leads[d.Number]
	if l != nil && l.peer != peer {
		l = nil
	}
	switch {
	case d.PacketType == 0x0b && l != nil:
		l.pitched(d.LastSeen, d.Pitch)
	case d.PacketType == 0x28 && d.BeatInBar != 0 && d.BPM*(1+d.Pitch/100) > 0: // it does not know every song's tempo: without one there is nothing to follow
		if l == nil {
			l = &leadLine{peer: peer}
			if r.leads == nil {
				r.leads = map[byte]*leadLine{}
			}
			r.leads[d.Number] = l
		}
		l.heard(d.LastSeen, int(d.BeatInBar-1), d.BPM, d.Pitch)
	}
}

// Stand is a deck of ours beside the player that is MASTER.
type Stand struct {
	Player     byte
	Name       string  // of that player: CDJ-3000
	BPM, Beat  float64 // the player's: its tempo as it is heard and its place in the bar, 0..4
	BeatKnown  bool
	Track      float64 // our song's own tempo
	Place      float64 // our place in the bar, 0..4
	PlaceSaid  bool
	PlaceKnown bool // and it can be relied on: not in the first moment after PLAY, a load or a jump
}

// Beside says how our deck that is Engine's master stands beside the player that is MASTER; false when no other maker's player is.
func (e *Exporter) Beside(now time.Time) (Stand, bool) {
	e.mu.Lock()
	r := e.run
	e.mu.Unlock()
	if r == nil {
		return Stand{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var lead *leadLine
	var s Stand
	for n, at := range r.masters {
		if l := r.leads[n]; l != nil && l.peer == r.leadMasters[n] && now.Sub(at) < time.Second && (lead == nil || l.beat.After(lead.beat)) {
			lead, s.Player = l, n
		}
	}
	d := r.deck
	if lead == nil || !d.Master || d.BPM <= 0 || r.masterLocked(now) { // and never while MASTER is ours: that player follows us
		return Stand{}, false
	}
	if now.Before(d.At) { // a report says when its place is heard, a few ms from now
		now = d.At
	}
	s.Name, s.BPM, s.Track = lead.peer.name, lead.bpm, d.BPM
	s.Beat, s.BeatKnown = lead.beatIn(now)
	known := !d.unsure(now)
	d.KnownFrom, d.KnownUntil = time.Time{}, time.Time{}
	if inBar, frac, _, _, ok := r.beatOf(d, now); ok {
		s.Place, s.PlaceSaid, s.PlaceKnown = float64(inBar)+frac, true, known
	}
	return s, true
}

// Follower keeps a deck of ours with the player that is MASTER.
type Follower struct {
	player byte
	at     time.Time // the last step
	off    float64   // ms our deck is ahead of the beat, as far as we can tell
	seen   int       // reports it is made of
	pull   float64   // % the tempo is off to bring the beat back
	apart  int       // reports in a row that say something else
	far    int       // reports in a row that put it far away
	wait   time.Time // it was moved: until then its new place is not known yet
	starts bool
}

// Start: the deck begins to play with this report. It stood until now, so its place is what the report says, and it goes to the beat at
// once. Later on the place is known only after half a second, and until then it would play beside the beat.
func (f *Follower) Start() { f.starts = true }

const (
	followJump  = 35.0 // ms: from there on the deck jumps to the beat, as Engine's own SYNC lets it
	followStart = 10.0 // ms: and at PLAY from there on
	followFar   = 2    // reports that have to say so
	followFrom  = 4.0  // ms: less is left alone, so that the tempo on the screen stands still
	followTo    = 0.8  // ms: and what is more is brought down to that
	followPull  = 0.06 // % of tempo for each ms: half of it is gone after a good second
	followMost  = 0.8  // % of tempo
	// A single report is up to 10 ms wrong, and so are its neighbours: Engine's place is read by the screen, now and then. The deck itself keeps
	// its distance, apart from what we do about it. So the distance is the middle of the last seconds, and moved on by our own pull.
	followEven  = 2.5                     // s
	followSure  = 6                       // reports before anything is done about it
	followApart = 12.0                    // ms: reports that are so far from it
	followAnew  = 5                       // and so many of them in a row: the CDJ's tempo moved, or a hand did
	followAgain = 1500 * time.Millisecond // so long after a jump there is no other
)

// Pull is how much of the pitch that Step said is there to bring the beat back, in %. Without the player it has no place in the tempo.
func (f *Follower) Pull() float64 { return f.pull }

// Step says at which pitch (in %) the deck has to play now, and how far (in ms of the song) it has to jump, 0: not at all. beat: its beat
// counts, not the tempo alone; bar: and its place in the bar too.
func (f *Follower) Step(now time.Time, s Stand, beat, bar bool) (pitch, jump float64) {
	if f.player != s.Player {
		*f = Follower{player: s.Player, starts: f.starts}
	}
	// A song of half or twice the tempo stays that, as Engine does it.
	times, best := 1.0, math.Inf(1)
	for _, m := range []float64{1, 0.5, 2, 0.25, 4} {
		if d := math.Abs(s.BPM-s.Track*m) / (s.Track * m); d < best {
			times, best = m, d
		}
	}
	bpm := s.BPM / times
	pitch = (bpm/s.Track - 1) * 100
	since := now.Sub(f.at).Seconds()
	f.at = now
	starts := f.starts && s.PlaceSaid
	f.starts = false
	if !beat || !s.BeatKnown || !s.PlaceKnown && !starts {
		f.seen, f.pull, f.far = 0, 0, 0
		return pitch, 0
	}
	ring := 1.0
	switch {
	case bar && times <= 1:
		ring = 4
	case bar:
		ring = 4 / times
	case times > 1:
		ring = 1 / times // on one of the player's beats that lie between ours
	}
	off := around(s.Place-s.Beat/times, ring) * 60000 / bpm
	if starts {
		if f.seen, f.pull, f.far = 0, 0, 0; math.Abs(off) > followStart {
			f.wait = now.Add(followAgain)
			return pitch, -off * (1 + pitch/100)
		}
		return pitch, 0
	}
	if math.Abs(off) > followJump {
		if f.far++; f.far >= followFar && !now.Before(f.wait) {
			f.far, f.seen, f.pull, f.wait = 0, 0, 0, now.Add(followAgain)
			return pitch, -off * (1 + pitch/100)
		}
		return pitch, 0
	}
	f.far = 0
	f.off += f.pull * 10 * since // 1 % is 10 ms a second
	if math.Abs(off-f.off) < followApart {
		f.apart = 0
	} else if f.apart++; f.apart >= followAnew {
		f.seen, f.apart = 0, 0
	}
	if f.seen++; f.seen == 1 {
		f.off = 0
	}
	f.off += (off - f.off) * max(1/float64(f.seen), 1-math.Exp(-since/followEven))
	switch far := math.Abs(f.off); {
	case f.seen < followSure || far < followTo:
		f.pull = 0
	case far > followFrom || f.pull != 0:
		f.pull = -min(max(f.off*followPull, -followMost), followMost)
	}
	return pitch + f.pull, 0
}
