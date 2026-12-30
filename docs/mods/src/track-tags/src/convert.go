package main

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// The tag converter's runs: saving many comments through EngineX, one at a time, each only if the comment is still the
// one shown. Every change is written to a log in the mod's settings folder, and a run can be undone from that log.

// convItem is one track the conversion would change.
type convItem struct {
	Drive  string `json:"drive"`
	ID     int64  `json:"id"`
	Path   string `json:"path"` // from the drive's root
	Title  string `json:"title"`
	Artist string `json:"artist"`
	From   string `json:"from"`
	To     string `json:"to"`
	Word   string `json:"word"`
	Color  string `json:"color"`
	Sure   bool   `json:"sure"`
	Status string `json:"status,omitempty"` // in a log: "saved", "undone", or why it was skipped
}

const convMaxItems = 20000

// convJob is a conversion (or the undo of one) running in the background, one at a time.
type convJob struct {
	Running bool       `json:"running"`
	Undo    bool       `json:"undo"`
	Total   int        `json:"total"`
	Done    int        `json:"done"`
	Saved   int        `json:"saved"`
	Skipped int        `json:"skipped"`
	Errors  []string   `json:"errors"`
	Log     string     `json:"log"`
	Stopped bool       `json:"stopped"`
	stop    bool       // asked to stop
	items   []convItem // the log's entries
}

// convLog is a conversion log file in the settings folder.
type convLog struct {
	At    int64      `json:"at"`
	What  string     `json:"what,omitempty"` // 0.19.0: "peak → #peak"
	Items []convItem `json:"items"`
}

func convLogName(name string) bool {
	return strings.HasPrefix(name, "convert-") && strings.HasSuffix(name, ".json") && !strings.ContainsAny(name, `/\`)
}

// convLogs: the newest logs first, with how many of their changes are saved (and not undone).
func (s *state) convLogs() []map[string]any {
	entries, _ := os.ReadDir(s.dir)
	var out []map[string]any
	for i := len(entries) - 1; i >= 0 && len(out) < 5; i-- {
		n := entries[i].Name()
		if !convLogName(n) {
			continue
		}
		var lg convLog
		if b, err := os.ReadFile(filepath.Join(s.dir, n)); err != nil || json.Unmarshal(b, &lg) != nil {
			continue
		}
		saved, undone := 0, 0
		for _, it := range lg.Items {
			switch it.Status {
			case "saved":
				saved++
			case "undone":
				undone++
			}
		}
		out = append(out, map[string]any{"name": n, "at": lg.At, "what": lg.What, "saved": saved, "undone": undone})
	}
	return out
}

// convSave saves one track's comment through EngineX, only if its current comment is expect.
// It returns "saved", or why it didn't.
func (s *state) convSave(it convItem, expect, to string) (string, error) {
	t, ok := idIndexTrack(path.Join(mediaRoot(), it.Drive), it.ID)
	if !ok || t.relPath != it.Path {
		return "not in the library any more", nil
	}
	file := DeckRow{Path: path.Join(mediaRoot(), it.Drive, it.Path)}
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	if why := s.rbLocked(file, cfg); why != "" {
		return "came from rekordbox (read-only)", nil
	}
	s.colourMu.Lock()
	defer s.colourMu.Unlock()
	tg, err := resolveTarget(file, it.ID)
	if err != nil {
		return "", err
	}
	if tg.Comment != expect {
		return "changed meanwhile", nil
	}
	pending, err := saveToTarget(tg, file, to)
	if errors.Is(err, errImported) {
		return "came from rekordbox (read-only)", nil
	}
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	rev := s.rev
	s.noteSavedLocked(file, fileKey(file), to, pendingKey(file, pending))
	if time.Since(s.bulkAt) < 3*time.Second { // the deck needn't fetch everything again for each of many tracks
		s.rev = rev
	} else {
		s.bulkAt = time.Now()
	}
	s.mu.Unlock()
	return "saved", nil
}

// convRun works through the job's items: converting (from -> to) or undoing (to -> from). Stops at the
// first error that isn't about one track (EngineX away, the stick read-only), so a run doesn't
// hammer a stick that can't take it.
func (s *state) convRun(j *convJob, logPath string, at int64, what string) {
	writeLog := func() {
		s.mu.Lock()
		items := append([]convItem(nil), j.items...)
		s.mu.Unlock()
		_ = writeJSON(logPath, convLog{At: at, What: what, Items: items})
	}
	for i := range j.items {
		s.mu.Lock()
		stop := j.stop
		it := j.items[i]
		s.mu.Unlock()
		if stop {
			s.mu.Lock()
			j.Stopped = true
			s.mu.Unlock()
			break
		}
		if j.Undo && it.Status != "saved" { // not changed by that run (or already undone): nothing to do
			s.mu.Lock()
			j.Done++
			s.mu.Unlock()
			continue
		}
		var st string
		var err error
		if j.Undo {
			st, err = s.convSave(it, it.To, it.From)
			if st == "saved" {
				st = "undone"
			}
		} else {
			st, err = s.convSave(it, it.From, it.To)
		}
		s.mu.Lock()
		j.Done++
		switch {
		case err != nil:
			if len(j.Errors) < 50 {
				j.Errors = append(j.Errors, short(it.Title)+": "+err.Error())
			}
		case st == "saved" || st == "undone":
			j.Saved++
			j.items[i].Status = st
		default:
			j.Skipped++
			if !j.Undo { // an undo that couldn't go keeps "saved", so it can be tried again
				j.items[i].Status = st
			}
		}
		fatal := err != nil && (strings.Contains(err.Error(), "read-only") || strings.Contains(err.Error(), "didn't answer"))
		if fatal {
			j.Stopped = true
		}
		s.mu.Unlock()
		if fatal {
			break
		}
		if (i+1)%10 == 0 {
			writeLog()
		}
		time.Sleep(40 * time.Millisecond) // leave the stick and EngineX room for the deck
	}
	writeLog()
	s.mu.Lock()
	s.rev++
	j.Running = false
	s.mu.Unlock()
}

func (s *state) convStatusLocked() map[string]any {
	if s.conv == nil {
		return nil
	}
	j := *s.conv
	j.items = nil
	return map[string]any{"running": j.Running, "undo": j.Undo, "total": j.Total, "done": j.Done, "saved": j.Saved,
		"skipped": j.Skipped, "errors": j.Errors, "log": j.Log, "stopped": j.Stopped}
}
