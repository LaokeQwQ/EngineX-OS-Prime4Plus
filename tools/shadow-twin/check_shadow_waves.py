#!/usr/bin/env python3
"""Is the shadow the source's picture? For every kind of file: both units' large waveforms block by block, and both units' beat grids
against the kicks as they are drawn.

The songs are made here: a kick on every beat of a known tempo, at a known place. Unit A loads each one (never analysed, then once
more; with --stick also from a rekordbox stick), unit B shows it as its shadow. The hook of this check's build writes every finished large waveform to /tmp/waves (wave_record.h):
the kicks of the picture come from there, whatever a codec puts before the music. The grid is what the stopped deck answers: the
position and BeatNumber, at four places of the song. A grid that stands beside the kicks on either unit, or a block that differs, fails.

    ENGINEX_WAVE_RECORD=1 SHADOW_TWIN_WORK=<fresh> python3 tools/shadow-twin/twin.py build --local
    SHADOW_TWIN_WORK=<same> enginex-run exclusive -- python3 tools/shadow-twin/check_shadow_waves.py [--only wav,mp3]
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import struct
import subprocess
import sys
import time
from pathlib import Path

import numpy as np

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_link_ondemand as clo  # noqa: E402
import rb_stick  # noqa: E402
import twin  # noqa: E402
from check_load_times import stop  # noqa: E402

# name: file ending, ffmpeg's output arguments, sample rate, tempo, first kick in seconds
SONGS = {
    "wav": ("wav", ["-c:a", "pcm_s16le"], 44100, 126.0, 0.310),
    "wav48": ("wav", ["-c:a", "pcm_s24le"], 48000, 128.0, 0.523),
    "flac": ("flac", ["-c:a", "flac"], 44100, 97.5, 0.310),  # with 1.217 s Engine's analysis puts the grid 13 ms late, the official software alike
    "mp3": ("mp3", ["-c:a", "libmp3lame", "-b:a", "320k"], 44100, 124.0, 0.412),
    "mp3vbr": ("mp3", ["-c:a", "libmp3lame", "-q:a", "2"], 44100, 132.0, 0.087),
    "mp3noinfo": ("mp3", ["-c:a", "libmp3lame", "-b:a", "256k", "-write_xing", "0", "-id3v2_version", "0"], 44100, 120.0, 0.655),
    "mp348": ("mp3", ["-c:a", "libmp3lame", "-b:a", "320k"], 48000, 140.0, 0.240),
    "m4a": ("m4a", ["-c:a", "aac", "-b:a", "256k"], 44100, 128.0, 0.377),
}
# From a rekordbox stick in A, with rekordbox's analysis: codec of rb_stick, tempo, first kick in seconds
STICK = {
    "rb-wav": ("wav", 126.0, 0.310),
    "rb-aiff": ("aiff", 132.0, 0.087),
    "rb-flac": ("flac", 97.5, 0.217),
    "rb-mp3": ("mp3", 124.0, 0.412),
    "rb-mp3noinfo": ("mp3-noinfo", 120.5, 0.455),
    "rb-m4a": ("m4a", 128.0, 0.377),
}
VOLUME = "RBGRID"
# Engine counts the places of an AAC file from one frame before the music, and draws picture, grid and playhead there alike.
PLAYER = {"m4a": 1024, "rb-m4a": 1024}
SECONDS = 64
PLACES = (0.11, 0.37, 0.62, 0.93)
LIMIT_MS = float(os.environ.get("CSW_LIMIT_MS", "3"))  # the grid against the drawn kicks
RB_LIMIT_MS = LIMIT_MS + 3  # rekordbox's picture has a step of 6.7 ms and rises a little earlier
EARLY = 0.62  # of a block of 9.5 ms: how far before the kick the picture's low band has come half way up (measured on the lossless songs)
PAIR_MS = 0.1  # the shadow's grid against the source's


def synth(rate: int, bpm: float, first: float, seed: int) -> np.ndarray:
    n = rate * SECONDS
    t = np.arange(n) / rate
    beat = 60.0 / bpm
    since = np.where(t >= first, np.mod(t - first, beat), 9.0)
    rng = np.random.default_rng(seed)
    bar = np.floor(np.maximum(0, t - first) / beat).astype(int) % 4
    kick = np.exp(-since * 16.0) * np.sin(2 * np.pi * (50.0 * since + 2.2 * (1 - np.exp(-since * 32.0)))) * np.where(bar == 0, 1.0, 0.9)
    half = np.mod(since + beat / 2, beat)
    hat = np.where(since < 9, np.exp(-half * 80.0), 0.0) * rng.standard_normal(n)
    clap = np.where((since < 9) & (bar % 2 == 1), np.exp(-since * 26.0), 0.0) * rng.standard_normal(n)
    chord = sum(np.sin(2 * np.pi * f * t + p) for f, p in ((440.0, 0.1), (523.25, 1.3), (659.25, 2.2))) * (0.5 + 0.5 * np.sin(2 * np.pi * t / 9.0))
    return np.clip(0.66 * kick + 0.10 * hat + 0.12 * clap + 0.05 * chord, -0.98, 0.98).astype("<f4")


def make(name: str, folder: Path) -> str:
    ext, args, rate, bpm, first = SONGS[name]
    f = folder / f"grid-{name}.{ext}"
    pcm = synth(rate, bpm, first, len(name) + int(bpm))
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "f32le", "-ar", str(rate), "-ac", "1", "-i", "-", "-ac", "2", *args, "-metadata", f"title=Grid {name}", str(f)],
                   input=pcm.tobytes(), check=True)
    return f.name


DECK = """JSON.stringify((function(){const g=p=>root.rtTr('/Engine/Deck1'+p)||{},at=(root.scShadowAt&&root.scShadowAt[1])||{};
return {file:g('/Track/FileName').string||'',loading:!!g('/Track/SongLoading').state,loaded:!!g('/Track/SongLoaded').state,an:!!g('/Track/SongAnalyzed').state,
wf:PlanckGUI.waveformPositionItem?PlanckGUI.waveformPositionItem(1).currentPosition:null,bpm:g('/OriginalBPM').unnormalized||0,pos:g('/Track/TrackPosition').unnormalized,beat:g('/BeatNumber').unnormalized,sr:g('/Track/SampleRate').value||0,ready:!!at.ready}})())"""


def deck(side: str) -> dict:
    return twin.evj(side, DECK, timeout=40)


def wait(fn, seconds: float, what: str):
    end, last = time.monotonic() + seconds, None
    while time.monotonic() < end:
        last = fn()
        if last:
            return last
        time.sleep(0.2)
    raise AssertionError(f"waited {seconds:.0f} s for {what}")


def waves(side: str) -> list[dict]:
    out = []
    for p in sorted((twin.WORK / side / "tmp/waves").glob("*.wave")):
        b = p.read_bytes()
        known, frames, _, count, n, _ = struct.unpack("<6i", b[5:29])
        out.append(dict(n=int(p.stem), known=known, frames=frames, name=b[57 : 57 + n].decode().split("/")[-1],
                        w=np.frombuffer(b, dtype="<u2", count=6 * count, offset=57 + n).reshape(-1, 6)))
    return out


def kicks(w: dict, rate: int, bpm: float) -> tuple[float, float, int]:
    """Where the kicks stand in the picture: the place of one in samples within a beat, the spread in ms, how many. The low band jumps up at a kick."""
    low = w["w"][:, 0].astype(float)
    beat = 60.0 / bpm * rate
    top = np.percentile(low, 98)
    i = np.nonzero((low[1:] > 0.5 * top) & (low[:-1] < 0.3 * top))[0] + 1
    at = (i - 1 + EARLY + (0.5 * top - low[i - 1]) / np.maximum(1.0, low[i] - low[i - 1])) * w["frames"]
    a = np.exp(2j * np.pi * at / beat)
    mean = a.mean()
    off = np.angle(a / mean) / (2 * np.pi) * beat / rate * 1000
    return float(np.angle(mean) / (2 * np.pi) * beat) % beat, float(np.std(off)), len(i)


def off_ms(grid: float, kick: float, beat: float, rate: int) -> float:
    d = (grid - kick) / beat
    return (d - round(d)) * beat / rate * 1000


def grid_at(side: str) -> dict:
    """The stopped deck's grid. pos is Engine's own place (after a seek in an AAC file one frame early, on any deck), wf the one it draws."""
    d = deck(side)
    beat = 60.0 / d["bpm"] * d["sr"]
    d["grid"] = d["pos"] - (d["beat"] % 1.0) * beat
    d["len"] = beat
    return d


def ev(side: str, js: str) -> None:
    twin.ev(side, js, timeout=40)


def load_file(name: str) -> None:
    ev("A", f"root.rtTr('/Engine/Deck1/Play').state=false; root.rtTr('/Client/Librarian/AddToDatabaseAndLoadToDeck1').url='file:///data/music/{name}'; 'asked'")


def load_row(title: str) -> None:
    """As a DJ does: the row of the stick's track list."""
    rows = clo.select_source("A", VOLUME, min_rows=1, must_contain=title)
    hit = next(r for r in rows["rows"] if any(v.endswith(":" + title) or f":{title}." in v for v in r["vals"]))
    ev("A", f"root.rtTr('/Client/Librarian/{rows['who']}/CurrentIndex').unnormalized={hit['i']}; 'row'")
    time.sleep(0.3)
    ev("A", "root.rtPress('/Client/Librarian/LoadToDeck1'); 'load'")


