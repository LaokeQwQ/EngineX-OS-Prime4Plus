#!/usr/bin/env python3
"""What the Web Console could do before its redesign, it still can (pkg/webui/index.html).

testdata/console_parity.json was recorded by this file from the last page before the redesign: every id, choice, field, link and text, and what every control
asked the deck for (method, address, body) and asked the person. The tests hold today's page against that record. What is meant to differ is
listed below, each with its reason. To record from a page:

    python3 tools/az01-packer/test_console_parity.py --record <index.html> "<where it comes from>"

The browser part needs chromium. No deck and no network: console_parity.js answers for the deck and has a clock of its own, so waits cost nothing.
"""
import contextlib
import http.server
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import unittest
from html.parser import HTMLParser
from pathlib import Path

HERE = Path(__file__).resolve().parent
PAGE = HERE.parents[1] / "pkg/webui/index.html"
RECORD = HERE / "testdata/console_parity.json"
CHROMIUM = next(filter(None, map(shutil.which, ("chromium", "chromium-headless-shell", "google-chrome", "chromium-browser"))), None)

# --- what differs on purpose -----------------------------------------------------------------------------------------------------------------

# Texts of the old page that no control shows any more.
TEXTS_GONE = {
    "deckSys": "heading of the old Deck & system section; its cards now have pages of their own, with their own names",
    "groupColorFx": "old heading inside the settings card; the settings are sorted into eight pages (Sound, Effects, Stems, ...)",
    "groupHardware": "as groupColorFx",
    "groupPlayback": "as groupColorFx",
    "groupTempoPads": "as groupColorFx",
    "seconds": "the length of a track is shown as 3:41 instead of 221 s",
    "navMore": "the old fifth section; it is called Mods now, after what is in it",
    "navRemote": "the old fourth section; it is called Live now",
}
# Attributes of a field that changed.
FIELDS_CHANGED = {
    "stemsSearch": {"type": "search", "autocomplete": "off"},  # a phone shows a search key and a way to clear it
    "user": {"inputmode": "numeric", "autocomplete": "off"},   # a Deezer user ID is a number
    "micFxAmount": {"type": "range", "min": "0", "max": "100", "step": "1"},  # #493: in steps of five the page could not say the 17 % that were set on the unit
}
# What a control can send now and could only send rounded before: request then -> request now.
FINER = {"/api/ui?micFxAmount=50": "/api/ui?micFxAmount=51"}  # as in FIELDS_CHANGED
# #505: the import page starts on the drive that is plugged in; it stood on the NAS, its menu's only entry while the drives were not known yet.
FINER.update({"/api/traktor/import?source=nas&folder=" + rest: "/api/traktor/import?drive=DJ-STICK&folder=" + rest for rest in ("v-tkFolder&preview=1", "v-tkFolder", "Music%2Fx&overwrite=1")})
# Controls that are not shown themselves at any address, because something else stands for them.
STANDS_FOR = {
    "#guest": "the buttons Me and A guest on the service's page set it",
    "#libraryAnalyzeCard>summary": "the card is a page of its own; the way there is the row in Library",
    "#traktorCard>summary": "as libraryAnalyzeCard",
    "#rbWritebackCard>summary": "as libraryAnalyzeCard",
    "#relayCard>summary": "as libraryAnalyzeCard, the row is in Live",
    **{"#%s>summary" % i: "the card is a page, or a part of one, and always open" for i in ("cloudConfigCard", "cfCard", "communityMods", "gen2Card", "hfCard")},
}
# Cards with a title to unfold that are pages, or parts of a page, now: there is no title to press. None of them asked the deck for anything.
NOT_FOLDED = ["open #%s>summary" % i for i in ("cloudConfigCard", "cfCard", "communityMods", "gen2Card", "hfCard")]
# What going to a place asks for. The old page did it when its Library section was opened, and while the relay card was open.
# #470: whether there is a PIN, and how many browsers are signed in, is asked for where it stands, not whenever the page is opened.
PLACES_ASK = {"s-files": ["/api/stems/files", "/api/stems/requests"], "s-remote.relay": ["/api/relay"], "s-remote.reach": ["/api/signin"],
              "s-deck.thermal": ["/api/thermal", "/api/audio-xruns"], "s-deck.theme": ["/api/theme"], "s-deck.network": ["/api/network/status"]}
# Asked by a timer wherever the page is, as before: the helper's sign-in while it is open, the loudness run while it runs.
ON_ITS_OWN = ["/api/applemusic", "/api/trackgain/backfill"]
# Addresses of the deck that the old page did not know: address -> what it is for.
REQUESTS_NEW = {"thermal": "PRIME 4+: fan and scheduler status on the cooling page",
                "system/reclaim": "PRIME 4+: reclaim unused memory on request",
                "theme": "PRIME 4+: read and edit DreamSkin and the boot animation",
                "theme/boot-splash": "PRIME 4+: custom boot media",
                "theme/preview-boot": "PRIME 4+: preview the boot animation on request",
                "theme/wallpaper": "PRIME 4+: custom background",
                "network/status": "PRIME 4+: interface and StageLinQ status on the network page",
                "network/optimize": "PRIME 4+: apply network settings on request",
                "network/stagelinq/ping": "PRIME 4+: refresh StageLinQ discovery on request",
                "update": "PRIME 4+: read release metadata on request; never install it here",
                "stems/missing": "#549: the songs that have no Stems, asked for only while that source is chosen in the Stems Manager",
                "stems/look": "#549: how far the list that is being made is, asked for only while an answer takes longer than a second",
                "settings-file": "discussion 554: the settings from a file on the phone, asked for only by a tap",
                "signin": "#470: the owner's PIN, and signing the other browsers out",
                "library/queue/discard": "#505: throws away the edits that wait for a drive's next insertion; the drive list says that they are there"}
# A task that takes other steps now: (steps, reason). What it sends must still contain what it sent, in order.
OTHER_STEPS = {
    "a guest signs in": ([["click", '[data-provider="netease"]'], ["click", "#whoGuest"]],
                         "a tap on the service opens its page and starts the owner's sign-in; A guest there starts the guest's"),
    "Deezer for the first time": ([["click", '[data-provider="deezer"]'], ["put", "#user", "12345"], ["click", "#browse"]],
                                  "the page of the service comes first: the user ID has to be there before the account is made, it cannot be changed later"),
}
# Questions the old page did not ask: task -> (the texts they are made of, reason).
ASKS_NOW = {"stream: stop": ([["bcStopAsk"]], "a tap by mistake cut off everybody who was listening")}
# Requests that are sent less often than before: address -> reason. More is never allowed.
LESS = {"/api/dvs/status": "asked only while its row is on the screen, not whenever the page is open"}

# --- tasks of more than one step: name -> (state of the deck, steps) ------------------------------------------------------------------------

