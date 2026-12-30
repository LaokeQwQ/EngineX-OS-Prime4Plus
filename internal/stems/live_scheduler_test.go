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
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type schedulerPCM struct{ rate, channels int }

func (p schedulerPCM) ReadSlice(ctx context.Context, start, count int64) ([]int16, int, int, error) {
	buf := make([]int16, count*int64(p.channels))
	for i := range buf {
		buf[i] = int16(start + int64(i/p.channels))
	}
	return buf, p.rate, p.channels, ctx.Err()
}

type schedulerTransport func(context.Context, LiveSegmentRequest) (*http.Response, error)

func (f schedulerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	if r.Method != "POST" || r.URL.Path != "/v1/stems/segment" || r.Header.Get("Authorization") != "Bearer test-only" {
		return nil, errors.New("incorrect live request route")
	}
	buf, err := io.ReadAll(r.Body)
	if err != nil || len(buf) < 56 {
		return nil, errors.New("short live request")
	}
	q, n, err := parseLiveRequest(buf[:56])
	if err != nil || n != len(buf)-56 {
		return nil, errors.New("incorrect request length")
	}
	if int16(binary.LittleEndian.Uint16(buf[56:])) != int16(q.StartFrame-int64(q.PadLeft)) {
		return nil, errors.New("wrong live context")
	}
	return f(r.Context(), q)
}

func schedulerResponse(q LiveSegmentRequest) (*http.Response, error) {
	le := binary.LittleEndian
	n := int(q.CoreFrames) * int(q.Channels) * 3 * 2
	b := make([]byte, 40+n)
	copy(b, "EXLR")
	le.PutUint16(b[4:], 1)
	le.PutUint64(b[8:], q.Generation)
	le.PutUint64(b[16:], uint64(q.StartFrame))
	le.PutUint32(b[24:], q.CoreFrames)
	le.PutUint32(b[28:], q.SampleRate)
	le.PutUint16(b[32:], q.Channels)
	b[34] = 3
	le.PutUint32(b[36:], uint32(n))
	for i := 0; i < n/2; i++ {
		le.PutUint16(b[40+2*i:], uint16(i+1))
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
}

func schedulerOpts(t *testing.T, total int64, f schedulerTransport) LiveSchedulerOptions {
	return LiveSchedulerOptions{
		Enabled: true, Target: "lan", Offer: Offer{Realtime: true, RealtimeProtocol: 1, Backend: Neural},
		Client:     Client{Endpoint: "http://127.0.0.1:12345", Secret: "test-only"},
		HTTPClient: &http.Client{Transport: f},
		NumSlots:   6, SHMDir: t.TempDir(), DebounceWindow: 20 * time.Millisecond,
		OpenSliceReader: func(context.Context, string) (AudioSliceReader, int64, int, int, error) {
			return schedulerPCM{8000, 2}, total, 8000, 2, nil
		},
	}
}
func schedulerWait(t *testing.T, s *LiveScheduler, p func(DeckLiveCoverage) bool) DeckLiveCoverage {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for {
		c := s.Coverage(1)
		if p(c) {
			return c
		}
		if c.LastError != "" || time.Now().After(until) {
			t.Fatalf("unexpected live coverage %+v", c)
		}
		time.Sleep(time.Millisecond)
	}
}
func schedulerTake(t *testing.T, ch <-chan LiveSegmentRequest) LiveSegmentRequest {
	t.Helper()
	select {
	case q := <-ch:
		return q
	case <-time.After(5 * time.Second):
		t.Fatal("segment never dispatched")
	}
	return LiveSegmentRequest{}
}

func TestLiveSchedulerExternalOnly(t *testing.T) {
	var opened, posted atomic.Int32
	o := schedulerOpts(t, 8000, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
		posted.Add(1)
		return schedulerResponse(q)
	})
	orig := o.OpenSliceReader
	o.OpenSliceReader = func(ctx context.Context, p string) (AudioSliceReader, int64, int, int, error) {
		opened.Add(1)
		return orig(ctx, p)
	}
	for name, alter := range map[string]func(*LiveSchedulerOptions){
		"disabled":    func(o *LiveSchedulerOptions) { o.Enabled = false },
		"local":       func(o *LiveSchedulerOptions) { o.Target = "local" },
		"unresolved":  func(o *LiveSchedulerOptions) { o.Target = "auto" },
		"noEndpoint":  func(o *LiveSchedulerOptions) { o.Client.Endpoint = "" },
		"hpss":        func(o *LiveSchedulerOptions) { o.Offer.Backend = "hpss" },
		"notRealtime": func(o *LiveSchedulerOptions) { o.Offer.Realtime = false },
		"notV1":       func(o *LiveSchedulerOptions) { o.Offer.RealtimeProtocol = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := o
			alter(&cfg)
			s := NewLiveScheduler(cfg)
			defer s.Close()
			if err := s.OnTrackLoad(1, TrackLoadSpec{}); !errors.Is(err, ErrExternalComputeRequired) {
				t.Fatal(err)
			}
			if err := s.OnSeekOrSlide(1, 10); !errors.Is(err, ErrExternalComputeRequired) {
				t.Fatal(err)
			}
			s.OnPlayheadAdvance(1, 10)
			if s.Coverage(1).Active {
				t.Fatal("gate bypass")
			}
		})
	}
	if opened.Load() != 0 || posted.Load() != 0 {
		t.Fatal("disabled renderer opened or uploaded audio")
	}
}

