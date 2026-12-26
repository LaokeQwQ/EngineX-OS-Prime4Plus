"""A row of the track list costs what stock's costs while the DJ scrolls: Engine fills the same few rows again at every step of the encoder,
so what our features add to a row is worked out when it can be seen, not when the row comes in."""
import importlib.util
import json
import re
import shutil
import subprocess
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("build_packs_row_cost", HERE.parent / "ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)
PARTS = bp.ROOT + "Views/BrowseView/Components/Components/"


def patched_text(name):
    return "\n".join(new for _, new in bp.edits(False)[PARTS + name])


def binding(text, name):
    """The expression of the last `property ... name: <expression>` line."""
    return re.findall(r"property [^\n:]*\b" + name + r": (.*)", text)[-1]


def node(script, data):
    r = subprocess.run(["node", "-e", script], input=json.dumps(data), capture_output=True, text=True)
    if r.returncode:
        raise AssertionError(r.stderr[-1500:])
    return json.loads(r.stdout)


@unittest.skipUnless(shutil.which("node"), "node is needed")
class SwipeMenusAreWorkedOutUnderTheFinger(unittest.TestCase):
    NAMES = ("scStem", "scStemsRow", "scStemLabel", "actionLabels", "actionCommitMessages", "actionColors")
    HARNESS = r"""
const {functions, lines, side, cases} = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), out = [];
for (const c of cases) {
    const asked = [];                                                    // what the row asked Engine and our main file for
    const watch = (o, name) => new Proxy(o, {get: (t, k) => { if (typeof k === 'string') asked.push(name + '.' + k); return t[k] }});
    const scLive = c.live, scDeck = 0, scStemBusy = false, scRowScope = 'deezer', CollectionCategoryOfflineLibrary = 'offline';
    const row = {pressed: c.live, isStreamingTrack: c.streamed, streamingProviderName: c.streamed ? 'TIDAL' : '', stemState: 0,
                 modelData: {trackId: 77, song: 'Song', stems: 0, uri: ''}};
    const trackList = {isStemsList: false, isStreamingCollection: c.streamed};
    const root = watch({scT: s => s, scUiLoaded: true, scScope: 'deezer', scTidalLoggedIn: false, scStemOfficial: () => true}, 'root');
    const Style = {systemBlue01Color: 'blue', systemRed01Color: 'red'};
    const Planck = {librarianController: {devicesController: {isCurrentDeviceNetworkDrive: false}, collectionController: watch({
        getTrackUrisFromUniversalIds: () => 'uri=streaming://TIDAL/Track/77'}, 'library')}};
    const stock = ['Deck 1', 'Prepare'].map(label => ({display: {label, commitMessage: label + '!', color: 'c-' + label}}));
    const leftActions = stock, rightActions = stock;
    out.push(eval(functions + `;(() => {
        const scLabel = s => s;
        const scStem = ${lines.scStem}, scStemsRow = ${lines.scStemsRow}, scStemLabel = ${lines.scStemLabel};
        const labels = ${lines.actionLabels}, messages = ${lines.actionCommitMessages}, colors = ${lines.actionColors};
        return {labels, messages, colors, asked};
    })()`));
}
console.log(JSON.stringify(out));
"""

    def play(self, side):
        text = patched_text(f"Swipe{side}Item.qml")
        functions = "".join(m.group(0) for n in ("scRowStreamUri", "scRealTidalRow", "scOfficialRow")
                            for m in [re.search(r"    function " + n + r"\([a-z]*\) \{[\s\S]*?\n    \}\n", text)] if m)
        return node(self.HARNESS, {"functions": functions, "side": side, "lines": {n: binding(text, n) for n in self.NAMES},
                                   "cases": [{"live": live, "streamed": streamed} for streamed in (False, True) for live in (False, True)]})

    def test_a_row_nobody_touches_asks_nobody_and_has_stocks_menu(self):
        for side in ("Left", "Right"):
            for streamed, idle in zip(("a file", "a streamed row"), self.play(side)[::2]):
                with self.subTest(side=side, row=streamed):
                    self.assertEqual(idle["asked"], [], "a row that only scrolls by must not ask the library or our main file")
                    self.assertEqual(idle["labels"], ["Deck 1", "Prepare"])
                    self.assertEqual(idle["messages"], ["Deck 1!", "Prepare!"])
                    self.assertEqual(idle["colors"], ["c-Deck 1", "c-Prepare"])

    def test_under_the_finger_the_menu_has_stems(self):
        for side in ("Left", "Right"):
            for streamed, live in zip(("a file", "a streamed row"), self.play(side)[1::2]):
                with self.subTest(side=side, row=streamed):
                    self.assertEqual(live["labels"], ["Deck 1", "Prepare", "Stems"])
                    self.assertEqual(live["messages"], ["Deck 1!", "Prepare!", "Stems"])
                    self.assertEqual(live["colors"], ["c-Deck 1", "c-Prepare", "blue"])

    # One menu with the file's own lines: when it is asked for, and what of it stands. Every change of the labels makes Engine build the
    # buttons of the menu anew. offer: what Engine has for the row at that moment.
    MENU = r"""
const {wanted, change, refresh, refilled, a} = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), menus = [], out = [];
const row = {pressed: false}, swipeAction = {visible: false, commitAnimating: false, refreshActions};
let offer = ['Deck 1', 'Prepare'], leftActions = [], rightActions = [], scLive = false, scWanted = false, scFilled = false;
const actionProvider = {[a]: () => offer}, scRowActions = l => l.concat('Stems');   // ours, as far as these tests go
const later = [], Qt = {callLater: f => { if (!later.includes(f)) later.push(f) }};    // what the event loop runs after the change
const menu = () => String(a === 'leftActions' ? leftActions : rightActions);
const fill = eval('(function () {' + refresh + '})'), anotherTrack = eval('(function () {' + refilled + '})');
function refreshActions() { if (!swipeAction.commitAnimating) { const was = menu(); fill(); if (menu() !== was) menus.push(menu()) } }
function now(name, f) { f(); const was = scWanted; scWanted = eval(wanted); if (was !== scWanted) eval(change); while (later.length) later.shift()(); out.push([name, menus.length]) }
"""

    def menu(self, side, steps):
        text, a = patched_text(f"Swipe{side}Item.qml"), side.lower() + "Actions"
        pairs = dict(bp.edits(False)[PARTS + f"Swipe{side}Item.qml"])
        stock = "        function onModelDataChanged() {\n            swipeAction.refreshActions()\n        }\n"
        refilled = pairs.get(stock, stock).split("{\n", 1)[1].rsplit("}", 1)[0]
        return node(self.MENU + steps + "\nconsole.log(JSON.stringify({menus, out, menu: menu()}));",
                    {"wanted": binding(text, "scWanted"), "change": re.search(r"onScWantedChanged: (.*)", text).group(1),
                     "refresh": pairs[f"            {a} = actionProvider.{a}(row)\n"], "refilled": refilled, "a": a})

    def test_the_press_brings_our_actions_and_they_stay_until_the_row_is_filled_again(self):
        for side in ("Left", "Right"):
            with self.subTest(side=side):
                got = self.menu(side, r"""
now('filled', anotherTrack); now('scrolled', () => { for (let i = 0; i < 50; i++) anotherTrack() });
now('LOAD button', () => { swipeAction.commitAnimating = true }); now('its message ends', () => { swipeAction.commitAnimating = false; refreshActions() });
now('press', () => { row.pressed = true }); now('swipe', () => { row.pressed = false; swipeAction.visible = true }); now('shut', () => { swipeAction.visible = false });
now('press again', () => { row.pressed = true }); now('lift', () => { row.pressed = false }); now('another track', anotherTrack); now('and another', anotherTrack);
""")
                self.assertEqual(got["menus"], ["Deck 1,Prepare", "Deck 1,Prepare,Stems", "Deck 1,Prepare"])
                self.assertEqual(got["out"], [["filled", 1], ["scrolled", 1], ["LOAD button", 1], ["its message ends", 1], ["press", 2], ["swipe", 2], ["shut", 2],
                                              ["press again", 2], ["lift", 2], ["another track", 3], ["and another", 3]])

    def test_a_streamed_row_that_scrolls_by_keeps_its_menu_and_the_press_has_the_right_one(self):
        """A streamed row's data comes in two steps, and stock's list of actions with it ("Download" joins with the second)."""
        for side in ("Left", "Right"):
            with self.subTest(side=side):
                got = self.menu(side, r"""
offer = []; now('nothing to offer yet', anotherTrack);
now('scrolled', () => { for (let i = 0; i < 30; i++) { offer = ['Deck 1']; anotherTrack(); offer = ['Deck 1', 'Download']; anotherTrack() } });
now('press', () => { row.pressed = true });
""")
                self.assertEqual(got["out"], [["nothing to offer yet", 0], ["scrolled", 1], ["press", 2]])
                self.assertEqual(got["menu"], "Deck 1,Download,Stems")

    def test_the_load_button_makes_no_menu(self):
        """Its message shows the menu's place without a finger on the row, from inside Engine's own state change: nothing is asked for in there, and
        a moment later the message runs. Before, both menus were made anew at every load, with a binding loop and refused state changes in the log."""
        for side in ("Left", "Right"):
            with self.subTest(side=side):
                got = self.menu(side, r"""
now('filled', anotherTrack);
now('LOAD button', () => { Object.defineProperty(swipeAction, 'visible', {value: true, writable: true}); const inside = menus.length;
    scWanted = eval(wanted); eval(change); if (menus.length !== inside) out.push(['made inside the change', menus.length]); swipeAction.commitAnimating = true });
now('its message ends', () => { swipeAction.visible = false; scWanted = eval(wanted); swipeAction.commitAnimating = false; refreshActions() });
now('press', () => { row.pressed = true }); now('lift', () => { row.pressed = false; scWanted = eval(wanted) }); now('another track', anotherTrack);
// A swipe whose press went to a button of the row: the menu is the right one before the next picture.
now('swipe', () => { swipeAction.visible = true });
""")
                self.assertEqual(got["out"], [["filled", 1], ["LOAD button", 1], ["its message ends", 1], ["press", 2], ["lift", 2], ["another track", 3], ["swipe", 4]])
                self.assertEqual(got["menu"], "Deck 1,Prepare,Stems")

    def test_when_engine_changes_its_actions_no_row_keeps_the_old_ones(self):
        """Engine may end the old actions with that signal: a row must not hold them, touched or not."""
        for side in ("Left", "Right"):
            with self.subTest(side=side):
                got = self.menu(side, r"""
anotherTrack(); anotherTrack(); offer = ['Deck 2', 'Prepare']; now('Engine says so', refreshActions);
""")
                self.assertEqual(got["menu"], "Deck 2,Prepare")
                self.assertNotIn("return", dict(bp.edits(False)[PARTS + f"Swipe{side}Item.qml"])[f"            {side.lower()}Actions = actionProvider.{side.lower()}Actions(row)\n"])


if __name__ == "__main__":
    unittest.main()
