"""#583: where a preview is heard on the four players. Stock takes its first free deck, counted from deck 1; in the 4-deck layout that can be the
silent copy of the other player's deck. These tests run the pack's own functions (in Node) against a small model of Engine's rule, as it was
measured in the real 5.4.0 Engine, for every role, layer, playing deck and fader. The sound itself: connect-mixer-sandbox.py, case `check`."""
import json
import re
import shutil
import subprocess
import unittest

from test_ui_mod import BUILD_PACKS

FUNCTIONS = ("scLayerPath", "scHandFaders", "scStartPreview")
MODEL = r"""
const assert = require('node:assert/strict');
const PreviewController = { DeckProtected: 1, OnAir: 2 };
const SAFETY = "/Client/Librarian/Preview/Safety/Deck", MIXER = "/Client/EngineConnect/MixerUuid";
let state, scFourDeckRole, scFaders, scFaderA, scFaderB, scIsPlayerBoard;
function scTr(path) { return state[path] || null }
const value = p => (state[p] || { value: 0 }).value;
const flagged = d => state["/Engine/Deck" + d + "/PlayState"].state ? 1 : state[MIXER].string && value("/Engine/Deck" + d + "/ExternalMixerVolume") >= 0.1 ? 2 : 0;
const controller = {
    isPlaying: false, currentPath: "", said: [],
    rejected(r) { this.said.push(r) },
    togglePreview() {
        if (this.isPlaying) { this.isPlaying = false; this.currentPath = ""; return }
        const no = flagged(state[SAFETY].unnormalized);
        if (no) return this.rejected(no);
        this.isPlaying = true; this.currentPath = "/a.wav";
    },
};
@FUNCTIONS@
const start = () => typeof scStartPreview === "function" ? scStartPreview(controller) : controller.togglePreview();
// the mixer moves a fader: it names the output by the layer, 1 or 2
function mixerSends(layer, v) { state["/Engine/Deck" + layer + "/ExternalMixerVolume"].value = v; settle() }
function settle() {
    if (typeof scHandFaders !== "function") return;
    for (let i = 0; i < 3; i++) { scFaderA = value("/Engine/Deck1/ExternalMixerVolume"); scFaderB = value("/Engine/Deck2/ExternalMixerVolume"); scHandFaders() }
}
// Engine's own choice for the property, as it stands when nobody writes it
const engines = decks => { for (let d = 1; d <= decks; d++) if (!flagged(d)) return d; return 1 };
function unit(role, layer, playing, mixer, faders) {
    scFourDeckRole = role; scFaders = [0, 0]; scIsPlayerBoard = true;
    const decks = role ? 4 : 2;
    state = { [MIXER]: { string: mixer ? "{m}" : "" }, [SAFETY]: { unnormalized: 0 } };
    for (let d = 1; d <= decks; d++) state["/Engine/Deck" + d + "/PlayState"] = { state: playing.includes(d) };
    for (let d = 1; d <= decks; d++) state["/Engine/Deck" + d + "/ExternalMixerVolume"] = { value: 0 };
    for (const p of role ? ["DeckLeft", "DeckRight"] : ["Deck"]) state["/GUI/Decks/" + p + "/Layer"] = { index: layer };
    faders.forEach((v, i) => mixerSends(i + 1, v));
    state[SAFETY].unnormalized = engines(decks);
    controller.isPlaying = false; controller.currentPath = ""; controller.said = [];
}
const cases = [];
for (const role of ROLES)
    for (const layer of role.length === 1 ? [0] : [0, 1])
        for (let p = 0; p < (role ? 16 : 4); p++)
            for (const f of [null, [0, 0], [1, 0], [0, 1], [1, 1], [0.05, 0.1]])
                cases.push([role, layer, [1, 2, 3, 4].filter(d => p >> (d - 1) & 1), f]);
"""


