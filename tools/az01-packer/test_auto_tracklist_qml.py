"""Auto Tracklist on Record (#199): the generated pack code follows Engine's recorder and tells stream-sync about it.

The pack's own property declarations, functions, timer and recorder connection run in Node, one simulated second per
timer tick. Engine's recorder is a model of what the real PRIME 4 Engine 5.4.0 did in auto-tracklist-sandbox.sh: Recorder/Active
stays true after a failed recording, FileName is Engine's own name until the DJ types one and is empty again by the time the
recording is saved, and RecordTime reads 00:00:00 before the first recording, then MM:SS, and stands still while paused. A fader's
unnormalized value runs to 127 and the level after the crossfader is in dB there (0 is fully open), so only .value tells.
"""
import importlib.util
import json
import re
import subprocess
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("build_packs_auto_tracklist", REPO / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)

FUNCTIONS = ("scHintAudible", "scDeckAudibleOnMaster", "scSetPost", "scSetSend", "scRecSeconds", "scRecNamed", "scRecEnd", "scRecorderStep", "scSyncBroadcastMeta")
PROPERTIES = ("scBroadcastOn", "scAutoTracklist", "scAudibleSince", "scReportedTracks", "scLastBroadcastTrack",
              "scRec", "scRecChecked", "scSetPosts", "scSetWaiting", "scSetBusy")


def pack():
    """The generated QML, cut into what Node can run. A piece the pack does not have is left out, not made up."""
    src = bp.SERVICES_MAIN
    funcs, props = {}, {}
    for name in FUNCTIONS:
        at = src.find(f"\tfunction {name}(")
        if at >= 0:
            line = src[at:src.index("\n", at)]
            funcs[name] = (line if line.endswith("}") else src[at:src.index("\n\t}", at) + 3]).strip()
    for name in PROPERTIES:
        m = re.search(rf"^\tproperty \w+ {name}: ([^\n]*?)(?: //[^\n]*)?$", src, re.M)
        if m:
            props[name] = m.group(1)
    timer = re.search(r"\n\tTimer \{\n\t\tinterval: 1000; repeat: true\n\t\trunning: ([^\n]*scAutoTracklist[^\n]*)\n\t\tonTriggered: ([^\n]*)\n\t\}", src)
    link = re.search(r"\n\tConnections \{\n\t\ttarget: ([^\n]*recordingViewController[^\n]*)\n\t\tfunction onStateChanged\(\) (\{[^\n]*\})\n\t\}", src)
    named = re.search(r"\n\tConnections \{\n\t\ttarget: ([^\n]*Recorder/FileName[^\n]*)\n\t\tfunction onStringChanged\(\) (\{[^\n]*\})\n\t\}", src)
    return {"funcs": funcs, "props": props, "timer": timer.groups(), "link": link.groups() if link else None, "named": named.groups() if named else None}


