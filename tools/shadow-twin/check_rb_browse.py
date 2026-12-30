#!/usr/bin/env python3
"""What a DJ sees of a rekordbox stick, in the real Engine of any model: the lists, their order, a search, the Stems rows,
a track on the deck, a stick with thousands of tracks, the stick pulled and put back.

The same steps on every model, written to out/browse.json, so that two models (or two builds) can be compared:

    SHADOW_TWIN_WORK=/var/tmp/b24 SHADOW_TWIN_BOARD=JP24 python3 tools/shadow-twin/check_rb_browse.py
    ... check_rb_browse.py --compare /var/tmp/b07/out/browse.json          # exit 1 where this model shows something else
    ... check_rb_browse.py --export DIR [--groups list]                    # a real export: DIR/PIONEER and what is named there
    ... check_rb_browse.py --full 0 [--fs exfat]                           # a drive with 0 KB free: its library is on the unit, and moves onto it later

Without --export the stick is made here (rb_stick.py): keys, artists, cues, loops, waveforms. No rekordbox file is used.
Exit code 1 when something a rekordbox stick has is not there: see verdict(), or what --compare found.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import shutil
import sqlite3
import struct
import subprocess
import sys
import time
from contextlib import closing
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import rb_stick
import twin
from check_link_ondemand import browse_rows, deck_info, list_sources, wait_for
from check_rb_no_reanalysis import SIDE, Bench, STYLES

# Engine's key numbers are its own; the list shows Camelot names. The export's keys, as rekordbox writes them.
KEYS = ["Am", "Em", "Bm", "F#m", "C#m", "G#m", "D#m", "Bbm", "Fm", "Cm", "Gm", "Dm", "C", "G", "D", "A", "E", "B", "F#", "C#", "G#", "D#", "Bb", "F"]


SECONDS = 15  # of every track of the big stick


def text(s: str) -> bytes:
    u = s.encode("utf-16-le")
    return b"\x90" + struct.pack("<HB", 4 + len(u), 0) + u


def pages(tables: list[tuple[int, list[bytes]]], page: int = 4096) -> bytes:
    """DeviceSQL pages of the tables, as rb_stick.device_library lays them out."""
    out = bytearray(page)
    struct.pack_into("<II", out, 4, page, len(tables))
    for index, (kind, rows) in enumerate(tables):
        first, left = len(out) // page, rows
        while left:
            p = bytearray(page)
            struct.pack_into("<II", p, 4, len(out) // page, kind)
            p[27] = 0x24
            at = count = 0
            while count < len(left) and 40 + at + len(left[count]) + (count + 16) // 16 * 36 <= page:
                p[40 + at:40 + at + len(left[count])] = left[count]
                base = page - count // 16 * 36
                struct.pack_into("<H", p, base - 6 - 2 * (count % 16), at)
                struct.pack_into("<H", p, base - 4, struct.unpack_from("<H", p, base - 4)[0] | 1 << count % 16)
                at += len(left[count])
                count += 1
            struct.pack_into("<H", p, 24, count)
            struct.pack_into("<H", p, 30, at)
            left = left[count:]
            if left:
                struct.pack_into("<I", p, 12, len(out) // page + 1)
            out += p
        struct.pack_into("<IIII", out, 28 + 16 * index, kind, 0, first, len(out) // page - 1)
    struct.pack_into("<I", out, 12, len(out) // page)
    return bytes(out)


def more_cues(dat: Path) -> None:
    """The bench's file has hot cue A. A DJ's has more: here also a loop on B, a memory cue and a memory loop."""
    old = dat.read_bytes()
    at = old.index(b"PCOB")

    def cue(slot: int, ms: int, end: int = 0) -> bytes:
        return b"PCPT" + struct.pack(">IIIIIHHBBHII", 28, 56, slot, 1, 0x10000, 0xFFFF, 0xFFFF, 2 if end else 1, 0, 1000, ms, end or 0xFFFFFFFF) + b"\0" * 16

    def cues(kind: int, entries: list[bytes]) -> bytes:
        return b"PCOB" + struct.pack(">IIIHHI", 24, 24 + 56 * len(entries), kind, 0, len(entries), 0xFFFFFFFF) + b"".join(entries)

    new = old[:at] + cues(1, [old[at + 24:at + 80], cue(2, 4000, 6000)]) + cues(0, [cue(0, 3000), cue(0, 8000, 9000)])
    dat.write_bytes(new[:8] + struct.pack(">I", len(new)) + new[12:])


def write_big(root: Path, n: int) -> None:
    """A stick with n tracks: every BPM and key, 40 artists, hot and memory cues and loops, eight sets of analysis files shared out among them."""
    rb_stick.CODECS["mp3-small"] = ("mp3", ["-c:a", "libmp3lame", "-b:a", "64k"])
    rb_stick.DELAY["mp3-small"] = rb_stick.DELAY["mp3"]
    specs = [rb_stick.Spec(f"seed{i}", "mp3-small", bpm=90 + 10 * i, seconds=SECONDS) for i in range(8)]
    rb_stick.write_stick(root / "seed", specs)
    for spec in specs:
        more_cues(root / "seed" / spec.anlz_path.lstrip("/"))
    seeds = [((root / "seed" / s.rel).read_bytes(), (root / "seed" / s.anlz_path.lstrip("/")).parent) for s in specs]
    tracks = []
    for i in range(1, n + 1):
        seed = i % 8
        rel, anlz = f"Contents/Artist{i % 40:02d}/Track{i:05d}.mp3", f"PIONEER/USBANLZ/P{i % 256:03X}/{i:08X}"
        (root / rel).parent.mkdir(parents=True, exist_ok=True)
        (root / rel).write_bytes(seeds[seed][0])
        shutil.copytree(seeds[seed][1], root / anlz)
        row = bytearray(136)
        for at, value in ((8, rb_stick.RATE), (16, len(seeds[seed][0])), (32, i % 24 + 1), (48, 64), (56, 9000 + 1000 * seed), (68, i % 40 + 1), (72, i)):
            struct.pack_into("<I", row, at, value)
        struct.pack_into("<H", row, 84, SECONDS)
        strings = {14: f"/{anlz}/ANLZ0000.DAT", 17: f"Track {i:05d}", 20: "/" + rel}
        for j in range(21):
            struct.pack_into("<H", row, 94 + 2 * j, len(row))
            row += text(strings.get(j, ""))
        tracks.append(bytes(row))
    shutil.rmtree(root / "seed")
    artists = [struct.pack("<HHIBB", 0x60, 0, i + 1, 3, 10) + text(f"Artist {i:02d}") for i in range(40)]
    keys = [struct.pack("<II", i + 1, i + 1) + text(k) for i, k in enumerate(KEYS)]
    lists = [struct.pack("<IIIII", 0, 0, 1, 1, 0) + text("All of them"), struct.pack("<IIIII", 0, 0, 2, 2, 0) + text("Warm up")]
    entries = [struct.pack("<III", i, i, 1) for i in range(1, n + 1)] + [struct.pack("<III", i, i * 7 % n + 1, 2) for i in range(1, 41)]
    library = root / "PIONEER/rekordbox"
    library.mkdir(parents=True)
    (library / "export.pdb").write_bytes(pages([(0, tracks), (2, artists), (5, keys), (7, lists), (8, entries)]))


class Browse(Bench):
    """The list side of the bench: what the drive's list, its sidebar and a deck show."""

    def list_rows(self, first: int = 0, count: int = 40) -> dict:
        """The rows Engine's own list model gives out: every value the stock delegates draw (roles 257 and up)."""
        return twin.evj(SIDE, r"""
(() => {
  const cc = Planck.librarianController.currentCollectionController, m = cc && cc.collectionModel;
  if (!m) return JSON.stringify({n: 0, rows: []});
  const n = m.rowCount(), rows = [];
  for (let i = %d; i < n && i < %d; i++) {
    const row = {};
    for (let r = 256; r < 300; r++) {
      let v; try { v = m.data(m.index(i, 0), r) } catch (e) { continue }
      if (v === undefined || v === null) continue;
      const s = String(v);
      if (s !== '' && s.length < 90 && !s.startsWith('QmlRefHolder')) row[r] = s;  // an object of Engine's says nothing
    }
    rows.push(row);
  }
  return JSON.stringify({who: cc.who(), n: n, rows: rows});
})()""" % (first, first + count))

    def tree(self) -> list:
        """The sidebar of the selected drive, folders opened: [title, type, children]."""
        return twin.evj(SIDE, r"""
(() => {
  const d = Planck.librarianController.devicesController, m = d.selectedDeviceCraylistModel;
  const walk = (p, depth) => {
    const out = [];
    for (let i = 0; i < m.rowCount(p) && i < 40; i++) {
      const x = m.index(i, 0, p);
      out.push([String(m.data(x, 2)), Number(m.data(x, 11)), depth < 4 ? walk(x, depth + 1) : []]);
    }
    return out;
  };
  return JSON.stringify(walk(d.selectedDeviceCraylistRootModelIndex, 0));
})()""")

    def sort(self, role: str, descending: bool = False) -> None:
        twin.ev(SIDE, f'Planck.librarianController.collectionController.sortColumn("{role}", {"Qt.DescendingOrder" if descending else "Qt.AscendingOrder"}, false); "sorted"')
        time.sleep(1.0)

    def search(self, words: str) -> None:
        twin.ev(SIDE, f'Planck.getProperty("/Client/Librarian/Collection/Search").translator.string = {json.dumps(words)}; "search"')

    def shot_list(self, name: str) -> None:
        """The screen with the browser open and the small waveforms in the list."""
        self.shots.mkdir(parents=True, exist_ok=True)
        target = twin.WORK / SIDE / f"tmp/{name}.png"
        twin.ev(SIDE, "root.rtTr('/GUI/ShowBrowseView').state = true; PlanckGUI.views.browseViewController.showTrackOverview = true; 'open'")
        time.sleep(2.0)
        twin.ev(SIDE, f"(root.parent || root).grabToImage(function(r){{ r.saveToFile('/tmp/{name}.png') }}); 'grab'")
        for _ in range(100):
            if target.is_file() and target.read_bytes()[-8:] == b"IEND\xaeB`\x82":
                shutil.move(target, self.shots / f"{name}.png")
                return
            time.sleep(0.05)
        print("no screenshot", name, flush=True)

    def source_line(self, volume: str, shot: str | None = None) -> str:
        """What the Source page says under the drive, as its own line works it out."""
        if shot:
            twin.ev(SIDE, "root.rtTr('/GUI/ShowBrowseView').state = false; PlanckGUI.views.sourceScreenView.onQuickSourceButtonClicked(); 'open'")
            time.sleep(2.0)
            self.shot(shot)
            twin.ev(SIDE, "Planck.getProperty('/GUI/CloseDialogs').translator.state = true; 'shut'")
        twin.ev(SIDE, "root.scReadOnlyLook(); 'look'")
        time.sleep(1.0)
        return twin.evj(SIDE, f'JSON.stringify(root.scReadOnlyText("", "/media/{volume}"))')

    def cue_again(self, file: str, tracks: int) -> int:
        """The place of hot cue E on the track, loaded anew."""
        twin.ev(SIDE, "root.rtTr('/GUI/ShowBrowseView').state = true; 'open'")
        time.sleep(1.0)
        for _ in range(4):  # a list that is still being filled puts its cursor back to the top
            for first in range(0, tracks, 200):  # all 3,000 rows in one go took a busy build host longer than an answer may
                rows = self.list_rows(first, 200)
                at = next((first + i for i, row in enumerate(rows["rows"]) if row.get(FILE) == file), None)
                if at is not None:
                    break
            assert at is not None, f"{file} is not in the list"
            twin.ev(SIDE, f'root.rtTr("/Client/Librarian/{rows["who"]}/CurrentIndex").unnormalized = {at}; "row"')
            time.sleep(0.5)
            twin.ev(SIDE, 'root.rtPress("/Client/Librarian/LoadToDeck1"); "load"')
            wait_for(lambda: (s := deck_info(SIDE, 1))["loaded"] and s["analyzed"], timeout=20, interval=0.1, label="the track with the DJ's cue")
            time.sleep(1.0)
            if deck_info(SIDE, 1)["fn"].endswith(file):
                return self.deck_state()["cues"][4][1]
        raise AssertionError(f"{file} was not loaded, but {deck_info(SIDE, 1)['fn']}")

    def deck_state(self, deck: int = 1) -> dict:
        return twin.evj(SIDE, r"""
(() => {
  const g = p => root.rtTr('/Engine/Deck%d' + p) || {};
  const s = {bpm: Math.round((g('/OriginalBPM').unnormalized || 0) * 100) / 100, loaded: !!g('/Track/SongLoaded').state, analysed: !!g('/Track/SongAnalyzed').state,
             key: g('/Track/CurrentKeyIndex').index, cues: [], loops: []};
  for (let i = 1; i < 9; i++) {
    const p = g('/Track/QuickCue' + i + 'Position').value, c = g('/Track/QuickCue' + i + 'Color');
    s.cues.push([g('/Track/QuickCue' + i + 'Name').string || '', Math.round(p || 0), c.color ? String(c.color) : '']);
    s.loops.push([g('/Track/Loop/QuickLoop' + i).state ? 1 : 0, g('/Track/Loop/QuickLoop' + i + 'Name').string || '']);
  }
  return JSON.stringify(s);
})()""" % deck)

    def stored(self, volume: str) -> dict:
        """The rows of the drive's library as they stand, by file name."""
        copy = twin.WORK / "stored.db"
        self.in_ns("cp", str(self.library(volume)), str(copy), check=False)
        if not copy.is_file():
            return {}
        with closing(sqlite3.connect(copy)) as db:
            rows = db.execute("SELECT t.filename, t.bpmAnalyzed, t.key, t.isAnalyzed, hex(p.trackData), hex(p.overviewWaveFormData), hex(p.beatData), hex(p.quickCues), hex(p.loops) "
                              "FROM Track t LEFT JOIN PerformanceData p ON p.trackId = t.id").fetchall()
        copy.unlink()
        return {r[0]: list(r[1:]) for r in rows}


