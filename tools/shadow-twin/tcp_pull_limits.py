#!/usr/bin/env python3
"""tcp_pull_limits.py: what time limits on a TCP connection do when the network has a hiccup now and then. No Engine, no EngineX: only this machine's Linux.

Two private network namespaces with a cable between them, some hundred connections with a rhythm of their own in both directions, and the cable out for a few seconds again and
again. For each set of limits: how many connections ended, with which error, how long after the cable went.

  none      Linux as it is, as the official software has it
  keep      SO_KEEPALIVE, 15 s, then 4 tries 5 s apart (what the hook sets, link-tcp)
  user      TCP_USER_TIMEOUT 30 s (the hook had it from 5.4.0.3 to 5.4.0.5, together with keepalive)
  long      TCP_USER_TIMEOUT 20 days

Why it matters (#606): Linux compares TCP_USER_TIMEOUT with retrans_stamp, the mark of the first lost packet, and a connection can keep that mark from an older hiccup. From the
second hiccup on, 30 s are over at once. With `user` all of 100 connections ended within eleven breaks of 3 to 10 s, with `none` and `keep` not one.

As root on a build host:  python3 tools/shadow-twin/tcp_pull_limits.py [--limits none,keep,user] [--pulls both:3,down:3,both:10,down:3] [--gap 42] [--connections 200]
"both" loses every packet in both directions (a switch without power), "down" takes the network interface away (a cable that is out)."""
import argparse
import collections
import errno
import os
import random
import select
import socket
import subprocess
import sys
import time

TCP_KEEPIDLE, TCP_KEEPINTVL, TCP_KEEPCNT, TCP_USER_TIMEOUT = 4, 5, 6, 18  # linux/tcp.h: Python on macOS has not all of them
IP = {"a": "10.9.9.1", "b": "10.9.9.2"}
PORT = 7000


def limit(s, kind):
    s.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
    if kind == "keep":
        s.setsockopt(socket.SOL_SOCKET, socket.SO_KEEPALIVE, 1)
        for name, value in ((TCP_KEEPIDLE, 15), (TCP_KEEPINTVL, 5), (TCP_KEEPCNT, 4)):
            s.setsockopt(socket.IPPROTO_TCP, name, value)
    if kind in ("user", "long"):
        s.setsockopt(socket.IPPROTO_TCP, TCP_USER_TIMEOUT, 30_000 if kind == "user" else 20 * 86_400 * 1000)


def end_of(role, kinds, count, t0, until):
    """One end of all connections: sends in its own rhythm, reads what comes, and says when a connection ends."""
    r, conns = random.Random(role), {}

    def take(s, i):
        limit(s, kinds[i % len(kinds)])
        s.setblocking(False)
        conns[s.fileno()] = [s, kinds[i % len(kinds)], r.choice((0.02, 0.1, 0.5, 2.0)), r.choice((40, 200, 3000)), 0.0]
        poll.register(s.fileno(), select.POLLIN)

    def ended(fd, why):
        print("END %s %.2f %s" % (conns[fd][1], time.time() - t0, why), flush=True)
        poll.unregister(fd)
        conns.pop(fd)[0].close()

    poll = select.poll()
    if role == "b":
        listener = socket.socket()
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        listener.bind((IP["b"], PORT))
        listener.listen(512)
        print("READY", flush=True)
        for i in range(count):
            take(listener.accept()[0], i)
    else:
        for i in range(count):
            take(socket.create_connection((IP["b"], PORT)), i)
            time.sleep(0.002)
    while time.time() < until and conns:
        now = time.time()
        for fd in list(conns):
            s, _, gap, size, due = conns[fd]
            if now < due:
                continue
            conns[fd][4] = now + gap * r.uniform(0.5, 1.5)
            try:
                s.send(b"x" * size)
            except BlockingIOError:
                pass
            except OSError as e:
                ended(fd, errno.errorcode.get(e.errno, "?"))
        for fd, _ in poll.poll(5):
            if fd not in conns:
                continue
            try:
                if not conns[fd][0].recv(65536):
                    ended(fd, "closed by the other end")
            except BlockingIOError:
                pass
            except OSError as e:
                ended(fd, errno.errorcode.get(e.errno, "?"))
    for kind, n in sorted(collections.Counter(c[1] for c in conns.values()).items()):
        print("ALIVE %s %d" % (kind, n), flush=True)


