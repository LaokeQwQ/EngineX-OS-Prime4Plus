#!/usr/bin/env python3
"""A song nobody has analysed: does the shadow show the source's own large waveform at once, and does nothing jump when Engine takes over?

Two linked SC5000 at a unit's speed: every thread of both Engines and both services gets 1/--slow of a processor, a millisecond at a time.
The songs (made here, or --files) are loaded on unit A one after the other; both screens are taken as often as they come, about every two
seconds, until unit B's Engine has its copy and some time after. The lane of Deck 1 is compared dot by dot. A song fails when B's lane does
not look like A's within --within seconds of A's own, or stops doing so afterwards: another picture, a gap while the analysis comes or
while Engine there loads the copy.

    SHADOW_TWIN_WORK=<fresh> python3 tools/shadow-twin/twin.py build --local
    SHADOW_TWIN_WORK=<same> enginex-run sandbox -- python3 tools/shadow-twin/check_shadow_cover.py [--style rgb] [--only wav,mp3]
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
import sys
import threading
import time
from pathlib import Path

import numpy as np
from PIL import Image

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_shadow_waves as csw  # noqa: E402
import twin  # noqa: E402

LANE = (40, 492, 1268, 588)  # Deck 1 of the four, on both screens
LIMIT = 8.0  # mean difference of the lane, of 255; an empty lane beside a drawn one has 20 to 50, our own older drawing 22
SERVICES = (b"stream-sync", b"shadow-twin-sync")

STATE = """JSON.stringify((function(){const g=p=>root.rtTr('/Engine/Deck1'+p)||{},at=(root.scShadowAt&&root.scShadowAt[1])||{},s=root.scShadowDisplay[1],m=s&&s.meta,w=PlanckGUI.waveformPositionItem(1);
return {an:!!g('/Track/SongAnalyzed').state,loaded:!!g('/Track/SongLoaded').state,ready:!!at.ready,cover:!!s,src:m&&m.detailSource||'',pending:!!(m&&m.detailPending),wf:w?w.currentPosition:null}})())"""


def both(fn):
    out = {}
    jobs = [threading.Thread(target=lambda s=s: out.__setitem__(s, fn(s))) for s in "AB"]
    for j in jobs:
        j.start()
    for j in jobs:
        j.join()
    return out


def processes() -> dict[str, dict[int, str]]:
    """The Engines, their analysers and the services of both units."""
    side = {subprocess.check_output(["ip", "netns", "exec", twin.SIDE_CFG[s]["netns"], "readlink", "/proc/self/ns/net"], text=True).strip(): s for s in "AB"}
    out: dict[str, dict[int, str]] = {"A": {}, "B": {}}
    for p in Path("/proc").glob("[0-9]*"):
        try:
            argv0, ns = (p / "cmdline").read_bytes().split(b"\0")[0], os.readlink(p / "ns/net")
        except OSError:
            continue
        if ns in side and (argv0 == b"/usr/Engine/Engine" or b"OfflineAnalyzer" in argv0 or any(n in argv0 for n in SERVICES)):
            out[side[ns]][int(p.name)] = "service" if any(n in argv0 for n in SERVICES) else "engine"
    return out


class Slowed:
    """A cgroup for every thread of a process: 1 ms of each `factor` ms, as on a processor that much slower."""

    def __init__(self, pid: int, factor: float):
        self.pid, self.factor, self.base = pid, factor, Path(f"/sys/fs/cgroup/shadow-cover-{os.getpid()}-{pid}")
        self.done: set[str] = set()
        self.base.mkdir()
        (self.base / "cgroup.procs").write_text(str(pid))
        self.job = threading.Thread(target=self.run, daemon=True)
        self.job.start()

    def run(self) -> None:
        first = True
        while Path(f"/proc/{self.pid}").is_dir():
            try:
                threads = os.listdir(f"/proc/{self.pid}/task")
            except OSError:
                break
            for t in threads:
                if t in self.done:
                    continue
                d = self.base / f"t{t}"
                self.done.add(t)
                try:
                    d.mkdir()
                    (d / "cgroup.type").write_text("threaded")
                    if first:
                        (self.base / "cgroup.subtree_control").write_text("+cpu")
                        first = False
                    (d / "cpu.max").write_text(f"1000 {int(1000 * self.factor)}")
                    (d / "cgroup.threads").write_text(t)
                except OSError:
                    pass  # it has ended meanwhile
            time.sleep(0.02)
        time.sleep(0.5)

    def close(self) -> None:
        self.job.join(15)
        for d in [p for p in self.base.iterdir() if p.is_dir()] + [self.base]:
            try:
                d.rmdir()
            except OSError as e:
                print("left behind:", d, e)


def used(pids: dict[int, str]) -> tuple[float, float]:
    """Seconds of processor and MB of memory of a unit's service."""
    cpu = mem = 0.0
    for pid, kind in pids.items():
        if kind != "service":
            continue
        try:
            f = Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()
            cpu += (int(f[11]) + int(f[12])) / os.sysconf("SC_CLK_TCK")
            mem += sum(int(line.split()[1]) for line in Path(f"/proc/{pid}/status").read_text().splitlines() if line.startswith("VmRSS")) / 1024
        except OSError:
            pass
    return cpu, mem


