"""#513: two players of an earlier version gave their streaming rows the same numbers, and Engine loads a row by its number alone. The deck
says at the press which row it loads (pkg/webui/old_numbers.go waits for it). Runs the generated function in Node."""

import importlib.util
import json
import re
import subprocess
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("build_packs_old_numbers", REPO / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)

HARNESS = r"""
const {fn, steps} = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), out = [];
let now = 1e12, row = null, index = 0;
Date.now = () => now;
class XMLHttpRequest {
    open(method, url) { this.call = [method, url] }
    send() { out[out.length - 1].push(this.call) }
}
// Engine's track list: an item model, read by role
const model = {index: (r, c) => ({r, c}), data: (at, role) => row && at.r === index && at.c === 0 ? row[role] : undefined};
const collection = {who: () => 'Collection', collectionModel: model};
const Planck = {librarianController: {collectionController: collection}};
const scTr = path => path === '/Client/Librarian/Collection/CurrentIndex' ? {unnormalized: index} : null;
const scRowToldAt = {}, root = {};
eval(fn + '\nroot.tell = scTellLoadRow');
for (const s of steps) {
    now += s.after; row = s.row; index = s.index;
    out.push([]);
    root.tell(s.deck);
}
console.log(JSON.stringify(out));
"""


class LoadRowTest(unittest.TestCase):
    def test_a_load_of_an_old_number_says_its_row_once(self):
        main = "\n".join(new for _, new in bp.edits(False)[bp.ROOT + "EmbeddedMain.qml"])
        fn = re.search(r"\tfunction scTellLoadRow\(deck\) \{[\s\S]*?\n\t\}\n", main).group(0)
        # Every way to load goes through LoadToDeck<n>, on each deck of the unit.
        self.assertRegex(main, r"model: root\.scDeckList\(\)\s+delegate: Connections \{\s+readonly property int deckIdx: parseInt\(modelData\)\s+"
                               r'target: root\.scTr\("/Client/Librarian/LoadToDeck" \+ deckIdx\)[^}]*\{ root\.scTellLoadRow\(deckIdx\) \}')

        def row(uri, song="Déjà & Vu", artist="Bob", length="03:20"):
            return {"283": uri, "257": song, "258": artist, "260": length}
        own, stick = row("streaming://TIDAL/Track/58"), row("streaming://TIDAL/Track/58", "Other", "Alice")
        steps = [
            (own, 3, 1, 1000), (own, 3, 1, 15),  # the press sets the property and Engine clears it
            (stick, 4, 2, 15),                   # another deck, at once
            (stick, 4, 1, 1000),
            (row("streaming://TIDAL/Track/1900000077"), 0, 1, 1000),  # a number of its own already
            (row("streaming://Beatport/Track/58"), 0, 1, 1000), (row(""), 0, 1, 1000), (None, 0, 1, 1000), (own, -1, 1, 1000),
        ]
        r = subprocess.run(["node", "-e", HARNESS], capture_output=True, text=True, input=json.dumps(
            {"fn": fn, "steps": [{"row": s[0], "index": s[1], "deck": s[2], "after": s[3]} for s in steps]}))
        self.assertEqual(r.returncode, 0, r.stderr[-1500:])
        url = "http://127.0.0.1:8080/v1/enginex/load-row?uri=streaming%3A%2F%2FTIDAL%2FTrack%2F58&title="
        mine, theirs = ["POST", url + "D%C3%A9j%C3%A0%20%26%20Vu&artist=Bob&length=03%3A20"], ["POST", url + "Other&artist=Alice&length=03%3A20"]
        self.assertEqual(json.loads(r.stdout), [[mine], [], [theirs], [theirs], [], [], [], [], []])


if __name__ == "__main__":
    unittest.main()
