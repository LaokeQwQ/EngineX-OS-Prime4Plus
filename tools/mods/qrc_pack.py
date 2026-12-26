"""Build a Qt binary resource (rcc format 1) in memory from a directory, for
QResource.registerResourceData: files then load at qrc:/<path> as if compiled into the app.
The panel check serves its stand-ins for Engine's Settings parts at Engine's own qrc paths.
"""
import struct
from pathlib import Path

DIRECTORY = 2


def qt_hash(name):
    h = 0
    for ch in name:
        h = ((h << 4) + ord(ch)) & 0xFFFFFFFF
        h ^= (h & 0xF0000000) >> 23
        h &= 0x0FFFFFFF
    return h


def build(files):
    """files: {"Skins/Embedded/x.qml": bytes} -> rcc bytes ("qres" header, version 1)."""
    tree = {}
    for path, data in files.items():
        node = tree
        parts = Path(path).parts
        for part in parts[:-1]:
            node = node.setdefault(part, {})
            if not isinstance(node, dict):
                raise ValueError(f"{path}: a file and a directory share a name")
        node[parts[-1]] = data

    names, name_offsets = bytearray(), {}

    def name_offset(name):
        if name not in name_offsets:
            name_offsets[name] = len(names)
            encoded = name.encode("utf-16-be")
            names.extend(struct.pack(">HI", len(name), qt_hash(name)) + encoded)
        return name_offsets[name]

    # Breadth first: a directory's children are consecutive, sorted by name hash (Qt bisects them).
    nodes = [("", tree)]
    entries = {}
    data_blob = bytearray()
    index = 0
    while index < len(nodes):
        name, node = nodes[index]
        if isinstance(node, dict):
            children = sorted(node.items(), key=lambda kv: qt_hash(kv[0]))
            entries[index] = ("dir", name, len(children), len(nodes))
            nodes.extend(children)
        else:
            entries[index] = ("file", name, len(data_blob))
            data_blob.extend(struct.pack(">I", len(node)) + node)
        index += 1

    tree_blob = bytearray()
    for i in range(len(nodes)):
        entry = entries[i]
        offset = 0 if i == 0 else name_offset(entry[1])
        if entry[0] == "dir":
            tree_blob.extend(struct.pack(">IHII", offset, DIRECTORY, entry[2], entry[3]))
        else:
            tree_blob.extend(struct.pack(">IHHHI", offset, 0, 0, 1, entry[2]))

    header = 20
    tree_at = header
    data_at = tree_at + len(tree_blob)
    names_at = data_at + len(data_blob)
    return (b"qres" + struct.pack(">IIII", 1, tree_at, data_at, names_at)
            + bytes(tree_blob) + bytes(data_blob) + bytes(names))


def from_directory(root):
    root = Path(root)
    return build({p.relative_to(root).as_posix(): p.read_bytes() for p in sorted(root.rglob("*")) if p.is_file()})


def read(blob):
    """The files in an rcc blob built here, for tests: {path: bytes}."""
    if blob[:4] != b"qres":
        raise ValueError("not an rcc blob")
    _, tree_at, data_at, names_at = struct.unpack_from(">IIII", blob, 4)
    files = {}

    def name(offset):
        size = struct.unpack_from(">H", blob, names_at + offset)[0]
        return blob[names_at + offset + 6:names_at + offset + 6 + 2 * size].decode("utf-16-be")

    def walk(i, prefix):
        at = tree_at + 14 * i
        offset, flags = struct.unpack_from(">IH", blob, at)
        path = prefix if i == 0 else f"{prefix}/{name(offset)}"
        if flags & DIRECTORY:
            count, first = struct.unpack_from(">II", blob, at + 6)
            children = [first + k for k in range(count)]
            hashes = [struct.unpack_from(">I", blob, names_at + struct.unpack_from(">I", blob, tree_at + 14 * c)[0] + 2)[0] for c in children]
            if hashes != sorted(hashes):
                raise ValueError(f"{path}: children not sorted by hash")
            for c in children:
                walk(c, path)
        else:
            data = struct.unpack_from(">I", blob, at + 10)[0]
            size = struct.unpack_from(">I", blob, data_at + data)[0]
            files[path.lstrip("/")] = bytes(blob[data_at + data + 4:data_at + data + 4 + size])

    walk(0, "")
    return files
