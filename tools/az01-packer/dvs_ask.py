#!/usr/bin/env python3
"""Asks a running PRIME 4 or SC LIVE 4 Engine with DVS (SBX_ASK=<script> dvs-sandbox.sh, #333, #506, #537).

    dvs_ask.py <script.py> <sandbox root> <work dir> <board> <deck>

The script has run(ask). `ask` puts songs on decks, turns records under a hand, writes settings and asks the interface in JavaScript
(dvs-ask-probe.qml). SBX_KEYLOCK=1 or 0: Key Lock on or off for every deck that gets a song; a deck follows its record the same way with both (#333).
SBX_BESIDE=1 (JP21, RMZ2): the unit's other turntable plays all the time as well: Deck 1 follows a record on AUX while Deck 2 on the microphone inputs is looked at,
or the other way round. Its fader is down, its record never changes, and at the end it is checked that its deck went evenly with it through all of the script.
SBX_CARTRIDGE=<mV> (JP21, RMZ2): the record on the microphone inputs comes straight from the cartridge, so loud and without the curve of a phono preamp.
SYSTEM ONE's motor platters are there: they turn when Engine starts their motors, and `ask.platter(deck, speed)` is a hand on one.
SBX_HOLD=1: the unit stays up afterwards; put JavaScript into <work dir>/ask.js and read <work dir>/ask.out.
"""
import http.server
import importlib.util
import json
import os
import queue
import re
import subprocess
import sys
import threading
import time
import wave

import numpy as np

RATE = 44100


def beats(path, bpm, seconds, tone=55.0):
    """A song with a kick on every beat (the first of four is louder), so Engine finds its tempo."""
    n = int(seconds * RATE)
    out = np.zeros(n)
    t = np.arange(int(0.12 * RATE)) / RATE
    kick = np.sin(2 * np.pi * (tone * t + 6.0 * (1 - np.exp(-t * 40)))) * np.exp(-t * 28)
    hat = np.random.default_rng(1).normal(size=int(0.03 * RATE)) * np.exp(-np.arange(int(0.03 * RATE)) / RATE * 180)
    step = 60.0 / bpm * RATE
    for k in range(int(n / step)):
        a = int(round(k * step))
        out[a:a + len(kick)] += (0.9 if k % 4 == 0 else 0.7) * kick[:n - a]
        b = int(round((k + 0.5) * step))
        if b < n:
            out[b:b + len(hat)] += 0.12 * hat[:n - b]
    pcm = (np.clip(out, -1, 1) * 20000).astype("<i2")
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(np.repeat(pcm, 2).tobytes())


def ramp(a, b, seconds):
    x = np.arange(int(seconds * RATE)) / (seconds * RATE)
    return a + (b - a) * (0.5 - 0.5 * np.cos(np.pi * x))


def steady(speed, seconds):
    return np.full(int(seconds * RATE), float(speed))


def turning(speed, seconds, wow=0.0010, flutter=0.0006):
    """A real turntable: wow once a turn, some flutter."""
    t = np.arange(int(seconds * RATE)) / RATE
    return speed * (1 + wow * np.sin(2 * np.pi * t / 1.8 * speed) + flutter * np.sin(2 * np.pi * 6.3 * t) + flutter / 2 * np.sin(2 * np.pi * 22 * t))


