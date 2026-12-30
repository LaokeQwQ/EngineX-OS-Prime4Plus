#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: the pad mode "Custom" (#573) against each job's own pad mode.

The panel's own bytes go in (controller-seq-fixture.c), the board's own controller file and the real Engine handle them. Every job is pressed twice in the
same situation, without and with Shift: on a pad of the job's own mode, and on the same pad in Custom. What the deck was told (every change of a command or a
state of the deck, in order) and what that pad's light was sent have to be the same. Then: the second page, a pad held while the mode, the layer or the song
changes, other pads for the right deck, a change of the setting while the mode is on, and the way out by every mode button.

  SFX_NO_DRAW=1 SFX_PANEL64=1 SFX_DRIVER=$PWD/tools/az01-packer/custom-pads-driver.py bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> NH08 JP21 RMZ2 JP24
Take SFX_NO_DRAW=1: drawing makes every step slow. CUSTOM_PADS_SCREEN=1, without it, only looks at what the screen says. The 64-bit boards need the drive a 32-bit one has left in <work-dir>. About two minutes for a board."""
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
head = open(os.path.join(HERE, "stem-fx-driver.py")).read()  # the probe, PASS and FAIL
exec(compile(head[:head.index("if not until(lambda: seen[0], bool, 150, 1):")], "stem-fx-driver.py", "exec"), globals())

# MIDI channel of the left deck, note of pad 1, Shift (channel, note), the pad mode buttons (the board's *_Controller_Assignments.qml).
CH, PAD, SHIFT, MODES = {
    "JP07": (0, 32, (0, 26), (27, 30, 28, 29)), "JP13": (0, 32, (0, 26), (27, 30, 28, 29)), "JP11": (2, 15, (15, 8), (11, 12, 13)), "JP11S": (2, 15, (15, 8), (11, 12, 13)),
    "NH08": (2, 15, (2, 28), (11, 12, 14, 13)), "NH08S": (2, 15, (2, 28), (11, 12, 14, 13)), "NH10": (2, 15, (2, 28), (11, 12, 14, 13)), "JP20": (2, 15, (2, 28), (11, 12, 13)),
    "JP21": (4, 15, (4, 28), (11, 12, 13, 14)), "JC11": (4, 15, (4, 28), (11, 12, 13, 14)), "JC11S": (4, 15, (4, 28), (11, 12, 13, 14)), "JC16": (2, 15, (2, 28), (11, 12, 13, 14)),
    "RMZ2": (4, 0x39, (4, 0x5D), (0x2A, 0x2C, 0x2F, 0x2D)), "JP24": (4, 57, (4, 0x5D), (42, 43, 44, 45)),
}[a.board]
CUSTOM = len(MODES) - 1  # the last pad mode button has the mode
TRACE = a.root + "/tmp/ctlseq-trace.log"
PANEL = "http://127.0.0.1:8098"


def midi(path):
    return urllib.request.urlopen(PANEL + path, timeout=5).read().decode()


def note(ch, n, vel):
    midi("/note?ch=%d&note=%d&vel=%d" % (ch, n, vel))


def button(index, shift=False, ch=None):
    ch = CH if ch is None else ch
    if shift:
        note(SHIFT[0], SHIFT[1], 127)
        time.sleep(0.05)
    note(ch, MODES[index], 127)
    note(ch, MODES[index], 0)
    if shift:
        note(SHIFT[0], SHIFT[1], 0)
    time.sleep(0.3)


def pad_light(n, data):
    """What a message says about pad n's light, or None: another light's."""
    if a.board == "JP24":  # four quarters a pad, on the deck's channel + 4
        first = (n - 1) * 4
        return ("q%d" % (data[1] - first), data[2] if data[0] & 0x10 else 0) if len(data) == 3 and data[0] in (0x90 | CH + 4, 0x80 | CH + 4) and first <= data[1] < first + 4 else sysex(data, range(first, first + 4))
    if len(data) == 3 and data[0] in (0x90 | CH, 0x80 | CH) and data[1] == PAD + n - 1:
        return ("n", data[2] if data[0] & 0x10 else 0)
    return sysex(data, (PAD + n - 1,))


def sysex(data, idx):
    """A colour: F0 00 02 0B <device> <model> 03 00 05 <channel> <light> <red> <green> <blue> F7; the players have no channel in it (04)."""
    if len(data) > 11 and data[0] == 0xF0 and data[6:8] == [0x03, 0x00] and data[8] in (4, 5):
        channel, light = (CH, data[9]) if data[8] == 4 else (data[9], data[10])
        if channel == (CH + 4 if a.board == "JP24" else CH) and light in idx:
            return ("s%d" % (light - min(idx)), tuple(data[10 if data[8] == 4 else 11:-1]))
    return None


class Lights:
    """The panel's lights as the panel would show them: what was sent last."""

    def __init__(self):
        self.at, self.now, self.log = 0, {}, []

    def read(self):
        with open(TRACE, "rb") as f:
            f.seek(self.at)
            b = f.read()
        end = b.rfind(b"\n") + 1
        self.at += end
        new = []
        for line in b[:end].decode("latin1").splitlines():
            w = line.split()
            if len(w) < 3 or w[1] != "OUT" or "(not panel)" in line:
                continue
            data = []
            for x in w[2:]:
                if not re.fullmatch("[0-9a-fA-F]{2}", x):
                    break
                data.append(int(x, 16))
            if data:
                new.append(data)
                key = (data[0] & 15, data[1]) if len(data) == 3 else tuple(data[:11 if data[8:9] == [5] else 10])
                self.now[key] = data
        return new

    def pad(self, n):  # as it stands
        out = {}
        for d in self.now.values():
            v = pad_light(n, d)
            if v:
                out[v[0]] = v[1]
        return out


