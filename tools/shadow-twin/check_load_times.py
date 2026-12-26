#!/usr/bin/env python3
"""Time table of a shadow track, from the load on unit A to the finished track on unit B, with limits.

Every step is stamped where it happens, on the build host's one clock: both Engines' own properties (sampled by a QML
timer), the receiving QML's state, and stream-sync's debug telemetry (copy steps). The bench draws in software and its
QML timers fire late, so a limit is set on what is ours to wait for (polls, retries, steps in a row), never on Engine's
decode or on the drawing; `tick` in the table is the longest gap between two samples and says how blunt the bench was.

Three groups: `basic` (a WAV analysed before, loaded again, never analysed), `formats` (4 minutes of MP3, FLAC and M4A,
never analysed and loaded again) and `sticks` (A plays from its own rekordbox stick, then from a stick in B over Engine Link;
neither unit may calculate a waveform, large or small, of a track that rekordbox analysed).
SHADOW_TWIN_SETTINGS=waveform=rgb runs the same table with RGB waveforms.

    SHADOW_TWIN_WORK=<fresh> python3 tools/shadow-twin/twin.py build --local          # outside the host's slot
    SHADOW_TWIN_WORK=<same>  SHADOW_TWIN_HEADLESS=640x400 enginex-run exclusive -- \
        sh -c 'python3 tools/shadow-twin/twin.py up --local --prebuilt --mode auto && python3 tools/shadow-twin/check_load_times.py'
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import signal
import sqlite3
import subprocess
import sys
import time
import wave
from contextlib import closing
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_instant_analysis as ia  # noqa: E402
import check_link_ondemand as clo  # noqa: E402
import twin  # noqa: E402

# One number per property, so a long log line never wraps inside a string.
NET, LOADING, LOADED, ANALYSED, BPM, TITLE, OVERVIEW, PATH, ASKED, READY, FOLLOWS, BUSY, STALL = range(1, 14)
NAMES = {NET: "net", LOADING: "loading", LOADED: "loaded", ANALYSED: "analysed", BPM: "bpm", TITLE: "title", OVERVIEW: "overview",
         PATH: "path", ASKED: "asked", READY: "ready", FOLLOWS: "follows", BUSY: "busy", STALL: "stall"}

SAMPLER = r"""
(function(){
if(root.rtLT){root.rtLT.timer.destroy()}
var d=DECK,log=[],last={},prev=0,gap=0;
var g=function(p){return root.rtTr('/Engine/Deck'+d+p)||{}};
var t=Qt.createQmlObject('import QtQml;Timer{interval:10;repeat:true;running:true;property var tick;onTriggered:tick()}',root,'rtLT');
var put=function(now,k,v){if(last[k]!==v){last[k]=v;log.push([now,k,v])}};
t.tick=function(){
 var now=Date.now();if(prev){gap=Math.max(gap,now-prev);if(now-prev>80)log.push([now,13,now-prev])}prev=now;
 var net=String(g('/Track/TrackNetworkPath').string||g('/Track/TrackUri').string||''),h=0;
 for(var i=0;i<net.length;i++)h=(h*31+net.charCodeAt(i))%1000003;
 put(now,1,h);put(now,2,+!!g('/Track/SongLoading').state);put(now,3,+!!g('/Track/SongLoaded').state);put(now,4,+!!g('/Track/SongAnalyzed').state);
 put(now,5,Math.round((g('/OriginalBPM').unnormalized||0)*10));
 if(SHADOW){
  var s=root.scShadowDisplay&&root.scShadowDisplay[d],hd=root.scShadowHead&&root.scShadowHead[d],at=root.scShadowAt&&root.scShadowAt[d]||{};
  put(now,6,+!!(s&&(s.title||s.meta&&s.meta.title)||hd&&hd.title));put(now,7,+!!(s&&s.meta&&(s.meta.overviewUrl||s.meta.waveformUrl)));
  put(now,8,+!!at.path);put(now,9,at.loads||0);put(now,10,+!!at.ready);
  var sr=g('/Track/SampleRate').value||0,ms=sr>0?(g('/Track/TrackPosition').unnormalized||0)/sr*1000:-1e9;
  put(now,11,+!!(at.ready&&at.sourceTarget!==undefined&&Math.abs(ms-at.sourceTarget-(at.sourcePlaying?(now-at.sourceAt)*(at.rate||1):0))<250));
  put(now,12,s?root.scShadowBusy(s,s.meta,false):0);
 }
};
root.rtLT={timer:t,take:function(){var r=log;log=[];var gp=gap;gap=0;return JSON.stringify([gp,r])}};
return 'sampling';
})()
"""


def install(side: str, deck: int, shadow: bool) -> None:
    twin.ev(side, SAMPLER.replace("DECK", str(deck)).replace("SHADOW", "true" if shadow else "false"), name="lt")


def take(side: str):
    return twin.evj(side, "root.rtLT.take()", name="lt")


def debug_events(side: str, since_ms: int):
    out = []
    for name in ("enginex-shadow-debug.log.1", "enginex-shadow-debug.log"):
        p = twin.WORK / side / "tmp" / name
        if not p.is_file():
            continue
        for line in p.read_text(errors="replace").splitlines():
            try:
                e = json.loads(line)
            except ValueError:
                continue
            if e.get("t", 0) >= since_ms:
                out.append(e)
    return out


def collect(label: str, t0: int, done, timeout: float):
    """Samples of both sides until done(first) is true: {side: {name: ms after t0 of the first non-zero value}}."""
    first = {"A": {}, "B": {}}
    trace = {"A": [], "B": []}
    gaps = {"A": 0, "B": 0}
    deadline = time.monotonic() + timeout
    while True:
        for side in twin.SIDES:
            gap, rows = take(side)
            gaps[side] = max(gaps[side], gap)
            for t, k, v in rows:
                if t < t0:
                    continue
                trace[side].append((t - t0, NAMES[k], v))
                if v and NAMES[k] not in first[side]:
                    first[side][NAMES[k]] = t - t0
        if done(first):
            break
        if time.monotonic() > deadline:
            print(f"TRACE {label} A={trace['A']}\nTRACE {label} B={trace['B']}", flush=True)
            raise AssertionError(f"{label}: not finished after {timeout:.0f} s: {first}")
    return first, trace, gaps


def copy_steps(t0: int):
    """stream-sync's own stamps on B for this load: when it heard of the track and each step of the copy."""
    out = {}
    for e in debug_events("B", t0):
        if e.get("ev") == "peer" and "heard" not in out and any(d.get("key") for d in e.get("decks") or []):
            out["heard"] = e["t"] - t0
        if e.get("ev") == "copy" and e.get("step") not in out:
            out[e["step"]] = e["t"] - t0
    return out


