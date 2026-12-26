package stems

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
)

// The service and the deck's Stems helper tell each other two things in files (#576).
var (
	// ListMark is there while the deck makes songs of a list from the Stems Manager: their Stems wait for the renderer the DJ chose. In it
	// stands the number of the service's process.
	ListMark = "/run/enginex/stems-list"
	// AwayNote is there while a song waits for its renderer.
	AwayNote = "/run/enginex/stems-away.json"
)

// Away says what a song waits for.
type Away struct {
	Since int64  `json:"since"`
	Who   string `json:"who,omitempty"` // the computer's name; empty: it has not been seen yet
	PID   int    `json:"pid"`           // of the helper that waits
}

// WaitsFor returns what a song waits for now, or nil. A note whose helper is gone (Engine gave the song up) says nothing.
func WaitsFor() *Away {
	b, err := os.ReadFile(AwayNote)
	if err != nil {
		return nil
	}
	var a Away
	if json.Unmarshal(b, &a) != nil || !runs(a.PID) {
		return nil
	}
	return &a
}

// ListMade reports whether mark (ListMark) says that a list is being made. A service that ended has no list any more, whatever it left there.
func ListMade(mark string) bool {
	b, err := os.ReadFile(mark)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return err == nil && runs(pid)
}

func runs(pid int) bool {
	if pid <= 0 {
		return false
	}
	_, err := os.Stat("/proc/" + strconv.Itoa(pid))
	return err == nil
}
