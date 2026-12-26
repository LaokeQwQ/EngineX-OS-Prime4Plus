package stems

// Engine sends one block and waits for one reply. Relaying that over the
// network put a deck-to-renderer round trip inside every 1024-frame block,
// which held renders below real time. The pipeline answers each block on the
// deck at once with whatever separated frames have already come back (often
// none, which worker.py itself does for its first blocks), while the block
// goes upstream. After done the rest follows in maxBlock pieces, then
// returnFrames=0, as the worker's own drain does.
//
// Replies are planar (each return channel's frames in turn), so frames are
// queued per plane and every reply to Engine is reassembled plane by plane.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"
)

var errAACNotVerified = errors.New("stems pipeline: renderer omitted PCM without hook verification")

type pipeline struct {
	mu          sync.Mutex
	heard       bool      // the worker sent its first byte of the Stems stream (workerHeard)
	out         io.Writer // to Engine
	eng         *Session  // checks what Engine receives
	up, down    stream
	maxBlock    int
	packed      bool // replies carry int16 stems (3 stems + melody rebuild by default; all 4 when packedStems == 4)
	packedStems int
	nplanes     int      // numReturnChannels
	planes      [][]byte // queued float32 frames per return channel; the first head bytes of each are already with Engine
	head        int      // bytes of every plane Engine already has (compact drops them)
	runs        []run    // what is queued, in order: frames with sound (they lie in planes) and placeholders (they lie nowhere)
	empty       int      // placeholders among them
	rbuf        []byte   // the reply being assembled, reused
	input       [][]byte // Engine's float32 frames per channel the renderer has not answered yet (melody is rebuilt
	// from them; if the renderer stops, the deck separates them itself); the first inHead bytes of each are answered
	inHead      int
	inBase      int64  // frame index of p.input[c][0]
	kept        int    // answered frames whose input is kept all the same: from the first queued placeholder on (dropPlaceholders)
	zeroFrom    int64  // first frame index queued via queueZero (-1 when unused)
	returned    int64  // frames the renderer returned
	cur, in     []byte // the renderer reply, Engine block being received
	want        int    // its payload size
	inWant      int
	inGot       int
	inHdr       []byte // buffered action=block header in packed mode until block payload completes
	initRaw     []byte // raw init header from Engine, replayed if aac2 resumes on LAN without aac2
	upOut       []byte // bytes for the renderer from the current read
	started     bool
	greeted     bool // an official renderer forwarded a non-reply greeting before width
	done        bool
	blocks      int  // complete blocks sent to the current renderer
	owed        int  // replies due before the renderer said how wide they are
	replies     int  // renderer replies seen after started
	final       bool // the renderer's own final reply came
	ended       bool // Engine has its final reply (endedCh is closed)
	endedCh     chan struct{}
	err         error
	aac         *aacLink // #197: Engine's stems are held while the hook's check window is prepared (aac.go)
	aac2        bool     // renderer may omit post-window PCM (pcm=0) once the hook verified "V"
	aacVerified bool
	hold        bool
	resumed     bool          // true after switching from aac2 to a plain LAN retry: suppress duplicate greeting to Engine
	resumeGen   uint64        // incremented on every LAN resume so uploader drops pre-resume buffered chunks
	local       *separator    // #197 round 4: the renderer stopped mid-way; the deck separates the rest of the session
	room        *sync.Cond    // the uploader's reader waits on it while maxInFlight seconds are with the renderer
	closed      bool          // the session is over: nobody waits for room any more
	apart       bool          // what is left for Engine after its last block is written by a goroutine of its own (drain)
	more        *sync.Cond    // it waits on this, and so does who waits for its end
	broken      func()        // told when Engine takes nothing any more
	wrote       chan struct{} // closed when that goroutine has ended
	noPackets   bool          // the hook gave up after it had taken packets: placeholders are of no use to Engine any more (hookLeft)
}

// run is a stretch of queued frames: with sound, or placeholders for frames whose packets the hook has (aac2).
type run struct {
	n     int
	empty bool
}

// maxInFlight bounds, in seconds, the audio Engine has sent that the renderer has not answered (#197 round 4). The
// deck keeps that audio to finish the render itself if the renderer stops: 60 s of stereo float32 is 21 MB. At the
// bound Engine waits, so the renderer is never more than this far ahead.
var maxInFlight = 60.0

// maxInFlightBytes caps kept float32 input bytes so 96/192 kHz tracks stay safely below
// worker.py's 32 MiB ReadAhead limit (24 MiB float32 = 12 MiB packed int16) while preserving
// the full 60 s window at 44.1/48 kHz (~20-22 MiB).
const maxInFlightBytes = 24 << 20

func newPipeline(out io.Writer) *pipeline {
	p := &pipeline{out: out, eng: &Session{}, packed: true, zeroFrom: -1, endedCh: make(chan struct{}), resumeGen: 1}
	p.room, p.more = sync.NewCond(&p.mu), sync.NewCond(&p.mu)
	p.down.keep, p.up.keep = true, true
	p.down.data = func(b []byte) {
		if len(p.cur) == 0 && len(b) == p.want { // the whole reply in one piece: no copy
			p.queue(b)
			p.checkHold(false)
		} else if p.cur = append(p.cur, b...); len(p.cur) == p.want {
			p.queue(p.cur)
			p.checkHold(false)
		}
	}
	p.up.data = func(b []byte) {
		p.inGot += len(b)
		if !p.packed && p.local == nil {
			p.upOut = append(p.upOut, b...)
		}
		if p.in = append(p.in, b...); len(p.in) == p.inWant && len(p.input) > 0 {
			n := len(p.in) / len(p.input) // bytes per channel
			if p.local != nil {
				p.separateLocally(p.in, n)
			} else {
				p.blocks++
				for c := range p.input {
					p.input[c] = append(p.input[c], p.in[c*n:(c+1)*n]...)
				}
				if p.packed {
					p.upOut = append(p.upOut, p.inHdr...)
					p.inHdr = p.inHdr[:0]
					at, m := len(p.upOut), len(p.in)/2
					p.upOut = slices.Grow(p.upOut, m)[:at+m]
					packSamples(p.upOut[at:], p.in)
				}
			}
		}
		if p.inWant > 0 && p.inGot == p.inWant {
			p.finishBlock()
		}
	}
	return p
}

