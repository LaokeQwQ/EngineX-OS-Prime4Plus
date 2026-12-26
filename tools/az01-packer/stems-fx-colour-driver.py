#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: #511, the light of a Stems FX pad and its tile, in the real Engine with the board's own
controller file. The panel's own bytes go in, the bytes for its lights come out. Drawing makes every step slow: SFX_NO_DRAW=1 for the whole run, without it
only the pictures are made.

  SFX_PANEL64=1 SFX_DRIVER=$PWD/tools/az01-packer/stems-fx-colour-driver.py bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JP21 NH08 JC11 JP24
A 64-bit board has Engine's own Stems FX: there the same steps only say what the official pads do (and it needs the drive a 32-bit one left in <work-dir>)."""
import os

HERE = os.path.dirname(os.path.abspath(__file__))
head = open(os.path.join(HERE, "custom-pads-driver.py")).read()
exec(compile(head[:head.index("sys.path.insert(0, os.path.join(HERE")].replace("__file__", repr(os.path.join(HERE, "custom-pads-driver.py"))), "custom-pads-driver.py", "exec"), globals())

sys.path.insert(0, os.path.join(HERE, "..", "ui-mod"))
from build_packs import PAD_JOBS  # noqa: E402  custom() looks a job up in it

NAMES = ("Vocal", "Melody", "Bass", "Drums")
OWN = a.board in ("JP24", "RMZ2")


def panel_value(c):
    """The bytes this panel gets for a colour (sendColor in the board's *_Controller_Device.qml)."""
    c = [int(c[i:i + 2], 16) / 255 for i in (1, 3, 5)]
    if a.board == "JP21":
        r, g, b = (min(3, int(v * 4.5)) for v in c)
        return {"n": r << 4 | g << 2 | b}
    return {"s0": tuple(min(127, int(v ** 3.5 * 127)) for v in c)}


WAIT, FULL = panel_value("#74641b"), panel_value("#f4d338")  # QColor("#F4D338").darker(210), and itself
SIMPLE = a.board in ("NH08", "NH08S", "NH10", "JP20")

