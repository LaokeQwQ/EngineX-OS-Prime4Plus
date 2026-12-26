"""Which EngineX lines does each Mod of the registry hide?

A Mod brings a whole copy of a screen, made from the version its author had. Up to 5.4.0.5 r7 every line we added to that screen later was
gone while the Mod was on. From r8 on a unit lays what changed since then into the copy (pkg/mods, carry.go), and only what the author has
changed too stays theirs. This looks at the screens as a unit shows them: every file a listed Mod replaces, fitted to the English pack
built from this tree, is compared with the stock file and with ours. It fails when a line of ours is missing, or a stock line we took out
is back, that is not in KNOWN. Then look whether the unit could have kept it (internal/qmlpage), tell the Mod's author, and put the case
into KNOWN with the reason. Mods belong to their authors: nothing here changes one.
"""
import collections
import json
import legacy_names as legacy
import os
import packs_once
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
import unittest

REPO = Path(__file__).resolve().parents[2]
QRC = Path(legacy.LAB) / "5.4.0/qrc"
PAGES = Path(legacy.LAB) / "page-history.tar.xz"
MODS = REPO / "docs/mods"

# "<id> <version>" -> (why it is known, {file: how many lines it hides or brings back}, None for a Mod that draws every screen its own
# way). A new version of a Mod is looked at anew, and a number is raised only after a look at the lines the failure prints.
KNOWN = {
    "xdj-az-ui-theme 3.1.3": (
        "a theme that draws its screens anew: no Track Gain badge, no Tap waveform to preview, hidden Beat FX are listed (#457)", None),
    "practice-mode 1.0.1": (
        "one line in each of four files, which its author has changed too, so theirs stays: the phase meter does the same in other words "
        "(#530); a deck under a control record shows its own tempo as in 5.4.0.5 (#537); SHIFT + tap does not pass its Needle Lock (#553). "
        "The last two are said in the release notes",
        {"Skins/Embedded/Items/Bpm.qml": 1, "Skins/Embedded/Views/MainView/PhaseMeter.qml": 1,
         "Skins/EngineOS/UI/CompositeControls/Deck/DeckItem/BpmInfo.qml": 1,
         "Skins/Embedded/Views/Common/WaveformOverview/WaveformOverviewWithNeedleLock.qml": 1}),
}


def words(line):
    return " ".join(line.split())


def counted(text):
    """The lines that say something: no comments, no lone brackets, no bare `Item {`."""
    lines = (words(line) for line in text.splitlines())
    return collections.Counter(x for x in lines if re.search(r"\w", x) and not re.match(r"(//|/\*|\*)", x)
                               and not re.fullmatch(r"[\w.]+ \{", x))


def hidden(stock, ours, mod):
    """(lines of ours the Mod's file lacks, stock lines we took out that it brings back)"""
    stock, ours, mod = counted(stock), counted(ours), counted(mod)
    return sorted((ours - stock - (mod - stock)).elements()), sorted(((stock - ours) & (mod - ours)).elements())


def fitted(packs, packages, out):
    """The screens of all packages as a unit with these packs shows them: {"<id> <version>": folder}"""
    ui = packs.parent / "ui"
    ui.mkdir()
    (ui / "packs").symlink_to(packs)
    done = subprocess.run(["go", "test", "./pkg/mods/", "-run", "TestFitTheScreensOfThePackages", "-count=1", "-v"], cwd=REPO, capture_output=True, text=True,
                          env={**os.environ, "MODS_FIT": f"{ui}:{packages}:{out}"})
    assert done.returncode == 0 and "--- PASS" in done.stdout, done.stdout[-3000:] + done.stderr[-1000:]
    return {folder.name: folder for folder in out.iterdir()}