SPOTIFY = ["click", '[data-provider="spotify"]']
STEMS = ["click", "#stemsRefreshBtn"]
BOX = "#stemsRows input[type=checkbox]"
TASKS = {
    "open a playlist, fetch two tracks": ([], [SPOTIFY, ["named", "#rows", "open", 1], ["named", "#rows", "getTrack", 0], ["named", "#rows", "getTrack", 5]]),
    "playlists of the chosen account": ([], [["choose", "#sessions", "sou"], ["click", "#browse"]]),
    "a guest signs in": ([], [["click", "#guest"], ["click", '[data-provider="netease"]']]),
    "sign in on the console, then check": (["signedout"], [["click", '[data-provider="netease"]'], ["click", "#check"]]),
    "sign in with nobody there yet": (["empty"], [["click", '[data-provider="netease"]'], ["click", "#check"]]),
    "sign in again on the console": ([], [["choose", "#sessions", "net"], ["click", "#relogin"]]),
    "sign in again on the deck": ([], [["choose", "#sessions", "sou"], ["click", "#relogin"]]),
    "end a session": ([], [["choose", "#sessions", "spo"], ["click", "#logout"]]),
    "a Deezer playlist by its number": ([], [["choose", "#sessions", "dee"], ["put", "#playlistID", "908622995"], ["click", "#open"]]),
    "Deezer with a public user": ([], [["put", "#user", "12345"], ["click", '[data-provider="deezer"]']]),
    "Deezer for the first time": (["empty"], [["put", "#user", "12345"], ["click", '[data-provider="deezer"]']]),
    "Apple Music: name and password": ([], [["fill"], ["submit", "#amLoginForm"]]),
    "Apple Music: the code": (["apple"], [["fill"], ["submit", "#am2FAForm"]]),
    "prepare list: up": ([], [["named", "#prepareRows", "prepareUp", 1]]),
    "prepare list: down": ([], [["named", "#prepareRows", "prepareDown", 0]]),
    "prepare list: load on deck 3": ([], [["choose", "#prepareDeck", "3"], ["named", "#prepareRows", "prepareLoad", 0]]),
    "prepare list: remove": ([], [["named", "#prepareRows", "prepareRemove", 1]]),
    "Stems: delete two": ([], [STEMS, ["nth", BOX, 0], ["nth", BOX, 1], ["click", "#stemsDelSelBtn"]]),
    "Stems: recalculate two": ([], [STEMS, ["nth", BOX, 0], ["nth", BOX, 2], ["click", "#stemsRecalcSelBtn"]]),
    "Stems: a left-over file among others": ([], [STEMS, ["nth", BOX, 0], ["nth", BOX, 7], ["click", "#stemsDelSelBtn"]]),
    "Stems: delete one row": ([], [STEMS, ["named", "#stemsRows", "stemsMgrDel", 0]]),
    "Stems: recalculate one row": ([], [STEMS, ["named", "#stemsRows", "stemsMgrRecalc", 1]]),
    "Stems: choose on one drive only": ([], [STEMS, ["choose", "#stemsDriveFilter", "CLUB-SD"], ["nth", BOX, 0], ["click", "#stemsDelSelBtn"]]),
    "Mods: off": ([], [["nth", "#modRows input[type=checkbox]", 0]]),
    "Mods: on": ([], [["nth", "#modRows input[type=checkbox]", 1]]),
    "Mods: uninstall": ([], [["named", "#modRows", "modUninstall", 0]]),
    "Mods: install": ([], [["named", "#modRows", "modInstall", 0]]),
    "Mods: a community download": ([], [["named", "#communityRows", "communityDownload", 0]]),
    "Mods: upload a package": ([], [["files", "#modFile", ["some-mod.tar.gz"]]]),
    "features: off, needs Engine": ([], [["click", '[data-hf="stems"]'], ["click", "#hfSave"]]),
    "features: off, needs a reboot": ([], [["click", '[data-hf="deemixd"]'], ["click", "#hfSave"]]),
    "features: on again": (["dvsoff"], [["click", '[data-hf="dvs"]'], ["click", "#hfSave"]]),
    "drop two files": ([], [["choose", "#dropDrive", "CLUB-SD"], ["put", "#dropPlaylist", "Friday & more"], ["files", "#dropFiles", ["a b.mp3", "c.flac"]]]),
    "drop a file of a wrong kind": ([], [["files", "#dropFiles", ["x.txt"]]]),
    "recorded sets: every format": ([], [["click", 'button[onclick="action(showTracklists)"]'], ["pick", "#tracklistSet", 0], ["click", "#tracklistTxt"], ["click", "#tracklistCsv"], ["pick", "#tracklistSet", 1],
                                          ["click", "#tracklistTxt"], ["click", "#tracklistCsv"], ["click", "#tracklistCue"], ["click", "#tracklistMixcloud"], ["click", "#tracklistJson"]]),
    "analyze a file": ([], [["put", "#analyzePath", "Music/a.flac"], ["click", "#analyzeBtn"]]),
    "analyze a playlist by name": ([], [["put", "#analyzePath", "DJ-STICK"], ["put", "#analyzePlaylist", "Peak"], ["click", "#analyzePlaylistBtn"]]),
    "analyze a playlist by number": ([], [["put", "#analyzePath", "DJ-STICK"], ["put", "#analyzePlaylistId", "7"], ["click", "#analyzePlaylistBtn"]]),
    "Traktor: overwrite": ([], [["put", "#tkFolder", "Music/x"], ["click", "#tkOverwrite"], ["click", "#tkRun"]]),
    "relocate: scan, then move": ([], [["click", "#relScan"], ["click", "#relApply"]]),
    "loudness: stop": (["gainrun"], [["click", "#tgBackfillBtn"]]),
    "stream: stop": (["onair"], [["click", "#bcToggle"]]),
    "remote access: off": (["remote"], [["click", "#cfToggle"]]),
    "Tailscale: install": (["tsnew"], [["click", "#tsInstall"]]),
    "Tailscale: on": (["tsoff"], [["fill"], ["click", "#tsToggle"]]),
    "Dual OS: back": (["rkbon"], [["click", "#rkbToggle"]]),
    "track gain before Engine knows it": (["gainoff"], [["choose", "#trackGain", "-3"]]),
    "the deck's language in Ultra": (["ultra"], [["choose", "#deckLang", "es"]]),
    "Beat FX: hide one, show one": ([], [["nth", "#beatFxHideList input", 0], ["nth", "#beatFxHideList input", 1]]),
    "stock Engine: try EngineX again": (["fallback"], [["click", "#bootRetry"]]),
    "Mods: load them again after a bad start": (["quarantine"], [["click", "#modQuarReset"]]),
}
STATES = [[], ["apple", "remote", "tslogin", "quarantine", "fallback"], ["signedout", "tsnew", "gainrun"], ["empty", "tsoff"]]
PLACES = """ s-music s-music.drop s-music.queue s-music.more s-music.netease s-music.spotify s-music.applemusic s-music.soundcloud s-music.deezer s-music.beatport s-music.googledrive s-music.onedrive
 s-music.tidal s-files s-files.stems s-files.prepare s-files.sets s-files.history s-files.relocate s-files.analyze s-files.traktor s-files.rekordbox s-files.bpm s-deck s-deck.sound s-deck.fx s-deck.stems
 s-deck.dvs s-deck.hands s-deck.screen s-deck.drives s-deck.share s-deck.copy s-deck.thermal s-deck.theme s-deck.network s-remote s-remote.server s-remote.direct s-remote.reach s-remote.net s-remote.relay s-remote.ssh s-more s-more.community s-help
 s-help.backup s-help.features s-help.gen2 s-help.updates""".split(" ")
PLACES = [p.strip() for p in PLACES]
CLOCK = 31_000  # milliseconds the page is watched for what it asks by itself


class Markup(HTMLParser):
    """ids, choices, fields and links of the page as it is written, before its script runs."""
    KEEP = ("type", "accept", "autocomplete", "inputmode", "pattern", "maxlength", "min", "max", "step", "multiple", "required", "value", "download", "target")

    def __init__(self, page):
        super().__init__()
        self.ids, self.fields, self.choices, self.links, self.select = [], {}, {}, {}, None
        self.feed(page[:page.index("<script>")])

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if "id" in a:
            self.ids.append(a["id"])
        if tag == "select":
            self.select = a.get("id")
            self.choices["select#" + self.select] = []
        elif tag == "option" and self.select:
            self.choices["select#" + self.select].append(a.get("value"))
        elif tag == "input":
            self.fields[a.get("id") or a.get("data-toggle") or a.get("data-num")] = {k: a[k] for k in self.KEEP if k in a}
        elif tag == "a" and re.match(r"/|https?:", a.get("href", "")):
            self.links[a["href"]] = {k: a[k] for k in self.KEEP if k in a}
        elif tag in ("button", "div"):
            for k in ("data-provider", "data-lang", "data-v"):
                if k in a:
                    self.choices.setdefault(k, []).append(a[k])

    def handle_endtag(self, tag):
        if tag == "select":
            self.select = None


def script_of(page):
    return page[page.index("<script>") + 8:page.rindex("</script>")]


def table(page):
    js = script_of(page)
    start = js.index("const T={")
    end = js.index("\n};\n", start)
    return dict(re.findall(r"^(\w+):(\[.*\]),?$", js[start:end], re.M)), js[:start] + js[end:]


def texts_used(page):
    """Keys of the text table the page asks for, in its markup or its script; `hfd_...` and the like are asked for as families."""
    keys, js = table(page)
    markup = page[:page.index("<script>")]
    asked = set(re.findall(r'data-i18n(?:-\w+)?="(\w+)"', markup)) | set(re.findall(r"['\"`](\w+)['\"`]", js)) | set(re.findall(r"\b(\w+):", js))
    families = {f for f in re.findall(r"[`'\"](\w{3,})(?:\$\{|['\"]\s*\+)", js)}
    return sorted(k for k in keys if k in asked or any(k.startswith(f) for f in families))


def requests_written(page):
    return sorted(set(re.findall(r"\b(?:api|post|fetch|modReq)\(\s*[`'\"]([^`'\"$?]+)", script_of(page))))


def static(page):
    m = Markup(page)
    return {"ids": m.ids, "fields": m.fields, "choices": m.choices, "links": m.links, "texts": texts_used(page), "requests": requests_written(page)}


RUN = """<!doctype html><meta charset="utf-8"><body><script>
const JOBS=%s,out=[];
const run=job=>new Promise(done=>{const f=document.createElement('iframe');f.style.cssText='width:'+job.w+'px;height:844px;border:0';const t=setTimeout(()=>end({n:job.n,error:'no answer'}),60000);
const end=v=>{clearTimeout(t);removeEventListener('message',on);f.remove();done(v)},on=e=>{if(e.data==='markup')out.push({markup:job.n});else if(e.data&&e.data.n===job.n)end(e.data)};
addEventListener('message',on);f.src='page.html?job='+job.n;document.body.append(f)});
(async()=>{for(const j of JOBS)out.push(await run(j));await fetch('done%d',{method:'POST',body:JSON.stringify(out)})})()
</script>"""


