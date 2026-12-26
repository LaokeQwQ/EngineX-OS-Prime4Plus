"""Replay real deck log downloads into a sandbox's journal, as a long session on a deck wrote them (#451).

Usage: python3 -I log-copy-replay.py --unit engine.service --lines 30000 --seconds 110 <download.txt ...>

Reads the "<time> <unit>: <message>" lines of Web Console log downloads, keeps the given unit's messages
and prints them again and again until --lines are out, paced over --seconds (journald's per-unit rate limit
is 10,000 lines in 30 s). Engine's lines are what a deck's journal holds: a deck runs Engine with
"-loggerOptions Type, Message, Thread, Category", so "[T] <message padded to 150> [<thread, 15>] [<category,
24>]"; downloads before 5.4.0.4 keep that padding, later ones squeeze it out, and it goes back in here, so
the redaction and the space compaction see a deck's line. Pipe the output into systemd-cat in the unit's
cgroup. Sandbox use only; it never writes anywhere but stdout.
"""
import argparse
import re
import sys
import time

LINE = re.compile(r"^\d{4}-\d\d-\d\dT[\d:.]+Z (\S+?): (.*)$")
ENGINE = re.compile(r"^(\[[A-Z ]\]) (.*) \[([^\]]*)\] \[([^\]]*)\]$")


def messages(paths, unit):
    out = []
    for path in paths:
        with open(path, encoding="utf-8", errors="replace") as f:
            for raw in f:
                m = LINE.match(raw.rstrip("\n"))
                if m and m.group(1) == unit and m.group(2):
                    out.append(m.group(2))
    return out


def raw_engine(msg):
    m = ENGINE.match(msg)
    if not m or "  " in msg:
        return msg  # padded already, or not one of Engine's column lines
    return "%s %-150s [%-15s] [%-24s]" % (m.group(1), m.group(2), m.group(3).strip()[:15], m.group(4).strip()[:24])


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--unit", required=True)
    ap.add_argument("--lines", type=int, required=True)
    ap.add_argument("--seconds", type=float, required=True)
    ap.add_argument("files", nargs="+")
    a = ap.parse_args()
    msgs = messages(a.files, a.unit)
    if not msgs:
        sys.exit("no %s lines in %s" % (a.unit, " ".join(a.files)))
    msgs.reverse()  # downloads are newest first; a journal is written oldest first
    start = time.monotonic()
    for i in range(a.lines):
        msg = msgs[i % len(msgs)]
        sys.stdout.write((raw_engine(msg) if a.unit == "engine.service" else msg) + "\n")
        if i % 50 == 49:
            sys.stdout.flush()
            ahead = start + a.seconds * (i + 1) / a.lines - time.monotonic()
            if ahead > 0:
                time.sleep(ahead)
    sys.stdout.flush()


if __name__ == "__main__":
    main()
