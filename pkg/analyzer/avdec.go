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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FindAVDecBinary locates the enginex-avdec (or compatible bgx-avdec) helper binary.
// Returns "" if no helper is installed on this host.
func FindAVDecBinary() string {
	for _, envName := range []string{"ENGINEX_AVDEC", "BGX_AVDEC"} {
		if env := os.Getenv(envName); env != "" {
			if st, err := os.Stat(env); err == nil && !st.IsDir() {
				return env
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, name := range []string{"enginex-avdec", "bgx-avdec"} {
			cand := filepath.Join(dir, name)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	for _, cand := range []string{
		"/usr/local/lib/enginex/enginex-avdec",
		"/data/enginex/bin/enginex-avdec",
		"/usr/local/bin/enginex-avdec",
		"/usr/local/bin/bgx-avdec",
		"/data/enginex/bin/bgx-avdec",
	} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	for _, name := range []string{"enginex-avdec", "bgx-avdec"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// RawF32Stream reads little-endian float32 mono PCM from an io.Reader.
type RawF32Stream struct {
	meta   StreamMeta
	r      *bufio.Reader
	closer io.Closer
	ticker Ticker
	rawBuf []byte
}

func newRawF32Stream(r io.Reader, meta StreamMeta, closer io.Closer, ticker Ticker) *RawF32Stream {
	return &RawF32Stream{
		meta:   meta,
		r:      bufio.NewReaderSize(r, avdecWorkerBufSize),
		closer: closer,
		ticker: ticker,
	}
}

func (s *RawF32Stream) Meta() StreamMeta { return s.meta }
func (s *RawF32Stream) SampleRate() int  { return s.meta.SampleRate }

func (s *RawF32Stream) ReadMono(dst []float32) (int, error) {
	if s.ticker != nil {
		if err := s.ticker.Tick(); err != nil {
			return 0, err
		}
	}
	return s.readPCM(dst)
}

func (s *RawF32Stream) readPCM(dst []float32) (int, error) {
	return readF32Frames(s.r, &s.rawBuf, dst, nil, 1)
}

func readF32Frames(r *bufio.Reader, rawBuf *[]byte, left, right []float32, ch int) (int, error) {
	maxFrames := len(left)
	if ch == 2 && len(right) < maxFrames {
		maxFrames = len(right)
	}
	if maxFrames <= 0 {
		return 0, nil
	}
	frameBytes := ch * 4
	need := maxFrames * frameBytes
	if cap(*rawBuf) < need {
		*rawBuf = make([]byte, need)
	}
	raw := (*rawBuf)[:need]
	nRead, err := io.ReadFull(r, raw)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return 0, err
	}
	frames := nRead / frameBytes
	if ch == 1 {
		scrubF32MonoFast(raw, left, frames)
	} else {
		scrubF32StereoFast(raw, left, right, frames)
	}
	if frames == 0 {
		return 0, io.EOF
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return frames, io.EOF
	}
	return frames, nil
}

func (s *RawF32Stream) Close() error {
	if s.closer != nil {
		err := s.closer.Close()
		s.closer = nil
		return err
	}
	return nil
}

type cappedBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	if rem := c.max - len(c.buf); rem > 0 {
		if len(p) > rem {
			c.buf = append(c.buf, p[:rem]...)
		} else {
			c.buf = append(c.buf, p...)
		}
	}
	c.mu.Unlock()
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	s := strings.TrimSpace(string(c.buf))
	c.mu.Unlock()
	return s
}

// AVDecStream streams decoded mono float32 PCM from an external helper subprocess
// (enginex-avdec or ffmpeg). On EOF, ReadMono reaps the subprocess and surfaces any
// non-zero exit status (with captured stderr) so callers never accept truncated PCM.
// Close terminates and reaps the child safely and is idempotent.
// Pacing tickers should expose Context() context.Context or a nonblocking
// DeadlineError() error so a full read can check expiry without pacing again.
type AVDecStream struct {
	*RawF32Stream
	proc  *helperProcess
	lease *avdecWorkerLease
}

const helperPollInterval = 250 * time.Millisecond

// Most callers pass a resourceguard.Throttle. Never call its Tick to observe
// cancellation: it sleeps and updates worker-owned accounting. Older Tick-only
// callers cannot expose a Done channel; only the worker may poll those.
type helperControl struct {
	ctx    context.Context
	legacy Ticker
	// next is the one next-poll time of a Tick-only caller, shared by every read and wait of the helper. Each
	// read used to start its own 250 ms timeout, so a helper that kept writing a little more often than that was
	// never polled and the caller's deadline slipped by seconds (#11). Only the calling worker touches it.
	next *time.Time
}

func controlFor(t Ticker) helperControl {
	if p, ok := t.(interface{ Context() context.Context }); ok {
		if ctx := p.Context(); ctx != nil {
			return helperControl{ctx: ctx}
		}
	}
	if t == nil {
		return helperControl{}
	}
	next := time.Now().Add(helperPollInterval)
	return helperControl{legacy: t, next: &next}
}

// pollDue asks a Tick-only caller once its next-poll time has come, and moves that time one interval on. It runs
// on the calling worker only. A nil or context-aware control never polls here.
func (c helperControl) pollDue() error {
	if c.legacy == nil || c.next == nil {
		return nil
	}
	now := time.Now()
	if now.Before(*c.next) {
		return nil
	}
	*c.next = now.Add(helperPollInterval)
	return c.legacy.Tick()
}

func (c helperControl) err() error {
	if c.ctx != nil {
		return c.ctx.Err()
	}
	return nil
}

// For Tick-only callers, do the blocking I/O off-thread, but leave every Tick
// on the calling worker. No channel, timer or goroutine per read for nil or
// context-aware tickers. Always join op before its buffer can be reused.
func (c helperControl) wait(op func() error, abort func()) error {
	if c.legacy == nil {
		return op()
	}
	done := make(chan error, 1)
	go func() { done <- op() }()
	t := time.NewTimer(c.untilPoll())
	defer t.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-t.C:
			if err := c.pollDue(); err != nil {
				abort()
				<-done
				return &helperCanceled{err}
			}
			t.Reset(c.untilPoll())
		}
	}
}

func (c helperControl) untilPoll() time.Duration {
	if c.next == nil {
		return helperPollInterval
	}
	return max(0, time.Until(*c.next))
}

type helperCanceled struct{ error }

func (e *helperCanceled) Unwrap() error { return e.error }

type legacyPipeReader struct {
	r       io.Reader
	control helperControl
	abort   func()
}

func (r legacyPipeReader) Read(buf []byte) (n int, err error) {
	if err := r.poll(); err != nil {
		return 0, err
	}
	// An os/exec stdout pipe is pollable on Linux. Keep the fast path
	// synchronous even for legacy tickers; fall back on other pipe types.
	// The read deadline is the caller's next-poll time, kept across reads, so
	// a helper that keeps making progress cannot postpone the poll (#11).
	if f, ok := r.r.(*os.File); ok {
		for f.SetReadDeadline(r.control.nextPoll()) == nil {
			n, err = f.Read(buf)
			if !errors.Is(err, os.ErrDeadlineExceeded) || n != 0 {
				// Also after a successful read: the poll may be due.
				if perr := r.poll(); perr != nil {
					return 0, perr
				}
				return n, err
			}
			if err := r.poll(); err != nil {
				return 0, err
			}
		}
	}
	err = r.control.wait(func() error {
		var readErr error
		n, readErr = r.r.Read(buf)
		return readErr
	}, r.abort)
	if err == nil || !helperWasCanceled(err) {
		if perr := r.poll(); perr != nil {
			return 0, perr
		}
	}
	return n, err
}

func (r legacyPipeReader) poll() error {
	if err := r.control.pollDue(); err != nil {
		r.abort()
		return &helperCanceled{err}
	}
	return nil
}

func (c helperControl) nextPoll() time.Time {
	if c.next == nil {
		return time.Now().Add(helperPollInterval)
	}
	return *c.next
}

// helperProcess owns one child from Start through Wait, including both pipe
// readers. A pipe EOF is not process exit. In particular a descendant holding
// stderr must not keep the parent's cleanup waiting past cancellation.
type helperProcess struct {
	cmd        *exec.Cmd
	name       string
	stderr     *cappedBuffer
	stderrDone chan struct{}
	control    helperControl
	abort      func()
	stopWatch  func()
	waited     bool
	waitErr    error
}

func startHelper(name string, cmd *exec.Cmd, control helperControl) (*helperProcess, io.Reader, error) {
	if err := control.err(); err != nil {
		return nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("analyzer: %s pipe: %w", name, err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdout.Close()
		return nil, nil, fmt.Errorf("analyzer: %s stderr: %w", name, err)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("analyzer: %s start: %w", name, err)
	}
	p := &helperProcess{cmd: cmd, name: name, stderr: &cappedBuffer{max: 2048}, stderrDone: make(chan struct{}), control: control}
	p.abort = func() { _ = cmd.Process.Kill(); _ = stdout.Close(); _ = stderr.Close() }
	go func() {
		defer close(p.stderrDone)
		_, _ = io.Copy(p.stderr, stderr)
	}()
	if ctx := control.ctx; ctx != nil && ctx.Done() != nil {
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { defer close(done); p.abort() })
		p.stopWatch = func() {
			if !stop() {
				<-done
			}
		}
	}
	if control.legacy != nil {
		return p, legacyPipeReader{stdout, control, p.abort}, nil
	}
	return p, stdout, nil
}

func (p *helperProcess) wait(abandon bool) error {
	if p.waited {
		return p.waitErr
	}
	if abandon {
		p.abort()
	}
	err := p.control.wait(func() error {
		// Wait closes Cmd's pipes. Drain diagnostics before calling it.
		<-p.stderrDone
		return p.cmd.Wait()
	}, p.abort)
	if p.stopWatch != nil {
		p.stopWatch()
	}
	p.waited = true
	if cancelErr := p.control.err(); cancelErr != nil {
		p.waitErr = cancelErr
	} else if helperWasCanceled(err) {
		p.waitErr = err
	} else if !abandon && err != nil {
		if msg := p.stderr.String(); msg != "" {
			p.waitErr = fmt.Errorf("analyzer: %s failed: %w: %s", p.name, err, msg)
		} else {
			p.waitErr = fmt.Errorf("analyzer: %s failed: %w", p.name, err)
		}
	} else if !abandon && p.control.legacy != nil {
		// A Tick-only caller has no Done channel: the last read and this wait can
		// both finish between two polls after its deadline. Ask once more, on the
		// calling worker, before the output counts as complete (#7).
		if terr := p.control.legacy.Tick(); terr != nil {
			p.waitErr = &helperCanceled{terr}
		}
	}
	return p.waitErr
}

func helperWasCanceled(err error) bool {
	var canceled *helperCanceled
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &canceled)
}

func (a *AVDecStream) ReadMono(dst []float32) (int, error) {
	readFn := func(preTick bool) (int, error) {
		if preTick {
			return a.RawF32Stream.ReadMono(dst)
		}
		return a.readPCM(dst)
	}
	if a.lease != nil {
		return a.lease.readControlled(readFn)
	}
	return a.proc.readControlled(readFn)
}

func (p *helperProcess) readControlled(readFn func(preTick bool) (int, error)) (int, error) {
	return runControlledRead(p.waited, p.waitErr, p.control, p.wait, readFn)
}

func runControlledRead(waited bool, waitErr error, control helperControl, waitFn func(abandon bool) error, readFn func(preTick bool) (int, error)) (int, error) {
	if waited {
		if waitErr != nil {
			return 0, waitErr
		}
		return 0, io.EOF
	}
	if err := control.err(); err != nil {
		return 0, err
	}
	// Without a separate deadline signal, Tick is the only way to reject a
	// late buffer. Move the worker's one tick to completion instead of adding
	// a second pacing sleep. The pipe still polls during a slow read (#11).
	legacy := control.legacy
	probe, hasProbe := legacy.(interface{ DeadlineError() error })
	n, err := readFn(legacy == nil || hasProbe)
	if cancelErr := control.err(); cancelErr != nil {
		return 0, cancelErr
	}
	if n > 0 && err == nil && legacy != nil {
		if hasProbe {
			err = probe.DeadlineError()
		} else {
			err = legacy.Tick()
		}
		if err != nil {
			_ = waitFn(true)
			return 0, &helperCanceled{err}
		}
	}
	if errors.Is(err, io.EOF) {
		if werr := waitFn(false); werr != nil {
			return 0, werr
		}
	}
	return n, err
}

func (a *AVDecStream) Close() error {
	if a.lease != nil {
		return a.lease.wait(true)
	}
	if a.proc == nil {
		return nil
	}
	return a.proc.wait(true)
}

// AVDecStereoStream streams decoded mono or interleaved stereo float32 PCM from
// enginex-avdec --framed-stereo (EXA3) with O(1) buffer memory and the same
// cancellation and subprocess reaping guarantees as AVDecStream.
type AVDecStereoStream struct {
	meta   StreamMeta
	outCh  int
	r      *bufio.Reader
	rawBuf []byte
	ticker Ticker
	proc   *helperProcess
	lease  *avdecWorkerLease
}

func (a *AVDecStereoStream) Meta() StreamMeta { return a.meta }
func (a *AVDecStereoStream) OutChannels() int { return a.outCh }

// ReadChannels fills left (and right when OutChannels() == 2) with up to min(len) decoded frames.
func (a *AVDecStereoStream) ReadChannels(left, right []float32) (int, error) {
	readFn := func(preTick bool) (int, error) {
		if preTick && a.ticker != nil {
			if err := a.ticker.Tick(); err != nil {
				return 0, err
			}
		}
		return readF32Frames(a.r, &a.rawBuf, left, right, a.outCh)
	}
	if a.lease != nil {
		return a.lease.readControlled(readFn)
	}
	return a.proc.readControlled(readFn)
}

// ReadInterleaved fills b, whose length is a whole number of frames, with the decoder's own bytes: float32, little endian, left before right.
func (a *AVDecStereoStream) ReadInterleaved(b []byte) (int, error) {
	readFn := func(bool) (int, error) {
		n, err := io.ReadFull(a.r, b)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			err = io.EOF
		}
		return n - n%(4*a.outCh), err
	}
	if a.lease != nil {
		return a.lease.readControlled(readFn)
	}
	return a.proc.readControlled(readFn)
}

