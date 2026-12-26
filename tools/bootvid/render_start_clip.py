#!/usr/bin/env python3
"""The start film of the second-generation units as one clip (#475): original logo, the X covers it, the film, the finale.

Engine's splash draws the first five seconds and the finale with QML (tools/ui-mod/splash_anim.py) around the clip of the film. Before Engine is
there, enginex-bootvid has only a decoder, so the same timeline is drawn here once, from the same spec.json and the same pictures, and
encoded with the film in the middle. The version is not in it: the clip would be out of date with the next release. enginex-bootvid lays it on
top (start_overlay.py).

    python3 tools/bootvid/render_start_clip.py --out tools/ui-mod/icons/splash/clips/gen2-start.mp4      (ffmpeg with x264, numpy, Pillow)
    ... --upright --out .../az04-systemone-start.mp4      SYSTEM ONE's, whose screen stands upright. In the clip it lies on its right side, so that
                                                          the player has one size of picture; it turns pictures for the other panels anyway
    ... --frame 1.2 --png folder      one moment of it
"""
import argparse
import importlib.util
import json
import subprocess
import sys
from concurrent.futures import ProcessPoolExecutor
from functools import lru_cache
from pathlib import Path

import numpy as np
from PIL import Image

REPO = Path(__file__).resolve().parents[2]
SPLASH = REPO / "tools/ui-mod/icons/splash"
FPS = 60  # the film's own pictures; which of them the clip has: pictures()
END_S = 18.8  # title and version are in, the hazard lights are off
# Every how manyth picture, from which second of the start on. Each picture costs a loading unit about 25 MB of its slow memory (#475: with thirty a second a
# real SC LIVE 4 was ready 4 s later), so there are as many as the eye needs: 20 a second where the camera flies or turns, 15 where it hardly moves,
# 10 in the field, where only the ears and the lines of the harvester do. Always every nth, so that they are evenly apart.
FILM = ((5.0, 3), (7.5, 4), (8.7, 3), (9.5, 4), (10.0, 3), (11.0, 6), (14.5, 3), (17.0, 4))
MOVES, STANDS = 3, 30  # before and after the film: while something moves, and while nothing does
spec_ = importlib.util.spec_from_file_location("splash_anim", REPO / "tools/ui-mod/splash_anim.py")
sa = importlib.util.module_from_spec(spec_)
spec_.loader.exec_module(sa)


def pictures(spec):
    """Which of the sixty pictures a second the clip has, by number."""
    video, fin = spec["video"], spec["finale"]
    film = video["start_delay_ms"] / 1000, (video["start_delay_ms"] + video["duration_ms"]) / 1000
    moves = [(film[1], film[1] + video["eos_fade_ms"] / 1000)] + [(fin[k]["start_s"], fin[k]["start_s"] + fin[k]["duration_s"]) for k in ("title", "version")]

    def find(o):
        if isinstance(o, dict):
            if "from_s" in o and "to_s" in o and o.get("from_value") != o.get("to_value", 0):
                moves.append((o["from_s"], o["to_s"]))
            for v in o.values():
                find(v)
    find(spec["prologue"])
    car = fin["car_on"]
    edges = [car["first_on_s"], car["first_on_s"] + car["on_duration_s"], car["first_on_s"] + car["blink_period_s"]]
    out, last, was = [], -FPS, None
    for i in range(round(END_S * FPS)):
        t = i / FPS
        if film[0] <= t < film[1]:
            part = next(p for p in reversed(FILM) if t >= p[0] - 1e-6)
            every = part[1]
        else:
            part = every = MOVES if any(a - 1e-6 <= t <= b + 1.01 / FPS for a, b in moves) else STANDS
        # The first picture of every part, the moment a part has come to rest, and each blink of the lights.
        if part != was or i - last >= every or any(abs(t - e) < 0.5 / FPS for e in edges):
            out.append(i)
            last = i
        was = part
    return out


def use(upright):
    global ART, W, H, SPEC, PRO, FIN, BG, UPRIGHT
    UPRIGHT = upright
    W, H = (800, 1280) if upright else (1280, 800)
    ART = SPLASH / f"{W}x{H}"
    SPEC = json.loads((ART / "spec.json").read_text())
    PRO, FIN = SPEC["prologue"], SPEC["finale"]
    BG = tuple(int(PRO["bg"][i:i + 2], 16) for i in (1, 3, 5))


use(False)


def at(anim, t):
    """The value of one animation of the spec at t."""
    if t <= anim["from_s"]:
        return anim["from_value"]
    if t >= anim["to_s"]:
        return anim["to_value"]
    seg = sa._make_seg(anim["from_s"], anim["from_value"], anim["to_s"], anim["to_value"], anim.get("bezier") or anim.get("easing"))
    x0, y0, x1, y1, x2, y2, x3, y3 = seg
    u = sa._solve_cubic_u(x0, x1, x2, x3, t)
    o = 1 - u
    return o ** 3 * y0 + 3 * o * o * u * y1 + 3 * o * u * u * y2 + u ** 3 * y3


