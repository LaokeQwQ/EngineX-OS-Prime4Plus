#!/usr/bin/env python3
"""Read the output of ui-monkey.sh and say what is wrong (exit 1), or that nothing is (exit 0).

    python3 -I tools/az01-packer/ui_monkey_report.py <dir> [--all]

- Warnings: every QML / script message (a qrc: or file: location, TypeError, ReferenceError, binding loop, a file that cannot be
  opened) of the EngineX runs that no stock run of the same directory has, compared by file and text without line numbers.
- Runs: a crash or a hang of Engine, a start that never reached the pages, a dialog that no button closes (STUCK), a screen
  that no longer answers a swipe (DEAD), a page step that did not do its work (FAIL), a stock swipe action the pack lost (SWIPE), memory that keeps growing.
Each finding names the page and the last actions before it; the seed in runs.tsv and the START line plays them again.
--all also lists the messages both UIs print.
"""
import collections
import re
import sys
from pathlib import Path

# Messages that only the sandbox or only the way the probe drives Engine causes. One line of reason each.
KNOWN = [
    (r'^UIMK ', 'the probe itself'),
    (r'^Cannot open /dev/rfkill for reading!$', 'no such device in the sandbox; EngineX starts Bluetooth on boards whose stock Engine does not'),
]
KNOWN = [(re.compile(p), why) for p, why in KNOWN]
SCRIPT = re.compile(r'qrc:/|file:///|TypeError|ReferenceError|SyntaxError|RangeError|Binding loop|is not (?:a function|defined|installed|a type)|'
                    r'Cannot (?:read|assign|call|open|set|anchor)|Unable to assign|No such file|does not exist|non-existent|<Unknown File>|failed to load component')
LOCATION = re.compile(r'((?:qrc|file):[^\s:]*?)(?::(-?\d+))?(?::(-?\d+))?(?=[:\s]|$)')
MIN_MEMORY_SPAN = 120   # seconds of monkey time before growth means anything
MEMORY_KB_PER_MIN = 6000


def normal(text):
    """The message without what changes from run to run or from build to build: line numbers, addresses, ids, numbers."""
    t = re.sub(r'((?:qrc|file):[^\s:]*\.(?:qml|js|png|svg|mjs))(?::-?\d+)+', r'\1', text)
    t = re.sub(r'<Unknown File>(?::-?\d+)+', '<Unknown File>', t)
    t = re.sub(r'0x[0-9a-fA-F]+', '0x', t)
    t = re.sub(r'_QML(?:TYPE)?_\d+(?:_QML_\d+)?', '_QML', t)
    t = re.sub(r'[0-9a-f]{8}-[0-9a-f-]{27}', '<uuid>', t)
    t = re.sub(r'\b[0-9a-f]{16}\b', '<id>', t)
    t = re.sub(r'\b\d+(?:\.\d+)?\b', '#', t)
    return re.sub(r'\s+', ' ', t).strip()


def read_log(path):
    """[(ms, type, thread, category, text)] of a qt.tsv; several Engine runs follow one another in it."""
    rows = []
    for line in Path(path).read_text('utf-8', 'replace').splitlines():
        f = line.split('\t', 4)
        if len(f) == 5 and f[0].isdigit():
            rows.append((int(f[0]), f[1], f[2], f[3], f[4]))
    return rows


def is_script(row):
    return row[1] != 'D' and not row[4].startswith('UIMK ') and bool(SCRIPT.search(row[4]))


def known(text):
    return next((why for pattern, why in KNOWN if pattern.search(text)), None)


def messages(rows):
    """{normal text: [count, first full text, page at the first one, the actions before it]} of the script messages."""
    out = collections.OrderedDict()
    page, acts = 'startup', collections.deque(maxlen=6)
    for row in rows:
        text = row[4]
        if text.startswith('UIMK '):
            f = text[5:].split('|')
            if f[0] == 'START':
                page, _ = 'start', acts.clear()
            elif f[0] == 'PAGE':
                page = '/'.join(f[1:3])
                acts.clear()
            elif f[0] in ('ACT', 'TAP', 'DIALOG', 'LANG'):
                acts.append('|'.join(f)[:90])
            continue
        if not is_script(row) or known(text):
            continue
        key = normal(text)
        if key in out:
            out[key][0] += 1
        else:
            out[key] = [1, text, page, list(acts)]
    return out


