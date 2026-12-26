"""Sandbox only (clip_recorder.py), never shipped: the films of a rekordbox drive, a streaming service and the settings."""
import json
import os
import threading
import time

SCENES = {}


def scene(f):
    SCENES[f.__name__.replace("scene_", "")] = f
    return f


def two_decks(f, decks):
    """The performance view with two decks: 1 and 2, or 3 and 4 (Layer B on both sides)."""
    f.js("(function () { const v = PlanckGUI.views.performanceViewController; v.deckController.deckCountSetting.setCurrentIndex(0); tr('/GUI/ShowBrowseView').state = false;"
         " for (const s of ['Left', 'Right']) { const l = tr('/GUI/Decks/Deck' + s + '/Layer'); if (l.index !== %d) l.%s(0, 1, 0, true) } })()"
         % (decks == 34, "incValue" if decks == 34 else "decValue"))


def place(f, deck, seconds):
    """The deck rests at this second of its track."""
    f.js("(function () { const p = '/Engine/Deck%d/Track/', sr = tr(p + 'SampleRate').value, len = tr(p + 'TrackLength').unnormalized / sr; tr(p + 'SetSongPosition').value = %f / len })()" % (deck, seconds))


# ---- drives, streaming, settings ----
def film(f, name, steps, **more):
    """f.film; with a file called `dry` in the output folder only the steps, at normal speed, with a picture before each: a rehearsal."""
    if not os.path.exists(f.O + "/dry"):
        # The hook says every second that Color FX is there, and stream-sync, which keeps the real time, takes a word of some seconds ago for
        # none: from the slowed Engine it would come too rarely, and the Color FX tile would vanish.
        said, over = f.R + "/run/enginex-colorfx.ready", threading.Event()

        def fresh():
            while not over.wait(0.5):
                if os.path.exists(said):
                    os.utime(said)
        threading.Thread(target=fresh, daemon=True).start()
        try:
            return f.film(name, steps, **more)
        finally:
            over.set()
    last = 0.0
    for k, (at, code) in enumerate(steps):
        time.sleep(max(0.0, at - last))
        last = at
        f.shot("dry-%s-%02d" % (name, k))
        try:
            f.js("(function () { %s; return 1 })()" % code)
        except RuntimeError as e:
            f.say("step", k, e)
    time.sleep(more.get("tail", 1.0))
    f.shot("dry-%s-%02d" % (name, len(steps)))


# More for a finger than stem-fx-probe.qml has, kept in its `stubbed` box and run in Engine's own time.
HANDS = r"""(function () {
    const h = stubbed
    h.named = name => find(o => o.objectName === name && shown(o))
    h.text = (text, from) => find(o => o.text === text && "font" in o && shown(o), from)[0]
    h.drag = function (x0, y0, x1, y1, ms, rest) { // down at one point of the screen, along a line in ms, a rest, up
        const t = Qt.createQmlObject("import QtQuick; Timer { interval: 8; repeat: true }", probe), from = Date.now()
        let s = ev.touchEvent(scene), x = x0, y = y0
        s.press(0, scene, x0, y0); s.commit()
        t.triggered.connect(function () {
            const k = Math.min(1, (Date.now() - from) / ms), e = k * k * (3 - 2 * k)
            if (x !== x1 || y !== y1) { // a finger that rests sends nothing
                x = x0 + (x1 - x0) * e; y = y0 + (y1 - y0) * e
                const m = ev.touchEvent(scene); m.move(0, scene, x, y); m.commit()
            }
            if (Date.now() - from >= ms + (rest || 0)) {
                t.destroy()
                const u = ev.touchEvent(scene); u.release(0, scene, x1, y1); u.commit()
            }
        })
        t.start()
        return "dragging"
    }
    h.at = (x, y) => h.drag(x, y, x, y, 90, 0)
    h.on = function (o) { if (!o) throw new Error("nothing there"); const b = box(o); return h.at(b.x + b.w / 2, b.y + b.h / 2) }
    h.key = c => find(o => o.text === c && "font" in o && shown(o) && box(o).y > 440)[0]
    h.type = function (word, each) { // the keys of the keyboard on the screen, one after the other
        Array.from(word).forEach((c, i) => later(1 + i * each, "stubbed.on(stubbed.key(" + JSON.stringify(c) + "))"))
        return "typing"
    }
    return "hands"
})()"""


@scene
def scene_wait(f):
    """No film: the hands are there, for a sandbox that is held (CLIP_HOLD=1)."""
    f.js(HANDS)
    f.shot("wait")


def drive(what, name):
    """A step: the USB drive goes in (plug) or comes out (pull), edisksd_fixture.py."""
    return "(function () { const x = new XMLHttpRequest(); x.open('GET', 'http://127.0.0.1:18001/%s?%s'); x.send() })()" % (what, name)


