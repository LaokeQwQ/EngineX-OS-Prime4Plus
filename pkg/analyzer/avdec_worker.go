package analyzer

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	avdecWorkerBufSize    = 256 * 1024
	avdecWorkerIdleTTL    = 30 * time.Second
	avdecWorkerMaxReqs    = 256
	avdecWorkerMaxFrame   = 16 << 20
	avdecWorkerMaxErrLen  = 65536
	avdecWorkerMagicReady = "EXW1\x01\x00\x00\x00"
)

var errWorkerUnsupported = errors.New("analyzer: enginex-avdec --worker unsupported")

type avdecBinaryID struct {
	path    string
	modTime int64
	size    int64
	sched   workerSchedKey
}

func isWorkerBinary(bin string) bool {
	f, err := os.Open(bin)
	if err != nil {
		return false
	}
	var magic [4]byte
	_, err = io.ReadFull(f, magic[:])
	_ = f.Close()
	if err != nil {
		return false
	}
	if string(magic[:]) == "\x7fELF" {
		return true
	}
	if runtime.GOOS == "darwin" {
		switch string(magic[:]) {
		case "\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe":
			return true
		}
	}
	return false
}

type avdecWorker struct {
	pool       *avdecWorkerPool
	id         avdecBinaryID
	cmd        *exec.Cmd
	stdin      *os.File
	stdout     *os.File
	stderr     *os.File
	stderrBuf  *cappedBuffer
	stderrDone chan struct{}
	wireBr     *bufio.Reader
	pcmBr      *bufio.Reader
	reqs       int
	dead       bool
	idleGen    uint64
	idleTimer  *time.Timer
	closeOnce  sync.Once
}

type avdecWorkerPool struct {
	mu          sync.Mutex
	idle        *avdecWorker
	gen         uint64
	idleTTL     time.Duration
	maxReqs     int
	unsupported map[avdecBinaryID]bool
}

var defaultAVDecWorkerPool = &avdecWorkerPool{
	idleTTL:     avdecWorkerIdleTTL,
	maxReqs:     avdecWorkerMaxReqs,
	unsupported: make(map[avdecBinaryID]bool),
}

func shutdownAVDecWorkerPool() {
	defaultAVDecWorkerPool.shutdown()
}

func (p *avdecWorkerPool) shutdown() {
	p.mu.Lock()
	w := p.idle
	p.idle = nil
	if w != nil {
		w.dead = true
		if w.idleTimer != nil {
			w.idleTimer.Stop()
			w.idleTimer = nil
		}
	}
	p.mu.Unlock()
	if w != nil {
		w.closeGraceful()
	}
}

func (p *avdecWorkerPool) isUnsupported(id avdecBinaryID) bool {
	p.mu.Lock()
	bad := p.unsupported[id]
	p.mu.Unlock()
	return bad
}

func (p *avdecWorkerPool) markUnsupported(id avdecBinaryID) {
	p.mu.Lock()
	p.unsupported[id] = true
	p.mu.Unlock()
}

func (p *avdecWorkerPool) acquire(id avdecBinaryID, control helperControl) (*avdecWorker, bool, error) {
	p.mu.Lock()
	if p.unsupported[id] {
		p.mu.Unlock()
		return nil, false, errWorkerUnsupported
	}
	if w := p.idle; w != nil && w.id == id && !w.dead {
		p.idle = nil
		if w.idleTimer != nil {
			w.idleTimer.Stop()
			w.idleTimer = nil
		}
		w.reqs++
		p.mu.Unlock()
		return w, true, nil
	}
	var stale *avdecWorker
	if p.idle != nil {
		stale = p.idle
		p.idle = nil
		stale.dead = true
		if stale.idleTimer != nil {
			stale.idleTimer.Stop()
			stale.idleTimer = nil
		}
	}
	p.mu.Unlock()
	if stale != nil {
		stale.closeGraceful()
	}
	w, err := p.spawn(id, control)
	if err != nil {
		return nil, false, err
	}
	w.reqs = 1
	return w, false, nil
}

