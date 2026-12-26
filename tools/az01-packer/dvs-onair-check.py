"""#585, for dvs-sandbox.sh (SBX_ASK): On Air Mode in the real Engine. At which place of the channel fader does the platter take the deck's colour, with the official curve, and
what else looks at the same level?

    SBX_BOARD=JC11|JC11S|JP24|JP07 SBX_NO_DRAW=1 SBX_ASK=.../dvs-onair-check.py enginex-run sandbox -- bash tools/az01-packer/dvs-sandbox.sh <work dir> serato_2a

ONAIR_STOCK=1 with SBX_HOOK_OFF=on-air: the official software, 41 % of the way. A player has no fader of its own, the mixer tells it the level (ExternalMixerVolume): an X1850 with
firmware 1.7 sends what its fader's curve and the crossfader leave, in hundredths and cut off. Its CONTOUR knob has 17 curves; LEVELS is the one that Engine has, too."""
import os
import time

STOCK = os.environ.get("ONAIR_STOCK") == "1"
PLAYER = os.environ.get("SBX_BOARD", "JC11") in ("JP07", "JP08", "JP13", "JP14")
MODE = "/Client/Preferences/Profile/Application/OnAirMode"
LEVELS = {0.05: 0.0, 0.1: 0.0, 0.15: 0.0, 0.2: 0.0, 0.21: 0.01, 0.25: 0.02, 0.3: 0.03, 0.35: 0.06, 0.4: 0.09, 0.41: 0.1, 0.5: 0.19, 0.8: 0.65, 1.0: 1.0}  # what an X1850 sends


def run(ask):
    deck = ask.deck
    channel, jog = "/Engine/Mixer/Channel%d/" % deck, "/Engine/Deck%d/JogColor" % deck
    value = lambda path: float(ask.js('opt("%s").value' % path))
    put = lambda path, v: ask.js('(opt("%s").value = %f, 1)' % (path, v))
    colour = lambda: ask.js('String(opt("%s").color)' % jog)
    said = "/Engine/Deck%d/ExternalMixerVolume" % deck
    level = lambda: value(said)

    def fader(way):
        if PLAYER:
            put(said, LEVELS.get(way, 0.0))
        else:
            put(channel + "Volume/Level", round(way * 127) / 127)
        time.sleep(0.08)

    def side(left, right):
        ask.js('(opt("%sCrossfader/SendLeft").state = %s, opt("%sCrossfader/SendRight").state = %s, 1)' % (channel, left, channel, right))

    def crossfader(at):
        put("/Engine/Mixer/CrossfaderPosition", at)
        time.sleep(0.15)

    ask.js('(opt("%s").state = false, 1)' % MODE)
    fader(1.0)
    deck_colour = colour()
    fader(0.0)
    time.sleep(0.2)
    ask.check(colour() == deck_colour, "mode off: the platter keeps the deck's colour with the fader closed")
    ask.js('(opt("%s").state = true, 1)' % MODE)
    time.sleep(0.3)
    grey = colour()
    ask.check(grey != deck_colour, "mode on, fader closed: grey (%s, the deck is %s)" % (grey, deck_colour))
    if not PLAYER:
        side("false", "false")
        crossfader(0.5)
    first, rows = None, []
    ways = sorted(LEVELS) if PLAYER else [i / 20 for i in range(1, 21)]
    for way in ways:
        fader(way)
        lit = colour() == deck_colour
        rows.append("%d %%: %.4f %s" % (way * 100, level(), "colour" if lit else "grey"))
        if lit and first is None:
            first = way
        if first is not None and not lit:
            ask.check(False, "grey again at %d %%" % (way * 100))
    ask.say("fader's way, level, platter:", "; ".join(rows))
    want = (0.4, 0.45) if STOCK else (0.2, 0.21)
    ask.check(first is not None and want[0] <= first <= want[1], "the platter takes the deck's colour at %s %% of the way (%s)" % (first and round(first * 100), "official: 40 to 45" if STOCK else "20 or 21"))
    if not PLAYER:
        lo, hi = 0, 127
        while hi - lo > 1:
            m = (lo + hi) // 2
            fader(m / 127)
            lo, hi = (lo, m) if colour() == deck_colour else (m, hi)
        fader(hi / 127)
        ask.check(hi == (52 if STOCK else 25), "exactly: from step %d of 127 on, %.1f %% of the way, level %.4f" % (hi, hi / 1.27, level()))
        fader(1.0)
        for at in (0.0, 0.5, 1.0):
            crossfader(at)
            ask.check(colour() == deck_colour, "without a side the crossfader does not matter (%d %%)" % (at * 100))
        for name, state, away in (("left", ("true", "false"), 1.0), ("right", ("false", "true"), 0.0)):
            side(*state)
            for at, lit in ((1.0 - away, True), (0.5, True), (away, False)):
                crossfader(at)
                ask.check((colour() == deck_colour) == lit, "on the %s side, crossfader at %d %%: %s" % (name, at * 100, "colour" if lit else "grey"))
        side("false", "false")
        crossfader(0.5)
        # What a unit beside it, a light or a tracklist is told of is the place of the fader and the level: neither is ours.
        fader(0.2)
        ask.check(abs(level() - 0.0085) < 0.0002, "the level that others are told is the official one (%.5f at 20 %%)" % level())
    fader(0.0)
    ask.check(colour() == grey, "fader closed again: grey")
    ask.js('(opt("%s").state = false, 1)' % MODE)
    time.sleep(0.3)
    ask.check(colour() == deck_colour, "mode off again: the deck's colour")