lights = Lights()
D = "/Engine/Deck1/"
WATCHED = [p % i for p, count in (("Track/QuickCue%d", 8), ("Track/DeleteQuickCue%d", 8), ("Track/QuickCue%dExists", 8), ("Track/SetAutoLoop%d", 12), ("Track/SetAutoLoopState%d", 12),
                                  ("Track/Loop/QuickLoop%d", 8), ("Track/LoopRegionActivate%d", 8), ("Track/LoopRegionDelete%d", 8), ("Track/LoopRegion%dActiveOnLoad", 8))
           for i in range(1, count + 1)] + \
          ["Track/BeatJump/JumpBack", "Track/BeatJump/JumpForward", "Track/LoopEnableState", "Track/LoopEnable", "Track/AutoLoopEnable"] + \
          ["Stems/" + p + s for p in ("Vocal", "Melody", "Bass", "Drums") for s in ("", "Fx", "State", "BackgroundActive", "FxBackgroundActive")] + ["Stems/AcapellaEcho", "Stems/Acapella"]


def watch(deck=1):
    """From now on every change of a command or state of the deck is written down in the probe."""
    js("""(function(){ probe.lights.told = []; for (const p of %s) { const t = tr("/Engine/Deck%d/" + p); if (t) t.stateChanged.connect(function () { probe.lights.told.push([p, !!t.state]) }) } return 1 })()"""
       % (json.dumps(WATCHED), deck))
    standing.update(js("(function(){ const o = {}; for (const p of %s) { const t = tr('/Engine/Deck%d/' + p); if (t) o[p] = !!t.state } return o })()" % (json.dumps([p for p in WATCHED if STATES.search(p)]), deck)))


STATES = re.compile(r"(Exists|State\d*|Active)$")  # the others are commands
known = {}


