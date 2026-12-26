"""build_packs.py for the tests: each variant is built once, and every test gets its own copy.

About sixty tests build the packs of the same stock QML with the same options and read a file or two of the result; the
builds took most of the time of these suites. run() stands in for subprocess.run() on such a command. The copies are
kept in ENGINEX_PACK_CACHE, which several test processes may share (tools/dev/suites.py sets it for the length of a
run), or in a directory of this process. A build is reused only for the same sources, options, commit and stock QML of
the firmware lab; a failed build is never kept, and a command that builds from anything else runs as it is.
"""
import atexit
import fcntl
import functools
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

import legacy_names as legacy

UI_MOD = Path(__file__).resolve().parents[1] / "ui-mod"


@functools.lru_cache(None)
def place():
    if os.environ.get("ENGINEX_PACK_CACHE"):
        path = Path(os.environ["ENGINEX_PACK_CACHE"])
        path.mkdir(parents=True, exist_ok=True)
        return path
    path = tempfile.mkdtemp(prefix="packs-once-")
    atexit.register(shutil.rmtree, path, ignore_errors=True)
    return Path(path)


@functools.lru_cache(None)
def sources():
    """What a build depends on besides its options: everything in tools/ui-mod and the commit the build tag names."""
    h = hashlib.sha256()
    for path in sorted(UI_MOD.rglob("*")):
        if path.is_file() and "__pycache__" not in path.parts and not path.name.startswith("test_"):
            h.update(f"{path.relative_to(UI_MOD)}\0{path.stat().st_size}\0".encode() + path.read_bytes())
    for args in (("rev-parse", "HEAD"), ("rev-parse", "--abbrev-ref", "HEAD")):
        h.update(subprocess.run(["git", "-C", str(UI_MOD), *args], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL).stdout)
    return h.hexdigest()


def options(cmd):
    """(options without --qrc and --out, qrc, out), or None when the command is not a plain build from the lab."""
    args = [str(a) for a in cmd[1:]]
    if args and args[0] == "-I":
        args.pop(0)
    if not args or Path(args.pop(0)).resolve() != UI_MOD / "build_packs.py":
        return None
    rest, found = [], {}
    while args:
        a = args.pop(0)
        if a in ("--qrc", "--out") and args:
            found[a] = Path(args.pop(0))
        else:
            rest.append(a)
    if len(found) != 2 or any(a not in ("--release", "--dev") and not (i and rest[i - 1] == "--build-tag") and a != "--build-tag"
                              for i, a in enumerate(rest)):
        return None
    try:
        found["--qrc"].resolve().relative_to(Path(legacy.LAB).resolve())
    except ValueError:
        return None
    return rest, found["--qrc"].resolve(), found["--out"]


def run(cmd, **how):
    plain = options(cmd)
    if plain is None or set(how) - {"capture_output", "text", "check", "stdout", "stderr"}:
        return subprocess.run(cmd, **how)
    rest, qrc, out = plain
    if out.resolve().parent == Path(tempfile.gettempdir()).resolve():
        # The archive is written beside the packs, where no temporary folder's end removes it (17 MB a run).
        raise ValueError(f"{out}: build into a folder below your own temporary folder, or the archive stays behind")
    build_env = [os.environ.get(k, "") for k in ("ENGINEX_RELEASE", "ENGINEX_BUILD_TAG", "ENGINEX_BUILD_TRACK")]
    key = hashlib.sha256(json.dumps([sources(), rest, str(qrc), build_env]).encode()).hexdigest()[:24]
    kept = place() / key
    with open(place() / (key + ".lock"), "w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if not kept.is_dir():
            new = place() / (key + ".new")
            shutil.rmtree(new, ignore_errors=True)
            new.mkdir()
            built = subprocess.run([cmd[0], str(UI_MOD / "build_packs.py"), "--qrc", str(qrc), "--out", str(new / "packs"), *rest],
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            if built.returncode:
                shutil.rmtree(new)
                return subprocess.run(cmd, **how)   # the test sees the real failure
            (new / "stdout").write_bytes(built.stdout)
            (new / "stderr").write_bytes(built.stderr)
            os.rename(new, kept)
    shutil.rmtree(out, ignore_errors=True)
    shutil.copytree(kept / "packs", out)
    shutil.copyfile(kept / "packs.tar.gz", out.with_suffix(".tar.gz"))
    # The same result object, streams and text mode included, as the command itself would give.
    return subprocess.run(["sh", "-c", 'cat "$1/stdout"; cat "$1/stderr" >&2', "sh", str(kept)], **how)
