package webui

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What journald adds to every entry; journalctl prints it unless --output-fields narrows the
// output. Lengths are those of a real PRIME 4 G2 entry (about 1.3 KiB in all).
var journalMetadata = map[string]string{
	"__CURSOR":                   "s=6c1d0e8f3b8a4d2e9f7c5b3a1d0e8f6c;i=1a2b3;b=0f1e2d3c4b5a69788796a5b4c3d2e1f0;m=4c4b40;t=62d6f7e8a9b0c;x=9f8e7d6c5b4a3928",
	"__MONOTONIC_TIMESTAMP":      "5000000",
	"_BOOT_ID":                   "0f1e2d3c4b5a69788796a5b4c3d2e1f0",
	"_MACHINE_ID":                "1234567890abcdef1234567890abcdef",
	"_HOSTNAME":                  "prime4g2",
	"_TRANSPORT":                 "stdout",
	"PRIORITY":                   "6",
	"SYSLOG_FACILITY":            "3",
	"SYSLOG_IDENTIFIER":          "Engine",
	"_UID":                       "0",
	"_GID":                       "0",
	"_COMM":                      "Engine",
	"_EXE":                       "/usr/Engine/Engine",
	"_CMDLINE":                   "/usr/Engine/Engine -d0 -loggerOptions Type, Message, Thread, Category, SplitLongLines -extraDriveDir=/data/enginex/stream-save -demoDriveDir=/usr/Engine/Content/DemoDevice",
	"_CAP_EFFECTIVE":             "1ffffffffff",
	"_SELINUX_CONTEXT":           "kernel",
	"_SYSTEMD_CGROUP":            "/system.slice/engine.service",
	"_SYSTEMD_SLICE":             "system.slice",
	"_SYSTEMD_INVOCATION_ID":     "8a7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d",
	"_STREAM_ID":                 "3d4c5b6a79887766554433221100ffee",
	"_PID":                       "1120",
	"_SOURCE_REALTIME_TIMESTAMP": "1797600000000000",
	"_RUNTIME_SCOPE":             "system",
	"_SYSTEMD_OWNER_UID":         "0",
	"_SYSTEMD_USER_SLICE":        "-.slice",
	"_AUDIT_LOGINUID":            "4294967295",
	"_AUDIT_SESSION":             "4294967295",
	"CODE_FILE":                  "../src/core/journal-file-metadata-padding-for-a-realistic-entry-size.c",
	"CODE_LINE":                  "1234",
	"CODE_FUNC":                  "journal_entry_metadata_padding_for_a_realistic_size",
	"INVOCATION_ID":              "8a7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d",
}

type journalLine struct {
	sec     int64
	unit    string // the unit that wrote it; "systemd:<unit>" for PID 1's lines about <unit>
	message string
	kernel  bool
	prio    string
	ident   string // SYSLOG_IDENTIFIER (logger -t)
}

// writeJournal writes lines (newest first, as --reverse reads) twice: as journalctl prints
// them with --output-fields (small) and without it (full).
func writeJournal(t testing.TB, dir string, lines []journalLine) (small, full string) {
	t.Helper()
	var s, f bytes.Buffer
	// journalctl prints every entry's cursor and monotonic time: here stable across rewrites of the
	// journal (an entry keeps them when newer lines come in front of it).
	cursors, monos := make([]string, len(lines)), make([]int64, len(lines))
	seen := map[string]int{}
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		id := fmt.Sprintf("%x;m=%08x", l.sec, crc32.ChecksumIEEE([]byte(l.unit+"\x00"+l.message)))
		cursors[i] = fmt.Sprintf("s=test;t=%s;n=%d", id, seen[id])
		monos[i] = l.sec*1_000_000 + int64(seen[id])
		seen[id]++
	}
	for i, l := range lines {
		e := map[string]string{"MESSAGE": l.message, "__REALTIME_TIMESTAMP": strconv.FormatInt(l.sec*1_000_000, 10),
			"__CURSOR": cursors[i], "__MONOTONIC_TIMESTAMP": strconv.FormatInt(monos[i], 10)}
		switch {
		case l.kernel:
			e["_TRANSPORT"] = "kernel"
			e["PRIORITY"] = l.prio
		case strings.HasPrefix(l.unit, "systemd:"):
			e["_SYSTEMD_UNIT"], e["UNIT"], e["_PID"] = "init.scope", strings.TrimPrefix(l.unit, "systemd:"), "1"
		default:
			e["_SYSTEMD_UNIT"] = l.unit
		}
		if l.ident != "" {
			e["SYSLOG_IDENTIFIER"] = l.ident
		}
		b, _ := json.Marshal(e)
		s.Write(append(b, '\n'))
		for k, v := range journalMetadata {
			if _, ok := e[k]; !ok {
				e[k] = v
			}
		}
		b, _ = json.Marshal(e)
		f.Write(append(b, '\n'))
	}
	small, full = filepath.Join(dir, "small.json"), filepath.Join(dir, "full.json")
	if err := os.WriteFile(small, s.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, f.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return small, full
}

