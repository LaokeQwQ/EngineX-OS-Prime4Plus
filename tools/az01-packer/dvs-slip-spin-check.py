"""SLIP on, and a hand spins the control record back (discussion 565: "the sound starts back from where it speeds back up after a spin back"), by the sound of the real Engine.

    [SPIN_RECORD=serato_2a] [SPIN_NEEDLE=8000,20,0,7919] [SBX_KEYLOCK=1] [SPIN_PLAY=1] SBX_REC_S=240 SBX_REC=/tmp/feel.rec SBX_ASK=tools/az01-packer/dvs-slip-spin-check.py \\
        tools/az01-packer/dvs-sandbox.sh <dir> traktor_a

A hand throws the record back at 2 to 12 times the speed, it runs out on its slipmat for 0.3 to 1.5 s, and the motor takes it forwards again within 0.5 to 1 s; then gentle ones,
and some where the hand stops the record first. SPIN_PLAY=1: PLAY is on, and SLIP is switched on while the record already runs. SPIN_NEEDLE: a real needle, which hops at such speeds and lands some grooves further out (tc_hops, dvs-spin-check.py). The song
has a tick every quarter of a second with a pitch of its own (dvs-slip-check.py), so the output says where it is: afterwards it has to be where it would have been without the
hand, and it is told how long after the record runs evenly that is so.
"""
import importlib.util
import json
import os
import time

import numpy as np
from dvs_ask import RATE, record_clock, turning

spec = importlib.util.spec_from_file_location("slip", os.path.join(os.path.dirname(os.path.abspath(__file__)), "dvs-slip-check.py"))
slip = importlib.util.module_from_spec(spec); spec.loader.exec_module(slip)

PROFILE, NEEDLE, SEED = os.environ.get("SPIN_RECORD", "traktor_a"), os.environ.get("SPIN_NEEDLE", ""), int(os.environ.get("SPIN_SEED") or 565)
# times the speed, s until it stands, s until it is up to speed, s that the hand holds it in between
SPINS = [(top, fall, up, 0.0) for top in (2, 5, 8, 3, 12) for fall, up in ((0.3, 0.5), (0.8, 0.7), (1.5, 1.0))]
GENTLE = [(0.6, 0.5, 0.5, 0.0), (1.2, 1.0, 0.8, 0.0)]
HELD = [(5, 0.4, 0.4, 0.8), (8, 0.6, 0.1, 1.5), (5, 0.4, 0.3, 3.0)]
CALM = 3.4  # s of even running after each


def spin(top, fall, up, held, before):
    """Thrown back in a moment, slower and slower on the slipmat, held or not, and forwards again as a motor does it. `before`: the speed it had."""
    n, m, k = int((before + top) / 35 * RATE) + 1, int(fall * RATE), int(up * RATE)
    return np.concatenate([before - (before + top) * (0.5 - 0.5 * np.cos(np.pi * np.arange(n) / n)), -top * (1 - np.arange(m) / m), np.zeros(int(held * RATE)), before * (1 - (1 - np.arange(k) / k) ** 2)])


def plan():
    """What the record does: its speed at every sample, how long it is, when a hand is on it, what the hand does; and where it would be at a time, had nobody touched it."""
    rng = np.random.default_rng(SEED)
    todo = SPINS + GENTLE + HELD; order = [todo[i] for i in rng.permutation(len(todo))]
    total = 4.0 + sum(1.0 + s[1] + s[2] + s[3] + CALM + 0.3 for s in order)
    even = turning(1.0, total); speed, at, marks = even.copy(), 4.0, []
    for s in order:
        i = int(at * RATE); v = spin(*s, even[i])
        speed[i:i + len(v)] = v; marks.append((at, at + len(v) / RATE)); at += len(v) / RATE + CALM + float(rng.uniform(0, 0.3))
    lay = np.cumsum(even) / RATE
    return speed, at, marks, order, lambda t: float(lay[min(len(lay) - 1, max(0, int(round(t * RATE)) - 1))])


