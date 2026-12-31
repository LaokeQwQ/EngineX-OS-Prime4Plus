"""#576: Stems for a drive that is plugged into the computer (drive_stems.py). The model is a stand-in; the library, the drive and the files are real."""
import contextlib
import errno
import hashlib
import io
import json
import os
from pathlib import Path
import queue
import sqlite3
import struct
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock
import wave

import numpy as np

import drive_stems as d
import worker

try:
    import av
    import engine_aac
    engine_aac.EngineEncoder(44100, 2)
    HAVE_AV = True
except (ImportError, RuntimeError):
    HAVE_AV = False

UUID = '11111111-aaaa-bbbb-cccc-222222222222'
DESK = '99999999-aaaa-bbbb-cccc-000000000000'
SCHEMA = '''CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT);
CREATE TABLE Track (id INTEGER PRIMARY KEY, length INTEGER, path TEXT, filename TEXT, title TEXT, artist TEXT, streamingSource TEXT, uri TEXT, dateAdded INTEGER,
                    originDatabaseUuid TEXT, originTrackId INTEGER);'''

LISTS = '''CREATE TABLE Playlist (id INTEGER PRIMARY KEY, title TEXT, parentListId INTEGER, isPersisted BOOLEAN, nextListId INTEGER);
CREATE TABLE PlaylistEntity (id INTEGER PRIMARY KEY, listId INTEGER, trackId INTEGER, databaseUuid TEXT, nextEntityId INTEGER);'''


def music(seconds, rate=44100, seed=1):
    t = np.arange(int(seconds * rate)) / rate
    g = np.random.default_rng(seed)
    x = 0.3 * np.sin(2 * np.pi * 220 * t) + 0.05 * g.standard_normal(len(t))
    return np.stack([x, 0.5 * x + 0.1 * np.sin(2 * np.pi * 331 * t)]).astype(np.float32)


def wav(path, seconds=3.0, rate=44100, channels=2, seed=1):
    x = (music(seconds, rate, seed)[:channels] * 32767).astype('<i2')
    with wave.open(str(path), 'wb') as w:
        w.setnchannels(channels)
        w.setsampwidth(2)
        w.setframerate(rate)
        w.writeframes(x.T.tobytes())
    return x


def quarters(x, rate):
    return np.repeat(x[None] * np.float32(0.25), 4, axis=0)


class FakeMaker(d.Maker):
    """The real decoder, windows, encoder and file, with a model that gives each part a quarter of the song."""

    def __init__(self, model='htdemucs_ft', separate=quarters):
        self.model, self.worker, self.separate = model, worker, separate


class PlainMaker:
    """Without PyAV: only what lands on the drive."""
    model = 'htdemucs'

    def __init__(self, act=None):
        self.act, self.made = act, []

    def make(self, path, out, tell=lambda seconds: None):
        out.write(b'half')
        if self.act:
            self.act(path, out)
        out.write(b' and whole')
        self.made.append(os.path.basename(path))
        return 3.0


class Drive(unittest.TestCase):
    def setUp(self):
        t = tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        home = mock.patch.dict(os.environ, ENGINEX_STEMS_HOME=str(Path(t.name) / 'home'))
        home.start()
        self.addCleanup(home.stop)
        self.root = Path(t.name) / 'STICK'
        self.lib = self.root / 'Engine Library'
        (self.lib / 'Database2').mkdir(parents=True)
        (self.root / 'music').mkdir()
        self.db = sqlite3.connect(self.lib / 'Database2' / 'm.db')
        self.addCleanup(self.db.close)
        self.db.executescript(SCHEMA)
        self.db.execute('INSERT INTO Information VALUES (1, ?)', (UUID.upper(),))
        self.said = io.StringIO()

    def song(self, id_, name=None, origin=(None, None), stream=None, **sound):
        name = name or 'song%d.wav' % id_
        if stream is None:
            wav(self.root / 'music' / name, seed=id_, **sound)
        self.db.execute('INSERT INTO Track VALUES (?, 3, ?, ?, ?, ?, ?, NULL, ?, ?, ?)',
                        (id_, '../music/' + name, name, 'Title %d' % id_, 'Artist', stream, id_, origin[0], origin[1]))
        self.db.commit()

    def playlists(self, *lists):
        """(number, name, the list above it, the one after it, its songs: a number here, or (library, number there))"""
        self.db.executescript(LISTS)
        for id_, title, above, after, songs in lists:
            self.db.execute('INSERT INTO Playlist VALUES (?, ?, ?, 1, ?)', (id_, title, above, after))
            for s in songs:
                of, track = s if isinstance(s, tuple) else (UUID, s)
                self.db.execute('INSERT INTO PlaylistEntity (listId, trackId, databaseUuid, nextEntityId) VALUES (?, ?, ?, 0)', (id_, track, of))
        self.db.commit()

    def stems(self, where, name, content=b'x' * 10):
        p = self.lib / where / name
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_bytes(content)
        return p

    def run_it(self, maker=None, **kw):
        with contextlib.redirect_stdout(self.said):
            return d.run(str(self.root), kw.pop('high', True), maker=maker or PlainMaker(), **kw)

    def ours(self):
        p = self.lib / '.enginex' / 'stems'
        return sorted(os.listdir(p)) if p.is_dir() else []

    def all_files(self):
        return {p.relative_to(self.root).as_posix(): (p.stat().st_size, p.stat().st_mtime_ns, p.read_bytes()) for p in self.root.rglob('*') if p.is_file()}