// fakeDeckJournal installs a journalctl that answers like the deck's: --dmesg reads the
// kernel's lines, --unit=edisksd.service the storage units, and the Engine read prints
// small entries only when it asks for --output-fields.
func fakeDeckJournal(t *testing.T, engine, kernel []journalLine) {
	t.Helper()
	fakeDeckJournalActivate(t, engine, kernel, nil)
}

// fakeDeckJournalActivate also answers --identifier=enginex-boot-activate with activate.
func fakeDeckJournalActivate(t *testing.T, engine, kernel, activate []journalLine) {
	t.Helper()
	dir := t.TempDir()
	small, full := writeJournal(t, dir, engine)
	adir := filepath.Join(dir, "a")
	if err := os.Mkdir(adir, 0o700); err != nil {
		t.Fatal(err)
	}
	asmall, _ := writeJournal(t, adir, activate)
	kdir := filepath.Join(dir, "k")
	if err := os.Mkdir(kdir, 0o700); err != nil {
		t.Fatal(err)
	}
	ksmall, _ := writeJournal(t, kdir, kernel)
	storage := filepath.Join(dir, "storage.json")
	if err := os.WriteFile(storage, unitLogEntry("edisksd.service", "mounted 8:18 at /media/STICK"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n*--dmesg*) cat '%s' ;;\n*--identifier=enginex-boot-activate*) cat '%s' ;;\n*--unit=edisksd.service*) cat '%s' ;;\n*--output-fields=*) cat '%s' ;;\n*) cat '%s' ;;\nesac\n", ksmall, asmall, storage, small, full)
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func downloadLogText(t *testing.T, s *Server) string {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/logs", nil)
	req.Header.Set("Authorization", "Bearer console-code")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("download: %d %s", w.Code, w.Body.String())
	}
	if w.Body.Len() > logDownloadLimit {
		t.Fatalf("download is %d bytes, over %d", w.Body.Len(), logDownloadLimit)
	}
	return w.Body.String()
}

// Words without digits, so each line is its own message and is not collapsed as a repeat.
func letters(i int) string {
	var b []byte
	for {
		b = append(b, byte('a'+i%26))
		i /= 26
		if i == 0 {
			return string(b)
		}
	}
}

func section(body, title string) string {
	i := strings.Index(body, "== "+title)
	if i < 0 {
		return ""
	}
	rest := body[i+3:]
	if j := strings.Index(rest, "\n== "); j >= 0 {
		return rest[:j]
	}
	return rest
}

func setBootID(t testing.TB, id string) {
	t.Helper()
	old := logBootIDPath
	logBootIDPath = filepath.Join(t.TempDir(), "boot_id")
	if err := os.WriteFile(logBootIDPath, []byte(id+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logBootIDPath = old })
}

