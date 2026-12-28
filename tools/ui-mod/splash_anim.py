#!/usr/bin/env python3
"""Data-driven 60 fps Qt Quick boot-splash animation generator for EngineX OS.

Supports both:
  - spec_version 3 (live-r3 boot film): Option-2 2D QML prologue (0.0-5.0 s),
    delayed GPU-scaled H.264 3D video slot (5.0-17.5 s synced via --start-delay-ms 5000),
    fast 220 ms EOS cross-fade into the ray-traced live finale (960x600 scaled 4/3 for
    landscape, native 800x1280 for SYSTEM ONE portrait), phase-locked 1.0 s hazard blink
    (first ON at 17.8 s), v2.2 vignette inside the stage (zero double-vignette), lowercase
    "engine x" title fade (17.6-18.6 s), version badge fade (18.2-18.7 s), 350 ms cut when an
    unlock-to-boot deck is unlocked during the film, the stock hand-over held until the finale is in,
    and automatic fallback when intro.mp4 is missing or corrupt.
  - spec_version 2 (legacy v2.1 layered scene, retained for compatibility).

All timeline motion uses flat render-thread *Animator nodes with Easing.Bezier curves
(zero Canvas, zero JS Timer, zero PauseAnimation, zero SequentialAnimation, zero
ShaderEffectSource), so QSGRenderThread advances smoothly at 60 fps while EMain is
blocked compiling Engine's QML tree.
"""
from __future__ import annotations

import json
import math
from pathlib import Path
from typing import Any

HERE = Path(__file__).resolve().parent
DEFAULT_SPLASH_DIR = HERE / "icons" / "splash"
DEFAULT_LANDSCAPE_SPEC = DEFAULT_SPLASH_DIR / "1280x800" / "spec.json"
DEFAULT_PORTRAIT_SPEC = DEFAULT_SPLASH_DIR / "800x1280" / "spec.json"
DEFAULT_VIDEO_SENTINEL_URL = "file:///tmp/enginex-bootvid-surface.png"
# Web Console switch "Start-up film" (#475): libengine-ui-hook.so writes this picture at every Engine start, before the UI
# pack's QML is loaded (bootvid_hook.h BV_FILM_SWITCH_PATH): 1x1 plays the film, 2x1 leaves the still start picture, 1x2: the film
# has been running on the screen since the unit's start (tools/bootvid/start_film.h) and goes on here, 2x2: a first-generation deck, whose film
# can only begin here (scBootAnimFirst).
FILM_SWITCH_URL = "file:///tmp/enginex-boot-film.png"
# Which finale timeline the title, badge and prologue follow: scBootView.finalePath, chosen once (1 film as soon as
# the video texture is ready, 2 no film only when it definitely failed to load, nothing while it is still loading)
# and changed at most once more, to 3, when Engine is ready before the film ended.
# Each gate depends on nothing else, because a finished Animation whose running binding is re-evaluated to true
# starts again from `from`. (5.4.0.4 real-Engine captures: gating on vidReady/vidUnlocked restarted the title and
# badge from 0 when the film ended (vidDone clears the video source) and again when Engine became ready, and put
# the prologue's aerial back over the finale.)
NORMAL_PATH = "scBootView.animActive && scBootView.finalePath === 1"
FALLBACK_PATH = "scBootView.animActive && scBootView.finalePath === 2"
UNLOCK_PATH = "scBootView.animActive && scBootView.finalePath === 3"
# Engine's splashScreenController.viewModel.isUnlocked is the unlock-to-boot state (stock main.qml arms its timers only
# when Config.device.unlockToBoot), not "Engine is ready": on every deck without unlock-to-boot it is true from the start,
# so it is already true when EmbeddedMain creates the splash and this view. 5.4.0.4 cut to the finale on it at creation,
# and no deck ever showed the film (real Engine, JP07, 2026-12-19). vidUnlocked is therefore "unlocked since the view was
# created": scLockedAtStart is taken once in Component.onCompleted, and only an unlock-to-boot deck unlocked while the
# film plays takes path 3.
UNLOCKED_SINCE_START = "scLockedAtStart && PlanckGUI.views.splashScreenController.viewModel.isUnlocked"
LOCKED_AT_START = "scLockedAtStart = !PlanckGUI.views.splashScreenController.viewModel.isUnlocked"
FINALE_PATH_QML = [
    "property int finalePath: 0",
    "function scPickFinalePath() { if (!animActive) return; if (vidUnlocked && !vidEndedNormally) { finalePath = 3; return } if (finalePath !== 0) return; if (vidReady) finalePath = 1; else if (vidFailed) finalePath = 2 }",
    "property bool scLockedAtStart: false",
    "onAnimActiveChanged: scPickFinalePath()",
    "onVidUnlockedChanged: scPickFinalePath()",
    "onVidReadyChanged: scPickFinalePath()",
    "onVidFailedChanged: scPickFinalePath()",
    "Component.onCompleted: { " + LOCKED_AT_START + "; scPickFinalePath() }",
]
# Nothing here keeps the DJ waiting: how the splash goes, whatever plays in it, is in build_packs.py (SPLASH_GOES).
DEFAULT_VIDEO_START_DELAY_MS = 5000
DEFAULT_VIDEO_DURATION_MS = 12517
DEFAULT_VIDEO_EOS_FADE_MS = 220
DEFAULT_VIDEO_EARLY_CUT_MS = 350
DEFAULT_VIDEO_HANDOVER_MS = 1500

# Normalized cubic Bezier control points (p1x, p1y, p2x, p2y) on [0, 1]^2.
_BEZIER_EASINGS: dict[str, tuple[float, float, float, float]] = {
    "Linear": (1.0 / 3.0, 1.0 / 3.0, 2.0 / 3.0, 2.0 / 3.0),
    "Smoothstep": (1.0 / 3.0, 0.0, 2.0 / 3.0, 1.0),
    "InQuad": (1.0 / 3.0, 0.0, 2.0 / 3.0, 1.0 / 3.0),
    "OutQuad": (1.0 / 3.0, 2.0 / 3.0, 2.0 / 3.0, 1.0),
    "InOutQuad": (0.45, 0.0, 0.55, 1.0),
    "InCubic": (1.0 / 3.0, 0.0, 2.0 / 3.0, 0.0),
    "OutCubic": (1.0 / 3.0, 1.0, 2.0 / 3.0, 1.0),
    "InOutCubic": (0.65, 0.0, 0.35, 1.0),
    "InSine": (0.47, 0.0, 0.745, 0.715),
    "OutSine": (0.39, 0.575, 0.565, 1.0),
    "InOutSine": (0.37, 0.0, 0.63, 1.0),
    "OutBack": (0.34, 1.56, 0.64, 1.0),
}

_CYCLE_EPS: dict[str, float] = {
    "OpacityAnimator": 0.001,
    "ScaleAnimator": 0.001,
    "XAnimator": 0.01,
    "YAnimator": 0.01,
    "RotationAnimator": 0.01,
}


def _num(val: Any, name: str) -> float:
    if isinstance(val, bool) or not isinstance(val, (int, float)) or not math.isfinite(val):
        raise ValueError(f"splash_anim: {name} must be a finite number, got {val!r}")
    return float(val)


def _fmt(val: float) -> str:
    if abs(val - round(val)) < 1e-6:
        return str(int(round(val)))
    return f"{val:.3f}".rstrip("0").rstrip(".")


def _fmt_curve(val: float) -> str:
    if abs(val) < 1e-7:
        return "0"
    if abs(val - 1.0) < 1e-7:
        return "1"
    s = f"{val:.6f}".rstrip("0").rstrip(".")
    return "0" if s in ("", "-0") else s


def _qstr(val: str) -> str:
    return json.dumps(val, ensure_ascii=False)


def _check_rel_asset(asset_dir: Path, rel: str, allow_parent: bool = False) -> None:
    if "\\" in rel:
        raise ValueError(f"splash_anim: unsafe asset filename {rel!r}")
    if allow_parent and rel.startswith("../") and "/" not in rel[3:]:
        target = (asset_dir / rel).resolve()
        if not target.is_file():
            raise ValueError(f"splash_anim: missing shared asset {target}")
        return
    if "/" in rel or ".." in rel:
        raise ValueError(f"splash_anim: unsafe asset filename {rel!r}")
    if not (asset_dir / rel).is_file():
        raise ValueError(f"splash_anim: missing asset {asset_dir / rel}")


def _resolve_url(base_dir: str, rel: str) -> str:
    if rel.startswith("../"):
        parent = base_dir.rstrip("/").rsplit("/", 1)[0] + "/"
        return parent + rel[3:]
    return base_dir + rel


def load_spec(spec_path: Path | None = None, verify_assets: bool = True) -> dict[str, Any]:
    path = spec_path or DEFAULT_LANDSCAPE_SPEC
    data = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(data, dict):
        raise ValueError(f"splash_anim: {path} must be a JSON object")
    stage = data.get("stage") or {}
    sw = _num(stage.get("width", 0), "stage.width")
    sh = _num(stage.get("height", 0), "stage.height")
    if sw <= 0 or sh <= 0:
        raise ValueError(f"splash_anim: invalid stage size {sw}x{sh} in {path}")
    asset_dir = path.parent

    if data.get("spec_version") == 3:
        pro = data.get("prologue") or {}
        fin = data.get("finale") or {}
        if not isinstance(pro, dict) or not isinstance(fin, dict):
            raise ValueError(f"splash_anim: {path} spec_version 3 requires prologue and finale objects")
        if verify_assets:
            for key in ("stock_image", "logo_image"):
                _check_rel_asset(asset_dir, str(pro[key]))
            _check_rel_asset(asset_dir, str(pro["x_stroke_a"]["image"]))
            _check_rel_asset(asset_dir, str(pro["x_stroke_b"]["image"]))
            _check_rel_asset(asset_dir, str(pro["slide"]["image"]))
            vt = pro["version_transition"]
            if vt["mode"] == "landscape_slide":
                _check_rel_asset(asset_dir, str(vt["stock_image"]))
                _check_rel_asset(asset_dir, str(vt["new_image"]))
            else:
                _check_rel_asset(asset_dir, str(vt["image"]))
            _check_rel_asset(asset_dir, str(pro["fly"]["start_image"]))
            _check_rel_asset(asset_dir, str(pro["fly"]["end_image"]))
            _check_rel_asset(asset_dir, str(pro["mark"]["image"]))
            _check_rel_asset(asset_dir, str(pro["mark"]["image_x"]))
            _check_rel_asset(asset_dir, str(pro["zoom"]["field_image"]))
            _check_rel_asset(asset_dir, str(pro["zoom"]["iris_image"]))
            _check_rel_asset(asset_dir, str(pro["zoom"]["end_still_image"]))
            _check_rel_asset(asset_dir, str(fin["background"]))
            _check_rel_asset(asset_dir, str(fin["car_off"]["image"]))
            _check_rel_asset(asset_dir, str(fin["car_on"]["image"]))
            _check_rel_asset(asset_dir, str(fin["vignette"]))
            _check_rel_asset(asset_dir, str(fin["title"]["image"]), allow_parent=True)
            for lyr in fin.get("ambient") or []:
                _check_rel_asset(asset_dir, str(lyr["image"]))
        return data

    layers = data.get("layers")
    if not isinstance(layers, list) or not layers:
        raise ValueError(f"splash_anim: {path} must define non-empty layers[]")
    if verify_assets:
        for lyr in layers:
            if lyr.get("type") == "external":
                continue
            _check_rel_asset(asset_dir, str(lyr["image"]))
            for ch in lyr.get("children") or []:
                _check_rel_asset(asset_dir, str(ch["image"]))
    return data


# ------------------------------------------------ Bezier curve helpers

# Segment representation: (t0, v0, c1t, c1v, c2t, c2v, t1, v1) in raw (time_s, value) units.
Seg = tuple[float, float, float, float, float, float, float, float]