func (a *AVDecStereoStream) Close() error {
	if a.lease != nil {
		return a.lease.wait(true)
	}
	if a.proc == nil {
		return nil
	}
	return a.proc.wait(true)
}

func normalizeCodecFormat(path, codec string) string {
	c := strings.ToLower(strings.TrimSpace(codec))
	switch {
	case c == "flac":
		return "flac"
	case c == "mp3":
		return "mp3"
	case c == "aac":
		return "aac"
	case c == "alac":
		return "alac"
	case c == "vorbis" || c == "opus":
		return "ogg"
	case strings.HasPrefix(c, "pcm_"):
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
		if ext == "aif" || ext == "aiff" || ext == "aifc" {
			return "aiff"
		}
		return "wav"
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	if ext != "" {
		return ext
	}
	if c != "" {
		return c
	}
	return "unknown"
}

// OpenAVDecFramed launches enginex-avdec in --framed mode (0 = native sample rate),
// reading a legacy EXAD or an EXA2 metadata header before mono float32 PCM.
func OpenAVDecFramed(path string, targetSR int, ticker Ticker) (*AVDecStream, error) {
	bin := FindAVDecBinary()
	if bin == "" {
		return nil, errors.New("analyzer: enginex-avdec binary not found")
	}
	if lease, pcmBr, meta, err := openAVDecWorker(bin, false, path, targetSR, ticker); err == nil {
		return &AVDecStream{
			RawF32Stream: &RawF32Stream{meta: meta, r: pcmBr, ticker: ticker},
			lease:        lease,
		}, nil
	} else if !errors.Is(err, errWorkerUnsupported) {
		return nil, err
	}
	proc, r, meta, err := openAVDecFramedHeaderOneShot(bin, "--framed", false, path, targetSR, ticker)
	if err != nil {
		return nil, err
	}
	return &AVDecStream{RawF32Stream: newRawF32Stream(r, meta, nil, ticker), proc: proc}, nil
}

// OpenAVDecFramedStereo launches enginex-avdec in --framed-stereo mode (0 = native sample rate),
// requiring an EXA3 40-byte header before mono (when Channels == 1) or interleaved stereo f32le PCM.
func OpenAVDecFramedStereo(path string, targetSR int, ticker Ticker) (*AVDecStereoStream, error) {
	bin := FindAVDecBinary()
	if bin == "" {
		return nil, errors.New("analyzer: enginex-avdec binary not found")
	}
	if lease, pcmBr, meta, err := openAVDecWorker(bin, true, path, targetSR, ticker); err == nil {
		outCh := 2
		if meta.Channels == 1 {
			outCh = 1
		}
		return &AVDecStereoStream{
			meta:   meta,
			outCh:  outCh,
			r:      pcmBr,
			ticker: ticker,
			lease:  lease,
		}, nil
	} else if !errors.Is(err, errWorkerUnsupported) {
		return nil, err
	}
	proc, r, meta, err := openAVDecFramedHeaderOneShot(bin, "--framed-stereo", true, path, targetSR, ticker)
	if err != nil {
		return nil, err
	}
	outCh := 2
	if meta.Channels == 1 {
		outCh = 1
	}
	return &AVDecStereoStream{
		meta:   meta,
		outCh:  outCh,
		r:      bufio.NewReaderSize(r, avdecWorkerBufSize),
		ticker: ticker,
		proc:   proc,
	}, nil
}

func openAVDecFramedHeaderOneShot(bin, arg string, requireEXA3 bool, path string, targetSR int, ticker Ticker) (*helperProcess, io.Reader, StreamMeta, error) {
	return openAVDecFramedHeader(exec.Command(bin, arg, path, strconv.Itoa(targetSR)), requireEXA3, path, ticker)
}

// openAVDecFramedHeader starts the decoder cmd and reads the head of what it writes.
func openAVDecFramedHeader(cmd *exec.Cmd, requireEXA3 bool, path string, ticker Ticker) (_ *helperProcess, _ io.Reader, _ StreamMeta, err error) {
	proc, r, err := startHelper("avdec", cmd, controlFor(ticker))
	if err != nil {
		return nil, nil, StreamMeta{}, err
	}
	defer func() {
		if err != nil {
			if cerr := proc.wait(true); cerr != nil {
				err = cerr
			}
		}
	}()
	var hdr [32]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if msg := proc.stderr.String(); msg != "" {
			return nil, nil, StreamMeta{}, fmt.Errorf("analyzer: avdec read header: %w: %s", err, msg)
		}
		return nil, nil, StreamMeta{}, fmt.Errorf("analyzer: avdec read header: %w", err)
	}
	magic := string(hdr[:4])
	var ext [8]byte
	hasExt := false
	if magic == "EXA2" || magic == "EXA3" {
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return nil, nil, StreamMeta{}, fmt.Errorf("analyzer: avdec read %s duration: %w", magic, err)
		}
		hasExt = true
	}
	meta, perr := parseFramedHeader(hdr, ext, hasExt, path, requireEXA3)
	if perr != nil {
		return nil, nil, StreamMeta{}, perr
	}
	return proc, r, meta, nil
}

