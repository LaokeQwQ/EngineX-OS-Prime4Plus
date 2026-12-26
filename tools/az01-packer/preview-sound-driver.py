#!/usr/bin/env python3
"""Sandbox only (preview-sound-sandbox.sh), never shipped: from the tap on a track to its first sound, in the real Engine.

It taps rows with real touches (tidal-stems-probe.qml) and reads what the sound card was given (SBX_TRACE of alsa_null_fixture.c): every
track of the stick is a tone of its own (preview-sound-stick.py), so a case knows not only that something is heard but which track.
Each case prints one TAPSOUND line: `sound` = ms from the finger's lift to the first sample of that track, or "silent".

Cases (all by default): cold, impatient, another, wave, memory, missing, deck. `py <file>` runs a scenario of one's own with the same helpers.
"""
import argparse
import glob
import json
import os
import struct
import sys
import time
import urllib.request

p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
p.add_argument("--port", type=int, default=9100)
p.add_argument("--board", default="")
p.add_argument("--root", default="", help="the sandbox's root directory")
p.add_argument("--out", default=".")
p.add_argument("--bps", type=int, default=int(os.environ.get("TIDAL_STICK_BPS") or 3000000), help="what the stick gives")
p.add_argument("--js", help="run one expression in the probe and print its value")
p.add_argument("cases", nargs="*")
a = p.parse_args()
BLOCK = struct.Struct("<Q4I4I")
RING = 131072
AUDIBLE = 1 << 18  # of 2^31: -78 dB. An all-in-one's headphones start at a low volume; silence is all but zero
FRAME_MS = 40  # a pitch needs some length: a block is 5 to 9 ms
HZ = {"Wav One": 500, "Wav Two": 700, "Wav Three": 900, "Mp3 One": 1100, "Mp3 Two": 1300, "Flac Big": 1500, "Flac New": 1700, "M4a One": 1900,
      "M4a New": 2100, "Deck Song": 2500, "Wav Last": 2700, "Aif One": 2900, "Ogg One": 3100}


def http(path, body=None):
    with urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:%d%s" % (a.port, path), data=body.encode() if body is not None else None), timeout=70) as r:
        return json.load(r)


def js(code):
    v = http("/agent/run", code)
    if v.get("error"):
        raise RuntimeError("%s: %s" % (code[:80], v["error"]))
    return v.get("value")


def until(get, ok, seconds, every=0.2):
    end = time.time() + seconds
    while True:
        v = get()
        if ok(v) or time.time() > end:
            return v
        time.sleep(every)


class Sound:
    """The blocks the card was given since a moment, as (ms, pair, peak, Hz)."""

    def __init__(self, path):
        self.f = open(path, "rb", buffering=0)

    def since(self, ms):
        head = BLOCK.unpack(self.f.read(BLOCK.size)) if not self.f.seek(0) else None
        n, frames, rate = head[0], head[1], head[2]
        out, k = [], n - 1
        while k >= 0 and k > n - RING:
            lo = max(0, k - 255, n - RING + 1)
            lo = max(lo, k - k % RING)  # not over the ring's end
            self.f.seek((1 + lo % RING) * BLOCK.size)
            raw = self.f.read((k - lo + 1) * BLOCK.size)
            rows = [BLOCK.unpack_from(raw, i * BLOCK.size) for i in range(k - lo + 1)]
            for r in reversed(rows):
                if r[0] / 1000 < ms:
                    return out[::-1]
                out.append((r[0] / 1000, r[1:5], [u * rate / frames for u in r[5:9]]))
            k = lo - 1
        return out[::-1]

    def segments(self, ms, only=None):
        """What is heard from `ms` on: [first ms after, last ms after, pair, Hz], split where the pitch changes."""
        out, blocks = [], self.since(ms)
        for pair in range(4):
            if only is not None and pair not in only:
                continue
            seg, frame = None, []
            for i, (t, peak, hz) in enumerate(blocks + [(float("inf"), (0,) * 4, (0,) * 4)]):
                loud = peak[pair] >= AUDIBLE
                if loud:
                    frame.append((t, hz[pair]))
                if frame and (not loud or t - frame[0][0] >= FRAME_MS):
                    pitch = sum(h for _, h in frame) / len(frame)
                    if seg and frame[0][0] - seg["to"] < 40 and abs(pitch - sum(seg["hz"]) / len(seg["hz"])) < 90:
                        seg["to"] = frame[-1][0]
                        if len(frame) > 2:
                            seg["hz"].append(pitch)
                    else:
                        seg = {"from": frame[0][0], "to": frame[-1][0], "hz": [pitch]}
                        out.append((pair, seg))
                    frame = []
        out.sort(key=lambda s: s[1]["from"])
        return [[round(s["from"] - ms), round(s["to"] - ms), pair, round(sum(s["hz"][1:] or s["hz"]) / len(s["hz"][1:] or s["hz"]))] for pair, s in out]