@lru_cache(None)
def picture(name):
    return Image.open((ART / name).resolve()).convert("RGBA")


@lru_cache(64)
def reduced(name, w, h):
    """Smaller first, with a filter that sees every pixel; what is left to scale is close to 1."""
    im = picture(name)
    return im if w >= im.width and h >= im.height else im.resize((max(1, w), max(1, h)), Image.LANCZOS)


def draw(cv, name, x, y, w=None, h=None, op=1.0, clip=None):
    """Lay a picture on the canvas (float RGB), at any fraction of a pixel. clip: x0, y0, x1, y1 in pixels of the stage."""
    if op <= 0.002:
        return
    im = picture(name)
    w, h = w or im.width, h or im.height
    im = reduced(name, round(w), round(h))
    x0, y0 = max(0, int(np.floor(x)) - 1), max(0, int(np.floor(y)) - 1)
    x1, y1 = min(W, int(np.ceil(x + w)) + 1), min(H, int(np.ceil(y + h)) + 1)
    if clip:
        x0, y0, x1, y1 = max(x0, clip[0]), max(y0, clip[1]), min(x1, clip[2]), min(y1, clip[3])
    if x1 <= x0 or y1 <= y0:
        return
    sx, sy = im.width / w, im.height / h
    pre = np.asarray(im, np.float32) / 255
    if abs(sx - 1) < 1e-6 and abs(sy - 1) < 1e-6 and float(x).is_integer() and float(y).is_integer():
        part = np.zeros((y1 - y0, x1 - x0, 4), np.float32)
        a0, b0 = int(x0 - x), int(y0 - y)
        src = pre[max(0, b0):b0 + y1 - y0, max(0, a0):a0 + x1 - x0]
        part[max(0, -b0):max(0, -b0) + src.shape[0], max(0, -a0):max(0, -a0) + src.shape[1]] = src
        part[..., :3] *= part[..., 3:]
    else:
        lay = [Image.fromarray(pre[..., c] * (pre[..., 3] if c < 3 else 1)).transform(
            (x1 - x0, y1 - y0), Image.AFFINE, (sx, 0, (x0 - x) * sx, 0, sy, (y0 - y) * sy), Image.BILINEAR) for c in range(4)]
        part = np.stack([np.asarray(q, np.float32) for q in lay], -1)
    cv[y0:y1, x0:x1] = cv[y0:y1, x0:x1] * (1 - part[..., 3:] * op) + part[..., :3] * op


def rect(cv, box, op, clip=None):
    x0, y0, x1, y1 = (int(round(v)) for v in (box["x"], box["y"], box["x"] + box["w"], box["y"] + box["h"]))
    if op > 0:
        cv[max(0, y0):y1, max(0, x0):x1] = cv[max(0, y0):y1, max(0, x0):x1] * (1 - op) + np.asarray(BG, np.float32) / 255 * op


def version_slide(cv, t):
    v = PRO["version_transition"]
    if v["mode"] != "landscape_slide":  # upright: the old digits go, the new ones are not in the clip (start_overlay.py)
        rect(cv, v["cover_box"], at(dict(from_s=v["from_s"], to_s=min(v["to_s"], v["from_s"] + 0.2), from_value=0.0, to_value=1.0, bezier="Smoothstep"), t))
        return
    b = v["box"]
    rect(cv, b, 1)
    dx = at(dict(from_s=v["from_s"], to_s=v["to_s"], from_value=0.0, to_value=v["slide_dx"], bezier="Smoothstep"), t)
    draw(cv, v["stock_image"], b["x"] + dx, b["y"])