// decide records whether the renderer packs. Uploads are packed from the
// start without waiting for its answer (an edge proxy may hold the answer
// until the upload arrives); Engine sends no block before the renderer's
// greeting, so an older renderer is normally known before any block went up.
func (p *pipeline) decide(packed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !packed && p.packed && (p.blocks > 0 || p.started) {
		p.err = fmt.Errorf("stems pipeline: renderer cannot unpack blocks already sent; update enginex-stemsd")
	}
	p.packed = packed
}

// wantsPackedStems reports whether the first response negotiated all 4 packed stems, which a resume must repeat.
func (p *pipeline) wantsPackedStems() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.packedStems == 4
}

func (p *pipeline) setPackedStems(n int) {
	p.mu.Lock()
	p.packedStems = n
	p.mu.Unlock()
}

func (p *pipeline) unpacked() { p.decide(false) }

// compact drops the frames Engine already has from the front of every plane, so a plane's memory is
// reused instead of grown and copied again for every reply.
func (p *pipeline) compact() {
	if p.head == 0 || len(p.planes) == 0 {
		return
	}
	switch n := len(p.planes[0]); {
	case p.head == n:
		for i := range p.planes {
			p.planes[i] = p.planes[i][:0]
		}
		p.head = 0
	case p.head >= n/2:
		for i := range p.planes {
			p.planes[i] = p.planes[i][:copy(p.planes[i], p.planes[i][p.head:])]
		}
		p.head = 0
	}
}

// extend returns b longer by n bytes and the new tail.
func extend(b []byte, n int) ([]byte, []byte) {
	l := len(b)
	b = slices.Grow(b, n)[:l+n]
	return b, b[l:]
}

// follow notes n more queued frames.
func (p *pipeline) follow(n int, empty bool) {
	if n <= 0 {
		return
	}
	if empty {
		p.empty += n
	}
	if p.empty > 0 { // a placeholder waits: its input is kept, and what lies behind it too
		p.kept += n
	}
	if k := len(p.runs); k > 0 && p.runs[k-1].empty == empty {
		p.runs[k-1].n += n
		return
	}
	p.runs = append(p.runs, run{n, empty})
}

// queue appends a complete renderer reply to the planes.
func (p *pipeline) queue(data []byte) {
	p.compact()
	p.compactInput()
	if !p.packed {
		n := len(data) / p.nplanes
		for i := range p.planes {
			p.planes[i] = append(p.planes[i], data[i*n:(i+1)*n]...)
		}
		p.follow(n/4, false)
		p.answered(n / 4)
		return
	}
	if p.packedStems == 4 {
		n := len(data) / (p.nplanes * 2) // frames
		for i := 0; i < p.nplanes; i++ {
			var dst []byte
			p.planes[i], dst = extend(p.planes[i], n*4)
			unpackPlane(dst, data[i*n*2:(i+1)*n*2])
		}
		p.follow(n, false)
		p.answered(n)
		return
	}
	ch := p.nplanes / 4
	n := len(data) / (3 * ch * 2) // frames
	for i := 0; i < 3*ch; i++ {
		var dst []byte
		p.planes[i], dst = extend(p.planes[i], n*4)
		unpackPlane(dst, data[i*n*2:(i+1)*n*2])
	}
	for c := 0; c < ch; c++ {
		var m []byte
		p.planes[3*ch+c], m = extend(p.planes[3*ch+c], n*4)
		at := len(p.planes[c]) - n*4
		rebuildMelody(m, p.input[c][p.inHead:p.inHead+n*4], p.planes[c][at:], p.planes[ch+c][at:], p.planes[2*ch+c][at:])
	}
	p.follow(n, false)
	p.answered(n)
}

// queueZero queues n placeholders for aac2 post-window ticks, once stems_encode.h has verified "V" and freed its check window.
// They are zeros when Engine gets them; until then they take no memory.
func (p *pipeline) queueZero(n int) {
	if n <= 0 {
		return
	}
	if p.zeroFrom < 0 {
		p.zeroFrom = p.returned
	}
	p.compact()
	p.compactInput()
	p.follow(n, true)
	p.answered(n)
}

// seamFrames is how many placeholders at the end of the queue are made again with sound when the packets stop there: Engine's encoder
// begins with the last SE_WARM frames it was given (tools/ui-mod/stems_encode.h), and silence there would be heard at the seam.
const seamFrames = 4 * 1024

// dropPlaceholders takes queued placeholders back, as if the renderer had not answered them yet: the last keep of them, or all when
// the hook no longer has packets for any. Whoever goes on, a renderer or the deck's separator, makes them with their sound.
func (p *pipeline) dropPlaceholders() {
	if p.empty == 0 || p.resumed && !p.noPackets { // the seam is made once, not at every try
		return
	}
	at, first := 0, -1 // frames of the queue before the cut
	for _, r := range p.runs {
		if r.empty && first < 0 {
			first = at
		}
		at += r.n
	}
	cut := first
	if last := p.runs[len(p.runs)-1]; !p.noPackets {
		if !last.empty { // sound follows them: Engine's encoder already goes on from there
			return
		}
		cut = max(first, at-seamFrames, at-last.n)
	}
	gone, sound := at-cut, 0
	for left := gone; left > 0; {
		r := &p.runs[len(p.runs)-1]
		k := min(r.n, left)
		if r.empty {
			p.empty -= k
		} else {
			sound += k
		}
		if left, r.n = left-k, r.n-k; r.n == 0 {
			p.runs = p.runs[:len(p.runs)-1]
		}
	}
	for i := range p.planes {
		p.planes[i] = p.planes[i][:len(p.planes[i])-sound*4]
	}
	p.kept -= gone
	p.inHead -= gone * 4
	p.returned -= int64(gone)
}