def near(hz, title):
    return abs(hz - HZ[title]) < 90


WATCH = r"""
(function () {
    if (bag.timer) bag.timer.destroy()
    const pc = Planck.librarianController.previewController
    bag.log = []; bag.last = {}
    const put = (k, v) => { if (bag.last[k] !== v) { bag.last[k] = v; bag.log.push([Date.now(), k, v]) } }
    if (!bag.wired) {
        bag.wired = true
        pc.rejected.connect(r => bag.log.push([Date.now(), "rejected", String(r)]))
        pc.isPlayingChanged.connect(() => bag.log.push([Date.now(), "playingChanged", pc.isPlaying]))
    }
    const names = ["FailedToLoad", "PercentageComplete", "CurrentTime", "Safety/Deck", "Enabled"]
    bag.timer = Qt.createQmlObject("import QtQml; Timer { interval: 10; repeat: true; running: true; property var tick; onTriggered: tick() }", probe, "watch")
    let prev = 0
    bag.timer.tick = () => {
        const now = Date.now()
        if (prev && now - prev > 150) bag.log.push([now, "stall", now - prev])
        prev = now
        put("playing", pc.isPlaying)
        put("path", String(pc.currentPath || ""))
        const f = prop("/Client/Librarian/Preview/FailedToLoad"); if (f) put("failed", f.state)
    }
    return Object.keys(pc).join(" ")
})()
"""


def clear():
    js("dismiss()")
    for _ in range(3):
        time.sleep(0.3)
        if js("tapText('OK')") != "tapped" and js("tapText('Ok')") != "tapped":
            return


def open_stick():
    """The stick's playlist, on screen. Engine takes a drive only when it comes from another one (its own first choice reads as open)."""
    pick = ("(() => { const s = Planck.librarianController.browserSourceControllerPtr(), m = s.model(); for (let i = 0; i < m.rowCount(); i++)"
            " if (/%s$/.test(String(m.data(m.index(i, 0), 257)))) { s.select(m.index(i, 0)); return 1 } return 0 })()")
    for name in ("SamplerDemoDevice", "STICK"):  # (the pack leaves its own save drive again at once)
        for _ in range(3):
            js(pick % name)
            if until(lambda: js("Planck.librarianController.devicesController.getCurrentDevicePath()"), lambda v: v.endswith(name), 8).endswith(name):
                break
    js("(Planck.getProperty('/GUI/ShowBrowseView').translator.state = true, 1)")
    js("tapText('Tones')")
    return until(lambda: js("rows()"), lambda v: any(r["song"] in HZ for r in v["rows"]), 15)


WHOLE = "(() => { const r = row(%s); if (!r) return false; const b = box(r), l = box(list()); return b.y >= l.y && b.y + b.h <= Math.min(l.y + l.h, scene.height) })()"
TARGET = {"cover": "albumArt_tracklist", "wave": "overview_tracklist", "title": "song_tracklist"}


