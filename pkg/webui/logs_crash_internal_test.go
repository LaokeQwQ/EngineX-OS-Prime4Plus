package webui

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func init() {
	// The crash copy's settle and second look, shortened for the tests (0.5 s and 1 s on a deck).
	logCrashSettle = 20 * time.Millisecond
	logCrashRetry = 50 * time.Millisecond
}

// Copies of a crash loop come at least a minute apart, the gap doubling to 16 minutes, and back to
// a minute after an hour without one: at most about 95 copies a day in a loop that never stops.
func TestCrashPacerSpacesCopiesInALoop_451(t *testing.T) {
	p := crashPacer{gap: logCrashGap}
	t0 := time.Unix(crashBootT0, 0)
	if w := p.wait(t0); w != 0 {
		t.Fatalf("first copy waits %s", w)
	}
	at := t0
	for i, want := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 16 * time.Minute} {
		p.saved(at)
		if w := p.wait(at); w != want {
			t.Fatalf("after copy %d the next waits %s, want %s", i+1, w, want)
		}
		at = at.Add(want)
		if w := p.wait(at); w != 0 {
			t.Fatalf("copy %d still waits %s at the end of its gap", i+2, w)
		}
	}
	p.saved(at)
	if w := p.wait(at.Add(logCrashGapReset)); w != 0 {
		t.Fatalf("an hour later a copy still waits %s", w)
	}
	p.saved(at.Add(logCrashGapReset))
	if w := p.wait(at.Add(logCrashGapReset)); w != time.Minute {
		t.Fatalf("after an hour without a copy the gap is %s, want a minute again", w)
	}
	// The worst day: a stop every minute for 24 hours.
	q, n := crashPacer{gap: logCrashGap}, 0
	for m := 0; m < 24*60; m++ {
		now := t0.Add(time.Duration(m) * time.Minute)
		if q.wait(now) == 0 {
			q.saved(now)
			n++
		}
	}
	if n > 100 {
		t.Fatalf("%d crash copies in a day of crashes", n)
	}
	t.Logf("a day of one crash a minute writes %d crash copies", n)
}

