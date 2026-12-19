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
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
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
}

var (
	// Engine lines worth keeping for the whole boot. Engine writes everything at the
	// journal's info priority, so the text decides.
	logEngineEvent = regexp.MustCompile(`^(?:Setting up prerequisites|Starting application)` +
		`|^engine-ui-hook: (?:Engine |ALSA one-shot|.*\b(?:fail|failed|error|refus|abort|crash|not installed|skipp|unsupported|fallback|safe mode|timed out|timeout))` +
		`|^engine-ui-guard: ` +
		`|^\[[CEF]\] ` +
		`|^\[W\] .*(?:EventError|[Ll]ogout|logged out|Failed|failed|[Ee]rror|[Tt]imeout|crash|abort|denied|refused)` +
		`|EngineX (?:load|stems|offline|status|carrier|boot)` +
		`|OfflineAnalyzer \(\d+\): Analyzed` +
		`|logged in provider|onLoginSucceeded|autoConnectProvider` +
		`|Segmentation fault|Aborted|terminate called|core dumped|SIG(?:SEGV|ABRT|BUS|ILL|KILL)` +
		`|Could not queue DRM page flip` +
		`|^boot-activate: |EngineX OS stays off`)
	logKernelEvent  = regexp.MustCompile(`(?i)segfault|unhandled|out of memory|\boom|killed process|hung_task|blocked for more than|i/o error|ext4-fs (?:error|warning)|mmc\d*:.*(?:error|timeout)|watchdog|panic|bug:|oops|call trace|thermal|throttl|under-?voltage`)
	logRepeatDigits = regexp.MustCompile(`0x[0-9a-fA-F]+|[0-9]+`)
	// Read by the export and the snapshots; a var so tests can point it at a fixture.
	logBootIDPath = "/proc/sys/kernel/random/boot_id"
)

type exportEntry struct {
	Message   json.RawMessage `json:"MESSAGE"`
	Unit      json.RawMessage `json:"_SYSTEMD_UNIT"`
	Object    json.RawMessage `json:"UNIT"`
	PID       json.RawMessage `json:"_PID"`
	Transport json.RawMessage `json:"_TRANSPORT"`
	Priority  json.RawMessage `json:"PRIORITY"`
	Ident     json.RawMessage `json:"SYSLOG_IDENTIFIER"`
	Timestamp json.RawMessage `json:"__REALTIME_TIMESTAMP"`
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
		return logEngineEvent.MatchString(msg)
	}
	return false
}

// add takes one entry of a newest-first read.
func (x *logExport) add(e exportEntry, units []string, src logSource) bool {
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

// collect reads the current boot: Engine, stream-sync and the EngineX units, then the kernel.
func (x *logExport) collect(ctx context.Context, lines string, readLimit int64) error {
	units := append(append([]string{}, logEngineUnits...), logEventUnits...)
	base := []string{"--no-pager", "--quiet", "--all", "--reverse", "--boot", "--output=json", logExportFields}
	kernelArgs := append(append([]string{}, base...), "--dmesg", logKernelLines)
	kctx, kcancel := context.WithTimeout(ctx, 4*time.Second)
	if _, err := scanJournal(kctx, kernelArgs, logKernelReadLimit, func(e exportEntry) bool { return x.add(e, nil, fromKernel) }); err != nil {
		x.kernelSkipped = true // the kernel's lines are a bonus; the Engine read decides
	}
	kcancel()
	activateArgs := append(append([]string{}, base...), "--identifier="+logActivateIdent, logKernelLines)
	actx, acancel := context.WithTimeout(ctx, 4*time.Second)
	if _, err := scanJournal(actx, activateArgs, logKernelReadLimit, func(e exportEntry) bool { return x.add(e, nil, fromActivate) }); err != nil {
		x.activateSkipped = true
	}
	acancel()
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
	x.limited = limited
	return err
}

// summary is the export's own header: what the file covers and what was left out.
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
	total := 0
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
	if free, _, ro, err := freeSpace(filepath.Dir(path)); err == nil && (ro || free < logSnapshotMinFree) {
		return errors.New("not enough free space for the log copy")
	}
	x := newLogExport(s.cfg.AccessToken, logSnapshotEvents, logSnapshotRecent)
	if err := x.collect(ctx, logSnapshotLines, logSnapshotReadLimit); err != nil && x.read == 0 {
		return err
	}
	var text bytes.Buffer
	fmt.Fprintf(&text, "# enginex-log-snapshot boot=%s saved=%s version=%s\n", currentBootID(), time.Now().UTC().Format(time.RFC3339), s.installedVersion())
	text.WriteString(x.summary(s.installedVersion(), currentBootID()))
	// "--" headers: the download puts this whole copy under its own "==" section.
	text.WriteString("-- Events (newest first) --\n")
	text.Write(x.events.bytes())
	text.WriteString("-- Log (newest first) --\n")
	text.Write(x.recent.bytes())
	var gz bytes.Buffer
	z, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	z.Write(text.Bytes())
	z.Close()
	return writeAtomicTemp(filepath.Dir(path), ".log-snapshot-*", path, gz.Bytes(), 0o600)
}

// KeepLogSnapshots runs for the life of stream-sync: it keeps the copy an earlier boot
// saved, saves this boot's a little after the start and then every few minutes, and once
// more when stream-sync is stopped (a reboot or power-off stops it).
func (s *Server) KeepLogSnapshots(ctx context.Context) {
	if s.cfg.StateDir == "" {
		return
	}
	s.rotateLogSnapshot()
	save := func(parent context.Context, d time.Duration) {
		c, cancel := context.WithTimeout(parent, d)
		defer cancel()
		if err := s.saveLogSnapshot(c); err != nil {
			log.Printf("stream-sync: log copy not saved: %v", err)
		}
	}
	t := time.NewTimer(logSnapshotFirst)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			save(context.Background(), logSnapshotFinal)
			return
		case <-t.C:
			save(ctx, 30*time.Second)
			t.Reset(logSnapshotEvery)
		}
	}
}
