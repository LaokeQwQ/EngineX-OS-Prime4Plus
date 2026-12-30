#!/usr/bin/env python3
"""Is the shadow the source's picture? For every kind of file: both units' large waveforms block by block, and both units' beat grids
against the kicks as they are drawn.

The songs are made here: a kick on every beat of a known tempo, at a known place. Unit A loads each one (never analysed, then once
more; with --stick also from a rekordbox stick), unit B shows it as its shadow. The hook of this check's build writes every finished large waveform to /tmp/waves (wave_record.h):
the kicks of the picture come from there, whatever a codec puts before the music. The grid is what the stopped deck answers: the
position and BeatNumber, at four places of the song. A grid that stands beside the kicks on either unit, or a block that differs, fails.

--rows: A's library rows of those songs have no waveform peaks (all zero, 5.0.4's 44 bytes, or no track data at all), and A's Engine takes
a real SC5000's time for its waveform (--slow ms for 1,000 blocks): A learns the peaks from the audio it draws, and B has to show the
same blocks and heights. --style rgb, --volume, --pair draw the same with other styles; the pictures of both lanes go to out/rows-*/.

    ENGINEX_WAVE_RECORD=1 SHADOW_TWIN_WORK=<fresh> python3 tools/shadow-twin/twin.py build --local
    SHADOW_TWIN_WORK=<same> enginex-run exclusive -- python3 tools/shadow-twin/check_shadow_waves.py [--only wav,mp3] [--stick | --rows]
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import sqlite3
import struct
import subprocess
import sys
import time
import zlib
from contextlib import closing
from pathlib import Path

import numpy as np
from PIL import Image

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
# Engine counts the places of an AAC file from one frame before the music, and draws picture, grid and playhead there alike. Not so for a song of a
# rekordbox stick: its picture is rekordbox's, which our hook puts where the sound is (heard: check_rb_sound_place.py, 0.22 ms beside a WAV in SYNC).
PLAYER = {"m4a": 1024}
SECONDS = 64
PLACES = (0.11, 0.37, 0.62, 0.93)
LIMIT_MS = float(os.environ.get("CSW_LIMIT_MS", "3"))  # the grid against the drawn kicks
RB_LIMIT_MS = LIMIT_MS + 3  # rekordbox's picture has a step of 6.7 ms and rises a little earlier
EARLY = 0.62  # of a block of 9.5 ms: how far before the kick the picture's low band has come half way up (measured on the lossless songs)
PAIR_MS = 0.1  # the shadow's grid against the source's


# --rows: the forms of a library row without peaks, and "stick": a song of a rekordbox stick, whose row our import gave guessed peaks
ROWS = ("zero", "short", "none", "stick")
ROW_SONG = ("wav", ["-c:a", "pcm_s16le"], 44100, 110.0, 0.5)


def pop(rate: int, bpm: float, first: float, seconds: int, seed: int) -> np.ndarray:
    """A song as they are sung: a held bass, and loud short hits in the mids and far up, so that its peaks are far from what an overview's
    maxima would guess for them."""
    n = rate * seconds
    t = np.arange(n) / rate
    beat = 60.0 / bpm
    since = np.where(t >= first, np.mod(t - first, beat), 9.0)
    bar = np.floor(np.maximum(0, t - first) / beat).astype(int) % 4
    rng = np.random.default_rng(seed)
    bass = np.sin(2 * np.pi * 55.0 * t) * (0.75 + 0.25 * np.exp(-since * 6.0))
    voice = sum(np.sin(2 * np.pi * f * t + p) for f, p in ((620.0, 0.2), (930.0, 1.1), (1420.0, 2.4))) / 3
    snare = np.where((since < 9) & (bar % 2 == 1), np.exp(-since * 55.0), 0.0) * (voice + 0.6 * np.sin(2 * np.pi * 1180.0 * since))
    half = np.mod(since + beat / 2, beat)
    noise = rng.standard_normal(n)
    hiss = np.diff(noise, prepend=0.0) / 1.4  # most of it far up
    hats = np.where(since < 9, np.exp(-half * 150.0), 0.0) * hiss
    return np.clip(0.30 * bass + 0.07 * voice + 0.75 * snare + 0.45 * hats, -0.98, 0.98).astype("<f4")


def make_pop(name: str, folder: Path, seconds: int, kind: str = "wav") -> str:
    _, _, rate, bpm, first = ROW_SONG
    ext, args = rb_stick.CODECS[kind]
    f = folder / f"rows-{name}.{ext}"
    pcm = pop(rate, bpm, first, seconds, len(name))
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "f32le", "-ar", str(rate), "-ac", "1", "-i", "-", "-ac", "2", *args, "-metadata", f"title=Pop {name}", str(f)],
                   input=pcm.tobytes(), check=True)
    return f.name


def stick_row(file: str, side: str = "A") -> list:
    """What the row of the stick's own library says about its peaks."""
    db_file = twin.WORK / side / "tmp/vols" / VOLUME / "Engine Library/Database2/m.db"
    with closing(sqlite3.connect(db_file, timeout=20)) as db:
        hit = db.execute("SELECT p.trackData FROM Track t JOIN PerformanceData p ON p.trackId = t.id WHERE t.filename = ?", (file,)).fetchone()
    return list(peaks_of(hit[0] if hit else None))


