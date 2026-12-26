#!/usr/bin/env python3
"""The evenings of soak-evening.sh next to each other: for every board and test, what a measure was after the warm-up and at the
end, and its slope over the second half. The first label is the one the others are compared with. Runs of different lengths are
compared over the length of the shortest. A shared host makes wall times worthless: only CPU time, counts, memory and handles are
judged; times by the clock are shown for runs under enginex-run exclusive.

    soak_compare.py <runs folder> <label> [<label> ...]

It exits 1 when a run is missing or did not reach its end, and 2 when something grows in a later label that does not in the first:
both its slope over the second half and all it grew since the warm-up are more than the first label's (a curve that levels off
gives a slope that depends on where its last steps fall).
Each run's whole report (classes of live objects, connections, things of the browser) is written beside it as <run>.report.txt.
"""
import io
import contextlib
import re
import sys
from collections import defaultdict
from pathlib import Path
from statistics import median

sys.path.insert(0, str(Path(__file__).resolve().parent))
import browse_soak  # noqa: E402
import ui_soak_report  # noqa: E402

# (measure, how much more per 100 loads or rounds than the first label's slope counts as growth of its own)
LIMITS = {"locked MB": 6.0, "address space MB": 8.0, "malloc in use MB": 4.0, "live objects": 150, "connections": 150,
          "threads": 1.5, "open files": 3.0, "handlers": 300}


def cell(first, last, slope):
    f = "%.0f" if max(abs(first), abs(last)) >= 100 else "%.1f"
    return ("%s → %s (%+.1f)" % (f, f, slope)) % (first, last)


def thirds(points, top):
    """Median of the first and of the last third of an evening of (x, value)."""
    a = [v for x, v in points if x < top / 3]
    b = [v for x, v in points if x >= 2 * top / 3]
    return (median(a) if a else 0), (median(b) if b else 0)


def arm(run):
    found = sorted(p for p in run.glob("*-soak")) or sorted(run.glob("*-storm"))
    return found[0] if found else None


def messages(folder):
    for f in sorted(folder.glob("qt*.tsv")):
        for line in f.read_text(errors="replace").splitlines():
            parts = line.split("\t", 4)
            if len(parts) == 5:
                yield parts[4]


def reach_of(test, folder):
    """The last load or round a run has a figure for."""
    if test == "deck":
        return max(ui_soak_report.read(folder)[0] or [0])
    things = browse_soak.read(folder)[0]
    return max([r[0] for v in things.values() for r in v] or [0])


