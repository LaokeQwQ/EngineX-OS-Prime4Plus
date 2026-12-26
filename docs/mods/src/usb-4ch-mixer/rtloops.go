package usb4ch

import (
	"math"
	"net"
	"sync/atomic"
	"time"
)

// Real-time audio loops (usb-4ch-mixer 1.2.0).
//
// Each audio loop runs its period on its own SCHED_FIFO thread (rt_linux.go) through a step method
// that allocates nothing, takes no mutex and does no channel operation: everything it needs is
// preallocated by the control goroutine that set the loop up, it hands audio to the other loops
// through the lock-free DriftQueue, takes configuration and the tap reader through atomics, and
// publishes telemetry through atomics. Its only blocking calls are the kernel waits: poll(2) and
// the ALSA write/read ioctl, poll(2) and recvfrom on the UDP socket, nanosleep for the sender's
// pacing. Discovery, opening devices and sockets, status, logging and every f.mu update run on
// normal-priority goroutines. rtloops_test.go checks both: AllocsPerRun of each step is 0 and the
// step methods contain no lock, channel, select, go, defer or allocation.

// toneNames are the labels ToneGen returns; telemetry stores an index so the loops never box a string.
var toneNames = [...]string{"off", "all", "cycle", "ch1", "ch2", "ch3", "ch4"}

func toneIndex(label string) int32 {
	for i := range toneNames {
		if toneNames[i] == label {
			return int32(i)
		}
	}
	return 0
}

func toneLabel(i int32) string {
	if i < 0 || int(i) >= len(toneNames) {
		return "off"
	}
	return toneNames[i]
}

// stopFlag mirrors a stop channel into an atomic flag for the audio loops. The watcher goroutine
// runs at normal priority and ends with release.
func stopFlag(stop <-chan struct{}) (*atomic.Bool, func()) {
	flag := &atomic.Bool{}
	done := make(chan struct{})
	go func() {
		select {
		case <-stop:
			flag.Store(true)
		case <-done:
		}
	}()
	return flag, func() { close(done) }
}

// tapLink hands the tap reader between its keeper (normal priority) and one audio loop.
type tapLink struct {
	pending atomic.Pointer[Tap4Reader] // keeper -> loop: a reader to adopt
	drop    atomic.Bool                // keeper -> loop: stop using the current reader
	inUse   atomic.Pointer[Tap4Reader] // loop -> keeper: the reader the loop reads now
	wantArm atomic.Bool                // control -> keeper: keep Engine's tap armed
}

// take runs on the audio loop: adopt a reader the keeper opened, or let go of a retired one.
func (l *tapLink) take(cur *Tap4Reader) *Tap4Reader {
	if l.drop.Load() {
		l.drop.Store(false)
		cur = nil
		l.inUse.Store(nil)
	}
	if p := l.pending.Swap(nil); p != nil {
		cur = p
		l.inUse.Store(p)
	}
	return cur
}

// tapKeeper opens, arms, heartbeats and retires the tap reader of one audio loop and publishes its
// status. A reader is closed only once the loop no longer reads it, or after the loop has ended
// (the caller closes stop after the loop returns).
func (f *mixerMod) tapKeeper(l *tapLink, stop <-chan struct{}, hint string) {
	var active *Tap4Reader
	var lastTry, lastHB time.Time
	armed := false
	defer func() {
		if p := l.pending.Swap(nil); p != nil && p != active {
			p.Close()
		}
		if active != nil {
			active.Close()
		}
	}()
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case now := <-t.C:
			if active == nil {
				if !lastTry.IsZero() && now.Sub(lastTry) < time.Second {
					continue
				}
				lastTry = now
				r, err := OpenTap4(f.tap4Path)
				if err != nil {
					f.mu.Lock()
					f.tap4Status = Tap4Status{Available: false, Hint: hint}
					f.mu.Unlock()
					continue
				}
				active, armed, lastHB = r, false, time.Time{}
				l.pending.Store(r)
			}
			want := l.wantArm.Load()
			if want != armed {
				if want {
					active.Arm()
				} else {
					active.Disarm()
				}
				armed = want
			}
			if now.Sub(lastHB) < 400*time.Millisecond {
				continue
			}
			lastHB = now
			if armed {
				active.Heartbeat()
			}
			st := active.Status()
			f.mu.Lock()
			f.tap4Status = st
			f.mu.Unlock()
			if !st.WriterAlive {
				// Engine restarted and recreated the shm inode: retire this reader, reopen next tick.
				old := active
				active, lastTry = nil, time.Time{}
				if !l.pending.CompareAndSwap(old, nil) {
					l.drop.Store(true)
					for i := 0; i < 200 && l.inUse.Load() == old; i++ {
						time.Sleep(5 * time.Millisecond)
					}
				}
				old.Close()
			}
		}
	}
}