def growth(path):
    """(kB per minute, seconds) of the Engine's memory over the last two thirds of the samples (least squares), or None."""
    pts = []
    for line in Path(path).read_text().splitlines()[1:]:
        f = line.split('\t')
        if len(f) == 3 and f[1] == 'engine':
            pts.append((float(f[0]), float(f[2])))
    pts = pts[len(pts) // 3:]
    if len(pts) < 10:
        return None
    n = len(pts)
    mx, my = sum(p[0] for p in pts) / n, sum(p[1] for p in pts) / n
    d = sum((p[0] - mx) ** 2 for p in pts)
    return (60 * sum((p[0] - mx) * (p[1] - my) for p in pts) / d if d else 0.0, pts[-1][0] - pts[0][0])


def arm_findings(arm, rows):
    """What went wrong in one arm besides new messages."""
    out = []
    records = [r[4][5:].split('|') for r in rows if r[4].startswith('UIMK ')]
    kinds = collections.Counter(r[0] for r in records)
    if not kinds['START']:
        out.append('Engine never reached the pages')
    elif not kinds['TOUR-DONE'] and not (kinds['SOAK'] and kinds['DONE']):  # a soak arm has no tour
        out.append('the page tour never ended (last record: %s)' % '|'.join(records[-1])[:120])
    for r in records:
        if r[0] in ('STUCK', 'DEAD', 'KNOB', 'FAIL', 'PROBE-ERROR', 'CRASH'):
            out.append('%s: %s' % (r[0], '|'.join(r[1:])[:300]))
    # An arm about drives that never saw its drives has tried nothing, however calm it was.
    if any(r[:2] == ['TIMEOUT', 'drives come'] for r in records):
        out.append('the USB drives never came: this arm has tried nothing')
    runs = arm / 'runs.tsv'
    for line in runs.read_text().splitlines() if runs.exists() else []:
        run, why, rc, reason = (line.split('\t') + ['', '', ''])[:4]
        if why in ('timeout', 'memory'):
            out.append('run %s: Engine stopped by the harness (%s)' % (run, why))
        elif why == 'exit' and (int(rc or 0) >= 128 or not reason.strip()):
            out.append('run %s: Engine died with status %s, quit reason "%s"' % (run, rc, reason.strip()))
    return out


# Words that are the same in every language: product and format names.
NAMES = re.compile(r'^(?:EngineX|Engine(?: DJ| OS)?|Serato|Traktor|Pioneer|rekordbox|TIDAL|Beatport|Beatsource|SoundCloud|Deezer|Spotify|'
                   r'StageLinQ|SoundSwitch|Pro DJ Link|Wi-Fi|Bluetooth|WebDAV|NAS|BPM|MIDI|USB|SD|LED|HID|EQ|FX|DVS|Stems|Mic|OK|Auto|Line|Phono)$', re.I)


def text_review(rows):
    """What a person has to look at in a text arm, each once: CUT (Qt elided it or it is wider than its item), OVERLAP (two texts
    painted over each other) and ENGLISH (the same Latin words the English screen shows). Pictures decide; nothing here fails a run."""
    screens = collections.OrderedDict()
    for row in rows:
        if row[4].startswith('UIMK TEXT|'):
            f = row[4].split('|', 8)
            if len(f) == 9:
                screens.setdefault(f[1], []).append((*map(int, f[2:7]), f[7] == '1', f[8]))
    english = collections.defaultdict(set)
    for where, items in screens.items():
        lang, page = where.split('.', 1)
        if lang == 'en':
            english[page.rsplit('.', 1)[0]].update(i[6] for i in items)
    out, seen = [], set()

    def add(kind, where, text):
        lang = where.split('.', 1)[0]
        if (kind, lang, text) not in seen:
            seen.add((kind, lang, text))
            out.append('%s %s: %s' % (kind, where, text))
    for where, items in screens.items():
        lang, page = where.split('.', 1)
        for i, (x, y, w, h, item, cut, text) in enumerate(items):
            if cut or w > item + 2:
                add('CUT', where, text[:160])
            # The browser, Track Info and the source list lie over the deck view: texts of two layers share places there.
            for x2, y2, w2, h2, _, _, other in [] if re.match(r'main|browse|deck|sources', page) else items[i + 1:]:
                if other != text and min(x + w, x2 + w2) - max(x, x2) > 3 and min(y + h, y2 + h2) - max(y, y2) > min(h, h2) * 0.3:
                    add('OVERLAP', where, '%s <> %s' % (text[:70], other[:70]))
            if lang == 'en' or not re.search(r'[A-Za-z]{3}', text) or re.search(r'[\u3400-\u9fff]', text) or NAMES.match(text):
                continue
            # Spanish shares many single words with English: only a phrase left as it was counts there.
            if text in english[page.rsplit('.', 1)[0]] and (lang.startswith('zh') or len(text.split()) >= 3):
                add('ENGLISH', where, text[:160])
    return out


def swipes(rows):
    """{(row title, streamed or local, side): set of the actions Engine holds for it}"""
    out = {}
    for row in rows:
        f = row[4].split('|')
        if f[0] == 'UIMK SWIPE' and len(f) >= 5:
            out[tuple(f[1:4])] = {a for a in f[4].split(',') if a}
    return out


def swipe_findings(mine, stock):
    """Stock swipe actions the pack loses. Its own Stems action replaces stock's (#513)."""
    out = []
    for key, actions in stock.items():
        lost = sorted(a for a in actions - mine.get(key, set()) if 'stem' not in a.lower())
        if key in mine and lost:
            out.append('SWIPE: the %s row "%s" lost stock\'s %s action: %s' % (key[1], key[0], key[2], ', '.join(lost)))
    return out


def report(root, show_all=False, out=print):
    root = Path(root)
    arms = sorted(p.parent for p in root.glob('*/qt.tsv'))
    logs = {a.name: read_log(a / 'qt.tsv') for a in arms}
    stock, stock_swipes = collections.OrderedDict(), {}
    for name, rows in logs.items():
        if name.startswith('stock'):
            stock.update(messages(rows))
            stock_swipes.update(swipes(rows))
    bad = 0
    for arm in arms:
        rows = logs[arm.name]
        found = arm_findings(arm, rows)
        if not arm.name.startswith('stock'):
            found += swipe_findings(swipes(rows), stock_swipes)
        mine = messages(rows)
        new = {} if arm.name.startswith('stock') else {k: v for k, v in mine.items() if k not in stock}
        start = next((r[4][5:] for r in rows if r[4].startswith('UIMK START')), 'no START')
        out('== %s: %s' % (arm.name, start))
        out('   %d script messages, %d kinds, %d kinds stock does not print' % (sum(v[0] for v in mine.values()), len(mine), len(new)))
        g = growth(arm / 'memory.tsv') if (arm / 'memory.tsv').exists() else None
        if g:
            out('   memory: %+.0f kB per minute over the last %.0f s' % g)
            if g[1] >= MIN_MEMORY_SPAN and g[0] > MEMORY_KB_PER_MIN and arm.name.endswith('monkey'):
                found.append('memory grows by %.0f kB per minute' % g[0])
        for f in found:
            out('   FINDING ' + f)
        for line in text_review(rows):
            out('   REVIEW ' + line)
        for key, (count, text, page, acts) in new.items():
            out('   NEW x%d on %s: %s' % (count, page, text[:400]))
            for a in acts[-3:]:
                out('        after ' + a)
        if show_all:
            for key, (count, text, page, _) in mine.items():
                if key not in new:
                    out('   both x%d on %s: %s' % (count, page, text[:300]))
        bad += len(new) + (0 if arm.name.startswith('stock') else len(found))
    if not arms:
        out('no runs under %s' % root)
        return 2
    if not stock and any(not a.name.startswith('stock') for a in arms):
        out('no stock run to compare with: every message counts as new')
    out('UIMONKEY %s' % ('FAIL: %d findings' % bad if bad else 'PASS'))
    return 1 if bad else 0


if __name__ == '__main__':
    args = [a for a in sys.argv[1:] if not a.startswith('--')]
    if len(args) != 1:
        sys.exit(__doc__)
    sys.exit(report(args[0], '--all' in sys.argv))
