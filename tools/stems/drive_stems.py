#!/usr/bin/env python3
"""Stems for the songs on a drive that is plugged into this computer, without a unit and without the network (#576).

  drive_stems.py --drive /Volumes/STICK               makes the Stems of every song that has none
  drive_stems.py --drive E:\\ --better                 also new High ones for songs that have other Stems
  drive_stems.py --drive /Volumes/STICK --playlists 12,15   only the songs of these playlists (--list says their numbers)
  drive_stems.py --drive /Volumes/STICK --part 1/2    half of the songs; another computer takes --part 2/2
  drive_stems.py --drive /Volumes/STICK --join /Volumes/COPY    copies the Stems that another drive with the same library has and this one lacks
  drive_stems.py --drive /Volumes/STICK --list        only says what there is to do
  drive_stems.py --drive /Volumes/STICK --radar      add .stems.exvr Vocal Radar sidecars to older, plain EngineX files only
  drive_stems.py --songs                              (for enginex-stemsd) the same for songs that units in the network send (#548), see Songs

run-home-worker (.command, .sh, .ps1) installs what this needs and starts it. The model and the quality are the ones the units get from this
computer: High when it is installed here (--high-quality), else Standard.

What it writes: "<drive>/Engine Library/.enginex/stems/<number> <library>.stems", as a unit names them, and beside them a list of what made them
(made.tsv). Nothing else on the drive changes: the library is only read, and a unit needs no row for Stems. A file gets its name when it is complete and
on the drive, so a stop, a pulled or a full drive leaves none behind, and the next start goes on where this one ended.

The files are EngineX's own. Engine keeps the packets of its Stems files encrypted with a key that we neither have nor want; ours are not encrypted and
each one says so (MARK). EngineX on the unit hands them to Engine (tools/ui-mod/stems_plain.h). The official software, an older EngineX and Engine DJ
cannot play them.

The parts have to lie on the same sample as the song on the unit. What Engine makes of each kind of file was recorded and compared (KINDS, sound()); a
kind of file that was not, or that Engine makes no Stems for, is left out and named.
"""
import argparse
import contextlib
import errno
import hashlib
import io
import json
import os
import queue
import re
import select
import signal
import sqlite3
import stat
import struct
import subprocess
import sys
import tempfile
import threading
import time
import unicodedata
import urllib.request
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
OURS = os.path.join('.enginex', 'stems')
OLD = os.path.join('.enginex', 'stems-old')
MARK = b'EngineX plain 1\0'  # tools/ui-mod/stems_plain.h SC_STEMS_PLAIN
FRAME = 1024
RATES = (96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000)  # AAC's; Engine refuses 176.4 and 192 kHz too
BYTES_PER_SECOND = 84000  # 640 kbit/s and the marks
KEEP_FREE = 256 << 20  # the unit's library needs room as well
# What FFmpeg calls the container, and the kinds of sound in it that were compared with Engine's.
KINDS = {'mp3': ('mp3',), 'flac': ('flac',), 'wav': None, 'aiff': None, 'mov,mp4,m4a,3gp,3g2,mj2': ('aac', 'alac'), 'ogg': ('vorbis', 'opus', 'flac')}
# FFmpeg looks into a file for its kind, and some kinds name other files or addresses to read (playlists): it may open these kinds only.
ONLY = {'format_whitelist': ','.join(k.split(',')[0] for k in KINDS), 'protocol_whitelist': 'file'}


class LeftOut(Exception):
    """This song cannot be made here; the words are for the DJ."""


class Stop(Exception):
    """Nothing more can be made; the words are for the DJ."""


# ---- the library

def library_of(drive):
    """The library's folder of a drive (or of a folder that is one), or None."""
    for d in (os.path.join(drive, 'Engine Library'), drive):
        if os.path.isfile(os.path.join(d, 'Database2', 'm.db')):
            return d
    return None


def drives():
    """The plugged-in drives that have an Engine library."""
    if os.name == 'nt':
        import ctypes
        letters = ctypes.windll.kernel32.GetLogicalDrives()
        roots = ['%s:\\' % chr(65 + i) for i in range(2, 26) if letters >> i & 1]
    else:
        user = os.environ.get('USER') or os.path.basename(os.path.expanduser('~'))
        roots = []
        for d in ['/Volumes'] if sys.platform == 'darwin' else ['/media/' + user, '/run/media/' + user, '/media', '/mnt']:
            try:
                roots += [os.path.join(d, n) for n in sorted(os.listdir(d))]
            except OSError:
                pass
    out = []
    for r in roots:
        try:
            if os.path.isfile(os.path.join(r, 'Engine Library', 'Database2', 'm.db')) and not any(os.path.samefile(r, o) for o in out):
                out.append(r)
        except OSError:  # a card reader without a card
            pass
    return out


def drive_name(drive):
    name = os.path.basename(os.path.normpath(drive))
    if not name and os.name == 'nt':  # the path of a whole drive has no name in it, only a letter
        import ctypes
        letter, label = os.path.splitdrive(drive)[0], ctypes.create_unicode_buffer(261)
        if letter and ctypes.windll.kernel32.GetVolumeInformationW(ctypes.c_wchar_p(letter + '\\'), label, 261, None, None, None, None, 0) and label.value:
            return '%s (%s)' % (label.value, letter)
    return name or drive


class Song:
    def __init__(self, title, path, name, seconds, row=0):
        self.title, self.path, self.name, self.seconds, self.rows = title, path, name, seconds, {row}


class Playlist:
    def __init__(self, id_, path, rows):
        self.id, self.path, self.rows = id_, path, rows  # its number in the library, its name with those above it, the rows of its songs and of those below it


def find_file(path):
    """The song's file. macOS and some copy programs write accents in another spelling than the library has them."""
    if os.path.isfile(path):
        return path
    head, tail = os.path.split(path)
    if not tail or not head or head == path:
        return path if os.path.isdir(path) else None
    parent = head if os.path.isdir(head) else find_file(head)
    if not parent:
        return None
    if os.path.exists(os.path.join(parent, tail)):
        return os.path.join(parent, tail)
    same = lambda s: unicodedata.normalize('NFC', s)
    try:
        return next((os.path.join(parent, n) for n in os.listdir(parent) if same(n) == same(tail)), None)
    except OSError:
        return None


def open_library(lib):
    """Read only; immutable: SQLite makes no file of its own beside the library."""
    mdb = os.path.join(lib, 'Database2', 'm.db')
    return sqlite3.connect('file:%s?mode=ro&immutable=1' % urllib.request.pathname2url(os.path.abspath(mdb)), uri=True)


def number_of(db):
    return ((db.execute('SELECT uuid FROM Information LIMIT 1').fetchone() or [''])[0] or '').strip().lower()


def songs_of(lib):
    """The library's songs with a file of their own, the newest first, and its number. Only read; the names are made as a unit makes them
    (internal/stems/missing.go): after the song's origin when it has one (a song that Engine DJ exported), else after itself."""
    mdb = os.path.join(lib, 'Database2', 'm.db')
    for tail in ('-journal', '-wal'):
        try:
            busy = os.path.getsize(mdb + tail) > 0
        except OSError:
            busy = False
        if busy:
            raise Stop('The library on this drive is open in another program, or it was not closed properly. Close Engine DJ, or put the drive into the '
                       'unit once and eject it there, and start this again.')
    db = None
    try:
        db = open_library(lib)
        uuid = number_of(db)
        if not uuid:
            raise Stop('The library on this drive has no number of its own. Put the drive into the unit once and start this again.')
        cols = {r[1] for r in db.execute('PRAGMA table_info(Track)')}
        streamed = " || ".join(["''"] + ["IFNULL(%s, '')" % c for c in ('streamingSource', 'uri') if c in cols])
        order = 'dateAdded DESC, id DESC' if 'dateAdded' in cols else 'id DESC'
        rows = db.execute("SELECT id, IFNULL(originTrackId, 0), TRIM(IFNULL(originDatabaseUuid, '')), IFNULL(title, ''), IFNULL(artist, ''), IFNULL(path, ''), "
                          "IFNULL(length, 0), %s FROM Track ORDER BY %s" % (streamed, order)).fetchall()
    except sqlite3.Error as e:
        raise Stop('The library on this drive cannot be read (%s).' % e)
    finally:
        if db is not None:
            db.close()
    songs = {}
    for id_, origin, origin_uuid, title, artist, path, seconds, stream in rows:
        if stream or not path.strip() or id_ <= 0:
            continue
        name = '%d %s.stems' % ((origin, origin_uuid) if origin > 0 and origin_uuid else (id_, uuid))
        if any(c in name for c in '/\\') or any(ord(c) < 32 for c in name):
            continue
        s = Song(' - '.join(x for x in (artist.strip(), title.strip()) if x) or os.path.basename(path), path, name, float(seconds or 0), id_)
        had = songs.setdefault(name.lower(), s)
        had.rows.add(id_)
        if had is not s and had.path != s.path:
            had.path = None  # two songs under one name: nobody can say whose Stems these would be
    return list(songs.values()), uuid


