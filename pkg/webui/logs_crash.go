package webui

// The log of an Engine stop nobody asked for (#451). A PRIME 4 G2 restarted or went to update mode
// when its owner opened the search; both log exports missed it, because the copy for the next boot
// was saved 2 minutes after the start, every 10 minutes and at a clean stop only. So stream-sync now
// follows the Engine process (engine_watch_linux.go): half a second after Engine ends it reads the
// newest few thousand lines and, unless the stop was asked for, saves them to their own small file
// on /data. The periodic copy never writes that file, so a later clean copy of the same boot cannot
// replace a crash; the next boot's download shows it as "Last crash", next to "Previous boot".

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

const (
	logCrashFile = "log-crash.txt.gz"
	// One stop's copy: the newest lines before it (about a minute of a busy Engine), small enough
	// to read on a deck in well under a second and to keep two stops (the boot's first and its
	// newest) within the download's section. The redaction every line goes through costs about
	// 0.2 ms a line on a build host core, so the line count is the copy's price.
	logCrashLines       = "--lines=1000"
	logCrashReadLimit   = 1 << 20
	logCrashKernelLines = "--lines=400"
	// The first look at a stop: the newest lines of the units only. A stop systemd or the owner asked
	// for shows there (the guard's line, PID 1's), and costs this instead of a copy's read: about a
	// quarter of a second on a deck core, at every shutdown and every restart from the console.
	logCrashProbeLines = "--lines=200"
	logCrashProbeLimit = 256 << 10
	logCrashEvents     = 40 << 10
	logCrashRecent     = 112 << 10
	// The download's "Last crash" section; the recent log gives up the same amount.
	logCrashLimit = 320 << 10
	// The whole save, read included, whatever stream-sync is doing meanwhile.
	logCrashBudget = 6 * time.Second
	// Copies after the first one of a run come at least this far apart: 1 minute, doubling to 16
	// minutes in a crash loop, back to 1 minute after an hour without a copy. A stop inside the gap
	// is saved when the gap ends.
	logCrashGap      = time.Minute
	logCrashGapMax   = 16 * time.Minute
	logCrashGapReset = time.Hour
	logCrashStopHead = "-- Engine stop "
)

var (
	// journald and PID 1 have the stop's own lines (the guard's exit line, systemd's) a few ms after
	// Engine ends; one more look a second later when there were none at all.
	logCrashSettle = 500 * time.Millisecond
	logCrashRetry  = time.Second
	// Engine's own lines when it ends itself ("Engine quit with reason: UpdateFromUrl"; after its
	// crash handler: "Crash with signal 11", then "Engine quit with reason: SOFT RESET").
	logEngineQuit  = lazyre.New(`Engine quit with reason:? *([A-Za-z][A-Za-z_ ]*)`)
	logGuardQuit   = lazyre.New(`quit reason ([A-Za-z][A-Za-z_ ]*)`)
	logEngineCrash = lazyre.New(`Crash with signal \d+`)
	// The crash copy's directory sync; tests make it fail.
	logSyncDir = syncDir
)

// Quit reasons that are the owner's own doing and come at the end of ordinary use: the deck's
// power-off and controller mode (a clean stop and the copy at stream-sync's stop follow), an
// analytics choice. Every other reason is kept: an update or a reboot nobody asked for is #451.
var logRoutineQuit = map[string]bool{"Poweroff": true, "ControllerMode": true, "AnalyticsChange": true, "FactoryReset": true}

// exitSign is what one line says about how Engine stopped.
type exitSign struct {
	us         int64
	unexpected bool
	rank       int // which of several unexpected lines names the stop: the higher, the more exact
	reason     string
	requested  bool // systemd was asked to stop Engine (its "Stopping" line, the guard's TERM trap)
	stopResult bool // PID 1's line on a main process that ended the way such a stop ends it
	stop       bool // the line by itself says an Engine stop happened (the catch-up after a restart looks for these)
}

// PID 1's lines on engine.service's main process (the stock engine script's loop: the stock unit is
// Type=forking with its PID file, on every family) when it ended the way a requested stop ends it: a
// shell without a TERM trap (the stock script, busybox ash) dies of the signal, which systemd counts as
// clean; a main process that traps TERM (as the guard does) exits 143 (129 and 130 for HUP and INT),
// and "Failed with result 'exit-code'" follows. They are part of the stop only next to a requested-stop
// line; on their own (someone else's SIGTERM) they stay unexpected, and so does every other status and
// result: a crash while stopping, and above all a stop that ended in SIGKILL ('signal' with 9/KILL,
// 'timeout' after the 30 s stop timeout): Engine hung while stopping, which is a copy worth keeping.
// 75: at the start of every second-generation unit the official Engine ends itself with it to make room
// for ours (start_wait in engine_ui_hook.c, #475); mostly systemd's SIGTERM is faster, on a busy unit not.
var logStopResult = lazyre.New(`code=exited, status=(143|130|129|75)/|code=killed, status=(15/TERM|2/INT|1/HUP)\b|Failed with result 'exit-code'`)

