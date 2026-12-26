//go:build linux

package usb4ch

import (
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	tap4DefaultPath = "/dev/shm/enginex-tap4.shm"
	tap4Magic       = 0x34504154 // "TAP4"
	tap4Version     = 1
	tap4RingFrames  = 4096
	tap4Chans       = 4
	tap4HeaderBytes = 64
	tap4TotalBytes  = tap4HeaderBytes + tap4RingFrames*tap4Chans*4
)

// tap4Header mirrors struct sc_tap4_shm header in tools/ui-mod/tap4.h byte-for-byte.
type tap4Header struct {
	Magic       uint32
	Version     uint32
	RingFrames  uint32
	Channels    uint32
	SampleRate  uint32
	ActiveChans uint32
	WritePos    uint32
	Armed       uint32
	ReaderHbMs  uint32
	WriterHbMs  uint32
	WriterPID   uint32
	Callbacks   uint32
	TotalFrames uint32
	Reserved    [3]uint32
}

// Tap4Status summarizes live Engine 4-channel SHM tap health.
type Tap4Status struct {
	Available   bool   `json:"available"`
	WriterAlive bool   `json:"writerAlive"`
	SampleRate  uint32 `json:"sampleRate"`
	ActiveChans uint32 `json:"activeChannels"`
	Callbacks   uint32 `json:"callbacks"`
	Overruns    uint64 `json:"overruns"`
	Hint        string `json:"hint,omitempty"`
}

// Tap4Reader reads lock-free 4-channel float32 frames from /dev/shm/enginex-tap4.shm.
type Tap4Reader struct {
	path     string
	raw      []byte
	hdr      *tap4Header
	samples  []float32
	readPos  uint32
	synced   bool
	overruns atomic.Uint64 // written by the audio loop, read by the status keeper
}

func monoNowMs() uint32 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0
	}
	return uint32(uint64(ts.Sec)*1000 + uint64(ts.Nsec)/1000000)
}

// OpenTap4 maps the Engine 4-channel SHM tap file and validates its ABI header.
func OpenTap4(path string) (*Tap4Reader, error) {
	if path == "" {
		path = tap4DefaultPath
	}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	if st.Size < tap4TotalBytes {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("tap4 shm too small: %d < %d", st.Size, tap4TotalBytes)
	}
	raw, err := unix.Mmap(fd, 0, tap4TotalBytes, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	_ = unix.Close(fd)
	if err != nil {
		return nil, err
	}
	hdr := (*tap4Header)(unsafe.Pointer(&raw[0]))
	if atomic.LoadUint32(&hdr.Magic) != tap4Magic ||
		atomic.LoadUint32(&hdr.Version) != tap4Version ||
		atomic.LoadUint32(&hdr.RingFrames) != tap4RingFrames ||
		atomic.LoadUint32(&hdr.Channels) != tap4Chans {
		_ = unix.Munmap(raw)
		return nil, errors.New("tap4 shm header mismatch")
	}
	samples := unsafe.Slice((*float32)(unsafe.Pointer(&raw[tap4HeaderBytes])), tap4RingFrames*tap4Chans)
	return &Tap4Reader{
		path:    path,
		raw:     raw,
		hdr:     hdr,
		samples: samples,
	}, nil
}

// Arm enables audio-thread capture into the SHM ring and refreshes the reader heartbeat.
func (r *Tap4Reader) Arm() {
	if r == nil || r.hdr == nil {
		return
	}
	atomic.StoreUint32(&r.hdr.ReaderHbMs, monoNowMs())
	atomic.StoreUint32(&r.hdr.Armed, 1)
}

// Disarm tells Engine to stop copying audio into the SHM ring.
func (r *Tap4Reader) Disarm() {
	if r == nil || r.hdr == nil {
		return
	}
	atomic.StoreUint32(&r.hdr.Armed, 0)
}

// Heartbeat keeps the reader lease alive so Engine's housekeeping thread does not auto-disarm.
func (r *Tap4Reader) Heartbeat() {
	if r == nil || r.hdr == nil {
		return
	}
	atomic.StoreUint32(&r.hdr.ReaderHbMs, monoNowMs())
	if atomic.LoadUint32(&r.hdr.Armed) == 0 {
		atomic.StoreUint32(&r.hdr.Armed, 1)
	}
}

// Status snapshots the current Engine tap4 metadata.
func (r *Tap4Reader) Status() Tap4Status {
	if r == nil || r.hdr == nil {
		return Tap4Status{
			Available: false,
			Hint:      "4ch Engine SHM tap (/dev/shm/enginex-tap4.shm) not present; update libengine-ui-hook.so or use 4-Tone Test Mode.",
		}
	}
	now := monoNowMs()
	whb := atomic.LoadUint32(&r.hdr.WriterHbMs)
	alive := uint32(now-whb) < 6000
	return Tap4Status{
		Available:   true,
		WriterAlive: alive,
		SampleRate:  atomic.LoadUint32(&r.hdr.SampleRate),
		ActiveChans: atomic.LoadUint32(&r.hdr.ActiveChans),
		Callbacks:   atomic.LoadUint32(&r.hdr.Callbacks),
		Overruns:    r.overruns.Load(),
	}
}

// ReadAvailable drains up to maxFrames newly written 4-channel float32 frames into dst.
// Returns number of frames read (0 if no new frames yet).
func (r *Tap4Reader) ReadAvailable(dst []float32, maxFrames int) int {
	if r == nil || r.hdr == nil || maxFrames <= 0 {
		return 0
	}
	if len(dst) < maxFrames*4 {
		maxFrames = len(dst) / 4
	}
	wp := atomic.LoadUint32(&r.hdr.WritePos)
	if !r.synced {
		r.readPos = wp
		r.synced = true
		return 0
	}
	avail := wp - r.readPos
	if avail == 0 {
		return 0
	}
	if avail > tap4RingFrames-64 {
		// Ring lapped us: jump cleanly to live head minus small margin.
		r.overruns.Add(1)
		r.readPos = wp - 256
		avail = 256
	}
	n := int(avail)
	if n > maxFrames {
		n = maxFrames
	}
	rp := r.readPos
	for f := 0; f < n; f++ {
		slot := int((rp+uint32(f))&(tap4RingFrames-1)) * 4
		o := f * 4
		s0 := r.samples[slot+0]
		s1 := r.samples[slot+1]
		s2 := r.samples[slot+2]
		s3 := r.samples[slot+3]
		if math.IsNaN(float64(s0)) || math.IsInf(float64(s0), 0) {
			s0 = 0
		}
		if math.IsNaN(float64(s1)) || math.IsInf(float64(s1), 0) {
			s1 = 0
		}
		if math.IsNaN(float64(s2)) || math.IsInf(float64(s2), 0) {
			s2 = 0
		}
		if math.IsNaN(float64(s3)) || math.IsInf(float64(s3), 0) {
			s3 = 0
		}
		dst[o+0] = s0
		dst[o+1] = s1
		dst[o+2] = s2
		dst[o+3] = s3
	}
	// Verify writer did not overwrite the tail while we read it.
	wpAfter := atomic.LoadUint32(&r.hdr.WritePos)
	if wpAfter-rp > tap4RingFrames {
		r.overruns.Add(1)
		r.readPos = wpAfter
		return 0
	}
	r.readPos = rp + uint32(n)
	return n
}

// Close disarms capture and unmaps the shared memory ring.
func (r *Tap4Reader) Close() {
	if r == nil || r.raw == nil {
		return
	}
	r.Disarm()
	_ = unix.Munmap(r.raw)
	r.raw = nil
	r.hdr = nil
	r.samples = nil
}