def playlists_of(lib):
    """The library's playlists that have songs, in the unit's order, a list before those below it. A list names a song by its number here or, when Engine DJ
    exported it, by the one it has there (pkg/analyzer/playlist.go)."""
    try:
        with contextlib.closing(open_library(lib)) as db:
            uuid = number_of(db)
            lists = db.execute("SELECT id, IFNULL(title, ''), IFNULL(parentListId, 0), IFNULL(nextListId, 0) FROM Playlist WHERE id > 0 ORDER BY id").fetchall()
            tracks = db.execute("SELECT id, LOWER(TRIM(IFNULL(originDatabaseUuid, ''))), IFNULL(originTrackId, 0) FROM Track").fetchall()
            songs = db.execute("SELECT listId, LOWER(TRIM(IFNULL(databaseUuid, ''))), IFNULL(trackId, 0) FROM PlaylistEntity").fetchall()
    except sqlite3.Error:
        return []
    here, came = {t[0] for t in tracks}, {}
    for id_, *origin in tracks:
        came[tuple(origin)] = None if tuple(origin) in came else id_  # two songs from one: nobody can say which is meant
    own, below, names, out = {}, {}, {}, []
    for id_, of, track in songs:
        row = (track if track in here else None) if of in ('', uuid) else came.get((of, track))
        if row:
            own.setdefault(id_, set()).add(row)
    for id_, title, parent, following in lists:
        names[id_] = title.strip() or 'Playlist %d' % id_
        below.setdefault(parent, {})[id_] = following

    def walk(parent, path, depth=0):
        chain = below.pop(parent, {}) if depth < 50 else {}  # each list names the next one of its folder; popped: a library whose lists lie in each other has an end, too
        behind, order = set(chain.values()), {}
        at = next((i for i in chain if i not in behind), None)
        while at in chain and at not in order:
            order[at], at = True, chain[at]
        rows = set()
        for i in [*order, *(i for i in chain if i not in order)]:
            one = Playlist(i, path + names[i], own.get(i, set()))
            out.append(one)
            one.rows = one.rows | walk(i, one.path + ' / ', depth + 1)
            rows |= one.rows
        return rows
    walk(0, '')
    return [x for x in out if x.rows]


def counter(songs):
    """How many of these songs do some rows of the library name? (A library may have hundreds of playlists and 20,000 songs.)"""
    at = {r: i for i, s in enumerate(songs) for r in s.rows}
    return lambda rows: len({at[r] for r in rows if r in at})


def rows_in(lib, numbers):
    """The playlists with these numbers, and the rows of their songs."""
    there = {x.id: x for x in playlists_of(lib)}
    for n in numbers:
        if n not in there:
            raise Stop('There is no playlist with the number %d and songs in it on this drive. --list says the numbers.' % n)
    return [there[n] for n in numbers], set().union(*(there[n].rows for n in numbers))


def on_drive(lib, path):
    """The file a row of the library means: relative to the library's folder, or absolute on the drive."""
    path = path.replace('\\', '/')
    return find_file(os.path.normpath(os.path.join(lib, *path.split('/'))) if not path.startswith('/') else path)


def stems_there(lib, *, sizes=None):
    """The names (lower case) of the library's Stems: {name: 'unit' | 'ours' | 'old'}, and what a computer's list says of ours: {name: (size, model)}."""
    there, made = {}, {}
    for where, d in (('old', OLD), ('ours', OURS), ('unit', 'Stems')):
        try:
            entries = list(os.scandir(os.path.join(lib, d)))
        except OSError:
            continue
        for e in entries:
            n = e.name[:-len('.enginex')] if where == 'old' and e.name.endswith('.enginex') else e.name
            if where == 'ours' and n.startswith('made') and n.endswith('.tsv'):
                made.update(read_made(e.path))
            elif n.lower().endswith('.stems') and n[:1] != '.' and e.is_file():
                size = e.stat().st_size
                if size > 0:
                    key = n.lower()
                    there[key] = where
                    if sizes is not None and where == 'ours':
                        # Receipts are case-folded; the actual file on a Linux drive need not be.
                        sizes[key] = size
    return there, made


def read_made(path):
    out = {}
    try:
        with open(path, encoding='utf-8', errors='replace') as f:
            for line in f:
                v = line.rstrip('\r\n').split('\t')
                if len(v) == 5 and line.endswith('\n') and v[1].isdigit():
                    out[v[4].lower()] = (int(v[1]), v[3])
    except OSError:
        pass
    return out


def our_folder(lib):
    """Where our files go. A link that leads to another place is not followed: only this drive is written to."""
    ours = os.path.join(lib, OURS)
    if os.path.islink(ours) or os.path.islink(os.path.dirname(ours)):
        raise Stop('The folder .enginex on this drive is a link to another place. Remove the link and start this again.')
    return ours