def browse(page, jobs, parts=2):
    """Runs the jobs in the page, in several browsers at once, and returns their answers in the order of the jobs."""
    for i, j in enumerate(jobs):
        j["n"] = i
    page = page.replace("location.href=", "window.__went=").replace("location.reload()", "window.__went='the page again'")
    page = page.replace("<title>", '<script id="parity">' + (HERE / "console_parity.js").read_text(encoding="utf-8").replace("%JOBS%", json.dumps(jobs).replace("</", "<\\/")) + "</script><title>", 1)
    parts = min(parts, len(jobs))
    files = {"/page.html": page, **{f"/run{k}.html": RUN % (json.dumps([{"n": j["n"], "w": j.get("w", 390)} for j in jobs[k::parts]]), k) for k in range(parts)}}
    answers, marked, here, missing = {}, set(), [threading.Event() for _ in range(parts)], []

    class Host(http.server.BaseHTTPRequestHandler):
        """Hands out the page and takes the answers. Everything else a page wants (icons, QR codes) is not there."""

        def log_message(self, *_):
            pass

        def reply(self, code, body=b""):
            with contextlib.suppress(ConnectionError):  # the browser is closed as soon as its answers are here
                self.send_response(code)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

        def do_GET(self):
            body = files.get(self.path.split("?")[0])
            self.reply(404 if body is None else 200, (body or "").encode())

        def do_POST(self):
            for a in json.loads(self.rfile.read(int(self.headers["Content-Length"]))):
                if "markup" in a:
                    marked.add(a["markup"])
                else:
                    answers[a["n"]] = a
            self.reply(200)
            here[int(self.path[len("/done"):])].set()

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Host)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    with tempfile.TemporaryDirectory(prefix="cp-", ignore_cleanup_errors=True) as d:
        running = [subprocess.Popen([CHROMIUM, "--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run", "--disable-background-networking", "--password-store=basic", "--use-mock-keychain", "--window-size=500,1000",
                                     f"--user-data-dir={d}/u{k}", "--remote-debugging-port=0", f"http://127.0.0.1:{server.server_address[1]}/run{k}.html"],
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True) for k in range(parts)]
        try:
            missing = [k for k, e in enumerate(here) if not e.wait(600)]
        finally:
            for p in running:
                with contextlib.suppress(ProcessLookupError):
                    os.killpg(p.pid, signal.SIGKILL)
                p.wait()
            server.shutdown()
            server.server_close()
    assert not missing, f"browser {missing} gave no answer"
    for n in marked:
        answers[n]["markup"] = True
    return [answers[i] for i in range(len(jobs))]


def tidy(asks, texts):
    """The keys of the texts a question is made of, so that a better wording is no difference."""
    out = []
    for ask in asks:
        rest, keys = re.sub(r"\s+", "", ask), []
        for k, p in texts:
            if m := p.search(rest):
                keys.append((m.start(), k))
                rest = rest[:m.start()] + "\0" * (m.end() - m.start()) + rest[m.end():]
        assert not rest.strip("\0"), f"no text of the page is {rest!r}"
        out.append([k for _, k in sorted(keys)])
    return out


def wordings(page):
    """(key, pattern) of every English text, the longest first, blanks left out."""
    first = {k: re.sub(r"\\(.)", r"\1", re.match(r"\['((?:[^'\\]|\\.)*)'", v).group(1).replace("\\n", " ")) for k, v in table(page)[0].items()}
    return [(k, re.compile(re.sub(r"\\\{\d\\\}", ".*?", re.escape(re.sub(r"\s+", "", v))))) for k, v in sorted(first.items(), key=lambda x: -len(x[1])) if len(v) > 6]


def control_tasks(controls):
    """One task for every control of the page: every button, switch, choice and slider."""
    tasks = {}
    for c in controls:
        if c["kind"] == "click":
            tasks["press " + c["sel"]] = ([], [["fill"], ["click", c["sel"]]])
        elif c["kind"] == "fold":
            tasks["open " + c["sel"]] = ([], [["click", c["sel"]]])
        elif c["kind"] in ("choose", "slide") and c["values"]:
            tasks[c["kind"] + " " + c["sel"]] = ([], [[c["kind"], c["sel"], v] for v in c["values"]])
    return tasks


ALONE = re.compile(r"data-provider|#(?:sessions|relogin|logout|browse|open|check|performanceMode)\b|summary$")  # leave the page changed


def share(tasks):
    """Numbers the pages the tasks run in: up to a dozen simple ones to a page, everything else alone."""
    page, room = 0, 0
    for name, (state, steps) in tasks.items():
        simple = name not in TASKS and not ALONE.search(name)
        if not simple or not room:
            page, room = page + 1, 12
        room = room - 1 if simple else 0
        yield name, state, steps, page


def press(page, tasks):
    """Runs tasks ({name, state, steps, answer, page}) and returns what each one sent and asked."""
    pages = {}
    for t in tasks:
        pages.setdefault((t["page"], t["answer"]), []).append(t)
    jobs = [{"what": "steps", "state": ts[0]["state"], "tasks": [{"steps": t["steps"], "answer": t["answer"]} for t in ts]} for ts in pages.values()]
    out = {}
    for ts, a in zip(pages.values(), browse(page, jobs)):
        for i, t in enumerate(ts):
            out[t["name"], t["answer"]] = {**a["done"][i], "markup": a.get("markup", False)} if "done" in a else {"error": a.get("error"), "log": [], "asks": []}
    return out


def record(path, source):
    page = Path(path).read_text(encoding="utf-8")
    seen = browse(page, [{"what": "controls", "state": s} for s in STATES])
    tasks = {**control_tasks(seen[0]["controls"]), **TASKS}
    todo = [{"name": n, "answer": "yes", "state": st, "steps": sp, "page": k} for n, st, sp, k in share(tasks)]
    first = press(page, todo)
    todo += [{**t, "answer": "no"} for t in todo if first[t["name"], "yes"]["asks"]]
    first.update(press(page, [t for t in todo if t["answer"] == "no"]))
    texts = wordings(page)
    for k, a in first.items():
        assert "error" not in a, (k, a)
    clock = browse(page, [{"what": "clock", "clock": CLOCK, "state": s} for s in STATES])
    out = {"source": source, "static": static(page),
           "shown": [sorted(c["sel"] for c in a["controls"] if c["shown"]) for a in seen],
           "load": [a["load"] for a in clock], "clock": [a["log"] for a in clock],
           "tasks": [{**t, "log": first[t["name"], t["answer"]]["log"], "asks": tidy(first[t["name"], t["answer"]]["asks"], texts)} for t in todo]}
    RECORD.parent.mkdir(exist_ok=True)
    with open(RECORD, "w", encoding="utf-8") as f:
        f.write("{\n" + ",\n".join(json.dumps(k) + ": " + ("[\n" + ",\n".join(json.dumps(t, ensure_ascii=False, separators=(",", ":")) for t in v) + "\n]" if isinstance(v, list)
                                                          else json.dumps(v, ensure_ascii=False, separators=(",", ":"))) for k, v in out.items()) + "\n}\n")
    print(f"recorded {len(out['tasks'])} tasks, {sum(len(t['log']) for t in out['tasks'])} requests, {len(out['static']['ids'])} ids, {len(out['static']['texts'])} texts")


class Written(unittest.TestCase):
    """The page as it is written, without a browser."""

    @classmethod
    def setUpClass(cls):
        cls.was = json.loads(RECORD.read_text(encoding="utf-8"))["static"]
        cls.now = static(PAGE.read_text(encoding="utf-8"))

    def test_every_id_is_there_and_there_once(self):
        now = self.now["ids"]
        self.assertEqual([i for i in self.was["ids"] if i not in now], [])
        self.assertEqual(sorted({i for i in now if now.count(i) > 1}), [])

    def test_every_choice_is_there(self):
        for name, values in self.was["choices"].items():
            with self.subTest(choice=name):
                have = self.now["choices"].get(name, [])
                self.assertEqual([v for v in values if v not in have], [])

    def test_every_field_and_link_keeps_its_rules(self):
        self.assertEqual({k: self.now["fields"].get(k) for k, v in self.was["fields"].items() if self.now["fields"].get(k) != v}, FIELDS_CHANGED)
        self.assertEqual({k: self.now["links"].get(k) for k, v in self.was["links"].items() if self.now["links"].get(k) != v}, {})

    def test_every_text_is_still_said(self):
        gone = [k for k in self.was["texts"] if k not in self.now["texts"]]
        self.assertEqual(sorted(gone), sorted(TEXTS_GONE), "texts of the old page nobody says any more")

    def test_no_address_of_the_deck_is_new_or_gone(self):
        self.assertEqual(self.now["requests"], sorted(self.was["requests"] + list(REQUESTS_NEW)))