func (p *avdecWorkerPool) release(w *avdecWorker) {
	if w == nil {
		return
	}
	p.mu.Lock()
	if w.dead || w.reqs >= p.maxReqs || p.idle != nil {
		if p.idle == w {
			p.idle = nil
		}
		w.dead = true
		if w.idleTimer != nil {
			w.idleTimer.Stop()
			w.idleTimer = nil
		}
		p.mu.Unlock()
		w.closeGraceful()
		return
	}
	p.gen++
	gen := p.gen
	w.idleGen = gen
	p.idle = w
	ttl := p.idleTTL
	w.idleTimer = time.AfterFunc(ttl, func() { p.expireIdle(w, gen) })
	p.mu.Unlock()
}

func (p *avdecWorkerPool) expireIdle(w *avdecWorker, gen uint64) {
	p.mu.Lock()
	if p.idle != w || w.idleGen != gen {
		p.mu.Unlock()
		return
	}
	p.idle = nil
	w.dead = true
	w.idleTimer = nil
	p.mu.Unlock()
	w.closeGraceful()
}

func (p *avdecWorkerPool) discard(w *avdecWorker) {
	if w == nil {
		return
	}
	p.mu.Lock()
	if p.idle == w {
		p.idle = nil
	}
	w.dead = true
	if w.idleTimer != nil {
		w.idleTimer.Stop()
		w.idleTimer = nil
	}
	p.mu.Unlock()
	w.killAndReap()
}

func (w *avdecWorker) closeGraceful() {
	w.closeOnce.Do(func() {
		_ = w.stdin.Close()
		timer := time.AfterFunc(500*time.Millisecond, func() {
			if w.cmd.Process != nil {
				_ = w.cmd.Process.Kill()
			}
		})
		<-w.stderrDone
		_ = w.cmd.Wait()
		timer.Stop()
		_ = w.stdout.Close()
		_ = w.stderr.Close()
	})
}

func (w *avdecWorker) killAndReap() {
	w.closeOnce.Do(func() {
		if w.cmd.Process != nil {
			_ = w.cmd.Process.Kill()
		}
		_ = w.stdin.Close()
		_ = w.stdout.Close()
		_ = w.stderr.Close()
		<-w.stderrDone
		_ = w.cmd.Wait()
	})
}

func (p *avdecWorkerPool) spawn(id avdecBinaryID, control helperControl) (_ *avdecWorker, err error) {
	if err := control.err(); err != nil {
		return nil, err
	}
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("analyzer: avdec worker stdin pipe: %w", err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return nil, fmt.Errorf("analyzer: avdec worker stdout pipe: %w", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, fmt.Errorf("analyzer: avdec worker stderr pipe: %w", err)
	}

	cmd := exec.Command(id.path, "--worker")
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		return nil, fmt.Errorf("analyzer: avdec worker start: %w", err)
	}
	_ = stdinR.Close()
	_ = stdoutW.Close()
	_ = stderrW.Close()

	w := &avdecWorker{
		pool:       p,
		id:         id,
		cmd:        cmd,
		stdin:      stdinW,
		stdout:     stdoutR,
		stderr:     stderrR,
		stderrBuf:  &cappedBuffer{max: 2048},
		stderrDone: make(chan struct{}),
		wireBr:     bufio.NewReaderSize(stdoutR, avdecWorkerBufSize),
		pcmBr:      bufio.NewReaderSize(emptyReader{}, avdecWorkerBufSize),
	}
	go func() {
		defer close(w.stderrDone)
		_, _ = io.Copy(w.stderrBuf, stderrR)
	}()

	var stopWatch func()
	var aborted atomic.Bool
	var abortOnce sync.Once
	abort := func() {
		aborted.Store(true)
		abortOnce.Do(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = stdinW.Close()
			_ = stdoutR.Close()
			_ = stderrR.Close()
		})
	}
	if ctx := control.ctx; ctx != nil && ctx.Done() != nil {
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { defer close(done); abort() })
		stopWatch = func() {
			if !stop() {
				<-done
			}
		}
	}

	var r io.Reader = stdoutR
	if control.legacy != nil {
		r = legacyPipeReader{stdoutR, control, abort}
	}
	var ready [8]byte
	handshakeErr := control.wait(func() error {
		_, err := io.ReadFull(r, ready[:])
		return err
	}, abort)
	_ = stdoutR.SetReadDeadline(time.Time{})
	if stopWatch != nil {
		stopWatch()
	}

	if cancelErr := control.err(); cancelErr != nil {
		w.killAndReap()
		return nil, cancelErr
	}
	if helperWasCanceled(handshakeErr) || aborted.Load() {
		w.killAndReap()
		if handshakeErr != nil {
			return nil, handshakeErr
		}
		return nil, context.Canceled
	}
	if handshakeErr != nil || string(ready[:]) != avdecWorkerMagicReady {
		w.killAndReap()
		p.markUnsupported(id)
		return nil, errWorkerUnsupported
	}
	return w, nil
}