def library(side: str) -> Path:
    return twin.WORK / side / "data/AppDataUser/AIR Music Technology/Engine/Engine Library/Database2/m.db"


def row_of(side: str, file: str) -> tuple[int, bytes | None]:
    with closing(sqlite3.connect(library(side), timeout=20)) as db:
        hit = db.execute("SELECT id FROM Track WHERE filename = ?", (file,)).fetchone()
        assert hit, f"no row of {file} in {side}'s library"
        raw = db.execute("SELECT trackData FROM PerformanceData WHERE trackId = ?", (hit[0],)).fetchone()
        return hit[0], raw[0] if raw else None


def peaks_of(raw: bytes | None) -> tuple[int, list[float]]:
    """The length of the row's track data and the three peaks in it."""
    if not raw or len(raw) < 5:
        return 0, []
    data = zlib.decompress(raw[4:])
    return len(data), [round(x, 3) for x in struct.unpack(">3d", data[20:44])] if len(data) >= 44 else []


def strip_peaks(side: str, file: str, form: str) -> None:
    """As another program, or 5.0.4, or a row Engine never finished leaves it. The unit's Engine must not be running."""
    tid, raw = row_of(side, file)
    data = zlib.decompress(raw[4:]) if raw and len(raw) > 4 else b""
    assert len(data) >= 20 and peaks_of(raw)[1] != [0, 0, 0], f"{file}: nothing to take away: {peaks_of(raw)}"
    new = {"zero": data[:20] + bytes(len(data) - 20), "short": data[:20] + bytes(24), "none": b""}[form]
    blob = struct.pack(">I", len(new)) + zlib.compress(new) if new else None
    with closing(sqlite3.connect(library(side), timeout=20)) as db, db:
        db.execute("UPDATE PerformanceData SET trackData = ? WHERE trackId = ?", (blob, tid))


def unload(side: str, n: int) -> None:
    ev(side, f"root.rtTr('/Engine/Deck{n}/Unload').state=true; root.rtTr('/Engine/Deck{n}/Track/Unload').state=true; 'out'")


def lane_box(n: int) -> tuple[int, int, int, int]:
    """The lane of deck n (1 or 2) of the four."""
    return (40, 492 + 98 * (n - 1), 1268, 588 + 98 * (n - 1))


def shot(side: str, out: Path) -> None:
    """The lane of Deck 1 as the screen has it."""
    f = twin.WORK / side / "tmp/rows.png"
    f.unlink(missing_ok=True)
    ev(side, "(root.parent||root).grabToImage(function(r){r.saveToFile('/tmp/rows.png')});'grab'")
    end = time.monotonic() + 20
    while time.monotonic() < end:
        if f.is_file() and f.stat().st_size > 1024 and f.read_bytes().endswith(b"IEND\xaeB`\x82"):
            Image.open(f).convert("RGB").save(out)
            return
        time.sleep(0.05)


def lane_drawn(side: str, out: Path, n: int) -> bool:
    """A waveform is on the lane: something in the middle of most of its columns (beat lines and a line of text are not that)."""
    out.unlink(missing_ok=True)
    shot(side, out)
    return out.is_file() and float((np.asarray(Image.open(out).crop(lane_box(n)))[36:60].max(axis=(0, 2)) > 60).mean()) > 0.4


