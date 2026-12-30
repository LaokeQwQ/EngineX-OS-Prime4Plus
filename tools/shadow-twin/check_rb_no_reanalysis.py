#!/usr/bin/env python3
"""A track rekordbox has analysed is never analysed again: the matrix, in the real Engine.

One player (side A of the twin) with a rekordbox stick, a real FAT32, exFAT or HFS+ volume, taken over by rb-bridge the
way the mount hook runs it. Every cell loads a track from the track list as a DJ does and says whether OfflineAnalyzer
ran for it, and when the grid, the small and the large waveform were there.

    SHADOW_TWIN_WORK=/var/tmp/rbw python3 tools/shadow-twin/check_rb_no_reanalysis.py    # the core
    ... check_rb_no_reanalysis.py --groups why,styles --seconds 20                       # as tools/dev/integrate.sh runs it
    ... check_rb_no_reanalysis.py --full                                                 # every group
    ... check_rb_no_reanalysis.py --groups styles --shots --report-only

Exit code 1 when a rekordbox-analysed track was analysed again, did not load, or Engine calculated a large waveform that
rekordbox's files have. SHADOW_TWIN_BOARD=JP21, JP24 or RMZ2 runs it as another model (without screenshots).
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import time
import unicodedata
from contextlib import closing, contextmanager
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import rb_stick
import twin
from check_link_ondemand import browse_rows, deck_info, list_sources, start_side_custom, wait_for, wait_ui_pack_ready

SIDE = "A"
# Engine has two styles, Denon (0) and RGB (1). 3-Band is the UI pack's: Engine's Denon waveform in other colours.
STYLES = {"denon": 0, "rgb": 1, "3band": 0}
OVERVIEWS = ("half", "full")

# What the deck shows of a track, every 50 ms, kept in Engine so that a slow eval costs no time in the figures.
RECORDER = r"""
(function(){
 if (root.rtBench) root.rtBench.destroy();
 var t = Qt.createQmlObject('import QtQml; Timer{interval:50;repeat:true;running:true;property var rows:[];property string last:"";property var tick;onTriggered:tick()}', root, 'rbRec');
 t.tick = function(){
  var g = function(p){ return root.rtTr('/Engine/Deck%d' + p) || {}; };
  var s = [g('/Track/SongLoaded').state ? 1 : 0, g('/Track/SongAnalyzed').state ? 1 : 0, Math.round((g('/OriginalBPM').unnormalized || 0) * 100), g('/Track/FileName').string || ''];
  var k = JSON.stringify(s);
  if (k !== t.last) { t.last = k; t.rows.push([Date.now()].concat(s)); }
 };
 root.rtBench = t;
 return 'recording';
})()
"""


# Between the hook and stream-sync, on the hook's socket: a stick that answers a load after 2 s, when the hook has stopped
# waiting. With "race" the row is filled by "another read" in the moment before the analyzer's question gets through.
SLOW_STICK = r"""
import os, re, socket, sqlite3, struct, sys, threading, time
sock, real, media, race = sys.argv[1], sys.argv[1] + ".real", sys.argv[2], sys.argv[3] == "race"
def ask(raw):
    c = socket.socket(socket.AF_UNIX); c.connect(real); c.sendall(raw); out = b""
    while True:
        got = c.recv(65536)
        if not got: return out
        out += got
last = {}
def fill():
    raw = last.get("raw")
    if not raw: return
    head, _, body = ask(raw).partition(b"\r\n\r\n")
    if b" 200 " not in head[:16]: return
    at, blobs = 5, []
    for _ in range(5):
        n = struct.unpack_from("<I", body, at)[0]; blobs.append(body[at + 4:at + 4 + n]); at += 4 + n
    import json
    j = json.loads(raw.partition(b"\r\n\r\n")[2])
    db = sqlite3.connect(media + j["db"].removeprefix("/media"), timeout=5)
    with db:
        if db.execute("SELECT beatData IS NULL FROM PerformanceData WHERE trackId=?", (j["id"],)).fetchone()[0]:
            db.execute("UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?, quickCues=?, loops=?, thirdPartySourceId=NULL WHERE trackId=?", (*blobs, j["id"]))
            db.execute("UPDATE Track SET isAnalyzed=1 WHERE id=?", (j["id"],))
            print("filled", j["id"], "before the analyzer's question", flush=True)
    db.close()
def serve(c):
    raw = b""
    while b"\r\n\r\n" not in raw or len(raw.partition(b"\r\n\r\n")[2]) < int(re.search(rb"(?i)content-length: *(\d+)", raw).group(1)):
        got = c.recv(65536)
        if not got: return
        raw += got
    if b"/track-data " in raw[:80]:
        last["raw"] = re.sub(rb"(?i)connection: *keep-alive", b"Connection: close", raw)
        time.sleep(2)
    elif b"/track-analysis " in raw[:80] and race:
        fill()
    try: c.sendall(ask(raw))
    except OSError: pass
    c.close()
