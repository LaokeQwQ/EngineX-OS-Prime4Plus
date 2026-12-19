"""CLI tests against isolated Git repositories; never mutate the real checklist."""
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest

TOOL = Path(__file__).with_name('renumber_checklist.py').resolve()
FILE = 'docs/REGRESSION-CHECKLIST.md'
HEADER = ('## Regression Table (2 Rows)\n\n'
          '| # | Behaviour | Issue | Test | Acceptance |\n| --- | --- | --- | --- | --- |\n')
GAPS = '\n## Automated Test Gaps\n\n'


def row(i, title, test='test'):
    return f'| {i} | **{title}** | issue | {test} | acceptance |\n'


class RenumberTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.repo = Path(temp.name)
        self.git('init', '-q')
        self.git('config', 'user.name', 'checklist test')
        self.git('config', 'user.email', 'review@example.invalid')
        self.published = row(1, 'Alpha') + row(4, 'Bravo')  # Two historical holes.
        self.put(FILE, HEADER + self.published + GAPS)
        self.commit()
        self.git('update-ref', 'refs/remotes/origin/main', 'HEAD')

    def git(self, *args):
        return subprocess.check_output(['git', *args], cwd=self.repo, stderr=subprocess.STDOUT)

    def commit(self):
        self.git('add', '.')
        self.git('commit', '-qm', 'fixture')

    def put(self, name, body):
        p = self.repo / name
        p.parent.mkdir(exist_ok=True, parents=True)
        p.write_bytes(body.encode() if isinstance(body, str) else body)

    def read(self, name=FILE):
        return (self.repo / name).read_bytes().decode()

    def checklist(self, rows, gaps=''):
        self.put(FILE, HEADER + self.published + rows + GAPS + gaps)

    def run_tool(self, *args, rc=0):
        p = subprocess.run([sys.executable, str(TOOL), *args], cwd=self.repo,
                           stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        self.assertEqual(p.returncode, rc, p.stdout)
        return p.stdout

    def test_check_rejects_duplicates_without_writing(self):
        self.checklist(row(6, 'New A') + row(6, 'New B'))
        before = self.read()
        self.assertIn('Duplicate row 6', self.run_tool('--check', rc=1))
        self.assertEqual(before, self.read())

    def test_dry_run_preserves_every_byte_and_lists_each_occurrence(self):
        self.checklist(row(8, 'New A') + row(8, 'New B'))
        before = self.read(); result = self.run_tool('--dry-run')
        self.assertIn('8 -> 5  New A', result)
        self.assertIn('8 -> 6  New B', result)
        self.assertEqual(before, self.read())

    def test_published_ids_stay_pinned_when_new_rows_are_interleaved(self):
        self.put(FILE, HEADER + row(4, 'Inserted before Alpha') + row(1, 'Alpha') +
                 row(2, 'Reuses a historical hole') + row(4, 'Bravo') + GAPS)
        self.run_tool()
        self.assertEqual(re.findall(r'^\| (\d+) \|', self.read(), re.M), ['5','1','6','4'])
        self.assertIn('## Regression Table (4 Rows)', self.read())
        self.run_tool('--check')

    def test_gaps_match_by_id_not_duplicate_list_position(self):
        self.checklist(row(8, 'Pitch `PQT2`') + row(8, 'Filter #437'),
                       '9. **Row 8 — Filter #437 on hardware**\n'
                       '9. **Row 8 — Test `PQT2` manually**\n')
        self.run_tool()
        self.assertIn('1. **Row 6 — Filter', self.read())
        self.assertIn('2. **Row 5 — Test', self.read())
        self.run_tool('--check')

    def test_docs_tests_lists_anchors_constants_and_identity(self):
        self.checklist(row(7, 'First') + row(9, 'Second') + row(8, 'Third'))
        self.put('docs/walk.md', 'Rows `7`–`9` and row 9. [walk](REGRESSION-CHECKLIST.md#row-8)\n'
                 'Rows 7, 8, and 9; #9 is an issue and 9 ms is a duration.\n')
        self.put('tests/extensionless','See checklist row #9.\n')
        self.put('tools/component_test.go', '// checklist row 8\nconst checklistRow = 9\n')
        self.put('tests/test_walk.py', '# REGRESSION-CHECKLIST.md\nassert line.startswith("| 7 |")\n')
        self.run_tool()
        self.assertIn('Rows `5`, `7`, `6` and row 6.', self.read('docs/walk.md'))
        self.assertEqual(self.read('tests/extensionless'),'See checklist row #6.\n')
        self.assertIn('#row-7)', self.read('docs/walk.md'))
        self.assertIn('Rows 5, 7, and 6; #9 is an issue and 9 ms', self.read('docs/walk.md'))
        self.assertIn('row 7\nconst checklistRow = 6', self.read('tools/component_test.go'))
        self.assertIn('"| 5 |"', self.read('tests/test_walk.py'))
        self.run_tool('--check')  # No cascading replacements on the second run.

    def test_scoped_release_index_and_test_row_lookup_not_unrelated_numbers(self):
        self.checklist(row(7,'Pitch') + row(8,'Filter'))
        self.put('docs/release.md', 'Rows 7-8 in this release: `7` Pitch, `8` Filter.\n'
                 'The SQL row 8 and database row 7 cost `8` ms.\n')
        self.put('tests/walk.py','checklist_rows = [7, 8]\nchecklistRow(8)\n')
        self.run_tool()
        self.assertEqual(self.read('docs/release.md'), 'Rows 5-6 in this release: `5` Pitch, `6` Filter.\n'
                         'The SQL row 8 and database row 7 cost `8` ms.\n')
        self.assertEqual(self.read('tests/walk.py'),'checklist_rows = [5, 6]\nchecklistRow(6)\n')

    def test_git_revision_distinguishes_an_unqualified_duplicate_reference(self):
        self.checklist(row(8, 'Original lane'))
        self.put('docs/other.md','See row 8.\n'); self.commit()
        self.checklist(row(8, 'New lane') + row(8, 'Original lane'))
        self.run_tool()
        self.assertEqual(self.read('docs/other.md'), 'See row 6.\n')

    def test_ambiguous_reference_aborts_all_writes_and_accepts_explicit_binding(self):
        self.checklist(row(8, 'First lane') + row(8, 'Other lane'))
        self.put('docs/ambiguous.md', 'See Row 8.\n')
        before = self.read()
        msg = self.run_tool(rc=2)
        self.assertIn('docs/ambiguous.md:1: ambiguous row 8', msg)
        self.assertEqual(self.read(), before)
        self.assertEqual(self.read('docs/ambiguous.md'), 'See Row 8.\n')
        self.run_tool('--bind', 'docs/ambiguous.md:1:8=6')
        self.assertEqual(self.read('docs/ambiguous.md'), 'See Row 6.\n')

    def test_escapes_crlf_and_five_columns(self):
        original = row(8, r'Keep `a\|b`', r'`a|b` and `a\|b`')
        self.checklist(original)
        self.put(FILE, self.read().replace('\n', '\r\n').encode())
        self.run_tool()
        result = self.read()
        self.assertIn(row(5, r'Keep `a\|b`', r'`a\|b` and `a\|b`').replace('\n','\r\n'), result)
        self.assertNotRegex(result, r'(?<!\r)\n')
        self.assertTrue(all(len(re.findall(r'(?<!\\)\|', s)) == 6
                            for s in result.splitlines() if re.match(r'^\| \d', s)))

    def test_new_row_with_ambiguous_column_split_never_rewrites(self):
        self.checklist('| 8 | name | issue | test | unescaped | acceptance |\n')
        before = self.read(); out = self.run_tool(rc=2)
        self.assertIn('expected five cells; found 6', out)
        self.assertEqual(before, self.read())

    def test_short_published_row_preserves_content_and_gets_explicit_empty_cells(self):
        self.published = row(1, 'Alpha') + '| 4 | **Bravo** |\n'
        self.checklist(''); self.commit(); self.git('update-ref','refs/remotes/origin/main','HEAD')
        self.checklist(row(7,'Added'))
        self.run_tool()
        self.assertIn('| 4 | **Bravo** | | | |\n', self.read())
        self.run_tool('--check')

    def test_symlink_and_binary_documents_are_not_followed(self):
        self.checklist(row(8,'Added')); self.put('data.bin','row 8\n')
        os.symlink('../data.bin', self.repo / 'docs/alias.md')
        self.put('docs/binary.txt',b'row 8\0')
        self.run_tool()
        self.assertEqual(self.read('data.bin'), 'row 8\n')
        self.assertEqual(self.read('docs/binary.txt'), 'row 8\0')

    def test_historical_renumbering_is_not_a_live_pointer(self):
        self.checklist(row(8,'Added')); self.put('docs/history.md',
            'Rows 8-9 were renumbered to 2-3 last year; now see row 8.\n')
        self.run_tool()
        self.assertIn('Rows 8-9 were renumbered to 2-3 last year; now see row 5.',
                      self.read('docs/history.md'))


if __name__ == '__main__':
    unittest.main()