def replaced(package):
    """(manifest, {path in the interface: the Mod's text}) of a Mod package, read in memory only."""
    with tarfile.open(package) as tar:
        files = {m.name.removeprefix("./"): m for m in tar.getmembers() if m.isfile()}

        def read(name):
            return tar.extractfile(files[name]).read().decode("utf-8")

        name = min((n for n in files if n.split("/")[-1] == "mod.json"), key=len)
        manifest = json.loads(read(name))
        top = name[:-len("mod.json")]
        return manifest, {to: read(top + src) for src, to in (manifest.get("qmlFiles") or {}).items()
                          if not to.startswith("EngineXMods/")}


class CompareTest(unittest.TestCase):
    STOCK = "Item {\n    wrap: true\n    x: 1\n}\n"
    OURS = "Item {\n    wrap: !stopAtEnds\n    x: 1\n    // why\n    property bool stopAtEnds: false\n}\n"

    def test_a_file_from_before_our_change_is_found(self):
        self.assertEqual(hidden(self.STOCK, self.OURS, self.STOCK + "\n    y: 2\n"),
                         (["property bool stopAtEnds: false", "wrap: !stopAtEnds"], ["wrap: true"]))

    def test_a_file_with_our_lines_is_fine_however_it_is_indented(self):
        self.assertEqual(hidden(self.STOCK, self.OURS, "Rectangle {\n  Item {\n\twrap: !stopAtEnds\n  }\n property bool stopAtEnds: false\n}"), ([], []))

    def test_a_line_we_use_twice_must_be_there_twice(self):
        self.assertEqual(hidden("a: 1\n", "a: 1\na: 1\nb: 2\nb: 2\n", "a: 1\nb: 2\n"), (["a: 1", "b: 2"], []))


@unittest.skipUnless(QRC.is_dir() and PAGES.is_file() and shutil.which("go"), "needs Go, the stock 5.4.0 QML and the screens of the released versions of the firmware lab")
class RegistryTest(unittest.TestCase):
    def test_no_mod_hides_a_line_of_ours_that_is_not_known(self):
        registry = json.loads((MODS / "registry.json").read_text(encoding="utf-8"))["mods"]
        self.assertGreater(len(registry), 10)
        problems, seen = [], set()
        with tempfile.TemporaryDirectory() as tmp:
            packs = Path(tmp) / "packs"
            built = packs_once.run(["python3", str(REPO / "tools/ui-mod/build_packs.py"), "--history", str(PAGES), "--qrc", str(QRC), "--out", str(packs)],
                                   capture_output=True, text=True)
            self.assertEqual(built.returncode, 0, built.stderr)
            shown = fitted(packs, MODS / "packages", Path(tmp) / "shown")
            for entry in registry:
                manifest, files = replaced(MODS.parent / entry["downloadUrl"])
                name = f"{manifest['id']} {manifest['version']}"
                self.assertEqual(name, f"{entry['id']} {entry['version']}")
                for path, text in sorted(files.items()):
                    stock, ours = QRC / path, packs / "en" / path
                    if not ours.is_file():   # a file of the Mod's own, or a stock file we do not touch
                        continue
                    text = (shown[name] / path).read_text(encoding="utf-8")
                    lost, back = hidden(stock.read_text(encoding="utf-8") if stock.is_file() else "", ours.read_text(encoding="utf-8"), text)
                    if not lost and not back:
                        continue
                    known = KNOWN.get(name, ("", {}))[1]
                    seen.add((name, None if known is None else path))
                    if known is None or len(lost) + len(back) <= known.get(path, 0):
                        continue
                    problems.append(f"{name} replaces {path}: {len(lost)} lines of ours hidden, {len(back)} stock lines back (known: {known.get(path, 0)})\n"
                                    + "".join(f"    - {x[:150]}\n" for x in lost[:60]) + "".join(f"    + {x[:150]}\n" for x in back[:60]))
        self.assertFalse(problems, "\n" + "\n".join(problems))
        stale = {(name, path) for name, (_, files) in KNOWN.items() for path in files or [None]} - seen
        self.assertFalse(stale, "these hide nothing any more: take them out of KNOWN")


if __name__ == "__main__":
    unittest.main()