type emptyReader struct{}

func (emptyReader) Read([]byte) (int, error) { return 0, io.EOF }

type avdecWorkerLease struct {
	w         *avdecWorker
	control   helperControl
	aborted   atomic.Bool
	abortOnce sync.Once
	stopWatch func()
	waited    bool
	waitErr   error
	reader    *avdecWorkerFrameReader
}

func (l *avdecWorkerLease) abort() {
	l.aborted.Store(true)
	l.abortOnce.Do(func() {
		if l.w.cmd.Process != nil {
			_ = l.w.cmd.Process.Kill()
		}
		_ = l.w.stdin.Close()
		_ = l.w.stdout.Close()
		_ = l.w.stderr.Close()
	})
}

func (l *avdecWorkerLease) installWatcher() {
	if ctx := l.control.ctx; ctx != nil && ctx.Done() != nil {
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { defer close(done); l.abort() })
		l.stopWatch = func() {
			if !stop() {
				<-done
			}
		}
	}
}

func (l *avdecWorkerLease) readControlled(readFn func(preTick bool) (int, error)) (int, error) {
	return runControlledRead(l.waited, l.waitErr, l.control, l.wait, readFn)
}

func (l *avdecWorkerLease) wait(abandon bool) error {
	if l.waited {
		return l.waitErr
	}
	l.waited = true
	if abandon {
		l.abort()
	}
	if l.stopWatch != nil {
		l.stopWatch()
	}
	_ = l.w.stdout.SetReadDeadline(time.Time{})

	cancelErr := l.control.err()
	var readErr, streamErr error
	var cleanEnd, emptyRem bool
	if l.reader != nil {
		readErr = l.reader.readErr
		streamErr = l.reader.streamErr
		cleanEnd = l.reader.cleanEnd
		emptyRem = l.reader.rem == 0
	}

	if !abandon && cancelErr == nil && !helperWasCanceled(readErr) && !l.aborted.Load() && cleanEnd && emptyRem && l.w.wireBr.Buffered() == 0 {
		if l.control.legacy != nil {
			if terr := l.control.legacy.Tick(); terr != nil {
				l.w.pool.discard(l.w)
				l.waitErr = &helperCanceled{terr}
				return l.waitErr
			}
		}
		l.w.pool.release(l.w)
		l.waitErr = streamErr
		return l.waitErr
	}

	l.w.pool.discard(l.w)
	if cancelErr != nil {
		l.waitErr = cancelErr
	} else if helperWasCanceled(readErr) {
		l.waitErr = readErr
	} else if streamErr != nil {
		l.waitErr = streamErr
	} else if !abandon && readErr != nil {
		if msg := l.w.stderrBuf.String(); msg != "" {
			l.waitErr = fmt.Errorf("analyzer: avdec failed: %w: %s", readErr, msg)
		} else {
			l.waitErr = fmt.Errorf("analyzer: avdec failed: %w", readErr)
		}
	}
	return l.waitErr
}

