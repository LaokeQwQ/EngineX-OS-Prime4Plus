#!/usr/bin/env python3
"""Two linked players: whatever happens between them, every button reaches the deck that the screen shows under it.

  SHADOW_TWIN_WORK=<fresh dir> python3 tools/shadow-twin/check_restart_keys.py [--prebuilt] [--linked-off]

Both units run the official 5.4.0 Engine with engine-ui-guard's `pre` before every start (as a deck does: the role of the 4-deck
layout binds its own copy of the button file) and the stand-in for their control surface. PLAY, CUE, SYNC, the platter's touch,
the pad mode, a pad, LAYER and the knob's LOAD are pressed on the panel; for each the decks it reached are compared with the
deck the unit's own screen shows (root.activeDeck), the deck has to move (position read twice), and the PLAY light has to
belong to that deck. After each of: both units want player number 1; one gets number 2 while it runs; it restarts while the
other plays (by its service, after a changed setting, after a power cut); the cable is out for ten seconds.
"""

from __future__ import annotations

import argparse
import json
import math
import os
import re
import signal
import struct
import subprocess
import sys
import time
import wave
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import twin  # noqa: E402
import check_instant_double as cid  # noqa: E402
import check_instant_double_knob as knob  # noqa: E402
import check_link_ondemand as clo  # noqa: E402
import check_instant_double_sticks as ids  # noqa: E402  (a drive for each unit)

NOTE = dict(play=1, cue=2, layer=11, eject=15, back=16, push=18, sync=20, shift=26, hotcue=27, loops=30, pad1=32, touch=40)
FAILS: list[str] = []
ROWS: list[str] = []
LINKED = True


def press(s, note, ms=80):
    knob.panel(s, f"/press?ch=0&note={note}&ms={ms}")


def note(s, n, vel):
    knob.panel(s, f"/note?ch=0&note={n}&vel={vel}")


STATE_JS = r"""(() => {
    const t = p => { const q = root.rtTr(p); return q ? q : {} }
    const d = [1, 2, 3, 4]
    return JSON.stringify({
        deck: Number(root.activeDeck), role: String(root.scFourDeckRole || ""), conflict: Number(root.scRoleConflict || 0),
        number: String(t("/Client/Preferences/Player").string || ""),
        loaded: d.map(n => !!t("/Engine/Deck" + n + "/Track/SongLoaded").state),
        play: d.map(n => !!t("/Engine/Deck" + n + "/PlayState").state),
        pos: d.map(n => { const p = t("/Engine/Deck" + n + "/Track/SongPosition"); return Number(p.value !== undefined ? p.value : p.unnormalized) || 0 }),
        sync: d.map(n => String(t("/Engine/Deck" + n + "/SyncMode").string || "")),
        touch: d.map(n => !!t("/Engine/Deck" + n + "/ExternalScratchWheelTouch").state),
        view: d.map(n => String(t("/Engine/Deck" + n + "/Pads/View").string || "")),
        loop: d.map(n => !!t("/Engine/Deck" + n + "/Track/LoopEnableState").state),
        uri: d.map(n => String(t("/Engine/Deck" + n + "/Track/TrackUri").string || "").slice(-14)),
        focus: String(t("/Qml/ControlFocus/FocusArea").string || ""), library: !!t("/GUI/ShowBrowseView").state,
        collection: String(t("/Client/Librarian/Collections").string || ""),
        rows: (m => m ? m.rowCount() : -1)(Planck.librarianController.currentCollectionController.collectionModel),
        updating: !!Planck.librarianController.currentCollectionController.isUpdating, places: Number(t("/Qml/ControlFocus/FocusArea").numEntries || 0) })
})()"""


def state(s):
    return twin.evj(s, STATE_JS, name="rk")


def lights(s):
    """The panel's lights as they stand, from the fixture's trace (channel 0)."""
    out = {}
    path = twin.WORK / s / "tmp/ctlseq-trace.log"
    for line in path.read_text(errors="replace").splitlines():
        f = line.split()
        if len(f) < 5 or f[1] != "OUT" or "(not" in line or "(mixer)" in line:
            continue
        if f[2] in ("90", "80"):
            out[int(f[3], 16)] = int(f[4], 16) if f[2] == "90" else 0
    return out


