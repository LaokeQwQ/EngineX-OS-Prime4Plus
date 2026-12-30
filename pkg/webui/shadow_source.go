package webui

// Source-only background detail generation. Neither this worker nor the display
// receiver invokes Engine's analyzer or writes any Engine library.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"golang.org/x/sys/unix"
)

type shadowSourceEntry struct {
	asset          *shadowDisplayAsset
	path, key, req string
	queued         bool
	working        bool
	at             time.Time
	// The worker's place in the file, for the receiver's progress ring.
	read, size atomic.Int64
	part       *enginedb.DisplayWave // under the cache's lock: what the worker has so far, from the start of the track

	// Under the cache's lock: Engine's own waveform of this song (sourceDisplayEngine), when its job was last seen at work, since when
	// the entry is here; idle: nobody needed the file read yet; plain: a receiver that cannot draw Engine's asked.
	engine          *engineWave
	engineAt, since time.Time
	idle, plain     bool
	stop            atomic.Bool // the reading is no longer wanted: Engine's waveform is there
}

type shadowSourceCache struct {
	mu      sync.Mutex
	entries map[string]*shadowSourceEntry
	running bool
}

// sourceDisplayAsset is the display data of one of this player's tracks. With
// detail it queues the detail waveform; without (Engine mode's cover) it is
// read from the library as it is, and neither queued nor kept.
func (s *Server) sourceDisplayAsset(ctx context.Context, path, key string, detail bool) (*shadowDisplayAsset, error) {
	return s.sourceDisplayAssetFor(ctx, path, key, "", detail)
}

func (s *Server) sourceDisplayAssetFor(ctx context.Context, path, key, gridGen string, detail bool) (*shadowDisplayAsset, error) {
	return s.sourceDisplayAssetForDeck(ctx, deckState{Path: path}, key, gridGen, detail)
}

func (s *Server) sourceDisplayAssetForDeck(ctx context.Context, d deckState, key, gridGen string, detail bool) (*shadowDisplayAsset, error) {
	if detail {
		c := &s.shadow.sourceDisplay
		defer func() {
			c.mu.Lock()
			if e := c.entries[stableTrackKey(key)]; e != nil {
				e.plain = true
			}
			c.mu.Unlock()
		}()
	}
	return s.sourceDisplayAssetDecode(ctx, d, key, gridGen, detail, true)
}

