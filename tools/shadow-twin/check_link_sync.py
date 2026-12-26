#!/usr/bin/env python3
"""Beat Sync and MASTER between two linked SC5000, as both screens show them.

Unit A plays track-a (128 BPM) on deck 1, unit B track-b (132 BPM) on deck 2. For each Sync Mode SYNC is pressed on B
while A leads; the beat phases of the two real decks come from Engine's own waveform lines, those of the copies from the
hook's feed (check_follow.py). Reported: how long until the beats match (10 ms, for good) in the air, on A's screen (its
deck beside its copy of B's) and on B's. Then MASTER is taken by hand in both directions, and given up by a stop: how
long until both units agree, and that a silent copy never holds it (row 1 of the checklist).

  SHADOW_TWIN_WORK=/var/tmp/<fresh> python3 tools/shadow-twin/check_link_sync.py [--up]
Run it under the host's exclusive lock (enginex-run exclusive -- ...): it measures time.
"""
import argparse
import json
import os
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_follow as cf  # noqa: E402  (sets the twin's screen size)
import twin  # noqa: E402

DECK = {"A": 1, "B": 2}
OTHER = {"A": "B", "B": "A"}


def t(n, p):
    return f"root.rtTr('/Engine/Deck{n}{p}')"


WATCH = """(function(){var s=root.scShadowLive;if(s.wt)s.wt.destroy();
s.wt=Qt.createQmlObject('import QtQml;Timer{interval:16;repeat:true;running:true;property var log:[];property string last:"";property var f;onTriggered:if(f)f()}',root);
var k=s.wt;k.f=function(){var v='';for(var n=1;n<=4;n++)v+=(root.rtTr('/Engine/Deck'+n+'/DeckIsMaster').state?n:'-');
v+=' '+root.rtTr('/Engine/Deck%d/SyncMode').string;if(v!==k.last){k.last=v;k.log.push([Date.now(),v])}};return 'on'})()"""
READ = "(function(){var k=root.scShadowLive.wt;return JSON.stringify(k.log)})()"


def press(side, n, p):
    """Presses a button on a side; the wall-clock ms at which Engine got it."""
    js = (f"(function(){{var b={t(n, p)};b.state=false;b.state=true;var at=Date.now();"
          f"var k=Qt.createQmlObject('import QtQml;Timer{{interval:120;running:true;property var cb;onTriggered:{{cb();destroy()}}}}',root);"
          f"k.cb=function(){{b.state=false}};return JSON.stringify({{at:at}})}})()")
    return twin.evj(side, js, name="press")["at"]


def load():
    for s, f in (("A", "track-a.wav"), ("B", "track-b.wav")):
        twin.ev(s, f"root.rtTr('/Client/Librarian/AddToDatabaseAndLoadToDeck{DECK[s]}').url='file:///data/music/{f}';'load'", name="load")
    end = time.time() + 60
    while time.time() < end:
        ok = True
        for s in twin.SIDES:
            n, o = DECK[s], DECK[OTHER[s]]
            v = twin.evj(s, f"JSON.stringify({{a:!!{t(n, '/Track/SongAnalyzed')}.state,b:{t(n, '/OriginalBPM')}.unnormalized,r:!!(root.scShadowAt[{o}]&&root.scShadowAt[{o}].ready)}})", name="l")
            ok = ok and v["a"] and v["b"] > 125 and v["r"]
        if ok:
            return
        time.sleep(0.5)
    raise SystemExit("the tracks or their copies did not load")


def grid(side):
    """Samples a beat, and the position of a beat line, of a side's own deck (paused)."""
    n = DECK[side]
    twin.ev(side, f"{t(n, '/Play')}.state=false;{t(n, '/Track/SetSongPosition')}.value=0.3;'s'", name="g")
    time.sleep(1.0)
    v = twin.evj(side, f"JSON.stringify({{p:{t(n, '/Track/TrackPosition')}.unnormalized,b:{t(n, '/BeatNumber')}.unnormalized,o:{t(n, '/OriginalBPM')}.unnormalized,sr:{t(n, '/Track/SampleRate')}.value}})", name="g2")
    spb = v["sr"] * 60 / v["o"]
    return spb, v["p"] - v["b"] * spb, v["sr"], v["o"]


def wrap(x, n):
    x = (x + n / 2) % n - n / 2
    return x


def matched(rows, t0, beats, tol_ms, hold_ms=400):
    """s after t0 from which the phase error (ms) stays within tol."""
    bad = t0
    for at, e in rows:
        if at >= t0 and abs(e) > tol_ms:
            bad = at
    last = rows[-1][0] if rows else t0
    return round((bad - t0) / 1e9, 2) if last - bad >= hold_ms * 1e6 else None


