#!/usr/bin/env python3
"""Sandbox only (soak-evening.sh): what one evening's sandbox holds from outside Engine, every few seconds until <pid> ends.

    soak_sample.py <pid> <out.tsv> [seconds between samples]

P  t  name  VmRSS  VmSize  VmLck  threads  open files  user CPU ms   each process of the product under <pid> (kB; Engine and
                                                                  the services)
F  t  file  bytes                                         each database of the deck and of its drives, and their journals
D  t  folder  bytes  files                                what stands in the RAM disks and on the internal storage (music left out)
"""
import os
import sys
import time

PRODUCT = ("Engine", "enginex-suite", "rb-bridge")


def below(root):
    """The pids under root, root included."""
    children = {}
    for name in os.listdir("/proc"):
        if not name.isdigit():
            continue
        try:
            with open("/proc/%s/stat" % name) as f:
                parent = int(f.read().rsplit(")", 1)[1].split()[1])
        except (OSError, ValueError, IndexError):
            continue
        children.setdefault(parent, []).append(int(name))
    out, todo = [], [root]
    while todo:
        pid = todo.pop()
        out.append(pid)
        todo += children.get(pid, [])
    return out


def process(pid):
    """(name, rss, size, locked, threads, open files, user CPU ms) of a product process, else None."""
    try:
        with open("/proc/%d/cmdline" % pid, "rb") as f:
            argv = f.read().split(b"\0")
        # A 32-bit program under an emulator would name the emulator first; on the ARM host the program is argv[0].
        name = os.path.basename(argv[0]).decode(errors="replace")
        if name not in PRODUCT:
            return None
        if name == "enginex-suite" and len(argv) > 1 and argv[1]:
            name = argv[1].decode(errors="replace")
        status = {}
        with open("/proc/%d/status" % pid) as f:
            for line in f:
                key, _, value = line.partition(":")
                status[key] = value.split()
        kb = lambda key: int(status.get(key, ["0"])[0])
        with open("/proc/%d/stat" % pid) as f:
            user = int(f.read().rsplit(")", 1)[1].split()[11]) * 1000 // os.sysconf("SC_CLK_TCK")
        return name, kb("VmRSS"), kb("VmSize"), kb("VmLck"), kb("Threads"), len(os.listdir("/proc/%d/fd" % pid)), user
    except (OSError, ValueError, IndexError):
        return None


def database(name):
    return any(name.endswith(s) for s in (".db", ".db-journal", ".db-wal", ".sqlite", ".pdb"))


def sizes(root, folder, skip=(), depth=8):
    """(bytes, files, [(database, bytes)]) of one folder inside the sandbox, without following links."""
    total, count, dbs, todo = 0, 0, [], [(folder, 0)]
    while todo and count < 20000:
        here, level = todo.pop()
        try:
            entries = list(os.scandir(root + here))
        except OSError:
            continue
        for e in entries:
            path = here + "/" + e.name
            try:
                if e.is_dir(follow_symlinks=False):
                    if path not in skip and level < depth:
                        todo.append((path, level + 1))
                elif e.is_file(follow_symlinks=False):
                    size = e.stat(follow_symlinks=False).st_size
                    total, count = total + size, count + 1
                    if database(e.name):
                        dbs.append((path, size))
            except OSError:
                continue
    return total, count, dbs


def main(pid, out, every=20.0):
    start = time.monotonic()
    with open(out, "w", buffering=1) as f:
        while os.path.exists("/proc/%d" % pid):
            t = int(time.monotonic() - start)
            engine = None
            for p in below(pid):
                row = process(p)
                if row:
                    f.write("P\t%d\t%s\n" % (t, "\t".join(map(str, row))))
                    if row[0] == "Engine":
                        engine = p
            if engine:
                root = "/proc/%d/root" % engine
                for folder, skip in (("/data", ("/data/music",)), ("/tmp", ("/tmp/storm", "/tmp/lib", "/tmp/uimk-shots")), ("/run", ()), ("/dev/shm", ())):
                    total, count, dbs = sizes(root, folder, skip)
                    f.write("D\t%d\t%s\t%d\t%d\n" % (t, folder, total, count))
                    for path, size in dbs:
                        f.write("F\t%d\t%s\t%d\n" % (t, path, size))
                try:
                    drives = os.listdir(root + "/media")
                except OSError:
                    drives = []
                for drive in drives:
                    for library in ("/Engine Library/Database2", "/PIONEER/rekordbox"):
                        for path, size in sizes(root, "/media/" + drive + library, depth=0)[2]:
                            f.write("F\t%d\t%s\t%d\n" % (t, path, size))
            time.sleep(every)


if __name__ == "__main__":
    if len(sys.argv) < 3:
        raise SystemExit(__doc__)
    main(int(sys.argv[1]), sys.argv[2], *map(float, sys.argv[3:4]))
