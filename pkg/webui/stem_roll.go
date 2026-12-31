package webui

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// A held pad is a lease, renewed every 200 ms. Its ID orders the screen's
// requests, never measures age: Engine and the writer share CLOCK_MONOTONIC.
const (
	stemRollSlotSize   = 32
	stemRollFeedSize   = 4 * 2 * stemRollSlotSize
	stemRollLease      = uint64(900 * time.Millisecond)
	stemRollResetAfter = uint64(5 * time.Second)
)

type stemRollCommand struct {
	slot       int
	id         uint64
	op         string
	div, start uint32
}

// Match sc_roll_action in tools/ui-mod/stem_roll_control.h. Keep the old
// power-of-two divisions unchanged; the extensions fit in the same div word
// and are valid only for the part which knows how to play them.
func validStemAction(part, div uint64) bool {
	option, value := (div>>8)&15, div&255
	switch div >> 12 {
	case 0:
		return div != 0 && div <= 32 && div&(div-1) == 0
	case 1: // AutoBuildUp: curve, space bit and beats
		return part == 2 && option&7 <= 2 && (value == 4 || value == 8 || value == 16 || value == 32)
	case 2: // Last Word: pitch, decay bit and quarter beats
		return part == 0 && option&7 <= 4 && (value == 1 || value == 2 || value == 4 || value == 8 || value == 12 || value == 16)
	case 3: // vocal Key Play: glide and semitones biased by twelve
		return part == 0 && option <= 2 && value <= 24
	}
	return false
}

func parseStemRoll(raw string) (stemRollCommand, bool) {
	var c stemRollCommand
	if len(raw) > 256 {
		return c, false
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return c, false
	}
	for _, v := range q {
		if len(v) != 1 {
			return c, false
		}
	}
	deck, dErr := strconv.ParseUint(q.Get("deck"), 10, 8)
	part, pErr := strconv.ParseUint(q.Get("part"), 10, 8)
	id, iErr := strconv.ParseUint(q.Get("id"), 10, 53) // positive, JS-safe integer
	if dErr != nil || deck < 1 || deck > 4 || pErr != nil || part != 0 && part != 2 || iErr != nil || id == 0 {
		return c, false
	}
	c.slot, c.id, c.op = int((deck-1)*2+part/2), id, q.Get("op")
	switch c.op {
	case "up", "keep":
		return c, len(q) == 4
	case "down":
		div, err := strconv.ParseUint(q.Get("div"), 10, 16)
		if len(q) != 6 || err != nil || !validStemAction(part, div) {
			return c, false
		}
		c.div, c.start = uint32(div), ^uint32(0)
		if value := q.Get("start"); value != "-1" {
			frame, err := strconv.ParseUint(value, 10, 32)
			if err != nil || div>>12 == 3 || uint32(frame) == ^uint32(0) {
				return c, false
			}
			c.start = uint32(frame)
		}
		return c, true
	}
	return c, false
}

// One writer for all listeners. The audio reader maps this inode for its
// lifetime. Read back the slot, including its high-water ID, after a restart.
type stemRollFeed struct {
	mu    sync.Mutex
	path  string
	clock func() uint64
	f     *os.File
}

var stemRollControls = &stemRollFeed{path: "/run/enginex/stem-roll", clock: trackGainMonoNS}

func (s *stemRollFeed) openLocked() error {
	if s.f != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err == nil {
		switch {
		case !info.Mode().IsRegular() || info.Size() > stemRollFeedSize:
			err = errors.New("unexpected stem roll feed")
		case info.Size() < stemRollFeedSize:
			err = f.Truncate(stemRollFeedSize) // only extend, never shrink or replace
		}
	}
	if err != nil {
		f.Close()
		return err
	}
	s.f = f
	return nil
}

// One little-endian slot per deck and part (vocal, drums):
// u32 seq, serial, div, start; u64 posted_ns, id. div=0 is a release.
func (s *stemRollFeed) publish(c stemRollCommand) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openLocked(); err != nil {
		return false, err
	}
	off := int64(c.slot * stemRollSlotSize)
	var b [stemRollSlotSize]byte
	if _, err := s.f.ReadAt(b[:], off); err != nil {
		return false, err
	}
	le := binary.LittleEndian
	seq, serial, div := le.Uint32(b[:]), le.Uint32(b[4:]), le.Uint32(b[8:])
	posted, id := le.Uint64(b[16:]), le.Uint64(b[24:])
	now := s.clock()
	if now == 0 {
		return false, errors.New("no monotonic clock")
	}
	// A restarted UI may have an earlier wall clock after time sync. Only
	// accept lower IDs once the old lease has been dead for several seconds.
	elapsed := posted != 0 && now >= posted
	if c.id < id && (!elapsed || now-posted < stemRollResetAfter) {
		return false, nil
	}
	switch c.op {
	case "down":
		if c.id == id { // duplicates never restart or extend a press
			return false, nil
		}
		serial++
		if serial == 0 {
			serial = 1
		}
		le.PutUint32(b[4:], serial)
		le.PutUint32(b[8:], c.div)
		le.PutUint32(b[12:], c.start)
	case "keep":
		if c.id != id || div == 0 || serial == 0 || seq == 0 || seq&1 != 0 || !elapsed || now-posted >= stemRollLease {
			return false, nil
		}
	case "up":
		// Remember even an up that arrived before its down. A later packet
		// with that ID cannot engage the effect again.
		if c.id == id && div == 0 && seq&1 == 0 {
			return false, nil
		}
		le.PutUint32(b[8:], 0)
	default:
		return false, errors.New("unknown stem roll operation")
	}
	le.PutUint64(b[16:], now)
	le.PutUint64(b[24:], c.id)
	// The reader takes the payload only between two equal, nonzero even
	// sequence numbers. A torn publish stays odd until the next command.
	le.PutUint32(b[:], seq|1)
	if _, err := s.f.WriteAt(b[:4], off); err != nil {
		return false, err
	}
	if _, err := s.f.WriteAt(b[4:], off+4); err != nil {
		return false, err
	}
	next := (seq | 1) + 1
	if next == 0 {
		next = 2
	}
	le.PutUint32(b[:], next)
	_, err := s.f.WriteAt(b[:4], off)
	return err == nil, err
}

func (s *stemRollFeed) post(w http.ResponseWriter, r *http.Request) {
	host, _, ok := localControlAuthority(r.Host, 80)
	if !isLoopbackRequest(r) || !ok || host != "localhost" && !net.ParseIP(host).IsLoopback() ||
		!localControlOriginOK(r) || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" {
		fail(w, http.StatusForbidden, errors.New("local deck control only"))
		return
	}
	c, ok := parseStemRoll(r.URL.RawQuery)
	if !ok || r.Method != http.MethodPost || r.ContentLength != 0 {
		fail(w, http.StatusBadRequest, errors.New("invalid stem roll command"))
		return
	}
	published, err := s.publish(c)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, errors.New("stem roll feed unavailable"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	// Stale or duplicate commands remain idempotent HTTP successes, but
	// a surface must not keep a pad lit for a lease the feed no longer has.
	if !published {
		io.WriteString(w, "{\"ok\":false}\n")
		return
	}
	io.WriteString(w, "{\"ok\":true}\n")
}