def one(label: str, song: str, file: str, ask, seen: dict) -> list[str]:
    rate, bpm, first = SONGS[song][2:] if song in SONGS else (rb_stick.RATE, *STICK[song][1:])
    for side in "AB":  # the Source page comes up by itself when a drive appears; the shadow is loaded once the DJ is back from it
        ev(side, "if (PlanckGUI.views.sourceScreenView.visible) PlanckGUI.views.sourceScreenView.close(); 'shut'")
    t0 = time.monotonic()
    ask()
    a = wait(lambda: (d := deck("A")) and d["file"].endswith(file) and d["loaded"] and d["an"] and not d["loading"] and abs(d["bpm"] / bpm - 1) < 0.2 and d, 60, f"{label}: A analysed (now {deck('A')})")
    t_a = time.monotonic() - t0
    wait(lambda: (d := deck("B")) and d["ready"] and d["loaded"] and d["an"] and not d["loading"] and d["bpm"] and d, 60, f"{label}: B shows it")
    t_b = time.monotonic() - t0
    bad, rows = [], []
    for w in PLACES:
        ev("A", f"root.rtTr('/Engine/Deck1/Track/SetSongPosition').value={w}; 'sought'")
        time.sleep(0.6)
        a = grid_at("A")
        wait(lambda: (d := grid_at("B")) and abs(d["wf"] - a["wf"]) < 4 and abs(d["pos"] - a["pos"]) < 0.03 * a["sr"] and d, 8, f"{label}: B stands where A stands ({w}: A {a['wf']:.0f}, B {deck('B')['wf']:.0f})")
        time.sleep(0.4)
        rows.append((a, grid_at("B")))
    new = {}
    for s in "AB":
        got = [x for x in waves(s) if x["n"] not in seen[s]]
        mine = [x for x in got if x["name"].lower().endswith(file.lower()) or s == "B"]
        assert mine, f"{label}: no large waveform of {file} on {s}: {[x['name'] for x in got]}"
        new[s] = mine[-1]
        seen[s].update(x["n"] for x in got)
    wa, wb = new["A"]["w"], new["B"]["w"]
    differ = int((np.abs(wa.astype(int) - wb.astype(int)).max(axis=1) > 655).sum()) if wa.shape == wb.shape else -1
    k, spread, n = kicks(new["A"], rate, bpm)
    drawn = off_ms(first * rate, k, 60.0 / bpm * rate, rate)
    k -= PLAYER.get(song, 0)
    ea = [off_ms(r[0]["grid"], k, r[0]["len"], rate) for r in rows]
    eb = [off_ms(r[1]["grid"], k, r[1]["len"], rate) for r in rows]
    pair = [off_ms(r[1]["grid"], r[0]["grid"], r[0]["len"], rate) for r in rows]
    print(json.dumps({"load": label, "bpm": [round(rows[0][0]["bpm"], 3), round(rows[0][1]["bpm"], 3)], "true": bpm, "A_ms": [round(x, 2) for x in ea], "B_ms": [round(x, 2) for x in eb],
                      "B-A_ms": [round(x, 3) for x in pair], "music against its picture_ms": round(-drawn, 2), "kicks": n, "spread_ms": round(spread, 2),
                      "blocks": len(wa), "differ": differ, "A_s": round(t_a, 1), "B_s": round(t_b, 1)}), flush=True)
    if differ:
        bad.append(f"{label}: {'the pictures have other lengths' if differ < 0 else str(differ) + ' of ' + str(len(wa)) + ' blocks differ'}")
    if max(map(abs, pair)) > PAIR_MS or abs(rows[0][0]["bpm"] - rows[0][1]["bpm"]) > 0.005:
        bad.append(f"{label}: the shadow's grid is not the source's: {pair} ms, {rows[0][0]['bpm']} and {rows[0][1]['bpm']} BPM")
    if max(map(abs, ea + eb)) > (RB_LIMIT_MS if song in STICK else LIMIT_MS):
        bad.append(f"{label}: the grid stands beside the kicks: A {[round(x, 1) for x in ea]} ms, B {[round(x, 1) for x in eb]} ms")
    return bad


