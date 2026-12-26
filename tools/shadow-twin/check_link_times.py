#!/usr/bin/env python3
"""How long two linked SC5000 need to find each other over Engine Link: both power-on orders, and after one Engine restarts.

Times run from the start of the Engine that comes last to the first TCP connection between the two Engines (their gRPC
listener, port 50010) and to both screens listing the other unit. stream-sync is not asked for anything before Engine is
up, as on a deck. Who holds Engine's discovery port (UDP 51337) is noted on both units: an EngineX that kept it for its
own mixer listener (5.4.0.3-r5 to 5.4.0.4, #199, #360) left Engine without discovery. Engine usually came first and nothing was
wrong; with a phone asking for the settings before Engine's first start (boot-console) the screens never listed each other.

  SHADOW_TWIN_WORK=/var/tmp/<fresh> python3 tools/shadow-twin/check_link_times.py [--suite <other enginex-suite>] [--cases a-first,b-first,restart]
Run it under the host's sandbox lock (enginex-run sandbox -- ...).
"""
import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import threading
import time
from pathlib import Path

os.environ.setdefault("SHADOW_TWIN_NO_DRAW", "1")
sys.path.insert(0, str(Path(__file__).resolve().parent))
import twin  # noqa: E402
import check_link_drop as cld  # noqa: E402


def ns(side, *cmd):
    return subprocess.run(["ip", "netns", "exec", twin.SIDE_CFG[side]["netns"], *cmd], capture_output=True, text=True).stdout


def linked():
    """The Engines hold a TCP connection to each other (stream-sync's own, port 8080, does not count)."""
    a, b = twin.SIDE_CFG["A"]["ip"], twin.SIDE_CFG["B"]["ip"]
    for ln in ns("A", "ss", "-tnH", "state", "established").splitlines():
        f = ln.split()
        if len(f) >= 4 and a in f[2] and b in f[3] and not f[2].endswith(":8080") and not f[3].endswith(":8080"):
            return True
    return False


def holders(side):
    out = ns(side, "ss", "-ulnpH", "sport", "=", ":51337")
    return sorted(set(re.findall(r'"([^"]+)"', out)))


def hosts(side):
    try:
        return int(twin.ev(side, "String(PlanckGUI.getHostModel().rowCount())", name="hosts", timeout=3.0))
    except Exception:
        return -1


class Ports(threading.Thread):
    """Who took the discovery port first on each unit, and when (s after t0)."""
    def __init__(self, t0):
        super().__init__(daemon=True)
        self.t0, self.seen, self.stop = t0, {s: [] for s in twin.SIDES}, False

    def run(self):
        while not self.stop:
            for s in twin.SIDES:
                for h in holders(s):
                    if h not in [x[0] for x in self.seen[s]]:
                        self.seen[s].append((h, round(time.time() - self.t0, 1)))
            time.sleep(0.4)


def until(fn, timeout, t0):
    while time.time() - t0 < timeout:
        if fn():
            return round(time.time() - t0, 1)
        time.sleep(0.25)
    return None


def fresh():
    twin.cmd_down(argparse.Namespace(clean=False), quiet=True)
    src, ver = twin.prepare_build_source(local=True)
    twin.setup_network()
    for s in twin.SIDES:
        twin.write_instance_configs(s, "engine", src, ver)
        twin.start_namespace_holder(s, src)
    return src


def stop_engine(side):
    pid = int((twin.WORK / side / "engine.pid").read_text())
    pids = cld.tree(pid)
    for sig in ("-TERM", "-KILL"):
        for p in reversed(pids):
            subprocess.run(["kill", sig, str(p)], check=False, stderr=subprocess.DEVNULL)
        time.sleep(1.0)


def measure(name, t0, ports, timeout):
    conn = until(linked, timeout, t0)
    lists = until(lambda: all(hosts(s) >= 1 for s in twin.SIDES), timeout, t0)
    ports.stop = True
    res = {"case": name, "connected_s": conn, "both_list_it_s": lists, "port_51337": ports.seen,
           "bind_errors": {s: (twin.WORK / s / "logs/engine.log").read_text(errors="replace").count("failed to bind port: 51337") for s in twin.SIDES}}
    print("LINK", json.dumps(res), flush=True)
    return res


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--suite", type=Path, help="an armhf enginex-suite to run instead of this tree's")
    ap.add_argument("--cases", default="a-first,b-first,restart,boot-console")
    ap.add_argument("--apart", type=float, default=15.0, help="seconds between the two power-ons")
    ap.add_argument("--timeout", type=float, default=90.0)
    a = ap.parse_args()
    if not os.environ.get("SHADOW_TWIN_WORK"):
        raise SystemExit("set SHADOW_TWIN_WORK")
    src, ver = twin.prepare_build_source(local=True)
    twin.ensure_base_artifacts(src, ver)
    if a.suite:
        shutil.copy2(a.suite, twin.WORK / "bin/enginex-suite")
    bad = 0
    for case in a.cases.split(","):
        if case in ("a-first", "b-first", "boot-console"):  # boot-console: a phone with the web console open asks the
            src = fresh()                                    # second unit for its settings before its Engine is up
            one, two = ("B", "A") if case == "b-first" else ("A", "B")
            ports = Ports(time.time())
            ports.start()
            twin.start_services(one, src, ask_ui=False)
            time.sleep(a.apart)
            twin.start_services(two, src, ask_ui=case == "boot-console")
            bad += measure(case, time.time(), ports, a.timeout)["both_list_it_s"] is None
        else:  # B's Engine alone starts again; its stream-sync runs on
            stop_engine("B")
            until(lambda: not linked(), 20, time.time())
            t0 = time.time()
            ports = Ports(t0)
            ports.start()
            twin.start_engine("B")
            bad += measure(case, t0, ports, a.timeout)["both_list_it_s"] is None
    twin.cmd_down(argparse.Namespace(clean=False), quiet=True)
    print("RESULT", "FAIL: a unit does not list the other" if bad else "PASS", flush=True)
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
