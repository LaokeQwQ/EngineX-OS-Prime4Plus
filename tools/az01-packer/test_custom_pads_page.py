"""#573: the pads of the pad mode "Custom" in the Web Console (pkg/webui/index.html), in a real browser at a phone's width.

The page runs with the deck answered by the script below; the test taps as a DJ does and looks at what the page asks the deck for and what it shows. Needs
chromium. CUSTOM_PADS_SHOTS=<directory> keeps a picture of every scene.
"""
import json
import os
import re
import shutil
import subprocess
import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

INDEX = Path(__file__).resolve().parents[2] / "pkg/webui/index.html"
CHROMIUM = next(filter(None, map(shutil.which, ("chromium", "chromium-headless-shell", "google-chrome", "chromium-browser"))), None)
MIX = ["CUE1", "LOOP_4", "STEM_DRUMS", "STEM_VOCAL", "CUE2", "ROLL_1/2", "JUMP_BACK", "JUMP_FWD"]

BEFORE = """<script>
const SCENE=%s,sent=[];
const ui=Object.assign({version:'5.4.0.6',language:SCENE.lang||'en',padModeSlots:['Default','Default','Default','CUSTOM'],customPads:[...%s,...%s],customPadsSplit:false,rollHideTriplets:false,stemsFx:false,
 featuresOff:[],capabilities:{}},SCENE.ui);
window.fetch=async(url,o)=>{const u=new URL(url,'http://deck/'),post=o&&o.method==='POST';
 if(u.pathname.endsWith('/ui')){if(post){sent.push(u.search);for(const [k,v] of u.searchParams){if(k==='customPads')ui.customPads=v.split(',');else if(k==='customPadsSplit')ui.customPadsSplit=v==='1';else if(/^padModeSlot\\d$/.test(k))ui.padModeSlots[k.slice(-1)-1]=v}}
  return new Response(JSON.stringify(ui),{status:200})}
 return new Response('{}',{status:404})};
localStorage.setItem('lang',SCENE.lang||'en');
</script>"""
AFTER = """<script>
(async()=>{
 const wait=ms=>new Promise(r=>setTimeout(r,ms)),out={steps:[]};
 const pads=()=>[...document.querySelectorAll('.cpad')].map(e=>({text:e.innerText.replace(/\\s+/g,' ').trim(),dark:e.classList.contains('dark'),on:e.getAttribute('aria-pressed')==='true',say:e.getAttribute('aria-label'),
  box:(r=>[Math.round(r.x),Math.round(r.y),Math.round(r.width),Math.round(r.height)])(e.getBoundingClientRect())}));
 const chips=q=>[...document.querySelectorAll(q+' .chip')].filter(e=>e.offsetParent).map(e=>(e.getAttribute('aria-pressed')==='true'?'*':'')+e.textContent);
 try{
  location.hash='s-deck.hands';await wait(1200);
  for(const s of [null,...SCENE.steps]){
   if(s!==null){const e=typeof s==='number'?document.querySelectorAll('.cpad')[s]:s.startsWith('#')?document.querySelector(s):[...document.querySelectorAll('#customPadsRow .chip')].find(e=>e.textContent===s);
    if(!e)throw new Error('nothing to tap: '+s);
    if(e.tagName==='SELECT'){e.value=SCENE.value;e.onchange()}else if(e.type==='checkbox'){e.checked=!e.checked;e.onchange()}else{e.focus();e.click()}
    await wait(200)}
   const row=document.getElementById('customPadsRow');
   out.steps.push({hidden:row.hidden,split:document.getElementById('customSplitRow').hidden?null:ui.customPadsSplit,pads:pads(),sets:chips('#cpSets'),pick:chips('#customPadsPick'),words:row.innerText,sent:sent.splice(0),
    focus:document.activeElement&&document.activeElement.dataset.cp||'',wide:row.scrollWidth-row.clientWidth})}
 }catch(e){out.error=String(e)}
 document.getElementById('customPadsRow').scrollIntoView();
 const p=document.createElement('pre');p.id='answer';p.hidden=true;p.textContent=JSON.stringify(out);document.body.append(p);document.title='done'})()
</script>"""


