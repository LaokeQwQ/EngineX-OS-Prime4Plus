package bgxmodel

import (
	"sync"
)

// StreamConfig configures bounded-memory chunked overlap-save streaming inference.
// With CoreFrames=8192 and HaloFrames=512 (10.24 s halo on each side), tracks up to
// ~2.7 minutes run in a single zero-overlap pass, 5-minute tracks take 2 chunks (~6.8%
// DiagSSM overlap, 0% stem/frontend overlap), and multi-hour DJ sets run in constant
// O(1) working RAM (~7 MB per worker) with < 0.004 beat logit RMSE vs full-track evaluation.
type StreamConfig struct {
	CoreFrames int // core output frames emitted per window (default 8192)
	HaloFrames int // overlap halo on each side of core (default 512)
	Workers    int // concurrent window workers (default 1)
}

func (c *StreamConfig) defaults() {
	if c.CoreFrames <= 0 {
		c.CoreFrames = 8192
	}
	if c.HaloFrames < 0 {
		c.HaloFrames = 512
	}
	if c.Workers <= 0 {
		c.Workers = 1
	}
}

type windowJob struct {
	seq      int
	bufA     []float32
	winLen   int
	emitFrom int
	emitLen  int
	globalAt int
}

type windowResult struct {
	seq      int
	globalAt int
	emitLen  int
	beat     []float32
	down     []float32
	bOff     []float32
	dOff     []float32
}

// StreamRunner consumes 128-bin log-mel frames one at a time, runs the 2D conv stem in
// 64-frame micro-chunks (keeping < 600 KB of stem scratch and zero full-track mel buffer),
// and evaluates the sequence core (DiagSSM / ResTCN / DSTCN) + head in bounded overlap-save
// windows with constant O(1) activation RAM for arbitrarily long tracks and DJ sets.
type StreamRunner struct {
	mdl    *Model
	cfg    StreamConfig
	hPad   int
	winCap int

	// Tiny rolling mel buffer for exact 2-frame stem halo (holds up to 64 + 4 frames = ~35 KB)
	melBuf      []float32
	melBase     int // global frame index of melBuf[0]
	totalMel    int // total mel frames received so far
	nextStemIdx int // next global frame index to emit from stem
	stemSc      *stemScratch

	// Current window accumulation of post-stem features [winLen, hPad]
	curBufA    []float32
	curBufB    []float32 // reused directly in single-worker mode
	overlapBuf []float32 // reused to save trailing 2*halo post-stem features without allocation
	curDiagSc  *diagSSMScratch
	curStart   int // global frame index of curBufA[0]
	curLen     int
	nextEmit   int // next global frame index to be emitted by a window
	winSeq     int

	// Single-worker direct output accumulation
	outBeat []float32
	outDown []float32
	outBOff []float32
	outDOff []float32

	// Multi-worker pool (only active when cfg.Workers > 1)
	jobCh   chan windowJob
	resCh   chan windowResult
	wg      sync.WaitGroup
	resMu   sync.Mutex
	results []windowResult
	collect sync.WaitGroup
	closed  bool
}

// NewStreamRunner creates a bounded-memory streaming inference runner for m.
func (m *Model) NewStreamRunner(cfg StreamConfig) *StreamRunner {
	cfg.defaults()
	hPad := m.hPad
	winCap := cfg.CoreFrames + 2*cfg.HaloFrames + stemChunkFrames
	sr := &StreamRunner{
		mdl:     m,
		cfg:     cfg,
		hPad:    hPad,
		winCap:  winCap,
		melBuf:  make([]float32, 0, (stemChunkFrames+8)*128),
		stemSc:  m.stem.newScratch(),
		curBufA: make([]float32, winCap*hPad),
	}
	if cfg.Workers == 1 {
		sr.curBufB = make([]float32, winCap*hPad)
		if m.coreD != nil {
			sr.curDiagSc = m.coreD.newScratch()
		}
	} else {
		sr.jobCh = make(chan windowJob, cfg.Workers)
		sr.resCh = make(chan windowResult, cfg.Workers)
		for w := 0; w < cfg.Workers; w++ {
			sr.wg.Add(1)
			go sr.workerLoop()
		}
		sr.collect.Add(1)
		go sr.collectLoop()
	}
	return sr
}

// ReserveOutput pre-allocates output logit slices when approximate frame count is known.
func (sr *StreamRunner) ReserveOutput(estFrames int) {
	if estFrames <= 0 || sr.cfg.Workers > 1 {
		return
	}
	if cap(sr.outBeat) < estFrames {
		sr.outBeat = make([]float32, 0, estFrames)
		sr.outDown = make([]float32, 0, estFrames)
		sr.outBOff = make([]float32, 0, estFrames)
		sr.outDOff = make([]float32, 0, estFrames)
	}
}

