package webui

// PRIME 4+ performance memory is deliberately separate from the general
// playback history: only a song heard through the mixer's main bus counts.
// Capture the small, observable picture, not a recording or a command replay.

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"golang.org/x/text/unicode/norm"
)

const (
	mixMinPlay    = 8 * time.Second
	mixMaxGap     = 3 * time.Second
	mixFresh      = 5 * time.Second
	mixMinOverlap = time.Second
	mixMaxPlays   = 256
	mixMaxCards   = 128
	mixMaxEvents  = 24
)

// Keep in sync with the small, in-memory row index in performance_mix.qml.
// Do not group every song that happens to have the same title. Neither a
// cue's TrackId nor a provider URL belongs in persisted or exported data.
var mixVersionSuffix = lazyre.New(`(?i)(?:\s*[\[(]|\s+[-–—]\s+)[^\[\]()]*\b(?:remix|mix|edit|extended|version|bootleg|dub|instrumental|acapella|rework|remaster(?:ed)?)\b[^\[\]()]*[\])]?$`)

func mixNameKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(norm.NFC.String(s)), " "))
}

func performanceMixTrack(title, artist string) string {
	t := mixNameKey(title)
	if t == "" {
		return ""
	}
	return mixNameKey(artist) + "\x1f" + t
}

func performanceMixFamily(title, artist string) string {
	a, t := mixNameKey(artist), mixNameKey(title)
	if a == "" || t == "" {
		return ""
	}
	if base := strings.TrimSpace(mixVersionSuffix.ReplaceAllString(t, "")); base != "" {
		t = base
	}
	return a + "\x1f" + t
}

func performanceMixArtist(artist string) string { return mixNameKey(artist) }

// A track can lack tags; never substitute a path or a streaming token.
var mixSecret = lazyre.New(`(?i)(?:token|secret|key|signature|password|auth)\s*=`)

func mixLabel(s string, limit int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") || strings.HasPrefix(s, "/") || strings.Contains(s, `\`) ||
		strings.Contains(s, "=") && (strings.ContainsAny(s, "?#") || mixSecret.MatchString(s)) ||
		strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return ""
	}
	if len(s) <= limit {
		return s
	}
	for !utf8.RuneStart(s[limit]) {
		limit--
	}
	return strings.Clone(strings.TrimSpace(s[:limit]))
}

