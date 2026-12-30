#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: a DJ who plays four decks on the PRIME 4, on its own panel, with random but repeatable
decisions, and listens to what the sound card is given. Every step turns one to three things on, lets them overlap, turns them all off again, and then
everything has to be as before: each deck as loud in its lows, mids and highs, nothing else in the sound, the beat where it was, the same lights.
The same seed on the official software (SFX_STOCK=1) tells what is ours: gig-compare.py.

cases: setup          load the four songs, wait for their analysis, keep the drive
       set:<seed>:<steps>[:<action,action,...>], steps:<seed>:<step,step,...>
       long:<seed>:<minutes>[:<action,action,...>]  as set, for so long (SFX_SECONDS has to allow it)
Writes steps.jsonl: one line per step with what was heard and seen; long also held.tsv: what the unit's programs hold, once a minute."""
import argparse
import ctypes
import itertools
import json
import os
import queue
import random
import sys
import threading
import time
import traceback
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
SONGS = {1: (120, 52, 440, 4000), 2: (124, 67, 607, 5500), 3: (126, 83, 829, 7500), 4: (128, 101, 1129, 10000)}  # gig-songs.py

p = argparse.ArgumentParser()
p.add_argument("--port", type=int, default=9120)
p.add_argument("--js")
p.add_argument("--serve", action="store_true")
p.add_argument("--board", default="")
p.add_argument("--root", default="")
p.add_argument("--out", default=".")
p.add_argument("--channels", type=int, default=8)
p.add_argument("--engine", type=int, default=0)
p.add_argument("cases", nargs="*")
a = p.parse_args()
if a.js:
    with urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:%d/run" % a.port, data=a.js.encode()), timeout=70) as r:
        print(json.dumps(json.load(r), ensure_ascii=False))
    sys.exit(0)

waiting, answers = queue.Queue(), {}
number = iter(range(1, 1 << 30))


def run(code, seconds=60):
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
threading.Thread(target=ThreadingHTTPServer(("127.0.0.1", a.port), Handler).serve_forever, daemon=True).start()
if a.serve:
    while True:
        time.sleep(3600)


def say(kind, text, detail=""):
    line = "%s %s %s%s" % (kind, a.board, text, " | " + str(detail) if detail != "" else "")
    print(line, flush=True)
    with open(a.out + "/results.txt", "a") as f:
        f.write(line + "\n")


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


# ---------------------------------------------------------------- the panel
def http(path):
    return urllib.request.urlopen("http://127.0.0.1:8098" + path, timeout=10).read().decode()


def note(ch, n, vel):
    http("/note?ch=%d&note=%d&vel=%d" % (ch, n, vel))


def knob(ch, cc, val):
    http("/cc?ch=%d&cc=%d&val=%d" % (ch, cc, val))


def press(ch, n, beats=0.15, shift=False):
    if shift:
        note(side_shift, 28, 127) if ch == 15 else note(ch, 28, 127)
    note(ch, n, 127)
    wait(beats * 0.5)
    note(ch, n, 0)
    if shift:
        note(side_shift, 28, 0) if ch == 15 else note(ch, 28, 0)


side_shift = 4


def side(d):
    """The left or the right half of the panel, with deck d in front."""
    ch = 4 if d in (1, 3) else 5
    where = "get('/GUI/Decks/Deck%s/Layer').index" % ("Left" if ch == 4 else "Right")
    if js(where) != (d > 2):
        press(15, 27 + d)
        if until(lambda: js(where), lambda v: v == (d > 2), 5, 0.05) != (d > 2):
            say("FAIL", "deck %d did not come to the front" % d)
        wait(0.1)  # the panel's own file sees it a moment later
    return ch


# ---------------------------------------------------------------- the ears
RATE = 44100
PCM = a.root + "/tmp/pcm.raw"
FRAME = 4 * a.channels


def frames():
    return os.path.getsize(PCM) // FRAME


def wait(seconds):
    """So much sound more: on a busy host that is longer than on the clock."""
    end = frames() + int(seconds * RATE)
    while frames() < end:
        time.sleep(0.004)


def pcm(start, count, pair=0):
    start = max(0, start)
    with open(PCM, "rb") as f:
        f.seek(start * FRAME)
        x = np.frombuffer(f.read(max(0, count) * FRAME), dtype="<i4").reshape(-1, a.channels)
    return x[:, pair * 2:pair * 2 + 2].astype(np.float64) / 2147483648.0


freed = {}  # file -> how much of it was given back
libc = ctypes.CDLL(None, use_errno=True)


def forget(upto):
    """Gives back the memory of the recording up to there, and of what has been read of the panel's trace."""
    for path, size in ((PCM, upto * FRAME), (PCM + ".t", os.path.getsize(PCM + ".t") - 1 if os.path.exists(PCM + ".t") else 0), (TRACE, trace_at[0])):
        size, was = size // 4096 * 4096, freed.get(path, 0)
        if size > was:
            with open(path, "r+b") as f:
                libc.fallocate64(f.fileno(), 3, ctypes.c_longlong(was), ctypes.c_longlong(size - was))
            freed[path] = size


def db(v):
    return round(20 * float(np.log10(max(v, 1e-7))), 2)


def quiet_bands(spec, freqs):
    out = []
    for lo, hi in ((180, 380), (1400, 2800), (12500, 19000)):
        s = spec[(freqs >= lo) & (freqs < hi)]
        out.append(db(float(np.sqrt(np.sum(s ** 2)))))
    return out


