import os
import struct
import sys
import tempfile
import unittest
import zlib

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
            open(p, "wb").write(filtered_png(w, h, rgb))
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
    def test_splash(self):
        c = st.render_splash(fake_stock(10), "5.3.0.3")
        at = lambda x, y: tuple(c[(y * W + x) * 4:(y * W + x) * 4 + 4])  # noqa: E731
        self.assertEqual(at(0, 0), (10, 10, 10, 255))
        self.assertEqual(at(640, 200), (10, 10, 10, 255))
        self.assertEqual(at(1031, 396), (255, 255, 255, 255))  # x crossing (shifted right by 28)
        self.assertEqual(at(1031, 370), (10, 10, 10, 255))     # open between the x arms
        self.assertEqual(at(1100, 445), (10, 10, 10, 255))     # stock "dj" descender not copied
        self.assertGreater(at(260, 440)[0], 60)                # icon kept
        # "5.3.0.3" right-aligned from stock glyphs: 7 blocks, last ends at x=1257
        lit = [at(x, 750)[0] > 60 for x in range(1000, 1280)]
        self.assertEqual(sum(a and not b for a, b in zip(lit, [False] + lit)), 7)
        self.assertEqual(max(i for i, v in enumerate(lit) if v) + 1000, 1257)
        self.assertEqual(len(st.encode_bin(W, H, c)), 4096000)

    def test_recovery(self):
        stock = fake_stock(0)
        self.assertEqual(st.render_recovery(stock), stock[2])  # stock screen kept as is

    def test_drawn_digits(self):
        # 5.3.0.4 shipped a splash reading "5.3.0.3": the stock art has no "4".
        c = st.render_splash(fake_stock(10), "5.3.0.4")
        at = lambda x, y: c[(y * W + x) * 4]  # noqa: E731
        lit = [at(x, 762) > 60 for x in range(1000, 1280)]  # the 4's bar row
        self.assertEqual(sum(a and not b for a, b in zip(lit, [False] + lit)), 7)
        self.assertEqual(max(i for i, v in enumerate(lit) if v) + 1000, 1257)
        self.assertGreater(at(1249, 740), 100)              # 4: stem
        self.assertEqual(at(1238, 735), 10)                 # 4: open left of the diagonal
        self.assertLessEqual(max(c[(y * W + x) * 4] for x in range(1228, 1258) for y in range(720, 780)), 126)
        for v in ("5.3.0.1", "5.3.0.7", "5.4.1.7", "5.4.0.2", "5.4.0.3", "5.4.6.8", "5.4.9.0"):
            st.render_splash(fake_stock(10), v)

    def test_all_digits_and_540_stock_versions(self):
        # 5.4.0 stock splash places "4" (not "3") at columns 1172..1207. Put a bright
        # sentinel value (240) there to prove rendering "3" never blits from stock 5.4.0 "4".
        w, h, px = fake_stock(10)
        for y in range(727, 775):
            for x in range(1172, 1207):
                px[(y * W + x) * 4:(y * W + x) * 4 + 4] = bytes((240, 240, 240, 255))
        stock_540 = (w, h, px)

        # Render 5.4.0.2 and 5.4.0.3 cleanly on 5.4.0 stock art.
        for ver in ("5.4.0.2", "5.4.0.3", "5.4.0.6", "5.4.0.8", "5.4.0.9"):
            c = st.render_splash(stock_540, ver)
            self.assertEqual(len(st.encode_bin(W, H, c)), 4096000)
            # Last digit sits in x=1228..1258 and must be drawn with <= DIGIT_GREY (never the 240 sentinel).
            last_max = max(c[(y * W + x) * 4] for x in range(1228, 1258) for y in range(727, 775))
            self.assertGreater(last_max, 100, ver)
            self.assertLessEqual(last_max, st.DIGIT_GREY, ver)

        # Every single digit 0-9 and '.' renders without error and paints distinct pixels.
        rendered = {}
        for d in "0123456789":
            c = st.render_splash(stock_540, d)
            patch = bytes(c[(y * W + x) * 4] for y in range(727, 775) for x in range(1228, 1258))
            self.assertTrue(any(v > 60 for v in patch), d)
            rendered[d] = patch
        self.assertEqual(len(set(rendered.values())), 10)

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

        # build-release.sh must render splash.bin per official image group rather than reusing SC5000's.
        repo = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
        with open(os.path.join(repo, "tools", "az01-packer", "build-release.sh"), encoding="utf-8") as f:
            script = f.read()
        self.assertIn("$FW/$base-$BASE-Update.img", script)
        self.assertIn("$WORK/$base-splash.bin", script)
        self.assertNotIn('--splash "$WORK/splash.bin"', script)



if __name__ == "__main__":
    unittest.main()