def phases(sa, sb, ga, gb, beats):
    """Phase error in ms over time: the decks themselves, A's screen, B's screen."""
    la, lb = cf.Line(sa.rows), cf.Line(sb.rows)
    out = {"air": [], "A": [], "B": []}
    copy_a = sorted({(c[1], c[0]) for _, _, c in sa.rows if c is not None})  # B's copy of A's deck, as drawn
    copy_b = sorted({(c[1], c[0]) for _, _, c in sb.rows if c is not None})  # A's copy of B's deck
    beat_ms = ga[0] / ga[2] * 1000

    def err(pa, pb):
        return wrap((pb - gb[1]) / gb[0] - (pa - ga[1]) / ga[0], beats) * beat_ms
    for at, c in copy_a:
        pa, pb = la(at), lb(at)
        if pb is not None:
            out["B"].append((at, err(c, pb)))
            if pa is not None:
                out["air"].append((at, err(pa, pb)))
    for at, c in copy_b:
        pa = la(at)
        if pa is not None:
            out["A"].append((at, err(pa, c)))
    return out


def sync_case(mode, ga, gb, items):
    for s in twin.SIDES:
        twin.ev(s, f"(function(){{var p=root.rtTr('/Client/Preferences/Profile/Application/SyncMode');p.string={json.dumps(mode)};return p.string}})()", name="mode")
        n = DECK[s]
        twin.ev(s, f"{t(n, '/Speed')}.value=0.5;{t(n, '/Track/SetSongPosition')}.value={0.1 if s == 'A' else 0.137};{t(n, '/Play')}.state=true;'p'", name="start")
    press("A", 1, "/RequestMaster")
    time.sleep(1.5)
    sa, sb = (cf.Sampler(items["A"], cf.Feed("B"), 1), cf.Sampler(items["B"], cf.Feed("A"), 2))
    sa.start(), sb.start()
    time.sleep(0.5)
    off = time.clock_gettime_ns(cf.RAW) - time.time_ns()
    at = press("B", 2, "/Sync") * 1_000_000 + off
    time.sleep(5.0)
    sa.stop = sb.stop = True
    sa.join(), sb.join()
    beats = 4 if "bar" in mode.lower() else 1
    ph = phases(sa, sb, ga, gb, beats)
    rate = {"A": 128.0, "B": round(gb[3] * slope(sb.rows) / gb[2], 3)}
    press("B", 2, "/UnSync")
    before = [e for x, e in ph["air"] if x < at][-20:]
    return {"mode": mode, "bpm_b": rate["B"], "before_ms": [round(min(before)), round(max(before))] if before else None, **{f"{k}_s": matched(v, at, beats, 10) for k, v in ph.items()},
            "end_ms": {k: round(sum(e for _, e in v[-50:]) / max(1, len(v[-50:])), 1) for k, v in ph.items()}}


def slope(rows):
    ln = cf.Line(rows[-250:])
    return (ln.pos[-1] - ln.pos[0]) / (ln.at[-1] - ln.at[0]) * 1e9 if len(ln.at) > 3 else 0.0


def master_case(name, act):
    for s in twin.SIDES:
        twin.ev(s, WATCH.replace("%d", str(DECK[s])), name="w")
    time.sleep(0.4)
    at = act()
    time.sleep(2.5)
    log = {s: [(ms - at, v) for ms, v in twin.evj(s, READ, name="r")] for s in twin.SIDES}
    last = {s: log[s][-1][1].split()[0] for s in twin.SIDES}
    copies = [(s, ms, v) for s in twin.SIDES for ms, v in log[s] if ms > 0 and any(c != "-" and int(c) % 2 != DECK[s] % 2 for c in v.split()[0])]
    print("MASTER", json.dumps({"case": name, "ends": last, "copy_led": copies, "log": log}), flush=True)
    return last, copies


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--up", action="store_true")
    ap.add_argument("--no-sync", action="store_true")
    a = ap.parse_args()
    if not os.environ.get("SHADOW_TWIN_WORK"):
        raise SystemExit("set SHADOW_TWIN_WORK")
    if a.up:
        twin.cmd_up(argparse.Namespace(ref=None, fetch=False, local=True, mode="engine", delay_ms=2.0, jitter_ms=1.1, build_hook=True, minimal=False))
    load()
    ga, gb = grid("A"), grid("B")
    items = {s: cf.Item(s, DECK[s]) for s in twin.SIDES}
    modes = twin.evj("A", "JSON.stringify(Array.from(root.rtTr('/Client/Preferences/Profile/Application/SyncMode').entries||[]).map(String))", name="modes")
    print("GRID", json.dumps({"A": ga, "B": gb, "modes": modes}), flush=True)
    bad = 0
    if not a.no_sync:
        for m in modes:
            print("SYNC", json.dumps(sync_case(m, ga, gb, items)), flush=True)
    for s in twin.SIDES:
        twin.ev(s, f"{t(DECK[s], '/Track/SetSongPosition')}.value=0.1;{t(DECK[s], '/Play')}.state=true;'p'", name="again")
    press("A", 1, "/RequestMaster")
    time.sleep(1.5)
    for name, act, want in (
            ("B takes MASTER", lambda: press("B", 2, "/RequestMaster"), {"A": "----", "B": "-2--"}),
            ("A takes it back", lambda: press("A", 1, "/RequestMaster"), {"A": "1---", "B": "----"}),
            ("A stops, B plays on", lambda: twin.evj("A", f"{t(1, '/Play')}.state=false;JSON.stringify({{at:Date.now()}})", name="stop")["at"], None)):
        last, copies = master_case(name, act)
        bad += (want is not None and last != want) + bool(copies)
    print("RESULT", "FAIL" if bad else "PASS", flush=True)
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
