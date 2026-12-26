// Package history records qualified playback observations without touching Engine databases.
// The store is an opt-in, non-realtime component: a qualified play performs synchronous
// disk I/O. Call it from a trusted telemetry worker, never from the audio callback.
package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	journal   = "remote-history.jsonl"
	stage     = "remote-history.pending"
	maxBudget = 8 << 20
)

var ErrClosed = errors.New("history store closed")

// ByteBudget bounds the combined logical bytes in the two journal files, including
// during replacement. Each half is rounded down to whole filesystem blocks.
// Filesystem-internal journal, inode and directory overhead are not part of this cap.
// The headroom for atomic publication halves the retained-log budget.
type Config struct {
	ByteBudget      int
	MinPlay, MaxGap time.Duration
}

// Generation is a producer-supplied, increasing per-deck PLAY INSTANCE number.
// Allocate it on an actual new play/load; retain it on repeated observations and
// reuse it for delivery retries. It is NOT a track ID or a hash of title/artist.
// At must be a trusted observation clock, not the track's seekable position.
type Event struct {
	Deck          int
	Generation    uint64
	At            time.Time
	Playing       bool
	Artist, Title string
	// Optional independently resolved local basename for portable M3U export.
	// Leave empty for network-only tracks; never pass a signed URL or guessed path.
	Media string
}

type Play struct {
	Session     string `json:"session"`
	Deck        int    `json:"deck"`
	Generation  uint64 `json:"generation"`
	StartedMS   int64  `json:"startedMs"`
	QualifiedMS int64  `json:"qualifiedMs"`
	Artist      string `json:"artist"`
	Title       string `json:"title"`
	Media       string `json:"media,omitempty"`
}

type header struct {
	Version int       `json:"version"`
	Session string    `json:"session"`
	Seen    [4]uint64 `json:"committed"`
}
type slot struct {
	gen                  uint64
	start, last          time.Time
	playing              bool
	artist, title, media string
}
type row struct {
	play Play
	n    int
}

// Store owns exactly two fixed names in a dedicated private directory on local
// POSIX storage. Directory flock excludes competing writers (including recovery).
type Store struct {
	mu     sync.Mutex
	root   *os.Root
	dir    *os.File
	cfg    Config
	limit  int // snapshot limit in whole filesystem blocks
	head   header
	slots  [4]slot
	rows   []row
	bytes  int
	broken error // rename succeeded but directory sync failed: reopen to recover
}

func validID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func validMedia(s string) bool {
	if s == "" {
		return true
	}
	if len(s) > 192 || s[0] == '.' || s != strings.TrimSpace(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._-()", r) {
			return false
		}
	}
	switch strings.ToLower(filepath.Ext(s)) {
	case ".mp3", ".flac", ".wav", ".aiff", ".aif", ".m4a", ".aac", ".ogg", ".alac":
		return true
	}
	return false
}

// ValidMedia reports whether s is a safe local audio basename for exports.
func ValidMedia(s string) bool { return validMedia(s) }

func validMeta(s string) bool { return len(s) <= 512 && utf8.ValidString(s) }
func validMS(ms int64) bool   { return ms > 0 && ms < 253402300800000 }