func TestLiveSchedulerSlideCancelThenCue(t *testing.T) {
	calls := make(chan LiveSegmentRequest, 8)
	cancelled := make(chan uint64, 8)
	o := schedulerOpts(t, 3000000, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
		calls <- q
		<-ctx.Done()
		cancelled <- q.Generation
		return schedulerResponse(q) // stale success must never publish
	})
	s := NewLiveScheduler(o)
	defer s.Close()
	if err := s.OnTrackLoad(1, TrackLoadSpec{StartFrame: 123}); err != nil {
		t.Fatal(err)
	}
	q := schedulerTake(t, calls)
	if q.StartFrame != 123 || q.PadLeft != 123 || q.CoreFrames != 32000 || q.PadRight != 8000 {
		t.Fatalf("initial %+v", q)
	}
	for _, frame := range []int64{100000, 500000, 1000000, 2000000} {
		if err := s.OnSeekOrSlide(1, frame); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case g := <-cancelled:
		if g != q.Generation {
			t.Fatal(g)
		}
	case <-time.After(time.Second):
		t.Fatal("old request not cancelled")
	}
	next := schedulerTake(t, calls)
	if next.Generation != q.Generation+1 || next.StartFrame != 2000000-2000 || next.PadLeft != 8000 || s.Coverage(1).Active { // a quarter of a second before the place
		t.Fatalf("intermediate/stale slide %+v", next)
	}
	if err := s.OnSeek(1, 2999950); err != nil {
		t.Fatal(err)
	}
	cue := schedulerTake(t, calls)
	if cue.Generation != next.Generation+1 || cue.StartFrame != 2999950-2000 || cue.CoreFrames != 2050 || cue.PadRight != 0 {
		t.Fatalf("end cue %+v", cue)
	}
	s.OnTrackUnload(1)
	for _, want := range []uint64{next.Generation, cue.Generation} {
		select {
		case g := <-cancelled:
			if g != want {
				t.Fatal(g)
			}
		case <-time.After(time.Second):
			t.Fatal("seek/unload did not cancel")
		}
	}
	if c := s.Coverage(1); c.Active || c.Generation <= cue.Generation || len(c.ReadyRanges) != 0 || c.SHMPath != "" {
		t.Fatal(c)
	}
	if files, err := os.ReadDir(o.SHMDir); err != nil || len(files) > 0 {
		t.Fatalf("leaked files: %v %v", files, err)
	}
}

func TestLiveSchedulerLookaheadBackgroundAndEviction(t *testing.T) {
	const core = 32000
	calls := make(chan LiveSegmentRequest, 32)
	o := schedulerOpts(t, 20*core, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
		calls <- q
		return schedulerResponse(q)
	})
	s := NewLiveScheduler(o)
	defer s.Close()
	if err := s.OnTrackLoad(1, TrackLoadSpec{StartFrame: 6 * core}); err != nil {
		t.Fatal(err)
	}
	c := schedulerWait(t, s, func(c DeckLiveCoverage) bool { return c.Progress == 1 })
	if !c.Active || c.SegmentsDone != 20 || c.SegmentsTotal != 20 || len(c.ReadyRanges) != 6 {
		t.Fatal(c)
	}
	for i, want := range []int64{6, 7, 8, 9, 0, 1, 2, 3, 4, 5, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19} {
		q := schedulerTake(t, calls)
		if q.StartFrame != want*core {
			t.Fatalf("position %d got %d want index %d", i, q.StartFrame, want)
		}
	}
	for i := int64(6); i < 10; i++ {
		if !slices.Contains(c.ReadyRanges, FrameRange{i * core, (i + 1) * core}) {
			t.Fatalf("evicted protected range %+v", c)
		}
	}
	s.OnPlayheadAdvance(1, 0)
	if q := schedulerTake(t, calls); q.StartFrame != 0 {
		t.Fatalf("playhead not promoted %+v", q)
	}
	c = schedulerWait(t, s, func(c DeckLiveCoverage) bool { return slices.Contains(c.ReadyRanges, FrameRange{0, core}) })
	if c.SegmentsDone != 20 || c.Progress != 1 {
		t.Fatal(c)
	}
}

