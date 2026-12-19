"""Regression tests for the 60 fps ŽITO v2.1 startup animation and static splash renders.

Fails on the old static start screen (integrate/1216):
  - SplashScreen.qml had only a static Image (no EngineX_BootAnimation / render-thread Animators).
  - tools/ui-mod/splash_anim.py and tools/ui-mod/icons/splash/{1280x800,800x1280}/spec.json did not exist.
  - tools/splash/splash_tool.py rendered flat #0a0a0a black art instead of ŽITO v2.1 landscape + portrait.
"""

from __future__ import annotations

import importlib.util
import json
import pathlib
import re
import struct
import subprocess
import sys
import tarfile
import tempfile
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
SPLASH_ANIM = REPO_ROOT / "tools/ui-mod/splash_anim.py"
SPLASH_DIR = REPO_ROOT / "tools/ui-mod/icons/splash"
LANDSCAPE_SPEC = SPLASH_DIR / "1280x800/spec.json"
PORTRAIT_SPEC = SPLASH_DIR / "800x1280/spec.json"
BUILD_PACKS = REPO_ROOT / "tools/ui-mod/build_packs.py"
SPLASH_TOOL = REPO_ROOT / "tools/splash/splash_tool.py"

sys.path.insert(0, str(REPO_ROOT / "tools/az01-packer"))
import legacy_names as legacy  # noqa: E402


def _load_mod(name: str, path: pathlib.Path):
    spec = importlib.util.spec_from_file_location(name, path)
    assert spec and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def _image_size(path: pathlib.Path) -> tuple[int, int]:
    data = path.read_bytes()
    if data[:8] == b"\x89PNG\r\n\x1a\n" and data[12:16] == b"IHDR":
        return struct.unpack(">II", data[16:24])
    if data[:2] == b"\xff\xd8":
        i = 2
        while i + 9 < len(data):
            if data[i] != 0xFF:
                break
            marker = data[i + 1]
            i += 2
            if marker in (0xC0, 0xC1, 0xC2):
                h, w = struct.unpack(">HH", data[i + 3 : i + 7])
                return w, h
            seg_len = struct.unpack(">H", data[i : i + 2])[0]
            i += seg_len
    raise AssertionError(f"{path} is neither a valid PNG nor JPEG")


