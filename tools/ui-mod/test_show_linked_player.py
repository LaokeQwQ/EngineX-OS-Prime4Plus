#!/usr/bin/env python3
"""Unit tests for PRIME 4+ console Linked View (Line In) and pruned player-only Show Linked Player."""

from __future__ import annotations

import importlib.util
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


class ShowLinkedPlayerTests(unittest.TestCase):
    def test_console_linked_view_kept_and_player_only_four_deck_pruned(self):
        # Player-only Show Linked Player / Paired Player / Deck Role UI is pruned on PRIME 4+.
        self.assertFalse(hasattr(bp, "FOUR_DECK_ENTRIES"))
        src = BUILD_PACKS.read_text(encoding="utf-8")
        for pruned in (
            "scPairedRoleOk",
            "scPairedOn",
            "scPairedSwap",
            "scFourDeckOn",
            "scFourDeckRole",
            "scRoleConflict",
            "scSyncLinkedWaveforms",
            "scLayerPath",
            "scDeckLocked",
            '"Show Linked Player"',
        ):
            self.assertNotIn(pruned, bp.SERVICES_MAIN, pruned)
            self.assertNotIn(pruned, bp.VIEW_ENTRIES, pruned)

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
        self.assertIn("readonly property bool scConsoleLineBoard: true", bp.SERVICES_MAIN)
        self.assertIn("function scConsoleSendDecks()", bp.SERVICES_MAIN)
        self.assertNotIn("FOUR_DECK_ENTRIES", src)

    def test_i18n_and_translate_for_console_linked_view(self):
        rows = bp.load_dict()
        # Pruned player-only strings stay out of i18n.tsv.
        for pruned in ("Show Linked Player", "Shadow Deck Mode"):
            self.assertNotIn(pruned, rows)

        note_key = "Line In: a linked player is shown on a channel while its input is Line or AUX; nothing is loaded and no deck is taken"
        for key in ("Linked View", "Line In", note_key):
            self.assertIn(key, rows)
            for lang in ("zh-Hans", "zh-Hant", "es"):
                self.assertTrue(rows[key].get(lang), (key, lang))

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
                self.assertIn(expected_line_in, tab, lang)
                self.assertIn(expected_note, tab, lang)
                self.assertNotIn("Show Linked Player", tab, lang)
                self.assertNotIn("Paired Player", tab, lang)
                self.assertIn("scConsoleSendDecks", main, lang)
                self.assertIn("scPersistentDecks", dp, lang)
                self.assertIn("scCanMini", dt, lang)
                self.assertIn("persistent: true", mw, lang)
                self.assertNotIn("scDecksSwapped", mw, lang)
                self.assertIn("decksSwapped: responsiveWaveform.deckControl.decksSwapped", mw, lang)


if __name__ == "__main__":
    unittest.main()
