package webui

import (
	"encoding/binary"
	"encoding/json"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// The paused shadow deck's position feed, read by the Engine hook on its render thread:
// one 64-byte little-endian record per deck 1-4, guarded by a sequence that is odd while
// it is written: u32 seq, u32 active (low byte 1; next byte the source's own deck number),
// u32 deck, IPv4 of the source's player, u64 FNV-1a of the track key,
// f64 position in samples (before sample 0 for a cue in the lead-in), f64 samples per
// second (0: the source stands; negative: a scratch backwards), u64 CLOCK_MONOTONIC_RAW
// ns of that position, f64 loop in and f64 loop out in samples (both 0: no loop).
// With the player and its deck named, the hook asks that player's hook for the deck's own line
// (tools/ui-mod/shadow_line.h) and shows that; this record is what it shows when no answer comes.
var shadowPositionFeedPath = "/run/enginex/shadow-position"

const (
	shadowPositionFeedRecordSize = 64
	// Behind the four records the hook writes, per deck, when it last drew it (u64, the same clock), where (f64), and
	// when it last did so by the source's own line (u64); shadowDrawnByLine.
	shadowPositionDrawnSize = 24
	shadowPositionFeedSize  = 4*shadowPositionFeedRecordSize + 4*shadowPositionDrawnSize
)

// shadowPositionFeedRequest is what the shadow follower posts. At is stream-sync's own
// clock (ms) when it extrapolated the position, handed back unchanged: the record's time
// is then that instant, whatever the GUI thread and the request took since.
type shadowPositionFeedRequest struct {
	Deck              int     `json:"deck"`
	Key               string  `json:"key"`
	Active            bool    `json:"active"`
	PositionSamples   float64 `json:"positionSamples"`
	RateSamplesPerSec float64 `json:"rateSamplesPerSec"`
	LoopInSamples     float64 `json:"loopInSamples"`
	LoopOutSamples    float64 `json:"loopOutSamples"`
	At                int64   `json:"at"`

	source shadowPlace // the EngineX player and deck the slot shows, filled in here
}

// shadowPlace is the source deck of a shadow slot: its player's address and its deck number there.
type shadowPlace struct {
	ip  [4]byte
	src byte
}

var shadowPositionFeed struct {
	sync.Mutex
	f    *os.File
	path string
	seq  [4]uint32
}

// shadowPositionFeedAge is how long ago at was, by this process's clock; a time that is
// missing, ahead or older than a feed stays useful for counts as now.
func shadowPositionFeedAge(at int64, now time.Time) time.Duration {
	if at <= 0 {
		return 0
	}
	age := now.Sub(time.UnixMilli(at))
	if age < 0 || age > 2*time.Second {
		return 0
	}
	return age
}

func shadowPositionFeedWrite(r shadowPositionFeedRequest) error {
	if r.Deck < 1 || r.Deck > 4 {
		return nil
	}
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	if !finite(r.PositionSamples) || !finite(r.RateSamplesPerSec) {
		r.Active, r.PositionSamples, r.RateSamplesPerSec = false, 0, 0
	}
	if !finite(r.LoopInSamples) || !finite(r.LoopOutSamples) || r.LoopInSamples < 0 || r.LoopOutSamples <= r.LoopInSamples {
		r.LoopInSamples, r.LoopOutSamples = 0, 0
	}
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC_RAW, &ts); err != nil {
		return err
	}
	at := ts.Nano() - int64(shadowPositionFeedAge(r.At, time.Now()))
	feed := &shadowPositionFeed
	feed.Lock()
	defer feed.Unlock()
	if feed.f == nil || feed.path != shadowPositionFeedPath {
		if feed.f != nil {
			feed.f.Close()
			feed.f = nil
		}
		if err := os.MkdirAll(filepath.Dir(shadowPositionFeedPath), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(shadowPositionFeedPath, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return err
		}
		if err := f.Truncate(shadowPositionFeedSize); err != nil {
			f.Close()
			return err
		}
		feed.f, feed.path, feed.seq = f, shadowPositionFeedPath, [4]uint32{}
	}
	off := int64(r.Deck-1) * shadowPositionFeedRecordSize
	seq := &feed.seq[r.Deck-1]
	var b [shadowPositionFeedRecordSize]byte
	*seq |= 1
	binary.LittleEndian.PutUint32(b[:4], *seq)
	if _, err := feed.f.WriteAt(b[:4], off); err != nil {
		return err
	}
	if r.Active {
		active := uint32(1)
		if r.source.ip != [4]byte{} && r.source.src >= 1 && r.source.src <= 4 {
			active |= uint32(r.source.src) << 8
			copy(b[12:16], r.source.ip[:])
		}
		binary.LittleEndian.PutUint32(b[4:], active)
	}
	binary.LittleEndian.PutUint32(b[8:], uint32(r.Deck))
	key := fnv.New64a()
	key.Write([]byte(r.Key))
	binary.LittleEndian.PutUint64(b[16:], key.Sum64())
	binary.LittleEndian.PutUint64(b[24:], math.Float64bits(r.PositionSamples))
	binary.LittleEndian.PutUint64(b[32:], math.Float64bits(r.RateSamplesPerSec))
	binary.LittleEndian.PutUint64(b[40:], uint64(at))
	binary.LittleEndian.PutUint64(b[48:], math.Float64bits(r.LoopInSamples))
	binary.LittleEndian.PutUint64(b[56:], math.Float64bits(r.LoopOutSamples))
	if _, err := feed.f.WriteAt(b[4:], off+4); err != nil {
		return err
	}
	*seq++
	if *seq == 0 {
		*seq = 2 // 0 is a record never written
	}
	binary.LittleEndian.PutUint32(b[:4], *seq)
	_, err := feed.f.WriteAt(b[:4], off)
	return err
}

func (s *Server) shadowPositionFeedPost(w http.ResponseWriter, r *http.Request) {
	var req shadowPositionFeedRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	req.source = s.shadow.placeOf(req.Deck)
	if err := shadowPositionFeedWrite(req); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	// line: the hook has the deck's own line, so the follower need not post a scratch frame by frame.
	respond(w, map[string]bool{"ok": true, "line": req.Active && shadowDrawnByLine(req.Deck)})
}

// shadowDrawnByLine: the hook drew this slot by its source's own line within the last half second.
func shadowDrawnByLine(deck int) bool {
	feed := &shadowPositionFeed
	feed.Lock()
	defer feed.Unlock()
	var b [8]byte
	var ts unix.Timespec
	if deck < 1 || deck > 4 || feed.f == nil || unix.ClockGettime(unix.CLOCK_MONOTONIC_RAW, &ts) != nil {
		return false
	}
	if _, err := feed.f.ReadAt(b[:], 4*shadowPositionFeedRecordSize+int64(deck-1)*shadowPositionDrawnSize+16); err != nil {
		return false
	}
	at := int64(binary.LittleEndian.Uint64(b[:]))
	return at > 0 && ts.Nano()-at < int64(500*time.Millisecond)
}

// placeOf is the EngineX player and deck shadow slot deck shows, zero for a CDJ or an empty slot.
func (sh *shadowState) placeOf(deck int) shadowPlace {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if deck < 1 || deck >= len(sh.places) {
		return shadowPlace{}
	}
	return sh.places[deck]
}
