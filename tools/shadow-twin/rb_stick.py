"""Build a rekordbox stick image for the sandbox: real audio files plus export.pdb and ANLZ files made from that audio.

Everything rekordbox would have stored is computed from the decoded samples, so a waveform the deck draws from the ANLZ
files can be compared with the one Engine builds from the audio. No rekordbox file and no licensed audio is used.
"""

from __future__ import annotations

import sqlite3
import struct
import subprocess
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
from dataclasses import dataclass, field, replace
from pathlib import Path

import numpy as np

RATE = 44100
DETAIL_RATE = 150  # rekordbox writes 150 detail entries a second
PWV7_SCALE = (125, 110, 100)  # the byte a full band of PWV7 has; a check may give a song other band maxima


@dataclass
class Spec:
    """One track of the stick. anlz names the files it has; None is a track rekordbox never analysed."""

    name: str
    codec: str
    bpm: float = 128.0
    seconds: float = 60.0
    first_beat_ms: float = 250.0
    anlz: tuple[str, ...] | None = ("DAT", "EXT", "2EX")
    cue_ms: int = 1000
    title: str = ""
    folder: str = "Contents/Matrix"
    id: int = 0
    rel: str = ""
    export_rel: str = ""  # how the export spells the path, where that differs from the file's name
    size: int = 0
    wave: bool | None = None  # whether Engine can have its large waveform from the stick; None: as the files say
    genre: str = ""
    comment: str = ""
    year: int = 0
    added: str = ""  # rekordbox's "date added", YYYY-MM-DD
    artist: str = ""
    key: str = ""  # as rekordbox names it, e.g. "8A" or "Am"
    rating: int = 0  # stars
    album: str = ""
    anlz_path: str = field(default="", init=False)


# ffmpeg output arguments of each kind of file the matrix has.
CODECS = {
    "mp3": ("mp3", ["-c:a", "libmp3lame", "-b:a", "320k"]),
    "mp3-noinfo": ("mp3", ["-c:a", "libmp3lame", "-b:a", "320k", "-write_xing", "0", "-id3v2_version", "0"]),
    "m4a": ("m4a", ["-c:a", "aac", "-b:a", "256k"]),
    "wav": ("wav", ["-c:a", "pcm_s16le"]),
    "aiff": ("aiff", ["-c:a", "pcm_s16be"]),
    "flac": ("flac", ["-c:a", "flac"]),
}


# rekordbox counts time from the first sample its decoder gives out, with the encoder's delay in front of the music;
# Engine leaves the delay out (pkg/offsetengine). In samples, for what ffmpeg's encoders write.
DELAY = {"mp3": 1105, "mp3-noinfo": 1105, "m4a": 1024}


def synth(seconds: float, bpm: float, first_beat_ms: float, seed: int = 1) -> np.ndarray:
    """A kick, hats and a moving bass and pad: bands with their own shape, a break in the middle, so that a waveform
    taken from the wrong place or the wrong band shows."""
    n = int(seconds * RATE)
    t = np.arange(n) / RATE
    beat = 60.0 / bpm
    since = np.mod(t - first_beat_ms / 1000.0, beat)
    rng = np.random.default_rng(seed)
    kick = np.exp(-since * 18.0) * np.sin(2 * np.pi * (48.0 * since + 60.0 * (1 - np.exp(-since * 30.0)) / 30.0))
    half = np.mod(since + beat / 2, beat)
    hat = np.exp(-half * 70.0) * rng.standard_normal(n)
    bass = np.sign(np.sin(2 * np.pi * 55.0 * t)) * (0.35 + 0.3 * np.sin(2 * np.pi * t / 7.0))
    pad = np.sin(2 * np.pi * 880.0 * t) * (0.5 + 0.5 * np.sin(2 * np.pi * t / 11.0))
    level = np.where((t > seconds * 0.45) & (t < seconds * 0.6), 0.0, 1.0)  # the break: no kick and bass
    mix = 0.62 * kick * level + 0.16 * bass * level + 0.12 * pad + 0.12 * hat
    return np.clip(mix, -0.99, 0.99).astype(np.float32)


def encode(pcm: np.ndarray, path: Path, codec: str) -> int:
    ext, args = CODECS[codec]
    path.parent.mkdir(parents=True, exist_ok=True)
    raw = (np.repeat(pcm[:, None], 2, axis=1) * 32767).astype("<i2").tobytes()
    subprocess.run(
        ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-f", "s16le", "-ar", str(RATE), "-ac", "2", "-i", "-",
         "-metadata", f"title={path.stem}", *args, str(path)],
        input=raw, check=True)
    assert path.suffix == "." + ext
    return path.stat().st_size