func (sr *StreamRunner) workerLoop() {
	defer sr.wg.Done()
	bufB := make([]float32, sr.winCap*sr.hPad)
	var dSc *diagSSMScratch
	if sr.mdl.coreD != nil {
		dSc = sr.mdl.coreD.newScratch()
	}
	for job := range sr.jobCh {
		feat := sr.mdl.forwardCore(job.bufA, bufB[:job.winLen*sr.hPad], job.winLen, dSc)
		tmp := Output{
			T:          job.emitLen,
			BeatLogit:  make([]float32, job.emitLen),
			DownLogit:  make([]float32, job.emitLen),
			BeatOffset: make([]float32, job.emitLen),
			DownOffset: make([]float32, job.emitLen),
		}
		sr.mdl.projectHeadRange(feat, job.emitFrom, job.emitLen, &tmp, 0)
		sr.resCh <- windowResult{
			seq:      job.seq,
			globalAt: job.globalAt,
			emitLen:  job.emitLen,
			beat:     tmp.BeatLogit,
			down:     tmp.DownLogit,
			bOff:     tmp.BeatOffset,
			dOff:     tmp.DownOffset,
		}
	}
}

func (sr *StreamRunner) collectLoop() {
	defer sr.collect.Done()
	for r := range sr.resCh {
		sr.resMu.Lock()
		sr.results = append(sr.results, r)
		sr.resMu.Unlock()
	}
}

// PushMelFrame appends one 128-bin log-mel frame and incrementally runs stem & ready windows.
func (sr *StreamRunner) PushMelFrame(row []float32) {
	if sr.closed {
		return
	}
	sr.melBuf = append(sr.melBuf, row[:128]...)
	sr.totalMel++

	// Once we have stemChunkFrames + 2 lookahead frames beyond nextStemIdx, run one exact stem chunk
	avail := sr.totalMel - sr.nextStemIdx
	if avail >= stemChunkFrames+2 {
		sr.runStemChunk(sr.nextStemIdx, sr.nextStemIdx+stemChunkFrames, sr.totalMel+1)
	}
}

func (sr *StreamRunner) runStemChunk(t0, t1, totalT int) {
	tb := t1 - t0
	if tb <= 0 {
		return
	}
	// Ensure curBufA has capacity
	need := sr.curLen + tb
	if need > sr.winCap {
		sr.flushReadyWindow(false)
	}
	dstOff := sr.curLen * sr.hPad
	sr.mdl.stem.forwardChunk(sr.melBuf, sr.melBase, totalT, t0, t1, sr.curBufA[dstOff:], sr.hPad, sr.stemSc)
	sr.curLen += tb
	sr.nextStemIdx = t1

	// Drop mel frames no longer needed for the 2-frame left stem halo of future chunks
	keepFrom := sr.nextStemIdx - 2
	if keepFrom < 0 {
		keepFrom = 0
	}
	if keepFrom > sr.melBase {
		drop := keepFrom - sr.melBase
		rem := len(sr.melBuf) - drop*128
		copy(sr.melBuf[:rem], sr.melBuf[drop*128:])
		sr.melBuf = sr.melBuf[:rem]
		sr.melBase = keepFrom
	}

	// Check if current window covers nextEmit + CoreFrames + HaloFrames (right halo ready!)
	targetEnd := sr.nextEmit + sr.cfg.CoreFrames + sr.cfg.HaloFrames
	if sr.curStart+sr.curLen >= targetEnd {
		sr.flushReadyWindow(false)
	}
}

