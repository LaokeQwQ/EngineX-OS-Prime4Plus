#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh, SFX_DRIVER, SFX_TRACE=1), never shipped. #506: the CUE buttons of the PRIME 4 and PRIME 4+ (JC11, JC11S).

CUE stands in two places there: in Engine, which lights the button and sends the decks to the headphones, and in the mixer hardware, which sends the channels
on LINE there by itself. A button is heard by both and turns both over (controller-seq-fixture.c does what the hardware's own program does). Whatever else turns
one of them over leaves the light the wrong way round for a channel on LINE. After each step here both have to say the same, and so has the light.
"""
import os
import time

HERE = os.path.dirname(os.path.abspath(__file__))
src = open(HERE + "/stem-fx-driver.py").read()
exec(compile(src[:src.index("if not until(lambda: seen[0], bool, 150, 1):")], "stem-fx-driver.py", "exec"), globals())


def box(path):
    return urllib.request.urlopen("http://127.0.0.1:8098" + path, timeout=5).read().decode()


def chip():
    v = int(box("/cue"))
    return [v >> k & 1 for k in range(4)]


def engine():
    return js("[1, 2, 3, 4].map(n => tr('/Engine/Mixer/Channel' + n + '/PFL').state ? 1 : 0)")


def trace():
    return open(a.root + "/tmp/ctlseq-trace.log", errors="replace").read().splitlines()


def lights():
    """How bright each CUE button is, as the panel was told last (F0 00 02 0B 7F 08 03 00 05 <channel> 0D <red green blue> F7)."""
    last = [None] * 4
    for l in trace():
        b = l.split()
        if b[1:2] == ["OUT"] and b[2:11] == "F0 00 02 0B 7F 08 03 00 05".split() and b[12:13] == ["0D"] and int(b[11], 16) < 4:
            last[int(b[11], 16)] = sum(int(v, 16) for v in b[13:16])
    return last


shown = {}  # (channel, CUE on) -> how bright


# the hardware has CH3's and CH4's CUE from before Engine started: Engine started anew, the unit did not
end = time.time() + 60
while time.time() < end:
    try:
        box("/cue?set=12")
        break
    except OSError:
        time.sleep(0.1)
if not until(lambda: seen[0], bool, 200, 1):
    say("FAIL", "Engine's UI did not come up")
    raise SystemExit(1)
time.sleep(6)
js("dismiss()")


def together(what, wait=1.5):
    time.sleep(wait)
    e, c = engine(), chip()
    for n, v in enumerate(lights()):
        if v is not None:
            shown.setdefault((n + 1, e[n]), set()).add(v)
    return check(e == c, what, "Engine %s, mixer hardware %s" % (e, c))


SHIFT = panel[0], panel[2]
strip = lambda n: js("(function () { const t = tr('/Engine/Mixer/Channel%d/ChannelStrip/Mode'); return t ? t.state : null })()" % n)
cue = lambda n: box("/press?ch=%d&note=13&ms=60" % (n - 1))
together("Engine has started anew, the hardware has CH3 and CH4 in the headphones")
for n in (1, 2, 3, 4):
    before = engine()
    cue(n)
    together("CUE %d pressed" % n)
    check(engine()[n - 1] != before[n - 1], "and Engine's CUE has turned over")
for l in trace()[-14:]:
    say("INFO", "what goes over the wires", l[:150])
for n in (3, 4):
    before = engine()
    mode = strip(n)
    box("/note?ch=%d&note=%d&vel=127" % SHIFT)
    cue(n)
    box("/note?ch=%d&note=%d&vel=0" % SHIFT)
    together("Shift + CUE %d pressed" % n)
    say("INFO", "Shift + CUE %d" % n, "Stems levels %s -> %s, Engine's CUE %s -> %s" % (mode, strip(n), before, engine()))
    if mode is not None:
        check(engine() == before, "and CUE %d is as it was: Shift + CUE is for the Stems levels here" % n)
box("/press?ch=15&note=24&ms=0")
box("/note?ch=15&note=24&vel=127")
together("CH4 to LINE")
cue(4)
together("CUE 4 pressed on LINE")
js("(tr('/Engine/Mixer/Channel4/PFL').state = !tr('/Engine/Mixer/Channel4/PFL').state, 1)")
together("Engine turns CUE 4 over by itself")
box("/note?ch=15&note=24&vel=0")
together("CH4 back to USB")
say("INFO", "Engine may choose CUE by itself (preference)", js("tr('/Client/Preferences/EnableAutoPFLSelect') ? tr('/Client/Preferences/EnableAutoPFLSelect').state : 'not there'"))
box("/way?set=1")  # as with DVS on a second deck: the hardware works as a sound card, and does not tell of a CUE pressed on USB
box("/note?ch=%d&note=%d&vel=127" % SHIFT)
cue(4)
box("/note?ch=%d&note=%d&vel=0" % SHIFT)
time.sleep(1)
# on USB nobody hears the hardware's CUE, and it does not tell; it counts from the moment the switch goes to LINE
say("INFO", "with DVS on, Shift + CUE 4 on USB", "Engine %s, mixer hardware %s" % (engine(), chip()))
box("/note?ch=15&note=24&vel=127")
together("with DVS on: Shift + CUE 4, then CH4 to LINE", 0.6)
box("/way?set=2")
js("(tr('/Client/Preferences/CueSolo').state = true, 1)")
time.sleep(1)
for n in (1, 3, 4, 4, 2):
    cue(n)
    together("Cue Solo: CUE %d pressed" % n)
for _ in range(9):  # a DJ who drums on it
    cue(4)
    cue(3)
together("pressed many times", 3)
check(all(len(v) == 1 for v in shown.values()) and all(min(shown[n, 1]) > max(shown[n, 0]) for n in range(1, 5) if (n, 0) in shown and (n, 1) in shown),
      "the light is Engine's CUE each time, bright and dark", shown)
print("%d failure(s)" % failures)
raise SystemExit(1 if failures else 0)
