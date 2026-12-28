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
import shutil
import struct
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zlib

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

    @staticmethod
    def _js(expr: str) -> str:
        """A QML/JS boolean expression of the boot view as Python (the few operators the generator uses)."""
        e = expr.replace("PlanckGUI.views.splashScreenController.viewModel.isUnlocked", "isUnlocked")
        e = e.replace("scBootAnimLoader.item.", "item_").replace("scBootAnimLoader.", "loader_").replace("scBootView.", "")
        e = e.replace("Loader.Error", "'Error'").replace("Image.Error", "'Error'").replace("Image.Ready", "'Ready'")
        e = e.replace("!==", " != ").replace("===", " == ").replace("&&", " and ").replace("||", " or ")
        e = re.sub(r"!(?!=)", " not ", e)
        return e.replace("true", "True").replace("false", "False").replace("null", "None")

    def test_film_plays_when_engine_is_unlocked_before_the_boot_view_exists(self):
        # Real 5.4.0.4 Engine (JP07 sandbox, uncapped and at 72 % and 25 % CPU quotas, 2026-12-19): Engine's
        # splashScreenController.viewModel.isUnlocked is the unlock-to-boot state (stock main.qml only arms its timers
        # when Config.device.unlockToBoot), true from the start on every deck without unlock-to-boot, and already true
        # when EmbeddedMain creates the splash and the boot view. The view took the "Engine ready" path (3) at creation:
        # the prologue and the film were cut within 350 ms and only the finale ("engine x" and the version) showed for
        # the whole boot, on every model (maintainer, 5.4.0.4: "only the final enginex"). The film must be chosen at
        # creation; only an unlock that happens while the film plays (an unlock-to-boot deck) may cut it.
        sa = _load_mod("test_splash_anim_unlocked_at_start", SPLASH_ANIM)
        qml = sa.build_splash_qml_snippet()
        defs = set(re.findall(r"readonly property bool vidUnlocked: ([^\n]*)", qml))
        self.assertEqual(len(defs), 1, defs)  # landscape and portrait alike
        vid_unlocked = self._js(defs.pop())
        plain = dict(re.findall(r"\n\t*property bool (\w+): (true|false)\n", qml))
        completed = set(re.findall(r"\n\t{5}Component\.onCompleted: ([^\n]*)", qml))
        self.assertEqual(len(completed), 1, completed)
        on_completed = completed.pop().strip()
        if on_completed.startswith("{"):
            on_completed = on_completed[1:-1]
        gates = {}
        for anim_id in ("scBootVidDelayGate", "scBootVidHoldFade", "scBootVidEarlyCut", "scPrologueVidHide", "scPrologueEarlyCut"):
            exprs = set(re.findall(rf"id: {anim_id}\n\s*(?:target:[^\n]*running: ([^;\n]*)|[^\n]*\n\s*running: ([^\n]*))", qml))
            exprs = {a or b for a, b in exprs}
            self.assertEqual(len(exprs), 1, (anim_id, exprs))
            gates[anim_id] = self._js(exprs.pop())

        def boot(unlocked_at_start, video, events=()):
            st = dict(isUnlocked=unlocked_at_start, animActive=False, vidReady=video == "ready", vidFailed=video == "failed",
                      vidDone=False, vidEndedNormally=False, finalePath=0)
            st.update({k: v == "true" for k, v in plain.items() if k not in st})

            def val(expr):
                s = dict(st)
                s["vidUnlocked"] = bool(eval(vid_unlocked, {"__builtins__": {}}, s))
                s["vidActive"] = s["animActive"] and s["vidReady"] and not s["vidDone"]
                return bool(eval(expr, {"__builtins__": {}}, s)) if expr is not None else s

            def pick():  # scPickFinalePath (FINALE_PATH_QML), mirrored as in the test above
                s = val(None)
                if not s["animActive"]:
                    return
                if s["vidUnlocked"] and not s["vidEndedNormally"]:
                    st["finalePath"] = 3
                    return
                if st["finalePath"] != 0:
                    return
                if s["vidReady"]:
                    st["finalePath"] = 1
                elif s["vidFailed"]:
                    st["finalePath"] = 2

            # Creation: the bindings evaluate (animActive turns true, onAnimActiveChanged picks), then onCompleted runs.
            st["animActive"] = True
            pick()
            for stmt in (s.strip() for s in on_completed.split(";") if s.strip()):
                if stmt == "scPickFinalePath()":
                    pick()
                else:
                    name, rhs = (x.strip() for x in stmt.split("=", 1))
                    st[name] = bool(eval(self._js(rhs), {"__builtins__": {}}, val(None)))
            for name, value in events:  # later changes; vidUnlocked changes re-pick
                before = val(None)["vidUnlocked"]
                st[name] = value
                if name in ("animActive", "vidReady", "vidFailed") or val(None)["vidUnlocked"] != before:
                    pick()
            return st, {a: val(g) for a, g in gates.items()}

        # Every deck without unlock-to-boot: Engine unlocked before the view exists, and it stays unlocked.
        st, run = boot(True, "ready")
        self.assertEqual(st["finalePath"], 1, "the film path, not the Engine-ready cut")
        self.assertTrue(run["scBootVidDelayGate"] and run["scBootVidHoldFade"] and run["scPrologueVidHide"], run)
        self.assertFalse(run["scBootVidEarlyCut"] or run["scPrologueEarlyCut"], run)
        st, _ = boot(True, "failed")
        self.assertEqual(st["finalePath"], 2, "no clip: the no-film finale, not the Engine-ready cut")
        # An unlock-to-boot deck that is unlocked while the film plays still cuts to the finale.
        st, run = boot(False, "ready", [("isUnlocked", True)])
        self.assertEqual(st["finalePath"], 3)
        self.assertTrue(run["scBootVidEarlyCut"] and run["scPrologueEarlyCut"], run)
        self.assertFalse(run["scBootVidHoldFade"], run)
        st, run = boot(False, "ready")
        self.assertEqual(st["finalePath"], 1)
        self.assertFalse(run["scBootVidEarlyCut"], run)

    # The animation with which stock takes its start picture away, as in Skins/Embedded/Items/SplashScreen.qml of 5.4.0.
    STOCK_GOES = """        SequentialAnimation {
            running: PlanckGUI.views.splashScreenController.viewModel.isUnlocked

            PauseAnimation {
                duration: PlanckGUI.views.splashScreenController.viewModel.hasConfirmation ? 0 : 500
            }

            NumberAnimation {
                target: splashscreen
                property: "opacity"
                duration: PlanckGUI.views.splashScreenController.viewModel.hasConfirmation ? 1000 : 2000
                from: 1
                to: 0
                easing.type: Easing.OutQuad
            }

            PropertyAction {
                target: splashscreenLoader
                property: "active"
                value: false
            }
        }
"""

    WAITS = " && !scBootAnim.stays"  # only where a first-generation deck plays its film

    def _splash_goes(self, qml, first_film=False):
        """(ms from the moment Engine's own thread is free until touches reach the decks, until the picture is gone), hold or no hold.
        first_film: a first-generation deck whose film plays, and nobody touches it."""
        block = re.search(r"\n        SequentialAnimation \{\n(.*?)\n        \}\n", "\n" + qml, re.S)[1]
        running = re.search(r"^            running: ([^\n]*)$", block, re.M)[1]
        self.assertEqual(running.removesuffix(self.WAITS), "PlanckGUI.views.splashScreenController.viewModel.isUnlocked", "waits for something else than Engine")
        stays = 0
        if first_film:
            self.assertTrue(running.endswith(self.WAITS))
            timer = re.findall(r"\n        Timer \{\n(.*?)\n        \}\n", "\n" + qml, re.S)
            self.assertEqual(len(timer), 1)
            self.assertIn("running: scBootAnim.stays && PlanckGUI.views.splashScreenController.viewModel.isUnlocked\n", timer[0])
            self.assertIn("onTriggered: scBootAnim.filmDone = true", timer[0])
            stays = int(re.search(r"interval: (\d+)\n", timer[0])[1])
        out = []
        for confirm in ("true", "false"):
            now = stays
            touch = gone = None
            for kind, body in re.findall(r"^            (\w+) \{(.*?)\}$", block, re.M | re.S):
                if kind == "PropertyAction":
                    what = (re.search(r"target: (\w+)", body)[1], re.search(r'property: "(\w+)"', body)[1], re.search(r"value: (\w+)", body)[1])
                    if what in (("splashscreen", "enabled", "false"), ("splashscreenLoader", "active", "false")):
                        touch = now if touch is None else touch
                    if what == ("splashscreenLoader", "active", "false"):
                        gone = now
                    continue
                ms = re.search(r"duration: (?:[\w.]*hasConfirmation \? (\d+) : )?(\d+)", body)
                now += int(ms[1] if ms[1] and confirm == "true" else ms[2])
            out.append((touch, gone))
        return max(out)

    def test_the_start_picture_goes_as_soon_as_the_dj_can_play(self):
        # Real Engines (JP07, JC11, JP21, JP24): from the moment Engine was ready the start picture took every touch for 2.5 s with stock and for 7 to
        # 20 s with ours, whose hand-over waited for the end of the scene. Rule for every model, whatever plays in the splash: touches reach the decks
        # as soon as the first screen is drawn, and the picture fades in 0.3 s. One exception, the next test.
        self.assertEqual(self._splash_goes(self.STOCK_GOES), (2500, 2500))
        bp = _load_mod("test_bp_splash_goes", BUILD_PACKS)
        edits = dict(bp.edits(False))[bp.ROOT + "Items/SplashScreen.qml"]
        mine = self.STOCK_GOES
        for old, new in edits:  # whatever our edits do to that animation
            if old in mine:
                self.assertEqual(mine.count(old), 1, old)
                mine = mine.replace(old, new)
        touch, gone = self._splash_goes(mine)
        self.assertTrue(17 <= touch <= 60, (touch, mine))  # a frame at least: the decks have been on the screen, under the picture
        self.assertTrue(touch + 250 <= gone <= touch + 350, (gone, mine))
        # The scenes have no say in it: nothing in them holds, times or takes a touch.
        qml = _load_mod("test_splash_anim_goes", SPLASH_ANIM).build_splash_qml_snippet()
        for word in ("TapHandler", "handOver", "finaleShown", "splashscreenLoader.active ="):
            self.assertNotIn(word, qml)

    def test_the_film_of_a_first_generation_deck_stays_no_longer_than_the_official_picture(self):
        # There the film can only begin with Engine's first picture, 2 to 3 s before Engine is ready: gone at once, no DJ would see the car (maintainer on
        # 5.4.0.4: "only the final enginex"). So it stays for as long as stock's own picture does, and ends with the first touch.
        bp = _load_mod("test_bp_splash_stays", BUILD_PACKS)
        mine = self.STOCK_GOES
        for old, new in dict(bp.edits(False))[bp.ROOT + "Items/SplashScreen.qml"]:
            mine = mine.replace(old, new) if old in mine else mine
        official, (touch, gone) = self._splash_goes(self.STOCK_GOES)[1], self._splash_goes(mine, first_film=True)
        self.assertTrue(2000 <= touch < gone <= official, (touch, gone, official))
        sa = _load_mod("test_splash_anim_stays", SPLASH_ANIM)
        qml = sa.build_splash_qml_snippet()
        self.assertEqual(re.findall(r"MouseArea \{ ([^\n]*) \}", qml),
                         ['objectName: "EngineX_BootSkip"; anchors.fill: parent; z: 100; enabled: scBootAnim.stays; onPressed: scBootAnim.filmDone = true'])
        stays = self._js(re.search(r"readonly property bool stays: ([^\n]*)", qml)[1])
        self.assertIn("property bool filmDone: false\n", qml)

        def holds(**kw):
            return bool(eval(stays, {"__builtins__": {}}, {**dict(filmFirst=True, visible=True, bgFailed=False, filmDone=False), **kw}))

        self.assertTrue(holds())
        self.assertFalse(holds(filmDone=True), "touched, or its time is over")
        self.assertFalse(holds(bgFailed=True), "no film (no clip, no player): the decks at once")
        self.assertFalse(holds(filmFirst=False), "every other deck, and the film switched off")
        self.assertFalse(holds(visible=False), "the stock acknowledgement screen")
        # Without the video part of the pack nothing stays.
        self.assertIn("readonly property bool stays: false\n", sa.build_splash_qml_snippet(include_video=False))
        # The film begins where the car comes, in the player as in the splash's clock for title and version, at a picture that stands by itself.
        hook = (REPO_ROOT / "tools/ui-mod/bootvid_hook.h").read_text(encoding="utf-8")
        begins = int(re.search(r'#define BV_FIRST_FROM_MS "(\d+)"', hook)[1])
        self.assertEqual(begins, round((sa.FIRST_FROM_S - 5) * 1000))
        first = re.search(r"\n\t\t\tComponent \{\n\t\t\t\tid: scBootAnimFirst\n(.*?)\n\t\t\t\}\n", qml, re.S)[1]
        for word in ("scPrologue", "logo.png", "stock.png", "Timer", "MouseArea"):
            self.assertNotIn(word, first)
        if shutil.which("ffprobe"):
            out = subprocess.run(["ffprobe", "-v", "error", "-select_streams", "v", "-skip_frame", "nokey", "-show_entries", "frame=pts_time", "-of", "csv=p=0",
                                  str(SPLASH_DIR / "clips/gen1-960x600.mp4")], capture_output=True, text=True, check=True).stdout
            self.assertIn(begins, [round(float(t.strip(",")) * 1000) for t in out.split()])

    def test_the_ultra_pack_lets_go_of_the_start_picture_too(self):
        # Ultra has stock's screen and stock's splash, so stock's 2.5 s.
        bp = _load_mod("test_bp_splash_ultra", BUILD_PACKS)
        with tempfile.TemporaryDirectory(prefix="bootanim-ultra-") as tmp:
            f = pathlib.Path(tmp) / bp.ROOT / "Items/SplashScreen.qml"
            f.parent.mkdir(parents=True)
            f.write_text(self.STOCK_GOES)
            out = bp.ultra_files(pathlib.Path(tmp))
        touch, gone = self._splash_goes(out[bp.ROOT + "Items/SplashScreen.qml"])
        self.assertTrue(touch <= 60 and gone <= 400, (touch, gone))

    @unittest.skipUnless(shutil.which("node"), "Node runs the gate probe's QML JavaScript")
    def test_gate_probe_reports_the_splash_once_the_film_hand_over_ran(self):
        # With the stock hand-over held for the film's finale, the release gate's probe (gate-ui-probe.qml, checks
        # "boot splash unlocked and dismissed (#140)") sampled the splash while the film still played: it must wait for
        # the splash loader to go (bounded by its 40-step budget) before it opens Control Center and reports.
        probe = (REPO_ROOT / "tools/az01-packer/gate-ui-probe.qml").read_text()
        script = r'''
const assert = require('node:assert/strict'), vm = require('node:vm');
const source = require('node:fs').readFileSync(0, 'utf8');
function scenario(heldTicks) {
    const loader = {objectName: 'SplashScreenLoader', active: true, children: []};
    const section = {visible: true, parent: null, children: []};
    const windowRoot = {children: [loader]};
    const log = [];
    const probe = {phase: 0, section: null, tabNames: [], tabTry: 0, splashLoader: null,
        Window: {window: {contentItem: windowRoot}}};
    const context = vm.createContext({probe, Set, step: 0, running: true,
        console: {warn: s => log.push(s)},
        ControlCenterTabNameSettings: 'Settings', ControlCenterTabNameControlCenter: 'ControlCenter',
        PlanckGUI: {views: {splashScreenController: {viewModel: {isUnlocked: true}},
            controlCenter: {openTab: t => log.push('open:' + t + ':' + (loader.active ? 1 : 0)), selectSubTab: () => {}}}}});
    vm.runInContext(source.slice(source.indexOf('    function kids('), source.indexOf('    function report()')), context);
    context.streamingSection = () => section;
    context.report = () => log.push('report:' + (loader.active ? 1 : 0));
    const start = source.indexOf('        onTriggered: {') + '        onTriggered: {'.length;
    const end = source.lastIndexOf('\n        }\n    }\n}');
    vm.runInContext('function tick() {' + source.slice(start, end) + '\n}', context);
    for (let i = 0; i < 60 && context.probe.phase === 0; i++) {
        if (i === heldTicks) loader.active = false; // the film's finale is in: the stock hand-over ran
        context.tick();
    }
    return log;
}
// Film held for 6 ticks (18 s): nothing opens or reports while the splash is up, then one report with it gone.
let log = scenario(6);
assert.deepEqual(log.filter(s => s.startsWith('open:') || s.startsWith('report:')),
    ['open:Settings:0', 'report:0', 'open:ControlCenter:0'], log.join('\n'));
// A splash that never goes still gets reported (as active, so the gate fails) once the 40-step budget is spent.
log = scenario(1000);
assert.deepEqual(log.filter(s => s.startsWith('report:')), ['report:1'], log.join('\n'));
'''
        checked = subprocess.run(["node", "-e", script], input=probe, capture_output=True, text=True)
        self.assertEqual(checked.returncode, 0, checked.stderr)

    @unittest.skipUnless(shutil.which("node"), "Node runs the gate probe's QML JavaScript")
    def test_gate_probe_waits_for_its_screenshot_grab_before_the_next_step(self):
        # 5.4.0.4 r3 gates (JP21, JP24): with no hidden animation left, a still screen draws no frame of its own, and the
        # probe's next step (a whole-tree walk, ~23 s on the build host) ran before the frame that serves report()'s grab,
        # so the screenshot came one walk late, after the gate's look. The probe now holds its next step while the grab is
        # pending (asking the window for a frame each tick), and gives up waiting after 10 ticks.
        probe = (REPO_ROOT / "tools/az01-packer/gate-ui-probe.qml").read_text()
        self.assertIn("probe.grabPending = main.grabToImage(", probe)
        script = r'''
const assert = require('node:assert/strict'), vm = require('node:vm');
const source = require('node:fs').readFileSync(0, 'utf8');
function scenario(servedAfter) {
    const log = [];
    let updates = 0;
    const probe = {phase: 0, section: {visible: true, parent: null, children: []}, tabNames: [], tabTry: 0,
        splashLoader: null, grabPending: false, grabWait: 0,
        Window: {window: {contentItem: {children: []}, update: () => updates++}}};
    const context = vm.createContext({probe, Set, step: 0, running: true, restart: () => {},
        console: {warn: s => log.push(s)},
        ControlCenterTabNameSettings: 'Settings', ControlCenterTabNameControlCenter: 'ControlCenter',
        PlanckGUI: {views: {splashScreenController: {viewModel: {isUnlocked: true}},
            controlCenter: {openTab: t => log.push('open:' + t), selectSubTab: () => {}}}}});
    vm.runInContext(source.slice(source.indexOf('    function kids('), source.indexOf('    function report()')), context);
    context.splashActive = () => false;
    context.report = () => { log.push('report'); probe.grabPending = true };
    const start = source.indexOf('        onTriggered: {') + '        onTriggered: {'.length;
    const end = source.lastIndexOf('\n        }\n    }\n}');
    vm.runInContext('function tick() {' + source.slice(start, end) + '\n}', context);
    let ticksAfterReport = -1;
    for (let i = 0; i < 40; i++) {
        if (ticksAfterReport >= 0 && ++ticksAfterReport === servedAfter) probe.grabPending = false; // the grab's callback ran
        context.tick();
        if (ticksAfterReport < 0 && log.includes('report')) ticksAfterReport = 0;
        if (log.some(s => s.startsWith('SCPROBE tile|') || s.startsWith('SCPROBE error|'))) break; // phase 1 started
    }
    return {log, updates, phase1: log.findIndex(s => s.startsWith('SCPROBE tile|') || s.startsWith('SCPROBE error|'))};
}
// Served after 3 ticks: phase 1 (the next walk) starts only after that, and the window was asked for frames meanwhile.
let r = scenario(3);
assert.ok(r.log.indexOf('report') >= 0 && r.phase1 > r.log.indexOf('report'), r.log.join('\n'));
assert.equal(r.updates, 2, r.log.join('\n'));
// Never served: the probe still moves on after its 10-tick budget.
r = scenario(1000);
assert.ok(r.phase1 >= 0, r.log.join('\n'));
assert.equal(r.updates, 10, r.log.join('\n'));
'''
        checked = subprocess.run(["node", "-e", script], input=probe, capture_output=True, text=True)
        self.assertEqual(checked.returncode, 0, checked.stderr)

    def test_film_off_switch_shows_the_still_picture_and_waits_for_nothing(self):
        # #475 (SC LIVE 4): "add an option to disable or shorten it". libengine-ui-hook.so writes a picture at every Engine
        # start (2x1 = off); the splash reads it synchronously. Off: the boot animation is invisible, so the stock start
        # picture shows, the film scene is never loaded, the stock hand-over does not wait and no touch is taken.
        sa = _load_mod("test_splash_anim_off", SPLASH_ANIM)
        qml = sa.build_splash_qml_snippet()
        hook = (REPO_ROOT / "tools/ui-mod/bootvid_hook.h").read_text(encoding="utf-8")
        path = re.search(r'#define BV_FILM_SWITCH_PATH "([^"]+)"', hook)[1]
        image = re.findall(r"\n\t\t\tImage \{ id: scBootFilmSwitch; ([^\n]*) \}", qml)
        self.assertEqual(image, [f'source: "file://{path}"; asynchronous: false; cache: false; visible: false'])
        # Declared after the Loader: Qt completes it first, so the switch is read before the Loader would load a scene.
        self.assertLess(qml.index("id: scBootAnimLoader"), qml.index("id: scBootFilmSwitch"))
        self.assertIn("active: scBootAnim.visible && splashscreenLoader.active\n", qml)

        off = self._js(re.search(r"readonly property bool filmOff: ([^\n]*)", qml)[1].replace("scBootFilmSwitch.", "sw_"))

        class Status:
            Ready, Error, Null = "Ready", "Error", "Null"

        def film_off(status, w, h):
            return bool(eval(off, {"__builtins__": {}}, {"Image": Status, "sw_status": status, "sw_implicitWidth": w,
                                                         "sw_implicitHeight": h}))

        self.assertTrue(film_off("Ready", 2, 1))
        self.assertFalse(film_off("Ready", 1, 1), "film on")
        self.assertFalse(film_off("Error", 0, 0), "no picture (an older hook): as before, the film plays")
        self.assertFalse(film_off("Null", 0, 0), "not read yet")

        shown = self._js(re.search(r"\n\t\t\tvisible: (!\(splashscreen[^\n]*)", qml)[1])

        def visible(filmOff, confirm=False, allowed=True):
            return bool(eval(shown, {"__builtins__": {}}, {"filmOff": filmOff, "splashscreen": _Splash(confirm, allowed)}))

        class _Splash:
            def __init__(self, confirm, allowed):
                self.hasConfirmation = self.isReady = confirm
                self.allowBootFilm = allowed

        self.assertTrue(visible(False))
        self.assertFalse(visible(False, allowed=False), "the film must not run behind a selected scene or upload")
        self.assertFalse(visible(True))
        self.assertFalse(visible(False, confirm=True), "the stock acknowledgement screen, as before")
        # The hook reads the switch where it used to start the player, when the UI pack loads; the opt-in early player of
        # first-generation decks reads the same key.
        c = (REPO_ROOT / "tools/ui-mod/engine_ui_hook.c").read_text(encoding="utf-8")
        self.assertIn("bootvid_boot(UI_ROOT, hf_perf_mode_get() != HF_PERF_ULTRA);", c)
        self.assertNotIn("bootvid_start(UI_ROOT", c)

    def _check_overlay(self, data, upright=False):
        self.assertEqual((data[:8], struct.unpack_from("<I", data, 8)[0]), (b"EXSTART1", 2))
        at, seen = 12, []
        for _ in range(2):
            x, y, w, h, *times = struct.unpack_from("<8I", data, at)
            px = data[at + 32:at + 32 + 2 * w * h]
            at += 32 + 2 * w * h
            self.assertEqual(len(px), 2 * w * h)
            self.assertTrue(0 < w <= 1280 - x and 0 < h <= 800 - y)
            self.assertTrue(any(px[0::2]) and any(px[1::2]))
            seen.append((x, times))
        self.assertEqual(at, len(data))
        # Beside the official "5.4.0", which the clip has: in with its slide, out when the logo flies off. Then the finale's badge, which stays.
        # SYSTEM ONE's film lies on its right side in the clip, so what is at the bottom of its screen is at the left.
        if upright:
            self.assertLess(seen[0][0], 100)
            self.assertLess(seen[1][0], 200)
        else:
            self.assertGreaterEqual(seen[0][0], 1210)
        self.assertEqual(seen[0][1], [1450 if upright else 1350, 1850, 2600, 3050])
        self.assertEqual(seen[1][1], [18200, 18700, 0, 0])

    def test_a_film_that_runs_already_goes_on_in_the_splash(self):
        # #475: on a 32-bit second-generation unit the film starts on the screen 10 to 16 s before Engine draws (start_film.h). The hook
        # then writes a 1x2 picture: the splash shows that film from where it is, starts none of its own and keeps nobody waiting for its end.
        sa = _load_mod("test_splash_anim_runs", SPLASH_ANIM)
        qml = sa.build_splash_qml_snippet()
        hook = (REPO_ROOT / "tools/ui-mod/bootvid_hook.h").read_text(encoding="utf-8")
        sizes = {}
        for name in ("play", "off", "runs", "first"):
            png = bytes(int(b, 16) for b in re.findall(r"0x[0-9a-f]{2}", re.search(r"bv_film_%s_png\[\] = \{(.*?)\};" % name, hook, re.S)[1]))
            self.assertEqual(png[:8], b"\x89PNG\r\n\x1a\n")
            sizes[name] = struct.unpack(">II", png[16:24])
            pos = 8
            while pos < len(png):  # Qt refuses a picture with a wrong checksum
                n, kind = struct.unpack(">I4s", png[pos:pos + 8])
                self.assertEqual(zlib.crc32(png[pos + 4:pos + 8 + n]), struct.unpack(">I", png[pos + 8 + n:pos + 12 + n])[0], (name, kind))
                pos += 12 + n

        class Status:
            Ready, Error, Null = "Ready", "Error", "Null"

        def says(prop, status, size):
            expr = self._js(re.search(r"readonly property bool %s: ([^\n]*)" % prop, qml)[1].replace("scBootFilmSwitch.", "sw_"))
            return bool(eval(expr, {"__builtins__": {}}, {"Image": Status, "sw_status": status, "sw_implicitWidth": size[0], "sw_implicitHeight": size[1]}))

        self.assertEqual({n: tuple(says(p, "Ready", v) for p in ("filmOff", "filmRuns", "filmFirst")) for n, v in sizes.items()},
                         {"play": (False, False, False), "off": (True, False, False), "runs": (False, True, False), "first": (False, False, True)})
        self.assertFalse(says("filmRuns", "Error", (0, 0)) or says("filmFirst", "Error", (0, 0)))
        self.assertIn("sourceComponent: scBootAnim.filmRuns ? scBootAnimRunning : scBootAnim.filmFirst ? scBootAnimFirst : (PlanckGUI.views.isPortrait", qml)
        running = re.search(r"\n\t\t\tComponent \{\n\t\t\t\tid: scBootAnimRunning\n(.*?)\n\t\t\t\}\n", qml, re.S)[1]
        for of_its_own in ("scPrologue", "scFinale", "scBootTitle", "scBootVersion", "delay"):
            self.assertNotIn(of_its_own, running)
        self.assertIn(f'source: "{sa.DEFAULT_VIDEO_SENTINEL_URL}"', running)
        self.assertIn("bgFailed: scBootRunTex.status === Image.Error", running)  # the player died: the still start picture, and no waiting
        # SYSTEM ONE's upright film lies on its right side in the clip: turned back and over the whole screen.
        self.assertIn("readonly property bool upright: parent.height > parent.width\n\t\t\t\t\t\trotation: upright ? 270 : 0\n", running)
        self.assertIn("scale: upright ? Math.max(parent.width / 800, parent.height / 1280) : Math.max(parent.width / 1280, parent.height / 800)", running)
        # Without the video part (its shader is missing) nothing of it is there.
        self.assertNotIn("filmRuns", sa.build_splash_qml_snippet(include_video=False))

    def test_start_film_player_never_takes_the_screen(self):
        # What start_film.h promises: it can only write a picture into /dev/fb0. Opening the display's own device, a pan, a mode or a mapping of
        # the frame buffer (wrong memory behind the display's IOMMU on these kernels) could leave Engine without the screen or worse.
        code = (REPO_ROOT / "tools/bootvid/start_film.h").read_text(encoding="utf-8")
        code = re.sub(r"/\*.*?\*/|//[^\n]*", "", code, flags=re.S)
        self.assertNotIn("/dev/dri", code)
        self.assertEqual(set(re.findall(r"\bFBIO\w+", code)), {"FBIOGET_VSCREENINFO", "FBIOGET_FSCREENINFO"})
        # Mapped are the shared memory, and the buffer of the picture on the screen where somebody handed us one (a descriptor for just that buffer).
        self.assertEqual(sorted(re.findall(r"\bmmap\(([^;]*?)\);", code)), ["NULL, f->size, PROT_READ | PROT_WRITE, MAP_SHARED, f->fd, 0", "NULL, total, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0"])
        self.assertRegex(code, r"if \(dmabuf >= 0\) \{\s*f->map = mmap\(NULL, f->size")
        self.assertIn("const int fd = open(shm,", code)
        self.assertIn("f->fd = dmabuf >= 0 ? dmabuf : open(path, O_RDWR | O_CLOEXEC);", code)

    @unittest.skipUnless(shutil.which("ffmpeg"), "ffmpeg decodes the clip")
    def test_start_film_begins_with_the_official_start_picture(self):
        # The player draws only when the film's first picture is the one on the panel, and nobody may see the change-over.
        for name, stock in (("gen2-start", "1280x800"), ("az04-systemone-start", "800x1280")):
            clip = SPLASH_DIR / f"clips/{name}.mp4"
            out = subprocess.run(["ffmpeg", "-v", "error", "-i", str(clip), "-frames:v", "1", "-pix_fmt", "yuv420p", "-f", "rawvideo", "-"],
                                 capture_output=True, check=True).stdout
            self.assertEqual(len(out), 1280 * 1200)
            self.assertLess(max(abs(c - 128) for c in out[1280 * 800:]), 3, "the official picture has no colour")
            st = _load_mod("test_splash_tool_start", SPLASH_TOOL)
            w, h, px = st.read_png(str(SPLASH_DIR / stock / "stock.png"))
            self.assertEqual(f"{w}x{h}", stock)
            shown = [min(255, ((max(0, y - 16) * 149 >> 1) + 32) >> 6) for y in range(256)]  # start_film.h start_line
            # The upright picture lies on its right side in the clip: its pixel x, y is the clip's 1279 - y, x.
            off = [abs(shown[out[i if w > h else (i % w) * 1280 + 1279 - i // w]] - px[4 * i + 1]) for i in range(0, w * h, 7)]
            self.assertLess(sum(off) / len(off), 0.1, name)
            self.assertLess(sum(o > 24 for o in off) / len(off), 0.001, name)
            self.assertLess(clip.stat().st_size, 5_000_000, "it shares the bundle's room with intro.mp4")

    @unittest.skipUnless(shutil.which("ffprobe"), "ffprobe reads the clip")
    def test_start_film_has_only_the_pictures_the_eye_needs(self):
        # #475: with thirty pictures a second a real SC LIVE 4 was ready 4 s later. The clips are the ones of render_start_clip.py's table.
        rc = _load_mod("test_render_start_clip", REPO_ROOT / "tools/bootvid/render_start_clip.py")
        for name, art in (("gen2-start", "1280x800"), ("az04-systemone-start", "800x1280")):
            out = subprocess.run(["ffprobe", "-v", "error", "-select_streams", "v", "-show_entries", "frame=pts_time", "-of", "csv=p=0", str(SPLASH_DIR / f"clips/{name}.mp4")],
                                 capture_output=True, text=True, check=True).stdout
            at = [float(t.strip(",")) for t in out.split()]
            want = [i / rc.FPS for i in rc.pictures(json.loads((SPLASH_DIR / art / "spec.json").read_text()))]
            self.assertEqual(len(at), len(want), name)
            self.assertLess(max(abs(a - b) for a, b in zip(at, want)), 0.002, name)
            rate = lambda a, b: sum(a <= t < b for t in at) / (b - a)
            self.assertLess(len(at), 300, name)
            self.assertLessEqual(rate(1.9, 2.6), 3, "the logo stands still")
            self.assertLessEqual(rate(11, 14.5), 10.3, "the field")
            for a, b in ((5, 7.5), (8.7, 9.5), (10, 11), (14.5, 17)):
                self.assertGreaterEqual(rate(a, b), 19.5, "the camera flies or turns")
            self.assertLess(max(b - a for a, b in zip(at, at[1:]) if a >= 5), 0.11, "nowhere a jump")
            self.assertTrue(2.2 <= next(t for t in at if t >= 2.2) < 2.6, "the still start picture is taken from here (START_STILL_MS)")

    def test_early_boot_player_service_obeys_the_film_switch(self):
        # #475: enginex-bootvid.service plays the clip before Engine; its ExecCondition is run here as written.
        unit = (REPO_ROOT / "rootfs-overlay/etc/systemd/system/enginex-bootvid.service").read_text(encoding="utf-8")
        found = re.findall(r"^ExecCondition=/bin/sh -c '([^'\n]*)'$", unit, re.M)
        self.assertEqual(len(found), 1, "the service must stay out of the way when the film is off")
        with tempfile.TemporaryDirectory() as tmp:
            conf = pathlib.Path(tmp) / "settings.conf"
            cmd = found[0].replace("/data/enginex/ui/settings.conf", str(conf))
            run = lambda: subprocess.run(["sh", "-c", cmd], capture_output=True).returncode
            self.assertEqual(run(), 0, "no settings.conf: as before")
            conf.write_text("lang=en\n")
            self.assertEqual(run(), 0, "no key: as before")
            conf.write_text("lang=en\nboot_film=0\n")
            self.assertEqual(run(), 1, "off: the service is skipped")

    def test_doc_shots_render_without_the_held_splash_unless_asked(self):
        # The film keeps Engine's splash up until its finale; under llvmpipe its timeline runs slow, so documentation shots
        # and probes taken a few seconds after Engine's GUI is free showed the splash for ~20 s more. doc-shots.sh starts
        # Engine with the stock -noSplashScreen and without the film player unless DOC_SHOT_SPLASH=1.
        script = (REPO_ROOT / "tools/az01-packer/doc-shots.sh").read_text(encoding="utf-8")
        self.assertIn("SPLASH_ARGS=-noSplashScreen SPLASH_ENV=ENGINEX_BOOTVID=0\n", script)
        self.assertIn('[ "${DOC_SHOT_SPLASH:-0}" != 1 ] || SPLASH_ARGS= SPLASH_ENV=\n', script)
        engines = re.findall(r"[^\n]*/usr/Engine/Engine -d0[^\n]*", script)
        self.assertEqual(len(engines), 2, engines)
        for line in engines:
            self.assertIn("$SPLASH_ENV /usr/Engine/Engine -d0 $SPLASH_ARGS ", line)
        self.assertIn("DOC_SHOT_SPLASH=1", script.split("set -euo pipefail", 1)[0])  # documented in the usage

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
            # The start picture goes when Engine is ready, in the pack of every language and in the Ultra pack.
            for lang in out.iterdir():
                f = lang / "Skins/Embedded/Items/SplashScreen.qml"
                if f.is_file():
                    touch, gone = self._splash_goes(f.read_text(encoding="utf-8"))
                    self.assertTrue(touch <= 60 and gone <= 400, (lang.name, touch, gone))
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
                ("SCLIVE4", 38, 1850, "icons/splash/1280x800/intro.mp4", "icons/splash/800x1280"),
                ("PRIME4G2", 32, 2400, "icons/splash/1280x800/intro.mp4", "icons/splash/800x1280"),
                ("SYSTEMONE", 32, 2400, "icons/splash/800x1280/intro.mp4", "icons/splash/1280x800"),
            ):
                ui_tar = bdb.ui_packs_tar(tar_path, prefix=prefix)
                import io
                with tarfile.open(fileobj=io.BytesIO(ui_tar), mode="r:") as mtf:
                    mnames = set(mtf.getnames())
                self.assertIn(want_clip, mnames)
                # The start film (#475): SYSTEM ONE's start picture stands upright and has its own.
                upright = prefix == "SYSTEMONE"
                at = "icons/splash/" + ("800x1280" if upright else "1280x800")
                self.assertEqual({n for n in mnames if "/start." in n}, {f"{at}/start.mp4", f"{at}/start.ovl"})
                with tarfile.open(fileobj=io.BytesIO(ui_tar), mode="r:") as mtf:
                    self._check_overlay(mtf.extractfile(f"{at}/start.ovl").read(), upright)
                    clip = "az04-systemone-start" if upright else "gen2-start"
                    self.assertEqual(mtf.extractfile(f"{at}/start.mp4").read(), (SPLASH_DIR / f"clips/{clip}.mp4").read_bytes())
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
