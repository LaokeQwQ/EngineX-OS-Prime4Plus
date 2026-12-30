package webui

// The Web Console's log download (#451). A PRIME 4 G2 owner used the deck for an
// hour, rebooted it and downloaded the log: it covered 2.5 minutes of the new boot,
// ended in "[Log truncated at export limit]" inside the startup flood, and held no
// Engine exit, because
//   - journalctl's full JSON entries (about 1.5 KiB each) filled the 4 MiB read cap
//     after some 2,800 lines;
//   - systemd's own lines about engine.service ("Main process exited, code=killed")
//     carry _SYSTEMD_UNIT=init.scope and were filtered out, kernel lines never read;
//   - the journal lives in RAM on these decks, so the hour before a reboot is gone.
// So one read asks journalctl for the few fields the export prints, every line that
// says what happened (Engine starts and exits, errors, streaming sign-in, Stems,
// analysis) is kept for the whole boot in its own section, repeated lines are
// collapsed, and stream-sync saves a small compressed copy to /data every few
// minutes and when it stops, which the next boot's download includes.

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

const (
	// The fields the export prints or classifies by; __REALTIME_TIMESTAMP, __CURSOR,
	// __MONOTONIC_TIMESTAMP and _BOOT_ID are always printed by journalctl.
	logExportFields = "--output-fields=MESSAGE,_SYSTEMD_UNIT,UNIT,_PID,_TRANSPORT,PRIORITY,SYSLOG_IDENTIFIER"
	// The Engine read: every line of a busy hour fits (about 350 bytes of JSON a line).
	logEngineLines     = "--lines=120000"
	logEngineReadLimit = 48 << 20
	logKernelLines     = "--lines=4000"
	// A second-generation deck's activation (boot-activate.sh, also run by an on-device update
	// from a transient unit) logs under this identifier, including "EngineX OS stays off this boot".
	logActivateIdent   = "enginex-boot-activate"
	logKernelReadLimit = 4 << 20
	// Sections of the download, newest lines first in each.
	logEventsLimit   = 512 << 10
	logPreviousLimit = 384 << 10
	// A message (digits ignored) seen this often in the recent log is counted, not printed.
	logRepeatKeep = 12
	logRepeatList = 12
	// Names of Mods in the header, at most.
	logAboutMods = 20
	// Saved copies of the current boot, for the next boot's download.
	logSnapshotFile      = "log-snapshot.txt.gz"
	logSnapshotPrevious  = "log-snapshot-previous.txt.gz"
	logSnapshotFirst     = 2 * time.Minute
	logSnapshotEvery     = 10 * time.Minute
	logSnapshotFinal     = 5 * time.Second
	logSnapshotEvents    = 160 << 10
	logSnapshotRecent    = 320 << 10
	logSnapshotLines     = "--lines=30000"
	logSnapshotReadLimit = 12 << 20
	logSnapshotMinFree   = 16 << 20
	logSnapshotMaxRead   = 4 << 20
)

// Units whose every line is an event (they are quiet): the guardian, the helpers and boot steps.
var logEventUnits = []string{
	"engine-guardian.service", "enginex-deemixd.service", "enginex-power-profile.service",
	"enginex-perf-tune.service", "enginex-debloat.service", "enginex-data-grow.service",
	"enginex-sd-highspeed.service", "enginex-rkb.service", "enginex-sc6000-touch.service",
	"enginex-start-film.service",
}

var (
	// Engine lines worth keeping for the whole boot. Engine writes everything at the
	// journal's info priority, so the text decides.
	logEngineEvent = lazyre.New(`^(?:Setting up prerequisites|Starting application)` +
		`|^engine-ui-hook: (?:Engine |ALSA one-shot|that gap: |the screen stood still |DVS: Key Lock: |.*\b(?:fail|failed|error|refus|abort|crash|not installed|skipp|unsupported|fallback|safe mode|timed out|timeout))` +
		`|^engine-ui-guard: ` +
		`|^\[[CEF]\] ` +
		`|^\[W\] .*(?:EventError|[Ll]ogout|logged out|Failed|failed|[Ee]rror|[Tt]imeout|crash|abort|denied|refused)` +
		`|EngineX (?:load|stems|offline|status|carrier|boot|connect)` +
		`|OfflineAnalyzer \(\d+\): Analyzed` +
		`|logged in provider|onLoginSucceeded|autoConnectProvider` +
		`|Segmentation fault|Aborted|terminate called|core dumped|SIG(?:SEGV|ABRT|BUS|ILL|KILL)` +
		`|Could not queue DRM page flip` +
		`|^boot-activate: |EngineX OS stays off`)
	logKernelEvent  = lazyre.New(`(?i)segfault|unhandled|out of memory|\boom|killed process|hung_task|blocked for more than|i/o error|ext4-fs (?:error|warning)|mmc\d*:.*(?:error|timeout)|watchdog|panic|bug:|oops|call trace|thermal|throttl|under-?voltage`)
	logRepeatDigits = lazyre.New(`0x[0-9a-fA-F]+|[0-9]+`)
	// Read by the export and the snapshots; a var so tests can point it at a fixture.
	logBootIDPath = "/proc/sys/kernel/random/boot_id"
)

