package stems

// #197: Engine's stems writer AAC-encodes the eight planes this helper returns, and on a deck that encode is most of
// every block's time. A renderer that can (tools/stems/engine_aac.py) encodes the same planes with Engine's settings
// and sends the packets as 'A' frames. They go to the UI hook in Engine (tools/ui-mod/stems_encode.h), which hands
// them to Engine's writer instead of encoding, but only after Engine's own decoder has turned them back into the
// planes of a check window this helper sends ahead. The hook decides on Engine's first encoder frame, so the window
// and the packets that cover it must be queued before Engine gets any stems: until then the pipeline holds them.
// Whatever goes wrong here, the helper gives up and Engine encodes as before.

import (
	"encoding/binary"
	"math"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// EncodeHeader asks a renderer that can for Engine's stems encode too; it answers with the same value and then
// sends 'A' frames besides the stems. Renderers and relays that do not know it ignore it.
const EncodeHeader = "X-Stems-Encode"

// EncodeAAC is FFmpeg's native AAC, Engine's octagonal layout, 640 kb/s (engine_aac.py).
// EncodeAAC2 adds post-window zero-PCM ticks ("pcm=0") once the renderer has sent both
// the active check window's PCM and the AAC packets covering it, cutting Wi-Fi downlink ~85%.
const (
	EncodeAAC  = "aac1"
	EncodeAAC2 = "aac2"
)

var (
	// hookAddr is the hook's socket in the Engine that started this helper.
	hookAddr = func() string { return "@enginex-stems-aac." + strconv.Itoa(os.Getppid()) }
	// aacWindowWait bounds how long Engine's stems wait for the packets covering the check window.
	aacWindowWait = 10 * time.Second
	// aacDrainWait bounds how long close() waits for the sender to write the queue to the hook.
	aacDrainWait = 2 * time.Second
)

const (
	aacQueueLimit = 16 << 20 // bytes waiting for the hook before the helper gives up
	aacWindowLen  = 2        // seconds of the check window
	aacWindowMax  = 15       // seconds of stems searched for an active window
	aacLookahead  = 3 * 1024 // frames the renderer's encoder may still hold back
)

type aacLink struct {
	conn        *net.UnixConn
	qMu         sync.Mutex
	q           chan []byte
	qClosed     bool          // protected by qMu; prevents enqueue from racing a close
	sent        chan struct{} // closed when the sender has returned: the queue is written (or skipped after giveUp)
	queued      atomic.Int64
	lastEnd     atomic.Int64 // end of the last packet forwarded, in frames (the first packet starts at -1024)
	lastSentEnd atomic.Int64 // end of the last 'P' packet actually written to l.conn
	ended       atomic.Bool  // the renderer's end record came: no more packets follow
	gone        atomic.Bool
	verdict     atomic.Value // the hook's answer: "V" (Engine writes the renderer's packets) or "F<reason>"
	verdictCh   chan struct{}
	verdictOnce sync.Once
	left        chan struct{} // closed when the hook gives the packets up after its "V" (#576)
	leftWhy     atomic.Value
	leftOnce    sync.Once
	once        sync.Once

	// below: only the response reader and the pipeline (under its lock) touch these
	session  bool
	nextWin  int // the next candidate window starts at nextWin seconds
	window   bool
	winEnd   int64
	chosen   time.Time
	released bool
}

// dialHook connects to the hook of the Engine that started this helper; nil when there is none (an older hook, the
// stems-encode feature switched off, the helper run by hand).
func dialHook() *aacLink {
	c, err := net.DialUnix("unixpacket", nil, &net.UnixAddr{Name: hookAddr(), Net: "unixpacket"})
	if err != nil {
		return nil
	}
	return newLink(c)
}

func newLink(c *net.UnixConn) *aacLink {
	l := &aacLink{conn: c, q: make(chan []byte, 4096), sent: make(chan struct{}), verdictCh: make(chan struct{}), left: make(chan struct{})}
	l.lastEnd.Store(-1024)
	l.lastSentEnd.Store(-1024)
	go l.send()
	go l.read()
	return l
}

func (l *aacLink) closeQ() {
	l.qMu.Lock()
	if !l.qClosed {
		l.qClosed = true
		close(l.q)
	}
	l.qMu.Unlock()
}

func (l *aacLink) send() {
	defer close(l.sent)
	for m := range l.q {
		if !l.gone.Load() {
			if _, err := l.conn.Write(m); err != nil {
				l.leave()
				l.giveUp()
			} else if len(m) >= 24 && m[0] == 'P' {
				end := int64(binary.LittleEndian.Uint64(m[8:])) + int64(binary.LittleEndian.Uint64(m[16:]))
				l.lastSentEnd.Store(end)
			}
		}
		l.queued.Add(-int64(len(m)))
	}
}

func (l *aacLink) read() {
	b := make([]byte, 256)
	n, err := l.conn.Read(b)
	if err == nil && n > 0 {
		l.verdict.Store(string(b[:n]))
	}
	l.verdictOnce.Do(func() { close(l.verdictCh) })
	if !l.verified() {
		return
	}
	// The hook has taken the packets. It can still give them up (one came too late, one was not as it should be): it says why and
	// closes, and from there on Engine encodes what it is given. Nobody listened, and what it was given were placeholders (#576).
	// At the end of a render it closes, too.
	for err == nil && n > 0 {
		if n, err = l.conn.Read(b); err == nil && n > 1 {
			l.leftWhy.Store(string(b[1:n]))
			l.leave()
		}
	}
	l.leave()
}

// leave is called by whoever notices first that the hook has hung up, the one that listens to it or the one that sends to it. When it
// was this helper that hung up, nothing has happened.
func (l *aacLink) leave() {
	if l.verified() && !l.gone.Load() {
		l.leftOnce.Do(func() { close(l.left) })
	}
}

// verified reports whether the hook has already answered "V".
func (l *aacLink) verified() bool {
	if l == nil {
		return false
	}
	v, _ := l.verdict.Load().(string)
	return v == "V"
}

// hasVerdict reports whether the hook has already answered (either "V" or "F...") or the link gave up.
func (l *aacLink) hasVerdict() bool {
	if l == nil {
		return true
	}
	v, _ := l.verdict.Load().(string)
	return v != "" || l.gone.Load()
}

// sentEnd returns the end frame of the last 'P' packet actually written to the hook socket.
func (l *aacLink) sentEnd() int64 {
	if l == nil {
		return -1024
	}
	return l.lastSentEnd.Load()
}

// waitVerified waits up to timeout for the hook's verdict and reports whether it answered "V".
func (l *aacLink) waitVerified(timeout time.Duration) bool {
	if l == nil {
		return false
	}
	if l.verified() {
		return true
	}
	if v, _ := l.verdict.Load().(string); v != "" || l.gone.Load() {
		return false
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-l.verdictCh:
	case <-t.C:
	}
	return l.verified()
}

// giveUp closes the connection: the hook then lets Engine encode (from the start, or from where packets stop).
func (l *aacLink) giveUp() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		l.gone.Store(true)
		l.closeQ()
		l.conn.Close()
		l.verdictOnce.Do(func() { close(l.verdictCh) })
	})
}

