//go:build unix

package stems

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var ErrExternalComputeRequired = errors.New("real-time stems requires an online external compute renderer (local computation is disabled)")

// Implementations must respect cancellation and return interleaved signed
// PCM16. The scheduler closes readers implementing io.Closer after last use.
type AudioSliceReader interface {
	ReadSlice(ctx context.Context, startFrame, frameCount int64) (pcm []int16, sampleRate, channels int, err error)
}

// LiveSchedulerOptions defaults to sixteen four-second slots, one second
// of context per side and a 100 ms scrub debounce. The shared 48 MiB budget
// includes *all* decks on a scheduler, and sixteen slots take nearly all of it
// for one stereo track: pass LiveSlotsForDecks to admit as many concurrent
// tracks as the model has decks. A load over budget stays in passthrough.
type LiveSchedulerOptions struct {
	Enabled                              bool
	VocalRadar                           bool   // retain measured 125 ms bins for this controller
	Target                               string // resolved external route only: lan or server
	Client                               Client
	Offer                                Offer
	HTTPClient                           *http.Client
	OpenSliceReader                      func(context.Context, string) (AudioSliceReader, int64, int, int, error)
	SegmentSeconds, PadSeconds, NumSlots int
	DebounceWindow                       time.Duration
	SHMDir                               string
	IndexPath                            string
}

type TrackLoadSpec struct {
	TrackPath               string
	StartFrame, TotalFrames int64
	SampleRate              int
}
type FrameRange struct {
	StartFrame int64 `json:"startFrame"`
	EndFrame   int64 `json:"endFrame"` // exclusive
}
type DeckLiveCoverage struct {
	Enabled               bool         `json:"enabled"`
	Active                bool         `json:"active"`
	ExternalComputeOnline bool         `json:"externalComputeOnline"`
	BackendName           string       `json:"backendName"`
	Endpoint              string       `json:"endpoint"`
	Generation            uint64       `json:"generation"`
	ReadyRanges           []FrameRange `json:"readyRanges"` // resident, not evicted
	Progress              float64      `json:"progress"`    // fraction of unique cores rendered this generation
	SegmentsDone          int          `json:"segmentsDone"`
	SegmentsTotal         int          `json:"segmentsTotal"`
	SampleRate            int          `json:"sampleRate,omitempty"`
	LastError             string       `json:"lastError"`
	SHMPath               string       `json:"-"` // pass directly to the hook, never the browser
}

const (
	PriorityImmediate = iota
	PriorityLookahead
	PriorityBackground
	liveDeckCount   = 4
	maxLiveSegments = 1 << 20 // at most 128 KiB progress bitmap per deck
)

type liveTrack struct {
	reader           AudioSliceReader
	rate, channels   int
	total, core, pad int64
	ring             *liveRing
	vocal            *liveVocalCache
	// Partition around the requested start, including any short prefix.
	// No per-segment queue or goroutines: priorities are evaluated lazily.
	offset                           int64
	play, ahead, count, done, cursor int
	at                               int64      // the last place the deck was heard of
	loop                             FrameRange // the loop that is set, or the stretch the deck has come back in; empty while it only goes on
	set                              loopState  // whether the deck has told that loop, or only its jumps
	rendered                         []uint64
	due                              time.Time
	busy                             bool
}
type loopState uint8

const (
	loopSeen loopState = iota // found out from the deck's jumps
	loopOpen                  // IN is pressed, OUT is still to come
	loopSet
)

type liveDeck struct {
	generation uint64
	opening    context.CancelFunc
	openGate   chan struct{}
	track      *liveTrack
	lastError  string
}

type LiveScheduler struct {
	mu       sync.Mutex
	opts     LiveSchedulerOptions
	http     http.Client
	decks    [liveDeckCount]liveDeck
	closed   bool
	mapped   int
	next     int
	wake     chan struct{}
	wg       sync.WaitGroup
	inflight *liveTrack
	cancel   context.CancelFunc
	priority int
	index    *liveIndexWriter
}