def load_file(path: str) -> int:
    t0 = int(time.time() * 1000)
    twin.ev("A", f'root.rtTr("/Client/Librarian/AddToDatabaseAndLoadToDeck1").url="file://{path}"; "asked"', name="ltl")
    return t0


def load_row(volume: str, title: str) -> int:
    """A loads a row of a stick in B over Engine Link, from its own browser."""
    rows = clo.select_source("A", volume, min_rows=1, must_contain=title)
    hit = next(r for r in rows["rows"] if title in json.dumps(r["vals"]))
    twin.ev("A", f'root.rtTr("/Client/Librarian/{rows["who"]}/CurrentIndex").unnormalized = {hit["i"]}; "row"')
    time.sleep(0.3)
    t0 = int(time.time() * 1000)
    twin.ev("A", 'root.rtPress("/Client/Librarian/LoadToDeck1"); "load"', name="ltl")
    return t0


def unload() -> None:
    twin.ev("A", 'root.rtTr("/GUI/ShowBrowseView").state=false; root.rtTr("/Engine/Deck1/Unload").state=true; root.rtTr("/Engine/Deck1/Track/Unload").state=true; "unloaded"')
    ia.wait_for(lambda: not ia.deck_state_b()["loaded"], timeout=25, label="B unloaded")
    take("A"), take("B")


