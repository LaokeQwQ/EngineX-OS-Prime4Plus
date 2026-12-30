import os
import struct
import sys
import tempfile
import unittest
import zlib
from unittest.mock import patch

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import splash_tool as st  # noqa: E402

W, H = st.W, st.H


def pattern():
    px = bytearray(W * H * 4)
    for i in range(W * H):
        px[i * 4:i * 4 + 4] = bytes(((i * 7) & 255, (i >> 3) & 255, (i * 13 + 5) & 255, 255))
    return px


def filtered_png(w, h, rgb):
    """RGB PNG whose rows cycle through filter types 0-4 (decoder coverage)."""
    stride, prev, raw = w * 3, bytearray(w * 3), b""
    for y in range(h):
        line, f = rgb[y * stride:(y + 1) * stride], y % 5
        out = bytearray(stride)
        for i in range(stride):
            a = line[i - 3] if i >= 3 else 0
            b, c = prev[i], (prev[i - 3] if i >= 3 else 0)
            pa, pb, pc = abs(b - c), abs(a - c), abs(a + b - 2 * c)
            pred = [0, a, b, (a + b) // 2, a if pa <= pb and pa <= pc else b if pb <= pc else c][f]
            out[i] = (line[i] - pred) & 255
        raw += bytes([f]) + bytes(out)
        prev = line

    def chunk(k, d):
        return struct.pack(">I", len(d)) + k + d + struct.pack(">I", zlib.crc32(k + d))
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b""))


def fake_stock(bg):
    """White blocks where the stock art sits, so presets can be rendered without firmware."""
    px = bytearray([bg, bg, bg, 255] * (W * H))
    for x0, y0, x1, y1 in ((180, 330, 280, 465), (360, 366, 910, 426), (960, 345, 1100, 451),
                           (590, 265, 690, 405), (440, 522, 840, 538)) + tuple(
            (a, 727, b, 774) for a, b in st.VERSION_GLYPHS.values()):
        for y in range(y0, y1):
            px[(y * W + x0) * 4:(y * W + x1) * 4] = b"\xff\xff\xff\xff" * (x1 - x0)
    return W, H, px


_REAL_GLYPHS = dict(getattr(st, "STOCK_GLYPHS", {}))


def setUpModule():
    # The official digest table cannot match synthetic art: reference the fake stock's own slots.
    px = fake_stock(10)
    st.STOCK_GLYPHS = {c: (a, b, st.slot_digest(px, a, b)) for c, (a, b, _) in _REAL_GLYPHS.items()}


def tearDownModule():
    st.STOCK_GLYPHS = _REAL_GLYPHS


SHADE = {"5": 200, ".": 210, "3": 220, "0": 230, "4": 171}


def layout_stock(slots):
    """Synthetic splash whose bottom-right text slots hold distinct flat shades.
    slots: [(char, first col, end col)]; the shade says which glyph the slot holds."""
    px = bytearray([10, 10, 10, 255] * (W * H))
    for c, a, b in slots:
        for y in range(727, 775):
            px[(y * W + a) * 4:(y * W + b) * 4] = bytes((SHADE[c],) * 3 + (255,)) * (b - a)
    return W, H, px


# 5.3.0 art reads "5.3.0"; 5.4.0 art reads "5.4.0" and its third glyph (a 4) is wider.
ART_530 = [("5", 1122, 1151), (".", 1158, 1166), ("3", 1174, 1204), (".", 1212, 1220), ("0", 1228, 1258)]
ART_540 = [("5", 1122, 1151), (".", 1158, 1166), ("4", 1173, 1206), (".", 1212, 1220), ("0", 1228, 1258)]


def flat_art(r=10, g=10, b=10):
    return W, H, bytearray([r, g, b, 255] * (W * H))


