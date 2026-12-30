#!/usr/bin/env python3
"""What every control did in every start of a unit (fx-led-sandbox.sh with FXLED_STARTS and restart-keys-probe.qml).

  python3 restart_keys_report.py <arm dir> [<arm dir> ...] [--like <reference arm dir>] [--dead] [--json <file>]

The signature of a control is the state it changed (restart_keys_probe's "P" lines) and the lights and switches the trace
shows between its two MARK lines. The starts of one arm are compared with each other; with the same role the first start that
had it is the reference, and --like names another arm to be the reference (the same board and role after a different life).
A state or light that moved in only some of several presses of the same control is printed as "differs"; --dead lists the
controls that did nothing at all.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import urllib.parse
from pathlib import Path

# What follows a clock or the song, not the press: not part of a signature.
IGNORE_PATH = re.compile(r"(SongPosition|ElapsedTime|RemainingTime|TrackPosition|FlashState|LedCount|/Meter|CurrentBPM|/SampleRate"
                         r"|/Engine/Sync/Network/|DeckIsMaster|SamplePosition)")
TRACE = re.compile(r"^([\d.]+) (MARK|OUT|IN)\b(.*)$")


def lights_of(path: Path) -> dict[str, dict]:
    """For each control, the brightest every light of the whole panel was from its mark "A <id>" to just after "Z <id>". The official panel
    blinks PLAY or CUE on every stopped deck: the brightest value does not depend on the blink's phase."""
    events: dict[str, list] = {}
    marks: list = []
    if not path.exists():
        return {}
    for line in path.read_text(errors="replace").splitlines():
        m = TRACE.match(line)
        if not m:
            continue
        t, kind, rest = float(m.group(1)), m.group(2), m.group(3)
        if kind == "MARK":
            label = urllib.parse.unquote(rest.strip())
            if label[:2] in ("A ", "Z "):
                marks.append((t, label[0], label[2:]))
            continue
        if kind != "OUT" or "(not panel)" in rest or "(mixer)" in rest:
            continue
        b = [x for x in rest.split() if re.match(r"^[0-9A-F]{2}$", x)]
        if not b:
            continue
        status, key = int(b[0], 16), None
        if status == 0xF0:
            if len(b) > 12 and b[6] == "03":  # a coloured light: F0 00 02 0B <channel> <family> 03 00 04 <index> <r> <g> <b> F7
                key, value = "rgb %d:%d" % (int(b[4], 16), int(b[9], 16)), " ".join(b[10:13])
        elif status & 0xF0 in (0x90, 0x80):
            key, value = "led %d:%d" % (status & 15, int(b[1], 16)), int(b[2], 16) if status & 0xF0 == 0x90 else 0
        elif status & 0xF0 == 0xB0:
            key, value = "cc %d:%d" % (status & 15, int(b[1], 16)), int(b[2], 16)
        if key:
            row = events.setdefault(key, [])
            if not row or row[-1][1] != value:
                row.append((t, value))
    out: dict[str, dict] = {}
    began: dict[str, float] = {}
    for t, kind, name in marks:
        if kind == "A":
            began[name] = t
            continue
        first = began.get(name, t)
        lights = {}
        for key, row in events.items():
            before = [v for when, v in row if when <= first]
            # Its lit half counts, whenever it fell: a blinking light is watched a little longer than the press.
            seen = before[-1:] + [v for when, v in row if first < when <= t + 900]
            if seen:
                lights[key] = max(seen, key=brightness)
        out[name] = lights
    return out


def seen_lights(path: Path) -> dict[str, set]:
    """Every value every light of the panel was given while controls were pressed: a light that stays dead in one start is missing here,
    whatever any blink's phase was."""
    seen: dict[str, set] = {}
    pressing = False
    if not path.exists():
        return seen
    lines = path.read_text(errors="replace").splitlines()
    last = max((n for n, line in enumerate(lines) if " MARK Z" in line), default=-1) # what Engine sends as it ends is not a light
    for line in lines[: last + 1]:
        m = TRACE.match(line)
        if not m:
            continue
        kind, rest = m.group(2), m.group(3)
        if kind == "MARK":
            pressing = pressing or urllib.parse.unquote(rest.strip()).startswith("A ")
            continue
        if not pressing or kind != "OUT" or "(not panel)" in rest or "(mixer)" in rest:
            continue
        b = [x for x in rest.split() if re.match(r"^[0-9A-F]{2}$", x)]
        if len(b) > 12 and b[0] == "F0" and b[6] == "03":
            seen.setdefault("rgb %d" % int(b[9], 16), set()).add(" ".join(b[10:13]))
        elif len(b) == 3 and b[0][0] in "89":
            seen.setdefault("led %d:%d" % (int(b[0][1], 16), int(b[1], 16)), set()).add(int(b[2], 16) if b[0][0] == "9" else 0)
    return seen