type avdecWorkerFrameReader struct {
	w         *avdecWorker
	lease     *avdecWorkerLease
	rem       uint32
	done      bool
	cleanEnd  bool
	readErr   error
	streamErr error
}

func (r *avdecWorkerFrameReader) Read(dst []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	for r.rem == 0 {
		var fh [5]byte
		if _, err := io.ReadFull(r.w.wireBr, fh[:]); err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			r.readErr = err
			r.done = true
			return 0, io.EOF
		}
		flen := binary.LittleEndian.Uint32(fh[1:5])
		switch fh[0] {
		case 'D':
			if flen > avdecWorkerMaxFrame {
				r.readErr = fmt.Errorf("worker frame too large: %d", flen)
				r.done = true
				return 0, io.EOF
			}
			if flen == 0 {
				continue
			}
			r.rem = flen
		case 'E':
			if flen != 0 {
				r.readErr = fmt.Errorf("worker EOF frame non-zero len: %d", flen)
				r.done = true
				return 0, io.EOF
			}
			r.cleanEnd = true
			r.done = true
			return 0, io.EOF
		case 'X':
			if flen > avdecWorkerMaxErrLen {
				r.readErr = fmt.Errorf("worker error frame too large: %d", flen)
				r.done = true
				return 0, io.EOF
			}
			msgBuf := make([]byte, flen)
			if flen > 0 {
				if _, err := io.ReadFull(r.w.wireBr, msgBuf); err != nil {
					if errors.Is(err, io.EOF) {
						err = io.ErrUnexpectedEOF
					}
					r.readErr = err
					r.done = true
					return 0, io.EOF
				}
			}
			msg := strings.TrimSpace(string(msgBuf))
			if msg == "" {
				r.streamErr = errors.New("analyzer: avdec failed")
			} else {
				r.streamErr = fmt.Errorf("analyzer: avdec failed: %s", msg)
			}
			r.cleanEnd = true
			r.done = true
			return 0, io.EOF
		default:
			r.readErr = fmt.Errorf("worker unexpected frame %q", fh[0])
			r.done = true
			return 0, io.EOF
		}
	}

	take := len(dst)
	if uint32(take) > r.rem {
		take = int(r.rem)
	}
	n, err := r.w.wireBr.Read(dst[:take])
	r.rem -= uint32(n)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		r.readErr = err
		r.done = true
		return n, io.EOF
	}
	return n, nil
}

func openAVDecWorker(bin string, requireEXA3 bool, path string, targetSR int, ticker Ticker) (*avdecWorkerLease, *bufio.Reader, StreamMeta, error) {
	if os.Getenv("ENGINEX_AVDEC_NO_WORKER") != "" || !isWorkerBinary(bin) {
		return nil, nil, StreamMeta{}, errWorkerUnsupported
	}
	st, err := os.Stat(bin)
	if err != nil {
		return nil, nil, StreamMeta{}, err
	}
	id := avdecBinaryID{
		path:    bin,
		modTime: st.ModTime().UnixNano(),
		size:    st.Size(),
		sched:   currentWorkerSchedKey(),
	}
	if len(path) == 0 || len(path) > 4096 || strings.IndexByte(path, 0) >= 0 {
		return nil, nil, StreamMeta{}, fmt.Errorf("analyzer: avdec invalid path len=%d", len(path))
	}
	if targetSR < 0 || targetSR > 384000 || (targetSR != 0 && targetSR < 8000) {
		return nil, nil, StreamMeta{}, fmt.Errorf("analyzer: avdec invalid target_sr %d", targetSR)
	}

	req := make([]byte, 16+len(path))
	copy(req[:4], "REQ1")
	if requireEXA3 {
		binary.LittleEndian.PutUint32(req[4:8], 1)
	}
	binary.LittleEndian.PutUint32(req[8:12], uint32(targetSR))
	binary.LittleEndian.PutUint32(req[12:16], uint32(len(path)))
	copy(req[16:], path)

	control := controlFor(ticker)
	for attempt := 0; attempt < 2; attempt++ {
		if err := control.err(); err != nil {
			return nil, nil, StreamMeta{}, err
		}
		w, fromPool, err := defaultAVDecWorkerPool.acquire(id, control)
		if err != nil {
			return nil, nil, StreamMeta{}, err
		}
		lease, pcmBr, meta, retry, err := openWorkerRequest(w, control, req, path, requireEXA3, fromPool)
		if retry {
			continue
		}
		if err != nil {
			return nil, nil, StreamMeta{}, err
		}
		return lease, pcmBr, meta, nil
	}
	return nil, nil, StreamMeta{}, errors.New("analyzer: avdec worker failed after retry")
}

