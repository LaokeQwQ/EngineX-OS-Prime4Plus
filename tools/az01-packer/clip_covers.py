#!/usr/bin/env python3
"""Never shipped: draws the covers of the demo songs of clip_music.py, shapes and type only.  clip_covers.py <out dir>"""
import glob
import json
import os
import sys

import numpy as np
from PIL import Image, ImageDraw, ImageFilter, ImageFont

N = 2000


def rgb(h):
    return tuple(int(h[i:i + 2], 16) for i in (1, 3, 5))


def grad(stops, angle=90):
    y, x = np.mgrid[0:N, 0:N] / N
    a = np.deg2rad(angle)
    t = np.clip((x - .5) * np.cos(a) + (y - .5) * np.sin(a) + .5, 0, 1)
    ps = np.linspace(0, 1, len(stops))
    ch = [np.interp(t, ps, [rgb(s)[i] for s in stops]) for i in range(3)]
    return Image.fromarray(np.stack(ch, 2).astype(np.uint8))


def grain(im, amount=6, seed=1):
    a = np.asarray(im).astype(np.float32)
    n = np.random.default_rng(seed).normal(0, amount, (N // 2, N // 2, 1)).repeat(2, 0).repeat(2, 1)
    return Image.fromarray(np.clip(a + n, 0, 255).astype(np.uint8))


def slow_tide():
    im = grad(["#0b1e3f", "#224a7a", "#f2a07b", "#ffd9a8"])
    d = ImageDraw.Draw(im)
    d.ellipse([700, 760, 1300, 1360], fill="#fff1d6")
    cols = ["#1f6f8b", "#195a78", "#144a68", "#0f3854", "#0a2840"]
    for i, c in enumerate(cols):
        y0 = 1130 + i * 175
        x = np.arange(0, N + 20, 20)
        y = y0 + 60 * np.sin(x / 210 + i * 1.7) + 26 * np.sin(x / 90 + i)
        d.polygon([(0, N)] + list(zip(x.tolist(), y.tolist())) + [(N, N)], fill=c)
    return im


def lanterns():
    im = grad(["#1a1033", "#3b1c4f", "#6a2a52"])
    glow = Image.new("RGB", (N, N))
    g = ImageDraw.Draw(glow)
    spots = [(420, 620, 250), (1030, 380, 190), (1530, 760, 290), (800, 1230, 230), (1350, 1440, 160), (300, 1500, 170)]
    for x, y, r in spots:
        g.ellipse([x - r * 1.5, y - r * 1.5, x + r * 1.5, y + r * 1.5], fill="#a8481f")
    glow = glow.filter(ImageFilter.GaussianBlur(110))
    im = Image.fromarray(np.clip(np.asarray(im).astype(int) + np.asarray(glow), 0, 255).astype(np.uint8))
    d = ImageDraw.Draw(im)
    for x, y, r in spots:
        d.line([x, 0, x, y - r], fill="#2a1638", width=8)
        d.ellipse([x - r, y - r * .82, x + r, y + r * .82], fill="#ffb347")
        for k in range(-3, 4):
            w = r * abs(np.cos(k * .42))
            yy = y + r * .82 * np.sin(k * .42)
            d.line([x - w, yy, x + w, yy], fill="#e8863a", width=8)
        d.rectangle([x - r * .3, y - r * .9, x + r * .3, y - r * .76], fill="#40203f")
        d.rectangle([x - r * .3, y + r * .76, x + r * .3, y + r * .9], fill="#40203f")
    return im


def harbour():
    im = Image.new("RGB", (N, N), "#d9e2e4")
    d = ImageDraw.Draw(im, "RGBA")
    rg = np.random.default_rng(5)
    for i in range(26):
        x = 80 + i * 74
        h = 420 + 520 * abs(np.sin(i * .55)) + rg.uniform(0, 160)
        d.rectangle([x, 1200 - h, x + 60, 1200], fill=(18, 52, 64, 235 - i * 4))
        d.rectangle([x, 1215, x + 60, 1215 + h * .62], fill=(18, 52, 64, 95 - i * 2))
    d.ellipse([1240, 240, 1560, 560], fill="#e4572e")
    return im


def shop():
    im = Image.new("RGB", (N, N), "#f3c623")
    d = ImageDraw.Draw(im)
    for i in range(10):
        d.rectangle([i * 200, 260, i * 200 + 200, 760], fill="#e63946" if i % 2 else "#fffaf0")
        d.pieslice([i * 200, 660, i * 200 + 200, 860], 0, 180, fill="#e63946" if i % 2 else "#fffaf0")
    d.rectangle([0, 180, N, 270], fill="#1d3557")
    d.rectangle([200, 1000, 1180, 1800], fill="#1d3557")
    d.rectangle([260, 1060, 1120, 1740], fill="#a8dadc")
    d.polygon([(260, 1740), (760, 1060), (960, 1060), (460, 1740)], fill="#c9ecee")
    d.rectangle([1330, 1000, 1800, 2000], fill="#1d3557")
    d.ellipse([1690, 1470, 1750, 1530], fill="#f3c623")
    return im


def ferry():
    im = grad(["#020814", "#07203a", "#0e4a5c"])
    d = ImageDraw.Draw(im)
    rg = np.random.default_rng(3)
    for _ in range(170):
        x, y, r = rg.uniform(0, N), rg.uniform(0, 1000), rg.uniform(2, 6)
        d.ellipse([x - r, y - r, x + r, y + r], fill="#dfeef2")
    d.polygon([(280, 1180), (1740, 1180), (1560, 1420), (440, 1420)], fill="#f4f1de")
    d.rectangle([520, 1010, 1460, 1180], fill="#e9e4c9")
    d.rectangle([700, 860, 1240, 1010], fill="#f4f1de")
    d.rectangle([900, 640, 1040, 860], fill="#e07a5f")
    for i in range(8):
        d.ellipse([570 + i * 110, 1065, 630 + i * 110, 1125], fill="#ffd166")
    for i in range(14):
        w = 900 - i * 45
        y = 1470 + i * 38
        off = 60 * np.sin(i * 1.9)
        d.rounded_rectangle([1010 - w / 2 + off, y, 1010 + w / 2 + off, y + 14], 7, fill="#ffd166" if i % 3 == 0 else "#2b6f80")
    return im


def mirrorball():
    y, x = np.mgrid[0:N, 0:N].astype(np.float64)
    im = np.asarray(grad(["#ff5d8f", "#ff9770", "#ffd670"], 60)).astype(float)
    cx, cy, r = 1000, 1040, 640
    dx, dy = (x - cx) / r, (y - cy) / r
    inside = dx ** 2 + dy ** 2 < 1
    lat = np.arcsin(np.clip(dy, -1, 1))
    lon = np.arcsin(np.clip(dx / np.maximum(np.cos(lat), 1e-3), -1, 1))
    a, b = np.floor(lat * 9), np.floor(lon * 9)
    v = (np.sin(a * 12.9 + b * 78.2) * 43758.5) % 1
    pal = np.array([rgb(c) for c in ("#fdf0ff", "#c8b6ff", "#7b5ea7", "#5a3d7a", "#ffc8dd", "#a2d2ff")])
    ball = pal[(v * 6).astype(int)] * (1.05 - .45 * (dx * .5 + dy * .6))[..., None]
    edge = (np.abs(lat * 9 - np.round(lat * 9)) < .05) | (np.abs(lon * 9 - np.round(lon * 9)) < .05)
    ball[edge] *= .6
    im[inside] = ball[inside]
    out = Image.fromarray(np.clip(im, 0, 255).astype(np.uint8))
    ImageDraw.Draw(out).rectangle([985, 0, 1015, 405], fill="#5a3d7a")
    return out


def concrete():
    im = grain(Image.new("RGB", (N, N), "#c9b8a5"), 9)
    d = ImageDraw.Draw(im)
    d.ellipse([900, 260, 1700, 1060], fill="#e2725b")
    for x, w, h, c in ((100, 420, 1150, "#6d6875"), (480, 360, 820, "#8d8794"), (800, 520, 1380, "#4a4458"), (1280, 340, 940, "#7d7787"), (1580, 420, 1210, "#5b5568")):
        d.rectangle([x, N - h, x + w, N], fill=c)
        for r in range(int(h / 130)):
            for q in range(int(w / 110)):
                on = (r * 7 + q * 3 + x) % 5 == 0
                d.rectangle([x + 34 + q * 110, N - h + 50 + r * 130, x + 84 + q * 110, N - h + 120 + r * 130], fill="#ffd9a0" if on else "#3a3547")
    return im


def redearth():
    im = Image.new("RGB", (N, N), "#f2a65a")
    d = ImageDraw.Draw(im)
    cols = ["#f58549", "#eec170", "#c8553d", "#772f1a", "#f2a65a", "#588b8b", "#f58549", "#772f1a"]
    for i, c in enumerate(cols):
        r = 1500 - i * 185
        d.ellipse([1000 - r, 1250 - r, 1000 + r, 1250 + r], fill=c)
    d.rectangle([0, 1250, N, N], fill="#3d1a10")
    for i in range(11):
        d.polygon([(i * 200 - 100, 1430), (i * 200, 1300), (i * 200 + 100, 1430)], fill="#eec170")
        d.polygon([(i * 200, 1640), (i * 200 + 100, 1510), (i * 200 + 200, 1640)], fill="#c8553d")
    d.rectangle([0, 1720, N, 1760], fill="#588b8b")
    return im


def weather():
    im = grad(["#3a0ca3", "#7209b7", "#f72585", "#ffb5a7"])
    lay = Image.new("RGBA", (N, N))
    d = ImageDraw.Draw(lay)
    rg = np.random.default_rng(12)
    for row, a in ((1350, 120), (1550, 180), (1780, 255)):
        for i in range(16):
            x, r = i * 140 + rg.uniform(-50, 50), rg.uniform(130, 260)
            d.ellipse([x - r, row - r * .7, x + r, row + r], fill=(255, 255, 255, a))
        d.rectangle([0, row + 90, N, N], fill=(255, 255, 255, a))
    im.paste(lay, (0, 0), lay)
    d = ImageDraw.Draw(im)
    d.polygon([(1000, 330), (1360, 960), (640, 960)], outline="#ffffff", width=26)
    d.polygon([(1000, 520), (1200, 870), (800, 870)], fill="#ffffff")
    return im


def compass_disc():
    im = Image.new("RGB", (N, N), "#0d3b3e")
    d = ImageDraw.Draw(im)
    for r, w in ((820, 16), (740, 6), (420, 6)):
        d.ellipse([1000 - r, 1000 - r, 1000 + r, 1000 + r], outline="#e9d8a6", width=w)
    for i in range(72):
        a = i * np.pi / 36
        r0 = 640 if i % 6 == 0 else 700
        d.line([1000 + r0 * np.cos(a), 1000 + r0 * np.sin(a), 1000 + 735 * np.cos(a), 1000 + 735 * np.sin(a)], fill="#e9d8a6", width=14 if i % 6 == 0 else 6)
    for a, c, shift in ((-.9, "#ee9b00", (0, 0)), (-.9 + np.pi, "#94d2bd", (70, 90))):
        p = [(620, 0), (0, 95), (0, -95)]
        d.polygon([(1000 + shift[0] + x * np.cos(a) - y * np.sin(a), 1000 + shift[1] + x * np.sin(a) + y * np.cos(a)) for x, y in p], fill=c)
    d.ellipse([940, 940, 1060, 1060], fill="#ae2012")
    return im.resize((1560, 1560), Image.LANCZOS)


def compass():
    im = Image.new("RGB", (N, N), "#0d3b3e")
    im.paste(compass_disc(), (220, 410))
    return im


def arcade():
    im = grad(["#10002b", "#3c096c", "#ff6d9d", "#10002b"])
    d = ImageDraw.Draw(im)
    for i in range(500):
        f = i / 500
        c = tuple(int(a + (b - a) * f) for a, b in zip(rgb("#ffe45e"), rgb("#ff4d8d")))
        y = 420 + i * 1.6
        if i > 220 and (i // 32) % 2:
            continue
        w = np.sqrt(max(0, 400 ** 2 - (y - 820) ** 2))
        d.rectangle([1000 - w, y, 1000 + w, y + 2], fill=c)
    d.rectangle([0, 1200, N, N], fill="#10002b")
    for i in range(-16, 17):
        d.line([1000 + i * 60, 1200, 1000 + i * 420, N], fill="#00f5d4", width=8)
    for i in range(12):
        y = 1200 + 800 * (i / 11) ** 2.1
        d.line([0, y, N, y], fill="#00f5d4", width=8)
    return im


def ceiling():
    im = Image.new("RGB", (N, N), "#101010")
    d = ImageDraw.Draw(im)
    for i in range(15):
        k = i * 66
        d.rectangle([k, k, N - k, N - k * .55], outline="#c6ff00" if i % 3 else "#f5f5f5", width=22)
    d.rectangle([900, 960, 1100, 1160], fill="#c6ff00")
    d.rectangle([0, 1640, N, N], fill="#101010")
    return im


def tide_remix():
    im = slow_tide()
    a = np.asarray(im).astype(float)
    a = a[..., [2, 0, 1]]
    out = a.copy()
    for i in range(10):
        if i % 2:
            out[:, i * 200:(i + 1) * 200] = np.roll(a, 260, 0)[:, i * 200:(i + 1) * 200]
    return Image.fromarray(np.clip(out * 1.05, 0, 255).astype(np.uint8))


def rain():
    im = grad(["#5c6b73", "#9db4c0", "#c2dfe3"])
    d = ImageDraw.Draw(im)
    rg = np.random.default_rng(8)
    for _ in range(260):
        x, y, l = rg.uniform(-200, N), rg.uniform(-100, 1300), rg.uniform(70, 190)
        d.line([x, y, x + l * .28, y + l], fill="#e8f3f5", width=8)
    for i in range(17):
        x = i * 120
        d.polygon([(x, 1300), (x + 60, 1240), (x + 120, 1300), (x + 120, N), (x, N)], fill="#253237" if i % 2 else "#34474f")
    d.rectangle([1280, 1500, 1640, 1860], fill="#ffd166")
    d.rectangle([1450, 1500, 1470, 1860], fill="#253237")
    d.rectangle([1280, 1670, 1640, 1690], fill="#253237")
    return im


def platform():
    im = Image.new("RGB", (N, N), "#080c14")
    d = ImageDraw.Draw(im)
    for i in range(44):
        a = i / 43
        c = tuple(int(p + (q - p) * a) for p, q in zip(rgb("#00b4d8"), rgb("#f72585")))
        x = -200 + i * 54
        d.line([x, N, 1000 + (x - 1000) * .06, 640], fill=c, width=12)
    d.ellipse([820, 440, 1180, 800], fill="#f8f9fa")
    font = ImageFont.truetype(FONT_B, 280)
    d.text((1000, 612), "9", font=font, fill="#080c14", anchor="mm")
    return im


def honey():
    im = Image.new("RGB", (N, N), "#fff3d1")
    d = ImageDraw.Draw(im)
    r = 178
    cols = ["#ffb703", "#fb8500", "#ffd166", "#f4a259", "#264653"]
    for row in range(8):
        for q in range(8):
            x = q * r * 1.732 + (row % 2) * r * .866 - 60
            y = row * r * 1.5 - 40
            k = (row * 5 + q * 3 + (row * q) % 4) % 9
            if k > 6:
                continue
            c = cols[min(k, 4) if k != 5 else 0]
            d.polygon([(x + r * .93 * np.sin(j * np.pi / 3), y + r * .93 * np.cos(j * np.pi / 3)) for j in range(6)], fill=c)
    d.rectangle([0, 1640, N, N], fill="#fff3d1")
    return im


ART = [slow_tide, lanterns, harbour, shop, ferry, mirrorball, concrete, redearth, weather, compass, arcade, ceiling, tide_remix, rain, platform, honey]
TEXT = ["#ffffff", "#ffe3b8", "#12343f", "#1d3557", "#ffffff", "#ffffff", "#2b2636", "#ffe3b8", "#4a0d7a", "#e9d8a6", "#ffffff", "#f5f5f5", "#ffffff", "#ffffff", "#f8f9fa", "#264653"]
WHERE = ["t", "b", "b", "m", "t", "t", "t", "b", "b", "t", "t", "b", "t", "t", "t", "b"]


def find(names):
    for root in ("/usr/share/fonts",):
        for n in names:
            hit = glob.glob(root + "/**/" + n, recursive=True)
            if hit:
                return hit[0]
    raise SystemExit("no font")


FONT_B = find(["URWGothic-Demi.otf", "URWGothic-Demi.t1", "DejaVuSans-Bold.ttf"])
FONT_R = find(["URWGothic-Book.otf", "URWGothic-Book.t1", "DejaVuSans.ttf"])


def main():
    out = sys.argv[1]
    os.makedirs(out, exist_ok=True)
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    import clip_music as m
    sheet = Image.new("RGB", (4 * 330, 4 * 330), "white")
    for i, spec in enumerate(m.SONGS):
        im = grain(ART[i](), 4, i).convert("RGB")
        d = ImageDraw.Draw(im)
        title = spec["title"].replace(" (Halden Voss Remix)", "").upper()
        size = 150
        while ImageFont.truetype(FONT_B, size).getlength(title) > 1700:
            size -= 4
        big, small = ImageFont.truetype(FONT_B, size), ImageFont.truetype(FONT_R, 74)
        y = {"t": 130, "b": 1690, "m": 880}[WHERE[i]]
        sub = spec["artist"] + (" (Halden Voss Remix)" if "Remix" in spec["title"] else "")
        if WHERE[i] == "m":
            d.text((130, 40), title, font=ImageFont.truetype(FONT_B, 118), fill=TEXT[i])
            d.text((200, 1850), sub, font=small, fill=TEXT[i])
        else:
            d.text((130, y), title, font=big, fill=TEXT[i])
            d.text((134, y + size + 24), sub, font=small, fill=TEXT[i])
        im = im.resize((1000, 1000), Image.LANCZOS)
        im.save("%s/%02d-%s.jpg" % (out, i + 1, m.slug(spec["title"])), quality=90)
        sheet.paste(im.resize((320, 320), Image.LANCZOS), (5 + i % 4 * 330, 5 + i // 4 * 330))
    sheet.save(out + "/sheet.png")


if __name__ == "__main__":
    main()
