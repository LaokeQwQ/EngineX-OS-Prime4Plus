#!/usr/bin/env python3
"""Never shipped: what the displays in the jog wheels were sent (CTLSEQ_DISPLAY_LOG of controller-seq-fixture.c), and what stands on them.

  python3 wheel_display.py <wheel-display.bin>      one line for each cover sent and each change of what is shown
"""
import hashlib
import struct
import sys


def messages(data):
    """(display, seconds, message) of a log. A last record that is still being written is left out."""
    at = 0
    while at + 13 <= len(data):
        which, us, n = struct.unpack_from("<BQI", data, at)
        if at + 13 + n > len(data):
            return
        yield which, us / 1e6, data[at + 13:at + 13 + n]
        at += 13 + n


class Wheel:
    """One display. A cover is a row of long messages with nothing between them that starts anew: `same` tells a piece's place in it."""

    def __init__(self):
        self.covers = []  # {at, end, pieces, sha, heads}
        self.art = self.logo = False
        self.index = 0
        self.changes = []

    def take(self, t, m):
        if len(m) > 32:
            head = m[7:16]
            last = self.covers[-1] if self.covers else None
            if not last or t - last["end"] > 1.0 or head in last["heads"]:
                last = {"at": t, "pieces": 0, "bytes": 0, "sum": hashlib.sha1(), "heads": []}
                self.covers.append(last)
            last["end"] = t
            last["pieces"] += 1
            last["bytes"] += len(m)
            last["heads"].append(head)
            last["sum"].update(m)
        elif len(m) == 14 and m[6] == 0x0A:  # which parts are on, and which stored cover
            now = (bool(m[9] & 1), bool(m[9] & 2), m[11])
            if now != (self.art, self.logo, self.index):
                self.art, self.logo, self.index = now
                self.changes.append((t,) + now)

    def cover(self):
        """The number of the cover that is shown (0: none)."""
        return self.index if self.art else 0


def read(path):
    wheels = {}
    with open(path, "rb") as f:
        for which, t, m in messages(f.read()):
            wheels.setdefault(which, Wheel()).take(t, m)
    return wheels


def main():
    lines = []
    for which, w in read(sys.argv[1]).items():
        lines += [(c["at"], which, "cover: %d pieces, %d bytes, %.0f ms, %s, first %s" %
                   (c["pieces"], c["bytes"], (c["end"] - c["at"]) * 1000, c["sum"].hexdigest()[:12], c["heads"][0].hex(" "))) for c in w.covers]
        lines += [(t, which, "shows cover %d%s" % (index if art else 0, ", the logo" if logo else "")) for t, art, logo, index in w.changes]
    for t, which, text in sorted(lines):
        print("%.3f display %d %s" % (t, which + 1, text))


if __name__ == "__main__":
    main()
