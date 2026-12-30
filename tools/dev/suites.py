#!/usr/bin/env python3
"""Run every test suite of the repository, spread over several hosts, and print one table of what failed.

    ENGINEX_TEST_HOSTS="hostA hostB hostC" tools/dev/suites.py [REF] [--base REF]
    tools/dev/suites.py --local [--part 1/4] [--only go,py]      this machine, the tree as it is (the GitHub check)
    tools/dev/suites.py --list                                    what would run, with the expected seconds

What runs: gofmt, go vet, every Go package with race detection, every Python test file, tests/*.sh, the JavaScript
tests, and the C tests of tools/dev/c-tests.txt on both ABIs (the ones that need a stock Engine run where one is).
A new test file is found by itself; tools/dev/test_suites.py fails when one would be left out.

How: the work is cut into units of at most about 40 s (long Go packages by test, long Python files by class). A worker
on every host takes the next unit when a core is free, so a busy host simply does less. Every test that fails runs
again, alone, on the same host and on the base commit there, so the table tells a new failure from an old one and from
one that depends on the load. A failure is never dropped because it passed the second time.

With --local (GitHub's machines are small and shared, and hundreds of tests hold the clock against the code) what failed
runs again by itself, up to three times. A test that passes each time stays in the table and is a warning on GitHub, but
the run does not fail for it. The run on the hosts before a release does.

REF defaults to HEAD, the base to origin/main. The hosts get the commits as a git bundle on top of the public clone;
nothing is pushed. They need git, Go, gcc, node and Python 3.9 or later. SSHCTL names the remote command (sshctl),
ENGINEX_TEST_DIR the work directory on the hosts (default /root/build/enginex-suites; it keeps a clone and the Go
build cache keeps its paths, so a second run is faster). Exit status: 0 nothing new failed, 1 something did, 2 no run.
"""
import argparse
import ast
import collections
import concurrent.futures
import contextlib
import fcntl
import glob
import hashlib
import json
import os
from pathlib import Path
import platform
import random
import re
import shlex
import shutil
import signal
import string
import subprocess
import sys
import tempfile
import threading
import time

ALNUM = string.ascii_letters + string.digits
HERE = Path(__file__).resolve().parent
C_LIST = "tools/dev/c-tests.txt"
TIMES = "tools/dev/suite-times.json"
UNIT_SECONDS = 40       # the size a long suite is cut to
DEFAULT_SECONDS = 2.0   # a file or package without a recorded time
UNIT_TIMEOUT = 900
# --local only: what failed must pass this often by itself, all of them together within the time. More failures than that
# are no slips.
AGAIN, AGAIN_SECONDS, AGAIN_TESTS = 3, 300, 10
# Race detection for our code, the driver and everything else, but not inside the C-to-Go translation of SQLite: that
# one package, which touches only memory of its own allocator, takes three quarters of the time of the library tests.
RACE = ["-race", "-gcflags=modernc.org/sqlite/lib=-race=false"]
# Tests that compare numbers over minutes of generated audio. The detector finds nothing in them that other tests of the
# package do not run too, and makes each take minutes, so they run in full in a build without it.
NO_RACE = {
    "pkg/analyzer": {"TestKeyAccuracyFloor", "TestOverviewLoudnessEstimate"},
}
# The hosts are shared: units at once per host, and compilers at once in the one build a host does at a time. Three
# builds with race detection next to each other have already made a host with 4 cores stop answering.
HOST_JOBS = 3
PAUSE = float(os.environ.get("ENGINEX_TEST_PAUSE", "1"))   # scales the waits between remote calls (the tests of this file)
PART_BYTES = int(os.environ.get("ENGINEX_TEST_PART", "900000"))   # a longer upload is sent in parts: some lines drop it
# What systemd tells the programs it starts, and this runner its own worker. The tests get a plain root shell's surroundings:
# some programs behave differently as a service.
SERVICE_ENV = re.compile(r"(INVOCATION_ID|JOURNAL_STREAM|NOTIFY_SOCKET|MAINPID|MANAGERPID|MANAGERPIDFDID|SYSTEMD_.*|LISTEN_.*"
                         r"|WATCHDOG_.*|MEMORY_PRESSURE_.*|(RUNTIME|STATE|CACHE|LOGS|CONFIGURATION|CREDENTIALS)_DIRECTORY"
                         r"|ENGINEX_BUILD_LOCK)$")
MIGRATION = "rootfs-overlay/usr/libexec/enginex-migration"

# Test files that are not part of this run, each with the reason. tools/dev/test_suites.py checks that every
# test_* file of the repository is either run or named here.
NOT_RUN = {
    "tests/test_issue311_firstboot.sh": "needs the assets of an old release (ISSUE311_RELEASE_ASSETS)",
    "kernel-modules/test_hfsplusx_qemu.sh": "boots a kernel in an emulator",
    "prototypes/hfs-lkl/test_lklfuse_qemu.sh": "boots a kernel in an emulator",
    "sim/nspawn-boot/test_boot.sh": "boots a whole release image",
    "tools/apfs-shadow/test_mount.sh": "needs the disk images made on a Mac",
    "tools/mods/test_mods_chroot.sh": "needs an unpacked rootfs and the built Mod packages",
    "tools/az01-packer/test_beatjump_pads_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_console_link_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_controller_qml_compile.sh": "real-Engine sandbox",
    "tools/az01-packer/test_data_full_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_elf_loader_audit.sh": "needs the unpacked stock rootfs of all three bases",
    "tools/az01-packer/test_fx_selector_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_gen1_ssh_password.sh": "needs an unpacked release image",
    "tools/az01-packer/test_gen2_ssh_hostkey.sh": "needs an unpacked stock image",
    "tools/az01-packer/test_gen2_ssh_password.sh": "part of test_sclive4_bootstrap.sh",
    "tools/az01-packer/test_gen2_systemd_activate.sh": "boots a real systemd",
    "tools/az01-packer/test_jc11s_firstboot.sh": "part of test_sclive4_bootstrap.sh",
    "tools/az01-packer/test_led_brightness_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_mixstream_collection.sh": "real-Engine sandbox",
    "tools/az01-packer/test_prime4_views_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_reverb_beatfx_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_reverb_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_sclive4_bootstrap.sh": "release check with an unpacked stock rootfs (release-workflow.md section 2)",
    "tools/az01-packer/test_search_fields_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_settings_click_restart_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_settings_click_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_timesync_sandbox.sh": "real-Engine sandbox",
    "tools/az01-packer/test_colorfx_native.c": "driver of a real-Engine sandbox",
    "tools/az01-packer/test_colorfx_property.c": "driver of a real-Engine sandbox",
    "tools/az01-packer/test_fx_selector_native.c": "driver of a real-Engine sandbox",
    "tools/az01-packer/test_reverb_beatfx_540.c": "driver of a real-Engine sandbox",
    "tools/az01-packer/test_reverb_native.c": "driver of a real-Engine sandbox",
    "tools/ui-mod/test_analyzer_conformance.sh": "run by hand; its Go half is pkg/webui TestHookClientConformance",
    "tools/ui-mod/test_analyzer_client.c": "built by test_analyzer_conformance.sh",
    "tools/ui-mod/test_fx_selector.sh": "its programs are in c-tests.txt one by one",
}
# Test files another suite of this run builds or calls.
RUN_BY = {
    "tools/ui-mod/test_rekordbox_analysis.c": "tools/az01-packer/test_rekordbox_analysis.py",
    "tools/ui-mod/test_rekordbox_rows.c": "tools/az01-packer/test_rekordbox_rows.py",
    "tools/ui-mod/test_rekordbox_stage.c": "tools/az01-packer/test_rekordbox_stage.py",
    "tools/ui-mod/test_rekordbox_unwind.c": "tools/ui-mod/test_rekordbox_unwind.sh",
    "tools/ui-mod/test_stems_encode.c": "tools/ui-mod/test_stems_encode.sh",
    "tools/ui-mod/test_pinyin_like.c": ".github/workflows/build-prime4plus.yml",
    "tools/pre-echo-lab/test_pre_echo.c": "tools/pre-echo-lab/run-tests.sh",
    "tools/pre-echo-lab/test_rt_pre_echo.c": "tools/pre-echo-lab/run-tests.sh",
}
# Python files that are programs of their own, not unittest modules.
PY_SCRIPTS = {"tools/avdec/test_avdec_stereo.py"}


# ---------------------------------------------------------------------------------------------- what there is to run

def test_files(tree):
    out = subprocess.run(["git", "-C", str(tree), "ls-files", "-co", "--exclude-standard"], check=True, text=True,
                         stdout=subprocess.PIPE).stdout.split("\n")
    return sorted(f for f in out if f and not f.startswith("third_party/") and (Path(tree) / f).is_file())


def load_times(tree):
    for path in (Path(tree) / TIMES, HERE / "suite-times.json"):
        if path.is_file():
            return json.loads(path.read_text())
    return {}


