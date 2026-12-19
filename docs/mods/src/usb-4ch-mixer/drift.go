package usb4ch

import (
	"math"
	"sync"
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

// DriftQueue is a thread-safe 4-channel float32 audio ring with EMA-filtered
// PI-controlled Catmull-Rom fractional resampling to lock an asynchronous
// producer (Engine SHM 225f bursts, USB capture, or LAN UDP packets)
// cleanly to the DJM-450 48 kHz implicit-feedback USB clock.
type DriftQueue struct {
	mu         sync.Mutex
	buf        [driftRingFrames * 4]float32
	writePos   uint64
	readPos    uint64
	frac       float64
	ratio      float64
	integ      float64
	smoothFill float64
	primed     bool
	fadeGain   float32
	fadeTarget float32
	lastOut    [4]float32
	overruns   uint64
	underruns  uint64
	targetFill float64
}

// NewDriftQueue returns a 4-channel drift-compensated queue with the given target fill (frames).
func NewDriftQueue(targetFill float64) *DriftQueue {
	if targetFill < driftMinTargetFill || targetFill > driftMaxTargetFill {
		targetFill = driftTargetFill
	}
	return &DriftQueue{
		ratio:      1.0,
		smoothFill: targetFill,
		targetFill: targetFill,
	}
}

// SetTargetFill updates the target buffer depth (e.g., 448f for Ethernet/SHM, 1440f for Wi-Fi).
func (q *DriftQueue) SetTargetFill(targetFill float64) {
	if targetFill < driftMinTargetFill {
		targetFill = driftMinTargetFill
	} else if targetFill > driftMaxTargetFill {
		targetFill = driftMaxTargetFill
	}
	q.mu.Lock()
	if math.Abs(q.targetFill-targetFill) >= 1.0 {
		if math.Abs(q.targetFill-targetFill) > 128.0 {
			q.integ = 0
		}
		q.targetFill = targetFill
	}
	q.mu.Unlock()
}

// TargetFill returns the current target buffer fill in frames.
func (q *DriftQueue) TargetFill() float64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.targetFill
}

// Reset clears queued audio and resets the PI controller.
func (q *DriftQueue) Reset() {
	q.mu.Lock()
	q.writePos = 0
	q.readPos = 0
	q.frac = 0
	q.ratio = 1.0
	q.integ = 0
	q.smoothFill = q.targetFill
	q.primed = false
	q.fadeGain = 0
	q.fadeTarget = 0
	q.lastOut = [4]float32{}
	q.mu.Unlock()
}

// Push appends 4-channel interleaved float32 frames into the ring.
func (q *DriftQueue) Push(frames4 []float32) {
	n := len(frames4) / 4
	if n <= 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	if n >= driftRingFrames-64 {
		frames4 = frames4[(n-(driftRingFrames-64))*4:]
		n = driftRingFrames - 64
	}

	// Trim excessive burst/reconnect backlog back to targetFill with a soft fade
	// instead of letting latency sit thousands of frames high for tens of seconds.
	maxLead := q.targetFill * 2.5
	if q.targetFill+1536.0 > maxLead {
		maxLead = q.targetFill + 1536.0
	}
	if maxLead > float64(driftRingFrames-256) {
		maxLead = float64(driftRingFrames - 256)
	}

	avail := int64(q.writePos - q.readPos)
	if avail+int64(n) > int64(maxLead) {
		q.overruns++
		// Trim to targetFill + half an Engine 225f burst so the trough stays safely above 0.
		keep := uint64(q.targetFill) + 112
		q.readPos = q.writePos + uint64(n) - keep
		q.frac = 0
		q.ratio = 1.0
		q.integ = 0
		q.smoothFill = q.targetFill
		q.fadeGain = 0
	}
	wp := q.writePos
	for f := 0; f < n; f++ {
		dst := int((wp+uint64(f))&driftRingMask) * 4
		src := f * 4
		q.buf[dst+0] = frames4[src+0]
		q.buf[dst+1] = frames4[src+1]
		q.buf[dst+2] = frames4[src+2]
		q.buf[dst+3] = frames4[src+3]
	}
	q.writePos = wp + uint64(n)
	peakTarget := q.targetFill + 112.0
	if !q.primed && float64(q.writePos-q.readPos) >= peakTarget {
		// Prime at targetFill + half an Engine 225f burst so the mean fill before Pop sits right on targetFill.
		cur := q.writePos - q.readPos
		if float64(cur) > peakTarget+64.0 {
			q.readPos = q.writePos - uint64(peakTarget)
			q.frac = 0
		}
		q.primed = true
		q.ratio = 1.0
		q.integ = 0
		q.smoothFill = q.targetFill
		q.fadeGain = 0
		q.fadeTarget = 1.0
	}
}

// Pop reads `frames` 4-channel interleaved float32 frames resampled to the consumer clock.
// Returns (active, smoothFillFrames, driftPPM).
func (q *DriftQueue) Pop(dst []float32, frames int) (bool, float64, float64) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(dst) < frames*4 {
		frames = len(dst) / 4
	}
	avail := float64(q.writePos-q.readPos) - q.frac
	if !q.primed || avail < float64(frames)+4.0 {
		if q.primed {
			q.underruns++
			q.primed = false
			q.fadeTarget = 0
		}
		// Click-free soft ramp from lastOut to 0 over up to 32 frames instead of a hard step to silence.
		ramp := frames
		if ramp > 32 {
			ramp = 32
		}
		for f := 0; f < ramp; f++ {
			g := float32(ramp-1-f) / float32(ramp)
			o := f * 4
			dst[o+0] = q.lastOut[0] * g
			dst[o+1] = q.lastOut[1] * g
			dst[o+2] = q.lastOut[2] * g
			dst[o+3] = q.lastOut[3] * g
		}
		for i := ramp * 4; i < frames*4; i++ {
			dst[i] = 0
		}
		q.lastOut = [4]float32{}
		q.fadeGain = 0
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
	err := q.smoothFill - q.targetFill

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
		if q.writePos-q.readPos < 4 {
			q.underruns++
			q.primed = false
			rem := frames - f
			ramp := rem
			if ramp > 32 {
				ramp = 32
			}
			for k := 0; k < ramp; k++ {
				g := float32(ramp-1-k) / float32(ramp)
				o := (f + k) * 4
				dst[o+0] = q.lastOut[0] * g
				dst[o+1] = q.lastOut[1] * g
				dst[o+2] = q.lastOut[2] * g
				dst[o+3] = q.lastOut[3] * g
			}
			for rest := (f + ramp) * 4; rest < frames*4; rest++ {
				dst[rest] = 0
			}
			q.lastOut = [4]float32{}
			q.fadeGain = 0
			return false, 0, (q.ratio - 1.0) * 1e6
		}
		rp := q.readPos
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
			q.readPos += adv
			q.frac -= float64(adv)
		}
	}

	return true, q.smoothFill, (q.ratio - 1.0) * 1e6
}

// Stats returns overrun and underrun counters.
func (q *DriftQueue) Stats() (overruns, underruns uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.overruns, q.underruns
}
