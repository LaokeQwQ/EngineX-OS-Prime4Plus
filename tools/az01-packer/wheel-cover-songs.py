#!/usr/bin/env python3
"""Sandbox only (wheel-cover-driver.py), never shipped: #584, songs with a cover of every kind DJs have.  wheel-cover-songs.py <new directory> [seconds [n]]
Each song is a tone of 90 seconds (Engine counts a song as played only after a while), its title is the kind, and each cover is a picture of its own (three colours, no two songs alike).
With n: n songs of each of four sizes of cover instead, to count how many lose theirs. Needs Pillow and ffmpeg."""
import io
import math
import struct
import subprocess
import sys
import wave
from pathlib import Path

import numpy as np
from PIL import Image

FRONT, BACK, OTHER = 3, 4, 0


def picture(n, size, mode="RGB"):
    im = Image.new("RGB", (size, size))
    colour = lambda k: tuple(40 + (n * a + k * b) % 200 for a, b in ((67, 90), (101, 50), (31, 140)))
    for k in range(3):
        im.paste(colour(k), (0, size * k // 3, size, size * (k + 1) // 3))
    grain = np.random.default_rng(n).integers(-14, 15, (size, size, 3))  # as heavy as a photograph
    return Image.fromarray((np.asarray(im).astype(int) + grain).clip(0, 255).astype(np.uint8)).convert(mode)


def data(im, kind, **more):
    out = io.BytesIO()
    im.save(out, kind, **more)
    return out.getvalue()


def syncsafe(n):
    return bytes((n >> s) & 127 for s in (21, 14, 7, 0))


def id3(title, pictures, version=3):
    size = (lambda n: struct.pack(">I", n)) if version == 3 else syncsafe
    frame = lambda name, body: name + size(len(body)) + b"\0\0" + body
    body = frame(b"TIT2", b"\0" + title.encode()) + frame(b"TPE1", b"\0Cover Test") + frame(b"TALB", b"\0" + title.encode())
    for mime, what, blob in pictures:
        body += frame(b"APIC", b"\0" + mime.encode() + b"\0" + bytes([what]) + b"\0" + blob)
    return b"ID3" + bytes([version, 0, 0]) + syncsafe(len(body)) + body


def flac(audio, pictures):
    assert audio[:4] == b"fLaC" and audio[4] & 127 == 0
    n = 8 + int.from_bytes(audio[5:8], "big")
    blocks = b""
    for mime, what, blob in pictures:
        im = Image.open(io.BytesIO(blob))
        body = struct.pack(">II", what, len(mime)) + mime.encode() + struct.pack(">I5I", 0, im.width, im.height, 24, 0, len(blob)) + blob
        assert len(body) < 1 << 24
        blocks += b"\6" + len(body).to_bytes(3, "big") + body
    return audio[:n] + blocks + audio[n:]


def kinds():
    """(name, file type, pictures as (mime, what it is, bytes), ID3 version)"""
    n = iter(range(1, 99))
    p = lambda size=600, mode="RGB": picture(next(n), size, mode)
    jpg, png = "image/jpeg", "image/png"
    yield "Jpeg 500", "mp3", [(jpg, FRONT, data(p(500), "JPEG"))], 3
    yield "Jpeg 1400", "mp3", [(jpg, FRONT, data(p(1400), "JPEG"))], 3
    yield "Jpeg 3000", "mp3", [(jpg, FRONT, data(p(3000), "JPEG", quality=98))], 3
    yield "Jpeg Id3v24", "mp3", [(jpg, FRONT, data(p(), "JPEG"))], 4
    yield "Jpeg Progressive", "mp3", [(jpg, FRONT, data(p(), "JPEG", progressive=True))], 3
    yield "Jpeg Cmyk", "mp3", [(jpg, FRONT, data(p(600, "CMYK"), "JPEG"))], 3
    yield "Jpeg Grey", "mp3", [(jpg, FRONT, data(p(600, "L"), "JPEG"))], 3
    yield "Jpeg Named Jpg", "mp3", [("image/jpg", FRONT, data(p(), "JPEG"))], 3
    yield "Jpeg Named Png", "mp3", [(png, FRONT, data(p(), "JPEG"))], 3
    yield "Jpeg Other", "mp3", [(jpg, OTHER, data(p(), "JPEG"))], 3
    yield "Png", "mp3", [(png, FRONT, data(p(), "PNG"))], 3
    yield "Png Named Jpeg", "mp3", [(jpg, FRONT, data(p(), "PNG"))], 3
    yield "Png Clear", "mp3", [(png, FRONT, data(p(600, "RGBA"), "PNG"))], 3
    yield "Webp Named Jpeg", "mp3", [(jpg, FRONT, data(p(), "WEBP"))], 3
    yield "Png 500 Heavy", "mp3", [(jpg, FRONT, data(p(500), "PNG"))], 3
    yield "Two Back First", "mp3", [(jpg, BACK, data(p(), "JPEG")), (jpg, FRONT, data(p(), "JPEG"))], 3
    yield "None", "mp3", [], 3
    yield "Flac Jpeg", "flac", [(jpg, FRONT, data(p(), "JPEG"))], 0
    yield "Flac Png Named Jpeg", "flac", [(jpg, FRONT, data(p(), "PNG"))], 0
    yield "Flac Jpeg 3000", "flac", [(jpg, FRONT, data(p(3000), "JPEG", quality=98))], 0
    yield "Flac Other", "flac", [(jpg, OTHER, data(p(), "JPEG"))], 0
    yield "Flac None", "flac", [], 0
    yield "Wav Id3", "wav", [(jpg, FRONT, data(p(), "JPEG"))], 3
    yield "Aiff Id3", "aiff", [(jpg, FRONT, data(p(), "JPEG"))], 3
    yield "M4a Jpeg", "m4a", [(jpg, FRONT, data(p(), "JPEG"))], 0
    yield "M4a Png", "m4a", [(png, FRONT, data(p(), "PNG"))], 0


def many(count):
    for n in range(count):
        for k, (name, size, kind) in enumerate((("Small", 500, "JPEG"), ("Png", 500, "PNG"), ("Large", 1400, "JPEG"), ("Huge", 3000, "JPEG"))):
            yield "%s %02d" % (name, n + 1), "mp3", [("image/jpeg", FRONT, data(picture(4 * n + k + 1, size), kind))], 3


def main():
    out, seconds = Path(sys.argv[1]), int((sys.argv[2:] or [90])[0])
    out.mkdir()
    work = out / "work"
    work.mkdir()
    for n, (name, kind, pictures, version) in enumerate(many(int(sys.argv[3])) if sys.argv[3:] else kinds()):
        tone = work / "tone.wav"
        with wave.open(str(tone), "wb") as w:
            w.setnchannels(2), w.setsampwidth(2), w.setframerate(44100)
            second = b"".join(struct.pack("<hh", v, v) for v in (int(9000 * math.sin(6.283185307 * (200 + 13 * (n % 60)) * i / 44100)) for i in range(44100)))
            w.writeframes(second * seconds)
        audio, extra, codec = work / ("a." + kind), [], []
        if kind == "mp3":
            codec = ["-c:a", "libmp3lame", "-b:a", "192k", "-id3v2_version", "0"]
        elif kind in ("wav", "aiff"):
            codec = []
        elif kind == "flac":
            codec = ["-metadata", "title=" + name, "-metadata", "artist=Cover Test", "-metadata", "album=" + name]
        else:
            codec = ["-c:a", "aac", "-metadata", "title=" + name, "-metadata", "artist=Cover Test", "-metadata", "album=" + name]
            cover = work / ("cover." + pictures[0][0].split("/")[1])
            cover.write_bytes(pictures[0][2])
            extra = ["-i", str(cover), "-map", "0:a", "-map", "1:v", "-c:v", "copy", "-disposition:v", "attached_pic"]
        subprocess.run(["ffmpeg", "-v", "error", "-y", "-i", str(tone)] + extra + codec + [str(audio)], check=True)
        blob = audio.read_bytes()
        blob = id3(name, pictures, version) + blob if kind == "mp3" else flac(blob, pictures) if kind == "flac" else blob
        if kind in ("wav", "aiff"):  # the ID3 tag as a chunk of its own
            tag = id3(name, pictures, version)
            order = "little" if kind == "wav" else "big"
            blob += (b"id3 " if kind == "wav" else b"ID3 ") + len(tag).to_bytes(4, order) + tag + b"\0" * (len(tag) & 1)
            blob = blob[:4] + (len(blob) - 8).to_bytes(4, order) + blob[8:]
        (out / ("%s.%s" % (name.lower().replace(" ", "-"), kind))).write_bytes(blob)
    for f in work.iterdir():
        f.unlink()
    work.rmdir()


if __name__ == "__main__":
    main()