def shards(times, names, size=UNIT_SECONDS):
    """Cut names into groups of about size seconds. Always the same cut for the same input."""
    cost = {n: times.get(n, 0.02) for n in names}
    count = max(1, min(len(names), round(sum(cost.values()) / size + 0.3)))
    parts = [[0.0, i, []] for i in range(count)]
    for name in sorted(names, key=lambda n: (-cost[n], n)):
        part = min(parts)
        part[0] += cost[name]
        part[2].append(name)
    return [(round(p[0], 1), sorted(p[2])) for p in parts]


def c_tests(tree):
    path = Path(tree) / C_LIST
    if not path.is_file():
        path = HERE / "c-tests.txt"
    tests = []
    lines = path.read_text().splitlines()
    for line in lines:
        if not line.strip() or line.startswith("#"):
            continue
        name, where, command = line.split(None, 2)
        if command.endswith("/test_*"):   # a script that takes test names: one unit for each file, so they run side by side
            script, pattern = command.rsplit(None, 1)
            for f in sorted(Path(tree).glob(pattern + ".c")):
                parts = re.search(r"run_tests parts: (\d+)", f.read_text(encoding="utf-8"))
                for part in [f":{n + 1}/{parts[1]}" for n in range(int(parts[1]))] if parts else [""]:
                    lines.append(f"{name}/{f.stem}{part} {where} {script} {f.stem}{part}")
            continue
        where = where.split(",")
        needs = {"any": [], "arm": ["arm64"], "arm32": ["arm32"]}[where[0]][:]
        for var, need in (("$ENGINE_GEN1", "engine-gen1"), ("$ENGINE_SCLIVE4", "engine-sclive4"),
                          ("$ENGINE_AZ04", "engine-az04"), ("$SQLITE32", "sqlite32")):
            if var in command:
                needs.append(need)
        if "-lsqlite3" in command:
            needs.append("libsqlite3")
        # The reference sums and warnings-as-errors of the audio code are for the compiler the release uses.
        if where[0] != "any":
            needs.append("gcc14")
        tests.append({"name": name, "needs": needs, "alone": "alone" in where, "command": command})
    return tests


GO_CMDS = ("go:vet", "mods:packages")  # commands that build Go programs: one at a time, as the rest of them


def catalog(tree):
    """Every unit of work in a tree: {id, kind, needs, est, alone, group} plus what its kind needs to run."""
    tree = Path(tree)
    times = load_times(tree)
    files = test_files(tree)
    units = []

    def add(uid, kind, est, needs=(), alone=False, group=None, **more):
        units.append(dict(id=uid, kind=kind, est=est, needs=list(needs), alone=alone, group=group, **more))

    unit_times = times.get("unit", {})
    add("go:fmt", "cmd", unit_times.get("go:fmt", 3), ["go"], command='test -z "$(gofmt -l . | tee /dev/stderr)"')
    add("go:vet", "cmd", unit_times.get("go:vet", 60), ["go"], command="go vet ./...")
    if (tree / "tools/mods/build_official_mods.py").is_file():  # a change to code that the Mods' helper programs share makes their published packages stale
        add("mods:packages", "cmd", unit_times.get("mods:packages", 60), ["go"], command="python3 tools/mods/build_official_mods.py --check")

    packages = collections.defaultdict(list)
    for f in files:
        if f.endswith("_test.go") and "/testdata/" not in f:
            packages[os.path.dirname(f) or "."].append(f)
    small = []
    for pkg, tests in sorted(packages.items()):
        known = times.get("go", {}).get(pkg, {})
        if sum(known.values()) <= UNIT_SECONDS and pkg not in NO_RACE:
            small.append((pkg, sum(known.values()) or 0.5))
            continue
        names = sorted({n for f in tests for n in re.findall(
            r"^func ((?:Test|Example|Fuzz)\w*)\(", (tree / f).read_text(encoding="utf-8"), re.M)} - {"TestMain"})
        plain = [n for n in names if n in NO_RACE.get(pkg, ())]
        if plain:
            add(f"go:{pkg}#norace", "gobin", 20, ["go"], group=pkg + " without race detection", pkg=pkg, race=False,
                select=["-test.run", "^(%s)$" % "|".join(plain)])
        cut = shards(known, [n for n in names if n not in plain])
        for i, (est, group) in enumerate(cut):
            # The last part is "everything but the other parts", so a test this file cannot see still runs.
            others = sorted(plain + [n for j, (_, g) in enumerate(cut) if j != i for n in g])
            select = ["-test.skip", "^(%s)$" % "|".join(others)] if i == len(cut) - 1 else \
                ["-test.run", "^(%s)$" % "|".join(group)]
            add(f"go:{pkg}#{i + 1}", "gobin", est, ["go"], group=pkg, pkg=pkg, race=True, select=select)
    for i, (est, group) in enumerate(shards(dict(small), [p for p, _ in small])):
        add(f"go:small#{i + 1}", "gotest", est, ["go"], pkgs=group)

    for f in files:
        name = os.path.basename(f)
        if f in NOT_RUN or f in RUN_BY:
            continue
        if re.fullmatch(r"test_\w+\.py", name):
            if f in PY_SCRIPTS:
                add(f"py:{f}", "cmd", unit_times.get(f"py:{f}", DEFAULT_SECONDS), ["arm64"], command=f"python3 {f}")
                continue
            text = (tree / f).read_text(encoding="utf-8")
            needs = ["numpy"] if re.search(r"^\s*(import|from) numpy\b", text, re.M) else []
            if name in ("test_worker.py", "test_measure.py"):
                needs = ["numpy"]
            if '"-lsqlite3"' in text:
                needs.append("libsqlite3")
            known = times.get("py", {}).get(f, {})
            if sum(known.values()) <= UNIT_SECONDS:
                add(f"py:{f}", "py", sum(known.values()) or DEFAULT_SECONDS, needs, file=f, classes=None, skip=None)
                continue
            classes = [c.name for c in ast.parse(text).body if isinstance(c, ast.ClassDef)
                       and any(isinstance(m, ast.FunctionDef) and m.name.startswith("test") for m in c.body)]
            cut = shards(known, classes)
            for i, (est, group) in enumerate(cut):
                last = i == len(cut) - 1
                others = sorted(n for j, (_, g) in enumerate(cut) if j != i for n in g)
                add(f"py:{f}#{i + 1}", "py", est, needs, file=f, classes=None if last else group,
                    skip=others if last else None)
        elif re.fullmatch(r"test_\w+\.sh", name) and "/colorfx/harness/" not in f and not f.startswith("tools/ui-mod/"):
            add(f"sh:{f}", "cmd", unit_times.get(f"sh:{f}", DEFAULT_SECONDS), command=f"bash {f}")
        elif re.fullmatch(r"test_\w+\.c?js", name):
            add(f"js:{f}", "cmd", unit_times.get(f"js:{f}", DEFAULT_SECONDS), ["node"], command=f"node {f}")
    for t in c_tests(tree):
        uid = "c:" + t["name"]
        add(uid, "c", unit_times.get(uid, DEFAULT_SECONDS), t["needs"], alone=t["alone"], command=t["command"])
    return units


# ---------------------------------------------------------------------------------------------- one machine's side

def out_of(command):
    try:
        return subprocess.run(command, shell=True, text=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL).stdout.strip()
    except OSError:
        return ""


def lab_dir(tree):
    if os.environ.get("ENGINEX_LAB"):
        return os.environ["ENGINEX_LAB"]
    path = Path(tree) / MIGRATION
    found = re.search(r"^legacy_lab='([^']+)'", path.read_text(), re.M) if path.is_file() else None
    return found.group(1) if found else ""


def fixtures(tree):
    lab = lab_dir(tree)
    places = {
        "ENGINE_GEN1": ["5.4.0/engine-5.4.0-gen1", "re-library/inputs/engine-5.4.0-gen1"],
        "ENGINE_SCLIVE4": ["5.4.0/engine-5.4.0-sclive4", "re-library/inputs/engine-5.4.0-sclive4"],
        "ENGINE_AZ04": ["re-library/inputs/engine-5.4.0-az04", "systemone-stock/rootfs/usr/Engine/Engine"],
        "SQLITE32": ["deps-sqlite/sqlite3.o"],
        "ENGINEX_QRC": ["5.4.0/qrc"],
    }
    found = {}
    for var, names in places.items():
        value = os.environ.get(var) or next((f"{lab}/{n}" for n in names if lab and os.path.exists(f"{lab}/{n}")), "")
        if value:
            found[var] = value
    return found


