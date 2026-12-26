"""Control Center tiles of Mods (#534): the page of the pack and the code in it, run as it ships.

What the page does with real files, a broken tile and several Mods is run on the real Engine by mod-tiles-sandbox.sh; what a Mod may
list is in pkg/mods/tiles_test.go and docs/mods/testdata/tile-parity.json."""
import importlib.util
import json
import legacy_names as legacy
from pathlib import Path
import re
import shutil
import subprocess
import unittest

REPO = Path(__file__).resolve().parents[2]
QRC = Path(legacy.LAB) / "5.4.0/qrc"
spec = importlib.util.spec_from_file_location("build_packs_tiles", REPO / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)
PAGE = "Skins/Embedded/Views/ControlCenter/Tabs/ControlCenterTab.qml"


def page():
    root = bp.ROOT
    try:
        bp.ROOT = "Skins/Embedded/"
        text = (QRC / PAGE).read_text(encoding="utf-8")
        for old, new in bp.edits(False)[PAGE]:
            text = bp.patch(text, old, new, PAGE)
    finally:
        bp.ROOT = root
    return text


def block(text, head):
    """The braces (with what is in them) that open at the end of head."""
    start = text.index(head) + len(head) - 1
    depth = 0
    for end in range(start, len(text)):
        depth += (text[end] == "{") - (text[end] == "}")
        if depth == 0:
            return text[start:end + 1]
    raise AssertionError(head)


def node(script, data=None):
    run = subprocess.run(["node", "-e", script], input=json.dumps(data), capture_output=True, text=True)
    if run.returncode:
        raise AssertionError(run.stderr[-1500:])
    return json.loads(run.stdout or "null")


