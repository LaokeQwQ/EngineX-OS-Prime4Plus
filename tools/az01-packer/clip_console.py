#!/usr/bin/env python3
"""Sandbox only (clip-console.sh), never shipped: a phone's browser that films the Web Console picture by picture, and the browser of a phone
and of a laptop that take the pictures of it (--pictures).

Each picture of the film is one screenshot. Between two of them the page is moved on by exactly one picture's time: a finger's scroll by its
place on the curve, the page's own transitions through their clock. So the film is even however slow the host draws, and shows what a phone
shows. What is tapped is tapped with a real touch.
"""
import argparse
import asyncio
import base64
import json
import os
import shutil
import subprocess
import tempfile
import time

import websockets

WIDTH, HEIGHT, SCALE = 390, 844, 2

# Holds every transition at the film's time.
CLOCK = """window.__clip={t:0,seen:new Map(),tick(ms){this.t+=ms;for(const a of document.getAnimations()){if(!this.seen.has(a)){this.seen.set(a,this.t-ms);a.pause()}
const end=a.effect.getComputedTiming().endTime,at=this.t-this.seen.get(a);if(end===Infinity||at<end)a.currentTime=at;else{this.seen.delete(a);a.finish()}}}}"""


class Phone:
    def __init__(self, args, lang="en", width=WIDTH, height=HEIGHT, phone=True):
        self.a, self.n, self.serial, self.waiting = args, 0, 0, {}
        self.lang, self.width, self.height, self.phone = lang, width, height, phone
        self.dir = tempfile.mkdtemp(prefix="clip-")
        browser = shutil.which("chromium") or shutil.which("chromium-headless-shell")
        self.proc = subprocess.Popen([browser, "--headless=new", "--no-sandbox", "--disable-gpu", "--hide-scrollbars", "--remote-debugging-port=0", "--user-data-dir=" + self.dir,
                                      "--disable-background-networking", "--force-color-profile=srgb", "about:blank"], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
        self.address = next(line.split()[-1] for line in self.proc.stderr if "DevTools listening on" in line)

    async def open(self, other=None):
        self.ws = await websockets.connect(self.address, max_size=None)
        self.reader = asyncio.create_task(self.read())
        self.session = None
        target = (await self.call("Target.createTarget", url="about:blank"))["targetId"]
        self.session = (await self.call("Target.attachToTarget", targetId=target, flatten=True))["sessionId"]
        await self.call("Page.enable")
        await self.call("Network.enable")
        await self.call("Emulation.setDeviceMetricsOverride", width=self.width, height=self.height, deviceScaleFactor=SCALE, mobile=self.phone)
        if self.phone:
            await self.call("Emulation.setTouchEmulationEnabled", enabled=True, maxTouchPoints=1)
        await self.call("Network.setCookie", name="stream_sync", value=self.a.token, url=self.a.url)
        await self.call("Page.navigate", url=other or self.a.url + "/?lang=" + self.lang)
        if other:
            return await self.until("document.readyState==='complete'&&[...document.images].every(i=>i.complete&&i.naturalWidth)")
        await self.until("document.readyState==='complete'&&typeof lastUI==='object'&&lastUI&&seenSessions&&seenDrives&&lastMods&&lastJobs", 20)
        await asyncio.sleep(1)
        await self.js("document.documentElement.style.scrollBehavior='auto';" + CLOCK)

    async def read(self):
        async for raw in self.ws:
            m = json.loads(raw)
            f = self.waiting.pop(m.get("id"), None)
            if f:
                f.set_result(m)

    async def call(self, method, **params):
        self.serial += 1
        m = {"id": self.serial, "method": method, "params": params}
        if self.session:
            m["sessionId"] = self.session
        f = self.waiting[self.serial] = asyncio.get_running_loop().create_future()
        await self.ws.send(json.dumps(m))
        r = await asyncio.wait_for(f, 60)
        if "error" in r:
            raise RuntimeError("%s: %s" % (method, r["error"]))
        return r["result"]

    async def place(self, address):
        """A place of the page by its own address: s-music.drop, s-deck.sound; empty = the first screen."""
        await self.js("go('%s')" % address)
        await self.settle()

    async def settle(self):
        """The page as it stands when its own movements are over."""
        await self.js("document.fonts.ready.then(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))))")
        await self.js("document.getAnimations().forEach(a=>{try{a.finish()}catch(e){a.cancel()}})")
        await asyncio.sleep(.25)

    async def js(self, code):
        r = await self.call("Runtime.evaluate", expression=code, awaitPromise=True, returnByValue=True)
        if "exceptionDetails" in r:
            raise RuntimeError(code[:200] + "\n" + json.dumps(r["exceptionDetails"])[:900])
        return r["result"].get("value")

    async def shot(self, name=None):
        data = (await self.call("Page.captureScreenshot", format="png", optimizeForSpeed=True))["data"]
        if name is None:
            self.n += 1
            name = "f/%05d.png" % self.n
        with open(os.path.join(self.a.out, name), "wb") as f:
            f.write(base64.b64decode(data))

    async def frame(self, y=None):
        await self.js("%s__clip.tick(%f)" % ("" if y is None else "scrollTo(0,%f);" % y, 1000 / self.a.fps))
        await self.shot()

    async def hold(self, seconds):
        for _ in range(round(seconds * self.a.fps)):
            await self.frame()

    async def top(self, find, at):
        """Where to scroll so that the element stands `at` CSS pixels below the upper edge."""
        return await self.js("(()=>{const r=(%s).getBoundingClientRect();return Math.max(0,Math.min(document.documentElement.scrollHeight-innerHeight,scrollY+r.top-%f))})()" % (find, at))

    async def scroll(self, to, seconds):
        start, n = await self.js("scrollY"), max(1, round(seconds * self.a.fps))
        for i in range(1, n + 1):
            x = i / n
            await self.frame(start + (to - start) * (x * x * x * (x * (6 * x - 15) + 10)))

    async def tap(self, find):
        box = await self.js("(()=>{const r=(%s).getBoundingClientRect();return [r.left+r.width/2,r.top+r.height/2]})()" % find)
        await self.call("Input.dispatchTouchEvent", type="touchStart", touchPoints=[{"x": box[0], "y": box[1]}])
        await self.frame()
        await self.frame()
        await self.call("Input.dispatchTouchEvent", type="touchEnd", touchPoints=[])

    async def slide(self, find, start, end, seconds):
        """A slider pulled from one place to another (0 to 1 of its length). With the pointer: headless Chromium reports every second move of
        an emulated touch at half its place."""
        r = await self.js("(()=>{const r=(%s).getBoundingClientRect();return [r.left,r.width,r.top+r.height/2]})()" % find)
        x = lambda v: r[0] + 10 + (r[1] - 20) * v
        await self.call("Input.dispatchMouseEvent", type="mousePressed", x=x(start), y=r[2], button="left", buttons=1, clickCount=1)
        n = round(seconds * self.a.fps)
        for i in range(1, n + 1):
            k = i / n
            await self.call("Input.dispatchMouseEvent", type="mouseMoved", x=x(start + (end - start) * k * k * (3 - 2 * k)), y=r[2], button="left", buttons=1)
            await self.frame()
        await self.call("Input.dispatchMouseEvent", type="mouseReleased", x=x(end), y=r[2], button="left", buttons=0, clickCount=1)

    async def go(self, find, seconds):
        """A tap on a link of the page's own menu, which scrolls there smoothly."""
        start = await self.js("scrollY")
        await self.tap(find)
        await self.until("scrollY!=%f" % start)
        end = await self.js("(()=>{const y=scrollY;scrollTo(0,%f);return y})()" % start)
        await self.scroll(end, seconds)

    async def until(self, condition, most=8):
        """Waits, without a picture, for an answer of the service (on a phone in the same network it takes milliseconds)."""
        for _ in range(most * 20):
            if await self.js("!!(%s)" % condition):
                return
            await asyncio.sleep(.05)
        raise RuntimeError("never true: " + condition)

    def close(self):
        self.proc.kill()
        self.proc.wait()
        shutil.rmtree(self.dir, ignore_errors=True)


async def look(p):
    """--look: a place of the page as one long picture, and its text: for whoever writes the scene."""
    if p.a.place:
        await p.place(p.a.place)
    h = await p.js("document.documentElement.scrollHeight")
    data = (await p.call("Page.captureScreenshot", format="png", captureBeyondViewport=True, clip={"x": 0, "y": 0, "width": p.width, "height": min(h, 8000), "scale": .5}))["data"]
    open(p.a.out + "/look.png", "wb").write(base64.b64decode(data))
    print(h, await p.js(p.a.look) if p.a.look != "-" else "")


SHOT_DIR = {"en": "en", "zh-Hans": "zh-CN", "zh-Hant": "zh-TW"}
LAPTOP = (1280, 800)
ROW = "document.querySelector('[data-toggle=%s],[data-num=%s],#%s').closest('.setting')"

# The pictures of the website: the page's own address of the place on a phone and on a laptop, and what stands there before the picture is
# taken (every condition is waited for; nothing is drawn or changed). <name>.png is the laptop, <name>-phone.png the phone.
PICTURES = {
    "14-webui-console": ("", "s-music", "lastJobs.jobs.some(j=>['matching','downloading','analyzing','importing'].includes(j.state))", None),
    "15-webui-wifi-drop": ("s-music.drop", "s-music.drop", "$('dropDrive').options.length&&$('dropStoreText').textContent", None),
    "24b-spotify-source-console": ("s-music.spotify", "s-music.spotify", "$('spState').textContent", "$('spotifySource').closest('.card')"),
    "35-webui-stems-manager": ("s-files.stems", "s-files.stems", "document.querySelectorAll('#stemsRows .row,#stemsRows>*').length>5", None),
    "36-webui-analyze-library": ("s-files.analyze", "s-files.analyze", "$('libraryAnalyzeCard').open", None),
    "45-webui-serato-import": ("s-files.traktor", "s-files.traktor", "$('tkProgram').value==='serato'&&$('tkOn').checked&&$('tkDrive').value==='GIGS'&&!$('tkSlotsRow').offsetHeight", None),
    "37-webui-community-mods": ("s-more", "s-more", "document.querySelectorAll('#communityRows .row').length>5", None),
    "42-webui-deck-settings": ("s-deck", "s-deck.sound", "lastUI.board", None),
}


def chosen(a):
    return [n for n in PICTURES if a.pictures == "all" or any(n.startswith(x) for x in a.pictures.split(","))]


async def quiet(a):
    """Until nothing is under way any more: the other pictures have to say the same whenever they are taken."""
    p = Phone(a)
    try:
        await p.open()
        await p.until("lastJobs.jobs.every(j=>['done','error'].includes(j.state))", 60)
    finally:
        p.close()


async def fill(p):
    """What the pictures show besides the drive: three songs of a playlist that were sent to the unit, downloaded and analysed, and a fourth
    that is still under way: the first screen names it."""
    await p.place("s-music.soundcloud")
    await p.js("$('browse').click()")
    await p.until("document.querySelectorAll('#rows .row').length>3")
    await p.js("[...document.querySelectorAll('#rows .row')].find(r=>r.textContent.includes('Friday Warm-Up')).querySelector('button').click()")
    await p.until("document.querySelectorAll('#rows [data-track] button').length>4")
    await p.js("[...document.querySelectorAll('#rows [data-track] button')].slice(0,3).forEach(b=>b.click())")
    await p.until("lastJobs.jobs.length>2&&lastJobs.jobs.every(j=>['done','error'].includes(j.state))", 90)
    if "14-webui-console" in chosen(p.a):
        await p.js("document.querySelectorAll('#rows [data-track] button')[3].click()")
        await p.until("lastJobs.jobs.some(j=>j.state==='analyzing')", 30)
    print("songs sent:", await p.js("lastJobs.jobs.map(j=>j.state+(j.error?': '+j.error:'')).join(', ')"))


FRONT = """<!doctype html><style>*{margin:0}body{width:1200px;height:760px;position:relative}img{position:absolute;display:block}
.l{left:0;top:0;width:1060px;border-radius:14px;box-shadow:0 0 0 2px #3a4650}.p{right:0;bottom:0;width:318px;border-radius:34px;box-shadow:0 0 0 9px #0b1012,0 0 0 11px #4a565f}</style>
<img class=l src="14-webui-console.png"><img class=p style="right:12px;bottom:12px" src="14-webui-console-phone.png">"""


async def front(a, lang):
    """The phone in front of the laptop, as one picture for the READMEs (nothing around it is painted)."""
    here = os.path.join(a.out, SHOT_DIR[lang])
    with open(here + "/front.html", "w") as f:
        f.write(FRONT)
    p = Phone(a, lang, 1200, 760, False)
    try:
        await p.open("file://" + here + "/front.html")
        await p.call("Emulation.setDefaultBackgroundColorOverride", color={"r": 0, "g": 0, "b": 0, "a": 0})
        data = (await p.call("Page.captureScreenshot", format="webp", quality=90))["data"]
        with open(here + "/14-webui-console-front.webp", "wb") as f:
            f.write(base64.b64decode(data))
    finally:
        p.close()
        os.remove(here + "/front.html")


async def pictures(a, lang, phone, names):
    size = (WIDTH, HEIGHT) if phone else LAPTOP
    p = Phone(a, lang, *size, phone)
    try:
        await p.open()
        for name in names:
            small, large, ready, at = PICTURES[name]
            await p.place(small if phone else large)
            await p.until(ready, 20)
            await p.js("scrollTo(0,%s)" % (("(%s).getBoundingClientRect().top+scrollY-150" % at) if at and phone else "0"))
            await p.settle()
            await p.shot("%s/%s%s.png" % (SHOT_DIR[lang], name, "-phone" if phone else ""))
    finally:
        p.close()


async def take_pictures(a):
    for d in SHOT_DIR.values():
        os.makedirs(os.path.join(a.out, d), exist_ok=True)
    p, start = Phone(a), time.time()
    try:
        await p.open()
        await fill(p)
    finally:
        p.close()
    print("sent and analysed: %.0f s" % (time.time() - start))
    start = time.time()
    first, rest = [n for n in chosen(a) if n.startswith("14")], [n for n in chosen(a) if not n.startswith("14")]
    for names in (first, rest):
        if names is rest and first and rest:
            await quiet(a)
        if names:
            await asyncio.gather(*(pictures(a, lang, phone, names) for lang in SHOT_DIR for phone in (True, False)))
    if first:
        await asyncio.gather(*(front(a, lang) for lang in SHOT_DIR))
    print("pictures: %.0f s" % (time.time() - start))


async def main():
    q = argparse.ArgumentParser()
    q.add_argument("--url", required=True)
    q.add_argument("--token", required=True)
    q.add_argument("--out", required=True)
    q.add_argument("--fps", type=int, default=30)
    q.add_argument("--look")
    q.add_argument("--place", default="")
    q.add_argument("--pictures")
    q.add_argument("--scene", default="console")
    a = q.parse_args()
    if a.pictures:
        return await take_pictures(a)
    shutil.rmtree(a.out + "/f", ignore_errors=True)
    os.makedirs(a.out + "/f")
    p = Phone(a)
    try:
        await p.open()
        await (look(p) if a.look else globals()["scene_" + a.scene](p))
        print(p.n, "pictures")
    finally:
        p.close()


async def scene_console(p):
    """The page of a PRIME 4: the first screen, two songs of a playlist sent to the unit, a setting found by its name, another language."""
    area = "document.querySelectorAll('.nav a')[%d]"
    arrow = "document.querySelectorAll('#rows [data-track] button:not([hidden])')[%d]"
    await p.hold(1.3)
    await p.tap(area % 0)
    await p.hold(1.1)
    await p.tap("document.querySelector('[data-provider=soundcloud]')")
    await p.until("document.querySelectorAll('#rows .row').length>3")
    await p.hold(.7)
    await p.tap("[...document.querySelectorAll('#rows .row')].find(r=>r.textContent.includes('Friday Warm-Up')).querySelector('button')")
    await p.until("document.querySelectorAll('#rows [data-track]').length>4")
    await p.hold(.8)
    await p.tap(arrow % 0)
    await p.until("lastJobs.jobs.length>0")
    await p.hold(.5)
    await p.tap(arrow % 0)
    await p.hold(1.8)
    await p.tap(area % 2)
    await p.hold(.8)
    await p.tap("$('find')")
    for letter in "eq":
        await p.call("Input.insertText", text=letter)
        await p.hold(.2)
    await p.until("$('s-deck').classList.contains('finding')")
    await p.js("$('find').blur()")
    await p.hold(.5)
    await p.tap("document.querySelector('[data-toggle=outputEq]').closest('label')")
    await p.until("lastUI.outputEq")
    await p.hold(1.2)
    await p.tap("document.querySelector('.brand a')")
    await p.hold(.7)
    for language in ("zh-Hans", "en"):
        await p.tap("$('langBtn')")
        await p.hold(.5)
        await p.tap("document.querySelector('#langDlg [data-lang=%s]')" % language)
        await p.hold(.4)
        await p.tap("$('langDone')")
        await p.hold(1.2)


if __name__ == "__main__":
    asyncio.run(main())