class LibraryTests(Drive):
    def test_only_songs_without_stems_and_the_names_a_unit_gives_them(self):
        self.song(1)
        self.song(2, origin=(DESK, 88))  # Engine DJ exported it: its Stems have the number it has there
        self.song(3)
        self.song(4)
        self.song(5)
        self.song(6, stream='TIDAL')
        self.song(7, origin=(UUID, 7))
        self.stems('Stems', '3 %s.stems' % UUID)
        self.stems('.enginex/stems', '4 %s.stems' % UUID)
        self.stems('.enginex/stems-old', '5 %s.stems.enginex' % UUID)  # it waits for new ones on a unit
        self.stems('Stems', '7 %s.stems' % UUID, b'')  # a unit was switched off while it wrote
        before = self.all_files()
        made, left = self.run_it()
        self.assertEqual((made, left), (3, {}))
        self.assertEqual(self.ours(), ['1 %s.stems' % UUID, '4 %s.stems' % UUID, '7 %s.stems' % UUID, '88 %s.stems' % DESK, 'made.tsv'])
        after = self.all_files()
        self.assertEqual({k for k in before if k not in after}, {'Engine Library/Stems/7 %s.stems' % UUID})  # empty, and it would hide the new one
        self.assertEqual({k: v for k, v in before.items() if k in after}, {k: after[k] for k in before if k in after}, 'nothing else on the drive changes')
        self.assertEqual(self.run_it(), (0, {}))

    def test_the_newest_songs_come_first(self):
        for i in (1, 2, 3):
            self.song(i)
        m = PlainMaker()
        self.run_it(m)
        self.assertEqual(m.made, ['song3.wav', 'song2.wav', 'song1.wav'])

    def test_the_list_says_what_made_them(self):
        self.song(1)
        self.run_it()
        row = (self.lib / '.enginex/stems/made.tsv').read_text().split('\t')
        self.assertEqual(row[1:], ['14', 'htdemucs', 'htdemucs', '1 %s.stems\n' % UUID])
        self.assertGreater(int(row[0]), 1_700_000_000)

    def test_a_library_in_use_or_none_at_all(self):
        self.song(1)
        for tail in ('-journal', '-wal'):
            p = self.lib / 'Database2' / ('m.db' + tail)
            p.write_bytes(b'something')
            with self.assertRaisesRegex(d.Stop, 'open in another program'):
                self.run_it()
            p.write_bytes(b'')  # Engine leaves an empty one
        self.assertEqual(self.run_it()[0], 1)
        with tempfile.TemporaryDirectory() as other:
            with self.assertRaisesRegex(d.Stop, 'no Engine library'):
                d.run(other, True, maker=PlainMaker())
            os.mkdir(os.path.join(other, 'PIONEER'))
            with self.assertRaisesRegex(d.Stop, 'rekordbox drive has no Engine library yet'):
                d.run(other, True, maker=PlainMaker())

    def test_the_name_a_dj_knows_the_drive_by(self):
        self.assertEqual(d.drive_name(str(self.root)), 'STICK')
        if os.name == 'nt':  # it was "S:\\" in the question, for a stick with a name
            letter = os.environ['SystemDrive']
            self.assertRegex(d.drive_name(letter + '\\'), r'^(.+ \(%s\)|%s\\)$' % (letter, letter))

    def test_two_songs_under_one_name_are_left_out(self):
        self.song(1, origin=(DESK, 5))
        self.song(2, origin=(DESK, 5))
        made, left = self.run_it()
        self.assertEqual((made, list(left.values())), (0, [['Artist - Title 2']]))

    def test_accents_in_another_spelling(self):
        self.song(1, name='Cafe\u0301.wav')
        self.db.execute("UPDATE Track SET path = '../music/Caf\u00e9.wav'")
        self.db.commit()
        self.assertEqual(self.run_it()[0], 1)

    def test_two_computers_share_the_songs_and_join_them(self):
        for i in range(1, 21):
            self.song(i)
        songs, _ = d.songs_of(str(self.lib))
        halves = [{s.name for s in d.wanted(songs, str(self.lib), part=(i, 2))[0]} for i in (1, 2)]
        self.assertFalse(halves[0] & halves[1])
        self.assertEqual(len(halves[0] | halves[1]), 20)
        self.assertGreater(min(map(len, halves)), 4)
        import shutil
        copy = self.root.parent / 'COPY'
        shutil.copytree(self.root, copy)
        self.run_it(part=(1, 2))
        with contextlib.redirect_stdout(self.said):
            d.run(str(copy), True, part=(2, 2), maker=PlainMaker())
        self.assertIn('made-1of2.tsv', self.ours())
        self.assertEqual(d.join(str(self.root), str(copy)), len(halves[1]))
        self.assertEqual({n for n in self.ours() if n.endswith('.stems')}, halves[0] | halves[1])
        self.assertEqual(self.run_it(), (0, {}))
        self.assertEqual(len(d.stems_there(str(self.lib))[1]), 20, 'every one has its line')
        self.stems('.enginex/stems', 'x', b'')  # a name with capitals stays as it is: some drives tell a from A
        os.rename(copy / 'Engine Library/.enginex/stems' / sorted(halves[1])[0], copy / 'Engine Library/.enginex/stems' / ('77 %s.stems' % DESK.upper()))
        self.assertEqual(d.join(str(self.root), str(copy)), 1)
        self.assertIn('77 %s.stems' % DESK.upper(), self.ours())
        db = sqlite3.connect(copy / 'Engine Library/Database2/m.db')
        db.execute("UPDATE Information SET uuid = ?", (DESK,))
        db.commit()
        db.close()
        with self.assertRaisesRegex(d.Stop, 'two different libraries'):
            d.join(str(self.root), str(copy))


class PlaylistTests(Drive):
    """Discussion 554: a big card takes a night, and for one evening a few playlists are enough."""
    def library(self):
        for i in range(1, 7):
            self.song(i)
        self.song(7, origin=(DESK, 70))
        self.song(8, origin=(DESK, 80))
        self.song(9, origin=(DESK, 80))  # two songs from one
        self.playlists((3, 'Friday', 0, 5, (1, 2)), (5, 'Empty', 0, 4, ()), (4, 'Weddings', 0, 0, (3,)), (9, 'Dinner', 4, 8, (4, 1)), (8, 'Caf\u00e9', 4, 0, ((DESK, 70), (DESK, 80), 99)),
                       (2, 'Opening', 0, 3, (6,)))

    def test_the_order_and_the_names_are_the_units(self):
        self.library()
        self.assertEqual([(x.id, x.path, x.rows) for x in d.playlists_of(str(self.lib))],
                         [(2, 'Opening', {6}), (3, 'Friday', {1, 2}), (4, 'Weddings', {1, 3, 4, 7}), (9, 'Weddings / Dinner', {1, 4}), (8, 'Weddings / Caf\u00e9', {7})])
        for damage in ('UPDATE Playlist SET nextListId = 3 WHERE id = 4',  # a chain without an end, and one that names nobody
                       'UPDATE Playlist SET nextListId = 77', 'UPDATE Playlist SET parentListId = 8 WHERE id = 4'):  # lists that lie in each other
            self.db.execute(damage)
            self.db.commit()
            self.assertEqual({x.id for x in d.playlists_of(str(self.lib))} - {4, 8, 9}, {2, 3}, damage)
        self.db.execute('DROP TABLE PlaylistEntity')
        self.db.commit()
        self.assertEqual(d.playlists_of(str(self.lib)), [])

    def test_only_their_songs_and_the_others_later(self):
        self.library()
        m = PlainMaker()
        self.assertEqual(self.run_it(m, playlists=[9, 3]), (3, {}))
        self.assertEqual(sorted(m.made), ['song1.wav', 'song2.wav', 'song4.wav'])
        self.assertIn('Only the songs of 2 playlists: Weddings / Dinner; Friday.\n3 songs of 3 without Stems.\n', self.said.getvalue())  # not of the eight on the drive
        self.assertEqual(self.run_it(playlists=[3]), (0, {}))
        m = PlainMaker()
        self.assertEqual(self.run_it(m, playlists=[4])[0], 2)  # a list has the songs of those below it, too
        self.assertEqual(sorted(m.made), ['song3.wav', 'song7.wav'])
        self.assertEqual(self.run_it()[0], 2)
        with self.assertRaisesRegex(d.Stop, 'no playlist with the number 5 '):
            self.run_it(playlists=[5])

    def test_the_program(self):
        self.library()
        me = [sys.executable, str(Path(d.__file__)), '--drive', str(self.root)]
        r = subprocess.run([*me, '--list'], capture_output=True, encoding='utf-8', env=dict(os.environ, PYTHONIOENCODING='utf-8'))
        self.assertEqual(r.stdout.splitlines()[1:], ['Playlists, with the numbers for --playlists:', '      2  Opening: 1 song, 1 without Stems', '      3  Friday: 2 songs, 2 without Stems',
                                                     '      4  Weddings: 4 songs, 4 without Stems', '      9  Weddings / Dinner: 2 songs, 2 without Stems', '      8  Weddings / Caf\u00e9: 1 song, 1 without Stems'])
        r = subprocess.run([*me, '--list', '--playlists', '9 3'], capture_output=True, text=True)  # as PowerShell hands over 9,3
        self.assertEqual((r.returncode, r.stdout), (0, 'STICK: 3 songs in these playlists, 3 without Stems, 0 with Stems that a unit or Engine DJ made, or in Standard quality.\n'))
        self.assertEqual(subprocess.run([*me, '--list', '--playlists', '77'], capture_output=True).returncode, 1)
        for wrong in ('Friday', '', ',', '3-9'):
            self.assertEqual(subprocess.run([*me, '--playlists', wrong], capture_output=True).returncode, 2, wrong)

    def test_numbers(self):
        for text, want in (('1', [1]), (' 1, 3 - 5 ', [1, 3, 4, 5]), ('3;1 1', [3, 1]), ('0', None), ('7', None), ('5-3', None), ('2024', None), ('1a', None), ('', None), ('Friday', None)):
            self.assertEqual(d.numbers(text, 6), want, text)


