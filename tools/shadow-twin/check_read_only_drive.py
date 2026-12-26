#!/usr/bin/env python3
"""A USB drive the DJ uses read-only (#466), in the real Engine of two linked players: the whole way a drive goes on a deck.

A drive is plugged in at the drive service (edisksd_fixture.py on the system bus of player A). Engine asks for the mount, the mount hook of
this tree asks "Use <drive> read-only?" over stream-sync, the deck's page shows the question, a finger answers it on the screen, and
libmount puts the drive in. Then both players are asked what they show.

The panels stand on their side (800x1280, the picture turned back by Engine), as on every model but SYSTEM ONE: until 5.4.0.5 the question
lay above the picture there, and a sandbox with an upright panel could not know (--panel 0).

    SHADOW_TWIN_WORK=/var/tmp/row python3 tools/shadow-twin/check_read_only_drive.py [--shots] [--report-only] [--keep] [--reuse]

Drives: RKB (a rekordbox export: its library is kept on the deck), ENG (an Engine library of its own), MUS (music only).
Exit code 1 when a drive waits although nothing was chosen, when a question did not come or was not wholly in the picture, when a tap did not
answer it, when a drive that is mounted read-only is not called "Read-only" on both players, when one that was used read-only and is in at
power-on goes in writable, or when a drive answered "Read-only" was written to.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import shutil
import subprocess
import sys
import threading
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
PACKER = HERE.parent / "az01-packer"
sys.path[:0] = [str(HERE), str(PACKER)]
PORT, TIDAL = 18001, 9100


def drive_service(root: str, port: str, *images: str) -> None:
    """Runs in player A's namespaces. A drive is an image; Engine's Mount runs the model's own mount with the hook, as edisksd's libmount does."""
    import dbus
    import dbus.service
    from dbus.mainloop.glib import DBusGMainLoop
    from gi.repository import GLib
    from http.server import BaseHTTPRequestHandler, HTTPServer
    import edisksd_fixture as fx

    def inside(*cmd: str) -> subprocess.CompletedProcess:
        return subprocess.run(["chroot", root, "/usr/bin/env", "-i", "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LD_PRELOAD=/tmp/edisksd-hook.so", *cmd],
                              capture_output=True, text=True)

    class Real(fx.Drive):
        def __init__(self, bus, root, source, number):
            self.node = f"sd{chr(97 + number)}1"
            super().__init__(bus, root, source.with_suffix(""), number)
            self.image = source

        def tell(self):
            self.PropertiesChanged(fx.FS, {"Mountpoints": self.values()[fx.FS]["Mountpoints"]}, [])

        @dbus.service.method(fx.FS, in_signature="a{sv}", out_signature="s", async_callbacks=("done", "fail"))
        def Mount(self, options, done, fail):
            print("mount", self.name, {str(k): str(v) for k, v in options.items()}, flush=True)
            threading.Thread(target=self.work, args=(done, fail), daemon=True).start()

        def work(self, done, fail):
            at = time.monotonic()
            loop = subprocess.run(["losetup", "-f", "--show", str(self.image)], check=True, capture_output=True, text=True).stdout.strip()
            dev, point = Path(root) / "dev" / self.node, self.folder()
            dev.unlink(missing_ok=True)
            subprocess.run(["mknod", str(dev), "b", "7", loop.removeprefix("/dev/loop")], check=True)
            point.mkdir(parents=True, exist_ok=True)
            r = inside("mount", "-t", "vfat", "-o", "nosuid,nodev,noexec,utf8=1,shortname=mixed", f"/dev/{self.node}", f"/media/{self.name}")
            subprocess.run(["losetup", "-d", loop], check=False)
            print(f"mounted {self.name} rc={r.returncode} after {time.monotonic() - at:.1f} s: {(r.stdout + r.stderr).strip()[-700:]}", flush=True)

            def answer():
                if r.returncode:
                    fail(dbus.DBusException(r.stderr[-200:] or "mount failed"))
                    return
                self.mounted = True
                self.tell()
                done(f"/media/{self.name}")
            GLib.idle_add(answer)

        def drop(self):
            if self.mounted:
                r = inside("umount", f"/media/{self.name}")
                if r.returncode:  # pulled with something of it open: edisksd lets go of it lazily
                    r = inside("umount", "-l", f"/media/{self.name}")
                print(f"umount {self.name} rc={r.returncode} {(r.stdout + r.stderr).strip()[-300:]}", flush=True)
                self.mounted = False

    DBusGMainLoop(set_as_default=True)
    bus = dbus.bus.BusConnection(f"unix:path={root}/run/dbus/system_bus_socket")
    held = dbus.service.BusName(fx.NAME, bus)  # noqa: F841 (the name goes with the object)
    fx.Drive = Real
    manager = fx.Manager(bus, root, os.path.dirname(images[0]))
    manager.sources = [Path(i) for i in images]

    def plug(name):
        number = next(i for i, p in enumerate(manager.sources) if p.stem == name)
        if name not in manager.drives:
            d = manager.drives[name] = Real(bus, root, manager.sources[number], number)
            manager.InterfacesAdded(dbus.ObjectPath(d.path), d.values())
        print("plugged", name, flush=True)

    class Control(BaseHTTPRequestHandler):
        def do_GET(self):
            what, _, name = self.path.lstrip("/").partition("?")
            GLib.idle_add({"plug": plug, "pull": manager.pull}[what], name)
            self.send_response(200)
            self.end_headers()

        def log_message(self, *args):
            pass
    threading.Thread(target=HTTPServer(("127.0.0.1", int(port)), Control).serve_forever, daemon=True).start()
    print("ready", flush=True)
    GLib.MainLoop().run()


if len(sys.argv) > 1 and sys.argv[1] == "--drive-service":
    drive_service(*sys.argv[2:])
    sys.exit(0)

import rb_stick  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import browse_rows, wait_for  # noqa: E402

SOURCES = """(() => {
 if (!root.rtBench || root.rtBench.notice === undefined) root.rtBench = {look: null, notice: null};
 if (!root.rtBench.look) root.rtBench.look = Qt.createQmlObject('import QtQml 2.15; Instantiator { model: Planck.librarianController.browserSourceControllerPtr().connectedSourceModel(); delegate: QtObject { readonly property var m: model; readonly property int row: index } }', root, 'roLook');
 const lib = Planck.librarianController, model = lib.browserSourceControllerPtr().connectedSourceModel(), out = [];
 for (let i = 0; i < model.rowCount(); i++) {
  const id = String(model.data(model.index(i, 0), 257) || ""), o = root.rtBench.look.objectAt(i);
  out.push({i: i, id: id, name: o ? String(o.m.name) : "", icon: o ? String(o.m.iconText || "") : "?", status: o ? String(o.m.statusText || "") : "",
            reg: lib.isDeviceRegistered(id), cand: lib.isStreamingStorageCandidate(id), current: o ? !!o.m.isCurrent : false,
            shown: root.scReadOnlyText ? String(root.scReadOnlyText(o ? o.m.iconText : "", id)) : null});
 }
 return JSON.stringify(out);
})()"""
# Engine's own question "is there a drive to save streaming data on?", what it answers, and what the deck's page makes of it.
NOTICE = """(() => {
 const sic = Planck.librarianController.streamingInterfaceController;
 if (!root.rtBench || root.rtBench.notice === undefined) root.rtBench = {look: null, notice: null};
 const b = root.rtBench;
 if (!b.notice) {
  b.notice = Qt.createQmlObject('import QtQml 2.15; QtObject { property int asked: 0 }', root, 'roNotice');
  sic.showNoSourceAvailableDialog.connect(function() { b.notice.asked++ });
 }
 const before = b.notice.asked;
 sic.checkSourceDriveAvailability();
 return JSON.stringify({signals: b.notice.asked - before});
})()"""
# The stock message box, wherever Engine keeps it: any visible text with its first words.
NOTICE_SHOWN = """(() => {
 let n = 0, hit = "";
 const walk = o => {
  if (!o || n++ > 60000 || hit) return;
  if (typeof o.text === "string" && o.visible && /No source drive available|will not be saved/.test(o.text)) { hit = o.text; return }
  const c = o.children || [];
  for (let i = 0; i < c.length; i++) if (c[i] && c[i].visible !== false) walk(c[i]);
 };
 walk(root.parent || root);
 return JSON.stringify(hit);
})()"""
# The OK of that box, as a tap on it would do.
NOTICE_OK = """(() => {
 let n = 0, done = 0;
 const walk = o => {
  if (!o || n++ > 60000 || done) return;
  if (typeof o.text === "string" && /^ok$/i.test(o.text) && o.visible) {
   for (let p = o; p && !done; p = p.parent) if (typeof p.clicked === "function") { p.clicked(null); done = 1 }
   return;
  }
  const c = o.children || [];
  for (let i = 0; i < c.length; i++) if (c[i] && c[i].visible !== false) walk(c[i]);
 };
 walk(root.parent || root);
 return JSON.stringify(done);
})()"""
# The question as it lies in the picture (0, 0 is the picture's corner whatever way the panel stands), and a finger on one of its buttons.
FIND = """
 let n = 0;
 const find = (o, is) => {
  if (!o || n++ > 60000) return null;
  if (is(o)) return o;
  const c = o.children || [];
  for (let i = 0; i < c.length; i++) { const hit = c[i] && c[i].visible !== false ? find(c[i], is) : null; if (hit) return hit }
  return null;
 };
 const button = name => find(root.parent || root, o => o.objectName === "EngineX_ReadOnlyPrompt_" + name);
