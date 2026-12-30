#!/usr/bin/env python3
"""What has the DJ on the card after the mains were pulled, at every single write? (case 1 of the library matrix)

    SHADOW_TWIN_WORK=... python3 tools/shadow-twin/check_eject.py --up            one player, kept running
    ... check_power_cut.py seed                  a card with analysed songs, cues, loops, stars, comments, a playlist and a verified copy
    ... check_power_cut.py record <situation>    the real Engine and the real mount hook; the card lies behind dm-log-writes
    ... check_power_cut.py cuts <situation>      every write of the log: the card as it was then, into a fresh insertion, row by row
    ... check_power_cut.py engine <situation>    a seeded sample of those cards into a fresh real Engine

Situations: engine (1d: the DJ plays, sets cues, gives a star, makes a playlist), rbnew and rbupdate (1c: rb-bridge converts a
rekordbox stick, the first time and as an update), copy (1e: the verified copy is being written), queued (1a: an insertion with
edits of the Web Console waiting), restore (1b: an insertion of a damaged library).

The card after a cut is the card before plus the log's writes up to one point: all of them, not moments picked by a clock. A write of
several sectors is also cut in two. --drop adds the card that persisted a later write and lost an earlier one since the last flush."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import random
import re
import shutil
import sqlite3
import struct
import subprocess
import sys
import threading
import time
import zlib
from collections import Counter
from contextlib import closing, suppress
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import check_eject as ce  # noqa: E402
import cutlog  # noqa: E402
import rb_stick  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import browse_rows, list_sources  # noqa: E402
from check_rb_no_reanalysis import Bench  # noqa: E402

A = ce.SIDE
DB = "Engine Library/Database2"
MEDIA = ("Contents", "Music", "PIONEER")
TRACK_FIELDS = ("title", "artist", "rating", "comment", "genre", "label", "bpm", "bpmAnalyzed", "key", "isAnalyzed")
BLOBS = ("trackData", "beatData", "quickCues", "loops", "overviewWaveFormData")


def sh(*cmd: str, check: bool = True, **kw) -> subprocess.CompletedProcess:
    return subprocess.run(list(cmd), check=check, capture_output=True, text=True, **kw)


def sha(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()[:16]


class mounted:
    def __init__(self, image: Path, at: Path, options: str = "loop"):
        self.image, self.at, self.options = image, at, options

    def __enter__(self) -> Path:
        self.at.mkdir(parents=True, exist_ok=True)
        sh("mount", "-o", self.options, str(self.image), str(self.at))
        return self.at

    def __exit__(self, *_):
        for _try in range(100):
            if not sh("umount", str(self.at), check=False).returncode:
                return
            time.sleep(0.1)
        raise RuntimeError(f"{self.at} stays mounted")


# --- what is on a card -------------------------------------------------------------------------------------------

def chain(rows: list[tuple[int, int, object]]) -> tuple[list, str]:
    """The order of Engine's linked lists: (id, next id, value); 0 ends one."""
    nexts = {i: n for i, n, _ in rows}
    values = {i: v for i, _, v in rows}
    heads = [i for i in nexts if i not in set(nexts.values())]
    out, seen = [], set()
    if len(heads) == 1:
        at = heads[0]
        while at in values and at not in seen:
            seen.add(at)
            out.append(values[at])
            at = nexts[at]
    broken = "" if len(out) == len(rows) else f"chain of {len(rows)} rows gives {len(out)}"
    return out if not broken else sorted(map(str, values.values())), broken


def readable(field: str, b: bytes | None) -> bool:
    """A song's data as Engine stores it: qCompress (length, zlib); the saved loops as they are."""
    if not b:
        return True
    if field == "loops":
        try:
            count, at = struct.unpack_from("<Q", b)[0], 8
            for _ in range(count):
                at += 1 + b[at] + 8 + 8 + 1 + 1 + 4
            return count <= 64 and at == len(b)
        except (struct.error, IndexError):
            return False
    try:
        return len(zlib.decompress(b[4:])) == int.from_bytes(b[:4], "big")
    except zlib.error:
        return False


def library_state(mnt: Path) -> dict:
    """Everything a DJ made, by name. Read and write, so that a journal is rolled back as Engine would."""
    out: dict = {"fields": {}, "problems": [], "songs": None}
    for name in ("m.db", "hm.db", "sm.db", "stm.db"):
        p = mnt / DB / name
        if not p.is_file():
            out["problems"].append(f"{name} is missing")
            continue
        try:
            with closing(sqlite3.connect(p, timeout=5)) as db:
                db.text_factory = lambda b: b.decode("utf-8", "replace")
                got = [r[0] for r in db.execute("PRAGMA integrity_check")]
                if got != ["ok"]:
                    out["problems"].append(f"{name}: {got[:3]}")
                if name == "m.db":
                    state_of_main(db, out)
                elif name == "hm.db":
                    out["fields"]["history lists"] = db.execute("SELECT count(*) FROM Historylist").fetchone()[0]
                    out["fields"]["history entries"] = db.execute("SELECT count(*) FROM HistorylistEntity").fetchone()[0]
        except sqlite3.Error as e:
            out["problems"].append(f"{name}: {type(e).__name__}: {e}")
    return out


def pads(blob: bytes | None) -> list:
    """The hot cue pads that are set, by position: the same cue written by another program is the same cue."""
    try:
        raw, at, got = zlib.decompress(blob[4:]), 8, []
        for pad in range(struct.unpack_from(">Q", raw)[0]):
            at += 1 + raw[at]
            pos = struct.unpack_from(">d", raw, at)[0]
            at += 12
            if pos != -1:
                got.append([pad + 1, round(pos)])
        return got
    except (zlib.error, struct.error, IndexError, TypeError):
        return []


