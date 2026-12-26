package webui

import (
	"net/http"
	"sync"
)

// How far the Stems Manager is with a list (#549). A list of a large library takes its time on a slow
// drive, and a page that shows nothing meanwhile reads as "there are none".

type stemsLook struct {
	mu      sync.Mutex
	lists   int // being made now
	drive   string
	percent int
}

// stemsLookListed is the share of the way, in percent, that reading the lists of the drives is; the
// songs' files are the rest.
const stemsLookListed = 50.0

// begin counts a list in; the function it returns counts it out.
func (l *stemsLook) begin() func() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lists++; l.lists == 1 {
		l.drive, l.percent = "", 0
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.lists--
	}
}

// part is a share of the way, from..to percent, as a function to be told done of all.
func (l *stemsLook) part(drive string, from, to float64) func(done, of int) {
	return func(done, of int) {
		if of <= 0 {
			return
		}
		p := int(from + (to-from)*float64(min(done, of))/float64(of))
		l.mu.Lock()
		l.drive, l.percent = drive, min(p, 99)
		l.mu.Unlock()
	}
}

// stemsLookGet answers GET /api/stems/look: {looking, drive, percent}. No drive is touched.
func (s *Server) stemsLookGet(w http.ResponseWriter, r *http.Request) {
	l := &s.stemsMgr.look
	l.mu.Lock()
	defer l.mu.Unlock()
	respond(w, map[string]any{"looking": l.lists > 0, "drive": l.drive, "percent": l.percent})
}