def run(*words):
    subprocess.run([str(w) for w in words], check=True, capture_output=True)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--limits", default="none,keep,user")
    ap.add_argument("--pulls", default="both:3,down:3,both:10,down:3,both:3,down:10,both:10,down:3")
    ap.add_argument("--gap", type=float, default=42.0, help="seconds between the end of one break and the next (more than the limit in question)")
    ap.add_argument("--connections", type=int, default=200)
    ap.add_argument("--end", nargs=3, help=argparse.SUPPRESS)  # the two ends call this file again inside their namespaces
    a = ap.parse_args()
    kinds = a.limits.split(",")
    if a.end:
        return end_of(a.end[0], kinds, a.connections, float(a.end[1]), float(a.end[2]))
    ns = {side: "pull%d%s" % (os.getpid(), side) for side in "ab"}
    pulls, at = [(p.split(":")[0], float(p.split(":")[1])) for p in a.pulls.split(",")], 0.0
    plan = []
    for mode, seconds in pulls:
        plan.append((at, mode, seconds))
        at += seconds + a.gap
    ends = {}
    try:
        for side in "ab":
            run("ip", "netns", "add", ns[side])
        run("ip", "link", "add", "eth0", "netns", ns["a"], "type", "veth", "peer", "name", "eth0", "netns", ns["b"])
        for side in "ab":
            run("ip", "-n", ns[side], "addr", "add", IP[side] + "/24", "dev", "eth0")
            run("ip", "-n", ns[side], "link", "set", "eth0", "up")
            run("tc", "-n", ns[side], "qdisc", "add", "dev", "eth0", "root", "netem", "delay", "1ms")
        t0 = time.time() + 3
        for side in "ba":
            ends[side] = subprocess.Popen(["ip", "netns", "exec", ns[side], sys.executable, os.path.abspath(__file__), "--limits", a.limits, "--connections", str(a.connections),
                                           "--end", side, str(t0), str(t0 + at)], stdout=subprocess.PIPE, text=True)
            if side == "b":
                ends[side].stdout.readline()
        for when, mode, seconds in plan:
            time.sleep(max(0.0, t0 + when - time.time()))
            for out in (True, False):
                for side in "ab":
                    if mode == "down":
                        run("ip", "-n", ns[side], "link", "set", "eth0", "down" if out else "up")
                    else:
                        run("tc", "-n", ns[side], "qdisc", "change", "dev", "eth0", "root", "netem", "delay", "1ms", "loss", "100%" if out else "0%")
                if out:
                    time.sleep(seconds)
        said = [l.split(maxsplit=3) for side in "ab" for l in ends[side].communicate(timeout=120)[0].splitlines()]
    finally:
        for p in ends.values():
            if p.poll() is None:
                p.kill()
        for side in "ab":
            subprocess.run(["ip", "netns", "del", ns[side]], capture_output=True)
    print("Linux %s, %d connections" % (os.uname().release, a.connections))
    for i, (when, mode, seconds) in enumerate(plan):
        until = plan[i + 1][0] if i + 1 < len(plan) else at - 1  # what ends with the run itself is no loss
        found = collections.defaultdict(list)
        for w in said:
            if w[0] == "END" and when <= float(w[2]) < until:
                found[(w[1], w[3])].append(float(w[2]) - when)
        print("break %2d, %4.1f s (%s): %s" % (i + 1, seconds, mode, "; ".join("%s %s %d, %.1f to %.1f s after it began" % (*k, len(v), min(v), max(v)) for k, v in sorted(found.items())) or "no connection ended"))
    lost = collections.Counter(w[1] for w in said if w[0] == "END" and float(w[2]) < at - 1)
    for k, kind in enumerate(kinds):
        both_ends = 2 * len(range(k, a.connections, len(kinds)))
        print("limits %-5s %d of %d ends of connections lived through it" % (kind, both_ends - lost[kind], both_ends))


if __name__ == "__main__":
    main()
