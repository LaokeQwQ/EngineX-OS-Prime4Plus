#!/usr/bin/env python3
"""Renumber merged regression rows relative to origin/main; run inside the checkout.

Default: write the complete validated plan. --check and --dry-run never write.
Explicit row references (including lists, ranges, anchors and test constants) are
resolved once, against the original IDs. For a repeated number, consult the
line's Git revision, then exact issue/code/title evidence. Never guess an ordinal.
For an unresolved reference, pass --bind 'PATH:LINE:OLD=NEW' from the mapping.
Unrelated numbers, issue IDs and historical renumbering statements are not IDs.
"""
import argparse
from collections import Counter, defaultdict
from dataclasses import dataclass
from functools import lru_cache
import os
from pathlib import Path
import re
import subprocess
import sys

CHECKLIST = 'docs/REGRESSION-CHECKLIST.md'
ROW = re.compile(r'^\s*\|[ \t]*(\d+)[ \t]*\|')
CODE = re.compile(r'(?<!`)(`+)(?!`)(.+?)(?<!`)\1(?!`)')
PIPE = re.compile(r'(\\*)\|')
NUM = r'`?#?\d+`?'
SEP = r'(?:\s*(?:,\s*(?:and\s+)?|[-–—/]|\.\.|\band\b|\bto\b)\s*)'
REF = re.compile(r'(?P<prefix>\brows?(?:\s*[:=]\s*|\s+)|'
                 r'\b(?:checklist|regression)[_-]?rows?\s*(?:[:=]\s*[\[(]?|\()\s*|'
                 r'\b(?:checklist|regression)\s*#\s*|REGRESSION-CHECKLIST\.md#|(?:#|\bchecklist[-_])row[-_])'
                 r'(?P<ids>' + NUM + r'(?:' + SEP + NUM + r')*)(?![\w.]*\w)', re.I)
# Inline release-note index: 'Rows 7–9 ...: `7` Pitch, `8` Filter, ...'.
INDEX = re.compile(r'(^|,\s*)(`)(\d+)(`)(?=\s+\S)')
NON_CHECKLIST = re.compile(r'\b(?:SQL|database|spreadsheet|pixel|dataframe)\s+$', re.I)
HISTORY = re.compile(r'\brows?\s+[`#\d –—.,/-]+\s+(?:were|was)\s+renumbered\s+to\b', re.I)
GAP = re.compile(r'^(\s*)(\d+)(\.\s+\*{0,2}Rows?\b)', re.I)


def git(*args):
    return subprocess.check_output(['git', *args], stderr=subprocess.PIPE)


def table_rows(text):
    return [(n, int(m[1]), line) for n, line in enumerate(text.splitlines(True), 1)
            if (m := ROW.match(line))]


def key(line):
    """Stable identity, ignoring the row number and literal-pipe escaping."""
    body = line[ROW.match(line).end():].lstrip()
    title = re.match(r'\*\*(.+?)\*\*', body)
    return (title[1] if title else re.split(r'\s+\|', body, 1)[0]).replace(r'\|', '|').strip()


def columns(line, legacy):
    """Do not split/rejoin valid cells. Markdown tables need escapes even in code."""
    end = line[len(line.rstrip()):]
    body = line.rstrip()
    def separators(s):
        return [m.end()-1 for m in PIPE.finditer(s) if len(m[1]) % 2 == 0]
    marks = separators(body)
    if not marks or marks[-1] != len(body)-1:
        body += ' |'
        marks = separators(body)
    if len(marks) > 6:
        def escape_code(m):
            return PIPE.sub(lambda p: p[0] if len(p[1]) % 2 else '\\' + p[0], m[0])
        body = CODE.sub(escape_code, body)
        marks = separators(body)
    if legacy and len(marks) < 6:
        # Old published short rows omitted cells. Preserve the existing cells in
        # their original columns and make the missing trailing cells explicit.
        body += ' |' * (6 - len(marks))
        marks = separators(body)
    if len(marks) != 6:
        raise ValueError(f'expected five cells; found {len(marks)-1}. Escape literal pipes as \\|')
    return body + end


@dataclass(frozen=True)
class Row:
    line: int
    old: int
    new: int
    title: str


def layout(base, current):
    oldrows = table_rows(base)
    if not oldrows or not table_rows(current):
        raise ValueError('no numbered checklist rows in base or working file')
    old = {i: key(s) for _, i, s in oldrows}
    if len(old) != len(oldrows):
        raise ValueError('base itself has duplicate row numbers; choose a clean --base')
    numbered = table_rows(current)
    counts = Counter(i for _, i, _ in numbered)
    pinned = set()
    for i, title in old.items():
        if counts[i] == 0:
            continue  # Removed base rows do not make their numbers reusable.
        choices = [n for n, j, s in numbered if i == j and (counts[i] == 1 or key(s) == title)]
        if len(choices) != 1:
            raise ValueError(f'cannot distinguish published row {i} from its copies')
        pinned.add(choices[0])
    number = max(old)
    rows = []
    for n, i, s in numbered:
        if n not in pinned:
            number += 1
        rows.append(Row(n, i, i if n in pinned else number, key(s)))
    return rows, pinned


