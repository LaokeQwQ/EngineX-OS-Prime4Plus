#!/usr/bin/env python3
"""Songs whose library rows are damaged, in the real Engine: which of them crash it or damage its memory, in the list and on a deck.

    SHADOW_TWIN_WORK=<fresh> SHADOW_TWIN_BOARD=JP21 enginex-run sandbox -- python3 tools/shadow-twin/check_damaged_library.py --who official

For every kind of damage a card is made of the official demo library and one more song whose row has exactly that in one field of
PerformanceData: one damaged song among good ones. A good one is loaded on deck 2 and plays, the damaged one is highlighted in the list
and loaded onto deck 1. heap-guard.c runs in the Engine; after every step the bench looks whether Engine is still there and whether the
guard saw a write outside a block. The card is pulled and the next goes in; after a crash or a report the unit starts again.
--together: all of them on one card instead. --who official: Engine alone (no hook features, no services, a plain mount); --who ours: this tree. --rounds N loads the damaged song N
times. One JSON line a song, exit code 1 after a crash or a damaged block."""
import argparse
import json
import os
import re
import resource
import shutil
import sqlite3
import struct
import subprocess
import sys
import time
import zlib
from contextlib import closing
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import check_eject  # noqa: E402
import twin  # noqa: E402
from check_eject import SIDE, STATE, VOLUME  # noqa: E402
from check_link_ondemand import browse_rows, list_sources, wait_for  # noqa: E402
from check_rb_no_reanalysis import squeeze  # noqa: E402

NAN = struct.pack("<d", float("nan"))


def unz(blob: bytes) -> bytes:
    return zlib.decompress(blob[4:])


def z(raw: bytes) -> bytes:
    return struct.pack(">I", len(raw)) + zlib.compress(raw)


def be(n: int) -> bytes:
    return struct.pack(">Q", n)


# --- beatData: rate f64, samples f64, flag u8, then twice (count u64 BE, count * 24 bytes LE: sample f64, beat i64, to-next u32, u32) ---

def grids(raw: bytes) -> tuple[bytes, bytes, bytes, bytes]:
    n1 = int.from_bytes(raw[17:25], "big")
    g1 = raw[25:25 + 24 * n1]
    at = 25 + 24 * n1
    n2 = int.from_bytes(raw[at:at + 8], "big")
    return raw[:17], g1, raw[at + 8:at + 8 + 24 * n2], raw[at + 8 + 24 * n2:]


def beat(n1=None, n2=None, edit=None):
    """The same field with other counts, or with the markers changed."""
    def change(blob: bytes) -> bytes:
        head, g1, g2, rest = grids(unz(blob))
        if edit:
            g1, g2 = edit(g1), edit(g2)
        c1 = len(g1) // 24 if n1 is None else n1(len(g1) // 24)
        c2 = len(g2) // 24 if n2 is None else n2(len(g2) // 24)
        return z(head + be(c1) + g1 + be(c2) + g2 + rest)
    return change


def markers(g: bytes) -> list[bytearray]:
    return [bytearray(g[i:i + 24]) for i in range(0, len(g), 24)]


def put_sample(index: int, value: bytes):
    def edit(g):
        m = markers(g)
        if index < len(m):
            m[index][0:8] = value
        return b"".join(m)
    return edit


def all_samples(value: bytes):
    return lambda g: b"".join(value + bytes(m[8:]) for m in markers(g))


def same_sample(g):
    m = markers(g)
    m[1][0:8] = m[0][0:8]
    return b"".join(m)


def same_beat(g):
    m = markers(g)
    m[1][8:16] = m[0][8:16]
    return b"".join(m)


def raw_edit(fn):
    return lambda blob: z(fn(unz(blob)))


def loops_count(value: bytes):
    return lambda blob: value + blob[8:]


