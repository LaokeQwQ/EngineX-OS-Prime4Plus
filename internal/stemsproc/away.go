package stemsproc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// A computer that makes Stems is not always there: it naps, its Wi-Fi drops out, it is still busy with the song before (#576). The deck
// used to separate the song, or the rest of it, itself at once, in basic quality, and whoever had 300 songs made over night found most
// of them that way. Now a song waits:
//   - one from a list of the Stems Manager as long as it takes, when the DJ chose a computer, a server or High quality, which the deck
//     cannot make. The Web Console says what it waits for; whoever sets "On Deck" there gets the rest made here at once;
//   - any other song a minute, and only once it has begun: a DJ who taps Stems in a set wants them soon.

const (
	awayTry      = 3 * time.Second
	awayAnySong  = time.Minute
	awayAnyList  = 3 * time.Minute
	awayThisList = 12 * time.Hour // nobody came back to look
)

// away waits for a renderer on behalf of one song.
type away struct {
	getenv func(string) string
	list   string // stems.ListMark: there while songs of a list are made
	told   string // stems.AwayNote: what the Web Console shows
	who    string // the renderer's name, as far as it is known
	every  time.Duration
	noted  bool // the note is there
	said   bool // the journal has the reason
}

func newAway(getenv func(string) string) *away {
	return &away{getenv: getenv, list: stems.ListMark, told: stems.AwayNote, every: awayTry}
}

// needed reports whether the DJ chose something that the deck itself is no replacement for.
func (a *away) needed() bool {
	switch readStemsTarget(a.getenv) {
	case stemsTargetLAN, stemsTargetServer:
		return true
	case stemsTargetLocal:
		return false
	}
	return readStemsQuality(a.getenv) == stems.QualityHigh
}

func (a *away) ofList() bool { return stems.ListMade(a.list) }

// wouldWait reports whether a song that finds no renderer waits for one.
func (a *away) wouldWait() bool { return a.ofList() && a.needed() }

// begin is asked when no renderer is there for a song, and why: wait for one?
func (a *away) begin(gone time.Duration, why error) bool {
	waits := a.wouldWait() && gone < awayThisList
	if waits && !a.said {
		a.said = true
		fmt.Fprintf(os.Stderr, "remote stems: %v; the song waits\n", why)
	}
	return a.note(waits)
}

// more is asked when the renderer is gone in the middle of a song: go on waiting?
func (a *away) more(gone time.Duration) bool {
	most := awayAnySong
	switch {
	case readStemsTarget(a.getenv) == stemsTargetLocal:
		most = 0
	case a.ofList() && a.needed():
		most = awayThisList
	case a.ofList():
		most = awayAnyList
	}
	return a.note(gone < most)
}

// note tells the Web Console, or takes that back.
func (a *away) note(waits bool) bool {
	if waits && !a.noted {
		b, _ := json.Marshal(stems.Away{Since: time.Now().Unix(), Who: a.who, PID: os.Getpid()})
		_ = os.MkdirAll(filepath.Dir(a.told), 0o755)
		a.noted = os.WriteFile(a.told, b, 0o644) == nil
	}
	if !waits {
		a.back()
	}
	return waits
}

func (a *away) back() {
	a.said = false
	if a.noted {
		a.noted = false
		_ = os.Remove(a.told)
	}
}

// pause waits a moment before the next look; false when the song is given up.
func (a *away) pause(ctx context.Context) bool {
	select {
	case <-time.After(a.every):
		return true
	case <-ctx.Done():
		return false
	}
}

// returning is what a song does whose renderer is gone in the middle (stems.WithReturn).
func (a *away) returning(find func(context.Context) (string, bool)) *stems.Return {
	return &stems.Return{Wait: a.more, Find: find, Every: a.every, Back: a.back}
}

// named remembers what the DJ calls the computer: "MacBook-Pro" for "MacBook-Pro.local".
func (a *away) named(host string) {
	if host = strings.TrimSuffix(strings.TrimSpace(host), ".local"); host != "" {
		a.who = host
	}
}

type awayKey struct{}

// withAway lets a song wait for its renderer; without it the deck makes it at once.
func withAway(ctx context.Context, a *away) context.Context {
	return context.WithValue(ctx, awayKey{}, a)
}