def state_of_main(db, out: dict) -> None:
    ids = {}
    for row in db.execute(f"SELECT id, path, {', '.join(TRACK_FIELDS)} FROM Track"):
        tid, path = row[0], str(row[1]).removeprefix("../")
        ids[tid] = path
        for field, value in zip(TRACK_FIELDS, row[2:]):
            out["fields"][f"{path} {field}"] = value
    out["songs"] = len(ids)
    for row in db.execute(f"SELECT trackId, {', '.join(BLOBS)} FROM PerformanceData"):
        if row[0] in ids:
            out["fields"][f"{ids[row[0]]} pads"] = pads(row[3])
            for field, value in zip(BLOBS, row[1:]):
                out["fields"][f"{ids[row[0]]} {field}"] = None if value is None else sha(bytes(value))
                if value is not None and not readable(field, bytes(value)):
                    out["problems"].append(f"{field} unreadable: {ids[row[0]]}")
    lists = {i: (t, p, n) for i, t, p, n in db.execute("SELECT id, title, parentListId, nextListId FROM Playlist")}
    for i, (title, parent, _) in lists.items():
        entries, broken = chain([(e, n, ids.get(t, f"track {t}")) for e, t, n in db.execute("SELECT id, trackId, nextEntityId FROM PlaylistEntity WHERE listId=?", (i,))])
        if broken:
            out["problems"].append(f"playlist {title}: {broken}")
        name = f"playlist {lists[parent][0] + '/' if parent in lists else ''}{title}"
        out["fields"][name] = entries
    out["fields"]["prepare list"] = [ids.get(t, f"track {t}") for t, in db.execute("SELECT trackId FROM PreparelistEntity ORDER BY trackId")]
    # Halves of a change that integrity_check does not see.
    own = db.execute("SELECT uuid FROM Information").fetchone()
    lost = db.execute("SELECT count(*) FROM PlaylistEntity WHERE databaseUuid=? AND trackId NOT IN (SELECT id FROM Track)", (own[0] if own else "",)).fetchone()[0]
    if lost:
        out["problems"].append(f"{lost} playlist entries without a song")
    lost = db.execute("SELECT count(*) FROM PlaylistEntity WHERE listId NOT IN (SELECT id FROM Playlist)").fetchone()[0]
    if lost:
        out["problems"].append(f"{lost} playlist entries without a list")
    lost = db.execute("SELECT count(*) FROM PerformanceData WHERE trackId NOT IN (SELECT id FROM Track)").fetchone()[0]
    if lost:
        out["problems"].append(f"{lost} performance rows without a song")


def state_of_mounted(seen: Path) -> dict:
    """The library of a card that is mounted in the player, seen through /proc/PID/root. SQLite follows that link back to the host, where
    nothing is mounted, so the database files and their journals are copied out and read there (a journal rolls back as on a unit)."""
    out = twin.WORK / "look"
    shutil.rmtree(out, ignore_errors=True)
    (out / DB).mkdir(parents=True)
    for f in (seen / DB).iterdir() if (seen / DB).is_dir() else []:
        if f.is_file() and ".db" in f.name:
            shutil.copyfile(f, out / DB / f.name)
    return library_state(out)


def media_hashes(mnt: Path) -> dict[str, str]:
    out = {}
    for top in MEDIA:
        for f in sorted((mnt / top).rglob("*")) if (mnt / top).is_dir() else []:
            if f.is_file():
                out[str(f.relative_to(mnt))] = sha(f.read_bytes())
    return out


def backup_state(mnt: Path) -> str:
    d = mnt / ".enginex-backup/db"
    return ",".join(f"{f.name}:{f.stat().st_size}" for f in sorted(d.iterdir())) if d.is_dir() else ""


# --- the player --------------------------------------------------------------------------------------------------

class Player:
    def __init__(self, seconds: float = 60.0):
        args = argparse.Namespace(card="kinds", demo="", fs="exfat", drive=[], seconds=seconds, stock="", same_name=False, pair=False, mount_hook="",
                                  engine_env="", states="", loads=0, fresh=False)
        self.b = ce.Eject(args)
        self.b.build = twin.prepare_build_source(local=True)
        self.b.sizes = {}
        self.b.decks, self.b.other = (1, 3), 2
        self.b.songs = self.b.songs_of_card()
        self.card = twin.WORK / "drives" / f"{ce.VOLUME}.img"

    def engine_runs(self) -> bool:
        return bool(self.b.engine())

    def fresh(self) -> None:
        """A player that has never seen the card: Engine and our service start anew, nothing of an earlier run on /data."""
        with suppress(Exception):
            self.pull()
        Bench.stop(argparse.Namespace(instant=set(), counted={}, results=[]))
        data = twin.WORK / A / "data"
        keep = {"ui"}
        for p in (data / "AppDataUser", data / "inMusicTempFiles", data / ".config"):
            self.b.in_ns("rm", "-rf", str(p))
        for p in (data / "enginex").iterdir():
            if p.name not in keep:
                self.b.in_ns("rm", "-rf", str(p))
        self.b.in_ns("mkdir", "-p", str(data / "AppDataUser/AIR Music Technology/Engine/State"), str(data / "inMusicTempFiles"))
        self.b.begin()

    def pull(self) -> None:
        self.b.tell("pull")
        deadline = time.time() + 30
        while self.b.mounted() and time.time() < deadline:
            time.sleep(0.2)
        time.sleep(1.2)  # a pulled drive must not come back under its name within a second

    def give_card(self, image: Path) -> None:
        """A file of its own each time: what was pulled is written to until Engine has closed its last file on it."""
        next_ = self.card.with_suffix(".next")
        sh("cp", "--sparse=always", str(image), str(next_))
        next_.rename(self.card)

    def eject(self) -> None:
        """As the DJ does it: the decks are stopped and empty, then Eject."""
        self.b.unload()
        got = self.b.eject()
        if not got["went"]:
            raise AssertionError(f"Eject failed: {got}")
        time.sleep(1.5)

    def cue(self, deck: int, pad: int, at: int) -> None:
        twin.ev(A, f"Planck.getProperty('/Engine/Deck{deck}/Track/QuickCue{pad}SetPosition').translator.value = {at}; 'cue'")

    def star(self, deck: int, rating: int) -> None:
        got = twin.evj(A, f"(() => {{ const c = PlanckGUI.views.trackInfoViewController; c.openTrackInfoForDeckId({deck}); return JSON.stringify([c.ratingEditable, c.song]) }})()")
        time.sleep(0.6)
        twin.ev(A, f"const c = PlanckGUI.views.trackInfoViewController; c.currentRating = {rating}; c.ratingToStore = {rating}; c.ratingUpdated = true; "
                   "c.handleRatingUpdate(); c.closeTrackInfo(); 'star'")
        assert got[0], f"the rating of deck {deck} cannot be edited: {got}"

    def playlist(self, name: str) -> None:
        twin.ev(A, f"const c = Planck.librarianController.craylistController; c.createList(c.rootModelIndex, '{name}'); 'list'")

    def playlist_add(self, name: str, songs: list[int]) -> None:
        ids = twin.evj(A, """(() => { const lc = Planck.librarianController, cm = lc.currentCollectionController.collectionModel, out = {};
 for (let row = 0; row < cm.rowCount(); row++) { const at = cm.index(row, 0); for (let r = 256; r < 420; r++) { let v; try { v = cm.data(at, r) } catch (e) { continue }
  if (!/^[0-9]+$/.test(String(v)) || String(v) === '0') continue; const u = String(lc.collectionController.getTrackUrisFromUniversalIds([v]) || '');
  if (u.indexOf('/Matrix/') < 0) continue; const f = u.split('?')[0]; out[decodeURIComponent(f.slice(f.lastIndexOf('/') + 1))] = String(v); break } }
 return JSON.stringify(out) })()""")
        wanted = [ids[Path(self.b.songs[i][1]).name] for i in songs]
        got = twin.ev(A, """const c = Planck.librarianController.craylistController, m = c.listModel;
 let hit = null; const walk = p => { for (let i = 0; i < m.rowCount(p); i++) { const x = m.index(i, 0, p); if (String(m.data(x, 0)) === '%s') hit = x; walk(x) } };
 walk(c.rootModelIndex); if (hit) c.addTracksToList(hit, %s); hit ? 'added' : 'no list'""" % (name, json.dumps(wanted)))
        assert "added" in got, f"no list {name}: {got}"

    def analysed(self, deck: int) -> None:
        ce.wait_for(lambda: self.b.state()["decks"][deck - 1][2], timeout=60, interval=0.3, label=f"the song on deck {deck} is analysed")

    def web(self, path: str, body: dict) -> str:
        return self.b.ask("POST", path, body)

    def live_state(self) -> dict:
        """The library as it reads now, while Engine has it open."""
        return state_of_mounted(Path(f"/proc/{twin.init_pid_of(A)}/root{twin.WORK / A / 'root/media' / ce.VOLUME}"))


