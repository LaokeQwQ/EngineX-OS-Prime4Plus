#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: while no pad mode button has the mode "Custom" (#573), the panel gets and gives what
it did before. Run it once with the checkout to be tested and once with the one before it (SFX_REPO=<checkout>), then compare the two results:

  SFX_PANEL64=1 SFX_TAG=-after SFX_DRIVER=$PWD/tools/az01-packer/custom-pads-off-driver.py bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> NH08
  SFX_REPO=<the checkout before> SFX_TAG=-before ... the same with another <work-dir>
  python3 tools/az01-packer/custom_pads_off_diff.py <other work-dir>/NH08-before/off.txt <work-dir>/NH08-after/off.txt

Every pad mode button and every pad is pressed without and with Shift, in every mode a button brings, and in Beat Jump on a button. A line has the press, the
commands and the states of the deck, the pad's light while it is down, how every light of the panel stands afterwards, and which ones blink."""
import os

HERE = os.path.dirname(os.path.abspath(__file__))
head = open(os.path.join(HERE, "custom-pads-driver.py")).read()
exec(compile(head[:head.index("sys.path.insert(0, os.path.join(HERE")].replace("__file__", repr(os.path.join(HERE, "custom-pads-driver.py"))), "custom-pads-driver.py", "exec"), globals())

lines, down = [], {}


def values(sent):
    got = {}
    for d in sent:
        if d[0] >> 4 == 11 or len(d) > 3 and not (d[6:8] == [3, 0] and d[8] in (4, 5)):
            continue  # a level meter, a jog wheel's display
        k = tuple(d[:11 if d[8:9] == [5] else 10]) if len(d) > 3 else (d[0] & 15, d[1])
        got.setdefault(".".join("%02x" % x for x in k), []).append(tuple(d[len(k):]) if len(d) > 3 else d[2] if d[0] & 0x10 else 0)
    return got


stands = {}


def step(name, act):
    """What the deck was told, how the pad's light was while it was down, how every light stands when all is quiet again, and which ones blink by themselves."""
    told(), down.clear()
    act()
    time.sleep(0.8)  # Engine shows the last loop for a moment before the new one
    for k, v in values(lights.read()).items():
        stands[k] = v[-1]
    commands = sorted(p for p, on in told() if on) + sorted("%s=%d" % (p, standing[p]) for p in standing)
    time.sleep(0.7)
    blinks = values(lights.read())
    for k, v in blinks.items():
        stands[k] = v[-1]
    if set(down.get("keys", ())) & set(blinks):
        down["light"] = "blinks"
    lines.append(json.dumps([name, commands, down.get("light"), {k: v for k, v in sorted(stands.items()) if k not in blinks}, sorted(blinks)]))


def keys(n, shift, ch=None):
    ch = CH if ch is None else ch
    if shift:
        note(SHIFT[0], SHIFT[1], 127), time.sleep(0.05)
    note(ch, n, 127), time.sleep(0.2)
    if n in range(PAD, PAD + 8):
        for k, v in values(lights.read()).items():
            stands[k] = v[-1]
        down["light"] = lights.pad(n - PAD + 1)
        down["keys"] = [".".join("%02x" % x for x in k) for k, d in lights.now.items() if pad_light(n - PAD + 1, d)]
    note(ch, n, 0)
    if shift:
        time.sleep(0.05), note(SHIFT[0], SHIFT[1], 0)


until(lambda: seen[0], bool, 150, 1)
time.sleep(2)
js("dismiss()")
stemmed_deck()
watch()
play(False)  # a deck that stands still flashes nothing by the beat
seek(0.3)
count = js("Config.device.hardwarePadsCount")
for v in (True, False):
    tr("Track/QuickCue1", v), tr("Track/QuickCue2", v)
for slot in ("Default", "BEAT_JUMP"):
    ui("padModeSlot%d=%s" % (len(MODES), slot))
    time.sleep(3)
    for b in range(len(MODES)):
        for again in range(2):
            step("%s button %d.%d" % (slot, b + 1, again), lambda: keys(MODES[b], False))
            for n in range(1, count + 1):
                for shift in (False, True):
                    tr("Track/LoopEnableState") and tr("Track/LoopEnable", True)
                    step("%s button %d.%d %s pad %d%s" % (slot, b + 1, again, tr("Pads/View", field="string"), n, " Shift" if shift else ""), lambda: keys(PAD + n - 1, shift))
    if slot == "Default":
        for b in range(len(MODES)):
            step("Shift button %d" % (b + 1), lambda: keys(MODES[b], True))
with open(a.out + "/off.txt", "w") as f:
    f.write("\n".join(lines) + "\n")
shutil.copy(TRACE, a.out + "/panel.log")
say("PASS" if len(lines) > 100 else "FAIL", "%d presses written down" % len(lines))
sys.exit(0)