@unittest.skipUnless(CHROMIUM, "chromium is not installed")
class Pressed(unittest.TestCase):
    """Every control pressed in a real browser."""

    @classmethod
    def setUpClass(cls):
        cls.was = json.loads(RECORD.read_text(encoding="utf-8"))
        cls.page = PAGE.read_text(encoding="utf-8")

    def test_every_control_sends_and_asks_what_it_did(self):
        self.assertEqual([t["log"] for t in self.was["tasks"] if t["name"] in NOT_FOLDED], [[]] * len(NOT_FOLDED))
        tasks = [{**t, "steps": OTHER_STEPS[t["name"]][0]} if t["name"] in OTHER_STEPS else t for t in self.was["tasks"] if t["name"] not in NOT_FOLDED]
        texts, now = wordings(self.page), press(self.page, tasks)
        for t in tasks:
            a = now[t["name"], t["answer"]]
            with self.subTest(task=t["name"], answer=t["answer"]):
                self.assertNotIn("error", a)
                self.assertFalse(a.get("markup"), "a name from a drive or a service was read as HTML")
                before, after = [[r for r in log if r[1] not in LESS] for log in ([[r[0], FINER.get(r[1], r[1]), *r[2:]] for r in t["log"]], a["log"])]
                if before != after:  # a timer that runs by itself may fall between two steps
                    before, after = [[r for r in log if r[1] not in ON_ITS_OWN] for log in (before, after)]
                if t["name"] in OTHER_STEPS:
                    rest = iter(after)
                    self.assertTrue(all(r in rest for r in before), f"want {before} in {after}")
                else:
                    self.assertEqual(after, before)
                self.assertEqual(tidy(a["asks"], texts), ASKS_NOW.get(t["name"], [t["asks"]])[0])

    def test_the_page_asks_for_nothing_new_and_nothing_more_often(self):
        for state, load, log, a in zip(STATES, self.was["load"], self.was["clock"], browse(self.page, [{"what": "clock", "clock": CLOCK, "state": s} for s in STATES])):
            with self.subTest(state=state):
                self.assertNotIn("error", a)
                for when, before, now in (("at the start", load, a["load"]), ("while it is open", log, a["log"])):
                    b, n = [[json.dumps(r) for r in x] for x in (before, now)]
                    for r in sorted(set(b + n)):
                        path = json.loads(r)[1]
                        if n.count(r) != b.count(r) and not (path in LESS and n.count(r) < b.count(r)):
                            self.fail(f"{when}: {r} is sent {n.count(r)} times, it was {b.count(r)}")

    def test_every_control_can_be_reached_and_places_ask_for_nothing(self):
        want = sorted({s for shown in self.was["shown"] for s in shown})
        jobs = [{"what": "places", "state": s, "want": want, "places": PLACES} for s in STATES]
        found, ways = {}, {}
        for a in browse(self.page, jobs):
            self.assertNotIn("error", a)
            self.assertNotIn("markup", a)
            found.update(a["found"])
            for place, there in a["ways"].items():
                ways.setdefault(place, set()).update(there)
            asked = {p: [r[1] for r in sent if r[1] not in ON_ITS_OWN] for p, sent in a["sent"].items()}
            self.assertEqual({p: r for p, r in asked.items() if r}, PLACES_ASK)
        self.assertEqual(sorted(s for s in want if s not in found), sorted(STANDS_FOR))
        # Each place is found by tapping, starting at the first screen.
        reached, new = {""}, {""}
        while new:
            new = {w for place in new for w in ways.get(place, ())} - reached
            reached |= new
        self.assertEqual([p for p in PLACES if p not in reached], ["s-more.community"])  # stands open on the Mods page itself


