#!/usr/bin/env python3
"""An evening on two linked players in fast motion: what grows (#499). A and B load in turn, both play, each shows the other's deck as a
shadow deck; now and then the Control Center opens. Every --every loads both Engines are measured (az01-packer/ui-soak-trace.c), and
az01-packer/ui_soak_report.py prints the slopes of <work>/soak/A and <work>/soak/B.

    SHADOW_TWIN_WORK=<fresh> python3 tools/shadow-twin/twin.py build --local          # outside the host's slot
    SHADOW_TWIN_WORK=<same>  enginex-run sandbox -- python3 tools/shadow-twin/check_soak.py --music <folder of audio files> --loads 100
--rest <minutes>: no loads, the decks play on (the control).
"""
from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import twin  # noqa: E402

TOOLS = twin.REPO / "tools/az01-packer"

HELPERS = (TOOLS / "ui-soak-helpers.js").read_text()


def tools() -> None:
    made = []
    for name in ("ui-monkey-log", "ui-soak-trace"):
        out = twin.WORK / f"bin/{name}.so"
        subprocess.run([twin.CC, "-O2", "-Wall", "-Wextra", "-Werror", "-shared", "-fPIC", "-o", str(out), str(TOOLS / f"{name}.c"), "-ldl", "-lpthread"], check=True)
        made.append(str(out))
    os.environ["SHADOW_TWIN_PRELOAD"] = ":".join(reversed(made))
    os.environ["SHADOW_TWIN_ENV"] = "UIMONKEY_LOG=/tmp/qt.tsv UIMONKEY_SNAP=/tmp/soak.tsv ENGINEX_BOOTVID=0"


def ev(side: str, js: str) -> str:
    for attempt in range(3):
        try:
            return twin.ev(side, js, name="soak", timeout=40)
        except TimeoutError:
            if attempt == 2:
                raise
    return ""


def measure(label: str) -> None:
    n = label if label.isdigit() else "0"

    def one(side: str) -> None:
        ev(side, "root.rtTr('/GUI/CloseDialogs').state = true; PlanckGUI.views.controlCenter.close(); 'closed'")
        time.sleep(1.5)
        ev(side, f"root.rtBench.gc({n})")
        time.sleep(0.7)
        ev(side, f"root.rtBench.snap({json.dumps(label)})")
    twin.both(one)


def keep() -> None:
    for side in twin.SIDES:
        out = twin.WORK / "soak" / side
        out.mkdir(parents=True, exist_ok=True)
        for name in ("qt.tsv", "soak.tsv"):
            if (twin.WORK / side / "tmp" / name).is_file():
                shutil.copy2(twin.WORK / side / "tmp" / name, out / name)


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--music", required=True)
    ap.add_argument("--loads", type=int, default=100)
    ap.add_argument("--every", type=int, default=10)
    ap.add_argument("--rest", type=float, default=0)
    ap.add_argument("--settle", type=float, default=2.0, help="seconds after each load, for the copy to reach the other player")
    args = ap.parse_args()
    tools()
    subprocess.run([sys.executable, str(twin.HERE / "twin.py"), "up", "--local", "--prebuilt", "--mode", "auto"], check=True)
    songs = sorted(p for p in Path(args.music).iterdir() if p.suffix in (".mp3", ".wav", ".flac", ".m4a"))
    mine = {side: songs[i::2] for i, side in enumerate(twin.SIDES)}
    for side in twin.SIDES:
        for p in mine[side]:
            shutil.copy2(p, twin.WORK / side / "data/music" / f"{side.lower()}-{p.name}")
        print(side, ev(side, "root.rtBench = root.rtBench || " + HELPERS + "; 'ready'"), len(mine[side]), "tracks", flush=True)
    measure("start")
    for n in range(1, int(args.rest) + 1):
        time.sleep(55)
        twin.both(lambda s: ev(s, f"root.rtBench.lag({n}, 'rest')"))
        measure(f"rest{n}")
        keep()
    for n in range(0 if args.rest else args.loads):
        side = twin.SIDES[n % 2]
        song = mine[side][(n // 2) % len(mine[side])]
        deck = twin.SIDE_CFG[side]["deck"]
        T = f"/Engine/Deck{deck}"
        twin.both(lambda s: ev(s, f"root.rtBench.lag({n}, 'rest')"))
        ev(side, f"root.rtTr('{T}/Play').state = false; root.rtBench.watch({n}, {deck}, 'own'); "
                 f"root.rtTr('/Client/Librarian/AddToDatabaseAndLoadToDeck{deck}').url = {json.dumps('file:///data/music/' + side.lower() + '-' + song.name)}; 'asked'")
        until = time.monotonic() + 60
        while time.monotonic() < until and ev(side, "String(root.rtBench.busy())") != "0":
            time.sleep(0.2)
        ev(side, f"root.rtTr('{T}/Play').state = true; root.rtTr('{T}/Track/QuickCue1').state = true; 'plays'")
        time.sleep(args.settle)
        twin.both(lambda s: ev(s, f"root.rtBench.lag({n}, {json.dumps('own load' if s == side else 'load on the other player')})"))
        if n % args.every == args.every - 1:
            twin.both(lambda s: ev(s, "PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameControlCenter); 'open'"))
            time.sleep(1)
            other = twin.SIDES[1 - n % 2]
            shadow = twin.SIDE_CFG[other]["shadow_deck"]
            print(n + 1, "loads; the other player shows:", ev(other, f"String(root.rtTr('/Engine/Deck{shadow}/Track/FileName').string)"), flush=True)
            measure(str(n + 1))
            keep()
    twin.both(lambda s: ev(s, "for (let d = 1; d <= 4; d++) root.rtTr('/Engine/Deck' + d + '/Play').state = false; 'stopped'"))
    time.sleep(20)
    measure("end")
    twin.both(lambda s: ev(s, "console.warn('UIMK TRIM|trim'); 'trimmed'"))
    time.sleep(1)
    keep()
    print("SOAK DONE", flush=True)


if __name__ == "__main__":
    try:
        main()
    finally:
        subprocess.run([sys.executable, str(twin.HERE / "twin.py"), "down"], check=False)
