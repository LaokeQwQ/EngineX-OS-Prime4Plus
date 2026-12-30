#!/usr/bin/env python3
"""EngineX OS boot splash / recovery splash generator and splash.bin codec.

Pure standard library (zlib PNG I/O), so it runs anywhere python3 does.

The firmware splash partitions hold a raw 800x1280 portrait BGRA8888 framebuffer
(4,096,000 bytes). The 1280x800 landscape picture is rotated 90 degrees into it
(90 deg CCW on SC5000/SC6000 panels, or 90 deg CW — 180 degrees opposite — on
panels mounted the other way round such as PRIME 4 / PRIME 2 / Mixstream Pro).

  splash_tool.py render --preset enginex-logo --stock stock-splash.bin --version 5.4.0.4 --png out.png --bin splash.bin
  splash_tool.py render --preset enginex --stock stock-splash.bin --png out.png --bin splash.bin
  splash_tool.py render --preset enginex-recovery --stock stock-recoverysplash.bin --bin recoverysplash.bin
  splash_tool.py encode --input picture.png [--stock stock-splash.bin] --output splash.bin
  splash_tool.py decode --input splash.bin [--stock stock-splash.bin] --output picture.png

--stock takes the official picture (PNG, or the raw splash .bin/.payload) because
the engine icon, "engine" lettering, version digits and panel framebuffer
orientation are derived directly from it rather than redrawn or listed by model.
"""
import argparse
import hashlib
import math
import os
import struct
import sys
import zlib

W, H = 1280, 800
PORTRAIT_W, PORTRAIT_H = 800, 1280
BIN_SIZE = W * H * 4  # 0x3e8000
DEFAULT_ART = os.path.join(os.path.dirname(os.path.abspath(__file__)), "zito-splash-base.png")
DEFAULT_PORTRAIT_ART = os.path.join(os.path.dirname(os.path.abspath(__file__)), "zito-splash-base-portrait.png")
# The EngineX logo lockup: the start animation's first frame (prologue logo.png, opaque, full frame)
# with the grey prologue version strip stamped at the stock digits' place. The firmware splash,
# Engine's SplashScreen.png and the animation's first frame are this same picture.
_SPLASH_ICONS = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "ui-mod", "icons", "splash")
LOGO_ART = os.path.normpath(os.path.join(_SPLASH_ICONS, "1280x800", "logo.png"))
LOGO_PORTRAIT_ART = os.path.normpath(os.path.join(_SPLASH_ICONS, "800x1280", "logo.png"))
# (x, y, background) of the 220x100 prologue version strip on each layout.
PROLOGUE_STRIP_AT = {(W, H): (1060, 700, (10, 10, 10)), (PORTRAIT_W, PORTRAIT_H): (580, 1180, (0, 0, 0))}
# v2.1 version digits: light stock glyphs straight over picture (no dark corner box).
# Working box (280x140) extends past the 240x110 glyph strip (1040..1280, 690..800) so the
# sigma=7 px halo fades completely to zero inside the box with zero edge clipping.
VERSION_BOX = (1000, 660, 1280, 800)
VERSION_FG = (246, 241, 230)
VERSION_FG_ALPHA = 0.96
VERSION_SHADOW = (0, 0, 0)
VERSION_SHADOW_SIGMA = 1.6
VERSION_SHADOW_DY = 1
VERSION_SHADOW_ALPHA = 0.70
VERSION_HALO = (0, 0, 0)
VERSION_HALO_SIGMA = 7.0
VERSION_HALO_ALPHA = 0.30


# ---------------------------------------------------------------- PNG / bin I/O