// #606: a loop of four beats played the whole song for a moment at every pass, with the bass the DJ had taken out.
func TestLiveSchedulerLoopKeepsItsPieces(t *testing.T) {
	const core = 32000
	calls := make(chan LiveSegmentRequest, 64)
	o := schedulerOpts(t, 4*core, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
		calls <- q
		return schedulerResponse(q)
	})
	s := NewLiveScheduler(o)
	defer s.Close()
	if err := s.OnTrackLoad(1, TrackLoadSpec{}); err != nil {
		t.Fatal(err)
	}
	whole := schedulerWait(t, s, func(c DeckLiveCoverage) bool { return c.Progress == 1 })
	for range 4 {
		schedulerTake(t, calls)
	}
	same := func(what string) {
		t.Helper()
		c := s.Coverage(1)
		if !c.Active || c.Generation != whole.Generation || !slices.Equal(c.ReadyRanges, whole.ReadyRanges) {
			t.Fatalf("%s: %+v, before %+v", what, c, whole)
		}
	}
	for pass := 0; pass < 3; pass++ { // a loop over the joint of two pieces, as the deck's place comes in
		s.OnPlayheadAdvance(1, core+9000)
		if err := s.OnSeekOrSlide(1, core-6000); err != nil {
			t.Fatal(err)
		}
		same("a pass of the loop")
	}
	if err := s.OnSeek(1, 3*core+5); err != nil { // a cue in a piece that is there
		t.Fatal(err)
	}
	same("a cue close by")
	if err := s.OnSeekOrSlide(1, 3*core+4); err != nil { // a deck that stands, one frame back
		t.Fatal(err)
	}
	same("one frame back")
	select {
	case q := <-calls:
		t.Fatalf("a piece that was there is made again: %+v", q)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestLiveSchedulerInfersAnUnreportedRollOnlyWithinResidentMemory(t *testing.T) {
	const core = int64(32000)
	track := &liveTrack{core: core, at: 16 * core, ring: &liveRing{slots: make([]liveResident, 8)}}
	track.moved(8*core, true)
	if track.loop != (FrameRange{8 * core, 16*core + 1}) {
		t.Fatalf("in-memory roll was not retained: %+v", track.loop)
	}
	track.at = 40 * core
	track.moved(0, true)
	if track.loop != (FrameRange{}) {
		t.Fatalf("long jump became a loop: %+v", track.loop)
	}
}

// Loops that cross into other pieces, with the four and the eight pieces a deck has room for. The song goes on being made while the loop runs, and
// what is made must not take the room of the loop's own pieces.
func TestLiveSchedulerLoopOverSeveralPieces(t *testing.T) {
	const core = 32000
	for _, c := range []struct {
		slots    int
		from, to int64
		clean    int // the first pass from which on every place of the loop has its piece
	}{
		{4, core + 100, core + 9000, 1},
		{4, core - 6000, core + 9000, 1},
		{4, core - 6000, 2*core + 9000, 2}, // three pieces: the first one was gone before anybody knew of a loop
		{8, core - 6000, 3*core + 9000, 1},
	} {
		t.Run(fmt.Sprintf("%d pieces from %d to %d", c.slots, c.from, c.to), func(t *testing.T) {
			o := schedulerOpts(t, 60*core, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
				return schedulerResponse(q)
			})
			o.NumSlots, o.DebounceWindow = c.slots, time.Millisecond
			s := NewLiveScheduler(o)
			defer s.Close()
			if err := s.OnTrackLoad(1, TrackLoadSpec{}); err != nil {
				t.Fatal(err)
			}
			there := func(frame int64) bool {
				return slices.ContainsFunc(s.Coverage(1).ReadyRanges, func(r FrameRange) bool { return r.StartFrame <= frame && frame < r.EndFrame })
			}
			settle := func() { // until the one worker has nothing to do but the background's work
				for until := time.Now().Add(5 * time.Second); ; time.Sleep(200 * time.Microsecond) {
					s.mu.Lock()
					tr := s.decks[0].track
					rest := !tr.due.After(time.Now()) && tr.pick(PriorityImmediate) < 0 && tr.pick(PriorityLookahead) < 0
					s.mu.Unlock()
					if rest {
						return
					}
					if time.Now().After(until) {
						t.Fatalf("never at rest: %+v", s.Coverage(1))
					}
				}
			}
			settle()
			for at := int64(0); at < c.from; at += 4000 {
				s.OnPlayheadAdvance(1, at)
				settle()
			}
			for pass := 0; pass < 5; pass++ {
				if pass > 0 {
					if err := s.OnSeekOrSlide(1, c.from); err != nil {
						t.Fatal(err)
					}
				}
				for at := c.from; at < c.to; at += 3000 {
					if pass >= c.clean && !there(at) {
						t.Fatalf("pass %d: no piece at %d: %+v", pass, at, s.Coverage(1).ReadyRanges)
					}
					time.Sleep(2 * time.Millisecond) // past the pause after a jump
					s.OnPlayheadAdvance(1, at)
					settle()
				}
			}
			for at := c.to; at < c.to+3*core; at += 4000 { // out of the loop: the song's pieces are ready before the deck comes to them
				if !there(at) {
					t.Fatalf("after the loop: no piece at %d: %+v", at, s.Coverage(1).ReadyRanges)
				}
				s.OnPlayheadAdvance(1, at)
				settle()
			}
		})
	}
}