def analyse_on_a(path: str, name: str) -> None:
    """A analyses the track with B off the network, as a track played on that unit before."""
    ia.set_link("B", "down")
    try:
        load_file(path)
        ia.wait_for(lambda: (r := ia.row("A", name, analysed_only=True)) and all(r[2:5]) and r, timeout=150, label=f"A's analysis of {name}")
        twin.ev("A", 'root.rtTr("/Engine/Deck1/Unload").state=true; root.rtTr("/Engine/Deck1/Track/Unload").state=true; "unloaded"')
        time.sleep(1.5)
    finally:
        ia.set_link("B", "up")
    ia.wait_for(lambda: json.loads(ia.ns_curl("B", "/v1/enginex/shadow")).get("decks") is not None, label="the units see each other")
    time.sleep(2.0)
    take("A"), take("B")


def report(label: str, first, steps, gaps, own: list[str]) -> dict:
    a, b = first["A"], first["B"]
    known = a.get("net", 0)  # everything counts from the moment A's Engine names the track
    row = {"source": label, "A_known": known}
    for k in ("loaded", "analysed"):
        row["A_" + k] = a.get(k, -1) - known if k in a else None
    for k, v in steps.items():
        row["go_" + k] = v - known
    for k in ("title", "overview", "path", "asked", "loading", "loaded", "bpm", "analysed", "ready", "follows"):
        row["B_" + k] = b[k] - known if k in b else None
    row["tick_A"], row["tick_B"] = gaps["A"], gaps["B"]
    row["B_own_analysis"] = len(own)
    print("LOADTIMES " + json.dumps(row), *(f"\nOWN {label}: {ln}" for ln in own), flush=True)
    return row


# What the DJ is to see (maintainer's goal of 2026-12-22, two players on a cable), from the moment the source's Engine
# has the track: its name within 1 s, a track with an analysis finished and following within 3 s; one that was here
# before within 1 s of the source deck itself, and one without an analysis within 1 s of the end of the source's. Between the two units a load passes three screen threads' turns (the post,
# the reply, Engine's answer): three times the longest stall of this run is added, the bench draws without a GPU.
TITLE_MS, FINISHED_MS, AGAIN_MS, AFTER_ANALYSIS_MS = 1000, 3000, 1000, 1000
TOO_BLUNT_MS = 1500
LONG_FILE_MS = 1000  # what Engine takes longer for four minutes of a compressed file than for the short WAV


def judge(rows) -> list[str]:
    bad = []
    for r in rows:
        # Its own file is not named in the hook's log: an analysis that is there before the source's is the unit's own.
        if r["B_analysed"] is not None and (r["A_analysed"] is None or r["B_analysed"] + r["tick_A"] < r["A_analysed"]):
            bad.append(f"{r['source']}: the receiving Engine analysed the track beside the source ({r['B_analysed']} ms, the source {r['A_analysed']})")
            continue
        blunt = 3 * max(r["tick_A"], r["tick_B"])
        if max(r["tick_A"], r["tick_B"]) > TOO_BLUNT_MS:
            bad.append(f"{r['source']}: not judged, a screen thread stood still for {blunt // 3} ms (inconclusive)")
            continue

        def late(what, took, limit):
            if took is None or took > limit + blunt:
                bad.append(f"{r['source']}: {what} after {took} ms, at most {limit} ms (+{blunt} ms for the bench)")

        late("the title", r["B_title"], TITLE_MS)
        if r["A_analysed"] is not None and r["A_analysed"] > FINISHED_MS / 2:  # the source analysed it now
            late("the finished track", r["B_follows"] - r["A_analysed"], AFTER_ANALYSIS_MS)
        elif r["source"].endswith("again"):
            late("the finished track", r["B_follows"] - (r["A_loaded"] or 0), AGAIN_MS + (LONG_FILE_MS if r["source"][:3] in ("mp3", "fla", "m4a") else 0))
        else:
            late("the finished track", r["B_follows"], FINISHED_MS)
        if r.get("rgb_differs"):
            bad.append(f"{r['source']}: the RGB overview is not the source's: {r['rgb_differs']}")
        if r["B_own_analysis"]:
            bad.append(f"{r['source']}: the receiving Engine analysed the track itself ({r['B_own_analysis']} times)")
    return bad