def band_peaks(pcm: np.ndarray, per_second: float) -> np.ndarray:
    """Low, mid and high peak of every entry, 0..1, split at rekordbox's 200 Hz and 2 kHz or so."""
    n = len(pcm)
    spec = np.fft.rfft(pcm)
    freq = np.fft.rfftfreq(n, 1 / RATE)
    out = []
    for lo, hi in ((0, 200), (200, 2000), (2000, RATE)):
        band = np.abs(np.fft.irfft(np.where((freq >= lo) & (freq < hi), spec, 0), n))
        entries = int(np.ceil(n / RATE * per_second))
        edges = np.minimum((np.arange(entries) * RATE / per_second).astype(int), n - 1)
        out.append(np.maximum.reduceat(band, edges))
    return np.stack(out, axis=1)


def section(tag: bytes, header: bytes, body: bytes) -> bytes:
    head = 12 + len(header)
    return tag + struct.pack(">II", head, head + len(body)) + header + body


def pmai(*sections: bytes) -> bytes:
    body = b"".join(sections)
    return b"PMAI" + struct.pack(">II", 28, 28 + len(body)) + b"\0" * 16 + body


def anlz_files(pcm: np.ndarray, spec: Spec, rel: str) -> dict[str, bytes]:
    delay = DELAY.get(spec.codec, 0)
    pcm = np.pad(pcm, (delay, 0))
    first_beat_ms = spec.first_beat_ms + 1000 * delay / RATE
    cue_ms = round(spec.cue_ms + 1000 * delay / RATE)
    seconds = len(pcm) / RATE
    step = 60000.0 / spec.bpm
    beats = int((seconds * 1000 - first_beat_ms) / step)
    grid = b"".join(struct.pack(">HHI", i % 4 + 1, round(spec.bpm * 100), round(first_beat_ms + i * step)) for i in range(beats))
    pqtz = section(b"PQTZ", struct.pack(">III", 0, 0x80000, beats), grid)
    ppth = (rel + "\0").encode("utf-16-be")
    ppth = section(b"PPTH", struct.pack(">I", len(ppth)), ppth)

    def cue_list(kind: int, cues: list[bytes]) -> bytes:
        return section(b"PCOB", struct.pack(">IHHI", kind, 0, len(cues), 0xFFFFFFFF), b"".join(cues))

    def pcpt(slot: int, ms: int) -> bytes:
        return b"PCPT" + struct.pack(">IIIIIHHBBHII", 28, 56, slot, 1, 0x10000, 0xFFFF, 0xFFFF, 1, 0, 1000, ms, 0xFFFFFFFF) + b"\0" * 16

    hot = [pcpt(1, cue_ms)] if spec.cue_ms else []
    pcob = cue_list(1, hot) + cue_list(0, [])
    detail = band_peaks(pcm, DETAIL_RATE)
    # rekordbox's meters rise at once and fall by a fixed share an entry (seen in files it wrote).
    for i in range(1, len(detail)):
        detail[i] = np.maximum(detail[i], detail[i - 1] * (0.95, 0.90, 0.85))
    preview = band_peaks(pcm, 1200 / seconds)[:1200]
    preview = np.pad(preview, ((0, 1200 - len(preview)), (0, 0)))
    small = band_peaks(pcm, 400 / seconds)[:400].max(axis=1)
    tiny = band_peaks(pcm, 100 / seconds)[:100].max(axis=1)
    mono = np.clip(detail.max(axis=1) * 31, 0, 31).astype(np.uint8)
    pwav = section(b"PWAV", struct.pack(">II", 400, 0x10000), bytes(np.clip(small * 31, 0, 31).astype(np.uint8) | 0x60))
    pwv2 = section(b"PWV2", struct.pack(">II", 100, 0x10000), bytes(np.clip(tiny * 15, 0, 15).astype(np.uint8)))
    count = len(detail)
    pwv3 = section(b"PWV3", struct.pack(">III", 1, count, 0x960000), bytes(mono | 0x60))
    share = detail / np.maximum(detail.max(axis=1, keepdims=True), 1e-6)
    colour = np.clip(np.round(share * 7), 0, 7).astype(np.uint16)
    pwv5 = (colour[:, 0] << 13 | colour[:, 1] << 10 | colour[:, 2] << 7 | mono.astype(np.uint16) << 2).astype(">u2").tobytes()
    pwv5 = section(b"PWV5", struct.pack(">III", 2, count, 0x960305), pwv5)
    p8 = np.clip(preview * 127, 0, 127).astype(np.uint8)
    pwv4 = np.concatenate([np.repeat(p8.max(axis=1, keepdims=True), 3, axis=1), p8], axis=1).astype(np.uint8).tobytes()
    pwv4 = section(b"PWV4", struct.pack(">III", 6, 1200, 0), pwv4)
    # PWV7 and PWV6 share Engine's overview scale: a full band is about 125, not 255.
    d8 = np.clip(detail * np.array(PWV7_SCALE), 0, 127).astype(np.uint8).tobytes()
    pwv7 = section(b"PWV7", struct.pack(">III", 3, count, 0x960000), d8)
    pwv6 = section(b"PWV6", struct.pack(">II", 3, 1200), np.clip(preview * np.array([125, 110, 100]), 0, 127).astype(np.uint8).tobytes())
    pwvc = section(b"PWVC", struct.pack(">H", 0), struct.pack(">HHH", 0x64, 0x68, 0xC5))
    return {
        "DAT": pmai(ppth, pqtz, pwav, pwv2, pcob),
        "EXT": pmai(ppth, pwv3, pwv5, pwv4),
        "2EX": pmai(ppth, pwv7, pwv6, pwvc),
    }


