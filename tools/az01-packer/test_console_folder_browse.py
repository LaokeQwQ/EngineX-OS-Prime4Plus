#!/usr/bin/env python3
"""The "Browse" button of the Traktor / Serato import in the Web Console (pkg/webui/index.html, #505), the page's own
functions in Node: one level at a time, the way back up, the picked folder handed to the import exactly as it is named,
and what the sheet says when the drive or the folder is gone."""
import json
import re
import shutil
import subprocess
import unittest
from pathlib import Path

PAGE = Path(__file__).resolve().parents[2] / "pkg/webui/index.html"
NODE = shutil.which("node")

STUBS = r"""
class El {
  constructor(tag) { this.tag = tag; this.children = []; this.textContent = this.value = this.className = this.type = ''; this.disabled = this.hidden = this.open = this.checked = false; this.dataset = {} }
  append(...c) { this.children.push(...c) }
  replaceChildren(...c) { this.children = c }
  showModal() { this.open = true }
  close() { this.open = false; this.onclose && this.onclose() }
  get text() { return this.textContent + this.children.map(c => c.text).join('') }
}
const els = {}, $ = id => els[id] || (els[id] = new El(id)), document = {createElement: tag => new El(tag)};
globalThis.HTMLDialogElement = El;
const icon = n => Object.assign(new El('icon'), {dataset: {n}}), t = k => k, srvText = m => 'said:' + m, closeSheet = d => d.close();
let notices = [], lastDrives = [{name: 'CARD'}, {name: 'GIGS'}], asked = [], sent = [], broken = '', busy;
const notice = m => notices.push(m), confirm = async () => true, showDrives = async () => {}, action = f => busy = f(), T = {};
const tree = {'': ['Music'], 'Music': ['Sets'], 'Music/Sets': [' spaced ', 'Müller 100% #1', '中文 🔥'], 'Music/Sets/Müller 100% #1': [],
  'Engine Library/Music': ['Artist']};
const api = async p => {
  asked.push(p); if (broken) throw Error(broken);
  const q = new URLSearchParams(p.slice(p.indexOf('?') + 1)), at = q.get('folder');
  if (!(at in tree)) throw Error('the folder is not there');
  return {folders: tree[at], more: at === 'Engine Library/Music'};
};
const post = async p => { sent.push(p); return {tracks: []} };
"""

WALK = r"""
(async () => {
  const say = {}, rows = () => $('folderRows').children.map(r => r.children.map(c => c.tag === 'icon' ? '<' + c.dataset.n + '>' : c.text).join(''));
  const tap = async name => { $('folderRows').children.find(r => r.text === name).onclick(); await new Promise(setImmediate) };
  const seen = () => ({path: $('folderPath').textContent, rows: rows(), use: $('folderUse').textContent, off: $('folderUse').disabled, note: $('folderSay').textContent});
  $('tkOn').checked = true; $('tkDrive').value = 'CARD';
  await browseFolders(); say.top = seen(); say.open = $('folderDlg').open; say.q = asked[0];
  await tap('Music'); await tap('Sets'); say.sets = seen(); await tap('Müller 100% #1'); say.deep = seen();
  await tap('folderUp'); say.up = seen().path;
  await tap('Müller 100% #1'); await useFolder(); say.picked = $('tkFolder').value; say.shut = !$('folderDlg').open;
  runTraktor(true); await busy; say.sent = sent.pop();
  await browseFolders(); say.again = seen().path; closeSheet($('folderDlg'));       // opens where the field points
  $('tkFolder').value = $('tkFolder').picked = 'Music/Sets/ spaced '; runTraktor(true); await busy; say.spaced = sent.pop();
  $('tkFolder').value = '  Music  '; runTraktor(true); await busy; say.typed = sent.pop();
  $('tkFolder').value = 'no/such'; asked = []; await browseFolders(); say.unknown = seen(); say.unknownAsked = asked.length; closeSheet($('folderDlg'));
  $('tkFolder').value = 'Engine Library/Music'; await browseFolders(); say.engine = seen(); await tap('folderUp'); say.engineUp = seen().path; closeSheet($('folderDlg'));
  // the drive is pulled while the list is open: a tap says so, and so does "use"
  $('tkFolder').value = ''; await browseFolders(); broken = 'the drive is no longer there'; await tap('Music'); say.pulled = seen(); closeSheet($('folderDlg'));
  broken = ''; await browseFolders(); broken = 'the drive is no longer there'; await useFolder(); say.pulledUse = seen(); say.stillOpen = $('folderDlg').open;
  say.kept = $('tkFolder').value; closeSheet($('folderDlg')); broken = '';
  // the NAS asks for the NAS
  $('tkDrive').value = '@nas'; asked = []; await browseFolders(); say.nas = {q: asked[0], ...seen()}; closeSheet($('folderDlg'));
  // no drive: nothing opens
  $('tkDrive').value = ''; notices = []; await browseFolders(); say.noDrive = [notices, $('folderDlg').open];
  console.log(JSON.stringify(say));
})().catch(e => { console.log(e.stack); process.exit(1) })
"""


