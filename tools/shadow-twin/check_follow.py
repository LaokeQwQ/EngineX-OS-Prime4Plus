#!/usr/bin/env python3
"""How fast and how exactly a shadow lane follows the deck on the other unit (SC5000 pair, 4 Decks).

Unit A plays a track on deck 1; unit B shows its copy in slot 1. A sampler on the host reads, 250 times a second,
what each screen draws, without touching either Engine: A's waveform line from Engine's own position item (the record
its audio thread writes for every block: position, rate, time) and B's from the feed the hook draws the copy from
(/run/enginex/shadow-position). Both units run on one CLOCK_MONOTONIC_RAW, so the two lines are compared at the same
instant. Every action is done on A. lock10 and lockframe: how long after A's own line moved B's was within 10 ms and
within one frame (16.7 ms) of it for good; draws_off_screen and longest_ms: how often and how long B showed a place A's
screen did not show at that moment (over 50 ms fails, as does a steady error of more than 5 ms).

  SHADOW_TWIN_WORK=/var/tmp/<fresh> python3 tools/shadow-twin/check_follow.py [--only play,seek,...] [--steady 20]
Run it under the host's exclusive lock (enginex-run exclusive -- ...): it measures time. The twin paints nothing here
(SHADOW_TWIN_NO_DRAW, alsa_null_fixture.c): its software renderer needs 100 ms and more for a frame, and Engine then
updates its waveforms and runs its timers far slower than a deck.
"""
import argparse
import bisect
import ctypes
import json
import mmap
import os
import struct
import sys
import threading
import time
from pathlib import Path

os.environ.setdefault("SHADOW_TWIN_NO_DRAW", "1")
sys.path.insert(0, str(Path(__file__).resolve().parent))
import twin  # noqa: E402
import check_link_drop as cld  # noqa: E402

RAW = time.CLOCK_MONOTONIC_RAW
ITEM = struct.Struct("<2f 8x 9d 3B")  # from +0x28; see Item


class Item:
    """Engine 5.4.0 (first generation): WaveFormPositionItem. +0x28 the drawn position (float), +0x38 the audio block it
    was drawn from: position at its start and end, its length (s), the slip line's two, +0x60 and +0x68 the loop's ends,
    +0x70..0x72 flags, +0x78 the block's start (CLOCK_MONOTONIC_RAW, s)."""
    HEAD, SIZE = 0x28, 0x58

    def __init__(self, side, deck):
        self.side, self.deck = side, deck
        self.pid = cld.engine_pid(side)
        s = twin.ev(side, f"String(PlanckGUI.waveformPositionItem({deck}))", name="item")
        self.at = int(s.split("(")[1].split(")")[0].split(",")[0], 16)
        self.mem = open(f"/proc/{self.pid}/mem", "rb", 0)

    def read(self):
        b = os.pread(self.mem.fileno(), self.SIZE, self.at + self.HEAD)
        drawn = struct.unpack_from("<f", b, 0)[0]
        p0, p1, dur, s0, s1, li, lo = struct.unpack_from("<7d", b, 0x10)
        f = b[0x48:0x4b]
        start = struct.unpack_from("<d", b, 0x50)[0]
        return drawn, p0, p1, dur, start, li, lo, tuple(f), s1


class Feed:
    """What the hook drew a slot's lane at last: time and place, which it notes behind the four records. A hook of before
    that notes nothing: stream-sync's record then, carried on as that hook does at each call."""
    def __init__(self, side):
        self.path = twin.WORK / side / "run/enginex/shadow-position"
        self.m = None

    def read(self, deck):
        if self.m is None:
            if not self.path.is_file() or self.path.stat().st_size < 256:
                return None
            with open(self.path, "rb") as f:
                self.m = mmap.mmap(f.fileno(), self.path.stat().st_size, prot=mmap.PROT_READ)
        if len(self.m) >= 256 + 4 * 24:
            ns, at = struct.unpack_from("<Qd", self.m, 256 + (deck - 1) * 24)
            return (at, ns) if ns else None
        for _ in range(4):
            b = self.m[(deck - 1) * 64:deck * 64]
            seq, active, dk = struct.unpack_from("<3I", b, 0)
            if seq == 0 or not active:
                return None
            if seq & 1 or b != self.m[(deck - 1) * 64:deck * 64]:
                continue
            pos, rate, ns, li, lo = struct.unpack_from("<2dQ2d", b, 24)
            now = time.clock_gettime_ns(RAW)
            at = pos + rate * max(0, now - ns) / 1e9
            if lo > li and at > lo:
                at -= (lo - li) * int((at - li) / (lo - li))
            return at, now
        return None


