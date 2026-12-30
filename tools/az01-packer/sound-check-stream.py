#!/usr/bin/env python3
"""Sandbox only (tidal-stems-sandbox.sh with TIDAL_DRIVER), never shipped: Track Gain on Load of streamed songs, judged by what the sound card was given.
Two streamed songs that are the same but for 10 dB: TIDAL's "Plain Track" (the stand-in's media host) and Deezer's "Charted Track" (its file, on the deck
as after an earlier play, is the same song 10 dB down). Loaded and played with Track Gain off, then on: how far apart are they?
  bash tools/az01-packer/sound-check.sh runs it; by hand:
  SBX_NO_DRAW=1 SBX_TRACE=/tmp/play.bin TIDAL_SETTINGS='track_gain=0' TIDAL_DRIVER=$PWD/tools/az01-packer/sound-check-stream.py bash tools/az01-packer/tidal-stems-sandbox.sh <work-dir> JC11
  (<work-dir>/deezer.flac must be plain.flac 10 dB down: sound-check.sh makes them.)
Rows go to <out>/matrix.tsv like sound-check-driver.py's."""
import math
import os
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
_head = open(os.path.join(HERE, "tidal-stems-driver.py")).read()  # the probe's commands: browse, swipe, load
exec(compile(_head[:_head.index("def stems(name, seconds=240):")], "tidal-stems-driver.py", "exec"), globals())

B = a.board
TRACE = a.root + "/tmp/play.bin"
RECORD = struct.Struct("<Q4I4I")


def row(feature, value, wanted, result):
    value, wanted, feature = (str(v).replace("\t", " ").replace("\n", " ") for v in (value, wanted, feature))
    with open(a.out + "/matrix.tsv", "a") as f:
        f.write("\t".join((B, feature, value, wanted, result)) + "\n")
    say({"PASS": "PASS", "FAIL": "FAIL"}.get(result, "INFO"), feature, "%s [wanted %s]" % (value, wanted))


def blocks():
    with open(TRACE, "rb") as f:
        return RECORD.unpack(f.read(RECORD.size))[0]


def peaks(first, last, pair=0):
    """The peak of each block of a pair, full scale 1."""
    out = []
    with open(TRACE, "rb") as f:
        for n in range(first, last):
            f.seek((1 + n % 131072) * RECORD.size)
            out.append(RECORD.unpack(f.read(RECORD.size))[1 + pair] / 2147483648.0)
    return out


def engine(path, field, value=None):
    code = "Planck.getProperty(%s).translator.%s" % (quote(path), field)
    if value is not None:
        js("(%s = %s, 1)" % (code, json.dumps(value)))
    return js(code)


def level(deck_n, seconds=10.0):
    """(mean dB of the block peaks, loudest dB) of Main while deck deck_n plays from a tenth into the song."""
    engine("/Engine/Deck%d/Play" % deck_n, "state", False)
    engine("/Engine/Deck%d/Track/SetSongPosition" % deck_n, "value", 0.1)
    time.sleep(1.0)
    engine("/Engine/Deck%d/Play" % deck_n, "state", True)
    time.sleep(1.5)
    first = blocks()
    time.sleep(seconds)
    last = blocks()
    engine("/Engine/Deck%d/Play" % deck_n, "state", False)
    p = [v for v in peaks(first, last) if v > 1e-5]
    if len(p) < 100:
        return None
    return round(20 * sum(math.log10(v) for v in p) / len(p), 2), round(20 * math.log10(max(p)), 2)


def header(n):
    return js("root.scTrackGainStatus[%d] || null" % n)


SONGS = (("deezer", "Mock Chart", "Charted Track"), ("tidal", "Mock Set", "Plain Track"))


def put_on_deck(service, title, name, gain_on):
    open_service(service)
    if not open_list(title, name):
        raise RuntimeError("%s's list does not open" % service)
    v = load(name, lambda v: v["loaded"] and v["song"] == name)
    if not (v and v["loaded"] and v["song"] == name):
        raise RuntimeError("%s is not on the deck: %s" % (name, v))
    status = None
    if gain_on:
        # The previous badge can still be visible just after a load. Record the applied gain for this URI.
        uri = str(v.get("uri") or "")
        if "/Track/" not in uri:
            raise RuntimeError("no service URI for %s: %r" % (name, v))
        expected = "streamed-tidal/" + uri.rsplit("/Track/", 1)[1]

        def ready(s):
            return s and s.get("track") == expected and s.get("state") == "measured" and not s.get("pending") and s.get("appliedDb") is not None

        status = until(lambda: header(1), ready, 60, 0.3)
        if not ready(status):
            raise RuntimeError("no applied gain for %s: %r" % (expected, status))
        time.sleep(2.5)
    back_to_list()
    return status


def setting(value):
    urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8080/v1/enginex/ui?trackGain=" + value, method="POST"), timeout=10).read()
    time.sleep(2.5)


if not until(lambda: http("/agent/state")["up"], bool, 150, 1):
    row("Track Gain on Load: streamed songs", "Engine's screen did not come up", "a running Engine", "NA")
    sys.exit(1)
try:
    clear()
    time.sleep(5)
    for p, value in (("/Engine/Mixer/Channel1/Volume/Level", 1.0), ("/Engine/Mixer/Output/Volume/Level", 1.0), ("/Engine/Mixer/Master/Volume/Level", 1.0)):
        js("(function(){const x=Planck.getProperty(%s);if(x&&x.translator)x.translator.value=%s;return 1})()" % (quote(p), value))
    got, badges = {}, {}
    for gain in ("off", "0"):
        setting(gain)
        for service, title, name in SONGS:
            status = put_on_deck(service, title, name, gain != "off")
            if status:
                badges[service] = status
            got[gain, service] = level(1)
            say("INFO", "streamed %s, Track Gain %s: (mean, loudest) dB of Main; header %s" % (name, gain, status), got[gain, service])
    with open(a.out + "/raw.jsonl", "a") as f:
        f.write(json.dumps({"board": B, "name": "applied gains by service", "data": badges}) + "\n")
        f.write(json.dumps({"board": B, "name": "streamed track gain: (mean, loudest block peak) dB", "data": {"%s %s" % k: v for k, v in got.items()}}) + "\n")
    if any(v is None for v in got.values()):
        row("Track Gain on Load: two streamed songs 10 dB apart", "a song was not heard: %s" % got, "both on Main", "NA")
    else:
        off = got["off", "tidal"][0] - got["off", "deezer"][0]
        on = got["0", "tidal"][0] - got["0", "deezer"][0]
        lift = [got["0", s][0] - got["off", s][0] for s in ("deezer", "tidal")]
        if abs(off - 10) > 1:
            row("Track Gain on Load: two streamed songs 10 dB apart", "with it off they are %.2f dB apart" % off, "10 dB, or the bench cannot tell", "NA")
        else:
            row("Track Gain on Load: two streamed songs 10 dB apart come out equally loud (TIDAL and Deezer, stand-ins)",
                "%.2f dB apart (off: %.2f); gains heard %+.1f and %+.1f dB" % (on, off, lift[0], lift[1]), "within 1 dB of each other", "PASS" if abs(on) <= 1.0 else "FAIL")
except Exception as e:
    import traceback
    traceback.print_exc()
    row("Track Gain on Load: streamed songs", "the run stopped: %r" % e, "a run to its end", "NA")
    try:
        shot("%s-stopped" % B)
    except Exception:
        pass
sys.exit(1 if failures else 0)
