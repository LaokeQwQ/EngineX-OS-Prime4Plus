#!/usr/bin/env python3
"""The scratch buffer slot the DVS hook replaces (#333, #506) is the right one in every supported Engine.

    ENGINEX_ENGINES=<dir with engine-5.4.0-gen1, engine-5.4.0-sclive4, engine-5.4.0-az04> python3 test_dvs_scratch_site.py

Reads dvs_scratch_slot / dvs_scratch_fn from engine_ui_hook.c and checks, in the stock Engine file itself, that the slot
belongs to the vtable of JogWheelScratchControl (by its typeinfo name) and holds that function. Engines that are not in
the directory are skipped; without any the test is skipped.

Key Lock on a deck that a record drives (#333) calls three handlers of the player's TimeStretchingModifier itself: "a scratch has started" sets its byte "held",
"a scratch is over" clears it and asks for "plays", and "nudged" multiplies the event's number by the tempo and the trim. That is read here from their first
instructions, with the offsets the hook uses. And the sound of that deck is read by a function in the vtable of ElastiqueReader (dvs_read.h).
SLIP and loop rolls (#506) are told to its SlipModeModifier through five functions of its vtable; what each of them reads and writes first is checked as well.
"""
import os
import re
import struct
import unittest
from pathlib import Path

HOOK = Path(__file__).with_name("engine_ui_hook.c")
ENGINES = {"5.4.0": "engine-5.4.0-gen1", "5.4.0-sclive4": "engine-5.4.0-sclive4", "5.4.0-az04": "engine-5.4.0-az04"}
CLASS = b"22JogWheelScratchControl\0"


def rows():
    text = HOOK.read_text(encoding="utf-8")
    out = {}
    for m in re.finditer(r"\.dvs_scratch_slot = (0x[0-9a-f]+) \+ (0x[0-9a-f]+), \.dvs_scratch_fn = (0x[0-9a-f]+), \.dvs_ts_start_fn = (0x[0-9a-f]+), \.dvs_ts_stop_fn = (0x[0-9a-f]+), \.dvs_ts_nudge_fn = (0x[0-9a-f]+), \.dvs_slip_vtable = (0x[0-9a-f]+),", text):
        name = re.findall(r'\{(?:\.name = )?"(5\.\d\.\d[\w.-]*)"', text[:m.start()])[-1]
        out[name] = tuple(int(x, 16) for x in m.groups())
    return out


def words(wide):
    """The hook's own offsets of the stretcher's words, for 64 and for 32 bit."""
    found = re.findall(r"DVS_TS_TEMPO = (\w+), DVS_TS_TRIM = (\w+), DVS_TS_LOCK = (\w+), DVS_TS_HELD = (\w+), DVS_TS_PLAYS = (\w+), DVS_EV_RATIO = (\d+)", HOOK.read_text(encoding="utf-8"))
    return [int(x, 0) for x in found[0 if wide else 1]]


def readers():
    """{engine: (vtable of the reader, its function for another speed, its function for one sample)}"""
    text, out = HOOK.read_text(encoding="utf-8"), {}
    for m in re.finditer(r"\.keylock_reader_vtable = (0x[0-9a-f]+), \.keylock_begin_fn = 0x[0-9a-f]+, \.keylock_tempo_fn = (0x[0-9a-f]+), \.keylock_read_fn = (0x[0-9a-f]+),", text):
        out[re.findall(r'\{(?:\.name = )?"(5\.\d\.\d[\w.-]*)"', text[:m.start()])[-1]] = tuple(int(x, 16) for x in m.groups())
    return out


def slip_words(wide):
    found = re.findall(r"DVS_IN_SLIP = (\w+), DVS_SL_BPM = (\w+), DVS_SL_NUDGE = (\w+), DVS_SL_PLAYS = (\w+), DVS_SL_SCRATCH = (\w+), DVS_SL_ON = (\w+), DVS_EV_FLAG = (\w+)", HOOK.read_text(encoding="utf-8"))
    return [int(x, 0) for x in found[0 if wide else 1]]