def lane_difference(label: str, keep: Path, n: int = 1) -> float:
    """How far the two screens' lanes of Deck 1 are apart, mean of 255 (check_shadow_cover.py: an empty lane beside a drawn one has 20 to 50)."""
    x, y = (np.asarray(Image.open(keep / f"{label}-{s}.png").crop(lane_box(n))).astype(int) for s in "AB")
    return round(float(np.abs(x - y).mean()), 2)


def both_lanes(label: str, keep: Path, n: int = 1) -> None:
    for s in "AB":
        shot(s, keep / f"{label}-{s}.png")
    top = lane_box(n)[1] - 52
    lanes = [Image.open(keep / f"{label}-{s}.png").crop((0, top, 1280, top + 200)) for s in "AB" if (keep / f"{label}-{s}.png").is_file()]
    if len(lanes) == 2:
        both = Image.new("RGB", (1280, 404), (255, 255, 255))
        for i, im in enumerate(lanes):
            both.paste(im, (0, i * 204))
        both.save(keep / f"{label}-A-over-B.png")


def guessed(peaks: list[float]) -> bool:
    """Peaks nobody measured (enginedb.GuessedPeaks): each its band's default or a whole number of steps of a waveform's byte."""
    return all(abs(v - d) < 0.0005 or abs(v - round(v / step) * step) < 0.0005 for v, d, step in zip(peaks, (0.68, 0.40, 0.18), (0.0066, 0.0035, 0.0016)))


def compare(a: dict, b: dict) -> dict:
    """Both pictures block by block: how many differ, and how high B's bands are beside A's."""
    wa, wb = a["w"], b["w"]
    if wa.shape != wb.shape:
        return {"blocks": [len(wa), len(wb)], "differ": -1}
    silent = (wa == 0xFFFF).all(axis=1) | (wb == 0xFFFF).all(axis=1)
    x, y = wa[~silent, :3].astype(float), wb[~silent, :3].astype(float)
    return {"blocks": len(wa), "differ": int((np.abs(wa.astype(int) - wb.astype(int)).max(axis=1) > 655).sum()),
            "B/A low mid high": [round(float(y[:, c].mean() / max(1.0, x[:, c].mean())), 2) for c in range(3)]}


def set_style(style: str) -> None:
    """One Waveform Style for both units, or "A,B": each its index in Engine's list."""
    each = style.split(",") * 2
    for side, one_style in zip("AB", each[:2] if "," in style else [each[0]] * 2):
        index = {"bands": 0, "rgb": 1}.get(one_style, one_style)
        ev(side, f"root.rtTr('/Client/Preferences/Profile/Application/WaveformStyle').index={int(index)}; 'style'")


def start_side(side: str, args, extra: str) -> None:
    """The unit's Engine and service: this tree's, or for a side of --old those of an earlier release."""
    if side not in args.old:
        clo.start_side_custom(side, twin.REPO, extra_args=extra)
        return
    suite, kept = twin.WORK / "bin/enginex-suite", twin.WORK / "bin/enginex-suite.new"
    shutil.copy2(suite, kept)
    try:
        shutil.copy2(args.old_suite, suite)
        clo.start_side_custom(side, Path(args.old_tree), extra_args=extra)
    finally:
        os.replace(kept, suite)


def b_drew(log: Path, seen: int) -> tuple[str, int]:
    """Whose picture the receiving Engine's job drew, from the hook's lines after the first `seen`."""
    lines = [x for x in log.read_text(errors="replace").splitlines() if "waveform of a shadow copy" in x]
    if len(lines) <= seen:
        return "no line", len(lines)
    last = lines[-1]
    if ": 0 of " in last:
        return "its own calculation", len(lines)
    return ("the source's blocks" if "the source's waveform" in last else "rekordbox's"), len(lines)