// What KeepLogSnapshots waits with, listens to and writes by; tests replace them.
var (
	logSnapshotClock logClock = realLogClock{}
	// Where stream-sync keeps the journal place of the last line its Engine watcher handled (RAM, this
	// boot only), for the catch-up after its own restart (logs_catchup.go).
	logWatchPosPath = "/run/enginex/stream-sync/log-watch.pos"
	// The journal's monotonic clock now, in µs (CLOCK_MONOTONIC, as __MONOTONIC_TIMESTAMP); 0 where
	// there is none. The place stream-sync starts from before it has handled a line.
	logMonotonicNow = func() int64 { return 0 }
	// logEngineStops reports each time the Engine process ends, for the life of ctx.
	logEngineStops   = func(context.Context) <-chan engineStop { return nil }
	logSnapshotSpace = freeSpace
	// logSnapshotDone, when set, hears the end of every save KeepLogSnapshots attempts.
	logSnapshotDone func(kind string, err error)
)

type logClock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realLogClock struct{}

func (realLogClock) Now() time.Time                         { return time.Now() }
func (realLogClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// engineStop is one end of the Engine process: its PID, when it started and when it ended.
// FromRecord: known only from the guard's crash record (no PID, no start).
type engineStop struct {
	PID        int
	Started    time.Time
	At         time.Time
	FromRecord bool
}

type exportEntry struct {
	Message   json.RawMessage `json:"MESSAGE"`
	Unit      json.RawMessage `json:"_SYSTEMD_UNIT"`
	Object    json.RawMessage `json:"UNIT"`
	PID       json.RawMessage `json:"_PID"`
	Transport json.RawMessage `json:"_TRANSPORT"`
	Priority  json.RawMessage `json:"PRIORITY"`
	Ident     json.RawMessage `json:"SYSLOG_IDENTIFIER"`
	Timestamp json.RawMessage `json:"__REALTIME_TIMESTAMP"`
	// Where the entry is in the journal; a copy of the boot reads on from there next time.
	Cursor    json.RawMessage `json:"__CURSOR"`
	Monotonic json.RawMessage `json:"__MONOTONIC_TIMESTAMP"`
}

// A journal field is a string, or an array when it is binary or repeated: only a string counts.
func rawField(r json.RawMessage) string {
	var s string
	if len(r) == 0 || r[0] != '"' || json.Unmarshal(r, &s) != nil {
		return ""
	}
	return s
}

// scanJournal runs journalctl with args and hands each entry to visit, newest first when
// args say --reverse. It stops at limit bytes of input, when visit returns false, or at the
// context's deadline; then limited is true and what was read stands. Only a journalctl that
// fails on its own is an error.
func scanJournal(ctx context.Context, args []string, limit int64, visit func(exportEntry) bool) (limited bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	pipe, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return false, err
	}
	input := &io.LimitedReader{R: pipe, N: limit}
	dec := json.NewDecoder(input)
	var readErr error
	for {
		var e exportEntry
		if derr := dec.Decode(&e); derr != nil {
			switch {
			case errors.Is(derr, io.EOF):
			case input.N == 0 || ctx.Err() != nil:
				limited = true
			default:
				readErr = derr
			}
			break
		}
		if !visit(e) {
			limited = true
			break
		}
	}
	if input.N == 0 {
		limited = true
	}
	stoppedEarly := limited || readErr != nil
	if stoppedEarly {
		cancel()
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return false, readErr
	}
	if waitErr != nil && !stoppedEarly {
		if ctx.Err() != nil {
			return true, nil // the download's deadline: keep what was read
		}
		return false, waitErr
	}
	return limited, nil
}