def note(got: dict, name: str, value) -> None:
    got[name] = value
    print(name, json.dumps(value, ensure_ascii=False)[:1500], flush=True)


def drive_sum(image: Path) -> str:
    subprocess.run(["sync", str(image)], check=True)
    with image.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def make_image(b: Browse, volume: str, content: Path, mb: int, fs: str = "vfat") -> Path:
    image = twin.WORK / f"{volume}.img"
    image.unlink(missing_ok=True)
    subprocess.run(["truncate", "-s", f"{mb}M", str(image)], check=True)
    subprocess.run([*({"vfat": ["mkfs.vfat", "-F", "32", "-n"], "exfat": ["mkfs.exfat", "-L"]}[fs]), volume, str(image)], check=True, stdout=subprocess.DEVNULL)
    mnt = twin.WORK / f"fill-{volume}"
    mnt.mkdir(exist_ok=True)
    subprocess.run(["mount", "-o", "loop" + (",utf8=1,shortname=mixed" if fs == "vfat" else ""), str(image), str(mnt)], check=True)
    try:
        shutil.copytree(content, mnt, dirs_exist_ok=True, copy_function=shutil.copyfile)
    finally:
        subprocess.run(["umount", str(mnt)], check=True)
    return image


def on_computer(image: Path, do):
    """The drive in a computer: do(its folder)."""
    mnt = twin.WORK / f"computer-{image.stem}"
    mnt.mkdir(exist_ok=True)
    subprocess.run(["mount", "-o", "loop", str(image), str(mnt)], check=True)
    try:
        return do(mnt)
    finally:
        subprocess.run(["umount", str(mnt)], check=True)