def rows_case(names: list[str], args, keep: Path) -> list[str]:
    """names: form[:ext[:seconds]]. A song of each on the source unit, whose row loses its peaks as the form says ("kept": not at all;
    "stick": from a rekordbox stick; "nodetail": from a stick without the detail waveform, so that the source calculates with the row's
    guessed peaks), then loaded there once more, as after a restart, with the other unit showing it."""
    src, dst, n = ("B", "A", 2) if args.reverse else ("A", "B", 1)
    folder = twin.WORK / src / "data/music"
    folder.mkdir(parents=True, exist_ok=True)
    songs = {}
    for name in names:
        form, ext, secs = (name.split(":") + ["", ""])[:3]
        songs[name] = (form, ext or ("mp3" if form in ("stick", "nodetail") else "wav"), int(secs or args.seconds))
    stick = [name for name, (form, _, _) in songs.items() if form in ("stick", "nodetail")]
    files = {name: make_pop(f"{form}{i}", folder, secs, ext) for i, (name, (form, ext, secs)) in enumerate(songs.items()) if name not in stick}
    stop(dst)  # it never sees the songs while their rows are as the source's first load made them
    for f in files.values():
        load_file(f, src, n)
        wait(lambda: (d := deck(src, n)) and d["file"].endswith(f) and d["loaded"] and d["an"] and not d["loading"] and d["bpm"], 240, f"{f}: analysed on {src}")
        time.sleep(2)
        unload(src, n)
        time.sleep(1.5)
    time.sleep(2)
    stop(src)
    for name, f in files.items():
        form = songs[name][0]
        print(json.dumps({"row": name, "before": peaks_of(row_of(src, f)[1])}), flush=True)
        if form != "kept":
            strip_peaks(src, f, form)
    for side in "AB":  # a unit's time for the job: the source's, and with --slow-both the receiver's own calculation
        (twin.WORK / side / "tmp/wave-slow").write_text(f"{args.slow if side == src or args.slow_both else 0}\n")
    asks = {name: (lambda f=f: load_file(f, src, n)) for name, f in files.items()}
    if stick:
        rb_stick.synth = lambda secs, bpm, first_ms, seed=1: pop(rb_stick.RATE, bpm, first_ms / 1000, int(secs), seed)
        # Our import guesses Engine's band peaks from these maxima. With these the guess is far off in the direction of the report:
        # calculated with it, the bass comes out lower than in rekordbox's picture and the mids and highs several times as tall.
        rb_stick.PWV7_SCALE = (138, 32, 18)
        anlz = ("DAT",) if songs[stick[0]][0] == "nodetail" else ("DAT", "EXT", "2EX")
        plug_specs([rb_stick.Spec("rows-stick", songs[stick[0]][1], ROW_SONG[3], float(songs[stick[0]][2]), ROW_SONG[4] * 1000, title="rows-stick", anlz=anlz)], src)
        files[stick[0]], asks[stick[0]] = f"rows-stick.{songs[stick[0]][1]}", lambda: load_row("rows-stick", src, n)
        stop(src)
    for side in "AB":
        shutil.rmtree(twin.WORK / side / "tmp/waves", ignore_errors=True)
        # as after the units were switched off: what the source's Engine drew a moment ago is gone, a real first load has nothing there
        for f in (twin.WORK / side / "run/enginex/waves").glob("*.wave"):
            f.unlink()
        start_side(side, args, f"-extraDriveDir=/media/{VOLUME}" if stick and side == src else "")
    for side in "AB":
        clo.wait_ui_pack_ready(side)
    if stick:
        # On real units a drive's name on the network ends in its socket ("NAME (USB 2)") and releases up to 5.4.0.5-r10 answer every question
        # for a file by that name with 404: rekordbox's waveform does not come over Engine Link. The twin's names have no socket: the source refuses.
        subprocess.run(["ip", "netns", "exec", twin.SIDE_CFG[src]["netns"], "iptables", "-I", "INPUT", "-p", "tcp", "-m", "string",
                        "--string", "peer/rekordbox", "--algo", "bm", "-j", "REJECT", "--reject-with", "tcp-reset"], check=True)
    if args.style:  # Engine keeps a setting over a Turn Off only, not over being stopped here
        set_style(args.style)
    time.sleep(3)
    bad: list[str] = []
    seen = {side: {x["n"] for x in waves(side)} for side in "AB"}
    lines = 0
    for i, (name, f) in enumerate(list(files.items()) * (2 if args.twice else 1)):
        label = f"row {name}" + (", again" if i >= len(files) else "")
        try:
            for side in "AB":
                ev(side, "if (PlanckGUI.views.sourceScreenView.visible) PlanckGUI.views.sourceScreenView.close(); 'shut'")
            t0, wall = time.monotonic(), int(time.time() * 1000)
            asks[name]()
            # the receiver's copy has the song's name, not the file's
            new = lambda side: [x for x in waves(side) if x["n"] not in seen[side] and (side == dst or x["name"].lower().endswith(f.lower()))]
            first = None
            if args.first:  # when the other unit's lane first shows a waveform, whoever drew it
                wait(lambda: lane_drawn(dst, keep / f"{i}-{dst}-first.png", n), 90, f"{label}: anything on {dst}'s lane")
                first = int(time.time() * 1000) - wall
            else:
                wait(lambda: (d := deck(src, n)) and d["file"].endswith(f) and d["loaded"], 60, f"{label}: {src} has it")
                time.sleep(1.2)  # the source is still calculating: what the other unit's lane shows meanwhile
                if not new(dst):
                    shot(dst, keep / f"{i}-{dst}-waiting.png")
            wait(lambda: new(src), 120, f"{label}: {src}'s waveform")
            t_a = time.monotonic() - t0
            wait(lambda: (d := deck(dst, n)) and d["ready"] and d["loaded"] and d["an"] and not d["loading"] and d["bpm"] and d, 120, f"{label}: {dst} shows it")
            wait(lambda: new(dst), 120, f"{label}: {dst}'s waveform")
            t_b = time.monotonic() - t0
            time.sleep(1.5)
            ev(src, f"root.rtTr('/Engine/Deck{n}/Track/SetSongPosition').value=0.37; 'sought'")
            time.sleep(2.5)
            both_lanes(str(i), keep, n)
            a, b = new(src)[-1], new(dst)[-1]
            r = compare(a, b)
            r["lanes apart"] = lane_difference(str(i), keep, n)
            who, lines = b_drew(twin.WORK / dst / "logs/engine.log", lines)
            print(json.dumps({"load": label, "from": src, "A_s": round(t_a, 1), "B_s": round(t_b, 1), "A's job ms": a["ended"] - a["began"],
                              "after the load, ms: A's picture": a["ended"] - wall, "B's job begins": b["began"] - wall, "B's picture": b["ended"] - wall,
                              "B's lane first drawn": first, "B drew": who, "A knew the peaks": a["known"], "A's peaks": a["peaks"], "B knew": b["known"], "B's peaks": b["peaks"],
                              "row afterwards": stick_row(f, src) if name in stick else peaks_of(row_of(src, f)[1]), **r}), flush=True)
            # Two styles have other blocks, and other numbers for their band peaks: then the receiver must only not have calculated with a guess.
            if (b["known"] and guessed(b["peaks"])) if "," in args.style else (r["differ"] or r["lanes apart"] > 8):
                bad.append(f"{label}: {r['differ']} blocks differ, the lanes {r['lanes apart']} of 255 apart, B's heights beside A's {r.get('B/A low mid high')}")
        except AssertionError as e:
            bad.append(str(e))
            print("FAIL", e, flush=True)
        for side in "AB":
            seen[side].update(x["n"] for x in waves(side))
        unload(src, n)
        time.sleep(3)
    return bad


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


