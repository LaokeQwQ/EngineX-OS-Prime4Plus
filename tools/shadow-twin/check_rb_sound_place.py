#!/usr/bin/env python3
"""Do the beats of a rekordbox stick's songs lie on the music, by the sound? The same music lies on the stick as WAV, AIFF, FLAC, MP3 and M4A, each with
rekordbox's analysis. The WAV plays on Layer A of a player, another one on Layer B in SYNC with it, and what each layer gives to its outputs is recorded.
A short chirp stands on every beat: a song whose beat grid stands beside its music (an encoder's lead-in that is counted wrongly) is heard too early or
too late by just that much. Every song is loaded twice: at the second load Engine has written its own count of samples into the library.

    SHADOW_TWIN_WORK=<built> enginex-run sandbox -- python3 tools/shadow-twin/check_rb_sound_place.py [--only mp3,m4a] [--apple FILE]

--apple: the same music as an M4A of Apple's encoder (90 s, 125 BPM, the first beat at 400 ms, the chirp of check_link_phase.py on every beat); its lead-in
is 2112 samples. "late" is a WAV whose grid was written 5 ms behind its music: the check has to find these 5 ms, or it proves nothing."""

from __future__ import annotations

import argparse
import json
import os
import shutil
import sys
import time
from pathlib import Path

import numpy as np

sys.path.insert(0, str(Path(__file__).resolve().parent))
os.environ["SHADOW_TWIN_ENV"] = os.environ.get("SHADOW_TWIN_ENV", "") + " SBX_PCM=/tmp/pcm.raw"
os.environ.setdefault("SHADOW_TWIN_SETTINGS", "four_deck_waveform=0")  # a player with its own two layers, decks 1 and 2
import check_shadow_waves as csw  # noqa: E402
import rb_stick  # noqa: E402
import twin  # noqa: E402
from check_link_phase import RATE, chirp, marks  # noqa: E402

BPM, FIRST_MS, SECONDS = 125.0, 400.0, 90
LIMIT_MS = 1.5  # rekordbox writes a beat's place in whole milliseconds
SONGS = {  # name: codec of rb_stick, ms by which the grid is written behind the music
    "wav": ("wav", 0.0), "wav2": ("wav", 0.0), "late": ("wav", 5.0), "aiff": ("aiff", 0.0), "flac": ("flac", 0.0),
    "mp3": ("mp3", 0.0), "mp3noinfo": ("mp3-noinfo", 0.0), "m4a": ("m4a", 0.0), "apple": ("m4a-apple", 0.0),
}


def song(seconds: float, bpm: float, first_ms: float, seed: int = 1) -> np.ndarray:
    """The same for every file, wherever its grid is written: a kick and the chirp on every beat."""
    sr, n = rb_stick.RATE, int(seconds * rb_stick.RATE)
    x = 0.01 * np.random.default_rng(4).standard_normal(n)
    t, mark = np.arange(int(0.25 * sr)) / sr, 0.4 * chirp(sr)
    kick = 0.4 * np.sin(2 * np.pi * (52 * t + 60 / 28 * (1 - np.exp(-28 * t)))) * np.exp(-12 * t)
    for at in np.arange(FIRST_MS / 1000 * sr, n - len(kick), 60 / BPM * sr).round().astype(int):
        x[at:at + len(kick)] += kick
        x[at:at + len(mark)] += mark
    return np.clip(x, -0.98, 0.98).astype(np.float32)


def put(n: int, path: str, value, field: str = "state") -> None:
    csw.ev("A", f"(function(){{const t=root.rtTr('/Engine/Deck{n}/{path}'); if (t) t.{field}={json.dumps(value)}; return t ? 'set' : 'none'}})()")


def press(n: int, path: str) -> None:
    put(n, path, True)
    time.sleep(0.08)
    put(n, path, False)


def state(n: int) -> dict:
    return twin.evj("A", "JSON.stringify((function(){const g=p=>root.rtTr('/Engine/Deck%d'+p)||{}; return {file:g('/Track/FileName').string||'',"
                         "loaded:!!g('/Track/SongLoaded').state,an:!!g('/Track/SongAnalyzed').state,plays:!!g('/PlayState').state,"
                         "bpm:g('/CurrentBPM').unnormalized||0,sync:g('/SyncMode').string||'',master:!!g('/DeckIsMaster').state}})())" % n, timeout=40)


def load(name: str, n: int) -> None:
    put(n, "Play", False)
    csw.unload("A", n)
    time.sleep(1.0)
    csw.load_row(f"place-{name}", "A", n)
    csw.wait(lambda: (s := state(n)) and s["file"].startswith(f"place-{name}.") and s["loaded"] and s["an"] and abs(s["bpm"] - BPM) < 0.3, 60, f"{name} on deck {n}")
    time.sleep(1.0)


