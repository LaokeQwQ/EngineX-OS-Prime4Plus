"""The numbers in the header of a deck that follows its record (#537), read off the screen of the real Engine.

    SBX_ASK=tools/az01-packer/dvs-tempo-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

A song of 120 BPM, a turntable with wow and flutter whose pitch slider moves while it plays, a scratch, a stop. The header must say what is heard, rest while
the record is scratched or stopped, and go back to Engine's own number at once when the record is gone or DVS goes off. How fast the deck runs is measured
against another deck at 0 %. A record that runs out takes the number along, down to 0.00 (#333).
"""
import time

import numpy as np
from dvs_ask import BESIDE, RATE, ramp, steady, turning


def watch(ask, d, until, every=0.15):
    """Every text the header shows until the record has run that long: [(second, BPM, %)]."""
    out = []
    while ask.heard() < until:
        s = ask.js("header(%d)" % d)
        out.append((round(ask.heard(), 2), s[0], s[1]))
        time.sleep(every)
    return out


def close(row, speed, tol):
    try:
        return abs(float(row[1]) / (120.0 * speed) - 1) < tol and abs(float(row[2].rstrip("%")) - (speed - 1) * 100) < tol * 100 + 0.006
    except (TypeError, ValueError):
        return False


def run(ask):
    d = ask.deck
    o = ask.other = 2 if d != 2 else 1
    ask.song(d, 120); ask.song(o, 126)
    ask.js('tr("/Engine/Deck%d/Speed").value = 0.875' % d)  # its own fader stands somewhere else: that is not what is heard
    time.sleep(0.5)
    own = ask.js("header(%d)" % d)
    ask.say("Engine's own numbers, fader at +6 %:", own)
    ask.seek(d, 10)
    ask.js('tr("/Engine/Deck%d/Play").state = true' % o)
    t = np.arange(int(2.0 * RATE)) / RATE
    ask.record("serato_2a", [(60, np.concatenate([
        turning(1.0, 6), ramp(1.0, 1.04, 0.8), turning(1.04, 8.2), ramp(1.04, 0.975, 0.8), turning(0.975, 6.2),  # 0, 6 .. 15 .. 22 s
        2.5 * np.sin(2 * np.pi * 2.5 * t), ramp(0, 0, 1.0), ramp(0, 0.975, 0.06), turning(0.975, 4.94), steady(0, 7)]))])  # 22 .. 24 scratch, 25 again, 30 stop
    ask.start()
    ask.at(4)
    a = watch(ask, d, 5.8)
    ask.check(all(close(r, 1.0, 0.0008) for r in a), "record at 0 %%: %s" % a[-1:])
    ask.at(7.4)
    b = watch(ask, d, 8.2)
    ask.check(close(b[0], 1.04, 0.004), "0.6 s after the slider went to +4 %%: %s" % b[:1])
    ask.at(10)
    x, y = ask.js("[look(%d), look(%d)]" % (d, o))
    c = watch(ask, d, 14.8)
    x2, y2 = ask.js("[look(%d), look(%d)]" % (d, o))
    heard = (x2["pos"] - x["pos"]) / (y2["pos"] - y["pos"]) * (BESIDE if ask.beside else 1.0)  # with SBX_BESIDE the other deck follows a record too
    ask.check(all(close(r, 1.04, 0.0008) for r in c) and abs(heard - 1.04) < 0.012, "settled at +4 %%: %s, the deck runs %.4f times" % (c[-1:], heard))
    ask.check(len({r[1:] for r in c}) <= 2, "still for 5 s: %s" % sorted({r[1:] for r in c}))
    ask.at(18.5)
    e = watch(ask, d, 21.8)
    ask.check(all(close(r, 0.975, 0.0008) for r in e), "at -2.5 %%: %s" % e[-1:])
    f = watch(ask, d, 25.0, 0.05)
    ask.check(len({r[1:] for r in f}) <= 2 and all(close(r, 0.975, 0.0015) for r in f), "scratched and held: %s" % sorted({r[1:] for r in f}))
    ask.at(27)
    g = watch(ask, d, 29.8)
    ask.check(all(close(r, 0.975, 0.0015) for r in g), "let go: %s" % g[-1:])
    h = watch(ask, d, 36.9, 0.05)
    back = [r for r in h if [r[1], r[2]] == own]
    ask.check(back and h[-1][1:] == tuple(own) and 31.8 < back[0][0] < 36.9, "stopped at 30 s; Engine's own numbers again at %s: %s" % (back[0][0] if back else "never", h[-1]))
    ask.stop()
    out = 6.0  # s until it stands: the motor is switched off
    ask.record("serato_2a", [(60, np.concatenate([turning(1.0, 5), np.linspace(1.0, 0.0, int(out * RATE)), steady(0, 6)]))]); ask.start(); ask.at(4.5)
    k = watch(ask, d, 5 + out + 1.2, 0.05)
    bpm = [(r[0], float(r[1])) for r in k]
    off = [(b, t) for t, b in bpm if not -8 < b - 120 * min(1.0, max(0.0, 1 - (t - 5) / out)) < 1.3 / out * 120 + 3]  # a busy host reads the screen three times a second
    ask.check(not off, "the record runs out in %.0f s, and the number with it: %s%s" % (out, ", ".join("%.0f" % b for _, b in bpm[::12]), "; off: %s" % off[:4] if off else ""))
    ask.check(all(b <= a + 0.6 for (_, a), (_, b) in zip(bpm, bpm[1:])) and k[-1][1:] == ("0.00", "-100.00%"), "it only falls, and the record that stands says %s" % (k[-1][1:],))
    ask.at(5 + out + 5)
    m = ask.js("header(%d)" % d)
    ask.check(m == own, "2 s later the deck is the DJ's again, with its own number: %s" % m)
    ask.stop()
    ask.record("serato_2a", [(60, steady(1.03, 20))]); ask.start(); ask.at(3)
    i = ask.js("header(%d)" % d)
    ask.settings(**{"dvs_deck%d" % d: "off"})
    j = ask.js("header(%d)" % d)
    ask.check(close([0] + i, 1.03, 0.005), "a record at +3 %%: %s" % i)
    ask.check(j == own, "DVS off: %s" % j)
    ask.stop(0.5)
    ask.settings(**{"dvs_deck%d" % d: "serato"})
