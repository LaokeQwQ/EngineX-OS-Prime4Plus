#!/usr/bin/env python3
"""Can the DJ eject a drive whatever the decks do, and who holds it when it does not go? (discussion 554)

One player (side A of the twin) with the real Engine, stream-sync, the mount hook of this tree and the model's own libmount. The drive
service on the system bus unmounts as edisksd does: a plain umount through the hook, which fails when somebody has something of the drive
open; Engine asks again once a second and gives up after 30 times ("Failed to eject").

    SHADOW_TWIN_WORK=/var/tmp/ej SHADOW_TWIN_BOARD=JP21 python3 tools/shadow-twin/check_eject.py [--states idle,playing] [--times 3]
    ... --up       only start it, for the next runs:  --attach --states ...

A sampler reads the open files, the working folder and the mapped files of every process of the player, ten times a second. For each state: how long
the drive took, how often the unmount was refused, who had what of the drive open then, and whether the decks play on. --fs exfat, vfat (the one it was started with).
Exit code 1 when a drive did not go, or later than --limit seconds after the last thing the DJ pressed."""
import argparse
import collections
import json
import os
import re
import shutil
import signal
import sqlite3
import stat
import subprocess
import sys
import threading
import time
from contextlib import closing, suppress
from pathlib import Path

HERE = Path(__file__).resolve().parent
PACKER = HERE.parent / "az01-packer"
sys.path[:0] = [str(HERE), str(PACKER)]
PORT = 18002
VOLUME = "CARD"


def links(pid: str, maps: bool):
    """(what, path) of everything a process has open."""
    base = f"/proc/{pid}/"
    for what in ("cwd", "root"):
        try:
            yield what, os.readlink(base + what)
        except OSError:
            pass
    try:
        for fd in os.listdir(base + "fd"):
            try:
                yield "fd " + fd, os.readlink(f"{base}fd/{fd}")
            except OSError:
                pass
        if maps:
            with open(base + "maps", encoding="utf-8", errors="replace") as f:
                for line in f:
                    at = line.find("/media/")
                    if at > 0:
                        yield "map", line[line.index("/"):].rstrip("\n")
    except OSError:
        pass


def name_of(pid: str) -> str:
    """As it was started: Engine calls its first thread SceneGraph."""
    try:
        return Path(f"/proc/{pid}/cmdline").read_bytes().split(b"\0")[0].decode(errors="replace").rpartition("/")[2] or "?"
    except OSError:
        return "?"


def holders(volume: str, pids=None, maps: bool = True) -> list:
    """[pid, program, what, path on the drive] of whoever has something of the drive open."""
    mark = f"/root/media/{volume}"
    out = []
    for pid in pids if pids is not None else [p for p in os.listdir("/proc") if p.isdigit()]:
        for what, path in links(pid, maps):
            at = path.find(mark)
            if at >= 0 and path[at + len(mark):at + len(mark) + 1] in ("", "/", " "):
                out.append([pid, name_of(pid), what, path[at + len(mark):] or "/"])
    return out


