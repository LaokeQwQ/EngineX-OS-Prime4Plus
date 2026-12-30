#!/usr/bin/env python3
"""Two linked players in SYNC: how far apart is what the room hears? (official fault #543, sync_phase.h)

Both players are the real Engine with this tree's hook, screens and stream-sync, in the 4-deck layout with their silent copies. What each gives to its sound
card is recorded together with the time at which every block has left it, on the clock both share (alsa_null_fixture.c, SBX_PCM). Every beat of the song
carries the same short chirp, by which it is found again in the sound to a few hundredths of a millisecond, at any place of the song and in a loop. A double
plays the same place as well: there the two recordings are laid on each other. Player B's sound card runs --ppm millionths faster than A's, as no two are equal.

    SHADOW_TWIN_WORK=/var/tmp/<fresh> enginex-run exclusive -- python3 tools/shadow-twin/check_link_phase.py [cases] [--times 5] [--ppm 40] [--minutes 5]
    --stock    the official software: every hook feature that changes it is off, two decks on each player, the first of them plays. It is late by one
               sound block (9.4 ms) after most jumps of the leader
    --up       only start the two;  --attach  use two that are up;  --js A:'<expression>' asks one of them

cases: sync    SYNC is pressed on B, again and again, at another moment of the beat each time
       jumps   the leader jumps by beats, to a hot cue, into a loop and out of it
       tempo   the leader's tempo is moved by hand, slowly, fast, and left somewhere else
       master  MASTER goes to B and back; whoever has it then jumps
       double  B doubles A's deck over the cable (LOAD pressed twice), SYNC on and off before
       cable   the network cable is pulled for ten seconds and put back, both play on
       long    nothing is touched for --minutes
A line for each look in <work>/out/phase.jsonl; PASS when no look is further apart than --limit ms (0.5). Without SYNC (a double with SYNC off) only the
start is judged. Exit code 1 when a case failed or could not be played: a deck that stands or a tempo that was not taken is no pass."""
import argparse
import json
import os
import random
import sys
import time
from pathlib import Path

import numpy as np

sys.path[:0] = [str(Path(__file__).resolve().parent)]
CASES = ("sync", "jumps", "tempo", "master", "double", "cable", "long")
RATE, SONG = 48000, "phase.wav"


def chirp(sr: int) -> np.ndarray:
    """The mark on every beat (sync-land-driver.py has the same)."""
    t = np.arange(int(0.006 * sr)) / sr
    return np.sin(2 * np.pi * (3000 * t + 500000 * t ** 2)) * np.hanning(len(t))


