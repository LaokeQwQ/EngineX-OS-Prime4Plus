#!/usr/bin/env python3
"""The places where the hook makes the job that saves a song's tempo wait for the one that saves the song are right in every supported Engine.

Reads tt_* from engine_ui_hook.c and checks them in the official Engine files themselves (lab copies): the two table entries belong to
UpdateTrackBPMJob and to Task and hold those functions; the code that makes a job called "Saving track" names the functions the hook
looks for; and Task's run calls the function it finds at the place the hook reads. The wait itself: tools/ui-mod/test_track_turns.c.
"""
import re
import struct
import unittest
from pathlib import Path

import legacy_names as legacy

HOOK = Path(__file__).resolve().parents[1] / "ui-mod/engine_ui_hook.c"
ENGINES = {"5.4.0": "gen1", "5.4.0-sclive4": "sclive4", "5.4.0-az04": "az04"}
# The code of each place that makes a job of this name, one for each function in tt_save.
MADE = {"5.4.0": [(0xf2c2d8, 0xf2c480), (0x1d2cbc0, 0x1d2cca8)], "5.4.0-sclive4": [(0xf39760, 0xf39908), (0x1d94338, 0x1d94420)],
        "5.4.0-az04": [(0xfff4e8, 0xfff700), (0x1bc2280, 0x1bc2400)]}
NAME = b"Saving track\0"


def rows():
    text, out = HOOK.read_text(encoding="utf-8"), {}
    n = r"(0x[0-9a-f]+)"
    for m in re.finditer(rf"\.tt_bpm_slot = {n} \+ {n}, \.tt_bpm_fn = {n}, \.tt_task_slot = {n} \+ {n}, \.tt_task_fn = {n},\s*"
                         rf"\.tt_save = \{{([^}}]*)\}}, \.tt_invoker = {n}, \.tt_cover_slot = {n} \+ {n}, \.tt_cover_fn = {n}", text):
        build = re.findall(r'\{(?:\.name = )?"(5\.\d\.\d[\w.-]*)"', text[:m.start()])[-1]
        g = m.groups()
        out[build] = [int(x, 16) for x in g[:6]] + [[int(x, 16) for x in g[6].split(",")], int(g[7], 16), [int(x, 16) for x in g[8:]]]
    return out


