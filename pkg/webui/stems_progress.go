package webui

import (
	"slices"
	"time"
)

// How many songs of a run the deck has made Stems of, how many are left, and how long one takes (#576).
// A run is everything that was asked for since the deck last had nothing to do. When a song is finished is
// known from Engine's queue (settleWaiting); a song's time runs from the end of the one before it, or
// from the moment Engine got it when it had nothing else to do.

// stemsPaceOf is how many of the last songs the time of one is the mean of.
const stemsPaceOf = 5

type stemsRun struct {
	done  int
	ended time.Time // of the last song
	took  []time.Duration
}

// stemsProgress is what the page gets beside the requests.
type stemsProgress struct {
	Done        int `json:"done"`
	Left        int `json:"left"`
	SecondsEach int `json:"secondsEach,omitempty"` // 0: none is finished yet
	// SecondsLeft is about how long the whole rest takes when several computers share it (stems_computers.go).
	SecondsLeft int `json:"secondsLeft,omitempty"`
}

// stillToMake counts the songs that are asked for or in Engine's queue. The caller holds st.mu.
func (st *stemsManagerState) stillToMake() (n int) {
	for _, q := range st.reqs {
		if q.Action != stemsActionDelete && (q.Status == "pending" || q.Status == "running") {
			n++
		}
	}
	for _, w := range st.waiting {
		if !w.removing && w.until.IsZero() {
			n++
		}
	}
	return n
}

// beginRun starts a new count when nothing is left of the last one. The caller holds st.mu.
func (st *stemsManagerState) beginRun() {
	if st.stillToMake() == 0 {
		st.run = stemsRun{}
	}
}

// songEnded notes that Engine is through with a song, and whether its Stems are there. The time of one that
// failed says nothing about the others.
func (st *stemsManagerState) songEnded(w stemsWaiting, made bool, now time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	from := w.began
	if st.run.ended.After(from) {
		from = st.run.ended
	}
	st.run.ended = now
	if !made {
		return
	}
	st.run.done++
	if took := now.Sub(from); !from.IsZero() && took > 0 {
		st.run.took = append(st.run.took, took)
		st.run.took = slices.Delete(st.run.took, 0, max(0, len(st.run.took)-stemsPaceOf))
	}
}

// progress is nil when nothing is being made. The caller holds st.mu.
func (st *stemsManagerState) progress() *stemsProgress {
	p := stemsProgress{Done: st.run.done, Left: st.stillToMake()}
	if p.Left == 0 {
		return nil
	}
	if n := len(st.run.took); n > 0 {
		var sum time.Duration
		for _, d := range st.run.took {
			sum += d
		}
		p.SecondsEach = max(1, int((sum/time.Duration(n)).Round(time.Second)/time.Second))
	}
	return &p
}
