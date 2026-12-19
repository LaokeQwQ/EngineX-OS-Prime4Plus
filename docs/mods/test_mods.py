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
import unittest

BASE = Path(__file__).resolve().parent
ELF_MACHINE = {"enginex-mod-helper-armv7": (1, 40), "enginex-mod-helper-arm64": (2, 183)}  # (EI_CLASS, e_machine)


class ModTests(unittest.TestCase):
    def test_registry_and_archive_members(self):
        registry = json.loads((BASE / "registry.json").read_text())
        self.assertEqual(registry["updatedAt"], "2026-12-16")
        self.assertEqual(len(registry["mods"]), 16)
        for mod in registry["mods"]:
            blob = (BASE / "packages" / Path(mod["downloadUrl"]).name).read_bytes()
            self.assertEqual(len(blob), mod["size"])
            self.assertEqual(hashlib.sha256(blob).hexdigest(), mod["sha256"])
            with tarfile.open(fileobj=io.BytesIO(blob), mode="r:gz") as tar:
                members = tar.getmembers()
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

    def test_packaged_sources_are_the_committed_sources(self):
        # The archives ship their Go sources: one edited without a rebuild leaves its package stale.
        registry = json.loads((BASE / "registry.json").read_text())
        for mod in registry["mods"]:
            with tarfile.open(BASE / "packages" / Path(mod["downloadUrl"]).name) as tar:
                for member in tar.getmembers():
                    if member.name.startswith("src/"):
                        self.assertEqual(tar.extractfile(member).read(), (BASE / member.name).read_bytes(), member.name)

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
                bin_prefix = (
                    "dual-os-helper" if mod["id"] == "dual-os-switch"
                    else "splash-server" if mod["id"] == "splash-manager"
                    else "enginex-mod-helper"
                )
                for arch_key, (ei_class, machine) in (("armv7", (1, 40)), ("arm64", (2, 183))):
                    name = f"{bin_prefix}-{arch_key}"
                    member = tar.getmember("bin/" + name)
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
