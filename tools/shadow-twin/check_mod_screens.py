#!/usr/bin/env python3
"""Do the Mods that change screens work in this version, whatever version they were made for? In the real Engine, with songs on two decks.

    SHADOW_TWIN_WORK=/var/tmp/ms SHADOW_TWIN_BOARD=JP24 SHADOW_TWIN_CARD=card0 python3 tools/shadow-twin/check_mod_screens.py [--pictures DIR] docs/mods/packages/xdj-az-ui-theme-3.1.3.tar.gz ...

Each Mod is installed and switched on through the console's own interface, all of them together with --together; then Engine starts again, as it does for
a Mod. A line says FAIL when the unit used a page as its author wrote it, when Engine does not come up, when a page cannot be loaded, or when code of
ours names something that the page no longer has. What else Engine complains about and does not without the Mod is listed; it may be the Mod's own.
--as-written: without the pages of the older versions, as before 5.4.0.5 r8, to see what they bring.
Exit code 1 when a line says FAIL."""
import argparse
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time
from contextlib import suppress
from pathlib import Path

os.environ["SHADOW_TWIN_NO_DRAW"] = "0" if "--pictures" in sys.argv else os.environ.get("SHADOW_TWIN_NO_DRAW", "0")
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import check_eject  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import wait_for, wait_ui_pack_ready  # noqa: E402

SIDE = check_eject.SIDE
# A page that says this is not on the screen at all.
BROKEN = re.compile(r"Syntax error|Expected token|Unexpected token|is not a type|unavailable|non-existent (?:property|attached)|Duplicate|set multiple times|Invalid (?:property|empty|alias)|Unable to assign|is not installed|"
                    r"Unknown component|Cannot (?:assign|override)|has not been declared|already (?:defined|declared)|id is not unique|not a function that", re.I)
NOTE = re.compile(r"((?:qrc|file):/\S+?\.qml)(?::(\d+))?(?::\d+)?:? (.*?)(?:\s+\[(?:EMain|SceneGraph|QQml|QThread)|$)")
VIEWS = ("2deck", "4deck", "browse", "cc", "preferences-display")