// pcmOut is the ALSA playback side of the host loop (*PCMStream; a fake in tests).
type pcmOut interface {
	WriteFrames(buf []byte, frames int, stop *atomic.Bool) (int, error)
	Xruns() uint64
}

// pcmIn is the ALSA capture side of the USB capture loop.
type pcmIn interface {
	ReadFrames(buf []byte, frames int, stop *atomic.Bool) (int, error)
}

func (f *mixerMod) publishHostTelemetry(active string, lFill, lPPM, rFill, rPPM float64) {
	f.activeTone.Store(toneIndex(active))
	f.leftFillBits.Store(math.Float64bits(lFill))
	f.leftPPMBits.Store(math.Float64bits(lPPM))
	f.rightFillBits.Store(math.Float64bits(rFill))
	f.rightPPMBits.Store(math.Float64bits(rPPM))
}

// hostStream is the DJM-450 writer: local tap and peer queue in, 8 channels out, one ALSA period
// per step.
type hostStream struct {
	f        *mixerMod
	out      pcmOut
	stop     *atomic.Bool
	tap      *tapLink
	reader   *Tap4Reader
	hostSide string
	peerOff  bool
	period   int
	tapBuf   []float32
	left4    []float32
	right4   []float32
	mix8     []float32
	pcmBytes []byte
	toneGen  ToneGen
	prevTone string
	statTick int
}

func newHostStream(f *mixerMod, out pcmOut, stop *atomic.Bool, tap *tapLink, hostSide string, peerOff bool, period int) *hostStream {
	// A reader the previous stream of this runHost adopted is still open: carry it over.
	return &hostStream{f: f, out: out, stop: stop, tap: tap, reader: tap.inUse.Load(), hostSide: hostSide, peerOff: peerOff, period: period,
		tapBuf: make([]float32, 512*4), left4: make([]float32, period*4), right4: make([]float32, period*4),
		mix8: make([]float32, period*8), pcmBytes: make([]byte, period*8*3)}
}

func (h *hostStream) step() error {
	h.reader = h.tap.take(h.reader)
	if h.reader != nil {
		for {
			n := h.reader.ReadAvailable(h.tapBuf, 512)
			if n <= 0 {
				break
			}
			h.f.leftQueue.Push(h.tapBuf[:n*4])
			if n < 512 {
				break
			}
		}
	}
	toneMode, _ := h.f.testToneState.Load().(string)
	if toneMode == "" {
		toneMode = "off"
	}
	if toneMode != h.prevTone {
		h.toneGen.Reset()
		h.prevTone = toneMode
	}
	active := "off"
	var lFill, lPPM, rFill, rPPM float64
	if toneMode != "off" {
		active = h.toneGen.Fill8(toneMode, h.mix8, h.period)
		// Drain the queues silently so they stay fresh when returning from test mode.
		_, lFill, lPPM = h.f.leftQueue.Pop(h.left4, h.period)
		if !h.peerOff {
			_, rFill, rPPM = h.f.rightQueue.Pop(h.right4, h.period)
		}
	} else {
		_, lFill, lPPM = h.f.leftQueue.Pop(h.left4, h.period)
		if !h.peerOff {
			_, rFill, rPPM = h.f.rightQueue.Pop(h.right4, h.period)
		} else {
			clear(h.right4)
		}
		mixHost8(h.hostSide, h.left4, h.right4, h.mix8, h.period)
	}
	h.f.updateMeters8(h.mix8, h.period)
	Float32ToS24_3LE(h.mix8, h.pcmBytes)
	n, err := h.out.WriteFrames(h.pcmBytes, h.period, h.stop)
	if n > 0 {
		h.f.framesWritten.Add(uint64(n))
	}
	h.f.mixerXruns.Store(h.out.Xruns())
	if err != nil {
		return err
	}
	h.statTick += h.period
	if h.statTick >= 2048 {
		h.statTick = 0
		h.f.publishHostTelemetry(active, lFill, lPPM, rFill, rPPM)
	}
	return nil
}

