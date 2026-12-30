//go:build unix

package stems

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

// EXLS v1 is little-endian, matching tools/ui-mod/live_stems.h. The header
// advertises plane capacity; each slot declares its actual tight plane count.
// A mapping is never resized or re-used for another track. The writer owns
// one scheduler mutex; readers in the audio process never take it.
const (
	liveMagic                 = 0x534c5845
	liveHeaderLen             = 64
	liveSlotLen               = 40
	liveMaxSlots              = 16
	liveDefaultSegmentSeconds = 4
	liveCacheBudget           = 48 << 20
	livePlanes                = 4
)

type liveHeader struct {
	Magic, Version, NumSlots, MaxSlotFrames uint32
	SampleRate                              uint32
	Channels, PackedStems                   uint16
	Generation                              uint64
	Active                                  uint32
	TrackHash                               [16]byte
	Reserved                                uint32
	TotalFrames                             int64
}
type liveSlot struct {
	Seq, Generation                     uint64
	StartFrame                          int64
	FrameCount, PackedStems, SampleRate uint32
	Channels, Flags                     uint16
}

type liveResident struct {
	index int
	age   uint64
	FrameRange
}
type liveRing struct {
	path   string
	mem    []byte
	header *liveHeader
	stride int
	slots  []liveResident
	clock  uint64
}

func liveLayout(rate, channels, seconds, slots int) (frames, stride, size int, err error) {
	if rate < 8000 || rate > 192000 || channels < 1 || channels > 2 || seconds < 1 || seconds > 8 || slots < 1 || slots > liveMaxSlots {
		return 0, 0, 0, errors.New("invalid live segment geometry")
	}
	// On armhf the product is safe after the above bounds. Shorten cores at
	// high rates, never resample; e.g. 96 kHz uses two-second stereo cores.
	frames = min(rate*seconds, (liveCacheBudget/slots-liveHeaderLen-liveSlotLen)/(livePlanes*channels*2), 192000)
	stride = (liveSlotLen + frames*livePlanes*channels*2 + 7) &^ 7
	size = liveHeaderLen + slots*stride
	return
}

// LiveSlotsForDecks is the largest ring that still lets that many decks hold a
// stereo track at once inside the shared budget, at any sample rate using the
// scheduler's default segment duration (a slot is capped at 192000 frames):
// sixteen slots for one deck, eight for two, four for four.
func LiveSlotsForDecks(decks int) int {
	for slots := liveMaxSlots; slots > 1; slots-- {
		if _, _, size, err := liveLayout(192000, 2, liveDefaultSegmentSeconds, slots); err == nil && size <= liveCacheBudget/max(decks, 1) {
			return slots
		}
	}
	return 1
}

func newLiveRing(ctx context.Context, dir string, deck int, track string, rate, channels, frames, slots, stride int, total int64) (*liveRing, error) {
	var endian uint16 = 1
	if *(*byte)(unsafe.Pointer(&endian)) != 1 {
		return nil, errors.New("live stems needs a little-endian deck")
	}
	if dir == "" {
		if st, err := os.Stat("/dev/shm"); err == nil && st.IsDir() {
			dir = "/dev/shm"
		}
	}
	f, err := os.CreateTemp(dir, fmt.Sprintf("enginex-live-stems-%d-d%d-*.shm", os.Getpid(), deck))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	size := liveHeaderLen + slots*stride
	// Avoid a sparse truncate followed by a SIGBUS on first touch of a full
	// tmpfs. Reserve all storage before publishing the file to the hook.
	zero := make([]byte, 64<<10)
	for left := size; left > 0; {
		if err := ctx.Err(); err != nil {
			os.Remove(f.Name())
			return nil, err
		}
		n, err := f.Write(zero[:min(len(zero), left)])
		if err != nil {
			os.Remove(f.Name())
			return nil, err
		}
		left -= n
	}
	b, err := unix.Mmap(int(f.Fd()), 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		os.Remove(f.Name())
		return nil, err
	}
	h := (*liveHeader)(unsafe.Pointer(&b[0]))
	h.Version = 1
	h.NumSlots = uint32(slots)
	h.MaxSlotFrames = uint32(frames)
	h.SampleRate = uint32(rate)
	h.Channels = uint16(channels)
	h.PackedStems = livePlanes
	hash := sha256.Sum256([]byte(track))
	copy(h.TrackHash[:], hash[:])
	atomic.StoreInt64(&h.TotalFrames, total)
	atomic.StoreUint32(&h.Magic, liveMagic)
	return &liveRing{path: f.Name(), mem: b, header: h, stride: stride, slots: make([]liveResident, slots)}, nil
}

func (r *liveRing) invalidate(gen uint64) {
	atomic.StoreUint32(&r.header.Active, 0)
	atomic.StoreUint64(&r.header.Generation, gen)
	clear(r.slots)
}
func (r *liveRing) close() error {
	// Existing readers keep a valid inactive mapping until they release it.
	return errors.Join(os.Remove(r.path), unix.Munmap(r.mem))
}

func (r *liveRing) contains(index int) bool {
	for i := range r.slots {
		if p := &r.slots[i]; p.age != 0 && p.index == index {
			r.clock++
			p.age = r.clock
			return true
		}
	}
	return false
}

// Do not evict a wanted piece (liveTrack.wanted) to publish another.
// Otherwise evict the most distant core, using recency to break ties.
func (r *liveRing) victim(play int, wanted []int) int {
	best, dist := -1, -1
	for i, p := range r.slots {
		if p.age == 0 {
			return i
		}
		if slices.Contains(wanted, p.index) {
			continue
		}
		delta := max(p.index-play, play-p.index)
		if delta > dist || delta == dist && p.age < r.slots[best].age {
			best, dist = i, delta
		}
	}
	return best
}

func (r *liveRing) publish(i, index int, res LiveSegmentResponse) {
	b := r.mem[liveHeaderLen+i*r.stride:][:r.stride]
	s := (*liveSlot)(unsafe.Pointer(&b[0]))
	// Cross-language seqlock: use a single atomic access width for each
	// mutable element, including PCM. A torn snapshot is discarded in C.
	odd := atomic.AddUint64(&s.Seq, 1)
	atomic.StoreUint64(&s.Generation, res.Generation)
	atomic.StoreInt64(&s.StartFrame, res.StartFrame)
	atomic.StoreUint32(&s.FrameCount, res.CoreFrames)
	atomic.StoreUint32(&s.PackedStems, uint32(res.PackedStems))
	atomic.StoreUint32(&s.SampleRate, res.SampleRate)
	for j := 0; j < len(res.PCM); j += 2 {
		word := uint32(uint16(res.PCM[j]))
		if j+1 < len(res.PCM) {
			word |= uint32(uint16(res.PCM[j+1])) << 16
		}
		atomic.StoreUint32((*uint32)(unsafe.Pointer(&b[liveSlotLen+2*j])), word)
	}
	atomic.StoreUint32((*uint32)(unsafe.Pointer(&s.Channels)), uint32(res.Channels)|1<<16)
	atomic.StoreUint64(&s.Seq, odd+1)
	r.clock++
	r.slots[i] = liveResident{index: index, age: r.clock, FrameRange: FrameRange{res.StartFrame, res.StartFrame + int64(res.CoreFrames)}}
	atomic.StoreUint32(&r.header.Active, 1)
}
