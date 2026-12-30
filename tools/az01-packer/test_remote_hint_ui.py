"""Behavioral checks for the Remote Load transition hints, using the shipped QML functions."""
import importlib.util
import json
from pathlib import Path
import re
import shutil
import subprocess
import unittest

SOURCE = Path(__file__).parents[1] / "ui-mod" / "build_packs.py"
spec = importlib.util.spec_from_file_location("remote_hint_packs", SOURCE)
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)

NAMES = ("scRemoteName", "scHintAudible", "scHintStep", "scHintFor", "scHintSet", "scHintDismiss", "scHintAttach",
         "scHintApply", "scHintSame", "scHintTick", "scHintRevs", "scRemoteReset", "scHintSizeOf", "scHintFont",
         "scHintCan")


def function(source, name):
    match = re.search(r"\n([ \t]*)function " + name + r"\(", source)
    if match is None:
        raise AssertionError("missing QML function " + name)
    start = match.start() + 1
    line_end = source.index("\n", start)
    if source[start:line_end].rstrip().endswith("}"):
        return source[start:line_end]
    end = source.index("\n" + match[1] + "}", start) + len(match[1]) + 2
    return source[start:end]


SETUP = r"""
const assert = require('assert');
globalThis.root = globalThis;
Object.assign(globalThis, {
    scHints: {}, scHintAt: 0, scHintSeconds: 15, scHintSize: 1, scTransitionHints: true, scHasMixer: true,
    scHintShowable: {1: 1, 2: 1, 3: 1, 4: 1}, // one horizontal deck waveform per deck
    scRemoteActive: null, scRemoteUpdates: [], scRemoteSent: [],
    held: {1: 'file:///m/a.mp3', 2: ''}, tracks: {1: {title: 'A', artist: 'B', loaded: true}},
    play: {1: true}, level: {1: 0.5}, line: {}, loading: {},
    scRemoteHeld(d) { return held[d] || ''; },
    scShadowProperties(d) {
        const t = tracks[d] || {};
        return {play: {state: !!play[d]}, loaded: {state: !!t.loaded}, title: {string: t.title || ''}, artist: {string: t.artist || ''}};
    },
    scTr(path) {
        let m = /Channel(\d)\/Crossfader\/PostCrossfadeLevel$/.exec(path);
        if (m) return level[m[1]] === undefined ? null : {value: level[m[1]]};
        m = /Channel(\d)\/Line$/.exec(path);
        if (m) return {state: !!line[m[1]]};
        m = /Deck(\d)\/Track\/SongLoading$/.exec(path);
        if (m) return {state: !!loading[m[1]]};
        return null;
    },
});
"""


