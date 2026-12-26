#!/usr/bin/env python3
"""Ten minutes of a set with two turntables at once on a unit with one line input, in the real Engine (#333).

    SBX_BOARD=JP21 SBX_LIMIT=1000 SBX_NO_DRAW=1 [SET_ROUNDS=60] [SET_SEED=1] SBX_ASK=tools/az01-packer/dvs-set-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

Every round has ten seconds. In the first six each record does something of its own (a scratch, a hand that holds it, a spin back, another speed, a needle that is
put down elsewhere, or nothing), and on both decks buttons are pressed: Key Lock, SLIP with a held hot cue, loop rolls, loops, beat jumps, SYNC, PLAY, another song.
In the last four both records turn evenly, and both decks have to go exactly as fast as their own one. Each input hears a hundredth of the other record as well, and
for one round in ten one needle is up: its deck stands, however loud the other record is. At the end no block of sound was dropped, and Engine said nothing.
SET_STEMS=1 (with SBX_STEMS=1): Deck 1 keeps a song with its Stems, and Stems pads are pressed on it. SET_RECORD=1 (with SBX_DRIVE=1): Engine's recorder runs all the
time. With a drive the stand-in unit makes no Stems, and a 64-bit one never does. Both together, and SYSTEM ONE: SBX_DRIVE=1 SBX_STICK=<work dir>/stick, the drive of
`SFX_CASES=ready SFX_TRACK_SECONDS=420 stem-fx-sandbox.sh <work dir> JP21`. And what the unit wrote into its log meanwhile is counted: nothing may repeat every few seconds.
"""
import collections
import glob
import importlib.util
import json
import os
import random
import re
import time
import wave

import numpy as np

from dvs_ask import RATE, SECOND, UP, beats, ramp, steady

here = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("two", here + "/dvs-two-check.py")
two = importlib.util.module_from_spec(spec); spec.loader.exec_module(two)
spec = importlib.util.spec_from_file_location("stems", here + "/dvs-stems-check.py")
stems = importlib.util.module_from_spec(spec); spec.loader.exec_module(stems)
STEMS, RECORD = os.environ.get("SET_STEMS") == "1", os.environ.get("SET_RECORD") == "1"
ROUNDS, SEED, MOVES, ROUND = int(os.environ.get("SET_ROUNDS", "60")), int(os.environ.get("SET_SEED", "1")), 6.0, 10.0


def a_record(rnd):
    """[(where the needle goes down, speeds) or (UP, seconds)] for dvs_ask.record, and for each round what it does and how fast it goes at its end."""
    moves, said, speeds, place = [], [], [], 30.0
    start = place

    def cut(at):
        nonlocal start, speeds
        if speeds:
            moves.append((start, np.concatenate(speeds)))
        start, speeds = at, []
    v = 1.0
    for k in range(ROUNDS):
        what = rnd.choice(("nothing", "nothing", "scratch", "hold", "spin back", "slider", "slider", "needle")) if k else "nothing"
        if k % 10 == 9:
            what = "needle up"
        if what == "needle up":
            cut(place); moves.append((UP, ROUND)); said.append((what, 0.0)); continue
        new = rnd.choice((0.94, 0.97, 1.0, 1.0, 1.02, 1.05)) if what == "slider" else v
        t = np.arange(int(3.0 * RATE)) / RATE
        first = {"scratch": np.concatenate([2.0 * np.sin(2 * np.pi * 2.0 * t), steady(new, MOVES - 3.0)]),
                 "hold": np.concatenate([ramp(v, 0, 0.05), steady(0, 1.5), ramp(0, new, 0.1), steady(new, MOVES - 1.65)]),
                 "spin back": np.concatenate([ramp(v, -4.0, 0.15), ramp(-4.0, 0, 0.8), ramp(0, new, 0.3), steady(new, MOVES - 1.25)]),
                 "slider": np.concatenate([ramp(v, new, 1.0), steady(new, MOVES - 1.0)])}.get(what, steady(new, MOVES))
        if what == "needle":
            cut(place); moves.append((UP, 0.8)); cut(rnd.uniform(30.0, 150.0)); first = steady(new, MOVES - 0.8)
        elif not speeds:
            cut(place)
        round_ = np.concatenate([first, steady(new, ROUND - MOVES)])[:int((ROUND - (0.8 if what == "needle" else 0.0)) * RATE)]
        speeds.append(round_); v = new
        place = start + sum(float(s.sum()) for s in speeds) / RATE
        if place > 420.0:  # the record ends some time
            place = 60.0
        said.append((what, new))
    cut(place)
    return moves, said


