package webui

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

type performanceRadar struct {
	mu      sync.Mutex
	slots   [5]*radarSlot // one per physical deck, numbered 1–4
	loading bool
	meter   nativeMeter
}

type radarSlot struct {
	key    radarTrack
	data   *vocalEnvelope // immutable after publication
	until  time.Time
	reason string
}

// At most one short-lived reader for the player. No drive, DB or audio work
// on the HTTP path; an old reader can only update its original slot.
func (r *performanceRadar) lookup(decks [2]int, tracks [2]radarTrack, load func(radarTrack) (*vocalEnvelope, string)) (out [2]*vocalEnvelope, reasons [2]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	var todo [2]*radarSlot
	for i, d := range decks {
		if tracks[i] == (radarTrack{}) {
			continue
		}
		slot := r.slots[d]
		if slot == nil || slot.key != tracks[i] {
			slot = &radarSlot{key: tracks[i]}
			r.slots[d] = slot
		}
		if !now.Before(slot.until) {
			todo[i] = slot
			reasons[i] = "pending"
		} else {
			out[i], reasons[i] = slot.data, slot.reason
			// Start up to two polls early; "missing" can enable Live Stems
			// and "native" the current meter. Keep both during refresh.
			// Keep the original hard expiry even if the reader is slow.
			if (slot.data != nil || slot.reason == "missing" || slot.reason == "native") && slot.until.Sub(now) <= 3*time.Second {
				todo[i] = slot
			}
		}
	}
	if (todo[0] != nil || todo[1] != nil) && !r.loading {
		r.loading = true
		go func() {
			for _, slot := range todo {
				if slot == nil {
					continue
				}
				data, why := load(slot.key)
				ttl := time.Minute
				if why == "pending" {
					ttl = time.Second
				} else if data == nil {
					ttl = 12 * time.Second
				}
				r.mu.Lock()
				slot.data, slot.until, slot.reason = data, time.Now().Add(ttl), why
				r.mu.Unlock()
			}
			r.mu.Lock()
			r.loading = false
			r.mu.Unlock()
		}()
	}
	return out, reasons
}

