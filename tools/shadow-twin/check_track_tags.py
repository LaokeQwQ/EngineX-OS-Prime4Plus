#!/usr/bin/env python3
"""The Mod "Track Tags" on one model, in the real Engine, with a finger (#603).

    SHADOW_TWIN_WORK=/var/tmp/tt-JC11 SHADOW_TWIN_BOARD=JC11 SHADOW_TWIN_CARD=card0 SHADOW_TWIN_PANEL=90 \
        python3 tools/shadow-twin/check_track_tags.py --pictures DIR track-tags-1.0.0.tar.gz

The stick has an Engine library of its own, made from the model's Demo library: songs with and without tags in their comments. A line says FAIL when
something of the Mod's window lies on something else or outside, when a touch does nothing, when a comment is not where it belongs, when another
song's row changed. Exit code 1 when a line says FAIL."""
import argparse
import json
import os
import re
import shutil
import signal
import sqlite3
import subprocess
import sys
import tarfile
import time
from contextlib import closing, suppress
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import check_mod_screens  # noqa: E402
from PIL import Image  # noqa: E402
import check_track_screen as page  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import browse_rows, wait_for  # noqa: E402
from check_rb_no_reanalysis import squeeze  # noqa: E402

SIDE = check_mod_screens.SIDE
VOLUME = check_mod_screens.check_eject.VOLUME
MOD = "track-tags"
# (title, comment as it is on the stick before anything, genre)
SONGS = [
    ("T01 Aurora Lane", "", "Tech House"),
    ("T02 Bright Harbour", "great intro", "House"),
    ("T03 Copper Sky", "#peak", "Techno"),
    ("T04 Deep Field", "#warmup, long outro", "House; Techno"),
    ("T05 Evening Glass", "#peak, #vocal", "Disco"),
    ("T06 Far Été 한글", "Été ünïcode 한글 ガラス", "House"),
    ("T07 Grey Tide", "a very long note " * 14 + "end of it", "Techno"),
    ("T08 High Water", "[deep] note", "Deep House"),
    ("T09 Indigo", "/* Deep / Vocal */", "House"),
    ("T10 Jade Road", "", "Trance"),
    ("T11 Kite", "#Peak, nice", "Techno"),
    ("T12 Low Tide", "5 stars", ""),
]
JS = """(() => {""" + page.HELP + """ %s })()"""
# What is on the screen below an item: texts and touch areas that lie on each other or outside, and texts that are cut.
TIDY = """
 const R = find(top, o => o.objectName === %s); if (!R) return JSON.stringify({open: false});
 const inter = (a, b) => [Math.max(a[0], b[0]), Math.max(a[1], b[1]), Math.min(a[2], b[2]), Math.min(a[3], b[3])];
 const area = a => Math.max(0, a[2] - a[0]) * Math.max(0, a[3] - a[1]);
 const rect = (o, x, y, w, h) => { const a = o.mapToItem(p, x, y), z = o.mapToItem(p, x + w, y + h);
   return [Math.min(a.x, z.x), Math.min(a.y, z.y), Math.max(a.x, z.x), Math.max(a.y, z.y)].map(Math.round) };
 const texts = [], taps = [], cut = [], out = [], whole = [0, 0, p.width, p.height], inside = box(R);
 const go = (o, clip, path, scrolls) => {
  if (!o || o.visible === false || o.opacity === 0) return;
  const b = box(o);
  if (o.clip) clip = inter(clip, b);
  if (o.contentY !== undefined && o.contentHeight !== undefined) scrolls = scrolls || o.contentHeight > o.height + 1 || o.contentWidth > o.width + 1;
  if (typeof o.text === "string" && o.text !== "" && o.paintedWidth !== undefined && o.font !== undefined) {
   const w = o.paintedWidth, h = o.paintedHeight;
   const x = o.horizontalAlignment === Text.AlignHCenter ? (o.width - w) / 2 : o.horizontalAlignment === Text.AlignRight ? o.width - w : 0;
   const y = o.verticalAlignment === Text.AlignVCenter ? (o.height - h) / 2 : 0;
   const full = rect(o, x, y, w, h), seen = inter(full, clip);
   if (area(seen) > 4) texts.push({t: o.text.slice(0, 50), r: seen, k: path});
   if (o.truncated) cut.push(o.text.slice(0, 80));
   if (!scrolls && area(full) > 4 && (full[0] < inside[0] - 1 || full[2] > inside[2] + 1 || full[1] < inside[1] - 1 || full[3] > inside[3] + 1)) out.push({t: o.text.slice(0, 50), r: full});
  }
  if (o.containsPress !== undefined && o.width > 0 && o.height > 0) {
   const seen = inter(b, clip);
   if (area(seen) > 4 && area(b) < area(inside) * 0.5) taps.push({t: String((o.parent && o.parent.objectName) || o.objectName || ""), r: seen, k: path});
  }
  const c = o.children || [];
  for (let i = 0; i < c.length; i++) go(c[i], clip, path + "." + i, scrolls);
 };
 go(R, whole, "0", false);
 const nested = (a, b) => a.k === b.k || a.k.startsWith(b.k + ".") || b.k.startsWith(a.k + ".");
 // A panel's own touch area lies under all of its buttons: painted first, and it holds them whole.
 const under = (a, b) => a.r[0] <= b.r[0] && a.r[1] <= b.r[1] && a.r[2] >= b.r[2] && a.r[3] >= b.r[3] && area(a.r) > area(b.r) * 3;
 const on = list => { const hits = []; for (let i = 0; i < list.length; i++) for (let j = i + 1; j < list.length; j++) {
   const a = list[i], b = list[j], x = inter(a.r, b.r);
   if (!nested(a, b) && !under(a, b) && x[2] - x[0] > 2 && x[3] - x[1] > 2) hits.push([a.t, b.t, a.r, b.r]); } return hits.slice(0, 8) };
 return JSON.stringify({open: true, panel: [p.width, p.height], box: inside, texts: texts.length, taps: taps.length, textOnText: on(texts), tapOnTap: on(taps), outside: out.slice(0, 8), cut: cut.slice(0, 12),
   words: texts.map(t => t.t)});
"""
# The rows of the list on the screen and what the Mod has drawn on each.
ROWS = """
 const out = [];
 const go = o => {
  if (!o || o.visible === false) return;
  if (o.absolutePath !== undefined && o.modelData) {
   const marks = [];
   const look = x => { if (!x || x.visible === false) return; const n = String(x.objectName || ""); if (/^cc(Stripe|RowIcons|PairMark|PendingDot|TintPiece|TintOver)/.test(n) && x.width > 0) marks.push([n, x.color !== undefined ? String(x.color) : ""]);
     for (const c of x.children || []) look(c) };
   look(o);
   if (o.parent) for (const c of o.parent.children || []) if (/^cc(Overlay|TintLayer)$/.test(String(c.objectName)) && c.ov !== undefined ? c.ov && c.ov.row === o : c.row === o) look(c);
   const t = /t(\\d\\d)\\.m4a$/.exec(String(o.absolutePath)), f = /x(\\d{5})\\.m4a$/.exec(String(o.absolutePath));
   out.push({n: t ? Number(t[1]) : 0, file: t ? "t" + t[1] : f ? "x" + f[1] : "", y: box(o)[1], marks: marks});
   return;
  }
  for (const c of o.children || []) go(c);
 };
 go(top);
 return JSON.stringify(out.sort((a, b) => a.y - b.y));
"""


def make_content(rootfs: Path, out: Path, extra: int = 0) -> None:
    """A stick's content: an Engine library made from the Demo library of the model, with the SONGS (real audio, one of the two Demo files each)
    and `extra` more rows whose files are a few bytes: a big library for the list."""
    demo = rootfs / "usr/Engine/Content/DemoDevice"
    shutil.rmtree(out, ignore_errors=True)
    database = out / "Engine Library/Database2"
    shutil.copytree(demo / "Engine Library/Database2", database, copy_function=shutil.copyfile)
    music = out / "Music"
    music.mkdir()
    audio = sorted(demo.glob("*.m4a"))
    with closing(sqlite3.connect(database / "m.db")) as db:
        db.row_factory = sqlite3.Row
        rows = [dict(r) for r in db.execute("SELECT * FROM Track WHERE filename LIKE '%.m4a' ORDER BY id")]
        by_name = {a.name: a for a in audio}
        rows = [r for r in rows if r["filename"] in by_name]
        perf = {r["id"]: dict(db.execute("SELECT * FROM PerformanceData WHERE trackId=?", (r["id"],)).fetchone()) for r in rows}
        for table in ("PlaylistEntity", "PreparelistEntity"):
            with suppress(sqlite3.OperationalError):
                db.execute(f"DELETE FROM {table}")
        db.execute("DELETE FROM Track")

        def add(title: str, name: str, comment: str, genre: str, n: int, source: dict, with_analysis: bool) -> None:
            row = dict(source)
            row.pop("id")
            row.update(path=f"../Music/{name}", filename=name, title=title, artist=f"Artist {n % 40:02d}", comment=comment, genre=genre,
                       originTrackId=0, originDatabaseUuid="", uri=None)
            cur = db.execute(f"INSERT INTO Track ({','.join(row)}) VALUES ({','.join('?' * len(row))})", tuple(row.values()))
            if with_analysis:
                p = dict(perf[source["id"]], trackId=cur.lastrowid)
                db.execute(f"INSERT OR REPLACE INTO PerformanceData ({','.join(p)}) VALUES ({','.join('?' * len(p))})", tuple(p.values()))

        for n, (title, comment, genre) in enumerate(SONGS):
            source = rows[n % len(rows)]
            name = f"t{n + 1:02d}.m4a"
            shutil.copyfile(by_name[source["filename"]], music / name)
            add(title, name, comment, genre, n, source, True)
        tags = ["", "", "#peak", "#warmup", "#peak, #vocal", "great intro", "#closing, long outro", ""]
        for n in range(extra):
            name = f"x{n:05d}.m4a"
            (music / name).write_bytes(b"\0" * 64)
            add(f"X{n:05d} Filler {n * 7919 % 10007:05d}", name, tags[n % len(tags)], "House", n, rows[n % len(rows)], False)
        db.commit()


