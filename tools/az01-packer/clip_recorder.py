#!/usr/bin/env python3
"""Sandbox only (clip-recorder.sh), never shipped: the hands of whoever is filmed, and the camera.

It works the real Engine through stem-fx-probe.qml (JavaScript in the running interface, real touches), sets the film's clock
(clip-clock.c) and joins pictures and sound. A scene prepares at normal speed and then hands `film` a list of (seconds, JavaScript):
the seconds are Engine's own, so a scene looks the same on a slow and on a fast host.
"""
import argparse
import fcntl
import importlib
import json
import mmap
import os
import queue
import re
import sqlite3
import struct
import subprocess
import sys
import threading
import time
import urllib.request
import wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

try:
    import numpy as np
except ImportError:  # clip-recorder.sh sets the clock without it
    np = None

PAGE = "<4I3q"  # struct page of clip-clock.c


class Clock:
    """The page every filmed program takes its time from."""

    def __init__(self, path):
        if not os.path.exists(path) or os.path.getsize(path) < 4096:
            with open(path, "wb") as f:
                f.write(struct.pack(PAGE, 0, 1, 1, 0, *(2 * [time.monotonic_ns()]), time.time_ns() - time.monotonic_ns()).ljust(4096, b"\0"))
            os.chmod(path, 0o644)
        self.file = open(path, "r+b")
        self.page = mmap.mmap(self.file.fileno(), 4096)

    def read(self):
        return list(struct.unpack_from(PAGE, self.page))

    def shown(self, real=None):
        """The film's CLOCK_MONOTONIC, ns."""
        _, num, den, _, real0, shown0, _ = self.read()
        return shown0 + ((real if real is not None else time.monotonic_ns()) - real0) * num // den

    def set(self, slow=None, rec=None):
        fcntl.flock(self.file, fcntl.LOCK_EX)  # the camera changes the rate too (clip-clock.c, find_slow)
        try:
            self._set(slow, rec)
        finally:
            fcntl.flock(self.file, fcntl.LOCK_UN)

    def _set(self, slow, rec):
        seq, num, den, was, real0, shown0, date = self.read()
        struct.pack_into("<I", self.page, 0, seq + 1)
        real = time.monotonic_ns()
        shown = self.shown(real)
        if slow is not None:
            num, den = 100, round(100 * slow)
        struct.pack_into(PAGE, self.page, 0, seq + 1, num, den, was if rec is None else int(rec), real, shown, date)
        struct.pack_into("<I", self.page, 0, seq + 2)

    def wall(self, clock):
        """What the unit's own clock says from now on (HH:MM:SS, UTC), so that two takes of one film agree. The running time is not touched."""
        h, m, s = map(int, clock.split(":"))
        seq, num, den, rec, real, shown, _ = self.read()
        day = time.time_ns() // (86400 * 10 ** 9) * 86400 * 10 ** 9
        struct.pack_into("<I", self.page, 0, seq + 1)
        struct.pack_into(PAGE, self.page, 0, seq + 1, num, den, rec, real, shown, day + (h * 3600 + m * 60 + s) * 10 ** 9 - self.shown())
        struct.pack_into("<I", self.page, 0, seq + 2)

    def sleep(self, seconds):
        end = self.shown() + int(seconds * 1e9)
        while self.shown() < end:
            time.sleep(0.02)


p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
p.add_argument("--port", type=int, default=9120)
p.add_argument("--js", help="run one expression in a held sandbox and print its value")
p.add_argument("--root", default="", help="the sandbox's root directory")
p.add_argument("--rate", type=float, help="only set the clock: this many times slower")
p.add_argument("--out", default=".")
p.add_argument("--board", default="JC11")
p.add_argument("--engine", type=int, default=0)
p.add_argument("--slow", type=float, default=8)
p.add_argument("--screen", default="1280x800")
p.add_argument("--rate-hz", type=int, default=44100)
p.add_argument("--gen-record", default="gen_record")
p.add_argument("--hold", action="store_true")
p.add_argument("scenes", nargs="*")


