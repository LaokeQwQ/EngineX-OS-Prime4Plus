package webui

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type performanceRadar struct {
	mu      sync.Mutex
	slots   [5]*radarSlot // one per physical deck, numbered 1–4
	loading bool
}

type radarSlot struct {
	key   radarTrack
	data  *vocalEnvelope // immutable after publication
	until time.Time
}

// At most one short-lived reader for the player. No drive, DB or audio work
// on the HTTP path; an old reader can only update its original slot.
func (r *performanceRadar) lookup(decks [2]int, tracks [2]radarTrack, load func(radarTrack) *vocalEnvelope) (out [2]*vocalEnvelope, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	var todo [2]*radarSlot
	for i, d := range decks {
		slot := r.slots[d]
		if slot == nil || slot.key != tracks[i] {
			slot = &radarSlot{key: tracks[i]}
			r.slots[d] = slot
		}
		if !now.Before(slot.until) {
			todo[i] = slot
			reason = "pending"
		} else {
			out[i] = slot.data
			if slot.data == nil && reason == "" {
				reason = "missing"
			}
		}
	}
	if reason == "pending" && !r.loading {
		r.loading = true
		go func() {
			for _, slot := range todo {
				if slot == nil {
					continue
				}
				data := load(slot.key)
				ttl := time.Minute
				if data == nil {
					ttl = 12 * time.Second
				}
				r.mu.Lock()
				slot.data, slot.until = data, time.Now().Add(ttl)
				r.mu.Unlock()
			}
			r.mu.Lock()
			r.loading = false
			r.mu.Unlock()
		}()
	}
	return out, reason
}

type radarResult struct {
	At        int64   `json:"at"`        // forecast origin, Unix milliseconds
	PositionA float64 `json:"positionA"` // track seconds at At
	PositionB float64 `json:"positionB"`
	A         int     `json:"a"`
	B         int     `json:"b"`
	Bars      int     `json:"bars"`
	TrackA    int64   `json:"trackA"`
	TrackB    int64   `json:"trackB"`
	Ready     bool    `json:"ready"`
	Reason    string  `json:"reason,omitempty"`
	VoiceA    []int   `json:"voiceA,omitempty"`
	VoiceB    []int   `json:"voiceB,omitempty"`
	Clash     []int   `json:"clash,omitempty"`
	DelayBars int     `json:"delayBars,omitempty"`
}

type radarClock struct {
	position, rate, bpm float64
	duration            float64
	playing             bool
}

func radarDeckClock(d deckState, now int64) (radarClock, string) {
	var c radarClock
	if d.Deck == 0 || d.Stale || d.At <= 0 || d.At > now+250 || now-d.At > 2500 {
		return c, "stale"
	}
	if d.SongLoading || d.Loading || d.Scratch || d.Loop || d.Slip != 0 || d.Cue {
		return c, "transport"
	}
	bpm := deckEffectiveBPM(d)
	rate := bpm / d.BPM
	if !(bpm >= 40 && bpm <= 300 && rate >= .5 && rate <= 2) {
		return c, "tempo"
	}
	pos := d.PositionMS
	if d.Playing {
		pos += float64(max(0, now-d.At)) * rate
	}
	if !(pos >= 0 && pos < d.DurationMS && d.DurationMS <= radarMaxBins*radarStepMS) {
		return c, "transport"
	}
	return radarClock{position: pos, rate: rate, bpm: bpm, duration: d.DurationMS, playing: d.Playing}, ""
}

