#!/usr/bin/env python3
"""SBX_SWITCH=1 of dvs-sandbox.sh: what a PRIME 4 / PRIME 4+ gives at its sockets while DVS is switched on and off with Deck 1 playing.

  python3 -I dvs-mixer-check.py <work directory>

hw.rec is five int16 a frame: master, booth, headphones, zone, and how the mixer hardware works (1 = as a computer's sound card, else as Engine sets it up);
engine.log has the probe's marks, dvs-status-snapshot.json what the decoder locked to, ctlseq-trace.log every message to and from the panel.
The track is an 80 Hz tone at a steady level, so the level of one period (551 frames) is the level of the master.
"""
import array
import math
from pathlib import Path
import re
import sys

RATE, PERIOD = 44100, 551


def main():
    w = Path(sys.argv[1])
    raw = array.array("h", (w / "hw.rec").read_bytes()[: (w / "hw.rec").stat().st_size // 10 * 10])
    master, booth, phones, _, way = (raw[k::5] for k in range(5))
    log = (w / "engine.log").read_text(errors="replace")
    marks = {m[1]: (int(m[3]), m[2]) for m in re.finditer(r"DVSSBX\|MIX (\S+)(.*?) at=(\d+)\|", log)}
    bad = []

    def want(ok, text):
        print(("ok    " if ok else "FAIL  ") + text)
        if not ok:
            bad.append(text)

    def level(x, i):
        s = x[i : i + PERIOD]
        return math.sqrt(2.0 * sum(v * v for v in s) / len(s))

    want("end" in marks and "ERROR" not in marks, "the session ran to its end: " + ", ".join(marks))
    changes = [i for i in range(1, len(way)) if (way[i] == 1) != (way[i - 1] == 1)]
    want(len(changes) == 2, "the mixer hardware sent CH3 once and went back once (changes at %s s)" % [round(i / RATE, 2) for i in changes])
    if len(changes) != 2:
        sys.exit("FAIL: " + "; ".join(bad))
    on, off = changes
    usual = level(master, on - RATE)
    during = level(master, (on + off) // 2)
    after = level(master, off + 7 * RATE)
    want(usual > 300, "Deck 1 is heard before (level %.0f)" % usual)
    want(abs(20 * math.log10(during / usual) + 10) < .3, "the master is 10 dB quieter while DVS has CH3 (%.2f dB)" % (20 * math.log10(max(during, 1) / usual)))
    want(abs(20 * math.log10(max(after, 1) / usual)) < .1, "and as loud as before seven seconds after (%.2f dB)" % (20 * math.log10(max(after, 1) / usual)))
    # #506: whoever has turned MASTER up meanwhile must not get 10 dB at once.
    back = next((k for k in range(off, off + RATE, PERIOD) if level(master, k) < usual * .05), off)
    back = next((k for k in range(back, off + RATE, PERIOD) if level(master, k) > usual * .28), off) + PERIOD
    rise = [20 * math.log10(max(level(master, k), 1) / usual) for k in range(back, back + 7 * RATE, PERIOD)]
    want(-10.3 < rise[0] < -9.5, "it returns as quiet as it was (%.2f dB, %.0f ms after the change)" % (rise[0], (back - off) / RATE * 1000))
    seconds = [rise[int(k * RATE / PERIOD)] for k in range(7)]
    want(all(0 < b - a < 1.94 for a, b in zip(seconds, seconds[1:6])) and 5.5 < next((k for k, v in enumerate(rise) if v > -.05), 0) * PERIOD / RATE < 6.5,
         "and comes up in six seconds, none of them steeper than until r10 (each second: %s dB)" % ", ".join("%.2f" % v for v in seconds))
    step = max(b - a for a, b in zip(rise, rise[1:]))
    want(step < .1, "without a step (at most %.3f dB in 12 ms)" % step)
    others = [level(booth, k) / max(level(master, k), 1) for k in range(back, back + 6 * RATE, RATE // 4)]
    want(all(abs(v - 1) < .01 for v in others), "the booth with it")
    want(abs(level(booth, (on + off) // 2) - during) < 2, "the booth plays the master meanwhile")
    peak = max(max(master[on - RATE : off + RATE]), -min(master[on - RATE : off + RATE]))
    want(peak < usual * 1.02 + 2, "no sample of the master is louder than before, from a second before to a second after (%.0f of %.0f)" % (peak, usual))
    for name, at in (("on", on), ("off", off)):
        i = at - RATE // 2
        quiet = [level(master, k) < usual * .05 for k in range(i, at + RATE, PERIOD // 4)]
        want(any(quiet) and sum(quiet) * PERIOD / 4 / RATE < .25, "the gap when it goes %s is short (%.0f ms)" % (name, sum(quiet) * PERIOD / 4 / RATE * 1000))
        # A sine of 80 Hz moves by at most 2 pi 80 / 44100 of its level a sample; a 10 ms fade adds 1 / 441 of it.
        most = max(abs(master[k + 1] - master[k]) for k in range(i, at + RATE))
        want(most <= usual * (2 * math.pi * 80 / RATE + 1 / 441) * 1.1 + 2, "and there is no click in it (largest step %d)" % most)
    status = next((w / n for n in ("dvs-status-snapshot.json", "enginex-dvs.json") if (w / n).exists()), None)
    status = status.read_text(errors="replace") if status else ""
    for deck, name, pair in ((3, "traktor_a", 2), (4, "serato_2a", 3)):
        m = re.search(r'\{"deck":%d,[^}]*\}' % deck, status)
        want(bool(m) and '"locked":true' in m[0] and '"profile":"%s"' % name in m[0] and '"pair":%d,' % pair in m[0], "Deck %d follows the record on CH%d (%s)" % (deck, deck, name))
    states = {k: marks[k][1].strip() for k in marks if "pfl=" in marks[k][1]}
    flips = [("cue-1", "cue-1-pressed"), ("cue-1-pressed", "cue-1-again"), ("cue-2", "cue-2-pressed"), ("cue-2-pressed", "end")]
    want(all(a in states and b in states and states[a][:5] != states[b][:5] for a, b in flips), "CUE of CH1 works each time, with DVS on and off: %s" % states)
    heard = [level(phones, k) > 30 for k in range(on + RATE, off - RATE, RATE // 4)]
    want(any(heard) and not all(heard), "the headphones have Deck 1 while CUE is on and only then")
    trace = (w / "ctlseq-trace.log").read_text(errors="replace")
    told = re.findall(r"OUT F0 00 02 0B 00 08 63 00 01 0([012]) F7 \(mixer\)", trace)
    want(told[-2:] == ["1", "2"] and "1" not in told[:-2], "the hook asked for CH3 and gave it back, and Engine's own word did not come between (%s)" % " ".join(told))
    # The light of CUE of CH1: Engine sends its colour to the panel; the mixer hardware leaves it alone while a computer's sound card is what it is.
    light = re.findall(r"OUT F0 00 02 0B 7F 08 03 00 05 00 0D (.. .. ..) F7", trace)
    light = [c for k, c in enumerate(light) if k == 0 or c != light[k - 1]][-5:]
    want(len(light) == 5 and light[0] == light[2] == light[4] and light[1] == light[3], "the light of CUE follows each press, with DVS on and off (%s)" % ", ".join(light))
    if bad:
        sys.exit("FAIL: " + "; ".join(bad))
    print("PASS: DVS on CH3 and CH4, switched on and off while a deck plays")


if __name__ == "__main__":
    main()