// sourceDisplayAssetDecode, without decode, leaves the file unread: Engine's own waveform is on its way.
func (s *Server) sourceDisplayAssetDecode(ctx context.Context, d deckState, key, gridGen string, detail, decode bool) (*shadowDisplayAsset, error) {
	path := d.Path
	stableKey := stableTrackKey(key)
	reqKey := key
	if gridGen != "" {
		reqKey = key + "\x00" + gridGen
	}
	c := &s.shadow.sourceDisplay
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]*shadowSourceEntry{}
	}
	if e := c.entries[stableKey]; e != nil && e.req == reqKey && !e.asset.provisional {
		e.at = time.Now()
		if decode && detail && e.idle && e.asset.Waveform == nil {
			pending := *e.asset
			pending.DetailPending = true
			e.asset = &pending
			s.queueSourceLocked(e)
		}
		a := e.asset
		if size := e.size.Load(); a.DetailPending && (size > 0 || e.part != nil) {
			copyAsset := *a
			if size > 0 {
				copyAsset.DetailProgress = min(1, math.Round(float64(e.read.Load())/float64(size)*100)/100)
			}
			if e.part != nil {
				copyAsset.Part = &enginedb.DisplayWave{Bands: e.part.Bands, SamplesPerBin: e.part.SamplesPerBin * a.SampleRate}
			}
			a = &copyAsset
		}
		c.mu.Unlock()
		return a, nil
	}
	c.mu.Unlock()
	// Revalidate metadata on every new load or grid edit, including while the
	// audio worker is running. The immutable waveform survives metadata-only changes.
	a, err := libraryDisplay(ctx, path, s.shadow.dataRoot, s.shadow.mediaRoot)
	if err != nil && d.streamURI != "" {
		a, err = s.streamDisplay(ctx, d)
	}
	if err != nil && detail {
		if a = provisionalDisplay(d); a != nil {
			err = nil
		}
	}
	if err != nil {
		return nil, err
	}
	a.Key, a.Version = key, 1
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[stableKey]; e != nil {
		if e.asset.Waveform != nil && (a.Waveform == nil || e.asset.DetailSource == "source-envelope") {
			a.Waveform, a.DetailSource = e.asset.Waveform, e.asset.DetailSource
			a.Detail = true
		} else if e.asset.provisional && !a.provisional && a.Waveform == nil && !e.working {
			e.queued = !e.idle // read before the file was whole (a stream still coming in): now it is
		}
		if decode && detail && e.idle && a.Waveform == nil {
			s.queueSourceLocked(e)
		}
		a.DetailPending = a.Waveform == nil && (e.queued || e.working || a.provisional)
		e.asset, e.path, e.req, e.at = a, path, reqKey, time.Now()
		if a.DetailPending && e.part != nil {
			copyAsset := *a
			copyAsset.Part = &enginedb.DisplayWave{Bands: e.part.Bands, SamplesPerBin: e.part.SamplesPerBin * a.SampleRate}
			a = &copyAsset
		}
		if !c.trim(stableKey) {
			delete(c.entries, stableKey)
		}
		if e.queued && !c.running {
			c.running = true
			go s.shadowSourceWorker()
		}
		return a, nil
	}
	if !detail {
		return a, nil
	}
	e := &shadowSourceEntry{asset: a, path: path, key: stableKey, req: reqKey, at: time.Now(), since: time.Now()}
	if a.Waveform == nil {
		a.DetailPending = true
		e.queued, e.idle = decode, !decode
	}
	c.entries[stableKey] = e
	if !c.trim(stableKey) {
		delete(c.entries, stableKey)
		return nil, fmt.Errorf("display source exceeds cache budget")
	}
	if e.queued && !c.running {
		c.running = true
		go s.shadowSourceWorker()
	}
	return a, nil
}

// queueSourceLocked has the file of an idle entry read after all. The caller holds the cache's lock.
func (s *Server) queueSourceLocked(e *shadowSourceEntry) {
	c := &s.shadow.sourceDisplay
	e.idle, e.queued = false, !e.working
	e.stop.Store(false)
	if e.queued && !c.running {
		c.running = true
		go s.shadowSourceWorker()
	}
}

// provisionalDisplay is a track this deck's Engine still analyses, as far as the deck itself knows it: no overview, no
// grid and no key yet, but its audio is here, so its detail waveform can be. Asked again, the library is read again.
func provisionalDisplay(d deckState) *shadowDisplayAsset {
	if d.Analysed == nil || *d.Analysed || d.SampleRate < 8000 || d.SampleRate > 384000 || d.TotalFrames <= int64(d.SampleRate) {
		return nil
	}
	const bins = 1024
	return &shadowDisplayAsset{provisional: true, Title: d.Title, Artist: d.Artist, DisplayPerformance: enginedb.DisplayPerformance{
		SampleRate: float64(d.SampleRate), DurationMS: float64(d.TotalFrames) / float64(d.SampleRate) * 1000,
		Overview: enginedb.DisplayWave{Bands: make([]byte, 3*bins), SamplesPerBin: float64(d.TotalFrames) / bins},
		Beats:    []enginedb.DisplayBeat{}, Cues: []enginedb.DisplayCue{}, Loops: []enginedb.DisplayLoop{}}}
}

