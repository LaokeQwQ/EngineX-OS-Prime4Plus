#!/usr/bin/env python3
"""Playlist Bank (A / B / C): a button with a source on it does not stay on the Prepare list (Engine forum 72007).

In the real 5.4.0 Engine (SC LIVE 4 sandbox): B = a drive, C = the Prepare list of that drive; C, then B, and the screen still
showed the Prepare list, because the recall of a source only picks the source. This runs the pack's own handler in node.
"""

from __future__ import annotations

import json
import shutil
import subprocess
import unittest

from test_dual_column import pack_module

HEAD = "\tfunction scSourceBankRecalled("

# view before, sources as (bank, chosen), what the sidebar offers, the bank pressed -> view after
DRIVE = ["Craylist", "Preparelist", "Search", "Files", "History"]
SERVICE = ["StreamingPlaylists", "Preparelist", "StreamingSearch"]
CASES = [
    ("the drive's button leaves its Prepare list", "Preparelist", [(0, False), (2, True)], DRIVE, 2, "Craylist"),
    ("the Prepare list's own button shows it", "Preparelist", [(0, False), (2, True)], DRIVE, 3, "Preparelist"),
    ("another drive: stock changes the view itself", "Preparelist", [(2, False), (0, True)], DRIVE, 2, "Preparelist"),
    ("History stays", "History", [(2, True)], DRIVE, 2, "History"),
    ("the playlists stay", "Craylist", [(2, True)], DRIVE, 2, "Craylist"),
    ("a service's button goes to its playlists", "Preparelist", [(1, True)], SERVICE, 1, "StreamingPlaylists"),
    ("nothing assigned", "Preparelist", [(0, True)], DRIVE, 1, "Preparelist"),
    ("no sources yet", "Preparelist", [], DRIVE, 1, "Preparelist"),
]

HARNESS = r"""
const [body, cases] = JSON.parse(process.argv[1])
for (const n of ["Craylist", "Preparelist", "StreamingPlaylists"]) globalThis["CollectionName" + n] = n
const make = new Function("scBankSources", "Planck", body + "\nreturn scSourceBankRecalled")
console.log(JSON.stringify(cases.map(([, view, rows, entries, bank]) => {
    let writes = 0, now = view
    const t = {get string() { return now }, set string(v) { now = v; writes++ }}
    const props = {"/Client/Librarian/Collections": {translator: t}, "/Client/Librarian/SidebarCollections": {translator: {entries}}}
    make({count: rows.length, objectAt: i => ({bank: rows[i][0], chosen: rows[i][1]})}, {getProperty: p => props[p]})(bank)
    return [now, writes]
})))
"""


class SourceBankRecallTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.bp = pack_module("5.4.0")
        cls.bp.ROOT = "Skins/Embedded/"
        cls.main = "".join(new for _, new in cls.bp.edits(False)["Skins/Embedded/EmbeddedMain.qml"])

    def handler(self) -> str:
        self.assertEqual(self.main.count(HEAD), 1, "the pack leaves the view to stock, which stays on the Prepare list")
        at = self.main.index(HEAD)
        return self.main[at:self.main.index("\n\t}\n", at) + 3]

    @unittest.skipUnless(shutil.which("node"), "node runs the pack's QML JavaScript")
    def test_a_source_button_leaves_the_prepare_list_and_nothing_else(self):
        r = subprocess.run(["node", "-e", HARNESS, json.dumps([self.handler(), CASES])], capture_output=True, text=True, timeout=30)
        self.assertEqual(r.returncode, 0, r.stderr)
        for case, (view, writes) in zip(CASES, json.loads(r.stdout)):
            with self.subTest(case[0]):
                self.assertEqual(view, case[5])
                self.assertEqual(writes, 0 if case[1] == case[5] else 1)

    def test_it_listens_to_the_three_recall_buttons_only(self):
        self.handler()
        part = self.main[self.main.index("id: scBankSources"):self.main.index(HEAD)]
        self.assertIn('model: ["A", "B", "C"]', part)
        self.assertIn('Planck.getProperty("/Client/Librarian/PlaylistBank/Recall" + modelData)', part)
        self.assertNotIn(".state = ", part)  # stock's own handler resets the button


if __name__ == "__main__":
    unittest.main()