class Sampler(threading.Thread):
    def __init__(self, item, feed, slot, copy=None, sr=44100.0):
        super().__init__(daemon=True)
        self.item, self.feed, self.slot, self.copy, self.sr = item, feed, slot, copy, sr
        self.rows, self.stop = [], False

    def run(self):
        while not self.stop:
            t = time.clock_gettime_ns(RAW)
            try:
                r = self.item.read()
                c = self.feed.read(self.slot) if self.copy is None else (self.copy.read()[0], t)
            except OSError:
                break
            self.rows.append((t, r, c))
            time.sleep(0.004)


class Line:
    """A's own line through the blocks it drew: exact at each block's start, straight between two blocks of one movement."""
    def __init__(self, rows, hand=False):
        self.at, self.pos, self.rest, self.hand = [], [], [], hand  # hand: a scratch, every block at a speed of its own
        for _, r, _ in rows:
            if r[3] > 0 and (not self.at or r[4] * 1e9 > self.at[-1]):
                self.at.append(r[4] * 1e9)
                self.pos.append(r[1])
                self.rest.append(r[1] == r[2])

    def __call__(self, t):
        """The position at t, or None where A drew nothing to tell it."""
        i = bisect.bisect_right(self.at, t) - 1
        if i < 0 or i + 1 >= len(self.at):
            return self.pos[i] if i >= 0 and self.rest[i] else None
        if self.rest[i]:
            return self.pos[i]
        rate = self.rate(i)
        near = [r for r in (self.rate(i - 1), self.rate(i + 1)) if r is not None]
        if rate is None or not self.hand and not any(abs(r - rate) <= 0.05 * abs(rate) for r in near):
            return None  # it turned or jumped somewhere in between
        return self.pos[i] + rate * (t - self.at[i])

    def rate(self, i):
        """Samples a ns from block i to the next one drawn; None at the ends and over a gap."""
        if i < 0 or i + 1 >= len(self.at) or self.at[i + 1] - self.at[i] > 6e8:
            return None
        return (self.pos[i + 1] - self.pos[i]) / (self.at[i + 1] - self.at[i])


def analyse(rows, t0, sr, until=None, hand=False):
    """Errors (ms) of the copy against A's line from the first change at or after t0, each at the moment it was drawn."""
    line, out, last = Line(rows, hand), [], None
    for _, r, c in rows:
        if c is None or c == last or c[1] < t0 or (until and c[1] > until):
            continue
        last = c
        p = line(c[1])
        if p is not None:
            out.append((c[1], (c[0] - p) / sr * 1000))
    return out


def by_screen(rows, t0, sr):
    """The 95th percentile (ms) of what a follower without any delay would be off under a hand: it knows no more than
    the last block A's screen has drawn, and the hand has moved on since. No lane can be nearer than that."""
    line, first, out, last, k = Line(rows, True), {}, [], None, 0
    for t, r, _ in rows:
        first.setdefault(r[4] * 1e9, t)
    seen = [first[a] for a in line.at]
    for _, r, c in rows:
        if c is None or c == last or c[1] < t0:
            continue
        last = c
        while k + 1 < len(seen) and seen[k + 1] <= c[1]:
            k += 1
        p = line(c[1])
        if k and p is not None:
            v = (line.pos[k] - line.pos[k - 1]) / (line.at[k] - line.at[k - 1])
            out.append(abs(line.pos[k] + v * (c[1] - line.at[k]) - p) / sr * 1000)
    return round(sorted(out)[int(len(out) * .95)], 1) if out else None