func (s *Server) shadowSourceLoaded(key string) bool {
	select {
	case <-s.closed:
		return false
	default:
	}
	stable := stableTrackKey(key)
	isNet := strings.HasPrefix(stable, "net-")
	now := time.Now()
	s.shadow.mu.Lock()
	defer s.shadow.mu.Unlock()
	s.shadow.shareLive(now) // Share Decks (#329): the work on an ended session's track stops, observed or not
	for _, d := range s.shadow.own {
		if (d.Key == key || stableTrackKey(d.Key) == stable) && d.Path != "" {
			return true
		}
		if isNet {
			if d.Net != "" && fmt.Sprintf("net-%x", fnvSum(d.Net)) == stable {
				return true
			}
			if d.rawNet != "" && fmt.Sprintf("net-%x", fnvSum(d.rawNet)) == stable {
				return true
			}
		}
	}
	for _, p := range s.shadow.peerDecks { // a peer's track on our own drive
		if c := s.shadow.peerLocal[p.Net]; p.Key == "" && c.file != "" && (c.key == key || stableTrackKey(c.key) == stable) {
			return true
		}
		if isNet && !p.Stale && now.Sub(p.at) < netDisplayActiveWindow && p.Net != "" && fmt.Sprintf("net-%x", fnvSum(p.Net)) == stable {
			return true
		}
	}
	if isNet {
		for _, p := range s.shadow.consoleDecks {
			if !p.Stale && now.Sub(p.at) < netDisplayActiveWindow && p.Net != "" && fmt.Sprintf("net-%x", fnvSum(p.Net)) == stable {
				return true
			}
		}
	}
	return false
}

type shadowSourceTicker struct {
	s        *Server
	job      *shadowSourceEntry
	key      string
	window   time.Time
	deadline time.Time
}

// Progress is analyzer.ShadowProgress: the bytes of the file read so far.
func (t *shadowSourceTicker) Progress(read int64) { t.job.read.Store(read) }

// Part is analyzer.ShadowPart: the envelope so far, for a peer that shows the picture as it grows. SamplesPerBin is
// kept in seconds here; the asset has its own sample rate.
func (t *shadowSourceTicker) Part(rate int, perBin float64, bands []byte) {
	w := &enginedb.DisplayWave{Bands: slices.Clone(bands), SamplesPerBin: perBin / float64(rate)}
	c := &t.s.shadow.sourceDisplay
	c.mu.Lock()
	t.job.part = w
	c.mu.Unlock()
}

// The worker's burst and rest: a quarter of one core while a deck of this unit plays, a tenth while one loads its track,
// four fifths while none does (a track is usually loaded with time before it plays; at a quarter, a peer waited minutes
// for it, #433). The thread is niced to 19 on the last core either way, below everything of Engine's.
const (
	shadowSourceBurst     = 5 * time.Millisecond
	shadowSourceRest      = 15 * time.Millisecond
	shadowSourceYield     = 45 * time.Millisecond // a deck reads its track, perhaps this one from the same stick
	shadowSourceIdleBurst = 20 * time.Millisecond
	shadowSourceIdleRest  = 5 * time.Millisecond
)

func (sh *shadowState) sourcePace() (burst, rest time.Duration) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if slices.ContainsFunc(sh.own, func(d deckState) bool { return d.SongLoading }) {
		return shadowSourceBurst, shadowSourceYield
	}
	if slices.ContainsFunc(sh.own, func(d deckState) bool { return d.Playing }) {
		return shadowSourceBurst, shadowSourceRest
	}
	return shadowSourceIdleBurst, shadowSourceIdleRest
}

func (t *shadowSourceTicker) Tick() error {
	if time.Now().After(t.deadline) {
		return context.DeadlineExceeded
	}
	if t.job != nil && t.job.stop.Load() || !t.s.shadowSourceLoaded(t.key) {
		return context.Canceled
	}
	// Bounded checks in the streaming decoder: a burst of work, then yielded time.
	if burst, rest := t.s.shadow.sourcePace(); time.Since(t.window) >= burst {
		timer := time.NewTimer(rest)
		select {
		case <-t.s.closed:
			timer.Stop()
			return context.Canceled
		case <-timer.C:
		}
		t.window = time.Now()
	}
	return nil
}