// answered drops the n frames the renderer just returned from the input it still owes, and lets Engine send more.
func (p *pipeline) answered(n int) {
	p.returned += int64(n)
	if len(p.input) > 0 {
		p.inHead = min(p.inHead+n*4, len(p.input[0]))
	}
	p.room.Broadcast()
}

// inFlight is how many frames Engine sent that the renderer has not answered.
func (p *pipeline) inFlight() int {
	if len(p.input) == 0 {
		return 0
	}
	return (len(p.input[0]) - p.inHead) / 4
}

// compactInput drops the answered frames from the front of the kept input, as compact does for the planes.
// Under aac2 (once queueZero has started), input frames are retained until covering AAC packets have
// actually been written to the hook socket so mid-stream fallback can re-separate any uncovered tail.
func (p *pipeline) compactInput() {
	drop := p.inHead - p.kept*4
	if drop <= 0 || len(p.input) == 0 {
		return
	}
	if p.zeroFrom >= 0 && p.aac != nil {
		covered := max(p.zeroFrom, p.aac.sentEnd())
		if covered < p.returned {
			if covered <= p.inBase {
				drop = 0
			} else {
				drop = min(drop, int((covered-p.inBase)*4))
			}
		}
	}
	if drop <= 0 {
		return
	}
	switch n := len(p.input[0]); {
	case drop == n:
		for c := range p.input {
			p.input[c] = p.input[c][:0]
		}
		p.inBase += int64(drop / 4)
		p.inHead = 0
	case drop >= n/2:
		for c := range p.input {
			p.input[c] = p.input[c][:copy(p.input[c], p.input[c][drop:])]
		}
		p.inBase += int64(drop / 4)
		p.inHead -= drop
	}
}

func (p *pipeline) inFlightFull() bool {
	n := p.inFlight()
	if p.eng.SampleRate > 0 && float64(n) >= p.eng.SampleRate*maxInFlight {
		return true
	}
	return len(p.input) > 0 && n*len(p.input)*4 >= maxInFlightBytes
}

// needsEngineFrameForAAC reports that aac2 released the hold with queued stem frames
// ready for Engine while the hook has not yet answered "V" (or given up). Because
// stems_encode.h only runs se_check() inside avcodec_send_frame() once Engine receives
// stems, waitRoom must let Engine exchange blocks to drain queued stems even when
// inFlight is already at maxInFlight.
func (p *pipeline) needsEngineFrameForAAC() bool {
	return !p.hold && p.aac != nil && p.aac2 && !p.aacVerified && !p.aac.gone.Load() && !p.aac.verified() && p.queued() > 0
}

// waitRoom holds the uploader's reader, and so Engine, while maxInFlight seconds are with the renderer.
// Once the check-window hold releases, queued frames must still be delivered to Engine so the hook
// receives its first encoder frame and can emit its "V"/"F" verdict without circular-wait deadlock.
func (p *pipeline) waitRoom() {
	p.mu.Lock()
	for !p.closed && p.local == nil && !p.ended && p.eng.SampleRate > 0 && p.inFlightFull() && !p.needsEngineFrameForAAC() {
		p.room.Wait()
	}
	p.mu.Unlock()
}

// close ends the session for anyone waiting for room.
func (p *pipeline) close() {
	p.mu.Lock()
	p.closed = true
	p.room.Broadcast()
	p.more.Broadcast()
	p.mu.Unlock()
}

// drainApart has a goroutine of its own hand Engine what is left once it has sent everything (drain). broken is told when Engine takes
// nothing any more. Without it whoever has the frames writes them.
func (p *pipeline) drainApart(broken func()) {
	p.mu.Lock()
	p.apart, p.broken = true, broken
	p.mu.Unlock()
	p.wrote = make(chan struct{})
	go func() {
		defer close(p.wrote)
		p.drain()
	}()
}

// settleWait is how long a session that has ended waits for the block that is on its way to Engine.
const settleWait = 2 * time.Second

// settle waits, after close, until nobody writes to Engine any more: whatever the caller hands Engine next must not meet the rest of a
// block. An Engine that takes nothing is not waited for.
func (p *pipeline) settle() {
	t := time.NewTimer(settleWait)
	defer t.Stop()
	select {
	case <-p.wrote:
	case <-t.C:
	}
}

// drain hands Engine the frames that are left behind its last block, at Engine's pace, and then its final reply.
//
// It never holds the lock while it writes, and nobody who reads the renderer's stream does this work: Engine takes nothing while it
// waits for one of the renderer's packets, and that packet may be the next thing in the stream. They used to wait for each other
// whenever Engine had sent the whole song before the first stems were back, which is every song of up to a minute: after three
// seconds the hook gave up, and the placeholders that followed became a silent rest of the song (#576).
func (p *pipeline) drain() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for {
		switch {
		case p.closed || p.ended || p.err != nil:
			return
		case p.done && p.owed == 0 && !p.hold && p.ready() > 0:
			p.writeFree(p.takeReply(p.maxBlock))
		case p.canEnd(p.final):
			if p.writeFree([]byte(endReply)); p.err == nil {
				p.ended = true
				close(p.endedCh)
			}
		default:
			p.more.Wait()
			continue
		}
		p.more.Broadcast() // for waitEnd
	}
}

