#!/usr/bin/env python3
"""Compares two results of custom-pads-off-driver.py: the same presses, the same commands and states of the deck, the same lights.

A light that blinks by itself (play, a running loop, the pad mode button on the second page) is caught at another moment in each run: where one of the two
runs has it blinking, only that is not compared, and it has to blink somewhere in both.

  python3 custom_pads_off_diff.py <before>/off.txt <after>/off.txt"""
import json
import sys


def read(path):
    return [json.loads(line) for line in open(path, encoding="utf-8")]


def section(name):  # the mode button that was pressed last
    return " ".join(name.split()[:3])


def colour(k):  # a light's message; the others are the jog wheels' displays
    return not k.startswith("f0") or k.split(".")[6:8] == ["03", "00"]


def compare(before, after):
    a, b = read(before), read(after)
    bad, blinks = [] if [x[0] for x in a] == [x[0] for x in b] else ["other presses"], [set(), set()]
    slow = {}  # a blink can be longer than the look at it: what blinks after a mode button does so until the next one
    for run in (a, b):
        for name, _, _, _, blink in run:
            slow.setdefault(section(name), set()).update(blink)
    for (name, told, down, lit, blink), (_, told2, down2, lit2, blink2) in zip(a, b):
        blinks[0] |= set(filter(colour, blink))
        blinks[1] |= set(filter(colour, blink2))
        if told != told2:
            bad.append("%s: the deck was told %s, now %s" % (name, sorted(set(told) - set(told2)), sorted(set(told2) - set(told))))
        if down != down2:
            bad.append("%s: the pad's light while it is down was %s, now %s" % (name, down, down2))
        for k in sorted((set(lit) | set(lit2)) - slow[section(name)]):
            if colour(k) and lit.get(k) != lit2.get(k):
                bad.append("%s: light %s was %s, now %s" % (name, k, lit.get(k), lit2.get(k)))
    if blinks[0] != blinks[1]:
        bad.append("other lights blink: %s" % sorted(blinks[0] ^ blinks[1]))
    return len(a), len(blinks[0]), bad


if __name__ == "__main__":
    presses, blinking, wrong = compare(*sys.argv[1:3])
    print("%s: %d presses, %d lights that blink, %d differences" % ("FAIL" if wrong else "PASS", presses, blinking, len(wrong)))
    print("\n".join(wrong[:40]))
    sys.exit(1 if wrong else 0)
