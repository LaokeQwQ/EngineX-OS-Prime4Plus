"""#548: Stems that a computer has made without Engine. Engine learns of them when the drive comes in the next time (real 5.4.0 software: a deck that loads
such a song has its Stems, the row says "no Stems" until then), so the row shows what the service knows."""
import importlib.util
import json
import re
import subprocess
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location("build_packs_issue548", Path(__file__).resolve().parents[2] / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)

UUID = "11111111-aaaa-bbbb-cccc-222222222222"
SLOT = 281474976710656


class ComputerMadeRowsTest(unittest.TestCase):
    def run_js(self, body):
        fns = []
        for name in ("scStemByComputer", "scStemSlot", "scStemSrcPoll"):
            m = re.search(r"\tfunction " + name + r"\([a-z, ]*\) \{[\s\S]*?\n\t\}", bp.SERVICES_MAIN)
            self.assertIsNotNone(m, name)
            fns.append(m.group(0) + f"\nroot.{name} = {name};")
        rows = "".join(new for _, new in bp.edits(False)[bp.ROOT + "Views/BrowseView/Components/TrackList.qml"])
        state = re.search(r"readonly property int stemState: (.*)\n", rows).group(1)
        r = subprocess.run(["node", "-e", r"""
const assert = require('node:assert/strict');
let asked = 0, xhr = null, scStemMade = null, scStemSrcVer = 0, scStemSrcEpoch = '', scStemSrcBusy = false; const scStemSlots = {};
const scReParse = uid => { asked++; const n = Number(uid), slot = Math.floor(n / """ + str(SLOT) + r"""); return slot === 8 ? {uuid: '""" + UUID + r"""', tid: n - slot * """ + str(SLOT) + r"""} : slot === 9 ? {uuid: 'another', tid: n - slot * """ + str(SLOT) + r"""} : null };
globalThis.XMLHttpRequest = class { open(m, url) { this.url = url } send() { xhr = this } };
const root = {set scStemMade(v) { scStemMade = v }, get scStemMade() { return scStemMade }, set scStemSrcVer(v) { scStemSrcVer = v }, set scStemSrcEpoch(v) { scStemSrcEpoch = v }, set scStemSrcBusy(v) { scStemSrcBusy = v }};
const state = (slot, track, stems, scStem, isStreamingTrack) => { const modelData = {trackId: slot * """ + str(SLOT) + r""" + track, stems}; scStem = scStem || ''; return eval(""" + json.dumps(state) + r""") };
const poll = v => { scStemSrcPoll(); xhr.readyState = 4; xhr.status = 200; xhr.responseText = JSON.stringify(v); xhr.onreadystatechange() };
""" + "\n".join(fns) + body], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr[-1800:])

    def test_the_row_shows_them_and_only_them(self):
        self.run_js(r"""
assert.equal(state(8, 7, 0), 0); assert.equal(asked, 0, 'nothing made by a computer: no row asks Engine anything');
poll({version: 1, ready: true, libraries: {}, computer: {'""" + UUID + r"""': {'7': true, '8': true}}});
assert.equal(state(8, 7, 0), 3); assert.equal(state(8, 7, undefined), 3);
assert.equal(state(8, 9, 0), 0, 'another song'); assert.equal(state(9, 7, 0), 0, 'the same number in another library'); assert.equal(state(3, 7, 0), 0, 'a library Engine does not name');
assert.equal(state(8, 7, 3), 3); assert.equal(state(8, 7, 1), 1, "Engine's queue comes first"); assert.equal(state(8, 7, 2), 2);
assert.equal(state(8, 7, 0, 'render'), 2); assert.equal(state(8, 7, 0, 'wait'), 1);
assert.equal(state(8, 7, 0, '', true), 0, 'a streamed row');
const n = asked; for (let i = 0; i < 100; i++) state(8, 1000 + i, 0); assert.equal(asked, n, 'one question for a library, not one for a row');
// Deleted, or the drive is gone: the next answer does not name them any more.
poll({version: 2, ready: true, libraries: {}, computer: {}}); assert.equal(scStemMade, null); assert.equal(state(8, 7, 0), 0);
for (const odd of [undefined, null, 'x', 7]) { scStemMade = {x: {}}; poll({version: 3, ready: true, libraries: {}, computer: odd}); assert.equal(scStemMade, null, String(odd)) }
""")


if __name__ == "__main__":
    unittest.main()
