package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	mixStateFile = "performance-mix-v1.json"
	mixFileLimit = 2 << 20
	mixMaxID     = 1<<53 - 1 // IDs also cross a JS boundary.
)

// A single lazy worker owns disk I/O. The deck sampler never waits for a
// read, write or sync, nor do recommendations and radar start the worker.
type performanceMixMemory struct {
	mu                      sync.Mutex
	set                     mixSet
	ready, stop, done, wake chan struct{}
	closed, dirty           bool
	// pending covers both queued and in-flight writes. Unlike dirty it
	// goes false after a failed attempt until retry starts.
	pending, persistent bool
	blocked             bool // unreadable existing journal: require an explicit new session
}

func (s *Server) ensurePerformanceMix() <-chan struct{} {
	m := &s.performanceMix
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ready == nil {
		m.ready = make(chan struct{})
		if s.cfg.StateDir == "" || m.closed {
			m.set.reset(time.Now())
			close(m.ready)
		} else {
			m.stop = make(chan struct{})
			m.done = make(chan struct{})
			m.wake = make(chan struct{}, 1)
			go m.run(s.cfg.StateDir)
		}
	}
	return m.ready
}

func (s *Server) closePerformanceMix() {
	m := &s.performanceMix
	m.mu.Lock()
	if !m.closed && m.stop != nil {
		close(m.stop)
	}
	m.closed = true
	done := m.done
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (m *performanceMixMemory) changedLocked() {
	m.persistent = false
	if m.wake == nil || m.blocked || m.dirty && m.pending {
		return
	}
	m.pending, m.dirty = true, true
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func readMixJournal(path string) (mixJournal, bool) {
	var j mixJournal
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return j, true
	}
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > mixFileLimit {
		return j, false
	}
	f, err := os.Open(path)
	if err != nil {
		return j, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, mixFileLimit+1))
	if err != nil || len(data) > mixFileLimit || json.Unmarshal(data, &j) != nil ||
		j.Session <= 0 || j.Session >= mixMaxID || j.Plays == nil || j.Mixes == nil ||
		len(j.Plays) > mixMaxPlays || len(j.Mixes) > mixMaxCards {
		return mixJournal{}, false
	}

	validPoint := func(p mixPoint) bool {
		return p.Deck >= 1 && p.Deck <= 4 && p.Title != "" &&
			p.Title == mixLabel(p.Title, 160) && p.Artist == mixLabel(p.Artist, 112) &&
			p.KeyName == mixLabel(p.KeyName, 24)
	}
	for _, p := range j.Plays {
		if p.ID <= 0 || p.ID >= mixMaxID || !validPoint(p.mixPoint) {
			return mixJournal{}, false
		}
	}
	for _, c := range j.Mixes {
		if c.ID <= 0 || c.ID >= mixMaxID || !validPoint(c.From) || !validPoint(c.To) || len(c.Events) > mixMaxEvents {
			return mixJournal{}, false
		}
		for _, e := range c.Events {
			if e.Kind != mixLabel(e.Kind, 12) || e.Value != mixLabel(e.Value, 48) {
				return mixJournal{}, false
			}
		}
	}
	return j, true
}

func (m *performanceMixMemory) run(dir string) {
	defer close(m.done)
	path := filepath.Join(dir, mixStateFile)
	j, ok := readMixJournal(path)
	m.mu.Lock()
	m.set.reset(time.Now())
	if ok && j.Session != 0 {
		m.set.log = j
		m.set.lastID = max(m.set.lastID, j.Session)
		for _, p := range j.Plays {
			m.set.lastID = max(m.set.lastID, p.ID)
		}
		for _, c := range j.Mixes {
			m.set.lastID = max(m.set.lastID, c.ID)
		}
	}
	m.persistent = ok && j.Session != 0
	m.blocked = !ok
	close(m.ready)
	m.mu.Unlock()
	// Coalesce a play and the handoff that often follows it. Never reset
	// the timer on an edit: even a busy session has a bounded write delay.
	var pending <-chan time.Time
	retry := false
	for {
		select {
		case <-m.wake:
			if pending == nil || retry {
				retry = false
				pending = time.After(3 * time.Second)
			}
		case <-pending:
			pending = nil
			retry = !m.flush(dir, path)
			if retry {
				pending = time.After(time.Minute)
			}
		case <-m.stop:
			m.flush(dir, path)
			return
		}
	}
}