@unittest.skipUnless(shutil.which("node"), "Node is required to run the QML functions")
class PreviewDeckTest(unittest.TestCase):
    def run_js(self, roles, body):
        text = BUILD_PACKS.read_text(encoding="utf-8")
        found = [re.search(r"^\tfunction %s\(.*?(?: \}$|^\t\}$)" % n, text, re.M | re.S) for n in FUNCTIONS]
        code = MODEL.replace("@FUNCTIONS@", "\n".join(m.group(0) for m in found if m)).replace("ROLES", json.dumps(roles)) + body
        r = subprocess.run(["node", "-e", code], capture_output=True, text=True, timeout=60)
        self.assertEqual(r.returncode, 0, r.stderr[-1500:])
        return r.stdout.strip()

    def test_every_role_layer_deck_and_fader(self):
        """Heard on a deck this player plays itself, the layer in use first; not on one that plays or is open on the mixer; else refused with Engine's reason."""
        out = self.run_js(["", "13", "24", "12", "34", "1", "2", "3", "4"], r"""
let n = 0;
for (const [role, layer, playing, faders] of cases) {
    unit(role, layer, playing, !!faders, faders || []);
    const own = (role || "12").split("").map(Number), first = own.length > 1 ? layer : 0; // "": the stock layout
    const free = i => !playing.includes(own[i]) && !(faders && faders[i] >= 0.1);
    const i = (own.length > 1 ? [first, 1 - first] : [0]).find(free), where = [role, layer, playing, faders].join(" / ");
    start();
    if (i === undefined) {
        assert.equal(controller.isPlaying, false, where);
        assert.equal(controller.said.length, 1, where);
        assert.ok(!role && own.some(d => playing.includes(d)) || controller.said[0] === (playing.includes(own[first]) ? 1 : 2), where);
    } else {
        assert.equal(controller.isPlaying, true, where);
        assert.equal(state[SAFETY].unnormalized, own[i], where);
        assert.deepEqual(controller.said, [], where);
        n++;
    }
}
console.log(n);""")
        self.assertGreater(int(out), 500)

    def test_a_fader_that_moves_on_is_never_missed(self):
        """Role 24: deck 2 is where the mixer writes Layer B's fader, and where Engine looks for Layer A's."""
        self.run_js(["24"], r"""
unit("24", 0, [], true, []);
const up = d => value("/Engine/Deck" + d + "/ExternalMixerVolume") >= 0.1;
for (const [layer, v] of [[2, 1], [1, 1], [2, 0], [1, 0], [2, 0], [1, 1], [2, 1], [2, 1], [1, 0], [2, 0.5], [2, 0], [1, 1], [1, 0], [2, 1]]) {
    mixerSends(layer, v); faders[layer - 1] = v;
    assert.deepEqual([up(2), up(4)], faders.map(x => x >= 0.1), JSON.stringify([layer, v, faders]));
}""".replace("const up", "const faders = [0, 0];\nconst up"))

    def test_stock_layout_without_layer_b(self):
        """Layer B off: Engine counts one deck. While Layer A plays it is refused, not sent to the output nobody uses."""
        self.run_js([""], r"""
unit("", 0, [1], false, []); state[SAFETY].unnormalized = 1; start();
assert.equal(controller.isPlaying, false); assert.deepEqual(controller.said, [1]); assert.equal(state[SAFETY].unnormalized, 1);""")

    def test_a_tap_that_ends_a_preview_moves_nothing(self):
        self.run_js(["24"], r"""
unit("24", 0, [], false, []); start();
state["/GUI/Decks/DeckRight/Layer"].index = 1; start();
assert.equal(controller.isPlaying, false); assert.equal(state[SAFETY].unnormalized, 2);""")

    def test_units_with_a_mixer_keep_stock(self):
        self.run_js([""], r"""
unit("", 1, [], false, []); scIsPlayerBoard = false; start();
assert.equal(controller.isPlaying, true); assert.equal(state[SAFETY].unnormalized, 1);""")


@unittest.skipUnless(shutil.which("node"), "Node is required to run the QML functions")
class SamplerOutputTest(unittest.TestCase):
    """`Sampler Output`: stock means deck 1 with "Layer A" and deck 2 with "Layer B". By sound: player 2 was heard on no channel with Layer A."""

    def list_for(self, role, quitting=False, left=("0", "1"), player=True):
        text = BUILD_PACKS.read_text(encoding="utf-8")
        decks = re.search(r"^\treadonly property string scSamplerDecks: (.*)$", text, re.M)
        function = re.search(r"^\tfunction scSamplerOutput\(.*?^\t\}$", text, re.M | re.S)
        r = subprocess.run(["node", "-e", """
const [role, quitting, left, player] = %s, scFourDeckRole = role, scIsPlayerBoard = player, root = { isQuitting: quitting };
const output = { valueString: n => left[n], setValueString(n, v) { left[n] = v } };
const scTr = () => output, scSamplerDecks = %s;
%s
if (typeof scSamplerOutput === "function") scSamplerOutput();
console.log(JSON.stringify(left));""" % (json.dumps([role, quitting, list(left), player]), decks.group(1) if decks else '"12"', function.group(0) if function else "")],
                           capture_output=True, text=True, timeout=30)
        self.assertEqual(r.returncode, 0, r.stderr[-800:])
        return "".join(str(int(v) + 1) for v in json.loads(r.stdout))

    def test_the_decks_of_this_player(self):
        for role, decks in (("13", "13"), ("24", "24"), ("12", "12"), ("34", "34"), ("2", "22"), ("3", "33"), ("", "12")):
            self.assertEqual(self.list_for(role), decks, role)

    def test_engine_never_writes_our_list_down(self):
        self.assertEqual(self.list_for("24", quitting=True, left=("1", "3")), "12")
        self.assertEqual(self.list_for("", left=("1", "3")), "12", "a list left by a power cut")

    def test_units_with_a_mixer_keep_their_own(self):
        self.assertEqual(self.list_for("", left=("4", "2"), player=False), "53")


if __name__ == "__main__":
    unittest.main()