def late(rows, t0, sr, tol=10):
    """Against A's screen instead of A's sound: how often B drew a place that A's screen, at that moment, did not show
    (tol ms), and the longest such stretch in ms. A loop's turn is on A's screen a frame after it is heard."""
    line, seen, k, last, out, begin, worst = Line(rows), [], 0, None, 0, None, 0.0
    first = {}
    for t, r, _ in rows:
        first.setdefault(r[4] * 1e9, t)
    seen = [first[a] for a in line.at]
    for _, r, c in rows:
        if c is None or c == last or c[1] < t0:
            continue
        last = c
        while k + 1 < len(seen) and seen[k + 1] <= c[1]:
            k += 1
        speed = 0.0 if line.rest[k] else next((x for x in (line.rate(k), line.rate(k - 1), line.rate(k + 1)) if x and 0 < abs(x) * 1e9 < 120000), None)
        if speed is None:
            continue
        off = abs(c[0] - line.pos[k] - speed * (c[1] - line.at[k])) / sr * 1000 > tol
        out += off
        begin = (begin if begin is not None else c[1]) if off else None
        if off:
            worst = max(worst, (c[1] - begin) / 1e6)
    return {"draws_off_screen": out, "longest_ms": round(worst, 1)}


def onset(rows, t_cmd, sr):
    """When A's screen first drew the action: the first block off the line it was on (a jump, a start, a stop, a new speed)."""
    blocks = []
    for t, r, _ in rows:
        if r[3] > 0 and (not blocks or r[4] != blocks[-1][1]):
            blocks.append((t, r[4], r[1]))
    before = [b for b in blocks if b[0] < t_cmd][-8:]
    if not before:
        return None
    (_, t1, p1), (_, t0, p0) = before[-1], before[0]
    rate = (p1 - p0) / (t1 - t0) if t1 > t0 else 0.0
    for t, at, pos in blocks:
        if t >= t_cmd and abs(pos - p1 - rate * (at - t1)) / sr * 1000 > 4:
            return t
    return None


def locked(errs, t0, tol, hold_ms=150):
    """ms after t0 from which |error| stays within tol (needs hold_ms of samples to prove it), or None."""
    last_bad = t0
    for t, e in errs:
        if abs(e) > tol:
            last_bad = t
    if errs and errs[-1][0] - last_bad >= hold_ms * 1e6:
        return round((last_bad - t0) / 1e6, 1)
    return None


def tr(p):
    return f"root.rtTr('/Engine/Deck1{p}')"


def press(p, ms=60):
    return (f"(function(){{var t={tr(p)};if(!t)return 'no {p}';t.state=false;t.state=true;"
            f"var k=Qt.createQmlObject('import QtQml;Timer{{interval:{ms};running:true;property var cb;onTriggered:{{cb();destroy()}}}}',root);"
            f"k.cb=function(){{t.state=false}};return 'pressed'}})()")


def hold(p, ms):
    return press(p, ms)


PLAY, STOP = f"{tr('/Play')}.state=true;'ok'", f"{tr('/Play')}.state=false;'ok'"
SEEK = lambda v: f"{tr('/Track/SetSongPosition')}.value={v};'ok'"  # noqa: E731
SPEED = lambda pct, rng: (f"(function(){{var r={tr('/SpeedRange')};var i=r.entries.findIndex(v=>parseFloat(v)>={rng});r.index=i;"  # noqa: E731
                          f"{tr('/Speed')}.value=0.5+{pct}/(2*parseFloat(r.string));return r.string}})()")

# The pads' Roll mode, whatever this Engine calls it.
ROLL = (f"(function(){{var v={tr('/Pads/View')};var i=v.entries.findIndex(x=>/^(loop ?)?roll/i.test(x));if(i<0)return v.entries.join('|');"
        "v.index=i;return v.string})()")

# A hand on the platter for two seconds: to and fro at up to 2.8 times the speed (20 wheel ticks are 1 ms of track).
SCRATCH = f"""(function(){{var t={tr('/ExternalScratchWheelTouch')},e={tr('/ExternalScratchWheelScratchEnable')},m={tr('/ExternalScratchWheelMove')},n=0;
e.state=true;t.state=true;var k=Qt.createQmlObject('import QtQml;Timer{{interval:16;repeat:true;running:true;property var cb;onTriggered:cb()}}',root);
k.cb=function(){{n++;var v=Math.round(Math.sin(n/8)*900);if(n>120){{k.stop();t.state=false;e.state=false;k.destroy();return}}
if(v>0)m.incValue(v,0,0,false,true,0);else if(v<0)m.decValue(-v,0,0,false,true,0)}};return 'scratch'}})()"""