func parseFramedHeader(hdr [32]byte, ext [8]byte, hasExt bool, path string, requireEXA3 bool) (StreamMeta, error) {
	var total int64
	magic := string(hdr[:4])
	if requireEXA3 {
		if magic != "EXA3" {
			return StreamMeta{}, errors.New("analyzer: avdec invalid EXA3 header magic")
		}
	} else if magic != "EXAD" && magic != "EXA2" {
		return StreamMeta{}, errors.New("analyzer: avdec invalid header magic")
	}
	if hasExt {
		if n := binary.LittleEndian.Uint64(ext[:]); n <= 1<<48 {
			total = int64(n)
		}
	}
	sr := int(binary.LittleEndian.Uint32(hdr[4:8]))
	ch := int(binary.LittleEndian.Uint32(hdr[8:12]))
	bits := int(binary.LittleEndian.Uint32(hdr[12:16]))
	codecRaw := hdr[16:32]
	if nul := strings.IndexByte(string(codecRaw), 0); nul >= 0 {
		codecRaw = codecRaw[:nul]
	}
	codec := string(codecRaw)
	if sr < 8000 || sr > 384000 || ch < 1 || ch > 32 {
		return StreamMeta{}, fmt.Errorf("analyzer: avdec invalid stream params sr=%d ch=%d", sr, ch)
	}
	if bits <= 0 {
		bits = 16
	}
	return StreamMeta{
		SampleRate:      sr,
		Channels:        ch,
		BitsPerSample:   bits,
		Format:          normalizeCodecFormat(path, codec),
		Codec:           codec,
		Decoder:         "avdec",
		TotalFramesHint: total,
	}, nil
}