def show(*titles):
    """Scrolls until every one of the rows can be tapped."""
    for t in titles:
        for i in range(12):
            if js(WHOLE % json.dumps(t)):
                break
            at = js("(row(%s) || { index: -1 }).index" % json.dumps(t))  # cut off by an edge, or not on screen
            js("(list().positionViewAtIndex(%d), 1)" % (max(0, at - 2) if at >= 0 else i % 6 * 3))
            time.sleep(0.3)
    return all(js(WHOLE % json.dumps(t)) for t in titles)


def tap(title, way="cover", fx=0.5, wait=True):
    """A real tap on a row's cover, waveform or title. Returns when the finger lifted (ms)."""
    v = js("(() => { const r = row(%s); if (!r) return 'no row'; const t = find(o => o.objectName === %s, r)[0]; if (!t) return 'no target'; upAt = 0;"
           " return tap(t, %s, 0.5) })()" % (json.dumps(title), json.dumps(TARGET[way]), fx))
    if v != "tapped":
        raise RuntimeError("%s %s: %s" % (title, way, v))
    return until(lambda: js("upAt"), bool, 5, 0.02) if wait else None


def silence(seconds=8):
    """Whatever previews is stopped the DJ's way for a list (stock: another overlay, another row): here by the controller's own stop."""
    js("(Planck.librarianController.previewController.stopPreview(), 1)")
    end = time.time() + seconds
    while time.time() < end:
        now = time.time() * 1000
        if not sound.segments(now - 400, only=preview_pairs):
            return True
        time.sleep(0.1)
    return False


def cold(title):
    """The track's file is not in memory: as after plugging the stick in."""
    for f in glob.glob(a.root + "/media/STICK/Music/" + title.replace(" ", "-").lower() + ".*"):
        fd = os.open(f, os.O_RDONLY)
        os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)
        os.close(fd)


def impatient(title, way="cover"):
    """A tap and, 0.7 s later, another. While the screen thread stands still the second one waits for it, as in a deck's touch queue.
    Returns when the first finger lifted (ms)."""
    t = tap(title, way)
    time.sleep(max(0.0, t / 1000 + 0.7 - time.time()))
    tap(title, way)
    return t


def open_tidal():
    """The stand-in's playlist of tidal-stems-sandbox.sh."""
    js("(Planck.getProperty('/GUI/ShowBrowseView').translator.state = true, 1)")
    js("(Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string = CollectionCategoryStreaming, 1)")
    js("(Planck.getProperty('/Client/Librarian/Collections').translator.string = CollectionNameStreamingPlaylists, 1)")
    js("root.scOpen('tidal')")
    until(lambda: js("pack()"), lambda v: v["scope"] == "tidal" and not v["pending"] and v["provider"].upper() == "TIDAL", 20)
    clear()
    until(lambda: js("tapText('Mock Set')"), lambda v: v == "tapped", 15)
    return until(lambda: js("rows()"), lambda v: any(r["song"] == "Plain Track" for r in v["rows"]), 10)


preview_pairs = None
sound = None
rows_out = []


def heard(title, since, seconds):
    """ms from `since` to the first sound of the track's own tone, None when it stays silent for `seconds`."""
    end = time.time() + seconds
    while True:
        for s in sound.segments(since, only=preview_pairs):
            if near(s[3], title) and s[1] - s[0] > 60:
                return s[0]
        if time.time() > end:
            return None
        time.sleep(0.05)


def case(name, title, since, seconds=4.0, **more):
    ms = heard(title, since, seconds)
    if ms is not None:
        time.sleep(0.6)  # is it still there?
    log = js("bag.log.filter(e => e[0] >= %d)" % (since - 200))
    row = {"case": name, "track": title, "sound": "silent" if ms is None else ms, **more,
           "all": sound.segments(since - 150, only=preview_pairs)[-6:], "log": [[round(e[0] - since), *e[1:]] for e in log][-14:]}
    rows_out.append(row)
    print("TAPSOUND " + json.dumps(row, ensure_ascii=False), flush=True)
    return ms


results = []