// exportPart is one section, up to limit bytes; bytes() prints it newest line first.
type exportPart struct {
	limit   int
	size    int
	lines   []exportLine
	dropped int
}

type exportLine struct {
	us   int64
	text string
}

func (p *exportPart) add(line string, us int64) bool {
	if p.size+len(line) > p.limit {
		p.dropped++
		return false
	}
	p.size += len(line)
	p.lines = append(p.lines, exportLine{us, line})
	return true
}

// bytes prints the section newest first; the kernel's lines are read apart and fall into place by time.
func (p *exportPart) bytes() []byte {
	sort.SliceStable(p.lines, func(i, j int) bool { return p.lines[i].us > p.lines[j].us })
	b := make([]byte, 0, p.size)
	for _, l := range p.lines {
		b = append(b, l.text...)
	}
	return b
}

func (p *exportPart) span() string {
	if len(p.lines) == 0 {
		return "nothing"
	}
	lo, hi := p.lines[0].us, p.lines[0].us
	for _, l := range p.lines {
		lo, hi = min(lo, l.us), max(hi, l.us)
	}
	return logTime(lo) + " .. " + logTime(hi)
}

func logTime(us int64) string { return time.UnixMicro(us).UTC().Format(time.RFC3339Nano) }

// logExport collects one download (or one snapshot) from the journal.
type logExport struct {
	code           string
	events         exportPart
	recent         exportPart
	repeats        map[string]int
	collapsed      map[string]int
	engineStarts   int
	engineExits    int
	read           int
	newest, oldest string
	newestUS       int64
	oldestUS       int64
	limited        bool
	kernelSkipped  bool
	// activateSkipped: the activation read failed; its lines may still be in the units read.
	activateSkipped bool
	// signs: what the lines read say about how Engine stopped (logs_crash.go).
	signs []exitSign
	// Copies of one boot build on each other (logs_snapshot_merge.go): pos is each read's newest entry
	// (by logSource), stop where a read ends because the boot's earlier copy holds everything from there
	// back, stopped whether it got there, and collapsedOther the repeated lines an earlier copy counted
	// under keys it did not print.
	pos            [3]journalPos
	stop           [3]journalPos
	stopped        [3]bool
	collapsedOther int
}

func newLogExport(code string, events, recent int) *logExport {
	return &logExport{code: code, events: exportPart{limit: events}, recent: exportPart{limit: recent}, repeats: map[string]int{}, collapsed: map[string]int{}}
}

// compactLogSpaces drops the column padding Engine puts before its thread and category
// tags (about a quarter of a line) so more of the log fits; words are not touched.
func compactLogSpaces(s string) string {
	if !strings.Contains(s, "  ") {
		return strings.TrimRight(s, " ")
	}
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteByte(s[i])
	}
	return strings.TrimRight(b.String(), " ")
}

func logRepeatKey(msg string) string {
	if len(msg) > 160 {
		msg = msg[:160]
	}
	return logRepeatDigits.ReplaceAllString(msg, "#")
}

// Which read an entry comes from.
type logSource int

const (
	fromUnits    logSource = iota // Engine, stream-sync and the EngineX units
	fromKernel                    // --dmesg
	fromActivate                  // --identifier=enginex-boot-activate
)

// entryLabel says where a line came from: its unit, "systemd" for PID 1's lines about one of
// the units (Engine exits are only there), "kernel" for the kernel, "boot-activate" for the
// Gen-2 activation; ok is false for the rest.
func entryLabel(e exportEntry, units []string, src logSource) (label, unit string, ok bool) {
	switch src {
	case fromKernel:
		return "kernel", "kernel", rawField(e.Transport) == "kernel"
	case fromActivate:
		return "boot-activate", "boot-activate", rawField(e.Ident) == logActivateIdent
	}
	u := rawField(e.Unit)
	if rawField(e.PID) == "1" || u == "init.scope" {
		if obj := rawField(e.Object); obj != "" && logUnitAllowed(units, obj) {
			return "systemd", obj, true
		}
		return "", "", false
	}
	if logUnitAllowed(units, u) {
		return u, u, true
	}
	return "", "", false
}