def drive_service(root: str, port: str, fs: str, same_name: str, *images: str) -> None:
    """Runs in player A's namespaces. A drive is an image; Mount and Unmount run the model's own programs with the hook, as edisksd's libmount does."""
    import dbus
    import dbus.service
    from dbus.mainloop.glib import DBusGMainLoop
    from gi.repository import GLib
    from http.server import BaseHTTPRequestHandler, HTTPServer
    import edisksd_fixture as fx

    fs, *kind = fs.split(":")

    def note(**what) -> None:
        print(json.dumps({"t": time.time(), **what}), flush=True)

    def inside(*cmd: str) -> subprocess.CompletedProcess:
        return subprocess.run(["chroot", root, "/usr/bin/env", "-i", "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LD_PRELOAD=/tmp/edisksd-hook.so", *cmd],
                              capture_output=True, text=True)

    class Real(fx.Drive):
        def __init__(self, bus, root, source, number):
            self.node = f"sd{chr(97 + number)}1"
            super().__init__(bus, root, source.with_suffix(""), number)
            self.image, self.lock = source, threading.Lock()

        def values(self):
            v = super().values()
            v[fx.FS]["Type"] = fs
            if "protected" in kind:
                v[fx.BLOCK]["ReadOnly"] = True
            if "internal" in kind:
                v[fx.BLOCK].update({"ConnectionBus": "ata", "Removable": False, "SysPath": "/sys/devices/platform/sata/ata1/block/sda/sda1"})
            return v

        def tell(self):
            self.PropertiesChanged(fx.FS, {"Mountpoints": self.values()[fx.FS]["Mountpoints"]}, [])

        @dbus.service.method(fx.FS, in_signature="a{sv}", out_signature="s", async_callbacks=("done", "fail"))
        def Mount(self, options, done, fail):
            threading.Thread(target=self.go_in, args=(done, fail), daemon=True).start()

        def go_in(self, done, fail):
            at = time.monotonic()
            dev, point = Path(root) / "dev" / self.node, self.folder()
            dev.unlink(missing_ok=True)
            held = os.stat(self.image)
            if stat.S_ISBLK(held.st_mode):  # a device of the bench's own (dm-log-writes and the like), mounted as it is
                loop = ""
                os.mknod(dev, stat.S_IFBLK | 0o600, held.st_rdev)
            else:
                loop = subprocess.run(["losetup", *(["-r"] if "protected" in kind else []), "-f", "--show", str(self.image)], check=True, capture_output=True, text=True).stdout.strip()
                subprocess.run(["mknod", str(dev), "b", "7", loop.removeprefix("/dev/loop")], check=True)
            point.mkdir(parents=True, exist_ok=True)
            options = "nosuid,nodev,noexec," + {"vfat": "utf8=1,shortname=mixed", "exfat": "iocharset=utf8"}[fs]
            r = inside("mount", "-t", fs, "-o", options, f"/dev/{self.node}", f"/media/{self.name}")
            if loop:
                subprocess.run(["losetup", "-d", loop], check=False)
            note(did="mount", drive=self.name, rc=r.returncode, s=round(time.monotonic() - at, 2), said=(r.stdout + r.stderr).strip()[-900:])

            def answer():
                if r.returncode:
                    fail(dbus.DBusException(r.stderr[-200:] or "mount failed"))
                    return
                self.mounted = True
                self.tell()
                done(f"/media/{self.name}")
            GLib.idle_add(answer)

        @dbus.service.method(fx.FS, in_signature="a{sv}", async_callbacks=("done", "fail"))
        def Unmount(self, options, done, fail):
            threading.Thread(target=self.go_out, args=(done, fail), daemon=True).start()

        def go_out(self, done, fail):
            with self.lock:
                before = holders(self.name)
                at = time.monotonic()
                r = inside("umount", f"/media/{self.name}")
                took = time.monotonic() - at
                after = holders(self.name) if r.returncode else []
            said = (r.stdout + r.stderr).strip()
            note(did="unmount", drive=self.name, rc=r.returncode, s=round(took, 3), said=said[-700:], before=before, after=after)

            def answer():
                if r.returncode:
                    fail(dbus.DBusException("Operation failed: target is busy" if "busy" in said else said[-200:], name=fx.NAME + ".Error.Failed"))
                    return
                self.mounted = False
                self.tell()
                done()
            GLib.idle_add(answer)

        def drop(self):
            if self.mounted:
                r = inside("umount", "-l", f"/media/{self.name}")
                note(did="let go", drive=self.name, rc=r.returncode)
                self.mounted = False

    DBusGMainLoop(set_as_default=True)
    bus = dbus.bus.BusConnection(f"unix:path={root}/run/dbus/system_bus_socket")
    held = dbus.service.BusName(fx.NAME, bus)  # noqa: F841 (the name goes with the object)
    manager = fx.Manager(bus, root, os.path.dirname(images[0]))
    manager.sources = [Path(i) for i in images]

    inserts = [0]

    def plug(name):
        # Engine never forgets a device: one that comes back under its old name is mounted and looked through once more for every time it was
        # in before (1.5 s each here). So each insert gets a name of its own, sda1, sdb1 ..., unless that is what is looked at (--same-name).
        image = next(p for p in manager.sources if p.stem == name)
        if name not in manager.drives:
            d = manager.drives[name] = Real(bus, root, image, 0 if same_name == "same" else inserts[0] % 26)
            inserts[0] += 1
            manager.InterfacesAdded(dbus.ObjectPath(d.path), d.values())

    class Control(BaseHTTPRequestHandler):
        def do_GET(self):
            what, _, name = self.path.lstrip("/").partition("?")
            GLib.idle_add({"plug": plug, "pull": manager.pull}[what], name)
            self.send_response(200)
            self.end_headers()

        def log_message(self, *args):
            pass
    threading.Thread(target=HTTPServer(("127.0.0.1", int(port)), Control).serve_forever, daemon=True).start()
    note(did="ready")
    GLib.MainLoop().run()


if len(sys.argv) > 1 and sys.argv[1] == "--drive-service":
    drive_service(*sys.argv[2:])
    sys.exit(0)

os.environ.setdefault("SHADOW_TWIN_NO_DRAW", "1")  # nobody looks at the screen: the time is Engine's
import rb_stick  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import browse_rows, list_sources, select_source, start_side_custom, wait_for, wait_ui_pack_ready  # noqa: E402
from check_rb_no_reanalysis import Bench, console_ready, squeeze  # noqa: E402

SIDE = "A"
SONGS = [("one", "m4a"), ("two", "m4a"), ("three", "mp3"), ("four", "flac"), ("five", "m4a"), ("six", "mp3"), ("seven", "wav"), ("eight", "aiff")]
STATE = """(() => {
 const g = p => root.rtTr(p) || {}, d = "/Client/Librarian/DevicesController/", out = {decks: []};
 out.blocker = g(d + "EjectionBlocker").unnormalized; out.going = !!g(d + "EjectionInProgress").state; out.failed = !!g(d + "EjectionFailed").state;
 for (let n = 1; n < 5; n++) { const t = "/Engine/Deck" + n; out.decks.push([g(t + "/Track/SongLoaded").state ? 1 : 0, g(t + "/PlayState").state ? 1 : 0,
  g(t + "/Track/SongAnalyzed").state ? 1 : 0, Math.round((g(t + "/Track/TrackPosition").value || 0) / 441) / 100, String(g(t + "/Track/FileName").string || "")]) }
 return JSON.stringify(out);
})()"""


PRESS = """(() => { const t = Planck.getProperty("%s").translator, k = Qt.createQmlObject("import QtQml; Timer { interval: 120; running: true }", root);
 t.state = false; t.state = true; k.triggered.connect(() => { t.state = false; k.destroy() }); return "pressed" })()"""