type radarResult struct {
	// Ready retains the original meaning: a complete pair. Each shorter
	// row contains only measured whole bars; missing bars are omitted.
	ReasonA   string  `json:"reasonA,omitempty"`
	ReasonB   string  `json:"reasonB,omitempty"`
	PlayingA  bool    `json:"playingA"`
	PlayingB  bool    `json:"playingB"`
	FeedAt    int64   `json:"feedAt,omitempty"` // source sample time, not the forecast origin
	LiveIDA   int64   `json:"liveIdA,omitempty"`
	LiveIDB   int64   `json:"liveIdB,omitempty"`
	At        int64   `json:"at"`        // forecast origin, Unix milliseconds
	PositionA float64 `json:"positionA"` // track seconds at At
	PositionB float64 `json:"positionB"`
	A         int     `json:"a"`
	B         int     `json:"b"`
	Bars      int     `json:"bars"`
	TrackA    int64   `json:"trackA"`
	TrackB    int64   `json:"trackB"`
	// Current stock vocal level only. A measured zero is not a missing
	// sample and neither a level nor its absence is a prediction.
	NowA      *int   `json:"nowA,omitempty"`
	NowB      *int   `json:"nowB,omitempty"`
	Ready     bool   `json:"ready"`
	Reason    string `json:"reason,omitempty"`
	VoiceA    []int  `json:"voiceA,omitempty"`
	VoiceB    []int  `json:"voiceB,omitempty"`
	Clash     []int  `json:"clash,omitempty"`
	DelayBars int    `json:"delayBars,omitempty"`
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

// completeBars keeps only a prefix of entire bars with known vocal levels.
// Check every bin touched, including fractional edges between observations.
// A missing real-time segment is unknown, never a quiet section.
func (v *vocalEnvelope) completeBars(c radarClock, bar float64, count int) (int, string) {
	if v == nil || v.ms <= 0 || v.ms > radarMaxBins*radarStepMS || len(v.levels) != (v.ms+radarStepMS-1)/radarStepMS ||
		!(math.Abs(c.duration-float64(v.ms)) <= 250 && c.position >= 0 && c.rate >= .5 && c.rate <= 2 && bar > 0) {
		return 0, "analysis"
	}
	start := c.position
	for i := 0; i < count; i++ {
		end := c.position + bar*float64(i+1)*c.rate
		if end > min(float64(v.ms), c.duration) {
			return i, "short"
		}
		for _, level := range v.levels[int(start)/radarStepMS : int(math.Ceil(end/radarStepMS))] {
			if level == stems.VocalUnknown {
				return i, "rendering"
			}
			if level > 100 {
				return i, "analysis"
			}
		}
		start = end
	}
	return count, ""
}

// Preserve the original reason vocabulary for clients that require a full
// pair. Newer displays can use the per-deck reasons and valid rows directly.
func radarPairReason(reasons [2]string) string {
	reason := ""
	for _, why := range reasons {
		switch why {
		case "stale", "tempo", "transport", "muted":
			return why
		case "short":
			reason = "transport"
		case "pending", "rendering":
			if reason != "transport" {
				reason = "pending"
			}
		case "":
		default:
			if reason == "" {
				reason = "missing"
			}
		}
	}
	return reason
}

// Both clocks advance from their current playheads, i.e. audition starting a
// paused deck now. Use A's four-beat bars as the common time axis, or B's
// own bars when it is the only usable deck. Do not invent a second row.
func (res *radarResult) predict(clocks [2]radarClock, voices [2]*vocalEnvelope) {
	a, b := clocks[0], clocks[1]
	var count [2]int
	why := [2]string{res.ReasonA, res.ReasonB}
	bar := 240000 / a.bpm
	if why[0] == "" {
		count[0], why[0] = voices[0].completeBars(a, bar, res.Bars)
	}
	if count[0] == 0 {
		bar = 240000 / b.bpm
	}
	if why[1] == "" {
		count[1], why[1] = voices[1].completeBars(b, bar, res.Bars)
	}
	res.ReasonA, res.ReasonB = why[0], why[1]
	res.Reason = radarPairReason(why)
	shared := min(count[0], count[1])
	res.Ready = shared == res.Bars
	if max(count[0], count[1]) == 0 {
		return
	}
	res.VoiceA = make([]int, count[0])
	res.VoiceB = make([]int, count[1])
	res.Clash = make([]int, shared)
	// Sample simultaneously every <=50 ms (shorter than a double-speed
	// bin), not the lesser of two whole-bar averages.
	n := int(math.Ceil(bar / 50))
	step := bar / float64(n)
	overlap := false
	for i := 0; i < max(count[0], count[1]); i++ {
		sumA, sumB, both := 0, 0, 0
		for j := 0; j < n; j++ {
			t := float64(i)*bar + (float64(j)+.5)*step
			v, w := 0, 0
			if i < count[0] {
				v = int(voices[0].levels[int(a.position+t*a.rate)/radarStepMS])
				sumA += v
			}
			if i < count[1] {
				w = int(voices[1].levels[int(b.position+t*b.rate)/radarStepMS])
				sumB += w
			}
			if i < shared {
				both += min(v, w)
			}
		}
		if i < count[0] {
			res.VoiceA[i] = (sumA + n/2) / n
		}
		if i < count[1] {
			res.VoiceB[i] = (sumB + n/2) / n
		}
		if i < shared {
			res.Clash[i] = (both + n/2) / n
			overlap = overlap || res.Clash[i] >= 30
		}
	}
	if !res.Ready || !overlap || !a.playing || b.playing || math.Abs(a.bpm-b.bpm) > .5 {
		return
	}

	// B stays cued while A advances. A delay suggestion may only use
	// fully known data, including a two-bin transport jitter guard.
	available, _ := voices[0].completeBars(a, bar, res.Bars+8)
	for delay := 1; delay <= available-res.Bars; delay++ {
		clear := true
		for i := 0; i < res.Bars && clear; i++ {
			for j := 0; j < n; j++ {
				t := float64(i)*bar + (float64(j)+.5)*step
				if voices[1].levels[int(b.position+t*b.rate)/radarStepMS] < 20 {
					continue
				}
				idx := int(a.position+(t+float64(delay)*bar)*a.rate) / radarStepMS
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
		if clear {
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
	res.At = now
	res.FeedAt = max(frames[0].state.At, frames[1].state.At)
	res.TrackA, res.TrackB = frames[0].trackID, frames[1].trackID
	res.PlayingA, res.PlayingB = frames[0].state.Playing, frames[1].state.Playing
	if req.URL.Path == "/v1/enginex/performance/radar" && localMixRequest(req) {
		res.LiveIDA, res.LiveIDB = frames[0].streamID, frames[1].streamID
	} else {
		// An engine-specific TrackId can itself mirror the service ID.
		if frames[0].streamID != 0 {
			res.TrackA = 0
		}
		if frames[1].streamID != 0 {
			res.TrackB = 0
		}
	}
	var why [2]string
	for i, frame := range frames {
		d := frame.state
		clocks[i], why[i] = radarDeckClock(d, now)
		switch {
		case why[i] != "":
		case frame.unanalyzed:
			// A tag BPM can be useful for mix history, but not a beat clock.
			why[i] = "tempo"
		case frame.muted:
			why[i] = "muted"
		case frame.streamID != 0: // only the matching live scheduler may answer
		case d.Net == "" && (frame.uuid == "" || frame.trackID <= 0):
			why[i] = "missing"
		default:
			tracks[i] = radarTrack{id: frame.trackID, uuid: strings.ToLower(frame.uuid), net: d.Net}
		}
	}
	res.PositionA, res.PositionB = clocks[0].position/1000, clocks[1].position/1000
	var native [2]radarTrack
	voices, status := s.radar.lookup(decks, tracks, s.loadVocalEnvelope)
	for i, frame := range frames {
		if why[i] != "" {
			continue
		}
		why[i] = status[i]
		// Engine's own Stems take priority over the live ring. Do not
		// attribute a different render to a known on-disk Stems file.
		if frame.streamID != 0 || status[i] == "missing" && !frame.fileStems {
			voices[i], why[i] = s.liveVocalEnvelope(frame)
		} else if status[i] == "native" && frame.fileStems && clocks[i].playing && now-frame.state.At <= 1250 {
			// The meter needs a fresher transport witness than a forecast.
			// Omit it rather than invalidating the other deck's valid bars.
			native[i] = tracks[i]
		}
	}
	nowLevels := s.radar.nativeLevels(decks, native, clocks, res.FeedAt)
	res.NowA, res.NowB = nowLevels[0], nowLevels[1]
	res.ReasonA, res.ReasonB = why[0], why[1]
	res.predict(clocks, voices)
	respond(w, res)
}