// Probe metadata with the same cancellation and reaping rules as the decoder.
// It is optional on ordinary format errors, but cancellation is terminal.
func probeOutput(control helperControl, cmd *exec.Cmd) (string, error) {
	proc, r, err := startHelper("ffprobe", cmd, control)
	if err != nil {
		return "", err
	}
	buf := &cappedBuffer{max: 4096}
	if _, err := io.Copy(buf, r); err != nil {
		if cerr := proc.wait(true); cerr != nil {
			return "", cerr
		}
		return "", err
	}
	if err := proc.wait(false); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// OpenFFmpegStream decodes path via the system ffmpeg CLI (used only when enginex-avdec
// is absent and native Go decoders do not support the container/codec).
func OpenFFmpegStream(path string, targetSR int, ticker Ticker) (*AVDecStream, error) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("analyzer: ffmpeg not found: %w", err)
	}
	control := controlFor(ticker)
	if err := control.err(); err != nil {
		return nil, err
	}
	sr := targetSR
	bits := 16
	codec := ""
	var duration float64
	if sr == 0 {
		if ti, terr := ProbeTimeline(path); terr == nil && ti.SampleRate >= 8000 && ti.SampleRate <= 384000 {
			sr = ti.SampleRate
			codec = ti.Codec
		}
		if sr == 0 {
			if ffprobeBin, perr := exec.LookPath("ffprobe"); perr == nil {
				out, oerr := probeOutput(control, exec.Command(ffprobeBin, "-v", "error", "-select_streams", "a:0",
					"-show_entries", "stream=sample_rate,codec_name,bits_per_raw_sample,duration",
					"-of", "default=noprint_wrappers=1", path))
				if helperWasCanceled(oerr) {
					return nil, oerr
				}
				if oerr == nil {
					for _, line := range strings.Split(out, "\n") {
						k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
						if !ok {
							continue
						}
						switch k {
						case "sample_rate":
							if n, e := strconv.Atoi(v); e == nil && n >= 8000 && n <= 384000 {
								sr = n
							}
						case "bits_per_raw_sample":
							if n, e := strconv.Atoi(v); e == nil && n > 0 && n <= 64 {
								bits = n
							}
						case "codec_name":
							codec = v
						case "duration":
							duration, _ = strconv.ParseFloat(v, 64)
						}
					}
				}
			}
		}
		if sr == 0 {
			sr = 44100
		}
	}
	args := []string{
		"-v", "error",
		"-nostdin",
		"-i", path,
		"-vn",
		"-f", "f32le",
		"-acodec", "pcm_f32le",
		"-ac", "1",
		"-ar", strconv.Itoa(sr),
		"pipe:1",
	}
	cmd := exec.Command(ffmpegBin, args...)
	proc, r, err := startHelper("ffmpeg", cmd, control)
	if err != nil {
		return nil, err
	}
	var total int64
	if duration > 0 && duration <= 1e7 {
		total = int64(min(float64(1<<48), duration*float64(sr)+0.5))
	}
	meta := StreamMeta{
		SampleRate:      sr,
		Channels:        1, // Matches -ac 1 above.
		BitsPerSample:   bits,
		Format:          normalizeCodecFormat(path, codec),
		Codec:           codec,
		Decoder:         "ffmpeg",
		TotalFramesHint: total,
	}
	return &AVDecStream{RawF32Stream: newRawF32Stream(r, meta, nil, ticker), proc: proc}, nil
}