def record_clock(path, rate):
    """For SBX_REC: from s of the output to s of the record that was heard then. A host that stutters shifts the two against each other in the middle of a run, so it is
    looked at second by second (`path`: feel.rec.idx, one line for every block)."""
    idx = np.fromfile(path, "<u8").reshape(-1, 2).astype(float)
    apart, step = idx[:, 0] - idx[:, 1], max(1, int(rate / max(1.0, np.median(np.diff(idx[:, 1])))))  # blocks a second
    middle = np.array([np.median(apart[max(0, i - step // 2):i + step // 2 + 1]) for i in range(0, len(apart), max(1, step // 8))])
    at = idx[::max(1, step // 8), 1]
    clock = lambda t: t + np.interp(np.asarray(t) * rate, at, middle) / rate
    clock.moved = (float(middle.max()) - float(middle.min())) / rate
    return clock


UP = None  # the needle is up
BESIDE = 1.03  # how fast the other turntable turns (SBX_BESIDE)
MICS = ("JP21", "RMZ2")  # Deck 2's turntable is on MIC 1 and MIC 2 there, and its setting has a name of its own (ui_settings.go)
MARKS = 3600  # on a motor platter of the SYSTEM ONE
SECOND = "/tmp/dvs-pair3.wav"  # what the other turntable's input hears


def without_preamp(pcm):
    """What the cartridge gave a phono preamp that made this of it (RIAA: 3180, 318 and 75 us), as loud at 1 kHz."""
    n = 1 << int(np.ceil(np.log2(len(pcm) + RATE)))
    w = 2j * np.pi * np.fft.rfftfreq(n, 1 / RATE)
    curve = lambda w: (1 + w * 318e-6) / (1 + w * 3180e-6) / (1 + w * 75e-6)
    out = np.fft.irfft(np.fft.rfft(pcm.reshape(-1, 2).astype(float), n, axis=0) / (curve(w) / abs(curve(2j * np.pi * 1000)))[:, None], n, axis=0)[:len(pcm) // 2]
    top = np.percentile(np.abs(out), 99.5)
    return np.clip(np.round(out * (16000 / top)), -32768, 32767).astype("<i2").reshape(-1), 16000 / 32768


class Ask:
    def __init__(self, root, work, board, deck):
        self.root, self.work, self.board, self.deck = root, work, board, deck
        self.conf, self.trigger = root + "/data/enginex/ui/settings.conf", root + "/tmp/dvs-play-trigger"
        self.status_file = root + "/run/enginex-dvs.json"
        self.waiting, self.answers, self.number = queue.Queue(), {}, 0
        self.turn = 0.0
        self.lock, self.failed, self.rate_in = threading.Lock(), [], RATE
        self.log = open(work + "/ask.log", "a")
        self.beside = (1 if deck == 2 else 2) if os.environ.get("SBX_BESIDE") == "1" and board in MICS else 0
        self.beside_clock = []  # when, how much of the records had been heard, and which start of them it was
        self.starts = 0
        # SYSTEM ONE: turns a second of the left and the right motor platter, how loud the first and the second record are on their inputs, an input's hiss, and
        # how many marks a platter has (the bench's own part, dvs-sandbox-fixture.c)
        self.cartridge = float(os.environ.get("SBX_CARTRIDGE", "0"))
        self.unit = np.memmap(root + "/tmp/unit", "<f8", "w+", shape=(6,)) if board == "RMZ2" or board == "JP21" and self.cartridge else None
        if self.unit is not None:
            self.unit[:] = (0, 0, 1, 1, 10 ** (-102 / 20), MARKS)
            if board == "RMZ2":
                self.hands = {}
                threading.Thread(target=self.motors, daemon=True).start()
        me = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *a):
                pass

            def reply(self, b):
                try:
                    self.send_response(200); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
                except OSError:
                    pass

            def do_GET(self):
                if self.path == "/turn":  # sixty of them a second (dvs-freeze-check.py)
                    time.sleep(max(0.0, me.turn - time.time())); me.turn = max(me.turn, time.time() - 0.05) + 1 / 60
                    return self.reply(b"")
                try:
                    self.reply(json.dumps(me.waiting.get(timeout=0.5)).encode())
                except queue.Empty:
                    self.reply(b"")

            def do_POST(self):
                v = self.rfile.read(int(self.headers.get("Content-Length") or 0)).decode()
                box = me.answers.get(int(self.path.split("id=")[1]))
                if box:
                    box.put(json.loads(v))
                self.reply(b"{}")

        http.server.ThreadingHTTPServer.allow_reuse_address = True
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 18999), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()

    def say(self, *what):
        line = time.strftime("%H:%M:%S ") + " ".join(str(w) for w in what)
        self.log.write(line + "\n"); self.log.flush()

    def check(self, ok, what):
        self.say("ok  " if ok else "FAIL", what)
        if not ok:
            self.failed.append(what)
        return ok

    def js(self, code, seconds=20):
        with self.lock:
            self.number += 1
            i, box = self.number, queue.Queue()
        self.answers[i] = box
        self.waiting.put({"id": i, "js": code})
        try:
            v = box.get(timeout=seconds)
        finally:
            self.answers.pop(i, None)
        if "error" in v:
            raise RuntimeError(code[:120] + ": " + v["error"])
        return v["ok"]

    def until(self, code, seconds=60, every=0.25):
        end = time.time() + seconds
        while time.time() < end:
            try:
                v = self.js(code)
                if v:
                    return v
            except (RuntimeError, queue.Empty):
                pass
            time.sleep(every)
        raise RuntimeError("never true: " + code)

    def state(self, d=None):
        return self.js("look(%d)" % (d or self.deck))

    def dvs(self):
        try:
            return json.load(open(self.status_file))["decks"][self.deck - 1]
        except (OSError, ValueError, KeyError):
            return {}

    def settings(self, **kv):
        if self.beside:
            kv.setdefault("dvs_deck%d" % self.beside, "traktor")
        with open(self.conf + ".new", "w") as f:
            f.write("lang=en\n" + "".join("%s=%s\n" % ("dvs_mics" if k == "dvs_deck2" and self.board in MICS else k, v) for k, v in kv.items()))
        os.rename(self.conf + ".new", self.conf)
        want = kv.get("dvs_deck%d" % self.deck, "off")
        self.until('pack()["scDvsDeck%d"] === "%s"' % (self.deck, want), 20)  # the interface asks for the settings every few seconds
        for d in range(1, 5):
            if d != self.deck and "dvs_deck%d" % d in kv:
                self.until('pack()["scDvsDeck%d"] === "%s"' % (d, kv["dvs_deck%d" % d]), 20)
        for d in range(1, 5):
            if "dvs_start%d" % d in kv:
                self.until('pack()["scDvsStart%d"] === %d' % (d, kv["dvs_start%d" % d]), 20)
        end = time.time() + 10
        while bool(self.dvs().get("active")) != (want != "off") and time.time() < end:
            time.sleep(0.1)
        time.sleep(1.0)  # and the mixer hardware changes over

    def song(self, d, bpm, seconds=180):
        name = "/data/music/song-%d-%s.wav" % (d, bpm)
        beats(self.root + name, bpm, seconds)
        self.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file://%s"' % (d, name))
        self.until('opt("/Engine/Deck%d/Track/SongLoaded").state && opt("/Engine/Deck%d/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 1000' % (d, d, d), 90)
        if os.environ.get("SBX_KEYLOCK"):
            self.js('tr("/Engine/Deck%d/Track/KeyLock").state = %s' % (d, "true" if os.environ["SBX_KEYLOCK"] == "1" else "false"))
            self.say("     deck %d: Key Lock is %s" % (d, "on" if self.js('opt("/Engine/Deck%d/Track/KeyLock").state' % d) else "off"))

    def seek(self, d, seconds):
        self.js('tr("/Engine/Deck%d/Track/SetSongPosition").value = %f / ms(%d, "TrackLength")' % (d, seconds * 1000, d))

    def rate(self, d=None, seconds=3.0):
        """How fast the deck really goes through its song."""
        a = self.state(d); time.sleep(seconds); b = self.state(d)
        return (b["pos"] - a["pos"]) / (b["at"] - a["at"])

    def record(self, profile, moves, name="/tmp/dvs-scenario.wav", needle=None):
        """moves: [(seconds into the record where the needle goes down, speeds at every sample) or (UP, seconds)], one after the other.
        needle: one that hops when the record is spun (gen_record.c)."""
        pcm = []
        self.rate_in = self.input_rate()
        for start, what in moves:
            raw, wav = self.work + "/moves.f32", self.work + "/moves.wav"
            speeds = np.full(int(what * RATE), np.nan) if start is UP else what
            if self.rate_in != RATE:  # as many samples as the unit takes in that time, each of them a smaller step
                speeds = speeds[np.minimum((np.arange(int(len(speeds) * self.rate_in / RATE)) * RATE / self.rate_in).astype(int), len(speeds) - 1)] * RATE / self.rate_in
            speeds.astype("<f4").tofile(raw)
            subprocess.run([self.work + "/gen_record", profile, str(start or 0), raw, wav, *([needle] if needle else [])], check=True)
            pcm.append(np.fromfile(wav, "<i2")[22:])
        pcm = np.concatenate(pcm)
        if self.unit is not None and self.cartridge and (name == SECOND) == (self.deck == 1):  # on the microphone inputs, where 110 mV is all they take
            pcm, top = without_preamp(pcm)
            self.unit[3 if name == SECOND else 2] = self.cartridge / 110 / top
        with wave.open(self.root + name + ".new", "wb") as w:
            w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(pcm.tobytes())
        os.rename(self.root + name + ".new", self.root + name)
        if self.beside and name != SECOND:
            seconds, name = len(pcm) / 2 / RATE + 60.0, SECOND
            self.record("traktor_b", [(30.0, steady(BESIDE, seconds))], SECOND)
        return len(pcm) / 2 / RATE

    def platter(self, deck, speed):
        """A hand turns this platter so fast (1.0 = 33 1/3 rpm); None: it is left to its motor."""
        if speed is None:
            self.hands.pop(deck, None)
        else:
            self.hands[deck] = speed

    def motors(self):
        """SYSTEM ONE's platters: Engine tells the front panel to start a motor (controller 24 of channel 5 or 6), to stop it (25), and how fast (33 and 32, 14
        bits), which it reckons for a motor that is 22 % too steep (MotorizedTimecode.qml). A platter takes 0.3 s to its speed."""
        trace, at, on, now, fast, high = self.root + "/tmp/ctlseq-trace.log", 0, [0, 0], [0.0, 0.0], [1.0, 1.0], [0, 0]
        while True:
            try:
                with open(trace, errors="replace") as f:
                    f.seek(at)
                    lines = f.read().rsplit("\n", 1)
                    at += len(lines[0]) + 1 if len(lines) > 1 else 0
                for d, what, value in re.findall(r"OUT B([45]) (18|19|20|21) ([0-7][0-9A-F])", lines[0] if len(lines) > 1 else ""):
                    d, value = int(d) - 4, int(value, 16)
                    if what in ("18", "19"):
                        on[d] = int(what == "18")
                    elif what == "21":
                        high[d] = value
                    else:
                        fast[d] = ((high[d] << 7 | value) / 8191 + 0.22) / 1.22
            except OSError:
                pass
            for p in (0, 1):
                want = self.hands.get(p + 1, on[p] * fast[p])
                step = 2.0 if p + 1 in self.hands else 0.03
                now[p] += max(-step, min(step, want - now[p]))
                self.unit[p] = now[p] * 100 / 180
            time.sleep(0.01)

    def input_rate(self):
        """The unit's own capture rate; the records are written for it (gen_record cuts them for 44.1 kHz)."""
        try:
            found = re.findall(r"DVSSBX HW\|.*stream=1\|hw_rate=(\d+)", open(self.work + "/engine.log", errors="replace").read())
            return next((int(r) for r in reversed(found) if int(r) in (44100, 48000)), RATE)
        except OSError:
            return RATE

    def heard(self):
        """Seconds of the record the unit has heard."""
        try:
            with open(self.root + "/tmp/records-at", "rb") as f:
                return int.from_bytes(f.read(8), "little") / self.rate_in
        except OSError:
            return 0.0

    def beside_begin(self):
        self.song(self.beside, 126, 600)
        for line in open(self.conf):  # the mode the bench has begun with, for the scripts that keep it; and the other deck's beside it
            if line.split("=")[0] in ("dvs_deck%d" % self.deck, "dvs_mics" if self.deck == 2 else ""):
                self.settings(**{"dvs_deck%d" % self.deck: line.strip().split("=")[1]})
                break
        self.js("const l = opt('/Engine/Mixer/Channel%d/Volume/Level'); if (l) l.value = 0; far = []; farDeck = %d; 1" % (self.beside, self.beside))

        def listen():
            while True:
                if os.path.exists(self.trigger):
                    self.beside_clock.append((time.time(), self.heard(), self.starts))
                time.sleep(0.02)
        threading.Thread(target=listen, daemon=True).start()

    def beside_end(self):
        rows = np.array(self.js("(function () { const f = far; far = null; return f })()"), float) / 1000
        clock, worst, looks = np.array(self.beside_clock), 0.0, 0
        for n in range(1, self.starts + 1):
            c = clock[clock[:, 2] == n]
            c = c[c[:, 1] < c[:, 1].max() - 0.05]  # the seconds are the first record's: when it is over they stand, and the other turntable goes on
            if len(c) < 200:
                continue
            r = rows[(rows[:, 0] > c[0, 0] + 4.0) & (rows[:, 0] < c[-1, 0] - 0.3)]  # it has been found again, and the record has not stopped yet
            off = r[:, 1] - BESIDE * np.interp(r[:, 0], c[:, 0], c[:, 1])
            if len(off) > 5:  # one look alone may be an old one, when the interface was busy with a new song; a deck that slips stays beside its record
                off = np.median([off[:-2], off[1:-1], off[2:]], axis=0)
                worst, looks = max(worst, float(np.abs(off - np.median(off)).max())), looks + len(off)
        self.check(looks > 20 and worst < 0.15, "the other turntable all the while: Deck %d went with its own record, never more than %.3f s off it, in %d looks" % (self.beside, worst, looks))

    def start(self):
        self.starts += 1
        if os.environ.get("SBX_SLIP") == "1":  # any check once more with SLIP on: a needle that is put down elsewhere stays there (#506)
            self.js('tr("/Engine/Deck%d/Track/SlipMode").state = true' % self.deck)
        open(self.trigger, "w").close()
        self.at(0.01)

    def at(self, t, seconds=90):
        """Until the unit has heard t seconds of the record: a busy host plays its stand-in sound card slower than the clock on the wall."""
        end = time.time() + seconds
        while self.heard() < t:
            if time.time() > end:
                raise RuntimeError("the record stands at %.2f s, waited for %.2f" % (self.heard(), t))
            time.sleep(0.005)

    def engine(self):
        """[pid, seconds since it started, seconds of work of its interface thread]"""
        for pid in (p for p in os.listdir("/proc") if p.isdigit()):
            try:
                if os.readlink("/proc/%s/exe" % pid).endswith("/usr/Engine/Engine"):
                    f = open("/proc/%s/task/%s/stat" % (pid, pid)).read().rsplit(")", 1)[1].split()
                    tick = os.sysconf("SC_CLK_TCK")
                    return int(pid), float(open("/proc/uptime").read().split()[0]) - int(f[19]) / tick, (int(f[11]) + int(f[12])) / tick
            except OSError:
                pass
        return 0, 0.0, 0.0

    def calm(self, seconds):
        """Before something is timed for so long: Engine's interface waits once for a second or more, 170 to 180 s after it has started, with DVS or without, for a
        thread of its own. Not over that moment."""
        age = self.engine()[1]
        if age < 200 < age + seconds + 40:
            time.sleep(200 - age)

    def stop(self, wait=2.6):
        """Nothing on the input any more, for long enough that the deck is the DJ's again."""
        if os.path.exists(self.trigger):
            os.unlink(self.trigger)
        time.sleep(wait)

    def serve(self):
        """Questions from outside, for as long as somebody asks."""
        q, a, last = self.work + "/ask.js", self.work + "/ask.out", time.time()
        while time.time() - last < 900:
            if not os.path.exists(q):
                time.sleep(0.1); continue
            code, last = open(q).read(), time.time()
            os.unlink(q)
            if code.strip() == "quit":
                return
            try:
                if code.startswith("#py"):
                    v = {"ask": self, "np": np, "time": time, "steady": steady, "turning": turning, "ramp": ramp, "UP": UP, "out": None}
                    exec(code, v)
                    out = v["out"]
                else:
                    out = self.js(code)
            except Exception as e:  # the one who asks reads it
                out = "ERROR " + repr(e)
            with open(a + ".new", "w") as f:
                f.write(json.dumps(out, indent=1) + "\n")
            os.rename(a + ".new", a)


def main():
    script, root, work, board, deck = sys.argv[1:]
    ask, rc = Ask(root, work, board, int(deck)), 1
    try:
        ask.until("!!pack()", 100)
        time.sleep(3)
        ask.js('(function () { const d = opt("/Client/AlertDialog/Dismiss"); if (d) d.state = true })()')
        spec = importlib.util.spec_from_file_location("dvs_check", script)
        check = importlib.util.module_from_spec(spec)
        sys.modules["dvs_ask"] = sys.modules["__main__"]
        spec.loader.exec_module(check)
        if ask.beside:
            ask.beside_begin()
        check.run(ask)
        if ask.beside:
            ask.beside_end()
        ask.say("FAILED: %d" % len(ask.failed) if ask.failed else "PASS")
        rc = 1 if ask.failed else 0
    except Exception as e:  # said, and the sandbox ends
        ask.say("ERROR", repr(e))
    with open(work + "/ask.rc", "w") as f:
        f.write("%d\n" % rc)
    if os.environ.get("SBX_HOLD") == "1":
        ask.serve()
    try:
        ask.js("Planck.quit(QuitReasons.AnalyticsChange, true)", 5)
    except Exception:
        pass


if __name__ == "__main__":
    main()
