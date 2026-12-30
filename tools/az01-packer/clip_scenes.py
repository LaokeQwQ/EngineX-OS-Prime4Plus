"""Sandbox only (clip_recorder.py), never shipped: what happens in each film."""
import glob
import json
import os
import time

import numpy as np

import clip_dvs_hands
from clip_recorder import RATE, RECORDS, motor, row_value, tap, travel, turning

SCENES = {}


def scene(f):
    SCENES[f.__name__.replace("scene_", "")] = f
    return f


def two_decks(f, decks):
    """The performance view with two decks: 1 and 2, or 3 and 4 (Layer B on both sides)."""
    f.js("(function () { const v = PlanckGUI.views.performanceViewController; v.deckController.deckCountSetting.setCurrentIndex(0); if (v.waveformController.waveformCountSetting) v.waveformController.waveformCountSetting.setCurrentIndex(0); tr('/GUI/ShowBrowseView').state = false;"
         " for (const s of ['Left', 'Right']) { const l = tr('/GUI/Decks/Deck' + s + '/Layer'); if (l.index !== %d) l.%s(0, 1, 0, true) } })()"
         % (decks == 34, "incValue" if decks == 34 else "decValue"))


def place(f, deck, seconds):
    """The deck rests at this second of its track."""
    f.js("(function () { const p = '/Engine/Deck%d/Track/', sr = tr(p + 'SampleRate').value, len = tr(p + 'TrackLength').unnormalized / sr; tr(p + 'SetSongPosition').value = %f / len })()" % (deck, seconds))


@scene
def scene_library(f):
    """No film: every song of the drive GIGS gets into its library, with its analysis and hot cues where its parts begin."""
    f.analyse()
    songs = {}
    for p in glob.glob(os.environ["CLIP_SONGS"] + "/*.json"):
        with open(p) as j:
            d = json.load(j)
            songs[d["title"]] = [at for _, at in d["sections"]]
    for title in sorted(songs):
        f.load(1, title)
        at = songs[title]
        cues(f, 1, [at[0], at[2], at[3], at[4], at[5], at[6], at[7], at[8]])
    f.js("(tr('/Engine/Deck1/Track/Eject') ? tr('/Engine/Deck1/Track/Eject').state = true : 0, 1)")
    time.sleep(2)


def cues(f, deck, seconds):
    """Hot cues at these seconds of the track, on pads 1, 2, 3 ..., as a DJ sets them."""
    f.js("(tr('/Engine/Deck%d/Play').state = false, tr('/Engine/Deck%d/Pads/View').string = 'CUES', 1)" % (deck, deck))
    time.sleep(1)
    for n, at in enumerate(seconds, 1):
        if not f.js("tr('/Engine/Deck%d/Pads/Pad%d/State').state" % (deck, n)):  # on a cue that exists the pad would play it
            place(f, deck, at)
            time.sleep(0.4)
            f.js("(tr('/Engine/Deck%d/Pads/Pad%d/Action').state = true, 1)" % (deck, n))
            time.sleep(0.3)
            f.js("(tr('/Engine/Deck%d/Pads/Pad%d/Action').state = false, 1)" % (deck, n))


def playback_page(f, row):
    """Profile, Playback, with the row called `row` in the middle of the screen."""
    f.until("openPlayback()", lambda v: v == 1, 30, 0.6)
    f.js("""(function () {
        const l = find(o => o.text === %s && "font" in o)[0]
        let o = l
        while (o && o.contentY === undefined) o = o.parent
        const at = l.mapToItem(o.contentItem, 0, 0).y
        o.contentY = Math.max(0, Math.min(o.contentHeight - o.height, at - o.height / 2))
        return at
    })()""" % json.dumps(row))


CLOSE = "find(o => o.objectName === 'ControlCenter_CloseButton')[0]"  # the X at the top right


