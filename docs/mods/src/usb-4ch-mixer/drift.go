package usb4ch

import (
	"math"
	"sync/atomic"
)

const (
	driftRingFrames = 8192 // power of two: 170.7 ms @ 48 kHz
	driftRingMask   = driftRingFrames - 1
	// 768 frames (16.0 ms) for local SHM and 960 frames (20.0 ms) for cross-deck wired Ethernet:
	// absorbs Engine's 225-frame burst sawtooth + dual-deck Play/Load CPU spikes + Go GC with zero xruns/underruns.
	driftTargetFill         = 768.0
	driftTargetFillEthernet = 960.0
	// 1920 frames (40.0 ms): absorbs 25-30 ms two-hop Wi-Fi jitter spikes cleanly.
	driftTargetFillWiFi = 1920.0
	driftMinTargetFill  = 192.0
	driftMaxTargetFill  = 3200.0
	driftMinRatio       = 0.9995 // -500 ppm max pull (real crystal offsets are < 100 ppm)
	driftMaxRatio       = 1.0005 // +500 ppm max pull
	driftFadeFrames     = 64
)

// DriftQueue is a lock-free single-producer single-consumer 4-channel float32 audio ring with
// EMA-filtered PI-controlled Catmull-Rom fractional resampling to lock an asynchronous producer
// (Engine SHM 225f bursts, USB capture, or LAN UDP packets) cleanly to the DJM-450 48 kHz
// implicit-feedback USB clock. Push runs on the producer's audio thread, Pop on the ALSA writer's;
// both are allocation-free and never wait. The producer only advances writePos and never touches
// the read side; trimming a backlog, priming and Reset all happen in Pop on the consumer. Control
// goroutines change the target fill and ask for a reset through atomics only.
type DriftQueue struct {
	buf      [driftRingFrames * 4]float32
	writePos atomic.Uint64 // producer
	readPos  atomic.Uint64 // consumer

	// Consumer-owned (Pop only).
	frac       float64
	ratio      float64
	integ      float64
	smoothFill float64
	primed     bool
	fadeGain   float32
	fadeTarget float32
	lastOut    [4]float32
	seenTarget float64

	targetBits atomic.Uint64 // float64 bits of the target fill
	resetReq   atomic.Bool
	overruns   atomic.Uint64
	underruns  atomic.Uint64
}

// NewDriftQueue returns a 4-channel drift-compensated queue with the given target fill (frames).
func NewDriftQueue(targetFill float64) *DriftQueue {
	if targetFill < driftMinTargetFill || targetFill > driftMaxTargetFill {
		targetFill = driftTargetFill
	}
	q := &DriftQueue{ratio: 1.0, smoothFill: targetFill, seenTarget: targetFill}
	q.targetBits.Store(math.Float64bits(targetFill))
	return q
}

// SetTargetFill updates the target buffer depth (e.g., 768f for SHM, 1920f for Wi-Fi).
func (q *DriftQueue) SetTargetFill(targetFill float64) {
	if targetFill < driftMinTargetFill {
		targetFill = driftMinTargetFill
	} else if targetFill > driftMaxTargetFill {
		targetFill = driftMaxTargetFill
	}
	q.targetBits.Store(math.Float64bits(targetFill))
}

// TargetFill returns the current target buffer fill in frames.
func (q *DriftQueue) TargetFill() float64 {
	return math.Float64frombits(q.targetBits.Load())
}

// Reset asks the consumer to drop queued audio and reset the PI controller at its next Pop.
func (q *DriftQueue) Reset() {
	q.resetReq.Store(true)
}

// Push appends 4-channel interleaved float32 frames into the ring (producer side). Frames that do
// not fit (the consumer stalled for most of the ring's 170 ms) are dropped and counted.
func (q *DriftQueue) Push(frames4 []float32) {
	n := len(frames4) / 4
	if n <= 0 {
		return
	}
	w := q.writePos.Load()
	r := q.readPos.Load()
	// Keep 64 frames clear behind the reader for its interpolation stencil.
	free := driftRingFrames - 64 - int(w-r)
	if free <= 0 {
		q.overruns.Add(1)
		return
	}
	if n > free {
		q.overruns.Add(1)
		n = free
	}
	for f := 0; f < n; f++ {
		dst := int((w+uint64(f))&driftRingMask) * 4
		src := f * 4
		q.buf[dst+0] = frames4[src+0]
		q.buf[dst+1] = frames4[src+1]
		q.buf[dst+2] = frames4[src+2]
		q.buf[dst+3] = frames4[src+3]
	}
	q.writePos.Store(w + uint64(n))
}

// silence ramps from lastOut to 0 over up to 32 frames and fills the rest with zeros.
func (q *DriftQueue) silence(dst []float32, from, frames int) {
	rem := frames - from
	ramp := rem
	if ramp > 32 {
		ramp = 32
	}
	for k := 0; k < ramp; k++ {
		g := float32(ramp-1-k) / float32(ramp)
		o := (from + k) * 4
		dst[o+0] = q.lastOut[0] * g
		dst[o+1] = q.lastOut[1] * g
		dst[o+2] = q.lastOut[2] * g
		dst[o+3] = q.lastOut[3] * g
	}
	for i := (from + ramp) * 4; i < frames*4; i++ {
		dst[i] = 0
	}
	q.lastOut = [4]float32{}
	q.fadeGain = 0
}