class Engine:
    def __init__(self, path):
        d = self.d = Path(path).read_bytes()
        self.wide = d[4] == 2
        if self.wide:
            ph, sh = struct.unpack_from("<QQ", d, 32)
            size, count, ssize, scount = struct.unpack_from("<HHHH", d, 54)
            heads = [struct.unpack_from("<IIQQQQ", d, ph + i * size) for i in range(count)]
            self.load = [(v, o, n) for t, _, o, v, _, n in heads if t == 1]
            self.rela = {}  # pointers live in the relocations, not in the file image
            for i in range(scount):
                h = struct.unpack_from("<IIQQQQIIQQ", d, sh + i * ssize)
                if h[1] == 4:
                    self.rela.update((off, add) for off, info, add in struct.iter_unpack("<QQq", d[h[4]:h[4] + h[5]])
                                     if info & 0xffffffff == 1027)  # R_AARCH64_RELATIVE
        else:
            ph = struct.unpack_from("<I", d, 28)[0]
            size, count = struct.unpack_from("<HH", d, 42)
            heads = [struct.unpack_from("<IIIII", d, ph + i * size) for i in range(count)]
            self.load = [(v, o, n) for t, o, v, _, n in heads if t == 1]

    def off(self, v):
        return next(o + v - a for a, o, n in self.load if a <= v < a + n)

    def word(self, v):
        return struct.unpack_from("<I", self.d, self.off(v))[0]

    def pointer(self, v):
        return self.rela.get(v, 0) if self.wide else self.word(v)

    def type_of(self, vtable):
        step = 8 if self.wide else 4
        at = self.off(self.pointer(self.pointer(vtable - step) + step))
        return self.d[at:self.d.index(b"\0", at)].decode()

    def named(self, start, end):
        """The addresses the code from start to end makes: ldr + add pc on 32 bits, adrp + add on 64."""
        reg, out = {}, set()
        for pc in range(start, end, 4):
            w = self.word(pc)
            if self.wide:
                if w & 0x9f000000 == 0x90000000:
                    imm = (w >> 5 & 0x7ffff) << 2 | w >> 29 & 3
                    reg[w & 31] = (pc & ~0xfff) + ((imm ^ 0x100000) - 0x100000 << 12)
                elif w & 0xffc00000 == 0x91000000 and (w >> 5 & 31) in reg:
                    out.add(reg[w >> 5 & 31] + (w >> 10 & 0xfff))
            elif w & 0xffff0000 == 0xe59f0000:
                reg[w >> 12 & 15] = self.word(pc + 8 + (w & 0xfff))
            elif w & 0xffff0ff0 == 0xe08f0000 and w & 15 in reg:
                out.add(reg[w & 15] + pc + 8 & 0xffffffff)
        return out

    def naming(self, text):
        """Every place of the program that makes the address of text (32 bits: ldr + add pc)."""
        want = {v + m.start() - o for m in re.finditer(re.escape(text), self.d) for v, o, n in self.load if o <= m.start() < o + n}
        out = []
        for a, o, n in self.load:
            words, reg = struct.unpack_from("<%dI" % (n // 4), self.d, o), {}
            for i, w in enumerate(words):
                if w & 0xffff0000 == 0xe59f0000:
                    j = i + 2 + ((w & 0xfff) >> 2)
                    reg[w >> 12 & 15] = words[j] if j < len(words) else 0
                elif w & 0xffff0ff0 == 0xe08f0000 and reg.get(w & 15) is not None:
                    if reg[w & 15] + a + 4 * i + 8 & 0xffffffff in want:
                        out.append(a + 4 * i)
        return out

    def loads(self, start, end):
        """The places in an object the code reads: ldr rX, [rY, #place], or on 64 bits also through add xZ, xY, #part."""
        part, out = {}, set()
        for w in (self.word(pc) for pc in range(start, end, 4)):
            if not self.wide:
                if w & 0xfff00000 == 0xe5900000 and w >> 16 & 15 != 15:  # not the constants behind the code
                    out.add(w & 0xfff)
            elif w & 0xffc00000 == 0x91000000:
                part[w & 31] = w >> 10 & 0xfff
            elif w & 0xffc00000 == 0xf9400000:
                out.add(part.get(w >> 5 & 31, 0) + (w >> 10 & 0xfff) * 8)
        return out


class TrackTurnsSites(unittest.TestCase):
    def test_every_engine_has_its_row(self):
        self.assertEqual(set(rows()), set(ENGINES))

    def test_places(self):
        found = {name: legacy.lab_engine(build) for name, build in ENGINES.items()}
        missing = sorted(name for name, path in found.items() if path is None)
        if len(missing) == len(found):
            self.skipTest("no lab Engine binaries on this host")
        self.assertEqual(missing, [], "the lab has some of the Engines but not these")
        for name, path in found.items():
            bpm, bpm_slot, bpm_fn, task, task_slot, task_fn, save, invoker, (cover, cover_slot, cover_fn) = rows()[name]
            with self.subTest(engine=name):
                e = Engine(path)
                self.assertEqual((e.type_of(bpm), e.type_of(task)), ("17UpdateTrackBPMJob", "4Task"))
                self.assertEqual((e.pointer(bpm + bpm_slot), e.pointer(task + task_slot)), (bpm_fn, task_fn))
                self.assertEqual((e.type_of(cover), e.pointer(cover + cover_slot)), ("24ReimportTrackMetadataJob", cover_fn))
                self.assertNotEqual(e.pointer(bpm + cover_slot), cover_fn)  # its own way of running, which no other job has
                # The jobs' base class has the same entry for Task (run); the BPM job does its work in one further on.
                self.assertNotEqual(e.pointer(bpm + task_slot), task_fn)
                self.assertEqual(len(save), len(MADE[name]))
                if not e.wide:  # no other place makes a job of that name; one more only shows the words while a song is moved
                    places = [pc for pc in e.naming(NAME) if not any(a <= pc < b for a, b in MADE[name])]
                    self.assertEqual(len(places), 1, [hex(pc) for pc in places])
                    self.assertFalse(e.named(places[0] - 0x60, places[0] + 0x100) & set(save))
                for function, (start, end) in zip(save, MADE[name]):
                    names = e.named(start, end)
                    self.assertTrue([v for v in names if any(a <= v < a + n for a, _, n in e.load)
                                     and e.d[e.off(v):e.off(v) + len(NAME)] == NAME], hex(start))
                    self.assertIn(function, names, hex(start))
                # std::function: whether there is one, and right after it what to call
                self.assertLessEqual({invoker - (8 if e.wide else 4), invoker}, e.loads(task_fn, task_fn + 0xe0))


if __name__ == "__main__":
    unittest.main()