func openWorkerRequest(w *avdecWorker, control helperControl, req []byte, path string, requireEXA3, fromPool bool) (_ *avdecWorkerLease, _ *bufio.Reader, _ StreamMeta, retry bool, err error) {
	lease := &avdecWorkerLease{w: w, control: control}
	lease.installWatcher()
	if err := control.err(); err != nil {
		if lease.stopWatch != nil {
			lease.stopWatch()
		}
		w.pool.discard(w)
		return nil, nil, StreamMeta{}, false, err
	}

	var pipeSrc io.Reader = w.stdout
	if control.legacy != nil {
		pipeSrc = legacyPipeReader{w.stdout, control, lease.abort}
	}
	w.wireBr.Reset(pipeSrc)

	writeErr := control.wait(func() error {
		_, err := w.stdin.Write(req)
		return err
	}, lease.abort)
	if writeErr != nil {
		if lease.stopWatch != nil {
			lease.stopWatch()
		}
		_ = w.stdout.SetReadDeadline(time.Time{})
		w.pool.discard(w)
		if cancelErr := control.err(); cancelErr != nil {
			return nil, nil, StreamMeta{}, false, cancelErr
		}
		if helperWasCanceled(writeErr) || lease.aborted.Load() {
			return nil, nil, StreamMeta{}, false, writeErr
		}
		if fromPool {
			return nil, nil, StreamMeta{}, true, nil
		}
		return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec worker write request: %w", writeErr)
	}

	var fh [5]byte
	_, err = io.ReadFull(w.wireBr, fh[:])
	if err != nil {
		_ = w.stdout.SetReadDeadline(time.Time{})
		if lease.stopWatch != nil {
			lease.stopWatch()
		}
		w.pool.discard(w)
		if cancelErr := control.err(); cancelErr != nil {
			return nil, nil, StreamMeta{}, false, cancelErr
		}
		if helperWasCanceled(err) || lease.aborted.Load() {
			return nil, nil, StreamMeta{}, false, err
		}
		if fromPool && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			return nil, nil, StreamMeta{}, true, nil
		}
		if msg := w.stderrBuf.String(); msg != "" {
			return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec read header: %w: %s", err, msg)
		}
		return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec read header: %w", err)
	}

	flen := binary.LittleEndian.Uint32(fh[1:5])
	switch fh[0] {
	case 'X':
		if flen > avdecWorkerMaxErrLen {
			_ = w.stdout.SetReadDeadline(time.Time{})
			if lease.stopWatch != nil {
				lease.stopWatch()
			}
			w.pool.discard(w)
			return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec worker error frame too large: %d", flen)
		}
		msgBuf := make([]byte, flen)
		if flen > 0 {
			if _, rerr := io.ReadFull(w.wireBr, msgBuf); rerr != nil {
				_ = w.stdout.SetReadDeadline(time.Time{})
				if lease.stopWatch != nil {
					lease.stopWatch()
				}
				w.pool.discard(w)
				if cancelErr := control.err(); cancelErr != nil {
					return nil, nil, StreamMeta{}, false, cancelErr
				}
				return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec read error payload: %w", rerr)
			}
		}
		_ = w.stdout.SetReadDeadline(time.Time{})
		if lease.stopWatch != nil {
			lease.stopWatch()
		}
		if cancelErr := control.err(); cancelErr != nil {
			w.pool.discard(w)
			return nil, nil, StreamMeta{}, false, cancelErr
		}
		if lease.aborted.Load() {
			w.pool.discard(w)
			return nil, nil, StreamMeta{}, false, context.Canceled
		}
		if w.wireBr.Buffered() == 0 {
			w.pool.release(w)
		} else {
			w.pool.discard(w)
		}
		msg := strings.TrimSpace(string(msgBuf))
		if msg == "" {
			return nil, nil, StreamMeta{}, false, errors.New("analyzer: avdec failed")
		}
		return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec failed: %s", msg)

	case 'H':
		if flen != 40 {
			_ = w.stdout.SetReadDeadline(time.Time{})
			if lease.stopWatch != nil {
				lease.stopWatch()
			}
			w.pool.discard(w)
			return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec invalid worker header len=%d", flen)
		}
		var hdr32 [32]byte
		var ext [8]byte
		if _, rerr := io.ReadFull(w.wireBr, hdr32[:]); rerr != nil {
			_ = w.stdout.SetReadDeadline(time.Time{})
			if lease.stopWatch != nil {
				lease.stopWatch()
			}
			w.pool.discard(w)
			if cancelErr := control.err(); cancelErr != nil {
				return nil, nil, StreamMeta{}, false, cancelErr
			}
			if helperWasCanceled(rerr) || lease.aborted.Load() {
				return nil, nil, StreamMeta{}, false, rerr
			}
			return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec read header: %w", rerr)
		}
		if _, rerr := io.ReadFull(w.wireBr, ext[:]); rerr != nil {
			_ = w.stdout.SetReadDeadline(time.Time{})
			if lease.stopWatch != nil {
				lease.stopWatch()
			}
			w.pool.discard(w)
			if cancelErr := control.err(); cancelErr != nil {
				return nil, nil, StreamMeta{}, false, cancelErr
			}
			if helperWasCanceled(rerr) || lease.aborted.Load() {
				return nil, nil, StreamMeta{}, false, rerr
			}
			return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec read header duration: %w", rerr)
		}
		meta, perr := parseFramedHeader(hdr32, ext, true, path, requireEXA3)
		if perr != nil {
			_ = w.stdout.SetReadDeadline(time.Time{})
			if lease.stopWatch != nil {
				lease.stopWatch()
			}
			w.pool.discard(w)
			return nil, nil, StreamMeta{}, false, perr
		}
		if cancelErr := control.err(); cancelErr != nil {
			_ = w.stdout.SetReadDeadline(time.Time{})
			if lease.stopWatch != nil {
				lease.stopWatch()
			}
			w.pool.discard(w)
			return nil, nil, StreamMeta{}, false, cancelErr
		}
		if control.legacy != nil {
			var cerr error
			if probe, hasProbe := control.legacy.(interface{ DeadlineError() error }); hasProbe {
				cerr = probe.DeadlineError()
			} else {
				cerr = control.legacy.Tick()
			}
			if cerr != nil {
				_ = w.stdout.SetReadDeadline(time.Time{})
				if lease.stopWatch != nil {
					lease.stopWatch()
				}
				w.pool.discard(w)
				return nil, nil, StreamMeta{}, false, &helperCanceled{cerr}
			}
		}
		fr := &avdecWorkerFrameReader{w: w, lease: lease}
		lease.reader = fr
		w.pcmBr.Reset(fr)
		return lease, w.pcmBr, meta, false, nil

	default:
		_ = w.stdout.SetReadDeadline(time.Time{})
		if lease.stopWatch != nil {
			lease.stopWatch()
		}
		w.pool.discard(w)
		return nil, nil, StreamMeta{}, false, fmt.Errorf("analyzer: avdec unexpected worker frame %q", fh[0])
	}
}