// Open takes an existing, non-symlink, owner-only directory. The caller provides a
// unique session ID (e.g. a UUID, or the same one to resume after a restart).
// Do not revive IDs of finalized sessions. A distinct session shares the same
// disk budget, rather than creating unbounded per-session directories.
func Open(dir, session string, cfg Config) (*Store, error) {
	if !validID(session) || cfg.ByteBudget < 8192 || cfg.ByteBudget > maxBudget || cfg.MinPlay < time.Millisecond || cfg.MinPlay > time.Hour || cfg.MaxGap < time.Millisecond || cfg.MaxGap > time.Minute {
		return nil, errors.New("invalid history configuration")
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("private history directory required")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	fd, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	s := &Store{root: root, dir: fd, cfg: cfg, head: header{Version: 1, Session: session}}
	fail := func(err error) (*Store, error) { s.Close(); return nil, err }
	got, err := fd.Stat()
	if err != nil {
		return fail(err)
	}
	if !os.SameFile(st, got) {
		return fail(errors.New("history directory changed"))
	}
	block, err := lockDir(fd)
	if err != nil {
		return fail(err)
	}
	if block <= 0 || block > cfg.ByteBudget/2 {
		return fail(errors.New("history budget too small for filesystem block size"))
	}
	s.limit = cfg.ByteBudget / 2 / block * block
	if err = s.load(session); err != nil {
		return fail(err)
	}
	if st, err := root.Lstat(stage); err == nil {
		if !st.Mode().IsRegular() {
			return fail(errors.New("unexpected history staging file type"))
		}
		if err := root.Remove(stage); err != nil {
			return fail(err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}
	return s, nil
}

func (s *Store) load(session string) error {
	st, err := s.root.Lstat(journal)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > int64(s.limit) {
		return errors.New("invalid or over-budget history log")
	}
	f, err := s.root.Open(journal)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(s.limit)+1))
	if err != nil {
		return err
	}
	if len(b) > s.limit || len(b) == 0 || b[len(b)-1] != '\n' {
		return errors.New("incomplete history log")
	}
	first, rest, ok := bytes.Cut(b, []byte("\n"))
	var h header
	if !ok || json.Unmarshal(first, &h) != nil || h.Version != 1 || !validID(h.Session) {
		return errors.New("invalid history header")
	}
	if h.Session == session {
		s.head = h
	}
	// Retained generations must increase per session and physical deck.
	type key struct {
		session string
		deck    int
	}
	high := make(map[key]uint64)
	for len(rest) > 0 {
		raw, next, _ := bytes.Cut(rest, []byte("\n"))
		rest = next
		var p Play
		if json.Unmarshal(raw, &p) != nil || !validID(p.Session) || p.Deck < 1 || p.Deck > 4 || p.Generation == 0 || !validMS(p.StartedMS) || !validMS(p.QualifiedMS) || p.QualifiedMS < p.StartedMS || !validMeta(p.Title) || strings.TrimSpace(p.Title) == "" || !validMeta(p.Artist) || !validMedia(p.Media) {
			return errors.New("invalid history record")
		}
		k := key{p.Session, p.Deck}
		if high[k] >= p.Generation || (p.Session == h.Session && p.Generation > h.Seen[p.Deck-1]) {
			return errors.New("inconsistent play generation")
		}
		high[k] = p.Generation
		if h.Session != session && p.Session == session {
			return errors.New("cannot reopen a finalized session")
		}
		// Compute canonical size as future writes use the standard encoder.
		enc, _ := json.Marshal(p)
		n := len(enc) + 1
		s.rows = append(s.rows, row{p, n})
		s.bytes += n
	}
	return nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return nil
	}
	err := errors.Join(s.dir.Close(), s.root.Close())
	s.root = nil
	s.rows = nil
	return err
}

// Observe accepts an already selected, real playing deck (no synthetic peers or
// preview/scratch-only metadata). A stop can complete the preceding interval.
// A gap > MaxGap restarts qualification: silence and missing telemetry don't count.
// Returns true only when a new play was durably published.
func (s *Store) Observe(e Event) (bool, error) {
	e.At = e.At.Round(0) // qualify and persist against the same clock after an NTP step
	if e.Deck < 1 || e.Deck > 4 || e.Generation == 0 || e.At.IsZero() || !validMS(e.At.UnixMilli()) || !validMeta(e.Artist) || !validMeta(e.Title) || !validMedia(e.Media) {
		return false, errors.New("invalid history event")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return false, ErrClosed
	}
	if s.broken != nil {
		return false, s.broken
	}
	i := e.Deck - 1
	c := s.slots[i]
	if e.Generation <= s.head.Seen[i] || e.Generation < c.gen || e.At.Before(c.last) {
		return false, nil
	}
	if e.Generation != c.gen {
		c = slot{gen: e.Generation}
	}
	active := c.playing && e.At.Sub(c.last) <= s.cfg.MaxGap
	if !active {
		c.start = e.At
	}
	if e.Playing {
		if strings.TrimSpace(e.Title) != "" {
			c.title = e.Title
		}
		if e.Artist != "" {
			c.artist = e.Artist
		}
		if e.Media != "" {
			c.media = e.Media
		}
	}
	if active && c.title != "" && e.At.Sub(c.start) >= s.cfg.MinPlay {
		p := Play{s.head.Session, e.Deck, e.Generation, c.start.UnixMilli(), e.At.UnixMilli(), c.artist, c.title, c.media}
		if err := s.append(p); err != nil {
			return false, err
		}
		c.last = e.At
		c.playing = e.Playing
		s.slots[i] = c
		return true, nil
	}
	c.last = e.At
	c.playing = e.Playing
	s.slots[i] = c
	return false, nil
}