// run streams until stop or a write error, on its own SCHED_FIFO thread.
func (h *hostStream) run() error {
	defer realtimeAudioLoop()()
	for !h.stop.Load() {
		if err := h.step(); err != nil {
			return err
		}
	}
	return nil
}

// captureStream reads an external USB capture card into the peer queue, one period per step.
type captureStream struct {
	f       *mixerMod
	in      pcmIn
	stop    *atomic.Bool
	format  int
	chans   int
	pFrames int
	raw     []byte
	tmp     []float32
	out4    []float32
}

func newCaptureStream(f *mixerMod, in pcmIn, stop *atomic.Bool, format, chans, pFrames int) *captureStream {
	return &captureStream{f: f, in: in, stop: stop, format: format, chans: chans, pFrames: pFrames,
		raw: make([]byte, pFrames*chans*4), tmp: make([]float32, pFrames*chans), out4: make([]float32, pFrames*4)}
}

func (c *captureStream) step() error {
	n, err := c.in.ReadFrames(c.raw, c.pFrames, c.stop)
	if err != nil {
		return err
	}
	if n <= 0 {
		return nil
	}
	switch c.format {
	case sndPcmFormatS24_3LE:
		S24_3LEToFloat32(c.raw[:n*c.chans*3], c.tmp[:n*c.chans])
	case sndPcmFormatS32LE:
		S32LEToFloat32(c.raw[:n*c.chans*4], c.tmp[:n*c.chans])
	default:
		S16LEToFloat32(c.raw[:n*c.chans*2], c.tmp[:n*c.chans])
	}
	if c.chans == 4 {
		c.f.rightQueue.Push(c.tmp[:n*4])
	} else {
		for i := 0; i < n; i++ {
			c.out4[i*4+0] = c.tmp[i*2+0]
			c.out4[i*4+1] = c.tmp[i*2+1]
			c.out4[i*4+2] = 0
			c.out4[i*4+3] = 0
		}
		c.f.rightQueue.Push(c.out4[:n*4])
	}
	c.f.rightPackets.Add(1)
	return nil
}

func (c *captureStream) run() error {
	defer realtimeAudioLoop()()
	for !c.stop.Load() {
		if err := c.step(); err != nil {
			return err
		}
	}
	return nil
}

// udpSource is the receiving UDP socket of the LAN receiver (rt_linux.go; a fake in tests).
type udpSource interface {
	// Wait blocks in poll(2) up to 100 ms; false when nothing arrived.
	Wait() bool
	// Recv reads one queued datagram without blocking; peer is the sender's IPv4 address.
	Recv(p []byte) (n int, peer uint32, ok bool)
}

// lanRx receives the peer deck's packets into the peer queue. The packet's sender and flags go
// to rightPeer for the classifier goroutine, which does everything that needs interfaces,
// strings or f.mu.
type lanRx struct {
	f        *mixerMod
	src      udpSource
	stop     *atomic.Bool
	pkt      []byte
	floats   []float32
	lastSeq  uint32
	haveSeq  bool
	prevTail [4]float32
	haveTail bool
}

