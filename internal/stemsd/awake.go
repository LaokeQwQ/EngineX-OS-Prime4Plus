package stemsd

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// A computer that nobody touches goes to sleep after a few minutes, also in the middle of a song (#576). The deck then hears nothing,
// gives up after two minutes and separates the rest itself in basic quality; the songs after that find no computer at all. One log had
// nine such songs among twelve. So the system is asked to stay awake from the start of a song until awakeAfter behind the last one:
// that long a deck needs at the most between two songs of a list. The screen may go dark, and a closed lid, an empty battery and the
// user's own "Sleep" still win.
const awakeAfter = 5 * time.Minute

// awake holds the system's sleep off while songs are made.
type awake struct {
	hold  func() (release func(), err error) // the system's own way (holdAwake)
	after time.Duration
	log   io.Writer

	mu      sync.Mutex
	songs   int
	release func()
	timer   *time.Timer
	said    bool
}

func newAwake(log io.Writer) *awake { return &awake{hold: holdAwake, after: awakeAfter, log: log} }

// working is told that a song begins; the caller calls done, once, when it ends.
func (a *awake) working() (done func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.songs++
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
	if a.release == nil {
		release, err := a.hold()
		if err == nil {
			a.release = release
		}
		if !a.said { // once: it is the same with every song
			a.said = true
			if err != nil {
				fmt.Fprintf(a.log, "enginex-stemsd: this computer may go to sleep in the middle of a song (%v): switch that off in its power settings while a deck makes Stems\n", err)
			} else {
				fmt.Fprintln(a.log, "enginex-stemsd: this computer does not go to sleep by itself while it makes Stems")
			}
		}
	}
	return sync.OnceFunc(a.done)
}

func (a *awake) done() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.songs--; a.songs > 0 || a.release == nil {
		return
	}
	var t *time.Timer
	t = time.AfterFunc(a.after, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.timer == t { // no song since
			a.letGo()
		}
	})
	a.timer = t
}

// letGo lets the system sleep again. The caller holds a.mu.
func (a *awake) letGo() {
	a.timer = nil
	if a.release != nil {
		a.release()
		a.release = nil
	}
}

func (a *awake) close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.timer != nil {
		a.timer.Stop()
	}
	a.letGo()
}
