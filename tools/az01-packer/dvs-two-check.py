#!/usr/bin/env python3
"""Two turntables at once on a unit with one line input: AUX and the two microphone inputs (#333).

    enginex-run sandbox -- env SBX_BOARD=JP21 SBX_ASK=$PWD/tools/az01-packer/dvs-two-check.py SBX_NO_DRAW=1 SBX_LEVELS=/tmp/levels bash tools/az01-packer/dvs-sandbox.sh <work dir> serato_2a

A Serato record on AUX moves Deck 1, a Traktor record on MIC 1 / MIC 2 moves Deck 2. Each does something else in every few seconds: another speed, standing,
backwards, a needle that is lifted and put down elsewhere, the end of the record, something that is no record. Both decks are asked in the same moment. Before
that the same two records turn with DVS off and the microphones on, so that it is known that they would be heard; and with DVS on, the channel faders down,
nothing at all may reach any socket, in any period from the switch on until DVS is off again and the records have stopped.
"""
import os
import threading
import time

import numpy as np

from dvs_ask import SECOND, UP, ramp, steady, turning

AUX, MIC = "serato_2a", "traktor_b"
# seconds, what Deck 1's record does, what Deck 2's does
PLAN = [(7, 1.0, 1.0), (4, 1.08, 0.92), (4, 0.0, 1.0), (4, -1.0, 1.0), (4, 1.0, -2.0), (4, 1.0, 0.0), (4, 0.5, 1.33), (4, 4.0, 1.0), (4, 1.0, 1.0)]


def speeds(which):
    """One record's speed over the whole plan, a tenth of a second from one to the next."""
    out, was = [], PLAN[0][which]
    for row in PLAN:
        out += [ramp(was, row[which], 0.1), steady(row[which], row[0] - 0.1)]
        was = row[which]
    return np.concatenate(out)


def both(ask):
    return ask.js("[look(1), look(2)]")


def rates(ask, seconds):
    """How fast the two decks go: the slope through many looks, against the sound the unit has heard and not the clock, for a busy host's sound card is late."""
    clock, over = [], threading.Event()

    def listen():
        while not over.is_set():
            clock.append((time.time(), ask.heard())); time.sleep(0.004)
    listener = threading.Thread(target=listen); listener.start()
    ask.js("pair = []")
    ask.at(ask.heard() + seconds)
    rows = np.array(ask.js("pairEnd()"), float) / 1000
    over.set(); listener.join()
    clock = np.array(clock)
    if len(rows) < 8:
        raise RuntimeError("only %d looks in %.1f s: the host is too busy" % (len(rows), seconds))
    heard = np.interp(rows[:, 0], clock[:, 0], clock[:, 1])  # the unit's page and this script have the same clock
    return [float(np.polyfit(heard, rows[:, d], 1)[0]) for d in (1, 2)]


