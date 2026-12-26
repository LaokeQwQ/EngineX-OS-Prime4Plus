#!/usr/bin/env python3
"""SBX_ZONE=1 of dvs-sandbox.sh: Deck 4 of a PRIME 4 / PRIME 4+ is heard somewhere all the time, with Zone on and off, while DVS wants CH3.

  python3 -I dvs-zone-check.py <work directory>

hw.rec is five int16 a frame: master, booth, headphones, zone, and how the mixer hardware works (1 = as a computer's sound card, else as Engine sets it up).
Only Deck 4 plays, so what a socket gives is Deck 4.
"""
import array
from pathlib import Path
import re
import sys

RATE, STEP = 44100, 2205  # 50 ms


def main():
    w = Path(sys.argv[1])
    data = (w / "hw.rec").read_bytes()
    raw = array.array("h", data[: len(data) // 10 * 10])
    master, zone, way = raw[0::5], raw[3::5], raw[4::5]
    log = (w / "engine.log").read_text(errors="replace")
    marks = re.findall(r"DVSSBX\|ZONE (\S+)(.*?) at=\d+\|", log)
    bad = []

    def want(ok, text):
        print(("ok    " if ok else "FAIL  ") + text)
        if not ok:
            bad.append(text)

    names = [m[0] for m in marks]
    want("end" in names and "ERROR" not in names, "the session ran to its end: " + ", ".join(names))
    seen = []  # [way 1?, master heard, zone heard, windows]
    for i in range(0, len(way) - STEP, STEP):
        s = [way[i] == 1, max(master[i : i + STEP]) > 100, max(zone[i : i + STEP]) > 100]
        if seen and seen[-1][:3] == s:
            seen[-1][3] += 1
        else:
            seen.append(s + [1])
    first = next((k for k, s in enumerate(seen) if s[1] or s[2]), 0)
    seen = seen[first:]  # it plays from there to the end of the session
    for s in seen:
        print("      %5.2f s  %s  master %d  zone %d" % (s[3] * STEP / RATE, "way 1" if s[0] else "way 2", s[1], s[2]))
    gap = max([s[3] for s in seen if not s[1] and not s[2]], default=0) * STEP / RATE
    want(gap <= .25, "Deck 4 is never silent for longer than a change takes (%.2f s)" % gap)
    steady = [tuple(s[:3]) for s in seen if s[3] * STEP / RATE > 1]
    only_zone = (False, False, True)
    order = [k for k, s in enumerate(steady) if s == only_zone]
    want(len(order) >= 2 and any(s[0] and s[1] for s in steady[order[0] : order[-1]]) and not any(s[0] and k in order for k, s in enumerate(steady)),
         "with Zone on Deck 4 plays on the Zone socket alone, before and after CH3 was handed over in between")
    want("with-zone" in names and dict(marks)["with-zone"].strip() == '"ch3":"zone"', "the status says that Zone keeps CH3 back")
    want("without-zone" in names and dict(marks)["without-zone"].strip() == "ch3 used", "and not any more without Zone")
    want(log.count("Zone is on, so CH3 is not used") == 2, "the journal says it, once for each time")
    if bad:
        sys.exit("FAIL: " + "; ".join(bad))
    print("PASS: Zone and DVS on CH3")


if __name__ == "__main__":
    main()
