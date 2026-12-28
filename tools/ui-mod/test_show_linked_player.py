#!/usr/bin/env python3
"""Unit tests for PRIME 4+ console Linked View (Line In) and pruned player-only Show Linked Player."""

from __future__ import annotations

import importlib.util
import json
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
BUILD_PACKS = ROOT / "tools/ui-mod/build_packs.py"

sys.path.insert(0, str(ROOT / "tools/az01-packer"))
import legacy_names as legacy

SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_linked", BUILD_PACKS)
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)

QRC = legacy.lab_path() / "5.4.0/qrc"
PLAYER_ROWS = ("Show Linked Player", "Paired Player", "Deck Role", "Shadow Deck Mode")


class ShowLinkedPlayerTests(unittest.TestCase):
    def test_console_linked_view_kept_and_player_only_four_deck_pruned(self):
        # PRIME 4+ does not ship the player-only paired-deck entry. Shared upstream
        # helpers remain in the pack source, but imported player-role settings are ignored.
        self.assertFalse(hasattr(bp, "FOUR_DECK_ENTRIES"))
        self.assertIn('scFourDeckRole = ""', bp.SERVICES_MAIN)
        for pruned in (*PLAYER_ROWS, "fourDeckWaveform"):
            self.assertNotIn(pruned, bp.VIEW_ENTRIES, pruned)
        self.assertIn("readonly property bool scPlayer: false", bp.SERVICES_MAIN)
        self.assertNotIn("v.fourDeckRole", bp.SERVICES_MAIN)
        self.assertNotIn("v.fourDeckWaveform", bp.SERVICES_MAIN)

        # PRIME 4+ keeps the console Linked View (Stock / Line In) row intact.
        ce = bp.CONSOLE_LINE_ENTRIES
        self.assertIn("id: scConsoleLineEntry", ce)
        self.assertIn('text: "Linked View"', ce)
        self.assertIn('values: ["Stock", "Line In"]', ce)
        self.assertIn("visible: root.scConsoleLineBoard", ce)
        self.assertIn('onSelected: function(index) { if (index !== at) root.scCall("consoleLineView=" + index) }', ce)
        self.assertIn(
            'text: "Line In: a linked player is shown on a channel while its input is Line or AUX; nothing is loaded and no deck is taken"',
            ce,
        )
        self.assertEqual(ce.count("visible: root.scConsoleLineBoard"), 2)
        self.assertRegex(bp.SERVICES_MAIN, r'readonly property bool scConsoleLineBoard: \[[^\n]*"JC11S"[^\n]*\]\.indexOf\(scBoard\) >= 0')
        self.assertIn("function scConsoleSendDecks()", bp.SERVICES_MAIN)

    @unittest.skipUnless(shutil.which("node"), "Node is required to evaluate the QML bindings")
    def test_jc11s_linked_view_is_visible_and_only_writes_changes(self):
        # The board predicate is shared with the upstream consoles, not a literal true.
        gate = re.search(r"readonly property bool scConsoleLineBoard: (.+)", bp.SERVICES_MAIN).group(1)
        entry = bp.CONSOLE_LINE_ENTRIES
        at = re.search(r"readonly property int at: (.+)", entry).group(1)
        selected = re.search(r"onSelected: (function\(index\) .+)", entry).group(1)
        script = f"""
const assert = require('node:assert/strict');
const scBoard = 'JC11S', calls = [];
const root = {{scConsoleLineBoard: {gate}, scConsoleLine: false, scCall(q) {{ calls.push(q) }} }};
assert.equal(root.scConsoleLineBoard, true);
const read = () => ({at});
let at = read();
const select = {selected};
assert.equal(at, 0);
select(0); select(1);
assert.deepEqual(calls, ['consoleLineView=1']);
root.scConsoleLine = true;
at = read();
assert.equal(at, 1);
select(1); select(0);
assert.deepEqual(calls, ['consoleLineView=1', 'consoleLineView=0']);
"""
        subprocess.run(["node", "-e", script], check=True, timeout=15)

    def test_i18n_and_translate_for_console_linked_view(self):
        rows = bp.load_dict()
        note_key = "Line In: a linked player is shown on a channel while its input is Line or AUX; nothing is loaded and no deck is taken"
        old_root = bp.ROOT
        try:
            bp.ROOT = "Skins/Embedded/"
            edits = bp.edits(False, board="JC11S")
        finally:
            bp.ROOT = old_root
        prefix = "Skins/Embedded/Views/ControlCenter/Tabs/"
        layout = "\n".join(new for _, new in edits[prefix + "LayoutManagerTab.qml"])
        self.assertEqual(layout.count("id: scConsoleLineEntry"), 1)
        # Option IDs remain English; ListEntry translates the visible labels at runtime.
        options = edits[prefix + "Preferences/Entries/Base/ListEntry.qml"]
        self.assertIn("text: root.scT(modelData)", "\n".join(new for _, new in options))
        dicts = {lang: json.loads(payload) for lang, payload in bp.encoded_dicts(rows).items()}
        keyed = bp.keyed_rows(rows)
        for lang in ("en", "zh-Hans", "zh-Hant", "es"):
            with self.subTest(lang=lang):
                table = {key: key if lang == "en" else labels[lang] for key, labels in rows.items()}
                tab = bp.translate(layout, table, set(), live=True, keyed=keyed[lang], rows=rows)
                self.assertIn('values: ["Stock", "Line In"]', tab)
                for key in ("Linked View", "Stock", "Line In", note_key):
                    self.assertIn(key, rows)
                    self.assertTrue(table[key].strip())
                    self.assertEqual(dicts[lang][key], table[key])
                    if key in ("Linked View", note_key):
                        self.assertIn(table[key], tab)
                # Shared dictionaries may contain other models' labels; the JC11S tab must not.
                for key in PLAYER_ROWS:
                    self.assertNotIn(key, tab)
                    self.assertNotIn(table.get(key, key), tab)

    def test_main_view_responsive_waveforms_keeps_stock_deck_swap(self):
        old_root = bp.ROOT
        try:
            bp.ROOT = "Skins/Embedded/"
            mw_patches = bp.edits(False)["Skins/EngineOS/UI/CompositeControls/PerformanceView/MainViewResponsiveWaveforms.qml"]
        finally:
            bp.ROOT = old_root

        stock_mw = (
            "    readonly property int deckGroupMode: deckControl.deckGroupMode\n"
            "            decksSwapped: responsiveWaveform.deckControl.decksSwapped\n"
            "            deckViewsModel: responsiveWaveform.deckControl.topDeckViews\n"
            "            decksSwapped: responsiveWaveform.deckControl.decksSwapped\n"
            "            playheadPosition: 0\n"
            "            decksSwapped: responsiveWaveform.deckControl.decksSwapped\n"
            "            deckViewsModel: responsiveWaveform.deckControl.bottomDeckViews\n"
            "                decksSwapped: responsiveWaveform.deckControl.decksSwapped\n"
            "            active: responsiveWaveform.padViewController && (!bottomDecks.visible || Config.device.hasSideScreens)\n"
            "                id: bottomPads\n"
        )
        patched_mw = stock_mw
        for old, new in mw_patches:
            patched_mw = patched_mw.replace(old, new)
        self.assertNotIn("scDecksSwapped", patched_mw)
        self.assertNotIn("scPairedSwap", patched_mw)
        self.assertEqual(patched_mw.count("decksSwapped: responsiveWaveform.deckControl.decksSwapped"), 4)

    def test_build_packs_four_languages_and_layer_fast_intact(self):
        if not QRC.is_dir():
            self.skipTest("5.4.0 qrc fixture not available")
        rows = bp.load_dict()
        note_key = "Line In: a linked player is shown on a channel while its input is Line or AUX; nothing is loaded and no deck is taken"
        with tempfile.TemporaryDirectory(prefix="show-linked-player-") as tmp:
            out = Path(tmp) / "packs"
            subprocess.run(
                ["python3", str(BUILD_PACKS), "--qrc", str(QRC), "--out", str(out)],
                check=True,
                capture_output=True,
                text=True,
            )
            for lang in ("en", "zh-Hans", "zh-Hant", "es"):
                tab = (out / lang / "Skins/Embedded/Views/ControlCenter/Tabs/LayoutManagerTab.qml").read_text(encoding="utf-8")
                main = (out / lang / "Skins/Embedded/EmbeddedMain.qml").read_text(encoding="utf-8")
                dp = (out / lang / "Skins/EngineOS/UI/CompositeControls/DeckPads/DeckPads.qml").read_text(encoding="utf-8")
                dt = (out / lang / "Skins/EngineOS/UI/CompositeControls/DeckTrackData/DeckTrackData.qml").read_text(encoding="utf-8")
                mw = (out / lang / "Skins/EngineOS/UI/CompositeControls/PerformanceView/MainViewResponsiveWaveforms.qml").read_text(encoding="utf-8")
                expected_label = "Linked View" if lang == "en" else rows["Linked View"][lang]
                expected_line_in = "Line In" if lang == "en" else rows["Line In"][lang]
                expected_note = note_key if lang == "en" else rows[note_key][lang]
                self.assertIn(expected_label, tab, lang)
                self.assertIn('values: ["Stock", "Line In"]', tab, lang)
                bundled = json.loads(re.search(r"readonly property var scDicts: \((.+)\)", main).group(1))
                self.assertEqual(json.loads(bundled[lang])["Line In"], expected_line_in, lang)
                control = out / lang / "Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Entries/Base/ListEntry.qml"
                self.assertIn("text: root.scT(modelData)", control.read_text(encoding="utf-8"), lang)
                self.assertIn(expected_note, tab, lang)
                for key in PLAYER_ROWS:
                    self.assertNotIn(key, tab, lang)
                    self.assertNotIn(rows.get(key, {}).get(lang, key), tab, lang)
                self.assertIn("scConsoleSendDecks", main, lang)
                self.assertIn("scPersistentDecks", dp, lang)
                self.assertIn("scCanMini", dt, lang)
                self.assertIn("persistent: true", mw, lang)
                self.assertNotIn("scDecksSwapped", mw, lang)
                self.assertIn("decksSwapped: responsiveWaveform.deckControl.decksSwapped", mw, lang)


if __name__ == "__main__":
    unittest.main()