// writeFree is write without the lock: only drain, which alone writes to Engine by then, may do that.
func (p *pipeline) writeFree(b []byte) {
	p.eng.FeedOut(b)
	p.mu.Unlock()
	_, e := p.out.Write(b)
	p.mu.Lock()
	if e != nil && p.err == nil {
		p.err = e
		if p.broken != nil {
			p.broken()
		}
	}
}

// waitEnd waits until Engine has everything, as far as it will come: over is Engine's own end of stream.
func (p *pipeline) waitEnd(ctx context.Context, over <-chan struct{}) {
	stop := context.AfterFunc(ctx, func() {
		p.mu.Lock()
		p.more.Broadcast()
		p.mu.Unlock()
	})
	defer stop()
	if over != nil {
		quit := make(chan struct{})
		defer close(quit)
		go func() {
			select {
			case <-over:
				p.mu.Lock()
				p.more.Broadcast()
				p.mu.Unlock()
			case <-quit:
			}
		}()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.apart && !p.ended && !p.closed && p.err == nil && ctx.Err() == nil {
		if p.done { // what is still with the renderer never comes: nobody asks it any more
			if p.owed == 0 && !p.hold && p.ready() == 0 && !p.canEnd(p.final) {
				return
			}
		} else if over == nil || isClosed(over) {
			return
		}
		p.more.Wait()
	}
}

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// hookLeft is told that the hook gave up although it had taken the renderer's packets: from here on Engine encodes what it is
// given, so it must get sound and no placeholder. It reports whether the renderer has to send that sound again.
func (p *pipeline) hookLeft() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended || p.closed || p.local != nil || !p.aac2 || p.err != nil {
		return false
	}
	p.noPackets = true
	return p.empty > 0 || p.inFlight() > 0
}

// workerHeard reports that the renderer's worker has sent at least one byte of the Stems stream (its greeting or
// data). An HTTP 200 is not that: the backend flushes the status before it reads the worker's stdout (107 P2).
func (p *pipeline) workerHeard() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.heard
}

// progress reports the frames the renderer has returned, and whether it owes some (the stall watchdog's view).
func (p *pipeline) progress() (int64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.returned, p.local == nil && !p.ended && !p.closed && p.inFlight() > 0
}

// failed reports whether the session itself is broken, not only the renderer: nobody can go on with it.
func (p *pipeline) failed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err != nil || p.closed
}

// goLocal hands the rest of the session to the deck's own separator (#197 round 4): the renderer failed or stalled
// mid-way. The frames it still owes, and everything Engine sends from now on, are separated on the deck; the stems
// Engine has so far stay the renderer's. It returns the first frame the deck separates, or false when it cannot
// (nothing to continue, Engine already has everything, uncovered aac2 zero frames already reached Engine, or a
// stream the deck's separator does not take).
func (p *pipeline) goLocal() (int64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ch, rate := p.eng.Channels, p.eng.SampleRate
	if p.local != nil || p.ended || p.err != nil || p.maxBlock == 0 || ch < 1 || ch > 2 || !(rate >= 8000 && rate <= 192000) ||
		p.nplanes != 0 && p.nplanes != 4*ch {
		return 0, false
	}
	if p.zeroFrom >= 0 {
		covered := p.zeroFrom
		if p.aac != nil {
			covered = max(covered, p.aac.sentEnd())
		}
		if p.eng.FramesOut > covered {
			// Uncovered zero placeholder frames were already written to Engine; falling back would
			// leave a silent audio hole in the saved .stems file.
			return 0, false
		}
		if covered < p.returned {
			rewindTo := max(p.eng.FramesOut, covered)
			if rewindTo < p.inBase || len(p.input) != ch {
				return 0, false
			}
			dropFrames := int(p.returned - rewindTo)
			if dropFrames > p.queued() {
				return 0, false
			}
			for i := range p.planes {
				p.planes[i] = p.planes[i][:len(p.planes[i])-dropFrames*4]
			}
			p.returned = rewindTo
			p.inHead = int((rewindTo - p.inBase) * 4)
		}
	}
	if p.nplanes == 0 { // the renderer stopped before it said how wide its replies are: the deck says it now
		if p.greeted {
			return 0, false
		}
		p.write([]byte("preparing=ready\nnumReturnChannels=" + strconv.Itoa(4*ch) + "\n\n"))
		p.nplanes, p.planes = 4*ch, make([][]byte, 4*ch)
		for ; p.owed > 0; p.owed-- {
			p.reply(p.maxBlock)
		}
	}
	p.dropPlaceholders()
	s := newSeparator(ch, rate)
	p.local, p.hold, p.cur, p.want = s, false, p.cur[:0], 0
	if len(p.input) == ch {
		n := p.inFlight()
		for c := range p.input {
			for x := p.input[c][p.inHead:]; len(x) >= 4; x = x[4:] {
				s.in[c] = append(s.in[c], math.Float32frombits(binary.LittleEndian.Uint32(x)))
			}
			p.input[c] = p.input[c][:0]
		}
		p.inHead, p.kept, s.owed = 0, 0, s.owed+n
		s.run()
	}
	p.takeLocal()
	if p.done {
		s.drain()
		p.takeLocal()
		p.flush()
		p.end(false)
	}
	p.room.Broadcast()
	p.more.Broadcast()
	return p.returned, true
}

// separateLocally feeds one complete Engine block (n bytes per channel, planar float32) to the deck's separator.
func (p *pipeline) separateLocally(block []byte, n int) {
	s := p.local
	for c := range s.in {
		for x := block[c*n : (c+1)*n]; len(x) >= 4; x = x[4:] {
			s.in[c] = append(s.in[c], math.Float32frombits(binary.LittleEndian.Uint32(x)))
		}
	}
	s.owed += n / 4
	s.run()
	p.takeLocal()
}

