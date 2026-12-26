#!/usr/bin/env python3
"""SBX_KEEP=1 of dvs-sandbox.sh: Deck 4 of a PRIME 4 / PRIME 4+ goes on with its record when DVS is switched on and off for Deck 3.

  python3 -I dvs-keep-check.py <work directory>

hw.rec is five int16 a frame: master, booth, headphones, zone, and how the mixer hardware works (1 = as a computer's sound card, else as Engine sets it up).
Only Deck 4 has a track, so the master is Deck 4: a deck that stands still is silent. The probe's marks carry the deck's position in seconds.
"""
import array
from pathlib import Path
import re
import sys

RATE, STEP = 44100, 441  # 10 ms; the track is an 80 Hz tone, so any 12.5 ms of it are heard


def main():
    w = Path(sys.argv[1])
    data = (w / "hw.rec").read_bytes()
    raw = array.array("h", data[: len(data) // 10 * 10])
    master, way = raw[0::5], raw[4::5]
    marks = {m[0]: (int(m[2]) / 1000, float(m[1] or -1)) for m in re.findall(r"DVSSBX\|KEEP (\S+)(?: pos=([-\d.]+))? at=(\d+)\|", (w / "engine.log").read_text(errors="replace"))}
    bad = []

    def want(ok, text):
        print(("ok    " if ok else "FAIL  ") + text)
        if not ok:
            bad.append(text)

    want("QUIT" in marks and "ERROR" not in marks, "the session ran to its end: " + ", ".join(marks))
    changes = [i for i in range(1, len(way)) if (way[i] == 1) != (way[i - 1] == 1)]
    want(len(changes) == 2, "the mixer hardware sent CH3 once and went back once (changes at %s s)" % [round(i / RATE, 2) for i in changes])
    if len(changes) != 2 or bad:
        sys.exit("FAIL: " + "; ".join(bad))
    heard = [max(map(abs, master[i : i + 2 * STEP])) > 40 for i in range(0, len(master) - 2 * STEP, STEP)]
    for name, at in (("on", changes[0]), ("off", changes[1])):
        k, longest, run = at // STEP, 0, 0
        want(any(heard[k - 100 : k - 30]), "Deck 4 is heard before DVS goes %s" % name)
        for h in heard[k - 50 : k + 400]:
            run = 0 if h else run + 1
            longest = max(longest, run)
        want(longest <= 25, "it is silent for no longer than the change takes when DVS goes %s for Deck 3 (%.2f s)" % (name, longest * STEP / RATE))
    for a, b in (("dvs-on", "dvs-off"), ("dvs-off", "QUIT")):
        # Read from the user interface, which draws a few times a second on a busy host.
        seconds, moved = marks[b][0] - marks[a][0], marks[b][1] - marks[a][1]
        want(abs(moved - seconds) < .35, "from %s to %s it follows its record all the time (%.2f s of the track in %.2f s)" % (a, b, moved, seconds))
    if bad:
        sys.exit("FAIL: " + "; ".join(bad))
    print("PASS: a deck that plays from its record goes on")


if __name__ == "__main__":
    main()