def told():
    """The commands given since the last call, and the states that are other than they were. (Engine also says so when a command can be given again.)"""
    out, ended = [], {}
    for p, on in js("(function(){ const x = probe.lights.told; probe.lights.told = []; return x })()"):
        if STATES.search(p):
            ended[p] = on
        elif on or known.get(p):
            out.append((p, on))
        known[p] = on
    for p, on in sorted(ended.items()):
        if standing.get(p) != on:
            out.append((p, on))
            standing[p] = on
    return out


standing = {}


def tr(path, value=None, field="state"):
    p = json.dumps(path if path.startswith("/") else D + path)
    if value is not None:
        js("(function(){const t=tr(%s);if(t)t.%s=%s;return 1})()" % (p, field, json.dumps(value)))
    return js("(function(){const t=tr(%s);return t&&t.%s!==undefined?t.%s:null})()" % (p, field, field))


def place():
    return tr("Track/TrackPosition", field="unnormalized")


def custom(left, right=None):
    """The setting, as the Web Console sends it; done when the controller engine has it."""
    left = (left + ["NONE"] * 8)[:8]
    both = left + (right + ["NONE"] * 8)[:8] if right else left * 2
    ui("customPads=%s&customPadsSplit=%d" % (urllib.request.quote(",".join(both)), 1 if right else 0))
    want = [PAD_JOBS.index(x) + 1 for x in both]
    got = until(lambda: js("root.scCustomPadPropRefs.map((p, i) => Math.round(tr('/GUI/Scripted/EngineXCustomPad' + i).value * 128))"), lambda v: v == want, 15)
    if got != want:
        check(False, "the pads reach the controller engine", [both, got])
    time.sleep(0.7)  # its timer looks every half second


def own_mode(mode, offset=0):
    if js("tr('/GUI/Scripted/EngineXBeatJumpDeck1').value") > 0.2:
        button(0)  # out of Custom
    js("(tr('/Engine/Deck1/Pads/View').string = %s, 1)" % json.dumps(mode))
    js("(function(){const t=tr('/Engine/Deck1/Pads/IndexOffset'); if (t) t.unnormalized = %d; return 1})()" % offset)
    time.sleep(0.4)


def in_custom():
    v = js("tr('/GUI/Scripted/EngineXBeatJumpDeck1').value")
    return 0.3 < v < 0.45


def custom_mode():
    if not in_custom():
        button(CUSTOM)
    return check(in_custom(), "the pad mode button brings Custom") if not in_custom() else True


def pressed(n, shift, before=None, name="", hold=0.25):
    """Pad n down and up, by the panel's bytes: what the deck was told, and the pad's light before, while and after."""
    midi("/mark?l=" + urllib.request.quote(name))
    if before:
        before()
        time.sleep(0.3)
    told()
    time.sleep(0.15)
    lights.read()
    seen_ = {"idle": lights.pad(n)}
    if shift:
        note(SHIFT[0], SHIFT[1], 127)
        time.sleep(0.1)
    note(CH, PAD + n - 1, 127)
    time.sleep(hold)
    seen_["down"] = shown_as(n)
    down = told()
    note(CH, PAD + n - 1, 0)
    if shift:
        time.sleep(0.05)
        note(SHIFT[0], SHIFT[1], 0)
    time.sleep(hold)
    seen_["up"] = shown_as(n)
    return down, told(), seen_


def shown_as(n):
    """The light after a press. One that flashes with the beat: the values it takes."""
    values = {}
    for d in lights.read():
        v = pad_light(n, d)
        if v:
            values.setdefault(v[0], []).append(v[1])
    return {k: sorted(set(v), key=str) for k, v in values.items()} or {"stays": lights.pad(n)}

