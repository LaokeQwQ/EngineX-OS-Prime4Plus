#!/usr/bin/env python3
"""src-lab (#464): measure every resampling method and write plots + REPORT.md.

Every number comes from running the real streaming converter (src_cli, built
from src_lab.c / src_lab_rt.h) on synthetic, seeded test signals, so a rerun
on any machine gives the same quality figures. CPU and memory come from the
src_bench CSV of the machine it ran on.

    python3 -I measure.py --cli /tmp/src-lab-build/src_cli \
        --bench /tmp/src-lab-build/bench.csv --out tools/src-lab/report

Needs numpy and matplotlib. Nothing here touches a deck, the hook or firmware.
"""
import argparse
import csv
import json
import os
import subprocess
import sys

import numpy as np

try:
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt
except ImportError:   # the measuring functions work without it (test_measure.py); main() draws and needs it
    plt = None

RATES = [44100, 48000, 88200, 96000]
PAIRS = [(a, b) for a in RATES for b in RATES if a != b]
PLOT_PAIRS = [(44100, 48000), (44100, 96000), (48000, 96000), (96000, 48000)]

# name, cli args, short description. The order is the categorical colour order.
METHODS = [
    ("cubic", ["--kind", "cubic"], "4-point Catmull-Rom, no anti-alias filter (model of the 5.3.0 method #464 describes)"),
    ("sinc32", ["--kind", "sinc", "--taps", "32"], "Kaiser sinc, 32 taps, beta 9, corner 0.97 (FFmpeg-swr-like defaults; #464 says 5.4 uses something like it)"),
    ("sinc64", ["--kind", "sinc", "--taps", "64"], "Kaiser sinc, 64 taps, beta 9, corner 0.97"),
    ("sinc128", ["--kind", "sinc", "--taps", "128"], "Kaiser sinc, 128 taps, beta 9, corner 0.97"),
    ("minphase32", ["--kind", "sinc-minphase", "--taps", "32"], "minimum-phase version of sinc32"),
    ("minphase64", ["--kind", "sinc-minphase", "--taps", "64"], "minimum-phase version of sinc64"),
    ("minphase128", ["--kind", "sinc-minphase", "--taps", "128"], "minimum-phase version of sinc128"),
    ("sinc64-c0.91", ["--kind", "sinc", "--taps", "64", "--cutoff", "0.91"], "sinc64 with the corner at 0.91 of Nyquist (~20 kHz at 44.1 kHz)"),
]
COLORS = ["#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac", "#008a17", "#6a4ce2", "#ec4647"]
TEXT, MUTED, GRID = "#191919", "#666666", "#e6e6e6"


def style(name):
    """Min-phase variants share their linear twin's magnitude: draw them dashed so both stay visible."""
    return "--" if name.startswith("minphase") else "-"


if plt:
    plt.rcParams.update({
        "figure.dpi": 110, "savefig.dpi": 110, "font.size": 9,
        "axes.edgecolor": MUTED, "axes.labelcolor": TEXT, "xtick.color": MUTED, "ytick.color": MUTED,
        "axes.grid": True, "grid.color": GRID, "grid.linewidth": 0.6, "axes.spines.top": False,
        "axes.spines.right": False, "legend.frameon": False, "lines.linewidth": 1.4,
    })


def khz(r):
    return f"{r / 1000:g}k"


def pair_name(p):
    return f"{khz(p[0])}->{khz(p[1])}"


def pair_slug(p):
    return f"{khz(p[0]).replace('.', '_')}_to_{khz(p[1]).replace('.', '_')}"


class Converter:
    def __init__(self, cli):
        self.cli = cli
        self.info_cache = {}

    def run(self, method, pair, x, info=False):
        """x: (n,) mono or (n, 2) float array at pair[0]. Returns (m, 2) at pair[1]."""
        name, args, _ = method
        if x.ndim == 1:
            x = np.stack([x, x], axis=1)
        cmd = [self.cli, "--in", str(pair[0]), "--out", str(pair[1]), *args, "--flush"]
        if info:
            cmd.append("--info")
        p = subprocess.run(cmd, input=np.ascontiguousarray(x, dtype="<f4").tobytes(),
                           capture_output=True, check=True)
        y = np.frombuffer(p.stdout, dtype="<f4").reshape(-1, 2).astype(np.float64)
        if info:
            self.info_cache[(name, pair)] = json.loads(p.stderr.decode().strip().splitlines()[-1])
        return y

    def info(self, method, pair):
        key = (method[0], pair)
        if key not in self.info_cache:
            self.run(method, pair, np.zeros(16), info=True)
        return self.info_cache[key]