def brightness(value) -> int:
    """A note's velocity, or the sum of a coloured light's three channels."""
    return sum(int(x, 16) for x in value.split()) if isinstance(value, str) else value


def start_of(log: Path, trace: Path) -> dict:
    lines = log.read_text(errors="replace").splitlines()
    start = {"log": str(log), "ctx": "", "end": "", "errors": [], "stuck": [], "presses": {}, "kinds": [], "seen": seen_lights(trace)}
    lights = lights_of(trace)
    for line in lines:
        m = re.match(r"^\[W\] RK (\w+)\|(.*?)\s*(?:\[\d{4}-\d\d-.*)?$", line)
        if not m:
            continue
        tag, rest = m.groups()
        if tag == "READY":
            plan = re.search(r"plan=(.*?)\|s=", rest)
            words = (plan.group(1) if plan else "").split(",")
            start["kinds"] = sorted(set(words) & {"held", "twice", "shift", "layer"}) + ["a choice"] * any(w.startswith("only=") for w in words)
        elif tag == "CTX":
            start["ctx"] = rest.rstrip("|")
        elif tag == "END":
            start["end"] = rest.rstrip("|")
        elif tag == "ERROR":
            start["errors"].append(rest)
        elif tag == "WAY":
            f = rest.split("|")
            if len(f) >= 3 and f[2] != "closed":
                start["stuck"].append("%s: %s %s" % (f[0], f[1], f[2]))
        elif tag == "P":
            f = rest.split("|")
            if len(f) < 5:
                start["errors"].append("cut line " + f[0])
                continue
            state = {}
            for change in filter(None, f[2].split(";")):
                path, _, what = change.partition(" ")
                if not IGNORE_PATH.search(path):
                    state[path] = what
            start["presses"][f[0]] = {"at": f[1], "state": state, "moving": f[3], "lights": lights.get(f[0], {}), "shows": f[4] if len(f) > 5 else ""}
    return start


def role_of(start: dict) -> str:
    m = re.search(r"role=([^|]*)\|.*?isPlayer=", start["ctx"])
    p = re.search(r"player=([^|]*)\|", start["ctx"])
    # Only starts that pressed the same things in the same order compare: a held or Shift press changes what the next one finds.
    return "role %s, player %s%s" % (m.group(1) if m else "?", p.group(1) if p else "?", "".join(", " + k for k in start["kinds"]))


def signature(press: dict) -> dict:
    """What the press did: the paths it changed with their new values, and the lights it was answered with."""
    sig = {"state " + path: what.split(" > ")[-1] for path, what in press["state"].items()}
    sig.update({"light " + k: v for k, v in press["lights"].items()})
    if press["moving"]:
        sig["moving"] = press["moving"]
    return sig


# Told again without a change of value: says nothing about the press.
RETOLD = re.compile(r"(LoopIn|LoopOut|CueLEDState|/Pads/View|/SyncMode|/FocusArea|/CloseDialogs|/SpeedOffsetUp|/SpeedOffsetDown)$")


def number(text: str) -> float | None:
    m = re.match(r"^u=(-?[\d.]+)", text)
    return float(m.group(1)) if m else None


def same(key: str, a: str, b: str) -> bool:
    if a == b:
        return True
    if key.startswith("state ") and {a, b} == {"pulse", "-"} and RETOLD.search(key):
        return True
    x, y = number(str(a)), number(str(b))  # a slider's last step depends on which of its two bytes came last
    return x is not None and y is not None and abs(x - y) <= 0.02


def compare(a: dict, b: dict) -> list[str]:
    """State that changed differently, a deck that moved in one start only, and lights that were lit differently."""
    sa, sb = signature(a), signature(b)
    return ["%s: %s -> %s" % (k, sa.get(k, "-"), sb.get(k, "-")) for k in sorted(set(sa) | set(sb)) if not same(k, sa.get(k, "-"), sb.get(k, "-"))]


def kinds_of(press: dict) -> set[str]:
    """What a press did, whatever deck it did it on: the paths with their deck numbers and group names taken out."""
    out = {re.sub(r"Deck(Left|Right|[1-4])\b", "Deck#", path) for path in press["state"]}
    out = {re.sub(r"Decks/Deck#?/", "Decks/Deck#/", p) for p in out if not p.startswith("/Qml/ControlFocus/FocusArea")}
    return out | ({"a deck moves"} if press["moving"] else set())


def layouts(reference: dict, start: dict) -> list[str]:
    """The controls that do in the reference start what they no longer do in this one."""
    out = []
    for name, press in reference["presses"].items():
        if name in start["presses"]:
            lost = kinds_of(press) - kinds_of(start["presses"][name])
            if lost:
                nothing = not kinds_of(start["presses"][name])
                out.append("%s%s: no %s" % ("NOTHING " if nothing else "", name, ", ".join(sorted(lost))[:200]))
    return out