def capabilities(tree):
    caps = {t for t in ("go", "node") if shutil.which(t)}
    if platform.machine() == "aarch64":
        caps.add("arm64")
        if os.path.exists("/lib/ld-linux-armhf.so.3") and shutil.which("arm-linux-gnueabihf-gcc"):
            caps.add("arm32")
    if out_of("gcc -dumpversion").split(".")[0] == "14":
        caps.add("gcc14")
    if out_of("echo '#include <sqlite3.h>' | gcc -E - >/dev/null 2>&1 && echo yes"):
        caps.add("libsqlite3")
    if subprocess.run([sys.executable, "-c", "import numpy"], stderr=subprocess.DEVNULL).returncode == 0:
        caps.add("numpy")
    names = {"ENGINE_GEN1": "engine-gen1", "ENGINE_SCLIVE4": "engine-sclive4", "ENGINE_AZ04": "engine-az04",
             "SQLITE32": "sqlite32", "ENGINEX_QRC": "qrc"}
    return sorted(caps | {names[v] for v in fixtures(tree)})


WRAP = "malloc calloc realloc free pthread_mutex_lock pthread_cond_wait read write close usleep nanosleep poll fwrite " \
       "fputs puts fprintf vfprintf printf fopen readlink dlsym memset memcpy memmove sched_yield clock_nanosleep " \
       "sem_wait pthread_cond_timedwait pthread_spin_lock"


def c_environment():
    def wraps(names):
        return "-Wl," + ",".join("--wrap=" + n for n in names.split())
    xwax = "filters fmatrix lut lut_mk2 pitch_kalman ringbuffer timecoder timecoder_mk2"
    return {
        "A32": "arm-linux-gnueabihf-gcc", "NEON": "-mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard",
        "LIBS": "-ldl -lpthread -lm",
        "ASAN": "-O1 -g -fsanitize=address,undefined -fno-omit-frame-pointer", "TSAN": "-O1 -g -fsanitize=thread",
        "NOBUILTIN": "-fno-builtin-memset -fno-builtin-memcpy -fno-builtin-memmove",
        "RT_WRAPS": wraps(WRAP), "MEMWRAPS": wraps("memset memcpy memmove"),
        "ALLOCWRAPS": wraps("malloc calloc realloc free posix_memalign"),
        "DVS_INC": "-Ithird_party/xwax -Itools/dvs -Itools/ui-mod",
        "DVS_SRC": "tools/dvs/dvs_decoder.c " + " ".join(f"third_party/xwax/{n}.c" for n in xwax.split()),
    }


class Runner:
    """Runs units of one or two trees on this machine."""

    def __init__(self, trees, work):
        self.trees = {k: Path(v) for k, v in trees.items()}
        self.work = Path(work)
        self.units = {u["id"]: u for u in catalog(self.trees["head"])}
        self.building = threading.Lock()
        self.children = set()
        self.stopped = False
        self.builder = None      # key of the unit that builds Go programs now, see Pool.take
        self.serial = 0
        self.lock = threading.Lock()
        # Never /dev/shm, faster as it is on a host whose /tmp is a disk: the programs refuse or ignore files under /dev,
        # so their tests fail there, on the base as well, and a real failure would look like an old one.
        self.scratch = "/tmp"
        for d in ("logs", "bin"):
            (self.work / d).mkdir(parents=True, exist_ok=True)

    def call(self, command, cwd, env, log, timeout=UNIT_TIMEOUT):
        with open(log, "ab") as f, self.lock:   # the lock: either stop() sees the process or it is not started
            if self.stopped:
                raise RuntimeError("stopped")
            p = subprocess.Popen(command, cwd=cwd, env=env, stdin=subprocess.DEVNULL, stdout=f, stderr=f,
                                 start_new_session=True, umask=0o022)
            self.children.add(p)
        try:
            return p.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            with open(log, "a") as f:
                f.write(f"\nsuites: stopped after {timeout} s\n")
            return 124
        finally:
            # A test may leave children of its own; they must not disturb the next unit.
            try:
                os.killpg(p.pid, signal.SIGKILL)
            except (ProcessLookupError, PermissionError):
                pass
            p.wait()
            self.children.discard(p)

    def stop(self):
        with self.lock:
            self.stopped = True
            children = list(self.children)
        for p in children:
            try:
                os.killpg(p.pid, signal.SIGKILL)
            except (ProcessLookupError, PermissionError):
                pass

    def binary(self, tree, unit):
        kind = "" if unit["race"] else "-norace"
        return self.work / "bin" / f"{tree.name}-{unit['pkg'].replace('/', '_')}{kind}.test"

    def needs_build(self, item):
        """Go programs are built one unit at a time; this says whether a unit starts with a build."""
        unit = self.units[item["id"]]
        if unit["kind"] == "gobin":
            return not self.binary(self.trees[item.get("tree", "head")], unit).exists()
        return unit["kind"] == "gotest" or unit["id"] in GO_CMDS

    @contextlib.contextmanager
    def one_build(self, item):
        """Holds the host's build lock, which every run on this host shares."""
        try:
            with self.building, open(os.environ.get("ENGINEX_BUILD_LOCK") or self.work / "build.lock", "w") as lock:
                while not self.stopped:
                    try:
                        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                        break
                    except BlockingIOError:
                        time.sleep(0.5)
                yield
        finally:
            if self.builder == item.get("key"):
                self.builder = None

    def temp_dir(self):
        """Short on purpose: tests put Unix sockets deep in it, and their paths may not pass 107 bytes."""
        while True:
            path = f"{self.scratch}/x{random.choice(ALNUM)}{random.choice(ALNUM)}{random.choice(ALNUM)}"
            try:
                os.mkdir(path)
            except FileExistsError:
                continue
            os.chmod(path, 0o1777)   # as /tmp itself: some tests go on as another user
            return path

    def run(self, item):
        """item: {id, tree: head|base, only: [tests] or None}. Returns the result for the table."""
        unit, tree = self.units[item["id"]], self.trees[item.get("tree", "head")]
        only = item.get("only")
        with self.lock:
            self.serial += 1
            serial = self.serial
        log = self.work / "logs" / f"{serial:04d}.log"
        tmp = self.temp_dir()
        env = {k: v for k, v in os.environ.items() if not SERVICE_ENV.match(k)}
        env.update(TMPDIR=tmp, PYTHONDONTWRITEBYTECODE="1", **fixtures(tree))
        started = time.time()
        result = dict(id=item["id"], tree=item.get("tree", "head"), again=bool(item.get("again")), only=only,
                      log=log.name, passed=0, skipped=[], failed=[], times={}, ran=None)
        try:
            named = re.findall(r"(?:^|\s)((?:tools|tests|docs)/[\w./-]+\.(?:c|sh|js|cjs|py))\b", unit.get("command", ""))
            if tree != self.trees["head"] and not all((tree / f).is_file() for f in named):
                result["missing"] = True
            else:
                getattr(self, "run_" + unit["kind"])(unit, tree, item, env, log, Path(tmp), result)
        except Exception as e:  # a broken unit is a failure of that unit, not of the run
            result["failed"].append(["(runner)", f"{type(e).__name__}: {e}"])
        finally:
            subprocess.run(["chmod", "-R", "u+rwX", tmp], stderr=subprocess.DEVNULL)
            shutil.rmtree(tmp, ignore_errors=True)
            if self.builder == item.get("key"):
                self.builder = None
        result["secs"] = round(time.time() - started, 1)
        return result

    def tail(self, log, lines=12):
        text = log.read_text(errors="replace") if log.exists() else ""
        return "\n".join(text.strip().split("\n")[-lines:])[-2500:]

    def run_cmd(self, unit, tree, item, env, log, tmp, result):
        command = ["bash", "-c", unit["command"]]
        if unit["alone"] and os.nice(0) > 0 and os.geteuid() == 0:
            command = ["nice", "-n", str(-os.nice(0))] + command   # it measures time: not behind everybody else
        with self.one_build(item) if unit["id"] in GO_CMDS else contextlib.nullcontext():
            rc = self.call(command, tree, env, log)
        if rc:
            result["failed"].append(["(exit %d)" % rc, self.tail(log)])
        else:
            result["passed"] = 1
            skips = [line.strip() for line in log.read_text(errors="replace").split("\n")
                     if re.match(r"\s*(SKIP|WARN\b.*skip)", line)]
            result["skipped"] = [["(part)", s[:200]] for s in skips]

    def run_c(self, unit, tree, item, env, log, tmp, result):
        for d in (tmp / "work",):
            d.mkdir()
        env.update(c_environment(), O=str(tmp / "t"), W=str(tmp / "work"))
        self.run_cmd(unit, tree, item, env, log, tmp, result)

    def build(self, item, pkgs, out, tree, env, log, race=True):
        """Test programs of some packages. out is a directory (all of them) or the one program's name."""
        t, rc = time.time(), 0
        homes = {p: self.module(tree, p) for p in pkgs}
        builds = [(tree, str(out), ["./" + p for p in pkgs if homes[p] == tree])]
        for p in pkgs:   # by itself: a module's first package has the module's name, and here a program has its directory's
            if homes[p] != tree:
                name = os.path.basename((tree / p).resolve()) + ".test"
                builds.append((homes[p], f"{out}{name}" if str(out).endswith("/") else str(out), ["./" + os.path.relpath(tree / p, homes[p])]))
        with self.one_build(item):
            for home, to, names in builds:
                if names:
                    rc = self.call(["go", "test", *(RACE if race else []), "-p", str(HOST_JOBS), "-c", "-o", to] + names,
                                   home, dict(env, GOMAXPROCS=str(HOST_JOBS)), log) or rc
        return rc, round(time.time() - t, 1)

    @staticmethod
    def module(tree, pkg):
        """The directory of the module that a package belongs to: a Mod of a community author can bring a go.mod of its own, and the tree's module does not contain it."""
        here = tree / pkg
        while here != tree and not (here / "go.mod").is_file():
            here = here.parent
        return here

    def go_run(self, pkg, binary, select, tree, env, log):
        # Two threads each: races need at least two, and three units run next to each other.
        return self.call(["go", "tool", "test2json", "-t", "-p", pkg, str(binary), "-test.v=test2json", "-test.count=1",
                          f"-test.timeout={UNIT_TIMEOUT - 60}s"] + select, tree / pkg, dict(env, GOMAXPROCS="2"), log)

    def run_gotest(self, unit, tree, item, env, log, tmp, result):
        only = item.get("only")
        pkgs = sorted({t.split(" ")[0] for t in only}) if only else unit["pkgs"]
        names = sorted({t.split(" ")[1] for t in only or [] if " " in t and not t.split(" ")[1].startswith("(")})
        pkgs = [p for p in pkgs if list((tree / p).glob("*_test.go"))]
        if not pkgs:
            result["missing"] = True
            return
        select = ["-test.run", "^(%s)$" % "|".join(names)] if names else []
        out = self.work / "bin" / log.stem
        out.mkdir()
        try:
            # Two packages with the same last name would write the same program: one directory for each round.
            rounds = []
            for pkg in pkgs:
                name = os.path.basename((tree / pkg).resolve())
                taken = next((r for r in rounds if name not in r), None)
                if taken is None:
                    rounds.append({name: pkg})
                else:
                    taken[name] = pkg
            state, built = [], 0
            for n, names_of in enumerate(rounds):
                (out / str(n)).mkdir()
                rc, secs = self.build(item, list(names_of.values()), f"{out}/{n}/", tree, env, log)
                built += secs
                for name, pkg in names_of.items():
                    if (out / str(n) / (name + ".test")).exists():
                        state.append((pkg, out / str(n) / (name + ".test")))
                    else:
                        result["failed"].append([pkg + " (build)", self.tail(log, 40)])
            result["built"] = built
            result["ran"] = []
            for pkg, binary in state:
                part = log.with_name(f"{log.stem}-{pkg.replace('/', '_')}.log")
                one = dict(passed=0, skipped=[], failed=[], times={}, ran=None)
                self.go_events(part, self.go_run(pkg, binary, select, tree, env, part), one, only, pkg)
                for key in ("passed", "skipped", "failed", "ran"):
                    result[key] += one[key]
                result["times"].update(one["times"])
                binary.unlink()
        finally:
            shutil.rmtree(out, ignore_errors=True)

    def run_gobin(self, unit, tree, item, env, log, tmp, result):
        pkg, only = unit["pkg"], item.get("only")
        if not list((tree / pkg).glob("*_test.go")):
            result["missing"] = True
            return
        binary = self.binary(tree, unit)
        if not binary.exists():
            rc, result["built"] = self.build(item, [pkg], str(binary) + ".new", tree, env, log, unit["race"])
            if rc:
                result["failed"].append([pkg + " (build)", self.tail(log)])
                return
            os.rename(str(binary) + ".new", binary)
        names = [t.split(" ")[1] for t in only or [] if not t.split(" ")[1].startswith("(")]
        select = ["-test.run", "^(%s)$" % "|".join(names)] if names else unit["select"]
        self.go_events(log, self.go_run(pkg, binary, select, tree, env, log), result, only, pkg)

    def go_events(self, log, rc, result, only, package=""):
        output, state, module = collections.defaultdict(list), {}, None
        broken = []
        for line in log.read_text(errors="replace").split("\n"):
            if not line.startswith("{"):
                if line.strip():
                    broken.append(line)
                continue
            try:
                e = json.loads(line)
            except ValueError:
                broken.append(line)
                continue
            pkg = e.get("Package") or e.get("ImportPath") or ""
            if module is None and "/" in pkg and pkg.split("/")[0].count("."):
                module = "/".join(pkg.split("/")[:3])
            pkg = pkg.split(" ")[0]
            if module and pkg.startswith(module):
                pkg = pkg[len(module):].strip("/") or "."
            test = (e.get("Test") or "").split("/")[0]
            action = e["Action"]
            if action in ("output", "build-output"):
                output[pkg, test].append(e.get("Output", ""))
            elif action in ("pass", "fail", "skip", "run") and "/" not in (e.get("Test") or ""):
                state[pkg, test] = action
                if action != "run" and test:
                    result["times"][f"{pkg} {test}"] = e.get("Elapsed", 0)
        result["ran"] = [f"{pkg} {test}" for pkg, test in state if test]
        failed_pkgs = set()
        for (pkg, test), action in state.items():
            if test and action == "pass":
                result["passed"] += 1
            elif test and action == "skip":
                why = [o.strip() for o in output[pkg, test] if "_test.go:" in o]
                result["skipped"].append([f"{pkg} {test}", re.sub(r"^\S+: ", "", why[-1])[:200] if why else ""])
            elif test and action in ("fail", "run"):   # "run" with no end: the program stopped inside this test
                failed_pkgs.add(pkg)
                text = "".join(output[pkg, test])
                if len(text) > 2500:   # the test's own words may stand far above what the program logged after them
                    own = "".join(o for o in output[pkg, test] if re.match(r"\s*\w+_test\.go:\d+: ", o))
                    text = own[:1200] + "[...]\n" + text[-1300:]
                result["failed"].append([f"{pkg} {test}", text])
        for (pkg, test), action in state.items():
            if not test and action == "fail" and pkg not in failed_pkgs:
                result["failed"].append([f"{pkg} (package)", ("".join(output[pkg, ""]) or "\n".join(broken))[-2500:]])
        if rc and not result["failed"]:
            result["failed"].append([f"{package} (exit {rc})".strip(), self.tail(log)])

    def run_py(self, unit, tree, item, env, log, tmp, result):
        path = tree / unit["file"]
        if not path.is_file():
            result["missing"] = True
            return
        report = tmp / "report.json"
        env["PYTHONPATH"] = f".:{tree}"
        env["ENGINEX_PACK_CACHE"] = str(self.work / "packs")   # the same packs for every part, see packs_once.py
        select = dict(classes=unit["classes"], skip=unit["skip"], only=item.get("only"))
        rc = self.call([sys.executable, str(Path(__file__).resolve()), "pyrun", path.stem, str(report),
                        json.dumps(select)], path.parent, env, log)
        if not report.is_file():
            result["failed"].append(["(exit %d)" % rc, self.tail(log)])
            return
        result.update(json.loads(report.read_text()))