def device_library(specs: list[Spec], playlist: str = "Matrix") -> bytes:
    """export.pdb with the tracks in one list (DeviceSQL, the tables and columns the reader takes)."""
    page = 4096

    def text(s: str) -> bytes:
        u = s.encode("utf-16-le")
        return b"\x90" + struct.pack("<HB", 4 + len(u), 0) + u

    tracks, entries = [], []
    numbered = lambda names: {name: number for number, name in enumerate(dict.fromkeys(n for n in names if n), 1)}
    genres, artists, keys, albums = (numbered(getattr(s, what) for s in specs) for what in ("genre", "artist", "key", "album"))
    for order, s in enumerate(specs, 1):
        row = bytearray(136)
        struct.pack_into("<I", row, 8, RATE)
        struct.pack_into("<I", row, 16, s.size)
        struct.pack_into("<I", row, 48, 320)
        struct.pack_into("<I", row, 56, round(s.bpm * 100) if s.anlz else 0)
        struct.pack_into("<I", row, 60, genres.get(s.genre, 0))
        struct.pack_into("<I", row, 68, artists.get(s.artist, 0))
        struct.pack_into("<I", row, 32, keys.get(s.key, 0))
        struct.pack_into("<I", row, 64, albums.get(s.album, 0))
        row[89] = s.rating
        struct.pack_into("<I", row, 72, s.id)
        struct.pack_into("<H", row, 80, s.year)
        struct.pack_into("<H", row, 84, round(s.seconds))
        strings = {10: s.added, 14: s.anlz_path, 16: s.comment, 17: s.title or Path(s.rel).stem, 20: "/" + (s.export_rel or s.rel)}
        for j in range(21):
            struct.pack_into("<H", row, 94 + 2 * j, len(row))
            row += text(strings.get(j, ""))
        tracks.append(bytes(row))
        entries.append(struct.pack("<III", order, s.id, 1))
    tables = [(0, tracks), (7, [struct.pack("<IIIII", 0, 0, 1, 1, 0) + text(playlist)]), (8, entries)]
    if genres:
        tables.append((1, [struct.pack("<I", number) + text(name) for name, number in genres.items()]))
    if artists:
        tables.append((2, [struct.pack("<HHI", 0x60, 0, number) + bytes([3, 10]) + text(name) for name, number in artists.items()]))
    if albums:
        tables.append((3, [struct.pack("<HHIII", 0x80, 0, 0, 0, number) + bytes(4) + bytes([3, 22]) + text(name) for name, number in albums.items()]))
    if keys:
        tables.append((5, [struct.pack("<II", number, number) + text(name) for name, number in keys.items()]))
    out = bytearray(page)
    struct.pack_into("<II", out, 4, page, len(tables))
    for index, (kind, rows) in enumerate(tables):
        first, left = len(out) // page, list(rows)
        while left:
            p = bytearray(page)
            struct.pack_into("<II", p, 4, len(out) // page, kind)
            p[27] = 0x24
            at, count = 40, 0
            while count < len(left) and at + len(left[count]) + (count + 16) // 16 * 36 <= page:
                row = left[count]
                p[at:at + len(row)] = row
                base = page - count // 16 * 36
                struct.pack_into("<H", p, base - 6 - 2 * (count % 16), at - 40)
                struct.pack_into("<H", p, base - 4, struct.unpack_from("<H", p, base - 4)[0] | 1 << count % 16)
                at += len(row)
                count += 1
            struct.pack_into("<H", p, 24, count)
            struct.pack_into("<H", p, 30, at - 40)
            left = left[count:]
            if left:
                struct.pack_into("<I", p, 12, len(out) // page + 1)
            out += p
        struct.pack_into("<IIII", out, 28 + 16 * index, kind, 0, first, len(out) // page - 1)
    struct.pack_into("<I", out, 12, len(out) // page)
    return bytes(out)


def one_library(path: Path, specs: list[Spec], playlist: str = "Matrix") -> None:
    """exportLibrary.db (rekordbox 7) with the tracks in one list and their hot cue, as the reader takes it: not encrypted."""
    with closing(sqlite3.connect(path)) as db, db:
        db.executescript("""
CREATE TABLE content(content_id INTEGER PRIMARY KEY, title TEXT, bpmx100 INTEGER, length INTEGER, path TEXT, fileName TEXT, fileSize INTEGER,
  samplingRate INTEGER, bitrate INTEGER, analysisDataFilePath TEXT, hasModified INTEGER, cueUpdateCount INTEGER, dateAdded TEXT, rating INTEGER);
CREATE TABLE cue(cue_id INTEGER PRIMARY KEY, content_id INTEGER, kind INTEGER, colorTableIndex INTEGER, cueComment TEXT, isActiveLoop INTEGER,
  inUsec INTEGER, outUsec INTEGER);
CREATE TABLE playlist(playlist_id INTEGER PRIMARY KEY, sequenceNo INTEGER, name TEXT, attribute INTEGER, playlist_id_parent INTEGER);
CREATE TABLE playlist_content(playlist_id INTEGER, content_id INTEGER, sequenceNo INTEGER);
""")
        db.executemany("INSERT INTO content VALUES(?, ?, ?, ?, ?, ?, ?, ?, 320, ?, 0, 0, '2026-12-01', ?)",
                       [(s.id, s.title or Path(s.rel).stem, round(s.bpm * 100) if s.anlz else 0, round(s.seconds), "/" + (s.export_rel or s.rel),
                         Path(s.rel).name, s.size, RATE, s.anlz_path, s.rating) for s in specs])
        db.executemany("INSERT INTO cue VALUES(?, ?, 1, 0, '', 0, ?, -1)", [(s.id, s.id, s.cue_ms * 1000) for s in specs if s.anlz])
        db.execute("INSERT INTO playlist VALUES(1, 1, ?, 0, 0)", (playlist,))
        db.executemany("INSERT INTO playlist_content VALUES(1, ?, ?)", [(s.id, n) for n, s in enumerate(specs, 1)])


def more_rows(specs: list[Spec], count: int) -> list[Spec]:
    """Further tracks for the export of a stick that write_stick made, whose files are not there."""
    rows = [replace(specs[0], id=len(specs) + n, title=f"more {n:05d}", rel=f"Contents/More/{n % 50:02d}/more-{n:05d}.mp3") for n in range(1, count + 1)]
    for s in rows:
        s.anlz_path = specs[0].anlz_path
    return rows


def write_stick(root: Path, specs: list[Spec], library: str = "device") -> None:
    """Writes the tracks, their ANLZ files and the export under root: "device" (export.pdb) or "one" (only exportLibrary.db)."""
    for i, s in enumerate(specs, 1):
        s.id = s.id or i
        s.rel = s.rel or f"{s.folder}/{s.name}.{CODECS[s.codec][0]}"
        if s.anlz is not None:
            s.anlz_path = f"/PIONEER/USBANLZ/P{s.id:03X}/{0x1000 + s.id:08X}/ANLZ0000.DAT"

    def write(s: Spec) -> None:
        pcm = synth(s.seconds, s.bpm, s.first_beat_ms, seed=s.id)
        s.size = encode(pcm, root / s.rel, s.codec)
        if s.anlz is None:
            return
        files = anlz_files(pcm, s, "/" + (s.export_rel or s.rel))
        directory = (root / s.anlz_path.lstrip("/")).parent
        directory.mkdir(parents=True, exist_ok=True)
        for ext in s.anlz:
            (directory / f"ANLZ0000.{ext}").write_bytes(files[ext])

    with ThreadPoolExecutor(3) as pool:
        list(pool.map(write, specs))
    folder = root / "PIONEER/rekordbox"
    folder.mkdir(parents=True, exist_ok=True)
    if library == "one":
        one_library(folder / "exportLibrary.db", specs)
    else:
        (folder / "export.pdb").write_bytes(device_library(specs))
