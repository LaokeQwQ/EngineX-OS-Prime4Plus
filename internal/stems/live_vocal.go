//go:build unix

package stems

import (
	"math"
	"slices"
)

// VocalUnknown marks a 125 ms window not yet fully separated. In particular a
// missing piece must not be mistaken for a safe (silent) place to bring in B.
const VocalUnknown byte = 255

// Same clock, length bound and energy scale as VocalEnvelope in drive_stems.py.
// This cache belongs to one loaded source, not the 4-slot rolling audio buffer.
// A seek can partition a song differently; only complete bins survive it.
type liveVocalCache struct {
	ms      int
	levels  []byte
	pending map[int]liveVocalBin
}

func newLiveVocalCache(total, rate int64) *liveVocalCache {
	if total <= 0 || rate <= 0 || total > rate*2*3600 {
		return nil
	}
	v := &liveVocalCache{
		ms:     int((total*1000 + rate - 1) / rate),
		levels: make([]byte, (total*8+rate-1)/rate),
	}
	for i := range v.levels {
		v.levels[i] = VocalUnknown
	}
	return v
}

// VocalActivity returns the duration and a private copy of the current
// track's 8 Hz vocal activity (0..100 or VocalUnknown). No audio or paths
// leave the scheduler. Callers must also check the controller's load identity.
// Return (0,nil) when busy: a UI poll must not wait for a ring write or close.
func (s *LiveScheduler) VocalActivity(deck int) (ms int, levels []byte) {
	if s == nil || deck < 1 || deck > liveDeckCount {
		return 0, nil
	}
	if !s.mu.TryLock() {
		return 0, nil
	}
	defer s.mu.Unlock()
	t := s.decks[deck-1].track
	if t == nil || t.vocal == nil || s.closed {
		return 0, nil
	}
	return t.vocal.ms, slices.Clone(t.vocal.levels)
}

type liveVocalBin struct {
	from, to     int64 // [from,to) in original song frames, irrespective of input channel count
	vocal, total int64
}

// measureLiveVocals runs on the existing segment worker, outside the scheduler
// lock, never in Engine's callback. Only the validated core is returned by
// EXLR. In the 3-part protocol the melody is what the original mix leaves
// after subtracting vocals, bass and drums. The mix (unlike EXLR) has pads.
func measureLiveVocals(q LiveSegmentRequest, r LiveSegmentResponse) []liveVocalBin {
	channels, rate := int(q.Channels), int64(q.SampleRate)
	n := int(q.CoreFrames) * channels
	voice, bass, drums := r.PCM[:n], r.PCM[n:2*n], r.PCM[2*n:3*n]
	fourth := r.PCM[3*n:]
	if r.PackedStems == 3 {
		left := int(q.PadLeft) * channels
		fourth = q.PCM[left : left+n]
	}
	end := q.StartFrame + int64(q.CoreFrames)
	bins := make([]liveVocalBin, 0, int(int64(q.CoreFrames)*8/rate)+2)
	for from := q.StartFrame; from < end; {
		// Floor each boundary from the absolute clock, including at 44100 Hz.
		next := ((from+1)*8-1)/rate + 1
		to := min(end, next*rate/8)
		b := liveVocalBin{from: from, to: to}
		hi := int(to-q.StartFrame) * channels
		for i := int(from-q.StartFrame) * channels; i < hi; i++ {
			v, x, y, z := int64(voice[i]), int64(bass[i]), int64(drums[i]), int64(fourth[i])
			if r.PackedStems == 3 {
				z -= v + x + y
			}
			// A residual can be wider than int16. At most 48000 samples
			// per bin even at 192 kHz stereo; the sums fit in int64.
			b.vocal += v * v
			b.total += x*x + y*y + z*z
		}
		b.total += b.vocal
		bins = append(bins, b)
		from = to
	}
	return bins
}

func (b liveVocalBin) level(channels int) byte {
	if b.vocal == 0 {
		return 0
	}
	rms := math.Sqrt(float64(b.vocal)/float64((b.to-b.from)*int64(channels))) / 32768
	share := float64(b.vocal) / float64(b.total)
	strength := max(0., min(1., (rms-.00316)/.02846, (share-.01)/.15))
	return byte(math.RoundToEven(100 * strength))
}

// Only called with the current track and generation, after publication. A
// segment boundary can split one window; combine either arrival order and
// never add the same half twice. Unpaired edges are optional, bounded hints.
func (t *liveTrack) recordVocals(bins []liveVocalBin) {
	v, rate := t.vocal, int64(t.rate)
	for _, b := range bins {
		i := ((b.from+1)*8 - 1) / rate
		if v.levels[i] != VocalUnknown {
			continue
		}
		lo, hi := i*rate/8, min(t.total, (i+1)*rate/8)
		if b.from != lo || b.to != hi {
			p, ok := v.pending[int(i)]
			if ok && (p.to == b.from || b.to == p.from) && min(p.from, b.from) == lo && max(p.to, b.to) == hi {
				b.from, b.to = lo, hi
				b.vocal += p.vocal
				b.total += p.total
				delete(v.pending, int(i))
			} else {
				if v.pending == nil {
					v.pending = make(map[int]liveVocalBin)
				} else if !ok && len(v.pending) >= 2*liveMaxSlots {
					clear(v.pending)
				}
				v.pending[int(i)] = b
				continue
			}
		}
		v.levels[i] = b.level(t.channels)
	}
}
