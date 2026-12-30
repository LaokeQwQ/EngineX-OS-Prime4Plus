#!/usr/bin/env python3
"""The drive menus of the Web Console (pkg/webui/index.html), the page's own functions in Node: what is chosen when the drives arrive, when one is
plugged in, and when the DJ has chosen."""
import json
import re
import shutil
import subprocess
import unittest
from pathlib import Path

PAGE = Path(__file__).resolve().parents[2] / "pkg/webui/index.html"
NODE = shutil.which("node")

STUBS = r"""
class Option { constructor() { this.value = this.textContent = ''; this.disabled = this.selected = false } }
class Select { constructor() { this.options = []; this.dataset = {}; this.at = -1 }
  replaceChildren() { this.options = []; this.at = -1 }
  append(o) { this.options.push(o); if (o.selected || (this.at < 0 && !o.disabled)) this.at = this.options.length - 1 }
  get value() { return this.at < 0 ? '' : this.options[this.at].value }
  set value(v) { this.at = this.options.findIndex(o => o.value === v) }
  choose(v) { this.value = v; this.onchange && this.onchange() } }
const menus = {dropDrive: new Select, rbWbDrive: new Select, tkDrive: new Select, tkFolder: {value: ''}}, $ = id => menus[id];
const document = {createElement: () => new Option}, t = k => k, kinds = {}, gb = n => n, showStore = () => {}, renderQueue = () => {};
let lastDrives = [], seenDrives = false, answer = [];
const api = async () => answer, stick = {name: 'GIGS', kind: 'usb', free: 1}, card = {name: 'CARD', kind: 'sd', free: 2}, own = {name: 'internal', kind: 'internal', free: 3};
const say = {};
"""


class DriveMenusTest(unittest.TestCase):
    @unittest.skipUnless(NODE, "needs node")
    def test_the_import_page_starts_on_the_drive_and_keeps_what_was_chosen(self):
        page = PAGE.read_text(encoding="utf-8")
        own = [re.search(r"^function renderDrives\(\)\{.*$", page, re.M)[0], re.search(r"^async function showDrives\(\)\{.*$", page, re.M)[0]]
        own += re.findall(r"^\$\('tkDrive'\)\.onchange=.*$", page, re.M)
        script = STUBS + "\n".join(own) + r"""
(async () => {
  renderDrives(); say.first = $('tkDrive').value;                       // the page opens, nothing is known yet
  answer = [stick, own]; await showDrives(); say.arrived = $('tkDrive').value;
  answer = [stick, card, own]; await showDrives(); $('tkDrive').choose('CARD'); $('tkFolder').value = 'Music'; await showDrives(); say.chosen = $('tkDrive').value; say.kept = $('tkFolder').value;
  $('tkDrive').choose('@nas'); await showDrives(); renderDrives(); say.nas = $('tkDrive').value;
  $('tkDrive').choose('GIGS'); answer = [card, own]; await showDrives(); say.pulled = $('tkDrive').value;
  $('tkFolder').value = 'Music'; answer = []; await showDrives(); say.none = $('tkDrive').value;       // every drive is out: the NAS is all there is
  say.emptied = $('tkFolder').value;                                    // #505: the path belonged to the drive that is gone
  answer = [stick, own]; await showDrives(); say.back = $('tkDrive').value;
  console.log(JSON.stringify(say));
})()"""
        out = subprocess.run([NODE, "-e", script], capture_output=True, text=True, timeout=30)
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertEqual(json.loads(out.stdout), {"first": "@nas", "arrived": "GIGS", "chosen": "CARD", "nas": "@nas", "pulled": "CARD", "none": "@nas", "back": "GIGS", "kept": "Music", "emptied": ""})


if __name__ == "__main__":
    unittest.main()