def scene(name, steps=(), lang="en", value="", **ui):
    page = INDEX.read_text(encoding="utf-8")
    page = page.replace("<title>", BEFORE % (json.dumps({"ui": ui, "steps": list(steps), "lang": lang, "value": value}), json.dumps(MIX), json.dumps(MIX)) + "<title>", 1)
    page = page.replace("</body>", AFTER + "</body>", 1) if "</body>" in page else page + AFTER
    with tempfile.TemporaryDirectory(prefix="cpads-", ignore_cleanup_errors=True) as d:
        (Path(d) / "page.html").write_text(page, encoding="utf-8")
        args = [CHROMIUM, "--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run", "--hide-scrollbars", "--force-device-scale-factor=2", "--window-size=500,1100", "--virtual-time-budget=9000",
                f"--user-data-dir={d}/u"]
        shots = os.environ.get("CUSTOM_PADS_SHOTS")
        if shots:
            subprocess.run(args + [f"--screenshot={shots}/{name}.png", f"file://{d}/page.html"], capture_output=True, timeout=120)
        dom = subprocess.run(args + ["--dump-dom", f"file://{d}/page.html"], capture_output=True, text=True, timeout=120).stdout
    m = re.search(r'<pre id="answer"[^>]*>(.*?)</pre>', dom, re.S)
    assert m, dom[-400:]
    out = json.loads(m.group(1).replace("&lt;", "<").replace("&gt;", ">").replace("&amp;", "&"))
    assert "error" not in out, out["error"]
    return out["steps"]


FOUR = {"mixer": True, "pads": 4, "stemsFx": True, "engineStemsFx": False}
EIGHT = {"mixer": True, "pads": 8, "stemsFx": True, "engineStemsFx": False}
SCENES = {
    "four": dict(board="MIXSTREAMPROGO", capabilities=FOUR, steps=[2, "Roll", "1/4", "Two cues, vocal only, loop"]),
    "eight": dict(board="PRIME4", capabilities=EIGHT, steps=["#customSplitRow input", 9, "Loop", "16", "#customSplitRow input"]),
    "off": dict(board="PRIME4", capabilities=EIGHT, padModeSlots=["Default"] * 4, steps=["#padModeSlot2"], value="CUSTOM"),
    "player": dict(board="SC5000", capabilities={**EIGHT, "mixer": False}, customPadsSplit=True),
    "bank": dict(board="SCLIVE2", capabilities=FOUR, customPads=["STEMFX_BASS", "ROLL_1/16", "NONE", "CUE8"] * 4, steps=[0, 0, 1]),
    "engine": dict(board="SYSTEMONE", capabilities={**EIGHT, "stemsFx": False, "engineStemsFx": True}, customPads=["STEMFX_BASS"] + ["NONE"] * 15, steps=[0], lang="zh-Hans"),
    "es": dict(board="PRIME4", capabilities=EIGHT, customPadsSplit=True, steps=[8], lang="es"),
}


