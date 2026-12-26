package prolink

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"sync"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// Where the thread of the beats does not get the ordinary priority the log says so with the reason, once and not with every new link, and the
// beats go out all the same.
func TestALogSaysThatTheBeatsHaveNoPriority(t *testing.T) {
	var said bytes.Buffer
	was := log.Writer()
	log.SetOutput(&said)
	refused, asked := errors.New("operation not permitted"), 0
	punctual, unpunctual = func() error { asked++; return refused }, sync.Once{}
	defer func() {
		log.SetOutput(was)
		punctual, unpunctual = resourceguard.Punctual, sync.Once{}
	}()
	run := func() {
		r := &exportRun{done: make(chan struct{}), beatWake: make(chan struct{}, 1)}
		close(r.done)
		r.wg.Add(1)
		r.beatLoop() // it looks for a beat and ends
	}
	run()
	run()
	if got := said.String(); asked != 2 || strings.Count(got, "no ordinary priority: operation not permitted") != 1 {
		t.Fatalf("asked %d times, the log says %q", asked, got)
	}
	said.Reset()
	refused, unpunctual = nil, sync.Once{}
	if run(); said.Len() > 0 {
		t.Fatalf("it has the priority, and the log says %q", said.String())
	}
}