@unittest.skipUnless(shutil.which("node"), "node required")
class RemoteHintJsTest(unittest.TestCase):
    def js(self, body):
        functions = "\n".join(function(bp.SERVICES_MAIN, n) for n in NAMES)
        res = subprocess.run(["node", "-e", SETUP + functions + "\n" + body], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)

    def test_audible_rule(self):
        self.js(r"""
assert.equal(scHintAudible(true, 0.5, false, true), true);
assert.equal(scHintAudible(true, 0.01, false, true), false);
assert.equal(scHintAudible(true, 0.5, true, true), false);
assert.equal(scHintAudible(false, 1, false, true), false);
assert.equal(scHintAudible(true, 0, false, false), true);
""")

    def test_step_counts_in_one_go(self):
        self.js(r"""
let h = {audibleMs: 0, hidden: false};
for (let i = 0; i < 29; i++) h = scHintStep(h, true, 500, 15);
assert.equal(h.hidden, false);
h = scHintStep(h, false, 500, 15);
assert.equal(h.audibleMs, 0);
for (let i = 0; i < 30; i++) h = scHintStep(h, true, 500, 15);
assert.equal(h.hidden, true);
h = scHintStep(h, false, 500, 15);
assert.equal(h.hidden, true, 'never un-hides by itself');
""")

    def test_no_expiry_while_no_waveform_shows_it(self):
        self.js(r"""
scHintShowable = {};
scHintAttach(1, 'r1', {short: 'K', long: '', rev: 1, showRev: 1}, held[1]);
let now = 1000;
for (let i = 0; i <= 40; i++) { scHintTick(now); now += 500; }
assert.equal(scHintFor(1).hidden, false, 'vertical layout: the hint must not run out unseen');
assert.equal(scHintFor(1).audibleMs, 0);
scHintCan(1, true); scHintCan(1, true); scHintCan(1, false); // layers come and go
assert.equal(scHintShowable[1], 1);
for (let i = 0; i <= 31; i++) { scHintTick(now); now += 500; }
assert.equal(scHintFor(1).hidden, true, 'shown again: the count runs');
scHintCan(1, false); scHintCan(1, false);
assert.equal(scHintShowable[1], 0, 'never below zero');
""")

    def test_until_dismissed(self):
        self.js(r"""
let h = {audibleMs: 0, hidden: false};
for (let i = 0; i < 1000; i++) h = scHintStep(h, true, 500, 0);
assert.equal(h.hidden, false);
""")

    def test_tick_hides_after_seconds_and_reports_revs(self):
        self.js(r"""
scHintAttach(1, 'r1', {short: 'Kurz', long: 'Lang', wish: true, rev: 2, showRev: 1}, held[1]);
assert.deepEqual(scHintRevs(), {r1: 2});
let now = 1000;
for (let i = 0; i <= 30; i++) { scHintTick(now); now += 500; }
assert.equal(scHintFor(1).hidden, true);
assert.equal(scHintFor(1).short, 'Kurz');
assert.equal(scHintFor(1).wish, true);
""")

    def test_fader_down_resets_the_count(self):
        self.js(r"""
scHintAttach(1, 'r1', {short: 'K', long: '', rev: 1, showRev: 1}, held[1]);
let now = 1000;
for (let i = 0; i < 20; i++) { scHintTick(now); now += 500; }
level[1] = 0;
scHintTick(now); now += 500;
level[1] = 0.6;
for (let i = 0; i < 20; i++) { scHintTick(now); now += 500; }
assert.equal(scHintFor(1).hidden, false);
""")

    def test_player_without_mixer_counts_playing_alone(self):
        # A player board may still report a level that stays 0: playing alone counts there.
        self.js(r"""
scHasMixer = false;
level[1] = 0;
scHintAttach(1, 'r1', {short: 'K', long: '', rev: 1, showRev: 1}, held[1]);
let now = 1000;
for (let i = 0; i <= 31; i++) { scHintTick(now); now += 500; }
assert.equal(scHintFor(1).hidden, true);
""")

    def test_patch_reshows(self):
        self.js(r"""
scHintAttach(1, 'r1', {short: 'Alt', long: '', rev: 1, showRev: 1}, held[1]);
scHintDismiss(1);
assert.equal(scHintFor(1).hidden, true);
scHintApply({id: 'r1', deck: 1, short: 'Alt', long: '', wish: true, rev: 2, showRev: 1});
assert.equal(scHintFor(1).hidden, true, 'wish only does not re-show');
assert.equal(scHintFor(1).wish, true);
scHintApply({id: 'r1', deck: 1, short: 'Neu', long: '', wish: true, rev: 3, showRev: 2});
assert.equal(scHintFor(1).hidden, false);
assert.equal(scHintFor(1).audibleMs, 0);
assert.equal(scHintFor(1).short, 'Neu');
scHintApply({id: 'other', deck: 1, short: 'X', long: '', rev: 9, showRev: 9});
assert.equal(scHintFor(1).short, 'Neu', 'an entry for another request is ignored');
""")

    def test_reset_clears_hints(self):
        self.js(r"""
scHintAttach(1, 'r1', {short: 'K', long: '', rev: 1, showRev: 1}, held[1]);
scRemoteReset();
assert.equal(scHintFor(1), null);
""")

    def test_other_track_drops_hint(self):
        self.js(r"""
scHintAttach(1, 'r1', {short: 'K', long: '', rev: 1, showRev: 1}, held[1]);
scHintTick(1000);
assert.notEqual(scHintFor(1), null, 'same file keeps it');
held[1] = 'file:///m/b.mp3';
scHintTick(1500);
assert.equal(scHintFor(1), null);
""")

    def test_same_file_reloaded_keeps_hint(self):
        # While Engine reloads, the deck shows no track for a moment (SongLoaded off).
        self.js(r"""
const file = held[1];
scHintAttach(1, 'r1', {short: 'K', long: '', rev: 1, showRev: 1}, file);
held[1] = ''; loading[1] = true;
let now = 1000;
for (let i = 0; i < 30; i++) { scHintTick(now); now += 500; }
assert.notEqual(scHintFor(1), null, 'kept while Engine loads');
held[1] = ''; loading[1] = false;
for (let i = 0; i < 4; i++) { scHintTick(now); now += 500; }
assert.notEqual(scHintFor(1), null, 'kept over a short gap without the loading flag');
assert.equal(scHintFor(1).empty, true, 'hidden while the deck is empty');
held[1] = file;
scHintTick(now); now += 500;
assert.notEqual(scHintFor(1), null, 'the same file again: kept');
assert.equal(scHintFor(1).empty, false, 'shown again with the file back');
held[1] = 'file:///m/other.mp3';
scHintTick(now);
assert.equal(scHintFor(1), null, 'another file: dropped at once');
""")

    def test_ejected_deck_drops_hint(self):
        self.js(r"""
scHintAttach(1, 'r1', {short: 'K', long: '', rev: 1, showRev: 1}, held[1]);
held[1] = '';
let now = 1000;
scHintTick(now); now += 500;
assert.equal(scHintFor(1).empty, true, 'not shown over an empty deck');
for (let i = 0; i < 25; i++) { scHintTick(now); now += 500; }
assert.equal(scHintFor(1), null, 'empty for more than 10 s without loading: dropped');
""")

    def test_by_deck_hint_attaches_on_match(self):
        self.js(r"""
scHintAttach(1, 'r1', {short: 'Remote', long: '', rev: 1, showRev: 1}, held[1]);
tracks[1] = {title: 'a ', artist: 'b', loaded: true};
scHintApply({id: 'd1', deck: 1, title: 'A', artist: 'B', short: 'Hand', long: 'L', wish: false, rev: 1, showRev: 1});
assert.equal(scHintFor(1).id, 'd1');
assert.equal(scHintFor(1).short, 'Hand');
assert.equal(scHintFor(1).held, held[1]);
tracks[1] = {title: 'C', artist: 'B', loaded: true};
scHintApply({id: 'd2', deck: 1, title: 'A', artist: 'B', short: 'Wrong', long: '', rev: 1, showRev: 1});
assert.equal(scHintFor(1).id, 'd1', 'other track on deck: ignored');
""")

    def test_by_deck_hint_by_path(self):
        self.js(r"""
held[1] = 'net://4f1c/Denon%20DJ/Music/a.flac';
tracks[1] = {title: 'Other', artist: 'Name', loaded: true};
scHintApply({id: 'd1', deck: 1, title: 'Other', artist: 'Name', path: 'net://4f1c/Denon DJ/Music/b.flac', short: 'B', long: '', rev: 1, showRev: 1});
assert.equal(scHintFor(1), null, 'another file with the same title: ignored');
scHintApply({id: 'd2', deck: 1, title: 'x', artist: 'y', path: 'net://4f1c/Denon DJ/Music/a.flac', short: 'A', long: '', rev: 1, showRev: 1});
assert.equal(scHintFor(1).id, 'd2', 'the path decides, not the title');
""")

    def test_hint_size_and_font(self):
        self.js(r"""
            assert.deepStrictEqual([0, 1, 2, 3, '2', 4, -1, 'x', undefined].map(scHintSizeOf), [0, 1, 2, 3, 2, 1, 1, 1, 1]);
            assert.deepStrictEqual(scHintFont(0, 400), {short: 17, long: 15, both: true});
            assert.deepStrictEqual(scHintFont(1, 400), {short: 21, long: 18, both: true});
            assert.deepStrictEqual(scHintFont(2, 400), {short: 25, long: 22, both: true});
            assert.deepStrictEqual(scHintFont(3, 400), {short: 30, long: 26, both: true});
            // A low lane: never below 14 px. Two lines of each text (line height ~1.3,
            // margins 16) when they fit, else the short text alone (two lines of it fit).
            for (const size of [0, 1, 2, 3]) for (const h of [60, 70, 80, 100, 120, 160]) {
                const f = scHintFont(size, h), at = JSON.stringify([size, h, f]);
                assert.ok(f.short >= 14 && f.long >= 14 && f.short >= f.long, at);
                assert.ok(f.both ? 2.6 * (f.short + f.long) + 16 <= h : 2.6 * f.short + 16 <= h, at);
            }
            assert.equal(scHintFont(1, 60).both, false, '4-deck lane: short text only');
            assert.equal(scHintFont(1, 120).both, true);
        """)


