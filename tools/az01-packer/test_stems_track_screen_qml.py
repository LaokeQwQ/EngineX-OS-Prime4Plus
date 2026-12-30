"""Delete Stems on the screen that opens when a track in the list is held (#545), and the line there that says what made them (discussion 554).

It stood only in the Stems list, behind a swipe to the left that nobody found. The button is there for a track whose Stems are on a drive of this
player and for no other; what it does is the swipe's own way (scReRoute): ask, check the decks, remove the Stems of this one track.
"""
import json
import re
import shutil
import subprocess
import unittest
from pathlib import Path

from test_stems_reanalyze_qml import FUNCS, PRELUDE, REPO, bp, legacy, present_functions  # noqa: E402  (puts tools/ui-mod on sys.path)

REL = "Skins/Embedded/Items/TrackInfo.qml"


def edits():
    return bp.edits(False)[REL]


def block(marker):
    found = [new for _, new in edits() if marker in new]
    assert found, f"{marker} is not in the pack"
    return found[0]


def function(name):
    src = block(f"function {name}(")
    start = src.index(f"function {name}(")
    depth = 0
    for i in range(src.index("{", start), len(src)):
        depth += {"{": 1, "}": -1}.get(src[i], 0)
        if depth == 0:
            return src[start:i + 1]
    raise AssertionError(name)


def tap():
    src = block('objectName: "TrackInfo_DeleteStems"')
    body = re.search(r"onClicked: \{\n(.*?)\n {28}\}", src, re.S)
    assert body, "the button has no tap"
    return body.group(1)


# The official list model: data(index, role). A role nobody asked for in these tests answers undefined, as Engine does.
MODEL = r"""
const AbstractCollectionModel = {Stems: 1, TrackId: 2, ProviderName: 3, IsStreamingTrack: 4};
let showTrackInfoFromList = true, showTrackInfoFromDeck = false;
Planck.librarianController.devicesController = {isCurrentDeviceNetworkDrive: false};
const rows = [
  {1: 3, 2: 42, 3: '', 4: false},
  {1: 0, 2: 43, 3: '', 4: false},
  {1: 1, 2: 44, 3: '', 4: false},
  {1: 2, 2: 45, 3: '', 4: false},
  {1: 3, 2: 46, 3: 'TIDAL', 4: true},
  {1: 3, 2: 47, 3: '', 4: true},
  {1: 3, 2: 0, 3: '', 4: false},
  {},
];
let collectionModel = {data: (index, role) => rows[index.row][role]};
const at = r => scStemsTrackAt({row: r});
"""


