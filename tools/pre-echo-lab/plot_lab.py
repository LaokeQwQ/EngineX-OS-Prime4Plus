#!/usr/bin/env python3
"""#465 lab: plots for tools/pre-echo-lab/README.md.

    python3 -I tools/pre-echo-lab/plot_lab.py WORKDIR OUTDIR

WORKDIR holds the float WAVs and the events CSV that run-demos.sh renders. Needs numpy
and matplotlib (build host or laptop; nothing here runs on a deck)."""
import csv
import os
import struct
import sys

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402
import numpy as np  # noqa: E402

INK = "#1f2933"
DRY = "#9aa5b1"
COLOURS = {"pre": "#3d5afe", "rr": "#8e24aa", "echo": "#00897b", "rdelay": "#ef6c00"}


def read_wav(path):
    """32-bit float or 16-bit PCM stereo WAV -> (rate, left, right)."""
    with open(path, "rb") as f:
        data = f.read()
    if data[:4] != b"RIFF" or data[8:12] != b"WAVE":
        raise ValueError(path + ": not a WAV file")
    pos, fmt, rate, ch, bits, pcm = 12, None, None, None, None, None
    while pos + 8 <= len(data):
        tag, size = data[pos:pos + 4], struct.unpack("<I", data[pos + 4:pos + 8])[0]
        body = data[pos + 8:pos + 8 + size]
        if tag == b"fmt ":
            fmt, ch, rate = struct.unpack("<HHI", body[:8])
            bits = struct.unpack("<H", body[14:16])[0]
        elif tag == b"data":
            pcm = body
        pos += 8 + size + (size & 1)
    if fmt == 3 and bits == 32:
        x = np.frombuffer(pcm, dtype="<f4")
    elif fmt == 1 and bits == 16:
        x = np.frombuffer(pcm, dtype="<i2").astype(np.float32) / 32768.0
    else:
        raise ValueError(path + ": unsupported WAV format")
    x = x.reshape(-1, ch)
    return rate, x[:, 0].astype(np.float64), x[:, min(1, ch - 1)].astype(np.float64)


def pad(x, n):
    y = np.zeros(n)
    y[: min(n, len(x))] = x[:n]
    return y


def style(ax):
    ax.spines[["top", "right"]].set_visible(False)
    ax.tick_params(colors=INK, labelsize=8)
    ax.grid(alpha=0.25, linewidth=0.6)


def impulse_plot(work, out):
    modes = [
        ("pre", "Pre-echo (left): repeats from the future, growing towards the note"),
        ("rr", "Reverse reverb (left): a swell into the note, nothing after it"),
        ("echo", "Echo (right): repeats after the note"),
        ("rdelay", "Reverse delay (right): the note played backwards (two heads, half a beat apart)"),
    ]
    fig, axes = plt.subplots(4, 1, figsize=(9, 8.5), sharex=True)
    for ax, (key, title) in zip(axes, modes):
        rate, wet, dry = read_wav(os.path.join(work, "probe-%s.wav" % key))
        at = int(3.0625 * rate)
        t = (np.arange(len(wet)) - at) / rate
        sel = (t > -2.6) & (t < 2.6)
        ax.plot(t[sel], dry[sel], color=DRY, linewidth=0.7, label="dry note")
        ax.plot(t[sel], wet[sel], color=COLOURS[key], linewidth=0.6, label="wet only")
        ax.legend(loc="upper right", fontsize=7, frameon=False)
        ax.text(0.01, 0.92, title, transform=ax.transAxes, fontsize=9, color=INK, va="top")
        ax.set_ylabel("wet", fontsize=8, color=INK)
        style(ax)
    axes[0].text(0.0, 1.06, "A plucked note at 0 s (grey). 120 BPM, 1 beat = 0.5 s, feedback 0.5, 48 kHz",
                 transform=axes[0].transAxes, fontsize=8, color=INK)
    axes[-1].set_xlabel("seconds from the dry note", fontsize=9, color=INK)
    fig.tight_layout()
    fig.savefig(os.path.join(out, "responses.png"), dpi=110)
    plt.close(fig)