class BootAnimationPlumbingTest(unittest.TestCase):
    def test_dual_orientation_specs_and_layer_assets_valid(self):
        self.assertTrue(SPLASH_ANIM.is_file(), "tools/ui-mod/splash_anim.py missing")
        sa = _load_mod("test_splash_anim", SPLASH_ANIM)
        for spec_path, want_stage, want_bg_sz, want_bg_hex in (
            (LANDSCAPE_SPEC, (1280, 800), (960, 600), "#0a0a0a"),
            (PORTRAIT_SPEC, (800, 1280), (800, 1280), "#000000"),
        ):
            self.assertTrue(spec_path.is_file(), f"missing {spec_path}")
            spec = sa.load_spec(spec_path, verify_assets=True)
            self.assertEqual(spec.get("spec_version"), 3)
            self.assertEqual((spec["stage"]["width"], spec["stage"]["height"]), want_stage)
            self.assertEqual(spec["stage"]["background"], want_bg_hex)
            self.assertEqual(spec["video"]["start_delay_ms"], 5000)
            self.assertEqual(spec["video"]["eos_fade_ms"], 220)
            fin = spec["finale"]
            self.assertEqual(_image_size(spec_path.parent / fin["background"]), want_bg_sz)
            self.assertEqual(_image_size(spec_path.parent / fin["vignette"]), want_stage)
            self.assertEqual(_image_size(spec_path.parent / spec["prologue"]["stock_image"]), want_stage)
            self.assertEqual(_image_size(spec_path.parent / spec["prologue"]["zoom"]["iris_image"]), (2048, 2048))
        # SYSTEM ONE portrait prologue stock.png is rebased on RMZ2 (#000000 with baked 5.4.0).
        p_spec = sa.load_spec(PORTRAIT_SPEC, verify_assets=True)
        self.assertTrue(p_spec["prologue"].get("rmz2_rebased"))
        # Shared version badge and lowercase boot-lettering "engine x" title.
        self.assertTrue((SPLASH_DIR / "version.png").is_file())
        self.assertEqual(_image_size(SPLASH_DIR / "version.png"), (280, 140))
        self.assertTrue((SPLASH_DIR / "title.png").is_file())
        self.assertEqual(_image_size(SPLASH_DIR / "title.png"), (598, 119))

    def test_finale_car_sprites_use_the_background_scale_and_grid(self):
        # The finale background already holds the car; the hazard sprites must land exactly on it.
        # 5.4.0.4 lane: the landscape rect was written in finale_bg (960x600) pixels and drawn
        # unscaled on the 1280x800 stage, so a second, smaller car sat on the field edge.
        for spec_path in (LANDSCAPE_SPEC, PORTRAIT_SPEC):
            spec = json.loads(spec_path.read_text(encoding="utf-8"))
            fin = spec["finale"]
            k = spec["stage"]["width"] / fin["source_size"][0]
            self.assertAlmostEqual(spec["stage"]["height"] / fin["source_size"][1], k)
            self.assertEqual(_image_size(spec_path.parent / fin["background"]), tuple(fin["source_size"]))
            for key in ("car_off", "car_on"):
                c = fin[key]
                w, h = _image_size(spec_path.parent / c["image"])
                with self.subTest(layout=spec_path.parent.name, sprite=key):
                    self.assertAlmostEqual(c["w"], w * k, delta=0.01)
                    self.assertAlmostEqual(c["h"], h * k, delta=0.01)
                    for v in (c["x"], c["y"]):
                        self.assertAlmostEqual(v / k, round(v / k), delta=0.01)

    @unittest.skipUnless(importlib.util.find_spec("PIL"), "Pillow not installed")
    def test_finale_car_sprites_are_the_background_car(self):
        # 'off' must be the background's own pixels (no second car, no halo); 'on' may differ only
        # at the lit hazard lamps, and must light something.
        from PIL import Image, ImageChops

        for spec_path in (LANDSCAPE_SPEC, PORTRAIT_SPEC):
            spec = json.loads(spec_path.read_text(encoding="utf-8"))
            fin = spec["finale"]
            k = spec["stage"]["width"] / fin["source_size"][0]
            bg = Image.open(spec_path.parent / fin["background"]).convert("RGB")
            for key in ("car_off", "car_on"):
                c = fin[key]
                spr = Image.open(spec_path.parent / c["image"]).convert("RGBA")
                x, y = round(c["x"] / k), round(c["y"] / k)
                crop = bg.crop((x, y, x + spr.width, y + spr.height))
                r, g, b = ImageChops.difference(spr.convert("RGB"), crop).split()
                over = ImageChops.lighter(ImageChops.lighter(r, g), b).point(lambda v: 255 if v > 3 else 0)
                drawn = spr.getchannel("A").point(lambda v: 255 if v else 0)
                differing = ImageChops.multiply(over, drawn).histogram()[255]
                with self.subTest(layout=spec_path.parent.name, sprite=key):
                    if key == "car_off":
                        self.assertEqual(differing, 0)
                    else:
                        self.assertGreater(differing, 0)
                        self.assertLess(differing, 0.02 * spr.width * spr.height)

    def test_unlock_fade_in_keeps_a_title_and_badge_already_shown(self):
        # Real-Engine capture (5.4.0.4 lane): an Engine that became ready after the title was up dropped the
        # title and the version badge to 0 and faded them in again at the hand-over. The unlock fade-ins must
        # start from the current opacity; the normal and fallback fade-ins keep their explicit start.
        sa = _load_mod("test_splash_anim_unlock", SPLASH_ANIM)
        qml = sa.build_splash_qml_snippet()
        for anim_id in ("scTitleEarlyIn", "scVersionEarlyIn"):
            blocks = re.findall(rf"id: {anim_id}\n\s*(target:[^\n]*)", qml)
            self.assertEqual(len(blocks), 2, anim_id)  # landscape + portrait
            for line in blocks:
                self.assertIn("running: scBootView.animActive && scBootView.finalePath === 3", line)
                self.assertNotIn("from:", line, f"{anim_id} must start from the current opacity: {line}")
        for anim_id in ("scTitleNormalIn", "scVersionNormalIn"):
            for line in re.findall(rf"id: {anim_id}\n\s*(target:[^\n]*)", qml):
                self.assertIn("from: 0.001;", line)

    def test_finale_timeline_survives_film_end_and_late_engine_ready(self):
        # Real-Engine captures (5.4.0.4 lane): the title and badge were gated on vidReady/vidUnlocked. When the film
        # ended (vidDone clears the video source, vidReady drops) the no-film fallback started and restarted them from
        # 0 (back ~5 s later) and put the prologue's aerial back over the finale; when Engine became ready later, the
        # re-evaluated gate restarted the finished fade-in. Simulate Qt: a running binding is re-evaluated when one of
        # its dependencies changes, and a finished Animation whose binding becomes true again starts over.
        sa = _load_mod("test_splash_anim_paths", SPLASH_ANIM)
        qml = sa.build_splash_qml_snippet()
        chooser = getattr(sa, "FINALE_PATH_QML", [None, None])[1]
        groups = {
            "normal": ("scTitleNormalIn", "scVersionNormalIn"),
            "fallback": ("scTitleFallbackIn", "scVersionFallbackIn", "scPrologueFallbackOut"),
            "unlock": ("scTitleEarlyIn", "scVersionEarlyIn"),
        }

        def running(anim_id):
            exprs = set(re.findall(rf"id: {anim_id}\n\s*[^\n]*running: ([^;\n]*)", qml))
            self.assertEqual(len(exprs), 1, anim_id)  # same gate in landscape and portrait
            return exprs.pop()

        anims = {a: running(a) for g in groups.values() for a in g}
        deps = {a: set(re.findall(r"scBootView\.(\w+)", e)) for a, e in anims.items()}

        def ev(expr, st):
            py = expr.replace("scBootView.", "").replace("===", "==").replace("&&", " and ").replace("||", " or ").replace("!", " not ")
            return bool(eval(py, {"__builtins__": {}}, dict(st)))

        def simulate(vid, events):  # vid: state of the video texture when the scene starts ("ready", "loading", "failed")
            st = dict(animActive=False, vidReady=vid == "ready", vidFailed=vid == "failed", vidDone=False, vidEndedNormally=False,
                      vidUnlocked=False, finalePath=0)
            run = dict.fromkeys(anims, False)
            starts = dict.fromkeys(anims, 0)

            def pick():  # scPickFinalePath (FINALE_PATH_QML), mirrored
                if not st["animActive"]:
                    return
                if st["vidUnlocked"] and not st["vidEndedNormally"]:
                    put("finalePath", 3)
                    return
                if st["finalePath"] != 0:
                    return
                if st["vidReady"]:
                    put("finalePath", 1)
                elif st["vidFailed"]:
                    put("finalePath", 2)

            def put(k, v):
                if st[k] == v:
                    return
                st[k] = v
                for a, e in anims.items():
                    if k in deps[a]:
                        on = ev(e, st)
                        if on and not run[a]:
                            run[a] = True
                            starts[a] += 1
                        elif not on:
                            run[a] = False
                if k in ("animActive", "vidUnlocked", "vidReady", "vidFailed"):
                    pick()

            for e in events:
                if e[0] == "set":
                    put(e[1], e[2])
                else:  # an animation completes by itself
                    for a in groups[e[1]]:
                        run[a] = False
            return starts

        start = [("set", "animActive", True)]
        film_end = [("set", "vidEndedNormally", True), ("set", "vidDone", True), ("set", "vidReady", False)]
        want = {
            # scenario: (video ready at start, events, starts per group)
            "film ends, then the title is up, then Engine ready": ("ready", start + film_end + [("finish", "normal"), ("set", "vidUnlocked", True)], (1, 0, 0)),
            "title up before the film end reaches the GUI thread, then Engine ready": ("ready", start + [("finish", "normal")] + film_end + [("set", "vidUnlocked", True)], (1, 0, 0)),
            # the video texture finishes loading after the scene became active (seen on the real Engine)
            "video texture ready just after the scene starts": ("loading", start + [("set", "vidReady", True)] + film_end + [("finish", "normal"), ("set", "vidUnlocked", True)], (1, 0, 0)),
            "Engine ready during the film": ("ready", start + [("set", "vidUnlocked", True), ("set", "vidDone", True), ("set", "vidReady", False), ("finish", "unlock")], (1, 0, 1)),
            "Engine ready before the scene starts": ("ready", [("set", "vidUnlocked", True)] + start, (0, 0, 1)),
            "no film (clip missing), then Engine ready": ("failed", start + [("finish", "fallback"), ("set", "vidUnlocked", True)], (0, 1, 1)),
            "clip fails while loading, then Engine ready": ("loading", start + [("set", "vidFailed", True), ("finish", "fallback"), ("set", "vidUnlocked", True)], (0, 1, 1)),
        }
        for name, (ready, events, (n_normal, n_fallback, n_unlock)) in want.items():
            with self.subTest(scenario=name):
                starts = simulate(ready, events)
                for g, n in (("normal", n_normal), ("fallback", n_fallback), ("unlock", n_unlock)):
                    for a in groups[g]:
                        self.assertEqual(starts[a], n, f"{a} started {starts[a]} times")
        # the QML chooser is the one mirrored above, in both layouts
        self.assertEqual(chooser, "function scPickFinalePath() { if (!animActive) return; if (vidUnlocked && !vidEndedNormally) { finalePath = 3; return } if (finalePath !== 0) return; if (vidReady) finalePath = 1; else if (vidFailed) finalePath = 2 }")
        for handler in ("onAnimActiveChanged", "onVidUnlockedChanged", "onVidReadyChanged", "onVidFailedChanged"):
            self.assertEqual(qml.count(f"{handler}: scPickFinalePath()"), 2, handler)
        self.assertEqual(qml.count("readonly property bool vidFailed: scBootVidTex.status === Image.Error"), 2)
        self.assertEqual(qml.count(chooser), 2)
        self.assertEqual(qml.count("if (!scBootView.vidUnlocked) { scBootView.vidEndedNormally = true; scBootView.vidDone = true }"), 2)

    def test_generated_qml_is_flat_gpu_bezier_only_and_dual_orientation(self):
        self.assertTrue(SPLASH_ANIM.is_file(), "tools/ui-mod/splash_anim.py missing")
        sa = _load_mod("test_splash_anim_qml", SPLASH_ANIM)
        qml = sa.build_splash_qml_snippet(LANDSCAPE_SPEC, PORTRAIT_SPEC)
        self.assertIn('objectName: "EngineX_BootAnimation"', qml)
        self.assertIn('objectName: "EngineX_BootStage"', qml)
        self.assertIn('objectName: "EngineX_BootPrologue"', qml)
        self.assertIn('objectName: "EngineX_BootFinale"', qml)
        self.assertIn('objectName: "EngineX_BootTitle"', qml)
        self.assertIn("scBootAnimLandscape", qml)
        self.assertIn("scBootAnimPortrait", qml)
        self.assertIn("(PlanckGUI.views.isPortrait || parent.height > parent.width) ? scBootAnimPortrait : scBootAnimLandscape", qml)
        # Flat render-thread Animators + Easing.Bezier only; zero GUI-thread timers/Sequential/Pause.
        self.assertIn("XAnimator", qml)
        self.assertIn("YAnimator", qml)
        self.assertIn("OpacityAnimator", qml)
        self.assertIn("ScaleAnimator", qml)
        self.assertIn("Easing.Bezier", qml)
        self.assertIn("loops: Animation.Infinite", qml)
        self.assertNotIn("Canvas {", qml)
        self.assertNotIn("Timer {", qml)
        self.assertNotIn("ShaderEffectSource", qml)
        self.assertNotIn("PauseAnimation", qml)
        self.assertNotIn("SequentialAnimation", qml)
        # Frees splash textures after startup and stops cleanly on unlock / confirmation dialog.
        self.assertIn("cache: false", qml)
        self.assertIn("visible: !(splashscreen.hasConfirmation && splashscreen.isReady)", qml)
        self.assertIn("active: scBootAnim.visible && splashscreenLoader.active", qml)
        self.assertIn("bgFailed", qml)
        self.assertIn("running: scBootView.animActive", qml)
        # Uniform scaling handles UI Scale 75-110% cleanly on both landscape and portrait.
        self.assertIn("Math.max(parent.width / 1280, parent.height / 800)", qml)
        self.assertIn("Math.max(parent.width / 800, parent.height / 1280)", qml)
        # Option C GPU-scaled YUV video item + 5 s prologue delay gate + fast EOS fade + early cut + fallback.
        self.assertIn('objectName: "EngineX_BootVideo"', qml)
        self.assertIn('objectName: "EngineX_BootVideoTex"', qml)
        self.assertIn("ShaderEffect {", qml)
        self.assertIn("file:///tmp/enginex-bootvid-surface.png", qml)
        self.assertIn("id: scBootVidDelayGate", qml)
        self.assertIn("id: scBootVidHoldFade", qml)
        self.assertIn("id: scBootVidEarlyCut", qml)
        self.assertIn("id: scPrologueFallbackOut", qml)
        self.assertIn("target: scBootVid; to: 0; duration: 350", qml)
        self.assertIn("running: scBootView.vidActive && scBootView.vidUnlocked", qml)
        self.assertIn("PlanckGUI.views.splashScreenController.viewModel.isUnlocked", qml)
        self.assertIn("file:///data/enginex/ui/icons/splash/bootvid.frag.qsb", qml)
        self.assertIn("file:///data/enginex/ui/icons/splash/title.png", qml)

    def test_option_c_placeholder_clips_and_opt_in_fbdev_service(self):
        # Qt 6 QShader v9 .qsb YUV->RGB fragment shader is valid and contains BT.709 GLSL ES 1.00.
        qsb = SPLASH_DIR / "bootvid.frag.qsb"
        self.assertTrue(qsb.is_file(), f"missing {qsb}")
        import zlib
        qsb_raw = qsb.read_bytes()
        qsb_body = zlib.decompress(qsb_raw[4:])
        self.assertEqual(struct.unpack(">I", qsb_raw[:4])[0], len(qsb_body))
        self.assertEqual(struct.unpack(">II", qsb_body[:8]), (9, 4))  # QShader v9 FragmentStage
        self.assertIn(b"#version 100", qsb_body)
        self.assertIn(b"1.7927411", qsb_body)
        # All 4 per-family ENCODE.md swap clips exist and respect their ENCODE.md size ceilings.
        for rel, max_bytes in (
            ("clips/gen1-960x600.mp4", int(3.4 * 1024 * 1024)),
            ("clips/gen2-960x600.mp4", int(4.7 * 1024 * 1024)),
            ("clips/az04-prime4g2.mp4", int(8.5 * 1024 * 1024)),
            ("clips/az04-systemone.mp4", int(8.5 * 1024 * 1024)),
        ):
            p = SPLASH_DIR / rel
            self.assertTrue(p.is_file(), f"missing per-family boot clip {p}")
            size = p.stat().st_size
            self.assertGreater(size, 500_000, f"{p} suspiciously small ({size} B)")
            self.assertLessEqual(size, max_bytes, f"{p} exceeds ENCODE.md ceiling ({size} > {max_bytes})")
            self.assertIn(b"ftyp", p.read_bytes()[:32], f"{p} is not an MP4 container")

        # bootvid.frag.qsb must match tools/bootvid/gen_qsb.py and contain valid GLSL ES 1.00
        # (precision qualifiers like `mediump` are illegal inside constructor expressions such as `clamp(mediump vec3(...)`).
        qsb_mod = _load_mod("test_gen_qsb", REPO_ROOT / "tools/bootvid/gen_qsb.py")
        self.assertNotIn("clamp(mediump ", qsb_mod.GLSL_ES_100)
        self.assertEqual((SPLASH_DIR / "bootvid.frag.qsb").read_bytes(), qsb_mod.build_qsb_bytes())

        # Prologue version stamping must dynamically update all 4 prologue PNGs from --version (never hardcoded).
        st = _load_mod("test_splash_tool_pro", REPO_ROOT / "tools/splash/splash_tool.py")
        bp = _load_mod("test_bp_pro", BUILD_PACKS)
        stock_png = SPLASH_DIR / "1280x800/stock.png"
        with tempfile.TemporaryDirectory(prefix="pro-ver-") as tmp:
            td = pathlib.Path(tmp)
            p3, p9 = td / "v3.png", td / "v9.png"
            self.assertEqual(st.main(["render", "--preset", "enginex", "--stock", str(stock_png), "--version", "5.4.0.3", "--prologue-version-png", str(p3)]), 0)
            self.assertEqual(st.main(["render", "--preset", "enginex", "--stock", str(stock_png), "--version", "5.4.0.4", "--prologue-version-png", str(p9)]), 0)
            self.assertEqual(_image_size(p3), (220, 100))
            self.assertNotEqual(p3.read_bytes(), p9.read_bytes())
            ic3, ic9 = td / "ic3", td / "ic9"
            bp.copy_icons(ic3, splash_prologue_version=p3)
            bp.copy_icons(ic9, splash_prologue_version=p9)
            for rel in ("splash/1280x800/version_new.png", "splash/1280x800/logo.png", "splash/800x1280/version_grey.png", "splash/800x1280/logo.png"):
                self.assertNotEqual((ic3 / rel).read_bytes(), (ic9 / rel).read_bytes(), f"{rel} did not update dynamically")

        # Gen-1 optional /dev/fb0 early-boot service must be strictly opt-in and OFF by default.
        svc = REPO_ROOT / "rootfs-overlay/etc/systemd/system/enginex-bootvid.service"
        self.assertTrue(svc.is_file(), f"missing {svc}")
        txt = svc.read_text(encoding="utf-8")
        self.assertIn("ConditionPathExists=/data/enginex/early-bootvid.enabled", txt)
        self.assertIn("ConditionPathExists=!/data/enginex/ui/safe-mode", txt)
        self.assertIn("--fb /dev/fb0", txt)
        self.assertIn("--rot auto", txt)
        self.assertIn("--stop-file /run/enginex/bootvid.stop", txt)
        self.assertNotIn("/dev/dri/card", txt)
        # Never auto-enabled in multi-user.target.wants (must wait for real-deck verification).
        wants = REPO_ROOT / "rootfs-overlay/etc/systemd/system/multi-user.target.wants/enginex-bootvid.service"
        self.assertFalse(wants.exists() or wants.is_symlink(), "enginex-bootvid.service must NOT be enabled by default")

    def test_build_packs_wires_animated_splash_and_preserves_175(self):
        bp = _load_mod("test_bp_splash_anim", BUILD_PACKS)
        edits = dict(bp.edits(False))
        splash_edits = edits[bp.ROOT + "Items/SplashScreen.qml"]
        joined = "\n".join(new for _, new in splash_edits)
        self.assertIn("import QtQuick 2.15", joined)
        self.assertIn("anchors.fill: parent\n\t\t\tsource:", joined)
        self.assertIn("id: overlay\n\t\t\tanchors.fill: parent\n", joined)
        self.assertIn('objectName: "EngineX_BootAnimation"', joined)

    def test_built_540_pack_contains_dual_animated_splash_and_shared_layers(self):
        qrc = pathlib.Path(legacy.LAB) / "5.4.0" / "qrc"
        if not qrc.is_dir():
            self.skipTest(f"{qrc} not found (run on the build host)")
        with tempfile.TemporaryDirectory(prefix="bootanim-pack-") as tmp:
            out = pathlib.Path(tmp) / "packs"
            res = subprocess.run(
                [sys.executable, str(BUILD_PACKS), "--release", "--qrc", str(qrc), "--out", str(out)],
                capture_output=True,
                text=True,
            )
            self.assertEqual(res.returncode, 0, res.stderr)
            qml = (out / "en/Skins/Embedded/Items/SplashScreen.qml").read_text(encoding="utf-8")
            self.assertIn("import QtQuick 2.15", qml)
            self.assertIn('objectName: "EngineX_BootAnimation"', qml)
            self.assertIn("scBootAnimLandscape", qml)
            self.assertIn("scBootAnimPortrait", qml)
            self.assertIn("Easing.Bezier", qml)
            anim_block = qml.split("id: overlay", 1)[0]
            self.assertNotIn("PauseAnimation", anim_block)
            self.assertNotIn("SequentialAnimation", anim_block)
            self.assertNotIn("Canvas {", anim_block)
            self.assertNotIn("Timer {", anim_block)
            # Both static fallback PNGs (landscape + SYSTEM ONE portrait) shipped ONCE under packs/shared/,
            # never duplicated across per-language packs.
            self.assertEqual(_image_size(out / "shared/Skins/Embedded/img/SplashScreen.png"), (1280, 800))
            self.assertEqual(_image_size(out / "shared/Skins/Embedded/img/SplashScreen_portrait.png"), (800, 1280))
            # Shared once in packs/shared/ and icons/splash/, never duplicated per language pack.
            tar_path = out.with_suffix(".tar.gz")
            with tarfile.open(tar_path, "r:gz") as tf:
                names = set(tf.getnames())
            for req in (
                "packs/shared/Skins/Embedded/img/SplashScreen.png",
                "packs/shared/Skins/Embedded/img/SplashScreen_portrait.png",
                "icons/splash/bootvid.frag.qsb",
                "icons/splash/version.png",
                "icons/splash/title.png",
                "icons/splash/1280x800/finale_bg.jpg",
                "icons/splash/1280x800/car_hazard_off.png",
                "icons/splash/1280x800/car_hazard_on.png",
                "icons/splash/1280x800/vignette.png",
                "icons/splash/1280x800/stock.png",
                "icons/splash/1280x800/iris.png",
                "icons/splash/1280x800/end_still.jpg",
                "icons/splash/1280x800/spec.json",
                "icons/splash/1280x800/intro.mp4",
                "icons/splash/800x1280/finale_bg.jpg",
                "icons/splash/800x1280/car_hazard_off.png",
                "icons/splash/800x1280/car_hazard_on.png",
                "icons/splash/800x1280/vignette.png",
                "icons/splash/800x1280/stock.png",
                "icons/splash/800x1280/iris.png",
                "icons/splash/800x1280/end_still.jpg",
                "icons/splash/800x1280/spec.json",
                "icons/splash/800x1280/intro.mp4",
            ):
                self.assertIn(req, names, f"missing {req} in pack tarball")
            self.assertFalse(any(n.startswith("icons/splash/clips") for n in names))
            self.assertFalse(any(n.startswith("packs/") and "icons/splash/" in n for n in names))
            for lang in ("en", "zh-Hans", "zh-Hant", "es"):
                self.assertNotIn(f"packs/{lang}/Skins/Embedded/img/SplashScreen.png", names)
                self.assertNotIn(f"packs/{lang}/Skins/Embedded/img/SplashScreen_portrait.png", names)
            # Per-model filtered ui-packs.tar + realistic binaries must fit inside Mode-C 96 MiB ext4 budget!
            bdb = _load_mod("test_bdb_budget", REPO_ROOT / "tools/az01-packer/build-data-bundle.py")
            for prefix, bin_mib, bv_kib, want_clip, drop_dir in (
                ("SCLIVE4", 38, 1250, "icons/splash/1280x800/intro.mp4", "icons/splash/800x1280"),
                ("PRIME4G2", 32, 1800, "icons/splash/1280x800/intro.mp4", "icons/splash/800x1280"),
                ("SYSTEMONE", 32, 1800, "icons/splash/800x1280/intro.mp4", "icons/splash/1280x800"),
            ):
                ui_tar = bdb.ui_packs_tar(tar_path, prefix=prefix)
                import io
                with tarfile.open(fileobj=io.BytesIO(ui_tar), mode="r:") as mtf:
                    mnames = set(mtf.getnames())
                self.assertIn(want_clip, mnames)
                self.assertFalse(any(n == drop_dir or n.startswith(drop_dir + "/") for n in mnames))
                alloc = bdb.check_mode_c_budget(
                    {
                        "bin/enginex-suite": (b"\0" * (bin_mib << 20), 0o755),
                        "bin/enginex-bootvid": (b"\0" * (bv_kib << 10), 0o755),
                        "ui-packs.tar": (ui_tar, 0o644),
                    },
                    prefix,
                )
                self.assertLessEqual(alloc, bdb.MODE_C_MAX_ALLOC_BYTES)


