"""#451 crash-log sandbox: the second boot's log download must show the first boot's crash.

Usage: python3 -I crash-log-sandbox-check.py <board dir> <stream-sync unit>
Reads <board dir>/export.txt (written by crash-log-sandbox.sh) and prints CRASHLOG PASS|FAIL lines.
"""
import re
import sys
from pathlib import Path


def section(body, title):
    i = body.find("== " + title)
    if i < 0:
        return ""
    rest = body[i + 3:]
    j = rest.find("\n== ")
    return rest if j < 0 else rest[:j]


def main():
    board_dir, unit = Path(sys.argv[1]), sys.argv[2]
    mode = sys.argv[3] if len(sys.argv) > 3 else "crash"
    board = board_dir.name
    body = (board_dir / "export.txt").read_text(errors="replace")
    crash = section(body, "Last crash")
    ok = True

    def check(cond, what):
        nonlocal ok
        print("CRASHLOG %s|%s|%s|" % ("PASS" if cond else "FAIL", board, what))
        ok = ok and cond

    if mode == "term":
        tail = (board_dir / "boot1-engine.txt").read_text(errors="replace")
        check("Engine stopped by its service" in tail, "the guard logged the service stop")
        quit_lines = [l for l in tail.splitlines() if "quit with reason" in l or "Crash with" in l]
        check(not quit_lines, "Engine logged no quit reason or crash at SIGTERM: %r" % quit_lines[:2])
        check(not (board_dir / "log-crash.txt.gz").exists() and "== Last crash" not in body,
              "no crash copy was written and the next download has no Last crash")
        return 0 if ok else 1

    first = crash.split("\n", 1)[0] if crash else ""
    check(bool(crash), "the download has a Last crash section: " + first[:160])
    check("an earlier boot" in first, "it is the earlier boot's")
    check("engine-ui-guard: Engine exited with signal 11" in crash, "it holds the guard's exit line (signal 11)")
    check("sandbox 451: the last line before the crash" in crash, "it holds the line logged just before the crash")
    engine_lines = len(re.findall(r"^\S+ engine\.service: ", crash, re.M))
    check(engine_lines >= 20, "it holds %d engine.service lines from before the crash" % engine_lines)
    check(re.search(r"^-- Engine stop at \S+: Engine exited with signal 11 --$", crash, re.M) is not None,
          "its stop header names the signal")
    # The crash came 30 s after the start: no periodic copy existed, so the previous boot shows nothing.
    check("== Previous boot" not in body, "no periodic copy existed (crash before the 2-minute save)")
    events = section(body, "Events this boot")
    check("Engine exited with signal 11" not in events, "this boot's own events do not have it (the RAM journal was reset)")
    check(len(body.encode()) <= 3 << 20, "the download is %d bytes, within 3 MiB" % len(body.encode()))
    stream = section(body, "Recent log")
    check(unit + ":" in stream or "stream-sync" in stream, "this boot's stream-sync lines are in the recent log")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