func newLANRx(f *mixerMod, src udpSource, stop *atomic.Bool) *lanRx {
	return &lanRx{f: f, src: src, stop: stop, pkt: make([]byte, lanHeaderBytes+lanMaxPayload), floats: make([]float32, 256*4)}
}

// rightPeerValid marks a published rightPeer value (IPv4 << 16 | flags).
const rightPeerValid = uint64(1) << 48

func (x *lanRx) step() {
	if !x.src.Wait() {
		return
	}
	for i := 0; i < 64; i++ { // what is queued now, bounded
		n, peer, ok := x.src.Recv(x.pkt)
		if !ok {
			return
		}
		x.handle(x.pkt[:n], peer)
	}
}

func (x *lanRx) handle(pkt []byte, peer uint32) {
	seq, frames, flags, err := DecodeLANPacketWithFlags(pkt, x.floats)
	if err != nil {
		return
	}
	gap := false
	if x.haveSeq {
		diff := seq - x.lastSeq
		if diff > 1 && diff < 1000 {
			x.f.rightLost.Add(uint64(diff - 1))
			gap = true
		}
	}
	x.lastSeq = seq
	x.haveSeq = true
	// Short 16-frame (0.33 ms) boundary crossfade across packet loss so drops never produce hard clicks.
	if gap && x.haveTail {
		blend := 16
		if frames < blend {
			blend = frames
		}
		for i := 0; i < blend; i++ {
			a := float32(i+1) / float32(blend+1)
			inv := 1.0 - a
			o := i * 4
			x.floats[o+0] = x.prevTail[0]*inv + x.floats[o+0]*a
			x.floats[o+1] = x.prevTail[1]*inv + x.floats[o+1]*a
			x.floats[o+2] = x.prevTail[2]*inv + x.floats[o+2]*a
			x.floats[o+3] = x.prevTail[3]*inv + x.floats[o+3]*a
		}
	}
	tailOff := (frames - 1) * 4
	x.prevTail[0] = x.floats[tailOff+0]
	x.prevTail[1] = x.floats[tailOff+1]
	x.prevTail[2] = x.floats[tailOff+2]
	x.prevTail[3] = x.floats[tailOff+3]
	x.haveTail = true
	x.f.rightPeer.Store(rightPeerValid | uint64(peer)<<16 | uint64(flags))
	if x.f.mixerActive.Load() {
		x.f.rightQueue.Push(x.floats[:frames*4])
	}
	x.f.rightPackets.Add(1)
	x.f.rightLastRxNs.Store(time.Now().UnixNano())
}

func (x *lanRx) run() {
	defer realtimeAudioLoop()()
	for !x.stop.Load() {
		x.step()
	}
}

// senderTarget is one immutable sending configuration published by the sender's control
// goroutine: the socket bound to the chosen local interface and the peer's address.
type senderTarget struct {
	fd    int
	dst   *udpDest
	flags uint16
	wired bool
	// Control-side bookkeeping, never read by the loop.
	conn    *net.UDPConn // behind fd; owned and closed by the control goroutine
	localIP string
	peerIP  string
}

// udpSink sends one datagram without blocking (rt_linux.go; a fake in tests).
type udpSink interface {
	Send(t *senderTarget, p []byte) bool
}

const lanToneDuration = 2 * time.Millisecond

// lanTx streams this deck's layers to the peer host, one paced tick per step.
type lanTx struct {
	f            *mixerMod
	sink         udpSink
	stop         *atomic.Bool
	tap          *tapLink
	reader       *Tap4Reader
	target       atomic.Pointer[senderTarget] // control -> loop
	inUse        atomic.Pointer[senderTarget] // loop -> control
	cur          *senderTarget
	left         bool
	side         string
	toneGen      ToneGen
	prevTone     string
	nextToneTick time.Time
	seq          uint32
	readBuf      []float32
	toneBuf      []float32
	pktBuf       []byte
	acc          []float32 // fixed capacity, accLen frames used
	accLen       int
}

