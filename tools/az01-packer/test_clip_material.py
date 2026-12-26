"""The material of the demo films: the stand-in service answers what stream-sync asks, and the rekordbox drive says what the songs are."""
import importlib.util
import json
import struct
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

HERE = Path(__file__).resolve().parent


def load(name, *argv):
    spec = importlib.util.spec_from_file_location(name, HERE / (name + ".py"))
    module = importlib.util.module_from_spec(spec)
    with mock.patch.object(sys, "argv", [name, *argv]):
        spec.loader.exec_module(module)
    return module


def song(n, title, artist, bpm=124, key="Fm"):
    return {"title": title, "artist": artist, "album": "Shoreline", "genre": "House", "year": 2026, "bpm": bpm, "key": key, "seconds": 235.2, "file": "%02d-song" % n,
            "sections": [["intro", 0.0], ["intro", 15.0], ["main", 31.0], ["main", 62.0], ["break", 93.0], ["build", 124.0], ["drop", 139.0], ["main", 201.0], ["outro", 216.0]]}


class Service(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)
        (Path(self.dir.name) / "songs").mkdir()
        for n, (title, artist) in {1: ("Slow Tide", "Mira Solvane"), 3: ("Glass Harbour", "Norrvik")}.items():
            (Path(self.dir.name) / "songs" / ("%02d.json" % n)).write_text(json.dumps(song(n, title, artist)))
        self.s = load("clip_service", "9130", self.dir.name, "/dev/null")

    def test_playlist_search_and_media_lead_to_the_file(self):
        lists = self.s.answer("/users/5405001/playlists", {})["collection"]
        peak = next(p for p in lists if p["title"] == "Peak Time")
        full = self.s.answer("/playlists/%d" % peak["id"], {})
        self.assertEqual(peak["track_count"], len(full["tracks"]))
        self.assertEqual({t["title"] for t in full["tracks"]}, {"Slow Tide", "Glass Harbour"})
        hit, = self.s.answer("/search/tracks", {"q": ["slow ti"]})["collection"]
        self.assertEqual((hit["title"], hit["user"]["username"], hit["duration"]), ("Slow Tide", "Mira Solvane", 235200))
        self.assertTrue(hit["artwork_url"].startswith("https://"))  # stream-sync takes no other cover
        address = hit["media"]["transcodings"][0]["url"].split("/sc", 1)[1]
        self.assertTrue(self.s.answer(address, {})["url"].endswith("/file/%d.mp3" % hit["id"]))
        self.assertIsNone(self.s.answer("/tracks/1", {}))


class Drive(unittest.TestCase):
    def test_export_has_every_song_in_its_lists(self):
        d = load("clip_rekordbox_drive", "music", "library", "out")
        songs = {1: song(1, "Slow Tide", "Mira Solvane"), 6: song(6, "Sunday Mirrorball", "Velvet Meridian", 118, "A#m")}
        specs = {i: mock.Mock(size=9, seconds=235.2, anlz_path="/PIONEER/USBANLZ/P/A/ANLZ0000.DAT", rel="Contents/x%d.mp3" % i) for i in songs}
        data = d.pdb(songs, specs)
        self.assertEqual(len(data) % 4096, 0)
        self.assertIn("Sunday Mirrorball".encode("utf-16-le"), data)
        self.assertIn("Bbm".encode("utf-16-le"), data)  # rekordbox's name of the key
        tables = {struct.unpack_from("<I", data, 28 + 16 * k)[0]: struct.unpack_from("<II", data, 36 + 16 * k) for k in range(struct.unpack_from("<I", data, 8)[0])}
        self.assertEqual(sorted(tables), [0, 1, 2, 3, 5, 7, 8, 13])
        first, last = tables[8]
        self.assertEqual(first, last)
        rows = struct.unpack_from("<H", data, first * 4096 + 24)[0]
        self.assertEqual(rows, sum(sum(t in songs for t in m or []) for _, m, kids in d.PLAYLISTS for m in [m, *[x[1] for x in kids or []]]))

    def test_cues_name_a_place_and_a_colour(self):
        d = load("clip_rekordbox_drive", "music", "library", "out")
        pcob, pco2 = d.cue_sections(song(1, "Slow Tide", "Mira Solvane"), 25.0)
        self.assertEqual(pcob.count(b"PCPT"), 3)
        self.assertEqual(pco2.count(b"PCP2"), 5)
        self.assertIn("Drop".encode("utf-16-be"), pco2)
        self.assertIn(struct.pack(">I", 139025), pco2)


class Scenes(unittest.TestCase):
    def test_the_recorder_knows_the_scenes_of_both_files(self):
        with mock.patch.object(sys, "path", [str(HERE), *sys.path]):
            scenes = load("clip_scenes").SCENES
        self.assertLessEqual({"dvs", "fourdecks", "stems", "rekordbox", "streaming", "settings"}, set(scenes))


if __name__ == "__main__":
    unittest.main()