def screen(side: str, name: str, keep: Path) -> Image.Image | None:
    f = twin.WORK / side / f"tmp/cover-{name}.png"
    f.unlink(missing_ok=True)
    twin.ev(side, f"(root.parent||root).grabToImage(function(r){{r.saveToFile('/tmp/cover-{name}.png')}});'grab'", timeout=40)
    end = time.monotonic() + 12
    while time.monotonic() < end:
        if f.is_file() and f.stat().st_size > 1024 and f.read_bytes().endswith(b"IEND\xaeB`\x82"):
            im = Image.open(f).convert("RGB")
            im.save(keep / f"{name}-{side}.png")
            f.unlink()
            return im
        time.sleep(0.03)
    return None


def lane(im: Image.Image) -> np.ndarray:
    return np.asarray(im.crop(LANE)).astype(int)


def judge(name: str, rows: list[dict], within: float) -> list[str]:
    """A row is a moment on A and one on B up to two seconds apart: what changes within it is judged by the next one. B has `within` seconds from
    the first sight of A's waveform, and again when A's deck goes somewhere else (to its first beat, a seek); from then on B's lane stays A's."""
    has = [r for r in rows if r["litA"] > 5 and r["at"] > 0.5]
    if not has:
        return [f"{name}: unit A drew nothing"]
    bad, since, place, same = [], has[0]["at"], rows[0]["seek"][0], False
    for r in has:
        if r["seek"][0] != place:
            since, place, same = r["at"], r["seek"][0], False
            continue  # it went there before or after the picture was taken
        if r["mean"] <= LIMIT:
            if not same:
                print(f"   A's waveform from {since} s, the same on B from {r['at']} s")
            same = True
        elif same or r["at"] - since > within:
            what = "another one again" if same else f"not A's, which is there since {since} s"
            bad.append(f"{name}: at {r['at']} s B's lane is {what} ({r['mean']} of 255, {r['B']})")
    return bad


