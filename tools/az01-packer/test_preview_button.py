"""The headphones of a track row (PreviewButton.qml): stock starts a preview on the screen thread, which stands still while an MP3 is read
from a slow or busy stick, and takes a second tap made meanwhile as a stop, so nothing is heard. These tests run the button of the built
pack (its own functions, in Node) against a small model of Engine's preview controller, on the stock file and on ours.

The sound itself is measured by preview-sound-sandbox.sh."""
import json
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

import packs_once
from test_ui_mod import BUILD_PACKS, LAB, needs_stock_qml

NAME = "Skins/Embedded/Items/PreviewButton/PreviewButton.qml"
QRC = LAB / "5.4.0" / "qrc"

MODEL = r"""
const assert = require('node:assert/strict');
let now = 1000, sent = [], heard = [], starts = 0, frozen = 0, online = true;
const Date = { now: () => now };
class XMLHttpRequest {
    open(m, url) { this.url = m + ' ' + url; this.readyState = 1 }
    setRequestHeader() {}
    send(body) { this.body = JSON.parse(body); if (!online) return this.finish(0); sent.push(this) }
    abort() { this.aborted = true; sent = sent.filter(x => x !== this) }
    finish(status) { sent = sent.filter(x => x !== this); this.readyState = 4; this.status = status; inMemory.add(this.body.path); this.onreadystatechange() }
}
XMLHttpRequest.DONE = 4;
const root = { scRequest: () => new XMLHttpRequest() }; // the build puts the pack's helper in
const inMemory = new Set(), slow = 6000;
const rows = ['a.mp3', 'b.mp3'].map((n, index) => ({ index, absolutePath: 'file:///media/STICK/' + n, isCurrentRow: false, isSelectedRow: false, forceActiveFocus() {} }));
const trackList = { songEditMode: false, stopPreviewingOnOverlayChanged: true, visible: true };
// Engine: stop clears the path at once; toggle stops the track that previews, or opens the selected one on this very thread.
const previewController = {
    currentPath: '', coming: false, get isPlaying() { return this.currentPath !== '' && !this.coming },
    stopPreview() { if (this.currentPath) heard.push(['stop', now]); this.currentPath = ''; this.coming = false },
    togglePreview() {
        const r = rows.find(r => r.isCurrentRow), p = r.absolutePath.replace('file://', '');
        if (this.currentPath === p) return this.stopPreview();
        starts++;
        if (!p.startsWith('/')) { this.currentPath = p; this.coming = true; return } // fetched meanwhile, heard later
        if (!inMemory.has(p)) { now += slow; frozen += slow; inMemory.add(p) }
        this.currentPath = p; heard.push([p, now]);
        for (const b of buttons) b.listening();
    },
    arrives() { this.coming = false; heard.push([this.currentPath, now]); for (const b of buttons) b.listening() },
};
const trackListView = { set currentRowIndex(i) {
    if (rows[i].isCurrentRow) return;
    for (const r of rows) r.isCurrentRow = r.isSelectedRow = r.index === i;
    if (previewController.isPlaying) buttons[i].listening(); // for a moment the new row is current and the old track still plays
    previewController.stopPreview();
    for (const b of buttons) b.changed();
} };
function button(row) {
    let scRead = null, scDeafUntil = 0, scAsked = 0;
    const isListening = () => previewController.isPlaying && row.isCurrentRow;
    const visible = true;
    @FUNCTIONS@
    const scWanted = () => row.isCurrentRow && row.isSelectedRow && !trackList.songEditMode;
    return { pressed, listening() { @LISTENING@ }, changed() { if (typeof scForget === 'function' && !scWanted()) scForget() }, forget() { if (typeof scForget === 'function') scForget() } };
}
const buttons = rows.map(button);
const tap = i => buttons[i].pressed();
const read = () => { const x = sent[0]; if (x) x.finish(200) };
"""


def functions(text):
    """The button's functions, as they are in the file."""
    out = []
    for m in re.finditer(r"^    function (\w+)\([^)]*\) \{", text, re.M):
        end = text.index("\n    }\n", m.start()) + 7
        out.append(text[m.start():end])
    # A binding is a value in QML: here it is asked for.
    return "\n".join(out).replace("!scWanted", "!scWanted()")


