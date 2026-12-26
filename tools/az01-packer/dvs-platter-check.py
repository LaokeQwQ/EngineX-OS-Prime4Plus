"""What the motor platters of a SYSTEM ONE do while a record steers its deck (#333).

    enginex-run sandbox -- env SBX_BOARD=RMZ2 SBX_ASK=$PWD/tools/az01-packer/dvs-platter-check.py SBX_NO_DRAW=1 bash tools/az01-packer/dvs-sandbox.sh <work dir> serato_2a

There the official software goes where the platter goes, always. A deck with DVS has two that want to move it: the record must win, evenly, whatever the platter
does and whoever pressed PLAY; and when the needle is up the platter has its deck again. Both decks, each with its own record; the bench's motors start and stop
as Engine tells the front panel (dvs_ask.py). SYNC there is the motor's speed, so it does nothing in a bench without platters: two decks that play by them, and SYNC
on the second one.
"""
import threading
import time

import numpy as np

from dvs_ask import SECOND, steady


def way(ask, seconds):
    """How fast both decks go, and the furthest that each was off an even way, in s: many looks, against the sound the unit has heard."""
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
    heard = np.interp(rows[:, 0], clock[:, 0], clock[:, 1])
    out = []
    for d in (1, 2):
        line = np.polyfit(heard, rows[:, d], 1)
        out.append((float(line[0]), float(np.abs(rows[:, d] - np.polyval(line, heard)).max())))
    return out


def sync(ask, deck, motor):
    """120 and 128 beats a minute, both decks by their platters: SYNC slows the second motor, and the beats fall together."""
    beat = "(function () { return [1, 2].map(d => ms(d, 'TrackPosition') / 60000 * [120, 128][d - 1] % 1) })()"
    apart = lambda: (lambda b: abs((b[1] - b[0] + 0.5) % 1 - 0.5))(ask.js(beat))
    for d in (1, 2):
        ask.seek(d, 60); deck(d, "Play", True); time.sleep(0.4)
    time.sleep(1.5)
    ask.js('press("/Engine/Deck2/Sync")'); time.sleep(4.0)
    off = float(np.median([apart() for _ in range(9)]))
    ask.check(abs(motor()[1] - 120 / 128) < 0.011 and abs(ask.rate(2) - 120 / 128) < 0.015 and off < 0.04, "SYNC on deck 2: its motor goes %.2f times as fast, deck 1's %.2f, and the beats are %.3f of a beat apart" % (motor()[1], motor()[0], off))
    ask.js('press("/Engine/Deck2/UnSync"); tr("/Engine/Deck2/Speed").value = 0.5')
    for d in (1, 2):
        deck(d, "Play", False)
    time.sleep(1.5)


def run(ask):
    ask.song(1, 120, 400); ask.song(2, 128, 400)
    deck = lambda d, what, on: ask.js('tr("/Engine/Deck%d/%s").state = %s' % (d, what, "true" if on else "false"))
    motor = lambda: [round(float(v) * 1.8, 2) for v in ask.unit[:2]]
    # Without DVS, or the rest would prove nothing: the deck is the platter's.
    ask.settings()
    for d in (1, 2):
        ask.seek(d, 60); deck(d, "Play", True); time.sleep(1.5)
        ask.check(abs(ask.rate(d) - 1.0) < 0.02 and motor()[d - 1] == 1.0, "no DVS, deck %d: PLAY starts the motor, and the deck goes with its platter: %s" % (d, motor()))
        ask.platter(d, -0.5); time.sleep(0.6)
        ask.check(abs(ask.rate(d) + 0.5) < 0.02, "    a hand turns it back at half speed, the deck as well")
        ask.platter(d, None); deck(d, "Play", False); time.sleep(1.0)
    sync(ask, deck, motor)
    ask.settings(dvs_deck1="serato", dvs_deck2="traktor")
    ask.record("serato_2a", [(60.0, steady(1.0, 170))]); ask.record("traktor_b", [(60.0, steady(0.9, 170))], SECOND)
    ask.start(); ask.at(4.0)
    rest = way(ask, 4.0)

    def both(what):
        got = way(ask, 4.0)
        for d, want in ((1, 1.0), (2, 0.9)):
            speed, off = got[d - 1]
            ask.check(abs(speed - want) < 0.006 and off < max(0.012, 1.8 * rest[d - 1][1]), "%-62s deck %d goes %.4f with its record, never more than %.1f ms off an even way; platters %s" % (what, d, speed, off * 1000, motor()))
    both("the platters stand")
    for speed in (0.2, -2.0):
        for d in (1, 2):
            ask.platter(d, speed)
        time.sleep(0.3); both("hands turn both platters at %.1f" % speed)
    on = threading.Event()

    def scratch():  # to and fro, as fast as a hand can
        while not on.is_set():
            for d in (1, 2):
                ask.platter(d, 4.0 * np.sin(2 * np.pi * 3.0 * time.time() + d))
            time.sleep(0.01)
    hand = threading.Thread(target=scratch); hand.start()
    both("hands scratch on both platters"); on.set(); hand.join()
    for d in (1, 2):
        ask.platter(d, None); deck(d, "Play", True)
    time.sleep(1.0); both("PLAY was pressed on both decks, the motors turn")
    for d in (1, 2):
        deck(d, "ExternalPlatterMotorOn", False)
    time.sleep(1.0); both("and the MOTOR button")
    for d in (1, 2):
        deck(d, "ExternalPlatterMotorOn", True)
    time.sleep(1.0); both("and once more")
    ask.stop()
    a = [ask.rate(d, 2.0) for d in (1, 2)]
    ask.check(max(map(abs, a)) < 0.001 and motor() == [0, 0], "the needles are up: both decks stand (%.3f, %.3f), and so do the motors %s" % (*a, motor()))
    for d in (1, 2):
        deck(d, "Play", True); time.sleep(1.5)
        ask.check(abs(ask.rate(d) - 1.0) < 0.02, "deck %d is its platter's again: PLAY, and it goes with it" % d)
    # A record starts on a deck that plays by its platter.
    ask.record("serato_2a", [(60.0, steady(0.8, 60))]); ask.record("traktor_b", [(60.0, steady(-1.0, 60))], SECOND)
    ask.start(); ask.at(3.0)
    got = way(ask, 4.0)
    ask.check(abs(got[0][0] - 0.8) < 0.006 and abs(got[1][0] + 1.0) < 0.006, "records start while both decks play by their platters: they go %.4f and %.4f now, as the records do" % (got[0][0], got[1][0]))
    ask.stop()
