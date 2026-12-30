package webui

// Comparing a copy with Stems with the stream by listening to both (#470) takes seconds on a unit. The deck that asks for the copy has the
// stream on it and may be started any moment, and a started deck gets no Stems at all: the answer does not wait. One pair at a time is
// heard, behind the decks, and what was heard of a pair is kept, so that the next load of it has the answer and no pair is decoded twice.

import (
	"context"
	"crypto/sha1"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

var (
	stemsCarryAnswer = 1500 * time.Millisecond // how long stems/local waits for the carry, in all
	stemsEarLimit    = 10 * time.Minute        // a comparison that takes longer is left for another load
	stemsEarPoll     = 250 * time.Millisecond  // how often it looks whether a deck loads
)

const (
	stemsEarWaiting = 8   // pairs that may wait their turn
	stemsEarKept    = 256 // pairs whose answer is kept
)

type stemsEar struct {
	mu      sync.Mutex
	pairs   map[string]*stemsVerdict
	turn    chan struct{} // one comparison at a time
	waiting int
	running sync.WaitGroup
}

// stemsVerdict is what is known of a pair. sound and err are there once done is closed.
type stemsVerdict struct {
	done  chan struct{}
	files string // candidates matter only for a refusal
	sound stemsSound
	err   error
}

// A successful comparison belongs to the prepared row and its copy, even
// after other downloads have taken the stream's place on disk.
func stemsPairKey(source perfRow, copyPath string) string {
	return fmt.Sprintf("%s:%d:%x:%d", source.uuid, source.id, sha1.Sum(source.track), source.bytes.Int64) + stemsFileKey([]string{copyPath})
}

func stemsFileKey(files []string) string {
	key := ""
	for _, path := range files {
		if st, err := os.Stat(path); err == nil {
			key += fmt.Sprintf("\x00%s\x00%d:%d", path, st.Size(), st.ModTime().UnixNano())
		}
	}
	return key
}

// close waits for a comparison in progress, which s.closed has ended. Under the lock first: whoever was about to start one has either
// seen s.closed or is counted by then.
func (e *stemsEar) close() {
	e.mu.Lock()
	e.mu.Unlock() //nolint:staticcheck // the order is what is wanted
	e.running.Wait()
}

func (e *stemsEar) keep(key string, v *stemsVerdict) {
	if e.pairs == nil {
		e.pairs = map[string]*stemsVerdict{}
	}
	if len(e.pairs) >= stemsEarKept {
		for k, old := range e.pairs {
			select {
			case <-old.done:
				delete(e.pairs, k)
			default:
			}
		}
	}
	e.pairs[key] = v
}

// refused notes a pair that was turned down without listening, and says whether that is news (a line in the log).
func (e *stemsEar) refused(key string, err error) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, known := e.pairs[key]; known {
		return false
	}
	v := &stemsVerdict{done: make(chan struct{}), err: err}
	close(v.done)
	e.keep(key, v)
	return true
}

// compareByEar is the verdict on the pair key, there already or still to come from compare; nil: too many pairs wait.
func (s *Server) compareByEar(key, files string, compare func(context.Context, analyzer.Ticker) (stemsSound, error)) *stemsVerdict {
	e := &s.stemsEar
	e.mu.Lock()
	defer e.mu.Unlock()
	if v := e.pairs[key]; v != nil {
		select {
		case <-v.done:
			if v.err == nil || v.files == files {
				return v
			}
		default:
			return v
		}
	}
	if e.waiting >= stemsEarWaiting {
		return nil
	}
	select {
	case <-s.closed:
		return nil
	default:
	}
	if e.turn == nil {
		e.turn = make(chan struct{}, 1)
	}
	v := &stemsVerdict{done: make(chan struct{}), files: files}
	e.keep(key, v)
	e.waiting++
	e.running.Add(1)
	go s.hearPair(key, v, compare)
	return v
}

// hearPair runs compare on the thread the service's other background decoding uses (CPU 3, SCHED_IDLE, idle I/O, paced).
func (s *Server) hearPair(key string, v *stemsVerdict, compare func(context.Context, analyzer.Ticker) (stemsSound, error)) {
	e := &s.stemsEar
	defer e.running.Done()
	ctx, cancel := context.WithTimeout(context.Background(), stemsEarLimit)
	defer cancel()
	go func() {
		select {
		case <-s.closed:
			cancel()
		case <-ctx.Done():
		}
	}()
	var ran error
	select {
	case e.turn <- struct{}{}:
		guard := resourceguard.New(resourceguard.DefaultConfig())
		if s.jobs != nil && s.jobs.p.Guard != nil {
			guard = s.jobs.p.Guard
		}
		ran = guard.Run(ctx, func(t *resourceguard.Throttle) error {
			t.SetHold(s.holdForDecks())
			v.sound, v.err = compare(ctx, t)
			return nil
		})
		<-e.turn
	case <-ctx.Done():
	}
	e.mu.Lock()
	e.waiting--
	// Given up, or never run: nothing was heard, so a later load asks again.
	if failed := ran; failed != nil || ctx.Err() != nil {
		if failed == nil {
			failed = ctx.Err()
		}
		v.err = failed
		delete(e.pairs, key)
		log.Printf("stream-sync: stems cues: the comparison was given up: %v", failed)
	} else if v.err != nil {
		log.Printf("stream-sync: stems cues: not carried over: %v", v.err)
	}
	e.mu.Unlock()
	close(v.done)
}

// holdForDecks keeps a comparison waiting while a deck loads or the screen is browsed, as the loudness jobs a load asks for do; behind a
// deck that plays it goes on, at SCHED_IDLE.
func (s *Server) holdForDecks() func(context.Context) error {
	var looked time.Time
	return func(ctx context.Context) error {
		if time.Since(looked) < stemsEarPoll {
			return nil
		}
		for {
			if _, loading := s.deckBusy(""); !loading && !s.uiBusy() {
				looked = time.Now()
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(stemsEarPoll):
			}
		}
	}
}