def pyrun(module, report, select):
    """Part of a unittest module: the classes asked for, or all but some, or single tests."""
    import unittest
    sys.path.insert(0, os.getcwd())
    sys.argv = [module]
    out = dict(passed=0, skipped=[], failed=[], times=collections.defaultdict(float))
    suite = unittest.defaultTestLoader.loadTestsFromName(module)

    def flat(s):
        for t in s:
            if isinstance(t, unittest.TestSuite):
                yield from flat(t)
            else:
                yield t

    def name(t):   # Class.test, also for a test that could not be loaded
        return ".".join(t.id().split(".")[-2:])

    tests = list(flat(suite))
    if select["only"]:
        wanted = {n for n in select["only"]}
        # A class or module fixture that failed is named "setUpClass (module.Class)"; its whole class runs again.
        classes = {n.split("(")[1].rstrip(")").split(".")[-1] for n in wanted if "(" in n}
        tests = [t for t in tests if name(t) in wanted or type(t).__name__ in classes]
        out["ran"] = [name(t) for t in tests] + [n for n in wanted if "(" in n]
    elif select["classes"] is not None:
        tests = [t for t in tests if type(t).__name__ in select["classes"]]
    elif select["skip"] is not None:
        tests = [t for t in tests if type(t).__name__ not in select["skip"]]

    class Result(unittest.TextTestResult):
        def startTest(self, t):
            self.t0 = time.time()
            super().startTest(t)

        def stopTest(self, t):
            out["times"][type(t).__name__] += time.time() - self.t0
            super().stopTest(t)

        def addSuccess(self, t):
            out["passed"] += 1
            super().addSuccess(t)

        def addSkip(self, t, why):
            out["skipped"].append([name(t) if hasattr(t, "id") and "(" not in t.id() else str(t), str(why)[:200]])
            super().addSkip(t, why)

    ok = unittest.TextTestRunner(resultclass=Result, verbosity=1).run(unittest.TestSuite(tests))
    for t, text in ok.failures + ok.errors:
        t = getattr(t, "test_case", t)
        out["failed"].append([name(t) if "(" not in t.id() else t.id(), text[-2500:]])
    for t in ok.unexpectedSuccesses:
        out["failed"].append([name(t), "passed although it is marked as an expected failure"])
    out["times"] = {k: round(v, 2) for k, v in out["times"].items()}
    Path(report).write_text(json.dumps(out))
    return 0 if ok.wasSuccessful() else 1