def check(ok, text, detail=""):
    results.append(bool(ok))
    line = "%s %s %s%s" % ("PASS" if ok else "FAIL", a.board, text, " | " + str(detail) if detail != "" else "")
    print(line, flush=True)
    with open(a.out + "/results.txt", "a") as f:
        f.write(line + "\n")


def needed_ms(title):
    """How long the capped stick needs for what Engine reads before the first sound: an MP3 whole, of the others the beginning."""
    size = os.path.getsize(glob.glob(a.root + "/media/STICK/Music/" + title.replace(" ", "-").lower() + ".*")[0])
    return (size if title.startswith("Mp3") else min(size, 320 << 10)) * 1000 / a.bps


def stall(since):
    return max(js("bag.log.filter(e => e[1] === 'stall' && e[0] >= %d).map(e => e[2])" % since) or [0])


def sounding(title, ms=250):
    """Is this track heard right now?"""
    return any(near(s[3], title) for s in sound.segments(time.time() * 1000 - ms, only=preview_pairs))


STALL_MS = 400  # the bench's own hiccups stay under it; stock stood still for 170 ms (256 KB) to 6 s (an MP3) at the cap


def case_cold():
    """Each format from a stick that has not been read: heard after what the reading takes, and the screen never stands still."""
    for title in ("Wav Three", "Mp3 Two", "Flac New", "M4a New", "Aif One", "Ogg One"):
        show(title)
        cold(title)
        t = tap(title)
        need = needed_ms(title)
        ms = case("cold", title, t, need / 1000 * 2 + 3)
        st = stall(t)
        check(ms is not None and ms < need * 1.5 + 800, "%s from a slow stick is heard" % title, "%s ms, the reading alone %d ms" % (ms, need))
        check(st <= STALL_MS, "%s: the screen goes on meanwhile" % title, "longest stand %d ms" % st)


def case_impatient():
    """A second tap 0.7 s after the first, before anything is heard: the track plays, and goes on playing."""
    for title in ("Mp3 One", "Mp3 Two"):
        silence()
        show(title)
        cold(title)
        t = impatient(title)
        ms = case("second tap", title, t, needed_ms(title) / 1000 * 2 + 3)
        time.sleep(0.7)
        check(ms is not None and sounding(title), "%s: a second tap while nothing is heard yet does not cancel it" % title, "%s ms" % ms)


def case_another():
    """While one track is read: another row is tapped, the encoder moves on, the Control Center opens."""
    silence()
    show("Mp3 One", "Mp3 Two")
    cold("Mp3 One")
    t = tap("Mp3 One")
    time.sleep(0.5)
    t2 = tap("Wav Three")
    ms = case("another track while one is read", "Wav Three", t2, 3)
    time.sleep(needed_ms("Mp3 One") / 1000)
    check(ms is not None and ms < 1500 and sounding("Wav Three"), "a tap on another track goes there at once", "%s ms" % ms)
    check(not any(near(s[3], "Mp3 One") for s in sound.segments(t, only=preview_pairs)), "the track that was given up is never heard")
    for what, act in (("the encoder moved on", "(prop('/Client/Librarian/' + 'Tracklist/CurrentIndex') || {}, list().currentRowIndex = row('Mp3 One').index + 1, 1)"),
                      ("the Control Center opened", "(PlanckGUI.views.controlCenter.open(), 1)")):
        silence()
        show("Mp3 One")
        cold("Mp3 One")
        t = tap("Mp3 One")
        time.sleep(0.4)
        js(act)
        time.sleep(needed_ms("Mp3 One") / 1000 + 1)
        check(not sound.segments(t, only=preview_pairs), "nothing starts by itself after %s" % what, sound.segments(t, only=preview_pairs)[:2])
    for _ in range(5):  # back to the list
        js("(PlanckGUI.views.controlCenter.close(), Planck.getProperty('/GUI/ShowBrowseView').translator.state = true, 1)")
        if until(lambda: js("!!list() && rowItems().length > 0"), bool, 3):
            break
        js("(Planck.getProperty('/GUI/CloseDialogs').translator.state = true, 1)")