def deck(side: str, n: int = 1) -> dict:
    return twin.evj(side, DECK.replace("Deck1", f"Deck{n}").replace("[1]", f"[{n}]").replace("Item(1)", f"Item({n})"), timeout=40)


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
        began, ended = struct.unpack("<2q", b[29:45])
        out.append(dict(n=int(p.stem), known=known, frames=frames, name=b[57 : 57 + n].decode().split("/")[-1], began=began, ended=ended,
                        peaks=[round(x, 3) for x in struct.unpack("<3f", b[45:57])],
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


def load_file(name: str, side: str = "A", n: int = 1) -> None:
    ev(side, f"root.rtTr('/Engine/Deck{n}/Play').state=false; root.rtTr('/Client/Librarian/AddToDatabaseAndLoadToDeck{n}').url='file:///data/music/{name}'; 'asked'")


def load_row(title: str, side: str = "A", n: int = 1) -> None:
    """As a DJ does: the row of the stick's track list."""
    rows = clo.select_source(side, VOLUME, min_rows=1, must_contain=title)
    hit = next(r for r in rows["rows"] if any(v.endswith(":" + title) or f":{title}." in v for v in r["vals"]))
    ev(side, f"root.rtTr('/Client/Librarian/{rows['who']}/CurrentIndex').unnormalized={hit['i']}; 'row'")
    time.sleep(0.3)
    ev(side, f"root.rtPress('/Client/Librarian/LoadToDeck{n}'); 'load'")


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
    return plug_specs([rb_stick.Spec(n, STICK[n][0], STICK[n][1], float(SECONDS), STICK[n][2] * 1000, title=n) for n in names])


def plug_specs(specs: list, side: str = "A") -> dict[str, str]:
    """A rekordbox stick in a unit, taken over by rb-bridge as the mount hook does it, and its Engine started with it."""
    stop(side)
    root = twin.WORK / side / "tmp/vols" / VOLUME
    shutil.rmtree(root, ignore_errors=True)
    rb_stick.write_stick(root, specs)
    shutil.copy2(twin.WORK / "bin/enginex-suite", twin.WORK / side / "tmp/rb-bridge-bin")
    subprocess.run(twin.ns_chroot_cmd(side, f"mkdir -p /media/{VOLUME} && mount --bind /tmp/vols/{VOLUME} /media/{VOLUME} && ln -sf rb-bridge-bin /tmp/rb-bridge && "
                                           f"ENGINEX_RB_ONDEMAND=1 /tmp/rb-bridge --mount-path /media/{VOLUME} > /tmp/rb-mount.log 2>&1"), check=True)
    clo.start_side_custom(side, twin.REPO, extra_args=f"-extraDriveDir=/media/{VOLUME}")
    clo.wait_ui_pack_ready(side)
    time.sleep(3)
    return {s.name: Path(s.rel).name for s in specs}


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--only", default="", help="comma list of songs")
    ap.add_argument("--stick", action="store_true", help="the rekordbox stick's songs in place of A's own files")
    ap.add_argument("--rows", action="store_true", help="songs whose row in the source's library has no waveform peaks (--only form[:ext[:seconds]])")
    ap.add_argument("--reverse", action="store_true", help="--rows: the right unit plays (deck 2), the left one shows it")
    ap.add_argument("--old", default="", help="--rows: A, B or AB run an earlier release's hook and service")
    ap.add_argument("--old-tree", default="", help="that release's tree with its hook built (with the recorder)")
    ap.add_argument("--old-suite", default="", help="that release's enginex-suite")
    ap.add_argument("--slow-both", action="store_true", help="--rows: the receiving unit's own calculation takes a unit's time too")
    ap.add_argument("--first", action="store_true", help="--rows: also measure when the receiving unit's lane first shows a waveform")
    ap.add_argument("--twice", action="store_true", help="--rows: load every song a second time: Engine has written its own count of samples into the row by then")
    ap.add_argument("--seconds", type=int, default=240, help="--rows: how long the songs are")
    ap.add_argument("--slow", type=int, default=125, help="--rows: milliseconds A's Engine takes for 1,000 blocks of its waveform")
    ap.add_argument("--style", default="", help="Waveform Style of both units (bands, rgb or Engine's index), or A's and B's as 0,1")
    ap.add_argument("--keep", action="store_true", help="leave both units running")
    a = ap.parse_args()
    names = [s for s in (STICK if a.stick else SONGS) if not a.only or s in a.only.split(",")]
    if a.rows:
        names = a.only.split(",") if a.only else list(ROWS)
    for s in "AB":
        shutil.rmtree(twin.WORK / s / "tmp/waves", ignore_errors=True)  # an earlier run's: the hook counts from 0 again
    twin.cmd_up(argparse.Namespace(ref=None, fetch=False, local=True, mode="engine", delay_ms=2.0, jitter_ms=1.1, build_hook=False, minimal=False, prebuilt=True))
    bad: list[str] = []
    try:
        folder = twin.WORK / "A/data/music"
        folder.mkdir(parents=True, exist_ok=True)
        if a.style and not a.rows:
            set_style(a.style)
        if a.rows:
            keep = twin.WORK / "out" / f"rows-{a.style or 'bands'}-{a.seconds}{'-reverse' if a.reverse else ''}{'-old' + a.old if a.old else ''}"
            shutil.rmtree(keep, ignore_errors=True)
            keep.mkdir(parents=True)
            bad = rows_case(names, a, keep)
            for side in "AB":
                shutil.copy(twin.WORK / side / "logs/engine.log", keep / f"engine-{side}.log")
                for line in (keep / f"engine-{side}.log").read_text(errors="replace").splitlines():
                    if "waveform" in line and "engine-ui-hook" in line:
                        print(f"   {side}:", line)
            return report(bad, len(names))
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
    return report(bad, 2 * len(names))


def report(bad: list[str], loads: int) -> int:
    for b in bad:
        print("FAIL", b)
    print(f"{len(bad)} failure(s), {loads} loads")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
