"""Join JP07 QML commands to the first active ALSA write block, before null pacing."""
import math
from pathlib import Path
import re
import statistics
import struct
import sys


def measure(log):
    trace = log.with_name(log.name.replace("engine-", "play-")).with_suffix(".bin")
    blocks = [(us / 1000, a, b) for us, a, b in struct.iter_unpack("<QII", trace.read_bytes()) if us]
    text = log.read_text(errors="replace")
    actions = re.findall(r"LSW ACTION\|(\d+)\|(\d+)\|(\d+)\|(\d+)\|(\d+)\|", text)
    if not actions or len(actions) % 2 or "LSW DONE|PASS" not in text:
        raise ValueError(f"incomplete run: {log}")
    threshold = 214748  # -80 dBFS; ignore dither
    for i, action in enumerate(actions):
        n, deck, start, press, end = map(int, action)
        if n != i or deck != (3 if i % 4 < 2 else 1) or not start <= press <= end:
            raise ValueError(f"wrong route/order: {action}")
        ch = 1 if deck == 1 else 2
        window = [b for b in blocks if start - 100 <= b[0] <= press + 400]
        if not window or window[0][0] > start - 75 or window[-1][0] < press + 375:
            raise ValueError(f"missing audio near {action}")
        if any(not 0 <= y[0] - x[0] <= 25 for x, y in zip(window, window[1:])):
            raise ValueError(f"audio clock gap near {action}")
        if any(b[ch] >= threshold for b in window if b[0] < press):
            raise ValueError(f"target not quiet before {action}")
        if any(b[3-ch] < threshold for b in window):
            raise ValueError(f"other output silent near {action}")
        first = next((b[0] for b in window if b[0] >= press and b[ch] >= threshold), None)
        if first is None:
            raise ValueError(f"no signal after {action}")
        yield ("direct" if i % 2 else "switch", deck, press-start, end-press, first-press, first-start)


def main(root):
    rows = [r for log in sorted(root.glob("engine-pack-*.log")) for r in measure(log)]
    if not rows:
        raise ValueError("no runs")
    print("mode deck n | ms median/p95/max: before Play | Play setter | Play to PCM | total")
    for mode in ("direct", "switch"):
        for deck in (1, 3, None):
            group = [r[2:] for r in rows if r[0] == mode and deck in (r[1], None)]
            if not group:
                continue
            print(mode, deck or "all", len(group), end="")
            for col in zip(*group):
                p95 = sorted(col)[math.ceil(.95 * len(col))-1]
                print(f" | {statistics.median(col):.1f}/{p95:.1f}/{max(col):.1f}", end="")
            print()


if __name__ == "__main__":
    main(Path(sys.argv[1]))