func isLogEvent(label, unit, msg string) bool {
	switch {
	case label == "systemd" || label == "kernel" || label == "boot-activate":
		return true
	case logUnitAllowed(logEventUnits, unit):
		return true
	case unit == "stream-sync.service" || unit == "enginex-stream-sync.service":
		return !strings.Contains(msg, "stream-sync guard: tid=")
	case unit == "engine.service":
		return logEngineEventMaybe(msg) && logEngineEvent.MatchString(msg)
	}
	return false
}

// Literals at least one of which every match of logEngineEvent holds (it has no case folding); a line
// with none of them is not an event, and the regex, about a fifth of a copy's CPU, is not run for it.
var (
	logEventPrefixes = []string{"Setting up prerequisites", "Starting application", "engine-ui-hook: ", "engine-ui-guard: ",
		"[C] ", "[E] ", "[F] ", "boot-activate: "}
	logEventWarnWords = []string{"EventError", "Logout", "logout", "logged out", "Failed", "failed", "Error", "error",
		"Timeout", "timeout", "crash", "abort", "denied", "refused"}
	logEventNeedles = []string{"EngineX ", "OfflineAnalyzer (", "logged in provider", "onLoginSucceeded", "autoConnectProvider",
		"Segmentation fault", "Aborted", "terminate called", "core dumped", "SIG", "Could not queue DRM page flip"}
)

func logEngineEventMaybe(msg string) bool {
	for _, p := range logEventPrefixes {
		if strings.HasPrefix(msg, p) {
			return true
		}
	}
	if strings.HasPrefix(msg, "[W] ") && containsAnyOf(msg[4:], logEventWarnWords) {
		return true
	}
	return containsAnyOf(msg, logEventNeedles)
}

