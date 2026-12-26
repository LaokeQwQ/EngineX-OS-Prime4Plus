#!/usr/bin/env python3
"""The scratch buffer slot the DVS hook replaces (#333, #506) is the right one in every supported Engine.

    ENGINEX_ENGINES=<dir with engine-5.4.0-gen1, engine-5.4.0-sclive4, engine-5.4.0-az04> python3 test_dvs_scratch_site.py

Reads dvs_scratch_slot / dvs_scratch_fn from engine_ui_hook.c and checks, in the stock Engine file itself, that the slot
belongs to the vtable of JogWheelScratchControl (by its typeinfo name) and holds that function. Engines that are not in
the directory are skipped; without any the test is skipped.

Key Lock on a deck that a record drives (#333) calls three handlers of the player's TimeStretchingModifier itself: "a scratch has started" sets its byte "held",
"a scratch is over" clears it and asks for "plays", and "nudged" multiplies the event's number by the tempo and the trim. That is read here from their first
instructions, with the offsets the hook uses. And the sound of that deck is read by a function in the vtable of ElastiqueReader (dvs_read.h).
A deck that a held record gave back is taken again by JogWheelScratchControl's own "a hand is on the platter, or not" (dvs_held_look, #506): the fill function has to call it, for its
events of kind 5, and it has to ask for the word and the state the hook goes by, and to call the object's own slot 23, "touched". What puts a platter and its deck together before
that (dvs_held_turn) is called by the object's slot 21 for a touch that waits. And it is done where Engine looks for a deck's platter, once per deck and block (hook_deck_block).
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
    for m in re.finditer(r"\.dvs_scratch_slot = (0x[0-9a-f]+) \+ (0x[0-9a-f]+), \.dvs_scratch_fn = (0x[0-9a-f]+), \.dvs_ts_start_fn = (0x[0-9a-f]+), \.dvs_ts_stop_fn = (0x[0-9a-f]+), \.dvs_ts_nudge_fn = (0x[0-9a-f]+), \.dvs_slip_vtable = (0x[0-9a-f]+), \.dvs_touch_fn = (0x[0-9a-f]+), \.dvs_join_fn = (0x[0-9a-f]+), \.dvs_deck_slot = (0x[0-9a-f]+), \.dvs_deck_fn = (0x[0-9a-f]+),", text):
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
    found = re.findall(r"DVS_IN_SLIP = (\w+), DVS_SL_BPM = (\w+), DVS_SL_NUDGE = (\w+), DVS_SL_PLAYS = (\w+), DVS_SL_SCRATCH = (\w+), DVS_SL_ON = (\w+), DVS_SL_ACTION = (\w+), DVS_EV_FLAG = (\w+)", HOOK.read_text(encoding="utf-8"))
    return [int(x, 0) for x in found[0 if wide else 1]]


def control_words(wide):
    """JogWheelScratchControl's state, and whether a hand is on the platter."""
    found = re.findall(r"DVS_SC_MODE = (\w+), DVS_SC_TOUCHED = (\w+)", HOOK.read_text(encoding="utf-8"))
    return [int(x, 0) for x in found[0 if wide else 1]]


def owner_word(wide):
    return int(re.findall(r"DVS_SC_OWNER = (\w+)", HOOK.read_text(encoding="utf-8"))[0 if wide else 1], 0)


