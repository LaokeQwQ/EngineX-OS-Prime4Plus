#!/usr/bin/env python3
"""PRIME 4 sandbox regression: Hold Echo returns to dry without changing effect.

SFX_NO_DRAW=1 SFX_DRIVER=$PWD/tools/az01-packer/hold-echo-probe.py \
  enginex-run sandbox -- bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JC11
Set SFX_STOCK=1 to check the official software, or set SFX_TAG for a paired run.
"""
import importlib.util
from pathlib import Path
import time
import urllib.request

spec = importlib.util.spec_from_file_location("sound_check", Path(__file__).with_name("sound-check-driver.py"))
sc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(sc)


def case_holdecho():
    unit = "DJFxUnit1/"

    def select(index):
        raw_index = round(index * 389 / 25)
        sc.mixer(unit + "EffectIndex", raw_index, "unnormalized")
        assert sc.until(lambda: sc.mixer(unit + "EffectIndex", field="unnormalized"),
                        lambda value: value == raw_index, 2) == raw_index

    def active():
        return sc.mixer(unit + "Active", field="state")

    def pedal():
        for velocity in (127, 0):
            with urllib.request.urlopen("http://127.0.0.1:8098/note?ch=6&note=6&vel=%d" % velocity, timeout=5) as reply:
                reply.read()
            time.sleep(0.09)

    if not sc.plays("Beat FX", song="sc-low"):
        raise RuntimeError("no dry test tone")
    sc.mixer("Channel1/FxSlot1", True, "state")
    assert sc.mixer("Channel1/FxSlot1", field="state") and not active()
    dry = sc.left(sc.record(1.0))
    dry_db = sc.dbv(sc.rms(dry))
    audio = {"dry": dry}
    for index, name, mix in ((6, "Hold Echo", 0.9), (1, "Echo Out", 0.9), (6, "Hold Echo", 1.0)):
        select(index)
        assert sc.until(lambda: sc.mixer(unit + "Type", field="string"), lambda value: value == name, 2) == name
        sc.mixer(unit + "Mix", mix)
        time.sleep(0.3)
        pedal()
        assert active(), "panel did not turn Beat FX on"
        time.sleep(2)
        wet = sc.left(sc.record(1.0))
        wet_db = sc.dbv(sc.rms(wet))
        edge = sc.left(sc.record(0.45, during=pedal))
        assert not active(), "panel did not turn Beat FX off"
        # Keep the same effect selected and wet knob unchanged for the whole tail.
        time.sleep(5)
        late = sc.left(sc.record(1.0))
        late_db = sc.dbv(sc.rms(late))
        np = sc.np
        # An off edge should not be an outlier compared with the wet or dry tone's steps.
        step_ratio = float(np.abs(np.diff(edge)).max() / max(np.abs(np.diff(wet)).max(), np.abs(np.diff(dry)).max()))
        label = f"{name} {mix:.0%}"
        audio.update({f"{index}-{mix}-on": wet, f"{index}-{mix}-edge": edge, f"{index}-{mix}-off": late})
        sc.raw(label, dict(dry_dbfs=dry_db, on_dbfs=wet_db, off_dbfs=late_db, step_ratio=step_ratio,
                           sample_rate=sc.SR, active_after_off=active()))
        sc.judge(label + " returns to dry after off", abs(late_db - dry_db) <= 0.5,
                 f"dry {dry_db:.2f} dBFS, after off {late_db:.2f} dBFS ({late_db-dry_db:+.2f} dB)", "within 0.5 dB of dry")
        if index == 6:
            sc.judge(label + " remains audible when on", wet_db > dry_db + 1.0,
                     f"{wet_db - dry_db:+.2f} dB relative to dry", "more than 1 dB above dry")
            sc.judge(label + " has no off transient", step_ratio < 2.5,
                     f"{step_ratio:.2f} times reference step", "less than 2.5 times the wet or dry step")
    sc.np.savez_compressed(Path(sc.a.out, "holdecho.npz"), **audio)
    sc.play_deck(1, False)


if sc.B != "JC11":
    raise SystemExit("The Hold Echo MIDI fixture is for PRIME 4 (JC11)")
sc.case_holdecho = case_holdecho
sc._mine = ["holdecho"]
try:
    sc.run_cases()
finally:
    if not Path(sc.a.out, "holdecho.npz").is_file():
        raise SystemExit("Hold Echo did not produce audio evidence")