def _make_seg(t0: float, v0: float, t1: float, v1: float, ease: Any) -> Seg:
    dt = t1 - t0
    dv = v1 - v0
    if abs(dv) < 1e-9:
        p1x, p1y, p2x, p2y = _BEZIER_EASINGS["Linear"]
    elif isinstance(ease, (list, tuple)) and len(ease) == 4:
        p1x = max(0.0, min(1.0, float(ease[0])))
        p1y = float(ease[1])
        p2x = max(0.0, min(1.0, float(ease[2])))
        p2y = float(ease[3])
    else:
        ek = str(ease or "Linear")
        if ek not in _BEZIER_EASINGS:
            raise ValueError(f"splash_anim: unsupported easing {ek!r}")
        p1x, p1y, p2x, p2y = _BEZIER_EASINGS[ek]
    return (t0, v0, t0 + dt * p1x, v0 + dv * p1y, t0 + dt * p2x, v0 + dv * p2y, t1, v1)


def _solve_cubic_u(x0: float, c1x: float, c2x: float, x1: float, target_x: float) -> float:
    lo, hi = 0.0, 1.0
    for _ in range(48):
        u = 0.5 * (lo + hi)
        om = 1.0 - u
        x = om * om * om * x0 + 3.0 * om * om * u * c1x + 3.0 * om * u * u * c2x + u * u * u * x1
        if x < target_x:
            lo = u
        else:
            hi = u
    return 0.5 * (lo + hi)


def _split_seg(seg: Seg, t_cut: float) -> tuple[Seg, Seg]:
    """Exact de Casteljau subdivision of cubic Bezier segment at time t_cut."""
    x0, y0, x1, y1, x2, y2, x3, y3 = seg
    u = _solve_cubic_u(x0, x1, x2, x3, t_cut)
    om = 1.0 - u
    x01, y01 = om * x0 + u * x1, om * y0 + u * y1
    x12, y12 = om * x1 + u * x2, om * y1 + u * y2
    x23, y23 = om * x2 + u * x3, om * y2 + u * y3
    x012, y012 = om * x01 + u * x12, om * y01 + u * y12
    x123, y123 = om * x12 + u * x23, om * y12 + u * y23
    xm, ym = om * x012 + u * x123, om * y012 + u * y123
    left = (x0, y0, x01, y01, x012, y012, t_cut, ym)
    right = (t_cut, ym, x123, y123, x23, y23, x3, y3)
    return left, right


def _keys_to_segs(keys: list[dict[str, Any]], total_s: float) -> list[Seg]:
    pts = [(_num(k["t"], "key.t"), _num(k["v"], "key.v"), k.get("ease", "Linear")) for k in keys]
    if not pts:
        return []
    segs: list[Seg] = []
    if pts[0][0] > 1e-6:
        segs.append(_make_seg(0.0, pts[0][1], pts[0][0], pts[0][1], "Linear"))
    for i in range(len(pts) - 1):
        t0, v0, _ = pts[i]
        t1, v1, ease = pts[i + 1]
        if t1 > t0 + 1e-6:
            segs.append(_make_seg(t0, v0, t1, v1, ease))
    if pts[-1][0] < total_s - 1e-6:
        segs.append(_make_seg(pts[-1][0], pts[-1][1], total_s, pts[-1][1], "Linear"))
    return segs


def _phase_shift_segs(segs: list[Seg], period: float, start_s: float) -> list[Seg]:
    """Cyclically shift a [0, period] curve so local t=0 lands at global time start_s."""
    phase = start_s % period
    if phase < 1e-6 or abs(phase - period) < 1e-6:
        return segs
    cut = period - phase
    before: list[Seg] = []
    after: list[Seg] = []
    for seg in segs:
        t0, _, _, _, _, _, t1, _ = seg
        if t1 <= cut + 1e-6:
            before.append(seg)
        elif t0 >= cut - 1e-6:
            after.append(seg)
        else:
            l_seg, r_seg = _split_seg(seg, cut)
            before.append(l_seg)
            after.append(r_seg)

    def _shift(s: Seg, dt: float) -> Seg:
        t0, v0, c1t, c1v, c2t, c2v, t1, v1 = s
        return (t0 + dt, v0, c1t + dt, c1v, c2t + dt, c2v, t1 + dt, v1)

    out: list[Seg] = [_shift(s, -cut) for s in after]
    b_shifted = [_shift(s, phase) for s in before]

    if out and b_shifted:
        v_end_1 = out[-1][7]
        v_start_2 = b_shifted[0][1]
        if abs(v_end_1 - v_start_2) > 1e-6:
            eps = min(0.001, 0.25 * (out[-1][6] - out[-1][0]), 0.25 * (b_shifted[0][6] - b_shifted[0][0]))
            if eps > 1e-6:
                l_part, _ = _split_seg(out[-1], phase - eps)
                _, r_part = _split_seg(b_shifted[0], phase + eps)
                out[-1] = l_part
                out.append(_make_seg(phase - eps, l_part[7], phase + eps, r_part[1], "Linear"))
                b_shifted[0] = r_part
    out.extend(b_shifted)
    return out


def _emit_segs_animator(
    target_id: str,
    animator: str,
    segs: list[Seg],
    total_s: float,
    loops: bool = False,
    indent: str = "\t\t\t\t\t\t",
    running_expr: str = "scBootView.animActive",
    anim_id: str | None = None,
    on_finished: str | None = None,
    from_current: bool = False,
) -> list[str]:
    if not segs or total_s <= 0:
        return []
    all_v = [s[1] for s in segs] + [s[3] for s in segs] + [s[5] for s in segs] + [s[7] for s in segs]
    if max(all_v) - min(all_v) < 1e-6:
        return []

    dur_ms = max(1, int(round(total_s * 1000.0)))
    v0 = segs[0][1]
    v_end = segs[-1][7]
    if abs(v_end - v0) > 1e-6:
        to_val = v_end
        span = v_end - v0
    else:
        eps = _CYCLE_EPS.get(animator, 0.001)
        peak = max(all_v, key=lambda v: abs(v - v0))
        if peak < v0:
            eps = -eps
        to_val = v0 + eps
        span = eps

    nums: list[str] = []
    for i, (t0, sv0, c1t, c1v, c2t, c2v, t1, sv1) in enumerate(segs):
        x1 = max(0.0, min(1.0, c1t / total_s))
        x2 = max(0.0, min(1.0, c2t / total_s))
        xe = 1.0 if i == len(segs) - 1 else max(0.0, min(1.0, t1 / total_s))
        y1 = (c1v - v0) / span
        y2 = (c2v - v0) / span
        ye = 1.0 if i == len(segs) - 1 else (sv1 - v0) / span
        nums.extend((
            _fmt_curve(x1), _fmt_curve(y1),
            _fmt_curve(x2), _fmt_curve(y2),
            _fmt_curve(xe), _fmt_curve(ye),
        ))

    loop_prop = "; loops: Animation.Infinite" if loops else ""
    out = [f"{indent}{animator} {{"]
    if anim_id:
        out.append(f"{indent}\tid: {anim_id}")
    # from_current: no `from`, so the animator starts at the target's current value (the curve's shape is kept).
    from_prop = "" if from_current else f"from: {_fmt(v0)}; "
    out.append(
        f"{indent}\ttarget: {target_id}; {from_prop}to: {_fmt(to_val)}; "
        f"duration: {dur_ms}; running: {running_expr}{loop_prop}"
    )
    out.append(f"{indent}\teasing.type: Easing.Bezier; easing.bezierCurve: [{', '.join(nums)}]")
    if on_finished:
        out.append(f"{indent}\tonFinished: {on_finished}")
    out.append(f"{indent}}}")
    return out


def _emit_gate_opacity(
    gate_id: str,
    start_s: float,
    fade_s: float = 0.03,
    indent: str = "\t\t\t\t\t\t",
    running_expr: str = "scBootView.animActive",
) -> list[str]:
    """Start at 0.001 on Frame 0 (uploads texture before EMain blocks), drop to 0.0 on
    Frame 1 (culled by QSGBatchRenderer), then open cleanly at start_s."""
    t_cull = min(0.016, start_s * 0.25)
    t_open = max(t_cull + 0.002, start_s)
    t_end = t_open + max(0.016, fade_s)
    segs = [
        _make_seg(0.0, 0.001, t_cull, 0.0, "Linear"),
        _make_seg(t_cull, 0.0, t_open, 0.0, "Linear"),
        _make_seg(t_open, 0.0, t_end, 1.0, "OutQuad"),
    ]
    return _emit_segs_animator(gate_id, "OpacityAnimator", segs, total_s=t_end, loops=False, indent=indent, running_expr=running_expr)


def _emit_delayed_move(
    target_id: str,
    animator: str,
    from_s: float,
    to_s: float,
    v_from: float,
    v_to: float,
    ease: Any,
    indent: str = "\t\t\t\t\t\t",
    running_expr: str = "scBootView.animActive",
    anim_id: str | None = None,
    on_finished: str | None = None,
) -> list[str]:
    segs: list[Seg] = []
    if from_s > 1e-6:
        segs.append(_make_seg(0.0, v_from, from_s, v_from, "Linear"))
    segs.append(_make_seg(from_s, v_from, to_s, v_to, ease))
    return _emit_segs_animator(
        target_id, animator, segs, total_s=to_s, loops=False, indent=indent,
        running_expr=running_expr, anim_id=anim_id, on_finished=on_finished,
    )


def _emit_delayed_fade_in(
    target_id: str,
    from_s: float,
    to_s: float,
    v_to: float = 1.0,
    ease: Any = "Smoothstep",
    preupload: bool = True,
    indent: str = "\t\t\t\t\t\t",
    running_expr: str = "scBootView.animActive",
    anim_id: str | None = None,
    on_finished: str | None = None,
    from_current: bool = False,
) -> list[str]:
    segs: list[Seg] = []
    if preupload and from_s > 0.02:
        t_cull = 0.016
        segs.append(_make_seg(0.0, 0.001, t_cull, 0.0, "Linear"))
        segs.append(_make_seg(t_cull, 0.0, from_s, 0.0, "Linear"))
    elif from_s > 1e-6:
        segs.append(_make_seg(0.0, 0.0, from_s, 0.0, "Linear"))
    segs.append(_make_seg(from_s, 0.0, to_s, v_to, ease))
    return _emit_segs_animator(
        target_id, "OpacityAnimator", segs, total_s=to_s, loops=False, indent=indent,
        running_expr=running_expr, anim_id=anim_id, on_finished=on_finished, from_current=from_current,
    )


def _emit_delayed_fade_out(
    target_id: str,
    from_s: float,
    to_s: float,
    ease: Any = "Smoothstep",
    indent: str = "\t\t\t\t\t\t",
    running_expr: str = "scBootView.animActive",
    anim_id: str | None = None,
    on_finished: str | None = None,
) -> list[str]:
    segs: list[Seg] = []
    if from_s > 1e-6:
        segs.append(_make_seg(0.0, 1.0, from_s, 1.0, "Linear"))
    segs.append(_make_seg(from_s, 1.0, to_s, 0.0, ease))
    return _emit_segs_animator(
        target_id, "OpacityAnimator", segs, total_s=to_s, loops=False, indent=indent,
        running_expr=running_expr, anim_id=anim_id, on_finished=on_finished,
    )