def fill_up(image: Path, kb: int) -> None:
    def do(mnt: Path) -> None:
        st = os.statvfs(mnt)
        with (mnt / "filler.bin").open("wb") as f:
            for _ in range((st.f_bavail * st.f_frsize - kb * 1024) >> 20):
                f.write(bytes(1 << 20))
            f.flush()
            st = os.statvfs(mnt)
            f.write(bytes(max(0, st.f_bavail * st.f_frsize - kb * 1024)))
    on_computer(image, do)


def files_of(image: Path) -> dict[str, str]:
    """Every file of the drive but the filler and what EngineX makes: its library, and the first original of a file it writes a cue into."""
    def do(mnt: Path) -> dict[str, str]:
        out = {}
        for f in (p for p in mnt.rglob("*") if p.is_file()):
            rel = f.relative_to(mnt)
            if rel.parts[0] not in ("filler.bin", "Engine Library", ".enginex-backup"):
                out[str(rel)] = hashlib.sha256(f.read_bytes()).hexdigest()
        return out
    return on_computer(image, do)


TITLE, KEY, BPM, FILE = "257", "261", "264", "274"  # roles of Engine's list model
# Nothing a DJ sees: whether the row has its analysis yet (no screen draws it), Engine's row number, the stick's path, dates.
OF_THIS_RUN = ("265", "273", "275", "280", "281", "283", "289", "291")