# name: (what to do first, the action, seconds watched after it)
ACTIONS = {
    "play": ([STOP, SEEK(0.2)], PLAY, 2.5),
    "pause": ([PLAY], STOP, 1.5),
    "seek": ([PLAY], SEEK(0.5), 2.5),
    "seek-back": ([PLAY], SEEK(0.15), 2.5),
    "seek-paused": ([STOP], SEEK(0.4), 1.5),
    "hotcue": ([SEEK(0.3), PLAY], press("/Track/QuickCue1"), 2.5),
    "beatjump": ([PLAY], press("/Track/BeatJump/JumpForward"), 2.5),
    "loop-in-out": ([PLAY], None, 0),
    "autoloop": ([SEEK(0.2), PLAY], press("/Track/AutoLoopEnable"), 4.0),
    "loop-exit": ([], press("/Track/AutoLoopEnable"), 2.0),
    "roll": ([SEEK(0.3), ROLL, PLAY], hold("/Pads/Pad4/Action", 1500), 3.5),
    "reverse": ([SEEK(0.5), PLAY], hold("/Track/Direction", 1200), 2.5),
    "censor": ([SEEK(0.5), PLAY], hold("/Track/Bleep", 1200), 2.5),
    "nudge": ([PLAY], hold("/Track/NudgeForward", 500), 2.0),
    "pitch": ([SPEED(0, 8), PLAY], SPEED(4, 8), 2.5),
    "scratch": ([SEEK(0.4), PLAY], SCRATCH, 3.5),
}


def say(*a):
    print(*a, flush=True)


def load(track="track-a.wav"):
    twin.ev("A", f"root.rtTr('/Client/Librarian/AddToDatabaseAndLoadToDeck1').url='file:///data/music/{track}';'load'", name="load")
    end = time.time() + 40
    while time.time() < end:
        a = twin.evj("A", "JSON.stringify({l:!!" + tr("/Track/SongLoaded") + ".state,an:!!" + tr("/Track/SongAnalyzed") + ".state,sr:" + tr("/Track/SampleRate") + ".value})", name="la")
        b = twin.evj("B", "JSON.stringify({l:!!" + tr("/Track/SongLoaded") + ".state,r:!!(root.scShadowAt[1]&&root.scShadowAt[1].ready),f:root.scPausedShadowFollow,m:root.scShadowEngineMask})", name="lb")
        if a["l"] and a["an"] and b["l"] and b["r"]:
            return a["sr"] or 44100.0, b
        time.sleep(0.5)
    raise SystemExit(f"load: A {a} B {b}")


def ticks(side, seconds=2.0):
    """The GUI thread's timer resolution on a side: the median and the worst gap of a 16 ms Timer, ms."""
    twin.ev(side, "(function(){root.scShadowLive.tk=Qt.createQmlObject('import QtQml;Timer{interval:16;repeat:true;running:true;property var g:[];property real l:0;"
            "onTriggered:{var n=Date.now();if(l)g.push(n-l);l=n}}',root);return 'on'})()", name="tk")
    time.sleep(seconds)
    return twin.evj(side, "(function(){var k=root.scShadowLive.tk,g=k.g.slice().sort(function(a,b){return a-b});k.destroy();"
                    "return JSON.stringify({n:g.length,p50:g[g.length>>1],p95:g[Math.floor(g.length*0.95)],max:g[g.length-1]})})()", name="tk2")


def run_action(name, item, feed, sr, copy):
    prep, act, watch = ACTIONS[name]
    if act is None:
        return None
    for js in prep:
        did = twin.ev("A", js, name="prep")
        if js == ROLL:
            say("PADS", did)
        time.sleep(0.25)
    time.sleep(1.2)
    s = Sampler(item, feed, 1, copy, sr)
    s.start()
    time.sleep(0.4)
    t_cmd = time.clock_gettime_ns(RAW)
    r = twin.ev("A", act, name="act")
    time.sleep(watch)
    s.stop = True
    s.join()
    return judge(name, s.rows, t_cmd, sr, r), s.rows, t_cmd