def _emit_layer_anims(
    target_id: str,
    item: dict[str, Any],
    indent: str = "\t\t\t\t\t\t",
) -> tuple[list[str], float, float, float, float]:
    """Emit all property animators for one v2/ambient layer and return initial (x, y, scale, opacity)."""
    loop = item.get("loop")
    loop_start = _num(loop["start"], f"{target_id}.loop.start") if loop else 0.0
    loop_period = _num(loop["period"], f"{target_id}.loop.period") if loop else None

    def _init_val(prop: str, default: float) -> float:
        raw = item.get(prop)
        if isinstance(raw, list) and raw:
            return _num(raw[0]["v"], f"{target_id}.{prop}[0].v")
        if raw is not None:
            return _num(raw, f"{target_id}.{prop}")
        return default

    init_x = _init_val("x_keys", _num(item.get("x", 0.0), f"{target_id}.x"))
    init_y = _init_val("y_keys", _num(item.get("y", 0.0), f"{target_id}.y"))
    init_sc = _init_val("scale", 1.0)
    init_op = _init_val("opacity", 1.0)

    anims: list[str] = []
    for prop, anim_type in (
        ("x_keys", "XAnimator"),
        ("y_keys", "YAnimator"),
        ("scale", "ScaleAnimator"),
        ("opacity", "OpacityAnimator"),
    ):
        raw = item.get(prop)
        if not isinstance(raw, list) or len(raw) < 2:
            continue
        if loop_period is not None:
            segs = _keys_to_segs(raw, loop_period)
            segs = _phase_shift_segs(segs, loop_period, loop_start)
            anims.extend(_emit_segs_animator(target_id, anim_type, segs, total_s=loop_period, loops=True, indent=indent))
            if prop == "x_keys":
                init_x = segs[0][1]
            elif prop == "y_keys":
                init_y = segs[0][1]
            elif prop == "scale":
                init_sc = segs[0][1]
            elif prop == "opacity":
                init_op = segs[0][1]
        else:
            total_s = _num(raw[-1]["t"], f"{target_id}.{prop}[-1].t")
            segs = _keys_to_segs(raw, total_s)
            if prop == "opacity" and segs and segs[0][1] <= 0.0:
                t_cull = min(0.016, segs[0][6] * 0.25) if segs[0][6] > 0.002 else 0.001
                if segs[0][6] > t_cull + 1e-5:
                    _, rest = _split_seg(segs[0], t_cull)
                    segs = [_make_seg(0.0, 0.001, t_cull, 0.0, "Linear"), rest] + segs[1:]
                init_op = 0.001
            anims.extend(_emit_segs_animator(target_id, anim_type, segs, total_s=total_s, loops=False, indent=indent))

    if isinstance(item.get("opacity"), list) and init_op < 0.001:
        init_op = 0.001

    return anims, init_x, init_y, init_sc, init_op


# ------------------------------------------------ spec_version 3 (live-r3 film)

