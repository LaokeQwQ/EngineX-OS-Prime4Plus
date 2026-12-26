package webui

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// A list that computers share runs for hours, and the service may be started again meanwhile (an update of its settings, a fault). The list is kept in the
// unit's memory file system for that: the same songs, the same pins and tokens, checked again before anything happens, and the page goes on with it as if
// nothing had been. After the unit was off nothing of it is left: "Without Stems" shows what is still to do. With Engine making the songs one at a time
// nothing is kept, as before.

func stemsListKept() string {
	return filepath.Join(filepath.Dir(stemsAgainPath), "stems-computers.json")
}

type stemsKeptList struct {
	PID      int                `json:"pid"`
	Epoch    string             `json:"epoch"`
	Done     int                `json:"done"`
	Requests []stemsKeptRequest `json:"requests"`
}

type stemsKeptRequest struct {
	stemsRequest
	Token   string  `json:"token"`
	File    string  `json:"file"`
	Seconds float64 `json:"seconds,omitempty"`
	Engine  bool    `json:"engine,omitempty"`
	Tries   int     `json:"tries,omitempty"`
	Gone    int     `json:"gone,omitempty"`
}

// keepStemsList writes the list down when it has changed since kept, and returns what it wrote. Nothing is left to do: the file goes.
func (s *Server) keepStemsList(kept []byte) []byte {
	st := &s.stemsMgr
	st.mu.Lock()
	l := stemsKeptList{PID: os.Getpid(), Epoch: st.epochLocked(), Done: st.run.done}
	left := false
	for _, q := range st.reqs {
		left = left || stemsForComputers(q) || q.with
		k := stemsKeptRequest{stemsRequest: q, Token: q.token, File: q.outputName, Seconds: q.seconds, Engine: q.engine, Tries: q.tries, Gone: q.gone}
		if q.with {
			k.Status, k.Computer = "pending", ""
		}
		l.Requests = append(l.Requests, k)
	}
	st.mu.Unlock()
	path := stemsListKept()
	if !left {
		if kept != nil {
			os.Remove(path)
		}
		return nil
	}
	b, err := json.Marshal(l)
	if err != nil || bytes.Equal(b, kept) {
		return kept
	}
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil || writeAtomic(filepath.Dir(path), filepath.Base(path), b) != nil {
		return kept
	}
	return b
}

// restoreStemsList takes up the list of the service that ran before.
func (s *Server) restoreStemsList() {
	path := stemsListKept()
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	os.Remove(path) // a list that brings the service down does not do it twice
	var l stemsKeptList
	if json.Unmarshal(b, &l) != nil || l.Epoch == "" || !s.stemsComputersOn() {
		return
	}
	st := &s.stemsMgr
	now := time.Now()
	st.mu.Lock()
	if len(st.reqs) > 0 || st.epoch != "" {
		st.mu.Unlock()
		return
	}
	for _, k := range l.Requests {
		q := k.stemsRequest
		st.seq++
		q.seq, q.token, q.outputName, q.seconds, q.engine, q.tries, q.gone = st.seq, k.Token, k.File, k.Seconds, k.Engine, k.Tries, k.Gone
		if q.Status == "running" { // the deck had it: nobody knows how that ended
			q.Status, q.Reason, q.At = "failed", "no_answer", now.Unix()
		}
		st.reqs = append(st.reqs, q)
	}
	st.epoch, st.run.done = l.Epoch, l.Done
	left := slices.ContainsFunc(st.reqs, stemsForComputers)
	st.mu.Unlock()
	if left {
		log.Printf("stems manager: goes on with a list of %d songs, %d made", len(l.Requests), l.Done)
		s.wakeStemsComputers()
	}
}
