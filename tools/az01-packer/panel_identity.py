#!/usr/bin/env python3
"""The answer a board's own panel gives to a MIDI Identity Request, for the sandboxes that stand in for the panel.

  python3 -I panel_identity.py <root of an unpacked system> <board> [Mixer]      prints "F0 7E ... F7"
  python3 -I panel_identity.py <root of an unpacked system> <board> Display      one line for each display in a jog wheel: "<client name>|<port name>|F0 7E ... F7|<USB product number>"

Engine takes a MIDI port for "<board> Controller", loads the board's controller file and lights its panel only when the port
answers as Engine's KnownDevices list says and with the panel firmware the image carries; with another version it quits to update
the panel. Both are in the image. Behind the family code come two bytes, then the version in four: "1.3.0.2" as 01 03 00 02 (rbin
panels), "01.48" digit by digit as 00 01 04 08 (dfu panels: PRIME 4 / 4+ / 2, PRIME GO and the players; the mixer hardware of the
PRIME 4s too, a port of its own that Engine calls "<board> Mixer").
"""
import json
from pathlib import Path
import re
import sys


TWO_WHEELS = {"JC11": "PRIME 4", "JC11S": "PRIME 4", "JC16": "PRIME 2"}  # the names in ALSA of the PRIME 4 are from a real one


def displays(known_devices, board, firmware):
    """The displays of a board's jog wheels, as (client, port, reply, USB product number, by which Engine knows them, too). The byte behind the version says which wheel: 10 left, 30 right."""
    replies = []
    for n in range(8):
        try:
            replies.append(identity(known_devices, board, firmware, "Display", n).split())
        except ValueError:
            break
    if not replies:
        return []
    sides = [("Left ", "10"), ("Right ", "30")] if board in TWO_WHEELS else [("", "01")]
    out = []
    pids = dict(re.findall(r'value="[^"]* (10|30|01)"/>\s*<property name="AssignmentFileName" value="%s Display"/>\s*<property name="UpdateOrder" value="\d+" />\s*<property name="Pid" value="(\w+)"' % board, known_devices))
    for side, number in sides:
        own = [r for r in replies if r[15].upper() == number]
        reply = own[0] if own else replies[0][:15] + [number, "F7"]
        name = "%s %sWheel Display" % (TWO_WHEELS.get(board, board), side)
        out.append((name, name + " MIDI 1", " ".join("00" if b == "??" else b.upper() for b in reply), pids.get(number, "")))
    return out


def identity(known_devices, board, firmware, part="Controller", nth=0):
    for device in re.findall(r"<Device .*?</Device>", known_devices, re.S):
        if '"AssignmentFileName" value="%s %s"' % (board, part) not in device:
            continue
        if nth:
            nth -= 1
            continue
        reply = re.search(r'"DeviceInquiryResponse" value="([^"]+)"', device).group(1).split()
        version = firmware["version"]
        parts = [int(c) for c in version if c.isdigit()] if firmware["type"] in ("dfu", "bin") else [int(n) for n in version.split(".")]
        if len(parts) != 4:
            raise ValueError("panel firmware version %s of %s has not four parts" % (version, board))
        head = ["00" if b == "??" else b.upper() for b in reply[:8]]
        return " ".join(["F0"] + head + ["00", "00"] + ["%02X" % n for n in parts] + (reply[14:] or ["00"]) + ["F7"])
    raise ValueError("no panel of %s in the device list" % board)


def main():
    engine = Path(sys.argv[1]) / "usr/Engine"
    board, part = sys.argv[2], (sys.argv[3:] or ["Controller"])[0]
    known = (engine / "Content/KnownDevices.vfsb").read_bytes().decode("utf-8", "replace")
    paths = [engine / "Firmware" / (b + " " + part) / "firmware.json" for b in ([board, "JC11"] if part == "Mixer" else [board])]  # JC11S has JC11's mixer
    path = next((p for p in paths if p.exists()), paths[0])
    # Without a firmware of its own in the image there is nothing Engine could compare the panel's version with.
    firmware = json.loads(path.read_text()) if path.exists() else {"version": "0.0.0.0", "type": "rbin"}
    if part == "Display":
        for line in displays(known, board, firmware):
            print("|".join(line))
        return
    print(identity(known, board, firmware, part))


if __name__ == "__main__":
    main()