def _emit_v3_scene_component(
    comp_id: str,
    spec: dict[str, Any],
    base_dir: str,
    version_url: str | None = None,
    shader_url: str | None = None,
    sentinel_url: str = DEFAULT_VIDEO_SENTINEL_URL,
) -> list[str]:
    """Emit the complete spec_version 3 boot film scene:
      - scFinale (z: 0): ray-traced background-with-car-shadow + ambient gusts/cloud +
        car-hazard-off + phase-locked 1.0 s car-hazard-on (first ON at 17.8 s) + v2.2 vignette.
      - scPrologue (z: 20): live-r3 2D Animator-only prologue (0.0-5.0 s) matching stock splash
        on Frame 0 (RMZ2-rebased on SYSTEM ONE) and video Frame 0 (end_still + vignette) at 5.0 s.
      - scBootVidReveal / scBootVid (z: 50): delayed GPU-scaled YUV ShaderEffect (binds Frame 0 at
        t=0 so enginex-bootvid --start-delay-ms 5000 stays in lockstep, reveals at 5.000 s, plays
        751 frames to 17.500 s, fast 220 ms EOS cross-fade finishing before 17.8 s hazard blink,
        350 ms cut on an unlock during the film, automatic prologue->finale fallback if video absent).
      - scBootTitle (z: 60): lowercase "engine x" in official boot lettering (17.6-18.6 s OutCubic).
      - scBootVersion (z: 65): version digits badge (18.2-18.7 s).
    """
    stage = spec["stage"]
    sw = _num(stage["width"], "stage.width")
    sh = _num(stage["height"], "stage.height")
    backdrop = _qstr(str(stage.get("background", "#0a0a0a")))
    vcfg = spec.get("video") or {}
    delay_ms = int(round(_num(vcfg.get("start_delay_ms", DEFAULT_VIDEO_START_DELAY_MS), "video.start_delay_ms")))
    vid_dur_ms = int(round(_num(vcfg.get("duration_ms", DEFAULT_VIDEO_DURATION_MS), "video.duration_ms")))
    eos_fade_ms = int(round(_num(vcfg.get("eos_fade_ms", DEFAULT_VIDEO_EOS_FADE_MS), "video.eos_fade_ms")))
    early_cut_ms = int(round(_num(vcfg.get("early_cut_ms", DEFAULT_VIDEO_EARLY_CUT_MS), "video.early_cut_ms")))
    fb_fade_ms = int(round(_num(vcfg.get("fallback_fade_ms", 350), "video.fallback_fade_ms")))
    delay_s = delay_ms / 1000.0
    vid_end_s = (delay_ms + vid_dur_ms) / 1000.0
    vid_eos_end_s = (delay_ms + vid_dur_ms + eos_fade_ms) / 1000.0
    include_video = bool(shader_url)

    pro = spec["prologue"]
    fin = spec["finale"]
    bg_hex = _qstr(str(pro["bg"]))

    ind = "\t\t\t\t\t\t"
    anims: list[str] = []

    # ---- Build Finale nodes (inside scFinale, z: 0)
    fin_bg_url = _qstr(_resolve_url(base_dir, str(fin["background"])))
    fin_vig_url = _qstr(_resolve_url(base_dir, str(fin["vignette"])))
    car_off = fin["car_off"]
    car_on = fin["car_on"]
    car_off_url = _qstr(_resolve_url(base_dir, str(car_off["image"])))
    car_on_url = _qstr(_resolve_url(base_dir, str(car_on["image"])))

    # Ambient gust_1..3 and cloud_shadow (start gently at 18.0 s, zero effect on Frame 750)
    ambient_nodes: list[str] = []
    for a_idx, lyr in enumerate(fin.get("ambient") or []):
        aid = f"scAmb_{a_idx}"
        gid = f"scAmbGate_{a_idx}"
        a_url = _qstr(_resolve_url(base_dir, str(lyr["image"])))
        aw = _num(lyr["w"], f"{aid}.w")
        ah = _num(lyr["h"], f"{aid}.h")
        a_anims, ax, ay, asc, aop = _emit_layer_anims(aid, lyr, indent=ind)
        anims.extend(a_anims)
        gate_s = _num(lyr.get("loop", {}).get("start", 18.0), f"{aid}.loop.start")
        anims.extend(_emit_gate_opacity(gid, gate_s, fade_s=0.4, indent=ind))
        ambient_nodes.extend([
            f"{ind}\tItem {{",
            f"{ind}\t\tid: {gid}; opacity: 0.001",
            f"{ind}\t\tImage {{",
            f"{ind}\t\t\tid: {aid}; source: {a_url}",
            f"{ind}\t\t\tx: {_fmt(ax)}; y: {_fmt(ay)}; width: {_fmt(aw)}; height: {_fmt(ah)}",
            f"{ind}\t\t\tscale: {_fmt(asc)}; opacity: {_fmt(aop)}",
            f"{ind}\t\t\tcache: false; asynchronous: false; smooth: true",
            f"{ind}\t\t}}",
            f"{ind}\t}}",
        ])

    # Phase-locked 1.0 s hazard blink (0.5 s ON / 0.5 s OFF, OFF at 17.5 s, first ON at 17.8 s)
    h_period = _num(car_on.get("blink_period_s", 1.0), "car_on.blink_period_s")
    h_first_on = _num(car_on.get("first_on_s", 17.8), "car_on.first_on_s")
    h_on_dur = _num(car_on.get("on_duration_s", 0.5), "car_on.on_duration_s")
    h_keys = [
        {"t": 0.0, "v": 1.0, "ease": "Linear"},
        {"t": max(0.02, h_on_dur - 0.016), "v": 1.0, "ease": "Linear"},
        {"t": h_on_dur, "v": 0.0, "ease": "Linear"},
        {"t": max(h_on_dur + 0.02, h_period - 0.016), "v": 0.0, "ease": "Linear"},
        {"t": h_period, "v": 1.0, "ease": "Linear"},
    ]
    h_segs = _phase_shift_segs(_keys_to_segs(h_keys, h_period), h_period, h_first_on)
    h_init_op = h_segs[0][1]
    anims.extend(_emit_segs_animator("scCarHazardOn", "OpacityAnimator", h_segs, total_s=h_period, loops=True, indent=ind))

    # ---- Build Prologue nodes (inside scPrologue, z: 20)
    pro_stock_url = _qstr(_resolve_url(base_dir, str(pro["stock_image"])))
    pro_logo_url = _qstr(_resolve_url(base_dir, str(pro["logo_image"])))
    logo_start_s = _num(pro["logo_start_s"], "prologue.logo_start_s")
    # logo_start_s 0 (5.4.0.4): the animation opens on the EngineX lockup (1c), the same picture as the
    # firmware splash and Engine's SplashScreen.png, and holds it until 1d; the stock -> x -> slide
    # stack (1a/1b) is not shown and gets no animators.
    open_on_logo = logo_start_s <= 0.0
    pre_anims_at = len(anims)

    # 1a/1b/1c: stock -> x-strokes -> dj_cover -> slide + version update -> logo
    dj_box = pro["dj_cover"]["box"]
    dj_a = pro["dj_cover"]["anim"]
    anims.extend(_emit_delayed_fade_in(
        "scProDjCover", dj_a["from_s"], dj_a["to_s"], 1.0, dj_a["bezier"], preupload=False, indent=ind,
    ))

    sl = pro["slide"]
    sl_box = sl["box"]
    sl_a = sl["anim"]
    sl_url = _qstr(_resolve_url(base_dir, str(sl["image"])))
    anims.extend(_emit_delayed_move(
        "scProSlideGroup", "XAnimator", sl_a["from_s"], sl_a["to_s"],
        0.0, sl_a["to_value"], sl_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_fade_in(
        "scProSlideMask", max(0.02, sl_a["from_s"] - 0.016), sl_a["from_s"], 1.0, "Linear", preupload=False, indent=ind,
    ))
    anims.extend(_emit_delayed_fade_in(
        "scProSlideImg", max(0.02, sl_a["from_s"] - 0.016), sl_a["from_s"], 1.0, "Linear", preupload=True, indent=ind,
    ))

    xa = pro["x_stroke_a"]
    xb = pro["x_stroke_b"]
    xa_box, xb_box = xa["box"], xb["box"]
    xa_rev, xb_rev = xa["reveal"], xb["reveal"]
    xa_url = _qstr(_resolve_url(base_dir, str(xa["image"])))
    xb_url = _qstr(_resolve_url(base_dir, str(xb["image"])))
    anims.extend(_emit_delayed_fade_in(
        "scProXaBox", max(0.02, xa_rev["from_s"] - 0.016), xa_rev["from_s"], 1.0, "Linear", preupload=True, indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProXaCover", "YAnimator", xa_rev["from_s"], xa_rev["to_s"],
        0.0, xa_rev["to_value"], xa_rev["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_fade_in(
        "scProXbBox", max(0.02, xb_rev["from_s"] - 0.016), xb_rev["from_s"], 1.0, "Linear", preupload=True, indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProXbCover", "YAnimator", xb_rev["from_s"], xb_rev["to_s"],
        0.0, xb_rev["to_value"], xb_rev["bezier"], indent=ind,
    ))

    # Version transition (1.35-1.85 s)
    vt = pro["version_transition"]
    ver_trans_nodes: list[str] = []
    if vt["mode"] == "landscape_slide":
        vb = vt["box"]
        vs_url = _qstr(_resolve_url(base_dir, str(vt["stock_image"])))
        vn_url = _qstr(_resolve_url(base_dir, str(vt["new_image"])))
        clip_x = _num(vt["new_clip_x"], "vt.new_clip_x")
        vf_s, vt_s = _num(vt["from_s"], "vt.from_s"), _num(vt["to_s"], "vt.to_s")
        anims.extend(_emit_delayed_fade_in(
            "scProVerTrans", max(0.02, vf_s - 0.016), vf_s, 1.0, "Linear", preupload=True, indent=ind,
        ))
        anims.extend(_emit_delayed_move(
            "scProVerStock", "XAnimator", vf_s, vt_s,
            _num(vb["x"], "vb.x"), _num(vb["x"], "vb.x") + _num(vt["slide_dx"], "vt.slide_dx"),
            "Smoothstep", indent=ind,
        ))
        anims.extend(_emit_delayed_fade_in(
            "scProVerNew", vf_s, vt_s, 1.0, "Smoothstep", preupload=True, indent=ind,
        ))
        ver_trans_nodes = [
            f"{ind}\tItem {{",
            f"{ind}\t\tid: scProVerTrans; anchors.fill: parent; opacity: 0.001",
            f"{ind}\t\tRectangle {{ x: {_fmt(vb['x'])}; y: {_fmt(vb['y'])}; width: {_fmt(vb['w'])}; height: {_fmt(vb['h'])}; color: {bg_hex} }}",
            f"{ind}\t\tImage {{ id: scProVerStock; source: {vs_url}; x: {_fmt(vb['x'])}; y: {_fmt(vb['y'])}; width: {_fmt(vb['w'])}; height: {_fmt(vb['h'])}; cache: false; asynchronous: false }}",
            f"{ind}\t\tItem {{ x: {_fmt(clip_x)}; y: {_fmt(vb['y'])}; width: {_fmt(vb['x'] + vb['w'] - clip_x)}; height: {_fmt(vb['h'])}; clip: true",
            f"{ind}\t\t\tImage {{ id: scProVerNew; source: {vn_url}; x: {_fmt(vb['x'] - clip_x)}; y: 0; width: {_fmt(vb['w'])}; height: {_fmt(vb['h'])}; opacity: 0.001; cache: false; asynchronous: false }}",
            f"{ind}\t\t}}",
            f"{ind}\t}}",
        ]
    else:
        cb = vt["cover_box"]
        vb = vt["box"]
        vg_url = _qstr(_resolve_url(base_dir, str(vt["image"])))
        vf_s, vt_s = _num(vt["from_s"], "vt.from_s"), _num(vt["to_s"], "vt.to_s")
        anims.extend(_emit_delayed_fade_in(
            "scProVerMaskPort", vf_s, min(vt_s, vf_s + 0.20), 1.0, "Smoothstep", preupload=False, indent=ind,
        ))
        anims.extend(_emit_delayed_fade_in(
            "scProVerGreyPort", vf_s + 0.10, vt_s, 1.0, "Smoothstep", preupload=True, indent=ind,
        ))
        ver_trans_nodes = [
            f"{ind}\tRectangle {{ id: scProVerMaskPort; x: {_fmt(cb['x'])}; y: {_fmt(cb['y'])}; width: {_fmt(cb['w'])}; height: {_fmt(cb['h'])}; color: {bg_hex}; opacity: 0 }}",
            f"{ind}\tImage {{ id: scProVerGreyPort; source: {vg_url}; x: {_fmt(vb['x'])}; y: {_fmt(vb['y'])}; width: {_fmt(vb['w'])}; height: {_fmt(vb['h'])}; opacity: 0.001; cache: false; asynchronous: false }}",
        ]

    if open_on_logo:
        del anims[pre_anims_at:]
    else:
        # Logo snap at slide_end (1.85 s), then cull pre-logo stack right behind it (zero overdraw / ghosting)
        anims.extend(_emit_delayed_fade_in(
            "scProLogo", max(0.02, logo_start_s - 0.016), logo_start_s, 1.0, "Linear", preupload=True, indent=ind,
        ))
        anims.extend(_emit_delayed_fade_out(
            "scProPreLogo", logo_start_s + 0.016, logo_start_s + 0.032, "Linear", indent=ind,
        ))

    # 1d: engine cover, x cover, version cover, fly-x arc, mark / mark-x
    fly = pro["fly"]
    fly_start_s = _num(fly["start_s"], "fly.start_s")
    fly_end_s = _num(fly["end_s"], "fly.end_s")
    ec = fly["engine_cover"]
    xc = fly["x_cover"]
    vc = fly["version_cover"]
    anims.extend(_emit_delayed_fade_in(
        "scProEngCover", ec["anim"]["from_s"], ec["anim"]["to_s"], 1.0, ec["anim"]["bezier"], preupload=False, indent=ind,
    ))
    anims.extend(_emit_delayed_fade_in(
        "scProXCover", max(0.02, fly_start_s - 0.016), fly_start_s, 1.0, "Linear", preupload=False, indent=ind,
    ))
    anims.extend(_emit_delayed_fade_in(
        "scProVerCover", vc["anim"]["from_s"], vc["anim"]["to_s"], 1.0, vc["anim"]["bezier"], preupload=False, indent=ind,
    ))

    # Optional RMZ2 icon smooth scale-bridge (1.104 -> 1.000 over 2.60-3.05 s so zero icon jump!)
    mk = pro["mark"]
    mk_w, mk_h = _num(mk["size"][0], "mark.w"), _num(mk["size"][1], "mark.h")
    mk_ox, mk_oy = _num(mk["unit_origin"][0], "mark.ox"), _num(mk["unit_origin"][1], "mark.oy")
    mk_base = _num(mk["k_logo"], "mark.k_logo") / _num(mk["px_per_unit"], "mark.ppu")
    o_logo_x, o_logo_y = _num(mk["o_logo"][0], "o_logo.x"), _num(mk["o_logo"][1], "o_logo.y")
    mk_url = _qstr(_resolve_url(base_dir, str(mk["image"])))
    mkx_url = _qstr(_resolve_url(base_dir, str(mk["image_x"])))

    rmz2_bridge_nodes: list[str] = []
    if pro.get("rmz2_rebased") and fly.get("rmz2_icon_cover_box"):
        icb = fly["rmz2_icon_cover_box"]
        sc_from = _num(fly.get("rmz2_icon_scale_from", 1.104), "rmz2_icon_scale_from")
        anims.extend(_emit_delayed_fade_in(
            "scProRmz2Bridge", max(0.02, fly_start_s - 0.016), fly_start_s, 1.0, "Linear", preupload=True, indent=ind,
        ))
        anims.extend(_emit_delayed_move(
            "scProRmz2Mark", "ScaleAnimator", fly_start_s, fly_end_s, sc_from, 1.0, "Smoothstep", indent=ind,
        ))
        rmz2_bridge_nodes = [
            f"{ind}\tItem {{ id: scProRmz2Bridge; anchors.fill: parent; opacity: 0.001",
            f"{ind}\t\tRectangle {{ x: {_fmt(icb['x'])}; y: {_fmt(icb['y'])}; width: {_fmt(icb['w'])}; height: {_fmt(icb['h'])}; color: {bg_hex} }}",
            f"{ind}\t\tItem {{ id: scProRmz2Mark; x: {_fmt(o_logo_x)}; y: {_fmt(o_logo_y)}; width: 0; height: 0; transformOrigin: Item.TopLeft; scale: {_fmt(sc_from)}",
            f"{ind}\t\t\tImage {{ source: {mk_url}; x: {_fmt(-mk_ox * mk_base)}; y: {_fmt(-mk_oy * mk_base)}; width: {_fmt(mk_w * mk_base)}; height: {_fmt(mk_h * mk_base)}; cache: false; asynchronous: false; smooth: true }}",
            f"{ind}\t\t}}",
            f"{ind}\t}}",
        ]

    # Fly-x: outer X/Y arc + nested monotonic lift-up & lift-down + start->end cross-fade
    fx_a = fly["x_anim"]
    fy_a = fly["y_anim"]
    lu_a = fly["lift_up"]
    ld_a = fly["lift_down"]
    mo_a = fly["morph_anim"]
    fxs_url = _qstr(_resolve_url(base_dir, str(fly["start_image"])))
    fxe_url = _qstr(_resolve_url(base_dir, str(fly["end_image"])))
    fxs_w, fxs_h = _num(fly["start_size"][0], "fxs.w"), _num(fly["start_size"][1], "fxs.h")
    fxe_w, fxe_h = _num(fly["end_size"][0], "fxe.w"), _num(fly["end_size"][1], "fxe.h")
    lift_peak = _num(lu_a["to_value"], "lift_up.to")

    anims.extend(_emit_delayed_fade_in(
        "scProFlyIn", max(0.02, fly_start_s - 0.016), fly_start_s, 1.0, "Linear", preupload=True, indent=ind,
    ))
    anims.extend(_emit_delayed_fade_out(
        "scProFlyOut", fly_end_s, fly_end_s + 0.016, "Linear", indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProFlyPos", "XAnimator", fx_a["from_s"], fx_a["to_s"], fx_a["from_value"], fx_a["to_value"], fx_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProFlyPos", "YAnimator", fy_a["from_s"], fy_a["to_s"], fy_a["from_value"], fy_a["to_value"], fy_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProFlyLiftUp", "YAnimator", lu_a["from_s"], lu_a["to_s"], 0.0, lift_peak, lu_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProFlyLiftDown", "YAnimator", ld_a["from_s"], ld_a["to_s"], 0.0, -lift_peak, ld_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_fade_out(
        "scProFlyStartImg", mo_a["from_s"], mo_a["to_s"], mo_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_fade_in(
        "scProFlyEndImg", mo_a["from_s"], mo_a["to_s"], 1.0, mo_a["bezier"], preupload=True, indent=ind,
    ))

    # 1e: zoom container (field_canvas + mark_x) + iris + end_still + vignette
    zm = pro["zoom"]
    zm_start_s = _num(zm["start_s"], "zoom.start_s")
    zsc_a = zm["scale_anim"]
    zx_a = zm["x_anim"]
    zy_a = zm["y_anim"]
    mf_a = zm["mark_fade"]
    ig_a = zm["iris_grow"]
    ih_a = zm["iris_hold"]
    ef_a = zm["end_fade"]

    fc_w, fc_h = _num(zm["field_size"][0], "fc.w"), _num(zm["field_size"][1], "fc.h")
    fc_ax, fc_ay = _num(zm["field_anchor_px"][0], "fc.ax"), _num(zm["field_anchor_px"][1], "fc.ay")
    fc_c2s = _num(zm["field_canvas_px_to_stage"], "fc.c2s")
    k_ratio = _num(mk["k_logo"], "k_logo") / _num(zm["k_end"], "k_end")
    f_base = fc_c2s * k_ratio
    fc_url = _qstr(_resolve_url(base_dir, str(zm["field_image"])))
    iris_url = _qstr(_resolve_url(base_dir, str(zm["iris_image"])))
    end_url = _qstr(_resolve_url(base_dir, str(zm["end_still_image"])))

    # Solid black zoom stage opens right at fly_end (3.05 s) showing mark_x static 3.05..3.35 s,
    # then field_canvas + iris open at 3.35 s and zoom smoothly to 4.55 s!
    # Cull mid-logo stack at 3.066 s and zoom+iris stage at 4.566 s (right after end_still is 1.0).
    anims.extend(_emit_delayed_fade_in(
        "scProMarkStage", max(0.02, fly_end_s - 0.016), fly_end_s, 1.0, "Linear", preupload=True, indent=ind,
    ))
    anims.extend(_emit_delayed_fade_out(
        "scProMidLogo", fly_end_s + 0.016, fly_end_s + 0.032, "Linear", indent=ind,
    ))
    anims.extend(_emit_delayed_fade_in(
        "scProFieldVis", max(0.02, zm_start_s - 0.016), zm_start_s, 1.0, "Linear", preupload=True, indent=ind,
    ))
    anims.extend(_emit_delayed_fade_in(
        "scProIris", max(0.02, zm_start_s - 0.016), zm_start_s, 1.0, "Linear", preupload=True, indent=ind,
    ))
    anims.extend(_emit_delayed_fade_out(
        "scProMarkInner", ef_a["to_s"] + 0.016, ef_a["to_s"] + 0.032, "Linear", indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProZoom", "XAnimator", zx_a["from_s"], zx_a["to_s"], zx_a["from_value"], zx_a["to_value"], zx_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProZoom", "YAnimator", zy_a["from_s"], zy_a["to_s"], zy_a["from_value"], zy_a["to_value"], zy_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProZoom", "ScaleAnimator", zsc_a["from_s"], zsc_a["to_s"], zsc_a["from_value"], zsc_a["to_value"], zsc_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_fade_out(
        "scProMarkX", mf_a["from_s"], mf_a["to_s"], mf_a["bezier"], indent=ind,
    ))

    # Iris tracks o(t) and scales in 2 smooth Bezier segments (3.35..3.49..4.55 s)
    anims.extend(_emit_delayed_move(
        "scProIris", "XAnimator", zx_a["from_s"], zx_a["to_s"], zx_a["from_value"], zx_a["to_value"], zx_a["bezier"], indent=ind,
    ))
    anims.extend(_emit_delayed_move(
        "scProIris", "YAnimator", zy_a["from_s"], zy_a["to_s"], zy_a["from_value"], zy_a["to_value"], zy_a["bezier"], indent=ind,
    ))
    iris_segs = [
        _make_seg(0.0, ig_a["from_value"], ig_a["from_s"], ig_a["from_value"], "Linear"),
        _make_seg(ig_a["from_s"], ig_a["from_value"], ig_a["to_s"], ig_a["to_value"], ig_a["bezier"]),
        _make_seg(ih_a["from_s"], ih_a["from_value"], ih_a["to_s"], ih_a["to_value"], ih_a["bezier"]),
    ]
    anims.extend(_emit_segs_animator("scProIris", "ScaleAnimator", iris_segs, total_s=ih_a["to_s"], loops=False, indent=ind))

    # End-still + vignette fade in together over 4.26..4.55 s, holding through 5.00 s (matches Frame 0!)
    anims.extend(_emit_delayed_fade_in(
        "scProEndGroup", ef_a["from_s"], ef_a["to_s"], 1.0, ef_a["bezier"], preupload=True, indent=ind,
    ))

    # Prologue exit paths:
    #   1) Video ready & not unlocked: drop scPrologue opacity 1->0 right AFTER scBootVid is solid (5.05 s)
    anims.extend(_emit_delayed_fade_out(
        "scPrologue", delay_s + 0.050, delay_s + 0.066, "Linear", indent=ind,
        running_expr="scBootView.vidActive && !scBootView.vidUnlocked",
        anim_id="scPrologueVidHide",
    ))
    #   2) Video missing/corrupt fallback: smoothly cross-fade prologue into live finale at 5.00..5.35 s!
    anims.extend(_emit_delayed_fade_out(
        "scPrologue", delay_s, delay_s + fb_fade_ms / 1000.0, "OutQuad", indent=ind,
        running_expr=FALLBACK_PATH,
        anim_id="scPrologueFallbackOut",
    ))
    #   3) Early unlock: dissolve prologue quickly (220 ms) before title/version appear (zero overlap)
    early_pro_ms = min(early_cut_ms, 220)
    anims.extend([
        f"{ind}OpacityAnimator {{",
        f"{ind}\tid: scPrologueEarlyCut",
        f"{ind}\ttarget: scPrologue; to: 0; duration: {early_pro_ms}",
        f"{ind}\trunning: scBootView.animActive && scBootView.vidUnlocked",
        f"{ind}\teasing.type: Easing.OutQuad",
        f"{ind}}}",
    ])

    # ---- Video overlay (z: 50 inside scBootStage so UI Scale 75-110% matches finale pixel-for-pixel!)
    video_nodes: list[str] = []
    if include_video:
        # Reveal wrapper: 0.001 on Frame 0 (triggers GL texture hijack + display_started=1),
        # 0.0 during 0.016..4.984 s (culled while prologue plays), snaps 0.0->1.0 at 4.984..5.000 s!
        rev_segs = [
            _make_seg(0.0, 0.001, 0.016, 0.0, "Linear"),
            _make_seg(0.016, 0.0, max(0.032, delay_s - 0.016), 0.0, "Linear"),
            _make_seg(max(0.032, delay_s - 0.016), 0.0, delay_s, 1.0, "Linear"),
        ]
        anims.extend(_emit_segs_animator(
            "scBootVidReveal", "OpacityAnimator", rev_segs, total_s=delay_s, loops=False, indent=ind,
            running_expr="scBootView.vidActive && !scBootView.vidUnlocked",
            anim_id="scBootVidDelayGate",
        ))
        # Hold + fast 220 ms EOS cross-fade (0..17.50 s slight 1.0->0.999 drift keeps 60 Hz redraws;
        # 17.50..17.72 s fades 0.999->0.0 cleanly before 17.80 s first live hazard blink!)
        hold_segs = [
            _make_seg(0.0, 1.0, vid_end_s, 0.999, "Linear"),
            _make_seg(vid_end_s, 0.999, vid_eos_end_s, 0.0, "OutQuad"),
        ]
        anims.extend(_emit_segs_animator(
            "scBootVid", "OpacityAnimator", hold_segs, total_s=vid_eos_end_s, loops=False, indent=ind,
            running_expr="scBootView.vidActive && !scBootView.vidUnlocked",
            anim_id="scBootVidHoldFade",
            on_finished="if (!scBootView.vidUnlocked) { scBootView.vidEndedNormally = true; scBootView.vidDone = true }",
        ))
        anims.extend([
            f"{ind}OpacityAnimator {{",
            f"{ind}\tid: scBootVidEarlyCut",
            f"{ind}\ttarget: scBootVid; to: 0; duration: {early_cut_ms}",
            f"{ind}\trunning: scBootView.vidActive && scBootView.vidUnlocked",
            f"{ind}\teasing.type: Easing.OutQuad",
            f"{ind}\tonFinished: scBootView.vidDone = true",
            f"{ind}}}",
        ])
        frag_url = _qstr(shader_url)
        video_nodes = [
            f"{ind}Item {{",
            f"{ind}\tid: scBootVidReveal",
            f"{ind}\tanchors.fill: parent; z: 50",
            f"{ind}\tvisible: scBootView.vidActive",
            f"{ind}\topacity: scBootView.vidReady ? 0.001 : 0",
            f"{ind}\tShaderEffect {{",
            f"{ind}\t\tid: scBootVid",
            f"{ind}\t\tobjectName: \"EngineX_BootVideo\"",
            f"{ind}\t\tanchors.fill: parent",
            f"{ind}\t\topacity: 1",
            f"{ind}\t\tproperty variant source: scBootVidTex",
            f"{ind}\t\tfragmentShader: {frag_url}",
            f"{ind}\t}}",
            f"{ind}}}",
        ]

    # ---- Lowercase "engine x" Title (z: 60) & Version Badge (z: 65)
    tcfg = fin["title"]
    t_url = _qstr(_resolve_url(base_dir, str(tcfg["image"])))
    t_start = _num(tcfg["start_s"], "title.start_s")
    t_dur = _num(tcfg["duration_s"], "title.duration_s")
    t_ease = tcfg.get("easing", "OutCubic")
    anims.extend(_emit_delayed_fade_in(
        "scBootTitle", t_start, t_start + t_dur, 1.0, t_ease, preupload=True, indent=ind,
        running_expr=NORMAL_PATH,
        anim_id="scTitleNormalIn",
    ))
    anims.extend(_emit_delayed_fade_in(
        "scBootTitle", delay_s + 0.10, delay_s + 0.10 + t_dur, 1.0, t_ease, preupload=True, indent=ind,
        running_expr=FALLBACK_PATH,
        anim_id="scTitleFallbackIn",
    ))
    # Unlock path (an unlock-to-boot deck unlocked during the film): title and badge fade in 0.18-0.42 s after the
    # unlock, starting from their current opacity, so an unlock after they are already shown leaves them in place.
    early_in_delay_s = 0.18
    early_in_end_s = early_in_delay_s + 0.24
    anims.extend(_emit_delayed_fade_in(
        "scBootTitle", early_in_delay_s, early_in_end_s, 1.0, "OutCubic", preupload=True, indent=ind,
        running_expr=UNLOCK_PATH,
        anim_id="scTitleEarlyIn", from_current=True,
    ))

    v_nodes: list[str] = []
    if version_url:
        v_url = _qstr(version_url)
        v_start = _num(fin.get("version", {}).get("start_s", 18.2), "version.start_s")
        v_dur = _num(fin.get("version", {}).get("duration_s", 0.5), "version.duration_s")
        anims.extend(_emit_delayed_fade_in(
            "scBootVersion", v_start, v_start + v_dur, 1.0, "OutQuad", preupload=True, indent=ind,
            running_expr=NORMAL_PATH,
            anim_id="scVersionNormalIn",
        ))
        anims.extend(_emit_delayed_fade_in(
            "scBootVersion", delay_s + 0.70, delay_s + 0.70 + v_dur, 1.0, "OutQuad", preupload=True, indent=ind,
            running_expr=FALLBACK_PATH,
            anim_id="scVersionFallbackIn",
        ))
        anims.extend(_emit_delayed_fade_in(
            "scBootVersion", early_in_delay_s, early_in_end_s, 1.0, "OutQuad", preupload=True, indent=ind,
            running_expr=UNLOCK_PATH,
            anim_id="scVersionEarlyIn", from_current=True,
        ))
        v_nodes = [
            f"{ind}Image {{",
            f"{ind}\tid: scBootVersion",
            f"{ind}\tobjectName: \"EngineX_BootVersion\"",
            f"{ind}\tsource: {v_url}",
            f"{ind}\tanchors.right: parent.right",
            f"{ind}\tanchors.bottom: parent.bottom",
            f"{ind}\tz: 65; opacity: 0.001",
            f"{ind}\tvisible: status === Image.Ready && scBootAnim.opacity > 0",
            f"{ind}\tcache: false; asynchronous: false; smooth: scBootStage.scale !== 1",
            f"{ind}}}",
        ]

    s_url = _qstr(sentinel_url)
    tex_node = [
        "\t\t\t\t\tImage {",
        "\t\t\t\t\t\tid: scBootVidTex",
        "\t\t\t\t\t\tobjectName: \"EngineX_BootVideoTex\"",
        f"\t\t\t\t\t\tsource: scBootView.vidDone ? \"\" : {s_url}",
        "\t\t\t\t\t\tx: 0; y: 0; width: 2; height: 2; z: -10",
        "\t\t\t\t\t\topacity: scBootView.vidActive ? 0.001 : 0",
        "\t\t\t\t\t\tvisible: scBootView.vidActive",
        "\t\t\t\t\t\tcache: false; asynchronous: false; smooth: true",
        "\t\t\t\t\t}",
    ] if include_video else []

    lines = [
        "\t\t\tComponent {",
        f"\t\t\t\tid: {comp_id}",
        "\t\t\t\tItem {",
        "\t\t\t\t\tid: scBootView",
        "\t\t\t\t\tanchors.fill: parent",
        "\t\t\t\t\treadonly property bool bgReady: scBootBg.status === Image.Ready && scProStock.status === Image.Ready",
        "\t\t\t\t\treadonly property bool bgFailed: scBootBg.status === Image.Error || scProStock.status === Image.Error",
        "\t\t\t\t\treadonly property bool animActive: scBootAnim.visible && splashscreenLoader.active && bgReady",
        "\t\t\t\t\treadonly property bool vidUnlocked: " + UNLOCKED_SINCE_START,
        "\t\t\t\t\treadonly property bool vidReady: " + ("scBootVidTex.status === Image.Ready" if include_video else "false"),
        # The sentinel is missing or broken (the clip is absent or failed before frame 0): the no-film path.
        "\t\t\t\t\treadonly property bool vidFailed: " + ("scBootVidTex.status === Image.Error" if include_video else "true"),
        "\t\t\t\t\tproperty bool vidDone: false",
        "\t\t\t\t\tproperty bool vidEndedNormally: false",
        "\t\t\t\t\treadonly property bool vidActive: animActive && vidReady && !vidDone",
        *("\t\t\t\t\t" + ln for ln in FINALE_PATH_QML),
        f"\t\t\t\t\tRectangle {{ anchors.fill: parent; color: {backdrop} }}",
        *tex_node,
        "\t\t\t\t\tItem {",
        "\t\t\t\t\t\tid: scBootStage",
        "\t\t\t\t\t\tobjectName: \"EngineX_BootStage\"",
        f"\t\t\t\t\t\twidth: {_fmt(sw)}; height: {_fmt(sh)}",
        "\t\t\t\t\t\tanchors.centerIn: parent",
        f"\t\t\t\t\t\tscale: Math.max(parent.width / {_fmt(sw)}, parent.height / {_fmt(sh)})",
        # ---- Finale (z: 0)
        f"{ind}Item {{",
        f"{ind}\tid: scFinale; objectName: \"EngineX_BootFinale\"; anchors.fill: parent; z: 0",
        f"{ind}\tImage {{ id: scBootBg; source: {fin_bg_url}; x: 0; y: 0; width: {_fmt(sw)}; height: {_fmt(sh)}; cache: false; asynchronous: false; smooth: true }}",
        *ambient_nodes,
        f"{ind}\tImage {{ id: scCarHazardOff; objectName: \"EngineX_CarOff\"; source: {car_off_url}; x: {_fmt(car_off['x'])}; y: {_fmt(car_off['y'])}; width: {_fmt(car_off['w'])}; height: {_fmt(car_off['h'])}; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\tImage {{ id: scCarHazardOn; objectName: \"EngineX_CarOn\"; source: {car_on_url}; x: {_fmt(car_on['x'])}; y: {_fmt(car_on['y'])}; width: {_fmt(car_on['w'])}; height: {_fmt(car_on['h'])}; opacity: {_fmt(h_init_op)}; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\tImage {{ id: scFinaleVignette; source: {fin_vig_url}; x: 0; y: 0; width: {_fmt(sw)}; height: {_fmt(sh)}; cache: false; asynchronous: false; smooth: scBootStage.scale !== 1 }}",
        f"{ind}}}",
        # ---- Prologue (z: 20)
        f"{ind}Item {{",
        f"{ind}\tid: scPrologue; objectName: \"EngineX_BootPrologue\"; anchors.fill: parent; z: 20; opacity: 1",
        f"{ind}\tItem {{ id: scProPreLogo; anchors.fill: parent; " + ("opacity: 0; visible: false" if open_on_logo else "opacity: 1"),
        f"{ind}\t\tImage {{ id: scProStock; source: {pro_stock_url}; x: 0; y: 0; width: {_fmt(sw)}; height: {_fmt(sh)}; cache: false; asynchronous: false; smooth: scBootStage.scale !== 1 }}",
        f"{ind}\t\tRectangle {{ id: scProDjCover; x: {_fmt(dj_box['x'])}; y: {_fmt(dj_box['y'])}; width: {_fmt(dj_box['w'])}; height: {_fmt(dj_box['h'])}; color: {bg_hex}; opacity: 0 }}",
        f"{ind}\t\tRectangle {{ id: scProSlideMask; x: {_fmt(sl_box['x'])}; y: {_fmt(sl_box['y'])}; width: {_fmt(sl_box['w'])}; height: {_fmt(sl_box['h'])}; color: {bg_hex}; opacity: 0 }}",
        f"{ind}\t\tItem {{ id: scProSlideGroup; x: 0; y: 0",
        f"{ind}\t\t\tImage {{ id: scProSlideImg; source: {sl_url}; x: {_fmt(sl_box['x'])}; y: {_fmt(sl_box['y'])}; width: {_fmt(sl_box['w'])}; height: {_fmt(sl_box['h'])}; opacity: 0.001; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\t\t\tItem {{ id: scProXaBox; x: {_fmt(xa_box['x'])}; y: {_fmt(xa_box['y'])}; width: {_fmt(xa_box['w'])}; height: {_fmt(xa_box['h'])}; clip: true; opacity: 0.001",
        f"{ind}\t\t\t\tImage {{ source: {xa_url}; anchors.fill: parent; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\t\t\t\tRectangle {{ id: scProXaCover; x: 0; y: 0; width: {_fmt(xa_box['w'])}; height: {_fmt(xa_box['h'])}; color: {bg_hex} }}",
        f"{ind}\t\t\t}}",
        f"{ind}\t\t\tItem {{ id: scProXbBox; x: {_fmt(xb_box['x'])}; y: {_fmt(xb_box['y'])}; width: {_fmt(xb_box['w'])}; height: {_fmt(xb_box['h'])}; clip: true; opacity: 0.001",
        f"{ind}\t\t\t\tImage {{ source: {xb_url}; anchors.fill: parent; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\t\t\t\tRectangle {{ id: scProXbCover; x: 0; y: 0; width: {_fmt(xb_box['w'])}; height: {_fmt(xb_box['h'])}; color: {bg_hex} }}",
        f"{ind}\t\t\t}}",
        f"{ind}\t\t}}",
        *ver_trans_nodes,
        f"{ind}\t}}",
        f"{ind}\tItem {{ id: scProMidLogo; anchors.fill: parent; opacity: 1",
        f"{ind}\t\tImage {{ id: scProLogo; source: {pro_logo_url}; x: 0; y: 0; width: {_fmt(sw)}; height: {_fmt(sh)}; opacity: {'1' if open_on_logo else '0.001'}; cache: false; asynchronous: false; smooth: scBootStage.scale !== 1 }}",
        f"{ind}\t\tRectangle {{ id: scProEngCover; x: {_fmt(ec['box']['x'])}; y: {_fmt(ec['box']['y'])}; width: {_fmt(ec['box']['w'])}; height: {_fmt(ec['box']['h'])}; color: {bg_hex}; opacity: 0 }}",
        f"{ind}\t\tRectangle {{ id: scProXCover; x: {_fmt(xc['box']['x'])}; y: {_fmt(xc['box']['y'])}; width: {_fmt(xc['box']['w'])}; height: {_fmt(xc['box']['h'])}; color: {bg_hex}; opacity: 0 }}",
        f"{ind}\t\tRectangle {{ id: scProVerCover; x: {_fmt(vc['box']['x'])}; y: {_fmt(vc['box']['y'])}; width: {_fmt(vc['box']['w'])}; height: {_fmt(vc['box']['h'])}; color: {bg_hex}; opacity: 0 }}",
        *rmz2_bridge_nodes,
        f"{ind}\t\tItem {{ id: scProFlyIn; anchors.fill: parent; opacity: 0.001",
        f"{ind}\t\t\tItem {{ id: scProFlyOut; anchors.fill: parent; opacity: 1",
        f"{ind}\t\t\t\tItem {{ id: scProFlyPos; x: {_fmt(fx_a['from_value'])}; y: {_fmt(fy_a['from_value'])}; width: 0; height: 0",
        f"{ind}\t\t\t\t\tItem {{ id: scProFlyLiftUp; x: 0; y: 0",
        f"{ind}\t\t\t\t\t\tItem {{ id: scProFlyLiftDown; x: 0; y: 0",
        f"{ind}\t\t\t\t\t\t\tImage {{ id: scProFlyStartImg; source: {fxs_url}; x: {_fmt(-fxs_w * 0.5)}; y: {_fmt(-fxs_h * 0.5)}; width: {_fmt(fxs_w)}; height: {_fmt(fxs_h)}; opacity: 1; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\t\t\t\t\t\t\tImage {{ id: scProFlyEndImg; source: {fxe_url}; x: {_fmt(-fxe_w * 0.5)}; y: {_fmt(-fxe_h * 0.5)}; width: {_fmt(fxe_w)}; height: {_fmt(fxe_h)}; opacity: 0.001; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\t\t\t\t\t\t}}",
        f"{ind}\t\t\t\t\t}}",
        f"{ind}\t\t\t\t}}",
        f"{ind}\t\t\t}}",
        f"{ind}\t\t}}",
        f"{ind}\t}}",
        # Mark + Zoom + Iris stage (opaque bg_hex backdrop from 3.05 s onward; culled once scProEndGroup is 1.0)
        f"{ind}\tItem {{ id: scProMarkStage; anchors.fill: parent; opacity: 0.001",
        f"{ind}\t\tItem {{ id: scProMarkInner; anchors.fill: parent; opacity: 1",
        f"{ind}\t\t\tRectangle {{ anchors.fill: parent; color: {bg_hex} }}",
        f"{ind}\t\t\tItem {{ id: scProZoom; x: {_fmt(o_logo_x)}; y: {_fmt(o_logo_y)}; width: 0; height: 0; transformOrigin: Item.TopLeft; scale: 1",
        f"{ind}\t\t\t\tImage {{ id: scProFieldVis; source: {fc_url}; x: {_fmt(-fc_ax * f_base)}; y: {_fmt(-fc_ay * f_base)}; width: {_fmt(fc_w * f_base)}; height: {_fmt(fc_h * f_base)}; opacity: 0.001; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\t\t\t\tImage {{ id: scProMarkX; source: {mkx_url}; x: {_fmt(-mk_ox * mk_base)}; y: {_fmt(-mk_oy * mk_base)}; width: {_fmt(mk_w * mk_base)}; height: {_fmt(mk_h * mk_base)}; opacity: 1; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\t\t\t}}",
        f"{ind}\t\t\tItem {{ id: scProIris; x: {_fmt(o_logo_x)}; y: {_fmt(o_logo_y)}; width: 0; height: 0; transformOrigin: Item.TopLeft; scale: {_fmt(ig_a['from_value'])}; opacity: 0.001",
        f"{ind}\t\t\t\tImage {{ source: {iris_url}; x: -1024; y: -1024; width: 2048; height: 2048; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\t\t\t\tRectangle {{ x: -5120; y: -5120; width: 10240; height: 4096; color: {bg_hex} }}",
        f"{ind}\t\t\t\tRectangle {{ x: -5120; y: 1024; width: 10240; height: 4096; color: {bg_hex} }}",
        f"{ind}\t\t\t\tRectangle {{ x: -5120; y: -1024; width: 4096; height: 2048; color: {bg_hex} }}",
        f"{ind}\t\t\t\tRectangle {{ x: 1024; y: -1024; width: 4096; height: 2048; color: {bg_hex} }}",
        f"{ind}\t\t\t}}",
        f"{ind}\t\t}}",
        f"{ind}\t\tItem {{ id: scProEndGroup; anchors.fill: parent; opacity: 0.001",
        f"{ind}\t\t\tImage {{ source: {end_url}; x: 0; y: 0; width: {_fmt(sw)}; height: {_fmt(sh)}; cache: false; asynchronous: false; smooth: true }}",
        f"{ind}\t\t\tImage {{ source: {fin_vig_url}; x: 0; y: 0; width: {_fmt(sw)}; height: {_fmt(sh)}; cache: false; asynchronous: false; smooth: scBootStage.scale !== 1 }}",
        f"{ind}\t\t}}",
        f"{ind}\t}}",
        f"{ind}}}",
        # ---- Video overlay (z: 50)
        *video_nodes,
        # ---- Title (z: 60) & Version (z: 65)
        f"{ind}Image {{",
        f"{ind}\tid: scBootTitle",
        f"{ind}\tobjectName: \"EngineX_BootTitle\"",
        f"{ind}\tsource: {t_url}",
        f"{ind}\tx: {_fmt(tcfg['x'])}; y: {_fmt(tcfg['y'])}; width: {_fmt(tcfg['w'])}; height: {_fmt(tcfg['h'])}",
        f"{ind}\tz: 60; opacity: 0.001",
        f"{ind}\tcache: false; asynchronous: false; smooth: scBootStage.scale !== 1",
        f"{ind}}}",
        *v_nodes,
        *anims,
        "\t\t\t\t\t}",
        "\t\t\t\t}",
        "\t\t\t}",
    ]
    return lines


# ------------------------------------------------ spec_version 2 (legacy v2.1)

def _emit_bootvid_overlay_v2(
    spec: dict[str, Any],
    shader_url: str,
    sentinel_url: str = DEFAULT_VIDEO_SENTINEL_URL,
) -> list[str]:
    vcfg = spec.get("video") if isinstance(spec.get("video"), dict) else {}
    dur_ms = int(round(_num(vcfg.get("duration_ms", 10000), "video.duration_ms")))
    hand_ms = int(round(_num(vcfg.get("handover_ms", DEFAULT_VIDEO_HANDOVER_MS), "video.handover_ms")))
    dur_ms = max(2000, dur_ms)
    hand_ms = max(200, min(hand_ms, dur_ms // 2))
    dur_s = dur_ms / 1000.0
    hold_s = (dur_ms - hand_ms) / 1000.0
    hold_segs = [
        _make_seg(0.0, 1.0, hold_s, 0.999, "Linear"),
        _make_seg(hold_s, 0.999, dur_s, 0.0, "OutQuad"),
    ]
    s_url = _qstr(sentinel_url)
    frag_url = _qstr(shader_url)
    return [
        "\t\t\t\t\tImage {",
        "\t\t\t\t\t\tid: scBootVidTex",
        "\t\t\t\t\t\tobjectName: \"EngineX_BootVideoTex\"",
        f"\t\t\t\t\t\tsource: scBootView.vidDone ? \"\" : {s_url}",
        "\t\t\t\t\t\tx: 0; y: 0; width: 2; height: 2; z: -10",
        "\t\t\t\t\t\topacity: scBootView.vidActive ? 0.001 : 0",
        "\t\t\t\t\t\tvisible: scBootView.vidActive",
        "\t\t\t\t\t\tcache: false; asynchronous: false; smooth: true",
        "\t\t\t\t\t}",
        "\t\t\t\t\tShaderEffect {",
        "\t\t\t\t\t\tid: scBootVid",
        "\t\t\t\t\t\tobjectName: \"EngineX_BootVideo\"",
        "\t\t\t\t\t\tanchors.fill: parent",
        "\t\t\t\t\t\tz: 50",
        "\t\t\t\t\t\tvisible: scBootView.vidActive",
        "\t\t\t\t\t\topacity: scBootView.vidReady ? 1 : 0",
        "\t\t\t\t\t\tproperty variant source: scBootVidTex",
        f"\t\t\t\t\t\tfragmentShader: {frag_url}",
        "\t\t\t\t\t}",
        *_emit_segs_animator(
            "scBootVid", "OpacityAnimator", hold_segs, total_s=dur_s, loops=False,
            indent="\t\t\t\t\t", running_expr="scBootView.vidActive && !scBootView.vidUnlocked",
            anim_id="scBootVidHoldFade",
            on_finished="if (!scBootView.vidUnlocked) { scBootView.vidEndedNormally = true; scBootView.vidDone = true }",
        ),
        "\t\t\t\t\tOpacityAnimator {",
        "\t\t\t\t\t\tid: scBootVidEarlyCut",
        f"\t\t\t\t\t\ttarget: scBootVid; to: 0; duration: {hand_ms}",
        "\t\t\t\t\t\trunning: scBootView.vidActive && scBootView.vidUnlocked",
        "\t\t\t\t\t\teasing.type: Easing.OutQuad",
        "\t\t\t\t\t\tonFinished: scBootView.vidDone = true",
        "\t\t\t\t\t}",
    ]


def _emit_scene_component(
    comp_id: str,
    spec: dict[str, Any],
    base_dir: str,
    version_url: str | None = None,
    shader_url: str | None = None,
) -> list[str]:
    if spec.get("spec_version") == 3:
        return _emit_v3_scene_component(comp_id, spec, base_dir, version_url=version_url, shader_url=shader_url)

    stage = spec["stage"]
    sw = _num(stage["width"], "stage.width")
    sh = _num(stage["height"], "stage.height")
    backdrop = _qstr(str(stage.get("background", "#0a0a0a")))
    include_video = bool(shader_url)

    lines = [
        "\t\t\tComponent {",
        f"\t\t\t\tid: {comp_id}",
        "\t\t\t\tItem {",
        "\t\t\t\t\tid: scBootView",
        "\t\t\t\t\tanchors.fill: parent",
        "\t\t\t\t\treadonly property bool bgReady: scBootBg.status === Image.Ready",
        "\t\t\t\t\treadonly property bool bgFailed: scBootBg.status === Image.Error",
        "\t\t\t\t\treadonly property bool animActive: scBootAnim.visible && splashscreenLoader.active && bgReady",
        # Same unlock rule as spec_version 3 (FINALE_PATH_QML).
        "\t\t\t\t\tproperty bool scLockedAtStart: false",
        "\t\t\t\t\tComponent.onCompleted: " + LOCKED_AT_START,
        "\t\t\t\t\treadonly property bool vidUnlocked: " + UNLOCKED_SINCE_START,
        "\t\t\t\t\treadonly property bool vidReady: " + ("scBootVidTex.status === Image.Ready" if include_video else "false"),
        "\t\t\t\t\tproperty bool vidDone: false",
        "\t\t\t\t\tproperty bool vidEndedNormally: false",
        "\t\t\t\t\treadonly property bool vidActive: animActive && vidReady && !vidDone",
        f"\t\t\t\t\tRectangle {{ anchors.fill: parent; color: {backdrop} }}",
        "\t\t\t\t\tItem {",
        "\t\t\t\t\t\tid: scBootStage",
        "\t\t\t\t\t\tobjectName: \"EngineX_BootStage\"",
        f"\t\t\t\t\t\twidth: {_fmt(sw)}; height: {_fmt(sh)}",
        "\t\t\t\t\t\tanchors.centerIn: parent",
        f"\t\t\t\t\t\tscale: Math.max(parent.width / {_fmt(sw)}, parent.height / {_fmt(sh)})",
    ]

    anims_all: list[str] = []
    for idx, lyr in enumerate(spec["layers"]):
        if lyr.get("type") == "external":
            continue
        lid = str(lyr.get("id", f"layer_{idx}"))
        img = str(lyr["image"])
        url = _qstr(base_dir + img)
        w = _num(lyr["w"], f"layers[{idx}].w")
        h = _num(lyr["h"], f"layers[{idx}].h")
        origin = str(lyr.get("transform_origin", "top_left"))
        qml_origin = "Item.Center" if origin.lower() == "center" else "Item.TopLeft"
        loop = lyr.get("loop")
        gate_start = _num(loop["start"], f"layers[{idx}].loop.start") if loop else 0.0

        if lid == "background":
            x = _num(lyr.get("x", 0.0), "background.x")
            y = _num(lyr.get("y", 0.0), "background.y")
            lines.extend([
                "\t\t\t\t\t\tImage {",
                "\t\t\t\t\t\t\tid: scBootBg",
                f"\t\t\t\t\t\t\tsource: {url}",
                f"\t\t\t\t\t\t\tx: {_fmt(x)}; y: {_fmt(y)}; width: {_fmt(w)}; height: {_fmt(h)}",
                "\t\t\t\t\t\t\tcache: false; asynchronous: false; smooth: scBootStage.scale !== 1",
                "\t\t\t\t\t\t}",
            ])
            continue

        nid = f"scLayer_{idx}"
        kids = lyr.get("children") or []
        l_anims, ix, iy, isc, iop = _emit_layer_anims(nid, lyr, indent="\t\t\t\t\t\t")
        anims_all.extend(l_anims)

        if kids:
            child_nodes: list[str] = []
            for c_idx, ch in enumerate(kids):
                cid = f"scChild_{idx}_{c_idx}"
                c_img = _qstr(base_dir + str(ch["image"]))
                cw = _num(ch["w"], f"{cid}.w")
                ch_h = _num(ch["h"], f"{cid}.h")
                cz = _num(ch.get("z", 0.0), f"{cid}.z")
                c_orig = "Item.Center" if str(ch.get("transform_origin", "top_left")).lower() == "center" else "Item.TopLeft"
                c_loop = ch.get("loop")
                c_gate_start = _num(c_loop["start"], f"{cid}.loop.start") if c_loop else 0.0
                c_anims, cx, cy, csc, cop = _emit_layer_anims(cid, ch, indent="\t\t\t\t\t\t")
                anims_all.extend(c_anims)

                if c_gate_start > 0.0:
                    gid = f"scChildGate_{idx}_{c_idx}"
                    child_nodes.extend([
                        "\t\t\t\t\t\t\tItem {",
                        f"\t\t\t\t\t\t\t\tid: {gid}",
                        f"\t\t\t\t\t\t\t\tz: {_fmt(cz)}; opacity: 0.001",
                        "\t\t\t\t\t\t\t\tImage {",
                        f"\t\t\t\t\t\t\t\t\tid: {cid}",
                        f"\t\t\t\t\t\t\t\t\tsource: {c_img}",
                        f"\t\t\t\t\t\t\t\t\tx: {_fmt(cx)}; y: {_fmt(cy)}; width: {_fmt(cw)}; height: {_fmt(ch_h)}",
                        f"\t\t\t\t\t\t\t\t\ttransformOrigin: {c_orig}; scale: {_fmt(csc)}; opacity: {_fmt(cop)}",
                        "\t\t\t\t\t\t\t\t\tcache: false; asynchronous: false; smooth: true",
                        "\t\t\t\t\t\t\t\t}",
                        "\t\t\t\t\t\t\t}",
                    ])
                    anims_all.extend(_emit_gate_opacity(gid, c_gate_start, fade_s=0.016))
                else:
                    child_nodes.extend([
                        "\t\t\t\t\t\t\tImage {",
                        f"\t\t\t\t\t\t\t\tid: {cid}",
                        f"\t\t\t\t\t\t\t\tsource: {c_img}",
                        f"\t\t\t\t\t\t\t\tz: {_fmt(cz)}; x: {_fmt(cx)}; y: {_fmt(cy)}; width: {_fmt(cw)}; height: {_fmt(ch_h)}",
                        f"\t\t\t\t\t\t\t\ttransformOrigin: {c_orig}; scale: {_fmt(csc)}; opacity: {_fmt(cop)}",
                        "\t\t\t\t\t\t\t\tcache: false; asynchronous: false; smooth: true",
                        "\t\t\t\t\t\t\t}",
                    ])

            lines.extend([
                "\t\t\t\t\t\tItem {",
                f"\t\t\t\t\t\t\tid: {nid}",
                f"\t\t\t\t\t\t\tobjectName: {_qstr('EngineX_BootLayer_' + lid)}",
                f"\t\t\t\t\t\t\tx: {_fmt(ix)}; y: {_fmt(iy)}; width: {_fmt(w)}; height: {_fmt(h)}",
                f"\t\t\t\t\t\t\ttransformOrigin: {qml_origin}; scale: {_fmt(isc)}; opacity: {_fmt(iop)}",
                *child_nodes,
                "\t\t\t\t\t\t\tImage {",
                f"\t\t\t\t\t\t\t\tsource: {url}",
                "\t\t\t\t\t\t\t\tz: 0; anchors.fill: parent",
                "\t\t\t\t\t\t\t\tcache: false; asynchronous: false; smooth: true",
                "\t\t\t\t\t\t\t}",
                "\t\t\t\t\t\t}",
            ])
        elif gate_start > 0.0:
            gid = f"scLayerGate_{idx}"
            lines.extend([
                "\t\t\t\t\t\tItem {",
                f"\t\t\t\t\t\t\tid: {gid}",
                f"\t\t\t\t\t\t\tobjectName: {_qstr('EngineX_BootLayer_' + lid)}",
                "\t\t\t\t\t\t\topacity: 0.001",
                "\t\t\t\t\t\t\tImage {",
                f"\t\t\t\t\t\t\t\tid: {nid}",
                f"\t\t\t\t\t\t\t\tsource: {url}",
                f"\t\t\t\t\t\t\t\tx: {_fmt(ix)}; y: {_fmt(iy)}; width: {_fmt(w)}; height: {_fmt(h)}",
                f"\t\t\t\t\t\t\t\ttransformOrigin: {qml_origin}; scale: {_fmt(isc)}; opacity: {_fmt(iop)}",
                "\t\t\t\t\t\t\t\tcache: false; asynchronous: false; smooth: true",
                "\t\t\t\t\t\t\t}",
                "\t\t\t\t\t\t}",
            ])
            anims_all.extend(_emit_gate_opacity(gid, gate_start, fade_s=0.05))
        else:
            smooth_expr = "scBootStage.scale !== 1" if lyr.get("static") else "true"
            lines.extend([
                "\t\t\t\t\t\tImage {",
                f"\t\t\t\t\t\t\tid: {nid}",
                f"\t\t\t\t\t\t\tobjectName: {_qstr('EngineX_BootLayer_' + lid)}",
                f"\t\t\t\t\t\t\tsource: {url}",
                f"\t\t\t\t\t\t\tx: {_fmt(ix)}; y: {_fmt(iy)}; width: {_fmt(w)}; height: {_fmt(h)}",
                f"\t\t\t\t\t\t\ttransformOrigin: {qml_origin}; scale: {_fmt(isc)}; opacity: {_fmt(iop)}",
                f"\t\t\t\t\t\t\tcache: false; asynchronous: false; smooth: {smooth_expr}",
                "\t\t\t\t\t\t}",
            ])

    lines.extend(anims_all)
    lines.append("\t\t\t\t\t}")
    if version_url:
        v_url = _qstr(version_url)
        lines.extend([
            "\t\t\t\t\tImage {",
            "\t\t\t\t\t\tid: scBootVersion",
            "\t\t\t\t\t\tobjectName: \"EngineX_BootVersion\"",
            f"\t\t\t\t\t\tsource: {v_url}",
            "\t\t\t\t\t\tanchors.right: parent.right",
            "\t\t\t\t\t\tanchors.bottom: parent.bottom",
            "\t\t\t\t\t\tz: 10",
            f"\t\t\t\t\t\treadonly property real vScale: Math.min(parent.width / {_fmt(sw)}, parent.height / {_fmt(sh)})",
            "\t\t\t\t\t\twidth: implicitWidth * vScale",
            "\t\t\t\t\t\theight: implicitHeight * vScale",
            "\t\t\t\t\t\tvisible: status === Image.Ready && scBootAnim.opacity > 0",
            "\t\t\t\t\t\tcache: false; asynchronous: false; smooth: vScale !== 1",
            "\t\t\t\t\t}",
        ])
    if shader_url:
        lines.extend(_emit_bootvid_overlay_v2(spec, shader_url=shader_url))
    lines.extend([
        "\t\t\t\t}",
        "\t\t\t}",
    ])
    return lines


def _emit_running_component(comp_id: str, shader_url: str, sentinel_url: str = DEFAULT_VIDEO_SENTINEL_URL) -> list[str]:
    """The film that runs already: prologue, finale, title and version are in its pictures, so there is only the video here."""
    return [
        "\t\t\tComponent {",
        f"\t\t\t\tid: {comp_id}",
        "\t\t\t\tItem {",
        "\t\t\t\t\tanchors.fill: parent",
        "\t\t\t\t\treadonly property bool bgReady: scBootRunTex.status === Image.Ready",
        "\t\t\t\t\treadonly property bool bgFailed: scBootRunTex.status === Image.Error",
        "\t\t\t\t\treadonly property bool animActive: bgReady",
        "\t\t\t\t\tRectangle { anchors.fill: parent; color: \"#0a0a0a\" }",
        f"\t\t\t\t\tImage {{ id: scBootRunTex; objectName: \"EngineX_BootVideoTex\"; source: {_qstr(sentinel_url)}; x: 0; y: 0; width: 2; height: 2; z: -10; opacity: 0.001; cache: false; asynchronous: false; smooth: true }}",
        "\t\t\t\t\tShaderEffect {",
        "\t\t\t\t\t\tid: scBootRunVid",
        "\t\t\t\t\t\tobjectName: \"EngineX_BootVideo\"",
        "\t\t\t\t\t\twidth: 1280; height: 800; anchors.centerIn: parent",
        # SYSTEM ONE's upright film lies on its right side in the clip (render_start_clip.py --upright).
        "\t\t\t\t\t\treadonly property bool upright: parent.height > parent.width",
        "\t\t\t\t\t\trotation: upright ? 270 : 0",
        "\t\t\t\t\t\tscale: upright ? Math.max(parent.width / 800, parent.height / 1280) : Math.max(parent.width / 1280, parent.height / 800)",
        "\t\t\t\t\t\tproperty variant source: scBootRunTex",
        f"\t\t\t\t\t\tfragmentShader: {_qstr(shader_url)}",
        # Keeps the render thread drawing, and the hook with it uploading, while Engine's own thread builds the decks.
        "\t\t\t\t\t\tOpacityAnimator { target: scBootRunVid; from: 1; to: 0.999; duration: 1000; loops: Animation.Infinite; running: splashscreenLoader.active }",
        "\t\t\t\t\t}",
        "\t\t\t\t}",
        "\t\t\t}",
    ]


FIRST_FROM_S = 7.0  # bootvid_hook.h BV_FIRST_FROM_MS + the 5 s before the clip


def _emit_first_component(comp_id: str, spec: dict[str, Any], base_dir: str, shader_url: str, version_url: str | None) -> list[str]:
    """A first-generation deck: its film begins with Engine's first picture and has a few seconds, so it begins at the main scene, without the logo the
    boot loader has shown for twenty seconds. An Engine that takes longer than the film (the first start after an update) gets its title and version."""
    fin = spec["finale"]
    title, badge = fin["title"], fin["version"]
    fades = _emit_delayed_fade_in("scBootFirstTitle", title["start_s"] - FIRST_FROM_S, title["start_s"] + title["duration_s"] - FIRST_FROM_S, 1.0,
                                  title["easing"], indent="\t\t\t\t\t", running_expr="splashscreenLoader.active")
    nodes = [f"\t\t\t\t\t\tImage {{ id: scBootFirstTitle; source: {_qstr(_resolve_url(base_dir, title['image']))}; x: {_fmt(title['x'])}; y: {_fmt(title['y'])};"
             f" width: {_fmt(title['w'])}; height: {_fmt(title['h'])}; opacity: 0.001; cache: false; asynchronous: false }}"]
    if version_url:
        fades += _emit_delayed_fade_in("scBootFirstVersion", badge["start_s"] - FIRST_FROM_S, badge["start_s"] + badge["duration_s"] - FIRST_FROM_S, 1.0,
                                       "OutQuad", indent="\t\t\t\t\t", running_expr="splashscreenLoader.active")
        nodes.append(f"\t\t\t\t\t\tImage {{ id: scBootFirstVersion; source: {_qstr(version_url)}; anchors.right: parent.right; anchors.bottom: parent.bottom; opacity: 0.001;"
                     " cache: false; asynchronous: false }")
    return [
        "\t\t\tComponent {",
        f"\t\t\t\tid: {comp_id}",
        "\t\t\t\tItem {",
        "\t\t\t\t\tanchors.fill: parent",
        "\t\t\t\t\treadonly property bool bgReady: scBootFirstTex.status === Image.Ready",
        "\t\t\t\t\treadonly property bool bgFailed: scBootFirstTex.status === Image.Error",
        "\t\t\t\t\tRectangle { anchors.fill: parent; color: \"#0a0a0a\" }",
        f"\t\t\t\t\tImage {{ id: scBootFirstTex; objectName: \"EngineX_BootVideoTex\"; source: {_qstr(DEFAULT_VIDEO_SENTINEL_URL)}; x: 0; y: 0; width: 2; height: 2; z: -10; opacity: 0.001; cache: false; asynchronous: false; smooth: true }}",
        "\t\t\t\t\tItem {",
        "\t\t\t\t\t\twidth: 1280; height: 800; anchors.centerIn: parent",
        "\t\t\t\t\t\tscale: Math.max(parent.width / 1280, parent.height / 800)",
        f"\t\t\t\t\t\tShaderEffect {{ id: scBootFirstVid; objectName: \"EngineX_BootVideo\"; anchors.fill: parent; property variant source: scBootFirstTex; fragmentShader: {_qstr(shader_url)} }}",
        *nodes,
        "\t\t\t\t\t}",
        # Keeps the render thread drawing, and the hook with it uploading, while Engine's own thread is busy.
        "\t\t\t\t\tOpacityAnimator { target: scBootFirstVid; from: 1; to: 0.999; duration: 1000; loops: Animation.Infinite; running: splashscreenLoader.active }",
        *fades,
        "\t\t\t\t}",
        "\t\t\t}",
    ]


def build_splash_qml_snippet(
    landscape_spec_path: Path | None = None,
    portrait_spec_path: Path | None = None,
    include_version_overlay: bool = True,
    base_url: str = "file:///data/enginex/ui/icons/splash/",
    include_video: bool = True,
) -> str:
    """Return the dual-orientation QML Item block inserted into Skins/Embedded/Items/SplashScreen.qml."""
    l_spec = load_spec(landscape_spec_path or DEFAULT_LANDSCAPE_SPEC, verify_assets=True)
    p_spec = load_spec(portrait_spec_path or DEFAULT_PORTRAIT_SPEC, verify_assets=True)
    if not base_url.endswith("/"):
        base_url += "/"
    ver_url = (base_url + "version.png") if include_version_overlay else None
    sh_url = (base_url + "bootvid.frag.qsb") if include_video else None

    lines = [
        "\t\tItem {",
        "\t\t\tid: scBootAnim",
        "\t\t\tobjectName: \"EngineX_BootAnimation\"",
        "\t\t\tanchors.fill: parent",
        "\t\t\tclip: true",
        # Off (#475): invisible, so the stock start picture shows and the scene is never loaded.
        "\t\t\treadonly property bool filmOff: scBootFilmSwitch.status === Image.Ready && scBootFilmSwitch.implicitWidth > scBootFilmSwitch.implicitHeight",
        *(["\t\t\treadonly property bool filmRuns: scBootFilmSwitch.status === Image.Ready && scBootFilmSwitch.implicitHeight > scBootFilmSwitch.implicitWidth",
           "\t\t\treadonly property bool filmFirst: scBootFilmSwitch.status === Image.Ready && scBootFilmSwitch.implicitHeight > 1 && scBootFilmSwitch.implicitWidth > 1"] if include_video else []),
        "\t\t\tvisible: !(splashscreen.hasConfirmation && splashscreen.isReady) && !filmOff && splashscreen.allowBootFilm",
        "\t\t\treadonly property bool bgFailed: scBootAnimLoader.status === Loader.Error || (scBootAnimLoader.item !== null && scBootAnimLoader.item.bgFailed)",
        "\t\t\topacity: scBootAnimLoader.item !== null && scBootAnimLoader.item.bgReady ? 1 : 0",
        # Only there the picture may stay a moment after Engine is ready, no longer than stock's own (build_packs.py SPLASH_STAYS), or until the DJ
        # touches it. That touch goes nowhere: nobody saw what was under the finger.
        "\t\t\tproperty bool filmDone: false",
        "\t\t\treadonly property bool stays: " + ("filmFirst && visible && !bgFailed && !filmDone" if include_video else "false"),
        "\t\t\tMouseArea { objectName: \"EngineX_BootSkip\"; anchors.fill: parent; z: 100; enabled: scBootAnim.stays; onPressed: scBootAnim.filmDone = true }",
        "\t\t\tLoader {",
        "\t\t\t\tid: scBootAnimLoader",
        "\t\t\t\tanchors.fill: parent",
        "\t\t\t\tactive: scBootAnim.visible && splashscreenLoader.active",
        "\t\t\t\tsourceComponent: " + ("scBootAnim.filmRuns ? scBootAnimRunning : scBootAnim.filmFirst ? scBootAnimFirst : " if include_video else "") + "(PlanckGUI.views.isPortrait || parent.height > parent.width) ? scBootAnimPortrait : scBootAnimLandscape",
        "\t\t\t}",
        *_emit_scene_component("scBootAnimLandscape", l_spec, base_url + "1280x800/", version_url=ver_url, shader_url=sh_url),
        *_emit_scene_component("scBootAnimPortrait", p_spec, base_url + "800x1280/", version_url=ver_url, shader_url=sh_url),
        *(_emit_running_component("scBootAnimRunning", sh_url) if include_video else []),
        *(_emit_first_component("scBootAnimFirst", l_spec, base_url + "1280x800/", sh_url, ver_url) if include_video else []),
        # After the Loader: Qt completes the later object first, so the switch is read before the Loader would load a scene.
        "\t\t\tImage { id: scBootFilmSwitch; source: " + _qstr(FILM_SWITCH_URL) + "; asynchronous: false; cache: false; visible: false }",
        "\t\t}",
    ]
    return "\n".join(lines) + "\n"


if __name__ == "__main__":
    print(build_splash_qml_snippet())
