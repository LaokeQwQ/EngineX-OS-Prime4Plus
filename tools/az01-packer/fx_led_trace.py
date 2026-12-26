#!/usr/bin/env python3
"""Read a controller-seq-fixture.c trace (fx-led-sandbox.sh) and summarise one LED per probe step.

Sandbox tool, never shipped. Each MARK line starts a window that ends at the next MARK. For every window it prints
the LED messages Engine sent to the panel for that LED and the state the LED settled in: "flash" when it keeps
alternating after the step settled, otherwise the value it stays at. With --compare it checks that every window
whose label matches --load (default load<N>-b<brightness>) settles exactly like the window of the "--ref" step (the DJ's
own FX-off press) at the same brightness, and sends that value at most once, as the press does.

  python3 -I fx_led_trace.py trace.log --ch 15 --note 26 [--compare --ref press-off]
  python3 -I fx_led_trace.py trace.log --pads --ch 4 --note 15 --count 8      (pad velocities per window)
  python3 -I fx_led_trace.py trace.log --line-meter      (line-meter-probe.qml: every channel's level meter is sent
                                                          again after its switch went from LINE back to USB)
"""
import argparse
import re
import sys


def parse(path):
    windows, cur = [], None
    for line in open(path, encoding="utf-8", errors="replace"):
        parts = line.split()
        if len(parts) < 2:
            continue
        t, kind = float(parts[0]), parts[1]
        if kind == "MARK":
            cur = {"label": " ".join(parts[2:]), "t": t, "out": []}
            windows.append(cur)
        elif kind == "OUT" and cur is not None:
            data = []
            for p in parts[2:]:
                if len(p) != 2:
                    break
                try:
                    data.append(int(p, 16))
                except ValueError:
                    break
            if "(not panel)" not in line:
                cur["out"].append((t, data))
    return windows


def led_values(window, ch, note):
    vals = []
    for t, d in window["out"]:
        if len(d) == 3 and d[1] == note and d[0] in (0x90 | ch, 0x80 | ch):
            vals.append((t, 0 if d[0] == 0x80 | ch else d[2]))
    return vals


def settle(window, vals, last_before, settle_ms):
    late = [v for t, v in vals if t >= window["t"] + settle_ms]
    if len(set(late)) > 1:
        return "flash"
    if late:
        return str(late[-1])
    return str(vals[-1][1]) if vals else ("unchanged " + str(last_before))


def line_meter(windows, cc=10):
    """The channel meters (CC 10 on MIDI channel 1-4) in the windows usb-<n>: how often sent, and the last value."""
    checked = bad = 0
    for w in windows:
        m = re.match(r"(line|usb)-(\d)$", w["label"])
        if not m:
            continue
        sent = [(t - w["t"], d[2]) for t, d in w["out"] if len(d) == 3 and d[0] == 0xB0 | (int(m.group(2)) - 1) and d[1] == cc]
        print("%-8s meter sent %d times%s" % (w["label"], len(sent), "".join(" %d@%dms" % (v, t) for t, v in sent[:8])))
        if m.group(1) == "usb":
            checked += 1
            bad += len(sent) < 2 or sent[-1][0] < 1500 or sent[-1][1] != 0
    print("LINE METER %s|channels=%d|not sent=%d|" % ("PASS" if checked and not bad else "FAIL", checked, bad))
    return 0 if checked and not bad else 1


def main():
    if "--line-meter" in sys.argv[2:]:
        return line_meter(parse(sys.argv[1]))
    ap = argparse.ArgumentParser()
    ap.add_argument("trace")
    ap.add_argument("--ch", type=int, required=True)
    ap.add_argument("--note", type=int, required=True)
    ap.add_argument("--settle-ms", type=float, default=800.0)
    ap.add_argument("--compare", action="store_true")
    ap.add_argument("--ref", default="press-off")
    ap.add_argument("--load", default=r"load\d+-b", help="regex of the load windows to check")
    ap.add_argument("--pads", action="store_true")
    ap.add_argument("--count", type=int, default=8)
    a = ap.parse_args()
    windows = parse(a.trace)
    if a.pads:
        last = [None] * a.count
        for w in windows:
            for t, d in w["out"]:
                if len(d) == 3 and d[0] in (0x90 | a.ch, 0x80 | a.ch) and a.note <= d[1] < a.note + a.count:
                    last[d[1] - a.note] = 0 if d[0] == 0x80 | a.ch else d[2]
            cells = []
            for v in last:
                cells.append("--" if v is None else "%3d(%d%d%d)" % (v, (v >> 4) & 3, (v >> 2) & 3, v & 3))
            print("%-24s %s" % (w["label"], " ".join(cells)))
        return 0
    last_value, summary = None, []
    for w in windows:
        vals = led_values(w, a.ch, a.note)
        state = settle(w, vals, last_value, a.settle_ms)
        if vals:
            last_value = vals[-1][1]
        summary.append((w, vals, state))
        shown = " ".join(str(v) for _, v in vals[:12]) + (" ..." if len(vals) > 12 else "")
        print("%-28s n=%-3d settled=%-12s %s" % (w["label"], len(vals), state, shown))
    if not a.compare:
        return 0

    def settled_value(state):
        return state.split()[-1]

    def repeats(vals):
        # How often the settled value was sent after the LED stopped changing. A press of the FX button sends it at
        # most once (none when the flash was already at that value); more is a resend the panel did not need.
        if not vals:
            return 0
        v, n = vals[-1][1], 0
        for _, x in reversed(vals):
            if x != v:
                break
            n += 1
        return n

    refs = {}
    for w, vals, state in summary:
        if re.match(re.escape(a.ref) + r"-b\d+$", w["label"]):
            refs[w["label"].split("-b")[-1]] = settled_value(state)
    bad = checked = 0
    for w, vals, state in summary:
        label = w["label"]
        if not re.match(a.load, label):
            continue
        ref = refs.get(label.split("-b")[-1])
        if ref is None:
            continue
        checked += 1
        if settled_value(state) != ref or repeats(vals) > 1:
            bad += 1
            print("MISMATCH %s: settled %s (sent %d times at the end); after the FX button press: settled %s" % (
                label, settled_value(state), repeats(vals), ref))
    print("FXLED TRACE %s|loads=%d|mismatches=%d|reference=%s|" % ("PASS" if checked and not bad else "FAIL", checked, bad,
                                                                   ",".join("b%s:%s" % (k, v) for k, v in sorted(refs.items()))))
    return 0 if checked and not bad else 1


if __name__ == "__main__":
    sys.exit(main())
