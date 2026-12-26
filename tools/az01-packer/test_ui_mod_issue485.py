import importlib.util
import subprocess
import sys
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
BUILD_PACKS = REPO / "tools/ui-mod/build_packs.py"
sys.path.insert(0, str(REPO / "tools/az01-packer"))
import legacy_names

LAB = Path(legacy_names.LAB)
spec = importlib.util.spec_from_file_location("build_packs_issue485", BUILD_PACKS)
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)


class HotCueCommentsUITest(unittest.TestCase):
    def test_hot_cue_reply_is_bound_to_the_track_not_the_deck(self):
        rel = "Skins/Embedded/Items/TrackInfo.qml"
        code = next(new for _, new in bp.edits(False)[rel] if "function scCommitHotCue(" in new)
        helpers = code[code.index("    function scTranslatorString"):code.index("    function scCommitMetadata")]
        editor = code[code.index("    function scHotCueReadOnly"):code.index("    readonly property Component scHotCueDialog")]
        subprocess.run(["node", "-"], check=True, input=helpers + editor + r"""
const assert = require('node:assert/strict');
String.prototype.arg = function(v) { return this.replace(/%\d/, v); };
const root = {scT: x => x, openDialogComponent() {}}, scHotCueDialog = {};
const trackData = {infoFromDeck:true, deckIndex:1}, scMetadataEditable = true;
const scDeckTrackId = {translator:{value:42}}, scDeckTrackUri = {translator:{string:'file:///media/A/first.wav'}};
const scDeckTrackNetworkPath = {translator:{string:''}}, cue = {translator:{string:'first'}};
const Planck = {getProperty: name => {assert.equal(name, '/Engine/Deck1/Track/QuickCue1Name'); return cue;}};
let scHotCueNames = ['first'], scHotCueStatus = '', request;
class XMLHttpRequest {
    open() {} setRequestHeader() {} send(data) { this.body = JSON.parse(data); request = this; }
    finish(status) { this.status = status; this.responseText = '{}'; this.readyState = 4; this.onreadystatechange(); }
}
scOpenHotCue(0); scCommitHotCue(0, 'saved'); request.finish(200);
assert.equal(cue.translator.string, 'saved');
for (const status of [200, 403, 500]) {
    scDeckTrackUri.translator.string = 'file:///media/A/first.wav';
    scHotCueNames = ['saved'];
    scOpenHotCue(0); scCommitHotCue(0, 'late');
    assert.equal(request.body.drive, 'A');
    scDeckTrackUri.translator.string = 'file:///media/B/second.wav'; // same ID, different library
    scHotCueNames = ['second']; cue.translator.string = 'second';
    request.finish(status);
    assert.equal(cue.translator.string, 'second', 'late response overwrote the next track');
    assert.deepEqual(scHotCueNames, ['second']);
}
request = null;
scOpenHotCue(0); scDeckTrackId.translator.value++; scCommitHotCue(0, 'wrong');
assert.equal(request, null, 'track changed before Done');
""", text=True)

    def test_the_read_only_setting_alone_does_not_refuse_the_editor(self):
        # "Always read-only" mounts a rekordbox drive read-only and keeps its library on the deck,
        # which Engine takes for writable. The console refuses (403) what would reach a drive.
        rel = "Skins/Embedded/Items/TrackInfo.qml"
        code = next(new for _, new in bp.edits(False)[rel] if "function scCommitHotCue(" in new)
        helpers = code[code.index("    function scTranslatorString"):code.index("    function scCommitMetadata")]
        editor = code[code.index("    function scHotCueReadOnly"):code.index("    readonly property Component scHotCueDialog")]
        subprocess.run(["node", "-"], check=True, input=helpers + editor + r"""
const assert = require('node:assert/strict');
String.prototype.arg = function(v) { return this.replace(/%\d/, v); };
let opened = 0;
const root = {scT: x => x, openDialogComponent() { opened++; }, scReadOnlyMedia: 'always'}, scHotCueDialog = {};
const trackData = {infoFromDeck:true, deckIndex:1}, scMetadataEditable = true;
const scDeckTrackId = {translator:{value:42}}, scDeckTrackUri = {translator:{string:'file:///media/A/first.wav'}};
const scDeckTrackNetworkPath = {translator:{string:''}}, cue = {translator:{string:'first'}};
let writable = true;
const Planck = {getProperty: () => cue, librarianController: {
    isDeviceRegistered: () => true, isStreamingStorageCandidate: () => writable, devicesController: {}}};
let scHotCueNames = ['first'], scHotCueStatus = '', request = null;
class XMLHttpRequest {
    open() {} setRequestHeader() {} send(data) { this.body = JSON.parse(data); request = this; }
    finish(status) { this.status = status; this.responseText = '{}'; this.readyState = 4; this.onreadystatechange(); }
}
scOpenHotCue(0);
assert.equal(opened, 1, 'the editor did not open for a drive Engine can write');
scCommitHotCue(0, 'drop'); request.finish(200);
assert.equal(cue.translator.string, 'drop');
scOpenHotCue(0); scCommitHotCue(0, 'refused'); request.finish(403);
assert.equal(cue.translator.string, 'drop');
assert.equal(scHotCueStatus, 'Read-only media: hot cue comments cannot be saved');
writable = false; opened = 0; request = null; // Engine DJ's own drive, read-only
scOpenHotCue(0);
assert.equal(opened, 0);
assert.equal(request, null);
""", text=True)

    def test_track_info_patch_adds_on_deck_hot_cue_comment_editor(self):
        rel = "Skins/Embedded/Items/TrackInfo.qml"
        bases = [(name, LAB / sub / "qrc") for name, sub in (
            ("5.4.0", "5.4.0"),
            ("5.3.0", "5.3.0"),
            ("5.3.0-sclive4", "5.3.0-sclive4"),
            ("5.3.0-az04", "5.3.0-az04"),
        ) if (LAB / sub / "qrc" / rel).is_file()]
        if not bases:
            self.skipTest("UI bases are not available")
        for name, qrc in bases:
            with self.subTest(base=name):
                stock = (qrc / rel).read_text(encoding="utf-8")
                old_root = bp.ROOT
                try:
                    bp.ROOT = "Skins/Embedded/"
                    patched = stock
                    for old, new in bp.edits(False).get(rel, []):
                        patched = bp.patch(patched, old, new, rel)
                finally:
                    bp.ROOT = old_root
                self.assertIn("TrackInfo_HotCueCommentsTitle", patched)
                self.assertIn("TrackInfo_EditHotCue", patched)
                self.assertIn("scRefreshHotCues", patched)
                self.assertIn("QuickCue%2Exists", patched)
                self.assertIn("QuickCue%2Name", patched)
                self.assertIn("/v1/enginex/hotcues", patched)
                self.assertIn("scHotCueDialog", patched)
                self.assertIn("TextInputDialog", patched)
                self.assertNotIn("scHotCueDialog.field.", patched)
                self.assertIn("field.title: trackInfo.scHotCueDialogTitle", patched)
                self.assertIn("!trackInfo.scHotCueDialogOpen", patched)
                self.assertIn("scHotCueReadOnly", patched)
                self.assertIn("Read-only media: hot cue comments cannot be saved", patched)


if __name__ == "__main__":
    unittest.main()