def crosstalk(ask, share=0.01):
    """Each input hears a hundredth of the other record."""
    names, sound = [ask.root + "/tmp/dvs-scenario.wav", ask.root + SECOND], []
    for n in names:
        with wave.open(n) as w:
            sound.append(np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).astype(np.float32))
    n = min(len(s) for s in sound)
    for k, name in enumerate(names):
        with wave.open(name + ".new", "wb") as w:
            w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE)
            w.writeframes(np.clip(np.round(sound[k][:n] + share * sound[1 - k][:n]), -32768, 32767).astype("<i2").tobytes())
        os.rename(name + ".new", name)


def counters(ask):
    s = json.load(open(ask.status_file))
    return {k: s[k] for k in ("ringDropped", "mmapDupFrames", "rate")}


def said(ask, since=None):
    """What Engine, our hook, the decoder and our service have written, without the bench's own lines; or how far they are."""
    files = [ask.work + "/" + n for n in ("engine.log", "stream-sync.log")]
    if since is None:
        return [os.path.getsize(f) for f in files]
    out = collections.Counter()
    for f, at in zip(files, since):
        with open(f, errors="replace") as h:
            h.seek(at)
            for line in h:
                if line.strip() and "DVSSBX" not in line and "failed to create midi in port" not in line:  # the stand-in panel has room for so many handles only
                    out[re.sub(r"0x[0-9a-f]+|[-+]?\d+(\.\d+)?", "#", line.strip())[:150]] += 1
    return out


def song_of_the_drive(ask):
    """Deck 1 gets the song of the drive that has Stems there."""
    for n in range(1, 9):
        name = "/media/STICK/music/parts-%d.wav" % n
        ask.js('const u = tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1"); u.url = ""; u.url = "file://%s"' % name)
        if stems.wait(lambda: ask.js('!!opt("/Engine/Deck1/Track/Stemmed").state && /parts-%d/.test(opt("/Engine/Deck1/Track/FileName").string)' % n), bool, 12):
            return ask.check(True, "Deck 1 has %s with its Stems" % name)
    raise RuntimeError("no song on the drive has Stems")


def recorder(ask, on):
    """Engine's own recorder, on until it is switched off; then the seconds that it wrote."""
    if on:
        ask.js("tr('/GUI/RecordingView').state = true")
        if stems.wait(lambda: stems.rec(ask), lambda v: v in ("DriveSelect", "Ready"), 15) == "DriveSelect":
            ask.js("tr('/Client/Librarian/DevicesController/RecordingDevices').string = '/media/STICK'")
        stems.wait(lambda: stems.rec(ask), lambda v: v == "Ready", 15); stems.rec(ask, "Start")
        ask.check(stems.rec(ask) == "Recording", "Engine's recorder runs: %s" % stems.rec(ask))
        return ask.js("tr('/GUI/RecordingView').state = false")
    ask.js("tr('/GUI/RecordingView').state = true"); still = stems.rec(ask); stems.rec(ask, "Stop")
    size = max([os.path.getsize(f) for f in glob.glob(ask.root + "/media/STICK/Sessions/*")] or [0])
    ask.check(still == "Recording" and size > 100000 * ROUNDS * ROUND, "and it ran to the end (%s): %d MB" % (still, size >> 20))


