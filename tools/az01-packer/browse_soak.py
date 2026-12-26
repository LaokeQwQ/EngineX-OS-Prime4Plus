#!/usr/bin/env python3
"""The report of an evening in the browser (browse-storm.sh with STORM_SOAK), sandbox only.

    browse_soak.py <run directory> ...    several next to each other: the same evening with different packs

Per thing the DJ does: ms until the result stands, ms of the GUI thread's CPU for all of it, and objects made, at the start (from round 2) and
at the end (as many rounds), with the slope over the second half per 100 rounds. Engine draws all the time; what that costs is measured at rest
with the browser open in the same round and taken off, so a busy host, which draws fewer pictures, changes the figures little. Then the collector's pause, memory and what is alive.
"""
import re
import statistics
import sys
from pathlib import Path


def slope(points):
    """Theil-Sen: the median slope of all pairs; one slow moment of the shared host does not bend it."""
    s = [(b[1] - a[1]) / (b[0] - a[0]) for i, a in enumerate(points) for b in points[i + 1:] if b[0] != a[0]]
    return statistics.median(s) if s else 0.0


def read(directory):
    """(things {kind: [(round, stands ms, cpu ms, collector ms, objects made, ms in all)]}, counts [(label, {figure: n}, {class: n}, {sender: n}, {object: n})], pauses [(s, ms)])"""
    things, counts, pauses, began, stood, n = {}, [], [], {}, {}, 0
    marks = sorted(Path(directory).rglob("marks-*.tsv"))
    zero = None
    for line in marks[0].read_text(errors="replace").splitlines() if marks else []:
        f = line.split("\t")
        if f[0] == "t" and len(f) == 7:
            what, kind, _ = f[6].split("|", 2)
            wall, cpu, gc, made = int(f[1]), int(f[2]), int(f[4]), int(f[5])
            zero = zero or wall
            if what == "b":
                n += kind == "rest.closed"
                began[kind] = (wall, cpu, gc, made)
            elif what == "s":
                stood[kind] = wall
            elif kind in began and kind in stood:
                b = began.pop(kind)
                things.setdefault(kind, []).append((n, (stood[kind] - b[0]) / 1000, (cpu - b[1]) / 1000, (gc - b[2]) / 1000, made - b[3], (wall - b[0]) / 1000))
        elif f[0] == "g":
            pauses.append((int(f[1]), int(f[2]) / 1000))
        elif f[0] == "c":
            counts.append((f[1], {k: int(v) for k, v in (x.split("=") for x in f[2:])}, {}, {}, {}, {}, {}))
        elif f[0] in "bw" and counts:  # sizes of malloc's blocks, and who asked for them: {what: kB}
            at = counts[-1][5 if f[0] == "b" else 6]
            what = f[4] if f[0] == "w" else "%s bytes" % f[2]
            at[what] = at.get(what, 0) + int(f[4] if f[0] == "b" else f[3])
        elif f[0] in "kse" and counts:
            at = counts[-1]["kse".index(f[0]) + 2]
            at[f[3]] = at.get(f[3], 0) + int(f[2])
    drawing = {r[0]: r[2] / r[5] for r in things.get("rest.open", []) if r[5]}
    usual = statistics.median(drawing.values()) if drawing else 0
    for kind, rows in things.items():
        if not kind.startswith("rest"):
            things[kind] = [(*r[:2], max(0.0, r[2] - drawing.get(r[0], usual) * r[5]), *r[3:]) for r in rows]
    return things, counts, [((a - (zero or a)) / 1e6, ms) for a, ms in pauses]


def ends(rows, column):
    """Median of the first rounds without the very first one, of the last rounds, and the slope of the second half per 100 rounds."""
    last = max(r[0] for r in rows)
    if len({r[0] for r in rows}) == 2:  # done only at the start and at the end
        a, b = (statistics.median(r[column] for r in rows if r[0] == n) for n in sorted({r[0] for r in rows}))
        return a, b, 100 * (b - a) / (last - min(r[0] for r in rows))
    k = max(2, min(8, last // 5))
    first, end = [r[column] for r in rows if 1 < r[0] <= 1 + k], [r[column] for r in rows if r[0] > last - k]
    half = [(r[0], r[column]) for r in rows if r[0] > last / 2]
    return (statistics.median(first) if first else 0, statistics.median(end) if end else 0, 100 * slope(half))


def report(directories, out=print):
    runs = [(d, *read(d)) for d in directories]
    for d, things, counts, pauses in runs:
        rounds = max([r[0] for v in things.values() for r in v] or [0])
        out("== %s: %d rounds, %d things" % (d, rounds, sum(map(len, things.values()))))
        out("%-16s %5s | %8s %8s %9s | %8s %8s %9s | %8s %8s %9s" % ("thing", "n", "ms start", "ms end", "/100", "cpu start", "cpu end", "/100", "made", "end", "/100"))
        for kind, rows in things.items():
            out("%-16s %5d | %8.0f %8.0f %+9.0f | %8.1f %8.1f %+9.1f | %8.0f %8.0f %+9.0f" % (kind, len(rows), *ends(rows, 1), *ends(rows, 2), *ends(rows, 4)))
        for name, c in (("all, a round", 2), ("collector", 3), ("objects made", 4)):
            total = {}
            for kind, rows in things.items():
                if kind != "gc" and not kind.startswith("rest"):
                    for r in rows:
                        total[r[0]] = total.get(r[0], 0) + r[c]
            t = [(k, v) for k, v in sorted(total.items())]
            if t:
                out("%-16s %5d | %27s | %8.1f %8.1f %+9.1f" % (name, len(t), "", *ends([(k, 0, v) for k, v in t], 2)))
        if pauses:
            k = max(1, len(pauses) // 5)
            out("collector: %d passes; median pause %.1f ms in the first fifth, %.1f ms in the last" % (
                len(pauses), statistics.median(p for _, p in pauses[:k]), statistics.median(p for _, p in pauses[-k:])))
        if len(counts) < 3:
            continue
        keys = list(counts[0][1])[1:]
        out("%-8s " % "count" + " ".join("%11s" % k for k in keys))
        for c in counts:
            out("%-8s " % c[0] + " ".join("%11d" % c[1][k] for k in keys))
        middle, last = counts[len(counts) // 2], counts[-1]
        steps = int(re.sub(r"\D", "", last[0]) or 0) - int(re.sub(r"\D", "", middle[0]) or 0) or 1
        for title, i in (("live objects", 2), ("connections of", 3), ("handlers on", 4)):
            grown = sorted(((last[i].get(k, 0) - middle[i].get(k, 0), k) for k in {*last[i], *middle[i]}), reverse=True)
            for by, k in [g for g in grown if g[0] >= max(4, steps // 2)][:14]:
                out("grows: %s %s: %d > %d > %d (%.1f a round)" % (title, k, counts[1][i].get(k, 0), middle[i].get(k, 0), last[i].get(k, 0), by / steps))
        for title, i in (("kB in blocks of", 5), ("kB asked for by", 6)):
            grown = sorted(((last[i].get(k, 0) - middle[i].get(k, 0), k) for k in {*last[i], *middle[i]}), reverse=True)
            for by, k in [g for g in grown if g[0] >= 32 * steps][:14]:
                out("grows: %s %s: %d > %d > %d (%.0f a round)" % (title, k, counts[1][i].get(k, 0), middle[i].get(k, 0), last[i].get(k, 0), by / steps))
    return 0 if all(r[1] for r in runs) else 1


if __name__ == "__main__":
    if len(sys.argv) < 2:
        raise SystemExit(__doc__)
    sys.exit(report(sys.argv[1:]))