if not until(lambda: seen[0], bool, 150, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
time.sleep(2)
js("dismiss()")
assert stemmed_deck()
fours = js("Config.device.hardwarePadsCount") <= 4
tiled = js("Config.ui.hasPadsUI")
draws = tiled and os.environ.get("SFX_NO_DRAW") != "1"
plays = lambda: [bool(tr("Stems/%sBackgroundActive" % n)) for n in NAMES]
went = lambda: [bool(tr("Stems/%sFxBackgroundActive" % n)) for n in NAMES] if OWN else js("[1, 2, 3, 4].map(k => root.scStemsFxIsOut(1, k))")


def fx_pad(k):  # the FX pad of part k: a pad of its own, or Shift and the part's
    shift = fours
    if shift:
        note(SHIFT[0], SHIFT[1], 127), time.sleep(0.05)
    note(CH, PAD + k - 1 + (0 if fours else 4), 127), time.sleep(0.15)
    note(CH, PAD + k - 1 + (0 if fours else 4), 0)
    if shift:
        time.sleep(0.05), note(SHIFT[0], SHIFT[1], 0)
    time.sleep(0.5)


def plain_pad(k):
    note(CH, PAD + k - 1, 127), time.sleep(0.15), note(CH, PAD + k - 1, 0), time.sleep(0.5)


def all_on():
    for k in range(1, 5):
        if not plays()[k - 1]:
            plain_pad(k)


def lights_now():
    time.sleep(0.4), lights.read()
    return [lights.pad(n) for n in range(1, 5 if fours else 9)]


def tiles():
    return js("find(o => o.scFxTile !== undefined && shown(o)).map(o => { const l = find(x => x.objectName === 'Deck_Pad_Label' && shown(x), o)[0];"
              " const c = l ? l.parent : null; return [l ? l.text : '', c ? c.scLit : null, c ? String(c.scColor) : ''] })")


def look(what, out, parts=None):
    """`out`: which parts went by their FX pad."""
    v, now = lights_now(), went()
    if OWN:
        say("INFO", what, {"plays": plays(), "out by FX": now, "lights": [x.get("s0") for x in v]})
        return
    check(now == out and (parts is None or plays() == parts), what + ": the parts that are out by their FX pad", [now, plays()])
    if not fours:
        want = [FULL if x else WAIT for x in out]
        check(v[4:] == want, what + ": the FX pads' lights", v[4:])
    if tiled:
        t = [x for x in tiles() if x[0]]
        fx = [x for x in t if x[0].endswith(" FX")]
        if fours:
            check([x[0] for x in fx] == [n + " FX" for n, o in zip(NAMES, out) if o] and all(x[1:] == [True, "#f4d338"] for x in fx), what + ": the tiles", t)
        else:
            check([[x[1], x[2][:5]] for x in fx] == [[o, "#f4d3" if o else "#7464"] for o in out], what + ": the tiles", t)


def shot(name):
    if draws:
        js("shot(%s)" % json.dumps(name))
        until(lambda: js("shots.indexOf(%s) >= 0" % json.dumps(name)), bool, 20)


O, I = False, True
own_mode("STEMS")
off = lights_now()
if not OWN:
    say("INFO", "the setting off: the lights", off)
    check(all(not any(x.values()) or not any(any(v) if isinstance(v, tuple) else v for v in x.values()) for x in off[4:]), "the setting off: pads 5-8 are dark", off[4:])
    ui("stemsFx=1&padsView=1")
    until(lambda: js("[root.scStemsFxOn, globalConfig.scStemsFx]"), lambda v: v == [True, True], 15)
    time.sleep(1.5)
tr("/GUI/PadsViewEnabled", True)
js("(tr('/GUI/ShowBrowseView').state = false, 1)")
play()
seek(0.1)
time.sleep(2)
all_on()
look("all four play", [O] * 4, [I] * 4)
plain = lights_now()[:4]
if not OWN:
    check(plain == off[:4], "the Stems pads keep their lights", plain)
shot("%s-fx-1-all-play" % a.board)



def blinks(press, k):
    """The tiles that light up for a moment at a press. Those of an FX pad and of the plain pad have Engine's one model (a film of a real SC LIVE 4)."""
    js("(probe.lights.blinked = [], 1)")
    press(k)
    return sorted(set(js("probe.lights.blinked")))


if tiled and not OWN:
    js("""(function(){ probe.lights.blinked = []; find(o => o.objectName === 'Deck_Pad_Label' && shown(o)).forEach(function (l) {
        const o = kids(l.parent).find(x => x.objectName === 'Deck_Pad_Color_Identifier') // of a dark tile it is not visible, and find() passes over it
        if (o) o.opacityChanged.connect(function () { if (o.opacity > 0.9) probe.lights.blinked.push(l.text) }) }); return 1 })()""")
    for k in (1, 3):
        name = NAMES[k - 1]
        for press, what, want in ((plain_pad, "its own pad", [name]), (fx_pad, "its FX pad", [name + " FX"])):
            got = [blinks(press, k), blinks(press, k)]  # out, and back
            check(got == [want] * 2 if not fours else all(x and set(x) <= {name, name + " FX"} for x in got), "the %s by %s, out and back: only that pad's tile blinks" % (name, what), got)
    look("everything is back", [O] * 4, [I] * 4)
fx_pad(1)
look("the vocal out by its FX pad", [I, O, O, O], [O, I, I, I])
plain_pad(3)
look("the bass out by its own pad", [I, O, O, O], [O, I, O, I])
shot("%s-fx-2-vocal-fx-bass-plain" % a.board)
if draws:
    time.sleep(1)
    sys.exit(0)
fx_pad(4)
look("the drums too", [I, O, O, I], [O, I, O, O])
own_mode("CUES")
own_mode("STEMS")
look("another pad mode and back", [I, O, O, I], [O, I, O, O])
layer = "/GUI/Decks/DeckLeft/Layer" if js("!!tr('/GUI/Decks/DeckLeft/Layer')") else "/GUI/Decks/Deck/Layer"
if a.board not in ("NH08", "NH10") and js("!!tr('%s') && !!tr('/Engine/Deck3/Play')" % layer):
    was = tr(layer, field="index")
    tr(layer, 1 - was, "index"), time.sleep(1.5)
    say("INFO", "the other layer: its lights", lights_now())
    tr(layer, was, "index"), time.sleep(1.5)
    own_mode("STEMS")
    look("the other layer and back", [I, O, O, I], [O, I, O, O])
plain_pad(1)
look("the plain pad after the FX pad", [O, O, O, I] if not OWN else None, [I, I, O, O])
plain_pad(1)
look("and once more", [O, O, O, I] if not OWN else None, [O, I, O, O])
fx_pad(1)
look("the FX pad after the plain one", [O, O, O, I] if not OWN else None, [I, I, O, O])
fx_pad(4)
look("the FX pad once more", [O] * 4, [I, I, O, I])
fx_pad(2)
if a.board in KNOBS and a.board not in ("JC11", "JC11S"):  # the Stems on the EQ knobs; a PRIME 4's knobs are its mixer hardware's, which is not here
    ui("stemsEqMode=1")  # the screen asks for its settings every two seconds
    until(lambda: js("tr('/Engine/Mixer/Channel1/ChannelStrip/Mode').index"), lambda v: v == 1, 15)
    for cc in (4, 6, 8):
        knob(cc, 64)
    time.sleep(0.5), all_on()
    look("all back", [O] * 4, [I] * 4)
    for v in (50, 30, 10, 0):
        knob(4, v), time.sleep(0.05)
    look("the vocal out by its EQ knob", [O] * 4, [O, I, I, I])
    for v in (10, 40, 64):
        knob(4, v), time.sleep(0.05)
    fx_pad(1)
    look("then by the FX pad", [I, O, O, O], [O, I, I, I])
    for v in (30, 0, 30, 64):
        knob(4, v), time.sleep(0.05)
    look("and brought back by the knob", [O] * 4, [I] * 4)
    ui("stemsEqMode=0"), time.sleep(1)
all_on()
fx_pad(2)
look("the melody out by its FX pad", [O, I, O, O], [I, O, I, I])
js("load('/media/STICK/music/parts-1.wav', 1)")
time.sleep(4)
v = [plays(), went()]
say("INFO", "the same song loaded again: what plays, what is out by an FX pad", v)
if not OWN:
    check(not any(p and w for p, w in zip(*v)), "a song with Stems loaded over it: nothing that plays is said to be out", v)
all_on()
fx_pad(2)
js("load('/media/STICK/music/other.wav', 1)")
v = until(lambda: js("deck(1)"), lambda v: v["loaded"] and not v["stemmed"], 10, 0.1)
time.sleep(1)
say("INFO", "a song without Stems: its lights", [lights_now(), plays(), went()])
if not OWN:
    check(went() == [O] * 4, "a song without Stems: nothing is out by an FX pad", went())
js("load('/media/STICK/music/parts-1.wav', 1)")
until(lambda: js("deck(1)"), lambda v: v["loaded"] and v["stemmed"], 10, 0.1)
time.sleep(1)
look("a new song", [O] * 4 if not OWN else None, [I] * 4 if not OWN else None)
if not OWN:  # the mode Custom
    ui("padModeSlot%d=CUSTOM" % (CUSTOM + 1))
    custom(["STEMFX_VOCAL", "STEM_VOCAL", "STEMFX_BASS", "CUE1"])
    custom_mode()
    play()
    v = lights_now()
    say("INFO", "Custom: FX vocal, vocal, FX bass", v[:3])
    plain_pad(1)
    w = lights_now()
    if SIMPLE:
        check([x.get("n") for x in v[:3]] == [1, 127, 1] and [x.get("n") for x in w[:3]] == [127, 1, 1], "Custom, one colour: an FX pad is dim while it waits, bright while its part is out", [v[:3], w[:3]])
    else:
        check([v[0], v[2]] == [WAIT, WAIT] and [w[0], w[2]] == [FULL, WAIT] and w[1] != v[1], "Custom: the FX pads have the same two lights", [v[:3], w[:3]])
    plain_pad(2)
    w = lights_now()
    check(w[:3] == v[:3], "Custom: the plain pad brings it back", w[:3])
    plain_pad(1)
    button(0)
    own_mode("STEMS")
    look("from Custom to the Stems mode", [I, O, O, O])
    ui("stemsFx=0")
    until(lambda: js("[root.scStemsFxOn, globalConfig.scStemsFx]"), lambda v: v == [False, False], 15)
    all_on()
    v = lights_now()
    check(v == off and js("[1, 2, 3, 4].map(k => root.scStemsFxIsOut(1, k))") == [O] * 4, "the setting off again: every light as before", v)
sys.exit(1 if any(x.startswith("FAIL") for x in open(a.out + "/results.txt")) else 0)
