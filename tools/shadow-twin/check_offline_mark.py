#!/usr/bin/env python3
"""A lane never goes on saying OFFLINE while the other player is there.

Two linked SC5000 (4 Decks). A has a song on deck 1, at rest and then playing. The DJ of B is in the library; B's screen stands still for a while, as it does while
a song is loaded and drawn there, and he is back at the decks before the next answer of the other player is read. A lane that finds no answer for 3 s says OFFLINE. The
next answer says that nothing has changed: with A's deck at rest nobody looked again, and the lane said OFFLINE until the DJ left the view and came back
(the maintainer, 2026-12-27; 2 of 2 on the code before, after 3.5 s and after 5 s).

It runs in All CDJ Mode, where EngineX draws every lane of the other player; in the other modes it draws them while a song is on its way.

  SHADOW_TWIN_WORK=/var/tmp/<fresh> python3 tools/shadow-twin/twin.py build --local
  SHADOW_TWIN_WORK=<same> enginex-run sandbox -- python3 -I tools/shadow-twin/check_offline_mark.py
"""
import argparse
import os
import sys
import time
from pathlib import Path

os.environ.setdefault("SHADOW_TWIN_NO_DRAW", "1")
sys.path.insert(0, str(Path(__file__).resolve().parent))
import twin  # noqa: E402
import check_instant_double as cid  # noqa: E402

LANES = r"""(function () {
 let top = root; while (top.parent) top = top.parent
 const out = [], todo = [top]
 for (let n = 0; todo.length && n < 90000; n++) {
  const x = todo.pop(); if (!x) continue
  if (x.scrollJumps !== undefined && x.stale !== undefined && x.sample !== undefined && x.live) {
   const words = [], inner = [x]
   for (let m = 0; inner.length && m < 4000; m++) { const y = inner.pop(); if (!y || y.visible === false) continue; if (typeof y.text === 'string' && y.text) words.push(y.text); for (const c of y.children || []) inner.push(c) }
   out.push({kind: x.wave ? 'waveform' : x.overview ? 'overview' : 'header', stale: x.stale, says: words.some(w => w.indexOf('OFFLINE') >= 0)})
  }
  for (const c of x.children || []) todo.push(c)
 }
 return JSON.stringify({lanes: out, answered: Date.now() - root.scShadowLive.seen})
})()"""


def show(side, library):
    twin.ev(side, f"root.rtTr('/GUI/ShowBrowseView').state = {str(library).lower()}; 'shown'", name="view")


def main() -> int:
    argparse.ArgumentParser(description=__doc__.splitlines()[0]).parse_args()
    twin.cmd_up(argparse.Namespace(ref=None, fetch=False, local=True, mode="cdj", delay_ms=0.3, jitter_ms=0.1, build_hook=False, minimal=False, prebuilt=True))
    bad = 0
    try:
        cid.load("A", 1, "/data/music/track-a.wav")
        show("B", False)
        cid.wait("B draws the lanes of A's deck", lambda: len(twin.evj("B", LANES, name="lanes")["lanes"]) >= 2)
        for play in (False, True):
            twin.ev("A", f"root.rtTr('/Engine/Deck1/Track/SetSongPosition').value = 0.05; root.rtTr('/Engine/Deck1/Play').state = {str(play).lower()}; 'play'", name="play")
            time.sleep(1)
            assert cid.deck("A", 1)["play"] is play, "A's deck does not do what this check says"
            for held in (0, 3.5, 5):
                show("B", True)
                time.sleep(1.5)
                twin.ev("B", f"Qt.callLater(function () {{ const end = Date.now() + {int(held * 1000)}; while (Date.now() < end) {{}} root.rtTr('/GUI/ShowBrowseView').state = false }}); 'held'",
                        name="held", timeout=20)
                time.sleep(held + 1.5)  # the lanes look five times a second, an answer comes at least once a second
                got = twin.evj("B", LANES, name="lanes")
                ok = len(got["lanes"]) >= 2 and got["answered"] < 2500 and not any(x["stale"] or x["says"] for x in got["lanes"])
                bad += not ok
                print(f"{'PASS' if ok else 'FAIL'}: A {'plays' if play else 'is at rest'}, B's screen stood still for {held} s: "
                      f"answer {got['answered']} ms ago, {[x['kind'] + (' OFFLINE' if x['stale'] or x['says'] else '') for x in got['lanes']]}", flush=True)
    finally:
        twin.cmd_down(argparse.Namespace(clean=False))
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