@unittest.skipUnless(CHROMIUM, "chromium is not installed")
class Says(unittest.TestCase):
    """What the page says is so, and an answer that comes late does no harm. Each of these was wrong once."""

    @classmethod
    def setUpClass(cls):
        cls.page = PAGE.read_text(encoding="utf-8")

    def look(self, *asked):
        """[(state, steps, what to look at), ...] -> [(what was seen, what was sent), ...]"""
        jobs = [{"what": "steps", "state": state, "tasks": [{"steps": steps, "answer": "yes", "look": look}]} for state, steps, look in asked]
        answers = browse(self.page, jobs)
        for a in answers:
            self.assertNotIn("error", a)
        return [(a["done"][0]["seen"], a["done"][0]["log"]) for a in answers]

    def test_on_air_only_while_the_stream_has_arrived(self):
        now = "[$('st3').textContent,$('airT').hidden,$('bcToggle').classList.contains('live'),$('bcDo').textContent]"
        there = [["go", "s-remote"]]
        off, wait, refused, on, player, recording = [seen for seen, _ in self.look(
            ([], there, now), (["connecting"], there, now), (["refused"], there, now), (["onair"], there, now), (["player"], there, now), (["player", "recording"], there, now))]
        self.assertEqual(off, ["Off air", True, False, "Start streaming"])
        self.assertEqual(wait, ["connecting…", True, False, "Stop streaming"])
        self.assertEqual(refused, ["connection failed", True, False, "Stop streaming"])
        self.assertEqual(on, ["On air", False, True, "Stop streaming"])
        self.assertEqual(player, ["Set tracklist", True, False, "Set tracklist\nTurn on"])  # no mixer, no sound to send
        self.assertEqual(recording, ["Set tracklist", True, True, "Set tracklist\nTurn off"])

    def test_the_streams_state_is_read_again_only_while_it_connects_and_live_is_open(self):
        def reads(log):
            return sum(r[:2] == ["GET", "/api/broadcast"] for r in log)
        stay = [["go", "s-remote"], ["wait", 120_000]]
        away = [["go", "s-remote"], ["wait", 3000], ["go", "s-music"], ["wait", 120_000]]
        off, wait, left, refused, on = [reads(log) for _, log in self.look(([], stay, "0"), (["connecting"], stay, "0"), (["connecting"], away, "0"), (["refused"], stay, "0"), (["onair"], stay, "0"))]
        self.assertEqual(off, 0)
        self.assertLessEqual(wait, 21, "half a minute at most")
        self.assertGreater(wait, 3)
        self.assertLessEqual(left, 4)
        self.assertEqual((refused, on), (1, 1), "once, when Live is opened")

    def test_a_restart_settles_what_waited_for_one(self):
        bar = "[$('nowBar').hidden,waits]"
        (after, log), (quiet, _) = self.look(([], [["now:choose", "#srcMode", "cubic"], ["wait", 600], ["go", "s-deck"], ["click", "#restartNow"]], bar), ([], [["go", "s-deck"]], bar))
        self.assertEqual((after, quiet), ([True, False], [True, False]))
        self.assertIn(["POST", "/api/ui?restart=1", "{}"], log)

    def test_a_late_answer_does_not_land_on_another_services_page(self):
        # The stand-in deck takes two seconds. The person taps NetEase, goes back and taps Spotify half a second later;
        # the page is looked at when NetEase's answer has come and Spotify's has not.
        swap = [["now:click", '[data-provider="netease"]'], ["now:wait", 500], ["now:go", "s-music"], ["now:click", '[data-provider="spotify"]'], ["now:wait", 1800]]
        shown = "(()=>{const l=$('login'),s=sessions.find(s=>s.id===loginSession);return [svcOf(),!l.hidden&&getComputedStyle(l).display!=='none'?s&&s.provider:'',$('rows').children.length,location.hash]})()"
        inside = [["now:click", '[data-provider="spotify"]'], ["now:wait", 2600], ["now:named", "#rows", "open", 0], ["now:wait", 500], ["now:go", "s-music"], ["now:click", '[data-provider="netease"]'], ["now:wait", 1800]]
        (code, _), (lists, _), (songs, _) = self.look((["signedout", "slow"], swap, shown), (["slow"], swap, shown), (["slow"], inside, shown))
        self.assertEqual(code, ["spotify", "", 0, "#s-music.spotify"], "NetEase's QR code under the title Spotify")
        self.assertEqual(lists, ["spotify", "", 0, "#s-music.spotify"], "NetEase's playlists under the title Spotify")
        self.assertEqual(songs, ["netease", "", 0, "#s-music.netease"], "the songs of a Spotify playlist under the title NetEase")

    def test_owner_and_guest_can_both_sign_in(self):
        open_ = [["click", '[data-provider="spotify"]'], ["click", "#acctBox>summary"]]
        (_, guest), = self.look(([], open_ + [["click", "#addGuest"]], "0"))
        self.assertIn(["POST", "/api/sessions", '{"provider":"spotify","guest":true,"userId":""}'], guest)

    def test_a_failure_that_was_looked_at_leaves_the_first_screen(self):
        news = "[$('failBox').hidden,$('st0').textContent]"
        (fresh, _), (seen, _) = self.look(([], [["wait", 100]], news), ([], [["go", "s-music.queue"], ["go", ""]], news))
        self.assertEqual(fresh, [False, "3 arriving · 1 failed"])
        self.assertEqual(seen, [True, "3 arriving"])

    def test_a_stopped_engine_is_not_a_missing_effect(self):
        said = "[...document.querySelectorAll('#s-deck [data-pg=fx] [data-lack]')].map(e=>e.textContent).join()"
        (stopped, _), (running, _) = self.look((["safe", "stopped"], [["go", "s-deck.fx"]], said), ([], [["go", "s-deck.fx"]], said))
        for text in (stopped, running):
            self.assertNotIn("Color FX button", text)
            self.assertNotIn("Beat FX in the effects list", text)
        self.assertIn("is not running", stopped)
        self.assertNotIn("is not running", running)

    def test_track_start_is_offered_for_every_deck_a_record_drives(self):
        # #333, #506: 0 to 30 whole seconds. A deck without DVS has no such row, and its missing row is no fault of the model.
        there = [["go", "s-deck.dvs"]]
        rows = """[1, 2, 3, 4].filter(i => { const e = document.querySelector(`[data-num=dvsStart${i}]`); return e && e.getClientRects().length; }).map(i => {
            const e = document.querySelector(`[data-num=dvsStart${i}]`); return [i, e.type, e.min, e.max, e.step, e.value, document.querySelector(`[data-val=dvsStart${i}]`).textContent,
            e.getAttribute('aria-labelledby').split(' ').map(x => $(x).textContent).join(' ')]; })"""
        seen = "[" + rows + ", !!$('dvsStartHint') && $('dvsStartHint').getClientRects().length ? $('dvsStartHint').textContent : '', document.querySelector('#s-deck [data-pg=dvs] [data-lack]').textContent]"
        row = lambda deck, value: [deck, "range", "0", "30", "1", str(value), f"{value} s", f"DVS Deck {deck} Track start"]
        one = {"capabilities": {"dvs": True, "dvsDecks": 1}, "dvsDeck1": "auto", "dvsDeck2": "auto", "dvsStart1": 0}
        (first, _), (moved, log), (second, _), (none, _), (small, _), (without, _) = self.look(
            ([], there, seen), ([], there + [["slide", "[data-num=dvsStart1]", "23"]], seen), ([], there + [["choose", "#dvsDeck2", "traktor"]], seen),
            ([], there + [["choose", "#dvsDeck1", "off"]], seen), ([], [["deck", "ui", one], ["now:js", "api('ui').then(v => showUI(v))"], *there], seen), (["dvsoff"], [["deck", "ui", {"featuresOff": ["dvs"]}], ["now:js", "api('ui').then(v => showUI(v))"], *there], rows))
        self.assertEqual(first[0], [row(1, 17)])
        self.assertRegex(first[1], r"^Track start: the track begins this far into a control vinyl.* PLAY starts it at once\. A control CD has no such part\.$")
        self.assertNotIn("Track start", first[2])
        self.assertEqual(moved[0], [row(1, 23)])
        self.assertEqual([r for r in log if r[0] == "POST"], [["POST", "/api/ui?dvsStart1=23", ""]])
        self.assertEqual(second[0], [row(1, 17), row(2, 10)])
        self.assertEqual((none[0], none[1]), ([], ""))
        self.assertEqual(small[0], [row(1, 0)])
        self.assertEqual(without, [])

    def test_the_page_says_that_a_second_turntable_takes_the_microphones(self):
        # SYSTEM ONE: Deck 2's record is on MIC 1 and MIC 2. The DJ reads what that costs where the choice is made, before it is made; no other unit shows it.
        unit = lambda mics: {"capabilities": {"dvs": True, "dvsDecks": 2 if mics else 4, "dvsMics": mics}, "dvsDeck1": "off", "dvsDeck2": "off"}
        steps = lambda mics: [["deck", "ui", unit(mics)], ["now:js", "api('ui').then(v => showUI(v))"], ["go", "s-deck.dvs"]]
        seen = "[[1, 2, 3, 4].filter(i => $('dvsDeck' + i).closest('.setting').getClientRects().length), $('dvsMicsHint').getClientRects().length ? $('dvsMicsHint').textContent : '']"
        (on, _), (other, _) = self.look(([], steps(True), seen), ([], steps(False), seen))
        self.assertEqual((on[0], other), ([1, 2], [[1, 2, 3, 4], ""]))
        self.assertRegex(on[1], r"MIC 1 \(left\) and MIC 2 \(right\).*both microphones are silent everywhere.*check for 0 V before you connect a cartridge")

    def test_a_slider_has_a_step_button_on_each_side(self):
        # #493: the unit can stand at 17 %. A finger does not hit one of a hundred steps, and in steps of five the page could not say it at all.
        unit = {"micFx": "reverb", "micFxAmount": 15, "headphoneGain": 10, "capabilities": {"micFx": True, "headphoneGain": True}}
        there = [["deck", "ui", unit], ["now:js", "api('ui').then(v => showUI(v))"], ["go", "s-deck.sound"]]
        more, less = ["now:click", "#micFxAmountMore"], ["now:click", "#micFxAmountLess"]
        seen = """(k => { const e = document.querySelector(`[data-num=${k}]`), r = e.closest('.setting'), b = [...r.querySelectorAll('button.nu')];
            return [e.value, document.querySelector(`[data-val=${k}]`).textContent, b.map(x => x.textContent).join(''), b.map(x => x.getAttribute('aria-labelledby').split(' ').map(i => $(i).textContent).join(' ')),
            b.every(x => x.offsetWidth >= 44 && x.offsetHeight >= 44), new Set([e, ...b].map(x => Math.round(x.getBoundingClientRect().top + x.offsetHeight / 2))).size]; })"""
        amount, gain = seen + "('micFxAmount')", seen + "('headphoneGain')"
        (first, _), (three, log), (back, one), (top, none) = self.look(([], there, amount), ([], there + [more, more, more, ["wait", 700]], amount),
                                                                       ([], there + [less, ["wait", 700]], amount), ([], there + [["now:click", "#headphoneGainMore"], ["wait", 700]], gain))
        self.assertEqual(first, ["15", "15%", "−+", ["Mic FX Amount −", "Mic FX Amount +"], True, 1])
        self.assertEqual(three[:2], ["18", "18%"])
        self.assertEqual([r for r in log if r[0] == "POST"], [["POST", "/api/ui?micFxAmount=18", ""]], "three taps in a row are one change for the unit")
        self.assertEqual(back[:2], ["14", "14%"])
        self.assertEqual([r for r in one if r[0] == "POST"], [["POST", "/api/ui?micFxAmount=14", ""]])
        self.assertEqual((top[:2], [r for r in none if r[0] == "POST"]), (["10", "+10 dB"], []), "at the end of the range there is nothing to send")

    def test_the_question_is_the_headline_wherever_it_stands_in_the_text(self):
        # Left-over Stems from Engine DJ Desktop: the warning comes before the question (#538), and it is the long part.
        def ask(*files):
            rows = ", ".join("{libraryUuid: 'u', token: 't%d', engine: '%s', %s}" % (i, engine, "leftover: true, originTrackId: 7" if left else "trackId: 3, renderable: true") for i, (engine, left) in enumerate(files))
            return "(() => { stemsRequest('delete', [%s]); const seen = [$('askT').textContent, $('askP').textContent]; $('askNo').click(); return seen; })()" % rows
        (desktop, _), (other, _), (both, _) = self.look(*(([], [["go", "s-files.stems"]], x) for x in (ask(("desktop", True)), ask(("stock", True)), ask(("stock", False), ("desktop", True)))))
        self.assertEqual((desktop[0], other), ("Delete 1 left-over Stems file(s)?", ["Delete 1 left-over Stems file(s)?", "No song in a library uses them."]))
        self.assertRegex(desktop[1], r"^No song in a library uses them\.\n\nSome of these Stems were made by Engine DJ Desktop\.")
        self.assertEqual(both[0], "Delete the Stems of 1 track(s)?")
        self.assertRegex(both[1], r"(?s)Engine DJ Desktop.*Delete 1 left-over Stems file\(s\)\? No song")

    def test_the_decks_own_storage_is_not_called_by_its_folder(self):
        drive = "'az01-internal'"
        shown = """(() => { const words = s => [...document.querySelectorAll(s)].map(e => e.textContent), at = {drive: %s, name: %s};
            lastStemsData = {drives: [%s], engines: [], files: [{...at, trackId: 1, token: 'a', title: 'A', filename: 'a.stems', engine: 'stock', renderable: true}]}; renderStemsFiles();
            lastTracklists = [{...at, id: 4, title: 'History 4'}]; renderTracklists(); relRender({dryRun: true, drives: [{...at, missing: 3, unresolved: 1, moves: []}]});
            lastDrives = [{...at, kind: 'internal', path: '/data', free: 2 ** 34, total: 2 ** 35}]; renderDrives(); look();
            return [words('#stemsDriveFilter option')[1], words('#stemsRows .tag')[1], words('#tracklistSet option').pop(), $('relState').textContent, words('#dropDrive option')[0], $('dropShort').textContent, words('[data-paths=analyzePath] button')[0]]; })()""" % ((drive,) * 3)
        (seen, _), = self.look(([], [["wait", 100]], shown))
        self.assertEqual(seen, ["Internal storage", "Internal storage", "Internal storage · History 4", "Internal storage: 3 missing, 0 can be fixed, 1 not found",
                                "Internal storage · 16.0 GB free", "Internal storage · 16.0 GB free", "Internal storage"])


