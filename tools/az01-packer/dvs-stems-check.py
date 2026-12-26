#!/usr/bin/env python3
"""Two turntables at once on two decks with Stems, and every way out that no socket has: the live stream, Engine's recorder, talkover (#333).

    SBX_BOARD=JP21 SBX_STEMS=1 SBX_NO_DRAW=1 SBX_LIMIT=900 SBX_ASK=tools/az01-packer/dvs-stems-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a
    and once more with SBX_DRIVE=1 instead of SBX_STEMS=1: Engine's recorder

Both decks have a song whose Stems are four known tones (stem-fx-parts.go); the drums are off on both, so that Engine plays the Stems and not the song. A record on
AUX plays Deck 1 at +5 %, one on MIC 1 / MIC 2 plays Deck 2 at -6 %, Key Lock is off: so every part of either deck has a pitch of its own in what the live stream
gives. A part that is switched off on one deck goes there and nowhere else. Then the faders are down and both microphones and AUX as loud as they go: with DVS off
the stream and the recorder hear the two records, or this test would prove nothing; with DVS on not one sample. And a record on the microphones must not make the
music quieter, as somebody who speaks does with talkover on. The eight channels of the sound card are dvs-two-check.py's.
"""
import glob
import importlib.util
import json
import math
import os
import sqlite3
import time
import wave

import numpy as np

from dvs_ask import SECOND, steady

here = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("two", here + "/dvs-two-check.py")
two = importlib.util.module_from_spec(spec); spec.loader.exec_module(two)
SPEED, HZ, PADS = {1: 1.05, 2: 0.94}, {"melody": 523 * 44.1 / 48, "bass": 100 * 44.1 / 48}, ("vocal", "melody", "bass", "drums")  # stem-fx-parts.go makes them for a song of 48 kHz
REC = "Planck.recordingViewController"