def steady(s, note_):
    """A light that is lit and stays lit. The official panel blinks PLAY or CUE on a stopped deck: one look tells nothing."""
    seen = []
    for _ in range(9):
        seen.append(lights(s).get(note_) == 127)
        time.sleep(0.17)
    return all(seen)


def wr(s, path, key, value):
    twin.ev(s, f"root.rtTr({json.dumps(path)}).{key} = {json.dumps(value)}; 'w'", name="wr")


def load(s, deck, track):
    wr(s, f"/Client/Librarian/AddToDatabaseAndLoadToDeck{deck}", "url", f"file:///data/music/{track}")
    clo.wait_for(lambda: state(s)["loaded"][deck - 1], timeout=25, interval=0.4, label=f"{s} deck {deck} takes {track}")
    time.sleep(0.6)


def stop(s, decks):
    for d in decks:
        if state(s)["play"][d - 1]:
            wr(s, f"/Engine/Deck{d}/Play", "state", False)
    time.sleep(0.4)


def reach(before, after, key, own):
    """The decks of this unit whose value changed (the others show the other unit's decks)."""
    return [d for d in own if before[key][d - 1] != after[key][d - 1]]


def moving(s, deck):
    a = state(s)["pos"][deck - 1]
    time.sleep(0.7)
    return state(s)["pos"][deck - 1] - a


