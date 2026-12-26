#!/usr/bin/env python3
"""Sandbox only, never shipped: two runs of gig-driver.py with the same seed, ours and the official software: gig-compare.py <ours/steps.jsonl> <official/steps.jsonl>
Prints each step in which one of them had something left over and the other had not, or in which they sounded different."""
import json
import sys


def read(path):
    out = {}
    for line in open(path):
        v = json.loads(line)
        out[(v["seed"], v["step"])] = v
    return out


ours, theirs = read(sys.argv[1]), read(sys.argv[2])
names = ("lows", "mids", "highs")
both = one = other = 0
was = {}
for k in sorted(set(ours) & set(theirs), key=lambda k: (k[0], k[1])):
    a, b = ours[k], theirs[k]
    if k[1] < 0:
        was = {d: [x - y for x, y in zip(a["heard"][d], b["heard"][d])] for d in "1234"}
        for d in "1234":
            print("base deck", d, "ours", a["heard"][d], "official", b["heard"][d])
        print("base rest ours", a["heard"]["rest"], a["heard"]["click"], "official", b["heard"]["rest"], b["heard"]["click"])
        continue
    say = []
    for d in "1234":
        for n, x, y, o in zip(names, a["during"][d], b["during"][d], was[d]):
            x -= o
            if abs(x - y) > 3 and max(x, y) > -60:
                say.append("while on: deck %s %s ours %.1f official %.1f" % (d, n, x, y))
    for x, y, n in zip(a["during"]["rest"], b["during"]["rest"], ("200-380", "1.4-2.8k", ">12.5k")):
        if abs(x - y) > 8 and max(x, y) > -65:
            say.append("while on: %s ours %.0f official %.0f" % (n, x, y))
    if a["state_wrong"] != b["state_wrong"]:
        say.append("state after: ours %s official %s" % (a["state_wrong"], b["state_wrong"]))
    if bool(a["wrong"]) != bool(b["wrong"]):
        say.append("sound after: ours %s official %s" % (a["wrong"], b["wrong"]))
    if len(a["clicks"]) > len(b["clicks"]) + 1:
        say.append("clicks: ours %d %s official %d" % (len(a["clicks"]), a["clicks"][:6], len(b["clicks"])))
    if abs(a["dead_all"] - b["dead_all"]) > 2:
        say.append("longest silence: ours %.1f ms official %.1f ms" % (a["dead_all"], b["dead_all"]))
    both += bool(a["wrong"] or a["state_wrong"]) and bool(b["wrong"] or b["state_wrong"])
    if say:
        print("%s-%d %s" % (k[0], k[1], "; ".join("%s d%d %s" % tuple(v) for v in a["doing"])))
        for s in say:
            print("    " + s)
print("steps in both: %d, with something left over in both: %d" % (len(set(ours) & set(theirs)), both))