def hear(x):
    """Each deck's lows, mids and highs, and what is in the sound besides them, in dB. x: one channel."""
    if len(x) < RATE // 2:
        return None
    w = np.hanning(len(x))
    s = np.abs(np.fft.rfft(x * w)) * 2 / w.sum() / np.sqrt(1.5)  # so that the lines of one tone add up to it, wherever it falls between them
    f = np.fft.rfftfreq(len(x), 1 / RATE)
    v = {}
    for d, (bpm, low, mid, high) in SONGS.items():
        v[d] = [db(float(np.sqrt(np.sum(s[np.abs(f - hz) < 4] ** 2)))) for hz in (low, mid)]
        e, at = envelope(x, high), beats(x, d)
        v[d].append(db(float(np.median([e[max(0, i - 400):i + 900].max() for i in at]))) if at else -140.0)
    v["rest"] = quiet_bands(s, f)
    return v


def envelope(x, hz, ms=8):
    """How loud what is at hz is, sample by sample (a Hann window, so that the other decks' bursts do not leak in)."""
    n = int(RATE * ms / 1000)
    w = np.hanning(n)
    size = 1 << int(np.ceil(np.log2(len(x) + n)))
    t = np.exp(-2j * np.pi * hz * np.arange(len(x)) / RATE) * x
    return 2 * np.abs(np.fft.ifft(np.fft.fft(t, size) * np.fft.fft(w, size))[n // 2:n // 2 + len(x)]) / w.sum()


def beats(x, d):
    """Where deck d's bursts are, in samples from the start."""
    e = envelope(x, SONGS[d][3])[::22]
    top = e.max()
    if top < 0.002:
        return []
    out, i = [], 0
    while i < len(e):
        if e[i] > 0.5 * top:
            out.append(i * 22)
            i += int(0.15 * RATE / 22)
        i += 1
    return out


def apart(at):
    """With all decks at one tempo: how many ms each deck's beat is beside the first deck's."""
    one = np.array(at[1], dtype=float)
    if len(one) < 2:
        return {}
    per = float(np.median(np.diff(one)))
    out = {}
    for d in [d for d in SONGS if d > 1]:
        if at[d]:
            off = [(b - one[0] + per / 2) % per - per / 2 for b in at[d]]
            out[d] = round(1000 * float(np.median(off)) / RATE, 1)
    return out


def spikes(x):
    """The loudest thing above 13 kHz in each 5 ms, where the songs have next to nothing: clicks and gaps."""
    n = 256
    y = x[:len(x) // n * n].reshape(-1, n) * np.hanning(n)
    s = np.abs(np.fft.rfft(y, axis=1))
    return s[:, int(13000 * n / RATE):].max(axis=1) / n


def silence(x):
    """The longest run of samples that are exactly zero or do not change, in ms."""
    same = np.concatenate([[0], (np.diff(x) == 0).astype(np.int8), [0]])
    edge = np.flatnonzero(np.diff(same))
    return round(1000 * float((edge[1::2] - edge[::2]).max()) / RATE, 2) if len(edge) else 0.0


# ---------------------------------------------------------------- the eyes
TRACE = a.root + "/tmp/ctlseq-trace.log"
trace_at = [0]
lights = {}


def look():
    """The panel's lights: what each was last sent, and all it was sent since the last look."""
    changed = {}
    with open(TRACE, errors="replace") as f:
        f.seek(trace_at[0])
        for line in iter(f.readline, ""):
            if not line.endswith("\n"):
                break
            trace_at[0] = f.tell()
            w = line.split()
            if len(w) < 3 or w[1] != "OUT":
                continue
            m = [v for v in w[2:] if len(v) == 2]
            if m[0][0] == "F":
                key, val = " ".join(m[:9]), " ".join(m[9:-1])
            elif len(m) == 3:
                kind = m[0][0]
                if kind == "8":
                    m[0], m[2] = "9" + m[0][1], "00"
                key, val = m[0] + " " + m[1], m[2]
            else:
                continue
            lights[key] = val
            changed.setdefault(key, []).append(val)
    return changed


STATE = """[1,2,3,4].map(n => { const e = q => { const t = tr('/Engine/Deck' + n + '/' + q); return t || {} };
 return { play: e('PlayState').state, pos: e('Track/PlayPosition').value, posu: e('Track/PlayPosition').unnormalized, bpm: e('CurrentBPM').unnormalized, loop: e('Track/LoopEnableState').state,
 slip: e('Track/SlipModeActive').state, lock: e('Track/KeyLock').state, dir: e('Track/Direction').state, sync: e('SyncMode').index, synced: e('SyncPlayState').state, master: e('DeckIsMaster').state, key: e('Track/KeyOffset').unnormalized,
 view: e('Pads/View').string, speed: e('Speed').value, loaded: e('Track/SongLoaded').state, beat: e('BeatNumber').unnormalized } })"""


def state():
    return js(STATE)


# ---------------------------------------------------------------- what a DJ does. Each gives back what turns it off again.
ACTIONS = {}


def action(weight):
    def add(f):
        ACTIONS[f.__name__] = (f, weight)
        return f
    return add


@action(3)
def eq(r, d):
    band, v = r.choice([4, 6, 8]), r.choice([0, 0, 20, 100, 127])
    knob(d - 1, band, v)
    return "cc%d=%d" % (band, v), lambda: knob(d - 1, band, 64)


@action(1)
def trim(r, d):
    v = r.choice([0, 30, 90])
    knob(d - 1, 3, v)
    return "%d" % v, lambda: knob(d - 1, 3, 64)


@action(2)
def fader(r, d):
    v = r.choice([0, 0, 40, 90])
    knob(d - 1, 14, v)
    return "%d" % v, lambda: knob(d - 1, 14, 127)


@action(2)
def crossfader(r, d):
    v = r.choice([0, 127, 30, 100])
    knob(15, 14, v)
    return "%d" % v, lambda: knob(15, 14, 64)


@action(4)
def sweep(r, d):
    kind, v = r.choice([12, 13, 14, 15]), r.choice([5, 30, 50, 80, 100, 122])
    press(15, kind)
    wait(0.2)
    knob(d - 1, 11, v)

    def off():
        knob(d - 1, 11, 64)
        wait(0.2)
        press(15, kind)
    return "fx%d=%d" % (kind - 11, v), off


@action(5)
def beat_fx(r, d):
    """One of the 26 effects of a unit, on this deck and perhaps on another, for longer or shorter beats."""
    unit, k, more, longer, wet = r.choice([1, 2]), r.randrange(26), r.choice([0, 0, 1, 2]), r.choice([0, 0, 1, 2, 3, -1, -2, -3]), r.choice([127, 127, 64])
    ch, path = 5 + unit, "/Engine/Mixer/DJFxUnit%d/" % unit
    on = sorted({d} | {r.choice(sorted(SONGS)) for _ in range(more)})
    js("(tr('%sEffectIndex').unnormalized = %d, 1)" % (path, round(k * 389 / 25)))
    want = js("[1,2,3,4].map(n => get('/Engine/Mixer/Channel' + n + '/FxSlot%d').state)" % unit)
    for n in range(1, 5):
        if want[n - 1] != (n in on):
            press(n - 1, unit)
    for _ in range(abs(longer)):
        press(ch, 10 if longer > 0 else 9, 0.1)
    knob(ch, 4, wet)
    wait(0.1)
    press(ch, 6)

    def off():
        press(ch, 6)
        wait(0.1)
        for _ in range(abs(longer)):
            press(ch, 9 if longer > 0 else 10, 0.1)
        knob(ch, 4, 64)
    return "unit%d effect %d on %s beats%+d wet%d" % (unit, k, on, longer, wet), off


@action(4)
def auto_loop(r, d):
    ch = side(d)
    turns = r.choice([0, 0, -1, -3, -6, 2])
    press(ch, 39)
    wait(r.choice([0.3, 1.0]))
    for _ in range(abs(turns)):
        knob(ch, 32, 127 if turns < 0 else 1)
        wait(0.06)

    def off():
        c = side(d)
        press(c, 39)
        for _ in range(abs(turns)):
            knob(c, 32, 1 if turns < 0 else 127)
            time.sleep(0.03)
    return "turns%+d" % turns, off


@action(2)
def manual_loop(r, d):
    ch = side(d)
    press(ch, 37)
    wait(r.choice([0.5, 0.97, 1.9]))
    press(ch, 38)
    return "", lambda: press(side(d), 39)


@action(4)
def slip(r, d):
    ch, what = side(d), r.choice(["loop", "jump", "reverse", "cue", "only"])
    press(ch, 36)
    wait(0.2)
    if what == "loop":
        press(ch, 39)
    elif what == "jump":
        press(ch, r.choice([6, 7]))
    elif what == "reverse":
        note(ch, 28, 127), note(ch, 1, 127), note(ch, 1, 0), note(ch, 28, 0)
    elif what == "cue":
        press(ch, 15)

    def off():
        c = side(d)
        if what == "loop":
            press(c, 39)
        elif what == "reverse":
            note(c, 28, 127), note(c, 1, 127), note(c, 1, 0), note(c, 28, 0)
        wait(0.2)
        press(c, 36)
    return what, off


@action(3)
def censor(r, d):
    ch = side(d)
    note(ch, 1, 127)
    return "", lambda: note(side(d), 1, 0)


@action(4)
def roll(r, d):
    ch, pad = side(d), r.randrange(8)
    press(ch, 13)
    wait(0.2)
    note(ch, 15 + pad, 127)

    def off():
        c = side(d)
        note(c, 15 + pad, 0)
        wait(0.2)
        press(c, 11)
    return "pad%d %s" % (pad + 1, js("get('/Engine/Deck%d/Pads/View').string" % d)), off


@action(3)
def hot_cue(r, d):
    ch = side(d)
    pads = [r.randrange(8) for _ in range(r.randrange(1, 6))]
    for n in pads:
        press(ch, 15 + n, 0.1)
        wait(r.choice([0.12, 0.25, 0.5]))
    return str(pads), None


@action(2)
def beat_jump(r, d):
    ch, n = side(d), r.randrange(1, 4)
    for _ in range(n):
        press(ch, 7, 0.1)
    return "x%d" % n, lambda: [press(side(d), 6, 0.1) for _ in range(n)]


@action(2)
def sync(r, d):
    press(side(d), 8, shift=synced[0])

    def off():
        press(side(d), 8, shift=not synced[0])
        wait(0.3)
        if not synced[0]:
            slider_home(d)
    return "off" if synced[0] else "on", off


synced = [False]


def slider_home(d):
    """Back to the song's own tempo: the slider takes over only where it passes the tempo the deck has."""
    ch = side(d)
    for x in (0, 4096, 8192, 12288, 16383, 12288, 8192):
        knob(ch, 0x1f, x >> 7), knob(ch, 0x4b, x & 127)
        time.sleep(0.03)


@action(2)
def key_lock(r, d):
    press(side(d), 34)
    return "", lambda: press(side(d), 34)


@action(3)
def pitch(r, d):
    """The slider away and back, in its 14 bits."""
    ch, v = side(d), r.choice([0, 2000, 6000, 7000, 9500, 12000, 16383])

    def to(x):
        c = side(d)
        knob(c, 0x1f, x >> 7), knob(c, 0x4b, x & 127)
    to(8192 + (v - 8192) // 2)
    wait(0.1)
    to(v)
    return "%d" % v, lambda: to(8192)


@action(2)
def bend(r, d):
    ch, n = side(d), r.choice([29, 30])
    note(ch, n, 127)
    return "%d" % n, lambda: note(side(d), n, 0)


@action(2)
def scratch(r, d):
    ch = side(d)
    note(ch, 33, 127)
    at = r.randrange(16384)
    for _ in range(r.randrange(10, 60)):
        at = (at + r.choice([-300, -120, 120, 300])) % 16384
        knob(ch, 0x37, at >> 7), knob(ch, 0x4d, at & 127)
        time.sleep(0.008)
    return "", lambda: note(side(d), 33, 0)


@action(1)
def needle(r, d):
    to = r.uniform(0.05, 0.6)
    js("(tr('/Engine/Deck%d/Track/SetSongPosition').value = %.4f, 1)" % (d, to))
    return "%.3f" % to, None


@action(2)
def key_shift(r, d):
    n, up = r.randrange(1, 5), r.random() < 0.5
    for _ in range(n):
        js("(tr('/Engine/Deck%d/Track/%s').state = true, 1)" % (d, "IncrementKey" if up else "DecrementKey"))
        time.sleep(0.03)

    def off():
        for _ in range(n):
            js("(tr('/Engine/Deck%d/Track/%s').state = true, 1)" % (d, "DecrementKey" if up else "IncrementKey"))
            time.sleep(0.03)
    return "%+d" % (n if up else -n), off


@action(2)
def slicer(r, d):
    ch = side(d)
    press(ch, 14)
    wait(0.3)
    pads = [r.randrange(8) for _ in range(r.randrange(1, 5))]
    for n in pads:
        press(ch, 15 + n, 0.3)
        wait(0.15)
    v = js("get('/Engine/Deck%d/Pads/View').string" % d)

    def off():
        press(side(d), 11)
    return "%s %s" % (v, pads), off


@action(2)
def stop_start(r, d):
    press(side(d), 10)
    return "", lambda: press(side(d), 10)


@action(1)
def headphones(r, d):
    press(d - 1, 13)
    return "", lambda: press(d - 1, 13)


@action(1)
def next_song(r, d):
    """Fader down, stop, the other copy on the deck while three play, start, fader up."""
    knob(d - 1, 14, 0)
    press(side(d), 10)
    wait(0.4)
    copy[d] = "b" if copy[d] == "a" else "a"
    song = "parts-1" if len(SONGS) == 3 and d == 1 else "gig-%d%s" % (d, copy[d])
    js("load('/media/STICK/music/%s.wav', %d)" % (song, d))
    until(lambda: state()[d - 1], lambda v: v["loaded"] and not v["play"], 15)
    wait(1.0)

    def off():
        press(side(d), 10)
        wait(0.2)
        knob(d - 1, 14, 127)
    return copy[d], off


# ---- what only EngineX has: with x: in front of the seed
def ui(**q):
    """Settings, as the deck's screen sends them."""
    urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8080/v1/enginex/ui?" + "&".join("%s=%s" % v for v in q.items()), method="POST"), timeout=10).read()


def ours(weight):
    def add(f):
        ACTIONS[f.__name__] = (f, weight)
        OURS.add(f.__name__)
        return f
    return add


OURS = set()
STYLES = ["spiral", "pitch_echo", "slip_roll", "dub_echo", "space", "filter", "jet", "crush", "echo", "noise", "pitch", "reverb", "sweep", "gate_comp", "auto_tune", "low_cut_echo", "mobius_saw"]


@ours(8)
def color_fx(r, d):
    style, kind, v, more = r.choice(STYLES), r.choice([12, 13, 14, 15]), r.choice([5, 30, 50, 80, 100, 122]), r.choice([0, 0, 1])
    ui(pioneerFx=style, colorFxSlot="all")
    on = sorted({d} | {r.choice(sorted(SONGS)) for _ in range(more)})
    wait(2.2)  # the hook reads the settings at its own pace
    press(15, kind)
    wait(0.2)
    for n in on:
        knob(n - 1, 11, v)
    if r.random() < 0.4:  # moved while it sounds
        for x in range(8):
            knob(d - 1, 11, max(1, min(126, v + r.randrange(-20, 20))))
            wait(0.08)

    def off():
        for n in on:
            knob(n - 1, 11, 64)
        wait(0.2)
        press(15, kind)
        if r.random() < 0.5:
            wait(1.0)
        ui(pioneerFx="off")
    return "%s fx%d=%d on %s" % (style, kind - 11, v, on), off


@ours(2)
def output_eq(r, d):
    v = [r.choice([-12, -6, 0, 3, 6]) for _ in range(3)]
    ui(outputEq=1, outputEqLow=v[0], outputEqMid=v[1], outputEqHigh=v[2])
    wait(2.2)
    return str(v), lambda: ui(outputEq=0)


@ours(1)
def soft_clipper(r, d):
    ui(masterLimiter=1)
    wait(2.2)
    return "", lambda: ui(masterLimiter=0)


@ours(1)
def auto_gain(r, d):
    ui(autoGain=1)
    wait(2.2)
    return "", lambda: ui(autoGain=0)


@ours(3)
def fader_echo(r, d):
    ui(upfaderEcho=1)
    wait(2.2)
    for v in (90, 40, 0):
        knob(d - 1, 14, v)
        wait(0.02)

    def off():
        knob(d - 1, 14, 127)
        ui(upfaderEcho=0)
    return "", off


@ours(3)
def beat_fx_ms(r, d):
    ms = r.choice([10, 60, 250, 500, 1300, 4000])
    ui(fxTimeMode="ms", fxTimeMs=ms)
    wait(2.2)
    said, off = beat_fx(r, d)

    def end():
        off()
        ui(fxTimeMode="beats")
    return "%d ms %s" % (ms, said), end


@ours(2)
def reverb_tail(r, d):
    v = r.choice(["5-8s", "8-12s", "follow"])
    ui(reverbOffTail=v)
    wait(2.2)
    return v, lambda: ui(reverbOffTail="off")


# ---- the deck with Stems, in the sets whose seed begins with stems
STEMS = set()


def stems(weight):
    def add(f):
        ACTIONS[f.__name__] = (f, weight)
        STEMS.add(f.__name__)
        return f
    return add


def heard_parts():
    return js("[1,2,3,4].map(n => !!get('/Engine/Deck1/Pads/Pad' + n + '/BackgroundActive').state)")


@stems(6)
def stem_pads(r, d):
    """Parts off and on again on the pads, some of them with the effect."""
    ch = side(1)
    js("(tr('/Engine/Deck1/Pads/View').string = 'STEMS', 1)")
    wait(0.7)
    pads, fx = r.sample(range(4), r.randrange(1, 4)), r.random() < 0.5
    for n in pads:
        press(ch, 15 + n + (4 if fx else 0), 0.1)
        wait(r.choice([0.05, 0.3, 1.0]))

    def off():
        c = side(1)
        for n, on in enumerate(heard_parts()):
            if not on:
                press(c, 15 + n, 0.1)
                wait(0.1)
        press(c, 11)
    return "%s %s -> %s" % ("fx" if fx else "plain", pads, heard_parts()), off


@stems(5)
def stem_knobs(r, d):
    """The EQ knobs of a channel that is on Stems: down at once or slowly, and up again."""
    cc, slow = r.choice([4, 6, 8]), r.random() < 0.4
    for v in ([64, 40, 20, 0] if slow else [0]):
        knob(0, cc, v)
        wait(0.4 if slow else 0.02)

    def off():
        knob(0, cc, 64)
    return "cc%d %s, strip %s" % (cc, "slowly" if slow else "at once", js("get('/Engine/Mixer/Channel1/ChannelStrip/Mode').index")), off


copy = {d: "a" for d in SONGS}


# ---------------------------------------------------------------- the set
def neutral():
    for d in SONGS:
        for c, v in ((3, 64), (4, 64), (6, 64), (8, 64), (11, 64), (14, 127)):
            knob(d - 1, c, v)
    knob(15, 14, 64)
    for ch in (4, 5):
        knob(ch, 0x1f, 64), knob(ch, 0x4b, 0)
    for u in (6, 7):
        knob(u, 4, 64)


def listen(seconds=2.0):
    """What is heard now, over so many seconds."""
    look()
    at = frames()
    wait(seconds + 0.05)
    x = pcm(at, int(seconds * RATE))[:, 0]
    v = hear(x)
    v["click"] = db(float(spikes(x).max()))
    v["dead"] = silence(x)
    v["peak"] = db(float(np.abs(x).max()))
    phones = hear(pcm(at, int(seconds * RATE), 2)[:, 0])
    v["phones"] = {d: phones[d] for d in SONGS}
    v["outputs"] = [db(float(np.abs(pcm(at, int(seconds * RATE), n)[:, 0] - x).max())) for n in (1, 3)] + [db(float(np.abs(pcm(at, int(seconds * RATE))[:, 1] - x).max()))]
    v["beats"] = {d: beats(x, d) for d in SONGS}
    v["apart"] = apart(v["beats"]) if synced[0] else {}
    v["lights"] = {k: sorted(set([lights[k]] + c)) for k, c in look().items()}
    v["lit"] = dict(lights)
    return v


def setup():
    if any(c.startswith(("set:stems", "steps:stems")) for c in a.cases):
        # deck 1 has the song with Stems (stem-fx-parts.go), and deck 4 stays empty: its lows are too near
        SONGS[1] = (60 * 48000 / 22704, 100, 523, 5000)
        del SONGS[4]
        ui(stemsFx=1, stemsEqMode=1)
    until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 90, 1)
    time.sleep(3)
    js("dismiss()")
    ok = True
    for c in "a":
        for d in SONGS:
            for _ in range(3):
                js("load('/media/STICK/music/%s.wav', %d)" % ("parts-1" if len(SONGS) == 3 and d == 1 else "gig-%d%s" % (d, c), d))
                v = until(lambda: js("deck(%d)" % d), lambda v: v["loaded"] and v["analyzed"] and abs((v["bpm"] or 0) - SONGS[d][0]) < 0.2, 30, 0.3)
                if v["analyzed"] and abs((v["bpm"] or 0) - SONGS[d][0]) < 0.2:
                    break
            say("PASS" if abs((v["bpm"] or 0) - SONGS[d][0]) < 0.2 else "FAIL", "song %d%s is on deck %d and analysed" % (d, c, d), v)
            ok = ok and abs((v["bpm"] or 0) - SONGS[d][0]) < 0.2
    neutral()
    wait(2)
    for d in SONGS:
        for _ in range(4):  # a busy host needs its time after a load
            if state()[d - 1]["play"]:
                break
            press(side(d), 10)
            until(lambda: state()[d - 1]["play"], bool, 4)
    ok = ok and all(state()[d - 1]["play"] for d in SONGS)
    until(lambda: listen(1.0)["dead"], lambda v: v < 1, 20)
    for ch, d in ((4, 1), (5, 2)):
        side(d)
    wait(1)
    return ok


def far(base, v):
    """What is not as it was."""
    out = []
    for d in SONGS:
        for name, was, now in zip(("lows", "mids", "highs"), base[d], v[d]):
            far_enough = 0.7 if name != "highs" else 3.5  # the time-stretching moves a burst's height by up to 3 dB, the official software's too
            if abs(was - now) > far_enough:
                out.append("deck %d %s %+.1f dB" % (d, name, now - was))
    for name, was, now in zip(("200-380 Hz", "1.4-2.8 kHz", "above 12.5 kHz"), base["rest"], v["rest"]):
        if now > max(was, -90) + 6:
            out.append("%s %.0f dB, was %.0f" % (name, now, was))
    for d, ms in v["apart"].items():
        if abs(ms - base["apart"].get(d, 0)) > 8:
            out.append("deck %s is %.0f ms beside the beat, was %.0f" % (d, ms, base["apart"].get(d, 0)))
    for d in SONGS:
        if v["phones"][d][0] > max(-80, base["phones"][d][0] + 1):
            out.append("deck %d is in the headphones, %.0f dB" % (d, v["phones"][d][0]))
    for name, was, now in zip(("booth", "zone", "right side"), base["outputs"], v["outputs"]):
        if now > max(was, -90) + 3:
            out.append("%s is %.0f dB beside the main output, was %.0f" % (name, now, was))
    if v["dead"] > 1:
        out.append("silence of %.1f ms" % v["dead"])
    return out


def other_state(base, now):
    out = []
    for d in (n - 1 for n in SONGS):
        for k in ("play", "loop", "slip", "lock", "dir", "key", "view", "sync"):
            if base[d][k] != now[d][k]:
                out.append("deck %d %s: %s, was %s" % (d + 1, k, now[d][k], base[d][k]))
        if abs((base[d]["bpm"] or 0) - (now[d]["bpm"] or 0)) > 0.02:
            out.append("deck %d bpm %.2f, was %.2f" % (d + 1, now[d]["bpm"] or 0, base[d]["bpm"] or 0))
    return out


def keep(name, start, count):
    import wave
    x = np.clip(pcm(start, count) * 32767, -32768, 32767).astype("<i2")
    with wave.open("%s/%s.wav" % (a.out, name), "wb") as w:
        w.setnchannels(2), w.setsampwidth(2), w.setframerate(RATE)
        w.writeframes(x.tobytes())


def home(d):
    """Before a deck runs out: back towards its start."""
    js("(tr('/Engine/Deck%d/Track/SetSongPosition').value = 0.05, 1)" % d)


def held(at):
    """What Engine and the services hold now: name, resident and own memory (kB), threads, open files, processor seconds; and what stands in the unit's memory disks."""
    rows, proc = [], a.root + "/proc/"  # the unit's own: the driver sees the host's
    for pid in filter(str.isdigit, os.listdir(proc)):
        try:
            argv = open(proc + pid + "/cmdline", "rb").read().split(b"\0")
            name = os.path.basename(argv[0]).decode(errors="replace")
            if name not in ("Engine", "enginex-suite", "rb-bridge", "dbus-daemon"):
                continue
            st = dict(line.split(":", 1) for line in open(proc + pid + "/status") if ":" in line)
            cpu = open(proc + pid + "/stat").read().rsplit(")", 1)[1].split()
            rows.append((name, pid, *(st[k].split()[0] for k in ("VmRSS", "RssAnon", "Threads")), len(os.listdir(proc + pid + "/fd")), round((int(cpu[11]) + int(cpu[12])) / os.sysconf("SC_CLK_TCK"))))
        except (OSError, ValueError, KeyError, IndexError):
            continue
    for folder in ("/tmp", "/run", "/data", "/dev/shm"):
        size = count = 0
        for here, _, names in os.walk(a.root + folder):
            for n in names:
                try:
                    size += os.lstat(os.path.join(here, n)).st_blocks * 512
                    count += 1
                except OSError:
                    pass
        rows.append((folder, size, count))
    with open(a.out + "/held.tsv", "a") as f:
        f.writelines("%d\t%s\n" % (at, "\t".join(map(str, r))) for r in rows)


def play_set(seed, steps, only=None, minutes=0):
    if seed.startswith("wide"):
        for d in SONGS:  # the widest tempo range: 50 %
            js("(t => { t.index = t.maximum === undefined ? 5 : t.maximum; return get('/Engine/Deck%d/SpeedRange') })(tr('/Engine/Deck%d/SpeedRange'))" % (d, d))
        say("INFO", "tempo range", js("get('/Engine/Deck1/SpeedRange')"))
    synced[0] = seed.startswith("sync")
    for d in SONGS:
        home(d)
    if synced[0]:  # with Quantise, so that a jump comes back on the beat of the others
        js("(tr('/Engine/Master/QuantizeEnabled').state = true, 1)")
        wait(1)
        for d in SONGS:
            press(side(d), 8)
            wait(0.4)
    names = [n for n in ACTIONS if (n in only if only else (n not in OURS or seed.startswith("x")) and (n not in STEMS or seed.startswith("stems")))]
    weights = [ACTIONS[n][1] for n in names]
    log = open(a.out + "/steps.jsonl", "a")
    neutral()
    wait(4)
    base_state, base = state(), listen()
    log.write(json.dumps({"step": -1, "seed": seed, "heard": base, "state": base_state}) + "\n")
    say("INFO", "baseline", json.dumps({k: base[k] for k in (*SONGS, "rest", "click", "dead", "peak")}))
    bad, started, looked = 0, time.time(), 0
    for step in itertools.count() if minutes else range(steps) if isinstance(steps, int) else steps:
        if minutes:
            if time.time() - started > minutes * 60:
                break
            if time.time() - looked > 60:
                looked = time.time()
                held(round(looked - started))
        r = random.Random("%s-%d" % (seed, step))
        decks = sorted(SONGS)
        if os.path.exists(a.out + "/next"):  # on to the next case
            os.remove(a.out + "/next")
            break
        begin = frames()
        doing, offs = [], []
        try:
            for _ in range(r.choice([1, 1, 2, 2, 3])):
                name, d = r.choices(names, weights)[0], r.choice(decks)
                if name in STEMS and seed.startswith("stems"):
                    d = 1
                if any(n == name for n, _, _ in doing):  # two of a kind would undo each other's undoing
                    continue
                said, off = ACTIONS[name][0](r, d)
                doing.append((name, d, said))
                if off:
                    offs.append((name, off))
                wait(r.choice([0.2, 0.5, 1.0, 2.0]))
            during = listen(1.0)
            r.shuffle(offs)
            for _, off in offs:
                off()
                wait(r.choice([0.1, 0.3, 0.8]))
        except Exception as e:  # noqa: BLE001
            say("FAIL", "step %s-%d stopped" % (seed, step), "%s %s" % (doing, traceback.format_exc()[-600:]))
            raise
        done = frames()
        wait(1.5)
        after, now = listen(1.5), state()
        wrong = far(base, after)
        late = None
        if wrong:  # a long echo may still be dying away
            wait(6)
            late = listen(1.5)
            wrong = ["after %s: %s" % ("8 s", "; ".join(far(base, late)))] if far(base, late) else ["gone after 8 s: " + "; ".join(wrong)]
        off_state = other_state(base_state, now)
        x = pcm(begin, frames() - begin)[:, 0]
        sp = spikes(x)
        clicks = [round(i * 256 / RATE, 2) for i in np.flatnonzero(sp > 10 ** (base["click"] / 20) * 3)[:20]]
        kind = "FAIL" if (wrong and "gone" not in wrong[0]) or off_state else "INFO" if wrong else "PASS"
        bad += kind == "FAIL"
        say(kind, "step %s-%d %s" % (seed, step, "; ".join("%s deck %d %s" % v for v in doing)), "; ".join(wrong + off_state))
        log.write(json.dumps({"step": step, "seed": seed, "doing": doing, "during": during, "after": after, "late": late, "state": now, "wrong": wrong, "state_wrong": off_state, "clicks": clicks,
                              "peak_all": db(float(np.abs(x).max())), "dead_all": silence(x), "at": begin, "off_at": done, "end": frames()}) + "\n")
        log.flush()
        if kind == "FAIL" and bad <= 12:
            keep("%s-%d" % (seed, step), begin, frames() - begin)
        if kind == "FAIL":  # what a DJ would do, so that the next step begins well
            repair(base_state)
        forget(frames() - RATE)
        for d, v in enumerate(state(), 1):
            if d in SONGS and (v["pos"] or 0) > 0.7 and v["play"]:
                home(d)
    say("INFO", "set %s" % seed, "%s steps, %d with something left over" % (step if minutes else steps, bad))


def repair(base):
    neutral()
    now = state()
    for u in (1, 2):
        if js("get('/Engine/Mixer/DJFxUnit%d/Active').state" % u):
            press(5 + u, 6)
    for d in SONGS:
        was, v = base[d - 1], now[d - 1]
        ch = side(d)
        if v["loop"]:
            press(ch, 39)
        if v["slip"] != was["slip"]:
            press(ch, 36)
        if v["lock"] != was["lock"]:
            press(ch, 34)
        if v["dir"] != was["dir"]:
            js("(tr('/Engine/Deck%d/Track/Direction').state = %s, 1)" % (d, "true" if was["dir"] else "false"))
        if v["view"] != was["view"]:
            press(ch, 11)
        if v["sync"] != was["sync"]:
            press(ch, 8, shift=not synced[0])
        if not synced[0] and abs((v["bpm"] or 0) - (was["bpm"] or 0)) > 0.02:
            slider_home(d)
        if v["key"] != was["key"]:  # as a DJ does it: Key Reset. Writing KeyOffset changes the display only, the deck goes on sounding at the old key
            js("(tr('/Engine/Deck%d/Track/KeyReset').state = true, 1)" % d)
            for _ in range(abs(was["key"] or 0)):
                wait(0.03)
                js("(tr('/Engine/Deck%d/Track/%s').state = true, 1)" % (d, "IncrementKey" if was["key"] > 0 else "DecrementKey"))
        if not v["play"]:
            press(ch, 10)
    for ch, d in ((4, 1), (5, 2)):
        side(d)
    wait(2)


def load_and_play(count, deck_n, kinds):
    """A song put on a stopped deck and started at once, as a DJ in a hurry does: when does it sound, and does it go on?"""
    r = random.Random(count)
    for n in range(count):
        for kind in kinds:
            d = deck_n
            name = {"fresh": "fresh-%02d.wav" % (n + 1), "known": "gig-%d%s.wav" % (1 + n % 4, "ab"[n % 2]), "parts": "parts-1.wav"}[kind]
            if js("deck(%d).playing" % d):
                press(side(d), 10)
                wait(0.5)
            side(d)
            js("load('/media/STICK/music/%s', %d)" % (name, d))
            t0 = time.time()
            pause = r.choice([0.0, 0.2, 0.5, 1.0, 2.0])
            until(lambda: js("deck(%d).loaded" % d), bool, 20, 0.05)
            loaded = time.time() - t0
            wait(pause)
            at = frames()
            press(side(d), 10)
            seen, last, end = [], None, time.time() + 14
            while time.time() < end:
                v = js("(v => [v.playing, v.analyzed, v.bpm, tr('/Engine/Deck%d/Track/PlayPosition').value])(deck(%d))" % (d, d))
                if v[:3] != last:
                    seen.append([round((frames() - at) / RATE, 2)] + v)
                    last = v[:3]
                time.sleep(0.05)
            x = np.abs(pcm(at, frames() - at)[:, 0])
            hop = RATE // 100
            loud = x[:len(x) // hop * hop].reshape(-1, hop).max(axis=1) > 0.002
            edge = np.flatnonzero(np.diff(np.concatenate([[False], loud, [False]]).astype(int)))
            heard = [(round(a / 100, 2), round(b / 100, 2)) for a, b in zip(edge[::2], edge[1::2])]
            good = len(heard) == 1 and heard[0][0] < 1.5 and heard[0][1] > len(loud) / 100 - 0.1
            say("PASS" if good else "FAIL", "load %s on deck %d, play after %.1f s" % (name, d, pause), "loaded in %.2f s, heard %s of %.1f s, states %s" % (loaded, heard, len(loud) / 100, seen))
            forget(frames() - RATE)


def eq_after_load(count):
    """Stems EQ Mode on: is the channel on Stems after each load of a song that has them? With the order in which Engine and the screen's file change it."""
    ui(stemsEqMode=1)
    until(lambda: js("root.scStemsEqMode"), bool, 15)
    js("""(probe.shots = [], ['Engine/Mixer/Channel1/ChannelStrip/Mode', 'Engine/Deck1/Track/Stemmed', 'Engine/Deck1/Track/SongLoaded', 'Engine/Deck1/Track/SongAnalyzed'].forEach(p => {
        const t = tr('/' + p); const say = () => probe.shots.push([Date.now(), p.split('/').pop(), t.index === undefined ? t.state : t.index]);
        for (const k of ['stateChanged', 'indexChanged']) if (t[k]) t[k].connect(say) }), 1)""")
    bad = 0
    for n in range(count):
        for name in ("other", "parts-1"):
            js("(probe.shots = [], load('/media/STICK/music/%s.wav', 1))" % name)
            want = name == "parts-1"
            until(lambda: js("deck(1)"), lambda v: v["loaded"] and v["stemmed"] == want, 25, 0.1)
            wait(2.5 if want else 0.6)
        got, log = js("get('/Engine/Mixer/Channel1/ChannelStrip/Mode').index"), js("probe.shots")
        # Engine's own change back to EQ, as late as it came once: after the song is loaded. And a DJ's own, long after.
        back = "(tr('/Engine/Mixer/Channel1/ChannelStrip/Mode').index = 0, 1)"
        if n < 6:
            js("load('/media/STICK/music/other.wav', 1)")
            until(lambda: js("deck(1)"), lambda v: v["loaded"] and not v["stemmed"], 25, 0.1)
            js("(probe.shots = [], load('/media/STICK/music/parts-1.wav', 1))")
            until(lambda: js("deck(1)"), lambda v: v["loaded"] and v["stemmed"], 25, 0.02)
            js(back)
            wait(2.6)
            late = js("get('/Engine/Mixer/Channel1/ChannelStrip/Mode').index")
            js(back)
            wait(2.0)
            own = js("get('/Engine/Mixer/Channel1/ChannelStrip/Mode').index")
            say("PASS" if (late, own) == (1, 0) else "FAIL", "load %d: put back by Engine after the load, then by the DJ" % n, "%s, %s" % (late, own))
        t0 = log[0][0] if log else 0
        bad += got != 1
        say("PASS" if got == 1 else "FAIL", "load %d: the channel is on Stems" % n, "%s, %s" % (got, " ".join("%d:%s=%s" % (t - t0, k, v) for t, k, v in log)))
    say("INFO", "loads", "%d, %d without the Stems EQ" % (count, bad))


rc = 0
until(lambda: os.path.exists(PCM) and frames() > RATE, bool, 120, 0.5)
until(lambda: run("1", 5).get("value"), bool, 120)
try:
    if not (a.cases and a.cases[0].startswith(("load:", "eq:"))) and not setup():
        rc = 1
    for c in a.cases or ["setup"]:
        w = c.split(":")
        if w[0] == "load":  # load:<count>:<deck>:<kind,kind>
            until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 90, 1)
            time.sleep(6)
            js("dismiss()")
            neutral()
            load_and_play(int(w[1]), int(w[2]), w[3].split(","))
        if w[0] == "set":
            play_set(w[1], int(w[2]), w[3].split(",") if len(w) > 3 else None)
        if w[0] == "long":
            play_set(w[1], 0, w[3].split(",") if len(w) > 3 else None, minutes=float(w[2]))
        if w[0] == "eq":  # eq:<loads>
            until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 90, 1)
            time.sleep(6)
            js("dismiss()")
            eq_after_load(int(w[1]))
        if w[0] == "steps":  # steps:<seed>:<n,n,...>: just these
            play_set(w[1], [int(n) for n in w[2].split(",")])
except Exception:  # noqa: BLE001
    say("FAIL", "the driver stopped", traceback.format_exc()[-900:])
    rc = 1
sys.exit(rc)
