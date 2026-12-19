"""Shape of docs/REGRESSION-CHECKLIST.md after merges (5.4.0.3 staging).

The checklist merges with `merge=union`, so a branch that renumbered rows another branch
also carries merges "clean" with both copies. On the 5.4.0.3 staging branch that left rows
617-620 a second time as 625-628, gap entries 31-33 again as 36-38, one row inside the gap
list, a blank line splitting the table, and gap cross-references pointing at other entries.
These checks catch each of those.
"""
import pathlib
import re
import unittest
from collections import defaultdict

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
CHECKLIST = REPO_ROOT / "docs/REGRESSION-CHECKLIST.md"

ROW = re.compile(r"^\| (\d+) \|\s*(.*)$")
GAP = re.compile(r"^(\d+)\. \*\*(Rows? [^—]+?) — (.*)$")
XREF = re.compile(r"\b(entry|gap) (\d+)\b")
# Published before 5.4.0.3 (origin/main d2013d7): the same behaviour recorded under more than
# one number. Their numbers are cited elsewhere, so they stay; no other group may appear.
LEGACY_SAME_TITLE = (
    frozenset({369, 374, 380, 392, 404}),
    frozenset({370, 375, 381, 393, 405}),
    frozenset({371, 376}),
)


def row_numbers(spec):
    nums = set()
    for a, b in re.findall(r"(\d+)(?:\s*[-–]\s*(\d+))?", spec):
        nums |= set(range(int(a), int(b or a) + 1))
    return nums


def parse(text):
    lines = text.splitlines()
    gaps_at = next((i for i, l in enumerate(lines) if l.startswith("## Automated Test Gaps")), len(lines))
    rows, gaps = [], []
    for i, line in enumerate(lines):
        m = ROW.match(line)
        if m:
            rows.append((i, int(m[1]), m[2]))
        m = GAP.match(line)
        if m and i > gaps_at:
            gaps.append((i, int(m[1]), row_numbers(m[2]), m[3]))
    return lines, gaps_at, rows, gaps


def title(body):
    m = re.match(r"\*\*(.+?)\*\*", body)
    return m[1] if m else body.split(" | ", 1)[0]


def normal(text):
    """Text without its own gap cross-reference numbers (the copies differed only there)."""
    return XREF.sub(r"\1 N", text).strip()


def problems(text):
    lines, gaps_at, rows, gaps = parse(text)
    out = []
    nums = [n for _, n, _ in rows]
    dup_nums = sorted({n for n in nums if nums.count(n) > 1})
    if dup_nums:
        out.append(f"row numbers used twice: {dup_nums}")

    for key, label in ((lambda b: title(b), "title"), (lambda b: normal(b), "text")):
        seen = defaultdict(set)
        for _, n, body in rows:
            seen[key(body)].add(n)
        for group in seen.values():
            if len(group) > 1 and not any(group <= legacy for legacy in LEGACY_SAME_TITLE):
                out.append(f"rows {sorted(group)} share the same {label}")

    seen = defaultdict(set)
    for _, n, _, body in gaps:
        seen[normal(body)].add(n)
    for group in seen.values():
        if len(group) > 1:
            out.append(f"gap entries {sorted(group)} share the same text")

    late = [n for i, n, _ in rows if i > gaps_at]
    if late:
        out.append(f"rows {late} sit in the Automated Test Gaps list, not in the table")
    table = [i for i, _, _ in rows if i < gaps_at]
    if table:
        for i in range(table[0], table[-1] + 1):
            if not ROW.match(lines[i]):
                out.append(f"line {i + 1} splits the table: {lines[i][:60]!r}")

    m = re.search(r"^## Regression Table \((\d+) Rows\)", text, re.M)
    if m and int(m[1]) != len(rows):
        out.append(f"table heading says {m[1]} rows, the table has {len(rows)}")

    ordinals = [n for _, n, _, _ in gaps]
    if ordinals != list(range(1, len(ordinals) + 1)):
        out.append(f"gap entries are not numbered 1..{len(ordinals)}: {ordinals}")
    known = set(nums)
    for _, n, cited, _ in gaps:
        missing = sorted(cited - known)
        if missing:
            out.append(f"gap entry {n} names rows that do not exist: {missing}")

    by_number = {n: cited for _, n, cited, _ in gaps}
    for _, n, body in rows:
        for m in XREF.finditer(body):
            k = int(m[2])
            if n not in by_number.get(k, set()):
                out.append(f"row {n} cites {m[0]}, but that gap entry does not name row {n}")
    return out


