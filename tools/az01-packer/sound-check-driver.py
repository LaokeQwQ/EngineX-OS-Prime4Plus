#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: every advertised sound feature, judged by what the unit's sound card was given.

  SFX_DRIVER=$PWD/tools/az01-packer/sound-check-driver.py SFX_CASES='eq headphone' bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JC11
  tools/az01-packer/sound-check.sh <dir> [board ...]     all cases on all boards, one table

One case per feature. A case first shows that the deck really plays (the dry level, a position that moves) and that the feature is off before and
after; then it says PASS or FAIL from the recording alone, never from a switch or a stored setting. Rows go to <out>/matrix.tsv: board, feature,
value measured, wanted, result (PASS, FAIL, INFO: heard but nothing to judge it by, NA: this case could not run here).

cases: eq       Output EQ: tones at 30 Hz, 866 Hz and 16 kHz through each band and back; headphones; off is bit for bit
       headphone Headphone Gain -10..+10 dB: only the headphone pair, by that much, limited at the top
       clipper  Master Soft Clipper: a mix far over full scale stays under it, a normal one is not touched
       gain     Auto-Gain and Track Gain on Load: two songs 10 dB apart
       colorfx  the Color FX styles on the filter knob, both sides, middle, no click; one style per Sweep FX button
       px       the PX effects of the Beat FX list and PX delay in milliseconds
       tails    Reverb Off Tail, Fader Echo, a Reverb held at the top for a minute
       keylock  1 kHz and 10 kHz with Key Lock at six tempos, Clean and Stock
       players  Output Resampler, Line levels, PHONO curve, sampler output on both layers
       mic      Mic FX on each microphone
       sampler  a sample on a pad: output, volume, one-shot and loop
       silentcue  the Censor button set to Silent Cue: no sound on Main and in the headphones until a hot cue, offered only where the unit has the button

Additional cases, only when named:
       peaks    compare the source and Main over the same seconds (SFX_CARD_LAST=1 SFX_CARD_NAMES=1, SC_PEAKS_AUTO_GAIN=1 to enable Auto-Gain)
       localstreams    local copies of the 24-second stand-in streams (SFX_SONGS with plain.flac and deezer.flac)
       pad      JC11 sampler Trigger and Hold via controller notes, also with SFX_STOCK=1
       eqboot   JP24/RMZ2 with output_eq=1 and low/high +12/-12 in SFX_SETTINGS and
                SFX_BEFORE='cat /data/enginex/ui/settings.conf'
       layers   both player layers with the same test signal (same sound card settings as players)
       autotune isolated 452 Hz note on both sides of the knob, SFX_CARD_CLOCK=44100 on JP24 and RMZ2
       moves    record the edges of a 420 Hz tone on the official filter, Slip Roll and five effects with tails
"""
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
_head = open(os.path.join(HERE, "stem-fx-driver.py")).read()  # the probe, the sound card's recording, PASS and FAIL
SC_CASES = ("silentcue", "probe", "layers", "eqboot", "pad", "localstreams", "peaks", "autogain", "speakers", "agknob", "headroom", "eq", "headphone", "clipper", "gain", "tglive", "colorfx", "autotune", "moves", "px", "tails", "keylock", "players", "mic", "sampler")
_mine = [x for x in sys.argv[1:] if x in SC_CASES]
sys.argv[1:] = [x for x in sys.argv[1:] if x not in SC_CASES]
exec(compile(_head[:_head.index("if not until(lambda: seen[0], bool, 150, 1):")], "stem-fx-driver.py", "exec"), globals())

import struct  # noqa: E402
import subprocess  # noqa: E402
import threading  # noqa: E402
import wave  # noqa: E402

B = a.board
PLAYERS = ("JP07", "JP08", "JP13", "JP14")
MOTORS = ("JP08", "JP14", "RMZ2")
AZ04 = ("JP24", "RMZ2")
MIXER = B not in PLAYERS
# The headphones' output pair, counted from 0 (measured in each model's real Engine; engine_ui_hook.c has the same list for those Engine mixes itself).
PHONES = {"JP11": 1, "JP11S": 1, "JC16": 1, "NH08": 1, "NH08S": 1, "NH10": 1, "JP20": 2, "JP21": 2, "JP24": 1, "RMZ2": 1, "JC11": 2, "JC11S": 2}
OWN_HEADPHONE_GAIN = ("JP11", "JP11S", "JC16", "NH08", "NH08S", "NH10", "JP20", "JP21", "JP24", "RMZ2")
OWN_OUTPUT_EQ = ("JC11", "JC16", "JP11", "NH08", "JP21", "JP20", "JC11S", "JP11S", "NH08S", "NH10")
PX_BOARDS = ("JC11", "JC16", "JP11", "JP21", "JP20", "JC11S", "JP11S")
REVERB_BOARDS = ("JC11", "JC11S", "JC16", "JP11", "JP11S", "JP20", "JP21")
FADER_ECHO_BOARDS = ("JC11", "JC16", "JP11", "NH08", "JP21", "JP20", "JC11S", "JP11S", "NH08S", "NH10")
MIC_BOARDS = ("JP21", "JP20", "NH08", "NH08S", "NH10")
STOCK = os.environ.get("SFX_STOCK") == "1"
# SC_SHORT=1: what is wired model by model is still heard on every model; the long sweeps (all 17 Color FX, all six PX, a minute of held Reverb, six tempos)
# are for one model of each Engine build. A row of a short run says what was left out.
SHORT = os.environ.get("SC_SHORT") == "1"
SR = 48000 if B in PLAYERS else 44100  # what Engine works at
MUSIC = a.root + "/media/STICK/music"
FULL = 2147483647 / 2147483648.0

# ---- the table ----

TABLE = a.out + "/matrix.tsv"


def row(feature, value, wanted, result):
    value, wanted, feature = (str(v).replace("\t", " ").replace("\n", " ") for v in (value, wanted, feature))
    with open(TABLE, "a") as f:
        f.write("\t".join((B, feature, value, wanted, result)) + "\n")
    say({"PASS": "PASS", "FAIL": "FAIL"}.get(result, "INFO"), feature, "%s [wanted %s]" % (value, wanted))
    return result == "PASS"


def judge(feature, ok, value, wanted):
    return row(feature, value, wanted, "PASS" if ok else "FAIL")


def raw(name, data):
    """Every number a verdict came from, for whoever wants to look: <out>/raw.jsonl."""
    with open(a.out + "/raw.jsonl", "a") as f:
        f.write(json.dumps({"board": B, "name": name, "data": data}, default=float) + "\n")


def dbv(x):
    return 20 * float(np.log10(max(float(x), 1e-12)))


# ---- songs ----

def write_wav(name, x, sr=44100):
    x = np.asarray(x, dtype=np.float64)
    if x.ndim == 1:
        x = np.repeat(x[:, None], 2, 1)
    q = np.clip(np.round(x * 8388607.0), -8388608, 8388607).astype("<i4")
    b = np.frombuffer(q.tobytes(), np.uint8).reshape(-1, 4)[:, :3].tobytes()
    with wave.open("%s/%s.wav" % (MUSIC, name), "wb") as w:
        w.setnchannels(2), w.setsampwidth(3), w.setframerate(sr), w.writeframes(b)


def fade(x, sr, ms=20):
    n = int(sr * ms / 1000)
    x[:n] *= np.linspace(0, 1, n)
    x[-n:] *= np.linspace(1, 0, n)
    return x


def tones(parts, seconds, sr=44100):
    t = np.arange(int(seconds * sr)) / sr
    return fade(sum(amp * np.sin(2 * np.pi * hz * t + 0.7 * k) for k, (hz, amp) in enumerate(parts)), sr)


def music(seconds, seed, sr=44100):
    """Drums, hats and chords, no two bars the same, so that a place in it is found again to the sample. Peak 1."""
    rng = np.random.default_rng(seed)
    n = int(seconds * sr)
    x, step = np.zeros(n + sr), int(sr * 60 / 128 / 4)
    low = np.arange(int(0.2 * sr)) / sr
    for k in range(n // step):
        i = k * step
        noise = rng.standard_normal(step)
        x[i:i + step] += 0.05 * np.diff(noise, prepend=0)
        if k % 4 == 0:
            x[i:i + len(low)] += 0.6 * np.sin(2 * np.pi * (52 * low + 60 / 28 * (1 - np.exp(-28 * low)))) * np.exp(-12 * low)
        if k % 16 == 0:
            t = np.arange(16 * step) / sr
            for hz in 110 * 2 ** (rng.choice(30, 4, replace=False) / 12):
                x[i:i + len(t)] += sum(0.05 / h * np.sin(2 * np.pi * h * hz * t + rng.uniform(0, 6)) for h in range(1, 8))[:len(x[i:i + len(t)])]
    x = x[:n]
    return fade(x / np.abs(x).max(), sr)


# name: (length in seconds, its own for every song, so that a deck says which one it has; the sound)
SONGS = {
    "sc-tones": (150, lambda s: tones(((20, 0.08), (866, 0.08), (20000, 0.08)), s)),
    "sc-mid": (151, lambda s: tones(((997, 0.1),), s)),
    "sc-low": (121, lambda s: tones(((420, 0.25),), s)),
    "sc-music": (152, lambda s: 0.25 * music(s, 1)),
    "sc-hot": (91, lambda s: np.clip(3.0 * music(s, 2), -1, 1)),
    "sc-loud": (92, lambda s: 0.6 * music(s, 3)),
    "sc-quiet": (93, lambda s: 0.6 * 10 ** (-10 / 20) * music(s, 3)),
    "sc-0db": (124, lambda s: tones(((1000, 1.0),), s)),
    "sc-1k": (94, lambda s: tones(((1000, 0.25),), s)),
    "sc-10k": (95, lambda s: tones(((10000, 0.25),), s)),
    # Auto Tune needs one voiced, isolated note. The old Color FX loop also contains chords, hats and noise,
    # which makes a pitch tracker correctly decline to hold a note and cannot answer whether the processor ran.
    "sc-452": (123, lambda s: tones(((452, 0.40),), s)),
}


def make_song(name):
    os.makedirs(MUSIC, exist_ok=True)
    if not os.path.exists("%s/%s.wav" % (MUSIC, name)):
        length, make, *sr = SONGS[name]
        write_wav(name, make(length), sr[0] if sr else 44100)


# ---- Engine's controls ----

def tr(path, value=None, field="value"):
    q = json.dumps(path)
    if value is not None:
        js("(function(){const t=tr(%s);if(t)t.%s=%s;return 1})()" % (q, field, json.dumps(value)))
    return js("(function(){const t=tr(%s);return t?t.%s:null})()" % (q, field))


def engine_log():
    return open(a.out + "/engine.log", errors="replace").read()


def has(path):
    return js("!!tr(%s)" % json.dumps(path))


def mixer(path, value=None, field="value"):
    return tr("/Engine/Mixer/" + path, value, field)


def deck_path(d, tail):
    return "/Engine/Deck%d/%s" % (d, tail)


def loaded_name(d):
    return tr(deck_path(d, "Track/FileName"), field="string") or ""


def position(d=1):
    return tr(deck_path(d, "Track/PlayPosition")) or 0.0


def play_deck(d, on=True):
    for _ in range(3):
        tr(deck_path(d, "Play"), on, "state")
        if until(lambda: tr(deck_path(d, "PlayState"), field="state"), lambda v: bool(v) == on, 3, 0.1) == on:
            return True
    return False


def seconds_long(d=1):
    length, sr = js("[tr('/Engine/Deck%d/Track/TrackLength').unnormalized, tr('/Engine/Deck%d/Track/SampleRate').unnormalized || tr('/Engine/Deck%d/Track/SampleRate').value]" % (d, d, d))
    return float(length or 0) / float(sr if (sr or 0) > 8000 else 44100)


def go_to(second, d=1):
    total = seconds_long(d)
    if total > 0:
        tr(deck_path(d, "Track/SetSongPosition"), second / total)
    time.sleep(0.25)


def on_deck(d):
    """Which of our songs deck d has, by its length (a file loaded by its path has no name on the deck)."""
    if not tr(deck_path(d, "Track/SongLoaded"), field="state") or tr(deck_path(d, "Track/SongLoading"), field="state"):
        return None
    now = seconds_long(d)
    for name, entry in SONGS.items():  # (some entries carry a sample rate behind their two)
        if abs(now - entry[0]) < 0.3:
            return name
    return None


def load_song(name, d=1, wait=45):
    """The song on the deck, loaded and analysed, Key Lock off and the tempo fader in the middle."""
    make_song(name)
    if on_deck(d) != name:
        play_deck(d, False)
        js("(load(%s, %d), 1)" % (json.dumps("/media/STICK/music/%s.wav" % name), d))
        v = until(lambda: (on_deck(d), tr(deck_path(d, "Track/SongAnalyzed"), field="state")), lambda v: v[0] == name and v[1], wait, 0.3)
        if v[0] != name:
            raise RuntimeError("%s is not on deck %d: it has %s, %.1f s" % (name, d, v[0], seconds_long(d)))
        time.sleep(1.0)
    tr(deck_path(d, "Track/KeyLock"), False, "state")
    tr(deck_path(d, "Speed"), 0.5)
    if B in MOTORS:
        tr(deck_path(d, "ExternalPlatterMotorOn"), False, "state")


def tempo(pct, d=1):
    r = float(tr(deck_path(d, "SpeedRange"), field="string"))
    tr(deck_path(d, "Speed"), 0.5 + pct / (2 * r))


def mixer_reset():
    """Faders up on the decks used, no cue, no effect, the crossfader in the middle."""
    if not MIXER:
        return
    for c in (1, 2, 3, 4):
        if not has("/Engine/Mixer/Channel%d/Volume/Level" % c):
            continue
        mixer("Channel%d/Volume/Level" % c, 1.0)
        mixer("Channel%d/PFL" % c, False, "state")
        mixer("Channel%d/SweepFx/Type" % c, 0, "unnormalized")
        mixer("Channel%d/SweepFx/Value" % c, 0.5)
    mixer("CrossfaderPosition", 0.5)
    for n in ("Output/Volume/Level", "Master/Volume/Level"):
        if has("/Engine/Mixer/" + n):
            mixer(n, 1.0)


def cue_on(d=1):
    """The deck in the headphones, cue only, the headphone knob at full."""
    mixer("Channel%d/PFL" % d, True, "state")
    if has("/Engine/Mixer/Cue/CueMix/Blend"):
        mixer("Cue/CueMix/Blend", 0.0)
    if has("/Engine/Mixer/Cue/Volume/Level"):
        mixer("Cue/Volume/Level", 1.0)


def setting(query, wait=2.0):
    """A setting as the unit's screen sends it; the hook takes it from settings.conf at its own pace."""
    ok = ui(query)
    time.sleep(wait)
    return ok


# ---- the recording ----

def forget():
    """The recording so far is not needed any more: its memory is given back. Its length stays, as the sound card writes on where it was."""
    for f in (PCM,):
        n = os.path.getsize(f)
        if n > 1 << 20:
            subprocess.run(["fallocate", "-p", "-o", "0", "-l", str(n - (1 << 20)), f], check=False)


def record(seconds, during=None):
    """What every output is given from now on: [frames, channels] as floats. during() is called while it records."""
    at, count = frames(), int(seconds * SR)
    if during:
        during()
    until(frames, lambda n: n >= at + count, seconds * 20 + 30, 0.03)
    with open(PCM, "rb") as f:
        f.seek(at * 4 * a.channels)
        x = np.frombuffer(f.read(max(count, frames() - at) * 4 * a.channels), dtype="<i4").reshape(-1, a.channels)
    x = x.astype(np.float64) / 2147483648.0
    trace(x)
    return x


CASE = ""