def marks(x: np.ndarray, sr: int = RATE) -> np.ndarray:
    """When the marked beats are heard, in ms from the first sample."""
    m = chirp(sr)
    size = 1 << int(np.ceil(np.log2(len(x) + len(m))))
    f = np.fft.fft(x, size) * np.conj(np.fft.fft(m, size))
    f[size // 2 + 1:] = 0
    f[1:size // 2] *= 2
    e, out, i = np.abs(np.fft.ifft(f))[:len(x) - len(m)], [], 0
    top = e.max()
    while top > 1e-3 and i < len(e):
        if e[i] > top / 2:
            k = i + int(np.argmax(e[i:i + int(0.02 * sr)]))
            if 0 < k < len(e) - 1:
                b, c, d = e[k - 1:k + 2]
                out.append((k + 0.5 * (b - d) / (b - 2 * c + d)) / sr * 1000)
            i = k + int(0.2 * sr)
        else:
            i += 1
    return np.array(out)


def make_song(path: Path, seconds: int = 420, bpm: float = 128.0) -> None:
    """Drums, hats, noise and chords on an exact beat; no two beats sound the same but for their mark, so two recordings are alike at one shift only."""
    import wave
    sr, rng = 44100, np.random.default_rng(3)
    n, step = seconds * sr, 60 / bpm / 4 * sr
    x, low = np.zeros(n + sr), np.arange(int(0.25 * sr)) / sr
    kick, mark = 0.45 * np.sin(2 * np.pi * (52 * low + 60 / 28 * (1 - np.exp(-28 * low)))) * np.exp(-12 * low), 0.4 * chirp(sr)
    for k in range(int(n / step)):
        i, noise = int(round(k * step)), rng.standard_normal(int(0.1 * sr))
        t = np.arange(len(noise)) / sr
        x[i:i + len(noise)] += (0.1 if k % 4 == 2 else 0.05) * np.diff(noise, prepend=0) * np.exp(-t * (30 if k % 4 == 2 else 80))
        if k % 4 == 0:
            x[i:i + len(kick)] += kick
            x[i:i + len(mark)] += mark
        if k % 8 == 4:
            x[i:i + len(noise)] += 0.12 * noise * np.exp(-t * 40)
        if k % 16 == 0:
            bar = np.arange(int(16 * step)) / sr
            for hz in 110 * 2 ** (rng.choice(24, 4, replace=False) / 12):
                y = sum(0.03 / h * np.sin(2 * np.pi * h * hz * bar + rng.uniform(0, 6)) for h in range(1, 9)) * np.minimum(1, bar * 50) * np.exp(-0.8 * bar)
                x[i:i + len(y)] += y[:len(x) - i]
    x = x[:n] * 0.8 / np.abs(x[:n]).max()
    with wave.open(str(path), "wb") as w:
        w.setnchannels(2), w.setsampwidth(2), w.setframerate(sr)
        w.writeframes(np.repeat((x * 32767).astype("<i2"), 2).tobytes())


class Recording:
    """What one player gave to its sound card, and when each block had left it."""

    def __init__(self, folder: Path, channels: int):
        self.pcm, self.times, self.channels, self.pair = folder / "pcm.raw", folder / "pcm.raw.t", channels, 0

    def blocks(self) -> np.ndarray:
        size = self.times.stat().st_size // 24
        with open(self.times, "rb") as f:  # the last minutes are enough, and a long run has many
            f.seek(max(0, size - 60000) * 24)
            return np.fromfile(f, dtype="<u8").reshape(-1, 3)

    def frame_at(self, ns: float) -> float:
        """The frame that leaves the card at this moment."""
        t = self.blocks()
        ends = (t[:, 0] + t[:, 1]).astype(np.float64)
        k = min(max(int(np.searchsorted(t[:, 2], ns)), 1), len(t) - 1)
        a, b = float(t[k - 1, 2]), float(t[k, 2])
        return ends[k - 1] + (ns - a) / max(1.0, b - a) * (ends[k] - ends[k - 1])

    def sound_of_all(self, start: int, count: int) -> np.ndarray:
        with open(self.pcm, "rb") as f:
            f.seek(max(0, start) * 4 * self.channels)
            return np.frombuffer(f.read(count * 4 * self.channels), dtype="<i4").reshape(-1, self.channels).astype(np.float64) / 2147483648.0

    def sound(self, start: int, count: int) -> np.ndarray:
        return self.sound_of_all(start, count)[:, 2 * self.pair]


def behind(a: Recording, b: Recording, ns: float, window: float = 1.5, reach: float = 0.6):
    """(ms by which b plays the same sound later than a around the moment ns, how alike the two are: 1 is the same). None: one of them is silent."""
    n, r = int(window * RATE), int(reach * RATE)
    fa, fb = a.frame_at(ns), b.frame_at(ns)
    a0, b0 = int(fa - n / 2), int(fb - n / 2) - r
    x, y = a.sound(a0, n), b.sound(b0, n + 2 * r)
    if len(x) < n or len(y) < n + 2 * r or np.sqrt((x ** 2).mean()) < 1e-4 or np.sqrt((y ** 2).mean()) < 1e-4:
        return None
    size = 1 << int(np.ceil(np.log2(len(y) + n)))
    f = np.fft.rfftfreq(size, 1 / RATE)
    band = (f > 150) & (f < 12000)
    p, q = np.fft.rfft(x, size) * band, np.fft.rfft(y, size) * band
    c = np.fft.irfft(q * np.conj(p), size)[:2 * r + 1]
    k = int(np.argmax(c))
    part = 0.5 * (c[k - 1] - c[k + 1]) / (c[k - 1] - 2 * c[k] + c[k + 1]) if 0 < k < len(c) - 1 else 0.0
    z = np.fft.irfft(q, size)[k:k + n]
    alike = float(c[k] / max(1e-12, np.sqrt((np.fft.irfft(p, size)[:n] ** 2).sum() * (z ** 2).sum())))
    return round(float((k + part - r) + (b0 + r - fb + n / 2) - (a0 - fa + n / 2)) / RATE * 1000, 3), round(alike, 3)


def beats_apart(a: Recording, b: Recording, ns: float, window: float = 3.0):
    """(ms by which b's beats come after a's nearest ones, the furthest a single beat is from that, how many were heard). None: one of them has no beats."""
    heard = []
    for r in (a, b):
        f = r.frame_at(ns)
        first = int(f - window / 2 * RATE)
        heard.append(marks(r.sound(first, int(window * RATE))) + (first - f) / RATE * 1000)
    if min(map(len, heard)) < 4:
        return None
    d = np.array([heard[1][np.argmin(np.abs(heard[1] - t))] - t for t in heard[0][1:-1]])
    return round(float(np.median(d)), 3), round(float(np.abs(d - np.median(d)).max()), 3), len(d)


class Pair:
    """The two players, and what a DJ does with them."""

    DECK = {"A": 1, "B": 2}

    def __init__(self, args):
        import check_instant_double as cid
        import check_instant_double_sticks as ids
        import check_link_drop as cld
        import check_link_ondemand as clo
        import twin
        self.cid, self.ids, self.cld, self.clo, self.twin, self.args = cid, ids, cld, clo, twin, args
        self.rows, self.failed, self.random = [], [], random.Random(args.seed)
        self.master = "A"
        self.recordings = {s: Recording(twin.WORK / s / "tmp", twin.SBX_OUT) for s in twin.SIDES}
        if args.stock:  # it has the two decks of its own layers and knows no roles
            self.DECK, ids.FOUR = {"A": 1, "B": 1}, False

    # --- the bench -----------------------------------------------------------------------------------------------------------------------------------------

    def up(self) -> None:
        twin, ids, src = self.twin, self.ids, self.cld.src_dir()
        for d in ("music", "out"):
            (twin.WORK / d).mkdir(parents=True, exist_ok=True)
        for name in ("track-a.wav", "track-b.wav"):  # the bench's own songs are not needed: this keeps them from being made
            (twin.WORK / "music" / name).touch()
        if not (twin.WORK / "music" / SONG).is_file():
            make_song(twin.WORK / "music" / SONG)
        twin.ensure_base_artifacts(*src, build_suite=not self.args.reuse, build_packs=not self.args.reuse, build_hook=not self.args.reuse)
        twin.setup_network(delay_ms=self.args.delay, jitter_ms=self.args.delay / 2)
        ids.TRACKS = {s: {SONG: SONG} for s in twin.SIDES}
        os.environ["SHADOW_TWIN_ENV"] = os.environ.get("SHADOW_TWIN_ENV", "") + " SBX_PCM=/tmp/pcm.raw"
        os.environ["SHADOW_TWIN_ENV_B"] = os.environ.get("SHADOW_TWIN_ENV_B", "") + f" SBX_CLOCK_PPM={self.args.ppm}"
        if self.args.stock:
            os.environ["SHADOW_TWIN_SETTINGS"] = "four_deck_waveform=0"
        for s in twin.SIDES:
            twin.write_instance_configs(s, "auto", *src)
            if self.args.stock:
                self.official(s)
            twin.start_namespace_holder(s, src[0])
        for s in twin.SIDES:
            ids.make_stick(s)
        for s in twin.SIDES:
            self.cld.start(s, src[0])
        twin.both(ids.ready)
        time.sleep(3)
        for s in twin.SIDES:
            self.load(s)
            print(f"{s}: deck {self.DECK[s]} has {self.of(s)}", flush=True)

    def official(self, side: str) -> None:
        """Every feature of the hook that changes Engine is off. The screens stay ours: they are what the bench asks and presses."""
        import re
        text = (self.twin.REPO / "tools/ui-mod/hook_features.h").read_text()
        keep = ("ui-packs", "alsa-timestamp", "src-mode", "dsp-guards")
        features = [f for f in re.findall(r'^ *X\([A-Z0-9_]*, "([a-z0-9-]*)"', text, re.M) if f not in keep]
        assert "sync-phase" in features, "the repair this bench is about has another name now"
        (self.twin.WORK / side / "data/enginex/hook-disable.conf").write_text("".join(f + "\n" for f in features))

    def cable(self) -> None:
        """How long a message takes from one player to the other, and how much that varies."""
        for s in self.twin.SIDES:
            self.twin.sh(f"tc -n {self.twin.SIDE_CFG[s]['netns']} qdisc replace dev eth0 root netem delay {self.args.delay}ms {self.args.delay / 2}ms distribution paretonormal")

    def js(self, side: str, code: str):
        return self.twin.evj(side, code, name="phase")

    def of(self, side: str) -> dict:
        """What Engine says of this player's own deck."""
        return self.js(side, "(() => { const t = p => root.rtTr('/Engine/Deck%d/' + p) || {}; return JSON.stringify({song: String(t('Track/FileName').string || ''),"
                             " analyzed: !!t('Track/SongAnalyzed').state, plays: !!t('PlayState').state, bpm: t('CurrentBPM').unnormalized, own: t('OriginalBPM').unnormalized,"
                             " at: (t('Track/TrackPosition').unnormalized || 0) / 44100, sync: String(t('SyncMode').string || ''), master: !!t('DeckIsMaster').state,"
                             " lock: !!t('Track/KeyLock').state, loop: !!t('Track/LoopEnableState').state}) })()" % self.DECK[side])

    def put(self, side: str, path: str, value, field: str = "state") -> None:
        got = self.twin.ev(side, "(() => { const t = root.rtTr('/Engine/Deck%d/%s'); if (!t) return 'none'; t.%s = %s; return 'set' })()"
                           % (self.DECK[side], path, field, json.dumps(value)), name="put")
        assert got == "set", f"{side} has no {path}"

    def press(self, side: str, path: str) -> None:
        self.put(side, path, True)
        time.sleep(0.08)
        self.put(side, path, False)

    def load(self, side: str) -> None:
        """By its path, which puts it into the drive's library, then from the list as a DJ takes it: by its path it comes without its beat grid now and then."""
        n = self.DECK[side]
        self.twin.ev(side, f"root.rtTr('/Client/Librarian/AddToDatabaseAndLoadToDeck{n}').url = 'file:///media/{self.ids.VOLS[side]}/{SONG}'; 'add'")
        self.ids.holds(side, n, SONG, timeout=90)
        self.cid.unload(side, [n])
        time.sleep(1.5)
        self.ids.select(side, self.ids.VOLS[side], SONG.partition(".")[0])
        self.ids.load(side, SONG, n)
        self.clo.wait_for(lambda: abs((self.of(side)["own"] or 0) - 128) < 0.05, timeout=60, interval=0.5, label=f"{side} knows the song's tempo")

    # --- what a DJ does ------------------------------------------------------------------------------------------------------------------------------------

    def tempo(self, side: str, pct: float) -> None:
        self.twin.ev(side, "(() => { const p = '/Engine/Deck%d/'; root.rtTr(p + 'Speed').value = 0.5 + %s / (2 * parseFloat(root.rtTr(p + 'SpeedRange').string)); return 'tempo' })()"
                     % (self.DECK[side], pct), name="tempo")

    def go_to(self, side: str, second: float) -> None:
        self.twin.ev(side, "(() => { const p = '/Engine/Deck%d/Track/'; root.rtTr(p + 'SetSongPosition').value = %s * 44100 / root.rtTr(p + 'TrackLength').unnormalized; return 'at' })()"
                     % (self.DECK[side], second), name="go")

    def begin(self, lock: bool, second: float = 20.0) -> None:
        """A plays and leads, B plays the same song in SYNC with it."""
        for s in ("A", "B"):
            self.put(s, "Play", False)
            self.press(s, "UnSync")
            self.put(s, "Track/LoopEnableState", False)
            self.put(s, "Track/KeyLock", lock)
            self.tempo(s, 0)
            self.go_to(s, second)
        time.sleep(0.6)
        self.put("A", "Play", True)
        self.lead("A")
        self.put("B", "Play", True)
        time.sleep(0.5)
        self.sync()

    def quantize(self, on: bool) -> None:
        """Without Quantize a hot cue takes the leader off its beat, and Engine hands MASTER to the other player at that moment, the official one as well."""
        for s in ("A", "B"):
            self.twin.ev(s, "(() => { for (const p of ['/Engine/Master/QuantizeEnabled', '/Client/Preferences/Profile/Application/QuantizeToGrid'])"
                            " { const t = root.rtTr(p); if (t) t.state = %s } return 'quantize' })()" % json.dumps(on), name="quantize")

    def lead(self, side: str) -> None:
        for _ in range(3):
            self.press(side, "RequestMaster")
            time.sleep(1.0)
            if self.of(side)["master"]:
                self.master = side
                return
        raise AssertionError(f"{side} does not become MASTER")

    def sync(self) -> None:
        """SYNC off and on again on the one that follows, at another moment of the beat each time."""
        other = "B" if self.master == "A" else "A"
        for _ in range(3):
            self.press(other, "UnSync")
            time.sleep(self.random.uniform(0.2, 0.7))
            self.press(other, "Sync")
            time.sleep(3.2)  # heard() listens to the last three seconds: none of them from before the press
            got = self.of(other)
            if got["plays"] and got["sync"] not in ("", "Off"):
                return
        raise AssertionError(f"SYNC is not taken on {other}: {got}")

    # --- what is heard -------------------------------------------------------------------------------------------------------------------------------------

    def heard(self, same: bool = False):
        """Over the last three seconds: beats_apart(), or behind() for the same place of the song."""
        time.sleep(0.3)
        ns = time.monotonic_ns() - 1.8e9
        for r in self.recordings.values():  # a player has a pair of outputs for each layer
            x = r.sound_of_all(int(r.frame_at(ns)) - RATE // 2, RATE)
            r.pair = int(np.argmax([np.abs(x[:, 2 * k]).mean() for k in range(r.channels // 2)]))
        return (behind if same else beats_apart)(self.recordings["A"], self.recordings["B"], ns)

    def judge(self, case: str, what: str, limit: float | None = None, same: bool = False) -> None:
        """One look: both have to play, at the same tempo, and be as near to each other as the limit says. same: at the same place of the song, too."""
        limit = self.args.limit if limit is None else limit
        first = [(self.of(s), time.time()) for s in "AB"]
        got = self.heard(same)
        then = [(self.of(s), time.time()) for s in "AB"]
        a, b = then[0][0], then[1][0]
        why = []
        if not all(v[0]["plays"] and (v[0]["loop"] or abs(v[0]["at"] - u[0]["at"]) > 0.3 * (v[1] - u[1])) for u, v in zip(first, then)):
            why.append("a deck stands")
        if abs((a["bpm"] or 0) - (b["bpm"] or 1)) > 0.02:
            why.append("the tempos differ")
        if got is None:
            why.append("not heard")
        elif same and got[1] < 0.8:
            why.append("not the same place of the song")
        elif abs(got[0]) > limit:
            why.append("apart")
        row = {"case": case, "what": what, "ms": got and got[0], "alike" if same else "single beat": got and got[1], "bpm": [a["bpm"], b["bpm"]], "sync": [a["sync"], b["sync"]],
               "master": [a["master"], b["master"]], "why": why}
        self.rows.append(row)
        with open(self.twin.WORK / "out/phase.jsonl", "a") as f:
            f.write(json.dumps(row) + "\n")
        print(f"  {'ok ' if not why else 'BAD'} {case}: {what}: {got and got[0]} ms ({'alike' if same else 'a single beat up to'} {got and got[1]}) {', '.join(why)}", flush=True)

    # --- the cases -----------------------------------------------------------------------------------------------------------------------------------------

    def case_sync(self) -> None:
        for lock in (False, True):
            self.begin(lock)
            for i in range(self.args.times):
                self.sync()
                self.judge("sync", f"SYNC pressed, {'with' if lock else 'without'} Key Lock, {i + 1}")

    def case_jumps(self) -> None:
        """SYNC is not touched after the jump: the other one has to be on the beat by itself."""
        self.begin(False, 60)
        self.press("A", "Track/QuickCue1")  # the first press sets it
        time.sleep(1.0)
        for i in range(self.args.times):
            for what, path, again in (("a beat jump forward", "Track/BeatJump/JumpForward", False), ("a beat jump back", "Track/BeatJump/JumpBack", False),
                                      ("a hot cue", "Track/QuickCue1", False), ("a loop", "Track/AutoLoopEnable", True)):
                self.sync()
                time.sleep(self.random.uniform(0, 0.5))
                was = self.of("A")
                self.press("A", path)
                time.sleep(4.0)
                now = self.of("A")
                if abs(now["at"] - was["at"] - 4.2) < 0.3 and not now["loop"]:
                    raise AssertionError(f"the leader did not jump: {what}, from {was['at']:.2f} to {now['at']:.2f}")
                if not now["master"]:
                    raise AssertionError(f"MASTER went to the other player at {what}: what is heard then says nothing about SYNC")
                self.judge("jumps", f"after {what} of the leader, {i + 1}")
                if again:
                    self.press("A", path)
                    time.sleep(4.0)
                    self.judge("jumps", f"out of {what} of the leader, {i + 1}")

    def case_tempo(self) -> None:
        for lock in (False, True):
            self.begin(lock)
            word = "with" if lock else "without"
            for i in range(60):
                self.tempo("A", 3 * float(np.sin(i / 5.0)))
                time.sleep(0.1)
            self.tempo("A", 1.5)
            time.sleep(2.5)
            self.judge("tempo", f"moved to and fro and left at +1.5 %, {word} Key Lock")
            for pct in (-3.0, 4.5, 0.02):
                self.tempo("A", pct)
                time.sleep(3)
                self.judge("tempo", f"set to {pct:+} %, {word} Key Lock")

    def case_master(self) -> None:
        self.begin(False)
        for i in range(self.args.times):
            for side in ("B", "A"):
                self.lead(side)
                time.sleep(1.5)
                self.judge("master", f"{side} has taken MASTER, {i + 1}")
                self.sync()
                self.judge("master", f"{side} is MASTER and the other in SYNC, {i + 1}")

    def case_double(self) -> None:
        for held in (True, False):
            for i in range(self.args.times):
                self.begin(False, 20 + 11.3 * i)
                self.put("B", "Play", False)
                self.press("B", "UnSync")
                self.tempo("B", 0)
                self.cid.unload("B", [2])
                self.clo.wait_for(lambda: not self.ids.deck("B", 2)["loaded"], timeout=15, interval=0.3, label="B's deck is empty")
                if held:
                    self.press("B", "Sync")
                time.sleep(1.0)
                self.cid.press("B", 2)
                at = time.time()
                while time.time() - at < 25 and not (self.of("B")["plays"] and self.of("B")["song"] == SONG):
                    p = self.ids.picker("B")
                    if p["show"] and p["rows"]:
                        self.ids.choose("B", p["rows"][0]["local"], p["rows"][0]["deck"])
                    time.sleep(0.4)
                time.sleep(2.0)
                self.judge("double", f"B doubled A's deck, SYNC {'on' if held else 'off'}, {i + 1}", None if held else self.args.free, same=True)

    def case_cable(self) -> None:
        for i in range(max(1, self.args.times // 2)):
            self.begin(False)
            self.judge("cable", f"before, {i + 1}")
            self.cld.link("both", up=False)
            time.sleep(10)
            self.judge("cable", f"cable out for ten seconds, {i + 1}", 1.0)
            self.cld.link("both", up=True)
            self.cable()
            time.sleep(12)
            self.judge("cable", f"cable in again for twelve seconds, {i + 1}", 1.0)
            self.sync()
            self.judge("cable", f"SYNC pressed again, {i + 1}")

    def case_long(self) -> None:
        self.begin(False, 5)
        end, i = time.time() + self.args.minutes * 60, 0
        while time.time() < end:
            i += 1
            if self.of("A")["at"] > 390:  # the song is seven minutes long
                self.begin(False, 5)
            self.judge("long", f"look {i}")
            time.sleep(8)

    def report(self) -> int:
        bad = 0
        for case in dict.fromkeys(r["case"] for r in self.rows):
            rows = [r for r in self.rows if r["case"] == case]
            wrong = [r for r in rows if r["why"]]
            ms = sorted(abs(r["ms"]) for r in rows if r["ms"] is not None)
            bad += bool(wrong)
            print(f"{'FAIL' if wrong else 'PASS'} {case}: {len(rows) - len(wrong)} of {len(rows)} looks; apart by {ms[len(ms) // 2] if ms else '-'} ms in the middle and {ms[-1] if ms else '-'} ms at most"
                  + ("".join(f"\n       {r['what']}: {r['ms']} ms {', '.join(r['why'])}" for r in wrong[:12])), flush=True)
        for case, e in self.failed:
            bad += 1
            print(f"FAIL {case}: could not be played: {e}", flush=True)
        return 1 if bad else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("cases", nargs="*", default=[], metavar="case")
    ap.add_argument("--times", type=int, default=5)
    ap.add_argument("--ppm", type=float, default=40.0)
    ap.add_argument("--delay", type=float, default=2.0, help="ms the cable takes, each way, and half of it to and fro: a real pair's ping is 1.8 / 4.2 / 23.8 ms")
    ap.add_argument("--limit", type=float, default=0.5, help="ms")
    ap.add_argument("--free", type=float, default=12.0, help="ms, for a double with SYNC off: the official software lands within a sound block")
    ap.add_argument("--minutes", type=float, default=5.0)
    ap.add_argument("--seed", type=int, default=1)
    ap.add_argument("--stock", action="store_true")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run in this work directory built")
    ap.add_argument("--up", action="store_true")
    ap.add_argument("--attach", action="store_true")
    ap.add_argument("--js", metavar="A:EXPRESSION")
    args = ap.parse_args()
    if unknown := [c for c in args.cases if c not in CASES]:
        ap.error(f"no case {unknown}")
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    os.environ.setdefault("SHADOW_TWIN_NO_DRAW", "1")
    pair = Pair(args)
    if args.js:
        print(json.dumps(pair.js(args.js[0], args.js[2:]), ensure_ascii=False))
        return 0
    try:
        if not args.attach:
            pair.up()
        if args.up:
            print("UP", flush=True)
            return 0
        pair.cable()
        pair.quantize(True)
        for case in args.cases or CASES:
            print(f"== {case}", flush=True)
            try:
                getattr(pair, "case_" + case)()
            except (AssertionError, TimeoutError, RuntimeError) as e:
                pair.failed.append((case, f"{type(e).__name__}: {str(e)[:400]}"))
                print(f"  could not be played: {e!r}"[:500], flush=True)
        return pair.report()
    finally:
        for s in pair.twin.SIDES:
            log = pair.twin.WORK / s / "logs/engine.log"
            if log.is_file():
                (pair.twin.WORK / "out").mkdir(exist_ok=True)
                (pair.twin.WORK / "out" / f"engine-{s}.log").write_bytes(log.read_bytes())
        if not (args.up or args.attach):
            pair.twin.cmd_down(argparse.Namespace(clean=False), quiet=True)


if __name__ == "__main__":
    sys.exit(main())
