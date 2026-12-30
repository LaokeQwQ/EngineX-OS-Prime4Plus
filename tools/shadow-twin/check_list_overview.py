#!/usr/bin/env python3
"""A song on a deck keeps its small waveform in the list when the list is read again, in the real Engine of any model.

Engine reads the list again when a song is marked as played (about half a minute after its start). It builds the row of a song that
is on a deck from what it kept at the load, and a rekordbox song loaded for the first time had no waveform then: the row came back
without one although the deck shows it. Here a rekordbox stick the unit has never seen is read: two songs are loaded, the first one
plays, and once the list has been read again every row has its small waveform. Then the second song is taken off its deck and
loaded again, and the decks are loaded a few more times with the list open.

    SHADOW_TWIN_WORK=... SHADOW_TWIN_BOARD=JP07 python3 tools/shadow-twin/check_list_overview.py build
    SHADOW_TWIN_WORK=... enginex-run sandbox -- python3 tools/shadow-twin/check_list_overview.py run

Exit code 0: the row of the second song had no preview of its own and showed its waveform. 1: a row was without one. 2: Engine
gave the row its own preview this time, so nothing was shown either way.
"""

from __future__ import annotations

import argparse
import contextlib
import json
import re
import shutil
import subprocess
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import rb_stick
import twin
import check_rb_no_reanalysis as crn
from check_link_ondemand import deck_info, wait_for
from check_rb_browse import Browse

SIDE, VOL = crn.SIDE, "RBLIST"
_ready = crn.wait_ui_pack_ready
crn.wait_ui_pack_ready = lambda side, evj_fn=None: _ready(side, evj_fn=crn.console_ready)  # a unit by itself has no role

ROWS = r"""(() => { const out = [];
  const view = (it, d) => { if (!it || d > 12) return null; if (it.objectName === "Library_WaveformOverview_WaveformOverviewView") return it;
    const c = it.children || []; for (let i = 0; i < c.length; i++) { const f = view(c[i], d + 1); if (f) return f } return null };
  const go = (it, d) => { if (!it || d > 60) return;
    if (it.objectName === "overview_tracklist") { let p = it.parent; while (p && p.modelData === undefined) p = p.parent; if (!p) return;
      const v = view(it, 0), own = p.modelData.preview ? p.modelData.preview.ptr : null;
      out.push({i: p.index, song: String(p.modelData.song), own: own ? String(own) : "", drawn: !!(it.visible && v && v.hasValidData)}); return }
    const c = it.children || []; for (let i = 0; i < c.length; i++) go(c[i], d + 1) };
  go(root.parent || root, 0); out.sort((a, b) => a.i - b.i); return JSON.stringify(out) })()"""


