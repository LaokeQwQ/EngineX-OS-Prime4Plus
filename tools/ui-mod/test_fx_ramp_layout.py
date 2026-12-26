#!/usr/bin/env python3
"""BH-O55-6: the offsets the hook maps an FX event to its chains with, read out of stock Engine.

  test_fx_ramp_layout.py <Engine> [<Engine> ...]   (the 5.4.0 gen1, SC LIVE 4 and AZ04 binaries)

Every call to the common FX tail passes effect + FX_COMMON, and ChannelDJFx's own parameter and
switch handlers use the lane, collection and name offsets the hook uses."""
import re
import struct
import sys
from pathlib import Path

HOOK = Path(__file__).with_name("engine_ui_hook.c").read_text()

# GNU BuildID -> (common tail, onParameter, onSwitch, effect lookup); the tail is the hook's DSP_COMMON site.
ENGINES = {
    "cc223c8741b465a49a983619bae9fab0bc132958": (0x17d5240, 0xf4dc28, 0xf497d0, 0xe51d44),
    "1e672e735deaef5f96f66a89bd0c22fc7942f47a": (0x1809d04, 0xf62a68, 0xf5e3c0, 0xe60c48),
    "aa7f6cc4b06396d69a498e5e0228649ad58f9729": (0x1861ce0, 0xff8190, 0xff4268, 0xf0b544),
}


def hook_layout(wide):
    blocks = re.findall(r"enum \{ (FX_CUR_NAME = [^}]*)\};", HOOK)
    assert len(blocks) == 2, "the hook's FX layout tables"
    return {k: int(v, 16) for k, v in re.findall(r"(FX_\w+) = (0x[0-9a-f]+)", blocks[0 if wide else 1])}


def segments(data):
    wide = data[4] == 2
    if wide:
        phoff, = struct.unpack_from("<Q", data, 0x20)
        size, count = struct.unpack_from("<HH", data, 0x36)
    else:
        phoff, = struct.unpack_from("<I", data, 0x1c)
        size, count = struct.unpack_from("<HH", data, 0x2a)
    out = []
    for i in range(count):
        at = phoff + i * size
        if wide:
            kind, flags, off, va, _, filesz = struct.unpack_from("<IIQQQQ", data, at)
        else:
            kind, off, va, _, filesz, _, flags = struct.unpack_from("<IIIIIII", data, at)
        if kind == 1:
            out.append((va, off, filesz, flags))
    return wide, out


def check(path):
    data = Path(path).read_bytes()
    note = data.find(b"\x04\x00\x00\x00\x14\x00\x00\x00\x03\x00\x00\x00GNU\x00")
    build = data[note + 16:note + 36].hex()
    tail, on_parameter, on_switch, lookup = ENGINES[build]
    wide, segs = segments(data)
    at = hook_layout(wide)

    def words(va, n):
        for start, off, size, _ in segs:
            if start <= va < start + size:
                return struct.unpack_from("<%dI" % n, data, off + va - start)
        raise AssertionError("%x is not in the file" % va)

    # Every branch to the common tail, and the instruction that made its first argument.
    calls = []
    for start, off, size, flags in segs:
        if not flags & 1:
            continue
        code = struct.unpack_from("<%dI" % (size // 4), data, off)
        for i, w in enumerate(code):
            va = start + 4 * i
            if wide:
                if w & 0x7c000000 != 0x14000000:
                    continue
                target = va + 4 * (((w & 0x03ffffff) ^ 0x02000000) - 0x02000000)
            else:
                if w & 0x0e000000 != 0x0a000000 or w >> 28 != 0xe:
                    continue
                target = va + 8 + 4 * (((w & 0x00ffffff) ^ 0x00800000) - 0x00800000)
            if target != tail:
                continue
            for back in code[i - 1:i - 24:-1]:
                if wide and back & 0xffc0001f == 0x91000000:  # add x0, xN, #imm
                    calls.append(back >> 10 & 0xfff)
                    break
                if not wide and back & 0xfff0ff00 == 0xe2800000:  # add r0, rN, #imm
                    calls.append(back & 0xff)
                    break
            else:
                raise AssertionError("no effect + offset before the call at %x" % va)
    assert len(calls) >= 14 and set(calls) == {at["FX_COMMON"]}, (len(calls), sorted(set(calls)))

    parameter = words(on_parameter, 20)
    switch = words(on_switch, 24)
    find = words(lookup, 80)
    if wide:
        def ldr64(rt, rn, imm):
            return 0xf9400000 | imm // 8 << 10 | rn << 5 | rt

        def add64(rd, rn, imm):
            return 0x91000000 | imm << 10 | rn << 5 | rd

        assert ldr64(0, 0, at["FX_LANE"]) in parameter, "onParameter: the lane in use"
        assert ldr64(0, 0, at["FX_LANE_EFFECTS"]) in parameter, "onParameter: its effect collection"
        assert 0xa9400000 | at["FX_EVENT_NAME"] // 8 << 15 | 1 << 10 | 1 << 5 | 2 in parameter, "event name"
        assert add64(22, 0, at["FX_CUR_NAME"]) in switch, "onSwitch: the current name"
        assert add64(1, 1, at["FX_EVENT_NAME"]) in switch, "onSwitch: the event's name"
        assert 0xa9400000 | 1 << 15 | 22 << 10 | 0 << 5 | 19 in find, "lookup: {begin,end} at +8"
        assert add64(0, 1, at["FX_EFFECT_NAME"]) in find, "lookup: the effect's name"
    else:
        assert 0xe5900000 | at["FX_LANE"] in parameter, "onParameter: the lane in use"
        assert 0xe5900000 | at["FX_LANE_EFFECTS"] in parameter, "onParameter: its effect collection"
        assert 0xe5913000 | at["FX_EVENT_NAME"] in parameter, "event name"
        assert at["FX_CUR_NAME"] % 4 == 0 and 0xe2809f00 | at["FX_CUR_NAME"] // 4 in switch, "the current name"
        assert 0xe2813000 | at["FX_EVENT_NAME"] in switch, "onSwitch: the event's name"
        assert 0xe1c040d4 in find, "lookup: {begin,end} at +4"  # ldrd r4, r5, [r0, #4]
        assert 0x028c0000 | at["FX_EFFECT_NAME"] in find, "lookup: the effect's name"  # addeq r0, ip, #40
    print("%s %s: %d common-tail calls pass effect + %#x, lane/collection/name offsets match: PASS"
          % (Path(path).name, build[:12], len(calls), at["FX_COMMON"]))


if __name__ == "__main__":
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    for engine in sys.argv[1:]:
        check(engine)