def judge(name, rows, t_cmd, sr, r="replayed"):
    t0 = onset(rows, t_cmd, sr)
    if t0 is None and name == "loop-exit":
        t0 = t_cmd  # A plays on in a straight line out of the loop; B has to do the same from here on
    res = {"action": name, "eval": r}
    if t0 is None:
        res["note"] = "A's line did not move"
        return res
    errs = analyse(rows, t0, sr, hand=name == "scratch")
    res.update(late(rows, t0, sr))
    res.update(n=len(errs), lock10=locked(errs, t0, 10), lockframe=locked(errs, t0, 16.7), max=round(max((abs(e) for _, e in errs), default=-1), 1),
               p95=round(sorted(abs(e) for _, e in errs)[int(len(errs) * .95)], 1) if errs else None,
               end=round(sum(e for _, e in errs[-25:]) / max(1, len(errs[-25:])), 2))
    if name == "scratch":
        res["by_screen"] = by_screen(rows, t0, sr)
    return res


LANE = """(function(){var s=root.scShadowLive;if(s.wt)s.wt.destroy();
s.wt=Qt.createQmlObject('import QtQml;Timer{interval:16;repeat:true;running:true;property var log:[];property string last:"";property var f;onTriggered:if(f)f()}',root);
var k=s.wt;k.f=function(){var a=root.scShadowAt[1],v=(root.rtTr('/Engine/Deck1/Track/SongLoaded').state?'loaded':'empty')+(a&&a.ready?' ready':'')+' hosts='+PlanckGUI.getHostModel().rowCount();
if(v!==k.last){k.last=v;k.log.push([Date.now(),v])}};return 'on'})()"""


