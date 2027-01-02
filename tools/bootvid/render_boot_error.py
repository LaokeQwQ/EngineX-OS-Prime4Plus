"""Render the optional PRIME 4+ diagnosis stills, not a second boot film.

The shipped file needs no fonts. To redraw it use Pillow, Microsoft's Segoe UI,
Consolas, JhengHei and YaHei fonts locally and an FFmpeg with libx264:
    python render_boot_error.py --fonts C:/Windows/Fonts --out ./stills
Frames 0 and 1 are comparison-only. Each language starts with a
keyframe; the player writes just one still and never displays the references.
"""
import argparse
import math
import os
from pathlib import Path
import subprocess
import tempfile

from PIL import Image, ImageDraw, ImageFont

LANGS = {
    'en': (
        'Starting in safe mode',
        ('The main screen did not respond in time.',
         'EngineX stopped repeatedly during startup.',
         'EngineX could not start normally.'),
        'The original Engine OS will take over automatically.',
        'On the same network, replace IP with the deck’s address:',
        'Save the boot report before retrying.',
    ),
    'zh-Hans': (
        '正在进入安全模式',
        ('等待主界面就绪超时。', '启动时多次异常退出。', 'EngineX 未能正常启动。'),
        '原厂 Engine OS 将自动接管，无需操作。',
        '在同一网络的手机或电脑上打开，IP 换成碟机地址：',
        '重试前，请先保存启动报告。',
    ),
    'zh-Hant': (
        '正在進入安全模式',
        ('等待主畫面就緒逾時。', '啟動時多次異常結束。', 'EngineX 未能正常啟動。'),
        '原廠 Engine OS 將自動接手，無需操作。',
        '在同一網路的手機或電腦開啟，IP 換成碟機位址：',
        '重試前，請先儲存啟動報告。',
    ),
    'es': (
        'Inicio en modo seguro',
        ('La pantalla principal no respondió a tiempo.',
         'EngineX se cerró varias veces al arrancar.',
         'EngineX no pudo iniciarse con normalidad.'),
        'El sistema Engine OS original se iniciará automáticamente.',
        'En la misma red, sustituye IP por la dirección del equipo:',
        'Guarda el informe de arranque antes de reintentar.',
    ),
}
SIZE = 1280, 800


def original_mark(splash, width):
    # Keep the exact headphone + ENGINE X art, without its old version sprite.
    with Image.open(splash / '1280x800/logo.png') as src:
        assert src.size == SIZE
        mask = src.convert('L').crop((0, 0, 1280, 680)).point(lambda v: max(0, round((v - 10) * 255 / 245)))
    mask = mask.crop(mask.getbbox())
    return mask.resize((width, round(width * mask.height / mask.width)), Image.Resampling.LANCZOS)


