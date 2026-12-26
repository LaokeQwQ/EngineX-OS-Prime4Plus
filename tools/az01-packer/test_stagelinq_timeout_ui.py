"""StageLinQ Timeout on the deck: Settings -> Services, SC LIVE 4 (JP21) and SC LIVE 2 (JP20) only.

The UI hook reads settings.conf stagelinq_timeout=<s> when Engine starts
(prepare_stagelinq_timeout in engine_ui_hook.c), so the row saves through
scRestartCall: a new time only applies after an Engine restart.
"""
import importlib.util
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("build_packs", ROOT / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)


def entry(text):
    body = bp.SERVICES_ENTRIES.split('text: "%s"' % text, 1)
    if len(body) != 2:
        raise AssertionError("no %r row in Settings -> Services" % text)
    head = body[0].rsplit("EntryBase.", 1)[1]
    return head + body[1].split("\n\t\t},", 1)[0]


class StagelinqTimeoutDeckRowTest(unittest.TestCase):
    def test_row_offers_stock_and_longer_times_and_restarts_engine(self):
        row = entry("StageLinQ Timeout")
        self.assertTrue(row.startswith("ListEntry"), row)
        self.assertIn("readonly property var ids: [5, 10, 15, 20, 30]", row)
        self.assertIn('values: ["5 s", "10 s", "15 s", "20 s", "30 s"]', row)
        # An unknown value shows the first one, 5 s: what the hook does with it.
        self.assertIn("currentValue: values[Math.max(0, ids.indexOf(root.scStagelinqTimeout))]", row)
        self.assertIn('root.scRestartCall("stagelinqTimeout=" + ids[index])', row)
        self.assertIn("if (ids[index] !== root.scStagelinqTimeout)", row)

    def test_row_only_on_the_sc_live_2_and_4_with_the_feature_on(self):
        row = entry("StageLinQ Timeout")
        self.assertIn('visible: ["JP20", "JP21"].indexOf(root.scBoard) >= 0 && !root.scOff("stagelinq-timeout")', row)

    def test_deck_reads_the_time_from_the_api_and_settings_conf(self):
        main = bp.SERVICES_MAIN
        self.assertIn("property int scStagelinqTimeout: 5", main)
        self.assertIn("if (v.stagelinqTimeout !== undefined) scStagelinqTimeout = parseInt(v.stagelinqTimeout) || 5", main)
        self.assertIn('else if (key === "stagelinq_timeout") root.scStagelinqTimeout = parseInt(val) || 5', main)
        # 5 s is never written: a settings.conf without the key must read as 5 s again.
        parse = main.split("function scParseSettingsConf(text) {", 1)[1].split("for (const line of", 1)[0]
        self.assertIn("root.scStagelinqTimeout = 5", parse)

    def test_row_text_is_translated(self):
        rows = {}
        for line in (ROOT / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines():
            cols = line.split("\t")
            if len(cols) == 4:
                rows[cols[0]] = cols
        self.assertIn("StageLinQ Timeout", rows)
        self.assertTrue(all(c.strip() for c in rows["StageLinQ Timeout"]))


if __name__ == "__main__":
    unittest.main()
