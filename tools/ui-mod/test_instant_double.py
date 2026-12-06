#!/usr/bin/env python3
"""PRIME 4+ specialization: player-only shadow-copy Instant Double overrides stay pruned.

PRIME 4+ (JC11S) is a standalone 4-deck console where stock Engine handles Instant Double
natively across all 4 decks without player-board shadow-copy picker interception (ID_PICKER,
GlobalAssignmentConfig.scInstantDoubleAction, Sync.qml, Load.qml, RemoteDeckPicker/*.qml).
"""

from __future__ import annotations

import importlib.util
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
BUILD_PACKS = ROOT / "tools/ui-mod/build_packs.py"
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_id", BUILD_PACKS)
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)

sys.path.insert(0, str(ROOT / "tools/az01-packer"))
import legacy_names as legacy

QRC = legacy.lab_path() / "5.4.0/qrc"
PICKER = "Skins/Embedded/Views/RemoteDeckPicker/"
CSM = "ControlSurfaceModules/ControlSurfaceModules/"


class InstantDoublePrime4PlusTest(unittest.TestCase):
    def test_player_only_instant_double_overrides_stay_pruned(self):
        src = BUILD_PACKS.read_text(encoding="utf-8")
        self.assertFalse(hasattr(bp, "ID_PICKER"))
        for symbol in (
            "ID_PICKER",
            "scInstantDoubleAction",
            "EngineXInstantDouble",
            "scIdDecks",
            "scIdSourceList",
            "scIdLog",
            "scOnlyRow",
        ):
            with self.subTest(symbol=symbol):
                self.assertNotIn(symbol, src)

    def test_stock_instant_double_qml_files_are_unmodified(self):
        old_root = bp.ROOT
        try:
            bp.ROOT = "Skins/Embedded/"
            edits = bp.edits(False)
        finally:
            bp.ROOT = old_root

        for rel in (
            CSM + "Sync.qml",
            CSM + "Load.qml",
            CSM + "private/ActionWithGridCueEdit.qml",
            PICKER + "LocalData.qml",
            PICKER + "RemoteData.qml",
            PICKER + "JsonRetriever.qml",
            PICKER + "RemoteDeckPickerDeck.qml",
            PICKER + "RemoteDeckPicker.qml",
        ):
            with self.subTest(rel=rel):
                self.assertNotIn(rel, edits)

        # GlobalAssignmentConfig.qml keeps PRIME 4+ pad brightness / beat jump / custom pad modes
        # without injecting player-only scInstantDoubleAction interception.
        gcfg_edits = edits.get(CSM + "GlobalAssignmentConfig.qml", [])
        self.assertTrue(gcfg_edits)
        joined = "\n".join(new for _, new in gcfg_edits)
        self.assertNotIn("scInstantDoubleAction", joined)
        self.assertIn("scPadBrightness", joined)
        self.assertIn("scPadModeSlots", joined)

    def test_built_pack_leaves_stock_remote_deck_picker_untouched(self):
        if not QRC.is_dir():
            self.skipTest("5.4.0 qrc fixture not available")
        with tempfile.TemporaryDirectory(prefix="instant-double-p4p-") as tmp:
            out = Path(tmp) / "packs"
            subprocess.run(
                ["python3", str(BUILD_PACKS), "--qrc", str(QRC), "--out", str(out)],
                check=True,
                capture_output=True,
                text=True,
            )
            en = out / "en"
            for rel in (
                PICKER + "RemoteDeckPicker.qml",
                PICKER + "RemoteData.qml",
                PICKER + "LocalData.qml",
                CSM + "Sync.qml",
                CSM + "Load.qml",
            ):
                self.assertFalse((en / rel).exists(), f"PRIME 4+ pack must not override stock {rel}")


if __name__ == "__main__":
    unittest.main()
