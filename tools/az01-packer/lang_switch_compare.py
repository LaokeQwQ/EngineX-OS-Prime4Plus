#!/usr/bin/env python3
"""Gate of doc-shots.sh DOC_SHOT_LANG_SWITCH: the screens after a live switch must read exactly as after a fresh start.

Usage: lang_switch_compare.py <engine log of the switch run> <engine log of the fresh run> [<to language>]

Both logs hold the TXT records of lang-switch-probe.qml ("LANGSW-PROBE TXT <view>|<text>"): the switch run started in the
<from> language and switched on the Language row with no restart, the fresh run started in <to>. For every view the probe
walks after the switch, the set of texts on screen must be the same in both runs. The "before ..." views of the switch run show
<from> on purpose and are left out. Exit 0 when every view matches, 1 with a list of the differing texts otherwise (also when a
view is missing or empty in either run, so a probe that saw nothing never passes).
"""
import re
import sys

# The views lang-switch-probe.qml scans after the switch (and in the fresh run), in its order.
VIEWS = ("Settings > Device", "after Playlists", "after Prepare", "after Files", "after History", "after Search", "Sources")
RECORD = re.compile(r"LANGSW-PROBE TXT (.*?)(?:\s+\[\d{4}-\d\d-\d\dT[^\]]*\].*)?$")


def texts(path):
    """{view: set of texts} from one Engine log."""
    out = {}
    with open(path, encoding="utf-8", errors="replace") as f:
        for line in f:
            m = RECORD.search(line.rstrip("\n"))
            if not m or "|" not in m.group(1):
                continue
            view, text = m.group(1).split("|", 1)
            out.setdefault(view.strip(), set()).add(text.strip())
    return out


def compare(switched, fresh):
    """Lines that name every difference; empty when the runs match."""
    problems = []
    for view in VIEWS:
        a, b = switched.get(view, set()), fresh.get(view, set())
        if not a:
            problems.append(f"MISSING {view} | no text seen after the switch")
        if not b:
            problems.append(f"MISSING {view} | no text seen after a fresh start")
        for t in sorted(a - b):
            problems.append(f"DIFF {view} | only after the switch: {t}")
        for t in sorted(b - a):
            problems.append(f"DIFF {view} | only after a fresh start: {t}")
    return problems


def main(argv):
    if len(argv) not in (3, 4):
        print(__doc__.strip().split("\n")[2], file=sys.stderr)
        return 2
    switched, fresh = texts(argv[1]), texts(argv[2])
    to = argv[3] if len(argv) == 4 else "the target language"
    problems = compare(switched, fresh)
    n = sum(len(switched.get(v, ())) for v in VIEWS)
    for p in problems:
        print("LANGSW-COMPARE " + p)
    print(f"LANGSW-COMPARE views={len(VIEWS)} texts={n} differences={len(problems)}")
    if problems:
        print(f"LANGSW-COMPARE FAIL: the screens after the live switch differ from a fresh start in {to}")
        return 1
    print(f"LANGSW-COMPARE PASS: the screens after the live switch equal a fresh start in {to}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