// liveDeckPlay plays a song of 60 pieces on a deck whose place comes in ten times a second, as the unit tells it: a jump is heard of a moment later,
// one time more than the next. Every place has to have its piece before the deck is heard of there.
type liveDeckPlay struct {
	t     *testing.T
	s     *LiveScheduler
	at    int64
	turns int
}

func newLiveDeckPlay(t *testing.T, slots int, calls func(LiveSegmentRequest)) *liveDeckPlay {
	o := schedulerOpts(t, 60*32000, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
		if calls != nil {
			calls(q)
		}
		return schedulerResponse(q)
	})
	o.NumSlots, o.DebounceWindow = slots, time.Millisecond
	p := &liveDeckPlay{t: t, s: NewLiveScheduler(o)}
	t.Cleanup(func() { p.s.Close() })
	if err := p.s.OnTrackLoad(1, TrackLoadSpec{}); err != nil {
		t.Fatal(err)
	}
	p.settle()
	return p
}

// settle waits until the one worker has nothing to do but the background's work.
func (p *liveDeckPlay) settle() {
	p.t.Helper()
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(200 * time.Microsecond) {
		p.s.mu.Lock()
		tr := p.s.decks[0].track
		rest := !tr.due.After(time.Now()) && tr.pick(PriorityImmediate) < 0 && tr.pick(PriorityLookahead) < 0
		p.s.mu.Unlock()
		if rest {
			return
		}
		if time.Now().After(until) {
			p.t.Fatalf("never at rest: %+v", p.s.Coverage(1))
		}
	}
}

// missing says how much of the stretch has no piece.
func (p *liveDeckPlay) missing(from, to int64) (frames int64) {
	ready := p.s.Coverage(1).ReadyRanges
	for at := from; at < to; at += 40 { // 5 ms
		if !slices.ContainsFunc(ready, func(r FrameRange) bool { return r.StartFrame <= at && at < r.EndFrame }) {
			frames += 40
		}
	}
	return frames
}

// play goes on to a place and returns how much of the way had no piece when the deck was there.
func (p *liveDeckPlay) play(to int64) (missing int64) {
	for p.at < to {
		next := min(p.at+800, to)
		missing += p.missing(p.at, next)
		p.at = next
		p.s.OnPlayheadAdvance(1, p.at)
		p.settle()
	}
	return missing
}

// jump goes to another place, of which we hear 5 to 95 ms later, and plays that bit.
func (p *liveDeckPlay) jump(to int64) (missing int64) {
	p.turns++
	late := int64(40 + p.turns*13%19*40)
	missing = p.missing(to, to+late)
	p.at = to + late
	if err := p.s.OnSeekOrSlide(1, p.at); err != nil {
		p.t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond) // past the pause after a jump
	p.settle()
	return missing
}

// The deck tells its loop as soon as it is set (OnLoop). From then on no pass of it, not even the first one, has to wait for a piece, however long
// the loop is and wherever it begins, with the four pieces of a four-deck model and the eight of the others.
func TestLiveSchedulerLoopToldByTheDeck(t *testing.T) {
	const beat = 3784 // 126.9 BPM at 8000 Hz
	for _, slots := range []int{4, 8} {
		for _, beats := range []int64{1, 4, 8, 16, 32, 64} {
			for _, in := range []int64{133245, 159900, 190000} { // early, at the very end and late in a piece
				t.Run(fmt.Sprintf("%d pieces, %d beats at %d", slots, beats, in), func(t *testing.T) {
					p := newLiveDeckPlay(t, slots, nil)
					out := in + beats*beat
					if n := p.play(in + 400); n != 0 {
						t.Fatalf("before the loop: %d frames without a piece", n)
					}
					if !p.s.OnLoop(1, FrameRange{in, out}) {
						t.Fatal("no song here")
					}
					for pass := range 4 {
						if n := p.play(out); n != 0 {
							t.Fatalf("pass %d: %d frames without a piece", pass, n)
						}
						if pass == 3 {
							break
						}
						if n := p.jump(in); n != 0 {
							t.Fatalf("turn %d: %d frames without a piece: %+v", pass, n, p.s.Coverage(1).ReadyRanges)
						}
					}
					p.s.OnLoop(1, FrameRange{}) // out of the loop, and on
					if n := p.play(out + 4*32000); n != 0 {
						t.Fatalf("after the loop: %d frames without a piece", n)
					}
				})
			}
		}
	}
	p := newLiveDeckPlay(t, 4, nil)
	if p.s.OnLoop(2, FrameRange{1, 2}) || p.s.OnLoop(5, FrameRange{1, 2}) {
		t.Fatal("a loop on a deck without a song")
	}
}