def screen():
    """What the screen says where it shows the pads (CUSTOM_PADS_SCREEN=1, the only part that is drawn)."""
    fours = js("Config.device.hardwarePadsCount") <= 4
    ui("padModeSlot%d=CUSTOM&stemsFx=1&padsView=1" % (CUSTOM + 1))
    custom(["CUE1", "ROLL_1/2", "LOOP_4", "STEM_ACAPELLA", "JUMP_BACK_4", "CUE5", "STEMFX_DRUMS", "NONE"])
    custom_mode()
    tr("/GUI/PadsViewEnabled", True)
    time.sleep(4)
    count = js("find(o => o.objectName === 'Deck_Custom_Tile_Label' && shown(o)).length")
    tiles = js("find(o => o.objectName === 'Deck_Custom_Tile_Label' && shown(o)).map(o => o.text)")
    want = ["Cue 1", "Roll 1/2", "Loop 4", "Vocal only", "Jump \u2212 4", "Cue 5", "Drums FX", ""][:count]
    if js("Config.ui.hasPadsUI"):
        check(count in (4, 8) and tiles == want, "the tiles on the screen say each pad's job", tiles)
    else:  # SYSTEM ONE: the official screen never shows the pads
        check(count == 0, "this model's screen has no pads, and gets none", tiles)
    js("shot('custom')")
    until(lambda: js("shots.length"), bool, 20)
    time.sleep(2)


sys.path.insert(0, os.path.join(HERE, "..", "ui-mod"))
from build_packs import PAD_JOBS  # noqa: E402