def prologue(cv, t):
    logo_s = PRO["slide"]["anim"]["to_s"]  # the logo with the X is one picture from here on
    if t < logo_s:
        draw(cv, PRO["stock_image"], 0, 0)
        rect(cv, PRO["dj_cover"]["box"], at(PRO["dj_cover"]["anim"], t))
        sl, dx = PRO["slide"], at(PRO["slide"]["anim"], t)
        if t >= sl["anim"]["from_s"]:
            rect(cv, sl["box"], 1)
            draw(cv, sl["image"], sl["box"]["x"] + dx, sl["box"]["y"], sl["box"]["w"], sl["box"]["h"])
        for k in ("x_stroke_a", "x_stroke_b"):
            b, shown = PRO[k]["box"], at(PRO[k]["reveal"], t)
            if t >= PRO[k]["reveal"]["from_s"]:
                rect(cv, dict(x=b["x"] + dx, y=b["y"], w=b["w"], h=b["h"]), 1 if k == "x_stroke_a" else 0)
                draw(cv, PRO[k]["image"], b["x"] + dx, b["y"], b["w"], b["h"], clip=(0, 0, W, int(round(b["y"] + shown))))
        if t >= PRO["version_transition"]["from_s"]:
            version_slide(cv, t)
        return
    fly, zm, mk = PRO["fly"], PRO["zoom"], PRO["mark"]
    if t < fly["end_s"]:
        draw(cv, PRO["logo_image"], 0, 0)
        version_slide(cv, t)
        rect(cv, fly["engine_cover"]["box"], at(dict(fly["engine_cover"]["anim"], to_value=1.0), t))
        rect(cv, fly["x_cover"]["box"], 1 if t >= fly["start_s"] else 0)
        rect(cv, fly["version_cover"]["box"], at(fly["version_cover"]["anim"], t))
        if t >= fly["start_s"]:
            if PRO.get("rmz2_rebased") and fly.get("rmz2_icon_cover_box"):  # SYSTEM ONE's own picture has a slightly larger logo
                rect(cv, fly["rmz2_icon_cover_box"], 1)
                s = mk["k_logo"] / mk["px_per_unit"] * at(dict(from_s=fly["start_s"], to_s=fly["end_s"], from_value=fly.get("rmz2_icon_scale_from", 1.104), to_value=1.0, bezier="Smoothstep"), t)
                draw(cv, mk["image"], mk["o_logo"][0] - mk["unit_origin"][0] * s, mk["o_logo"][1] - mk["unit_origin"][1] * s, mk["size"][0] * s, mk["size"][1] * s)
            x, y = at(fly["x_anim"], t), at(fly["y_anim"], t)
            y += at(fly["lift_up"], t) if t < fly["lift_down"]["from_s"] else at(fly["lift_down"], t)
            m = at(fly["morph_anim"], t)
            for name, (w, h), op in ((fly["start_image"], fly["start_size"], 1 - m), (fly["end_image"], fly["end_size"], m)):
                draw(cv, name, x - w / 2, y - h / 2, w, h, op)
        return
    end_op = at(zm["end_fade"], t)
    if end_op < 1:
        ox, oy, k = at(zm["x_anim"], t), at(zm["y_anim"], t), at(zm["scale_anim"], t)
        if t >= zm["start_s"]:
            f = zm["field_canvas_px_to_stage"] * mk["k_logo"] / zm["k_end"] * k
            (fw, fh), (ax, ay) = zm["field_size"], zm["field_anchor_px"]
            draw(cv, zm["field_image"], ox - ax * f, oy - ay * f, fw * f, fh * f)
        s = mk["k_logo"] / mk["px_per_unit"] * k
        draw(cv, mk["image_x"], ox - mk["unit_origin"][0] * s, oy - mk["unit_origin"][1] * s, mk["size"][0] * s, mk["size"][1] * s,
             at(zm["mark_fade"], t))
        if t >= zm["start_s"]:
            i = at(zm["iris_grow"], t) if t < zm["iris_hold"]["from_s"] else at(zm["iris_hold"], t)
            r = 1024 * i
            for b in ((0, 0, W, oy - r), (0, oy + r, W, H - oy - r), (0, 0, ox - r, H), (ox + r, 0, W - ox - r, H)):
                if b[2] > 0 and b[3] > 0:
                    rect(cv, dict(x=b[0], y=b[1], w=b[2], h=b[3]), 1)
            draw(cv, zm["iris_image"], ox - r, oy - r, 2 * r, 2 * r)
    if end_op > 0:
        top = np.zeros_like(cv)
        draw(top, zm["end_still_image"], 0, 0, W, H)
        draw(top, FIN["vignette"], 0, 0)
        cv[:] = cv * (1 - end_op) + top * end_op


def finale(cv, t):
    draw(cv, FIN["background"], 0, 0, W, H)
    c = FIN["car_on"]
    on = t >= c["first_on_s"] and (t - c["first_on_s"]) % c["blink_period_s"] < c["on_duration_s"]
    for car in ("car_off",) + (("car_on",) if on else ()):
        draw(cv, FIN[car]["image"], FIN[car]["x"], FIN[car]["y"], FIN[car]["w"], FIN[car]["h"])
    draw(cv, FIN["vignette"], 0, 0)