class FolderBrowseTest(unittest.TestCase):
    @unittest.skipUnless(NODE, "needs node")
    def test_browse_walks_picks_and_says_what_is_gone(self):
        page = PAGE.read_text(encoding="utf-8")
        block = re.search(r"^// #505: Browse beside the folder path\..*?^if\(typeof HTMLDialogElement[^\n]*$", page, re.M | re.S)
        self.assertIsNotNone(block, "the page has no Browse")
        run = re.search(r"^const runTraktor=.*$", page, re.M)[0]
        out = subprocess.run([NODE, "-e", "\n".join([STUBS, run, block[0], WALK])], capture_output=True, text=True, timeout=30)
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        say = json.loads(out.stdout)
        self.assertEqual(say["q"], "traktor/folders?drive=CARD&folder=")
        self.assertTrue(say["open"])
        self.assertEqual(say["top"], {"path": "CARD", "rows": ["Music<r>"], "use": "folderWhole", "off": False, "note": ""})
        self.assertEqual(say["sets"]["rows"], ["<l>folderUp", " spaced <r>", "Müller 100% #1<r>", "中文 🔥<r>"])
        self.assertEqual(say["deep"], {"path": "CARD / Music / Sets / Müller 100% #1", "rows": ["<l>folderUp"], "use": "folderUse", "off": False,
                                       "note": "folderNone"})
        self.assertEqual(say["up"], "CARD / Music / Sets")
        self.assertEqual(say["picked"], "Music/Sets/Müller 100% #1")
        self.assertTrue(say["shut"])
        self.assertEqual(say["sent"], "traktor/import?drive=CARD&folder=Music%2FSets%2FM%C3%BCller%20100%25%20%231&folderExact=1&preview=1")
        self.assertEqual(say["again"], "CARD / Music / Sets / Müller 100% #1")
        self.assertEqual(say["spaced"], "traktor/import?drive=CARD&folder=Music%2FSets%2F%20spaced%20&folderExact=1&preview=1")
        self.assertEqual(say["typed"], "traktor/import?drive=CARD&folder=Music&preview=1")
        self.assertEqual((say["unknown"]["path"], say["unknown"]["rows"], say["unknownAsked"]), ("CARD", ["Music<r>"], 2))
        self.assertEqual(say["engine"]["note"], "folderMore")
        self.assertEqual(say["engineUp"], "CARD")
        self.assertEqual((say["pulled"]["note"], say["pulled"]["off"], say["pulled"]["rows"]), ("said:the drive is no longer there", True, ["<l>folderUp"]))
        self.assertEqual((say["pulledUse"]["note"], say["pulledUse"]["off"], say["stillOpen"], say["kept"]),
                         ("said:the drive is no longer there", True, True, ""))
        self.assertEqual((say["nas"]["q"], say["nas"]["path"], say["nas"]["use"]), ("traktor/folders?source=nas&folder=", "NAS", "folderWholeNAS"))
        self.assertEqual(say["noDrive"], [["chooseDrive"], False])

    @unittest.skipUnless(NODE, "needs node")
    def test_another_drive_empties_the_path(self):
        page = PAGE.read_text(encoding="utf-8")
        own = [re.search(r"^\$\('tkDrive'\)\.onchange=.*$", page, re.M)[0]]
        script = "const els={tkDrive:{dataset:{},value:'GIGS'},tkFolder:{value:'Music'}},$=id=>els[id];\n" + own[0] + \
            "\n$('tkDrive').onchange();console.log(JSON.stringify($('tkFolder').value))"
        out = subprocess.run([NODE, "-e", script], capture_output=True, text=True, timeout=30)
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertEqual(json.loads(out.stdout), "")


if __name__ == "__main__":
    unittest.main()