// takeLocal moves the deck separator's output into the planes, in the order the renderer's replies use.
func (p *pipeline) takeLocal() {
	p.compact()
	if len(p.local.out) > 0 {
		p.follow(len(p.local.out[0]), false)
		p.kept = 0
	}
	for i, plane := range p.local.out {
		var dst []byte
		p.planes[i], dst = extend(p.planes[i], len(plane)*4)
		for _, v := range plane {
			binary.LittleEndian.PutUint32(dst, math.Float32bits(v))
			dst = dst[4:]
		}
		p.local.out[i] = plane[:0]
	}
}

// unpackPlane turns packed int16 samples into float32 bytes (dst is twice as long as src). The loops
// below shrink their slices instead of indexing, so the compiler needs no bounds checks: these two
// loops are most of what the deck helper computes.
func unpackPlane(dst, src []byte) {
	le := binary.LittleEndian
	for len(src) >= 2 && len(dst) >= 4 {
		le.PutUint32(dst, math.Float32bits(float32(int16(le.Uint16(src)))/packScale))
		src, dst = src[2:], dst[4:]
	}
}

// rebuildMelody sets dst to Engine's input minus the three stems, sample by sample in float32.
func rebuildMelody(dst, x, a, b, d []byte) {
	le := binary.LittleEndian
	for len(dst) >= 4 && len(x) >= 4 && len(a) >= 4 && len(b) >= 4 && len(d) >= 4 {
		f := math.Float32frombits(le.Uint32(x)) - math.Float32frombits(le.Uint32(a)) -
			math.Float32frombits(le.Uint32(b)) - math.Float32frombits(le.Uint32(d))
		le.PutUint32(dst, math.Float32bits(f))
		dst, x, a, b, d = dst[4:], x[4:], a[4:], b[4:], d[4:]
	}
}

func (p *pipeline) write(b []byte) {
	if p.err == nil {
		p.eng.FeedOut(b)
		if _, e := p.out.Write(b); e != nil {
			p.err = e
		}
	}
}

// queued is how many frames wait for Engine, placeholders among them.
func (p *pipeline) queued() int {
	if len(p.planes) == 0 {
		return 0
	}
	return (len(p.planes[0])-p.head)/4 + p.empty
}

// ready is how many of them Engine may have: placeholders only while the hook has packets for them.
func (p *pipeline) ready() int {
	if !p.noPackets || p.empty == 0 {
		return p.queued()
	}
	n := 0
	for _, r := range p.runs {
		if r.empty {
			break
		}
		n += r.n
	}
	return n
}

// takeReply takes up to n frames off the queue and returns the reply that hands them to Engine: the header and every plane.
func (p *pipeline) takeReply(n int) []byte {
	n = min(n, p.ready())
	b := strconv.AppendInt(append(p.rbuf[:0], "returnFrames="...), int64(n), 10)
	b = append(b, '\n', '\n')
	if n > 0 {
		for i := range p.planes {
			at, left := p.head, n
			for _, r := range p.runs {
				k := min(r.n, left)
				if r.empty {
					var dst []byte
					b, dst = extend(b, k*4)
					clear(dst)
				} else {
					b = append(b, p.planes[i][at:at+k*4]...)
					at += k * 4
				}
				if left -= k; left == 0 {
					break
				}
			}
		}
		for left := n; left > 0; {
			r := &p.runs[0]
			k := min(r.n, left)
			if p.kept > 0 && (r.empty || p.kept >= p.queued()) { // from the first placeholder on
				p.kept -= k
			}
			if r.empty {
				p.empty -= k
			} else {
				p.head += k * 4
			}
			if left, r.n = left-k, r.n-k; r.n == 0 {
				p.runs = append(p.runs[:0], p.runs[1:]...)
			}
		}
		if p.empty == 0 {
			p.kept = 0
		}
	}
	p.rbuf = b
	return b
}

// reply hands Engine up to n queued frames in one write.
func (p *pipeline) reply(n int) { p.write(p.takeReply(n)) }

// finishBlock emits or records the single reply owed for a completed Engine block.
func (p *pipeline) finishBlock() {
	if p.nplanes == 0 {
		p.owed++
	} else if p.hold {
		p.reply(0)
	} else {
		p.reply(p.maxBlock)
	}
}

// flush sends every queued frame, in maxBlock pieces, or has it done (drain).
func (p *pipeline) flush() {
	if p.apart {
		p.more.Broadcast()
		return
	}
	for !p.hold && p.ready() > 0 {
		p.reply(p.maxBlock)
	}
}

// setAAC2 marks the session aac2 under the lock the pump reads it with (needsEngineFrameForAAC).
func (p *pipeline) setAAC2() {
	p.mu.Lock()
	p.aac2 = true
	p.mu.Unlock()
}

// holdFor starts holding Engine's stems for an Engine-encoder session (#197), before any reply is read.
func (p *pipeline) holdFor(l *aacLink) {
	p.mu.Lock()
	p.aac, p.hold = l, l != nil
	p.mu.Unlock()
}

// checkHold lets Engine's stems go once the link says so; final: the renderer has sent everything.
func (p *pipeline) checkHold(final bool) {
	if p.hold && p.aac.hold(p.planes, p.queued(), int(math.Round(p.eng.SampleRate)), final) {
		p.hold = false
		p.room.Broadcast()
		if p.done && !p.ended {
			p.flush()
			p.end(false)
		}
	}
}

// resumable reports whether another request can go on with this session (prepareLANResume).
func (p *pipeline) resumable() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.canResume()
}

