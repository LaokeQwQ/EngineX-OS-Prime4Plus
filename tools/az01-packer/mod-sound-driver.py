#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh, SFX_DRIVER), never shipped. #534: a Mod plays into the headphones of the real Engine, and nowhere else.

The whole way is real: a Mod is installed and allowed over the console's API, the service makes its pipe, the hook reads it, Engine plays, and the
sound card's recording is looked at. Only the Mod's program is this script (and, with MOD_HELPER=<file>, the helper of docs/mods/src/helper-template
built for the board: it plays a WAV file).
  - a song on the deck three times, twice without the Mod's sound and once with it: every other output is the same to the last bit;
  - the decks stand still and everything that can be switched is switched: every other output is digital silence, and so is Engine's own recording;
  - the same tone from a deck in the cue and from the Mod is equally loud, with the knob anywhere and with Headphone Gain;
  - how long it takes from the Mod to the socket; a live sound on another clock (SFX_PPM) without a click; Mods that behave badly.
"""
import array
import errno
import fcntl
import io
import math
import os
import select
import struct
import sys
import tarfile
import time
import wave

HERE = os.path.dirname(os.path.abspath(__file__))
src = open(HERE + "/stem-fx-driver.py").read()
exec(compile(src[:src.index("if not until(lambda: seen[0], bool, 150, 1):")], "stem-fx-driver.py", "exec"), globals())

PAIR = {"JP11": 1, "JP11S": 1, "JC16": 1, "NH08": 1, "NH08S": 1, "NH10": 1, "JP20": 2, "JP21": 2, "JP24": 1, "RMZ2": 1, "JC11": 2, "JC11S": 2}.get(a.board)
SOUND = a.root + "/run/enginex/mod-sound/"
MOD = "test-sound"
PIPE = SOUND + MOD + "/pipe"
M = "/Engine/Mixer/"
KNOB = M + "Cue/Volume/Level"


def api(body):
    req = urllib.request.Request("http://127.0.0.1:8080/v1/enginex/mods", data=json.dumps(body).encode(), headers={"Content-Type": "application/json"})
    try:
        return json.load(urllib.request.urlopen(req, timeout=30))
    except urllib.error.HTTPError as e:
        return {"error": e.read().decode()[:300]}


def install(version):
    files = {"mod.json": json.dumps({"id": MOD, "name": "Test sound", "version": version, "script": "start.sh", "headphoneSound": True}).encode(),
             "start.sh": b'#!/bin/sh\n[ "$1" = start ] || exit 0\nenv | grep ^ENGINEX_MOD_SOUND > /tmp/mod-env\ncat "$ENGINEX_MOD_SOUND_STATE" >> /tmp/mod-env\n'
                         b'[ -p "$ENGINEX_MOD_SOUND" ] && echo pipe >> /tmp/mod-env\nexit 0\n'}
    if os.environ.get("MOD_HELPER"):
        files["bin/helper"] = open(os.environ["MOD_HELPER"], "rb").read()
        files["hello.wav"] = wav_bytes(tone(660.0, 0.25, 48000 * 3), 48000)
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w:gz") as t:
        for name, data in files.items():
            i = tarfile.TarInfo(name)
            i.size, i.mode = len(data), 0o755 if name in ("start.sh", "bin/helper") else 0o644
            t.addfile(i, io.BytesIO(data))
    req = urllib.request.Request("http://127.0.0.1:8080/v1/enginex/mods/upload", data=out.getvalue(), headers={"Content-Type": "application/gzip"})
    return json.load(urllib.request.urlopen(req, timeout=60))


def tone(hz, level, n, at=0, sr=48000):
    x = (32767 * level * np.sin(2 * np.pi * hz * (np.arange(at, at + n)) / sr)).astype("<i2")
    return np.repeat(x[:, None], 2, 1).tobytes()


def wav_bytes(data, sr):
    b = io.BytesIO()
    with wave.open(b, "wb") as w:
        w.setnchannels(2), w.setsampwidth(2), w.setframerate(sr), w.writeframes(data)
    return b.getvalue()


def song(name, data, sr=44100):
    with open(a.root + "/media/STICK/music/" + name, "wb") as f:
        f.write(wav_bytes(data, sr))


def word():
    try:
        return open(SOUND + ".state/" + MOD).read().strip()
    except OSError:
        return ""


def listed():
    try:
        return open(SOUND + ".list").read()
    except OSError:
        return ""


def reader():
    """CPU seconds of the hook's reader thread; None: there is none. The sandbox's own /proc: in the host's the numbers are others."""
    for t in glob.glob(a.root + "/proc/[0-9]*/task/*/comm"):
        try:
            if open(t).read().strip() == "enginex-modsnd":
                v = open(t[:-4] + "stat").read().rsplit(")", 1)[1].split()
                return (int(v[11]) + int(v[12])) / os.sysconf("SC_CLK_TCK")
        except OSError:
            pass
    return None



