#!/usr/bin/env python3
"""The playlist buttons A B C of the library (#601) on one model, in the real Engine, with a finger and two drives of the bench's own.

    SHADOW_TWIN_WORK=/var/tmp/pb-JP07 SHADOW_TWIN_BOARD=JP07 SHADOW_TWIN_PANEL=270 \
        flock /var/lock/enginex-card0.lock python3 tools/shadow-twin/check_playlist_buttons.py --pictures DIR

Panel: 270 on the players, SC LIVE 4 and PRIME GO, 90 on PRIME 4 and Mixstream Pro. Without --pictures nothing is drawn and the card is not needed.
--ask: is the official Playlist Bank there on this model, and do Store, Recall and Remove work, also after another start of Engine.
--room: UI Scale 90, 100 and 110 in four languages: nothing in the library's bar lies on anything else or leaves the screen.
--switch: the switch under Profile, Library, with a finger, in four languages.
Without either: every gesture and state of the buttons, drives pulled and put back, another start of Engine, a streaming service, the switch.
A line says FAIL when something is not so; exit code 1 then."""
import argparse
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import time
import uuid
from contextlib import closing
from pathlib import Path

from PIL import Image

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import check_eject  # noqa: E402
import check_track_screen as page  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import list_sources, wait_for, wait_ui_pack_ready  # noqa: E402

SIDE = check_eject.SIDE
FIRST, SECOND = "CARD", "SECOND"
LONG = "Peak Time Favourites of the Whole Long Summer 2026"
GERMAN = "Donnerstagnachtunterhaltungsmusikzusammenstellung"
TIDAL = 9100
PACKER = HERE.parent / "az01-packer"
BUTTON = "EngineX_PlaylistButton"
# The library's bar: every part of it, our buttons, and every text that is drawn in it.
BAR = """
 const bar = find(top, o => o.objectName === "BrowserViewLeft");
 if (!bar) return JSON.stringify({why: "no library bar"});
 const items = [], buttons = [], texts = [];
 for (const c of bar.children) if (c.visible && c.width > 0 && c.height > 0) items.push([String(c.objectName || String(c).split("_QML")[0].split("(")[0]), box(c)]);
 for (const x of "ABC") { const o = find(top, i => i.objectName === "EngineX_PlaylistButton" + x); if (o) buttons.push([x, box(o)]) }
 const go = (o, clip) => {
  if (!o || o.visible === false || o.opacity === 0) return;
  const b = box(o);
  if (o.clip) clip = [Math.max(clip[0], b[0]), Math.max(clip[1], b[1]), Math.min(clip[2], b[2]), Math.min(clip[3], b[3])];
  if (typeof o.text === "string" && o.text !== "" && o.font !== undefined && o.paintedWidth !== undefined && o.children.length < 3) {
   const w = Math.min(Math.ceil(o.paintedWidth), b[2] - b[0]);
   const x0 = o.horizontalAlignment === Text.AlignRight ? b[2] - w : o.horizontalAlignment === Text.AlignHCenter ? Math.round((b[0] + b[2] - w) / 2) : b[0];
   const r = [Math.max(x0, clip[0]), Math.max(b[1], clip[1]), Math.min(x0 + w, clip[2]), Math.min(b[3], clip[3])];
   if (r[2] - r[0] > 1) texts.push([o.text.slice(0, 40), r, !!o.truncated]);
  }
  for (const c of Array.from(o.children || [])) go(c, clip);
 };
 go(bar, [0, 0, p.width, p.height]);
 const header = find(bar, o => o.objectName === "ListName", true);
 return JSON.stringify({panel: [p.width, p.height], items: items, buttons: buttons, texts: texts, name: header ? String(header.headerListName) : ""});
"""
JS = """(() => {""" + page.HELP + """ %s })()"""
# What the official software says about its own Playlist Bank.
ASK = """
 const c = Planck.librarianController.playlistBankController, out = {board: String(Config.device.name), controller: !!c, keyboard: !!Planck.playlistBankKeyboardFeature, props: {}};
 for (const kind of ["Recall", "Store", "Remove", "Loaded"]) for (const b of ["A", "B", "C"]) {
  const p = Planck.getProperty("/Client/Librarian/PlaylistBank/" + kind + b);
  out.props[kind + b] = p && p.translator ? [String(p.translator.valueType), !!p.translator.state, !!p.translator.flashing] : null;
 }
 out.busy = c ? !!c.playlistBankRecallInProgress : null;
 return JSON.stringify(out);
"""
# Which list is on the screen, and what the official software shows of the bank.
SHOWN = """
 const g = p => (Planck.getProperty(p) || {}).translator;
 const header = find(top, o => o.objectName === "ListName", true);
 const cc = Planck.librarianController.currentCollectionController, m = cc ? cc.collectionModel : null;
 const rows = [];
 for (let i = 0; m && i < Math.min(3, m.rowCount()); i++) { for (const r of [257, 258, 259, 260, 261]) { const v = m.data(m.index(i, 0), r); if (v && typeof v === "string" && v.length > 2) { rows.push(v.slice(0, 30)); break } } }
 const messages = [];
 const go = o => { if (!o || o.visible === false || o.opacity === 0) return; if (typeof o.text === "string" && /Playlist Bank|unavailable|unassigned/i.test(o.text)) messages.push(o.text.slice(0, 80)); for (const c of Array.from(o.children || [])) go(c) };
 go(top);
 return JSON.stringify({view: String(g("/Client/Librarian/Collections").string), list: header ? String(header.headerListName) : "", count: m ? m.rowCount() : 0, rows: rows, said: messages,
  loaded: ["A", "B", "C"].map(b => { const t = g("/Client/Librarian/PlaylistBank/Loaded" + b); return t ? [!!t.state, !!t.flashing] : null })});
"""