def swipe_row(song, dx):
    """A step: the row of this song pushed aside until its buttons stand there."""
    return ("(function () { const o = stubbed.text(%s); if (!o) throw new Error('no row'); const y = box(o).y + 12; stubbed.drag(%d, y, %d, y, 320, 90) })()"
            % (json.dumps(song), 700 if dx > 0 else 1100, (700 if dx > 0 else 1100) + dx))


def tap_text(text):
    return "stubbed.on(stubbed.text(%s))" % json.dumps(text)


@scene
def scene_rekordbox(f):
    """An empty library, a rekordbox drive goes in: its lists, covers, tempo and keys, a track with its cues, loop and waveform."""
    f.js(HANDS)
    f.js("(tr('/GUI/ShowBrowseView').state = true, 1)")
    f.until("!!stubbed.text('No Playlists Found')", bool, 20)
    time.sleep(1.5)
    f.shot("rekordbox-before")
    film(f, "rekordbox", [
        (0.7, drive("plug", "REKORDBOX")),
        (3.0, tap_text("Sets")),
        (4.3, tap_text("Friday Warm-Up")),
        (6.0, swipe_row("Slow Tide", -360)),
        (7.0, tap_text("Deck 1")),
        (8.8, "tr('/Engine/Deck1/Play').state = true"),
        (11.2, "tr('/Engine/Deck1/Pads/Pad4/Action').state = true"),
        (11.35, "tr('/Engine/Deck1/Pads/Pad4/Action').state = false"),
        (15.0, "1"),
    ], tail=0.6)


@scene
def scene_streaming(f):
    """The services, one of them (a stand-in with our songs) with its lists and covers, a search, a track that loads and plays."""
    f.js(HANDS)
    f.js("(tr('/GUI/ShowBrowseView').state = true, 1)")
    time.sleep(1.5)
    # The service was open before, as on a unit in use: the first time after a start Engine checks the network, in a dialog.
    for row, there in (("SoundCloud (EngineX)", "Slow Sundays"), ("GIGS", "Collection")):
        f.js("(%s, 1)" % tap_text("Source"))
        f.until("!!stubbed.text(%s)" % json.dumps(row), bool, 20)
        time.sleep(1)
        f.js("(%s, 1)" % tap_text(row))
        f.until("(function () { const ok = stubbed.text('Ok') || stubbed.text('OK'); if (ok) stubbed.on(ok); return !!stubbed.text(%s) && !ok })()" % json.dumps(there), bool, 60, 1)
        time.sleep(1)
    f.js("(%s, 1)" % tap_text("Source"))
    time.sleep(1.2)
    f.js("(stubbed.at(556, 120), 1)")  # the arrow that opens the whole page
    time.sleep(1.5)
    f.shot("streaming-before")
    film(f, "streaming", [
        (1.2, tap_text("SoundCloud (EngineX)")),
        (3.6, tap_text("Peak Time")),
        (6.0, "stubbed.at(121, 40)"),
        (7.0, "stubbed.type('slow', 320)"),
        (9.0, "stubbed.at(1178, 748)"),
        (10.0, swipe_row("Slow Tide", -360)),
        (11.0, tap_text("Deck 1")),
        (13.4, "stubbed.at(209, 258)"),  # a finger on the overview: to where the music is full
        (14.2, "tr('/Engine/Deck1/Play').state = true"),
        (18.4, "1"),
    ], tail=0.5)


@scene
def scene_settings(f):
    """Control Center while a deck plays: settings that are buttons, the size of everything, another language and back."""
    f.js(HANDS)
    f.load(1, "Slow Tide")
    f.load(2, "Red Earth")
    place(f, 1, 61.9)
    place(f, 2, 64.0)
    two_decks(f, 12)
    f.js("(tr('/Engine/Deck1/Play').state = true, 1)")  # the music goes on whatever is changed
    f.shot("settings-before")
    film(f, "settings", [
        (0.6, "stubbed.at(1240, 40)"),
        (1.9, tap_text("Fader Echo")),
        (2.7, tap_text("Quantize")),
        (3.5, tap_text("RGB")),
        (4.5, tap_text("Layout")),
        (5.5, "stubbed.drag(640, 640, 640, 250, 420, 160)"),
        (6.8, tap_text("85%")),
        (8.2, tap_text("100%")),
        (9.4, tap_text("Settings")),
        (10.6, tap_text("\u7b80\u4f53\u4e2d\u6587")),
        (13.0, tap_text("English")),
        (14.8, "stubbed.at(1240, 40)"),
        (17.2, "1"),
    ], tail=0.4)
