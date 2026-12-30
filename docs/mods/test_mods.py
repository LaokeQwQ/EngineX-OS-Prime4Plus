#!/usr/bin/env python3
"""Package checks for the official Mods; no compiler, dependencies or hardware required.

Run with python3 -B docs/mods/test_mods.py. The Mods' behaviour tests are Go tests
next to their sources (go test ./docs/mods/src/...): the decks have no Python (#208).
"""
import hashlib
import io
import json
from pathlib import Path
import re
import shutil
import struct
import subprocess
import tarfile
import tempfile
import unittest

BASE = Path(__file__).resolve().parent
BUILDER = BASE.parents[1] / "tools/mods/build_official_mods.py"


def load_builder():
    """The official-Mod builder as a module (stdlib only; nothing is built on import)."""
    import importlib.util
    spec = importlib.util.spec_from_file_location("build_official_mods", BUILDER)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


ELF_MACHINE = {"enginex-mod-helper-armv7": (1, 40), "enginex-mod-helper-arm64": (2, 183)}  # (EI_CLASS, e_machine)

# A community Mod for one unit only, packed by its author: its program lies beside mod.json and is for that unit's processor alone.
ONE_UNIT = {"automix-go": ("JP11", "amdb")}


class ModTests(unittest.TestCase):
    def test_registry_and_archive_members(self):
        registry = json.loads((BASE / "registry.json").read_text())
        self.assertEqual(registry["updatedAt"], "2026-12-30")
        self.assertEqual(len(registry["mods"]), 21)
        open_decks = next(m for m in registry["mods"] if m["id"] == "open-decks")
        self.assertEqual((open_decks["version"], open_decks["models"], open_decks["helperArch"], open_decks["license"], open_decks["official"]), ("1.1.0", "All 16 Models", ["armv7", "arm64"], "MIT", False))
        for mod in registry["mods"]:
            blob = (BASE / "packages" / Path(mod["downloadUrl"]).name).read_bytes()
            self.assertEqual(len(blob), mod["size"])
            self.assertEqual(hashlib.sha256(blob).hexdigest(), mod["sha256"])
            with tarfile.open(fileobj=io.BytesIO(blob), mode="r:gz") as tar:
                members = tar.getmembers()
                self.assertLessEqual(sum(member.size for member in members), 16 << 20, mod["id"])
                self.assertTrue(all(m.isfile() and not Path(m.name).is_absolute() and ".." not in Path(m.name).parts for m in members))
                manifest = json.load(tar.extractfile("mod.json"))
                self.assertEqual(manifest["id"], mod["id"])
                self.assertEqual(manifest["version"], mod["version"])
                if not mod["official"]:
                    self.assertTrue(mod["compatibility"])
                if "supportedBoards" in manifest:
                    self.assertEqual(mod["supportedBoards"], manifest["supportedBoards"])
                    self.assertNotEqual(mod["models"], "All 16 Models")
                if (mod["official"] and mod["runtimeStatus"] != "declarative-qml") or mod["runtimeStatus"] == "background-helper":
                    self.assertIn(manifest["script"], tar.getnames())
                else:  # community Mod: declarative QML only
                    self.assertNotIn("script", manifest)
                    self.assertEqual(mod["runtimeStatus"], "declarative-qml")
                for source in manifest.get("qmlFiles", {}):
                    self.assertGreater(len(tar.extractfile(source).read()), 0)
                for source in manifest.get("assets", {}):
                    self.assertGreater(len(tar.extractfile(source).read()), 0)
                if mod["id"] == "keyboard-hebrew":
                    self.assertIn("OFL.txt", tar.getnames())
                    self.assertIn("keyboard_layouts/he_IL/NotoSansHebrew-Regular.ttf", tar.getnames())
            for key in ("name", "summary", "description"):
                self.assertEqual(set(mod[key]), {"s", "t", "e"})

    def test_superseded_catalogue_entry_comes_from_the_builder(self):
        # fe3050c7c marked Minimal Club Mode superseded by editing registry.json alone, so every full rebuild
        # undid it. The builder's metadata now carries the entry; the package's mod.json keeps the plain name.
        builder = load_builder()
        mod = next(m for m in builder.MODS if m["id"] == "minimal-club-mode")
        override = mod["registry_override"]
        entry = next(m for m in json.loads((BASE / "registry.json").read_text())["mods"] if m["id"] == "minimal-club-mode")
        for key, value in override.items():
            self.assertEqual(entry[key], value, key)
        self.assertEqual(list(entry)[list(entry).index("version") + 1], "supersededBy")
        self.assertIn("Superseded", entry["tags"])
        with tarfile.open(BASE / "packages" / Path(entry["downloadUrl"]).name) as tar:
            self.assertEqual(json.load(tar.extractfile("mod.json"))["name"], mod["name"]["e"])
        merged = builder.with_registry_override({"id": "x", "version": "1", "tags": ["a"], "size": 1}, {"tags": ["b"], "supersededBy": "y"})
        self.assertEqual(list(merged), ["id", "version", "supersededBy", "tags", "size"])
        self.assertEqual(merged["tags"], ["b"])

    def test_pinned_archives_are_accepted_only_as_committed(self):
        # dual-os-switch and splash-manager were built with go1.27.3, newer than the build hosts' Go 1.27.1:
        # the builder keeps exactly those bytes (no Go downgrade) and refuses any other archive for them.
        builder = load_builder()
        registry = {m["downloadUrl"].rsplit("/", 1)[1]: m for m in json.loads((BASE / "registry.json").read_text())["mods"]}
        self.assertEqual(set(builder.PINNED_ARCHIVES), {"dual-os-switch-1.0.0.tar.gz", "splash-manager-1.0.3.tar.gz"})
        for name, (sha, reason) in builder.PINNED_ARCHIVES.items():
            path = BASE / "packages" / name
            blob = path.read_bytes()
            self.assertEqual(hashlib.sha256(blob).hexdigest(), sha, name)
            self.assertEqual(registry[name]["sha256"], sha, name)
            self.assertIn("go1.27.3", reason)
            with tarfile.open(fileobj=io.BytesIO(blob), mode="r:gz") as tar:
                files = {m.name: tar.extractfile(m).read() for m in tar.getmembers()}
            self.assertEqual(builder.pinned_archive(path, dict(files)), blob)
            source = next(n for n in files if not n.startswith("bin/"))
            with self.assertRaises(AssertionError):  # a source edited without a rebuild
                builder.pinned_archive(path, dict(files, **{source: files[source] + b"\n"}))
            with self.assertRaises(AssertionError):  # a file added to the sources
                builder.pinned_archive(path, dict(files, **{"README.extra": b"x"}))
            with tempfile.TemporaryDirectory() as temp:  # any other archive under the pinned name
                other = Path(temp) / name
                other.write_bytes(blob[:-1] + bytes([blob[-1] ^ 1]))
                with self.assertRaises(AssertionError):
                    builder.pinned_archive(other, dict(files))

    def test_private_maestro_build_opens_its_own_tab(self):
        # A private build for older firmware carries its own Control Center: that firmware's settings poll does not
        # name the Mod, so the file names itself. The file is only on the deck while the Mod is on.
        import sys
        for folder in ("mods", "ui-mod"):
            sys.path.insert(0, str(BASE.parents[1] / "tools" / folder))
        import build_maestro_mod
        from build_packs import MAESTRO_CONTROL_CENTER
        text = build_maestro_mod.own_tab(MAESTRO_CONTROL_CENTER, "maestro-dmx-studio")
        self.assertIn('readonly property string scMaestroMod: "maestro-dmx-studio"\n', text)
        self.assertNotIn("root.scMaestroMod :", text)
        self.assertIn("const modId = scMaestroMod\n", text)
        with self.assertRaises(SystemExit):
            build_maestro_mod.own_tab(text.replace("scMaestroMod:", "other:"), "maestro-dmx-studio")

    # A unit carries the list of community Mods it was built with (pkg/webui/community_mods.go) and fetches the file that list
    # names from the website. A file that a published version names is joined by a newer one, never taken away: the unit's
    # "Install" would end in "not found" until its owner updates.
    KEPT = {"xdj-az-ui-theme-3.0.0.tar.gz": "daeb3d70ac73252640cddc634d69dbe22e9f27e0d6803a37d54641ded5f7c53f"}  # v5.4.0.4 to v5.4.0.5
    # The one exception: its author has replaced these two and does not offer them any more. A unit whose own list names one of them
    # (v5.4.0.5 r4 to r10, v5.4.0.6) says that the download is not available, and its Mods page leads to the website with the current one.
    WITHDRAWN = {"automix-go-3.0.2.tar.gz", "automix-go-3.3.2.tar.gz"}

    def test_a_file_that_published_units_fetch_stays_online(self):
        for name, sha in self.KEPT.items():
            self.assertEqual(hashlib.sha256((BASE / "packages" / name).read_bytes()).hexdigest(), sha, name)
        listed = {Path(m["downloadUrl"]).name for m in json.loads((BASE / "registry.json").read_text(encoding="utf-8"))["mods"]}
        there = {p.name for p in (BASE / "packages").glob("*.tar.gz")}
        self.assertEqual(there, listed | set(self.KEPT), "a file no list names, or a kept one that is listed again")
        for name in self.WITHDRAWN:
            self.assertNotIn(name, there)
            self.assertTrue([n for n in listed if n.startswith(name.rsplit("-", 1)[0] + "-")], f"nothing replaces {name}")
        for tag in ("v5.4.0.4", "v5.4.0.4-r5", "v5.4.0.5", "v5.4.0.5-r4", "v5.4.0.5-r10", "v5.4.0.6"):  # where the tags are at hand
            old = subprocess.run(["git", "show", f"{tag}:docs/mods/registry.json"], cwd=BASE, capture_output=True, text=True, encoding="utf-8")
            for mod in json.loads(old.stdout)["mods"] if old.returncode == 0 else ():
                if not mod.get("official") and Path(mod["downloadUrl"]).name not in self.WITHDRAWN:
                    path = BASE / "packages" / Path(mod["downloadUrl"]).name
                    self.assertTrue(path.is_file(), f"units with {tag} fetch {path.name} from the website")
                    self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(), mod["sha256"], f"{tag}: {path.name}")

    def test_no_package_ships_macos_metadata(self):
        # keyboard-russian / keyboard-hebrew 1.0.0 once shipped ._main.qml, ._numbers.qml and ._symbols.qml.
        for path in sorted((BASE / "packages").glob("*.tar.gz")):
            with tarfile.open(path) as tar:
                for member in tar.getnames():
                    parts = Path(member).parts
                    self.assertFalse(any(p.startswith("._") or p in (".DS_Store", "__MACOSX") for p in parts), f"{path.name}: {member}")

    def test_builder_refuses_macos_metadata(self):
        builder = load_builder()
        clean = {"mod.json": json.dumps({"id": "demo", "qmlFiles": {"Panel.qml": "EngineXMods/demo/Panel.qml"}}).encode(),
                 "Panel.qml": b"import QtQuick 2.0\nItem {}\n"}
        builder.validate(dict(clean))
        for junk in ("keyboard_layouts/ru_RU/._main.qml", "._README.md", ".DS_Store", "src/demo/.DS_Store", "__MACOSX/Panel.qml"):
            with self.assertRaises(AssertionError, msg=junk):
                builder.validate(dict(clean, **{junk: b"x"}))

    def test_packaged_sources_are_the_committed_sources(self):
        # The archives ship their Go sources: one edited without a rebuild leaves its package stale.
        registry = json.loads((BASE / "registry.json").read_text())
        for mod in registry["mods"]:
            with tarfile.open(BASE / "packages" / Path(mod["downloadUrl"]).name) as tar:
                for member in tar.getmembers():
                    if member.name.startswith(("src/", "pkg/")):
                        source = (BASE if member.name.startswith("src/") else BASE.parent.parent) / member.name
                        self.assertEqual(tar.extractfile(member).read(), source.read_bytes(), member.name)

    def assert_static_program(self, tar, name, ei_class, machine):
        member = tar.getmember(name)
        self.assertEqual(member.mode & 0o111, 0o111, name)
        elf = tar.extractfile(member).read()
        self.assertEqual(elf[:4], b"\x7fELF", name)
        self.assertEqual((elf[4], struct.unpack_from("<H", elf, 18)[0]), (ei_class, machine), name)
        # Static: no PT_INTERP program header, so no libc or loader dependency.
        if ei_class == 1:
            phoff, phentsize, phnum = struct.unpack_from("<I", elf, 28)[0], *struct.unpack_from("<HH", elf, 42)
        else:
            phoff, phentsize, phnum = struct.unpack_from("<Q", elf, 32)[0], *struct.unpack_from("<HH", elf, 54)
        types = [struct.unpack_from("<I", elf, phoff + i * phentsize)[0] for i in range(phnum)]
        self.assertNotIn(3, types, f"{name} is dynamically linked")

    def test_no_package_ships_or_calls_python(self):
        # #208: Engine OS (gen-1, gen-2 and AZ04) has no Python; 1.0.0 helpers could never start.
        registry = json.loads((BASE / "registry.json").read_text())
        for mod in registry["mods"]:
            with tarfile.open(BASE / "packages" / Path(mod["downloadUrl"]).name) as tar:
                manifest = json.load(tar.extractfile("mod.json"))
                for member in tar.getmembers():
                    self.assertFalse(member.name.endswith((".py", ".pyc")), member.name)
                    data = tar.extractfile(member).read()
                    if member.name.endswith((".sh", ".qml")):
                        self.assertNotIn(b"python", data.lower(), member.name)
                if mod["id"] == "tailscale-remote" or mod["runtimeStatus"] == "declarative-qml" or (not mod["official"] and mod["runtimeStatus"] != "background-helper"):
                    continue
                self.assertEqual(manifest["script"], "start.sh")
                self.assertFalse(mod["requiresPython"])
                if mod["id"] in ONE_UNIT:
                    board, program = ONE_UNIT[mod["id"]]
                    self.assertEqual((manifest["supportedBoards"], mod["helperArch"]), ([board], ["armv7"]))
                    self.assert_static_program(tar, program, 1, 40)
                    self.assertIn(program, tar.extractfile("start.sh").read().decode())
                    continue
                bin_prefix = (
                    "open-decks-helper" if mod["id"] == "open-decks"
                    else "dual-os-helper" if mod["id"] == "dual-os-switch"
                    else "splash-server" if mod["id"] == "splash-manager"
                    else "track-tags" if mod["id"] == "track-tags"
                    else "enginex-mod-helper"
                )
                for arch_key, (ei_class, machine) in (("armv7", (1, 40)), ("arm64", (2, 183))):
                    self.assert_static_program(tar, f"bin/{bin_prefix}-{arch_key}", ei_class, machine)
                start = tar.extractfile("start.sh").read().decode()
                self.assertIn("uname -m", start)
                self.assertIn(f"{bin_prefix}-armv7", start)
                self.assertIn(f"{bin_prefix}-arm64", start)

    def test_settings_polish_list_entry_keeps_540_layout_rules(self):
        pkg_path = BASE / "packages/settings-polish-1.1.0.tar.gz"
        with tarfile.open(pkg_path, "r:gz") as tar:
            manifest = json.load(tar.extractfile("mod.json"))
            self.assertEqual(manifest.get("minEngineVersion"), "5.4.0")
            for src in manifest.get("qmlFiles", {}):
                self.assertEqual(
                    tar.extractfile(src).read(),
                    (BASE / "src/settings-polish" / src).read_bytes(),
                    src,
                )
            entry = tar.extractfile("qml/ListEntry.qml").read().decode("utf-8")

        for token in (
            "import QtQuick.Layouts 1.12",
            "property real spacing: 6",
            "id: scMeasure",
            "readonly property var scNeed:",
            "readonly property bool scForcedSpin:",
            "readonly property bool scStacked:",
            "readonly property bool scUseSpinBox:",
            "readonly property bool scCompactRow:",
            "readonly property real scSpinWidth:",
            "scLineShift: scStacked ?",
            "scRightReserve: entry.width > 0 ?",
            "width: entry.scSpinWidth",
            "wrap: true",
            "x: control.width - width",
            "if (text === undefined || text === null) return 0",
            "radius: 6",
        ):
            self.assertIn(token, entry)

        if not shutil.which("node"):
            self.skipTest("Node is required to run ListEntry layout math")

        names = [
            "scAvailWidth", "scGaps", "scUniformWidth", "scFixedRowWidth",
            "scCompactRowWidth", "scSpinNeed", "scForcedSpin", "scSpinBeside",
            "scBesideControl", "scLabelCut", "scStacked", "scLineWidth",
            "scUseSpinBox", "scCompactRow", "scSpinWidth",
        ]
        exprs = {}
        for name in names:
            m = re.search(r"readonly property \w+ " + name + r": (.*)\n", entry)
            self.assertIsNotNone(m, f"missing {name} rule in settings-polish ListEntry.qml")
            exprs[name] = m.group(1).strip()

        script = r"""
const assert = require('node:assert/strict');
const exprs = %s;
const names = %s;
const rule = (width, label, need, narrow, entryWidth, spacing = 6) => {
    const entry = {width, rightMargin: 24, spacing, entryWidth, scLabelWidth: label};
    const scCount = need.length, scNeed = need, scMaxNeed = need.length ? Math.max.apply(null, need) : 0;
    const out = {};
    let code = '';
    for (const n of names) code += `const ${n} = ${exprs[n]};\nout.${n} = ${n};\n`;
    new Function('entry', 'narrow', 'scCount', 'scNeed', 'scMaxNeed', 'out', code)(entry, narrow, scCount, scNeed, scMaxNeed, out);
    return out;
};
// SC LIVE 2 (JP20, zh-Hans): 10-option Pad Mode Button row must collapse into a SpinBox without overlapping label/scrollbar.
const pad = rule(1104, 170, [106, 134, 168, 178, 118, 134, 212, 166, 128, 198], false, 136, 6);
assert.equal(pad.scForcedSpin, true);
assert.equal(pad.scUseSpinBox, true);
assert.ok(pad.scSpinWidth >= pad.scSpinNeed && pad.scSpinWidth <= pad.scLineWidth, `spin ${pad.scSpinWidth} need ${pad.scSpinNeed} line ${pad.scLineWidth}`);
let checked = 0;
for (const narrow of [true, false])
  for (const width of [480, 679, 752, 800, 1024, 1104, 1280])
    for (const label of [60, 130, 170, 254, 320, 420])
      for (const need of [[60], [88, 70], [296, 176], [120, 120, 120], [90, 90, 90, 90], [60, 60, 60, 60, 60], [106, 134, 168, 178, 118, 134, 212, 166, 128, 198]])
        for (const entryWidth of [104, 128, 136, 176, 232]) {
            const r = rule(width, label, need, narrow, entryWidth, 6);
            const control = r.scUseSpinBox ? r.scSpinWidth : (r.scCompactRow ? r.scCompactRowWidth : r.scFixedRowWidth);
            const line = Math.max(180, width - 24 - 24);
            const where = `width ${width} label ${label} need ${need} narrow ${narrow} entryWidth ${entryWidth}`;
            assert.ok(control <= (r.scStacked ? r.scLineWidth : r.scAvailWidth) + 1e-9, `${where}: control ${control} > ${r.scStacked ? r.scLineWidth : r.scAvailWidth}`);
            if (need.length > 1 && !r.scStacked)
                assert.ok(label <= Math.max(80, width - 48 - (control + 16)) + 1e-9, `${where}: label ${label} cut beside ${control}`);
            if (r.scUseSpinBox && need.length > 1)
                assert.ok(r.scSpinWidth >= Math.min(r.scSpinNeed, Math.floor(line)) - 1e-9, `${where}: spin ${r.scSpinWidth} < ${r.scSpinNeed}`);
            checked++;
        }
assert.ok(checked > 2000);
""" % (json.dumps(exprs), json.dumps(names))
        result = subprocess.run(["node", "-e", script], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
