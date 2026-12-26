package prolink

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// linkNotes is what our side of the link says to the log (stream-sync's journal, which the Web Console's log download holds): enough to
// see what a player asked and did not get. The same line comes once a minute at most, and no more than linkNotesAMinute altogether, so
// a player that asks again and again cannot fill the log. Never a name, an address or a title.
var linkNotes noteLimit

const (
	linkNoteAgain    = time.Minute
	linkNotesAMinute = 40
)

type noteLimit struct {
	mu    sync.Mutex
	said  map[string]*saidNote
	since time.Time
	count int
}

type saidNote struct {
	at     time.Time
	missed int
}

// take says whether a line may go out now, and how often it came since it did last.
func (l *noteLimit) take(line string, now time.Time) (missed int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.since) >= time.Minute || l.said == nil {
		l.since, l.count = now, 0
		for k, s := range l.said {
			if now.Sub(s.at) >= 10*linkNoteAgain {
				delete(l.said, k)
			}
		}
		if l.said == nil {
			l.said = map[string]*saidNote{}
		}
	}
	if s := l.said[line]; s != nil && now.Sub(s.at) < linkNoteAgain {
		s.missed++
		return 0, false
	}
	if l.count >= linkNotesAMinute {
		return 0, false
	}
	l.count++
	if s := l.said[line]; s != nil {
		missed = s.missed
	}
	l.said[line] = &saidNote{at: now}
	return missed, true
}

func linkNote(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	if missed, ok := linkNotes.take(line, time.Now()); ok {
		if missed > 0 {
			line += fmt.Sprintf(" (and %d times more since)", missed)
		}
		log.Printf("prolink: %s", line)
	}
}

// linkErr is an error without the addresses that a network error carries.
func linkErr(err error) string {
	var op *net.OpError
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "it hung up"
	case errors.As(err, &op):
		if op.Timeout() {
			return "no reply in time"
		}
		return op.Err.Error()
	}
	return err.Error()
}

// unknownForm is when another device on the link last spoke in a way we do not know.
var unknownForm atomic.Int64

func noteUnknownForm() { unknownForm.Store(time.Now().Unix()) }

// UnknownFormAt is when another device last spoke a form of Pro DJ Link that we cannot read, zero if none has since we started. Newer
// players can encrypt what they say (AlphaTheta's notice of December 2026); we cannot join in that, only say so.
func UnknownFormAt() time.Time {
	if at := unknownForm.Load(); at != 0 {
		return time.Unix(at, 0)
	}
	return time.Time{}
}

// noteForm says in the log when a packet on one of the link's ports is none we know the beginning of.
func noteForm(b []byte, port int, near bool) {
	if !near || len(b) < 4 || len(b) >= 10 && string(b[:10]) == magic {
		return
	}
	linkNote("another player speaks a form of Pro DJ Link that EngineX does not know (port %d, %d bytes, first bytes % x)", port, len(b), b[:min(len(b), 12)])
	noteUnknownForm()
}