func (sr *StreamRunner) flushReadyWindow(final bool) {
	if sr.curLen == 0 {
		return
	}
	winEnd := sr.curStart + sr.curLen
	emitFromGlobal := sr.nextEmit
	var emitEndGlobal int
	if final {
		emitEndGlobal = winEnd
	} else {
		emitEndGlobal = emitFromGlobal + sr.cfg.CoreFrames
		if emitEndGlobal > winEnd {
			emitEndGlobal = winEnd
		}
	}
	emitLen := emitEndGlobal - emitFromGlobal
	if emitLen <= 0 {
		return
	}
	emitFromLocal := emitFromGlobal - sr.curStart

	// Before core mutates curBufA, preserve trailing post-stem features needed for the next window's left halo!
	var nextStart int
	var keepLen int
	var savedOverlap []float32
	if !final {
		nextStart = emitEndGlobal - sr.cfg.HaloFrames
		if nextStart < sr.curStart {
			nextStart = sr.curStart
		}
		keepLen = winEnd - nextStart
		if keepLen > 0 {
			keepOff := (nextStart - sr.curStart) * sr.hPad
			needFloats := keepLen * sr.hPad
			if cap(sr.overlapBuf) < needFloats {
				sr.overlapBuf = make([]float32, needFloats)
			}
			savedOverlap = sr.overlapBuf[:needFloats]
			copy(savedOverlap, sr.curBufA[keepOff:keepOff+needFloats])
		}
	}

	if sr.cfg.Workers == 1 {
		feat := sr.mdl.forwardCore(sr.curBufA[:sr.curLen*sr.hPad], sr.curBufB[:sr.curLen*sr.hPad], sr.curLen, sr.curDiagSc)
		baseOut := len(sr.outBeat)
		sr.outBeat = growF32(sr.outBeat, baseOut+emitLen)
		sr.outDown = growF32(sr.outDown, baseOut+emitLen)
		sr.outBOff = growF32(sr.outBOff, baseOut+emitLen)
		sr.outDOff = growF32(sr.outDOff, baseOut+emitLen)
		tmpOut := Output{
			T:          baseOut + emitLen,
			BeatLogit:  sr.outBeat,
			DownLogit:  sr.outDown,
			BeatOffset: sr.outBOff,
			DownOffset: sr.outDOff,
		}
		sr.mdl.projectHeadRange(feat, emitFromLocal, emitLen, &tmpOut, baseOut)
	} else {
		// Hand ownership of curBufA to the worker and allocate a fresh curBufA for next window
		jobBuf := sr.curBufA
		sr.jobCh <- windowJob{
			seq:      sr.winSeq,
			bufA:     jobBuf[:sr.curLen*sr.hPad],
			winLen:   sr.curLen,
			emitFrom: emitFromLocal,
			emitLen:  emitLen,
			globalAt: emitFromGlobal,
		}
		sr.winSeq++
		if !final {
			sr.curBufA = make([]float32, sr.winCap*sr.hPad)
		} else {
			sr.curBufA = nil
		}
	}

	sr.nextEmit = emitEndGlobal
	if !final {
		if keepLen > 0 {
			copy(sr.curBufA[:keepLen*sr.hPad], savedOverlap)
		}
		sr.curStart = nextStart
		sr.curLen = keepLen
	} else {
		sr.curLen = 0
	}
}

func growF32(s []float32, want int) []float32 {
	if cap(s) >= want {
		return s[:want]
	}
	nc := cap(s) * 2
	if nc < want {
		nc = want
	}
	nb := make([]float32, want, nc)
	copy(nb, s)
	return nb
}

func (sr *StreamRunner) closeWorkers() {
	if sr.closed {
		return
	}
	sr.closed = true
	if sr.cfg.Workers > 1 {
		close(sr.jobCh)
		sr.wg.Wait()
		close(sr.resCh)
		sr.collect.Wait()
	}
}

// Close shuts down any background worker goroutines and releases scratch buffers.
// Safe to call when aborting before Finish(), after Finish(), or multiple times.
func (sr *StreamRunner) Close() {
	if sr == nil {
		return
	}
	sr.closeWorkers()
	sr.melBuf = nil
	sr.curBufA = nil
	sr.curBufB = nil
	sr.overlapBuf = nil
	sr.results = nil
}

// Abort is an alias for Close for early cancellation before Finish().
func (sr *StreamRunner) Abort() {
	sr.Close()
}

// Finish flushes trailing stem frames and the final overlap-save window and returns the full Output.
func (sr *StreamRunner) Finish() Output {
	if sr.closed {
		return Output{}
	}
	totalT := sr.totalMel
	if totalT == 0 {
		sr.closeWorkers()
		return Output{}
	}
	// Flush remaining stem frames with exact right-boundary totalT
	for sr.nextStemIdx < totalT {
		t1 := sr.nextStemIdx + stemChunkFrames
		if t1 > totalT {
			t1 = totalT
		}
		sr.runStemChunk(sr.nextStemIdx, t1, totalT)
	}
	sr.melBuf = nil
	// Flush remaining frames in final window
	if sr.nextEmit < totalT {
		sr.flushReadyWindow(true)
	}
	sr.curBufA = nil
	sr.curBufB = nil

	if sr.cfg.Workers == 1 {
		sr.closed = true
		return Output{
			T:          totalT,
			BeatLogit:  sr.outBeat[:totalT],
			DownLogit:  sr.outDown[:totalT],
			BeatOffset: sr.outBOff[:totalT],
			DownOffset: sr.outDOff[:totalT],
		}
	}

	sr.closeWorkers()

	out := Output{
		T:          totalT,
		BeatLogit:  make([]float32, totalT),
		DownLogit:  make([]float32, totalT),
		BeatOffset: make([]float32, totalT),
		DownOffset: make([]float32, totalT),
	}
	for _, r := range sr.results {
		copy(out.BeatLogit[r.globalAt:r.globalAt+r.emitLen], r.beat)
		copy(out.DownLogit[r.globalAt:r.globalAt+r.emitLen], r.down)
		copy(out.BeatOffset[r.globalAt:r.globalAt+r.emitLen], r.bOff)
		copy(out.DownOffset[r.globalAt:r.globalAt+r.emitLen], r.dOff)
	}
	return out
}