def dvs_hands(nudge=0.0):
    """What the two records do, in seconds after both turntables' film begins: deck 3 starts and runs; deck 4's needle goes down, its pitch
    goes up to deck 3's tempo, then a scratch, a stop and a start. The hands are a good DJ's: the scratch and the start end on the beat.
    nudge: beats the hand pushes deck 4's record on while the pitch goes up."""
    seconds, mine, other = 20, 124 / 60, 121 / 60  # beats a second
    three = turning([(0.0, 0.0), (0.3, motor())], seconds)
    match = mine / other

    def scratch(t):
        return np.where(t < 1.5, 2.6 * np.sin(2 * np.pi * 2.0 * t), -1.3)

    def moves(back, again):
        return turning([(0.0, None), (3.0, 1.0), (5.2, lambda t: 1.0 + (match - 1.0) * np.minimum(1.0, t / 1.2)
                         + nudge / other / 1.6 * (1 - np.cos(2 * np.pi * np.clip(t / 1.6, 0, 1)))), (8.0, scratch), (back, match), (12.2, lambda t: match * np.maximum(0.0, 1 - t / 0.5)),
                        (again, lambda t: match * np.minimum(1.0, t / 0.7))], seconds)

    def off(four, at):  # beats between the two decks
        return travel(four)[int(at * RATE)] * other - travel(three)[int(at * RATE)] * mine

    before = off(moves(10.0, 14.0), 7.5)

    def on_the_beat(at, given):
        best = min((abs((off(given(x), at(x)) - before + 0.5) % 1 - 0.5), x) for x in np.arange(0, 0.5, 0.005))
        return float(best[1])
    back = 9.9 + on_the_beat(lambda x: 11.5, lambda x: moves(9.9 + x, 14.0))
    again = 13.2 + on_the_beat(lambda x: 16.5, lambda x: moves(back, 13.2 + x))
    four = moves(back, again)
    # Where deck 4's song waits, so that bar is on bar once the tempo is the same. A deck stands until its record is recognised, a tenth of a second.
    begin = -((off(four, 7.5) - nudge + 2) % 4 - 2) / other
    return three, four, (back, again, float(begin)), off


@scene
def scene_dvs(f):
    """PRIME 4, two turntables with timecode records of two makers: DVS goes on, the needles go down, pitch, scratch, stop, start."""
    if os.path.exists(f.R + "/tmp/records-turn"):
        os.unlink(f.R + "/tmp/records-turn")
    f.setting("dvsDeck3=off&dvsDeck4=off")
    three, four, when, off = dvs_hands()
    f.say("the hands", when)
    begin = 63.471 + when[2] - 0.1

    def listen(start):  # as the DJ does before the pitch goes up: how far are the beats apart, and the hand makes up for it
        while f.js("Date.now()") < start + 2500 + 4000:
            f.clock.sleep(0.1)
        now, p3, p4 = f.js("[Date.now()].concat([3, 4].map(d => tr('/Engine/Deck' + d + '/Track/TrackPosition').unnormalized / 44100))")
        apart = (p4 - 63.471) * 121 / 60 - (p3 - 61.935) * 124 / 60 - off(four, (now - start) / 1000 - 2.5) - when[2] * 121 / 60
        nudge = -((apart + 0.5) % 1 - 0.5)
        f.record(4, "serato_2a", begin, dvs_hands(nudge)[1], at=5.2)
        f.say("beats apart %.3f, the hand pushes %.3f, written at %.2f s of the record" % (apart, nudge, (f.js("Date.now()") - start) / 1000 - 2.5))
    f.record(3, "traktor_a", 61.935, three)
    f.record(4, "serato_2a", begin, four)
    f.load(3, "Slow Tide")
    f.load(4, "Halden Voss")
    two_decks(f, 34)
    cues(f, 3, [0.0, 30.968, 61.935, 92.903, 139.355, 201.29])
    cues(f, 4, [0.0, 31.736, 63.471, 95.207, 142.81, 206.281])
    place(f, 3, 61.935)
    place(f, 4, begin)
    f.shot("dvs-decks")
    playback_page(f, "DVS Deck 3")
    f.shot("dvs-page")
    if os.path.exists(f.O + "/look"):
        return
    f.mark(three=row_value("DVS Deck 3", "Auto"), four=row_value("DVS Deck 4", "Auto"), close=CLOSE)
    f.film("dvs", [
        (0.6, tap("three")),
        (1.4, tap("four")),
        (2.3, tap("close")),
        (2.5, RECORDS),
        (19.0, "1"),
    ], tail=0.4, during=listen)