def trace(x):
    """<out>/trace.jsonl: for each take, the level of pair 1 every 100 ms (dB) and the strongest frequencies of its first second."""
    y, n = x[:, 0], SR // 10
    if len(y) < n:
        return
    env = [int(round(dbv(rms(y[i:i + n])))) for i in range(0, len(y) - n + 1, n)]
    z = y[:SR]
    w = np.hanning(len(z))
    s = np.abs(np.fft.rfft(z * w)) * 2 / w.sum()
    top = []
    for k in np.argsort(s)[::-1]:
        hz = int(round(k * SR / len(z)))
        if all(abs(hz - h) > max(30, h // 20) for h, _ in top):
            top.append((hz, int(round(dbv(s[k])))))
        if len(top) == 4:
            break
    with open(a.out + "/trace.jsonl", "a") as f:
        f.write(json.dumps({"case": CASE, "env": env[:60], "peaks": top}) + "\n")


def pair(x, p):
    return x[:, 2 * p:2 * p + 2]


def left(x, p=0):
    return x[:, 2 * p]


def rms(x):
    return float(np.sqrt(np.mean(np.asarray(x) ** 2))) if len(x) else 0.0


def peak(x):
    return float(np.abs(x).max()) if len(x) else 0.0


def amp(x, hz, sr=None):
    """The amplitude of a tone in x."""
    sr = sr or SR
    w = np.hanning(len(x))
    return float(np.abs(np.dot(x * w, np.exp(-2j * np.pi * hz * np.arange(len(x)) / sr))) * 2 / w.sum())


def frequency(x, hz, sr=None, block=0.05):
    """The frequency of a tone near hz, by the slope of its phase; and how far (in cycles) the phase strays from a straight line."""
    sr = sr or SR
    n = int(block * sr)
    k = len(x) // n
    w = np.hanning(n)
    z = np.array([np.dot(x[i * n:(i + 1) * n] * w, np.exp(-2j * np.pi * hz * np.arange(i * n, (i + 1) * n) / sr)) for i in range(k)])
    ph = np.unwrap(np.angle(z))
    t = np.arange(k) * block
    slope, start = np.polyfit(t, ph, 1)
    return hz + slope / (2 * np.pi), float(np.abs(ph - slope * t - start).max() / (2 * np.pi))


def play_from(second, seconds, d=1, settle=0.0):
    """Stop, place, and record the deck as it starts: the same words give the same sound."""
    play_deck(d, False)
    go_to(second, d)
    time.sleep(0.5 + settle)
    at = frames()
    tr(deck_path(d, "Play"), True, "state")
    until(frames, lambda n: n >= at + int((seconds + 0.6) * SR), seconds * 20 + 30, 0.03)
    with open(PCM, "rb") as f:
        f.seek(at * 4 * a.channels)
        x = np.frombuffer(f.read((frames() - at) * 4 * a.channels), dtype="<i4").reshape(-1, a.channels)
    play_deck(d, False)
    return x


def align(x, y, p=0, window=0.5, skip=0.3, reach=1.5):
    """y against x (raw int32 takes of the same place): the shift in frames at which they are most alike, on pair p."""
    u = x[:, 2 * p].astype(np.float64)
    v = y[:, 2 * p].astype(np.float64)
    live = np.flatnonzero(np.abs(u) > np.abs(u).max() * 0.05)
    if not len(live):
        return None
    i = live[0] + int(skip * SR)
    piece = u[i:i + int(window * SR)]
    lo = max(0, i - int(reach * SR))
    hay = v[lo:i + int(reach * SR) + len(piece)]
    if len(hay) < len(piece) or not len(piece):
        return None
    size = 1 << int(np.ceil(np.log2(len(hay) + len(piece))))
    c = np.fft.irfft(np.fft.rfft(hay, size) * np.conj(np.fft.rfft(piece, size)), size)[:len(hay) - len(piece) + 1]
    return int(np.argmax(c)) + lo - i


def same_sound(x, y, p=0, seconds=1.0, skip=0.4):
    """Two takes of one place: (samples that differ, the largest difference against the loudest sample), over `seconds` from `skip` after the first sound."""
    shift = align(x, y, p, skip=skip)
    if shift is None:
        return None
    u, v = x[:, 2 * p:2 * p + 2], y[:, 2 * p:2 * p + 2]
    live = np.flatnonzero(np.abs(u[:, 0]) > np.abs(u[:, 0]).max() * 0.05)
    i, n = live[0] + int(skip * SR), int(seconds * SR)
    n = min(n, len(u) - i, len(v) - (i + shift))
    if i + shift < 0 or n < SR // 10:
        return None
    d = u[i:i + n].astype(np.int64) - v[i + shift:i + shift + n].astype(np.int64)
    top = max(1, int(np.abs(u[i:i + n].astype(np.int64)).max()))
    return int((d != 0).any(axis=1).sum()), float(np.abs(d).max()) / top


def plays(feature, d=1, p=0, song="sc-music", want=0.005):
    """Before anything is judged: the deck plays, its position moves, and the sound is on the output."""
    load_song(song, d)
    go_to(5, d)
    play_deck(d, True)
    time.sleep(0.8)
    at = position(d)
    x = record(1.0)
    moved = position(d) - at
    level = rms(left(x, p))
    ok = level > want and moved > 0
    if not ok:
        row(feature + ": the deck plays", "level %.1f dB on outputs %d/%d, position moved %.4f" % (dbv(level), 2 * p + 1, 2 * p + 2, moved),
            "sound above %.0f dB and a position that moves" % dbv(want), "NA")
        raw(feature + " peaks", [round(peak(x[:, c]), 5) for c in range(a.channels)])
    return ok


# ---- cases ----

def case_probe():
    """What there is on this board: for whoever writes a case."""
    names = []
    for c in (1, 2, 3, 4):
        for n in ("Volume/Level", "Fader", "Trim/Knob", "PFL", "SweepFx/Type", "SweepFx/Value", "DJFx/Assigned", "DJFx/Active", "DJFx/Mix", "FxSlot1", "Meter/Peak"):
            if has("/Engine/Mixer/Channel%d/%s" % (c, n)):
                names.append("Channel%d/%s" % (c, n))
    for n in ("Cue/Volume/Level", "Cue/CueMix/Blend", "Output/Volume/Level", "Master/Volume/Level", "Booth/Volume/Level", "DJFxUnit1/Type"):
        if has("/Engine/Mixer/" + n):
            names.append(n)
    say("INFO", "controls", names)
    say("INFO", "sampler output", js("(function(){const t=tr('/Client/Preferences/SamplerOutput');if(!t)return null;const o={string:t.string,index:t.unnormalized,names:[]};"
                                     "const keep=t.unnormalized;for(let i=0;i<8;i++){t.unnormalized=i;if(t.unnormalized!==i)break;o.names.push(t.string)}t.unnormalized=keep;return o})()"))
    say("INFO", "play modes", js("(function(){const t=tr('/Engine/Sampler1/PlayMode');if(!t)return null;const keep=t.unnormalized,o=[];for(let i=0;i<8;i++){t.unnormalized=i;if(t.unnormalized!==i)break;o.push(t.string)}t.unnormalized=keep;return o})()"))
    load_song("sc-mid", 1)
    mixer_reset()
    if MIXER:
        cue_on(1)
    go_to(5)
    play_deck(1)
    time.sleep(1)
    x = record(1.0)
    say("INFO", "a tone of -20 dB on deck 1, peak per output", [round(dbv(peak(x[:, c])), 1) for c in range(a.channels)])
    say("INFO", "sound card", [l for l in open(a.out + "/engine.log", errors="replace").read().splitlines() if l.startswith("SBXA HW") or l.startswith("SBXA WRITEI")])
    play_deck(1, False)


# ---- Output EQ ----

def eq_response(hz, low, mid, high, sr=44100):
    """What output_eq.h is designed to do at hz: two first-order low-passes (bilinear) at 250 Hz and 3 kHz split the sound into three bands."""
    z = np.exp(-2j * np.pi * hz / sr)

    def lp(fc):
        x = min(np.pi * fc / sr, 1.0)
        g = x * (15 - x * x) / (15 - 6 * x * x)
        k = g / (1 + g)
        return k * (1 + z) / (1 - (1 - 2 * k) * z)
    h1, h2 = lp(250.0), lp(3000.0)
    gl, gm, gh = (10 ** (v / 20) for v in (low, mid, high))
    return float(np.abs(gl * h1 + gm * (h2 - h1) + gh * (1 - h2)))


EQ_HZ = (20.0, 866.0, 20000.0)


def eq_levels(seconds=1.2):
    x = record(seconds)
    return x, [[amp(left(x, p), hz) for hz in EQ_HZ] for p in range(a.channels // 2)]


def case_eqboot():
    """Start with SFX_SETTINGS containing output_eq=1, low +12, high -12. No UI write until the entire first take is saved."""
    if B not in AZ04:
        return
    conf = a.root + "/data/enginex/ui/settings.conf"

    def lines():
        with open(conf) as f:
            return [s.strip() for s in f if s.startswith("output_eq")]

    with open(a.out + "/before.log") as f:
        before = f.read().splitlines()
    stages = {"before Engine": [s for s in before if s.startswith("output_eq")], "screen up": lines()}
    if not {"output_eq=1", "output_eq_low=12", "output_eq_high=-12"}.issubset(stages["before Engine"]):
        raise RuntimeError("legacy settings not present before Engine")
    mixer_reset()
    trim(TRIM_ZERO)
    load_song("sc-tones")
    stages["loaded"] = lines()
    take = play_from(5, 15)
    stages["after playback"] = lines()
    raw("output EQ at startup", stages)
    # Force a normal settings save only after the user has had 15 s of music.
    setting("autoGain=0")
    control = play_from(5, 3)

    def bands(x, t):
        y = x[:, 0].astype(float) / 2**31
        j = int(np.flatnonzero(np.abs(y) > 1e-5)[0]) + int(t * SR)
        return [dbv(amp(y[j:j + SR // 2], hz)) for hz in EQ_HZ]

    base = bands(control, 1)
    if min(base) < -90:
        raise RuntimeError("missing control tone")
    times = (0.0, 0.1, 0.6, 1.1, 2.1, 4.1, 8.1, 13.1)
    changes = {t: [round(v - b, 3) for v, b in zip(bands(take, t), base)] for t in times}
    # The start of a take includes Engine's own fade. Compare it with the same start in the control take.
    changes[0.0] = [round(v - b, 3) for v, b in zip(bands(take, 0), bands(control, 0))]
    raw("output EQ from boot: Main at 20/866/20000 Hz", dict(control=base, delta=changes, after_save=lines()))
    # soundText keeps the saved band values when an EQ is switched off.
    disabled = all("output_eq=1" not in stages[k] for k in ("screen up", "loaded", "after playback"))
    judge("Output EQ: old settings at boot (official EQ only)", disabled and
          all(abs(v) <= 0.02 for g in changes.values() for v in g),
          "first %.1f s %s, last %.1f s %s dB, remaining %s" % (times[0], changes[times[0]], times[-1], changes[times[-1]], stages["after playback"]),
          "unchanged Main, output_eq=1 gone before playback")


def case_eq():
    if B in PLAYERS:
        return
    conf = a.root + "/data/enginex/ui/settings.conf"
    mixer_reset()
    if B not in AZ04:
        setting("outputEq=0&outputEqLow=0&outputEqMid=0&outputEqHigh=0")
    if not plays("Output EQ", song="sc-tones"):
        return
    cue_on(1)
    time.sleep(1)
    _, base = eq_levels()
    raw("eq dry levels per pair", [[dbv(v) for v in pr] for pr in base])
    ph = PHONES[B]
    live = [p for p in range(a.channels // 2) if base[p][1] > 0.003]
    if ph not in live or 0 not in live:
        row("Output EQ: outputs", "tones on pairs %s" % live, "Main and headphones (pair %d) carry them" % ph, "NA")
        return
    if B in AZ04:
        eq_old_setting(conf, base, ph)
        return
    # off before: the same place of the song twice
    forget()
    mixer("Channel1/PFL", True, "state")
    first = play_from(20, 1.6)
    second = play_from(20, 1.6)
    before = same_sound(first, second, 0)
    # one band at a time
    worst, worst_far, hp_worst, lines = 0.0, 0.0, 0.0, []
    go_to(30)
    play_deck(1)
    time.sleep(0.8)
    for low, mid, high in ((12, 0, 0), (0, -12, 0), (0, 0, 12), (6, -3, -9)) if SHORT else ((12, 0, 0), (-12, 0, 0), (0, 12, 0), (0, -12, 0), (0, 0, 12), (0, 0, -12), (6, -3, -9)):
        setting("outputEq=1&outputEqLow=%d&outputEqMid=%d&outputEqHigh=%d" % (low, mid, high), 1.8)
        _, now = eq_levels()
        got = [dbv(now[0][i] / base[0][i]) for i in range(3)]
        want = [dbv(eq_response(hz, low, mid, high)) for hz in EQ_HZ]
        worst = max(worst, max(abs(g - w) for g, w in zip(got, want)))
        for i, v in ((0, low), (2, high)):  # far from the corners a band has what the setting says
            if (low, mid, high).count(0) == 2 and v:
                worst_far = max(worst_far, abs(got[i] - v))
        hp = [dbv(now[ph][i] / base[ph][i]) for i in range(3)]
        hp_worst = max(hp_worst, max(abs(v) for v in hp))
        booth = [round(dbv(now[1][i] / base[1][i]), 2) for i in range(3)] if 1 != ph and base[1][1] > 0.003 else None
        lines.append({"set": [low, mid, high], "main dB": [round(v, 2) for v in got], "designed dB": [round(v, 2) for v in want], "headphones dB": [round(v, 2) for v in hp], "booth dB": booth})
    raw("eq bands", lines)
    if SHORT:
        judge("Output EQ: Low and High give what the setting says (at 20 Hz and 20 kHz)", worst_far <= 0.5, "Low +12: %+.2f dB, High +12: %+.2f dB" % (lines[0]["main dB"][0], lines[2]["main dB"][2]), "within 0.5 dB")
        judge("Output EQ: four settings follow the three-band design at 20 Hz, 866 Hz and 20 kHz", worst <= 0.3, "worst %.2f dB from the design; Mid -12 gives %+.2f dB" % (worst, lines[1]["main dB"][1]), "within 0.3 dB")
    else:
        judge("Output EQ: Low and High give what the setting says (at 20 Hz and 20 kHz)", worst_far <= 0.5, "Low +12/-12: %+.2f/%+.2f dB, High +12/-12: %+.2f/%+.2f dB" % (lines[0]["main dB"][0], lines[1]["main dB"][0], lines[4]["main dB"][2], lines[5]["main dB"][2]), "within 0.5 dB")
        judge("Output EQ: Mid gives what the setting says (at 866 Hz, its centre)", max(abs(lines[2]["main dB"][1] - 12), abs(lines[3]["main dB"][1] + 12)) <= 0.5,
              "+12 gives %+.2f dB, -12 gives %+.2f dB (the designed shape of its two first-order edges)" % (lines[2]["main dB"][1], lines[3]["main dB"][1]), "+12 / -12 within 0.5 dB")
        judge("Output EQ: seven settings follow the three-band design at 20 Hz, 866 Hz and 20 kHz", worst <= 0.3, "worst %.2f dB from the design" % worst, "within 0.3 dB")
    judge("Output EQ: headphones unchanged", hp_worst <= 0.02, "worst %.3f dB" % hp_worst, "0.00 dB")
    if B == "JC11":
        booth_off = max(abs(v) for line in lines for v in (line["booth dB"] or [0]))
        setting("outputEqBooth=1&outputEqLow=12&outputEqMid=0&outputEqHigh=0", 1.8)
        _, now = eq_levels()
        on = dbv(now[1][0] / base[1][0])
        setting("outputEqBooth=0", 1.8)
        _, now = eq_levels()
        off = dbv(now[1][0] / base[1][0])
        judge("Output EQ on Booth (PRIME 4)", booth_off <= 0.02 and abs(on - 12) <= 0.5 and abs(off) <= 0.02, "Booth at 20 Hz: switch off %.2f dB, on %+.2f dB, off again %+.2f dB" % (booth_off, on, off), "0 / +12 / 0 dB")
    # off again: bit for bit
    setting("outputEq=0", 1.5)
    forget()
    third = play_from(20, 1.6)
    after = same_sound(first, third, 0)
    setting("outputEq=1&outputEqLow=12&outputEqMid=0&outputEqHigh=0", 1.8)
    fourth = play_from(20, 1.6)
    with_eq = same_sound(first, fourth, 0)
    setting("outputEq=0&outputEqLow=0", 1.5)
    raw("eq bit for bit (differing samples, largest difference/peak)", {"dry twice": before, "dry and after": after, "dry and on": with_eq})
    if before is None or after is None or with_eq is None or with_eq[0] == 0:
        row("Output EQ: off is bit for bit the sound without it", "takes could not be compared: %s %s %s" % (before, after, with_eq), "a comparison that can tell on from off", "NA")
    elif before[0] == 0:
        judge("Output EQ: off is bit for bit the sound without it", after[0] == 0, "after on/off: %d samples differ (dry twice: 0, with EQ on: %d)" % (after[0], with_eq[0]), "0 samples differ")
    else:
        judge("Output EQ: off leaves the sound as before (this board's dry sound is not the same twice)", after[1] <= max(2 * before[1], 1e-5),
              "largest difference %.1f dB under peak (dry twice %.1f dB, EQ on %.1f dB)" % (dbv(after[1]), dbv(before[1]), dbv(with_eq[1])), "as dry against dry")
    play_deck(1, False)


def eq_old_setting(conf, base, ph):
    """PRIME 4 G2 and SYSTEM ONE have the official Output EQ: ours, left in the settings by an older version, must change nothing."""
    go_to(30)
    play_deck(1)
    time.sleep(0.8)
    _, base = eq_levels()
    text = open(conf).read()
    with open(conf, "w") as f:
        f.write(text + "output_eq=1\noutput_eq_low=12\noutput_eq_high=-12\n")
    seen_ = []
    for wait in (0.3, 3.0, 8.0):
        time.sleep(wait)
        _, now = eq_levels(1.0)
        seen_.append([round(dbv(now[0][i] / base[0][i]), 2) for i in range(3)])
    left_over = [l for l in open(conf).read().splitlines() if l.startswith("output_eq")]
    raw("eq old setting: main dB at 0.3 s, 4 s, 13 s", seen_)
    judge("Output EQ: an old output_eq=1 in the settings changes nothing (official EQ only)", max(abs(v) for line in seen_[1:] for v in line) <= 0.02,
          "main at 20/866/20000 Hz after 0.3 s %s, 4 s %s, 13 s %s dB; settings left: %s" % (seen_[0], seen_[1], seen_[2], left_over), "0 dB")
    with open(conf, "w") as f:
        f.write("\n".join(l for l in open(conf).read().splitlines() if not l.startswith("output_eq")) + "\n")
    play_deck(1, False)


# ---- Headphone Gain ----

def case_headphone():
    if B not in OWN_HEADPHONE_GAIN:
        return
    ph = PHONES[B]
    mixer_reset()
    setting("headphoneGain=0")
    if not plays("Headphone Gain", song="sc-mid"):
        return
    cue_on(1)
    time.sleep(1.5)

    def levels():
        x = record(1.0)
        return [amp(left(x, p), 997) for p in range(a.channels // 2)], x
    base, base_first = levels()
    # Record the same unchanged signal twice before changing the control. A
    # dry-take comparison is only meaningful when it exceeds this repeat
    # difference.
    base_again, base_second = levels()
    repeat = same_sound(base_first, base_second, ph)
    repeat_db = dbv(base_again[ph] / base[ph]) if base[ph] > 0 else 0.0
    raw("headphone gain: untouched repeat baseline", {
        "dB level change": round(repeat_db, 3),
        "differing samples": repeat,
    })
    judge("Headphone Gain: untouched repeat baseline is stable",
          abs(repeat_db) <= 0.02,
          "%.3f dB level change, %s" % (repeat_db, repeat),
          "within 0.02 dB")
    raw("headphone gain: dry level per pair, dB", [dbv(v) for v in base])
    if base[ph] < 0.003:
        row("Headphone Gain: outputs", "no tone on the headphone pair %d" % ph, "cue in the headphones", "NA")
        return
    forget()
    first = play_from(20, 1.6)
    go_to(30)
    play_deck(1)
    time.sleep(0.8)
    got, others, table = [], 0.0, {}
    for gain in (-10, -3, 3, 10, 0):
        setting("headphoneGain=%d" % gain, 1.5)
        now, _ = levels()
        d = dbv(now[ph] / base[ph])
        got.append((gain, d))
        rest = max((abs(dbv(now[p] / base[p])) for p in range(len(base)) if p != ph and base[p] > 0.003), default=0.0)
        others = max(others, rest)
        table[gain] = [round(dbv(now[p] / base[p]), 2) if base[p] > 0.003 else None for p in range(len(base))]
    raw("headphone gain: change per pair in dB", table)
    judge("Headphone Gain: the headphones change by the setting", all(abs(d - g) <= 0.3 for g, d in got), ", ".join("%+d: %+.2f dB" % v for v in got), "each within 0.3 dB")
    judge("Headphone Gain: no other output changes", others <= 0.02, "worst %.3f dB" % others, "0.00 dB")
    forget()
    again = play_from(20, 1.6)
    d0, dp = same_sound(first, again, ph), same_sound(first, again, 0)
    raw("headphone gain: 0 dB after, differing samples", {"headphones": d0, "main": dp})
    if d0 is not None:
        no_finding = repeat is not None and d0[1] <= max(repeat[1] * 1.25, 1e-12)
        judge("Headphone Gain: at 0 dB again the headphones are as before", no_finding or d0[1] <= 1e-6,
              "%d samples differ, largest %.1f dB under peak; untouched repeat: %s" % (d0[0], dbv(d0[1]), repeat),
              "no more difference than an untouched repeat")
    # the top: a hot song
    load_song("sc-hot", 1)
    go_to(10)
    play_deck(1)
    cue_on(1)
    time.sleep(1)
    top = {}
    for gain in (0, 10):
        setting("headphoneGain=%d" % gain, 1.5)
        x = record(2.5)
        h = pair(x, ph)
        top[gain] = (round(peak(h), 4), int((np.abs(h) >= 0.999).sum()), round(dbv(rms(h)), 2), round(peak(pair(x, 0)), 4))
    raw("headphone gain: hot song, (headphone peak, samples at full scale, rms dB, main peak)", top)
    judge("Headphone Gain: limited at the top", top[10][0] <= 0.99 and top[10][1] == 0 and top[10][2] > top[0][2] + 1,
          "+10 dB on a full-scale song: peak %.3f, %d samples at full scale, rms %+.1f dB (0 dB: peak %.3f, rms %+.1f)" % (top[10][0], top[10][1], top[10][2], top[0][0], top[0][2]),
          "louder, peak under full scale")
    setting("headphoneGain=0", 1.0)
    play_deck(1, False)


# ---- Soft Clipper ----

def over_stats(x, p=0):
    y = pair(x, p)[:, 0]
    flat, run, longest = np.abs(y) >= 0.999, 0, 0
    for v in flat:
        run = run + 1 if v else 0
        longest = max(longest, run)
    return {"peak": round(peak(y), 4), "at full scale": int(flat.sum()), "longest flat run": longest, "rms dB": round(dbv(rms(y)), 2), "frames": len(y)}


def case_clipper():
    mixer_reset()
    setting("masterLimiter=0&autoGain=0")
    if not plays("Soft Clipper", song="sc-hot"):
        return
    decks = (1, 2) if MIXER else (1,)
    trim = None
    if MIXER:
        load_song("sc-hot", 2)
        mixer("Channel2/Volume/Level", 1.0)
        trim = tr("/Engine/Mixer/Channel1/Trim/Knob")
        for c in decks:
            if has("/Engine/Mixer/Channel%d/Trim/Knob" % c):
                mixer("Channel%d/Trim/Knob" % c, 1.0)
    for d in decks:
        go_to(10, d)
    for d in decks:
        play_deck(d, True)
    time.sleep(1.5)
    got = {}
    for on in (0, 1, 0):
        setting("masterLimiter=%d" % on, 1.5)
        got.setdefault(on, []).append(over_stats(record(2.5)))
    raw("clipper over full scale (off, on, off)", got)
    off, on, off2 = got[0][0], got[1][0], got[0][1]
    where = "two full-scale songs, both Trim knobs at full" if MIXER else "a full-scale song (a player cannot push further)"
    hot = off["peak"] >= 0.9
    judge("Soft Clipper on: the main output stays under full scale (%s)" % where, hot and on["at full scale"] == 0 and on["peak"] <= 0.99,
          "with it: peak %.3f, %d samples at full scale; without: peak %.3f" % (on["peak"], on["at full scale"], off["peak"]), "driven to the top, none at full scale, peak <= -0.1 dB")
    judge("Soft Clipper: it is heard at work when the mix reaches the top", abs(dbv(on["peak"] / off["peak"])) > 0.1 and abs(dbv(off2["peak"] / off["peak"])) < 0.05,
          "peak without/with/without %.3f / %.3f / %.3f" % (off["peak"], on["peak"], off2["peak"]), "a peak that is lower only with it on")
    row("Soft Clipper off: does the main output reach full scale anyway?", "%d and %d samples at full scale (peak %.3f); longest flat run %d" %
        (off["at full scale"], off2["at full scale"], off["peak"], off["longest flat run"]), "said as it is: what our switch protects against", "INFO")
    for d in decks:
        play_deck(d, False)
    if MIXER:
        for c in decks:
            if has("/Engine/Mixer/Channel%d/Trim/Knob" % c):
                mixer("Channel%d/Trim/Knob" % c, trim if trim is not None else 0.5)
    # at normal level nothing changes
    mixer_reset()
    load_song("sc-music", 1)
    setting("masterLimiter=0", 1.0)
    forget()
    first, second = play_from(20, 1.6), play_from(20, 1.6)
    setting("masterLimiter=1", 1.5)
    third = play_from(20, 1.6)
    setting("masterLimiter=0", 1.0)
    before, after = same_sound(first, second), same_sound(first, third)
    level = dbv(peak(first[:, 0] / 2147483648.0))
    raw("clipper at normal level", {"dry twice": before, "dry and on": after, "peak dB": level})
    if before is None or after is None:
        row("Soft Clipper: at normal level nothing changes", "takes could not be compared", "bit for bit", "NA")
    else:
        judge("Soft Clipper: at normal level nothing changes", after[0] == 0 if before[0] == 0 else after[1] <= max(2 * before[1], 1e-5),
              "peak %.1f dB: %d samples differ with it on (dry twice: %d)" % (level, after[0], before[0]), "bit for bit")


# ---- headroom ----

SONGS["sc-full"] = (98, lambda s: tones(((997, 0.999),), s))              # a full-level tone
SONGS["sc-master"] = (99, lambda s: np.clip(2.0 * music(s, 5), -1, 1))    # a mastered song: its peaks at full scale
SONGS["sc-master-10"] = (100, lambda s: 10 ** (-10 / 20) * np.clip(2.0 * music(s, 5), -1, 1))
TRIM_ZERO = 64 / 127  # the channel's trim knob at its 0 mark, where a unit starts


def trim(v, d=1):
    if MIXER and has("/Engine/Mixer/Channel%d/Trim/Knob" % d):
        mixer("Channel%d/Trim/Knob" % d, v)


def case_headroom():
    """How far under full scale the sound card gets a full-level song with trim at 0, fader and MASTER up (the mixer hardware of some units takes it there);
    from what level on the Soft Clipper is heard; and what Auto-Gain does to a mastered song and to one 10 dB quieter."""
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off")
    if not plays("headroom", song="sc-full"):
        return
    ph = PHONES.get(B)
    if MIXER:
        cue_on(1)
    go_to(10)
    play_deck(1)
    time.sleep(1.2)

    def peaks():
        x = record(0.7)
        return peak(pair(x, 0)), peak(pair(x, ph)) if ph is not None else None, x
    main, phones, x = peaks()
    top = 0.999
    H = dbv(main / top)
    knobs = {}
    for name, path in (("MASTER", "Output/Volume/Level"), ("MASTER", "Master/Volume/Level"), ("headphone knob", "Cue/Volume/Level")):
        if MIXER and has("/Engine/Mixer/" + path):
            mixer(path, 0.5)
            time.sleep(0.6)
            m, h, _ = peaks()
            knobs[name + " at half"] = {"main dB": round(dbv(m / main), 1), "headphones dB": round(dbv(h / phones), 1) if phones else None}
            mixer(path, 1.0)
            time.sleep(0.6)
    raw("headroom", {"main peak": main, "headphones peak": phones, "headroom dB": H, "knobs": knobs,
                     "peaks of all outputs": [round(float(np.abs(x[:, c]).max()), 4) for c in range(a.channels)]})
    row("headroom: a full-level song at trim 0 dB, fader and MASTER up",
        "Main %.2f dB under full scale (peak %.4f); headphones %s; %s" % (H, main, "%.2f dB" % dbv(phones / top) if phones else "none",
                                                                          "; ".join("%s: Main %+.1f, headphones %s dB" % (k, v["main dB"], v["headphones dB"]) for k, v in knobs.items()) or "no level knob in the software"),
        "measured, for Auto-Gain and the Soft Clipper", "INFO")
    # The Soft Clipper: its knee is at -1.5 dBFS of the output. Where on the trim knob is it first heard?
    steps = ((64, 127) if SHORT else (64, 80, 96, 112, 120, 127)) if MIXER else (64,)
    got = {}
    for on in (0, 1):
        setting("masterLimiter=%d" % on, 1.2)
        for v in steps:
            trim(v / 127)
            time.sleep(0.5)
            got.setdefault(v, []).append(peaks()[0])
    setting("masterLimiter=0", 0.5)
    trim(TRIM_ZERO)
    play_deck(1, False)
    raw("soft clipper over the trim knob: peak off, on", got)
    heard = [v for v in steps if abs(dbv(got[v][1] / got[v][0])) > 0.05]
    if SHORT:
        top = steps[-1]
        judge("Soft Clipper on: the main output stays under full scale (one full-level song, Trim at its top)", got[top][1] <= 0.99 and (got[top][0] < 0.9 or got[top][0] >= got[top][1]),
              "with it: peak %.3f; without: %.3f" % (got[top][1], got[top][0]), "peak <= -0.1 dB")
    row("Soft Clipper: from what level on it is heard",
        "its knee is -1.5 dBFS of the output, %.1f dB over a full-level song at trim 0; one deck: %s" %
        (-1.5 - H, ("heard from trim %d of 127 (%+.1f dB over trim 0) up" % (heard[0], dbv(got[heard[0]][0] / got[64][0]))) if heard
         else "not heard at any trim position (top: peak %.3f)" % got[steps[-1]][0]),
        "said as it is", "INFO")
    # Auto-Gain on two mastered songs, 10 dB apart
    heard_, every = {}, {}
    for on, name, lead in ((1, "sc-master-10", 16.0), (1, "sc-master", 6.0), (0, "sc-master", 2.0), (0, "sc-master-10", 2.0)):
        setting("autoGain=%d" % on, 1.2)
        every[on, name] = song_level(name, lead, 3.0, p=None)
        heard_[on, name] = every[on, name][0]
    setting("autoGain=0", 1.0)
    raw("auto-gain: (peak, rms) dB per output pair", {"%d %s" % k: v for k, v in every.items()})
    for k in range(1, a.channels // 2):  # outputs that are their own: the Mixstream Pro Go's speakers, a PRIME GO's headphones
        off, on = every[0, "sc-master"][k], every[1, "sc-master"][k]
        if off[0] > -60 and abs(off[0] - every[0, "sc-master"][0][0]) > 1:
            judge("Auto-Gain leaves a mastered song as loud as it is on outputs %d/%d, too" % (2 * k + 1, 2 * k + 2), on[1] - off[1] <= 0.5,
                  "%+.2f dB (peak %.1f dBFS off, %.1f on)" % (on[1] - off[1], off[0], on[0]), "never louder than the official level (headphones at full scale may gain nothing)")
    lift = {n: heard_[1, n][1] - heard_[0, n][1] for n in ("sc-master", "sc-master-10")}
    apart = heard_[1, "sc-master"][1] - heard_[1, "sc-master-10"][1]
    raw("auto-gain on mastered songs: (peak, rms) dB", {"%d %s" % k: v for k, v in heard_.items()})
    judge("Auto-Gain leaves a mastered song as loud as it is", abs(lift["sc-master"]) <= 0.5,
          "%+.2f dB (Main peak %.1f dBFS off, %.1f on)" % (lift["sc-master"], heard_[0, "sc-master"][0], heard_[1, "sc-master"][0]), "0 dB: never louder than the official level")
    judge("Auto-Gain brings a song 10 dB quieter up towards it", 3.0 <= lift["sc-master-10"] <= 9.3 and apart <= 7.0,
          "%+.2f dB; the two are %.1f dB apart (10 dB without)" % (lift["sc-master-10"], apart), "+3 to +9 dB")
    # A level knob that works in the software sits before Auto-Gain: turned down, it must stay down.
    for label, key, path, p in (("MASTER", "MASTER at half", None, 0), ("headphone knob", "headphone knob at half", "Cue/Volume/Level", ph)):
        if SHORT or p is None or knobs.get(key, {}).get("main dB" if p == 0 else "headphones dB", 0) > -3:
            continue
        path = path or ("Output/Volume/Level" if has("/Engine/Mixer/Output/Volume/Level") else "Master/Volume/Level")
        level = {}
        for on in (0, 1):
            setting("autoGain=%d" % on, 1.5)
            mixer(path, 0.5)
            level[on] = song_level("sc-master", 18.0, 3.0, p=p)[1]
            mixer(path, 1.0)
        setting("autoGain=0", 1.0)
        full = heard_[0, "sc-master"][1] if p == 0 else None
        raw("auto-gain with the %s at half: rms dB off, on" % label, level)
        judge("Auto-Gain leaves the %s where the DJ turned it" % label, abs(level[1] - level[0]) <= 1.0,
              "with the knob at half, a mastered song is %+.1f dB louder with Auto-Gain on than off (the knob itself takes %.1f dB)" % (
                  level[1] - level[0], knobs[key]["main dB" if p == 0 else "headphones dB"]), "0 dB: the knob counts")


# ---- Auto-Gain, heard by itself: run alone, with the sound card below the hook and named as on a unit (SFX_CARD_LAST=1 SFX_CARD_NAMES=1), so that the
# hook knows the card's rate and its times are those of a unit ----

def floor_noise(n, seed):
    return 0.0005 * np.random.default_rng(seed).standard_normal(n)  # about -54 dB at its peaks: under the gate, 42 dB under a full-level song


def tail_song(s):
    """A mastered song; from 25 s a fade-out of 15 s down to -60 dB; a noise floor until 50 s; nothing after it."""
    y = np.clip(2.0 * music(s, 5), -1, 1)
    t = np.arange(len(y)) / 44100
    y *= np.where(t < 25, 1.0, np.where(t < 40, 10 ** (-3.0 * np.clip(t - 25, 0, 15) / 15), 0.0))
    return y + floor_noise(len(y), 21) * ((t >= 25) & (t < 50))


def floor_song(s):
    """Twelve seconds of nothing but a noise floor, then a mastered song."""
    y = np.clip(2.0 * music(s, 5), -1, 1)
    t = np.arange(len(y)) / 44100
    return np.where(t < 12, floor_noise(len(y), 22), y)


SONGS["sc-tail"] = (113, tail_song)
SONGS["sc-floor"] = (114, floor_song)


def takes(name, second, seconds, on, lead=0.0):
    """Main of one stretch of the song with Auto-Gain off or on, as floats; lead: so many seconds of it are played before what is kept."""
    load_song(name)
    setting("autoGain=%d" % on, 1.0)
    x = play_from(second, lead + seconds)
    y = x[:, 0:2].astype(np.float64) / 2147483648.0
    at = np.flatnonzero(np.abs(y[:, 0]) > 1e-6)
    y = y[at[0] if len(at) else 0:]
    y = y[int(lead * SR):int((lead + seconds) * SR)]
    with wave.open("%s/autogain-%s-%d-%s.wav" % (a.out, name, int(second), "on" if on else "off"), "wb") as w:
        w.setnchannels(2), w.setsampwidth(2), w.setframerate(SR)
        w.writeframes(np.clip(y * 32767, -32768, 32767).astype("<i2").tobytes())
    return y


def lifts(off, on, window=1.0):
    """Per window of the take: how much louder it is with Auto-Gain on, dB, and how loud it is without, dB."""
    n, out = int(window * SR), []
    shift = 0
    k = min(len(off), len(on), 4 * SR)
    if k > SR:  # the two takes begin within a few samples of each other
        size = 1 << int(np.ceil(np.log2(2 * k)))
        c = np.fft.irfft(np.fft.rfft(on[:k, 0], size) * np.conj(np.fft.rfft(off[:k, 0], size)), size)
        lag = int(np.argmax(np.concatenate([c[-2000:], c[:2001]]))) - 2000
        shift = lag
    u, v = (off[-shift:] if shift < 0 else off), (on[shift:] if shift > 0 else on)
    for i in range(0, min(len(u), len(v)) - n + 1, n):
        a_, b_ = rms(u[i:i + n]), rms(v[i:i + n])
        out.append((round(dbv(b_ / a_), 2) if a_ > 1e-6 else None, round(dbv(a_), 1)))
    return out


def case_peaks():
    """Measure the sound card against the same stretch of the actual 24-bit input, with no gain features."""
    if SR != 44100:
        raise RuntimeError("need the source rate for sample alignment")
    names = ["Channel1/Equalizer/Eq" + band for band in ("High", "Mid", "Low")]
    for path in names:
        if has("/Engine/Mixer/" + path):
            mixer(path, 0.5)
    names += ["Channel1/Trim/Knob", "Channel1/Volume/Level", "Master/Volume/Level", "Output/Volume/Level"]
    config = a.root + "/data/enginex/"
    gain = os.environ.get("SC_PEAKS_AUTO_GAIN") == "1"
    if gain and (STOCK or not setting("autoGain=1", 1.0) or "auto_gain=1" not in open(config + "ui/settings.conf").read().splitlines()):
        raise RuntimeError("could not enable Auto-Gain for the peak check")
    raw("peak settings", {"stock": STOCK, "mixer": {p: mixer(p) for p in names if has("/Engine/Mixer/" + p)},
                          "settings": open(config + "ui/settings.conf").read().splitlines(),
                          "disabled": open(config + "hook-disable.conf").read().splitlines() if STOCK else []})

    def levels(x):
        pk, avg = dbv(peak(x)), dbv(rms(x))
        return dict(peak=pk, rms=avg, crest=pk - avg)

    for song in ("sc-0db", "sc-master", "sc-master-10"):
        load_song(song)
        length = 3 if song == "sc-0db" else 14
        x = play_from(19, length + 1)[:, :2]
        if gain:
            # Include the onset and the gaps between the matched excerpts.
            maximum = peak(x.astype(float)) / 2**31
            clipped = int(np.count_nonzero((x == -2**31) | (x == 2**31 - 1)))
            raw("Auto-Gain peak " + song, dict(frames=len(x), peak=maximum, dBFS=dbv(maximum), full_scale_samples=clipped))
            judge("Auto-Gain: Main stays below full scale throughout " + song, maximum > 0 and not clipped,
                  "%.3f dBFS, %d full-scale samples in %d stereo frames" % (dbv(maximum), clipped, len(x)), "sound without clipping")
        with wave.open(MUSIC + "/" + song + ".wav", "rb") as w:
            assert (w.getframerate(), w.getsampwidth(), w.getnchannels()) == (SR, 3, 2)
            w.setpos(19 * SR)
            u = np.frombuffer(w.readframes((length + 1) * SR), np.uint8).reshape(-1, 2, 3).astype(np.int32)
            y = (u[:, :, 0] << 8) | (u[:, :, 1] << 16) | (u[:, :, 2] << 24)
        # The sine is periodic. Use its onset, then skip a second as for both music files.
        shift = int(np.argmax(np.abs(x[:, 0].astype(float)) > 1e5)) if song == "sc-0db" else align(y, x, skip=1)
        if shift is None or shift < -SR or len(x) < len(y) + shift:
            raise RuntimeError("missing matching audio for " + song)
        for start, seconds in ([(20, 3)] if song == "sc-0db" else [(20, 6), (30, 4)]):
            i, n = (start - 19) * SR, seconds * SR
            ref, out = y[i:i + n], x[i + shift:i + shift + n]
            file_levels, main = [levels(v.astype(float) / 2**31) for v in (ref, out)]
            corr = float(np.corrcoef(ref[:, 0], out[:, 0])[0, 1])
            raw(song, dict(start=start, frames=n, shift=shift, correlation=corr, file=file_levels, main=main))
            np.savez(a.out + "/%s-%d.npz" % (song, start), source=ref, main=out)
            row("%s %d-%d s" % (song, start, start + seconds),
                "file peak/rms/crest %.3f %.3f %.3f dB, Main %.3f %.3f %.3f dB, corr %.3f" %
                (*file_levels.values(), *main.values(), corr), "Auto-Gain on" if gain else "Auto-Gain off", "INFO")
        forget()


def case_autogain():
    if not MIXER:
        return
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off")
    if not plays("Auto-Gain", song="sc-master"):
        return
    hw = [l for l in engine_log().splitlines() if "SBXA OPEN" in l and "stream=0" in l]
    say("INFO", "the card as the hook sees it", hw[-1] if hw else "-")
    raws = {}
    # a noise floor at the start of a song, the first thing Auto-Gain ever hears
    on = takes("sc-floor", 0.5, 8.0, 1)
    off = takes("sc-floor", 0.5, 8.0, 0)
    raws["floor first"] = lifts(off, on)
    judge("Auto-Gain: a noise floor is not pulled up", all(v[0] is not None and abs(v[0]) <= 0.1 for v in raws["floor first"]),
          "per second, dB louder with it on (at its own level, dB): %s" % raws["floor first"], "0 dB")
    # a mastered song
    off = takes("sc-master", 20.0, 6.0, 0)
    on = takes("sc-master", 20.0, 6.0, 1)
    raws["mastered"] = lifts(off, on)
    full = peak(off)
    judge("Auto-Gain leaves a mastered song as loud as it is", all(v[0] is not None and abs(v[0]) <= 0.1 for v in raws["mastered"]) and peak(on) <= full * 1.01,
          "per second, dB louder with it on: %s; peak %.2f dBFS off, %.2f on" % ([v[0] for v in raws["mastered"]], dbv(full), dbv(peak(on))), "0 dB, and never louder than the official level")
    # 10 dB down, after the mastered one: the follower comes down, then the gain goes up
    on_same = takes("sc-master-10", 10.0, 4.0, 1, lead=20.0)  # seconds 30 to 34 of it
    off_same = takes("sc-master-10", 30.0, 4.0, 0)
    lift = dbv(rms(on_same) / rms(off_same))
    raws["10 dB down"] = {"lift dB": round(lift, 2), "off dB": round(dbv(rms(off_same)), 2), "on dB": round(dbv(rms(on_same)), 2), "peak on dBFS": round(dbv(peak(on_same)), 2)}
    judge("Auto-Gain brings a song 10 dB quieter up towards it, by 9 dB at most", 3.0 <= lift <= 9.05 and peak(on_same) <= full * 1.01,
          "%+.2f dB, peak %.2f dBFS against %.2f of the mastered song" % (lift, dbv(peak(on_same)), dbv(full)), "+3 to +9 dB, not over the mastered song")
    # a fade-out, the floor behind it, and silence
    off = takes("sc-tail", 18.0, 36.0, 0)
    on = takes("sc-tail", 18.0, 36.0, 1)
    t = lifts(off, on)
    raws["fade-out: from 18 s, fade 25-40 s, floor to 50 s"] = t
    head_, fade_, floor_ = t[:6], t[7:22], t[23:31]
    # The first block can still carry the gain of the take before it.  It is
    # audible as a short transition, so record its peak separately.  After
    # three seconds the loud take has had time to pull the follower down and
    # is the part that is compared with the Auto-Gain-off take.
    first_200 = peak(on[:int(0.2 * SR)])
    raw("fade transition: first 200 ms after the quiet take", {
        "on peak dBFS": round(dbv(first_200), 2),
        "off peak dBFS": round(dbv(peak(off[:int(0.2 * SR)])), 2),
        "on against mastered peak dB": round(dbv(first_200 / full), 2),
    })
    judge("Auto-Gain: first 200 ms after a quiet take stays under the mastered level",
          first_200 <= full * 1.001,
          "on peak %.2f dBFS, %.2f dB against the mastered peak" % (dbv(first_200), dbv(first_200 / full)),
          "no louder than the mastered song")
    heard = [v for v in fade_ if v[0] is not None and v[1] > -90]
    most = max((v[0] for v in heard), default=0.0)
    settled = head_[3:]
    judge("Auto-Gain: after the loud song has played 3 s it is as it is",
          all(abs(v[0]) <= 0.1 for v in settled if v[0] is not None),
          "%s dB after 3 s (first 3 s retained-gain transition: %s)" % ([v[0] for v in settled], [v[0] for v in head_[:3]]),
          "0 dB after 3 s")
    judge("Auto-Gain: a fade-out is not pulled up", most <= 1.0,
          "most %+.2f dB; per second of the 15 s fade (dB louder with it on, its own level dB): %s" % (most, heard), "0 dB (1 dB allowed)")
    tail = [v for v in floor_ if v[0] is not None]
    judge("Auto-Gain: the noise floor behind a fade-out is not pulled up", all(v[0] <= 0.5 for v in tail), "%s" % tail, "0 dB")
    silent = on[int(34 * SR):]
    judge("Auto-Gain: silence stays silence", len(silent) > SR and peak(silent) < 1e-5, "peak %.1f dBFS in the last two seconds" % dbv(peak(silent)), "nothing")
    setting("autoGain=0", 0.5)
    raw("auto-gain heard", raws)


# ---- Auto-Gain and the level knobs that are in the software ----

SOFT_MASTER = ("JP20", "JP21", "NH08", "NH08S", "NH10", "JP24", "RMZ2")
SOFT_PHONES = ("JP11", "JP11S", "NH08", "NH08S", "NH10", "JP20", "JP21", "JP24", "RMZ2")
BOOTH_PAIR = {"JP20": 1, "JP21": 1, "JP24": 2, "RMZ2": 2}
SONGS["sc-tone-10"] = (117, lambda s: tones(((997, 0.316),), s))  # a steady tone 10 dB under a full-level song


def soft_knobs():
    """(name, property, output pair) of each level knob of this model that is in the software."""
    out = []
    if B in SOFT_MASTER:
        out.append(("MASTER", "Output/Volume/Level", 0))
    if B in BOOTH_PAIR:
        out.append(("Booth", "Booth/Volume/Level", BOOTH_PAIR[B]))
    if B in SOFT_PHONES:
        out.append(("headphones", "Cue/Volume/Level", PHONES[B]))
    return out


def knob_take(name, on, knobs, at, lead, seconds=4.0):
    """rms (dB) of every pair over `seconds` from second `at` of the song, after `lead` seconds of it, each knob where `knobs` says."""
    load_song(name)
    setting("autoGain=%d" % on, 0.6)
    cue_on(1)
    for path, v in knobs:
        mixer(path, v)
    time.sleep(0.3)
    x = play_from(at - lead, lead + seconds).astype(np.float64) / 2147483648.0
    live = np.flatnonzero(np.abs(x[:, 0]) > 1e-6)
    x = x[live[0] if len(live) else 0:]
    x = x[int(lead * SR):int((lead + seconds) * SR)]
    return [dbv(rms(pair(x, p))) for p in range(a.channels // 2)]


def plateaus(y, step=0.05):
    """A take in which a knob was turned down and up: its level (dB per 50 ms) in the stretches between the turns, the first 200 ms of each left out."""
    n = int(step * SR)
    env = [dbv(rms(y[i:i + n])) for i in range(0, len(y) - n + 1, n)]
    turns = [i for i in range(1, len(env)) if abs(env[i] - env[i - 1]) > 2.0]
    edges, out = [], []
    for i in turns:
        if edges and i - edges[-1][1] <= 4:
            edges[-1][1] = i
        else:
            edges.append([i, i])
    begin = 4
    for first, last in edges + [[len(env), len(env)]]:
        piece = env[begin:first - 1]
        if piece:
            out.append((round(min(piece), 2), round(max(piece), 2), round(float(np.mean(piece)), 2)))
        begin = last + 4
    return out, env


SPEAKER_BOARDS = ("JP20", "JP21", "NH08", "NH08S", "NH10", "JP11S")  # the models with speakers built in
SONGS["sc-spk"] = (118, lambda s: tones(((997, 0.1),), s))


def case_speakers():
    """Which output the built-in speakers are on, which level turns it, and whether Auto-Gain makes the same difference wherever that level is."""
    if B not in SPEAKER_BOARDS:
        return
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off")
    load_song("sc-spk")
    cue_on(1)
    go_to(5)
    play_deck(1)
    time.sleep(1.0)

    def levels():
        time.sleep(0.6)
        x = record(0.4)
        return [round(dbv(float(np.abs(x[:, 2 * k]).max())), 1) for k in range(a.channels // 2)]

    found = [n for n in ("Speaker/Active", "Speaker/Knob", "Speaker/Volume/Level") if has("/Engine/Mixer/" + n)]
    say("INFO", "speaker properties", ", ".join("%s = %s" % (n, mixer(n, field="state" if n.endswith("Active") else "value")) for n in found) or "none")
    was = mixer("Speaker/Active", field="state") if "Speaker/Active" in found else None
    level = next((n for n in ("Speaker/Volume/Level", "Speaker/Knob") if n in found), None)
    had = mixer(level) if level else None
    table = {}
    for active in ((False, True) if "Speaker/Active" in found else (None,)):
        if active is not None:
            mixer("Speaker/Active", active, "state")
        for label, spk, master in (("speaker 1, MASTER 1", 1.0, 1.0), ("speaker .5, MASTER 1", 0.5, 1.0), ("speaker 1, MASTER .5", 1.0, 0.5)):
            if level:
                mixer(level, spk)
            mixer("Output/Volume/Level", master)
            table["active %s, %s" % (active, label)] = levels()
    mixer("Output/Volume/Level", 1.0)
    play_deck(1, False)
    raw("speakers: peak dB per output pair (a -20 dB tone)", table)
    say("INFO", "speakers, dB per output pair", "; ".join("%s: %s" % kv for kv in table.items()))
    # the pairs that the speaker's own level turns
    turned = []
    for active in ((False, True) if "Speaker/Active" in found else (None,)):
        full_, half = table["active %s, speaker 1, MASTER 1" % active], table["active %s, speaker .5, MASTER 1" % active]
        turned += [(active, p) for p in range(len(full_)) if full_[p] > -90 and full_[p] - half[p] > 3.0 and (active, p) not in turned]
    if not level or not turned:
        row("Speakers: their own level", "%s turns no output pair of the software" % (level or "no speaker level property"), "where the speaker level acts", "INFO")
    else:
        row("Speakers: their own level", "%s turns (speaker active, output pair counted from 0): %s" % (level, turned), "where the speaker level acts", "INFO")
    # Auto-Gain with the speaker level at full, half and a quarter, on every pair that carries sound
    if level:
        active = turned[0][0] if turned else (True if "Speaker/Active" in found else None)
        got = {}
        for v in (1.0, 0.5, 0.25):
            setup = [(level, v)]
            if active is not None:
                mixer("Speaker/Active", active, "state")
            for song, at, lead in (("sc-master", 21.0, 6.0), ("sc-master-10", 30.0, 20.0)):
                off = knob_take(song, 0, setup, at, 1.0)
                on = knob_take(song, 1, setup, at, lead)
                got[v, song] = [(round(on[p] - off[p], 2), round(off[p], 2)) for p in range(len(off))]
        setting("autoGain=0", 0.5)
        raw("speakers: (dB louder with Auto-Gain on, level without) per pair", [[k[0], k[1], v] for k, v in sorted(got.items())])
        for p in range(a.channels // 2):
            if got[1.0, "sc-master"][p][1] < -60:
                continue
            for song, what in (("sc-master", "a mastered song"), ("sc-master-10", "a song 10 dB quieter")):
                d = [got[v, song][p][0] for v in (1.0, 0.5, 0.25)]
                judge("Auto-Gain with the speaker level at full, half, a quarter: outputs %d/%d, %s" % (2 * p + 1, 2 * p + 2, what),
                      all(abs(x - d[0]) <= 0.5 for x in d),
                      "louder with it on by %+.2f, %+.2f, %+.2f dB (the output without it: %.1f, %.1f, %.1f dB)"
                      % (tuple(d) + tuple(got[v, song][p][1] for v in (1.0, 0.5, 0.25))), "the same within 0.5 dB")
    if level and had is not None:
        mixer(level, had)
    if was is not None:
        mixer("Speaker/Active", was, "state")


def case_agknob():
    """#64: a level knob in the software turns the output ahead of Auto-Gain. The difference Auto-Gain makes must not depend on it."""
    if B in SPEAKER_BOARDS and not os.environ.get("SC_NO_SPEAKERS"):
        try:  # never run yet: whatever it does, the knobs are still heard
            case_speakers()
        except Exception as e:
            row("speakers: the case stopped", "%s: %s" % (type(e).__name__, str(e)[:200]), "a case that runs to its end", "NA")
        neutral()
    knobs = soft_knobs()
    if not MIXER or not knobs:
        return
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off")
    if not plays("Auto-Gain and the knobs", song="sc-master"):
        return
    at_positions = (1.0, 0.5, 0.25)
    got = {}
    for i in range(3):  # each knob is somewhere else in every take, so that one wired to another output shows
        where = {name: at_positions[(i + j) % 3] for j, (name, _, _) in enumerate(knobs)}
        setup = [(path, where[name]) for name, path, _ in knobs]
        for song, at, lead in (("sc-master", 21.0, 6.0), ("sc-master-10", 30.0, 20.0)):
            off = knob_take(song, 0, setup, at, 1.0)
            on = knob_take(song, 1, setup, at, lead)
            for name, _, p in knobs:
                got[name, where[name], song] = (round(on[p] - off[p], 2), round(off[p], 2), round(on[p], 2))
    raw("auto-gain knobs", [[k[0], k[1], k[2], v] for k, v in sorted(got.items())])
    for name, path, p in knobs:
        turned = got[name, 1.0, "sc-master"][1] - got[name, 0.5, "sc-master"][1]
        if not turned > 5.0:
            row("Auto-Gain and the %s knob" % name, "half takes only %.1f dB off outputs %d/%d" % (turned, 2 * p + 1, 2 * p + 2), "a knob that turns this output", "NA")
            continue
        for song, what in (("sc-master", "a mastered song"), ("sc-master-10", "a song 10 dB quieter")):
            d = [got[name, v, song][0] for v in at_positions]
            ok = all(abs(x - d[0]) <= 0.5 for x in d) and (abs(d[0]) <= 0.5 if song == "sc-master" else 3.0 <= d[0] <= 9.3)
            judge("Auto-Gain makes the same difference wherever the %s knob is: %s" % (name, what), ok,
                  "louder with it on by %+.2f dB with the knob at its top, %+.2f at half, %+.2f at a quarter (the output without it: %.1f, %.1f, %.1f dB)"
                  % (tuple(d) + tuple(got[name, v, song][1] for v in at_positions)),
                  "%s, within 0.5 dB at all three" % ("0 dB" if song == "sc-master" else "+3 to +9 dB"))
    # a quick turn down and up with Auto-Gain on, on a steady tone
    load_song("sc-tone-10")
    setting("autoGain=1", 0.6)
    cue_on(1)
    for _, path, _ in knobs:
        mixer(path, 1.0)
    go_to(5)
    play_deck(1, True)
    time.sleep(20)

    def turn():
        time.sleep(2.0)
        for _, path, _ in knobs:
            mixer(path, 0.25)
        time.sleep(3.0)
        for _, path, _ in knobs:
            mixer(path, 1.0)
        time.sleep(3.0)

    x = record(9.0, during=turn)
    play_deck(1, False)
    for name, path, p in knobs:
        y = left(x, p)
        flat, env = plateaus(y)
        raw("auto-gain quick turn %s" % name, [round(v, 1) for v in env])
        ok = len(flat) == 3 and all(f[1] - f[0] <= 0.5 for f in flat) and abs(flat[2][2] - flat[0][2]) <= 0.5
        judge("Auto-Gain: a quick turn of the %s knob down and up makes no jump" % name, ok,
              "level from 0.2 s after each turn (lowest, highest, mean dB): before %s" % "; after it ".join(str(f) for f in flat),
              "three flat stretches (within 0.5 dB), the last as loud as the first")
    setting("autoGain=0", 0.5)
    for _, path, _ in knobs:
        mixer(path, 1.0)


# ---- Auto-Gain and Track Gain on Load ----

SONGS["sc-mixed"] = (96, lambda s: 0.7 * np.clip(2.0 * music(s, 4), -1, 1))  # as loud as a mastered song
SONGS["sc-mixed-10"] = (97, lambda s: 0.7 * 10 ** (-10 / 20) * np.clip(2.0 * music(s, 4), -1, 1))  # the same, 10 dB down


def song_level(name, lead, seconds=8.0, d=1, p=0):
    """(peak dB, rms dB) of what Main plays of this stretch of the song, after `lead` seconds of it."""
    load_song(name, d)
    go_to(10, d)
    play_deck(d, True)
    time.sleep(lead)
    x = record(seconds)
    play_deck(d, False)
    if p is None:
        return [(round(dbv(peak(pair(x, k))), 2), round(dbv(rms(pair(x, k))), 2)) for k in range(a.channels // 2)]
    y = pair(x, p)
    return round(dbv(peak(y)), 2), round(dbv(rms(y)), 2)


def case_localstreams():
    """Same cached files as the two streaming services. Put them on the stick with SFX_SONGS."""
    import hashlib
    values = {}
    for gain in ("off", "0"):
        setting("trackGain=" + gain)
        for name in ("plain", "deezer"):
            load_song("sc-low")
            path = "/media/STICK/music/" + name + ".flac"
            with open(a.root + path, "rb") as f:
                sha = hashlib.sha256(f.read()).hexdigest()
            js("(load(%s, 1), 1)" % json.dumps(path))
            loaded = until(lambda: (seconds_long(), tr(deck_path(1, "Track/SongAnalyzed"), field="state")),
                           lambda v: abs(v[0] - 24) < 0.1 and v[1], 45)
            if abs(loaded[0] - 24) > 0.1 or not loaded[1]:
                raise RuntimeError("no analysed 24 s FLAC on the deck")
            tr(deck_path(1, "Track/KeyLock"), False, "state")
            tr(deck_path(1, "Speed"), 0.5)
            time.sleep(3)
            x = play_from(2.4, 12.0)[:, :2].astype(float) / 2**31
            start = int(np.flatnonzero(np.abs(x[:, 0]) > 1e-5)[0]) + int(1.5 * SR)
            y = x[start:start + SR * 10]
            if len(y) != SR * 10:
                raise RuntimeError("incomplete playback")
            feed = None
            if gain != "off":
                with open(a.root + "/run/enginex/track-gain-applied", "rb") as f:
                    feed = struct.unpack("<IIIIfffI", f.read(32))
            values[gain, name] = rms(y)
            raw("local " + name, dict(sha256=sha, setting=gain, applied=feed, rms=dbv(rms(y)), peak=dbv(peak(y))))
            forget()
    off, on = [dbv(values[g, "plain"] / values[g, "deezer"]) for g in ("off", "0")]
    judge("Track Gain on Load: local copies of the streamed FLACs", abs(off - 10) <= 1 and abs(on) <= 1,
          "plain minus Deezer %.2f dB off, %.2f dB on" % (off, on), "10 dB apart off, within 1 dB on")


def case_gain():
    """Track Gain on Load. The hook puts it in only when the setting is on as Engine starts (sound-check.sh starts Engine with track_gain=0)."""
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off")
    if "Track Gain on Load installed" not in engine_log() and "Track Gain on Load is Off: not installed" in engine_log():
        row("Track Gain on Load", "Engine was started with it off, and then the hook is not in", "SFX_SETTINGS='track_gain=0\\n'", "NA")
        return
    if not plays("Track Gain on Load", song="sc-mixed"):
        return
    base = {n: song_level(n, 2.0, 4.0) for n in ("sc-mixed", "sc-mixed-10")}
    apart_off = base["sc-mixed"][1] - base["sc-mixed-10"][1]
    # Track Gain on Load: each song is loaded anew with it on, and played once stream-sync has said how loud it is.
    feed = a.root + "/run/enginex/track-gain-applied"

    def applied():
        try:
            b = open(feed, "rb").read()
        except OSError:
            return []
        return [struct.unpack("<IIIIfffI", b[i:i + 32]) for i in range(0, len(b) - 31, 32)]

    def fresh_level(name):
        load_song("sc-low", 1)  # another song first, so that the next load is a new one
        time.sleep(1.0)
        load_song(name, 1)
        ok = until(applied, lambda r: r and r[0][1] & 1, 40, 0.5)
        time.sleep(3.0)
        level = song_level(name, 2.0, 4.0)
        return level, (round(ok[0][4], 2), round(ok[0][5], 2)) if ok else None

    setting("trackGain=0", 2.0)
    tg = {n: fresh_level(n) for n in ("sc-mixed", "sc-mixed-10")}
    setting("trackGain=off", 2.0)
    off_again = song_level("sc-mixed-10", 2.0, 4.0)
    six = None
    if not SHORT:
        setting("trackGain=-6", 2.0)
        six = fresh_level("sc-mixed")
        setting("trackGain=off", 2.0)
    raw("track gain: ((peak, rms) dB, (applied dB, LUFS)) at 0; off again; -6", {"at 0": tg, "off again": off_again, "at -6": six})
    if B in ("JP11", "RMZ2"):
        # Repeat the load race five times. posted_ns is the monotonic time at
        # which the loudness result reached the Track Gain feed. A positive
        # analysis_to_load means the result was already known at LOAD. A
        # negative value means this load used the estimate first.
        def feed_first():
            try:
                b = open(a.root + "/run/enginex/track-gain", "rb").read(32)
                return struct.unpack("<IIIIffQ", b)
            except (OSError, struct.error):
                return None
        repeated = []
        for n in range(5):
            load_song("sc-low", 1)
            time.sleep(0.5)
            before = feed_first()
            request_ns = time.monotonic_ns()
            load_song("sc-mixed", 1)
            loaded_ns = time.monotonic_ns()
            after = feed_first()
            post_ns = after[6] if after else 0
            repeated.append({
                "load": n + 1,
                "feed_serial_before": before[3] if before else None,
                "feed_serial_after": after[3] if after else None,
                "analysis_to_LOAD_s": round((request_ns - post_ns) / 1e9, 3) if post_ns else None,
                "LOAD_to_feed_s": round((post_ns - request_ns) / 1e9, 3) if post_ns else None,
                "load_call_s": round((loaded_ns - request_ns) / 1e9, 3),
            })
        raw("track gain: five fresh loads, analysis end to LOAD", repeated)
    apart_tg = tg["sc-mixed"][0][1] - tg["sc-mixed-10"][0][1]
    moved = [tg[n][0][1] - base[n][1] for n in tg]
    if max(abs(m) for m in moved) < 0.5:
        row("Track Gain on Load: two local songs 10 dB apart", "no gain was heard: %s" % tg, "the level changes when it is on", "FAIL")
    else:
        judge("Track Gain on Load: two local songs 10 dB apart come out equally loud", abs(apart_tg) <= 1.0,
              "%.2f dB apart (off: %.1f); gains heard %+.1f and %+.1f dB, the hook said %s and %s" % (apart_tg, apart_off, moved[0], moved[1], tg["sc-mixed"][1], tg["sc-mixed-10"][1]),
              "within 1 dB of each other")
        if six:
            judge("Track Gain on Load: -6 is 6 dB under 0", abs((tg["sc-mixed"][0][1] - six[0][1]) - 6) <= 0.5, "%.2f dB" % (tg["sc-mixed"][0][1] - six[0][1]), "6 dB")
        judge("Track Gain on Load: off again, the level is the song's own", abs(off_again[1] - base["sc-mixed-10"][1]) <= 0.3, "%.2f dB against %.2f" % (off_again[1], base["sc-mixed-10"][1]), "as before")


# ---- Track Gain switched on while Engine runs ----

def case_tglive():
    """Engine was started with Track Gain off: the hook is not in, and switching it on does nothing until Engine starts again. The screen and the Web
    Console have to say so."""
    ui_state = json.load(urllib.request.urlopen("http://127.0.0.1:8080/v1/enginex/ui", timeout=10))
    hook = "Track Gain on Load is Off: not installed" in engine_log()
    judge("Track Gain started off: the service knows the hook is not in (trackGainLive)", hook and ui_state.get("trackGainLive") is False,
          "hook says not installed: %s; trackGainLive %s" % (hook, ui_state.get("trackGainLive")), "false")
    until(lambda: js("openPlayback()"), lambda v: v == 1, 30, 1)
    found = js("(function(){const e=find(o=>o.text==='Track Gain on Load'&&typeof o.selected==='function');if(!e.length)return 0;e[0].selected(3);return e.length})()")
    time.sleep(1.5)
    asks = js("texts().map(t=>t[0]).filter(t=>t.indexOf('Restart Engine')>=0)")
    judge("Track Gain switched on on the screen: it asks to restart Engine", bool(found) and bool(asks), "row found: %s; on the screen: %s" % (found, asks), "a question that names the restart")
    js("(tr('/GUI/CloseDialogs').state = true, 1)")
    js("(PlanckGUI.views.controlCenter.close(), 1)")
    page = urllib.request.urlopen("http://127.0.0.1:8080/", timeout=10).read().decode("utf-8", "replace")
    row("Track Gain switched on in the Web Console", "the page asks to restart when trackGainLive is false (its code: %s)" % ("confirm(t('restartAsk')" in page),
        "read in the served page, not clicked", "INFO")


# ---- the Color FX on the filter knob ----

CFX_STYLES = ("spiral", "pitch_echo", "slip_roll", "dub_echo", "space", "filter", "jet", "crush", "echo", "noise", "pitch", "reverb", "sweep", "gate_comp", "auto_tune",
              "low_cut_echo", "mobius_saw")
SWEEP = {"filter": 1, "wash": 2, "echo": 3, "noise": 5, "reverb": 6}  # Engine's number of each Sweep FX button
MOVE_STYLES = ("off", "slip_roll", "dub_echo", "echo", "low_cut_echo", "reverb", "space")


def beat_loop(seconds, sr=44100):
    """The same half second again and again (120 BPM): a kick, hats and a chord, one tone of it 46 cents out of tune (452 Hz, for Auto Tune), then 0.15 s
    of near silence (for a gate). Every tone is a whole number of 2 Hz: every half second of it, wherever it begins, has the same spectrum and the same
    levels, so that two takes are compared without knowing where in the song they were made."""
    n = sr // 2
    t = np.arange(n) / sr
    live = np.clip((0.35 - t) / 0.01, 0, 1) * np.clip(t / 0.002, 0, 1)
    x = 0.45 * np.sin(2 * np.pi * (52 * t + 60 / 28 * (1 - np.exp(-28 * t)))) * np.exp(-14 * t)
    for k, (hz, level) in enumerate(((220, 0.03), (330, 0.03), (452, 0.12), (880, 0.03), (1320, 0.03), (2600, 0.03), (5200, 0.03), (9000, 0.02))):
        x += level * np.sin(2 * np.pi * hz * t + 1.3 * k) * live
    rng = np.random.default_rng(11)
    for at, level in ((n // 4, 0.10), (n // 2, 0.14)):
        m = int(0.04 * sr)
        x[at:at + m] += level * np.diff(rng.standard_normal(m), prepend=0) * np.exp(-np.arange(m) / (0.008 * sr))
    x += 0.0003 * rng.standard_normal(n)
    return np.tile(x, int(seconds * 2))


SONGS["sc-loop"] = (102, lambda s: beat_loop(s))
BANDS = [50 * 2 ** (k / 3) for k in range(27)]  # third octaves, 50 Hz to 20 kHz


def spec(x):
    """One round of the loop (half a second): its spectrum, its level, the level of each third octave and its 10 ms levels in order of loudness."""
    y = pair(x, 0)[:SR // 2, 0]
    s = np.abs(np.fft.rfft(y))
    f = np.fft.rfftfreq(len(y), 1 / SR)
    power = s ** 2
    total = power.sum() + 1e-20
    bands = np.array([10 * np.log10(power[(f >= lo) & (f < lo * 2 ** (1 / 3))].sum() / total + 1e-4) for lo in BANDS])
    n = SR // 100
    env = np.sort(20 * np.log10(np.sqrt((y[:len(y) // n * n].reshape(-1, n) ** 2).mean(axis=1)) + 3e-4))
    return s, rms(y), bands, env


def tone_frequency(x, target=452.0):
    """Dominant frequency of the isolated Auto Tune tone, by parabolic interpolation around the FFT peak."""
    y = left(x, 0)
    skip = int(0.4 * SR)
    y = y[skip:skip + int(1.0 * SR)]
    if len(y) < int(0.5 * SR):
        raise RuntimeError("short frequency take")
    w = np.hanning(len(y))
    s = np.abs(np.fft.rfft(y * w)) * 2 / w.sum()
    f = np.fft.rfftfreq(len(y), 1 / SR)
    band = np.flatnonzero((f >= target - 90.0) & (f <= target + 90.0))
    k = int(band[np.argmax(s[band])])
    if 0 < k < len(s) - 1:
        den = s[k - 1] - 2 * s[k] + s[k + 1]
        d = 0.5 * (s[k - 1] - s[k + 1]) / den if abs(den) > 1e-12 else 0.0
        d = float(np.clip(d, -1.0, 1.0))
    else:
        d = 0.0
    coarse = float((k + d) * SR / len(y))
    return round(coarse, 3)


def differs(a_, b_):
    """How far two takes are apart: (share of the spectrum, 0 the same and 1 nothing in common; the third octave that moved most, dB; the 10 ms levels, dB on
    the mean). 1 or more: heard as another sound (a tenth of the spectrum, 3 dB in a third octave, 1.5 dB in the levels)."""
    u, v = a_[0], b_[0]
    share = float(np.abs(u - v).sum() / max((u + v).sum(), 1e-9))
    band = float(np.abs(a_[2] - b_[2]).max())
    env = float(np.abs(a_[3] - b_[3]).mean())
    return max(share / 0.05, band / 2.0, env / 1.0), (round(share, 3), round(band, 1), round(env, 1))


def apart(a_, b_):
    return differs(a_, b_)[0]


def knob(v, d=1):
    mixer("Channel%d/SweepFx/Value" % d, v)


def case_colorfx():
    if B in PLAYERS:
        return
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off&colorFxSlot=all&pioneerFx=off")
    avail = js("[!!root.scColorFxAvailable, root.scCfxTypeIds]")
    raw("color fx: offered, sweep buttons", avail)
    if not avail[0]:
        row("Color FX", "the screen offers none on this unit", "Color FX offered", "FAIL")
        return
    types = avail[1]
    if not plays("Color FX", song="sc-loop"):
        return
    go_to(10)
    play_deck(1)
    mixer("Channel1/SweepFx/Type", SWEEP["filter"], "unnormalized")
    knob(0.5)
    time.sleep(1.5)

    def take():
        at = position(1)
        if at > 0.6:  # seventeen styles take longer than the song: back to its start, which sounds as every other second of it
            go_to(5)
            time.sleep(0.6)
        before = position(1)
        x = record(0.5)
        if position(1) <= before:
            raise RuntimeError("the deck does not play: its position stands at %.3f" % before)
        return spec(x)
    dry, dry2 = take(), take()
    floor = apart(dry, dry2)
    styles = ("filter", "dub_echo", "crush", "noise") if SHORT else CFX_STYLES
    got, table = {}, {}
    for style in styles:
        setting("pioneerFx=%s" % style, 0.5)
        one = {}
        for side, v in (("right", 0.85), ("left", 0.15)):
            knob(v)
            time.sleep(0.6)
            one[side] = take()
            knob(0.5)
            time.sleep(0.15)
        # Let an echo from the previous side die before judging the middle.
        time.sleep(3.0)
        one["middle"] = take()
        got[style] = one
        table[style] = {k: [round(apart(v, dry), 2), round(dbv(v[1] / dry[1]), 1)] + list(differs(v, dry)[1]) for k, v in one.items()}
    raw("color fx: (apart from dry [1 = another sound], level dB, spectrum share, third octave dB, levels dB) right, left, middle; two dry takes are %.3f apart" % floor, table)
    many = "%d styles%s" % (len(styles), " (short run: not all 17)" if SHORT else "")
    near = sorted((round(apart(got[p]["right"], got[q]["right"]) + apart(got[p]["left"], got[q]["left"]), 3) / 2, p, q)
                  for i, p in enumerate(styles) for q in styles[i + 1:])
    raw("color fx: the most alike pairs of styles (mean of both sides)", near[:6])
    judge("Color FX: %s differ from each other" % many, near[0][0] >= 1, "the two most alike: %s and %s, %.1f apart" % (near[0][1], near[0][2], near[0][0]), "1 or more")
    back = {s_: table[s_]["middle"] for s_ in styles}
    worst = max(styles, key=lambda s_: back[s_][0])
    judge("Color FX: in the middle the sound is dry again (%s)" % many, all(v[0] < 1 and abs(v[1]) <= 0.3 for v in back.values()),
          "furthest from dry: %s, %.2f apart, %+.1f dB" % (worst, back[worst][0], back[worst][1]), "under 1 (the same sound)")
    # one style for each Sweep FX button
    want = dict(zip(("filter", "wash", "echo", "noise", "reverb"), ("crush", "filter", "dub_echo", "noise", "crush") if SHORT else ("crush", "sweep", "gate_comp", "noise", "pitch")))
    setting("colorFxSlot=per_sweep&" + "&".join("pioneerFx%s=%s" % (t.capitalize(), want[t]) for t in types), 1.8)
    hits = {}
    for t in types:
        mixer("Channel1/SweepFx/Type", SWEEP[t], "unnormalized")
        knob(0.85)
        time.sleep(1.1)
        now = take()
        knob(0.5)
        time.sleep(0.3)
        best = min(styles, key=lambda s_: apart(now, got[s_]["right"]))
        hits[t] = (want[t], best, round(apart(now, got[want[t]]["right"]), 3))
    raw("color fx: per button (assigned, nearest heard, distance to assigned)", hits)
    judge("Color FX: a style of its own on each Sweep FX button (%s)" % ", ".join(types), all(v[0] == v[1] for v in hits.values()),
          ", ".join("%s button plays %s (nearest %s)" % (t, v[0], v[1]) for t, v in hits.items()), "each button its style")
    setting("colorFxSlot=all&pioneerFx=off", 1.0)
    mixer("Channel1/SweepFx/Type", SWEEP["filter"], "unnormalized")
    measure_moves(styles)
    # A drum loop is a valid dry outcome for a pitch tracker. Require the isolated-note test on both sides instead.
    loop_styles = [s_ for s_ in styles if s_ != "auto_tune"]
    same_as_dry = sorted(s_ + " " + side for s_ in loop_styles for side in ("right", "left") if table[s_][side][0] < 1)
    if "auto_tune" in styles and not case_autotune():
        same_as_dry.append("auto_tune (isolated note)")
    judge("Color FX: %s heard on both sides of the knob" % many, not same_as_dry,
          "loop apart from dry: right %.2f to %.2f, left %.2f to %.2f (dry against dry %.3f), like dry: %s" % (
              min(table[s_]["right"][0] for s_ in loop_styles), max(table[s_]["right"][0] for s_ in loop_styles),
              min(table[s_]["left"][0] for s_ in loop_styles), max(table[s_]["left"][0] for s_ in loop_styles), floor, same_as_dry or "none"),
          "each loop distance at least 1, Auto Tune judged by frequency when present")
    row("Color FX Engine: Classic or New", "there is no such choice any more (color_fx_engine= is ignored; one list of 17 styles)", "told in the old release note only", "NA")


def case_moves():
    """The same turns on a single continuous 420 Hz input, without the earlier music or echoes."""
    mixer("Channel1/SweepFx/Type", SWEEP["filter"], "unnormalized")
    knob(0.5)
    if plays("Color FX moves", song="sc-low"):
        for steps in (1, 10):
            measure_moves(MOVE_STYLES, steps, check_steps=True)


def move_samples(x, marks, style, steps):
    """Keep the steepest edge of each turn relative to the dry tone, with enough samples to see its shape."""
    dry = x[:int(0.15 * SR)]
    if len(marks) != 2 or peak(dry) < 0.001:
        raise RuntimeError("missing knob turn or dry reference for " + style)
    out = {"rate": SR, "steps": steps, "dry_peak": peak(dry), "dry_step": peak(np.diff(dry)), "dry_hz": round(frequency(dry, 420)[0], 2)}
    for name, mark in zip(("out", "back"), marks):
        lo = max(20, mark - int(0.03 * SR))
        window = x[lo:mark + int(0.38 * SR)]
        i = lo + int(np.abs(np.diff(window)).argmax())
        step = float(abs(x[i + 1] - x[i]))
        out[name] = {"mark": mark, "frame": i, "step": step, "step_dBFS": round(dbv(step), 2),
                     "step_vs_dry_peak_dB": round(dbv(step / peak(dry)), 2),
                     "samples": x[i - 19:i + 21].round(8).tolist()}
    raw("color fx: %s move samples" % style, out)
    return max(out[k]["step"] for k in ("out", "back")) / max(out["dry_step"], 1e-12)


def measure_moves(styles, steps=1, check_steps=False):
    load_song("sc-low")
    go_to(5)
    play_deck(1)
    time.sleep(1.0)
    clicked, table = [], {}
    for style in styles:
        setting("pioneerFx=%s" % style, 0.5)

        marks = []

        def turns():
            start = frames()
            for t, end in ((0.3, 0.85), (1.0, 0.5)):
                for i in range(steps):
                    at = start + int(SR * (t + i * 0.02))
                    until(frames, lambda f: f >= at, 5, 0.002)
                    if i == 0:
                        marks.append(frames() - start)
                    delta = 0.35 * (i + 1) / steps
                    knob(0.5 + delta if end == 0.85 else 0.85 - delta)
        x = pair(record(1.8, turns), 0)[:, 0]
        n = SR // 200
        y = x[:len(x) // n * n].reshape(-1, n) * np.hanning(n)
        hf = np.abs(np.fft.rfft(y, axis=1))[:, int(9000 * n / SR) + 1:].max(axis=1) / (n / 4)
        stands = hf[int(0.65 / 0.005):int(0.9 / 0.005)]  # the effect stands
        moments = np.concatenate([hf[int(0.2 / 0.005):int(0.55 / 0.005)], hf[int(0.95 / 0.005):int(1.4 / 0.005)]])
        table[style] = [round(dbv(moments.max()), 1), round(dbv(stands.max()), 1), round(dbv(hf[:30].max()), 1)]
        edge = move_samples(x, marks, style, steps) if style in MOVE_STYLES else 0
        # A single discontinuity at the edge of a Hann window can vanish from the high-band test.
        table[style].append(round(edge, 2))
        if check_steps:
            label = "official filter" if style == "off" else style
            judge("Color FX: %s, %s" % (label, "one jump" if steps == 1 else "ten steps"),
                  edge <= 1.5, "largest step %.3f times dry" % edge, "at most 1.5 times the dry step")
        if edge > 10 ** (10 / 20) or moments.max() > max(3 * stands.max(), 3 * hf[:30].max(), 0.001):
            clicked.append(style)
    raw("color fx: above 9 kHz in dB (moves, standing, dry), peak step / dry step", table)
    feature = "Color FX: no click as an effect starts and ends" + (" (ten steps)" if steps > 1 else "")
    judge(feature, not clicked, "excessive step or high band at a move: %s, loudest high band %.1f dB" % (
        clicked or "none", max(v[0] for v in table.values())), "none")
    setting("pioneerFx=off", 0.8)
    play_deck(1, False)


def case_autotune():
    """A pitch tracker needs a voiced note. Also collect the processors seen in the optional diagnostic build."""
    trace_processors = os.environ.get("SC_CFX_TRACE") == "1"
    mixer("Channel1/SweepFx/Type", SWEEP["filter"], "unnormalized")
    knob(0.5)
    if not plays("Auto Tune tone", song="sc-452"):
        return
    go_to(10)
    play_deck(1)

    def take(v):
        if position(1) > 0.75:
            go_to(5)
        knob(v)
        time.sleep(1.2)
        begin = len(engine_log()) if trace_processors else 0
        x = record(1.6)
        seen = []
        log_lines = engine_log()[begin:].splitlines() if trace_processors else ()
        for line in log_lines:
            if "SOUNDCHECK style=" in line:
                items = dict(part.split("=") for part in line.split("SOUNDCHECK ")[1].split()[:4])
                seen.append([int(items["style"]), float(items["knob"]), int(items["dsp"]), int(items["blocks"])])
        return dict(knob=mixer("Channel1/SweepFx/Value"), hz=tone_frequency(x),
                    rms=round(dbv(rms(left(x))), 2), trace=seen)

    dry = take(0.5)
    setting("pioneerFx=auto_tune", 0.7)
    levels = [take(v) for v in (0.375, 0.25, 0.0, 0.5, 0.625, 0.75, 1.0)]
    raw("Auto Tune: 452 Hz, quarter/half/full left, center, quarter/half/full right", dict(dry=dry, takes=levels))
    freq = [t["hz"] for t in levels]

    def correct(q, h, full):
        return abs(full - 440) < 1 and full <= h + 0.1 and h <= q + 0.1 and q < dry["hz"]

    corrected = judge(
        "Auto Tune: an isolated 452 Hz note goes to A4 on both sides",
        abs(dry["hz"] - 452) < 0.2 and abs(freq[3] - 452) < 0.2 and correct(*freq[:3]) and correct(*freq[4:])
        and min(t["rms"] for t in levels + [dry]) > -80,
        "dry %.3f Hz, left %s, center %.3f, right %s" % (dry["hz"], freq[:3], freq[3], freq[4:]),
        "452 at center, correction grows to 440 Hz on each side")
    if trace_processors:
        # Match the advertised names to the hook's style number and the processor which actually processed audio.
        # The diagnostic worker reports active classic modes directly, and the new processor's vtable ID plus 100.
        menu = ("off", "spiral", "pitch_echo", "slip_roll", "dub_echo", "space", "jet", "filter", "crush",
                "echo", "noise", "pitch", "reverb", "sweep", "gate_comp", "auto_tune", "low_cut_echo", "mobius_saw")
        processors = ("filter", "crush", "echo", "dub_echo", "noise", "pitch", "reverb", "space", "sweep",
                      "jet", "gate_comp", "auto_tune", "low_cut_echo", "mobius_saw")

        def matched(style, t):
            sid = menu.index(style)
            dsp = sid if sid <= 3 else 100 + processors.index(style)
            return any(i == sid and abs(k - t["knob"]) < 0.005 and
                       (abs(k - 0.5) < 0.005 or (p == dsp and blocks > 0)) for i, k, p, blocks in t["trace"])

        heard = {"auto_tune": levels}
        for style in CFX_STYLES:
            if style == "auto_tune":
                continue
            setting("pioneerFx=" + style, 0.6)
            heard[style] = [take(0.85)]
        raw("Color FX: traces [selected style, knob, processor, blocks] during each take", heard)
        wrong = [s for s in heard if not all(matched(s, t) for t in heard[s])]
        judge("Color FX: each of the 17 requested styles processes audio", not wrong,
              "%d of 17 matched, missing or wrong %s" % (len(heard) - len(wrong), wrong or "none"), "all 17")
    setting("pioneerFx=off", 0.5)
    knob(0.5)
    play_deck(1, False)
    return corrected


# ---- the Beat FX unit ----

def fx_unit():
    """(index of the list's controller, the unit's properties, what puts deck 1 on it)."""
    if js("Config.audio.fx.sendEffectSlots") > 0:
        return 0, ["/Engine/Mixer/DJFxUnit1/"], "/Engine/Mixer/Channel1/FxSlot1"
    return 2, ["/Engine/Mixer/%s/DJFx/" % c for c in ("Channel1", "Channel2", "Channel3", "Channel4", "Main")], "/Engine/Mixer/Channel1/DJFx/Assigned"


def fx_set(name, value, field="value"):
    for p in fx_unit()[1]:
        if has(p + name):
            tr(p + name, value, field)


def fx_choose(name):
    """As the list on the screen does it; False when the list has no such effect."""
    i, paths, assign = fx_unit()
    if has(assign):
        tr(assign, True, "state")
    k = js("(function(){const c=root.scFxControllers&&root.scFxControllers[%d];if(!c)return -2;const k=c.scFxNames.indexOf(%s);if(k<0)return -1;c.scFxCommit(k,false);return k})()" % (i, json.dumps(name)))
    if k == -2:  # no list of ours: Engine's own property
        fx_set("Type", name, "string")
        time.sleep(0.6)
        return tr(paths[0] + "Type", field="string") == name
    if k < 0:
        return False
    until(lambda: js("root.scFxControllers[%d].scFxBusy" % i), lambda v: not v, 6)
    time.sleep(0.7)
    return True


def fx_on(mix):
    fx_set("Active", True, "state")
    time.sleep(0.2)
    fx_set("Mix", mix)


def fx_off():
    fx_set("Active", False, "state")
    fx_set("Mix", 0.0)


PX = ("Spiral", "Pitch Echo", "Slip Roll", "Dub Echo", "Space", "Jet Flanger")


def chirp_at(sr):
    t = np.arange(int(0.004 * sr)) / sr
    return np.sin(2 * np.pi * (2000 * t + 600000 * t ** 2)) * np.hanning(len(t))


def clicks_song(seconds, sr=44100):
    x = np.zeros(int(seconds * sr))
    c = chirp_at(sr)
    for k in range(1, int(seconds / 2)):
        x[k * 2 * sr:k * 2 * sr + len(c)] += 0.5 * c
    return x


SONGS["sc-clicks"] = (104, lambda s: clicks_song(s))


def echoes(x, sr=None):
    """For the first click of a take: what comes back within 1.3 s, as (ms after the click, energy against the click's). By the energy, not the shape:
    a pitch-shifting echo does not come back as the same sound."""
    sr = sr or SR
    y = pair(x, 0)[:, 0]
    n = int(0.004 * sr)
    e = np.convolve(y ** 2, np.ones(n), "same")
    if e.max() < 1e-6:
        return []
    start = int(np.flatnonzero(e > e.max() / 2)[0])
    first = start + int(np.argmax(e[start:start + 2 * n]))
    out, i = [], first + int(0.02 * sr)
    end = min(len(e), first + int(1.3 * sr))
    while i < end and len(out) < 8:
        if e[i] > e[first] * 0.005:
            k = i + int(np.argmax(e[i:i + 3 * n]))
            out.append((round((k - first) / sr * 1000, 1), round(float(e[k] / e[first]), 4)))
            i = k + 3 * n
        else:
            i += n // 4
    return out


def centre(found, near_ms, span=110.0):
    """The first repeat as the ear takes it: the energy's centre of what came back within `span` ms before and after."""
    group = [(t, v) for t, v in found if near_ms - span <= t <= near_ms + span / 3]
    return round(sum(t * v for t, v in group) / sum(v for _, v in group), 1) if group else None


def case_px():
    if B not in PX_BOARDS:
        return
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off&pioneerFx=off&fxTimeMode=beats")
    if not plays("PX effects", song="sc-loop"):
        return
    names = js("(function(){const c=root.scFxControllers&&root.scFxControllers[%d];return c?c.scFxNames:null})()" % fx_unit()[0])
    if not names or "Spiral (PX)" not in names:
        row("PX effects in the Beat FX list", "the list has none: %s" % (names and names[-8:]), "six PX effects", "FAIL")
        return
    go_to(10)
    play_deck(1)
    fx_off()
    time.sleep(1.0)
    dry = spec(record(1.0))
    got, table = {}, {}
    names_ = ("Spiral", "Dub Echo", "Space") if SHORT else PX
    for name in names_:
        fx_off()
        time.sleep(0.6)
        if not fx_choose(name + " (PX)"):
            table[name] = "not in the list"
            continue
        fx_on(0.75)
        time.sleep(1.6)
        got[name] = spec(record(1.0))
        table[name] = [round(apart(got[name], dry), 2), round(dbv(got[name][1] / dry[1]), 1)]
    fx_off()
    time.sleep(2.0)
    after = spec(record(1.0))
    near = sorted((round(apart(got[p], got[q]), 2), p, q) for i, p in enumerate(got) for q in list(got)[i + 1:])
    raw("px: (apart from dry [1 = another sound], level dB); after; the most alike", {"table": table, "after": [round(apart(after, dry), 2)], "alike": near[:4]})
    like_dry = [n for n in names_ if n not in got or table[n][0] < 1]
    many = "%d of the six%s" % (len(names_), " (short run)" if SHORT else "")
    judge("PX effects: %s heard" % many, not like_dry, "apart from dry: %s; dry again after: %.2f" % (", ".join("%s %s" % (n, table[n][0] if n in got else "-") for n in names_), apart(after, dry)), "1 or more (1: another sound)")
    judge("PX effects: %s differ from each other" % many, len(got) == len(names_) and near[0][0] >= 1, "the two most alike: %s" % (list(near[0]) if near else "-"), "1 or more")
    # PX Delay in milliseconds: a click, and where its echo comes
    load_song("sc-clicks")
    for ms in (500,) if SHORT else (500, 700):
        setting("fxTimeMode=ms&fxTimeMs=%d" % ms, 1.5)
        heard = {}
        for name in ("Spiral", "Pitch Echo", "Dub Echo"):
            fx_off()
            play_deck(1, False)
            time.sleep(1.2)
            if not fx_choose(name + " (PX)"):
                heard[name] = "not in the list"
                continue
            go_to(9.2)
            fx_on(0.5)
            time.sleep(0.8)
            tr(deck_path(1, "Play"), True, "state")
            heard[name] = echoes(record(2.6))
        raw("px delay %d ms: (ms after the click, energy against it)" % ms, heard)
        at = {n: centre(v, ms) if isinstance(v, list) else None for n, v in heard.items()}
        for name, v in at.items():
            judge("PX Delay Time %d ms: %s's echo comes then" % (ms, name), v is not None and abs(v - ms) <= 10,
                  "%s; all that came back (ms, energy): %s" % ("centre of the first repeat %.1f ms" % v if v is not None else "no echo found near it", heard[name][:4]), "%d ms (+-10)" % ms)
    setting("fxTimeMode=beats", 1.0)
    fx_off()
    play_deck(1, False)


# ---- tails: Reverb Off Tail, a held Reverb, Fader Echo ----

def burst_song(seconds, sr=44100):
    x = np.zeros(int(seconds * sr))
    noise = np.random.default_rng(5).standard_normal(int(0.2 * sr))
    x[5 * sr:5 * sr + len(noise)] = 0.12 * noise * np.hanning(len(noise))
    return x


SONGS["sc-burst"] = (106, lambda s: burst_song(s))


def envelope_db(x, step=0.02):
    y = pair(x, 0)[:, 0]
    n = int(step * SR)
    return 20 * np.log10(np.sqrt((y[:len(y) // n * n].reshape(-1, n) ** 2).mean(axis=1)) + 1e-9)


def tail_after(x, drop=30.0):
    """Seconds from the burst's end until the sound stays `drop` dB below what it was 0.3 s after it."""
    e = envelope_db(x)
    live = np.flatnonzero(e > e.max() - 6)
    if not len(live):
        return None
    start = live[0] + int(0.5 / 0.02)
    ref = e[start:start + 10].mean()
    over = np.flatnonzero(e[start:] > ref - drop)
    return round((over[-1] + 1) * 0.02, 2) if len(over) else 0.0


def case_tails():
    if B in PLAYERS:
        return
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off&pioneerFx=off&reverbOffTail=off")
    if B in REVERB_BOARDS:
        tails_reverb()
    if B in FADER_ECHO_BOARDS:
        tails_fader()
    play_deck(1, False)


def tails_reverb():
    if not plays("Reverb", song="sc-loop"):
        return
    fx_off()
    if not fx_choose("Reverb"):
        row("Reverb", "no Reverb in the Beat FX list", "a Reverb", "NA")
        return
    load_song("sc-burst")

    def one(off_after=True, seconds=10.0):
        play_deck(1, False)
        fx_off()
        time.sleep(2.5)
        go_to(4.2)
        fx_set("Parameter", 1.0)
        fx_on(0.6)
        time.sleep(0.8)

        def go():
            tr(deck_path(1, "Play"), True, "state")
            if off_after:
                def later():
                    time.sleep(1.3)  # the burst is at 0.8 s of the take
                    fx_set("Active", False, "state")
                threading.Thread(target=later).start()
        return record(seconds, go)
    got = {}
    for mode in ("off", "8-12s") if SHORT else ("off", "5-8s", "8-12s", "follow"):
        setting("reverbOffTail=%s" % mode, 1.5)
        x = one()
        got[mode] = (tail_after(x), round(dbv(peak(pair(x, 0))), 1))
    if SHORT:
        raw("reverb: seconds until 30 dB down after the effect goes off, by Reverb Off Tail; peak dB", got)
        t = {k: v[0] for k, v in got.items()}
        judge("Reverb Off Tail: 8-12 s rings longer than Off (short run: not the other two choices)", None not in t.values() and t["off"] + 2.0 < t["8-12s"],
              "30 dB down after: Off %s s, 8-12 s %s s" % (t["off"], t["8-12s"]), "Off < 8-12 s")
        setting("reverbOffTail=off", 0.5)
        fx_off()
        return
    setting("reverbOffTail=off", 1.0)
    on = one(off_after=False, seconds=11.0)
    got["left on"] = (tail_after(on), round(dbv(peak(pair(on, 0))), 1))
    raw("reverb: seconds until 30 dB down after the effect goes off, by Reverb Off Tail; peak dB", got)
    t = {k: v[0] for k, v in got.items()}
    judge("Reverb Off Tail: the tail after the effect goes off is as long as chosen", None not in t.values() and t["off"] + 0.8 < t["5-8s"] < t["8-12s"] - 0.8 and t["follow"] > t["5-8s"],
          "30 dB down after: Off %s s, 5-8 s %s s, 8-12 s %s s, Follow Knob (knob at top) %s s" % (t["off"], t["5-8s"], t["8-12s"], t["follow"]),
          "Off < 5-8 s < 8-12 s; 30 dB is half a reverberation time: about 2.5 / 3-4 / 4-6 s")
    # held at the top over music for a minute
    load_song("sc-mixed")
    go_to(2)
    fx_off()
    play_deck(1)
    time.sleep(1.0)
    dry = record(3.0)
    fx_set("Parameter", 1.0)
    fx_on(0.6)
    time.sleep(0.5)
    levels = []
    forget()
    for k in range(12):
        x = record(5.0)
        levels.append((round(dbv(rms(pair(x, 0))), 2), round(peak(pair(x, 0)), 3), int((np.abs(pair(x, 0)) >= 0.999).sum())))
        forget()
    fx_off()
    raw("reverb held 60 s: per 5 s (rms dB, peak, samples at full scale); dry rms", {"held": levels, "dry": round(dbv(rms(pair(dry, 0))), 2)})
    rise = levels[-1][0] - levels[1][0]
    judge("Held Reverb does not build up (60 s at the top of the knob)", rise <= 1.0 and max(v[0] for v in levels) - levels[1][0] <= 1.5 and sum(v[2] for v in levels) == 0,
          "rms %+.1f dB from 10 s to 60 s, highest 5 s %+.1f dB over the second, peak %.3f, %d samples at full scale (dry %.1f dB, held %.1f dB)" % (
              rise, max(v[0] for v in levels) - levels[1][0], max(v[1] for v in levels), sum(v[2] for v in levels), dbv(rms(pair(dry, 0))), levels[-1][0]),
          "within 1 dB, nothing at full scale")


def fader_echo(on):
    js("(function(){const v=PlanckGUI.views.transitionFx;root.scUpfaderEcho=%s;if(v){root.scSetTransitionFx(v,%s,true)};root.scCall('upfaderEcho=%d');return 1})()" % (
        "true" if on else "false", "true" if on else "false", on))
    time.sleep(1.5)


def tails_fader():
    load_song("sc-mixed")
    if not js("!!PlanckGUI.views.transitionFx"):
        row("Fader Echo", "Engine has no transition effect here", "Fader Echo", "FAIL")
        return
    got = {}
    for n, on in enumerate((False, True) if SHORT else (False, True, False)):
        fader_echo(on)
        mixer("Channel1/Volume/Level", 1.0)
        go_to(8)
        play_deck(1)
        time.sleep(2.5)

        def pull():
            def later():
                time.sleep(1.0)
                mixer("Channel1/Volume/Level", 0.0)
            threading.Thread(target=later).start()
        x = record(4.0, pull)
        e = envelope_db(x, 0.1)
        before, after = float(e[2:8].mean()), [round(float(v), 1) for v in (e[14:19].mean(), e[22:27].mean(), e[32:38].mean())]
        got["%d %s" % (n, "on" if on else "off")] = {"before dB": round(before, 1), "0.4, 1.2, 2.2 s after the pull, dB against before": [round(v - before, 1) for v in after]}
        play_deck(1, False)
        time.sleep(1.5)
    fader_echo(False)
    mixer("Channel1/Volume/Level", 1.0)
    raw("fader echo", got)
    k = "0.4, 1.2, 2.2 s after the pull, dB against before"
    off, on, off2 = got["0 off"][k], got["1 on"][k], got.get("2 off", got["0 off"])[k]
    judge("Fader Echo: pulling the fader down leaves an echo, and only with it on", off[0] < -50 and off2[0] < -50 and on[0] > -35 and on[1] < on[0] + 1,
          "0.4 / 1.2 / 2.2 s after the pull: off %s, on %s, off again %s dB" % (off, on, off2), "off: silence; on: a tail that dies away")


# ---- Key Lock and Track Sound ----

def case_keylock():
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off&pioneerFx=off")
    if not plays("Key Lock", song="sc-1k"):
        return
    tempos = (-8.0, 0.02, 8.0) if SHORT else (-8.0, -0.05, 0.0, 0.02, 3.3, 8.0)
    got = {}
    for sound in ("clean",) if SHORT else ("clean", "stock"):
        ui("trackSound=" + sound)
        until(lambda: js("root.scTrackSound"), lambda v: v == sound, 10)
        time.sleep(2.5)
        for name, hz in (("sc-1k", 1000.0),) if SHORT else (("sc-1k", 1000.0), ("sc-10k", 10000.0)):
            load_song(name)
            tr(deck_path(1, "Track/KeyLock"), True, "state")
            for pct in tempos:
                tempo(pct)
                go_to(10)
                play_deck(1)
                time.sleep(0.7)
                y = pair(record(1.6), 0)[:, 0]
                f, stray = frequency(y, hz)
                w = np.kaiser(len(y), 14)
                s = np.abs(np.fft.rfft(y * w)) * 2 / w.sum()
                top = int(np.argmax(s))
                s2 = s.copy()
                s2[max(0, top - 40):top + 41] = 0
                got[sound, hz, pct] = (round(1200 * float(np.log2(f / hz)), 3), round(dbv(s2.max() / s[top]), 1), round(dbv(rms(y)), 2), round(stray, 3))
            # that Key Lock is what holds the pitch: without it the tone goes with the tempo
            tr(deck_path(1, "Track/KeyLock"), False, "state")
            tempo(8.0)
            go_to(10)
            play_deck(1)
            time.sleep(0.8)
            f, _ = frequency(pair(record(1.5), 0)[:, 0], hz * 1.08)
            got[sound, hz, "off"] = round(1200 * float(np.log2(f / hz)), 1)
            play_deck(1, False)
    tempo(0.0)
    ui("trackSound=clean")
    raw("key lock: (cents off key, strongest other thing against the tone dB, level dB, phase stray in cycles) per tempo; off: without Key Lock at +8 %",
        {"%s %d %s" % (k[0], k[1], k[2]): v for k, v in got.items()})
    for sound in ("clean",) if SHORT else ("clean", "stock"):
        cents = {(k[1], k[2]): v[0] for k, v in got.items() if k[0] == sound and k[2] != "off"}
        side = max(v[1] for k, v in got.items() if k[0] == sound and k[2] != "off")
        off_ok = all(abs(v - 133.2) < 2 for k, v in got.items() if k[0] == sound and k[2] == "off")
        table = "; ".join("%d Hz: %s" % (hz, " ".join("%+.2f" % cents[hz, p] for p in tempos)) for hz in sorted({k[0] for k in cents})) + "; strongest thing beside the tone %.1f dB" % side
        feature = "Key Lock in key, Track Sound %s: %s" % (sound.capitalize(), "1 kHz at -8, +0.02, +8 % (short run)" if SHORT else "1 and 10 kHz at -8, -0.05, 0, +0.02, +3.3, +8 %")
        # "Within 0.05 % of tempo 0 the song is not stretched at all": there its pitch goes with the tempo, everywhere else it is the song's own.
        still = lambda p: 0 < abs(p) <= 0.05
        outside = max(abs(v) for k, v in cents.items() if not still(k[1]))
        inside = max((abs(v - 1200 * float(np.log2(1 + k[1] / 100))) for k, v in cents.items() if still(k[1])), default=0.0)
        if not off_ok:
            row(feature, "without Key Lock the tone did not go with the tempo: " + str([v for k, v in got.items() if k[2] == "off"]), "a bench that can tell", "NA")
        elif sound == "clean":
            judge(feature, outside <= 0.1 and inside <= 0.1,
                  "outside 0.05 %% of tempo 0: worst %.3f cent; inside it the pitch is the tempo's own (worst %.3f cent off that, at most 0.87 cent off key); %s" % (outside, inside, table),
                  "cents at the six tempos within 0.1 (inside 0.05 % of 0: not stretched, as told)")
        else:
            row(feature, "worst %.2f cent; %s" % (max(abs(v) for v in cents.values()), table), "said apart: the official stretcher is what Stock keeps", "INFO")


# ---- the sampler ----

def sampler(tail, value=None, field="state"):
    return tr("/Engine/Sampler1/" + tail, value, field)


def hit(seconds, hold=None):
    """Pad 1 of the sampler for `seconds`: what every output was given; hold: released after so long."""
    def press():
        sampler("Triggered", True)

        def later():
            time.sleep(hold if hold is not None else 0.15)
            sampler("Triggered", False)
        threading.Thread(target=later).start()
    x = record(seconds, press)
    sampler("Stop", True)
    time.sleep(0.4)
    sampler("Stop", False)
    return x


def pair_peaks(x):
    return [round(peak(pair(x, p)), 4) for p in range(a.channels // 2)]


def sounding(x, pair_=0):
    """(first, last) second at which the pair is heard."""
    y = np.abs(pair(x, pair_)).max(axis=1)
    at = np.flatnonzero(y > 1e-4)
    return (round(at[0] / SR, 2), round(at[-1] / SR, 2)) if len(at) else None


def case_pad():
    """Real controller note-on and note-off, with Trigger as a control for the sample's uncut length."""
    if B != "JC11":
        return
    if not until(lambda: has("/Engine/Sampler1/Loaded") and sampler("Loaded"), bool, 20):
        raise RuntimeError("no sample on pad 1")
    pads_mode("SAMPLER")
    view = tr(deck_path(1, "Pads/View"), field="string")
    if view != "SAMPLER":
        raise RuntimeError("pad mode " + str(view))
    tr("/Engine/Sampler/VolumeLevel", 1.0)
    name = sampler("TrackName", field="string")
    data = []
    for mode, seconds in ((0, 1), (1, 1), (1, 2)):
        if not sampler("Loaded") or sampler("TrackName", field="string") != name:
            raise RuntimeError("sample no longer on pad 1")
        sampler("PlayMode", mode, "unnormalized")
        time.sleep(0.5)
        label = sampler("PlayMode", field="string")
        if label != ("Trigger", "Hold")[mode]:
            raise RuntimeError("unexpected sampler mode " + str(label))
        if peak(pair(record(0.25), 0)) > 1e-4:
            raise RuntimeError("audio before down")
        events = {}

        def hit_pad():
            events["down"] = frames()
            note(panel[1] + 1, 127)
            try:
                until(frames, lambda n: n >= events["down"] + seconds * SR, 30, 0.005)
            finally:
                events["up"] = frames()
                note(panel[1] + 1, 0)

        at = frames()
        x = record(7.0, hit_pad)
        release = events["up"] - at
        data.append(dict(mode=label, loaded=sampler("Loaded"), view=tr(deck_path(1, "Pads/View"), field="string"),
                         held_frames=events["up"] - events["down"], release=release / SR, heard=sounding(x),
                         peaks=pair_peaks(x), after=peak(pair(x[release + SR // 4:], 0))))
        forget()
    # An explicit Stop after the sample has already ended ejects it. Check that only in an isolated probe.
    if os.environ.get("SC_PAD_STOP_PROBE") == "1":
        sampler("Stop", True)
        time.sleep(0.4)
        sampler("Stop", False)
        time.sleep(0.4)
        raw("sampler after Stop on the idle pad", {"loaded": sampler("Loaded"), "track": sampler("TrackName", field="string")})
    raw("controller pad 1", dict(stock=STOCK, view=view, name=name, note=panel[1] + 1, channel=panel[0], rate=SR, takes=data))
    trace_path = a.root + "/tmp/ctlseq-trace.log"
    if os.path.exists(trace_path):
        with open(trace_path, errors="replace") as f, open(a.out + "/controller.trace", "w") as g:
            g.writelines(line for line in f if " IN " in line)
    if not all(d["heard"] for d in data) or data[0]["after"] <= 1e-4:
        raise RuntimeError("no audible Trigger control or Hold take")
    judge("Sampler Hold: the sample sounds while the pad is held",
          all(abs(d["heard"][1] - d["release"]) < 0.25 and d["after"] < 1e-4 for d in data[1:]),
          ", ".join("%s up %.3f s, heard to %.2f s" % (d["mode"], d["release"], d["heard"][1]) for d in data),
          "Trigger rings past release, Hold stops at release")


def case_sampler():
    mixer_reset()
    trim(TRIM_ZERO)
    setting("autoGain=0&masterLimiter=0&trackGain=off&pioneerFx=off")
    play_deck(1, False)
    if not until(lambda: has("/Engine/Sampler1/Loaded") and sampler("Loaded"), bool, 15):
        row("Sampler", "pad 1 has no sample", "a sample on a pad", "NA")
        return
    name = sampler("TrackName", field="string")
    out = js("(function(){const t=tr('/Client/Preferences/SamplerOutput');if(!t)return null;const keep=t.unnormalized,o=[];for(let i=0;i<8;i++){t.unnormalized=i;if(t.unnormalized!==i)break;o.push(t.string)}t.unnormalized=keep;return o})()")
    keep = tr("/Client/Preferences/SamplerOutput", field="unnormalized") if out else None
    if has("/Engine/Sampler1/PlayMode"):
        sampler("PlayMode", 0, "unnormalized")
    tr("/Engine/Sampler/VolumeLevel", 1.0)
    time.sleep(0.5)
    quiet = record(1.0)
    if peak(quiet) > 1e-3:
        row("Sampler", "the outputs are not silent before the pad is hit (peak %.3f)" % peak(quiet), "silence", "NA")
        return
    routes, lengths = {}, {}
    for i, choice in enumerate(out or ["(no choice)"]):
        if SHORT and MIXER and out and choice not in ("Main", "Ch 1"):
            continue
        if out:
            tr("/Client/Preferences/SamplerOutput", i, "unnormalized")
            time.sleep(0.6)
        entry = {}
        x = hit(1.2)
        entry["faders up"] = pair_peaks(x)
        if MIXER:
            for c in (1, 2, 3, 4):
                if has("/Engine/Mixer/Channel%d/Volume/Level" % c):
                    mixer("Channel%d/Volume/Level" % c, 0.0)
            time.sleep(0.4)
            entry["faders down"] = pair_peaks(hit(1.2))
            for c in (1, 2, 3, 4):
                if has("/Engine/Mixer/Channel%d/Volume/Level" % c):
                    mixer("Channel%d/Volume/Level" % c, 1.0)
        routes[choice] = entry
    raw("sampler: peak per output pair by Sampler Output, all faders up and down (%s)" % name, routes)
    if keep is not None:
        tr("/Client/Preferences/SamplerOutput", keep, "unnormalized")
    ph = PHONES.get(B)
    if B in PLAYERS:
        sides = {c: [p for p, v in enumerate(e["faders up"][:2]) if v > 1e-3] for c, e in routes.items()}
        ok = len(sides) >= 2 and sorted(map(tuple, sides.values())) == [(0,), (1,)]
        judge("Sampler output on both layers (Sampler Output of a player)", ok, "; ".join("%s: heard on outputs %s" % (c, [2 * p + 1 for p in v]) for c, v in sides.items()) or "no choice in Engine",
              "each choice on its own layer's outputs")
    else:
        lines, ok = [], True
        for c, e in routes.items():
            up, down = e["faders up"][0] > 1e-3, e["faders down"][0] > 1e-3
            want_down = c == "Main"
            ok = ok and up and down == want_down
            lines.append("%s: Main %.3f, faders down %.3f" % (c, e["faders up"][0], e["faders down"][0]))
        judge("Sampler: a sample sounds where Sampler Output sends it (a channel's sample goes with its fader, Main's does not)", ok and len(routes) > 1, "; ".join(lines), "Main: always; Ch n: with the fader")
    # volume
    levels = {}
    for v in (1.0, 0.5, 0.0, 1.0) if not SHORT else (1.0, 0.5, 1.0):
        tr("/Engine/Sampler/VolumeLevel", v)
        time.sleep(0.5)
        levels.setdefault(v, []).append(round(dbv(rms(pair(hit(1.0), 0))), 1))
    raw("sampler: rms dB of Main by Sampler volume", levels)
    one, half, zero = levels[1.0][0], levels[0.5][0], levels.get(0.0, [-240.0])[0]
    judge("Sampler: at its volume", one - half > 3 and zero < -90 and abs(levels[1.0][1] - one) < 0.5,
          "volume 1.0: %.1f dB, 0.5: %+.1f dB, 0: %s, 1.0 again %.1f dB" % (one, half - one, "silent" if zero < -90 else "%.1f dB" % zero, levels[1.0][1]), "half is lower, 0 silent")
    # one-shot and hold
    x = hit(7.0, hold=0.15)
    lengths["Trigger, tapped"] = sounding(x)
    lengths["Trigger, tapped, plays (state)"] = sampler("Playing", field="string")
    if has("/Engine/Sampler1/PlayMode") and not SHORT:
        sampler("PlayMode", 1, "unnormalized")
        time.sleep(0.4)
        lengths["mode 1"] = sampler("PlayMode", field="string")
        lengths["Hold, held 1 s"] = sounding(hit(4.0, hold=1.0))
        lengths["Hold, held 7 s"] = sounding(hit(8.0, hold=7.0))
        sampler("PlayMode", 0, "unnormalized")
    raw("sampler: first and last second heard", lengths)
    t = lengths.get("Trigger, tapped")
    h = lengths.get("Hold, held 1 s")
    judge("Sampler one-shot: a tap plays the sample once to its end", bool(t) and t[1] - t[0] > 0.4 and t[1] < 7.5, "heard from %s to %s s after a tap of 0.15 s" % (t or ("-", "-")), "longer than the tap, and it ends")
    if h:
        if 0.7 <= h[1] - h[0] <= 1.4:
            judge("Sampler Hold: the sample sounds while the pad is held", True, "held 1 s: heard from %s to %s s; held 7 s: %s" % (h[0], h[1], lengths.get("Hold, held 7 s")), "about 1 s")
        else:
            row("Sampler Hold (Engine's own mode)", "writing the pad's release into Engine did not stop the sample: held 1 s, heard %s to %s s. Our hook only counts the sampler's events" % h,
                "needs the unit's own pad: not tried", "NA")
    row("Sampler loop", "Engine 5.4.0 has two play modes, Trigger and Hold, and no loop mode; a sample sounds once per press", "no loop mode is advertised", "INFO")


# ---- Mic FX ----

MIC1, MIC2 = a.root + "/tmp/mic.raw", a.root + "/tmp/mic2.raw"


def speak(path, seconds=4.0, say_for=0.6):
    """A voice for say_for seconds into one microphone; what Main plays meanwhile and after."""
    t = np.arange(int(say_for * 44100)) / 44100
    x = (0.5 - 0.5 * np.cos(2 * np.pi * 3.1 * t)) * (np.sin(2 * np.pi * 170 * t) + 0.5 * np.sin(2 * np.pi * 340 * t + 1) + 0.3 * np.sin(2 * np.pi * 1020 * t + 2)) * 0.25
    if os.path.exists(path + ".said"):
        os.unlink(path + ".said")
    with open(path + ".part", "wb") as f:
        f.write((x * 2 ** 28).astype("<i4").tobytes())
    return pair(record(seconds, lambda: os.rename(path + ".part", path)), 0)


def tail_of(y, say_for=0.6):
    """(level of the voice, level of what is left 0.15 to 1.2 s after it, against the voice), dB."""
    at = np.flatnonzero(np.abs(y[:, 0]) > 2e-4)
    if not len(at):
        return None
    start = at[0]
    voice = rms(y[start:start + int(say_for * SR)])
    rest = rms(y[start + int((say_for + 0.15) * SR):start + int((say_for + 1.2) * SR)])
    return round(dbv(voice), 1), round(dbv(rest / voice), 1)


def case_mic():
    if B not in MIC_BOARDS:
        return
    mixer_reset()
    trim(TRIM_ZERO)
    two = B == "JP21"
    setting("autoGain=0&masterLimiter=0&trackGain=off&micFx=off" + ("&micFx2=off" if two else ""))
    play_deck(1, False)
    for n in (1, 2):
        if has("/Engine/Mixer/Mic%d/Active" % n):
            mixer("Mic%d/Active" % n, True, "state")
            mixer("Mic%d/Volume/Level" % n, 0.8)
    if has("/Engine/Mixer/AuxMic2/InputSelect"):
        mixer("AuxMic2/InputSelect", 0, "index")
    mixer("Output/Volume/Level", 0.8)
    time.sleep(1.5)
    mics = (("microphone 1", MIC1),) + ((("microphone 2", MIC2),) if two else ())

    def everyone():
        time.sleep(1.0)
        got = {}
        for name, path in mics:
            got[name] = tail_of(speak(path))
            time.sleep(3.0)
        return got
    dry = everyone()
    raw("mic: (voice dB, what is left after it against the voice dB), no effect", dry)
    if any(v is None for v in dry.values()):
        row("Mic FX", "a microphone was not heard on Main: %s" % dry, "the voice on Main", "NA")
        return
    table = {"off": dry}
    cases = [("Reverb", "micFx=reverb&micFx2=off" if two else "micFx=reverb", ("microphone 1",)), ("Echo", "micFx=echo&micFx2=off" if two else "micFx=echo", ("microphone 1",))]
    if two:
        cases += [("Mic 2 Reverb", "micFx=off&micFx2=reverb", ("microphone 2",)), ("Mic 2 Echo", "micFx=off&micFx2=echo", ("microphone 2",))]
    for label, query, on_whom in cases:
        setting("micFxAmount=70&micFxBeats=0.5&" + ("micFx2Amount=70&" if two else "") + query, 2.0)
        time.sleep(4.0)
        got = everyone()
        table[label] = got
        ok = all((got[n] is not None and got[n][1] > -30) == (n in on_whom) for n, _ in mics)
        clean = all(n in on_whom or got[n][1] < -50 for n, _ in mics)
        judge("Mic FX %s on %s%s" % (label, ", ".join(on_whom), ", the other microphone without it" if two else ""), ok and clean,
              "; ".join("%s: %s dB left after the voice (off: %s)" % (n, got[n][1] if got[n] else "-", dry[n][1]) for n, _ in mics), "a tail on that microphone only")
    setting("micFx=off" + ("&micFx2=off" if two else ""), 2.0)
    time.sleep(8.0)
    table["off again"] = everyone()
    raw("mic: per setting", table)
    judge("Mic FX off again: the voice alone", all(v and v[1] < -50 for v in table["off again"].values()), str(table["off again"]), "nothing left after the voice")


# ---- players: the output stage ----

def phono_song(seconds, sr=48000):
    return tones(((100, 0.15), (1000, 0.15), (10000, 0.15)), seconds, sr)


SONGS["sc-60"] = (60, lambda s: tones(((1000, 0.3),), s))
SONGS["sc-48-10k"] = (88, lambda s: tones(((10000, 0.3),), s, 48000), 48000)
SONGS["sc-phono"] = (110, lambda s: phono_song(s, 48000), 48000)


# The Censor button of deck 1: channel and note in the official button files. PRIME GO, PRIME GO+ and the Mixstreams have none.
CENSOR = {"JC11": (4, 1), "JC11S": (4, 1), "JP21": (4, 1), "JC16": (2, 1), "JP20": (2, 1), "JP24": (4, 11), "RMZ2": (4, 11),
          "JP07": (0, 7), "JP08": (0, 7), "JP13": (0, 7), "JP14": (0, 7)}


def case_silentcue():
    """Silent Cue as the Censor button's second use: the deck goes on without a sound until a hot cue. Engine builds that part of a deck only where its own
    mark hasSilentCue is set, and shows the choice by the same mark. A switch that lights up is no proof (#606): the recording is asked."""
    mark, button, ph = bool(js("Config.device.hasSilentCue")), CENSOR.get(B), PHONES.get(B)
    if not STOCK:
        judge("Silent Cue: offered where the unit has the button", mark == bool(button), "offered" if mark else "hidden", "offered" if button else "hidden")
    if not button:
        return
    pref, prop = "/Client/Preferences/Profile/Application/CensorBehavior", deck_path(1, "SilentCue")

    def level():
        x = record(0.7)
        return [round(dbv(rms(pair(x, p))), 1) for p in ([0] if ph is None else [0, ph])]

    def censor(down):
        try:
            urllib.request.urlopen("http://127.0.0.1:8098/note?ch=%d&note=%d&vel=%d" % (*button, 127 if down else 0), timeout=5).read()
        except urllib.error.URLError:  # SC5000M and SC6000M have no panel in this bench: what their button file does with the note
            if not (mark and tr(pref, field="state")):
                tr(deck_path(1, "Track/Bleep"), down, "state")
            elif down:  # a press switches it, letting go does nothing: as measured on the models with a panel
                tr(prop, not tr(prop, field="state"), "state")
        time.sleep(0.25)

    def hot_cue():
        for down in (True, False):
            tr(deck_path(1, "Pads/Pad1/Action"), down, "state")
            time.sleep(0.15)

    def quiet(v, than):
        return all(x < y - 60 for x, y in zip(v, than))

    def told(v):
        return ", ".join("%s %.1f dB" % (n, x) for n, x in zip(("Main", "headphones"), v))
    was = tr(pref, field="state")
    try:
        tr(pref, True, "state")
        load_song("sc-mid")
        if ph is not None:
            cue_on(1)
        go_to(5)
        hot_cue()  # sets it
        play_deck(1)
        go_to(30)
        before, at = level(), position()
        if min(before) < -70:
            return row("Silent Cue", "no sound before the button: " + told(before), "a deck that is heard", "NA")
        censor(True)
        down = level()
        censor(False)
        up, on = level(), tr(prop, field="state")
        moved = (position() - at) * seconds_long()
        judge("Silent Cue: the deck is mute and plays on", bool(on) and quiet(down, before) and quiet(up, before) and moved > 1.4,
              "%s; button down %s; let go %s; %.1f s further" % (told(before), told(down), told(up), moved), "more than 60 dB lower, the song goes on")
        hot_cue()
        back = level()
        judge("Silent Cue: a hot cue brings the sound back", not tr(prop, field="state") and max(abs(x - y) for x, y in zip(back, before)) < 0.5 and position() * seconds_long() < 12,
              "%s at %.1f s" % (told(back), position() * seconds_long()), "%s from 5 s on" % told(before))
        # what else ends it, as the official SYSTEM ONE has it (told, not judged: the same words on every model)
        censor(True), censor(False)
        censor(True), censor(False)
        row("Silent Cue: a second press", "%s, %s" % (told(level()), "still mute" if tr(prop, field="state") else "off"), "as on SYSTEM ONE", "INFO")
        if not tr(prop, field="state"):
            censor(True), censor(False)
        play_deck(1, False)
        play_deck(1)
        row("Silent Cue: stop and start", "%s, %s" % (told(level()), "still mute" if tr(prop, field="state") else "off"), "as on SYSTEM ONE", "INFO")
        load_song("sc-low")
        play_deck(1)
        row("Silent Cue: another song on the deck", "%s, %s" % (told(level()), "still mute" if tr(prop, field="state") else "off"), "as on SYSTEM ONE", "INFO")
        tr(prop, False, "state")
        tr(pref, False, "state")
        go_to(20)
        time.sleep(0.5)
        censor(True)
        first, bleep = position(), tr(deck_path(1, "Track/Bleep"), field="state")
        time.sleep(0.5)
        second = position()
        censor(False)
        judge("Censor is Censor again", bool(bleep) and second < first and not tr(prop, field="state"), "%.2f s in half a second" % ((second - first) * seconds_long()), "backwards while held")
    finally:
        tr(prop, False, "state")
        tr(pref, bool(was), "state")


def case_players():
    """SC_SRC says which Output Resampler Engine was started with (it is read at the start only). The card is below the hook (SFX_CARD_LAST=1), has no
    input (SFX_NO_CAPTURE=1) and runs at the rate it is opened with (SFX_CARD_CLOCK=0): what is recorded is what a unit's converter is given."""
    if B not in PLAYERS:
        return
    src = os.environ.get("SC_SRC", "sinc")
    want_rate = 48000 if src == "direct" else 96000
    hw = [l for l in engine_log().splitlines() if l.startswith("SBXA HW") and "stream=0" in l]
    rate = int(hw[-1].split("hw_rate=")[1].split("|")[0])
    name = {"sinc": "5.4 Sinc", "cubic": "5.3 Cubic", "direct": "48 kHz Direct"}[src]
    judge("Output Resampler %s: the sound card is opened at %d Hz" % (name, want_rate), rate == want_rate, "%d Hz" % rate, "%d Hz" % want_rate)
    setting("autoGain=0&masterLimiter=0&trackGain=off&phonoA=line&phonoB=line", 2.5)
    load_song("sc-60")
    go_to(0)
    time.sleep(0.5)
    forget()
    at = frames()
    began = time.time()
    tr(deck_path(1, "Play"), True, "state")
    until(lambda: tr(deck_path(1, "PlayState"), field="state"), lambda v: not v, 80, 0.2)
    took = time.time() - began
    time.sleep(0.5)
    with open(PCM, "rb") as f:
        f.seek(at * 4 * a.channels)
        x = np.frombuffer(f.read((frames() - at) * 4 * a.channels), dtype="<i4").reshape(-1, a.channels) / 2147483648.0
    y = x[:, 0]
    at_ = np.flatnonzero(np.abs(y) > 0.003)
    length = (at_[-1] - at_[0]) / rate if len(at_) else 0
    f, _ = frequency(y[at_[0] + rate:at_[0] + 20 * rate], 1000.0, rate) if len(at_) else (0, 0)
    judge("Output Resampler %s: a song of 60 s takes 60 s" % name, abs(length - 60.0) <= 0.15 and abs(f - 1000.0) < 0.05,
          "heard for %.2f s of the card's time (%.1f s on the clock), 1000 Hz comes out as %.3f Hz" % (length, took, f), "60 s, 1000 Hz")
    load_song("sc-48-10k")
    go_to(5)
    play_deck(1)
    time.sleep(1.0)
    n0 = frames()
    until(frames, lambda n: n >= n0 + rate, 20, 0.05)
    with open(PCM, "rb") as fh:
        fh.seek(n0 * 4 * a.channels)
        y = np.frombuffer(fh.read(rate * 4 * a.channels), dtype="<i4").reshape(-1, a.channels)[:, 0] / 2147483648.0
    w = np.kaiser(len(y), 16)
    s = np.abs(np.fft.rfft(y * w)) * 2 / w.sum()
    bin_ = rate / len(y)
    tone = s[int(10000 / bin_) - 20:int(10000 / bin_) + 21].max()
    image = dbv(s[int(38000 / bin_) - 20:int(38000 / bin_) + 21].max() / tone) if rate == 96000 else None
    raw("players %s: 10 kHz at 48 kHz: tone dB, its mirror at 38 kHz against it" % src, [dbv(tone), image])
    if image is not None:
        row("Output Resampler %s: 10 kHz of a 48 kHz song: its mirror at 38 kHz" % name, "%.1f dB under the tone" % -image,
            "Sinc and Cubic are different filters", "INFO")
    if src != "sinc":
        play_deck(1, False)
        return
    case_layers()


def case_layers():
    """Drive both layers so silence on B cannot pass or fail a relative level test."""
    if B not in PLAYERS:
        return
    rate = SR
    setting("phonoA=line&phonoB=line", 2.5)
    for d in (1, 2):
        load_song("sc-phono", d)
        go_to(5, d)
        play_deck(d)
    time.sleep(1.0)

    def amps():
        n0 = frames()
        until(frames, lambda n: n >= n0 + rate, 20, 0.05)
        with open(PCM, "rb") as fh:
            fh.seek(n0 * 4 * a.channels)
            z = np.frombuffer(fh.read(rate * 4 * a.channels), dtype="<i4").reshape(-1, a.channels) / 2147483648.0
        return [amp(z[:, 0], hz, rate) for hz in (100, 1000, 10000)], [amp(z[:, 2], hz, rate) for hz in (100, 1000, 10000)]
    base, baseB = amps()
    raw("Line amplitudes, layers A and B at 100/1000/10000 Hz", [base, baseB])
    if min(base + baseB) < 0.001:
        raise RuntimeError("missing Line reference on A or B")
    table = {}
    for mode in ("1.228v", "0.316v", "2mv", "5mv", "10mv", "20mv", "line"):
        setting("phonoA=%s" % mode, 2.5)
        now, nowB = amps()
        table[mode] = ([round(dbv(n / max(b, 1e-12)), 2) for n, b in zip(now, base)], [round(dbv(n / max(b, 1e-12)), 2) for n, b in zip(nowB, baseB)])
    raw("players: layer A level against Line at 100 Hz, 1 kHz, 10 kHz, dB; layer B likewise", table)
    want = {"1.228v": -4.24, "0.316v": -16.02}
    judge("Line output levels 1.228 V and 0.316 V on layer A", all(max(abs(v - want[m]) for v in table[m][0]) <= 0.15 for m in want) and max(abs(v) for v in table["line"][0]) < 0.05,
          ", ".join("%s: %s dB" % (m, table[m][0]) for m in ("1.228v", "0.316v", "line")), "-4.24 and -16.02 dB at every frequency, Line 0")
    curve = {m: (table[m][0][0] - table[m][0][1], table[m][0][2] - table[m][0][1]) for m in ("2mv", "5mv", "10mv", "20mv")}
    at1k = {m: table[m][0][1] for m in curve}
    steps = [at1k["5mv"] - at1k["2mv"], at1k["10mv"] - at1k["5mv"], at1k["20mv"] - at1k["10mv"]]
    judge("Calibrated PHONO: the inverse RIAA curve on layer A", all(abs(v[0] + 13.09) <= 0.5 and abs(v[1] - 13.73) <= 0.7 for v in curve.values()),
          "100 Hz and 10 kHz against 1 kHz: " + ", ".join("%s %+.2f/%+.2f" % (m, v[0], v[1]) for m, v in curve.items()), "-13.09 / +13.73 dB (RIAA)")
    judge("Calibrated PHONO: 2, 5, 10 and 20 mV steps at 1 kHz", all(abs(g - w) <= 0.2 for g, w in zip(steps, (7.96, 6.02, 6.02))),
          "1 kHz against Line: " + ", ".join("%s %.2f dB" % (m, v) for m, v in at1k.items()), "steps of 7.96, 6.02, 6.02 dB")
    judge("Layer B stays at Line while layer A has another level", all(max(abs(v) for v in t[1]) < 0.05 for t in table.values()), "worst %.2f dB" % max(max(abs(v) for v in t[1]) for t in table.values()), "0 dB")
    setting("phonoA=line", 2.0)
    play_deck(1, False)
    play_deck(2, False)


# ---- main ----

def run_cases():
    if not until(lambda: seen[0], bool, 200, 1):
        row("start", "Engine's screen did not come up", "a running Engine", "NA")
        sys.exit(1)
    time.sleep(2)
    js("dismiss()")
    until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 60, 1)
    until(lambda: os.path.exists(PCM), bool, 60, 0.5)
    hw = [l for l in open(a.out + "/engine.log", errors="replace").read().splitlines() if l.startswith("SBXA HW") and "stream=0" in l]
    say("INFO", "sound card", hw[-1] if hw else "not said")
    if hw:
        globals()["SR"] = int(hw[-1].split("hw_rate=")[1].split("|")[0])
    if B in MOTORS:
        for d in (1, 2):
            tr(deck_path(d, "ExternalPlatterMotorOn"), False, "state")
    if os.environ.get("SC_HOLD"):
        held()
    else:
        one_round(_mine or [c for c in SC_CASES if c not in ("probe", "layers", "eqboot", "pad", "localstreams", "peaks", "autogain", "speakers", "agknob", "autotune", "moves")])
    check(os.path.exists(a.root + "/proc/%d" % a.engine), "Engine is still running")
    sys.exit(1 if failures else 0)


def neutral():
    """Every case begins with our features off and the mixer where a DJ leaves it, whatever the one before did."""
    setting("autoGain=0&masterLimiter=0&trackGain=off&pioneerFx=off&trackSound=clean", 0.3)
    if MIXER:
        setting("colorFxSlot=all&upfaderEcho=0", 0.2) if B in FADER_ECHO_BOARDS else setting("colorFxSlot=all", 0.2)
        if B not in AZ04:
            setting("outputEq=0&outputEqBooth=0&outputEqLow=0&outputEqMid=0&outputEqHigh=0", 0.2)
        if B in OWN_HEADPHONE_GAIN:
            setting("headphoneGain=0", 0.2)
    for d in (1, 2):
        play_deck(d, False)
    mixer_reset()
    trim(TRIM_ZERO, 1)
    trim(TRIM_ZERO, 2)


def one_round(names):
    for name in names:
        globals()["CASE"] = name
        globals()["SHORT"] = os.environ.get("SC_SHORT") == "1" and name not in os.environ.get("SC_FULL", "").replace(",", " ").split()
        began = time.time()
        try:
            forget()
            if name != "eqboot":
                neutral()
            globals()["case_" + name]()
        except Exception as e:
            import traceback
            traceback.print_exc()
            row(name + ": the case stopped", "%s: %s" % (type(e).__name__, str(e)[:250]), "a case that runs to its end", "NA")
        say("INFO", "case %s took %d s" % (name, time.time() - began))


def held():
    """SC_HOLD=1, for writing a case: Engine stays up, and whenever <out>/next names cases, this file is read anew and they run. <out>/stop ends it."""
    say("INFO", "held")
    while not os.path.exists(a.out + "/stop"):
        if os.path.exists(a.out + "/snippet.py"):  # a few lines run in here, to look at something
            code = open(a.out + "/snippet.py").read()
            os.unlink(a.out + "/snippet.py")
            try:
                exec(compile(code, "snippet", "exec"), globals())
            except Exception as e:
                print("snippet:", repr(e), flush=True)
            open(a.out + "/done", "w").close()
        if os.path.exists(a.out + "/next"):
            names = open(a.out + "/next").read().split()
            os.unlink(a.out + "/next")
            try:
                text = open(os.path.abspath(__file__)).read()
                rate_now = SR
                exec(compile(text[text.index("# ---- the table ----"):text.rindex("\nif __name__ ==")], __file__, "exec"), globals())
                globals()["SR"] = rate_now
                one_round(names)
            except Exception as e:
                say("INFO", "the round broke", repr(e))
            with open(a.out + "/done", "w") as f:
                f.write(" ".join(names))
        time.sleep(0.5)


if __name__ == "__main__":
    run_cases()