@contextlib.contextmanager
def alone(lib):
    """One of us at a time for a drive: two would write the same song into one file. The lock lies on the computer and ends with the program."""
    at = os.stat(lib)
    key = '%d-%d' % (at.st_dev, at.st_ino) if at.st_ino else os.path.normcase(os.path.realpath(lib))
    name = os.path.join(os.path.dirname(high_file()), 'drive-%s.lock' % hashlib.sha256(key.encode('utf-8', 'replace')).hexdigest()[:16])
    try:
        os.makedirs(os.path.dirname(name), exist_ok=True)
        f = open(name, 'a+b')
    except OSError:  # no folder of our own on this computer
        yield
        return
    with f:
        try:
            if os.name == 'nt':
                import msvcrt
                f.seek(0)
                msvcrt.locking(f.fileno(), msvcrt.LK_NBLCK, 1)
            else:
                import fcntl
                fcntl.flock(f, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError:
            raise Stop('The Stems of this drive are being made already, by another window of this program.')
        yield


def wanted(songs, lib, better=False, part=(1, 1), rows=None):
    """What there is to do: songs without Stems first, then (better) those whose Stems are not High ones of a computer. rows: only these of the library."""
    sizes = {}
    there, made = stems_there(lib, sizes=sizes)

    def is_high(key):
        # Keep existing High renders, including ones made before the optional radar hint.
        return there.get(key) == 'ours' and made.get(key) == (sizes.get(key), 'htdemucs_ft')

    mine = [s for s in songs if (rows is None or s.rows & rows) and int(hashlib.sha256(s.name.lower().encode()).hexdigest(), 16) % part[1] == part[0] - 1]
    none = [s for s in mine if s.name.lower() not in there]
    other = [s for s in mine if s.name.lower() in there and not is_high(s.name.lower())]
    return none, other if better else [], len(other)


# ---- the sound, as Engine has it

def sound(path):
    """The song (a path, or an open file that has a name) as Engine decodes it for its Stems: first the rate, then float32 arrays (2, n). Measured
    against the real 5.4.0 Engine: the same first sample, the same length and the same samples for WAV, AIFF, FLAC, ALAC, MP3 (any header), M4A and Ogg.
    FFmpeg does it alike, but for one thing: of an M4A or Ogg file Engine keeps the end that FFmpeg takes off. Mono, surround and rates above 96 kHz:
    Engine makes no Stems of them."""
    import numpy as np
    import av
    from av.codec.context import Flags2

    def gone():
        return isinstance(path, str) and not os.path.exists(path)
    try:
        try:
            box = av.open(path, metadata_errors='ignore', options=dict(ONLY))  # an older PyAV stops at a title it cannot read
        except TypeError:
            box = av.open(path, options=dict(ONLY))
    except (av.error.FFmpegError, OSError, ValueError) as e:
        if gone():
            raise
        if getattr(e, 'errno', 0) == errno.EINVAL:
            raise LeftOut('a kind of file that Engine or this program does not know')
        raise LeftOut('cannot be opened (%s)' % (getattr(e, 'strerror', '') or e))
    with box:
        tracks = box.streams.audio
        if len(tracks) != 1:
            raise LeftOut('no sound in it' if not tracks else 'more than one sound track')
        s, ctx = tracks[0], tracks[0].codec_context
        kinds = KINDS.get(box.format.name, ())
        codec = ctx.codec.canonical_name
        if not (codec.startswith('pcm_') if kinds is None else codec in kinds):
            raise LeftOut('a kind of file that Engine or this program does not know (%s)' % codec)
        if ctx.channels != 2:
            raise LeftOut('mono: Engine makes no Stems of it' if ctx.channels == 1 else '%d channels: Engine makes no Stems of it' % ctx.channels)
        if codec == 'aac' and 'HE' in (ctx.profile or ''):
            raise LeftOut('HE-AAC: not compared with Engine yet')
        rate, whole = ctx.sample_rate, codec in ('aac', 'vorbis')
        if rate not in RATES:
            raise LeftOut('%g kHz: Engine makes no Stems of it' % (rate / 1000))
        yield rate
        if whole:
            ctx.flags2 |= Flags2.skip_manual
        lead, got, some, bad = None, 0, [], ''
        packets = box.demux(s)
        while True:
            try:
                packet = next(packets, None)
                if packet is None:
                    break
                if whole and lead is None and packet.pts is not None:
                    lead = max(0, round(-packet.pts * packet.time_base * rate))  # the encoder's delay, as an edit list has it
                    if codec == 'aac' and s.start_time is not None:  # iTunes names it in a tag (iTunSMPB) instead: the first packet is at 0, the song begins later
                        lead = max(lead, round((s.start_time - packet.pts) * packet.time_base * rate))
                frames = packet.decode()
            except av.error.FFmpegError as e:
                if e.errno in (errno.EIO, errno.ENXIO, errno.ENODEV, errno.ENOENT) or gone():
                    raise OSError(e.errno, 'the drive is gone')
                bad = e.strerror or str(e)  # behind the last good sound (a tag, junk, a file cut off) it does no harm: Engine ends there too
                continue
            for f in frames:
                if bad:  # Engine steps over a damaged place in its own way: everything behind it would lie beside the song
                    raise LeftOut('damaged (%s); a unit can still make its Stems' % bad)
                if f.sample_rate != rate or f.layout.nb_channels != 2 or (codec == 'aac' and f.samples > 1024):
                    raise LeftOut('its sound changes in the middle, or it is HE-AAC: not compared with Engine')
                x = f.to_ndarray()
                if not f.format.is_planar:
                    x = x.reshape(-1, 2).T
                x = (x / {1: 128.0, 2: 32768.0, 4: 2147483648.0}[x.dtype.itemsize] - (x.dtype == np.uint8)) if x.dtype.kind in 'iu' else x
                x = np.asarray(x, np.float32)
                if lead:
                    cut = min(lead, x.shape[1])
                    x, lead = x[:, cut:], lead - cut
                some.append(x)
                got += x.shape[1]
                if got >= rate:
                    yield np.concatenate(some, axis=1)
                    got, some = 0, []
        if got:
            yield np.concatenate(some, axis=1)


# ---- the file, as Engine writes it, but not encrypted

def box(kind, *parts):
    b = b''.join(parts)
    return struct.pack('>I4s', 8 + len(b), kind) + b


def full(kind, flags, *parts):
    return box(kind, struct.pack('>I', flags), *parts)


def sound_config(rate):
    """The AudioSpecificConfig that Engine's encoder writes (FFmpeg 4.4, eight channels, octagonal), for this rate."""
    bits = ''.join('{:08b}'.format(b) for b in bytes.fromhex('1200050848002008c8200e4c61766335382e3133342e31303056e500'))
    r = '{:04b}'.format(RATES.index(rate))
    bits = bits[:5] + r + bits[9:22] + r + bits[26:]
    return bytes(int(bits[i:i + 8], 2) for i in range(0, len(bits), 8))


class VocalEnvelope:
    """Measure the separated vocals during rendering or offline analysis. One byte per eighth of a second, no PCM kept."""
    MAX_BINS = 2 * 3600 * 8

    def __init__(self, rate):
        self.rate, self.frames, self.start = rate, 0, 0
        self.vocal, self.total, self.levels = 0., 0., bytearray()
        self.valid = True

    def _emit(self):
        # Ignore both faint tails and leakage from the accompaniment. Ramp from -50 to -30 dBFS and 1% to 16% of
        # the sum of the four stems' energies. This is activity, not a judgement about a singer or the words.
        rms = (self.vocal / (2 * (self.frames - self.start))) ** .5
        share = self.vocal / self.total if self.total else 0.
        level = min(1., (rms - .00316) / .02846, (share - .01) / .15)
        self.levels.append(round(100 * max(0., level)))
        self.start, self.vocal, self.total = self.frames, 0., 0.

    def feed(self, y):
        if not self.valid:
            return
        try:
            import numpy as np
            if y.ndim != 3 or y.shape[:2] != (4, 2) or (self.frames + y.shape[2]) * 8 > self.MAX_BINS * self.rate:
                self.valid = False
                return
            while y.shape[2]:
                # Absolute boundaries: no drift at e.g. 44,100 Hz or across a separator's crossfades.
                end = (len(self.levels) + 1) * self.rate // 8
                part = y[:, :, :end - self.frames]
                power = np.einsum('ijk,ijk->i', part, part, dtype=np.float64)
                if not np.isfinite(power).all():
                    self.valid = False
                    return
                self.vocal += float(power[0])
                self.total += float(power.sum())
                self.frames += part.shape[2]
                y = y[:, :, part.shape[2]:]
                if self.frames == end:
                    self._emit()
        except Exception:
            self.valid = False  # an optional hint must never cost the DJ a playable file

    def finish(self, frames):
        if not self.valid or frames != self.frames:
            return b''
        if self.start < self.frames:
            self._emit()
        return bytes(self.levels)


def _radar_box(levels, ms, first, last, data):
    """The same small, packet-bound hint inside a new moov or beside an older file."""
    if not levels or len(levels) != (ms + 124) // 125 or len(levels) > VocalEnvelope.MAX_BINS or max(levels) > 100:
        return b''
    info = struct.pack('>8sII', b'EXVR0001', ms, len(levels))
    check = zlib.crc32(first + last + struct.pack('>I', data) + levels + info)
    return box(b'free', levels, info, struct.pack('>I', check))


class StemsFile:
    """The MP4 that Engine's own writer makes of a song's parts: one AAC track of eight channels, the encoder's delay in the edit list."""

    def __init__(self, f, rate, limit=None):
        self.f, self.rate, self.limit, self.sizes, self.data = f, rate, limit, [], 0
        self.first, self.last = b'', b''
        self.head = box(b'ftyp', b'isom', struct.pack('>I', 512), b'isomiso2mp41') + box(b'free')
        f.write(self.head + struct.pack('>I4s', 8, b'mdat'))

    def packet(self, aac):
        p = MARK + aac
        p += bytes(-len(p) % 16)
        if not self.data:
            self.first = p[:32]
        self.last = p[-32:]
        self.f.write(p)
        self.sizes.append(len(p))
        self.data += len(p)
        if self.limit and self.data > self.limit:
            raise LeftOut('too long for this computer')

    def finish(self, frames, levels=b''):
        n, rate = len(self.sizes), self.rate
        if not n or self.data >= 1 << 32:
            raise LeftOut('too short for Stems' if not n else 'too long for a Stems file')
        u = lambda *v: struct.pack('>%dI' % len(v), *v)
        ms, bits = (frames * 1000 + rate - 1) // rate, int(self.data * 8 * rate / (n * FRAME))
        turn = u(0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000)
        long = lambda tag, b: bytes([tag, 0x80, 0x80, 0x80, len(b)]) + b
        config = long(4, b'\x40\x15\0\0\0' + u(bits, bits) + long(5, sound_config(rate)))
        entry = box(b'mp4a', struct.pack('>6xH8xHHHHI', 1, 2, 16, 0, 0, (rate if rate < 65536 else 0) << 16), full(b'esds', 0, long(3, b'\0\1\0' + config + long(6, b'\2'))),
                    full(b'btrt', 0, u(bits, bits)))
        table = box(b'stbl', full(b'stsd', 0, u(1), entry), full(b'stts', 0, u(1, n, FRAME)), full(b'stsc', 0, u(1, 1, n, 1)),
                    full(b'stsz', 0, u(0, n), u(*self.sizes)), full(b'stco', 0, u(1, len(self.head) + 8)),
                    full(b'sgpd', 1 << 24, b'roll', struct.pack('>IIh', 2, 1, -1)), full(b'sbgp', 0, b'roll', u(1, n, 1)))
        media = box(b'mdia', full(b'mdhd', 0, u(0, 0, rate, n * FRAME), b'\x55\xc4\0\0'), full(b'hdlr', 0, u(0), b'soun', bytes(12), b'SoundHandler\0'),
                    box(b'minf', full(b'smhd', 0, u(0)), box(b'dinf', full(b'dref', 0, u(1), full(b'url ', 1))), table))
        track = box(b'trak', full(b'tkhd', 3, u(0, 0, 1, 0, ms), bytes(8), struct.pack('>HHHH', 0, 1, 0x100, 0), turn, u(0, 0)),
                    box(b'edts', full(b'elst', 0, u(1, ms, FRAME, 0x10000))), media)
        header = full(b'mvhd', 0, u(0, 0, 1000, ms, 0x10000), b'\1\0', bytes(10), turn, bytes(24), u(2))
        # An ignorable child of moov, not a new root or track. Keep all packet offsets and the edit list unchanged.
        # pkg/webui/performance_radar_file.go checks the clock, length and packet edges without decoding the sound.
        extra = _radar_box(levels, ms, self.first, self.last, self.data)
        if extra:
            tail = 8 + len(header) + len(track) + len(extra)
            if tail > 16 << 20 or (self.limit and len(self.head) + 8 + self.data + tail > self.limit):
                extra = b''
        self.f.write(box(b'moov', header, track, extra))
        self.f.seek(len(self.head))
        self.f.write(struct.pack('>I', 8 + self.data))


def to_the_drive(f):
    """Written, not only on its way. macOS keeps fsync's data in the drive's own memory."""
    f.flush()
    try:
        import fcntl
        fcntl.fcntl(f.fileno(), fcntl.F_FULLFSYNC)
    except (ImportError, AttributeError, OSError):
        os.fsync(f.fileno())


def folder_to_the_drive(d):
    if os.name != 'nt':
        fd = os.open(d, os.O_RDONLY)
        try:
            os.fsync(fd)
        except OSError:  # not every file system can
            pass
        finally:
            os.close(fd)


def place(lib, name, part, line, made='made.tsv'):
    """A finished file gets its name, and the list its line. A unit's own Stems of the song wait where a unit puts those of a song it makes again
    (stems_home.h): it deletes them when it has seen the new ones, and puts them back if there were none."""
    ours, own = os.path.join(lib, OURS), os.path.join(lib, 'Stems', name)
    if os.path.lexists(own):
        if os.path.getsize(own):
            os.makedirs(os.path.join(lib, OLD), exist_ok=True)
            os.replace(own, os.path.join(lib, OLD, name))
        else:  # what a unit leaves that was switched off while it wrote
            os.remove(own)
    os.replace(part, os.path.join(ours, name))
    try:
        os.remove(os.path.join(ours, '._' + name))  # macOS' second file on a FAT drive
    except OSError:
        pass
    with open(os.path.join(ours, made), 'a+b') as f:
        end = f.seek(0, os.SEEK_END)
        if end:
            f.seek(end - 1)
            line = ('' if f.read(1) == b'\n' else '\n') + line  # the last one was cut off
        f.write(line.encode())
        to_the_drive(f)
    folder_to_the_drive(ours)


# ---- optional offline radar for older files from this writer

def _radar_index(f):
    """Only the old, unannotated StemsFile layout. Never hand the input container or a URL to a demuxer."""
    bad = LeftOut('not a plain EngineX file made by this helper')
    head = f.read(44)
    if len(head) != 44 or head[40:] != b'mdat' or f.read(len(MARK)) != MARK:
        raise bad
    data = struct.unpack_from('>I', head, 36)[0] - 8
    length = f.seek(0, os.SEEK_END) - 44 - data
    if data < 64 or data % 16 or not 128 <= length <= 16 << 20:
        raise bad
    f.seek(44 + data)
    tail = f.read(length)
    if len(tail) != length:
        raise bad
    if tail[-20:-12] == b'EXVR0001':
        raise LeftOut('embedded analysis already present')
    # Take only a few candidate fields. Rebuilding the old index below checks every byte,
    # including one final trak, the PCE, edit, clock, packet offsets and sample tables.
    try:
        ms = struct.unpack_from('>I', tail, 32)[0]
        rate = struct.unpack_from('>I', tail, tail.index(b'mdhd') + 16)[0]
        at = tail.index(b'stsz') + 12
        n = struct.unpack_from('>I', tail, at)[0]
        frames = min(ms * rate // 1000, (n - 1) * FRAME)
        if rate not in RATES or not 0 < ms <= 125 * VocalEnvelope.MAX_BINS or n < 2 or frames <= (n - 2) * FRAME:
            raise bad
        sizes = struct.unpack_from('>%dI' % n, tail, at + 4)
    except (ValueError, struct.error):
        raise bad
    if sum(sizes) != data or any(not 32 <= s <= 8192 or s % 16 for s in sizes):
        raise bad
    old = StemsFile(io.BytesIO(), rate)
    old.sizes, old.data = sizes, data
    old.finish(frames)
    if old.f.getvalue() != head + tail:
        raise bad
    f.seek(44 + data - 32)
    last = f.read(32)
    f.seek(44)
    first = f.read(32)
    f.seek(44)
    return rate, frames, sizes, (ms, first, last, data)


def _radar_levels(f, rate, frames, sizes):
    """Read one marked AAC packet at a time. The first stereo pair is vocals, not a downmix."""
    import av
    decoder = av.CodecContext.create('aac', 'r')
    decoder.extradata = sound_config(rate)
    # _radar_index already verified the helper's fixed PCE byte for byte.
    # FFmpeg also calls that order '8 channels' when it cannot give it a
    # speaker mask. Preserve its native plane order; never map it to 7.1.
    layout = packed = None
    radar = VocalEnvelope(rate)
    for i, size in enumerate(sizes):
        packet = f.read(size)
        if len(packet) != size or not packet.startswith(MARK):
            raise LeftOut('incomplete or unmarked packet')
        decoded = decoder.decode(av.Packet(packet[len(MARK):]))
        if len(decoded) != 1:
            raise LeftOut('unexpected AAC packet')
        a = decoded[0]
        if (a.samples != FRAME or a.sample_rate != rate or len(a.layout.channels) != 8
                or a.layout.name not in ('octagonal', '8 channels') or getattr(a, 'is_corrupt', False)
                or (i and a.layout.name != layout)):
            raise LeftOut('unexpected AAC frame size, rate or channel layout (%d, %d, %s)' %
                          (a.samples, a.sample_rate, a.layout.name))
        if i == 0:  # The edit list skips one frame of AAC encoder delay.
            layout = a.layout.name
            packed = av.AudioResampler(format='flt', layout=layout, rate=rate)
            continue
        # Older PyAV cannot expose eight planar channels; convert to packed floats, never remix.
        out, = packed.resample(a)
        y = out.to_ndarray().reshape(FRAME, 8).T
        radar.feed(y.reshape(4, 2, FRAME)[:, :, :frames - radar.frames])
    return radar.finish(frames)


def _radar_stat(path, directory=False, optional=False):
    try:
        s = os.lstat(path)
    except FileNotFoundError:
        if optional:
            return None
        raise
    kind = stat.S_ISDIR if directory else stat.S_ISREG
    if not kind(s.st_mode) or (os.name == 'nt' and s.st_file_attributes & stat.FILE_ATTRIBUTE_REPARSE_POINT):
        raise LeftOut('not a regular file or directory')
    return s


def _radar_stamp(s):
    if s is None:
        return None
    # On Windows lstat and fstat may report creation time and change time
    # respectively as ctime for the very same file. Use the unambiguous
    # birth time when supplied; identity, byte count and mtime are mandatory.
    stamp = getattr(s, 'st_birthtime_ns', None) if os.name == 'nt' else s.st_ctime_ns
    return s.st_dev, s.st_ino, s.st_size, s.st_mtime_ns, stamp


@contextlib.contextmanager
def _radar_open(path, expected):
    def opener(name, flags):
        return os.open(name, flags | getattr(os, 'O_NOFOLLOW', 0) | getattr(os, 'O_NONBLOCK', 0))
    with open(path, 'rb', opener=opener) as f:
        if _radar_stamp(os.fstat(f.fileno())) != expected:
            raise LeftOut('file changed')
        yield f


def _radar_sidecar(path, check_folders):
    side = path + '.exvr'
    before = _radar_stamp(_radar_stat(path))
    existing = _radar_stamp(_radar_stat(side, optional=True))
    with _radar_open(path, before) as f:
        rate, frames, sizes, clock = _radar_index(f)
        if existing:
            with _radar_open(side, existing) as old:
                blob = old.read(VocalEnvelope.MAX_BINS + 29)
            if not 28 < len(blob) <= VocalEnvelope.MAX_BINS + 28 or blob[4:8] != b'free' or blob[-20:-12] != b'EXVR0001':
                raise LeftOut('unrecognized existing sidecar')
            if blob == _radar_box(blob[8:-20], *clock):
                return False
        try:
            levels = _radar_levels(f, rate, frames, sizes)
        except (ValueError, RuntimeError, AttributeError, TypeError, EOFError, OverflowError) as e:
            raise LeftOut('AAC decoding failed (%s)' % type(e).__name__) from e
    box_data = _radar_box(levels, *clock)
    if not box_data:
        raise LeftOut('incomplete analysis')
    check_folders()
    folder = os.path.dirname(path)
    if free(folder) < KEEP_FREE + len(box_data):
        raise Stop('Not enough space on the drive for more Vocal Radar data.')
    tmp = tempfile.NamedTemporaryFile(dir=folder, prefix='.radar-', delete=False)
    try:
        with tmp:
            tmp.write(box_data)
            to_the_drive(tmp)
            written = os.fstat(tmp.fileno())
        check_folders()
        if not os.path.samestat(written, _radar_stat(tmp.name)):
            raise LeftOut('temporary file changed')
        if _radar_stamp(_radar_stat(path)) != before or _radar_stamp(_radar_stat(side, optional=True)) != existing:
            raise LeftOut('file changed')
        os.replace(tmp.name, side)
    except BaseException:
        with contextlib.suppress(FileNotFoundError):
            os.unlink(tmp.name)
        raise
    folder_to_the_drive(folder)
    return True


def radar_drive(drive):
    """Read only our files. Do not open any song, receipt, library database or native Stems file."""
    from collections import Counter
    drive = os.path.abspath(drive)
    _radar_stat(drive, directory=True)
    for lib in (os.path.join(drive, 'Engine Library'), drive):
        try:
            _radar_stat(lib, directory=True)
            _radar_stat(os.path.join(lib, 'Database2'), directory=True)
            _radar_stat(os.path.join(lib, 'Database2', 'm.db'))
            break
        except FileNotFoundError:
            continue
    else:
        raise Stop('No Engine library on this drive.')
    ours, native = os.path.join(lib, OURS), os.path.join(lib, 'Stems')
    roots = [drive, lib, os.path.dirname(ours), ours]
    dirs = [_radar_stat(d, directory=True) for d in roots]

    def native_stamp():
        return _radar_stamp(_radar_stat(native, directory=True, optional=True))

    def check_folders():
        if not all(os.path.samestat(s, _radar_stat(d, directory=True)) for s, d in zip(dirs, roots)) or native_stamp() != unit:
            raise Stop('Drive or native Stems changed. Eject the drive and try again.')

    with alone(lib):
        unit = native_stamp()
        skip = {n.lower() for n in os.listdir(native)} if unit else set()
        names = {}
        for name in os.listdir(ours):
            if re.fullmatch(r'[1-9][0-9]{0,18} [0-9A-Za-z_-]+\.stems', name):
                if name.lower() in names:
                    skip.add(name.lower())  # two different files under a single name
                names[name.lower()] = name
        made, skipped = 0, Counter()
        for key, name in sorted(names.items()):
            if key in skip:
                skipped['native render or ambiguous name'] += 1
                continue
            check_folders()
            try:
                if _radar_sidecar(os.path.join(ours, name), check_folders):
                    made += 1
                else:
                    skipped['sidecar already current'] += 1
            except LeftOut as e:
                skipped[str(e)] += 1
        for reason, n in skipped.most_common():
            say('  %d skipped: %s.' % (n, reason))
        return made


# ---- the work

class Maker:
    """The separation and the encoder of worker.py and engine_aac.py, the same that units get over the network, with the model loaded once."""

    def __init__(self, high):
        self.model = 'htdemucs_ft' if high else 'htdemucs'
        os.environ['STEMS_DEMUCS_MODEL'] = self.model
        import worker
        self.worker, self.separate = worker, worker.load_demucs()
        self.model = getattr(worker.load_demucs, 'model', self.model)

    def make(self, path, out, tell=lambda seconds: None, limit=None):
        """The Stems of one song, written to the open file out. Returns its seconds; samples is how many it has, and their rate."""
        from engine_aac import EngineEncoder
        chunks = sound(path)
        rate = next(chunks)
        file, encoder = StemsFile(out, rate, limit), EngineEncoder(rate, 2)
        radar = VocalEnvelope(rate)
        parts = self.worker.DemucsSeparator(2, rate, separate=self.separate)
        jobs, wrong = queue.Queue(maxsize=2), []

        def packets(messages):
            for m in messages:
                if m[:1] == b'P':
                    file.packet(m[-struct.unpack_from('<I', m, 4)[0]:])

        def encode():  # beside the separation, as for a unit
            while True:
                y = jobs.get()
                if y is None:
                    return
                if not wrong:
                    try:
                        radar.feed(y)
                        packets(encoder.encode(y))
                    except BaseException as e:
                        wrong.append(e)
        helper = threading.Thread(target=encode, daemon=True)
        helper.start()
        frames = 0
        try:
            for x in chunks:
                frames += x.shape[1]
                y = parts.feed(x)
                if y.shape[-1]:
                    jobs.put(y)
                    tell(parts.returned / rate)
                if wrong:
                    break
            if not wrong:
                y = parts.drain()
                if y.shape[-1]:
                    jobs.put(y)
        finally:
            jobs.put(None)
            helper.join()
        if wrong:
            raise wrong[0]
        packets(encoder.finish())
        if encoder.frames != frames or parts.returned != frames:
            raise RuntimeError('%d of %d samples came back' % (encoder.frames, frames))
        file.finish(frames, radar.finish(frames))
        self.samples = frames, rate
        return frames / rate


def awake():
    """The computer does not go to sleep by itself while this runs (as internal/stemsd/awake*.go)."""
    try:
        if os.name == 'nt':
            import ctypes
            ctypes.windll.kernel32.SetThreadExecutionState(0x80000001)
        elif sys.platform == 'darwin':
            subprocess.Popen(['/usr/bin/caffeinate', '-i', '-w', str(os.getpid())])
        else:  # it ends with us: we hold its input
            return subprocess.Popen(['systemd-inhibit', '--what=idle:sleep', '--who=EngineX Stems', '--why=Stems are made for a drive', '--mode=block', 'cat'],
                                    stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
    except (OSError, AttributeError):
        pass


def clock(seconds):
    m = int(seconds / 60 + 0.5)
    return 'about %d h %02d min' % (m // 60, m % 60) if m >= 60 else 'about %d min' % m if m else 'less than a minute'


def count(n, what='song'):
    return '%d %s%s' % (n, what, '' if n == 1 else 's')


def say(*words):
    print(*words, flush=True)


def run(drive, high, better=False, part=(1, 1), maker=None, playlists=()):
    """Makes what is wanted. Returns (made, {reason: [title]})."""
    lib = library_of(drive)
    if not lib:
        raise Stop(no_library(drive))
    with alone(lib):
        return make_all(lib, high, better, part, maker, playlists)


HOW_TO_HIGH = 'Start the helper once with --high-quality (-HighQuality on Windows).'


def make_all(lib, high, better, part, maker, playlists=()):
    songs, uuid = songs_of(lib)
    some, rows = rows_in(lib, playlists) if playlists else ([], None)
    if better and not high:
        raise Stop('Better Stems need the High quality on this computer. ' + HOW_TO_HIGH)
    none, other, _ = wanted(songs, lib, better, part, rows)
    todo = none + other
    ours = our_folder(lib)
    if not todo:
        return 0, {}
    try:
        os.makedirs(ours, exist_ok=True)
        for n in os.listdir(ours):  # left by a computer that was switched off
            if n.endswith('.stems.part'):
                os.remove(os.path.join(ours, n))
        with open(os.path.join(ours, 'made.part'), 'wb'):
            pass
        os.remove(os.path.join(ours, 'made.part'))
    except OSError as e:
        raise Stop('This computer cannot write to the drive (%s). A Mac cannot write to NTFS; a card may be locked.' % (e.strerror or e))
    if some:
        say('Only the songs of %s: %s.' % (count(len(some), 'playlist'), '; '.join(x.path for x in some)))
    say('%s of %d without Stems%s.' % (count(len(none)), counter(songs)(rows) if some else len(songs), ', %d with others that become High ones' % len(other) if other else '') +
        (' This is part %d of %d.' % part if part[1] > 1 else ''))
    say('Quality: %s. Stop with Ctrl+C whenever you like: what is finished stays, and the next start goes on from there.' % ('High' if high else 'Standard'))
    maker = maker or Maker(high)
    list_name = 'made.tsv' if part[1] == 1 else 'made-%dof%d.tsv' % part
    made, left_out, in_a_row, live = 0, {}, 0, sys.stdout.isatty()
    spent = heard = 0.0
    known = [s.seconds for s in todo if s.seconds > 0]
    usual = sum(known) / len(known) if known else 240.0
    left = sum(s.seconds or usual for s in todo)
    for i, s in enumerate(todo, 1):
        song = '[%d of %d] %s' % (i, len(todo), s.title)
        file, tmp, began = None, os.path.join(ours, s.name + '.part'), time.monotonic()

        def tell(done):
            if live:
                sys.stdout.write('\r%s: %d %%  ' % (song[:90], min(99, 100 * done / max(s.seconds, done, 1))))
                sys.stdout.flush()
        try:
            if s.path is None:
                raise LeftOut('two songs of the library have the same number')
            file = on_drive(lib, s.path)
            if not file:
                still_there(lib, uuid)
                raise LeftOut('its file is not on the drive')
            room(ours, (s.seconds or usual) * BYTES_PER_SECOND, made)
            stamp = os.stat(file)
            with open(tmp, 'wb') as f:
                seconds = maker.make(file, f, tell)
                to_the_drive(f)
                size = f.seek(0, os.SEEK_END)
            now = os.stat(file)
            if (now.st_size, now.st_mtime) != (stamp.st_size, stamp.st_mtime):
                raise LeftOut('its file changed meanwhile')
            still_there(lib, uuid)
            place(lib, s.name, tmp, '%d\t%d\thtdemucs\t%s\t%s\n' % (time.time(), size, maker.model, s.name), list_name)
        except (Exception, KeyboardInterrupt) as e:  # one song's trouble is not the next one's
            try:
                os.remove(tmp)
            except OSError:
                pass
            if live:
                say()
            if isinstance(e, KeyboardInterrupt):
                raise Stop('Stopped. %s made, %d left. Start this again and it goes on from there.' % (count(made), len(todo) - i + 1))
            if isinstance(e, Stop):
                raise
            if isinstance(e, OSError):
                still_there(lib, uuid, made)
                if e.errno == errno.ENOSPC:
                    raise Stop('The drive is full. %s made; make room and start this again.' % count(made))
            in_a_row = 0 if isinstance(e, LeftOut) else in_a_row + 1
            why = str(e) if isinstance(e, LeftOut) else 'it did not work: %s' % ((str(e).splitlines() or [''])[0] or type(e).__name__)
            left_out.setdefault(why, []).append(s.title)
            left -= s.seconds or usual
            say('%s: left out, %s' % (song, why))
            if in_a_row == 3:
                raise Stop('Three songs in a row did not work, so this stops here. %s made. The last reason: %s' % (count(made), why))
            continue
        made, in_a_row = made + 1, 0
        took = time.monotonic() - began
        spent, heard, left = spent + took, heard + seconds, left - (s.seconds or usual)
        rest = '' if i == len(todo) else ', %s left' % clock(left * spent / max(heard, 1))
        say('%s%s: %d s%s%s' % ('\r' if live else '', song, took, rest, '      ' if live else ''))
    return made, left_out


def free(d):
    import shutil
    return shutil.disk_usage(d).free


def room(d, size, made):
    left = free(d)
    if left < KEEP_FREE + size:
        raise Stop('There is no room for the next song: %d MB are free on the drive, and %d MB of them stay free for the library. %s made; make room and '
                   'start this again.' % (left >> 20, KEEP_FREE >> 20, count(made)))


# ---- songs of the units in the network (#548)

class Stopped(Exception):
    """Nobody waits for this song any more."""


class Songs:
    """--songs: enginex-stemsd has the Stems of songs made here that units in the network send. It writes to stdin and reads from stdout:

      in   {"song": 7, "size": 9000000, "kind": "mp3", "high": true, "limit": 268435456} and the song's file behind the line
           {"hold": true}, {"hold": false}   somebody else needs the model for a moment: wait after this window, and go on
           {"stop": 7}                       nobody waits for that song any more
      out  {"song": 7, "at": 12.3}           so many seconds of it are separated
           {"held": true}, {"held": false}
           {"song": 7, "size": 7000000, "frames": 9261000, "rate": 44100, "model": "htdemucs", "sha256": "..."} and the finished Stems file behind
                                          the line; sha256 is that of the song's file as it was decoded
           {"song": 7, "no": "left_out", "why": "mono: ..."}   nobody can make this one this way; "failed": this computer could not; "stopped"

    The song and its Stems are kept in memory; none of it is written to this computer's disk. The model stays loaded from one song to the next. When
    stdin ends the program ends, in the middle of a song too."""

    def __init__(self, source, out, maker=None):
        self.source, self.out, self.maker = source, out, maker or Maker
        self.model = self.high = None
        self.todo, self.said = queue.Queue(), threading.Lock()
        self.word, self.hold, self.stopped = threading.Condition(), False, set()

    def say(self, _file=b'', **line):
        with self.said:
            self.out.write(json.dumps(line).encode() + b'\n')
            if len(_file):
                self.out.write(_file)
            self.out.flush()

    def read(self):
        """Beside the work: a word that comes in the middle of a song is heard."""
        try:
            while True:
                line = self.source.readline(4096)
                if not line.endswith(b'\n'):
                    break
                v = json.loads(line)
                if 'song' in v:
                    data = self.source.read(v['size'])
                    if len(data) != v['size']:
                        break
                    self.todo.put((v, data))
                    del data
                    continue
                with self.word:
                    if 'stop' in v:
                        self.stopped.add(v['stop'])
                    else:
                        self.hold = bool(v['hold'])
                    self.word.notify_all()
        finally:
            self.todo.put(None)
            self.ended()

    def ended(self):
        os._exit(0)

    def make(self, v, data):
        n = v['song']

        def tell(seconds):
            with self.word:
                if self.hold and n not in self.stopped:
                    self.say(held=True)
                    self.word.wait_for(lambda: not self.hold or n in self.stopped)
                    self.say(held=False)
                if n in self.stopped:
                    raise Stopped
            self.say(song=n, at=round(seconds, 1))
        tell(0)
        if self.model is None or self.high != bool(v.get('high')):
            self.model = None  # one model at a time: the other one's memory goes first
            self.model, self.high = self.maker(bool(v.get('high'))), bool(v.get('high'))
        song, out = io.BytesIO(data), io.BytesIO()
        song.name = 'song.' + ''.join(c for c in str(v.get('kind', '')) if c.isalnum())[:5]
        self.model.make(song, out, tell, limit=v.get('limit'))
        (frames, rate), file = self.model.samples, out.getbuffer()
        self.say(file, song=n, size=len(file), frames=frames, rate=rate, model=self.model.model, sha256=hashlib.sha256(song.getbuffer()).hexdigest())
        print('Stems for a unit: %d s of music in %s' % (frames / rate, 'High' if self.high else 'Standard'), file=sys.stderr, flush=True)

    def serve(self):
        threading.Thread(target=self.read, daemon=True).start()
        while True:
            job = self.todo.get()
            if job is None:
                return
            n = job[0]['song']
            try:
                self.make(*job)
            except Stopped:
                self.say(song=n, no='stopped')
            except LeftOut as e:
                self.say(song=n, no='left_out', why=str(e)[:200])
            except Exception as e:
                why = (str(e).splitlines() or [''])[0] or type(e).__name__
                print('Stems for a unit did not work: %s' % why, file=sys.stderr, flush=True)
                self.model = None  # whatever it was: the next song begins anew
                self.say(song=n, no='failed', why=why[:200])
            self.stopped.discard(n)
            job = None


def able():
    """Can this computer make whole Stems files? None, or why not."""
    import worker
    if worker.available_engine() is None:
        return 'The model is not installed on this computer.'
    try:
        from engine_aac import EngineEncoder
        EngineEncoder(44100, 2)
    except RuntimeError as e:
        return 'This computer cannot write Stems files (%s).' % e
    return None


def serve_songs():
    """What libraries print must not get between the lines: stdout is ours alone, theirs goes where the errors go."""
    out = os.fdopen(os.dup(1), 'wb')
    os.dup2(2, 1)
    sys.stdout = sys.stderr
    Songs(sys.stdin.buffer, out).serve()


def still_there(lib, uuid, made=None):
    """Is this still the drive we began with? Another one may lie at the same place meanwhile."""
    try:
        with contextlib.closing(open_library(lib)) as db:
            now = number_of(db)
    except sqlite3.Error:  # Engine DJ writes to it at this moment: that does not touch our files
        now = uuid if os.path.isfile(os.path.join(lib, 'Database2', 'm.db')) else None
    if now == uuid:
        return
    raise Stop('The drive is gone.%s Plug it in and start this again: it goes on from there.' %
               ('' if made is None else ' %s made.' % count(made)))


def no_library(drive):
    if not os.path.isdir(drive):
        return 'There is no drive at %s.' % drive
    if os.path.isdir(os.path.join(drive, 'PIONEER')):
        return 'This rekordbox drive has no Engine library yet. Put it into the unit once: EngineX makes one there. Then start this again.'
    return 'There is no Engine library on %s. Put the drive into the unit once, or export to it with Engine DJ.' % drive


def join(drive, other):
    """Copies the Stems that a second drive with the same library has and this one lacks: two computers have shared the songs (--part)."""
    lib, src = library_of(drive), library_of(other)
    if not lib or not src:
        raise Stop(no_library(other if lib else drive))
    with alone(lib):
        return join_all(lib, src)


def join_all(lib, src):
    import shutil
    uuid = songs_of(lib)[1]
    if songs_of(src)[1] != uuid:
        raise Stop('These drives have two different libraries: the Stems of one do not fit the other.')
    there, _ = stems_there(lib)
    theirs, made = stems_there(src)
    ours, n = our_folder(lib), 0
    os.makedirs(ours, exist_ok=True)
    for name in sorted(os.listdir(os.path.join(src, OURS)) if os.path.isdir(os.path.join(src, OURS)) else ()):  # as they are written there: a drive may tell a from A
        low = name.lower()
        if theirs.get(low) != 'ours' or low in there or not low.endswith('.stems') or name[:1] == '.':
            continue
        tmp, size = os.path.join(ours, name + '.part'), os.path.getsize(os.path.join(src, OURS, name))
        room(ours, size, n)
        try:
            with open(os.path.join(src, OURS, name), 'rb') as a, open(tmp, 'wb') as b:
                shutil.copyfileobj(a, b, 1 << 20)
                to_the_drive(b)
        except OSError:
            if os.path.exists(tmp):
                os.remove(tmp)
            raise
        model = made[low][1] if made.get(low, (0,))[0] == size else 'htdemucs'
        place(lib, name, tmp, '%d\t%d\thtdemucs\t%s\t%s\n' % (time.time(), size, model, name))
        there[low], n = 'ours', n + 1
    return n


# ---- the question of the launcher

def answer(seconds):
    """One line from the keyboard, or None when nobody is there."""
    if os.name == 'nt':
        import msvcrt
        line, end = '', time.monotonic() + seconds
        while time.monotonic() < end:
            if not msvcrt.kbhit():
                time.sleep(0.05)
                continue
            c = msvcrt.getwche()
            if c in '\r\n':
                print(file=sys.stderr)
                return line
            if c == '\x03':
                raise KeyboardInterrupt
            line, end = line[:-1] if c == '\b' else line + c, time.monotonic() + seconds
        return None
    line, end = b'', time.monotonic() + seconds
    while select.select([sys.stdin], [], [], max(0.0, end - time.monotonic()))[0]:
        c = os.read(sys.stdin.fileno(), 1)  # not readline: it would keep the next answer for itself when somebody types ahead
        if c in (b'', b'\n'):
            return line.decode(errors='replace')
        line += c
    return None


def high_file():
    """Remembers that High is installed here: to ask the model itself takes many seconds, too long for a question."""
    return os.path.join(os.environ.get('ENGINEX_STEMS_HOME') or os.path.join(os.path.expanduser('~'), '.enginex-stems'), 'high.ok')


def numbers(text, most):
    """[1, 3, 4, 5] of "1, 3-5", or None where it is anything else."""
    out = {}
    for x in re.split(r'[\s,;]+', re.sub(r'\s*-\s*', '-', text.strip())):
        m = re.fullmatch(r'(\d{1,6})(?:-(\d{1,6}))?', x)
        if not m or not 1 <= int(m[1]) <= int(m[2] or m[1]) <= most:
            return None
        out.update(dict.fromkeys(range(int(m[1]), int(m[2] or m[1]) + 1)))
    return list(out)


def which(lib, todo, wait):
    """All songs of the drive, or only some playlists? Returns the playlists' numbers in the library; none: all songs."""
    err = lambda *w, **k: print(*w, file=sys.stderr, flush=True, **k)
    have = counter(todo)
    lists = [(x, have(x.rows)) for x in playlists_of(lib)]
    lists = [x for x in lists if x[1]]
    if not lists:
        return []
    a = choose('\nWhich songs?\n  [1] All of them: %s\n  [2] Only some playlists' % count(len(todo)), 2, wait)
    if a != 2:
        err('' if a else '\nNo answer: all songs.')
        return []
    same = lambda x: unicodedata.normalize('NFC', x).casefold()
    shown, told = range(len(lists)), set()
    while True:
        err('')
        for i in shown:
            err('  [%d] %s: %s' % (i + 1, lists[i][0].path, count(lists[i][1])))
        err('Type the numbers, for example 1,3-5. A part of a name shows only the playlists with that name. Enter alone takes all songs.\nPlaylists: ', end='')
        a = answer(24 * 3600.0)
        if a is None or not a.strip():
            return []
        got = numbers(a, len(lists))
        called = [i for i, (x, _) in enumerate(lists) if same(a.strip()) in (same(x.path), same(x.path.rpartition(' / ')[2])) and i + 1 not in (got or ())]
        if got and called and a.strip() not in told:  # a list called "3", and the third one of these
            told.add(a.strip())
            err('A playlist is called "%s", and that is a number here, too. Type the number in front of the one you mean.' % a.strip())
            shown = sorted({i - 1 for i in got} | set(called))
            continue
        if got:
            rows = set().union(*(lists[i - 1][0].rows for i in got))
            err('%s: %s.' % ('; '.join(lists[i - 1][0].path for i in got), count(have(rows))))
            return [lists[i - 1][0].id for i in got]
        shown = [i for i, (x, _) in enumerate(lists) if same(a.strip()) in same(x.path)]
        if not shown:
            err('No playlist is called that.')
            shown = range(len(lists))


def choose(question, most, wait):
    """One of the numbers 1 to most; Enter alone is 1; None when nobody answers."""
    err = lambda *w, **k: print(*w, file=sys.stderr, flush=True, **k)
    err(question)
    while True:
        err('Choose [1]: ', end='')
        a = answer(wait)
        if a is None:
            return None
        a = a.strip() or '1'
        if a.isdecimal() and 1 <= int(a) <= most:
            return int(a)
        err('Type a number from 1 to %d.' % most)


def offer(wait=60.0, drive_only=False):
    """A drive is plugged in: its Stems now, or the units in the network as always? Prints the arguments for this program, or nothing."""
    err = lambda *w, **k: print(*w, file=sys.stderr, flush=True, **k)
    ways, high, ready, failed = [], os.path.exists(high_file()), [], []
    for d in drives():
        try:
            lib = library_of(d)
            if not lib:
                continue
            songs, _ = songs_of(lib)
            none, others, other = wanted(songs, lib, better=high)
        except (Stop, OSError) as why:
            failed.append('%s: %s' % (drive_name(d), why))
            continue
        if none:
            ways.append(('Make Stems for the drive "%s" here, without a unit: %s without Stems' % (drive_name(d), count(len(none))), ['--drive', d], lib, none))
        if other and high:
            ways.append(('Make better Stems (High) for the drive "%s": %s%s with other Stems' % (drive_name(d), '%d without and ' % len(none) if none else '',
                                                                                             count(other)), ['--drive', d, '--better'], lib, none + others))
        if not none and not (other and high):
            ready.append((drive_name(d), len(songs)))
    if not ways:
        if drive_only:
            for line in failed:
                err(line)
            for name, total in ready:
                err('Every song on "%s" already has Stems (%s).' % (name, count(total)) if total else '"%s" has an Engine library with no songs.' % name)
            if not failed and not ready:
                err('No SD card or USB drive with an Engine library was found.')
        return
    prompt = '\nA drive with an Engine library is plugged into this computer.\n' + ''.join('  [%d] %s\n' % (i, way[0]) for i, way in enumerate(ways, 1))
    if not drive_only:
        prompt += '  [%d] Help the units in the network, as always' % (len(ways) + 1)
    a = choose(prompt.rstrip('\n'), len(ways) if drive_only else len(ways) + 1, wait)
    if a is None:
        err('\nNo answer: nothing was started.' if drive_only else '\nNo answer: helping the units in the network.')
    elif a <= len(ways):
        _, words, lib, todo = ways[a - 1]
        some = which(lib, todo, wait)
        print('\n'.join(words + (['--playlists', ','.join(map(str, some))] if some else [])))


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument('--drive', help='the drive (or the folder that holds "Engine Library")')
    p.add_argument('--radar', action='store_true', help='add Vocal Radar for older EngineX renders, without re-rendering or altering them')
    p.add_argument('--better', action='store_true', help='also make High Stems for songs that have other ones')
    p.add_argument('--quality', choices=('high', 'standard'), help='default: High when it is installed on this computer')
    p.add_argument('--part', default='1/1', metavar='N/OF', help='only this share of the songs, e.g. 1/2')
    p.add_argument('--playlists', metavar='NUMBERS', help='only the songs of these playlists and of those below them, e.g. 12,15 (--list says the numbers)')
    p.add_argument('--join', metavar='DRIVE', help='copy the Stems that this other drive with the same library has')
    p.add_argument('--list', action='store_true', help='say what there is to do, and make nothing')
    p.add_argument('--offer', action='store_true', help=argparse.SUPPRESS)
    p.add_argument('--drive-only', action='store_true', help=argparse.SUPPRESS)
    p.add_argument('--songs', action='store_true', help=argparse.SUPPRESS)
    p.add_argument('--songs-check', action='store_true', help=argparse.SUPPRESS)
    a = p.parse_args(argv)
    for f in (sys.stdout, sys.stderr):
        if hasattr(f, 'reconfigure'):
            f.reconfigure(errors='replace')  # a title that this console has no letters for
    if a.radar:
        if not a.drive or any((a.better, a.quality, a.playlists, a.part != '1/1', a.join, a.list,
                               a.offer, a.drive_only, a.songs, a.songs_check)):
            p.error('--radar needs --drive and cannot be combined with other operations')
        try:
            import av, numpy  # noqa: F401  (do not start a model, a worker or an installer)
        except ImportError:
            say('Vocal Radar needs PyAV and NumPy on this computer.')
            return 1
        try:
            made = radar_drive(a.drive)
            say('Vocal Radar: %d sidecar(s) written. Original files unchanged.' % made)
            return 0
        except (Stop, LeftOut, OSError) as e:
            say(e)
            return 1
        except KeyboardInterrupt:
            say('Stopped.')
            return 130
    if a.offer:
        try:
            offer(drive_only=True) if a.drive_only else offer()
        except KeyboardInterrupt:  # the launcher ends with us: nobody who stopped it wants a helper for the network instead
            print('\nStopped.', file=sys.stderr)
            return 130
        return 0
    if a.songs or a.songs_check:
        sys.path.insert(0, HERE)
        why = able()
        if why:
            print(why, file=sys.stderr)
            return 1
        if a.songs:
            serve_songs()
        return 0
    try:
        n, _, of = a.part.partition('/')
        part = (int(n), int(of))
        if not 1 <= part[0] <= part[1] <= 64:
            raise ValueError
    except ValueError:
        p.error('--part: a share like 1/2')
    playlists = [x for x in re.split(r'[\s,;]+', a.playlists or '') if x]
    if a.playlists is not None and not (playlists and all(x.isdecimal() for x in playlists)):
        p.error('--playlists: numbers like 12,15; --list says them')
    playlists = list(dict.fromkeys(map(int, playlists)))
    if not a.drive:
        there = drives()
        if len(there) != 1:
            p.error('name the drive with --drive%s' % (': ' + ', '.join(there) if there else '; there is none with an Engine library'))
        a.drive = there[0]
    if a.better and a.quality == 'standard':
        p.error('--better makes High Stems, it does not go with --quality standard')
    try:
        if a.join:
            say('Copied: %s.' % count(join(a.drive, a.join), 'Stems file'))
            return 0
        if a.list:
            lib = library_of(a.drive)
            if not lib:
                raise Stop(no_library(a.drive))
            songs, _ = songs_of(lib)
            none, _, other = wanted(songs, lib, part=part, rows=rows_in(lib, playlists)[1] if playlists else None)
            lists, have, lack = [] if playlists else playlists_of(lib), counter(songs), counter(none)
            say('%s: %s%s, %d without Stems, %d with Stems that a unit or Engine DJ made, or in Standard quality.' % (
                drive_name(a.drive), count(have(rows_in(lib, playlists)[1]) if playlists else len(songs)), ' in these playlists' if playlists else '', len(none), other))
            if lists:
                say('Playlists, with the numbers for --playlists:')
            for x in lists:
                say('%7d  %s: %s, %d without Stems' % (x.id, x.path, count(have(x.rows)), lack(x.rows)))
            return 0
        signal.signal(signal.SIGTERM, lambda *_: (_ for _ in ()).throw(KeyboardInterrupt()))
        sys.path.insert(0, HERE)
        why = able()
        if why:
            raise Stop(why + ' Start this with run-home-worker, it installs what is needed.')
        can, why = ask_worker() if a.quality != 'standard' else (['standard'], '')
        high = 'high' in can
        if (a.quality == 'high' or a.better) and not high:
            raise Stop('This computer cannot make High Stems now. ' + (why if '--high-quality' in why else (why + '. ' if why else '') + HOW_TO_HIGH))
        if high:
            with contextlib.suppress(OSError):
                open(high_file(), 'w').close()
        held = awake()  # noqa: F841  (kept until the end)
        made, left_out = run(a.drive, high, a.better, part, playlists=playlists)
    except Stop as e:
        say(e)
        return 1
    except KeyboardInterrupt:
        say('Stopped.')
        return 1
    say()
    say('Ready: %s made.' % count(made) if made or left_out else 'Nothing to do: every song %s has Stems.' % ('in these playlists' if playlists else 'on this drive'))
    if left_out:
        say('Left out: %s' % count(sum(map(len, left_out.values()))))
        for why, titles in sorted(left_out.items(), key=lambda x: -len(x[1])):
            say('  %s:' % why)
            for t in titles:
                say('    %s' % t)
    if made:
        say('Eject the drive before you unplug it. These Stems play on units with the EngineX version of this helper, or a newer one.')
    return 0


def ask_worker():
    """The qualities this computer can make now, and why High is not one of them. Asked in a process of its own, with the words of enginex-stemsd: without
    --backend the worker speaks of its lightest way of taking a song apart, which has one quality only, so no drive ever got High ones (#576)."""
    r = subprocess.run([sys.executable, os.path.join(HERE, 'worker.py'), '--backend', 'demucs', '--print-qualities'], capture_output=True, text=True)
    can = (r.stdout.split() or [''])[-1].split(',')
    return can, '' if 'high' in can else (r.stderr.strip().splitlines() or [''])[-1].strip()


if __name__ == '__main__':
    sys.exit(main())