// Pop reads `frames` 4-channel interleaved float32 frames resampled to the consumer clock
// (consumer side). Returns (active, smoothFillFrames, driftPPM).
func (q *DriftQueue) Pop(dst []float32, frames int) (bool, float64, float64) {
	if len(dst) < frames*4 {
		frames = len(dst) / 4
	}
	target := math.Float64frombits(q.targetBits.Load())
	w := q.writePos.Load()
	rp := q.readPos.Load()
	if q.resetReq.Swap(false) {
		rp = w
		q.frac, q.ratio, q.integ = 0, 1.0, 0
		q.smoothFill = target
		q.primed = false
		q.fadeGain, q.fadeTarget = 0, 0
		q.lastOut = [4]float32{}
	}
	if math.Abs(target-q.seenTarget) >= 1.0 {
		if math.Abs(target-q.seenTarget) > 128.0 {
			q.integ = 0
		}
		q.seenTarget = target
	}

	// Trim an excessive burst/reconnect backlog back to targetFill with a soft fade instead of
	// letting latency sit thousands of frames high for tens of seconds.
	maxLead := target * 2.5
	if target+1536.0 > maxLead {
		maxLead = target + 1536.0
	}
	if maxLead > float64(driftRingFrames-256) {
		maxLead = float64(driftRingFrames - 256)
	}
	peakTarget := target + 112.0
	if float64(w-rp) > maxLead {
		q.overruns.Add(1)
		// Trim to targetFill + half an Engine 225f burst so the trough stays safely above 0.
		rp = w - uint64(peakTarget)
		q.frac, q.ratio, q.integ = 0, 1.0, 0
		q.smoothFill = target
		q.fadeGain = 0
	}
	if !q.primed && float64(w-rp) >= peakTarget {
		// Prime at targetFill + half an Engine 225f burst so the mean fill sits right on targetFill.
		if float64(w-rp) > peakTarget+64.0 {
			rp = w - uint64(peakTarget)
			q.frac = 0
		}
		q.primed = true
		q.ratio, q.integ = 1.0, 0
		q.smoothFill = target
		q.fadeGain, q.fadeTarget = 0, 1.0
	}

	avail := float64(w-rp) - q.frac
	if !q.primed || avail < float64(frames)+4.0 {
		if q.primed {
			q.underruns.Add(1)
			q.primed = false
			q.fadeTarget = 0
		}
		q.silence(dst, 0, frames)
		q.readPos.Store(rp)
		return false, math.Max(0, avail), (q.ratio - 1.0) * 1e6
	}

	// Low-pass filter buffer fill (tau ~ 0.22 s invariant to ALSA period size 64/128/256f):
	// attenuates Engine's 213 Hz 225f burst sawtooth cleanly while adding negligible PLL phase lag.
	dtScale := float64(frames) / 128.0
	emaAlpha := 0.012 * dtScale
	if emaAlpha > 0.12 {
		emaAlpha = 0.12
	}
	q.smoothFill += emaAlpha * (avail - q.smoothFill)
	err := q.smoothFill - target

	// Overdamped PLL (omega_n = 0.164 rad/s, zeta = 1.17 -> Kp = 8 ppm/frame, Ki = 1.5e-9 * dtScale):
	// locks crystal offsets (<100 ppm) monotonically with zero overshoot and negligible jitter swing.
	rRaw := 1.0 + err*8.0e-6 + q.integ
	if (rRaw > driftMinRatio && rRaw < driftMaxRatio) ||
		(rRaw <= driftMinRatio && err > 0) ||
		(rRaw >= driftMaxRatio && err < 0) {
		q.integ += err * (1.5e-9 * dtScale)
		if q.integ > 0.0004 {
			q.integ = 0.0004
		} else if q.integ < -0.0004 {
			q.integ = -0.0004
		}
	}
	r := 1.0 + err*8.0e-6 + q.integ
	if r < driftMinRatio {
		r = driftMinRatio
	} else if r > driftMaxRatio {
		r = driftMaxRatio
	}
	q.ratio = r

	fadeStep := float32(1.0 / driftFadeFrames)
	for f := 0; f < frames; f++ {
		// Ensure 4-point Catmull-Rom stencil [rp-1, rp, rp+1, rp+2] stays valid.
		if w-rp < 4 {
			q.underruns.Add(1)
			q.primed = false
			q.silence(dst, f, frames)
			q.readPos.Store(rp)
			return false, 0, (q.ratio - 1.0) * 1e6
		}
		t := float32(q.frac)
		i0 := int((rp-1)&driftRingMask) * 4
		i1 := int(rp&driftRingMask) * 4
		i2 := int((rp+1)&driftRingMask) * 4
		i3 := int((rp+2)&driftRingMask) * 4
		if rp == 0 {
			i0 = i1
		}

		gain := q.fadeGain
		if gain < q.fadeTarget {
			gain += fadeStep
			if gain > q.fadeTarget {
				gain = q.fadeTarget
			}
			q.fadeGain = gain
		}

		t2 := t * t
		t3 := t2 * t
		o := f * 4
		for ch := 0; ch < 4; ch++ {
			y0 := q.buf[i0+ch]
			y1 := q.buf[i1+ch]
			y2 := q.buf[i2+ch]
			y3 := q.buf[i3+ch]
			// Catmull-Rom cubic interpolation
			v := 0.5 * ((2 * y1) +
				(-y0+y2)*t +
				(2*y0-5*y1+4*y2-y3)*t2 +
				(-y0+3*y1-3*y2+y3)*t3)
			s := v * gain
			dst[o+ch] = s
			q.lastOut[ch] = s
		}

		q.frac += r
		adv := uint64(q.frac)
		if adv > 0 {
			rp += adv
			q.frac -= float64(adv)
		}
	}
	q.readPos.Store(rp)
	return true, q.smoothFill, (q.ratio - 1.0) * 1e6
}

// Stats returns overrun and underrun counters.
func (q *DriftQueue) Stats() (overruns, underruns uint64) {
	return q.overruns.Load(), q.underruns.Load()
}