@unittest.skipUnless(QRC.is_dir() and shutil.which("node"), "needs the stock 5.4.0 QML of the firmware lab and Node")
class ModTilesTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.page = page()
        head = '\n\t\tRepeater {\n\t\t\tobjectName: "ControlCenter_ModTiles"\n'
        cls.row = block(cls.page[cls.page.index(head):], "\n\t\tRepeater {")

    def test_the_tiles_of_mods_are_the_last_of_the_grid(self):
        grid = block(self.page, "    Flow {")
        self.assertEqual(self.page.count("ControlCenter_ModTiles"), 1)
        self.assertIn(self.row, grid)
        self.assertEqual(grid[grid.index(self.row) + len(self.row):].strip(), "}")

    def test_the_row_itself_is_not_counted_as_a_tile(self):
        # Flow.visibleChildren holds the Repeater too: shown, it made the grid of every deck smaller, Mods or not.
        own = self.row[:self.row.index("Rectangle {")]
        self.assertRegex(own, r"\n\t\t\tvisible: false\b")

    def test_no_mod_can_make_the_grid_leave_the_page(self):
        fit = block(self.page, "readonly property real scFit: {")
        got = node("""
const fit = (scUber, y, spacing, tileWidth, visibleChildren, parent) => """ + fit + """;
const out = [];
for (const [w, h, bar] of [[1280, 800, 80], [800, 1280, 120]]) for (const wide of [0, 8]) {
    const tiles = Array(19).fill({width: 256}).concat(Array(8).fill({width: wide ? 536 : 256}));
    const uber = {y: h - 80 - bar - 136}, f = fit(uber, 64, 24, 256, tiles, {width: w});
    const line = Math.floor(w / f / 280) * 280 - 24; // the Flow's own width: it starts a row when the next tile would pass it
    let rows = 1, x = 0;
    for (const t of tiles) { if (x > 0 && x + t.width > line) { rows++; x = 0 } x += t.width + 24 }
    out.push([f, 64 + (rows * 104 + (rows - 1) * 24) * f <= uber.y - 24 + 0.01]);
}
console.log(JSON.stringify(out));""")
        for f, fits in got:
            self.assertGreater(f, 0.5)
            self.assertTrue(fits)

    def run_page(self, steps):
        """Runs the page's own handlers and bindings for one place; steps are JavaScript statements on `p` (page) and `t` (place)."""
        def line(name, text):
            return re.search(r"\n\s*" + name + r": (.*)\n", text).group(1)
        return node("""
const log = [], Loader = {Null: 0, Ready: 1, Loading: 2, Error: 3}, Item = class {}, console_ = {warn: s => log.push(s)};
const p = {scDrag: 0, scOpen: false, visible: false}, modelData = {mod: 'm', file: 'T.qml', sum: 'ab'};
p.drag = v => { p.scDrag = v; with (p) { const console = console_; """ + line("onScDragChanged", self.page) + """ } };
const t = {broken: false}, scModTile = t, scControlPage = p;
t.leaveOut = function leaveOut(why) { const console = console_; with (t) """ + block(self.row, "function leaveOut(why) {") + """ };
t.active = () => """ + line("active", self.row) + """;
t.visible = () => { with (t) return """ + line("visible", self.row[self.row.index("Rectangle {"):]) + """ };
const scModFile = {status: Loader.Null, item: null};
t.status = (status, item) => {
    Object.assign(scModFile, {status, item: item || null});
    if (""" + line("running", self.row) + """) { """ + line("onTriggered", self.row) + """ }
};
t.source = () => """ + line("source", self.row) + """;
const out = [];
""" + steps + """
require('node:fs').writeSync(1, JSON.stringify([out, log]));""")

    def test_nothing_is_read_while_the_control_center_is_closed_or_slides(self):
        out, _ = self.run_page("""
const see = () => out.push(t.active());
see(); p.visible = true; p.drag(0.4); see(); p.drag(1); see(); p.drag(0.5); see(); p.visible = false; see();
p.visible = true; p.drag(0); see(); p.drag(0.5); see();""")
        #                      closed sliding open  closing other tab  shut  sliding open
        self.assertEqual(out, [False, False, True, True, False, False, False])

    def test_a_broken_tile_takes_no_place_and_is_not_tried_again(self):
        out, log = self.run_page("""
p.visible = true; p.drag(1); t.status(Loader.Loading); out.push(t.visible(), t.active());
t.status(Loader.Error); out.push(t.visible(), t.active());
p.drag(0); p.drag(1); out.push(t.visible(), t.active());""")
        self.assertEqual(out, [True, True, False, False, False, False])
        self.assertEqual(log, ["EngineX: Control Center tile T.qml of the Mod m left out: it cannot be loaded"])

    def test_a_tile_is_never_left_out_inside_the_loaders_own_signals(self):
        # `active` depends on `broken`: set while the Loader worked `active` out, Engine reported a binding loop (SC5000, 2026-12-23).
        loader = block(self.row, "Loader {")
        self.assertIn("!scModTile.broken", loader)
        self.assertNotRegex(loader, r"\bon[A-Z]")

    def test_something_that_is_no_item_is_left_out(self):
        out, log = self.run_page("t.status(Loader.Ready, new Item()); out.push(t.visible()); t.status(Loader.Ready, {}); out.push(t.visible());")
        self.assertEqual(out, [True, False])
        self.assertEqual(len(log), 1)

    def test_a_changed_file_has_another_address(self):
        out, _ = self.run_page("out.push(t.source()); modelData.sum = 'cd'; out.push(t.source());")
        self.assertEqual(out, ["file:///data/enginex/ui/mods-overlay/EngineXMods/m/T.qml?v=" + s for s in ("ab", "cd")])

    def test_the_place_has_its_size_before_the_file_is_read(self):
        place = block(self.row, "\n\t\t\tRectangle {")
        self.assertIn("width: modelData.wide ? 256 * 2 + 24 : 256\n", place)
        self.assertIn("clip: true\n", place)
        loader = block(place, "Loader {")
        self.assertIn("anchors.fill: parent\n", loader)
        self.assertIn("asynchronous: true\n", loader)

    def test_an_equal_list_keeps_the_tiles_and_none_clears_them(self):
        fn = "function scModTilesApply(tiles) " + block(bp.SERVICES_MAIN, "function scModTilesApply(tiles) {")
        self.assertIn("scModTilesApply(v.modTiles)", bp.SERVICES_MAIN)
        got = node("""
let scModTiles = [];
""" + fn + """
const a = () => [{mod: 'a', file: 'T.qml', sum: '1'}], out = [], first = scModTiles;
scModTilesApply(undefined); out.push(scModTiles === first);
scModTilesApply(a()); const shown = scModTiles; out.push(shown.length);
scModTilesApply(a()); out.push(scModTiles === shown);
scModTilesApply([{mod: 'a', file: 'T.qml', sum: '2'}]); out.push(scModTiles[0].sum);
scModTilesApply(undefined); out.push(scModTiles.length);
console.log(JSON.stringify(out));""")
        self.assertEqual(got, [True, 1, True, "2", 0])


if __name__ == "__main__":
    unittest.main()
