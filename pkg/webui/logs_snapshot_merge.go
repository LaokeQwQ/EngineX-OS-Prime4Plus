package webui

// Copies of one boot build on each other (#451). At deck speed (one deck core) reading a long
// session's 30,000 journal lines takes journalctl alone about 10 s and the whole copy over 30 s, so
// the copy at a stop (5 s) kept only the last minute or two and replaced the fuller copy saved before,
// and the copy every 10 minutes ran into its 30 s. Now each copy reads only the lines newer than the
// boot's previous copy (it stops at that copy's last journal entry) and then takes that copy's lines
// back in after the new ones, under the same caps and the same repeated-line rule, as if it had read
// them itself. The lines were redacted when they were first read; the text is the same as before.

import (
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

// journalPos is one journal entry's place: its cursor, and its monotonic time as the fallback when
// the entry has left the journal (its RAM journal is size-capped).
type journalPos struct {
	cursor string
	mono   int64
	us     int64 // its wall-clock time (not kept in a copy's first line)
}

func (p journalPos) set() bool { return p.cursor != "" || p.mono > 0 }

// reaches is true for the entry stop names, and for any entry older than it.
func (stop journalPos) reaches(p journalPos) bool {
	if stop.cursor != "" && p.cursor == stop.cursor {
		return true
	}
	return stop.mono > 0 && p.mono > 0 && p.mono < stop.mono
}

func entryPos(e exportEntry) journalPos {
	mono, _ := strconv.ParseInt(rawField(e.Monotonic), 10, 64)
	us, _ := strconv.ParseInt(rawField(e.Timestamp), 10, 64)
	return journalPos{cursor: rawField(e.Cursor), mono: mono, us: us}
}

// The copy's first line (never shown in a download) keeps where each read ended.
var logPosNames = [3]string{fromUnits: "units", fromKernel: "kernel", fromActivate: "activate"}

func (x *logExport) posFields() string {
	var b strings.Builder
	for src, name := range logPosNames {
		if p := x.pos[src]; p.set() && !strings.ContainsAny(p.cursor, " \t\n") {
			b.WriteString(" " + name + "=" + strconv.FormatInt(p.mono, 10) + "@" + p.cursor)
		}
	}
	return b.String()
}

// snapshotState is what an earlier copy of the boot says, read back from its text.
type snapshotState struct {
	boot                         string
	pos                          [3]journalPos
	read, starts, exits          int
	oldest, newest               string
	oldestUS, newestUS           int64
	limited                      bool
	eventsDropped, recentDropped int
	collapsed                    map[string]int
	collapsedOther               int
	events, recent               []exportLine
}

var (
	snapshotReadLine   = lazyre.New(`^# enginex-logs: .* read=(\d+) lines \((\S+) \.\. (\S+)\) engine_starts=(\d+) engine_exits=(\d+)(.*)$`)
	snapshotRecentLine = lazyre.New(`^# recent log: .*\((\d+) lines left out, (\d+) repeated lines counted below\); events: .*\((\d+) left out\)$`)
	snapshotRepeated   = lazyre.New(`^# repeated (\d+) more times: (.*)$`)
)

// parseSnapshot reads a copy back. ok is false for anything but a copy this code wrote with the
// position of its read (an older copy is not built on: its lines would come twice).
func parseSnapshot(text []byte) (*snapshotState, bool) {
	st := &snapshotState{collapsed: map[string]int{}}
	lines := strings.Split(string(text), "\n")
	if len(lines) < 4 || !strings.HasPrefix(lines[0], "# enginex-log-snapshot ") {
		return nil, false
	}
	for _, f := range strings.Fields(lines[0]) {
		k, v, _ := strings.Cut(f, "=")
		if k == "boot" {
			st.boot = v
		}
		for src, name := range logPosNames {
			if k != name {
				continue
			}
			mono, cursor, ok := strings.Cut(v, "@")
			n, err := strconv.ParseInt(mono, 10, 64)
			if ok && err == nil {
				st.pos[src] = journalPos{cursor: cursor, mono: n}
			}
		}
	}
	if st.boot == "" || !st.pos[fromUnits].set() {
		return nil, false
	}
	var part *[]exportLine
	sawRead, sawRecent, printed := false, false, 0
	for _, l := range lines[1:] {
		switch {
		case l == "":
			continue
		case l == "-- Events (newest first) --":
			part = &st.events
			continue
		case l == "-- Log (newest first) --":
			part = &st.recent
			continue
		}
		if part == nil {
			if m := snapshotReadLine.FindStringSubmatch(l); m != nil {
				st.read, _ = strconv.Atoi(m[1])
				st.oldest, st.newest = noneToEmpty(m[2]), noneToEmpty(m[3])
				st.starts, _ = strconv.Atoi(m[4])
				st.exits, _ = strconv.Atoi(m[5])
				st.limited = strings.Contains(m[6], " read=cut")
				st.oldestUS, st.newestUS = parseLogTime(st.oldest), parseLogTime(st.newest)
				sawRead = true
			} else if m := snapshotRecentLine.FindStringSubmatch(l); m != nil {
				st.recentDropped, _ = strconv.Atoi(m[1])
				total, _ := strconv.Atoi(m[2])
				st.eventsDropped, _ = strconv.Atoi(m[3])
				st.collapsedOther = total
				sawRecent = true
			} else if m := snapshotRepeated.FindStringSubmatch(l); m != nil {
				n, _ := strconv.Atoi(m[1])
				st.collapsed[m[2]] += n
				printed += n
			}
			continue
		}
		ts, _, ok := strings.Cut(l, " ")
		us := parseLogTime(ts)
		switch {
		case ok && us != 0:
			*part = append(*part, exportLine{us, l + "\n"})
		case len(*part) > 0:
			// A message with a line break of its own goes on in the next text line.
			(*part)[len(*part)-1].text += l + "\n"
		default:
			return nil, false
		}
	}
	if !sawRead || !sawRecent || st.collapsedOther < printed {
		return nil, false
	}
	st.collapsedOther -= printed // the repeated lines counted under keys the copy did not print
	return st, true
}

func noneToEmpty(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

func parseLogTime(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMicro()
}

// snapshotLineKey is the repeated-line key add gave the line ("<time> <label>: <message>").
func snapshotLineKey(line string) string {
	_, rest, _ := strings.Cut(line, " ")
	label, msg, _ := strings.Cut(rest, ": ")
	return label + " " + logRepeatKey(strings.TrimSuffix(msg, "\n"))
}

// absorb takes the earlier copy's lines after the ones just read (they are older), as if this read had
// gone on through them: events and the recent log keep their caps, the recent log its rule of at most
// logRepeatKeep lines of one message, and the counts add up.
func (x *logExport) absorb(old *snapshotState) {
	for _, l := range old.events {
		x.events.add(l.text, l.us)
	}
	for _, l := range old.recent {
		key := snapshotLineKey(l.text)
		if x.repeats[key] >= logRepeatKeep {
			x.collapsed[key]++
			continue
		}
		if x.recent.add(l.text, l.us) {
			x.repeats[key]++
		}
	}
	x.read += old.read
	x.engineStarts += old.starts
	x.engineExits += old.exits
	if old.oldest != "" && (x.oldest == "" || old.oldestUS < x.oldestUS) {
		x.oldest, x.oldestUS = old.oldest, old.oldestUS
	}
	if old.newest != "" && (x.newest == "" || old.newestUS > x.newestUS) {
		x.newest, x.newestUS = old.newest, old.newestUS
	}
	x.events.dropped += old.eventsDropped
	x.recent.dropped += old.recentDropped
	for k, n := range old.collapsed {
		x.collapsed[k] += n
	}
	x.collapsedOther += old.collapsedOther
	x.limited = x.limited || old.limited
	for src := range x.pos {
		if !x.pos[src].set() {
			x.pos[src] = old.pos[src]
		}
	}
}
