"""#583: stock asks a mixer once how many channels it has, when it learns of it. Asked before the mixer was ready the answer never came, and the
assignment page of Engine Connect stayed empty until Engine restarted. The pack asks again until it is answered. The page's own lines run here (in
Node) against a small model of Engine's remote state, as measured in the real 5.4.0 Engine; the real thing: connect-mixer-sandbox.py, case `lost`."""
import re
import shutil
import subprocess
import unittest

from test_ui_mod import bp

PAGE = "Views/EngineConnect/EngineConnect.qml"

MODEL = r"""
const assert = require('node:assert/strict');
// a mixer: ready from a moment on. A question that reaches it earlier is lost; Engine holds a path for asked until it is taken back.
let now = 0, readyAt = 0, scMixer = "{m}", scAsked = 0, asks = 0;
const asked = new Set(), Planck = { engineConnect: { numberOfMixerChannels: 0 } };
const node = f => ({ translator: { s: "", get string() { return this.s }, set string(v) { if (v !== this.s) { this.s = v; if (v) f(v) } } } });
const nodes = {
    "/RemoteState/{m}/Unregister": node(p => asked.delete(p)),
    "/RemoteState/{m}/Register": node(p => { if (asked.has(p)) return; asked.add(p); asks++; if (now >= readyAt) Planck.engineConnect.numberOfMixerChannels = 4 }),
};
Planck.getProperty = p => nodes[p] || null;
String.prototype.arg = function (v) { return this.replace(/%\d/, v) };
nodes["/RemoteState/{m}/Register"].translator.string = "/Mixer/NumberOfChannels"; // stock's one question
@FUNCTION@
const unanswered = () => @UNANSWERED@, interval = () => @INTERVAL@;
function until(end) { while (now < end && unanswered()) { now += interval(); scAsked = scAsked + 1; scAskMixer() } }
"""


@unittest.skipUnless(shutil.which("node"), "Node is required to run the QML functions")
class EngineConnectAskTest(unittest.TestCase):
    def run_js(self, body):
        old = bp.ROOT
        try:
            bp.ROOT = "Skins/Embedded/"
            text = "".join(new for _, new in bp.edits(False)[bp.ROOT + PAGE])
        finally:
            bp.ROOT = old
        pick = lambda r: (re.search(r, text, re.S | re.M) or [None, ""])[1]
        body = body.replace("@OWNER@", pick(r"^(    function scOwner\(p\) \{.*?^    \}$)")).replace("@PAGE@", repr(" ".join(pick(r'readonly property string scLine: (.*?)\n    property Timer').split("\n"))))
        code = (MODEL.replace("@FUNCTION@", pick(r"^(    function scAskMixer\(\) \{.*?^    \}$)") or "function scAskMixer() {}")
                .replace("@UNANSWERED@", pick(r"property bool scUnanswered: (.*?)$") or "true").replace("@INTERVAL@", pick(r"interval: (Math.min\(30000.*?)$") or "1000"))
        r = subprocess.run(["node", "-e", code + body], capture_output=True, text=True, timeout=30)
        self.assertEqual(r.returncode, 0, r.stderr[-1200:])

    def test_a_lost_question_is_answered_however_late_the_mixer_is(self):
        self.run_js(r"""
for (const t of [1, 900, 2500, 40000, 600000]) {
    now = 0; readyAt = t; asked.clear(); scAsked = 0; Planck.engineConnect.numberOfMixerChannels = 0; asked.add("/Mixer/NumberOfChannels");
    until(t + 60000);
    assert.equal(Planck.engineConnect.numberOfMixerChannels, 4, "ready after " + t + " ms");
    assert.ok(now - t <= 30000, "waited " + (now - t));
}""")

    def test_quiet_while_nobody_answers(self):
        self.run_js("Planck.engineConnect.numberOfMixerChannels = 0; asks = 0; readyAt = 1e12; until(3600000); assert.ok(asks > 60 && asks < 130, String(asks));")

    def test_nothing_is_asked_without_need(self):
        self.run_js(r"""
Planck.engineConnect.numberOfMixerChannels = 4; assert.equal(unanswered(), false);
Planck.engineConnect.numberOfMixerChannels = 0; scMixer = ""; assert.equal(unanswered(), false);""")

    def test_the_log_line_tells_whose_a_channel_is_and_no_ids(self):
        """One short line in the log each unit can save: how far a player has come with the mixer."""
        self.run_js(r"""
const scMe = "{me}", scChannel = null, node2 = v => v === null ? { translator: null } : { translator: { string: v } }; // null: not there yet
const told = v => v === null ? v : JSON.stringify({ string: v, type: 8 }); // as Engine 5.4.0 hands on another unit's value
@OWNER@
assert.deepEqual([null, node2(null), node2("")].concat([",1", "", "{me},1", "{me},2", "{you},1", "{you},2"].map(v => node2(told(v)))).map(scOwner),
    ["?", "?", "?", "-", "-", "mine:A", "mine:B", "other:A", "other:B"]);
const page = @PAGE@;
const line = (o) => { const f = new Function("scMixer", "Planck", "pScChannel1", "pScChannel2", "pScChannel3", "pScChannel4", "scOwner", "scAsked", "startConnectTo", "pScNumber", "root", "return " + page);
    return f(o.mixer, { engineConnect: { numberOfMixerChannels: o.channels } }, ...o.assigned.map(told).map(node2), scOwner, o.asked, o.page, node2(o.number), o.root) };
assert.equal(line({ mixer: "{m}", channels: 4, assigned: ["{me},2", "{me},1", "{you},1", ",1"], asked: 0, page: "", number: "1", root: { scFourDeckRole: "13" } }),
    "mixer=known channels=4 assigned=mine:B/mine:A/other:A/- asked=0 page=closed player=1 role=13");
assert.equal(line({ mixer: "{m}", channels: 0, assigned: [null, null, null, null], asked: 9, page: "{m}", number: "2", root: { scFourDeckRole: "", scRoleConflict: 0 } }),
    "mixer=known channels=0 assigned=?/?/?/? asked=6+ page=open player=2 role=stock");
assert.equal(line({ mixer: "", channels: 0, assigned: [null, null, null, null], asked: 0, page: "", number: "1", root: { scFourDeckRole: "13", scRoleConflict: 2 } }),
    "mixer=none channels=0 assigned=?/?/?/? asked=0 page=closed player=1 role=13 conflict=yes");
assert.ok(!/\{/.test(line({ mixer: "{m}", channels: 4, assigned: ["{me},2", "{me},1", "{you},1", "{you},2"], asked: 0, page: "{m}", number: "1", root: {} })));""")


if __name__ == "__main__":
    unittest.main()
