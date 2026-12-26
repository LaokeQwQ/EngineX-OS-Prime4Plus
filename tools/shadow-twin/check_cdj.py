#!/usr/bin/env python3
"""A CDJ-3000 on a direct cable with a unit that runs the real Engine: it opens the stick in the unit, browses, loads a song and reads its file,
and it sees what the unit plays. The player is cdj3000.py, written from public descriptions and not from pkg/prolink.

    SHADOW_TWIN_WORK=/var/tmp/cdj SHADOW_TWIN_BOARD=JP13 python3 tools/shadow-twin/check_cdj.py          # a rekordbox stick, Stock layout
    ... check_cdj.py --four-decks                 # every deck is a player of its own
    ... check_cdj.py --engine                     # a drive that has only an Engine library
    ... check_cdj.py --suite FILE                 # the program out of a finished image, or of an older version

Both have an address of the kind two devices on a bare cable give themselves (169.254.x.x). Exit code 1 when the CDJ did not get what it asked for.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import time
from contextlib import closing
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import rb_stick
import twin
from check_link_ondemand import deck_info, start_side_custom, wait_for, wait_ui_pack_ready
from check_rb_no_reanalysis import SIDE, Bench, console_ready

UNIT, CDJ, BROADCAST = "169.254.10.1", "169.254.77.30", "169.254.255.255"
VOLUME = "LINKSTICK"

SONGS = [
    rb_stick.Spec("01-kick", "mp3", bpm=128, seconds=90, title="Kick One"),
    rb_stick.Spec("02-accents", "mp3", bpm=124, seconds=50, title="Déjà Vu (Größe Mix)", folder="Contents/Künstler/Älbum No. 1"),
    rb_stick.Spec("03-kanji", "m4a", bpm=132, seconds=50, title="東京の夜", folder="Contents/東京"),
    rb_stick.Spec("04-long", "wav", bpm=90, seconds=40, title="A title that goes on and on, longer than any player can show in one line of its list, and then some more"),
    rb_stick.Spec("05-aiff", "aiff", bpm=140, seconds=40, title="Five"),
    rb_stick.Spec("06-flac", "flac", bpm=174, seconds=40, title="Six & a half"),
    rb_stick.Spec("07-plain", "mp3", bpm=120, seconds=40, title="Never analysed", anlz=None),
    *[rb_stick.Spec(f"m{i:02d}", "mp3", bpm=100 + i, seconds=12, title=f"More {i:02d}", folder="Contents/More") for i in range(1, 23)],
]


class Cdj(Bench):
    def bare_cable(self) -> None:
        """Two devices, one cable, nobody who gives out addresses."""
        for side, ip in ((SIDE, UNIT), ("B", CDJ)):
            ns = twin.SIDE_CFG[side]["netns"]
            twin.sh(f"tc -n {ns} qdisc del dev eth0 root", check=False)
            twin.sh(f"ip -n {ns} addr flush dev eth0")
            twin.sh(f"ip -n {ns} addr add {ip}/16 brd {BROADCAST} dev eth0")

    def player(self, *args: str, timeout: float = 240) -> bool:
        """The CDJ, in the network of the other end of the cable."""
        script = Path(__file__).with_name("cdj3000.py")
        assert script.is_file(), script
        cmd = ["ip", "netns", "exec", twin.SIDE_CFG["B"]["netns"], sys.executable, str(script), "--ip", CDJ, "--broadcast", BROADCAST, *args]
        return subprocess.run(cmd, timeout=timeout).returncode == 0

    def rekordbox_stick(self) -> Path:
        """The stick with its songs. Making it takes a minute, so a host keeps one for all runs."""
        key = hashlib.sha256((repr(SONGS) + Path(rb_stick.__file__).read_text()).encode()).hexdigest()[:12]
        kept, image = Path(f"/var/tmp/cdj-stick-{key}.img"), twin.WORK / f"{VOLUME}.img"
        if not kept.with_suffix(".json").is_file():
            def sums(content: Path) -> None:
                for f in (content / "Contents").rglob("*.*"):
                    if f.is_file():
                        self.sums[f.name] = hashlib.sha256(f.read_bytes()).hexdigest()
            self.make_stick(VOLUME, SONGS, mb=512, alter=sums)
            draft = kept.with_suffix(f".{os.getpid()}")
            subprocess.run(["cp", "--sparse=always", str(image), str(draft)], check=True)
            draft.rename(kept)
            draft.write_text(json.dumps(self.sums))
            draft.rename(kept.with_suffix(".json"))
            return image
        self.sums = json.loads(kept.with_suffix(".json").read_text())
        subprocess.run(["cp", "--sparse=always", str(kept), str(image)], check=True)
        return image

    def streamed_songs(self) -> list[str]:
        """Songs of streaming services that lie on the unit, as Offline Library keeps them. Nothing has analysed them."""
        unit = twin.WORK / SIDE / "data/enginex"
        tracks = {}
        for key, title, artist, codec, bpm, seconds in (("soundcloud-77", "Low Tide", "Mara", "wav", 126, 90), ("netease-5", "雨", "Ye", "mp3", 118, 60)):
            service, _, number = key.partition("-")
            name = f"{key}.{rb_stick.CODECS[codec][0]}"
            rb_stick.encode(rb_stick.synth(seconds, bpm, 250.0, seed=bpm), unit / "Stream" / name, codec)
            self.sums[f"{artist} - {title}{Path(name).suffix}"] = hashlib.sha256((unit / "Stream" / name).read_bytes()).hexdigest()
            tracks[f"{service}:{number}"] = {"id": number, "service": service, "title": title, "artist": artist, "duration": seconds, "format": codec.upper(), "path": name}
        (unit / "state").mkdir(mode=0o700, parents=True, exist_ok=True)
        (unit / "state/offline-library.json").write_text(json.dumps({"version": 1, "tracks": tracks, "playlists": {
            "soundcloud:9": {"id": "9", "service": "soundcloud", "name": "Friday", "trackIds": ["77"]}}}))
        return [t["title"] for t in tracks.values()]

    def engine_drive(self) -> tuple[Path, list[tuple[str, str]]]:
        """The official demo library on a drive of its own: Engine's songs, nothing of rekordbox."""
        demo = twin.WORK / "base/ro/usr/Engine/Content/DemoDevice"
        image, mnt = twin.WORK / f"{VOLUME}.img", twin.WORK / "fill"
        image.unlink(missing_ok=True)
        subprocess.run(["truncate", "-s", "1G", str(image)], check=True)
        subprocess.run(["mkfs.exfat", "-L", VOLUME, str(image)], check=True, stdout=subprocess.DEVNULL)
        mnt.mkdir(exist_ok=True)
        subprocess.run(["mount", "-o", "loop", str(image), str(mnt)], check=True)
        try:
            shutil.copytree(demo, mnt, dirs_exist_ok=True, copy_function=shutil.copyfile)
        finally:
            subprocess.run(["umount", str(mnt)], check=True)
        with closing(sqlite3.connect(f"file:{demo}/Engine Library/Database2/m.db?mode=ro&immutable=1", uri=True)) as db:
            songs = [(t, p.removeprefix("../")) for t, p in db.execute("SELECT title, path FROM Track ORDER BY id")]
        for _, path in songs:
            self.sums[Path(path).name] = hashlib.sha256((demo / path).read_bytes()).hexdigest()
        return image, songs

    def start(self, volumes: list[str]) -> None:
        """In the Stock layout a player has no role either: its answer alone says that the screen is up."""
        start_side_custom(SIDE, self.build[0], extra_args=" ".join(f"-extraDriveDir=/media/{v}" for v in volumes))
        wait_ui_pack_ready(SIDE, evj_fn=None if self.args.four_decks else console_ready)

    def play(self, title: str, rows: int) -> None:
        self.select(VOLUME, rows)
        find = "(() => { const c = Planck.librarianController.currentCollectionController, m = c.collectionModel; " \
               f"for (let i = 0; i < m.rowCount(); i++) if (String(m.data(m.index(i, 0), 257)) === {json.dumps(title)}) return JSON.stringify([c.who(), i]); return 'null'; }})()"
        who, at = wait_for(lambda: twin.evj(SIDE, find), timeout=20, label=f"{title} in the list")
        twin.ev(SIDE, f'root.rtTr("/Client/Librarian/{who}/CurrentIndex").unnormalized = {at}; "row"')
        time.sleep(0.3)
        ready = lambda: (d := deck_info(SIDE, 1))["loaded"] and d["analyzed"] and not d["loading"]  # noqa: E731
        for press in range(4):  # a press right after the start can get lost, nothing happens on the deck then
            twin.ev(SIDE, 'root.rtPress("/Client/Librarian/LoadToDeck1"); "load"')
            try:
                wait_for(ready, timeout=10, label=f"{title} on deck 1")
                break
            except AssertionError:
                if press == 3:
                    raise
        time.sleep(1.0)
        twin.ev(SIDE, "root.rtTr('/Engine/Deck1/Play').state = true; 'play'")
        wait_for(lambda: twin.evj(SIDE, "JSON.stringify(!!root.rtTr('/Engine/Deck1/PlayState').state)"), timeout=10, label="deck 1 plays")

    def run(self) -> int:
        a = self.args
        self.sums: dict[str, str] = {}
        failed = 0
        self.build = twin.prepare_build_source(local=True)
        os.environ["SHADOW_TWIN_SETTINGS"] = ",".join(["prolink_share=1", *([] if a.four_decks else ["four_deck_waveform=0"])])
        twin.ensure_base_artifacts(*self.build, build_suite=not a.reuse, build_packs=not a.reuse, build_hook=not a.reuse)
        if a.suite:
            shutil.copy2(a.suite, twin.WORK / "bin/enginex-suite")
            print(f"     the program is {a.suite}", flush=True)
        twin.setup_network()
        self.bare_cable()
        twin.write_instance_configs(SIDE, "auto", *self.build)
        twin.start_namespace_holder(SIDE, self.build[0])
        if a.engine:
            image, songs = self.engine_drive()
            self.mount(VOLUME, image)
            title, count, tempo, where = songs[0][0], len(songs), 0.0, ""
        else:
            self.mount(VOLUME, self.rekordbox_stick())
            self.bridge(VOLUME)
            title, count, tempo, where = SONGS[0].title, len(SONGS), float(SONGS[0].bpm), "Matrix"
        streamed = self.streamed_songs() if a.streams else []
        self.start([VOLUME])
        same = ["--sha256", json.dumps(self.sums), *(x for song in SONGS if song.anlz is None for x in ("--bare", song.title))]
        loads = [title] if a.engine else ["Kick One", "Déjà Vu (Größe Mix)", "東京の夜"]
        if a.no_browse:
            loads = []
        for i, song in enumerate(loads):
            print(f"== the CDJ opens the unit's stick and loads: {song}", flush=True)
            failed += not self.player("--list", where, "--songs", str(count if not a.engine else 1), "--song", song, "--step", str((32768, 2048, 60000)[i]), "--idle", str(a.idle if i == 0 else 0), *same)
        for song in streamed:
            print(f"== the CDJ opens the streaming card and loads: {song}", flush=True)
            failed += not self.player("--slot", "sd", "--list", "All songs on this unit", "--songs", str(len(streamed)), "--song", song, "--patient", "45", *same)
        if a.only_streams:
            return 1 if failed else 0
        print("== a song plays on the unit", flush=True)
        self.play(title, count)
        time.sleep(1.5)
        for what, settle in (("the CDJ comes while it plays", 0), ("the CDJ has been there for a while", 6)):
            print(f"== {what}", flush=True)
            failed += not self.player("--no-browse", "--settle", str(settle), "--listen", "8", "--playing", title, "--exact", *(["--tempo", str(tempo)] if tempo else []))
        print("== what the unit wrote down", flush=True)
        for line in dict.fromkeys(ln[20:] if ln[:4].isdigit() else ln for ln in (twin.WORK / SIDE / "logs/stream-sync.log").read_text(errors="replace").splitlines() if "prolink" in ln):
            print("    ", line[:220], flush=True)
        print("RESULT", f"{failed} of {len(loads) + 2} parts FAILED" if failed else "all passed", flush=True)
        return 1 if failed else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--engine", action="store_true")
    ap.add_argument("--four-decks", action="store_true")
    ap.add_argument("--streams", action="store_true", help="songs of streaming services lie on the unit: the CDJ finds them as an SD card")
    ap.add_argument("--only-streams", action="store_true")
    ap.add_argument("--no-browse", action="store_true", help="only what the CDJ sees of the song that plays on the unit")
    ap.add_argument("--suite", type=Path)
    ap.add_argument("--idle", type=float, default=35, help="so long the CDJ stands untouched before it goes on")
    ap.add_argument("--reuse", action="store_true", help="take the suite, packs and hook an earlier run of this work directory built")
    ap.add_argument("--keep", action="store_true", help="leave the sandbox up")
    args = ap.parse_args()
    for name, value in {"style": "3band", "engine_env": "", "shots": False, "settle": 0.5}.items():
        setattr(args, name, value)
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    b = Cdj(args)
    try:
        return b.run()
    finally:
        if not args.keep:
            twin.cmd_down(argparse.Namespace(clean=False, purge=False))


if __name__ == "__main__":
    sys.exit(main())
