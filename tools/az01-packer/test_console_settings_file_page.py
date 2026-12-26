"""Discussion 554: the settings as a file on the phone (pkg/webui/index.html, "Save and load my settings"), in a real browser at a phone's width.

The page runs with the deck answered by the script below; the test chooses files and taps, and looks at what the page asks the deck for and what it says.
Needs chromium. SETTINGS_FILE_SHOTS=<directory> keeps a picture of every scene.
"""
import json
import os
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

INDEX = Path(__file__).resolve().parents[2] / "pkg/webui/index.html"
CHROMIUM = next(filter(None, map(shutil.which, ("chromium", "chromium-headless-shell", "google-chrome", "chromium-browser"))), None)
FILE = {"enginex": "settings", "version": 1, "saved": "2026-12-25T11:40:00Z", "model": "SCLIVE4", "settings": "lang=es\n"}

BEFORE = """<script>
const SCENE=%s,sent=[];let kept=false;
window.fetch=async(url,o)=>{const u=new URL(url,'http://deck/'),post=o&&o.method==='POST',say=(v,status)=>new Response(JSON.stringify(v),{status:status||200});
 if(u.pathname.endsWith('/settings-file')){sent.push([u.search,o.body&&o.body!=='{}'?JSON.parse(o.body).model:'']);
  if(u.search==='')kept=true;if(u.search==='?undo=1')kept=false;return say(Object.assign({saved:'2026-12-25T11:40:00Z',model:'SCLIVE4',sameModel:true,changed:[],skipped:[],views:0,midi:0,noMidiMapper:false},SCENE.answer,{undo:kept}))}
 if(u.pathname.endsWith('/ui')){sent.push(['ui','']);return say({version:'5.4.0.5',language:SCENE.lang,featuresOff:[],capabilities:{}})}
 return new Response('{}',{status:404})};
localStorage.setItem('enginex-console-lang',SCENE.lang);
</script>"""
AFTER = """<script>
(async()=>{
 const wait=ms=>new Promise(r=>setTimeout(r,ms)),out={steps:[]},$q=q=>document.querySelector(q),seen=e=>!!e&&!e.hidden&&e.getClientRects().length>0;
 try{
  await wait(600);location.hash='s-help.backup';await wait(500);sent.length=0;
  out.link=[$q('#bkSave').getAttribute('href'),$q('#bkSave').hasAttribute('download'),seen($q('#bkSave'))];
  for(const s of SCENE.steps){
   // The file's words come from here: the browser reads a file outside the virtual clock below, and on a busy machine that clock had run out first.
   if(s.startsWith('file ')){Blob.prototype.text=async()=>s.slice(5);const d=new DataTransfer();d.items.add(new File([s.slice(5)],'mine.json',{type:'application/json'}));$q('#bkFile').files=d.files;await $q('#bkFile').onchange()}
   else{const e=$q(s);if(!seen(e))throw new Error('nothing to tap: '+s);e.click()}
   await wait(250);
   const c=$q('#bkCard');
   out.steps.push({state:seen($q('#bkState'))?$q('#bkState').textContent:'',load:seen($q('#bkLoad')),undo:seen($q('#bkUndo')),notice:$q('#notice').textContent,sent:sent.splice(0),wide:c.scrollWidth-c.clientWidth,words:c.innerText})}
 }catch(e){out.error=String(e)}
 $q('#bkCard').scrollIntoView({block:'center'});
 const p=document.createElement('pre');p.id='answer';p.hidden=true;p.textContent=JSON.stringify(out);document.body.append(p);document.title='done'})()
</script>"""


def scene(name, steps, lang="en", **answer):
    page = INDEX.read_text(encoding="utf-8")
    page = page.replace("<title>", BEFORE % json.dumps({"answer": answer, "steps": list(steps), "lang": lang}) + "<title>", 1).replace("</html>", AFTER + "</html>", 1)
    with tempfile.TemporaryDirectory(prefix="cset-", ignore_cleanup_errors=True) as d:
        (Path(d) / "page.html").write_text(page, encoding="utf-8")
        args = [CHROMIUM, "--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run", "--hide-scrollbars", "--force-device-scale-factor=2", "--window-size=500,1000", "--virtual-time-budget=30000",
                f"--user-data-dir={d}/u"]
        shots = os.environ.get("SETTINGS_FILE_SHOTS")
        if shots:
            subprocess.run(args + [f"--screenshot={shots}/{name}.png", f"file://{d}/page.html"], capture_output=True, timeout=120)
        dom = subprocess.run(args + ["--dump-dom", f"file://{d}/page.html"], capture_output=True, text=True, timeout=120).stdout
    m = re.search(r'<pre id="answer"[^>]*>(.*?)</pre>', dom, re.S)
    assert m, dom[-400:]
    out = json.loads(m.group(1).replace("&lt;", "<").replace("&gt;", ">").replace("&amp;", "&"))
    assert "error" not in out, out["error"]
    return out


@unittest.skipUnless(CHROMIUM, "chromium is not installed")
class SettingsFilePage(unittest.TestCase):
    def test_looked_at_loaded_and_undone(self):
        out = scene("done", ["file " + json.dumps(FILE), "#bkLoad", "#bkUndo"], changed=["language", "waveform", "micFx"], views=1, midi=2)
        self.assertEqual(out["link"], ["/api/settings-file", True, True])
        look, done, undone = out["steps"]
        self.assertEqual(look["sent"], [["?look=1", "SCLIVE4"]], "a file that is chosen changes nothing")
        self.assertIn("From SC LIVE 4, saved ", look["state"])
        self.assertIn("Settings that change: 3", look["state"])
        self.assertIn("Saved views: 1 · MIDI presets: 2", look["state"])
        self.assertTrue(look["load"] and not look["undo"])
        self.assertEqual(done["sent"][0], ["", "SCLIVE4"])
        self.assertIn(["ui", ""], done["sent"], "the page shows the settings it has now")
        self.assertIn("Switch the unit off and on once", done["state"])
        self.assertTrue(done["undo"] and not done["load"])
        self.assertEqual(undone["sent"][0], ["?undo=1", ""])
        self.assertIn("as they were before", undone["state"])
        self.assertFalse(undone["undo"] or undone["load"])

    def test_another_model_and_a_file_that_is_none(self):
        other, none, broken = scene("other", ["file " + json.dumps(FILE), 'file {"enginex":"logs"}', "file no json"], sameModel=False, changed=["waveform"], skipped=["micFx", "micFxAmount"])["steps"]
        self.assertIn("It is from another model", other["state"])
        self.assertIn("left out: 2", other["state"])
        for s in (none, broken):
            self.assertEqual((s["sent"], s["state"], s["load"], s["notice"]), ([], "", False, "This is not a file with EngineX settings"))

    def test_nothing_to_change(self):
        s = scene("same", ["file " + json.dumps(FILE)])["steps"][0]
        self.assertIn("already has these settings", s["state"])
        self.assertFalse(s["load"])

    def test_every_language(self):
        english = None
        for lang in ("en", "zh-Hans", "zh-Hant", "es"):
            with self.subTest(lang=lang):
                s = scene("look-" + lang, ["file " + json.dumps(FILE)], lang=lang, sameModel=False, changed=["language"], skipped=["micFx"], views=1)["steps"][0]
                lines = set(s["words"].split("\n")) - {""}
                english = english or lines
                self.assertTrue(lang == "en" or not lines & english, lines & english)
                self.assertLessEqual(s["wide"], 0)
                self.assertTrue(s["load"])


if __name__ == "__main__":
    unittest.main()