def unit(s, what):
    """Every control of one unit against the deck its screen shows."""
    st = state(s)
    own = [int(c) for c in st["role"]] if st["role"] else [1, 2]
    deck = st["deck"]
    row = f"{what:34} {s}: number={st['number']} role={st['role'] or 'stock'} conflict={st['conflict']} screen=deck {deck}"
    got, bad = {}, []

    def must(name, decks, want, more=True, detail=None):
        got[name] = decks
        if decks != want or not more:
            bad.append(f"{name} reached {decks}, not {want}" + (f" ({detail})" if detail else ""))

    if deck not in own:
        bad.append(f"the screen shows deck {deck}, the unit's decks are {own}")
    twin.ev(s, "root.closeDialogs(); if (root.currentOverlay) root.currentOverlay.hide(); 'closed'", name="close")
    wr(s, "/GUI/ShowBrowseView", "state", False)
    stop(s, own)
    for d in own:
        if not state(s)["loaded"][d - 1]:
            load(s, d, "track-a.wav" if s == "A" else "track-b.wav")
        wr(s, f"/Engine/Deck{d}/Track/SetSongPosition", "value", 0.3)
    time.sleep(0.6)

    before = state(s)
    press(s, NOTE["play"])
    time.sleep(1.0)
    after = state(s)
    run = moving(s, deck)
    must("PLAY", reach(before, after, "play", own), [deck], run > 0, f"moved {run:.4f}")
    if not steady(s, NOTE["play"]):
        bad.append(f"PLAY light not steady while deck {deck} plays")

    before = state(s)
    press(s, NOTE["cue"])
    time.sleep(0.9)
    after = state(s)
    must("CUE", reach(before, after, "play", own), [deck])

    before = state(s)
    press(s, NOTE["sync"])
    time.sleep(0.8)
    after = state(s)
    must("SYNC", reach(before, after, "sync", own), [deck], detail=f"{before['sync']} {after['sync']}")
    if reach(before, after, "sync", own):
        press(s, NOTE["sync"])
        time.sleep(0.5)

    before = state(s)
    note(s, NOTE["touch"], 127)
    time.sleep(0.4)
    after = state(s)
    note(s, NOTE["touch"], 0)
    time.sleep(0.3)
    must("PLATTER", [d for d in own if after["touch"][d - 1]], [deck])

    wr(s, f"/Engine/Deck{deck}/Pads/View", "string", "CUES")
    time.sleep(0.4)
    before = state(s)
    press(s, NOTE["loops"])
    time.sleep(0.8)
    after = state(s)
    must("PAD MODE", reach(before, after, "view", own), [deck], detail=f"{before['view']} {after['view']}")
    press(s, NOTE["hotcue"])
    time.sleep(0.6)
    # A hot cue on pad 1 at one place (set if the song has none), then the pad from another place: the deck goes there.
    stop(s, own)
    wr(s, f"/Engine/Deck{deck}/Track/SetSongPosition", "value", 0.2)
    time.sleep(0.5)
    press(s, NOTE["pad1"])
    time.sleep(0.6)
    wr(s, f"/Engine/Deck{deck}/Track/SetSongPosition", "value", 0.7)
    time.sleep(0.6)
    before = state(s)
    note(s, NOTE["pad1"], 127)
    time.sleep(0.5)
    after = state(s)
    note(s, NOTE["pad1"], 0)
    time.sleep(0.5)
    jumped = [d for d in own if abs(after["pos"][d - 1] - before["pos"][d - 1]) > 0.05]
    must("PAD", jumped, [deck], detail=f"views {after['view']} pos {before['pos']} {after['pos']}")
    stop(s, own)

    if len(own) == 2:
        press(s, NOTE["layer"])
        time.sleep(1.0)
        other = state(s)["deck"]
        must("LAYER", [other], [d for d in own if d != deck])
        before = state(s)
        press(s, NOTE["play"])
        time.sleep(1.0)
        after = state(s)
        run = moving(s, other) if other in own else 0
        must("PLAY after LAYER", reach(before, after, "play", own), [other], run > 0, f"moved {run:.4f}")
        if not steady(s, NOTE["play"]):
            bad.append(f"PLAY light not steady while deck {other} plays")
        press(s, NOTE["layer"])
        time.sleep(1.0)
        back = state(s)["deck"]
        if back != deck:
            bad.append(f"LAYER back shows deck {back}, not {deck}")
        if steady(s, NOTE["play"]):
            bad.append(f"PLAY light stays on for deck {other} after LAYER back to the stopped deck {deck}")
        stop(s, own)

    # LOAD with the knob, as a DJ does it: into the song list of the unit's own drive, one step, press.
    cid.unload(s, [deck])
    time.sleep(0.8)
    clo.select_source(s, ids.VOLS[s], 1, "")
    time.sleep(1.0)
    for _ in range(5):
        if state(s)["focus"] == "Tracklist":
            break
        press(s, NOTE["push"])
        time.sleep(1.0)
    before = state(s)
    knob.panel(s, "/cc?ch=0&cc=6&val=1")
    time.sleep(0.6)
    press(s, NOTE["push"])
    time.sleep(2.5)
    after = state(s)
    must("LOAD (knob)", reach(before, after, "loaded", own), [deck], detail=f"focus {before['focus']}, {knob.goes(s)}")
    # Shift + Eject: the active layer's track leaves its deck, and no other.
    wr(s, "/GUI/ShowBrowseView", "state", False)
    time.sleep(0.6)
    before = state(s)
    note(s, NOTE["shift"], 127)
    time.sleep(0.15)
    press(s, NOTE["eject"])
    time.sleep(0.25)
    note(s, NOTE["shift"], 0)
    time.sleep(1.2)
    after = state(s)
    must("SHIFT+EJECT", reach(before, after, "loaded", own), [deck], detail=f"loaded {before['loaded']} {after['loaded']}")
    wr(s, "/GUI/ShowBrowseView", "state", True)
    time.sleep(1.0)
    there = knob.goes(s)
    if any(there[k] in ("", "-") for k in ("press", "back", "turn")):
        bad.append(f"knob or BACK lead nowhere: {there}")
    focus = state(s)["focus"]
    press(s, NOTE["back"])
    time.sleep(1.0)
    if state(s)["library"] and state(s)["focus"] == focus and focus != "":
        bad.append(f"BACK did nothing in the library ({focus})")
    wr(s, "/GUI/ShowBrowseView", "state", False)
    time.sleep(0.6)

    line = f"{row} | " + " ".join(f"{k}->{v}" for k, v in got.items())
    ROWS.append(line + ("" if not bad else " | FAIL: " + "; ".join(bad)))
    print(("ok   " if not bad else "FAIL ") + ROWS[-1], flush=True)
    FAILS.extend(f"{what} {s}: {b}" for b in bad)


def marked_at(s):
    """The place the knob is at, in whatever it turns through now."""
    return twin.evj(s, """(() => { const p = Planck.getRedirectProperty("/Qml/ControlFocus/Index"); const t = p ? root.rtTr(String(p.path)) : null
        return JSON.stringify(t ? Number(t.unnormalized) : null) })()""", name="at")


