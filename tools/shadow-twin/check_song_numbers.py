#!/usr/bin/env python3
"""The song a DJ picks is the song that is taken, however often its drive was put in (the real Engine, a finger, the drive's own files).

Engine's number of a song in a list is library number x 2^48 + the song's own number; the screens hold it as a double. A drive is library 16 at
its first insertion and 4 higher at each further one, so from the fifth on two songs share one number on the screen. This puts a drive in until
its library has each of the given numbers, then does with a finger what a DJ does and reads what is on the drive.

    SHADOW_TWIN_WORK=/var/tmp/numbers SHADOW_TWIN_BOARD=JP21 [SHADOW_TWIN_PANEL=270] enginex-run sandbox -- \
        python3 tools/shadow-twin/check_song_numbers.py [--numbers 16,40,200]

ticks: in edit mode, four neighbouring songs ticked by finger, the list scrolled away and back, one tick taken off again, the rest dragged
onto a playlist: the playlist holds exactly the ticked songs, the ticks show on their rows and on no other, the selection and the knob's
place are what they were.
stems: "Stems" swiped on three neighbouring songs, Re-analyze swiped on one of them, Delete Stems swiped in the Stems list and on the held
song's screen: each time exactly the Stems file named after that song's own number comes, goes or is written anew. A stand-in takes the
songs apart, as in check_eject.py.
manager, folder: the same files after Make Stems, Recalculate and Delete from the Web Console's Stems Manager, and after "Stems" swiped on a
file in the Folder view.
waiting (#593, by itself: --cases waiting --numbers 16): a song waits for its new Stems (the stand-in does not answer). Its old Stems stay
aside while the Stems list is on the screen, and are back after the drive was out and in, and after the unit was switched off."""
import argparse
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time
from contextlib import closing
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
os.environ.setdefault("SHADOW_TWIN_NO_DRAW", "1")
import check_eject  # noqa: E402
import check_playlist_buttons as buttons  # noqa: E402
import check_track_screen as page  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import wait_for  # noqa: E402

SIDE, FIRST, SECOND, SECOND_SONGS = buttons.SIDE, buttons.FIRST, buttons.SECOND, 5
STRIDE = 1 << 48
SONGS = 24
HELP = page.HELP.replace("const find = (o, is, hidden) => {", "const find = (o0, is0, hidden0) => { n = 0; return find1(o0, is0, hidden0) };\n const find1 = (o, is, hidden) => {").replace(
    "find(c[i], is, hidden)", "find1(c[i], is, hidden)") + """
 const g = x => { const q = Planck.getProperty(x); return q ? q.translator : null };
 const lc = Planck.librarianController, cc = () => lc.currentCollectionController, cm = () => cc() ? cc().collectionModel : null;
 const all = (o, is, out) => { if (!o) return out; if (is(o)) out.push(o); for (const c of Array.from(o.children || [])) if (c.visible !== false) all(c, is, out); return out };
"""
# The answer comes back through Engine's log, which wraps long lines and loses a space at a break: spaces travel as \u0020.
JS = "(() => { const __r = (() => {" + HELP + " %s })(); return typeof __r === 'string' ? __r.replace(/ /g, '\\\\u0020') : __r })()"
BENCH = ('(() => (top.children && Array.from(top.children).find(o => o.objectName === "snBench")) || Qt.createQmlObject("import QtQuick; Item { objectName: \\"snBench\\"; '
         'property var finger; property var clock; property bool done; property int touches; property bool dragged }", top))()')
VIEW = 'find(top, o => o.objectName === "Browser_TrackList_View")'


def row(index: int) -> str:
    return f'find(top, o => o.objectName === "EmbeddedTracklistRowDelegate" && o.index === {index})'


def list_row(title: str) -> str:
    return ('find(top, o => o.objectName !== "EmbeddedTracklistRowDelegate" && typeof o.title === "string" && o.title === %s'
            ' && o.visible && o.width > 0 && typeof o.push === "function" && box(o)[0] < p.width && box(o)[2] > 0)' % json.dumps(title))