@needs_stock_qml
@unittest.skipUnless(shutil.which("node"), "Node is required")
class PreviewButtonTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        with tempfile.TemporaryDirectory(prefix="preview-button-") as tmp:
            built = packs_once.run(["python3", str(BUILD_PACKS), "--qrc", str(QRC), "--out", tmp + "/packs"], capture_output=True, text=True)
            assert built.returncode == 0, built.stderr
            ours = Path(tmp, "packs/en", NAME)
            cls.stock = (QRC / NAME).read_text(encoding="utf-8")
            cls.ours = ours.read_text(encoding="utf-8") if ours.is_file() else cls.stock

    def run_js(self, text, steps):
        on = re.search(r"^    onIsListeningChanged: (.*)$", text, re.M)
        model = MODEL.replace("@FUNCTIONS@", functions(text)).replace("@LISTENING@", on.group(1).replace("isListening", "isListening()") if on else "")
        r = subprocess.run(["node", "-"], input=model + steps, capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr[-1500:])

    IMPATIENT = """
        tap(0); now += 500; tap(0); read(); now += 2000;
        assert.equal(previewController.currentPath, '/media/STICK/a.mp3', 'nothing is heard: ' + JSON.stringify(heard));
    """

    def test_the_model_shows_stocks_fault(self):
        with self.assertRaisesRegex(AssertionError, "nothing is heard"):
            self.run_js(self.stock, self.IMPATIENT)

    def test_a_second_tap_while_the_track_is_read_does_not_stop_it(self):
        self.run_js(self.ours, self.IMPATIENT)

    def test_the_screen_thread_does_not_wait_for_the_stick(self):
        self.run_js(self.ours, """
            tap(0); assert.equal(frozen, 0); assert.equal(starts, 0);
            assert.ok(/^POST http:..127[.]0[.]1[.][0-9]+:8080.v1.enginex.preview.read$/.test(sent[0].url), sent[0].url); // an address of its own
            assert.deepEqual(sent[0].body, { path: '/media/STICK/a.mp3' });
            read(); assert.equal(starts, 1); assert.equal(frozen, 0);
            now += 5000; tap(0); assert.equal(previewController.currentPath, '', 'a tap on the track that is heard stops it, as in stock');
            tap(0); read(); assert.equal(starts, 2, 'and the next one starts it again');
        """)

    def test_a_tap_on_another_track_goes_there(self):
        self.run_js(self.ours, """
            tap(0); const first = sent[0]; now += 200; tap(1);
            assert.equal(first.aborted, true); assert.equal(sent.length, 1);
            first.readyState = 4; first.onreadystatechange(); assert.equal(starts, 0, 'an answer that comes late starts nothing');
            read(); assert.equal(previewController.currentPath, '/media/STICK/b.mp3'); assert.equal(starts, 1);
            now += 3000; tap(0); assert.equal(previewController.currentPath, '', 'the old one is silent at once'); read();
            assert.equal(previewController.currentPath, '/media/STICK/a.mp3');
            for (let i = 1; i < 6; i++) { now += 3000; tap(i % 2); read(); assert.equal(previewController.currentPath, '/media/STICK/' + 'ab'[i % 2] + '.mp3', 'round ' + i) }
        """)

    def test_what_ends_a_preview_ends_the_waiting(self):
        self.run_js(self.ours, """
            tap(0); trackListView.currentRowIndex = 1; read(); assert.equal(starts, 0, 'the encoder moved on');
            tap(0); trackList.songEditMode = true; buttons[0].changed(); read(); assert.equal(starts, 0, 'the list is being edited'); trackList.songEditMode = false;
            tap(0); buttons[0].forget(); read(); assert.equal(starts, 0, 'another screen opened');
            tap(0); const x = sent[0]; rows[0].absolutePath = 'file:///media/STICK/other.mp3'; x.finish(200); assert.equal(starts, 0, 'the row holds another track now');
        """)

    def test_a_reader_that_never_answers_does_not_silence_the_row(self):
        """stream-sync takes the request and hangs: after 15 s a tap is stock's start, and a late answer does nothing more."""
        self.run_js(self.ours, """
            tap(0); const x = sent[0]; now += 14000; tap(0); assert.equal(starts, 0, 'a slow stick is still waited for');
            now += 2000; tap(0); assert.equal(starts, 1, 'the row stays silent'); assert.equal(x.aborted, true);
            assert.equal(previewController.currentPath, '/media/STICK/a.mp3');
            x.readyState = 4; x.onreadystatechange(); assert.equal(starts, 1); assert.equal(previewController.currentPath, '/media/STICK/a.mp3');
        """)

    def test_a_stick_that_is_ejected_meanwhile_is_not_opened(self):
        self.run_js(self.ours, """
            tap(0); const x = sent[0]; x.responseText = '{"ejecting":true,"ok":false}\\n'; x.finish(200); assert.equal(starts, 0, 'Engine opens a file on the stick it ejects');
            tap(0); const y = sent[0]; y.responseText = '{"ejecting":false,"ok":true}\\n'; y.finish(200); assert.equal(starts, 1, 'after an Eject that failed the row plays');
        """)

    def test_a_tap_just_as_a_long_awaited_sound_begins_is_no_stop(self):
        self.run_js(self.ours, """
            tap(0); now += 3000; read(); now += 100; tap(0); assert.notEqual(previewController.currentPath, '');
            now += 400; tap(0); assert.equal(previewController.currentPath, '', 'a later one is');
            tap(0); now += 20; read(); now += 100; tap(0); assert.equal(previewController.currentPath, '', 'and so is a quick one after a quick start');
        """)

    def test_without_stream_sync_and_for_a_streamed_row_it_is_stocks_start(self):
        self.run_js(self.ours, """
            online = false; tap(0); assert.equal(starts, 1); now += 1000; tap(0);
            online = true; rows[1].absolutePath = 'streaming://TIDAL/Track/1'; tap(1); assert.equal(starts, 2); assert.equal(sent.length, 0);
        """)

    FETCHED = """
        rows[0].absolutePath = 'net://player/track.mp3'; tap(0); now += 900; tap(0); now += 600;
        assert.equal(previewController.currentPath, 'net://player/track.mp3', 'given up while it is fetched');
    """

    def test_a_second_tap_while_a_service_or_another_player_sends_the_track_does_not_stop_it(self):
        with self.assertRaisesRegex(AssertionError, "given up while it is fetched"):
            self.run_js(self.stock, self.FETCHED)
        self.run_js(self.ours, self.FETCHED + """
            previewController.arrives(); now += 100; tap(0); assert.equal(previewController.isPlaying, true);
            now += 1000; tap(0); assert.equal(previewController.currentPath, '', 'once it is heard a tap stops it');
            tap(0); now += 16000; tap(0); assert.equal(previewController.currentPath, '', 'one that never comes can be given up');
            tap(0); tap(1); assert.equal(previewController.currentPath, ''); read(); assert.equal(previewController.currentPath, '/media/STICK/b.mp3');
        """)

    def test_names_with_signs_reach_the_reader(self):
        self.run_js(self.ours, """
            rows[0].absolutePath = 'file:///media/STICK/100%25%20%C3%A9.mp3'; tap(0); assert.equal(sent[0].body.path, '/media/STICK/100% \\u00e9.mp3');
            tap(1); rows[0].absolutePath = '/media/STICK/50%25.mp3'; tap(0); assert.equal(sent[0].body.path, '/media/STICK/50%25.mp3');
        """)

    def test_the_headphones_light_up_at_once(self):
        self.assertIn("color: isListening || scRead || row.isCurrentRow && previewController.currentPath ? Style.active01Color", self.ours)
        self.assertTrue(self.ours.startswith("import QtQuick 2.12\n"), "with 2.0 Engine refuses Connections.enabled and starts without a screen")
        for line in ("onScWantedChanged: if (!scWanted) scForget()", "function onCurrentOverlayChanged() { scForget() }", "Component.onDestruction: scForget()",
                     "readonly property bool scWanted: visible && row.isCurrentRow && row.isSelectedRow && !trackList.songEditMode"):
            self.assertIn(line, self.ours)


if __name__ == "__main__":
    unittest.main()