class StockSlotsNeverReusedForAnotherDigit(unittest.TestCase):
    def setUp(self):
        ref = layout_stock(ART_530)
        self.saved = st.STOCK_GLYPHS
        st.STOCK_GLYPHS = {c: (a, b, st.slot_digest(ref, a, b))
                           for c, a, b in ART_530 if c != "." or a == 1158}

    def tearDown(self):
        st.STOCK_GLYPHS = self.saved

    def test_540_art_does_not_print_its_4_as_a_3(self):
        stock = layout_stock(ART_540)
        slots = st.resolve_version_glyphs(stock, "5.4.0.3")
        self.assertIsNone(slots["3"])  # 5.4.0 holds a 4 at slot 3, so never reuse it
        self.assertIsNone(slots["4"])
        c = st.render_splash(stock, "5.4.0.3", art=flat_art(10, 10, 10))
        at = lambda x, y: c[(y * W + x) * 4]  # noqa: E731
        # Drawn '3' at right edge (1228..1258) is open on the left upper/lower, unlike a solid stock block
        self.assertGreater(at(1243, 751), 220)  # middle bar of drawn '3' (light v2.1 cream glyph)
        self.assertLessEqual(at(1232, 741), 10) # open left upper (dark halo/bg)
        self.assertLessEqual(at(1232, 762), 10) # open left lower

    def test_540_art_still_uses_stock_5_dot_0(self):
        slots = st.resolve_version_glyphs(layout_stock(ART_540), "5.4.0.3")
        self.assertEqual(slots["5"], (1122, 1151))
        self.assertEqual(slots["."], (1158, 1166))
        self.assertEqual(slots["0"], (1228, 1258))
        self.assertIsNone(slots["3"])

    def test_530_art_still_reuses_its_real_3(self):
        slots = st.resolve_version_glyphs(layout_stock(ART_530), "5.4.0.3")
        self.assertEqual(slots["3"], (1174, 1204))
        c = st.render_splash(layout_stock(ART_530), "5.3.0", art=flat_art(10, 10, 10))
        self.assertGreater(c[(750 * W + 1243) * 4], 220)

    def test_wrong_slot_content_fails_loudly(self):
        bad = [("4" if t == "5" else t, a, b) for t, a, b in ART_540]  # a 4 where the 5 belongs
        with self.assertRaises(ValueError) as cm:
            st.render_splash(layout_stock(bad), "5.4.0.3")
        self.assertIn("'5'", str(cm.exception))

    def test_cli_exits_non_zero_with_message(self):
        with tempfile.TemporaryDirectory() as d:
            stock = os.path.join(d, "stock.bin")
            st._write(stock, st.encode_bin(W, H, layout_stock(ART_540)[2]))
            for char in ("x", "6"):
                with self.subTest(char=char), patch.dict(st.DRAWN_GLYPHS):
                    if char == "6":  # Simulate an incomplete glyph table, as on the original release.
                        del st.DRAWN_GLYPHS[char]
                    with self.assertRaises(SystemExit) as cm:
                        st.main(["render", "--preset", "enginex", "--stock", stock, "--version", "5.4.0." + char,
                                 "--bin", os.path.join(d, "o.bin")])
                    self.assertIn(repr(char), str(cm.exception.code))
                    self.assertFalse(os.path.exists(os.path.join(d, "o.bin")))

    def test_all_digits_and_540_stock_versions(self):
        # The 5.4.0 art has a 4 instead of a 3. Every release digit must still be distinct.
        stock, art = layout_stock(ART_540), flat_art()
        patches = set()
        for digit in "0123456789":
            with self.subTest(digit=digit):
                canvas = st.render_splash(stock, "5.4.0." + digit, art=art)
                pixels = bytes(canvas[(y * W + x) * 4] for y in range(727, 775) for x in range(1228, 1258))
                self.assertGreater(max(pixels), 200)
                self.assertLessEqual(max(pixels), 246)
                patches.add(pixels)
        self.assertEqual(len(patches), 10)

    def test_no_version_number_waits_for_a_digit(self):
        # 5.4.0.6 was refused for want of a 6. Lit and dark places of 6, 8 and 9, 30 pixels wide, rows 727 to 774.
        places = {
            "6": ([(10, 740), (22, 731), (15, 748), (3, 760), (27, 760), (15, 772)], [(15, 760), (27, 740), (4, 731)]),
            "8": ([(15, 730), (4, 738), (26, 738), (15, 748), (3, 760), (27, 760), (15, 772)], [(15, 738), (15, 760)]),
            "9": ([(15, 730), (3, 742), (27, 742), (15, 754), (20, 762), (8, 771)], [(15, 742), (3, 762), (26, 771)]),
        }
        for art in (ART_540, ART_530):
            for d in "0123456789":
                st.resolve_version_glyphs(layout_stock(art), "5.4.0." + d)
        for d, (lit, dark) in places.items():
            c = st.render_splash(layout_stock(ART_540), "5.4.0." + d, art=flat_art(10, 10, 10))
            at = lambda x, y: c[(y * W + 1228 + x) * 4]  # noqa: E731
            for x, y in lit:
                self.assertGreater(at(x, y), 160, (d, x, y))
            for x, y in dark:
                self.assertLessEqual(at(x, y), 10, (d, x, y))
            self.assertLessEqual(max(at(x, y) for x in range(30) for y in (*range(700, 725), *range(777, 799))), 10, d)

    def test_drawn_3_is_a_3(self):
        c = st.render_splash(layout_stock(ART_540), "3", art=flat_art(10, 10, 10))
        at = lambda x, y: c[(y * W + x) * 4]  # noqa: E731
        x0 = 1258 - 30
        self.assertGreater(at(x0 + 15, 730), 160)       # top arc
        self.assertGreater(at(x0 + 12, 751), 220)       # middle bar
        self.assertGreater(at(x0 + 15, 772), 180)       # bottom arc
        self.assertLessEqual(at(x0 + 4, 741), 10)       # open on the left, upper
        self.assertLessEqual(at(x0 + 4, 762), 10)       # open on the left, lower
        self.assertGreater(at(x0 + 27, 740), 180)       # right side, upper
        self.assertGreater(at(x0 + 27, 763), 180)       # right side, lower


