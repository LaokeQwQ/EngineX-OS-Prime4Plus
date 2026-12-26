#!/usr/bin/env python3
"""Never shipped: makes the music of the demo films (clip-recorder.sh). Every note is computed here from sines and noise, every name is
invented, so the films show and play nothing that belongs to somebody.

  clip_music.py <out> [number ...]            <nn>-<slug>.wav and .json (BPM, key, where each section starts), about 30 s and 1.9 GB of memory a song
  clip_covers.py <out>/covers                 the covers
  clip_music.py --pack <out> <library>        songs/*.json, tracks/*.mp3 with tags and cover, covers/*.jpg: what clip_service.py and
                                              clip_rekordbox_drive.py read
"""
import glob
import json
import os
import shutil
import subprocess
import sys

import numpy as np
from scipy.io import wavfile
from scipy.signal import butter, fftconvolve, sosfilt

SR = 44100
TAU = 2 * np.pi
NOTE = {n: i for i, n in enumerate(["C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"])}


def hz(m):
    return 440.0 * 2 ** ((m - 69) / 12)


def band(x, lo=None, hi=None, order=2):
    ny = SR / 2
    if lo and hi:
        s = butter(order, [lo / ny, hi / ny], "band", output="sos")
    elif lo:
        s = butter(order, lo / ny, "high", output="sos")
    else:
        s = butter(order, hi / ny, "low", output="sos")
    return sosfilt(s, x, axis=0)


def adsr(n, a, d, s, r):
    """n samples of held note, plus the release."""
    a, d, r = int(a * SR) + 1, int(d * SR) + 1, int(r * SR) + 1
    t = np.arange(n, dtype=np.float32)
    e = np.where(t < a, t / a, s + (1 - s) * np.exp(-(t - a) / d * 3))
    last = e[-1] if n else 0
    return np.concatenate([e, last * np.exp(-np.arange(r) / r * 5)]).astype(np.float32)


# ------------------------------------------------------------------ drums
def kick(rng, tone=50, sweep=130, length=.34, click=.35, drive=1.6):
    n = int(length * 1.6 * SR)
    t = np.arange(n) / SR
    f = tone + sweep * np.exp(-t * 38) + 900 * np.exp(-t * 420)
    x = np.sin(TAU * np.cumsum(f) / SR) * np.exp(-t / length * 2.6)
    x += click * band(rng.normal(0, 1, n), 2500) * np.exp(-t * 700)
    x = np.tanh(x * drive) / np.tanh(drive)
    x[-400:] *= np.linspace(1, 0, 400)
    return x


def snare(rng, tone=190, length=.17, snap=1.0):
    n = int(length * 2.4 * SR)
    t = np.arange(n) / SR
    body = np.sin(TAU * np.cumsum(tone * (1 + .6 * np.exp(-t * 70))) / SR) * np.exp(-t / length * 4)
    nz = band(rng.normal(0, 1, n), 1300, 9500) * np.exp(-t / length * 3)
    return np.tanh(body * .8 + nz * .65 * snap)


def clap(rng, length=.16):
    n = int(length * 3 * SR)
    t = np.arange(n) / SR
    e = np.zeros(n)
    for d in (0, .011, .022):
        k = int(d * SR)
        e[k:] += np.exp(-(t[:n - k]) * 190) * .7
    k = int(.03 * SR)
    e[k:] += np.exp(-t[:n - k] / length * 3.2)
    return np.tanh(band(rng.normal(0, 1, n), 900, 6500) * e * 1.5)


def hat(rng, length=.035, tone=1.0):
    n = int(max(length * 5, .06) * SR)
    t = np.arange(n) / SR
    metal = sum(np.sign(np.sin(TAU * f * tone * t + p)) for f, p in
                ((3170, 0), (4283, 1), (5391, 2), (6741, .5), (8011, 1.5), (9137, 2.4)))
    x = band(rng.normal(0, 1, n) * .8 + metal * .16, 7200) * np.exp(-t / length)
    return x * .8


def rim(rng):
    n = int(.07 * SR)
    t = np.arange(n) / SR
    return (np.sin(TAU * 1720 * t) + .6 * np.sin(TAU * 830 * t)) * np.exp(-t * 95) * .6


def conga(rng, f=210):
    n = int(.3 * SR)
    t = np.arange(n) / SR
    x = np.sin(TAU * np.cumsum(f * (1 + .25 * np.exp(-t * 60))) / SR) * np.exp(-t * 15)
    return x * .8 + band(rng.normal(0, 1, n), 900, 4000) * np.exp(-t * 160) * .3


def shaker(rng):
    n = int(.09 * SR)
    t = np.arange(n) / SR
    return band(rng.normal(0, 1, n), 5200, 12500) * np.sin(np.pi * np.clip(t / .085, 0, 1)) ** 2 * .55


def crash(rng):
    n = int(2.8 * SR)
    t = np.arange(n) / SR
    return band(rng.normal(0, 1, n), 3800) * np.exp(-t * 1.7) * .5


# ------------------------------------------------------------------ pitched sounds (sums of sines: no aliasing)
_cache = {}


def saw(f, n, cut, env=None, detune=(0,), odd=False, res=0.0, top=13000, seed=0):
    """A saw or square through a low-pass whose cut-off may move (cut: Hz or one value per 64 samples)."""
    key = (round(f, 3), n, repr(cut if np.isscalar(cut) else (float(cut[0]), float(cut[-1]), len(cut), float(np.sum(cut)))),
           detune, odd, res, seed)
    if key in _cache:
        return _cache[key]
    t = np.arange(n, dtype=np.float64) / SR
    c = np.full(n, float(cut)) if np.isscalar(cut) else np.interp(np.arange(n), np.arange(len(cut)) * 64, cut)
    out = np.zeros(n, np.float32)
    cinv = (1 / c).astype(np.float32)
    kmax = int(min(top, float(np.max(c)) * 3.2) / f)
    kmax = max(1, min(kmax, 70))
    rg = np.random.default_rng(seed + int(f * 10))
    for d in detune:
        fd = f * 2 ** (d / 1200)
        ph = rg.uniform(0, 1) if len(detune) > 1 else 0
        turn = ((fd * t + ph) % 1.0).astype(np.float32) * np.float32(TAU)
        for k in range(1, kmax + 1, 2 if odd else 1):
            r = np.float32(k * fd) * cinv
            r2 = r * r
            g = 1 / np.sqrt(1 + r2 * r2)
            if res:
                g = g * (1 + np.float32(res) * np.exp(-((r - 1) / np.float32(.22)) ** 2))
            out += np.sin(turn * np.float32(k)) * g * np.float32(1 / k)
    out = (out / (np.sqrt(len(detune)) * 1.4)).astype(np.float32)
    if sum(map(len, _cache.values())) > 4e7:   # 160 MB
        _cache.clear()
    _cache[key] = out
    return out


