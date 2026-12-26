#!/usr/bin/env python3
"""The storm's own reader (browse-storm.sh), sandbox only.

    browse_storm.py probe <ui-monkey-probe.qml> <browse-storm-probe.qml.inc> <out> <replay json or ""> KEY=value ...
    browse_storm.py actions <qt.tsv> <n>      the last n actions of a run and the state before them, for a replay
    browse_storm.py sign <arm directory> <n>  what ended run n ("" when nothing did): the same text for the same fault
    browse_storm.py report <directory> ...    every finding, and a line per board and screen; exit 1 when there is one
"""
import json
import re
import sys
from pathlib import Path

# What a run that ends by itself left behind: Engine quit the regular way (Computer mode, Reboot tapped on a settings page).
CRASH = {132, 134, 135, 136, 139}
GROWTH_KB_PER_MIN = 6000  # over the second half of a run of ten minutes and more


def lines(path):
    """(ms, text) of the probe's records."""
    out = []
    p = Path(path)
    if not p.is_file():
        return out
    for line in p.read_text(encoding="utf-8", errors="replace").splitlines():
        f = line.split("\t", 4)
        if len(f) == 5 and f[4].startswith("UIMK "):
            out.append((int(f[0]) if f[0].isdigit() else 0, f[4][5:].replace("\\\\", "\\")))
    return out


def script_errors(path):
    """{message with its file and line: how often}: a callback that comes too late shows here before it ever crashes."""
    out = {}
    p = Path(path)
    for line in p.read_text(encoding="utf-8", errors="replace").splitlines() if p.is_file() else []:
        f = line.split("\t", 4)
        if len(f) == 5 and not f[4].startswith(("UIMK ", "qrc:/ControlSurfaceModules/")) and re.search(r"\b(Type|Reference|Range)Error: |^qrc:\S+ Error: ", f[4]):
            text = re.sub(r"0x[0-9a-f]+", "0x", f[4])[:200]
            out[text] = out.get(text, 0) + 1
    return out


def probe(template, include, out, replay, values):
    text = Path(template).read_text(encoding="utf-8")
    marker = "    // @STORM@\n"
    if text.count(marker) != 1:
        raise SystemExit("no place for the storm in " + template)
    text = text.replace(marker, Path(include).read_text(encoding="utf-8"))
    values = dict(values, REPLAY=Path(replay).read_text(encoding="utf-8").strip() if replay else "null")
    for k, v in values.items():
        text = text.replace("@%s@" % k, v)
    Path(out).write_text(text, encoding="utf-8")


def actions(log):
    """[(number, action, state before it)]"""
    out = []
    for _, t in lines(log):
        if t.startswith("ACT|"):
            f = t.split("|", 3)
            try:
                out.append((int(f[1]), json.loads(f[2]), json.loads(f[3])))
            except (ValueError, IndexError):  # a line cut by the crash
                continue
    return out


def last(log, n):
    a = actions(log)[-n:]
    return {"start": a[0][2] if a else {"in": ["BIG", "RB", "SMALL"]}, "acts": [x[1] for x in a], "states": [x[2] for x in a]}


def runs(arm):
    p = Path(arm) / "runs.tsv"
    if not p.is_file():
        return []
    keys = ("n", "kind", "seed", "why", "rc", "seconds", "quit")
    return [dict(zip(keys, (r.split("\t") + [""] * 7)[:7])) for r in p.read_text().splitlines() if r]


def short(symbol):
    """libQt6Qml.so.6.7.2+0x1ca5bc _ZN3QV414QObjectWrapper4wrapE...+0x18 -> libQt6Qml:QV4::QObjectWrapper::wrap, else library+offset"""
    f = symbol.strip().split()
    if len(f) < 2:
        return f[0]
    lib, mangled, names = re.sub(r"\.so.*", "", f[0].split("+")[0]), f[1].split("+")[0], []
    at = re.match(r"_ZN?K?", mangled)
    at = at.end() if at else len(mangled)
    while m := re.match(r"\d+", mangled[at:]):  # <length><name>, one after the other
        at += m.end()
        names.append(mangled[at:at + int(m[0])])
        at += int(m[0])
    return lib + ":" + ("::".join(names) or mangled)