// append publishes a complete bounded snapshot. Only qualified transitions hit
// disk; errors before rename retain the old file. Crash recovery never treats a
// partly written staging file as authoritative.
func (s *Store) append(p Play) error {
	h := s.head
	h.Seen[p.Deck-1] = p.Generation
	prefix, _ := json.Marshal(h)
	line, _ := json.Marshal(p)
	n := len(line) + 1
	total := len(prefix) + 1 + n + s.bytes
	cut := 0
	for total > s.limit && cut < len(s.rows) {
		total -= s.rows[cut].n
		cut++
	}
	if total > s.limit {
		return errors.New("play exceeds history budget")
	}
	f, err := s.root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer s.root.Remove(stage)
	var b bytes.Buffer
	b.Grow(total)
	b.Write(prefix)
	b.WriteByte('\n')
	enc := json.NewEncoder(&b)
	for _, r := range s.rows[cut:] {
		if err = enc.Encode(r.play); err != nil {
			break
		}
	}
	if err == nil {
		b.Write(line)
		b.WriteByte('\n')
		_, err = b.WriteTo(f)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = s.root.Rename(stage, journal); err != nil {
		return err
	}
	if err = s.dir.Sync(); err != nil {
		s.broken = fmt.Errorf("history publication uncertain; reopen: %w", err)
		return s.broken
	}
	s.rows = slices.Delete(s.rows, 0, cut)
	s.rows = append(s.rows, row{p, n})
	s.bytes = total - len(prefix) - 1
	s.head = h
	return nil
}

// Snapshot returns retained plays for one session (not an unlimited archive).
func (s *Store) Snapshot(session string) ([]Play, error) {
	if !validID(session) {
		return nil, errors.New("invalid session ID")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return nil, ErrClosed
	}
	if s.broken != nil {
		return nil, s.broken
	}
	var out []Play
	for _, r := range s.rows {
		if r.play.Session == session {
			out = append(out, r.play)
		}
	}
	slices.SortStableFunc(out, func(a, b Play) int {
		if a.StartedMS < b.StartedMS {
			return -1
		}
		if a.StartedMS > b.StartedMS {
			return 1
		}
		return 0
	})
	return out, nil
}

// SnapshotAll returns the retained plays from every session, ordered by start
// time. The store keeps only its bounded journal, so this is also bounded.
func (s *Store) SnapshotAll() ([]Play, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return nil, ErrClosed
	}
	if s.broken != nil {
		return nil, s.broken
	}
	out := make([]Play, 0, len(s.rows))
	for _, r := range s.rows {
		out = append(out, r.play)
	}
	slices.SortStableFunc(out, func(a, b Play) int {
		if a.StartedMS < b.StartedMS {
			return -1
		}
		if a.StartedMS > b.StartedMS {
			return 1
		}
		return 0
	})
	return out, nil
}

// Clear durably removes every retained play while keeping the current session
// available for new observations.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return ErrClosed
	}
	if s.broken != nil {
		return s.broken
	}
	h := header{Version: 1, Session: s.head.Session}
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	f, err := s.root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(append(b, '\n'))
	syncErr := f.Sync()
	closeErr := f.Close()
	if err = errors.Join(writeErr, syncErr, closeErr); err != nil {
		_ = s.root.Remove(stage)
		return err
	}
	if err = s.root.Rename(stage, journal); err != nil {
		_ = s.root.Remove(stage)
		return err
	}
	if err = s.dir.Sync(); err != nil {
		s.broken = fmt.Errorf("history clear publication uncertain; reopen: %w", err)
		return s.broken
	}
	s.rows = nil
	s.bytes = 0
	s.head = h
	s.slots = [4]slot{}
	return nil
}
