#!/usr/bin/env python3
"""How closely a DVS deck follows its record: latency and speed ripple from a recorded sandbox run (#333).

    python3 dvs-feel.py <work-dir>          # reads feel.pos, feel.rec, feel.rec.idx written by SBX_FEEL=1 dvs-sandbox.sh

The deck plays a track whose left and right are the cosine and sine of one 1 kHz tone, so the angle of (left, right) is
the deck's position at every output sample. feel.pos is the record's position at every captured sample. "Latency" is the
time from a sample arriving in Engine's capture read to the deck having moved the same way in the period Engine writes
next; the unit's own capture and playback buffers come on top and are the same for every build.
"""
import json
import sys

import numpy as np

SR, TONE = 44100, 1000.0
SEG = {"steady": (1.5, 4.8), "wow": (5.5, 10.8), "scratch": (11.3, 15.8), "fast scratch": (16.3, 17.9)}


def analyse(work):
    pos = np.fromfile(f"{work}/feel.pos", "<f8")
    rec = np.fromfile(f"{work}/feel.rec", "<i4").reshape(-1, 2).astype(np.float64)
    idx = np.fromfile(f"{work}/feel.rec.idx", "<u8").reshape(-1, 2).astype(np.int64)
    # Output frame j was written together with capture frame j + shift (constant while both streams run).
    shift = int(np.median(idx[:, 0] - idx[:, 1]))
    level = np.hypot(rec[:, 0], rec[:, 1])
    ang = np.unwrap(np.arctan2(rec[:, 1], rec[:, 0]))
    deck = ang / (2 * np.pi * TONE)
    t_out = (np.arange(len(deck)) + shift) / SR
    good = level > 0.05 * np.percentile(level, 90)

    def speed(x, ms):
        n = max(2, int(SR * ms / 1000))
        v = np.zeros_like(x)
        v[n // 2: len(x) - n + n // 2] = (x[n:] - x[:-n]) * SR / n
        return v

    truth_t = np.arange(len(pos)) / SR
    out = {"output frames": len(deck), "silent output %": round(100.0 * float(np.mean(~good)), 2)}
    vd, vr = speed(deck, 5.0), speed(pos, 5.0)
    for name, (a, b) in SEG.items():
        m = np.flatnonzero((t_out >= a) & (t_out < b))
        if len(m) < SR // 2:
            out[name] = "no output"
            continue
        x, t = deck[m], t_out[m]
        r = {}
        if name in ("steady", "wow"):
            want = np.interp(t, truth_t, vr)
            err = (vd[m] - want)[SR // 50: -SR // 50]
            r["mean speed"] = round(float(np.mean(vd[m])), 5)
            r["speed error rms %"] = round(100 * float(np.std(err)), 3)
            r["speed error peak %"] = round(100 * float(np.max(np.abs(err - np.mean(err)))), 2)
        else:
            lags = np.arange(-0.005, 0.400, 0.0005)
            xs, ts = x[::44], t[::44]
            fit = [float(np.std(xs - np.interp(ts - lag, truth_t, pos))) for lag in lags]
            # The movement repeats (every 400 and 200 ms): the first of equally good places is the real one.
            k = next(i for i in range(len(fit)) if fit[i] <= 1.25 * min(fit) + 2e-5)
            while k + 1 < len(fit) and fit[k + 1] < fit[k]:
                k += 1
            best = (fit[k], lags[k])
            e = x - np.interp(t - best[1], truth_t, pos)
            r["latency ms"] = round(1000 * best[1], 1)
            r["position error rms ms"] = round(1000 * float(np.std(e)), 2)
            r["position error peak ms"] = round(1000 * float(np.max(np.abs(e - np.mean(e)))), 2)
            v = np.interp(t - best[1], truth_t, vr)
            r["speed match (correlation)"] = round(float(np.corrcoef(v, vd[m])[0, 1]), 4)
            if r["speed match (correlation)"] < 0.8:
                r["latency ms"] = "none: the deck does not follow"
        out[name] = r
    for name, at in (("start after 1 s stop", 19.0), ("start after 3.5 s stop", 26.5)):
        rec_on = truth_t[(truth_t > at - 0.3) & (np.abs(vr) >= 0.5)][0]
        m = np.flatnonzero((t_out > at - 0.3) & (t_out < at + 3.0) & (np.abs(vd) >= 0.5) & good)
        out[name] = {"latency ms": round(1000 * float(t_out[m[0]] - rec_on), 1) if len(m) else "never"}
        # From rest to one second later: the record's way minus the deck's, less the usual 1 to 2 ms behind. What the deck
        # misses here stays: the cue point drifts away from its sticker. (Whole milliseconds of silence are not seen.)
        a, b = np.searchsorted(t_out, at - 0.2), np.searchsorted(t_out, at + 1.0)
        way = np.interp(t_out[b], truth_t, pos) - np.interp(t_out[a], truth_t, pos)
        out[name]["movement lost ms"] = round(1000 * float(way - (deck[b] - deck[a])), 1)
    m = np.flatnonzero((t_out > 18.2) & (t_out < 18.9))
    out["held still"] = {"drift ms": round(1000 * float(np.ptp(deck[m][good[m]])), 2) if good[m].any() else 0.0}
    return out


if __name__ == "__main__":
    print(json.dumps(analyse(sys.argv[1]), indent=1))
