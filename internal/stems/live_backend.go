package stems

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"time"
)

const (
	liveProtocol       = 1
	liveRequestHeader  = 56
	liveResponseHeader = 40
	liveMaxPayload     = 32 << 20
)

// LiveSegmentRequest describes one EXLS v1 window. StartFrame names the
// first core frame; PCM is interleaved, including the two clipped pads.
type LiveSegmentRequest struct {
	Generation                    uint64
	StartFrame, TotalFrames       int64
	SampleRate                    uint32
	Channels                      uint16
	PadLeft, PadRight, CoreFrames uint32
	PCM                           []int16
}

// LiveSegmentResponse contains core-only, stem-major interleaved planes
// (vocals, bass, drums, and, for the official backend, melody).
type LiveSegmentResponse struct {
	Generation             uint64
	StartFrame             int64
	CoreFrames, SampleRate uint32
	Channels               uint16
	PackedStems            uint8
	PCM                    []int16
}

var (
	errLiveHeader   = errors.New("invalid live segment header")
	errLiveLength   = errors.New("invalid live segment length")
	errLiveTooLarge = errors.New("live segment too large")
	errLiveStatus   = errors.New("live segment separation failed")
)

// Bound every allocation before converting to int, including on armhf.
// Subtract from total rather than adding to an untrusted signed offset.
func (q LiveSegmentRequest) payloadSize() (int, error) {
	if q.SampleRate < 8000 || q.SampleRate > 192000 || (q.Channels != 1 && q.Channels != 2) ||
		q.CoreFrames == 0 || q.StartFrame < int64(q.PadLeft) || q.TotalFrames <= q.StartFrame ||
		int64(q.CoreFrames)+int64(q.PadRight) > q.TotalFrames-q.StartFrame {
		return 0, errLiveHeader
	}
	frames := uint64(q.PadLeft) + uint64(q.CoreFrames) + uint64(q.PadRight)
	n := frames * uint64(q.Channels) * 2
	if frames > 60*uint64(q.SampleRate) || n > liveMaxPayload || q.resultBytes(3) > liveMaxPayload {
		return 0, errLiveTooLarge
	}
	return int(n), nil
}

func (q LiveSegmentRequest) resultBytes(stems uint8) uint64 {
	return uint64(q.CoreFrames) * uint64(q.Channels) * 2 * uint64(stems)
}

// EncodeLiveSegmentRequest validates the complete window before serializing.
func EncodeLiveSegmentRequest(q LiveSegmentRequest) ([]byte, error) {
	n, err := q.payloadSize()
	if err != nil {
		return nil, err
	}
	if len(q.PCM) != n/2 {
		return nil, errLiveLength
	}
	buf := make([]byte, liveRequestHeader+n)
	le := binary.LittleEndian
	copy(buf, "EXLS")
	le.PutUint16(buf[4:], liveProtocol)
	le.PutUint64(buf[8:], q.Generation)
	le.PutUint64(buf[16:], uint64(q.StartFrame))
	le.PutUint64(buf[24:], uint64(q.TotalFrames))
	le.PutUint32(buf[32:], q.SampleRate)
	le.PutUint16(buf[36:], q.Channels)
	le.PutUint32(buf[40:], q.PadLeft)
	le.PutUint32(buf[44:], q.PadRight)
	le.PutUint32(buf[48:], q.CoreFrames)
	for i, sample := range q.PCM {
		le.PutUint16(buf[liveRequestHeader+i*2:], uint16(sample))
	}
	return buf, nil
}

func parseLiveRequest(h []byte) (LiveSegmentRequest, int, error) {
	le := binary.LittleEndian
	if len(h) != liveRequestHeader || string(h[:4]) != "EXLS" || le.Uint16(h[4:]) != liveProtocol ||
		le.Uint16(h[6:]) != 0 || le.Uint16(h[38:]) != 0 || le.Uint32(h[52:]) != 0 {
		return LiveSegmentRequest{}, 0, errLiveHeader
	}
	q := LiveSegmentRequest{
		Generation: le.Uint64(h[8:]), StartFrame: int64(le.Uint64(h[16:])), TotalFrames: int64(le.Uint64(h[24:])),
		SampleRate: le.Uint32(h[32:]), Channels: le.Uint16(h[36:]),
		PadLeft: le.Uint32(h[40:]), PadRight: le.Uint32(h[44:]), CoreFrames: le.Uint32(h[48:]),
	}
	n, err := q.payloadSize()
	return q, n, err
}

// An EXLR error frame with a valid echo has no payload. Anything else
// unexpected invalidates the pipe: never consume it as a later generation.
func parseLiveResponse(h []byte, q LiveSegmentRequest) (int, error) {
	le := binary.LittleEndian
	if len(h) != liveResponseHeader || string(h[:4]) != "EXLR" || le.Uint16(h[4:]) != liveProtocol ||
		le.Uint64(h[8:]) != q.Generation || int64(le.Uint64(h[16:])) != q.StartFrame ||
		le.Uint32(h[24:]) != q.CoreFrames || le.Uint32(h[28:]) != q.SampleRate || le.Uint16(h[32:]) != q.Channels ||
		(h[34] != 3 && h[34] != 4) || h[35] != 0 {
		return 0, errLiveHeader
	}
	n := le.Uint32(h[36:])
	if le.Uint16(h[6:]) != 0 {
		if n != 0 {
			return 0, errLiveLength
		}
		return 0, errLiveStatus
	}
	if n > liveMaxPayload || uint64(n) != q.resultBytes(h[34]) {
		return 0, errLiveLength
	}
	return int(n), nil
}

