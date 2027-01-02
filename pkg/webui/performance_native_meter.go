package webui

import (
	"encoding/binary"
	"time"

	"golang.org/x/sys/unix"
)

// The render worker publishes four little-endian EXV1 slots in tmpfs. There
// is no PCM here and there is no request to start a render or to load audio.
const (
	nativeMeterPath = "/run/enginex/stem-meter"
	nativeMeterSlot = 32
	nativeMeterAge  = uint64(650 * time.Millisecond)
)

type nativeMeterData [4 * nativeMeterSlot]byte

type nativeMeter struct {
	path  string // empty uses the fixed on-deck path
	clock func() uint64
	seen  [5]nativeWitness // physical deck, not display order; protected by performanceRadar.mu
}

func (m *nativeMeter) read() (data nativeMeterData, at uint64) {
	path := m.path
	if path == "" {
		path = nativeMeterPath
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size != int64(len(data)) {
		return
	}
	// One snapshot for both decks. Never retry a short/torn sample.
	if n, err := unix.Pread(fd, data[:], 0); err != nil || n != len(data) {
		return
	}
	clock := m.clock
	if clock == nil {
		clock = trackGainMonoNS
	}
	return data, clock()
}

// The producer's load counter is scoped to a physical deck, NOT a library
// TrackID. Never transfer a reading across libraries just because both have
// a track #1 at the same playhead position. Zero is a valid load counter.
type nativeWitness struct {
	key             radarTrack
	stamp           uint64
	loads, position uint32
	waitFeed        int64
}

func (w *nativeWitness) level(slot []byte, now uint64, key radarTrack, c radarClock, feedAt int64) *int {
	le := binary.LittleEndian
	seq := le.Uint32(slot)
	if seq == 0 || seq&1 != 0 || seq != le.Uint32(slot[28:]) || string(slot[4:8]) != "EXV1" {
		return nil
	}
	stamp := le.Uint64(slot[8:])
	pos, value, loads := le.Uint32(slot[16:]), le.Uint32(slot[20:]), le.Uint32(slot[24:])
	if stamp == 0 || stamp > now || now-stamp > nativeMeterAge || value > 100 || float64(pos) >= c.duration {
		return nil
	}
	// c.position is the estimated source millisecond at the request, not
	// at publication. Allow the integration + polling lag behind, and Key
	// Lock's short read-ahead in front. Never wrap unsigned differences.
	delta := float64(pos) + float64(now-stamp)/float64(time.Millisecond)*c.rate - c.position
	if !(delta >= -250 && delta <= 200) {
		return nil
	}

	next := nativeWitness{key: key, stamp: stamp, loads: loads, position: pos}
	if w.stamp != 0 {
		sameLoad := loads == w.loads
		if stamp < w.stamp || stamp == w.stamp && (!sameLoad || pos != w.position) ||
			sameLoad && w.key != (radarTrack{}) && key != w.key {
			return nil
		}
		if !sameLoad && (key == w.key || w.key == (radarTrack{})) {
			// The reader changed before the deck feed did. Wait to bind the
			// new generation until another mix sample confirms its identity.
			next.key = radarTrack{}
			next.waitFeed = feedAt
		} else if sameLoad && pos < w.position {
			// After a backward seek require a new, progressing observation.
			// The preceding load may itself still be waiting for its identity.
			next.key = w.key
			next.waitFeed = max(w.waitFeed, feedAt)
		} else if sameLoad && w.waitFeed != 0 && (feedAt <= w.waitFeed || stamp <= w.stamp || pos == w.position) {
			return nil
		}
	}
	*w = next
	if next.waitFeed != 0 {
		return nil
	}
	level := int(value)
	return &level
}

func (r *performanceRadar) nativeLevels(decks [2]int, keys [2]radarTrack, clocks [2]radarClock, feedAt int64) (out [2]*int) {
	if keys == ([2]radarTrack{}) {
		return
	}
	data, at := r.meter.read()
	if at == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, d := range decks {
		// A new request or a background refresh may have replaced this
		// lookup while we read tmpfs. Never revive the older association.
		slot := r.slots[d]
		if keys[i] == (radarTrack{}) || slot == nil || slot.key != keys[i] || slot.reason != "native" {
			continue
		}
		start := (d - 1) * nativeMeterSlot
		out[i] = r.meter.seen[d].level(data[start:start+nativeMeterSlot], at, keys[i], clocks[i], feedAt)
	}
	return
}
