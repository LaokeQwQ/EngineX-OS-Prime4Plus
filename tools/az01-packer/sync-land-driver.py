#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: a synced deck stays on the beat of a master that moves (tools/ui-mod/sync_phase.h).

Two decks of one unit play the same song in Sync. The master is moved in every way that sets Engine's beat clock anew: beat jump forward and back, a
hot cue, into a loop and out of one, a jump in slip mode, SYNC pressed again, MASTER handed over and back. After each the beats of both decks are looked
up in what the sound card was given; more than half a millisecond apart is a FAIL. The official software lands one sound block late (9.4 ms at 450 frames
and 48 kHz, 11.6 ms at 512 and 44.1).

  SFX_DRIVER=$PWD/tools/az01-packer/sync-land-driver.py SFX_NO_DRAW=1 bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JP07 NH08
  fail-before: the same with SFX_TAG=-before SFX_BEFORE='echo sync-phase > /data/enginex/hook-disable.conf', or with SFX_STOCK=1
SYNC_LAND_TIMES (default 2): how often each move is made; the official software is late after every jump, so two are enough. About three minutes for a board.
The official Mixstream Pro has no beat jump: there the hot cue tells."""
import os
import sys
import wave

HERE = os.path.dirname(os.path.abspath(__file__))
head = open(os.path.join(HERE, "stem-fx-driver.py")).read()  # the probe, the sound card's recording, PASS and FAIL
exec(compile(head[:head.index("if not until(lambda: seen[0], bool, 150, 1):")], "stem-fx-driver.py", "exec"), globals())

BPM, SECONDS, NEAR, TIMES = 128, 170, 0.5, int(os.environ.get("SYNC_LAND_TIMES", "2"))
PHONES = {"JP20": 2, "JP21": 2, "JC11": 2, "JC11S": 2}.get(a.board, 1)  # the output pair that carries deck 2: the second layer, or the headphones
ALL_IN_ONE = a.board not in ("JP07", "JP08", "JP13", "JP14")


def song(path):
    """A steady beat for Engine's analysis, with the same short chirp on every beat by which this script finds it again."""
    sr = 44100
    x, t, m = np.zeros(SECONDS * sr, dtype=np.float32), np.arange(int(0.2 * sr)) / sr, chirp(sr)
    kick, noise = np.sin(2 * np.pi * (52 * t + 60 / 28 * (1 - np.exp(-28 * t)))) * np.exp(-14 * t), np.random.default_rng(1)
    for k in range(int((SECONDS - 1) * BPM / 60)):
        i, bar = int(round(k * 60 / BPM * sr)), np.arange(int(0.4 * sr)) / sr
        x[i:i + len(kick)] += 0.6 * kick
        x[i:i + len(m)] += 0.7 * m
        x[i:i + len(bar)] += 0.12 * np.sin(2 * np.pi * noise.choice([110, 131, 147, 165, 196]) * bar) * np.exp(-5 * bar)
    with wave.open(path, "wb") as w:
        w.setnchannels(2), w.setsampwidth(2), w.setframerate(sr)
        w.writeframes(np.repeat((x / np.abs(x).max() * 26000).astype("<i2"), 2).tobytes())


def chirp(sr):
    t = np.arange(int(0.006 * sr)) / sr
    return np.sin(2 * np.pi * (3000 * t + 500000 * t ** 2)) * np.hanning(len(t))


