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
	// Partition around the requested start, including any short prefix.
	// No per-segment queue or goroutines: priorities are evaluated lazily.
	offset                           int64
	play, ahead, count, done, cursor int
	rendered                         []uint64
	due                              time.Time
	busy                             bool
}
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
	s.reset(d, req.StartFrame, 3, time.Time{})
	s.writeDeckIndex(deck)
	return nil
}

func (s *LiveScheduler) reset(d *liveDeck, frame int64, ahead int, due time.Time) {
	t := d.track
	t.ring.invalidate(d.generation)
	if s.inflight == t || s.inflight != nil && s.priority == PriorityBackground {
		s.cancel()
	}
	t.due = due
	t.offset = frame % t.core
	t.play = t.index(frame)
	t.ahead = min(ahead, len(t.ring.slots)-1)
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
	// Invalidate at the first touch, not at the end of the debounce: the
	// audio hook must not keep using the previous generation while sliding.
	var due time.Time
	now := time.Now()
	if !debounce || !t.due.After(now) {
		d.generation++
	}
	if debounce {
		due = now.Add(s.opts.DebounceWindow)
	}
	s.reset(d, frame, 2, due)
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
		for i := t.play + 1; i < t.count && i <= t.play+t.ahead; i++ {
			if !t.ring.contains(i) {
				return i
			}
		}
	case PriorityBackground:
		if t.done == t.count || t.ring.victim(t.play, t.ahead) < 0 {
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
		res, remote, err := s.segment(ctx, c, t.reader, q)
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
			if slot := t.ring.victim(t.play, t.ahead); slot >= 0 {
				t.ring.publish(slot, index, res)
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

func (s *LiveScheduler) segment(ctx context.Context, c Client, reader AudioSliceReader, q LiveSegmentRequest) (LiveSegmentResponse, bool, error) {
	var empty LiveSegmentResponse
	count := int64(q.CoreFrames) + int64(q.PadLeft) + int64(q.PadRight)
	pcm, rate, ch, err := reader.ReadSlice(ctx, q.StartFrame-int64(q.PadLeft), count)
	if err != nil || rate != int(q.SampleRate) || ch != int(q.Channels) || int64(len(pcm)) != count*int64(ch) {
		return empty, false, errors.New("invalid audio slice")
	}
	q.PCM = pcm
	request, err := EncodeLiveSegmentRequest(q)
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
	var h [liveResponseHeader]byte
	if _, err := io.ReadFull(resp.Body, h[:]); err != nil {
		return empty, true, err
	}
	n, err := parseLiveResponse(h[:], q)
	if err != nil {
		return empty, true, err
	}
	buf := make([]byte, liveResponseHeader+n+1)
	copy(buf, h[:])
	// Require EOF, not just n bytes; never allocate an untrusted Content-Length.
	got, err := io.ReadFull(resp.Body, buf[liveResponseHeader:])
	if got != n || err != io.ErrUnexpectedEOF {
		return empty, true, errors.New("invalid live response length")
	}
	res, err := DecodeLiveSegmentResponse(buf[:len(buf)-1], q)
	return res, true, err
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
