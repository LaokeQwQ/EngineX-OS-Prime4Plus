#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh), never shipped: the DJ of the #511 run. It works the real Engine through stem-fx-probe.qml, presses the
pads, and measures each of the four known parts (stem-fx-parts.go) in what the sound card was given. Writes PASS / FAIL lines.

--js runs one expression in the probe of a held sandbox and prints its value; --serve only serves the probe.
"""
import argparse
import glob
import json
import os
import queue
import random
import re
import shutil
import sys
import threading
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
p.add_argument("--port", type=int, default=9120)
p.add_argument("--js", help="run one expression in the probe and print its value")
p.add_argument("--serve", action="store_true")
p.add_argument("--board", default="")
p.add_argument("--root", default="", help="the sandbox's root directory")
p.add_argument("--out", default=".")
p.add_argument("--channels", type=int, default=8)
p.add_argument("--engine", type=int, default=0)
p.add_argument("cases", nargs="*")
a = p.parse_args()
BASE = "http://127.0.0.1:%d" % a.port
if a.js:
    with urllib.request.urlopen(urllib.request.Request(BASE + "/run", data=a.js.encode()), timeout=70) as r:
        print(json.dumps(json.load(r), ensure_ascii=False))
    sys.exit(0)

waiting, answers, seen = queue.Queue(), {}, [0.0]
number = iter(range(1, 1 << 30))


def run(code, seconds=60):
    """One command in the probe: its answer {value} or {error}."""
    i, box = next(number), queue.Queue()
    answers[i] = box
    waiting.put({"id": i, "js": code})
    try:
        return box.get(timeout=seconds)
    except queue.Empty:
        return {"error": "no answer in %d s" % seconds}
    finally:
        answers.pop(i, None)


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def answer(self, value):
        b = json.dumps(value).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def do_GET(self):
        seen[0] = time.time()
        try:
            self.answer(waiting.get(timeout=1.0))
        except queue.Empty:
            self.answer({})

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0)).decode()
        if self.path == "/run":
            return self.answer(run(body))
        v = json.loads(body)
        if v["id"] in answers:
            answers[v["id"]].put(v)
        self.answer({})


ThreadingHTTPServer.allow_reuse_address = True
server = ThreadingHTTPServer(("127.0.0.1", a.port), Handler)
threading.Thread(target=server.serve_forever, daemon=True).start()
if a.serve:
    while True:
        time.sleep(3600)

import numpy as np  # noqa: E402  (the measuring half only)

failures = 0


def say(kind, text, detail=""):
    global failures
    failures += kind == "FAIL"
    line = "%s %s %s%s" % (kind, a.board, text, " | " + str(detail) if detail != "" else "")
    print(line, flush=True)
    with open(a.out + "/results.txt", "a") as f:
        f.write(line + "\n")


def check(ok, text, detail=""):
    say("PASS" if ok else "FAIL", text, detail)
    return bool(ok)


def js(code):
    v = run(code)
    if v.get("error"):
        raise RuntimeError("%s: %s" % (code[:80], v["error"]))
    return v.get("value")


def until(get, ok, seconds, every=0.2):
    end = time.time() + seconds
    while True:
        v = get()
        if ok(v) or time.time() > end:
            return v
        time.sleep(every)


PCM = a.root + "/tmp/pcm.raw"


def frames():
    return os.path.getsize(PCM) // (4 * a.channels)


main_pair = 0


def pcm(start, count, pair=None):
    """What an output pair played (the main one if none is named), as floats: [frames, 2]."""
    pair = main_pair if pair is None else pair
    with open(PCM, "rb") as f:
        f.seek(start * 4 * a.channels)
        x = np.frombuffer(f.read(count * 4 * a.channels), dtype="<i4").reshape(-1, a.channels)
    return x[:, pair * 2:pair * 2 + 2].astype(np.float64) / 2147483648.0


ROWS = "find(o => o.objectName === 'EmbeddedTracklistRowDelegate' && shown(o))"
BEAT = 22704  # stem-fx-parts.go
HZ = {"vocal": 1400.0, "melody": 523.0, "bass": 100.0, "drums": 5000.0}
PARTS = list(HZ)  # in the order of pads 1-4
FIRST, NEXT = 0.80, 0.50  # stem_fx.h: the first repeat, and each following one of the one before
rate = 48000


def rows():
    return js(ROWS + ".map(r => [String(r.modelData.trackId), r.modelData.stems])")


def browse():
    if a.board == "RMZ2":  # its decks play by their platters while the motors are on
        js("[1, 2].map(function (d) { tr('/Engine/Deck' + d + '/ExternalPlatterMotorOn').state = false; return 1 })")
    js("(tr('/GUI/ShowBrowseView').state = true, tapText('Playlists'))")
    time.sleep(0.7)
    js("tapText('Collection')")
    return until(rows, bool, 10)


def stemmed_deck():
    """The test track, analysed and with its Stems, on deck 1. The first run on a work directory makes it: Engine loses the analysis of a short
    track that is done before the deck has it, so fresh copies are loaded until one is analysed. Its drive is kept for the next runs."""
    until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 60, 1)
    time.sleep(2)
    have = browse()
    if not any(r[1] == 3 for r in have):
        for n in range(1, 9):
            js("load('/media/STICK/music/parts-%d.wav', 1)" % n)
            v = until(lambda: js("deck(1)"), lambda v: abs((v["bpm"] or 0) - 126.85) < 0.1, 30, 0.5)  # a busy host needs more than ten for it
            if abs((v["bpm"] or 0) - 126.85) < 0.1:
                break
        if not check(abs((v["bpm"] or 0) - 126.85) < 0.1, "the test track is analysed", "copy %d, %s" % (n, v)):
            return False
        have = browse()
        track = max(have, key=lambda r: int(r[0]))[0] if have else ""  # the newest row
        js("render(%s)" % json.dumps(track))
        have = until(rows, lambda r: any(x[0] == track and x[1] == 3 for x in r), max(120, int(os.environ.get("SFX_TRACK_SECONDS") or 0)), 0.5)
        if not check(any(x[0] == track and x[1] == 3 for x in have), "its Stems are rendered", have):
            return False
    track = [r[0] for r in have if r[1] == 3][0]
    for _ in range(4):
        have = rows() or browse()
        at = [x[0] for x in have].index(track)
        js("(find(o => o.objectName === 'Browser_TrackList')[0].pCurrentIndex.translator.unnormalized = %d, 1)" % at)
        time.sleep(0.3)
        js("(tr('/Client/Librarian/LoadToDeck1').state = true, 1)")
        v = until(lambda: js("deck(1)"), lambda v: v["stemmed"] and v["loaded"], 8, 0.3)
        if v["stemmed"]:
            break
    if v["stemmed"]:
        open(a.out + "/stick.ok", "w").close()
    return check(v["stemmed"] and abs(v["bpm"] - 126.85) < 0.1, "deck 1 has the track with its Stems", v)


def analysed_deck():
    """The test track, analysed, on deck 1: all that Live Stems need. (No Stems are stored on the 64-bit boards here: their processor is on a partition
    that no image has.)"""
    until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 60, 1)
    time.sleep(2)
    browse()
    for n in range(1, 9):
        js("load('/media/STICK/music/parts-%d.wav', 1)" % n)
        v = until(lambda: js("deck(1)"), lambda v: v["loaded"] and abs((v["bpm"] or 0) - 126.85) < 0.1, 20, 0.5)
        if v["loaded"] and abs((v["bpm"] or 0) - 126.85) < 0.1:
            break
    return check(v["loaded"] and abs((v["bpm"] or 0) - 126.85) < 0.1, "deck 1 has the test track", v)


def play(on=True):
    for _ in range(3):
        if js("deck(1)")["playing"] == on:
            return
        js("setPlay(%s)" % ("true" if on else "false"))
        until(lambda: js("deck(1)"), lambda v: v["playing"] == on, 3)


def pads_mode(name):
    js("(tr('/Engine/Deck1/Pads/View').string = %s, 1)" % json.dumps(name))


def ui(q):
    """A setting, as the deck's screen sends it. False: refused."""
    try:
        urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8080/v1/enginex/ui?" + q, method="POST"), timeout=10).read()
        return True
    except urllib.error.HTTPError as e:
        print("refused:", q, e.code, e.read()[:200], flush=True)
        return False


def setting(on):
    ui("stemsFx=%d" % on)
    v = until(lambda: js("[root.scStemsFxOn, globalConfig.scStemsFx]"), lambda v: v == [bool(on)] * 2, 15)
    time.sleep(2.5)  # the hook reads settings.conf at its own pace
    return v == [bool(on)] * 2


# The board's own controller file gets the notes from controller-seq-fixture.c: the MIDI channel of deck 1, the note before pad 1 and the
# note of Shift on that channel (None: Shift is elsewhere).
panel = {"JP21": (4, 14, 28), "JC11": (4, 14, 28), "JC11S": (4, 14, 28), "NH08": (2, 14, 28), "NH10": (2, 14, 28), "JP07": (0, 31, 26), "JP11": (2, 14, None)}.get(a.board)


def note(n, vel, deck=1):
    urllib.request.urlopen("http://127.0.0.1:8098/note?ch=%d&note=%d&vel=%d" % (panel[0] + deck - 1, n, vel), timeout=5).read()


def press(n, shift=False, how=None):
    """Pad n: down and up. Returns the recording's length just before it."""
    at = frames()
    if panel and how != "qml" and not (shift and panel[2] is None):
        if shift:
            note(panel[2], 127)
        note(panel[1] + n, 127)
        note(panel[1] + n, 0)
        if shift:
            note(panel[2], 0)
    else:
        js("[pad(%d, 1.0, %s), pad(%d, 0.0, false)]" % (n, "true" if shift else "false", n))
    return at


def fx(part):
    """The FX pad of a part: pads 5-8, or Shift and its pad on a four-pad deck."""
    n = PARTS.index(part) + 1
    return press(n + 4) if js("Config.device.hardwarePadsCount") > 4 else press(n, True)


def all_on():
    for n, on in enumerate(js("parts()"), 1):
        if not on:
            press(n)
    until(lambda: js("parts()"), all, 3)
    time.sleep(0.3)


def level(x, hz, width=0.04):
    """How loud a tone is over time: one value every 5 ms."""
    n, hop = int(rate * width), rate // 200
    w = np.hanning(n)
    t = np.exp(-2j * np.pi * hz * np.arange(len(x)) / rate) * x
    return np.abs(np.array([np.dot(t[i:i + n], w) for i in range(0, len(x) - n, hop)])) * 2 / w.sum()


def loud(x, hz):
    return float(np.sqrt(np.mean(level(x, hz) ** 2))) if len(x) > rate // 10 else 0.0


DARK = [1.0, 0.72, 0.58, 0.49, 0.42, 0.37]  # stem_fx.h: each repeat's one-pole low-pass


def curve(hz):
    """How loud the first six repeats of a tone are, against the part (stem_fx.h)."""
    w = 2 * np.pi * hz / rate_track
    return [FIRST * NEXT ** m * float(abs(c / (1 - (1 - c) * np.exp(-1j * w)))) for m, c in enumerate(DARK)]


