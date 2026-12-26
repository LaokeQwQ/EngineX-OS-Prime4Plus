#!/usr/bin/env python3
"""check_static_memory.py LIBRARY LIMIT_BYTES: fail when the writable static memory of a built, unstripped library is over the limit.

Engine locks every mapping of its process (mlockall), so a static table of the hook costs its whole size on every deck, from the
start, whether the feature is used or not. It crept from 41 MB (5.4.0.1) to 62 MB (5.4.0.4 r3) unseen. A table that only a feature
needs is a pointer filled by sc_mem_take() (hook_mem.h) when the feature is first used.
"""
import struct
import sys

SHF_WRITE, SHF_ALLOC, SHF_TLS, SHT_SYMTAB = 1, 2, 0x400, 2


def read(path):
    """(bytes of writable static memory, [(size, symbol)] of its symbols, largest first)"""
    data = open(path, "rb").read()
    if data[:4] != b"\x7fELF" or data[5] != 1:
        sys.exit(f"{path}: not a little-endian ELF file")
    wide = data[4] == 2
    offset, = struct.unpack_from("<Q", data, 40) if wide else struct.unpack_from("<I", data, 32)
    entry, count = struct.unpack_from("<HH", data, 58 if wide else 46)
    sections = []
    for i in range(count):
        at = offset + i * entry
        if wide:
            _, kind, flags, _, start, size, link, _, _, each = struct.unpack_from("<IIQQQQIIQQ", data, at)
        else:
            _, kind, flags, _, start, size, link, _, _, each = struct.unpack_from("<10I", data, at)
        sections.append((kind, flags, start, size, link, each))
    static = {i for i, s in enumerate(sections) if s[1] & SHF_WRITE and s[1] & SHF_ALLOC and not s[1] & SHF_TLS}
    symbols = []
    for kind, _, start, size, link, each in sections:
        if kind != SHT_SYMTAB:
            continue
        names = sections[link][2]
        for at in range(start, start + size, each):
            if wide:
                name, _, _, section, _, length = struct.unpack_from("<IBBHQQ", data, at)
            else:
                name, _, length, _, _, section = struct.unpack_from("<IIIBBH", data, at)
            if section in static and length:
                symbols.append((length, data[names + name:data.index(b"\0", names + name)].decode()))
    return sum(sections[i][3] for i in static), sorted(set(symbols), reverse=True)


def main(path, limit):
    total, symbols = read(path)
    if total <= limit:
        return 0
    print(f"{path}: {total} bytes of static memory, the limit is {limit}. Engine locks all of it on every deck; take a table that "
          "only a feature needs when it is first used (hook_mem.h). The largest:", file=sys.stderr)
    for size, name in symbols[:12]:
        print(f"  {size:10d}  {name}", file=sys.stderr)
    if not symbols:
        print("  (no symbols: check it before strip)", file=sys.stderr)
    return 1


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    sys.exit(main(sys.argv[1], int(sys.argv[2])))