def outside_or_symlink(p):
    return p.resolve() != Path.cwd().resolve() / p


def source_path(name):
    p = Path(name)
    if p.suffix.lower() in {'.md', '.mdx', '.rst', '.txt', '.adoc'}:
        return True
    # Do not require a language extension: many release-gate tests are shell
    # scripts with no suffix. Binary fixtures are discarded before decoding.
    return ('test' in p.name.lower() or p.name.upper().startswith('README')
            or any(x in {'test', 'tests', 'docs'} for x in p.parts))



@lru_cache(maxsize=None)
def origin(path, line):
    try:
        return git('blame', '--porcelain', '-L', f'{line},{line}', '--', path).split()[0].decode()
    except subprocess.CalledProcessError:
        return ''


@lru_cache(maxsize=None)
def snapshot(rev):
    ids = defaultdict(set)
    if rev and rev.strip('0'):
        for _, i, s in table_rows(git('show', rev + ':' + CHECKLIST).decode('utf8')):
            ids[i].add(key(s))
    return ids


class Plan:
    def __init__(self, base, bindings):
        if outside_or_symlink(Path(CHECKLIST)):
            raise ValueError('refusing a symlinked checklist')
        self.before = Path(CHECKLIST).read_bytes().decode('utf8')
        self.rows, self.pinned = layout(base, self.before)
        self.groups = defaultdict(list)
        for row in self.rows:
            self.groups[row.old].append(row)
        self.bindings = dict(bindings)
        self.used = set()
        self.notes = []
        self.repaired = []
        self.changes = {}

    def resolve(self, i, path, n, line):
        choices = self.groups[i]
        if not choices or all(r.old == r.new for r in choices):
            return i
        binding = (path, n, i)
        if binding in self.bindings:
            target = self.bindings[binding]
            if any(r.new == target for r in choices):
                self.used.add(binding)
                return target
            raise ValueError(f'{path}:{n}: invalid binding {i}={target}')
        if len(choices) == 1:
            return choices[0].new
        # A doc or test added in a lane often saw just one of the now-colliding rows.
        try:
            known = snapshot(origin(path, n))[i]
        except subprocess.CalledProcessError:  # File may predate the checklist.
            known = set()
        historic = [r for r in choices if r.title in known]
        if len(historic) == 1:
            return historic[0].new
        choices = historic or choices
        # A merge may itself have introduced the line. Only use literal anchors:
        # complete title, exact issue #, or identifiers in backticks on both sides.
        def anchors(s):
            return set(re.findall(r'`([^`]*[A-Za-z][^`]*)`', s)) | set(re.findall(r'(?<!\w)#\d+\b', s))
        evidence = anchors(line)
        match = [r for r in choices if r.title in line or anchors(r.title) & evidence]
        if len(match) == 1:
            return match[0].new
        raise ValueError(f'{path}:{n}: ambiguous row {i}; use --bind PATH:LINE:{i}=NEW; '
                         'candidates: ' + ', '.join(str(r.new) for r in choices))

    def refs(self, line, path, n):
        def rewrite(m):
            if NON_CHECKLIST.search(line[:m.start()]):
                return m[0]
            # Historical "rows A-B were renumbered to C-D" is a changelog fact.
            if any(h.start() <= m.start() < h.end() for h in HISTORY.finditer(line)):
                return m[0]
            ids = m['ids']
            def item(t):
                a = int(t[1])
                b = int(t[3]) if t[3] else a
                if b < a or b - a > 10000:
                    raise ValueError(f'{path}:{n}: invalid row range {a}..{b}')
                mapped = [self.resolve(i, path, n, line) for i in range(a, b+1)]
                if mapped == list(range(a, b+1)):
                    return t[0]
                if len(mapped) == 1 or all(y == x+1 for x, y in zip(mapped, mapped[1:])):
                    endpoints = iter((mapped[0], mapped[-1]))
                    return re.sub(r'\d+', lambda _: str(next(endpoints)), t[0])
                # Noncontiguous range: do not accidentally include unrelated rows.
                form = t[0].split(t[2], 1)[0]
                return ', '.join(re.sub(r'\d+', str(i), form) for i in mapped)
            ids = re.sub(r'`?#?(\d+)`?(?:(\s*(?:[-–—]|\.\.|\bto\b)\s*)`?#?(\d+)`?)?', item, ids, flags=re.I)
            return m['prefix'] + ids
        # Apply this first, on the original IDs. An inline index has explicit
        # row context, unlike bare numbers elsewhere in prose, URLs or code.
        lead, sep, tail = line.partition(': ')
        if sep and re.match(r'\s*Rows\s+', lead, re.I) and REF.search(lead) and INDEX.match(tail):
            tail = INDEX.sub(lambda m: m[1] + m[2] + str(
                self.resolve(int(m[3]), path, n, line)) + m[4], tail)
            line = lead + sep + tail
        result = REF.sub(rewrite, line)
        # Tests also assert literal Markdown cell prefixes, often in startswith().
        if self.test_looks_up_rows:
            result = re.sub(r'''(["']\|\s*)(\d+)(\s*\|)''', lambda m: m[1] + str(
                self.resolve(int(m[2]), path, n, line)) + m[3], result)
        return result

    def build(self):
        by_line = {r.line: r for r in self.rows}
        tracked = {os.fsdecode(s) for s in git('ls-files', '-z', '-co', '--exclude-standard').split(b'\0') if s}
        files = [CHECKLIST] + sorted(p for p in tracked if p != CHECKLIST and source_path(p))
        for path in files:
            p = Path(path)
            if outside_or_symlink(p) or not p.is_file():
                continue
            with p.open('rb') as stream:
                prefix = stream.read(8192)
                if b'\0' in prefix:
                    continue
                data = prefix + stream.read()
            if b'\0' in data:
                continue
            body = data.decode('utf8', errors='surrogateescape')
            self.test_looks_up_rows = 'test' in path.lower() and 'REGRESSION-CHECKLIST' in body
            result = []
            gaps = False
            ordinal = 0
            for n, line in enumerate(body.splitlines(True), 1):
                original = line
                if path == CHECKLIST:
                    if line.startswith('## '):
                        gaps = line.startswith('## Automated Test Gaps')
                    if n in by_line:
                        r = by_line[n]
                        try:
                            line = columns(line, n in self.pinned)
                            if line != original:
                                self.repaired.append(n)
                        except ValueError as e:
                            raise ValueError(f'{path}:{n}: {e}') from e
                        m = ROW.match(line)
                        line = line[:m.start(1)] + str(r.new) + line[m.end(1):]
                    elif line.startswith('## Regression Table'):
                        line = re.sub(r'\d+(?= Rows\))', str(len(self.rows)), line)
                    elif gaps and GAP.match(line):
                        ordinal += 1
                        line = GAP.sub(lambda m: m[1] + str(ordinal) + m[3], line)
                line = self.refs(line, path, n)
                if line != original and not (path == CHECKLIST and n in by_line):
                    self.notes.append(f'{path}:{n}: {original.strip()[:65]} => {line.strip()[:65]}')
                result.append(line)
            new = ''.join(result).encode('utf8', errors='surrogateescape')
            if new != data:
                self.changes[path] = new
        if self.bindings.keys() - self.used:
            raise ValueError('unused --bind (file or line moved?)')