HARNESS = r"""
const assert = require('node:assert/strict')
const pack = PACK
let clock = 1766400000000
Date.now = () => clock
const RecordingViewStateController = {DriveSelect: 0, Ready: 1, Recording: 2, Paused: 3, Stopped: 4, ClearPrompt: 5, FilenamePrompt: 6, Result: 7, Normalising: 9}
const S = RecordingViewStateController

const props = {}
const tr = (path, init) => props[path] = Object.assign(props[path] || {}, init)
function level(d, v) {
    tr(`/Engine/Mixer/Channel${d}/Volume/Level`, {value: v, unnormalized: Math.round(v * 127)})
    tr(`/Engine/Mixer/Channel${d}/Crossfader/PostCrossfadeLevel`, {value: v, unnormalized: v > 0 ? 20 * Math.log10(v) : -Infinity})
}
tr('/Engine/Mixer/Recorder/Active', {state: false})
tr('/Engine/Mixer/Recorder/FileName', {string: ''})
tr('/Engine/Mixer/Recorder/RecordTime', {string: '00:00:00'})
tr('/Engine/Mixer/Recorder/RecordTimeDecimals', {string: '0'})
for (let d = 1; d <= 4; d++) {
    tr(`/Engine/Deck${d}/PlayState`, {state: false})
    tr(`/Engine/Mixer/Channel${d}/Line`, {state: false})
    level(d, 1)
    tr(`/Engine/Deck${d}/Track/SongName`, {string: ''})
    tr(`/Engine/Deck${d}/Track/ArtistName`, {string: ''})
}

const posts = []            // what stream-sync received, in order
let server = 200            // its answer; 0: it is restarting
class XMLHttpRequest {
    open(method, url) { this.path = method + ' ' + url.replace('http://127.0.0.1:8080/v1/enginex/', '') }
    send() {
        if (server === 200) posts.push(this.path)
        if (server === 'hangs') return void hung.push(this)
        this.readyState = 4; this.status = server
        if (this.onreadystatechange) pending.push(() => this.onreadystatechange())
    }
}
const pending = [], hung = []
const settle = () => { while (pending.length) pending.shift()() }

const recorder = {state: S.DriveSelect}
const Planck = {recordingViewController: recorder}
const root = {scHasMixer: true, scUiLoaded: true, scDeckLocked: () => false, scShadowHeldBy: () => false,
    scTr: p => props[p] || null, scPlainTitle: t => t}
root.root = root
for (const [name, init] of Object.entries(pack.props)) root[name] = eval('(' + init + ')')
const inPack = code => new Function('root', 'Planck', 'RecordingViewStateController', 'XMLHttpRequest', 'with (root) { return ' + code + ' }')(root, Planck, S, XMLHttpRequest)
for (const [name, code] of Object.entries(pack.funcs)) root[name] = inPack('(' + code + ')')
const running = inPack('(() => ' + pack.timer[0] + ')'), triggered = inPack('(function() { ' + pack.timer[1] + ' })')
const linked = pack.link ? inPack('(() => ' + pack.link[0] + ')') : () => null
const changed = pack.link ? inPack('(function() ' + pack.link[1] + ')') : () => {}

const nameLinked = pack.named ? inPack('(() => ' + pack.named[0] + ')') : () => null
const nameChanged = pack.named ? inPack('(function() ' + pack.named[1] + ')') : () => {}
function fileName(name) {
    const f = props['/Engine/Mixer/Recorder/FileName']
    f.string = name
    if (nameLinked() === f) nameChanged()
}

let recorded = 0            // tenths of a second in the WAV
function seconds(n) {
    for (let i = 0; i < n * 10; i++) {
        clock += 100
        if (recorder.state === S.Recording) recorded++
        const s = Math.floor(recorded / 10), two = v => String(v).padStart(2, '0')
        const hours = Math.floor(s / 3600)
        props['/Engine/Mixer/Recorder/RecordTime'].string = (hours ? [hours] : []).concat(Math.floor(s / 60) % 60, s % 60).map(two).join(':')
        props['/Engine/Mixer/Recorder/RecordTimeDecimals'].string = String(recorded % 10)
        if (i % 10 === 9 && running()) { triggered(); settle() }
    }
}
function state(name) {
    if (name === 'Recording' && recorder.state !== S.Paused) {
        recorded = 0
        props['/Engine/Mixer/Recorder/RecordTime'].string = '00:00:00'
        props['/Engine/Mixer/Recorder/Active'].state = true
        fileName('Session-0001.wav')
    }
    if (name === 'Result') fileName('')
    recorder.state = S[name]
    if (linked() === recorder) { changed(); settle() }
}
function play(deck, title) {
    props[`/Engine/Deck${deck}/Track/SongName`].string = title
    props[`/Engine/Deck${deck}/Track/ArtistName`].string = 'DJ'
    props[`/Engine/Deck${deck}/PlayState`].state = true
}
const halt = deck => { props[`/Engine/Deck${deck}/PlayState`].state = false }
function save(name) { state('FilenamePrompt'); seconds(3); fileName(name); state('Normalising'); state('Result'); seconds(1); state('Ready') }
const take = () => posts.splice(0).map(p => {
    const [path, query] = p.replace('POST ', '').split('?'), q = new URLSearchParams(query)
    return path === 'tracklist' ? {rec: q.get('recorderActive'), id: q.get('recording'), saved: q.get('saved'), name: q.get('name')}
        : {title: q.get('title'), id: q.get('recording'), pos: q.get('recPos') === null ? null : Number(q.get('recPos')), only: q.get('recOnly')}
})
const near = (got, want) => assert.ok(got !== null && got >= want - 0.05 && got <= want + 1.05, `position ${got}, wanted ${want}`)
"""