def crash_text(arm, n):
    p = Path(arm) / ("crash-%s.txt" % n)
    return p.read_text(encoding="utf-8", errors="replace") if p.is_file() else ""


def sign(arm, run):
    if run["why"] == "hang":
        return "hang"
    if run["why"] == "memory":
        return "memory"
    if run["why"] != "exit" or int(run["rc"] or 0) not in CRASH:
        return ""
    text = crash_text(arm, run["n"])
    pc = re.search(r"^GONE CRASH .*, pc (.*)$", text, re.M)
    gone = re.search(r"^GONE DESTROYED \S+ class=(\S+)", text, re.M)
    js = re.search(r"^GONE JS (?:engine \d+: )?(?:frame=\{[^}]*?file=\"([^\"]*)\"[^}]*?line=\"(\d+)\")?", text, re.M)
    where = re.search(r"frame=\{level=\"0\",func=\"([^\"]*)\",file=\"([^\"]*)\",[^}]*?line=\"(\d+)\"", text)
    if not pc:
        log = [t for _, t in lines(Path(arm) / ("qt-%s.tsv" % run["n"])) if t.startswith("CRASH|")]
        return "crash " + (log[-1].split("|")[2] if log else "without a trace, status %s" % run["rc"])
    place = pc[1]
    if place.startswith(("libc.so", "libstdc++")):  # an abort: who asked for it
        frames = re.findall(r"^GONE   #\d+ (\S+ \S+)$", text, re.M)
        place = next((f for f in frames if not re.match(r"lib(c|stdc\+\+|gcc_s)\.so", f) and not re.search("QMessageLogger|qt_assert|vasprintf", f)), place)
    parts = ["crash " + short(place)]
    if gone and " signal 6 " not in text:
        parts.append("gone " + re.sub(r"^\d+", "", gone[1]))
    if where:
        parts.append("%s:%s %s" % (where[2].rsplit("/", 1)[-1], where[3], where[1]))
    elif js and js[1]:
        parts.append("%s:%s" % (js[1].rsplit("/", 1)[-1], js[2]))
    return ", ".join(parts)


def busy(arm, run):
    """How loaded the build host was during a run: on one that is far over its cores a frozen screen says little about Engine."""
    p = Path(arm) / "memory.tsv"
    rows = [r.split("\t") for r in p.read_text().splitlines()[1:]] if p.is_file() else []
    load = max((float(r[3]) for r in rows if len(r) > 3 and r[1] == run["n"]), default=0)
    return " (the host's load was up to %d: run it again on a quieter one)" % load if load > 16 else ""


