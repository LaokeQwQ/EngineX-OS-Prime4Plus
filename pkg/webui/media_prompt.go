package webui

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	mediaPromptDefaultTimeout = 10 * time.Second
	mediaPromptWaitHold       = 25 * time.Second
	mediaPromptWaiterGrace    = 5 * time.Second
)

// mediaPromptView is the JSON payload handed to the deck UI when an insert-time
// read-only choice is waiting.
type mediaPromptView struct {
	ID        string `json:"id"`
	Drive     string `json:"drive"`
	TimeoutMs int    `json:"timeoutMs"`
}

type mediaPromptEntry struct {
	id     string
	drive  string
	choice chan string // buffered 1: "ro" or "normal"
}

// mediaPromptBroker coordinates the insert-time "Use <drive> read-only?" prompt
// between edisksd-hook (POST /v1/enginex/media/prompt) and the deck QML
// (GET /v1/enginex/media/prompt/wait and POST /v1/enginex/media/prompt/reply).
type mediaPromptBroker struct {
	mu         sync.Mutex
	seq        uint64
	active     *mediaPromptEntry
	queue      []*mediaPromptEntry
	waiters    int
	lastWaiter time.Time
	notify     chan struct{} // closed and replaced whenever active changes

	// Test overrides; zero values use the production defaults.
	timeout  time.Duration
	waitHold time.Duration
	grace    time.Duration
}

func (b *mediaPromptBroker) promptTimeout() time.Duration {
	if b.timeout > 0 {
		return b.timeout
	}
	return mediaPromptDefaultTimeout
}

func (b *mediaPromptBroker) holdDuration() time.Duration {
	if b.waitHold > 0 {
		return b.waitHold
	}
	return mediaPromptWaitHold
}

func (b *mediaPromptBroker) graceDuration() time.Duration {
	if b.grace > 0 {
		return b.grace
	}
	return mediaPromptWaiterGrace
}

func (b *mediaPromptBroker) signalLocked() {
	if b.notify != nil {
		close(b.notify)
		b.notify = nil
	}
}

func (b *mediaPromptBroker) notifyChLocked() <-chan struct{} {
	if b.notify == nil {
		b.notify = make(chan struct{})
	}
	return b.notify
}

func (b *mediaPromptBroker) waiterAliveLocked(now time.Time) bool {
	if b.waiters > 0 {
		return true
	}
	return !b.lastWaiter.IsZero() && now.Sub(b.lastWaiter) <= b.graceDuration()
}

func (b *mediaPromptBroker) advanceLocked() {
	if b.active != nil || len(b.queue) == 0 {
		return
	}
	b.active = b.queue[0]
	b.queue = b.queue[1:]
	b.signalLocked()
}

func (b *mediaPromptBroker) removeLocked(e *mediaPromptEntry) {
	if b.active == e {
		b.active = nil
		b.signalLocked()
		b.advanceLocked()
		return
	}
	for i, q := range b.queue {
		if q == e {
			b.queue = append(b.queue[:i], b.queue[i+1:]...)
			return
		}
	}
}

// ask blocks until the deck UI replies, the 10 s timeout elapses, ctx cancels,
// or closed fires. When no deck UI waiter is active it returns "normal" at once
// so early boot mounts are never delayed.
func (b *mediaPromptBroker) ask(ctx context.Context, closed <-chan struct{}, drive string) (choice, reason string) {
	b.mu.Lock()
	if !b.waiterAliveLocked(time.Now()) {
		b.mu.Unlock()
		return "normal", "no-ui"
	}
	b.seq++
	e := &mediaPromptEntry{
		id:     "mp-" + strconv.FormatUint(b.seq, 10),
		drive:  drive,
		choice: make(chan string, 1),
	}
	if b.active == nil {
		b.active = e
		b.signalLocked()
	} else {
		b.queue = append(b.queue, e)
	}
	b.mu.Unlock()

	// Wait until this entry becomes active before starting its 10 s display window,
	// so two simultaneous inserts each get a full 10 s popup.
	for {
		b.mu.Lock()
		isActive := b.active == e
		ch := b.notifyChLocked()
		b.mu.Unlock()
		if isActive {
			break
		}
		select {
		case c := <-e.choice:
			b.mu.Lock()
			b.removeLocked(e)
			b.mu.Unlock()
			return c, "reply"
		case <-ch:
		case <-ctx.Done():
			b.mu.Lock()
			b.removeLocked(e)
			b.mu.Unlock()
			return "normal", "canceled"
		case <-closed:
			b.mu.Lock()
			b.removeLocked(e)
			b.mu.Unlock()
			return "normal", "closed"
		}
	}

	timer := time.NewTimer(b.promptTimeout())
	defer timer.Stop()
	select {
	case c := <-e.choice:
		b.mu.Lock()
		b.removeLocked(e)
		b.mu.Unlock()
		return c, "reply"
	case <-timer.C:
		b.mu.Lock()
		b.removeLocked(e)
		b.mu.Unlock()
		return "normal", "timeout"
	case <-ctx.Done():
		b.mu.Lock()
		b.removeLocked(e)
		b.mu.Unlock()
		return "normal", "canceled"
	case <-closed:
		b.mu.Lock()
		b.removeLocked(e)
		b.mu.Unlock()
		return "normal", "closed"
	}
}