def binding(text):
    m = re.fullmatch(r'(.+):(\d+):(\d+)=(\d+)', text)
    if not m:
        raise argparse.ArgumentTypeError('expected PATH:LINE:OLD=NEW')
    return (m[1],int(m[2]),int(m[3])),int(m[4])


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument('--check', action='store_true', help='exit 1 if changes are needed')
    modes.add_argument('--dry-run', action='store_true', help='show the plan without writing')
    parser.add_argument('--base', default='origin/main')
    parser.add_argument('--bind', action='append', type=binding, default=[])
    args = parser.parse_args()
    try:
        os.chdir(os.fsdecode(git('rev-parse','--show-toplevel').rstrip(b'\n')))
        base = git('show', args.base + ':' + CHECKLIST).decode('utf8')
        plan = Plan(base, args.bind)
        print('Base:', args.base, '; new rows in file order:')
        for r in plan.rows:
            if r.line not in plan.pinned:
                print(f'  L{r.line}: {r.old} -> {r.new}  {r.title[:85]}')
        for i, group in plan.groups.items():
            if len(group) > 1:
                print(f'Duplicate row {i}: lines ' + ', '.join(str(r.line) for r in group))
        plan.build()
        if plan.repaired:
            print('Five-cell formatting repairs at checklist lines:', ', '.join(map(str, plan.repaired)))
        for note in plan.notes:
            print(note)
        print(f'{len(plan.changes)} file(s) would change: ' + ', '.join(plan.changes))
        if args.check:
            return int(bool(plan.changes))
        if not args.dry_run:
            for path, data in plan.changes.items():
                Path(path).write_bytes(data)
        return 0
    except (OSError, ValueError, subprocess.CalledProcessError) as exc:
        print('error:', exc, file=sys.stderr)
        return 2


if __name__ == '__main__':
    sys.exit(main())
