#!/usr/bin/env python3
"""docs/OFFICIAL-BUGS.md is what is opened first when an official version is out: what it names must exist, and its code check must find every place.

The places are looked up in the table of engine_ui_hook.c, so a field that is renamed there or a repair that is taken out shows here. With the official
programs of the lab the tool also has to find each place of the first generation's program again where it is.
"""
import re
import sys
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO / "tools/az01-packer"))
from legacy_names import lab_engine  # noqa: E402

BOOK = (REPO / "docs/OFFICIAL-BUGS.md").read_text()
try:
    import official_bug_sites as sites
except ModuleNotFoundError as e:
    if e.name != "numpy":
        raise
    sites = None
GEN1, SCLIVE4 = lab_engine("gen1"), lab_engine("sclive4")


class Program:
    def __init__(self, build):
        found = re.search(r'\{(?:\.name = )?"%s",\s*(?:\.\w+ = )?"((?:\\x[0-9a-f]{2}){20})"' % re.escape(build), sites.HOOK.read_text())
        self.id = bytes.fromhex(found[1].replace("\\x", ""))


class BookTest(unittest.TestCase):
    def rows(self):
        return [line for line in BOOK.split("\n") if line.startswith("| ") and line.count(" | ") == 6]

    def test_the_rows_named_are_in_the_checklist(self):
        have = set(re.findall(r"^\| (\d+) \|", (REPO / "docs/REGRESSION-CHECKLIST.md").read_text(), re.M))
        named = {n for line in self.rows() for n in line.split(" | ")[2].split(", ") if n.isdigit()}
        self.assertGreater(len(named), 50)
        self.assertEqual(named - have, set())

    def test_a_repair_without_a_check_is_in_the_list_of_our_debt(self):
        debt = set(re.findall(r"\b\d+\b", BOOK[BOOK.index("## Repairs without a check"):]))
        for line in self.rows():
            if line.split(" | ")[5].startswith("no check yet"):
                self.assertLessEqual({n for n in line.split(" | ")[2].split(", ") if n.isdigit()}, debt, line[:90])

    def test_the_files_and_switches_named_exist(self):
        for path in set(re.findall(r"`((?:tools|pkg|docs|rootfs-overlay)/[\w./-]+)", BOOK)):
            self.assertTrue((REPO / path).exists(), path)
        switches = set(re.findall(r'^    X\(\w+, "([\w-]+)"\)', (REPO / "tools/ui-mod/hook_features.h").read_text(), re.M))
        for line in self.rows()[1:]:
            for name in re.findall(r"`([a-z]+(?:-[a-z]+)*)`", line.split(" | ")[3]):
                self.assertIn(name, switches, line[:90])
        c_tests = (REPO / "tools/dev/c-tests.txt").read_text()
        for name in set(re.findall(r"`((?:[a-z0-9]+-)+[a-z0-9]+)`", "".join(line.split(" | ")[5] for line in self.rows()))):
            self.assertRegex(c_tests, r"(?m)^%s " % re.escape(name))

    @unittest.skipUnless(sites, "needs numpy")
    def test_the_code_check_has_every_place(self):
        missing = {"5.4.0": set(), "5.4.0-sclive4": set(), "5.4.0-az04": {1132, 614}}  # those two are no matter for the 64-bit units
        for build, without in missing.items():
            name, where = sites.places(Program(build))
            self.assertEqual(name, build)
            self.assertEqual({row for row, _, place, _, _ in sites.PLACES if not where(place)}, without, build)
        asked = [line.split(" | ") for line in self.rows() if "code check" in line.split(" | ")[5]]
        checked = {row[2].split(", ")[0] for row in asked if row[3] != "`flush-zero`"}
        self.assertEqual(checked, {str(row) for row, *_ in sites.PLACES} | {str(row) for row, _, ask in sites.WHOLE if ask is not sites.flush_zero})
        self.assertEqual(len([row for row in asked if row[3] == "`flush-zero`"]), 1)  # the one that is no place but a missing instruction

    @unittest.skipUnless(sites, "needs numpy")
    def test_flush_to_zero_is_told_by_the_warning_and_by_what_sets_it(self):
        warning = b"Flush to zero not applied. This may lead to audio dropouts and/or freezes."
        nothing = [0xE1A00000, 0xEEF11A10, 0xEEF1FA10]  # nop, and two that only read it
        for wide, words, sets in ((False, nothing, 0xEEE13A10), (True, [0xD503201F, 0xD53B4400], 0xD51B4403)):  # vmsr fpscr, r3; msr fpcr, x3
            engine = type("Made", (), {"wide": wide, "file": warning, "words": sites.np.array(words, dtype="<u4")})
            self.assertIn("still there", sites.flush_zero(engine))
            engine.words = sites.np.array(words + [sets], dtype="<u4")
            self.assertTrue(sites.flush_zero(engine).startswith("1 instructions"), sites.flush_zero(engine))
            engine.file = b""
            self.assertIn("no longer", sites.flush_zero(engine))

    @unittest.skipUnless(sites, "needs numpy")
    def test_a_file_layer_that_claims_ordered_writes_is_told(self):
        layer = b"NetworkVirtualFilesystem"
        for wide, says in ((False, [0xE52DB004, 0xE3A00B03, 0xE28DB000, 0xE28BD000, 0xE49DB004, 0xE12FFF1E]), (True, [0xD503245F, 0x52818000, 0xD65F03C0])):
            engine = type("Made", (), {"wide": wide, "file": layer, "words": sites.np.array([0xE1A00000, *says, 0xE1A00000], dtype="<u4")})
            self.assertIn("still there", sites.unordered_writes(engine))
            engine.words = sites.np.array([0xE1A00000, *says[:-1], 0, 0xE1A00000], dtype="<u4")
            self.assertIn("not there", sites.unordered_writes(engine))
            engine.file = b""
            self.assertIn("no longer", sites.unordered_writes(engine))

    @unittest.skipUnless(sites and GEN1 and SCLIVE4, "needs the official programs")
    def test_the_places_are_found_in_another_program(self):
        known, new = sites.Engine(SCLIVE4), sites.Engine(GEN1)
        there, own = sites.places(known)[1], sites.places(new)[1]
        for row, what, place, before, n in sites.PLACES[::5]:
            a, right = known.behind_thunk(there(place)) - before, new.behind_thunk(own(place)) - before
            with self.subTest(what=what):
                self.assertEqual(sites.find(known, new, a, n)[1], right)


if __name__ == "__main__":
    unittest.main()