func containsAnyOf(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// add takes one entry of a newest-first read; false ends the read where an earlier copy of the boot
// takes over.
func (x *logExport) add(e exportEntry, units []string, src logSource) bool {
	if p := entryPos(e); p.set() {
		if x.stop[src].set() && x.stop[src].reaches(p) {
			x.stopped[src] = true
			return false
		}
		if !x.pos[src].set() {
			x.pos[src] = p
		}
	}
	kernel := src == fromKernel
	if src == fromUnits && !x.activateSkipped && rawField(e.Ident) == logActivateIdent {
		return true // the activation read has it, whatever unit ran the script
	}
	label, unit, ok := entryLabel(e, units, src)
	if !ok {
		return true
	}
	var message string
	if json.Unmarshal(e.Message, &message) != nil {
		return true // binary entries
	}
	us, err := strconv.ParseInt(rawField(e.Timestamp), 10, 64)
	if err != nil {
		return true
	}
	if kernel {
		p, perr := strconv.Atoi(rawField(e.Priority))
		if !logKernelEvent.MatchString(message) && (perr != nil || p > 3) {
			return true
		}
	}
	ts := logTime(us)
	msg := compactLogSpaces(redactLog(message, x.code))
	line := ts + " " + label + ": " + msg + "\n"
	if !kernel {
		x.read++
		if x.newest == "" || us > x.newestUS {
			x.newest, x.newestUS = ts, us
		}
		if x.oldest == "" || us < x.oldestUS {
			x.oldest, x.oldestUS = ts, us
		}
		if unit == "engine.service" && label != "systemd" && strings.HasPrefix(msg, "Starting application") {
			x.engineStarts++
		}
		if (label == "systemd" && strings.Contains(msg, "Main process exited")) || strings.HasPrefix(msg, "engine-ui-guard: Engine exited") {
			x.engineExits++
		}
	}
	if sg, ok := engineExitSign(label, unit, msg); ok {
		sg.us = us
		x.signs = append(x.signs, sg)
	}
	if kernel || isLogEvent(label, unit, msg) {
		x.events.add(line, us)
	}
	if kernel {
		return true
	}
	key := label + " " + logRepeatKey(msg)
	if x.repeats[key] >= logRepeatKeep {
		x.collapsed[key]++
		return true
	}
	if x.recent.add(line, us) {
		x.repeats[key]++
	}
	return true
}

// logReadPlan bounds one read of the journal.
type logReadPlan struct {
	lines       string // --lines=N of Engine, stream-sync and the EngineX units
	readLimit   int64
	kernelLines string // --lines=N of the kernel and of the activation; "" reads the units only
	until       string // --until=..., or "" for the newest lines
}

// collect reads the current boot: Engine, stream-sync and the EngineX units, then the kernel.
func (x *logExport) collect(ctx context.Context, lines string, readLimit int64) error {
	return x.collectPlan(ctx, logReadPlan{lines: lines, readLimit: readLimit, kernelLines: logKernelLines})
}

func (x *logExport) collectPlan(ctx context.Context, plan logReadPlan) error {
	lines, readLimit := plan.lines, plan.readLimit
	units := append(append([]string{}, logEngineUnits...), logEventUnits...)
	base := []string{"--no-pager", "--quiet", "--all", "--reverse", "--boot", "--output=json", logExportFields}
	if plan.until != "" {
		base = append(base, plan.until)
	}
	if plan.kernelLines == "" {
		// The units only (the crash watcher's first look): activation lines come with them.
		x.kernelSkipped, x.activateSkipped = true, true
	} else {
		kernelArgs := append(append([]string{}, base...), "--dmesg", plan.kernelLines)
		kctx, kcancel := context.WithTimeout(ctx, 4*time.Second)
		if _, err := scanJournal(kctx, kernelArgs, logKernelReadLimit, func(e exportEntry) bool { return x.add(e, nil, fromKernel) }); err != nil {
			x.kernelSkipped = true // the kernel's lines are a bonus; the Engine read decides
		}
		kcancel()
		activateArgs := append(append([]string{}, base...), "--identifier="+logActivateIdent, plan.kernelLines)
		actx, acancel := context.WithTimeout(ctx, 4*time.Second)
		if _, err := scanJournal(actx, activateArgs, logKernelReadLimit, func(e exportEntry) bool { return x.add(e, nil, fromActivate) }); err != nil {
			x.activateSkipped = true
		}
		acancel()
	}
	// The Engine read comes last, with bounds no request can change. --unit also matches
	// PID 1's lines about the unit; entryLabel keeps those.
	args := append(append([]string{}, base...), lines)
	for _, u := range units {
		args = append(args, "--unit="+u)
	}
	limited, err := scanJournal(ctx, args, readLimit, func(e exportEntry) bool { return x.add(e, units, fromUnits) })
	if err != nil && x.read == 0 && ctx.Err() == nil {
		// A journalctl without --output-fields (systemd before 236) still prints full entries.
		full := make([]string, 0, len(args))
		for _, a := range args {
			if a != logExportFields {
				full = append(full, a)
			}
		}
		limited, err = scanJournal(ctx, full, readLimit, func(e exportEntry) bool { return x.add(e, units, fromUnits) })
	}
	// Reaching the earlier copy's last entry ends the read early, and nothing is missing.
	x.limited = limited && !x.stopped[fromUnits]
	return err
}

// logAbout names what wrote the log. The version is the same in every -rN of a release, so the release tag goes with it; and
// a Mod's screens stand in for EngineX's own, which no other line of the log would show.
func (s *Server) logAbout() string {
	mods := s.modsManager().EnabledIDs()
	if len(mods) > logAboutMods {
		mods = append(mods[:logAboutMods:logAboutMods], fmt.Sprintf("and-%d-more", len(mods)-logAboutMods))
	}
	return fmt.Sprintf("%s release=%s model=%s mode=%s mods=%s", s.installedVersion(), s.installedRelease(), orNone(s.modelPrefix()),
		s.PerformanceMode(), orNone(strings.Join(mods, ",")))
}

// summary is the export's own header: what the file covers and what was left out. version is logAbout().
func (x *logExport) summary(version, boot string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# enginex-logs: version=%s boot=%s read=%d lines (%s .. %s)", version, boot, x.read, orNone(x.oldest), orNone(x.newest))
	fmt.Fprintf(&b, " engine_starts=%d engine_exits=%d", x.engineStarts, x.engineExits)
	if x.limited {
		b.WriteString(" read=cut")
	}
	if x.kernelSkipped {
		b.WriteString(" kernel=unavailable")
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "# recent log: %s (%d lines left out", x.recent.span(), x.recent.dropped)
	total := x.collapsedOther
	for _, n := range x.collapsed {
		total += n
	}
	fmt.Fprintf(&b, ", %d repeated lines counted below); events: %s (%d left out)\n", total, x.events.span(), x.events.dropped)
	if total > 0 {
		keys := make([]string, 0, len(x.collapsed))
		for k := range x.collapsed {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if x.collapsed[keys[i]] != x.collapsed[keys[j]] {
				return x.collapsed[keys[i]] > x.collapsed[keys[j]]
			}
			return keys[i] < keys[j]
		})
		if len(keys) > logRepeatList {
			keys = keys[:logRepeatList]
		}
		for _, k := range keys {
			fmt.Fprintf(&b, "# repeated %d more times: %s\n", x.collapsed[k], k)
		}
	}
	return b.String()
}