@unittest.skipUnless(shutil.which("node"), "Node is required")
class DeleteStemsOnTrackScreenTest(unittest.TestCase):
    def js(self, body):
        script = PRELUDE + MODEL + function("scStemsTrackAt") + "\n" + present_functions(FUNCS) + "\n" + body
        res = subprocess.run(["node", "-"], input=script, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_only_a_track_with_finished_stems_on_a_drive_has_the_button(self):
        self.js(r"""
assert.equal(at(0), 42);
for (const r of [1, 2, 3]) assert.equal(at(r), null, 'no Stems, waiting or being made: row ' + r);
for (const r of [4, 5]) assert.equal(at(r), null, 'streamed: row ' + r);
for (const r of [6, 7]) assert.equal(at(r), null, 'no track of a library: row ' + r);
for (const none of [null, undefined]) assert.equal(scStemsTrackAt(none), null);
""")

    def test_a_deck_s_own_info_a_network_drive_and_a_list_without_a_model_have_none(self):
        self.js(r"""
showTrackInfoFromList = false; assert.equal(at(0), null);
showTrackInfoFromList = true; showTrackInfoFromDeck = true; assert.equal(at(0), null);
showTrackInfoFromDeck = false; assert.equal(at(0), 42);
Planck.librarianController.devicesController.isCurrentDeviceNetworkDrive = true; assert.equal(at(0), null);
Planck.librarianController.devicesController.isCurrentDeviceNetworkDrive = false; assert.equal(at(0), 42);
collectionModel = null; assert.equal(at(0), null);
""")

    def test_the_tap_asks_first_and_then_removes_the_stems_of_this_one_track(self):
        self.js("root.scReRoute = (row, base, render) => scReRoute(row, base, render);\n"
                "const trackInfo = {get scStemsTrack() { return at(0); }};\n"
                "const press = () => {\n" + tap() + "\n};\n" + r"""
press();
assert.deepEqual(log, [], 'something was removed before the question was answered');
const ask = prompts[prompts.length - 1];
assert.equal(ask.msg.title, 'Delete Stems?');
ask.cb(Prompt.RejectRole);
assert.deepEqual(log, []);
press();
prompts[prompts.length - 1].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']], 'and nothing is analyzed again');
""")

    def test_the_button_goes_when_the_list_says_that_the_stems_are_gone(self):
        src = block("property var scStemsTrack: null")
        changed = re.search(r"function onDataChanged\(\) \{ (.*?) \}\n", src).group(1)
        opened = re.search(r"onCurrentModelIndexChanged: (.*?)\n", src).group(1)
        self.assertIn("target: trackInfo.visible ? trackInfo.collectionModel : null", src)  # nothing to do for a screen that is closed
        self.js("const currentModelIndex = {row: 0}, trackInfo = {scStemsTrackAt, currentModelIndex, scStemsTrack: null};\nlet scStemsTrack = null;\n"
                + opened + "\nassert.equal(scStemsTrack, 42);\nrows[0][1] = 0;\n" + changed + "\nassert.equal(trackInfo.scStemsTrack, null);\n")

    def test_a_track_on_a_deck_is_refused_with_a_reason(self):
        self.js("root.scReRoute = (row, base, render) => scReRoute(row, base, render);\n"
                "const trackInfo = {scStemsTrack: 42};\n"
                "decks[2] = {loaded: true, loading: false, uri: rowUri, id: '42'};\n"
                "const press = () => {\n" + tap() + "\n};\n" + r"""
press();
assert.deepEqual(log, []);
assert.deepEqual(notices(), ['This track is loaded on a deck. Eject it from every deck before deleting its Stems.']);
""")

    def test_the_words_are_there_in_every_language(self):
        lines = (REPO / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines()
        row = next(line.split("\t") for line in lines if line.startswith("Delete Stems\t"))
        self.assertTrue(all(cell.strip() for cell in row), row)


# Discussion 554: what made the shown song's Stems and how good they are. The service's answers (stems/sources) as the lists have them, by library and number.
MADE = r"""
const assert = require('node:assert/strict');
const AbstractCollectionModel = {Stems: 1, TrackId: 2, ProviderName: 3, IsStreamingTrack: 4, AbsolutePath: 5};
const LIB = 'c7ed0ecb-1412-4b5a-b106-7b4214ea4b0c', UNIT = '0d5b9a3c-6a51-4f2e-9e0f-5a7f1e5b2c11', SLOT = 281474976710656;
let visible = true, showTrackInfoFromList = true, showTrackInfoFromDeck = false, currentModelIndex = {row: 0};
let scStemsTrack = null, scStemsStream = '', scStemsCopy = null, scStemsHeld = null, scStemsFile = '';
let scDeckTrackNetworkPath = null, folder = false;
const currentCollectionController = {get isCurrentCollectionFileSystem() { return folder; }};
const Planck = {librarianController: {devicesController: {isCurrentDeviceNetworkDrive: false}}};
const rows = [{1: 3, 2: SLOT + 8, 3: '', 4: false, 5: '/media/KDATA/a.mp3'}, {1: 0, 2: SLOT + 9, 3: '', 4: false, 5: '/media/KDATA/b.mp3'}, {1: 0, 2: SLOT + 9, 3: 'TIDAL', 4: true}];
let collectionModel = {data: (index, role) => rows[index.row][role]};
let scStemSrcVer = 3, scStemMade = null;
const scStemSrc = {[LIB]: {8: 'htdemucs:htdemucs_ft', 9: 'htdemucs', 10: 'desktop'}, [UNIT]: {21: 'hpss', 22: 'stock', 23: 'engine', 24: 'htdemucs:mdx_extra'}};
const scT = s => s;
const scStemSrcTag = uid => String((uid >= SLOT ? scStemSrc[LIB][uid - SLOT] : scStemSrc[UNIT][uid]) || '');
const scStemByComputer = uid => !!scStemMade && !!scStemMade[uid - SLOT];
"""
WORDS = {"htdemucs": "HTDemucs, standard quality", "htdemucs:htdemucs_ft": "HTDemucs, high quality", "hpss": "Deck, basic quality (HPSS)", "engine": "Official (Engine)", "stock": "Deck",
         "desktop": "Engine DJ Desktop"}


@unittest.skipUnless(shutil.which("node"), "Node is required")
class WhatMadeTheStemsTest(unittest.TestCase):
    def js(self, body):
        here = "\n".join(function(f) for f in ("scTranslatorString", "scStemsFileAt", "scStemsFileAsk", "scStemsTagAt"))
        script = (MADE + present_functions(["scStemSrcName", "scStemSrcOf", "scStemSrcWords"]) + "\nconst root = {scStemSrcTag, scStemSrcOf, scStemSrcWords, scStemByComputer, "
                  "get scStemMade() { return scStemMade; }};\n" + here + "\nconst says = () => root.scStemSrcWords(scStemsTagAt(currentModelIndex));\n" + body)
        res = subprocess.run(["node", "-"], input=script, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_the_words_say_what_made_them_and_how_good_they_are(self):
        self.js("".join(f"assert.equal(scStemSrcWords({json.dumps(tag)}), {json.dumps(words)});\n" for tag, words in WORDS.items()) + r"""
assert.equal(scStemSrcWords('htdemucs:mdx_extra'), 'HTDemucs mdx_extra', 'a model of its own');
for (const none of ['', null, undefined, 'toString', 'something']) assert.equal(scStemSrcWords(none), '');
""")

    def test_every_word_is_there_in_every_language(self):
        lines = (REPO / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines()
        rows = {line.split("\t")[0]: line.split("\t") for line in lines}
        for words in [*WORDS.values(), "Stems"]:
            self.assertEqual(len(rows[words]), 4, words)
            self.assertTrue(all(cell.strip() for cell in rows[words]), words)

    def test_a_row_of_a_list_says_it_and_one_whose_maker_nobody_knows_yet_says_nothing(self):
        self.js(r"""
assert.equal(says(), '', 'no Stems, or not known yet');
scStemsTrack = SLOT + 8; assert.equal(says(), 'HTDemucs, high quality');
scStemsTrack = SLOT + 10; assert.equal(says(), 'Engine DJ Desktop', 'the lists show no word for these');
scStemsTrack = SLOT + 77; assert.equal(says(), '', 'the drive is still being looked through');
""")

    def test_stems_that_a_computer_made_meanwhile_count_before_engine_knows_them(self):
        self.js(r"""
currentModelIndex = {row: 1}; assert.equal(says(), '');
scStemMade = {9: true}; assert.equal(says(), 'HTDemucs, standard quality');
currentModelIndex = {row: 2}; assert.equal(says(), '', 'a streamed row has another number');
currentModelIndex = {row: 1}; Planck.librarianController.devicesController.isCurrentDeviceNetworkDrive = true; assert.equal(says(), '', 'the drive of another player');
""")

    def test_the_label_uses_the_exact_number_from_a_reinserted_drive(self):
        from test_song_numbers_qml import DECK, function as root_function
        names = ("scExactId", "scExactKeep", "scExactUri", "scExactParts", "scExactAddress", "scReParse",
                 "scFirstAnswer", "scSlotSongs", "scStemSlot", "scStemSrcTag", "scStemByComputer",
                 "scStemSrcOf", "scStemSrcName", "scStemSrcWords")
        hooks = [root_function(name) for name in names]
        self.assertTrue(all(hooks))
        tag = function("scStemsTagAt")
        pin = function("scStemsPinAsk")
        self.assertNotIn("scExactId", tag)
        self.assertIn("scExactId", pin)
        src = block("property var scStemsTrack: null")
        for marker in ("function onCurrentModelIndexChanged()", "function onCollectionModelChanged()", "function onVisibleChanged()"):
            self.assertIn("scStemsPin = null", src[src.index(marker):src.index(marker) + 500])
        self.assertIn("scStemsStreamSoon.start(); trackInfo.scStemsPin = null; scStemsPinSoon.restart()", src)
        script = DECK + "\n".join(hooks) + "\n" + tag + "\n" + pin + "\n" + r"""
const scT = s => s;
const AbstractCollectionModel = {TrackId: 1, ProviderName: 2, IsStreamingTrack: 3};
const showTrackInfoFromList = true, showTrackInfoFromDeck = false;
Planck.librarianController.devicesController = {isCurrentDeviceNetworkDrive: false};
const collectionModel = {data: (index, role) => role === AbstractCollectionModel.TrackId ? Number(list[index.row]) : undefined};
let visible = true, exactCalls = 0;
const root = {scExactId: (...a) => { exactCalls++; return scExactId(...a); }, scReParse, scStemSrcTag, scStemByComputer, scStemSrcOf,
    get scStemMade() { return scStemMade; }};
const currentCollectionController = controller;
let scStemsFile = '', scStemsStream = '', scStemsTrack = null, scStemsPin = null;
const info = {row: 0};
let currentModelIndex = info;
scStemSrcVer = 1;
scStemSrc[UUID.usb] = {7: 'htdemucs:htdemucs_ft', 8: 'desktop'};
const label = () => scStemSrcWords(scStemsTagAt(info));
for (const slot of [4, 32]) {
    drives = {[slot]: {name: 'USB', uuid: UUID.usb, songs: new Set([7, 8])}};
    list = [exact(slot, 7), exact(slot, 8)];
    selected = [controller.collectionModel.index(1, 0)];
    if (slot === 32) assert.equal(Number(list[0]), Number(list[1]), 'Engine supplies the rounded neighbour');
    scStemsTrack = Number(list[0]);
    scStemsPinAsk();
    assert.equal(exactCalls, slot === 32 ? 1 : 0, 'exact lookup only for high IDs');
    const beforeLabel = exactCalls;
    assert.equal(label(), 'HTDemucs, high quality', 'exact Stems maker of the list song, slot ' + slot);
    assert.equal(exactCalls, beforeLabel, 'binding must not perform exact lookup');
    assert.deepEqual(selected.map(i => i.row), [1], 'leave the selection unchanged');
    scStemsTrack = null;
    scStemMade = {[UUID.usb]: {7: true}};
    assert.equal(label(), 'HTDemucs, high quality', 'exact Stems maker before Engine updates the row, slot ' + slot);
    scStemMade = {[UUID.usb]: {8: true}};
    assert.equal(label(), '', 'do not borrow the neighbour’s computer Stems');
    assert.equal(exactCalls, beforeLabel, 'computer Stems binding must not perform exact lookup');
}
selectionFails = true;
scStemsPinAsk();
scStemsTrack = Number(list[0]);
assert.equal(scStemsPin, null, 'failed exact lookup clears the pin');
assert.equal(label(), '', 'unknown exact number is refused even with a known neighbour');
visible = false; exactCalls = 0; scStemsPinAsk(); assert.equal(exactCalls, 0);
visible = true; Planck.librarianController.devicesController.isCurrentDeviceNetworkDrive = true; scStemsPinAsk(); assert.equal(exactCalls, 0);
Planck.librarianController.devicesController.isCurrentDeviceNetworkDrive = false; controller.isCurrentCollectionFileSystem = true; scStemsPinAsk(); assert.equal(exactCalls, 0);
controller.isCurrentCollectionFileSystem = false; collectionModel.data = () => 'TIDAL'; scStemsPinAsk(); assert.equal(exactCalls, 0);
"""
        res = subprocess.run(["node", "-"], input=script, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_a_streamed_song_says_what_made_those_of_its_copy(self):
        self.js(r"""
currentModelIndex = {row: 2}; scStemsStream = 'streaming://TIDAL/Track/1'; assert.equal(says(), '');
scStemsCopy = {trackId: 21, uuid: UNIT, onDeck: false}; assert.equal(says(), 'Deck, basic quality (HPSS)');
scStemsStream = ''; assert.equal(says(), '', 'another song is shown now');
""")
        ask = function("scStemsStreamAsk")
        self.assertIn("trackInfo.scStemsCopy = copy", ask)
        self.assertLess(ask.index("trackInfo.scStemsCopy = copy"), ask.index("trackInfo.scStemsStream = copy"))

    def test_the_song_on_a_deck_and_a_row_of_the_folder_view_are_asked_for_by_their_file(self):
        self.js(r"""
const asked = [];
let reply = [200, JSON.stringify({trackId: 8, uuid: LIB, stems: true})], held = null, again = 0;
globalThis.XMLHttpRequest = class { open(m, u) { this.url = u; } send() { asked.push(this.url); held = this; } };
const answer = () => { held.readyState = 4; [held.status, held.responseText] = reply; held.onreadystatechange(); };
const scStemsFileSoon = {restart() { again++; }, stop() {}};
const trackInfo = {get scStemsFile() { return scStemsFile; }, set scStemsHeld(v) { scStemsHeld = v; }};
const ASK = 'http://127.0.0.1:8080/v1/enginex/stems/track-id?';
const open = () => { scStemsFile = scStemsFileAt(currentModelIndex); scStemsHeld = null; scStemsFileAsk(); };
open(); assert.deepEqual(asked, [], 'a row of a playlist has a number');
const net = 'net://4f0f6d3e-1111-4a4a-8b8b-000000000001/KDATA (USB 2)/Contents/A & B/100% #1 Ü.mp3';
showTrackInfoFromDeck = true; showTrackInfoFromList = false; scDeckTrackNetworkPath = {translator: {string: net}};
open(); assert.deepEqual(asked, [ASK + 'net=' + encodeURIComponent(net)]);
assert.equal(says(), '', 'before the answer');
answer(); assert.equal(says(), 'HTDemucs, high quality');
reply = [200, JSON.stringify({trackId: 9, uuid: LIB})]; open(); answer(); assert.equal(says(), '', 'a song without Stems');
reply = [404, 'not found']; open(); answer(); assert.equal(says(), '', "another player's drive");
reply = [200, 'junk']; open(); answer(); assert.equal(says(), '');
// Engine holds its library: what is known stays, and it is asked again.
reply = [200, JSON.stringify({trackId: 22, uuid: UNIT.toUpperCase(), stems: true})]; open(); answer(); assert.equal(says(), 'Deck');
reply = [503, '{"error":"busy"}']; scStemsFileAsk(); assert.equal(again, 0); answer(); assert.equal(again, 1); assert.equal(says(), 'Deck');
// The deck has another song by the time the answer comes.
open(); scStemsFile = 'net=another'; scStemsHeld = null; reply = [200, JSON.stringify({trackId: 8, uuid: LIB, stems: true})]; answer(); assert.equal(scStemsHeld, null);
scDeckTrackNetworkPath = {translator: {string: 'streaming://TIDAL/Track/5'}}; const before = asked.length; open(); assert.equal(asked.length, before, 'a stream is no file');
showTrackInfoFromDeck = false; showTrackInfoFromList = true; folder = true;
open(); assert.equal(asked.pop(), ASK + 'path=' + encodeURIComponent('/media/KDATA/a.mp3')); answer(); assert.equal(says(), 'HTDemucs, high quality');
""")

    def test_it_is_read_again_when_the_service_knows_more_and_does_not_ask_the_switch_of_the_lists(self):
        src = block("readonly property string scStemsMade:")
        made = re.search(r"readonly property string scStemsMade: \{\n(.*?)\n    \}", src, re.S).group(1)
        for part in ("root.scStemSrcVer", "root.scStemSrc,", "root.scStemMade", "scStemsHeld", "scStemsCopy", "scStemsTrack", "visible ?"):
            self.assertIn(part, made)
        self.assertIn("function onScStemSrcVerChanged() { trackInfo.scStemsFileAsk() }", src)
        for f in ("scStemsTagAt", "scStemsFileAt", "scStemsFileAsk"):
            self.assertNotIn("scShowStemsSource", function(f))
        self.assertNotIn("scShowStemsSource", made)
        self.assertTrue(any("stems/track-id" in group for group in bp.WAITING))  # the library can be held: an address of its own


class WhatMadeTheStemsPlaceTest(unittest.TestCase):
    def test_it_has_a_line_of_its_own_under_the_hot_cues_and_over_the_rating(self):
        src = block('objectName: "TrackInfo_StemsMade"')
        cues = src[:src.index('objectName: "TrackInfo_StemsMade"')]
        line = src[src.index('objectName: "TrackInfo_StemsMade"'):]
        self.assertIn("bottom: parent.bottom", line[:line.index("spacing:")])
        self.assertIn("Layout.preferredHeight: trackInfo.isPortrait ? 380 : 248", src)
        high = re.search(r"height: trackInfo\.isPortrait \? (\d+) : (\d+)", cues[cues.index('objectName: "TrackInfo_HotCue"'):])
        wide = re.search(r"columns: trackInfo\.isPortrait \? (\d) : (\d)", cues)
        for room, height, columns in ((380, int(high[1]), int(wide[1])), (248, int(high[2]), int(wide[2]))):
            lines = 8 // columns
            taken = 8 + 24 + 8 + lines * height + (lines - 1) * 8  # the title, and the cues' own rows
            self.assertGreaterEqual(room - taken, 36, "the line runs into the hot cue comments of a deck")
            self.assertGreaterEqual(height, 6 + 19 + 2 + 30, "the comment of a hot cue hangs out of its box")


class DeleteStemsOnTrackScreenPlaceTest(unittest.TestCase):
    def test_it_stands_beside_the_rating_of_the_official_screen(self):
        bases = [p for p in (Path(legacy.LAB) / b / "qrc" / REL for b in ("5.4.0", "5.3.0")) if p.is_file()]
        if not bases:
            self.skipTest("UI bases are not available")
        for base in bases:
            with self.subTest(base=str(base.relative_to(legacy.LAB))):
                patched = base.read_text(encoding="utf-8")
                for old, new in edits():
                    patched = bp.patch(patched, old, new, REL)
                bottom = patched.index("id: bottomContent")
                button = patched.index('objectName: "TrackInfo_DeleteStems"')
                self.assertLess(bottom, button)
                self.assertLess(button, patched.index("id: ratingBorder"))
                # It never covers the stars: the width it may take ends before the rating's own rectangle.
                self.assertIn("parent.width - ratingBorder.width - 40", patched[button:button + 700])

    def test_the_roles_exist_in_every_official_program(self):
        programs = [p for p in Path(legacy.LAB).glob("5.4.0/engine-5.4.0-*") if p.is_file()]
        if not programs:
            self.skipTest("the official programs are not available")
        roles = sorted(set(re.findall(r"role\.(\w+)", function("scStemsTrackAt"))))
        self.assertEqual(roles, ["IsStreamingTrack", "ProviderName", "Stems", "TrackId"])
        for program in programs:
            data = program.read_bytes()
            # The names of AbstractCollectionModel::Roles stand one after another in the program.
            at = data.index(b"\0Composer\0Remixer\0AlbumArt\0TrackId\0")
            names = data[at:at + 1200].split(b"\0")
            with self.subTest(program=program.name):
                self.assertEqual([r for r in roles if r.encode() not in names], [], json.dumps([n.decode("latin1") for n in names[:60]]))


if __name__ == "__main__":
    unittest.main()
