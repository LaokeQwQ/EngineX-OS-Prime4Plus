"""Exercise the installed static ARMv7 boot-error helper with plain files only.

The physical display is never accessed in CI. The host decodes reference
pixels independently of the copy of libavcodec linked into enginex-bootvid.
"""
import os
import pathlib
import subprocess
import sys
import tempfile

from PIL import Image, ImageChops, ImageStat

LANGS = ('en', 'zh-Hans', 'zh-Hant', 'es')
REASONS = ('E01', 'E02', 'E03')
SIZE = (1280, 800)
PIXELS = SIZE[0] * SIZE[1]


def compare(a, b, limit=3.0):
    error = ImageStat.Stat(ImageChops.difference(a, b)).mean
    if max(error) > limit:
        raise SystemExit(f'wrong ARM panel {a.size} (RGB MAE {error})')


def run(top, root):
    player = top / 'bin/enginex-bootvid'
    cards = top / 'boot-error.mp4'
    src = pathlib.Path(__file__).resolve().parents[1] / 'ui-mod/icons/splash'
    if cards.read_bytes() != (src / 'clips/prime4plus-boot-error.mp4').read_bytes():
        raise SystemExit('wrong boot error assets in bundle')
    if 'release-tag model boot-error.mp4; do' not in (top / 'install.sh').read_text():
        raise SystemExit('the installer would drop the boot error cards')
    raw = subprocess.check_output(['ffmpeg', '-v', 'error', '-threads', '1', '-i', cards, '-an',
                                   '-pix_fmt', 'rgb24', '-f', 'rawvideo', '-'], timeout=45)
    if len(raw) != 14 * PIXELS * 3:
        raise SystemExit('expected two reference frames and 4 x 3 cards')
    frames = [Image.frombytes('RGB', SIZE, raw[i:i + 3 * PIXELS]) for i in range(0, len(raw), 3 * PIXELS)]
    for i, name in enumerate(('1280x800/stock.png', 'clips/prime4plus-still.png')):
        with Image.open(src / name) as im:
            compare(im.convert('RGB'), frames[i], 6.0 if i else 1.0)
    titles = [f.crop((70, 177, 912, 367)).tobytes() for f in frames[2:]]
    if len(set(titles)) != 12:
        raise SystemExit('duplicate recovery screens')
    blank = bytes(PIXELS * 4)
    fb = root / 'stand-in.bgrx'

    def check(lang, code, start=blank, rotate=0, expected=0, asset=cards):
        fb.write_bytes(start)
        dims = SIZE[::-1] if rotate in (90, 270) else SIZE
        result = subprocess.run(['qemu-arm', str(player), 'boot-error', asset, lang, code, '--raw-file', fb,
                                 '%dx%d' % dims], env=dict(os.environ, ENGINEX_BOOTVID_DTB_ROTATION=str(rotate)), timeout=25)
        contents = fb.read_bytes()
        if result.returncode != expected or len(contents) != len(start):
            raise SystemExit(f'{lang}/{code} at {rotate} degrees: expected {expected}, got {result.returncode}')
        if expected:
            if contents != start:
                raise SystemExit('a declined display request changed the screen')
            return
        shown = Image.frombytes('RGB', dims, contents, 'raw', 'BGRX')
        if rotate:
            shown = shown.rotate(rotate, expand=True)
        compare(shown, frames[2 + LANGS.index(lang) * 3 + REASONS.index(code)])
        return contents

    for language in LANGS:
        for reason in REASONS:
            check(language, reason)
    for rotation in (90, 180, 270):
        check('zh-Hans', 'E02', rotate=rotation)
    for ref in frames[:2]:
        check('zh-Hant', 'E01', ref.tobytes('raw', 'BGRX'))
    check('es', 'E01', rotate=45, expected=3)
    check('en', 'E02', b'\x09\x20\x80\xff' * PIXELS, expected=3)
    check('en', 'E00', expected=2)
    check('unknown', 'E03', expected=2)
    check('en', 'E01', expected=1, asset=root / 'absent.mp4')
    check('en', 'E03', b'partial', expected=2)
    shown = check('en', 'E02')
    check('es', 'E03', shown, expected=3)
    print('PRIME 4+ boot-error: 12 ARM slides, 4 panel orientations, both reference screens and refusal paths verified')


if __name__ == '__main__':
    with tempfile.TemporaryDirectory() as folder:
        run(pathlib.Path(sys.argv[1]), pathlib.Path(folder))