def vocal_plot(work, out):
    rate, dry, _ = read_wav(os.path.join(work, "01-dry.wav"))
    hit = 4 * 60.0 / 124.0  # the first sung phrase, beat 4
    rows = [("01-dry.wav", "Dry", DRY), ("02-pre-echo-1beat.wav", "Pre-echo, 1 beat", COLOURS["pre"]),
            ("03-reverse-reverb-1beat.wav", "Reverse reverb, 1 beat", COLOURS["rr"])]
    fig, axes = plt.subplots(len(rows), 1, figsize=(9, 6.5), sharex=True, sharey=True)
    for ax, (name, label, colour) in zip(axes, rows):
        _, left, _ = read_wav(os.path.join(work, name))
        dry = pad(dry, len(left))
        t = np.arange(len(left)) / rate
        sel = t < 4.2
        if name != "01-dry.wav":
            ax.plot(t[sel], dry[sel], color=DRY, linewidth=0.5, label="dry")
        ax.plot(t[sel], left[sel] - (0 if name == "01-dry.wav" else dry[sel]), color=colour,
                linewidth=0.5, label="wet only" if name != "01-dry.wav" else "dry")
        ax.axvline(hit, color=INK, linewidth=0.9, linestyle="--")
        ax.text(0.01, 0.9, label, transform=ax.transAxes, fontsize=9, color=INK)
        ax.legend(loc="upper right", fontsize=7, frameon=False)
        style(ax)
    axes[0].text(0.0, 1.06, "The first sung phrase starts at the dashed line; the left side is heard before it",
                 transform=axes[0].transAxes, fontsize=8, color=INK)
    axes[-1].set_xlabel("seconds", fontsize=9, color=INK)
    fig.tight_layout()
    fig.savefig(os.path.join(out, "vocal-swell.png"), dpi=110)
    plt.close(fig)

    fig, axes = plt.subplots(1, 2, figsize=(9, 3.4), sharey=True)
    for ax, (name, label) in zip(axes, [("01-dry.wav", "Dry"), ("03-reverse-reverb-1beat.wav", "Reverse reverb")]):
        _, left, _ = read_wav(os.path.join(work, name))
        seg = left[: int(3.0 * rate)]
        ax.specgram(seg, NFFT=1024, Fs=rate, noverlap=768, cmap="magma", vmin=-120)
        ax.axvline(hit, color="white", linewidth=0.8, linestyle="--")
        ax.set_ylim(0, 6000)
        ax.set_title(label, fontsize=9, color=INK)
        ax.set_xlabel("seconds", fontsize=8, color=INK)
        ax.tick_params(labelsize=8)
    axes[0].set_ylabel("Hz", fontsize=8, color=INK)
    fig.tight_layout()
    fig.savefig(os.path.join(out, "vocal-spectrogram.png"), dpi=110)
    plt.close(fig)


def performance_plot(work, out):
    rate, dry, _ = read_wav(os.path.join(work, "01-dry.wav"))
    _, perf, _ = read_wav(os.path.join(work, "07-performance.wav"))
    # the performance's dry signal is not 01-dry (it jumps at the cue): rebuild it from the
    # "centre" render, which is exactly dry
    _, centre, _ = read_wav(os.path.join(work, "performance-dry.wav"))
    wet = perf - centre
    events = []
    with open(os.path.join(work, "performance.csv")) as f:
        for row in csv.DictReader(f):
            events.append((float(row["seconds"]), row["event"]))
    t = np.arange(len(wet)) / rate
    fig = plt.figure(figsize=(10, 7.2))
    ax = fig.add_axes([0.07, 0.47, 0.9, 0.48])
    ax.plot(t, centre, color=DRY, linewidth=0.4, label="dry (as played)")
    ax.plot(t, wet, color=COLOURS["pre"], linewidth=0.4, label="wet only")
    for i, (s, e) in enumerate(events):
        ax.axvline(s, color=INK, linewidth=0.6, linestyle=":")
        ax.text(s, 1.02 + 0.045 * (i % 3), e, fontsize=6.5, color=INK, transform=ax.get_xaxis_transform())
    ax.set_xlim(0, t[-1])
    ax.legend(loc="lower right", fontsize=7, frameon=False)
    ax.set_xlabel("seconds", fontsize=8, color=INK)
    style(ax)
    zooms = [e for e in events if "generation" in e[1] or "scratch" in e[1]][:3]
    for k, (s, e) in enumerate(zooms):
        z = fig.add_axes([0.07 + k * 0.31, 0.07, 0.27, 0.27])
        sel = (t > s - 0.03) & (t < s + 0.05)
        z.plot((t[sel] - s) * 1000, wet[sel], color=COLOURS["pre"], linewidth=0.8)
        z.plot((t[sel] - s) * 1000, centre[sel], color=DRY, linewidth=0.6)
        z.axvline(0, color=INK, linewidth=0.6, linestyle=":")
        z.set_title(e[:44], fontsize=7, color=INK)
        z.set_xlabel("ms from the event", fontsize=7, color=INK)
        style(z)
    fig.savefig(os.path.join(out, "performance.png"), dpi=110)
    plt.close(fig)


def main():
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    work, out = sys.argv[1], sys.argv[2]
    os.makedirs(out, exist_ok=True)
    impulse_plot(work, out)
    vocal_plot(work, out)
    performance_plot(work, out)


if __name__ == "__main__":
    main()