def case_wave():
    """A tap in the row's waveform (Tap waveform to preview is on): the track is read first here too, and then plays from the tapped point."""
    silence()
    show("Mp3 One")
    js("(PlanckGUI.views.browseViewController.showTrackOverview = true, 1)")
    time.sleep(0.8)
    cold("Mp3 One")
    t = tap("Mp3 One", "wave", 0.6)
    need = needed_ms("Mp3 One")
    ms = case("waveform", "Mp3 One", t, need / 1000 * 2 + 3)
    at = js("Number(prop('/Client/Librarian/Preview/Position').value)")
    check(ms is not None and ms < need * 1.5 + 800 and abs(at - 0.6) < 0.05, "a tap in the waveform is heard from that point", "%s ms, at %.2f" % (ms, at))


def case_memory():
    """A track that was heard before: at once, a tap stops it, another tap starts it again."""
    silence()
    show("Wav Two")
    tap("Wav Two")
    time.sleep(2)
    silence()
    for n in (1, 2):
        t = tap("Wav Two")
        ms = case("in memory", "Wav Two", t, 3)
        check(ms is not None and ms < 500, "a track in memory is heard at once (%d)" % n, "%s ms" % ms)
        time.sleep(0.5)
        t = tap("Wav Two")
        time.sleep(0.8)
        check(not sounding("Wav Two"), "a tap on the track that is heard stops it (%d)" % n)


def case_missing():
    silence()
    show("Missing")
    t = tap("Missing")
    time.sleep(1.5)
    check(not sound.segments(t, only=preview_pairs), "a file that is gone plays nothing")
    clear()
    show("Wav Three")
    t = tap("Wav Three")
    ms = case("after a missing file", "Wav Three", t, 3)
    check(ms is not None, "and the next track plays", "%s ms" % ms)


def case_deck():
    """No deck is touched by all this; and with stream-sync gone (a performance mode) it is stock's own start."""
    decks = js("[1, 2, 3, 4].map(n => { const l = prop('/Engine/Deck' + n + '/Track/SongLoaded'); return !!(l && l.state) })")
    check(not any(decks), "no deck was loaded by a preview", decks)
    silence()
    for pid in filter(str.isdigit, os.listdir("/proc")):
        try:
            if b"stream-sync\0--listen" in open("/proc/%s/cmdline" % pid, "rb").read():
                os.kill(int(pid), 9)
        except OSError:
            pass
    time.sleep(0.5)
    show("Wav One")
    t = tap("Wav One")
    ms = case("without stream-sync", "Wav One", t, 4)
    check(ms is not None and ms < 1500, "without stream-sync a tap starts the preview as in stock", "%s ms" % ms)


CASES = {"cold": case_cold, "impatient": case_impatient, "another": case_another, "wave": case_wave, "memory": case_memory, "missing": case_missing, "deck": case_deck}


def main():
    global sound
    if a.js:
        print(json.dumps(js(a.js), indent=1, ensure_ascii=False))
        return 0
    until(lambda: http("/agent/state")["up"], bool, 120, 0.5)
    clear()
    streamed = bool(os.environ.get("TIDAL_MEDIA_DELAY"))
    print([r["song"] for r in (open_tidal() if streamed else open_stick())["rows"]])
    js(WATCH)
    sound = Sound(a.root + "/tmp/play.bin")
    if a.cases and a.cases[0] == "py":  # a scenario from a file, for looking around
        exec(open(a.cases[1]).read(), globals())
        return 0
    for name in a.cases or list(CASES):
        try:
            CASES[name]()
        except Exception as e:
            check(False, "%s: the run broke off" % name, repr(e))
    js("(Planck.librarianController.previewController.stopPreview(), 1)")
    failed = results.count(False)
    print("DONE %s passes=%d fails=%d" % (a.board, results.count(True), failed), flush=True)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