def panel_alive(s, what):
    """The panel alone, nothing closed or opened by the bench: BACK leaves a window, the library opens and the knob turns in it."""
    bad = []
    found = knob.goes(s)
    if found["window"]:
        press(s, NOTE["back"])
        time.sleep(1.2)
        if knob.goes(s)["window"]:
            bad.append(f"BACK does not leave the window: {knob.goes(s)}")
    for _ in range(3):
        if state(s)["library"]:
            break
        press(s, NOTE["back"])
        time.sleep(1.2)
    now = knob.goes(s)
    if not state(s)["library"]:
        bad.append(f"BACK does not open the library: {now}")
    else:
        if any(now[k] in ("", "-") for k in ("press", "back", "turn")):
            bad.append(f"knob or BACK lead nowhere in the library: {now}")
        # One step and back again: the knob may stand on the list of collections, and another collection may hold nothing.
        was = marked_at(s)
        for step, back in ((1, 127), (127, 1)):
            knob.panel(s, f"/cc?ch=0&cc=6&val={step}")
            time.sleep(0.8)
            if marked_at(s) != was:
                knob.panel(s, f"/cc?ch=0&cc=6&val={back}")
                time.sleep(0.8)
                break
        else:
            bad.append(f"the knob turns nothing ({was}, {now}, focus {state(s)['focus']})")
    line = f"{what:34} {s}: panel alone, found {found}"
    ROWS.append(line + ("" if not bad else " | FAIL: " + "; ".join(bad)))
    print(("ok   " if not bad else "FAIL ") + ROWS[-1], flush=True)
    FAILS.extend(f"{what} {s}: {b}" for b in bad)
    wr(s, "/GUI/ShowBrowseView", "state", False)
    time.sleep(0.5)


def sidebar(s):
    """The sidebar's places from top to bottom, and the one the knob is on."""
    return twin.evj(s, "JSON.stringify((t => [t.entries, t.unnormalized])(root.rtTr('/Client/Librarian/SidebarCollections')))", name="sidebar")


def show(s, collection):
    """The sidebar goes to the place that shows this collection."""
    for place in range(len(sidebar(s)[0])):
        wr(s, "/Client/Librarian/SidebarCollections", "unnormalized", place)
        time.sleep(1.0)
        if state(s)["collection"] == collection:
            return
    raise RuntimeError(f"no place of the sidebar shows {collection}: {sidebar(s)}")


def browse_and_lose(s, other, collection):
    """s browses the drive that sits in the other unit, from its playlists or from Files, the knob in it, and that unit's Engine ends. Whether
    the list is then left "updating" for good depends on the moment (on a test bench: about one time in six, more often the first time after a
    start). The row says which it was."""
    answer_box(s)
    clo.wait_for(lambda: any(ids.VOLS[other] in json.dumps(x) for x in clo.list_sources(s)), timeout=30, interval=1.0, label=f"{s} sees {other}")
    row = next(x["i"] for x in clo.list_sources(s) if ids.VOLS[other] in json.dumps(x))
    twin.ev(s, "const b = Planck.librarianController.browserSourceControllerPtr(); b.select(b.connectedSourceModel().index(%d, 0)); "
               "root.rtTr('/GUI/ShowBrowseView').state = true; 'sel'" % row, name="sel")
    time.sleep(3)
    show(s, collection)
    time.sleep(1.5)
    for _ in range(3):
        if state(s)["focus"] == "Tracklist":
            break
        press(s, NOTE["push"])
        time.sleep(1.2)
    knob.panel(s, "/cc?ch=0&cc=6&val=1")
    time.sleep(1.0)
    print(f"     {s} browses {other}'s drive: {state(s)['collection']}, focus {state(s)['focus']}, {knob.goes(s)}", flush=True)
    sh(other, KILL.format(sig="TERM"))
    clo.wait_for(lambda: knob.goes(s)["window"], timeout=30, interval=1.0, label=f"{s} opens Source by itself")
    time.sleep(2)


def picture(s, name):
    """With SHADOW_TWIN_NO_DRAW=0 a picture of the step goes to <work>/out."""
    if os.environ.get("SHADOW_TWIN_NO_DRAW") == "1":
        return
    try:
        twin.grab_one(s, name)
    except Exception as error:
        print(f"     no picture {name}: {type(error).__name__}", flush=True)