def curve(n, start, end, tau):
    t = np.arange(n // 64 + 2) * 64 / SR
    return end + (start - end) * np.exp(-t / tau)


def fm(f, n, ratio=1.0, idx=1.6, decay=.6, bell=.12):
    t = np.arange(n) / SR
    m = np.sin(TAU * f * ratio * t) * idx * np.exp(-t / decay)
    x = np.sin(TAU * f * t + m) + bell * np.sin(TAU * f * 14 * t) * np.exp(-t * 14)
    return x


VOWEL = {  # formants of a singing voice: (Hz, gain, width)
    "a": ((800, 1, 90), (1150, .55, 110), (2900, .22, 160), (3900, .1, 220)),
    "o": ((450, 1, 80), (800, .45, 95), (2830, .12, 160), (3800, .08, 220)),
    "e": ((400, 1, 75), (1700, .32, 120), (2600, .24, 170), (3700, .1, 220)),
    "i": ((300, 1, 65), (2300, .28, 130), (3000, .26, 170), (3700, .12, 220)),
    "u": ((340, 1, 65), (650, .3, 90), (2700, .06, 170), (3500, .04, 220)),
}
SOFT = {"n": (.055, 260), "l": (.045, 380), "m": (.06, 230), "y": (.05, 300), "w": (.06, 300)}
HARD = {"s": (.085, 4500, 11000), "t": (.03, 3000, 9000), "h": (.07, 900, 5000), "k": (.03, 1400, 5000),
        "d": (.022, 1800, 6000)}


def sing(rng, notes, total):
    """notes: (start s, length s, midi, syllable, loudness). One voice that glides from note to note."""
    n = int(total * SR)
    step = 128
    m = n // step + 2
    pitch = np.zeros(m)
    amp = np.zeros(m)
    fm_t = np.zeros((m, 4, 3))
    fm_t[:] = np.array(VOWEL["a"])
    air = np.zeros(n)
    last = notes[0][2]
    for (st, ln, midi, syl, vel) in notes:
        a, b = int(st * SR / step), min(m, int((st + ln) * SR / step))
        if b - a < 3:
            continue
        x = np.arange(b - a) * step / SR
        glide = midi + (last - midi) * np.exp(-x / .028) if abs(last - midi) < 13 else np.full(b - a, float(midi))
        scoop = -.55 * np.exp(-x / .05)
        vib = .23 * np.clip((x - .22) / .3, 0, 1) * np.sin(TAU * 5.4 * x)
        pitch[a:] = midi
        pitch[a:b] = glide + scoop + vib
        cons, vow = syl[0], syl[-1]
        e = np.clip(x / .03, 0, 1) * np.clip((x[-1] - x) / .07, 0, 1) * (1 - .25 * np.clip(x / max(x[-1], .01), 0, 1))
        form = np.array(VOWEL[vow])
        fm_t[a:] = form
        if len(syl) > 2:   # a glide inside the syllable: "nai" = a -> i
            w = np.clip((x / x[-1] - .45) / .45, 0, 1)[:, None, None]
            fm_t[a:b] = np.array(VOWEL[syl[1]]) * (1 - w) + form * w
        if cons in SOFT:
            d, f1 = SOFT[cons]
            w = np.clip(x / d, 0, 1)
            e = e * (.35 + .65 * w)
            fm_t[a:b, 0, 0] = f1 + (fm_t[a:b, 0, 0] - f1) * w
            fm_t[a:b, 1:, 1] *= (.25 + .75 * w)[:, None]
        elif cons in HARD:
            d, lo, hi = HARD[cons]
            k = int(d * SR)
            p = max(0, a * step - int(k * .6))
            q = min(n, p + k)
            air[p:q] += (band(rng.normal(0, 1, k), lo, hi) * np.hanning(k))[:q - p] * vel * .5
        amp[a:b] = np.maximum(amp[a:b], e * vel)
        last = midi
    ker = np.hanning(9)
    ker /= ker.sum()
    amp = np.convolve(amp, ker, "same")
    for j in range(4):
        for q in range(3):
            fm_t[:, j, q] = np.convolve(np.pad(fm_t[:, j, q], 4, "edge"), ker, "valid")
    grid, full = np.arange(m) * step, np.arange(n)
    f0 = hz(np.where(pitch > 0, pitch, 60) + .04 * np.convolve(rng.normal(0, 1, m), np.ones(14) / 14, "same"))
    phase = TAU * np.cumsum(np.interp(full, grid, f0)) / SR
    a_full = np.interp(full, grid, amp)
    on = a_full > 1e-4
    out = np.zeros(n, np.float32)
    ph = (phase[on] % TAU).astype(np.float32)
    for k in range(1, 30):
        fk = f0 * k
        g = np.zeros(m)
        for j in range(4):
            g += fm_t[:, j, 1] / (1 + ((fk - fm_t[:, j, 0]) / (fm_t[:, j, 2] * 1.25)) ** 2)
        g *= k ** -.42 * (fk < 9000)
        out[on] += np.sin(np.float32(k) * ph) * np.interp(full[on], grid, g).astype(np.float32)
    breath = band(rng.normal(0, 1, n), 2200, 8000) * .035
    return out * a_full * .55 + breath * a_full + air * .55


# ------------------------------------------------------------------ rooms
def room(rng, length, lo=250, hi=7500, pre=.012):
    n = int(length * 1.3 * SR)
    t = np.arange(n) / SR
    x = rng.normal(0, 1, (n, 2)) * np.exp(-t / length * 6.9)[:, None]
    x = band(x, lo, hi)
    x = np.concatenate([np.zeros((int(pre * SR), 2)), x])
    return (x / np.sqrt((x ** 2).sum(0)).mean()).astype(np.float32)


def wet(x, ir):
    return np.stack([fftconvolve(x[:, i], ir[:, i])[:len(x)] for i in (0, 1)], 1)


def echo(x, sec, fb=.42, times=6):
    d = int(sec * SR)
    out = np.zeros_like(x)
    g = 1.0
    src = band(x, 350, 5000).astype(np.float32)
    for i in range(1, times + 1):
        g *= fb
        if d * i >= len(x):
            break
        s = src[:-d * i] * g
        if i % 2:
            out[d * i:, 0] += s[:, 0] * 1.3
            out[d * i:, 1] += s[:, 1] * .4
        else:
            out[d * i:, 0] += s[:, 0] * .4
            out[d * i:, 1] += s[:, 1] * 1.3
    return out


# ------------------------------------------------------------------ the song
MINOR = (0, 2, 3, 5, 7, 8, 10)
MAJOR = (0, 2, 4, 5, 7, 9, 11)


class Song:
    def __init__(self, spec, seed):
        self.__dict__.update(spec)
        self.rng = np.random.default_rng(seed)
        self.scale = MINOR if self.key.endswith("m") else MAJOR
        self.root = NOTE[self.key.rstrip("m")]
        self.bar = 240.0 / self.bpm
        self.st = self.bar / 16
        self.bars = sum(s[1] for s in self.form)
        self.n = int((self.bars * self.bar + 3.0) * SR)
        self.bus = {k: np.zeros((self.n, 2), np.float32) for k in ("drums", "bass", "other", "vocals")}
        self.send = {k: np.zeros((self.n, 2), np.float32) for k in ("drums", "other", "vocals")}
        self.duck = np.ones(self.n, np.float32)
        self.chordnotes = [self.chord(d) for d in self.prog]

    def deg(self, d, octave):
        o, i = divmod(d, 7)
        return 12 * (octave + 1 + o) + self.root + self.scale[i]

    def chord(self, d):
        size = self.__dict__.get("stack", (0, 2, 4, 6))
        notes = [self.deg(d + k, 3) for k in size]
        lo = 12 * 4 + 5          # keep every chord in the same part of the keyboard
        notes = [x - 12 if x > lo + 13 else x for x in notes]
        notes = [x + 12 if x < lo - 2 else x for x in notes]
        return sorted(notes)

    def put(self, bus, t, x, g=1.0, pan=0.0, send=0.0):
        a = int(t * SR)
        if a < 0 or a >= self.n:
            return
        x = x[:self.n - a]
        if x.ndim == 1:
            l, r = np.cos((pan + 1) * np.pi / 4) * 1.414, np.sin((pan + 1) * np.pi / 4) * 1.414
            x = np.stack([x * l, x * r], 1)
        self.bus[bus][a:a + len(x)] += x * g
        if send:
            self.send[bus][a:a + len(x)] += x * g * send

    def swing_t(self, s):
        return s * self.st + (self.swing * self.st if s % 2 else 0)

    # one pass over the bars
    def make(self):
        rng = self.rng
        k = kick(rng, **self.kick)
        kit = {
            "clap": clap(rng), "snare": snare(rng, tone=self.__dict__.get("snare_tone", 190)),
            "ch": hat(rng, .03), "ch2": hat(rng, .022, 1.1), "oh": hat(rng, .13, .95), "rim": rim(rng),
            "shk": shaker(rng), "c1": conga(rng, 205), "c2": conga(rng, 290), "c3": conga(rng, 155),
        }
        gains = {"clap": .42, "snare": .5, "ch": .2, "ch2": .15, "oh": .2, "rim": .26, "shk": .22, "c1": .3, "c2": .26, "c3": .32}
        pans = {"ch": .18, "ch2": -.25, "oh": .1, "rim": -.3, "shk": .35, "c1": -.35, "c2": .38, "c3": .05}
        sends = {"clap": .3, "snare": .22, "rim": .4, "c1": .2, "c2": .25, "c3": .2, "oh": .06}
        bar0 = 0
        cr = crash(rng)
        self.vocal_notes = []
        for si, (name, bars, on, lift) in enumerate(self.form):
            on = set(on.split())
            nxt = self.form[si + 1][0] if si + 1 < len(self.form) else ""
            if name in ("drop", "main") and bar0:
                self.put("drums", bar0 * self.bar, cr, .55, send=.2)
            for b in range(bars):
                t0 = (bar0 + b) * self.bar
                pos = b / max(1, bars)
                fill = (b % 8 == 7) or b == bars - 1
                # drums
                for part, pat in self.drums.items():
                    if part not in on and not (part == "clap" and "clap" in on):
                        continue
                    p = pat[(bar0 + b) % len(pat)] if isinstance(pat, (list, tuple)) else pat
                    for s, ch in enumerate(p.replace(" ", "")):
                        if ch in ".-":
                            continue
                        v = int(ch) / 9
                        if part == "kick" and fill and s >= 12 and name != "intro":
                            continue
                        t = t0 + self.swing_t(s)
                        if part == "kick":
                            self.put("drums", t, k, .82 * v)
                            self.pump(t, v)
                        else:
                            v *= rng.uniform(.88, 1.06)
                            self.put("drums", t, kit[part], gains[part] * v, pans.get(part, 0), sends.get(part, 0))
                if fill and "kick" in on and name != "intro":
                    for s, v in ((12, .55), (13, .4), (14, .7), (15, .85)):
                        if rng.random() < .75:
                            self.put("drums", t0 + self.swing_t(s), kit["snare" if s > 13 else "clap"], .34 * v, send=.25)
                # build: a roll that gets faster, and rising noise
                if name == "build":
                    div = 4 if pos < .5 else (8 if pos < .75 else 16)
                    for s in range(div):
                        self.put("drums", t0 + s * self.bar / div, kit["snare"], .16 + .3 * (pos + s / div / bars), send=.2)
                ch = self.chordnotes[((bar0 + b) // self.hold) % len(self.chordnotes)]
                dg = self.prog[((bar0 + b) // self.hold) % len(self.prog)]
                openness = round(6 * (lift[0] + (lift[1] - lift[0]) * (pos + .5 / bars))) / 6
                if "bass" in on:
                    self.play_bass(t0, dg, openness, bar0 + b)
                if "chords" in on:
                    self.play_chords(t0, ch, openness, bar0 + b)
                if "pad" in on and (bar0 + b) % self.hold == 0:
                    self.play_pad(t0, ch, openness, self.hold)
                if "arp" in on:
                    self.play_arp(t0, ch, openness, bar0 + b)
                if "voice" in on:
                    self.plan_voice(t0, b, dg)
                if "chop" in on:
                    self.plan_chop(t0, b, ch)
            if name == "build" or (nxt in ("drop", "main") and bars >= 8):
                self.riser(bar0 * self.bar + max(0, bars - 4) * self.bar, 4 * self.bar)
            bar0 += bars
        if self.vocal_notes:
            v = sing(rng, self.vocal_notes, self.n / SR)
            v = np.tanh(band(v, 130) * 1.25)
            self.put("vocals", 0, v, .5)
            d = int(.013 * SR)     # a quiet double on each side
            wide = np.stack([np.roll(v, d), np.roll(v, int(d * 1.7))], 1) * .13
            self.bus["vocals"] += wide
            self.send["vocals"] += self.bus["vocals"] * .5
        return self.mix()

    def pump(self, t, v):
        a = int(t * SR)
        n = min(int(self.pump_len * self.st * SR), self.n - a)
        if n <= 0:
            return
        x = np.arange(n) / n
        g = 1 - self.pump_depth * v * (1 - x) ** 1.4 * np.clip(np.arange(n) / 90, 0, 1)
        self.duck[a:a + n] = np.minimum(self.duck[a:a + n], g)

    def riser(self, t, length):
        n = int(length * SR)
        x = self.rng.normal(0, 1, n)
        out = np.zeros(n)
        parts = 12
        for i in range(parts):
            f = 500 * 2 ** (i / parts * 4)
            w = np.clip(1 - np.abs(np.linspace(0, parts, n) - i) / 1.6, 0, 1)
            out += band(x, f, min(f * 1.9, 18000)) * w
        self.put("other", t, out * np.linspace(0, 1, n) ** 2.2, .15, send=.3)

    def play_bass(self, t0, dg, op, bar):
        pat = self.bass["pat"]
        pat = pat[bar % len(pat)] if isinstance(pat, (list, tuple)) else pat
        pat = pat.replace(" ", "")
        for s, c in enumerate(pat):
            if c in ".-":
                continue
            ln = 1
            while s + ln < 16 and pat[s + ln] == "-":
                ln += 1
            off = {"0": 0, "8": 12, "5": 7, "7": 10, "3": 3 if self.scale is MINOR else 4}[c]
            m = self.deg(dg, 1) + off
            while m > self.bass.get("top", 45):
                m -= 12
            while m < 28:
                m += 12
            n = int(ln * self.st * SR * self.bass.get("gate", .85))
            f = hz(m)
            e = adsr(n, .004, .3, .75, .03)
            kind = self.bass["kind"]
            if kind == "sub":
                x = np.sin(TAU * f * np.arange(len(e)) / SR) + .18 * saw(f, len(e), 420)
            elif kind == "acid":
                x = saw(f, len(e), curve(len(e), 350 + 2600 * op, 260 + 300 * op, .09), res=2.2) * .8 + .5 * np.sin(TAU * f * np.arange(len(e)) / SR)
            elif kind == "reese":
                x = saw(f, len(e), 260 + 900 * op, detune=(-14, 0, 14)) * .8 + .75 * np.sin(TAU * f * np.arange(len(e)) / SR)
            else:
                x = saw(f, len(e), curve(len(e), 500 + 1500 * op, 240 + 260 * op, .12), odd=kind == "square") * .75 + .55 * np.sin(TAU * f * np.arange(len(e)) / SR)
            self.put("bass", t0 + self.swing_t(s), np.tanh(x * e * 1.2), self.bass.get("gain", .4))

    def play_chords(self, t0, ch, op, bar):
        pat = self.chords["pat"]
        pat = pat[bar % len(pat)] if isinstance(pat, (list, tuple)) else pat
        pat = pat.replace(" ", "")
        kind = self.chords["kind"]
        for s, c in enumerate(pat):
            if c in ".-":
                continue
            ln = 1
            while s + ln < 16 and pat[s + ln] == "-":
                ln += 1
            v = int(c) / 9
            n = int(ln * self.st * SR * .92)
            for j, m in enumerate(ch):
                f = hz(m + self.chords.get("oct", 0) * 12)
                pan = (j / max(1, len(ch) - 1) - .5) * .9
                if kind == "stab":
                    e = adsr(n, .003, .16, .25, .12)
                    x = saw(f, len(e), curve(len(e), 700 + 4200 * op, 350 + 900 * op, .11), detune=(-9, 7), seed=j) * e
                elif kind == "ep":
                    e = adsr(n, .003, .9, .35, .22)
                    x = fm(f, len(e), 1.0, .9 + 1.1 * op, .5) * e * .62
                elif kind == "organ":
                    e = adsr(n, .004, .3, .8, .04)
                    t = np.arange(len(e)) / SR
                    x = (np.sin(TAU * f * t) + .55 * np.sin(TAU * f * 2 * t) + .3 * op * np.sin(TAU * f * 3 * t)
                         + .18 * op * np.sin(TAU * f * 4 * t)) * e * .5
                else:
                    e = adsr(n, .006, .4, .7, .16)
                    x = saw(f, len(e), 900 + 6500 * op, detune=(-16, -7, 0, 8, 15), seed=j) * e
                self.put("other", t0 + self.swing_t(s), x, self.chords.get("gain", .15) * v, pan, send=self.chords.get("send", .35))

    def play_pad(self, t0, ch, op, hold):
        n = int(hold * self.bar * SR * .98)
        e = adsr(n, .5, 2, .85, .8)
        for j, m in enumerate(ch):
            f = hz(m)
            for side in (-1, 1):
                x = saw(f, len(e), 420 + 2100 * op, detune=(-11 * side, 5 * side, 13 * side), top=7000, seed=j * 3 + side) * e
                self.put("other", t0, x, self.__dict__.get("pad_gain", .07), side * .75, send=.45)

    def play_arp(self, t0, ch, op, bar):
        tones = [m + 12 for m in ch] + [ch[0] + 24, ch[1] + 24]
        pat = self.arp["pat"]
        pat = pat[bar % len(pat)] if isinstance(pat, (list, tuple)) else pat
        for s, c in enumerate(pat.replace(" ", "")):
            if c in ".-":
                continue
            m = tones[int(c, 16) % len(tones)] + 12 * self.arp.get("oct", 0)
            n = int(self.st * SR * self.arp.get("len", 1.1))
            kind = self.arp.get("kind", "pluck")
            if kind == "bell":
                e = adsr(n, .002, .5, .1, .5)
                x = fm(hz(m), len(e), 3.5, 1.4 * (.4 + op), .25, .05) * e * .7
            else:
                e = adsr(n, .002, .14, .15, .1)
                x = saw(hz(m), len(e), curve(len(e), 900 + 5500 * op, 500 + 900 * op, .07), detune=(-6, 6), odd=kind == "square", seed=s) * e
            self.put("other", t0 + self.swing_t(s), x, self.arp.get("gain", .13) * (.75 + .25 * (s % 4 == 0)), .55 * np.sin(s * 1.7 + bar), send=.5)

    def plan_voice(self, t0, b, dg):
        phrase = self.voice["phrases"][(b // 2) % len(self.voice["phrases"])]
        base = self.voice.get("oct", 4)
        half = b % 2
        for (step, ln, d, syl) in phrase:
            if step // 16 != half:
                continue
            self.vocal_notes.append((t0 + (step % 16) * self.st, ln * self.st * .97, self.deg(d, base), syl, .8))

    def plan_chop(self, t0, b, ch):
        for (s, ln, i, syl) in self.voice["chop"][b % len(self.voice["chop"])]:
            m = ch[i % len(ch)] + 12
            self.vocal_notes.append((t0 + self.swing_t(s), ln * self.st * .9, m, syl, .72))

    def mix(self):
        rng = self.rng
        big, small = room(rng, self.__dict__.get("space", 2.0)), room(rng, .7, 400, 9000, .004)
        d = self.duck[:, None]
        drums = self.bus["drums"] + wet(self.send["drums"], small) * .8
        bass = self.bus["bass"] * d
        send = self.send["other"]
        ec = echo(send, self.st * 3)
        other = (self.bus["other"] + ec * .5) * d + wet(send + ec * .4, big) * .55 * (.4 + .6 * d)
        vs = self.send["vocals"]
        ve = echo(vs, self.st * 4, .34, 5)
        vocals = self.bus["vocals"] + ve * .55 + wet(vs + ve * .4, big) * .5
        vocals *= (.55 + .45 * d)
        other = band(other, 110).astype(np.float32)
        del send, ec, vs, ve
        self.bus = self.send = None
        parts = {"drums": drums, "bass": bass, "other": other, "vocals": vocals}
        # balance: each part against the drums, measured in the drop; the break is held back so that the drop stays the peak
        at, spans = 0, []
        for name, bars, on, _ in self.form:
            spans.append((name, int(at * self.bar * SR), int((at + bars) * self.bar * SR)))
            at += bars
        a, b = next((a, b) for name, a, b in spans if name == "drop")
        rms = {k: np.sqrt(np.mean(v[a:b] ** 2)) + 1e-9 for k, v in parts.items()}
        want = {"bass": .72, "other": .62, "vocals": .52}
        want.update(self.__dict__.get("levels", {}))
        for k, g in want.items():
            if rms[k] > 1e-6:
                parts[k] = parts[k] * (g * rms["drums"] / rms[k])
        hold = np.ones(self.n, np.float32)
        for name, a, b in spans:
            if name in ("break", "build"):
                r = np.sqrt(np.mean(parts["other"][a:b] ** 2)) + 1e-9
                g = min(1.0, .62 * rms["drums"] / r)
                hold[a:b] = g if name == "break" else np.linspace(g, min(1, g * 1.35), b - a)
        ker = 2205
        hold = np.convolve(np.pad(hold, ker // 2, "edge")[::1], np.ones(ker) / ker, "valid")[:self.n].astype(np.float32)
        parts["other"] = parts["other"] * hold[:, None]
        parts["vocals"] = parts["vocals"] * (1 - (1 - hold[:, None]) * .35)
        total = sum(parts.values())
        # loudness: one gain for the whole song, then a soft ceiling
        loud = np.sqrt(np.mean(total[int(self.n * .3):int(self.n * .8)] ** 2))
        g = .235 / loud
        ceil = np.tanh(total * g * 1.05)
        ratio = np.where(np.abs(total) > 1e-6, ceil / np.where(np.abs(total) > 1e-6, total, 1), g)
        fade = np.ones(self.n, np.float32)
        fade[-int(1.2 * SR):] = np.linspace(1, 0, int(1.2 * SR)) ** 1.5
        out = {k: v * ratio * fade[:, None] * .97 for k, v in parts.items()}
        out["mix"] = ceil * fade[:, None] * .97
        return out


# ------------------------------------------------------------------ the songs
HOUSE = dict(kick="9... 9... 9... 9...", clap=".... 8... .... 8...", oh="..8. ..8. ..8. ..8.",
             ch="5.35 4.35 5.35 4.36", shk="6464 6464 6464 6465", rim="...5 .... ..5. .5..")
FOUR = dict(kick="9... 9... 9... 9...", clap=".... 8... .... 8...", oh="..9. ..9. ..9. ..9.", ch="6.46 6.46 6.46 6.46")


def form(a=8, intro=16, drop=32, brk=16, build=8, vocal=True, extra="", pad=True):
    v = " voice" if vocal else ""
    p = " pad" if pad else ""
    return [
        ("intro", intro // 2, "kick ch shk c1 rim" + extra, (.1, .2)),
        ("intro", intro // 2, "kick clap ch oh shk c1 c2 c3 bass rim" + extra, (.15, .3)),
        ("main", drop // 2, "kick clap ch oh shk c1 c2 c3 rim bass chords" + extra, (.25, .5)),
        ("main", drop // 2, "kick clap ch oh shk c1 c2 c3 rim bass chords arp" + v + extra, (.45, .7)),
        ("break", brk, "chords arp" + p + v, (.2, .6)),
        ("build", build, "chords arp shk" + p, (.4, 1.0)),
        ("drop", drop, "kick clap ch oh shk c1 c2 c3 rim bass chords arp" + v + extra, (.8, 1.0)),
        ("main", a, "kick clap ch oh shk c1 c2 c3 rim bass chords" + extra, (.7, .3)),
        ("outro", 8, "kick ch shk c1 rim bass" + extra, (.3, .1)),
    ]


PH_A = [
    [(0, 3, 4, "nai"), (3, 3, 3, "lo"), (6, 6, 2, "ma"), (14, 2, 1, "to"), (16, 4, 2, "ne"), (20, 8, 0, "saa")],
    [(0, 3, 4, "nai"), (3, 3, 5, "lo"), (6, 6, 4, "wa"), (14, 2, 2, "di"), (16, 4, 3, "mo"), (20, 9, 4, "yaa")],
    [(0, 3, 6, "hoo"), (3, 3, 5, "la"), (6, 6, 4, "ne"), (14, 2, 3, "ta"), (16, 4, 4, "lai"), (20, 8, 2, "noo")],
    [(2, 2, 2, "da"), (4, 2, 3, "lo"), (6, 6, 4, "mai"), (12, 4, 2, "ne"), (16, 12, 0, "waa")],
]
PH_B = [
    [(0, 6, 7, "haa"), (8, 2, 6, "lo"), (10, 6, 4, "nai"), (18, 2, 4, "da"), (20, 2, 5, "li"), (22, 8, 4, "maa")],
    [(0, 6, 5, "hoo"), (8, 2, 4, "la"), (10, 6, 2, "ne"), (18, 2, 2, "to"), (20, 2, 3, "lo"), (22, 8, 2, "naa")],
    [(0, 6, 7, "haa"), (8, 2, 6, "lo"), (10, 6, 4, "nai"), (18, 2, 7, "da"), (20, 2, 8, "li"), (22, 8, 7, "yaa")],
    [(0, 4, 5, "sai"), (4, 4, 4, "lo"), (8, 8, 2, "mee"), (18, 2, 1, "ta"), (20, 10, 0, "noo")],
]
CHOP = [
    [(0, 1, 2, "ha"), (3, 1, 2, "ha"), (6, 3, 3, "lo"), (11, 1, 1, "da"), (14, 2, 2, "ne")],
    [(0, 1, 2, "ha"), (3, 1, 1, "ha"), (6, 5, 0, "naa")],
]

BASE = dict(swing=.0, hold=1, pump_len=3.6, pump_depth=.62, kick=dict(), space=2.0, voice=None)


def S(**kw):
    d = dict(BASE)
    d.update(kw)
    return d


SONGS = [
    S(title="Slow Tide", artist="Mira Solvane", album="Shoreline", genre="Melodic House", year=2026, bpm=124, key="Fm",
      prog=(0, 5, 2, 6), hold=2, drums=HOUSE, swing=.08, form=form(),
      bass=dict(kind="saw", pat="..0. ..00 ..0. ..08", gain=.42), chords=dict(kind="super", pat="7--- --.7 --.. 6-.-", gain=.085),
      arp=dict(pat=("0213 4213 0213 5243", "0213 4213 5243 1032"), gain=.1), voice=dict(phrases=PH_A)),
    S(title="Paper Lanterns", artist="Halden Voss", album="Quiet Streets EP", genre="Deep House", year=2025, bpm=122, key="Am",
      prog=(0, 3, 5, 4), hold=1, drums=HOUSE, swing=.2, form=form(vocal=False),
      bass=dict(kind="sub", pat=("0..0 ..8. .0.. 7.8.", "0..0 ..5. .0.. ..7."), gain=.5), chords=dict(kind="ep", pat=("..8. ..7- -... .7..", "..8. ..7- -..6 ...."), gain=.2),
      arp=dict(kind="bell", pat="0... .2.. ..4. ...1", gain=.07, len=2), voice=None),
    S(title="Glass Harbour", artist="Norrvik", album="Glass Harbour", genre="Techno", year=2026, bpm=130, key="Gm", stack=(0, 2, 4),
      prog=(0, 0, 5, 0), hold=2, drums=dict(kick="9... 9... 9... 9...", clap=".... 6... .... 6...", oh="..9. ..9. ..9. ..9.", ch="4646 4646 4646 4646", rim="..5. .5.. 5..5 ...."),
      form=form(vocal=False), kick=dict(tone=46, length=.42, drive=2.4), pump_depth=.75, space=2.8,
      bass=dict(kind="reese", pat=".000 .000 .000 .008", gain=.4), chords=dict(kind="stab", pat=("7..7 ..7. ..7. ....", "7..7 ..7. .7.. 7..."), gain=.15, send=.7),
      arp=dict(pat="0120 1201 2012 0121", gain=.09, kind="square"), voice=None),
    S(title="Corner Shop Dub", artist="Tomo Ferrand", album="Two Step Letters", genre="UK Garage", year=2025, bpm=132, key="Dm",
      prog=(0, 5, 3, 4), hold=1, swing=.3,
      drums=dict(kick=("9... .... ..8. ....", "9..6 .... ..8. ...."), snare=".... 9... .... 9...", ch="6.57 .57. 6.57 .576", oh="..7. .... ..7. ..6.", shk="4545 4545 4545 4545", rim=".5.. ..5. .5.. 5..5"),
      form=form(extra=" snare chop"), pump_depth=.4,
      bass=dict(kind="sub", pat=("0--. ..0. .8-. 5...", "0--. ..7. .0-- ..8."), gain=.6), chords=dict(kind="organ", pat=("8..7 ..8. .... 7...", "..8. .7.. 8..7 ...."), gain=.17),
      arp=dict(kind="bell", pat="..0. .1.. 2... .4..", gain=.06, len=2), voice=dict(phrases=PH_B, chop=CHOP)),
    S(title="Night Ferry", artist="Ostra Lume", album="Crossings", genre="Drum & Bass", year=2026, bpm=174, key="Em",
      prog=(0, 5, 2, 6), hold=2,
      drums=dict(kick=("9... .... ..9. ....", "9.6. .... ..9. ...."), snare=".... 9... .... 9.3.", ch="6.6. 6.65 6.6. 6.66", shk="5353 5353 5353 5353", oh=".... ..5. .... ...."),
      form=form(intro=16, drop=48, brk=24, extra=" snare"), kick=dict(length=.2, tone=56), pump_depth=.45, pump_len=2.6,
      bass=dict(kind="reese", pat=("0--- --.0 --.. 8-..", "0--- ..5- --7- ...."), gain=.42), chords=dict(kind="super", pat="6--- ---- ---- ----", gain=.05),
      arp=dict(pat="0.2. 4.1. 3.5. 2.4.", gain=.09, kind="pluck"), voice=dict(phrases=PH_B)),
    S(title="Sunday Mirrorball", artist="Velvet Meridian", album="Mirrorball", genre="Nu Disco", year=2024, bpm=118, key="A#m",
      prog=(5, 6, 0, 3), hold=1, swing=.06, drums=dict(kick="9... 9... 9... 9...", clap=".... 8... .... 8...", snare=".... 6... .... 6...", oh="..8. ..8. ..8. ..8.", ch="7.67 6.67 7.67 6.67", c1="...4 ..5. ..4. .5..", c2=".... .5.4 .... 4.5."),
      form=form(extra=" snare"), pump_depth=.4,
      bass=dict(kind="saw", pat=("0.80 .80. 0.80 .85.", "0.80 .80. 7.80 5.85"), gain=.45), chords=dict(kind="ep", pat=("8.8. .88. .8.8 .8..", "8.8. .88. .8.8 8..."), gain=.16),
      arp=dict(pat="4... 3.1. 4... 5.3.", gain=.1, len=1.8), voice=dict(phrases=PH_A)),
    S(title="Warm Concrete", artist="Juno Calder", album="Low Sun", genre="Hip-Hop", year=2025, bpm=92, key="Cm",
      prog=(0, 3, 5, 4), hold=1, swing=.28,
      drums=dict(kick=("9..6 .... .78. ....", "9... ..7. .78. ..5."), snare=".... 9... .... 9...", ch="6.6. 6.6. 6.66 6.6.", rim="...4 .... .... .4.."),
      form=form(intro=8, drop=16, brk=8, build=4, extra=" snare", a=8), pump_depth=.25, kick=dict(length=.3, tone=52),
      bass=dict(kind="sub", pat=("0--. ..0. .0-- ..7.", "0--. ..5. .3-- 0..."), gain=.6), chords=dict(kind="ep", pat=("8--- --.. 6--- ....", "8--- --.5 ---- ...."), gain=.2),
      arp=dict(kind="bell", pat="..2. ..4. .1.. 3...", gain=.07, len=2.2), voice=dict(phrases=PH_A, oct=3)),
    S(title="Red Earth Morning", artist="Ayo Terrane", album="Red Earth", genre="Afro House", year=2026, bpm=120, key="Bm",
      prog=(0, 6, 5, 6), hold=2, swing=.1,
      drums=dict(kick="9... 9... 9... 9...", rim="5..5 ..5. ..5. 5...", shk="7474 7474 7474 7475", c1="..6. .7.. ..6. ..7.", c2="7..6 ...7 ..6. .7..", c3=".... 7... ...7 ....", oh="..5. ..5. ..5. ..5.", clap=".... 5... .... 5..."),
      form=form(extra=" chop"), pump_depth=.5,
      bass=dict(kind="saw", pat="0..0 ..0. ..5. 7...", gain=.45), chords=dict(kind="organ", pat="..7. .... .7.. 6...", gain=.16),
      arp=dict(kind="bell", pat=("0.2. 1..4 .2.0 ..1.", "0.2. 1..4 .5.4 ..2."), gain=.1, len=1.5), voice=dict(phrases=PH_B, chop=CHOP)),
    S(title="Above the Weather", artist="Silvan Arc", album="Above the Weather", genre="Trance", year=2025, bpm=138, key="F#m",
      prog=(0, 5, 2, 6), hold=2, drums=FOUR, form=form(intro=16, drop=32, brk=32, build=8), space=2.8, pump_depth=.7, pad_gain=.09,
      bass=dict(kind="saw", pat=".000 .000 .000 .000", gain=.4), chords=dict(kind="super", pat="8.8. 8.88 .8.8 .88.", gain=.085),
      arp=dict(pat="0123 4321 0123 5421", gain=.12), voice=dict(phrases=PH_B)),
    S(title="Broken Compass", artist="Pia Rook", album="Broken Compass", genre="Breaks", year=2026, bpm=128, key="Am",
      prog=(0, 6, 5, 6), hold=2, swing=.12,
      drums=dict(kick=("9... ..7. ..9. ....", "9..7 .... ..9. ..5."), snare=".... 9..4 .4.. 9..4", ch="7.5. 7.5. 7.5. 7.55", shk="4545 4545 4545 4545", oh=".... .... .... ..7."),
      form=form(vocal=False, extra=" snare"), pump_depth=.35,
      bass=dict(kind="acid", pat=("0.00 8.0. 0.07 .8.0", "0.00 8.0. 5.03 .0.7"), gain=.38), chords=dict(kind="stab", pat="8... ..8. .... ....", gain=.16, send=.6),
      arp=dict(kind="square", pat="0... 2..4 ..1. 3...", gain=.08), voice=None),
    S(title="Arcade Summer", artist="Neon Orchard", album="Arcade Summer", genre="Synthwave", year=2024, bpm=110, key="C", stack=(0, 2, 4),
      prog=(0, 4, 5, 3), hold=2, snare_tone=160,
      drums=dict(kick="9... .... 9... ....", snare=".... 9... .... 9...", ch="6.6. 6.6. 6.6. 6.6.", oh="..6. ..6. ..6. ..6."),
      form=form(intro=8, drop=24, brk=8, build=8, extra=" snare"), pump_depth=.4,
      bass=dict(kind="saw", pat="0.0. 0.0. 0.0. 0.8.", gain=.42), chords=dict(kind="super", pat="7--- ---- ---- --..", gain=.07),
      arp=dict(kind="square", pat="0123 4123 0123 5432", gain=.1), voice=dict(phrases=PH_B)),
    S(title="Low Ceiling", artist="Dr. Halogen", album="Basement Signals", genre="Electro", year=2025, bpm=128, key="Dm",
      prog=(0, 0, 5, 6), hold=2,
      drums=dict(kick=("9... ..9. ..9. ....", "9..9 .... .99. ...."), snare=".... 9... .... 9...", ch="7575 7575 7575 7577", oh="..6. .... ..6. ...."),
      form=form(vocal=False, extra=" snare"), pump_depth=.35, kick=dict(length=.45, tone=45),
      bass=dict(kind="acid", pat=("0.0. .00. 8.0. 7.5.", "0.0. .00. 3.0. .87."), gain=.42), chords=dict(kind="stab", pat=".... 7..7 .... ..7.", gain=.14, send=.6),
      arp=dict(kind="square", pat="0.1. .2.0 1..2 .4.1", gain=.09), voice=None),
    S(title="Slow Tide (Halden Voss Remix)", artist="Mira Solvane", album="Shoreline Remixed", genre="Deep House", year=2026, bpm=121, key="Fm",
      prog=(3, 0, 5, 6), hold=2, drums=HOUSE, swing=.18, form=form(extra=" chop", vocal=False),
      bass=dict(kind="square", pat=("0..0 ..0. .8.. 0...", "0..0 ..7. .8.. 5..."), gain=.4), chords=dict(kind="stab", pat=("..8. ..7. ...7 ....", "..8. ..7. .7.. 7..."), gain=.15),
      arp=dict(kind="bell", pat="0..1 ..2. .4.. ..1.", gain=.08, len=1.8), voice=dict(phrases=PH_A, chop=CHOP)),
    S(title="Tin Roof Rain", artist="Kestrel Bay", album="Indoor Weather", genre="Downtempo", year=2024, bpm=98, key="Gm",
      prog=(0, 5, 3, 6), hold=1, swing=.2, space=2.6,
      drums=dict(kick="9... ..5. .8.. ....", snare=".... 8... .... 8...", shk="5454 5454 5454 5454", rim="..4. ...4 ..4. ...."),
      form=form(intro=8, drop=16, brk=8, build=4, vocal=False, extra=" snare"), pump_depth=.3,
      bass=dict(kind="sub", pat="0--- ..0. 7--. 5...", gain=.55), chords=dict(kind="ep", pat="7--- ---. 5--- ....", gain=.2),
      arp=dict(kind="bell", pat="0.2. 4.1. 5.2. 4.1.", gain=.08, len=2), voice=None),
    S(title="Platform Nine Lights", artist="Norrvik", album="Glass Harbour", genre="Techno", year=2026, bpm=132, key="Cm", stack=(0, 2, 4),
      prog=(0, 5, 0, 6), hold=4, drums=dict(kick="9... 9... 9... 9...", clap=".... 7... .... 7...", oh="..9. ..9. ..9. ..9.", ch="5757 5757 5757 5757", rim="5..5 ..5. .5.. 5..."),
      form=form(vocal=False), kick=dict(tone=44, length=.44, drive=2.6), pump_depth=.75, space=3,
      bass=dict(kind="acid", pat="..00 ..08 ..00 ..70", gain=.36), chords=dict(kind="stab", pat="7... ..7. ...7 ....", gain=.16, send=.8),
      arp=dict(pat="0.1. 2.0. 1.2. 4.1.", gain=.1), voice=None),
    S(title="Honey & Static", artist="Lottie Quill", album="Honey & Static", genre="Indie Dance", year=2025, bpm=116, key="G", stack=(0, 2, 4),
      prog=(0, 5, 3, 4), hold=2, drums=dict(kick="9... 9... 9... 9...", snare=".... 8... .... 8...", clap=".... 6... .... 6...", oh="..7. ..7. ..7. ..7.", shk="5454 5454 5454 5454"),
      form=form(extra=" snare", intro=8, drop=24, brk=16), pump_depth=.45,
      bass=dict(kind="square", pat=("0.0. 0.8. 0.0. 0.5.", "0.0. 0.8. 5.0. 0.8."), gain=.36), chords=dict(kind="super", pat="7-.7 -.7- .7-. 7-..", gain=.075),
      arp=dict(pat="4.2. 1.0. 4.2. 5.3.", gain=.1), voice=dict(phrases=PH_A)),
]


def slug(s):
    return "".join(c.lower() if c.isalnum() else "-" for c in s).replace("--", "-").replace("--", "-").strip("-")


def pack(made, library):
    for d in ("songs", "tracks", "covers"):
        os.makedirs(library + "/" + d, exist_ok=True)
    for j in sorted(glob.glob(made + "/*.json")):
        m = json.load(open(j))
        name = m["file"]
        shutil.copy(j, library + "/songs")
        shutil.copy("%s/covers/%s.jpg" % (made, name), library + "/covers")
        tags = dict(title=m["title"], artist=m["artist"], album=m["album"], genre=m["genre"], date=m["year"], TBPM=m["bpm"], TKEY=m["key"].replace("A#m", "Bbm"))
        subprocess.run(["ffmpeg", "-v", "error", "-y", "-i", "%s/%s.wav" % (made, name), "-i", "%s/covers/%s.jpg" % (made, name), "-map", "0:a", "-map", "1:v",
                        "-c:a", "libmp3lame", "-b:a", "320k", "-c:v", "copy", "-disposition:v", "attached_pic", "-id3v2_version", "3", "-fflags", "+bitexact",
                        "-map_metadata", "-1", *[x for k, v in tags.items() for x in ("-metadata", "%s=%s" % (k, v))],
                        "%s/tracks/%s - %s.mp3" % (library, m["artist"], m["title"])], check=True)


def main():
    if sys.argv[1] == "--pack":
        return pack(*sys.argv[2:4])
    out = sys.argv[1]
    os.makedirs(out, exist_ok=True)
    pick = [int(x) for x in sys.argv[2:]] or range(1, len(SONGS) + 1)
    for i in pick:
        spec = SONGS[i - 1]
        song = Song(spec, 1000 + i)
        r = song.make()
        name = "%02d-%s" % (i, slug(spec["title"]))
        wavfile.write("%s/%s.wav" % (out, name), SR, (np.clip(r.pop("mix"), -1, 1) * 32767).astype(np.int16))
        secs, at = [], 0
        for f in spec["form"]:
            secs.append([f[0], round(at * song.bar, 3)])
            at += f[1]
        meta = {k: spec[k] for k in ("title", "artist", "album", "genre", "year", "bpm", "key")}
        meta.update(file=name, sections=secs, seconds=round(song.n / SR, 2), first_beat=0.0)
        json.dump(meta, open("%s/%s.json" % (out, name), "w"), indent=1)
        _cache.clear()
        print(name, round(song.n / SR), "s", flush=True)


if __name__ == "__main__":
    main()