class Engine:
    def __init__(self, path):
        self.d = Path(path).read_bytes()
        self.wide = self.d[4] == 2
        if self.wide:
            ph, sh = struct.unpack_from("<QQ", self.d, 32)
            size, count, ssize, scount = struct.unpack_from("<HHHH", self.d, 54)
            heads = [struct.unpack_from("<IIQQQQ", self.d, ph + i * size) for i in range(count)]
            self.load = [(v, o, n) for t, _, o, v, _, n in heads if t == 1]
        else:
            ph, sh = struct.unpack_from("<II", self.d, 28)
            size, count, ssize, scount = struct.unpack_from("<HHHH", self.d, 42)
            heads = [struct.unpack_from("<IIIII", self.d, ph + i * size) for i in range(count)]
            self.load = [(v, o, n) for t, o, v, _, n in heads if t == 1]
        self.rela = {}
        if self.wide:  # pointers live in the relocations, not in the file image
            for i in range(scount):
                h = struct.unpack_from("<IIQQQQIIQQ", self.d, sh + i * ssize)
                if h[1] == 4:
                    for off, info, add in struct.iter_unpack("<QQq", self.d[h[4]:h[4] + h[5]]):
                        if info & 0xffffffff == 1027:  # R_AARCH64_RELATIVE
                            self.rela[off] = add

    def off(self, v):
        return next(o + v - a for a, o, n in self.load if a <= v < a + n)

    def bytes_at(self, at, count, op):
        """[(offset, register that holds the address)] of the first LDRB / STRB with an offset in the next `count` instructions."""
        out = []
        for i in range(count):
            w = struct.unpack_from("<I", self.d, self.off(at + i * 4))[0]
            if self.wide and w >> 22 == (0xe5 if op == "ldrb" else 0xe4):
                out.append(w >> 10 & 0xfff)
            elif not self.wide and w >> 20 & 0xff == (0x5d if op == "ldrb" else 0x5c):
                out.append(w & 0xfff)
        return out

    def doubles_at(self, at, count, op):
        """[(register that holds the address, offset)] of the doubles loaded or stored in the next `count` instructions."""
        out = []
        for i in range(count):
            w = struct.unpack_from("<I", self.d, self.off(at + i * 4))[0]
            if self.wide and w >> 22 == (0x3f5 if op == "load" else 0x3f4):
                out.append((w >> 5 & 31, (w >> 10 & 0xfff) * 8))
            elif self.wide and op == "load" and w >> 22 == 0x1b5:  # two at once
                out += [(w >> 5 & 31, (w >> 15 & 0x3f) * 8), (w >> 5 & 31, (w >> 15 & 0x3f) * 8 + 8)]
            elif not self.wide and w & 0x0fb00f00 == (0x0d900b00 if op == "load" else 0x0d800b00):
                out.append((w >> 16 & 15, (w & 0xff) * 4))
        return out

    def call(self, at, count, nth):
        """Where the nth BL of the next `count` instructions goes."""
        to = []
        for v in range(at, at + count * 4, 4):
            w = struct.unpack_from("<I", self.d, self.off(v))[0]
            if self.wide and w >> 26 == 0x25:
                to.append(v + (((w & 0x3ffffff) ^ 0x2000000) - 0x2000000) * 4)
            elif not self.wide and w >> 24 == 0xeb:
                to.append(v + 8 + (((w & 0xffffff) ^ 0x800000) - 0x800000) * 4)
        return to[nth - 1]

    def pointers_at(self, at, count):
        """[(register that holds the address, offset, register it goes to)] of the pointers loaded in the next `count` instructions."""
        out = []
        for i in range(count):
            w = struct.unpack_from("<I", self.d, self.off(at + i * 4))[0]
            if self.wide and w >> 22 == 0x3e5:
                out.append((w >> 5 & 31, (w >> 10 & 0xfff) * 8, w & 31))
            elif not self.wide and w >> 20 == 0xe59:
                out.append((w >> 16 & 15, w & 0xfff, w >> 12 & 15))
        return out

    def pointer(self, v):
        return self.rela.get(v, 0) if self.wide else struct.unpack_from("<I", self.d, self.off(v))[0]