def apart(times: int) -> list[tuple[float, float, int]]:
    """How much later the beats of Layer B are heard than those of Layer A, ms: SYNC pressed anew each time."""
    for n in (1, 2):
        put(n, "Play", False)
        press(n, "UnSync")
        put(n, "Track/KeyLock", False)
        put(n, "Speed", 0.5, "value")
        put(n, "Track/SetSongPosition", 0.1, "value")
    time.sleep(0.8)
    put(1, "Play", True)
    press(1, "RequestMaster")
    put(2, "Play", True)
    time.sleep(0.8)
    out = []
    pcm = twin.WORK / "A/tmp/pcm.raw"
    for i in range(times):
        press(2, "UnSync")
        time.sleep(0.31 + 0.17 * i)
        press(2, "Sync")
        time.sleep(4.5)
        a, b = state(1), state(2)
        assert a["plays"] and b["plays"] and b["sync"] not in ("", "Off"), f"not in SYNC: {a} {b}"
        width, count = 4 * twin.SBX_OUT, 3 * RATE
        with open(pcm, "rb") as f:
            f.seek((pcm.stat().st_size // width - count) * width)
            x = np.frombuffer(f.read(count * width), "<i4").reshape(-1, twin.SBX_OUT) / 2147483648.0
        one, two = marks(x[:, 0]), marks(x[:, 2])
        assert len(one) > 4 and len(two) > 4, f"beats heard: {len(one)} on Layer A, {len(two)} on Layer B"
        d = np.array([two[np.argmin(np.abs(two - t))] - t for t in one[1:-1]])
        out.append((round(float(np.median(d)), 2), round(float(np.abs(d - np.median(d)).max()), 2), len(d)))
    return out


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--only", default="", help="comma list of songs for Layer B")
    ap.add_argument("--apple", default="", help="the music as an M4A of Apple's encoder")
    ap.add_argument("--times", type=int, default=3, help="SYNC is pressed so often for each load")
    a = ap.parse_args()
    names = [s for s in SONGS if s != "wav" and (not a.only or s in a.only.split(",")) and (s != "apple" or a.apple)]
    rb_stick.synth = song
    rb_stick.CODECS["m4a-apple"], rb_stick.DELAY["m4a-apple"] = ("m4a", []), 2112
    encode = rb_stick.encode
    rb_stick.encode = lambda pcm, path, codec: encode(pcm, path, codec) if codec != "m4a-apple" else (
        path.parent.mkdir(parents=True, exist_ok=True), shutil.copy(a.apple, path), path.stat().st_size)[2]
    twin.BOOTSTRAP_JS = twin.BOOTSTRAP_JS.replace("role: root.scFourDeckRole", "role: root.scFourDeckRole || 'none'")  # the bench waits for a Deck Role; without the linked view there is none
    twin.cmd_up(argparse.Namespace(ref=None, fetch=False, local=True, mode="engine", delay_ms=2.0, jitter_ms=1.1, build_hook=False, minimal=False, prebuilt=True))
    failed = 0
    try:
        csw.stop("B")
        csw.plug_specs([rb_stick.Spec(f"place-{s}", SONGS[s][0], BPM, float(SECONDS), FIRST_MS + SONGS[s][1], title=f"place-{s}") for s in ("wav", *names)])
        csw.ev("A", "(function(){const p=root.rtTr('/Client/Preferences/Profile/Application/SyncMode'), e=Array.from(p.entries||[]).map(String), b=e.find(x=>/beat/i.test(x)); if (b) p.string=b; return p.string})()")
        load("wav", 1)
        for name in names:
            for which in ("first load", "again"):
                try:
                    load(name, 2)
                    got = apart(a.times)
                    late = float(np.median([g[0] for g in got]))
                    want = -SONGS[name][1]  # a grid behind its music: SYNC brings the song forward by that
                    good = abs(late - want) <= LIMIT_MS
                    print(f"{'PASS' if good else 'FAIL'} {name}, {which}: its beats are heard {late:+.2f} ms after the WAV's, wanted {want:+.1f} | each time {got}", flush=True)
                except AssertionError as e:
                    good = False
                    print(f"FAIL {name}, {which}: {e}", flush=True)
                failed += not good
    finally:
        twin.cmd_down(argparse.Namespace(clean=False))
        (twin.WORK / "A/tmp/pcm.raw").unlink(missing_ok=True)
    print(f"{failed} failure(s), {2 * len(names)} loads")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
