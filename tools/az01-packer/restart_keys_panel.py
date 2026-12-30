#!/usr/bin/env python3
"""Every control of a board's panel, read from the board's own controller file, for restart-keys-probe.qml.

  python3 restart_keys_panel.py <board>_Controller_Assignments.qml [--modules <ControlSurfaceModules dir>] [--into <probe.qml>]

Prints one JSON object: "buttons" [channel, note, name], "turns" [kind, channel, cc or [msb, lsb], name], "shift" [channel, note]
and "paths", the state paths that the controller file and the modules it uses name (for all four decks). --into puts the object
in place of @PANEL@ in the probe.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path


class Block:
    def __init__(self, name: str):
        self.name, self.props, self.children = name, {}, []


def parse(text: str) -> Block:
    """A tree of the QML objects: name, simple properties, child objects. Functions and handlers are skipped whole."""
    text = re.sub(r"/\*.*?\*/", "", text, flags=re.S)
    text = re.sub(r"(?m)//.*$", "", text)
    root = Block("")
    stack, buf, i, n = [root], "", 0, len(text)

    def statement(s: str) -> None:
        m = re.match(r"^\s*(?:(?:readonly )?property\s+\S+\s+)?([A-Za-z_][\w.]*)\s*:\s*(.+?)\s*$", s)
        if m:
            stack[-1].props[m.group(1)] = m.group(2)

    while i < n:
        c = text[i]
        if c in "\"'`":
            j = i + 1
            while j < n and text[j] != c:
                j += 2 if text[j] == "\\" else 1
            buf += text[i : j + 1]
            i = j + 1
            continue
        if c == "{":
            head = buf.strip()
            m = re.match(r"^(?:[A-Za-z_][\w.]*\s*:\s*)?([A-Z][\w.]*)$", head)
            if m:
                child = Block(m.group(1))
                stack[-1].children.append(child)
                stack.append(child)
            else:  # a handler, a function or a JavaScript value: skipped
                depth = 1
                i += 1
                while i < n and depth:
                    depth += {"{": 1, "}": -1}.get(text[i], 0)
                    i += 1
                buf = ""
                continue
            buf = ""
        elif c == "}":
            statement(buf)
            buf = ""
            if len(stack) > 1:
                stack.pop()
        elif c in ";\n":
            statement(buf)
            if re.match(r"^\s*[A-Za-z_][\w.]*\s*:\s*[A-Z][\w.]*\s*$", buf) and text[i + 1 :].lstrip().startswith("{"):
                i += 1
                continue
            buf = "" if not text[i + 1 :].lstrip().startswith("{") else buf
        else:
            buf += c
        i += 1
    return root


def number(value: str | None, model: dict) -> int | None:
    if value is None:
        return None
    m = re.match(r"^model(?:Data)?\.(\w+)$", value)
    if m:
        value = model.get(m.group(1))
    return int(value) if value is not None and re.match(r"^\d+$", value) else None


def elements(block: Block) -> list[dict]:
    """The ListElements of a block's ListModel."""
    out = []
    for child in block.children:
        if child.name == "ListModel":
            out += [e.props for e in child.children if e.name == "ListElement"]
    return out


NOTE = re.compile(r"(?:^note$|Note$)")
CC = re.compile(r"(?:^cc$|CC$|^cc[A-Z]\w*$|MSB$|LSB$)")


def panel(root: Block) -> dict:
    top = root.children[0]
    globals_ = next((c for c in top.children if c.name == "GlobalAssignmentConfig"), None)
    global_channel = number(globals_.props.get("midiChannel"), {}) if globals_ else 0
    global_channel = 0 if global_channel is None else global_channel
    buttons, turns, shift, seen = [], [], [], set()

    def button(ch: int, note: int, name: str) -> None:
        if (ch, note) not in seen:
            seen.add((ch, note))
            buttons.append([ch, note, name])

    def walk(block: Block, channel: int, model: dict, place: str) -> None:
        if block.name in ("Repeater", "Instantiator"):
            for n, element in enumerate(elements(block)):
                for child in block.children:
                    if child.name != "ListModel":
                        walk(child, channel, element, place + str(element.get("deckName", n)).strip('"'))
            return
        for child in block.children:  # the deck's channel, for the modules beside its DeckAssignmentConfig
            if child.name == "DeckAssignmentConfig":
                own = number(child.props.get("midiChannel"), model)
                channel = global_channel if own is None else own
        own = number(block.props.get("midiChannel"), model)
        here = channel if own is None else own
        label = (place + "." if place else "") + block.name
        props = block.props
        if block.name == "Shift" and number(props.get("note"), model) is not None:
            shift.append([here, number(props["note"], model)])
        msb_lsb = [(a, b) for a, b in (("ccUpper", "ccLower"), ("platterAbsoluteMSB", "platterAbsoluteLSB"),
                                       ("platterRelativeMSB", "platterRelativeLSB")) if a in props and b in props]
        paired = {k for pair in msb_lsb for k in pair}
        for a, b in msb_lsb:
            turns.append(["wide", here, [number(props[a], model), number(props[b], model)], label + "." + a])
        for key, value in props.items():
            num = number(value, model)
            if num is None or "Led" in key or key in paired:
                continue
            if key == "firstPadNote":
                for pad in range(8):
                    button(here, num + pad, "%s.pad%d" % (label, pad + 1))
            elif NOTE.search(key):
                button(here, num, "%s.%s" % (label, key))
            elif CC.search(key):
                turns.append(["encoder" if key == "turnCC" else "fader", here, num, label + "." + key])
        if block.name != "ListModel":
            for n, element in enumerate(elements(block)):
                num = number(element.get("note"), model)
                if num is not None:
                    button(here, num, "%s.%s" % (label, str(element.get("name", element.get("type", n))).strip('"').replace(" ", "")))
        for child in block.children:
            if child.name != "ListModel":
                walk(child, here, model, place)

    walk(top, global_channel, {}, "")
    return {"buttons": buttons, "turns": turns, "shift": shift}