# --- the seeded card ---------------------------------------------------------------------------------------------

def loops_blob(slots: dict[int, tuple[float, float, str]]) -> bytes:
    """Engine's saved loops: eight slots of label, start, end, two marks and a colour, little endian, not compressed."""
    out = struct.pack("<Q", 8)
    for i in range(8):
        start, end, label = slots.get(i, (-1.0, -1.0, ""))
        out += struct.pack("<B", len(label)) + label.encode() + struct.pack("<ddBB", start, end, i in slots, i in slots)
        out += bytes([255, 30, 136, 229]) if i in slots else bytes(4)
    return out


def seed(p: Player, power: Path) -> None:
    p.fresh()
    p.b.tell("pull")
    time.sleep(1.2)
    p.b.make_card()
    p.b.plug()
    # Songs 0..5 are analysed here; 6 and 7 stay as they came, so that loading them later writes.
    for k in range(3):
        p.b.load(2 * k, 1)
        p.b.load(2 * k + 1, 3)
        p.analysed(1)
        p.analysed(3)
        time.sleep(1.5)
        for deck, song in ((1, 2 * k), (3, 2 * k + 1)):
            p.cue(deck, 1, 44100 * (2 + song))
            p.cue(deck, 3, 44100 * (10 + song))
        time.sleep(1.0)
    p.playlist("Warm up")
    time.sleep(1.5)
    p.playlist_add("Warm up", [0, 1, 2, 3])
    time.sleep(2)
    p.eject()
    with mounted(p.card, power / "mnt") as mnt:
        with closing(sqlite3.connect(mnt / DB / "m.db")) as db, db:
            for n, (tid,) in enumerate(db.execute("SELECT id FROM Track ORDER BY id").fetchall()):
                if n > 5:
                    continue
                db.execute("UPDATE Track SET comment=?, rating=? WHERE id=?", (f"seed comment of song {n}", 20 * (n % 5 + 1), tid))
                db.execute("UPDATE PerformanceData SET loops=? WHERE trackId=?", (loops_blob({0: (88200.0 * (n + 1), 88200.0 * (n + 1) + 88200.0, f"loop {n}")}), tid))
    p.pull()
    p.b.plug()  # our service looks at the library and keeps its verified copy of it
    time.sleep(3)
    p.eject()
    sh("cp", "--sparse=always", str(p.card), str(power / "seed.img"))
    with mounted(power / "seed.img", power / "mnt") as mnt:
        state = library_state(mnt)
        print(json.dumps({"songs": state["songs"], "problems": state["problems"], "backup": backup_state(mnt)}))
        print(json.dumps({k: v for k, v in state["fields"].items() if "one.m4a" in k or k.startswith("playlist")}))


# --- recording ---------------------------------------------------------------------------------------------------