class Sampler(threading.Thread):
    """What is open on the drive, ten times a second: when it was opened, when closed."""

    def __init__(self):
        super().__init__(daemon=True)
        self.open: dict = {}
        self.closed: list = []
        self.stop, self.ticks, self.slowest = False, 0, 0.0

    def run(self):
        pids, looked = [], 0.0
        space = os.readlink(f"/proc/{twin.init_pid_of(SIDE)}/ns/mnt")
        while not self.stop:
            at = time.time()
            if at - looked > 0.5:
                looked, pids = at, []
                for p in os.listdir("/proc"):
                    try:
                        if p.isdigit() and os.readlink(f"/proc/{p}/ns/mnt") == space:
                            pids.append(p)
                    except OSError:
                        pass
            seen = set()
            for pid, name, what, path in holders(VOLUME, pids, maps=self.ticks % 10 == 0):
                key = (name, what, path)
                seen.add(key)
                self.open.setdefault(key, at)
            for key in [k for k in self.open if k not in seen and (k[1] != "map" or self.ticks % 10 == 0)]:
                self.closed.append((self.open.pop(key), at, *key))
            self.ticks += 1
            took = time.time() - at
            self.slowest = max(self.slowest, took)
            time.sleep(max(0.02, 0.1 - took))

    def long(self, since: float, least: float = 1.0) -> list:
        """[seconds, program, path] of what was open for longer than that, longest first."""
        now, best = time.time(), collections.defaultdict(float)
        for a, b, name, what, path in [*self.closed, *((a, now, *k) for k, a in self.open.items())]:
            if b >= since and b - a >= least:
                key = (name, what.split()[0], path)
                best[key] = max(best[key], b - a)
        return sorted(((round(s, 1), *k) for k, s in best.items()), reverse=True)


def slow_down(program: str, times: float) -> None:
    """A program as slow as on a unit: it stands still for all but one part in so many."""
    space = os.readlink(f"/proc/{twin.init_pid_of(SIDE)}/ns/mnt")
    pids, looked = [], 0.0
    while True:
        if time.time() - looked > 0.25:
            looked, pids = time.time(), []
            for p in os.listdir("/proc"):
                with suppress(OSError):
                    if p.isdigit() and os.readlink(f"/proc/{p}/ns/mnt") == space and name_of(p) == program:
                        pids.append(int(p))
        for sig, rest in ((signal.SIGCONT, 0.02), (signal.SIGSTOP, 0.02 * (times - 1))):
            for p in pids:
                with suppress(OSError):
                    os.kill(p, sig)
            time.sleep(rest)