class BetterTests(Drive):
    def test_high_preserves_the_file_even_when_the_uuid_case_differs(self):
        self.song(1, origin=(DESK.upper(), 88))
        self.song(2, origin=(DESK, 89))
        names = ['88 %s.stems' % DESK.upper(), '89 %s.stems' % DESK.replace('aaaa', 'AAAA')]
        for name in names:
            self.stems('.enginex/stems', name, b'old high')
        lines = ''.join('5\t8\thtdemucs\thtdemucs_ft\t%s\n' % n.lower() for n in names)
        self.stems('.enginex/stems', 'made.tsv', lines.encode())
        before = self.all_files()
        self.assertEqual(self.run_it(better=True), (0, {}))
        self.assertEqual(self.all_files(), before)
        self.stems('.enginex/stems', names[0], b'changed')
        songs, _ = d.songs_of(str(self.lib))
        _, other, _ = d.wanted(songs, str(self.lib), better=True)
        self.assertEqual([s.name for s in other], [names[0]], 'a stale receipt must not count as High')

    def test_better_ones_replace_the_others_and_nothing_is_lost(self):
        for i in (1, 2, 3, 4):
            self.song(i)
        unit = self.stems('Stems', '1 %s.stems' % UUID, b'made by the unit')
        self.stems('.enginex/stems', '2 %s.stems' % UUID, b'standard of a computer')
        self.stems('.enginex/stems', '3 %s.stems' % UUID, b'high')
        self.stems('.enginex/stems', 'made.tsv', ('5\t22\thtdemucs\thtdemucs\t2 %s.stems\n5\t4\thtdemucs\thtdemucs_ft\t3 %s.stems\n' % (UUID, UUID)).encode())
        with self.assertRaisesRegex(d.Stop, '--high-quality'):
            self.run_it(high=False, better=True)
        m = PlainMaker()
        m.model = 'htdemucs_ft'
        self.assertEqual(self.run_it(m, better=True), (3, {}))
        self.assertEqual(m.made, ['song4.wav', 'song2.wav', 'song1.wav'], 'first the one without, and not the one that is High')
        self.assertFalse(unit.exists(), 'it would hide the better ones')
        self.assertEqual((self.lib / '.enginex/stems-old' / unit.name).read_bytes(), b'made by the unit', 'it waits where a unit looks for it')
        self.assertEqual((self.lib / '.enginex/stems' / unit.name).read_bytes(), b'half and whole')
        self.assertEqual(self.run_it(m, better=True), (0, {}))