// #451: an hour of a PRIME 4 G2 at one Engine line a second, an Engine crash at the start of
// that hour. The old download read full journal entries and stopped at 4 MiB of them (about
// 2,800 lines, under an hour) and dropped systemd's line about the crash (init.scope).
func TestLogDownloadKeepsTheLastHourAndEngineExits_451(t *testing.T) {
	setBootID(t, "boot-now")
	const now = 1797600000
	var lines []journalLine
	for i := 0; i < 3600; i++ {
		lines = append(lines, journalLine{sec: now - int64(i), unit: "engine.service", message: "[W] deck screen note " + letters(i) + "                                  [EMain          ] [qml                     ]"})
	}
	lines = append(lines,
		journalLine{sec: now - 3601, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=killed, status=11/SEGV"},
		journalLine{sec: now - 3602, unit: "engine.service", message: "[W] EngineX load step=carrier action=open scope=beatport loggedIn=false"},
		journalLine{sec: now - 3603, unit: "systemd:sshd.service", message: "sshd.service: Deactivated successfully."},
	)
	fakeDeckJournal(t, lines, nil)
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	body := downloadLogText(t, s)
	events := section(body, "Events this boot")
	crash := "systemd: engine.service: Main process exited, code=killed, status=11/SEGV"
	if !strings.Contains(events, crash) || !strings.Contains(events, "EngineX load step=carrier action=open scope=beatport loggedIn=false") {
		t.Fatalf("the Engine exit and the sign-in step are not among the events:\n%.2000s", events)
	}
	oldest := time.Unix(now-3599, 0).UTC().Format(time.RFC3339Nano) + " engine.service: [W] deck screen note " + letters(3599) + " [EMain ] [qml ]"
	if !strings.Contains(section(body, "Recent log"), oldest) {
		t.Fatal("the recent log does not reach back an hour")
	}
	if !strings.Contains(body, "engine_exits=1") {
		t.Fatalf("the header does not count the Engine exit:\n%.600s", body)
	}
	if strings.Contains(body, "sshd") {
		t.Fatal("PID 1's lines about a unit outside the download were exported")
	}
}

// #451: the user's second log hit the export limit in Engine's start-up flood ("Processing
// history lists" twice per list, 1,381 lists). The flood is collapsed, the lines before it
// and the kernel's crash line stay, the kernel's ordinary lines do not.
func TestLogDownloadEventsSurviveAStartupFlood_451(t *testing.T) {
	setBootID(t, "boot-now")
	const now = 1797600000
	var lines []journalLine
	for i := 0; i < 200; i++ {
		lines = append(lines, journalLine{sec: now - int64(i), unit: "engine.service", message: "[ ] browse row " + letters(i)})
	}
	sec := int64(now - 200)
	for i := 0; i < 15000; i++ {
		lines = append(lines,
			journalLine{sec: sec, unit: "engine.service", message: fmt.Sprintf(`[ ] [ 0xffff4e8f07d0 ] Progress message: "Processing history lists (%d/1381)"      [EMain ] [air.planck.jobcontroller]`, i%1381)},
			journalLine{sec: sec, unit: "engine.service", message: fmt.Sprintf(`[ ] [ 0xffff4e8f07d0 ] Progress: 0.%06d      [EMain ] [air.planck.jobcontroller]`, i)})
	}
	lines = append(lines,
		journalLine{sec: sec - 1, unit: "engine.service", message: `[W] Tidal: handleErrors: Response with status 401, substatus: 1005, request repeat count: 0, error description: "Missing auth parameter". Triggering logout.`},
		journalLine{sec: sec - 2, unit: "enginex-stream-sync.service", message: "stream-sync: load track=1025 provider=beatport step=stream result=failed"},
		journalLine{sec: sec - 4, unit: "engine.service", message: "Starting application ..."},
	)
	kernel := []journalLine{
		{sec: now - 50, kernel: true, prio: "6", message: "Engine[1120]: unhandled level 2 translation fault (11) at 0x00000000, esr 0x92000006"},
		{sec: now - 60, kernel: true, prio: "6", message: "usb 1-1: new high-speed USB device number 3 using xhci-hcd"},
		{sec: sec - 3, kernel: true, prio: "3", message: "Out of memory: Killed process 1120 (Engine) total-vm:2048000kB"},
	}
	fakeDeckJournal(t, lines, kernel)
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	body := downloadLogText(t, s)
	events := section(body, "Events this boot")
	for _, want := range []string{"Triggering logout.", "kernel: Engine[1120]: unhandled level 2 translation fault", "step=stream result=failed", "engine.service: Starting application ..."} {
		if !strings.Contains(events, want) {
			t.Errorf("events lack %q", want)
		}
	}
	// The kernel is read apart; its lines fall into place by time among Engine's.
	order := []string{"kernel: Engine[1120]: unhandled", "Triggering logout.", "step=stream result=failed", "kernel: Out of memory: Killed process 1120", "engine.service: Starting application ..."}
	for i := 1; i < len(order); i++ {
		if a, b := strings.Index(events, order[i-1]), strings.Index(events, order[i]); a < 0 || b < 0 || a > b {
			t.Errorf("events out of time order: %q (%d) before %q (%d)", order[i-1], a, order[i], b)
		}
	}
	if strings.Contains(body, "new high-speed USB device") {
		t.Error("an ordinary kernel line was exported")
	}
	recent := section(body, "Recent log")
	if n := strings.Count(recent, "Processing history lists"); n > logRepeatKeep {
		t.Errorf("the start-up flood fills the recent log: %d copies", n)
	}
	if !strings.Contains(recent, "Starting application ...") || !strings.Contains(recent, "browse row "+letters(199)) {
		t.Error("the recent log lost the lines around the flood")
	}
	if !strings.Contains(body, "# repeated ") || !strings.Contains(body, "Processing history lists (#/#)") {
		t.Errorf("the collapsed flood is not counted:\n%.1200s", body)
	}
	if !strings.HasSuffix(body, logTruncated) {
		t.Error("a download that left lines out does not say so")
	}
}

// #506: what was late at each gap in the sound stands in the events, however many there were in an evening: one line of a kind is as good as another
// for most messages, but not for these.
func TestLogDownloadKeepsWhatWasLateAtEachGap_506(t *testing.T) {
	setBootID(t, "boot-now")
	const now = 1797600000
	var lines []journalLine
	for i := range 40 {
		lines = append(lines, journalLine{sec: int64(now - 60*i), unit: "engine.service", message: fmt.Sprintf("engine-ui-hook: that gap: the card took %d.1 ms, then 0.0 ms until the sound was begun, 0.5 ms for it", i)})
	}
	fakeDeckJournal(t, lines, nil)
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	body := downloadLogText(t, s)
	if n := strings.Count(section(body, "Events this boot"), "that gap: the card took "); n != 40 {
		t.Errorf("%d of 40 gaps in the events", n)
	}
	if n := strings.Count(section(body, "Recent log"), "that gap: the card took "); n > logRepeatKeep+1 {
		t.Errorf("%d of them in the recent log as well", n)
	}
}

// #506: so do the moments in which the screen stood still, and what became of Key Lock on a record: a DJ notes the time and sends the log of the evening.
func TestLogDownloadKeepsScreenAndKeyLock_506(t *testing.T) {
	setBootID(t, "boot-now")
	const now = 1797600000
	var lines []journalLine
	for i := range 30 {
		lines = append(lines, journalLine{sec: int64(now - 120*i), unit: "engine.service", message: fmt.Sprintf("engine-ui-hook: the screen stood still for %d ms: a picture was asked for after 16 ms; drawing: 3 ms of work, 240 ms ready for a core; main thread: 0 ms of work, 3 ms ready, in call 336; busy then: OfflineAnalyzer/1", 200+i)},
			journalLine{sec: int64(now - 120*i - 60), unit: "engine.service", message: fmt.Sprintf("engine-ui-hook: DVS: Key Lock: deck 3 let go of it for a hand %d, for a click 1, without its record 0; kept it over a click 4, over a scratch of Engine's 0", i)})
	}
	fakeDeckJournal(t, lines, nil)
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	events := section(downloadLogText(t, s), "Events this boot")
	if a, b := strings.Count(events, "the screen stood still for "), strings.Count(events, "DVS: Key Lock: deck 3"); a != 30 || b != 30 {
		t.Errorf("%d and %d of 30 in the events", a, b)
	}
}

// #451: the journal is in RAM on these decks, so the hour before a reboot was gone. The
// copy saved during the boot (and when stream-sync stops) is in the next boot's download,
// and it holds no credential.
func TestLogDownloadIncludesThePreviousBoot_451(t *testing.T) {
	const now = 1797600000
	setBootID(t, "boot-before")
	state := t.TempDir()
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: state}, nil)
	defer s.Close()
	fakeDeckJournal(t, []journalLine{
		{sec: now - 10, unit: "engine.service", message: "[W] EngineX load step=carrier action=open scope=beatport loggedIn=false"},
		{sec: now - 20, unit: "enginex-stream-sync.service", message: "stream-sync: Authorization: Bearer PRIVATE_TOKEN_451"},
		{sec: now - 30, unit: "systemd:engine.service", message: "engine.service: Main process exited, code=killed, status=6/ABRT"},
	}, nil)
	if err := s.saveLogSnapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, logSnapshotFile)
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("saved copy: %v %v", st, err)
	}
	raw, _ := os.ReadFile(path)
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(z)
	if !bytes.HasPrefix(text, []byte("# enginex-log-snapshot boot=boot-before ")) || bytes.Contains(text, []byte("PRIVATE_TOKEN_451")) {
		t.Fatalf("saved copy:\n%s", text)
	}

	// The deck reboots; stream-sync starts and finds the copy of the boot before.
	setBootID(t, "boot-after")
	fakeDeckJournal(t, []journalLine{{sec: now + 100, unit: "engine.service", message: "Starting application ..."}}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // stopped at once: it still keeps the old copy and saves this boot's
	s.KeepLogSnapshots(ctx)
	for name, boot := range map[string]string{logSnapshotPrevious: "boot-before", logSnapshotFile: "boot-after"} {
		b, err := readLogSnapshot(filepath.Join(state, name))
		if got, _ := snapshotBoot(b); err != nil || got != boot {
			t.Fatalf("%s: boot %q, want %q (%v)", name, got, boot, err)
		}
	}
	body := downloadLogText(t, s)
	prev := section(body, "Previous boot")
	if !strings.Contains(prev, "EngineX load step=carrier action=open scope=beatport loggedIn=false") || !strings.Contains(prev, "status=6/ABRT") {
		t.Fatalf("the previous boot is missing:\n%.2000s", body)
	}
	if strings.Contains(body, "PRIVATE_TOKEN_451") {
		t.Fatal("a credential reached the download")
	}
	if !strings.Contains(section(body, "Recent log"), "Starting application ...") {
		t.Fatal("this boot's log is missing")
	}
}