# What one row without a preview pays when it is made or reused: the look at the decks, timed in Engine's own QML.
COST = r"""(() => { let item = null; const go = (it, d) => { if (item || !it || d > 60) return; if (it.objectName === "overview_tracklist") { item = it; return }
    const c = it.children || []; for (let i = 0; i < c.length; i++) go(c[i], d + 1) };
  go(root.parent || root, 0); const n = 20000, paths = [0, 1, 2, 3].map(i => "/media/none/" + i);
  let t = Date.now(); for (let i = 0; i < n; i++) paths[i & 3]; const empty = Date.now() - t;
  t = Date.now(); for (let i = 0; i < n; i++) item.deckTrackDataOf(paths[i & 3]); return JSON.stringify((Date.now() - t - empty) * 1000 / n) })()"""


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("what", choices=("build", "run"))
    ap.add_argument("--again", type=int, default=3, help="more loads of both decks with the list open")
    ap.add_argument("--cost", action="store_true", help="time what a row without a preview pays for its look at the decks")
    a = ap.parse_args()
    b = Browse(argparse.Namespace(style="denon", engine_env="", settle=0.5))
    b.build = twin.prepare_build_source(local=True)
    titles = ("First Song", "Second Song", "Third Song", "Fourth Song")
    unused = twin.WORK / f"{VOL}.unused.img"  # the stick as it comes from the computer; every run reads a copy
    if a.what == "build":
        twin.ensure_base_artifacts(*b.build, build_suite=True, build_packs=True, build_hook=True)
        specs = [rb_stick.Spec(f"song{i}", "mp3", bpm=118 + 4 * i, seconds=90, title=t) for i, t in enumerate(titles, 1)]
        b.make_stick(VOL, specs, library="one", mb=128).replace(unused)
        return 0
    twin.ensure_base_artifacts(*b.build, build_suite=False, build_packs=False, build_hook=False)
    out = twin.WORK / "out"
    shutil.rmtree(twin.WORK / SIDE, ignore_errors=True)  # a unit that has never seen the stick
    subprocess.run(["cp", "--sparse=always", str(unused), str(twin.WORK / f"{VOL}.img")], check=True)

    def js(code: str) -> str:
        return twin.ev(SIDE, code, timeout=60)

    def rows() -> list[dict]:
        return twin.evj(SIDE, ROWS, timeout=60)

    def show_list() -> None:
        # Engine shuts the list a moment after a load, on a busy host after it was opened again: open it until it is there, painted.
        # The last song is never on a deck when this is called, so its row says nothing about the repair.
        def on_screen() -> bool:
            js("root.rtTr('/GUI/ShowBrowseView').state = true; PlanckGUI.views.browseViewController.showTrackOverview = true; 'list'")
            time.sleep(2)
            return any(r["i"] == len(titles) - 1 and r["drawn"] for r in rows())
        wait_for(on_screen, timeout=90, interval=1.0, label="the list on screen")
        time.sleep(1)

    def load(deck: int, at: int) -> None:
        js("root.rtTr('/GUI/ShowBrowseView').state = true; 'open'")  # Engine shuts the list after a load
        time.sleep(1.5)
        js(f'root.rtTr("/Client/Librarian/{who}/CurrentIndex").unnormalized = {at}; "row"')
        wait_for(lambda: twin.evj(SIDE, f'JSON.stringify(root.rtTr("/Client/Librarian/{who}/CurrentIndex").unnormalized)') == at, timeout=30, interval=0.3, label="the row")
        time.sleep(1.0)
        js(f'root.rtPress("/Client/Librarian/LoadToDeck{deck}"); "load"')
        wait_for(lambda: (d := deck_info(SIDE, deck))["loaded"] and d["analyzed"] and d["fn"].startswith(f"song{at + 1}") and d,
                 timeout=120, interval=0.3, label=f"song{at + 1} on deck {deck}")
        time.sleep(1.0)

    def waveform_of(row: int, seen: list[dict]) -> bool:
        return any(r["i"] == row and r["drawn"] for r in seen)

    def check(name: str, ok: bool, seen: list[dict]) -> None:
        print(f"{'ok  ' if ok else 'FAIL'} {name}: without a waveform {[r['i'] for r in seen if not r['drawn']]}, without a preview of its own "
              f"{[r['i'] for r in seen if not r['own']]}", flush=True)
        if not ok:
            bad.append(name)

    bad: list[str] = []
    provoked = False
    twin.setup_network()
    try:
        twin.write_instance_configs(SIDE, "display", *b.build)
        conf = twin.WORK / SIDE / "data/enginex/ui/settings.conf"
        conf.write_text(re.sub(r"four_deck_\w+=\w+\n", "", conf.read_text()))
        twin.start_namespace_holder(SIDE, b.build[0])
        b.mount(VOL, twin.WORK / f"{VOL}.img")
        b.bridge(VOL)
        b.start([VOL])
        b.select(VOL, 1)
        who = b.list_rows()["who"]
        js("if (PlanckGUI.views.sourceScreenView && PlanckGUI.views.sourceScreenView.visible) PlanckGUI.views.sourceScreenView.close(); 'shut'")
        show_list()
        load(1, 0)
        load(2, 1)
        js("root.rtTr('/Engine/Deck1/Track/SetSongPosition').value = 0.0; 'start'")
        js("root.rtTr('/Engine/Deck1/Play').state = true; 'play'")
        show_list()
        seen = rows()
        before = {r["i"]: r["own"] for r in seen}
        check("the list after the loads", all(waveform_of(i, seen) for i in range(len(titles))), seen)
        # The list is read again when the playing song is marked as played: the rows that are on no deck get new previews.
        seen = wait_for(lambda: (s := rows()) and any(r["i"] == 3 and r["own"] and r["own"] != before.get(3) for r in s) and s,
                        timeout=150, interval=1.0, label="the list read again")
        time.sleep(3)
        show_list()
        seen = rows()
        provoked = any(r["i"] == 1 and not r["own"] for r in seen)
        check("the list read again", all(waveform_of(i, seen) for i in range(len(titles))), seen)
        for r in seen:
            print("   ", json.dumps(r), flush=True)
        with contextlib.suppress(Exception):  # a second-generation model draws offscreen: no picture there
            b.shot_list(f"list-read-again-{twin.BOARD}")
        load(2, 2)  # the second song leaves its deck: its row is as Engine left it
        show_list()
        seen = rows()
        print(f"     after the second song left deck 2: its row {'shows' if waveform_of(1, seen) else 'does not show'} a waveform", flush=True)
        load(2, 1)
        show_list()
        seen = rows()
        check("the second song loaded again", waveform_of(1, seen), seen)
        js("root.rtTr('/Engine/Deck1/Play').state = false; 'stop'")  # Engine takes no load onto a playing deck
        time.sleep(1.0)
        for n in range(a.again):
            load(1, 2 + n % 2)
            load(2, n % 2)
            load(1, 0)
            load(2, 1)
        show_list()
        seen = rows()
        check(f"after {4 * a.again} more loads", waveform_of(0, seen) and waveform_of(1, seen), seen)
        if a.cost:
            print(f"     a row without a preview looks at the decks in {twin.evj(SIDE, COST, timeout=90):.1f} us (this host)", flush=True)
    finally:
        out.mkdir(exist_ok=True)
        if (twin.WORK / SIDE / "logs/engine.log").is_file():
            shutil.copy2(twin.WORK / SIDE / "logs/engine.log", out / f"engine-{twin.BOARD}.log")
        twin.cmd_down(argparse.Namespace(clean=False, purge=False))
    if bad:
        print(f"BAD {bad}" + ("" if provoked else " (the second row had a preview of its own)"), flush=True)
        return 1
    print("OK" if provoked else "NOT PROVOKED: the second row had a preview of its own", flush=True)
    return 0 if provoked else 2


if __name__ == "__main__":
    sys.exit(main())
