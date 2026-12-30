#!/usr/bin/env python3
"""longwatch.py <twin work dir> <out.tsv> <pid of the run> [seconds between looks]
What two linked players hold, from outside, for as long as the run lasts: every process of the product in each unit (memory, threads, open files, processor
time), the databases and their journals, the folders that live in memory, the logs. One line per thing and look."""
import os, sys, time
work, out, run = sys.argv[1], sys.argv[2], int(sys.argv[3])
every = float(sys.argv[4]) if len(sys.argv) > 4 else 60.0
HZ = os.sysconf("SC_CLK_TCK")
def ns(pid):
    try: return os.readlink("/proc/%s/ns/pid" % pid)
    except OSError: return ""
def holder(side):
    for name in ("holder.pid", "ns.pid", "init.pid"):
        try: return int(open(os.path.join(work, side, name)).read())
        except (OSError, ValueError): pass
    return 0
def inits():
    sys.path.insert(0, os.path.join(os.environ["TWIN_TREE"], "tools/shadow-twin"))
    import twin
    return {s: twin.init_pid_of(s) for s in ("A", "B")}
def folder(root, depth=7):
    total = count = 0; todo = [(root, 0)]; dbs = []
    while todo and count < 30000:
        here, d = todo.pop()
        try: entries = list(os.scandir(here))
        except OSError: continue
        for e in entries:
            try:
                if e.is_symlink(): continue
                if e.is_dir(follow_symlinks=False):
                    if d < depth: todo.append((e.path, d + 1))
                else:
                    n = e.stat(follow_symlinks=False).st_blocks * 512; total += n; count += 1
                    if e.name.endswith((".db", ".db-journal", ".db-wal", ".sqlite")): dbs.append((e.path[len(root):], n))
            except OSError: continue
    return total, count, dbs
t0 = time.time()
with open(out, "a") as f:
    while os.path.exists("/proc/%d" % run):
        at = round(time.time() - t0)
        try: who = inits()
        except Exception: who = {}
        spaces = {ns(p): s for s, p in who.items() if p}
        for pid in [p for p in os.listdir("/proc") if p.isdigit()]:
            side = spaces.get(ns(pid))
            if not side: continue
            try:
                argv = open("/proc/%s/cmdline" % pid, "rb").read().split(b"\0"); name = os.path.basename(argv[0]).decode(errors="replace")
                if name in ("sleep", "sh", "bash", "unshare", "chroot", "nsenter", "") : continue
                st = dict(l.split(":", 1) for l in open("/proc/%s/status" % pid) if ":" in l); kb = lambda k: st.get(k, "0").split()[0]
                cpu = open("/proc/%s/stat" % pid).read().rsplit(")", 1)[1].split(); fds = len(os.listdir("/proc/%s/fd" % pid))
                f.write("\t".join(map(str, ("P", at, side, name, pid, kb("VmRSS"), kb("RssAnon"), kb("VmSize"), kb("VmLck"), kb("Threads"), fds, round((int(cpu[11]) + int(cpu[12])) / HZ)))) + "\n")
            except (OSError, ValueError, IndexError): continue
        for side, p in who.items():
            if not p: continue
            for d in ("/tmp", "/run", "/dev/shm", "/data/enginex", "/data/AppDataUser"):
                n, c, dbs = folder("/proc/%d/root%s" % (p, d)); f.write("\t".join(map(str, ("D", at, side, d, n, c))) + "\n")
                for path, size in dbs: f.write("\t".join(map(str, ("F", at, side, d + path, size))) + "\n")
            logs = os.path.join(work, side, "logs")
            for e in os.scandir(logs) if os.path.isdir(logs) else []: f.write("\t".join(map(str, ("L", at, side, e.name, e.stat().st_size))) + "\n")
        mem = dict(l.split(":", 1) for l in open("/proc/meminfo")); f.write("\t".join(map(str, ("H", at, mem["MemAvailable"].split()[0], os.getloadavg()[0], os.statvfs(work).f_bavail * os.statvfs(work).f_frsize))) + "\n")
        f.flush(); time.sleep(every)