def marks(x, sr):
    """When the marked beats are heard, in ms."""
    m = chirp(sr)
    size = 1 << int(np.ceil(np.log2(len(x) + len(m))))
    f = np.fft.fft(x, size) * np.conj(np.fft.fft(m, size))
    f[size // 2 + 1:] = 0
    f[1:size // 2] *= 2
    e, out, i = np.abs(np.fft.ifft(f))[:len(x) - len(m)], [], 0
    while e.max() > 1e-3 and i < len(e):
        if e[i] > e.max() / 2:
            k = i + int(np.argmax(e[i:i + int(0.02 * sr)]))
            if 0 < k < len(e) - 1:
                b, c, d = e[k - 1:k + 2]
                out.append((k + 0.5 * (b - d) / (b - 2 * c + d)) / sr * 1000)
            i = k + int(0.2 * sr)
        else:
            i += 1
    return np.array(out)


def late(at, sr, seconds=1.4):
    """How many ms the beats of deck 2 come after the nearest ones of deck 1; None: not both are heard."""
    with open(PCM, "rb") as f:
        f.seek(at * 4 * a.channels)
        x = np.frombuffer(f.read(int(seconds * sr) * 4 * a.channels), dtype="<i4").reshape(-1, a.channels) / 2147483648.0
    one, two = marks(x[:, 0], sr), marks(x[:, 2 * PHONES], sr)
    return round(float(np.median([two[np.argmin(np.abs(two - t))] - t for t in one])), 2) if len(one) > 1 and len(two) > 1 else None


def tr(path, value=None, field="state"):
    p = json.dumps(path)
    if value is not None:
        js("(function(){const t=tr(%s);if(t)t.%s=%s;return 1})()" % (p, field, json.dumps(value)))
    return js("(function(){const t=tr(%s);return t?t.%s:null})()" % (p, field))


def tap(path):
    js("(function(){const t=tr(%s);if(!t)return 0;t.state=true;later(80,%s);return 1})()" % (json.dumps(path), json.dumps("tr('%s').state=false" % path)))


D1, D2, T = "/Engine/Deck1/", "/Engine/Deck2/", "Track/"
place = lambda: tr(D1 + T + "TrackPosition", field="unnormalized") / 44100.0
t0, rng = time.time(), random.Random(7)
if not until(lambda: seen[0], bool, 200, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
time.sleep(2)
js("dismiss()")
until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 60, 1)
if a.board == "RMZ2":
    for d in (D1, D2):
        tr(d + "ExternalPlatterMotorOn", False)  # there are no platters here
os.makedirs(a.root + "/media/STICK/music", exist_ok=True)
song(a.root + "/media/STICK/music/sync-land.wav")
for n, d in ((1, D1), (2, D2)):
    ready = lambda: "sync-land" in str(tr(d + T + "FileName", field="string")) and tr(d + T + "SongAnalyzed") and abs((tr(d + "OriginalBPM", field="unnormalized") or 0) - BPM) < 0.1
    for _ in range(5):  # a song that is loaded for the first time can lose its "analysed" mark in Engine; then it is loaded again
        js("load('/media/STICK/music/sync-land.wav', %d)" % n)
        time.sleep(1)
        if until(ready, bool, 45, 0.5):
            break
    else:
        say("FAIL", "the song was not analysed on deck %d" % n)
        sys.exit(1)
if ALL_IN_ONE:  # deck 1 on the main output, deck 2 in the headphones
    for path, field, value in (("Channel1/PFL", "state", False), ("Channel2/PFL", "state", True), ("Channel1/Fader", "value", 1.0), ("Channel2/Fader", "value", 0.0),
                               ("Channel1/Volume/Level", "value", 1.0), ("Channel2/Volume/Level", "value", 0.0), ("Cue/CueMix/Blend", "value", 0.0),
                               ("Cue/Volume/Level", "value", 0.7), ("Output/Volume/Level", "value", 0.7), ("Crossfader", "value", 0.5)):
        tr("/Engine/Mixer/" + path, value, field)
js("(function(){for(const p of ['/Engine/Deck1/Quantize','/Engine/Deck2/Quantize','/Engine/Master/QuantizeEnabled','/Client/Preferences/Profile/Application/QuantizeToGrid']){"
   "const t=tr(p);if(t&&t.state!==undefined)t.state=true}return 1})()")
n0 = frames()
time.sleep(1)
RATE = min((44100, 48000), key=lambda r: abs(r - (frames() - n0)))


def start():
    for d in (D1, D2):
        tr(d + "Play", False)
        tr(d + T + "SetSongPosition", 0.15 + 0.2 * rng.random(), "value")
    time.sleep(0.4)
    tr(D1 + "Play", True)
    tap(D1 + "RequestMaster")
    time.sleep(0.4 + rng.random())
    tr(D2 + "Play", True)
    time.sleep(0.4)


def cue():
    global was, then
    if not tr(D1 + T + "QuickCue1Exists"):
        tap(D1 + T + "QuickCue1")
        time.sleep(1 + rng.random())
        was, then = place(), time.time()
    tap(D1 + T + "QuickCue1")


def looping():
    tap(D1 + T + "AutoLoopEnable")
    time.sleep(2.1)  # once around


def loop():
    tap(D1 + T + "AutoLoopEnable")
    time.sleep(2.2 + rng.random())
    tap(D1 + T + "AutoLoopEnable")


def slip():
    tr(D1 + T + "SlipMode", True)
    time.sleep(0.2)
    tap(D1 + T + "BeatJump/JumpForward")
    time.sleep(0.9)
    tr(D1 + T + "SlipMode", False)


def sync():
    tap(D2 + "UnSync")
    time.sleep(0.1 + 0.4 * rng.random())
    tap(D2 + "Sync")


def master():
    tap(D1 + "Sync")
    time.sleep(0.2)
    tap(D2 + "RequestMaster")
    time.sleep(0.8 + rng.random())
    tap(D1 + "RequestMaster")


MOVES = {"beat jump": lambda: tap(D1 + T + "BeatJump/JumpForward"), "beat jump back": lambda: tap(D1 + T + "BeatJump/JumpBack"), "hot cue": cue, "in a loop": looping,
         "loop left": loop, "jump in slip mode": slip, "SYNC": sync, "MASTER": master}
JUMPS = ("beat jump", "beat jump back", "hot cue")  # these have to take the master somewhere else, or nothing was tested
order, heard, still = [m for m in MOVES for _ in range(TIMES)], {m: [] for m in MOVES}, {m: 0 for m in MOVES}
rng.shuffle(order)
start()
for move in order:
    if not (tr(D1 + "PlayState") and tr(D2 + "PlayState") and tr(D1 + "DeckIsMaster")) or not SECONDS * 0.1 < place() < SECONDS * 0.7:
        start()
    sync()
    time.sleep(1.5 + 0.4 * rng.random())
    was, then = place(), time.time()
    MOVES[move]()
    if move in JUMPS:
        if until(lambda: abs(place() - was - (time.time() - then)), lambda d: d > 0.3, 9 if move == "hot cue" else 1, 0.1) < 0.3:  # with Quantize a hot cue waits, some beats on a Mixstream
            still[move] += 1
            continue
    time.sleep(1.4)  # Engine glides to the new place
    at = frames()
    time.sleep(1.6)
    heard[move].append(late(at, RATE))
    if move == "in a loop":
        tap(D1 + T + "AutoLoopEnable")
        time.sleep(0.3)
for move, ms in heard.items():
    if ms:
        check(all(v is not None and abs(v) <= NEAR for v in ms), "%s: the synced deck is on the master's beat" % move, "ms late: %s" % ms)
    else:
        say("INFO", "%s: not on this model, the master did not move %d times" % (move, still[move]))
check(any(heard[m] for m in JUMPS), "the master did jump")
print("DRIVER DONE %d s, %d failure(s)" % (time.time() - t0, failures))
sys.exit(1 if failures else 0)