class Screens(check_eject.Eject):
    failed = 0

    def say(self, ok: bool, text: str, more="") -> bool:
        print(f"{'PASS' if ok else 'FAIL'} {text}{'' if ok else '  ' + json.dumps(more, ensure_ascii=False)}", flush=True)
        self.failed += not ok
        return ok

    def restart(self) -> float:
        old = self.engine()
        for pid in old:
            with suppress(ProcessLookupError):
                os.kill(int(pid), signal.SIGKILL)
        # Its first thread is gone long before its last one; while one is left, Engine takes itself for running already.
        wait_for(lambda: not any(os.path.exists(f"/proc/{pid}") for pid in old), timeout=60, label="Engine is gone")
        (twin.WORK / SIDE / "data/enginex/ui/boot-ready").unlink(missing_ok=True)
        # What runs before every start on a unit: among other things it throws the compiled pages away when a Mod came or went (#514).
        subprocess.run(twin.ns_chroot_cmd(SIDE, "/etc/enginex/engine-ui-guard pre"), check=True)
        t = time.monotonic()
        twin.start_engine(SIDE)
        wait_ui_pack_ready(SIDE, evj_fn=check_eject.console_ready if not twin.PLAYER else None, max_wait=300)
        return time.monotonic() - t

    def complaints(self) -> dict[str, int]:
        """What Engine says about pages: {page: message} without the line numbers, and how often."""
        out: dict[str, int] = {}
        for line in (twin.WORK / SIDE / "logs/engine.log").read_text(errors="replace").splitlines():
            if m := NOTE.search(line):
                key = f"{m[1].rpartition('/')[2]}: {m[3].strip()}"
                out[key] = out.get(key, 0) + 1
        return out

    def tour(self, name: str) -> None:
        """Two songs that play, and every view that a DJ opens."""
        self.plug()
        decks = (1, 3) if twin.BOARD in ("JP07", "JP13") else (1, 2)
        for i, deck in enumerate(decks):
            self.load(i, deck)
        for deck in decks:
            self.play(deck)
        for view in VIEWS:
            if view == "browse":
                twin.ev(SIDE, "root.rtTr('/GUI/ShowBrowseView').state = true; 'browse'")
            else:
                with suppress(Exception):
                    twin.switch_view_one(SIDE, view)
            time.sleep(1.5)
            if self.args.pictures:
                try:
                    shot = twin.grab_one(SIDE, f"{name}-{view}")[0]
                    shutil.copy2(shot, self.args.pictures / f"{twin.BOARD}-{name}-{view}.png")
                except TimeoutError as e:
                    print("no picture:", e, flush=True)
        twin.switch_view_one(SIDE, "2deck")
        time.sleep(1)
        for deck in decks:
            self.play(deck, False)

    def console(self, method: str, path: str, *more: str) -> str:
        r = subprocess.run(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-n", "--", "curl", "-s", "-X", method, f"http://127.0.0.1:8080{path}", *more], capture_output=True, text=True)
        return r.stdout

    def switch(self, mod: str, on: bool) -> None:
        got = json.loads(self.console("POST", "/v1/enginex/mods", "-H", "Content-Type: application/json", "-d", json.dumps({"id": mod, "enabled": on})) or "{}")
        self.say(got.get("ok", False), f"{mod} is switched {'on' if on else 'off'}", got)

    def check(self, name: str, mods: list[str], plain: dict[str, int]) -> None:
        for mod in mods:
            self.switch(mod, True)
        have = {m["id"]: m for m in json.loads(self.console("GET", "/v1/enginex/mods"))["mods"]}
        for mod in mods:
            c = have[mod].get("carried")
            print(f"     {mod}: {json.dumps(c)}", flush=True)
            self.say(not (c or {}).get("asIs") and not have[mod].get("hiddenBy") and not have[mod].get("quarantined"), f"{mod}: every screen is fitted to this version", have[mod])
        try:
            took = self.restart()
        except (TimeoutError, RuntimeError) as e:
            self.say(False, f"{name}: Engine comes up", str(e))
            return
        self.say(True, f"{name}: Engine comes up ({took:.0f} s)")
        self.tour(name)
        new = {k: n for k, n in self.complaints().items() if k not in plain}
        broken = [k for k in new if BROKEN.search(k)]
        self.say(not broken, f"{name}: every page can be loaded", broken)
        missing = [k for k in new if re.search(r"ReferenceError: sc\w+ is not defined|\.sc\w+ is not a function", k)]
        self.say(not missing, f"{name}: nothing of ours is missing on a page", missing)
        for k, n in sorted(new.items()):
            if k not in broken and k not in missing:
                print(f"     new with {name} ({n}x): {k}", flush=True)
        for mod in mods:
            self.switch(mod, False)

    def run(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        self.sizes, self.songs = {}, []
        self.up()
        self.songs = self.songs_of_card()
        past = twin.WORK / SIDE / "data/enginex/ui/packs/pages.json.gz"
        assert past.is_file(), f"the pack does not have the screens of the released versions: {twin.LAB / 'page-history.tar.xz'}"
        if self.args.as_written:
            past.unlink()
        self.tour("without")
        plain = self.complaints()
        print(f"     without a Mod Engine says {len(plain)} different things about pages", flush=True)
        ids = []
        for package in self.args.package:
            got = json.loads(self.console("POST", "/v1/enginex/mods/upload", "-H", "Content-Type: application/gzip", "--data-binary", f"@{package}") or "{}")
            if self.say("id" in got, f"{package.name} is installed", got):
                ids.append(got["id"])
        for group in [ids] if self.args.together else [[i] for i in ids]:
            self.check("together" if self.args.together else group[0], group, plain)
        print("RESULT", "FAILED" if self.failed else "all passed", flush=True)
        return 1 if self.failed else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("package", nargs="+", type=Path)
    ap.add_argument("--together", action="store_true")
    ap.add_argument("--as-written", action="store_true")
    ap.add_argument("--pictures", type=Path)
    ap.add_argument("--demo", default="")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run of this work directory built")
    args = ap.parse_args()
    args.package = [p.resolve() for p in args.package]
    if args.pictures:
        args.pictures.mkdir(parents=True, exist_ok=True)
    for name, value in {"card": "demo", "drive": [], "same_name": False, "pair": False, "stock": "", "mount_hook": "", "states": "", "seconds": 150.0, "fs": "exfat", "engine_env": "", "attach": False, "up": False}.items():
        setattr(args, name, value)
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    b = Screens(args)
    try:
        return b.run()
    finally:
        twin.cmd_down(argparse.Namespace(clean=False, purge=False))


if __name__ == "__main__":
    sys.exit(main())