def deck(run, folder, text, upto):
    """{measure: (first, last, slope per 100 loads)}, {measure: (first third, last third)}, how far it came."""
    p, kinds, _, _, _ = ui_soak_report.read(folder)
    p = {n: v for n, v in p.items() if n <= upto}
    grow, times = {}, {}
    for name, i, scale in (("locked MB", 1, 1024), ("address space MB", 0, 1024), ("malloc in use MB", 5, 1024),
                           ("live objects", 9, 1), ("connections", 10, 1), ("threads", 3, 1), ("open files", 4, 1)):
        if p:
            a, b, s, _, _ = ui_soak_report.series({n: v[i] / scale for n, v in p.items()})
            grow[name] = (a, b, s)
    late, p95, act, load, ready, gc, done = [], [], [], [], [], [], ""
    # CPU of all of Engine's threads and of the collector, from ui-soak-trace.c: C rows (ms so far) and G rows (us a pass).
    spent, passes = defaultdict(int), []
    for line in (folder / "soak.tsv").read_text(errors="replace").splitlines():
        f = line.split("\t")
        if f[0] == "C" and f[1].isdigit():
            spent[int(f[1])] += int(f[4])
        elif f[0] == "G" and len(f) > 4:
            passes.append((int(f[1]), int(f[4]) / 1000))
    marks = sorted(n for n in spent if n <= upto)
    if len(marks) >= 3:
        each = [(b, (spent[b] - spent[a]) / 1000 * 10 / (b - a)) for a, b in zip(marks, marks[1:])]
        k = max(1, len(each) // 3)
        times["CPU s for 10 loads, all of Engine"] = (median(v for _, v in each[:k]), median(v for _, v in each[-k:]))
    if passes:
        k = max(1, len(passes) // 3)
        times["collector pass, CPU ms"] = (median(v for _, v in passes[:k]), median(v for _, v in passes[-k:]))
    for m in messages(folder):
        q = m.split("|")
        if m.startswith("UIMK LAG|"):
            v = dict(x.split("=") for x in q[3:])
            late.append((int(q[1]), 1000 * int(v["late"]) / max(1, int(v["ms"]))))
            p95.append((int(q[1]), int(v["p95"])))
        elif m.startswith("UIMK ACT|") and len(q) > 4:
            act.append((int(q[1]), int(q[4][5:])))
        elif m.startswith("UIMK SOAK|"):
            if len(q) > 5:
                load.append((int(q[1]), int(q[5][7:])))
            elif len(q) == 3:
                ready.append((int(q[1]), int(q[2][9:])))
        elif m.startswith("UIMK GC|") and q[2] == "again":
            gc.append((int(q[1]), int(q[3])))
        elif m.startswith("UIMK DONE|"):
            done = m
    loads = len(load)
    top = min(upto, 1 + max([x for x, _ in load] or [0]))
    for name, points in (("timer late, ms a second", late), ("timer p95, ms", p95), ("GUI busy for an action, ms", act),
                         ("LOAD until the track is there, ms", load), ("LOAD until analysed, ms", ready), ("collector pass by the clock, ms", gc)):
        times[name] = thirds([(x, v) for x, v in points if x < top], top)
    with contextlib.redirect_stdout(text):
        ui_soak_report.main([str(folder), "--classes", "30"])
    return grow, times, "%d loads%s" % (loads, "" if done else ", NOT FINISHED")


def browse(run, folder, text, upto):
    things, counts, pauses = browse_soak.read(folder)
    rounds = max([r[0] for v in things.values() for r in v] or [0])
    number = lambda label: int(re.sub(r"\D", "", label) or 0)
    if upto < rounds:
        pauses = pauses[:max(1, len(pauses) * upto // rounds)]
    ran = sum(map(len, things.values()))
    things = {k: [r for r in v if r[0] <= upto] for k, v in things.items()}
    counts = [c for c in counts if number(c[0]) <= upto]
    grow, times = {}, {}
    if len(counts) >= 3:
        for name, key, scale in (("locked MB", "vmlck", 1024), ("address space MB", "vmsize", 1024), ("malloc in use MB", "used", 1024),
                                 ("live objects", "objects", 1), ("connections", "connections", 1), ("handlers", "handlers", 1)):
            rows = [(number(c[0]), c[1][key] / scale) for c in counts[1:] if key in c[1]]
            if len(rows) >= 2:
                half = [r for r in rows if r[0] >= rows[-1][0] / 2]
                grow[name] = (rows[0][1], rows[-1][1], 100 * browse_soak.slope(half))
    for name, column in (("until the result stands, all of a round, ms", 1), ("GUI CPU, all of a round, ms", 2), ("objects made a round", 4)):
        total = defaultdict(float)
        for kind, rows in things.items():
            if kind != "gc" and not kind.startswith("rest"):
                for r in rows:
                    total[r[0]] += r[column]
        if total:
            a, b, _ = browse_soak.ends([(k, 0, v) for k, v in sorted(total.items())], 2)
            times[name] = (a, b)
    if pauses:
        k = max(1, len(pauses) // 5)
        times["collector pass by the clock, ms"] = (median(p for _, p in pauses[:k]), median(p for _, p in pauses[-k:]))
    with contextlib.redirect_stdout(text):
        browse_soak.report([str(folder)])
    done = any(m.startswith("UIMK DONE|") for m in messages(folder))
    return grow, times, "%d rounds, %d things%s" % (rounds, ran, "" if done else ", NOT FINISHED")


def outside(path):
    """What soak_sample.py saw: {measure: (first, last)} from the first tenth of the run to its end."""
    if not path.exists():
        return {}
    process, files, folders, end = defaultdict(list), defaultdict(list), defaultdict(list), 0
    for line in path.read_text(errors="replace").splitlines():
        f = line.split("\t")
        t = int(f[1])
        end = max(end, t)
        if f[0] == "P":
            process[f[2]].append((t, *map(int, f[3:9])))
        elif f[0] == "F":
            files[f[2]].append((t, int(f[3])))
        elif f[0] == "D":
            folders[f[2]].append((t, int(f[3]), int(f[4])))
    out = {}

    def pair(rows, column, scale=1.0):
        later = [r for r in rows if r[0] >= rows[0][0] + (rows[-1][0] - rows[0][0]) / 10] or rows
        return later[0][column] / scale, rows[-1][column] / scale
    cpu = lambda rows: (0, rows[-1][6] / 1000)
    for name, rows in sorted(process.items()):
        if name != "Engine":
            out[name + " memory MB"] = pair(rows, 1, 1024)
        out[name + " threads"] = pair(rows, 4)
        out[name + " open files"] = pair(rows, 5)
        if len(rows[-1]) > 6 and name != "Engine":
            out[name + " user CPU s"] = cpu(rows)
    for name, rows in sorted(folders.items()):
        out[name + " MB"] = pair(rows, 1, 1 << 20)
        out[name + " files"] = pair(rows, 2)
    total = {name: pair(rows, 1, 1024) for name, rows in files.items()}
    journals = [v for n, v in total.items() if n.endswith(("-journal", "-wal"))]
    for name, v in sorted(total.items(), key=lambda x: -x[1][1])[:6]:
        out[name + " KB"] = v
    out["all journals and WAL files KB"] = (sum(a for a, _ in journals), sum(b for _, b in journals))
    return out


def main(args):
    if len(args) < 2:
        raise SystemExit(__doc__)
    root, labels = Path(args[0]), args[1:]
    cases = sorted({(m.group(2), m.group(3)) for d in root.iterdir() if d.is_dir()
                    for m in [re.fullmatch(r"(.+)-(JP07|JC11|JP21)-(deck|browse)", d.name)] if m and m.group(1) in labels})
    missing, grown = [], []
    for board, test in cases:
        got, reached = {}, {}
        for label in labels:
            folder = arm(root / ("%s-%s-%s" % (label, board, test)))
            if folder:
                try:
                    reached[label] = reach_of(test, folder)
                except (OSError, ValueError, KeyError, IndexError):
                    pass
        upto = min([v for v in reached.values() if v] or [0])
        for label in labels:
            run = root / ("%s-%s-%s" % (label, board, test))
            folder = arm(run) if run.is_dir() else None
            if not folder:
                missing.append("%s %s %s: no run" % (label, board, test))
                continue
            text = io.StringIO()
            try:
                grow, times, reach = (deck if test == "deck" else browse)(run, folder, text, upto)
            except (OSError, ValueError, KeyError, IndexError) as e:
                missing.append("%s %s %s: %r" % (label, board, test, e))
                continue
            Path(str(run) + ".report.txt").write_text(text.getvalue())
            if "NOT FINISHED" in reach or not grow:
                missing.append("%s %s %s: %s" % (label, board, test, reach))
            got[label] = (grow, times, outside(Path(str(run) + ".services.tsv")), reach)
        if not got:
            continue
        here = [x for x in labels if x in got]
        print("\n### %s, %s: %s; compared up to %s %d" % (board, test, "; ".join("%s %s" % (x, got[x][3]) for x in here), "load" if test == "deck" else "round", upto))
        print("| measure | %s |" % " | ".join(here))
        print("|---%s|" % ("|---" * len(here)))
        for title, i, form in (("start → end (per 100 %s)" % ("loads" if test == "deck" else "rounds"), 0, None),
                               ("first third → last third" if test == "deck" else "first rounds → last rounds", 1, "%.0f → %.0f"),
                               ("outside Engine, start → end", 2, "%.0f → %.0f")):
            print("| **%s** |%s" % (title, " |" * len(here)))
            names = []
            for x in here:
                names += [n for n in got[x][i] if n not in names]
            for n in names:
                row = []
                for x in here:
                    v = got[x][i].get(n)
                    row.append("-" if v is None else cell(*v) if form is None else form % v if max(v) >= 10 else "%.1f → %.1f" % v)
                print("| %s | %s |" % (n, " | ".join(row)))
        base = got.get(labels[0])
        for x in here[1:] if base else []:
            for n, (first, last, slope) in got[x][0].items():
                first0, last0, before = base[0].get(n, (0, 0, 0))
                if n in LIMITS and slope > max(before, 0) + LIMITS[n] and last - first > max(last0 - first0, 0) + LIMITS[n]:
                    grown.append("%s %s %s: %s grows %+.1f per 100, %s %+.1f" % (x, board, test, n, slope, labels[0], before))
            for n, (a, b) in got[x][1].items():
                c, d = base[1].get(n, (0, 0))
                if ("CPU" in n or "objects made" in n) and a > 0 and c > 0 and b / a > 1.3 * max(1.0, d / c) and b - a > 2:
                    grown.append("%s %s %s: %s %.0f → %.0f, %s %.0f → %.0f" % (x, board, test, n, a, b, labels[0], c, d))
    print("\n### Grows more than %s" % labels[0])
    print("\n".join("- " + g for g in grown) or "- nothing")
    if missing:
        print("\n### Missing or unfinished")
        print("\n".join("- " + m for m in missing))
    return 1 if missing or not cases else 2 if grown else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