def platter_word(wide):
    """Where a deck has its platter, and how far in the part of it is by which Engine asks for a block."""
    return [int(x, 0) for x in re.findall(r"DVS_OW_PLATTER = (\w+), DVS_OW_BLOCK = (\w+)", HOOK.read_text(encoding="utf-8"))[0 if wide else 1]]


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
        self.library = self.names(*next((h[2], h[5]) if self.wide else (h[1], h[4]) for h in heads if h[0] == 2))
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

    def calls(self, at, count):
        """Where the BLs of the next `count` instructions go."""
        to = []
        for v in range(at, at + count * 4, 4):
            w = struct.unpack_from("<I", self.d, self.off(v))[0]
            if self.wide and w >> 26 == 0x25:
                to.append(v + (((w & 0x3ffffff) ^ 0x2000000) - 0x2000000) * 4)
            elif not self.wide and w >> 24 == 0xeb:
                to.append(v + 8 + (((w & 0xffffff) ^ 0x800000) - 0x800000) * 4)
        return to

    def addresses_at(self, at, count):
        """The addresses that the next `count` instructions put together out of the program's own place and numbers."""
        r, out = {}, set()
        for v in range(at, at + count * 4, 4):
            w = struct.unpack_from("<I", self.d, self.off(v))[0]
            d, n, value = w >> 12 & 15, w >> 16 & 15, None
            if self.wide:
                d, n = w & 31, w >> 5 & 31
                if w >> 24 & 0x9f == 0x90:                  # adrp
                    far = (w >> 5 & 0x7ffff) << 2 | w >> 29 & 3
                    value = (v & ~0xfff) + ((far ^ 0x100000) - 0x100000 << 12)
                elif w >> 22 == 0x244 and n in r:           # add d, n, #number
                    value = r[n] + (w >> 10 & 0xfff)
                else:
                    continue
            elif w >> 16 == 0xe59f:                         # ldr d, [pc, #number]
                value = struct.unpack_from("<I", self.d, self.off(v + 8 + (w & 0xfff)))[0]
            elif w >> 16 == 0xe08f and w & 0xff0 == 0 and w & 15 in r:      # add d, pc, m
                value = v + 8 + r[w & 15] & 0xffffffff
            elif w >> 20 == 0xe28 and n in r:               # add d, n, #number
                turn = (w >> 8 & 15) * 2; k = w & 0xff
                value = r[n] + (k >> turn | k << 32 - turn & 0xffffffff) & 0xffffffff
            else:
                continue
            r[d] = value
            out.add(value)
        return out

    def goes_to(self, at, count):
        """Where the BLs of the next `count` instructions go, and a branch that ends the function: an address in the program, or the name of what it takes from a library."""
        out = []
        for v in range(at, at + count * 4, 4):
            w = struct.unpack_from("<I", self.d, self.off(v))[0]
            if self.wide and w >> 26 in (0x25, 0x05):
                to = v + (((w & 0x3ffffff) ^ 0x2000000) - 0x2000000) * 4
            elif not self.wide and w >> 24 in (0xeb, 0xea):
                to = v + 8 + (((w & 0xffffff) ^ 0x800000) - 0x800000) * 4
            else:
                continue
            out.append(self.library.get(self.taken_from(to), to))
            if w >> 26 == 0x05 if self.wide else w >> 24 == 0xea:
                break
        return out

    def taken_from(self, stub):
        """The word that a stub of the program's table of library functions jumps by."""
        a, b, c = struct.unpack_from("<III", self.d, self.off(stub))
        if self.wide:
            if a >> 24 & 0x9f != 0x90 or b >> 22 != 0x3e5:
                return None
            return self.addresses_at(stub, 1).pop() + (b >> 10 & 0xfff) * 8
        if a >> 16 != 0xe28f or b >> 20 != 0xe28 or c >> 20 != 0xe5b:
            return None
        number = lambda w: (w & 0xff) >> (w >> 8 & 15) * 2 | (w & 0xff) << 32 - (w >> 8 & 15) * 2 & 0xffffffff
        return stub + 8 + number(a) + number(b) + (c & 0xfff)

    def names(self, at, size):
        """{the word that is filled in at the start: the name of the library's function}"""
        tag, word = {}, "Q" if self.wide else "I"
        for k, v in struct.iter_unpack("<2" + word, self.d[at:at + size]):
            tag.setdefault(k, v)
        out, one = {}, "<QQq" if self.wide else "<II"
        for r in struct.iter_unpack(one, self.d[self.off(tag[23]):self.off(tag[23]) + tag[2]]):
            symbol = self.off(tag[6]) + (r[1] >> 32) * 24 if self.wide else self.off(tag[6]) + (r[1] >> 8) * 16
            name = self.off(tag[5]) + struct.unpack_from("<I", self.d, symbol)[0]
            out[r[0]] = self.d[name:self.d.index(b"\0", name)].decode()
        return out

    def words_at(self, at, count):
        """Offsets beyond 4096 of the 32-bit words loaded in the next `count` instructions: an address register is first moved up by 0x4000."""
        out = []
        for i in range(count):
            w = struct.unpack_from("<I", self.d, self.off(at + i * 4))[0]
            if self.wide and w >> 22 == 0x2e5:
                out.append(0x4000 + (w >> 10 & 0xfff) * 4)
            elif not self.wide and w >> 20 == 0xe59:
                out.append(0x4000 + (w & 0xfff))
        return out

    def word_at(self, at, count, op):
        """The first byte beyond 0x4000 that is loaded or stored."""
        found = self.bytes_at(at, count, op)
        return 0x4000 + found[0] if found else None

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
                e, (vtable, slot, fn, start, stop, nudge, slip, touch, join, deck_slot, deck_fn) = Engine(path), rows()[name]
                word = 8 if e.wide else 4
                typeinfo = e.pointer(vtable - word)
                label = e.off(e.pointer(typeinfo + word))
                self.assertEqual(e.d[label:label + len(CLASS)], CLASS)
                self.assertEqual(slot, 25 * word)
                self.assertEqual(e.pointer(vtable + slot), fn)
                ends = [e.pointer(vtable), e.pointer(vtable + word)]    # hook_platter_end, hook_platter_free: the first two of the table are the platter's two ends
                self.assertIn(vtable, e.addresses_at(ends[0], 24), "the first makes the object one of this class once more: that is how the end of a class begins")
                self.assertEqual(e.goes_to(ends[1], 12)[:2], [ends[0], "_ZdlPv"], "the second calls the first, and then the program's free")
                self.assertNotIn("_ZdlPv", e.goes_to(ends[0], 12), "the first leaves the memory alone")
                tempo, trim, lock, held, plays, ratio = words(e.wide)
                self.assertEqual(e.bytes_at(start, 9, "strb")[:1], [held], "a scratch has started: held")
                self.assertEqual(e.bytes_at(stop, 12, "strb")[:1], [held], "a scratch is over: not held")
                self.assertEqual(e.bytes_at(stop, 26, "ldrb").count(plays), 2, "and it asks whether the deck plays")
                self.assertIn(lock, e.bytes_at(stop, 26, "ldrb"), "and for Key Lock")
                self.assertIn((1, ratio * 8), e.doubles_at(nudge, 12, "load"), "nudged: the event's number")
                self.assertTrue({(0, tempo), (0, trim)} <= set(e.doubles_at(nudge, 12, "load")), "times tempo and trim")
                mode, touched = control_words(e.wide)
                self.assertIn(touch, e.calls(fn, 160), "the fill function hears of touches by this one")
                self.assertEqual((e.word_at(touch, 48, "ldrb"), e.word_at(touch, 48, "strb")), (touched, touched), "it knows by this word whether a hand is there")
                self.assertIn(mode, e.words_at(touch, 48), "and looks at the state first")
                self.assertIn(23 * word, [o for _, o, _ in e.pointers_at(touch, 64)], "a hand comes: the platter's own answer")
                self.assertIn(join, e.calls(e.call(e.pointer(vtable + 21 * word), 16, 1), 140), "its slot 21 makes it ready for the next touch, and one that waits puts it and its deck together")
                self.assertIn(owner_word(e.wide), [o for _, o, _ in e.pointers_at(join, 24)], "by the owner the hook goes by as well")
                self.assertEqual(e.pointer(deck_slot), deck_fn)
                label = e.off(e.pointer(e.pointer(deck_slot - 8 * word) + word))     # slot 7 of a table of its own: what stands before the table's first slot are its type and how far in
                self.assertEqual(e.d[label:label + 17], b"14ScratchControl\0")
                self.assertEqual(struct.unpack_from("<q" if e.wide else "<i", e.d, e.off(deck_slot - 9 * word))[0], -platter_word(e.wide)[1])
                looks = e.pointers_at(deck_fn, 48)      # one block of a deck: it reads the platter that the deck has, and calls that one's slot 18
                platter, part = platter_word(e.wide)
                has = [(a, to) for a, off, to in looks if off == platter - part]
                self.assertEqual(len(has), 1, "it looks for its platter once: %s" % looks)
                self.assertIn(18 * word, [off for _, off, _ in looks], "and lets that one work")
                self.assertIn(platter, [o for _, o, _ in e.pointers_at(join, 32)], "the same word that a platter is joined by")
                work = e.pointer(vtable + 18 * word)
                asks = [c for c in dict.fromkeys(e.calls(work, 160)) if 25 * word in [off for _, off, _ in e.pointers_at(c, 60)]]
                self.assertEqual(len(asks), 1, "which asks for its speeds (the slot the hook has) and parts an idle platter")
                label = e.off(e.pointer(e.pointer(slip - word) + word))
                self.assertEqual(e.d[label:label + 19], b"16SlipModeModifier\0")
                fn = lambda k: e.pointer(slip + k * word)  # the numbers are SLIP_* in the hook
                in_slip, s_bpm, s_nudge, s_plays, s_scratch, s_on, s_action, flag = slip_words(e.wide)
                self.assertIn((1, ratio * 8), e.doubles_at(fn(10), 5, "load"), "its speed: the event's number")
                self.assertTrue({s_bpm, s_nudge} <= {o for _, o in e.doubles_at(fn(13), 34, "load")}, "times the BPM and its nudge")
                self.assertIn(s_plays, e.bytes_at(fn(11), 14, "ldrb"), "it plays")
                self.assertEqual(e.bytes_at(fn(12), 12, "strb")[:1], [s_scratch], "a scratch goes on")
                self.assertEqual((e.bytes_at(fn(16), 16, "ldrb")[:1], e.bytes_at(fn(16), 16, "strb")[:1]), ([flag], [s_on]), "SLIP on or off")
                looks = e.bytes_at(fn(17), 80, "ldrb")
                self.assertTrue({s_plays, s_on, s_action} <= set(looks), "does anything go on underneath: %s" % looks)
                self.assertIn(s_action, e.bytes_at(fn(17), 80, "strb"), "and it notes down that it does")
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