// Both clocks advance from their current playheads, i.e. audition starting a
// paused deck now. Use A's four-beat bars as the time axis, not B's native
// grid. Measure simultaneous voice, not the lesser of two whole-bar averages.
func (res *radarResult) predict(clocks [2]radarClock, voices [2]*vocalEnvelope) {
	a, b := clocks[0], clocks[1]
	bar := 240000 / a.bpm
	for i, v := range voices {
		c := clocks[i]
		if v == nil || len(v.levels) != (v.ms+radarStepMS-1)/radarStepMS || math.Abs(c.duration-float64(v.ms)) > 250 {
			res.Reason = "missing"
			return
		}
		if c.position+bar*float64(res.Bars)*c.rate > min(float64(v.ms), c.duration) {
			res.Reason = "transport" // do not masquerade a truncated forecast as silence
			return
		}
	}
	res.VoiceA = make([]int, res.Bars)
	res.VoiceB = make([]int, res.Bars)
	res.Clash = make([]int, res.Bars)
	res.Ready = true
	// At most 50 ms between observations, shorter than even a double-speed
	// 125 ms bin. B stays cued while the proposed delay elapses on A.
	n := int(math.Ceil(bar / 50))
	step := bar / float64(n)
	overlap := false
	for delay := 0; delay <= 8; delay++ {
		if delay > 0 && (!overlap || !a.playing || b.playing || math.Abs(a.bpm-b.bpm) > .5 ||
			a.position+bar*float64(res.Bars+delay)*a.rate > min(float64(voices[0].ms), a.duration)) {
			break
		}
		clear := true
		for i := 0; i < res.Bars && (delay == 0 || clear); i++ {
			sumA, sumB, both := 0, 0, 0
			for j := 0; j < n; j++ {
				t := float64(i)*bar + (float64(j)+.5)*step
				idx := int(a.position+(t+float64(delay)*bar)*a.rate) / radarStepMS
				v := int(voices[0].levels[idx])
				w := int(voices[1].levels[int(b.position+t*b.rate)/radarStepMS])
				if delay == 0 {
					sumA += v
					sumB += w
					both += min(v, w)
				} else if w >= 20 {
					// Leave a two-bin guard on either side for transport jitter.
					levels := voices[0].levels
					for _, x := range levels[max(0, idx-2):min(len(levels), idx+3)] {
						if x >= 20 {
							clear = false
							break
						}
					}
					if !clear {
						break
					}
				}
			}
			if delay == 0 {
				res.VoiceA[i] = (sumA + n/2) / n
				res.VoiceB[i] = (sumB + n/2) / n
				res.Clash[i] = (both + n/2) / n
				overlap = overlap || res.Clash[i] >= 30
			}
		}
		if delay > 0 && clear {
			res.DelayBars = delay
			break
		}
	}
}

func (s *Server) handlePerformanceRadar(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if req.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		fail(w, http.StatusMethodNotAllowed, errors.New("GET required"))
		return
	}
	q := req.URL.Query()
	a, _ := strconv.Atoi(q.Get("a"))
	b, _ := strconv.Atoi(q.Get("b"))
	bars, _ := strconv.Atoi(q.Get("bars"))
	if a < 1 || a > 4 || b < 1 || b > 4 || a == b || (bars != 8 && bars != 16 && bars != 32) {
		fail(w, http.StatusBadRequest, errors.New("choose distinct decks 1–4 and 8, 16 or 32 bars"))
		return
	}
	res := radarResult{A: a, B: b, Bars: bars}
	decks := [2]int{a, b}
	var clocks [2]radarClock
	var tracks [2]radarTrack
	frames := s.performanceRadarSnapshot(decks)
	now := time.Now().UnixMilli()
	for i, frame := range frames {
		d, id, uuid := frame.state, frame.trackID, frame.uuid
		clocks[i], res.Reason = radarDeckClock(d, now)
		if res.Reason != "" {
			break
		}
		if frame.muted {
			res.Reason = "muted"
			break
		}
		if (uuid == "" || id <= 0) && d.Net == "" {
			res.Reason = "missing"
			break
		}
		tracks[i] = radarTrack{id: id, uuid: strings.ToLower(uuid), net: d.Net}
	}
	if res.Reason == "" {
		res.TrackA, res.TrackB = tracks[0].id, tracks[1].id
		res.At = now
		res.PositionA, res.PositionB = clocks[0].position/1000, clocks[1].position/1000
		voices, reason := s.radar.lookup(decks, tracks, s.loadVocalEnvelope)
		res.Reason = reason
		if reason == "" {
			res.predict(clocks, voices)
		}
	}
	respond(w, res)
}