func (p *pipeline) canResume() bool {
	ch := p.eng.Channels
	return p.local == nil && !p.ended && p.err == nil && p.packed && p.nplanes != 0 && p.maxBlock > 0 && ch > 0 &&
		len(p.initRaw) > 0 && len(p.input) == ch
}

// prepareLANResume snapshots every unanswered Engine frame into a fresh packed-upload
// stream (init + blocks from p.inHead onward + optional done) and resets the downstream
// parser so proxyWithEncode can continue on the same LAN renderer without aac2 instead
// of falling back to local on-deck separation. Safe to call repeatedly on 503 retries.
func (p *pipeline) prepareLANResume() (replay []byte, gen uint64, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.canResume() {
		return nil, 0, false
	}
	ch := p.eng.Channels
	p.dropPlaceholders()
	p.compactInput()
	rem := p.inFlight()
	replay = append(replay, p.initRaw...)
	replayBlocks := 0
	var blk []byte
	for off := 0; off < rem; {
		n := min(p.maxBlock, rem-off)
		replay = append(replay, "action=block\nnumSamples="...)
		replay = strconv.AppendInt(replay, int64(n), 10)
		replay = append(replay, '\n', '\n')
		need := n * ch * 4
		if cap(blk) < need {
			blk = make([]byte, need)
		}
		blk = blk[:need]
		for c := 0; c < ch; c++ {
			copy(blk[c*n*4:(c+1)*n*4], p.input[c][p.inHead+off*4:p.inHead+(off+n)*4])
		}
		at, m := len(replay), need/2
		replay = slices.Grow(replay, m)[:at+m]
		packSamples(replay[at:], blk)
		off += n
		replayBlocks++
	}
	if p.done {
		replay = append(replay, "action=done\n\n"...)
	}
	p.down = stream{keep: true, data: p.down.data}
	p.cur, p.want = p.cur[:0], 0
	p.replies = 0
	p.blocks = replayBlocks
	p.final = false
	p.aac, p.aac2, p.aacVerified, p.hold, p.noPackets = nil, false, false, false, false
	p.resumed = true
	p.resumeGen++
	p.room.Broadcast()
	return replay, p.resumeGen, true
}

// end gives Engine its final reply once every frame it sent is back with it (#197 round 3), or with the renderer's
// own final reply (final). Engine then finishes at once: a renderer that stalls after its last stems, as an 8 GB
// Mac short of memory did for 32 s on a deck, no longer holds Engine at 97 %. What the renderer sends afterwards
// is still read and checked, only never forwarded.
func (p *pipeline) end(final bool) {
	if p.apart {
		p.more.Broadcast()
	} else if p.canEnd(final) {
		p.write([]byte(endReply))
		p.ended = true
		close(p.endedCh)
	}
}

// endReply is the last thing Engine gets.
const endReply = "returnFrames=0\n\n"

func (p *pipeline) canEnd(final bool) bool {
	return !p.ended && p.done && (final && (!p.apart || p.queued() == 0) ||
		!(p.hold || p.owed > 0 || p.nplanes == 0 || p.queued() > 0 || p.eng.FramesOut != p.eng.FramesIn))
}

// aacArrived re-checks the hold after the link forwarded a renderer packet.
func (p *pipeline) aacArrived() {
	p.mu.Lock()
	if len(p.planes) > 0 {
		p.checkHold(false)
	}
	p.mu.Unlock()
}

// fromEngine takes bytes Engine sends and returns what goes to the renderer:
// the same bytes, or with packing each block's PCM as int16. The result is
// valid until the next call.
func (p *pipeline) fromEngine(b []byte) ([]byte, error) {
	up, _, err := p.fromEngineGen(b)
	return up, err
}

func (p *pipeline) fromEngineGen(b []byte) ([]byte, uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.eng.FeedIn(b)
	p.upOut = p.upOut[:0] // reused: the caller copies what it gets before its next call
	e := p.up.feed(b, func(f map[string]string) (int64, error) {
		if p.maxBlock == 0 {
			p.upOut = append(p.upOut, p.up.raw...)
			p.initRaw = append(p.initRaw[:0], p.up.raw...)
			n, err := strconv.Atoi(f["maxBlockSize"])
			if err != nil || n <= 0 || p.eng.Channels <= 0 {
				return 0, fmt.Errorf("stems pipeline: bad init %v", f)
			}
			p.maxBlock = n
			return 0, nil
		}
		switch f["action"] {
		case "block":
			if p.done {
				return 0, fmt.Errorf("stems protocol: block after done")
			}
			if p.eng.Channels <= 0 {
				return 0, fmt.Errorf("stems pipeline: missing input channels")
			}
			n, err := count(f, "numSamples", p.maxBlock)
			if err != nil {
				return 0, err
			}
			p.started = true
			if p.input == nil {
				p.input = make([][]byte, p.eng.Channels)
			}
			p.in, p.inGot, p.inWant = p.in[:0], 0, n*p.eng.Channels*4
			if p.inWant == 0 {
				if p.local == nil {
					p.blocks++
					p.upOut = append(p.upOut, p.up.raw...)
				}
				p.finishBlock()
			} else if p.packed {
				p.inHdr = append(p.inHdr[:0], p.up.raw...)
			} else if p.local == nil {
				p.upOut = append(p.upOut, p.up.raw...)
			}
			return int64(p.inWant), nil
		case "done":
			if p.local == nil {
				p.upOut = append(p.upOut, p.up.raw...)
			}
			p.done = true
			if p.local != nil {
				p.local.drain()
				p.takeLocal()
			}
			if p.owed == 0 {
				p.flush()
				p.end(false)
			}
		default:
			if p.local == nil {
				p.upOut = append(p.upOut, p.up.raw...)
			}
		}
		return 0, nil
	})
	if e == nil {
		e = p.eng.Err()
	}
	return p.upOut, p.resumeGen, cmpErr(e, p.err)
}