def read_png(path):
    """Return (w, h, RGBA bytearray). 8-bit, non-interlaced PNGs only."""
    data = _read(path)
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        raise ValueError(f"{path}: not a PNG")
    pos, idat, hdr = 8, [], None
    while pos < len(data):
        n, kind = struct.unpack(">I4s", data[pos:pos + 8])
        chunk = data[pos + 8:pos + 8 + n]
        pos += 12 + n
        if kind == b"IHDR":
            hdr = struct.unpack(">IIBBBBB", chunk)
        elif kind == b"IDAT":
            idat.append(chunk)
        elif kind == b"IEND":
            break
    w, h, depth, ctype, _, _, interlace = hdr
    bpp = {0: 1, 2: 3, 4: 2, 6: 4}.get(ctype)
    if depth != 8 or bpp is None or interlace:
        raise ValueError(f"{path}: need 8-bit gray/RGB/RGBA non-interlaced PNG (depth={depth} type={ctype})")
    raw = zlib.decompress(b"".join(idat))
    stride = w * bpp
    prev = bytearray(stride)
    rows = []
    for y in range(h):
        o = y * (stride + 1)
        f, line = raw[o], bytearray(raw[o + 1:o + 1 + stride])
        if f == 1:
            for i in range(bpp, stride):
                line[i] = (line[i] + line[i - bpp]) & 255
        elif f == 2:
            for i in range(stride):
                line[i] = (line[i] + prev[i]) & 255
        elif f == 3:
            for i in range(stride):
                line[i] = (line[i] + ((line[i - bpp] if i >= bpp else 0) + prev[i]) // 2) & 255
        elif f == 4:
            for i in range(stride):
                a = line[i - bpp] if i >= bpp else 0
                b, c = prev[i], (prev[i - bpp] if i >= bpp else 0)
                pa, pb, pc = abs(b - c), abs(a - c), abs(a + b - 2 * c)
                line[i] = (line[i] + (a if pa <= pb and pa <= pc else b if pb <= pc else c)) & 255
        elif f != 0:
            raise ValueError(f"{path}: bad filter {f}")
        rows.append(line)
        prev = line
    out = bytearray(w * h * 4)
    for c in range(3):  # gray fans out to RGB
        src = c if ctype in (2, 6) else 0
        out[c::4] = b"".join(bytes(r[src::bpp]) for r in rows)
    out[3::4] = b"".join(bytes(r[bpp - 1::bpp]) for r in rows) if ctype in (4, 6) else b"\xff" * (w * h)
    return w, h, out


def write_png(path, w, h, rgba):
    """Write RGB when fully opaque, else RGBA."""
    opaque = rgba[3::4] == b"\xff" * (w * h)
    bpp = 3 if opaque else 4
    if opaque:
        px = bytearray(w * h * 3)
        for c in range(3):
            px[c::3] = rgba[c::4]
    else:
        px = rgba
    stride = w * bpp
    raw = b"".join(b"\x00" + bytes(px[y * stride:(y + 1) * stride]) for y in range(h))

    def chunk(kind, body):
        return struct.pack(">I", len(body)) + kind + body + struct.pack(">I", zlib.crc32(kind + body))

    os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
    with open(path, "wb") as f:
        f.write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 6 - 4 * opaque, 0, 0, 0))
                + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b""))


def encode_bin(w, h, rgba):
    """1280x800 RGBA -> 800x1280 BGRA framebuffer (rotated 90 deg CCW)."""
    if (w, h) != (W, H):
        raise ValueError(f"splash must be {W}x{H}, got {w}x{h}")
    out = bytearray(BIN_SIZE)
    step = H * 4
    for y in range(H):
        row = rgba[y * W * 4:(y + 1) * W * 4]
        # Source row y becomes framebuffer column y; x runs bottom-to-top, so
        # walking the column top-down (step = one portrait row) reads x reversed.
        for dst, src in ((0, 2), (1, 1), (2, 0), (3, 3)):
            out[y * 4 + dst::step] = row[src::4][::-1]
    return out


def decode_bin(data):
    if len(data) != BIN_SIZE:
        raise ValueError(f"splash bin must be {BIN_SIZE} bytes, got {len(data)}")
    rgba = bytearray(BIN_SIZE)
    step = H * 4
    for y in range(H):
        o = y * W * 4
        for dst, src in ((0, 2), (1, 1), (2, 0), (3, 3)):
            rgba[o + dst:o + W * 4:4] = data[y * 4 + src::step][::-1]
    return rgba


def _read(path):
    with open(path, "rb") as f:
        return f.read()


def _write(path, data):
    with open(path, "wb") as f:
        f.write(data)


def rotate_180(buf):
    """Rotate a 4-byte-per-pixel buffer (1280x800 RGBA or 800x1280 BGRA) by 180 degrees."""
    out = bytearray(len(buf))
    for c in range(4):
        out[c::4] = buf[c::4][::-1]
    return out