func NewLiveScheduler(o LiveSchedulerOptions) *LiveScheduler {
	if o.OpenSliceReader == nil {
		o.OpenSliceReader = openLiveWAV
	}
	if o.DebounceWindow <= 0 {
		o.DebounceWindow = 100 * time.Millisecond
	}
	if o.SegmentSeconds == 0 {
		o.SegmentSeconds = liveDefaultSegmentSeconds
	}
	if o.PadSeconds == 0 {
		o.PadSeconds = 1
	}
	if o.NumSlots == 0 {
		o.NumSlots = liveMaxSlots
	}
	s := &LiveScheduler{opts: o, wake: make(chan struct{}, 1), index: newLiveIndexWriter(o.IndexPath, o.SHMDir)}
	for i := range s.decks {
		s.decks[i].openGate = make(chan struct{}, 1)
	}
	if o.HTTPClient != nil {
		s.http = *o.HTTPClient
	} else {
		s.http.Transport = &http.Transport{MaxIdleConns: 1, IdleConnTimeout: 10 * time.Second}
	}
	// Never follow a redirect with track data, even to another LAN peer.
	s.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	s.wg.Add(1)
	go s.run()
	return s
}

func (s *LiveScheduler) online() bool {
	o := s.opts
	return !s.closed && (o.Target == "lan" || o.Target == "server") && ValidEndpoint(o.Client.Endpoint) &&
		o.Offer.Realtime && o.Offer.RealtimeProtocol == 1 && IsNeural(o.Offer.Backend)
}
func (s *LiveScheduler) allowed() bool { return s.opts.Enabled && s.online() }

// SetRenderer consumes a trusted, fresh health and settings snapshot, never
// event fields. Call on configuration changes and health loss, including
// while idle. A new endpoint requires an explicit new track load.
func (s *LiveScheduler) SetRenderer(enabled bool, target string, c Client, o Offer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return os.ErrClosed
	}
	old := s.opts
	s.opts.Enabled, s.opts.Target, s.opts.Client, s.opts.Offer = enabled, target, c, o
	if old.Enabled != enabled || old.Target != target || old.Client != c || old.Offer != o {
		for i := range s.decks {
			s.clear(&s.decks[i], "")
		}
	}
	if enabled && !s.online() {
		return ErrExternalComputeRequired
	}
	return nil
}

func (s *LiveScheduler) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func closeLiveReader(r AudioSliceReader) {
	if c, ok := r.(io.Closer); ok {
		c.Close()
	}
}
func (s *LiveScheduler) writeDeckIndex(deck int) {
	if s.index == nil || deck < 1 || deck > liveDeckCount {
		return
	}
	d := &s.decks[deck-1]
	var entry liveIndexEntry
	entry.Generation = d.generation
	if t := d.track; t != nil && s.allowed() {
		entry.Active = true
		entry.TotalFrames = uint64(t.total)
		entry.SampleRate = uint32(t.rate)
		entry.Channels = uint32(t.channels)
		entry.TrackHash = t.ring.header.TrackHash
		entry.SHMPath = t.ring.path
	}
	_ = s.index.writeDeck(deck, entry)
}
func (s *LiveScheduler) clear(d *liveDeck, msg string) error {
	d.generation++
	d.lastError = msg
	if d.opening != nil {
		d.opening()
		d.opening = nil
	}
	t := d.track
	if t == nil {
		return nil
	}
	d.track = nil
	for i := range s.decks {
		if &s.decks[i] == d {
			s.writeDeckIndex(i + 1)
			break
		}
	}
	t.ring.invalidate(d.generation)
	if s.inflight == t {
		s.cancel()
	}
	s.mapped -= len(t.ring.mem)
	err := t.ring.close()
	if !t.busy {
		closeLiveReader(t.reader)
	}
	return err
}