class Mod(threading.Thread):
    """The Mod's program. next(at) gives 256 frames from frame `at` on, or None at the end. wait: it goes by the pipe; else it sends on its own clock."""

    def __init__(self, next_, wait=True):
        super().__init__(daemon=True)
        self.next, self.wait, self.stop, self.frames, self.end, self.stamps = next_, wait, False, 0, "", []
        self.fd = None
        # a live sound: the most it was sent late by this program itself, in ms, and the pieces that found no room at first. What a refusal makes late is
        # not this program's doing (own is 0 until it is back in time), so it excuses nothing.
        self.behind, self.refused, self.own = 0.0, 0, 1
        self.start()

    def run(self):
        os.setpriority(os.PRIO_PROCESS, threading.get_native_id(), -10)  # the build host is shared: this program should not be what comes late
        end = time.time() + 10
        while self.fd is None:
            try:
                self.fd = os.open(PIPE, os.O_WRONLY | os.O_NONBLOCK)
            except OSError as e:
                if time.time() > end:
                    self.end = "cannot open: " + errno.errorcode[e.errno]
                    return
                time.sleep(0.02)
        began, first = time.monotonic(), self.frames
        try:
            while not self.stop:
                b = self.next(self.frames)
                if b is None:
                    self.end = "done"
                    break
                if not self.wait:
                    late = began + (self.frames - first) / 48000 - time.monotonic()
                    if late > 0:
                        time.sleep(late)
                        self.own = 1
                    if self.own:
                        self.behind = max(self.behind, (time.monotonic() - began - (self.frames - first) / 48000) * 1000)
                while b and not self.stop:
                    try:
                        n = os.write(self.fd, b)
                        self.frames += n // 4
                        b = b[n:]
                    except BlockingIOError:
                        if self.wait:
                            select.select([], [self.fd], [], 0.2)
                        else:  # as the guide says: the same piece again a moment later
                            self.refused += 1
                            self.own = 0
                            time.sleep(0.005)
                self.stamps.append((self.frames, time.monotonic()))
        except OSError as e:
            self.end = errno.errorcode[e.errno]
        finally:
            os.close(self.fd)

    def finish(self):
        self.stop = True
        self.join(3)


def all_pairs(start, count):
    with open(PCM, "rb") as f:
        f.seek(start * 4 * a.channels)
        return np.frombuffer(f.read(count * 4 * a.channels), dtype="<i4").reshape(-1, a.channels)


def rms(x):
    """Root mean square of what the sound card was given, as part of full scale."""
    return float(np.sqrt((x.astype(np.float64) ** 2).mean())) / 2147483648.0 if len(x) else 0.0


def mean(x):
    """The same for sound that is there as part of full scale already, as pcm() gives it."""
    return float(np.sqrt((x ** 2).mean())) if len(x) else 0.0


def phones(sec=0.6, settle=0.3):
    time.sleep(settle)
    at = frames()
    time.sleep(sec + 0.15)
    return pcm(at, int(hz * sec), PAIR)


def db(x, y):
    return 20 * math.log10(max(x, 1e-9) / max(y, 1e-9))


def put(p, v, field="value"):
    return js("(function () { const t = tr(%s); if (!t) return null; t.%s = %s; return t.%s })()" % (json.dumps(p), field, json.dumps(v), field))


def there(p):
    return bool(js("tr(%s) ? 1 : 0" % json.dumps(p)))


def times():
    """[first frame, frames, ns when the last of them left the card] of every block (alsa_null_fixture.c)."""
    return np.fromfile(PCM + ".t", dtype="<u8").reshape(-1, 3)


if not until(lambda: seen[0], bool, 200, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
time.sleep(2)
js("dismiss()")
until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 60, 1)
until(lambda: len(times()) if os.path.exists(PCM + ".t") else 0, lambda n: n > 500, 60, 0.5)
t = times()
hz = 1e9 * float(t[-1][0] - t[-400][0]) / float(t[-1][2] - t[-400][2])
hz = min((44100, 48000, 88200, 96000), key=lambda r: abs(r - hz))
say("INFO", "the sound card runs at", "%d Hz, %d frames a block" % (hz, t[-1][1]))

# ---- a unit without headphones ----
if PAIR is None:
    install("1.0.0")
    check(not api({"id": MOD, "enabled": True}).get("error"), "the Mod is on")
    check(word() == "none", "the Mod is told that there are no headphones", word())
    v = api({"id": MOD, "action": "sound", "on": True})
    check("no headphones" in v.get("error", ""), "it cannot be allowed", v)
    time.sleep(2)
    check(reader() is None and not os.path.exists(SOUND + MOD) and not listed(), "no pipe, no reader")
    sys.exit(1 if failures else 0)

# ---- as it is before anybody allows it ----
check(reader() is None and not os.path.exists(SOUND), "no Mod asks: no folder, no reader")
features = open(a.root + "/run/enginex/hook-features").read()
check("mod-sound" not in features, "the hook has it", features.replace("\n", " ")[:120])
install("1.0.0")
check(not api({"id": MOD, "enabled": True}).get("error"), "the Mod is on")
time.sleep(1.5)
check(word() == "off" and not os.path.exists(SOUND + MOD) and reader() is None, "not allowed yet: the Mod is told so, no pipe, no reader", word())

if a.board == "RMZ2":  # its decks play by their platters while the motors are on
    js("[1, 2].map(function (d) { tr('/Engine/Deck' + d + '/ExternalPlatterMotorOn').state = false; return 1 })")
