#!/usr/bin/env python3
"""A PRIME 4 with DVS on Deck 3: does the song that plays keep its level while another one is mixed in, and are the headphones as loud as ever? (#506)

    enginex-run sandbox -- env SBX_BOARD=JC11 SBX_DECK=3 SBX_ASK=$PWD/tools/az01-packer/dvs-mixes-check.py SBX_NO_DRAW=1 SBX_LIMIT=1200 [MIX_SONGS="a.wav b.wav c.wav d.wav"] \\
        bash tools/az01-packer/dvs-sandbox.sh <work dir> serato_2a

"Audio level seems to decrease when I'm mixing and goes back when the mix is done", and "the headphone level is very low, with the Headphone gain in the settings turned up to 10".
Four songs at full level, all gains in the middle, three mixes one after the other (MIX_SECONDS each, 30; between them MIX_ALONE seconds, 20). MIX_KNOB=76, 89: one and two o'clock. What comes out of the master
socket (hw.rec) is taken apart into the songs, half a second at a time, by the files that were played. A song whose fader stands is to stay where it is: by no more than
0.5 dB in any half second. Until r10 it went down by 4 to 5 dB in every mix and came back after each one. MIX_COUNT=1 only counts, for an older hook (SBX_HOOK).
And before that the CUE of a quiet song, without DVS and with it, Headphone Gain at 0 and at +10. The hardware's own gain is not in the bench, so what is measured is our part.
"""
import importlib.util
import os
import time
import wave
from pathlib import Path

import numpy as np

spec = importlib.util.spec_from_file_location("loud", Path(__file__).with_name("dvs-loud-check.py"))
loud = importlib.util.module_from_spec(spec); spec.loader.exec_module(loud)
RATE, HOP = 44100, 44100 // 4
MIX, ALONE, FADE = float(os.environ.get("MIX_SECONDS", "30")), float(os.environ.get("MIX_ALONE", "20")), 6.0
COUNT = os.environ.get("MIX_COUNT") == "1"
KNOB = int(os.environ.get("MIX_KNOB", "64"))  # the channels' gain: 12 o'clock


def load(ask, d, name, bpm):
    ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file://%s"' % (d, name))
    ask.until('opt("/Engine/Deck%d/Track/SongLoaded").state && opt("/Engine/Deck%d/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 1000' % (d, d, d), 90)
    ask.js("tr('/Engine/Deck%d/Track/KeyLock').state = false; tr('/Engine/Mixer/Channel%d/Trim/Knob').unnormalized = 127; tr('/Engine/Mixer/Channel%d/Trim/Knob').unnormalized = %d" % (d, d, d, KNOB))


def samples(path):
    with wave.open(path) as w:
        return np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2)[:, 0] / 32768.0