def calculated(rows) -> list[str]:
    """The waveforms a unit calculated itself though the track is rekordbox's: not a question of time, so never inconclusive."""
    return [f"{r['source']}: unit {side} calculated a waveform of a rekordbox track itself: {w}"
            for r in rows for side, w in r.get("waves", {}).items() if not clo.rekordbox_drew(w)]


def long_audio(kind: str) -> Path | None:
    """Four minutes of the bench's own track as an MP3, FLAC or M4A file on unit A; None where the host has no ffmpeg."""
    if not shutil.which("ffmpeg"):
        return None
    out = twin.WORK / "A/data/music" / f"long.{kind}"
    src = twin.WORK / "music/track-a.wav"
    with wave.open(str(src)) as w:
        loops = int(240 / (w.getnframes() / w.getframerate()))
    codec = {"mp3": ["-c:a", "libmp3lame", "-b:a", "320k"], "flac": ["-c:a", "flac"], "m4a": ["-c:a", "aac", "-b:a", "256k"]}[kind]
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-stream_loop", str(loops), "-i", str(src), "-t", "240", *codec, str(out)], check=True)
    return out


# One rekordbox stick for A and one for B, their tracks analysed by rekordbox only, and on B's a track without anything.
RB = {"A": "RB_A", "B": "RB_B"}
VOLUMES = {"A": ("RB_A",), "B": ("RB_B", "ENG_B")}
NEW_UUID = "11111111-2222-4333-8444-666666666666"


def new_library(like: Path) -> None:
    """An Engine stick in B with one track no Engine has analysed."""
    root = twin.WORK / "B/tmp/vols/ENG_B"
    mdb = root / "Engine Library/Database2/m.db"
    mdb.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(like, mdb)
    size = clo.make_click_wav(root / "Music/eng_b-new.wav", seconds=60.0, bpm=126.0)
    subprocess.run(twin.ns_chroot_cmd("B", "mkdir -p /media/ENG_B && mount --bind /tmp/vols/ENG_B /media/ENG_B"), check=True)
    with closing(sqlite3.connect(mdb)) as c:
        c.execute("UPDATE Information SET uuid = ?", (NEW_UUID,))
        c.execute("DELETE FROM PlaylistEntity WHERE trackId > 1")
        c.execute("DELETE FROM Track WHERE id > 1")
        c.execute("UPDATE Playlist SET title = 'New' WHERE id = 1")
        c.execute("UPDATE PlaylistEntity SET databaseUuid = ?, nextEntityId = 0 WHERE trackId = 1", (NEW_UUID,))
        c.execute("UPDATE Track SET path = '../Music/eng_b-new.wav', filename = 'eng_b-new.wav', title = 'ENG_B-new', length = 60, fileBytes = ?, "
                  "pdbImportKey = NULL, isAnalyzed = 0, bpm = NULL, bpmAnalyzed = NULL, originDatabaseUuid = ? WHERE id = 1", (size, NEW_UUID))
        c.execute("UPDATE PerformanceData SET trackData = NULL, overviewWaveFormData = NULL, beatData = NULL, quickCues = NULL, loops = NULL, "
                  "thirdPartySourceId = NULL, activeOnLoadLoops = NULL WHERE trackId = 1")
        c.commit()


