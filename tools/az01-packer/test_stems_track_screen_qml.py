"""Delete Stems on the screen that opens when a track in the list is held (#545).

It stood only in the Stems list, behind a swipe to the left that nobody found. The button is there for a track whose Stems are on a drive of this
player and for no other; what it does is the swipe's own way (scReRoute): ask, check the decks, remove the Stems of this one track.
"""
import json
import re
import shutil
import subprocess
import unittest
from pathlib import Path

from test_stems_reanalyze_qml import FUNCS, PRELUDE, REPO, bp, legacy, present_functions  # noqa: E402  (puts tools/ui-mod on sys.path)

REL = "Skins/Embedded/Items/TrackInfo.qml"


def edits():
    return bp.edits(False)[REL]


def block(marker):
    found = [new for _, new in edits() if marker in new]
    assert found, f"{marker} is not in the pack"
    return found[0]


def function(name):
    src = block(f"function {name}(")
    start = src.index(f"function {name}(")
    depth = 0
    for i in range(src.index("{", start), len(src)):
        depth += {"{": 1, "}": -1}.get(src[i], 0)
        if depth == 0:
            return src[start:i + 1]
    raise AssertionError(name)


def tap():
    src = block('objectName: "TrackInfo_DeleteStems"')
    body = re.search(r"onClicked: \{\n(.*?)\n {28}\}", src, re.S)
    assert body, "the button has no tap"
    return body.group(1)


# The official list model: data(index, role). A role nobody asked for in these tests answers undefined, as Engine does.
MODEL = r"""
const AbstractCollectionModel = {Stems: 1, TrackId: 2, ProviderName: 3, IsStreamingTrack: 4};
let showTrackInfoFromList = true, showTrackInfoFromDeck = false;
Planck.librarianController.devicesController = {isCurrentDeviceNetworkDrive: false};
const rows = [
  {1: 3, 2: 42, 3: '', 4: false},
  {1: 0, 2: 43, 3: '', 4: false},
  {1: 1, 2: 44, 3: '', 4: false},
  {1: 2, 2: 45, 3: '', 4: false},
  {1: 3, 2: 46, 3: 'TIDAL', 4: true},
  {1: 3, 2: 47, 3: '', 4: true},
  {1: 3, 2: 0, 3: '', 4: false},
  {},
];
let collectionModel = {data: (index, role) => rows[index.row][role]};
const at = r => scStemsTrackAt({row: r});
"""