class Recording:
    """The card behind dm-log-writes: every write and flush that reaches it goes into the log, with marks of the bench between."""

    def __init__(self, run: Path, start: Path, player: "Player"):
        self.player = player
        self.run, self.name = run, f"libsafe-cut-{os.getpid()}"
        run.mkdir(parents=True, exist_ok=True)
        sh("cp", "--sparse=always", str(start), str(run / "start.img"))
        sh("cp", "--sparse=always", str(start), str(run / "data.img"))
        (run / "log.bin").unlink(missing_ok=True)
        sh("truncate", "-s", "768M", str(run / "log.bin"))
        self.t0 = 0.0
        self.stop = threading.Event()

    def __enter__(self):
        self.data = sh("losetup", "-f", "--show", str(self.run / "data.img")).stdout.strip()
        self.log = sh("losetup", "-f", "--show", str(self.run / "log.bin")).stdout.strip()
        size = sh("blockdev", "--getsz", self.data).stdout.strip()
        sh("dmsetup", "create", self.name, "--table", f"0 {size} log-writes {self.data} {self.log}")
        self.t0 = time.time()
        threading.Thread(target=self.tick, daemon=True).start()
        return self

    def written(self) -> int:
        return int(Path(f"/sys/dev/block/{os.major(os.stat(f'/dev/mapper/{self.name}').st_rdev)}:{os.minor(os.stat(f'/dev/mapper/{self.name}').st_rdev)}/stat").read_text().split()[6])

    def quiet(self, seconds: float = 6.0, most: float = 90.0) -> None:
        """Until nothing was written for that long (rb-bridge and Engine go on after the list is there)."""
        end, last, since = time.time() + most, self.written(), time.time()
        while time.time() < end and time.time() - since < seconds:
            time.sleep(0.5)
            now = self.written()
            if now != last:
                last, since = now, time.time()

    def mark(self, what: str) -> None:
        sh("dmsetup", "message", self.name, "0", "mark", f"{time.time() - self.t0:.1f}:{what.replace(' ', '_')}")  # one word

    def tick(self) -> None:
        while not self.stop.wait(1.0):
            with suppress(subprocess.CalledProcessError):
                self.mark("tick")

    def give(self, card: Path) -> None:
        link = card.with_suffix(".next")
        link.unlink(missing_ok=True)
        link.symlink_to(f"/dev/mapper/{self.name}")
        link.rename(card)

    def __exit__(self, kind, *_):
        self.stop.set()
        time.sleep(1.2)
        if kind:  # the card is still in: pull it, so that the device can go and the run's own error is what is told
            with suppress(Exception):
                self.player.pull()
        for _try in range(60):
            if not sh("dmsetup", "remove", self.name, check=False).returncode:
                break
            time.sleep(0.5)
        else:
            raise RuntimeError(f"{self.name} stays in use: {sh('dmsetup', 'info', self.name, check=False).stdout}")
        sh("losetup", "-d", self.data, check=False)
        sh("losetup", "-d", self.log, check=False)


def record(p: Player, power: Path, situation: str, run: Path, stock: str = "") -> None:
    start = power / "seed.img"
    p.b.args.stock = stock
    p.fresh()
    if situation in ("rbnew", "rbupdate", "rbengine"):
        start = rekordbox_card(p, power, situation)
    if situation in ("copy", "queued", "restore"):
        start = run.parent / f"{situation}-start.img"
        sh("cp", "--sparse=always", str(power / "seed.img"), str(start))
        with mounted(start, power / "mnt") as mnt:
            prepare_insertion(situation, mnt)
    run.mkdir(parents=True, exist_ok=True)
    look = run / "look.img"
    sh("cp", "--sparse=always", str(power / "seed.img" if situation == "restore" else start), str(look))  # reading rolls journals back: a copy
    with mounted(look, power / "mnt") as mnt:
        (run / "before.json").write_text(json.dumps({"state": library_state_if_any(mnt), "media": media_hashes(mnt), "backup": backup_state(mnt)}, indent=1))
    look.unlink()
    p.pull()
    steps: list = []
    with Recording(run, start, p) as rec:
        rec.give(p.card)
        rec.mark("insert")
        if situation in ("engine", "rbengine"):
            dj_set_of_edits(p, rec, steps, warm=situation == "engine")
        else:
            p.b.tell("plug")
            ce.wait_for(p.b.mounted, timeout=60, interval=0.2, label="the card is in")
            rec.mark("mounted")
            rec.quiet()
            p.b.select(ce.VOLUME, 9 if situation == "rbupdate" else 8)
            rec.mark("listed")
            rec.quiet()
        rec.mark("eject")
        p.eject()
        rec.mark("out")
    assert p.engine_runs(), "Engine ended during the recording"
    p.pull()
    look = run / "look.img"  # reading a library writes on the card (access times, a journal rolled back): a copy
    sh("cp", "--sparse=always", str(run / "data.img"), str(look))
    with mounted(look, power / "mnt") as mnt:
        (run / "after.json").write_text(json.dumps({"state": library_state(mnt), "media": media_hashes(mnt), "backup": backup_state(mnt)}, indent=1))
    look.unlink()
    (run / "steps.json").write_text(json.dumps(steps))
    shutil.copy2(twin.WORK / "drives.log", run / "drives.log")
    shutil.copy2(twin.WORK / A / "logs/engine.log", run / "engine.log")
    entries, _ = cutlog.read_log(run / "log.bin")
    writes = [e for e in entries if e.write]
    names = cutlog.names_of_writes(run / "start.img", run / "log.bin", run)
    (run / "names.json").write_text(json.dumps(names))
    print(f"recorded: {len(writes)} writes, {sum(e.size for e in writes)} bytes, {sum(1 for e in entries if e.flags & cutlog.FLUSH)} flushes, "
          f"{sum(1 for e in entries if e.flags & cutlog.FUA)} forced writes, marks {[e.mark for e in entries if e.mark and 'tick' not in e.mark]}")
    print("files written:", dict(Counter(names.values()).most_common(30)))


def library_state_if_any(mnt: Path) -> dict | None:
    if not (mnt / DB / "m.db").is_file():
        return None
    return library_state(mnt)


def prepare_insertion(situation: str, mnt: Path) -> None:
    d = mnt / DB
    with closing(sqlite3.connect(d / "m.db")) as db:
        tracks = db.execute("SELECT id, path FROM Track ORDER BY id").fetchall()
    if situation == "copy":
        # The library changed since the verified copy was made: this insertion writes a new one.
        with closing(sqlite3.connect(d / "m.db")) as db, db:
            db.execute("UPDATE Track SET comment='changed after the copy was made', rating=100 WHERE id=?", (tracks[1][0],))
    if situation in ("queued", "restore"):
        pending = {"trackMetadata": [{"trackId": tracks[0][0], "genre": "Queued genre", "comment": "queued comment from the Web Console", "label": "Queued label"},
                                     {"trackId": tracks[4][0], "genre": "House", "comment": "second queued comment", "label": ""}],
                   "hotCues": [{"trackId": tracks[0][0], "index": 5, "label": "queued", "color": "#43A047", "positionMs": 12345.0},
                               {"trackId": tracks[6][0], "index": 0, "label": "drop", "color": "#E53935", "positionMs": 2000.0}]}
        (d / "enginex-pending.json").write_text(json.dumps(pending, indent=2))
    if situation == "restore":
        with open(d / "m.db", "r+b") as f:
            f.truncate(5000)