def sticks() -> None:
    twin.both(stop)
    for side, vol in RB.items():
        root = twin.WORK / side / "tmp/vols" / vol
        root.mkdir(parents=True, exist_ok=True)
        subprocess.run(twin.ns_chroot_cmd(side, f"mkdir -p /media/{vol} && mount --bind /tmp/vols/{vol} /media/{vol}"), check=True)
        specs = []
        for i, name in enumerate(("one", "two"), 1):
            rel, anlz = f"Contents/LT/{vol.lower()}-{name}.wav", f"/PIONEER/USBANLZ/P00{i}/ANLZ0000.DAT"
            size = clo.make_click_wav(root / rel, seconds=30.0, bpm=128.0)
            d = root / Path(anlz.lstrip("/")).parent
            d.mkdir(parents=True, exist_ok=True)
            for f, b in zip(("ANLZ0000.DAT", "ANLZ0000.EXT", "ANLZ0000.2EX"), clo.build_anlz(128.0, 30.0, 250.0, "Cue")):
                (d / f).write_bytes(b)
            specs.append((i, f"{vol}-{name}", rel, anlz, 128.0, 30.0, size))
        (root / "PIONEER/rekordbox").mkdir(parents=True, exist_ok=True)
        (root / "PIONEER/rekordbox/export.pdb").write_bytes(clo.build_pdb(specs))
        shutil.copy2(twin.WORK / "bin/enginex-suite", twin.WORK / side / "tmp/rb-bridge-bin")
        subprocess.run(twin.ns_chroot_cmd(side, f"ln -sf rb-bridge-bin /tmp/rb-bridge && ENGINEX_RB_ONDEMAND=1 /tmp/rb-bridge --mount-path /media/{vol} >/tmp/rb-mount.log 2>&1"), check=True)
    new_library(twin.WORK / "B/tmp/vols/RB_B/Engine Library/Database2/m.db")
    twin.both(lambda s: clo.start_side_custom(s, twin.REPO, extra_args=" ".join(f"-extraDriveDir=/media/{v}" for v in VOLUMES[s])))
    twin.both(clo.wait_ui_pack_ready)
    time.sleep(3)
    for side, shadow in (("A", False), ("B", True)):
        install(side, 1, shadow)