class Codec(unittest.TestCase):
    def test_bin_layout(self):
        px = pattern()
        data = st.encode_bin(W, H, px)
        self.assertEqual(len(data), 4096000)
        for x, y in ((0, 0), (1279, 799), (10, 20), (1279, 0), (0, 799)):
            r, g, b, a = px[(y * W + x) * 4:(y * W + x) * 4 + 4]
            o = ((1279 - x) * 800 + y) * 4  # x_rot = y, y_rot = 1279 - x, 800-wide rows
            self.assertEqual(tuple(data[o:o + 4]), (b, g, r, a), (x, y))
        self.assertEqual(st.decode_bin(data), px)

    def test_bad_sizes(self):
        with self.assertRaises(ValueError):
            st.decode_bin(b"\0" * 100)
        with self.assertRaises(ValueError):
            st.encode_bin(800, 1280, bytearray(st.BIN_SIZE))

    def test_png_filters_and_cli_roundtrip(self):
        w, h = 7, 11
        rgb = bytes((i * 37 + 11) & 255 for i in range(w * h * 3))
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "f.png")
            with open(p, "wb") as f:
                f.write(filtered_png(w, h, rgb))
            _, _, rgba = st.read_png(p)
            self.assertEqual(bytes(rgba[0::4] + rgba[1::4]), bytes(rgb[0::3] + rgb[1::3]))
            self.assertEqual(bytes(rgba[2::4]), bytes(rgb[2::3]))

            src, binf, back = (os.path.join(d, n) for n in ("a.png", "a.bin", "b.png"))
            px = pattern()
            px[3] = 128  # one translucent pixel forces the RGBA path
            st.write_png(src, W, H, px)
            st.main(["encode", "--input", src, "--output", binf])
            st.main(["decode", "--input", binf, "--output", back])
            self.assertEqual(os.path.getsize(binf), 4096000)
            self.assertEqual(st.read_png(back)[2], px)


