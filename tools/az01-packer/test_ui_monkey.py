"""ui-monkey.sh's report, and the static side of what it found (#499). Run: python3 -m unittest test_ui_monkey"""
import importlib.util
import json
import platform
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
sys.path.insert(0, str(HERE))
import legacy_names as legacy  # noqa: E402

LAB = Path(legacy.LAB)
spec = importlib.util.spec_from_file_location("ui_monkey_report", HERE / "ui_monkey_report.py")
umr = importlib.util.module_from_spec(spec)
spec.loader.exec_module(umr)


def write_arm(root, name, texts, memory=(), runs="1\tdone\t143\t\n"):
    d = Path(root) / name
    d.mkdir()
    (d / "qt.tsv").write_text("".join("%d\t%s\tSceneGraph\tdefault\t%s\n" % (i * 10, t[0], t[1]) for i, t in enumerate(texts)))
    (d / "runs.tsv").write_text(runs)
    (d / "memory.tsv").write_text("seconds\tkind\tkB\n" + "".join("%d\tengine\t%d\n" % m for m in memory))


START = ("W", "UIMK START|JP07|enginex|tour|seed=1|JP07|")
END = ("W", "UIMK TOUR-DONE|stuck=0|dead=0|errors=0")


class Report(unittest.TestCase):
    def run_report(self, *arms, **kw):
        out = []
        with tempfile.TemporaryDirectory() as tmp:
            for a in arms:
                write_arm(tmp, *a[:2], **(a[2] if len(a) > 2 else {}))
            rc = umr.report(tmp, out=out.append, **kw)
        return rc, "\n".join(out)

    def test_a_stock_warning_at_another_line_is_not_new(self):
        # #499: our pack adds lines above a stock warning; file and text are the same.
        rc, text = self.run_report(
            ("stock-tour", [START, ("W", 'qrc:/C/ActionPads.qml:67: Error: Cannot assign to non-existent property "note"'), END]),
            ("enginex-tour", [START, ("W", 'qrc:/C/ActionPads.qml:127: Error: Cannot assign to non-existent property "note"'), END]))
        self.assertEqual(rc, 0, text)

    def test_only_enginex_prints_it(self):
        rc, text = self.run_report(
            ("stock-tour", [START, END]),
            ("enginex-tour", [START, ("W", "UIMK PAGE|tour|browse.files"), ("W", "UIMK TAP|row|10,20"),
                              ("W", "qrc:/S/Handler.qml:16: TypeError: Cannot read property 'x' of null"),
                              ("W", "qrc:/S/Handler.qml:18: TypeError: Cannot read property 'x' of null"), END]))
        self.assertEqual(rc, 1, text)
        self.assertIn("NEW x2 on tour/browse.files: qrc:/S/Handler.qml:16: TypeError", text)
        self.assertIn("after TAP|row|10,20", text)

    def test_layout_and_colour_warnings_count(self):
        for t in ("qrc:/a/B.qml:376:5: QML Loader: Detected anchors on an item that is managed by a layout. This is undefined behavior; use Layout.alignment instead.",
                  "qrc:/a/B.qml:11494:25: Unable to assign [undefined] to QColor",
                  '<Unknown File>: QML QQuickAnchors: Binding loop detected for property "leftMargin"'):
            with self.subTest(t=t):
                rc, text = self.run_report(("stock-tour", [START, END]), ("enginex-tour", [START, ("W", t), END]))
                self.assertEqual(rc, 1, text)

    def test_crash_hang_stuck_dead_and_memory(self):
        grow = [(i * 5, 400000 + i * 1000) for i in range(60)]
        cases = [
            ({"runs": "1\texit\t139\t\n"}, [START, END], "died with status 139"),
            ({"runs": "1\ttimeout\t137\t\n"}, [START, END], "stopped by the harness (timeout)"),
            ({}, [("W", "x")], "never reached the pages"),
            ({}, [START], "the page tour never ended"),
            ({}, [START, END, ("W", "UIMK STUCK|ep3|MessageBox")], "STUCK: ep3|MessageBox"),
            ({}, [START, END, ("W", "UIMK DEAD|ep4|no swipe")], "DEAD: ep4|no swipe"),
            ({}, [START, END, ("F", "UIMK CRASH|11|pc=libqml.so+0x10|lr=Engine+0x20|Main")], "CRASH: 11|pc=libqml.so+0x10|lr=Engine+0x20|Main"),
            ({"memory": grow}, [START, END], "memory grows by 12000 kB per minute"),
        ]
        for kw, texts, want in cases:
            with self.subTest(want=want):
                rc, text = self.run_report(("stock-tour", [START, END]), ("enginex-monkey", texts, kw))
                self.assertEqual(rc, 1, text)
                self.assertIn(want, text)

    def test_a_lost_swipe_action_is_a_finding(self):
        def arm(*left):
            return [START, ("W", "UIMK SWIPE|Streamed TIDAL|streamed|left|" + ",".join(left) + "|shown=x"), END]
        rc, text = self.run_report(("stock-tour", arm("Deck 1", "Prepare", "Stem")), ("enginex-tour", arm("Deck 1", "Prepare")))
        self.assertEqual(rc, 0, text)
        rc, text = self.run_report(("stock-tour", arm("Deck 1", "Prepare")), ("enginex-tour", arm()))
        self.assertEqual(rc, 1, text)
        self.assertIn('the streamed row "Streamed TIDAL" lost stock\'s left action: Deck 1, Prepare', text)

    def test_a_knob_or_back_that_goes_nowhere_is_a_finding(self):
        # An owner's SC5000: a window without a place in ControlFocusNode's list took both away until a finger closed it. The probe looks all the time.
        rc, text = self.run_report(("stock-tour", [START, END]), ("enginex-monkey", [START, END, ("W", 'UIMK KNOB|7|BACK goes nowhere|{"dialog":true}')]))
        self.assertEqual(rc, 1, text)
        self.assertIn("KNOB: 7|BACK goes nowhere", text)

    def test_a_failed_page_step_is_a_finding(self):
        rc, text = self.run_report(("stock-tour", [START, END]), ("enginex-tour", [START, ("W", "UIMK FAIL|Track Info Label: x"), END]))
        self.assertEqual(rc, 1, text)
        self.assertIn("FAIL: Track Info Label: x", text)

    def test_a_drive_arm_without_its_drives_is_a_finding(self):
        # Fails before: the drive service did not start (a "+" in the work folder's name is no D-Bus address), Engine showed no drive, and the
        # usb arm ended calm, with no pull and no eject behind it.
        rc, text = self.run_report(("stock-tour", [START, END]), ("enginex-usb", [START, ("W", "UIMK TIMEOUT|drives come"), ("W", "UIMK USB|drives|Demo Tracks"), END]))
        self.assertEqual(rc, 1, text)
        self.assertIn("the USB drives never came", text)

    def test_a_regular_quit_is_no_crash(self):
        rc, text = self.run_report(("stock-tour", [START, END]),
                                   ("enginex-monkey", [START, END], {"runs": "1\texit\t0\tREBOOT\n2\tdone\t143\t\n"}))
        self.assertEqual(rc, 0, text)