SR = 44100
r = np.random.default_rng(534)
music = np.cumsum(r.normal(0, 1, (SR * 14, 2)), axis=0)  # something like music: loud in the bass, never the same twice
music -= np.apply_along_axis(lambda c: np.convolve(c, np.ones(441) / 441, "same"), 0, music)
music = (np.tanh(music / (2 * music.std())) * 0.5 * 32767).astype("<i2").tobytes()
for n in range(1, 5):
    song("bits-%d.wav" % n, music)
song("tone.wav", tone(440.0, 0.25, SR * 100, sr=SR))
for p_ in ("Output/Volume/Level", "Channel1/Volume/Level", "Booth/Volume/Level", "Zone/Volume/Level"):
    if there(M + p_):
        put(M + p_, 1.0)
js("(tr('/Engine/Mixer/Channel1/PFL').state = true, 1)")
put(M + "Cue/CueMix/Blend", 0.0)
if there(KNOB):
    put(KNOB, 0.5)
OTHERS = [c for c in range(a.channels) if c // 2 != PAIR]


def guarded():
    """What the guard of the clean track sound (song_guard.h) has said: a block took longer than it lasts, and the song is read by a shorter filter until the
    next load. On this bench that is the shared host, and the take is another one then, with a Mod or without."""
    return [l.split("clean track sound: ")[1] for l in open(a.out + "/engine.log", errors="replace").read().splitlines() if "clean track sound: " in l and "again" not in l]


def deck_take(n, seconds=6.0):
    """A take in which the host was fast enough for Engine, up to six times."""
    for _ in range(6):
        had = len(guarded())
        x = one_take(n, seconds)
        time.sleep(2.5)  # it says so within a second, on a slow host within two; until the next load it stays as it is
        slow = guarded()[had:]
        if not slow:
            return x
        say("INFO", "the host was too slow for Engine in this take, so once more", "; ".join(slow))
    say("FAIL", "the host is too busy for this")
    return x


def one_take(n, seconds):
    """The song from its beginning: load, play, and what every output had from a moment before the first sound on."""
    js("load('/media/STICK/music/bits-%d.wav', 1)" % n)
    until(lambda: js("deck(1)"), lambda v: v["loaded"], 60, 0.3)
    time.sleep(1.5)
    at = frames()
    play(True)
    # PLAY takes a moment to get there, on a busy host seconds: the time counts from the first sound, or the song would be stopped inside the take
    began = until(lambda: np.abs(all_pairs(at, frames() - at)[:, 0].astype(np.int64)).max(initial=0) > 1 << 21, bool, 20, 0.1)
    time.sleep(seconds + 0.5)
    x = all_pairs(at, frames() - at)
    play(False)
    if not began or len(x) - int(np.argmax(np.abs(x[:, 0]) > 1 << 21)) < int(hz * seconds) - 4096:
        say("FAIL", "a take is too short", "%d frames, sound %s" % (len(x), began))
    time.sleep(0.5)
    first = max(0, int(np.argmax(np.abs(x[:, 0]) > 1 << 21)) - 4096)
    return x[first:first + int(hz * seconds)]


def differ(x, y):
    """Samples that differ between two takes, by channel, and how many frames were compared: the start of the song is looked for, to the sample."""
    n = 1 << 17
    p, q = (v[8192:8192 + n // 2, 0].astype(np.float64) for v in (x, y))
    lag = int(np.argmax(np.fft.irfft(np.conj(np.fft.rfft(p, n)) * np.fft.rfft(q, n))))
    lag -= n if lag > n // 2 else 0
    x, y = x[max(0, -lag):], y[max(0, lag):]
    m = min(len(x), len(y))
    return {c: int((x[:m, c] != y[:m, c]).sum()) for c in range(a.channels)}, m, x[:m], y[:m]


def like(e, p):
    """How much of e is p, or p a moment earlier or later: 1 all of it, 0.01 to 0.02 is what two unrelated noises of this length give."""
    n = 1 << 18
    e, p = (v[:n // 2].astype(np.float64) for v in (e, p))
    e, p = e - e.mean(), p - p.mean()
    c = np.fft.irfft(np.conj(np.fft.rfft(e, n)) * np.fft.rfft(p, n))
    return float(np.abs(c).max() / max(np.linalg.norm(e) * np.linalg.norm(p), 1e-9))


# Engine by itself does not always play a take the same way: on the SC LIVE 4 about one in ten drifts off by 2^-17 of full scale somewhere on its way, with a
# Mod, with a silent one and without any. So there are several takes without a Mod, and one with it has to be the same to the last bit as one of them.
OWN = 1 << 16  # steps of 2^-31: more than that drift ever is, but for a sample or two
WITHOUT = []


def follow(x, y, channels):
    """y along x: where it is not the same, does it go on as x does a little earlier or later? [(from, to, lag), ...] of the parts that are the same to the
    last bit, and how many frames are in none of them. A song that slips by a block is the same sound at another time; a Mod in it would not be."""
    x, y, at, lag, parts, lost = x[:, channels], y[:, channels], 0, 0, [], 0
    while at < len(y):
        n = min(len(y) - at, len(x) - at - lag)
        if n <= 0:
            break
        bad = (x[at + lag:at + lag + n] != y[at:at + n]).any(1)
        k = int(np.argmax(bad)) if bad.any() else n
        if k:
            parts.append((at, at + k, lag))
        if k == n:
            break
        at += k
        for skip in (0, 64, 256, 512, 1024, 2048, 4096):  # the seam itself
            w = y[at + skip:at + skip + 4096]
            a_ = max(0, at + skip + lag - 16384)
            v = x[a_:at + skip + lag + 16384 + 4096]
            if len(w) < 4096 or len(v) < 8192 or not w[:, 0].any():
                continue
            c = np.fft.irfft(np.conj(np.fft.rfft(w[:, 0].astype(np.float64), 1 << 16)) * np.fft.rfft(v[:, 0].astype(np.float64), 1 << 16))
            q = int(np.argmax(c[:len(v) - 4096]))
            if (v[q:q + 4096] == w).all():
                lost, at, lag = lost + skip, at + skip, a_ + q - at - skip
                break
        else:
            return parts, lost + len(y) - at
    return parts, lost


def leak(e, heard):
    """How much of the Mod can be in e, the difference between two takes: (rms in steps of 2^-31 at the most, single samples set aside). heard: what the Mod
    was in the headphones at that time. A few single samples may be far off: Engine reads the song one sample earlier there, and they would hide the rest."""
    e = e.astype(np.float64)
    far = np.abs(e) > OWN
    e = np.where(far, 0.0, e)
    return like(e, heard) * float(np.sqrt((e ** 2).mean())), int(far.sum())


def nearest(y, channels):
    """The take without a Mod that y is like: (samples that differ by channel, frames, that take, y), the fewest differences in these channels."""
    return min((differ(w, y) for w in WITHOUT), key=lambda v: sum(v[0][c] for c in channels))


def same(takes, channels, name, playing, strict=False):
    """Each of these takes with a Mod is one that Engine plays without it. playing(False) takes the Mod away. strict: nothing but the same to the last bit."""
    clean, said, right = 0, [], True
    for y in takes:
        best = nearest(y, channels)
        for _ in range(8):  # one that Engine plays seldom: play without the Mod until its twin comes
            if not sum(best[0][c] for c in channels):
                break
            playing(False)
            WITHOUT.append(deck_take(1))
            best = nearest(y, channels)
        d, m_, x, z = best
        off = [c for c in channels if d[c]]
        if not off:
            clean += 1
            said.append("%d frames the same" % m_)
            continue
        np.savez_compressed("%s/odd-%d.npz" % (a.out, len(glob.glob(a.out + "/odd-*.npz"))), engine=x, take=z)
        parts, lost = follow(x, z, list(channels))
        if not strict and lost <= 8192 and len(parts) < 6:
            clean += 1
            said.append("%d frames the same, the song slipped in time: %s, %d frames at the seams" % (m_ - lost, ", ".join("%+d from %.3f s" % (g, f / hz) for f, _, g in parts[1:]), lost))
            continue
        e = z.astype(np.int64) - x
        first = int(np.argmax((e[:, off] != 0).any(1)))
        if PAIR * 2 in channels:  # a silent Mod: there is nothing of it to look for
            in_it, single, seen_ = 0.0, int((np.abs(e[:, off]) > OWN).any(1).sum()), 1e9
        else:
            heard = e[:, PAIR * 2]
            in_it, single = (max(v) for v in zip(*(leak(e[:, c], heard) for c in off)))
            # and would it be seen? Three steps of 24 bit of it, put there on purpose
            seen_ = leak(e[:, off[0]] + np.round(np.roll(heard, 5000) * 384.0 / np.sqrt((heard.astype(np.float64) ** 2).mean())), heard)[0]
        # Samples that are far off are left out of the measure; that it still sees the Mod is what seen_ says of this very take.
        ok = not strict and in_it < 64 and single < 0.1 * m_ and seen_ > 256  # 128 steps are one of 24 bit; two takes without a Mod give 20 to 30
        right = right and ok
        said.append("%d frames, the first %.2f s the same, then Engine's own drift: samples that differ %s, %d of them single ones; of the Mod at the most 2^%.1f of full scale (three steps of 24 bit put in: 2^%.1f)"
                    % (m_, first / hz, {c: d[c] for c in off}, single, math.log2(max(in_it, 1e-3)) - 31, math.log2(seen_) - 31))
    check(right and clean * 2 >= len(takes) and all(differ(WITHOUT[0], y)[1] > hz * 3 for y in takes), name, "; ".join(said) + " (%d takes without)" % len(WITHOUT))


deck_take(1, 2.0)  # Engine glides its levels to where they were put
WITHOUT += [deck_take(n) for n in (1, 2, 3)]
one = WITHOUT[0]
check(any(not any(differ(p, q)[0].values()) for i, p in enumerate(WITHOUT) for q in WITHOUT[:i]) and rms(one[:, 0]) > 0.01,
      "without a Mod Engine plays the same song twice to the last bit", "samples that differ from the first take: %s" % [differ(one, v)[0] for v in WITHOUT[1:]])
at = frames()
time.sleep(1.5)
STILL = [int(v) for v in np.abs(all_pairs(at, frames() - at).astype(np.int64)).max(0)]
say("INFO", "what the outputs have while nothing plays, in steps of 2^-31", STILL)


def still(x):
    """The other outputs are what they are without a Mod while nothing plays."""
    return bool((np.abs(x.astype(np.int64)).max(0)[OTHERS] <= np.array(STILL)[OTHERS]).all()) and max(STILL) <= 1

# ---- the DJ allows it ----
check(not api({"id": MOD, "action": "sound", "on": True}).get("error"), "allowed")
check(word() == "on" and listed() == "1 %s\n" % MOD, "the Mod is told, at the lowest level", listed())
api({"id": MOD, "action": "sound", "level": 10})
check(until(reader, lambda v: v is not None, 4) is not None, "the reader is there")
silent = [deck_take(n) for n in (4, 1, 2)]
same(silent, range(a.channels), "allowed and silent: every output, the headphones too, is the same to the last bit",
     lambda on: api({"id": MOD, "action": "sound", "on": on}))
WITHOUT += silent  # a silent Mod puts nothing anywhere, so what Engine plays beside it is as good to compare with
api({"id": MOD, "action": "sound", "on": True})
until(reader, lambda v: v is not None, 4)
noise = r.integers(-6000, 6000, (48000 * 4, 2)).astype("<i2").tobytes()
loop = lambda at: (noise + noise)[(at * 4) % len(noise):(at * 4) % len(noise) + 1024]
m = None


def playing(on):
    """The Mod plays its noise, or does not."""
    global m
    if on:
        m = Mod(loop)
        time.sleep(1.0)
    elif m:
        m.finish()
        m = None
        time.sleep(0.5)


playing(True)
with_mod = [deck_take(n) for n in (4, 1, 2, 3)]
same(with_mod, OTHERS, "a Mod plays: every other output is the same to the last bit", playing)
there_ = []
for y in with_mod:
    d, m_, x, z = nearest(y, OTHERS)
    there_.append((d[PAIR * 2] / m_, rms((z[:, PAIR * 2].astype(np.int64) - x[:, PAIR * 2]).astype(np.float64))))
check(all(n > 0.5 and v > 0.0005 for n, v in there_), "and it is in the headphones each time", "%s of full scale on top of the cue" % ", ".join("%.4f" % v for _, v in there_))

# The same with the official track sound: Engine reads the song itself, and there is no second filter and no guard that changes a take. So here every take has
# to be the same to the last bit, all four of them.
playing(False)
ui("trackSound=stock")
time.sleep(2.5)
deck_take(1, 2.0)
WITHOUT[:] = [deck_take(n) for n in (1, 2, 3)]
playing(True)
same([deck_take(n) for n in (4, 1, 2, 3)], OTHERS, "and with the official track sound every take is, without an exception", playing, strict=True)
playing(False)
ui("trackSound=clean")
time.sleep(2.5)
playing(True)

# ---- the decks stand still, and everything is switched ----
at = frames()
turns = []
for path, field, values in ((M + "Zone/Active", "state", (True, False, True, False)), (M + "Zone/SendToCue", "state", (True, False)), (M + "Booth/Volume/Level", "value", (0.2, 1.0)),
                            (M + "Output/Volume/Level", "value", (0.3, 1.0)), (M + "Cue/CueMix/Split", "state", (True, False)), (M + "Cue/CueMix/Blend", "value", (1.0, 0.5, 0.0)),
                            ("/Engine/Mixer/Channel1/PFL", "state", (False, True)), ("/Client/Preferences/SendMicBooth", "state", (True, False)), ("/Client/Preferences/SendMicToZone", "state", (True, False)),
                            ("/Client/Preferences/SendMicToHeadphones", "state", (True, False)), ("/Client/Preferences/CueSolo", "state", (True, False)), ("/Client/Preferences/MonoStereo", "state", (True, False)),
                            (M + "Cue/CueMix/InvertSplit", "state", (True, False)), (KNOB, "value", (1.0, 0.5))):
    if not there(path):
        continue
    for v in values:
        put(path, v, field)
        time.sleep(0.25)
    turns.append(path.split("/", 3)[-1])
x = all_pairs(at, frames() - at)
check(still(x) and rms(x[:, PAIR * 2]) > 0.001, "nothing plays but the Mod, and every switch is turned: all other outputs are digital silence",
      "%d frames; %s" % (len(x), ", ".join(turns)))
if a.board not in ("JC11", "JC11S"):
    ui("headphoneGain=6")
    time.sleep(2)
    ui("headphoneGain=0")
    time.sleep(2)
    x = all_pairs(at, frames() - at)
    check(still(x), "also while Headphone Gain is turned")

# ---- Engine's own recording ----
rec = lambda: js("Planck.recordingViewController.state")
NAMES = ["DriveSelect", "Ready", "Recording", "Paused", "Stopped", "ClearPrompt", "FilenamePrompt", "Result", "Normalising"]
state = lambda: js("%s.filter(n => RecordingViewStateController[n] === Planck.recordingViewController.state)[0] || ''" % json.dumps(NAMES))
event = lambda n: js("(Planck.recordingViewController.processEvent(RecordingViewStateController[%s]), 1)" % json.dumps(n))
try:
    put("/GUI/RecordingView", True, "state")
    until(state, lambda v: v in ("DriveSelect", "Ready"), 10)
    if state() == "DriveSelect":
        put("/Client/Librarian/DevicesController/RecordingDevices", "/media/STICK", "string")
    until(state, lambda v: v == "Ready", 15)
    m.finish()
    event("Start")
    if check(until(state, lambda v: v == "Recording", 15) == "Recording", "Engine records"):
        at = frames()
        time.sleep(3.0)  # nothing plays: what is a recording of nothing?
        m = Mod(loop)
        time.sleep(4.0)  # only the Mod
        js("load('/media/STICK/music/bits-1.wav', 1)")
        until(lambda: js("deck(1)"), lambda v: v["loaded"], 60, 0.3)
        time.sleep(1.0)
        play(True)
        time.sleep(3.0)
        play(False)
        fed = (frames() - at) / hz
        # A mixer chip mixes for the room on these, and Engine records what comes back from it on the sound input: the bench has no chip, so the song is
        # not in the file, and a tone that is sent into the input is.
        returns = a.board in ("JC11", "JC11S", "JP11", "JP11S", "JC16")
        if returns:
            with open(a.root + "/tmp/mic.new", "wb") as f:
                f.write((0.25 * 2147483647 * np.sin(2 * np.pi * 1000 * np.arange(int(1.5 * hz)) / hz)).astype("<i4").tobytes())
            os.rename(a.root + "/tmp/mic.new", a.root + "/tmp/mic.raw")
            time.sleep(2.5)
        event("Stop")
        until(state, lambda v: v not in ("Recording", "Paused"), 15)
        if state() == "Stopped":
            event("Save")
        until(state, lambda v: v == "FilenamePrompt", 10)
        put(M + "Recorder/FileName", "mod-sound", "string")
        event("OK")
        until(state, lambda v: v == "Result", 60)
        found = glob.glob(a.root + "/media/STICK/**/mod-sound*.wav", recursive=True)
        if check(found, "the recording is on the drive", found):
            raw = open(found[0], "rb").read()
            fmt = raw[raw.index(b"fmt ") + 8:][:16]
            ch, sr_, bits = struct.unpack("<H", fmt[2:4])[0], struct.unpack("<I", fmt[4:8])[0], struct.unpack("<H", fmt[14:16])[0]
            data = raw[raw.index(b"data") + 8:]
            frame = ch * bits // 8
            data = np.frombuffer(data[:len(data) // frame * frame], dtype=np.uint8).reshape(-1, ch, bits // 8).astype(np.int64)
            data = sum(data[:, :, k] << 8 * k for k in range(bits // 8))
            data = np.where(data >= 1 << bits - 1, data - (1 << bits), data).astype(np.float64)
            part = lambda f, t_: data[int(f * sr_):int(min(t_, 1e4) * sr_)]
            nothing, only_mod, whole, sent = part(0.2, 2.8), part(3.5, 6.6), np.abs(part(0, fed - 0.3)).max(), np.abs(part(fed - 0.3, 1e4)).max()
            level = lambda v: np.sqrt((v ** 2).mean(0))
            heard = all_pairs(at + int(3.5 * hz), int(3.1 * hz))[:, PAIR * 2]  # what the headphones had at that time
            t_ = np.arange(int(3.1 * sr_)) * hz / sr_  # at the rate of the file, which is not always the sound card's
            heard = np.interp(t_, np.arange(len(heard)), heard.astype(np.float64))
            alike = max(like(only_mod[:, c], heard) for c in range(ch)) if only_mod.any() else 0.0
            # and would it be seen? Half a step of it, put there on purpose, 0.2 s later than it was heard
            leak = only_mod[:, 0] + np.resize(np.roll(heard, sr_ // 5), len(only_mod)) * 0.5 / np.sqrt((heard ** 2).mean())
            seen_ = like(leak, heard)
            # Engine dithers the file: a recording of nothing is a noise of a few of its smallest steps
            quiet = np.abs(nothing).max() <= 16 and np.abs(only_mod).max() <= 16 and (np.abs(level(only_mod) - level(nothing)) <= 0.03 * level(nothing) + 0.01).all()
            check(quiet and alike < 0.03 and seen_ > 0.06 and rms(heard) > 0.001 and (whole <= 16 and sent > 1 << 19 if returns else whole > 1000),
                  "the recording is the same noise of its smallest steps while only the Mod plays as while nothing does; then it has " + ("what is sent into the sound input" if returns else "the song"),
                  "in steps of %d bit: nothing %s, only the Mod %s, the loudest of them %d and %d, of the song %d, after it %d; like what the headphones had: %.3f (with half a step of it put in: %.3f); %.1f s, %d Hz"
                  % (bits, level(nothing).round(3), level(only_mod).round(3), np.abs(nothing).max(), np.abs(only_mod).max(), whole, sent, alike, seen_, len(data) / sr_, sr_))
        event("OK")
except RuntimeError as e:
    say("FAIL", "the recorder could not be worked", e)
put("/GUI/RecordingView", False, "state")
m.finish()

# ---- as loud as the DJ's cue ----
api({"id": MOD, "action": "sound", "level": 10})
js("load('/media/STICK/music/tone.wav', 1)")
until(lambda: js("deck(1)"), lambda v: v["loaded"], 60, 0.3)
time.sleep(1.0)
settings = [("knob %s" % k, k, None) for k in ((1.0, 0.75, 0.5, 0.25, 0.1) if there(KNOB) else (None,))]
if a.board not in ("JC11", "JC11S"):
    settings += [("Headphone Gain %+d dB" % g, 0.5, g) for g in (6, -10)]


def set_to(k, g):
    if k is not None and there(KNOB):
        put(KNOB, k)
    if g is not None:
        ui("headphoneGain=%d" % g)
        time.sleep(2.0)


play(True)
time.sleep(0.8)
cue = []
for name, k, g in settings:
    set_to(k, g)
    cue.append(mean(phones()))
set_to(0.5, 0 if a.board not in ("JC11", "JC11S") else None)
play(False)
time.sleep(0.5)
m = Mod(lambda at: tone(440.0, 0.25, 256, at))
time.sleep(1.0)
off = []
for (name, k, g), c in zip(settings, cue):
    set_to(k, g)
    off.append((name, round(db(mean(phones()), c), 2), round(c, 5)))
set_to(0.5, 0 if a.board not in ("JC11", "JC11S") else None)
check(all(abs(o[1]) < 0.1 and o[2] > 0.0001 for o in off), "level 10: a tone from the Mod is as loud as the same tone from a deck in the cue", "difference in dB, cue level: %s" % off)
if there(KNOB):
    put(KNOB, 0.0)
    x = phones()
    check(np.abs(x).max() * 2147483648 <= 1, "the knob at zero: nothing")
    put(KNOB, 0.5)
api({"id": MOD, "action": "sound", "level": 1})
time.sleep(0.6)
low = db(mean(phones()), cue[2] if there(KNOB) else cue[0])
check(abs(low + 27) < 0.5, "level 1 is 27 dB lower", "%.2f dB" % low)
api({"id": MOD, "action": "sound", "level": 10})
time.sleep(0.6)
c0 = reader()
time.sleep(5)
say("INFO", "the reader's share of one core while it plays", "%.1f %%" % ((reader() - c0) / 5 * 100))
m.finish()
time.sleep(0.5)

# ---- how late, and does it click ----
cut = {}
mark = lambda at: bytes(1024) if at < 48000 else tone(440.0, 0.25, 256, at)
ON_TIME = 14  # ms a live sound may come late and still be played without a gap: what the guide promises, and test_mod_sound.c proves over an hour


def on_time(run_):
    """run_() with a live sound says something only if this program itself was not late: the host is shared. Up to four times."""
    for n in range(4):
        v = run_()
        if m.behind <= ON_TIME:
            break
        say("INFO", "this program was late itself, so once more", "%.1f ms, %d pieces found no room at first" % (m.behind, m.refused))
        time.sleep(1.0)
    return v


def marked(wait):
    global m
    at = frames()
    m = Mod(mark, wait)
    time.sleep(2.2)
    x = pcm(at, frames() - at, PAIR)
    m.finish()
    return at, x


for wait in (True, False):
    at, x = marked(True) if wait else on_time(lambda: marked(False))
    gone = next((t_ for n, t_ in m.stamps if n >= 48000 + 256), None)  # when the first sound was in the pipe
    if gone is None or not np.abs(x[:, 0]).max() > 0.0001:
        say("FAIL", "the sound did not arrive", "%d frames written in %d pieces, %r, the pipe %s, the list %r, loudest %.6f" % (m.frames, len(m.stamps), m.end, os.path.exists(PIPE), listed(), np.abs(x[:, 0]).max()))
        cut[wait] = -1
        continue
    onset = at + int(np.argmax(np.abs(x[:, 0]) > 0.0001))
    t = times()
    b = t[np.searchsorted(t[:, 0], onset, "right") - 1]
    heard = b[2] / 1e9 - (int(b[0]) + int(b[1]) - onset) / hz
    cut[wait] = round((heard - gone) * 1000, 1)
    time.sleep(0.6)
check(all(0 < v < 100 for v in cut.values()), "from the Mod to the socket in less than 100 ms", "a Mod that waits for the pipe: %s ms, a live sound: %s ms" % (cut[True], cut[False]))

SECONDS = float(os.environ.get("MOD_SECONDS", "30"))
step = 2 * np.pi * 440 / hz
for wait, what in ((True, "a Mod that writes as fast as it may"), (False, "a live sound on a clock of its own (%s ppm beside the card's)" % os.environ.get("SFX_PPM", "0"))):
    def steady():
        global m
        m = Mod(lambda at: tone(440.0, 0.25, 256, at), wait)
        time.sleep(1.5)
        at = frames()
        time.sleep(SECONDS)
        x = pcm(at, frames() - at, PAIR)[:, 0]
        m.finish()
        return x
    x = steady() if wait else on_time(steady)
    e = np.abs(x[2:] - 2 * math.cos(step) * x[1:-1] + x[:-2]) / np.abs(x).max()
    check(e.max() < 0.003 and m.end in ("", "done") and not m.refused and m.behind <= ON_TIME, "%s: %.0f s without a click" % (what, SECONDS),
          "largest step beside the tone %.5f; late by %.1f ms at the most, %d pieces refused; %s" % (e.max(), m.behind, m.refused, m.end))
    time.sleep(0.6)

# ---- Mods that behave badly ----
if there(KNOB):
    put(KNOB, 1.0)
time.sleep(0.3)
play(True)
bang = np.where(r.random((48000, 2)) < 0.5, -32768, 32767).astype("<i2").tobytes()
m = Mod(lambda at: (bang + bang)[(at * 4) % len(bang):(at * 4) % len(bang) + 1024])
time.sleep(1.0)
x = phones(1.0)
check(np.abs(x).max() <= 0.9881, "noise at full level on top of the cue, the knob at full: under the ceiling", "%.4f" % np.abs(x).max())
play(False)
at = frames()
n0, t0 = m.frames, time.time()
time.sleep(4)
check(abs((m.frames - n0) / 48000 / (time.time() - t0) - 1) < 0.05, "a Mod that writes without an end gets rid of one second of sound in a second", "%.3f" % ((m.frames - n0) / 48000 / (time.time() - t0)))
say("INFO", "noise at full level alone", "%.3f of full scale in the mean, %.3f at the most" % (mean(pcm(at, frames() - at, PAIR)), np.abs(pcm(at, frames() - at, PAIR)).max()))
m.stop = True
m.join(3)
time.sleep(0.5)
x = phones(0.4)
check(np.abs(x).max() * 2147483648 <= 1, "it is stopped in the middle: silence")
if there(KNOB):
    put(KNOB, 0.5)
one_, two_ = Mod(lambda at: tone(440.0, 0.25, 256, at)), Mod(lambda at: tone(550.0, 0.25, 256, at))
time.sleep(1.5)
x = phones(0.6)
check(0 < np.abs(x).max() < 0.9881, "two programs in one pipe: a mixture, no louder than one", "%.4f" % np.abs(x).max())
two_.finish()
before = os.stat(PIPE).st_ino
install("1.1.0")
time.sleep(1.0)
x = phones(0.4)
check(os.stat(PIPE).st_ino == before and word() == "on" and np.abs(x).max() > 0.001, "an update of the Mod: allowed as before, and what plays goes on")
at = frames()
check(not api({"id": MOD, "action": "sound", "on": False}).get("error"), "the DJ switches it off")
one_.join(3)
time.sleep(1.0)
x = pcm(at, frames() - at, PAIR)[:, 0]
last = int(np.max(np.nonzero(np.abs(x) * 2147483648 > 1)[0])) if (np.abs(x) * 2147483648 > 1).any() else 0
check(one_.end == "EPIPE" and word() == "off" and not os.path.exists(SOUND + MOD), "the Mod is told, its pipe is gone", one_.end)
e = np.abs(np.diff(x)) / max(np.abs(x).max(), 1e-9)
check(last / hz < 0.6 and e.max() < step * 1.1, "silence %.2f s later, with a fade" % (last / hz), "largest step %.4f, the tone's own %.4f" % (e.max(), step))
check(until(reader, lambda v: v is None, 3) is None, "the reader has ended")

if os.environ.get("MOD_HELPER"):
    api({"id": MOD, "action": "sound", "on": True})
    time.sleep(1.5)
    at = frames()
    code = os.system("chroot '%s' /usr/bin/env ENGINEX_MOD_SOUND=/run/enginex/mod-sound/%s/pipe ENGINEX_MOD_SOUND_STATE=/run/enginex/mod-sound/.state/%s /data/enginex/mods/%s/bin/helper play /data/enginex/mods/%s/hello.wav" % (a.root, MOD, MOD, MOD, MOD))
    time.sleep(0.6)
    x = pcm(at, frames() - at, PAIR)[:, 0]
    played = np.count_nonzero(np.abs(x) > 1e-6) / hz
    check(code == 0 and abs(played - 3.0) < 0.05, "the example of the authors' guide plays its WAV file", "%.2f s of 3 s" % played)
    env = open(a.root + "/tmp/mod-env").read()
    check("ENGINEX_MOD_SOUND=/run/enginex/mod-sound/%s/pipe" % MOD in env and "on\npipe" in env, "the Mod's script finds the pipe and the word when it starts", env.replace("\n", " "))
check(not api({"id": MOD, "action": "uninstall"}).get("error"), "the Mod is removed")
install("1.0.0")
api({"id": MOD, "enabled": True})
check(word() == "off" and not listed(), "installed anew: nobody has allowed it", word())
check(os.path.exists(a.root + "/proc/%d" % a.engine) or os.path.exists("/proc/%d" % a.engine), "Engine is still running")
log = open(a.out + "/engine.log", errors="replace").read()
say("INFO", "what the hook said", [l[17:] for l in log.splitlines() if "Mod sound" in l][:8])
print("%d failure(s)" % failures)
sys.exit(1 if failures else 0)