def gone_drive(s, what, view):
    """The Source screen opened by itself. BACK, BACK: at every step the knob and BACK lead somewhere, and in the library the knob stands where
    it turns something. The official software puts it on the sidebar when the list of the gone drive is empty. The sidebar does not go round:
    on its last place (Files) only a step to the left does anything."""
    bad, seen = [], []

    def step(name):
        picture(s, f"gone-{view}-{len(seen) + 1}")
        goes, st = knob.goes(s), state(s)
        seen.append(f"{name}->{st['focus'] or ('window' if goes['window'] else 'decks')}")
        if any(goes[k] in ("", "-") for k in ("press", "back", "turn")):
            bad.append(f"{name}: the knob or BACK lead nowhere: {goes}")
        return st

    step("source")
    press(s, NOTE["back"])
    time.sleep(1.5)
    step("BACK")
    press(s, NOTE["back"])
    time.sleep(3)
    st = step("BACK")
    if not st["library"]:
        bad.append("the library did not open")
    elif st["focus"] == "Tracklist" and st["rows"] <= 0:
        bad.append(f"the knob stands in the empty list of the gone drive ({st['collection']})")
    was = now = st["collection"]
    names, place = sidebar(s)
    turned = ""
    for way, value in (("right", 1), ("left", 127)):
        knob.panel(s, f"/cc?ch=0&cc=6&val={value}")
        time.sleep(1.0)
        now = state(s)["collection"]
        if now != was:
            turned = way
            break
    picture(s, f"gone-{view}-4-knob-turned")
    if not turned:
        bad.append(f"the knob turns nothing ({was}, focus {st['focus']})")
    elif turned == "left" and place < len(names) - 1:
        bad.append(f"a step to the right did nothing on place {place + 1} of {len(names)} ({was})")
    line = (f"{what:34} {s}: {' '.join(seen)} turn {turned or 'none'} {was}->{now}, was on place {place + 1} of {len(names)} {names} "
            f"(list updating={int(st['updating'])}, knob places={st['places']})")
    ROWS.append(line + ("" if not bad else " | FAIL: " + "; ".join(bad)))
    print(("ok   " if not bad else "FAIL ") + ROWS[-1], flush=True)
    FAILS.extend(f"{what} {s}: {b}" for b in bad)


def both_units(what):
    for s in twin.SIDES:
        try:
            panel_alive(s, what)
            unit(s, what)
        except Exception as error:  # one unit's trouble does not hide the other's
            FAILS.append(f"{what} {s}: {type(error).__name__}: {error}")
            print(f"FAIL {what} {s}: {type(error).__name__}: {str(error)[:300]}", flush=True)


def sh(s, command):
    return subprocess.run(twin.ns_chroot_cmd(s, command), capture_output=True, text=True, check=False)


# The side's own processes, by the /proc of its PID namespace.
KILL = ("for p in /proc/[0-9]*; do case \"$(tr '\\0' ' ' < $p/cmdline 2>/dev/null)\" in /usr/Engine/Engine*|/tmp/stream-sync*) "
        "kill -{sig} ${{p#/proc/}} 2>/dev/null;; esac; done; true")


def drive(s):
    return f"-extraDriveDir=/media/{ids.VOLS[s]}"


def restart(s, how, src):
    """One unit starts again: by its service, after a changed setting (Engine quits itself), or after a power cut."""
    if how == "setting":
        twin.ev(s, "Planck.quit(QuitReasons.AnalyticsChange, false); 'quit'", name="quit")
        time.sleep(1.5)
        try:  # the first call asks, the second one quits; Engine may be gone before it answers
            twin.ev(s, "Planck.quit(QuitReasons.AnalyticsChange, true); 'quit'", name="quit2", timeout=3)
        except (TimeoutError, RuntimeError):
            pass
        time.sleep(4)
    sh(s, KILL.format(sig="KILL" if how == "power" else "TERM"))
    time.sleep(5)
    sh(s, KILL.format(sig="KILL"))
    if how == "power":
        sh(s, "for f in /usr/Engine/AssignmentFiles/PresetAssignmentFiles/*/*.qml; do mountpoint -q $f && umount $f; done; "
              "rm -rf /run/enginex-assignments /run/enginex-engine-guard.pre /tmp/engine-quit-reason")
    else:
        sh(s, "SERVICE_RESULT=success /etc/enginex/engine-ui-guard stop")
    log = twin.WORK / s / "logs/engine.log"
    n = 1
    while (twin.WORK / s / f"logs/engine-before-{n}.log").exists():
        n += 1
    log.rename(twin.WORK / s / f"logs/engine-before-{n}.log")
    clo.start_side_custom(s, src, extra_args=drive(s))
    ready(s)