// finish says that no more packets come: the hook gets those that are here and then the end, and lets Engine encode from there on. The
// frames they belong to may already be with Engine, as placeholders: thrown away with the connection, they were silence at the seam.
func (l *aacLink) finish() {
	l.closeQ()
	go func() {
		<-l.sent
		l.giveUp()
	}()
}

// enqueue never blocks the response reader: past the limit the helper gives up instead.
func (l *aacLink) enqueue(m []byte) {
	if l.gone.Load() {
		return
	}
	if l.queued.Add(int64(len(m))) > aacQueueLimit {
		l.queued.Add(-int64(len(m)))
		l.giveUp()
		return
	}
	l.qMu.Lock()
	if l.qClosed {
		l.qMu.Unlock()
		l.queued.Add(-int64(len(m)))
		return
	}
	select {
	case l.q <- m:
		l.qMu.Unlock()
	default:
		l.qMu.Unlock()
		l.queued.Add(-int64(len(m)))
		l.giveUp()
	}
}

// message forwards one renderer message (an 'A' frame) unchanged.
func (l *aacLink) message(m []byte) {
	if l == nil || l.gone.Load() || len(m) < 16 {
		return
	}
	switch m[0] {
	case 'S':
		l.session = true
	case 'P':
		if len(m) < 24 || !l.session {
			l.giveUp()
			return
		}
		l.lastEnd.Store(int64(binary.LittleEndian.Uint64(m[8:])) + int64(binary.LittleEndian.Uint64(m[16:])))
	case 'E':
		l.ended.Store(true)
	default:
		l.giveUp()
		return
	}
	l.enqueue(append([]byte(nil), m...))
}

// windowMessages cuts Engine's float32 planes (what the pipeline holds) over [from, to) into 'W' messages,
// frame-major, as the hook compares them.
func windowMessages(planes [][]byte, from, to int) [][]byte {
	var out [][]byte
	for t := from; t < to; t += 2048 {
		n := min(2048, to-t)
		m := make([]byte, 16+n*len(planes)*4)
		m[0] = 'W'
		if t+n >= to {
			m[1] = 1
		}
		binary.LittleEndian.PutUint32(m[4:], uint32(n))
		binary.LittleEndian.PutUint64(m[8:], uint64(t))
		at := 16
		for j := 0; j < n; j++ {
			for c := range planes {
				copy(m[at:at+4], planes[c][(t+j)*4:(t+j)*4+4])
				at += 4
			}
		}
		out = append(out, m)
	}
	return out
}

