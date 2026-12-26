import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'tools/az01-packer'))
import legacy_names as legacy
import packs_once
import subprocess
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parent.parent
BUILD_PACKS = REPO / "tools" / "ui-mod" / "build_packs.py"
LAB = legacy.lab_path()


class WifiSuppressionTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="wifi-test-"))

    def tearDown(self):
        subprocess.run(["rm", "-rf", str(self.tmp)], check=True)

    def test_wifi_and_streaming_suppression_540(self):
        qrc = LAB / "5.4.0" / "qrc"
        if not qrc.is_dir():
            self.skipTest(f"{qrc} not found")

        out = self.tmp / "packs_540"
        res = packs_once.run(
            ["python3", str(BUILD_PACKS), "--qrc", str(qrc), "--out", str(out)],
            capture_output=True,
            text=True,
        )
        self.assertEqual(res.returncode, 0, f"build_packs failed: {res.stderr}")

        # Check WifiLoginFailed.qml
        wifi_qml = out / "en" / "Skins" / "Embedded" / "Views" / "WifiSelect" / "WifiLoginFailed.qml"
        self.assertTrue(wifi_qml.is_file(), f"{wifi_qml} missing")
        content = wifi_qml.read_text(encoding="utf-8")
        self.assertIn("wifiVisible", content)
        self.assertIn("isPlaying", content)
        self.assertIn("if (!wifiVisible || isPlaying || reason === \"lost-connection\") return", content)

        # Check StreamingDialog.qml
        streaming_qml = out / "en" / "Skins" / "Embedded" / "Views" / "Streaming" / "StreamingDialog.qml"
        self.assertTrue(streaming_qml.is_file(), f"{streaming_qml} missing")
        s_content = streaming_qml.read_text(encoding="utf-8")
        self.assertIn("function onShowNoNetwork() {\n\t\t\treturn", s_content)
        # #570: only the DJ's own tap on a service brings Engine's message, and it is Engine's whole message then.
        self.assertIn("return root.scServiceAsked() ? scTellNoNetwork() : undefined\n\t\t}\n\t\tfunction scTellNoNetwork() {\n            let messageObject = {", s_content)
        main = (out / "en" / "Skins" / "Embedded" / "EmbeddedMain.qml").read_text(encoding="utf-8")
        self.assertIn("function scServiceAsked() { return Date.now() - scAskedAt < 10000 }", main)
        self.assertIn("function onShowLostConnection() {\n\t\t\treturn", s_content)
        self.assertIn("isLoginVisible", s_content)
        self.assertIn("cancelLogoutSpinner", s_content)

        # Check SortMenu.qml & SortMenuDialog.qml
        sort_qml = out / "en" / "Skins" / "Embedded" / "Views" / "BrowseView" / "Components" / "SortMenu" / "SortMenu.qml"
        self.assertTrue(sort_qml.is_file(), f"{sort_qml} missing")
        sort_content = sort_qml.read_text(encoding="utf-8")
        self.assertIn("isStreamingProviderWithSort ||", sort_content)
        self.assertIn("readonly property bool isStreamingProviderWithSort: Boolean(collectionController && collectionController.isCurrentCollectionStreaming)", sort_content)
        self.assertIn("if (isStreamingProviderWithSort) return showPlayOrderRole ? [\"song\", \"bpm\", \"artist\", \"key\", \"rating\", \"length\", \"playOrder\"] : [\"song\", \"bpm\", \"artist\", \"key\", \"rating\", \"length\"]", sort_content)
        self.assertIn("scPostSortSettings()", sort_content)
        # #579: a sort is saved (an entry, the arrow, Engine saying that it sorted), never the value of a property: another list on show changes that.
        self.assertNotIn("onSortOrderChanged:", sort_content)
        self.assertIn("sortRow.sortRole = role\n                sortRow.sortOrder = sortOrder\n                if (collectionController.isCurrentCollectionStreaming) sortRow.scPostSortSettings()\n", sort_content)
        self.assertIn("dialog.sortRow = sortRow", sort_content)

        sort_dialog_qml = out / "en" / "Skins" / "Embedded" / "Views" / "BrowseView" / "Components" / "SortMenu" / "SortMenuDialog.qml"
        self.assertTrue(sort_dialog_qml.is_file(), f"{sort_dialog_qml} missing")
        dialog_content = sort_dialog_qml.read_text(encoding="utf-8")
        self.assertIn("property var sortRow: null", dialog_content)
        self.assertIn("if (sortRow && sortRow.isStreamingProviderWithSort) {\n                            sortRow.sortRole = cell.role\n                        }", dialog_content)

        # Check UIKit SortMenuDialog.qml & SortOrderButton.qml
        uikit_dialog = out / "en" / "Skins" / "UIKit" / "Elements" / "StatusBar" / "SortMenuDialog.qml"
        self.assertTrue(uikit_dialog.is_file(), f"{uikit_dialog} missing")
        uikit_dialog_content = uikit_dialog.read_text(encoding="utf-8")
        self.assertIn("cc.isCurrentCollectionStreaming", uikit_dialog_content)
        # #438 (QA): the dialog is destroyed 250 ms after it closes, so the request is root's (see below), not its own.
        self.assertNotIn("XMLHttpRequest", uikit_dialog_content)
        self.assertIn("Planck && Planck.librarianController", uikit_dialog_content)
        self.assertIn('root.scQueueSortSave(modelData.field, "", true)', uikit_dialog_content)
        self.assertTrue(uikit_dialog_content.index("root.scQueueSortSave(") < uikit_dialog_content.index("selectField"))  # 5.4.0: selectRole -> selectField

        uikit_order = out / "en" / "Skins" / "UIKit" / "Elements" / "StatusBar" / "SortOrderButton.qml"
        self.assertTrue(uikit_order.is_file(), f"{uikit_order} missing")
        uikit_order_content = uikit_order.read_text(encoding="utf-8")
        self.assertIn("cc.isCurrentCollectionStreaming", uikit_order_content)
        self.assertNotIn("XMLHttpRequest", uikit_order_content)
        self.assertIn("Planck && Planck.librarianController", uikit_order_content)
        self.assertIn('root.scQueueSortSave("", willBeAsc ? "asc" : "desc", true)', uikit_order_content)
        self.assertTrue(uikit_order_content.index("root.scQueueSortSave(") < uikit_order_content.index("toggleOrder"))

        # The one request both menus make: root's, asynchronous (a synchronous request would stop the GUI thread), and
        # sent with the client's write sequence.
        main_qml = out / "en" / "Skins" / "Embedded" / "EmbeddedMain.qml"
        self.assertTrue(main_qml.is_file(), f"{main_qml} missing")
        main_content = main_qml.read_text(encoding="utf-8")
        saver = main_content.split("function scFlushSortSave() {", 1)[1].split("function scReloadStreamList(", 1)[0]
        self.assertIn('x.open("POST", "http://127.0.0.1:8080/v1/enginex/ui", true)', saver)
        self.assertNotIn(', false)', saver.split('x.open(', 1)[1].split('\n', 1)[0])
        self.assertIn("X-UI-Write-Seq", saver)
        self.assertIn("seq !== scSaveSeq", saver)
        self.assertIn("Qt.callLater(scFlushSortSave)", main_content)


if __name__ == "__main__":
    unittest.main()
