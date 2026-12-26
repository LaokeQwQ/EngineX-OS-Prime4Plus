"""#514: when engine-ui-guard switched the Mods off because the interface did not start with them, the deck says so, once per start.
Runs the generated status code of the EngineX pack in Node: the notice comes from the poll the pack makes anyway (modsOff)."""

import importlib.util
import json
import re
import subprocess
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("build_packs_issue514", REPO / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)

TEXT = "EngineX started without your Mods because the screen did not start with them. See Mod Hub in the Web Console."


def function(name):
    found = re.search(r"\tfunction " + name + r"\([^)]*\) \{[\s\S]*?\n\t\}\n", bp.SERVICES_MAIN)
    return found.group(0) if found else ""


class ModsOffNoticeTest(unittest.TestCase):
    # The generated scApply reads and sets many properties of the page. A scope that knows every name keeps the test on the
    # generated code itself, with its real order of work.
    HARNESS = r"""
const {apply, check, starts} = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), out = {};
for (const [name, replies] of Object.entries(starts)) {
    const posted = [], anything = new Proxy(function () {}, {get: (t, k) => k === Symbol.toPrimitive ? () => 0 : anything, apply: () => anything, set: () => true});
    const known = {scModsOffTold: false, scLang: 'en', scT: s => known.scLang + ':' + s, Prompt: {Info: 'info', Warning: 'warning', AcceptRole: 'accept'},
        PlanckGUI: {views: {prompts: {post: p => posted.push(p)}}}, console: {warn() {}, log() {}}};
    const scope = new Proxy(known, {has: (t, k) => typeof k === 'string', get: (t, k) => k === Symbol.unscopables ? undefined : k in t ? t[k] : k in globalThis ? globalThis[k] : anything,
        set: (t, k, v) => { t[k] = v; return true }});
    const make = code => new Function('scope', 'with (scope) { return (' + code + ') }')(scope);
    if (check) known.scModsOffCheck = make(check);
    else known.scModsOffCheck = undefined;
    const run = make(apply);
    for (const reply of replies) run(reply);
    out[name] = posted;
}
console.log(JSON.stringify(out));
"""

    def test_the_deck_says_once_per_start_that_the_mods_are_off(self):
        starts = {
            "with Mods": [{"language": "en"}, {"language": "en", "volume": 1}],
            "without Mods": [{"language": "zh-Hans"}, {"language": "zh-Hans", "modsOff": True}, {"language": "zh-Hans", "modsOff": True}, {"modsOff": True}],
            "first reply already says it": [{"language": "es", "modsOff": True}],
            "Mods back on, then another change": [{"language": "en", "modsOff": True}, {"language": "en"}, {"language": "en"}],
        }
        apply = function("scApply")
        self.assertTrue(apply)
        r = subprocess.run(["node", "-e", self.HARNESS], capture_output=True, text=True,
                           input=json.dumps({"apply": apply, "check": function("scModsOffCheck"), "starts": starts}))
        self.assertEqual(r.returncode, 0, r.stderr[-1800:])
        got = json.loads(r.stdout)
        notice = lambda lang: [{"type": "info", "title": "EngineX", "message": f"{lang}:{TEXT}", "options": [{"text": f"{lang}:OK", "role": "accept"}]}]
        self.assertEqual(got, {"with Mods": [], "without Mods": notice("zh-Hans"), "first reply already says it": notice("es"),
                               "Mods back on, then another change": notice("en")})

    def test_the_notice_is_in_all_four_languages_and_makes_no_request(self):
        rows = [l.split("\t") for l in (REPO / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines() if l.startswith(TEXT + "\t")]
        self.assertEqual([len([c for c in r if c.strip()]) for r in rows], [4])
        code = function("scModsOffCheck")
        self.assertIn(f'scT("{TEXT}")', code)
        self.assertNotRegex(code, r"XMLHttpRequest|scUiPost|scRequest|Timer")


if __name__ == "__main__":
    unittest.main()