func (s *LiveScheduler) Close() error {
	s.mu.Lock()
	var err error
	if !s.closed {
		s.closed = true
		for i := range s.decks {
			err = errors.Join(err, s.clear(&s.decks[i], ""))
		}
		s.signal()
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.http.CloseIdleConnections()
	err = errors.Join(err, s.index.close())
	return err
}

func (s *LiveScheduler) OnTrackUnload(deck int) {
	if deck < 1 || deck > liveDeckCount {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clear(&s.decks[deck-1], "")
}

func (s *LiveScheduler) OnTrackLoad(deck int, req TrackLoadSpec) error {
	return s.OnTrackLoadContext(context.Background(), deck, req)
}

// OnTrackLoadContext makes opening and reserving a track cancellable. After
// success, the track lives until replacement, policy loss, unload or Close.
func (s *LiveScheduler) OnTrackLoadContext(ctx context.Context, deck int, req TrackLoadSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deck < 1 || deck > liveDeckCount {
		return errors.New("invalid live deck")
	}
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return err
	}
	if !s.allowed() {
		s.mu.Unlock()
		return ErrExternalComputeRequired
	}
	d := &s.decks[deck-1]
	s.clear(d, "")
	gen := d.generation
	o := s.opts
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	d.opening = cancel
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	defer cancel()
	// Hand over a cancelled predecessor's reader and mmap budget before
	// opening its replacement. Older waiters cannot evict a newer track.
	select {
	case d.openGate <- struct{}{}:
		defer func() { <-d.openGate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r, total, rate, ch, err := o.OpenSliceReader(ctx, req.TrackPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != d.generation || !s.allowed() {
		closeLiveReader(r)
		return context.Canceled
	}
	defer func() {
		if d.generation == gen {
			d.opening = nil
		}
	}()
	fail := func(e error) error {
		closeLiveReader(r)
		d.lastError = e.Error()
		return e
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if err != nil || r == nil {
		return fail(errors.New("cannot open live audio source"))
	}
	if req.StartFrame < 0 || req.StartFrame >= total || req.TotalFrames != 0 && req.TotalFrames != total ||
		req.SampleRate != 0 && req.SampleRate != rate || o.PadSeconds < 0 || o.PadSeconds > 8 {
		return fail(errors.New("invalid live track geometry"))
	}
	frames, stride, size, err := liveLayout(rate, ch, o.SegmentSeconds, o.NumSlots)
	if err != nil {
		return fail(err)
	}
	if total > int64(maxLiveSegments-1)*int64(frames) {
		return fail(errors.New("live track too long"))
	}
	if size > liveCacheBudget-s.mapped {
		return fail(errors.New("live shared memory budget exhausted"))
	}
	// Reserve under the mutex, but do not stall other decks or the
	// renderer watchdog while allocating the backing storage.
	s.mapped += size
	s.mu.Unlock()
	ring, err := newLiveRing(ctx, o.SHMDir, deck, req.TrackPath, rate, ch, frames, o.NumSlots, stride, total)
	s.mu.Lock()
	if gen != d.generation || !s.allowed() || ctx.Err() != nil || err != nil {
		s.mapped -= size
		if ring != nil {
			ring.close()
		}
		if gen != d.generation || !s.allowed() {
			closeLiveReader(r)
			return context.Canceled
		}
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		return fail(errors.New("cannot allocate live shared memory"))
	}
	d.track = &liveTrack{reader: r, rate: rate, channels: ch, total: total, core: int64(frames), pad: int64(rate * o.PadSeconds), ring: ring}
	if o.VocalRadar {
		d.track.vocal = newLiveVocalCache(total, int64(rate))
	}
	s.reset(d, req.StartFrame, req.StartFrame, 3, time.Time{})
	s.writeDeckIndex(deck)
	return nil
}

// reset begins anew around frame, with a piece that begins at from.
func (s *LiveScheduler) reset(d *liveDeck, from, frame int64, ahead int, due time.Time) {
	t := d.track
	t.ring.invalidate(d.generation)
	if t.vocal != nil {
		clear(t.vocal.pending)
	}
	if s.inflight == t || s.inflight != nil && s.priority == PriorityBackground {
		s.cancel()
	}
	t.due = due
	t.offset = from % t.core
	t.play, t.at = t.index(frame), frame
	room := len(t.ring.slots) - 1
	if room > 2 {
		room-- // one piece stays for the place the deck has just come from
	}
	t.ahead = min(ahead, room)
	t.count = t.index(t.total-1) + 1
	t.cursor, t.done = 0, 0
	words := (t.count + 63) / 64
	if cap(t.rendered) < words {
		t.rendered = make([]uint64, words)
	} else {
		t.rendered = t.rendered[:words]
		clear(t.rendered)
	}
	s.signal()
}

// wanted lists the pieces that stay in memory, the most needed first and no more than there is room for: the one that plays and the next one; in a
// loop the two it begins with, however long it is, for the deck comes back to them at every pass, and all of its pieces as long as they fit; then
// those further ahead. The first of them are also made when they are not there. The one behind comes last and only stays: a beat jump and a cue
// just passed go back to it.
func (t *liveTrack) wanted() (pieces []int, made int) {
	room := len(t.ring.slots)
	pieces = make([]int, 0, room)
	add := func(i int) {
		if i >= 0 && i < t.count && len(pieces) < room && !slices.Contains(pieces, i) {
			pieces = append(pieces, i)
		}
	}
	play, first, last := t.play, t.index(t.loop.StartFrame), t.index(max(0, t.loop.EndFrame-1))
	loop := t.loop.EndFrame > 0 && first <= play && play <= last+1
	if loop && t.set == loopSet {
		play = min(play, last) // it turns at its end, wherever we hear of the deck
	}
	add(play)
	add(play + 1)
	if loop {
		add(first)
		add(first + 1)
		if last+1-first < room { // with the one behind its end, where the deck goes on when it leaves the loop
			for i := first + 2; i <= last+1; i++ {
				add(i)
			}
		}
	}
	for i := play + 2; i <= play+t.ahead; i++ {
		add(i)
	}
	made = len(pieces)
	add(play - 1)
	return pieces, made
}

// moved notes where the deck is. A step back is the start of a loop nobody has told us of; half a second past the end the deck has left it.
func (t *liveTrack) moved(frame int64, back bool) {
	switch {
	case t.set == loopSet:
	case t.set == loopOpen:
		t.loop.EndFrame = max(frame, t.loop.StartFrame) + 1
	case back && t.at-frame <= int64(len(t.ring.slots))*t.core:
		// An unreported ROLL or slip loop is safe to infer while its span fits
		// in the resident pieces. Longer jumps are ordinary seeks.
		t.loop = FrameRange{frame, max(t.at, frame) + 1}
	case back:
		t.loop = FrameRange{}
	case frame < t.loop.StartFrame || frame > t.loop.EndFrame+int64(t.rate)/2:
		t.loop = FrameRange{}
	}
	t.at = frame
}

// OnLoop notes the loop that is set on a deck, in the song's frames, as soon as it is set: its first pieces are still there then. At the end of a
// longer one they were gone, and the whole song played until they were made again (#606). Without an end IN is pressed and OUT still to come, the
// zero FrameRange takes the loop away. EndFrame -1 means IN at frame zero. False: that deck has no song here yet.
func (s *LiveScheduler) OnLoop(deck int, loop FrameRange) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.allowed() || deck < 1 || deck > liveDeckCount || s.decks[deck-1].track == nil {
		return false
	}
	t := s.decks[deck-1].track
	switch {
	case loop.EndFrame > loop.StartFrame && loop.StartFrame >= 0:
		t.set, t.loop = loopSet, FrameRange{loop.StartFrame, min(loop.EndFrame, t.total)}
	case loop.StartFrame > 0 || loop.StartFrame == 0 && loop.EndFrame == -1:
		t.set, t.loop = loopOpen, FrameRange{loop.StartFrame, max(t.at, loop.StartFrame) + 1}
	default:
		t.set, t.loop = loopSeen, FrameRange{}
	}
	s.signal()
	return true
}

func (t *liveTrack) index(frame int64) int {
	if t.offset == 0 {
		return int(frame / t.core)
	}
	if frame < t.offset {
		return 0
	}
	return 1 + int((frame-t.offset)/t.core)
}
func (t *liveTrack) bounds(i int) (start, core int64) {
	if t.offset != 0 {
		if i == 0 {
			return 0, t.offset
		}
		i--
	}
	start = t.offset + int64(i)*t.core
	return start, min(t.core, t.total-start)
}

// OnSeek is the non-debounced cue/jump path.
func (s *LiveScheduler) OnSeek(deck int, targetFrame int64) error {
	return s.seek(deck, targetFrame, false)
}
func (s *LiveScheduler) OnSeekOrSlide(deck int, targetFrame int64) error {
	return s.seek(deck, targetFrame, true)
}
func (s *LiveScheduler) seek(deck int, frame int64, debounce bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.allowed() {
		return ErrExternalComputeRequired
	}
	if deck < 1 || deck > liveDeckCount {
		return errors.New("invalid live deck")
	}
	d := &s.decks[deck-1]
	t := d.track
	if t == nil || frame < 0 || frame >= t.total {
		return errors.New("invalid live seek")
	}
	var due time.Time
	now := time.Now()
	if debounce {
		due = now.Add(s.opts.DebounceWindow)
	}
	// The piece of that place is in memory: a loop begins again, a beat jump, a cue close by, a hand on the platter. Pieces lie by the
	// song's own frames, so all of them still count. Thrown away, the whole song played at every pass of a loop until its first piece was
	// made again, with the parts the DJ had taken out (#606).
	t.moved(frame, frame < t.at)
	if i := t.index(frame); t.ring.contains(i) {
		t.play, t.due = i, due
		s.signal()
		return nil
	}
	// Invalidate at the first touch, not at the end of the debounce: the
	// audio hook must not keep using the previous generation while sliding.
	if !debounce || !t.due.After(now) || atomic.LoadUint32(&t.ring.header.Active) != 0 {
		d.generation++
	}
	// We hear of a jump up to a tenth of a second after it, one time later than the next. The pieces begin a bit before that place: the next press
	// of the same cue, and the next pass of a loop nobody has told us of, find theirs.
	s.reset(d, max(0, frame-int64(t.rate)/4), frame, 2, due)
	s.writeDeckIndex(deck)
	return nil
}
func (s *LiveScheduler) OnPlayheadAdvance(deck int, frame int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.allowed() || deck < 1 || deck > liveDeckCount {
		return
	}
	t := s.decks[deck-1].track
	if t == nil || frame < 0 || frame >= t.total || time.Now().Before(t.due) {
		return
	}
	t.moved(frame, false)
	i := t.index(frame)
	if t.play != i {
		t.play = i
		if s.inflight != nil && s.priority == PriorityBackground && !t.ring.contains(i) {
			s.cancel()
		}
		s.signal()
	}
}

func (s *LiveScheduler) Coverage(deck int) DeckLiveCoverage {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := DeckLiveCoverage{Enabled: !s.closed && s.opts.Enabled, ExternalComputeOnline: s.online(), BackendName: s.opts.Offer.Backend, ReadyRanges: []FrameRange{}}
	if c.ExternalComputeOnline {
		c.Endpoint = s.opts.Client.Endpoint
	}
	if deck < 1 || deck > liveDeckCount {
		return c
	}
	d := &s.decks[deck-1]
	c.Generation, c.LastError = d.generation, d.lastError
	if t := d.track; t != nil {
		c.SHMPath = t.ring.path
		c.Active = atomic.LoadUint32(&t.ring.header.Active) != 0
		c.SegmentsDone, c.SegmentsTotal = t.done, t.count
		c.SampleRate = t.rate
		c.Progress = float64(t.done) / float64(t.count)
		for _, p := range t.ring.slots {
			if p.age != 0 {
				c.ReadyRanges = append(c.ReadyRanges, p.FrameRange)
			}
		}
		slices.SortFunc(c.ReadyRanges, func(a, b FrameRange) int {
			if a.StartFrame < b.StartFrame {
				return -1
			}
			if a.StartFrame > b.StartFrame {
				return 1
			}
			return 0
		})
	}
	return c
}

// ActiveDeckMask returns a bitmask (bit d-1 for 1-based deck d) of decks that
// currently have an enabled external-compute live stems ring attached.
func (s *LiveScheduler) ActiveDeckMask() uint32 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.allowed() {
		return 0
	}
	var mask uint32
	for i := range s.decks {
		if s.decks[i].track != nil {
			mask |= 1 << i
		}
	}
	return mask
}

func (t *liveTrack) pick(priority int) int {
	switch priority {
	case PriorityImmediate:
		if !t.ring.contains(t.play) {
			return t.play
		}
	case PriorityLookahead:
		pieces, made := t.wanted()
		for _, i := range pieces[1:made] {
			if !t.ring.contains(i) {
				return i
			}
		}
	case PriorityBackground:
		if pieces, _ := t.wanted(); t.done == t.count || t.ring.victim(t.play, pieces) < 0 {
			return -1
		}
		for t.cursor < t.count && (t.rendered[t.cursor/64]&(1<<(t.cursor%64))) != 0 {
			t.cursor++
		}
		if t.cursor < t.count {
			return t.cursor
		}
	}
	return -1
}

// One worker for all decks and one cancellable HTTP request at a time. A
// priority sweep with round-robin ties keeps background off the hot path.
func (s *LiveScheduler) pick() (*liveDeck, int, time.Time) {
	var deadline time.Time
	if s.allowed() {
		now := time.Now()
		for priority := PriorityImmediate; priority <= PriorityBackground; priority++ {
			for n := 0; n < len(s.decks); n++ {
				i := (s.next + n) % len(s.decks)
				d := &s.decks[i]
				t := d.track
				if t == nil {
					continue
				}
				if t.due.After(now) {
					if deadline.IsZero() || t.due.Before(deadline) {
						deadline = t.due
					}
					continue
				}
				if j := t.pick(priority); j >= 0 {
					s.next = (i + 1) % len(s.decks)
					s.priority = priority
					return d, j, time.Time{}
				}
			}
			// Do not start a long background separation during a slide.
			if !deadline.IsZero() {
				break
			}
		}
	}
	return nil, -1, deadline
}

func (s *LiveScheduler) run() {
	defer s.wg.Done()
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		d, index, deadline := s.pick()
		if d == nil {
			s.mu.Unlock()
			if deadline.IsZero() {
				<-s.wake
			} else {
				timer := time.NewTimer(time.Until(deadline))
				select {
				case <-timer.C:
				case <-s.wake:
					timer.Stop()
				}
			}
			continue
		}
		t, gen, c := d.track, d.generation, s.opts.Client
		start, core := t.bounds(index)
		q := LiveSegmentRequest{
			Generation: gen, StartFrame: start, TotalFrames: t.total, SampleRate: uint32(t.rate), Channels: uint16(t.channels),
			CoreFrames: uint32(core), PadLeft: uint32(min(start, t.pad)), PadRight: uint32(min(t.total-start-core, t.pad)),
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		s.inflight, s.cancel = t, cancel
		t.busy = true
		s.mu.Unlock()
		res, remote, err := s.segment(ctx, c, t.reader, &q)
		var bins []liveVocalBin
		if t.vocal != nil && err == nil && ctx.Err() == nil {
			bins = measureLiveVocals(q, res)
		}
		s.mu.Lock()
		t.busy = false
		s.inflight, s.cancel = nil, nil
		if ctx.Err() == context.DeadlineExceeded && err == nil {
			err = ctx.Err()
		}
		stale := ctx.Err() == context.Canceled || d.track != t || d.generation != gen || !s.allowed()
		cancel()
		switch {
		case d.track != t:
			closeLiveReader(t.reader)
		case stale: // no state or PCM from a cancelled seek, even if HTTP succeeded
		case err != nil && remote:
			s.opts.Offer.Realtime = false
			for i := range s.decks {
				s.clear(&s.decks[i], ErrExternalComputeRequired.Error())
			}
		case err != nil:
			s.clear(d, "live audio slice failed")
		default:
			pieces, _ := t.wanted()
			if slot := t.ring.victim(t.play, pieces); slot >= 0 {
				t.ring.publish(slot, index, res)
				if len(bins) > 0 {
					t.recordVocals(bins)
				}
				mask := uint64(1) << (index % 64)
				if t.rendered[index/64]&mask == 0 {
					t.done++
					t.rendered[index/64] |= mask
				}
			}
		}
		s.mu.Unlock()
	}
}

func (s *LiveScheduler) segment(ctx context.Context, c Client, reader AudioSliceReader, q *LiveSegmentRequest) (LiveSegmentResponse, bool, error) {
	var empty LiveSegmentResponse
	count := int64(q.CoreFrames) + int64(q.PadLeft) + int64(q.PadRight)
	pcm, rate, ch, err := reader.ReadSlice(ctx, q.StartFrame-int64(q.PadLeft), count)
	if err != nil || rate != int(q.SampleRate) || ch != int(q.Channels) || int64(len(pcm)) != count*int64(ch) {
		return empty, false, errors.New("invalid audio slice")
	}
	q.PCM = pcm
	request, err := EncodeLiveSegmentRequest(*q)
	if err != nil {
		return empty, false, err
	}
	if err := ctx.Err(); err != nil {
		return empty, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.Endpoint, "/")+"/v1/stems/segment", bytes.NewReader(request))
	if err != nil {
		return empty, true, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if c.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.Secret)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return empty, true, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return empty, true, fmt.Errorf("live segment: status %d", resp.StatusCode)
	}
	res, err := readLiveSegmentResponse(resp.Body, *q)
	return res, true, err
}

// readLiveSegmentResponse keeps the HTTP payload out of a second, full-size
// buffer. Decode into private PCM; only a complete, validated response can be
// considered for publication by run's generation and cancellation checks.
func readLiveSegmentResponse(body io.Reader, q LiveSegmentRequest) (LiveSegmentResponse, error) {
	var empty LiveSegmentResponse
	if _, err := q.payloadSize(); err != nil {
		return empty, err
	}
	var h [liveResponseHeader]byte
	if _, err := io.ReadFull(body, h[:]); err != nil {
		return empty, err
	}
	n, err := parseLiveResponse(h[:], q)
	if err != nil {
		return empty, err
	}

	// Keep each PCM block even and leave room for an EOF probe in the
	// last read. Never size allocations from an HTTP Content-Length.
	const block = (64 << 10) - 2
	buf := make([]byte, min(block, n)+1)
	pcm := make([]int16, n/2)
	for off := 0; off < n; {
		size := min(block, n-off)
		read := size
		if off+size == n {
			read++
		}
		// ReadFull would turn a clean EOF after the last sample into
		// ErrUnexpectedEOF, indistinguishable from a truncated HTTP body.
		got := 0
		for got < read {
			count, err := body.Read(buf[got:read])
			got += count
			if err != nil {
				if err != io.EOF || off+got != n {
					return empty, errLiveLength
				}
				break
			}
		}
		if got != size {
			return empty, errLiveLength
		}
		dst := pcm[off/2 : (off+size)/2]
		for i := range dst {
			dst[i] = int16(binary.LittleEndian.Uint16(buf[2*i:]))
		}
		off += size
	}
	return LiveSegmentResponse{
		Generation: q.Generation, StartFrame: q.StartFrame, CoreFrames: q.CoreFrames,
		SampleRate: q.SampleRate, Channels: q.Channels, PackedStems: h[34], PCM: pcm,
	}, nil
}

// WAVSliceReader holds one descriptor rather than reopening the path on a
// seek (the path may now name another file). PCM16 RIFF/WAVE only; other
// formats require a trusted OpenSliceReader, never a local separator.
type WAVSliceReader struct {
	f              *os.File
	data, total    int64
	rate, channels int
}

func openLiveWAV(ctx context.Context, path string) (AudioSliceReader, int64, int, int, error) {
	r, err := newWAVSliceReader(ctx, path)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	return r, r.total, r.rate, r.channels, nil
}

func NewWAVSliceReader(path string) (*WAVSliceReader, error) {
	return newWAVSliceReader(context.Background(), path)
}
func newWAVSliceReader(ctx context.Context, path string) (*WAVSliceReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	r := &WAVSliceReader{f: f}
	if err := r.parse(ctx); err != nil {
		f.Close()
		return nil, err
	}
	return r, nil
}
func (r *WAVSliceReader) parse(ctx context.Context) error {
	invalid := errors.New("expected mono or stereo PCM16 RIFF/WAVE")
	st, err := r.f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return invalid
	}
	var b [16]byte
	le := binary.LittleEndian
	if _, err := r.f.ReadAt(b[:12], 0); err != nil || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return invalid
	}
	end := int64(le.Uint32(b[4:])) + 8
	if end > st.Size() {
		return invalid
	}
	for pos, chunks := int64(12), 0; pos+8 <= end && chunks < 4096; chunks++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := r.f.ReadAt(b[:8], pos); err != nil {
			return err
		}
		pos += 8
		size := int64(le.Uint32(b[4:]))
		if size > end-pos {
			return invalid
		}
		switch string(b[:4]) {
		case "fmt ":
			if size < 16 || r.rate != 0 {
				return invalid
			}
			if _, err := r.f.ReadAt(b[:], pos); err != nil {
				return err
			}
			r.rate, r.channels = int(le.Uint32(b[4:])), int(le.Uint16(b[2:]))
			if le.Uint16(b[:]) != 1 || le.Uint16(b[14:]) != 16 || r.rate < 8000 || r.rate > 192000 ||
				r.channels < 1 || r.channels > 2 || int(le.Uint16(b[12:])) != 2*r.channels || int(le.Uint32(b[8:])) != 2*r.channels*r.rate {
				return invalid
			}
		case "data":
			if r.rate == 0 || size == 0 || size%int64(2*r.channels) != 0 {
				return invalid
			}
			r.data, r.total = pos, size/int64(2*r.channels)
			return nil
		}
		pos += size + size%2
	}
	return invalid
}
func (r *WAVSliceReader) Close() error { return r.f.Close() }
func (r *WAVSliceReader) ReadSlice(ctx context.Context, start, count int64) ([]int16, int, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	width := int64(2 * r.channels)
	if start < 0 || count <= 0 || count > r.total-start || count > liveMaxPayload/width {
		return nil, 0, 0, errors.New("invalid WAV slice")
	}
	pcm := make([]int16, count*int64(r.channels))
	b := make([]byte, min(count*width, 64<<10))
	for off := int64(0); off < count*width; {
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, err
		}
		chunk := b[:min(int64(len(b)), count*width-off)]
		if _, err := r.f.ReadAt(chunk, r.data+start*width+off); err != nil {
			return nil, 0, 0, err
		}
		for i := 0; i < len(chunk); i += 2 {
			pcm[int(off)/2+i/2] = int16(binary.LittleEndian.Uint16(chunk[i:]))
		}
		off += int64(len(chunk))
	}
	return pcm, r.rate, r.channels, nil
}
