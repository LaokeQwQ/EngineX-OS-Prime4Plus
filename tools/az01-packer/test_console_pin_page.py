"""#470: a PIN of one's own in the Web Console (pkg/webui/index.html, "Open this console on a phone"), in a real browser at a phone's width.

The page runs with the deck answered by the script below; the test types and taps and looks at what the page asks the deck for and what it says. Needs
chromium. CONSOLE_PIN_SHOTS=<directory> keeps a picture of every scene.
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

BEFORE = """<script>
const SCENE=%s,sent=[],deck=Object.assign({pin:false,rests:false,browsers:1},SCENE.deck);
window.fetch=async(url,o)=>{const u=new URL(url,'http://deck/'),post=o&&o.method==='POST',say=(v,status)=>new Response(JSON.stringify(v),{status:status||200});
 if(u.pathname.endsWith('/signin')){if(post){const v=JSON.parse(o.body);sent.push(v);
   if('pin' in v){if(v.pin&&!/^\\d{4,12}$/.test(v.pin))return say({error:'the PIN needs 4 to 12 digits'},400);deck.pin=!!v.pin;deck.rests=false}
   if(v.signOutOthers)deck.browsers=1}
  else sent.push('asked');
  return say(deck)}
 if(u.pathname.endsWith('/ui'))return say({version:'5.4.0.5',language:SCENE.lang,featuresOff:[],capabilities:{}});
 return new Response('{}',{status:404})};
localStorage.setItem('enginex-console-lang',SCENE.lang);
</script>"""
AFTER = """<script>
(async()=>{
 const wait=ms=>new Promise(r=>setTimeout(r,ms)),out={steps:[]},$q=q=>document.querySelector(q),seen=e=>!!e&&!e.hidden&&e.getClientRects().length>0;
 try{
  await wait(600);out.before=sent.splice(0);
  location.hash='s-remote.reach';await wait(600);
  for(const s of [null,...SCENE.steps]){
   if(s!==null){if(s.startsWith('type '))$q('#pinNew').value=s.slice(5);else{const e=$q(s);if(!seen(e))throw new Error('nothing to tap: '+s);e.click()}await wait(150)}
   const c=$q('#pinCard');
   out.steps.push({state:$q('#pinState').textContent,field:$q('#pinNew').value,remove:seen($q('#pinRemove')),others:seen($q('#signOutOthers')),notice:$q('#notice').textContent,words:c.innerText,sent:sent.splice(0),
    wide:c.scrollWidth-c.clientWidth,seen:seen(c)})}
 }catch(e){out.error=String(e)}
 $q('#pinCard').scrollIntoView({block:'center'});
 const p=document.createElement('pre');p.id='answer';p.hidden=true;p.textContent=JSON.stringify(out);document.body.append(p);document.title='done'})()
</script>"""


def scene(name, steps=(), lang="en", **deck):
    page = INDEX.read_text(encoding="utf-8")
    page = page.replace("<title>", BEFORE % json.dumps({"deck": deck, "steps": list(steps), "lang": lang}) + "<title>", 1).replace("</html>", AFTER + "</html>", 1)
    with tempfile.TemporaryDirectory(prefix="cpin-", ignore_cleanup_errors=True) as d:
        (Path(d) / "page.html").write_text(page, encoding="utf-8")
        args = [CHROMIUM, "--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run", "--hide-scrollbars", "--force-device-scale-factor=2", "--window-size=500,1000", "--virtual-time-budget=30000",
                f"--user-data-dir={d}/u"]
        shots = os.environ.get("CONSOLE_PIN_SHOTS")
        if shots:
            subprocess.run(args + [f"--screenshot={shots}/{name}.png", f"file://{d}/page.html"], capture_output=True, timeout=120)
        dom = subprocess.run(args + ["--dump-dom", f"file://{d}/page.html"], capture_output=True, text=True, timeout=120).stdout
    m = re.search(r'<pre id="answer"[^>]*>(.*?)</pre>', dom, re.S)
    assert m, dom[-400:]
    out = json.loads(m.group(1).replace("&lt;", "<").replace("&gt;", ">").replace("&amp;", "&"))
    assert "error" not in out, out["error"]
    return out


@unittest.skipUnless(CHROMIUM, "chromium is not installed")
class ConsolePin(unittest.TestCase):
    def test_a_pin_is_set_changed_and_taken_away(self):
        out = scene("set", ["#pinSave", "type 12", "#pinSave", "type 2468", "#pinSave", "#signOutOthers", "#pinRemove"], browsers=3)
        self.assertEqual(out["before"], [], "asked for before anybody opened the place")
        first, empty, _, short, _, done, alone, gone = out["steps"]
        self.assertEqual((first["sent"], first["state"], first["remove"], first["others"], first["seen"]), (["asked"], "No PIN set · Signed in: 3", False, True, True))
        self.assertEqual((empty["sent"], empty["notice"]), ([], "The PIN needs 4 to 12 digits"))
        self.assertEqual((short["sent"], short["notice"], short["state"], short["field"]), ([{"pin": "12"}], "The PIN needs 4 to 12 digits", first["state"], "12"))
        self.assertEqual((done["sent"], done["notice"], done["state"], done["field"], done["remove"]), ([{"pin": "2468"}], "Saved", "PIN is set · Signed in: 3", "", True))
        self.assertEqual((alone["sent"], alone["state"], alone["others"]), ([{"signOutOthers": True}], "PIN is set · Signed in: 1", False))
        self.assertEqual((gone["sent"], gone["state"], gone["remove"]), ([{"pin": ""}], "No PIN set · Signed in: 1", False))
        self.assertTrue(all(s["wide"] <= 0 for s in out["steps"]))

    def test_every_language_says_that_the_pin_rests(self):
        english = None
        for lang, word in (("en", "rests after ten wrong tries"), ("zh-Hans", "已暂停"), ("zh-Hant", "已暫停"), ("es", "en pausa")):
            with self.subTest(lang=lang):
                s = scene("rests-" + lang, lang=lang, pin=True, rests=True, browsers=2)["steps"][0]
                self.assertIn(word, s["state"])
                self.assertTrue(s["remove"] and s["others"] and s["seen"])
                self.assertLessEqual(s["wide"], 0)
                lines = set(s["words"].split("\n"))
                english = english or lines
                self.assertTrue(lang == "en" or not lines & english, lines & english)


if __name__ == "__main__":
    unittest.main()