// A requested-stop line and PID 1's result line belong to one stop when they are at most this far apart,
// either way round: the main process dies at systemd's SIGTERM, the guard says so once Engine has ended,
// within the stock unit's TimeoutStopSec=30.
const logStopPair = 35 * time.Second

// engineExitSign reads one line of the copy for what it says about an Engine stop.
func engineExitSign(label, unit, msg string) (exitSign, bool) {
	if label == "kernel" {
		if strings.Contains(msg, "Engine") && logKernelEvent.MatchString(msg) {
			return exitSign{unexpected: true, rank: 1, reason: "kernel: " + msg}, true
		}
		return exitSign{}, false
	}
	switch {
	case strings.HasPrefix(msg, "engine-ui-guard: Engine exited with "):
		how := strings.TrimPrefix(msg, "engine-ui-guard: ")
		if strings.HasPrefix(how, "Engine exited with status 7 (USB mode)") {
			return exitSign{stop: true}, true
		}
		if m := logGuardQuit.FindStringSubmatch(how); m != nil && logRoutineQuit[strings.TrimSpace(m[1])] {
			return exitSign{stop: true}, true
		}
		return exitSign{unexpected: true, rank: 4, reason: how, stop: true}, true
	case strings.HasPrefix(msg, "engine-ui-guard: Engine stopped by its service"):
		return exitSign{requested: true, stop: true}, true
	case strings.HasPrefix(msg, "engine-ui-hook: start: EngineX is ready, the official Engine makes room"):
		return exitSign{requested: true}, true
	case strings.HasPrefix(msg, "engine-ui-guard: no main view"):
		return exitSign{unexpected: true, rank: 3, reason: strings.TrimPrefix(msg, "engine-ui-guard: "), stop: true}, true
	case label == "systemd" && unit == "engine.service":
		switch {
		case strings.Contains(msg, "Main process exited") && strings.HasSuffix(msg, "(success)"):
			// PID 1 at debug level on a main process it counts as clean: "Main process exited,
			// code=killed, status=15/TERM (success)" at every requested stop (the deck's systemd 255).
			return exitSign{}, true
		case strings.Contains(msg, "Main process exited"), strings.Contains(msg, "Failed with result"):
			return exitSign{unexpected: true, rank: 2, reason: "systemd: " + msg, stopResult: logStopResult.MatchString(msg)}, true
		case strings.Contains(msg, "Killing process ") && (strings.Contains(msg, "with signal SIGKILL") || strings.Contains(msg, "with signal SIGABRT")):
			// The stop timed out (or the watchdog fired) and PID 1 kills what is left, Engine first among
			// it: logged before the kill, so a copy read just after Engine's end sees it even when "Failed
			// with result 'timeout'" comes later, after the unit's stop hooks.
			return exitSign{unexpected: true, rank: 3, reason: "systemd: " + msg, stop: true}, true
		case strings.Contains(msg, "timed out. Killing"), strings.Contains(msg, "timed out. Terminating"):
			return exitSign{unexpected: true, rank: 2, reason: "systemd: " + msg, stop: true}, true
		case strings.HasPrefix(msg, "Stopping "):
			return exitSign{requested: true}, true
		case strings.HasPrefix(msg, "Stopped "), strings.Contains(msg, "Deactivated successfully"):
			return exitSign{}, true
		}
	case unit == "engine.service" && label != "systemd" && strings.Contains(msg, "quit with reason"):
		if m := logEngineQuit.FindStringSubmatch(msg); m != nil {
			why := strings.TrimSpace(m[1])
			if logRoutineQuit[why] {
				return exitSign{stop: true}, true
			}
			return exitSign{unexpected: true, rank: 2, reason: "Engine quit with reason " + why, stop: true}, true
		}
	case unit == "engine.service" && label != "systemd" && strings.Contains(msg, "Crash with signal"):
		if m := logEngineCrash.FindString(msg); m != "" {
			return exitSign{unexpected: true, rank: 3, reason: "Engine: " + m, stop: true}, true
		}
	}
	return exitSign{}, false
}

