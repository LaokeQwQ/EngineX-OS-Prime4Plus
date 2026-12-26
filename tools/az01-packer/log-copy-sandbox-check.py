"""#451 log copies at deck speed: what log-copy-sandbox.sh measured, and whether it fits.

Usage: python3 -I log-copy-sandbox-check.py <board dir> <stream-sync unit>
Reads the board's timeline-1.txt (log-copy-monitor.py and the script's own events) and export.txt (the
next boot's download). Prints LOGCOPY TIME / PASS / FAIL lines. "Fits" means well within the budget at
deck speed: the copy at the stop in at most 3 s of its 5 s, the periodic copy in at most 15 s of its 30 s,
both well inside the window their read has before the merge and the write (4 s and 27 s). "read=cut" in
a copy can also come from the read cap (12 MiB of journalctl output, about 20,000 of a deck's padded Engine
lines): that is reported, not failed, when the copy finished well inside its window.
"""
import re
import sys
from pathlib import Path

FINAL_BUDGET, FINAL_FITS = 5.0, 3.0
PERIODIC_BUDGET, PERIODIC_FITS = 30.0, 15.0


def section(body, title):
    i = body.find("== " + title)
    if i < 0:
        return ""
    rest = body[i + 3:]
    j = rest.find("\n== ")
    return rest if j < 0 else rest[:j]


def timeline(path):
    out = []
    for line in path.read_text().splitlines():
        t, _, rest = line.partition(" ")
        try:
            out.append((float(t), rest))
        except ValueError:
            pass
    return sorted(out)


def ticks(rest):
    m = re.search(r"ticks=(-?\d+)", rest)
    return int(m.group(1)) if m else -1


def main():
    b, unit = Path(sys.argv[1]), sys.argv[2]
    board = b.name
    ev = timeline(b / "timeline-1.txt")
    ok = True

    def check(cond, what):
        nonlocal ok
        print("LOGCOPY %s|%s|%s|" % ("PASS" if cond else "FAIL", board, what))
        ok = ok and cond

    def first(after, pred):
        return next(((t, r) for t, r in ev if t >= after and pred(r)), (None, None))

    lines = (b / "journal-engine-lines.txt").read_text().strip() if (b / "journal-engine-lines.txt").exists() else "?"
    print("LOGCOPY INFO|%s|the journal held %s engine.service lines at the periodic copy|" % (board, lines))
    boot = first(0, lambda r: r == "boot 1")[0]
    # The periodic copy: its first read to the new file.
    # (In a sandbox the kernel's and the activation's reads are over within the monitor's 20 ms.)
    p0, pr = first(boot, lambda r: r.startswith("start ") and re.search(r"--lines=(4000|30000)( |$)", r))
    p1, pf = first(p0 or 0, lambda r: r.startswith("file log-snapshot.txt.gz "))
    stop_e = first(boot, lambda r: r == "stop engine.service")[0]
    stop_s = first(boot, lambda r: r == "stop " + unit)[0]
    if p0 and p1 and (stop_s is None or p1 < stop_s):
        wall, cpu = p1 - p0, (ticks(pf) - ticks(pr)) / 100
        print("LOGCOPY TIME|%s|periodic copy|%.2f s wall, %.2f s CPU (budget %.0f s)|" % (board, wall, cpu, PERIODIC_BUDGET))
        check(wall <= PERIODIC_FITS, "the periodic copy takes %.2f s, within %.0f s of its %.0f s" % (wall, PERIODIC_FITS, PERIODIC_BUDGET))
    else:
        check(False, "no periodic copy before the stop")
    # Engine's stop: the crash watcher's reads (it finds a requested stop and writes nothing).
    if stop_e:
        reads = [(t, r) for t, r in ev if stop_e <= t <= stop_e + 10 and r.startswith("start ")
                 and re.search(r"--lines=(200|400|1000)( |$)", r)]
        if reads:
            pid = reads[-1][1].split()[1]
            end = first(reads[-1][0], lambda r: r.split()[:2] == ["end", pid])
            if end[0]:
                print("LOGCOPY TIME|%s|crash watcher at Engine's stop|%d reads, done %.2f s after the stop, %.2f s CPU|" % (
                    board, len(reads), end[0] - stop_e, (ticks(end[1]) - ticks(reads[0][1])) / 100))
    # The copy at the stop: from systemctl's SIGTERM to stream-sync to the new file.
    if stop_s:
        f1, ff = first(stop_s, lambda r: r.startswith("file log-snapshot.txt.gz "))
        before = [(t, r) for t, r in ev if t <= stop_s and "ticks=" in r]
        t0 = ticks(before[-1][1]) if before else -1
        if f1:
            wall = f1 - stop_s
            print("LOGCOPY TIME|%s|copy at the stop|%.2f s wall, %.2f s CPU (budget %.0f s)|" % (board, wall, (ticks(ff) - t0) / 100, FINAL_BUDGET))
            check(wall <= FINAL_FITS, "the copy at the stop takes %.2f s, within %.0f s of its %.0f s" % (wall, FINAL_FITS, FINAL_BUDGET))
        else:
            check(False, "no copy written at the stop")
    else:
        check(False, "the boot did not stop")
    body = (b / "export.txt").read_text(errors="replace")
    prev = section(body, "Previous boot")
    m = re.search(r"^# enginex-logs: .*? read=(\d+) lines \((\S+) \.\. (\S+)\)(.*)$", prev, re.M)
    check(bool(prev), "the next download has a Previous boot section")
    if m:
        cut = "read=cut" in m.group(4)
        print("LOGCOPY INFO|%s|the copy at the stop holds %s lines read (%s .. %s)%s|" % (
            board, m.group(1), m.group(2), m.group(3), ", read=cut (a read reached its deadline or the read cap)" if cut else ""))
    check("sandbox 451: the last line before the stop" in prev, "Previous boot holds the boot's last line")
    check("engine-ui-guard: Engine stopped by its service" in prev, "Previous boot holds Engine's stop")
    check("== Last crash" not in body, "the clean stop left no Last crash")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