class Presets(unittest.TestCase):
    def test_splash_uses_zito_art_and_composites_version_cleanly(self):
        base_w, base_h, base_px = st.load_art()
        self.assertEqual((base_w, base_h), (W, H))
        c = st.render_splash(fake_stock(10), "5.3.0.3")
        at = lambda buf, x, y: tuple(buf[(y * W + x) * 4:(y * W + x) * 4 + 4])  # noqa: E731
        # Center wheat field comes from ŽITO v2.1 art (golden wheat, not flat #0a0a0a black).
        self.assertEqual(at(c, 640, 200), at(base_px, 640, 200))
        self.assertGreater(at(c, 640, 200)[0], 120)
        self.assertGreater(at(c, 640, 200)[1], 90)
        # No dark corner patch: bottom-right is road/picture right up to the corner (luma > 30).
        self.assertGreater(at(base_px, 1200, 750)[0], 30)
        # Light digits sit straight over the picture with soft dark shadow/halo around them.
        c_bright = st.render_splash(fake_stock(10), "5.3.0.3", art=flat_art(180, 180, 180))
        self.assertGreater(at(c_bright, 1243, 750)[0], 235)  # warm cream glyph over bright bg
        self.assertLess(at(c_bright, 1243, 777)[0], 170)     # soft dark drop shadow below glyph
        # "5.3.0.3" rendered bottom-right: 7 glyph blocks, last ends at x=1257.
        c_flat = st.render_splash(fake_stock(10), "5.3.0.3", art=flat_art(10, 10, 10))
        lit = [c_flat[(750 * W + x) * 4] > 120 for x in range(1000, 1280)]
        self.assertEqual(sum(a and not b for a, b in zip(lit, [False] + lit)), 7)
        self.assertEqual(max(i for i, v in enumerate(lit) if v) + 1000, 1257)
        self.assertEqual(len(st.encode_bin(W, H, c)), 4096000)

    def test_portrait_splash_renders_800x1280_with_bottom_right_digits(self):
        pw, ph, pbase = st.load_art(portrait=True)
        self.assertEqual((pw, ph), (800, 1280))
        pc = st.render_splash(fake_stock(10), "5.4.0.5", portrait=True)
        self.assertEqual(len(pc), 800 * 1280 * 4)
        # Digits shifted by (-480, +480) to bottom-right of 800x1280 (right edge x=777, y~1230).
        lit = [pc[(1230 * pw + x) * 4] > 180 for x in range(520, 800)]
        self.assertEqual(max(i for i, v in enumerate(lit) if v) + 520, 777)

    def test_version_overlay_png_is_transparent_outside_glyphs(self):
        vw, vh, vpx = st.render_version_overlay(fake_stock(10), "5.4.0.5")
        self.assertEqual((vw, vh), (280, 140))
        # Top-left corner of the 280x140 box is fully transparent; glyph stroke has high alpha.
        self.assertEqual(vpx[3], 0)
        self.assertGreaterEqual(max(vpx[3::4]), 240)
        with tempfile.TemporaryDirectory() as d:
            stock = os.path.join(d, "stock.bin")
            ver_png = os.path.join(d, "ver.png")
            por_png = os.path.join(d, "portrait.png")
            st._write(stock, st.encode_bin(W, H, fake_stock(10)[2]))
            st.main(["render", "--preset", "enginex", "--stock", stock, "--version", "5.4.0.5",
                     "--version-png", ver_png, "--portrait-png", por_png])
            rw, rh, rpx = st.read_png(ver_png)
            self.assertEqual((rw, rh), (280, 140))
            self.assertEqual(rpx, vpx)
            self.assertEqual(st.read_png(por_png)[:2], (800, 1280))

    def test_recovery(self):
        stock = fake_stock(0)
        self.assertEqual(st.render_recovery(stock), stock[2])  # stock screen kept as is

    def test_drawn_digits(self):
        # 5.3.0.4 shipped a splash reading "5.3.0.3": the stock art has no "4".
        c = st.render_splash(fake_stock(10), "5.3.0.4", art=flat_art(10, 10, 10))
        at = lambda x, y: c[(y * W + x) * 4]  # noqa: E731
        lit = [at(x, 762) > 120 for x in range(1000, 1280)]  # the 4's bar row
        self.assertEqual(sum(a and not b for a, b in zip(lit, [False] + lit)), 7)
        self.assertEqual(max(i for i, v in enumerate(lit) if v) + 1000, 1257)
        self.assertGreater(at(1249, 740), 200)              # 4: stem
        self.assertLessEqual(at(1238, 735), 10)             # 4: open left of the diagonal
        self.assertLessEqual(max(c[(y * W + x) * 4] for x in range(1228, 1258) for y in range(720, 780)), 246)
        for v in ("5.3.0.1", "5.3.0.7", "5.4.1.7", "5.4.0.1", "5.4.0.2", "5.4.0.5"):
            st.render_splash(fake_stock(10), v)

        c2 = st.render_splash(fake_stock(10), "5.4.0.2", art=flat_art(10, 10, 10))
        at2 = lambda x, y: c2[(y * W + x) * 4]  # noqa: E731
        self.assertGreater(at2(1243, 730), 200)             # 2: top arc
        self.assertLessEqual(at2(1243, 742), 10)            # 2: hollow bowl
        self.assertGreater(at2(1243, 771), 200)             # 2: bottom bar
        self.assertLessEqual(max(at2(x, y) for x in range(1228, 1258) for y in range(727, 775)), 246)
        self.assertLessEqual(max(at2(x, y) for x in range(1228, 1258) for y in range(700, 725)), 10)
        self.assertLessEqual(max(at2(x, y) for x in range(1228, 1258) for y in range(777, 799)), 10)

    def test_unknown_version_glyph(self):
        with self.assertRaises(ValueError):
            st.render_splash(fake_stock(10), "5.3.x")
        with self.assertRaises(SystemExit):  # no stale default version
            st.main(["render", "--preset", "enginex", "--stock", "x.bin", "--bin", "y.bin"])

    def test_rotated_stock_orientation_preserved_226(self):
        # #226: PRIME 4 / PRIME 2 / Mixstream Pro store their 800x1280 splash and
        # recoverysplash partitions rotated 90 deg CW (180 deg opposite SC5000/SC6000's
        # 90 deg CCW). Orientation must come from --stock itself, with no model list,
        # while --png (for UI pack img/SplashScreen.png) stays upright and 90 deg CCW
        # splashes stay byte-for-byte unchanged.
        def flip180(buf):
            out = bytearray(len(buf))
            for c in range(4):
                out[c::4] = buf[c::4][::-1]
            return out

        stock = fake_stock(10)
        ccw_stock = st.encode_bin(W, H, stock[2])
        cw_stock = flip180(ccw_stock)

        rec_px = bytearray([0, 0, 0, 255] * (W * H))
        for x0, y0, x1, y1 in ((590, 265, 690, 405), (440, 522, 840, 538)):
            for y in range(y0, y1):
                rec_px[(y * W + x0) * 4:(y * W + x1) * 4] = b"\xff\xff\xff\xff" * (x1 - x0)
        cw_rec = flip180(st.encode_bin(W, H, rec_px))

        with tempfile.TemporaryDirectory() as d:
            p = lambda name: os.path.join(d, name)  # noqa: E731
            st._write(p("ccw.bin"), ccw_stock)
            st._write(p("cw.bin"), cw_stock)
            st._write(p("cw-rec.bin"), cw_rec)

            st.main(["render", "--preset", "enginex", "--stock", p("ccw.bin"),
                     "--version", "5.3.0.4", "--png", p("ccw.png"), "--bin", p("out-ccw.bin")])
            st.main(["render", "--preset", "enginex", "--stock", p("cw.bin"),
                     "--version", "5.3.0.4", "--png", p("cw.png"), "--bin", p("out-cw.bin")])

            # UI pack PNG stays upright and identical regardless of panel framebuffer orientation.
            self.assertEqual(st.read_png(p("cw.png"))[2], st.read_png(p("ccw.png"))[2])
            # 90 deg CCW group stays byte-for-byte identical.
            want_ccw = bytes(st.encode_bin(W, H, st.render_splash(stock, "5.3.0.4")))
            self.assertEqual(st._read(p("out-ccw.bin")), want_ccw)
            # 90 deg CW group matches its stock panel orientation (exact 180 deg rotation).
            self.assertEqual(st._read(p("out-cw.bin")), bytes(flip180(want_ccw)))

            # decode --stock normalizes a matching splash (.bin or .payload) to upright and exposes a mis-oriented one.
            st._write(p("cw.payload"), cw_stock)
            st.main(["decode", "--input", p("out-cw.bin"), "--stock", p("cw.payload"), "--output", p("dec-ok.png")])
            self.assertEqual(st.read_png(p("dec-ok.png"))[2], st.read_png(p("ccw.png"))[2])
            st.main(["decode", "--input", p("out-ccw.bin"), "--stock", p("cw.payload"), "--output", p("dec-bad.png")])
            self.assertEqual(st.read_png(p("dec-bad.png"))[2], flip180(st.read_png(p("ccw.png"))[2]))

            # encode --stock preserves stock orientation as well.
            st.main(["encode", "--input", p("ccw.png"), "--stock", p("cw.bin"), "--output", p("enc-cw.bin")])
            self.assertEqual(st._read(p("enc-cw.bin")), bytes(flip180(want_ccw)))

            # Recovery preset preserves 90 deg CW .bin byte-for-byte and writes upright .png.
            st.main(["render", "--preset", "enginex-recovery", "--stock", p("cw-rec.bin"),
                     "--version", "", "--png", p("rec.png"), "--bin", p("out-rec.bin")])
            self.assertEqual(st._read(p("out-rec.bin")), bytes(cw_rec))
            self.assertEqual(st.read_png(p("rec.png"))[2], rec_px)

        # build-release.sh renders each official group's own EngineX lockup splash.bin (from that group's
        # stock splash, so its panel orientation is kept) and repacks it; the recovery splash stays stock.
        # 5.4.0.4: the maintainer reverted 8a2bd3cf4 so the deck shows EngineX from power-on.
        repo = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
        with open(os.path.join(repo, "tools", "az01-packer", "build-release.sh"), encoding="utf-8") as f:
            script = f.read()
        self.assertIn("$FW/$base-$BASE-Update.img", script)
        self.assertIn("$WORK/$base-splash.bin", script)
        self.assertNotIn('--splash "$WORK/splash.bin"', script)
        build_fn = script.split("build()", 1)[1]
        self.assertIn('render --preset enginex-logo --stock "$WORK/$base-stock-splash.bin"', build_fn)
        self.assertIn('--splash "$WORK/$base-splash.bin"', build_fn)
        self.assertNotIn("--recoverysplash", build_fn)
        self.assertIn("tools/splash/splash_tool.py render --preset enginex-logo", script.split("build()", 1)[0])

    def test_logo_preset_is_the_start_animation_first_frame(self):
        # The firmware splash, Engine's SplashScreen.png and the animation's first frame are one picture:
        # the prologue logo.png with this version's grey digits (5.4.0.4: the animation opens on it).
        stock = fake_stock(10)
        for portrait, art, (x0, y0, bg) in ((False, st.LOGO_ART, (1060, 700, (10, 10, 10))),
                                            (True, st.LOGO_PORTRAIT_ART, (580, 1180, (0, 0, 0)))):
            aw, ah, apx = st.read_png(art)
            got = st.render_logo_splash(stock, "5.4.0.4", portrait=portrait)
            self.assertEqual(len(got), aw * ah * 4)
            # outside the version strip it is the logo art, byte for byte
            for y in (0, y0 - 1, ah - 1):
                for x in (0, x0 - 1, aw // 2):
                    o = (y * aw + x) * 4
                    self.assertEqual(got[o:o + 4], apx[o:o + 4], (portrait, x, y))
            # the strip carries grey digits over the stage colour
            strip = st.render_prologue_version(stock, "5.4.0.4")
            ref = st.stamp_prologue_strip(bytearray(apx), aw, ah, strip, x0, y0, bg)
            self.assertEqual(bytes(got), bytes(ref))
            lit = sum(1 for y in range(y0, ah) for x in range(x0, aw) if got[(y * aw + x) * 4] > 60)
            self.assertGreater(lit, 300, "version digits missing")
        with tempfile.TemporaryDirectory() as d:
            st._write(os.path.join(d, "stock.bin"), st.encode_bin(W, H, stock[2]))
            st.main(["render", "--preset", "enginex-logo", "--stock", os.path.join(d, "stock.bin"), "--version", "5.4.0.4",
                     "--png", os.path.join(d, "l.png"), "--portrait-png", os.path.join(d, "p.png"), "--bin", os.path.join(d, "l.bin")])
            lw, lh, lpx = st.read_png(os.path.join(d, "l.png"))
            self.assertEqual((lw, lh), (W, H))
            self.assertEqual(bytes(lpx), bytes(st.render_logo_splash(stock, "5.4.0.4")))
            self.assertEqual(st.read_png(os.path.join(d, "p.png"))[:2], (st.PORTRAIT_W, st.PORTRAIT_H))
            self.assertEqual(st._read(os.path.join(d, "l.bin")), bytes(st.encode_bin(W, H, lpx)))



if __name__ == "__main__":
    unittest.main()