os.rename(sock, real)
s = socket.socket(socket.AF_UNIX); s.bind(sock); s.listen(16); print("slow", flush=True)
while True: threading.Thread(target=serve, args=(s.accept()[0],), daemon=True).start()
"""


def console_ready(*args, **kwargs) -> dict:
    """A console has no player role, which is what the wait looks for: its answer alone says that the screen is up."""
    r = twin.evj(*args, **kwargs)
    return {**r, "role": "console"} if isinstance(r, dict) and "displayOnly" in r else r


def squeeze(text: str) -> str:
    """Engine wraps its log at 120 characters, which eats a space: names are compared without them."""
    return "".join(text.split())


class Bench:
    def __init__(self, args):
        self.args = args
        self.results: list[dict] = []
        self.shots = twin.WORK / "out/shots"
        self.instant: set[str] = set()  # the files no analysis may run for, and how many of those the cells have seen
        self.counted: dict[str, int] = {}
        self.hooked = False  # the mount hook and rb-bridge are in this run's namespace

    # --- the stick ------------------------------------------------------------------------------------------------

    def make_stick(self, volume: str, specs: list[rb_stick.Spec], fs: str = "vfat", mb: int = 256, alter=None, library: str = "device") -> Path:
        """A stick image with the specs on it, not mounted yet."""
        image = twin.WORK / f"{volume}.img"
        content = twin.WORK / f"content-{volume}"
        shutil.rmtree(content, ignore_errors=True)
        rb_stick.write_stick(content, specs, library)
        if alter:
            alter(content)
        image.unlink(missing_ok=True)
        subprocess.run(["truncate", "-s", f"{mb}M", str(image)], check=True)
        make = {"vfat": ["mkfs.vfat", "-F", "32", "-n", volume[:11]], "exfat": ["mkfs.exfat", "-L", volume[:11]],
                "hfsplus": ["mkfs.hfsplus", "-v", volume[:11]]}[fs]
        subprocess.run([*make, str(image)], check=True, stdout=subprocess.DEVNULL)
        mnt = twin.WORK / f"fill-{volume}"
        mnt.mkdir(exist_ok=True)
        subprocess.run(["mount", "-o", "loop", str(image), str(mnt)], check=True)
        try:
            shutil.copytree(content, mnt, dirs_exist_ok=True, copy_function=shutil.copyfile)
        finally:
            subprocess.run(["umount", str(mnt)], check=True)
        shutil.rmtree(content)
        return image

    def in_ns(self, *cmd: str, check: bool = True) -> subprocess.CompletedProcess:
        """Runs a command of the host in the player's mount namespace."""
        return subprocess.run(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-m", "--", *cmd], check=check, capture_output=True, text=True)

    def mount(self, volume: str, image: Path, options: str = "") -> Path:
        point = twin.WORK / SIDE / "root/media" / volume
        self.in_ns("mkdir", "-p", str(point))
        base = "loop" + ("," + options if options else "")
        if image.name.endswith(".img") and self.fs_of(image) == "vfat":
            base += ",utf8=1,shortname=mixed"
        self.in_ns("mount", "-o", base, str(image), str(point))
        return point

    @staticmethod
    def fs_of(image: Path) -> str:
        return subprocess.run(["blkid", "-o", "value", "-s", "TYPE", str(image)], capture_output=True, text=True).stdout.strip()

    def bridge(self, volume: str) -> str:
        """The mount window, as the edisksd hook runs it before Engine sees the drive."""
        link = twin.WORK / SIDE / "tmp/rb-bridge"
        if not link.is_symlink():
            shutil.copy2(twin.WORK / "bin/enginex-suite", twin.WORK / SIDE / "tmp/rb-bridge-bin")
            link.symlink_to("rb-bridge-bin")
        r = subprocess.run(twin.ns_chroot_cmd(SIDE, f"ENGINEX_HOOK_REMAINING_MS=17000 /tmp/rb-bridge --mount-path /media/{volume} 2>&1"),
                           capture_output=True, text=True)
        (twin.WORK / f"bridge-{volume}.log").write_text(r.stdout)
        if r.returncode:
            raise AssertionError(f"rb-bridge failed on {volume}: {r.stdout[-600:]}")
        return r.stdout

    def insert(self, volume: str, image: Path, how: str = "locked") -> str:
        """The drive goes in as edisksd puts it in: the model's own libmount with the mount hook of this tree, which runs rb-bridge
        itself. how: "locked" (an SD card with its lock on), "setting" ("Always read-only" in EngineX) or "writable"."""
        tmp, hook, root = twin.WORK / SIDE / "tmp", twin.WORK / "bin/edisksd-hook.so", twin.WORK / SIDE / "root"
        if not hook.is_file():
            twin.sh(f'cd "{self.build[0]}" && {"CROSS= " if twin.ARM64 else ""}OUT="{hook}" sh tools/edisksd-hook/build.sh')
        if not self.hooked:
            self.hooked = True
            self.in_ns("rm", "-rf", str(twin.WORK / SIDE / "root/run/enginex-hfs-views"))  # an earlier run's views: a deck's /run is empty at boot
            shutil.copy2(hook, tmp / hook.name)
            shutil.copy2(twin.WORK / "bin/enginex-suite", tmp / "rb-bridge-hook")
            for name in ("rb-bridge", "engine-guardian"):  # the guardian looks at a library before the hook moves it onto a drive
                at = str(root / "usr/local/bin" / name)
                if name == "rb-bridge" or not self.in_ns("test", "-e", at, check=False).returncode:
                    self.in_ns("mount", "--bind", str(tmp / "rb-bridge-hook"), at)
                else:  # a second-generation model without it in its system: the hook takes the one of the data bundle
                    self.in_ns("mkdir", "-p", str(root / "data/enginex/bundle/bin"))
                    self.in_ns("ln", "-sf", "/tmp/rb-bridge-hook", str(root / "data/enginex/bundle/bin" / name))
        loop = subprocess.run(["losetup", *(["-r"] if how == "locked" else []), "-f", "--show", str(image)], check=True, capture_output=True, text=True).stdout.strip()
        node = Path(loop).name if how != "setting" else "sdz1"  # the setting is for drives by their name
        conf = twin.WORK / SIDE / "data/enginex/ui/settings.conf"
        kept = [ln for ln in conf.read_text().splitlines() if not ln.startswith("read_only_media=")]
        conf.write_text("\n".join([*kept, "read_only_media=always" if how == "setting" else "read_only_media=normal"]) + "\n")
        self.in_ns("rm", "-f", str(root / "dev" / node))
        self.in_ns("mknod", str(root / "dev" / node), "b", "7", loop.removeprefix("/dev/loop"))
        self.in_ns("mkdir", "-p", str(root / "media" / volume))
        fs = self.fs_of(image)
        options = "nosuid,nodev,noexec," + {"vfat": "utf8=1,shortname=mixed", "exfat": "iocharset=utf8"}[fs]
        r = subprocess.run(twin.ns_chroot_cmd(SIDE, f"LD_PRELOAD=/tmp/{hook.name} mount -t {fs} -o {options} /dev/{node} /media/{volume} 2>&1"), capture_output=True, text=True)
        subprocess.run(["losetup", "-d", loop], check=True)  # let go with the mount
        (twin.WORK / f"insert-{volume}.log").write_text(r.stdout)
        assert not r.returncode, f"{volume} did not mount: {r.stdout[-600:]}"
        return r.stdout

    def eject_drive(self, volume: str) -> None:
        """As Eject does it, through the same hook."""
        def out() -> bool:
            r = subprocess.run(twin.ns_chroot_cmd(SIDE, f"LD_PRELOAD=/tmp/edisksd-hook.so umount /media/{volume} 2>&1"), capture_output=True, text=True)
            with (twin.WORK / f"insert-{volume}.log").open("a") as f:
                f.write(f"eject {r.returncode}: {r.stdout}")
            return not r.returncode
        wait_for(out, timeout=10, interval=0.5, label=f"{volume} let go")

    def on_library(self, volume: str, script: str) -> str:
        """Runs a script of the bench on the drive's Database2 directory, in the player's namespace, as "d"."""
        r = self.in_ns(sys.executable, "-I", "-c", "import json, os, sqlite3, sys, zlib\nfrom contextlib import closing\nd = sys.argv[1]\n" + script,
                       str(self.library(volume).parent), check=False)
        assert not r.returncode, r.stderr[-800:]
        return r.stdout

    @contextmanager
    def slow_stick(self, kind: str):
        """The hook's socket behind SLOW_STICK while the block runs."""
        sock = twin.WORK / SIDE / "root/run/enginex/rb-ondemand.sock"
        log = twin.WORK / f"slow-{kind}.log"
        with log.open("w") as out:
            p = subprocess.Popen(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-m", "--", sys.executable, "-I", "-c", SLOW_STICK, str(sock),
                                  str(twin.WORK / SIDE / "root/media"), kind], stdout=out, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL)
        try:
            wait_for(lambda: "slow" in log.read_text(), timeout=10, label="the slow stick")
            yield log
        finally:
            p.terminate()
            p.wait()
            self.in_ns("mv", "-f", f"{sock}.real", str(sock))

    def library(self, volume: str) -> Path:
        return twin.WORK / SIDE / "root/media" / volume / "Engine Library/Database2/m.db"

    def row(self, volume: str, filename: str) -> dict | None:
        """The track's row, read from a copy taken in the player's namespace."""
        copy = twin.WORK / "row.db"
        self.in_ns("cp", str(self.library(volume)), str(copy), check=False)
        if not copy.is_file():
            return None
        with closing(sqlite3.connect(copy)) as db:
            r = db.execute("SELECT t.id, t.isAnalyzed, length(p.trackData), length(p.overviewWaveFormData), length(p.beatData), t.bpmAnalyzed "
                           "FROM Track t LEFT JOIN PerformanceData p ON p.trackId = t.id WHERE t.filename = ?", (filename,)).fetchone()
        copy.unlink()
        return None if r is None else dict(zip(("id", "analyzed", "track", "overview", "beats", "bpm"), r))

    # --- the player -----------------------------------------------------------------------------------------------

    def engine_log(self) -> str:
        return (twin.WORK / SIDE / "logs/engine.log").read_text(errors="replace")

    def analyzer_log(self) -> str:
        return subprocess.run(twin.ns_chroot_cmd(SIDE, "cat /var/log/enginex-uimod-oa.log 2>/dev/null"), capture_output=True, text=True).stdout

    def start(self, volumes: list[str]) -> None:
        src, _ = self.build
        start_side_custom(SIDE, src, extra_args=" ".join(f"-extraDriveDir=/media/{v}" for v in volumes), extra_env=self.args.engine_env)
        wait_ui_pack_ready(SIDE, evj_fn=console_ready if not twin.PLAYER else None)
        twin.ev(SIDE, "root.scViewApply({pads:false,fx:false,library:false,deckCount:'2 Decks',waveformCount:'2 Waveforms',waveformOrientation:'Horizontal'}); 'view'")
        self.set_style(self.args.style)

    def stop(self) -> None:
        subprocess.run(twin.ns_chroot_cmd(SIDE, "pkill -TERM -f '^/usr/Engine/Engine'; pkill -TERM -f '/tmp/stream-sync|shadow-twin-sync'; true"), check=False)
        for _ in range(50):
            if subprocess.run(twin.ns_chroot_cmd(SIDE, "pgrep -f '^/usr/Engine/Engine'"), capture_output=True).returncode:
                break
            time.sleep(0.1)
        subprocess.run(twin.ns_chroot_cmd(SIDE, "pkill -KILL -f '^/usr/Engine/Engine|/tmp/stream-sync|shadow-twin-sync'; true"), check=False)
        time.sleep(0.3)
        # An analysis that ended after its cell had been judged.
        for name in sorted(self.instant):
            late = len(re.findall(rf'Analyzed "{re.escape(name)}" in ', self.engine_log())) - self.counted.get(name, 0)
            if late > 0:
                self.results.append({"cell": "late", "track": name, "ok": False, "why": f"analysed {late} times after its load"})
        self.counted.clear()

    def set_style(self, style: str) -> None:
        """As a tap on the Control Center tile does it."""
        twin.ev(SIDE, f'root.scWave = "{style}"; root.scCall("waveform={style}"); "style"')
        shown = 'JSON.stringify([root.scWave, Planck.getProperty("/Client/Preferences/Profile/Application/WaveformStyle").translator.index])'
        wait_for(lambda: twin.evj(SIDE, shown) == [style, STYLES[style]], timeout=20, interval=0.3, label=f"the {style} waveform")
        self.style = style

    def set_overview(self, style: str) -> None:
        """Preferences > Track Overview Style."""
        prop = 'Planck.getProperty("/Client/Preferences/Profile/Application/TrackOverviewStyle").translator'
        index = OVERVIEWS.index(style)
        twin.ev(SIDE, f'{prop}.index = {index}; "overview"')
        wait_for(lambda: twin.evj(SIDE, f"JSON.stringify({prop}.index)") == index, timeout=10, interval=0.3, label=f"the {style} overview")

    @contextmanager
    def background_import(self, volume: str):
        """The import job, as the mount window starts it through systemd, while the block runs. Gives a test for "still at work"."""
        log = twin.WORK / f"import-{volume}.log"
        with log.open("w") as out:
            p = subprocess.Popen(["nice", "-n", "19", *twin.ns_chroot_cmd(SIDE, f"exec env GOMAXPROCS=1 /tmp/rb-bridge --import-path /media/{volume}")],
                                 stdout=out, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL)
        try:
            yield lambda: p.poll() is None and "are in the next library" not in log.read_text()
        finally:
            subprocess.run(twin.ns_chroot_cmd(SIDE, f"pkill -TERM -f 'import-path /media/{volume}'; true"), check=False)
            p.terminate()
            p.wait()

    def select(self, volume: str, rows: int) -> None:
        sources = wait_for(lambda: (s := list_sources(SIDE)) and any(volume in json.dumps(x) for x in s) and s, timeout=40, interval=0.4, label=f"the drive {volume}")
        for tap in range(3):  # a source that is tapped while Engine still looks through it shows an empty list, and a DJ taps it again
            index = next(x["i"] for x in sources if volume in json.dumps(x))
            twin.ev(SIDE, "const b = Planck.librarianController.browserSourceControllerPtr(); "
                          f"b.select(b.connectedSourceModel().index({index}, 0)); root.rtTr('/GUI/ShowBrowseView').state = true; 'selected'")
            try:
                wait_for(lambda: (b := browse_rows(SIDE)) and b["n"] >= rows and b, timeout=20, interval=0.25, label=f"{rows} rows of {volume}")
                return
            except AssertionError as e:
                shown, sources = browse_rows(SIDE), list_sources(SIDE)
                print(f"     tap {tap + 1}: {e}; the list {json.dumps(shown)[:300]}; the sources {json.dumps(sources)[:300]}", flush=True)
        raise AssertionError(f"{rows} rows of {volume} never came")

    def load(self, cell: str, spec: rb_stick.Spec, deck: int = 1, timeout: float = 60.0, expect: str = "instant", cues: bool = False) -> dict:
        """Loads the track from the list. expect: "instant" (no analysis may run) or "analysed" (rekordbox has none).
        cues: rekordbox's hot cue has to be there as well."""
        filename = Path(spec.rel).name
        title = spec.title or Path(spec.rel).stem
        shown = browse_rows(SIDE)
        at = next((r["i"] for r in shown["rows"] if any(squeeze(title) == squeeze(v.partition(":")[2]) for v in r["vals"])), None)
        if at is None:
            raise AssertionError(f"{title!r} is not in the list: {json.dumps(shown, ensure_ascii=False)[:600]}")
        log_at, oa_at = len(self.engine_log()), len(self.analyzer_log())
        twin.ev(SIDE, RECORDER.replace("%d", str(deck)))
        twin.ev(SIDE, "root.rtTr('/GUI/ShowBrowseView').state = true; 'open'")
        twin.ev(SIDE, f'root.rtTr("/Client/Librarian/{shown["who"]}/CurrentIndex").unnormalized = {at}; "row"')
        time.sleep(0.15)
        pressed = float(twin.ev(SIDE, f'root.rtPress("/Client/Librarian/LoadToDeck{deck}"); String(Date.now())'))
        started = time.monotonic()
        shots, state = [], {}
        settle, presses = None, 1
        while time.monotonic() - started < timeout:
            if self.args.shots and len(shots) < 24:
                shots.append(self.shot(f"{cell}-{self.style}-{spec.id}-{len(shots):02d}"))
            state = deck_info(SIDE, deck)
            if state["loaded"] and state["analyzed"] and squeeze(state["fn"]) == squeeze(filename):
                settle = settle or time.monotonic()
                if time.monotonic() - settle > self.args.settle:
                    break
            if presses == 1 and time.monotonic() - started > 8 and squeeze(state["fn"]) != squeeze(filename):
                presses = 2  # the script's press got lost: nothing at all happened on the deck
                pressed = float(twin.ev(SIDE, f'root.rtPress("/Client/Librarian/LoadToDeck{deck}"); String(Date.now())'))
            time.sleep(0.1)
        rows = twin.evj(SIDE, "JSON.stringify(root.rtBench.rows)")
        first = lambda want: next((round(r[0] - pressed) for r in rows if squeeze(r[4]) == squeeze(filename) and r[0] >= pressed - 5 and want(r)), None)
        log = self.engine_log()[log_at:]
        analysed = [m.group(0)[-160:] for m in re.finditer(rf'Analyzed "{re.escape(filename)}" in [^\n]*', log)]
        hook = [ln.split("engine-ui-hook: ", 1)[1][:150] for ln in log.splitlines() if "rekordbox stage for track" in ln]
        passes = [ln[:150] for ln in self.analyzer_log()[oa_at:].splitlines() if ln.strip()]
        result = {
            "cell": cell, "track": spec.name, "deck": deck, "style": self.style, "expect": expect,
            "loaded_ms": first(lambda r: r[1]), "analyzed_ms": first(lambda r: r[1] and r[2]), "bpm_ms": first(lambda r: r[3] > 0),
            "bpm": state.get("bpm"), "cue1pos": state.get("cue1pos"), "oa": len(analysed), "oa_passes": passes, "analysed": analysed, "hook": hook[:6], "presses": presses,
            "wave": next((ln.split("rekordbox waveform: ", 1)[1][:90] for ln in log.splitlines() if "rekordbox waveform: " in ln), ""),
        }
        result["ok"] = (result["loaded_ms"] is not None and result["oa"] == 0 and not any(" analyse " in p or "rgb-stock" in p for p in passes)
                        if expect == "instant" else result["loaded_ms"] is not None)
        whole = re.match(r"(\d+) of (\d+) blocks", result["wave"])
        detail = spec.wave if spec.wave is not None else bool({"EXT", "2EX"} & set(spec.anlz or ()))
        if expect == "instant" and detail and not (whole and whole[1] == whole[2] != "0"):
            result["ok"], result["why"] = False, "the large waveform was calculated"
        if "LOADING FAILED" in log:
            result["ok"], result["why"] = False, "Engine could not load the track"
        if cues and not result["cue1pos"]:
            result["ok"], result["why"] = False, "the hot cue is missing"
        if expect == "instant":
            self.instant.add(filename)
        self.counted[filename] = self.counted.get(filename, 0) + len(analysed)
        self.results.append(result)
        print(("PASS " if result["ok"] else "FAIL ") + json.dumps(result, ensure_ascii=False), flush=True)
        return result

    def eject(self, deck: int = 1) -> None:
        twin.ev(SIDE, f'var t = root.rtTr("/Engine/Deck{deck}/Track/EjectTrack"); if (t) t.state = true; "eject"')
        try:
            wait_for(lambda: not deck_info(SIDE, deck)["loaded"], timeout=15, label=f"deck {deck} empty")
        except AssertionError:
            pass  # Engine sometimes ignores the pulse; loading over it is the DJ's way as well
        time.sleep(0.8)

    def shot(self, name: str) -> str:
        self.shots.mkdir(parents=True, exist_ok=True)
        target = twin.WORK / SIDE / f"tmp/{name}.png"
        twin.ev(SIDE, f"root.rtTr('/GUI/ShowBrowseView').state = false; (root.parent || root).grabToImage(function(r){{ r.saveToFile('/tmp/{name}.png') }}); 'grab'")
        for _ in range(60):
            if target.is_file() and target.read_bytes()[-8:] == b"IEND\xaeB`\x82":
                shutil.move(target, self.shots / f"{name}.png")
                return name
            time.sleep(0.05)
        return ""