// Two stops of a busy boot (3,000 long, different lines before each, more than a copy reads) fit
// the download's section,
// the boot's first stop included, and the download stays within its limit.
func TestCrashLogStaysWithinItsCaps_451(t *testing.T) {
	j := newLiveJournal(t)
	busy := func(to int64, tag string) []journalLine {
		var out []journalLine
		for i := 0; i < 3000; i++ {
			out = append(out, journalLine{sec: crashBootT0 + to - int64(i)/20, unit: "engine.service", message: "[W] busy deck line " + tag + " " + letters(i) + " " + strings.Repeat("x", 90)})
		}
		return out
	}
	state := t.TempDir()
	b := startCrashBoot(t, "boot-caps", state)
	cu, ck := crashLines(200, "451-caps-first")
	j.set(joinLines(cu, busy(199, "a")), ck)
	b.engineStopped(5, 200)
	if !b.waitFor(time.Minute, "crash") { // 3,000 long lines take a while under -race
		t.Fatal("no first copy")
	}
	cu, ck = crashLines(400, "451-caps-second")
	j.set(joinLines(cu, busy(399, "b")), ck)
	b.engineStopped(300, 400)
	if !b.waitFor(time.Minute, "crash") {
		t.Fatal("no second copy")
	}
	raw, err := os.ReadFile(filepath.Join(state, logCrashFile))
	if err != nil {
		t.Fatal(err)
	}
	text, err := readLogSnapshot(filepath.Join(state, logCrashFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(text) > logCrashLimit {
		t.Fatalf("crash copy is %d bytes, over the section's %d", len(text), logCrashLimit)
	}
	t.Logf("two busy stops: %d bytes, %d compressed", len(text), len(raw))
	body := downloadLogText(t, b.s)
	got := section(body, "Last crash")
	for _, want := range []string{"search typed 451-caps-first", "search typed 451-caps-second", "2 Engine stops", "this boot"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the download's crash section lacks %q:\n%.1500s", want, got)
		}
	}
	if !strings.Contains(section(body, "Recent log"), "busy deck line b") {
		t.Fatal("this boot's recent log is missing")
	}
}

// A stop that waited out the pacer's gap is read up to the stop, not up to the moment it is saved.
func TestCrashLogDeferredCopyReadsUpToTheStop_451(t *testing.T) {
	j := newLiveJournal(t)
	args := filepath.Join(t.TempDir(), "args")
	script := filepath.Join(j.dir, "bin", "journalctl")
	old, _ := os.ReadFile(script)
	if err := os.WriteFile(script, bytes.Replace(old, []byte("#!/bin/sh\n"), []byte("#!/bin/sh\necho \"$*\" >> '"+args+"'\n"), 1), 0o755); err != nil {
		t.Fatal(err)
	}
	cu, ck := crashLines(60, "451-deferred")
	j.set(joinLines(cu, engineLines(5, 58, "d")), ck)
	b := startCrashBoot(t, "boot-deferred", t.TempDir())
	b.engineStopped(5, 60)
	b.wait("crash")
	b.engineStopped(70, 90)
	if !b.wait("crash-deferred") {
		t.Fatal("a stop 30 s after a copy was not deferred")
	}
	os.Remove(args)
	b.clock.set(200)
	if !b.wait("crash") {
		t.Fatal("the deferred copy was not saved")
	}
	got, _ := os.ReadFile(args)
	if want := "--until=@" + strconv.FormatInt(crashBootT0+92, 10); !strings.Contains(string(got), want) {
		t.Fatalf("the deferred read does not end at the stop (%s):\n%s", want, got)
	}
}

// A power cut while a copy was written leaves a temporary file; the next start removes it.
func TestCrashLogDropsHalfWrittenCopies_451(t *testing.T) {
	newLiveJournal(t)
	state := t.TempDir()
	for _, name := range []string{".log-crash-123", ".log-snapshot-456"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(state, "access-token"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := startCrashBoot(t, "boot-temps", state)
	b.end()
	for _, name := range []string{".log-crash-123", ".log-snapshot-456"} {
		if _, err := os.Stat(filepath.Join(state, name)); !os.IsNotExist(err) {
			t.Fatalf("%s survived the start", name)
		}
	}
	if _, err := os.Stat(filepath.Join(state, "access-token")); err != nil {
		t.Fatal("another file of the state directory was removed")
	}
}

// A crash copy of an earlier boot is replaced by the first crash of this one, which does not
// carry the earlier boot's stop along.
func TestCrashLogNewBootStartsAFreshCopy_451(t *testing.T) {
	j := newLiveJournal(t)
	state := t.TempDir()
	cu, ck := crashLines(60, "451-old-boot")
	j.set(joinLines(cu, engineLines(5, 58, "old")), ck)
	b := startCrashBoot(t, "boot-old", state)
	b.engineStopped(5, 60)
	b.wait("crash")
	b.end()
	cu, ck = crashLines(80, "451-new-boot")
	j.set(joinLines(cu, engineLines(5, 78, "new")), ck)
	b = startCrashBoot(t, "boot-new", state)
	b.engineStopped(5, 80)
	b.wait("crash")
	text, err := readLogSnapshot(filepath.Join(state, logCrashFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(text, []byte("451-new-boot")) || bytes.Contains(text, []byte("451-old-boot")) || !bytes.HasPrefix(text, []byte("# enginex-log-crash boot=boot-new ")) || crashStops(text) != 1 {
		t.Fatalf("crash copy after a new boot's crash:\n%.1500s", text)
	}
}

// The copy holds no credential, as the other copies do not.
func TestCrashLogRedactsCredentials_451(t *testing.T) {
	j := newLiveJournal(t)
	state := t.TempDir()
	cu, ck := crashLines(60, "451-redact")
	j.set(joinLines(cu, []journalLine{{sec: crashBootT0 + 58, unit: "enginex-stream-sync.service", message: "stream-sync: Authorization: Bearer PRIVATE_TOKEN_451"}}, engineLines(5, 56, "r")), ck)
	b := startCrashBoot(t, "boot-redact", state)
	b.engineStopped(5, 60)
	b.wait("crash")
	raw, _ := os.ReadFile(filepath.Join(state, logCrashFile))
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	text.ReadFrom(z)
	if bytes.Contains(text.Bytes(), []byte("PRIVATE_TOKEN_451")) || !bytes.Contains(text.Bytes(), []byte("451-redact")) {
		t.Fatalf("crash copy:\n%s", text.String())
	}
	if st, _ := os.Stat(filepath.Join(state, logCrashFile)); st.Mode().Perm() != 0o600 {
		t.Fatalf("crash copy mode %v", st.Mode().Perm())
	}
}

// stopVerdict only weighs the lines of the Engine that stopped.
func TestCrashLogVerdictWindow_451(t *testing.T) {
	x := newLogExport("", 1<<20, 1<<20)
	add := func(sec int64, unit, msg string) {
		e := exportEntry{Message: []byte(strconv.Quote(msg)), Unit: []byte(strconv.Quote(unit)), Timestamp: []byte(strconv.Quote(fmt.Sprint(sec * 1_000_000)))}
		x.add(e, append(append([]string{}, logEngineUnits...), logEventUnits...), fromUnits)
	}
	add(crashBootT0+100, "engine.service", "engine-ui-guard: Engine stopped by its service (restart or shutdown)")
	add(crashBootT0+10, "engine.service", "engine-ui-guard: Engine exited with signal 6")
	if reason, unexpected, found := x.stopVerdict((crashBootT0 + 50) * 1_000_000); !found || unexpected {
		t.Fatalf("a service stop read as %q (unexpected=%v found=%v)", reason, unexpected, found)
	}
	if reason, unexpected, _ := x.stopVerdict((crashBootT0 + 5) * 1_000_000); !unexpected || reason != "Engine exited with signal 6" {
		t.Fatalf("the crash in the window read as %q", reason)
	}
}

// What one crash copy costs: the 1,000 busy Engine lines journalctl hands it (the stand-in here
// ignores --lines, so it holds exactly that many),
// sorted, compressed and written. CPU per copy on the build host; a deck core is a few times slower.
func BenchmarkCrashCopy(b *testing.B) {
	j := newLiveJournal(b)
	setBootID(b, "boot-bench")
	var lines []journalLine
	n, _ := strconv.Atoi(strings.TrimPrefix(logCrashLines, "--lines="))
	for i := 0; i < n; i++ {
		lines = append(lines, journalLine{sec: crashBootT0 + 600 - int64(i)/10, unit: "engine.service", message: "[ ] [ 0xffff4e8f07d0 ] browse row " + letters(i) + " " + strings.Repeat("y", 60) + "      [EMain ] [air.planck.library]"})
	}
	cu, ck := crashLines(601, "451-bench")
	j.set(joinLines(cu, lines), ck)
	state := b.TempDir()
	s := New(Config{AccessToken: "console-code", UIDir: b.TempDir(), StateDir: state}, nil)
	defer s.Close()
	stop := engineStop{PID: 1120, Started: time.Unix(crashBootT0+5, 0), At: time.Unix(crashBootT0+601, 0)}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		os.Remove(filepath.Join(state, logCrashFile))
		if saved, _, err := s.saveCrashCopy(context.Background(), stop, true); !saved || err != nil {
			b.Fatalf("saved=%v err=%v", saved, err)
		}
	}
	b.StopTimer()
	st, _ := os.Stat(filepath.Join(state, logCrashFile))
	b.ReportMetric(float64(st.Size()), "bytes/copy")
}

// A stop that was asked for (every shutdown, every restart from the console) costs one short look at
// the units' newest lines, not a copy's read: at deck speed the full read held up the copy stream-sync
// saves when it is stopped next by almost 2 s. A crash still gets the full read after that look.
func TestCrashLogRequestedStopLooksOnlyAtTheNewestLines_451(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []journalLine
		reads []string // the --lines of each journalctl, in order
	}{
		{"service stop", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine stopped by its service (restart or shutdown)"},
		}, []string{"--lines=200"}},
		{"crash", []journalLine{
			{sec: crashBootT0 + 60, unit: "engine.service", message: "engine-ui-guard: Engine exited with signal 11"},
		}, []string{"--lines=200", "--lines=400", "--lines=400", "--lines=1000"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newLiveJournal(t)
			args := filepath.Join(t.TempDir(), "args")
			script := filepath.Join(j.dir, "bin", "journalctl")
			old, _ := os.ReadFile(script)
			if err := os.WriteFile(script, bytes.Replace(old, []byte("#!/bin/sh\n"), []byte("#!/bin/sh\necho \"$*\" >> '"+args+"'\n"), 1), 0o755); err != nil {
				t.Fatal(err)
			}
			j.set(joinLines(tc.lines, engineLines(5, 58, "probe")), nil)
			b := startCrashBoot(t, "boot-probe", t.TempDir())
			b.engineStopped(5, 60)
			b.wait("crash", "crash-skipped")
			got, _ := os.ReadFile(args)
			var reads []string
			for _, l := range strings.Split(strings.TrimSpace(string(got)), "\n") {
				for _, f := range strings.Fields(l) {
					if strings.HasPrefix(f, "--lines=") {
						reads = append(reads, f)
					}
				}
			}
			if strings.Join(reads, " ") != strings.Join(tc.reads, " ") {
				t.Fatalf("a %s read %v, want %v:\n%s", tc.name, reads, tc.reads, got)
			}
			if tc.name == "service stop" && strings.Contains(string(got), "--dmesg") {
				t.Fatal("the first look read the kernel's lines")
			}
		})
	}
}

// A log copy's read on a real deck journal (ENGINEX_LOG_FIXTURE: journalctl's JSON of a copy's units read,
// as tools/az01-packer/log-copy-sandbox.sh keeps it); skipped without one.
func BenchmarkSnapshotRealJournal(b *testing.B) {
	fixture := os.Getenv("ENGINEX_LOG_FIXTURE")
	if fixture == "" {
		b.Skip("ENGINEX_LOG_FIXTURE not set")
	}
	dir := b.TempDir()
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n*--dmesg*|*--identifier=*) : ;;\n*) cat '%s' ;;\nesac\n", fixture)
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte(script), 0o755); err != nil {
		b.Fatal(err)
	}
	b.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x := newLogExport("console-code", logSnapshotEvents, logSnapshotRecent)
		if err := x.collect(context.Background(), logSnapshotLines, logSnapshotReadLimit); err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(x.read), "lines")
	}
}