// Write takes the renderer's stream. Headers other than replies (its
// greeting) go to Engine as sent; replies feed the queue.
func (p *pipeline) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(b) > 0 {
		p.heard = true
	}
	if p.local != nil {
		return len(b), nil // the deck separates the rest: whatever the renderer still sends is not used
	}
	e := p.down.feed(b, func(f map[string]string) (int64, error) {
		v, ok := f["returnFrames"]
		if !ok {
			if c, has := f["numReturnChannels"]; has {
				if p.nplanes != 0 {
					return 0, fmt.Errorf("stems pipeline: duplicate numReturnChannels %q", c)
				}
				n, err := strconv.Atoi(c)
				if err != nil || n <= 0 || n > 64 || n%4 != 0 || p.eng.Channels <= 0 || n != 4*p.eng.Channels {
					return 0, fmt.Errorf("stems pipeline: bad numReturnChannels %q", c)
				}
				if p.resumed {
					if n != p.nplanes {
						return 0, fmt.Errorf("stems pipeline: resumed numReturnChannels %d != %d", n, p.nplanes)
					}
					return 0, nil
				}
				p.write(p.down.raw)
				p.nplanes, p.planes = n, make([][]byte, n)
				for ; p.owed > 0; p.owed-- {
					p.reply(p.maxBlock)
				}
				return 0, nil
			}
			if !p.resumed {
				p.write(p.down.raw)
				if f["preparing"] == "initialising" {
					p.greeted = true
				}
			}
			return 0, nil
		}
		n, err := count(f, "returnFrames", 1<<20)
		if err != nil || p.nplanes == 0 || !(p.started || p.done) {
			return 0, fmt.Errorf("stems pipeline: unexpected returnFrames %q", v)
		}
		if p.ended && n > 0 {
			return 0, fmt.Errorf("stems pipeline: %d frames returned after every frame was back", n)
		}
		if p.packed && n > 0 && (len(p.input) != p.nplanes/4 || n > p.inFlight()) {
			return 0, fmt.Errorf("stems pipeline: %d frames returned beyond the input", n)
		}
		p.replies++
		if n == 0 && p.done && p.replies > p.blocks && p.inFlight() == 0 {
			// The renderer's final reply once every frame Engine sent is back. A zero reply while frames are
			// still owed is not final: a lookahead renderer answers 0,4,0,4,0 for two blocks of four (107 round 2),
			// and a reply count says nothing about completion. A renderer that stops short ends its stream with
			// frames owed, so Complete fails and the deck's separator takes the rest, from the first frame the
			// renderer had not returned; a renderer that stalls is caught by the stall watchdog.
			p.final = true
		}
		if f["pcm"] == "0" {
			if !p.aac2 || p.aac == nil {
				return 0, errAACNotVerified
			}
			if n == 0 {
				p.want, p.cur = 0, p.cur[:0]
				return 0, nil
			}
			if !p.aacVerified {
				p.checkHold(false)
				if p.hold {
					return 0, errAACNotVerified
				}
				if p.done && !p.ended {
					p.flush()
				}
				if !p.aac.verified() {
					p.room.Broadcast()
					link := p.aac
					p.mu.Unlock()
					ok := link.waitVerified(aacWindowWait)
					p.mu.Lock()
					if p.local != nil {
						return 0, nil
					}
					if p.err != nil {
						return 0, p.err
					}
					if !ok {
						return 0, errAACNotVerified
					}
				}
				p.aacVerified = true
			}
			p.queueZero(n)
			p.want, p.cur = 0, p.cur[:0]
			return 0, nil
		}
		p.want, p.cur = n*p.nplanes*4, p.cur[:0]
		if p.packed {
			if p.packedStems == 4 {
				p.want = n * p.nplanes * 2
			} else {
				p.want = n * p.nplanes * 3 / 4 * 2
			}
		}
		return int64(p.want), nil
	})
	if e == nil && p.final {
		p.checkHold(true) // everything is here: decide now, before the final reply
	}
	if e == nil && p.done && !p.ended {
		p.flush()
		p.end(p.final)
	}
	return len(b), cmpErr(e, p.err)
}

// EngineComplete reports whether Engine has its whole session, whatever the renderer still sends: Engine sent
// done and got every frame back and its final reply.
func (p *pipeline) EngineComplete() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	if !p.ended {
		return fmt.Errorf("stems pipeline: Engine has %d of %d frames", p.eng.FramesOut, p.eng.FramesIn)
	}
	return p.eng.Complete()
}

// Complete reports whether Engine got a whole session.
func (p *pipeline) Complete() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	if (p.started || p.done) && !p.final {
		return fmt.Errorf("stems pipeline: renderer ended before its final reply")
	}
	return p.eng.Complete()
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// uploader is the upload: Engine's stream as fromEngine rewrites it. Its own goroutine reads
// Engine and answers every block at once, so the feed to Engine never waits for the network or
// for a renderer that is busy; the rewritten bytes wait in a bounded buffer for the HTTP
// transport. When the buffer is full the goroutine waits, so memory stays bounded.
type uploader struct {
	start   sync.Once // the goroutine starts with the first Read: a dial that fails leaves Engine's stdin untouched
	in      io.Reader
	p       *pipeline
	mu      sync.Mutex
	cond    *sync.Cond
	gen     uint64 // active attempt generation; increments on LAN resume so prior attempt readers exit immediately
	data    []byte // data[r:w] is waiting for the transport
	r, w    int
	limit   int
	err     error // how the stream ended, once the buffer has drained
	stopped bool
	local   bool          // #197 round 4: the deck separates the rest itself; nothing more goes to the renderer
	over    chan struct{} // closed once Engine's stream has ended
}