class Text(unittest.TestCase):
    def rows(self, *lines):
        return [(0, "W", "t", "default", "UIMK TEXT|" + line) for line in lines]

    def test_cut_overlapping_and_english_text_is_listed(self):
        got = umr.text_review(self.rows(
            "en.settings.0.0|10|10|100|20|300|0|Output Resampler", "zh-Hans.settings.0.0|10|10|100|20|300|0|Output Resampler",
            "zh-Hans.settings.0.0|10|40|100|20|300|0|Pioneer", "zh-Hans.settings.0.0|10|70|300|20|200|0|很长的一行",
            "zh-Hans.settings.0.0|10|100|200|20|200|1|切掉的一行", "zh-Hans.settings.0.0|10|130|200|20|200|0|左边",
            "zh-Hans.settings.0.0|100|135|200|20|200|0|右边", "en.settings.0.0|10|200|60|20|300|0|Audio",
            "es.settings.0.0|10|200|60|20|300|0|Audio"))
        self.assertEqual(got, ["ENGLISH zh-Hans.settings.0.0: Output Resampler", "CUT zh-Hans.settings.0.0: 很长的一行",
                               "CUT zh-Hans.settings.0.0: 切掉的一行", "OVERLAP zh-Hans.settings.0.0: 左边 <> 右边"])

    def test_layers_over_the_deck_view_are_no_overlap(self):
        for page in ("browse.search.0", "deck.trackinfo.0", "sources.0", "main.0"):
            with self.subTest(page=page):
                self.assertEqual(umr.text_review(self.rows("en.%s|10|10|100|20|100|0|Under" % page, "en.%s|10|10|100|20|100|0|Over" % page)), [])

    def test_lines_next_to_each_other_are_not_an_overlap(self):
        self.assertEqual(umr.text_review(self.rows("en.cc.0|10|10|100|20|100|0|One", "en.cc.0|10|30|100|20|100|0|Two",
                                                   "en.cc.0|112|10|100|20|100|0|Three")), [])