func (b *mediaPromptBroker) currentViewLocked() *mediaPromptView {
	if b.active == nil {
		return nil
	}
	return &mediaPromptView{
		ID:        b.active.id,
		Drive:     b.active.drive,
		TimeoutMs: int(b.promptTimeout().Milliseconds()),
	}
}

func (b *mediaPromptBroker) wait(ctx context.Context, closed <-chan struct{}, seen string) *mediaPromptView {
	b.mu.Lock()
	b.waiters++
	b.lastWaiter = time.Now()
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.waiters--
		b.lastWaiter = time.Now()
		b.mu.Unlock()
	}()

	hold := time.NewTimer(b.holdDuration())
	defer hold.Stop()
	for {
		b.mu.Lock()
		view := b.currentViewLocked()
		curID := ""
		if view != nil {
			curID = view.ID
		}
		if curID != seen {
			b.mu.Unlock()
			return view
		}
		ch := b.notifyChLocked()
		b.mu.Unlock()
		select {
		case <-ch:
		case <-hold.C:
			b.mu.Lock()
			view := b.currentViewLocked()
			b.mu.Unlock()
			return view
		case <-ctx.Done():
			return nil
		case <-closed:
			return nil
		}
	}
}

func (b *mediaPromptBroker) reply(id, choice string) bool {
	if choice != "ro" && choice != "normal" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var target *mediaPromptEntry
	if b.active != nil && b.active.id == id {
		target = b.active
	} else {
		for _, q := range b.queue {
			if q.id == id {
				target = q
				break
			}
		}
	}
	if target == nil {
		return false
	}
	select {
	case target.choice <- choice:
	default:
	}
	b.removeLocked(target)
	return true
}

func (s *Server) handleMediaPrompt(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		fail(w, http.StatusForbidden, errors.New("cross-origin request refused"))
		return
	}
	drive := strings.TrimSpace(r.URL.Query().Get("drive"))
	if drive == "" || len(drive) > 255 || strings.ContainsAny(drive, "/\\\r\n\x00") {
		fail(w, http.StatusBadRequest, errors.New("invalid drive name"))
		return
	}
	// Honor the live setting if it already moved away from "ask".
	s.uiMu.Lock()
	mode := s.loadUI().ReadOnlyMedia
	s.uiMu.Unlock()
	switch mode {
	case "always":
		respond(w, map[string]any{"choice": "ro", "reason": "setting"})
		return
	case "normal":
		respond(w, map[string]any{"choice": "normal", "reason": "setting"})
		return
	}
	choice, reason := s.mediaPrompt.ask(r.Context(), s.closed, drive)
	respond(w, map[string]any{"choice": choice, "reason": reason})
}

func (s *Server) handleMediaPromptWait(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		fail(w, http.StatusForbidden, errors.New("cross-origin request refused"))
		return
	}
	seen := strings.TrimSpace(r.URL.Query().Get("seen"))
	view := s.mediaPrompt.wait(r.Context(), s.closed, seen)
	respond(w, map[string]any{"prompt": view})
}

func (s *Server) handleMediaPromptReply(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		fail(w, http.StatusForbidden, errors.New("cross-origin request refused"))
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	choice := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("choice")))
	if id == "" || (choice != "ro" && choice != "normal") {
		fail(w, http.StatusBadRequest, errors.New("invalid prompt reply"))
		return
	}
	accepted := s.mediaPrompt.reply(id, choice)
	respond(w, map[string]any{"ok": accepted, "choice": choice})
}