def levels(ask, since, until=1e9):
    """The greatest sample of every output channel while the unit heard this part of the record, and how many periods that were."""
    with open(ask.root + "/tmp/levels", "rb") as f:
        f.seek(ask.levels_from)
        raw = np.frombuffer(f.read(), "<f4")
    row = raw[:len(raw) // 10 * 10].reshape(-1, 10)
    row = row[(row[:, 1] > 0) & (row[:, 0] >= since) & (row[:, 0] <= until)]
    return row[:, 2:].max(axis=0) if len(row) else np.zeros(8), len(row)


def microphones(ask, on):
    """Both microphones and AUX as loud as a DJ has them, everywhere they can go."""
    names = ask.js("""(function () {
        const said = [], put = (p, k, v) => { const t = opt(p); if (t) { t[k] = v; said.push(p + "." + k + "=" + t[k]) } }
        for (const m of ["Mic1", "Mic2", "AuxMic2", "Aux"]) { put("/Engine/Mixer/" + m + "/Active", "state", %s); put("/Engine/Mixer/" + m + "/Volume/Level", "value", 0.9) }
        for (const m of ["Aux", "Mic2"]) put("/Engine/Mixer/AuxMic2/" + m + "/Level", "value", 0.9)
        for (const p of ["MicToBooth", "MicToHeadphones", "MicToSpeakers"]) put("/Client/Preferences/" + p, "state", %s)
        put("/Engine/Mixer/Master/Volume/Level", "value", 0.9)
        return said })()""" % (("true" if on else "false",) * 2))
    ask.say("     " + "; ".join(names))


def faders(ask, level):
    """The two songs must not be taken for the records: they play as well, because the records move them."""
    ask.js("for (let c = 1; c <= 4; c++) { const t = opt('/Engine/Mixer/Channel' + c + '/Volume/Level'); if (t) t.value = %s }" % level)
    time.sleep(0.5)


SILENT = 1e-8  # a millionth of the last bit a listener could hear; Engine itself leaves the last of 32 bits standing


def turn_both(ask, first, second, a=30.0, b=30.0):
    ask.levels_from = os.path.getsize(ask.root + "/tmp/levels") // 40 * 40 if os.environ.get("SBX_LEVELS") else 0
    ask.record(AUX, [(a, first)])
    ask.record(MIC, [(b, second)], SECOND)


def leaks(ask):
    if not os.environ.get("SBX_LEVELS"):
        return
    selector = '(function () { const t = opt("/Engine/Mixer/AuxMic2/InputSelect"); if (t) t.index = %d; return t ? t.index : -1 })()'
    microphones(ask, True)
    faders(ask, 0)
    for index, word in ((0, "MIC 2"), (1, "AUX")):
        if ask.js(selector % index) == -1 and index:
            break
        turn_both(ask, steady(1.0, 120), steady(1.0, 120))
        ask.settings()
        ask.start(); ask.at(4.0)
        on, n = levels(ask, 2.0, 4.0)
        ask.check(on.max() > 0.01, "DVS off, the switch at %s: the records are heard, or this test would prove nothing: %s in %d periods" % (word, np.round(on, 4).tolist(), n))
        ask.settings(dvs_deck1="serato", dvs_deck2="traktor")
        ask.at(ask.heard() + 1.0)
        t = ask.heard(); ask.at(t + 12.0)
        on, n = levels(ask, t)
        ask.check(on.max() < SILENT and n > 100, "DVS on, the switch at %s: not one sample at any of the eight sockets in %d periods: %s" % (word, n, on.tolist()))
        s = ask.js("[fresh[1], fresh[2]]")
        ask.check(all(x and x["locked"] for x in s), "and both records are read meanwhile: %s" % [(x or {}).get("profile") for x in s])
        # Off with both platters turning: nothing may be heard until they stand.
        ask.settings()
        t2 = ask.heard(); ask.at(t2 + 5.0)
        on, n = levels(ask, t)
        ask.check(on.max() < SILENT, "DVS off again while they turn: still nothing, %d periods: %s" % (n, on.tolist()))
        ask.stop()
    ask.js(selector % 0)
    microphones(ask, False)
    faders(ask, 1)


def run(ask):
    ask.song(1, 120); ask.song(2, 128)
    leaks(ask)
    ask.settings(dvs_deck1="serato", dvs_deck2="traktor")
    ask.seek(1, 60); ask.seek(2, 60)
    # Each deck and its own record, all the time.
    turn_both(ask, speeds(1), speeds(2))
    ask.start()
    t = 0.0
    for seconds, one, two in PLAN:
        ask.at(t + (4.0 if t == 0.0 else 1.0))  # at first the host has a lot to do at once
        got = rates(ask, 2.6)
        for d, want in ((1, one), (2, two)):
            ask.check(abs(got[d - 1] - want) < 0.02 * max(1.0, abs(want)), "%4.0f s: deck %d goes %.3f, its record %.2f; the other record goes %.2f" % (t, d, got[d - 1], want, two if d == 1 else one))
        t += seconds
    ask.stop()
    # A needle that is put down elsewhere on one record: that deck goes there, the other one does not notice. Then the other way round, and a record that ends.
    ask.record(AUX, [(30.0, turning(1.0, 5.0)), (UP, 1.0), (75.0, turning(1.0, 6.0)), (UP, 12.0)])
    ask.record(MIC, [(30.0, turning(1.0, 12.0)), (UP, 1.0), (100.0, turning(1.0, 11.0))], SECOND)
    ask.start()
    ask.at(3.0); went = rates(ask, 5.0)[1]; since = ask.heard(); after = both(ask); now = ask.heard()
    ask.check(-0.5 < after[0]["pos"] / 1000 - (75.0 - 10.0 + since - 6.0) < now - since + 0.5, "Deck 1's needle is put down at 75 s of the record: the song stands at %.2f s, the record %.2f to %.2f s after that" % (after[0]["pos"] / 1000, since - 6.0, now - 6.0))
    ask.check(abs(went - 1.0) < 0.012, "Deck 2 went on evenly meanwhile: %.3f" % went)
    ask.at(15.5); since = ask.heard(); after = both(ask); now = ask.heard(); got = rates(ask, 1.5)
    ask.check(-0.5 < after[1]["pos"] / 1000 - (100.0 - 10.0 + since - 13.0) < now - since + 0.5, "Deck 2's needle is put down at 100 s of its record: %.2f s, the record %.2f to %.2f s after that" % (after[1]["pos"] / 1000, since - 13.0, now - 13.0))
    ask.check(abs(got[0]) < 0.01 and abs(got[1] - 1.0) < 0.012, "Deck 1's record is over, its deck stands (%.3f), Deck 2 goes on (%.3f)" % tuple(got))
    ask.stop()
    s = ask.js("[fresh[1], fresh[2]]")
    ask.say("     at the end: %s" % s)