class TroubleTests(Drive):
    """What a stop, a pulled drive or a full one leaves: no half file, no changed library, and the next start goes on."""

    def after(self, act, words, songs=3, second=None):
        for i in range(1, songs + 1):
            self.song(i)
        before = self.all_files()
        left = {'n': 2}

        def at_the_second(path, out):
            left['n'] -= 1
            if not left['n']:
                act(path, out)
        with self.assertRaisesRegex(d.Stop, words):
            self.run_it(PlainMaker(at_the_second))
        self.assertEqual(self.ours(), ['3 %s.stems' % UUID, 'made.tsv'])
        self.assertEqual({k: v for k, v in self.all_files().items() if k in before}, before)
        self.assertEqual(self.run_it(), (songs - 1, {}))

    def test_ctrl_c(self):
        def stop(path, out):
            raise KeyboardInterrupt
        self.after(stop, r'Stopped\. 1 song made, 2 left')

    def test_two_programs_on_one_drive(self):
        """Started twice, the second took the first one's half file away and wrote its own under the same name, and the first gave that one its final name."""
        for i in (1, 2):
            self.song(i)
        seen = []

        def again(path, out):
            for call in (lambda: d.run(str(self.root), True, maker=PlainMaker()), lambda: d.join(str(self.root), str(self.root))):
                try:
                    seen.append(call())
                except d.Stop as e:
                    seen.append('being made already' in str(e))
            seen.append(any(n.endswith('.stems.part') for n in self.ours()))
        self.assertEqual(self.run_it(PlainMaker(again)), (2, {}))
        self.assertEqual(seen, [True] * 6, 'the second stops before it touches anything')
        self.assertEqual(self.run_it(), (0, {}), 'and the lock ends with the program')

    def test_a_link_out_of_the_drive_is_not_followed(self):
        self.song(1)
        away = self.root.parent / 'away'
        away.mkdir()
        try:
            os.symlink(away, self.lib / '.enginex')
        except OSError:
            self.skipTest('no links here')
        with self.assertRaisesRegex(d.Stop, 'is a link to another place'):
            self.run_it()
        with self.assertRaisesRegex(d.Stop, 'is a link to another place'):
            d.join(str(self.root), str(self.root))
        self.assertEqual(os.listdir(away), [])

    def test_the_drive_is_full(self):
        def full(path, out):
            raise OSError(errno.ENOSPC, 'No space left on device')
        self.after(full, r'The drive is full\. 1 song made')

    def test_no_room_is_said_before_the_work(self):
        self.song(1)
        m = PlainMaker()
        with mock.patch.object(d, 'free', return_value=d.KEEP_FREE), self.assertRaisesRegex(d.Stop, 'no room for the next song: 256 MB are free'):
            self.run_it(m)
        self.assertEqual((m.made, self.ours()), ([], []))

    @unittest.skipIf(os.name == 'nt', 'Windows does not let a folder go in which a file is open')
    def test_the_drive_is_pulled(self):
        away = self.root.parent / 'away'
        for i in (1, 2):
            self.song(i)

        def pull(path, out):
            if os.path.basename(path) == 'song1.wav':
                os.rename(self.root, away)
                raise OSError(errno.EIO, 'Input/output error')
        with self.assertRaisesRegex(d.Stop, r'The drive is gone.* 1 song made'):
            self.run_it(PlainMaker(pull))
        os.rename(away, self.root)
        self.assertIn('1 %s.stems.part' % UUID, self.ours(), 'nobody could take it away; it has no name that a unit reads')
        self.assertEqual(self.run_it(), (1, {}))
        self.assertEqual(self.ours(), ['1 %s.stems' % UUID, '2 %s.stems' % UUID, 'made.tsv'])

    def test_engine_dj_writes_to_the_library_meanwhile(self):
        self.song(1)
        self.song(2)

        def write(path, out):
            (self.lib / 'Database2/m.db-journal').write_bytes(b'something')
        self.assertEqual(self.run_it(PlainMaker(write)), (2, {}))

    def test_another_drive_at_the_same_place(self):
        self.song(1)

        def swap(path, out):
            db = sqlite3.connect(self.lib / 'Database2' / 'm.db')
            db.execute('UPDATE Information SET uuid = ?', (DESK,))
            db.commit()
            db.close()
        with self.assertRaisesRegex(d.Stop, 'The drive is gone'):
            self.run_it(PlainMaker(swap))
        self.assertEqual(self.ours(), [])

    def test_one_song_that_fails_does_not_stop_the_others_but_three_do(self):
        for i in range(1, 7):
            self.song(i)

        def bad(names):
            def act(path, out):
                if os.path.basename(path) in names:
                    raise RuntimeError('no memory\nand more')
            return act
        made, left = self.run_it(PlainMaker(bad({'song5.wav', 'song3.wav'})))
        self.assertEqual((made, left), (4, {'it did not work: no memory': ['Artist - Title 5', 'Artist - Title 3']}))
        for n in self.ours():
            os.remove(self.lib / '.enginex/stems' / n)
        with self.assertRaisesRegex(d.Stop, 'Three songs in a row'):
            self.run_it(PlainMaker(bad({'song5.wav', 'song4.wav', 'song3.wav'})))
        self.assertEqual(self.ours(), ['6 %s.stems' % UUID, 'made.tsv'])

    def test_a_song_whose_file_is_not_there(self):
        self.song(1)
        os.remove(self.root / 'music/song1.wav')
        self.assertEqual(self.run_it(), (0, {'its file is not on the drive': ['Artist - Title 1']}))

    @unittest.skipUnless(os.name == 'posix' and os.geteuid() != 0, 'root writes everywhere')
    def test_a_drive_this_computer_cannot_write_to(self):
        self.song(1)
        os.chmod(self.lib, 0o555)
        self.addCleanup(os.chmod, self.lib, 0o755)
        with self.assertRaisesRegex(d.Stop, 'cannot write to the drive'):
            self.run_it()

    def test_a_line_that_was_cut_off_does_not_swallow_the_next_one(self):
        self.song(1)
        self.stems('.enginex/stems', 'made.tsv', b'5\t10\thtdemucs\thtdem')
        self.run_it()
        self.assertEqual(d.stems_there(str(self.lib))[1], {'1 %s.stems' % UUID: (14, 'htdemucs')})