class Eject(Bench):
    hooked = False

    def tell(self, what: str) -> None:
        subprocess.run(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-m", "-n", "-p", "--", "curl", "-sf", f"http://127.0.0.1:{PORT}/{what}?{VOLUME}"], check=True)

    def said(self, since: float = 0.0) -> list[dict]:
        """What the drive service did."""
        out = []
        for line in (twin.WORK / "drives.log").read_text(errors="replace").splitlines():
            if line.startswith("{"):
                d = json.loads(line)
                if d["t"] >= since:
                    out.append(d)
        return out

    def state(self) -> dict:
        return twin.evj(SIDE, STATE)

    def mounted(self) -> bool:
        return any(line.split()[4].endswith(f"/{SIDE}/root/media/{VOLUME}") for line in self.in_ns("cat", "/proc/self/mountinfo").stdout.splitlines())

    def demo(self) -> Path:
        return Path(self.args.demo) if self.args.demo else twin.WORK / "base/ro/usr/Engine/Content/DemoDevice"

    def make_card(self) -> Path:
        """demo: the official library every unit has (13 analysed songs in M4A, with their Stems and covers), on a card of its own.
        kinds: one song of each kind of file, not analysed yet. rekordbox: the same songs as an export of rekordbox.
        A full one (--drive full) has not a byte left and no library: the mount hook mounts it read-only with its library on the unit."""
        kind = self.args.card
        image = twin.WORK / "drives" / f"{VOLUME}.img"
        full = "full" in self.args.drive
        pristine = twin.WORK / "drives" / f"{kind}-{self.args.fs}{'-full' if full else ''}.pristine"
        image.parent.mkdir(exist_ok=True)
        if not pristine.is_file():
            content, mnt = twin.WORK / "content", twin.WORK / "fill"
            shutil.rmtree(content, ignore_errors=True)
            if kind != "demo":
                rb_stick.write_stick(content, [rb_stick.Spec(n, codec, bpm=120 + i, seconds=self.args.seconds) for i, (n, codec) in enumerate(SONGS)], "device")
            made = pristine.with_suffix(".new")
            made.unlink(missing_ok=True)
            size = sum(f.stat().st_size for f in content.rglob("*") if f.is_file()) if full else 0
            subprocess.run(["truncate", "-s", f"{(size * 9 // 8 >> 20) + 80}M" if full else "1G", str(made)], check=True)
            subprocess.run([*{"vfat": ["mkfs.vfat", "-F", "32", "-n"], "exfat": ["mkfs.exfat", "-L"]}[self.args.fs], VOLUME, str(made)], check=True, stdout=subprocess.DEVNULL)
            mnt.mkdir(exist_ok=True)
            subprocess.run(["mount", "-o", "loop" + (",utf8=1" if self.args.fs == "vfat" else ""), str(made), str(mnt)], check=True)
            try:
                shutil.copytree(self.demo() if kind == "demo" else content, mnt, dirs_exist_ok=True, copy_function=shutil.copyfile)
                if kind == "kinds":
                    bridge = twin.WORK / "bin/rb-bridge"
                    if not bridge.exists():
                        bridge.symlink_to("enginex-suite")
                    r = subprocess.run([str(bridge), "--mount-path", str(mnt)], capture_output=True, text=True, env={**os.environ, "ENGINEX_HOOK_REMAINING_MS": "17000"})
                    assert (mnt / "Engine Library/Database2/m.db").is_file(), r.stdout[-600:] + r.stderr[-600:]
                    shutil.rmtree(mnt / "PIONEER")
                    for f in (mnt / "Engine Library/Database2").glob(".rb-bridge*"):
                        f.unlink()
                if full:
                    room = os.statvfs(mnt)
                    (mnt / "filler.bin").write_bytes(bytes(room.f_bavail * room.f_frsize))
            finally:
                subprocess.run(["umount", str(mnt)], check=True)
            made.rename(pristine)
        # A file of its own: the card that was pulled is written to until Engine has closed its last file on it, and in the same file those writes
        # damaged the new card ("Corrupted Database", or a list that stays empty).
        fresh = image.with_suffix(".next")
        subprocess.run(["cp", "--sparse=always", str(pristine), str(fresh)], check=True)
        fresh.rename(image)
        (image.parent / "card").write_text(pristine.name)
        return image

    def songs_of_card(self) -> list[tuple[str, str]]:
        """(title, path on the card)"""
        if self.args.card != "demo":
            return [(n, f"Contents/Matrix/{n}.{codec}") for n, codec in SONGS]
        with closing(sqlite3.connect(f"file:{self.demo()}/Engine Library/Database2/m.db?mode=ro&immutable=1", uri=True)) as db:
            return [(t, p.removeprefix("../")) for t, p in db.execute("SELECT title, path FROM Track ORDER BY id")]

    def service(self, image: Path) -> None:
        root, tmp = twin.WORK / SIDE / "root", twin.WORK / SIDE / "tmp"
        hook = Path(self.args.mount_hook) if self.args.mount_hook else twin.WORK / "bin/edisksd-hook.so"
        if not hook.is_file():
            twin.sh(f'cd "{self.build[0]}" && {"CROSS= " if twin.ARM64 else ""}OUT="{hook}" sh tools/edisksd-hook/build.sh')
        shutil.copy2(hook, tmp / "edisksd-hook.so")
        shutil.copy2(twin.WORK / "bin/enginex-suite", tmp / "suite")
        self.in_ns("rm", "-rf", str(root / "run/enginex-hfs-views"))
        self.in_ns("cp", "-f", str(tmp / "suite"), str(root / "usr/local/bin/enginex-suite"))
        for name in ("rb-bridge", "engine-guardian"):
            self.in_ns("mount", "--bind", str(tmp / "suite"), str(root / "usr/local/bin" / name))
        log = twin.WORK / "drives.log"
        subprocess.Popen(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-m", "-n", "-p", "--", sys.executable, str(Path(__file__).resolve()), "--drive-service",
                          str(root), str(PORT), ":".join([self.args.fs, *self.args.drive]), "same" if self.args.same_name else "new", str(image)], stdout=log.open("w"), stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL)
        wait_for(lambda: "ready" in log.read_text(), timeout=20, label="the drive service")

    def up(self) -> None:
        reuse = self.args.reuse
        twin.cmd_down(argparse.Namespace(clean=False), quiet=True)
        twin.ensure_base_artifacts(*self.build, build_suite=not reuse, build_packs=not reuse, build_hook=not reuse)
        twin.setup_network()
        twin.write_instance_configs(SIDE, "auto", *self.build)
        twin.start_namespace_holder(SIDE, self.build[0])
        if self.args.pair:
            twin.write_instance_configs("B", "auto", *self.build)
            twin.start_namespace_holder("B", self.build[0])
        self.service(self.make_card())
        self.begin()

    # --- what a DJ does ---------------------------------------------------------------------------------------------

    def plug(self) -> None:
        if self.mounted() and not any(VOLUME in json.dumps(x) for x in list_sources(SIDE)):  # an Eject that failed: Engine has let go of the drive for good
            self.unload()
            self.tell("pull")
            wait_for(lambda: not self.mounted(), timeout=20, label="the card is out")
            time.sleep(1.0)
        if not self.mounted():
            self.tell("pull")
            time.sleep(0.4)
            self.tell("plug")
        wait_for(self.mounted, timeout=40, interval=0.2, label="the card is in")
        def ready() -> bool:  # a card that is picked while Engine still looks through it shows an empty list
            mine = [x for x in list_sources(SIDE) if VOLUME in json.dumps(x)]
            return bool(mine) and "Checking Device" not in json.dumps(mine)
        wait_for(ready, timeout=40, interval=0.3, label="the card is looked through")
        time.sleep(0.3)
        # What `search` typed stays, over an Eject too. Only then: a write into the empty field while Engine opens the card leaves its list empty now and
        # then, in the official software as well, and no finger does that.
        twin.ev(SIDE, "(() => { const t = Planck.getProperty('/Client/Librarian/Collection/Search').translator; if (t.string === '') return 'no search';"
                      " t.string = ''; return 'search cleared' })()")
        self.select(VOLUME, len(self.songs))

    def load(self, song: int, deck: int, wait: bool = True) -> None:  # noqa: the bench's own, not Bench.load
        title, path = self.songs[song]
        same = lambda v: squeeze(v.partition(":")[2]) == squeeze(title[:40])  # noqa: E731 (the list's texts come cut at 40 letters)
        shown = wait_for(lambda: (b := browse_rows(SIDE)) and any(same(v) for r in b["rows"] for v in r["vals"]) and b, timeout=15, label=f"the song {title}")
        at = next(r["i"] for r in shown["rows"] if any(same(v) for v in r["vals"]))
        twin.ev(SIDE, f"root.rtTr('/Engine/Deck{deck}/Play').state = false; root.rtTr('/GUI/ShowBrowseView').state = true; "
                      f"root.rtTr('/Client/Librarian/{shown['who']}/CurrentIndex').unnormalized = {at}; 'at'")
        time.sleep(0.15)
        self.press(f"/Client/Librarian/LoadToDeck{deck}")
        if wait:
            wait_for(lambda: (d := self.state()["decks"][deck - 1])[0] and squeeze(d[4]) == squeeze(Path(path).name), timeout=30, interval=0.2, label=f"{title} on deck {deck}")

    def copied(self, song: int) -> None:
        """Engine's own copy of the song on the unit is whole."""
        path = self.songs[song][1]
        name = Path(path).name
        folder = twin.WORK / SIDE / "data/inMusicTempFiles"
        size = self.sizes.get(name)
        if size is None:
            size = self.sizes[name] = int(self.in_ns("stat", "-c", "%s", str(twin.WORK / SIDE / "root/media" / VOLUME / path)).stdout)
        wait_for(lambda: any(f.stat().st_size == size for f in folder.iterdir() if f.name.partition("_")[2] == name), timeout=30, interval=0.2, label=f"the copy of {name}")

    @staticmethod
    def press(path: str) -> None:
        twin.ev(SIDE, PRESS % path)

    def ask(self, method: str, path: str, body: dict | None = None) -> str:
        """The Web Console, or a part of the screen, asks stream-sync."""
        r = subprocess.run(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-n", "--", "curl", "-s", "-X", method, f"http://127.0.0.1:8080{path}",
                            *(["-H", "Content-Type: application/json", "-d", json.dumps(body)] if body is not None else [])], capture_output=True, text=True)
        return r.stdout[:600]

    def play(self, deck: int, on: bool = True) -> None:
        twin.ev(SIDE, f"root.rtTr('/Engine/Deck{deck}/Play').state = {'true' if on else 'false'}; 'play'")

    def unload(self) -> None:
        for n in self.decks:
            self.play(n, False)
            self.press(f"/Engine/Deck{n}/Unload")
        time.sleep(1.0)

    def eject(self, state: str = "", limit: float = 42.0) -> dict:
        """The eject button, and "Eject anyway" when Engine asks."""
        got = {"asked": 0, "analysed": [self.state()["decks"][n - 1][2] for n in self.decks]}
        t0 = time.time()
        twin.ev(SIDE, f"Planck.librarianController.devicesController.ejectDevice('/media/{VOLUME}'); 'eject'")
        pressed = t0
        while time.time() < pressed + limit:
            if not self.mounted():
                break
            s = self.state()
            if s["failed"]:
                got["failed"] = True
                self.press("/Client/Librarian/DevicesController/CancelEjection")
                break
            if s["blocker"] and s["going"] and got["asked"] < 3 and time.time() > pressed + (0 if not got["asked"] else 3):
                got["blocker"] = s["blocker"]
                got["asked"] += 1
                pressed = time.time()
                twin.ev(SIDE, "root.rtTr('/Client/Librarian/DevicesController/ForceEjection').state = true; 'anyway'")
            time.sleep(0.1)
        tries = [d for d in self.said(t0) if d["did"] == "unmount"]
        got["went"] = not self.mounted()
        if not got["went"]:
            time.sleep(3)
            got["listed"] = any(VOLUME in json.dumps(x) for x in list_sources(SIDE))  # does Engine still offer the card?
        got["s"] = round((tries[-1]["t"] if tries else time.time()) - pressed, 2)
        got["refused"] = sum(1 for d in tries if d["rc"])
        held = collections.Counter()
        for d in tries:
            for _, name, what, path in (d["after"] if d["rc"] else []):
                held[f"{name} {what.split()[0]} {path}"] += 1
        got["held"] = dict(held.most_common(12))
        if state == "making":
            got["queue"] = self.queue
        got["said"] = sorted({re.sub(r"^.*?/bin/umount: ", "", ln)[:300] for d in tries if d["rc"] for ln in d["said"].splitlines()})[:6]
        time.sleep(1.2)
        a = self.state()["decks"]
        got["copies"] = sum("/inMusicTempFiles/" in p for pid in self.engine() for _, p in links(pid, False))
        time.sleep(1.0)
        if state == "stems":  # and the parts still answer when the card is out
            for deck, part in zip(self.decks, ("Vocal", "Drums")):
                self.press(f"/Engine/Deck{deck}/Stems/{part}")
            time.sleep(0.5)
            got["parts"] = self.parts()
        if self.args.pair:
            at = self.other - 1
            b = twin.evj("B", STATE)["decks"][at]
            time.sleep(0.6)
            got["B"] = "plays" if b[1] and twin.evj("B", STATE)["decks"][at][3] != b[3] else "loaded" if b[0] else "empty"
        b = self.state()["decks"]
        got["decks"] = ["empty" if not x[0] else "plays" if x[1] and y[3] != x[3] else "stuck" if x[1] else "loaded" for x, y in ((a[n - 1], b[n - 1]) for n in self.decks)]
        return got

    def engine(self) -> list[str]:
        """Engine's process, by its number on the host."""
        space = os.readlink(f"/proc/{twin.init_pid_of(SIDE)}/ns/mnt")
        out = []
        for p in os.listdir("/proc"):
            with suppress(OSError):
                if p.isdigit() and os.readlink(f"/proc/{p}/ns/mnt") == space and name_of(p) == "Engine":
                    out.append(p)
        return out

    def official(self) -> None:
        """The official program: every feature of our hook that changes it is off (hook-disable.conf), and none of our services runs. "screens": with
        its own screens, too; they take minutes to come up here. "program" has our screens, so that the bench finds its way around."""
        conf = twin.WORK / SIDE / "data/enginex/hook-disable.conf"
        if self.args.stock == "program":
            features = re.findall(r'^ *X\([A-Z0-9_]*, "([a-z0-9-]*)"', (twin.REPO / "tools/ui-mod/hook_features.h").read_text(), re.M)
            conf.write_text("".join(f + "\n" for f in features if f not in ("ui-packs", "alsa-timestamp", "src-mode", "dsp-guards")))
            twin.write_instance_configs(SIDE, "auto", *self.build)  # our screens, which an official run took away
            start_side_custom(SIDE, self.build[0], extra_env=self.args.engine_env)
            wait_ui_pack_ready(SIDE, evj_fn=console_ready if not twin.PLAYER else None)
            subprocess.run(twin.ns_chroot_cmd(SIDE, "pkill -TERM -f '/tmp/stream-sync|shadow-twin-sync'; true"), check=False)
            return
        import dj_set
        dj_set.SRC[:] = [self.build[0]]
        dj_set.VOL[SIDE] = "none"  # the folder it names to Engine as a drive has to exist
        self.in_ns("mkdir", "-p", str(twin.WORK / SIDE / "root/media/none"))
        dj_set.start_stock(SIDE)

    def renderer(self) -> None:
        """A stand-in for the program that takes a song apart (stem-fx-parts.go), where Engine starts it."""
        made = twin.WORK / "bin/stem-fx-parts"
        if not made.is_file():
            twin.sh(f'cd "{twin.REPO}" && GOOS=linux GOARCH={"arm64" if twin.ARM64 else "arm"} GOARM=7 CGO_ENABLED=0 go build -trimpath -o "{made}" tools/az01-packer/stem-fx-parts.go')
        root, tmp = twin.WORK / SIDE / "root", twin.WORK / SIDE / "tmp"
        shutil.copy2(made, tmp / "stem-fx-parts")
        (tmp / "stems-processor").write_text('#!/bin/sh\nexec /tmp/stem-fx-parts stems-processor "$@"\n')
        (tmp / "stems-processor").chmod(0o755)
        for d in ("usr/local/bin", "data/enginex/bundle/bin", "secure-media/stems-child-process.sqsh"):
            self.in_ns("mkdir", "-p", str(root / d))
            self.in_ns("cp", "-f", str(tmp / "stems-processor"), str(root / d / "stems-processor"))
        self.in_ns("mkdir", "-p", str(root / "content"))
        self.in_ns("touch", str(root / "content/stems-child-process.sqsh.signed"))

    def begin(self) -> None:
        if "making" in self.args.states:
            self.renderer()
        if self.args.stock:
            self.official()
            return
        (twin.WORK / SIDE / "data/enginex/hook-disable.conf").unlink(missing_ok=True)
        for side in ("A", "B") if self.args.pair else (SIDE,):
            start_side_custom(side, self.build[0], extra_env=self.args.engine_env)
            wait_ui_pack_ready(side, evj_fn=console_ready if not twin.PLAYER else None)

    # --- the states -------------------------------------------------------------------------------------------------

    def ready_two(self, i: int, copies: bool = True) -> tuple[int, int]:
        a, b = i * 2 % len(self.songs), (i * 2 + 1) % len(self.songs)
        for deck, song in zip(self.decks, (a, b)):
            self.load(song, deck)
        if copies:
            for song in (a, b):
                self.copied(song)
        return a, b

    def in_idle(self, i):
        self.unload()

    def in_paused(self, i):
        self.ready_two(i)
        time.sleep(1.5)

    def in_playing(self, i):
        self.ready_two(i)
        for deck in self.decks:
            self.play(deck)
        time.sleep(3)

    def in_one(self, i):
        """One song at a time, by its kind of file."""
        self.unload()
        song = i % len(self.songs)
        self.load(song, 1)
        self.copied(song)
        self.play(1)
        time.sleep(3)

    def in_just(self, i):
        """Right after the loads: Engine is still copying and working on them."""
        self.ready_two(i, copies=False)
        self.play(1)

    def in_many(self, i):
        """An evening's worth of loads in short."""
        for k in range(self.args.loads):
            self.load((i + k) % len(self.songs), self.decks[k % 2])
            self.play(self.decks[k % 2])
        time.sleep(4)

    def in_stems(self, i):
        """Parts of both songs are off: Engine plays the Stems file, not the song."""
        self.in_playing(i)
        for deck, part in zip(self.decks, ("Vocal", "Drums")):
            self.press(f"/Engine/Deck{deck}/Stems/{part}")
        wait_for(lambda: self.parts() == [False, False], timeout=8, interval=0.2, label="the parts are off")
        time.sleep(1.5)

    def parts(self) -> list:
        """Are the vocals of the first deck and the drums of the second on?"""
        a, b = self.decks
        return twin.evj(SIDE, f"JSON.stringify([root.rtTr('/Engine/Deck{a}/Stems/VocalBackgroundActive'), root.rtTr('/Engine/Deck{b}/Stems/DrumsBackgroundActive')].map(t => !!t && t.state))")

    def in_slip(self, i):
        """Jumps, a loop and Slip while it plays."""
        self.in_playing(i)
        for path in ("BeatJumpForwards", "Slip", "Track/Loop/QuickLoop1"):
            with suppress(RuntimeError, TimeoutError):
                self.press("/Engine/Deck1/" + path)
        time.sleep(1)

    def in_preview(self, i):
        """A song of the list is listened to in the headphones, another one plays."""
        a, b = i * 2 % len(self.songs), (i * 2 + 1) % len(self.songs)
        self.load(a, 1)
        self.copied(a)
        self.play(1)
        shown = browse_rows(SIDE)
        twin.ev(SIDE, f"root.rtTr('/GUI/ShowBrowseView').state = true; root.rtTr('/Client/Librarian/{shown['who']}/CurrentIndex').unnormalized = {b}; 'at'")
        time.sleep(0.4)
        twin.ev(SIDE, "Planck.librarianController.previewController.togglePreview(); 'listen'")
        time.sleep(1.5 + i % 3)

    def in_listen(self, i):
        """A song of the list is listened to and nothing is on the decks. Every second time it is over before the Eject."""
        self.unload()
        shown = browse_rows(SIDE)
        twin.ev(SIDE, f"root.rtTr('/GUI/ShowBrowseView').state = true; root.rtTr('/Client/Librarian/{shown['who']}/CurrentIndex').unnormalized = {i % len(self.songs)}; 'at'")
        time.sleep(0.4)
        twin.ev(SIDE, "Planck.librarianController.previewController.togglePreview(); 'listen'")
        time.sleep(0.3 + i % 3)
        if i % 2:
            twin.ev(SIDE, "Planck.librarianController.previewController.stopPreview(); 'quiet'")

    def in_held(self, i):
        """Somebody else has a file of the card open for longer than Engine tries: the Eject has to fail, and to say who it was."""
        self.unload()
        song = str(twin.WORK / SIDE / "root/media" / VOLUME / self.songs[0][1])
        subprocess.Popen(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-m", "-p", "--", "sh", "-c", 'exec sleep 45 < "$1"', "sh", song], stdin=subprocess.DEVNULL)
        time.sleep(0.5)

    def in_search(self, i):
        self.in_playing(i)
        for word in ("a", "te", "ten"):
            twin.ev(SIDE, f"Planck.getProperty('/Client/Librarian/Collection/Search').translator.string = '{word}'; 'search'")
            time.sleep(0.3)

    def in_loudness(self, i):
        """The Web Console measures the loudness of the whole library; the decks are empty."""
        self.unload()
        subprocess.run(twin.ns_chroot_cmd(SIDE, "rm -rf /data/enginex/loudness"), check=False)
        self.in_ns("sh", "-c", f"rm -rf '{twin.WORK / SIDE / 'root/media' / VOLUME}/Engine Library/.enginex/loudness'")
        print("  backfill:", self.ask("POST", "/v1/enginex/trackgain/backfill")[:200], flush=True)
        time.sleep(4)

    def new_card(self) -> None:
        """The card as it was made: nobody has analysed its songs (--card kinds)."""
        self.unload()
        self.tell("pull")
        wait_for(lambda: not self.mounted(), timeout=20, label="the card is out")
        self.make_card()
        self.plug()

    def in_analysis(self, i):
        """Engine analyses the songs that were just loaded."""
        self.new_card()
        for deck, song in zip(self.decks, (i % len(self.songs), (i + 3) % len(self.songs))):
            self.load(song, deck)
        self.play(self.decks[0])
        time.sleep(0.5 * (i % 4))

    def in_making(self, i):
        """Engine makes the Stems of three songs of the card (--card kinds, --restart); every second time one of them plays."""
        self.new_card()
        if i % 2:
            self.load(0, self.decks[0])
            self.play(self.decks[0])
        # For three to four seconds after an insertion the list can be empty, with the official software too. Read once in that moment, no Stems were asked for.
        shown = wait_for(lambda: (b := browse_rows(SIDE)) and len(b["rows"]) >= len(self.songs) and b, timeout=20, interval=0.3, label="the songs of the card")
        left = lambda: twin.evj(SIDE, "(() => { const q = Planck.librarianController.stemsQueueManager; return JSON.stringify([q.renderStemsQueueCount, q.renderProgress]) })()")  # noqa: E731
        asked = []
        for row in shown["rows"][1:4]:
            asked += [twin.evj(SIDE, "(() => { const lc = Planck.librarianController, cm = lc.currentCollectionController.collectionModel, at = cm.index(%d, 0);"
                           " for (let r = 256; r < 420; r++) { let v; try { v = cm.data(at, r) } catch (e) { continue }"
                           "  if (!/^[0-9]+$/.test(String(v)) || String(v) === '0') continue;"
                           "  if (String(lc.collectionController.getTrackUrisFromUniversalIds([v]) || '').indexOf('/Matrix/') < 0) continue;"
                           "  lc.stemsQueueManager.startRenderTracks(String(v)); return JSON.stringify([r, String(v)]) }"
                           " return JSON.stringify('no track') })()" % row["i"])]
        assert len(asked) == 3 and all(isinstance(a, list) for a in asked), asked
        wait_for(lambda: any(name_of(p) == "stem-fx-parts" for p in os.listdir("/proc") if p.isdigit()), timeout=40, interval=0.2, label="the Stems are being made")
        time.sleep(0.5 * (i % 5))
        self.queue = left()

    def in_analyze(self, i):
        """The Web Console analyses a folder of the card (--card kinds); the decks are empty."""
        self.new_card()
        print("  analyze:", self.ask("POST", "/v1/enginex/library/analyze", {"path": f"/media/{VOLUME}/Contents"})[:200], flush=True)
        time.sleep(4)

    def in_linked(self, i):
        """(--pair) The other player plays a song of this card over the Link, and both show each other's deck."""
        self.in_playing(i)
        song = (i * 2 + 2) % len(self.songs)
        title = self.songs[song][0]
        shown = select_source("B", VOLUME, 1)
        shown = wait_for(lambda: (b := browse_rows("B")) and len(b["rows"]) >= len(self.songs) and b, timeout=20, label="the card on B") or shown
        at = next(r["i"] for r in shown["rows"] if any(squeeze(v.partition(":")[2]) == squeeze(title[:40]) for v in r["vals"]))
        twin.ev("B", f"root.rtTr('/Engine/Deck{self.other}/Play').state = false; root.rtTr('/Client/Librarian/{shown['who']}/CurrentIndex').unnormalized = {at}; 'at'")
        time.sleep(0.2)
        twin.ev("B", PRESS % f"/Client/Librarian/LoadToDeck{self.other}")
        wait_for(lambda: squeeze(twin.evj("B", STATE)["decks"][self.other - 1][4]) == squeeze(Path(self.songs[song][1]).name), timeout=40, interval=0.3, label="B has the song")
        twin.ev("B", f"root.rtTr('/Engine/Deck{self.other}/Play').state = true; 'play'")
        time.sleep(i % 4)  # at once, and when the song is over there

    def in_after(self, i):
        """What the reporter does when it did not go: songs played, unloaded, then ejected."""
        self.in_playing(i)
        self.unload()

    def run(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        self.sizes: dict[str, int] = {}
        # A player shows the linked one on its other decks (shadow decks): its own are 1 and 3 on the left one, 2 and 4 on the right one.
        layers = twin.BOARD in ("JP07", "JP13") and self.args.stock != "screens"
        self.decks, self.other = ((1, 3), 2) if layers else ((1, 2), 1)
        self.songs = self.songs_of_card() if self.args.attach else []
        if not self.args.attach:
            self.up()
            self.songs = self.songs_of_card()
            if self.args.up:
                print("UP", flush=True)
                return 0
        elif self.args.restart:
            try:
                self.tell("pull")
            except subprocess.CalledProcessError:  # the drive service went with a run that was cut off
                self.in_ns("umount", "-l", str(twin.WORK / SIDE / "root/media" / VOLUME), check=False)
            time.sleep(1)
            self.stop()
            subprocess.run(["pkill", "-f", f"[-]-drive-service {twin.WORK}/{SIDE}/root "], check=False)
            if not self.args.stock:
                self.in_ns("rm", "-rf", str(twin.WORK / SIDE / "data/inMusicTempFiles"), check=False)
            self.service(twin.WORK / "drives" / f"{VOLUME}.img")
            self.begin()
        if self.args.attach and ((twin.WORK / "drives/card").read_text() != f"{self.args.card}-{self.args.fs}.pristine" or self.args.fresh):
            self.tell("pull")
            wait_for(lambda: not self.mounted(), timeout=20, label="the card is out")
            self.make_card()
        sampler = Sampler()
        sampler.start()
        if self.args.slow_analyzer > 1:
            threading.Thread(target=slow_down, args=("OfflineAnalyzer", self.args.slow_analyzer), daemon=True).start()
        if "making" in self.args.states:
            threading.Thread(target=slow_down, args=("stem-fx-parts", 40), daemon=True).start()
        results = []
        for state in self.args.states.split(","):
            for i in range(self.args.times):
                since = time.time()
                try:
                    at = time.time()
                    self.plug()
                    came = round(time.time() - at, 1)
                    getattr(self, "in_" + state)(i + self.args.first)
                    got = {"in": came, **self.eject(state)}
                except (AssertionError, TimeoutError, RuntimeError) as e:
                    got = {"went": False, "error": f"{type(e).__name__}: {str(e)[:500]}"}
                    with suppress(TimeoutError, RuntimeError):
                        got["then"] = {"mounted": self.mounted(), "sources": [x["vals"][:3] for x in list_sources(SIDE)], "rows": browse_rows(SIDE)["n"], "decks": self.state()["decks"]}
                got = {"state": state, "n": i, **got, "long": [x for x in sampler.long(since) if x[1] != "?"][:14]}
                results.append(got)
                print(json.dumps(got, ensure_ascii=False), flush=True)
        sampler.stop = True
        out = twin.WORK / "out"
        out.mkdir(exist_ok=True)
        (out / f"eject-{int(time.time())}.json").write_text(json.dumps(results, indent=1, ensure_ascii=False))
        bad = 0
        for state in self.args.states.split(","):
            rows = [r for r in results if r["state"] == state]
            wrong = [r for r in rows if not r["went"] or r.get("s", 99) > self.args.limit]
            bad += len(wrong)
            times = sorted(r["s"] for r in rows if "s" in r)
            print(f"{'FAIL' if wrong else 'PASS'} {state}: {len(rows) - len(wrong)} of {len(rows)} went within {self.args.limit} s; seconds {times}; "
                  f"refused {[r.get('refused') for r in rows]}; decks after {[r.get('decks') for r in rows]}", flush=True)
        print(f"sampler: {sampler.ticks} looks, slowest {sampler.slowest * 1000:.0f} ms", flush=True)
        return 1 if bad else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--states", default="idle,paused,playing,just,after")
    ap.add_argument("--times", type=int, default=2)
    ap.add_argument("--first", type=int, default=0, help="the round to begin with (which songs)")
    ap.add_argument("--loads", type=int, default=30)
    ap.add_argument("--limit", type=float, default=6.0)
    ap.add_argument("--seconds", type=float, default=150.0, help="length of the songs")
    ap.add_argument("--fs", default="exfat", choices=("exfat", "vfat"))
    ap.add_argument("--card", default="demo", choices=("demo", "kinds", "rekordbox"), help="what is on the card (make_card)")
    ap.add_argument("--demo", default="", help="the folder DemoDevice of another model's software (that of the first players has two songs, without Stems)")
    ap.add_argument("--slow-analyzer", type=float, default=1.0, metavar="TIMES", help="Engine's analyzer so many times slower than on this host")
    ap.add_argument("--fresh", action="store_true", help="with --attach: a new copy of the card")
    ap.add_argument("--drive", action="append", default=[], choices=("protected", "internal", "full"),
                    help="the card's write protection is on; the drive is built in; it is full (with --card rekordbox). Several: say it again")
    ap.add_argument("--same-name", action="store_true", help="the drive is /dev/sda1 at every insert (with --up or --restart)")
    ap.add_argument("--pair", action="store_true", help="with --up: a second player, linked (states linked, ...)")
    ap.add_argument("--stock", default="", choices=("program", "screens"), help="the official software (with --up or --restart)")
    ap.add_argument("--mount-hook", default="", help="a built mount hook to use instead of this tree's")
    ap.add_argument("--engine-env", default="")
    ap.add_argument("--up", action="store_true")
    ap.add_argument("--attach", action="store_true")
    ap.add_argument("--restart", action="store_true", help="with --attach: Engine and stream-sync start again, with the hook that lies in the overlay now")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run of this work directory built")
    args = ap.parse_args()
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    b = Eject(args)
    keep = args.attach or args.up
    try:
        return b.run()
    finally:
        out = twin.WORK / "out"
        out.mkdir(exist_ok=True)
        for f in (twin.WORK / "drives.log", *(twin.WORK / SIDE / "logs" / n for n in ("engine.log", "stream-sync.log"))):
            if f.is_file():
                shutil.copy2(f, out / f.name)
        if not keep:
            twin.cmd_down(argparse.Namespace(clean=False, purge=False))


if __name__ == "__main__":
    sys.exit(main())