func (s *Server) shadowSourceWorker() {
	// Linux nice is per thread. Returning while locked terminates this worker
	// thread, so a niced thread can never return to the general Go scheduler.
	runtime.LockOSThread()
	_ = unix.Setpriority(unix.PRIO_PROCESS, unix.Gettid(), 19)
	var allowed unix.CPUSet
	if unix.SchedGetaffinity(unix.Gettid(), &allowed) == nil {
		for cpu := 1023; cpu >= 0; cpu-- {
			if allowed.IsSet(cpu) {
				var background unix.CPUSet
				background.Set(cpu)
				_ = unix.SchedSetaffinity(unix.Gettid(), &background)
				break
			}
		}
	}
	c := &s.shadow.sourceDisplay
	for {
		c.mu.Lock()
		var job *shadowSourceEntry
		for _, e := range c.entries {
			if e.queued {
				job = e
				break
			}
		}
		if job == nil {
			c.running = false
			c.mu.Unlock()
			return
		}
		job.queued = false
		job.working = true
		path, early := job.path, job.asset.provisional
		c.mu.Unlock()
		ticker := &shadowSourceTicker{s: s, job: job, key: job.key, window: time.Now(), deadline: time.Now().Add(10 * time.Minute)}
		if st, err := os.Stat(path); err == nil {
			job.size.Store(st.Size())
		}
		var envelope *analyzer.ShadowEnvelope
		err := s.along.hold(context.Background(), path) // a song that still comes in is read when it is whole
		if err == nil {
			err = ticker.Tick()
		}
		if err == nil {
			// PCM full scale for every band. Stretched to trackData's own band peaks
			// (0.63/0.36/0.19 on a real track) the three bands stacked past the lane
			// edge on 60 % of the bins: a lane filled top to bottom, no transients.
			envelope, err = analyzer.ShadowWaveformFile(path, [3]float64{1, 1, 1}, ticker)
		}
		c.mu.Lock()
		copyAsset := *job.asset
		copyAsset.DetailPending = copyAsset.provisional // without a waveform now, there is one with the analysis
		if err == nil && envelope != nil && envelope.SampleRate > 0 && len(envelope.Bands) > 0 {
			// Use source sample coordinates for both grid and waveform. MP3 gapless
			// padding/unsupported file changes must not produce a displaced image.
			duration := float64(len(envelope.Bands)/3) * envelope.SamplesPerBin / float64(envelope.SampleRate) * 1000
			if duration-copyAsset.DurationMS < 100 && copyAsset.DurationMS-duration < 100 {
				w := enginedb.DisplayWave{Bands: envelope.Bands, SamplesPerBin: envelope.SamplesPerBin * copyAsset.SampleRate / float64(envelope.SampleRate)}
				copyAsset.Waveform = &w
				copyAsset.Detail, copyAsset.DetailPending = true, false
				copyAsset.DetailSource = "source-envelope"
			}
		}
		if c.entries[job.key] == job {
			job.working, job.part = false, nil
			if job.stop.Swap(false) {
				job.idle = true // read again only if somebody needs it
			} else if errors.Is(err, context.Canceled) {
				delete(c.entries, job.key)
			} else {
				if early && !copyAsset.provisional && !copyAsset.Detail { // the analysis came while the file was read before it was whole
					copyAsset.DetailPending, job.queued = true, true
				}
				job.asset = &copyAsset
				if !c.trim(job.key) {
					delete(c.entries, job.key)
				}
			}
		}
		c.mu.Unlock()
		woke := false
		s.shadow.display.mu.Lock()
		for _, e := range s.shadow.display.entries {
			if e.asset != nil && e.asset.DetailPending && (stableTrackKey(e.asset.Key) == job.key || e.asset.DetailSource == job.key) {
				e.retry = time.Time{}
				woke = true
			}
		}
		s.shadow.display.mu.Unlock()
		if woke {
			s.shadow.mu.Lock()
			s.shadow.bump()
			s.shadow.mu.Unlock()
		}
		s.shadow.dbg.event("source-envelope", map[string]any{"ok": copyAsset.Detail, "key": job.key})
	}
}

// Keep expensive source envelopes across reloads, bounded by count and payload bytes.
func (c *shadowSourceCache) trim(keep string) bool {
	for {
		size, oldest := 0, ""
		for key, e := range c.entries {
			size += cap(e.asset.Artwork) + cap(e.asset.Overview.Bands) + cap(e.asset.Beats)*16
			if e.asset.Waveform != nil {
				size += cap(e.asset.Waveform.Bands)
			}
			size += e.engine.size()
			if key != keep && !e.queued && !e.working && (oldest == "" || e.at.Before(c.entries[oldest].at)) {
				oldest = key
			}
		}
		if len(c.entries) <= 8 && size <= 8<<20 {
			return true
		}
		if oldest == "" {
			return false
		}
		delete(c.entries, oldest)
	}
}