func (m *performanceMixMemory) flush(dir, path string) bool {
	m.mu.Lock()
	if !m.dirty || m.blocked {
		m.mu.Unlock()
		return true
	}
	j := m.set.snapshot()
	m.dirty, m.pending = false, true
	m.mu.Unlock()

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	ok := enc.Encode(j) == nil && buf.Len() <= mixFileLimit && os.MkdirAll(dir, 0700) == nil &&
		writeAtomicTemp(dir, ".performance-mix-*", path, buf.Bytes(), 0600) == nil
	m.mu.Lock()
	// A second edit may have arrived while this snapshot was syncing.
	// Only a successful write of the current version means "saved".
	newer := m.dirty
	m.persistent = ok && !newer
	m.pending = newer
	m.dirty = newer || !ok
	m.mu.Unlock()
	return ok || newer
}

// Only these short-lived views contain deck identifiers. Nothing in
// mixJournal can serialize a volume ID, path, or a network reference.
func (m *mixSet) live(deck int) mixInput {
	if deck < 0 || deck > 4 || time.Since(m.last) > mixFresh {
		return mixInput{}
	}
	if deck != 0 {
		return m.voices[deck].sample
	}
	var best mixInput
	for i := 1; i <= 4; i++ {
		d := m.voices[i].sample
		if d.onAir() {
			return d
		}
		if best.Deck == 0 || d.Playing && !best.Playing {
			best = d
		}
	}
	return best
}

func (d mixInput) state(at int64) deckState {
	if d.Deck == 0 {
		return deckState{}
	}
	// deckState.Slip normally holds a slip timeline in samples. This
	// read-only feed needs only its non-zero transport guard.
	var slip int64
	if d.Slip {
		slip = 1
	}
	return deckState{Deck: d.Deck, Slip: slip, Title: d.Title, Artist: d.Artist, KeyName: d.KeyName, KeyOffset: d.KeyOffset,
		BPM: d.BPM, CurrentBPM: d.CurrentBPM, Pitch: d.Pitch, PositionMS: float64(d.PositionMS), DurationMS: float64(d.DurationMS),
		At: at, Net: d.Net, Loop: d.Loop, Scratch: d.Scratch, SongLoading: d.SongLoading, Playing: d.Playing, Cue: d.Cue, Stems: d.Stems}
}

type radarDeckSample struct {
	streamID   int64
	fileStems  bool
	unanalyzed bool
	state      deckState
	trackID    int64
	uuid       string
	muted      bool
}

// Both decks and their vocal masks must come from the very same frame.
func (s *Server) performanceRadarSnapshot(decks [2]int) (result [2]radarDeckSample) {
	m := &s.performanceMix
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Since(m.set.last) > mixFresh {
		return result
	}
	for i, deck := range decks {
		if deck < 1 || deck > 4 {
			continue
		}
		d := m.set.voices[deck].sample
		result[i] = radarDeckSample{state: d.state(m.set.stamp), trackID: d.TrackID, uuid: d.UUID, streamID: d.StreamID, fileStems: d.FileStems,
			unanalyzed: d.Unanalyzed,
			muted:      d.VocalMuted || (d.Stems && d.Parts != nil && *d.Parts&1 == 0)}
	}
	return result
}

func (s *Server) performanceNextSnapshot(deck int) (d deckState, played, loaded []performanceNextPlayed) {
	m := &s.performanceMix
	m.mu.Lock()
	d = m.set.live(deck).state(m.set.stamp)
	// Peers are live exclusions, not gig entries. Keep them separate even
	// with history disabled or full; neither should affect who is on cue.
	var net [4]string
	if time.Since(m.set.last) <= mixFresh {
		for i := 1; i <= 4; i++ {
			p := m.set.voices[i].sample
			if p.Deck == 0 || p.Deck == d.Deck {
				continue
			}
			net[len(loaded)] = p.Net
			loaded = append(loaded, performanceNextPlayed{Title: p.Title, Artist: p.Artist})
		}
	}
	if m.set.gig {
		plays := m.set.log.Plays
		played = make([]performanceNextPlayed, 0, len(plays))
		for i := len(plays) - 1; i >= 0; i-- {
			p := plays[i]
			played = append(played, performanceNextPlayed{Title: p.Title, Artist: p.Artist})
		}
	}
	m.mu.Unlock()
	for i := range loaded {
		loaded[i].Path = netPathFile(net[i], s.internalDataRoot(), s.mediaRoot())
	}
	return d, played, loaded
}