"""
QUESTION = """(() => {""" + FIND + """
 const p = root.transformed, out = {picture: [p.width, p.height]};
 for (const name of ["RO", "Normal"]) {
  const b = button(name);
  if (!b) return JSON.stringify(null);
  const a = b.mapToItem(p, 0, 0), z = b.mapToItem(p, b.width, b.height);
  out[name] = [a.x, a.y, z.x, z.y].map(Math.round);
 }
 out.inside = ["RO", "Normal"].every(k => out[k][0] >= 0 && out[k][1] >= 0 && out[k][2] <= p.width && out[k][3] <= p.height && out[k][0] < out[k][2]);
 return JSON.stringify(out);
})()"""
FINGER = """(() => {""" + FIND + """
 if (!root.rtBench || root.rtBench.notice === undefined) root.rtBench = {look: null, notice: null};
 const f = root.rtBench.finger = root.rtBench.finger || Qt.createQmlObject("import QtTest; TestEvent {}", root, "roFinger"), b = button("%s");
 if (!b) return JSON.stringify(false);
 const s = f.touchEvent(b);
 s.%s(0, b, b.width / 2, b.height / 2);
 s.commit();
 return JSON.stringify(true);
})()"""
STATE = "JSON.stringify({drive: root.scMediaRoDrive, id: root.scMediaRoId, mode: root.scReadOnlyMedia, waits: !!root.scMediaRoReq})"


class Check:
    def __init__(self, args):
        self.args, self.failed = args, []

    def ns(self, *cmd: str, check: bool = True) -> subprocess.CompletedProcess:
        return subprocess.run(["nsenter", "-t", str(twin.init_pid_of("A")), "-m", "-n", "-p", "--", *cmd], check=check, capture_output=True, text=True)

    def say(self, ok: bool, text: str) -> None:
        print(("PASS " if ok else "FAIL ") + text, flush=True)
        if not ok:
            self.failed.append(text)

    # --- drives ---------------------------------------------------------------------------------------------------

    def image(self, name: str, fill) -> Path:
        folder = twin.WORK / "drives"
        folder.mkdir(exist_ok=True)
        image, mnt = folder / f"{name}.img", twin.WORK / f"fill-{name}"
        image.unlink(missing_ok=True)
        subprocess.run(["truncate", "-s", "128M", str(image)], check=True)
        subprocess.run(["mkfs.vfat", "-F", "32", "-n", name, str(image)], check=True, stdout=subprocess.DEVNULL)
        mnt.mkdir(exist_ok=True)
        subprocess.run(["mount", "-o", "loop,utf8=1,shortname=mixed", str(image), str(mnt)], check=True)
        try:
            fill(mnt)
        finally:
            subprocess.run(["umount", str(mnt)], check=True)
        return image

    def make_drives(self) -> None:
        specs = [rb_stick.Spec(f"{n}-one", "mp3", bpm=124 + i, seconds=30) for i, n in enumerate(("rkb", "rkb2"))]
        content = twin.WORK / "content"
        shutil.rmtree(content, ignore_errors=True)
        rb_stick.write_stick(content, specs, "device")

        def rkb(mnt):
            shutil.copytree(content, mnt, dirs_exist_ok=True, copy_function=shutil.copyfile)

        def eng(mnt):  # the library rb-bridge makes, without the export it came from: a drive that has only ever been in a player
            rkb(mnt)
            bridge = twin.WORK / "bin/rb-bridge"
            if not bridge.exists():
                bridge.symlink_to("enginex-suite")
            r = subprocess.run([str(bridge), "--mount-path", str(mnt)], capture_output=True, text=True, env={**os.environ, "ENGINEX_HOOK_REMAINING_MS": "17000"})
            assert (mnt / "Engine Library/Database2/m.db").is_file(), r.stdout[-600:] + r.stderr[-600:]
            shutil.rmtree(mnt / "PIONEER")
            for f in (mnt / "Engine Library/Database2").glob(".rb-bridge*"):
                f.unlink()

        def mus(mnt):
            shutil.copytree(content / "Contents", mnt / "Contents", copy_function=shutil.copyfile)
        self.images = [self.image("RKB", rkb), self.image("ENG", eng), self.image("MUS", mus)]
        self.sums = {i.stem: self.sum(i) for i in self.images}

    @staticmethod
    def sum(image: Path) -> str:
        return hashlib.sha256(image.read_bytes()).hexdigest()

    def service(self) -> None:
        root = twin.WORK / "A/root"
        hook = twin.WORK / "bin/edisksd-hook.so"
        if not hook.is_file():
            twin.sh(f'cd "{self.src}" && {"CROSS= " if twin.ARM64 else ""}OUT="{hook}" sh tools/edisksd-hook/build.sh')
        shutil.copy2(hook, twin.WORK / "A/tmp/edisksd-hook.so")
        shutil.copy2(twin.WORK / "bin/enginex-suite", twin.WORK / "A/tmp/rb-bridge-hook")
        self.ns("rm", "-rf", str(root / "run/enginex-hfs-views"))
        self.ns("mount", "--bind", str(twin.WORK / "A/tmp/rb-bridge-hook"), str(root / "usr/local/bin/rb-bridge"))
        self.log = twin.WORK / "drives.log"
        subprocess.Popen(["nsenter", "-t", str(twin.init_pid_of("A")), "-m", "-n", "-p", "--", sys.executable, str(Path(__file__).resolve()), "--drive-service",
                          str(root), str(PORT), *map(str, self.images)], stdout=self.log.open("w"), stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL)
        wait_for(lambda: "ready" in self.log.read_text(), timeout=20, label="the drive service")

    def tell(self, what: str, name: str) -> None:
        self.ns("curl", "-sf", f"http://127.0.0.1:{PORT}/{what}?{name}")

    def mounted(self, name: str) -> str:
        """What the kernel says: "ro", "rw" or "" when the drive is not in; with "+library" when a library of its own lies over it."""
        out, view = "", ""
        for line in self.ns("cat", "/proc/self/mountinfo").stdout.splitlines():
            f = line.split()
            if f[4].endswith(f"/A/root/media/{name}"):
                out = f[5].split(",")[0]
                sup = f[f.index("-") + 3].split(",")[0]
                out = "ro" if "ro" in (out, sup) else "rw"
            elif f"/A/root/media/{name}/Engine" in f[4]:
                view = "+library"
        return out + (view if out else "")

    # --- the players ----------------------------------------------------------------------------------------------

    def sources(self, side: str) -> list[dict]:
        return twin.evj(side, SOURCES)

    def source(self, side: str, name: str) -> dict | None:
        return next((s for s in self.sources(side) if s["name"].split(" (")[0] == name or s["id"].rstrip("/").endswith("/" + name)), None)

    def plug(self, name: str, answer: str) -> str:
        """The drive goes in and the question is answered. Returns what happened to the question."""
        at = time.monotonic()
        self.tell("plug", name)
        came = "no question"
        while time.monotonic() < at + 14:
            s = twin.evj("A", STATE)
            if s["drive"]:
                came = "asked"
                time.sleep(0.6)
                if self.args.shots:
                    self.shot("A", f"question-{name}")
                where = twin.evj("A", QUESTION)
                self.say(bool(where and where["inside"]), f"{name}: the question lies in the picture: {json.dumps(where)}")
                button = {"ro": "RO", "normal": "Normal"}[answer]
                for move in ("press", "release"):
                    twin.evj("A", FINGER % (button, move))
                    time.sleep(0.12)
                break
            if self.mounted(name):
                break
            time.sleep(0.1)
        wait_for(lambda: self.mounted(name), timeout=40, interval=0.2, label=f"{name} mounted")
        self.took = time.monotonic() - at
        wait_for(lambda: self.source("A", name), timeout=40, interval=0.3, label=f"{name} in the sources")
        print(f"PLUG {name}: {came}, in after {self.took:.1f} s as {self.mounted(name)}", flush=True)
        return came

    def choose(self, mode: str) -> None:
        """Read-only media, as chosen in the Settings."""
        self.ns("curl", "-sf", "-X", "POST", f"http://127.0.0.1:8080/v1/enginex/ui?readOnlyMedia={mode}")
        wait_for(lambda: twin.evj("A", STATE)["mode"] == mode, timeout=20, interval=0.3, label=f"the setting {mode}")
        time.sleep(1)

    def at_power_on(self, name: str) -> None:
        """The player is switched on with the drive in: Engine asks for the mount before its page can ask anybody."""
        subprocess.run(twin.ns_chroot_cmd("A", "pkill -TERM -f '^/usr/Engine/Engine' 2>/dev/null; sleep 2; pkill -KILL -f '^/usr/Engine/Engine' 2>/dev/null; true"), check=False)
        self.pull_dead(name)
        self.tell("plug", name)
        twin.start_services("A", self.src)
        twin.wait_engine_ready("A")
        wait_for(lambda: self.mounted(name), timeout=60, interval=0.3, label=f"{name} mounted at the start")
        wait_for(lambda: self.source("A", name), timeout=60, interval=0.5, label=f"{name} in the sources")
        print(f"POWER-ON {name}: in as {self.mounted(name)}, question {twin.evj('A', STATE)['drive'] or 'none'}", flush=True)

    def pull_dead(self, name: str) -> None:
        self.tell("pull", name)
        wait_for(lambda: not self.mounted(name), timeout=40, interval=0.3, label=f"{name} gone")

    def screens(self) -> None:
        """The question over whatever is on the screen."""
        opened = {
            "browser": "root.rtTr('/GUI/ShowBrowseView').state = true; 'b'",
            "sources": "PlanckGUI.views.sourceScreenView.onQuickSourceButtonClicked(); 's'",
            "control-center": "PlanckGUI.views.controlCenter.open ? PlanckGUI.views.controlCenter.open() : (PlanckGUI.views.controlCenter.visible = true); 'c'",
        }
        for name, js in opened.items():
            try:
                twin.ev("A", js)
            except RuntimeError as e:
                print("SCREEN", name, "did not open:", str(e)[:200], flush=True)
                continue
            time.sleep(1.5)
            self.shot("A", f"screen-{name}-before")
            self.tell("plug", "MUS")
            try:
                wait_for(lambda: twin.evj("A", STATE)["drive"], timeout=6, label="the question")
                time.sleep(1.0)
                self.shot("A", f"screen-{name}-question")
                print("SCREEN", name, "asked", flush=True)
            except AssertionError:
                print("SCREEN", name, "no question", flush=True)
            wait_for(lambda: self.mounted("MUS"), timeout=20, interval=0.3, label="MUS mounted")
            twin.ev("A", "root.rtTr('/GUI/ShowBrowseView').state = false; if (PlanckGUI.views.sourceScreenView.visible) PlanckGUI.views.sourceScreenView.close(); Planck.getProperty('/GUI/CloseDialogs').translator.state = true; 'shut'")
            time.sleep(1)
            self.pull("MUS")

    def pull(self, name: str) -> None:
        self.tell("pull", name)
        wait_for(lambda: not self.mounted(name) and not self.source("A", name), timeout=40, interval=0.3, label=f"{name} gone")

    def shot(self, side: str, name: str) -> None:
        """What the panel gets (panel_shot.c), turned back as the DJ sees it."""
        from PIL import Image
        folder, tmp = twin.WORK / "out/shots", twin.WORK / side / "tmp"
        folder.mkdir(parents=True, exist_ok=True)
        raw = tmp / "panel-shot.rgba"
        raw.unlink(missing_ok=True)
        (tmp / "panel-shot.want").touch()
        twin.ev(side, "root.transformed.opacity = 0.999; Qt.callLater(() => { root.transformed.opacity = 1 }); 'draw'")
        wait_for(raw.is_file, timeout=20, interval=0.05, label="a frame")
        data = raw.read_bytes()
        size = int.from_bytes(data[:4], "little"), int.from_bytes(data[4:8], "little")
        picture = Image.frombytes("RGBA", size, data[8:]).convert("RGB").transpose(Image.Transpose.FLIP_TOP_BOTTOM)
        picture.rotate(self.args.panel, expand=True).save(folder / f"{side}-{name}.png")

    def look(self, name: str, how: str) -> None:
        """Both players' source list for the drive."""
        kernel = self.mounted(name)
        a = self.source("A", name)
        try:
            b = wait_for(lambda: self.source("B", name), timeout=25, interval=0.5, label="on B")
        except AssertionError:
            b = None
        print(f"LOOK {name} {how}: kernel {kernel} | A {json.dumps(a)} | B {json.dumps(b)}", flush=True)
        want = "Read-only" if kernel.startswith("ro") else ""
        shown = lambda s: s and (s["shown"] if s["shown"] is not None else s["icon"])  # noqa: E731
        self.say(shown(a) == want, f"{name} {how}: A says {shown(a)!r}, wanted {want!r}")
        self.say(b is not None and shown(b) == want, f"{name} {how}: B says {shown(b) if b else 'no such drive'!r}, wanted {want!r}")
        if self.args.shots:
            for side in "AB":
                twin.ev(side, "if (!PlanckGUI.views.sourceScreenView.visible) PlanckGUI.views.sourceScreenView.onQuickSourceButtonClicked(); 'open'")
            time.sleep(1.5)
            for side in "AB":
                self.shot(side, f"sources-{name}-{how}")
                twin.ev(side, "if (PlanckGUI.views.sourceScreenView.visible) PlanckGUI.views.sourceScreenView.close(); 'shut'")

    def select(self, side: str, name: str) -> None:
        twin.ev(side, "const b = Planck.librarianController.browserSourceControllerPtr(); "
                      f"b.select(b.connectedSourceModel().index({self.source(side, name)['i']}, 0)); 'selected'")

    def notice(self, side: str, label: str) -> str:
        """What a DJ sees who goes to TIDAL now: Engine asks for a drive to save to, and the deck's page answers or passes the question on.
        Returns the first words of the box that is up, "" for none."""
        twin.evj(side, NOTICE)
        before = twin.evj(side, "JSON.stringify(root.rtBench.notice.asked)")
        was = next((s for s in self.sources(side) if s["current"]), None)
        twin.ev(side, "root.rtTr('/GUI/ShowBrowseView').state = true; Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string = CollectionCategoryStreaming;"
                      " Planck.getProperty('/Client/Librarian/Collections').translator.string = CollectionNameStreamingPlaylists; root.scOpen('tidal'); 'tidal'")
        time.sleep(5)
        asked = twin.evj(side, "JSON.stringify(root.rtBench.notice.asked)") - before
        shown = twin.evj(side, NOTICE_SHOWN)
        print(f"NOTICE {side} {label}: Engine asked {asked} times, shown {shown}; the source was {was['name'] if was else None}, is "
              f"{[s['name'] for s in self.sources(side) if s['current']]}", flush=True)
        if self.args.shots:
            self.shot(side, "tidal-" + label.replace(" ", "-"))
        for _ in range(4):
            if not twin.evj(side, NOTICE_OK):
                break
            time.sleep(0.6)
        print("   the box is", "still there" if twin.evj(side, NOTICE_SHOWN) else "gone", flush=True)
        return shown

    def go_online(self) -> None:
        """A stand-in for TIDAL and for the network's manager in each player's own network, and an invented login (as dj_set.py has it)."""
        real = twin.ns_chroot_cmd

        def with_stand_in(side: str, inner: str) -> list[str]:
            if inner.startswith("exec /tmp/stream-sync "):
                inner += f" --tidal-api-url http://127.0.0.1:{TIDAL} --tidal-auth-url http://127.0.0.1:{TIDAL} --relay-url ''"
            return real(side, inner)
        twin.ns_chroot_cmd = with_stand_in
        song = twin.WORK / "stream.flac"
        if not song.is_file():
            subprocess.run(["ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "aevalsrc='0.5*sin(400*PI*t)*lt(mod(t,0.5),0.1)':s=44100:d=60", "-ac", "2",
                            "-c:a", "flac", str(song)], check=True)
        started = twin.start_services

        def online_first(side, *a, **k):
            d = twin.WORK / side
            ns = ["ip", "netns", "exec", twin.SIDE_CFG[side]["netns"]]
            subprocess.Popen([*ns, sys.executable, "-I", str(PACKER / "tidal-stems-mock.py"), str(TIDAL), str(song), str(d / "logs/tidal.log"), "60"],
                             stdout=subprocess.DEVNULL, stderr=(d / "logs/mock.err").open("w"))
            subprocess.Popen([sys.executable, "-I", str(PACKER / "fake-connman.py"), str(d / "run/dbus/system_bus_socket"), str(d / "logs/connman.log")],
                             stdout=subprocess.DEVNULL, stderr=(d / "logs/connman.err").open("w"))
            (d / "hosts").write_text("127.0.0.1 localhost\n127.0.0.1 ipv4.connman.inmusicbrands.com ipv6.connman.inmusicbrands.com\n")
            subprocess.run(["nsenter", "-t", str(twin.init_pid_of(side)), "-m", "--", "mount", "--bind", str(d / "hosts"), str(d / "root/etc/hosts")], check=False)
            login = {"provider": "TIDAL", "providerType": "TIDAL", "accessToken": "sandbox-access", "refreshToken": "sandbox-refresh"}
            (d / "data/StreamingAccounts.json").write_text(json.dumps({"TIDAL": json.dumps(login)}))
            conf = d / "data/enginex/ui/settings.conf"
            conf.write_text(conf.read_text() + "sources=tidal\nscope=tidal\n" + (f"read_only_media={self.args.setting}\n" if self.args.setting else ""))
            return started(side, *a, **k)
        twin.start_services = online_first
        command = twin.engine_command
        twin.engine_command = lambda sdir, extra_env="", extra_args="": (  # as engine-ui-guard starts it on a deck
            (sdir / "data/enginex/stream-save").mkdir(parents=True, exist_ok=True) or
            command(sdir, extra_env, f"-extraDriveDir=/data/enginex/stream-save -demoDriveDir=/usr/Engine/Content/DemoDevice {extra_args}"))

    # --- the run --------------------------------------------------------------------------------------------------

    def run(self) -> None:
        self.src, _ = twin.prepare_build_source(local=True)
        os.environ["SHADOW_TWIN_PANEL"] = str(self.args.panel)
        lens = twin.WORK / "bin/panel-shot.so"
        lens.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run([twin.CC, "-O2", "-shared", "-fPIC", "-Wall", "-Wextra", "-o", str(lens), str(HERE / "panel_shot.c"), "-ldl"], check=True)
        os.environ["SHADOW_TWIN_PRELOAD"] = str(lens)
        self.go_online()
        if not self.args.attach:
            twin.cmd_up(argparse.Namespace(ref=None, fetch=False, local=True, build_hook=True, delay_ms=2.0, jitter_ms=1.1, mode="auto", minimal=False,
                                           prebuilt=self.args.reuse))
        self.make_drives()
        self.service()
        time.sleep(3)
        stands = twin.evj("A", "JSON.stringify([root.width, root.height, root.transformed.width, root.transformed.height, planckQuickView.screenRotation])")
        print("A", twin.evj("A", STATE), "panel, picture and turn", stands, flush=True)
        assert stands == ([800, 1280, 1280, 800] if self.args.panel % 180 else [1280, 800, 1280, 800]) + [self.args.panel - 360 if self.args.panel > 180 else self.args.panel], stands
        if not self.args.setting:  # nothing chosen: a drive goes in at once, as with the official software
            came = self.plug("MUS", "normal")
            self.say(came == "no question" and self.took < 5, f"MUS, nothing chosen: {came}, in after {self.took:.1f} s")
            self.say(self.mounted("MUS").startswith("rw"), "MUS, nothing chosen: writable as with the official software")
            self.look("MUS", "nothing chosen")
            self.pull("MUS")
            self.sums["MUS"] = self.sum(next(i for i in self.images if i.stem == "MUS"))
        self.choose("ask")
        if self.args.screens:
            self.screens()
            return
        self.notice("A", "no drive")
        self.notice("B", "no drive")
        for name in self.args.drives.split(","):
            came = self.plug(name, "ro")
            self.say(came == "asked", f"{name}: {came}")
            self.look(name, "answered read-only")
            self.select("A", name)
            time.sleep(2)
            self.notice("A", f"{name} read-only, the source")
            b = self.source("B", name)
            if b:
                self.select("B", name)
                time.sleep(2)
                self.notice("B", f"{name} read-only on A, the source")
            self.pull(name)
            self.notice("A", f"{name} just gone")
            self.at_power_on(name)
            self.say(self.mounted(name).startswith("ro"), f"{name}: in at power-on, read-only as answered before: {self.mounted(name)}")
            self.look(name, "at power-on")
            self.select("A", name)
            time.sleep(2)
            box = self.notice("A", f"{name} at power-on, the source")
            how = self.mounted(name)  # writable, or its library lies on the deck: what TIDAL needs is saved, and there is nothing to say
            kept = not how.startswith("ro") or "+library" in how
            self.say(("No source drive" in box) == (not kept), f"{name}: going to TIDAL then, {how}: {box or 'no message'}")
            self.pull(name)
            self.say(self.sum(next(i for i in self.images if i.stem == name)) == self.sums[name], f"{name}: not one byte written")


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--shots", action="store_true")
    ap.add_argument("--drives", default="RKB,ENG,MUS")
    ap.add_argument("--setting", default="", help="read_only_media at the start: ask, always or normal (default: nothing chosen)")
    ap.add_argument("--panel", type=int, default=270, choices=(0, 90, 180, 270), help="how the panel stands (twin.py, SHADOW_TWIN_PANEL); default: as on the players")
    ap.add_argument("--screens", action="store_true", help="only: the question over the browser, the source screen and the Control Center (pictures)")
    ap.add_argument("--report-only", action="store_true")
    ap.add_argument("--keep", action="store_true")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run of this work directory built")
    ap.add_argument("--attach", action="store_true", help="the two players of an earlier --keep are still up")
    args = ap.parse_args()
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    c = Check(args)
    try:
        c.run()
    finally:
        out = twin.WORK / "out"
        out.mkdir(exist_ok=True)
        for f in (twin.WORK / "drives.log", *(twin.WORK / s / "logs" / n for s in "AB" for n in ("engine.log", "stream-sync.log"))):
            if f.is_file():
                shutil.copy2(f, out / ("-".join(f.parts[-3::2]) if f.parent.name == "logs" else f.name))
        if not args.keep:
            twin.cmd_down(argparse.Namespace(clean=False, purge=False))
    print(f"{len(c.failed)} failed", *c.failed, sep="\n  ")
    return 0 if args.report_only or not c.failed else 1


if __name__ == "__main__":
    sys.exit(main())