def card(fonts, locale, index, splash):
    k = 2
    canvas = Image.new('RGB', (SIZE[0] * k, SIZE[1] * k), '#0a1017')
    draw = ImageDraw.Draw(canvas)
    ink, teal, amber, sub = '#f2f6fa', '#6cead9', '#ffc471', '#b1c3ce'
    cjk = {'zh-Hans': 'msyh', 'zh-Hant': 'msjh'}.get(locale)

    def txt(x, y, value, size, color=ink, weight=True, lang=True, mono=False, end=1194):
        path = ('consolab.ttf' if weight else 'consola.ttf') if mono else (
            cjk + ('bd.ttc' if weight else '.ttc') if lang and cjk else ('segoeuib.ttf' if weight else 'segoeui.ttf'))
        font = ImageFont.truetype(str(fonts / path), size * k)
        assert x + draw.textlength(value, font=font) / k < end, value
        draw.text((x * k, y * k), value, fill=color, font=font, anchor='lm')

    def line(coords, color, width=2):
        draw.line([(round(x * k), round(y * k)) for x, y in coords], fill=color, width=width * k, joint='curve')

    def disc(x, y, r, color):
        draw.ellipse([(v * k) for v in (x - r, y - r, x + r, y + r)], fill=color)

    def rect(box, r, color):
        draw.rounded_rectangle([v * k for v in box], radius=r * k, fill=color)

    title, errors, next_step, connect, tip = LANGS[locale]
    # The open, amber timing ring stops at a single downbeat.
    cx, cy = 1046, 318
    for radius in (82, 103, 136):
        draw.ellipse([v * k for v in (cx - radius, cy - radius, cx + radius, cy + radius)],
                     outline='#1b303b', width=k)
    for i in range(64):
        a = i * math.pi / 32 - math.pi / 2
        r = 127 if i % 4 == 0 else 118
        line([(cx + math.cos(a) * d, cy + math.sin(a) * d) for d in (110, r)],
             amber if 51 <= i <= 63 else '#47626d', 3 if i % 4 == 0 else 2)
    line([(cx, cy - 54), (cx + 54, cy + 39), (cx - 54, cy + 39), (cx, cy - 54)], amber, 5)
    disc(cx, cy - 54, 2.5, amber)
    rect((cx - 4, cy - 19, cx + 4, cy + 10), 4, amber)
    disc(cx, cy + 23, 4, amber)
    mark = original_mark(splash, 212 * k)
    canvas.paste('#ffffff', (84 * k, 74 * k - mark.height // 2, 296 * k, 74 * k - mark.height // 2 + mark.height), mark)
    txt(1063, 76, 'PRIME 4+', 27, sub, mono=True, end=1201)
    line([(84, 131), (1196, 131)], '#263845')
    rect((84, 197, 183, 246), 8, '#392c20')
    txt(108, 223, 'E0' + str(index + 1), 30, amber, mono=True)
    txt(209, 222, errors[index], 29, amber, end=901)
    txt(80, 318, title, 66, end=908)
    txt(84, 415, next_step, 28, sub, False, end=897)
    rect((84, 514, 1196, 732), 19, '#121f2a')
    txt(123, 560, connect, 25, sub, False)
    txt(121, 624, 'http://IP:8080/boot-error', 39, teal, mono=True)
    txt(123, 686, tip, 24, ink, False)
    return canvas.resize(SIZE, Image.Resampling.LANCZOS)


def make(fonts, out, splash, ffmpeg):
    out.mkdir(exist_ok=True, parents=True)
    with tempfile.TemporaryDirectory(dir=out) as tmp:
        work = Path(tmp)
        for index, rel in enumerate(('1280x800/stock.png', 'clips/prime4plus-still.png')):
            with Image.open(splash / rel) as photo:
                assert photo.size == SIZE
                photo.convert('RGB').save(work / f'{index:02}.png')
        for language, locale in enumerate(LANGS):
            for reason in range(3):
                page = card(fonts, locale, reason, splash)
                page.save(out / f'{locale}-E0{reason + 1}.png')
                page.save(work / f'{2 + language * 3 + reason:02}.png')
        file = 'prime4plus-boot-error.mp4'
        subprocess.run([ffmpeg, '-v', 'error', '-n', '-framerate', '1', '-i', str(work / '%02d.png'),
                        '-vf', 'scale=out_color_matrix=bt709:out_range=tv,format=yuv420p',
                        '-c:v', 'libx264', '-threads', '1', '-g', '14', '-bf', '0', '-crf', '16',
                        '-force_key_frames', '0,1,2,5,8,11', '-x264-params', 'ref=1:scenecut=0',
                        '-pix_fmt', 'yuv420p', '-colorspace', 'bt709', '-an', '-movflags', '+faststart',
                        str(work / file)], check=True)
        os.replace(work / file, out / file)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--fonts', type=Path, required=True)
    parser.add_argument('--out', type=Path, required=True)
    parser.add_argument('--ffmpeg', default='ffmpeg')
    parser.add_argument('--splash', type=Path, default=Path(__file__).resolve().parents[1] / 'ui-mod/icons/splash')
    args = parser.parse_args()
    make(args.fonts, args.out, args.splash, args.ffmpeg)