def heard_echo(x, hz, beat, turn=0.0):
    """The press in the sound itself (how long it takes to be heard depends on how busy the host is): where the part went out, in beats from
    the start; how far that and the repeats' levels are from what was played; each repeat's level; and how many ms the repeats are beside the beat.
    turn: so many beats before that the part was already fading, by a knob: they are not looked at."""
    env, per = level(x, hz, 0.02 if hz > 500 else 0.05), beat / (rate // 200)
    t, first = np.arange(len(env)), env[:int(per)]

    def before(at):  # the part as it was, one beat long, again and again
        return np.interp(np.mod(at, per), np.arange(len(first)), first)
    was = before(t)
    on = was > 0.3 * was.max()

    def gain(o):
        m = np.floor((t - o) / per)
        return np.where(t < o, 1.0, np.where(m < 10, FIRST * NEXT ** np.maximum(m, 0), 0.0))
    def misses(o):
        s = on & ((t < o - turn * per) | (t >= o))
        return float(np.sqrt(np.mean((env[s] - gain(o)[s] * was[s]) ** 2))) / was.max()
    tries = [(misses(o), o) for o in np.arange((0.9 + turn) * per, len(env) - 6 * per)]
    misfit, out = min(tries)
    out = float(np.median([o for m, o in tries if m < misfit + 0.004 and abs(o - out) < per]))  # between two hits of the drums any moment fits
    levels = []
    for m in range(6):
        s = (t >= out + m * per) & (t < out + (m + 1) * per)
        if hz == HZ["drums"]:  # 20 ms long: their height
            levels.append(float(env[s].max() / first.max()))
            continue
        s &= on & (t >= out + m * per + 8) & (t < out + (m + 1) * per - 8)
        levels.append(float(np.sum(env[s] * was[s]) / np.sum(was[s] ** 2)) if s.any() else 0.0)
    s = (t > out + 0.1 * per) & (t < out + 3 * per)
    beside = max(range(-40, 41), key=lambda k: float(np.corrcoef(env[s] / gain(out)[s], before(t[s] + k))[0, 1])) * 5 if hz in (1400.0, 5000.0) else 0
    return out / per, misfit, levels, -beside


def clicks(x):
    """The loudest 5 ms above 9 kHz, where the test track has nothing."""
    n = rate // 200
    y = x[:len(x) // n * n].reshape(-1, n) * np.hanning(n)
    f = np.abs(np.fft.rfft(y, axis=1))
    return float(f[:, int(9000 * n / rate) + 2:].max() / n)


def keep(name, start, count):
    """What the deck played, as a WAV for a person to listen to."""
    import wave
    x = np.clip(pcm(start, count) * 32767, -32768, 32767).astype("<i2")
    with wave.open("%s/%s.wav" % (a.out, name), "wb") as w:
        w.setnchannels(2)
        w.setsampwidth(2)
        w.setframerate(rate)
        w.writeframes(x.tobytes())


def db(x):
    return "%.1f dB" % (20 * np.log10(max(x, 1e-9)))


def seek(share):
    js("(tr('/Engine/Deck1/Track/SetSongPosition').value = %.4f, 1)" % share)
    time.sleep(0.3)


def fx_on():
    if not js("root.scStemsFxOn"):
        setting(1)


def ready():
    """Playing in the Stems pad mode with every part on, near the start of the track."""
    pads_mode("STEMS")
    play()
    all_on()
    seek(0.03)


def wait(beats, speed=1.0):
    """Until so many beats more were played: on a busy host that takes longer than they last."""
    end = frames() + int((beats * BEAT / speed) + rate / 4)
    until(frames, lambda n: n >= end, 60, 0.1)


rate_track = 48000
CASES = {}


def case(f):
    CASES[f.__name__[5:]] = f
    return f


@case
def case_ready():
    """Only the deck, playing, with its Stems pads: for a held sandbox."""
    ready()


@case
def case_off():
    """The setting off, as it is by default: pads 5-8 do nothing, pads 1-4 are plain mutes, the screen has four empty tiles."""
    ready()
    check(js("[root.scHasStemsFx, root.scStemsFx, globalConfig.scStemsFx, Planck.stemsFxFeature]") == [True, False, False, False], "off by default, and Engine's own is off")
    js("shot('off')")
    if js("Config.device.hardwarePadsCount") > 4:
        time.sleep(1.2)
        at = press(5)
        wait(2.5)
        x = pcm(at - 2 * BEAT, 4 * BEAT)[:, 0]
        ok = [abs(loud(x[2 * BEAT:], HZ[k]) / loud(x[:2 * BEAT], HZ[k]) - 1) < 0.2 for k in PARTS]
        check(all(ok) and js("parts()") == [True] * 4, "off: pad 5 does nothing", js("parts()"))
    seek(0.03)
    time.sleep(1)
    at = press(1)
    until(lambda: js("parts()"), lambda v: not v[0], 5, 0.05)
    wait(3)
    x = pcm(frames() - 2 * BEAT, 2 * BEAT)[:, 0]
    check(loud(x, 1400) < 0.003 * loud(x, 523) and loud(x, 523) > 0.003 and js("parts()") == [False, True, True, True], "off: pad 1 is a plain mute",
          "vocal %s, melody %s, %s" % (db(loud(x, 1400)), db(loud(x, 523)), js("parts()")))
    CASES["plain_click"] = clicks(pcm(at, frames() - at)[:, 0])
    press(1)
    all_on()


@case
def case_settings():
    """The row in Profile, Playback: where a DJ finds it, and a finger on it switches it."""
    setting(0)
    row = "find(o => o.text === 'Stems FX Pads' && 'font' in o)"
    if not check(until(lambda: js("openPlayback()"), lambda v: v == 1, 30, 1) == 1, "Profile, Playback has the row", js("texts().map(t => t[0]).slice(0, 40)")):
        js("(PlanckGUI.views.controlCenter.close(), 1)")
        return
    js("(function () { const f = PlanckGUI.views.controlCenter.currentFlickable, y = %s[0].mapToItem(scene, 0, 0).y;"
       " f.contentY = Math.max(0, Math.min(f.contentHeight - f.height, f.contentY + y - 400)); return y })()" % row)
    time.sleep(1)
    near = js("(function () { const y = %s[0].mapToItem(scene, 0, 0).y; return texts().filter(t => Math.abs(t[2] - y) < 130).map(t => t[0]) })()" % row)
    say("INFO", "the row and its neighbours", near)
    say("INFO", "a finger on its switch", js("tapSwitch('Stems FX Pads')"))
    v = until(lambda: js("[root.scStemsFxOn, globalConfig.scStemsFx]"), lambda v: v == [True, True], 10)
    check(v == [True, True], "a tap on the row switches it on", v)
    js("shot('settings')")
    time.sleep(1)
    say("INFO", "a finger on its switch", js("tapSwitch('Stems FX Pads')"))
    v = until(lambda: js("[root.scStemsFxOn, globalConfig.scStemsFx]"), lambda v: v == [False, False], 10)
    check(v == [False, False], "and another one off", v)
    js("(PlanckGUI.views.controlCenter.close(), 1)")
    time.sleep(1)


@case
def case_echo():
    """Every part: gone at the press, its echo on the beat and quieter each time, over after ten beats, the other parts as loud as before."""
    check(setting(1), "the setting reaches the screen and the controller")
    ready()
    js("shot('on')")
    say("INFO", "lights of pads 1-8", js("[1,2,3,4,5,6,7,8].map(n => lights[n])"))
    if js("Config.device.hardwarePadsCount") > 4:
        v = js("[1,2,3,4,5,6,7,8].map(n => lights[n])")
        check(v[4:] == ["#74641b"] * 4 and v[0] not in (None, "#000000", "black", "#74641b"), "pads 5-8 have the waiting colour of Engine's own Stems FX", v)
    labels = js("find(o => o.objectName === 'Deck_Pad_Label' && shown(o)).map(o => o.text)")
    say("INFO", "pad names on the screen", labels)
    if js("Config.device.hardwarePadsCount") > 4 and labels:
        check([x for x in labels if x.endswith(" FX")][:4] == ["Vocal FX", "Melody FX", "Bass FX", "Drums FX"], "the screen names the FX pads", labels)
    echoes("key lock", PARTS)
    check(js("parts()") == [True] * 4, "the normal pads bring the parts back", js("parts()"))


@case
def case_pads():
    """Every press switches its part, whatever came before: the pad itself, another one, two at once, the FX pad. A Mixstream Pro Go with r4:
    "sometimes a stem won't mute when pressing a single pad" (#513)."""
    check(setting(1), "the setting reaches the screen and the controller")
    ready()
    say("INFO", "the deck", [js("deck(1)"), js("get('/Engine/Deck1/Track/TrackPosition')"), js("parts()")])
    say("INFO", "what Engine calls a pad", js("[1, 2].map(n => { const t = tr('/Engine/Deck1/Pads/Pad' + n + '/Action'); return [String(t), t ? t.valueType : '', t ? t.state : ''] })"))
    want, wrong, count = [True] * 4, [], 0

    def step(name, *presses):
        nonlocal count
        for kind, n in presses:
            if kind == "fx":
                fx(PARTS[n - 1])
            elif kind == "both" and panel:  # this pad and the next, down together
                for v in (127, 0):
                    note(panel[1] + n, v)
                    note(panel[1] + n + 1, v)
                want[n] = not want[n]
            else:
                press(n)
            want[n - 1] = not want[n - 1]
            count += 1
            got = until(lambda: js("parts()"), lambda v: v == want, 1.5, 0.05)
            if got != want:
                wrong.append("%s: %s pad %d, heard %s instead of %s" % (name, kind, n, got, want))
                want[:] = got

    for n in (1, 2, 3, 4):
        step("plain twice", ("plain", n), ("plain", n))
        step("FX, then plain", ("fx", n), ("plain", n))
        step("plain, then FX", ("plain", n), ("fx", n))
        step("FX twice", ("fx", n), ("fx", n))
        step("plain after FX twice", ("plain", n), ("plain", n))
    for n in (1, 2, 3):
        step("two at once", ("both", n), ("both", n))
        step("one after two at once", ("plain", n), ("plain", n))
    r = random.Random(513)
    step("mixed", *[(r.choice(("plain", "plain", "fx")), r.randint(1, 4)) for _ in range(120)])
    check(not wrong, "every one of %d presses switches its part" % count, "%d did not: %s" % (len(wrong), "; ".join(wrong[:6])))
    all_on()


# Engine's own state of a deck's parts (StemAccessSource, engine_ui_hook.c ls_sas_*): what is played now and next (0 the plain track, 1 its
# parts), the four switches, and the place and the end the choice between the two goes by.
SAS = {"gen1": 0x2c905a8 - 8, "gen2": 0x2d11d60 - 8, "az04": 0x2e2f840 - 16}  # its class table in the three builds
WIDE = a.board in ("JP24", "RMZ2")  # the 64-bit build
# Where its fields are: 32-bit, 64-bit.
FIELD = {k: v[WIDE] for k, v in {"now": (0x64, 0xa0), "next": (0x68, 0xa8), "track": (0x6c, 0xb0), "parts": (0x70, 0xb8), "on": (0x14, 0x20), "end": (0x1f8, 0x268),
                                 "place": (0x1fc, 0x26c), "stems": (0x200, 0x270), "ready": (0x204, 0x278), "silent": (0x205, 0x279)}.items()}
GAIN = (0x11c, 0x154, 0x18c, 0x1c4) if WIDE else (0xc4, 0xf4, 0x124, 0x154)  # where each part's gain is going; the one applied now is before it


def engine_parts():
    """The addresses of the decks' StemAccessSource objects in the running Engine."""
    with open(a.root + "/proc/%d/maps" % a.engine) as f:
        maps = [l.split() for l in f]
    base = min(int(m[0].split("-")[0], 16) for m in maps if m[-1].endswith("/usr/Engine/Engine"))
    want, found, word = base + SAS["az04" if WIDE else "gen2" if a.board in ("JP21", "JC11S", "NH10") else "gen1"], [], 8 if WIDE else 4
    with open(a.root + "/proc/%d/mem" % a.engine, "rb", 0) as f:
        for m in maps:
            if not m[1].startswith("rw") or (len(m) > 5 and m[5].startswith("/")):
                continue
            lo, hi = (int(x, 16) for x in m[0].split("-"))
            try:
                f.seek(lo)
                b = np.frombuffer(f.read((hi - lo) & ~7), dtype="<u%d" % word)
            except (OSError, ValueError):
                continue
            found += [lo + word * int(i) for i in np.flatnonzero(b == want)]
    return found


def engine_part_state(at):
    with open(a.root + "/proc/%d/mem" % a.engine, "rb", 0) as f:
        f.seek(at)
        b = f.read(0x300)
    u, i, g = (np.frombuffer(b, dtype=t) for t in ("<u4", "<i4", "<f4"))
    f = {k: v // 4 for k, v in FIELD.items()}
    return {"now": int(u[f["now"]]), "next": int(u[f["next"]]), "readers": [bool(u[f[k]]) for k in ("track", "parts")], "on": [bool(x) for x in b[FIELD["on"]:FIELD["on"] + 4]],
            "end": int(i[f["end"]]), "place": int(i[f["place"]]), "stems": int(u[f["stems"]]), "ready": b[FIELD["ready"]], "silent": b[FIELD["silent"]],
            "gain": [round(float(g[k // 4]), 3) for k in GAIN], "applied": [round(float(g[k // 4 - 1]), 3) for k in GAIN]}  # the gain a part is played at now, on its way to `gain`


@case
def case_mutes():
    """After a pad, are the parts really what is played? Engine takes a part's gain down at once, but it only changes from the whole track to the
    parts if the start of the Stems is in memory at that moment, and it does not ask again before the next pad. It holds 104 pieces of 0.3 s and
    takes the first one that is free; the start is kept, also while Stems FX reads along with the deck (#513)."""
    ready()
    press(1)
    time.sleep(0.5)
    mine = [x for x in engine_parts() if engine_part_state(x)["on"] != [True] * 4 and engine_part_state(x)["stems"] == 1]
    if not check(len(mine) == 1, "the deck's own parts are found in Engine", len(mine)):
        return
    sas = mine[0]
    for on in (0,) if WIDE else (1, 0):  # the 64-bit models have Engine's own Stems FX, not this setting
        check(setting(on) or not on, "Stems FX %s" % ("on" if on else "off"))
        for how, rest in [("right away", 1.0)] * 3 + [("after 40 seconds of the whole track", 40.0)] * int(os.environ.get("SFX_LONG", "2")):
            all_on()
            seek(0.03)
            time.sleep(rest)
            before, t, pad = engine_part_state(sas), time.time(), 1 + int(rest) % 4
            press(pad)
            v = until(lambda: engine_part_state(sas), lambda v: v["now"] == 1 and v["on"] != [True] * 4, 2.0, 0.005)
            took, then = int(1000 * (time.time() - t)), ""
            if v["now"] != 1:
                press(pad % 4 + 1)
                w = until(lambda: engine_part_state(sas), lambda v: v["now"] == 1, 2.0, 0.005)
                then = "; the next pad, and %s" % ("both are out" if w["now"] == 1 else "still the whole track")
                press(pad % 4 + 1)
            check(v["now"] == 1 and v["on"][[0, 3, 1, 2][pad - 1]] is False, "Stems FX %s, a pad %s: the part goes out" % ("on" if on else "off", how),
                  "%d ms" % took if v["now"] == 1 else "%s, before it %s%s" % (v, before, then))
    setting(0)


def engine_on(state):
    return [state["on"][k] for k in (0, 3, 1, 2)]  # Engine: vocal, bass, drums, melody


def agree(sas, deck=1):
    """What the pads show, Engine's switches, what is played, and the gains that are really applied: one line for each contradiction."""
    v, lights = engine_part_state(sas), js("[1, 2, 3, 4].map(n => { const t = tr('/Engine/Deck%d/Pads/Pad' + n + '/BackgroundActive'); return !!(t && t.state) })" % deck)
    on, bad = engine_on(v), []
    if lights != on:
        bad.append("the lights say %s, Engine %s" % (lights, on))
    if not all(on) and v["now"] != 1:
        bad.append("%s, but the whole track plays" % on)
    applied = [round(v["applied"][k], 2) for k in (0, 3, 1, 2)]
    if not all(on) and applied != [float(x) for x in on]:
        bad.append("%s, but the parts are applied at %s" % (on, applied))
    return bad, on, v


@case
def case_fresh():
    """A pad right after a load, from the moment the pads light up, also with a part still out from the last track: it does what it shows."""
    ready()
    press(1)
    time.sleep(0.5)
    mine = [x for x in engine_parts() if engine_part_state(x)["on"] != [True] * 4 and engine_part_state(x)["stems"] == 1]
    if not check(len(mine) == 1, "the deck's own parts are found in Engine", len(mine)):
        return
    gaps = []
    sas, wrong, r, end = mine[0], [], random.Random(int(os.environ.get("SFX_SEED", "1"))), time.time() + int(os.environ.get("SFX_MONKEY", "50"))
    n = 0
    while time.time() < end:
        n += 1
        keep_out, wait_, pad = r.random() < 0.4, r.choice((0, 0.05, 0.1, 0.2, 0.3, 0.5, 0.8)), r.randint(1, 4)
        if not keep_out:
            all_on()
        play(False)
        js("load('/media/STICK/music/other.wav', 1)")
        until(lambda: js("deck(1)"), lambda v: v["loaded"] and not v["stemmed"], 10, 0.05)
        if r.random() < 0.5:
            press(r.randint(1, 4))  # a pad while the deck has no Stems
        before, trail, last, t = engine_part_state(sas), [], None, time.time()
        js("(tr('/Client/Librarian/LoadToDeck1').state = true, tr('/Engine/Deck1/Play').state = true, 1)")
        lit = there = stemmed = 0
        pressed, mode_ = 0, r.choice(("time", "light", "light"))
        while time.time() < t + 3.0:
            v = engine_part_state(sas)
            now = (v["stems"], v["readers"][1], v["now"], v["next"], v["ready"], v["silent"], tuple(v["on"]))
            if now != last:
                trail.append((int(1000 * (time.time() - t)), now))
                last = now
            flag, light = js("[deck(1).stemmed, tr('/Engine/Deck1/Pads/Pad1/State').state && tr('/Engine/Deck1/Pads/Pad1/BackgroundActive').state]")
            lit, stemmed = lit or (light and int(1000 * (time.time() - t))), stemmed or (flag and int(1000 * (time.time() - t)))
            if v["stems"] == 1 and not there:
                there = int(1000 * (time.time() - t))
            if not pressed and lit and (mode_ == "light" or time.time() - t > wait_):
                press(pad)
                pressed = int(1000 * (time.time() - t))
            time.sleep(0.003)
        wait_ = pressed / 1000
        play()
        time.sleep(0.5)
        bad, on, v = agree(sas)
        want = list(engine_on(before))
        want[pad - 1] = not want[pad - 1]
        if on != want and not (keep_out and on == [k != pad for k in (1, 2, 3, 4)]):  # a load may bring every part back
            bad.append("%s instead of %s" % (on, want))
        if bad:
            wrong.append((bad, "pad %d %.2f s after the load, kept out %s, lit %s there %s" % (pad, wait_, keep_out, lit, there), before, trail, v))
        gaps.append((stemmed, lit, there, pressed, [k + 1 for k, x in enumerate(on) if not x], pad))
        if n <= 2:
            say("INFO", "load %d" % n, ["pad %d %.2f s" % (pad, wait_), before["on"], trail, on])
    for x in wrong[:6]:
        say("INFO", "wrong", x)
    say("INFO", "ms after the load: Stemmed, pad 1 lit, Stems ready, pressed; the parts that are out, the pad", gaps)
    check(not wrong, "pads right after a load", "%d of %d wrong" % (len(wrong), n))


@case
def case_two():
    """The pads of both decks, one after the other and together: each switches its own deck's part, and that is what is played."""
    ready()
    js("(tr('/Client/Librarian/LoadToDeck2').state = true, 1)")
    v = until(lambda: js("deck(2)"), lambda v: v["loaded"] and v["stemmed"], 10, 0.3)
    js("(tr('/Engine/Deck2/Pads/View').string = 'STEMS', tr('/Engine/Deck2/Play').state = true, 1)")
    time.sleep(1.5)
    say("INFO", "deck 2", js("deck(2)"))
    all_ = [x for x in engine_parts() if engine_part_state(x)["stems"] == 1 and engine_part_state(x)["readers"] == [True, True]]
    if not check(len(all_) == 2, "both decks' parts are found", len(all_)):
        return
    ch = panel[0]

    def hit(deck, n):
        for v in (127, 0):
            urllib.request.urlopen("http://127.0.0.1:8098/note?ch=%d&note=%d&vel=%d" % (ch + deck - 1, panel[1] + n, v), timeout=5).read()
    hit(1, 1)
    time.sleep(0.8)
    one = next((x for x in all_ if engine_part_state(x)["on"] != [True] * 4), None)
    if not check(one is not None, "deck 1's pad reaches its deck", [engine_part_state(x)["on"] for x in all_]):
        return
    sas = {1: one, 2: next(x for x in all_ if x != one)}
    hit(1, 1)
    r, wrong, n, end = random.Random(int(os.environ.get("SFX_SEED", "1"))), [], 0, time.time() + int(os.environ.get("SFX_MONKEY", "50"))
    want = {1: [True] * 4, 2: [True] * 4}
    while time.time() < end:
        for deck in r.choice(((1,), (2,), (1, 2), (2, 1))):
            k = r.randint(1, 4)
            hit(deck, k)
            want[deck][k - 1] = not want[deck][k - 1]
            n += 1
        time.sleep(r.choice((0.7, 0.9, 2.0)))
        for deck in (1, 2):
            bad, on, v = agree(sas[deck], deck)
            if bad or on != want[deck]:
                wrong.append((deck, bad, on, want[deck], v))
                want[deck] = list(on)
    for x in wrong[:6]:
        say("INFO", "wrong", x)
    check(not wrong, "pads of both decks", "%d wrong of %d presses" % (len(wrong), n))


@case
def case_slow():
    """Stems on slow storage: SFX_SLOW ms (250) for every read of their file. Engine asks for a piece of them, a third of a second long, where the
    deck is, and plays the whole track until it is there; by then the deck may be gone. A part has to go out all the same, wherever in a piece the
    pad comes (#513: "sometimes a stem won't mute when pressing a single pad")."""
    ready()
    press(1)
    time.sleep(0.5)
    mine = [x for x in engine_parts() if engine_part_state(x)["on"] != [True] * 4 and engine_part_state(x)["stems"] == 1]
    if not check(len(mine) == 1, "the deck's own parts are found in Engine", len(mine)):
        return
    slow, r, end = int(os.environ.get("SFX_SLOW", "250")), random.Random(int(os.environ.get("SFX_SEED", "1"))), int(os.environ.get("SFX_MONKEY", "50"))
    for lock in (True, False):
        all_on()
        key_lock(lock)
        press(1)  # without key lock the hook asks Engine for a deck's place from the first pad on
        time.sleep(1)
        open(a.root + "/tmp/slow.txt", "w").write(str(slow))
        took, until_ = [], time.time() + end / 2
        while time.time() < until_:
            all_on()
            if r.random() < 0.5:
                seek(r.uniform(0.05, 0.8))
            time.sleep(r.uniform(0.6, 1.3))
            t = time.time()
            press(r.randint(1, 4))
            v = until(lambda: engine_part_state(mine[0]), lambda v: v["now"] == 1, 4.0, 0.005)
            took.append(int(1000 * (time.time() - t)) if v["now"] == 1 else 9999)
        open(a.root + "/tmp/slow.txt", "w").write("0")
        took.sort()
        late = [x for x in took if x > 1200]
        check(took and not late, "%d ms a read, key lock %s: the part goes out after every one of %d presses" % (slow, "on" if lock else "off", len(took)),
              "%d late or never (9999), all in ms: %s" % (len(late), took))
        time.sleep(1)
    key_lock(True)
    if a.board not in KNOBS:
        return
    # The same by an EQ knob, with Stems EQ Mode and Stems FX on.
    setting(1)
    stems_eq(1)
    took, until_ = [], time.time() + end / 2
    while time.time() < until_:
        which = r.choice((4, 6, 8))
        open(a.root + "/tmp/slow.txt", "w").write("0")
        centre()
        open(a.root + "/tmp/slow.txt", "w").write(str(slow))
        if r.random() < 0.5:
            seek(r.uniform(0.05, 0.8))
        time.sleep(r.uniform(0.6, 1.3))
        turn(which, 64, 0, 0.1)
        t = time.time()
        v = until(lambda: engine_part_state(mine[0]), lambda v: v["now"] == 1, 6.0, 0.005)
        took.append(int(1000 * (time.time() - t)) if v["now"] == 1 else 9999)
    open(a.root + "/tmp/slow.txt", "w").write("0")
    took.sort()
    late = [x for x in took if x > 1200]
    check(took and not late, "%d ms a read, by an EQ knob: the part goes out after every one of %d turns" % (slow, len(took)), "%d late or never (9999), all in ms after the knob is down: %s" % (len(late), took))
    centre()
    stems_eq(0)


@case
def case_rendered():
    """A track that is on the deck, playing, while its Stems are made: afterwards every pad is heard at once, without loading it again (#513)."""
    pads_mode("STEMS")
    for on in (0, 1):
        setting(on)
        n = 3 + on
        js("load('/media/STICK/music/parts-%d.wav', 1)" % n)
        v = until(lambda: js("deck(1)"), lambda v: v["loaded"] and not v["stemmed"] and abs((v["bpm"] or 0) - 126.85) < 0.1, 40, 0.5)
        if not check(v["loaded"] and not v["stemmed"] and abs((v["bpm"] or 0) - 126.85) < 0.1, "a track without Stems is on the deck", v):
            return
        play()
        seek(0.1)
        time.sleep(3)
        have = browse()
        track = max(have, key=lambda r: int(r[0]))[0]
        js("render(%s)" % json.dumps(track))
        v = until(lambda: js("deck(1)"), lambda v: v["stemmed"], 60, 0.1)
        at = js("get('/Engine/Deck1/Track/TrackPosition')")["string"]
        if not check(v["stemmed"], "its Stems are made while it plays", [v, rows()]):
            return
        until(rows, lambda r: any(x[0] == track and x[1] == 3 for x in r), 60, 0.5)
        mine = [x for x in engine_parts() if engine_part_state(x)["stems"] and engine_part_state(x)["readers"] == [True, True]]
        say("INFO", "Stems FX %d: Stems there at %s, now at %s" % (on, at, js("get('/Engine/Deck1/Track/TrackPosition')")["string"]), [engine_part_state(x) for x in mine])
        if len(mine) != 1:
            return
        sas = mine[0]
        for i, rest in enumerate((1.0, 5.0, 12.0, 20.0, 5.0, 20.0)):
            all_on()
            time.sleep(rest)
            before, t, pad = engine_part_state(sas), time.time(), 1 + i % 4
            press(pad)
            v = until(lambda: engine_part_state(sas), lambda v: v["now"] == 1 and v["on"] != [True] * 4, 2.0, 0.005)
            took, then = int(1000 * (time.time() - t)), ""
            if v["now"] != 1:
                press(pad % 4 + 1)
                w = until(lambda: engine_part_state(sas), lambda v: v["now"] == 1, 2.0, 0.005)
                then = "; the next pad, and %s" % ("both are out" if w["now"] == 1 else "still the whole track")
                press(pad % 4 + 1)
            check(v["now"] == 1, "Stems FX %d, %d s after the last pad: the part goes out" % (on, rest), "%d ms" % took if v["now"] == 1 else "%s, before it %s%s" % (v, before, then))
    setting(0)


KNOBS = {"JP21": 0, "JC11": 0, "JC11S": 0, "NH08": 0, "NH10": 0}  # the MIDI channel of mixer channel 1; high 4, mid 6, low 8


def knob(cc, value):
    urllib.request.urlopen("http://127.0.0.1:8098/cc?ch=%d&cc=%d&val=%d" % (KNOBS[a.board], cc, value), timeout=5).read()


@case
def case_knobs():
    """Pads and EQ knobs together: a knob that trembles by one step does not undo a pad, in EQ mode and in Stems EQ mode (#513)."""
    if a.board not in KNOBS:
        return say("INFO", "no EQ knobs on this board")
    for on in (0, 1):
        ready()
        ui("stemsEqMode=%d" % on)
        mode = until(lambda: js("(function () { const t = tr('/Engine/Mixer/Channel1/ChannelStrip/Mode'); return t ? [t.index, t.string] : null })()"), lambda v: v and v[0] == on, 10)
        check(bool(mode) and mode[0] == on, "Stems EQ Mode %s" % ("on" if on else "off"), mode)
        for cc in (4, 6, 8):
            knob(cc, 64)
        time.sleep(1)
        all_on()
        want, wrong, r = [True] * 4, [], random.Random(5)
        for n in range(48):
            pad = r.randint(1, 4)
            shake = [(cc, v) for cc in (4, 6, 8) for v in (r.choice((63, 65)), 64)]
            r.shuffle(shake)
            if n % 3 == 0:
                for cc, v in shake[:3]:
                    knob(cc, v)
            press(pad)
            want[pad - 1] = not want[pad - 1]
            for cc, v in shake:
                knob(cc, v)
            time.sleep(0.35)
            got = js("parts()")
            if got != want:
                wrong.append("press %d, pad %d: %s instead of %s" % (n, pad, got, want))
                want = list(got)
        check(not wrong, "Stems EQ Mode %s: 48 pads with trembling knobs" % ("on" if on else "off"), "%d wrong: %s" % (len(wrong), "; ".join(wrong[:6])))
        for cc in (4, 6, 8):
            knob(cc, 64)
        all_on()
        if on:  # a knob turned down and up again takes its part along
            seen_ = []
            for cc in (4, 6, 8):
                row = [cc]
                for v in (64, 40, 0, 20, 64, 90, 64):
                    knob(cc, v)
                    time.sleep(0.25)
                    row.append((v, js("parts()"), [round(x, 2) for x in gains()]))
                seen_.append(row)
            for row in seen_:
                say("INFO", "knob %d" % row[0], row[1:])
    ui("stemsEqMode=0")


def turn(cc, a_, b_, seconds=0.2):
    """A knob from one of its steps to another, as a hand does it: some of the steps between them, too."""
    n = max(1, int(seconds / 0.02))
    at = frames()
    for i in range(1, n + 1):
        knob(cc, round(a_ + (b_ - a_) * i / n))
        time.sleep(0.02)
    return at


def stems_eq(on):
    ui("stemsEqMode=%d" % on)
    v = until(lambda: js("(function () { const t = tr('/Engine/Mixer/Channel1/ChannelStrip/Mode'); return t ? t.index : null })()"), lambda v: v == on, 10)
    return check(v == on, "Stems EQ Mode %s" % ("on" if on else "off"), v)


def stems_pads():
    pads_mode("STEMS")
    time.sleep(0.7)  # until the pads say what the parts are: a pad is pressed for each one that looks out


def centre():
    stems_pads()
    for cc in (4, 6, 8):
        for v in (0, 30, 64, 80, 64):  # through the middle: Engine lets a knob wait until it passes the level the part has
            knob(cc, v)
            time.sleep(0.03)
    all_on()


def holes(e):
    """How long, in ms, a level stays below 0.95, each time it does."""
    edge = np.diff(np.concatenate(([0], (e < 0.95).astype(int), [0])))
    return [int(b - a_) * 5 for a_, b in zip(np.flatnonzero(edge == 1), np.flatnonzero(edge == -1))]


def shares(x, hz):
    """As quarters, for any part: [(beat, share of its first beat)]. The drums, whose hits are 20 ms long, by the height of the hits in each beat."""
    env, per = level(x, hz, 0.02 if hz > 500 else 0.05), BEAT / (rate // 200)
    if hz == HZ["drums"]:
        return [(b, float(env[int(b * per):int((b + 1) * per)].max() / env[:int(per)].max())) for b in range(1, int(len(env) / per))]
    was = np.interp(np.mod(np.arange(len(env)), per), np.arange(int(per)), env[:int(per)])
    out = []
    for q in range(4, int(len(env) / per * 4)):
        s = slice(int(q * per / 4), int((q + 1) * per / 4))
        if was[s].mean() > 0.3 * was.max():
            out.append((q / 4, float(np.sum(env[s] * was[s]) / np.sum(was[s] ** 2))))
    return out


@case
def case_knobfx():
    """Stems EQ Mode and Stems FX together (#513, #511): an EQ knob turned all the way down takes its parts out (high: vocal, mid: melody and bass,
    low: drums) and leaves the pad's echo, on the beat; up again they are back at once. With Stems FX off the knob is a plain fade. One echo, not
    many, from a knob that trembles at its end."""
    if a.board not in KNOBS:
        return say("INFO", "no EQ knobs on this board")
    knobs = {"high": (4, ["vocal"]), "mid": (6, ["melody", "bass"]), "low": (8, ["drums"])}

    def down(how, name, beats=14.5, before=None, after=None):
        cc, mine = knobs[name]
        ready()
        time.sleep(2)
        if before:
            before()
        at = turn(cc, 64, 0)
        out = until(lambda: js("parts()"), lambda v: not any(v[PARTS.index(p)] for p in mine), 5, 0.05)
        check(out == [p not in mine for p in PARTS], "%s, %s knob: it takes out %s, and nothing else" % (how, name, " and ".join(mine)), out)
        if after:
            after(cc)
        wait(beats)
        x = pcm(at - 3 * BEAT, frames() - at + 3 * BEAT)
        keep("knob-%s-%s" % (how.replace(", ", "-").replace(" ", "-"), name), at - 3 * BEAT, len(x))
        return cc, mine, x[:, 0]

    def echo_of(how, name, mine, x, seams=None):
        seams = x[:2 * BEAT] if seams is None else seams
        for part in mine:
            hz, text = HZ[part], "%s, %s knob, %s" % (how, name, part)
            o, misfit, got, beside = heard_echo(x, hz, BEAT, 1.0)
            off, far = (0.2, 0.15) if part == "drums" else (0.10, 0.08)
            check(misfit < far and all(abs(g / c - 1) < off for g, c in zip(got, curve(hz))), text + ": each repeat is as loud as the pad's",
                  "%s of the part, misfit %.3f, out %.1f beats after the turn began" % (" ".join("%.3f" % g for g in got), misfit, o - 3))
            if part in ("vocal", "drums"):
                check(abs(beside) <= 10, text + ": the repeats are on the beat", "%d ms beside it" % beside)
            tail = x[int((o + 10.4) * BEAT):int((o + 13.4) * BEAT)]
            check(loud(tail, hz) < 0.003 * loud(x[:2 * BEAT], hz) + 1e-6, text + ": silent after ten beats", db(loud(tail, hz)))
        for other in ("melody", "bass"):
            if other not in mine:
                e, b = level(x[int((o - 1) * BEAT):int((o + 8) * BEAT)], HZ[other], 0.05), level(seams, HZ[other], 0.05)
                was = np.median(b)
                dips, before = holes(e / was), holes(b / was)  # in a loop the tones dip at every seam, some rounds deeper than others, without any echo too
                ok = len(dips) <= len(before) + 2 and max(dips, default=0) <= max(before) + 10 if before else not dips
                check(ok and e.max() < 1.05 * was, "%s, %s knob: %s plays on" % (how, name, other),
                      "%.2f to %.2f of its level; ms of each dip %s, before the turn %s" % (e.min() / was, e.max() / was, dips, before))

    def back(how, name):
        """Up again 1.6 beats after it went out."""
        cc, mine = knobs[name]
        ready()
        time.sleep(2)
        at = turn(cc, 64, 0)
        wait(1.6)
        up = frames()
        turn(cc, 0, 64, 0.1)
        wait(6)
        on = js("parts()")
        x = pcm(at - 3 * BEAT, frames() - at + 3 * BEAT)[:, 0]
        for part in mine:
            q = shares(x, HZ[part])
            rang = [v for b, v in q if 4 <= b < (up - at) / BEAT + 3 and 0.35 < v < 0.9]
            tail = [v for b, v in q if b > (up - at) / BEAT + 3 + 1.5]
            check(on == [True] * 4 and len(rang) >= 1 and tail and all(abs(v - 1) < (0.2 if part == "drums" else 0.1) for v in tail), "%s, %s knob up again: %s is back as it was, without an echo on top" % (how, name, part),
                  " ".join("%.2f" % v for b, v in q if 2.5 <= b < 9))

    centre()
    setting(0)
    stems_eq(1)
    centre()
    for name in knobs:
        cc, mine, x = down("Stems FX off", name, 3)
        for part in mine:
            q = shares(x, HZ[part])
            gone = next((b for b, v in q if v < 0.004), 99)
            check(gone < 5 and all(v < 0.004 for b, v in q if b >= gone), "Stems FX off, %s knob: %s is gone, without an echo" % (name, part), " ".join("%.3f" % v for b, v in q if 2.5 <= b < 6))
        turn(cc, 0, 64)
    check(setting(1), "Stems FX on")
    centre()
    for name in knobs:
        cc, mine, x = down("key lock", name)
        echo_of("key lock", name, mine, x)
        turn(cc, 0, 64)
        centre()
        back("key lock", name)
    centre()

    def shake(cc):
        for i in range(60):
            knob(cc, (1, 0, 2, 0, 1, 1, 3, 0)[i % 8])
            time.sleep(0.02)
        knob(cc, 0)
    # A slow turn is a fade: nothing of the part comes back.
    ready()
    time.sleep(1)
    full = float(level(pcm(frames() - 2 * BEAT, 2 * BEAT)[:, 0], HZ["vocal"], 0.02).max())
    turn(4, 64, 0, 4)
    at = until(lambda: frames(), lambda n: not js("parts()")[0], 5, 0.02)
    wait(4)
    voice, n = level(pcm(at, 4 * BEAT)[:, 0], HZ["vocal"], 0.02), int(BEAT / (rate // 200))
    tops = [float(voice[i:i + n].max()) / full for i in range(0, len(voice) - n, n)]
    check(max(tops[1:]) < 0.02, "a turn of four seconds: no echo", "each beat after it, of the part: %s" % " ".join("%.3f" % v for v in tops))
    turn(4, 0, 64)
    centre()
    cc, mine, x = down("trembling at its end", "high", after=shake)
    echo_of("trembling at its end", "high", mine, x)
    turn(cc, 0, 64)
    centre()

    def loop():
        js("act('Track/AutoLoopEnable')")
        time.sleep(5.5)
        rounds.append(pcm(frames() - 9 * BEAT, 9 * BEAT)[:, 0])
    rounds = []
    cc, mine, x = down("in a loop", "high", before=loop)
    echo_of("in a loop", "high", mine, x, rounds[0])
    js("act('Track/AutoLoopEnable')")
    turn(cc, 0, 64)
    centre()
    key_lock(False)
    for name in knobs:
        cc, mine, x = down("no key lock", name)
        echo_of("no key lock", name, mine, x)
        turn(cc, 0, 64)
        centre()
    back("no key lock", "high")
    key_lock(True)
    centre()
    stems_eq(0)


@case
def case_knobload():
    """Tracks loaded on a playing deck while an EQ knob stands at its end, with Stems EQ Mode and Stems FX on: one without Stems, then one with.
    Whatever Engine does with the part on the new track, a knob that did not move leaves no echo (#513)."""
    if a.board not in KNOBS:
        return say("INFO", "no EQ knobs on this board")
    setting(1)
    stems_eq(1)
    for lock in (True, False, True, False):
        key_lock(lock)
        centre()
        ready()
        time.sleep(1)
        full = float(level(pcm(frames() - 2 * BEAT, 2 * BEAT)[:, 0], HZ["vocal"], 0.02).max())
        turn(4, 64, 0)
        wait(13)
        how, was = "a track loaded with the knob down, key lock %s" % ("on" if lock else "off"), js("parts()")
        js("load('/media/STICK/music/other.wav', 1)")
        v = until(lambda: js("deck(1)"), lambda v: v["loaded"] and not v["stemmed"], 10, 0.05)
        play()
        wait(2)
        at = frames()
        js("(load('/media/STICK/music/parts-1.wav', 1), tr('/Engine/Deck1/Play').state = true, 1)")
        w = until(lambda: js("deck(1)"), lambda v: v["stemmed"] and v["loaded"], 10, 0.05)
        play()
        wait(9)
        stems_pads()
        on = js("parts()")
        mode, waits = js("['Mode', 'InSoftTakeOver'].map(n => tr('/Engine/Mixer/Channel1/ChannelStrip/' + n)).map((t, i) => i ? !!t.state : t.index)")
        x = pcm(at, frames() - at)[:, 0]
        keep("knobload-%s" % ("lock" if lock else "no"), at, len(x))
        tune, voice, n = level(x, HZ["melody"], 0.05), level(x, HZ["vocal"], 0.02), int(BEAT / (rate // 200))
        began = int(np.flatnonzero(tune > 0.5 * tune.max())[0])
        beats = [float(voice[b:b + n].max()) / full for b in range(began, len(voice) - n, n)]
        # A beat has the whole vocal, or nothing of it, or it is the one where that changes. An echo would be six and more beats in between.
        between = [v for v in beats if 0.03 < v < 0.93]
        check(not v["stemmed"] and w["stemmed"] and was == [False, True, True, True] and mode == 1 and len(beats) > 6 and len(between) < 3, how + ": no echo",
              "parts before %s, now %s, Stems on both tracks %s, mode %s, the knob waits %s; the vocal in each beat of the new track: %s" % (
                  was, on, [v["stemmed"], w["stemmed"]], mode, waits, " ".join("%.3f" % v for v in beats[:16])))
        turn(4, 0, 64)
    key_lock(True)
    centre()
    stems_eq(0)


def gains():
    for x in engine_parts():
        v = engine_part_state(x)
        if v["stems"] == 1 and v["readers"] == [True, True]:
            return v["gain"]
    return []


@case
def case_monkey():
    """Pads among everything else a DJ does, in random order: after each press the lights, Engine's switches and what is played agree (#513)."""
    seed, end = int(os.environ.get("SFX_SEED", "1")), time.time() + int(os.environ.get("SFX_MONKEY", "200"))
    r = random.Random(seed)
    ready()
    mine = [x for x in engine_parts() if engine_part_state(x)["stems"] == 1 and engine_part_state(x)["readers"] == [True, True]]
    if not check(len(mine) == 1, "the deck's own parts are found in Engine", len(mine)):
        return
    sas, log, wrong, presses, fx_now, lock, order = mine[0], [], [], 0, False, True, [0, 2, 3, 1]  # Engine: vocal, bass, drums, melody

    def look():
        v, lights = engine_part_state(sas), js("parts()")
        on = [v["on"][0], v["on"][3], v["on"][1], v["on"][2]]
        gain = [v["gain"][0], v["gain"][3], v["gain"][1], v["gain"][2]]
        if lights != on:
            return "the lights say %s, Engine %s" % (lights, on), lights
        if not all(on) and v["now"] != 1:
            return "%s, but the whole track plays: %s" % (on, v), lights
        if [g > 0 for g in gain] != on:
            return "%s, but the parts are at %s" % (on, gain), lights
        applied = [v["applied"][0], v["applied"][3], v["applied"][1], v["applied"][2]]
        if not all(on) and [x > 0.01 for x in applied] != on:
            return "%s, but the parts are applied at %s" % (on, applied), lights
        return "", lights

    def pads_(kind):
        nonlocal presses
        before = js("parts()")
        n = r.randint(1, 4)
        what = "%s %d" % (kind, n)
        want = list(before)
        want[n - 1] = not want[n - 1]
        if kind == "FX pad":
            fx(PARTS[n - 1])
        elif kind == "two pads" and n < 4 and panel:
            for v in (127, 0):
                note(panel[1] + n, v)
                note(panel[1] + n + 1, v)
            want[n] = not want[n]
        else:
            press(n)
        presses += 1
        problem = ""
        for _ in range(12):  # until it settles, 1.2 s at most
            time.sleep(0.1)
            problem, got = look()
            if not problem and got == want:
                break
        if problem or got != want:
            place = [js("get('/Engine/Deck1/Track/TrackPosition')")["unnormalized"], time.sleep(0.3), js("get('/Engine/Deck1/Track/TrackPosition')")["unnormalized"]]
            wrong.append("%s after %s: %s%s; deck %s, %+d in 0.3 s, later: %s" % (what, " / ".join(log[-4:]), problem, "" if got == want else "; %s instead of %s" % (got, want),
                                                                                "plays" if js("deck(1)")["playing"] else "is paused", (place[2] or 0) - (place[0] or 0), look()[0] or "right"))
        log.append(what)

    ui("stemsEqMode=%d" % (seed % 2))
    while time.time() < end and js("deck(1)")["loaded"]:
        what = r.choice(("pad",) * 8 + ("FX pad",) * 3 + ("two pads",) * 2 + ("jump", "loop", "beat jump", "lock", "stop", "FX setting", "wait", "knob", "speed"))
        if what in ("pad", "two pads") or (what == "FX pad" and fx_now):
            pads_(what)
            continue
        if what == "FX pad":
            continue
        log.append(what)
        if what == "jump":
            seek(r.uniform(0.02, 0.8))
        elif what == "loop":
            js("act('Track/AutoLoopEnable')")
            time.sleep(r.uniform(0.1, 1.5))
        elif what == "beat jump":
            js("act('Track/BeatJump/JumpForward')")
        elif what == "lock":
            lock = not lock
            key_lock(lock)
        elif what == "stop":
            play(False)
            time.sleep(r.uniform(0.1, 0.6))
            play()
            time.sleep(0.2)
        elif what == "FX setting" and not WIDE:
            fx_now = not fx_now
            setting(int(fx_now))
        elif what == "wait":
            time.sleep(r.uniform(1, 9))
        elif what == "knob" and a.board in KNOBS and not seed % 2:
            knob(r.choice((4, 6, 8)), r.choice((0, 30, 64, 64, 100)))
        elif what == "speed":
            js("(tr('/Engine/Deck1/Speed').value = %.3f, 1)" % r.uniform(0.2, 0.8))
        at = js("get('/Engine/Deck1/Track/TrackPosition')")["unnormalized"]
        if at and at > 0.85 * 48000 * 120:  # never into the end of the track
            seek(0.05)
            play()
    say("INFO", "seed %d: %d presses among %d actions" % (seed, presses, len(log)))
    for x in wrong[:8]:
        say("INFO", "wrong", x)
    check(not wrong, "every pad does what it shows", "%d of %d presses did not" % (len(wrong), presses))
    ui("stemsEqMode=0"), setting(0), key_lock(True)
    js("(tr('/Engine/Deck1/Speed').value = 0.5, 1)")


@case
def case_free():
    """The same without key lock, where Engine reads the deck in another way."""
    key_lock(False)
    echoes("no key lock", PARTS)
    key_lock(True)


def key_lock(on):
    js("(tr('/Engine/Deck1/Track/KeyLock').state = %s, 1)" % ("true" if on else "false"))
    time.sleep(0.5)


def echoes(how, parts):
    fx_on()
    for part in parts:
        ready()
        time.sleep(2)
        name, hz = "%s, %s" % (how, part), HZ[part]
        at = fx(part)
        out = until(lambda: js("parts()"), lambda v: not v[PARTS.index(part)], 5, 0.05)
        check(out == [p != part for p in PARTS], name + ": the pad takes out that part only", out)
        wait(14.5)
        start = at - 3 * BEAT
        x = pcm(start, frames() - start)
        keep("echo-%s-%s" % (how.split()[0], part), start, len(x))
        x = x[:, 0]
        o, misfit, got, beside = heard_echo(x, hz, BEAT)
        off, far = (0.2, 0.15) if part == "drums" else (0.10, 0.08)  # key lock does not keep the height of a hit exactly
        check(misfit < far and all(abs(g / c - 1) < off for g, c in zip(got, curve(hz))), name + ": the part goes out, and each repeat is as loud as it should be",
              "%s of the part, misfit %.3f, heard %.1f beats after the press" % (" ".join("%.3f" % g for g in got), misfit, o - 3))
        if part in ("vocal", "drums"):
            check(abs(beside) <= 10, name + ": the repeats are on the beat", "%d ms beside it" % beside)
        o = int(o * BEAT)
        tail = x[o + int(10.4 * BEAT):o + int(13.4 * BEAT)]
        check(loud(tail, hz) < 0.003 * loud(x[:2 * BEAT], hz) + 1e-6, name + ": silent after ten beats", db(loud(tail, hz)))
        for other in PARTS:
            if other != part:
                was, during = loud(x[:2 * BEAT], HZ[other]), loud(x[o + BEAT:o + 7 * BEAT], HZ[other])
                if other == "drums":  # the height of its hits; how many fall into a window is chance
                    was, during = float(level(x[:2 * BEAT], 5000.0).max()), float(np.median([level(x[o + b * BEAT:o + (b + 1) * BEAT], 5000.0).max() for b in range(1, 7)]))
                text = "%.3f of its level" % (during / was)
                ok = abs(during / was - 1) < (0.03 if other in ("melody", "bass") else 0.12)
                if other in ("melody", "bass"):  # steady tones: a gap would show
                    e = level(x[o - BEAT:o + 8 * BEAT], HZ[other], 0.05)
                    ok = ok and e.min() > 0.95 * np.median(e)
                    text += ", never below %.2f of it" % (e.min() / np.median(e))
                check(ok, name + ": %s plays on" % other, text)
        c, plain = clicks(x[o - 4000:o + rate // 2]), CASES.get("plain_click")
        check(plain is None or c <= max(plain * 1.6, 0.002 * loud(x[:2 * BEAT], HZ["melody"])), name + ": no click beyond Engine's own mute", "%.2e, Engine's %.2e" % (c, plain or 0))
        press(PARTS.index(part) + 1)
        until(lambda: js("parts()"), all, 5, 0.05)


ARROWS = {"left": ("Acapella", PARTS[1:]), "right": ("Instrumental", PARTS[:1])}  # the Parameter buttons in the Stems pad mode, and what they take out
arrow_notes = {"JP21": (23, 24), "JC11": (23, 24), "JC11S": (23, 24), "JP07": (52, 53)}  # (left, right) on deck 1's MIDI channel. PRIME GO, GO+ and the Mixstreams have none


def in_hand():
    """The deck of a player's active layer, as its controller file reads it."""
    return int(js("tr('/GUI/Decks/Deck/ActiveDeck').string"))


def arrow(which, shift, deck=1):
    """A Parameter button; on a 64-bit board, which has two buttons of its own for this, what its controller file writes for them."""
    at, all_ = frames(), "tr('/Engine/Deck%d/Stems/%s')" % (deck, ARROWS[which][0])
    if panel and a.board in arrow_notes and not (shift and panel[2] is None):
        n = arrow_notes[a.board][which == "right"]
        if a.board == "JP07" and in_hand() != deck:  # a player: its second deck is its other layer, on the same channel. A load moves the layer, too
            note(11, 127)
            note(11, 0)
            until(in_hand, lambda v: v == deck, 5, 0.05)
            time.sleep(0.1)
            at = frames()
        for button, vel in ([(panel[2], 127)] if shift else []) + [(n, 127), (n, 0)] + ([(panel[2], 0)] if shift else []):
            note(button, vel, 1 if a.board == "JP07" else deck)
    elif a.board in ("JP24", "RMZ2"):
        js("(tr('/Engine/Deck%d/Stems/%s%s').state = true, 1)" % (deck, ARROWS[which][0], "Echo" if shift else ""))
    else:
        js("(function () { device.shift = %s; const all = %s; if (typeof globalConfig.scStemsFxArrow !== 'function' || !globalConfig.scStemsFxArrow('/Engine/Deck%d/', all))"
           " all.state = true; device.shift = false; return 1 })()" % ("true" if shift else "false", all_, deck))
    return at


def share(x, was, part):
    """How loud a part is against another piece of the recording: the drums by the height of their hits, for how many fall into a window is chance."""
    def height(y):
        return float(level(y, HZ[part]).max())
    return height(x) / height(was) if part == "drums" else loud(x, HZ[part]) / loud(was, HZ[part])


@case
def case_arrow():
    """Shift + an arrow (#582): Acapella or Instrumental in one press, and what goes out rings in one echo; a plain arrow leaves none."""
    own = a.board in ("JP24", "RMZ2")  # Engine's effect: how it sounds is only written down
    fx_on() if not own else None
    for which, (all_, gone) in ARROWS.items():
        for shift in (False, True):
            name = "%s%s" % ("Shift + " if shift else "", which)
            ready()
            time.sleep(2)
            at = arrow(which, shift)
            out = until(lambda: js("parts()"), lambda v: v == [p not in gone for p in PARTS], 5, 0.05)
            check(out == [p not in gone for p in PARTS], name + " is " + all_, out)
            say("INFO", name + ": lights of pads 1-8", js("[1,2,3,4,5,6,7,8].map(n => lights[n])"))
            wait(14.5)
            start = at - 3 * BEAT
            x = pcm(start, frames() - start)
            keep("arrow-%s-%s" % ("shift" if shift else "plain", which), start, len(x))
            x = x[:, 0]
            for part in PARTS:
                hz, late = HZ[part], share(x[int(4.5 * BEAT):int(6.5 * BEAT)], x[:2 * BEAT], part)
                if part not in gone:
                    check(abs(late - 1) < (0.05 if part in ("melody", "bass") else 0.15), "%s: %s plays on" % (name, part), "%.3f of its level" % late)
                elif not shift:
                    check(late < 0.003, "%s: %s is gone, without an echo" % (name, part), "%.4f of its level" % late)
                else:
                    o, misfit, got, beside = heard_echo(x, hz, BEAT)
                    off, far = (0.2, 0.15) if part == "drums" else (0.10, 0.08)
                    ok = misfit < far and all(abs(g / c - 1) < off for g, c in zip(got, curve(hz))) and (part not in ("vocal", "drums") or abs(beside) <= 10)
                    text = "%s of the part, misfit %.3f, %d ms beside the beat" % (" ".join("%.3f" % g for g in got), misfit, beside)
                    say("INFO", "%s: the echo of %s" % (name, part), text) if own else check(ok, "%s: the echo of %s, as a pad's" % (name, part), text)
                    tail = share(x[int((o + 10.4) * BEAT):int((o + 13.4) * BEAT)], x[:2 * BEAT], part)
                    say("INFO", "%s: %s after ten beats" % (name, part), "%.4f" % tail) if own else check(tail < 0.003, "%s: %s is silent after ten beats" % (name, part), "%.4f" % tail)
    # pressed again while it rings, without Shift and with it; the pad of one part; the other arrow, two beats later and at once; a part that was out before
    left, right = [True, False, False, False], [False, True, True, True]
    for name, first, beats, second, want in (
            ("Shift + left, then the same arrow", None, 2, lambda: arrow("left", False), [True] * 4), ("Shift + left, then Shift + the same arrow", None, 2, lambda: arrow("left", True), [True] * 4),
            ("Shift + left, then the Drums pad", None, 2, lambda: press(4), [True, False, False, True]), ("Shift + left, then Shift + right", None, 2, lambda: arrow("right", True), right),
            ("Shift + left and at once Shift + right", None, 0, lambda: arrow("right", True), right), ("the Drums pad, then Shift + left", 4, 2, None, left)):
        ready()
        time.sleep(2)
        if first:
            press(first)
            wait(3)
        start = at = arrow("left", True)
        if beats and second:
            wait(beats)
        at = second() if second else at
        v = until(lambda: js("parts()"), lambda v: v == want, 5, 0.05)
        wait(5)
        lit = js("[1,2,3,4,5,6,7,8].map(n => lights[n])")
        if own:
            say("INFO", name + ": Engine's own FX pads, and its lights of the two buttons", js("['Vocal', 'Melody', 'Bass', 'Drums'].map(p => tr('/Engine/Deck1/Stems/' + p + 'FxBackgroundActive').state)"
                " .concat(['Acapella', 'Instrumental'].map(p => tr('/Engine/Deck1/Stems/' + p + 'State').state))"))
        elif js("Config.device.hardwarePadsCount") <= 4:
            say("INFO", "%s: lights of pads 1-8" % name, lit)
        else:  # bright: the parts that this press, or the one before, took out with an echo
            check([c == "#f4d338" for c in lit[4:]] == [not on and first != n + 1 for n, on in enumerate(want)], name + ": the FX pads of the parts that went out are bright", lit[4:])
        x = pcm(start - 5 * BEAT, frames() - start + 5 * BEAT)[:, 0]
        at += 5 * BEAT - start
        now = [share(x[at + BEAT:at + 3 * BEAT], x[:int(1.8 * BEAT)], p) for p in PARTS]
        text = "in the 2nd and 3rd beat after it: " + " ".join("%s %.3f" % z for z in zip(PARTS, now))
        ok = v == want and all(abs(n - 1) < 0.15 if on else n < 0.8 for n, on in zip(now, want)) and (not first or now[first - 1] < 0.003)
        ok = ok and (name != "Shift + left and at once Shift + right" or now[0] > 0.2)  # the vocal rings
        say("INFO", name, "%s | %s" % (v, text)) if own else check(ok, name, text)
    all_on()
    if own:
        return
    check(setting(0), "the setting off")
    ready()
    time.sleep(1)
    start = arrow("left", True) - 2 * BEAT
    wait(5)
    x = pcm(start, frames() - start)[:, 0]
    check(js("parts()") == [True, False, False, False] and loud(x[-2 * BEAT:], 523) < 0.003 * loud(x[:BEAT], 523), "off: Shift + an arrow is the plain arrow", js("parts()"))
    all_on()


@case
def case_arrowdecks():
    """Shift + an arrow on deck 2, with deck 1 standing: its echo is heard and deck 1 keeps its parts; then both decks' arrows in turn and together."""
    fx_on()
    ready()
    js("(tr('/Client/Librarian/LoadToDeck2').state = true, 1)")
    v = until(lambda: js("deck(2)"), lambda v: v["loaded"] and v["stemmed"], 10, 0.3)
    js("(tr('/Engine/Deck2/Pads/View').string = 'STEMS', tr('/Engine/Deck2/Play').state = true, 1)")
    if not check(v["stemmed"], "deck 2 has the track with its Stems", v):
        return
    if not check(until(lambda: js("deck(2)"), lambda v: v["playing"], 5, 0.2)["playing"], "deck 2 plays"):
        return
    time.sleep(1.5)
    all_ = [x for x in engine_parts() if engine_part_state(x)["stems"] == 1 and engine_part_state(x)["readers"] == [True, True]]
    arrow("left", False)
    time.sleep(0.8)
    one = next((x for x in all_ if engine_part_state(x)["on"] != [True] * 4), None)
    if not check(len(all_) == 2 and one is not None, "both decks' parts are found", len(all_)):
        return
    sas = {1: one, 2: next(x for x in all_ if x != one)}
    arrow("left", False)
    play(False)
    time.sleep(2)
    # a player's second layer leaves by an output of its own: the pair that plays now
    pair = max(range(a.channels // 2), key=lambda k: float(np.abs(pcm(frames() - BEAT, BEAT, k)).max()) * (1.01 if k == main_pair else 1.0))
    at = arrow("right", True, 2)
    wait(9)
    x = pcm(at - 3 * BEAT, frames() - at + 3 * BEAT, pair)[:, 0]
    o, misfit, got, beside = heard_echo(x, HZ["vocal"], BEAT)
    check(misfit < 0.08 and all(abs(g / c - 1) < 0.1 for g, c in zip(got, curve(HZ["vocal"]))) and abs(beside) <= 10 and engine_on(engine_part_state(sas[1])) == [True] * 4,
          "Shift + right on deck 2: its vocal rings, and deck 1 keeps its parts", "%s of the part, %d ms beside the beat" % (" ".join("%.3f" % g for g in got), beside))
    arrow("right", True, 2)
    play()
    want, wrong, n, r, end = {1: [True] * 4, 2: [True] * 4}, [], 0, random.Random(int(os.environ.get("SFX_SEED", "1"))), time.time() + int(os.environ.get("SFX_MONKEY", "40"))
    while time.time() < end:
        for deck in r.choice(((1,), (2,), (1, 2), (2, 1))):
            for which in r.choice((("left",), ("right",), ("left", "right"), ("right", "left"), ("left", "left"))):  # two arrows quickly after each other
                mine = [p not in ARROWS[which][1] for p in PARTS]
                arrow(which, r.random() < 0.7, deck)
                want[deck] = [True] * 4 if want[deck] == mine else mine
                n += 1
        time.sleep(r.choice((0.7, 0.9, 2.0)))
        for deck in (1, 2):
            bad, on, v = agree(sas[deck], deck)
            if bad or on != want[deck]:
                wrong.append((deck, bad, on, want[deck], v))
                want[deck] = list(on)
    for x in wrong[:6]:
        say("INFO", "wrong", x)
    check(not wrong, "arrows of both decks", "%d wrong of %d presses" % (len(wrong), n))


@case
def case_arrowslow():
    """An arrow on slow storage, as case_slow has it for the pads: SFX_SLOW ms for every read of the Stems (#513). Plain, with Stems FX Pads off, for
    while they are on the Stems are read along with the deck; and with Shift, when they are on."""
    ready()
    press(1)
    time.sleep(0.5)
    mine = [x for x in engine_parts() if engine_part_state(x)["on"] != [True] * 4 and engine_part_state(x)["stems"] == 1]
    if not check(len(mine) == 1, "the deck's own parts are found in Engine", len(mine)):
        return
    slow, seconds = int(os.environ.get("SFX_SLOW", "250")), int(os.environ.get("SFX_MONKEY", "50"))
    for shift in (False, True):
        setting(shift)
        r, took, end = random.Random(int(os.environ.get("SFX_SEED", "1"))), [], time.time() + seconds
        open(a.root + "/tmp/slow.txt", "w").write(str(slow))
        while time.time() < end:
            all_on()
            if r.random() < 0.5:
                seek(r.uniform(0.05, 0.8))
            time.sleep(r.uniform(0.6, 1.3))
            t = time.time()
            arrow(r.choice(("left", "right")), shift)
            v = until(lambda: engine_part_state(mine[0]), lambda v: v["now"] == 1, 4.0, 0.005)
            took.append(int(1000 * (time.time() - t)) if v["now"] == 1 else 9999)
        open(a.root + "/tmp/slow.txt", "w").write("0")
        took.sort()
        late = [x for x in took if x > 1200]
        check(took and not late, "%d ms a read, %san arrow: the parts go out after every one of %d presses" % (slow, "Shift + " if shift else "", len(took)),
              "%d late or never (9999), all in ms: %s" % (len(late), took))
        time.sleep(1)


def quarters(x):
    """The vocal over time, against itself in the first beat: [(beat, share)], for every quarter beat it sings in."""
    env, per = level(x, 1400.0, 0.02), BEAT / (rate // 200)
    was = np.interp(np.mod(np.arange(len(env)), per), np.arange(int(per)), env[:int(per)])
    out = []
    for q in range(4, int(len(env) / per * 4)):
        s = slice(int(q * per / 4), int((q + 1) * per / 4))
        if was[s].mean() > 0.5 * was.max():
            out.append((q / 4, float(np.sum(env[s] * was[s]) / np.sum(was[s] ** 2))))
    return out


def ends_case(name, code, most, back=False):
    """The FX pad, and 1.6 beats later what should end its echo, both from inside Engine: the echo rang, and was over soon after."""
    fx_on()
    ready()
    time.sleep(2)
    n = 5 if js("Config.device.hardwarePadsCount") > 4 else 1
    at = frames()
    js("(pad(%d, 1.0, %s), pad(%d, 0.0, false), later(760, %s))" % (n, "true" if n == 1 else "false", n, json.dumps(code)))
    until(lambda: js("parts()"), lambda v: not v[0], 5, 0.05) if not back else None
    wait(11)
    x = pcm(at - 2 * BEAT, frames() - at + 2 * BEAT)
    keep("ends-" + name.replace(", ", "-").replace(" ", "-"), at - 2 * BEAT, len(x))
    x = x[:, 0]
    q = quarters(x)
    out = next((b for b, v in q if v < 0.9), None)
    if not check(out is not None, name + ": the part went out"):
        return
    rang = [v for b, v in q if out <= b < out + 3 and 0.35 < v < 0.9]
    check(len(rang) >= 2, name + ": the echo rang", " ".join("%.2f" % v for b, v in q if out - 0.5 <= b < out + 6))
    if back:
        came = next((b for b, v in q if b > out + 1 and v > 0.93), None)
        check(came is not None and came - out < most and all(abs(v - 1) < 0.07 for b, v in q if b > came + 0.25), name + ": the part is back as it was, without an echo on top",
              "%s beats later" % (came - out if came else None))
        return
    if "stop" in name:  # with key lock Engine has read 0.12 s ahead when the deck stops: that much, the echo in it too, is heard at the next Play
        m = level(x, 523.0, 0.05)
        still = np.flatnonzero(m < 0.01 * m.max())
        check(len(still) > 100, name + ": the deck stood still", "%.1f s" % (len(still) / 200))
        rest = x[int((still[-1] / 200 + 0.17) * rate):] if len(still) else x
        check(loud(rest, 1400) < 0.003 * loud(x[:BEAT], 1400), name + ": nothing goes on ringing", "%.4f of the part after Play" % (loud(rest, 1400) / loud(x[:BEAT], 1400)))
    else:
        last = max(b for b, v in q if v > 0.004)
        check(last - out < most, name + ": nothing goes on ringing", "the last of it %.2f beats after the part went out (10 if it is left alone)" % (last - out))
    check(loud(x[-2 * BEAT:], 523) > 0.003, name + ": the music plays on", db(loud(x[-2 * BEAT:], 523)))


@case
def case_ends():
    """What ends an echo: the pad mode, a stop, the pad itself, the setting, another track."""
    ends_case("leaving the Stems pads", "tr('/Engine/Deck1/Pads/View').string = 'CUES'", 3)
    pads_mode("STEMS")
    time.sleep(0.3)
    check(js("parts()") == [False, True, True, True], "leaving the Stems pads: the part stays out, as with the normal pad", js("parts()"))
    again = "setPlay(false); later(1500, 'setPlay(true)')"
    for lock in (True, False):
        key_lock(lock)
        ends_case("stop and play, key lock %s" % ("on" if lock else "off"), again, 3)
    key_lock(True)
    ends_case("the FX pad again", "pad(%s, 1.0, %s); pad(%s, 0.0, false)" % (("5", "false", "5") if js("Config.device.hardwarePadsCount") > 4 else ("1", "true", "1")), 6, True)
    ends_case("the normal pad", "pad(1, 1.0, false); pad(1, 0.0, false)", 6, True)
    ends_case("the setting off", "root.scCall('stemsFx=0')", 8)  # the hook looks at the settings once a second
    check(setting(1), "the setting on again")


@case
def case_load():
    """Another track while the echo rings, on a deck that plays on: nothing of the old one is heard in it."""
    fx_on()
    for lock in (True, False):
        key_lock(lock)
        ready()
        time.sleep(2)
        at = frames()
        js("(pad(5, 1.0, false), pad(5, 0.0, false), later(760, \"load('/media/STICK/music/other.wav', 1)\"))")
        until(lambda: js("deck(1)"), lambda v: v["loaded"] and not v["stemmed"], 10, 0.1)
        play()
        wait(9)
        x = pcm(at - 2 * BEAT, frames() - at + 2 * BEAT)
        keep("load-%s" % ("lock" if lock else "no"), at - 2 * BEAT, len(x))
        q = quarters(x[:, 0])
        out = next((b for b, v in q if v < 0.9), None)
        rang = [v for b, v in q if out is not None and out <= b < out + 3 and 0.35 < v < 0.9]
        new = level(x[:, 0], 300.0, 0.02)
        began = next((i for i, v in enumerate(new) if v > 0.3 * new.max()), None)
        check(len(rang) >= 2, "a new track, key lock %s: the echo rang" % ("on" if lock else "off"), " ".join("%.2f" % v for b, v in q[:16]))
        rest = x[int((began + 20) * (rate // 200)):, 0] if began else x[:0, 0]
        check(len(rest) > 4 * BEAT and loud(rest, 1400) < 0.003 * loud(rest, 300), "a new track, key lock %s: none of the old echo in it" % ("on" if lock else "off"),
              "%s, the new track %s, %.1f beats of it" % (db(loud(rest, 1400)), db(loud(rest, 300)), len(rest) / BEAT))
        for _ in range(3):
            js("load('/media/STICK/music/parts-1.wav', 1)")
            if until(lambda: js("deck(1)"), lambda v: v["stemmed"] and v["loaded"], 10, 0.3)["stemmed"]:
                break
    key_lock(True)


@case
def case_tempo():
    """A faster deck, with and without key lock: the echo keeps to the beat of what is heard."""
    fx_on()
    for lock in (True, False):
        key_lock(lock)
        ready()
        js("(tr('/Engine/Deck1/Speed').value = 0.9, 1)")
        time.sleep(2.5)
        bpm = js("deck(1)")["bpm"]
        beat = rate * 60 / bpm
        hz = 1400.0 if lock else 1400.0 * bpm / 126.846
        at = fx("vocal")
        until(lambda: js("parts()"), lambda v: not v[0], 5, 0.05)
        wait(14.5, bpm / 126.846)
        start = at - int(3 * beat)
        x = pcm(start, frames() - start)[:, 0]
        keep("tempo-%s" % ("lock" if lock else "no"), start, len(x))
        o, misfit, got, beside = heard_echo(x, hz, beat)
        check(misfit < 0.10 and abs(beside) <= 10 and all(abs(g / c - 1) < 0.15 for g, c in zip(got[:4], curve(1400.0))), "at %.1f BPM, key lock %s: one repeat a beat, on the beat" % (bpm, "on" if lock else "off"),
              "%s of the part, misfit %.3f, %d ms beside the beat" % (" ".join("%.3f" % g for g in got), misfit, beside))
        js("(tr('/Engine/Deck1/Speed').value = 0.5, 1)")
        all_on()
    key_lock(True)


@case
def case_loop():
    """In a four beat loop, with and without key lock: the echo stays on the beat of what is heard over the loop's seams, and is over after ten beats."""
    fx_on()
    for lock in (True, False):
        key_lock(lock)
        ready()
        time.sleep(1)
        js("act('Track/AutoLoopEnable')")
        time.sleep(4.5)
        at = fx("vocal")
        until(lambda: js("parts()"), lambda v: not v[0], 5, 0.05)
        wait(14.5)
        start = at - 3 * BEAT
        x = pcm(start, frames() - start)[:, 0]
        keep("loop-%s" % ("lock" if lock else "no"), start, len(x))
        o, misfit, got, beside = heard_echo(x, 1400.0, BEAT)
        end = x[int((o + 10.4) * BEAT):int((o + 13.4) * BEAT)]
        check(misfit < 0.10 and abs(beside) <= 10 and all(abs(g / c - 1) < 0.15 for g, c in zip(got[:4], curve(1400.0))) and loud(end, 1400) < 0.003 * loud(end, 523), "in a loop, key lock %s: one repeat a beat, on the beat" % ("on" if lock else "off"),
              "%s of the part, misfit %.3f, %d ms beside the beat, then %s" % (" ".join("%.3f" % g for g in got), misfit, beside, db(loud(end, 1400))))
        js("act('Track/AutoLoopEnable')")
        all_on()
    key_lock(True)


def live_ready():
    """Whether deck 1 has Live Stems now (the index the hook reads, live_stems.h)."""
    try:
        with open(a.root + "/dev/shm/enginex-live-stems-index", "rb") as f:
            b = f.read(320)
    except OSError:
        return False
    return len(b) == 320 and int.from_bytes(b[4:8], "little") == 1


@case
def case_live():
    """Live Stems (a renderer in the LAN, no stored Stems): each pad takes its part out, with and without key lock. Goes last: the deck is left with
    a track that has no Stems of its own."""
    if not check(ui("stemsTarget=lan") and until(lambda: ui("instantStems=1"), bool, 20, 1), "Live Stems: the renderer in the LAN is taken"):
        return
    for n in range(2, 9):
        js("load('/media/STICK/music/parts-%d.wav', 1)" % n)
        there = lambda v: ("parts-%d.wav" % n) in v[1] and v[0]["loaded"] and abs((v[0]["bpm"] or 0) - 126.85) < 0.1  # not the track before
        if there(until(lambda: js("[deck(1), String(tr('/Engine/Deck1/Track/TrackNetworkPath').string)]"), there, 12, 0.5)):
            break
    time.sleep(1)
    play()
    seek(0.03)
    if not check(until(live_ready, bool, 30, 0.5) and not js("deck(1)")["stemmed"], "Live Stems: the deck has them, and no stored ones", js("deck(1)")):
        say("INFO", "what the screen tells stream-sync, and its answer", js("[root.scDeckClock, root.scFourDeckRole, root.scDeckClockOut, root.scLiveStemsMask]"))
        return
    time.sleep(3)
    pads_mode("STEMS")
    for lock in (True, False):
        key_lock(lock)
        seek(0.03)
        time.sleep(1)
        for part in PARTS:
            name, at = "Live Stems, %s, %s" % ("key lock" if lock else "no key lock", part), frames()
            press(PARTS.index(part) + 1)
            out = until(lambda: js("parts()"), lambda v: not v[PARTS.index(part)], 5, 0.05)
            check(out == [p != part for p in PARTS], name + ": the pad shows it", out)
            wait(4)
            x, y = pcm(at - 2 * BEAT, 2 * BEAT)[:, 0], pcm(frames() - 2 * BEAT, 2 * BEAT)[:, 0]
            keep("live-%s-%s" % ("lock" if lock else "no", part), at - 2 * BEAT, frames() - at + 2 * BEAT)
            size = lambda z, k: float(level(z, HZ[k]).max()) if k == "drums" else loud(z, HZ[k])
            check(size(y, part) < 0.03 * size(x, part), name + ": the pad takes it out", "%.4f of it is left" % (size(y, part) / size(x, part)))
            shares = {k: size(y, k) / size(x, k) for k in PARTS if k != part}
            check(all(abs(v - 1) < 0.05 for v in shares.values()), name + ": the others play on", {k: round(v, 3) for k, v in shares.items()})
            press(PARTS.index(part) + 1)
            until(lambda: js("parts()"), all, 5, 0.05)
            wait(1.5)
    key_lock(True)
    ui("instantStems=0"), ui("stemsTarget=local")


def cpu():
    """CPU time of Engine's threads so far, in ms."""
    t = {}
    for f in glob.glob(a.root + "/proc/%d/task/*/stat" % a.engine):
        try:
            with open(f) as i:
                name, rest = i.read().split("(", 1)[1].rsplit(")", 1)
        except OSError:
            continue
        v = rest.split()
        t[f.split("/")[-2]] = (name, (int(v[11]) + int(v[12])) * 1000.0 / os.sysconf("SC_CLK_TCK"))
    return t


@case
def case_cost():
    """What the setting costs while a deck just plays, every part on: Engine's CPU time for a second of music, and the threads that need more."""
    cost = {}
    for name, on, part in (("off", 0, None), ("on", 1, None), ("off, a part out", 0, 1), ("on, echo", 1, 5)):
        setting(on)
        ready()
        if part:
            press(part)
        time.sleep(3)
        n, was = frames(), cpu()
        until(frames, lambda v: v >= n + 12 * rate, 60, 0.2)
        n, now = (frames() - n) / rate, cpu()
        cost[name] = {k: (v[0], (v[1] - was[k][1]) / n) for k, v in now.items() if k in was}
        most = sorted(cost[name].items(), key=lambda x: -x[1][1])[:8]
        say("INFO", "Engine needs %.0f ms of CPU for a second of music, Stems FX %s" % (sum(v[1] for v in cost[name].values()), name),
            ", ".join("%s %.1f" % v for _, v in most))
    more = sorted(((v[1] - cost["off"][k][1], v[0]) for k, v in cost["on"].items() if k in cost["off"]), reverse=True)
    say("INFO", "switched on, these threads need more", ", ".join("%s %+.1f ms" % (n, d) for d, n in more[:5]))


@case
def case_probe():
    """With a trace library (SFX_PRELOAD), key lock off: what Engine reads for a mute, a loop, a beat jump, a stop and another pitch."""
    if not os.path.exists(a.root + "/tmp/sfxone.bin"):
        return say("INFO", "no trace library")
    pads_mode("STEMS")
    js("(tr('/Engine/Deck1/Track/KeyLock').state = false, 1)")
    play()
    seek(0.1)
    marks = []

    def mark(name, code, wait):
        marks.append((name, os.stat(a.root + "/tmp/sfxone.bin").st_mtime))
        say("INFO", name, js(code))
        time.sleep(wait)
    mark("play", "deck(1).playing", 1)
    press(1)
    mark("pad 1", "parts()", 1)
    mark("loop", "act('Track/AutoLoopEnable')", 4.5)
    mark("loop off", "act('Track/AutoLoopEnable')", 0.5)
    mark("jump", "act('Track/BeatJump/JumpForward')", 0.7)
    play(False)
    time.sleep(0.4)
    play()
    mark("played again", "deck(1).playing", 0.7)
    mark("faster", "(tr('/Engine/Deck1/Speed').value = 0.9, 1)", 1)
    mark("normal", "(tr('/Engine/Deck1/Speed').value = 0.5, 1)", 0.5)
    mark("key lock", "(tr('/Engine/Deck1/Track/KeyLock').state = true, 1)", 1)
    mark("key lock off", "(tr('/Engine/Deck1/Track/KeyLock').state = false, 1)", 1)
    press(1)
    mark("pad 1", "parts()", 1)


# ---- #541: Stems on the EQ knobs, past 12 o'clock ----
STRIP = "/Engine/Mixer/Channel1/ChannelStrip/"
HIGH, MID, LOW = 4, 6, 8
ENGINE_ORDER = ["vocal", "bass", "drums", "melody"]  # StemAccessSource's, not the pads'


def strip_knob(which, v):
    """A knob's step 0-127: from the panel, or where no panel plays here (64-bit) as the controller file writes it."""
    if a.board in KNOBS:
        return knob(which, v)
    x = 0.5 if v == 64 else 0.5 + (v - 64) / 126 if v > 64 else 0.0 if v == 0 else max(0.0, min(0.499, 0.5 * (1 + np.log10(0.01 + 0.99 * (v / 63.5) ** 1.163) / 2)))
    js("(tr('%sLevel%d').value = %.6f, 1)" % (STRIP, (which - 4) // 2, x))


def strip_turn(which, a_, b_, seconds=0.3):
    at, n = frames(), max(1, int(seconds / 0.02))
    for i in range(1, n + 1):
        strip_knob(which, round(a_ + (b_ - a_) * i / n))
        time.sleep(0.02)
    return at


def strip_centre():
    stems_pads()
    for which in (HIGH, MID, LOW):
        for v in (0, 30, 64, 80, 64):
            strip_knob(which, v)
            time.sleep(0.03)


def solo_places():
    """The places stem_solo_settings changes in this Engine, from the hook's own table: [(address, what Engine has there)]."""
    source = os.environ.get("SFX_HOOK_SOURCE") or os.path.dirname(os.path.abspath(__file__)) + "/../ui-mod/engine_ui_hook.c"
    with open(source) as f:
        text = f.read()
    word = 8 if WIDE else 4
    b = text[text.index(".ls_stem_read_slot = 0x%x," % (SAS["az04" if WIDE else "gen2" if a.board in ("JP21", "JC11S", "NH10") else "gen1"] + 2 * word)):]

    def one(k):
        return [int(x, 16) for x in re.search(r"\.%s = \{?([0-9a-fx, ]+)" % k, b).group(1).split(",") if x.strip()]
    return [(one(k)[0], one(k + "_fn")[0]) for k in ("solo_update", "solo_deferred", "solo_show")] + [(one("ls_stem_read_slot")[0] + 13 * word, one("sfx_levels_fn")[0])] + \
        [(one("solo_pads")[0] + i * word, f) for i, f in enumerate(one("solo_pad_fn"))] + [(one("sfx_reader_vtable")[0] + 11 * word, one("sfx_attach_fn")[0])]


def engine_memory(at, n):
    with open(a.root + "/proc/%d/mem" % a.engine, "rb", 0) as f:
        f.seek(at)
        return f.read(n)


def solo_untouched():
    """How many of the places are Engine's own."""
    with open(a.root + "/proc/%d/maps" % a.engine) as f:
        base = min(int(line.split("-")[0], 16) for line in f if line.rstrip().endswith("/usr/Engine/Engine"))
    return sum(int.from_bytes(engine_memory(base + at, 8 if WIDE else 4), "little") == base + own for at, own in solo_places())


def solo_shared():
    """Stems FX pads need two of the places as well, the levels of the parts and a load, and keep them from the first time they are on (stem_fx_settings).
    The load belongs to Track Sound as well, always (install_song_sound, #464)."""
    with open(a.out + "/engine.log", errors="replace") as f:
        log = f.read()
    return 2 if "engine-ui-hook: Stems FX pads on" in log else int("engine-ui-hook: decks without key lock are read through hook_song_frame" in log)


def own_sas():
    all_on()
    press(1)
    mine = until(lambda: [x for x in engine_parts() if engine_part_state(x)["on"] != [True] * 4 and engine_part_state(x)["readers"][0]], bool, 5)
    press(1)
    until(lambda: js("parts()"), all, 3)
    return mine[0]


def strip_levels(sas):
    """Engine's own levels of the parts, in dB."""
    return dict(zip(ENGINE_ORDER, (float(x) for x in np.frombuffer(engine_memory(sas + (0x24 if WIDE else 0x18), 16), dtype="<f4"))))


def strip_state(sas):
    return [{k: round(v, 2) for k, v in strip_levels(sas).items()}, engine_part_state(sas)["on"], "pads %s" % js("parts()"),
            js("['Level0','Level1','Level2'].map(n => Math.round(1000 * tr('%s' + n).value) / 1000)" % STRIP), "waits %s" % js("!!(tr('%sInSoftTakeOver') || {}).state" % STRIP)]


NEVER = os.environ.get("SFX_SOLO") == "never"  # the steps of case_solo with the choice never switched on: what the bench and Engine do by themselves


def solo(on):
    if NEVER:
        return
    ui("stemsEqPast=" + ("only" if on else "louder"))
    time.sleep(2.5)  # the hook reads settings.conf at its own pace


def solo_wants(levels, stay=()):
    """What the rule makes of Engine's levels (stem_solo.h), as gains."""
    if NEVER:  # Engine's own way
        return {p: 0.0 if v <= -40 else 10 ** (v / 20) for p, v in levels.items()}
    top = max(list(levels.values()) + [0.0])
    rest = lambda x: 0.0 if x >= 10 else 0.01 + 0.99 * (1 - x / 10) ** 1.163 if x > 0 else 1.0
    return {p: 0.0 if v <= -40 else 10 ** (min(v, 0.0) / 20) * (1.0 if p in stay else rest(top - max(v, 0.0))) for p, v in levels.items()}  # by how far behind the furthest (#551)


def second_song():
    """Another copy of the test track with its Stems: Engine does nothing when a deck is given the song it has. Made here once, on a 32-bit board;
    the drive the work directory keeps has both. Its name, or None. Leaves deck 1 with the first song, playing."""
    have = [r for r in until(browse, bool, 20, 0.5) if r[1] == 3]  # the list may still be empty just after the start
    name = None
    for n in range(2, 9):
        js("(load('/media/STICK/music/parts-%d.wav', 1), 1)" % n)
        v = until(lambda: js("deck(1)"), lambda v: v["loaded"] and abs((v["bpm"] or 0) - 126.85) < 0.1, 30, 0.5)
        if len(have) > 1 and v["stemmed"]:
            name = "parts-%d" % n
            break
        if len(have) > 1 or WIDE or abs((v["bpm"] or 0) - 126.85) >= 0.1:
            continue
        track = max(browse(), key=lambda r: int(r[0]))[0]
        js("render(%s)" % json.dumps(track))
        if any(x[0] == track and x[1] == 3 for x in until(rows, lambda r: any(x[0] == track and x[1] == 3 for x in r), 120, 0.5)):
            name = "parts-%d" % n
        break
    for n in range(1, 9):
        js("(load('/media/STICK/music/parts-%d.wav', 1), 1)" % n)
        time.sleep(1)
        v = until(lambda: js("deck(1)"), lambda v: v["loaded"], 10)
        if v["stemmed"] and "parts-%d" % n != name:
            play()
            return ["parts-%d" % n, name]
    return None


@case
def case_solo():
    """Stems EQ Mode, a knob past 12 o'clock leaves only its own part (#541): each part is measured in the sound for each knob, two knobs, one right and
    one left, a load, the pads, the setting switched while a knob stands past 12, and in EQ mode; and with the choice off Engine is untouched."""
    songs = second_song()
    if not check(songs and songs[1], "two songs have their Stems", songs):
        return
    stems_eq(1)
    strip_centre()
    ready()
    n = len(solo_places()) - solo_shared()
    check(solo_untouched() == n, "the choice is off, as it is by default: Engine's %d places are its own" % n, solo_untouched())
    sas = own_sas()
    whole, ref = dict.fromkeys(PARTS, 1.0), {}
    length = 48000 * int(os.environ.get("SFX_TRACK_SECONDS", "120"))

    def where():
        """Whether the deck plays, the frame it is at, and whether its platter's motor runs."""
        return js("[deck(1).playing, tr('/Engine/Deck1/Track/TrackPosition').unnormalized, !!(tr('/Engine/Deck1/ExternalPlatterMotorOn') || {}).state]")

    def heard(beats=4):
        """The parts over some beats in which the deck really ran: `moved` is how much of that time the song went on. Silence of a deck that stands
        is the bench's, so it is tried again, and said when it does not come to run."""
        time.sleep(0.35)
        for tries in range(6):
            if where()[1] > 0.7 * length:
                seek(0.05)
                time.sleep(1)
            began, at = where(), frames()
            wait(beats)
            ended, n = where(), frames() - at
            x = pcm(at, beats * BEAT)
            moved = (ended[1] - began[1]) / rate_track / (n / rate)
            if 0.85 < moved < 1.15 and began[0] and ended[0]:
                break
            say("INFO", "bench: the deck did not run through, once more", {"plays": [began[0], ended[0]], "from": began[1], "to": ended[1], "went": round(moved, 2), "motor": ended[2]})
            play()
            time.sleep(1)
        return dict({p: loud(x[:, 0], HZ[p]) / ref.get(p, 1.0) for p in PARTS}, peak=float(np.abs(x).max()), moved=moved, plays=ended[0], place=ended[1], motor=ended[2])

    def text(got):
        return ", ".join("%s %s" % (p, db(got[p]) if got[p] > 0.004 else "silent") for p in PARTS)

    def near(part, got, want):
        """The drums' hits are 20 ms long: one that is cut at the edge of what is measured makes them up to 1.5 dB quieter."""
        return abs(got - want) < (0.004 if want == 0 else max(0.012, (0.16 if part == "drums" else 0.09) * want))

    def is_heard(what, want):
        """`loudest` goes by the highest sample at one place of one song, and the parts meet otherwise elsewhere (up to 1.06 on a busy host with nothing
        changed), so a little more than the whole track is allowed. A part that a knob makes louder is at 1.78."""
        got = heard()
        pads, lit = js("parts()"), [want[p] > 0 for p in PARTS]
        ran = "; the deck plays %s, went %.2f, at %d, motor %s" % (got["plays"], got["moved"], got["place"], got["motor"])
        if not 0.85 < got["moved"] < 1.15:
            return check(False, what, "NOT MEASURED, the deck of the bench does not run" + ran)
        if NEVER:
            want = solo_wants(strip_levels(sas))
            lit = [bool(engine_part_state(sas)["on"][ENGINE_ORDER.index(p)]) for p in PARTS]
        check(all(near(p, got[p], want[p]) for p in PARTS) and (NEVER or got["peak"] <= 1.12 * peak) and pads == lit, what,
              "%s; pads lit %s; loudest %.2f of the whole track; the knobs say %s%s" % (text(got), "".join("VMBD"[i] if x else "-" for i, x in enumerate(pads)), got["peak"] / peak,
                                                                                        {k: round(v, 1) for k, v in strip_levels(sas).items()}, ran))

    def rule(what, **k):
        is_heard(what, solo_wants(strip_levels(sas), **k))

    first = heard()
    peak = first["peak"]
    ref.update({p: first[p] for p in PARTS})
    # as it is today, for the numbers before and after
    for name, which in (("high", HIGH), ("mid", MID), ("low", LOW)):
        for v in (96, 127):
            strip_turn(which, 64, v)
            got = heard(3)
            say("INFO", "off, %s knob at %d" % (name, v), "%s; loudest %.2f of the whole track" % (text(got), got["peak"] / peak))
            strip_turn(which, v, 64)
    at = strip_turn(HIGH, 64, 127, 0.5)
    strip_turn(HIGH, 127, 64, 0.5)
    wait(1)
    quiet = clicks(pcm(at, frames() - at)[:, 0])
    check(solo_untouched() == n, "still untouched after the knobs moved", solo_untouched())
    at = press(1)
    time.sleep(1)
    press(1)
    wait(1)
    switch = clicks(pcm(at, frames() - at)[:, 0])

    solo(1)
    check(solo_untouched() == (n if NEVER else 0), "the choice is never on: still untouched" if NEVER else "the choice is on: every place is taken", solo_untouched())
    is_heard("on, every knob at 12: the whole track", whole)
    check(engine_part_state(sas)["now"] == 0, "and it is the track itself, not its parts", engine_part_state(sas)["now"])
    for name, which in (("high", HIGH), ("mid", MID), ("low", LOW)):
        for v in (72, 80, 96, 112, 120, 127):
            strip_turn(which, 64, v)
            rule("%s knob at %d" % (name, v))
            strip_turn(which, v, 64, 0.2)
    is_heard("back at 12: everything is there again", whole)
    strip_turn(HIGH, 64, 127)
    strip_turn(LOW, 64, 90)
    rule("high at 127 and low at 90: the vocal, and the drums by how far their knob is turned")
    strip_turn(LOW, 90, 66)
    rule("high at 127 and low just past 12: hardly any drums")
    strip_turn(LOW, 66, 112)
    rule("high at 127 and low at 112")
    strip_turn(LOW, 112, 90)
    strip_turn(LOW, 90, 127)
    rule("high and low at 127")
    strip_turn(HIGH, 127, 64)
    rule("high back at 12: only the drums")
    strip_turn(LOW, 127, 96)
    strip_turn(HIGH, 64, 40)
    rule("low at 96, high at 40: one right, one left")
    strip_turn(HIGH, 40, 0)
    rule("low at 96, high at its bottom")
    strip_turn(LOW, 96, 64)
    rule("low back at 12: only the one left of 12 is out")
    strip_turn(HIGH, 0, 64)
    is_heard("all at 12", whole)
    for lock in (True, False):  # no clicks, in either way of reading
        key_lock(lock)
        if not lock:
            wait(4)
            quiet = max(quiet, clicks(pcm(frames() - 3 * BEAT, 2 * BEAT)[:, 0]))
        at = strip_turn(HIGH, 64, 127, 0.5)
        strip_turn(HIGH, 127, 64, 0.5)
        strip_turn(LOW, 64, 127, 0.1)
        strip_turn(LOW, 127, 64, 0.1)
        wait(1)
        now = clicks(pcm(at, frames() - at)[:, 0])
        check(now < 1.6 * quiet + 2e-6, "key lock %s: no clicks while the knobs turn" % ("on" if lock else "off"), "%.2e above 9 kHz, %.2e with the choice off" % (now, quiet))
        strip_turn(HIGH, 64, 127)
        rule("key lock %s, high at 127" % ("on" if lock else "off"))
        strip_turn(HIGH, 127, 64)
    key_lock(True)
    # the pads
    none = dict.fromkeys(PARTS, 0.0)
    strip_turn(HIGH, 64, 127)
    press(4)
    is_heard("high at 127, the pad of the silent drums: they are back", dict(none, vocal=1.0, drums=1.0))
    strip_turn(HIGH, 127, 100)
    rule("and stay while the knob moves", stay=("drums",))
    press(4)
    rule("pressed again: out")
    press(4)
    strip_turn(HIGH, 100, 127)
    press(1)
    is_heard("the vocal's own pad: only the drums, which their pad brought back", dict(none, drums=1.0))
    press(1)
    is_heard("and back", dict(none, vocal=1.0, drums=1.0))
    strip_turn(HIGH, 127, 40)  # after a pad Engine lets its part's knob wait until it passes the level the part has, 0 dB
    strip_turn(HIGH, 40, 64)
    is_heard("at 12 everything is there", whole)
    # songs loaded while the knob stands at the far right: as it is, with a part that a pad brought back, and with the vocal out by its own pad
    def next_song(name, stems):
        js("(load('/media/STICK/music/%s.wav', 1), tr('/Engine/Deck1/Play').state = true, 1)" % name)
        time.sleep(1)
        v = until(lambda: js("deck(1)"), lambda v: v["loaded"] and bool(v["stemmed"]) == stems, 10, 0.05)
        play()
        stems_pads()
        time.sleep(2.5)  # EngineX looks at the channel again after a load
        return bool(v["stemmed"]) == stems
    for how, pad in (("nothing", None), ("the drums brought back by their pad", 4), ("the vocal out by its own pad", 1)):
        strip_turn(HIGH, 64, 127)
        if pad:
            press(pad)
            time.sleep(0.5)
        songs.reverse()
        check(next_song(songs[0], True), "another song with Stems is loaded", songs[0])
        is_heard("a song loaded with high at 127, before it %s: only the vocal" % how, dict(none, vocal=1.0))
        say("INFO", "after that load", strip_state(sas))
        strip_turn(HIGH, 127, 40)
        strip_turn(HIGH, 40, 64)
        is_heard("back at 12 after it", whole)
    strip_turn(HIGH, 64, 127)
    check(next_song("other", False), "a song without Stems is loaded")
    say("INFO", "a song without Stems, high at 127", ["loudest %.2f" % (np.abs(pcm(frames() - 2 * BEAT, 2 * BEAT)).max() / peak)] + strip_state(sas))
    check(next_song(songs[0], True), "and one with Stems again")
    state = engine_part_state(sas)
    check(state["gain"] == [1.0] * 4 and state["now"] == 0 and js("parts()") == [True] * 4 and js("!!(tr('%sInSoftTakeOver') || {}).state" % STRIP),
          "a song with Stems after one without: Engine starts it whole and lets every knob wait, as with the choice off; the pads say so", strip_state(sas))
    stems_eq(0)  # the knob was an EQ for that song and stands at its end: the channel keeps that, with the choice off too
    strip_turn(HIGH, 127, 64)
    stems_eq(1)
    time.sleep(1)
    strip_turn(HIGH, 64, 40)
    strip_turn(HIGH, 40, 127)
    is_heard("once past 12 the knob counts again", dict(none, vocal=1.0))
    # the layer: another deck on the screen changes nothing
    say("INFO", "layer", js("['3'].map(function (d) { const t = tr('/GUI/Decks/DeckLeft/ActiveDeck'); if (t) t.string = d; return t ? t.string : null })"))
    rule("another layer on the screen")
    js("['1'].map(function (d) { const t = tr('/GUI/Decks/DeckLeft/ActiveDeck'); if (t) t.string = d; return 1 })")
    # the setting, switched while the knob stands there
    solo(0)
    got = heard()
    check(NEVER or got["vocal"] > 1.5 and all(near(p, got[p], 1.0) for p in PARTS[1:]) and js("parts()") == [True] * 4, "switched off: louder again at once, the rest is back", text(got))
    solo(1)
    rule("switched on again with the knob at 127")
    # again and again, with one knob past 12 and one below: no click, and the last state counts
    strip_turn(LOW, 64, 40)
    at, r = frames(), random.Random(541)
    for i in range(10):
        if not NEVER:
            ui("stemsEqPast=" + ("louder" if i % 2 == 0 else "only"))
        time.sleep(r.choice((0.2, 0.9, 1.6)))
    time.sleep(2.5)
    now = clicks(pcm(at, frames() - at)[:, 0])
    check(now < 1.6 * max(quiet, switch) + 2e-6, "the choice switched ten times: no click", "%.2e above 9 kHz, %.2e for a pad" % (now, switch))
    rule("the last state counts: on")
    ui("stemsEqPast=louder")
    time.sleep(3)
    got = heard()
    check(NEVER or got["vocal"] > 1.5 and abs(got["melody"] - 1) < 0.09 and 0.1 < got["drums"] < 0.9, "and off", text(got))
    solo(1)
    strip_turn(LOW, 40, 64)
    # two decks: the rule of one never lands on the other
    js("(load('/media/STICK/music/%s.wav', 2), 1)" % songs[1])
    v = until(lambda: js("deck(2)"), lambda v: v["loaded"] and v["stemmed"], 10, 0.05)
    time.sleep(1.5)
    js("(tr('/Engine/Deck2/Play').state = true, tr('/Engine/Mixer/Channel2/Volume/Level').value = 0, 1)")
    time.sleep(1)
    second = [x for x in engine_parts() if x != sas and engine_part_state(x)["readers"] == [True, True]]
    if NEVER:
        second = []
    elif check(v["stemmed"] and len(second) == 1, "deck 2 has the song with its Stems too", [v["stemmed"], [engine_part_state(x)["readers"] for x in second]]):
        def both(what):
            time.sleep(0.6)
            got = [dict(zip(ENGINE_ORDER, engine_part_state(x)["gain"])) for x in (sas, second[0])]
            want = [solo_wants(strip_levels(x)) for x in (sas, second[0])]
            check(all(abs(g[p] - w[p]) < 0.002 for g, w in zip(got, want) for p in PARTS), what, "deck 1 %s, deck 2 %s" % tuple(got))
            return got

        def other_knob(n, value):
            js("(tr('/Engine/Mixer/Channel2/ChannelStrip/Level%d').value = %s, 1)" % (n, value))
        both("two decks, high at 127 on the first")
        other_knob(0, 0.9)
        both("the same knob on both")
        other_knob(0, 0.5), other_knob(2, 1.0)
        got = both("high on deck 1, low on deck 2")
        check(got[0]["vocal"] == 1 and got[0]["drums"] == 0 and got[1]["drums"] == 1 and got[1]["vocal"] == 0, "each deck has its own part", got)
        strip_turn(HIGH, 127, 64)
        time.sleep(0.5)
        got = both("deck 1 back at 12")
        check(all(g == 1 for g in got[0].values()) and got[1]["vocal"] == 0, "deck 1 is whole, deck 2 is not", got)
        js("(load('/media/STICK/music/other.wav', 2), 1)")
        until(lambda: js("deck(2)"), lambda v: v["loaded"] and not v["stemmed"], 10, 0.05)
        js("(tr('/Engine/Deck2/Play').state = true, 1)")
        time.sleep(1)
        is_heard("a deck without Stems beside it, its knob at 127: deck 1 is whole", whole)
        strip_turn(HIGH, 64, 127)
        rule("and deck 1 alone goes by its own knob")
        other_knob(2, 0.5)
    # the channel's knobs back on EQ
    say("INFO", "Stems EQ Mode on, high at 127", strip_state(sas))
    stems_eq(0)
    time.sleep(1)
    say("INFO", "Stems EQ Mode off with high at 127: the parts stay as they are, as with the choice off", [text(heard())] + strip_state(sas))
    strip_turn(HIGH, 127, 64)
    stems_eq(1)
    time.sleep(1)
    say("INFO", "Stems EQ Mode on again, high at 12: it waits", [text(heard())] + strip_state(sas))
    strip_turn(HIGH, 64, 127)
    strip_turn(HIGH, 127, 64)
    is_heard("once it passed where it stood, it counts: all at 12", whole)
    solo(0)
    stems_eq(0)


@case
def case_soloslow():
    """The song loaded next, played at once, with the choice on and a knob at the far right (#541): only that part is left within three seconds, and it
    stays so, also when every read of its Stems takes SFX_SLOW ms (250), which is what a busy unit or a slow stick does. Engine asks for the piece
    under the needle, once; a deck that has just been loaded stands, and a piece that comes too late leaves the whole song playing (#513)."""
    slow, loads = int(os.environ.get("SFX_SLOW", "250")), int(os.environ.get("SFX_LOADS", "12"))
    songs = second_song()
    if not check(songs and songs[1], "two songs have their Stems", songs):
        return
    stems_eq(1), solo(0), strip_centre(), ready()
    sas = own_sas()
    solo(1)
    for ms in (0, slow):
        took, seen_ = [], []
        for i in range(loads):
            open(a.root + "/tmp/slow.txt", "w").write("0")
            if i % 2 == 0:  # the knob goes there in the song before; every other time it stands there since the last load
                strip_turn(HIGH, 127, 64)
                time.sleep(0.5)
                strip_turn(HIGH, 64, 127)
            time.sleep(1)
            open(a.root + "/tmp/slow.txt", "w").write(str(ms))
            songs.reverse()
            if i % 3 == 2:
                play(False)
            js("(load('/media/STICK/music/%s.wav', 1), %s1)" % (songs[0], "" if i % 3 == 2 else "tr('/Engine/Deck1/Play').state = true, "))
            until(lambda: js("deck(1)"), lambda v: v["loaded"] and v["stemmed"] and v["playing"] == (i % 3 != 2), 10, 0.02)
            if i % 3 == 2:  # and some are played three seconds after they were loaded
                time.sleep(3)
                say("INFO", "it stands: parts play, asked for", [engine_part_state(sas)["now"], engine_part_state(sas)["next"] != 0])
                play()
            t, whole, states = time.time(), 0, []
            while time.time() - t < 7:
                v, now = engine_part_state(sas), int(1000 * (time.time() - t))
                brief = (v["now"], v["next"] != 0, v["stems"], v["ready"], v["silent"], tuple(v["gain"]))
                if not states or states[-1][1] != brief:
                    states.append((now, brief))
                if v["now"] != 1 or v["gain"] != [1.0, 0.0, 0.0, 0.0]:
                    whole = now + 1  # the last moment it was not so
                time.sleep(0.02)
            took.append(whole)
            seen_.append(states[-8:])
        open(a.root + "/tmp/slow.txt", "w").write("0")
        late = [i for i, x in enumerate(took) if x > 3000]
        check(took and not late, "%d ms a read, a song loaded with high at 127 and played at once: only the vocal after every one of %d loads" % (ms, len(took)),
              "the last ms of 7 s at which it was not so: %s" % took)
        for i in late:
            say("INFO", "load %d: ms, parts play, asked for, stems, ready, silent, gains" % (i + 1), seen_[i])
    # What such a load leaves when the gains came before the Stems were in place, which happens once in a dozen loads or never: the gains are right, the
    # Stems are there, and Engine has not picked the parts. Made here by hand, so that it is there every time.
    took = []
    for _ in range(5):
        until(lambda: engine_part_state(sas), lambda v: v["now"] == 1, 5, 0.02)
        with open(a.root + "/proc/%d/mem" % a.engine, "r+b", 0) as f:
            for k in ("next", "now"):
                f.seek(sas + FIELD[k])
                f.write(bytes(4))
        t = time.time()
        v = until(lambda: engine_part_state(sas), lambda v: v["now"] == 1, 4, 0.005)
        took.append(int(1000 * (time.time() - t)) if v["now"] == 1 else 9999)
        if v["now"] != 1:
            say("INFO", "it stays so", v)
            break
        time.sleep(0.5)
    check(max(took) < 1000, "the parts not picked, with the gains right and the Stems there: picked at once", "ms: %s (9999: not within 4 s)" % took)
    strip_centre()
    solo(0), stems_eq(0)


@case
def case_outload():
    """A part that an EQ knob has taken out (Stems EQ Mode, at its bottom) stays out in the song that is loaded next, in the official way of the knobs.
    Engine sets the levels again for the new song, but goes on with the whole track when that comes before the song's Stems are in place: the part the
    DJ took out is back until the knob moves. SFX_LOADS (24) songs, played at once; with SFX_STOCK=1 this is the official software."""
    loads, songs = int(os.environ.get("SFX_LOADS", "24")), second_song()
    if not check(songs and songs[1], "two songs have their Stems", songs):
        return
    stems_eq(1), strip_centre(), ready()
    sas = own_sas()
    knobs = {"high": (HIGH, 0), "mid": (MID, 1), "low": (LOW, 2)}
    for name, (which, _) in [("high", knobs["high"]), ("low", knobs["low"])]:
        strip_centre()
        strip_turn(which, 64, 0)
        until(lambda: engine_part_state(sas), lambda v: v["now"] == 1 and 0.0 in v["gain"], 5, 0.05)
        want, took, seen_ = engine_part_state(sas)["gain"], [], []
        for i in range(loads // 2):
            time.sleep(0.5)
            songs.reverse()
            js("(load('/media/STICK/music/%s.wav', 1), tr('/Engine/Deck1/Play').state = true, 1)" % songs[0])
            until(lambda: js("deck(1)"), lambda v: v["loaded"] and v["stemmed"] and v["playing"], 10, 0.02)
            t, whole, states = time.time(), 0, []
            while time.time() - t < 4:
                v, now = engine_part_state(sas), int(1000 * (time.time() - t))
                brief = (v["now"], v["next"] != 0, v["stems"], v["ready"], v["silent"], tuple(v["gain"]))
                if not states or states[-1][1] != brief:
                    states.append((now, brief))
                if v["now"] != 1 or v["gain"] != want:
                    whole = now + 1  # the last moment it was not so
                time.sleep(0.02)
            took.append(whole)
            seen_.append(states[-6:])
        late = [i for i, x in enumerate(took) if x > 3000]
        check(took and not late, "%s at its bottom, a song loaded and played: the part stays out in every one of %d loads" % (name, len(took)),
              "gains %s; the last ms of 4 s at which it was not so: %s" % (want, took))
        for i in late[:4]:
            say("INFO", "load %d: ms, parts play, asked for, stems, ready, silent, gains" % (i + 1), seen_[i])
    strip_centre()
    stems_eq(0)


@case
def case_eqstay():
    """Stems EQ Mode, a song without Stems whose treble the DJ has cut, then one with Stems on the same deck (#550): it plays whole, and the knobs move its
    parts. Between two songs without Stems the EQ stays where the knobs are. With SFX_STOCK=1 this is the official software."""
    eq = lambda: js("['EqHigh', 'EqMid', 'EqLow'].map(n => +(tr('/Engine/Mixer/Channel1/Equalizer/' + n).value).toFixed(3))")
    mode = lambda: js("tr('/Engine/Mixer/Channel1/ChannelStrip/Mode').index")
    songs = second_song()
    if not check(songs and songs[1], "two songs have their Stems", songs):
        return

    def to(song, stems):
        js("(load('/media/STICK/music/%s.wav', 1), tr('/Engine/Deck1/Play').state = true, 1)" % song)
        v = until(lambda: js("deck(1)"), lambda v: v["loaded"] and bool(v["stemmed"]) == stems and v["playing"], 15, 0.02)
        time.sleep(3)  # the page looks for two seconds after a load
        return v

    stems_eq(1), strip_centre(), ready()
    at = frames()
    wait(8)
    whole = {p: float(level(pcm(at, frames() - at)[:, 0], hz, 0.02).max()) for p, hz in HZ.items()}
    to("other", False)
    strip_turn(HIGH, 64, 0), strip_turn(LOW, 64, 20)
    time.sleep(0.5)
    cut = eq()
    check(mode() == 0 and cut[0] < 0.05 and cut[2] < 0.4, "a song without Stems: the knobs are the EQ", [mode(), cut])
    to("other", False)
    check(eq() == cut, "the next one without Stems goes by them", eq())
    to(songs[0], True)
    play(), seek(0.03)
    time.sleep(1)
    say("INFO", "the deck", js("deck(1)"))
    at = frames()
    wait(8)
    now = {p: float(level(pcm(at, frames() - at)[:, 0], hz, 0.02).max()) for p, hz in HZ.items()}
    db = {p: round(20 * float(np.log10(max(now[p], 1e-6) / max(whole[p], 1e-6))), 1) for p in HZ}
    check(mode() == 1 and eq() == [0.5] * 3, "the next one has Stems: its EQ is in the middle", [mode(), eq()])
    check(all(v > -1.5 for v in db.values()), "and it plays whole", "dB beside the same song with the knobs in the middle: %s" % db)
    strip_turn(MID, 64, 0)
    time.sleep(0.5)
    check(eq() == [0.5] * 3, "a knob moves a part, not the EQ", eq())
    strip_centre()
    stems_eq(0)


@case
def case_solobase():
    """The choice off, for a comparison with another build: the same place of the track with the same knobs, every sample kept (solo-*.npy)."""
    stems_eq(1)
    strip_centre()
    ready()
    sas = own_sas()
    key_lock(False)  # the time stretcher starts at another phase each time
    for name, at_ in (("centre", {}), ("high100", {HIGH: 100}), ("high127", {HIGH: 127}), ("low30", {LOW: 30}), ("mid100-low20", {MID: 100, LOW: 20})):
        for which, v in at_.items():
            strip_turn(which, 64, v)
        time.sleep(0.4)
        for again in "ab":
            play(False)
            time.sleep(0.5)
            seek(0.1)
            time.sleep(0.5)
            at = frames()
            play()
            wait(8)
            np.save("%s/solo-%s-%s.npy" % (a.out, name, again), pcm(at, frames() - at))
        say("INFO", name, strip_state(sas))
        for which, v in at_.items():
            strip_turn(which, v, 64)
    key_lock(True)
    stems_eq(0)


# off, settings, echo, pads, free, ends, load, tempo, loop, live. The others wait or play for minutes and run when they are named.
order = [c for c in CASES if c not in ("ready", "probe", "cost", "mutes", "rendered", "knobs", "knobfx", "knobload", "monkey", "slow", "fresh", "two", "solo", "soloslow", "solobase", "outload", "eqstay", "arrow", "arrowdecks", "arrowslow")]
for name in a.cases:
    if name not in CASES:
        sys.exit("unknown case " + name)
if not until(lambda: seen[0], bool, 150, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
try:
    time.sleep(2)
    js("dismiss()")
    if analysed_deck() if a.cases == ["live"] else stemmed_deck():
        play()
        time.sleep(1)
        if len(a.cases) == 1 and a.cases[0] in ("pads", "mutes", "rendered", "knobs", "monkey", "slow", "fresh", "two", "outload", "arrowslow"):  # nothing is measured in the sound: only what Engine says
            CASES[a.cases[0]]()
            raise SystemExit
        time.sleep(2)
        track_beat, at, tones = BEAT, frames() - 90000, {}
        for main_pair in range(a.channels // 2):
            x = pcm(at, 90000)[:, 0]
            if np.abs(x).max() < 1e-5:
                continue
            for rate in (44100, 48000, 96000):  # of the recording: Engine renders at 44.1 kHz on consoles and 48 kHz on players
                tones[main_pair, rate] = min(loud(x, HZ["melody"]), loud(x, HZ["bass"])) / float(np.sqrt(np.mean(x ** 2)))
        if not tones:
            raise RuntimeError("the sound card gets silence")
        best = max(tones.values())
        main_pair, rate = next(k for k in sorted(tones) if tones[k] > 0.95 * best)  # the main outputs come first; others play the same
        BEAT, x = round(track_beat * rate / rate_track), pcm(at, 90000)[:, 0]
        if not check(tones[main_pair, rate] > 0.4, "the recording has the test tones where they belong",
                     "outputs %d and %d, %d Hz, melody %s, bass %s, all %s" % (2 * main_pair + 1, 2 * main_pair + 2, rate, db(loud(x, HZ["melody"])),
                                                                               db(loud(x, HZ["bass"])), db(float(np.sqrt(np.mean(x ** 2)))))):
            f = np.abs(np.fft.rfft(x * np.hanning(len(x)))) * 4 / len(x)
            say("INFO", "what is there instead", ["%.0f Hz %s" % (i * rate / len(x), db(f[i])) for i in np.argsort(f)[-12:]] + ["%d,%d: %.2f" % (k + (v,)) for k, v in tones.items()])
            raise RuntimeError("nothing can be measured")
        for name in a.cases or order:
            began = time.time()
            CASES[name]()
            say("INFO", "case %s took %d s" % (name, time.time() - began), js("get('/Engine/Deck1/Track/TrackPosition')"))
        check(os.path.exists(a.root + "/proc/%d" % a.engine), "Engine is still running")
except SystemExit:
    pass
except Exception as e:  # a board that hangs or crashes is a FAIL with its reason, not a traceback in a log nobody reads
    say("FAIL", "the run stopped", repr(e))
for f in glob.glob(a.root + "/tmp/sfx*.bin"):  # what a trace library wrote (SFX_PRELOAD)
    shutil.copy(f, a.out)
print("%d failure(s)" % failures)
sys.exit(1 if failures else 0)
