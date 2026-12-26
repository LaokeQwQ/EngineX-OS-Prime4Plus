"""Timeline of stream-sync's log copies in a sandbox boot (#451 log-copy timing). Sandbox use only.

Usage: python3 -I log-copy-monitor.py <chroot root> <state dir> <timeline file>

Every 20 ms it notes each journalctl that stream-sync starts (with its --lines, so a copy's reads can be
told from a crash read or a download) and when it ends, each new version of the copies in the state
directory, and stream-sync's CPU so far (its own and its reaped children's, in 10 ms ticks). Runs until
killed. The sandbox script appends its own events (the stops) to the same file.
"""
import os
import sys
import time

root, state, out = sys.argv[1:4]
proc = os.path.join(root, "proc")


def exe_of(pid):
    try:
        return os.path.basename(os.readlink(os.path.join(proc, pid, "exe")))
    except OSError:
        return ""


def stat_of(pid):
    try:
        with open(os.path.join(proc, pid, "stat")) as f:
            s = f.read()
    except OSError:
        return None
    return s[s.rfind(")") + 2:].split()


def cmdline(pid):
    try:
        with open(os.path.join(proc, pid, "cmdline"), "rb") as f:
            return f.read().replace(b"\0", b" ").decode(errors="replace").strip()
    except OSError:
        return ""


def main():
    seen = {}
    files = {}
    with open(out, "a", buffering=1) as f:
        while True:
            now = time.time()
            pids = [p for p in os.listdir(proc) if p.isdigit()]
            ss = next((p for p in pids if exe_of(p) == "enginex-suite"), None)
            ticks = -1
            if ss:
                st = stat_of(ss)
                if st and len(st) > 14:
                    ticks = sum(int(x) for x in st[11:15])
                for p in pids:
                    if p in seen:
                        continue
                    st = stat_of(p)
                    if st and st[1] == ss and exe_of(p) == "journalctl":
                        seen[p] = cmdline(p)
                        f.write("%.3f start %s ticks=%d %s\n" % (now, p, ticks, seen[p]))
            for p in list(seen):
                st = stat_of(p)
                if st is None or st[0] == "Z" or (ss and st[1] != ss):
                    f.write("%.3f end %s ticks=%d\n" % (now, p, ticks))
                    del seen[p]
            for name in ("log-snapshot.txt.gz", "log-crash.txt.gz", "log-snapshot-previous.txt.gz"):
                try:
                    st = os.stat(os.path.join(state, name))
                except OSError:
                    continue
                if files.get(name) != st.st_mtime_ns:
                    files[name] = st.st_mtime_ns
                    f.write("%.3f file %s mtime=%.3f size=%d ticks=%d\n" % (now, name, st.st_mtime_ns / 1e9, st.st_size, ticks))
            time.sleep(0.02)


if __name__ == "__main__":
    main()