def dj_set_of_edits(p: Player, rec: Recording, seen: list, warm: bool = True) -> None:
    """A few minutes of a DJ: insert, load, cue, star, a new song that Engine analyses, play, a new playlist, songs into it."""
    b = p.b
    b.plug()
    rec.mark("listed")
    time.sleep(2)
    steps = [
        ("load song 0", lambda: (b.load(0, 1), p.analysed(1))),
        ("cue pad 2", lambda: p.cue(1, 2, 44100 * 20)),
        ("cue pad 4", lambda: p.cue(1, 4, 44100 * 30)),
        ("star 5 on song 0", lambda: p.star(1, 100)),
        ("load new song 6", lambda: (b.load(6, 3), p.analysed(3))),
        ("cue pad 1 on new song", lambda: p.cue(3, 1, 44100 * 5)),
        ("play", lambda: (b.play(1), time.sleep(4), b.play(3))),
        ("new playlist", lambda: p.playlist("Peak")),
        ("songs into the playlist", lambda: p.playlist_add("Peak", [5, 6, 7])),
        ("load song 1", lambda: (b.load(1, 3), p.analysed(3))),
        ("star 4 on song 1", lambda: p.star(3, 80)),
        ("cue pad 6", lambda: p.cue(3, 6, 44100 * 40)),
        ("load new song 7", lambda: (b.play(1, False), b.load(7, 1), p.analysed(1))),
        *([("more songs into Warm up", lambda: p.playlist_add("Warm up", [4, 5]))] if warm else []),  # a rekordbox stick has no such list
    ]
    for what, do in steps:
        rec.mark(what)
        do()
        time.sleep(3)
        state = p.live_state()
        seen.append({"after": what, "fields": state["fields"], "songs": state["songs"], "problems": state["problems"]})
    rec.mark("edits done")
    rec.quiet(12)


def rekordbox_card(p: Player, power: Path, situation: str) -> Path:
    """rbnew: a stick as rekordbox writes it. rbupdate: the same stick after it was in the player once, the DJ set a cue there, and
    rekordbox exported again with one song more and another comment."""
    content = power / "rb-content"
    specs = [rb_stick.Spec(n, codec, bpm=120 + i, seconds=60, comment=f"rb comment {i}", rating=i % 5) for i, (n, codec) in enumerate(ce.SONGS)]
    image = power / "rbnew.img"
    if not image.is_file():
        shutil.rmtree(content, ignore_errors=True)
        rb_stick.write_stick(content, specs, "device")
        sh("truncate", "-s", "1G", str(image))
        sh("mkfs.exfat", "-L", ce.VOLUME, str(image))
        with mounted(image, power / "mnt") as mnt:
            shutil.copytree(content, mnt, dirs_exist_ok=True, copy_function=shutil.copyfile)
    if situation == "rbnew":
        return image
    if situation == "rbengine":  # the stick after its first conversion: the DJ plays from it
        made = power / "rbconv.img"
        if not made.is_file():
            p.pull()
            p.give_card(image)
            p.b.tell("plug")
            ce.wait_for(p.b.mounted, timeout=60, interval=0.2, label="the stick is in")
            time.sleep(6)
            p.b.select(ce.VOLUME, 8)
            p.eject()
            p.pull()
            sh("cp", "--sparse=always", str(p.card), str(made))
            p.fresh()
        return made
    updated = power / "rbupdate.img"
    if not updated.is_file():
        p.pull()
        p.give_card(image)
        p.b.tell("plug")
        ce.wait_for(p.b.mounted, timeout=60, interval=0.2, label="the stick is in")
        time.sleep(4)
        p.b.select(ce.VOLUME, 8)
        p.b.load(0, 1)
        p.analysed(1)
        time.sleep(2)
        p.cue(1, 5, 44100 * 25)
        time.sleep(3)
        p.eject()
        p.pull()
        sh("cp", "--sparse=always", str(p.card), str(updated))
        more = [rb_stick.Spec(n, codec, bpm=120 + i, seconds=60, comment=f"rb comment {i}" if i != 1 else "changed in rekordbox", rating=i % 5)
                for i, (n, codec) in enumerate(ce.SONGS)] + [rb_stick.Spec("nine", "mp3", bpm=130, seconds=60, comment="new song", rating=4)]
        shutil.rmtree(content, ignore_errors=True)
        rb_stick.write_stick(content, more, "device")
        with mounted(updated, power / "mnt") as mnt:
            shutil.rmtree(mnt / "PIONEER")
            shutil.copytree(content / "PIONEER", mnt / "PIONEER", copy_function=shutil.copyfile)
            shutil.copyfile(content / "Contents/Matrix/nine.mp3", mnt / "Contents/Matrix/nine.mp3")
        p.fresh()
    return updated


# --- the cuts ----------------------------------------------------------------------------------------------------

def insert_again(p: Player, image: Path, rekordbox: bool) -> tuple[dict, str]:
    """A player that has never seen the card takes it in as the mount hook does: the unit's own programs in the unit's root and on its own
    /data, rb-bridge for a rekordbox stick and then our service's look at the library."""
    at = twin.WORK / A / "root/media/CUT"
    seen = Path(f"/proc/{twin.init_pid_of(A)}/root{at}")
    p.b.in_ns("sh", "-c", f"mkdir -p '{at}' && cd '{twin.WORK / A}/data/enginex' && rm -rf rb-stage cut-ui && mkdir cut-ui")
    p.b.in_ns("mount", "-o", "loop,nosuid,nodev,noexec,iocharset=utf8,errors=remount-ro", str(image), str(at))
    said = []
    try:
        if rekordbox:
            r = sh(*twin.ns_chroot_cmd(A, "ENGINEX_DRIVE_UNSEEN=1 ENGINEX_HOOK_REMAINING_MS=17000 /usr/local/bin/rb-bridge --mount-path /media/CUT 2>&1"), check=False)
            said.append(f"rb-bridge rc={r.returncode} {r.stdout.strip()[-1500:]}")
        r = sh(*twin.ns_chroot_cmd(A, "/usr/local/bin/engine-guardian --heal-mount /media/CUT --data-only --timeout 13715ms --ui-dir /data/enginex/cut-ui 2>&1"), check=False)
        said.append(f"guardian rc={r.returncode} {r.stdout.strip()[-1500:]}")
        state = state_of_mounted(seen)
        state["media"] = media_hashes(seen)
        state["backup"] = backup_state(seen)
        state["waiting"] = (seen / DB / "enginex-pending.json").is_file()
    finally:
        for _try in range(100):
            if not p.b.in_ns("umount", str(at), check=False).returncode:
                break
            time.sleep(0.1)
        else:
            raise AssertionError(f"{at} stays mounted")
    return state, " | ".join(said)