type uploadAttempt struct {
	u   *uploader
	gen uint64
	ctx context.Context // every attempt's Read also ends when it is cancelled
}

func (a *uploadAttempt) Read(b []byte) (int, error) {
	return a.u.readCtx(a.ctx, a.gen, b)
}

func newUploader(in io.Reader, p *pipeline, limit int) *uploader {
	u := &uploader{in: in, p: p, limit: limit, gen: 1, over: make(chan struct{})}
	u.cond = sync.NewCond(&u.mu)
	return u
}

// readerForCtx is readerFor for a request whose Read must stop when ctx ends: net/http waits for the body's
// Read to return before RoundTrip reports a header timeout, and a Read parked on the condition variable
// would otherwise hold a silent resume until Engine sends more.
func (u *uploader) readerForCtx(ctx context.Context, gen uint64) io.Reader {
	context.AfterFunc(ctx, func() {
		u.mu.Lock()
		u.cond.Broadcast()
		u.mu.Unlock()
	})
	return &uploadAttempt{u: u, gen: gen, ctx: ctx}
}

// resume switches the upload stream to generation gen with replay as its initial
// bytes (init header + packed unanswered frames + optional done). Any reader from
// an older generation returns io.ErrClosedPipe immediately.
func (u *uploader) resume(gen uint64, replay []byte) {
	u.mu.Lock()
	u.gen = gen
	if cap(u.data) < len(replay) {
		u.data = make([]byte, len(replay))
	} else {
		u.data = u.data[:len(replay)]
	}
	copy(u.data, replay)
	u.r, u.w = 0, len(replay)
	u.cond.Broadcast()
	u.mu.Unlock()
}

func (u *uploader) pump(in io.Reader, p *pipeline) {
	buf := make([]byte, 64<<10)
	for {
		p.waitRoom()
		n, e := in.Read(buf)
		if n > 0 {
			up, gen, err := p.fromEngineGen(buf[:n])
			if err != nil {
				u.finish(err, true)
				return
			}
			if !u.push(up, gen) {
				return
			}
		}
		if e != nil {
			u.finish(e, false)
			return
		}
	}
}

// push queues b for generation gen, waiting while the buffer is full or resume() is
// installing replay for gen. Stale chunks (gen < u.gen) are already covered by replay
// and discarded. Reports false once the upload is stopped.
func (u *uploader) push(b []byte, gen uint64) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(b) == 0 {
		return !u.stopped
	}
	for gen > u.gen && !u.stopped && !u.local {
		u.cond.Wait()
	}
	for u.w-u.r >= u.limit && gen == u.gen && !u.stopped && !u.local {
		u.cond.Wait()
	}
	if u.stopped {
		return false
	}
	if u.local || gen < u.gen {
		return true
	}
	if u.w+len(b) > len(u.data) {
		if u.r > 0 { // reuse the space the transport has already taken
			u.w = copy(u.data, u.data[u.r:u.w])
			u.r = 0
		}
		if u.w+len(b) > len(u.data) {
			u.data = append(u.data[:u.w], make([]byte, max(u.w+len(b), 2*len(u.data))-u.w)...)
		}
	}
	u.w += copy(u.data[u.w:], b)
	u.cond.Broadcast()
	return true
}

// finish ends the stream with err; drop discards what the transport has not taken yet.
func (u *uploader) finish(err error, drop bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.err == nil {
		u.err = err
	}
	select {
	case <-u.over:
	default:
		close(u.over)
	}
	if drop {
		u.r, u.w = 0, 0
	}
	u.cond.Broadcast()
}

func (u *uploader) Read(b []byte) (int, error) {
	return u.readGen(1, b)
}

func (u *uploader) readGen(gen uint64, b []byte) (int, error) {
	return u.readCtx(nil, gen, b)
}

func (u *uploader) readCtx(ctx context.Context, gen uint64, b []byte) (int, error) {
	u.start.Do(func() { go u.pump(u.in, u.p) })
	u.mu.Lock()
	defer u.mu.Unlock()
	for u.gen == gen && u.r == u.w && u.err == nil && !u.stopped && !u.local && (ctx == nil || ctx.Err() == nil) {
		u.cond.Wait()
	}
	if ctx != nil && ctx.Err() != nil && u.r == u.w {
		return 0, ctx.Err()
	}
	if u.local || u.gen != gen {
		return 0, io.ErrClosedPipe
	}
	if u.r < u.w {
		n := copy(b, u.data[u.r:u.w])
		if u.r += n; u.r == u.w {
			u.r, u.w = 0, 0
		}
		u.cond.Broadcast()
		return n, nil
	}
	if u.err != nil {
		return 0, u.err
	}
	return 0, io.ErrClosedPipe
}

// cut reports whether Engine closed its stream before it had sent the whole song: it has given the song up.
func (u *uploader) cut(p *pipeline) bool {
	if !isClosed(u.over) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.done
}

// failure is how Engine's side of the upload ended when that was not Engine's end of stream.
func (u *uploader) failure() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.err != nil && u.err != io.EOF {
		return u.err
	}
	return nil
}

// toLocal stops the upload but keeps reading Engine (#197 round 4): the deck separates the rest itself.
func (u *uploader) toLocal() {
	u.mu.Lock()
	u.local, u.r, u.w = true, 0, 0
	u.cond.Broadcast()
	u.mu.Unlock()
}

// stop ends the upload: a blocked Read returns and the goroutine stops queueing.
func (u *uploader) stop() {
	u.mu.Lock()
	u.stopped = true
	u.cond.Broadcast()
	u.mu.Unlock()
}
