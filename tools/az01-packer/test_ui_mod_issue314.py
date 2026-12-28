import importlib.util
import subprocess
import sys
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
BUILD_PACKS = REPO / "tools/ui-mod/build_packs.py"
sys.path.insert(0, str(REPO / "tools/az01-packer"))
import legacy_names

LAB = legacy_names.lab_path()
spec = importlib.util.spec_from_file_location("build_packs_issue314", BUILD_PACKS)
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)


class TrackMetadataEditTest(unittest.TestCase):
    def test_open_metadata_binds_component_properties_without_touching_component_field(self):
        rel = "Skins/Embedded/Items/TrackInfo.qml"
        code = next(new for _, new in bp.edits(False)[rel] if "function scOpenMetadata(" in new)
        fn = code[code.index("    function scTranslatorString"):code.index("    readonly property Component scMetadataDialog")]
        subprocess.run(["node", "-"], check=True, input=fn + r"""
const assert = require('node:assert/strict');
String.prototype.arg = function(v) { return this.replace(/%\d/, v); };
const scMetadataEditable = true;
const trackData = {infoFromDeck: true, deckIndex: 1};
const scDeckTrackId = {translator: {value: 42}}, scDeckTrackUri = null, scDeckTrackNetworkPath = null;
let scEditMetadataTrack = "";
// Component instances in QML have no .field property; writing scMetadataDialog.field.* throws.
const scMetadataDialog = {};
let opened = null;
const root = {
    scT: x => x,
    openDialogComponent(c) { opened = c; }
};
let scEditField = "";
let scMetadataDialogTitle = "";
let scMetadataDialogLabel = "";
let scMetadataDialogText = "";
let scMetadataDialogOpen = false;
scOpenMetadata("Comment", "Warmup");
assert.equal(scEditField, "Comment");
assert.equal(scMetadataDialogTitle, "Edit Comment");
assert.equal(scMetadataDialogLabel, "Comment");
assert.equal(scMetadataDialogText, "Warmup");
assert.equal(scMetadataDialogOpen, true);
assert.equal(opened, scMetadataDialog);
""", text=True)

    def test_metadata_edit_is_bound_to_the_track_not_the_deck(self):
        # #520: with the keyboard working, the deck can load another song while it is open or before the reply arrives.
        rel = "Skins/Embedded/Items/TrackInfo.qml"
        code = next(new for _, new in bp.edits(False)[rel] if "function scOpenMetadata(" in new)
        fns = code[code.index("    function scTranslatorString"):code.index("    readonly property Component scMetadataDialog")]
        subprocess.run(["node", "-"], check=True, input=fns + r"""
const assert = require('node:assert/strict');
String.prototype.arg = function(v) { return this.replace(/%\d/, v); };
const root = {scT: x => x, openDialogComponent() {}}, scMetadataDialog = {};
const trackData = {infoFromDeck: true, deckIndex: 1}, scMetadataEditable = true;
const scDeckTrackId = {translator: {value: 42}}, scDeckTrackUri = {translator: {string: 'file:///media/A/first.wav'}};
const scDeckTrackNetworkPath = {translator: {string: ''}}, live = {translator: {string: 'old'}};
const Planck = {getProperty: name => { assert.equal(name, '/Engine/Deck1/Track/Comment'); return live; }};
let scEditField = '', scEditMetadataTrack = '', scMetadataStatus = '', scMetadataDialogOpen = false;
let scMetadataDialogTitle = '', scMetadataDialogLabel = '', scMetadataDialogText = '';
let scGenre = 'House', scComment = 'old', scLabel = 'L', request = null;
class XMLHttpRequest {
    open(method, url) { this.url = url; } setRequestHeader() {} send(data) { this.body = JSON.parse(data); request = this; }
    finish(status, reply) { this.status = status; this.responseText = JSON.stringify(reply || {}); this.readyState = 4; this.onreadystatechange(); }
}
// The same song: saved, and the reply is shown.
scOpenMetadata('Comment', scComment); scCommitMetadata(scEditField, 'Warmup');
assert.equal(live.translator.string, 'Warmup');
assert.equal(request.body.drive, 'A');
assert.equal(request.body.comment, 'Warmup');
assert.equal(request.body.genre, 'House');
request.finish(200, {genre: 'House', comment: 'Warmup', label: 'L'});
assert.equal(scComment, 'Warmup');
// A successful response must replace the optimistic edit with the server's values.
scOpenMetadata('Comment', scComment); scCommitMetadata(scEditField, 'draft');
request.finish(200, {genre: 'Disco', comment: 'saved', label: 'D', pending: true});
assert.deepEqual([scGenre, scComment, scLabel], ['Disco', 'saved', 'D']);
assert.equal(scMetadataStatus, 'Queued until the drive is inserted');
// The next song (same id on another drive) is loaded before the reply: its details stay.
for (const status of [200, 500]) {
    scDeckTrackUri.translator.string = 'file:///media/A/first.wav';
    scOpenMetadata('Comment', scComment); scCommitMetadata(scEditField, 'late');
    scDeckTrackUri.translator.string = 'file:///media/B/second.wav';
    scGenre = 'Techno'; scComment = 'second'; scLabel = 'M'; scMetadataStatus = '';
    request.finish(status, {genre: 'House', comment: 'late', label: 'L'});
    assert.deepEqual([scGenre, scComment, scLabel], ['Techno', 'second', 'M'], 'a late reply overwrote the next song');
    assert.equal(scMetadataStatus, '', 'a late reply changed the next song status');
}
// The next song is loaded while the keyboard is open: nothing is written, and the page says so.
scDeckTrackUri.translator.string = 'file:///media/A/first.wav';
scOpenMetadata('Comment', 'x');
scDeckTrackUri.translator.string = 'file:///media/B/second.wav';
request = null; live.translator.string = 'second'; scMetadataStatus = '';
scCommitMetadata(scEditField, 'wrong');
assert.equal(request, null, 'the edit went to the next song');
assert.equal(live.translator.string, 'second');
assert.equal(scMetadataStatus, 'Metadata edit was not saved');
""", text=True)

    def test_track_details_patch_uses_stock_text_dialog_and_deck_writeback(self):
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
                self.assertIn("TextInputDialog", patched)
                self.assertIn("/v1/enginex/track-metadata", patched)
                self.assertIn("TrackInfo_EditGenre", patched)
                self.assertIn("TrackInfo_EditLabel", patched)
                self.assertIn("TrackInfo_EditComment", patched)
                self.assertIn("TrackUri", patched)
                self.assertIn("TrackNetworkPath", patched)
                self.assertIn("stockEdit", patched)
                self.assertIn("/Track/${field}", patched)
                self.assertNotIn("scMetadataDialog.field.", patched)
                self.assertIn("field.title: trackInfo.scMetadataDialogTitle", patched)
                self.assertIn("field.label: trackInfo.scMetadataDialogLabel", patched)
                self.assertIn("field.text: trackInfo.scMetadataDialogText", patched)
                self.assertIn("field.placeholder: trackInfo.scMetadataDialogText", patched)
                self.assertIn("!trackInfo.scMetadataDialogOpen", patched)
                self.assertIn("Component.onDestruction: trackInfo.scMetadataDialogOpen = false", patched)


if __name__ == "__main__":
    unittest.main()
