#!/usr/bin/env python3
"""Engine Link's clock stream to a unit whose network is gone (#360), on two real 5.4.0 Engines.

One of two linked units opens the clock stream (enginesync ExchangeTimestamps), and again every second while the other
does not answer. Stock starts the stream's first read after StartCall(): a call that fails at once has ended by then,
and the read runs on freed memory. The check cuts the other unit's Link port, keeps both units in each other's host
list, counts the starts and watches both Engines.

  export SHADOW_TWIN_FW=<lab>/fw-5.4.0/SC5000-5.4.0-Update.img SHADOW_TWIN_QRC=<lab>/5.4.0/qrc SHADOW_TWIN_WORK=/var/tmp/<fresh>
  python3 tools/shadow-twin/check_link_clock_start.py --before <hook without the fix> --after <hook with it>

late_start_fixture.c keeps the sync thread in that gap for --late-ms, the schedule a busy deck gets from its audio
threads (0: only what the host does by itself), and logs the stream's state there. glibc fills freed memory, so a use of
it shows at once: "--before" must crash (as the deck did, on gRPC's nexting_thread in CallbackWithSuccessTag::Run) and
"--after" must not. With --plain-heap freed memory often still holds the old stream and stock can get away with it.
Run it under the host's sandbox lock (enginex-run sandbox -- ...).
"""

import argparse
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import twin  # noqa: E402
import check_link_drop as cld  # noqa: E402
import check_link_ondemand as clo  # noqa: E402
import check_instant_double_sticks as ids  # noqa: E402

PORT = 50010  # Engine's Link server
OTHER = {"A": "B", "B": "A"}


def starts(s):
    return cld.log_text(s).count("late-start: clock stream start")


def established(s):
    out = subprocess.run(["ip", "netns", "exec", twin.SIDE_CFG[s]["netns"], "ss", "-tnH", "state", "established", f"( dport = :{PORT} )"],
                         capture_output=True, text=True).stdout
    return len(out.splitlines())


def cut(s, how, on):
    """refuse: unit s answers its Link port with a reset. silent: nothing to or from it arrives, and nobody is told.
    stopped: its Engine is frozen, so its listener still accepts and never answers (TCP does, so no call fails)."""
    if how == "stopped":
        pid = cld.engine_pid(s)
        if pid:
            os.kill(pid, signal.SIGSTOP if on else signal.SIGCONT)
        return
    ns = twin.SIDE_CFG[s]["netns"]
    twin.sh(f"ip netns exec {ns} iptables -F", check=False)
    if on and how == "refuse":
        twin.sh(f"ip netns exec {ns} iptables -I INPUT -p tcp --dport {PORT} -j REJECT --reject-with tcp-reset")
    elif on:
        twin.sh(f"ip netns exec {ns} iptables -I INPUT -p tcp --dport {PORT} -j DROP")
        twin.sh(f"ip netns exec {ns} iptables -I OUTPUT -p tcp --sport {PORT} -j DROP")


def variant_tree(src, name, hook):
    """The overlay's /etc/enginex with another hook in it: what start_side_custom copies into the unit."""
    etc = twin.WORK / "variants" / name / "rootfs-overlay/etc/enginex"
    if not etc.is_dir():
        shutil.copytree(src / "rootfs-overlay/etc/enginex", etc)
        shutil.copy2(hook, etc / "libengine-ui-hook.so")
    return twin.WORK / "variants" / name


def start(s, tree, late_ms, perturb):
    shutil.copy2(twin.WORK / "bin/late-start-fixture.so", twin.WORK / s / "tmp/late-start-fixture.so")
    env = ("LD_PRELOAD=/tmp/late-start-fixture.so:/tmp/alsa-null-fixture.so:/etc/enginex/libengine-ui-hook.so "
           f"LATE_START_MS={late_ms}" + (" MALLOC_PERTURB_=90" if perturb else ""))
    clo.start_side_custom(s, tree, extra_args=cld.side_args(s), extra_env=env)


def wait(cond, timeout, what):
    t0 = time.time()
    while time.time() - t0 < timeout:
        if cond():
            return round(time.time() - t0, 1)
        time.sleep(0.2)
    raise AssertionError(f"timed out after {timeout} s: {what}")


def linked(timeout=150):
    """The unit that opens the clock stream, once its stream stands."""
    def opener():
        return next((s for s in twin.SIDES if starts(s)), None)
    for s in twin.SIDES:
        assert cld.alive(s), f"{s}: Engine did not start"
    try:
        wait(opener, timeout, "no unit opened a clock stream")
    except AssertionError:
        for s in twin.SIDES:
            print("NOT LINKED", s, json.dumps(cld.sample(s)), subprocess.run(
                ["ip", "netns", "exec", twin.SIDE_CFG[s]["netns"], "ss", "-tunaH"], capture_output=True, text=True).stdout, flush=True)
        raise
    s = opener()
    settled(s)
    return s