class Pool:
    """The units handed to this machine: as many at once as it has cores, the ones that measure time by themselves."""

    def __init__(self, runner, jobs):
        self.runner, self.jobs = runner, jobs
        self.queue, self.running, self.results = [], {}, []
        self.cond = threading.Condition()
        self.closed = False

    def add(self, items):
        with self.cond:
            self.queue += items
            self.cond.notify_all()

    def drop(self, keys):
        with self.cond:
            gone = [i for i in self.queue if i["key"] in keys]
            self.queue = [i for i in self.queue if i["key"] not in keys]
            return [i["key"] for i in gone]

    def start(self):
        for _ in range(self.jobs):
            threading.Thread(target=self.loop, daemon=True).start()

    def take(self):
        units = self.runner.units
        if any(units[i["id"]]["alone"] for i in self.running.values()):
            return None
        for n, item in enumerate(self.queue):
            if units[item["id"]]["alone"] and self.running:
                continue
            if self.runner.needs_build(item):
                if self.runner.builder:
                    continue   # something else can use the core meanwhile
                self.runner.builder = item["key"]
            return self.queue.pop(n)
        return None

    def stop(self):
        """Nothing new starts, what runs is killed, and its temporary directories are gone when this returns."""
        with self.cond:
            self.closed = True
            self.queue.clear()
        self.runner.stop()
        with self.cond:
            self.cond.wait_for(lambda: not self.running, 20)

    def loop(self):
        while True:
            with self.cond:
                item = self.take()
                while item is None:
                    if self.closed and not self.queue:
                        return
                    self.cond.wait(1)
                    item = self.take()
                self.running[item["key"]] = item
            result = self.runner.run(item)
            result["key"] = item["key"]
            with self.cond:
                del self.running[item["key"]]
                self.results.append(result)
                self.cond.notify_all()


# --- the worker a host runs, and the short call that talks to it