func TestLiveSchedulerSlideLeavesReadyPieces(t *testing.T) {
	p := newLiveDeckPlay(t, 4, nil)
	p.play(32000)
	p.s.mu.Lock()
	p.s.opts.DebounceWindow = time.Second
	p.s.mu.Unlock()
	before := p.s.Coverage(1)
	for _, frame := range []int64{127000, 128001} {
		if err := p.s.OnSeekOrSlide(1, frame); err != nil {
			t.Fatal(err)
		}
	}
	if after := p.s.Coverage(1); after.Generation == before.Generation {
		t.Fatalf("generation %d outlived %v", before.Generation, before.ReadyRanges)
	}
}

func TestLiveSchedulerManualLoopAtZero(t *testing.T) {
	p := newLiveDeckPlay(t, 4, nil)
	p.play(400)
	p.s.OnLoop(1, FrameRange{EndFrame: -1}) // IN at zero, OUT is still to come
	p.play(16 * 8000)
	if n := p.missing(0, 400); n != 0 {
		t.Errorf("%d frames missing at IN", n)
	}
	p.s.OnLoop(1, FrameRange{EndFrame: 16 * 8000})
	if n := p.jump(0); n != 0 {
		t.Errorf("first turn missing %d frames", n)
	}
}

func TestLiveSchedulerCueWithoutALoop(t *testing.T) {
	p := newLiveDeckPlay(t, 4, nil)
	p.jump(30 * 32000)
	p.s.OnLoop(1, FrameRange{}) // deck reports no active loop
	p.jump(2 * 32000)
	p.play(6*32000 + 1600)
	before := p.s.Coverage(1).Generation
	if n := p.jump(5*32000 + 17600); n != 0 || p.s.Coverage(1).Generation != before {
		t.Fatalf("beat jump lost %d frames, generation %d became %d", n, before, p.s.Coverage(1).Generation)
	}
}

// IN is pressed, and OUT sixteen beats later: the first turn, too, finds its piece.
func TestLiveSchedulerLoopSetByHand(t *testing.T) {
	const in, out = 133245, 133245 + 16*3784
	p := newLiveDeckPlay(t, 4, nil)
	p.play(in + 400)
	p.s.OnLoop(1, FrameRange{StartFrame: in})
	if n := p.play(out); n != 0 {
		t.Fatalf("%d frames without a piece before OUT", n)
	}
	p.s.OnLoop(1, FrameRange{in, out})
	if n := p.jump(in); n != 0 {
		t.Fatalf("first turn: %d frames without a piece", n)
	}
}

// A page that says nothing of loops, and a cue pressed again: we hear of the second jump earlier than of the first one, and the pieces made after the
// first one have to begin before both.
func TestLiveSchedulerSameJumpAgain(t *testing.T) {
	const cue = 40*32000 + 5000
	var made atomic.Int32 // the pieces about the cue; the rest of the song is made meanwhile
	p := newLiveDeckPlay(t, 4, func(q LiveSegmentRequest) {
		if q.StartFrame > cue-32000 && q.StartFrame < cue+32000 {
			made.Add(1)
		}
	})
	p.play(20000)
	if n := p.jump(cue); n == 0 {
		t.Fatal("a place nobody has been at has its piece")
	}
	for press := range 6 {
		p.play(cue + 6000)
		was, gen := made.Load(), p.s.Coverage(1).Generation
		if n := p.jump(cue); n != 0 {
			t.Fatalf("press %d: %d frames without a piece: %+v", press, n, p.s.Coverage(1).ReadyRanges)
		}
		if made.Load() != was || p.s.Coverage(1).Generation != gen {
			t.Fatalf("press %d: the pieces are made again", press)
		}
	}
	const out = cue + 16*3784 // three pieces: gone at the first turn, there from the second one on
	for turn := range 6 {
		p.play(out)
		if n := p.jump(cue); n != 0 && turn > 0 {
			t.Fatalf("turn %d: %d frames without a piece: %+v", turn, n, p.s.Coverage(1).ReadyRanges)
		}
	}
}

// A place without its piece is a new beginning as before: a new partition from there on, and no piece of the old one.
func TestLiveSchedulerJumpAwayBeginsAnew(t *testing.T) {
	const core = 32000
	o := schedulerOpts(t, 40*core, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
		if q.StartFrame >= 4*core && q.StartFrame%core == 0 { // from the first place on: four pieces, and no more
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return schedulerResponse(q)
	})
	s := NewLiveScheduler(o)
	defer s.Close()
	if err := s.OnTrackLoad(1, TrackLoadSpec{}); err != nil {
		t.Fatal(err)
	}
	before := schedulerWait(t, s, func(c DeckLiveCoverage) bool { return len(c.ReadyRanges) == 4 })
	if err := s.OnSeek(1, 30*core+77); err != nil {
		t.Fatal(err)
	}
	c := schedulerWait(t, s, func(c DeckLiveCoverage) bool {
		return slices.Contains(c.ReadyRanges, FrameRange{30*core + 77 - 2000, 31*core + 77 - 2000})
	})
	if c.Generation == before.Generation || slices.Contains(c.ReadyRanges, FrameRange{0, core}) {
		t.Fatalf("after the jump %+v, before %+v", c, before)
	}
}

