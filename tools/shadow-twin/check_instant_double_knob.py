#!/usr/bin/env python3
"""The Instant Double list of two linked players, used with the knob and BACK of the real panel.

Two quick presses of the knob on the deck view are Instant Double on a player. With one deck to double Engine doubles it at once; with several, or with none, a
page opens. The official 5.3.0 and 5.4.0 (and EngineX up to 5.4.0.5) wrote that page's rule for the knob and BACK (StateNodes/States/RemoteDeckState.qml) and
never named it in the list the panel goes by: the knob, its press and BACK did nothing there until the page was closed with its X or with VIEW.

Here every press comes in as the panel's own MIDI message (../az01-packer/controller-seq-fixture.c), through the button file of the unit's place in the layout.
A plays two songs from its own stick; B's decks are empty. On B:
  1. two quick presses open the list with A's two decks, and the second press takes none of them by itself;
  2. turning moves the mark, as far as the last row and back;
  3. one press takes the marked row, once, playing at that deck's place, and the list is closed;
  4. the same row again, a second time (it is handed to Engine as a text: the same text once more has to count);
  5. BACK closes the list, loads nothing, and the knob and BACK work as before;
  6. nothing to double: the page is empty, and BACK closes it.
On the code before, 2, 3, 5 and 6 fail.

  SHADOW_TWIN_WORK=/var/tmp/<fresh> enginex-run sandbox -- python3 -I tools/shadow-twin/check_instant_double_knob.py [--two-deck]
"""

import argparse
import json
import os
import shutil
import subprocess
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import twin  # noqa: E402
import check_instant_double as cid  # noqa: E402
import check_instant_double_sticks as ids  # noqa: E402

PACKER = HERE.parent / "az01-packer"
PANEL = {"push": 18, "back": 16, "turn": 6}  # JP07 and JP13, channel 0
check = ids.check


def give_a_panel():
    """Both units get the stand-in for their control surface behind the UI hook, which forwards to it."""
    (twin.WORK / "bin").mkdir(parents=True, exist_ok=True)
    seq = twin.WORK / "bin/ctlseq.so"
    subprocess.run([twin.CC, "-O2", "-Wall", "-Wextra", "-Werror", "-shared", "-fPIC", "-o", str(seq), str(PACKER / "controller-seq-fixture.c"),
                    "-ldl", "-lpthread"], check=True)
    plain = twin.engine_command

    def with_panel(sdir, extra_env="", extra_args=""):
        shutil.copy2(seq, sdir / "tmp/ctlseq.so")
        who = subprocess.run([sys.executable, "-I", str(PACKER / "panel_identity.py"), str(twin.WORK / "base/ro"), twin.BOARD],
                             check=True, capture_output=True, text=True).stdout.strip()
        line = plain(sdir, f"CTLSEQ_IDENTITY='{who}' {extra_env}", extra_args)
        assert "libengine-ui-hook.so " in line, line
        return line.replace("libengine-ui-hook.so ", "libengine-ui-hook.so:/tmp/ctlseq.so ", 1)

    twin.engine_command = with_panel


def panel(s, what):
    subprocess.run(["ip", "netns", "exec", twin.SIDE_CFG[s]["netns"], "curl", "-sf", "http://127.0.0.1:8098" + what], check=True, capture_output=True, timeout=10)


def push(s, ms=60):
    panel(s, f"/press?ch=0&note={PANEL['push']}&ms={ms}")


def back(s):
    panel(s, f"/press?ch=0&note={PANEL['back']}&ms=60")


def turn(s, n):
    panel(s, f"/cc?ch=0&cc={PANEL['turn']}&val={1 if n > 0 else 127}")


def twice(s):
    push(s)
    time.sleep(0.16)
    push(s)


def goes(s):
    """Where the panel's knob, its press and BACK lead now, whether a window is open and whether the library is."""
    return twin.evj(s, """(() => { const g = n => { const p = Planck.getRedirectProperty("/Qml/ControlFocus/" + n); return p ? String(p.path) : "-" }
        return JSON.stringify({press: g("Action"), back: g("Back"), turn: g("Index"), window: !!root.dialogOpen, library: !!root.rtTr("/GUI/ShowBrowseView").state}) })()""",
                    name="goes")


def marked(p):
    return next((i for i, r in enumerate(p["rows"]) if r["current"]), -1)


def rows_of(s, count, timeout=12):
    """The list, once it is open with so many rows and one of them is marked."""
    end = time.monotonic() + timeout
    while True:
        p = ids.picker(s)
        if p["show"] and len(p["rows"]) == count and (not count or marked(p) >= 0):
            time.sleep(0.5)  # the numbers of the rows come 0.1 s after them
            return ids.picker(s)
        if time.monotonic() > end:
            return p
        time.sleep(0.25)


def shut(s, timeout=4):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if not ids.picker(s)["show"]:
            return True
        time.sleep(0.2)
    return False


def chosen(s, at):
    return [l for l in cid.logs(s, at) if l["step"] == "chosen"]


def songs():
    """A has papa on deck 1 and quebec on its other deck, both from its own stick; B looks at A's stick and has empty decks."""
    second = 3 if ids.FOUR else 2
    ids.select("A", ids.VOLS["A"], "papa")
    ids.load("A", "papa.wav", 1)
    ids.load("A", "quebec.wav", second)
    ids.select("B", ids.VOLS["A"], "papa")
    if ids.FOUR:  # B shows both on its other two lanes
        ids.holds("B", 1, "papa.wav")
        ids.holds("B", second, "quebec.wav")
    return second


