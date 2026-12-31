//go:build unix

package webui

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// The existing live renderer owns the segment rings and their memory budget.
// This queue only resolves and opens finished files: one worker, one replaceable
// request per deck, no polling and no source acquisition on the audio path.
// The optional worker sleeps until telemetry or a matching transfer wakes it.
type streamStemsQueue struct {
	settings sync.Mutex // serialize settings refreshes outside the telemetry lock
	notify   chan struct{}
	watching [4]atomic.Pointer[streamStemsLoad]

	// Guarded by liveStems.mu.
	enabled, running, closed bool
}

type streamStemsLoad struct {
	ctx   context.Context
	uri   string
	id    int64
	epoch uint64
	ready atomic.Bool // a completion hint raced with or followed the cache lookup

	// Guarded by liveStems.mu. Keep only the latest position, not deck metadata.
	frame                                      int64
	playing, queued, opening, waiting, stopped bool
	delay                                      time.Duration
	retryAt, checkAt                           time.Time
}

func (a *streamStemsLoad) backoff(now time.Time, waitingForFile bool) {
	a.waiting = waitingForFile
	a.delay = min(16*time.Second, max(time.Second, 2*a.delay))
	a.retryAt = now.Add(a.delay)
}

// Called after settings have been saved, with uiMu released. This setting
// cannot turn Instant Stems on or choose a renderer on the user's behalf.
func (s *Server) syncStreamStemsAuto() {
	svc := s.liveStems
	if svc == nil {
		return
	}
	s.streamStems.settings.Lock()
	defer s.streamStems.settings.Unlock()
	s.uiMu.Lock()
	ui := s.loadUI()
	enabled := ui.StreamStemsAuto && !PerfModeBlocksOptionalServices(ui.PerformanceMode)
	s.uiMu.Unlock()
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if svc.closed || s.streamStems.closed {
		return
	}
	s.setStreamStemsLocked(enabled)
}