class Probe:
    """Commands for the interface, answered one at a time."""

    def __init__(self, port, root):
        waiting, answers = queue.Queue(), {}
        self.waiting, self.answers, self.number = waiting, answers, 0

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def answer(self, value):
                b = json.dumps(value).encode()
                try:
                    self.send_response(200)
                    self.send_header("Content-Length", str(len(b)))
                    self.end_headers()
                    self.wfile.write(b)
                except OSError:
                    pass

            def do_GET(self):
                if self.path == "/records":  # both turntables start
                    open(root + "/tmp/records-turn", "w").close()
                    return self.answer({})
                try:
                    self.answer(waiting.get(timeout=1.0))
                except queue.Empty:
                    self.answer({})

            def do_POST(self):
                body = self.rfile.read(int(self.headers.get("Content-Length") or 0)).decode()
                if self.path == "/run":
                    return self.answer(outer.run(body))
                v = json.loads(body)
                if v["id"] in answers:
                    answers[v["id"]].put(v)
                self.answer({})

        outer = self
        ThreadingHTTPServer.allow_reuse_address = True
        threading.Thread(target=ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever, daemon=True).start()

    def run(self, code, seconds=60):
        self.number += 1
        i, box = self.number, queue.Queue()
        self.answers[i] = box
        self.waiting.put({"id": i, "js": code})
        try:
            return box.get(timeout=seconds)
        except queue.Empty:
            return {"error": "no answer in %d s" % seconds}
        finally:
            self.answers.pop(i, None)

    def js(self, code, seconds=60):
        v = self.run(code, seconds)
        if v.get("error"):
            raise RuntimeError("%s: %s" % (code[:100], v["error"]))
        return v.get("value")


