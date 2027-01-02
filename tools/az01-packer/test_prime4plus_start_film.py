"""Exercise the JC11S-only film selection through the real UI packer."""
import importlib.util
import io
import json
import shutil
import subprocess
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch


spec = importlib.util.spec_from_file_location('prime4plus_bundle', Path(__file__).with_name('build-data-bundle.py'))
bundle = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bundle)
SPLASH = bundle.SPLASH_CLIPS_DIR.parent
STILL = 'packs/shared/Skins/Embedded/img/SplashScreen.png'
LAND = 'icons/splash/1280x800'
PORT = 'icons/splash/800x1280'


class ShippedStartFilm(unittest.TestCase):
    @unittest.skipUnless(shutil.which('ffmpeg') and shutil.which('ffprobe'), 'requires FFmpeg tools')
    def test_armhf_decoder_and_framebuffer_contract(self):
        from PIL import Image, ImageChops, ImageStat
        clip = SPLASH / 'clips/prime4plus-start.mp4'
        self.assertLess(clip.stat().st_size, 5_000_000)
        data = json.loads(subprocess.check_output([
            'ffprobe', '-v', 'error', '-count_frames', '-show_streams', '-of', 'json', str(clip)]))
        self.assertEqual(len(data['streams']), 1, 'no audio or extra tracks')
        s = data['streams'][0]
        self.assertEqual((s['codec_name'], s['width'], s['height'], s['pix_fmt'], s['has_b_frames']),
                         ('h264', 1280, 800, 'yuv420p', 0))
        self.assertEqual((s['color_range'], s['color_space']), ('tv', 'bt709'))
        self.assertEqual((s['r_frame_rate'], s['nb_read_frames']), ('20/1', '188'))
        self.assertAlmostEqual(float(s['duration']), 9.4, places=2)
        # The early player checks the OEM image before taking over fb0.
        # At +2.20 s --still and the fallback in QML must show the same title.
        for seconds, path, max_error in [('0', '1280x800/stock.png', 1.0),
                                         ('2.2', 'clips/prime4plus-still.png', 6.0)]:
            with self.subTest(seconds=seconds):
                rgb = subprocess.check_output([
                    'ffmpeg', '-v', 'error', '-threads', '1', '-i', str(clip), '-ss', seconds,
                    '-frames:v', '1', '-pix_fmt', 'rgb24', '-f', 'rawvideo', '-'])
                self.assertEqual(len(rgb), 1280 * 800 * 3)
                frame = Image.frombytes('RGB', (1280, 800), rgb)
                with Image.open(SPLASH / path) as src:
                    self.assertEqual(src.size, frame.size)
                    delta = ImageChops.difference(src.convert('RGB'), frame)
                self.assertLess(max(ImageStat.Stat(delta).mean), max_error)
        print('JC11S: 188 silent AVC frames at 20 fps, 1280x800, first frame and 2200 ms poster verified')