def seen(rows: list[dict]) -> list[dict]:
    return [{k: v for k, v in row.items() if k not in OF_THIS_RUN} for row in rows]


def verdict(got: dict, made_here: bool) -> list[str]:
    """What a DJ would miss. made_here: every track of the stick has a key, a hot cue on A and a loop on B."""
    bad = []
    rows, loads = got.get("rows", []), got.get("loads", [])
    if not rows or not loads:
        return ["the stick's list is empty"]
    if made_here and not all(row.get(BPM) and row.get(KEY) for row in rows):
        bad.append("rows without a BPM or key")
    if seen(got.get("rows again", [])) != seen(rows):
        bad.append("another list after the stick was put back")
    folders = [node[2] for node in got["tree again"] if node[1] != 5 and node[2] and node[0].startswith("rekordbox")] or [got["tree again"]]
    if any(not f or f[0][:2] != ["Stems", 5] for f in folders):
        bad.append("no Stems row on top")
    if got.get("drive unchanged") is False:
        bad.append("the drive was changed")
    if "full" in got and got["full"].get("own library"):
        if got["full"].get("shown") != ["", ""] or not got["full"].get("on the drive"):
            bad.append(f"a full drive with its library is not used as ever: {got['full']}")
        # Engine cannot write a byte there: a new cue is not kept, and a song never loaded before comes without its cues. As ever, too.
        print("not kept on it:", json.dumps({"own cue": got.get("own cue"), "songs without their cues": [x.get("file") for x in loads if not any(at for _, at, _ in x["deck"]["cues"])]}))
        return bad
    elif "full" in got:
        full = got["full"]
        if full.get("shown") != ["Full: library on this unit"] * 2:
            bad.append(f"the Source page says {full.get('shown')}")
        if full.get("on the drive"):
            bad.append("a library was made on the full drive")
        if not full.get("moved") or full.get("cue") != got["own cue"]["set"] or full.get("shown with room") != "" or \
                len({Path(f).parent for f in full.get("files changed", [])}) != 1 or not {Path(f).suffix for f in full["files changed"]} <= {".DAT", ".EXT", ".2EX"}:
            bad.append(f"the library did not move onto the drive as it was: {full}")
    if "own cue" in got and not (got["own cue"]["set"] and got["own cue"].get("again") == got["own cue"]["set"]):
        bad.append(f"the DJ's own hot cue is gone after the drive was put back: {got['own cue']}")
    for load in loads:
        name = load.get("file") or load["row"].get(FILE)
        if "error" in load:
            bad.append(f"{name}: {load['error']}")
            continue
        cues = [at for _, at, _ in load["deck"]["cues"]]
        for wrong, what in ((load["engine_analysed"], "analysed by Engine"), (not load["fills"], "not filled from the stick at its load"),
                            (made_here and not (cues[0] and cues[1]), "its hot cue or loop is missing"),
                            (made_here and "of" in load["wave"] and load["wave"].split()[0] != load["wave"].split()[2], "its large waveform is not rekordbox's")):
            if wrong:
                bad.append(f"{name}: {what}")
    return bad