def streamed(ask, seconds):
    """What a listener of the live stream is given (live_tap.h), 16 bit, stereo; and its rate."""
    fifo = ask.root + "/tmp/enginex-broadcast.pcm"
    if not os.path.exists(fifo):
        os.mkfifo(fifo, 0o600)
    fd, got, begin = os.open(fifo, os.O_RDONLY | os.O_NONBLOCK), b"", None
    end = time.time() + 20
    while time.time() < end and (begin is None or ask.heard() < begin + seconds):
        try:
            b = os.read(fd, 1 << 18)
        except BlockingIOError:
            b = b""
        if b and begin is None:
            begin = ask.heard() + 0.3; b = b""  # what the pipe held is from before
        got += b
        time.sleep(0.01)
    os.close(fd)
    return np.frombuffer(got[:len(got) // 4 * 4], "<i2").reshape(-1, 2) / 32768.0, 48000


def tone(x, hz, rate):
    """How loud one steady tone is over the whole of x, dB. Nothing beside it counts: two decks with the same song can be told apart."""
    w = np.hanning(len(x))
    return round(20 * math.log10(max(abs(np.dot(x * w, np.exp(-2j * np.pi * hz * np.arange(len(x)) / rate))) * 2 / w.sum(), 1e-7)), 1)


def parts(ask, speeds=None, seconds=3.0):
    """Melody and bass of both decks in the stream, dB."""
    x, rate = streamed(ask, seconds)
    if len(x) < seconds * rate / 2:
        raise RuntimeError("the live stream gave %d samples" % len(x))
    return {"%s %d" % (p, d): tone(x[:, 0], HZ[p] * v, rate) for d, v in (speeds or SPEED).items() for p in HZ}


def pad(ask, d, part):
    ask.js('tr("/Engine/Deck%d/Pads/View").string = "STEMS"' % d); time.sleep(0.2)
    ask.js('press("/Engine/Deck%d/Pads/Pad%d/Action")' % (d, PADS.index(part) + 1)); time.sleep(1.0)


def turn(ask, seconds):
    ask.record(two.AUX, [(20.0, steady(SPEED[1], seconds))]); ask.record(two.MIC, [(20.0, steady(SPEED[2], seconds))], SECOND)
    ask.start()


def songs(ask):
    """One song, its Stems, and both decks have it."""
    ask.song(1, 126, 200)
    library = ask.root + "/data/AppDataUser/AIR Music Technology/Engine/Engine Library"
    with sqlite3.connect("file:%s/Database2/m.db?mode=ro" % library.replace(" ", "%20"), uri=True) as db:
        track = db.execute("select id from Track where filename = 'song-1-126.wav'").fetchone()[0]
    ask.js('Planck.librarianController.stemsQueueManager.startRenderTracks("%d")' % track)
    ask.check(bool(wait(lambda: glob.glob(library + "/Stems/*.stems"), bool, 300)), "Engine has made the Stems")
    for d in (1, 2):
        for _ in range(5):
            ask.js('press("/Engine/Deck%d/Track/Unload")' % d); time.sleep(1.0)  # a song that is on the deck already is not looked at again
            ask.js('const u = tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d"); u.url = ""; u.url = "file:///data/music/song-1-126.wav"' % d)
            if wait(lambda: ask.js('!!opt("/Engine/Deck%d/Track/Stemmed").state && /song-1-126/.test(opt("/Engine/Deck%d/Track/FileName").string)' % (d, d)), bool, 12):
                break
        name = ask.js('String(opt("/Engine/Deck%d/Track/FileName").string)' % d)
        if not ask.check("song-1-126" in name and ask.js('!!opt("/Engine/Deck%d/Track/Stemmed").state' % d), "Deck %d has the song with its Stems: %s" % (d, name)):
            raise RuntimeError("no Stems")
        ask.js('tr("/Engine/Deck%d/Track/KeyLock").state = false' % d)
        pad(ask, d, "drums")


def with_stems(ask):
    ask.settings(dvs_deck1="serato", dvs_deck2="traktor", dvs_start1=0, dvs_start2=0)
    turn(ask, 120); ask.at(5.0)
    near = lambda v: all(abs(x - SPEED[d]) < 0.012 for d, x in zip((1, 2), v))
    v = two.rates(ask, 3.0); ask.check(near(v), "both decks go with their own records, songs with Stems: %.3f and %.3f" % tuple(v))
    was = parts(ask)
    ask.check(all(v > -50 for v in was.values()), "melody and bass of both decks are in the stream, dB: %s" % was)
    for d, part in ((1, "melody"), (2, "bass")):
        pad(ask, d, part); now = parts(ask); gone = "%s %d" % (part, d)
        ask.check(now[gone] < was[gone] - 25 and all(abs(now[k] - was[k]) < 1.5 for k in was if k != gone), "%s off on Deck %d: it goes there and nothing else changes, dB: %s" % (part, d, now))
        v = two.rates(ask, 2.0); ask.check(near(v), "and both decks go on with their records: %.3f and %.3f" % tuple(v))
        pad(ask, d, part)
    now = parts(ask); ask.check(all(abs(now[k] - was[k]) < 1.5 for k in was), "both on again, dB: %s" % now)
    ask.stop()


def rec(ask, event=None):
    names = '["DriveSelect", "Ready", "Recording", "Paused", "Stopped", "ClearPrompt", "FilenamePrompt", "Result", "Normalising"]'
    if event:
        ask.js("%s.processEvent(RecordingViewStateController[%s])" % (REC, json.dumps(event))); time.sleep(0.4)
    return ask.js("%s.find(n => %s.state === RecordingViewStateController[n]) || 'state ' + %s.state" % (names, REC, REC))


def wait(get, ok, seconds):
    end = time.time() + seconds
    while True:
        v = get()
        if ok(v) or time.time() > end:
            return v
        time.sleep(0.2)


def recorded(ask, seconds):
    """What Engine's own recorder writes to the drive in that time, and its rate."""
    sessions = ask.root + "/media/STICK/Sessions"
    was = set(glob.glob(sessions + "/*"))
    ask.js("tr('/GUI/RecordingView').state = true")
    if wait(lambda: rec(ask), lambda v: v in ("DriveSelect", "Ready"), 15) == "DriveSelect":
        ask.js("tr('/Client/Librarian/DevicesController/RecordingDevices').string = '/media/STICK'")
    if wait(lambda: rec(ask), lambda v: v == "Ready", 15) != "Ready":
        raise RuntimeError("the recorder is not ready: %s" % rec(ask))
    rec(ask, "Start"); ask.at(ask.heard() + seconds); rec(ask, "Stop")
    if wait(lambda: rec(ask), lambda v: v in ("Stopped", "FilenamePrompt"), 10) == "Stopped":
        rec(ask, "Save")
    if wait(lambda: rec(ask), lambda v: v == "FilenamePrompt", 10) == "FilenamePrompt":
        rec(ask, "OK")
    wait(lambda: rec(ask), lambda v: v == "Result", 30); rec(ask, "OK")
    ask.js("tr('/GUI/RecordingView').state = false")
    new = sorted(f for f in set(glob.glob(sessions + "/*")) - was if f.endswith(".wav"))
    if not new:
        raise RuntimeError("the recorder wrote no file")
    with wave.open(new[-1]) as w:
        wide, raw = w.getsampwidth(), w.readframes(w.getnframes())
        b = np.frombuffer(raw[:len(raw) // wide * wide], "u1").reshape(-1, wide)
        v = sum(b[:, -1 - k].astype(np.int32) << (16 - 8 * k) for k in range(min(3, wide)))
        return (np.where(v >= 1 << 23, v - (1 << 24), v) / float(1 << 23)).reshape(-1, w.getnchannels()), w.getframerate()


def ways_out(ask, name, listen):
    two.microphones(ask, True); two.faders(ask, 0)
    for on in (False, True):
        if on:
            ask.settings(dvs_deck1="serato", dvs_deck2="traktor", dvs_start1=0, dvs_start2=0)
        else:
            ask.settings()
        turn(ask, 90); ask.at(3.0)
        x, rate = listen(ask, 6.0); top = float(np.abs(x).max()) if len(x) else 1.0
        carriers = [tone(x[:, 0], 1000 * SPEED[1], rate), tone(x[:, 0], 2000 * SPEED[2], rate)] if len(x) else [0.0, 0.0]
        # The recorder raises a finished take to -1 dB, also one in which only the last bit goes to and fro: two values, as loud as they go, and none of the two tones
        nothing = top < 1e-6 or len(np.unique(x)) <= 2 and max(carriers) < -40
        ask.check(len(x) > 2 * rate and (nothing if on else top > 0.01 and max(carriers) > -20), "%s with DVS %s: greatest sample %.7f in %.1f s, %d different ones, the records' tones %s dB" % (
            name, "on hears nothing of the two records" if on else "off hears them", top, len(x) / rate, len(np.unique(x)), carriers))
        if on:
            s = json.load(open(ask.status_file))["decks"][:2]
            ask.check(all(x["locked"] and x["heard"] for x in s), "and both were read all the while: %s" % [x["profile"] for x in s])
        ask.stop()
    two.microphones(ask, False); two.faders(ask, 1)


def talkover(ask):
    """Somebody speaks and the music gets quieter: a record on the microphone inputs must not do that."""
    def both(speeds):
        got = []
        for on in (False, True):
            ask.js("Planck.getProperty('/Client/Preferences/MicTalkover').translator.state = %s" % ("true" if on else "false")); time.sleep(2.5)
            got.append(parts(ask, speeds))
        ask.js("Planck.getProperty('/Client/Preferences/MicTalkover').translator.state = false")
        return got
    two.microphones(ask, True)
    ask.settings(); ask.js('tr("/Engine/Deck1/Speed").value = 0.5; tr("/Engine/Deck1/Play").state = true')
    turn(ask, 60); ask.at(2.0); v = both({1: 1.0})
    ask.check(v[1]["melody 1"] < v[0]["melody 1"] - 3, "talkover with DVS off: the record on the microphone inputs makes the song quieter, dB: %s" % v)
    ask.stop(); ask.js('tr("/Engine/Deck1/Play").state = false')
    ask.settings(dvs_deck1="serato", dvs_deck2="traktor", dvs_start1=0, dvs_start2=0)
    turn(ask, 60); ask.at(5.0); v = both(None)
    ask.check(all(abs(v[0][k] - v[1][k]) < 1.0 for k in v[0]), "talkover with DVS on: both songs are as loud as without it, dB: %s" % v)
    ask.stop(); two.microphones(ask, False)


def run(ask):
    if os.environ.get("SBX_DRIVE") == "1":
        ask.song(1, 120); ask.song(2, 126)
        return ways_out(ask, "Engine's recorder", recorded)
    songs(ask)
    with_stems(ask)
    ways_out(ask, "the live stream", streamed)
    talkover(ask)