func TestLiveSchedulerOfflineAndStaleEcho(t *testing.T) {
	for _, mode := range []string{"local", "offline", "badEcho", "transportLoss", "trailingByte", "readerFailure"} {
		t.Run(mode, func(t *testing.T) {
			var requests atomic.Int32
			o := schedulerOpts(t, 500, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
				requests.Add(1)
				if mode == "badEcho" {
					q.Generation++
				}
				if mode == "transportLoss" {
					return nil, io.EOF
				}
				resp, err := schedulerResponse(q)
				if mode == "trailingByte" {
					resp.Body = io.NopCloser(io.MultiReader(resp.Body, bytes.NewReader([]byte{1})))
				}
				return resp, err
			})
			if mode == "readerFailure" {
				o.OpenSliceReader = func(context.Context, string) (AudioSliceReader, int64, int, int, error) {
					return schedulerPCM{44100, 2}, 500, 8000, 2, nil
				}
			}
			s := NewLiveScheduler(o)
			defer s.Close()
			if err := s.OnTrackLoad(1, TrackLoadSpec{}); err != nil {
				t.Fatal(err)
			}
			if mode == "local" || mode == "offline" {
				c := schedulerWait(t, s, func(c DeckLiveCoverage) bool { return c.Active })
				reader, err := os.Open(c.SHMPath)
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
				b, err := unix.Mmap(int(reader.Fd()), 0, 64, unix.PROT_READ, unix.MAP_SHARED)
				if err != nil {
					t.Fatal(err)
				}
				defer unix.Munmap(b)
				if mode == "local" {
					o.Target = "local"
				} else {
					o.Offer.Realtime = false
				}
				if err := s.SetRenderer(true, o.Target, o.Client, o.Offer); !errors.Is(err, ErrExternalComputeRequired) {
					t.Fatal(err)
				}
				if binary.LittleEndian.Uint32(b[32:]) != 0 || binary.LittleEndian.Uint64(b[24:]) <= c.Generation {
					t.Fatal("old mapping still active")
				}
				if _, err := os.Stat(c.SHMPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("SHM path still present %v", err)
				}
			} else {
				schedulerWait(t, s, func(c DeckLiveCoverage) bool { return c.LastError != "" })
			}
			c := s.Coverage(1)
			if c.Active || c.SHMPath != "" || len(c.ReadyRanges) != 0 || mode != "readerFailure" && c.ExternalComputeOnline {
				t.Fatal(c)
			}
			if mode == "readerFailure" && requests.Load() != 0 {
				t.Fatal("uploaded invalid PCM")
			}
		})
	}
}

func TestLiveSchedulerLoadCancellationAndBounds(t *testing.T) {
	started := make(chan struct{})
	o := schedulerOpts(t, 8000, nil)
	o.OpenSliceReader = func(ctx context.Context, _ string) (AudioSliceReader, int64, int, int, error) {
		close(started)
		<-ctx.Done()
		return schedulerPCM{8000, 1}, 8000, 8000, 1, nil
	}
	s := NewLiveScheduler(o)
	defer s.Close()
	done := make(chan error, 1)
	go func() { done <- s.OnTrackLoad(1, TrackLoadSpec{}) }()
	<-started
	s.OnTrackUnload(1)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	o = schedulerOpts(t, 1<<62, nil)
	s2 := NewLiveScheduler(o)
	defer s2.Close()
	for _, deck := range []int{0, 1, 5} {
		if err := s2.OnTrackLoad(deck, TrackLoadSpec{}); err == nil {
			t.Fatalf("invalid deck / unbounded track accepted %d", deck)
		}
	}
	for _, rate := range []int{44100, 48000, 96000, 192000} {
		frames, stride, size, err := liveLayout(rate, 2, 4, 16)
		if err != nil || stride%8 != 0 || size > 48<<20 || frames != min(4*rate, 192000) {
			t.Fatalf("rate %d geometry %d %d %d %v", rate, frames, stride, size, err)
		}
		t.Logf("rate=%d stereo slots=16 planes=4 frames=%d stride=%d mmap=%d bytes", rate, frames, stride, size)
	}
}