// DecodeLiveSegmentResponse checks all echoed fields against this request
// before making any samples available to the deck.
func DecodeLiveSegmentResponse(buf []byte, q LiveSegmentRequest) (LiveSegmentResponse, error) {
	var r LiveSegmentResponse
	if _, err := q.payloadSize(); err != nil {
		return r, err
	}
	if len(buf) < liveResponseHeader {
		return r, errLiveLength
	}
	n, err := parseLiveResponse(buf[:liveResponseHeader], q)
	if err != nil {
		return r, err
	}
	if len(buf) != liveResponseHeader+n {
		return r, errLiveLength
	}
	r = LiveSegmentResponse{Generation: q.Generation, StartFrame: q.StartFrame, CoreFrames: q.CoreFrames,
		SampleRate: q.SampleRate, Channels: q.Channels, PackedStems: buf[34], PCM: make([]int16, n/2)}
	for i := range r.PCM {
		r.PCM[i] = int16(binary.LittleEndian.Uint16(buf[liveResponseHeader+i*2:]))
	}
	return r, nil
}

// Four admitted bodies bound memory even when a client sends chunked PCM
// faster than the model can run. The separate one-token gate covers every
// interaction with the process, including idle retirement and Close. Unlike
// a mutex wait, a caller can withdraw from this queue on context cancellation.
type liveSegmentManager struct {
	ctx            context.Context
	cancel         context.CancelFunc
	admitted, gate chan struct{}
	idleTimeout    time.Duration
	timer          *time.Timer
	worker         *liveWorker
}

func (b *Backend) liveManager() *liveSegmentManager {
	b.liveMu.Lock()
	defer b.liveMu.Unlock()
	if b.live == nil {
		ctx, cancel := context.WithCancel(context.Background())
		b.live = &liveSegmentManager{ctx: ctx, cancel: cancel, admitted: make(chan struct{}, 4),
			gate: make(chan struct{}, 1), idleTimeout: 2 * time.Minute}
	}
	return b.live
}

// Close cancels queued and in-flight live jobs, then reaps the model process.
// Existing whole-track renders retain their own request-scoped lifetimes.
func (b *Backend) Close() error {
	if b.songs != nil {
		b.songs.close()
	}
	m := b.liveManager()
	m.cancel()
	m.gate <- struct{}{}
	m.retire()
	<-m.gate
	return nil
}

func (m *liveSegmentManager) retire() {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	if m.worker != nil {
		m.worker.stop(false)
		m.worker = nil
	}
}

func (m *liveSegmentManager) armIdle() {
	if m.timer != nil {
		m.timer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(m.idleTimeout, func() {
		m.gate <- struct{}{}
		if m.timer == timer {
			m.retire()
		}
		<-m.gate
	})
	m.timer = timer
}

func (b *Backend) serveLiveSegment(w http.ResponseWriter, r *http.Request) {
	if b.Name == "" || b.Name == "hpss" {
		http.Error(w, "realtime stems requires neural or official backend", http.StatusNotImplemented)
		return
	}
	m := b.liveManager()
	if m.ctx.Err() != nil {
		http.Error(w, "renderer closed", http.StatusServiceUnavailable)
		return
	}
	select {
	case m.admitted <- struct{}{}:
		defer func() { <-m.admitted }()
	default:
		http.Error(w, "renderer busy", http.StatusServiceUnavailable)
		return
	}
	ctrl := http.NewResponseController(w)
	_ = ctrl.SetReadDeadline(time.Now().Add(30 * time.Second))
	q, body, err := readLiveBody(r, b.Name)
	_ = ctrl.SetReadDeadline(time.Time{})
	if r.Context().Err() != nil {
		http.Error(w, "segment canceled", http.StatusRequestTimeout)
		return
	}
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errLiveTooLarge) {
			code = http.StatusRequestEntityTooLarge
		}
		http.Error(w, err.Error(), code)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	reply := m.dispatch(ctx, b, w, q, body)
	if reply != nil {
		_ = ctrl.SetWriteDeadline(time.Now().Add(responseWriteIdle))
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(reply)
	}
}