class Film:
    def __init__(self, a):
        self.a, self.R, self.O = a, a.root, a.out
        self.clock = Clock(a.root + "/tmp/clip/clock")
        self.probe = Probe(a.port, a.root)
        self.js = self.probe.js

    def say(self, *args):
        print(time.strftime("%H:%M:%S", time.gmtime()), *args, flush=True)

    def until(self, what, ok, seconds, every=0.3):
        """Engine's answer to `what` (JavaScript) once it is as wanted; an answer that never comes is an error."""
        end = time.time() + seconds
        v = None
        while time.time() < end:
            if self.a.engine and not os.path.exists("/proc/%d" % self.a.engine):
                raise RuntimeError("Engine is gone")
            v = self.js(what)
            if ok(v):
                return v
            time.sleep(every)
        raise RuntimeError("%s stayed %s" % (what[:100], json.dumps(v)[:300]))

    def logged(self, text, seconds):
        """Engine's log has this text."""
        end = time.time() + seconds
        while time.time() < end:
            with open(self.O + "/engine.log", errors="replace") as log:
                if text in log.read():
                    return
            time.sleep(0.3)
        raise RuntimeError("never logged: " + text)

    def shot(self, name):
        self.js("(shots = [], shot(%s))" % json.dumps(name))
        try:
            self.until("shots.length", bool, 20, 0.2)
        except RuntimeError as e:
            self.say("no picture", name, e)

    def mark(self, **what):
        """Looks these things of the screen up before the film: searching the whole scene during it would stop the picture. A step then says
        tap("name")."""
        for name, js in what.items():
            if not self.js("(stubbed.%s = %s, !!stubbed.%s)" % (name, js, name)):
                raise RuntimeError("nothing to mark as " + name)

    def wall(self, clock):
        self.clock.wall(clock)

    # ---- what a user does ----
    def ready(self):
        """Engine's interface is up and its first-start dialogs are closed."""
        self.until("PlanckGUI.views && PlanckGUI.views.performanceViewController ? 1 : 0", bool, 120, 1)
        time.sleep(4)
        for _ in range(3):
            self.js("dismiss()")
            time.sleep(1)

    def setting(self, query):
        """A setting of EngineX as the Web Console writes it, for the start of a scene: "dvsDeck3=off"."""
        self.js("""(function () { const m = find(o => o.scCall !== undefined)[0]; m.scCall(%s); return 1 })()""" % json.dumps(query))
        time.sleep(1)

    def library(self, drive):
        """What the drive's library holds: {track id: (title, bpm, analysed)}."""
        path = "%s/drives/%s/Engine Library/Database2/m.db" % (self.O, drive)
        if not os.path.exists(path):
            return {}
        with sqlite3.connect("file:%s?mode=ro" % path, uri=True, timeout=5) as db:
            return {i: (t or os.path.basename(p or ""), b, a) for i, t, b, a, p in db.execute("select id, title, bpm, isAnalyzed, path from Track")}

    def rows(self):
        """The track list as it is now: {track id: row}."""
        out, at = {}, 0
        self.js("(tr('/GUI/CloseDialogs').state = true, 1)")
        time.sleep(0.8)
        self.js("(tr('/GUI/ShowBrowseView').state = true, tapText('Playlists'))")
        time.sleep(0.8)
        self.js("tapText('Collection')")
        time.sleep(1.2)
        while True:
            self.js("(find(o => o.objectName === 'Browser_TrackList')[0].pCurrentIndex.translator.unnormalized = %d, 1)" % at)
            time.sleep(0.5)
            seen = self.js("find(o => o.objectName === 'EmbeddedTracklistRowDelegate' && shown(o)).map(r => [r.index, String(r.modelData.trackId)])")
            new = {int(i) & 0xffffffff: n for n, i in seen}
            if not set(new) - set(out):
                return out
            out.update(new)
            at = max(out.values())

    def load(self, deck, title, drive="GIGS"):
        """A track of the library, from the track list as a DJ takes it. (A file loaded by its path has no title on the deck.)"""
        have = self.library(drive)
        if not any(title in v[0] for v in have.values()):
            self.bring(drive, title)
            have = self.library(drive)
        track = sorted((i for i, v in have.items() if title in v[0]), key=lambda i: len(have[i][0]))[0]
        row = self.rows()[track]
        for _ in range(3):
            self.js("(find(o => o.objectName === 'Browser_TrackList')[0].pCurrentIndex.translator.unnormalized = %d, 1)" % row)
            time.sleep(0.4)
            self.js("(tr('/Client/Librarian/LoadToDeck%d').state = true, 1)" % deck)
            try:
                v = self.until("[get('/Engine/Deck%d/Track/SongName').string, deck(%d)]" % (deck, deck),
                               lambda v: v[0] == have[track][0] and v[1]["loaded"] and v[1]["analyzed"] and abs(v[1]["original"] - have[track][1]) < 0.6, 45, 0.5)
                self.say("deck", deck, v)
                return v[1]
            except RuntimeError as e:
                self.say("again:", e)
        raise RuntimeError("%s did not load" % title)

    def bring(self, drive, part=""):
        """The files in music/ of the drive with this in their names get into its library, not analysed yet."""
        files = sorted(n for n in os.listdir("%s/drives/%s/music" % (self.O, drive)) if part in n)
        have = {os.path.basename(p) for p in self.paths(drive)}
        for n in files:
            if n not in have:
                self.js("importTrack(%s)" % json.dumps("/media/%s/music/%s" % (drive, n)))
                for _ in range(40):
                    time.sleep(0.5)
                    if any(os.path.basename(p) == n for p in self.paths(drive)):
                        break
        self.say("library", len(self.library(drive)))

    def analyse(self, drive="GIGS"):
        """Every file in music/ of the drive is in its library with its analysis."""
        self.bring(drive)
        for i, (title, _, done) in self.library(drive).items():
            if not done:
                self.load(1, title, drive)
                for _ in range(30):
                    if self.library(drive)[i][2]:
                        break
                    time.sleep(0.5)

    def paths(self, drive):
        path = "%s/drives/%s/Engine Library/Database2/m.db" % (self.O, drive)
        if not os.path.exists(path):
            return []
        with sqlite3.connect("file:%s?mode=ro" % path, uri=True, timeout=5) as db:
            return [r[0] or "" for r in db.execute("select path from Track")]

    def camera(self, name):
        """The camera runs, and the film's time is slow."""
        clip = self.R + "/tmp/clip/"
        open(clip + "log", "w").close()  # Engine keeps it open and appends
        master = "%s/%s-picture.mkv" % (self.O, name)
        w, h = self.a.screen.split("x")
        camera = subprocess.Popen(["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-f", "rawvideo", "-pixel_format", "rgba", "-video_size", w + "x" + h,
                                   "-framerate", "60", "-i", clip + "video", "-vf", "vflip", "-c:v", "libx264rgb", "-preset", "ultrafast", "-qp", "0", master])
        self.clock.set(slow=self.a.slow)
        time.sleep(0.5)
        self.clock.set(rec=True)
        return master, camera, time.time()

    def cut(self, name, master, camera, t0):
        self.js("(probe.Window.window.update(), 1)", 300)
        self.clock.sleep(0.1)
        self.clock.set(rec=False)
        self.js("(probe.Window.window.update(), 1)", 300)
        try:
            camera.wait(timeout=60)
        except subprocess.TimeoutExpired:
            self.say("the camera did not stop")
            camera.kill()
        self.clock.set(slow=1)
        self.say("%s: filmed in %.0f s" % (name, time.time() - t0))
        return self.join(name, master)

    def film(self, name, steps, tail=1.0, head=0.5, during=None):
        """steps: (seconds, JavaScript) in the film's time. `head` seconds of a still picture before, `tail` after. during(start): called while
        the steps run; start: when they began, in the interface's Date.now()."""
        take = self.camera(name)
        self.js("(probe.Window.window.update(), 1)")
        self.clock.sleep(head)
        # One timer of the interface for every step. (All steps from one repeating timer: only the first touch arrived.)
        start = self.js("""(function (steps) {
            shots = []
            for (const s of steps) later(s[0] * 1000, "try { " + s[1] + " } catch (e) { console.warn('CLIP step ' + e) }")
            later(steps[steps.length - 1][0] * 1000 + 20, "shots = ['done']")
            return Date.now()
        })(%s)""" % json.dumps(steps))
        if during:
            during(start)
        while self.js("Date.now()") < start + steps[-1][0] * 1000 - 500:
            self.clock.sleep(0.3)
        self.until("shots.length", bool, 120, 0.5)
        self.clock.sleep(tail)
        return self.cut(name, *take)

    def join(self, name, master):
        """Picture and sound on the film's clock; the log says whether a unit would have shown the same."""
        clip = self.R + "/tmp/clip/"
        log = open(clip + "log").read()
        with open("%s/%s.log" % (self.O, name), "w") as f:
            f.write(log)
        first = int(re.search(r"VIDEO first refresh \d+ at (\d+) ns", log).group(1))
        sound = re.search(r"AUDIO first sound at (\d+) ns, rate (\d+)", log)
        refreshes = int(re.search(r"VIDEO last refresh (\d+)", log).group(1)) - int(re.search(r"VIDEO first refresh (\d+)", log).group(1)) + 1
        late, gaps = re.findall(r"VIDEO late refresh \d+ by (\d+)", log), re.findall(r"AUDIO gap", log)
        out = "%s/%s.mkv" % (self.O, name)
        args = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-i", master]
        if sound:
            data = open(clip + "audio", "rb").read()
            rate, off = int(sound.group(2)), (first - int(sound.group(1))) * int(sound.group(2)) // 10 ** 9
            data = data[off * 4:] if off >= 0 else bytes(-off * 4) + data
            data = data[:refreshes * rate // 60 * 4]
            wav = "%s/%s-sound.wav" % (self.O, name)
            with wave.open(wav, "wb") as f:
                f.setnchannels(2); f.setsampwidth(2); f.setframerate(rate); f.writeframes(data)
            args += ["-i", wav, "-c:a", "copy"]
        subprocess.run(args + ["-c:v", "copy", out], check=True)
        os.unlink(master)
        self.say("%s: %.2f s, %d refreshes, %d of them late (%d pictures lost), %d gaps in the sound" % (
            name, refreshes / 60, refreshes, len(late), sum(map(int, late)), len(gaps)))
        subprocess.run(["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-i", out, "-vf", "fps=2,scale=426:-1,tile=6x8", "-frames:v", "1", "%s/%s.png" % (self.O, name)], check=False)
        return out

    # ---- a record under a hand ----
    def record(self, deck, profile, start, speeds, at=0.0):
        """The timecode record on CH3 or CH4: its maker's profile, where the needle goes down (seconds into the record), and how it moves.
        at: the record turns already, and only what comes after these seconds is new."""
        raw, wav = "%s/record%d.f32" % (self.O, deck), self.R + "/tmp/record%d.wav" % deck
        speeds.astype("<f4").tofile(raw)
        subprocess.run([self.a.gen_record, profile, str(start), raw, wav if not at else wav + ".new"], check=True)
        os.unlink(raw)
        if at:
            skip = 44 + int(at * RATE) * 4
            with open(wav + ".new", "rb") as new, open(wav, "r+b") as old:
                new.seek(skip)
                old.seek(skip)
                old.write(new.read())
            os.unlink(wav + ".new")


RATE = 44100


def turning(moves, seconds):
    """The speed of a record at every sample. moves: [(seconds, speed, or None while the needle is up, or a function of the time since then)];
    from one to the next the hand takes 60 ms."""
    out, frm = np.full(int(seconds * RATE), np.nan), np.nan
    moves = sorted(moves, key=lambda m: m[0])
    for k, (at, to) in enumerate(moves):
        i, j = int(at * RATE), int(moves[k + 1][0] * RATE) if k + 1 < len(moves) else len(out)
        t = np.arange(max(0, j - i)) / RATE
        aim = np.full(len(t), np.nan if to is None else 0.0 if callable(to) else to)
        if callable(to):
            aim = to(t)
        if to is not None and not np.isnan(frm):
            x = np.clip(t / 0.06, 0, 1)
            aim = frm + (aim - frm) * (0.5 - 0.5 * np.cos(np.pi * x))
        out[i:i + len(t)] = aim[:len(out) - i]
        if len(t):
            frm = out[min(i + len(t), len(out)) - 1]
    return out


def travel(speeds):
    """How far the record has turned, in seconds of it."""
    return np.cumsum(np.nan_to_num(speeds)) / RATE


def motor(seconds=0.7):
    """A platter's start: a direct drive needs about that long."""
    return lambda t: np.minimum(1.0, t / seconds)


RECORDS = '(function () { const x = new XMLHttpRequest(); x.open("GET", server + "/records"); x.send() })()'


def tap_row(label, value):
    """A finger on `value` in the settings row called `label`."""
    return "tap(%s)" % row_value(label, value)


def row_value(label, value):
    return ("(function () { const l = find(o => o.text === %s && 'font' in o && shown(o))[0]; if (!l) throw new Error('no row %s'); const y = box(l).y + l.height / 2;"
            " const v = find(o => o.text === %s && 'font' in o && shown(o) && Math.abs(box(o).y + o.height / 2 - y) < 30)[0]; if (!v) throw new Error('no value'); return v })()"
            % (json.dumps(label), label, json.dumps(value)))


def tap(name):
    """A finger on what Film.mark found under this name: JavaScript for a step of a film."""
    return "tap(stubbed.%s)" % name


def main():
    a = p.parse_args()
    if a.js:
        with urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:%d/run" % a.port, data=a.js.encode()), timeout=70) as r:
            print(json.dumps(json.load(r), ensure_ascii=False))
        return 0
    if a.rate is not None:
        Clock(a.root + "/tmp/clip/clock").set(slow=a.rate)
        return 0
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    from clip_scenes import SCENES
    f, rc = Film(a), 0
    try:
        if a.scenes[:1] not in (["startup"], ["settle"]):  # those begin with Engine's first pictures
            f.ready()
        for name in a.scenes:
            f.say("scene", name)
            SCENES[name](f)
    except Exception as e:  # the picture says more than the error
        f.say("FAIL", type(e).__name__, e)
        rc = 1
        try:
            f.clock.set(slow=1, rec=False)
            f.shot("fail")
        except Exception:
            pass
    while a.hold and not os.path.exists(a.out + "/stop") and os.path.exists("/proc/%d" % a.engine):
        subprocess.run("cp -u %s/tmp/shots/*.png %s/ 2>/dev/null" % (a.root, a.out), shell=True, check=False)
        time.sleep(1)
        if os.path.exists(a.out + "/again"):  # names of scenes, for one more try with clip_scenes.py as it is now
            names = open(a.out + "/again").read().split()
            os.unlink(a.out + "/again")
            try:
                import clip_dvs_hands
                import clip_scenes
                importlib.reload(clip_dvs_hands)
                importlib.reload(clip_scenes)
                for name in names:
                    f.say("scene", name)
                    clip_scenes.SCENES[name](f)
                f.say("again done")
            except Exception as e:
                f.say("FAIL", type(e).__name__, e)
                f.clock.set(slow=1, rec=False)
                f.shot("fail")
    return rc


if __name__ == "__main__":
    sys.exit(main())