def two_records(f, name, hands, steps, tail):
    """SC LIVE 4: "Slow Tide" on Deck 1 from the record on AUX, its remix on Deck 2 from the one on MIC 1 / MIC 2, moved by clip_dvs_hands.py."""
    if os.path.exists(f.R + "/tmp/records-turn"):
        os.unlink(f.R + "/tmp/records-turn")
    f.wall("21:11:00")  # before the songs come: hours that pass at once dim the screen
    f.js("(dismiss(), 1)")
    one, two, marks = hands()
    f.say(name, {k: round(float(v), 3) for k, v in marks.items()})
    f.setting("dvsDeck1=off&dvsDeck2=off")
    f.js("(function () { for (const d of [1, 2]) { const p = '/Engine/Deck' + d; tr(p + '/Track/SlipMode').state = false; tr(p + '/Play').state = false } return 1 })()")
    f.record(1, "traktor_a", one.place, one.signal())
    f.record(2, "serato_2a", two.place, two.signal())
    f.load(1, "Slow Tide")
    f.load(2, "Halden Voss")
    two_decks(f, 12)
    for d in (1, 2):
        f.js("(function () { const p = '/Engine/Deck%d'; tr(p + '/Track/KeyLock').state = true; tr(p + '/Pads/View').string = 'CUES'; return 1 })()" % d)
    place(f, 1, one.song(one.down))
    place(f, 2, two.song(two.down))
    f.setting("dvsDeck1=auto&dvsDeck2=auto")
    # No record turns yet, and the unit says so for fifteen seconds, once.
    time.sleep(25)
    f.until("find(o => o.text !== undefined && String(o.text).indexOf('DVS:') === 0 && shown(o)).length", lambda v: v == 0, 60, 1)
    f.wall("21:12:08")
    f.shot(name + "-before")
    f.film(name, [(0.2, RECORDS)] + [(0.2 + at, js) for at, js in steps(marks)] + [(0.2 + marks["end"], "1")], tail=tail)


@scene
def scene_two_records(f):
    """Needle, needle, pitch, scratch, SLIP and a hand that holds one record."""
    two_records(f, "two_records", clip_dvs_hands.mix, lambda m: [(m["slip"], "tr('/Engine/Deck2/Track/SlipMode').state = true")], 0.2)


@scene
def scene_first_beat(f):
    """A record held at the first beat of the drop, and let go."""
    two_records(f, "first_beat", clip_dvs_hands.first_beat, lambda m: [], 0.2)


# The panel of a PRIME 4: the notes of deck 1's pads (stem-fx-driver.py), played by controller-seq-fixture.c as the real panel sends them.
def pad(n, channel=4):
    """A finger on pad n of the deck's panel: JavaScript for a step of a film."""
    return ("(function () { for (const v of [127, 0]) { const x = new XMLHttpRequest(); x.open('GET', 'http://127.0.0.1:8098/note?ch=%d&note=%d&vel=' + v); x.send() } })()" % (channel, 14 + n))


def on_the_bar(deck, bpm, js, latency=0.012):
    """This step at the next first beat of the bar of this deck, whose song starts with one: JavaScript for a step of a film."""
    return ("(function () { const p = '/Engine/Deck%d/', at = tr(p + 'Track/TrackPosition').unnormalized / tr(p + 'Track/SampleRate').value, bar = 240 / %f,"
            " left = (bar - at %% bar) * %f / tr(p + 'CurrentBPM').unnormalized - %f; later(Math.max(0, left * 1000), %s) })()" % (deck, bpm, bpm, latency, json.dumps(js)))


LOOP = "tr('/Engine/Deck%d/Track/AutoLoopEnable').state = true"  # a press on the loop knob: on, and off again


@scene
def scene_fourdecks(f):
    """PRIME 4, four songs: each comes in on SYNC, then a loop, and a hot cue to the drop."""
    if os.path.exists(f.R + "/tmp/records-turn"):
        os.unlink(f.R + "/tmp/records-turn")
    f.setting("dvsDeck3=off&dvsDeck4=off")
    f.js("(function () { const v = PlanckGUI.views.performanceViewController; v.deckController.deckCountSetting.setCurrentIndex(1); if (v.waveformController.waveformCountSetting) v.waveformController.waveformCountSetting.setCurrentIndex(1);"
         " for (const s of ['Left', 'Right']) { const l = tr('/GUI/Decks/Deck' + s + '/Layer'); if (l.index !== 0) l.decValue(0, 1, 0, true) } })()")
    # the groove, a break of the same song by another hand, a break in a key that goes with it (4A, 4A, 3A), and drums
    decks = {1: ("Slow Tide", 30.968, [0.0, 30.968, 61.935, 92.903, 139.355, 201.29]), 2: ("Halden Voss", 95.207, [0.0, 31.736, 63.471, 95.207, 142.81, 206.281]),
             3: ("Sunday Mirrorball", 97.627, [0.0, 32.542, 65.085, 97.627, 146.441, 211.525]), 4: ("Paper Lanterns", 0.0, [0.0, 31.475, 62.951, 94.426, 141.639, 204.59])}
    for d, (title, at, parts) in decks.items():
        f.load(d, title)
        f.js("(tr('/GUI/ShowBrowseView').state = false, 1)")
        cues(f, d, parts)
        place(f, d, at)
    f.js("(tr('/Engine/Deck1/Play').state = true, %s, 1)" % (LOOP % 1))  # does the loop let go?
    time.sleep(2)
    on = f.js("tr('/Engine/Deck1/Track/LoopEnableState').state")
    f.js("(%s, 1)" % (LOOP % 1))
    time.sleep(1)
    off = f.js("tr('/Engine/Deck1/Track/LoopEnableState').state")
    f.js("(tr('/Engine/Deck1/Play').state = false, 1)")
    if not on or off:
        raise RuntimeError("the loop: on %s, off %s" % (on, off))
    place(f, 1, 30.968)
    time.sleep(1)
    f.shot("fourdecks-look")
    if os.path.exists(f.O + "/look"):
        return

    def come(d):
        return "tr('/Engine/Deck%d/Sync').state = true; tr('/Engine/Deck%d/Play').state = true" % (d, d)
    f.js("(tr('/Engine/Deck1/Play').state = true, 1)")
    f.film("fourdecks", [
        (0.8, come(2)), (2.7, come(3)), (4.6, come(4)),
        (6.4, on_the_bar(4, 122, LOOP % 1)),
        (10.2, on_the_bar(4, 122, LOOP % 1)),
        (10.5, on_the_bar(4, 122, "tr('/Engine/Deck2/Pads/Pad5/Action').state = true; later(200, \"tr('/Engine/Deck2/Pads/Pad5/Action').state = false\")")),
        (17.0, "1"),
    ], tail=0.3)
    for d in decks:
        f.js("(tr('/Engine/Deck%d/Play').state = false, 1)" % d)