// Read exactly one frame. Check size before allocation and require EOF even
// on chunked input, so no trailing data can spill into a subsequent request.
func readLiveBody(r *http.Request, name string) (LiveSegmentRequest, []byte, error) {
	var h [liveRequestHeader]byte
	if r.ContentLength > liveRequestHeader+liveMaxPayload {
		return LiveSegmentRequest{}, nil, errLiveTooLarge
	}
	if _, err := io.ReadFull(r.Body, h[:]); err != nil {
		return LiveSegmentRequest{}, nil, errLiveHeader
	}
	q, n, err := parseLiveRequest(h[:])
	if err != nil {
		return q, nil, err
	}
	if (name == OfficialEngine || name == "official") && q.resultBytes(4) > liveMaxPayload {
		return q, nil, errLiveTooLarge
	}
	if r.ContentLength >= 0 && r.ContentLength != int64(len(h)+n) {
		return q, nil, errLiveLength
	}
	buf := make([]byte, len(h)+n)
	copy(buf, h[:])
	if _, err := io.ReadFull(r.Body, buf[len(h):]); err != nil {
		return q, nil, errLiveLength
	}
	if _, err := io.ReadFull(r.Body, h[:1]); err != io.EOF {
		return q, nil, errLiveLength
	}
	return q, buf, nil
}

// Share the existing render slot with
// /v1/engine, but never run two live segments even with -sessions > 1.
func (m *liveSegmentManager) dispatch(ctx context.Context, b *Backend, w http.ResponseWriter, q LiveSegmentRequest, body []byte) []byte {
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
	case <-ctx.Done():
		http.Error(w, "segment canceled", http.StatusRequestTimeout)
		return nil
	}
	if ctx.Err() != nil || m.ctx.Err() != nil {
		http.Error(w, "segment canceled", http.StatusRequestTimeout)
		return nil
	}
	if b.Slot != nil {
		release, ok := b.takeSlot(ctx)
		if !ok {
			http.Error(w, "renderer busy", http.StatusServiceUnavailable)
			return nil
		}
		defer release()
	}
	if !b.renderMemoryOK(w, ModelStandard) { // live segments always use the standard model (#507)
		return nil
	}
	defer b.working()()
	reply, err := m.exchange(ctx, b, q, body)
	if ctx.Err() != nil || m.ctx.Err() != nil {
		http.Error(w, "segment canceled", http.StatusRequestTimeout)
		return nil
	}
	if err != nil {
		http.Error(w, "segment worker unavailable", http.StatusBadGateway)
		return nil
	}
	return reply
}

type liveWorker struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *os.File
	done chan struct{}
}

// Use a separate stdout pipe: the waiter must reap even an idle crash,
// without closing a reader that may still have a valid final reply in it.
func startLiveWorker(b *Backend) (*liveWorker, error) {
	if len(b.Worker) == 0 {
		return nil, errors.New("missing live worker")
	}
	args := append([]string(nil), b.Worker[1:]...)
	cmd := exec.Command(b.Worker[0], append(args, "--segment-server")...)
	cmd.Stderr = b.Log
	cmd.WaitDelay = time.Second
	out, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer writer.Close()
	cmd.Stdout = writer
	in, err := cmd.StdinPipe()
	if err != nil {
		out.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	p := &liveWorker{cmd: cmd, in: in, out: out, done: make(chan struct{})}
	go func() { cmd.Wait(); close(p.done) }()
	return p, nil
}

func (p *liveWorker) stop(interrupt bool) {
	// EOF is graceful for an idle server. During inference let the Python
	// wrapper interrupt its native child, with a bounded hard-stop fallback.
	if interrupt {
		if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
			p.cmd.Process.Kill()
		}
	}
	p.in.Close()
	p.out.Close()
	select {
	case <-p.done:
	case <-time.After(time.Second):
		p.cmd.Process.Kill()
		<-p.done
	}
}

func (p *liveWorker) transact(q LiveSegmentRequest, body []byte) ([]byte, error) {
	if _, err := p.in.Write(body); err != nil {
		return nil, err
	}
	var h [liveResponseHeader]byte
	if _, err := io.ReadFull(p.out, h[:]); err != nil {
		return nil, err
	}
	n, err := parseLiveResponse(h[:], q)
	if errors.Is(err, errLiveStatus) {
		return h[:], nil // Valid EXLR failure; keep the model warm.
	}
	if err != nil {
		return nil, err
	}
	reply := make([]byte, len(h)+n)
	copy(reply, h[:])
	if _, err := io.ReadFull(p.out, reply[len(h):]); err != nil {
		return nil, err
	}
	return reply, nil
}

func (m *liveSegmentManager) exchange(ctx context.Context, b *Backend, q LiveSegmentRequest, body []byte) ([]byte, error) {
	if m.worker != nil {
		select {
		case <-m.worker.done:
			m.retire()
		default:
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if m.worker == nil {
		p, err := startLiveWorker(b)
		if err != nil {
			return nil, err
		}
		m.worker = p
	}
	p := m.worker
	var reply []byte
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		if ctx.Err() == nil && m.ctx.Err() == nil {
			reply, err = p.transact(q, body)
		}
	}()
	select {
	case <-ctx.Done():
		p.stop(true)
		m.worker = nil
		<-done // Do not release the gate while the old pipe is being used.
		return nil, ctx.Err()
	case <-done:
		if err != nil {
			p.stop(true)
			m.worker = nil
			return nil, err
		}
		m.armIdle()
		return reply, nil
	}
}