class ChecklistShapeTest(unittest.TestCase):
    def test_the_checklist_has_one_copy_of_each_row_and_gap_entry(self):
        self.assertEqual(problems(CHECKLIST.read_text(encoding="utf-8")), [])


HEAD = "## Regression Table (3 Rows)\n\n| # | B | I | T | A |\n| --- | --- | --- | --- | --- |\n"
GAPS = "\n## Automated Test Gaps (`[NO AUTOMATED TEST]`)\n\n"


def row(n, t, tail="see entry 1 under Automated Test Gaps"):
    return f"| {n} | **{t}**: body | #1 | test | {tail} |\n"


def gap(n, rows, t):
    return f"{n}. **{rows} — {t} (`[NO AUTOMATED TEST]`)**: owed on a deck.\n"


GOOD = HEAD + row(1, "Alpha") + row(2, "Bravo", "none") + row(3, "Charlie", "gap 2") + GAPS + gap(1, "Row 1", "Alpha deck") + gap(2, "Rows 2-3", "Bravo deck")


class ChecklistShapeRulesTest(unittest.TestCase):
    """Each rule fires on the defect it was written for, and only on it."""

    def test_a_well_formed_fixture_passes(self):
        self.assertEqual(problems(GOOD), [])

    def test_a_row_repeated_under_a_new_number_fails(self):
        text = GOOD.replace("(3 Rows)", "(4 Rows)").replace(GAPS, row(4, "Alpha", "see entry 2 under Automated Test Gaps") + GAPS)
        self.assertTrue(any("share the same" in p for p in problems(text)), problems(text))

    def test_a_gap_entry_repeated_under_a_new_number_fails(self):
        text = GOOD + gap(3, "Row 3", "Bravo deck")
        self.assertIn("gap entries [2, 3] share the same text", problems(text))

    def test_a_row_inside_the_gap_list_fails(self):
        text = GOOD.replace("(3 Rows)", "(4 Rows)") + row(4, "Delta", "none")
        self.assertIn("rows [4] sit in the Automated Test Gaps list, not in the table", problems(text))

    def test_a_blank_line_inside_the_table_fails(self):
        text = GOOD.replace(row(2, "Bravo", "none"), "\n" + row(2, "Bravo", "none"))
        self.assertTrue(any("splits the table" in p for p in problems(text)), problems(text))

    def test_a_cross_reference_to_another_gap_entry_fails(self):
        text = GOOD.replace("Charlie**: body | #1 | test | gap 2", "Charlie**: body | #1 | test | gap 1")
        self.assertIn("row 3 cites gap 1, but that gap entry does not name row 3", problems(text))

    def test_a_gap_entry_naming_a_missing_row_fails(self):
        text = GOOD + gap(3, "Row 9", "Nine deck")
        self.assertIn("gap entry 3 names rows that do not exist: [9]", problems(text))

    def test_reused_numbers_and_wrong_counts_fail(self):
        text = GOOD.replace("| 3 | **Charlie", "| 2 | **Charlie").replace(gap(2, "Rows 2-3", "Bravo deck"), gap(3, "Row 2", "Bravo deck"))
        found = problems(text)
        self.assertIn("row numbers used twice: [2]", found)
        self.assertIn("gap entries are not numbered 1..2: [1, 3]", found)

    def test_only_the_published_legacy_groups_are_allowed(self):
        legacy = HEAD.replace("(3 Rows)", "(3 Rows)") + row(371, "Same", "none") + row(376, "Same", "none") + row(377, "Same", "none") + GAPS
        self.assertEqual(problems(legacy.replace(row(377, "Same", "none"), row(377, "Other", "none"))), [])
        self.assertIn("rows [371, 376, 377] share the same title", problems(legacy))


if __name__ == "__main__":
    unittest.main()
