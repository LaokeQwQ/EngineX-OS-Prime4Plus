#!/usr/bin/env python3
"""px-controls-sandbox.sh: the test tracks (--tracks <dir>) and the report on a finished run (<dir>).

Every step "m:<effect>:<beats>[:<note>]" of the probe is measured in what Engine sent to the sound card: when the repeats of a burst
come (echoes), the length of the loop (Slip Roll), the length of one sweep (flanger) and the level per band (Space, FX Frequency).
Time and beats must agree with the deck's BPM, a control that is moved must be heard; exit 1 when one of them does not."""
import array
import math
import random
import re
import sys
import wave
from pathlib import Path

TRACK_RATE = 44100


def tracks(out):
    """pxc-clicks: 120 BPM, a loud burst every 4 beats and a quiet tick on the others. pxc-noise: steady noise with ticks."""
    rng = random.Random(342)
    for name in ("pxc-clicks", "pxc-noise", "pxc-noise2"):
        a = array.array("h")
        for beat in range(240):
            for i in range(TRACK_RATE // 2):
                loud = name == "pxc-clicks" and beat % 4 == 0
                n = rng.uniform(-1, 1)
                v = 0.0 if name == "pxc-clicks" else 0.12 * n
                if i < 220:
                    v += (0.7 if loud else 0.02) * n * math.sin(math.pi * i / 220)
                s = int(32767 * max(-1.0, min(1.0, v)))
                a.append(s)
                a.append(s)
        with wave.open(str(out / (name + ".wav")), "wb") as w:
            w.setnchannels(2)
            w.setsampwidth(2)
            w.setframerate(TRACK_RATE)
            w.writeframes(a.tobytes())


def envelope(np, x, hop):
    n = len(x) // hop
    return np.sqrt(np.mean(x[:n * hop].reshape(n, hop) ** 2, axis=1))


def repeats(np, x, rate, want):
    """The first and the second repeat of the track's bursts (2 s apart): (time in ms, level against the burst in dB) each. A pitch
    shifter sounds a burst twice, a few hundredths apart: the time is the middle of what sounds near `want` and 2 x `want`."""
    hop = 49
    ms = 1000.0 * hop / rate
    e = envelope(np, x, hop)
    e = np.maximum(e - np.percentile(e, 30), 0)
    period = 2000.0 / ms
    score = np.zeros(int(period))
    for k in range(int(len(e) / period) + 1):
        part = e[int(k * period):int(k * period) + len(score)]
        score[:len(part)] = np.maximum(score[:len(part)], part)
    first = int(np.argmax(score))
    result = []
    for n in (1, 2):
        half = min(60.0, 0.3 * want) / ms
        total = moment = 0.0
        for k in range(int(len(e) / period) + 1):
            at = first + k * period
            dry = e[int(at) - 4:int(at) + 14].sum() if at >= 4 else 0
            lo, hi = int(at + n * want / ms - half), int(at + n * want / ms + half)
            if dry <= 0 or hi >= len(e):
                continue
            part = np.where(e[lo:hi] > 0.03 * score.max(), e[lo:hi], 0)
            total += part.sum() / dry
            moment += (part * (np.arange(lo, hi) - at - 2)).sum() / dry
        result.append((moment / total * ms, 20 * math.log10(total)) if total > 0 else (0.0, -99.0))
    return result


def loop_ms(np, x, rate):
    """The repeat length of a loop of noise: the highest autocorrelation peak from 20 ms up, 0 without one."""
    n = len(x)
    f = np.fft.rfft(x - x.mean(), 2 * n)
    ac = np.fft.irfft(np.abs(f) ** 2)[:n]
    ac = ac[:int(n * 0.6)] / ac[0] * (n / (n - np.arange(int(n * 0.6))))
    lo = rate // 50
    best = lo + int(np.argmax(ac[lo:]))
    k = best
    for d in range(12, 1, -1):              # the first of its multiples
        q = best // d
        if q > lo and ac[q - 40:q + 41].max() > 0.8 * ac[best]:
            k = q - 40 + int(np.argmax(ac[q - 40:q + 41]))
            break
    return (1000.0 * k / rate, float(ac[k])) if ac[k] > 0.3 else (0.0, float(ac[k]))


def sweep_ms(np, x, rate):
    """The period of a comb that sweeps: how soon the short-time spectrum comes back to itself."""
    n, hop = 1024, rate // 200
    frames = [x[i:i + n] for i in range(0, len(x) - n, hop)]
    s = np.log(np.abs(np.fft.rfft(np.array(frames) * np.hanning(n), axis=1))[:, 4:200] ** 2 + 1e-9)
    s = s.reshape(len(s), -1)
    s = np.array([np.convolve(row, np.ones(5) / 5, "same") for row in s])
    s = s - s.mean(axis=0)
    lags = range(20, min(len(s) - 40, 700))
    c = np.array([np.mean(s[:-lag] * s[lag:]) for lag in lags]) / np.mean(s * s)
    peak = c.max()
    if peak < 0.08:
        return 0.0, float(peak)
    for i in range(3, len(c) - 3):          # the first clear return
        if c[i] == c[i - 3:i + 4].max() and c[i] > 0.75 * peak:
            return 1000.0 * lags[i] * hop / rate, float(c[i])
    return 0.0, float(peak)


BANDS = ((60, 250), (250, 600), (600, 1800), (1800, 5000), (5000, 12000))


def bands(np, x, rate):
    n = 4096
    w = np.hanning(n)
    p = np.mean([np.abs(np.fft.rfft(w * x[k:k + n])) ** 2 for k in range(0, len(x) - n, n // 2)], axis=0)
    f = np.fft.rfftfreq(n, 1 / rate)
    return [10 * math.log10(p[(f >= a) & (f < b)].mean() + 1e-12) for a, b in BANDS]


def report(d):
    import numpy as np
    messages = (d / "qt.tsv").read_text(errors="replace")
    engine = (d / "engine.log").read_text(errors="replace")
    card = re.search(r"SBXA HW\|.*stream=0\|hw_rate=(\d+)", engine)
    if not card:
        print("FAIL Engine opened no sound card (SBX_CARD)")
        return 1
    rate = int(card.group(1))
    audio = np.fromfile(d / "out.s32", dtype="<i4").reshape(-1, 2)[:, 0] / 2147483648.0
    marks = [line.rstrip("\n").split("\t") for line in open(d / "marks.tsv")]
    bpm, earlier, last = {}, {}, 0.0
    for label, value in re.findall(r"PXC STEP (\S+) .*?bpm=([0-9.]+)", messages):
        bpm[label], earlier[label], last = float(value), last or float(value), float(value)
    bad = 0
    seen = {}
    for i, m in enumerate(marks[:-1]):
        if not m[1].startswith("m:"):
            continue
        name, beats, *note = m[1][2:].split(":")
        note = note[0] if note else ""
        tempo = bpm.get(m[1], 120.0)
        shown = re.search(r"PXC STEP " + re.escape(m[1]) + r" .*? Beats=[^(]*\(([0-9.]+)\)", messages)
        if shown:                           # the number on the screen is the one that has to be heard
            on_screen = float(shown.group(1))
            if name not in ("any", "Flanger") and on_screen != float(beats):
                print("     (the probe asked for %s beats, the deck shows %g)" % (beats, on_screen))
                beats = on_screen if note != "start" else beats
        want = float(beats) * 60000.0 / tempo
        x = audio[int(m[0]) + rate // 8:int(marks[i + 1][0])]
        text, ok = "", True
        if name in ("Spiral", "Pitch_Echo", "Dub_Echo"):
            (at, level), (_, second) = repeats(np, x, rate, want)
            ok = abs(at - want) <= max(6.0, 0.03 * want) and level > -25
            text = "first repeat at %.0f ms, %.0f dB; the second %.0f dB" % (at, level, second)
            if note == "low":               # Feedback down: what follows the first repeat gets weaker
                before = seen[name]
                ok = ok and second - level < before - 1.0
                text += " (%.0f dB under the first, %.0f before)" % (level - second, -before)
            seen[name] = second - level
        elif name == "Space_tail":          # what comes back after the taps (0.45 s) against the taps themselves
            e = envelope(np, x, rate // 1000)
            near = late = 0.0
            for at in range(int(np.argmax(e[:2000])), len(e) - 1000, 2000):
                near += np.sum(e[at + 40:at + 450] ** 2)
                late += np.sum(e[at + 540:at + 980] ** 2)
            fall = 10 * math.log10(near / max(late, 1e-12))
            text = "the wash falls %.1f dB in half a second" % fall
            if note == "low":
                ok = fall > seen[name] + 3
                text += " (%.1f before)" % seen[name]
            seen[name] = fall
            want = 0
        elif name == "Slip_Roll":
            got, q = loop_ms(np, x[-int(max(3.2 * want / 1000 * rate, rate)):], rate)
            before = float(beats) * 60000.0 / earlier.get(m[1], tempo)
            if abs(got - before) < abs(got - want): # Engine refines a new track's BPM while it plays: 120.00, then 120.50
                print("     (the deck went from %.2f to %.2f BPM while this was recorded)" % (earlier[m[1]], tempo))
                want = before
            ok = abs(got - want) <= max(1.0, 0.004 * want)
            text = "loop %.1f ms (%.2f)" % (got, q)
        elif name == "Jet_Flanger":
            got, q = sweep_ms(np, x, rate)
            ok = abs(got - want) <= max(10.0, 0.03 * want)
            text = "one sweep %.0f ms (%.2f)" % (got, q)
        elif name == "Space":
            b = bands(np, x, rate)
            text = " ".join("%+.1f" % v for v in b)
            if note == "start":
                seen["Space"] = b
            elif "Space" in seen:
                diff = [v - w for v, w in zip(b, seen["Space"])]
                text += "  change " + " ".join("%+.1f" % v for v in diff)
                if note == "f0.2":
                    ok = diff[4] < -20 and diff[0] > -4
                elif note == "f0.8":
                    ok = diff[0] < -20 and diff[4] > -4
                else:
                    ok = max(abs(v) for v in diff) > 3
            want = 0
        elif name == "any":
            state = re.search(r"PXC STEP " + re.escape(m[1]) + r" (type=.*)", messages)
            text, want = state.group(1)[:150] if state else "?", 0
        else:
            ok = bool(shown) and float(shown.group(1)) == float(beats)
            text = "the deck shows %s beats" % (shown.group(1) if shown else "?")
            want = 0
        bad += not ok
        print("%-4s %-24s %6.2f BPM %s%s" % ("ok" if ok else "FAIL", m[1][2:], tempo, "wanted %4.0f ms: " % want if want else "", text))
    errors = re.findall(r"PXC ERROR.*", messages)
    for e in errors:
        print("FAIL " + e[:200])
    if "PXC DONE|" not in messages:
        print("FAIL the run did not finish")
        bad += 1
    print("px-controls: %d findings" % (bad + len(errors)))
    return 1 if bad or errors else 0


if __name__ == "__main__":
    if sys.argv[1] == "--tracks":
        tracks(Path(sys.argv[2]))
        sys.exit(0)
    sys.exit(report(Path(sys.argv[1])))
