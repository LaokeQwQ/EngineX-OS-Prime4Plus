#!/usr/bin/env python3
"""NH10 stock filter regression, with EngineX Sweep FX out of the path.

From the repository root:
  SFX_STOCK=1 SFX_STOCK_KEEP=filter-endstop SFX_NO_DRAW=1 SFX_TAG=-filter-fixed \
  SFX_CASES=endstop SFX_SECONDS=220 SFX_DRIVER=$PWD/tools/az01-packer/filter-endstop-probe.py \
    enginex-run sandbox -- bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> NH10
Omit SFX_STOCK_KEEP and change the tag for the stock comparison.
"""
import importlib.util
from pathlib import Path
import sys
import time

spec = importlib.util.spec_from_file_location("sound_check", Path(__file__).with_name("sound-check-driver.py"))
sc = importlib.util.module_from_spec(spec)
# The primary driver recognizes its own case names before parsing options.
sys.argv[1:] = [arg for arg in sys.argv[1:] if arg != "endstop"]
spec.loader.exec_module(sc)


def case_endstop():
    disabled = Path(sc.a.root, "data/enginex/hook-disable.conf").read_text().splitlines()
    if "sweep-fx" not in disabled:
        raise RuntimeError("this probe requires the stock Sweep FX path (SFX_STOCK=1)")
    sc.raw("filter setup", dict(rate=sc.SR, disabled=disabled))
    knob_path = "Channel1/SweepFx/Value"
    type_path = "Channel1/SweepFx/Type"
    sc.mixer(type_path, sc.SWEEP["filter"], "unnormalized")
    sc.knob(0.5)
    if not sc.plays("Official filter", song="sc-low"):
        return
    sc.setting("pioneerFx=off", 0.8)
    saves = {}
    original_move_samples = sc.move_samples
    for prior in (0.85, 1.0, 0.85, 1.0, 1.0):
        sc.knob(0.5)
        sc.load_song("sc-452")
        sc.go_to(10)
        sc.play_deck(1)
        time.sleep(0.6)
        sc.knob(prior)
        time.sleep(1.5)
        y = sc.left(sc.record(0.6))
        level = sc.dbv(sc.rms(y))
        knob = sc.mixer(knob_path)
        sc.raw("preceding knob", dict(knob=knob, rms_dBFS=level, peak=sc.peak(y)))
        sc.judge("Filter preceding level", abs(knob - prior) <= 0.01 and (level < -100 if prior == 1.0 else level > -80),
                 f"knob {knob:.3f}, {level:.2f} dBFS", "end-stop mutes; 0.85 stays audible")
        sc.knob(0.5)
        sc.play_deck(1, False)
        time.sleep(0.4)
        sc.neutral()
        sc.mixer(type_path, sc.SWEEP["filter"], "unnormalized")
        sc.knob(0.5)
        if not sc.plays("Return after end stop", song="sc-low"):
            return

        def observe(x, marks, style, steps):
            saves[f"take_{len(saves)}"] = x.copy()
            ratio = original_move_samples(x, marks, style, steps)
            lo = max(20, marks[0] - int(0.03 * sc.SR))
            segment = x[lo:marks[0] + int(0.38 * sc.SR)]
            frame = lo + int(sc.np.abs(sc.np.diff(segment)).argmax())
            signal = sc.np.flatnonzero(sc.np.abs(x[frame + 1:]) > 1.0 / 2147483648)
            silent = int(signal[0]) if signal.size else len(x) - frame - 1
            sc.raw("endstop jump", dict(prior=prior, ratio=ratio, silent_samples=silent, frame=frame))
            sc.judge("Filter jump from center", ratio <= 1.5 and silent == 0,
                     f"prior {prior:.2f}: {ratio:.3f} times dry step, {silent} silent samples",
                     "at most 1.5 times dry step and no silent samples")
            return ratio

        sc.move_samples = observe
        try:
            sc.measure_moves(("off",), 1)
        finally:
            sc.move_samples = original_move_samples
    sc.np.savez_compressed(Path(sc.a.out, "filter.npz"), **saves)


sc.case_endstop = case_endstop
sc._mine = ["endstop"]
try:
    sc.run_cases()
finally:
    if not Path(sc.a.out, "filter.npz").is_file():
        raise SystemExit("Filter probe did not finish all five takes")