func (s *Server) closeStreamStems() {
	svc := s.liveStems
	if svc == nil {
		return
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	s.streamStems.closed = true
	s.setStreamStemsLocked(false)
	// closeLiveStems cancels the shared service context and joins its worker.
}

func (s *Server) setStreamStemsLocked(enabled bool) {
	s.streamStems.enabled = enabled
	if !enabled {
		for i := range s.liveStems.feeds {
			if s.liveStems.feeds[i].stream != nil {
				s.dropLiveFeedLocked(i)
			}
		}
	}
}

func (s *Server) feedStreamLocked(i int, d deckState, uri string, id int64, epoch uint64, rate int, frame int64) {
	svc := s.liveStems
	f := &svc.feeds[i]
	if f.stream == nil {
		ctx, cancel := context.WithCancel(svc.ctx)
		*f = liveDeckFeed{owner: &liveFeedOwner{epoch: epoch}, loadCancel: cancel, stream: &streamStemsLoad{ctx: ctx, uri: uri, id: id, epoch: epoch}}
	}
	f.rate = rate
	a := f.stream
	if a.stopped {
		return
	}
	now := time.Now()
	if f.path != "" {
		if !now.Before(a.checkAt) && !svc.ctrl.checkStreamRing(i, f, now) {
			return
		}
		svc.ctrl.advanceLiveFeed(i, f, d, frame)
		return
	}
	a.frame, a.playing = frame, d.Playing
	if a.queued || a.opening || now.Before(a.retryAt) {
		return
	}
	if a.delay > 0 {
		// The controller rechecks at admission if the owner changes while
		// this worker is resolving the file.
		c := svc.ctrl
		if !c.mu.TryLock() {
			return
		}
		a.stopped = f.owner.claimed && c.automatic[i] != f.owner
		c.mu.Unlock()
		if a.stopped {
			s.streamStems.watching[i].Store(nil)
			return
		}
	}
	a.queued = true
	s.streamStems.watching[i].Store(a)
	if !s.streamStems.running {
		s.streamStems.running = true
		svc.wg.Add(1)
		go s.runStreamStems(svc.ctx)
	}
	s.streamStems.wake()
}

// Never wait on a deck mutex on the gateway path. A single wakeup serves
// all current decks; stale hints cannot transfer to a replacement track.
func (s *Server) notifyStreamStems(id int64) {
	q := &s.streamStems
	for i := range q.watching {
		if a := q.watching[i].Load(); a != nil && a.id == id && !a.ready.Swap(true) {
			q.wake()
		}
	}
}

func (q *streamStemsQueue) wake() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (s *Server) runStreamStems(ctx context.Context) {
	svc := s.liveStems
	defer svc.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.streamStems.notify:
		}
		svc.mu.Lock()
		for !svc.closed && s.streamStems.enabled && svc.ctrl.Active() {
			i := svc.nextStreamLocked()
			if i < 0 {
				break
			}
			a, ctrl := svc.feeds[i].stream, svc.ctrl
			a.queued, a.opening = false, true
			svc.mu.Unlock()

			path, allowed := s.streamStemsFile(a)
			svc.mu.Lock()
			if svc.feeds[i].stream != a {
				continue
			}
			frame, owner := a.frame, svc.feeds[i].owner
			var err error
			if path != "" && ctrl.Active() && a.epoch == ctrl.ClearEpoch() {
				svc.mu.Unlock()
				err = ctrl.feedLoad(a.ctx, i+1, path, frame, owner)
				svc.mu.Lock()
				if svc.feeds[i].stream != a {
					continue
				}
			}
			a.opening = false
			if path != "" || !allowed {
				s.streamStems.watching[i].Store(nil)
			}
			switch {
			case !allowed || errors.Is(err, context.Canceled) || a.epoch != ctrl.ClearEpoch() || !ctrl.Active():
				a.stopped = true
			case path == "" || err != nil:
				a.backoff(time.Now(), path == "")
			default:
				svc.feeds[i].path, svc.feeds[i].lastFrame = path, frame
				if a.waiting {
					a.delay = 0
				}
				a.waiting = false
				a.checkAt = time.Now().Add(time.Second)
			}
		}
		svc.mu.Unlock()
	}
}

func (svc *liveStemsService) nextStreamLocked() int {
	next := -1
	for i := range svc.feeds {
		a := svc.feeds[i].stream
		if a == nil || a.stopped || a.opening || a.epoch != svc.ctrl.ClearEpoch() {
			continue
		}
		// Only a cache miss can bypass backoff, never a renderer error.
		if a.ready.Swap(false) && a.waiting {
			a.queued = true
		}
		if a.queued && (next < 0 || a.playing && !svc.feeds[next].stream.playing) {
			next = i
		}
	}
	return next
}

// Only personal sources with a complete local file are eligible. Resolve
// the gateway's own row, not the display path or a third-party stream cache.
// An empty path with allowed=true means the transfer may still be in flight.
func (s *Server) streamStemsFile(a *streamStemsLoad) (path string, allowed bool) {
	if s.tidal == nil || a.ctx.Err() != nil {
		return "", false
	}
	_, ref, ok := s.tidal.loadedRow(a.uri)
	if !ok || a.ctx.Err() != nil {
		return "", false
	}
	t := ref.track
	switch {
	case t.Provider == localProvider && ref.file != "" && ref.drive != "":
		path, _ = localFile(ref)
	case s.jobs != nil && (isNASProvider(t.Provider) || isCloud(t.Provider)):
		if !s.jobs.cloudAllowed(ref.session, t, ref.guest) || a.ctx.Err() != nil {
			return "", false
		}
		path = s.jobs.FileAt(t, ref.gen)
	default:
		return "", false
	}
	if a.ctx.Err() != nil {
		return "", false
	}
	if path == "" || s.along.playing(path) != nil {
		return "", true
	}
	return path, true
}