def fit_tone(y, f, fs):
    """Least squares sin + cos + DC at f. Returns (amplitude, residual rms)."""
    n = np.arange(len(y))
    w = 2 * np.pi * f * n / fs
    A = np.stack([np.sin(w), np.cos(w), np.ones_like(w)], axis=1)
    coef, *_ = np.linalg.lstsq(A, y, rcond=None)
    resid = y - A @ coef
    return float(np.hypot(coef[0], coef[1])), float(np.sqrt(np.mean(resid ** 2)))


def tone_set(fs_in):
    nyq = fs_in / 2
    lo = np.geomspace(20, 12000, 28)
    hi = np.linspace(12500, 0.995 * nyq, 36)
    return np.unique(np.round(np.concatenate([lo, hi]), 1))


def measure_tones(conv, method, pair, seg_s=0.2):
    """Frequency response (dB) and residual relative to input RMS (dB) per tone."""
    fs_in, fs_out = pair
    tones = tone_set(fs_in)
    seg = int(seg_s * fs_in)
    fade = int(0.004 * fs_in)
    win = np.ones(seg)
    win[:fade] = 0.5 - 0.5 * np.cos(np.pi * np.arange(fade) / fade)
    win[-fade:] = win[:fade][::-1]
    t = np.arange(seg) / fs_in
    x = np.concatenate([0.5 * np.sin(2 * np.pi * f * t) * win for f in tones])
    y = conv.run(method, pair, x)[:, 0]
    lat = conv.info(method, pair)["latency_in_frames"]
    resp, resid = [], []
    for i, f in enumerate(tones):
        a = int(((i * seg + 0.3 * seg) + lat) * fs_out / fs_in)
        b = int(((i * seg + 0.7 * seg) + lat) * fs_out / fs_in)
        seg_y = y[a:b]
        if f < fs_out / 2 * 0.999:
            amp, r = fit_tone(seg_y, f, fs_out)
            resp.append(20 * np.log10(max(amp, 1e-12) / 0.5))
            resid.append(20 * np.log10(max(r, 1e-12) / (0.5 / np.sqrt(2))))
        else:  # above the output Nyquist: everything that comes out is alias
            resp.append(np.nan)
            r = np.sqrt(np.mean((seg_y - seg_y.mean()) ** 2))
            resid.append(20 * np.log10(max(r, 1e-12) / (0.5 / np.sqrt(2))))
    return tones, np.array(resp), np.array(resid)