def one(n: int, name: str, a, keep: Path, pids: dict) -> list[str]:
    before = {s: used(pids[s])[0] for s in "AB"}
    twin.ev("A", f"root.rtTr('/Client/Librarian/AddToDatabaseAndLoadToDeck1').url='file:///data/music/{name}';'load'", timeout=40)
    t0, sought, rows = time.monotonic(), False, []
    print(f"== {name}", flush=True)
    while (at := time.monotonic() - t0) < a.secs:
        if a.seek > 0 and not sought and twin.evj("A", STATE, timeout=40)["loaded"]:
            twin.ev("A", f"root.rtTr('/Engine/Deck1/Track/SetSongPosition').value={a.seek:.4f};'seek'", timeout=40)
            sought = True
        shots = both(lambda s: screen(s, f"{n}-{len(rows):02d}", keep))
        state = both(lambda s: twin.evj(s, STATE, timeout=40))
        if shots["A"] is None or shots["B"] is None:
            continue
        x, y = lane(shots["A"]), lane(shots["B"])
        d, lit = np.abs(x - y), (x.max(2) > 24) | (y.max(2) > 24)
        off = d.max(2) > 25
        r = dict(at=round(at, 1), to=round(time.monotonic() - t0, 1), litA=round((x.max(2) > 24).mean() * 100, 1), litB=round((y.max(2) > 24).mean() * 100, 1), mean=round(float(d.mean()), 2),
                 off_lane=round(off.mean() * 100, 2), off_lit=round(off.sum() * 100 / max(1, int(lit.sum())), 1), analysed=state["A"]["an"],
                 B="cover " + (state["B"]["src"] or "-") + (" pending" if state["B"]["pending"] else "") if state["B"]["cover"] else "engine", seek=[state[s]["wf"] for s in "AB"])
        rows.append(r)
        print(json.dumps(r), flush=True)
        time.sleep(max(0, 1.0 - (time.monotonic() - t0 - at)))
    for s in "AB":
        cpu, mem = used(pids[s])
        print(f"   service of {s}: {cpu - before[s]:.2f} s of processor, {mem:.0f} MB")
    return judge(name, rows, a.within)


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--style", choices=("bands", "rgb"), default="bands")
    ap.add_argument("--only", default="wav,mp3,m4a", help="comma list of check_shadow_waves.SONGS")
    ap.add_argument("--files", default="", help="comma list of audio files in their place")
    ap.add_argument("--mode", choices=("engine", "display"), default="engine", help="display: All CDJ Mode, where Engine on B never loads the copy")
    ap.add_argument("--zoom", type=float, default=0, help="seconds of the song on the lane, on both units")
    ap.add_argument("--slow", type=float, default=3.2)
    ap.add_argument("--seek", type=float, default=0.35, help="0: as a DJ loads a song, it stands at its first beat once it is analysed")
    ap.add_argument("--secs", type=float, default=34)
    ap.add_argument("--within", type=float, default=4.0)
    a = ap.parse_args()
    keep = twin.WORK / "out" / f"cover-{a.style}-{a.mode}-{a.zoom:g}"
    shutil.rmtree(keep, ignore_errors=True)
    keep.mkdir(parents=True)
    twin.cmd_up(argparse.Namespace(ref=None, fetch=False, local=True, mode=a.mode, delay_ms=2.0, jitter_ms=1.1, build_hook=False, minimal=False, prebuilt=True))
    slowed: list[Slowed] = []
    bad: list[str] = []
    try:
        folder = twin.WORK / "A/data/music"
        folder.mkdir(parents=True, exist_ok=True)
        if a.files:
            names = []
            for i, f in enumerate(a.files.split(",")):
                names.append(f"cover-{a.style}-{i}{Path(f).suffix}")
                shutil.copy(f, folder / names[-1])
        else:
            names = [csw.make(s, folder) for s in a.only.split(",")]
        both(lambda s: twin.ev(s, f"root.rtTr('/Client/Preferences/Profile/Application/WaveformStyle').index={int(a.style == 'rgb')};'style'", timeout=40))
        if a.zoom:
            both(lambda s: twin.ev(s, f"root.scZoomProp.translator.unnormalized={a.zoom};'zoom'", timeout=40))
        pids = processes()
        if a.slow > 1:
            slowed = [Slowed(pid, a.slow) for s in "AB" for pid in pids[s]]
            time.sleep(2)
        for n, name in enumerate(names):
            bad += one(n, name, a, keep, pids)
        for f in sorted((twin.WORK / "A/run/enginex/waves").glob("*")):
            print("   shared:", f.name, f.stat().st_size)
    finally:
        for s in "AB":
            shutil.copy(twin.WORK / s / "logs/engine.log", keep / f"engine-{s}.log")
            debug = twin.WORK / s / "tmp/enginex-shadow-debug.log"  # what each service heard and said, with times
            if debug.is_file():
                shutil.copy(debug, keep / f"shadow-{s}.log")
        twin.cmd_down(argparse.Namespace(clean=False))
        for s in slowed:
            s.close()
    for s in "AB":
        for line in (keep / f"engine-{s}.log").read_text(errors="replace").splitlines():
            if "waveform for linked" in line or "source's waveform" in line:
                print(f"   {s}:", line)
    for b in bad:
        print("FAIL", b)
    print(f"{len(bad)} failure(s), {len(names)} songs")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