def outage(item, feed, sr, hold, copy):
    """Every packet between the units is lost for hold seconds while A plays. After it: when B's lane is on A's line again
    (10 ms), and what B's screen did with the copy meanwhile."""
    twin.ev("A", SEEK(0.05) + ";" + PLAY, name="out")
    twin.ev("B", LANE, name="lane")
    time.sleep(2.0)
    s = Sampler(item, feed, 1, copy, sr)
    s.start()
    cut = time.clock_gettime_ns(RAW)
    wall = time.time_ns() // 1_000_000 - cut // 1_000_000
    cld.link("both", up=False)
    time.sleep(hold)
    cld.link("both", up=True)
    back = time.clock_gettime_ns(RAW)
    time.sleep(12.0 if hold < 6 else 25.0)
    s.stop = True
    s.join()
    log = twin.evj("B", "JSON.stringify(root.scShadowLive.wt.log)", name="lanelog")
    during = [abs(e) for t, e in analyse(s.rows, cut, sr, back)]
    lane = [((ms - wall - cut // 1_000_000) / 1000, v) for ms, v in log]
    gone = [t for t, v in lane if t > 0 and "ready" not in v]
    ready = [t for t, v in lane if gone and t > gone[-1] and "ready" in v]
    return {"out_s": hold, "unloaded_after_s": round(gone[0], 1) if gone else None,
            "loaded_again_after_s": round(ready[0] - hold, 1) if ready else None, "exact_after_s": (lambda v: v if v is None else round(v / 1000, 2))(locked(analyse(s.rows, back, sr), back, 10, 1500)),
            "max_error_while_out_ms": round(max(during), 1) if during else None,
            "lane": [[round((ms - wall - cut // 1_000_000) / 1000, 1), v] for ms, v in log]}


def steady(item, feed, sr, seconds, copy):
    s = Sampler(item, feed, 1, copy, sr)
    s.start()
    time.sleep(seconds)
    s.stop = True
    s.join()
    e = [x for _, x in analyse(s.rows, s.rows[0][0], sr)]
    a = sorted(abs(x) for x in e)
    if not a:
        return {"n": 0}
    steps = [abs(b - c) for b, c in zip(e, e[1:])]
    return {"n": len(a), "mean": round(sum(e) / len(e), 2), "p50": round(a[len(a) // 2], 2), "p99": round(a[int(len(a) * .99)], 2),
            "max": round(a[-1], 2), "steps>1ms": sum(1 for x in steps if x > 1)}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--only", default="")
    ap.add_argument("--steady", type=float, default=10.0)
    ap.add_argument("--rounds", type=int, default=2)
    ap.add_argument("--outages", default="", help="comma list of seconds the network is out, e.g. 3,30")
    ap.add_argument("--up", action="store_true", help="start the twin first (packs, hook and suite of this tree)")
    ap.add_argument("--dump", default="", help="write every sample to this file (JSON lines)")
    ap.add_argument("--mode", default="engine")
    ap.add_argument("--replay", default="", help="analyse a --dump file again instead of measuring")
    a = ap.parse_args()
    if a.replay:
        for ln in open(a.replay):
            j = json.loads(ln)
            say("ACTION", json.dumps(judge(j["action"], j["rows"], j["t_cmd"] if "t_cmd" in j else j["rows"][0][0] + int(3.8e8), 44100.0)))
        return
    if not os.environ.get("SHADOW_TWIN_WORK"):
        raise SystemExit("set SHADOW_TWIN_WORK")
    if a.up:
        twin.cmd_up(argparse.Namespace(ref=None, fetch=False, local=True, mode=a.mode, delay_ms=2.0, jitter_ms=1.1, build_hook=False, minimal=False))
    sr, b = load()
    say("LOADED sr", sr, "B", json.dumps(b))
    follow = b["f"]
    say("TICKS", json.dumps({s: ticks(s) for s in twin.SIDES}))
    item, feed = Item("A", 1), Feed("B")
    say("ITEMS", json.dumps({s: twin.evj(s, "JSON.stringify([1,2,3,4].map(function(d){var w=PlanckGUI.waveformPositionItem(d);return w?w.currentPosition:null}))", name="wf")
                             for s in twin.SIDES}))
    copy = None if follow else Item("B", 1)
    twin.ev("A", f"{tr('/Track/QuickCue1SetPosition')}.value={int(sr * 12)};'cue'", name="cue")
    names = [n for n in (a.only.split(",") if a.only else ACTIONS) if n in ACTIONS]
    dump = open(a.dump, "w") if a.dump else None
    table = {}
    for rnd in range(a.rounds):
        for n in names:
            got = run_action(n, item, feed, sr, copy)
            if not got:
                continue
            res, rows, t_cmd = got
            say("ACTION", json.dumps(res))
            table.setdefault(n, []).append(res)
            if dump:
                dump.write(json.dumps({"action": n, "round": rnd, "res": res, "t_cmd": t_cmd, "rows": rows}) + "\n")
    for h in [float(x) for x in a.outages.split(",") if x]:
        say("OUTAGE", json.dumps(outage(item, feed, sr, h, copy)))
    bad = [f"{n}: off A's screen for {r['longest_ms']} ms" for n, v in table.items() for r in v if r.get("longest_ms", 0) > 50 and n != "scratch"]
    # Under a hand the speed changes within a frame: the lane may be as far from it as A's own frames allow, no more.
    bad += [f"scratch: {r.get('p95')} ms from the hand, A's frames allow {r.get('by_screen')}" for r in table.get("scratch", [])
            if r.get("p95") is None or r.get("by_screen") is None or r["p95"] > r["by_screen"] + 15]
    bad += [f"{n}: A's line did not move" for n, v in table.items() for r in v if "note" in r]
    if a.steady > 0:
        for pct, rng, key in ((0, 8, False), (4, 8, True), (50, 50, True)):
            twin.ev("A", SPEED(pct, rng), name="speed")
            twin.ev("A", f"{tr('/Track/KeyLock')}.state={'true' if key else 'false'};" + SEEK(0.05) + ";" + PLAY, name="st")
            time.sleep(3)
            st = steady(item, feed, sr, a.steady, copy)
            say("STEADY", json.dumps({"pitch": pct, "keylock": key, **st}))
            if not st["n"] or st["p99"] > 5:
                bad.append(f"steady at {pct} %: {st}")
    say("RESULT", "FAIL " + "; ".join(bad) if bad else "PASS")
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