def matrix_specs(seconds: float) -> list[rb_stick.Spec]:
    """Every kind of file and of analysis a rekordbox stick has."""
    S = rb_stick.Spec
    return [
        S("mp3-info", "mp3", seconds=seconds),
        S("mp3-noinfo", "mp3-noinfo", bpm=126, seconds=seconds, first_beat_ms=310),
        S("aac", "m4a", bpm=124, seconds=seconds),
        S("wave", "wav", bpm=130, seconds=seconds),
        S("aiff", "aiff", bpm=132, seconds=seconds),
        S("flac", "flac", bpm=127, seconds=seconds),
        S("only-dat", "mp3", bpm=125, seconds=seconds, anlz=("DAT",)),
        S("dat-ext", "mp3", bpm=122, seconds=seconds, anlz=("DAT", "EXT")),
        S("never-analysed", "mp3", bpm=121, seconds=seconds, anlz=None),
        S("Ünïcode é 한글 ガラス Việt", "mp3", bpm=123, seconds=seconds, folder="Contents/Ärtist Việt/Älbum"),
    ]


def few(prefix: str, seconds: float) -> list[rb_stick.Spec]:
    """Three tracks that stand for the rest where a cell is about the drive or the style."""
    S = rb_stick.Spec
    return [S(f"{prefix}-mp3", "mp3", seconds=seconds), S(f"{prefix}-aac", "m4a", bpm=124, seconds=seconds),
            S(f"{prefix}-dat", "mp3", bpm=125, seconds=seconds, anlz=("DAT",))]