FOCUS = ["Action", "ShiftAction", "Back", "Forward", "Index", "ShiftIndex", "Increment", "Decrement"]
# What changes by itself while a deck plays or blinks: a press is not judged by it.
CLOCKS = re.compile(r"(SongPosition|ElapsedTime|RemainingTime|TrackPosition|FlashState|FlashStateFast|LedCount|/Meter)")


def paths(texts: list[str]) -> list[str]:
    found: set[str] = set()
    for text in texts:
        for m in re.finditer(r"""["'`](/(?:Client|Engine|GUI|Network|Qml)/[\w/%]*?\w)["'`]""", text):
            p = m.group(1)
            if "%1" in p and "Deck%1" in p:
                found.update(p.replace("%1", str(d)) for d in range(1, 5))
            elif "%" not in p:
                found.add(p)
        for name, prefix in (("activeDeckPath", ""), ("activeDeckTrackPath", "Track/"), ("deckPath", "")):
            suffixes = re.findall(name + r"""\s*\+\s*["'`]([\w/]*\w)["'`]""", text)
            suffixes += re.findall(r"\{(?:deckConfig\.|module\.)?" + name + r"\}/?([\w/]*\w)", text)
            for suffix in suffixes:
                found.update("/Engine/Deck%d/%s%s" % (d, prefix, suffix) for d in range(1, 5))
    found.update("/Qml/ControlFocus/" + f for f in FOCUS)
    for d in range(1, 5):
        found.update("/Engine/Deck%d/%s" % (d, s) for s in (
            "Play", "PlayState", "CueAction", "SyncMode", "RequestMaster", "DeckIsMaster", "TryUnload", "SlipMode",
            "Track/SongLoaded", "Track/KeyLock", "Track/LoopEnableState", "Track/CueLEDState", "Track/LoopIn", "Track/LoopOut",
            "Track/Direction", "Pads/View", "SpeedRange", "Speed", "ExternalScratchWheelTouch", "ExternalScratchWheelScratchEnable", "ExternalPlatterMotorOn",
            "ExternalMixerVolume"))
        found.add("/Client/Librarian/LoadToDeck%d" % d)
        found.update("/Engine/Deck%d/Pads/Pad%d/State" % (d, pad) for pad in range(1, 9))
        found.add("/Client/Preferences/RampDownTime/Deck%d" % d)
    for name in ("", "Left", "Right"):
        found.update("/GUI/Decks/Deck%s/%s" % (name, s) for s in ("ActiveDeck", "Layer"))
        found.add("/Client/Preferences/RampDownTime" + ("/Deck" + name if name else ""))
    return sorted(p for p in found if not CLOCKS.search(p))


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("assignments", type=Path)
    ap.add_argument("--modules", type=Path)
    ap.add_argument("--into", type=Path)
    args = ap.parse_args()
    text = args.assignments.read_text(errors="replace")
    out = panel(parse(text))
    texts = [text]
    if args.modules:
        texts += [p.read_text(errors="replace") for p in sorted(args.modules.rglob("*.qml"))]
    out["paths"] = paths(texts)
    packed = json.dumps(out, separators=(",", ":"))
    if args.into:
        probe = args.into.read_text()
        if "@PANEL@" not in probe:
            sys.exit("no @PANEL@ in %s" % args.into)
        args.into.write_text(probe.replace("@PANEL@", packed))
    print(packed)


if __name__ == "__main__":
    main()
