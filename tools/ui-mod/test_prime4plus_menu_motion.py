"""PRIME 4+: retain the native Control Center gesture and shorten partial slides."""

import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import prime4plus_menu as menu  # noqa: E402


# Just the transition boundary from the supported skin. Interactive, scroll
# ownership and the view's drag progress must remain outside our changes.
DRAWER = """Drawer {
    id: drawer
    interactive: !root.messageBoxOpen && !keepFlickableInteractive
    edge: Qt.TopEdge
    Binding { target: cc; property: "dragPosition"; value: drawer.position }
    enter: Transition {
        NumberAnimation {
            property: "position"
            duration: 200
            easing.type: Easing.OutQuad
        }
    }

    exit: Transition {
        NumberAnimation {
            property: "position"
            duration: 200
            easing.type: Easing.OutQuad
        }
    }
    onOpenedChanged: synchronize()
}"""


class ControlCenterMotion(unittest.TestCase):
    def test_no_new_gesture_handler_or_visual_layers(self):
        qml = menu._settle_drawer(DRAWER)
        self.assertEqual(qml.count('property: "position"'), 2)
        self.assertEqual(qml.count("NumberAnimation {"), 2)
        self.assertIn(DRAWER.split("    enter:")[0], qml)
        self.assertTrue(qml.endswith(DRAWER[DRAWER.index("    onOpenedChanged:"):]))
        self.assertNotRegex(qml, r"Behavior|Timer|opacity|\blayer\b|grabToImage|onPositionChanged|\b(?:from|to|target): drawer")
        base = {"Views/ControlCenter/ControlCenter.qml": DRAWER}
        self.assertEqual(menu.organize(base, "", None, None), set())
        self.assertEqual(base["Views/ControlCenter/ControlCenter.qml"], DRAWER)

    def test_changed_skin_never_receives_a_partial_edit(self):
        for token in ("id: drawer", "Qt.TopEdge", "enter:", "exit:", "duration: 200", "Easing.OutQuad"):
            with self.subTest(token=token), self.assertRaises(ValueError):
                menu._settle_drawer(DRAWER.replace(token, "changed", 1))
        with self.assertRaises(ValueError):
            menu._settle_drawer(menu._settle_drawer(DRAWER))

    @unittest.skipUnless(shutil.which("node"), "requires Node")
    def test_full_swipe_near_edge_and_mid_slide_reversal(self):
        qml = menu._settle_drawer(DRAWER)
        enabled = re.search(r"property bool scSoftSettle: (.+)", qml).group(1)
        effects = re.findall(r"duration: (.+)\s+easing.type: (.+)", qml)
        self.assertEqual(len(effects), 2)
        cases = ",\n".join(f"() => [({d}), ({e})]" for d, e in effects)
        # Evaluate the shipped expressions at each possible release point,
        # including re-opening while the exit is still underway.
        js = """
const assert = require('node:assert/strict');
const Easing = {OutQuad: 0, InOutSine: 1, OutSine: 2};
function slide(board, profile, position, closing) {
    const root = {scBoard: board, scPerformanceMode: profile};
    const drawer = {position, scSoftSettle: %s};
    return [%s][+closing]();
}
for (const [board, profile] of [['JC11S','minimal'],['JC11S','club'],['JC11S','ultra'],['JC11','standard']]) {
    for (const p of [0, 0.15, 0.5, 0.92, 1])
        for (const c of [false,true]) assert.deepEqual(slide(board, profile, p, c), [200, Easing.OutQuad]);
}
const press = (p, c) => slide('JC11S', 'standard', p, c);
assert.deepEqual(press(0,false), [200, Easing.InOutSine]);
assert.deepEqual(press(1,true), [176, Easing.InOutSine]);
for (let i = 1; i < 100; i++) {
    const p = i/100;
    const [opening, oe] = press(p,false), [closing, ce] = press(p,true);
    assert(64 <= opening && opening <= press(p - 0.01,false)[0]);
    assert(56 <= closing && closing <= press(p + 0.01,true)[0]);
    assert.equal(oe, Easing.OutSine);
    assert.equal(ce, Easing.OutSine);
}
assert(press(0.9,false)[0] < 85);
assert(press(0.1,true)[0] < 75);
""" % (enabled, cases)
        run = subprocess.run(["node", "-"], input=js, capture_output=True, text=True, timeout=15)
        self.assertEqual(run.returncode, 0, run.stderr[-1500:])


if __name__ == "__main__":
    unittest.main()