@unittest.skipUnless(CHROMIUM, "chromium is not installed")
class CustomPadsPageTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        with ThreadPoolExecutor(3) as pool:
            cls.seen = dict(zip(SCENES, pool.map(lambda n: scene(n, **SCENES[n]), SCENES)))

    @staticmethod
    def jobs(step):
        q = [x for x in step["sent"] if x.startswith("?customPads=")]
        assert len(q) == 1, step["sent"]
        from urllib.parse import parse_qs
        return parse_qs(q[0][1:])["customPads"][0].split(",")

    def test_four_pads(self):
        start, tapped, roll, quarter, cues = self.seen["four"]
        self.assertEqual([p["text"] for p in start["pads"]], ["Hot Cue 1", "Loop 4", "Stem Drums", "Stem Vocal", "Hot Cue 2", "Roll 1/2", "Jump − Deck’s length", "Jump + Deck’s length"])
        self.assertIn("press the pad mode button again", start["words"])
        self.assertEqual(start["pick"], [])
        self.assertEqual(start["sets"], ["*Cue, loop, Stems", "Two cues, vocal only, loop", "Stems and rolls"])
        self.assertIn("Tap a pad", start["words"])
        top, bottom = [p["box"][1] for p in start["pads"][:4]], [p["box"][1] for p in start["pads"][4:]]
        self.assertTrue(len(set(top)) == 1 == len(set(bottom)) and top[0] < bottom[0], "two rows of four")
        self.assertEqual([p["on"] for p in tapped["pads"]].index(True), 2)
        self.assertEqual(tapped["pick"], ["Hot Cue", "Loop", "Roll", "Jump −", "Jump +", "*Stem", "Stems FX", "Nothing", "Vocal", "Melody", "Bass", "*Drums", "Vocal only", "No vocal"])
        self.assertEqual(tapped["sent"], [], "a tap on a pad alone changes nothing")
        self.assertEqual(self.jobs(roll), (MIX[:2] + ["ROLL_1/2"] + MIX[3:]) * 1 + MIX, "the first Roll at once, the other pads as they were")
        self.assertEqual(roll["focus"], "cpRoll", "a keyboard stays where it was")
        self.assertEqual(self.jobs(quarter)[2], "ROLL_1/4")
        self.assertIn("in beats", quarter["words"])
        self.assertEqual(self.jobs(cues)[:8], ["CUE1", "CUE2", "STEM_ACAPELLA", "LOOP_4", "CUE3", "CUE4", "JUMP_BACK_4", "JUMP_FWD_4"])
        self.assertEqual([x for x in cues["sets"] if x[0] == "*"], ["*Two cues, vocal only, loop"])

    def test_left_and_right(self):
        start, split, tapped, loop, sixteen, same = self.seen["eight"]
        self.assertEqual((len(start["pads"]), start["split"]), (8, False))
        self.assertNotIn("Second page", start["words"])
        self.assertEqual(split["sent"], ["?customPadsSplit=1"])
        self.assertEqual(len(split["pads"]), 16)
        self.assertIn("Right deck", split["words"])
        self.assertEqual(tapped["pads"][9]["say"], "Right deck, Pad 2: Loop 4")
        self.assertEqual(loop["sent"], [], "it is a loop already")
        got = self.jobs(sixteen)
        self.assertEqual((got[:8], got[9]), (MIX, "LOOP_16"))
        self.assertEqual((same["sent"], len(same["pads"])), (["?customPadsSplit=0"], 8))

    def test_only_while_a_button_has_the_mode(self):
        off, on = self.seen["off"]
        self.assertTrue(off["hidden"] and off["split"] is None)
        self.assertEqual(on["sent"], ["?padModeSlot2=CUSTOM"])
        self.assertFalse(on["hidden"] or on["split"] is None)

    def test_a_player_has_one_deck(self):
        self.assertEqual((len(self.seen["player"][0]["pads"]), self.seen["player"][0]["split"]), (8, None))

    def test_a_pad_that_stays_dark_says_why(self):
        start, fx, _, roll = self.seen["bank"]
        self.assertEqual([p["dark"] for p in start["pads"][:4]], [True, True, True, False])
        self.assertIn("BANK", start["words"])
        self.assertIn("Profile → Playback", fx["words"])
        self.assertIn("hide triplets", roll["words"])
        self.assertEqual([x for x in roll["pick"][8:]], ["*1/16", "1/8", "1/4T", "1/4", "1/2T", "1/2", "1T", "1", "2"])
        self.assertEqual([p["dark"] for p in self.seen["engine"][0]["pads"]], [False] + [True] * 7)

    def test_languages_and_width(self):
        self.assertIn("贝斯", self.seen["engine"][1]["words"])
        self.assertIn("Deck derecho", self.seen["es"][1]["words"])
        for name, steps in self.seen.items():
            for step in steps:
                self.assertLessEqual(step["wide"], 0, name + ": wider than the phone")
                for p in step["pads"]:
                    self.assertTrue(p["box"][0] >= 0 and p["box"][0] + p["box"][2] <= 500 and p["box"][2] >= 44 and p["box"][3] >= 44, (name, p))


if __name__ == "__main__":
    unittest.main()