class OnThisHost:
    """The insertion without a player: the card is mounted on the host and the guardian (built for the host) is run on it as the mount
    hook runs it. For the guardian's repairs, a hundred times quicker than a fresh player; rb-bridge, Engine and our service are not in it."""

    def __init__(self, guardian: Path, at: Path):
        self.guardian, self.at = guardian, at

    def insert(self, image: Path, rekordbox: bool = False) -> tuple[dict, str]:
        out = self.at.with_name("look")
        said = ""
        with mounted(image, self.at) as mnt:
            if rekordbox:  # first, as the mount hook does: rb-bridge lies beside the guardian
                b = sh(str(self.guardian.with_name("rb-bridge")), "--mount-path", str(mnt), check=False, env={**os.environ, "ENGINEX_HOOK_REMAINING_MS": "17000", "ENGINEX_DRIVE_UNSEEN": "1"})
                said = f"rb-bridge rc={b.returncode} {(b.stdout + b.stderr).strip()[-900:]} | "
            ui = self.at.with_name("cut-ui")
            ui.mkdir(exist_ok=True)
            t = time.monotonic()
            # The mount hook runs the guardian only on a drive without a rekordbox export.
            r = sh(*(["true"] if rekordbox else [str(self.guardian), "--heal-mount", str(mnt), "--data-only", "--timeout", "13715ms", "--ui-dir", str(ui)]), check=False)
            took = time.monotonic() - t
            shutil.rmtree(out, ignore_errors=True)
            (out / DB).mkdir(parents=True)
            for f in (mnt / DB).iterdir():
                if f.is_file() and ".db" in f.name:
                    shutil.copyfile(f, out / DB / f.name)
            media, backup = media_hashes(mnt), backup_state(mnt)
            waiting = (mnt / DB / "enginex-pending.json").is_file()
            aside = (mnt / DB / "m.db.damaged").is_file()
        state = library_state(out)
        state.update(media=media, backup=backup, waiting=waiting, seconds=round(took, 3), aside=aside)
        return state, said + f"guardian rc={r.returncode} {(r.stdout + r.stderr).strip()[-1500:]}"


def flush_points(entries: list) -> list[int]:
    """For every write, how many writes before it a flush had made sure."""
    out, done, n = [], 0, 0
    for e in entries:
        if e.write:
            out.append(done)
            n += 1
        if e.flags & cutlog.FLUSH:
            done = n
    return out