class DvsScratchSiteTest(unittest.TestCase):
    def test_every_engine_has_its_row(self):
        self.assertEqual(set(rows()), set(ENGINES))
        self.assertEqual(set(readers()), set(ENGINES))

    def test_slot_is_the_scratch_controls(self):
        base = os.environ.get("ENGINEX_ENGINES", "")
        found = {n: Path(base, f) for n, f in ENGINES.items() if base and Path(base, f).exists()}
        if not found:
            self.skipTest("no stock Engine files (ENGINEX_ENGINES)")
        for name, path in found.items():
            with self.subTest(engine=name):
                e, (vtable, slot, fn, start, stop, nudge, slip) = Engine(path), rows()[name]
                word = 8 if e.wide else 4
                typeinfo = e.pointer(vtable - word)
                label = e.off(e.pointer(typeinfo + word))
                self.assertEqual(e.d[label:label + len(CLASS)], CLASS)
                self.assertEqual(slot, 25 * word)
                self.assertEqual(e.pointer(vtable + slot), fn)
                tempo, trim, lock, held, plays, ratio = words(e.wide)
                self.assertEqual(e.bytes_at(start, 9, "strb")[:1], [held], "a scratch has started: held")
                self.assertEqual(e.bytes_at(stop, 12, "strb")[:1], [held], "a scratch is over: not held")
                self.assertEqual(e.bytes_at(stop, 26, "ldrb").count(plays), 2, "and it asks whether the deck plays")
                self.assertIn(lock, e.bytes_at(stop, 26, "ldrb"), "and for Key Lock")
                self.assertIn((1, ratio * 8), e.doubles_at(nudge, 12, "load"), "nudged: the event's number")
                self.assertTrue({(0, tempo), (0, trim)} <= set(e.doubles_at(nudge, 12, "load")), "times tempo and trim")
                label = e.off(e.pointer(e.pointer(slip - word) + word))
                self.assertEqual(e.d[label:label + 19], b"16SlipModeModifier\0")
                fn = lambda k: e.pointer(slip + k * word)  # the numbers are SLIP_* in the hook
                in_slip, s_bpm, s_nudge, s_plays, s_scratch, s_on, flag = slip_words(e.wide)
                self.assertIn((1, ratio * 8), e.doubles_at(fn(10), 5, "load"), "its speed: the event's number")
                self.assertTrue({s_bpm, s_nudge} <= {o for _, o in e.doubles_at(fn(13), 34, "load")}, "times the BPM and its nudge")
                self.assertIn(s_plays, e.bytes_at(fn(11), 14, "ldrb"), "it plays")
                self.assertEqual(e.bytes_at(fn(12), 12, "strb")[:1], [s_scratch], "a scratch goes on")
                self.assertEqual((e.bytes_at(fn(16), 16, "ldrb")[:1], e.bytes_at(fn(16), 16, "strb")[:1]), ([flag], [s_on]), "SLIP on or off")
                # Where the player keeps the pointer to it: at the end of an action this part calls the player's jump, which first of all tells the part of it, by its slot 15.
                jump = e.pointers_at(e.call(fn(17), 56, 2), 32)
                found = [a[1] for a, b, c in zip(jump, jump[1:], jump[2:]) if a[2] == b[0] and b[1] == 0 and b[2] == c[0] and c[1] == 15 * word]
                self.assertEqual(found, [in_slip], "the player's pointer to it (DVS_IN_SLIP)")
                vtable, speed, sample = readers()[name]
                label = e.off(e.pointer(e.pointer(vtable - word) + word))
                self.assertEqual(e.d[label:label + 18], b"15ElastiqueReader\0")
                self.assertEqual((e.pointer(vtable + 3 * word), e.pointer(vtable + 5 * word)), (speed, sample), "the reader's own functions")


if __name__ == "__main__":
    unittest.main()