func TestLiveSchedulerABIAndAtomicPublication(t *testing.T) {
	var h liveHeader
	var slot liveSlot
	header := []uintptr{unsafe.Sizeof(h), unsafe.Offsetof(h.Magic), unsafe.Offsetof(h.Version), unsafe.Offsetof(h.NumSlots),
		unsafe.Offsetof(h.MaxSlotFrames), unsafe.Offsetof(h.SampleRate), unsafe.Offsetof(h.Channels), unsafe.Offsetof(h.PackedStems),
		unsafe.Offsetof(h.Generation), unsafe.Offsetof(h.Active), unsafe.Offsetof(h.TrackHash), unsafe.Offsetof(h.Reserved), unsafe.Offsetof(h.TotalFrames)}
	metadata := []uintptr{unsafe.Sizeof(slot), unsafe.Offsetof(slot.Seq), unsafe.Offsetof(slot.Generation), unsafe.Offsetof(slot.StartFrame),
		unsafe.Offsetof(slot.FrameCount), unsafe.Offsetof(slot.PackedStems), unsafe.Offsetof(slot.SampleRate),
		unsafe.Offsetof(slot.Channels), unsafe.Offsetof(slot.Flags)}
	if !slices.Equal(header, []uintptr{64, 0, 4, 8, 12, 16, 20, 22, 24, 32, 36, 52, 56}) ||
		!slices.Equal(metadata, []uintptr{40, 0, 8, 16, 24, 28, 32, 36, 38}) {
		t.Fatalf("C ABI mismatch %v %v", header, metadata)
	}
	r, err := newLiveRing(context.Background(), t.TempDir(), 1, "example.wav", 44100, 1, 3, 2, 64, 90)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	r.invalidate(42)
	if string(r.mem[:4]) != "EXLS" || binary.LittleEndian.Uint64(r.mem[24:]) != 42 || r.header.Active != 0 {
		t.Fatal("incorrect SHM header")
	}
	q := LiveSegmentResponse{Generation: 42, StartFrame: 45, CoreFrames: 3, SampleRate: 44100, Channels: 1, PackedStems: 3, PCM: []int16{-1, 2, -3, 4, -5, 6, -7, 8, -9}}
	for i := uint64(1); i <= 2; i++ {
		r.publish(1, 15, q)
		le := binary.LittleEndian
		b := r.mem[128:]
		if le.Uint64(b) != i*2 || le.Uint64(b[8:]) != 42 || le.Uint64(b[16:]) != 45 || le.Uint32(b[24:]) != 3 ||
			le.Uint32(b[28:]) != 3 || le.Uint32(b[32:]) != 44100 || le.Uint32(b[36:]) != 0x10001 || r.header.Active != 1 ||
			le.Uint16(b[58:]) != 0 {
			t.Fatal("torn metadata or alignment error")
		}
		for j, want := range q.PCM {
			if int16(le.Uint16(b[40+2*j:])) != want {
				t.Fatalf("wrong PCM at %d", j)
			}
		}
	}
}
func TestLiveSchedulerWAV(t *testing.T) {
	// Odd metadata length, two stereo PCM frames.
	b := make([]byte, 62)
	le := binary.LittleEndian
	copy(b, "RIFF")
	le.PutUint32(b[4:], 54)
	copy(b[8:], "WAVEJUNK")
	le.PutUint32(b[16:], 1)
	copy(b[22:], "fmt ")
	le.PutUint32(b[26:], 16)
	le.PutUint16(b[30:], 1)
	le.PutUint16(b[32:], 2)
	le.PutUint32(b[34:], 48000)
	le.PutUint32(b[38:], 192000)
	le.PutUint16(b[42:], 4)
	le.PutUint16(b[44:], 16)
	copy(b[46:], "data")
	le.PutUint32(b[50:], 8)
	le.PutUint16(b[58:], 0x8000)
	le.PutUint16(b[60:], 0x7fff)
	p := filepath.Join(t.TempDir(), "fixture.wav")
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := NewWAVSliceReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	pcm, rate, ch, err := r.ReadSlice(context.Background(), 1, 1)
	if !slices.Equal(pcm, []int16{-32768, 32767}) || rate != 48000 || ch != 2 || err != nil {
		t.Fatal(pcm, rate, ch, err)
	}
	if _, _, _, err := r.ReadSlice(context.Background(), 1, 2); err == nil {
		t.Fatal("out-of-range slice")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := r.ReadSlice(ctx, 0, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b[:60], 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWAVSliceReader(p); err == nil {
		t.Fatal("truncated data accepted")
	}
}

func TestLiveSchedulerCancelledLoadCannotReplaceCurrent(t *testing.T) {
	o := schedulerOpts(t, 500, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) { return schedulerResponse(q) })
	s := NewLiveScheduler(o)
	defer s.Close()
	if err := s.OnTrackLoad(1, TrackLoadSpec{}); err != nil {
		t.Fatal(err)
	}
	before := schedulerWait(t, s, func(c DeckLiveCoverage) bool { return c.Active })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.OnTrackLoadContext(ctx, 1, TrackLoadSpec{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	after := s.Coverage(1)
	if !after.Active || after.SHMPath != before.SHMPath || after.Generation != before.Generation {
		t.Fatalf("cancelled request displaced %+v", after)
	}
}

func TestLiveSchedulerSupersededOpenHandsOffBudget(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		name := "replace"
		if shutdown {
			name = "close"
		}
		t.Run(name, func(t *testing.T) {
			started, unwinding, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var readers atomic.Int32
			o := schedulerOpts(t, 500, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) { return schedulerResponse(q) })
			orig := o.OpenSliceReader
			o.OpenSliceReader = func(ctx context.Context, path string) (AudioSliceReader, int64, int, int, error) {
				if readers.Add(1) != 1 {
					t.Error("same-deck factory entered twice")
				}
				defer readers.Add(-1)
				switch path {
				case "old":
					close(started)
					<-ctx.Done()
					close(unwinding)
					<-release // media cleanup still holds the old reservation
				case "queued":
					t.Error("queued load reached the factory before cancellation")
				}
				return orig(ctx, path)
			}
			s := NewLiveScheduler(o)
			defer s.Close()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			old := make(chan error, 1)
			go func() { old <- s.OnTrackLoad(1, TrackLoadSpec{TrackPath: "old"}) }()
			<-started
			pending := make(chan error, 1)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			go func() { pending <- s.OnTrackLoadContext(ctx, 1, TrackLoadSpec{TrackPath: "queued"}) }()
			select {
			case <-unwinding:
			case <-time.After(2 * time.Second):
				t.Fatal("superseded open not cancelled")
			}
			closed := make(chan error, 1)
			if shutdown {
				go func() { closed <- s.Close() }()
			}
			select {
			case err := <-pending:
				if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("queued open = %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("queued open did not cancel")
			}
			newest := make(chan error, 1)
			if !shutdown {
				previous := s.Coverage(1).Generation
				go func() { newest <- s.OnTrackLoad(1, TrackLoadSpec{TrackPath: "new"}) }()
				schedulerWait(t, s, func(c DeckLiveCoverage) bool { return c.Generation > previous })
			}
			close(release)
			if err := <-old; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if shutdown {
				if err := <-closed; err != nil {
					t.Fatal(err)
				}
				if s.Coverage(1).Active {
					t.Fatal("old work resurfaced after shutdown")
				}
			} else {
				if err := <-newest; err != nil {
					t.Fatal(err)
				}
				schedulerWait(t, s, func(c DeckLiveCoverage) bool { return c.Active })
				s.mu.Lock()
				_, _, bytes, err := liveLayout(8000, 2, 4, o.NumSlots)
				reserved := s.mapped
				s.mu.Unlock()
				if err != nil || reserved != bytes {
					t.Fatalf("stale reservation: got %d want %d %v", reserved, bytes, err)
				}
				s.OnTrackUnload(1)
			}
			s.mu.Lock()
			remaining := s.mapped
			s.mu.Unlock()
			if remaining != 0 {
				t.Fatalf("stale reservation: %d", remaining)
			}
		})
	}
}

// The 48 MiB budget is shared by all decks, and the default of sixteen slots takes
// nearly all of it for one stereo track: a second deck stayed in passthrough.
// LiveSlotsForDecks sizes the ring so that every deck of the model gets one.
func TestLiveSlotsForDecksAdmitThatManyDecks(t *testing.T) {
	admitted := func(t *testing.T, rate, slots int) (active int) {
		total := int64(rate * 60)
		o := schedulerOpts(t, total, func(_ context.Context, q LiveSegmentRequest) (*http.Response, error) { return schedulerResponse(q) })
		o.NumSlots = slots
		o.OpenSliceReader = func(context.Context, string) (AudioSliceReader, int64, int, int, error) {
			return schedulerPCM{rate, 2}, total, rate, 2, nil
		}
		s := NewLiveScheduler(o)
		defer s.Close()
		for deck := 1; deck <= liveDeckCount; deck++ {
			err := s.OnTrackLoad(deck, TrackLoadSpec{TrackPath: fmt.Sprintf("/music/%d.wav", deck), TotalFrames: total, SampleRate: rate})
			until := time.Now().Add(10 * time.Second)
			for err == nil {
				c := s.Coverage(deck)
				if c.Active {
					active++
					break
				}
				if c.LastError != "" {
					err = errors.New(c.LastError)
					break
				}
				if time.Now().After(until) {
					t.Fatalf("deck %d: neither active nor failed: %+v", deck, c)
				}
				time.Sleep(time.Millisecond)
			}
			if err != nil && !strings.Contains(err.Error(), "live shared memory budget exhausted") {
				t.Fatalf("deck %d: %v", deck, err)
			}
		}
		return active
	}
	for decks, want := range map[int]int{1: 16, 2: 8, 3: 5, 4: 4} {
		if got := LiveSlotsForDecks(decks); got != want {
			t.Errorf("LiveSlotsForDecks(%d) = %d, want %d", decks, got, want)
		}
	}
	for _, rate := range []int{44100, 48000, 96000, 192000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			if got := admitted(t, rate, 0); got != 1 {
				t.Errorf("the default ring admitted %d decks, want 1", got)
			}
			for _, decks := range []int{2, 4} {
				if got := admitted(t, rate, LiveSlotsForDecks(decks)); got < decks {
					t.Errorf("%d decks: %d slots admitted %d", decks, LiveSlotsForDecks(decks), got)
				}
			}
			// One slot more per deck no longer fits four decks.
			if got := admitted(t, rate, LiveSlotsForDecks(4)+1); got >= 4 {
				t.Errorf("%d slots admitted %d decks, want fewer than 4", LiveSlotsForDecks(4)+1, got)
			}
		})
	}
}
