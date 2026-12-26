"""Driver of auto-tracklist-sandbox.sh (#199). Runs inside the sandbox's namespaces, never on a deck."""
import array
import http.server
import json
import math
import os
import queue
import shutil
import signal
import struct
import subprocess
import sys
import threading
import time
import urllib.request
import wave
from pathlib import Path

W = Path(sys.argv[1])
R = W / "root"
T0 = time.time()
LOG = open(W / "driver.log", "a", buffering=1)


def say(*a):
    line = f"{time.time() - T0:8.2f} " + " ".join(str(x) for x in a)
    print(line, flush=True)
    LOG.write(line + "\n")


# ---------------------------------------------------------------- JavaScript inside Engine
asks, answers = queue.Queue(), {}


class Ctrl(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        try:
            body = json.dumps(asks.get_nowait()).encode()
        except queue.Empty:
            body = b""
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        answers[self.path.split("id=")[1]] = json.loads(self.rfile.read(n))
        self.send_response(200)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def log_message(self, *a):
        pass


serial = 0


def js(code, timeout=20):
    global serial
    serial += 1
    ident = str(serial)
    asks.put({"id": ident, "js": code})
    end = time.time() + timeout
    while ident not in answers:
        if time.time() > end:
            raise TimeoutError("no answer from Engine: " + code[:80])
        time.sleep(0.01)
    out = answers.pop(ident)
    if "error" in out:
        raise RuntimeError(f"{out['error']} in {code[:120]}")
    return out.get("ok")


def wait(what, fn, timeout=30, every=0.2):
    end = time.time() + timeout
    while True:
        v = fn()
        if v:
            return v
        if time.time() > end:
            raise TimeoutError("timed out: " + what)
        time.sleep(every)


# ---------------------------------------------------------------- the deck's programs
procs = {}


def chroot_env(*extra):
    return ["chroot", str(R), "/usr/bin/env", "-i", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "HOME=/tmp/home", *extra]


def start_sync():
    procs["sync"] = subprocess.Popen(
        chroot_env("LD_LIBRARY_PATH=/usr/lib/arm-linux-gnueabihf:/usr/lib", "/tmp/stream-sync", "--deemixd=", "--disable-guard", "--listen", ":8080"),
        stdout=open(W / "stream-sync.log", "ab"), stderr=subprocess.STDOUT)
    wait("stream-sync answers", lambda: api("GET", "ui", quiet=True) is not None, 30)


def start_engine(drives):
    procs["engine"] = subprocess.Popen(
        chroot_env("LD_LIBRARY_PATH=/usr/lib/arm-linux-gnueabihf:/usr/lib:/usr/qt/lib",
                   "LD_PRELOAD=/tmp/libengine-ui-hook.so:/tmp/alsa-fixture.so",
                   "SBX_CARD=PRIME 4 Audio", "SBX_OUT=8", "SBX_IN=8", "SBX_LOOPBACK=1", "SBX_CLOCK_HZ=44100", "SBX_HEADLESS_VSYNC=1",
                   "QT_QPA_PLATFORM=eglfs", "QT_QPA_EGLFS_INTEGRATION=eglfs_kms", "LIBGL_ALWAYS_SOFTWARE=1",
                   "GALLIUM_DRIVER=llvmpipe", "LP_NUM_THREADS=2", "QML_DISABLE_DISK_CACHE=1", "MALLOC_ARENA_MAX=1",
                   "/usr/Engine/Engine", "-d0", *[f"-extraDriveDir=/media/{d}" for d in drives]),
        stdout=open(W / "engine.log", "ab"), stderr=subprocess.STDOUT)
    wait("Engine's QML answers", lambda: js("1 + 1", 120) == 2, 130)
    wait("the pack is up", lambda: js("!!probe.pack() && probe.pack().scUiLoaded"), 60)


def stop(name, sig=signal.SIGTERM):
    p = procs.pop(name, None)
    if p:
        p.send_signal(sig)
        try:
            p.wait(8)
        except subprocess.TimeoutExpired:
            p.kill()
            p.wait()


def api(method, path, quiet=False):
    req = urllib.request.Request("http://127.0.0.1:8080/v1/enginex/" + path, method=method, data=b"" if method == "POST" else None)
    try:
        with urllib.request.urlopen(req, timeout=5) as r:
            raw = r.read()
    except OSError:
        if quiet:
            return None
        raise
    try:
        return json.loads(raw)
    except ValueError:
        return raw.decode()


# ---------------------------------------------------------------- drives and tracks
def make_drive(name, mb=3000):
    img = W / f"{name}.img"
    with open(img, "wb") as f:
        f.truncate(mb << 20)
    subprocess.run(["mkfs.vfat", "-F", "32" if mb >= 64 else "16", "-n", name[:11].upper(), str(img)], check=True, stdout=subprocess.DEVNULL)
    (R / "media" / name).mkdir()
    subprocess.run(["mount", "-o", "loop,rw,utf8", str(img), str(R / "media" / name)], check=True)


def make_track(name, seconds, hz):
    rate = 44100
    second = array.array("h")
    for i in range(rate):
        v = int(9000 * math.sin(2 * math.pi * hz * i / rate) * (1.0 if i % (rate // 2) < 6000 else 0.4))
        second.extend((v, v))
    with wave.open(str(R / "data/music" / name), "wb") as w:
        w.setnchannels(2)
        w.setsampwidth(2)
        w.setframerate(rate)
        for _ in range(seconds):
            w.writeframes(second.tobytes())


def drive_files(name):
    d = R / "media" / name
    return {str(p.relative_to(d)): p.stat().st_size for p in sorted(d.rglob("*")) if p.is_file() and "Engine Library" not in str(p)}


# ---------------------------------------------------------------- the DJ
def prop(path, kind="string"):
    return js(f'(function() {{ const p = Planck.getProperty("{path}"); return p && p.translator ? p.translator.{kind} : null }})()')


def setp(path, kind, value):
    js(f'probe.tr("{path}").{kind} = {json.dumps(value)}; 1')


def load(deck, name):
    setp(f"/Client/Librarian/AddToDatabaseAndLoadToDeck{deck}", "url", f"file:///data/music/{name}")
    wait(f"deck {deck} holds {name}", lambda: prop(f"/Engine/Deck{deck}/Track/SongLoaded", "state"), 60)


def rec():
    return js("probe.recState()")


def rec_event(name):
    say("record:", name, "->", js(f'probe.recEvent("{name}")'))


def mixer():
    """What PRIME 4's panel sends at boot: the faders and the crossfader. Engine works out the crossfader's gains when it moves;
    until then the master is silent."""
    for path, values in (("Channel1/Volume/Level", (0, 1)), ("Channel2/Volume/Level", (0, 1)), ("CrossfaderPosition", (0, 1, 0.5))):
        for v in values:
            setp("/Engine/Mixer/" + path, "value", v)
            time.sleep(0.1)
    decks("mixer")


def decks(label):
    say(label, json.dumps(js("""(function() { const t = p => { const q = Planck.getProperty(p); return q && q.translator ? q.translator : {} }, r = probe.pack(), raw = x => x.value + " / " + x.unnormalized
        return {decks: [1, 2].map(d => ({play: t("/Engine/Deck" + d + "/PlayState").state, song: t("/Engine/Deck" + d + "/Track/SongName").string,
            artist: t("/Engine/Deck" + d + "/Track/ArtistName").string, fader: raw(t("/Engine/Mixer/Channel" + d + "/Volume/Level")),
            post: raw(t("/Engine/Mixer/Channel" + d + "/Crossfader/PostCrossfadeLevel")), audible: r.scDeckAudibleOnMaster(d)})),
            since: r.scAudibleSince, rec: r.scRec, waiting: r.scSetWaiting} })()""")))


def engine_pid():
    for p in Path("/proc").iterdir():
        if p.name.isdigit():
            try:
                if (p / "cmdline").read_bytes().startswith(b"/usr/Engine/Engine"):
                    return int(p.name)
            except OSError:
                pass


def open_wavs():
    out = []
    pid = engine_pid()
    for fd in Path(f"/proc/{pid}/fd").iterdir() if pid else []:
        try:
            t = os.readlink(fd)
        except OSError:
            continue
        if t.lower().split(" (deleted)")[0].endswith((".wav", ".tmp", ".part")) or "/Sessions" in t:
            out.append(t.replace(str(R), ""))
    return sorted(out)


def look(label):
    R_ = "/Engine/Mixer/Recorder/"
    v = js("""(function() {
        const s = p => { const q = Planck.getProperty(p); return q && q.translator ? q.translator : {} }
        return {state: probe.recState(), active: s("%sActive").state, gui: s("/GUI/RecordingState").string, file: s("%sFileName").string,
                time: s("%sRecordTime").string, dec: s("%sRecordTimeDecimals").string,
                drive: s("/Client/Librarian/DevicesController/RecordingDevices").string, err: probe.rec.errorMessage()} })()""" % (R_, R_, R_, R_))
    v["open"] = [p for p in open_wavs() if p.startswith("/media")]
    v["A"] = drive_files("USB-A")
    say(label, json.dumps(v))
    return v


def record_view():
    """The DJ opens Engine's Record screen and picks USB-A. What the scenario before left there is saved first."""
    if rec() in ("Recording", "Paused"):
        rec_event("Stop")
        time.sleep(1)
    if rec() == "Stopped":
        rec_event("Save")
    if rec() == "FilenamePrompt":
        rec_event("OK")
        time.sleep(1)
    if rec() == "Result":
        rec_event("OK")
    setp("/GUI/RecordingView", "state", True)
    wait("the recorder asks for a drive or is ready", lambda: rec() in ("DriveSelect", "Ready"))
    if rec() == "DriveSelect":
        setp("/Client/Librarian/DevicesController/RecordingDevices", "string", "/media/USB-A")
    wait("the recorder is ready", lambda: rec() == "Ready")


def start_recording():
    rec_event("Start")
    wait("Engine records", lambda: rec() == "Recording", 15, 0.05)


def record_time():
    out = 0
    for v in prop("/Engine/Mixer/Recorder/RecordTime").split(":"):
        out = out * 60 + int(v)
    return out


def until(seconds):
    wait(f"{seconds} s in the WAV", lambda: record_time() >= seconds, 60, 0.05)


def stop_and_save(name):
    rec_event("Stop")
    wait("the recorder stopped", lambda: rec() not in ("Recording", "Paused"))
    if rec() == "Stopped":
        rec_event("Save")
    wait("Save as", lambda: rec() == "FilenamePrompt")
    if name:
        setp("/Engine/Mixer/Recorder/FileName", "string", name)
    rec_event("OK")
    wait("the result", lambda: rec() == "Result", 60)
    look("saved")


def play(deck, on=True):
    setp(f"/Engine/Deck{deck}/Play", "state", on)


def back():
    if rec() == "Result":
        rec_event("OK")
    wait("ready again", lambda: rec() in ("Ready", "DriveSelect"))


def beside(drive, wav):
    """The files beside a WAV, by extension."""
    d, base = R / "media" / drive / "Sessions", wav[:-4]
    out = {}
    for ext in (".cue", ".txt", ".mixcloud.txt", ".json"):
        p = d / (base + ext)
        out[ext] = p.read_text() if p.is_file() else None
    return out


def titles(entries):
    return [e["title"].removesuffix(".wav") for e in entries]


def cue_tracks(text):
    """[(seconds, title)] of a CUE sheet."""
    out, title, seen = [], None, ""
    for line in text.splitlines():
        line = line.strip()
        if line.startswith("TITLE") and "TRACK" in seen:
            title = line[7:-1].removesuffix(".wav") # an untagged file: Engine shows its name
        elif line.startswith("INDEX 01"):
            m, s, f = line.split()[2].split(":")
            out.append((int(m) * 60 + int(s) + int(f) / 75, title))
        seen = line
    return out


def tone_at(path):
    """Which test tone is in the recording, second by second (alpha 220 Hz, bravo 330 Hz, - silence)."""
    raw = path.read_bytes()
    at = raw.index(b"fmt ")
    fmt, ch, rate, _, align, bits = struct.unpack_from("<HHIIHH", raw, at + 8)
    data = raw.index(b"data", at) + 8
    say(f"{path.name}: format {fmt}, {ch} channels, {rate} Hz, {bits} bits, {(len(raw) - data) / align / rate:.1f} s, header", raw[:data].hex()[:120])
    out, step = [], rate // 4
    for sec4 in range((len(raw) - data) // (align * step)):
        x = []
        for i in range(step):
            o = data + (sec4 * step + i) * align
            if fmt == 3:
                x.append(struct.unpack_from("<f", raw, o)[0])
            else:
                n = bits // 8
                x.append(int.from_bytes(raw[o:o + n], "little", signed=True) / (1 << (bits - 1)))
        power = {}
        for name, hz in (("alpha", 220), ("bravo", 330)):
            c = sum(v * math.cos(2 * math.pi * hz * i / rate) for i, v in enumerate(x))
            q = sum(v * math.sin(2 * math.pi * hz * i / rate) for i, v in enumerate(x))
            power[name] = math.hypot(c, q) / step
        best = max(power, key=power.get)
        out.append(best if power[best] > 0.004 else "-")
    return out


def first(tones, name):
    return next((i / 4 for i, t in enumerate(tones) if t == name), None)


fails = []


def check(what, ok, detail=""):
    say("PASS" if ok else "FAIL", what, "" if ok else detail)
    if not ok:
        fails.append(what)


def check_set(wav, tracks):
    """The files beside wav name it, list tracks in order, and put each where its tone starts in the WAV."""
    got = beside("USB-A", wav)
    check(f"{wav}: .cue, .txt, .mixcloud.txt and .json beside it", all(got.values()), drive_files("USB-A"))
    if not got[".cue"]:
        return
    say("CUE\n" + got[".cue"])
    say("Mixcloud\n" + got[".mixcloud.txt"])
    check(f"{wav}: the CUE names it", f'FILE "{wav}" WAVE' in got[".cue"])
    cue, tones = cue_tracks(got[".cue"]), tone_at(R / "media/USB-A/Sessions" / wav)
    say("tones", "".join(t[0] for t in tones))
    check(f"{wav}: tracks {tracks}", [t for _, t in cue] == tracks, cue)
    for at, title in cue:
        heard = first(tones, title)
        check(f"{wav}: {title} at {at:.1f} s in the CUE, heard at {heard} s", heard is not None and abs(at - heard) <= 1.25)


def one_set():
    """Two tracks with a pause in between, saved under the DJ's name; then a second recording in a row, cleared."""
    start_recording()
    play(1)
    until(5)
    decks("one deck plays")
    until(7)
    rec_event("Pause")
    time.sleep(6)
    rec_event("Resume")
    until(10)
    play(2)
    until(12)
    play(1, False)
    until(16)
    stop_and_save("My Set")
    time.sleep(1.5)
    check_set("My Set.wav", ["alpha", "bravo"])
    listed = [x for x in api("GET", "tracklist")["sessions"] if x.get("audioFile") == "My Set.wav"]
    check("the Web Console lists the set", len(listed) == 1 and titles(listed[0]["entries"]) == ["alpha", "bravo"], listed)
    back()
    before = drive_files("USB-A")
    record_view()
    start_recording()
    until(4)
    rec_event("Stop")
    wait("stopped", lambda: rec() == "Stopped")
    rec_event("Clear")
    rec_event("OK")
    back()
    time.sleep(1.5)
    check("a cleared recording leaves nothing on the drive", drive_files("USB-A") == before, drive_files("USB-A"))


def written(before):
    """The WAVs in Sessions that were not there before, in the order of their parts."""
    now = {n[9:] for n in drive_files("USB-A") if n.startswith("Sessions/") and n.endswith(".wav")}
    return sorted(now - before, key=lambda n: (".part" in n, n))


def names():
    """What Engine calls the file: no name typed, a name with .wav, a name that is taken, and a recording split at a length limit."""
    play(1)
    for typed in ("", "dotted.wav", "twice", "twice"):
        before = set(written(set()))
        start_recording()
        until(3)
        decks("recording")
        stop_and_save(typed)
        time.sleep(1.5)
        wavs = written(before)
        got = beside("USB-A", wavs[0]) if wavs else {}
        check(f"typed {typed!r}: the list is beside {wavs}", len(wavs) == 1 and bool(got[".cue"]) and f'FILE "{wavs[0]}" WAVE' in got[".cue"], drive_files("USB-A"))
        back()
        record_view()
    before = set(written(set()))
    js("probe.rec.setFileLengthLimit(5); 1")
    start_recording()
    until(7)
    play(1, False)
    play(2)
    until(12)
    stop_and_save("twice")
    js("probe.rec.resetFileLengthLimit(); 1")
    time.sleep(1.5)
    parts = written(before)
    check(f"Engine split the recording into {parts}", len(parts) == 3, parts)
    lists = []
    for wav in parts:
        got = beside("USB-A", wav)
        lists.append(" | ".join((got[".mixcloud.txt"] or "nothing").split("\n")).strip(" |"))
        check(f"{wav} has its own list: {lists[-1]}", bool(got[".cue"]) and f'FILE "{wav}" WAVE' in got[".cue"], got)
    check("each list is the stretch in its file", [x.replace("00:00 ", "").count("alpha") for x in lists] == [1, 1, 0] and all("bravo" in x for x in lists[1:]), lists)
    back()


def restarts():
    """stream-sync goes away and comes back during a recording, with a Live Stream running; then Engine dies in the next one."""
    say("live stream", str(api("POST", "broadcast?enabled=1"))[:200])
    start_recording()
    play(1)
    until(4)
    stop("sync", signal.SIGKILL)
    until(6)
    play(2)
    until(9)
    start_sync()
    until(12)
    stop_and_save("")
    time.sleep(1.5)
    check_set(newest_wav(), ["alpha", "bravo"])
    decks("after stream-sync's restart")
    check("the Live Stream is still on", api("GET", "broadcast")["enabled"])
    back()
    record_view()
    play(2, False)
    start_recording()
    until(6)
    stop("engine", signal.SIGKILL)
    left = newest_wav()
    check("Engine left an unsaved WAV and nothing beside it", not any(beside("USB-A", left).values()), drive_files("USB-A"))
    start_engine(["USB-A", "USB-B"])
    time.sleep(3)
    got = beside("USB-A", left)
    check(f"after Engine's restart the list is beside {left}", bool(got[".cue"]) and [t for _, t in cue_tracks(got[".cue"])] == ["alpha"], drive_files("USB-A"))


def drives():
    """The drive fills up, then the drive is pulled."""
    start_recording()
    play(1)
    until(5)
    name = newest_wav()
    free = shutil.disk_usage(R / "media/USB-A").free
    with open(R / "media/USB-A/filler.bin", "wb") as f:
        os.posix_fallocate(f.fileno(), 0, max(0, free - (40 << 20)))
    wait("Engine stops by itself", lambda: rec() not in ("Recording", "Paused"), 40)
    look("full")
    time.sleep(1.5)
    check_set(name, ["alpha"])
    os.remove(R / "media/USB-A/filler.bin")
    back()
    record_view()
    start_recording()
    until(4)
    name = newest_wav()
    before = drive_files("USB-A")
    subprocess.run(["umount", "-l", str(R / "media/USB-A")], check=True)
    time.sleep(3)
    rec_event("Stop")
    time.sleep(1)
    if rec() == "Stopped":
        rec_event("Save")
        rec_event("OK")
        time.sleep(2)
    look("pulled")
    time.sleep(1.5)
    check("nothing is written where the pulled drive was, nor on the other drive", not drive_files("USB-A") and not drive_files("USB-B"),
          [drive_files("USB-A"), drive_files("USB-B")])
    subprocess.run(["mount", "-o", "loop,rw,utf8", str(W / "USB-A.img"), str(R / "media/USB-A")], check=False)
    say("on the pulled drive", before.keys(), "->", drive_files("USB-A").keys())
    check("the console kept the set", any(titles(x["entries"]) == ["alpha"] for x in api("GET", "tracklist")["sessions"][:1]),
          api("GET", "tracklist")["sessions"][:1])


def newest_wav():
    return max((R / "media/USB-A/Sessions").glob("*.wav"), key=lambda p: (p.stat().st_mtime, p.name)).name


def hold(seconds=240):
    """For work on this driver or the pack: runs what appears in <dir>/cmd.py, until none came for a while or it says done."""
    end, cmd = time.time() + seconds, W / "cmd.py"
    globals()["done"] = False
    while time.time() < end and not globals()["done"]:
        if cmd.exists():
            text = cmd.read_text()
            cmd.unlink()
            try:
                exec(compile(text, "cmd.py", "exec"), globals())
            except Exception as e:  # noqa: BLE001
                say("CMD", type(e).__name__, e)
            say("CMD ran")
            end = time.time() + seconds
        time.sleep(0.2)


SCENARIOS = {"set": one_set, "names": names, "restarts": restarts, "drives": drives, "hold": hold}


def run_scenarios(names):
    for name in names:
        say("=====", name)
        try:
            if "engine" not in procs:
                start_engine(["USB-A", "USB-B"])
            if "sync" not in procs:
                start_sync()
            load(1, "alpha.wav")
            load(2, "bravo.wav")
            mixer()
            record_view()
            SCENARIOS[name]()
        except Exception as e:  # noqa: BLE001 - the next scenario still runs
            check(f"{name} ran to its end", False, f"{type(e).__name__}: {e}")
            if "engine" in procs:
                look("then")
        for d in (1, 2):
            play(d, False)


def main():
    (R / "media").mkdir(exist_ok=True)
    threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", 18999), Ctrl).serve_forever, daemon=True).start()
    make_drive("USB-A")
    make_drive("USB-B")
    make_track("alpha.wav", 150, 220)
    make_track("bravo.wav", 150, 330)
    start_sync()
    check("the switch is on", bool(api("POST", "ui?autoTracklist=1")) and api("GET", "ui")["autoTracklist"])
    start_engine(["USB-A", "USB-B"])
    run_scenarios(sys.argv[2:] or ["set", "names", "restarts", "drives"])


try:
    main()
except Exception as e:  # noqa: BLE001 - the run's own report
    say("ERROR", type(e).__name__, e)
    fails.append(str(e))
finally:
    for n in list(procs):
        stop(n)
say("RESULT", "FAIL " + "; ".join(fails) if fails else "PASS")
sys.exit(1 if fails else 0)