def judge(say, check, path, rate, marks, order, would, shown, drops, how):
    """By the recording alone (path: SBX_REC)."""
    rec = np.fromfile(path, "<i4").reshape(-1, 2) / 2.0 ** 31
    clock = record_clock(path + ".idx", rate); heard = [(float(clock(t)), c) for t, c in slip.ticks(rec[:, 0], rate, 1.0)]
    say("%s, %s, %s: heard %.1f s, %d ticks, %d needle drops all in all, the host moved the clock by %.0f ms" % (PROFILE, "needle that hops (%s)" % NEEDLE if NEEDLE else "needle that never leaves its groove", how, len(rec) / rate, len(heard), drops, clock.moved * 1000))
    good, late = 0, []
    for (top, fall, up, held), (a, b), s in zip(order, marks, shown):
        before, after = slip.apart(heard, would, a - 2.4, a - 0.03), slip.apart(heard, would, b + 1.2, b + CALM - 0.05)
        moved = after[0] - before[0]
        # from when on every tick is where it belongs
        right = [(t, any(abs(k * slip.TICK - would(t) - before[0]) < 0.03 and slip.CODE[k] == c for k in range(max(0, int((would(t) + before[0]) / slip.TICK) - 1), int((would(t) + before[0]) / slip.TICK) + 3))) for t, c in heard if b - 0.6 < t < b + CALM - 0.05]
        since = next((t for i, (t, ok) in enumerate(right) if all(o for _, o in right[i:])), None)
        ok = min(before[1], after[1]) >= 5 and abs(moved) < 0.03
        good += ok; late += [since - b] if ok and since is not None else []
        check(ok or held > 2.0, "%4.1f times back, stands after %.1f s, %sup to speed in %.1f s: the song is %+.3f s from where it would have been%s (ticks %d of %d, %d of %d; on the screen SLIP %s)"
                  % (top, fall, "held for %.1f s, " % held if held else "", up, moved, ", %.2f s after the record runs evenly" % (since - b) if ok and since is not None else "", before[1], before[2], after[1], after[2], "goes on" if s[0] else "rests" if s[1] else "IS OFF"))
    say("RIGHT %d of %d%s" % (good, len(order), "; from the moment the record runs evenly it takes %.2f s, at the most %.2f s" % (float(np.median(late)), max(late)) if late else ""))


def run(ask):
    d, p, name = ask.deck, "/Engine/Deck%d" % ask.deck, "/data/music/spin.wav"
    ask.settings(**{"dvs_deck%d" % d: "auto"})  # the record of any maker
    slip.song(ask.root + name, 330)
    ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file://%s"' % (d, name))
    ask.until('opt("%s/Track/SongLoaded").state && opt("%s/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 1000' % (p, p, d), 90)
    lock, play = os.environ.get("SBX_KEYLOCK") == "1", os.environ.get("SPIN_PLAY") == "1"
    ask.js('tr("%s/Track/KeyLock").state = %s; tr("%s/Speed").value = 0.5; tr("%s/Track/SlipMode").state = %s; tr("%s/Play").state = false' % (p, "true" if lock else "false", p, p, "false" if play else "true", p))
    ask.seek(d, 60); time.sleep(0.4)
    speed, at, marks, order, would = plan()
    ask.record(PROFILE, [(300.0, speed[:int(at * RATE)])], needle=NEEDLE or None)
    ask.js("watch(%d)" % d); ask.start()
    active = lambda: ask.js('[!!(opt("%s/Track/SlipModeActive") || {}).state, !!opt("%s/Track/SlipMode").state]' % (p, p))
    shown = []
    if play:
        ask.at(1.0); ask.js('tr("%s/Play").state = true' % p); ask.at(2.0); ask.js('tr("%s/Track/SlipMode").state = true' % p)
    for a, b in marks:
        ask.at(a + 0.25, 200); shown.append(active())
    ask.at(at - 0.2, 200)
    for _ in range(300):  # the recording is written when the whole record has been heard
        if os.path.exists(ask.root + "/tmp/feel.rec"):
            break
        time.sleep(0.1)
    time.sleep(1.0); rows = ask.js("watchEnd()"); ask.stop(1.0)
    with open(ask.work + "/spin-rows.json", "w") as f:
        json.dump([rows, marks, order], f)
    # A deck that plays by itself is always where it would have been: the song has to have gone back with the hand.
    went = -sum(min(0.0, y[0] - x[0]) for x, y in zip(rows, rows[1:])); hand = -float(np.minimum(speed[:int(at * RATE)], 0).sum()) / RATE; on = sum(1 for s in shown if s[0])
    if not ask.check(went > 0.6 * hand and on >= 0.8 * len(order), "the song went back by %.0f s in all, the hand turned the record back by %.0f s; SLIP went on in %d of %d spins" % (went, hand, on, len(order))):
        return ask.say("INVALID: the deck did not follow this record, so where the song is says nothing")
    judge(ask.say, ask.check, ask.root + "/tmp/feel.rec", ask.input_rate(), marks, order, would, shown, rows[-1][2] - rows[0][2], "Key Lock %s, %s" % ("on" if lock else "off", "PLAY on, SLIP switched on while it runs" if play else "PLAY off"))
