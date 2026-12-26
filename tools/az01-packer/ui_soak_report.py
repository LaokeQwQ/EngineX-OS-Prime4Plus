"""Sandbox only (ui-monkey.sh, soak arms): what grew. For every figure: the first measure after the warm-up, the last one, and the slope
of the second half for 100 loads.   python3 -I ui_soak_report.py <arm folder> [<arm folder> ...] [--classes N]"""
import re
import sys
from collections import defaultdict
from pathlib import Path
from statistics import median


def slope(points):  # least squares, per unit of x
    n = len(points)
    if n < 2:
        return 0.0
    mx, my = sum(x for x, _ in points) / n, sum(y for _, y in points) / n
    d = sum((x - mx) ** 2 for x, _ in points)
    return sum((x - mx) * (y - my) for x, y in points) / d if d else 0.0


def series(rows, warm=20):  # rows: {loads: value}
    xs = sorted(rows)
    half = [x for x in xs if x >= max(warm, xs[-1] / 2)]
    first = next((x for x in xs if x >= warm), xs[0])
    return rows[first], rows[xs[-1]], slope([(x, rows[x]) for x in half]) * 100, first, xs[-1]


def read(folder):
    p = {}
    kinds = {k: defaultdict(dict) for k in "OMC"}
    trim, end, collector = {}, {}, []
    for line in (folder / "soak.tsv").read_text(errors="replace").splitlines():
        f = line.split("\t")
        label = f[1]
        if f[0] == "G":
            collector.append((int(label), f[2], int(f[3]), int(f[4]), int(f[5]), int(f[6])))
            continue
        n = 0 if label == "start" else int(label) if label.isdigit() else int(label[4:]) if re.fullmatch(r"rest\d+", label) else None
        if f[0] == "P":
            v = list(map(int, f[2:]))
            if n is None:
                (trim if label.startswith("trim") else end)[label] = v
            else:
                p[n] = v
        elif n is not None:
            kinds[f[0]][f[2]][n] = (int(f[3]), int(f[4]))
    return p, kinds, trim, end, collector


NAMES = ["VmSize kB", "VmLck kB", "VmRSS kB", "threads", "open files", "malloc in use kB", "malloc free kB", "malloc arena kB", "malloc mmapped kB", "QObjects", "connections", "uptime ms"]


def main(args):
    classes = 25
    if "--classes" in args:
        i = args.index("--classes")
        classes = int(args[i + 1])
        del args[i:i + 2]
    for a in args:
        folder = Path(a)
        p, kinds, trim, end, collector = read(folder)
        if not p:
            print(f"== {folder}: nothing measured")
            continue
        print(f"== {folder.parent.name}/{folder.name}: {max(p)} loads or minutes")
        print(f"  {'':34}{'warm':>12}{'last':>12}{'per 100':>12}")
        for i, name in enumerate(NAMES[:-1]):
            a0, a1, s, _, _ = series({n: v[i] for n, v in p.items()})
            print(f"  {name:34}{a0:12}{a1:12}{s:12.0f}")
        for label, v in {**end, **trim}.items():
            print(f"  {label:8} VmSize {v[0]} VmLck {v[1]} in use {v[5]} free {v[6]} arena {v[7]} mmapped {v[8]} objects {v[9]}")
        for k, title, size in (("M", "mappings (kB)", 15), ("O", "live objects", classes), ("C", "CPU ms", 12)):
            table = []
            last = max(p)
            for name, rows in kinds[k].items():
                full = {n: rows.get(n, (0, 0))[0 if k == "O" else 1] for n in p}
                a0, a1, s, _, _ = series(full)
                table.append((abs(s), name, a0, a1, s))
            table.sort(reverse=True)
            print(f"  -- {title}: steepest first")
            for _, name, a0, a1, s in table[:size]:
                if s:
                    print(f"  {name[:60]:60}{a0:12}{a1:12}{s:12.0f}")
        con = []
        for name, rows in kinds["O"].items():
            a0, a1, s, _, _ = series({n: rows.get(n, (0, 0))[1] for n in p})
            con.append((s, name, a0, a1))
        con.sort(reverse=True)
        print("  -- connections from: steepest first")
        for s, name, a0, a1 in con[:8]:
            if s > 0:
                print(f"  {name[:60]:60}{a0:12}{a1:12}{s:12.0f}")
        messages = (folder / "qt.tsv").read_text(errors="replace").splitlines()
        lags, acts, loads, gc = defaultdict(list), defaultdict(list), [], []
        timeouts = defaultdict(int)
        for line in messages:
            f = line.split("\t", 4)
            if len(f) < 5:
                continue
            m = f[4]
            if m.startswith("UIMK LAG|"):
                q = m.split("|")
                lags[q[2]].append((int(q[1]), {k: int(v) for k, v in (x.split("=") for x in q[3:])}))
            elif m.startswith("UIMK ACT|"):
                q = m.split("|")
                acts[q[2]].append((int(q[1]), int(q[4][5:])))
            elif m.startswith("UIMK SOAK|"):
                loads.append(m[10:].split("|"))
            elif m.startswith("UIMK TIMEOUT|"):
                timeouts[m[13:]] += 1
            elif m.startswith("UIMK GC|"):
                q = m.split("|")
                gc.append((int(q[1]), q[2], int(q[3])))
        n = max(p)

        def parts(points):  # medians of three thirds
            t = max(1, n / 3)
            return "  ".join(f"{median(v):7.0f}" if (v := [y for x, y in points if i * t <= x < (i + 1) * t]) else "      -" for i in range(3))
        print("  -- lag of the GUI thread, median of each third of the evening")
        for what, rows in lags.items():
            print(f"  {what:28} p95 {parts([(x, v['p95']) for x, v in rows])}   max {parts([(x, v['max']) for x, v in rows])}   late {parts([(x, v['late']) for x, v in rows])}")
        done = [(int(q[0]), int(q[4][7:]), q[2]) for q in loads if len(q) > 4]
        full = [(int(q[0]), int(q[1][9:])) for q in loads if len(q) == 2]
        for drive in sorted({d for _, _, d in done}):
            mine = {x for x, _, d in done if d == drive}
            print(f"  load from {drive:18} loaded ms {parts([(x, y) for x, y, d in done if d == drive])}   analysed ms {parts([(x, y) for x, y in full if x in mine])}")
        print("  -- actions, GUI thread busy (ms), median of each third")
        for what, rows in acts.items():
            print(f"  {what:28} {parts(rows)}")
        begun = p[min(p)][-1]
        span = max(v[-1] for v in p.values()) - begun
        for thread in sorted({c[1] for c in collector}):
            runs = [c for c in collector if c[1] == thread and c[0] >= begun]
            cells = []
            for i in range(3):
                part = [c for c in runs if i * span / 3 <= c[0] - begun < (i + 1) * span / 3]
                cells.append(f"{len(part) / (span / 3 / 60000):5.1f} a minute, median {median(c[2] for c in part) / 1000:6.1f} ms (CPU {median(c[3] for c in part) / 1000:.1f}), "
                             f"heap after {median(c[5] for c in part) / 1024:.1f} MB" if part else "-")
            print(f"  collector on {thread:12} " + " | ".join(cells))
        if timeouts:
            print("  timeouts:", dict(timeouts))
        for which in ("first", "again"):
            print(f"  collector, {which:5} (ms)        {parts([(x, y) for x, w, y in gc if w == which])}")


if __name__ == "__main__":
    main(sys.argv[1:])