def is_rotated_180(rgba):
    """Return True when a decode_bin() 1280x800 RGBA stock frame is upside down (90 deg CW panel).

    Stock boot splashes carry the version string in the bottom-right corner while the
    opposite top-left corner is flat background; stock recovery splashes place the large
    update icon in the upper half above the single-line caption in the lower half.
    """
    red = rgba[0::4]
    bg = sorted((red[0], red[W - 1], red[(H - 1) * W], red[W * H - 1]))[1]
    br = sum(abs(red[y * W + x] - bg) for y in range(700, 790) for x in range(1080, 1270))
    tl = sum(abs(red[y * W + x] - bg) for y in range(10, 100) for x in range(10, 200))
    if br != tl:
        return tl > br
    upper = sum(abs(red[i] - bg) > 20 for i in range(0, W * (H // 2)))
    lower = sum(abs(red[i] - bg) > 20 for i in range(W * (H // 2), W * H))
    return lower > upper


def load_image(path):
    data = _read(path)
    if data[:8] != b"\x89PNG\r\n\x1a\n" and (path.endswith((".bin", ".payload")) or len(data) == BIN_SIZE):
        return W, H, decode_bin(data)
    return read_png(path)


def load_stock(path):
    """Load --stock as upright (w, h, rgba) plus whether the stock frame is rotated 180 degrees."""
    w, h, rgba = load_image(path)
    rot180 = (w, h) == (W, H) and is_rotated_180(rgba)
    if rot180:
        rgba = rotate_180(rgba)
    return w, h, rgba, rot180


# ---------------------------------------------------------------- drawing

def polygon(canvas, pts, grey):
    """Fill a convex polygon flat (half-plane distances: sharp corners, 1 px AA edges)."""
    area = sum(pts[i - 1][0] * p[1] - p[0] * pts[i - 1][1] for i, p in enumerate(pts))
    sgn = 1.0 if area > 0 else -1.0
    edges = []
    for i, (bx, by) in enumerate(pts):
        ax, ay = pts[i - 1]
        ln = math.hypot(bx - ax, by - ay)
        edges.append((ax, ay, -(by - ay) / ln * sgn, (bx - ax) / ln * sgn))
    for y in range(int(min(p[1] for p in pts)) - 1, int(max(p[1] for p in pts)) + 2):
        for x in range(int(min(p[0] for p in pts)) - 1, int(max(p[0] for p in pts)) + 2):
            a = min(nx * (x + 0.5 - ax) + ny * (y + 0.5 - ay) for ax, ay, nx, ny in edges) + 0.5
            if a <= 0:
                continue
            a = min(a, 1.0)
            o = (y * W + x) * 4
            for c in range(3):
                canvas[o + c] = int(canvas[o + c] + (grey - canvas[o + c]) * a + 0.5)


def blit(canvas, img, box, dx, dy=0):
    """Copy a stock rectangle unchanged (same background, so no seams)."""
    sw, _, px = img
    x0, y0, x1, y1 = box
    for y in range(y0, y1):
        s, d = (y * sw + x0) * 4, ((y + dy) * W + x0 + dx) * 4
        canvas[d:d + (x1 - x0) * 4] = px[s:s + (x1 - x0) * 4]


# Stock splash, bottom-right version text (5.3.0 and 5.4.0 art), rows 700-800, 8 px gaps.
# A stock slot may be copied only if its pixels are the expected glyph: each entry is
# (first column, end column, digest of the slot's RGB pixels as shipped in the official art).
# The 5, "." and 0 slots are pixel-identical in the 5.3.0 and 5.4.0 art (both panel
# orientations); the third slot holds a 3 in 5.3.0 but a 4 in 5.4.0, so the digit there is
# only reused when it really is the 3 (5.4.0.4 shipped "5.4.0.3" art that printed "5.4.0.4").
STOCK_GLYPHS = {
    "5": (1122, 1151, "7b2a282e74c29b80"),
    ".": (1158, 1166, "05d94175a30a577e"),
    "3": (1174, 1204, "00998baf7b35a4ca"),
    "0": (1228, 1258, "923e055ddd2255bd"),
}
VERSION_GLYPHS = {c: (a, b) for c, (a, b, _) in STOCK_GLYPHS.items()}
GLYPH_ROWS = (700, 800)


def slot_digest(stock, a, b):
    sw, _, px = stock
    y0, y1 = GLYPH_ROWS
    h = hashlib.sha256()
    for y in range(y0, y1):
        row = px[(y * sw + a) * 4:(y * sw + b) * 4]
        h.update(bytes(v for i, v in enumerate(row) if i & 3 != 3))
    return h.hexdigest()[:16]


def stock_slot(stock, c, glyphs=None):
    """(a, b) of the stock slot holding exactly the character c in this stock art, else None."""
    a, b, want = (glyphs or STOCK_GLYPHS)[c]
    return (a, b) if slot_digest(stock, a, b) == want else None


# Straight-stroke digits the stock art lacks, drawn to the stock metrics: 30 px wide,
# rows 727-774, ~6 px strokes, grey 126 (5.3.0.4 shipped "5.3.0.3" for want of a "4").
DIGIT_W, DIGIT_TOP, DIGIT_BOT, DIGIT_GREY = 30, 727, 775, 126
def _digit_two():
    """Sans-serif '2' matching DIGIT_W=30, DIGIT_TOP=727..DIGIT_BOT=775, ~6 px stroke."""
    cx, cy, r_out, r_in = 15.0, 742.0, 15.0, 9.0
    polys = []
    steps = 10
    a0, a1 = math.radians(190), math.radians(-25)
    for i in range(steps):
        t0 = a0 + (a1 - a0) * max(0.0, i - 0.08) / steps
        t1 = a0 + (a1 - a0) * (i + 1) / steps
        polys.append([
            (cx + r_out * math.cos(t0), cy - r_out * math.sin(t0)),
            (cx + r_out * math.cos(t1), cy - r_out * math.sin(t1)),
            (cx + r_in * math.cos(t1), cy - r_in * math.sin(t1)),
            (cx + r_in * math.cos(t0), cy - r_in * math.sin(t0)),
        ])
    polys.append([(22.7, 744.5), (28.9, 747.0), (8.0, 775.0), (0.5, 775.0)])
    polys.append([(0.0, 769.0), (30.0, 769.0), (30.0, 775.0), (0.0, 775.0)])
    return polys


def _arc(cx, cy, rx, ry, t, a0, a1, steps=12, lap=0.15):
    """Convex quads along an elliptical stroke of thickness t, angles in degrees (y down). lap: the part of a quad that lies on the one before it; under
    a pixel of it leaves specks at the joints."""
    polys, a0, a1 = [], math.radians(a0), math.radians(a1)
    for i in range(steps):
        t0 = a0 + (a1 - a0) * max(0.0, i - lap) / steps
        t1 = a0 + (a1 - a0) * (i + 1) / steps
        polys.append([(cx + rx * math.cos(t0), cy - ry * math.sin(t0)),
                      (cx + rx * math.cos(t1), cy - ry * math.sin(t1)),
                      (cx + (rx - t) * math.cos(t1), cy - (ry - t) * math.sin(t1)),
                      (cx + (rx - t) * math.cos(t0), cy - (ry - t) * math.sin(t0))])
    return polys


def _digit_three():
    """Sans-serif '3' for DIGIT_W=30, rows 727-775, ~6 px stroke: two stacked bowls."""
    return (_arc(14.5, 739.0, 14.5, 12.0, 6.0, 158, -90)
            + _arc(14.5, 760.5, 15.5, 14.5, 6.0, 90, -158)
            + [[(8.0, 748.0), (16.0, 748.0), (16.0, 754.0), (8.0, 754.0)]])


def _digit_six():
    """Sans-serif '6' for DIGIT_W=30, rows 727-775, ~6 px stroke: a round bowl and a stem that bends into it."""
    return (_arc(15.0, 760.0, 15.0, 15.0, 6.0, 0, 370, steps=24, lap=0.5)
            + _arc(30.0, 760.0, 30.0, 33.0, 6.0, 184, 104, lap=0.5))


def _digit_eight():
    """Sans-serif '8': the smaller bowl on top of the larger one."""
    return (_arc(15.0, 738.5, 13.0, 11.5, 6.0, 0, 370, steps=24, lap=0.5)
            + _arc(15.0, 760.5, 15.0, 14.5, 6.0, 0, 370, steps=24, lap=0.5))


def _digit_nine():
    """The '6' upside down."""
    return [[(DIGIT_W - x, DIGIT_TOP + DIGIT_BOT - y) for x, y in quad] for quad in _digit_six()]


DRAWN_GLYPHS = {
    "2": _digit_two(),
    "3": _digit_three(),
    "6": _digit_six(),
    "8": _digit_eight(),
    "9": _digit_nine(),
    "4": [[(18, 727), (24, 727), (24, 775), (18, 775)],             # stem
          [(0, 759), (30, 759), (30, 765), (0, 765)],               # bar
          [(18, 727), (24, 727), (6.5, 759), (0, 759)]],            # diagonal
    "1": [[(17, 727), (23, 727), (23, 775), (17, 775)],
          [(17, 727), (21, 731), (7, 741), (5, 736)]],
    "7": [[(0, 727), (30, 727), (30, 733), (0, 733)],
          [(23, 733), (30, 733), (14, 775), (7, 775)]],
}


def _stock_bg(stock):
    _, _, px = stock
    red = px[0::4]
    return sorted((red[0], red[W - 1], red[(H - 1) * W], red[W * H - 1]))[1]


def resolve_version_glyphs(stock, version, glyphs=None):
    """Validate every character of version against verified stock slots or DRAWN_GLYPHS."""
    glyphs = glyphs or STOCK_GLYPHS
    slots = {}
    for c in dict.fromkeys(version):
        slots[c] = stock_slot(stock, c, glyphs) if c in glyphs else None
        if slots[c] is None and c not in DRAWN_GLYPHS:
            why = ("the stock art has no such glyph" if c not in glyphs else
                   "the stock slot does not hold it (a different official splash?)")
            raise ValueError(f"cannot render version character {c!r}: {why}; "
                             "draw it in DRAWN_GLYPHS or use matching stock art")
    return slots


def _rasterize_polys_mask(polys, pen, box_x0, box_y0, bw, bh):
    """Anti-aliased coverage [0.0..1.0] for convex polygons translated by +pen into box."""
    cov = [0.0] * (bw * bh)
    for raw_pts in polys:
        pts = [(pen + x, y) for x, y in raw_pts]
        area = sum(pts[i - 1][0] * p[1] - p[0] * pts[i - 1][1] for i, p in enumerate(pts))
        sgn = 1.0 if area > 0 else -1.0
        edges = []
        for i, (bx, by) in enumerate(pts):
            ax, ay = pts[i - 1]
            ln = math.hypot(bx - ax, by - ay)
            edges.append((ax, ay, -(by - ay) / ln * sgn, (bx - ax) / ln * sgn))
        y_lo = max(box_y0, int(min(p[1] for p in pts)) - 1)
        y_hi = min(box_y0 + bh, int(max(p[1] for p in pts)) + 2)
        x_lo = max(box_x0, int(min(p[0] for p in pts)) - 1)
        x_hi = min(box_x0 + bw, int(max(p[0] for p in pts)) + 2)
        for y in range(y_lo, y_hi):
            row_o = (y - box_y0) * bw
            for x in range(x_lo, x_hi):
                a = min(nx * (x + 0.5 - ax) + ny * (y + 0.5 - ay) for ax, ay, nx, ny in edges) + 0.5
                if a > 0.0:
                    if a > 1.0:
                        a = 1.0
                    idx = row_o + (x - box_x0)
                    if a > cov[idx]:
                        cov[idx] = a
    return cov


def _version_coverage(stock, version, glyphs=None):
    """Return (x0, y0, bw, bh, cov) anti-aliased coverage for the bottom-right version string."""
    bx0, by0, bx1, by1 = VERSION_BOX
    bw, bh = bx1 - bx0, by1 - by0
    cov = [0.0] * (bw * bh)
    if not version:
        return bx0, by0, bw, bh, cov
    slots = resolve_version_glyphs(stock, version, glyphs)
    sw, _, px = stock
    bg = _stock_bg(stock)
    # Peak luminance across used stock slots (stock 5.3/5.4 is ~126; synthetic tests vary).
    slot_peaks = {}
    for c, sl in slots.items():
        if sl:
            a, b = sl
            pk = max(
                max(px[(y * sw + x) * 4:(y * sw + x) * 4 + 3])
                for y in range(GLYPH_ROWS[0], GLYPH_ROWS[1])
                for x in range(a, b)
            )
            slot_peaks[c] = max(bg + 1, pk)

    adv = lambda c: slots[c][1] - slots[c][0] if slots[c] else DIGIT_W
    width = sum(adv(c) for c in version) + 8 * (len(version) - 1)
    pen = 1258 - width
    for c in version:
        if slots[c]:
            a, b = slots[c]
            denom = float(slot_peaks[c] - bg)
            for y in range(max(by0, GLYPH_ROWS[0]), min(by1, GLYPH_ROWS[1])):
                row_o = (y - by0) * bw
                for x in range(a, b):
                    dx = pen + (x - a)
                    if bx0 <= dx < bx1:
                        o = (y * sw + x) * 4
                        v = max(px[o], px[o + 1], px[o + 2])
                        alpha = (v - bg) / denom
                        if alpha > 0.0:
                            if alpha > 1.0:
                                alpha = 1.0
                            idx = row_o + (dx - bx0)
                            if alpha > cov[idx]:
                                cov[idx] = alpha
        else:
            poly_cov = _rasterize_polys_mask(DRAWN_GLYPHS[c], pen, bx0, by0, bw, bh)
            for idx, alpha in enumerate(poly_cov):
                if alpha > cov[idx]:
                    cov[idx] = alpha
        pen += adv(c) + 8
    return bx0, by0, bw, bh, cov


def _gaussian_kernel_1d(sigma):
    if sigma <= 0.0:
        return [1.0]
    r = max(1, int(math.ceil(3.0 * sigma)))
    inv2 = -0.5 / (sigma * sigma)
    k = [math.exp(d * d * inv2) for d in range(-r, r + 1)]
    s = sum(k)
    return [v / s for v in k]


def _gaussian_blur(buf, bw, bh, sigma):
    """Separable 2D Gaussian blur over a float [0..1] buffer with clamp-to-edge borders."""
    k = _gaussian_kernel_1d(sigma)
    r = len(k) // 2
    if r == 0:
        return list(buf)
    tmp = [0.0] * (bw * bh)
    # Horizontal pass
    for y in range(bh):
        row = y * bw
        for x in range(bw):
            acc = 0.0
            for d in range(-r, r + 1):
                sx = x + d
                if sx < 0:
                    sx = 0
                elif sx >= bw:
                    sx = bw - 1
                acc += buf[row + sx] * k[d + r]
            tmp[row + x] = acc
    # Vertical pass
    out = [0.0] * (bw * bh)
    for y in range(bh):
        row = y * bw
        for x in range(bw):
            acc = 0.0
            for d in range(-r, r + 1):
                sy = y + d
                if sy < 0:
                    sy = 0
                elif sy >= bh:
                    sy = bh - 1
                acc += tmp[sy * bw + x] * k[d + r]
            out[row + x] = acc
    return out


def _version_layers(bw, bh, cov):
    """Return (halo, shadow, glyphs) float alpha maps matching v2.1 f2_version.py."""
    halo = [v * VERSION_HALO_ALPHA for v in _gaussian_blur(cov, bw, bh, VERSION_HALO_SIGMA)]
    sh_blur = _gaussian_blur(cov, bw, bh, VERSION_SHADOW_SIGMA)
    sh = [0.0] * (bw * bh)
    dy = VERSION_SHADOW_DY
    for y in range(bh):
        sy = y - dy
        if 0 <= sy < bh:
            s_row = sy * bw
            d_row = y * bw
            for x in range(bw):
                sh[d_row + x] = sh_blur[s_row + x] * VERSION_SHADOW_ALPHA
    gl = [v * VERSION_FG_ALPHA for v in cov]
    return halo, sh, gl


def _composite_version_layer(dst, dst_w, dst_h, dst_x0, dst_y0, bw, bh, cov):
    """Composite v2.1 halo -> shadow -> light glyphs over dst (opaque picture or empty RGBA)."""
    halo, sh, gl = _version_layers(bw, bh, cov)
    fg_r, fg_g, fg_b = VERSION_FG
    for y in range(bh):
        ty = dst_y0 + y
        if not (0 <= ty < dst_h):
            continue
        row = y * bw
        d_row = ty * dst_w
        for x in range(bw):
            tx = dst_x0 + x
            if not (0 <= tx < dst_w):
                continue
            idx = row + x
            ah, as_, ag = halo[idx], sh[idx], gl[idx]
            if ah <= 1e-5 and as_ <= 1e-5 and ag <= 1e-5:
                continue
            o = (d_row + tx) * 4
            da = dst[o + 3] / 255.0
            if da >= 0.999:
                # Opaque picture fast path (exact match to f2_version.composite).
                r, g, b = float(dst[o]), float(dst[o + 1]), float(dst[o + 2])
                if ah > 0.0:
                    inv = 1.0 - ah
                    r *= inv
                    g *= inv
                    b *= inv
                if as_ > 0.0:
                    inv = 1.0 - as_
                    r *= inv
                    g *= inv
                    b *= inv
                if ag > 0.0:
                    inv = 1.0 - ag
                    r = r * inv + fg_r * ag
                    g = g * inv + fg_g * ag
                    b = b * inv + fg_b * ag
                dst[o] = int(max(0.0, min(255.0, r + 0.5)))
                dst[o + 1] = int(max(0.0, min(255.0, g + 0.5)))
                dst[o + 2] = int(max(0.0, min(255.0, b + 0.5)))
            else:
                # Transparent RGBA overlay path (exact match to f2_version.rgba_layer).
                pr, pg, pb = dst[o] * da, dst[o + 1] * da, dst[o + 2] * da
                a = da
                for al, cr, cg, cb in ((ah, 0.0, 0.0, 0.0), (as_, 0.0, 0.0, 0.0), (ag, fg_r, fg_g, fg_b)):
                    if al > 0.0:
                        inv = 1.0 - al
                        pr = pr * inv + cr * al
                        pg = pg * inv + cg * al
                        pb = pb * inv + cb * al
                        a = a * inv + al
                if a > 1e-4:
                    dst[o] = int(max(0.0, min(255.0, pr / a)))
                    dst[o + 1] = int(max(0.0, min(255.0, pg / a)))
                    dst[o + 2] = int(max(0.0, min(255.0, pb / a)))
                    dst[o + 3] = int(max(0.0, min(255.0, a * 255.0 + 0.5)))


def render_version_overlay(stock, version, glyphs=None):
    """Return (w, h, RGBA bytearray) transparent bottom-right version badge matching render_splash."""
    _, _, bw, bh, cov = _version_coverage(stock, version, glyphs)
    out = bytearray(bw * bh * 4)
    if version:
        _composite_version_layer(out, bw, bh, 0, 0, bw, bh, cov)
    return bw, bh, out


def render_prologue_version(stock, version, glyphs=None):
    """Return (220, 100, RGBA bytearray) transparent grey-126 version strip for the 2D prologue
    (rows 700-800, cols 1060-1280 on landscape; shifted (-480, +480) to 580-800, 1180-1280 on portrait)."""
    bx0, by0, bw, bh, cov = _version_coverage(stock, version, glyphs)
    pw, ph = 220, 100
    ox, oy = 1060 - bx0, 700 - by0
    out = bytearray(pw * ph * 4)
    if not version:
        return pw, ph, out
    for y in range(ph):
        sy = oy + y
        if not (0 <= sy < bh):
            continue
        s_row = sy * bw
        d_row = y * pw
        for x in range(pw):
            sx = ox + x
            if not (0 <= sx < bw):
                continue
            a = cov[s_row + sx]
            if a <= 1e-4:
                continue
            o = (d_row + x) * 4
            out[o] = DIGIT_GREY
            out[o + 1] = DIGIT_GREY
            out[o + 2] = DIGIT_GREY
            out[o + 3] = int(max(0.0, min(255.0, a * 255.0 + 0.5)))
    return pw, ph, out


def stamp_prologue_strip(canvas, cw, ch, strip, x0, y0, bg_rgb):
    """Write the 220x100 prologue version strip, composited over bg_rgb and opaque, into an RGBA
    canvas at (x0, y0). build_packs.py stamps the prologue logo.png with this same function."""
    sw, sh, spx = strip
    br, bgc, bb = bg_rgb
    for y in range(sh):
        ty = y0 + y
        if not (0 <= ty < ch):
            continue
        for x in range(sw):
            tx = x0 + x
            if not (0 <= tx < cw):
                continue
            i = (y * sw + x) * 4
            a = spx[i + 3] / 255.0
            inv = 1.0 - a
            o = (ty * cw + tx) * 4
            canvas[o] = int(br * inv + spx[i] * a + 0.5)
            canvas[o + 1] = int(bgc * inv + spx[i + 1] * a + 0.5)
            canvas[o + 2] = int(bb * inv + spx[i + 2] * a + 0.5)
            canvas[o + 3] = 255
    return canvas


def render_logo_splash(stock, version, glyphs=None, portrait=False):
    """The EngineX lockup splash (1280x800, or 800x1280 for SYSTEM ONE): the start animation's
    first frame, i.e. the prologue logo.png with this version's grey digits."""
    w, h, px = read_png(LOGO_PORTRAIT_ART if portrait else LOGO_ART)
    canvas = bytearray(px)
    x0, y0, bg_rgb = PROLOGUE_STRIP_AT[(w, h)]
    return stamp_prologue_strip(canvas, w, h, render_prologue_version(stock, version, glyphs), x0, y0, bg_rgb)


def load_art(art=None, portrait=False):
    if art is None:
        art = DEFAULT_PORTRAIT_ART if portrait else DEFAULT_ART
    if isinstance(art, (str, os.PathLike)):
        w, h, px = read_png(str(art))
    else:
        w, h, px = art
    if (w, h) not in ((W, H), (PORTRAIT_W, PORTRAIT_H)):
        raise ValueError(f"splash art must be {W}x{H} or {PORTRAIT_W}x{PORTRAIT_H}, got {w}x{h}")
    return w, h, px


def render_splash(stock, version, glyphs=None, art=None, portrait=False):
    """Render the EngineX ŽITO v2.1 boot splash (1280x800 landscape or 800x1280 portrait),
    compositing light bottom-right version digits with soft halo+shadow straight over the picture."""
    aw, ah, art_px = load_art(art, portrait=portrait)
    canvas = bytearray(art_px)
    if version:
        _, _, bw, bh, cov = _version_coverage(stock, version, glyphs)
        _composite_version_layer(canvas, aw, ah, aw - bw, ah - bh, bw, bh, cov)
    return canvas


def render_recovery(stock):
    """The stock recovery screen as is: flat white icon, "Computer Update" and hint on black."""
    return bytearray(stock[2])


PRESETS = {
    "enginex": lambda stock, version, art=None: render_splash(stock, version, art=art),
    "enginex-recovery": lambda stock, version, art=None: render_recovery(stock),
    "enginex-logo": lambda stock, version, art=None: render_logo_splash(stock, version),
}


# ---------------------------------------------------------------- CLI

def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)
    r = sub.add_parser("render", help="generate a preset splash")
    r.add_argument("--preset", choices=sorted(PRESETS), required=True)
    r.add_argument("--stock", required=True, help="official splash of the same kind (PNG or raw .bin)")
    r.add_argument("--version", required=True, help="bottom-right version text (splash only; '' hides it)")
    r.add_argument("--art", default=None, help="1280x800 or 800x1280 base PNG for the enginex preset (default: zito-splash-base.png)")
    r.add_argument("--png", action="append", default=[], help="1280x800 PNG preview path (repeatable)")
    r.add_argument("--portrait-png", action="append", default=[], help="800x1280 portrait PNG preview path for SYSTEM ONE (repeatable)")
    r.add_argument("--bin", action="append", default=[], help="raw BGRA framebuffer path (repeatable)")
    r.add_argument("--version-png", action="append", default=[], help="transparent bottom-right version badge PNG (repeatable)")
    r.add_argument("--prologue-version-png", action="append", default=[], help="transparent 220x100 grey-126 prologue version strip PNG (repeatable)")
    for name in ("encode", "decode"):
        p = sub.add_parser(name, help=f"{name} PNG {'->' if name == 'encode' else '<-'} splash .bin")
        p.add_argument("--input", required=True)
        p.add_argument("--output", required=True)
        p.add_argument("--stock", help="official splash (.bin/.payload) to match panel orientation")
    args = ap.parse_args(argv)

    if args.cmd == "render":
        w, h, px, rot180 = load_stock(args.stock)
        if (w, h) != (W, H):
            ap.error(f"--stock must be {W}x{H}")
        try:
            canvas = PRESETS[args.preset]((w, h, px), args.version, art=args.art)
            portrait_canvas = (
                render_splash((w, h, px), args.version, portrait=True)
                if args.portrait_png and args.preset == "enginex"
                else render_logo_splash((w, h, px), args.version, portrait=True)
                if args.portrait_png and args.preset == "enginex-logo"
                else None
            )
            ver_img = render_version_overlay((w, h, px), args.version) if args.version_png else None
            pro_ver_img = render_prologue_version((w, h, px), args.version) if args.prologue_version_png else None
        except ValueError as e:
            sys.exit(f"splash_tool: {e}")
        aw, ah = (PORTRAIT_W, PORTRAIT_H) if len(canvas) == PORTRAIT_W * PORTRAIT_H * 4 and args.art and read_png(args.art)[:2] == (PORTRAIT_W, PORTRAIT_H) else (W, H)
        for p in args.png:
            write_png(p, aw, ah, canvas)
        for p in args.portrait_png:
            if portrait_canvas is None:
                ap.error("--portrait-png is only supported for --preset enginex and enginex-logo")
            write_png(p, PORTRAIT_W, PORTRAIT_H, portrait_canvas)
        for p in args.version_png:
            vw, vh, vpx = ver_img
            write_png(p, vw, vh, vpx)
        for p in args.prologue_version_png:
            pw, ph, ppx = pro_ver_img
            write_png(p, pw, ph, ppx)
        if args.bin:
            raw = encode_bin(aw, ah, canvas)
            if rot180:
                raw = rotate_180(raw)
            for p in args.bin:
                _write(p, raw)
        if not args.png and not args.portrait_png and not args.bin and not args.version_png and not args.prologue_version_png:
            ap.error("give --png, --portrait-png, --bin, --version-png, and/or --prologue-version-png")
    elif args.cmd == "encode":
        raw = encode_bin(*read_png(args.input))
        if args.stock and load_stock(args.stock)[3]:
            raw = rotate_180(raw)
        _write(args.output, raw)
    else:
        rgba = decode_bin(_read(args.input))
        if args.stock and load_stock(args.stock)[3]:
            rgba = rotate_180(rgba)
        write_png(args.output, W, H, rgba)
    return 0


if __name__ == "__main__":
    sys.exit(main())