class RemoteHintSourceTest(unittest.TestCase):
    def test_poll_reports_owner_and_revisions(self):
        src = bp.SERVICES_MAIN
        self.assertTrue("if (root.scHints[d]) e.hint = root.scHints[d].id" in src, "deck report names the hint owner")
        self.assertTrue("hints: root.scHintRevs()" in src, "hints: root.scHintRevs()")
        self.assertTrue("root.scHintAttach(a.deck, a.id, a.hint, held)" in src, "root.scHintAttach(a.deck, a.id, a.hint, held)")
        self.assertTrue("root.scHintTick(now)" in src, "root.scHintTick(now)")
        self.assertTrue("if (held) e.path = held" in src, "deck report carries the track path")

    SLIP = ("import QtQuick 2.0\n\nItem {\n    id: slipWaveform\n    property int deckIndex: 1\n"
            "    Item { Waveform { id: originalWaveView } }\n    Rectangle {\n        id: fade\n    }\n"
            "    PinchArea {\n        id: pinch\n    }\n}\n")

    def test_transition_hint_layer(self):
        out = bp.hint_layer(self.SLIP)
        at = out.index('objectName: "EngineX_TransitionHint"')
        # Drawn after Denon's left-edge fade and the pinch area: on top, and tappable.
        self.assertGreater(at, out.index("id: fade"))
        self.assertGreater(at, out.index("id: pinch"))
        self.assertTrue(out.rstrip().endswith("}"))
        layer = out[at:]
        for want in ("root.scHintFor(slipWaveform.deckIndex)", "root.scTransitionHints", "!hint.empty",
                     "root.scHintDismiss(slipWaveform.deckIndex)", "EngineX_TransitionHintGift",
                     "EngineX_TransitionHintClose", "slipWaveform.rotation === 0",
                     "root.scHintFont(root.scHintSize, scHintBox.height)"):
            self.assertTrue(want in layer, want)
        # Both texts wrap to two lines; the close mark is drawn, not a font glyph.
        self.assertEqual(layer.count("maximumLineCount: 2"), 2)
        self.assertNotIn("maximumLineCount: 1", layer)
        self.assertNotIn("u2715", layer)
        self.assertNotIn("\u2715", layer)
        self.assertEqual(layer.count("textFormat: Text.PlainText"), 2)
        self.assertNotIn("@", layer)
        with self.assertRaises(ValueError):
            bp.hint_layer("import QtQuick 2.0\nItem {\n    id: x\n}\n")
        # Deck waveforms only; and the layer tells root whether it can show the hint.
        self.assertIn("    property bool scHintHost: false", out[out.index("PinchArea"):at])
        self.assertIn("slipWaveform.scHintHost &&", layer)
        for want in ("root.scHintCan(", "Component.onDestruction", "onDeckIndexChanged"):
            self.assertIn(want, layer)
        self.assertIn("scHintBox.px.both", layer)

    def test_the_word_on_a_song_that_still_comes_in(self):
        """A deck that has got to where its song is not here yet, or whose song broke off, says so on its own waveform (pkg/webui/play_along.go)."""
        out = bp.hint_layer(self.SLIP)
        layer = out[out.index("property string scComingUri"):out.index("property bool scHintHost")]
        for want in ('root.scTr("/Engine/Deck" + slipWaveform.deckIndex + "/Track/TrackUri")', "uri: slipWaveform.scComingUri", "root.scComing[uri.slice(24)]",
                     "slipWaveform.scHintHost && Math.min(width, height) >= 40", "rotation: -slipWaveform.rotation", "wrapMode: Text.WordWrap"):
            self.assertIn(want, layer)
        self.assertNotIn("slipWaveform.rotation === 0", layer)  # SYSTEM ONE's waveforms stand
        self.assertEqual(len("streaming://TIDAL/Track/"), 24)
        self.assertNotIn("@", layer)
        # Nothing is made while no song is in trouble, and the answer of the service sets and clears it.
        self.assertIn("active: typeof root !== \"undefined\" && !!root && !!root.scComing", out)
        self.assertIn("(scComing || v.coming)) scComing = v.coming && Object.keys(v.coming).length ? v.coming : null", bp.SERVICES_MAIN)
        # A silent deck says it within two seconds, and stops saying it as fast; the screen asks that often only while a song may come in.
        self.assertIn("root.scAskSoon = 4", layer)
        self.assertIn("scSongsCome = !!v.coming", bp.SERVICES_MAIN)
        self.assertIn("interval: root.scSongsCome || root.scAskSoon > 0 ? 1500 : (", bp.SERVICES_MAIN)
        self.assertIn("if (root.scAskSoon > 0) root.scAskSoon--", bp.SERVICES_MAIN)  # an unchanged answer is not applied: the count ends by itself
        known = {line.split("\t")[0]: line for line in SOURCE.with_name("i18n.tsv").read_text(encoding="utf-8").splitlines()}
        texts = re.findall(r'"([A-Z][^"]+ [^"]+)"', layer[layer.index("text: ["):])
        self.assertEqual(len(texts), 2)
        for text in texts:
            self.assertEqual(known[text].count("\t"), 3, text)

    ROTATEABLE = ("import QtQuick 2.0\n\nRectangle {\n    id: rotateableSlipWaveform\n"
                  "    SlipWaveform {\n        id: slipWaveform\n\n        width: 10\n    }\n}\n")

    def test_only_deck_waveforms_host_the_hint(self):
        out = bp.hint_host(self.ROTATEABLE)
        self.assertIn("        id: slipWaveform\n        scHintHost: true\n", out)
        with self.assertRaises(ValueError):
            bp.hint_host("import QtQuick 2.0\nRectangle {\n    id: x\n}\n")
        main = SOURCE.read_text(encoding="utf-8")
        self.assertIn('ROOT + "Views/Common/Waveform/RotateableSlipWaveform.qml"', main)
        self.assertIn("hint_host(", main)

    def test_hint_layer_left_the_waveform(self):
        old_root = bp.ROOT
        bp.ROOT = "Skins/Embedded/"
        try:
            stock = "import QtQuick 2.0\n\nWaveFormItem {\n    id: waveformView\n    property int deckIndex: 1\n}\n"
            self.assertNotIn("EngineX_TransitionHint", bp.shadow_layer(stock, "waveform", ring=True))
        finally:
            bp.ROOT = old_root
        main = SOURCE.read_text(encoding="utf-8")
        self.assertIn('ROOT + "Views/Common/Waveform/SlipWaveform.qml"', main)
        self.assertIn("hint_layer(text)", main)

    def test_transition_hint_rows(self):
        entries = bp.SERVICES_ENTRIES
        at = entries.index('text: "Transition Hints"')
        row = entries[entries.rindex("EntryBase.", 0, at):]
        self.assertTrue(row.startswith("EntryBase.SwitchEntry {"), row[:80])
        row = row[:row.index("\n\t\t}")]
        self.assertIn("checkedExternally: !!root.scTransitionHints", row)
        self.assertIn('root.scCall("transitionHints=" + (root.scTransitionHints ? 0 : 1))', row)
        duration = entries[entries.index('text: "Hint Duration"'):]
        self.assertIn('values: ["5 s", "10 s", "15 s", "30 s", "60 s", "Until dismissed"]', duration)
        self.assertIn('root.scCall("hintSeconds=" + [5, 10, 15, 30, 60, 0][index])', duration)
        size = entries[entries.index('text: "Hint Text Size"'):]
        self.assertGreater(entries.index('text: "Hint Text Size"'), entries.index('text: "Hint Duration"'))
        self.assertIn('values: ["Small", "Medium", "Large", "Extra Large"]', size)
        self.assertIn("currentValue: values[root.scHintSizeOf(root.scHintSize)]", size)
        self.assertIn('root.scCall("hintSize=" + index)', size)
        self.assertEqual(entries.count("visible: root.scRemoteLoad"), 3)
        i18n = (SOURCE.parent / "i18n.tsv").read_text(encoding="utf-8")
        for text in ("Transition Hints", "Hint Duration", "Until dismissed", "Hint Text Size", "Small", "Medium", "Large", "Extra Large"):
            self.assertRegex(i18n, r"(?m)^" + text + r"\t[^\t\n]+\t[^\t\n]+\t[^\t\n]+$")

    def test_remote_poll_rests_at_one_second(self):
        # Waveform hitches: the poll is the largest recurring GUI-thread job. At rest it
        # runs once a second; while a load waits for Engine, twice a second.
        self.assertIn("interval: root.scRemoteActive ? 500 : 1000; repeat: true; running: root.scRemoteLoad", bp.SERVICES_MAIN)
        poll = function(bp.SERVICES_MAIN, "scRemotePoll")
        # No new arrays when there is nothing to report.
        self.assertIn("if (scRemoteUpdates.length) { scRemoteSent = scRemoteSent.concat(scRemoteUpdates); scRemoteUpdates = [] }", poll)

    def test_settings_reach_the_hint_properties(self):
        src = bp.SERVICES_MAIN
        for want in ("if (v.transitionHints !== undefined) scTransitionHints = !!v.transitionHints",
                     "if (v.hintSeconds !== undefined) scHintSeconds = root.scHintSecondsOf(v.hintSeconds)",
                     'else if (key === "transition_hints") root.scTransitionHints = val !== "0"',
                     'else if (key === "hint_seconds") root.scHintSeconds = root.scHintSecondsOf(val)',
                     "if (v.hintSize !== undefined) scHintSize = root.scHintSizeOf(v.hintSize)",
                     'else if (key === "hint_size") root.scHintSize = root.scHintSizeOf(val)',
                     "scHintSize = 1", "property int scHintSize: 1"):
            self.assertTrue(want in src, want)


if __name__ == "__main__":
    unittest.main()