class Numbers(buttons.Banks):
    """check_playlist_buttons.py's two drives, with a card of this bench's own, and a finger that drags."""

    def make_card(self) -> Path:
        return self.library(FIRST, {"Songs": SONGS, **{f"At {n}": 0 for n in self.args.numbers}})

    def begin(self) -> None:
        if twin.GEN2:  # its own root draws offscreen, and then an upright screen: give it the panel's 1280 x 800
            (twin.WORK / SIDE / "tmp/screen.json").write_text('{"screens":[{"name":"panel","x":0,"y":0,"width":1280,"height":800,"logicalDpi":96,"logicalBaseDpi":96,"dpr":1}]}\n')
            os.environ["SHADOW_TWIN_ENV"] = "QT_QPA_PLATFORM=offscreen:configfile=/tmp/screen.json"
        check_eject.Eject.begin(self)

    def q(self, body: str, timeout: float = 30.0):
        return twin.evj(SIDE, JS % body, timeout=timeout)

    def value(self, expr: str):
        return self.q(f"return JSON.stringify({expr})")

    # --- a finger (a timer in Engine plays it, so that its times are what they say however long the host takes) ----------

    def gesture(self, what: str, points: list, held: int, step: int = 30, grab: tuple = (0.5, 0.5), wait: bool = True) -> bool:
        got = self.q("""
 const b = %s, o = %s, points = %s, held = %d, step = %d;
 if (!o) return JSON.stringify(false);
 b.finger = b.finger || Qt.createQmlObject("import QtTest; TestEvent {}", root, "tsFinger");
 b.clock = b.clock || Qt.createQmlObject("import QtQml; Timer {}", root, "tsClock");
 const at0 = o.mapToItem(p, o.width * %f, o.height * %f), e = b.finger.touchEvent(root), clock = b.clock;
 const at = d => p.mapToItem(root, at0.x + d[0], at0.y + d[1]);
 b.done = false; b.dragged = false;
 const held_ = () => all(top, o => String(o.objectName).indexOf("DragHandle") >= 0 && o.isDragged === true, []).length > 0;
 const id = b.touches = (b.touches || 0) + 1, first = at([0, 0]);
 e.press(id, root, first.x, first.y); e.commit();
 let i = 0;
 const run = () => {
  if (held_()) b.dragged = true;
  if (i < points.length) {
   const q = at(points[i++]); e.move(id, root, q.x, q.y); e.commit();
   clock.interval = step; clock.restart();
  } else {
   const q = at(points.length ? points[points.length - 1] : [0, 0]); e.release(id, root, q.x, q.y); e.commit();
   clock.triggered.disconnect(run); b.done = true;
  }
 };
 clock.triggered.connect(run);
 clock.interval = Math.max(1, held); clock.restart();
 return JSON.stringify(true);""" % (BENCH, what, json.dumps(points), held, step, *grab))
        if got and wait:
            wait_for(lambda: self.value(BENCH + ".done"), timeout=30, interval=0.05, label="the finger")
        return got

    def tap(self, what: str, wait: float = 0.8, grab: tuple = (0.5, 0.5), held: int = 90) -> bool:
        got = self.gesture(what, [], held, grab=grab)
        time.sleep(wait)
        return got

    def swipe(self, what: str, dx: float, dy: float, wait: float = 1.2, grab: tuple = (0.5, 0.5), steps: int = 12) -> bool:
        got = self.gesture(what, [[round(dx * k / steps), round(dy * k / steps)] for k in range(1, steps + 1)], 60, step=25, grab=grab)
        time.sleep(wait)
        return got

    def drag(self, what: str, onto: str) -> bool:
        """Held until the row comes off, moved onto another item, let go there. False: nothing ever hung at the finger."""
        place = "(o => { if (!o) return null; const a = o.mapToItem(p, o.width * 0.5, o.height * 0.5); return [Math.round(a.x), Math.round(a.y)] })(%s)"
        a, z = self.value(place % what), self.value(place % onto)
        assert a and z, ("not on the screen", a, z)
        dx, dy = z[0] - a[0], z[1] - a[1]
        self.gesture(what, [[round(dx * k / 20), round(dy * k / 20)] for k in range(1, 21)] + [[dx, dy + (k % 2)] for k in range(14)], 1500, step=40)
        time.sleep(2.5)
        return self.value(BENCH + ".dragged")

    # --- the drive -------------------------------------------------------------------------------------------------------

    def slot(self, count: int = SONGS) -> int:
        """The library number the drive on the screen has inside Engine now, 0 while its list is empty."""
        return self.value("cm() && cm().rowCount() === %d ? Math.floor(cm().data(cm().index(0, 0), 273) / %d) : 0" % (count, STRIDE))

    def collection(self, drive: str = FIRST, count: int = SONGS) -> int:
        """The drive's whole collection on the screen. A list can stay empty after an insertion (official too); the card then goes out and in."""
        self.pick_source(drive)
        self.library_view()
        self.value("(g('/Client/Librarian/Collections').string = 'Craylist', 1)")
        time.sleep(1.0)
        for _ in range(6):
            if (self.value("g('/Client/Librarian/Collections').string") == "Craylist" and self.tap("find(top, o => o.visible && o.width > 0 && o.text === 'Collection' && box(o)[0] < p.width * 0.4)", 1.2)
                    and self.slot(count)):
                return self.slot(count)
            time.sleep(1.0)
        return 0

    def raise_to(self, number: int) -> int:
        """The card out and in until its library has at least this number inside Engine."""
        have = self.collection()
        for _ in range(70):
            if have >= number:
                return have
            self.pull(FIRST)
            self.plug(FIRST)
            have = self.collection()
        raise AssertionError(f"library number {have} after 70 insertions, wanted {number}")

    def on_drive(self, sql: str, args: tuple = (), drive: str = FIRST) -> list:
        """A copy of the drive's library with its journal, read elsewhere."""
        folder = tempfile.mkdtemp(dir=twin.WORK)
        try:
            self.in_ns("sh", "-c", f"cp '{twin.WORK / SIDE / 'root/media' / drive}/Engine Library/Database2'/m.db* {folder}/")
            with closing(sqlite3.connect(f"{folder}/m.db")) as db:
                return db.execute(sql, args).fetchall()
        finally:
            shutil.rmtree(folder)

    def playlist(self, title: str) -> list[str]:
        return [r[0] for r in self.on_drive("SELECT t.title FROM Playlist p JOIN PlaylistEntity e ON e.listId = p.id JOIN Track t ON t.id = e.trackId WHERE p.title = ?", (title,))]

    def stems(self, drive: str = FIRST) -> dict[int, str]:
        """The Stems files on the drive: the song's own number -> when the file was written."""
        out = self.in_ns("sh", "-c", f"cd '{twin.WORK / SIDE / 'root/media' / drive}/Engine Library' && stat -c '%y|%n' Stems/*.stems 2>/dev/null", check=False).stdout
        return {int(line.split("Stems/")[1].split()[0]): line.split("|")[0] for line in out.splitlines()}

    def queued(self) -> int:
        return self.value("lc.stemsQueueManager.renderStemsQueueCount")

    # --- what a DJ does ----------------------------------------------------------------------------------------------------

    def view(self) -> None:
        """The library in front, the decks empty (a song on a deck refuses a deletion), no message in the way."""
        self.answer("OK", 0.5)
        self.value("[1, 2].map(n => { const u = g('/Engine/Deck' + n + '/Unload'); if (u) { u.state = false; u.state = true } return 1 })")
        self.library_view()

    def row_of(self, title: str) -> int:
        rows = self.value("Array.from({length: cm().rowCount()}, (_, i) => String(cm().data(cm().index(i, 0), 257)))")
        return rows.index(title)

    def swipe_button(self, index: int, label: str, right: bool = True) -> bool:
        """A short swipe opens the row's buttons (a long one loads the song), then a finger on the button."""
        self.scroll_to(index)
        self.swipe(row(index), 330 if right else -330, 0, wait=1.5, grab=(0.3 if right else 0.7, 0.5))
        return self.tap(f"find({row(index)}, o => o.text === {json.dumps(label)} && o.visible && o.width > 0)", 2.5)

    def answer(self, label: str, wait: float = 3.0) -> bool:
        """A finger on this button of the message box in front."""
        button = ('find(top, o => String(o.objectName) === "DialogButtonBoxButton" && o.visible && o.width > 0 && box(o)[1] < p.height'
                  ' && !!find(o, t => t.text === %s))' % json.dumps(label))
        if not self.value("!!" + button):
            return False
        return self.tap(button, wait)

    def open_tree(self, text: str) -> None:
        self.view()
        assert self.tap(f"find(top, o => o.visible && o.width > 0 && o.text === {json.dumps(text)} && box(o)[0] < p.width * 0.4)", 2.5), ("not in the tree", text)

    def made(self, want: set[int], before: dict[int, str], changed: set[int] = frozenset(), limit: float = 150.0, drive: str = FIRST) -> dict[int, str]:
        """Waits for the Stems files to be these, with the ones in `changed` written anew."""
        end = time.time() + limit
        while True:
            now = self.stems(drive)
            done = set(now) == want and not self.queued() and all(now.get(n) != before.get(n) for n in changed)
            if done or time.time() > end:
                time.sleep(3)
                return self.stems(drive)
            time.sleep(1.5)

    def case_stems(self, wanted: int) -> None:
        number = self.raise_to(wanted)
        own = dict(self.on_drive("SELECT title, id FROM Track"))
        first = 2 + 6 * self.args.numbers.index(wanted)
        self.view()
        titles = [self.title(i) for i in (first, first + 1, first + 2)]
        a, b_, c = (own[t] for t in titles)
        shared = self.value("new Set(Array.from({length: cm().rowCount()}, (_, i) => cm().data(cm().index(i, 0), 273))).size")
        start = self.stems()
        for i in (first, first + 1, first + 2):
            self.say(self.swipe_button(i, "Stems"), f"library {number}: Stems swiped on {titles[i - first]}")
        got = self.made(set(start) | {a, b_, c}, start)
        self.say(set(got) == set(start) | {a, b_, c}, f"library {number}: the Stems files are those of the three swiped songs ({SONGS - shared} rows share a number with another)",
                 {"wanted": sorted(set(start) | {a, b_, c}), "there": sorted(got)})

        # Re-analyze from the collection: from the Stems list this bench's Engine keeps the old file at every library number, also on the code
        # before the exact numbers (the deck then says "Engine did not remove the old Stems"), so nothing could be told from it.
        self.view()
        assert self.swipe_button(first + 2, "Re-analyze"), "no Re-analyze on the song with its Stems"
        self.say(self.answer("Analyze Again"), f"library {number}: Re-analyze swiped asks first")
        again = self.made(set(got), got, {c})
        self.say(set(again) == set(got) and again.get(c) != got.get(c) and all(again[n] == got[n] for n in again if n != c),
                 f"library {number}: only the file of {titles[2]} is written anew", {"own": c, "before": got, "after": again})

        self.open_tree("Stems")
        assert self.swipe_button(self.row_of(titles[1]), "Delete Stems"), "no Delete Stems in the Stems list"
        self.say(self.answer("Delete Stems"), f"library {number}: Delete Stems swiped in the Stems list asks first")
        now = self.made(set(again) - {b_}, again)
        self.say(set(now) == set(again) - {b_} and all(now[n] == again[n] for n in now), f"library {number}: the file of {titles[1]} is gone and no other touched",
                 {"wanted gone": b_, "before": sorted(again), "after": sorted(now)})

        self.open_tree("Collection")
        self.scroll_to(first)
        self.tap(row(first), 4.0, grab=(0.6, 0.5), held=1300)
        self.say(self.tap("find(top, o => o.objectName === 'TrackInfo_DeleteStems' && o.visible)", 2.5) and self.answer("Delete Stems"),
                 f"library {number}: Delete Stems on the held song's screen asks first")
        last = self.made(set(now) - {a}, now)
        self.say(set(last) == set(now) - {a} and all(last[n] == now[n] for n in last), f"library {number}: the file of {titles[0]} is gone and no other touched",
                 {"wanted gone": a, "before": sorted(now), "after": sorted(last)})
        self.view()


    def title(self, index: int) -> str:
        return self.value(f"String(cm().data(cm().index({index}, 0), 257))")

    def selection(self) -> list:
        """The rows of the selection and the current row."""
        return self.value("[cc().collectionSelectionModel.selectedIndexes.map ? cc().collectionSelectionModel.selectedIndexes.map(i => i.row) : Array.from({length: cc().collectionSelectionModel.selectedIndexes.length}, (_, k) => cc().collectionSelectionModel.selectedIndexes[k].row), cc().collectionSelectionModel.currentIndex.row]")

    def ticks(self) -> list[int]:
        """The rows on the screen that show a tick."""
        return sorted(self.value(f"all({VIEW}, o => o.objectName === 'EmbeddedTracklistRowDelegate' && o.songChecked === true, []).map(o => o.index)"))

    def edit_mode(self, on: bool) -> None:
        if bool(self.value("!!g('/Client/Librarian/SongEditMode').state")) != on:
            assert self.tap("find(top, o => o.objectName === 'Browser_ContentManagement_Button' && o.visible && o.width > 0)", 1.5), "no edit button"
        assert bool(self.value("!!g('/Client/Librarian/SongEditMode').state")) == on, "edit mode did not change"

    def tick(self, index: int) -> None:
        assert self.tap(f"find({row(index)}, x => x.objectName === 'songEditCheck')", 0.6), ("no tick box", index)

    def scroll_to(self, index: int) -> None:
        for _ in range(20):
            shown = self.value(f"(v => all(v, o => o.objectName === 'EmbeddedTracklistRowDelegate', []).filter(o => box(o)[1] >= box(v)[1] - 2 && box(o)[3] <= box(v)[3] + 2).map(o => o.index))({VIEW})")
            if index in shown:
                return
            self.swipe(VIEW, 0, -260 if index > max(shown) else 260, grab=(0.4, 0.75 if index > max(shown) else 0.25))
        raise AssertionError(f"row {index} never came into view: {shown}")

    def exact(self, number: int) -> None:
        """What the pages ask (root.scExactId), for every row: the song's own number by the drive's library, the selection untouched."""
        own = dict(self.on_drive("SELECT title, id FROM Track"))
        before = self.selection()
        got = self.q("""const out = [], c = cc(), m = cm(); const t0 = Date.now();
 for (let i = 0; i < m.rowCount(); i++) { const n = m.data(m.index(i, 0), 273); out.push([String(m.data(m.index(i, 0), 257)), String(root.scExactId(c, i, n)), String(n)]) }
 return JSON.stringify([out, Date.now() - t0])""")
        rows, ms = got
        wrong = [r for r in rows if r[1] != (str(number * STRIDE + own[r[0]]) if number * STRIDE + own[r[0]] > 9007199254740991 else r[2])]
        shared = len(rows) - len({r[2] for r in rows})
        self.say(not wrong and len(rows) == SONGS, f"library {number}: the exact number of all {len(rows)} rows ({shared} share a number on the screen; {ms} ms)", wrong[:4])
        self.say(self.selection() == before, f"library {number}: asking left the selection and the current row", [before, self.selection()])
        # Several rows selected (Engine's own list allows it): all of them are selected again afterwards.
        got = self.q("""const c = cc(), s = c.collectionSelectionModel, m = cm(), was = [];
 const rows = () => { const out = []; for (let i = 0; i < s.selectedIndexes.length; i++) out.push(s.selectedIndexes[i].row); return out.sort((a, b) => a - b) };
 for (let i = 0; i < s.selectedIndexes.length; i++) was.push(s.selectedIndexes[i]);
 s.clearSelection(); for (const i of [2, 5, 9]) s.select(m.index(i, 0), 2 | 32);
 const set = rows(); root.scExactId(c, 7, m.data(m.index(7, 0), 273)); const after = rows();
 s.clearSelection(); for (const w of was) s.select(w, 2 | 32);
 return JSON.stringify([set, after])""")
        self.say(got[0] == [2, 5, 9] and got[1] == got[0], f"library {number}: three selected rows are selected again after asking for a fourth", got)

    def case_ticks(self, wanted: int) -> None:
        number = self.raise_to(wanted)
        self.edit_mode(True)
        self.exact(number)
        for index in (1, 2, 3, 4):
            self.tick(index)
        self.say(self.ticks() == [1, 2, 3, 4], f"library {number}: four neighbours ticked by finger show their ticks", self.ticks())
        before = self.selection()
        self.scroll_to(SONGS - 2)
        self.say(not self.ticks(), f"library {number}: no tick on any other row further down", self.ticks())
        self.scroll_to(1)
        self.scroll_to(4)
        self.say(self.ticks() == [1, 2, 3, 4], f"library {number}: the ticks are there again after scrolling away and back", self.ticks())
        self.say(self.selection() == before, f"library {number}: scrolling and the ticks' questions left the selection and the current row", [before, self.selection()])
        self.tick(4)
        self.say(self.ticks() == [1, 2, 3], f"library {number}: one tick taken off again", self.ticks())
        ticked = [self.title(i) for i in (1, 2, 3)]
        came = self.drag(row(2), list_row(f"At {wanted}"))
        got = self.playlist(f"At {wanted}")
        self.say(came and sorted(got) == sorted(ticked), f"library {number}: the dragged songs are the ticked ones", {"dragged": came, "ticked": ticked, "in the playlist": got})
        self.edit_mode(False)

    # --- #593: a song that waits for its new Stems -------------------------------------------------------------------------

    def stem_files(self) -> list[str]:
        """The Stems files of the card, also the old ones that wait: "place/own number|time of day written"."""
        library = twin.WORK / SIDE / "root/media" / FIRST / "Engine Library"
        out = self.in_ns("sh", "-c", f"cd '{library}' && stat -c '%n|%y' Stems/*.stems .enginex/stems-old/*.stems 2>/dev/null", check=False).stdout
        return sorted(line.split("|")[0].split(" ")[0] + "|" + line.split("|")[1][11:23] for line in out.splitlines())

    def engine_waits(self) -> None:
        """Engine's program for Stems starts only after ten minutes."""
        script = twin.WORK / SIDE / "tmp/stems-processor"
        script.write_text('#!/bin/sh\nsleep 600\nexec /tmp/stem-fx-parts stems-processor "$@"\n')
        for folder in ("usr/local/bin", "data/enginex/bundle/bin", "secure-media/stems-child-process.sqsh"):
            self.in_ns("cp", "-f", str(script), str(twin.WORK / SIDE / "root" / folder / "stems-processor"))

    def put_aside(self, title: str) -> list[str]:
        self.view()
        if self.value("cm() ? cm().rowCount() : 0") != SONGS:
            self.collection()
        assert self.swipe_button(self.row_of(title), "Re-analyze") and self.answer("Analyze Again"), "no Re-analyze"
        end = time.time() + 40
        while time.time() < end and not any(f.startswith(".enginex") for f in self.stem_files()):
            time.sleep(1)
        return self.stem_files()

    def stems_list(self) -> list[str]:
        self.open_tree("Stems")
        time.sleep(3)
        return [self.title(i) for i in range(self.value("cm().rowCount()"))]

    def back(self, old: list[str]) -> bool:
        end = time.time() + 20
        while time.time() < end and self.stem_files() != old:
            time.sleep(1)
        return self.stem_files() == old

    def case_waiting(self, wanted: int) -> None:
        number = self.raise_to(wanted)
        title = self.title(2)
        start = self.stems()
        assert self.swipe_button(2, "Stems"), "no Stems on the row"
        self.made(set(start) | {dict(self.on_drive("SELECT title, id FROM Track"))[title]}, start)
        old = self.stem_files()
        self.engine_waits()
        aside = self.put_aside(title)
        self.say(len(aside) == len(old) and sum(f.startswith(".enginex") for f in aside) == 1, f"library {number}: Re-analyze puts the old Stems aside", aside)
        listed = self.stems_list()
        self.say(self.stem_files() == aside, f"library {number}: with the Stems list on the screen they stay aside", {"files": self.stem_files(), "list": listed})
        self.pull(FIRST)
        self.plug(FIRST)
        self.collection()
        self.say(self.back(old), f"library {number}: the drive out and in while the song waits: the old Stems are in their place", self.stem_files())
        self.say(title in self.stems_list(), f"library {number}: and Engine's Stems list has the song")
        self.put_aside(title)
        for name in ("stems-again", "stems-list"):  # /run is empty after a unit was off
            self.in_ns("rm", "-f", str(twin.WORK / SIDE / "root/run/enginex" / name))
        self.restart(properly=False)
        self.plug(FIRST)
        self.collection()
        listed = self.stems_list()
        self.say(self.back(old) and title in listed, f"library {number}: switched off while the song waits: the old Stems are back and listed", self.stem_files())

    # --- the Web Console's Stems Manager and the Folder view: no row on the screen says which song -------------------------

    def console(self, path: str, body: dict | None = None):
        code = (twin.WORK / SIDE / "data/enginex/state/access-token").read_text().strip()
        cmd = ["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-n", "--", "curl", "-s", "--max-time", "90", f"http://127.0.0.1:8080{path}", "-H", f"Authorization: Bearer {code}"]
        if body is not None:
            cmd += ["-H", "Content-Type: application/json", "-d", json.dumps(body)]
        return json.loads(subprocess.run(cmd, capture_output=True, text=True, check=True).stdout)

    def request(self, action: str, tid: int) -> tuple:
        """What the Console's page posts for one song of its list, and how that ends."""
        listed = self.console("/api/stems/missing" if action == "render" else "/api/stems/files")["files"]
        row = next((f for f in listed if f.get("trackId") == tid), None)
        if row is None:
            return ("not listed", [f.get("trackId") for f in listed][:8])
        self.console("/api/stems/requests", {"action": action, "items": [{k: row.get(k) for k in ("libraryUuid", "trackId", "token")}]})
        end = time.time() + 120
        while time.time() < end:
            mine = [r for r in self.console("/api/stems/requests")["requests"] if r.get("trackId") == tid]
            if mine and mine[-1]["status"] in ("done", "failed", "skipped"):
                return (mine[-1]["status"], mine[-1].get("reason", ""))
            time.sleep(1)
        return ("still", "")

    def case_manager(self, wanted: int) -> None:
        number = self.raise_to(wanted)
        own = dict(self.on_drive("SELECT title, id FROM Track"))
        self.view()
        index = 2 + 6 * self.args.numbers.index(wanted) + 3  # an odd and an even number further down
        a, b_ = own[self.title(index)], own[self.title(index + 1)]
        for tid in (a, b_):
            before = self.stems()
            made = self.request("render", tid)
            now = self.made(set(before) | {tid}, before)
            self.say(made[0] == "done" and set(now) == set(before) | {tid}, f"library {number}: Make Stems from the Web Console makes song {tid}'s and no other",
                     {"request": made, "before": sorted(before), "after": sorted(now)})
        before = self.stems()
        again = self.request("recalculate", a)
        now = self.made(set(before), before, {a})
        self.say(again[0] == "done" and now.get(a) != before.get(a) and all(now[n] == before[n] for n in before if n != a),
                 f"library {number}: Recalculate from the Web Console writes only song {a}'s anew", {"request": again, "before": before, "after": now})
        before = self.stems()
        gone = self.request("delete", b_)
        now = self.made(set(before) - {b_}, before)
        self.say(gone[0] == "done" and set(now) == set(before) - {b_} and all(now[n] == before[n] for n in now),
                 f"library {number}: Delete from the Web Console removes only song {b_}'s", {"request": gone, "before": sorted(before), "after": sorted(now)})

    def case_folder(self, wanted: int) -> None:
        number = self.raise_to(wanted)
        own = {Path(p).name: i for p, i in self.on_drive("SELECT path, id FROM Track")}
        self.view()
        self.tap("find(top, o => o.visible && typeof o.text === 'string' && o.text === 'Folder' && box(o)[0] < 90)", 2.0)
        self.tap("find(top, o => o.visible && o.width > 0 && o.text === 'Music' && box(o)[0] < p.width * 0.4)", 2.5)
        names = self.value("Array.from({length: cm().rowCount()}, (_, i) => String(cm().data(cm().index(i, 0), 274)))")
        assert names and names[0] in own, ("the folder is not on the screen", names[:4], self.value("String(g('/Client/Librarian/Collections').string)"))
        index = 2 + 6 * self.args.numbers.index(wanted) + 1
        for i in (index, index + 1):
            tid = own[names[i]]
            before = self.stems()
            self.scroll_to(i)
            tapped = self.swipe_here(i, "Stems")
            now = self.made(set(before) | {tid}, before)
            self.say(tapped and set(now) == set(before) | {tid}, f"library {number}: Stems swiped in the Folder view makes song {tid}'s and no other",
                     {"tapped": tapped, "file": names[i], "before": sorted(before), "after": sorted(now)})

    def swipe_here(self, index: int, label: str) -> bool:
        """swipe_button without leaving the view."""
        self.swipe(row(index), 330, 0, wait=1.5, grab=(0.3, 0.5))
        return self.tap(f"find({row(index)}, o => o.text === {json.dumps(label)} && o.visible && o.width > 0)", 2.5)

    # --- two drives in at once -----------------------------------------------------------------------------------------

    def both(self, note: str) -> tuple[int, int]:
        numbers = (self.collection(), self.collection(SECOND, SECOND_SONGS))
        print(f"INFO {note}: library number of {FIRST} {numbers[0]}, of {SECOND} {numbers[1]}", flush=True)
        return numbers

    def folder_stems(self, drive: str, index: int) -> None:
        """"Stems" swiped on a file of the drive's Folder view: that song's Stems file, and no other on either drive."""
        other = SECOND if drive == FIRST else FIRST
        own = {Path(p).name: i for p, i in self.on_drive("SELECT path, id FROM Track", drive=drive)}
        self.view()
        self.pick_source(drive)
        self.library_view()
        self.tap("find(top, o => o.visible && typeof o.text === 'string' && o.text === 'Folder' && box(o)[0] < 90)", 2.0)
        self.tap("find(top, o => o.visible && o.width > 0 && o.text === 'Music' && box(o)[0] < p.width * 0.4)", 2.5)
        names = self.value("Array.from({length: cm().rowCount()}, (_, i) => String(cm().data(cm().index(i, 0), 274)))")
        assert names and names[index] in own, ("the folder is not on the screen", drive, names[:4])
        tid = own[names[index]]
        before, rest = self.stems(drive), self.stems(other)
        tapped = self.swipe_here(index, "Stems")
        now = self.made(set(before) | {tid}, before, drive=drive)
        self.say(tapped and set(now) == set(before) | {tid} and self.stems(other) == rest,
                 f"Folder view of {drive}: Stems swiped on {names[index]} makes song {tid}'s there and nothing else",
                 {"tapped": tapped, "before": sorted(before), "after": sorted(now), other: [sorted(rest), sorted(self.stems(other))]})

    def case_two(self, wanted: int) -> None:
        self.plug(SECOND)
        seen = [self.both("both in")]
        while seen[-1][1] < wanted and len(seen) < 24:
            self.pull(SECOND)
            self.plug(SECOND)
            seen.append(self.both(f"{SECOND} out and in ({len(seen)})"))
        self.folder_stems(SECOND, 2)
        self.folder_stems(FIRST, 2)
        self.pull(FIRST)
        self.plug(FIRST)
        seen.append(self.both(f"{FIRST} out and in, too"))
        self.folder_stems(FIRST, 3)
        self.folder_stems(SECOND, 3)
        numbers = [n for pair in seen for n in pair]
        self.say(all(n and n % 4 == 0 for n in numbers) and min(seen[-1]) >= wanted, f"two drives: every library number seen is a multiple of four", seen)

    def run(self) -> int:
        self.up()
        self.plug(FIRST)
        for wanted in self.args.numbers:
            for case in self.args.cases:
                try:
                    getattr(self, "case_" + case)(wanted)
                except (AssertionError, TimeoutError, RuntimeError, ValueError) as e:
                    self.say(False, f"{case} at library {wanted}", repr(e)[:400])
                    self.value("(g('/Client/Librarian/SongEditMode').state = false, 1)")
        return 1 if self.failed else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--numbers", default="16,40,200", type=lambda v: [int(x) for x in v.split(",")], help="library numbers, rising")
    ap.add_argument("--cases", default="ticks,stems", type=lambda v: v.split(","), help="ticks, stems, manager, folder, waiting, two (two drives in at once)")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run of this work directory built")
    args = ap.parse_args()
    for name, value in {"card": "demo", "drive": [], "same_name": False, "pair": False, "stock": "", "mount_hook": "", "states": "making", "seconds": 150.0, "fs": "exfat", "engine_env": "",
                        "attach": False, "up": False, "demo": "", "pictures": None}.items():
        setattr(args, name, value)
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    b = Numbers(args)
    b.build = twin.prepare_build_source(local=True)
    try:
        return b.run()
    finally:
        twin.cmd_down(argparse.Namespace(clean=False, purge=False))


if __name__ == "__main__":
    sys.exit(main())