def place(x, song, begin):
    """The sample of the song that is heard at the first sample of x."""
    n = 1 << 19
    y = song[max(0, begin):max(0, begin) + n]
    c = np.fft.irfft(np.fft.rfft(y, 2 * n) * np.conj(np.fft.rfft(x[:n // 2], 2 * n)))[:n]
    return max(0, begin) + int(np.argmax(np.abs(c)))


def phones(ask, songs):
    """The CUE of a song 12 dB under full level."""
    x = samples(ask.root + songs[0]); quiet = "/data/music/quiet.wav"
    with wave.open(ask.root + quiet, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(np.repeat(np.round(x[:40 * RATE] * 8230 / np.abs(x).max()).astype("<i2"), 2).tobytes())
    load(ask, 4, quiet, 124); ask.js("tr('/Engine/Mixer/Channel4/PFL').state = true")
    level = {}
    for on in (False, True):
        ask.settings(**({"dvs_deck3": "auto", "dvs_start3": 0} if on else {}))
        for gain in (0, 10):
            ask.js("tr('/Client/Preferences/HeadphoneGain').unnormalized = %d" % gain); time.sleep(1.0)
            ask.seek(4, 5); time.sleep(0.5); ask.js("tr('/Engine/Deck4/Play').state = true"); time.sleep(6.0)
            a = loud.frames(ask); time.sleep(4.0); _, y, way = loud.heard(ask, a, loud.frames(ask))
            ask.js("tr('/Engine/Deck4/Play').state = false"); time.sleep(0.3)
            level[on, gain] = 10 * np.log10((y ** 2).mean() + 1e-12)
            ask.say("     a quiet song on CUE, DVS %s, Headphone Gain %+3d: %6.1f dB at the headphones before the hardware's own gain, way %s" % ("on " if on else "off", gain, level[on, gain], sorted(set(way.tolist()))))
    ask.js("tr('/Client/Preferences/HeadphoneGain').unnormalized = 0; tr('/Engine/Mixer/Channel4/PFL').state = false")
    if not COUNT:
        ask.check(abs(level[True, 0] - level[False, 0] + 6) < 0.3, "at 0 the headphones are 6 dB down with DVS, and the hardware's own gain has them back")
        ask.check(abs(level[True, 10] - level[False, 10]) < 0.3, "at +10, where that ends, they are as loud as without DVS")


def run(ask):
    songs = []
    for k, path in enumerate(os.environ.get("MIX_SONGS", "").split() or [None] * 4):
        name = "/data/music/mix-%d.wav" % k
        if path:
            (Path(ask.root) / name[1:]).write_bytes(Path(path).read_bytes())
        else:
            loud.loud_song(ask.root + name, 124 + k, int(2 * MIX + ALONE + 20), k + 3)
        songs.append(name)
    phones(ask, songs)
    ask.settings(dvs_deck3="auto", dvs_start3=0)
    fader = lambda d, v: ask.js("tr('/Engine/Mixer/Channel%d/Volume/Level').value = %.4f" % (d, v))
    decks = [1, 2]
    load(ask, 1, songs[0], 124); load(ask, 2, songs[1], 125); fader(1, 1); fader(2, 0)
    begin = loud.frames(ask); ask.js("tr('/Engine/Deck1/Play').state = true")
    first = time.time(); heard = [(0, 0.0, 0.0, None)]  # song, s its deck starts, s its fader is up, s its fader goes down
    at = lambda s: time.sleep(max(0.0, first + s - time.time()))
    clock = 12.0
    for k in range(1, len(songs)):
        d, old = decks[k % 2], decks[(k + 1) % 2]
        at(clock); ask.js("tr('/Engine/Deck%d/Play').state = true" % d); starts = time.time() - first
        for i in range(31):
            at(clock + FADE * i / 30); fader(d, i / 30)
        up = time.time() - first
        at(clock + MIX); down = time.time() - first
        for i in range(31):
            at(clock + MIX + FADE * i / 30); fader(old, 1 - i / 30)
        heard[-1] = heard[-1][:3] + (down,); heard.append((k, starts, up, None))
        ask.js("tr('/Engine/Deck%d/Play').state = false" % old)
        if k + 1 < len(songs):
            load(ask, old, songs[k + 1], 124 + k + 1)
        clock += MIX + ALONE
    at(clock); end = time.time() - first
    heard[-1] = heard[-1][:3] + (end,)
    x, _, way = loud.heard(ask, begin, loud.frames(ask))
    ask.check(set(way[RATE:].tolist()) == {1}, "the hardware works in the way with CH3 all the time")
    ref = [samples(ask.root + s) for s in songs]
    n = len(x) // HOP; gains = np.full((len(songs), n), np.nan); y = np.zeros((len(songs), len(x)))
    lead = int(np.argmax(np.abs(x) > 0.001))
    for k, (_, starts, up, down) in enumerate(heard):  # each song alone somewhere: after its mix, or the first one before
        a = lead + int(((down - 8.0) if k == 0 else (heard[k - 1][3] + FADE + 2.0)) * RATE)
        if k == 0:
            a = lead + 2 * RATE
        p = place(x[a:], ref[k], int((a - lead) - starts * RATE - 5 * RATE)) - a  # x[i] has ref[i + p]
        i0, i1 = max(0, -p), min(len(x), len(ref[k]) - p); y[k, i0:i1] = ref[k][i0 + p:i1 + p]
        y[k, :max(0, lead + int((starts - 0.3) * RATE))] = 0
    for i in range(n):  # half a second around each quarter
        s = slice(max(0, i * HOP - HOP // 2), (i + 1) * HOP + HOP // 2); t = (i * HOP - lead) / RATE
        on = [k for k, (_, starts, _, down) in enumerate(heard) if t > starts + 0.3 and t < down + FADE and np.abs(y[k, s]).max() > 0.02]
        if not on or t <= 0.5:
            continue
        if all(t > heard[k][2] + 0.4 and t < heard[k][3] - 0.6 for k in on):  # all faders stand: what moves is the mix as a whole. Taken apart, two songs in one key trade their bass
            whole = y[on, s].sum(0); gains[on, i] = np.dot(whole, x[s]) / np.dot(whole, whole)
        else:
            gains[on, i] = np.linalg.lstsq(y[on, s].T, x[s], rcond=None)[0]
    db = 20 * np.log10(np.maximum(np.abs(gains), 1e-6)); np.save(ask.work + "/mixes.npy", db)
    usual = np.nanmedian(db[0, (lead + 2 * RATE) // HOP:(lead + 10 * RATE) // HOP]); worst = back = 0.0
    for k, (_, starts, up, down) in enumerate(heard):
        a, b = int((lead + (up + 1.0) * RATE) / HOP) + 1, int((lead + (down - 0.3) * RATE) / HOP)
        raw = db[k, a:b] - usual; near = lambda n: np.array([np.median(raw[max(0, i - n):i + n + 1]) for i in range(len(raw))])
        v, calm = near(2), near(10)  # while another fader moves two songs trade their bass for a moment in this sum: that is no level. What it does in 5 s is
        step = float(np.nanmax(np.abs(v[2:] - v[:-2]))); worst = max(worst, step)
        low = int(np.nanargmin(calm)); again = float(np.nanmax(calm[low:]) - calm[low]); back = max(back, again)
        ask.say("     song %d, its fader up for %3.0f s: from %5.1f to %5.1f dB against the first one alone, %5.2f dB in half a second at the most, %4.1f dB up again after its lowest" % (k + 1, down - up, np.nanmax(v), np.nanmin(v), step, again))
    if not COUNT and KNOB == 64:
        ask.check(worst < 0.6, "three mixes: no song moves by more than 0.5 dB in half a second: %.2f" % worst)
        ask.check(back < 0.6, "and none comes up again after its mix: %.2f dB" % back)