def read(arm: Path) -> list[dict]:
    starts = []
    for n in range(1, 1000):
        log = arm / ("engine-%d.log" % n)
        if not log.exists():
            break
        starts.append(start_of(log, arm / ("trace-%d.log" % n)))
    return starts


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("arms", nargs="+", type=Path)
    ap.add_argument("--like", type=Path)
    ap.add_argument("--against", type=Path, help="an arm whose first start says what every control should do (the player without the linked layout)")
    ap.add_argument("--dead", action="store_true")
    ap.add_argument("--lights", action="store_true", help="also print, per control, the lights that were lit otherwise (blinking decks do that)")
    ap.add_argument("--json", type=Path)
    ap.add_argument("--show", help="print the signature of the controls whose name matches, in every start")
    args = ap.parse_args()
    summary = []
    like = {}
    if args.like:
        for s in read(args.like):
            like.setdefault(role_of(s), s)
    if args.against:
        reference = read(args.against)[0]
        for arm in args.arms:
            for n, s in enumerate(read(arm), 1):
                lost = layouts(reference, s)
                print("== %s start %d (%s) against %s (%s): %d controls do less" % (arm.name, n, role_of(s), args.against.name, role_of(reference), len(lost)))
                for row in sorted(lost, key=lambda r: not r.startswith("NOTHING")):
                    print("   " + row)
        return
    for arm in args.arms:
        references = dict(like)
        for n, s in enumerate(read(arm), 1):
            key = role_of(s)
            print("== %s start %d: %s | %d controls | %s" % (arm.parent.name + "/" + arm.name, n, s["ctx"][:200], len(s["presses"]), s["end"] or "NOT ENDED"))
            for e in s["errors"][:5]:
                print("   ERROR " + e)
            for e in s["stuck"]:
                print("   STUCK " + e)
            if args.show:
                for name, press in s["presses"].items():
                    if re.search(args.show, name):
                        print("   %s: %s" % (name, json.dumps(signature(press))))
            reference = references.setdefault(key, s)
            row = {"arm": str(arm), "start": n, "key": key, "controls": len(s["presses"]), "ended": bool(s["end"]), "different": {}, "stuck": s["stuck"]}
            if reference is not s:
                for name, press in s["presses"].items():
                    if name not in reference["presses"]:
                        continue
                    diff = compare(reference["presses"][name], press)
                    acted = [d for d in diff if not d.startswith("light ")]
                    lit = [d for d in diff if d.startswith("light ")]
                    if acted:
                        row["different"][name] = acted
                        print("   differs %s: %s" % (name, "; ".join(acted)[:400]))
                    if lit:
                        row.setdefault("lights", {})[name] = lit
                        if args.lights:
                            print("   lights %s: %s" % (name, "; ".join(lit)[:300]))
                missing = [name for name in reference["presses"] if name not in s["presses"] and len(s["presses"]) >= len(reference["presses"])]
                if missing:
                    print("   not pressed: %s" % ", ".join(missing[:10]))
                both = sum(1 for k in s["presses"] if k in reference["presses"])
                dead_lights = []
                if len(s["presses"]) >= len(reference["presses"]):
                    for light, values in sorted(reference["seen"].items()):
                        gone = values - s["seen"].get(light, set())
                        if gone:
                            dead_lights.append("%s never %s" % (light, "/".join(sorted(map(str, gone)))))
                row["dead_lights"] = dead_lights
                for d in dead_lights:
                    print("   dead light " + d)
                print("   %s: %d of %d controls did something else; %d light values of the first such start never came; %d presses caught a blink otherwise"
                      % (key, len(row["different"]), both, len(dead_lights), len(row.get("lights", {}))))
            astray = []
            for name, press in s["presses"].items():
                m = re.search(r"deck=(\d)", press["at"])
                reached = {int(d) for path in press["state"] for d in re.findall(r"^/Engine/Deck(\d)/", path)} | {int(d) for d in press["moving"]}
                # The speed slider and the knob of a layer also set the other deck while it is empty; Instant Double copies from it.
                # After LAYER the screen shows the other deck: judged against what it shows once the press is over.
                deck = press["shows"] if "after LAYER" in name else m.group(1) if m else ""
                # (An all-in-one has a deck under each hand, its controls are named "Left." and "Right.": no one screen deck to judge by.)
                if deck.isdigit() and reached and int(deck) not in reached and not re.search(r"^(Layer|Left|Right)\.", name):
                    astray.append("%s: screen deck %s, reached %s" % (name, deck, "".join(map(str, sorted(reached)))))
            row["astray"] = astray
            for a in astray:
                print("   astray " + a)
            if args.dead:
                dead = [name for name, press in s["presses"].items() if not press["state"] and not press["moving"]]
                row["dead"] = dead
                print("   nothing happened (%d): %s" % (len(dead), ", ".join(dead)))
            summary.append(row)
    if args.json:
        args.json.write_text(json.dumps(summary, indent=1))


if __name__ == "__main__":
    sys.exit(main())