def frame(t, film=None):
    """One moment as RGB. film: the frame of the clip that belongs there."""
    cv = np.empty((H, W, 3), np.float32)
    cv[:] = np.asarray(BG, np.float32) / 255
    v = SPEC["video"]
    start, end = v["start_delay_ms"] / 1000, (v["start_delay_ms"] + v["duration_ms"]) / 1000
    if t < start - 1e-6:
        prologue(cv, t)
    else:
        gone = at(dict(from_s=end, to_s=end + v["eos_fade_ms"] / 1000, from_value=0.0, to_value=1.0, bezier="OutQuad"), t)
        if gone > 0:
            finale(cv, t)
        if gone < 1 and film is not None:
            cv[:] = cv * gone + film.astype(np.float32) / 255 * (1 - gone)
        n = FIN["title"]
        draw(cv, n["image"], n["x"], n["y"], n["w"], n["h"],
             at(dict(from_s=n["start_s"], to_s=n["start_s"] + n["duration_s"], from_value=0.0, to_value=1.0, bezier=n["easing"]), t))
    return (np.clip(cv, 0, 1) * 255 + 0.5).astype(np.uint8)


def film_frames(path):
    out = subprocess.run(["ffmpeg", "-v", "error", "-i", str(path), "-vf", f"scale={W}:{H}:flags=lanczos:in_color_matrix=bt709:in_range=tv,format=rgb24",
                          "-r", str(FPS), "-f", "rawvideo", "-"], stdout=subprocess.PIPE, check=True).stdout
    return np.frombuffer(out, np.uint8).reshape(-1, H, W, 3)


def work(job):
    t, film = job
    out = frame(t, film)
    return (np.rot90(out, -1) if UPRIGHT else out).tobytes()


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--upright", action="store_true")
    ap.add_argument("--film", type=Path)
    ap.add_argument("--out", type=Path)
    ap.add_argument("--frame", type=float, action="append", default=[])
    ap.add_argument("--png", type=Path, help="with --frame: a folder")
    ap.add_argument("--bitrate", default="1700k", help="two passes; it shares the bundle's room with the clip of the film")
    ap.add_argument("--jobs", type=int, default=3)
    a = ap.parse_args()
    use(a.upright)
    films = film_frames(a.film or SPLASH / "clips" / ("az04-systemone.mp4" if a.upright else "gen2-960x600.mp4"))
    start = SPEC["video"]["start_delay_ms"] / 1000

    def film_at(t):
        i = round((t - start) * FPS)
        return films[min(i, len(films) - 1)] if i >= 0 else None

    if a.frame:
        for t in a.frame:
            Image.fromarray(frame(t, film_at(t))).save(a.png / f"{t:06.3f}.png")
        return
    shown = pictures(SPEC)
    n = len(shown)
    master = a.out.with_suffix(".master.mkv")
    enc = subprocess.Popen(["ffmpeg", "-v", "error", "-y", "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", "1280x800", "-r", "1", "-i", "-",
                            "-vf", "scale=out_color_matrix=bt709:out_range=tv,format=yuv420p", "-c:v", "ffv1", str(master)], stdin=subprocess.PIPE)
    with ProcessPoolExecutor(a.jobs, initializer=use, initargs=(a.upright,)) as pool:
        for i in range(0, n, 24):
            for raw in pool.map(work, [(j / FPS, film_at(j / FPS)) for j in shown[i:i + 24]]):
                enc.stdin.write(raw)
    enc.stdin.close()
    if enc.wait():
        sys.exit("ffmpeg failed")
    # No B-frames, few references and no CABAC, as in the clip of the film: the RK3288 decodes it beside a loading Engine. The first picture
    # is compared with the one on the screen, the last one stays: both nearly without loss.
    x264 = f"aq-mode=2:aq-strength=0.9:threads=3:zones=0,{sum(i < 2.2 * FPS for i in shown) - 1},q=14/{n - 4},{n - 1},q=14"

    def when(a, b):
        """setpts: picture N of the master goes to its own time. Halved again and again: ffmpeg reads no long sums."""
        return str(shown[a]) if b - a == 1 else f"if(lt(N,{(a + b) // 2}),{when(a, (a + b) // 2)},{when((a + b) // 2, b)})"
    for step in (1, 2):
        subprocess.run(["ffmpeg", "-v", "error", "-y", "-i", str(master), "-vf", f"settb=1/{FPS},setpts='{when(0, n)}'", "-fps_mode", "passthrough", "-enc_time_base", f"1/{FPS}",
                        "-c:v", "libx264", "-preset", "veryslow", "-profile:v", "high", "-level", "3.2",
                        "-b:v", a.bitrate, "-maxrate", "5000k", "-bufsize", "6000k", "-bf", "0", "-refs", "2", "-coder", "0", "-weightp", "0",
                        "-g", "60", "-x264-params", x264, "-pass", str(step), "-passlogfile", str(master),
                        "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv", "-map_metadata", "-1",
                        "-fflags", "+bitexact", "-movflags", "+faststart", "-an", *(["-f", "null", "-"] if step == 1 else [str(a.out)])], check=True)
    for f in master.parent.glob(master.name + "*"):
        f.unlink()
    print(f"{a.out}: {n} pictures, {a.out.stat().st_size} bytes")


if __name__ == "__main__":
    main()