def settled(s, quiet=3.5, timeout=90):
    """The stream stands: connected, and no new start for a few seconds."""
    t0, n, since = time.time(), starts(s), time.time()
    while time.time() - t0 < timeout:
        assert cld.alive(s), f"{s}: Engine exited"
        if starts(s) != n or not established(s):
            n, since = starts(s), time.time()
        elif time.time() - since >= quiet:
            return round(time.time() - t0, 1)
        time.sleep(0.2)
    raise AssertionError(f"{s}: the clock stream did not come back in {timeout} s")


def run(src, name, hook, how, late_ms, seconds, perturb):
    label = f"{name} {how} late={late_ms}ms"
    for s in twin.SIDES:
        cld.stop(s)
        cld.keep_log(s, "clock")
        shutil.rmtree(twin.WORK / s / "data/AppDataUser/AIR Music Technology/Engine/.cache", ignore_errors=True)
        cut(s, how, False)
    tree = variant_tree(src, name, hook)
    for s in twin.SIDES:
        start(s, tree, late_ms, perturb)
    twin.both(clo.wait_ui_pack_ready)
    for s in twin.SIDES:  # a unit announces itself once a stick with an Engine library is in it
        n = ids.OWN[s][0]
        for track in ids.TRACKS[s]:
            twin.ev(s, f"root.rtTr('/Client/Librarian/AddToDatabaseAndLoadToDeck{n}').url = {json.dumps('file:///media/' + ids.VOLS[s] + '/' + track)}; 'add'")
    opener = linked()
    far, n0 = OTHER[opener], starts(opener)
    cut(far, how, True)
    t0, died = time.time(), {}
    while time.time() - t0 < seconds and not died:
        died = {s: round(time.time() - t0, 1) for s in twin.SIDES if not cld.alive(s)}
        time.sleep(0.1)
    log = cld.log_text(opener)
    res = {"variant": label, "opener": opener, "seconds": round(time.time() - t0, 1), "starts": starts(opener) - n0,
           "order": sorted(set(re.findall(r"clock stream start \d+ \((\w+) order\)", log))), "died": died}
    res["ended before its read"] = len(re.findall(r"let go 1, outstanding 0", log))
    cut(far, how, False)
    if died:
        res["crash"] = [ln.strip()[:200] for s in died for ln in cld.log_text(s).splitlines() if "late-start: signal" in ln or "late-start:   stack" in ln]
    else:
        res["back after"] = settled(opener)
    print("RESULT", json.dumps(res), flush=True)
    return res


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--before", type=Path, help="libengine-ui-hook.so without the fix")
    ap.add_argument("--after", type=Path, help="libengine-ui-hook.so with it")
    ap.add_argument("--late-ms", type=int, default=100)
    ap.add_argument("--how", default="refuse", help="comma list of refuse, silent, stopped")
    ap.add_argument("--seconds", type=float, default=20.0, help="how long the port stays cut")
    ap.add_argument("--plain-heap", action="store_true", help="freed memory keeps its content, as on a deck")
    ap.add_argument("--keep", action="store_true", help="leave the twin up")
    args = ap.parse_args()
    src = twin.REPO
    if not (twin.WORK / "A/init.pid").is_file():
        _, ver = twin.prepare_build_source(local=True)
        (twin.WORK / "bin").mkdir(parents=True, exist_ok=True)
        (twin.WORK / "bin/built-commit.txt").write_text(f"{ver['full_commit']}:{src}")
        twin.ensure_base_artifacts(src, ver, build_suite=True, build_packs=True, build_hook=False)
        twin.setup_network(delay_ms=2.0, jitter_ms=1.1)
        for s in twin.SIDES:
            twin.write_instance_configs(s, "auto", src, ver)
            twin.start_namespace_holder(s, src)
        for s in twin.SIDES:
            ids.make_stick(s)
    twin.sh(f'arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra "{twin.HERE}/late_start_fixture.c" -o "{twin.WORK}/bin/late-start-fixture.so" -ldl')
    bad = []
    try:
        for how in args.how.split(","):
            for name, hook in (("before", args.before), ("after", args.after)):
                if not hook:
                    continue
                r = run(src, name, hook, how, args.late_ms, args.seconds, not args.plain_heap)
                fails = how != "stopped"  # calls fail and the stream is opened again and again
                if name == "after" and (r["died"] or r["order"] != ["hook"] or r["ended before its read"] or (fails and not r["starts"])):
                    bad.append(r["variant"])
                if name == "before" and fails and args.late_ms and not (r["ended before its read"] if args.plain_heap else r["died"]):
                    bad.append(r["variant"])
    finally:
        if not args.keep:
            ids.down()
    print("SUMMARY", "FAIL " + json.dumps(bad) if bad else "PASS", flush=True)
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