class AutoTracklistOnRecordTest(unittest.TestCase):
    def node(self, scenario):
        p = subprocess.run(["node", "-"], input=HARNESS.replace("PACK", json.dumps(pack()), 1) + scenario, text=True, capture_output=True)
        self.assertEqual(p.returncode, 0, p.stderr[-2500:] + p.stdout[-500:])

    def test_a_recording_with_a_pause(self):
        """Start, tracks at their place in the WAV and the DJ's name reach stream-sync; the pause does not count."""
        self.node(r"""
root.scAutoTracklist = true
play(1, 'One')
seconds(30)
state('Ready'); take()
state('Recording')
const start = clock
seconds(20)
state('Paused'); play(2, 'Only in the pause'); seconds(20); halt(2); play(3, 'Two'); seconds(40)
state('Recording')
seconds(10); halt(1); play(4, 'Three'); seconds(5)
state('Stopped'); seconds(5); play(1, 'After the end'); seconds(5)
save('My Set #1')
const got = take(), rec = got.filter(p => p.rec || p.id)
assert.ok(rec.length, 'nothing about the recording was sent')
assert.deepEqual(rec.map(p => p.title || p.rec), ['1', 'One', 'Two', 'Three', '0'])
assert.ok(Math.abs(rec[0].id - start) <= 1000, 'the recording starts at ' + rec[0].id + ', not ' + start)
assert.equal(new Set(rec.map(p => p.id)).size, 1)
near(rec[1].pos, 0); near(rec[2].pos, 20); near(rec[3].pos, 30)
assert.deepEqual([rec[4].saved, rec[4].name], ['1', 'My Set #1'])
""")

    def test_only_what_is_heard(self):
        """The fader, the crossfader and the line input decide, for the recording and for the Live Stream's titles alike."""
        for switch in ("scAutoTracklist", "scBroadcastOn"):
            with self.subTest(switch):
                self.node(f"root.{switch} = true" + r"""
state('Ready'); seconds(1); state('Recording')
level(1, 0); play(1, 'Fader down')
props['/Engine/Mixer/Channel2/Line'].state = true; play(2, 'Channel on its line input')
play(3, 'Full level'); level(4, 0.5); play(4, 'Half way')
seconds(5)
assert.deepEqual(take().filter(p => p.title).map(p => p.title), ['Full level', 'Half way'])
level(1, 1); seconds(5)
assert.deepEqual(take().filter(p => p.title).map(p => p.title), ['Fader down'])
""")

    def test_two_recordings_in_a_row_and_what_is_not_saved(self):
        self.node(r"""
root.scAutoTracklist = true
play(1, 'One')
state('Ready'); seconds(2); take()
state('Recording'); seconds(5); state('Stopped'); save('A')
state('Recording'); seconds(5); state('Stopped'); state('ClearPrompt'); seconds(2); state('Ready'); seconds(2)
state('Recording'); seconds(5); state('Result'); seconds(2); state('DriveSelect'); seconds(5) // the drive is full: no name was asked for
const got = take().filter(p => p.rec || p.id)
assert.deepEqual(got.map(p => (p.title || p.rec) + ':' + (p.saved || '')), ['1:', 'One:', '0:1', '1:', 'One:', '0:', '1:', 'One:', '0:1'])
assert.equal(new Set(got.map(p => p.id)).size, 3)
assert.deepEqual([got[2].name, got[8].name], ['A', 'Session-0001.wav'])
assert.equal(root.scRec, null, 'Recorder/Active stays on after a full drive; the set must still end')
""")

    def test_switch_on_in_the_middle_and_off_again(self):
        self.node(r"""
play(1, 'One')
state('Ready'); state('Recording')
const start = clock
seconds(300)
assert.deepEqual(take(), [], 'the switch is off')
root.scAutoTracklist = true
seconds(5); halt(1); play(2, 'Two'); seconds(5)
let got = take().filter(p => p.rec || p.id)
assert.deepEqual(got.map(p => p.title || p.rec), ['1', 'One', 'Two'])
assert.ok(Math.abs(got[0].id - start) <= 1000, '00:00 is where the WAV starts')
near(got[1].pos, 300); near(got[2].pos, 305)
halt(2); seconds(3700); play(3, 'Three'); seconds(3)
near(take().filter(p => p.title)[0].pos, 4010)
root.scAutoTracklist = false
seconds(3)
got = take()
assert.deepEqual(got.map(p => [p.rec, p.saved]), [['0', null]])
state('Stopped'); save('x')
assert.deepEqual(take(), [])
""")

    def test_stream_sync_restarts(self):
        """Nothing is lost or out of order while stream-sync is away, and the last post goes out with every switch off."""
        self.node(r"""
root.scAutoTracklist = true
state('Ready'); seconds(1); take()
state('Recording'); seconds(2)
server = 0
play(1, 'One'); seconds(5); halt(1); play(2, 'Two'); seconds(5); state('Stopped'); save('Late')
assert.equal(posts.length, 1)
server = 503; seconds(2)
root.scAutoTracklist = false
server = 200; seconds(2)
const got = take().filter(p => p.rec || p.id)
assert.deepEqual(got.map(p => p.title || p.rec), ['1', 'One', 'Two', '0'])
near(got[1].pos, 2); near(got[2].pos, 7)
assert.equal(running(), false)
""")

    def test_stream_sync_hangs(self):
        """A post without an answer goes out again, and its late answer does not take the next one for sent."""
        self.node(r"""
root.scAutoTracklist = true
state('Ready'); seconds(1); take()
server = 'hangs'
state('Recording'); play(1, 'One'); seconds(10)
assert.equal(hung.length, 1, 'one post at a time')
server = 200; seconds(10)
const late = hung.pop()
late.readyState = 4; late.status = 200; late.onreadystatechange()
seconds(2)
assert.deepEqual(take().filter(p => p.rec || p.id).map(p => p.title || p.rec), ['1', 'One'])
""")

    def test_beside_a_live_stream(self):
        """The stream keeps its titles; what it already has goes to the recording only."""
        self.node(r"""
root.scBroadcastOn = root.scAutoTracklist = true
state('Ready')
play(1, 'One'); seconds(10); play(2, 'Two'); seconds(10)
assert.deepEqual(take().filter(p => p.title).map(p => [p.title, p.id]), [['One', null], ['Two', null]])
state('Recording'); seconds(3); halt(1); play(3, 'Three'); seconds(3)
const got = take().filter(p => p.title)
assert.deepEqual(got.map(p => [p.title, p.only]), [['One', '1'], ['Two', '1'], ['Three', null]])
near(got[0].pos, 0); near(got[1].pos, 0); near(got[2].pos, 3)
assert.equal(root.scLastBroadcastTrack, 'DJ - Three')
state('Stopped'); save('x'); take()
halt(2); play(4, 'Four'); seconds(3)
assert.deepEqual(take(), [{title: 'Four', id: null, pos: null, only: null}])
""")

    def test_engine_started_again(self):
        """A set of the Engine before this one is closed once; a player without a mixer never looks at the recorder."""
        self.node(r"""
root.scAutoTracklist = true
root.scUiLoaded = false; seconds(3)
assert.deepEqual(take(), [])
root.scUiLoaded = true; seconds(3)
assert.deepEqual(take(), [{rec: '0', id: null, saved: null, name: null}])
root.scHasMixer = false
play(1, 'One'); state('Recording'); seconds(5)
assert.deepEqual(take(), [])
""")


if __name__ == "__main__":
    unittest.main()