class Cells:
    """The cells, by group. A group names its volumes (all are there when Engine starts) and then loads."""

    def __init__(self, b: Bench, seconds: float):
        self.b, self.seconds, self.specs = b, seconds, {}

    def volume(self, name: str, specs: list[rb_stick.Spec], fs: str = "vfat", convert: bool = True, read_only: bool = False, alter=None, library: str = "device") -> None:
        """A stick; converted (inserted once, writable) and/or read-only when Engine sees it."""
        b, self.specs[name] = self.b, specs
        image = b.make_stick(name, specs, fs, alter=alter, library=library)
        if read_only:
            if convert:
                b.insert(name, image, "writable")
                b.eject_drive(name)
            print(f"insert {name}:", b.insert(name, image).strip().splitlines()[-3:], flush=True)
            return
        b.mount(name, image)
        print(f"bridge {name}:", b.bridge(name).strip().splitlines()[-1:], flush=True)

    # name: (prepare, run, run after a restart of Engine)
    def core_volumes(self): self.volume("RBCORE", matrix_specs(self.seconds))

    def core(self):
        specs = self.specs["RBCORE"]
        self.b.select("RBCORE", len(specs))
        for s in specs:
            self.b.load("first", s, expect="instant" if s.anlz else "analysed")
        for s in specs:
            self.b.load("second", s)
        # A player's other local layer is deck 3. Deck 2 mirrors its peer.
        # Keep the deck 3 check on four-deck consoles as well.
        four_decks = twin.BOARD in ("JC11", "JC11S", "JP21", "JP24", "RMZ2")
        self.b.load("other-deck", specs[0], deck=3 if twin.PLAYER or four_decks else 2)

    def core_again(self):
        specs = self.specs["RBCORE"]
        self.b.select("RBCORE", len(specs))
        for s in (specs[0], specs[6], specs[8], specs[9]):
            self.b.load("restart", s)

    def styles_volumes(self): self.volume("RBSTYLE", few("rgb", self.seconds) + few("3band", self.seconds))

    def styles(self):
        for style in ("rgb", "3band"):
            self.b.set_style(style)
            self.b.select("RBSTYLE", 6)
            specs = [s for s in self.specs["RBSTYLE"] if s.name.startswith(style)]
            for cell in ("first", "second"):
                for s in specs:
                    self.b.load(cell, s)
        # A style the DJ changes to after the track was loaded once.
        for style, name in (("denon", "rgb-aac"), ("rgb", "3band-aac")):
            self.b.set_style(style)
            self.b.load(f"changed-to-{style}", next(s for s in self.specs["RBSTYLE"] if s.name == name))
        self.b.set_style(self.b.args.style)

    # rekordbox 7 can export a stick that has exportLibrary.db (OneLibrary) and no export.pdb.
    def onelib_volumes(self): self.volume("RBONE", few("one", self.seconds), library="one")

    def onelib(self):
        self.b.select("RBONE", 3)
        for cell in ("onelib", "onelib-again"):
            for s in self.specs["RBONE"]:
                self.b.load(cell, s, cues=True)

    # rekordbox 5 writes neither a OneLibrary nor a .2EX: every kind of file it takes, with the two older analysis files.
    def rb5_volumes(self):
        self.volume("RBFIVE", [rb_stick.Spec(f"rb5-{c}", c, bpm=120 + i, seconds=self.seconds, anlz=("DAT", "EXT")) for i, c in enumerate(rb_stick.CODECS)])

    def rb5(self):
        self.b.select("RBFIVE", len(rb_stick.CODECS))
        for cell in ("rb5", "rb5-again"):
            for s in self.specs["RBFIVE"]:
                self.b.load(cell, s, cues=True)

    # Track Overview Style, with both of Engine's waveforms: each style's first loads are of tracks nothing has loaded yet.
    def overview_volumes(self):
        self.volume("RBOVER", [s for o in OVERVIEWS for w in ("denon", "rgb") for s in few(f"{o}-{w}", self.seconds)])

    def overview(self):
        for over in OVERVIEWS:
            self.b.set_overview(over)
            for style in ("denon", "rgb"):
                self.b.set_style(style)
                self.b.select("RBOVER", 12)
                for cell in (f"overview-{over}", f"overview-{over}-again"):
                    for s in self.specs["RBOVER"]:
                        if s.name.startswith(f"{over}-{style}"):
                            self.b.load(cell, s)
        self.b.set_overview("half")
        self.b.set_style(self.b.args.style)

    # The DJ added thousands of tracks to a stick this deck knows: the rows come into a next library in the background, and he
    # loads tracks from the one that is there meanwhile.
    def import_volumes(self):
        self.volume("RBIMP", few("import", self.seconds) + few("import2", self.seconds))

    def importing(self):
        self.b.select("RBIMP", 6)
        larger = twin.WORK / "larger.pdb"
        larger.write_bytes(rb_stick.device_library(self.specs["RBIMP"] + rb_stick.more_rows(self.specs["RBIMP"], 8000)))
        self.b.in_ns("cp", str(larger), str(twin.WORK / SIDE / "root/media/RBIMP/PIONEER/rekordbox/export.pdb"))
        during = 0
        with self.b.background_import("RBIMP") as at_work:
            for s in self.specs["RBIMP"]:
                self.b.load("import", s)
                during += at_work()
        print(f"IMPORT: {during} of 6 loads were over before the import was", flush=True)
        self.b.results.append({"cell": "import", "track": "loads during the import", "ok": during >= 3, "why": f"only {during} of 6"})

    def drives_volumes(self):
        self.volume("RBEXFAT", few("exfat", self.seconds), "exfat")
        self.volume("RBHFS", few("hfs", self.seconds), "hfsplus")

    def drives(self):
        for name in ("RBEXFAT", "RBHFS"):
            self.b.select(name, 3)
            for s in self.specs[name]:
                self.b.load("first", s)

    def readonly_volumes(self):
        # Write-protected: never in the deck unlocked (the first two), and in it unlocked once.
        self.volume("RBRONEW", few("ronew", self.seconds), convert=False, read_only=True)
        self.volume("RBROXFAT", few("roxfat", self.seconds), fs="exfat", convert=False, read_only=True)
        self.volume("RBROOLD", few("roold", self.seconds), read_only=True)

    def readonly(self):
        for name in ("RBROOLD", "RBRONEW", "RBROXFAT"):
            self.b.select(name, 3)
            for cell in ("read-only", "read-only-again"):
                for s in self.specs[name]:
                    self.b.load(cell, s, cues=True)

    def why_volumes(self):
        """One track for each reason the row fill has to leave a row alone, or to do without one of rekordbox's files."""
        S, sec = rb_stick.Spec, self.seconds
        specs = [
            S("bad-2ex", "mp3", seconds=sec), S("bad-ext", "mp3", bpm=126, seconds=sec), S("no-2ex-bad-ext", "mp3", bpm=125, seconds=sec, anlz=("DAT", "EXT"), wave=False),
            S("header", "mp3", bpm=124, seconds=sec, wave=False), S("own-row", "mp3", bpm=123, seconds=sec), S("deck-cue", "mp3", bpm=122, seconds=sec),
            S("half-row", "mp3", bpm=121, seconds=sec), S("ünd é", "mp3", bpm=120, seconds=sec, folder="Contents/Málaga"),
        ]
        # An export made on a Mac may spell a name with separate accents; the Mac writes the file's with whole letters.
        specs[-1].export_rel = unicodedata.normalize("NFD", "Contents/Málaga/ünd é.mp3")
        by = {s.name: s for s in specs}

        def alter(root: Path) -> None:
            def anlz(name: str, ext: str) -> Path:
                return (root / by[name].anlz_path.lstrip("/")).with_suffix(ext)

            for name, ext in (("bad-2ex", ".2EX"), ("bad-ext", ".EXT"), ("no-2ex-bad-ext", ".EXT")):
                f = anlz(name, ext)
                f.write_bytes(f.read_bytes()[: f.stat().st_size * 2 // 5])
            # A file whose first frame is far behind its tag: Engine finds it, a short look at the header does not.
            audio = root / by["header"].rel
            data = audio.read_bytes()
            at = 10 + sum((data[6 + i] & 127) << (21 - 7 * i) for i in range(4)) if data[:3] == b"ID3" else 0
            audio.write_bytes(data[:at] + bytes(400 << 10) + data[at:])

        self.volume("RBWHY", specs, alter=alter)
        self.b.on_library("RBWHY", """
with closing(sqlite3.connect(d + "/m.db")) as db, db:
    one = lambda name: db.execute("SELECT id FROM Track WHERE filename LIKE ?", (name + "%",)).fetchone()[0]
    db.execute("UPDATE Track SET pdbImportKey = NULL WHERE id = ?", (one("own-row"),))
    db.execute("UPDATE PerformanceData SET thirdPartySourceId = NULL WHERE trackId IN (?, ?)", (one("own-row"), one("deck-cue")))
    db.execute("UPDATE PerformanceData SET trackData = ? WHERE trackId = ?", (b"\\0\\0\\0\\x44" + zlib.compress(bytes(68)), one("half-row")))
""")

    def why(self):
        self.b.select("RBWHY", len(self.specs["RBWHY"]))
        for cell in ("why", "why-again"):
            for s in self.specs["RBWHY"]:
                self.b.load(cell, s)

    # A stick too slow for the load: the hook stops waiting after 1.5 s and Engine reads an empty row. In the second half the
    # row is full again before the analyzer asks: that is still this load, not the DJ asking for a new analysis.
    def slow_volumes(self):
        self.volume("RBSLOW", few("slow", self.seconds) + few("race", self.seconds))

    def slow(self):
        self.b.select("RBSLOW", 6)
        for kind in ("slow", "race"):
            with self.b.slow_stick(kind) as log:
                for s in self.specs["RBSLOW"]:
                    if s.name.startswith(kind):
                        self.b.load(f"{kind}-stick", s)
            if kind == "race":
                filled = log.read_text().count("before the analyzer's question")
                self.b.results.append({"cell": "race-stick", "track": "row filled in between", "ok": filled == 3, "why": f"{filled} of 3 rows"})
        for s in self.specs["RBSLOW"]:
            self.b.load("slow-again", s)  # without the hot cues: they come back with the next insert

    def slow_between(self):
        """The stick goes out and in again."""
        print("bridge RBSLOW again:", self.b.bridge("RBSLOW").strip().splitlines()[-1:], flush=True)

    def slow_again(self):
        self.b.select("RBSLOW", 6)
        for s in self.specs["RBSLOW"]:
            self.b.load("slow-reinserted", s, cues=True)

    # What a stick is like that an older EngineX converted: every row complete, in the state files of that build.
    def old_volumes(self):
        self.volume("RBOLD19", few("old19", self.seconds))
        self.volume("RBRULES", few("rules", self.seconds))

    def old(self):
        for name in ("RBOLD19", "RBRULES"):
            self.b.select(name, 3)
            for s in self.specs[name]:
                self.b.load("filled", s)

    def old_between(self):
        """Engine is stopped: the rows its loads filled become an older build's."""
        b = self.b
        # 5.3.0.5 of 2026-11-19: all rows with the import mark, no overview files, its own state database, no snapshot.
        b.on_library("RBOLD19", """
import shutil
for n in (".rb-bridge-snapshot", ".rb-bridge-browse"):
    if os.path.exists(d + "/" + n): os.unlink(d + "/" + n)
shutil.rmtree(d + "/OverviewData", ignore_errors=True)
with closing(sqlite3.connect(d + "/m.db")) as db, db:
    db.execute("UPDATE PerformanceData SET thirdPartySourceId = 1 WHERE beatData IS NOT NULL")
    rows = db.execute("SELECT path, id FROM Track").fetchall()
    lists = db.execute("SELECT id FROM Playlist").fetchall()
with closing(sqlite3.connect(d + "/.rb-bridge-state.db")) as s, s:
    s.execute("CREATE TABLE BridgeState(path TEXT PRIMARY KEY, trackId INTEGER, fingerprint TEXT)")
    s.execute("CREATE TABLE BridgePlaylist(sourceId INTEGER PRIMARY KEY, listId INTEGER)")
    s.execute("CREATE TABLE BridgeAnalysis(trackId INTEGER PRIMARY KEY, sourceJSON BLOB, audioJSON BLOB)")
    s.execute("CREATE TABLE BridgeLibrary(uuid TEXT)")
    s.executemany("INSERT INTO BridgeState VALUES(?, ?, ?)", [(p, i, "%064x" % i) for p, i in rows])
    s.executemany("INSERT INTO BridgePlaylist VALUES(?, ?)", [(n + 1, i[0]) for n, i in enumerate(lists)])
""")
        # A build of the rules before these: the snapshot says so, and the deck's journal of the rows it filled.
        rules = int(b.on_library("RBRULES", """
raw = open(d + "/.rb-bridge-snapshot", "rb").read()
end = raw.rstrip(b"\\n").rfind(b"\\n") + 1
head, rest = raw[:end].split(b"\\n", 1)
h = json.loads(head[5:])
was = h["rules"]
h["rules"] = was - 1
h["stamp"] = "v%d %s" % (was - 1, h["stamp"].partition(" ")[2])
body = b"RBS2 " + json.dumps(h, separators=(",", ":")).encode() + b"\\n" + rest
records = raw[end:].split()[1]
open(d + "/.rb-bridge-snapshot", "wb").write(body + b"E " + records + b" %08x\\n" % zlib.crc32(body))
print(was)
"""))
        older = b.on_library("RBOLD19", 'print(sqlite3.connect(d + "/m.db").execute("SELECT uuid FROM Information").fetchone()[0])').strip()
        for journal in (twin.WORK / SIDE / "data/enginex/rb-stage").glob("*/filled.jsonl"):
            if journal.parent.name == older:
                journal.unlink()  # that build kept no journal of its fills on the deck
                continue
            text = journal.read_text()
            journal.write_text(text.replace(f'"v":{rules}', f'"v":{rules - 1}'))
        for name in ("RBOLD19", "RBRULES"):
            print(f"bridge {name} again:", b.bridge(name).strip().splitlines()[-1:], flush=True)
            for s in self.specs[name]:
                print("ROW after the insert", name, s.name, b.row(name, Path(s.rel).name), flush=True)

    def old_again(self):
        for name in ("RBOLD19", "RBRULES"):
            for style in ("denon", "rgb"):
                self.b.set_style(style)
                self.b.select(name, 3)
                for s in self.specs[name]:
                    self.b.load(f"older-library-{style}", s)
        self.b.set_style(self.b.args.style)


# True: part of the core
GROUPS = {"core": True, "styles": True, "why": True, "slow": True, "onelib": True, "rb5": False, "overview": False, "import": False, "old": False, "drives": False, "readonly": False}


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--full", action="store_true", help="every group")
    ap.add_argument("--groups", default="", help=f"only these, comma separated: {', '.join(GROUPS)}")
    ap.add_argument("--style", default="denon", choices=tuple(STYLES))
    ap.add_argument("--seconds", type=float, default=60.0, help="length of the tracks")
    ap.add_argument("--settle", type=float, default=2.0, help="seconds to keep watching after a track is ready")
    ap.add_argument("--shots", action="store_true", help="a screenshot about every half second of each load")
    ap.add_argument("--report-only", action="store_true", help="always exit 0")
    ap.add_argument("--keep", action="store_true", help="leave the sandbox up")
    ap.add_argument("--reuse", action="store_true", help="take the suite, packs and hook an earlier run of this work directory built")
    ap.add_argument("--engine-env", default="")
    args = ap.parse_args()
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    groups = args.groups.split(",") if args.groups else [g for g, core in GROUPS.items() if core or args.full]

    b = Bench(args)
    b.build = twin.prepare_build_source(local=True)
    twin.ensure_base_artifacts(*b.build, build_suite=not args.reuse, build_packs=not args.reuse, build_hook=not args.reuse)
    twin.setup_network()
    twin.write_instance_configs(SIDE, "auto", *b.build)
    twin.start_namespace_holder(SIDE, b.build[0])
    cells = Cells(b, args.seconds)
    try:
        for g in groups:
            getattr(cells, f"{g}_volumes")()
        b.start(list(cells.specs))
        for g in groups:
            getattr(cells, "importing" if g == "import" else g)()
        again = [g for g in groups if hasattr(cells, f"{g}_again")]
        if again:
            b.stop()
            for g in again:
                getattr(cells, f"{g}_between", lambda: None)()
            b.start(list(cells.specs))
            for g in again:
                getattr(cells, f"{g}_again")()
        b.stop()
        for volume, specs in cells.specs.items():
            for s in specs:
                print("ROW", volume, s.name, b.row(volume, Path(s.rel).name), flush=True)
    finally:
        (twin.WORK / "out").mkdir(exist_ok=True)
        (twin.WORK / "out/results.json").write_text(json.dumps(b.results, indent=1, ensure_ascii=False))
        for name in ("engine.log", "stream-sync.log"):
            log = twin.WORK / SIDE / "logs" / name
            if log.is_file():
                shutil.copy2(log, twin.WORK / "out" / name)
        if not args.keep:
            twin.cmd_down(argparse.Namespace(clean=False, purge=False))
            for image in twin.WORK.glob("*.img"):
                image.unlink()
    failed = [r for r in b.results if not r["ok"]]
    print(f"{len(b.results) - len(failed)}/{len(b.results)} loads passed", *(f"FAILED {r['cell']} {r['track']} ({r.get('style', '')}) {r.get('why', 'analysed again')}" for r in failed), sep="\n")
    return 0 if args.report_only or not failed else 1


if __name__ == "__main__":
    sys.exit(main())