class Prime4PlusStartFilm(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.packs = self.root / 'packs.tar'
        with tarfile.open(self.packs, 'w') as archive:
            archive.addfile(tarfile.TarInfo('packs/en/test.qml'))
            for rel in ('version.png', '1280x800/version_new.png', '800x1280/version_grey.png'):
                archive.add(SPLASH / rel, arcname='icons/splash/' + rel)
        for name in ('prime4plus-start', 'gen2-start', 'az04-systemone-start', 'gen2-960x600'):
            (self.root / (name + '.mp4')).write_bytes(name.encode())
        (self.root / 'prime4plus-still.png').write_bytes(b'prime4plus-still')
        clips = patch.object(bundle, 'SPLASH_CLIPS_DIR', self.root)
        clips.start()
        self.addCleanup(clips.stop)

    def packed(self, model):
        data = bundle.ui_packs_tar(self.packs, prefix=model)
        with tarfile.open(fileobj=io.BytesIO(data)) as tf:
            return {m.name: tf.extractfile(m).read() for m in tf if m.name == STILL or m.name.endswith(('.mp4', '.ovl'))}

    def test_only_jc11s_replaces_the_start_film_and_suppresses_both_version_sprites(self):
        self.assertEqual(self.packed('PRIME4PLUS'), {
            LAND + '/start.mp4': b'prime4plus-start',
            LAND + '/start.ovl': b'EXSTART1' + bytes(4),
            STILL: b'prime4plus-still',
        })
        self.assertEqual(self.packed(None), {})
        for model, path, clip in (('SCLIVE4', LAND, b'gen2-start'), ('PRIME4G2', LAND, b'gen2-start'),
                                  ('SYSTEMONE', PORT, b'az04-systemone-start')):
            with self.subTest(model=model):
                assets = self.packed(model)
                self.assertEqual(assets[path + '/start.mp4'], clip)
                self.assertEqual(assets[path + '/start.ovl'][:12], b'EXSTART1' + (2).to_bytes(4, 'little'))

    def test_old_input_cannot_supply_a_second_film_or_duplicate_start(self):
        with tarfile.open(self.packs, 'a') as archive:
            for name in (LAND + '/intro.mp4', LAND + '/start.mp4', LAND + '/start.ovl', STILL):
                ent = tarfile.TarInfo('./' + name)
                ent.size = 3
                archive.addfile(ent, io.BytesIO(b'old'))
        data = bundle.ui_packs_tar(self.packs, prefix='PRIME4PLUS')
        with tarfile.open(fileobj=io.BytesIO(data)) as tf:
            names = [m.name.removeprefix('./') for m in tf]
            self.assertEqual(len(names), len(set(names)))
            self.assertNotIn(LAND + '/intro.mp4', names)
            self.assertEqual(tf.extractfile(STILL).read(), b'prime4plus-still')
            self.assertEqual(tf.extractfile(LAND + '/start.mp4').read(), b'prime4plus-start')

    def test_dedicated_prime_build_never_packages_field_or_gold_mark(self):
        # Include stale files and both orientations, as in an old pack cache.
        shader = 'icons/splash/bootvid.frag.qsb'
        with tarfile.open(self.packs, 'a') as archive:
            for name in (shader, LAND + '/finale_bg.jpg', LAND + '/end_still.jpg',
                         LAND + '/field_canvas.jpg', LAND + '/mark_x.png', LAND + '/spec.json',
                         LAND + '/intro.mp4', PORT + '/end_still.jpg', 'icons/applemusic.png'):
                ent = tarfile.TarInfo('./' + name)
                ent.size = 3
                archive.addfile(ent, io.BytesIO(b'art'))
        with patch.dict('os.environ', PRIME4PLUS_FILM_ONLY='1'):
            data = bundle.ui_packs_tar(self.packs, prefix='PRIME4PLUS')
            with tarfile.open(fileobj=io.BytesIO(data)) as archive:
                files = {m.name.removeprefix('./'): archive.extractfile(m).read() for m in archive if m.isfile()}
            self.assertEqual({k for k in files if k.startswith('icons/splash/')},
                             {shader, LAND + '/start.mp4', LAND + '/start.ovl'})
            self.assertEqual(files[shader], b'art')
            self.assertEqual(files['icons/applemusic.png'], b'art')
            self.assertEqual(files[STILL], b'prime4plus-still')
            other = bundle.ui_packs_tar(self.packs, prefix='SCLIVE4')
            with tarfile.open(fileobj=io.BytesIO(other)) as archive:
                self.assertIn(LAND + '/field_canvas.jpg', {m.name.removeprefix('./') for m in archive})

    def test_dedicated_handoff_omits_both_unused_scene_components(self):
        path = SPLASH.parents[1] / 'splash_anim.py'
        loader = importlib.util.spec_from_file_location('prime4plus_splash', path)
        anim = importlib.util.module_from_spec(loader)
        loader.loader.exec_module(anim)
        with patch.dict('os.environ', PRIME4PLUS_FILM_ONLY='1'):
            qml = anim.build_splash_qml_snippet()
            self.assertIn('sourceComponent: scBootAnim.filmRuns ? scBootAnimRunning : null', qml)
            self.assertEqual(qml.count('id: scBootAnimRunning'), 1)
            self.assertIn('bootvid.frag.qsb', qml)
            self.assertIn('scBootFilmSwitch', qml)
            self.assertIn('scBootRunTex.status === Image.Error', qml)
            for token in ('scBootAnimLandscape', 'scBootAnimPortrait', 'field_canvas', 'finale_bg',
                          'end_still', 'mark_x', 'scPrologue', 'scFinale'):
                self.assertNotIn(token, qml)
            with self.assertRaisesRegex(ValueError, 'video shader'):
                anim.build_splash_qml_snippet(include_video=False)
        with patch.dict('os.environ', PRIME4PLUS_FILM_ONLY='0'):
            universal = anim.build_splash_qml_snippet()
        self.assertIn('scBootAnimLandscape', universal)
        self.assertIn('scBootAnimPortrait', universal)
        self.assertLess(len(qml), len(universal) // 4)

    def test_missing_or_empty_asset_refuses_the_package_not_the_old_film(self):
        for name in ('prime4plus-start.mp4', 'prime4plus-still.png'):
            asset = self.root / name
            valid = asset.read_bytes()
            asset.write_bytes(b'')
            with self.assertRaisesRegex(SystemExit, 'empty PRIME 4'):
                self.packed('PRIME4PLUS')
            asset.unlink()
            with self.assertRaisesRegex(SystemExit, 'missing .*PRIME 4'):
                self.packed('PRIME4PLUS')
            asset.write_bytes(valid)
        stock = self.packed('SCLIVE4')
        with tarfile.open(self.packs) as src:
            legacy = bundle.start_film_files(src, src.getmembers(), False)
            self.assertEqual(legacy, {k: v for k, v in stock.items() if '/start.' in k})


if __name__ == '__main__':
    unittest.main()