def cut_points(entries: list, seed_: int, most: int, drop: bool) -> list[tuple[int, str, object]]:
    """(write's position among the writes, kind, detail). "after": writes 0..i are on the card. "torn": the first half of write i too
    little. "lost": everything up to i but one write since the last flush."""
    rng = random.Random(seed_)
    writes, flush_at = [e for e in entries if e.write], flush_points(entries)
    cuts = [(i, "after", None) for i in range(len(writes))]
    torn = [(i, "torn", max(1, e.sectors // 2)) for i, e in enumerate(writes) if e.sectors > 1]
    cuts += torn
    if drop:
        cuts += [(i, "lost", rng.randrange(flush_at[i], i)) for i in range(len(writes)) if i > flush_at[i]]
    if most and len(cuts) > most:
        cuts = rng.sample(cuts, most)
    return sorted(cuts, key=lambda c: (c[0], {"torn": 0, "after": 1, "lost": 2}[c[1]]))


def cuts(p: Player | OnThisHost, run: Path, seed_: int, most: int, drop: bool, rekordbox: bool, out_name: str) -> int:
    entries, _ = cutlog.read_log(run / "log.bin")
    writes = [e for e in entries if e.write]
    marks, mark = [], "0.0:before"
    for e in entries:
        if e.flags & cutlog.MARK:
            if not e.mark.endswith(":tick"):
                mark = e.mark
            continue
        if e.write:
            marks.append((mark, e))
    names = {int(k): v for k, v in json.loads((run / "names.json").read_text()).items()}
    before = json.loads((run / "before.json").read_text())
    after = json.loads((run / "after.json").read_text())
    points = cut_points(entries, seed_, most, drop)
    print(f"{len(writes)} writes, {len(points)} cuts, seed {seed_}", flush=True)
    replay = run / "replay.img"
    sh("cp", "--sparse=always", str(run / "start.img"), str(replay))
    card = cutlog.Card(replay, run / "log.bin")
    applied = 0
    results = []
    cut_img = run / "cut.img"
    flush_at, sure = flush_points(entries), run / "sure.img"
    sh("cp", "--sparse=always", str(run / "start.img"), str(sure))
    sure_card, sure_to = cutlog.Card(sure, run / "log.bin"), 0
    for n, (i, kind, detail) in enumerate(points):
        upto = i if kind == "torn" else i + 1
        while applied < upto:
            card.put(writes[applied])
            applied += 1
        if kind == "lost":  # the card as the last flush made sure of it, and what came after it without one write
            while sure_to < flush_at[i]:
                sure_card.put(writes[sure_to])
                sure_to += 1
            sh("cp", "--sparse=always", str(sure), str(cut_img))
            other = cutlog.Card(cut_img, run / "log.bin")
            for j in range(flush_at[i], i + 1):
                if j != detail:
                    other.put(writes[j])
            other.close()
        else:
            sh("cp", "--sparse=always", str(replay), str(cut_img))
        if kind == "torn":
            other = cutlog.Card(cut_img, run / "log.bin")
            other.put(writes[i], (0, detail))
            other.close()
        try:
            state, said = p.insert(cut_img, rekordbox) if isinstance(p, OnThisHost) else insert_again(p, cut_img, rekordbox)
        except (subprocess.CalledProcessError, OSError) as e:
            state, said = {"problems": [f"the card does not mount or read: {e} {getattr(e, 'stderr', '')}"], "songs": None, "fields": {}, "media": {}, "backup": "", "waiting": None}, ""
        hit = names.get(writes[i].index, "?")
        lost = names.get(writes[i + 1].index, "-") if i + 1 < len(writes) else "-"
        if kind == "torn":
            lost = hit
        if kind == "lost":
            lost = names.get(writes[detail].index, "?")
        results.append({"cut": i, "kind": kind, "detail": detail, "during": marks[i][0], "last_written": hit, "next_or_lost": lost, **state, "said": said})
        if n % 50 == 0:
            print(f"  {n + 1}/{len(points)} cut {i} {kind} during {marks[i][0]}: {hit}", flush=True)
    n_writes, sealed = 0, set()  # a flush after write k - 1: what the card held then, a program had asked to be kept
    for e in entries:
        n_writes += e.write
        if e.flags & cutlog.FLUSH:
            sealed.add(n_writes - 1)
    for r in results:
        r["sealed"] = r["kind"] == "after" and r["cut"] in sealed
    while applied < len(writes):
        card.put(writes[applied])
        applied += 1
    card.close()
    sure_card.close()
    # the proof that the log is the whole story: all of it on the start is the card as the run left it
    same = not sh("cmp", str(replay), str(run / "data.img"), check=False).returncode
    print(f"the replayed card equals the recorded card byte for byte: {same}")
    replay.unlink()
    sure.unlink()
    cut_img.unlink(missing_ok=True)
    (run / f"{out_name}.json").write_text(json.dumps({"seed": seed_, "writes": len(writes), "results": results}))
    return report(run, results, before, after, out_name, rekordbox)


def report(run: Path, results: list, before: dict, after: dict, out_name: str, rekordbox: bool) -> int:
    """Each cut against the card before and after: every value has to be one that was really there, and it may only move forward."""
    start = (before["state"] or {}).get("fields", {})
    end = after["state"]["fields"]
    end_songs = after["state"]["songs"]
    start_songs = before["state"]["songs"] if before["state"] else end_songs
    history: dict[str, list] = {}
    bad_cuts = []
    # what a field may read after a cut: as before, as after, or as it read between two things the DJ did
    steps = json.loads((run / "steps.json").read_text()) if (run / "steps.json").is_file() else []
    allowed: dict[str, set] = {}
    for fields in [start, end, *(s["fields"] for s in steps), *(r["fields"] for r in results if r.get("sealed") and not r["problems"])]:
        for k, v in fields.items():
            allowed.setdefault(k, set()).add(json.dumps(v))
    lines = ["cut\tkind\tduring\tlast written\tnext or lost\tsongs\tresult\twrong"]
    for r in results:
        bad = list(r["problems"])
        if r["songs"] not in ({end_songs} if rekordbox else {start_songs, end_songs}):
            bad.append(f"songs {r['songs']}, wanted {start_songs} or {end_songs}")
        if r["media"] != (before["media"] if r["media"] == before["media"] else after["media"]):
            diff = sorted(k for k in set(r["media"]) | set(before["media"]) if r["media"].get(k) != before["media"].get(k))
            bad.append(f"files changed: {diff[:4]}")
        ordered = r["kind"] != "lost"
        for key in sorted(set(start) | set(r["fields"])):
            value = json.dumps(r["fields"].get(key))
            seen = history.setdefault(key, [json.dumps(start.get(key))] if start else [])
            if key not in r["fields"]:
                if key in start or key in end and seen and seen[-1] != "null":
                    bad.append(f"gone: {key}")
                continue
            if value not in allowed.get(key, set()) and not key.startswith("history"):
                bad.append(f"a value nothing ever saved: {key} is {value[:80]}")
            elif not seen or seen[-1] != value:
                if value in seen and ordered:
                    bad.append(f"went back: {key} is {value[:60]} again, was {seen[-1][:60]}")
                elif ordered:
                    seen.append(value)
        if bad:
            bad_cuts.append((r, bad))
        lines.append("\t".join(map(str, (r["cut"], r["kind"], r["during"], r["last_written"], r["next_or_lost"], r["songs"], "FAIL" if bad else "PASS", "; ".join(bad)[:600]))))
    # a value that was only there at some cuts and is neither the start nor the end: shown, for a person to judge
    passing = {key: [v for v in seen] for key, seen in history.items()}
    between = {k: v for k, v in passing.items() if len(v) > 2 and not k.startswith("history")}
    missing_at_end = sorted(k for k, v in end.items() if results and json.dumps(results[-1]["fields"].get(k)) != json.dumps(v))
    (run / f"{out_name}.tsv").write_text("\n".join(lines) + "\n")
    during = Counter(r["during"].split(":", 1)[1] for r in results)
    files = Counter(r["last_written"] for r in results)
    print(f"cuts {len(results)}: {len(results) - len(bad_cuts)} PASS, {len(bad_cuts)} FAIL")
    print("cuts by what the DJ had just done:", dict(during))
    print("cuts by the file written last:", dict(files.most_common()))
    print("values with more than two states:", json.dumps({k: len(v) for k, v in between.items()}))
    print("changed by the whole run:", json.dumps({k: [str(start.get(k))[:40], str(v)[:40]] for k, v in end.items() if start.get(k) != v})[:3000])
    print("last cut differs from the card after the run:", missing_at_end)
    reasons = Counter()
    for _, bad in bad_cuts:
        for b in bad:
            reasons[re.sub(r"\d+", "N", b)[:120]] += 1
    print("failures:", json.dumps(reasons.most_common(12)))
    for r, bad in bad_cuts[:4]:
        print(f"  first: cut {r['cut']} {r['kind']} during {r['during']} after {r['last_written']}: {bad[:4]}\n    said: {r['said'][-700:]}")
    return 1 if bad_cuts else 0


# --- the sample in the real Engine -------------------------------------------------------------------------------

def engine_sample(p: Player, power: Path, run: Path, seed_: int, count: int, rekordbox: bool, only: str = "") -> int:
    entries, _ = cutlog.read_log(run / "log.bin")
    writes = [e for e in entries if e.write]
    names = {int(k): v for k, v in json.loads((run / "names.json").read_text()).items()}
    after = json.loads((run / "after.json").read_text())
    cheap = json.loads((run / "cuts.json").read_text())["results"] if (run / "cuts.json").is_file() else []
    rng = random.Random(seed_)
    important = [i for i, e in enumerate(writes) if any(s in names.get(e.index, "") for s in (".db", "enginex", "Database2", "backup", "FAT", "bitmap"))]
    chosen = sorted(rng.sample(important, min(count, len(important))))
    failed_before = [r["cut"] for r in cheap if r["kind"] == "after" and r.get("problems")]
    chosen = sorted(set(chosen) | set(failed_before[:5]))
    torn: dict[int, int] = {}  # --only 12:4 is write 12 cut in two, its first 4 sectors on the card
    if only:
        parts = [c.partition(":") for c in only.split(",")]
        torn = {int(n): int(k) for n, _, k in parts if k}
        chosen = sorted(int(n) for n, _, _ in parts)
    replay = run / "replay.img"
    sh("cp", "--sparse=always", str(run / "start.img"), str(replay))
    card = cutlog.Card(replay, run / "log.bin")
    applied, bad_total = 0, 0
    lines = ["cut\tfile written last\tsongs listed\tdeck\tresult\tmeasured"]
    want = after["state"]["songs"]
    again = run / "again.img"
    for i in chosen:
        while applied < (i if i in torn else i + 1):
            card.put(writes[applied])
            applied += 1
        got: dict = {}
        given = replay
        if i in torn:
            sh("cp", "--sparse=always", str(replay), str(again))
            half = cutlog.Card(again, run / "log.bin")
            half.put(writes[i], (0, torn[i]))
            half.close()
            given = again
        try:
            p.fresh()
            p.give_card(given)
            p.b.plug() if not rekordbox else None
            if rekordbox:
                p.b.tell("plug")
                ce.wait_for(p.b.mounted, timeout=60, interval=0.2, label="the stick is in")
                time.sleep(3)
                p.b.select(ce.VOLUME, want)
            got["listed"] = browse_rows(A)["n"]
            p.b.load(0, 1)
            got["deck"] = p.b.state()["decks"][0][4]
            p.eject()
            got["engine"] = "runs" if p.engine_runs() else "ended"
            if rekordbox:  # once more, as a DJ would
                p.pull()
                p.b.tell("plug")
                ce.wait_for(p.b.mounted, timeout=60, interval=0.2, label="the stick is in again")
                time.sleep(4)
                p.b.select(ce.VOLUME, want)
                got["listed again"] = browse_rows(A)["n"]
                p.eject()
            p.pull()
            with mounted(p.card, power / "mnt") as mnt:
                note = mnt / ".enginex-backup/verified"
                got["note"] = note.read_bytes().rstrip(b"\0").decode("utf-8", "replace") if note.is_file() else None
                state = library_state(mnt)
                got["songs"], got["problems"] = state["songs"], state["problems"]
                got["media_same"] = media_hashes(mnt) == after["media"]
        except (AssertionError, TimeoutError, RuntimeError, subprocess.CalledProcessError) as e:
            got["error"] = f"{type(e).__name__}: {str(e)[:300]}"
            got["engine"] = "runs" if p.engine_runs() else "ended"
        ok = not got.get("error") and got.get("engine") == "runs" and got.get("listed", 0) >= want and got.get("songs") == want and not got.get("problems") and got.get("media_same")
        bad_total += not ok
        line = f"{i}\t{names.get(writes[i].index, '?')}\t{got.get('listed')}\t{got.get('deck')}\t{'PASS' if ok else 'FAIL'}\t{json.dumps(got)}"
        lines.append(line)
        print(line, flush=True)
        (run / "engine.tsv").write_text("\n".join(lines) + "\n")
    card.close()
    replay.unlink()
    print(f"engine sample: {len(chosen) - bad_total} PASS, {bad_total} FAIL of {len(chosen)}, seed {seed_}")
    return 1 if bad_total else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("what", choices=("seed", "record", "cuts", "report", "engine"))
    ap.add_argument("situation", nargs="?", default="engine", choices=("engine", "rbnew", "rbupdate", "rbengine", "copy", "queued", "restore"))
    ap.add_argument("--seed", type=int, default=1228)
    ap.add_argument("--most", type=int, default=0, help="of the cuts, a sample of this many (0: all)")
    ap.add_argument("--count", type=int, default=25, help="engine: how many cards go into the real Engine")
    ap.add_argument("--drop", action="store_true", help="cuts: also cards that lost one write since the last flush")
    ap.add_argument("--name", default="", help="a folder of its own for this run")
    ap.add_argument("--stock", default="", choices=("", "program"), help="record: the official software (every feature of our hook off, no stream-sync)")
    ap.add_argument("--guardian", default="", help="cuts: this engine-guardian, built for the host, on each card; no sandbox is needed")
    ap.add_argument("--tag", default="", help="cuts: a name for this run's result files")
    ap.add_argument("--only", default="", help="engine: the cards of these cuts, by number, instead of a sample")
    args = ap.parse_args()
    assert os.environ.get("SHADOW_TWIN_WORK"), "set SHADOW_TWIN_WORK"
    power = twin.WORK / "power"
    power.mkdir(exist_ok=True)
    run = power / (args.name or args.situation)
    rekordbox = args.situation.startswith("rb")
    name = ("cuts-lost" if args.drop else "cuts") + (f"-{args.tag}" if args.tag else "")
    if args.what == "report":
        got = json.loads((run / f"{name}.json").read_text())
        return report(run, got["results"], json.loads((run / "before.json").read_text()), json.loads((run / "after.json").read_text()), name, rekordbox)
    if args.what == "cuts" and args.guardian:
        if not os.environ.get("POWER_CUT_PRIVATE"):
            # The cards are mounted on the host: a sandbox of somebody else's that starts meanwhile copies the mount and keeps it, and the next
            # card at the same place then shows what is still in memory of the one before.
            os.execvpe("unshare", ["unshare", "-m", "--propagation", "private", sys.executable, *sys.argv], {**os.environ, "POWER_CUT_PRIVATE": "1"})
        return cuts(OnThisHost(Path(args.guardian).absolute(), power / "mnt"), run, args.seed, args.most, args.drop, rekordbox, name)
    p = Player()
    if args.what == "cuts":
        return cuts(p, run, args.seed, args.most, args.drop, rekordbox, name)
    if args.what == "seed":
        seed(p, power)
    elif args.what == "record":
        record(p, power, args.situation, run, args.stock)
    else:
        return engine_sample(p, power, run, args.seed, args.count, rekordbox, args.only)
    return 0


if __name__ == "__main__":
    sys.exit(main())