func newLANTx(f *mixerMod, sink udpSink, stop *atomic.Bool, tap *tapLink, side string) *lanTx {
	return &lanTx{f: f, sink: sink, stop: stop, tap: tap, left: side == "left", side: side,
		readBuf: make([]float32, 512*4), toneBuf: make([]float32, lanChunkFrames*4),
		pktBuf: make([]byte, lanHeaderBytes+lanMaxPayload), acc: make([]float32, 4096*4)}
}

func (x *lanTx) send(chunk []float32, now time.Time) {
	t := x.cur
	if t == nil {
		return
	}
	x.seq++
	n, err := EncodeLANPacketWithFlags(x.seq, t.flags, chunk, x.pktBuf)
	if err != nil {
		return
	}
	if x.sink.Send(t, x.pktBuf[:n]) {
		x.f.rightTxPkts.Add(1)
		x.f.rightLastTxNs.Store(now.UnixNano())
	}
}

func (x *lanTx) step(now time.Time) {
	x.reader = x.tap.take(x.reader)
	if t := x.target.Load(); t != x.cur {
		x.cur = t
		x.inUse.Store(t)
	}
	toneMode, _ := x.f.testToneState.Load().(string)
	if toneMode == "" {
		toneMode = "off"
	}
	if toneMode != x.prevTone {
		x.toneGen.Reset()
		x.prevTone = toneMode
		x.nextToneTick = now
		x.accLen = 0
	}
	if toneMode != "off" {
		// Drain the live tap silently while sending test tones.
		if x.reader != nil {
			for x.reader.ReadAvailable(x.readBuf, 512) > 0 {
			}
		}
		// Pace 96 frames every 2.0 ms (48,000 Hz).
		for !now.Before(x.nextToneTick) {
			var active string
			if x.left {
				active = x.toneGen.FillLeft4(toneMode, x.toneBuf, lanChunkFrames)
			} else {
				active = x.toneGen.FillRight4(toneMode, x.toneBuf, lanChunkFrames)
			}
			x.f.updateMetersSender4(x.toneBuf, lanChunkFrames, x.side)
			x.send(x.toneBuf, now)
			x.f.activeTone.Store(toneIndex(active))
			x.nextToneTick = x.nextToneTick.Add(lanToneDuration)
			if now.Sub(x.nextToneTick) > 20*time.Millisecond {
				x.nextToneTick = now.Add(lanToneDuration)
				break
			}
		}
		return
	}
	if x.reader == nil {
		return
	}
	for {
		room := len(x.acc)/4 - x.accLen
		if room <= 0 {
			break
		}
		want := 512
		if room < want {
			want = room
		}
		n := x.reader.ReadAvailable(x.acc[x.accLen*4:], want)
		if n <= 0 {
			break
		}
		x.accLen += n
		if n < want {
			break
		}
	}
	chunkFrames := lanChunkFrames // Wi-Fi: fixed 96-frame (2.0 ms, 1168 B) packets for airtime
	if x.cur != nil && x.cur.wired {
		chunkFrames = 1 // wired: flush everything now in <=113-frame non-fragmented packets
	}
	for x.accLen >= chunkFrames {
		frames := chunkFrames
		if chunkFrames == 1 {
			frames = x.accLen
			if frames > lanWiredMaxChunk {
				// Split e.g. 225 frames evenly into 113 + 112.
				frames = (frames + 1) / 2
				if frames > lanWiredMaxChunk {
					frames = lanWiredMaxChunk
				}
			}
		}
		chunk := x.acc[:frames*4]
		x.f.updateMetersSender4(chunk, frames, x.side)
		x.send(chunk, now)
		copy(x.acc, x.acc[frames*4:x.accLen*4])
		x.accLen -= frames
	}
}

func (x *lanTx) run() {
	// Paced by a plain nanosleep on this thread, so the kernel wakes the sender directly; a Go
	// ticker would wake it through the runtime's normal threads. Made before real time starts.
	pace := newLoopPacer(1500 * time.Microsecond)
	defer realtimeAudioLoop()()
	for !x.stop.Load() {
		x.step(pace.Wait())
	}
}