def growth(arm, run):
    """kB a minute over the second half of a long run, None when it is too short to tell."""
    p = Path(arm) / "memory.tsv"
    rows = [r.split("\t") for r in p.read_text().splitlines()[1:]] if p.is_file() else []
    m = [(int(r[0]), int(r[2])) for r in rows if len(r) >= 3 and r[1] == run["n"]]
    if len(m) < 2 or m[-1][0] - m[0][0] < 600:
        return None
    m = m[len(m) // 2:]
    n, sx, sy = len(m), sum(a for a, _ in m), sum(b for _, b in m)
    sxx, sxy = sum(a * a for a, _ in m), sum(a * b for a, b in m)
    return round(60 * (n * sxy - sx * sy) / (n * sxx - sx * sx))


def report(roots, out=print):
    table, findings, errors, deep, boxed = [], {}, {}, {}, 0
    for root in roots:
        for arm in sorted(p.parent for p in Path(root).rglob("runs.tsv")):
            ui = arm.name.rsplit("-", 1)[0]
            start = next((t.split("|") for q in sorted(arm.glob("qt-*.tsv")) for _, t in lines(q) if t.startswith("START|")), ["", arm.parent.name])
            board, count, seconds, faults = start[1], 0, 0, 0
            replays = {}
            storm = None
            alone = all(r["kind"] == "replay" for r in runs(arm))  # STORM_REPLAY=: the replays are the run
            for r in runs(arm):
                log = arm / ("qt-%s.tsv" % r["n"])
                what = sign(arm, r)
                if r["kind"] == "replay" and not alone:
                    if storm is not None:
                        replays[storm] = "again in the replay" if what.split(",")[0] == storm.split(",")[0] else "replay ended with: " + (what or "nothing")
                        findings[storm][-1]["replay"] = replays[storm]
                    continue
                records = lines(log)
                for _, _, state in actions(log):
                    boxed += bool(state.get("box"))
                    deep[state.get("depth", "?")] = deep.get(state.get("depth", "?"), 0) + 1
                for text, k in script_errors(log).items():
                    errors[(ui, text)] = errors.get((ui, text), 0) + k
                n = sum(1 for _, t in records if t.startswith("ACT|"))
                count += n
                seconds += int(r["seconds"] or 0)
                storm = what or None
                bad = [what] if what else []
                if n == 0 and not what:
                    bad.append("the storm never began (%s, status %s)" % (r["why"], r["rc"]))
                for _, t in records:
                    f = t.split("|")
                    if f[0] == "FREEZE" and n:
                        bad.append("the screen stood still for 5 s and more" + busy(arm, r))
                    elif f[0] == "STUCK":
                        bad.append("a dialog that cannot be closed: " + "|".join(f[2:])[:160])
                    elif f[0] == "DEAD":
                        bad.append("the Control Center does not open")
                g = growth(arm, r)
                if g is not None and g > GROWTH_KB_PER_MIN:
                    bad.append("memory grows by %d MB a minute" % round(g / 1000))
                for b in bad:
                    findings.setdefault(b, []).append({"board": board, "ui": ui, "seed": r["seed"], "run": r["n"], "actions": n, "arm": str(arm),
                                                       "last": [json.dumps(a[1], ensure_ascii=False) for a in actions(log)[-20:]]})
                faults += what != ""
            table.append((board, ui, seconds / 3600, count, faults))
    for what, where in sorted(findings.items(), key=lambda f: -len(f[1])):
        out("%d x %s" % (len(where), what))
        for w in where[:4]:
            out("    %(board)s %(ui)s seed %(seed)s run %(run)s after %(actions)d actions" % w + (", " + w["replay"] if w.get("replay") else "") + "  " + w["arm"])
        out("    last: " + " ".join(where[0]["last"][-8:]))
    if errors:
        out("script errors (for the reader, not findings)")
        for (ui, text), k in sorted(errors.items(), key=lambda e: -e[1])[:25]:
            out("    %d x %s %s" % (k, ui, text))
    if boxed:
        out("a message box was in front of %d of %d actions" % (boxed, sum(deep.values())))
    if deep:
        out("lists open at an action: " + ", ".join("%d x depth %s" % (k, d) for d, k in sorted(deep.items(), key=lambda e: str(e[0]))))
    out("board screen hours actions crashes-and-hangs")
    for row in table:
        out("%s %s %.2f %d %d" % row)
    if not table:
        out("no storm ran: nothing is proven")
    return 1 if findings or not table else 0


def main(a):
    if a[0] == "probe":
        probe(*a[1:5], dict(v.split("=", 1) for v in a[5:]))
    elif a[0] == "actions":
        print(json.dumps(last(a[1], int(a[2])), ensure_ascii=False))
    elif a[0] == "sign":
        print(next((sign(a[1], r) for r in runs(a[1]) if r["n"] == a[2]), ""))
    elif a[0] == "report":
        return report(a[1:])
    else:
        raise SystemExit(__doc__)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