def stop(side: str) -> None:
    """The unit's Engine and stream-sync, told from the host's others by their network namespace."""
    def pids():
        out = []
        for p in subprocess.check_output(["ip", "netns", "pids", twin.SIDE_CFG[side]["netns"]], text=True).split():
            try:
                cmd = Path(f"/proc/{p}/cmdline").read_bytes().replace(b"\0", b" ")
            except OSError:
                continue
            if cmd.startswith((b"/usr/Engine/Engine", b"/tmp/stream-sync")):
                out.append(int(p))
        return out

    for sig in (signal.SIGTERM, signal.SIGKILL):
        for p in pids():
            try:
                os.kill(p, sig)
            except ProcessLookupError:
                pass
        for _ in range(40):
            if not pids():
                return
            time.sleep(0.2)


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--groups", default="basic", help="comma list: basic, formats, sticks")
    ap.add_argument("--only", default="", help="comma list of the cases to run")
    ap.add_argument("--no-limits", action="store_true", help="print the table, judge nothing")
    ap.add_argument("--waves-only", action="store_true", help="judge only who drew the waveforms of rekordbox tracks: for a host that is shared")
    ap.add_argument("--json", default="", help="also write the rows to this file")
    args = ap.parse_args()
    assert os.environ.get("SHADOW_TWIN_WORK"), "use a fresh SHADOW_TWIN_WORK"
    only = {v for v in args.only.split(",") if v}
    groups = set(args.groups.split(","))
    for name in ("track-a.wav", "track-b.wav"):
        (twin.WORK / "B/data/music" / name).unlink(missing_ok=True)
    for side, shadow in (("A", False), ("B", True)):
        install(side, 1, shadow)
    rows = []

    def finished(f):
        return "follows" in f["B"] and "analysed" in f["B"]

    def case(label, load, name, prepare=lambda: time.sleep(1), timeout=75.0, wave=None):
        """wave: where A's and B's large waveforms of a rekordbox track have to come from (clo.waves_since)."""
        if only and label not in only:
            return
        prepare()
        before = len(own_analyses("B", name))
        marks = {side: clo.logs_now(side) for side in twin.SIDES}
        take("A"), take("B")
        t0 = load()
        first, trace, gaps = collect(label, t0, finished, timeout=timeout)
        for side in twin.SIDES:  # when the unit's screen thread stood still, and for how long
            print(f"STALLS {label} {side}: " + " ".join(f"{t}:{v}" for t, k, v in trace[side] if k == "stall"), flush=True)
        rows.append(report(label, first, copy_steps(t0), gaps, own_analyses("B", name)[before:]))
        if wave is not None:
            rows[-1]["waves"] = {side: clo.waves_since(side, marks[side], name, want) for side, want in zip(twin.SIDES, wave)}
            print(f"WAVES {label}: {json.dumps(rows[-1]['waves'])}", flush=True)
        if "waveform=rgb" in os.environ.get("SHADOW_TWIN_SETTINGS", ""):
            rows[-1]["rgb_differs"] = rgb_differs(name)
            print(f"RGB {label}: {rows[-1]['rgb_differs'] or 'the source file on both'}", flush=True)
        unload()

    if "basic" in groups:
        a, b = "/data/music/track-a.wav", "/data/music/track-b.wav"
        case("analysed-first", lambda: load_file(a), "track-a.wav", lambda: analyse_on_a(a, "track-a.wav"))
        case("analysed-again", lambda: load_file(a), "track-a.wav")
        case("never-analysed", lambda: load_file(b), "track-b.wav")
    if "formats" in groups:
        for kind in ("mp3", "flac", "m4a"):
            f = long_audio(kind)
            if f is None:
                print(f"SKIP {kind}: no ffmpeg on this host", flush=True)
                continue
            path = f"/data/music/{f.name}"
            case(f"{kind}-never-analysed", lambda: load_file(path), f.name, timeout=200)
            case(f"{kind}-again", lambda: load_file(path), f.name, timeout=100)
    if "sticks" in groups:
        sticks()
        own, linked = ("", "of a shadow copy"), ("over Engine Link", "")  # B plays a track of its own stick from there, without a copy
        case("rekordbox-first", lambda: load_file("/media/RB_A/Contents/LT/rb_a-one.wav"), "rb_a-one.wav", wave=own)
        case("rekordbox-again", lambda: load_file("/media/RB_A/Contents/LT/rb_a-one.wav"), "rb_a-one.wav", wave=own)
        case("from-B-first", lambda: load_row("RB_B", "RB_B-one"), "rb_b-one.wav", wave=linked)
        case("from-B-again", lambda: load_row("RB_B", "RB_B-one"), "rb_b-one.wav", wave=linked)
        case("from-B-never-analysed", lambda: load_row("ENG_B", "ENG_B-new"), "eng_b-new.wav")
    if args.json:
        Path(args.json).write_text(json.dumps(rows, indent=1))
    if args.no_limits:
        print("TABLE ONLY")
        return
    assert not args.waves_only or any("waves" in r for r in rows), "no rekordbox track was loaded"
    bad = calculated(rows) + ([] if args.waves_only else judge(rows))
    for line in bad:
        print("LIMIT " + line, flush=True)
    if bad:
        raise SystemExit(2 if all("inconclusive" in b for b in bad) else 1)
    print("PASS: every waveform of a rekordbox track is rekordbox's" if args.waves_only else "PASS: every load within its limits, no analysis on the receiving Engine")


def own_analyses(side: str, name: str) -> list[str]:
    """The hook's lines on an analysis this Engine ran itself: the whole one, EngineX's analyzer in it, and a copy's RGB
    overview (of a rekordbox track on its own stick Engine makes that picture once, with or without another unit)."""
    return [ln for ln in ia.analyzer_log(side).splitlines()
            if name in ln and (" analyse " in ln or "bgx" in ln or "rgb-stock" in ln and "/shadow-v3/" in ln)]


def rgb_differs(name: str) -> str:
    """Engine's RGB overview of the track on both units (OverviewData/<library>/<id>.rgb); "" when it is one picture."""
    got = {}
    for side in twin.SIDES:
        r = ia.row(side, name) or (side == "B" and ia.row(side, f"{Path(name).stem}{Path(name).suffix}"))
        files = list(ia.db_path(side).parent.glob(f"OverviewData/*/{r[0]}.rgb")) if r else []
        if not files:
            return f"unit {side} has none (row {r and r[0]})"
        got[side] = ia.quncompress(files[0].read_bytes())
    return "" if got["A"] == got["B"] else f"{len(got['A'])} and {len(got['B'])} bytes"


if __name__ == "__main__":
    main()