// #451 review: a crash copy whose directory sync failed was reported as saved, although a hard reset
// may then lose its rename. It is reported as not saved, and stream-sync's log says why.
func TestCrashLogNotMadeDurableIsNotSaved_451(t *testing.T) {
	j := newLiveJournal(t)
	cu, ck := crashLines(60, "451-not-durable")
	j.set(joinLines(cu, engineLines(5, 58, "nd")), ck)
	setBootID(t, "boot-not-durable")
	old := logSyncDir
	logSyncDir = func(string) error { return syscall.EIO }
	t.Cleanup(func() { logSyncDir = old })
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), logCrashBudget)
	defer cancel()
	stop := engineStop{PID: 1120, Started: time.Unix(crashBootT0+5, 0), At: time.Unix(crashBootT0+60, 0)}
	saved, _, err := s.saveCrashCopy(ctx, stop, false)
	if saved || err == nil || !strings.Contains(err.Error(), "durable") {
		t.Fatalf("a crash copy whose directory sync failed: saved=%v err=%v, want not saved with the reason", saved, err)
	}
}

// A stop known only from the guard's record (no PID, no start): the copy reads the 30 s before it; a
// copy saved after the record already holds that stop and is not saved again.
func TestCrashLogFromTheGuardRecord_451(t *testing.T) {
	j := newLiveJournal(t)
	cu, ck := crashLines(60, "451-record")
	j.set(joinLines(cu, engineLines(5, 58, "rec")), ck)
	setBootID(t, "boot-record")
	state := t.TempDir()
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: state}, nil)
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), logCrashBudget)
	defer cancel()
	at := time.Now()
	saved, reason, err := s.saveCrashCopy(ctx, engineStop{At: time.Unix(crashBootT0+60, 0), FromRecord: true}, false)
	if !saved || err != nil || !strings.Contains(reason, "signal 11") {
		t.Fatalf("a stop from the guard's record: saved=%v reason=%q err=%v", saved, reason, err)
	}
	before, _ := os.ReadFile(filepath.Join(state, logCrashFile))
	saved, _, err = s.saveCrashCopy(ctx, engineStop{At: at.Add(-time.Second), FromRecord: true}, false)
	after, _ := os.ReadFile(filepath.Join(state, logCrashFile))
	if saved || err != nil || !bytes.Equal(before, after) {
		t.Fatalf("a record the copy already holds was saved again: saved=%v err=%v", saved, err)
	}
}