class LauncherTests(Drive):
    def ask(self, typed, high=False, drives=None, wait=5, drive_only=False):
        r, w = os.pipe()
        if typed is not None:
            os.write(w, typed.encode())
        out, err = io.StringIO(), io.StringIO()
        home = self.root.parent / 'home'
        home.mkdir(exist_ok=True)
        (home / 'high.ok').touch() if high else (home / 'high.ok').unlink(missing_ok=True)
        with os.fdopen(r) as keys, mock.patch.dict(os.environ, {'ENGINEX_STEMS_HOME': str(home)}), mock.patch.object(sys, 'stdin', keys), mock.patch.object(d, 'drives', return_value=[str(self.root)] if drives is None else drives), \
                contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            d.offer(wait, drive_only=drive_only)
        os.close(w)
        return out.getvalue(), err.getvalue()

    @unittest.skipUnless(os.name == 'posix', 'the keyboard of Windows is another one')
    def test_one_question(self):
        self.song(1)
        self.song(2)
        self.stems('Stems', '2 %s.stems' % UUID)
        out, err = self.ask('\n')
        self.assertEqual(out, '--drive\n%s\n' % self.root)
        self.assertIn('[1] Make Stems for the drive "STICK" here, without a unit: 1 song without Stems\n  [2] Help the units in the network, as always\n', err)
        self.assertEqual(self.ask('2\n')[0], '')
        out, err = self.ask('3\nyes\n1\n')  # anything else is not "help the network"
        self.assertEqual((out, err.count('Type a number from 1 to 2.')), ('--drive\n%s\n' % self.root, 2))
        out, err = self.ask('2\n', high=True)
        self.assertEqual(out, '--drive\n%s\n--better\n' % self.root)
        self.assertIn('[2] Make better Stems (High) for the drive "STICK": 1 without and 1 song with other Stems', err)
        out, err = self.ask(None, wait=0.05)  # a computer that starts this by itself with a drive in it
        self.assertEqual(out, '')
        self.assertIn('No answer', err)

    @unittest.skipUnless(os.name == 'posix', 'the keyboard of Windows is another one')
    def test_the_second_question(self):
        """Discussion 554: all songs, or only some playlists."""
        for i in (1, 2, 3, 4):
            self.song(i)
        self.stems('Stems', '4 %s.stems' % UUID)
        self.playlists((1, 'Friday', 0, 2, (1, 4)), (2, 'Weddings', 0, 3, (2,)), (3, 'Friends', 0, 5, (2, 3)), (5, 'Ready', 0, 0, (4,)))
        drive = '--drive\n%s\n' % self.root
        for typed in ('1\n1\n', '1\n\n', '1\n2\n\n', '1\nhelp\n1\n'):
            out, err = self.ask(typed)
            self.assertEqual(out, drive, typed)
        self.assertIn('Type a number from 1 to 2.\nChoose [1]: ', err)
        self.assertIn('Which songs?\n  [1] All of them: 3 songs\n  [2] Only some playlists\nChoose [1]: ', err)
        out, err = self.ask('1\n', wait=0.05)
        self.assertEqual(out, drive)
        self.assertIn('No answer: all songs.', err)
        out, err = self.ask('1\n2\n3, 1\n')
        self.assertEqual(out, drive + '--playlists\n3,1\n')
        self.assertIn('  [1] Friday: 1 song\n  [2] Weddings: 1 song\n  [3] Friends: 2 songs\nType the numbers', err)  # not the one that has them all
        self.assertIn('Friends; Friday: 3 songs.', err)
        out, err = self.ask('1\n2\nfri\nparty\n1-2\n')
        self.assertEqual(out, drive + '--playlists\n1,2\n')
        self.assertIn('Playlists: \n  [1] Friday: 1 song\n  [3] Friends: 2 songs\nType', err)  # their numbers stay
        self.assertIn('No playlist is called that.', err)
        self.db.execute("UPDATE Playlist SET title = '3' WHERE id = 1")  # a list called like the number of another one
        self.db.commit()
        out, err = self.ask('1\n2\n3\n1\n')
        self.assertEqual(out, drive + '--playlists\n1\n')
        self.assertIn('A playlist is called "3", and that is a number here, too. Type the number in front of the one you mean.\n\n  [1] 3: 1 song\n  [3] Friends: 2 songs\n', err)
        self.assertEqual(self.ask('1\n2\n3\n3\n')[0], drive + '--playlists\n3\n')  # said again: the number
        out, err = self.ask('2\n2\n4\n', high=True)  # better ones for songs that have some: the list that is ready has something to do then
        self.assertEqual(out, drive + '--better\n--playlists\n5\n')

    def test_ctrl_c_at_the_question_ends_all_of_it(self):
        with mock.patch.object(d, 'offer', side_effect=KeyboardInterrupt), contextlib.redirect_stderr(io.StringIO()) as err:
            self.assertEqual(d.main(['--offer']), 130)
        self.assertIn('Stopped.', err.getvalue())

    def test_no_question_when_there_is_nothing_to_do(self):
        self.assertEqual(self.ask('', drives=[]), ('', ''))
        self.assertIn('No SD card or USB drive', self.ask('', drives=[], drive_only=True)[1])
        self.song(1)
        if os.name == 'posix':  # the keyboard of Windows is another one
            out, err = self.ask('\n', drive_only=True)
            self.assertEqual(out, '--drive\n%s\n' % self.root)
            self.assertNotIn('Help the units in the network', err)
        out, err = self.ask(None, wait=0.05, drive_only=True)
        self.assertEqual(out, '')
        self.assertNotIn('network', err)
        self.stems('Stems', '1 %s.stems' % UUID)
        self.assertEqual(self.ask(''), ('', ''))
        self.assertIn('already has Stems', self.ask('', drive_only=True)[1])
        self.db.close()
        (self.lib / 'Database2/m.db').write_bytes(b'not a library')
        self.assertEqual(self.ask(''), ('', ''))
        self.assertTrue(self.ask('', drive_only=True)[1].strip())


class Coded:
    N = 54445  # samples of the song

    def coded(self, name, codec, rate=44100, layout='stereo', options=None, **kw):
        t = tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        p = os.path.join(t.name, name)
        x = music(2, rate)[:, :self.N]
        with av.open(p, 'w', options=kw.get('box', {})) as c:
            s = c.add_stream(codec, rate=rate, layout=layout, options=options or {})
            if 'bit_rate' in kw:
                s.bit_rate = kw['bit_rate']
            ctx = s.codec_context
            r = av.AudioResampler(format=ctx.format or 's16', layout=layout, rate=rate)
            f = av.AudioFrame.from_ndarray(np.ascontiguousarray((x.T * 32767).astype('<i2')).reshape(1, -1), format='s16', layout='stereo')
            f.sample_rate, f.pts = rate, 0
            fifo = av.AudioFifo()
            for g in r.resample(f) + r.resample(None):
                fifo.write(g)
            while True:
                g = fifo.read(ctx.frame_size or 1024) or fifo.read(0, partial=True)
                if g is None:
                    break
                for q in s.encode(g):
                    c.mux(q)
            for q in s.encode(None):
                c.mux(q)
        return p, x


