#!/usr/bin/env python3
"""The stars of a rekordbox stick, in the real Engine (discussion 567).

rekordbox counts 0 to 5, Engine 0 to 100. A stick that a version until 5.4.0.5 r9 has taken over holds rekordbox's own numbers, and Engine shows
those as no star at all. A stick with songs of 0 to 5 stars goes through a DJ's weeks:

  old       as such a version left it (--old: the enginex-suite of one; without it the numbers are put into the rows): no star
  repaired  it goes in again, its export unchanged: the stars are there, no row has another time of its last edit, PIONEER/ is untouched
  given     a finger gives one song 4 stars and takes them from another, on the page of a held song: both stay at the next plug-in
  written   after that Eject both of the stick's libraries (export.pdb, exportLibrary.db) have the two numbers, and no other song another one
  exported  rekordbox has other numbers for one of the two and for a song nobody touched: rekordbox's are what the player shows
  fresh     a stick of rekordbox 7 (exportLibrary.db alone) that this version takes over first; a star given there goes back into it

    SHADOW_TWIN_WORK=/var/tmp/stars python3 tools/shadow-twin/check_rb_stars.py [--old PATH] [--pictures]

Every step looks at the rows and at the stars that Engine draws in the list, not at the number they are drawn from.
Exit code 1 when a song shows other stars than it should."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import sqlite3
import struct
import subprocess
import sys
import time
from contextlib import closing
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_track_screen as page  # noqa: E402  (first: it turns the drawing off, or on with --pictures)
import rb_stick  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import browse_rows, wait_for  # noqa: E402
from check_rb_no_reanalysis import SIDE, Bench  # noqa: E402

LIT = """ const lit = o => Array.from(o.children).filter(c => c.color !== undefined && c.color.a > 0.9).length;
"""
# How many of its five stars every row of the list has lit, by its place.
LIST = """(() => {""" + page.HELP + LIT + """
 const rows = {}, all = o => {
  if (!o || o.visible === false) return;
  if (o.objectName === "EmbeddedTracklistRowDelegate") { const s = find(o, x => x.objectName === "rating_tracklist"); if (s) rows[o.index] = lit(s); return }
  for (const c of Array.from(o.children || [])) all(c);
 };
 all(top);
 return JSON.stringify(rows);
})()"""
# The same on the page of a held song.
HELD = """(() => {""" + page.HELP + LIT + """
 const info = find(top, o => o.objectName === "Browser_TrackList_TrackInfo", true), star = info && info.visible && find(info, o => o.objectName === "TrackInfo_RatingStar");
 return JSON.stringify(star ? [String(info.trackData.song || ""), lit(star.parent)] : null);
})()"""
# A finger on that page: at a star, or left of them all, which is none.
STAR = 'find(top, o => o.objectName === "TrackInfo_RatingStar" && o.index === %d)'
NONE = """(() => {""" + page.HELP + """
 const star = find(top, o => o.objectName === "TrackInfo_RatingStar"), o = star && star.parent.parent, f = root.rtBench.finger, s = f.touchEvent(o);
 s.%s(0, o, 8, o.height / 2);
 s.commit();
 return JSON.stringify(true);
})()"""


def pdb_stars(raw: bytes) -> dict[str, int]:
    """The stars in an export.pdb by title, read here by the format's public description and not by EngineX's own reader."""
    size, tables = struct.unpack_from("<II", raw, 4)
    out: dict[str, int] = {}
    for t in range(tables):
        kind, _, page, last = struct.unpack_from("<IIII", raw, 28 + 16 * t)
        while kind == 0 and page:
            p = raw[page * size:(page + 1) * size]
            offsets = struct.unpack_from("<I", p, 24)[0] & 0x1FFF
            for i in range(offsets if not p[27] & 0x40 else 0):
                base = size - i // 16 * 36
                if struct.unpack_from("<H", p, base - 4)[0] >> i % 16 & 1:
                    row = 40 + struct.unpack_from("<H", p, base - 6 - 2 * (i % 16))[0]
                    at = row + struct.unpack_from("<H", p, row + 94 + 2 * 17)[0]  # the title
                    text = p[at + 1:at + (p[at] >> 1)].decode() if p[at] & 1 else p[at + 4:at + struct.unpack_from("<H", p, at + 1)[0]].decode("utf-16-le")
                    out[text] = p[row + 89]
            page = 0 if page == last else struct.unpack_from("<I", p, 12)[0]
    return out


class Stars(Bench):
    failed = 0

    def say(self, ok: bool, what: str, got: object = "") -> None:
        print(f"{'PASS' if ok else 'FAIL'} {what}{'' if got == '' else ' | ' + json.dumps(got, ensure_ascii=False)}", flush=True)
        self.failed += not ok

    def picture(self, name: str) -> None:
        if self.args.pictures:
            twin.grab_one(SIDE, f"stars-{name}")

    def bridge_is(self, suite: Path) -> None:
        """The rb-bridge that takes the next stick over: this version's or an earlier one's. It is bound over the player's own."""
        (twin.WORK / SIDE / "tmp/rb-bridge-hook").write_bytes(suite.read_bytes())

    def rows(self, volume: str) -> dict[str, list]:
        """rating and time of the last edit, by title."""
        return json.loads(self.on_library(volume, "with closing(sqlite3.connect(d + '/m.db')) as db:\n"
                                          " print(json.dumps({t: [r, e] for t, r, e in db.execute('SELECT title, rating, lastEditTime FROM Track ORDER BY id')}))"))

    def pioneer(self, volume: str) -> str:
        folder = twin.WORK / SIDE / "root/media" / volume / "PIONEER"
        return hashlib.sha256(self.in_ns("sh", "-c", f"cd '{folder}' && find . -type f -print0 | sort -z | xargs -0 sha256sum").stdout.encode()).hexdigest()[:16]

    def titles(self) -> list[str]:
        """What the list shows, from the top; "" for a row that is not filled yet. (The bench's answers come without spaces, so the titles have none.)"""
        return [next((v.partition(":")[2] for v in r["vals"] if v.partition(":")[2].startswith("Song")), "") for r in browse_rows(SIDE)["rows"]]

    def lit(self) -> dict[str, int]:
        shown, titles = twin.evj(SIDE, LIST) or {}, self.titles()
        return {titles[int(i)]: n for i, n in shown.items() if int(i) < len(titles)}

    def look(self, step: str, volume: str, want: dict[str, int], rows: dict[str, int] | None = None) -> dict[str, list]:
        """The rows, then Engine's list. rows: what the rows hold where that is not 20 for a star."""
        got = self.rows(volume)
        numbers = {t: r for t, (r, _) in got.items()}
        self.say(numbers == (rows or {t: 20 * n for t, n in want.items()}), f"{step}: the numbers in the rows", numbers)
        self.start([volume])
        self.select(volume, len(want))
        shown: dict = {}
        for _ in range(40):
            shown = self.lit()
            if shown == want:
                break
            time.sleep(0.25)
        self.say(shown == want, f"{step}: the stars in the list", shown if any(shown) else browse_rows(SIDE))
        self.picture(step)
        return got

    def finger(self, what: str, held: float = 0.12) -> None:
        for how in ("press", "release"):
            assert twin.evj(SIDE, NONE % how if what == "none" else page.FINGER % (what, how)), f"nothing to touch: {what}"
            time.sleep(held)

    def hold(self, title: str) -> list:
        at = self.titles().index(title)
        twin.ev(SIDE, f"root.rtTr('/Client/Librarian/{browse_rows(SIDE)['who']}/CurrentIndex').unnormalized = {at}; 'at'")
        for _ in range(4):  # a list that has just moved takes the first touch for a stop
            time.sleep(0.6)
            self.finger(page.ROW % at, 1.3)
            if got := twin.evj(SIDE, HELD):
                return got
        raise AssertionError(f"the page of {title} does not open")

    def give(self, title: str, now: int, stars: int) -> None:
        """A finger holds the song, and taps a star of its page (or beside them); back to the list."""
        got = self.hold(title)
        self.say(got == [title, now], f"given: the page of {title} shows {now}", got)
        self.picture(f"page-{title[-1]}")
        self.finger("none" if not stars else STAR % (stars - 1))
        time.sleep(0.5)
        got = twin.evj(SIDE, HELD)
        self.say(got == [title, stars], f"given: a finger makes them {stars}", got)
        twin.ev(SIDE, 'root.rtPress("/GUI/CloseDialogs"); "closed"')
        wait_for(lambda: twin.evj(SIDE, HELD) is None, timeout=8, interval=0.2, label="the page is closed")
        time.sleep(0.5)

    def out(self, volume: str) -> None:
        self.stop()
        self.eject_drive(volume)

    @staticmethod
    def on_stick(image: Path, do):
        """do(PIONEER's folder) with the stick's image mounted on the host."""
        mnt = twin.WORK / "export"
        mnt.mkdir(exist_ok=True)
        subprocess.run(["mount", "-o", "loop", str(image), str(mnt)], check=True)
        try:
            return do(mnt / "PIONEER/rekordbox")
        finally:
            subprocess.run(["umount", str(mnt)], check=True)

    def written(self, step: str, image: Path, want: dict[str, int], libraries=("export.pdb", "exportLibrary.db")) -> None:
        def read(folder: Path) -> dict[str, dict[str, int]]:
            got = {}
            if "export.pdb" in libraries:
                got["export.pdb"] = pdb_stars((folder / "export.pdb").read_bytes())
            if "exportLibrary.db" in libraries:
                with closing(sqlite3.connect(f"file:{folder}/exportLibrary.db?mode=ro", uri=True)) as db:
                    got["exportLibrary.db"] = dict(db.execute("SELECT title, rating FROM content"))
            return got
        for name, got in self.on_stick(image, read).items():
            self.say(got == want, f"{step}: the stars in {name} on the stick", got)

    def run(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        fresh = not self.args.reuse
        twin.ensure_base_artifacts(*self.build, build_suite=fresh, build_packs=fresh, build_hook=fresh)
        twin.setup_network()
        twin.write_instance_configs(SIDE, "auto", *self.build)
        twin.start_namespace_holder(SIDE, self.build[0])
        new, volume = twin.WORK / "bin/enginex-suite", "RBSTARS"
        specs = [rb_stick.Spec(f"stars-{n}", "mp3", bpm=120 + n, seconds=12, rating=n, title=f"Song{n}") for n in range(6)]
        stars = {s.title: s.rating for s in specs}

        def second_library(content: Path) -> None:
            rb_stick.one_library(content / "PIONEER/rekordbox/exportLibrary.db", specs)

        image = self.make_stick(volume, specs, mb=128, alter=second_library)
        self.insert(volume, image, "writable")
        if self.args.old:
            self.eject_drive(volume)
            image = self.make_stick(volume, specs, mb=128, alter=second_library)
            self.bridge_is(self.args.old)
            self.insert(volume, image, "writable")
        else:
            self.on_library(volume, "with closing(sqlite3.connect(d + '/m.db')) as db, db: db.execute('UPDATE Track SET rating = rating / 20')")
        pioneer = self.pioneer(volume)
        before = self.look("old", volume, dict.fromkeys(stars, 0), rows=stars)
        self.out(volume)

        self.bridge_is(new)
        self.insert(volume, image, "writable")
        after = self.look("repaired", volume, stars)
        self.say([e for _, e in after.values()] == [e for _, e in before.values()], "repaired: no row has another time of its last edit")
        self.say(self.pioneer(volume) == pioneer, "repaired: PIONEER/ is as rekordbox wrote it")
        twin.ev(SIDE, 'Planck.librarianController.collectionController.sortColumn("rating", Qt.DescendingOrder, false); "sorted"')
        time.sleep(1)
        self.say(self.titles() == [f"Song{n}" for n in (5, 4, 3, 2, 1, 0)], "sorted by stars: five first", self.titles())
        self.picture("sorted")

        self.give("Song1", 1, 4)
        self.give("Song5", 5, 0)
        want = {**stars, "Song1": 4, "Song5": 0}
        self.out(volume)
        self.written("written", image, want)
        self.insert(volume, image, "writable")
        self.look("given", volume, want)
        self.out(volume)

        for s in specs:
            s.rating = {"Song1": 2, "Song3": 5}.get(s.title, s.rating)

        def export_again(folder: Path) -> None:
            (folder / "export.pdb").write_bytes(rb_stick.device_library(specs))
            (folder / "exportLibrary.db").unlink()
            rb_stick.one_library(folder / "exportLibrary.db", specs)

        self.on_stick(image, export_again)
        self.insert(volume, image, "writable")
        # Song1's 4 had gone back to the stick: rekordbox's 2 is newer. Song5 has rekordbox's 5 again the same way.
        want = {**stars, "Song1": 2, "Song3": 5}
        self.look("exported", volume, want)
        self.out(volume)

        for s in specs:
            s.rating = stars[s.title]
        fresh_image = self.make_stick("RBFRESH", specs, mb=128, library="one")
        self.insert("RBFRESH", fresh_image, "writable")
        self.look("fresh", "RBFRESH", stars)
        self.give("Song2", 2, 5)
        self.out("RBFRESH")
        self.written("fresh", fresh_image, {**stars, "Song2": 5}, libraries=("exportLibrary.db",))
        print("RESULT", f"{self.failed} FAILED" if self.failed else "all passed", flush=True)
        return 1 if self.failed else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--old", type=Path, help="enginex-suite of a version until 5.4.0.5 r9")
    ap.add_argument("--pictures", action="store_true")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run of this work directory built")
    args = ap.parse_args()
    for name, value in {"style": "denon", "shots": False, "settle": 1.0, "engine_env": ""}.items():
        setattr(args, name, value)
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    down = argparse.Namespace(clean=False, purge=False)
    twin.cmd_down(down, quiet=True)
    try:
        return Stars(args).run()
    finally:
        twin.cmd_down(down, quiet=True)


if __name__ == "__main__":
    sys.exit(main())