@unittest.skipUnless(shutil.which("node"), "Node is required")
class DeleteStemsOnTrackScreenTest(unittest.TestCase):
    def js(self, body):
        script = PRELUDE + MODEL + function("scStemsTrackAt") + "\n" + present_functions(FUNCS) + "\n" + body
        res = subprocess.run(["node", "-"], input=script, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_only_a_track_with_finished_stems_on_a_drive_has_the_button(self):
        self.js(r"""
assert.equal(at(0), 42);
for (const r of [1, 2, 3]) assert.equal(at(r), null, 'no Stems, waiting or being made: row ' + r);
for (const r of [4, 5]) assert.equal(at(r), null, 'streamed: row ' + r);
for (const r of [6, 7]) assert.equal(at(r), null, 'no track of a library: row ' + r);
for (const none of [null, undefined]) assert.equal(scStemsTrackAt(none), null);
""")

    def test_a_deck_s_own_info_a_network_drive_and_a_list_without_a_model_have_none(self):
        self.js(r"""
showTrackInfoFromList = false; assert.equal(at(0), null);
showTrackInfoFromList = true; showTrackInfoFromDeck = true; assert.equal(at(0), null);
showTrackInfoFromDeck = false; assert.equal(at(0), 42);
Planck.librarianController.devicesController.isCurrentDeviceNetworkDrive = true; assert.equal(at(0), null);
Planck.librarianController.devicesController.isCurrentDeviceNetworkDrive = false; assert.equal(at(0), 42);
collectionModel = null; assert.equal(at(0), null);
""")

    def test_the_tap_asks_first_and_then_removes_the_stems_of_this_one_track(self):
        self.js("root.scReRoute = (row, base, render) => scReRoute(row, base, render);\n"
                "const trackInfo = {get scStemsTrack() { return at(0); }};\n"
                "const press = () => {\n" + tap() + "\n};\n" + r"""
press();
assert.deepEqual(log, [], 'something was removed before the question was answered');
const ask = prompts[prompts.length - 1];
assert.equal(ask.msg.title, 'Delete Stems?');
ask.cb(Prompt.RejectRole);
assert.deepEqual(log, []);
press();
prompts[prompts.length - 1].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']], 'and nothing is analyzed again');
""")

    def test_the_button_goes_when_the_list_says_that_the_stems_are_gone(self):
        src = block("property var scStemsTrack: null")
        changed = re.search(r"function onDataChanged\(\) \{ (.*?) \}\n", src).group(1)
        opened = re.search(r"onCurrentModelIndexChanged: (.*?)\n", src).group(1)
        self.assertIn("target: trackInfo.visible ? trackInfo.collectionModel : null", src)  # nothing to do for a screen that is closed
        self.js("const currentModelIndex = {row: 0}, trackInfo = {scStemsTrackAt, currentModelIndex, scStemsTrack: null};\nlet scStemsTrack = null;\n"
                + opened + "\nassert.equal(scStemsTrack, 42);\nrows[0][1] = 0;\n" + changed + "\nassert.equal(trackInfo.scStemsTrack, null);\n")

    def test_a_track_on_a_deck_is_refused_with_a_reason(self):
        self.js("root.scReRoute = (row, base, render) => scReRoute(row, base, render);\n"
                "const trackInfo = {scStemsTrack: 42};\n"
                "decks[2] = {loaded: true, loading: false, uri: rowUri, id: '42'};\n"
                "const press = () => {\n" + tap() + "\n};\n" + r"""
press();
assert.deepEqual(log, []);
assert.deepEqual(notices(), ['This track is loaded on a deck. Eject it from every deck before deleting its Stems.']);
""")

    def test_the_words_are_there_in_every_language(self):
        lines = (REPO / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines()
        row = next(line.split("\t") for line in lines if line.startswith("Delete Stems\t"))
        self.assertTrue(all(cell.strip() for cell in row), row)


class DeleteStemsOnTrackScreenPlaceTest(unittest.TestCase):
    def test_it_stands_beside_the_rating_of_the_official_screen(self):
        bases = [p for p in (Path(legacy.LAB) / b / "qrc" / REL for b in ("5.4.0", "5.3.0")) if p.is_file()]
        if not bases:
            self.skipTest("UI bases are not available")
        for base in bases:
            with self.subTest(base=str(base.relative_to(legacy.LAB))):
                patched = base.read_text(encoding="utf-8")
                for old, new in edits():
                    patched = bp.patch(patched, old, new, REL)
                bottom = patched.index("id: bottomContent")
                button = patched.index('objectName: "TrackInfo_DeleteStems"')
                self.assertLess(bottom, button)
                self.assertLess(button, patched.index("id: ratingBorder"))
                # It never covers the stars: the width it may take ends before the rating's own rectangle.
                self.assertIn("parent.width - ratingBorder.width - 40", patched[button:button + 700])

    def test_the_roles_exist_in_every_official_program(self):
        programs = [p for p in Path(legacy.LAB).glob("5.4.0/engine-5.4.0-*") if p.is_file()]
        if not programs:
            self.skipTest("the official programs are not available")
        roles = sorted(set(re.findall(r"role\.(\w+)", function("scStemsTrackAt"))))
        self.assertEqual(roles, ["IsStreamingTrack", "ProviderName", "Stems", "TrackId"])
        for program in programs:
            data = program.read_bytes()
            # The names of AbstractCollectionModel::Roles stand one after another in the program.
            at = data.index(b"\0Composer\0Remixer\0AlbumArt\0TrackId\0")
            names = data[at:at + 1200].split(b"\0")
            with self.subTest(program=program.name):
                self.assertEqual([r for r in roles if r.encode() not in names], [], json.dumps([n.decode("latin1") for n in names[:60]]))


if __name__ == "__main__":
    unittest.main()