@unittest.skipUnless(HAVE_AV, 'needs PyAV')
class SoundTests(Coded, unittest.TestCase):
    """The length and the first sample that the real 5.4.0 Engine has of each kind of file (recorded in its Stems job, 2026-12-25)."""

    def heard(self, p):
        c = d.sound(p)
        rate = next(c)
        return rate, np.concatenate(list(c), axis=1)

    def beside(self, x, y):
        """How many samples y lies behind x."""
        n = min(x.shape[1], y.shape[1])
        a, b = x[0, :n], y[0, :n]
        c = np.fft.irfft(np.conj(np.fft.rfft(a, 2 * n)) * np.fft.rfft(b, 2 * n))
        k = int(np.argmax(c))
        return k - 2 * n if k > n else k

    def test_lossless_to_the_last_bit(self):
        for name, codec in (('a.wav', 'pcm_s16le'), ('a.flac', 'flac'), ('a.m4a', 'alac'), ('a.aiff', 'pcm_s16be')):
            with self.subTest(name):
                p, x = self.coded(name, codec)
                rate, y = self.heard(p)
                self.assertEqual((rate, y.shape), (44100, (2, self.N)))
                self.assertTrue(np.array_equal(y, (x * 32767).astype('<i2') / np.float32(32768)))

    def test_mp3_with_a_header_has_the_songs_length_and_without_one_every_frame(self):
        p, x = self.coded('a.mp3', 'libmp3lame', bit_rate=320000)
        _, y = self.heard(p)
        self.assertEqual((y.shape[1], self.beside(x, y)), (self.N, 0))
        p, x = self.coded('b.mp3', 'libmp3lame', bit_rate=320000, box={'write_xing': '0'})
        _, y = self.heard(p)
        self.assertEqual((y.shape[1] % 1152, self.beside(x, y)), (0, 1105))  # nothing says how long the encoder's delay is, to Engine neither
        with open(p, 'ab') as f:
            f.write(b'LYRICSBEGIN' + bytes(range(1, 250)) * 9)  # what other programs leave at the end
        self.assertEqual(self.heard(p)[1].shape, y.shape)

    def test_m4a_and_ogg_keep_their_end(self):
        p, x = self.coded('a.m4a', 'aac', bit_rate=256000, options={'aac_pns': '0'})
        _, y = self.heard(p)
        self.assertEqual((y.shape[1], self.beside(x, y)), (-(-self.N // 1024) * 1024, 0))
        with av.open(p) as c:  # a newer FFmpeg takes the end off, Engine does not
            self.assertLessEqual(sum(f.samples for f in c.decode(audio=0)), y.shape[1])

    def test_m4a_whose_lead_in_is_named_in_a_tag(self):
        """iTunes and qaac write no edit list; the tag iTunSMPB has the encoder's delay. Engine takes it off, so the parts lay 48 ms behind the song."""
        def box(kind, b):
            return struct.pack('>I4s', 8 + len(b), kind) + b
        p, x = self.coded('a.m4a', 'aac', bit_rate=256000, options={'aac_pns': '0'})
        b = Path(p).read_bytes()
        at = b.index(b'moov') - 4
        self.assertEqual(at + struct.unpack('>I', b[at:at + 4])[0], len(b))  # it is the last box, so it can grow
        self.assertEqual(b.count(b'edts'), 1)
        for delay in (1024, 2112):
            text = b' 00000000 %08X 00000000 %016X' % (delay, self.N) + b' 00000000' * 8
            tag = box(b'----', box(b'mean', bytes(4) + b'com.apple.iTunes') + box(b'name', bytes(4) + b'iTunSMPB') + box(b'data', bytes([0, 0, 0, 1, 0, 0, 0, 0]) + text))
            meta = box(b'meta', bytes(4) + box(b'hdlr', bytes(8) + b'mdirappl' + bytes(9)) + box(b'ilst', tag))
            Path(p).write_bytes(b[:at] + box(b'moov', b[at + 8:].replace(b'edts', b'free').replace(b'udta', b'free') + box(b'udta', meta)))
            with av.open(p) as c:
                self.assertEqual(c.streams.audio[0].start_time, delay)  # FFmpeg reads the tag as it reads one of iTunes
            _, y = self.heard(p)
            self.assertEqual((y.shape[1], self.beside(x, y)), (-(-self.N // 1024) * 1024 + 1024 - delay, 1024 - delay))

    def test_a_damaged_place_is_not_guessed(self):
        p, _ = self.coded('a.mp3', 'libmp3lame', bit_rate=320000)
        b = bytearray(Path(p).read_bytes())
        b[len(b) // 2:len(b) // 2 + 3000] = bytes(i * 37 % 251 for i in range(3000))
        Path(p).write_bytes(b)
        with self.assertRaisesRegex(d.LeftOut, 'damaged'):
            self.heard(p)

    def test_what_engine_makes_no_stems_of(self):
        with tempfile.TemporaryDirectory() as t:
            p = os.path.join(t, 'a.wav')
            for args, words in (({'channels': 1}, 'mono'), ({'rate': 192000, 'seconds': 0.2}, '192 kHz')):
                wav(p, **args)
                with self.assertRaisesRegex(d.LeftOut, words):
                    self.heard(p)
            Path(p).write_bytes(b'no song at all' * 100)
            with self.assertRaisesRegex(d.LeftOut, 'cannot be opened'):
                self.heard(p)


@unittest.skipUnless(HAVE_AV, 'needs PyAV')
class FileTests(Drive):
    def packets(self, path):
        """The packets of a Stems file as a unit gets them: found through the file's own table, the mark taken off."""
        b = path.read_bytes()
        z = b.rindex(b'stsz') + 4
        n = struct.unpack_from('>I', b, z + 8)[0]
        at, out = struct.unpack_from('>I', b, b.rindex(b'stco') + 12)[0], []
        for size in struct.unpack_from('>%dI' % n, b, z + 12):
            p = b[at:at + size]
            self.assertEqual((size % 16, p[:16]), (0, d.MARK))
            out.append(p[16:])
            at += size
        self.assertEqual(b[at + 4:at + 8], b'moov')
        return out

    def test_the_parts_lie_on_the_song(self):
        for rate in (44100, 48000, 96000):
            with self.subTest(rate):
                self.db.execute('DELETE FROM Track')
                self.song(rate, seconds=16.2, rate=rate)
                self.assertEqual(self.run_it(FakeMaker()), (1, {}))
                p = self.lib / '.enginex/stems' / ('%d %s.stems' % (rate, UUID))
                x = music(16.2, rate, rate)
                packets = self.packets(p)
                self.assertEqual(len(packets), -(-x.shape[1] // 1024) + 1)
                with av.open(str(p)) as c:
                    s = c.streams.audio[0]
                    self.assertEqual((s.codec_context.name, s.codec_context.channels), ('aac', 8))
                    self.assertAlmostEqual(s.duration, x.shape[1], delta=rate / 1000)  # the song's, without the encoder's delay
                    dec = av.CodecContext.create('aac', 'r')
                    dec.extradata = s.codec_context.extradata
                    frames = [f for q in packets for f in dec.decode(av.Packet(q))]
                    packed = av.AudioResampler(format='flt', layout=frames[0].layout.name, rate=rate)  # an older PyAV cannot give eight planes (engine_aac.py)
                    y = np.concatenate([g.to_ndarray().reshape(-1, 8) for f in frames for g in packed.resample(f)]).T[:, 1024:][:, :x.shape[1]]
                self.assertEqual(y.shape[1], x.shape[1])
                for plane in y:  # every part is a quarter of the left or of the right side
                    left = {k: min(float(np.sum((plane[8:-8] - side[8 + k:len(side) - 8 + k] / 4) ** 2)) for side in x) for k in range(-3, 4)}
                    self.assertEqual(min(left, key=left.get), 0, 'not on the same sample: %s' % left)

    def test_the_container_is_the_one_engine_writes(self):
        self.song(1, seconds=5)
        self.run_it(FakeMaker())
        b = (self.lib / '.enginex/stems' / ('1 %s.stems' % UUID)).read_bytes()
        n = len(self.packets(self.lib / '.enginex/stems' / ('1 %s.stems' % UUID)))
        self.assertEqual(b[:36], bytes.fromhex('0000001c6674797069736f6d0000020069736f6d69736f326d7034310000000866726565'))
        # pieces of a file that the 5.4.0 Engine wrote (44.1 kHz)
        for piece in ('000000856d703461000000000000000100000000000000000002001000000000ac4400000000004d6573647300000000038080803c000100048080802e40150000',
                      '058080801c1200050848002008c8200e4c61766335382e3133342e31303056e500068080800102000000146274727400000000',
                      '0000001a7367706401000000726f6c6c0000000200000001ffff', '0000002d68646c720000000000000000736f756e000000000000000000000000536f756e6448616e646c657200',
                      '0000040000010000', '00000018737474730000000000000001%08x00000400' % n):
            self.assertIn(bytes.fromhex(piece), b)
        self.assertEqual(struct.unpack_from('>I', b, 36)[0] + 36, b.rindex(b'moov') - 4)

    def test_a_model_that_fails_in_the_middle(self):
        self.song(1, seconds=30)
        calls = []

        def breaks(x, rate):
            calls.append(1)
            if len(calls) == 2:
                raise RuntimeError('out of memory')
            return quarters(x, rate)
        self.assertEqual(self.run_it(FakeMaker(separate=breaks)), (0, {'it did not work: out of memory': ['Artist - Title 1']}))
        self.assertEqual(self.ours(), [])


@unittest.skipUnless(HAVE_AV, 'needs PyAV')
class SongsTests(Coded, unittest.TestCase):
    """#548: songs that units in the network send, to a program of its own with a model that gives each part a quarter of the song."""
    CODE = """
import os, sys, time
import numpy as np, worker, drive_stems as d
loads = []
class M(d.Maker):
    def __init__(self, high):
        loads.append(high); print('loading a model'); os.write(1, b'a library writes to stdout')
        self.model, self.worker, self.separate = 'htdemucs_ft' if high else 'htdemucs', worker, self.part
    def part(self, x, rate):
        time.sleep(float(os.environ.get('PACE', '0')))
        if np.abs(x).max() > 0.99:
            raise RuntimeError('out of memory')
        return np.repeat(x[None] * np.float32(0.25), 4, axis=0)
d.Maker = M
worker.available_engine = lambda: 'torch'
sys.argv = ['drive_stems.py', '--songs']
d.main()
"""

    def program(self, **env):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        p = subprocess.Popen([sys.executable, '-W', 'ignore', '-c', self.CODE], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, cwd=d.HERE,
                             env=dict(os.environ, TMPDIR=self.tmp.name, TEMP=self.tmp.name, TMP=self.tmp.name, **env))
        self.addCleanup(lambda: (p.kill(), p.wait(), [f.close() for f in (p.stdin, p.stdout, p.stderr)]))
        return p

    def send(self, p, n, data, **v):
        self.tell(p, song=n, size=len(data), **v)
        p.stdin.write(data)
        p.stdin.flush()

    def tell(self, p, **v):
        p.stdin.write(json.dumps(v).encode() + b'\n')
        p.stdin.flush()

    def line(self, p):
        return json.loads(p.stdout.readline())

    def end(self, p, n):
        """The last word about a song, and its file."""
        while True:
            v = self.line(p)
            if v.get('song') == n and 'at' not in v:
                return v, p.stdout.read(v.get('size', 0))

    def test_the_same_file_as_for_a_drive_and_the_model_is_loaded_once(self):
        p = self.program()
        m = FakeMaker()
        for n, (name, codec, kw) in enumerate((('a.wav', 'pcm_s24le', {}), ('a.flac', 'flac', {}), ('a.m4a', 'alac', {}), ('b.m4a', 'aac', {'bit_rate': 256000}), ('a.aiff', 'pcm_s16be', {}),
                                              ('a.mp3', 'libmp3lame', {'bit_rate': 320000}), ('b.mp3', 'libmp3lame', {'bit_rate': 192000, 'box': {'write_xing': '0'}}))):
            with self.subTest(name):
                path, _ = self.coded(name, codec, **kw)
                out = io.BytesIO()
                m.make(path, out)
                self.send(p, n, Path(path).read_bytes(), kind=name.split('.')[1], high=True)
                v, file = self.end(p, n)
                self.assertEqual((v['frames'], v['rate'], v['model']), (*m.samples, 'htdemucs_ft'))
                self.assertEqual(v['sha256'], hashlib.sha256(Path(path).read_bytes()).hexdigest(), 'whose Stems are these?')
                self.assertTrue(file == out.getvalue(), 'not the same file')
        self.send(p, 50, Path(path).read_bytes(), kind='mp3', high=False)
        self.assertEqual(self.end(p, 50)[0]['model'], 'htdemucs')
        p.stdin.close()
        self.assertEqual(p.stderr.read().count(b'loading a model'), 2)
        self.assertEqual(os.listdir(self.tmp.name), [])

    def test_a_song_waits_goes_on_and_is_given_up(self):
        p = self.program(PACE='0.05')
        path = os.path.join(self.tmp.name, 'x.wav')
        wav(path, 60)
        song = Path(path).read_bytes()
        os.remove(path)
        self.send(p, 1, song, kind='wav')
        self.assertEqual(self.line(p), {'song': 1, 'at': 0})
        self.tell(p, hold=True)
        v = self.line(p)
        while 'held' not in v:
            v = self.line(p)
        self.assertEqual(v, {'held': True})
        said = queue.Queue()  # read beside the test: select knows only sockets on Windows
        threading.Thread(target=lambda: said.put(self.line(p)), daemon=True).start()
        with self.assertRaises(queue.Empty, msg='it works on while it should wait'):
            said.get(timeout=0.6)
        self.send(p, 2, song[:44 + 44100 * 4 * 9], kind='wav')  # the next song comes meanwhile
        self.tell(p, hold=False)
        self.assertEqual(said.get(timeout=60), {'held': False})
        v, file = self.end(p, 1)
        self.assertEqual(v['frames'], 60 * 44100)
        self.assertEqual(len(file), v['size'])
        self.tell(p, hold=True)
        v = self.line(p)
        while 'held' not in v:
            v = self.line(p)
        self.tell(p, stop=2)  # also while it waits
        self.assertEqual(self.end(p, 2)[0], {'song': 2, 'no': 'stopped'})
        self.tell(p, hold=False)
        self.send(p, 3, song[:44 + 44100 * 4 * 3], kind='wav')
        self.assertGreater(self.end(p, 3)[0]['size'], 100000)

    def test_what_it_cannot_make_and_what_went_wrong(self):
        p = self.program()
        with tempfile.TemporaryDirectory() as t:
            secret = os.path.join(t, 'secret.wav')
            wav(secret, 3)
            path = os.path.join(t, 'mono.wav')
            wav(path, 3, channels=1)
            self.send(p, 1, Path(path).read_bytes(), kind='wav')
            self.assertEqual(self.end(p, 1)[0], {'song': 1, 'no': 'left_out', 'why': 'mono: Engine makes no Stems of it'})
            # A list that names another file of this computer is no song, whatever its name says.
            for n, (kind, text) in enumerate((('m3u8', '#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXTINF:3,\nfile://%s\n#EXT-X-ENDLIST\n' % secret), ('ffconcat', "ffconcat version 1.0\nfile '%s'\n" % secret),
                                              ('../../x', 'no song at all')), 2):
                self.send(p, n, text.encode(), kind=kind)
                v = self.end(p, n)[0]
                self.assertEqual(v['no'], 'left_out', v)
            loud = os.path.join(t, 'loud.wav')
            with wave.open(loud, 'wb') as w:
                w.setnchannels(2), w.setsampwidth(2), w.setframerate(44100)
                w.writeframes(b'\xff\x7f' * 44100 * 6)
            self.send(p, 7, Path(loud).read_bytes(), kind='wav')
            self.assertEqual(self.end(p, 7)[0], {'song': 7, 'no': 'failed', 'why': 'out of memory'})
            self.send(p, 8, Path(secret).read_bytes(), kind='wav', limit=100000)
            self.assertEqual(self.end(p, 8)[0]['no'], 'left_out')
            self.send(p, 9, Path(secret).read_bytes(), kind='wav')
            self.assertGreater(self.end(p, 9)[0]['size'], 100000)

    def test_it_ends_with_the_service_in_the_middle_of_a_song(self):
        p = self.program(PACE='30')
        path = os.path.join(self.tmp.name, 'x.wav')
        wav(path, 20)
        song = Path(path).read_bytes()
        os.remove(path)
        self.send(p, 1, song, kind='wav')
        self.line(p)
        time.sleep(0.5)
        self.assertEqual(os.listdir(self.tmp.name), [], 'the song lies on the disk')
        p.stdin.close()
        p.wait(10)


class ProgramTests(Drive):
    def test_a_title_that_the_console_cannot_show(self):
        code = ("import sys, drive_stems as d\nclass M:\n model = 'htdemucs'\n def make(self, path, out, tell): out.write(b'x'); return 3.0\n"
                "d.Maker = lambda high: M()\nd.ask_worker = lambda: (['standard'], '')\nimport worker, types\nworker.available_engine = lambda: 'torch'\n"
                "sys.modules['engine_aac'] = types.SimpleNamespace(EngineEncoder=lambda *a: 1)\nd.awake = lambda: None\nsys.exit(d.main(sys.argv[1:]))")
        self.song(1)
        self.db.execute("UPDATE Track SET title = '\u6625\u306e\u6b4c \U0001f3b5'")
        self.db.commit()
        r = subprocess.run([sys.executable, '-c', code, '--drive', str(self.root)], capture_output=True, cwd=d.HERE, env=dict(os.environ, PYTHONIOENCODING='cp1252', PYTHONUTF8='0'))
        self.assertEqual(r.returncode, 0, r.stderr[-600:])
        self.assertIn(b'Ready: 1 song made.', r.stdout)

    def test_high_is_found_where_the_network_helper_finds_it(self):
        """#576: the drive helper asked the worker without --backend, and that one spoke of a way that has Standard only. `--better` was refused on a
        computer that had High, and without it every drive got Standard ones. The real worker answers here; only the big packages are stand-ins."""
        fake = self.root.parent / 'fake'
        for name, text in {'torch/__init__.py': 'version = type("V", (), {"cuda": None})', 'torch/hub.py': 'def download_url_to_file(*a, **k): pass',
                           'demucs/__init__.py': '', 'julius/__init__.py': ''}.items():
            (fake / name).parent.mkdir(parents=True, exist_ok=True)
            (fake / name).write_text(text + '\n')
        env = dict(os.environ, PYTHONPATH=str(fake), STEMS_DEMUCS_ENGINE='torch', PYTHONDONTWRITEBYTECODE='1')
        env.pop('ENGINEX_STEMS_BACKEND', None)

        def ask(what_the_model_does):
            (fake / 'demucs/pretrained.py').write_text('def get_model(name):\n    %s\n    return name\n' % what_the_model_does)
            r = subprocess.run([sys.executable, '-c', 'import json, drive_stems as d; print(json.dumps(d.ask_worker()))'],
                               capture_output=True, text=True, cwd=d.HERE, env=env)
            self.assertEqual(r.returncode, 0, r.stderr[-600:])
            return json.loads(r.stdout)
        self.assertEqual(ask('pass'), [['standard', 'high'], ''])
        can, why = ask('raise OSError("the disk gave up")')
        self.assertEqual(can, ['standard'])
        self.assertIn('the disk gave up', why, 'the reason is said')

    def test_the_words_when_high_is_not_there(self):
        self.song(1)
        code = "import sys, drive_stems as d\nd.able = lambda: None\nd.ask_worker = lambda: (['standard'], %r)\nsys.exit(d.main(sys.argv[1:]))"
        for why, more in (('', ()), ('the disk gave up', ('the disk gave up. Start',)), ('To add High, start the worker once with --high-quality', ())):
            for how in (['--better'], ['--quality', 'high']):
                r = subprocess.run([sys.executable, '-c', code % why, '--drive', str(self.root), *how], capture_output=True, text=True, cwd=d.HERE)
                self.assertEqual(r.returncode, 1, r.stderr)
                self.assertEqual(r.stdout.count('--high-quality'), 1, r.stdout)
                for word in more:
                    self.assertIn(word, r.stdout)
        r = subprocess.run([sys.executable, str(Path(d.__file__)), '--drive', str(self.root), '--better', '--quality', 'standard'], capture_output=True, text=True)
        self.assertEqual(r.returncode, 2, r.stdout)

    def test_list_and_words(self):
        self.song(1)
        me = str(Path(d.__file__))
        r = subprocess.run([sys.executable, me, '--drive', str(self.root), '--list'], capture_output=True, text=True)
        self.assertEqual((r.returncode, r.stdout), (0, 'STICK: 1 song, 1 without Stems, 0 with Stems that a unit or Engine DJ made, or in Standard quality.\n'))
        r = subprocess.run([sys.executable, me, '--drive', str(self.root / 'no such'), '--list'], capture_output=True, text=True)
        self.assertEqual(r.returncode, 1)
        self.assertIn('There is no drive at', r.stdout)
        for part in ('3/2', '0/2', 'x', '1/'):
            self.assertEqual(subprocess.run([sys.executable, me, '--drive', str(self.root), '--part', part], capture_output=True).returncode, 2, part)

    def test_the_mark_is_the_one_the_unit_looks_for(self):
        h = Path(d.HERE).parent / 'ui-mod' / 'stems_plain.h'
        self.assertIn('#define SC_STEMS_PLAIN "%s"' % d.MARK[:-1].decode(), h.read_text())
        self.assertEqual(len(d.MARK), 16)


if __name__ == '__main__':
    unittest.main()