@scene
def scene_stems(f):
    """The Stems pads of deck 1: the voice out and in, then the drums out with the echo that stays (Stems FX Pads), and in again."""
    two_decks(f, 12)
    f.load(1, "Slow Tide")
    if not f.js("deck(1)")["stemmed"]:
        track = [i for i, v in f.library("GIGS").items() if v[0] == "Slow Tide"][0]
        f.rows()
        full = [i for i in f.js("find(o => o.objectName === 'EmbeddedTracklistRowDelegate' && shown(o)).map(r => String(r.modelData.trackId))") if int(i) & 0xffffffff == track][0]
        f.js("render(%s)" % json.dumps(full))
        f.until("queue()", lambda q: q["left"] == 0, 240, 2)
        time.sleep(3)
        f.load(1, "Slow Tide")
        f.until("deck(1).stemmed", bool, 60, 1)
    if not f.library("GIGS") or f.js("deck(2)")["loaded"] is False:
        f.load(2, "Halden Voss")
    f.setting("stemsFx=1")
    f.js("(tr('/Engine/Deck1/Pads/View').string = 'STEMS', tr('/GUI/ShowBrowseView').state = false, 1)")
    place(f, 1, 61.935)
    time.sleep(2)
    f.shot("stems-look")
    if os.path.exists(f.O + "/look"):
        return
    beat, go = 60 / 124, 0.5
    f.film("stems", [
        (go, "tr('/Engine/Deck1/Play').state = true"),
        (go + 8 * beat, pad(1)), (go + 16 * beat, pad(1)),  # the voice
        (go + 20 * beat, pad(8)), (go + 28 * beat, pad(4)),  # the drums, with the echo that stays
        (go + 34 * beat, "1"),
    ], tail=0.2, head=0.3)
    f.js("(tr('/Engine/Deck1/Play').state = false, 1)")


@scene
def scene_settle(f):
    """No film: what a unit has behind it after its first evening. The start-up pages are told not to come again; those of this start only, so
    clip-recorder.sh starts Engine until none comes (then there is a file `settled`)."""
    f.until("PlanckGUI.views && PlanckGUI.views.performanceViewController && PlanckGUI.views.onBoardingController ? 1 : 0", bool, 120, 1)
    time.sleep(4)
    pages = f.js("PlanckGUI.views.onBoardingController.onboardingScreenShown ? PlanckGUI.views.onBoardingController.pageUrls.map(String) : []")
    f.say("start-up pages", pages)
    if not pages:
        open(f.O + "/settled", "w").close()
    for _ in range(2):
        f.js("dismiss()")
        time.sleep(1)


@scene
def scene_startup(f):
    """From Engine's first picture to the decks: the start-up film. (Engine was started a moment before.) Nothing is asked of the interface
    while the film runs; the hook's line in Engine's log says when the film hands over."""
    take = f.camera("startup")
    f.logged("bootvid texture deleted", 1200)  # the title comes, and Engine takes over 2 to 3 seconds later
    f.clock.sleep(5.0)
    f.say("the decks are there")
    f.cut("startup", *take)


# The films of drives, streaming and settings have a file of their own.
import importlib  # noqa: E402

import clip_scenes_ui  # noqa: E402

SCENES.update(importlib.reload(clip_scenes_ui).SCENES)