// stopVerdict says how the Engine that started at sinceUS stopped: any unexpected line wins over a
// requested stop (systemd's restart of a crashed unit logs "Stopped" too), except PID 1's result
// lines of that requested stop itself; found is false when no line says anything.
func (x *logExport) stopVerdict(sinceUS int64) (reason string, unexpected, found bool) {
	var requested []int64
	for _, sg := range x.signs {
		if sg.us >= sinceUS && sg.requested {
			requested = append(requested, sg.us)
		}
	}
	best := exitSign{rank: -1}
	for _, sg := range x.signs {
		if sg.us < sinceUS {
			continue
		}
		found = true
		if sg.stopResult && nearAny(requested, sg.us, logStopPair.Microseconds()) {
			continue
		}
		if sg.unexpected && (sg.rank > best.rank || sg.rank == best.rank && sg.us > best.us) {
			best = sg
		}
	}
	if best.rank >= 0 {
		return best.reason, true, true
	}
	return "", false, found
}

func nearAny(times []int64, us, within int64) bool {
	for _, t := range times {
		if t-us <= within && us-t <= within {
			return true
		}
	}
	return false
}

// crashPacer spaces the crash copies of one stream-sync run.
type crashPacer struct {
	gap  time.Duration
	last time.Time
}

// wait is how long a copy must still wait at now.
func (p *crashPacer) wait(now time.Time) time.Duration {
	if p.last.IsZero() || now.Sub(p.last) >= logCrashGapReset {
		return 0
	}
	if d := p.last.Add(p.gap).Sub(now); d > 0 {
		return d
	}
	return 0
}

func (p *crashPacer) saved(now time.Time) {
	switch {
	case p.last.IsZero() || now.Sub(p.last) >= logCrashGapReset:
		p.gap = logCrashGap
	case p.gap < logCrashGapMax:
		p.gap = min(2*p.gap, logCrashGapMax)
	}
	p.last = now
}

// logCopySpaceErr says why no copy can be written; checked before anything is read.
func logCopySpaceErr(dir string) error {
	free, _, ro, err := logSnapshotSpace(dir)
	switch {
	case err != nil:
		return nil // statfs failed: the write itself will tell
	case ro:
		return errors.New("/data is read-only")
	case free < logSnapshotMinFree:
		return errors.New("not enough free space for the log copy")
	}
	return nil
}

// saveCrashCopy reads the lines before an Engine stop and keeps them unless the stop was asked for.
// deferred: the stop came inside the pacer's gap (or before stream-sync's restart) and is saved now;
// the read ends at the stop.
func (s *Server) saveCrashCopy(ctx context.Context, stop engineStop, deferred bool) (saved bool, reason string, err error) {
	saved, reason, _, err = s.saveCrashCopyAt(ctx, stop, deferred)
	return saved, reason, err
}