class Fixes(unittest.TestCase):
    """What the first runs of ui-monkey.sh found in the pack."""
    @classmethod
    def setUpClass(cls):
        s = importlib.util.spec_from_file_location("bp_monkey", REPO / "tools/ui-mod/build_packs.py")
        cls.bp = importlib.util.module_from_spec(s)
        s.loader.exec_module(cls.bp)
        cls.qrc = LAB / "5.4.0" / "qrc"
        cls.built = None

    @classmethod
    def tearDownClass(cls):
        if cls.built:
            cls.built.cleanup()

    @classmethod
    def packs(cls):
        """The shipped packs, built once for the tests that read them."""
        if not cls.built:
            cls.built = tempfile.TemporaryDirectory()
            subprocess.run([sys.executable, str(REPO / "tools/ui-mod/build_packs.py"), "--qrc", str(cls.qrc), "--out", cls.built.name + "/packs"],
                           check=True, capture_output=True)
        return Path(cls.built.name) / "packs"

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_breadcrumb_index_survives_the_detached_model(self):
        # Fails before: scDetachAll() leaves the current item without a model until replace(), and the stock handler threw
        # "Cannot read property 'sourceParentIndex' of null" on every library, source and language change.
        rel = "Skins/Embedded/Views/BrowseView/Components/BreadcrumbView/Handlers/CurrentModelIndexHandler.qml"
        body = ("        if (stackView.currentItem) {\n"
                "            if (breadcrumbView.currentIndex >= 0 && breadcrumbView.currentItemChildModel) {\n"
                "                currentItemChildModel.sourceParentIndex\n"
                "            } else {\n"
                "                stackView.currentItem.model.sourceParentIndex\n"
                "            }\n"
                "        } else {\n"
                "            undefined\n"
                "        }\n")
        if self.qrc.is_dir():
            self.assertIn(body, (self.qrc / rel).read_text(), "the stock handler changed")
        for old, new in self.bp.edits(False).get(rel, []):
            self.assertEqual(body.count(old), 1)
            body = body.replace(old, new)
        script = ("const run = (stackView, last) => {\n"
                  "  const breadcrumbView = {currentIndex: -1, currentItemChildModel: null}, currentItemChildModel = null\n"
                  "  const currentModelIndexHandler = {currentModelIndex: last}\n"
                  "  return eval(" + json.dumps(body) + ")\n}\n"
                  "const out = [run({currentItem: {model: {sourceParentIndex: 7}}}, 3), run({currentItem: {model: null}}, 3), run({currentItem: null}, 3)]\n"
                  "console.log(JSON.stringify(out.map(x => x === undefined ? 'undefined' : x)))\n")
        r = subprocess.run(["node", "-"], input=script, capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr[-400:])
        self.assertEqual(json.loads(r.stdout), [7, 3, "undefined"])

    def test_every_style_name_exists(self):
        # Fails before: Style.font03Color (the read-only prompt's button border) and Style.errorColor (the USB banner's) are in
        # neither Style module; Qt then logs "Unable to assign [undefined] to QColor" and the item keeps its default colour.
        if not self.qrc.is_dir():
            self.skipTest(f"{self.qrc} not found (run on the build host)")

        def modules(t):
            return set(re.findall(r"^import\s+(EngineOS\.UI\.Style|UIKit\.Style)\b", t, re.M))

        def names(t):
            return set(re.findall(r"(?<![\w.])Style\.(\w+)", t))
        known = {}
        for f in self.qrc.rglob("*.qml"):
            t = f.read_text("utf-8", "replace")
            for m in modules(t):
                known.setdefault(m, set()).update(names(t))
        self.assertGreater(len(known["EngineOS.UI.Style"]), 100)
        pack, bad = self.packs() / "en", []
        for f in sorted(pack.rglob("*.qml")):
            t = f.read_text("utf-8", "replace")
            rel = f.relative_to(pack)
            stock = names((self.qrc / rel).read_text("utf-8", "replace")) if (self.qrc / rel).is_file() else set()
            mine = names(t) - stock
            have = set().union(*(known.get(m, set()) for m in modules(t))) if modules(t) else set()
            if modules(t):
                bad += ["%s: Style.%s" % (rel, n) for n in sorted(mine - have)]
        self.assertEqual(bad, [], "names no stock file uses from the same Style module: check that they exist")

    def test_our_button_icons_take_the_colour_stock_writes(self):
        # Fails before: stock's BasicButtonBase sets color, implicitWidth and implicitHeight on every iconItem. The SoundSwitch
        # button's plain Image has no color ("Cannot assign to non-existent property "color"" each time a status bar was built),
        # and with one added the read-only implicitWidth threw next (real Engine, JP07). ColoredImage, stock's icon type, has all.
        icon = re.search(r"\n( *)iconItem: ([\w.]+) \{\n([\s\S]*?)\n\1\}", self.bp.SOUNDSWITCH_BUTTON)
        self.assertEqual(icon.group(2), "Icons.ColoredImage")
        self.assertIn("useOriginal: true", icon.group(3), "the logo keeps its green")
        if self.qrc.is_dir():
            bar = (self.packs() / "en/Skins/Embedded/Views/StatusBar/LegacyStatusBar.qml").read_text()
            self.assertIn("import UIKit.Icons as Icons\n", bar)
            self.assertNotRegex(bar, r"iconItem: (?:Image|Item|Rectangle) \{")
            written = set(re.findall(r"\bitem\.(\w+) = ", (self.qrc / "Skins/UIKit/Elements/private/BasicButtonBase.qml").read_text()))
            self.assertEqual(written, {"color", "implicitWidth", "implicitHeight"}, "stock's button writes other icon properties now")

    def test_our_prompts_buttons_follow_the_language(self):
        # Fails before: these passed Prompt.Cancel | Prompt.Ok and the like, whose button texts Engine only has in English, under
        # a translated title and message. The one left is the drive-profile prompt that stands in for stock's own.
        flags = []
        for f in ("settings_copy.qml", "build_packs.py"):
            for line in (REPO / "tools/ui-mod" / f).read_text().splitlines():
                if re.search(r"\boptions: Prompt\.", line):
                    flags.append(line.strip())
        self.assertEqual(len(flags), 1, flags)
        self.assertIn("scCopySummary(preview)", flags[0])

    @unittest.skipUnless(shutil.which("node"), "Node is needed to exercise QML JavaScript")
    def test_copy_settings_asks_in_the_deck_language_and_the_accept_button_accepts(self):
        source = (REPO / "tools/ui-mod/settings_copy.qml").read_text()
        functions = "".join(re.search(r"\n    function %s\([\s\S]*?\n    }\n" % n, source).group(0) for n in ("scCopyConfirm", "scCopySourcePrompt"))
        script = ("const Prompt = {Cancel: 1, Ok: 2, No: 4, Yes: 8, AcceptRole: 'accept', RejectRole: 'reject'}, posted = [], asked = []\n"
                  "const PlanckGUI = {views: {prompts: {post: p => { posted.push(p); return {finished: {connect: f => { p.answer = f }}} }}}}\n"
                  "const scT = s => 't:' + s, scCopyEscape = s => s, scCopyPlaying = () => false, scCopyNotice = () => {}, scCopySummary = () => ''\n"
                  "const scCopyCapture = () => ({}), scCopyCurrentDrive = () => '', scCopyRequest = action => asked.push(action)\n"
                  "const Planck = {quit: () => {}}, QuitReasons = {}, scCopyOfferExtras = () => {}, scCopyViewsFound = false, scCopyMidiFound = false, scCopyExtrasChecks = null\n"
                  "let scCopySeenIncoming = ''\n" + functions +
                  "scCopyConfirm(null, false, false)\nscCopySourcePrompt({token: 'x', peer: 'p'})\n"
                  "const out = posted.map(p => p.options.map(o => [o.text, o.role]))\n"
                  "posted[1].answer(posted[1].options[1].role); posted[1].answer(posted[1].options[0].role)\n"
                  "console.log(JSON.stringify([out, asked]))\n")
        r = subprocess.run(["node", "-"], input=script, capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr[-600:])
        buttons, asked = json.loads(r.stdout)
        self.assertEqual(buttons, [[["t:Cancel", "reject"], ["t:OK", "accept"]], [["t:No", "reject"], ["t:Yes", "accept"]]])
        self.assertEqual(asked, ["allow", "deny"])

    def test_every_button_label_we_write_has_its_translations(self):
        # Fails before (real Engine, zh-Hans, zh-Hant, es): the "Undo" button of "Undo last copy" and "Undo copied logins" stayed
        # English under its translated label.
        rows = {r[0] for r in (l.split("\t") for l in (REPO / "tools/ui-mod/i18n.tsv").read_text().splitlines()) if len(r) == 4}
        labels = set(re.findall(r'\bbuttonText: "([A-Z][^"\\]*)"', (REPO / "tools/ui-mod/build_packs.py").read_text()))
        self.assertIn("Undo", labels)
        self.assertEqual(sorted(labels - rows), [])

    def test_track_info_labels_fit_their_column(self):
        # Fails before (real Engine, Spanish): "Tipo de archivo" ran into the value ("Tipo de archWAV") and "Lanzamiento" into its
        # "-". Stock's Track Info gives these labels a narrow fixed column; nine characters fit it.
        rows = {r[0]: r[1:] for r in (l.split("\t") for l in (REPO / "tools/ui-mod/i18n.tsv").read_text().splitlines()) if len(r) == 4}
        for label in ("Album", "Genre", "Label", "Source", "Release", "File Type"):
            with self.subTest(label=label):
                self.assertLessEqual(len(rows[label][2]), 9, rows[label][2])

    def test_every_view_controller_exists(self):
        # Fails before: PlanckGUI.views.controlCenterView is in no Engine 5.4.0 build, so "poll faster while the Control Center is
        # open" (the settings poll and the settings-copy poll) never held. Stock's own QML reads controlCenter.isOpen.
        if not self.qrc.is_dir():
            self.skipTest(f"{self.qrc} not found (run on the build host)")
        view = re.compile(r"\bPlanckGUI\.views\.(\w+)")
        known = set()
        for f in self.qrc.rglob("*.qml"):
            known.update(view.findall(f.read_text("utf-8", "replace")))
        self.assertIn("controlCenter", known)
        bad = set()
        for f in (self.packs() / "en").rglob("*.qml"):
            bad.update("%s: PlanckGUI.views.%s" % (f.name, n) for n in set(view.findall(f.read_text("utf-8", "replace"))) - known)
        self.assertEqual(sorted(bad), [], "view controllers no stock file uses: check that Engine has them")
        for text in ((REPO / "tools/ui-mod/settings_copy.qml").read_text(), self.bp.SERVICES_MAIN):
            self.assertIn("PlanckGUI.views.controlCenter.isOpen", text)