def differences(a: dict, b: dict) -> list[str]:
    """Two runs with the same stick on two models or builds: what a DJ would see differ."""
    out = []
    for what in ("count", "rows", "sorted bpm", "sorted bpm down", "sorted key", "sorted song", "search", "end", "tree", "tree again"):
        x, y = (seen(run[what]) if isinstance(run.get(what), list) and run[what] and isinstance(run[what][0], dict) else run.get(what) for run in (a, b))
        if what == "search" and x and y:
            x, y = ({"n": v["n"], "rows": seen(v["rows"])} for v in (x, y))
        if x != y:
            out.append(what)
    for x, y in zip(a.get("loads", []), b.get("loads", [])):
        if x.get("file") != y.get("file") or x.get("deck") != y.get("deck"):
            out.append(f"on the deck: {x.get('file')}")
    for name, row in a.get("stored", {}).items():
        if any(u != v for u, v in zip(row, b.get("stored", {}).get(name, []))):
            out.append(f"stored: {name}")
    return out


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--export", type=Path, help="the content of a rekordbox stick to use instead")
    ap.add_argument("--tracks", type=int, default=3000, help="tracks of the big stick")
    ap.add_argument("--read-only", nargs="?", const="once", choices=("once", "never", "setting"),
                    help="the drive is write-protected: since it was in the deck once (the default), before it ever was, or by \"Always read-only\" in EngineX")
    ap.add_argument("--full", type=int, metavar="KB", help="the drive has that much free and no library yet; then room is made and it goes in once more")
    ap.add_argument("--own-library", action="store_true", help="with --full: the drive was in with room before, so it has its library, and is used as ever (what Engine cannot keep on it is only told)")
    ap.add_argument("--fs", default="vfat", choices=("vfat", "exfat"))
    ap.add_argument("--compare", type=Path, help="browse.json of another run: both have to say the same (each in a new SHADOW_TWIN_WORK: one that has seen the stick imports it another way)")
    ap.add_argument("--shots", action="store_true", help="screenshots into out/shots")
    ap.add_argument("--style", default="3band", choices=tuple(STYLES))
    ap.add_argument("--load", type=int, default=6, help="how many tracks to load")
    ap.add_argument("--keep", action="store_true", help="leave the sandbox up")
    ap.add_argument("--reuse", action="store_true", help="take the suite, packs and hook an earlier run of this work directory built")
    ap.add_argument("--engine-env", default="")
    ap.add_argument("--settle", type=float, default=0.5)
    args = ap.parse_args()
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"

    b = Browse(args)
    b.build = twin.prepare_build_source(local=True)
    twin.ensure_base_artifacts(*b.build, build_suite=not args.reuse, build_packs=not args.reuse, build_hook=not args.reuse)
    if args.full is not None:
        # Another sandbox that starts while the drive is in "the computer" takes that mount along and keeps the drive's last writes in memory.
        os.unshare(os.CLONE_NEWNS)
        subprocess.run(["mount", "--make-rprivate", "/"], check=True)
    twin.setup_network()
    twin.write_instance_configs(SIDE, "auto", *b.build)
    twin.start_namespace_holder(SIDE, b.build[0])
    got: dict = {"board": twin.BOARD}
    out = twin.WORK / "out"
    out.mkdir(exist_ok=True)
    volume = "RBLIST"
    try:
        content = args.export
        if not content:
            content = twin.WORK / "content"
            shutil.rmtree(content, ignore_errors=True)
            write_big(content, args.tracks)
        size = sum(f.stat().st_size + 8192 for f in content.rglob("*") if f.is_file()) >> 20
        image = make_image(b, volume, content, max(size * 5 // 4, 64) + 64, args.fs)
        how = "writable" if args.full is not None else "setting" if args.read_only == "setting" else "locked"
        hooked = args.read_only or args.full is not None
        if args.read_only == "once":
            b.insert(volume, image, "writable")
            b.eject_drive(volume)
        if args.full is not None:
            if args.own_library:  # used with room before: Engine has its own files beside the library
                b.insert(volume, image, how)
                b.start([volume])
                b.select(volume, 1)
                b.stop()
                b.eject_drive(volume)
            fill_up(image, args.full)
        unchanged = files_of if args.full is not None else drive_sum
        untouched = unchanged(image)
        if not hooked:
            b.mount(volume, image)
        t0 = time.monotonic()
        said = b.insert(volume, image, how) if hooked else b.bridge(volume)
        note(got, "bridge", {"seconds": round(time.monotonic() - t0, 1), "said": said.strip().splitlines()[-1:]})
        b.start([volume])
        t0 = time.monotonic()
        b.select(volume, 1)
        rows = b.list_rows()
        note(got, "select_seconds", round(time.monotonic() - t0, 1))
        note(got, "count", rows["n"])
        time.sleep(3)
        note(got, "rows", b.list_rows()["rows"])
        note(got, "tree", b.tree())
        if args.full is not None:
            got["full"] = {"own library": args.own_library, "shown": [b.source_line(volume, args.shots and "source-full")]}
        if args.shots:
            for style in ("rgb", "denon", args.style):
                b.set_style(style)
                b.shot_list(f"list-{style}")
        for role, down in (("bpm", False), ("bpm", True), ("key", False), ("song", False)):
            b.sort(role, down)
            note(got, f"sorted {role}{' down' if down else ''}", b.list_rows(0, 25)["rows"])
        b.search("Track 00012" if not args.export else "a")
        time.sleep(2)
        found = b.list_rows()
        note(got, "search", {"n": found["n"], "rows": found["rows"][:12]})
        b.search("")
        time.sleep(1)
        # Scroll to the end: rows never seen before.
        n = b.list_rows()["n"]
        if n > 60:
            twin.ev(SIDE, f'root.rtTr("/Client/Librarian/{found["who"]}/CurrentIndex").unnormalized = {n - 5}; "end"')
            time.sleep(1.5)
            note(got, "end", b.list_rows(n - 20, 20)["rows"])
            if args.shots:
                b.shot_list("end")
        # Tracks on the deck.
        loads = []
        for at in range(min(args.load, n)):
            row = b.list_rows(at, 1)["rows"][0]
            log_at = len(b.engine_log())
            twin.ev(SIDE, "root.rtTr('/GUI/ShowBrowseView').state = true; 'open'")
            twin.ev(SIDE, f'root.rtTr("/Client/Librarian/{found["who"]}/CurrentIndex").unnormalized = {at}; "row"')
            time.sleep(0.15)
            before = deck_info(SIDE, 1)["fn"]
            twin.ev(SIDE, 'root.rtPress("/Client/Librarian/LoadToDeck1"); "load"')
            t0 = time.monotonic()
            try:
                wait_for(lambda: (s := deck_info(SIDE, 1))["loaded"] and s["analyzed"] and s["fn"] != before, timeout=20, interval=0.1, label="the track on deck 1")
            except AssertionError as e:
                loads.append({"row": row, "error": str(e)})
                continue
            took = round(time.monotonic() - t0, 1)
            # The file name is there before the rest: the waveform, or Engine's own analysis, says that the load is over.
            for _ in range(30):
                if any(x in b.engine_log()[log_at:] for x in ("rekordbox waveform: ", 'Analyzed "')):
                    break
                time.sleep(0.1)
            time.sleep(0.6)
            log = b.engine_log()[log_at:]
            loads.append({"file": deck_info(SIDE, 1)["fn"], "seconds": took, "deck": b.deck_state(), "engine_analysed": log.count("Analyzed \""),
                          "fills": log.count("filled on-demand"), "wave": next((x.split("rekordbox waveform: ", 1)[1][:60] for x in log.splitlines() if "rekordbox waveform: " in x), "")})
            print("load", json.dumps(loads[-1], ensure_ascii=False)[:700], flush=True)
            if args.shots and at < 3:
                b.shot(f"deck-{at}")
        if hooked and loads and "error" not in loads[-1]:
            # The DJ sets hot cue E on the last track: it has to be there when the drive comes back.
            twin.ev(SIDE, 'root.rtTr("/Engine/Deck1/Track/QuickCue5SetPosition").value = 220500; "cue"')
            time.sleep(1.5)
            got["own cue"] = {"file": loads[-1]["file"], "set": b.deck_state()["cues"][4][1]}
        got["loads"] = loads
        got["stored"] = b.stored(volume)
        note(got, "hook", sorted({ln.split("engine-ui-hook: ", 1)[1][:100] for ln in b.engine_log().splitlines() if "engine-ui-hook: " in ln and "rekordbox" in ln and ln.rstrip().endswith(("enabled", "installed"))}))
        # Pulled and put back, with Engine started again (the sandbox has no udev, so Engine sees a stick only at its start).
        b.stop()
        if hooked:
            b.eject_drive(volume)
            note(got, "drive unchanged", unchanged(image) == untouched)
            if args.full is not None:
                got["full"]["on the drive"] = on_computer(image, lambda mnt: (mnt / "Engine Library").exists())
        else:
            wait_for(lambda: not b.in_ns("umount", str(twin.WORK / SIDE / "root/media" / volume), check=False).returncode, timeout=10, interval=0.5, label="the stick let go")
            b.mount(volume, image)
        t0 = time.monotonic()
        b.insert(volume, image, how) if hooked else b.bridge(volume)
        note(got, "bridge again", round(time.monotonic() - t0, 1))
        b.start([volume])
        b.select(volume, 1)
        time.sleep(2)
        note(got, "rows again", b.list_rows()["rows"])
        # A stick with both libraries has its three folders by now, each with Engine's own Stems list first.
        note(got, "tree again", b.tree())
        if "own cue" in got:
            note(got, "own cue", {**got["own cue"], "again": b.cue_again(got["own cue"]["file"], args.tracks)})
        if args.full is not None:
            got["full"]["shown"].append(b.source_line(volume))
        note(got, "folder row", "a rekordbox folder shows Engine's Stems row" in b.engine_log())
        if args.shots:
            b.shot_list("list-again")
        b.stop()
        if args.full is not None and not args.own_library:
            full = got["full"]
            b.eject_drive(volume)
            on_computer(image, lambda mnt: (mnt / "filler.bin").unlink())
            b.insert(volume, image, how)
            b.start([volume])
            b.select(volume, 1)
            time.sleep(2)
            full["shown with room"] = b.source_line(volume, args.shots and "source-room")
            b.select(volume, 1)
            full["cue"] = b.cue_again(got["own cue"]["file"], args.tracks) if "own cue" in got else None
            note(got, "deck with room", b.deck_state())
            b.stop()
            b.eject_drive(volume)
            full["moved"] = on_computer(image, lambda mnt: (mnt / "Engine Library/Database2/m.db").is_file())
            # With room the Eject has written the DJ's cue into rekordbox's files of that one song.
            now = files_of(image)
            full["files changed"] = sorted(f for f in now.keys() | untouched.keys() if now.get(f) != untouched.get(f))
            note(got, "full", full)
    finally:
        (out / "browse.json").write_text(json.dumps(got, indent=1, ensure_ascii=False))
        for name in ("engine.log", "stream-sync.log"):
            if (twin.WORK / SIDE / "logs" / name).is_file():
                shutil.copy2(twin.WORK / SIDE / "logs" / name, out / name)
        if not args.keep:
            twin.cmd_down(argparse.Namespace(clean=False, purge=False))
            (twin.WORK / f"{volume}.img").unlink(missing_ok=True)
            shutil.rmtree(twin.WORK / "content", ignore_errors=True)
    bad = verdict(got, not args.export)
    if args.compare:
        bad += [f"not as in {args.compare}: {d}" for d in differences(json.loads(args.compare.read_text()), got)]
    for line in bad:
        print("FAIL", line, flush=True)
    print(f"{twin.BOARD}: {len(got.get('loads', []))} loads, {len(bad)} failure(s)", flush=True)
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