// mixPoint is the only deck metadata saved. Its BPM is the playing tempo,
// not the file's native BPM; keyName is what that deck actually displayed.
type mixPoint struct {
	Deck       int     `json:"deck"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	KeyName    string  `json:"keyName"`
	BPM        float64 `json:"bpm"`
	KeyOffset  int     `json:"keyOffset"`
	PositionMS int64   `json:"positionMs"`
}

type mixPlay struct {
	ID int64 `json:"id"`
	At int64 `json:"at"`
	mixPoint
}

type mixAction struct {
	MS    int64  `json:"ms"`
	Deck  int    `json:"deck"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type mixCard struct {
	ID          int64       `json:"id"`
	At          int64       `json:"at"`
	From        mixPoint    `json:"from"`
	To          mixPoint    `json:"to"`
	FromEndMS   int64       `json:"fromEndMs"`
	ToEndMS     int64       `json:"toEndMs"`
	DurationMS  int64       `json:"durationMs"`
	Bars        float64     `json:"bars"`
	RecordingMS *int64      `json:"recordingMs,omitempty"`
	Events      []mixAction `json:"events"`
}

type mixJournal struct {
	Session int64     `json:"session"`
	Plays   []mixPlay `json:"plays"`
	Mixes   []mixCard `json:"mixes"`
}

// A transient sample for a loaded local deck. Net is a local Engine Link
// reference only. Unlike deckState, this intentionally cannot take remote
// assets, cue arrays, paths or arbitrary debugging data.
type mixInput struct {
	mixPoint
	CurrentBPM  float64 `json:"currentBpm"`
	DurationMS  int64   `json:"durationMs"`
	Pitch       float64 `json:"pitch"`
	Playing     bool    `json:"playing"`
	Audible     bool    `json:"audible"`
	Cue         bool    `json:"cue"`
	Scratch     bool    `json:"scratch"`
	SongLoading bool    `json:"songLoading"`
	Slip        bool    `json:"slip"`
	Loop        bool    `json:"loop"`
	Stems       bool    `json:"stems"`
	Parts       *int    `json:"parts"`
	FX          string  `json:"fx"`
	Roll        string  `json:"roll"`
	TrackID     int64   `json:"trackId"`
	UUID        string  `json:"uuid"`
	Net         string  `json:"net"`
	// Transient witnesses only. Never retain a URL or put these in the journal.
	StreamID   int64 `json:"streamId,omitempty"`
	FileStems  bool  `json:"fileStems,omitempty"`
	Unanalyzed bool  `json:"unanalyzed,omitempty"`
	VocalMuted bool  `json:"vocalMuted,omitempty"` // vocal known, other parts still loading
}

type mixFeed struct {
	At          int64      `json:"at"`
	Mix         bool       `json:"mix"`
	Gig         bool       `json:"gig"`
	Revision    int64      `json:"rev"`
	RecordingMS *int64     `json:"recordingMs"`
	Decks       []mixInput `json:"decks"`
}

func (d mixInput) onAir() bool {
	return d.Audible && d.Playing && !d.Cue && !d.Scratch && !d.SongLoading && d.Title != "" &&
		(!d.Stems || d.Parts == nil || *d.Parts != 0)
}

func (d mixInput) point() mixPoint {
	p := d.mixPoint
	p.BPM = deckEffectiveBPM(deckState{BPM: d.BPM, CurrentBPM: d.CurrentBPM, Pitch: d.Pitch})
	return p
}

func (d mixInput) sameSong(prev mixInput) bool {
	return d.Deck == prev.Deck && d.Title == prev.Title && d.Artist == prev.Artist &&
		(d.TrackID == 0 || prev.TrackID == 0 || d.TrackID == prev.TrackID) &&
		(d.UUID == "" || prev.UUID == "" || d.UUID == prev.UUID) &&
		(d.Net == "" || prev.Net == "" || d.Net == prev.Net) &&
		(d.StreamID == 0 || prev.StreamID == 0 || d.StreamID == prev.StreamID)
}

func (d mixInput) seek(prev mixInput, gap time.Duration) bool {
	if prev.Loop || d.Loop || !prev.Playing || !d.Playing {
		return false
	}
	speed := 1 + d.Pitch/100
	advance := float64(d.PositionMS - prev.PositionMS)
	// With a half-second sample there is some display and scheduling jitter.
	return math.Abs(advance-speed*float64(gap.Milliseconds())) > 1000
}

type mixVoice struct {
	sample              mixInput
	since, heard, moved time.Time
	start               mixPoint
	counted             bool
}

func (v mixVoice) qualified(now time.Time) bool {
	return !v.since.IsZero() && now.Sub(v.since) >= mixMinPlay
}

type mixTransition struct {
	card           mixCard
	started, ended time.Time
	beats          float64
	noTempo        bool
}

func (t *mixTransition) note(ms int64, before, d mixInput) {
	event := func(kind, value string) {
		if len(t.card.Events) < mixMaxEvents {
			t.card.Events = append(t.card.Events, mixAction{MS: ms, Deck: d.Deck, Kind: kind, Value: value})
		}
	}
	if before.KeyOffset != d.KeyOffset {
		event("key", strconv.Itoa(d.KeyOffset))
	}
	if before.Loop != d.Loop {
		event("loop", strconv.FormatBool(d.Loop))
	}
	if before.Stems != d.Stems {
		event("stems", strconv.FormatBool(d.Stems))
	}
	if d.Parts != nil && (before.Parts == nil || *before.Parts != *d.Parts) {
		event("parts", strconv.Itoa(*d.Parts))
	}
	if before.Roll != d.Roll {
		event("roll", d.Roll)
	}
	if before.FX != d.FX {
		event("fx", d.FX)
	}
}

// Per-session state: use a fixed upper bound of six simultaneous overlaps,
// not a time series of PCM or a stream of every fader movement.
type mixSet struct {
	log      mixJournal
	lastID   int64
	revision int64
	last     time.Time
	stamp    int64
	gig      bool
	voices   [5]mixVoice
	pairs    [5][5]*mixTransition
}

func (m *mixSet) id(at time.Time) int64 {
	m.lastID = max(m.lastID+1, at.UnixMilli())
	return m.lastID
}

func (m *mixSet) reset(now time.Time) {
	m.log = mixJournal{Session: m.id(now), Plays: []mixPlay{}, Mixes: []mixCard{}}
	m.revision = max(m.revision+1, now.UnixMilli())
	m.voices = [5]mixVoice{}
	m.pairs = [5][5]*mixTransition{}
}

// Records are immutable once appended. A writer can copy the slices and
// serialize them outside the observation lock.
func (m *mixSet) snapshot() mixJournal {
	return mixJournal{Session: m.log.Session, Plays: slices.Clone(m.log.Plays), Mixes: slices.Clone(m.log.Mixes)}
}

func (m *mixSet) observe(f mixFeed, now time.Time) bool {
	gap := now.Sub(m.last)
	if gap < 0 || gap > mixMaxGap || f.At <= m.stamp || f.At-m.stamp > mixMaxGap.Milliseconds() {
		// Losing the UI briefly breaks an overlap, but is not a new play
		// if the same song is still loaded when the sampler resumes.
		for i, v := range m.voices {
			m.voices[i] = mixVoice{sample: v.sample, counted: v.counted, moved: now}
		}
		m.pairs = [5][5]*mixTransition{}
	}
	m.last, m.stamp, m.gig = now, f.At, f.Gig
	var current [5]mixInput
	for _, d := range f.Decks {
		current[d.Deck] = d
	}
	dirty := false
	var started, jumped [5]bool
	var prior [5]mixInput
	for i := 1; i <= 4; i++ {
		v, d := &m.voices[i], current[i]
		prev := v.sample
		prior[i] = prev
		same := d.sameSong(prev)
		if !same {
			v.counted = false
		}
		air := d.onAir()
		if !same || !air || d.Loop || d.PositionMS != prev.PositionMS {
			v.moved = now
		}
		// A stalled stream can keep PlayState high. A stationary loop may
		// also land on the same sample each tick, so explicitly exempt it.
		stalled := air && now.Sub(v.moved) >= 2*time.Second
		jumped[i] = stalled || same && d.seek(prev, gap)
		if !air || !same || jumped[i] {
			v.since = time.Time{}
		}
		if !f.Gig || v.since.IsZero() {
			v.heard = time.Time{}
		}
		v.sample = d
		if !air || stalled {
			continue
		}
		if v.since.IsZero() {
			v.since = now
			started[i] = !jumped[i]
		}
		// Gig memory may be enabled mid-song. Never backdate a play to
		// samples that were collected only for the live assistants.
		if !f.Gig || v.counted {
			continue
		}
		if v.heard.IsZero() {
			v.heard, v.start = now, d.point()
		}
		if now.Sub(v.heard) >= mixMinPlay {
			v.counted = true
			if len(m.log.Plays) >= mixMaxPlays {
				m.log.Plays = slices.Delete(m.log.Plays, 0, 1)
			}
			m.log.Plays = append(m.log.Plays, mixPlay{ID: m.id(now), At: v.heard.UnixMilli(), mixPoint: v.start})
			m.revision++
			dirty = true
		}
	}
	if !f.Mix {
		m.pairs = [5][5]*mixTransition{}
		return dirty
	}
	for i := 1; i <= 4; i++ {
		a := m.voices[i]
		for j := 1; j <= 4; j++ {
			if i == j {
				continue
			}
			b := m.voices[j]
			t := m.pairs[i][j]
			if t == nil {
				if !started[j] || !a.qualified(now) || (a.sample.Title == b.sample.Title && a.sample.Artist == b.sample.Artist) {
					continue
				}
				t = &mixTransition{card: mixCard{At: f.At, From: a.sample.point(), To: b.sample.point(),
					RecordingMS: f.RecordingMS, Events: []mixAction{}}, started: now}
				t.note(0, mixInput{}, a.sample)
				t.note(0, mixInput{}, b.sample)
				m.pairs[i][j] = t
				continue
			}
			// B dropped out first, an abrupt seek, or a second incoming
			// track replaced it: this was not a clean A -> B handoff.
			if b.since != t.started || jumped[j] {
				m.pairs[i][j] = nil
				continue
			}
			if t.ended.IsZero() {
				if jumped[i] || a.sample.Audible && !a.sample.Playing || a.sample.Scratch || a.sample.Cue || a.sample.SongLoading ||
					!a.sample.sameSong(prior[i]) && a.sample.Deck != 0 {
					m.pairs[i][j] = nil
					continue
				}
				ms := now.Sub(t.started).Milliseconds()
				bpm := prior[i].point().BPM
				if bpm <= 0 {
					t.noTempo = true
				} else {
					t.beats += bpm * gap.Minutes()
				}
				t.card.DurationMS = ms
				t.card.FromEndMS = prior[i].PositionMS
				if a.sample.Deck != 0 {
					t.card.FromEndMS = a.sample.PositionMS
				}
				t.card.ToEndMS = b.sample.PositionMS
				if a.sample.Deck != 0 {
					t.note(ms, prior[i], a.sample)
				}
				t.note(ms, prior[j], b.sample)
				if a.sample.onAir() {
					continue
				}
				if now.Sub(t.started) < mixMinOverlap {
					m.pairs[i][j] = nil
					continue
				}
				t.ended = now
			}
			// One short fader cut on A is not a transition. Also wait for
			// B to qualify, even if the whole overlap lasted only a bar.
			if a.sample.onAir() && a.sample.Title == t.card.From.Title && a.sample.Artist == t.card.From.Artist {
				m.pairs[i][j] = nil
				continue
			}
			if !b.qualified(now) || now.Sub(t.ended) < time.Second {
				continue
			}
			if !t.noTempo {
				t.card.Bars = math.Round(t.beats/4*100) / 100
			}
			t.card.ID = m.id(now)
			if len(m.log.Mixes) >= mixMaxCards {
				m.log.Mixes = slices.Delete(m.log.Mixes, 0, 1)
			}
			m.log.Mixes = append(m.log.Mixes, t.card)
			m.pairs[i][j] = nil
			dirty = true
		}
	}
	return dirty
}