@unittest.skipUnless(CHROMIUM, "chromium is not installed")
class OnStage(unittest.TestCase):
    """Fingers that tap twice, two phones, a phone that slept, answers that come late: the page never does what nobody asked for. Each of these was wrong once."""
    AIR = {"enabled": True, "streaming": True}
    MINE = {"serverUrl": "http://stream.example.com:8000", "mountpoint": "/live", "username": "source"}

    @classmethod
    def setUpClass(cls):
        cls.page = PAGE.read_text(encoding="utf-8")

    def look(self, *asked, answer="yes"):
        """[(state, answers that come late, steps, what to look at), ...] -> [(what was seen, what was sent), ...]"""
        answers = browse(self.page, [{"what": "steps", "state": state, "late": late, "tasks": [{"steps": steps, "answer": answer, "look": look}]} for state, late, steps, look in asked])
        for a in answers:
            self.assertNotIn("error", a)
        return [(a["done"][0]["seen"], a["done"][0]["log"]) for a in answers]

    @staticmethod
    def sent(log, address):
        return [json.loads(body or "{}") for method, path, body in log if method == "POST" and path == address]

    def test_the_stream_button_does_what_it_says(self):
        says, there = "[$('bcDo').textContent, $('st3').textContent]", ["go", "s-remote"]
        (on, a), (off, b), (_, c), (_, d) = self.look(
            ([], [], [["deck", "broadcast", self.AIR], there, ["click", "#bcToggle"]], says),
            (["onair"], [], [there, ["deck", "broadcast", {"enabled": False, "streaming": False}], ["click", "#bcToggle"]], says),
            ([], [], [there, ["tap", "#bcToggle", 2]], says),
            ([], [], [there, ["click", "#bcToggle"]], says))
        self.assertEqual((on, self.sent(a, "/api/broadcast")), (["Stop streaming", "On air"], []), "Start stopped the stream another phone had started")
        self.assertEqual((off, self.sent(b, "/api/broadcast")), (["Start streaming", "Off air"], []), "Stop started a stream another phone had stopped")
        for log in (c, d):
            self.assertEqual(self.sent(log, "/api/broadcast"), [{**self.MINE, "enabled": True}], "two taps are one")

    def test_the_search_is_one_tap_away_on_the_first_screen(self):
        # The owner of a unit had looked for it on the first screen and behind "?", not at the top of Deck where it stands (#475).
        (at, _), (help_, _), (hits, _), (inside, _) = self.look(
            ([], [], [["go", ""], ["tap", "#findBtn"]], "[area, document.activeElement.id, $('find').value]"),
            ([], [], [["go", "s-help"], ["tap", "#findBtn"]], "[area, document.activeElement.id, $('find').value]"),
            ([], [], [["go", ""], ["click", "#findBtn"], ["slide", "#find", "traktor"]], "[...document.querySelectorAll('#elseBox .to b')].map(b => b.textContent)"),
            ([], [], [["go", "s-music"]], "getComputedStyle($('findBtn')).display"))
        self.assertEqual((at, help_), (["s-deck", "find", ""],) * 2, "from the first screen and from ?")
        self.assertTrue(any("Traktor" in h for h in hits), hits)
        self.assertEqual(inside, "none", "a page on a phone has no room for it")

    def test_a_stream_on_air_is_stopped_only_after_a_question(self):
        press = [["go", "s-remote"], ["click", "#bcToggle"]]
        (on, no), (_, waiting) = self.look((["onair"], [], press, "$('bcDo').textContent"), (["connecting"], [], press, "0"), answer="no")
        self.assertEqual((on, self.sent(no, "/api/broadcast")), ("Stop streaming", []), "No stopped it")
        self.assertEqual([s["enabled"] for s in self.sent(waiting, "/api/broadcast")], [False], "nobody listens yet: no question")
        _, yes = self.look((["onair"], [], press, "0"))[0]
        self.assertEqual([s["enabled"] for s in self.sent(yes, "/api/broadcast")], [False])

    def test_the_stream_button_never_empties_the_saved_server(self):
        # The settings of the stream have not arrived yet; or another phone has saved a new server; or this phone has typed one.
        new, there = {"serverUrl": "https://new.example.com:8443", "mountpoint": "/club", "username": "dj"}, ["go", "s-remote"]
        early, changed, typed = [self.sent(log, "/api/broadcast") for _, log in self.look(
            ([], [["GET /api/applemusic$", 60_000]], [there, ["click", "#bcToggle"]], "0"),
            ([], [], [["deck", "broadcast", new], there, ["click", "#bcToggle"]], "0"),
            ([], [], [["put", "#bcUrl", "http://typed.example.com"], there, ["click", "#bcToggle"]], "0"))]
        self.assertEqual(early, [{**self.MINE, "enabled": True}])
        self.assertEqual(changed, [{**new, "enabled": True}])
        self.assertEqual(typed, [{**self.MINE, "serverUrl": "http://typed.example.com", "enabled": True}])

    def test_two_taps_on_one_spot_are_one(self):
        (_, load), (asks, stems) = self.look(
            ([], [], [["go", "s-files.prepare"], ["tap", "#prepareRows .btn.primary", 2]], "0"),
            # The question comes up under the finger, here with its answer all over the screen: the second tap is not the answer.
            ([], [], [["now:js", "document.head.append(Object.assign(document.createElement('style'), {textContent: '#askYes{position:fixed;top:0;left:0;width:100vw;height:100vh}'}))"],
                      ["go", "s-files.stems"], ["click", "#stemsRefreshBtn"], ["nth", "#stemsRows input[type=checkbox]", 0], ["now:tap", "#stemsDelSelBtn", 2], ["now:wait", 300]], "$('askDlg').open"))
        self.assertEqual(len(self.sent(load, "/api/prepare/p1/load")), 1)
        self.assertEqual((asks, self.sent(stems, "/api/stems/requests")), (True, []), "deleted without having been asked")

    def test_a_question_that_goes_away_means_no(self):
        there, seen = [["now:go", "s-help"], ["now:wait", 60], ["now:click", '[data-toggle="verboseLog"]'], ["now:wait", 60]], "[$('askDlg').open, document.querySelector('[data-toggle=\"verboseLog\"]').checked]"
        mode = [["now:go", "s-deck"], ["now:wait", 60], ["now:js", "[...$('performanceMode').chipBox.children][1].click()"], ["now:wait", 60], ["now:shut", "#perfDlg"], ["now:wait", 60]]
        shut, back, perf = self.look(([], [], there + [["now:shut", "#askDlg"], ["now:wait", 60]], seen), ([], [], there + [["now:back", "s-deck"], ["now:wait", 60]], seen),
                                     ([], [], mode, "[$('perfDlg').open, $('performanceMode').value]"))
        self.assertEqual((shut, back), (([False, False], []), ([False, False], [])))
        self.assertEqual(perf, ([False, "standard"], []))

    def test_an_answer_that_comes_while_a_question_is_open_does_not_turn_it_round(self):
        # The answer to an earlier change paints the page; the switch the question is about flips back under it.
        ask = [["now:go", "s-help"], ["now:wait", 60], ["now:click", '[data-toggle="verboseLog"]'], ["now:wait", 60], ["now:js", "showUI(lastUI)"], ["now:wait", 60]]
        seen = "[document.querySelector('[data-toggle=\"verboseLog\"]').checked, $('askDlg').open]"
        (no, sent), (yes, _), (tongue, quiet) = self.look(([], [], ask + [["now:click", "#askNo"], ["now:wait", 400]], seen), ([], [], ask + [["now:click", "#askYes"], ["now:wait", 400]], "lastUI.verboseLog"),
                                                          (["ultra"], [], [["now:choose", "#deckLang", "es"], ["now:wait", 60], ["now:click", "#askNo"], ["now:wait", 400]], "$('deckLang').value"))
        self.assertEqual((no, [r for r in sent if r[0] == "POST"]), ([False, False], []), "No switched it on")
        self.assertIs(yes, True, "Yes sent the opposite")
        self.assertEqual((tongue, [r for r in quiet if r[0] == "POST"]), ("en", []))

    def test_an_older_answer_does_not_paint_over_a_newer_one(self):
        # Two switches in a row on bad Wi-Fi: the answer to the first one arrives last. Its deck did not know of the second yet.
        paint = "(() => { const was = {...lastUI, epoch: 'one', rev: 7, driveProtect: false}; showUI(was); showUI({...was, driveProtect: true, %s}); return document.querySelector('[data-toggle=driveProtect]').checked; })()"
        (late, _), (newer, _), (restarted, _) = self.look(*(([], [], [["wait", 100]], paint % x) for x in ("rev: 6", "rev: 8", "epoch: 'two', rev: 1")))
        self.assertEqual((late, newer, restarted), (False, True, True))

    def test_late_answers_of_a_sign_in_stay_where_they_belong(self):
        qr = [["now:deck", "sessions/net/poll", {"code": 803}], ["click", '[data-provider="netease"]'], ["now:click", "#check"], ["now:go", "s-music"], ["now:click", '[data-provider="onedrive"]'], ["wait", 4600]]
        number = [["now:go", "s-music.deezer"], ["put", "#playlistID", "77"], ["now:click", "#open"], ["now:wait", 300], ["now:go", "s-music.spotify"], ["wait", 5000]]
        end = [["click", '[data-provider="spotify"]'], ["now:click", "#logout"], ["now:wait", 300], ["now:go", "s-music.netease"], ["wait", 4600]]
        (login, _), (songs, _), (place, _) = self.look(
            (["signedout"], [["/poll$", 3000]], qr, "[svcOf(), sessions.find(s => s.id === loginSession).provider, getComputedStyle($('login')).display]"),
            (["empty"], [["POST /api/sessions$", 3000]], number, "[location.hash, $('rows').children.length]"),
            ([], [["DELETE", 3000]], end, "location.hash"))
        self.assertEqual(login, ["onedrive", "onedrive", "block"], "NetEase's scan closed OneDrive's sign-in")
        self.assertEqual(songs, ["#s-music.spotify", 0], "Deezer's songs under the title Spotify")
        self.assertEqual(place, "#s-music.netease", "the end of Spotify's session threw its owner out of NetEase's page")

    def test_the_list_that_was_opened_last_is_shown(self):
        both = [["click", '[data-provider="spotify"]'], ["now:named", "#rows", "open", 0], ["now:wait", 100], ["now:named", "#rows", "open", 1], ["wait", 4000]]
        (title, _), = self.look(([], [["playlist=p0", 2000]], both, "$('heading').textContent"))
        self.assertTrue(title.startswith("<img"), title)

    def test_a_new_code_is_a_new_picture(self):
        # A browser does not fetch a picture again whose address it has already shown: the expired code would stay.
        (seen, _), = self.look((["signedout"], [], [["click", '[data-provider="netease"]'], ["now:js", "window.first = $('qr').src"], ["now:wait", 9000], ["click", "#again"]], "[first, $('qr').src]"))
        self.assertIn("/api/sessions/net/qr", seen[0])
        self.assertNotEqual(*seen)

    def test_what_the_deck_refuses_does_not_stay_on_the_page(self):
        no, gone = ["now:refuse", "^POST ", 500, "no space left on device"], ["now:away", True]
        cases = {
            "Spotify source": ([["go", "s-music.spotify"], no, ["choose", "#spotifySource", "deezer"]], "$('spotifySource').value + [...$('spotifySource').chipBox.children].filter(c => c.getAttribute('aria-pressed') === 'true').map(c => c.dataset.v)", "autoauto"),
            "deck language": ([no, ["choose", "#deckLang", "es"]], "$('deckLang').value", "en"),
            "console over Tailscale": ([["go", "s-remote.net"], no, ["click", "#tsWeb"]], "$('tsWeb').checked", True),
            "Traktor": ([["go", "s-files.traktor"], no, ["click", "#tkOn"], ["choose", "#tkSlots", "buttons"]], "[$('tkOn').checked, $('tkSlots').value]", [True, "after-grid"]),
            "a Mod": ([["go", "s-more"], gone, ["nth", "#modRows input[type=checkbox]", 0]], "$('modRows').querySelector('input').checked", True),
            "where Stems are made, and the person is elsewhere by now": ([["go", "s-deck"], ["now:refuse", "^POST ", 500, "no space left on device"], ["now:choose", "#stemsTarget", "local"], ["go", "s-more"]], "$('stemsTarget').value", "lan"),
            "Beat FX": ([["go", "s-deck.fx"], no, ["nth", "#beatFxHideList input", 0]], "$('beatFxHideList').querySelector('input').checked", True),
        }
        for (name, (_, _, want)), (seen, _) in zip(cases.items(), self.look(*(([], [], steps, look) for steps, look, _ in cases.values()))):
            with self.subTest(change=name):
                self.assertEqual(seen, want)

    def test_a_mod_that_another_one_hides_says_so(self):
        # Two Mods that change the same screen: Engine shows one of them, and the other one looked as if it did nothing.
        mods = {"mods": [{"id": "automix", "name": "Automix", "installed": True, "enabled": True, "hiddenBy": ["<b>CPU</b> Monitor", "Clock"]}, {"id": "cpu", "name": "<b>CPU</b> Monitor", "installed": True, "enabled": True}]}
        (seen, _), = self.look(([], [], [["now:deck", "mods", mods], ["go", "s-more"], ["now:js", "showMods()"], ["wait", 300]],
                                "[...document.querySelectorAll('#modRows .mod-hidden')].map(e => e.closest('.row').querySelector('b').textContent + ': ' + e.textContent)"))
        self.assertEqual(seen, ["Automix: <b>CPU</b> Monitor, Clock changes the same screen, so this Mod does not show there. Switch one of the two off."])

    def test_a_mod_that_asks_for_the_headphones_has_a_switch_and_a_level(self):
        # #534: under the card of a Mod that asks, and only there. Off until the DJ allows it; the level is there while it is on.
        name = "<b>Player</b>"
        def mods(phones, sound, **more):
            return ["now:deck", "mods", {"headphones": phones, "mods": [{"id": "player", "name": name, "installed": True, "enabled": True, "headphoneSound": True, "sound": sound, **more},
                                                                        {"id": "clock", "name": "Clock", "installed": True, "enabled": True}]}]
        show = [["go", "s-more"], ["now:js", "showMods()"], ["wait", 300]]
        row, says = "#modRows .mod-sound", "[...document.querySelectorAll('#modRows .mod-sound')].map(r => [r.previousElementSibling.querySelector('b').textContent, !!r.querySelector('input[type=checkbox]')?.checked, r.querySelector('input[type=range]')?.value || '', r.querySelectorAll('.sub')[1]?.textContent || ''])"
        on, off = {"on": True, "level": 3}, {"on": False, "level": 1}
        (closed, a), (open_, b), (_, c), (refused, d), (none, _), (stopped, _), (bad, _), (late, _) = self.look(
            ([], [], [mods("yes", off), *show, mods("yes", {"on": True, "level": 1}), ["nth", row + " input[type=checkbox]", 0], ["wait", 300]], says),
            ([], [], [mods("yes", on), *show, mods("yes", {"on": True, "level": 7}), ["slide", row + " input[type=range]", "7"], ["wait", 300]], says),
            ([], [], [mods("yes", on), *show, mods("yes", off), ["nth", row + " input[type=checkbox]", 0], ["wait", 300]], says),
            ([], [], [mods("yes", off), *show, ["now:refuse", "^POST .*mods", 500, "no space left on device"], ["nth", row + " input[type=checkbox]", 0], ["wait", 300]], says),
            ([], [], [mods("none", on), *show], "[document.querySelectorAll('%s input').length, document.querySelector('%s .sub').textContent]" % (row, row)),
            ([], [], [mods("off", on), *show], "[document.querySelectorAll('%s input').length, document.querySelector('%s .sub').textContent]" % (row, row)),
            ([], [], [mods("yes", on, valid=False), *show], says),
            ([], [], [mods("yes", on, soundWaits=True), *show], "[document.querySelectorAll('%s input').length, document.querySelector('%s .sub').textContent]" % (row, row)))
        address = next(path for method, path, body in a if method == "POST")
        self.assertEqual((closed, self.sent(a, address)), ([[name, True, "1", "Level 1 of 10"]], [{"id": "player", "action": "sound", "on": True}]))
        self.assertEqual((open_, self.sent(b, address)), ([[name, True, "7", "Level 7 of 10"]], [{"id": "player", "action": "sound", "level": 7}]))
        self.assertEqual(self.sent(c, address), [{"id": "player", "action": "sound", "on": False}])
        self.assertEqual((refused, len(self.sent(d, address))), ([[name, False, "", ""]], 1), "a unit that says no: the switch is where it was")
        self.assertEqual(none, [0, "This Mod can play into the headphones, but this model has no headphone output."])
        self.assertEqual(stopped, [0, "This Mod can play into the headphones, but the EngineX sound functions are switched off on this unit."])
        self.assertEqual(bad, [], "a Mod that cannot be used")
        self.assertEqual(late, [2, "Four other Mods play into the headphones already. This one is heard as soon as one of them is switched off."])

    def test_what_is_no_longer_so_is_read_again(self):
        # A phone that slept for an hour, and a deck that was away. What somebody has typed is still there.
        change = [["deck", "broadcast", self.AIR], ["deck", "drives", []], ["deck", "ui", {"performanceMode": "club"}]]
        hour, away = [["now:js", "$('bcUrl').value = 'typed'"], ["now:wait", 3_600_000], ["now:wake"], ["wait", 900]], [["now:js", "$('bcUrl').value = 'typed'"], ["now:away", False], ["now:js", "jobs()"], ["wait", 900]]
        gone = [["now:away", True], ["now:js", "jobs().catch(() => 0)"], ["now:wait", 100]]
        says = "[$('st1').textContent, $('st2').textContent, lastAir.streaming, $('bcUrl').value, document.body.classList.contains('offline')]"
        (slept, _), (back, _), (short, log) = self.look(([], [], change + hour, says), ([], [], gone + change + away, says), ([], [], [["now:wait", 5000], ["now:wake"], ["wait", 900]], says))
        self.assertEqual(slept, ["No writable drive", "Club", True, "typed", False])
        self.assertEqual(back, slept)
        self.assertEqual([r for r in log if r[1] not in ON_ITS_OWN], [], "a glance at another app costs the deck nothing")

    def test_a_page_that_is_signed_out_leads_to_the_sign_in(self):
        out = [["now:refuse", "/api/", 401, "console login required"], ["now:js", "jobs().catch(() => 0)"], ["now:wait", 100]]
        (_, log), (_, other) = self.look(([], [], out, "0"), ([], [], [["now:refuse", "/api/", 401, "source is not logged in"], *out[1:]], "0"))
        self.assertIn(["GO", "the page again", ""], log)
        self.assertNotIn(["GO", "the page again", ""], other)


