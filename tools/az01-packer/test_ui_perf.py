"""Regression checks for the live dictionaries and non-shadow QML hot paths."""
import importlib.util
import json
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location("build_packs_perf", Path(__file__).resolve().parents[1] / "ui-mod/build_packs.py")
packs = importlib.util.module_from_spec(spec)
spec.loader.exec_module(packs)

_legacy_spec = importlib.util.spec_from_file_location("legacy_names_perf", Path(__file__).with_name("legacy_names.py"))
legacy = importlib.util.module_from_spec(_legacy_spec)
_legacy_spec.loader.exec_module(legacy)


class DictionaryTest(unittest.TestCase):
    def test_generated_languages_trace_only_one_dictionary(self):
        rows = packs.load_dict()
        dictionaries = packs.encoded_dicts(rows)
        original_entries = sum(len(json.loads(d)) for d in dictionaries.values())
        for lang in dictionaries:
            with self.subTest(lang=lang):
                generated = packs.render_language(packs.SERVICES_MAIN, lang, dictionaries)
                encoded = re.search(r"readonly property var scDicts: \((.+)\)", generated).group(1)
                data = json.loads(encoded)
                self.assertTrue(all(isinstance(value, str) for value in data.values()))
                selected = json.loads(data[lang])
                self.assertAlmostEqual(len(selected) / original_entries, 1 / len(packs.LANGUAGES))
                self.assertIn(f'property string scLang: "{lang}"', generated)
                self.assertIn("JSON.parse(scDicts[scLang] || scDicts.en)", generated)
                # Live switches must translate every baked spelling (and real-newline runtime spellings) exactly as before.
                expected = {}
                for en, translations in rows.items():
                    to = en if lang == "en" else translations[lang]
                    for spelling in (en, *translations.values()):
                        expected[spelling] = to
                        if "\\n" in spelling:
                            expected[spelling.replace("\\n", "\n")] = to.replace("\\n", "\n")
                self.assertEqual(selected, expected)


@unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
class HotPathTest(unittest.TestCase):
    def test_cue_bindings_and_status_polling(self):
        names = ("scShadowVisible", "scTr", "scProbeCueClocks", "scCueProps", "scCueTableOf", "scCueWatch", "scCueStep", "scCueCount", "scCuePlayhead", "scCueFeedLine", "scCueBeatsLeft", "scNextCueInfo", "scNextCueCompute", "scCueTickFor", "scSameItems", "scCall", "scUiPollReply")
        functions = []
        for name in names:
            start = re.search(r"(?m)^\tfunction " + name + r"\([^\n]*\) \{", packs.SERVICES_MAIN)
            self.assertIsNotNone(start, name)
            line_end = packs.SERVICES_MAIN.index("\n", start.start())
            if packs.SERVICES_MAIN[start.start():line_end].rstrip().endswith("}"):
                end = line_end
            else:
                end = packs.SERVICES_MAIN.index("\n\t}", start.end()) + 3
            functions.append(packs.SERVICES_MAIN[start.start():end])
        # No Timer drives the countdown: Engine's beat counter does, and only on a deck that has a hot cue table.
        self.assertNotIn("scCueClock", packs.SERVICES_MAIN)
        for d in range(1, 5):
            self.assertIn(f"Connections {{ target: root.scCueTable{d} ? root.scCueTable{d}.p.beat : null; function onUnnormalizedChanged() {{ root.scCueStep({d}) }} }}", packs.SERVICES_MAIN)
            self.assertIn(f"Connections {{ target: root.scCueWatch(root.scCueTable{d}, root.scCueNoBeat & {1 << d}); function onUnnormalizedChanged() {{ root.scCueStep({d}) }} }}", packs.SERVICES_MAIN)
        script = r'''
const assert = require('node:assert/strict');
const root = globalThis;
var scShadowDisplayOnly = false, scShadowEngineMask = 30, scFourDeckRole = "", scPlayer = false, scShadowAt = {}, scShadowDisplay = {}, scPausedShadowFollow = false;
let lookups = 0, made = 0, applied = 0;
const properties = {};
const unavailable = new Set();
const Planck = {getProperty(path) {
    lookups++;
    if (unavailable.has(path)) return null;
    return {translator: properties[path] ||= {state: false, value: 0, unnormalized: 0, string: ""}};
}};
var scPropCache = {}, scCuePropCache = {}, scCueInfoCache = {}, scCueInfoMemo = {}, scUiPoll = null, scUiPollAt = 0, scUiDigest = "", scUiAppliedAt = 0, ensured = 0;
var scScope = "", scScopePending = 0, scUiPollScope = "";
function scEnsureTidal() { ensured++; }
const reads = [];
const clock = d => ({get tick() { reads.push(d); return d; }});
const scCueClock1 = clock(1), scCueClock2 = clock(2), scCueClock3 = clock(3), scCueClock4 = clock(4);
function scApply(v) { applied++; assert.equal(v.language, 'en'); }
class XMLHttpRequest {
    constructor() { made++; this.readyState = 0; }
    open(method, url) { this.readyState = 1; }
    send() {}
    abort() { this.readyState = 0; this.aborted = true; }
    getResponseHeader(name) { return (this.headers || {})[name] || null; }
}
''' + "\n".join(functions) + "\nroot.scTr = scTr; root.scCueProbe = 0; root.scCueCountdown = true; root.scCueTexts = []; root.scCueNoBeat = 0; for (let d = 1; d <= 4; d++) root['scCueShown' + d] = {};\n" + "".join(
            # The table is a binding and the count runs in change handlers: here every read works them out afresh.
            f"Object.defineProperty(root, 'scCueTable{d}', {{get() {{ return scCueTableOf({d}); }}, configurable: true}});\n"
            f"Object.defineProperty(root, 'scCueInfo{d}', {{get() {{ return scCueCount(scCueTableOf({d}), root.scCueShown{d}); }}, set(v) {{}}, configurable: true}});\n" for d in range(1, 5)) + r'''
const set = (key, fields) => Object.assign(scTr('/Engine/Deck1/' + key), fields);
set('Track/SongLoaded', {state: true});
set('Track/SampleRate', {value: 1000});
set('OriginalBPM', {unnormalized: 120});
set('Track/QuickCue1Exists', {state: true});
set('Track/QuickCue1Position', {value: 9000});
set('Track/QuickCue1Name', {string: 'DROP'});
const info = scNextCueInfo(1, 0);
assert.equal(info.text, '4.3');
assert.equal(info.label, 'DROP');
const initialLookups = lookups;
for (let i = 0; i < 60; i++) assert.equal(scNextCueInfo(1, i), info);
assert.equal(lookups, initialLookups); // same translators and same display object
set('Track/TrackPosition', {unnormalized: 1000});
assert.equal(scNextCueInfo(1, 1).text, '4.1');
// A local deck's views read the count its handlers left; a new count (an edit, a jump or a reload inside the same beat) is its own answer.
const before = lookups;
set('Track/TrackPosition', {unnormalized: 3000});
assert.equal(scNextCueInfo(1, -7).text, '3.1');
set('Track/TrackPosition', {unnormalized: 1000});
assert.equal(scNextCueInfo(1, -7).text, '4.1');
assert.equal(scNextCueInfo(1, 100004).text, '4.1');
set('Track/TrackPosition', {unnormalized: 3000});
assert.equal(scNextCueInfo(1, 100004).text, '3.1');
set('Track/TrackPosition', {unnormalized: 1000});
set('Track/SongLoaded', {state: false});
assert.equal(scNextCueInfo(1, 2), null);
assert.equal(scCueTickFor(2), 0); // a local deck has no tick: its views read scCueInfo2
assert.deepEqual(reads, []); // and no deck depends on a clock
// Steps: the handler of every beat notification. One table per deck here (a getter would hand each step a new one).
const table = {};
for (let d = 1; d <= 4; d++) Object.defineProperty(root, 'scCueTable' + d, {get() { return table[d] || null; }, configurable: true});
let counts = 0; const realCount = scCueCount; scCueCount = (t, o) => { counts++; return realCount(t, o); };
const step = () => { const before = counts; scCueStep(1); return counts - before; };
// 120 BPM at 1000 samples a second: a beat is 500 samples, grid lines at 250 + 500 k (the cue at 9000 is half a beat off: mid-beat
// it would have no room for a grid shift, so it moves onto a line).
set('Track/QuickCue1Position', {value: 9250});
const at = (pos) => { set('Track/TrackPosition', {unnormalized: pos}); set('BeatNumber', {unnormalized: (((pos - 250) / 500) % 4 + 4) % 4}); };
set('Track/SongLoaded', {state: true}); at(1500);
table[1] = scCueTableOf(1);
assert.equal(step(), 1); assert.equal(table[1].k, 5); // a new table counts; twice beat 2, + 1 past its line
assert.equal(scCueInfo1.text, '3.4'); // 15.5 beats to the cue: 16 lines ahead of the playhead's, half a beat into its own
const lookupsBefore = lookups;
for (const pos of [1550, 1600, 1745]) { at(pos); assert.equal(step(), 0, 'inside beat 2 at ' + pos); }
at(1750); assert.equal(step(), 1); assert.equal(table[1].k, 6); // standing on the line itself
at(1755); assert.equal(step(), 1); assert.equal(table[1].k, 7); // past it: the count is one beat less
at(1900); assert.equal(step(), 0);
// A jump of whole bars leaves BeatNumber where it was: the playhead moved more than two beats (1000 samples at 120 BPM).
at(3900); assert.equal(step(), 1);
at(3950); assert.equal(step(), 0);
// Beat Grid Edit moves the lines under a resting playhead: its beat changes, its position does not.
set('BeatNumber', {unnormalized: 3.9}); assert.equal(step(), 1, 'grid shifted by 0.5 beat inside the same beat');
at(3950); assert.equal(step(), 1);
// The playhead is watched only on a deck at rest or without a beat position; a playing deck with a grid is left to its beat counter.
assert.equal(scCueWatch(table[1], 0), scTr('/Engine/Deck1/Track/TrackPosition'));
set('PlayState', {state: true}); assert.equal(scCueWatch(table[1], 0), null); assert.equal(scCueWatch(table[1], 2), scTr('/Engine/Deck1/Track/TrackPosition'));
assert.equal(scCueWatch(null, 2), null);
// Passing a hot cue inside a beat (50 ms before it the next one counts).
at(9190); assert.equal(step(), 1); assert.equal(scCueNoBeat, 0);
at(9210); assert.equal(step(), 1); at(9220); assert.equal(step(), 0);
at(9190); assert.equal(step(), 1); // and back before it
assert.equal(lookups, lookupsBefore); // no property lookup on any step
// No beat position (no grid): the deck's bit is set, which connects its position; steps are whole beats of distance.
set('Track/TrackPosition', {unnormalized: 1020}); set('BeatNumber', {unnormalized: -1});
assert.equal(step(), 1); assert.equal(scCueNoBeat, 2); assert.equal(table[1].k, -1); assert.equal(scCueInfo1.text, '4.1'); // 16.46 beats
set('Track/TrackPosition', {unnormalized: 1200}); assert.equal(step(), 0);
set('Track/TrackPosition', {unnormalized: 1260}); assert.equal(step(), 1); // 15.98
set('Track/TrackPosition', {unnormalized: 1200}); assert.equal(step(), 1); // and back
at(1300); assert.equal(step(), 1); assert.equal(scCueNoBeat, 0);
// Decks are apart: another deck's step leaves this deck's table and count alone.
for (const k of ['Track/SongLoaded', 'Track/QuickCue1Exists']) scTr('/Engine/Deck2/' + k).state = true;
scTr('/Engine/Deck2/Track/QuickCue1Position').value = 5000; scTr('/Engine/Deck2/OriginalBPM').unnormalized = 120; scTr('/Engine/Deck2/Track/SampleRate').value = 1000;
const kept = JSON.stringify(table[1]);
table[2] = scCueTableOf(2); scCueStep(2);
assert.equal(JSON.stringify(table[1]), kept);
// An optional property Engine did not have when the deck was first looked up is asked for again at the next table.
unavailable.add('/Engine/Deck2/BeatNumber'); delete scPropCache['/Engine/Deck2/BeatNumber']; delete scCuePropCache[2];
table[2] = scCueTableOf(2); scCueStep(2);
assert.equal(table[2].k, -1); assert.equal(scCueNoBeat, 4); // no beat property: the position is watched instead
unavailable.delete('/Engine/Deck2/BeatNumber');
table[2] = scCueTableOf(2); scCueStep(2);
assert.equal(table[2].k, 0); assert.equal(scCueNoBeat, 0);
// A track load is such a table: BeatNumber and PlayState missing at first, there when the next track loads (SongLoaded off, then on).
for (const key of ['BeatNumber', 'PlayState']) { unavailable.add('/Engine/Deck2/' + key); delete scPropCache['/Engine/Deck2/' + key]; }
delete scCuePropCache[2];
table[2] = scCueTableOf(2); assert.equal(table[2].p.beat, null); assert.equal(table[2].p.play, null);
scTr('/Engine/Deck2/Track/SongLoaded').state = false; table[2] = scCueTableOf(2); assert.equal(table[2], null);
unavailable.delete('/Engine/Deck2/BeatNumber'); unavailable.delete('/Engine/Deck2/PlayState');
scTr('/Engine/Deck2/Track/SongLoaded').state = true; table[2] = scCueTableOf(2); scCueStep(2);
assert.equal(table[2].p.beat, scTr('/Engine/Deck2/BeatNumber')); assert.equal(table[2].p.play, scTr('/Engine/Deck2/PlayState')); assert.equal(scCueNoBeat, 0);
// Unloaded, empty, without a hot cue or switched off: no table, so nothing is connected and a stray step counts nothing.
scTr('/Engine/Deck2/Track/SongLoaded').state = false; assert.equal(scCueTableOf(2), null);
scTr('/Engine/Deck2/Track/SongLoaded').state = true; scTr('/Engine/Deck2/Track/QuickCue1Exists').state = false; assert.equal(scCueTableOf(2), null);
scTr('/Engine/Deck2/Track/QuickCue1Exists').state = true; assert.ok(scCueTableOf(2));
root.scCueCountdown = false;
const quiet = lookups; for (let d = 1; d <= 4; d++) assert.equal(scCueTableOf(d), null); assert.equal(lookups, quiet);
root.scCueCountdown = true;
// A deck Engine has not built yet: the settings poll wakes its table binding until the deck is found.
for (let d = 1; d <= 4; d++) void scCueTableOf(d);
const missingDeck = '/Engine/Deck3/Track/SongLoaded';
delete scCuePropCache[3]; delete scPropCache[missingDeck]; unavailable.add(missingDeck);
assert.equal(scCueTableOf(3), null);
scProbeCueClocks(); assert.equal(root.scCueProbe, 1);
unavailable.delete(missingDeck); assert.equal(scCueTableOf(3), null); assert.ok(scCuePropCache[3]);
scProbeCueClocks(); assert.equal(root.scCueProbe, 1); // stop probing once discovered
assert(scSameItems(['tidal', 'spotify'], ['tidal', 'spotify']));
assert(!scSameItems(['tidal'], ['spotify']));
assert(!scSameItems(['tidal'], ['tidal', 'spotify']));
assert(!scSameItems(['tidal', 'spotify'], ['spotify', 'tidal']));
const oldSources = ['tidal'];
let sources = oldSources;
if (!scSameItems(sources, ['tidal'])) sources = ['tidal'];
assert.equal(sources, oldSources); // Repeater model retains its identity
scCall('');
scCall('');
assert.equal(made, 1); // no overlapping polls
scUiPoll.readyState = 4; scUiPoll.status = 200; scUiPoll.responseText = '{"language":"en"}';
scUiPoll.onreadystatechange();
scCall('');
assert.equal(made, 1); // reuse both the XHR and its callback
assert.equal(applied, 1);
// stream-sync's digest: an unchanged body is neither parsed nor applied (30 s safety re-apply).
const reply = digest => { scUiPoll.headers = {'X-UI-Digest': digest}; scUiPoll.readyState = 4; scUiPoll.onreadystatechange(); };
reply('a1'); assert.equal(applied, 2);
reply('a1'); reply('a1'); assert.equal(applied, 2); assert.equal(ensured, 2);
reply('b2'); assert.equal(applied, 3);
scUiAppliedAt -= 31000; reply('b2'); assert.equal(applied, 4);
scCall(''); // the next poll is in flight again
scUiPollAt = Date.now() - 11000;
scCall('');
assert(scUiPoll.aborted); // a hung server cannot disable polling forever
assert.equal(made, 1);
'''
        result = subprocess.run(["node"], input=script, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_a_deck_watches_its_track_path_once_however_many_tracks_it_plays(self):
        source = packs.SERVICES_MAIN
        start = source.index("\tfunction scDeckClockTrackNet(")
        check = """'use strict';
let scDeckClockNetCache = {};
const path = {string: "", watchers: [], stateChanged: {connect: f => path.watchers.push(f)}};
const root = {scTr: () => path};
""" + source[start:source.index("\n\t}", start) + 3] + """
for (let n = 1; n <= 150; n++) {
    if (scDeckClockTrackNet(1, false, 0) !== "") throw Error("an empty deck has a path");
    path.string = "track " + n; path.watchers.forEach(f => f());
    if (scDeckClockTrackNet(1, true, 1000) !== "track " + n) throw Error("load " + n + " shows " + scDeckClockTrackNet(1, true, 1000));
    path.string = "track " + n + " again"; path.watchers.forEach(f => f()); // another track of the same length, no empty deck between
    if (scDeckClockTrackNet(1, true, 1000) !== "track " + n + " again") throw Error("load " + n + ": the change was missed");
}
if (path.watchers.length !== 1) throw Error(path.watchers.length + " watchers after 150 loads");
"""
        ran = subprocess.run(["node", "-e", check], capture_output=True, text=True)
        self.assertEqual(ran.returncode, 0, ran.stderr)

    # A stand-in with Qt 6.7's rule, measured on the real Engine (ui-monkey.sh, UIMONKEY_PAGES=xhr): send() keeps the object alive, a good end
    # lets go of it, an error (status 400 and more, refused, cut off) does not.
    QT_REQUESTS = """'use strict';
const alive = new Set();
class XMLHttpRequest {
    constructor() { this.readyState = 0; this.status = 0; this.log = []; this.onreadystatechange = null }
    turn(s) { this.readyState = s; if (this.onreadystatechange) this.onreadystatechange() }
    open(method, url) { this.url = url; this.status = 0; this.turn(1) }
    setRequestHeader() {}
    send() { alive.add(this); if (this.url === "data:,") pending.push([this, 200]) }
    answer(status) { this.status = status; if (status >= 200 && status < 400) alive.delete(this); this.turn(4) }
    abort() { if (this.readyState > 0 && this.readyState < 4) this.turn(4); this.readyState = 0 }
}
const pending = [], settle = () => { while (pending.length) { const [x, s] = pending.shift(); x.answer(s) } };
let now = 1000000; Date.now = () => now;
const root = {};
"""

    def helper(self):
        text = packs.REQUESTS.replace("property var scRequests: []", "let scRequests = []")
        return self.QT_REQUESTS + text + "\nroot.scRequest = scRequest;\n"

    def run_js(self, code):
        ran = subprocess.run(["node", "-e", code], capture_output=True, text=True)
        self.assertEqual(ran.returncode, 0, ran.stderr)
        return ran.stdout

    def test_requests_that_come_to_nothing_do_not_pile_up(self):
        for ending in ("x.answer(409)", "x.answer(0)", "x.answer(503)", "x.abort()", "x.answer(200)", "x.answer(204)"):
            with self.subTest(ending=ending):
                self.run_js(self.helper() + """
let seen = 0, most = 0;
for (let i = 0; i < 200; i++) {
    const x = root.scRequest(); let mine = 0;
    x.onreadystatechange = () => { if (x.readyState === 4) { mine++; seen++ } };
    x.open("GET", "http://127.0.0.1:8080/v1/enginex/thing"); x.send();
    now += 50; """ + ending + """;
    if (mine !== 1) throw Error("the caller heard the end " + mine + " times");
    settle(); most = Math.max(most, alive.size);
    now += 450;
}
if (seen !== 200) throw Error("callers were called " + seen + " times for 200 requests");
if (most > 9) throw Error(most + " finished requests alive at once"); // 3 s of two a second, and the ones in turn
now += 3000; root.scRequest(); now += 3000; root.scRequest(); settle();
if (alive.size) throw Error(alive.size + " finished requests alive for good");
if (scRequests.length > 3) throw Error("the helper keeps " + scRequests.length);
""")

    def test_a_request_under_way_is_left_alone(self):
        self.run_js(self.helper() + """
const x = root.scRequest(); let heard = 0;
x.onreadystatechange = () => { heard += x.readyState === 4 };
x.open("GET", "http://127.0.0.1:8080/v1/enginex/media/prompt/wait"); x.send();
for (let i = 0; i < 100; i++) { now += 1000; root.scRequest() }   // a long poll of a minute and a half
if (x.url !== "http://127.0.0.1:8080/v1/enginex/media/prompt/wait" || heard) throw Error("touched");
x.answer(200); settle();
if (heard !== 1 || alive.size) throw Error("the long poll's end: " + heard + ", alive " + alive.size);
""")

    def test_a_request_that_waits_never_stands_in_the_way_of_a_quick_one(self):
        """Qt has six connections for one address. Eight Stems taps on streamed rows took all of them until the downloads ended, and the
        shadow decks, the settings and the status poll waited behind them. Every kind says whether it can wait, and those that can have an
        address of their own."""
        ui_mod = Path(packs.__file__).parent
        source = Path(packs.__file__).read_text() + "".join(f.read_text() for f in sorted(ui_mod.glob("*.qml")))
        kinds = set(re.findall(re.escape(packs.SERVICE) + r"([a-z/-]+)(?=[\\\"?])", source))
        self.assertGreater(len(kinds), 40)
        waiting = [path for kind in packs.WAITING for path in kind]
        self.assertEqual(len(waiting + list(packs.AT_ONCE)), len(set(waiting) | set(packs.AT_ONCE)), "a kind in both lists")
        self.assertEqual(kinds - set(waiting) - set(packs.AT_ONCE), set(), "say in build_packs.py whether this request can wait")
        self.assertEqual(set(waiting) | set(packs.AT_ONCE), kinds, "no request like this any more")
        asks = "\n".join(f'x.open("GET", "{packs.SERVICE}{path}?a=")\nx.open("GET", "{packs.SERVICE}{path}")' for path in sorted(kinds))
        at = {}
        for address, path in re.findall(r"http://([0-9.]+):8080/v1/enginex/([a-z/-]+)", packs.share_requests(asks)):
            at.setdefault(address, set()).add(path)
        self.assertEqual(at.pop("127.0.0.1"), set(packs.AT_ONCE))
        self.assertEqual(sorted(map(sorted, at.values())), sorted(map(sorted, packs.WAITING)))
        for address in at:
            self.assertRegex(address, r"^127\.0\.1\.[1-9][0-9]?$")  # the unit itself, whatever its network
        cover = 'url = "' + packs.SERVICE + 'art?song="\nif (url.indexOf("' + packs.SERVICE + 'art?") !== 0)'
        self.assertEqual(len(set(re.findall(r"http://[0-9.]+:8080/v1/enginex/art\?", packs.share_requests(cover)))), 1)

    def test_theme_watch_and_reclaim_do_not_block_ui_or_theme_assets(self):
        # A watch can wait 20s; GC runs synchronously. Neither may occupy a connection
        # needed by settings, the theme manifest, or any skin image.
        paths = ("ui", "theme/watch", "system/reclaim", "theme", "theme/wallpaper")
        urls = [packs.share_requests('"' + packs.SERVICE + path + '?rev=1"') for path in paths]
        hosts = [url.split(":8080/", 1)[0] for url in urls]
        self.assertEqual(len(set(hosts)), len(paths))
        for path in ("theme/slot/control", "theme/slot/browser", "theme/slot/badge", "theme/preset-art/"):
            url = packs.share_requests('"' + packs.SERVICE + path + '"')
            self.assertEqual(url.split(":8080/", 1)[0], hosts[-1], path)
            self.assertTrue(url.endswith('/v1/enginex/' + path + '"'), path)

    def test_stream_sync_answers_on_every_loopback_address(self):
        """The service must listen on all of 127.0.0.0/8, on every model."""
        repo = Path(packs.__file__).resolve().parents[2]
        for f in ("rootfs-overlay/etc/systemd/system/stream-sync.service", "tools/az01-packer/build-data-bundle.py"):
            lines = [line for line in (repo / f).read_text().splitlines() if "stream-sync\" --listen" in line or "stream-sync --listen" in line]
            self.assertTrue(lines, f)
            for line in lines:
                self.assertIn("--listen :8080 ", line, f)

    def test_a_stems_import_looks_up_its_track_once_at_a_time(self):
        """Every 250 ms another look-up went out, whether the last one had its answer or not: a library that Engine holds took every
        connection within two seconds."""
        importer = packs.SERVICES_MAIN.split("id: scStemImport", 1)[1].split("\tInstantiator {", 1)[0]
        body = importer[importer.index("onTriggered:") + len("onTriggered:"):]
        end = body.index("\n\t\t}\n")
        self.run_js("const sent = [];\nclass XMLHttpRequest { constructor() { this.readyState = 0 } open(m, u) { this.url = u; this.readyState = 1 } send() { sent.push(this) } }\n"
                  "const console = {warn() {}}, root = {scStemMark() {}}, Planck = {};\n"
                  "let tries = 40, path = '/data/a.mp3', rows = ['1'], answer = 0, looking = null, trackIds = null, imported = []; "
                  "function stop() {} function render(id) { imported.push(id) }\n"
                  "const tick = function() " + body[:end + 4].replace("\n\t\t}", "\n}") + """
for (let i = 0; i < 8; i++) tick();
if (sent.length !== 1) throw Error(sent.length + " look-ups at once");
if (tries !== 32) throw Error("the import still ends after its forty ticks: " + tries);
const reply = (x, id) => { x.readyState = 4; x.status = 200; x.responseText = JSON.stringify({trackId: id}); x.onreadystatechange() };
reply(sent[0], 0); tick();
if (sent.length !== 2) throw Error("answered: the next one goes out");
path = '/data/b.mp3'; tick();
if (sent.length !== 3) throw Error("another file does not wait for the last one's look-up");
reply(sent[1], 5); reply(sent[2], 6);
if (String(imported) !== '6') throw Error("imported " + imported);
""")

    def test_no_request_stands_outside_the_helper(self):
        self.assertEqual(packs.share_requests("a = new XMLHttpRequest()\nb = new XMLHttpRequest() // kept: one object for good"),
                         "a = root.scRequest()\nb = new XMLHttpRequest() // kept: one object for good")
        qrc = Path(legacy.LAB) / "5.4.0/qrc"
        if not (qrc / "Skins/Embedded/EmbeddedMain.qml").is_file():
            self.skipTest("no Engine 5.4.0 qrc")
        kept = {"x = new XMLHttpRequest()": 5, "post = scShadowPostRequest = new XMLHttpRequest()": 1, "scUiPoll = new XMLHttpRequest()": 1,
                "if (!scUiBusyXhr) scUiBusyXhr = new XMLHttpRequest()": 1, "if (!scPriorityXhr) scPriorityXhr = new XMLHttpRequest()": 1}
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "packs"
            subprocess.run(["python3", str(Path(packs.__file__)), "--release", "--qrc", str(qrc), "--out", str(out)], check=True, capture_output=True)
            for lang in ("en", "en-ultra"):
                found, calls = {}, 0
                for f in (out / lang).rglob("*.qml"):
                    text = f.read_text()
                    calls += text.count("root.scRequest()")
                    for path in packs.OWN_ADDRESS:
                        self.assertNotRegex(text, re.escape(packs.SERVICE + path) + r"[\"?]", f"{f.name}: a request that waits, on the address of the quick ones")
                    for line in text.splitlines():
                        if "new XMLHttpRequest" in line and "// the helper itself" not in line:
                            self.assertIn("// kept: one object for good", line, f"{f.name}: a request outside scRequest()")
                            line = line.split(" //")[0].replace("const ", "").strip()
                            found[line] = found.get(line, 0) + 1
                self.assertEqual(found, kept if lang == "en" else {})
                self.assertGreater(calls, 50 if lang == "en" else 3)
                main = (out / lang / "Skins/Embedded/EmbeddedMain.qml").read_text()
                self.assertEqual(main.count("function scRequest() {"), 1)

    def test_ui_poll_refreshes_active_provider_on_login_change(self):
        start = re.search(r"(?m)^\tfunction scUiPollReply\([^\n]*\) \{", packs.SERVICES_MAIN)
        self.assertIsNotNone(start)
        end = packs.SERVICES_MAIN.index("\n\t}", start.end()) + 3
        fn = packs.SERVICES_MAIN[start.start():end]
        script = r'''
const assert = require('node:assert/strict');
var scUiPoll = {readyState: 4, status: 200, responseText: '{}', headers: {}, getResponseHeader(k) { return this.headers[k] || ''; }};
var scScopePending = 0, scScope = 'applemusic', scUiPollScope = 'applemusic';
var scUiDigest = '', scUiAppliedAt = 0, scUiLoaded = true;
var scLoggedIn = ['spotify'], scLogin = 'applemusic', scEnterTries = 0;
let invalidated = 0, entered = 0;
const scEnterTimer = {start() { entered++; }};
const Planck = {librarianController: {streamingPlaylistsController: {invalidateUI() { invalidated++; }}}};
function scEnsureTidal() {}
function scApply(v) { if (v.loggedIn) scLoggedIn = v.loggedIn; }
''' + fn + r'''
// External WebUI / helper sign-in adds active scope -> closes QR and invalidates playlists passively (never auto-enters).
scUiPoll.headers = {'X-UI-Digest': 'd1'};
scUiPoll.responseText = JSON.stringify({loggedIn: ['spotify', 'applemusic']});
scUiPollReply();
assert.equal(scLogin, '');
assert.equal(invalidated, 1);
assert.equal(entered, 0);
assert.equal(scEnterTries, 0);

// "Switch account" opens QR while already logged in -> unchanged membership must not close QR.
scLogin = 'applemusic';
scUiPoll.headers = {'X-UI-Digest': 'd2'};
scUiPoll.responseText = JSON.stringify({loggedIn: ['spotify', 'applemusic']});
scUiPollReply();
assert.equal(scLogin, 'applemusic');
assert.equal(invalidated, 1);
assert.equal(entered, 0);

// Remote logout removes active scope -> invalidates stale playlists without auto-entering.
scLogin = '';
scUiPoll.headers = {'X-UI-Digest': 'd3'};
scUiPoll.responseText = JSON.stringify({loggedIn: ['spotify']});
scUiPollReply();
assert.equal(invalidated, 2);
assert.equal(entered, 0);
'''
        result = subprocess.run(["node"], input=script, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_ui_poll_scope_change_does_not_auto_enter(self):
        start = re.search(r"(?m)^\tfunction scUiPollReply\([^\n]*\) \{", packs.SERVICES_MAIN)
        self.assertIsNotNone(start)
        end = packs.SERVICES_MAIN.index("\n\t}", start.end()) + 3
        fn = packs.SERVICES_MAIN[start.start():end]
        script = r'''
const assert = require('node:assert/strict');
var scUiPoll = {readyState: 4, status: 200, responseText: '{}', headers: {}, getResponseHeader(k) { return this.headers[k] || ''; }};
var scScopePending = 0, scScope = 'spotify', scUiPollScope = 'spotify';
var scUiDigest = '', scUiAppliedAt = 0, scUiLoaded = true;
var scLoggedIn = ['spotify'], scLogin = '', scEnterTries = 0;
let invalidated = 0, entered = 0;
const scEnterTimer = {start() { entered++; }};
const Planck = {librarianController: {streamingPlaylistsController: {invalidateUI() { invalidated++; }}}};
function scEnsureTidal() {}
function scApply(v) { if (v.loggedIn) scLoggedIn = v.loggedIn; if (v.scope !== undefined) scScope = v.scope; }
''' + fn + r'''
// Web console switches scope from Spotify (logged in) to Apple Music (not logged in) with no login change.
scUiPoll.headers = {'X-UI-Digest': 'a'};
scUiPoll.responseText = JSON.stringify({scope: 'applemusic', loggedIn: ['spotify']});
scUiPollReply();
assert.equal(invalidated, 0);
assert.equal(entered, 0);

// Web console switches scope from Apple Music (not logged in) to Spotify (logged in) with no login change.
scScope = 'applemusic'; scUiPollScope = 'applemusic'; scLoggedIn = ['spotify']; invalidated = 0; entered = 0;
scUiPoll.headers = {'X-UI-Digest': 'b'};
scUiPoll.responseText = JSON.stringify({scope: 'spotify', loggedIn: ['spotify']});
scUiPollReply();
assert.equal(invalidated, 0);
assert.equal(entered, 0);
'''
        result = subprocess.run(["node"], input=script, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)


class SessionLongevityTest(unittest.TestCase):
    """S7: BreadcrumbView proxy-model lifetime and bounded deck/overlay/TrackInfo album art."""

    def _edits_for(self, root: str):
        saved = packs.ROOT
        try:
            packs.ROOT = root
            return packs.edits(False)
        finally:
            packs.ROOT = saved

    @staticmethod
    def _join_replacements(fixes):
        return "\n".join(new for _, new in fixes)

    @staticmethod
    def _extract_js_block(text: str, marker: str) -> str:
        start = text.index("{", text.index(marker))
        depth = 1
        for idx in range(start + 1, len(text)):
            ch = text[idx]
            if ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
                if depth == 0:
                    return text[start + 1:idx]
        raise ValueError(f"unterminated block for {marker}")

    # The browser's three files and the lines of stock that make, keep and let go of the lists' models.
    LIST_FILES = ("BreadcrumbStackView.qml", "BreadcrumbView.qml", "Handlers/StackViewHandler.qml", "Handlers/CurrentModelIndexHandler.qml")
    STOCK_LIFETIMES = ("createModelComponent(", "createChildModelComponent", "contentView.childModels", "stackView.pop(null, StackView.Immediate)",
                       "stackviewContentDestroyed()", "stackView.currentItem.model.sourceParentIndex", "currentItem.childModels[", "target: model.sourceModel")

    def test_the_browser_frees_no_list_model(self):
        """The models of the browser's lists live as in stock. Fails before: we freed them early (#336 S7), and a list that still slid
        out, or Engine, read one of the freed: Engine restarted when the DJ chose another source or USB drive (#435, #451, #499).
        Stock leaves about nine small models a round of browsing behind: measured over 40 rounds, no time and 0.13 MB a round."""
        ed = self._edits_for("Skins/Embedded/")
        for name in self.LIST_FILES:
            fixes = ed.get("Skins/Embedded/Views/BrowseView/Components/BreadcrumbView/" + name, [])
            with self.subTest(file=name):
                for old, new in fixes:
                    for line in self.STOCK_LIFETIMES:
                        self.assertEqual(old.count(line), new.count(line), "stock's %r is changed" % line)
                text = self._join_replacements(fixes)
                self.assertEqual(re.findall(r"(\w+)\.destroy\(", text), ["old"] if name == "BreadcrumbStackView.qml" else [],
                                 "only the holder of a waiting row is ours to end")
                self.assertNotRegex(text, r"\.model = |deleteLater|StackView\.onRemoved|Component\.onDestruction")

    def test_non_browse_album_art_images_bound_source_size_and_async_on_both_bases(self):
        ed53 = self._edits_for("Skins/Embedded/")
        for rel, expected_sz in (
            ("Skins/EngineOS/UI/CompositeControls/Deck/DeckItem/AlbumArt.qml", "Qt.size(256, 256)"),
            ("Skins/EngineOS/UI/CompositeControls/Deck/MicroDeck.qml", "Qt.size(160, 160)"),
            ("Skins/EngineOS/UI/CompositeControls/LoadOverlay/LoadOverlayTrackInfo.qml", "Qt.size(160, 160)"),
            ("Skins/Embedded/Items/TrackInfo.qml", "Qt.size(144, 144)"),
        ):
            with self.subTest(base="5.4.0", rel=rel):
                self.assertTrue(rel in ed53, f"5.4.0: missing edits for {rel}")
                joined = self._join_replacements(ed53[rel])
                self.assertIn(f"sourceSize: {expected_sz}", joined)
                self.assertIn("asynchronous: true", joined)
                if rel.endswith("/TrackInfo.qml"):
                    self.assertEqual(joined.count(f"sourceSize: {expected_sz}"), 2)
                    self.assertEqual(joined.count("asynchronous: true"), 2)

        # Row 69 / Row 185 pin: BrowseView AlbumArt placeholder & native image://planck handling stay intact.
        for root in ("Skins/Embedded/",):
            ed = self._edits_for(root)
            browse_art = self._join_replacements(ed[root + "Views/BrowseView/Components/Components/AlbumArt.qml"])
            self.assertIn('objectName: "albumArt_placeholder"', browse_art)
            self.assertIn('row.modelData.albumArt === "image://streaming/"', browse_art)

    def test_generated_packs_compile_and_contain_s7_fixes_when_lab_present(self):
        lab = legacy.lab_path()
        lab_roots = [
            ("5.4.0", lab / "5.4.0/qrc", "Skins/Embedded/"),
        ]
        found_any = False
        import tempfile
        for ver, qrc, root in lab_roots:
            if not (qrc / root / "EmbeddedMain.qml").is_file():
                continue
            found_any = True
            with tempfile.TemporaryDirectory() as tmp:
                out = Path(tmp) / "packs"
                res = subprocess.run(
                    ["python3", str(Path(__file__).resolve().parents[1] / "ui-mod/build_packs.py"),
                     "--qrc", str(qrc), "--out", str(out)],
                    capture_output=True, text=True,
                )
                self.assertEqual(res.returncode, 0, f"{ver} build_packs failed: {res.stderr}")
                for lang in packs.LANGUAGES:
                    pdir = out / lang
                    self.assertFalse((pdir / root / "Views/BrowseView/Components/BreadcrumbView/Handlers/StackViewHandler.qml").exists(), "Engine's own file is used")
                    bsv = (pdir / root / "Views/BrowseView/Components/BreadcrumbView/BreadcrumbStackView.qml").read_text()
                    bv = (pdir / root / "Views/BrowseView/Components/BreadcrumbView/BreadcrumbView.qml").read_text()
                    ti = (pdir / root / "Items/TrackInfo.qml").read_text()
                    stock = qrc / root / "Views/BrowseView/Components/BreadcrumbView"
                    for name, text in (("BreadcrumbStackView.qml", bsv), ("BreadcrumbView.qml", bv)):
                        for line in self.STOCK_LIFETIMES:
                            self.assertEqual(text.count(line), (stock / name).read_text().count(line), "%s: stock's %r is changed" % (name, line))
                    self.assertEqual(ti.count("sourceSize: Qt.size(144, 144)"), 2)
                    self.assertEqual(ti.count("asynchronous: true"), 2)
                    # BrowseView AlbumArt Row 69/185 untouched across all languages.
                    ba = (pdir / root / "Views/BrowseView/Components/Components/AlbumArt.qml").read_text()
                    self.assertIn('objectName: "albumArt_placeholder"', ba)
                    self.assertIn("sourceSize.width: parent.height", ba)
                    if ver == "5.4.0":
                        for rel, sz in (
                            ("Skins/EngineOS/UI/CompositeControls/Deck/DeckItem/AlbumArt.qml", "Qt.size(256, 256)"),
                            ("Skins/EngineOS/UI/CompositeControls/Deck/MicroDeck.qml", "Qt.size(160, 160)"),
                            ("Skins/EngineOS/UI/CompositeControls/LoadOverlay/LoadOverlayTrackInfo.qml", "Qt.size(160, 160)"),
                        ):
                            txt = (pdir / rel).read_text()
                            self.assertIn(f"sourceSize: {sz}", txt, f"{ver}/{lang}/{rel}")
                            self.assertIn("asynchronous: true", txt, f"{ver}/{lang}/{rel}")
                    else:
                        lt = (pdir / root / "Views/LoadToDeckMenu/LoadToDeckTrackInfo.qml").read_text()
                        self.assertIn("sourceSize: Qt.size(144, 144)", lt)
                        self.assertIn("asynchronous: true", lt)
        if not found_any:
            self.skipTest("no firmware QRC lab directory on this host")

    # What stock's BreadcrumbStackView.qml does with a row Engine asks for while a list still slides.
    STOCK_QUEUE = """    function selectIndexInDelegate(modelIndex, push, shouldAnimate = true) {
        if (busy) {
            queuedSelectionInfo.index = modelIndex
            queuedSelectionInfo.push = push
            queuedSelectionInfo.shouldAnimate = shouldAnimate
        } else if (currentItem) {
            currentItem.select(modelIndex, true)
"""
    STOCK_DEQUEUE = """            if (queuedSelectionInfo.index !== null) {
                selectIndexInDelegate(
                    queuedSelectionInfo.index,
                    queuedSelectionInfo.push,
                    queuedSelectionInfo.shouldAnimate
                )
                queuedSelectionInfo.index = null
                queuedSelectionInfo.push = false
                queuedSelectionInfo.shouldAnimate = true
            }
"""

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_a_row_that_waits_for_the_slide_is_dropped_with_its_drive(self):
        """Engine asks for a row while a list slides, and the drive goes before the slide ends. Fails before: the row waited as a
        plain model index, which still says it is valid when its model is gone; Engine ends when it is used."""
        rel = "Skins/Embedded/Views/BrowseView/Components/BreadcrumbView/BreadcrumbStackView.qml"
        fixes = self._edits_for("Skins/Embedded/")[rel]
        stock = Path(legacy.LAB) / "5.4.0/qrc" / rel
        if stock.is_file():
            for block in (self.STOCK_QUEUE, self.STOCK_DEQUEUE):
                self.assertIn(block, stock.read_text(), "stock's queue changed")
        code = self.STOCK_QUEUE + "        }\n    }\n    function slideEnds() {\n" + self.STOCK_DEQUEUE + "    }\n"
        for old, new in fixes:
            if old in code:
                self.assertEqual(code.count(old), 1)
                code = code.replace(old, new)
        text = self._join_replacements(fixes)
        for name in ("scHold(at)", "scQueueRow(at)"):
            if "function " + name in text:
                code += "function " + name + " {" + self._extract_js_block(text, "function " + name) + "}\n"
        script = """
const assert = require('node:assert/strict');
let alive = true;                                           // the drive's model
const model = {name: 'lists'};
const plain = row => ({row, valid: true, get model() { assert.ok(alive, 'plain index used after its model'); return model; }});
const none = {row: -1, valid: false, model: null};          // no row: the header
let held = 0;
const scWaitingRow = {createObject(parent, props) {          // a HierarchyFilterModel: its sourceParentIndex is persistent
    assert.equal(props.sourceModel, model);
    held++;
    return {scHeld: true, get sourceParentIndex() { return alive ? props.sourceParentIndex : none; }, destroy() { held--; }};
}};
const queuedSelectionInfo = {index: null, push: false, shouldAnimate: true}, stackView = {}, chosen = [];
const currentItem = {select(at) { if (at && at.valid) at.model; chosen.push(at ? at.row : at); }};   // C++: goes to the model
let busy = false;
""" + code + """
const ask = (at, during) => { chosen.length = 0; busy = true; selectIndexInDelegate(at, false); if (during) during(); busy = false; slideEnds(); return chosen.slice(); };
assert.deepEqual(ask(plain(4)), [4], 'the row is chosen when the slide has ended');
assert.deepEqual(ask(plain(4), () => selectIndexInDelegate(plain(7), false)), [7], 'the last one asked for counts');
assert.deepEqual(ask(none), [-1], 'no row means the header, as in stock');
assert.deepEqual(ask(plain(2), () => { alive = false; }), [], 'its drive has gone: nothing to choose');
assert.deepEqual([queuedSelectionInfo.index, queuedSelectionInfo.push, held], [null, false, 0], 'nothing is left waiting');
alive = true;
assert.deepEqual(ask(plain(5)), [5], 'and the next one works again');
assert.equal(held, 0);
"""
        result = subprocess.run(["node", "-"], input=script, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr[-1200:])

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_focus_after_a_touch_waits_for_no_dead_list(self):
        # Fails before: "Cannot read property 'visible' of undefined" when the browser is gone by the time Qt.callLater runs.
        rel = "Skins/Embedded/Views/BrowseView/Components/BreadcrumbView/BreadcrumbStackView.qml"
        text = self._join_replacements(self._edits_for("Skins/Embedded/")[rel])
        body = self._extract_js_block(text, "Qt.callLater(function()")
        script = ("const root = {dialogOpen: false, messageBoxOpen: false}, planckQuickView = {activeFocusItem: null};\n"
                  "let focused = 0;\n"
                  "const late = breadcrumbView => {" + body + "};\n"
                  "late(undefined);\n"
                  "late(null);\n"
                  "late({visible: true, isCurrentFocusArea: true, forceActiveFocus() { focused++; }});\n"
                  "if (focused !== 1) throw new Error('a live list must still take the focus');\n")
        result = subprocess.run(["node", "-"], input=script, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr[-600:])


@unittest.skipUnless(shutil.which("node"), "Node is required for QML fast-path behavioral checks")
class LaneEPerfLagOptimizationsTest(unittest.TestCase):
    def _extract_fn(self, text: str, name: str) -> str:
        m = re.search(r"(?m)^\tfunction " + re.escape(name) + r"\([^\n]*\) \{", text)
        self.assertIsNotNone(m, f"missing function {name}")
        line_end = text.index("\n", m.start())
        if text[m.start():line_end].rstrip().endswith("}"):
            return text[m.start():line_end]
        end = text.index("\n\t}", m.end()) + 3
        return text[m.start():end]

    def test_browse_row_fast_paths_and_focus_xhr_gate(self):
        main = packs.SERVICES_MAIN
        fn_plain = self._extract_fn(main, "scPlainTitle")
        fn_prev = self._extract_fn(main, "scPreview")
        fn_icon = self._extract_fn(main, "scRowIcon")
        fn_stem = self._extract_fn(main, "scStemState")
        fn_art = self._extract_fn(main, "scRowArtCheck")
        fn_prio = self._extract_fn(main, "scPrioritizeTrack")

        self.assertNotIn("Object.keys", fn_stem)
        self.assertIn("for (const k in scArtMisses)", fn_art)
        self.assertNotIn("Object.keys", fn_art.split("scArtCheckedAt = now")[0])
        self.assertIn("scGcIdle ? 2000 : 500", main)
        self.assertIn("? 30000 : 2000", main)

        js = f"""
const assert = require('node:assert/strict');
const scPreviewEmpty = ["", "", ""];
let scScope = "deezer", scTidalLoggedIn = false, scUsbPreparing = false;
let scStemRows = {{}}, scStemTotal = 0, scStemDone = 0;
let scArtMisses = {{}}, scArtCheckedAt = 0, scArtGatewayGen = -1, scArtMissGen = 0;
let scPriorityXhr = null, scPriorityLast = "";
const scServices = [{{id: "deezer", name: "Deezer"}}, {{id: "tidal", name: "TIDAL"}}];
const scRowLabels = {{Deezer: "deezer"}};
function scIcon(id) {{ return id ? "icon:" + id : ""; }}
function scSlotIcon(src, d) {{ return "slot:" + scScope; }}
function scStemPlace(m, t, d) {{ return "wait"; }}
const xhrs = [];
class XMLHttpRequest {{
    constructor() {{ this.readyState = 0; }}
    abort() {{ this.readyState = 0; }}
    open(m, u) {{ this.m = m; this.u = u; this.readyState = 1; }}
    setRequestHeader() {{}}
    send(b) {{ xhrs.push(JSON.parse(b)); this.readyState = 4; }}
}}
const Planck = {{
    librarianController: {{ collectionController: {{ getTrackUrisFromUniversalIds: () => "uri=streaming://TIDAL/Track/99" }} }}
}};
const root = globalThis;
{fn_plain}
{fn_prev}
{fn_icon}
{fn_stem}
{fn_art}
{fn_prio}

// 1. Plain title & preview fast-exits match exact regex behavior
assert.equal(scPlainTitle(""), "");
assert.equal(scPlainTitle("Local Track"), "Local Track");
assert.equal(scPlainTitle("Local [2020] Track"), "Local [2020] Track");
assert.equal(scPlainTitle("Streamed Song [128 BPM 8A]"), "Streamed Song");
assert.deepEqual(scPreview(""), ["", "", ""]);
assert.deepEqual(scPreview("Local [Tag]"), ["", "", ""]);
assert.deepEqual(scPreview("Deezer [128.5 BPM 8A]").slice(1), ["128.5", "8A"]);

// 2. scRowIcon skips empty stock cleanly
assert.equal(scRowIcon("", "Deezer [128 BPM]"), "");
assert.equal(scRowIcon("qrc:/SourceTIDAL.png", "Deezer [128 BPM]"), "icon:deezer");

// 3. scStemState avoids Object.keys allocation & short-circuits cleanly
assert.equal(scStemState(1), "");
scStemRows = {{"99": "wait"}}; scStemTotal = 1;
assert.equal(scStemState(1), "wait");

// 4. scRowArtCheck skips HTTP when no misses recorded
scRowArtCheck();
assert.equal(xhrs.length, 0);

// 5. TrackList focus XHR storm suppressed when scUsbPreparing=false, active when true, preview/deck always active
for (let i = 0; i < 20; i++) scPrioritizeTrack("/media/USB/Track" + i + ".mp3", "focus");
assert.equal(xhrs.length, 0, "focus posts suppressed while idle");
scPrioritizeTrack("/media/USB/Prev.mp3", "preview");
assert.equal(xhrs.length, 1);
assert.equal(xhrs[0].source, "preview");
scUsbPreparing = true;
scPrioritizeTrack("/media/USB/Track99.mp3", "focus");
assert.equal(xhrs.length, 2);
assert.equal(xhrs[1].source, "focus");
"""
        res = subprocess.run(["node", "-e", js], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)

    def test_controller_global_config_reuses_xhr_and_honors_digest(self):
        old_root = packs.ROOT
        try:
            packs.ROOT = "Skins/Embedded/"
            ed = packs.edits(True)["ControlSurfaceModules/ControlSurfaceModules/GlobalAssignmentConfig.qml"]
        finally:
            packs.ROOT = old_root
        joined = "\n".join(new for _, new in ed)
        self.assertIn("property var scPollXhr: null", joined)
        self.assertIn('property string scPollDigest: ""', joined)
        self.assertIn('getResponseHeader("X-UI-Digest")', joined)
        self.assertIn("if (dg && dg === scGlobalConfig.scPollDigest) return", joined)


class BootPhase2AQmlTest(unittest.TestCase):
    """Phase 2A QML boot speed regressions: lazy overlays, shadow dead-code trim, i18n passthrough, immediate boot-ready."""

    def test_shadow_layer_strips_waveform_code_from_track_and_performance_and_defers_geometry_watch(self):
        stub = "import QtQuick 2.15\nItem { id: rootItem }\n"
        track = packs.shadow_layer(stub, "track", ring=False)
        perf = packs.shadow_layer(stub, "performance", ring=False)
        wave = packs.shadow_layer(stub, "waveform", ring=True)
        over = packs.shadow_layer(stub, "overview", ring=False)
        for name, out in (("track", track), ("performance", perf)):
            self.assertIn("id: scHeaderLoader", out, name)
            self.assertNotIn("id: scMoving", out, name)
            self.assertNotIn("id: scMinutes", out, name)
            self.assertNotIn("id: paletteUpdate", out, name)
            self.assertNotIn("scroll.start()", out, name)
        for name, out in (("waveform", wave), ("overview", over)):
            self.assertIn("id: scMoving", out, name)
            self.assertIn("id: paletteUpdate", out, name)
            self.assertNotIn("id: scHeaderLoader", out, name)
        self.assertIn("Component.onCompleted: { scReady = true; if (active) { watchGeometry();", wave)
        self.assertIn("onActiveChanged: { if (active) { watchGeometry();", wave)

    def test_heavy_hidden_overlays_and_login_popup_use_lazy_loaders(self):
        self.assertIn("id: scOfflineOverlayLoader", packs.OFFLINE_LIBRARY_OVERLAY)
        self.assertIn("active: browseView.scOfflineActive", packs.OFFLINE_LIBRARY_OVERLAY)
        self.assertIn("id: scOfflineReturnButtonLoader", packs.OFFLINE_LIBRARY_OVERLAY)
        self.assertNotIn("width: item ? item.width : 0", packs.OFFLINE_LIBRARY_OVERLAY)
        self.assertNotIn("height: item ? item.height : 0", packs.OFFLINE_LIBRARY_OVERLAY)
        self.assertIn("contentItem: Loader {", packs.LOGIN_POPUP_OPEN_530)
        self.assertIn("active: scLoginPopup.visible", packs.LOGIN_POPUP_OPEN_530)
        self.assertIn("triggeredOnStart: true", packs.BOOT_READY)

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_i18n_passthrough_fast_path_and_live_language_switch(self):
        rows = packs.load_dict()
        dicts = packs.encoded_dicts(rows)
        gen_en = packs.render_language(packs.SERVICES_MAIN, "en", dicts)
        gen_zh = packs.render_language(packs.SERVICES_MAIN, "zh-Hant", dicts)
        self.assertIn('readonly property bool passthrough: root.scLang === "en"', gen_en)
        self.assertIn('readonly property bool passthrough: root.scLang === "zh-Hant"', gen_zh)
        self.assertIn('readonly property var scDict: JSON.parse(scDicts[scLang] || scDicts.en)', gen_en)
        self.assertNotIn('? ({})', gen_en)
        script = r"""
const assert = require("node:assert/strict");
const dicts = JSON.parse(require("node:fs").readFileSync(0, "utf8"));
const zhSettings = JSON.parse(dicts["zh-Hant"])["Settings"];
for (const packLang of ["en", "zh-Hant"]) {
    let scTCalls = 0;
    let scLang = packLang;
    let dictCache = null, dictLang = null;
    function getDict() {
        if (dictLang !== scLang) {
            dictLang = scLang;
            dictCache = JSON.parse(dicts[scLang] || dicts.en);
        }
        return dictCache;
    }
    const scT = s => { scTCalls++; return getDict()[s] || s; };
    const t = s => (scLang === packLang) ? s : scT(s);
    const baked = packLang === "en" ? "Settings" : zhSettings;
    assert.equal(t(baked), baked);
    assert.equal(scTCalls, 0, packLang + " boot passthrough must bypass scT()");
    if (packLang === "en") {
        // Dynamic mixed-language lookup via root.scT() must still translate to English.
        assert.equal(scT(zhSettings), "Settings", "en scDict must preserve dynamic reverse translations");
        scTCalls = 0;
    }
    scLang = packLang === "en" ? "zh-Hant" : "en";
    const want = packLang === "en" ? zhSettings : "Settings";
    assert.equal(t(baked), want, "live switch failed for " + packLang);
    assert.equal(scTCalls, 1, "live switch routes through scT once");
}
"""
        res = subprocess.run(["node", "-e", script], input=json.dumps(dicts), capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)


class PlayingCostsNothingUnseenTest(unittest.TestCase):
    """Hunt 2026-12-23 (real 5.4.0 Engine, two decks playing): our screens cost the main thread about 30 % more than the official
    ones, because lines nobody read the result of ran again at every step of the play position: a Binding works its value out
    whether or not its `when` lets it through, and a line stock runs as compiled code is interpreted in a changed file."""

    @classmethod
    def setUpClass(cls):
        old = packs.ROOT
        try:
            packs.ROOT = "Skins/Embedded/"
            cls.edits = packs.edits(False)
        finally:
            packs.ROOT = old

    def _new_text(self, rel, needle):
        found = [new for _, new in self.edits[rel] if needle in new]
        self.assertEqual(len(found), 1, needle)
        return found[0]

    def _node(self, script):
        r = subprocess.run(["node", "-e", script], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        return json.loads(r.stdout)

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_a_local_decks_phase_meter_reads_its_phase_once(self):
        new = [n for _, n in self.edits["Skins/Embedded/Views/MainView/PhaseMeter.qml"] if n.startswith("        value: ")]
        self.assertEqual(len(new), 1)
        value = new[0].strip()[len("value: "):]
        got = self._node(f"""
let reads = 0;
const controller = {{get phaseOffset() {{ reads++; return 0.25 }}}}, phaseMeter = {{scPhaseTarget: 0.125}};
const value = (root, deckIndex) => ({value});
const heads = {{3: {{phase: -0.4}}, 4: {{phase: 0}}}}, root = {{scShadowHeadOf: d => heads[d] || {{}}}};
console.log(JSON.stringify([value(root, 1), reads, value(root, 3), value(root, 4), value(undefined, 1), reads]));
""")
        # No other player's track on the deck: nothing of the phase is read and the target stays; a shadow deck gets the source's phase, also 0.
        self.assertEqual(got, [0.125, 0, -0.4, 0, 0.125, 0])

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_milliseconds_out_of_sight_are_not_worked_out(self):
        text = self._new_text("Skins/Embedded/Items/TimeInfo.qml", "floatTextItem")
        value = re.search(r"(?m)^\s+value: (.*)$", text).group(1)
        self.assertIn("when: control.visible && showing", text)
        got = self._node(f"""
String.prototype.arg = function (v) {{ return this.replace("%1", v) }};
let reads = 0;
const floatTextItem = {{text: ".7"}};
const at = (visible, showing, info) => {{ const control = {{visible: visible, timeInfo: info && {{get milliseconds() {{ reads++; return 3 }}}}}}; return ({value}) }};
console.log(JSON.stringify([at(true, true, true), reads, at(false, true, true), at(true, false, true), at(true, true, false), reads]));
""")
        self.assertEqual(got, [".3", 1, ".7", ".7", ".7", 1])

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_the_playhead_in_samples_is_followed_only_for_a_loop_with_one_end(self):
        text = self._new_text("Skins/Embedded/Views/Common/Waveform/Waveform.qml", "nowLinePositionInSamples")
        used = re.search(r"readonly property bool scNowLineRead: (.*)", text).group(1)
        line = re.search(r"property int nowLinePositionInSamples: (.*)", text).group(1)
        got = self._node(f"""
const out = [];
for (let loopStatus = 0; loopStatus < 8; loopStatus++) for (let loopRegionCreationIndex = -1; loopRegionCreationIndex < 8; loopRegionCreationIndex++) {{
    const scNowLineRead = {used}, positionItem = {{currentPosition: 4711}}, here = {line};
    // The stock readers in this file: the loop being set (activeLoop) and a loop region being stored.
    const show = loopStatus != 0, active = show && (!(loopStatus & 1) || !(loopStatus & 2));
    const region = loopRegionCreationIndex >= 0 && (!(loopStatus & 1) || !(loopStatus & 2));
    out.push([active || region, here === 4711]);
}}
const without = (function (positionItem, scNowLineRead) {{ return {line} }})(null, true);
console.log(JSON.stringify({{missed: out.filter(o => o[0] && !o[1]).length, playing: out[0], closed: out[3 * 9], without: without}}));
""")
        self.assertEqual(got, {"missed": 0, "playing": [False, False], "closed": [False, False], "without": 0})

    @unittest.skipUnless((Path(legacy.LAB) / "5.4.0/qrc").is_dir(), "the 5.4.0 stock QRC is not in the lab")
    def test_nothing_else_of_the_stock_waveform_reads_the_playhead_in_samples(self):
        stock = (Path(legacy.LAB) / "5.4.0/qrc" / "Skins/Embedded/Views/Common/Waveform/Waveform.qml").read_text()
        self.assertEqual(stock.count("nowLinePositionInSamples"), 5)
        self.assertEqual(len(re.findall(r"(?s)loopStatus & 0x0[12]\) \{.{0,90}?\} else \{\s+waveformView\.nowLinePositionInSamples", stock)), 2)
        self.assertEqual(len(re.findall(r"showLoop(?:In|Out) \? parent\.currentLoop(?:In|Out)Position : waveformView\.nowLinePositionInSamples", stock)), 2)

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_a_tempo_out_of_sight_is_not_worked_out_at_every_step_of_the_pitch_fader(self):
        text = self._new_text("Skins/EngineOS/UI/CompositeControls/Deck/DeckItem/BpmInfo.qml", "readonly property var scBpm2: {")
        shown = re.search(r"(?s)readonly property var scBpm2: \{(.*?)\n    \}", text).group(1)
        pending = re.search(r"readonly property bool scBpmPending: (.*)", text).group(1)
        got = self._node(f"""
let reads = 0;
const tr = (o) => ({{translator: o}}), bpmInfoView = {{bpmText: "124", bpmFractionalText: ".00"}};
const scDeckData = {{songLoaded: true, speedState: 0}}, scLoaded = tr({{state: true}}), scLoading = tr({{state: false}}), scOrigBpm = tr({{unnormalized: 124}}),
    scSpeed = tr({{unnormalized: 0}}), scMetaBpm = tr({{string: "124"}}), deckIndex = 1, root = {{scBpmDecimals: 2, scShadowHeadOf: () => ({{}})}};
const scBpm = {{get translator() {{ reads++; return {{unnormalized: 126.5}} }}}};
const at = (visible, analysed) => {{
    const bpmInfo = {{visible: visible}}, scAnalyzed = tr({{state: analysed}});
    reads = 0;
    const scBpm2 = (() => {{ {shown} }})(), a = reads;
    reads = 0;
    const scBpmPending = {pending};
    return [scBpm2, a > 0, scBpmPending, reads];
}};
console.log(JSON.stringify([at(false, true), at(true, true), at(false, false)]));
""")
        self.assertEqual(got[0], [None, False, False, 0])              # out of sight: nothing is read
        self.assertEqual(got[1], [["126", "50"], True, False, 0])      # shown: the tempo as before; "Calculating" is not in question
        self.assertEqual(got[2], [None, False, False, 0])

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_a_resting_deck_wakes_at_its_first_movement_and_a_playing_one_is_not_listened_to(self):
        block = packs.REST_WAVEFORM_STILL
        listener = re.search(r"(?s)Connections \{\n(.*?)\n    \}\n", block).group(1)
        self.assertIn("target: slipWaveform.scRestMoves\n", listener)
        enabled = re.search(r"enabled: (.*)", listener).group(1)
        moved = re.search(r"function onValueChanged\(\) \{ (.*) \}", listener).group(1)
        now = re.search(r"function scRestNow\(\) \{(.*)\}", block).group(1)
        second = re.search(r"(?s)onTriggered: \{(.*?)\n        \}", block).group(1)
        got = self._node(f"""
let at = 1000, reads = 0;
const scRestMoves = {{get value() {{ reads++; return at }}}};
const slipWaveform = {{scRestStill: false, scRestSeen: -1, isRemoteDeck: false, scRestMoves: scRestMoves, scRestNow() {{{now}}}}};
const second = () => {{ if (!slipWaveform.scRestStill) {{{second}}} }};
const signal = p => {{ at = p; if ({enabled}) {{ {moved} }} }};      // what the Engine says at every step of the position
const out = {{}};
for (const [name, to] of [["play", 1001], ["jog back", 999.5], ["needle drop", 90000], ["hot cue", 12], ["start of the track", 0]]) {{
    at = 1000; second(); second(); second();
    const rested = slipWaveform.scRestStill;
    signal(1000);                                                      // said again without a movement: rests on
    const still = slipWaveform.scRestStill;
    signal(to);
    out[name] = [rested, still, slipWaveform.scRestStill];
}}
reads = 0;
for (let i = 1; i <= 600; i++) signal(5000 + i);
console.log(JSON.stringify([out, reads]));
""")
        self.assertEqual(got, [{name: [True, True, False] for name in ("play", "jog back", "needle drop", "hot cue", "start of the track")}, 0])

    def test_no_line_of_the_rest_watch_is_changed_by_its_own_handler(self):
        """A property bound to something its own change handler writes is worked out again while it is still being written: Qt logs a
        binding loop and keeps the old value (found in the first cut of this change, at every wake-up of a deck)."""
        block = re.sub(r"\bslipWaveform\.", "", re.sub(r"//.*", "", packs.REST_WAVEFORM_STILL))
        functions = dict(re.findall(r"function (\w+)\(\) (\{.*\})", block))
        bound = dict(re.findall(r"(?m)^    (?:readonly )?property \w+ (\w+): (.*)$", block))
        handlers = {name[0].lower() + name[1:]: body for name, body in re.findall(r"(?m)^    on(\w+)Changed: (.*)$", block)}
        self.assertTrue(set(handlers) <= set(bound) and handlers, handlers)

        def reads(js, seen=()):
            names = set(re.findall(r"[A-Za-z_]\w*", js))
            for n in names - set(seen):
                if n in functions or n in bound:
                    names |= reads(functions.get(n) or bound[n], (*seen, *names))
            return names

        for name, body in handlers.items():
            written = set(re.findall(r"(\w+) = ", body))
            self.assertTrue(written, name)
            self.assertFalse(written & reads(bound[name]), f"{name} is bound to what its own handler writes")

    def test_the_collection_check_looks_every_two_seconds_while_a_deck_plays(self):
        main = packs.SERVICES_MAIN
        self.assertIn("Timer { interval: root.scGcPlaying ? 2000 : root.scGcIdle ? 2000 : 500; repeat: true; running: true; onTriggered: root.scGcCheck() }", main)
        m = re.search(r"(?m)^\tfunction scGcCheck\(\) \{", main)
        body = main[m.start():main.index("\n\t}", m.end()) + 3]
        self.assertEqual(body.count("scGcPlaying = true"), 1)
        if not shutil.which("node"):
            return
        got = self._node(f"""
const root = globalThis;
var scGcState = {{armed: true, quietSince: 0, lastRun: -Infinity, loadSig: 0, loadSeq: 0, loadAt: 0, followAt: 0}}, scGcProps = null, scGcIdle = false, scGcPlaying = false,
    scGcLoadSeq = 0, scGcRuns = 0, scGcLastMs = 0, scShadowDisplay = {{}}, scShadowPrev = {{}}, now = 1e6, runs = [], playing = false;
Date.now = () => now; globalThis.gc = () => runs.push(now);
const scTr = p => p.endsWith("/PlayState") ? {{get state() {{ return playing }}}} : p.endsWith("/Play") ? {{state: false}} : p.endsWith("/TrackLength") ? {{unnormalized: 9}} : null;
{body}
const wait = ms => {{ const end = now + ms; let n = 0; while (now < end) {{ now += scGcPlaying ? 2000 : scGcIdle ? 2000 : 500; n++; scGcCheck() }} return n }};
wait(20000); const start = runs.length;
playing = true; wait(4000); const looks = wait(60000); const during = runs.length - start;
playing = false; const stop = now; wait(8000);
console.log(JSON.stringify([start, looks, during, runs.length - start, runs[runs.length - 1] - stop]));
""")
        self.assertEqual(got[:4], [2, 30, 0, 1])       # start-up collects; 30 looks a minute; never while it plays; once after the stop
        self.assertLessEqual(got[4], 4000)


class LinkedPlayersCostTest(unittest.TestCase):
    """Hunt 2026-12-23 (two linked SC5000, real 5.4.0 Engine): what the screens do for the other player's decks took 35 to 40 ms of the
    main thread a second on every linked player: the same objects asked for 25 times a second, and every answer of the other player
    worked out the lines of all four decks again, this player's own too."""

    def _function(self, name):
        m = re.search(r"(?m)^\tfunction " + name + r"\([^\n]*\) \{", packs.SERVICES_MAIN)
        self.assertIsNotNone(m, name)
        line = packs.SERVICES_MAIN[m.start():packs.SERVICES_MAIN.index("\n", m.start())]
        return line if line.rstrip().endswith("}") else packs.SERVICES_MAIN[m.start():packs.SERVICES_MAIN.index("\n\t}", m.end()) + 3]

    def _node(self, script):
        r = subprocess.run(["node", "-e", script], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        return json.loads(r.stdout)

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_an_answer_about_one_deck_wakes_the_lines_of_that_deck_only(self):
        main = packs.SERVICES_MAIN
        names = re.findall(r"(?m)^\tproperty var (scShadowHead\d?): ", main)
        handlers = dict(re.findall(r"(?m)^\ton(ScShadowHead\d?)Changed: (.*)$", main))
        share = self._function("scShadowHeadShare") if "function scShadowHeadShare(" in main else ""
        got = self._node(f"""
// QML in small: a binding is worked out again when a property it read has been written, a handler runs at the write.
const root = globalThis, values = {{}}, readers = {{}}, bindings = [], scShadowEmptyObject = {{}};
let reading = null;
const handlers = {{{", ".join(json.dumps(k[0].lower() + k[1:]) + ": () => { " + v + " }" for k, v in handlers.items())}}};
for (const n of {json.dumps(names)}) {{
    values[n] = n === "scShadowHead" ? {{}} : null; readers[n] = new Set();
    Object.defineProperty(globalThis, n, {{get() {{ if (reading) readers[n].add(reading); return values[n] }},
        set(v) {{ values[n] = v; if (handlers[n]) handlers[n](); const wake = [...readers[n]]; readers[n].clear(); wake.forEach(b => b.run()) }}}});
}}
{share}
{self._function("scShadowHeadOf")}
const bind = (deck, f) => {{ const b = {{deck: deck, times: 0, run() {{ b.times++; const was = reading; reading = b; try {{ b.value = f(scShadowHeadOf(deck)) }} finally {{ reading = was }} }}}}; bindings.push(b); b.run(); return b }};
for (const d of [1, 2, 3, 4]) {{ bind(d, h => h.liveBpm || 0); bind(d, h => h.title || "") }}
const count = f => {{ bindings.forEach(b => b.times = 0); f(); return [1, 2, 3, 4].map(d => bindings.filter(b => b.deck === d).reduce((n, b) => n + b.times, 0)) }};
const show = () => [1, 2, 3, 4].map(d => bindings.filter(b => b.deck === d).map(b => b.value));
const out = {{}};
out.arrive = count(() => {{ scShadowHead = {{2: {{title: "A", liveBpm: 128}}, 4: {{title: "B", liveBpm: 124}}}} }});
out.tempo = count(() => {{ scShadowHead = {{2: {{title: "A", liveBpm: 128.4}}, 4: {{title: "B", liveBpm: 124}}}} }});
out.shown = show();
out.gone = count(() => {{ scShadowHead = {{4: {{title: "B", liveBpm: 124}}}} }});
out.after = show();
out.text = scShadowHeadOf("4").title;
console.log(JSON.stringify(out));
""")
        self.assertEqual(got["tempo"], [0, 2, 0, 0])       # Deck 2's tempo moved: nothing of Decks 1, 3 and 4 is worked out
        self.assertEqual(got["arrive"], [0, 2, 0, 2])
        self.assertEqual(got["gone"], [0, 2, 0, 0])
        self.assertEqual(got["shown"], [[0, ""], [128.4, "A"], [0, ""], [124, "B"]])
        self.assertEqual(got["after"], [[0, ""], [0, ""], [0, ""], [124, "B"]])
        self.assertEqual(got["text"], "B")

    def test_no_line_of_a_deck_hangs_on_all_four_decks_headers(self):
        old = packs.ROOT
        try:
            packs.ROOT = "Skins/Embedded/"
            edits = packs.edits(False)
        finally:
            packs.ROOT = old
        for rel, edit in edits.items():
            if not rel.endswith("EmbeddedMain.qml"):
                for new in [edit] if isinstance(edit, str) else [pair[-1] for pair in edit]:   # a whole file, or (old, new)
                    self.assertNotRegex(new, r"\bscShadowHead\b", rel)
        self.assertNotRegex(self._function("scSlotIcon"), r"\bscShadowHead\b")   # asked by every deck's title line

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_the_phase_meter_is_asked_for_once_a_second_and_again_when_engine_made_a_new_one(self):
        got = self._node(f"""
let now = 5000, asked = 0, looked = 0;
Date.now = () => now;
globalThis.scPhaseMeterKept = {{}};
const make = n => ({{n: n, enabled: true, active: true, isAligned: false, phaseOffset: 0}});
let meters = {{1: make(1), 3: make(3)}};
const views = {{getPhaseMeter(i) {{ asked++; return meters[i + 1] || null }}}};
Object.defineProperty(globalThis, "PlanckGUI", {{get() {{ looked++; return {{views: views}} }}}});
{self._function("scPhaseMeterOf")}
const out = {{}};
for (let i = 0; i < 25; i++) {{ scPhaseMeterOf(1); scPhaseMeterOf(3); now += 40 }}
out.second = asked; out.right = [scPhaseMeterOf(1).n, scPhaseMeterOf(3).n, scPhaseMeterOf(2)];
meters[1].phaseOffset = 0.25; out.live = scPhaseMeterOf(1).phaseOffset;       // the object itself, never a copy of its values
now += 100; scPhaseMeterOf(1);
const gone = meters[1]; meters[1] = make(11); for (const k of ["enabled", "active", "isAligned", "phaseOffset"]) delete gone[k];
out.anew = scPhaseMeterOf(1).n;                                               // Engine deleted the old one: at once
meters[1] = make(12); now += 1000; out.later = scPhaseMeterOf(1).n;           // replaced without being deleted: within a second
now -= 60000; out.back = scPhaseMeterOf(1).n;                                 // the clock was set back
console.log(JSON.stringify(out));
""")
        self.assertLessEqual(got.pop("second"), 2)
        self.assertEqual(got, {"right": [1, 3, None], "live": 0.25, "anew": 11, "later": 12, "back": 12})

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_the_position_a_deck_draws_is_asked_for_every_time_with_few_lookups(self):
        got = self._node(f"""
let looked = 0, asked = 0, item = {{currentPosition: 1}};
const gui = {{waveformPositionItem(d) {{ asked++; return d === 1 ? item : null }}}};
Object.defineProperty(globalThis, "PlanckGUI", {{configurable: true, get() {{ looked++; return gui }}}});
{self._function("scWaveformPositionOf")}
const first = scWaveformPositionOf(1); item = {{currentPosition: 2}};           // a layout switch made the items again
const out = [first.currentPosition, scWaveformPositionOf(1).currentPosition, scWaveformPositionOf(2), asked, looked / 3];
delete globalThis.PlanckGUI;
out.push(scWaveformPositionOf(1));
console.log(JSON.stringify(out));
""")
        self.assertEqual(got[:4] + got[5:], [1, 2, None, 3, None])
        self.assertLessEqual(got[4], 2)


class Gen1PerfAndModesQmlTest(unittest.TestCase):
    """Gen-1 scene-graph reduction, idle polling, UI-busy yielding, and 4-level Performance Mode QML tests."""

    def test_shadow_and_hint_layers_are_lazy_loaded(self):
        stub = "import QtQuick 2.15\nItem {\n    id: rootItem\n    property int deckIndex: 1\n}\n"
        for kind in ("waveform", "overview", "track", "performance"):
            out = packs.shadow_layer(stub, kind, ring=(kind == "waveform"))
            self.assertIn(f'objectName: "EngineX_ShadowLoader_{kind}"', out)
            self.assertIn("id: scDisplayLoader", out)
            self.assertIn("!root.scMinimalVisuals", out)
        hint_out = packs.hint_layer(stub)
        self.assertIn("id: scHintLoader", hint_out)
        self.assertIn("active: typeof root !== \"undefined\" && !!root && !root.scMinimalVisuals && (root.scRemoteLoad || root.scHintAt > 0)", hint_out)

    def test_settings_copy_adaptive_polling_and_dedup(self):
        src = (Path(__file__).resolve().parents[1] / "ui-mod/settings_copy.qml").read_text(encoding="utf-8")
        self.assertIn("property string scCopyLastRaw:", src)
        self.assertIn("property string scShareLastRaw:", src)
        self.assertIn("interval: root.scCopyPollActive ? 1000 : 15000", src)
        self.assertIn('running: root.scPerformanceMode !== "ultra"', src)

    def test_performance_mode_entry_and_ultra_stub(self):
        self.assertIn('objectName: "EngineX_PerformanceMode"', packs.PERFORMANCE_MODE_ENTRY)
        self.assertIn('values: ["Standard", "Club", "Minimal", "Ultra"]', packs.PERFORMANCE_MODE_ENTRY)
        self.assertIn("scSetPerformanceMode", packs.SERVICES_MAIN)
        self.assertIn("scNotifyUIBusy", packs.SERVICES_MAIN)
        self.assertIn("If-None-Match", packs.SERVICES_MAIN)
        self.assertIn("scUiPoll.status === 304", packs.SERVICES_MAIN)
        self.assertIn('property string scPerformanceMode: "ultra"', packs.ULTRA_MAIN)
        self.assertNotIn("Timer {", packs.ULTRA_MAIN)
        self.assertNotIn("\n\tComponent.onCompleted:", packs.ULTRA_MAIN)
        self.assertIn("\n\tQtObject {\n\t\tComponent.onCompleted:", packs.ULTRA_MAIN)

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_ui_poll_304_and_ui_busy_throttle(self):
        main = packs.SERVICES_MAIN
        m_call = re.search(r"(?m)^\tfunction scCall\([^\n]*\) \{.*?\n\t\}", main, re.S)
        m_reply = re.search(r"(?m)^\tfunction scUiPollReply\([^\n]*\) \{.*?\n\t\}", main, re.S)
        m_busy = re.search(r"(?m)^\tfunction scNotifyUIBusy\([^\n]*\) \{.*?\n\t\}", main, re.S)
        self.assertIsNotNone(m_call)
        self.assertIsNotNone(m_reply)
        self.assertIsNotNone(m_busy)
        script = (
            r'''
const assert = require("node:assert/strict");
const root = globalThis;
var scUiPoll = null, scUiPollAt = 0, scUiDigest = "abc", scUiEtag = '"abc"', scUiAppliedAt = Date.now();
var scScope = "", scScopePending = 0, scUiPollScope = "", scPerformanceMode = "standard";
var scUiBusyAt = 0, scUiBusyXhr = null;
let ensured = 0, applied = 0, sentHeaders = {}, busyPosts = [];
function scEnsureTidal() { ensured++; }
function scApply() { applied++; }
class XMLHttpRequest {
    constructor() { this.readyState = 0; this.reqHeaders = {}; }
    open(m, u) { this.m = m; this.u = u; this.readyState = 1; }
    setRequestHeader(k, v) { this.reqHeaders[k] = v; sentHeaders[k] = v; }
    getResponseHeader(k) { return (this.respHeaders || {})[k] || null; }
    send() { if (this.u.includes("/ui-busy")) { busyPosts.push(this.u); this.readyState = 4; } }
    abort() { this.readyState = 0; }
}
'''
            + m_call.group(0)
            + "\n"
            + m_reply.group(0)
            + "\n"
            + m_busy.group(0)
            + r'''
scCall("");
assert.equal(sentHeaders["If-None-Match"], '"abc"');
scUiPoll.readyState = 4; scUiPoll.status = 304;
scUiPollReply();
assert.equal(applied, 0, "304 must skip JSON parse and scApply");
assert.equal(ensured, 1, "304 still runs scEnsureTidal");

scNotifyUIBusy("browse");
scNotifyUIBusy("scroll"); // throttled within 800ms
assert.equal(busyPosts.length, 1);
assert(busyPosts[0].endsWith("kind=browse"));
scPerformanceMode = "ultra";
scUiBusyAt = 0;
scNotifyUIBusy("layer"); // suppressed in Ultra
assert.equal(busyPosts.length, 1);
'''
        )
        res = subprocess.run(["node", "-e", script], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_a_finger_on_the_list_is_browsing_too(self):
        """The knob raised the CPU's floor and made background readers wait; a finger on the list or its scroll bar did not."""
        old_root, packs.ROOT = packs.ROOT, "Skins/Embedded/"
        try:
            edits = packs.edits(False)[packs.ROOT + "Views/BrowseView/Components/TrackList.qml"]
        finally:
            packs.ROOT = old_root
        head = "            onContentYChanged: {\n"
        moved = [new for old, new in edits if old.startswith(head)]
        self.assertEqual(len(moved), 1, "nothing is told while a finger moves the list")
        script = (
            'const assert = require("node:assert/strict"); let told = [], fetched = 0\n'
            "function checkFetchMore() { fetched++ }\n"
            "function moved(root) {\n" + moved[0][len(head):] + "}\n"
            "moved({scNotifyUIBusy: k => told.push(k)})\n"
            'assert.deepEqual(told, ["scroll"])\n'
            "moved(undefined); moved({})\n"
            'assert.equal(told.length, 1); assert.equal(fetched, 3, "stock\'s own work goes on")\n'
        )
        res = subprocess.run(["node", "-e", script], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)


if __name__ == "__main__":
    unittest.main()