if not until(lambda: seen[0], bool, 150, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
try:
    time.sleep(2)
    js("dismiss()")
    assert stemmed_deck()
    if os.environ.get("CUSTOM_PADS_SCREEN") == "1":
        screen()
        raise SystemExit
    fours = js("Config.device.hardwarePadsCount") <= 4
    engine_fx = bool(js("!!tr('/Engine/Deck1/Stems/VocalFx')"))
    watch()
    ui("padModeSlot%d=CUSTOM" % (CUSTOM + 1))
    if not engine_fx:
        ui("stemsFx=1")
        time.sleep(3)
    play()
    seek(0.2)
    PARTS_ = ("VOCAL", "MELODY", "BASS", "DRUMS")
    cues = lambda *have: (lambda: [tr("Track/%s%d" % ("QuickCue" if n in have else "DeleteQuickCue", n), v) for n in (1, 2, 3, 4) if tr("Track/QuickCue%dExists" % n) != (n in have)
                                   for v in (True, False)])
    off = lambda: tr("Track/LoopEnableState") and tr("Track/LoopEnable", True)

    def no_loop():  # and the last one was 8 beats: Engine shows that one's state for a moment when the next begins
        off()
        tr("Track/SetAutoLoop9", True)
        time.sleep(0.2)
        off()

    on = lambda: [tr("Stems/" + p, True) for p in ("Vocal", "Melody", "Bass", "Drums") if not tr("Stems/%sBackgroundActive" % p)]
    # job, its own mode, that mode's page, the pad there, Shift in the own mode, Shift in Custom, what to put right before each press
    roll = js("Array.from({length:8},(_,i)=>get('/Engine/Deck1/Track/Loop/QuickLoop'+(i+1)+'Label').string)")
    cases = [("CUE1", "CUES", 0, 1, s, s, cues(1, 2)) for s in (False, True)] + [("CUE4", "CUES", 0, 4, s, s, cues(1, 2)) for s in (False, True)] + \
            [("CUE2", "CUES", 0, 2, False, False, cues(1, 2))]
    cases += [("LOOP_" + n, "AUTO", 0, p, s, s, no_loop) for n, p in (("1/4", 1), ("1", 3), ("2", 4)) for s in (False, True)]
    cases += [("ROLL_" + roll[p - 1], "ROLL", 0, p, s, s, None) for p in (1, 2, 4) for s in (False, True)]
    cases += [("STEM_" + x, "STEMS", 0, i + 1, s, s, on) for i, x in enumerate(PARTS_) for s in (False, True)]
    cases += [("STEMFX_" + x, "STEMS", 0, i + (1 if fours else 5), fours, False, on) for i, x in enumerate(PARTS_)]
    got, sets = {}, []  # jobs on different pads go to Custom together
    for k, c in enumerate(cases):
        for jobs in sets:
            if jobs.get(c[3], c[0]) == c[0]:
                break
        else:
            sets.append({})
            jobs = sets[-1]
        jobs[c[3]] = c[0]
    turns = [(True, k, None) for k in range(len(cases))]
    turns += [(False, k, jobs) for jobs in sets for k, c in enumerate(cases) if next(x for x in sets if x.get(c[3]) == c[0]) is jobs]
    last = None
    for own, k, jobs in turns:
        job, mode, page, n, s_own, s_custom, before = cases[k]
        if last != (mode, page, own) if own else last is not jobs:
            if own:
                own_mode(mode, page)
            else:
                custom([jobs.get(i, "NONE") for i in range(1, 9)])
                custom_mode()
            last = (mode, page, own) if own else jobs
        got[k, own] = pressed(n, s_own if own else s_custom, before, ("own " if own else "custom ") + job + (" shift" if s_custom else ""), 1.1 if mode == "AUTO" else 0.25)
        if mode == "AUTO":
            no_loop()
        if js("tr('/Engine/Deck1/Track/SongPosition').value") > 70 or not js("deck(1)")["playing"]:
            seek(0.2)
            play()
    for k, c in enumerate(cases):
        (d1, u1, l1), (d2, u2, l2) = got[k, True], got[k, False]
        name = c[0] + (" with Shift" if c[5] else "")
        same = d1 == d2 and u1 == u2
        check(same, name + ": the deck is told the same as in its own mode", "%s, %s" % (d2, u2) if same else {"own": (d1, u1), "Custom": (d2, u2)})
        if fours and c[0].startswith("STEMFX_"):  # Shift and a plain Stems pad: there the light says whether the part plays, a Custom pad has the FX pads' own light
            lit = lambda idle, after: {"idle": {"n": idle}, "down": {"n": [after]}, "up": {"stays": {"n": after}}}
            check(l1 == lit(127, 1), name + ": with Shift in the Stems mode the pad keeps its own light, bright while the part plays", l1)
            check(l2 == lit(1, 127), name + ": the Custom pad is dim while it waits and bright while the part is out", l2)
            continue
        same = l1 == l2
        check(same, name + ": the pad has the same light", l2 if same else {"own": l1, "Custom": l2})

    # ---- the deck's side of it: jumps, page 2, pads that are held, the way out, the right deck ----
    note_of = lambda n: PAD + n - 1
    shown = lambda: js("tr('/GUI/Scripted/EngineXBeatJumpDeck1').value")
    light = lambda n: (time.sleep(0.4), lights.read(), lights.pad(n))[2]
    is_dark = lambda v: not any(any(x) if isinstance(x, tuple) else x for x in v.values())
    off()
    play(False)
    seek(0.5)
    custom(["JUMP_FWD", "JUMP_BACK", "JUMP_FWD_16", "JUMP_BACK_1/2", "CUE3", "ROLL_1/2", "NONE", "NONE"])
    custom_mode()
    index = tr("Track/BeatJump/BeatJumpIndex", 7, "index")  # the DJ's own length: 4 beats
    beat = 48000 * 60 / js("deck(1)")["original"]
    for n, beats in ((1, 4), (2, -4), (3, 16), (4, -0.5)):
        at = place()
        pressed(n, False)
        time.sleep(0.4)
        moved = (place() - at) / beat
        check(abs(moved - beats) < 0.02 and tr("Track/BeatJump/BeatJumpIndex", field="index") == 7, "a jump of %s beats, and the deck's own length stays" % beats, "%.3f beats" % moved)
    at = place()
    pressed(3, True)
    check(abs(place() - at) < 5, "Shift and a jump pad: nothing, as in the Beat Jump mode")
    lit = [light(n) for n in (1, 2, 3, 4)]
    check(lit[0] == lit[2] and lit[1] == lit[3] and (not any(map(is_dark, lit))) and (lit[0] != lit[1] or list(lit[0].values()) == [127]), "the jump pads are lit, back and forward as in the Beat Jump mode", lit[:2])
    # Only the vocal, all but the vocal: the Parameter buttons have these two in the Stems mode. Full while on, dim while off, dark without Stems.
    custom(["STEM_ACAPELLA", "STEM_INSTRUMENTAL"])
    on()
    heard = lambda: [tr("Stems/%sBackgroundActive" % x) for x in ("Vocal", "Melody", "Bass", "Drums")]
    dim = light(1)
    for n, want in ((1, [True, False, False, False]), (2, [False, True, True, True])):
        pressed(n, False)
        now, full = heard(), light(n)
        pressed(n, False)
        check(now == want and heard() == [True] * 4, "pad %d: %s, and once more all of it" % (n, "only the vocal" if n == 1 else "all but the vocal"), now)
        check(light(n) == dim != full and not is_dark(dim), "its light: full while it is on, dim while it is off", [full, dim])
    custom(["JUMP_FWD", "JUMP_BACK", "JUMP_FWD_16", "JUMP_BACK_1/2", "CUE3", "ROLL_1/2", "NONE", "NONE"])
    if fours:
        button(CUSTOM)
        check(shown() == 0.375 and tr("Pads/IndexOffset", field="unnormalized") == 4 or a.board == "JP20", "the button once more: the second page", tr("Pads/IndexOffset", field="unnormalized"))
        if a.board == "JP20":
            note(CH, 14, 127), note(CH, 14, 0)  # BANK
            time.sleep(0.5)
        for v in (True, False):
            tr("Track/QuickCue3", v)
        got_ = [pressed(1, False), pressed(2, False)]
        check([x[0][0] for x in got_] == [("Track/QuickCue3", True), ("Track/Loop/QuickLoop5", True)] or got_[1][0][0][0].startswith("Track/Loop/QuickLoop"), "its pads do the jobs of pads 5 and 6", got_)
        check(is_dark(light(3)), "a pad with nothing to do is dark")
        if a.board == "JP20":
            note(CH, 14, 127), note(CH, 14, 0)
            time.sleep(0.5)
        else:
            button(CUSTOM)
        check(tr("Pads/IndexOffset", field="unnormalized") == 0, "and back to the first")
        custom(["CUE1", "ROLL_1/2", "NONE", "STEM_BASS"])
        button(CUSTOM)
        check(tr("Pads/IndexOffset", field="unnormalized") == 0 and in_custom(), "without a second page the button changes nothing")
    # Held pads. The roll has to end when the pad comes up, whatever has happened by then.
    half = roll.index("1/2") + 1
    ROLL, CUE = "Track/Loop/QuickLoop%d" % half, "Track/QuickCue1"

    def held(what, n, path, act, after=None):
        play()
        seek(0.3)
        custom(["CUE1", "ROLL_1/2", "NONE", "STEM_BASS"])
        custom_mode()
        note(CH, note_of(n), 127)
        time.sleep(0.4)
        down = tr(path)
        act()
        time.sleep(0.4)
        note(CH, note_of(n), 0)
        time.sleep(0.4)
        check(down is True and not tr(path), what, [down, tr(path)])
        if after:
            after()
        time.sleep(0.3)

    for v in (True, False):
        tr(CUE, v)
    names = {2: (ROLL, "a roll"), 1: (CUE, "a hot cue")}
    for n, (path, name) in names.items():
        held(name + " held while the mode is left", n, path, lambda: button(0))
        held(name + " held while the pad gets another job", n, path, lambda: custom(["NONE"] * 4))
        held(name + " held while no button has the mode any more", n, path, lambda: (ui("padModeSlot%d=Default" % (CUSTOM + 1)), time.sleep(1.5)), lambda: (ui("padModeSlot%d=CUSTOM" % (CUSTOM + 1)), time.sleep(1.5)))
        if js("!!tr('/GUI/Decks/DeckLeft/Layer') || !!tr('/GUI/Decks/Deck/Layer')") and js("Config.device.name !== 'NH08' && !!tr('/Engine/Deck3/Play')"):
            layer = "/GUI/Decks/DeckLeft/Layer" if js("!!tr('/GUI/Decks/DeckLeft/Layer')") else "/GUI/Decks/Deck/Layer"
            was = tr(layer, field="index")
            held(name + " held while the layer changes", n, path, lambda: tr(layer, 1 - was, "index"), lambda: tr(layer, was, "index"))
        held(name + " held while another song is loaded", n, path, lambda: (js("load('/media/STICK/music/other.wav', 1)"), time.sleep(3)))
        assert stemmed_deck()
    play()
    # The way out by each button, and by the screen.
    for i in range(len(MODES) - 1):
        for shift in (False, True):
            own_mode("CUES")
            button((i + 1) % (len(MODES) - 1))  # what the button does when another button's mode is on
            button(i, shift=shift)
            want = tr("Pads/View", field="string")
            button((i + 1) % (len(MODES) - 1))
            custom_mode()
            button(i, shift=shift)
            check(shown() == 0 and tr("Pads/View", field="string") == want, "%sbutton %d leaves Custom for the mode it brings from any other" % ("Shift and " if shift else "", i + 1),
                  [shown(), tr("Pads/View", field="string"), want])
    custom_mode()
    tr("/GUI/Scripted/EngineXBeatJumpDeck1", 0, "value")
    time.sleep(0.4)
    for v in (True, False):
        tr(CUE, v)
    got_ = pressed(3, False)
    check(("Track/QuickCue3", True) in got_[0], "a mode chosen on the screen: pad 3 is hot cue 3 again", got_[0])
    pressed(3, True)
    # Another job while the mode is on; left and right different.
    custom(["NONE", "NONE", "LOOP_1"])
    custom_mode()
    before_ = light(3)
    custom(["NONE", "NONE", "NONE"])
    check(not is_dark(before_) and is_dark(light(3)), "a job changed on the phone: the pad follows at once", [before_, light(3)])
    if a.board not in ("JP07", "JP13"):
        custom(["CUE1", "NONE"], ["STEM_BASS", "LOOP_4", "CUE7"])
        js("load('/media/STICK/music/other.wav', 2)")
        until(lambda: js("deck(2)"), lambda v: v["loaded"], 15)
        time.sleep(1)
        button(CUSTOM, ch=CH + 1)
        check(0.3 < js("tr('/GUI/Scripted/EngineXBeatJumpDeck2').value") < 0.45 and in_custom(), "the right deck has the mode for itself")
        note(CH + 1, note_of(3), 127), time.sleep(0.2), note(CH + 1, note_of(3), 0)
        time.sleep(0.4)
        check(tr("/Engine/Deck2/Track/QuickCue7Exists") and not tr("Track/QuickCue7Exists"), "pad 3 of the right deck has the right deck's job")
        button(0, ch=CH + 1)
        check(in_custom(), "and leaves it for itself")
    bad = [x for x in open(a.out + "/engine.log", errors="replace") if re.search(r"(ActionPad|QuadPad|PadModeSelect|SWBank|GlobalAssignmentConfig|Items/Pads/Pads)\S*: (Reference|Type)Error", x)
           and not re.search(r"\[(EMain|SceneGraph)|GlobalAssignmentConfig.qml:\d+: TypeError: Cannot read property +\[", x)]
    check(not bad, "no script error in the pads' files", bad[:3])
    check(os.path.exists(a.root + "/proc/%d" % a.engine), "Engine is still running")
except SystemExit:
    pass
except Exception as e:
    import traceback
    traceback.print_exc()
    say("FAIL", "the run stopped", repr(e))
shutil.copy(TRACE, a.out + "/panel.log")
print("%d failure(s)" % failures)
sys.exit(1 if failures else 0)