def ready(s):
    def evj(side, js, name, timeout):
        r = twin.evj(side, js, name=name, timeout=timeout)
        return dict(r, role=r.get("role") or "stock") if isinstance(r, dict) else r
    clo.wait_ui_pack_ready(s, evj_fn=evj)
    clo.wait_for(lambda: lights(s), timeout=30, interval=0.5, label=f"{s} panel")
    time.sleep(3)


def tracks():
    (twin.WORK / "music").mkdir(parents=True, exist_ok=True)
    for name, f, bpm in (("track-a", 220.0, 124.0), ("track-b", 330.0, 128.0)):
        path = twin.WORK / "music" / f"{name}.wav"
        if path.is_file():
            continue
        beat = int(44100 * 60 / bpm)
        frames = bytearray()
        for i in range(44100 * 60):
            v = int(9000 * math.sin(2 * math.pi * f * i / 44100) + (12000 if i % beat < 600 else 0))
            v = max(-32767, min(32767, v))
            frames += struct.pack("<hh", v, v)
        with wave.open(str(path), "wb") as w:
            w.setnchannels(2)
            w.setsampwidth(2)
            w.setframerate(44100)
            w.writeframes(bytes(frames))


def libraries():
    """A fresh drive has no library: each unit loads its own drive's songs once, which adds them to it."""
    for s in twin.SIDES:
        for name in ids.TRACKS[s]:
            wr(s, "/Client/Librarian/AddToDatabaseAndLoadToDeck1", "url", f"file:///media/{ids.VOLS[s]}/{name}")
            ids.holds(s, 1, name)
            time.sleep(2)
        cid.unload(s, [1])
    time.sleep(3)
    for s in twin.SIDES:
        answer_box(s)


def answer_box(s):
    """A message box holds the knob and BACK until it is answered, and these quick loads can leave one ("Failed to load track"). The knob's
    press answers it, and the line says that one stood."""
    for _ in range(3):
        goes = knob.goes(s)
        if not (goes["window"] and goes["press"].endswith("/KeyboardFocus/Action")):
            return
        print(f"     {s}: a message box stood; answered with the knob", flush=True)
        press(s, NOTE["push"])
        time.sleep(1.5)


def numbers(what):
    for s in twin.SIDES:
        st = state(s)
        role = sh(s, "cat /run/enginex-assignments/role").stdout.strip()
        saved = sh(s, "grep -A1 '\"Player\": {' '/data/AppDataUser/AIR Music Technology/Engine/State/PlanckClientState.json'").stdout
        saved = re.findall(r'"string": "(\w*)"', saved)
        print(f"     {what}: {s} number={st['number']} saved={saved[:1]} role on disk={role or '-'} screen role={st['role'] or 'stock'} "
              f"conflict={st['conflict']}", flush=True)


