"""Ratchet board lists that gate on-screen or Web Console features."""
from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
ARMHF_ALL_IN_ONE = ('JC11', 'JC11S', 'JP20', 'JP21', 'NH08', 'NH08S', 'NH10', 'SCLIVE4', 'PRIME4PLUS')
AZ04 = ('PRIME4G2', 'SYSTEMONE', 'JP24', 'RMZ2')

# Temporary misses owned by other lanes or by a hardware-specific board policy. Entries are substring anchors,
# not line numbers, so the allowlist remains reviewable when surrounding code moves. This set may only shrink.
BOARD_LIST_ALLOWLIST = {
    ('pkg/webui/index.html', 'const revTailBoards='),
    ('tools/ui-mod/build_packs.py', '"JP20": ["Channel1"'),
    ('tools/ui-mod/build_packs.py', 'scHasAutoLoopKnob:'),
    ('tools/ui-mod/build_packs.py', 'scIsMixstream:'),
    ('tools/ui-mod/build_packs.py', 'indexOf(scBoard) >= 0 && ["NH08", "NH08S", "NH10"]'),
    ('tools/ui-mod/build_packs.py', '"JP21": ["Channel1"'),
    ('tools/ui-mod/build_packs.py', 'scCanFourDeck:'),
    ('tools/ui-mod/build_packs.py', 'scBeatJumpHardware:'),
    ('tools/ui-mod/build_packs.py', 'scConsoleLineBoard:'),
    ('tools/ui-mod/build_packs.py', 'scMixFxAmountEnabled:'),
    ('tools/ui-mod/build_packs.py', 'visible: ["JC11", "JC11S", "JC16", "JP11", "JP11S", "JP20", "JP21"]'),
    ('tools/ui-mod/build_packs.py', 'scFineTempoSupported:'),
    ('tools/ui-mod/build_packs.py', 'scNoSkipKeys:'),
}


def board_list_errors(text_by_file, allowlist=BOARD_LIST_ALLOWLIST):
    errors = []
    found_allow = set()
    for filename, text in text_by_file.items():
        lines = text.splitlines()
        for no, line in enumerate(lines, 1):
            if not ('[' in line or '{' in line) or not any(board in line for board in ARMHF_ALL_IN_ONE):
                continue
            if (any(board in line for board in ('PRIME4G2', 'JP24')) and
                    any(board in line for board in ('SYSTEMONE', 'RMZ2'))):
                continue
            prev = lines[no - 2] if no >= 2 else ''
            if 'hardware reason:' in line.lower() or 'hardware reason:' in prev.lower():
                continue
            matches = [anchor for file, anchor in allowlist if file == filename and anchor in line]
            if matches:
                found_allow.update((filename, anchor) for anchor in matches)
                continue
            errors.append(f'{filename}:{no}: board list with 32-bit all-in-one lacks PRIME4G2/JP24 and SYSTEMONE/RMZ2')
    for entry in sorted(allowlist - found_allow):
        errors.append(f'{entry[0]}: stale board-list allowlist entry: {entry[1]}')
    return errors


class BoardListRatchetTests(unittest.TestCase):
    def files(self):
        return {
            'pkg/webui/index.html': (ROOT / 'pkg/webui/index.html').read_text(),
            'tools/ui-mod/build_packs.py': (ROOT / 'tools/ui-mod/build_packs.py').read_text(),
        }

    def test_current_lists_and_allowlist(self):
        self.assertEqual(board_list_errors(self.files()), [])

    def test_new_missing_list_fails_and_full_list_passes(self):
        files = self.files()
        baseline = board_list_errors(files)
        files['pkg/webui/index.html'] += '\nconst newBoardGate=["JC11","JP21"];\n'
        errors = board_list_errors(files)
        self.assertGreater(len(errors), len(baseline), errors)
        files['pkg/webui/index.html'] = files['pkg/webui/index.html'].replace(
            'const newBoardGate=["JC11","JP21"];',
            'const newBoardGate=["JC11","JP21","PRIME4G2","SYSTEMONE","JP24","RMZ2"];')
        self.assertEqual(board_list_errors(files), [])

    def test_allowlist_entry_must_still_exist(self):
        files = self.files()
        files['pkg/webui/index.html'] = files['pkg/webui/index.html'].replace('const revTailBoards=', 'const oldRevTailBoards=', 1)
        errors = board_list_errors(files)
        self.assertTrue(any('stale board-list allowlist entry' in e for e in errors), errors)


if __name__ == '__main__':
    unittest.main()