class TrackTags(check_mod_screens.Screens):
    taken = 0
    # The two decks a DJ has at hand (the players show 1 and 3).
    decks = (1, 3) if twin.BOARD in ("JP07", "JP13") else (1, 2)

    def js(self, body: str, timeout: float = 20.0):
        return twin.evj(SIDE, JS % body, timeout=timeout)

    def finger(self, what: str, held: float = 0.12) -> bool:
        if not twin.evj(SIDE, page.FINGER % (what, "press")):
            return False
        time.sleep(held)
        return twin.evj(SIDE, page.FINGER % (what, "release"))

    def tap(self, name: str, held: float = 0.12) -> bool:
        return self.finger(f'find(top, o => o.objectName === "{name}")', held)

    def tap_text(self, text: str, under: str = "", held: float = 0.12) -> bool:
        base = f'find(top, o => o.objectName === "{under}")' if under else "top"
        return self.finger(f'find({base}, o => o.visible && typeof o.text === "string" && o.paintedWidth !== undefined && o.text === {json.dumps(text)})', held)

    def there(self, name: str) -> bool:
        return self.js(f'return JSON.stringify(!!find(top, o => o.objectName === "{name}"))')

    def picture(self, name: str) -> None:
        """What the panel gets (panel_shot.c) where Engine draws on the card, else what Engine paints itself."""
        if not self.args.pictures:
            return
        self.taken += 1
        target = self.args.pictures / f"{twin.BOARD}-{self.taken:02d}-{name}.png"
        if twin.GEN2 and not twin.SCREEN64:
            try:
                shutil.copy2(twin.grab_one(SIDE, f"tt-{name}")[0], target)
            except TimeoutError as e:
                print("no picture:", e, flush=True)
            return
        tmp = twin.WORK / SIDE / "tmp"
        raw = tmp / "panel-shot.rgba"
        raw.unlink(missing_ok=True)
        (tmp / "panel-shot.want").touch()
        twin.ev(SIDE, "root.transformed.opacity = 0.999; Qt.callLater(() => { root.transformed.opacity = 1 }); 'draw'")
        wait_for(raw.is_file, timeout=30, interval=0.05, label="a frame")
        data = raw.read_bytes()
        size = int.from_bytes(data[:4], "little"), int.from_bytes(data[4:8], "little")
        picture = Image.frombytes("RGBA", size, data[8:]).convert("RGB").transpose(Image.Transpose.FLIP_TOP_BOTTOM)
        picture.rotate(int(os.environ.get("SHADOW_TWIN_PANEL", "0")), expand=True).save(target)

    def tidy(self, what: str, under: str = "ccColoursPanel", say: bool = True) -> dict:
        got = self.js(TIDY % json.dumps(under))
        bad = {k: got.get(k) for k in ("textOnText", "tapOnTap", "outside") if got.get(k)}
        if say:
            self.say(got.get("open", False) and not bad, f"{what}: open, {got.get('texts')} texts, {got.get('taps')} touch areas, nothing on anything else or outside" +
                     (f"; cut with …: {got.get('cut')}" if got.get("cut") else ""), bad or got)
        return got

    def rows(self) -> list[dict]:
        return self.js(ROWS)

    def comments(self) -> dict[str, str]:
        """Every song's comment as it is in the library on the stick (read from a copy taken in the unit's namespace)."""
        copy = twin.WORK / "tt-m.db"
        for suffix in ("", "-wal"):
            Path(f"{copy}{suffix}").unlink(missing_ok=True)
            self.in_ns("cp", f"{twin.WORK / SIDE / 'root/media' / VOLUME}/Engine Library/Database2/m.db{suffix}", f"{copy}{suffix}", check=False)
        with closing(sqlite3.connect(copy)) as db:
            return {t: c or "" for t, c in db.execute("SELECT title, comment FROM Track")}

    def table(self) -> dict[int, tuple]:
        """The whole of every song's row, to see that exactly one changed."""
        self.comments()
        with closing(sqlite3.connect(twin.WORK / "tt-m.db")) as db:
            return {r[0]: r for r in db.execute("SELECT * FROM Track")}

    def stick_file(self, rel: str) -> str:
        return self.in_ns("cat", f"{twin.WORK / SIDE / 'root/media' / VOLUME}/{rel}", check=False).stdout

    def helper(self) -> list[dict]:
        """The Mod's processes on the unit: number, command line, memory, and what they listen on."""
        space = os.readlink(f"/proc/{twin.init_pid_of(SIDE)}/ns/mnt")
        out = []
        for p in os.listdir("/proc"):
            with suppress(OSError):
                if not p.isdigit() or os.readlink(f"/proc/{p}/ns/mnt") != space:
                    continue
                cmd = Path(f"/proc/{p}/cmdline").read_bytes().replace(b"\0", b" ").decode(errors="replace").strip()
                if "track-tags" in cmd and "curl" not in cmd:
                    status = Path(f"/proc/{p}/status").read_text()
                    rss = int(status.split("VmRSS:")[1].split()[0]) if "VmRSS:" in status else 0
                    out.append({"pid": int(p), "cmd": cmd, "kB": rss})
        return out

    def listening(self) -> list[str]:
        r = subprocess.run(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-n", "--", "ss", "-lntup"], capture_output=True, text=True)
        return [" ".join(line.split()) for line in r.stdout.splitlines() if "track-tags" in line]

    def console_cc(self) -> None:
        twin.switch_view_one(SIDE, "cc")
        time.sleep(1.2)

    def browse(self) -> None:
        twin.ev(SIDE, "if (PlanckGUI.views.controlCenter) PlanckGUI.views.controlCenter.close(); root.rtTr('/GUI/ShowBrowseView').state = true; 'browse'")
        time.sleep(1.5)

    def row_of(self, title: str) -> int:
        same = lambda v: squeeze(v.partition(":")[2]) == squeeze(title[:40])  # noqa: E731 (the answers lose a space where a line of the log is wrapped)
        b = wait_for(lambda: (b := browse_rows(SIDE)) and any(same(v) for r in b["rows"] for v in r["vals"]) and b, timeout=15, label=f"the row of {title}")
        return next(r["i"] for r in b["rows"] if any(same(v) for v in r["vals"]))

    def hold(self, title: str) -> bool:
        """Tap and hold a song in the list: Track Info."""
        i = self.row_of(title)
        twin.ev(SIDE, f"root.rtTr('/GUI/ShowBrowseView').state = true; root.rtTr('/Client/Librarian/{browse_rows(SIDE)['who']}/CurrentIndex').unnormalized = {i}; 'at'")
        time.sleep(0.6)
        for _ in range(3):
            self.finger(page.ROW % i, 1.3)
            time.sleep(0.8)
            if self.there("Browser_TrackList_TrackInfo"):
                return True
        return False

    def close_dialogs(self) -> None:
        self.press("/GUI/CloseDialogs")
        time.sleep(1.0)

    def begin(self) -> None:
        if not (twin.GEN2 and not twin.SCREEN64):
            lens = twin.WORK / "bin/panel-shot.so"
            if not lens.is_file():
                subprocess.run([twin.CC, "-O2", "-shared", "-fPIC", "-Wall", "-Wextra", "-o", str(lens), str(HERE / "panel_shot.c"), "-ldl"], check=True)
            os.environ["SHADOW_TWIN_PRELOAD"] = str(lens)
        if twin.BOARD == "NH08":  # a Mixstream Pro's Engine quits to update its panel unless the panel says who it is (ui-monkey.sh)
            panel = twin.WORK / "bin/ctlseq.so"
            if not panel.is_file():
                subprocess.run([twin.CC, "-O2", "-shared", "-fPIC", "-o", str(panel), str(HERE.parent / "az01-packer/controller-seq-fixture.c"), "-ldl", "-lpthread"], check=True)
            os.environ["SHADOW_TWIN_PRELOAD"] = f"{os.environ.get('SHADOW_TWIN_PRELOAD', '')}:{panel}"
            os.environ["SHADOW_TWIN_ENV"] += " CTLSEQ_TRACE=/dev/null CTLSEQ_IDENTITY='F0 7E 00 06 02 00 01 3F 3F 00 00 01 00 00 31 00 F7'"
        super().begin()

    def demo(self) -> Path:
        content = twin.WORK / "tags-content"
        if not (content / "Engine Library/Database2/m.db").is_file():
            make_content(twin.WORK / "base/ro", content, int(os.environ.get("TAGS_EXTRA_SONGS", "0")))
        return content

    def install(self, package: Path) -> None:
        got = json.loads(self.console("POST", "/v1/enginex/mods/upload", "-H", "Content-Type: application/gzip", "--data-binary", f"@{package}") or "{}")
        self.say("id" in got, f"{package.name} is installed through the console", got)

    def mod_state(self) -> dict:
        return {m["id"]: m for m in json.loads(self.console("GET", "/v1/enginex/mods"))["mods"]}.get(MOD, {})

    def reinsert(self) -> None:
        """Eject, the stick out, the stick in again."""
        got = self.eject()
        self.say(got.get("went", False), "Eject lets the stick go", got)
        self.tell("pull")
        time.sleep(1.0)
        self.plug()

    # --- the Mod's window ------------------------------------------------------------------------------------------

    def fits(self, what: str) -> dict:
        got = self.tidy(what)
        if got.get("open"):
            b, (w, h) = got["box"], got["panel"]
            self.say(b[0] >= 0 and b[1] >= 0 and b[2] <= w and b[3] <= h, f"{what}: the window fits the screen {w}x{h}: {b}", got["box"])
        return got

    def open_window(self, what: str = "the tile") -> bool:
        self.console_cc()
        if not self.there("ccTile"):
            self.say(False, f"{what}: the Track Tags tile is in the Control Center")
            return False
        self.say(self.tap("ccTile"), f"{what}: the tile can be touched")
        with suppress(AssertionError):
            wait_for(lambda: self.there("ccColoursPanel"), timeout=8, interval=0.3, label="the window")
        time.sleep(1.2)
        return self.say(self.there("ccColoursPanel"), f"{what}: a touch on the tile opens the window")

    def shut_window(self, what: str) -> None:
        self.say(self.tap("ccPopClose"), f"{what}: the close button can be touched")
        time.sleep(0.8)
        self.say(not self.there("ccColoursPanel"), f"{what}: the window is closed")

    def step(self, name: str, what: str, picture: str = "", say: bool = True, under: str = "ccColoursPanel") -> dict | None:
        """Touch `name`, then look at what came."""
        if not self.tap(name):
            self.say(False, f"{what}: {name} can be touched")
            return None
        time.sleep(1.2)
        got = self.tidy(what, under, say)
        if picture:
            self.picture(picture)
        return got

    def tour_window(self, label: str, deep: bool) -> None:
        """Every page of the window opens and closes, nothing lies on anything else."""
        for tab, name in (("View", "show"), ("Pairs", "pairs"), ("Edit", "tags"), ("Groups", "groups"), ("Look", "look"), ("More", "more")):
            self.step(f"ccPopTab{tab}", f"{label}: page {name}", f"{label}-{name}")
            if not deep:
                continue
            if tab == "Pairs":
                if self.step("ccPrOptions", f"{label}: pairs options", f"{label}-pairs-options"):
                    self.step("ccPrBack", f"{label}: back to New pair", say=False)
                if self.step("ccPrAll", f"{label}: all pairs", f"{label}-pairs-all"):
                    self.step("ccPrBack", f"{label}: back to New pair", say=False)
            if tab == "Edit":
                if self.step("ccEdRule0", f"{label}: one tag", f"{label}-tag"):
                    self.step("ccEdBack", f"{label}: back to the tags", say=False)
                if self.step("ccEdCopy", f"{label}: copy settings", f"{label}-copy"):
                    self.step("ccEdCopyBack", f"{label}: back to the tags", say=False)
                if self.step("ccEdTargetBtn", f"{label}: whose settings", f"{label}-whose"):
                    self.step("ccEdPickBack", f"{label}: back to the tags", say=False)
            if tab == "Look":
                for i in range(4):
                    if self.there(f"ccLookTab{i}"):
                        self.step(f"ccLookTab{i}", f"{label}: look, tab {i}", f"{label}-look{i}")
            if tab == "More":
                if self.step("ccConvOpen", f"{label}: tag converter", f"{label}-converter"):
                    self.step("ccConvBack", f"{label}: back to More", say=False)

    # --- what a DJ sees of the Mod ---------------------------------------------------------------------------------

    def api(self, method: str, path: str, body: dict | None = None) -> dict:
        """The Mod's helper, asked as its own pages ask it (the deck's loopback)."""
        r = subprocess.run(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-n", "--", "curl", "-s", "-m", "20", "-X", method, f"http://127.0.0.1:21861{path}",
                            *(["-H", "Content-Type: application/json", "-d", json.dumps(body)] if body is not None else [])], capture_output=True, text=True)
        try:
            return json.loads(r.stdout or "{}")
        except ValueError:
            return {"raw": r.stdout[:300]}

    def marks(self) -> dict[str, list]:
        """{title: what the Mod draws on its row} of the list on the screen."""
        return {SONGS[r["n"] - 1][0]: r["marks"] for r in self.rows() if r["n"]}

    def coloured(self, what: str, expect: dict[str, bool]) -> None:
        def wrong() -> tuple[dict, dict]:
            got = self.marks()
            return got, {t: got.get(t) for t, want in expect.items() if t in got and bool([m for m in got[t] if not m[0].startswith("ccPendingDot")]) != want}
        t0 = time.monotonic()
        got, bad = wrong()
        while bad and time.monotonic() - t0 < 25:  # the Mod looks for new rows by itself; how long it takes is worth knowing
            time.sleep(0.3)
            got, bad = wrong()
        if time.monotonic() - t0 > 1.0:
            print(f"TIME {what}: the colours were there {time.monotonic() - t0:.1f} s after the first look", flush=True)
        self.say(bool([t for t in expect if t in got]) and not bad, f"{what}: colours on the rows with a tag and on no other", {"wrong": bad, "rows": sorted(got)})

    def changed(self, before: dict, after: dict) -> dict[str, list[str]]:
        """{title: the columns that are not what they were}. Engine writes the whole row of a song that was played, and an empty text for one that was
        missing (NULL): that says the same and is no change."""
        with closing(sqlite3.connect(twin.WORK / "tt-m.db")) as db:
            cols = [r[1] for r in db.execute("PRAGMA table_info(Track)")]
        title = cols.index("title")
        return {r[title]: [cols[i] for i, v in enumerate(r) if (was := before.get(k, r)[i]) != v and {was, v} != {None, ""}] for k, r in after.items() if before.get(k) != r}

    def chips_open(self, title: str) -> bool:
        if not self.say(self.hold(title), f"tap and hold on {title} opens Track Info"):
            return False
        with suppress(AssertionError):
            wait_for(lambda: self.there("ccColourButton"), timeout=10, interval=0.3, label="the Tags button")
        time.sleep(1.5)
        return self.say(self.there("ccColourButton"), "the Tags button is in Track Info")

    def tag_in_track_info(self, title: str, words: list[str], label: str) -> None:
        if not self.chips_open(title):
            return
        self.picture(f"{label}-trackinfo")
        self.say(self.tap("ccColourButton"), "the Tags button can be touched")
        time.sleep(1.2)
        self.tidy(f"{label}: the tags of Track Info", "ccChipsGrid")
        self.picture(f"{label}-tags")
        for word in words:
            self.say(self.tap_text(word, "ccChipsGrid"), f"the tag {word} can be touched")
            time.sleep(0.5)
        self.say(self.tap("ccChipsSave"), "Save can be touched")
        time.sleep(2.0)
        said = self.js('const b = find(top, o => o.objectName === "ccChips"), out = []; const go = o => { if (!o || o.visible === false) return; if (typeof o.text === "string" && o.text) out.push(o.text); for (const c of o.children || []) go(c) }; go(b); return JSON.stringify(out)')
        self.say(any(t.startswith("Saved") for t in said or []), f"{title}: the Mod says it is saved", said)
        self.picture(f"{label}-saved")
        self.close_dialogs()

    # --- the search, a pair, the stick's own settings ---------------------------------------------------------------

    def count(self) -> int:
        return browse_rows(SIDE)["n"]

    def engine_q(self, body: str):
        """The search field of Engine's browser: `s` is its item, `f` its text field."""
        return twin.evj(SIDE, "(() => { const top = root.parent || root; let s = null; const st = [top]; let n = 0; while (st.length && n++ < 90000) { const it = st.pop(); "
                              'if (it.objectName === "Search" && it.pSearchString !== undefined) { s = it; break } for (const c of it.children || []) st.push(c) } '
                              + body + " })()")

    def fields(self) -> list[str]:
        return twin.evj(SIDE, "(() => { const h = Planck.librarianController.searchConstraintRolesList(), r = []; for (let i = 0; i < h.length; i++) r.push(String(h[i])); return JSON.stringify(r) })()")

    def leave_search(self) -> None:
        with suppress(RuntimeError, TimeoutError):
            self.engine_q('if (s) s.pSearchString.translator.string = ""; return JSON.stringify(1)')
        time.sleep(1.0)
        twin.ev(SIDE, "root.rtTr('/Client/Librarian/Collections').string = CollectionNameCraylist; 'list'")
        time.sleep(1.5)

    def search(self, songs: int) -> None:
        total = self.count()
        self.say(self.tap("StatusBar_SearchButton"), "Engine's search button can be touched")
        time.sleep(3.0)
        fields = self.fields()
        if not self.say(self.there("ccTagsButton"), "the Tags button is beside the search field"):
            return
        self.say(self.tap("ccTagsTap"), "it can be touched")
        time.sleep(2.5)
        self.tidy("the tag search window", "ccTagFind")
        self.picture("search-tags")
        self.say(self.tap("ccTagFind_peak"), "the tag peak can be touched")
        time.sleep(4.0)
        n = self.count()
        if n == total:
            print(f"KNOWN first tag search after the start: the box says #peak and all {n} songs stay listed; once more", flush=True)
            self.tap("ccTagFind_peak")
            time.sleep(2.0)
            self.tap("ccTagFind_peak")
            time.sleep(4.0)
            n = self.count()
        self.say(n == songs, f"search by the tag peak lists {songs} songs", {"listed": n, "of": total})
        self.picture("search-peak")
        self.say(self.tap("ccTagFindGo"), "Done can be touched")
        time.sleep(1.5)
        self.say(not self.there("ccTagFindPanel"), "the tag search window is closed")
        self.leave_search()
        print(f"      search fields before {fields}, after {self.fields()}", flush=True)

    def titles(self, when: str) -> None:
        """The rows of the list that have their text, as Engine's items say."""
        said = self.js('const out = []; const go = o => { if (!o || o.visible === false || o.opacity === 0) return; if (typeof o.text === "string" && /^T[0-9][0-9]/.test(o.text) && o.paintedWidth > 0) out.push(o.text.slice(0, 3)); '
                       'for (const c of o.children || []) go(c) }; go(top); return JSON.stringify(out)')
        print(f"      the list's titles {when}: {said}", flush=True)

    def pair(self, a: str, b: str) -> None:
        if not self.chips_open(a):
            return
        self.tap("ccColourButton")
        time.sleep(1.0)
        for name, what in (("ccChipsTabPairs", "Track Info: the Pairs tab"), ("ccPrNew", "New pair")):
            if not self.step(name, what, f"pair-{name[2:].lower()}", under="ccChipsGrid"):
                self.close_dialogs()
                return
        self.say(self.tap("ccPrPickList"), "Pick from track list can be touched")
        time.sleep(1.5)
        self.close_dialogs()
        self.say(self.there("ccPickLine"), "the list says which song is waiting for its partner")
        self.titles("with the line for the second song")
        self.picture("pair-pickline")
        if not self.chips_open(b):
            return
        self.tap("ccColourButton")
        time.sleep(1.5)
        self.tidy("the pair with both songs", "ccChipsGrid")
        self.picture("pair-both")
        self.say(self.tap("ccPrSave"), "Save pair can be touched")
        time.sleep(2.5)
        self.tidy("the saved pair", "ccChipsGrid")
        self.picture("pair-saved")
        self.close_dialogs()
        self.close_dialogs()
        saved = self.stick_file("Track Tags/pairs.json")
        self.say("t01.m4a" in saved and "t03.m4a" in saved, "the pair is in Track Tags/pairs.json on the stick", saved[:300])

    def stick_settings(self) -> None:
        if not self.open_window("for the stick's settings"):
            return
        self.step("ccPopTabEdit", "Tags", say=False)
        self.step("ccEdCopy", "Copy these settings to", say=False)
        self.step(f"ccEdCopyTo_{VOLUME}", "copy: the stick", "copy-stick", say=False)
        self.step("ccEdCopyGo", "copy: go", "copied", say=False)
        self.shut_window("after the copy")
        got = self.stick_file("Track Tags/colours.json")
        self.say('"peak"' in got and '"warmup"' in got, "the settings are on the stick (Track Tags/colours.json)", got[:200])

    # --- the unit ---------------------------------------------------------------------------------------------------

    def clock(self) -> list:
        """What stands in the clock's place."""
        return self.js('const c = find(top, o => o.objectName === "TimeIndicator"), out = []; const go = o => { if (!o || o.visible === false) return; '
                       'if (typeof o.text === "string" && o.text) out.push([String(o.objectName), o.text.replace(/[0-9]/g, "0")]); else if (o.objectName) out.push([String(o.objectName), ""]); '
                       'for (const x of o.children || []) go(x) }; go(c); return JSON.stringify(out)')

    def bar_tidy(self, what: str) -> None:
        import check_open_decks  # its list of everything in the bar at the top
        got = self.js(check_open_decks.BAR)
        w = (got.get("panel") or [0])[0]
        mine = [i for i in got["items"] if i[4]]
        hit = [[a[0] or a[2], b[0] or b[2], a[3], b[3]] for a in mine for b in got["items"] if not b[4]
               and a[3][0] < b[3][2] - 1 and b[3][0] < a[3][2] - 1 and a[3][1] < b[3][3] - 1 and b[3][1] < a[3][3] - 1]
        out = [i for i in mine if i[3][0] < 0 or i[3][2] > w]
        self.say(bool(mine) and not hit and not out, f"{what}: the bar is tidy: {' | '.join(i[2] for i in mine if i[1] == 'text')}", {"lies on": hit, "outside": out})

    def sound(self, since: float, what: str) -> None:
        """What the card got since `since`: the longest wait between two blocks, and blocks of silence on the master while both decks play."""
        raw = (twin.WORK / SIDE / "tmp/sound.trace").read_bytes()
        n = int.from_bytes(raw[:8], "little")
        size, ring = 40, 131072
        frames = int.from_bytes(raw[8:12], "little")
        rate = int.from_bytes(raw[12:16], "little") or 48000
        blocks = []
        for k in range(max(0, n - ring), n):
            at = size * (1 + k % ring)
            us = int.from_bytes(raw[at:at + 8], "little")
            if us >= since * 1e6:
                blocks.append((us, int.from_bytes(raw[at + 8:at + 12], "little")))
        if not self.say(len(blocks) > 200, f"{what}: sound was recorded", len(blocks)):
            return
        waits = [(b[0] - a[0]) / 1000 for a, b in zip(blocks, blocks[1:])]
        silent = sum(1 for _, p in blocks if p < 1 << 16)
        late = sum(1 for w in waits if w > 60)
        print(f"SOUND {what}: {len(blocks)} blocks of {frames} at {rate} Hz over {(blocks[-1][0] - blocks[0][0]) / 1e6:.0f} s, longest wait {max(waits):.0f} ms, waits over 60 ms {late}, silent blocks {silent}", flush=True)

    def engine_kb(self) -> int:
        with suppress(OSError, IndexError, ValueError):
            return int(Path(f"/proc/{self.engine()[0]}/status").read_text().split("VmRSS:")[1].split()[0])
        return 0

    def service_again(self) -> None:
        """EngineX's service ends and starts, and nothing of a Mod has lived through it (as after switching the unit off)."""
        space = os.readlink(f"/proc/{twin.init_pid_of(SIDE)}/ns/mnt")
        mine = []
        for p in os.listdir("/proc"):
            with suppress(OSError):
                if p.isdigit() and os.readlink(f"/proc/{p}/ns/mnt") == space:
                    cmd = Path(f"/proc/{p}/cmdline").read_bytes().replace(b"\0", b" ")
                    if b"track-tags" in cmd or b"stream-sync" in cmd:
                        mine.append(int(p))
        for pid in mine:
            with suppress(ProcessLookupError):
                os.kill(pid, signal.SIGKILL)
        time.sleep(1.0)
        log = (twin.WORK / SIDE / "logs/stream-sync.log").open("a")
        p = subprocess.Popen(twin.ns_chroot_cmd(SIDE, "exec /tmp/stream-sync --deemixd='' --disable-guard --listen :8080"), stdout=log, stderr=subprocess.STDOUT)
        (twin.WORK / SIDE / "sync.pid").write_text(str(p.pid))
        wait_for(lambda: '"mods"' in self.console("GET", "/v1/enginex/mods"), timeout=20, interval=0.5, label="the service")
        time.sleep(2.0)

    def guard(self, what: str) -> str:
        return subprocess.run(twin.ns_chroot_cmd(SIDE, f"{what} 2>&1"), capture_output=True, text=True).stdout

    # --- the whole trial --------------------------------------------------------------------------------------------

    def restart(self) -> float:
        self.seen.update(self.complaints())  # the log begins anew with each start
        return super().restart()

    def part(self, name: str, fn, *a) -> None:
        wanted = [w.strip().replace("_", " ") for w in self.args.parts.split(",") if w.strip()]
        if wanted and name not in wanted:
            return
        print(f"--- {name} ({time.strftime('%H:%M:%SZ', time.gmtime())})", flush=True)
        try:
            fn(*a)
        except Exception as e:  # the next part is still worth knowing
            self.say(False, f"{name}: the step came to its end", f"{type(e).__name__}: {str(e)[:400]}")
            with suppress(Exception):
                self.picture(f"failed-{name.split()[0]}")
            with suppress(Exception):
                self.close_dialogs()

    def part_without(self) -> None:
        self.plug()
        self.browse()
        self.picture("without-list")
        self.stock_clock = self.clock()
        for i, deck in enumerate(self.decks):
            self.load(i, deck)
            self.play(deck)
        self.browse()
        time.sleep(3)
        t0 = time.time()
        for _ in range(2):
            self.console_cc()
            self.browse()
        time.sleep(8)
        self.sound(t0, "two decks, without the Mod")
        for deck in self.decks:
            self.play(deck, False)
        self.plain = self.complaints()

    def part_install(self, package: Path) -> None:
        self.install(package)
        self.switch(MOD, True)
        have = self.mod_state()
        self.say(have.get("enabled") and not have.get("carried") and not have.get("hiddenBy") and not have.get("quarantined"), "switched on, its page as its author wrote it", have)
        self.say(True, f"Engine comes up with the Mod ({self.restart():.0f} s)")
        self.plug()
        self.browse()
        h, ports = self.helper(), self.listening()
        print("      helper:", [(x["cmd"].split("/")[-1], x["kB"]) for x in h], ports, flush=True)
        self.say(len(ports) == 1 and " 127.0.0.1:" in ports[0], "the helper listens on the unit itself only", ports)

    def part_setup(self) -> None:
        self.load(0, self.decks[0])
        if not self.open_window():
            return
        t = time.monotonic()
        with suppress(AssertionError):
            wait_for(lambda: self.there("ccAskGo"), timeout=30, interval=0.2, label="the welcome page")
        print(f"TIME the welcome page is there {time.monotonic() - t + 1.2:.1f} s after the window", flush=True)
        time.sleep(0.5)
        self.picture("welcome")
        self.fits("the welcome page")
        state = ('const c = find(top, o => o.objectName === "TimeIndicator"), l = c && c.ccL; return JSON.stringify(l ? {tab: l.ccPopTab, ed: !!l.ccEd, ask: !!l.ccAsk, msg: l.ccEdMsg, '
                 'bars: (function n(o) { let k = o.objectName === "TimeIndicator" ? 1 : 0; for (const x of o.children || []) k += n(x); return k })(top)} : null)')
        if not self.say(self.there("ccAskGo"), "the first opening shows the welcome page", self.js(state)):
            self.shut_window("no welcome page")
            if not self.open_window("opened once more"):
                return
            time.sleep(4)
            self.picture("welcome-second")
            if not self.say(self.there("ccAskGo"), "the second opening shows the welcome page", self.js(state)):
                return
        self.step("ccAskGo", "Use symbols", "tags-first")
        self.step("ccEdAdd", "Add tag", "tag-new")
        self.step("ccEdWord", "the field for a tag", "tag-keyboard", say=False, under="ccColoursPop")
        with suppress(AssertionError):
            wait_for(lambda: self.js("return JSON.stringify(Qt.inputMethod.visible)"), timeout=8, label="the keyboard")
        self.say(self.js("return JSON.stringify(Qt.inputMethod.visible)"), "Engine's keyboard comes up to type a tag")
        self.picture("tag-keyboard-up")
        self.js('const f = find(top, o => o.objectName === "EmbeddedTextInput" && o.visible) || find(top, o => o.objectName === "ccTypeField"); if (f) f.text = "warmup"; return JSON.stringify(1)')
        self.say(self.tap_text("Done") or self.tap("ccTypeOk"), "Done can be touched")
        time.sleep(1.5)
        self.step("ccEdDone", "the tag is taken", "tags-two")
        got = self.api("GET", "/deck/edit")
        words = [r["words"][0] for r in got.get("rules") or []]
        self.say(words == ["peak", "warmup"], "the two tags are saved", words)

    def part_pages(self, label: str) -> None:
        if not self.open_window():
            return
        self.tour_window(label, True)
        self.shut_window(label)

    def part_tag(self) -> None:
        self.browse()
        self.coloured("the list", {t: ("#peak" in c.lower() or "#warmup" in c) for t, c, _ in SONGS})
        self.picture("list-coloured")
        before, texts = self.table(), self.comments()
        for i, deck in enumerate(self.decks):
            self.load(i, deck)
            self.play(deck)
        time.sleep(2)
        t0 = time.time()
        self.tag_in_track_info("T02 Bright Harbour", ["warmup"], "tag")
        self.browse()
        time.sleep(3)
        self.coloured("after tagging", {"T02 Bright Harbour": True, "T01 Aurora Lane": False, "T03 Copper Sky": True})
        self.picture("list-tagged")
        self.say(any(m[0] == "ccPendingDot" for m in self.marks().get("T02 Bright Harbour", [])), "the song that waits has its amber dot", self.marks().get("T02 Bright Harbour"))
        self.bar_tidy("one song waiting")
        written = self.changed(before, self.table())
        print(f"      rows written while the stick is in use (by the unit itself): {written}", flush=True)
        self.say(not [t for t, c in written.items() if {"comment", "genre", "label"} & set(c)], "while the stick is in use no comment, genre or label is written into its library", written)
        self.say("#warmup, great intro" in self.stick_file("Engine Library/Database2/enginex-pending.json"), "the comment waits on the stick", self.stick_file("Engine Library/Database2/enginex-pending.json")[:300])
        self.sound(t0, "two decks, tagging a song")
        self.unload()
        self.reinsert()
        written, now = self.changed(before, self.table()), self.comments()
        differ = {t: (texts[t], now[t]) for t in texts if texts[t] != now[t]}
        print(f"      rows written by then: {written}", flush=True)
        self.say(differ == {"T02 Bright Harbour": ("great intro", "#warmup, great intro")} and not [t for t, c in written.items() if t != "T02 Bright Harbour" and {"comment", "genre", "label"} & set(c)],
                 "after the next insertion exactly one song's comment has changed, and it is there", [differ, written])
        self.browse()
        time.sleep(3)
        self.coloured("after the insertion", {"T02 Bright Harbour": True, "T01 Aurora Lane": False})

    def part_pair(self) -> None:
        self.plug()
        self.browse()
        self.pair("T01 Aurora Lane", "T03 Copper Sky")
        self.browse()
        self.load(0, self.decks[0])
        self.play(self.decks[0])
        self.browse()
        with suppress(AssertionError):
            wait_for(lambda: any(m[0] == "ccPairMark" for m in self.marks().get("T03 Copper Sky", [])), timeout=20, interval=1.0, label="the mark")
        self.say(any(m[0] == "ccPairMark" for m in self.marks().get("T03 Copper Sky", [])), "while song 1 plays, song 2 has its white mark in the list", self.marks().get("T03 Copper Sky"))
        self.titles("with the white mark")
        self.picture("pair-mark")
        time.sleep(10)  # a row whose text is still on its way has it by now
        self.titles("ten seconds later")
        self.picture("pair-mark-10s")
        self.unload()
        self.reinsert()
        now = self.comments()
        print(f"      comments of the pair after the insertion: {now['T01 Aurora Lane']!r} | {now['T03 Copper Sky']!r}", flush=True)
        self.say("Copper Sky" in now["T01 Aurora Lane"] and "Aurora" in now["T03 Copper Sky"] and now["T03 Copper Sky"].startswith("#peak"), "both comments say the pair, the tag stays first", now)

    def part_scale(self) -> None:
        for scale in (90, 110):
            twin.ev(SIDE, f"root.scCall('uiScale={scale}'); 'scale'")
            time.sleep(3.0)
            if self.open_window(f"UI Scale {scale} %"):
                for tab, name in (("View", "show"), ("Edit", "tags"), ("Look", "look")):
                    self.step(f"ccPopTab{tab}", f"UI Scale {scale} %: page {name}", f"scale{scale}-{name}")
                self.fits(f"UI Scale {scale} %")
                self.shut_window(f"UI Scale {scale} %")
            self.browse()
            self.coloured(f"UI Scale {scale} %", {"T03 Copper Sky": True, "T07 Grey Tide": False})
            self.picture(f"scale{scale}-list")
            if self.chips_open("T03 Copper Sky"):
                self.picture(f"scale{scale}-trackinfo")
                self.tap("ccColourButton")
                time.sleep(1.2)
                self.tidy(f"UI Scale {scale} %: the tags of Track Info", "ccChipsGrid")
                self.picture(f"scale{scale}-tags-grid")
                self.close_dialogs()
                self.close_dialogs()
        twin.ev(SIDE, "root.scCall('uiScale=100'); 'scale'")
        time.sleep(2.0)

    def broken_mod(self, name: str) -> Path:
        """A Mod that changes the clock's page as the others do, and whose start and stop step fail."""
        folder, out = twin.WORK / "broken" / name, twin.WORK / f"broken/{name}-1.0.0.tar.gz"
        folder.mkdir(parents=True, exist_ok=True)
        page = (twin.QRC_DIR / "Skins/Embedded/Views/StatusBar/Indicators/TimeIndicator.qml").read_text()
        head = '    objectName: "TimeIndicator"\n'
        assert page.count(head) == 1
        (folder / "TimeIndicator.qml").write_text(page.replace(head, head + "    Component.onCompleted: nobodyHasThis.start()\n    Component.onDestruction: nobodyHasThis.stop()\n"))
        (folder / "mod.json").write_text(json.dumps({
            "id": name, "name": name, "version": "1.0.0", "author": "bench", "category": "ui", "description": "bench only", "license": "MIT", "minEngineVersion": "5.4.0",
            "qmlFiles": {"TimeIndicator.qml": "Skins/Embedded/Views/StatusBar/Indicators/TimeIndicator.qml"}}))
        with tarfile.open(out, "w:gz") as t:
            for f in ("mod.json", "TimeIndicator.qml"):
                t.add(folder / f, arcname=f)
        return out

    def part_beside_broken(self) -> None:
        """The same Mods with two more, first and last in the order, whose start step fails: all the others start all the same."""
        self.part_beside([self.broken_mod("aa-bench-broken"), self.broken_mod("zz-bench-broken")])

    def part_beside(self, broken: list[Path] | None = None) -> None:
        packages = twin.REPO / "docs/mods/packages"
        others = [packages / (n + ".tar.gz") for n in ["cpu-ram-monitor-1.0.0", "open-decks-1.1.0"] + (["automix-go-3.3.6"] if twin.BOARD == "JP11" else [])] + (broken or [])
        ids = []
        for path in others:
            with tarfile.open(path) as t:
                ids.append(json.load(t.extractfile(next(m for m in t.getmembers() if m.name.removeprefix("./") == "mod.json")))["id"])
            got = json.loads(self.console("POST", "/v1/enginex/mods/upload", "-H", "Content-Type: application/gzip", "--data-binary", f"@{path}") or "{}")
            self.say("id" in got or "already installed" in str(got.get("error")), f"{path.name.removesuffix('.tar.gz')} is installed", got)
            self.switch(ids[-1], True)
        have = {m["id"]: m for m in json.loads(self.console("GET", "/v1/enginex/mods"))["mods"]}
        self.say(not [i for i in [MOD, *ids] if have[i].get("hiddenBy") or have[i].get("quarantined") or (have[i].get("carried") or {}).get("left")], "no Mod loses anything of its screens to another",
                 {i: have[i] for i in [MOD, *ids]})
        self.restart()
        self.plug()
        self.browse()
        time.sleep(6)
        self.coloured("beside the other Mods", {"T03 Copper Sky": True, "T07 Grey Tide": False})
        said = json.dumps(self.clock())
        self.say("CpuRamLoad" in said and "OpenDecks" in said, "the bar has the load and Open Decks' part beside the clock", said)
        self.say(bool(self.js('return JSON.stringify(!!find(top, o => o.objectName === "OpenDecks_Store", true))')), "Open Decks Manager has started", "")
        if twin.BOARD == "JP11":
            state = self.js('const c = find(top, o => typeof o.saveState === "string" && o.loadSettings !== undefined); return JSON.stringify(c ? c.saveState : null)')
            self.say(str(state).startswith("settings"), f"Automix DJ has loaded its settings: {state!r}", state)
        if broken:
            log = (twin.WORK / SIDE / "logs/engine.log").read_text(errors="replace")
            self.say(log.count("EngineX Mods: a start step failed") >= len(broken), "the log names the start steps that failed", log.count("a start step failed"))
        self.bar_tidy("with all of them on")
        self.picture("beside-list" + ("-broken" if broken else ""))
        self.view("2deck")
        self.bar_tidy("with all of them on, decks")
        self.picture("beside-deck")
        if self.open_window("beside the other Mods"):
            self.picture("beside-window")
            self.shut_window("beside the other Mods")
        self.picture("beside-cc")
        for i in ids:
            self.switch(i, False)
        self.restart()
        self.plug()

    def view(self, name: str) -> None:
        twin.switch_view_one(SIDE, name)
        time.sleep(1.5)

    def part_travel(self) -> None:
        """Another unit: nothing of the Mod's settings is on it, the stick brings its own."""
        self.browse()
        self.stick_settings()
        self.switch(MOD, False)
        self.in_ns("rm", "-rf", str(twin.WORK / SIDE / "data/enginex/mods-state/track-tags"))
        self.switch(MOD, True)
        self.restart()
        self.plug()
        self.browse()
        time.sleep(5)
        self.coloured("a unit without settings, the stick's own", {"T03 Copper Sky": True, "T02 Bright Harbour": True, "T07 Grey Tide": False})
        self.picture("travel-list")

    def part_safe(self) -> None:
        self.say(True, "guard: " + self.guard("/etc/enginex/engine-ui-guard fallback ui-ready-timeout").strip()[-200:])
        self.guard("/etc/enginex/engine-ui-guard fallback ui-ready-timeout")
        marks = self.guard("ls /data/enginex/ui")
        self.say("safe-mode" in marks and "mods-quarantined" in marks, "the guard is in safe mode", marks)
        self.service_again()
        self.say(not self.helper(), "in safe mode the helper is not started", self.helper())
        laid = self.guard("if [ -d /data/enginex/ui/mods-overlay ]; then echo there; fi").strip()
        self.say(not laid, "in safe mode no page of a Mod is laid over Engine's", laid)
        # On a unit safe mode starts the official Engine without the hook; the bench cannot talk to that one.
        self.guard("rm -f /data/enginex/ui/safe-mode /data/enginex/ui/boot-failures /data/enginex/ui/boot-window /data/enginex/ui/boot-stage /data/enginex/ui/last-crash /data/enginex/ui/boot-token /data/enginex/ui/boot-ready")
        self.say('"ok":true' in self.console("POST", "/v1/enginex/mods", "-H", "Content-Type: application/json", "-d", '{"action":"quarantine_reset"}').replace(" ", ""), "the console brings the Mods back")
        self.restart()
        self.plug()
        self.browse()
        time.sleep(4)
        self.say(len(self.helper()) == 2 and self.mod_state().get("enabled"), "after safe mode the Mod is on again", self.helper())

    def part_damaged(self) -> None:
        target = f"{twin.WORK / SIDE / 'root/media' / VOLUME}/Track Tags/colours.json"
        good = self.stick_file("Track Tags/colours.json")
        self.in_ns("sh", "-c", f"head -c 120 '{target}' > /tmp/tt-cut && cat /tmp/tt-cut > '{target}'; rm -f /tmp/tt-cut")
        self.restart()
        self.plug()
        self.browse()
        time.sleep(5)
        self.picture("damaged-list")
        print(f"      damaged colours.json on the stick: rows with a colour {sorted(t for t, m in self.marks().items() if m)}", flush=True)
        if self.open_window("damaged settings file"):
            self.step("ccPopTabEdit", "damaged settings file: Tags", "damaged-tags")
            self.shut_window("damaged settings file")
        self.in_ns("sh", "-c", f"cat > '{target}' <<'END'\n{good}\nEND")

    def part_off(self) -> None:
        self.switch(MOD, False)
        self.restart()
        self.plug()
        self.browse()
        time.sleep(3)
        self.say(not self.helper() and not self.listening(), "off: nothing of the Mod runs or listens", [self.helper(), self.listening()])
        self.say(self.clock() == self.stock_clock, "off: the clock is the official one again", [self.clock(), self.stock_clock])
        self.say(not any(self.marks().values()), "off: no colour in the list", self.marks())
        self.picture("off-list")
        self.switch(MOD, True)
        got = self.console("POST", "/v1/enginex/mods", "-H", "Content-Type: application/json", "-d", json.dumps({"id": MOD, "action": "uninstall"}))
        self.say('"ok":true' in got.replace(" ", ""), "removed through the console", got)
        time.sleep(1)
        self.say(not self.helper() and not self.listening(), "removed: nothing of the Mod runs or listens", [self.helper(), self.listening()])
        left = self.guard("find /data -path '*track-tags*'; find /data/enginex/ui -path '*track-tags*'").split()
        print(f"      left on the unit: {left}", flush=True)
        self.restart()
        self.plug()
        self.browse()
        self.say(self.clock() == self.stock_clock, "removed: the clock is the official one", self.clock())

    def complaints_new(self) -> None:
        # A Mixstream Pro's log lines run into each other, so a note can end in another line's time of day.
        bare = lambda k: re.sub(r"\s*\[20\d\d-\d\d-\d\dT.*", "", k)
        plain = {bare(k) for k in self.plain}
        new: dict[str, int] = {}
        for k, n in {**self.seen, **self.complaints()}.items():
            if bare(k) not in plain:
                new[bare(k)] = new.get(bare(k), 0) + n
        for k, n in sorted(new.items()):
            print(f"      new in Engine's log ({n}x): {k}", flush=True)
        self.say(not [k for k in new if check_mod_screens.BROKEN.search(k)], "every page can be loaded", [k for k in new if check_mod_screens.BROKEN.search(k)])

    def run(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        self.sizes, self.songs, self.plain, self.stock_clock, self.seen = {}, [], {}, [], {}
        self.up()
        self.songs = self.songs_of_card()
        package = self.args.package[0]
        if self.args.parts:
            self.part("blank rows", self.part_rows)
        self.part("without the Mod", self.part_without)
        self.part("install and switch on", self.part_install, package)
        self.part("first steps", self.part_setup)
        if self.args.parts:
            self.part("where the clock is", self.part_clock)
        self.part("pages", self.part_pages, "page")
        self.part("tag a song", self.part_tag)
        self.part("search", self.fresh_search)
        self.part("pair", self.part_pair)
        self.part("UI Scale", self.part_scale)
        self.part("beside other Mods", self.part_beside)
        self.part("beside broken Mods", self.part_beside_broken)
        self.part("the stick's settings travel", self.part_travel)
        self.part("page errors so far", self.complaints_new)
        self.part("damaged settings file", self.part_damaged)
        self.part("safe mode", self.part_safe)
        self.part("off and removed", self.part_off)
        print(f"      Engine {self.engine_kb()} kB at the end", flush=True)
        print("RESULT", f"FAILED ({self.failed} lines)" if self.failed else "all passed", flush=True)
        return 1 if self.failed else 0

    # --- a large library, and a long random run ----------------------------------------------------------------------

    SCROLL = """(() => { const top = root.parent || root; let list = null; const st = [top]; let n = 0;
     while (st.length && n++ < 90000) { const o = st.pop(); if (o.objectName === "Browser_TrackList" && o.visible) { list = o; break } for (const c of o.children || []) st.push(c) }
     const q = [list]; let view = null; while (q.length) { const o = q.shift(); if (!o) continue; if (o.contentY !== undefined && o.originY !== undefined && o.flickableDirection !== undefined && o.contentHeight > o.height * 3) { view = o; break } for (const c of o.children || []) q.push(c) }
     if (!view) return JSON.stringify(null);
     const t = Qt.createQmlObject("import QtQml; Timer { interval: 16; repeat: true }", root), gaps = []; let prev = Date.now(), step = 41; view.contentY = view.originY;
     t.triggered.connect(() => { const now = Date.now(); gaps.push(now - prev); prev = now; if (view.contentY + step > view.originY + view.contentHeight - view.height || view.contentY + step < view.originY) step = -step; view.contentY += step });
     if (!root.rtBench) root.rtBench = {look: null, notice: null}; root.rtBench.scroll = {timer: t, gaps: gaps, view: view}; t.start(); return JSON.stringify(Math.round(view.contentHeight)) })()"""
    TOOK = """(() => { const r = root.rtBench.scroll; r.timer.stop(); const g = r.gaps.slice().sort((a, b) => a - b), at = q => g[Math.min(g.length - 1, Math.floor(q * g.length))];
     const out = {steps: g.length, median: at(0.5), p95: at(0.95), p99: at(0.99), max: at(1)}; r.view.contentY = r.view.originY; r.timer.destroy(); return JSON.stringify(out) })()"""

    def cpu_s(self) -> float:
        f = Path(f"/proc/{self.engine()[0]}/stat").read_text().rpartition(")")[2].split()
        return (int(f[11]) + int(f[12])) / os.sysconf("SC_CLK_TCK")

    def timed(self, label: str) -> None:
        """Start of Engine, the stick's insertion, and twelve seconds of scrolling."""
        starts, inserts = [], []
        for _ in range(2):
            starts.append(round(self.restart(), 1))
            t = time.monotonic()
            self.plug()
            inserts.append(round(time.monotonic() - t, 1))
        self.browse()
        time.sleep(8)
        for turn in (1, 2):
            high = twin.evj(SIDE, self.SCROLL)
            if not self.say(bool(high), f"{label}: the list can be scrolled", high):
                return
            before = self.cpu_s()
            time.sleep(12)
            got = twin.evj(SIDE, self.TOOK)
            print(f"TIME {label}: scroll {turn}: {json.dumps(got)} ms between steps, Engine {self.cpu_s() - before:.1f} s of processor in 12 s, list {high} px high", flush=True)
        print(f"TIME {label}: Engine's start {starts} s, the stick's insertion until the list is there {inserts} s, Engine {self.engine_kb()} kB", flush=True)
        # The list was just sent back to its top: what it shows at once, and what it shows a little later.
        for after in (0, 2, 10):
            time.sleep(after)
            self.picture(f"big-{label.split()[0]}-{after}s")

    def run_big(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        self.sizes, self.songs, self.seen = {}, [], {}
        self.up()
        self.songs = [("x", "x")] * (int(os.environ.get("TAGS_EXTRA_SONGS", "0")) + len(SONGS))  # plug() waits for this many rows
        self.plug()
        self.timed("without the Mod")
        self.install(self.args.package[0])
        self.switch(MOD, True)
        self.restart()
        self.plug()
        self.browse()
        time.sleep(3)
        self.api("POST", "/deck/edit", {"op": "start", "sys": ""})
        got = self.api("GET", "/deck/edit")
        self.api("POST", "/deck/edit", {"op": "rules", "set": 0, "rules": got["rules"] + [{"words": [w], "color": c} for w, c in (("warmup", "#32d6e8"), ("closing", "#af52de"), ("vocal", "#34c759"))]})
        time.sleep(3)
        self.say(any(self.marks().values()) or any(r["marks"] for r in self.rows()), "with the Mod the rows of the big list are coloured", self.rows()[:3])
        self.timed("with the Mod")
        print("      helper:", [(x["cmd"].split("/")[-1], x["kB"]) for x in self.helper()], flush=True)
        print("RESULT", f"FAILED ({self.failed} lines)" if self.failed else "all passed", flush=True)
        return 1 if self.failed else 0

    PAGES = """        page("tracktags", function () { const t = scan(probe.Window.window.contentItem, function (o) { return typeof o.ccTileTap === "function" }); if (t) t.ccTileTap() })
        for (const tab of ["View", "Pairs", "Edit", "Groups", "Look", "More"]) { const n = tab; page("tracktags." + n, function () { const t = scan(probe.Window.window.contentItem, function (o) { return typeof o.ccTileTap === "function" }); if (t) { if (!t.ccPop) t.ccTileTap(); const k = { View: 0, Pairs: 7, Edit: 1, Groups: 2, Look: 3, More: 4 }[n]; t.ccPopTabSet(k) } }) }
"""

    def probe(self, seed: int, seconds: int) -> None:
        """ui-monkey-probe.qml in the pack, in its random part only, with the Mod's window among its pages."""
        text = (twin.REPO / "tools/az01-packer/ui-monkey-probe.qml").read_text()
        values = {"BOARD": twin.BOARD, "UI": "enginex", "MODE": "monkey", "SEED": str(seed), "SECONDS": str(seconds), "BURST": "25", "PAGES": "", "SHOTS": "0", "LOADS": "0"}
        for key, value in values.items():
            text = text.replace(f"@{key}@", value)
        text = text.replace("readonly property bool skipTour: false", "readonly property bool skipTour: true")
        anchor = '        page("main", function () {})\n'
        assert anchor in text
        text = text.replace(anchor, anchor + self.PAGES)
        first = 'add("start", 500, function () {}, splashUnlocked)'
        assert first in text
        text = text.replace(first, 'add("start", 45000, function () {}, splashUnlocked)')
        pack = twin.WORK / SIDE / "data/enginex/ui/packs/en"
        (pack / "Skins/Common/Items").mkdir(parents=True, exist_ok=True)
        (pack / "Skins/Common/Items/QmlWarnings.qml").write_text(text)
        (pack / ".pack.bin").unlink(missing_ok=True)

    def run_random(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        self.sizes, self.songs, self.seen = {}, [], {}
        plain_command = twin.engine_command
        # A random touch can reach every button: Engine must not be able to set the host's clock or restart it.
        twin.engine_command = lambda *a, **k: plain_command(*a, **k).replace("exec /usr/bin/env ", "exec /usr/bin/setpriv --bounding-set=-sys_time,-sys_boot,-sys_module,-sys_rawio,-syslog,-wake_alarm /usr/bin/env ")
        self.up()
        self.songs = self.songs_of_card()
        for tool in ("/usr/bin/timedatectl", "/usr/Engine/Scripts/factory-reset.sh"):
            self.in_ns("sh", "-c", f"r='{twin.WORK / SIDE / 'root'}'; [ -e \"$r{tool}\" ] && mount --bind \"$r/run/gate/record\" \"$r{tool}\" || true")
        for n in range(1, 5):
            shutil.copy2(twin.WORK / "music/track-a.wav", twin.WORK / SIDE / f"data/music/uimk-{n}.wav")
        self.install(self.args.package[0])
        self.switch(MOD, True)
        self.restart()
        self.plug()
        self.browse()
        self.api("POST", "/deck/edit", {"op": "start", "sys": ""})
        self.plug()
        seconds, seed = self.args.random, 1
        self.probe(seed, seconds)
        self.restart()
        try:
            self.plug()
            for i, deck in enumerate(self.decks):
                self.load(i, deck)
                self.play(deck)
        except (AssertionError, RuntimeError, TimeoutError) as e:
            print(f"      the decks were not all started: {e}", flush=True)
        time.sleep(30)  # the probe's first steps
        t0, ends, restarts, rows = time.time(), time.time() + seconds, 0, []
        while time.time() < ends:
            time.sleep(20)
            log = (twin.WORK / SIDE / "logs/engine.log").read_text(errors="replace")
            alive = bool(self.engine())
            helper = [x for x in self.helper() if x["cmd"].endswith("serve")]
            rows.append((int(time.time() - t0), self.engine_kb(), helper[0]["kB"] if helper else 0))
            print(f"MEM {rows[-1][0]:4d} s: Engine {rows[-1][1]} kB, helper {rows[-1][2]} kB, {log.count('UIMK ACT|')} actions", flush=True)
            if not alive:
                restarts += 1
                print(f"      Engine ended: {log.splitlines()[-6:]}", flush=True)
                if restarts > 4:
                    break
                self.restart()
        log = (twin.WORK / SIDE / "logs/engine.log").read_text(errors="replace")
        self.seen.update(self.complaints())
        for k, n in sorted(self.seen.items()):
            print(f"      Engine's log ({n}x): {k}", flush=True)
        for line in [x for x in log.splitlines() if "UIMK " in x and any(w in x for w in ("|STUCK", "|DEAD", "|FAIL", "UIMK STUCK", "UIMK DEAD", "UIMK FAIL", "UIMK KNOB"))][:20]:
            print("     ", line[line.index("UIMK"):][:220], flush=True)
        self.sound(t0, "random run, two decks")
        self.say(not restarts, "Engine did not end by itself during the random run", restarts)
        self.say(not [k for k in self.seen if check_mod_screens.BROKEN.search(k)], "every page can be loaded", list(self.seen))
        self.say(bool(self.helper()), "the helper still runs", self.helper())
        print("RESULT", f"FAILED ({self.failed} lines)" if self.failed else "all passed", flush=True)
        return 1 if self.failed else 0

    def run_welcome(self) -> int:
        """How long the welcome page takes on a unit that was never set up, several times over."""
        self.build = twin.prepare_build_source(local=True)
        self.sizes, self.songs, self.seen = {}, [], {}
        self.up()
        self.songs = self.songs_of_card()
        self.plug()
        self.install(self.args.package[0])
        state = ('const c = find(top, o => o.objectName === "TimeIndicator"), l = c && c.ccL; return JSON.stringify(l ? [l.ccPopTab, !!l.ccPop, !!l.ccEd, !!l.ccAsk, l.ccPort, l.ccEdMsg] : null)')
        for turn in range(1, 5):
            self.switch(MOD, False)
            self.in_ns("rm", "-rf", str(twin.WORK / SIDE / "data/enginex/mods-state/track-tags"))
            self.switch(MOD, True)
            self.restart()
            self.plug()
            self.browse()
            if turn % 2:
                self.load(0, self.decks[0])
            self.console_cc()
            self.tap("ccTile")
            t, seen = time.monotonic(), []
            while time.monotonic() - t < 30:
                now = self.js(state)
                if not seen or seen[-1][1] != now:
                    seen.append([round(time.monotonic() - t, 1), now])
                if self.there("ccAskGo"):
                    break
                time.sleep(0.3)
            shown = self.there("ccAskGo")
            print(f"TIME welcome, turn {turn}{' with a song on a deck' if turn % 2 else ''}: {'shown' if shown else 'NOT shown'} after {time.monotonic() - t:.1f} s; [tab, window, settings, asks, port, message] {json.dumps(seen)}", flush=True)
            self.say(shown, f"turn {turn}: the welcome page comes", seen)
        print("RESULT", f"FAILED ({self.failed} lines)" if self.failed else "all passed", flush=True)
        return 1 if self.failed else 0

    def part_clock(self) -> None:
        """Where the clock is, which the whole Mod hangs on, and how long the colours take when the list is opened."""
        probe = ('let all = 0, seen = 0, lead = 0, stripes = 0; const go = (o, vis) => { vis = vis && o.visible !== false; if (o.objectName === "TimeIndicator") { all++; if (vis) seen++; if (o.ccIsLeader && o.ccIsLeader()) lead++ } '
                 'if (vis && String(o.objectName).indexOf("ccStripe") === 0) stripes++; for (const c of o.children || []) go(c, vis) }; go(top, true); return JSON.stringify({clocks: all, onScreen: seen, leading: lead, stripes: stripes})')
        self.load(0, self.decks[0])
        self.view("2deck")
        time.sleep(3)
        print("      decks on the screen:", self.js(probe), flush=True)
        self.browse()
        t = time.monotonic()
        for at in (1, 5, 15, 30, 60):
            time.sleep(max(0.0, at - (time.monotonic() - t)))
            print(f"      the list, {at} s after it was opened: {json.dumps(self.js(probe))}", flush=True)
        self.picture("clock-list")

    def part_rows(self) -> None:
        """The list after Track Info was open and closed, without the Mod and with it: are all rows painted?"""
        def once(tag: str) -> None:
            self.plug()
            self.browse()
            self.load(0, self.decks[0])
            self.browse()
            for title in ("T02 Bright Harbour", "T03 Copper Sky"):
                self.hold(title)
                self.close_dialogs()
                self.browse()
                time.sleep(3)
                said = self.js('const out = []; const go = o => { if (!o || o.visible === false || o.opacity === 0) return; if (typeof o.text === "string" && /^T[0-9][0-9]/.test(o.text) && o.paintedWidth > 0) out.push(o.text.slice(0, 3)); '
                               'for (const c of o.children || []) go(c) }; go(top); return JSON.stringify(out)')
                print(f"      {tag}, after Track Info of {title}: titles that are there and visible: {said}", flush=True)
                self.picture(f"rows-{tag}-{title[:3]}")
        once("without")
        self.install(self.args.package[0])
        self.switch(MOD, True)
        self.restart()
        once("with")

    ROWSTATE = """
     const rows = [];
     const go = o => { if (!o || o.visible === false) return;
       if (o.absolutePath !== undefined && o.modelData) {
         const texts = []; let marks = 0;
         const look = (x, vis, op) => { vis = vis && x.visible !== false; op *= x.opacity; if (typeof x.text === "string" && x.text !== "" && x.paintedWidth !== undefined) texts.push([x.text.slice(0, 12), vis && op > 0.1 && x.paintedWidth > 0 ? 1 : 0]);
           if (/^cc(Stripe|TintPiece)/.test(String(x.objectName))) marks++; for (const c of x.children || []) look(c, vis, op) };
         look(o, true, 1);
         rows.push({y: box(o)[1], title: String(o.modelData.title || "").slice(0, 14), shown: texts.filter(t => t[1]).length, texts: texts.length, marks: marks});
         return; }
       for (const c of o.children || []) go(c) };
     go(top);
     return JSON.stringify(rows.filter(r => r.y > 60 && r.y < 700).sort((a, b) => a.y - b.y));
    """

    def look_at_rows(self, label: str) -> None:
        start = time.monotonic()
        for at in (0.0, 3.0, 12.0):
            time.sleep(max(0.0, at - (time.monotonic() - start)))
            rows = self.js(self.ROWSTATE)
            blank = [r for r in rows if not r["shown"]]
            print(f"ROWS {label}, {at:.0f} s later: {len(rows)} on the screen, {len(blank)} with no text painted, marks {sum(r['marks'] for r in rows)}; first {json.dumps(rows[:2])}", flush=True)
            self.picture(f"rows-{label.replace(' ', '-')}-{at:.0f}s")

    def swipe(self, up: bool) -> None:
        y = (620, 160) if up else (160, 620)
        move = ('(() => {{ if (!root.rtBench) root.rtBench = {{look: null, notice: null}}; const f = root.rtBench.finger = root.rtBench.finger || Qt.createQmlObject("import QtTest; TestEvent {{}}", root, "tsFinger"); '
                'const s = f.touchEvent(root.transformed || root), at = y => [0, root.transformed || root, 900, y]; s.{what}(...at({y})); s.commit(); return JSON.stringify(true) }})()')
        twin.evj(SIDE, move.format(what="press", y=y[0]))
        for k in range(1, 7):
            twin.evj(SIDE, move.format(what="move", y=y[0] + (y[1] - y[0]) * k // 6))
        twin.evj(SIDE, move.format(what="release", y=y[1]))

    def run_blank(self) -> int:
        """Are all rows of a large list painted, without the Mod and with it?"""
        self.build = twin.prepare_build_source(local=True)
        self.sizes, self.songs, self.seen = {}, [], {}
        self.up()
        self.songs = [("x", "x")] * (int(os.environ.get("TAGS_EXTRA_SONGS", "0")) + len(SONGS))

        def round_(who: str) -> None:
            self.plug()
            self.browse()
            time.sleep(6)
            self.look_at_rows(f"{who} opened")
            for _ in range(3):
                self.swipe(True)
            time.sleep(1.5)
            self.look_at_rows(f"{who} swiped")
            high = twin.evj(SIDE, self.SCROLL)
            assert high, "the large library is not in the list: set TAGS_EXTRA_SONGS"
            time.sleep(8)
            print(f"      scrolled: {twin.evj(SIDE, self.TOOK)} list {high}", flush=True)
            self.look_at_rows(f"{who} jumped")
            self.swipe(True)
            time.sleep(1.5)
            self.look_at_rows(f"{who} swiped after")

        round_("without")
        self.install(self.args.package[0])
        self.switch(MOD, True)
        self.restart()
        self.plug()
        self.browse()
        time.sleep(3)
        self.api("POST", "/deck/edit", {"op": "start", "sys": ""})
        time.sleep(3)
        round_("with")
        for k, n in self.complaints().items():
            print(f"      new in Engine's log ({n}x): {k}", flush=True)
        print("RESULT done", flush=True)
        return 0

    def fresh_search(self) -> None:
        self.restart()
        self.plug()
        self.browse()
        time.sleep(4)
        self.search(3)


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("package", nargs="+", type=Path)
    ap.add_argument("--pictures", type=Path)
    ap.add_argument("--big", action="store_true", help="only the times with a large library (TAGS_EXTRA_SONGS)")
    ap.add_argument("--welcome", action="store_true", help="only the welcome page, timed")
    ap.add_argument("--parts", default="", help="only these parts of the trial, by name, comma-separated")
    ap.add_argument("--blank", action="store_true", help="only: are all rows of a large list painted")
    ap.add_argument("--random", type=int, default=0, help="only a random run of so many seconds")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run of this work directory built")
    args = ap.parse_args()
    args.package = [p.resolve() for p in args.package]
    if args.pictures:
        args.pictures.mkdir(parents=True, exist_ok=True)
    for name, value in {"together": False, "as_written": False, "card": "demo", "demo": "", "drive": [], "same_name": False, "pair": False, "stock": "", "mount_hook": "",
                        "states": "", "seconds": 150.0, "fs": "exfat", "engine_env": "", "attach": False, "up": False, "loads": 8}.items():
        setattr(args, name, value)
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    # The sound the card gets (alsa_null_fixture.c), and for a model that draws offscreen the screen it has.
    extra = "SBX_TRACE=/tmp/sound.trace"
    if twin.GEN2 and not twin.SCREEN64:
        tmp = twin.WORK / SIDE / "tmp"
        tmp.mkdir(parents=True, exist_ok=True)
        (tmp / "screen.json").write_text(json.dumps({"screens": [{"name": "panel", "x": 0, "y": 0, "width": 1280, "height": 800, "logicalDpi": 96, "logicalBaseDpi": 96, "dpr": 1}]}))
        extra += " QT_QPA_PLATFORM=offscreen:configfile=/tmp/screen.json"
    os.environ["SHADOW_TWIN_ENV"] = f"{extra} {os.environ.get('SHADOW_TWIN_ENV', '')}"
    b = TrackTags(args)
    try:
        return b.run_blank() if args.blank else b.run_big() if args.big else b.run_random() if args.random else b.run_welcome() if args.welcome else b.run()
    finally:
        twin.cmd_down(argparse.Namespace(clean=False, purge=False))


if __name__ == "__main__":
    sys.exit(main())