def worker(run_dir, config):
    """Checks the two commits out, then runs what the driver puts into queue.jsonl until told to stop."""
    run = Path(run_dir)
    root = run.parent.parent
    status = {"state": "preparing"}

    def write(name, value):
        (run / (name + ".new")).write_text(json.dumps(value))
        os.rename(run / (name + ".new"), run / name)

    def git(*args, cwd):
        subprocess.run(["git", "-c", "advice.detachedHead=false", *args], cwd=cwd, check=True, stdout=subprocess.PIPE,
                       stderr=subprocess.STDOUT, text=True)

    # `stop` sends SIGTERM: leave through the finally below, which ends the units too.
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(1))
    os.environ["ENGINEX_BUILD_LOCK"] = str(root / "build.lock")
    write("status.json", status)
    slot = pool = None
    try:
        # Always the same few directories: the Go build cache knows a package by its path.
        for n in range(1, 5):
            (root / f"tree{n}").mkdir(parents=True, exist_ok=True)
            slot = open(root / f"tree{n}/lock", "w")
            try:
                fcntl.flock(slot, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                slot = None
        if slot is None:
            raise RuntimeError("four runs are already on this host")
        place = root / f"tree{n}"
        with open(root / "repo.lock", "w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            repo = root / "repo.git"
            if not repo.is_dir():
                shutil.rmtree(root / "repo.new", ignore_errors=True)
                git("clone", "-q", "--bare", config["remote"], str(root / "repo.new"), cwd=root)
                os.rename(root / "repo.new", repo)
            want = [config["head"], config["base"]]

            def missing():
                return [c for c in want if subprocess.run(["git", "cat-file", "-e", c + "^{tree}"], cwd=repo,
                                                          stderr=subprocess.DEVNULL).returncode]
            if missing():
                git("fetch", "-q", config["remote"], "+refs/heads/main:refs/heads/main", cwd=repo)
            if missing() and (run / "refs.bundle").is_file():
                git("fetch", "-q", str(run / "refs.bundle"), f"+refs/suites/*:refs/suites/{run.name}/*", cwd=repo)
            if missing():
                raise RuntimeError("the host has no " + " ".join(c[:12] for c in missing()))
        trees = {}
        for name in ("head", "base"):
            tree = place / name
            if not (tree / ".git").is_dir():
                shutil.rmtree(tree, ignore_errors=True)
                git("clone", "-q", "--shared", "--no-checkout", str(repo), str(tree), cwd=place)
            git("fetch", "-q", "origin", "+refs/*:refs/run/*", cwd=tree)
            git("checkout", "-q", "--force", "--detach", config[name], cwd=tree)
            git("clean", "-qfdx", cwd=tree)
            trees[name] = tree
        runner = Runner(trees, run / "work")
        write("catalog.json", list(runner.units.values()))
        status.update(state="ready", caps=capabilities(trees["head"]))
        write("status.json", status)
        pool = Pool(runner, config["jobs"] or min(HOST_JOBS, os.cpu_count()))
        status["jobs"] = pool.jobs
        pool.start()
        seen = 0
        while True:
            lines = (run / "queue.jsonl").read_text().split("\n")[seen:-1] if (run / "queue.jsonl").exists() else []
            seen += len(lines)
            for message in map(json.loads, lines):
                if message.get("add"):
                    pool.add(message["add"])
                if message.get("drop"):
                    status.setdefault("dropped", []).extend(pool.drop(set(message["drop"])))
                if message.get("stop"):
                    return
            with pool.cond:
                status.update(queued=[i["key"] for i in pool.queue], running=list(pool.running),
                              load=os.getloadavg()[0], applied=seen)
                results = list(pool.results)
            write("results.json", results)
            write("status.json", status)
            if time.time() - (run / "alive").stat().st_mtime > 600:   # nobody has asked for ten minutes
                return
            time.sleep(0.5)
    except Exception as e:
        text = getattr(e, "stdout", None) or ""
        write("status.json", {"state": "failed", "error": f"{type(e).__name__}: {e} {text}".strip()[:1500]})
    finally:
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
        if pool:
            pool.stop()
            shutil.rmtree(run / "work" / "bin", ignore_errors=True)
        if status["state"] == "ready":
            write("status.json", dict(status, state="ended"))
        with open(root / "repo.lock", "w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            for ref in out_of(f"git -C {shlex.quote(str(root / 'repo.git'))} for-each-ref --format='%(refname)' "
                              f"refs/suites/{run.name}").split():
                subprocess.run(["git", "-C", str(root / "repo.git"), "update-ref", "-d", ref])


def start_worker(run_dir, config):
    """Detach the worker. The host's own queue tool, when there is one, limits how many long runs share the host."""
    run = Path(run_dir)
    (run / "alive").touch()
    command = ["nice", "-n", "10", sys.executable, str(Path(__file__).resolve()), "worker", run_dir, config]
    if shutil.which("enginex-run") and json.loads(config).get("queue", True):
        command = ["enginex-run", "sandbox", "--"] + command
        (run / "status.json").write_text(json.dumps({"state": "waiting for a free slot"}))
    with open(run / "worker.log", "ab") as log:
        p = subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=log, stderr=log, start_new_session=True, cwd="/")
    (run / "pid").write_text(str(p.pid))
    print("{}")


def stop_worker(run_dir):
    """End a run in whatever state it is, waiting for the host's queue included, and remove what it left."""
    run = Path(run_dir)
    if run.parent.name != "runs" or not run.is_dir():
        return

    def members():
        """The run's process group, as long as it is still ours."""
        found = []
        for stat in glob.glob("/proc/[0-9]*/stat"):
            try:
                fields = Path(stat).read_text().rpartition(")")[2].split()
                if fields[0] != "Z" and int(fields[2]) == group \
                        and os.fsencode(run_dir) in Path(stat).with_name("cmdline").read_bytes():
                    found.append(int(Path(stat).parent.name))
            except (OSError, IndexError):
                pass
        return found

    group = int((run / "pid").read_text()) if (run / "pid").exists() else 0
    for sig, wait in ((signal.SIGTERM, 30), (signal.SIGKILL, 5)):
        if group and members():
            os.killpg(group, sig)
            until = time.time() + wait
            while members() and time.time() < until:
                time.sleep(0.1)
    shutil.rmtree(run, ignore_errors=True)


def sync(run_dir, message):
    """One short remote call: hand over new units, return the status and every result after the first `have`."""
    run = Path(run_dir)
    message = json.loads(message)
    (run / "alive").touch()
    with open(run / "queue.jsonl", "a+") as f:
        fcntl.flock(f, fcntl.LOCK_EX)
        f.seek(0)
        lines = f.read().split("\n")[:-1]
        # The answer to an earlier call may have been lost; the number says whether this one has already been written.
        for line in message["send"][max(0, len(lines) - message["from"]):]:
            f.write(json.dumps(line) + "\n")
    out = {"status": {}, "results": []}
    for name in ("status", "results"):
        if (run / f"{name}.json").exists():
            out[name] = json.loads((run / f"{name}.json").read_text())
    out["results"] = out["results"][message["have"]:]
    if message.get("catalog") and (run / "catalog.json").exists():
        out["catalog"] = json.loads((run / "catalog.json").read_text())
    print(json.dumps(out))


# ---------------------------------------------------------------------------------------------- the driver's side

def git_out(*args):
    p = subprocess.run(["git", *args], text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if p.returncode:
        raise SystemExit(f"git {' '.join(args)}: {p.stderr.strip()}")
    return p.stdout.strip()


class Host:
    def __init__(self, name, run_dir, sshctl):
        self.name, self.run_dir, self.sshctl = name, run_dir, sshctl
        self.log, self.sent, self.have = [], 0, 0      # messages, how many the host has, results taken
        self.status, self.caps, self.catalog = {"state": "starting"}, set(), None
        self.waiting = {}                              # key -> item handed over and not finished
        self.built, self.ok, self.done = set(), time.time(), False
        self.busy = 0.0

    def remote(self, *argv, timeout=60):
        p = subprocess.run([self.sshctl, "run", self.name, "--no-stdin", "--timeout", f"{timeout}s", "--argv", *argv],
                           text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout + 30)
        if p.returncode:
            raise RuntimeError(f"{self.name}: exit {p.returncode}: {(p.stderr or p.stdout).strip()[-400:]}")
        return p.stdout

    def put_one(self, local, remote):
        p = subprocess.run([self.sshctl, "put", self.name, str(local), remote], text=True, stdout=subprocess.PIPE,
                           stderr=subprocess.STDOUT, timeout=300)
        if p.returncode:
            raise RuntimeError(f"{self.name}: upload failed: {p.stdout.strip()[-400:]}")

    def put(self, local, remote):
        """A big file goes in parts, four at once; what is there already is not sent again when a part breaks off."""
        data = Path(local).read_bytes()
        if len(data) <= PART_BYTES:
            return self.put_one(local, remote)
        parts = {f"{n // PART_BYTES:05d}": data[n:n + PART_BYTES] for n in range(0, len(data), PART_BYTES)}
        there = self.remote("sh", "-c", 'mkdir -p "$1.parts" && cd "$1.parts" && for f in *; do [ ! -f "$f" ] || '
                            'echo "$f" $(wc -c < "$f"); done', "sh", remote)
        have = {line.split()[0]: int(line.split()[1]) for line in there.splitlines() if len(line.split()) == 2}
        with tempfile.TemporaryDirectory(prefix="suites-put-") as tmp:
            def send(name):
                part = Path(tmp) / name
                part.write_bytes(parts[name])
                self.retry(lambda: self.put_one(part, f"{remote}.parts/{name}"))
                part.unlink()
            with concurrent.futures.ThreadPoolExecutor(4) as pool:
                list(pool.map(send, [n for n, d in parts.items() if have.get(n) != len(d)]))
        self.remote("sh", "-c", 'cat "$1.parts"/* > "$1" && rm -rf "$1.parts" && echo "$2  $1" | sha256sum -c --quiet', "sh",
                    remote, hashlib.sha256(data).hexdigest())

    def retry(self, action, tries=5):
        for n in range(tries):
            try:
                return action()
            except (RuntimeError, subprocess.TimeoutExpired):
                if n == tries - 1:
                    raise
                time.sleep((2 + 3 * n) * PAUSE)

    def end(self, tries=3):
        """The worker and everything it started go away, also when it is still waiting for a free slot."""
        try:
            self.retry(lambda: self.remote("python3", f"{self.run_dir}/suites.py", "stop", self.run_dir), tries)
        except Exception as e:   # the worker stops by itself when nobody has asked for ten minutes
            print(f"{self.name}: could not end the run there, {self.run_dir} is left: {str(e)[:200]}", flush=True)

    def sync(self, **more):
        message = dict({"from": self.sent, "send": self.log[self.sent:], "have": self.have}, **more)
        out = json.loads(self.remote("python3", f"{self.run_dir}/suites.py", "sync", self.run_dir, json.dumps(message)))
        self.sent += len(message["send"])
        self.have += len(out["results"])
        self.status, self.ok = out["status"], time.time()
        return out


class Drive:
    """Hands the units to the hosts, one screen line per change, and works out which failures are new."""

    def __init__(self, hosts, units, options):
        self.hosts, self.options = hosts, options
        self.units = {u["id"]: u for u in units}
        self.lock = threading.RLock()
        self.todo = [dict(id=u["id"], tree="head", key="head/" + u["id"], only=u.get("only")) for u in units]
        self.results, self.failures = {}, {}
        self.stop = False
        self.started = time.time()

    def usable(self, item, host):
        if item.get("host"):
            return item["host"] == host.name
        return set(self.units[item["id"]]["needs"]) <= host.caps

    def builds(self, item, host):
        u = self.units[item["id"]]
        return u["kind"] == "gotest" or u["id"] in GO_CMDS or bool(
            u["group"] and (item["tree"], u["group"]) not in host.built)

    def score(self, item, host, ready):
        """Bigger goes first: work only few hosts can do, then long units, and a package this host has built already."""
        u = self.units[item["id"]]
        few = sum(self.usable(item, h) for h in ready)
        built = 0 if not u["group"] or (item["tree"], u["group"]) in host.built else 25
        return (bool(item.get("host")), len(ready) - few if few else 0, u["est"] - built)

    def fill(self, host):
        """Units for a host: enough that no core waits for the next call, no more, so that nobody hoards work."""
        with self.lock:
            ready = [h for h in self.hosts if h.caps and not h.done]
            cores = host.status.get("jobs") or 4
            room = cores + 2 - len(host.status.get("queued", [])) - (len(host.waiting) - len(host.status.get("queued", [])))
            room = max(room, cores * 2 - len(host.waiting))
            items = []
            while room > 0:
                can = [i for i in self.todo if self.usable(i, host)]
                if not can:
                    break
                # A host builds one Go program at a time: give it other work next to a second build.
                if sum(i.get("build", False) for i in host.waiting.values()) >= 2:
                    can = [i for i in can if not self.builds(i, host)] or can
                item = max(can, key=lambda i: self.score(i, host, ready))
                item["build"] = self.builds(item, host)
                self.todo.remove(item)
                items.append(item)
                host.waiting[item["key"]] = item
                group = self.units[item["id"]]["group"]
                if group:
                    host.built.add((item["tree"], group))
                room -= 1
            if items:
                host.log.append({"add": items})
            elif not self.todo and not host.waiting:
                # Nothing left to hand out: take back what another host has not started.
                for other in sorted(ready, key=lambda h: -len(h.status.get("queued", []))):
                    keys = [k for k in other.status.get("queued", []) if k in other.waiting
                            and self.usable(other.waiting[k], host) and not other.waiting[k].get("asked")]
                    if other is not host and keys:
                        for k in keys[-max(1, len(keys) // 2):]:
                            other.waiting[k]["asked"] = True
                            other.log.append({"drop": [k]})
                        break

    def take(self, host, out):
        with self.lock:
            for key in out["status"].get("dropped", []):
                item = host.waiting.pop(key, None)
                if item:
                    item.pop("asked", None)
                    self.todo.append(item)
            for r in out["results"]:
                host.waiting.pop(r["key"], None)
                host.busy += r["secs"]
                r["host"] = host.name
                self.results[r["key"]] = r
                if r["tree"] == "head" and not r["again"]:
                    for test, text in r["failed"]:
                        self.failures[r["id"], test] = dict(host=host.name, text=text, again="", base="")
                    if r["failed"] and not self.options.no_base:
                        only = [t for t, _ in r["failed"]]
                        if any(t.startswith("(") for t in only):
                            only = None
                        for tree, again in (("head", True), ("base", False)):
                            self.todo.append(dict(id=r["id"], tree=tree, again=again, only=only, host=host.name,
                                                  key=f"{'again' if again else 'base'}/{r['id']}"))
                else:
                    for (uid, test), f in self.failures.items():
                        if uid == r["id"] and f["host"] == host.name:
                            f["again" if r["tree"] == "head" else "base"] = verdict(test, r)
                self.progress(r)

    def progress(self, r):
        self.count = getattr(self, "count", 0) + 1
        left = len(self.todo) + sum(len(h.waiting) for h in self.hosts)
        what = "" if r["tree"] == "head" and not r["again"] else " again" if r["tree"] == "head" else " on the base"
        if r["failed"] or self.options.verbose:
            print(f"{int(time.time() - self.started):4d}s {'FAIL' if r['failed'] else 'ok  '} {r['id']}{what} "
                  f"({r['secs']:.0f} s, {r['host']}) {', '.join(t for t, _ in r['failed'])[:150]}", flush=True)
        elif self.count % 25 == 0:
            print(f"{int(time.time() - self.started):4d}s {self.count} done, {left} to go", flush=True)

    def finished(self):
        with self.lock:
            return not self.todo and not any(h.waiting for h in self.hosts)

    def lost(self, host, why):
        with self.lock:
            print(f"{int(time.time() - self.started):4d}s {host.name} is gone ({why}); its work goes to the others", flush=True)
            host.done = True
            for item in host.waiting.values():
                item.pop("asked", None)
                item.pop("host", None)
                self.todo.append(item)
            host.waiting.clear()


def verdict(test, r):
    """What a second run says about one test that failed: pass, fail, or that it could not be asked."""
    bad = {t for t, _ in r["failed"]}
    if r.get("missing"):
        return "no such test"
    if test in bad or "(" in test and bad:
        return "fail"
    if any("(" in b for b in bad):
        return "did not run"
    if r["ran"] is not None and "(" not in test and test not in r["ran"]:
        return "no such test"
    return "pass"


def host_loop(drive, host, prepare):
    try:
        host.retry(lambda: prepare(host))
    except Exception as e:
        drive.lost(host, str(e))
        host.end(tries=1)
        return
    while not drive.stop and not drive.finished():
        try:
            if host.caps:
                drive.fill(host)
            out = host.sync(catalog=host.catalog is None)
            if out.get("catalog"):
                host.catalog = out["catalog"]
            if out["status"].get("state") == "ready":
                host.caps = set(out["status"]["caps"]) or {"none"}
            elif out["status"].get("state") in ("failed", "ended"):
                drive.lost(host, out["status"].get("error", "its worker ended"))
                host.end()
                return
            drive.take(host, out)
        except (RuntimeError, subprocess.TimeoutExpired, ValueError) as e:
            if time.time() - host.ok > 180:
                drive.lost(host, str(e))
                return
        time.sleep(1.5 * PAUSE)
    host.done = True
    host.end()


def local_run(options):
    tree = Path(git_out("rev-parse", "--show-toplevel"))
    work = Path(tempfile.mkdtemp(prefix="suites-"))
    runner = Runner({"head": tree}, work)
    caps = set(capabilities(tree))
    units = [u for u in choose(list(runner.units.values()), options)]
    if options.only and not units:  # "0 units ... nothing new failed" read like a pass
        print(f"nothing is called {options.only}; --list shows the names (go:pkg/webui, py, c:az04-hook)", file=sys.stderr)
        return 2
    cannot = [u for u in units if not set(u["needs"]) <= caps]
    units = [u for u in units if set(u["needs"]) <= caps]
    if options.part:
        n, of = map(int, options.part.split("/"))
        est = {u["id"]: u["est"] + (20 if u["group"] else 0) for u in units}
        total = sum(est.values()) / of
        mine = {name for name in shards(est, sorted(est), size=total)[n - 1][1]} if of > 1 else set(est)
        units = [u for u in units if u["id"] in mine]
    pool = Pool(runner, options.jobs or os.cpu_count())
    pool.add([dict(id=u["id"], key=u["id"], only=u.get("only")) for u in sorted(units, key=lambda u: (u["alone"], -u["est"]))])
    pool.closed = True
    started, shown = time.time(), 0
    try:
        pool.start()
        while shown < len(units):
            with pool.cond:
                new = pool.results[shown:]
                if not new:
                    pool.cond.wait(1)
            for r in new:
                shown += 1
                print(f"{int(time.time() - started):4d}s {'FAIL' if r['failed'] else 'ok  '} {r['id']} ({r['secs']:.0f} s, "
                      f"{r['passed']} passed{', %d skipped' % len(r['skipped']) if r['skipped'] else ''})", flush=True)
                for test, text in r["failed"]:
                    print(f"\n--- {r['id']} {test}\n{text}\n", flush=True)
        failures = {(r["id"], t): dict(host="", text=x, again="", base="") for r in pool.results for t, x in r["failed"]}
        if not options.no_base and len(failures) <= AGAIN_TESTS:
            by_itself(runner, pool.results, failures, started)
    except KeyboardInterrupt:
        print("stopped", flush=True)
        return 2
    finally:
        pool.stop()
        shutil.rmtree(work, ignore_errors=True)
    return report(pool.results, failures, [(u["id"], missing_text(u, caps)) for u in cannot], started, options)


def by_itself(runner, results, failures, started):
    """Runs what failed again with nothing next to it; failures[...]["again"] is "pass" when it passed every time."""
    end = time.time() + AGAIN_SECONDS
    for r in [r for r in results if r["failed"]]:
        mine = {t: failures[r["id"], t] for t, _ in r["failed"]}
        only = None if any(t.startswith("(") for t in mine) else list(mine)
        for n in range(AGAIN):
            if time.time() > end or n and not any(f["again"] == "pass" for f in mine.values()):
                break
            again = runner.run(dict(id=r["id"], key="again/" + r["id"], again=True, only=only))
            for t, f in mine.items():
                if f["again"] in ("", "pass"):
                    f["again"] = verdict(t, again)
            print(f"{int(time.time() - started):4d}s by itself, {n + 1} of {AGAIN}: {r['id']} ({again['secs']:.0f} s): "
                  + ", ".join(f"{t} {f['again']}" for t, f in mine.items())[:200], flush=True)


def missing_text(unit, caps):
    names = {"arm64": "a 64-bit ARM machine", "arm32": "a machine that runs the decks' 32-bit programs", "gcc14": "gcc 14",
             "numpy": "numpy", "go": "Go", "node": "node", "libsqlite3": "the SQLite headers", "sqlite32": "the armhf sqlite3.o of the firmware lab"}
    return "needs " + ", ".join(names.get(n, "the stock 5.4.0 program " + n) for n in unit["needs"] if n not in caps)


def choose(units, options):
    if options.only:
        kinds = options.only.split(",")
        chosen = []
        for u in units:
            # "=c:rt-callback" is that unit alone: a part of a name would bring c:rt-callback-armhf along.
            if any(u["id"] == k[1:] if k.startswith("=") else u["id"] == k or u["id"].split(":")[0] == k or (":" in k and k in u["id"]) for k in kinds):
                chosen.append(u)
                continue
            # Short Go packages run several to a unit: of those, only the packages asked for.
            pkgs = [p for p in u.get("pkgs", ()) if any(k.startswith("go:") and k in "go:" + p for k in kinds)]
            if pkgs:
                chosen.append(dict(u, only=pkgs))
        units = chosen
    return units


def table(rows, head):
    wide = [max(len(str(r[i])) for r in [head] + rows) for i in range(len(head))]
    for r in [head] + rows:
        print("  ".join(str(c).ljust(w) for c, w in zip(r, wide)).rstrip())


def report(results, failures, cannot, started, options):
    first = [r for r in results if r["tree"] == "head" and not r["again"]]
    passed, skipped = sum(r["passed"] for r in first), [(r["id"], *s) for r in first for s in r["skipped"]]
    print(f"\n{len(first)} units, {passed} tests passed, {len(skipped)} skipped, {len(failures)} failed, "
          f"{int(time.time() - started)} s")
    if skipped:
        reasons = collections.Counter(why or "(no reason given)" for _, _, why in skipped)
        print("\nSkipped:")
        for why, n in reasons.most_common():
            print(f"  {n:4d}  {why[:150]}")
    if cannot:
        print(f"\nNot run here ({len(cannot)}):")
        for why, n in collections.Counter(why for _, why in cannot).most_common():
            print(f"  {n:4d}  {why}")
    rows, new, slips = [], 0, []
    for (uid, test), f in sorted(failures.items()):
        old = f["base"] == "fail"
        if options.local and f["again"] == "pass":
            slips.append(f"{uid.split('#')[0]} {test}")
        else:
            new += not old
        rows.append([("old" if old else "load?" if f["again"] == "pass" else "NEW"), uid.split("#")[0], test[:90],
                     f["again"] or "-", f["base"] or "-", f["host"]])
    if rows:
        print("\nFailed (NEW: not on the base; load?: passed when run again by itself; old: fails on the base too)")
        table(sorted(rows), ["", "suite", "test", "again", "base", "host"])
        if options.details:
            with open(options.details, "w") as out:
                for (uid, test), f in sorted(failures.items()):
                    out.write(f"=== {uid} {test} (again: {f['again']}, base: {f['base']}, {f['host']})\n{f['text']}\n\n")
            print(f"\nWhat they printed: {options.details}")
    if options.save_times:
        save_times(results, options.save_times)
    print("\nRESULT: " + ("nothing new failed" if not new else f"{new} failed that the base does not have")
          + (f"; {len(slips)} failed next to other tests and passed by itself" if slips else ""))
    if os.environ.get("GITHUB_ACTIONS") == "true":
        for s in slips:
            print(f"::warning title=Failed next to other tests, passed by itself::{s}")
    return 1 if new else 0


def save_times(results, path):
    """Seconds per Go test, Python class and command of this run, for the next cut. Short ones are left out."""
    old = json.loads(Path(path).read_text()) if Path(path).is_file() else {}
    times = {k: old.get(k, {}) for k in ("go", "py", "unit")}
    for r in results:
        if r["tree"] != "head" or r["again"]:
            continue
        for test, _ in r["failed"]:
            r["times"].pop(test, None)
        if r["id"].startswith("go:") and r["times"]:
            for name, secs in r["times"].items():
                pkg, test = name.split(" ")
                times["go"].setdefault(pkg, {})[test] = round(secs, 1)
        elif r["id"].startswith("py:") and r["times"]:
            times["py"].setdefault(r["id"][3:].split("#")[0], {}).update({k: round(v, 1) for k, v in r["times"].items()})
        elif not r["failed"]:
            times["unit"][r["id"]] = round(r["secs"], 1)
    for kind in ("go", "py"):
        times[kind] = {f: {n: s for n, s in sorted(t.items()) if s >= 0.5} for f, t in sorted(times[kind].items())}
        times[kind] = {f: t for f, t in times[kind].items() if t}
    times["unit"] = {n: s for n, s in sorted(times["unit"].items()) if s >= 1}
    Path(path).write_text(json.dumps(times, indent=0, separators=(",", ":")) + "\n")


def remote_run(options):
    names = re.split(r"[\s,]+", os.environ.get("ENGINEX_TEST_HOSTS", "").strip())
    if not names[0]:
        print("ENGINEX_TEST_HOSTS is empty: give the hosts, or use --local", file=sys.stderr)
        return 2
    sshctl = os.environ.get("SSHCTL") or shutil.which("sshctl")
    if not sshctl:
        print("sshctl is needed to reach the hosts (or SSHCTL=<a program with the same run and put commands>)", file=sys.stderr)
        return 2
    head, base = git_out("rev-parse", options.ref + "^{commit}"), git_out("rev-parse", options.base + "^{commit}")
    remote = os.environ.get("ENGINEX_TEST_REMOTE") or re.sub(r"^git@github\.com:", "https://github.com/",
                                                             git_out("remote", "get-url", "origin"))
    run_name = f"{int(time.time())}-{os.getpid()}"
    root = os.environ.get("ENGINEX_TEST_DIR", "/root/build/enginex-suites")
    print(f"{head[:12]} against {base[:12]} on {len(names)} hosts", flush=True)
    started = time.time()
    with tempfile.TemporaryDirectory(prefix="suites-") as tmp:
        bundle, refs = Path(tmp) / "refs.bundle", []
        public = git_out("rev-parse", "refs/remotes/origin/main")
        for name, sha in (("head", head), ("base", base)):
            if git_out("rev-list", "--count", sha, f"^{public}") != "0":
                refs.append(f"refs/suites/{run_name}-{name}")
                git_out("update-ref", refs[-1], sha)
        try:
            if refs:
                git_out("bundle", "create", "-q", str(bundle), *refs, f"^{public}")
        finally:
            for ref in refs:
                git_out("update-ref", "-d", ref)
        config = json.dumps({"remote": remote, "head": head, "base": base, "jobs": options.jobs,
                             "queue": not options.no_queue})

        def prepare(host):
            files = [(HERE / "suites.py", "suites.py")] + ([(bundle, "refs.bundle")] if refs else [])
            for name in ("c-tests.txt", "suite-times.json"):
                if (HERE / name).is_file():
                    files.append((HERE / name, name))
            for local, name in files:
                host.put(local, f"{host.run_dir}/{name}")
            host.remote("sh", "-c", "[ ! -f /etc/profile.d/buildtools.sh ] || . /etc/profile.d/buildtools.sh; "
                        'exec python3 "$1/suites.py" start "$1" "$2"', "sh", host.run_dir, config)

        hosts = [Host(n, f"{root}/runs/{run_name}", sshctl) for n in names]
        drive = Drive(hosts, [], options)
        # The list of units comes from the first host that has the tree; every host works out the same one.
        planned = threading.Event()

        def plan():
            while not planned.is_set() and not drive.stop:
                ready = next((h for h in hosts if h.catalog and h.caps), None)
                if ready:
                    units = choose(ready.catalog, options)
                    if not units:   # said here: every host would wait for work that never comes
                        print(f"nothing is called {options.only}; --list shows the names (go:pkg/webui, py, tests/...)", file=sys.stderr)
                    with drive.lock:
                        drive.units = {u["id"]: u for u in units}
                        drive.todo = [dict(id=u["id"], tree="head", key="head/" + u["id"], only=u.get("only")) for u in units]
                    planned.set()
                time.sleep(0.2)
        drive.finished_plain = drive.finished
        drive.finished = lambda: planned.is_set() and drive.finished_plain()
        threads = [threading.Thread(target=plan, daemon=True)]
        threads += [threading.Thread(target=host_loop, args=(drive, h, prepare), daemon=True) for h in hosts]
        for t in threads:
            t.start()
        cannot = []
        try:
            quiet = time.time()
            while any(t.is_alive() for t in threads[1:]):
                time.sleep(0.5)
                with drive.lock:
                    ready = [h for h in hosts if h.caps and not h.done]
                    coming = [h for h in hosts if not h.caps and not h.done]
                    # Work no host can do is reported, not waited for.
                    if planned.is_set() and ready and not coming:
                        for item in [i for i in drive.todo if not any(drive.usable(i, h) for h in ready)]:
                            drive.todo.remove(item)
                            if item["tree"] == "head" and not item.get("again"):
                                every = set().union(*(h.caps for h in hosts))
                                cannot.append((item["id"], missing_text(drive.units[item["id"]], every)))
                    if not ready and time.time() - quiet > 30:
                        state = ", ".join(f"{h.name}: {h.status.get('state')}" for h in hosts)
                        print(f"{int(time.time() - started):4d}s {state}", flush=True)
                        quiet = time.time()
        except KeyboardInterrupt:
            print("stopping the hosts", flush=True)
            return 2
        finally:
            drive.stop = True
            for t in threads[1:]:
                t.join(90)
        if not drive.results:
            for h in hosts:
                print(f"{h.name}: {h.status.get('error') or h.status.get('state')}", file=sys.stderr)
            return 2
        if drive.todo:
            cannot += [(i["id"], "no host was left for it") for i in drive.todo]
        for h in hosts:
            print(f"  {h.name}: {h.have} units, {h.busy / 60:.1f} core minutes")
        code = report(list(drive.results.values()), drive.failures, cannot, started, options)
        return code


def main(argv):
    if argv[:1] == ["pyrun"]:
        return pyrun(argv[1], argv[2], json.loads(argv[3]))
    if argv[:1] == ["start"]:
        return start_worker(argv[1], argv[2])
    if argv[:1] == ["worker"]:
        return worker(argv[1], json.loads(argv[2]))
    if argv[:1] == ["stop"]:
        return stop_worker(argv[1])
    if argv[:1] == ["sync"]:
        return sync(argv[1], argv[2])
    p = argparse.ArgumentParser(description=__doc__.split("\n\n")[0], epilog="Hosts: ENGINEX_TEST_HOSTS. More in the file.")
    p.add_argument("ref", nargs="?", default="HEAD")
    p.add_argument("--base", default="origin/main", help="failures are compared with this commit")
    p.add_argument("--no-base", action="store_true", help="do not run failures again, by themselves or on the base")
    p.add_argument("--local", action="store_true", help="run on this machine, on the tree as it is")
    p.add_argument("--part", help="with --local: N/M, one of M equal parts")
    p.add_argument("--only", help="kinds (go,py,sh,js,c) or parts of unit names, separated by commas")
    p.add_argument("--jobs", type=int, default=0, help="units at once per machine (default: its cores, at most 3 on a host)")
    p.add_argument("--no-queue", action="store_true",
                   help="do not wait for a slot of the hosts' queue (enginex-run); only when nobody else needs the hosts")
    p.add_argument("--list", action="store_true", help="show the units and stop")
    p.add_argument("--details", default=os.path.join(tempfile.gettempdir(), "suites-failures.txt"),
                   help="file for what the failed tests printed")
    p.add_argument("--save-times", metavar="FILE", help="record how long everything took, for the next cut")
    p.add_argument("-v", "--verbose", action="store_true", help="one line per finished unit")
    options = p.parse_args(argv)

    def interrupted(*_):   # a second signal does not interrupt the cleaning up
        for sig in (signal.SIGINT, signal.SIGTERM):
            signal.signal(sig, signal.SIG_IGN)
        raise KeyboardInterrupt
    for sig in (signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, interrupted)
    if options.list:
        units = choose(catalog(git_out("rev-parse", "--show-toplevel")), options)
        for u in units:
            print(f"{u['est']:7.1f}  {u['id']}  {' '.join(u.get('only', []) + u['needs'])}")
        print(f"{sum(u['est'] for u in units):7.1f}  seconds in {len(units)} units")
        return 0
    return local_run(options) if options.local else remote_run(options)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
