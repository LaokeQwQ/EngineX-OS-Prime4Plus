package webui

// Catching up after stream-sync's own restart (#451 re-check). While stream-sync is down (its own
// crash, or a restart after an update: RestartSec=3 plus its start) nothing watches Engine. A crash
// then still leaves the guard's record, but a quit with a reason nobody asked for (Reboot is not the
// only one: SOFT RESET, TestApp, an unknown reason) leaves only journal lines. So stream-sync keeps,
// in /run with the boot id, the journal place of the last line its watcher handled; when it starts
// again in the same boot it reads the journal back to that place (the newest lines only, with a cap)
// and saves the Engine stops it finds there the way the watcher would have: the same read, the same
// verdict, so a requested stop in that window writes nothing.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// The catch-up's read: the newest lines back to the saved place, at most this many and this much
	// (about the same price as one crash copy's read, twice over).
	logCatchUpLines = "--lines=2000"
	logCatchUpLimit = 1 << 20
	// At most this many stops are saved from one catch-up (the newest); lines of one stop come within
	// logStopApart of each other.
	logCatchUpStops = 4
	logStopApart    = 5 * time.Second
	// The verdict of a stop found by the catch-up reads at most this far back (Engine's start is not known).
	logCatchUpVerdict = 30 * time.Second
)

// crashRun is how one crash copy went: saved, skipped (a requested stop) or failed, and the newest
// journal place its reads reached.
type crashRun struct {
	saved  bool
	reason string
	err    error
	took   time.Duration
	pos    journalPos
}

// readWatchPos is the place the last stream-sync of this boot handled up to; false for none (or for
// another boot's).
func readWatchPos(boot string) (journalPos, bool) {
	b, err := os.ReadFile(logWatchPosPath)
	if err != nil || len(b) > 4096 {
		return journalPos{}, false
	}
	var p journalPos
	ok := false
	for _, f := range strings.Fields(string(b)) {
		k, v, _ := strings.Cut(f, "=")
		switch k {
		case "boot":
			ok = v == boot && boot != "" && boot != "unknown"
		case "cursor":
			p.cursor = v
		case "mono":
			p.mono, _ = strconv.ParseInt(v, 10, 64)
		case "realtime":
			p.us, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	return p, ok && p.set()
}

// writeWatchPos keeps p as the place handled up to (RAM; the next boot has its own journal).
func writeWatchPos(boot string, p journalPos) {
	if !p.set() || strings.ContainsAny(p.cursor, " \t\r\n") {
		return
	}
	dir := filepath.Dir(logWatchPosPath)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	line := fmt.Sprintf("boot=%s mono=%d realtime=%d cursor=%s\n", boot, p.mono, p.us, p.cursor)
	_ = writeAtomicTemp(dir, ".log-watch-*", logWatchPosPath, []byte(line), 0o600)
}

// stopTimes are the Engine stops the signs show, oldest first, each at its newest line; at most the
// newest logCatchUpStops.
func stopTimes(signs []exitSign) []int64 {
	var at []int64
	for _, sg := range signs {
		if sg.stop {
			at = append(at, sg.us)
		}
	}
	sort.Slice(at, func(i, j int) bool { return at[i] < at[j] })
	var stops []int64
	for _, us := range at {
		if n := len(stops); n > 0 && us-stops[n-1] <= logStopApart.Microseconds() {
			stops[n-1] = us
			continue
		}
		stops = append(stops, us)
	}
	if len(stops) > logCatchUpStops {
		stops = stops[len(stops)-logCatchUpStops:]
	}
	return stops
}

// catchUpEngineStops saves the Engine stops logged after the place the last stream-sync of this boot
// handled, each as the watcher would have (done hears each one), and returns the place handled now
// plus the times of the stops it went through. With no place of this boot (stream-sync's first start
// of the boot) it reads nothing: the place is now, by the journal's monotonic clock.
func (s *Server) catchUpEngineStops(ctx context.Context, done func(crashRun)) (journalPos, []int64) {
	boot := currentBootID()
	now := journalPos{mono: logMonotonicNow(), us: logSnapshotClock.Now().UnixMicro()}
	prev, ok := readWatchPos(boot)
	if !ok {
		return now, nil
	}
	x := newLogExport(s.cfg.AccessToken, logCrashEvents, logCrashRecent)
	x.stop[fromUnits] = prev
	if err := x.collectPlan(ctx, logReadPlan{lines: logCatchUpLines, readLimit: logCatchUpLimit}); err != nil && x.read == 0 {
		return prev, nil // the journal could not be read: the next start tries again from the same place
	}
	handled := prev
	if p := x.pos[fromUnits]; p.set() {
		handled = p
	}
	stops := stopTimes(x.signs)
	for _, at := range stops {
		since := at - logCatchUpVerdict.Microseconds()
		if prev.us >= since {
			since = prev.us + 1 // only what the last stream-sync did not handle
		}
		// Started is the verdict's start plus the 2 s saveCrashCopy reads before a start.
		stop := engineStop{At: time.UnixMicro(at), Started: time.UnixMicro(since).Add(2 * time.Second)}
		start := time.Now()
		saved, reason, reached, err := s.saveCrashCopyAt(ctx, stop, true)
		done(crashRun{saved: saved, reason: reason, err: err, took: time.Since(start), pos: reached})
	}
	return handled, stops
}