def plug_stick(names: list[str]) -> dict[str, str]:
    """A rekordbox stick in A, taken over by rb-bridge as the mount hook does it, and A's Engine started with it."""
    stop("A")
    root = twin.WORK / "A/tmp/vols" / VOLUME
    shutil.rmtree(root, ignore_errors=True)
    specs = [rb_stick.Spec(n, STICK[n][0], STICK[n][1], float(SECONDS), STICK[n][2] * 1000, title=n) for n in names]
    rb_stick.write_stick(root, specs)
    shutil.copy2(twin.WORK / "bin/enginex-suite", twin.WORK / "A/tmp/rb-bridge-bin")
    subprocess.run(twin.ns_chroot_cmd("A", f"mkdir -p /media/{VOLUME} && mount --bind /tmp/vols/{VOLUME} /media/{VOLUME} && ln -sf rb-bridge-bin /tmp/rb-bridge && "
                                           f"ENGINEX_RB_ONDEMAND=1 /tmp/rb-bridge --mount-path /media/{VOLUME} > /tmp/rb-mount.log 2>&1"), check=True)
    clo.start_side_custom("A", twin.REPO, extra_args=f"-extraDriveDir=/media/{VOLUME}")
    clo.wait_ui_pack_ready("A")
    time.sleep(3)
    return {s.name: Path(s.rel).name for s in specs}


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--only", default="", help="comma list of songs")
    ap.add_argument("--stick", action="store_true", help="the rekordbox stick's songs in place of A's own files")
    ap.add_argument("--keep", action="store_true", help="leave both units running")
    a = ap.parse_args()
    names = [s for s in (STICK if a.stick else SONGS) if not a.only or s in a.only.split(",")]
    for s in "AB":
        shutil.rmtree(twin.WORK / s / "tmp/waves", ignore_errors=True)  # an earlier run's: the hook counts from 0 again
    twin.cmd_up(argparse.Namespace(ref=None, fetch=False, local=True, mode="engine", delay_ms=2.0, jitter_ms=1.1, build_hook=False, minimal=False, prebuilt=True))
    bad: list[str] = []
    try:
        folder = twin.WORK / "A/data/music"
        folder.mkdir(parents=True, exist_ok=True)
        files = plug_stick(names) if a.stick else {s: make(s, folder) for s in names}
        seen = {s: {x["n"] for x in waves(s)} for s in "AB"}
        for s in names:
            for label in ("new", "again"):
                try:
                    bad += one(f"{s}, {label}", s, files[s], (lambda s=s: load_row(s)) if a.stick else (lambda s=s: load_file(files[s])), seen)
                except AssertionError as e:
                    bad.append(str(e))
                    print("FAIL", e, flush=True)
                    for q in "AB":
                        seen[q].update(x["n"] for x in waves(q))
                if label == "new":
                    ev("A", "root.rtTr('/Engine/Deck1/Unload').state=true; root.rtTr('/Engine/Deck1/Track/Unload').state=true; 'out'")
                    time.sleep(1.5)
    finally:
        if not a.keep:
            twin.cmd_down(argparse.Namespace(clean=False))
    for b in bad:
        print("FAIL", b)
    print(f"{len(bad)} failure(s), {2 * len(names)} loads")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
