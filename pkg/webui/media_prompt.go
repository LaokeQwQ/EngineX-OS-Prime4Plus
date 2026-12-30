package webui

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

const (
	mediaPromptDefaultTimeout = 10 * time.Second
	mediaPromptWaitHold       = 25 * time.Second
	mediaPromptWaiterGrace    = 5 * time.Second
	// The mount hook gives up on an answer after 12 s (MEDIA_PROMPT_TIMEOUT_MS) and mounts the
	// drive. A question must not stand, nor promise time, for longer than that.
	mediaPromptHookWait = 11500 * time.Millisecond
	mediaPromptTooShort = 2 * time.Second // nobody reads and answers a question in less
)

// mediaPromptView is the JSON payload handed to the deck UI when an insert-time
// read-only choice is waiting.
type mediaPromptView struct {
	ID        string `json:"id"`
	Drive     string `json:"drive"`
	Last      string `json:"last"` // what the DJ answered for this drive before, and what it gets when nobody answers now
	TimeoutMs int    `json:"timeoutMs"`
}

type mediaPromptEntry struct {
	id     string
	drive  string
	last   string
	asked  time.Time   // when the mount hook asked
	until  time.Time   // when the drive goes in without an answer; set once the question is up
	late   bool        // its turn came when the hook had next to no time left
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

// showLocked puts a question up for as long as it can be answered: the hook of a drive that
// went in together with another has waited since then, and does not wait longer for its turn.
func (b *mediaPromptBroker) showLocked(e *mediaPromptEntry) {
	now := time.Now()
	e.until = now.Add(b.promptTimeout())
	if end := e.asked.Add(mediaPromptHookWait); end.Before(e.until) {
		e.until = end
		if e.late = end.Sub(now) < mediaPromptTooShort; e.late {
			b.signalLocked()
			return
		}
	}
	b.active = e
	b.signalLocked()
}

func (b *mediaPromptBroker) advanceLocked() {
	for b.active == nil && len(b.queue) > 0 {
		e := b.queue[0]
		b.queue = b.queue[1:]
		b.showLocked(e)
	}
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
// or closed fires. Without an answer the drive gets last, what the DJ answered for
// it before (edisksd-hook keeps that, #466): at once when no deck UI waiter is
// active, so early boot mounts are never delayed.
func (b *mediaPromptBroker) ask(ctx context.Context, closed <-chan struct{}, drive, last string) (choice, reason string) {
	b.mu.Lock()
	if !b.waiterAliveLocked(time.Now()) {
		b.mu.Unlock()
		return last, "no-ui"
	}
	if b.seq == 0 { // a page that still shows a question from before a restart must not answer another drive's
		b.seq = uint64(time.Now().UnixNano())
	}
	b.seq++
	e := &mediaPromptEntry{
		id:     "mp-" + strconv.FormatUint(b.seq, 10),
		drive:  drive,
		last:   last,
		asked:  time.Now(),
		choice: make(chan string, 1),
	}
	if b.active == nil {
		b.showLocked(e)
	} else {
		b.queue = append(b.queue, e)
	}
	b.mu.Unlock()

	// Wait until this entry becomes active; its display window starts then (showLocked).
	var until time.Time
	for {
		b.mu.Lock()
		late := e.late
		until = e.until
		ch := b.notifyChLocked()
		b.mu.Unlock()
		if late {
			return last, "timeout"
		}
		if !until.IsZero() {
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
			return last, "canceled"
		case <-closed:
			b.mu.Lock()
			b.removeLocked(e)
			b.mu.Unlock()
			return last, "closed"
		}
	}

	timer := time.NewTimer(time.Until(until))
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
		select {
		case c := <-e.choice: // he answered as the time ran out
			return c, "reply"
		default:
			return last, "timeout"
		}
	case <-ctx.Done():
		b.mu.Lock()
		b.removeLocked(e)
		b.mu.Unlock()
		return last, "canceled"
	case <-closed:
		b.mu.Lock()
		b.removeLocked(e)
		b.mu.Unlock()
		return last, "closed"
	}
}

func (b *mediaPromptBroker) currentViewLocked() *mediaPromptView {
	if b.active == nil {
		return nil
	}
	left := b.promptTimeout() // a page that asks late has only the rest of the time
	if !b.active.until.IsZero() {
		left = max(time.Until(b.active.until), time.Millisecond)
	}
	return &mediaPromptView{ID: b.active.id, Drive: b.active.drive, Last: b.active.last, TimeoutMs: int(left.Milliseconds())}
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
	last := "normal"
	if r.URL.Query().Get("last") == "ro" {
		last = "ro"
	}
	choice, reason := s.mediaPrompt.ask(r.Context(), s.closed, drive, last)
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

// readOnlyDrives names the drives (/media/<name>) in the kernel's list of mounts that are
// mounted read-only. Of two at one place the last lies on top. A line:
// "36 25 8:1 / /media/MY\040USB ro,nosuid shared:1 - vfat /dev/sda1 ro,utf8".
//
// full are those of them that could be written and have no room for their library: the mount hook mounts such a rekordbox
// drive read-only and keeps its library on the unit, but leaves the file system under it writable (edisksd_hook.c, "Full drives").
func readOnlyDrives(mountinfo string) (drives, full []string) {
	readOnly, kept, order := map[string]bool{}, map[string]bool{}, []string{}
	for line := range strings.SplitSeq(mountinfo, "\n") {
		f := strings.Fields(line)
		dash := slices.Index(f, "-")
		if dash < 6 || len(f) < dash+4 {
			continue
		}
		name, ok := strings.CutPrefix(f[4], "/media/")
		if !ok || name == "" || strings.Contains(name, "/") {
			continue
		}
		drive := "/media/" + mountEscape.ReplaceAllStringFunc(name, func(o string) string {
			n, _ := strconv.ParseUint(o[1:], 8, 8)
			return string([]byte{byte(n)})
		})
		if _, seen := readOnly[drive]; !seen {
			order = append(order, drive)
		}
		mount, _, _ := strings.Cut(f[5], ",")
		super, _, _ := strings.Cut(f[dash+3], ",")
		readOnly[drive] = mount == "ro" || super == "ro"
		if fs := f[dash+1]; fs == "vfat" || fs == "exfat" {
			kept[drive] = mount == "ro" && super != "ro"
		}
	}
	drives, full = []string{}, []string{}
	for _, d := range order {
		if readOnly[d] {
			drives = append(drives, d)
			if kept[d] {
				full = append(full, d)
			}
		}
	}
	return drives, full
}

var mountEscape = lazyre.New(`\\[0-3][0-7]{2}`)

// handleMediaReadOnly tells the deck's page which drives are mounted read-only (#466). It asks
// the kernel's list only, never a drive: one that hangs does not hold it up.
func (s *Server) handleMediaReadOnly(w http.ResponseWriter, _ *http.Request) {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	drives, full := readOnlyDrives(string(b))
	respond(w, map[string]any{"drives": drives, "full": full})
}
