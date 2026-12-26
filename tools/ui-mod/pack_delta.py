#!/usr/bin/env python3
"""The screen files stand in the archive once: packs/en whole, and for every other language one file that says how its files
differ from the English ones (packs/<lang>/from-en.delta). engine_ui_hook.c (pack_load) puts a file together when Engine
registers its resources, so Engine sees byte for byte what a whole pack of the language would give it.

    pack_delta.py expand <ui-packs.tar[.gz|.xz]> <new directory>   whole packs again, as build_packs.py --out makes them
    pack_delta.py count <packs directory> <language>               how many files the hook has for that language

The file, all numbers little endian:

    "EXPDLT1\\0", u32 number of files, u32 bytes after this header
    per file, in the order of the path's bytes:
        u32 length of this record, u32 length of the path, u32 size of the file, u32 number of edits, u64 content stamp
        the path ("/Skins/...") and a NUL
        per edit: u32 bytes to take from the English file, u32 bytes to leave out of it, u32 bytes to put in
        the bytes to put in, of all edits one after the other
    What is left of the English file after the last edit is taken as it is. A file that is the same in both has no record.
"""
import struct
import sys
import tarfile
from pathlib import Path

NAME = "from-en.delta"
BASE = "en"
MAGIC = b"EXPDLT1\0"
RECORD = struct.Struct("<IIIIQ")
EDIT = struct.Struct("<III")


def content_stamp(data):
    """content_stamp() of engine_ui_hook.c: the time stamp Engine sees for a file of this content."""
    h = 0xcbf29ce484222325
    for b in data:
        h = ((h ^ b) * 0x100000001b3) & 0xffffffffffffffff
    return 1577836800000 + h % 2524608000000


def edits(old, new):
    """[(take, leave out, put in)] from old to new. Both come from one template, so a line stands against the same line."""
    a, b = old.splitlines(True), new.splitlines(True)
    if len(a) != len(b):
        a, b = [old], [new]
    out, take = [], 0
    for x, y in zip(a, b):
        if x == y:
            take += len(x)
            continue
        most = min(len(x), len(y))
        head = next((i for i in range(most) if x[i] != y[i]), most)
        tail = next((i for i in range(most - head) if x[-1 - i] != y[-1 - i]), most - head)
        out.append((take + head, len(x) - head - tail, y[head:len(y) - tail]))
        take = tail
    return out


def make(base, files):
    """{path: bytes} of what packs/<lang> holds: from-en.delta, and the files the English pack does not have (a page with
    nothing but constant texts is Engine's own in English). files: {path without the leading slash: bytes}."""
    if set(base) - set(files):
        raise SystemExit(f"files of the English pack this language does not have: {sorted(set(base) - set(files))[:5]}")
    records = []
    for rel in sorted(base, key=lambda r: r.encode()):
        old, new = base[rel], files[rel]
        if old == new:
            continue
        path, steps = b"/" + rel.encode() + b"\0", edits(old, new)
        body = path + b"".join(EDIT.pack(take, skip, len(put)) for take, skip, put in steps) + b"".join(put for _, _, put in steps)
        records.append(RECORD.pack(RECORD.size + len(body), len(path) - 1, len(new), len(steps), content_stamp(new)) + body)
    body = b"".join(records)
    data = MAGIC + struct.pack("<II", len(records), len(body)) + body
    own = {rel: files[rel] for rel in sorted(set(files) - set(base))}
    if {**expand(base, data, stamps=False), **own} != files:
        raise SystemExit("from-en.delta does not give the language's files back")
    return {NAME: data, **own}


def expand(base, data, stamps=True):
    """What the hook makes of the English files and from-en.delta."""
    count, length = struct.unpack_from("<II", data, 8)
    if data[:8] != MAGIC or length != len(data) - 16:
        raise ValueError("not a from-en.delta")
    out, at = dict(base), 16
    for _ in range(count):
        size, path_len, new_len, steps, stamp = RECORD.unpack_from(data, at)
        end, at = at + size, at + RECORD.size
        rel, at = data[at + 1:at + path_len].decode(), at + path_len + 1
        put, old, pos, new = at + steps * EDIT.size, base[rel], 0, []
        for i in range(steps):
            take, skip, length = EDIT.unpack_from(data, at + i * EDIT.size)
            new += [old[pos:pos + take], data[put:put + length]]
            pos, put = pos + take + skip, put + length
        new = b"".join(new + [old[pos:]])
        if put != end or len(new) != new_len or stamps and content_stamp(new) != stamp:
            raise ValueError(f"{rel}: the difference does not fit the English file")
        out[rel], at = new, end
    return out


def tree(folder):
    return {p.relative_to(folder).as_posix(): p.read_bytes() for p in sorted(folder.rglob("*"))
            if p.is_file() and p.name != NAME and not p.name.startswith(".pack.bin")}


def count(packs, lang):
    """How many files the hook has for a language. The gates' probe, put there by them, is not one of them."""
    names = set(tree(packs / lang))
    if (packs / lang / NAME).is_file():
        names |= set(tree(packs / BASE))
    return len(names - {"Skins/Common/Items/QmlWarnings.qml"})


def read_archive(path):
    """{"packs/es/Skins/...": bytes} of a packs archive, every language whole, icons and all."""
    files = {}
    with tarfile.open(path) as t:
        for m in t.getmembers():
            parts = [p for p in m.name.split("/") if p not in ("", ".")]
            if m.isfile() and ".." not in parts:
                files["/".join(parts)] = t.extractfile(m).read()
    english = {n.split("/", 2)[2]: d for n, d in files.items() if n.startswith(f"packs/{BASE}/")}
    for name in [n for n in files if n.startswith("packs/") and n.endswith("/" + NAME)]:
        folder = name[:-len(NAME)]
        for rel, data in expand(english, files.pop(name)).items():
            files[folder + rel] = data   # before a file of that name in the language's own folder, as in the hook
    return files


def main():
    if len(sys.argv) != 4 or sys.argv[1] not in ("expand", "count"):
        raise SystemExit(__doc__)
    source, last = Path(sys.argv[2]), sys.argv[3]
    if sys.argv[1] == "count":
        print(count(source, last))
        return
    out = Path(last)
    if out.exists():
        raise SystemExit(f"{out} exists")
    for name, data in read_archive(source).items():
        target = out / name.removeprefix("packs/")
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)


if __name__ == "__main__":
    main()