// active reports whether at least two planes carry sound over [from, to) after the same
// 8-tap moving-average low-pass filter that tools/ui-mod/stems_encode.h se_check() applies
// over [from, to - aacLookahead) (mean power above -47 dBFS, +3 dB above se_check's -50 dBFS).
func active(planes [][]byte, from, to int) bool {
	end := to - aacLookahead
	if end-from <= 8 {
		end = to
	}
	if end-from <= 8 {
		busy := 0
		for c := range planes {
			var s float64
			for t := from; t < end; t++ {
				v := float64(math.Float32frombits(binary.LittleEndian.Uint32(planes[c][t*4:])))
				s += v * v
			}
			if s > 2e-5*float64(end-from) {
				busy++
			}
		}
		return busy >= 2
	}
	busy := 0
	thresh := 2e-5 * float64(end-from-8)
	for c := range planes {
		pl := planes[c]
		var acc, s float64
		for t := from; t < end; t++ {
			v := float64(math.Float32frombits(binary.LittleEndian.Uint32(pl[t*4:])))
			acc += v
			if t-from >= 8 {
				old := float64(math.Float32frombits(binary.LittleEndian.Uint32(pl[(t-8)*4:])))
				acc -= old
				s += acc * acc / 64
			}
		}
		if s > thresh {
			busy++
		}
	}
	return busy >= 2
}

// hold decides, with the pipeline locked, whether Engine's stems may go now. queued is how many frames the
// pipeline holds (from frame 0), final that the renderer has sent everything. It returns true once released.
func (l *aacLink) hold(planes [][]byte, queued, rate int, final bool) bool {
	if l == nil || l.released {
		return false
	}
	release := func() bool {
		l.released = true
		return true
	}
	// A renderer that encodes sends its session record before its first stems: stems without one (an older worker,
	// no PyAV) or an end record before the window is covered (its encoder stopped) mean no packets are coming, so
	// Engine encodes at once instead of waiting for them.
	if l.gone.Load() || len(planes) != 8 || rate <= 0 || !l.session && queued > 0 ||
		l.ended.Load() && (!l.window || l.lastEnd.Load() < l.winEnd-aacLookahead) {
		l.giveUp()
		return release()
	}
	if !l.window {
		for ; l.nextWin <= aacWindowMax-aacWindowLen; l.nextWin++ { // each candidate is looked at once
			from, to := l.nextWin*rate, (l.nextWin+aacWindowLen)*rate
			if to > queued {
				break
			}
			if active(planes, from, to) {
				for _, m := range windowMessages(planes, from, to) {
					l.enqueue(m)
				}
				l.window, l.winEnd, l.chosen = true, int64(to), time.Now()
				break
			}
		}
		if !l.window {
			if final || queued >= aacWindowMax*rate {
				l.giveUp() // nothing to check against: Engine encodes
				return release()
			}
			return false
		}
	}
	if l.lastEnd.Load() >= l.winEnd-aacLookahead {
		return release()
	}
	if final || time.Since(l.chosen) > aacWindowWait {
		l.giveUp()
		return release()
	}
	return false
}

// close stops the sender once the response is read: every message has been queued by then, all on the reader's
// goroutine. The connection itself stays open until this helper exits; the hook closes its end when Engine frees
// the encoder.
//
// close waits for the sender to write what is queued, for at most aacDrainWait. giveUp runs right after it (the
// defers in proxyWithEncode run close first), and the sender skips whatever is still queued once giveUp has run, so
// without the wait the tail (the last 'P' packets and the 'E' end record) was lost and the hook let Engine encode
// that part itself. A hook that stopped reading cannot hold the helper's exit: after the wait giveUp closes the
// connection and frees the sender.
func (l *aacLink) close() {
	if l == nil {
		return
	}
	l.closeQ()
	t := time.NewTimer(aacDrainWait)
	defer t.Stop()
	select {
	case <-l.sent:
	case <-t.C:
		l.giveUp()
	}
}

// result is the journal's word for who encodes: the hook's verdict when it gave one.
func (l *aacLink) result() string {
	if l == nil {
		return ""
	}
	if v, _ := l.verdict.Load().(string); v == "V" {
		if why, _ := l.leftWhy.Load().(string); why != "" {
			return ", encode=renderer, then engine (" + why + ")"
		}
		return ", encode=renderer"
	} else if len(v) > 1 {
		return ", encode=engine (" + v[1:] + ")"
	}
	if l.gone.Load() {
		return ", encode=engine (helper gave up)"
	}
	return ", encode=engine"
}