// A copy is never written onto a nearly full /data, and a copy of this same boot (stream-sync
// restarted) is not shown as the previous boot.
func TestLogSnapshotOnlyForAnotherBoot_451(t *testing.T) {
	setBootID(t, "boot-same")
	state := t.TempDir()
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: state}, nil)
	defer s.Close()
	fakeDeckJournal(t, []journalLine{{sec: 1797600000, unit: "engine.service", message: "Starting application ..."}}, nil)
	if err := s.saveLogSnapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.rotateLogSnapshot()
	if _, err := os.Stat(filepath.Join(state, logSnapshotPrevious)); !os.IsNotExist(err) {
		t.Fatal("a copy of this boot was moved to the previous boot")
	}
	if text, _ := s.previousBootLog(); len(text) != 0 {
		t.Fatal("this boot's copy shown as the previous boot")
	}
	if body := downloadLogText(t, s); strings.Contains(body, "== Previous boot") {
		t.Fatal("download shows a previous boot that is this one")
	}
}

// journalctl stuck behind a busy deck: the download keeps what it read by its deadline and
// a field journald stores as an array (binary or repeated) is skipped, not an error.
func TestScanJournalKeepsWhatItReadAtTheDeadline_451(t *testing.T) {
	dir := t.TempDir()
	entries := `{"MESSAGE":"first","_SYSTEMD_UNIT":"engine.service","__REALTIME_TIMESTAMP":"1797600000000000"}
{"MESSAGE":[104,105],"_SYSTEMD_UNIT":["engine.service","x"],"__REALTIME_TIMESTAMP":"1797600000000001"}
{"MESSAGE":"second","_SYSTEMD_UNIT":"engine.service","__REALTIME_TIMESTAMP":"1797600000000002"}
`
	fixture := filepath.Join(dir, "j.json")
	if err := os.WriteFile(fixture, []byte(entries), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte("#!/bin/sh\ncat '"+fixture+"'\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	x := newLogExport("", 1<<20, 1<<20)
	start := time.Now()
	limited, err := scanJournal(ctx, []string{"--reverse"}, 1<<20, func(e exportEntry) bool { return x.add(e, logEngineUnits, fromUnits) })
	if err != nil || !limited || time.Since(start) > 10*time.Second {
		t.Fatalf("limited=%v err=%v after %s", limited, err, time.Since(start))
	}
	got := string(x.recent.bytes())
	if !strings.Contains(got, "engine.service: first") || !strings.Contains(got, "engine.service: second") || x.read != 2 {
		t.Fatalf("read %d lines: %q", x.read, got)
	}
}

// A journalctl that does not know --output-fields (systemd before 236) still gives a download.
func TestLogDownloadWithoutOutputFields_451(t *testing.T) {
	setBootID(t, "boot-now")
	dir := t.TempDir()
	_, full := writeJournal(t, dir, []journalLine{{sec: 1797600000, unit: "engine.service", message: "Starting application ..."}})
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *--output-fields=*) echo 'journalctl: unrecognized option' >&2; exit 1 ;; esac\ncat '%s'\n", full)
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	body := downloadLogText(t, s)
	if !strings.Contains(section(body, "Recent log"), "engine.service: Starting application ...") || !strings.Contains(body, "kernel=unavailable") {
		t.Fatalf("no fallback:\n%.800s", body)
	}
}

// The SYSTEM ONE of #451 "went back to stock" after a failed on-device update. A second-generation
// deck says why in boot-activate's lines ("EngineX OS stays off this boot"), which run under
// engine.service at boot but under a transient unit after an update: both are events, once each.
func TestLogDownloadKeepsTheGen2ActivationLines_451(t *testing.T) {
	setBootID(t, "boot-now")
	const now = 1797600000
	refused := "guarded activation failed, EngineX OS stays off this boot: bundle version 5.4.0.4 is not installed"
	atBoot := "boot-activate: the hooked Engine starts"
	fakeDeckJournalActivate(t, []journalLine{
		{sec: now - 5, unit: "engine.service", message: "Starting application ..."},
		{sec: now - 6, unit: "engine.service", ident: logActivateIdent, message: atBoot},
	}, nil, []journalLine{
		{sec: now - 2, unit: "run-u42.service", ident: logActivateIdent, message: refused},
		{sec: now - 6, unit: "engine.service", ident: logActivateIdent, message: atBoot},
	})
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	body := downloadLogText(t, s)
	events := section(body, "Events this boot")
	if !strings.Contains(events, "boot-activate: "+refused) {
		t.Fatalf("the activation refusal is not among the events:\n%.1500s", body)
	}
	if n := strings.Count(body, atBoot); n != 2 { // once in the events, once in the recent log
		t.Fatalf("an activation line logged under engine.service appears %d times, want 2 (events + recent)", n)
	}
}

// A failed on-device update was only on the deck's screen; stream-sync now logs it.
func TestUpdateFailureIsLogged_451(t *testing.T) {
	var buf syncBuffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.setUpdateProgress(0.42, "bundle install: not enough free space on /data", true)
	s.setUpdateProgress(1, "", true)
	got := buf.String()
	for _, want := range []string{"stream-sync: update: bundle install: not enough free space on /data (at 42%)", "stream-sync: update: installed"} {
		if !strings.Contains(got, want) {
			t.Fatalf("log lacks %q:\n%s", want, got)
		}
	}
}

// #583: the players' one line about an X1800 / X1850 stays in the log a unit can save, however much is written after it.
func TestMixerLineIsKeptAsAnEvent(t *testing.T) {
	const line = `[W] EngineX connect mixer=known channels=0 assigned=?/?/?/? asked=6+ page=open player=1 role=13 conflict=yes [EMain ] [qml ]`
	if !logEngineEventMaybe(line) || !logEngineEvent.MatchString(line) {
		t.Fatal("the line about the mixer is not kept")
	}
}