class Banks(check_eject.Eject):
    failed = 0
    taken = 0
    helpers: list = []  # the stand-ins: they run outside the player's process namespace, so ending the player leaves them

    def say(self, ok: bool, text: str, more="") -> bool:
        print(f"{'PASS' if ok else 'FAIL'} {text}{'' if ok else '  ' + json.dumps(more, ensure_ascii=False)}", flush=True)
        self.failed += not ok
        return ok

    def js(self, body: str, timeout: float = 20.0):
        return twin.evj(SIDE, JS % body, timeout=timeout)

    # --- the two drives ---------------------------------------------------------------------------------------------

    def library(self, name: str, lists: dict[str, int]) -> Path:
        """An Engine library (the official schema) on a drive of its own, with these lists and so many songs of its own in each."""
        image, content, mnt = twin.WORK / "drives" / f"{name}.img", twin.WORK / f"content-{name}", twin.WORK / f"fill-{name}"
        image.parent.mkdir(parents=True, exist_ok=True)
        shutil.rmtree(content, ignore_errors=True)
        music, folder = content / "Music", content / "Engine Library/Database2"
        music.mkdir(parents=True)
        folder.mkdir(parents=True)
        shutil.copyfile(self.demo() / "Engine Library/Database2/m.db", folder / "m.db")
        os.chmod(folder / "m.db", 0o644)
        own = str(uuid.uuid5(uuid.NAMESPACE_DNS, name))
        total = sum(lists.values())
        for n in range(total):
            subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", f"sine=frequency={220 + 40 * n}:duration=20", "-ac", "2", "-b:a", "128k", str(music / f"{name.lower()}{n:02d}.mp3")], check=True)
        with closing(sqlite3.connect(folder / "m.db")) as db:
            for table in ("PlaylistEntity", "Playlist", "PerformanceData", "Track", "AlbumArt", "Pack"):
                db.execute("DELETE FROM " + table)
            db.execute("UPDATE Information SET uuid = ?", (own,))
            ids = []
            for n in range(total):
                file = f"{name.lower()}{n:02d}.mp3"
                row = {"playOrder": n + 1, "length": 20, "bpm": 100 + n, "bpmAnalyzed": 100.0 + n, "year": 2026, "path": "../Music/" + file, "filename": file, "bitrate": 128,
                       "fileBytes": (music / file).stat().st_size, "title": f"{name.title()} Song {n + 1:02d}", "artist": "Bench", "key": n % 24, "isPlayed": 0, "fileType": "mp3", "isAnalyzed": 0,
                       "isAvailable": 1, "isMetadataOfPackedTrackChanged": 0, "isPerfomanceDataOfPackedTrackChanged": 0, "isMetadataImported": 1, "dateAdded": 1700000000 + n, "isBeatGridLocked": 0}
                ids.append(db.execute(f"INSERT INTO Track({','.join(row)}) VALUES({','.join('?' * len(row))})", list(row.values())).lastrowid)
            at, before = 0, 0
            for title, count in lists.items():
                list_id = db.execute("INSERT INTO Playlist(title, parentListId, isPersisted, nextListId, lastEditTime, isExplicitlyExported) VALUES(?, 0, 1, 0, 1700000000, 1)", (title,)).lastrowid
                if before:
                    db.execute("UPDATE Playlist SET nextListId = ? WHERE id = ?", (list_id, before))
                before, after = list_id, 0
                for t in reversed(ids[at:at + count]):
                    after = db.execute("INSERT INTO PlaylistEntity(listId, trackId, databaseUuid, nextEntityId, membershipReference) VALUES(?, ?, ?, ?, 0)", (list_id, t, own, after)).lastrowid
                at += count
            db.commit()
        image.unlink(missing_ok=True)
        subprocess.run(["truncate", "-s", "300M", str(image)], check=True)
        subprocess.run(["mkfs.exfat", "-L", name, str(image)], check=True, stdout=subprocess.DEVNULL)
        mnt.mkdir(exist_ok=True)
        subprocess.run(["mount", "-o", "loop", str(image), str(mnt)], check=True)
        try:
            shutil.copytree(content, mnt, dirs_exist_ok=True, copy_function=shutil.copyfile)
        finally:
            subprocess.run(["umount", str(mnt)], check=True)
        shutil.rmtree(content)
        return image

    def service(self, image: Path) -> None:
        root, tmp = twin.WORK / SIDE / "root", twin.WORK / SIDE / "tmp"
        hook = twin.WORK / "bin/edisksd-hook.so"
        if not hook.is_file():
            twin.sh(f'cd "{self.build[0]}" && {"CROSS= " if twin.ARM64 else ""}OUT="{hook}" sh tools/edisksd-hook/build.sh')
        shutil.copy2(hook, tmp / "edisksd-hook.so")
        shutil.copy2(twin.WORK / "bin/enginex-suite", tmp / "suite")
        self.in_ns("cp", "-f", str(tmp / "suite"), str(root / "usr/local/bin/enginex-suite"))
        for name in ("rb-bridge", "engine-guardian"):
            self.in_ns("mount", "--bind", str(tmp / "suite"), str(root / "usr/local/bin" / name))
        images = [image, self.library(SECOND, {"Openers": 3, "Closers": 2})]
        log = twin.WORK / "drives.log"
        subprocess.Popen(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-m", "-n", "-p", "--", sys.executable, str(HERE / "check_eject.py"), "--drive-service",
                          str(root), str(check_eject.PORT), "exfat", "new", *map(str, images)], stdout=log.open("w"), stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL)
        wait_for(lambda: "ready" in log.read_text(), timeout=20, label="the drive service")

    def make_card(self) -> Path:
        return self.library(FIRST, {"Warm Up": 4, LONG: 5, GERMAN: 1})

    def go_online(self) -> None:
        """A stand-in for TIDAL and for the network's manager in the player's own network, and an invented login (as check_read_only_drive.py)."""
        real = twin.ns_chroot_cmd

        def with_stand_in(side: str, inner: str) -> list[str]:
            if inner.startswith("exec /tmp/stream-sync "):
                inner += f" --tidal-api-url http://127.0.0.1:{TIDAL} --tidal-auth-url http://127.0.0.1:{TIDAL} --relay-url ''"
            return real(side, inner)
        twin.ns_chroot_cmd = with_stand_in
        song = twin.WORK / "stream.flac"
        if not song.is_file():
            subprocess.run(["ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=500:duration=20", "-ac", "2", "-c:a", "flac", str(song)], check=True)
        d = twin.WORK / SIDE
        ns = ["ip", "netns", "exec", twin.SIDE_CFG[SIDE]["netns"]]
        self.helpers = [
            subprocess.Popen([*ns, sys.executable, "-I", str(PACKER / "tidal-stems-mock.py"), str(TIDAL), str(song), str(d / "logs/tidal.log"), "20"],
                             stdout=subprocess.DEVNULL, stderr=(d / "logs/mock.err").open("w")),
            subprocess.Popen([sys.executable, "-I", str(PACKER / "fake-connman.py"), str(d / "run/dbus/system_bus_socket"), str(d / "logs/connman.log")],
                             stdout=subprocess.DEVNULL, stderr=(d / "logs/connman.err").open("w"))]
        (d / "hosts").write_text("127.0.0.1 localhost\n127.0.0.1 ipv4.connman.inmusicbrands.com ipv6.connman.inmusicbrands.com\n")
        self.in_ns("mount", "--bind", str(d / "hosts"), str(d / "root/etc/hosts"))
        (d / "data/StreamingAccounts.json").write_text(json.dumps({"TIDAL": json.dumps({"provider": "TIDAL", "providerType": "TIDAL", "accessToken": "sandbox-access", "refreshToken": "sandbox-refresh"})}))
        conf = d / "data/enginex/ui/settings.conf"
        conf.write_text(conf.read_text() + "sources=tidal\nscope=tidal\n")

    def begin(self) -> None:
        if twin.GEN2:  # its own root draws offscreen here, and then an upright screen, which no SC LIVE has: give it the panel's 1280 x 800
            (twin.WORK / SIDE / "tmp/screen.json").write_text('{"screens":[{"name":"panel","x":0,"y":0,"width":1280,"height":800,"logicalDpi":96,"logicalBaseDpi":96,"dpr":1}]}\n')
            os.environ["SHADOW_TWIN_ENV"] = "QT_QPA_PLATFORM=offscreen:configfile=/tmp/screen.json"
        if self.args.pictures:
            lens = twin.WORK / "bin/panel-shot.so"
            if not lens.is_file():
                subprocess.run([twin.CC, "-O2", "-shared", "-fPIC", "-Wall", "-Wextra", "-o", str(lens), str(HERE / "panel_shot.c"), "-ldl"], check=True)
            os.environ["SHADOW_TWIN_PRELOAD"], os.environ["SHADOW_TWIN_NO_DRAW"] = str(lens), "0"
        self.go_online()
        super().begin()

    def drive(self, what: str, name: str) -> None:
        subprocess.run(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-m", "-n", "-p", "--", "curl", "-sf", f"http://127.0.0.1:{check_eject.PORT}/{what}?{name}"], check=True)

    def is_in(self, name: str) -> bool:
        return any(line.split()[4].endswith(f"/{SIDE}/root/media/{name}") for line in self.in_ns("cat", "/proc/self/mountinfo").stdout.splitlines())

    def listed(self, name: str) -> bool:
        mine = [x for x in list_sources(SIDE) if f":{name}" in json.dumps(x)]
        return bool(mine) and "Checking Device" not in json.dumps(mine)

    def plug(self, name: str = FIRST) -> None:  # noqa: the bench's own
        if not self.is_in(name):
            self.drive("pull", name)
            time.sleep(0.4)
            self.drive("plug", name)
        wait_for(lambda: self.is_in(name), timeout=40, interval=0.2, label=f"{name} is in")
        wait_for(lambda: self.listed(name), timeout=40, interval=0.3, label=f"{name} is looked through")
        time.sleep(0.5)

    def pull(self, name: str) -> None:
        self.drive("pull", name)
        wait_for(lambda: not self.is_in(name), timeout=30, interval=0.2, label=f"{name} is out")
        time.sleep(1.5)

    # --- what a DJ does ---------------------------------------------------------------------------------------------

    def finger(self, what: str, held: float = 0.12) -> bool:
        if not twin.evj(SIDE, page.FINGER % (what, "press")):
            return False
        time.sleep(held)
        return twin.evj(SIDE, page.FINGER % (what, "release"))

    def touch_text(self, text: str, held: float = 0.12) -> bool:
        return self.finger(f"find(top, o => typeof o.text === 'string' && o.visible && o.text === {json.dumps(text)})", held)

    def shown(self) -> dict:
        return self.js(SHOWN)

    def library_view(self) -> None:
        twin.ev(SIDE, "root.rtTr('/GUI/ShowBrowseView').state = true; 'browse'")
        time.sleep(0.8)

    def pick_source(self, name: str) -> None:
        sources = list_sources(SIDE)
        index = next(x["i"] for x in sources if f":{name}" in json.dumps(x))
        twin.ev(SIDE, f"const b = Planck.librarianController.browserSourceControllerPtr(); b.select(b.connectedSourceModel().index({index}, 0)); root.rtTr('/GUI/ShowBrowseView').state = true; 'sel'")
        time.sleep(1.5)

    def open_list(self, source: str, title: str) -> dict:
        """The drive, its playlists, and a finger on the list."""
        self.pick_source(source)
        twin.ev(SIDE, "root.rtTr('/Client/Librarian/Collections').string = 'Craylist'; 'lists'")
        time.sleep(1.2)
        wait_for(lambda: self.touch_text(title), timeout=15, interval=0.5, label=f"the list {title} of {source} on the screen")
        time.sleep(1.5)
        return self.shown()

    def open_prepare(self) -> dict:
        twin.ev(SIDE, "root.rtTr('/Client/Librarian/Collections').string = 'Preparelist'; 'prepare'")
        time.sleep(1.5)
        return self.shown()

    def bank(self, kind: str, letter: str, wait: float = 2.0) -> dict:
        """What the hardware button does (PlaylistBank.qml)."""
        twin.ev(SIDE, f"Planck.getProperty('/Client/Librarian/PlaylistBank/{kind}{letter}').translator.trigger(); '{kind}{letter}'")
        time.sleep(wait)
        return self.shown()

    @staticmethod
    def is_list(got: dict, source: str, first: int, count: int) -> bool:
        return got["count"] == count and bool(got["rows"]) and got["rows"][0].replace(" ", "") == f"{source.title()}Song{first:02d}"

    def quit_properly(self) -> None:
        """Turn Off: Engine writes its settings down and ends."""
        old = self.engine()
        twin.ev(SIDE, "Qt.callLater(() => Planck.quit(QuitReasons.Poweroff, true)); 'off'")
        wait_for(lambda: not any(os.path.exists(f"/proc/{pid}") and Path(f"/proc/{pid}/status").read_text().find("State:\tZ") < 0 for pid in old), timeout=60, label="Engine is off")

    def restart(self, properly: bool = True) -> None:
        old = self.engine()
        if properly:
            self.quit_properly()
        for pid in old:
            try:
                os.kill(int(pid), 9)
            except ProcessLookupError:
                pass
        wait_for(lambda: not any(os.path.exists(f"/proc/{pid}") for pid in old), timeout=60, label="Engine is gone")
        (twin.WORK / SIDE / "data/enginex/ui/boot-ready").unlink(missing_ok=True)
        subprocess.run(twin.ns_chroot_cmd(SIDE, "/etc/enginex/engine-ui-guard pre"), check=True)
        (twin.WORK / SIDE / "tmp/ui-eval.js").write_text("noop\nvoid 0;\n")  # or the new Engine reads "turn off" again and obeys
        twin.start_engine(SIDE)
        wait_ui_pack_ready(SIDE, evj_fn=check_eject.console_ready if not twin.PLAYER else None, max_wait=300)
        time.sleep(3)

    # --- the first question -----------------------------------------------------------------------------------------

    def ask_engine(self) -> None:
        self.plug(FIRST)
        self.plug(SECOND)
        self.library_view()
        got = self.js(ASK)
        print("     ", json.dumps(got), flush=True)
        self.say(got["controller"] and all(got["props"].values()), f"{got['board']}: the controller and all twelve properties are there", got)
        if not got["controller"]:
            return
        first = self.open_list(FIRST, "Warm Up")
        print("      opened:", json.dumps(first), flush=True)
        self.say(self.is_list(first, FIRST, 1, 4), "a list of the first drive is opened with a finger", first)
        stored = self.bank("Store", "A")
        print("      stored:", json.dumps(stored), flush=True)
        self.say(stored["loaded"][0][0] and not stored["said"], "Store A: its light is on", stored)
        other = self.open_list(SECOND, "Openers")
        print("      elsewhere:", json.dumps(other), flush=True)
        self.say(self.is_list(other, SECOND, 1, 3), "another list of the second drive is open", other)
        back = self.bank("Recall", "A", 3.0)
        print("      recalled:", json.dumps(back), flush=True)
        self.say(self.is_list(back, FIRST, 1, 4), "Recall A opens the saved list", back)
        for properly in (True, False):
            self.restart(properly)
            self.plug(FIRST)
            self.plug(SECOND)
            self.open_list(SECOND, "Closers")
            again = self.bank("Recall", "A", 4.0)
            print("      after a restart:", json.dumps(again), flush=True)
            self.say(self.is_list(again, FIRST, 1, 4), f"after {'Turn Off' if properly else 'a power cut'} and a start, Recall A opens the saved list", again)
        gone = self.bank("Remove", "A")
        print("      removed:", json.dumps(gone), flush=True)
        self.say(not gone["loaded"][0][0], "Remove A: its light is off", gone)
        empty = self.bank("Recall", "A")
        print("      empty:", json.dumps(empty), flush=True)
        self.say(any("unassigned" in t for t in empty["said"]), "an empty one shows the official message", empty)

    # --- pictures and fingers -------------------------------------------------------------------------------------------

    def picture(self, name: str) -> None:
        """What the panel gets (panel_shot.c), turned back as the DJ sees it."""
        if not self.args.pictures:
            return
        self.taken += 1
        out = self.args.pictures / f"{twin.BOARD}-{self.taken:02d}-{name}.png"
        tmp = twin.WORK / SIDE / "tmp"
        raw = tmp / "panel-shot.rgba"
        raw.unlink(missing_ok=True)
        (tmp / "panel-shot.want").touch()
        twin.ev(SIDE, "root.transformed.opacity = 0.999; Qt.callLater(() => { root.transformed.opacity = 1 }); 'draw'")
        try:
            wait_for(raw.is_file, timeout=3, interval=0.02, label="a frame")
        except AssertionError:  # nothing on the screen changed: Engine draws no new frame
            try:
                shutil.copy2(twin.grab_one(SIDE, name)[0], out)
            except (TimeoutError, RuntimeError) as e:
                print("      no picture:", name, str(e)[:80], flush=True)
            return
        time.sleep(0.25)
        data = raw.read_bytes()
        size = int.from_bytes(data[:4], "little"), int.from_bytes(data[4:8], "little")
        picture = Image.frombytes("RGBA", size, data[8:]).convert("RGB").transpose(Image.Transpose.FLIP_TOP_BOTTOM)
        picture.rotate(int(os.environ.get("SHADOW_TWIN_PANEL", "0")), expand=True).save(out)

    def touch(self, *steps) -> None:
        """Each step: (milliseconds after the one before, finger, "press" | "move" | "release", object name, x in widths, y in heights).
        A timer in Engine plays them as one touch sequence, so that the times are what they say however long the host takes to answer:
        a tap must not turn into a hold because this bench was slow."""
        got = self.js("""
 if (!root.rtBench) root.rtBench = {};
 const b = root.rtBench, steps = %s, named = {};
 b.finger = b.finger || Qt.createQmlObject("import QtTest; TestEvent {}", root, "tsFinger");
 for (const s of steps) if (!named[s[3]]) { named[s[3]] = find(top, x => x.objectName === s[3]); if (!named[s[3]]) return JSON.stringify(s[3]) }
 b.clock = b.clock || Qt.createQmlObject("import QtQml; Timer {}", root, "tsClock");
 const clock = b.clock, down = {};
 let at = 0;
 b.sequence = b.sequence && Object.keys(b.down || {}).length ? b.sequence : b.finger.touchEvent(root);
 Object.assign(down, b.down || {});
 b.done = false;
 const run = () => {
  const s = steps[at], o = named[s[3]], e = b.sequence;
  for (const other in down) if (Number(other) !== s[1]) e.stationary(Number(other));
  e[s[2]](s[1], o, o.width * s[4], o.height * s[5]);
  e.commit();
  if (s[2] === "release") delete down[s[1]]; else down[s[1]] = true;
  if (++at < steps.length) { clock.interval = Math.max(1, steps[at][0]); clock.restart() }
  else { clock.triggered.disconnect(run); b.down = down; b.done = true }
 };
 clock.triggered.connect(run);
 clock.interval = Math.max(1, steps[0][0]);
 clock.restart();
 return JSON.stringify(true);""" % json.dumps(steps))
        assert got is True, ("no such item", got)
        wait_for(lambda: self.js("return JSON.stringify(root.rtBench.done)"), timeout=20, label="the touches")

    def tap(self, x: str, held: float = 0.12, wait: float = 2.0) -> None:
        self.touch((1, 0, "press", BUTTON + x, 0.5, 0.5), (round(held * 1000), 0, "release", BUTTON + x, 0.5, 0.5))
        time.sleep(wait)

    def hold(self, x: str, wait: float = 1.5, shot: str = "") -> str:
        """Returns the button that lit up while the finger was down."""
        self.touch((1, 0, "press", BUTTON + x, 0.5, 0.5))
        time.sleep(0.75)
        lit = self.js("""const o = find(top, i => i.objectName === "EngineX_PlaylistButtonFlash" && i.opacity > 0.05); return JSON.stringify(o ? o.parent.objectName.slice(-1) : "")""")
        if shot:
            self.picture(shot)
        self.touch((1, 0, "release", BUTTON + x, 0.5, 0.5))
        time.sleep(wait)
        return lit

    def shift(self, on: bool) -> None:
        """What the controller's page writes while SHIFT is held (GlobalAssignmentConfig.qml)."""
        twin.ev(SIDE, f"Planck.getProperty('/GUI/Scripted/EngineXShift').translator.state = {'true' if on else 'false'}; 'shift'")
        time.sleep(0.2)

    def ok(self) -> None:
        """The button of the official message box."""
        self.finger("find(top, o => String(o.objectName) === 'DialogButtonBoxButton')")
        time.sleep(1.0)

    def lamps(self) -> list[str]:
        return self.js("""const out = []; for (const x of "ABC") { const o = find(top, i => i.objectName === "EngineX_PlaylistButton" + x); out.push(!o ? "-" : o.open ? "open" : o.saved ? "saved" : "empty") }
 return JSON.stringify(out)""")

    def state(self) -> dict:  # noqa: the bench's own
        got = self.shown()
        got["lamps"] = self.lamps()
        return got

    def check(self, text: str, lamps=None, source=None, first=None, count=None, said=None, view=None) -> None:  # noqa: the bench's own
        got = self.state()
        bad = {}
        if lamps is not None and got["lamps"] != lamps:
            bad["lamps"] = [got["lamps"], lamps]
        if source and not self.is_list(got, source, first, count):
            bad["list"] = [got["rows"], got["count"]]
        if said is not None and (not any(said in t for t in got["said"]) if said else bool(got["said"])):
            bad["said"] = got["said"]
        if view and got["view"] != view:
            bad["view"] = got["view"]
        self.say(not bad, f"{text}: {' '.join(got['lamps'])} | {got['view']} {got['rows'][:1]}{' | ' + got['said'][0][:40] if got['said'] else ''}", bad)

    def two_lists(self, text: str) -> None:
        """After something odd: no message, A and B still saved, and a button that shows as open has its own list on the screen."""
        got = self.state()
        ok = "empty" not in got["lamps"] and not got["said"] and got["lamps"].count("open") <= 1
        ok = ok and (got["lamps"][0] != "open" or self.is_list(got, FIRST, 1, 4)) and (got["lamps"][1] != "open" or self.is_list(got, FIRST, 5, 5))
        self.say(ok, f"{text}: {' '.join(got['lamps'])} | {got['rows'][:1]}", got)

    def said_unavailable(self, text: str) -> None:
        got = self.state()
        self.say(any("unavailable" in t for t in got["said"]), f"{text}: {got['said'][:1]}", got)

    def switch(self, on: bool) -> None:
        twin.ev(SIDE, f"root.scCall('playlistButtons={int(on)}'); 'switch'")
        time.sleep(2.5)

    def close_control_center(self) -> bool:
        was = self.js("return JSON.stringify(PlanckGUI.views.controlCenter.isOpen)")
        if was:
            twin.ev(SIDE, "PlanckGUI.views.controlCenter.close(); 'c'")
            time.sleep(1.5)
            self.library_view()
        return was

    def close_source_menu(self) -> bool:
        was = self.js("return JSON.stringify(Planck.getProperty('/GUI/SelectDatabaseSource').translator.state)")
        if was:
            twin.ev(SIDE, "Planck.getProperty('/GUI/SelectDatabaseSource').translator.state = false; 'src'")
            time.sleep(1.5)
        return was

    def service_list(self) -> None:
        """A playlist of the streaming service's stand-in, by taps."""
        index = next(x["i"] for x in list_sources(SIDE) if "TIDAL" in json.dumps(x))
        twin.ev(SIDE, f"const b = Planck.librarianController.browserSourceControllerPtr(); b.select(b.connectedSourceModel().index({index}, 0)); root.rtTr('/GUI/ShowBrowseView').state = true; 'sel'")
        time.sleep(5)
        for word in ("MyPlaylists", "MockSet"):  # the bench's answers lose a space now and then
            self.finger(f"find(top, o => typeof o.text === 'string' && o.visible && o.text.replace(/ /g, '') === '{word}')")
            time.sleep(4)

    def start_with_nothing_saved(self) -> None:
        self.plug(FIRST)
        self.plug(SECOND)
        self.library_view()
        screen = self.js("return JSON.stringify([p.width, p.height, PlanckGUI.views.isPortrait])")
        self.say(screen == [1280, 800, False], f"the screen lies as on the unit: {screen}", screen)
        self.ok()
        for x in "ABC":
            self.bank("Remove", x, 0.4)

    # --- every gesture and state ----------------------------------------------------------------------------------------

    def gestures(self) -> None:
        saved3 = ["saved"] * 3
        self.start_with_nothing_saved()
        self.say(self.lamps() == ["-"] * 3, "as delivered there are no buttons")
        self.open_list(FIRST, "Warm Up")
        self.picture("off")
        self.switch(True)
        self.check("on a list, nothing saved", ["empty"] * 3, FIRST, 1, 4, said="")
        self.picture("empty")
        self.tap("A")
        self.check("tap on an empty button: the official message", ["empty"] * 3, FIRST, 1, 4, said="unassigned")
        self.picture("empty-message")
        self.ok()
        lit = self.hold("A", shot="just-saved")
        self.say(lit == "A", f"holding A: its square lights up the moment it is saved (lit: {lit!r})", lit)
        self.check("held A on Warm Up", ["open", "empty", "empty"], FIRST, 1, 4, said="")
        self.open_list(FIRST, LONG)
        self.check("on the long list", ["saved", "empty", "empty"], FIRST, 5, 5)
        self.hold("B")
        self.check("held B on the long list", ["saved", "open", "empty"], FIRST, 5, 5)
        self.picture("B-open")
        self.open_prepare()
        self.check("the Prepare list", ["saved", "saved", "empty"], view="Preparelist")
        self.shift(True)
        self.tap("C")
        self.shift(False)
        self.check("SHIFT + tap on the empty C saves the Prepare list", ["saved", "saved", "open"], view="Preparelist", said="")
        self.picture("C-open-prepare")
        self.open_list(SECOND, "Closers")
        self.check("elsewhere: all three saved, none open", saved3, SECOND, 4, 2, said="")
        self.picture("saved-elsewhere")
        self.tap("A", wait=3.0)
        self.check("tap A", ["open", "saved", "saved"], FIRST, 1, 4, said="")
        self.picture("A-open")
        self.tap("B", wait=3.0)
        self.check("tap B", ["saved", "open", "saved"], FIRST, 5, 5, said="")
        self.tap("C", wait=3.0)
        self.check("tap C: the Prepare list", ["saved", "saved", "open"], view="Preparelist", said="")
        self.tap("A", wait=3.0)
        self.check("tap A again", ["open", "saved", "saved"], FIRST, 1, 4)

        # a finger that slides off, before and after the hold time (down over the edge is also Engine's pull of Control Center)
        for held, label in ((100, "a tap that slides off"), (900, "a finger that slid off and stays")):
            self.touch((1, 0, "press", BUTTON + "B", 0.5, 0.5), (50, 0, "move", BUTTON + "B", 0.5, 2.5), (held, 0, "release", BUTTON + "B", 0.5, 2.5))
            time.sleep(1.5)
            print(f"      (slid down: Engine's own pull of Control Center took it: {self.close_control_center()})", flush=True)
            self.check(label + " does nothing", ["open", "saved", "saved"], FIRST, 1, 4, said="")
        self.open_list(SECOND, "Openers")
        self.touch((1, 0, "press", BUTTON + "B", 0.5, 0.5), (100, 0, "move", BUTTON + "B", 3.0, 0.5), (800, 0, "release", BUTTON + "B", 3.0, 0.5))
        time.sleep(1.5)
        self.check("a hold that slides sideways off saves nothing", saved3, SECOND, 1, 3, said="")

        # two fingers, and quick taps while a recall runs: nothing is saved over and nothing is shown that is not so
        for n, (first, second) in enumerate((("A", "B"), ("B", "A"))):
            self.open_list(SECOND, "Openers")
            self.touch((1, 0, "press", BUTTON + first, 0.5, 0.5), (30, 1, "press", BUTTON + second, 0.5, 0.5),
                       (150, 0, "release", BUTTON + first, 0.5, 0.5), (30, 1, "release", BUTTON + second, 0.5, 0.5))
            time.sleep(3.0)
            self.two_lists(f"two fingers, {first} then {second}")
        self.tap("C", wait=2.5)
        steps = []
        for i, x in enumerate("ABABAB"):
            steps += [(1 if not i else 60, 0, "press", BUTTON + x, 0.5, 0.5), (30, 0, "release", BUTTON + x, 0.5, 0.5)]
        self.touch(*steps)
        time.sleep(4.0)
        self.two_lists("six quick taps A B A B A B")
        self.tap("A", wait=3.0)
        self.check("and A still opens its own list", ["open", "saved", "saved"], FIRST, 1, 4)
        self.tap("B", wait=3.0)
        self.check("and B its own", ["saved", "open", "saved"], FIRST, 5, 5)

        # the official flag playlistBankRecallInProgress stays on after an empty Prepare list is recalled from another drive
        self.open_list(SECOND, "Openers")
        self.tap("C", wait=3.0)
        busy = self.js("return JSON.stringify(!!Planck.librarianController.playlistBankController.playlistBankRecallInProgress)")
        print(f"      (C, the empty Prepare list, from the other drive: the official software still says that a recall runs: {busy})", flush=True)
        self.open_list(SECOND, "Closers")
        self.tap("B", wait=3.0)
        self.check("after it the buttons still work: tap B", ["saved", "open", "saved"], FIRST, 5, 5)
        self.tap("A", wait=3.0)
        self.check("and tap A", ["open", "saved", "saved"], FIRST, 1, 4)

        # one button is overwritten; one list is on one button (official)
        self.open_list(SECOND, "Openers")
        self.hold("A")
        self.check("held A on Openers: the older list is replaced", ["open", "saved", "saved"], SECOND, 1, 3, said="")
        self.open_list(FIRST, "Warm Up")
        self.check("Warm Up is on no button now", saved3, FIRST, 1, 4)
        self.tap("A", wait=3.0)
        self.check("tap A: Openers", ["open", "saved", "saved"], SECOND, 1, 3)
        self.hold("B", shot="moved-to-B")
        self.check("held B on the list of A: the official rule, one list on one button", ["empty", "open", "saved"], SECOND, 1, 3, said="")
        self.open_list(FIRST, "Warm Up")
        self.hold("A")

        # clear
        self.shift(True)
        self.tap("B")
        self.shift(False)
        self.check("SHIFT + tap on the full B clears it", ["open", "empty", "saved"], FIRST, 1, 4, said="")
        self.picture("B-cleared")
        self.shift(True)
        self.hold("B")
        self.shift(False)
        got = self.state()
        self.say(got["lamps"][1] in ("open", "saved"), f"SHIFT held long on the empty B saves too: {' '.join(got['lamps'])}", got)
        self.shift(True)
        self.hold("B")
        self.shift(False)
        got = self.state()
        self.say(got["lamps"][1] == "empty" and not got["said"], f"SHIFT held long on a full one clears it, once: {' '.join(got['lamps'])}", got)

        # a view that cannot be saved: the official message, and no flash
        twin.ev(SIDE, "root.rtTr('/Client/Librarian/Collections').string = 'Files'; 'f'")
        time.sleep(1.5)
        lit = self.hold("B")
        self.check("held B in Files", view="Files", said="not supported")
        self.say(lit == "", f"no flash for a save the software refuses (lit: {lit!r})", lit)
        self.ok()
        self.open_list(SECOND, "Closers")
        self.hold("B")
        self.open_list(FIRST, "Warm Up")
        self.hold("A")

        # the list alone on the screen, and a button of the other drive (stock alone opens that drive's Collection then)
        self.open_list(SECOND, "Openers")
        self.wide(True)
        self.tap("A", wait=4.0)
        self.check("from the full-width list, A of the other drive opens its list", ["open", "saved", "saved"], FIRST, 1, 4, said="")
        self.picture("from-wide")
        self.open_list(SECOND, "Openers")
        self.wide(True)
        self.bank("Recall", "A", 4.0)
        got = self.state()
        print(f"      (the same with the official property alone, as a hardware button does it: {got['rows'][:1]}, {got['count']} rows)", flush=True)
        self.wide(False)
        self.open_list(FIRST, "Warm Up")

        # the drive of A is pulled while another list is on the screen
        self.open_list(SECOND, "Openers")
        self.pull(FIRST)
        self.close_source_menu()
        self.library_view()
        self.check("the drive of A is out, another list is on the screen", saved3, SECOND, 1, 3, said="")
        self.picture("drive-out")
        self.tap("A", wait=3.0)
        self.said_unavailable("tap A with its drive out")
        self.picture("drive-out-message")
        self.ok()
        self.check("and nothing else has happened", saved3, SECOND, 1, 3, said="")
        self.tap("B", wait=3.0)
        self.check("B, on the other drive, still opens", ["saved", "open", "saved"], SECOND, 4, 2, said="")
        self.plug(FIRST)
        self.close_source_menu()
        self.tap("A", wait=3.0)
        self.check("the drive is back: tap A", ["open", "saved", "saved"], FIRST, 1, 4, said="")
        # and pulled while its own list is on the screen: Engine goes to its Source menu by itself
        self.pull(FIRST)
        print(f"      (Engine opened its Source menu when the drive of the list on the screen went: {self.close_source_menu()})", flush=True)
        self.library_view()
        time.sleep(1.0)
        got = self.state()
        want = ["saved", "open", "saved"] if self.is_list(got, SECOND, 4, 2) else saved3  # Engine shows the other drive's last list: B's
        self.say(got["lamps"] == want, f"the drive of the open list is out: {' '.join(got['lamps'])} on {got['rows'][:1]}", got)
        self.tap("A", wait=3.0)
        self.said_unavailable("tap A then")
        self.ok()
        self.tap("B", wait=3.0)
        self.check("B still opens", ["saved", "open", "saved"], SECOND, 4, 2, said="")
        self.plug(FIRST)
        self.close_source_menu()
        self.tap("A", wait=3.0)
        self.check("back again: tap A", ["open", "saved", "saved"], FIRST, 1, 4, said="")

        # Engine starts again, and all of it once more
        self.restart()
        self.plug(FIRST)
        self.plug(SECOND)
        self.library_view()
        self.open_list(SECOND, "Openers")
        self.check("after another start: all three still there", saved3, SECOND, 1, 3)
        self.tap("A", wait=4.0)
        self.check("after another start: tap A", ["open", "saved", "saved"], FIRST, 1, 4, said="")
        self.tap("B", wait=3.0)
        self.check("after another start: tap B", ["saved", "open", "saved"], SECOND, 4, 2)
        self.tap("C", wait=3.0)
        self.check("after another start: tap C", ["saved", "saved", "open"], view="Preparelist")
        self.open_list(FIRST, "Warm Up")
        self.shift(True)
        self.tap("A")
        self.shift(False)
        self.check("after another start: SHIFT + tap clears A", ["empty", "saved", "saved"], FIRST, 1, 4, said="")
        self.hold("A")
        self.check("after another start: held A saves again", ["open", "saved", "saved"], FIRST, 1, 4, said="")
        self.open_list(SECOND, "Openers")
        self.pull(FIRST)
        self.close_source_menu()
        self.library_view()
        self.tap("A", wait=3.0)
        self.said_unavailable("after another start: tap A with its drive out")
        self.ok()
        self.plug(FIRST)
        self.close_source_menu()
        self.tap("A", wait=3.0)
        self.check("after another start: the drive is back, tap A", ["open", "saved", "saved"], FIRST, 1, 4, said="")

        # a playlist of a streaming service: the official software does not take it
        self.service_list()
        self.check("a playlist of a streaming service is open, nothing is shown as open", saved3, view="StreamingPlaylists")
        lit = self.hold("A")
        self.check("holding A there: A keeps what it had", saved3, view="StreamingPlaylists", said="not supported")
        self.say(lit == "", f"no flash for it (lit: {lit!r})", lit)
        self.picture("streaming-refused")
        self.ok()
        self.tap("A", wait=5.0)
        self.check("tap A from the service", ["open", "saved", "saved"], FIRST, 1, 4, said="")

        # the Web Console's switch, live
        self.ask("POST", "/v1/enginex/ui?playlistButtons=0")
        wait_for(lambda: self.lamps() == ["-"] * 3, timeout=12, interval=0.5, label="gone after the console")
        self.say(True, "switched off in the Web Console: the buttons are gone, no restart")
        self.picture("switched-off")
        self.ask("POST", "/v1/enginex/ui?playlistButtons=1")
        wait_for(lambda: self.lamps() != ["-"] * 3, timeout=12, interval=0.5, label="back after the console")
        self.check("switched on again in the Web Console: the same three", ["open", "saved", "saved"], FIRST, 1, 4)

    # --- room -----------------------------------------------------------------------------------------------------------

    def measure(self, tag: str, shot: str = "") -> None:
        got = self.js(BAR)
        if "why" in got:
            self.say(False, f"{tag}: {got['why']}")
            return
        items, texts, width = got["items"], got["texts"], got["panel"][0]
        over = lambda a, c: a[0] < c[2] - 1 and c[0] < a[2] - 1 and a[1] < c[3] - 1 and c[1] < a[3] - 1  # noqa: E731
        lie = [[a, c] for i, a in enumerate(items) for c in items[i + 1:] if over(a[1], c[1])]
        out = [a for a in items if a[1][0] < -1 or a[1][2] > width + 1]
        texts_lie = [[a, c] for i, a in enumerate(texts) for c in texts[i + 1:] if over(a[1], c[1])]
        on_button = [[x, a] for x, box in got["buttons"] for a in texts if over(box, a[1])]
        widths = [box[2] - box[0] for _, box in got["buttons"]]
        name = next((c[1] for c in items if c[0] == "ListName"), None)
        cut = any(t[2] for t in texts if name and name[0] - 2 <= t[1][0] and t[1][2] <= name[2] + 2)
        self.say(not (lie or out or texts_lie or on_button) and len(widths) == 3 and min(widths) >= 40,
                 f"{tag}: buttons {widths}, name {name[2] - name[0] if name else None}{' cut' if cut else ''} '{got['name'][:22]}' | " +
                 " ".join(f"{c[0].replace('Browser_', '').replace('StatusBar_', '')[:14]}@{c[1][0]}-{c[1][2]}" for c in items),
                 {"items lie": lie, "outside": out, "texts lie": texts_lie, "on a button": on_button, "panel": got["panel"]})
        if shot:
            self.picture(shot)

    def wide(self, on: bool) -> None:
        """The list alone on the screen: the bar has its name and every button it has for it."""
        twin.ev(SIDE, f"PlanckGUI.views.browseViewController.showExtendedTrackList = {'true' if on else 'false'}; 'w'")
        time.sleep(1.2)

    def edit_mode(self, on: bool) -> None:
        twin.ev(SIDE, f"root.rtTr('/Client/Librarian/SongEditMode').state = {'true' if on else 'false'}; 'edit'")
        time.sleep(0.8)

    def room(self) -> None:
        self.start_with_nothing_saved()
        self.switch(True)
        for title, x in ((GERMAN, "C"), ("Warm Up", "A"), (LONG, "B")):
            self.open_list(FIRST, title)
            self.hold(x)
        for scale in (90, 100, 110):
            twin.ev(SIDE, f"root.scCall('uiScale={scale}'); 'scale'")
            time.sleep(3.5)
            for lang in ("en", "zh-Hans", "zh-Hant", "es"):
                twin.ev(SIDE, f"root.scCall('lang={lang}'); 'lang'")
                time.sleep(3.0)
                self.library_view()
                key = f"{scale}-{lang}"
                self.open_list(FIRST, LONG if lang == "en" else GERMAN)
                self.wide(False)
                self.measure(f"{key} playlist beside the tree")
                self.wide(True)
                self.measure(f"{key} playlist alone", f"room-{key}")
                self.open_prepare()
                self.wide(True)
                self.measure(f"{key} Prepare list", f"room-{key}-prepare" if scale == 110 else "")
                self.open_list(FIRST, "Warm Up")
                self.wide(True)
                self.edit_mode(True)
                self.measure(f"{key} edit mode", f"room-{key}-edit" if scale == 110 and lang == "es" else "")
                self.edit_mode(False)
                self.wide(False)
            self.service_list()
            self.wide(True)
            self.measure(f"{scale} streaming playlist", f"room-{scale}-streaming")
            self.wide(False)
            self.pick_source(FIRST)
            twin.ev(SIDE, "root.rtTr('/Client/Librarian/Collections').string = 'Stemslist'; 'stems'")
            time.sleep(2.0)
            self.wide(True)
            self.measure(f"{scale} Stems list", f"room-{scale}-stems")
            self.wide(False)
        twin.ev(SIDE, "root.scCall('uiScale=100'); root.scCall('lang=en'); 'back'")
        time.sleep(2.0)

    # --- the switch on the unit's own settings page ---------------------------------------------------------------------

    def settings_page(self) -> None:
        """Control Center, Profile, Library, as a finger gets there but for the tabs."""
        twin.switch_view_one(SIDE, "preferences-display")
        self.js("""const bars = []; const all = o => { if (!o) return; if (o.objectName === "ControlCenter_SubTabBar") bars.push(o); for (const c of o.children || []) all(c) }; all(top);
 const bar = bars.find(x => x.visible && x.count === 6) || bars[0]; bar.currentIndex = 4; const tab = bar.itemAt(4); if (tab) tab.checked = true; return JSON.stringify(bar.count)""")
        time.sleep(2.0)

    def row(self, words: list[str]) -> dict:
        """The row of the switch, in any of these languages, scrolled into sight: its box, its switch, and the line under it."""
        return self.js("""const words = %s;
 const label = find(top, o => typeof o.text === "string" && o.visible && words.indexOf(o.text) >= 0);
 if (!label) return JSON.stringify(null);
 let row = label; while (row && row.checkedExternally === undefined) row = row.parent;
 let f = row; while (f && !(f.contentY !== undefined && f.contentHeight !== undefined)) f = f.parent;
 if (f) f.contentY = Math.max(0, Math.min(row.mapToItem(f.contentItem, 0, 0).y - 160, f.contentHeight - f.height));
 const sw = find(row, o => o.objectName === "Entry_Switch");
 return JSON.stringify({text: label.text, cut: !!label.truncated, box: box(row), on: sw ? !!sw.checked : null})""" % json.dumps(words))

    def switch_row(self) -> None:
        self.start_with_nothing_saved()
        self.open_list(FIRST, "Warm Up")
        self.say(self.lamps() == ["-"] * 3, "as delivered there are no buttons")
        names = ["Playlist Buttons (A B C)", "歌单按钮（A B C）", "歌單按鈕（A B C）", "Botones de listas (A B C)"]
        finger = "(() => { const l = find(top, o => typeof o.text === 'string' && o.visible && %s.indexOf(o.text) >= 0); let r = l; while (r && r.checkedExternally === undefined) r = r.parent; return r && find(r, o => o.objectName === 'Entry_Switch') })()" % json.dumps(names)
        self.settings_page()
        got = self.row(names)
        time.sleep(0.8)
        self.say(bool(got) and got["on"] is False, f"Profile, Library: the switch is there, off: {got}", got)
        self.picture("settings-off")
        self.finger(finger)
        time.sleep(2.5)
        got = self.row(names)
        self.say(bool(got) and got["on"] is True, f"a finger switches it on: {got}", got)
        self.picture("settings-on")
        for lang in ("zh-Hans", "zh-Hant", "es"):
            twin.ev(SIDE, f"root.scCall('lang={lang}'); 'lang'")
            time.sleep(3.5)
            self.settings_page()
            got = self.row(names)
            time.sleep(0.8)
            self.say(bool(got) and not got["cut"] and got["on"] is True, f"{lang}: {got}", got)
            self.picture(f"settings-{lang}")
        twin.ev(SIDE, "root.scCall('lang=en'); PlanckGUI.views.controlCenter.close(); 'back'")
        time.sleep(3.0)
        self.library_view()
        self.say(self.lamps() == ["empty"] * 3, f"back in the library, without a restart: {self.lamps()}", self.lamps())
        self.picture("after-switching-on")
        hidden = self.js("""let places = 0, made = 0; const all = o => { if (!o) return; if (o.objectName === "EngineX_PlaylistButtons") { places++; if (o.active) made++ } for (const c of o.children || []) all(c) }; all(top); return JSON.stringify([places, made])""")
        print(f"      (bars that have the buttons' place, and that made the buttons: {hidden})", flush=True)
        self.settings_page()
        self.row(names)
        self.finger(finger)
        time.sleep(2.5)
        twin.ev(SIDE, "PlanckGUI.views.controlCenter.close(); 'back'")
        time.sleep(1.5)
        self.library_view()
        self.say(self.lamps() == ["-"] * 3, "a finger switches it off again: the buttons are gone", self.lamps())

    def run(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        self.sizes, self.songs = {}, []
        self.up()
        {"ask": self.ask_engine, "room": self.room, "gestures": self.gestures, "switch": self.switch_row}[self.args.what]()
        print("RESULT", "FAILED" if self.failed else "all passed", flush=True)
        return 1 if self.failed else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--ask", dest="what", action="store_const", const="ask", default="gestures", help="the official Playlist Bank alone")
    ap.add_argument("--room", dest="what", action="store_const", const="room", help="UI Scale and languages: the bar")
    ap.add_argument("--switch", dest="what", action="store_const", const="switch", help="the switch on the unit's settings page, with a finger, in four languages")
    ap.add_argument("--pictures", type=Path, help="draw, and keep pictures here (needs the card0 lock)")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run of this work directory built")
    args = ap.parse_args()
    for name, value in {"card": "demo", "drive": [], "same_name": False, "pair": False, "stock": "", "mount_hook": "", "states": "", "seconds": 150.0, "fs": "exfat", "engine_env": "",
                        "attach": False, "up": False, "demo": ""}.items():
        setattr(args, name, value)
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    if args.pictures:
        args.pictures.mkdir(parents=True, exist_ok=True)
    b = Banks(args)
    try:
        return b.run()
    finally:
        for helper in b.helpers:
            helper.terminate()
        twin.cmd_down(argparse.Namespace(clean=False, purge=False))


if __name__ == "__main__":
    sys.exit(main())