CASES = {
    "a-good": ("beatData", lambda b: b),  # the control: nothing is damaged
    # beatData
    "b-count-more": ("beatData", beat(n2=lambda n: n + 1000)),
    "b-count-2e30": ("beatData", beat(n2=lambda n: 1 << 30)),
    "b-count-high": ("beatData", beat(n2=lambda n: (1 << 32) | 1)),
    "b-first-high": ("beatData", beat(n1=lambda n: 1 << 32)),
    "b-zero-data": ("beatData", beat(n1=lambda n: 0)),
    "b-zero-both": ("beatData", beat(n1=lambda n: 0, n2=lambda n: 0)),
    "b-two-extra": ("beatData", raw_edit(lambda r: r[:17] + b"\0\0" + r[17:])),
    # The same with a grid that starts on a whole sample, as converters write it: the count read from its bytes is small in the lower half.
    "b-two-round": ("beatData", raw_edit(lambda r: r[:17] + b"\0\0" + r[17:25] + struct.pack("<d", -1024.0) + r[33:])),
    "b-cut": ("beatData", raw_edit(lambda r: r[:-7])),
    "b-cut-grid": ("beatData", raw_edit(lambda r: r[:25 + 24 * int.from_bytes(r[17:25], "big") + 8 + 30])),
    "b-nan-one": ("beatData", beat(edit=put_sample(0, NAN))),
    "b-nan-all": ("beatData", beat(edit=all_samples(NAN))),
    "b-huge-pos": ("beatData", beat(edit=all_samples(struct.pack("<d", -1e300)))),
    "b-not-rising": ("beatData", beat(edit=same_sample)),
    "b-same-beat": ("beatData", beat(edit=same_beat)),
    "b-empty": ("beatData", lambda b: b""),
    "b-one-byte": ("beatData", lambda b: b"\0"),
    "b-blob-half": ("beatData", lambda b: b[:len(b) // 2]),
    # quickCues: count u64 BE (8), each: label length u8, label, sample f64 BE, 4 colour; main f64, u8, main f64
    "q-count-9": ("quickCues", raw_edit(lambda r: be(9) + r[8:])),
    "q-count-0": ("quickCues", raw_edit(lambda r: be(0) + r[8:])),
    "q-count-high": ("quickCues", raw_edit(lambda r: be((1 << 32) | 8) + r[8:])),
    "q-cut": ("quickCues", raw_edit(lambda r: r[:len(r) // 2])),
    "q-label-255": ("quickCues", raw_edit(lambda r: r[:8] + b"\xff" + r[9:])),
    "q-nan": ("quickCues", raw_edit(lambda r: r[:9 + r[8]] + struct.pack(">d", float("nan")) + r[17 + r[8]:-17] + struct.pack(">d", float("nan")) + r[-9:])),
    "q-huge": ("quickCues", raw_edit(lambda r: r[:9 + r[8]] + struct.pack(">d", 1e300) + r[17 + r[8]:])),
    "q-empty": ("quickCues", lambda b: b""),
    "q-one-byte": ("quickCues", lambda b: b"\0"),
    "q-blob-half": ("quickCues", lambda b: b[:len(b) // 2]),
    # loops (not compressed): count u64 LE (8), each: label length u8, label, start f64 LE, end f64 LE, 2 flags, 4 colour
    "l-count-64": ("loops", loops_count(struct.pack("<Q", 64))),
    "l-count-0": ("loops", loops_count(struct.pack("<Q", 0))),
    "l-count-high": ("loops", loops_count(struct.pack("<Q", (1 << 32) | 8))),
    "l-count-ff": ("loops", loops_count(b"\xff" * 8)),
    "l-cut": ("loops", lambda b: b[:len(b) // 2]),
    "l-label-255": ("loops", lambda b: b[:8] + b"\xff" + b[9:]),
    "l-nan": ("loops", lambda b: b[:9] + NAN + NAN + b"\1\1" + b[27:]),
    "l-empty": ("loops", lambda b: b""),
    "l-one-byte": ("loops", lambda b: b"\x08"),
    # overviewWaveFormData: count u64, count u64, samples per entry f64, count * 3 bytes, 3 bytes
    "o-count-2e30": ("overviewWaveFormData", raw_edit(lambda r: be(1 << 30) + be(1 << 30) + r[16:])),
    "o-count-more": ("overviewWaveFormData", raw_edit(lambda r: be(2024) + be(2024) + r[16:])),
    "o-count-high": ("overviewWaveFormData", raw_edit(lambda r: be((1 << 32) | 1024) + be((1 << 32) | 1024) + r[16:])),
    "o-first-only": ("overviewWaveFormData", raw_edit(lambda r: be(1 << 30) + r[8:])),
    "o-count-0": ("overviewWaveFormData", raw_edit(lambda r: be(0) + r[8:])),
    "o-cut": ("overviewWaveFormData", raw_edit(lambda r: r[:len(r) // 2])),
    "o-empty": ("overviewWaveFormData", lambda b: b""),
    "o-one-byte": ("overviewWaveFormData", lambda b: b"\0"),
    # trackData: rate f64, samples i64, i32, 3 (or 6) f32
    "t-empty": ("trackData", lambda b: b""),
    "t-cut": ("trackData", raw_edit(lambda r: r[:10])),
    "t-samples-0": ("trackData", raw_edit(lambda r: r[:8] + bytes(8) + r[16:])),
    "t-samples-huge": ("trackData", raw_edit(lambda r: r[:8] + be((1 << 62) - 1) + r[16:])),
}

FIND = """(() => { const cc = Planck.librarianController.currentCollectionController, cm = cc.collectionModel;
 for (let i = 0; i < cm.rowCount(); i++) for (let r = 256; r < 300; r++) { let v; try { v = cm.data(cm.index(i, 0), r) } catch (e) { continue }
  if (String(v) === "%s") return JSON.stringify([i, cc.who()]) }
 return JSON.stringify(null) })()"""


TITLE = """(() => { const cm = Planck.librarianController.currentCollectionController.collectionModel;
 return JSON.stringify(String(cm.data(cm.index(%d, 0), 257))) })()"""


DECK = """JSON.stringify([!!root.rtTr('/Engine/Deck1/Track/SongAnalyzed').state,
 Math.round(100 * (root.rtTr('/Engine/Deck1/CurrentBPM') || {}).value) / 100, (root.rtTr('/Engine/Deck1/BeatNumber') || {}).value])"""


class Damaged(check_eject.Eject):
    names: list = []
    case = ""  # the one damaged song of the card that is made next ("": none)
    together = False  # --together: every damaged song of the run on one card, as a library that is damaged in many places
    spare = 2  # the deck that plays beside the one under test
    where: dict = {}

    def begin(self) -> None:
        (twin.WORK / SIDE / "tmp/engine_runguard.lock").unlink(missing_ok=True)  # a crashed Engine leaves it: "already running"
        super().begin()

    def filled(self) -> Path:
        """The official demo library on a card, with the file of one more song and no row for it yet."""
        pristine = twin.WORK / "drives" / "damaged.pristine"
        pristine.parent.mkdir(exist_ok=True)
        if not pristine.is_file():
            content, mnt = twin.WORK / "content", twin.WORK / "fill"
            shutil.rmtree(content, ignore_errors=True)
            shutil.copytree(self.demo(), content, copy_function=shutil.copyfile)
            library = content / "Engine Library/Database2/m.db"
            with closing(sqlite3.connect(library)) as db, db:
                songs = db.execute("SELECT id, path, filename FROM Track ORDER BY id").fetchall()
                files = {}
                for i, name in enumerate(("good-1", "good-2")):
                    db.execute("UPDATE Track SET title=? WHERE id=?", (name, songs[i][0]))
                    files[name] = songs[i][2]
                src = songs[-1]
                path = f"{src[1].rsplit('/', 1)[0]}/case{Path(src[1]).suffix}"
                shutil.copyfile(library.parent.parent / src[1], library.parent.parent / path)
            (twin.WORK / "drives" / "damaged.files.json").write_text(json.dumps({**files, "case": Path(path).name, "path": path, "from": src[0]}))
            made = pristine.with_suffix(".new")
            made.unlink(missing_ok=True)
            subprocess.run(["truncate", "-s", "1G", str(made)], check=True)
            subprocess.run(["mkfs.exfat", "-L", VOLUME, str(made)], check=True, stdout=subprocess.DEVNULL)
            mnt.mkdir(exist_ok=True)
            subprocess.run(["mount", "-o", "loop", str(made), str(mnt)], check=True)
            try:
                shutil.copytree(content, mnt, dirs_exist_ok=True, copy_function=shutil.copyfile)
            finally:
                subprocess.run(["umount", str(mnt)], check=True)
            shutil.rmtree(content)
            made.rename(pristine)
        return pristine

    def make_card(self) -> Path:
        image = twin.WORK / "drives" / f"{VOLUME}.img"
        pristine = self.filled()
        image.unlink(missing_ok=True)  # a new file: what an earlier run's lazy unmount still writes goes to the old one
        subprocess.run(["cp", "--sparse=always", str(pristine), str(image)], check=True)
        (image.parent / "card").write_text(f"{self.args.card}-{self.args.fs}.pristine")
        if self.case:
            mnt = twin.WORK / "fill"
            mnt.mkdir(exist_ok=True)
            subprocess.run(["mount", "-o", "loop", str(image), str(mnt)], check=True)
            try:
                for name in sorted(self.names, key=list(CASES).index) if self.together else [self.case]:  # Engine refuses an id below one it has had
                    self.add_case(mnt, name)
                self.filled_library = twin.WORK / "out" / "card-went-in.db"
                shutil.copyfile(mnt / "Engine Library/Database2/m.db", self.filled_library)
            finally:
                subprocess.run(["umount", str(mnt)], check=True)
        return image

    def add_case(self, card: Path, name: str) -> None:
        files = json.loads((twin.WORK / "drives" / "damaged.files.json").read_text())
        number = 1000 + list(CASES).index(name)  # an id of its own: nothing Engine kept of the card before fits it
        library = card / "Engine Library/Database2/m.db"
        if self.together:  # every row needs a file of its own
            path = f"{files['path'].rsplit('/', 1)[0]}/{self.file_of(name)}"
            shutil.copyfile(library.parent.parent / files["path"], library.parent.parent / path)
        else:
            path = files["path"]
        with closing(sqlite3.connect(library)) as db, db:
            db.row_factory = sqlite3.Row
            src = db.execute("SELECT * FROM Track WHERE id=?", (files["from"],)).fetchone()
            row = {k: src[k] for k in src.keys()}
            row.update(id=number, path=path, filename=self.file_of(name), title=name, originTrackId=number)
            db.execute(f"INSERT INTO Track ({','.join(row)}) VALUES ({','.join('?' * len(row))})", list(row.values()))
            have = db.execute("SELECT * FROM PerformanceData WHERE trackId=?", (files["from"],)).fetchone()
            values = {k: have[k] for k in have.keys() if k != "trackId"}
            column, change = CASES[name]
            values[column] = change(values[column])
            db.execute(f"UPDATE PerformanceData SET {','.join(k + '=?' for k in values)} WHERE trackId=?", [*values.values(), number])

    def file_of(self, name: str) -> str:
        files = json.loads((twin.WORK / "drives" / "damaged.files.json").read_text())
        if self.together and name in CASES:
            return name + Path(files["case"]).suffix
        return files[name if name in files else "case"]

    # --- the Engine -------------------------------------------------------------------------------------------------

    def alive(self) -> bool:
        return bool(self.engine())

    def guard(self) -> str:
        f = twin.WORK / SIDE / "tmp/heap-guard.txt"
        return f.read_text(errors="replace") if f.is_file() else ""

    def crash_line(self) -> str:
        f = twin.WORK / SIDE / "tmp/uimk.log"
        lines = [ln for ln in f.read_text(errors="replace").splitlines() if ln.startswith("UIMK CRASH")] if f.is_file() else []
        log = self.engine_log()
        said = re.findall(r"(terminate called[^\n]*|what\(\):[^\n]*|free\(\)[^\n]*|corrupted size[^\n]*|malloc\(\)[^\n]*|Segmentation[^\n]*)", log)
        return " ".join(" ".join([*(lines[-1:]), *said[-3:]]).split())[:600] or " ".join(log[-300:].split())

    def fresh(self) -> None:
        for f in ("heap-guard.txt", "uimk.log"):
            (twin.WORK / SIDE / "tmp" / f).unlink(missing_ok=True)

    def stop_unit(self) -> None:
        """Everything of the unit that runs, and the card out."""
        try:
            self.tell("pull")
        except subprocess.CalledProcessError:
            self.in_ns("umount", "-l", str(twin.WORK / SIDE / "root/media" / VOLUME), check=False)
        time.sleep(0.5)
        self.stop()
        subprocess.run(["pkill", "-f", f"[-]-drive-service {twin.WORK}/{SIDE}/root "], check=False)
        self.in_ns("umount", "-l", str(twin.WORK / SIDE / "root/media" / VOLUME), check=False)
        self.in_ns("rm", "-rf", str(twin.WORK / SIDE / "data/inMusicTempFiles"), check=False)
        for p in (twin.WORK / SIDE / "data").glob("AppDataUser"):
            shutil.rmtree(p, ignore_errors=True)

    def restart(self) -> None:
        self.stop_unit()
        self.fresh()
        self.service(self.make_card())
        self.begin()
        self.dirty = False

    def swap(self) -> None:
        """The card out, the next one in; the unit keeps running unless the last step left it unwell."""
        if self.together and self.mounted() and not self.dirty and self.alive():
            return
        if self.dirty or not self.alive():
            self.restart()
        else:
            self.unload()
            self.tell("pull")
            wait_for(lambda: not self.mounted(), timeout=30, label="the card is out")
            time.sleep(0.5)
            self.make_card()
        self.tell("plug")
        wait_for(self.mounted, timeout=60, interval=0.2, label="the card is in")

    def rows(self) -> int:
        with closing(sqlite3.connect(f"file:{self.demo()}/Engine Library/Database2/m.db?mode=ro&immutable=1", uri=True)) as db:
            return db.execute("SELECT count(*) FROM Track").fetchone()[0] + (len(self.names) if self.together else bool(self.case))

    def walk(self, name: str) -> None:
        for again in range(4):  # an analysis that ends fills the list anew, and a walk across that misses a row
            self.where = {}
            self.walk_once()
            if name in self.where:
                return
            time.sleep(1.5)
        # A song that was analysed anew takes its title from its file again: it is not looked for after its own turn.
        raise AssertionError(f"not in the list: {name} of {sorted(self.where)}")

    def walk_once(self) -> None:
        for at in range(self.rows()):
            twin.ev(SIDE, f"root.rtTr('/GUI/ShowBrowseView').state = true; root.rtTr('/Client/Librarian/Collection/CurrentIndex').unnormalized = {at}; 'walk'")
            title = wait_for(lambda: twin.evj(SIDE, TITLE % at) not in ("", "undefined") and twin.evj(SIDE, TITLE % at), timeout=20, interval=0.2, label=f"the title of row {at}")
            self.where[title] = at

    def row_of(self, name: str) -> list:
        """Where the song stands in the list. Engine upgrades a card's library when it goes in and fills the list anew; then the drive is
        picked again, as a DJ does."""
        if self.together and name in CASES:
            # The list only holds the rows near the current one: it is walked once, and every title's row noted.
            if name not in self.where or twin.evj(SIDE, TITLE % self.where[name]) != name:
                self.walk(name)
            return [self.where[name], "Collection"]
        for tap in range(3):
            try:
                return wait_for(lambda: twin.evj(SIDE, FIND % name), timeout=8, interval=0.3, label=f"the row {name}")
            except (AssertionError, TimeoutError):
                if not self.alive():
                    raise
                print(f"     no row {name} (tap {tap + 1}): {json.dumps(browse_rows(SIDE))[:600]}; {json.dumps(list_sources(SIDE))[:400]}", flush=True)
                self.select(VOLUME, self.rows())
        return wait_for(lambda: twin.evj(SIDE, FIND % name), timeout=8, interval=0.3, label=f"the row {name}")

    def highlight(self, name: str) -> None:
        at, who = self.row_of(name)
        twin.ev(SIDE, f"root.rtTr('/GUI/ShowBrowseView').state = true; root.rtTr('/Client/Librarian/{who}/CurrentIndex').unnormalized = {at}; 'at'")

    def on_deck(self, deck: int, name: str) -> bool:
        d = self.state()["decks"][deck - 1]
        return bool(d[0]) and squeeze(d[4]) == squeeze(self.file_of(name))

    def load_row(self, name: str, deck: int) -> None:
        self.highlight(name)
        time.sleep(0.3)
        self.press(f"/Client/Librarian/LoadToDeck{deck}")
        wait_for(lambda: self.on_deck(deck, name), timeout=30, interval=0.3, label=f"{name} on deck {deck}")

    # --- one song ---------------------------------------------------------------------------------------------------

    def look(self, got: dict, step: str, seen: int) -> int:
        """What the guard and the process say after a step."""
        report = self.guard()
        if len(report) > seen:
            new = report[seen:]
            got.setdefault("damage", []).append({"step": step, "what": re.findall(r"HEAP-GUARD [^\n]*", new)[:3],
                                                 "by": re.findall(r"asked for by: [^\n]*", new)[:2], "bytes": len(new)})
        if not self.alive() and "crash" not in got:
            got["crash"] = {"step": step, "how": self.crash_line()}
        return len(report)

    def song(self, name: str) -> dict:
        got: dict = {"case": name}
        self.case = name
        seen, step = 0, "insert"
        try:
            self.swap()
            seen = len(self.guard())
            step = "list"  # the list shows the rows of the card, and Engine reads them
            twin.ev(SIDE, f"root.rtTr('/Engine/Deck{self.spare}/Play').state = false; 'stop'")
            if not (self.together and self.where):
                self.select(VOLUME, self.rows())
            self.load_row("good-2", self.spare)
            twin.ev(SIDE, f"root.rtTr('/Engine/Deck{self.spare}/Play').state = true; 'play'")
            self.highlight(name)
            time.sleep(2.5)
            seen = self.look(got, "list", seen)
            loads = []
            for i in range(self.rounds):
                if "crash" in got:
                    break
                step = "load"
                before = self.state()["decks"][self.spare - 1]
                if i == 0 or not loads[-1][0]:  # LOAD again with the cursor where it is, as a DJ does
                    self.highlight(name)
                    time.sleep(0.2)
                self.press("/Client/Librarian/LoadToDeck1")
                try:
                    wait_for(lambda: not self.alive() or self.on_deck(1, name), timeout=15, interval=0.3, label="on the deck")
                except (AssertionError, TimeoutError, RuntimeError):
                    pass
                seen = self.look(got, "load", seen)
                time.sleep(2.6 if i == 0 else 1.0)
                seen = self.look(got, "after", seen)
                if "crash" in got:
                    break
                d, other = self.state()["decks"][0], self.state()["decks"][self.spare - 1]
                loads.append([self.on_deck(1, name), bool(d[2])])
                if i == 0:  # and it plays: after how many seconds its place moves; PLAY is pressed again as a DJ would
                    at, start, got["plays_after_s"], pressed = self.state()["decks"][0][3], time.time(), None, 0.0
                    while got["plays_after_s"] is None and time.time() < start + 30 and self.alive():
                        if time.time() > pressed + 6:
                            pressed = time.time()
                            twin.ev(SIDE, "root.rtTr('/Engine/Deck1/Play').state = false; root.rtTr('/Engine/Deck1/Play').state = true; 'play'")
                        time.sleep(0.4)
                        if self.state()["decks"][0][3] != at:
                            got["plays_after_s"] = round(time.time() - start, 1)
                    if got["plays_after_s"] is None:
                        got["deck_state"] = self.state()["decks"][0]
                    time.sleep(3.0)
                    got["tempo"] = twin.evj(SIDE, DECK)
                    twin.ev(SIDE, "root.rtTr('/Engine/Deck1/Play').state = false; 'stop'")
                if not (other[1] and other[3] != before[3]):
                    got["other"] = f"stands after load {i + 1}: {other}"
                if i + 1 < self.rounds:
                    self.press("/Engine/Deck1/Unload")
                    time.sleep(0.4)
            if loads:
                got["loads"], got["on_deck"], got["analysed"] = len(loads), sum(x[0] for x in loads), sum(x[1] for x in loads)
        except (AssertionError, TimeoutError, RuntimeError, subprocess.CalledProcessError) as e:
            self.look(got, step, seen)
            if "crash" not in got:
                got["error"] = f"{step}: {type(e).__name__}: {str(e)[:300]}"
        self.dirty = "crash" in got or "damage" in got or "error" in got
        return got

    def library(self) -> dict:
        """What became of the fields on the card: for every row, the columns that are no longer what the card went in with."""
        with closing(sqlite3.connect(f"file:{self.filled_library}?mode=ro", uri=True)) as was:
            was.row_factory = sqlite3.Row
            before = {r["trackId"]: dict(r) for r in was.execute("SELECT * FROM PerformanceData")}
            rows = {r["id"]: dict(r) for r in was.execute("SELECT * FROM Track")}
        self.unload()
        self.tell("pull")
        wait_for(lambda: not self.mounted(), timeout=30, label="the card is out")
        mnt, copy = twin.WORK / "fill", twin.WORK / "out" / "card-came-out.img"
        subprocess.run(["cp", "--sparse=always", str(twin.WORK / "drives" / f"{VOLUME}.img"), str(copy)], check=True)  # the unit may still hold the card itself
        subprocess.run(["mount", "-o", "loop,ro", str(copy), str(mnt)], check=True)
        try:
            with closing(sqlite3.connect(f"file:{mnt}/Engine Library/Database2/m.db?mode=ro&immutable=1", uri=True)) as db:
                db.row_factory = sqlite3.Row
                after = {r["trackId"]: dict(r) for r in db.execute("SELECT * FROM PerformanceData")}
                now = {r["id"]: dict(r) for r in db.execute("SELECT * FROM Track")}
        finally:
            subprocess.run(["umount", str(mnt)], check=True)
            copy.unlink(missing_ok=True)
        out = {}
        for i, row in rows.items():
            columns = [k for k, v in before.get(i, {}).items() if after.get(i, {}).get(k) != v]
            fields = [k for k, v in row.items() if now.get(i, {}).get(k) != v]
            if columns or fields:
                out[row["title"]] = {"PerformanceData": columns, "Track": fields, **({"title now": now[i]["title"]} if "title" in fields else {})}
        return out

    def run(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        self.sizes = {}
        # A player with our screens shows the linked one on its second deck: its own are 1 and 3.
        self.spare = 3 if twin.BOARD in ("JP07", "JP13") and self.who == "ours" else 2
        self.decks, self.other = (1, self.spare), 1
        self.songs = []
        self.dirty = False
        self.names = self.names or list(CASES)
        names = self.names
        self.up()
        results = []
        out = twin.WORK / "out" / f"damaged-{self.who}.jsonl"
        with out.open("a") as keep:
            for name in names:
                got = {"who": self.who, "board": twin.BOARD, **self.song(name)}
                results.append(got)
                print(json.dumps(got), flush=True)
                keep.write(json.dumps(got) + "\n")
                keep.flush()
                if self.dirty:
                    (twin.WORK / "out" / f"guard-{self.who}-{name}.txt").write_text(self.guard())
                    shutil.copy2(twin.WORK / SIDE / "logs/engine.log", twin.WORK / "out" / f"engine-{self.who}-{name}.log")
        if self.together and not self.dirty:
            changed = self.library()
            print(json.dumps({"library rows Engine or we changed": changed}), flush=True)
        bad = [r for r in results if "crash" in r or r.get("damage") or r.get("error") or r.get("other")]
        print(f"{'FAIL' if bad else 'PASS'} {self.who} {twin.BOARD}: {len(results)} songs, {sum('crash' in r for r in results)} crashes, "
              f"{sum(bool(r.get('damage')) for r in results)} with damaged memory, {sum(bool(r.get('error')) for r in results)} other errors; "
              f"{[r['case'] for r in bad]}", flush=True)
        return 1 if bad else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--who", choices=("official", "ours"), required=True)
    ap.add_argument("--cases", default="", help="names, comma-separated (all)")
    ap.add_argument("--rounds", type=int, default=1)
    ap.add_argument("--together", action="store_true", help="all the damaged songs on one card")
    ap.add_argument("--demo", default="", help="a folder DemoDevice of a model's software with analysed songs")
    ap.add_argument("--reuse", action="store_true")
    ap.add_argument("--no-guard", action="store_true", help="without heap-guard.c (for times)")
    a = ap.parse_args()
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    # A damaged count makes a 64-bit Engine ask for tens of gigabytes, and the host's kernel then ends processes: nothing this starts
    # may have more than 8 GB of data memory. Engine runs in less than 3.
    resource.setrlimit(resource.RLIMIT_DATA, (8 << 30, 8 << 30))
    bin_ = twin.WORK / "bin"
    bin_.mkdir(parents=True, exist_ok=True)
    tools = [("heap-guard", "-O2 -shared -fPIC -fno-omit-frame-pointer", "-ldl -lpthread"),
             ("ui-monkey-log", "-O2 -shared -fPIC", "-ldl -lpthread")]
    for name, flags, libs in tools:
        twin.sh(f'{twin.CC} {flags} "{twin.REPO}/tools/az01-packer/{name}.c" -o "{bin_}/{name}.so" {libs}')
    (bin_ / "nothing.c").write_text("int beatguard_nothing;\n")
    twin.sh(f'{twin.CC} -shared -fPIC "{bin_}/nothing.c" -o "{bin_}/nothing.so"')
    preload = ["ui-monkey-log"] if a.no_guard else ["heap-guard", "ui-monkey-log"]
    os.environ["SHADOW_TWIN_PRELOAD"] = ":".join(f"{bin_}/{n}.so" for n in preload)
    os.environ["SHADOW_TWIN_ENV"] = "HEAP_GUARD_MAX=200 UIMONKEY_LOG=/tmp/uimk.log " + os.environ.get("SHADOW_TWIN_ENV", "")
    official = a.who == "official"
    args = argparse.Namespace(states="idle", times=1, first=0, loads=0, limit=6.0, seconds=30.0, fs="exfat", card="demo", demo=a.demo, slow_analyzer=1.0,
                              fresh=False, drive=[], same_name=False, pair=False, stock="screens" if official else "",
                              mount_hook=str(bin_ / "nothing.so") if official else "", engine_env="", up=False, attach=False, restart=False,
                              reuse=a.reuse, style="3band")
    b = Damaged(args)
    b.who, b.rounds, b.names, b.together = a.who, a.rounds, [n for n in a.cases.split(",") if n], a.together
    try:
        return b.run()
    finally:
        for f in (twin.WORK / "drives.log", twin.WORK / SIDE / "logs/engine.log", twin.WORK / SIDE / "logs/stream-sync.log", twin.WORK / SIDE / "tmp/heap-guard.txt"):
            if f.is_file():
                shutil.copy2(f, twin.WORK / "out" / f"last-{a.who}-{f.name}")
        twin.cmd_down(argparse.Namespace(clean=False, purge=False))


if __name__ == "__main__":
    sys.exit(main())