def run(ask):
    rnd = random.Random(SEED)
    for name, bpm in (("a", 120), ("b", 126), ("c", 124), ("d", 128)):
        beats(ask.root + "/data/music/set-%s.wav" % name, bpm, 400)
    load = lambda d, name: ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file:///data/music/set-%s.wav"' % (d, name))
    ready = lambda d: ask.until('opt("/Engine/Deck%d/Track/SongLoaded").state && opt("/Engine/Deck%d/Track/SongAnalyzed").state' % (d, d), 120)
    if STEMS and os.environ.get("SBX_STICK"):
        song_of_the_drive(ask)
    elif STEMS:
        stems.songs(ask)
    for d, others in ((2, "acdb"),) if STEMS else ((1, "ca"), (2, "db")):  # all four are known, and the first one is on the deck
        for name in others:
            load(d, name); time.sleep(1.0); ready(d)
    ask.settings(dvs_deck1="serato", dvs_deck2="traktor", dvs_start1=0, dvs_start2=0)
    one, two_ = a_record(random.Random(SEED + 100)), a_record(random.Random(SEED + 200))
    ask.record("serato_2a", one[0]); ask.record("traktor_b", two_[0], SECOND)
    crosstalk(ask)
    log = ask.work + "/engine.log"
    words = lambda: {re.sub(r"0x[0-9a-f]+|\d+", "#", line)[:110] for line in open(log, errors="replace") if re.search(r"\[(E|C|F)\]|assert|terminate|xrun|underrun", line)}
    before, pid = words(), ask.engine()[0]
    if RECORD:
        recorder(ask, True)
    wrote = said(ask)
    ask.start(); ask.at(3.0)
    count, done, worst, late = counters(ask), {}, [0.0, 0.0], 0
    p = lambda d, what: '"/Engine/Deck%d/%s"' % (d, what)
    put = lambda d, what, v: ask.js("tr(%s).state = %s" % (p(d, what), "true" if v else "false"))
    press = lambda d, what: ask.js("press(%s)" % p(d, what))

    def button(d):
        what = rnd.choice(("Key Lock", "SLIP and a hot cue", "loop roll", "loop", "beat jump", "SYNC", "PLAY", "another song", "nothing"))
        done[what] = done.get(what, 0) + 1
        if what == "Key Lock":
            put(d, "Track/KeyLock", rnd.random() < 0.6)
        elif what == "SLIP and a hot cue":
            press(d, "Track/QuickCue1"); put(d, "Track/SlipMode", True); put(d, "Track/QuickCue1", True); time.sleep(0.6); put(d, "Track/QuickCue1", False); put(d, "Track/SlipMode", False)
        elif what == "loop roll":
            ask.js('tr(%s).string = "ROLL"' % p(d, "Pads/View")); put(d, "Pads/Pad%d/Action" % rnd.choice((5, 6, 7)), True); time.sleep(0.7)
            for n in (5, 6, 7):
                put(d, "Pads/Pad%d/Action" % n, False)
        elif what == "loop":
            press(d, "Track/AutoLoopEnable"); time.sleep(0.9)
            for _ in range(4):  # pressed while the needle was up it only comes on now
                if ask.state(d)["loop"]:
                    press(d, "Track/AutoLoopEnable")
                time.sleep(0.25)
        elif what == "beat jump":
            press(d, "Track/BeatJump/" + rnd.choice(("JumpForward", "JumpBack")))
        elif what == "SYNC":
            press(d, rnd.choice(("Sync", "Sync", "UnSync")))
        elif what == "PLAY":
            put(d, "Play", True); time.sleep(0.4); put(d, "Play", False)
        elif what == "another song" and STEMS and d == 1:
            what = "a Stems pad"; stems.pad(ask, 1, rnd.choice(stems.PADS))
        elif what == "another song":
            load(d, rnd.choice("abcd"))
        return what

    for k in range(ROUNDS):
        t = k * ROUND
        ask.at(t + 0.5 if k else 3.0)
        did = []
        for d in (1, 2):
            if (ask.state(d)["pos"] or 0) > 250000 or one[1][k][0] == "spin back":  # not over the end of the song, and not over its beginning
                ask.seek(d, 60)
            did.append(button(d))
        ask.at(t + MOVES + 0.6)
        if ask.heard() > t + MOVES + 1.0:  # a very busy host: the buttons took so long that the next round would be looked at
            late += 1; continue
        got = two.rates(ask, 2.8)
        for d, want in ((1, one[1][k]), (2, two_[1][k])):
            off = abs(got[d - 1] - want[1]); worst[d - 1] = max(worst[d - 1], off)
            if off > 0.015:
                ask.check(False, "round %d, deck %d: %.3f, its record %.2f (%s); buttons: %s" % (k, d, got[d - 1], want[1], want[0], " / ".join(did)))
        if k % 10 == 9:
            ask.say("     %3.0f s: worst so far %.4f and %.4f; %s" % (t + ROUND, worst[0], worst[1], counters(ask)))
    end = counters(ask)
    log_ = said(ask, wrote)
    ask.say("     buttons: " + ", ".join("%s %d" % x for x in sorted(done.items())) + "; %d rounds were not looked at, the host was late" % late)
    ask.check(late <= ROUNDS // 5, "enough rounds were looked at")
    ask.say("     deck 1's record: %s; deck 2's: %s" % tuple({w: sum(x[0] == w for x in r[1]) for w in {x[0] for x in r[1]}} for r in (one, two_)))
    ask.check(max(worst) < 0.015, "both decks went with their own records in all %d rounds, never more than %.4f and %.4f beside their speed" % (ROUNDS, *worst))
    ask.check(end["ringDropped"] == count["ringDropped"] and end["mmapDupFrames"] == count["mmapDupFrames"], "no block of the records was dropped: %s, then %s" % (count, end))
    ask.check(ask.engine()[0] == pid, "it is the same Engine")
    new = words() - before
    ask.check(not new, "Engine said nothing: %s" % sorted(new)[:6])
    if STEMS:
        ask.check(ask.js('!!opt("/Engine/Deck1/Track/Stemmed").state'), "Deck 1 has its Stems to the end")
    if RECORD:
        recorder(ask, False)
    for line, n in log_.most_common(12):
        ask.say("     in the log %4d times: %s" % (n, line))
    often = {line: n for line, n in log_.items() if n > max(10, ROUNDS * ROUND / 20) and "the needle" not in line}  # each needle that is put down is a line, 40 and then one every 15 s
    ask.check(not often, "%d lines in the log in %d minutes, none of them every few seconds: %s" % (sum(log_.values()), ROUNDS * ROUND / 60, often))
    ask.stop()