def spectrum(conv, method, pair, f=17000.0, seconds=1.0):
    fs_in, fs_out = pair
    n = int(seconds * fs_in)
    x = 0.5 * np.sin(2 * np.pi * f * np.arange(n) / fs_in)
    y = conv.run(method, pair, x)[:, 0]
    y = y[len(y) // 4: len(y) // 4 + 32768]
    k = np.arange(len(y))
    # 4-term Blackman-Harris: sidelobes below -92 dB
    w = (0.35875 - 0.48829 * np.cos(2 * np.pi * k / len(y)) + 0.14128 * np.cos(4 * np.pi * k / len(y))
         - 0.01168 * np.cos(6 * np.pi * k / len(y)))
    Y = np.abs(np.fft.rfft(y * w)) / (np.sum(w) / 2)
    return np.fft.rfftfreq(len(y), 1 / fs_out), 20 * np.log10(np.maximum(Y / 0.5, 1e-12))


def impulse(conv, method, pair, pos_s=0.2):
    fs_in, fs_out = pair
    x = np.zeros(int(0.5 * fs_in))
    i0 = int(pos_s * fs_in)
    x[i0] = 1.0
    y = conv.run(method, pair, x)[:, 0]
    return y, i0 * fs_out / fs_in


def ir_metrics(y, fs_out):
    pk = int(np.argmax(np.abs(y)))
    a = np.abs(y) / abs(y[pk])
    k = pk
    while k > 0 and np.sign(y[k - 1]) == np.sign(y[pk]) and y[k - 1] != 0:
        k -= 1
    energy = y ** 2
    pre_share = energy[:k].sum() / energy.sum()
    out = {"peak_frame": pk, "pre_energy_db": 10 * np.log10(max(pre_share, 1e-30))}
    for thr in (60, 100):
        above = np.nonzero(a > 10 ** (-thr / 20))[0]
        out[f"pre_ms_{thr}"] = 1000 * (pk - above[0]) / fs_out
        out[f"post_ms_{thr}"] = 1000 * (above[-1] - pk) / fs_out
    return out


def group_delay(y, fs_out, centre, n=8192):
    a = int(centre) - n // 2
    h = y[a:a + n]
    k = np.arange(n)
    H = np.fft.rfft(h)
    G = np.fft.rfft(k * h)
    with np.errstate(invalid="ignore", divide="ignore"):
        gd = np.real(G / np.where(np.abs(H) > 1e-9, H, np.nan)) + a  # in output frames, absolute
    return np.fft.rfftfreq(n, 1 / fs_out), gd


def isp_signals(fs):
    n = int(0.5 * fs)
    k = np.arange(n)
    rng = np.random.default_rng(464)
    sigs = {}
    sigs["fs/4 at 45 deg"] = np.sin(2 * np.pi * k / 4 + np.pi / 4)
    sq = np.sign(np.sin(2 * np.pi * 1000 * k / fs + 0.1))
    sigs["naive 1 kHz square"] = sq
    # A loud master: pink-ish noise + kick, then hard clipped with 2 % of samples at the rails.
    white = rng.standard_normal(n)
    b = np.fft.rfft(white)
    f = np.fft.rfftfreq(n, 1 / fs)
    b[1:] /= np.sqrt(f[1:])
    b[0] = 0
    pink = np.fft.irfft(b, n)
    kick = np.zeros(n)
    beat = int(fs * 60 / 128)
    env = np.exp(-np.arange(int(0.25 * fs)) / (0.06 * fs)) * np.sin(2 * np.pi * 55 * np.arange(int(0.25 * fs)) / fs)
    for s in range(0, n - len(env), beat):
        kick[s:s + len(env)] += env
    mix = pink / np.max(np.abs(pink)) + 0.8 * kick
    lim = np.quantile(np.abs(mix), 0.98)
    sigs["clipped loud master"] = np.clip(mix, -lim, lim)
    for key in sigs:
        sigs[key] = sigs[key] / np.max(np.abs(sigs[key]))  # 0 dBFS sample peak
    return sigs


def true_peak_reference(x, over=16):
    """Ideal band-limited reconstruction peak: FFT zero-padding (periodic)."""
    n = len(x)
    X = np.fft.rfft(x)
    # Upsampling turns the self-conjugate Nyquist bin into two bins.
    if n % 2 == 0 and over > 1:
        X[-1] *= 0.5
    y = np.fft.irfft(X, n * over) * over
    y = y[len(y) // 10: -len(y) // 10]  # the FFT treats x as periodic: skip the wrap-around seam
    return 20 * np.log10(np.max(np.abs(y)))


def read_bench(path):
    if not path or not os.path.exists(path):
        return []
    with open(path, newline="") as f:
        return list(csv.DictReader(f))


def save(fig, out, name):
    path = os.path.join(out, name)
    fig.savefig(path, bbox_inches="tight", facecolor="white")
    plt.close(fig)
    return name


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--cli", required=True)
    ap.add_argument("--bench", default="")
    ap.add_argument("--bench-host", default="this machine")
    ap.add_argument("--out", required=True)
    args = ap.parse_args()
    if plt is None:
        ap.error("matplotlib is needed to draw the report")
    os.makedirs(args.out, exist_ok=True)
    conv = Converter(os.path.abspath(args.cli))
    results = {"methods": [m[0] for m in METHODS], "pairs": {}}

    # ---- frequency response and aliasing, every pair --------------------------------
    tone_data = {}
    for pair in PAIRS:
        for m in METHODS:
            tone_data[(m[0], pair)] = measure_tones(conv, m, pair)
        print("tones", pair_name(pair), file=sys.stderr)

    # ---- impulse response, group delay -----------------------------------------------
    ir_data, gd_data = {}, {}
    for pair in PAIRS:
        for m in METHODS:
            y, centre = impulse(conv, m, pair)
            ir_data[(m[0], pair)] = (y, ir_metrics(y, pair[1]))
            f, gd = group_delay(y, pair[1], centre + conv.info(m, pair)["latency_in_frames"] * pair[1] / pair[0])
            gd_data[(m[0], pair)] = (f, gd - centre)  # output frames after the impulse

    # ---- inter-sample peaks ------------------------------------------------------------
    isp = {}
    isp_pairs = [(44100, 48000), (44100, 96000), (48000, 96000), (96000, 48000)]
    isp_ref = {}
    for pair in isp_pairs:
        sigs = isp_signals(pair[0])
        for sname, x in sigs.items():
            isp_ref[(sname, pair)] = true_peak_reference(x)
            for m in METHODS:
                y = conv.run(m, pair, x)
                skip = int(0.05 * pair[1])
                isp[(m[0], pair, sname)] = 20 * np.log10(np.max(np.abs(y[skip:-skip])))

    # ---- summary table per pair --------------------------------------------------------
    def band(tones, vals, lo, hi):
        sel = (tones >= lo) & (tones <= hi) & np.isfinite(vals)
        return vals[sel]

    summary = {}
    for pair in PAIRS:
        for m in METHODS:
            tones, resp, resid = tone_data[(m[0], pair)]
            low_nyq = min(pair) / 2
            info = conv.info(m, pair)
            irm = ir_data[(m[0], pair)][1]
            f, gd = gd_data[(m[0], pair)]
            def gd_at(hz):
                if hz >= 0.95 * low_nyq:
                    return float("nan")
                return float((np.interp(hz, f, gd) - np.interp(1000, f, gd)) * 1000 / pair[1])
            s = {
                "taps_per_phase": info["taps_per_phase"],
                "latency_ms": info["latency_ms"],
                "resp_10k": float(np.interp(10000, tones, resp)),
                "resp_16k": float(np.interp(16000, tones, resp)),
                "resp_20k": float(np.interp(20000, tones, resp)) if 20000 < 0.995 * min(pair) / 2 else float("nan"),
                "minus3db_hz": float("nan"),
                "alias_audible_db": float(np.max(band(tones, resid, 20, 20000))),
                "alias_any_db": float(np.max(resid)),
                "pre_energy_db": irm["pre_energy_db"],
                "pre_ms_60": irm["pre_ms_60"], "post_ms_60": irm["post_ms_60"],
                "pre_ms_100": irm["pre_ms_100"], "post_ms_100": irm["post_ms_100"],
                "gd_spread_10k_ms": gd_at(10000), "gd_spread_18k_ms": gd_at(18000),
                "table_bytes": info["table_bytes"], "state_bytes": info["state_bytes"],
            }
            ok = np.isfinite(resp) & (resp < -3.0) & (tones > 1000)
            if ok.any():
                s["minus3db_hz"] = float(tones[np.argmax(ok)])
            summary[(m[0], pair)] = s
    results["pairs"] = {pair_name(p): {m[0]: summary[(m[0], p)] for m in METHODS} for p in PAIRS}
    results["isp"] = {pair_name(p): {s: {"reference_true_peak_db": isp_ref[(s, p)],
                                         **{m[0]: isp[(m[0], p, s)] for m in METHODS}}
                                     for s in isp_signals(p[0])} for p in isp_pairs}

    # ---- plots -------------------------------------------------------------------------
    figs = {}
    for pair in PLOT_PAIRS:
        slug = pair_slug(pair)
        fig, axs = plt.subplots(2, 1, figsize=(8.2, 6.4), sharex=False)
        for i, m in enumerate(METHODS):
            tones, resp, resid = tone_data[(m[0], pair)]
            axs[0].plot(tones, resp, color=COLORS[i], ls=style(m[0]), label=m[0])
            axs[1].plot(tones, resid, color=COLORS[i], ls=style(m[0]), label=m[0])
        nyq = min(pair) / 2
        axs[0].set_xlim(10000, pair[0] / 2)
        axs[0].set_ylim(-12, 1)
        axs[0].set_ylabel("level (dB)")
        axs[0].set_title(f"{pair_name(pair)}: frequency response (top) and alias/image residual (bottom)", color=TEXT, loc="left")
        axs[0].axvline(nyq, color=MUTED, lw=0.8, ls=":")
        axs[0].legend(ncol=4, fontsize=8, loc="lower left")
        axs[1].set_xscale("log")
        axs[1].set_xlim(20, pair[0] / 2)
        axs[1].set_ylim(-160, 5)
        axs[1].set_ylabel("residual / input RMS (dB)")
        axs[1].set_xlabel("input tone (Hz)")
        axs[1].axvline(nyq, color=MUTED, lw=0.8, ls=":")
        figs[f"response_{slug}"] = save(fig, args.out, f"response_{slug}.png")

        fig, axs = plt.subplots(2, 4, figsize=(11, 4.6), sharex=True, sharey=True)
        for i, m in enumerate(METHODS):
            y, irm = ir_data[(m[0], pair)]
            ax = axs.flat[i]
            pk = irm["peak_frame"]
            t = (np.arange(len(y)) - pk) * 1000 / pair[1]
            ax.plot(t, y / abs(y[pk]), color=COLORS[i], lw=1.1)
            ax.set_xlim(-1.0, 1.5)
            ax.set_ylim(-0.3, 1.05)
            ax.set_title(m[0], color=TEXT, fontsize=9, loc="left")
        for ax in axs[1]:
            ax.set_xlabel("ms from peak")
        fig.suptitle(f"{pair_name(pair)}: impulse response (one input-rate impulse, normalised)", color=TEXT, x=0.01, ha="left")
        figs[f"impulse_{slug}"] = save(fig, args.out, f"impulse_{slug}.png")

        fig, ax = plt.subplots(figsize=(8.2, 3.8))
        for i, m in enumerate(METHODS):
            y, irm = ir_data[(m[0], pair)]
            pk = irm["peak_frame"]
            t = (np.arange(len(y)) - pk) * 1000 / pair[1]
            ax.plot(t, 20 * np.log10(np.maximum(np.abs(y) / abs(y[pk]), 1e-9)), color=COLORS[i], lw=0.9,
                    ls=style(m[0]), label=m[0])
        ax.set_xlim(-2.0, 3.0)
        ax.set_ylim(-160, 3)
        ax.set_xlabel("ms from peak")
        ax.set_ylabel("|h| (dB re peak)")
        ax.set_title(f"{pair_name(pair)}: ringing envelope (pre-ringing left of 0, post-ringing right)", color=TEXT, loc="left")
        ax.legend(ncol=8, fontsize=8, loc="upper center", bbox_to_anchor=(0.5, -0.18))
        figs[f"ringing_{slug}"] = save(fig, args.out, f"ringing_{slug}.png")

        fig, ax = plt.subplots(figsize=(8.2, 3.6))
        for i, m in enumerate(METHODS):
            f, gd = gd_data[(m[0], pair)]
            sel = (f > 20) & (f < 0.95 * min(pair) / 2)
            ax.plot(f[sel], gd[sel] * 1000 / pair[1], color=COLORS[i], ls=style(m[0]), label=m[0])
        ax.set_xscale("log")
        ax.set_xlabel("frequency (Hz)")
        ax.set_ylabel("group delay (ms)")
        ax.set_title(f"{pair_name(pair)}: group delay (flat = no phase distortion)", color=TEXT, loc="left")
        ax.legend(ncol=8, fontsize=8, loc="upper center", bbox_to_anchor=(0.5, -0.18))
        figs[f"group_delay_{slug}"] = save(fig, args.out, f"group_delay_{slug}.png")

    pair = (44100, 48000)
    fig, axs = plt.subplots(3, 1, figsize=(8.2, 6.6), sharex=True)
    for ax, mi in zip(axs, [0, 1, 3]):
        f, s = spectrum(conv, METHODS[mi], pair)
        ax.plot(f, s, color=COLORS[mi], lw=0.9)
        ax.set_ylim(-170, 5)
        ax.set_title(f"{METHODS[mi][0]}: 17 kHz tone, 44.1k->48k output spectrum", color=TEXT, fontsize=9, loc="left")
        ax.set_ylabel("dBFS")
    axs[-1].set_xlabel("Hz")
    figs["spectrum_17k"] = save(fig, args.out, "spectrum_17k_44k1_to_48k.png")

    fig, axs = plt.subplots(1, 3, figsize=(11, 3.6), sharey=True)
    sig_names = list(isp_signals(44100).keys())
    for ax, sname in zip(axs, sig_names):
        p = (44100, 96000)
        vals = [isp[(m[0], p, sname)] for m in METHODS]
        ax.bar(range(len(METHODS)), vals, color=COLORS, width=0.7)
        ax.axhline(isp_ref[(sname, p)], color=TEXT, lw=1, ls="--")
        ax.axhline(0, color=MUTED, lw=0.8)
        ax.set_xticks(range(len(METHODS)), [m[0] for m in METHODS], rotation=60, ha="right", fontsize=8)
        ax.set_title(f"{sname}\n(dashed: ideal reconstruction)", color=TEXT, fontsize=9, loc="left")
        for i, v in enumerate(vals):
            ax.text(i, v + 0.05, f"{v:+.2f}", ha="center", va="bottom", fontsize=7, color=TEXT)
    axs[0].set_ylabel("output peak (dBFS), input sample peak 0 dBFS")
    fig.suptitle("44.1k->96k inter-sample peaks", color=TEXT, x=0.01, y=1.06, ha="left")
    figs["isp"] = save(fig, args.out, "isp_44k1_to_96k.png")

    bench = read_bench(args.bench)
    if bench:
        fig, axs = plt.subplots(1, 2, figsize=(11, 3.6), sharey=True)
        for ax, p in zip(axs, [(44100, 96000), (48000, 96000)]):
            rows = [r for r in bench if int(r["in"]) == p[0] and int(r["out"]) == p[1]]
            paths = sorted({r["path"] for r in rows})
            width = 0.8 / max(1, len(paths))
            for j, path in enumerate(paths):
                vals = [next((float(r["cpu_pct_one_core"]) for r in rows if r["method"] == m[0] and r["path"] == path), np.nan)
                        for m in METHODS]
                xs = np.arange(len(METHODS)) + (j - (len(paths) - 1) / 2) * width
                ax.bar(xs, vals, width=width * 0.92, color=COLORS if len(paths) == 1 else None, label=path)
                for x0, v in zip(xs, vals):
                    ax.text(x0, v, f"{v:.2f}", ha="center", va="bottom", fontsize=7, color=TEXT)
            ax.set_xticks(range(len(METHODS)), [m[0] for m in METHODS], rotation=60, ha="right", fontsize=8)
            ax.set_title(f"{pair_name(p)}, one stereo stream", color=TEXT, fontsize=9, loc="left")
            if len(paths) > 1:
                ax.legend()
        axs[0].set_ylabel("% of one core")
        fig.suptitle(f"CPU, {args.bench_host}", color=TEXT, x=0.01, y=1.02, ha="left", fontsize=9)
        figs["cpu"] = save(fig, args.out, "cpu.png")

    with open(os.path.join(args.out, "results.json"), "w") as f:
        json.dump(results, f, indent=1, default=float)
    write_report(args, results, summary, isp, isp_ref, isp_pairs, bench, figs)


def fmt(v, spec="{:.2f}"):
    return "–" if v is None or (isinstance(v, float) and not np.isfinite(v)) else spec.format(v)


def pre_energy(db):
    return "none" if db < -200 else f"{db:.1f}"


def write_report(args, results, summary, isp, isp_ref, isp_pairs, bench, figs):
    L = []
    w = L.append
    w("# src-lab measurement report (#464)\n")
    w("Generated by `tools/src-lab/measure.py` from the streaming converter in `tools/src-lab/`. "
      "Quality figures are deterministic (seeded synthetic signals, float32 converter). "
      f"CPU figures are from {args.bench_host} and do not stand for a deck.\n")
    w("These are measurements of this lab's own implementations. `cubic` and `sinc32` are *models* of what "
      "the #464 report describes for Engine 5.3.0 and 5.4.0; they have not been checked against Engine's own "
      "converter, so nothing here claims parity with the stock firmware.\n")
    w("## Methods\n")
    w("| name | method |\n| --- | --- |")
    for m in METHODS:
        w(f"| `{m[0]}` | {m[2]} |")
    w("")
    w("Taps are per output sample at the input rate; when downsampling the filter widens by in/out "
      "(96k->44.1k sinc64 uses 140 taps per phase). All phases are exact (L = out/gcd, up to 320 phases), "
      "so there is no phase interpolation error and no clock drift.\n")

    for pair in [(44100, 48000), (44100, 96000), (48000, 96000), (96000, 48000), (88200, 96000), (48000, 44100)]:
        w(f"## {pair_name(pair)}\n")
        w("| method | taps | latency ms | 10k dB | 16k dB | 20k dB | -3 dB at | worst residual vs input, tones to 20 kHz (dB) | "
          "pre-ring energy dB | pre-ring ms (-60/-100 dB) | post-ring ms (-60/-100 dB) | group-delay spread 18k ms |")
        w("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
        for m in METHODS:
            s = summary[(m[0], pair)]
            w(f"| `{m[0]}` | {s['taps_per_phase']} | {fmt(s['latency_ms'], '{:.3f}')} | {fmt(s['resp_10k'])} | "
              f"{fmt(s['resp_16k'])} | {fmt(s['resp_20k'])} | {fmt(s['minus3db_hz'], '{:.0f} Hz')} | "
              f"{fmt(s['alias_audible_db'], '{:.1f}')} | {pre_energy(s['pre_energy_db'])} | "
              f"{fmt(s['pre_ms_60'], '{:.2f}')} / {fmt(s['pre_ms_100'], '{:.2f}')} | "
              f"{fmt(s['post_ms_60'], '{:.2f}')} / {fmt(s['post_ms_100'], '{:.2f}')} | {fmt(s['gd_spread_18k_ms'], '{:.3f}')} |")
        w("")
        slug = pair_slug(pair)
        for key, title in (("response", "Frequency response and alias/image residual"),
                           ("impulse", "Impulse response"), ("ringing", "Ringing envelope"),
                           ("group_delay", "Group delay")):
            if f"{key}_{slug}" in figs:
                w(f"![{title} {pair_name(pair)}]({figs[f'{key}_{slug}']})\n")

    w("## Aliasing and imaging in one picture\n")
    w(f"![17 kHz tone spectra]({figs['spectrum_17k']})\n")
    w("## Inter-sample peaks\n")
    w("Each input is normalised to a 0 dBFS *sample* peak. The output peak shows how much headroom the "
      "converter needs before a fixed-point stage; the reference is an ideal 16x band-limited reconstruction "
      "of the input at the input rate. When downsampling, part of the input lies above the new Nyquist and is "
      "filtered out, so the reference overstates what the output should reach: the fs/4 tone of a 96 kHz input "
      "*is* the 48 kHz Nyquist and is removed (the cubic keeps it only because 96k->48k is plain decimation for it).\n")
    for pair in isp_pairs:
        w(f"**{pair_name(pair)}**\n")
        names = list(isp_signals(pair[0]).keys())
        w("| method | " + " | ".join(names) + " |")
        w("| --- | " + " | ".join("---:" for _ in names) + " |")
        w("| *ideal reconstruction* | " + " | ".join(f"{isp_ref[(n, pair)]:+.2f}" for n in names) + " |")
        for m in METHODS:
            w(f"| `{m[0]}` | " + " | ".join(f"{isp[(m[0], pair, n)]:+.2f}" for n in names) + " |")
        w("")
    w(f"![Inter-sample peaks]({figs['isp']})\n")

    w("## CPU and memory\n")
    if bench:
        w(f"Host: {args.bench_host}. One stereo stream, blocks of about 225 output frames, CPU cost uses the least of three passes per block; maximum and deadline misses include every pass.\n")
        w("| method | pair | path | taps | ns / out frame | % of one core | worst block µs | % of block | misses | table KiB | state KiB | init ms |")
        w("| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
        for r in bench:
            if (int(r["in"]), int(r["out"])) not in [(44100, 96000), (48000, 96000), (96000, 48000), (44100, 48000)]:
                continue
            w(f"| `{r['method']}` | {pair_name((int(r['in']), int(r['out'])))} | {r['path']} | {r['taps_per_phase']} | "
              f"{float(r['ns_per_out_frame']):.1f} | {float(r['cpu_pct_one_core']):.3f} | {float(r['worst_block_us']):.1f} | "
              f"{float(r['block_budget_pct']):.2f} | {r['misses']} | {int(r['table_bytes']) / 1024:.1f} | {int(r['state_bytes']) / 1024:.1f} | "
              f"{float(r['init_ms']):.1f} |")
        w("")
        if "cpu" in figs:
            w(f"![CPU]({figs['cpu']})\n")
    else:
        w("No bench CSV was given.\n")
    w("Full numbers for all 12 rate pairs: `results.json` next to this file.\n")
    with open(os.path.join(args.out, "REPORT.md"), "w") as f:
        f.write("\n".join(L))


if __name__ == "__main__":
    main()