@unittest.skipUnless(CHROMIUM, "chromium is not installed")
class Fits(unittest.TestCase):
    """Everything on every page has room, can be read and can be hit, in each language: on the narrowest phone, a usual one and a laptop."""

    def test_every_page_in_every_language(self):
        looks = [(w, lang, light, state) for w in (320, 390, 1280) for lang, light, state in (
            ("en", "night", []), ("zh-Hans", "day", []), ("zh-Hant", "night", []), ("es", "day", []), ("es", "night", ["apple", "remote", "tslogin", "quarantine", "fallback", "onair", "requests"]), ("es", "night", ["player", "recording"]))]
        jobs = [{"what": "fits", "w": w, "lang": lang, "light": light, "state": state, "places": PLACES} for w, lang, light, state in looks]
        found = {}
        for (w, lang, light, _), a in zip(looks, browse(PAGE.read_text(encoding="utf-8"), jobs)):
            self.assertNotIn("error", a)
            for what in a["found"]:
                found.setdefault(what, []).append(f"{w} {lang} {light}")
        self.maxDiff = None  # a machine with other letters: the whole list, not its first forty letters
        self.assertEqual("\n".join(f"{what}  [{', '.join(at)}]" for what, at in found.items()), "")

    def test_the_rows_that_only_some_models_have(self):
        # Headphone Gain (#540), the arrows beside the track name (#542) and Mic 2's own FX (#493): the unit of the other tests has none of them.
        ui = {"board": "PRIMEGO", "headphoneGain": -10, "trackArrows": True, "micFx": "echo", "micFx2": "reverb", "micFx2Amount": 100, "capabilities": {
            "outputEq": True, "mixer": True, "trackGain": True, "stemsEq": True, "jogWheel": True, "micFx": True, "micFx2": True, "headphoneGain": True, "trackSkipKeys": False}}
        jobs = [{"what": "fits", "w": w, "lang": lang, "light": "night", "state": [], "deck": [["ui", ui]], "places": ["s-deck.sound", "s-deck.screen", "s-deck.stems"]}
                for w in (320, 390, 1280) for lang in ("en", "zh-Hans", "zh-Hant", "es")]
        seen = [{"what": "steps", "w": 390, "state": [], "deck": [["ui", ui]], "tasks": [{"answer": "yes", "steps": [["go", place]], "look": look}]} for place, look in (
            ("s-deck.sound", "[!!$('s-deck').querySelector('[data-num=headphoneGain]').offsetHeight, document.querySelector('[data-val=headphoneGain]').textContent, document.querySelector('[data-sound=phones]').classList.contains('kid')]"),
            ("s-deck.screen", "[!!document.querySelector('[data-toggle=trackArrows]').closest('.setting').offsetHeight]"))]
        self.maxDiff = None
        *fits, sound, screen = browse(PAGE.read_text(encoding="utf-8"), jobs + seen)
        for job, a in zip(jobs, fits):
            with self.subTest(width=job["w"], lang=job["lang"]):
                self.assertNotIn("error", a)
                self.assertEqual("\n".join(a["found"]), "")
        self.assertEqual(sound["done"][0]["seen"], [True, "-10 dB", False])  # there, its value, and not marked as part of the Output EQ above it
        self.assertEqual(screen["done"][0]["seen"], [True])

    def test_the_echo_beats_of_the_64_bit_models(self):
        # #547: PRIME 4 G2 and SYSTEM ONE. The row fits, says what is chosen, sends a choice, and is there on no other model.
        ui = {"board": "PRIME4G2", "outputEq": False, "micFx": "off", "micEchoBeats": "0.5", "capabilities": {"mixer": True, "trackGain": True, "stemsEq": True, "headphoneGain": True, "micEchoBeats": True}}
        jobs = [{"what": "fits", "w": w, "lang": lang, "light": light, "state": [], "deck": [["ui", ui]], "places": ["s-deck.sound"]}
                for w in (320, 390, 1280) for lang in ("en", "zh-Hans", "zh-Hant", "es") for light in ("night", "day")]
        look = "[!!document.querySelector('[data-sound=echoBeat]').offsetHeight, $('micEchoBeats').value, !!document.querySelector('[data-sound=mic]').offsetHeight]"
        seen = [{"what": "steps", "w": 390, "state": [], "deck": deck, "tasks": [{"answer": "yes", "steps": [["go", "s-deck.sound"]] + steps, "look": look}]}
                for deck, steps in (([["ui", ui]], []), ([["ui", ui]], [["choose", "#micEchoBeats", "0.25"]]), ([], []))]
        self.maxDiff = None
        *fits, there, chosen, other = browse(PAGE.read_text(encoding="utf-8"), jobs + seen)
        for job, a in zip(jobs, fits):
            with self.subTest(width=job["w"], lang=job["lang"], light=job["light"]):
                self.assertNotIn("error", a)
                self.assertEqual("\n".join(a["found"]), "")
        self.assertEqual(there["done"][0]["seen"], [True, "0.5", False])
        self.assertIn(["POST", "/api/ui?micEchoBeats=0.25", ""], [r[:3] for r in chosen["done"][0]["log"]])
        self.assertEqual(other["done"][0]["seen"][0], False)

    def test_names_from_outside_neither_become_markup_nor_push_the_page_apart(self):
        # Drives, accounts' playlists, songs, Mods and sets are named by other people; a thousand songs and five hundred Stems files are a normal evening.
        names = ["VERYLONGNAMEWITHOUTANYSPACEINIT0123456789VERYLONGNAMEWITHOUTANYSPACEINIT", "<b>Mo's</b> \"كارت\" <img src=x onerror=parent.postMessage('markup','*')>", "안녕하세요세계여러분모두반갑습니다", "🎧🔥" * 12, "Ordinary"]
        name = lambda i: names[i % len(names)] + (f" {i}" if i >= len(names) else "")
        deck = [["drives", [{"name": n, "kind": "usb", "path": "/media/" + n, "free": 4e9, "total": 9e9} for n in names[:4]]],
                ["mods", {"mods": [{"id": f"m{i}", "name": name(i), "version": "1", "author": name(i + 1), "category": names[0], "installed": True, "enabled": i % 2 == 0, "drive": "internal"} for i in range(40)], "community": []}],
                ["sessions/spo/playlists", [{"id": f"p{i}", "title": name(i), "count": 1000} for i in range(60)]],
                ["sessions/spo/tracks", [{"id": f"t{i}", "title": name(i), "artist": name(i + 1), "durationMs": 221000} for i in range(1000)]],
                ["tracklists", {"sets": [{"drive": names[0], "id": i, "title": name(i), "startTime": "2026-12-05 23:10"} for i in range(60)], "unavailable": names[:2]}],
                ["stems/files", {"drives": names[:2], "engines": ["stock"], "files": [{"libraryUuid": "u", "trackId": i + 1, "token": f"k{i}", "title": name(i), "artist": name(i + 1), "trackPath": "Music/" + name(i), "filename": "a.stems",
                                                                                      "drive": names[i % 2], "engine": "stock", "host": names[0], "sizeBytes": 4e7, "renderable": True} for i in range(500)]}],
                ["ui", {"beatFxNames": names, "rekordboxShare": names[0]}], ["tunnel", {"enabled": True, "status": "running", "publicUrl": "https://" + names[0].lower() + ".example.com"}]]
        places = ["", "s-music", "s-music.drop", "s-files.stems", "s-files.prepare", "s-files.sets", "s-files.analyze", "s-files.traktor", "s-files.rekordbox", "s-deck.fx", "s-remote.reach", "s-more"]
        jobs = [{"what": "fits", "w": w, "light": "night", "deck": deck, "places": places, "state": []} for w in (320, 390, 1280)]
        jobs += [{"what": "steps", "w": 390, "deck": deck, "state": [], "tasks": [{"answer": "yes", "steps": [["click", '[data-provider="spotify"]'], ["named", "#rows", "open", 0]], "look": "[$('rows').children.length, document.documentElement.scrollWidth <= innerWidth, $('rows').querySelectorAll('img, b b').length]"}]}]
        self.maxDiff = None
        *fits, songs = browse(PAGE.read_text(encoding="utf-8"), jobs)
        for w, a in zip((320, 390, 1280), fits):
            with self.subTest(width=w):
                self.assertNotIn("error", a)
                self.assertNotIn("markup", a)
                self.assertEqual("\n".join(x for x in a["found"] if "a column of letters" not in x), "")
        self.assertNotIn("markup", songs)
        self.assertEqual(songs["done"][0]["seen"], [1000, True, 0])


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == "--record":
        record(*sys.argv[2:4])
    else:
        unittest.main()