class Runner(unittest.TestCase):
    def test_a_drive_service_that_does_not_start_ends_the_run(self):
        runner = (HERE / "ui-monkey.sh").read_text()
        guard = re.search(r'    grep -q ready "\$O/drives\.log" \|\| \{.*\}\n', runner).group(0)
        for said, code in (("plugged USB-A\nready\n", 0), ("Error.BadAddress\n", 1)):
            with self.subTest(said=said), tempfile.TemporaryDirectory() as tmp:
                (Path(tmp) / "drives.log").write_text(said)
                r = subprocess.run(["bash", "-eu", "-c", guard], env={"O": tmp, "PATH": "/usr/bin:/bin"}, capture_output=True, text=True)
                self.assertEqual(r.returncode, code, r.stdout + r.stderr)
                self.assertEqual("the drive service did not start" in r.stdout, bool(code))

    def test_the_hook_comes_from_the_source_under_test(self):
        # Fails before: the armhf boards took rootfs-overlay's binary, which is rebuilt only for a release, so a run tested
        # yesterday's hook under today's pack.
        runner = (HERE / "ui-monkey.sh").read_text()
        self.assertNotIn("rootfs-overlay/etc/enginex/libengine-ui-hook.so", runner)
        self.assertEqual(len(re.findall(r'OUT="\$W/libengine-ui-hook\.so" sh build\.sh', runner)), 2, "armhf and arm64")

    def test_a_finished_run_keeps_its_evidence_and_drops_its_weight(self):
        # Fails before: every run left its unpacked image and stand-ins behind (11 GB after a day of runs on one build host).
        runner = (HERE / "ui-monkey.sh").read_text()
        block = re.search(r'    if \[ "\$\{UIMONKEY_KEEP:-0\}" != 1 \]; then\n.*?\n    fi\n', runner, re.S).group(0)
        heavy = ["rootfs.ext2", "music/a.wav", "enginex-suite", "demo.db", "packs/en/x", "qtlog.so", "stock-tour/root/x"]
        evidence = ["unpack.log", "stock-tour/qt.tsv", "stock-tour/memory.tsv", "stock-tour/shots/000.png"]
        for keep in ("0", "1"):
            with self.subTest(keep=keep), tempfile.TemporaryDirectory() as tmp:
                for name in heavy + evidence:
                    (Path(tmp) / name).parent.mkdir(parents=True, exist_ok=True)
                    (Path(tmp) / name).write_text("x")
                subprocess.run(["bash", "-eu", "-c", block], check=True, env={"W": tmp, "UIMONKEY_KEEP": keep, "PATH": "/usr/bin:/bin"})
                self.assertEqual([n for n in evidence if not (Path(tmp) / n).is_file()], [])
                self.assertEqual([(Path(tmp) / n).exists() for n in heavy], [keep == "1"] * len(heavy))

    def test_the_battery_models_have_mains_power(self):
        # Fails before: PRIME GO's Engine found no power_supply files and powered off before any page (both UIs).
        runner = (HERE / "ui-monkey.sh").read_text()
        block = runner[runner.index('case "$BOARD" in\n    JP11 | JP11S | NH10)'):]
        block = block[:block.index("esac") + 4]
        with tempfile.TemporaryDirectory() as tmp:
            for board, want in (("JP11", True), ("JP11S", True), ("NH10", True), ("JP07", False)):
                with self.subTest(board=board):
                    r = Path(tmp) / board
                    subprocess.run(["bash", "-eu", "-c", block], check=True, env={"BOARD": board, "R": str(r), "PATH": "/usr/bin:/bin"})
                    online = r / "sys/class/power_supply/az01-ac-power/online"
                    self.assertEqual(online.is_file() and online.read_text() == "1\n", want)

    @unittest.skipUnless(sys.platform.startswith("linux") and shutil.which("gcc"), "needs gcc on Linux (run on the build host)")
    def test_a_crash_names_its_module(self):
        # The shim's handler: a fault after the probe's first line leaves where it happened, and the process still dies of it.
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            (t / "main.c").write_text(
                '#include <stddef.h>\n#include <stdint.h>\n#include <signal.h>\n'
                'struct context { int version, line; const char *file, *function, *category; };\n'
                'struct qstring { void *d; const uint16_t *ptr; ptrdiff_t size; };\n'
                'typedef void (*handler)(int, const struct context *, const struct qstring *);\n'
                'extern handler install(handler h) __asm__("_Z22qInstallMessageHandlerPFv9QtMsgTypeRK18QMessageLogContextRK7QStringE");\n'
                'static handler got;\n'
                'static void keep(int type, const struct context *c, const struct qstring *s) { (void)type; (void)c; (void)s; }\n'
                'int main(void) { static const uint16_t text[] = {\'U\',\'I\',\'M\',\'K\',\' \',\'X\'};\n'
                '  struct qstring s = {0, text, 6}; install(keep); got = install(keep); (void)got;\n'
                '  extern void tee_probe(const struct qstring *); tee_probe(&s); raise(SIGSEGV); return 0; }\n')
            (t / "shim_test.c").write_text('#include "%s"\nvoid tee_probe(const struct qstring *s) { tee(1, NULL, s); }\n' % (HERE / "ui-monkey-log.c"))
            subprocess.run(["gcc", "-O0", "-Wall", "-o", str(t / "a"), str(t / "shim_test.c"), str(t / "main.c"), "-ldl", "-lpthread"], check=True, capture_output=True)
            r = subprocess.run([str(t / "a")], env={"UIMONKEY_LOG": str(t / "log"), "PATH": "/usr/bin:/bin"}, capture_output=True)
            log = (t / "log").read_text()
        self.assertEqual(r.returncode, -11, r.stderr)
        # Where it was is read from ARM's registers.
        where = r"pc=[^|]+\+0x[0-9a-f]+\|lr=" if platform.machine() in ("aarch64", "armv7l") else r"a\n"
        self.assertRegex(log, r"UIMK CRASH\|11\|" + where)


if __name__ == "__main__":
    unittest.main()