func orNone(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func currentBootID() string {
	b, err := os.ReadFile(logBootIDPath)
	if err != nil {
		return "unknown"
	}
	id := strings.TrimSpace(string(b))
	if id == "" || strings.ContainsAny(id, " \t\r\n") || len(id) > 64 {
		return "unknown"
	}
	return id
}

// --- saved copies for the next boot ---

func (s *Server) logSnapshotPath(name string) string {
	if s.cfg.StateDir == "" {
		return ""
	}
	return filepath.Join(s.cfg.StateDir, name)
}

// snapshotBoot reads the boot a saved copy belongs to from its first line.
func snapshotBoot(text []byte) (boot, saved string) {
	line, _, _ := bytes.Cut(text, []byte("\n"))
	for _, f := range strings.Fields(string(line)) {
		if v, ok := strings.CutPrefix(f, "boot="); ok {
			boot = v
		}
		if v, ok := strings.CutPrefix(f, "saved="); ok {
			saved = v
		}
	}
	return boot, saved
}

func readLogSnapshot(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(io.LimitReader(f, logSnapshotMaxRead))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	return io.ReadAll(io.LimitReader(z, logSnapshotMaxRead))
}

// rotateLogSnapshot moves the copy a previous boot left to the "previous" name. A copy of
// this boot (stream-sync restarted) stays where it is.
func (s *Server) rotateLogSnapshot() {
	cur := s.logSnapshotPath(logSnapshotFile)
	if cur == "" {
		return
	}
	text, err := readLogSnapshot(cur)
	if err != nil {
		return
	}
	if boot, _ := snapshotBoot(text); boot != currentBootID() {
		if err := os.Rename(cur, s.logSnapshotPath(logSnapshotPrevious)); err != nil {
			log.Printf("stream-sync: log copy of the previous boot: %v", err)
		}
	}
}

// previousBootLog is the saved copy of an earlier boot, or nothing.
func (s *Server) previousBootLog() (text []byte, saved string) {
	boot := currentBootID()
	for _, name := range []string{logSnapshotFile, logSnapshotPrevious} {
		path := s.logSnapshotPath(name)
		if path == "" {
			return nil, ""
		}
		b, err := readLogSnapshot(path)
		if err != nil {
			continue
		}
		if sb, at := snapshotBoot(b); sb != "" && sb != boot {
			if _, rest, ok := bytes.Cut(b, []byte("\n")); ok {
				return rest, at
			}
			return nil, at
		}
	}
	return nil, ""
}

// saveLogSnapshot writes a small compressed copy of this boot's log next to the console state.
func (s *Server) saveLogSnapshot(ctx context.Context) error {
	path := s.logSnapshotPath(logSnapshotFile)
	if path == "" {
		return nil
	}
	if err := logCopySpaceErr(filepath.Dir(path)); err != nil {
		return err
	}
	boot := currentBootID()
	x := newLogExport(s.cfg.AccessToken, logSnapshotEvents, logSnapshotRecent)
	// The boot's earlier copy holds everything up to where it read: only newer lines are read, and its
	// lines follow them under the same caps (at deck speed a whole boot's 30,000 lines do not fit the
	// copy at a stop's 5 s, nor journalctl alone).
	var earlier *snapshotState
	if b, err := readLogSnapshot(path); err == nil {
		if old, ok := parseSnapshot(b); ok && old.boot == boot {
			earlier = old
			x.stop = old.pos
		}
	}
	// The read leaves time to merge, compress and write within the copy's budget; what it did not reach
	// by then is left out and the copy says read=cut.
	rctx := ctx
	if d, ok := ctx.Deadline(); ok {
		tail := min(max(time.Until(d)/5, 750*time.Millisecond), 3*time.Second)
		var cancel context.CancelFunc
		rctx, cancel = context.WithDeadline(ctx, d.Add(-tail))
		defer cancel()
	}
	err := x.collect(rctx, logSnapshotLines, logSnapshotReadLimit)
	if errors.Is(context.Cause(ctx), errLogCopyYield) {
		return errLogCopyYield
	}
	if err != nil && x.read == 0 && earlier == nil {
		return err
	}
	if earlier != nil {
		x.absorb(earlier)
	}
	var text bytes.Buffer
	fmt.Fprintf(&text, "# enginex-log-snapshot boot=%s saved=%s version=%s%s\n", boot, time.Now().UTC().Format(time.RFC3339), s.installedVersion(), x.posFields())
	text.WriteString(x.summary(s.logAbout(), boot))
	// "--" headers: the download puts this whole copy under its own "==" section.
	text.WriteString("-- Events (newest first) --\n")
	text.Write(x.events.bytes())
	text.WriteString("-- Log (newest first) --\n")
	text.Write(x.recent.bytes())
	var gz bytes.Buffer
	z, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	z.Write(text.Bytes())
	z.Close()
	if errors.Is(context.Cause(ctx), errLogCopyYield) {
		return errLogCopyYield
	}
	return writeAtomicTemp(filepath.Dir(path), ".log-snapshot-*", path, gz.Bytes(), 0o600)
}

// errLogCopyYield ends a periodic copy that gives way to a crash copy: it writes nothing and runs
// again right after the crash copy.
var errLogCopyYield = errors.New("the log copy gave way to a crash copy")

// KeepLogSnapshots runs for the life of stream-sync: it keeps the copy an earlier boot
// saved, saves this boot's a little after the start and then every few minutes, and once
// more when stream-sync is stopped (a reboot or power-off stops it). When Engine stops
// unexpectedly it saves the lines before the stop to their own file within about a second
// (#451): a hard reset after a crash between two saves left no copy of it.
//
// A crash copy never waits for the other copies: a periodic copy being read gives way (it is
// dropped and runs again after the crash copy), and a stop during the copy at stream-sync's stop is
// saved side by side with it.
func (s *Server) KeepLogSnapshots(ctx context.Context) {
	if s.cfg.StateDir == "" {
		return
	}
	s.rotateLogSnapshot()
	s.dropStaleLogTemps()
	clock := logSnapshotClock
	// A full or read-only /data is said once, not at every attempt; a save that works resets it.
	var warned string
	report := func(kind string, err error) {
		switch {
		case err == nil:
			warned = ""
		case err.Error() != warned:
			warned = err.Error()
			log.Printf("stream-sync: log copy not saved: %v", err)
		}
		if logSnapshotDone != nil {
			logSnapshotDone(kind, err)
		}
	}
	// The copy of the boot's log being saved, if any (periodic or final), in a goroutine of its own.
	type copyRun struct {
		kind   string
		cancel context.CancelCauseFunc
		done   chan error
	}
	var snap *copyRun
	startSnap := func(parent context.Context, d time.Duration, kind string) {
		c, cancel := context.WithCancelCause(parent)
		snap = &copyRun{kind: kind, cancel: cancel, done: make(chan error, 1)}
		go func(done chan<- error) {
			tc, stop := context.WithTimeout(c, d)
			defer stop()
			done <- s.saveLogSnapshot(tc)
		}(snap.done)
	}
	pacer := crashPacer{gap: logCrashGap}
	var crashDone chan crashRun // the crash copy being saved, if any
	startCrash := func(stop engineStop, deferred bool) {
		if snap != nil && snap.kind == "periodic" {
			snap.cancel(errLogCopyYield)
		}
		crashDone = make(chan crashRun, 1)
		go func(done chan<- crashRun) {
			// Its own deadline: a stop that is a reboot's first step still gets its copy while
			// stream-sync is being stopped.
			c, cancel := context.WithTimeout(context.Background(), logCrashBudget)
			defer cancel()
			start := time.Now()
			saved, reason, reached, err := s.saveCrashCopyAt(c, stop, deferred)
			done <- crashRun{saved, reason, err, time.Since(start), reached}
		}(crashDone)
	}
	noteCrash := func(r crashRun) {
		switch {
		case r.saved:
			pacer.saved(clock.Now())
			log.Printf("stream-sync: Engine stopped (%s): log copy saved in %.1f s", oneLine(r.reason), r.took.Seconds())
			report("crash", nil)
		case r.err != nil:
			report("crash", r.err)
		default:
			report("crash-skipped", nil)
		}
	}
	// The watcher starts first (no stop goes unwatched while the catch-up reads); a stop it reports that
	// the catch-up already went through is not saved twice.
	wctx, wcancel := context.WithCancel(context.Background())
	defer wcancel()
	stops := logEngineStops(wctx)
	boot := currentBootID()
	cctx, ccancel := context.WithTimeout(context.Background(), logCatchUpStops*logCrashBudget)
	handled, caughtUp := s.catchUpEngineStops(cctx, noteCrash)
	ccancel()
	writeWatchPos(boot, handled)
	// When the watcher stops, the place of the last line it handled stays for the next start.
	defer func() { writeWatchPos(boot, handled) }()
	var pending *engineStop
	crashEnded := func(r crashRun) {
		crashDone = nil
		noteCrash(r)
		// Everything up to the copy's newest line is handled, unless a stop still waits (deferred by
		// the pacer, or in the watcher's channel): a restart then catches up from before it.
		if r.err == nil && pending == nil && len(stops) == 0 && r.pos.set() && (!handled.set() || r.pos.mono > handled.mono) {
			handled = r.pos
			writeWatchPos(boot, handled)
		}
	}
	caughtUpWith := func(stop engineStop) bool {
		for _, at := range caughtUp {
			if d := stop.At.UnixMicro() - at; d >= -logStopApart.Microseconds() && d <= logStopApart.Microseconds() {
				return true
			}
		}
		return false
	}
	// snapEnded reports the copy that ended; true when it gave way and is still due.
	snapEnded := func(err error) bool {
		kind := snap.kind
		snap.cancel(nil)
		snap = nil
		if errors.Is(err, errLogCopyYield) {
			return true
		}
		report(kind, err)
		return false
	}
	var pendingAt <-chan time.Time
	periodicDue := false
	runPeriodic := func() {
		periodicDue = snap != nil || crashDone != nil
		if !periodicDue {
			// Not under ctx: at stream-sync's stop it gives way to the copy at the stop, unwritten.
			startSnap(context.Background(), 30*time.Second, "periodic")
		}
	}
	next := clock.After(logSnapshotFirst)
	for {
		var snapC <-chan error
		if snap != nil {
			snapC = snap.done
		}
		// While a crash copy is saved, newer stops wait in the watcher's channel (the copy reads up
		// to now), as does a deferred copy that comes due.
		in, due := stops, pendingAt
		if crashDone != nil {
			in, due = nil, nil
		}
		select {
		case <-ctx.Done():
			// The copy at stream-sync's stop replaces a periodic one being read; a crash copy being
			// saved ends first (a stop that is a reboot's first step keeps its copy).
			if snap != nil {
				snap.cancel(errLogCopyYield)
				<-snap.done
				snap = nil
			}
			if crashDone != nil {
				crashEnded(<-crashDone)
			}
			startSnap(context.Background(), logSnapshotFinal, "final")
			for snap != nil || crashDone != nil {
				var snapC <-chan error
				if snap != nil {
					snapC = snap.done
				}
				in := stops
				if crashDone != nil {
					in = nil
				}
				select {
				case err := <-snapC:
					snapEnded(err)
				case r := <-crashDone:
					crashEnded(r)
				case stop, ok := <-in:
					switch {
					case !ok:
						stops = nil
					case pacer.wait(clock.Now()) == 0:
						startCrash(stop, false)
					}
				}
			}
			return
		case <-next:
			next = clock.After(logSnapshotEvery)
			runPeriodic()
		case err := <-snapC:
			if snapEnded(err) || periodicDue {
				runPeriodic()
			}
		case r := <-crashDone:
			crashEnded(r)
			if periodicDue {
				runPeriodic()
			}
		case stop, ok := <-in:
			switch {
			case !ok:
				stops = nil
			case caughtUpWith(stop):
				// saved (or found requested) by the catch-up at the start
			case pending != nil:
				pending = &stop // the copy that is due reads up to the newest stop
			default:
				if wait := pacer.wait(clock.Now()); wait > 0 {
					pending, pendingAt = &stop, clock.After(wait)
					if logSnapshotDone != nil {
						logSnapshotDone("crash-deferred", nil)
					}
					continue
				}
				startCrash(stop, false)
			}
		case <-due:
			stop := *pending
			pending, pendingAt = nil, nil
			startCrash(stop, true)
		}
	}
}