def main():
    global LINKED
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))  # a stopped run still takes its sandboxes down
    ap = argparse.ArgumentParser()
    ap.add_argument("--prebuilt", action="store_true", help="the work directory holds this commit's programs and screens already")
    ap.add_argument("--linked-off", action="store_true", help="Show Linked Player off on both")
    ap.add_argument("--only", help="regular expression: the scenarios to run")
    args = ap.parse_args()
    if not os.environ.get("SHADOW_TWIN_WORK"):
        raise SystemExit("set SHADOW_TWIN_WORK to a fresh work directory")
    if twin.BOARD not in ("JP07", "JP13"):
        raise SystemExit("two players: JP07 or JP13")
    LINKED = not args.linked_off
    want = lambda name: not args.only or re.search(args.only, name)
    tracks()
    knob.give_a_panel()
    src, ver = twin.prepare_build_source(ref=None, fetch=False, local=True)
    twin.ensure_base_artifacts(src, ver, build_suite=not args.prebuilt, build_packs=not args.prebuilt, build_hook=False)
    try:
        twin.setup_network(delay_ms=2.0, jitter_ms=1.1)
        for s in twin.SIDES:
            twin.write_instance_configs(s, "auto", src, ver)
            conf = twin.WORK / s / "data/enginex/ui/settings.conf"
            text = re.sub(r"four_deck_role=\w+", "four_deck_role=auto", conf.read_text())  # as a unit nobody set
            if not LINKED:
                text = text.replace("four_deck_waveform=1\n", "four_deck_waveform=0\n")
            conf.write_text(text)
            twin.start_namespace_holder(s, src)
        for s in twin.SIDES:
            ids.make_stick(s)
        for s in twin.SIDES:
            clo.start_side_custom(s, src, extra_args=drive(s))
        twin.both(ready)
        time.sleep(40)  # the maintainer's log: a number changed 35 s after the start
        numbers("started")
        libraries()
        if want("one"):
            both_units("1 both started as number 1")
        if want("number"):
            wr("B", "/Client/Preferences/Player", "string", "2")
            time.sleep(6)
            numbers("B set to 2")
            both_units("2 B is number 2 while running")
        for how in ("service", "setting", "power"):
            if not want(how):
                continue
            st = state("A")
            wr("A", f"/Engine/Deck{st['deck']}/Track/SetSongPosition", "value", 0.05)
            if not st["loaded"][st["deck"] - 1]:
                load("A", st["deck"], "track-a.wav")
            wr("A", f"/Engine/Deck{st['deck']}/Play", "state", True)
            time.sleep(1)
            was = state("A")
            wr("B", "/Client/Preferences/Player", "string", "2")  # what the DJ set stands when B goes
            restart("B", how, src)
            now = state("A")
            d = was["deck"] - 1
            if not (now["play"][d] and now["pos"][d] != was["pos"][d]):
                FAILS.append(f"{how}: A stopped playing while B restarted: {was['pos'][d]} {now['pos'][d]} {now['play'][d]}")
                print("FAIL " + FAILS[-1], flush=True)
            time.sleep(5)
            numbers(f"B restarted ({how})")
            both_units(f"3 B restarted ({how}), A played")
        if want("browse"):
            # A browses the drive that sits in B, once from its playlists and once from Files, and B restarts under it.
            for view, collection in (("playlists", "Craylist"), ("files", "Files")):
                browse_and_lose("A", "B", collection)
                gone_drive("A", f"5 B went, A in its {view}", view)
                restart("B", "service", src)
                time.sleep(6)
                numbers(f"B restarted while A browsed its {view}")
            both_units("5 B restarted while A browsed it")
        if want("cable"):
            for s in twin.SIDES:
                subprocess.run(["ip", "-n", twin.SIDE_CFG[s]["netns"], "link", "set", "eth0", "down"], check=True)
            time.sleep(10)
            for s in twin.SIDES:
                subprocess.run(["ip", "-n", twin.SIDE_CFG[s]["netns"], "link", "set", "eth0", "up"], check=True)
                subprocess.run(["ip", "-n", twin.SIDE_CFG[s]["netns"], "route", "add", "default", "via", twin.SIDE_CFG[s]["peer_ip"], "dev", "eth0"], check=False)
            time.sleep(20)
            numbers("cable back")
            both_units("4 cable out 10 s and back")
    finally:
        out = twin.WORK / "out/restart-keys"
        out.mkdir(parents=True, exist_ok=True)
        for s in twin.SIDES:
            sh(s, f"umount -l /media/{ids.VOLS[s]} 2>/dev/null")
        for loop in [(twin.WORK / f"{v}.loop").read_text().strip() for v in ids.VOLS.values() if (twin.WORK / f"{v}.loop").is_file()]:
            subprocess.run(["losetup", "-d", loop], check=False)
        for s in twin.SIDES:
            for log in (twin.WORK / s / "logs").glob("*.log"):
                (out / f"{s}-{log.name}").write_bytes(log.read_bytes())
            trace = twin.WORK / s / "tmp/ctlseq-trace.log"
            if trace.is_file():
                (out / f"{s}-ctlseq-trace.log").write_bytes(trace.read_bytes())
        (out / "rows.txt").write_text("\n".join(ROWS + [""] + FAILS) + "\n")
        twin.cmd_down(argparse.Namespace(clean=False), quiet=True)
        ro = twin.WORK / "base/ro"
        if subprocess.run(["mountpoint", "-q", str(ro)]).returncode == 0:
            subprocess.run(["umount", "-l", str(ro)], check=False)
    if FAILS:
        print(f"RESTART KEYS FAIL ({len(FAILS)})", flush=True)
        sys.exit(1)
    print("RESTART KEYS PASS", flush=True)


if __name__ == "__main__":
    main()