// saveCrashCopyAt is saveCrashCopy that also says the newest journal place its reads reached.
func (s *Server) saveCrashCopyAt(ctx context.Context, stop engineStop, deferred bool) (saved bool, reason string, reached journalPos, err error) {
	path := s.logSnapshotPath(logCrashFile)
	if path == "" {
		return false, "", reached, nil
	}
	if err := logCopySpaceErr(filepath.Dir(path)); err != nil {
		return false, "", reached, err
	}
	// A stop known only from the guard's record, which a copy saved since then already holds (the
	// record stays until Engine starts again; stream-sync may have restarted meanwhile).
	if stop.FromRecord {
		if st, err := os.Stat(path); err == nil && !st.ModTime().Before(stop.At) {
			return false, "", reached, nil
		}
	}
	since := stop.Started.Add(-2 * time.Second)
	if stop.Started.IsZero() {
		since = stop.At.Add(-30 * time.Second)
	}
	plan := logReadPlan{lines: logCrashLines, readLimit: logCrashReadLimit, kernelLines: logCrashKernelLines}
	if deferred {
		plan.until = "--until=@" + strconv.FormatInt(stop.At.Add(2*time.Second).Unix(), 10)
	} else if err := sleepCtx(ctx, logCrashSettle); err != nil {
		return false, "", reached, err
	}
	read := func(plan logReadPlan) (*logExport, error) {
		x := newLogExport(s.cfg.AccessToken, logCrashEvents, logCrashRecent)
		if err := x.collectPlan(ctx, plan); err != nil && x.read == 0 {
			return nil, err
		}
		if p := x.pos[fromUnits]; p.set() && (!reached.set() || p.mono > reached.mono) {
			reached = p
		}
		return x, nil
	}
	if !deferred {
		if p, err := read(logReadPlan{lines: logCrashProbeLines, readLimit: logCrashProbeLimit}); err == nil {
			if _, unexpected, found := p.stopVerdict(since.UnixMicro()); found && !unexpected {
				return false, "", reached, nil // a stop systemd or the owner asked for
			}
		}
	}
	x, err := read(plan)
	if err != nil {
		return false, "", reached, err
	}
	reason, unexpected, found := x.stopVerdict(since.UnixMicro())
	if !found && !deferred && sleepCtx(ctx, logCrashRetry) == nil {
		if x2, err := read(plan); err == nil {
			x = x2
			reason, unexpected, found = x.stopVerdict(since.UnixMicro())
		}
	}
	if found && !unexpected {
		return false, "", reached, nil // a stop systemd or the owner asked for
	}
	if !found {
		reason = "Engine stopped; no exit line in the journal"
	}
	boot := currentBootID()
	var block bytes.Buffer
	fmt.Fprintf(&block, "%sat %s: %s --\n", logCrashStopHead, logTime(stop.At.UnixMicro()), oneLine(redactLog(reason, s.cfg.AccessToken)))
	block.WriteString(x.summary(s.logAbout(), boot))
	block.WriteString("-- Events (newest first) --\n")
	block.Write(x.events.bytes())
	block.WriteString("-- Log (newest first) --\n")
	block.Write(x.recent.bytes())
	// A crash loop keeps the boot's first stop: the newest lines no longer reach back to it.
	stops, first := 1, []byte(nil)
	if old, err := readLogSnapshot(path); err == nil {
		if ob, _ := snapshotBoot(old); ob == boot {
			stops, first = crashStops(old)+1, firstCrashBlock(old)
		}
	}
	var text bytes.Buffer
	fmt.Fprintf(&text, "# enginex-log-crash boot=%s saved=%s version=%s stops=%d\n", boot, time.Now().UTC().Format(time.RFC3339), s.installedVersion(), stops)
	text.Write(block.Bytes())
	if len(first) > 0 {
		text.Write(first)
	}
	var gz bytes.Buffer
	z, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	z.Write(text.Bytes())
	z.Close()
	dir := filepath.Dir(path)
	if err := writeAtomicTemp(dir, ".log-crash-*", path, gz.Bytes(), 0o600); err != nil {
		return false, reason, reached, err
	}
	// The rename reaches the disk now, not at the file system's next commit: a hard reset may follow.
	// A copy whose rename may not survive one is not reported as saved.
	if err := logSyncDir(dir); err != nil {
		return false, reason, reached, fmt.Errorf("crash copy written but not made durable: %w", err)
	}
	return true, reason, reached, nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func crashStops(text []byte) int {
	line, _, _ := bytes.Cut(text, []byte("\n"))
	for _, f := range strings.Fields(string(line)) {
		if v, ok := strings.CutPrefix(f, "stops="); ok {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
	}
	return 1
}

// firstCrashBlock is the oldest stop a crash copy holds: its last block.
func firstCrashBlock(text []byte) []byte {
	if i := bytes.LastIndex(text, []byte("\n"+logCrashStopHead)); i >= 0 {
		return text[i+1:]
	}
	return nil
}

// lastCrashLog is the newest crash copy (this boot's or an earlier one's) without its first line.
func (s *Server) lastCrashLog() (text []byte, label string) {
	path := s.logSnapshotPath(logCrashFile)
	if path == "" {
		return nil, ""
	}
	b, err := readLogSnapshot(path)
	if err != nil {
		return nil, ""
	}
	boot, saved := snapshotBoot(b)
	_, rest, ok := bytes.Cut(b, []byte("\n"))
	if !ok || boot == "" {
		return nil, ""
	}
	when := "an earlier boot"
	if boot == currentBootID() {
		when = "this boot"
	}
	n := crashStops(b)
	stops := "1 Engine stop"
	if n > 1 {
		stops = fmt.Sprintf("%d Engine stops, the newest and the boot's first shown", n)
	}
	return rest, fmt.Sprintf("saved %s, %s, %s", orNone(saved), when, stops)
}

// dropStaleLogTemps removes the half-written copies a power cut left; nothing writes them while
// stream-sync starts.
func (s *Server) dropStaleLogTemps() {
	for _, pattern := range []string{".log-crash-*", ".log-snapshot-*"} {
		if p := s.logSnapshotPath(pattern); p != "" {
			matches, _ := filepath.Glob(p)
			for _, m := range matches {
				os.Remove(m)
			}
		}
	}
}

// cutAtLine keeps at most limit bytes of text, ending at the end of a line.
func cutAtLine(text []byte, limit int) []byte {
	if len(text) <= limit {
		return text
	}
	text = text[:limit]
	if i := bytes.LastIndexByte(text, '\n'); i >= 0 {
		return text[:i+1]
	}
	return text
}