def rewind(second):
    ids.play("A", 1)
    ids.play("A", second)
    time.sleep(1)


def open_list(s, what):
    at = cid.mark(s)
    twice(s)
    p = rows_of(s, 2)
    check(p["show"] and len(p["rows"]) == 2 and marked(p) == 0, f"{what}: two quick presses open the list with both decks, the first one marked", p)
    check(not chosen(s, at) and not ids.deck(s, p["target"])["loaded"], f"{what}: the second press takes no row by itself", chosen(s, at))
    return p


def take(s, second, what):
    rewind(second)
    p = open_list(s, what)
    n = p["target"]
    seen = [marked(p)]
    for step in (1, 1, -1, 1):
        turn(s, step)
        time.sleep(0.5)
        seen.append(marked(ids.picker(s)))
    check(seen == [0, 1, 1, 0, 1], f"{what}: turning moves the mark, as far as the last row and back", [seen, goes(s)])
    at = cid.mark(s)
    push(s)
    closed = shut(s)
    time.sleep(2.5)
    mine, theirs, took = ids.deck(s, n), ids.deck("A", second), chosen(s, at)
    check(closed and len(took) == 1, f"{what}: one press takes one row, and the list is closed", [closed, took, goes(s)])
    check(mine["loaded"] and mine["play"] and mine["net"] == theirs["net"] and abs(mine["pos"] - theirs["pos"]) < 1.0,
          f"{what}: it is the marked deck, playing at its place", [mine, theirs])
    ids.close(s)
    ids.unload(s, [n])
    time.sleep(2)


def leave(s, second):
    rewind(second)
    p = open_list(s, "BACK")
    at = cid.mark(s)
    back(s)
    closed = shut(s)
    time.sleep(1.2)
    now = goes(s)
    check(closed and not chosen(s, at) and not ids.deck(s, p["target"])["loaded"], "BACK closes the list and loads nothing", [closed, now])
    check(not now["window"] and not now["library"], "BACK leads to the decks, not further", now)
    if not closed:
        ids.close(s)
        time.sleep(1)
    back(s)
    time.sleep(1.5)
    now = goes(s)
    check(now["library"], "the next BACK opens the library as always", now)
    row = "JSON.stringify(root.rtTr('/Client/Librarian/' + Planck.librarianController.currentCollectionController.who() + '/CurrentIndex').unnormalized)"
    for _ in range(4):  # as far as the list of songs
        if twin.evj(s, "JSON.stringify(root.rtTr('/Qml/ControlFocus/FocusArea').string || '')") == "Tracklist":
            break
        push(s)
        time.sleep(0.9)
    was = twin.evj(s, row)
    turn(s, 1 if was <= 0 else -1)
    time.sleep(0.8)
    check(twin.evj(s, row) != was, "the knob goes through the songs again", [was, twin.evj(s, row), goes(s)])
    ids.browser_off(s)
    time.sleep(0.8)


def empty(s, second):
    ids.unload("A", [1, second])
    time.sleep(5)
    at = cid.mark(s)
    twice(s)
    p = rows_of(s, 0)
    check(p["show"] and not p["rows"], "nothing to double: the page opens empty", p)
    turn(s, 1)
    time.sleep(0.4)
    push(s)
    time.sleep(1.0)
    check(not chosen(s, at) and not ids.deck(s, p["target"])["loaded"], "empty: the knob takes nothing", chosen(s, at))
    back(s)
    closed = shut(s)
    check(closed, "empty: BACK closes the page", goes(s))
    if not closed:
        ids.close(s)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--two-deck", action="store_true", help="the 2-deck layout")
    ap.add_argument("--prebuilt", action="store_true", help="the work directory holds this commit's programs and screens already")
    args = ap.parse_args()
    if not os.environ.get("SHADOW_TWIN_WORK"):
        raise SystemExit("set SHADOW_TWIN_WORK to a fresh work directory")
    if twin.BOARD not in ("JP07", "JP13"):
        raise SystemExit("two players: JP07 or JP13")
    ids.FOUR = not args.two_deck
    if args.prebuilt:
        artifacts = twin.ensure_base_artifacts
        twin.ensure_base_artifacts = lambda src, ver, **k: artifacts(src, ver, build_suite=False, build_packs=False, build_hook=False)
    give_a_panel()
    try:
        ids.setup()
        cid.debug(True)  # the lines say which row was taken, and how often
        now = {s: goes(s) for s in twin.SIDES}
        check(all(v["press"] not in ("", "-") for v in now.values()), "both panels lead somewhere", now)
        second = songs()
        for what in ("the knob", "the same row again"):
            take("B", second, what)
        leave("B", second)
        empty("B", second)
    finally:
        out = twin.WORK / "out/instant-double-knob"
        out.mkdir(parents=True, exist_ok=True)
        for s in twin.SIDES:
            log = twin.WORK / s / "logs/engine.log"
            if log.is_file():
                shutil.copy2(log, out / f"engine-{s}.log")
        ids.down()
    if ids.FAILS:
        print(f"INSTANT DOUBLE KNOB FAIL ({len(ids.FAILS)}): " + "; ".join(ids.FAILS), flush=True)
        sys.exit(1)
    print("INSTANT DOUBLE KNOB PASS", flush=True)


if __name__ == "__main__":
    main()