class StaticSplashZitoTest(unittest.TestCase):
    def test_splash_tool_renders_v21_zito_art_with_no_dark_corner_box(self):
        st = _load_mod("test_splash_tool_zito", SPLASH_TOOL)
        self.assertTrue(hasattr(st, "DEFAULT_ART"), "splash_tool missing DEFAULT_ART")
        self.assertTrue(hasattr(st, "DEFAULT_PORTRAIT_ART"), "splash_tool missing DEFAULT_PORTRAIT_ART")
        self.assertEqual(_image_size(pathlib.Path(st.DEFAULT_ART)), (1280, 800))
        self.assertEqual(_image_size(pathlib.Path(st.DEFAULT_PORTRAIT_ART)), (800, 1280))
        _, _, base_px = st.load_art()
        # Center wheat field is sunlit gold (old splash was flat #0a0a0a everywhere).
        o = (200 * 1280 + 640) * 4
        self.assertGreater(base_px[o], 120)
        self.assertGreater(base_px[o + 1], 90)
        # v2.1 has NO #0a0a0a dark box in the bottom-right corner (road/picture goes to the corner).
        vo = (750 * 1280 + 1200) * 4
        self.assertGreater(base_px[vo], 30)

    def test_gen1_build_release_carries_the_enginex_lockup_splash(self):
        # 5.4.0.4 (maintainer, reverting 8a2bd3cf4): every Gen-1 group's pre-Linux splash partition is the
        # EngineX lockup with the version, rendered from that group's stock splash, so the deck shows
        # EngineX from power-on and the animation opens on the same picture. Recovery splash stays stock.
        rel = (REPO_ROOT / "tools/az01-packer/build-release.sh").read_text(encoding="utf-8")
        repack_lines = [ln for ln in rel.splitlines() if "az01_packer.py repack" in ln or "--rootfs " in ln]
        joined = "\n".join(repack_lines)
        self.assertIn("az01_packer.py repack", joined)
        self.assertIn('--splash "$WORK/$base-splash.bin"', joined)
        self.assertNotIn("--recoverysplash", joined)
        self.assertIn('render --preset enginex-logo --stock "$WORK/$base-stock-splash.bin"', rel)
        # Engine's own start screen in the packs is the same lockup (glyph check stays wired).
        self.assertIn("tools/splash/splash_tool.py render --preset enginex-logo --stock \"$WORK/stock-splash.bin\"", rel)

    def test_firmware_splash_is_the_animation_first_frame(self):
        # The pack's prologue logo.png (stamped by build_packs.py) and splash_tool's enginex-logo render are
        # the same pixels in both layouts, so the firmware splash -> animation hand-off has no jump.
        st = _load_mod("test_splash_tool_lockup", SPLASH_TOOL)
        bp = _load_mod("test_build_packs_lockup", BUILD_PACKS)
        # Synthetic stock with flat white digit slots; the tool's digest table points at them (as in
        # test_splash_tool.py), so no firmware is needed.
        px = bytearray([10, 10, 10, 255] * (1280 * 800))
        for a, b in st.VERSION_GLYPHS.values():
            for y in range(727, 774):
                px[(y * 1280 + a) * 4:(y * 1280 + b) * 4] = b"\xff\xff\xff\xff" * (b - a)
        stock = (1280, 800, px)
        st.STOCK_GLYPHS = {c: (a, b, st.slot_digest(stock, a, b)) for c, (a, b, _) in dict(st.STOCK_GLYPHS).items()}
        with tempfile.TemporaryDirectory() as d:
            d = pathlib.Path(d)
            for res in ("1280x800", "800x1280"):
                (d / "splash" / res).mkdir(parents=True)
                (d / "splash" / res / "logo.png").write_bytes((SPLASH_DIR / res / "logo.png").read_bytes())
            pw, ph, ppx = st.render_prologue_version(stock, "5.4.0.4")
            st.write_png(str(d / "strip.png"), pw, ph, ppx)
            bp._stamp_prologue_version(d / "splash", d / "strip.png")
            for res, portrait in (("1280x800", False), ("800x1280", True)):
                stamped = st.read_png(str(d / "splash" / res / "logo.png"))[2]
                self.assertEqual(bytes(stamped), bytes(st.render_logo_splash(stock, "5.4.0.4", portrait=portrait)), res)

    def test_prologue_opens_on_the_enginex_lockup(self):
        # 5.4.0.4 (maintainer): no stock "engine dj" screen and no x drawn over "dj"; the first frame is the
        # EngineX lockup with the version, held until the x flies (1d), so 1d, 1e and the 5.0 s film seam
        # keep their timing (bootvid start delay unchanged).
        sa = _load_mod("test_splash_anim_open", SPLASH_ANIM)
        for spec_path in (LANDSCAPE_SPEC, PORTRAIT_SPEC):
            spec = json.loads(spec_path.read_text(encoding="utf-8"))
            self.assertEqual(spec["prologue"]["logo_start_s"], 0.0)
            self.assertEqual(spec["prologue"]["fly"]["start_s"], 2.6)
            self.assertEqual(spec["prologue"]["zoom"]["start_s"], 3.35)
            self.assertEqual(spec["video"]["start_delay_ms"], 5000)
        qml = sa.build_splash_qml_snippet()
        self.assertEqual(len(re.findall(r"id: scProLogo; [^\n]*opacity: 1;", qml)), 2)
        self.assertEqual(len(re.findall(r"id: scProPreLogo; anchors.fill: parent; opacity: 0; visible: false", qml)), 2)
        for item in ("scProDjCover", "scProSlideGroup", "scProSlideImg", "scProXaBox", "scProXbBox", "scProVerTrans",
                     "scProVerMaskPort", "scProVerGreyPort", "scProLogo", "scProPreLogo"):
            self.assertNotIn(f"target: {item};", qml, item)
        for item in ("scProEngCover", "scProVerCover", "scProFlyPos"):
            self.assertIn(f"target: {item};", qml, item)



if __name__ == "__main__":
    unittest.main()
